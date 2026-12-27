package connection

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const company = "aaaaaaaa-0000-4000-8000-000000000001"

var (
	errDown = errors.New("connection refused")
	created = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	opening = decimal.RequireFromString("18432.55")
	whole   = domain.BankConnection{
		ID: "conn", CompanyID: company, Provider: "pluggy", BankCompe: "Itaú", BankAccountID: "acc", MidazAccountAlias: "@bank",
		MotherAccountID: "mother", MotherAccountAlias: "@mother", ReconciliationEnabled: true, ReconciliationReceivablesAccount: "@receivables",
		ConsentID: "item", AccessToken: "token", RefreshToken: "refresh", TokenExpiresAt: created, Status: "ACTIVE",
		CreatedAt: created, UpdatedAt: created, OpeningAt: &created, OpeningBalance: &opening, PluggyClientID: "client",
	}
)

func repository(t *testing.T) (*PostgreSQLRepository, sqlmock.Sqlmock) {
	t.Helper()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, mock.ExpectationsWereMet()) })

	return NewPostgreSQLRepository(db), mock
}

func rows(values ...[]driver.Value) *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"id", "provider", "bank_compe", "bank_account_id", "midaz_account_alias", "mother_account_id", "mother_account_alias", "reconciliation_enabled",
		"reconciliation_receivables_account", "consent_id", "access_token", "refresh_token", "token_expires_at", "status", "created_at", "updated_at",
		"company_id", "opening_at", "opening_balance", "pluggy_client_id",
	}).AddRows(values...)
}

func stored() []driver.Value {
	return []driver.Value{"conn", "pluggy", "Itaú", "acc", "@bank", "mother", "@mother", true, "@receivables", "item", "token", "refresh", created,
		"ACTIVE", created, created, company, created, "18432.55", "client"}
}

// TestSave tests that the id and the dates are filled in, and that a connection of nobody has no company.
func TestSave(t *testing.T) {
	repo, mock := repository(t)
	conn := whole

	mock.ExpectExec("INSERT INTO bank_connections").WithArgs("conn", "pluggy", "Itaú", "acc", "@bank", "mother", "@mother", true, "@receivables",
		"item", "token", "refresh", created, "ACTIVE", created, sqlmock.AnyArg(), company, created, "18432.55", "client").WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.Save(context.Background(), &conn))
	assert.True(t, conn.UpdatedAt.After(created))

	conn = domain.BankConnection{}

	mock.ExpectExec("INSERT").WithArgs(sqlmock.AnyArg(), "", "", "", "", "", "", false, "", "", "", "", time.Time{}, "", sqlmock.AnyArg(), sqlmock.AnyArg(), nil, nil, nil, nil).
		WillReturnError(errDown)
	require.ErrorIs(t, repo.Save(context.Background(), &conn), errDown)
	assert.NotEmpty(t, conn.ID)
	assert.False(t, conn.CreatedAt.IsZero())
}

// TestFind tests a whole connection, one from before companies existed and what is not there.
func TestFind(t *testing.T) {
	repo, mock := repository(t)
	mock.ExpectQuery(`FROM bank_connections WHERE id = \$1 LIMIT 1`).WithArgs("conn").WillReturnRows(rows(stored()))

	conn, err := repo.Find(context.Background(), "conn")
	require.NoError(t, err)
	assert.Equal(t, &whole, conn)

	old := stored()
	old[5], old[6], old[8], old[16], old[17], old[18], old[19] = nil, nil, nil, nil, nil, nil, nil

	mock.ExpectQuery(`WHERE bank_account_id = \$1 OR id = \$1`).WithArgs("acc").WillReturnRows(rows(old))

	conn, err = repo.FindByAccount(context.Background(), "acc")
	require.NoError(t, err)
	assert.Empty(t, conn.CompanyID)
	assert.Empty(t, conn.PluggyClientID)
	assert.Nil(t, conn.OpeningBalance)

	mock.ExpectQuery("SELECT").WillReturnRows(rows())

	conn, err = repo.Find(context.Background(), "conn")
	require.NoError(t, err)
	assert.Nil(t, conn)

	mock.ExpectQuery("SELECT").WillReturnError(errDown)

	_, err = repo.FindByAccount(context.Background(), "conn")
	require.ErrorIs(t, err, errDown)
}

