package command

import (
	"fmt"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/credential"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// withPassport gives company A its own application. b.bank and b.provider stay the ones of the plugin.
func withPassport(t *testing.T, b *bench) (*credential.MockRepository, *pluggy.MockRepository) {
	t.Helper()

	ctrl := gomock.NewController(t)
	credentials, own := credential.NewMockRepository(ctrl), pluggy.NewMockRepository(ctrl)
	b.uc.Passport = &services.Passport{CredentialRepo: credentials, Open: func(domain.PluggyCredential) pluggy.Repository { return own }}

	return credentials, own
}

// TestSaveCredential tests that nothing is stored before Pluggy accepts it.
func TestSaveCredential(t *testing.T) {
	b := newBench(t)
	credentials, own := withPassport(t, b)
	save := func() error { return b.uc.SaveCredential(ctx, companyA, " client ", "secret\n") }

	var refusal *domain.Error

	require.ErrorAs(t, b.uc.SaveCredential(ctx, companyA, "client", " "), &refusal)
	assert.Equal(t, domain.KindInvalid, refusal.Kind)

	credentials.EXPECT().Available().Return(false)
	require.ErrorAs(t, save(), &refusal)
	assert.Equal(t, domain.KindConflict, refusal.Kind)

	credentials.EXPECT().Available().Return(true).AnyTimes()
	own.EXPECT().Authenticate(whatever).Return(fmt.Errorf("%w: status 401", domain.ErrPluggyCredential))
	require.ErrorAs(t, save(), &refusal)
	assert.Equal(t, domain.KindInvalid, refusal.Kind)

	own.EXPECT().Authenticate(whatever).Return(errDown)
	require.ErrorIs(t, save(), errDown)

	own.EXPECT().Authenticate(whatever).Return(nil)
	credentials.EXPECT().Save(whatever, &domain.PluggyCredential{CompanyID: companyA, ClientID: "client", ClientSecret: "secret"}).Return(nil)
	require.NoError(t, save())
}

// TestSyncUsesTheApplicationOfTheConnection tests that a bank connected before the company had a credential stays with the plugin's.
func TestSyncUsesTheApplicationOfTheConnection(t *testing.T) {
	b := newBench(t)
	credentials, own := withPassport(t, b)
	credentials.EXPECT().Find(whatever, companyA).Return(&domain.PluggyCredential{ClientID: "client"}, nil).AnyTimes()
	own.EXPECT().Authenticate(whatever).Return(nil).AnyTimes()

	read := func(clientID string) error {
		conn := &domain.BankConnection{CompanyID: companyA, BankAccountID: "acc", PluggyClientID: clientID}

		return b.uc.eachTransaction(ctx, conn, time.Time{}, now, func(domain.BankTransaction) {})
	}

	b.provider.EXPECT().FetchTransactions(whatever, "acc", whatever, whatever, 1, pageSize).Return(nil, nil)
	require.NoError(t, read(""))

	own.EXPECT().FetchTransactions(whatever, "acc", whatever, whatever, 1, pageSize).Return(nil, nil)
	require.NoError(t, read("client"))

	require.ErrorIs(t, read("former"), services.ErrCredentialGone)
}

// TestDisconnectWithoutCredential tests that a bank can be disconnected when Pluggy no longer accepts the credential.
func TestDisconnectWithoutCredential(t *testing.T) {
	b := newBench(t)
	credentials, own := withPassport(t, b)
	conn := &domain.BankConnection{ID: "conn", CompanyID: companyA, ConsentID: "item", PluggyClientID: "client", Status: domain.ConnectionActive}

	b.connections.EXPECT().Find(whatever, "conn").Return(conn, nil).Times(2)
	b.connections.EXPECT().IsConsentShared(whatever, "item", "conn").Return(false, nil).Times(2)
	credentials.EXPECT().Find(whatever, companyA).Return(&domain.PluggyCredential{ClientID: "client"}, nil).Times(2)

	own.EXPECT().Authenticate(whatever).Return(errDown) // it may be back later: the item is not left behind
	require.ErrorIs(t, b.uc.Disconnect(ctx, companyA, "conn"), errDown)

	own.EXPECT().Authenticate(whatever).Return(domain.ErrPluggyCredential)
	b.connections.EXPECT().UpdateStatus(whatever, "conn", domain.ConnectionClosed).Return(nil)
	require.NoError(t, b.uc.Disconnect(ctx, companyA, "conn"))
}

// TestConnectTokenOfPassport tests that the second bank of Meu Pluggy is not taken for a repeated login.
func TestConnectTokenOfPassport(t *testing.T) {
	b := newBench(t)
	credentials, own := withPassport(t, b)
	credentials.EXPECT().Find(whatever, companyA).Return(&domain.PluggyCredential{ClientID: "client"}, nil)
	own.EXPECT().Authenticate(whatever).Return(nil)
	own.EXPECT().CreateConnectToken(whatever, &pluggy.ConnectTokenRequest{Options: &pluggy.ConnectTokenOptions{ClientUserID: companyA}}).
		Return(&pluggy.ConnectTokenResponse{AccessToken: "token"}, nil)

	token, err := b.uc.CreateConnectToken(ctx, companyA, pluggy.ConnectTokenRequest{})
	require.NoError(t, err)
	assert.Equal(t, "token", token.AccessToken)
}
