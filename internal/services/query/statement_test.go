package query

import (
	"context"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func december(day int) time.Time { return time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC) }

func moved(id, direction, amount, description string, at time.Time) domain.LedgerLine {
	return domain.LedgerLine{BankTransactionID: id, MidazTransactionID: "midaz-" + id, Direction: direction, Amount: money(amount), BookedAt: at, Description: description}
}

// withStatement gives the bench two accounts with lines in Midaz.
func withStatement(b *bench) {
	b.connections.EXPECT().FindOverviews(whatever, whatever).DoAndReturn(func(context.Context, string) ([]domain.ConnectionOverview, error) {
		return []domain.ConnectionOverview{overview("a", "one", "ACTIVE"), overview("b", "two", "CLOSED")}, nil
	}).AnyTimes()
	b.ledger.EXPECT().ListBankLines(whatever, "@a", whatever, whatever).Return([]domain.LedgerLine{
		moved("opening-a", "CREDIT", "100", "Saldo inicial", december(1)), moved("pix", "CREDIT", "50", "PIX recebido", december(2).Add(3*time.Hour)),
		moved("rent", "DEBIT", "30", "Aluguel", december(5)),
	}, nil).AnyTimes()
	b.ledger.EXPECT().ListBankLines(whatever, "@b", whatever, whatever).Return([]domain.LedgerLine{
		{BankTransactionID: "ted", Direction: "CREDIT", Amount: money("7"), BookedAt: december(5), Description: "TED", CounterpartyName: "Loja Beta", PaymentType: "TED", MidazTransactionID: "midaz-ted"},
	}, nil).AnyTimes()
}

// TestGetTransactions tests the filters, the totals of every line that fits and not only of the page, and the order.
func TestGetTransactions(t *testing.T) {
	b := newBench(t)
	withStatement(b)
	b.transactions.EXPECT().FindByIDs(whatever, whatever).Return(nil, nil).AnyTimes()

	for name, tc := range map[string]struct {
		filter        domain.StatementFilter
		ids           []string
		credit, debit string
		count         int
	}{
		"everything":             {domain.StatementFilter{}, []string{"ted", "rent", "pix", "opening-a"}, "57", "30", 4},
		"one account":            {domain.StatementFilter{ConnectionID: "b"}, []string{"ted"}, "7", "0", 1},
		"unknown account":        {domain.StatementFilter{ConnectionID: "z"}, nil, "0", "0", 0},
		"debits":                 {domain.StatementFilter{Direction: "DEBIT"}, []string{"rent"}, "0", "30", 1},
		"by description":         {domain.StatementFilter{Search: "ALUG"}, []string{"rent"}, "0", "30", 1},
		"by counterparty":        {domain.StatementFilter{Search: "beta"}, []string{"ted"}, "7", "0", 1},
		"from a day":             {domain.StatementFilter{From: ptr(december(5))}, []string{"ted", "rent"}, "7", "30", 2},
		"until a day":            {domain.StatementFilter{To: ptr(december(2))}, []string{"pix", "opening-a"}, "50", "0", 2},
		"second page":            {domain.StatementFilter{Limit: 1, Offset: 1}, []string{"rent"}, "57", "30", 4},
		"past the end":           {domain.StatementFilter{Offset: 9}, nil, "57", "30", 4},
		"too many at once":       {domain.StatementFilter{Limit: 9999, Offset: -1}, []string{"ted", "rent", "pix", "opening-a"}, "57", "30", 4},
		"days that do not exist": {domain.StatementFilter{From: ptr(december(30)), To: ptr(december(1))}, nil, "0", "0", 0},
	} {
		t.Run(name, func(t *testing.T) {
			lines, totals, err := b.uc.GetTransactions(ctx, tc.filter)
			require.NoError(t, err)

			var ids []string
			for _, l := range lines {
				ids = append(ids, l.ID)
			}

			assert.Equal(t, tc.ids, ids)
			assert.Equal(t, tc.count, totals.Count)
			assert.Equal(t, tc.credit, totals.Credit.String(), "the opening balance is not money that came in")
			assert.Equal(t, tc.debit, totals.Debit.String())
		})
	}
}

// TestGetTransactionsReconciliation tests that a line tells where its reconciliation stands.
func TestGetTransactionsReconciliation(t *testing.T) {
	b := newBench(t)
	withStatement(b)
	b.transactions.EXPECT().FindByIDs(whatever, []string{"ted"}).Return(map[string]domain.ProcessedTransaction{"ted": {Status: domain.TxStatusAwaitingReconciliation}}, nil)

	lines, _, err := b.uc.GetTransactions(ctx, domain.StatementFilter{ConnectionID: "b"})
	require.NoError(t, err)
	assert.Equal(t, []TransactionView{{
		StatementView: StatementView{
			ID: "ted", CompanyID: companyA, ConnectionID: "b", Bank: "Sicredi", Description: "TED", CounterpartyName: "Loja Beta", PaymentType: "TED",
			Type: "CREDIT", Amount: money("7"), Day: "2026-12-05", BookingDate: december(5), MidazTransactionID: "midaz-ted",
		},
		Status: "AWAITING_RECONCILIATION", ReconciliationFlag: true,
	}}, lines)

	b.transactions.EXPECT().FindByIDs(whatever, whatever).Return(nil, errDown).Times(2)

	_, _, err = b.uc.GetTransactions(ctx, domain.StatementFilter{})
	require.ErrorIs(t, err, errDown)

	_, err = b.uc.GetStatement(ctx, domain.StatementFilter{})
	require.ErrorIs(t, err, errDown)
}