// TestFindLists tests the connections to sync, and the ones that can be connected again.
func TestFindLists(t *testing.T) {
	repo, mock := repository(t)
	mock.ExpectQuery("FROM bank_connections WHERE status = 'ACTIVE'").WillReturnRows(rows(stored()))

	conns, err := repo.FindActive(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []domain.BankConnection{whole}, conns)

	mock.ExpectQuery("ORDER BY updated_at DESC").WithArgs(domain.ConnectionClosed, domain.ConnectionDisconnected, company).WillReturnRows(rows(stored()))

	conns, err = repo.FindOver(context.Background(), company)
	require.NoError(t, err)
	assert.Equal(t, []domain.BankConnection{whole}, conns)
}

// TestFindOverviews tests that a connection that never synced has no date.
func TestFindOverviews(t *testing.T) {
	repo, mock := repository(t)
	columns := []string{"id", "company", "provider", "bank", "account", "alias", "mother", "reconciliation", "consent", "client", "status", "created", "sync", "last"}

	mock.ExpectQuery("FROM bank_connections").WithArgs(company).WillReturnRows(sqlmock.NewRows(columns).
		AddRow("a", company, "pluggy", "Itaú", "acc", "@bank", "@mother", true, "item", "client", "ACTIVE", created, "SUCCESS", created).
		AddRow("b", "", "pluggy", "Itaú", "acc2", "@bank2", "", false, "", "", "CLOSED", created, "", nil))

	overviews, err := repo.FindOverviews(context.Background(), company)
	require.NoError(t, err)
	assert.Equal(t, []domain.ConnectionOverview{
		{ID: "a", CompanyID: company, Provider: "pluggy", BankName: "Itaú", BankAccountID: "acc", MidazAccountAlias: "@bank", MotherAccountAlias: "@mother",
			ReconciliationEnabled: true, ConsentID: "item", PluggyClientID: "client", Status: "ACTIVE", CreatedAt: created, LastSyncStatus: "SUCCESS", LastSyncAt: &created},
		{ID: "b", Provider: "pluggy", BankName: "Itaú", BankAccountID: "acc2", MidazAccountAlias: "@bank2", Status: "CLOSED", CreatedAt: created},
	}, overviews)
}

// TestIsConsentShared tests that only connections that are not over count.
func TestIsConsentShared(t *testing.T) {
	repo, mock := repository(t)
	mock.ExpectQuery("SELECT EXISTS").WithArgs("item", "conn", domain.ConnectionClosed, domain.ConnectionDisconnected).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))

	shared, err := repo.IsConsentShared(context.Background(), "item", "conn")
	require.NoError(t, err)
	assert.True(t, shared)

	mock.ExpectQuery("SELECT").WillReturnError(errDown)

	_, err = repo.IsConsentShared(context.Background(), "item", "conn")
	require.ErrorIs(t, err, errDown)
}

// TestUpdateStatus tests that the events of Pluggy, which only carry the item ID, find the connections by the consent, and
// do not touch the one the merchant closed.
func TestUpdateStatus(t *testing.T) {
	repo, mock := repository(t)
	mock.ExpectExec(`UPDATE bank_connections SET status = \$1, updated_at = \$2 WHERE .*consent_id = \$3\) AND status <> \$4`).
		WithArgs("ACTIVE", sqlmock.AnyArg(), "item", domain.ConnectionClosed).WillReturnResult(sqlmock.NewResult(0, 2))
	require.NoError(t, repo.UpdateStatus(context.Background(), "item", "ACTIVE"))

	mock.ExpectExec("UPDATE").WillReturnError(errDown)
	require.ErrorIs(t, repo.UpdateStatus(context.Background(), "item", "ACTIVE"), errDown)
}

// TestReopen tests that the new ids and the lines that repeat are stored together, or not at all.
func TestReopen(t *testing.T) {
	repo, mock := repository(t)
	conn := whole
	reopen := func() error { return repo.Reopen(context.Background(), &conn, []string{"x", "y"}) }

	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO repeated_bank_lines").WithArgs(`{"x","y"}`, "conn").WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec("UPDATE bank_connections").WithArgs("conn", "acc", "item", "ACTIVE", created, sqlmock.AnyArg(), "client").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	require.NoError(t, reopen())

	mock.ExpectBegin().WillReturnError(errDown)
	require.ErrorIs(t, reopen(), errDown)

	mock.ExpectBegin()
	mock.ExpectExec("INSERT").WillReturnError(errDown)
	mock.ExpectRollback()
	require.ErrorIs(t, reopen(), errDown)

	mock.ExpectBegin()
	mock.ExpectExec("INSERT").WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec("UPDATE").WillReturnError(errDown)
	mock.ExpectRollback()
	require.ErrorIs(t, reopen(), errDown)

	mock.ExpectBegin()
	mock.ExpectExec("INSERT").WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec("UPDATE").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit().WillReturnError(errDown)
	require.ErrorIs(t, reopen(), errDown)
}
