package in

import (
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

const newAccount = `{"itemId":"item","accountId":"acc","companyId":"` + companyB + `","newMotherAccount":{"name":"Loja","document":"` + cnpj + `"}}`

// connects expects everything of a new account of the bank until the one of Midaz is created.
func (s *server) connects() *gomock.Call {
	s.bank.EXPECT().GetItem(whatever, "item").Return(&pluggy.PluggyItem{ID: "item", ClientUserID: companyA, Connector: &pluggy.Connector{Name: "Itaú"}}, nil)
	s.bank.EXPECT().ListAccounts(whatever, "item").Return([]domain.BankAccount{{ID: "acc"}}, nil)
	s.connections.EXPECT().FindByAccount(whatever, "acc").Return(nil, nil)
	s.ledger.EXPECT().ListMotherAccounts(whatever, "").Return(nil, nil)
	s.ledger.EXPECT().GetAccountByAlias(whatever, whatever).Return(nil, domain.ErrAccountNotFound).AnyTimes()

	return s.ledger.EXPECT().CreateAccount(whatever, gomock.Cond(func(in *midaz.CreateAccountInput) bool {
		return in.Metadata[midaz.MetadataCompanyID] == companyA
	}))
}

// TestCreateConnection tests that the company and its CNPJ come from the gateway and never from the body, and that the first sync
// does not wait for the next cycle.
func TestCreateConnection(t *testing.T) {
	s := ready(t)
	s.connects().Return(&domain.MidazAccount{ID: "new"}, nil).Times(2)
	s.connections.EXPECT().Save(whatever, gomock.Cond(func(c *domain.BankConnection) bool { return c.CompanyID == companyA })).Return(nil)
	s.checkpoints.EXPECT().Save(whatever, whatever).Return(nil)

	status, body := s.person("POST", "/v1/connections/pluggy", newAccount)
	assert.Equal(t, 201, status, body)
	assert.Contains(t, body, `"motherAccountCreated":true`)
	assert.Equal(t, 1, s.synced)
}

// TestCreateConnectionFailures tests that a refusal of Midaz can be read, and that its failure can not.
func TestCreateConnectionFailures(t *testing.T) {
	refuses(t, 400, "POST", map[string]string{
		"/v1/connections/pluggy": `[]`, "/v1/connections/pluggy?": `{}`,
		"/v1/connections/pluggy?x": `{"itemId":"item","accountId":"acc","newMotherAccount":{"name":"Loja","document":"11444777000161"}}`, // of another company
	})

	for want, err := range map[int]error{422: &domain.MidazError{StatusCode: 400, Message: "account type not found"}, 502: &domain.MidazError{StatusCode: 503}} {
		s := ready(t)
		s.connects().Return(nil, err)

		status, body := s.person("POST", "/v1/connections/pluggy", newAccount)
		assert.Equal(t, want, status)
		assert.Equal(t, want == 422, body != unavailableBody, body)
		assert.Zero(t, s.synced)
	}
}

// TestCreateConnectToken tests that the body is optional, and that the token is tied to the company.
func TestCreateConnectToken(t *testing.T) {
	s := ready(t)
	s.bank.EXPECT().CreateConnectToken(whatever, gomock.Cond(func(r *pluggy.ConnectTokenRequest) bool { return r.Options.ClientUserID == companyA })).
		Return(&pluggy.ConnectTokenResponse{AccessToken: "token"}, nil).Times(2)

	for _, body := range []string{"", `{"options":{"clientUserId":"` + companyB + `"}}`} {
		status, answer := s.person("POST", "/v1/connect-token/pluggy", body)
		assert.Equal(t, 200, status)
		assert.JSONEq(t, `{"accessToken":"token"}`, answer)
	}

	refuses(t, 400, "POST", map[string]string{"/v1/connect-token/pluggy": `{`})

	s.bank.EXPECT().CreateConnectToken(whatever, whatever).Return(nil, errDown)

	status, _ := s.person("POST", "/v1/connect-token/pluggy", "")
	assert.Equal(t, 502, status)
}

// TestGetItemAccounts tests that the logins of another company are not found.
func TestGetItemAccounts(t *testing.T) {
	s := ready(t)
	s.bank.EXPECT().GetItem(whatever, "item").Return(&pluggy.PluggyItem{ID: "item", Status: "UPDATED", ClientUserID: companyA}, nil)
	s.bank.EXPECT().ListAccounts(whatever, "item").Return([]domain.BankAccount{}, nil)

	status, body := s.person("GET", "/v1/pluggy/items/item/accounts", "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"itemId":"item","status":"UPDATED","institution":"","items":[],"count":0}`, body)

	s.bank.EXPECT().GetItem(whatever, "item").Return(&pluggy.PluggyItem{ID: "item", ClientUserID: companyB}, nil)

	status, _ = s.person("GET", "/v1/pluggy/items/item/accounts", "")
	assert.Equal(t, 404, status)
}

// TestConnectionOfAnotherCompany tests that it looks like one that does not exist.
func TestConnectionOfAnotherCompany(t *testing.T) {
	for path, method := range map[string]string{"/v1/connections/conn/renew": "POST", "/v1/connections/conn/refresh": "POST", "/v1/connections/conn": "DELETE"} {
		s := ready(t)

		for _, stored := range []*domain.BankConnection{connected(companyB), nil} {
			s.connections.EXPECT().Find(whatever, "conn").Return(stored, nil)

			status, body := s.person(method, path, "")
			assert.Equal(t, 404, status, path)
			assert.JSONEq(t, `{"error":"not found: connection conn"}`, body)
		}
	}
}

// TestConnection tests what a company does with its own connection.
func TestConnection(t *testing.T) {
	s := ready(t)
	s.connections.EXPECT().Find(whatever, "conn").Return(connected(companyA), nil).Times(3)

	s.bank.EXPECT().CreateConnectToken(whatever, whatever).Return(&pluggy.ConnectTokenResponse{AccessToken: "token"}, nil)

	status, body := s.person("POST", "/v1/connections/conn/renew", "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"accessToken":"token","itemId":"item-secret"}`, body)

	s.bank.EXPECT().GetItem(whatever, "item-secret").Return(&pluggy.PluggyItem{Status: "LOGIN_ERROR"}, nil)
	s.connections.EXPECT().UpdateStatus(whatever, "item-secret", "LOGIN_ERROR").Return(nil)

	status, body = s.person("POST", "/v1/connections/conn/refresh", "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"status":"LOGIN_ERROR"}`, body)

	s.connections.EXPECT().IsConsentShared(whatever, "item-secret", "conn").Return(true, nil)
	s.connections.EXPECT().UpdateStatus(whatever, "conn", domain.ConnectionClosed).Return(nil)

	status, body = s.person("DELETE", "/v1/connections/conn", "")
	assert.Equal(t, 204, status)
	assert.Empty(t, body)
}
