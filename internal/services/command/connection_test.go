package command

import (
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func connected(status string) *domain.BankConnection {
	return &domain.BankConnection{ID: "conn", CompanyID: companyA, ConsentID: "item", BankAccountID: "acc", MidazAccountAlias: "@sub", Status: status}
}

// TestDisconnect tests that the login of the bank is only withdrawn when no other account depends on it.
func TestDisconnect(t *testing.T) {
	for name, tc := range map[string]struct {
		status string
		expect func(b *bench)
	}{
		"last account of the login": {"ACTIVE", func(b *bench) {
			b.connections.EXPECT().IsConsentShared(whatever, "item", "conn").Return(false, nil)
			b.bank.EXPECT().DeleteItem(whatever, "item").Return(nil)
			b.connections.EXPECT().UpdateStatus(whatever, "conn", domain.ConnectionClosed).Return(nil)
		}},
		"login shared": {"LOGIN_ERROR", func(b *bench) {
			b.connections.EXPECT().IsConsentShared(whatever, "item", "conn").Return(true, nil)
			b.connections.EXPECT().UpdateStatus(whatever, "conn", domain.ConnectionClosed).Return(nil)
		}},
		"ended by the bank": {domain.ConnectionDisconnected, func(b *bench) {
			b.connections.EXPECT().UpdateStatus(whatever, "conn", domain.ConnectionClosed).Return(nil)
		}},
		"already closed": {domain.ConnectionClosed, func(*bench) {}},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.connections.EXPECT().Find(whatever, "conn").Return(connected(tc.status), nil)
			tc.expect(b)

			require.NoError(t, b.uc.Disconnect(ctx, companyA, "conn"))
		})
	}
}

// TestDisconnectFailures tests that a connection is only closed after the login was withdrawn.
func TestDisconnectFailures(t *testing.T) {
	for name, expect := range map[string]func(b *bench){
		"consent": func(b *bench) {
			b.connections.EXPECT().IsConsentShared(whatever, "item", "conn").Return(false, errDown)
		},
		"pluggy": func(b *bench) {
			b.connections.EXPECT().IsConsentShared(whatever, "item", "conn").Return(false, nil)
			b.bank.EXPECT().DeleteItem(whatever, "item").Return(errDown)
		},
		"status": func(b *bench) {
			b.connections.EXPECT().IsConsentShared(whatever, "item", "conn").Return(true, nil)
			b.connections.EXPECT().UpdateStatus(whatever, "conn", domain.ConnectionClosed).Return(errDown)
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.connections.EXPECT().Find(whatever, "conn").Return(connected("ACTIVE"), nil)
			expect(b)

			require.ErrorIs(t, b.uc.Disconnect(ctx, "", "conn"), errDown)
		})
	}
}

// TestOwnConnection tests that every operation on a connection refuses the one of another company, as if it did not exist.
func TestOwnConnection(t *testing.T) {
	b := newBench(t)

	operations := map[string]func(company string) error{
		"disconnect": func(company string) error { return b.uc.Disconnect(ctx, company, "conn") },
		"renew":      func(company string) error { _, err := b.uc.RenewConnection(ctx, company, "conn"); return err },
		"refresh":    func(company string) error { _, err := b.uc.RefreshConnection(ctx, company, "conn"); return err },
	}

	for name, run := range operations {
		b.connections.EXPECT().Find(whatever, "conn").Return(connected("ACTIVE"), nil)
		require.ErrorIs(t, run(companyB), domain.ErrNotFound, name)

		b.connections.EXPECT().Find(whatever, "conn").Return(nil, nil)
		require.ErrorIs(t, run(""), domain.ErrNotFound, name)

		b.connections.EXPECT().Find(whatever, "conn").Return(&domain.BankConnection{}, nil)
		require.ErrorIs(t, run(""), domain.ErrNotFound, "a connection without a login at Pluggy")

		b.connections.EXPECT().Find(whatever, "conn").Return(nil, errDown)
		require.ErrorIs(t, run(companyA), errDown, name)
	}
}

