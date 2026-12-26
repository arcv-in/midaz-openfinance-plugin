package checkpoint

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const company = "aaaaaaaa-0000-4000-8000-000000000001"

var (
	errDown = errors.New("connection refused")
	day     = time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	synced  = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
)

func repository(t *testing.T) (*PostgreSQLRepository, sqlmock.Sqlmock) {
	t.Helper()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, mock.ExpectationsWereMet()) })

	return NewPostgreSQLRepository(db), mock
}

// TestFind tests a checkpoint with its dates, one that never synced and a connection without any.
func TestFind(t *testing.T) {
	repo, mock := repository(t)
	rows := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{"id", "connection_id", "last_booking_date", "pagination_key", "status", "records_synced", "last_synced_at"})
	}

	mock.ExpectQuery("FROM sync_checkpoints").WithArgs("conn").WillReturnRows(rows().AddRow("cp", "conn", day, "", "SUCCESS", 3, synced))

	cp, err := repo.Find(context.Background(), "conn")
	require.NoError(t, err)
	assert.Equal(t, &domain.SyncCheckpoint{ID: "cp", ConnectionID: "conn", LastBookingDate: day, Status: domain.SyncSuccess, RecordsSynced: 3, LastSyncedAt: synced}, cp)

	mock.ExpectQuery("SELECT").WillReturnRows(rows().AddRow("cp", "conn", nil, "", "IDLE", 0, nil))

	cp, err = repo.Find(context.Background(), "conn")
	require.NoError(t, err)
	assert.True(t, cp.LastBookingDate.IsZero())
	assert.True(t, cp.LastSyncedAt.IsZero())

	mock.ExpectQuery("SELECT").WillReturnRows(rows())

	cp, err = repo.Find(context.Background(), "conn")
	require.NoError(t, err)
	assert.Nil(t, cp)

	mock.ExpectQuery("SELECT").WillReturnError(errDown)

	_, err = repo.Find(context.Background(), "conn")
	require.ErrorIs(t, err, errDown)
}

// TestSave tests that the id and the date are filled in.
func TestSave(t *testing.T) {
	repo, mock := repository(t)
	cp := &domain.SyncCheckpoint{ConnectionID: "conn", LastBookingDate: day, Status: domain.SyncFailed, RecordsSynced: 2}

	mock.ExpectExec("INSERT INTO sync_checkpoints").
		WithArgs(sqlmock.AnyArg(), "conn", day, "", "FAILED", 2, sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.Save(context.Background(), cp))
	assert.NotEmpty(t, cp.ID)
	assert.False(t, cp.LastSyncedAt.IsZero())

	mock.ExpectExec("INSERT").WithArgs(cp.ID, "conn", day, "", "FAILED", 2, sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnError(errDown)
	require.ErrorIs(t, repo.Save(context.Background(), cp), errDown)
}

// TestFindSummary tests the counts of one company, and of all of them before any sync.
func TestFindSummary(t *testing.T) {
	repo, mock := repository(t)
	rows := func() *sqlmock.Rows { return sqlmock.NewRows([]string{"conns", "lines", "failed", "last"}) }

	mock.ExpectQuery("FROM bank_connections").WithArgs(company).WillReturnRows(rows().AddRow(2, 30, 1, synced))

	summary, err := repo.FindSummary(context.Background(), company)
	require.NoError(t, err)
	assert.Equal(t, &domain.SyncSummary{AccountsTracked: 2, TotalTransactions: 30, FailedConnections: 1, LastSyncAt: &synced}, summary)

	mock.ExpectQuery("SELECT").WithArgs(nil).WillReturnRows(rows().AddRow(0, 0, 0, nil))

	summary, err = repo.FindSummary(context.Background(), "")
	require.NoError(t, err)
	assert.Equal(t, &domain.SyncSummary{}, summary)

	mock.ExpectQuery("SELECT").WillReturnError(errDown)

	_, err = repo.FindSummary(context.Background(), "")
	require.ErrorIs(t, err, errDown)
}
