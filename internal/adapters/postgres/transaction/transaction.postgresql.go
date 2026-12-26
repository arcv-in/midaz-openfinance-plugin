// Package transaction keeps which bank lines were already posted to Midaz, and where their reconciliation stands.
package transaction

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/pgutil"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

// How many lines are listed at once.
const (
	defaultLimit = 100
	maxLimit     = 500
)

const columns = `id, connection_id, bank_transaction_id, midaz_transaction_code, amount, credit_debit,
	status, source_account_alias, booking_date, transaction_payload, synced_at, resolved_at, settlement_transaction_code`

// Repository provides an interface for operations related to the ingested bank lines.
//
//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=transaction.postgresql.go -destination=transaction.postgresql_mock.go -package=transaction
type Repository interface {
	// Create records an ingested line. It fills in the date, the status and the id when they are missing, and keeps
	// what is stored when the line was already recorded.
	Create(ctx context.Context, tx *domain.ProcessedTransaction) error
	// IsProcessed tells whether the line was ingested, under this ID or the one it had before its bank was connected again.
	IsProcessed(ctx context.Context, bankTxID string) (bool, error)
	// Find returns nil when the line was never ingested.
	Find(ctx context.Context, bankTxID string) (*domain.ProcessedTransaction, error)
	// FindByIDs returns the lines by the id of the bank. The ones never ingested are left out.
	FindByIDs(ctx context.Context, bankTxIDs []string) (map[string]domain.ProcessedTransaction, error)
	// FindAwaiting returns the deposits the external reconciler has not told what they are, oldest first.
	FindAwaiting(ctx context.Context, filter domain.HeldTransactionFilter) ([]domain.ProcessedTransaction, error)
	// FindIngested returns every line of the bank ingested by a connection, without the opening balance and the payload.
	// The few stored before the booking date was kept are left out.
	FindIngested(ctx context.Context, connectionID string) ([]domain.ProcessedTransaction, error)
	// FindUnposted returns the deposits that are not in Midaz yet, oldest first: up to a version of the plugin they were
	// only posted once reconciled.
	FindUnposted(ctx context.Context) ([]domain.ProcessedTransaction, error)
	// FindChanges returns the lines of every company ingested after (since, afterID), oldest first, without the opening balances.
	FindChanges(ctx context.Context, since time.Time, afterID string, limit int) ([]domain.StatementLine, error)
	// SetPosted records that a line of FindUnposted is in Midaz now.
	SetPosted(ctx context.Context, bankTxID, midazTxCode, sourceAccountAlias string) error
	// Resolve records what the reconciler decided about a line that was awaiting. Returns false when it is not, or no
	// longer, awaiting.
	Resolve(ctx context.Context, bankTxID, status, settlementCode string) (bool, error)
}

// PostgreSQLRepository is a PostgreSQL implementation of Repository.
type PostgreSQLRepository struct{ db *sql.DB }

// NewPostgreSQLRepository returns a PostgreSQLRepository on the given database.
func NewPostgreSQLRepository(db *sql.DB) *PostgreSQLRepository { return &PostgreSQLRepository{db: db} }

// Create inserts a line for deduplication.
func (r *PostgreSQLRepository) Create(ctx context.Context, tx *domain.ProcessedTransaction) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.create_transaction")
	defer span.End()

	if tx.ID == "" {
		tx.ID = uuid.NewString()
	}

	if tx.SyncedAt.IsZero() {
		tx.SyncedAt = time.Now().UTC()
	}

	if tx.Status == "" {
		tx.Status = domain.TxStatusPostedDirect
	}

	payload := ""

	if tx.Transaction != nil {
		encoded, err := json.Marshal(tx.Transaction)
		if err != nil {
			return fmt.Errorf("failed to encode bank transaction payload: %w", err)
		}

		payload = string(encoded) // as text, so that PostgreSQL casts it into JSONB
	}

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO processed_transactions (
			id, connection_id, bank_transaction_id, midaz_transaction_code, amount, credit_debit,
			status, source_account_alias, booking_date, transaction_payload, synced_at, resolved_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (bank_transaction_id) DO NOTHING`,
		tx.ID, tx.ConnectionID, tx.BankTransactionID, pgutil.Optional(tx.MidazTransactionCode), tx.Amount.String(), tx.CreditDebit,
		tx.Status, pgutil.Optional(tx.SourceAccountAlias), sql.NullTime{Time: tx.BookingDate, Valid: !tx.BookingDate.IsZero()},
		pgutil.Optional(payload), tx.SyncedAt, tx.ResolvedAt,
	)
	if err != nil {
		return fmt.Errorf("repository: failed to insert bank transaction: %w", err)
	}

	return nil
}

// IsProcessed looks for the line and for the IDs it got when its bank was connected again.
func (r *PostgreSQLRepository) IsProcessed(ctx context.Context, bankTxID string) (bool, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.is_transaction_processed")
	defer span.End()

	var exists bool

	err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM processed_transactions WHERE bank_transaction_id = $1)
		    OR EXISTS(SELECT 1 FROM repeated_bank_lines WHERE bank_transaction_id = $1)`, bankTxID,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("repository: failed to query bank transaction: %w", err)
	}

	return exists, nil
}

