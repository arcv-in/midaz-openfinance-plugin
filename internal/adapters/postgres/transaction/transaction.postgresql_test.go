package transaction

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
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
	booked  = time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	synced  = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	names   = []string{
		"id", "connection_id", "bank_transaction_id", "midaz_transaction_code", "amount", "credit_debit", "status", "source_account_alias",
		"booking_date", "transaction_payload", "synced_at", "resolved_at", "settlement_transaction_code",
	}
	whole = domain.ProcessedTransaction{
		ID: "id", ConnectionID: "conn", BankTransactionID: "L1", MidazTransactionCode: "OFP-L1", Amount: decimal.RequireFromString("10.5"),
		CreditDebit: "CREDITO", Status: domain.TxStatusSettledViaReceivables, SourceAccountAlias: domain.ExternalBRLAccountAlias, BookingDate: booked,
		Transaction: &domain.BankTransaction{ID: "L1", Description: "PIX"}, SyncedAt: synced, ResolvedAt: &synced, SettlementCode: "tx-9",
	}
)

func repository(t *testing.T) (*PostgreSQLRepository, sqlmock.Sqlmock) {
	t.Helper()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, mock.ExpectationsWereMet()) })

	return NewPostgreSQLRepository(db), mock
}

func rows(values ...[]driver.Value) *sqlmock.Rows { return sqlmock.NewRows(names).AddRows(values...) }

func stored(amount, payload string) []driver.Value {
	return []driver.Value{"id", "conn", "L1", "OFP-L1", amount, "CREDITO", domain.TxStatusSettledViaReceivables, domain.ExternalBRLAccountAlias,
		booked, []byte(payload), synced, synced, "tx-9"}
}

const payload = `{"id":"L1","description":"PIX"}`

// jsonWith matches a text argument by a part of it.
type jsonWith string

func (part jsonWith) Match(value driver.Value) bool {
	text, ok := value.(string)

	return ok && strings.Contains(text, string(part))
}

// TestCreate tests what is filled in, what is stored as NULL, and the payload as text.
func TestCreate(t *testing.T) {
	repo, mock := repository(t)
	line := &domain.ProcessedTransaction{ConnectionID: "conn", BankTransactionID: "L1", Amount: decimal.RequireFromString("100.50"), CreditDebit: "CREDITO"}

	mock.ExpectExec("INSERT INTO processed_transactions").WithArgs(sqlmock.AnyArg(), "conn", "L1", nil, "100.5", "CREDITO", domain.TxStatusPostedDirect,
		nil, nil, nil, sqlmock.AnyArg(), nil).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.Create(context.Background(), line))
	assert.NotEmpty(t, line.ID)
	assert.False(t, line.SyncedAt.IsZero())
	assert.Equal(t, domain.TxStatusPostedDirect, line.Status)

	line = &domain.ProcessedTransaction{}
	*line = whole

	mock.ExpectExec("INSERT").WithArgs("id", "conn", "L1", "OFP-L1", "10.5", "CREDITO", domain.TxStatusSettledViaReceivables,
		domain.ExternalBRLAccountAlias, booked, jsonWith(`"description":"PIX"`), synced, synced).WillReturnError(errDown)
	require.ErrorIs(t, repo.Create(context.Background(), line), errDown)

	line.Transaction = &domain.BankTransaction{BookingDateTime: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}
	require.ErrorContains(t, repo.Create(context.Background(), line), "failed to encode", "a year JSON has no format for")
}

// TestIsProcessed tests that the ids of a bank connected again also count.
func TestIsProcessed(t *testing.T) {
	repo, mock := repository(t)

	for _, want := range []bool{true, false} {
		mock.ExpectQuery("FROM processed_transactions .* OR EXISTS.*repeated_bank_lines").WithArgs("L1").
			WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(want))

		got, err := repo.IsProcessed(context.Background(), "L1")
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}

	mock.ExpectQuery("SELECT").WillReturnError(errDown)

	_, err := repo.IsProcessed(context.Background(), "L1")
	require.ErrorIs(t, err, errDown)
}