// TestGetStatement tests that a line tells when it arrived, except when it did not come from the bank.
func TestGetStatement(t *testing.T) {
	b := newBench(t)
	withStatement(b)
	b.transactions.EXPECT().FindByIDs(whatever, []string{"rent", "pix", "opening-a"}).Return(map[string]domain.ProcessedTransaction{"pix": {SyncedAt: now}}, nil)

	lines, err := b.uc.GetStatement(ctx, domain.StatementFilter{ConnectionID: "a"})
	require.NoError(t, err)
	require.Len(t, lines, 3)
	assert.Nil(t, lines[0].SyncedAt)
	assert.Equal(t, &now, lines[1].SyncedAt)
	assert.True(t, lines[2].Opening)
}

// TestGetStatementLine tests that a line is looked for in its day, in the ledger.
func TestGetStatementLine(t *testing.T) {
	b := newBench(t)
	withStatement(b)
	b.transactions.EXPECT().Find(whatever, "pix").Return(&domain.ProcessedTransaction{ConnectionID: "a", BookingDate: december(2).Add(3 * time.Hour), SyncedAt: now}, nil)

	found, err := b.uc.GetStatementLine(ctx, "pix")
	require.NoError(t, err)
	assert.Equal(t, "midaz-pix", found.MidazTransactionID)
	assert.Equal(t, &now, found.SyncedAt)

	// Without a day every line of the account is read; one that is only here is not in the statement.
	b.transactions.EXPECT().Find(whatever, "lost").Return(&domain.ProcessedTransaction{ConnectionID: "a"}, nil)
	b.transactions.EXPECT().Find(whatever, "unknown").Return(nil, nil)

	for _, id := range []string{"lost", "unknown"} {
		_, err = b.uc.GetStatementLine(ctx, id)
		require.ErrorIs(t, err, domain.ErrLineNotFound, id)
	}

	b.transactions.EXPECT().Find(whatever, "x").Return(nil, errDown)

	_, err = b.uc.GetStatementLine(ctx, "x")
	require.ErrorIs(t, err, errDown)
}

// TestStatementIsNeverIncomplete tests that when Midaz does not give an account, a part of the money does not look like all of it.
func TestStatementIsNeverIncomplete(t *testing.T) {
	b := newBench(t)
	b.connections.EXPECT().FindOverviews(whatever, "").Return([]domain.ConnectionOverview{overview("a", "one", "ACTIVE"), overview("b", "two", "ACTIVE")}, nil).Times(2)
	b.ledger.EXPECT().ListBankLines(whatever, "@a", whatever, whatever).Return(nil, nil)
	b.ledger.EXPECT().ListBankLines(whatever, "@b", whatever, whatever).Return(nil, errDown).Times(2)

	_, _, err := b.uc.GetTransactions(ctx, domain.StatementFilter{})
	require.ErrorIs(t, err, domain.ErrLedgerUnavailable)
	require.ErrorIs(t, err, errDown)

	b.transactions.EXPECT().Find(whatever, "x").Return(&domain.ProcessedTransaction{ConnectionID: "b"}, nil)

	_, err = b.uc.GetStatementLine(ctx, "x")
	require.ErrorIs(t, err, domain.ErrLedgerUnavailable)
}

// TestPeriod tests the days asked to Midaz: none before any bank line, and none that did not come yet.
func TestPeriod(t *testing.T) {
	uc := newBench(t).uc

	from, to := uc.period(domain.StatementFilter{})
	assert.Equal(t, firstBankDay, from)
	assert.Equal(t, now, to)

	from, to = uc.period(domain.StatementFilter{From: ptr(firstBankDay.AddDate(-1, 0, 0)), To: ptr(now.AddDate(1, 0, 0))})
	assert.Equal(t, firstBankDay, from)
	assert.Equal(t, now, to)

	from, to = uc.period(domain.StatementFilter{From: ptr(december(30)), To: ptr(december(3))})
	assert.Equal(t, to, from)
}

// TestGetTransactionChanges tests the lines other services follow: a positive amount, and a day even when the bank gave none.
func TestGetTransactionChanges(t *testing.T) {
	b := newBench(t)
	b.transactions.EXPECT().FindChanges(whatever, december(1), "after", 2).Return([]domain.StatementLine{
		{ProcessedTransaction: domain.ProcessedTransaction{
			BankTransactionID: "L1", ConnectionID: "a", Amount: money("-5"), CreditDebit: "DEBITO", BookingDate: december(2), SyncedAt: now,
			Transaction: &domain.BankTransaction{Description: "Tarifa", CounterpartyName: "Banco", PaymentType: "TARIFA"},
		}, BankName: "Itaú", CompanyID: companyA},
		{ProcessedTransaction: domain.ProcessedTransaction{BankTransactionID: "L2", Amount: money("8"), CreditDebit: "CREDITO", SyncedAt: now}, CompanyID: companyB},
	}, nil)

	changes, err := b.uc.GetTransactionChanges(ctx, december(1), "after", 2)
	require.NoError(t, err)
	assert.Equal(t, []ChangeView{
		{ID: "L1", CompanyID: companyA, ConnectionID: "a", Bank: "Itaú", Type: "DEBIT", Amount: money("5"), Day: "2026-12-02", Description: "Tarifa", CounterpartyName: "Banco", PaymentType: "TARIFA", SyncedAt: now},
		{ID: "L2", CompanyID: companyB, Type: "CREDIT", Amount: money("8"), Day: "2026-12-20", SyncedAt: now},
	}, changes)

	b.transactions.EXPECT().FindChanges(whatever, whatever, whatever, whatever).Return(nil, errDown)

	_, err = b.uc.GetTransactionChanges(ctx, time.Time{}, "", 0)
	require.ErrorIs(t, err, errDown)
}
