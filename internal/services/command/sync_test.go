package command

import (
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSyncTransactions tests what is counted of a sync on request, page by page.
func TestSyncTransactions(t *testing.T) {
	from, to := now.AddDate(0, 0, -7), now
	input := SyncTransactionsInput{CompanyID: companyA, BankAccountID: "acc", FromDate: from, ToDate: to}

	conn := connected("ACTIVE")
	conn.ReconciliationEnabled = true

	b := newBench(t)
	b.connections.EXPECT().FindByAccount(whatever, "acc").Return(conn, nil)
	b.provider.EXPECT().FetchTransactions(whatever, "acc", from, to, 1, 100).
		Return(&domain.TransactionPage{TotalPages: 2, Transactions: []domain.BankTransaction{line("d", "-5", now), line("c", "10", now), line("known", "1", now)}}, nil)
	b.provider.EXPECT().FetchTransactions(whatever, "acc", from, to, 2, 100).
		Return(&domain.TransactionPage{TotalPages: 2, Transactions: []domain.BankTransaction{line("refused", "-9", now)}}, nil)
	b.isNew("d", domain.TxStatusPostedDirect)
	b.isNew("c", domain.TxStatusAwaitingReconciliation)
	b.transactions.EXPECT().IsProcessed(whatever, "known").Return(true, nil)
	b.transactions.EXPECT().IsProcessed(whatever, "refused").Return(false, nil)
	b.ledger.EXPECT().PostDoubleEntryTransaction(whatever, line("refused", "-9", now), "@sub").Return(domain.ErrConflict)

	result, err := b.uc.SyncTransactions(ctx, input)
	require.NoError(t, err)
	assert.Equal(t, SyncResult{RecordsFetched: 4, RecordsPosted: 1, RecordsHeld: 1, RecordsSkipped: 1, RecordsFailed: 1}, result)

	// A provider that does not say how many pages there are ends with an empty one.
	b.connections.EXPECT().FindByAccount(whatever, "acc").Return(conn, nil).Times(2)
	b.provider.EXPECT().FetchTransactions(whatever, "acc", from, to, 1, 100).Return(&domain.TransactionPage{Transactions: []domain.BankTransaction{line("known", "1", now)}}, nil)
	b.transactions.EXPECT().IsProcessed(whatever, "known").Return(true, nil)
	b.provider.EXPECT().FetchTransactions(whatever, "acc", from, to, 2, 100).Return(nil, nil)

	result, err = b.uc.SyncTransactions(ctx, input)
	require.NoError(t, err)
	assert.Equal(t, SyncResult{RecordsFetched: 1, RecordsSkipped: 1}, result)

	b.provider.EXPECT().FetchTransactions(whatever, "acc", from, to, 1, 100).Return(nil, errDown)

	_, err = b.uc.SyncTransactions(ctx, input)
	require.ErrorIs(t, err, errDown)
}

// TestFindSyncConnection tests that only an account that is connected, by the company, can be synced.
func TestFindSyncConnection(t *testing.T) {
	b := newBench(t)

	for name, tc := range map[string]struct {
		company string
		stored  *domain.BankConnection
		found   bool
	}{
		"its own":            {companyA, connected("ACTIVE"), true},
		"internal caller":    {"", connected("LOGIN_ERROR"), true},
		"of another company": {companyB, connected("ACTIVE"), false},
		"closed":             {companyA, connected(domain.ConnectionClosed), false},
		"never connected":    {companyA, nil, false},
	} {
		b.connections.EXPECT().FindByAccount(whatever, "acc").Return(tc.stored, nil)

		conn, err := b.uc.FindSyncConnection(ctx, tc.company, "acc")
		assert.Equal(t, tc.found, err == nil, name)

		if !tc.found {
			require.ErrorIs(t, err, ErrSyncConnectionNotFound, name)
			assert.Nil(t, conn)
		}
	}

	b.connections.EXPECT().FindByAccount(whatever, "acc").Return(nil, errDown)

	_, err := b.uc.SyncTransactions(ctx, SyncTransactionsInput{BankAccountID: "acc"})
	require.ErrorIs(t, err, errDown)
}

// synced runs a sync of the worker and returns the checkpoint it saved.
func (b *bench) synced(t *testing.T, conn *domain.BankConnection, before *domain.SyncCheckpoint) *domain.SyncCheckpoint {
	t.Helper()

	var saved *domain.SyncCheckpoint

	b.checkpoints.EXPECT().Find(whatever, "conn").Return(before, nil)
	b.checkpoints.EXPECT().Save(whatever, whatever).Do(func(_ any, cp *domain.SyncCheckpoint) { saved = cp }).Return(nil)
	require.NoError(t, b.uc.SyncConnection(ctx, *conn))

	return saved
}

// TestSyncConnection tests that the next sync goes on from the last line, and what is counted.
func TestSyncConnection(t *testing.T) {
	conn := connected("ACTIVE")
	conn.ReconciliationEnabled = true
	last := now.AddDate(0, 0, -2)

	b := newBench(t)
	b.uc.Options.Lookback = 24 * time.Hour
	b.provider.EXPECT().FetchTransactions(whatever, "acc", last.AddDate(0, 0, -1), now, 1, 100).
		Return(onePage(line("known", "1", now), line("d", "-5", last.Add(time.Hour)), line("c", "10", last.Add(2*time.Hour))), nil)
	b.transactions.EXPECT().IsProcessed(whatever, "known").Return(true, nil)
	b.isNew("d", domain.TxStatusPostedDirect)
	b.isNew("c", domain.TxStatusAwaitingReconciliation)

	assert.Equal(t, &domain.SyncCheckpoint{
		ConnectionID: "conn", LastBookingDate: last.Add(2 * time.Hour), Status: domain.SyncSuccess, RecordsSynced: 2, LastSyncedAt: now,
	}, b.synced(t, conn, &domain.SyncCheckpoint{LastBookingDate: last}))

	b.provider.EXPECT().FetchTransactions(whatever, "acc", whatever, now, 1, 100).Return(nil, nil)
	assert.Equal(t, last, b.synced(t, conn, &domain.SyncCheckpoint{LastBookingDate: last}).LastBookingDate, "the lookback is for one cycle only")
}

// TestSyncConnectionStart tests the first day asked for of a connection without lines.
func TestSyncConnectionStart(t *testing.T) {
	b := newBench(t)

	for want, conn := range map[time.Time]*domain.BankConnection{now.AddDate(0, 0, -10): opened("0"), now.AddDate(0, -3, 0): connected("ACTIVE")} {
		b.provider.EXPECT().FetchTransactions(whatever, "acc", want, now, 1, 100).Return(nil, nil).Times(2)
		assert.Equal(t, want, b.synced(t, conn, nil).LastBookingDate)
		assert.Equal(t, want, b.synced(t, conn, &domain.SyncCheckpoint{Status: domain.SyncIdle}).LastBookingDate)
	}
}

// TestSyncConnectionAsksAgain tests that the checkpoint does not move past a line that Midaz refused, such as a debit above the
// balance, or that the bank has not settled: it would never be asked for again.
func TestSyncConnectionAsksAgain(t *testing.T) {
	early, later := now.AddDate(0, 0, -5), now.AddDate(0, 0, -1)
	before := &domain.SyncCheckpoint{LastBookingDate: now.AddDate(0, 0, -6)}

	b := newBench(t)
	b.provider.EXPECT().FetchTransactions(whatever, "acc", whatever, now, 1, 100).Return(onePage(line("c", "10", later), line("refused", "-99", early)), nil)
	b.isNew("c", domain.TxStatusPostedDirect)
	b.transactions.EXPECT().IsProcessed(whatever, "refused").Return(false, nil)
	b.ledger.EXPECT().PostDoubleEntryTransaction(whatever, line("refused", "-99", early), "@sub").Return(domain.ErrConflict)

	saved := b.synced(t, connected("ACTIVE"), before)
	assert.Equal(t, early, saved.LastBookingDate)
	assert.Equal(t, domain.SyncFailed, saved.Status)

	b.provider.EXPECT().FetchTransactions(whatever, "acc", whatever, now, 1, 100).
		Return(onePage(pending(line("p2", "1", later)), pending(line("p", "1", early)), line("c", "10", later)), nil)
	b.isNew("c", domain.TxStatusPostedDirect)

	saved = b.synced(t, connected("ACTIVE"), before)
	assert.Equal(t, early, saved.LastBookingDate)
	assert.Equal(t, domain.SyncSuccess, saved.Status, "a line that is not settled is not a failure")
}

// TestSyncConnectionFailures tests that a sync that failed is shown as such, and does not move the checkpoint.
func TestSyncConnectionFailures(t *testing.T) {
	last := now.AddDate(0, 0, -2)

	b := newBench(t)
	b.transactions.EXPECT().IsProcessed(whatever, "opening-conn").Return(false, errDown)
	b.provider.EXPECT().FetchTransactions(whatever, "acc", whatever, now, 1, 100).Return(nil, errDown)

	saved := b.synced(t, opened("100"), &domain.SyncCheckpoint{LastBookingDate: last})
	assert.Equal(t, domain.SyncFailed, saved.Status)
	assert.Equal(t, last, saved.LastBookingDate)

	b.checkpoints.EXPECT().Find(whatever, "conn").Return(nil, errDown)
	require.ErrorIs(t, b.uc.SyncConnection(ctx, *connected("ACTIVE")), errDown)

	b.checkpoints.EXPECT().Find(whatever, "conn").Return(nil, nil)
	b.provider.EXPECT().FetchTransactions(whatever, "acc", whatever, now, 1, 100).Return(nil, nil)
	b.checkpoints.EXPECT().Save(whatever, whatever).Return(errDown)
	require.ErrorIs(t, b.uc.SyncConnection(ctx, *connected("ACTIVE")), errDown)
}