// TestFind tests a whole line, one with nothing optional, and what can not be read.
func TestFind(t *testing.T) {
	repo, mock := repository(t)
	mock.ExpectQuery("FROM processed_transactions WHERE bank_transaction_id").WithArgs("L1").WillReturnRows(rows(stored("10.50", payload)))

	line, err := repo.Find(context.Background(), "L1")
	require.NoError(t, err)
	assert.Equal(t, whole.Amount.String(), line.Amount.String())

	line.Amount = whole.Amount
	assert.Equal(t, &whole, line)

	mock.ExpectQuery("SELECT").WillReturnRows(rows([]driver.Value{"id", "conn", "L1", nil, "1", "DEBITO", "POSTED_DIRECT", nil, nil, nil, synced, nil, nil}))

	line, err = repo.Find(context.Background(), "L1")
	require.NoError(t, err)
	assert.Equal(t, &domain.ProcessedTransaction{ID: "id", ConnectionID: "conn", BankTransactionID: "L1", Amount: decimal.NewFromInt(1),
		CreditDebit: "DEBITO", Status: "POSTED_DIRECT", SyncedAt: synced}, line)

	mock.ExpectQuery("SELECT").WillReturnRows(rows())

	line, err = repo.Find(context.Background(), "L1")
	require.NoError(t, err)
	assert.Nil(t, line)

	for want, row := range map[string][]driver.Value{"failed to read the amount of L1": stored("?", payload), "failed to decode": stored("1", "?")} {
		mock.ExpectQuery("SELECT").WillReturnRows(rows(row))

		_, err = repo.Find(context.Background(), "L1")
		require.ErrorContains(t, err, want)
	}
}

// TestFindByIDs tests that the lines come by the id of the bank.
func TestFindByIDs(t *testing.T) {
	repo, mock := repository(t)
	mock.ExpectQuery("ANY").WithArgs(`{"L1","L2"}`).WillReturnRows(rows(stored("1", payload)))

	lines, err := repo.FindByIDs(context.Background(), []string{"L1", "L2"})
	require.NoError(t, err)
	assert.Len(t, lines, 1)
	assert.Equal(t, "id", lines["L1"].ID)

	mock.ExpectQuery("ANY").WillReturnError(errDown)

	_, err = repo.FindByIDs(context.Background(), nil)
	require.ErrorIs(t, err, errDown)
}

// TestFindAwaiting tests the filters and the limits of a page.
func TestFindAwaiting(t *testing.T) {
	repo, mock := repository(t)

	for _, tc := range []struct {
		filter domain.HeldTransactionFilter
		query  string
		args   []driver.Value
	}{
		{domain.HeldTransactionFilter{Offset: -1}, `WHERE status = \$1 ORDER BY .* LIMIT \$2 OFFSET \$3`, []driver.Value{"AWAITING_RECONCILIATION", 100, 0}},
		{domain.HeldTransactionFilter{ConnectionID: "conn", Limit: 501}, `connection_id = \$2 .* LIMIT \$3`, []driver.Value{"AWAITING_RECONCILIATION", "conn", 100, 0}},
		{
			domain.HeldTransactionFilter{CompanyID: company, ConnectionID: "conn", Limit: 5, Offset: 10}, `connection_id = \$2 .*company_id = \$3\) .* LIMIT \$4 OFFSET \$5`,
			[]driver.Value{"AWAITING_RECONCILIATION", "conn", company, 5, 10},
		},
	} {
		mock.ExpectQuery(tc.query).WithArgs(tc.args...).WillReturnRows(rows(stored("1", payload)))

		lines, err := repo.FindAwaiting(context.Background(), tc.filter)
		require.NoError(t, err)
		assert.Len(t, lines, 1)
	}
}

