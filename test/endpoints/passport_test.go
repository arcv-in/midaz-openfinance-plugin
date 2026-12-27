package endpoints

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// passport gives the company its own Pluggy application, with a bank authorized there, and returns the item.
func (s *shop) passport(clientID string) string {
	s.t.Helper()
	item := uuid.NewString()
	s.mu.Lock()
	s.apps[clientID] = "hidden-" + clientID
	s.items[item] = "" // created in the panel of Pluggy, which knows nothing about the company
	s.owned[item] = clientID
	s.mu.Unlock()
	saved := s.call(s.company, "PUT", "/v1/pluggy/credential", quoted(`{"clientId":%q,"clientSecret":"hidden-%s"}`, clientID, clientID), 200)
	require.NotContains(s.t, fmt.Sprint(saved), "hidden")
	return item
}

func (s *shop) connect(item string, want int) any {
	s.t.Helper()
	mother := items(s.call(s.company, "GET", "/v1/mother-accounts", "", 200))[0]
	return s.call(s.company, "POST", "/v1/connections/pluggy", quoted(`{"itemId":%q,"accountId":"acc-%s","motherAccountId":%q}`, item, item, field(mother, "id")), want)
}

// statuses are the ones of the accounts of the company, by Pluggy item.
func (s *shop) statuses() map[string]string {
	s.t.Helper()
	out := map[string]string{}
	for _, account := range items(s.call(s.company, "GET", "/v1/accounts", "", 200)) {
		out[field(account, "id")] = field(account, "status")
	}
	return out
}

// TestPassport tests that a company with its own application uses it, and that nothing changes for the others.
func TestPassport(t *testing.T) {
	e := newEnv(t)
	s, other := e.shop(), e.shop()
	token := func(s *shop) string {
		return field(e.call(s.company, "POST", "/v1/connect-token/pluggy", "", 200), "accessToken")
	}
	require.Equal(t, "token", token(s))

	item := s.passport("passport")
	require.Equal(t, "token-passport", token(s))
	require.Equal(t, "token", token(other))
	e.call(other.company, "GET", "/v1/pluggy/items/"+item+"/accounts", "", 404)

	found := e.call(s.company, "GET", "/v1/pluggy/items/"+item+"/accounts", "", 200)
	require.Equal(t, "Itaú", field(found, "institution"), "the bank, and not Meu Pluggy")
	connection := field(s.connect(item, 201).(map[string]any)["connection"], "id")

	// Each bank is read with the application it was connected with.
	for _, account := range items(e.call(s.company, "GET", "/v1/accounts", "", 200)) {
		require.NotNil(t, account.(map[string]any)["balance"], account)
	}
	require.Len(t, items(e.call("", "GET", "/v1/internal/loans?companyId="+s.company, "", 200)), 2)
	for _, id := range []string{s.connection, connection} {
		e.call(s.company, "POST", "/v1/connections/"+id+"/refresh", "", 200)
	}
	e.call(s.company, "POST", "/v1/connections/"+s.connection+"/renew", "", 200)
	s.bring(line("P1", 10, "CREDIT")) // the webhook of the application of the plugin
	require.Len(t, items(e.call(s.company, "GET", "/v1/transactions?q=linha", "", 200)), 1)

	// Without the credential, only the bank that depends on it stops, and the company is back to the plugin's.
	e.call(s.company, "DELETE", "/v1/pluggy/credential", "", 204)
	require.Equal(t, map[string]string{"acc-" + s.item: "ACTIVE", "acc-" + item: "CLOSED"}, s.statuses())
	require.Equal(t, "token", token(s))
	e.call(s.company, "POST", "/v1/connections/"+connection+"/refresh", "", 409)
	e.call(s.company, "DELETE", "/v1/connections/"+connection, "", 204)
}

// TestPassportMovesABank tests that a bank goes from one application to the other and back as the same connection.
func TestPassportMovesABank(t *testing.T) {
	e := newEnv(t)
	s := e.shop()
	_, err := e.db.Exec(`UPDATE bank_connections SET bank_compe = 'Itaú Empresas'`)
	require.NoError(t, err)
	item := s.passport("passport")
	e.numbers[item] = s.item // the same bank account, under other IDs

	s.connect(item, 409) // its lines would come twice
	e.call(s.company, "DELETE", "/v1/connections/"+s.connection, "", 204)
	require.Equal(t, s.connection, field(s.connect(item, 201).(map[string]any)["connection"], "id"))
	require.Equal(t, map[string]string{"acc-" + item: "ACTIVE"}, s.statuses())
	e.call(s.company, "POST", "/v1/connections/"+s.connection+"/refresh", "", 200)

	// Another application of the same company cannot read what the first one connected.
	s.passport("second")
	require.Equal(t, map[string]string{"acc-" + item: "CLOSED"}, s.statuses())
	e.call(s.company, "DELETE", "/v1/pluggy/credential", "", 204)

	_, err = e.db.Exec(`UPDATE bank_connections SET bank_compe = 'Banco Teste'`)
	require.NoError(t, err)
	require.Equal(t, s.connection, field(s.connect(s.item, 201).(map[string]any)["connection"], "id"))
	e.call(s.company, "POST", "/v1/connections/"+s.connection+"/refresh", "", 200)
}

func TestPassportCredential(t *testing.T) {
	e := newEnv(t)
	s, other := e.shop(), e.shop()
	const path = "/v1/pluggy/credential"
	require.Nil(t, e.call(s.company, "GET", path, "", 200).(map[string]any)["credential"])

	e.call(s.company, "PUT", path, `{"clientId":"nope","clientSecret":"nope"}`, 400)
	e.call(s.company, "PUT", path, `{"clientId":"nope"}`, 400)
	s.passport("passport")

	answer := e.call(s.company, "GET", path, "", 200)
	assert.Equal(t, "passport", field(answer.(map[string]any)["credential"], "clientId"))
	assert.NotContains(t, fmt.Sprint(answer), "hidden")
	assert.Nil(t, e.call(other.company, "GET", path, "", 200).(map[string]any)["credential"])

	var stored []byte
	require.NoError(t, e.db.QueryRow(`SELECT client_secret FROM pluggy_credentials`).Scan(&stored))
	assert.NotContains(t, string(stored), "hidden")

	for _, method := range []string{"PUT", "DELETE"} {
		status, _ := e.send(request{method: method, path: path, company: s.company, body: "{}", headers: map[string]string{"X-Arcv-Role": "operator"}})
		assert.Equal(t, 403, status, method)
	}
	e.call("", "GET", path, "", 400) // an internal service acts for no company
}
