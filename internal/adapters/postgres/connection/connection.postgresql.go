// Package connection keeps the bank connections.
package connection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/pgutil"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

const columns = `id, provider, bank_compe, bank_account_id, midaz_account_alias,
	mother_account_id, mother_account_alias, reconciliation_enabled, reconciliation_receivables_account,
	consent_id, access_token, refresh_token, token_expires_at, status, created_at, updated_at, company_id,
	opening_at, opening_balance, pluggy_client_id`

// Repository provides an interface for operations related to bank connections.
//
//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=connection.postgresql.go -destination=connection.postgresql_mock.go -package=connection
type Repository interface {
	// Save inserts or updates a connection. It fills in the dates and, when it is missing, the id.
	Save(ctx context.Context, conn *domain.BankConnection) error
	// Find returns nil when there is none.
	Find(ctx context.Context, id string) (*domain.BankConnection, error)
	// FindByAccount looks for the account ID of the bank, or for the id of the connection. Returns nil when there is none.
	FindByAccount(ctx context.Context, accountID string) (*domain.BankConnection, error)
	// FindActive returns the connections to be synced.
	FindActive(ctx context.Context) ([]domain.BankConnection, error)
	// FindOver returns the connections of a company that ended, see BankConnection.IsOver, the latest first.
	FindOver(ctx context.Context, companyID string) ([]domain.BankConnection, error)
	// FindOverviews returns the connections of a company, or all of them without companyID, whatever their status and
	// without their credentials.
	FindOverviews(ctx context.Context, companyID string) ([]domain.ConnectionOverview, error)
	// IsConsentShared tells whether a connection that is not over, other than connectionID, uses the consent.
	IsConsentShared(ctx context.Context, consentID, connectionID string) (bool, error)
	// UpdateStatus changes the connections with that id, bank account ID or consent ID. Pluggy events carry the item ID,
	// stored as consent, which may cover several accounts. A connection closed by the merchant stays closed: only Reopen
	// brings it back.
	UpdateStatus(ctx context.Context, id, status string) error
	// Reopen stores the new bank account ID, consent, application, status and opening of an ended connection.
	// repeated are the IDs the provider gave now to lines ingested before: they count as processed.
	Reopen(ctx context.Context, conn *domain.BankConnection, repeated []string) error
}

// PostgreSQLRepository is a PostgreSQL implementation of Repository.
type PostgreSQLRepository struct{ db *sql.DB }

// NewPostgreSQLRepository returns a PostgreSQLRepository on the given database.
func NewPostgreSQLRepository(db *sql.DB) *PostgreSQLRepository { return &PostgreSQLRepository{db: db} }

// Save keeps the account, the consent and the opening of a connection that is already stored.
func (r *PostgreSQLRepository) Save(ctx context.Context, conn *domain.BankConnection) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.save_connection")
	defer span.End()

	if conn.ID == "" {
		conn.ID = uuid.NewString()
	}

	now := time.Now().UTC()
	if conn.CreatedAt.IsZero() {
		conn.CreatedAt = now
	}

	conn.UpdatedAt = now

	_, err := r.db.ExecContext(ctx, `INSERT INTO bank_connections (`+columns+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
		ON CONFLICT (id) DO UPDATE SET
			access_token = EXCLUDED.access_token,
			refresh_token = EXCLUDED.refresh_token,
			token_expires_at = EXCLUDED.token_expires_at,
			status = EXCLUDED.status,
			reconciliation_enabled = EXCLUDED.reconciliation_enabled,
			reconciliation_receivables_account = EXCLUDED.reconciliation_receivables_account,
			updated_at = EXCLUDED.updated_at`,
		conn.ID, conn.Provider, conn.BankCompe, conn.BankAccountID, conn.MidazAccountAlias,
		conn.MotherAccountID, conn.MotherAccountAlias, conn.ReconciliationEnabled, conn.ReconciliationReceivablesAccount,
		conn.ConsentID, conn.AccessToken, conn.RefreshToken, conn.TokenExpiresAt, conn.Status,
		conn.CreatedAt, conn.UpdatedAt, pgutil.Optional(conn.CompanyID), conn.OpeningAt, conn.OpeningBalance,
		pgutil.Optional(conn.PluggyClientID),
	)
	if err != nil {
		return fmt.Errorf("repository: failed to save bank connection: %w", err)
	}

	return nil
}

// Find looks for a connection by its id.
func (r *PostgreSQLRepository) Find(ctx context.Context, id string) (*domain.BankConnection, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_connection")
	defer span.End()

	return r.find(ctx, `id = $1`, id)
}

// FindByAccount looks for a connection by the account at the bank.
func (r *PostgreSQLRepository) FindByAccount(ctx context.Context, accountID string) (*domain.BankConnection, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_connection_by_account")
	defer span.End()

	return r.find(ctx, `bank_account_id = $1 OR id = $1`, accountID)
}

func (r *PostgreSQLRepository) find(ctx context.Context, where, arg string) (*domain.BankConnection, error) {
	conn, err := scan(r.db.QueryRowContext(ctx, `SELECT `+columns+` FROM bank_connections WHERE `+where+` LIMIT 1`, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("repository: failed to query bank connection: %w", err)
	}

	return &conn, nil
}

// FindActive covers every company.
func (r *PostgreSQLRepository) FindActive(ctx context.Context) ([]domain.BankConnection, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_active_connections")
	defer span.End()

	return pgutil.List(ctx, r.db, "active bank connections", scan, `SELECT `+columns+` FROM bank_connections WHERE status = 'ACTIVE'`)
}

// FindOver orders by the date of the last change.
func (r *PostgreSQLRepository) FindOver(ctx context.Context, companyID string) ([]domain.BankConnection, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_over_connections")
	defer span.End()

	return pgutil.List(ctx, r.db, "ended bank connections", scan, `SELECT `+columns+` FROM bank_connections
		WHERE status IN ($1, $2) AND COALESCE(company_id::text, '') = $3 ORDER BY updated_at DESC`,
		domain.ConnectionClosed, domain.ConnectionDisconnected, companyID)
}

// FindOverviews orders by the date of creation. The checkpoint is created together with the connection as IDLE, and manual
// syncs do not touch it: only a SUCCESS checkpoint or an ingested line proves that a sync happened.
func (r *PostgreSQLRepository) FindOverviews(ctx context.Context, companyID string) ([]domain.ConnectionOverview, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_connection_overviews")
	defer span.End()

	return pgutil.List(ctx, r.db, "connection overviews", scanOverview, `
		SELECT c.id, COALESCE(c.company_id::text, ''), c.provider, c.bank_compe, c.bank_account_id, c.midaz_account_alias,
		       COALESCE(c.mother_account_alias, ''), c.reconciliation_enabled, COALESCE(c.consent_id, ''),
		       COALESCE(c.pluggy_client_id, ''), c.status, c.created_at, COALESCE(cp.status, ''),
		       GREATEST(
		           CASE WHEN cp.status = 'SUCCESS' THEN cp.last_synced_at END,
		           (SELECT MAX(t.synced_at) FROM processed_transactions t WHERE t.connection_id = c.id)
		       )
		FROM bank_connections c
		LEFT JOIN sync_checkpoints cp ON cp.connection_id = c.id
		WHERE $1::uuid IS NULL OR c.company_id = $1::uuid
		ORDER BY c.created_at ASC, c.id ASC`, pgutil.Optional(companyID))
}

// IsConsentShared looks for another connection with the consent.
func (r *PostgreSQLRepository) IsConsentShared(ctx context.Context, consentID, connectionID string) (bool, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.is_consent_shared")
	defer span.End()

	var shared bool

	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM bank_connections WHERE consent_id = $1 AND id <> $2 AND status NOT IN ($3, $4))`,
		consentID, connectionID, domain.ConnectionClosed, domain.ConnectionDisconnected,
	).Scan(&shared)
	if err != nil {
		return false, fmt.Errorf("repository: failed to query the connections of a consent: %w", err)
	}

	return shared, nil
}

