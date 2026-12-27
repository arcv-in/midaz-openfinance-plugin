package services

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/credential"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

var (
	ctx     = context.Background()
	errDown = errors.New("connection refused")
)

func newPassport(t *testing.T) (*Passport, *credential.MockRepository, *pluggy.MockRepository) {
	t.Helper()

	ctrl := gomock.NewController(t)
	credentials, bank := credential.NewMockRepository(ctrl), pluggy.NewMockRepository(ctrl)

	return &Passport{CredentialRepo: credentials, Open: func(domain.PluggyCredential) pluggy.Repository { return bank }}, credentials, bank
}

// TestOfCompanyWithoutCredential tests that nobody is asked for an internal service, and that without one there is no application.
func TestOfCompanyWithoutCredential(t *testing.T) {
	passport, credentials, _ := newPassport(t)
	credentials.EXPECT().Find(gomock.Any(), "company").Return(nil, nil)

	for _, test := range []struct {
		passport *Passport
		company  string
	}{{nil, "company"}, {passport, ""}, {passport, "company"}} {
		bank, clientID, err := test.passport.OfCompany(ctx, test.company)
		require.NoError(t, err)
		assert.Nil(t, bank)
		assert.Empty(t, clientID)
	}
}

// TestOfCompanyFailures tests that a credential that does not work never becomes "use the paid one".
func TestOfCompanyFailures(t *testing.T) {
	passport, credentials, bank := newPassport(t)

	credentials.EXPECT().Find(gomock.Any(), "company").Return(nil, errDown)

	_, _, err := passport.OfCompany(ctx, "company")
	require.ErrorIs(t, err, errDown)

	credentials.EXPECT().Find(gomock.Any(), "company").Return(&domain.PluggyCredential{ClientID: "client"}, nil).Times(2)
	bank.EXPECT().Authenticate(gomock.Any()).Return(fmt.Errorf("%w: status 401", domain.ErrPluggyCredential))

	_, _, err = passport.OfCompany(ctx, "company")
	require.ErrorIs(t, err, ErrCredentialRefused)

	bank.EXPECT().Authenticate(gomock.Any()).Return(errDown)

	_, _, err = passport.OfCompany(ctx, "company")
	require.ErrorIs(t, err, errDown)
}

func TestOfConnection(t *testing.T) {
	passport, credentials, bank := newPassport(t)
	credentials.EXPECT().Find(gomock.Any(), "company").Return(&domain.PluggyCredential{ClientID: "client"}, nil).Times(2)
	bank.EXPECT().Authenticate(gomock.Any()).Return(nil).Times(2)

	found, err := passport.OfConnection(ctx, "company", "client")
	require.NoError(t, err)
	assert.Equal(t, bank, found)

	_, err = passport.OfConnection(ctx, "company", "former")
	require.ErrorIs(t, err, ErrCredentialGone)

	credentials.EXPECT().Find(gomock.Any(), "company").Return(nil, nil)

	_, err = passport.OfConnection(ctx, "company", "client")
	require.ErrorIs(t, err, ErrCredentialGone)
}
