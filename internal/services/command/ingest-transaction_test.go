package command

import (
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// isNew expects a line that was not ingested, is posted to Midaz and is recorded.
func (b *bench) isNew(id, status string) *gomock.Call {
	is := gomock.Cond(func(tx domain.BankTransaction) bool { return tx.ID == id })

	return b.transactions.EXPECT().Create(whatever, gomock.Cond(func(r *domain.ProcessedTransaction) bool {
		return r.BankTransactionID == id && r.Status == status && r.MidazTransactionCode == "OFP-"+id && (r.ResolvedAt == nil) == (status == domain.TxStatusAwaitingReconciliation)
	})).After(b.ledger.EXPECT().PostDoubleEntryTransaction(whatever, is, "@sub").After(b.transactions.EXPECT().IsProcessed(whatever, id).Return(false, nil)).Return(nil)).Return(nil)
}

func opened(balance string) *domain.BankConnection {
	conn := connected("ACTIVE")
	conn.OpeningAt, conn.OpeningBalance = ptr(now.AddDate(0, 0, -10)), ptr(money(balance))

	return conn
}

// TestIngest tests what is recorded of a line, and that a deposit that awaits the reconciler is already in Midaz.
func TestIngest(t *testing.T) {
	credit, debit := line("c", "10", now), line("d", "-3", now)

	reconciled := connected("ACTIVE")
	reconciled.ReconciliationEnabled = true

	b := newBench(t)
	b.transactions.EXPECT().IsProcessed(whatever, "c").Return(false, nil)
	b.ledger.EXPECT().PostDoubleEntryTransaction(whatever, credit, "@sub").Return(nil)
	b.transactions.EXPECT().Create(whatever, &domain.ProcessedTransaction{
		ConnectionID: "conn", BankTransactionID: "c", MidazTransactionCode: "OFP-c", Amount: credit.Amount, CreditDebit: "CREDITO",
		Status: domain.TxStatusAwaitingReconciliation, SourceAccountAlias: "@external/BRL", BookingDate: now, Transaction: &credit, SyncedAt: now,
	}).Return(nil)

	outcome, err := (&ingestion{uc: b.uc, conn: reconciled}).ingest(ctx, credit)
	require.NoError(t, err)
	assert.Equal(t, ingestAwaiting, outcome)

	// Only deposits await, and only when the reconciliation is on.
	for conn, tx := range map[*domain.BankConnection]domain.BankTransaction{reconciled: debit, connected("ACTIVE"): credit} {
		b.isNew(tx.ID, domain.TxStatusPostedDirect)

		outcome, err = (&ingestion{uc: b.uc, conn: conn}).ingest(ctx, tx)
		require.NoError(t, err)
		assert.Equal(t, ingestPosted, outcome)
	}
}

// TestIngestSkips tests the lines that do not go to Midaz.
func TestIngestSkips(t *testing.T) {
	b := newBench(t)
	lines := &ingestion{uc: b.uc, conn: opened("0")}

	outcome, err := lines.ingest(ctx, pending(line("p", "10", now)))
	require.NoError(t, err)
	assert.Equal(t, ingestSkippedPending, outcome)

	outcome, err = lines.ingest(ctx, line("o", "10", now.AddDate(0, 0, -11)))
	require.NoError(t, err)
	assert.Equal(t, ingestSkippedBeforeOpening, outcome, "the opening balance already includes it")

	b.transactions.EXPECT().IsProcessed(whatever, "c").Return(true, nil)

	outcome, err = lines.ingest(ctx, line("c", "10", now))
	require.NoError(t, err)
	assert.Equal(t, ingestSkippedDuplicate, outcome)
}

// TestIngestFailures tests that a line Midaz refused is not recorded, so that it is asked for again.
func TestIngestFailures(t *testing.T) {
	b := newBench(t)
	lines := &ingestion{uc: b.uc, conn: connected("ACTIVE")}
	tx := line("c", "10", now)

	b.transactions.EXPECT().IsProcessed(whatever, "c").Return(false, errDown)

	outcome, err := lines.ingest(ctx, tx)
	require.ErrorIs(t, err, errDown)
	assert.Empty(t, outcome)

	b.transactions.EXPECT().IsProcessed(whatever, "c").Return(false, nil).Times(2)
	b.ledger.EXPECT().PostDoubleEntryTransaction(whatever, tx, "@sub").Return(errDown)

	outcome, err = lines.ingest(ctx, tx)
	require.ErrorIs(t, err, errDown)
	assert.Empty(t, outcome)

	b.ledger.EXPECT().PostDoubleEntryTransaction(whatever, tx, "@sub").Return(nil)
	b.transactions.EXPECT().Create(whatever, whatever).Return(errDown)

	outcome, err = lines.ingest(ctx, tx)
	require.ErrorIs(t, err, errDown)
	assert.Equal(t, ingestPosted, outcome, "it is in Midaz")
}

// TestPostOpeningBalance tests that it goes to Midaz before any line, once, and that no line goes without it.
func TestPostOpeningBalance(t *testing.T) {
	b := newBench(t)
	lines := &ingestion{uc: b.uc, conn: opened("100.5")}

	b.transactions.EXPECT().IsProcessed(whatever, "opening-conn").Return(false, errDown)

	_, err := lines.ingest(ctx, line("c", "10", now))
	require.ErrorContains(t, err, "opening balance")

	gomock.InOrder(b.isNew("opening-conn", domain.TxStatusPostedDirect), b.isNew("c", domain.TxStatusPostedDirect), b.isNew("d", domain.TxStatusPostedDirect))

	for _, tx := range []domain.BankTransaction{line("c", "10", now), line("d", "-3", now)} {
		_, err = lines.ingest(ctx, tx)
		require.NoError(t, err)
	}

	for _, balance := range []string{"0", "-5"} { // a Midaz account can not go below zero
		require.NoError(t, (&ingestion{uc: b.uc, conn: opened(balance)}).postOpeningBalance(ctx))
	}
}

// TestPostUnposted tests that a deposit that fails does not stop the others.
func TestPostUnposted(t *testing.T) {
	b := newBench(t)
	tx := line("ok", "10", now)

	b.transactions.EXPECT().FindUnposted(whatever).Return([]domain.ProcessedTransaction{
		{BankTransactionID: "empty"},
		{BankTransactionID: "orphan", ConnectionID: "gone", Transaction: &tx},
		{BankTransactionID: "unread", ConnectionID: "down", Transaction: &tx},
		{BankTransactionID: "refused", ConnectionID: "conn", Transaction: ptr(line("refused", "1", now))},
		{BankTransactionID: "ok", ConnectionID: "conn", Transaction: &tx},
	}, nil)
	b.connections.EXPECT().Find(whatever, "gone").Return(nil, nil)
	b.connections.EXPECT().Find(whatever, "down").Return(nil, errDown)
	b.connections.EXPECT().Find(whatever, "conn").Return(connected("ACTIVE"), nil).Times(2)
	b.ledger.EXPECT().PostDoubleEntryTransaction(whatever, line("refused", "1", now), "@sub").Return(domain.ErrConflict)
	b.ledger.EXPECT().PostDoubleEntryTransaction(whatever, tx, "@sub").Return(nil)
	b.transactions.EXPECT().SetPosted(whatever, "ok", "OFP-ok", "@external/BRL").Return(nil)

	assert.EqualError(t, b.uc.PostUnposted(ctx),
		"empty: no stored payload\norphan: bank connection gone not found\nunread: connection refused\nrefused: conflict")

	b.transactions.EXPECT().FindUnposted(whatever).Return(nil, errDown)
	require.ErrorIs(t, b.uc.PostUnposted(ctx), errDown)
}