// TestRenewConnection tests the token that opens the login of the connection again.
func TestRenewConnection(t *testing.T) {
	b := newBench(t)
	b.connections.EXPECT().Find(whatever, "conn").Return(connected("LOGIN_ERROR"), nil).Times(2)

	request := &pluggy.ConnectTokenRequest{ItemID: "item", Options: &pluggy.ConnectTokenOptions{ClientUserID: companyA}}
	b.bank.EXPECT().CreateConnectToken(whatever, request).Return(&pluggy.ConnectTokenResponse{AccessToken: "token"}, nil)

	result, err := b.uc.RenewConnection(ctx, companyA, "conn")
	require.NoError(t, err)
	assert.Equal(t, &RenewConnectionResult{AccessToken: "token", ItemID: "item"}, result)

	b.bank.EXPECT().CreateConnectToken(whatever, whatever).Return(nil, errDown)

	_, err = b.uc.RenewConnection(ctx, companyA, "conn")
	require.ErrorIs(t, err, errDown)
}

// TestRefreshConnection tests that the status of the login is stored for every account of it.
func TestRefreshConnection(t *testing.T) {
	b := newBench(t)
	b.connections.EXPECT().Find(whatever, "conn").Return(connected("LOGIN_ERROR"), nil).Times(3)
	b.bank.EXPECT().GetItem(whatever, "item").Return(&pluggy.PluggyItem{Status: pluggy.ItemStatusUpdated}, nil).Times(2)
	b.connections.EXPECT().UpdateStatus(whatever, "item", "ACTIVE").Return(nil)

	status, err := b.uc.RefreshConnection(ctx, companyA, "conn")
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", status)

	b.connections.EXPECT().UpdateStatus(whatever, "item", "ACTIVE").Return(errDown)

	_, err = b.uc.RefreshConnection(ctx, companyA, "conn")
	require.ErrorIs(t, err, errDown)

	b.bank.EXPECT().GetItem(whatever, "item").Return(nil, domain.ErrItemNotFound)

	_, err = b.uc.RefreshConnection(ctx, companyA, "conn")
	require.ErrorIs(t, err, domain.ErrItemNotFound)
}

// TestCreateConnectToken tests that the token of a company is tied to it, whatever the browser asked for.
func TestCreateConnectToken(t *testing.T) {
	b := newBench(t)
	answer := &pluggy.ConnectTokenResponse{AccessToken: "token"}
	asked := pluggy.ConnectTokenRequest{ItemID: "item", Options: &pluggy.ConnectTokenOptions{WebhookURL: "https://evil", ClientUserID: companyB, OAuthRedirectURI: "app://back"}}

	b.bank.EXPECT().GetItem(whatever, "item").Return(&pluggy.PluggyItem{ClientUserID: companyA}, nil).Times(2)
	b.bank.EXPECT().CreateConnectToken(whatever, &pluggy.ConnectTokenRequest{
		ItemID: "item", Options: &pluggy.ConnectTokenOptions{ClientUserID: companyA, OAuthRedirectURI: "app://back", AvoidDuplicates: true},
	}).Return(answer, nil)

	token, err := b.uc.CreateConnectToken(ctx, companyA, asked)
	require.NoError(t, err)
	assert.Equal(t, answer, token)
	assert.Equal(t, "https://evil", asked.Options.WebhookURL, "what the caller gave is not changed")

	_, err = b.uc.CreateConnectToken(ctx, companyB, asked)
	require.ErrorIs(t, err, domain.ErrNotFound)

	b.bank.EXPECT().GetItem(whatever, "item").Return(nil, errDown)

	_, err = b.uc.CreateConnectToken(ctx, companyA, asked)
	require.ErrorIs(t, err, errDown)

	b.bank.EXPECT().CreateConnectToken(whatever, gomock.Cond(func(r *pluggy.ConnectTokenRequest) bool { return r.Options.ClientUserID == companyA })).Return(answer, nil)

	_, err = b.uc.CreateConnectToken(ctx, companyA, pluggy.ConnectTokenRequest{})
	require.NoError(t, err)

	b.bank.EXPECT().CreateConnectToken(whatever, &asked).Return(nil, errDown)

	_, err = b.uc.CreateConnectToken(ctx, "", asked)
	require.ErrorIs(t, err, errDown, "an internal caller asks for what it wants")
}