// TestFindIngested tests that the opening balance is not a line of the bank.
func TestFindIngested(t *testing.T) {
	repo, mock := repository(t)
	mock.ExpectQuery("booking_date IS NOT NULL").WithArgs("conn", domain.OpeningBalancePrefix+"conn").WillReturnRows(
		sqlmock.NewRows([]string{"bank_transaction_id", "amount", "credit_debit", "booking_date"}).AddRow("L1", "5", "DEBITO", booked))

	lines, err := repo.FindIngested(context.Background(), "conn")
	require.NoError(t, err)
	assert.Equal(t, []domain.ProcessedTransaction{{BankTransactionID: "L1", Amount: decimal.NewFromInt(5), CreditDebit: "DEBITO", BookingDate: booked}}, lines)
}

// TestFindUnposted tests the deposits kept out of Midaz by an earlier version.
func TestFindUnposted(t *testing.T) {
	repo, mock := repository(t)
	mock.ExpectQuery("midaz_transaction_code IS NULL").WithArgs(domain.TxStatusAwaitingReconciliation).WillReturnRows(rows(stored("1", payload)))

	lines, err := repo.FindUnposted(context.Background())
	require.NoError(t, err)
	assert.Len(t, lines, 1)
}

// TestFindChanges tests where the reading goes on from, and how much it brings at once.
func TestFindChanges(t *testing.T) {
	repo, mock := repository(t)

	for asked, limit := range map[int]int{0: 100, 7: 7, 999: 500} {
		mock.ExpectQuery(`SELECT t.id, t.connection_id, .* c.company_id FROM processed_transactions t`).WithArgs(domain.OpeningBalancePrefix, synced, "L0", limit).
			WillReturnRows(sqlmock.NewRows(append(append([]string{}, names...), "bank_compe", "company_id")).AddRow(append(stored("1", payload), "Itaú", company)...))

		lines, err := repo.FindChanges(context.Background(), synced, "L0", asked)
		require.NoError(t, err)
		require.Len(t, lines, 1)
		assert.Equal(t, "Itaú", lines[0].BankName)
		assert.Equal(t, company, lines[0].CompanyID)
		assert.Equal(t, "L1", lines[0].BankTransactionID)
	}
}

// TestSetPosted tests that only the ledger side of the line changes.
func TestSetPosted(t *testing.T) {
	repo, mock := repository(t)
	mock.ExpectExec("UPDATE processed_transactions SET midaz_transaction_code").WithArgs("L1", "OFP-L1", "@external/BRL").WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.SetPosted(context.Background(), "L1", "OFP-L1", "@external/BRL"))

	mock.ExpectExec("UPDATE").WillReturnError(errDown)
	require.ErrorIs(t, repo.SetPosted(context.Background(), "L1", "", ""), errDown)
}

// TestResolve tests that who decides second learns that it was too late.
func TestResolve(t *testing.T) {
	repo, mock := repository(t)

	for changed, want := range map[int64]bool{1: true, 0: false} {
		mock.ExpectExec("UPDATE processed_transactions SET status").WithArgs("L1", domain.TxStatusSettledViaReceivables, "tx-9", sqlmock.AnyArg(), domain.TxStatusAwaitingReconciliation).
			WillReturnResult(sqlmock.NewResult(0, changed))

		done, err := repo.Resolve(context.Background(), "L1", domain.TxStatusSettledViaReceivables, "tx-9")
		require.NoError(t, err)
		assert.Equal(t, want, done)
	}

	mock.ExpectExec("UPDATE").WillReturnError(errDown)

	_, err := repo.Resolve(context.Background(), "L1", "", "")
	require.ErrorIs(t, err, errDown)

	mock.ExpectExec("UPDATE").WillReturnResult(sqlmock.NewErrorResult(errDown))

	_, err = repo.Resolve(context.Background(), "L1", "", "")
	require.ErrorIs(t, err, errDown)
}