// Find looks for a line by the id of the bank.
func (r *PostgreSQLRepository) Find(ctx context.Context, bankTxID string) (*domain.ProcessedTransaction, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_transaction")
	defer span.End()

	tx, err := scan(r.db.QueryRowContext(ctx, `SELECT `+columns+` FROM processed_transactions WHERE bank_transaction_id = $1`, bankTxID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("repository: failed to query bank transaction: %w", err)
	}

	return &tx, nil
}

// FindByIDs looks for many lines at once.
func (r *PostgreSQLRepository) FindByIDs(ctx context.Context, bankTxIDs []string) (map[string]domain.ProcessedTransaction, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_transactions_by_ids")
	defer span.End()

	lines, err := pgutil.List(ctx, r.db, "bank transactions", scan,
		`SELECT `+columns+` FROM processed_transactions WHERE bank_transaction_id = ANY($1)`, pq.Array(bankTxIDs))
	if err != nil {
		return nil, err
	}

	out := make(map[string]domain.ProcessedTransaction, len(lines))
	for _, l := range lines {
		out[l.BankTransactionID] = l
	}

	return out, nil
}

// FindAwaiting orders by the booking date.
func (r *PostgreSQLRepository) FindAwaiting(ctx context.Context, filter domain.HeldTransactionFilter) ([]domain.ProcessedTransaction, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_awaiting_transactions")
	defer span.End()

	limit := filter.Limit
	if limit <= 0 || limit > maxLimit {
		limit = defaultLimit
	}

	where, args := "status = $1", []any{domain.TxStatusAwaitingReconciliation}

	if filter.ConnectionID != "" {
		args = append(args, filter.ConnectionID)
		where += fmt.Sprintf(" AND connection_id = $%d", len(args))
	}

	if filter.CompanyID != "" {
		args = append(args, filter.CompanyID)
		where += fmt.Sprintf(" AND connection_id IN (SELECT id FROM bank_connections WHERE company_id = $%d)", len(args))
	}

	args = append(args, limit, max(filter.Offset, 0))

	return pgutil.List(ctx, r.db, "awaiting bank transactions", scan, fmt.Sprintf(`SELECT %s FROM processed_transactions WHERE %s
		ORDER BY booking_date ASC NULLS LAST, synced_at ASC, bank_transaction_id ASC
		LIMIT $%d OFFSET $%d`, columns, where, len(args)-1, len(args)), args...)
}

// FindIngested reads only what recognises a line that comes back under another ID.
func (r *PostgreSQLRepository) FindIngested(ctx context.Context, connectionID string) ([]domain.ProcessedTransaction, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_ingested_transactions")
	defer span.End()

	return pgutil.List(ctx, r.db, "ingested bank transactions", func(row pgutil.Row) (tx domain.ProcessedTransaction, err error) {
		return tx, row.Scan(&tx.BankTransactionID, &tx.Amount, &tx.CreditDebit, &tx.BookingDate)
	}, `SELECT bank_transaction_id, amount, credit_debit, booking_date
		FROM processed_transactions
		WHERE connection_id = $1 AND booking_date IS NOT NULL AND bank_transaction_id <> $2`,
		connectionID, domain.OpeningBalancePrefix+connectionID)
}

// FindUnposted covers every connection.
func (r *PostgreSQLRepository) FindUnposted(ctx context.Context) ([]domain.ProcessedTransaction, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_unposted_transactions")
	defer span.End()

	return pgutil.List(ctx, r.db, "unposted bank transactions", scan, `SELECT `+columns+` FROM processed_transactions
		WHERE status = $1 AND midaz_transaction_code IS NULL ORDER BY booking_date, bank_transaction_id`, domain.TxStatusAwaitingReconciliation)
}

// FindChanges orders by the date of ingestion.
func (r *PostgreSQLRepository) FindChanges(ctx context.Context, since time.Time, afterID string, limit int) ([]domain.StatementLine, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_transaction_changes")
	defer span.End()

	if limit <= 0 {
		limit = defaultLimit
	}

	return pgutil.List(ctx, r.db, "bank transaction changes", scanChange, `
		SELECT t.`+strings.Join(strings.Fields(columns), " t.")+`, c.bank_compe, c.company_id
		FROM processed_transactions t
		JOIN bank_connections c ON c.id = t.connection_id
		WHERE c.company_id IS NOT NULL AND t.amount <> 0 AND NOT starts_with(t.bank_transaction_id, $1)
		  AND (t.synced_at, t.bank_transaction_id) > ($2, $3)
		ORDER BY t.synced_at, t.bank_transaction_id
		LIMIT $4`, domain.OpeningBalancePrefix, since, afterID, min(limit, maxLimit))
}

// SetPosted keeps the status: the line still awaits the reconciliation.
func (r *PostgreSQLRepository) SetPosted(ctx context.Context, bankTxID, midazTxCode, sourceAccountAlias string) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.set_transaction_posted")
	defer span.End()

	_, err := r.db.ExecContext(ctx,
		`UPDATE processed_transactions SET midaz_transaction_code = $2, source_account_alias = $3 WHERE bank_transaction_id = $1`,
		bankTxID, midazTxCode, sourceAccountAlias)
	if err != nil {
		return fmt.Errorf("repository: failed to update bank transaction: %w", err)
	}

	return nil
}

