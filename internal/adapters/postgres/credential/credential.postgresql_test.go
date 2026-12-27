package credential

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const company = "aaaaaaaa-0000-4000-8000-000000000001"

var errDown = errors.New("connection refused")

func repository(t *testing.T) (*PostgreSQLRepository, sqlmock.Sqlmock, *vault.Vault) {
	t.Helper()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, mock.ExpectationsWereMet()) })

	key, err := vault.New(strings.Repeat("0a", 32))
	require.NoError(t, err)

	return NewPostgreSQLRepository(db, key), mock, key
}

// TestFind tests that the secret is opened, and that one that does not open is an error and not a company without credential.
func TestFind(t *testing.T) {
	repo, mock, key := repository(t)
	at := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	sealed, err := key.Seal(company, "secret")
	require.NoError(t, err)

	row := func(secret []byte) *sqlmock.Rows {
		return sqlmock.NewRows([]string{"client_id", "client_secret", "updated_at"}).AddRow("client", secret, at)
	}

	mock.ExpectQuery("FROM pluggy_credentials").WithArgs(company).WillReturnRows(row(sealed))

	found, err := repo.Find(context.Background(), company)
	require.NoError(t, err)
	assert.Equal(t, &domain.PluggyCredential{CompanyID: company, ClientID: "client", ClientSecret: "secret", UpdatedAt: at}, found)

	mock.ExpectQuery("SELECT").WillReturnRows(row([]byte("other")))

	_, err = repo.Find(context.Background(), company)
	require.ErrorIs(t, err, vault.ErrDamaged)

	mock.ExpectQuery("SELECT").WillReturnRows(sqlmock.NewRows([]string{"client_id", "client_secret", "updated_at"}))

	found, err = repo.Find(context.Background(), company)
	require.NoError(t, err)
	assert.Nil(t, found)

	mock.ExpectQuery("SELECT").WillReturnError(errDown)

	_, err = repo.Find(context.Background(), company)
	require.ErrorIs(t, err, errDown)
}

// TestChange tests that the credential changes together with the connections that depended on the other one, or not at all.
func TestChange(t *testing.T) {
	repo, mock, _ := repository(t)

	for name, change := range map[string]struct {
		run  func() error
		kept string // the application whose connections stay
	}{
		"INSERT": {func() error {
			return repo.Save(context.Background(), &domain.PluggyCredential{CompanyID: company, ClientID: "client", ClientSecret: "secret"})
		}, "client"},
		"DELETE": {func() error { return repo.Delete(context.Background(), company) }, ""},
	} {
		done := sqlmock.NewResult(0, 1)

		mock.ExpectBegin()
		mock.ExpectExec(name).WillReturnResult(done)
		mock.ExpectExec("UPDATE bank_connections").WithArgs(company, change.kept, domain.ConnectionClosed, sqlmock.AnyArg()).WillReturnResult(done)
		mock.ExpectCommit()
		require.NoError(t, change.run(), name)

		mock.ExpectBegin().WillReturnError(errDown)
		require.ErrorIs(t, change.run(), errDown, name)

		mock.ExpectBegin()
		mock.ExpectExec(name).WillReturnError(errDown)
		mock.ExpectRollback()
		require.ErrorIs(t, change.run(), errDown, name)

		mock.ExpectBegin()
		mock.ExpectExec(name).WillReturnResult(done)
		mock.ExpectExec("UPDATE").WillReturnError(errDown)
		mock.ExpectRollback()
		require.ErrorIs(t, change.run(), errDown, name)

		mock.ExpectBegin()
		mock.ExpectExec(name).WillReturnResult(done)
		mock.ExpectExec("UPDATE").WillReturnResult(done)
		mock.ExpectCommit().WillReturnError(errDown)
		require.ErrorIs(t, change.run(), errDown, name)
	}
}

func TestWithoutKey(t *testing.T) {
	repo := NewPostgreSQLRepository(nil, nil)
	assert.False(t, repo.Available())
	require.ErrorIs(t, repo.Save(context.Background(), &domain.PluggyCredential{}), vault.ErrNoKey)
}