// UpdateStatus changes nothing when no connection matches.
func (r *PostgreSQLRepository) UpdateStatus(ctx context.Context, id, status string) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.update_connection_status")
	defer span.End()

	_, err := r.db.ExecContext(ctx, `
		UPDATE bank_connections
		SET status = $1, updated_at = $2
		WHERE (id = $3 OR bank_account_id = $3 OR consent_id = $3) AND status <> $4`,
		status, time.Now().UTC(), id, domain.ConnectionClosed)
	if err != nil {
		return fmt.Errorf("repository: failed to update bank connection status: %w", err)
	}

	return nil
}

// Reopen brings an ended connection back under the IDs the provider gave to it now.
func (r *PostgreSQLRepository) Reopen(ctx context.Context, conn *domain.BankConnection, repeated []string) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.reopen_connection")
	defer span.End()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("repository: failed to reopen bank connection: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO repeated_bank_lines (bank_transaction_id, connection_id)
		SELECT unnest($1::text[]), $2
		ON CONFLICT (bank_transaction_id) DO NOTHING`, pq.Array(repeated), conn.ID); err != nil {
		return fmt.Errorf("repository: failed to save repeated bank lines: %w", err)
	}

	conn.UpdatedAt = time.Now().UTC()

	if _, err := tx.ExecContext(ctx, `
		UPDATE bank_connections
		SET bank_account_id = $2, consent_id = $3, status = $4, opening_at = $5, updated_at = $6, pluggy_client_id = $7
		WHERE id = $1`, conn.ID, conn.BankAccountID, conn.ConsentID, conn.Status, conn.OpeningAt, conn.UpdatedAt,
		pgutil.Optional(conn.PluggyClientID)); err != nil {
		return fmt.Errorf("repository: failed to reopen bank connection: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("repository: failed to reopen bank connection: %w", err)
	}

	return nil
}

func scan(row pgutil.Row) (domain.BankConnection, error) {
	var (
		conn                                              domain.BankConnection
		motherID, motherAlias, receivables, owner, client sql.NullString
	)

	err := row.Scan(
		&conn.ID, &conn.Provider, &conn.BankCompe, &conn.BankAccountID, &conn.MidazAccountAlias,
		&motherID, &motherAlias, &conn.ReconciliationEnabled, &receivables,
		&conn.ConsentID, &conn.AccessToken, &conn.RefreshToken, &conn.TokenExpiresAt, &conn.Status,
		&conn.CreatedAt, &conn.UpdatedAt, &owner, &conn.OpeningAt, &conn.OpeningBalance, &client,
	)

	conn.MotherAccountID, conn.MotherAccountAlias = motherID.String, motherAlias.String
	conn.ReconciliationReceivablesAccount, conn.CompanyID, conn.PluggyClientID = receivables.String, owner.String, client.String

	return conn, err
}

func scanOverview(row pgutil.Row) (domain.ConnectionOverview, error) {
	var (
		c        domain.ConnectionOverview
		lastSync sql.NullTime
	)

	err := row.Scan(
		&c.ID, &c.CompanyID, &c.Provider, &c.BankName, &c.BankAccountID, &c.MidazAccountAlias,
		&c.MotherAccountAlias, &c.ReconciliationEnabled, &c.ConsentID, &c.PluggyClientID,
		&c.Status, &c.CreatedAt, &c.LastSyncStatus, &lastSync,
	)

	if lastSync.Valid {
		c.LastSyncAt = &lastSync.Time
	}

	return c, err
}