// Resolve changes the line only while it is awaiting, so that two decisions at the same time do not mix.
func (r *PostgreSQLRepository) Resolve(ctx context.Context, bankTxID, status, settlementCode string) (bool, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.resolve_transaction")
	defer span.End()

	result, err := r.db.ExecContext(ctx, `
		UPDATE processed_transactions SET status = $2, settlement_transaction_code = $3, resolved_at = $4
		WHERE bank_transaction_id = $1 AND status = $5`,
		bankTxID, status, pgutil.Optional(settlementCode), time.Now().UTC(), domain.TxStatusAwaitingReconciliation)
	if err != nil {
		return false, fmt.Errorf("repository: failed to resolve bank transaction: %w", err)
	}

	changed, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("repository: failed to resolve bank transaction: %w", err)
	}

	return changed == 1, nil
}

func scan(row pgutil.Row) (domain.ProcessedTransaction, error) { return scanWith(row) }

func scanChange(row pgutil.Row) (domain.StatementLine, error) {
	var line domain.StatementLine

	tx, err := scanWith(row, &line.BankName, &line.CompanyID)
	line.ProcessedTransaction = tx

	return line, err
}

// scanWith reads the columns, plus any extra one selected after them.
func scanWith(row pgutil.Row, extra ...any) (domain.ProcessedTransaction, error) {
	var (
		tx                            domain.ProcessedTransaction
		midazCode, source, settlement sql.NullString
		amount                        string
		bookingDate, resolvedAt       sql.NullTime
		payload                       []byte
	)

	if err := row.Scan(append([]any{
		&tx.ID, &tx.ConnectionID, &tx.BankTransactionID, &midazCode, &amount, &tx.CreditDebit,
		&tx.Status, &source, &bookingDate, &payload, &tx.SyncedAt, &resolvedAt, &settlement,
	}, extra...)...); err != nil {
		return tx, err
	}

	tx.MidazTransactionCode, tx.SourceAccountAlias, tx.SettlementCode = midazCode.String, source.String, settlement.String
	tx.BookingDate = bookingDate.Time

	if resolvedAt.Valid {
		tx.ResolvedAt = &resolvedAt.Time
	}

	var err error
	if tx.Amount, err = decimal.NewFromString(amount); err != nil {
		return tx, fmt.Errorf("failed to read the amount of %s: %w", tx.BankTransactionID, err)
	}

	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &tx.Transaction); err != nil {
			return tx, fmt.Errorf("failed to decode bank transaction payload for %s: %w", tx.BankTransactionID, err)
		}
	}

	return tx, nil
}
