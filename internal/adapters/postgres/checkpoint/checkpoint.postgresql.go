// Package checkpoint keeps where the sync of each bank connection stopped.
package checkpoint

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
)

// Repository provides an interface for operations related to the sync checkpoints.
//
//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=checkpoint.postgresql.go -destination=checkpoint.postgresql_mock.go -package=checkpoint
type Repository interface {
	// Find returns nil when the connection has none.
	Find(ctx context.Context, connectionID string) (*domain.SyncCheckpoint, error)
	// Save replaces the checkpoint of the connection. It fills in the date and, when it is missing, the id.
	Save(ctx context.Context, cp *domain.SyncCheckpoint) error
	// FindSummary counts what was ingested by the connections of a company, or by all of them without companyID.
	FindSummary(ctx context.Context, companyID string) (*domain.SyncSummary, error)
}

// PostgreSQLRepository is a PostgreSQL implementation of Repository.
type PostgreSQLRepository struct{ db *sql.DB }

// NewPostgreSQLRepository returns a PostgreSQLRepository on the given database.
func NewPostgreSQLRepository(db *sql.DB) *PostgreSQLRepository { return &PostgreSQLRepository{db: db} }

// Find looks for the checkpoint of a connection.
func (r *PostgreSQLRepository) Find(ctx context.Context, connectionID string) (*domain.SyncCheckpoint, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_checkpoint")
	defer span.End()

	var (
		cp                          domain.SyncCheckpoint
		lastBookingDate, lastSynced sql.NullTime
	)

	err := r.db.QueryRowContext(ctx, `
		SELECT id, connection_id, last_booking_date, pagination_key, status, records_synced, last_synced_at
		FROM sync_checkpoints
		WHERE connection_id = $1`, connectionID,
	).Scan(&cp.ID, &cp.ConnectionID, &lastBookingDate, &cp.PaginationKey, &cp.Status, &cp.RecordsSynced, &lastSynced)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("repository: failed to query sync checkpoint: %w", err)
	}

	cp.LastBookingDate, cp.LastSyncedAt = lastBookingDate.Time, lastSynced.Time

	return &cp, nil
}

// Save inserts or updates the checkpoint of a connection.
func (r *PostgreSQLRepository) Save(ctx context.Context, cp *domain.SyncCheckpoint) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.save_checkpoint")
	defer span.End()

	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}

	cp.LastSyncedAt = time.Now().UTC()

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO sync_checkpoints (
			id, connection_id, last_booking_date, pagination_key, status, records_synced, last_synced_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (connection_id) DO UPDATE SET
			last_booking_date = EXCLUDED.last_booking_date,
			pagination_key = EXCLUDED.pagination_key,
			status = EXCLUDED.status,
			records_synced = EXCLUDED.records_synced,
			last_synced_at = EXCLUDED.last_synced_at,
			updated_at = EXCLUDED.updated_at`,
		cp.ID, cp.ConnectionID, cp.LastBookingDate, cp.PaginationKey, cp.Status, cp.RecordsSynced, cp.LastSyncedAt, cp.LastSyncedAt,
	)
	if err != nil {
		return fmt.Errorf("repository: failed to save sync checkpoint: %w", err)
	}

	return nil
}

// FindSummary counts connections, lines and the connections whose last sync failed.
func (r *PostgreSQLRepository) FindSummary(ctx context.Context, companyID string) (*domain.SyncSummary, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_sync_summary")
	defer span.End()

	var (
		s        domain.SyncSummary
		lastSync sql.NullTime
	)

	err := r.db.QueryRowContext(ctx, `
		WITH conns AS (
		    SELECT id FROM bank_connections WHERE $1::uuid IS NULL OR company_id = $1::uuid
		), checkpoints AS (
		    SELECT status, last_synced_at FROM sync_checkpoints WHERE connection_id IN (SELECT id FROM conns)
		), lines AS (
		    SELECT COUNT(*) AS total, MAX(synced_at) AS last FROM processed_transactions
		    WHERE connection_id IN (SELECT id FROM conns)
		)
		SELECT (SELECT COUNT(*) FROM conns),
		       (SELECT total FROM lines),
		       (SELECT COUNT(*) FROM checkpoints WHERE status = 'FAILED'),
		       GREATEST(
		           (SELECT MAX(last_synced_at) FROM checkpoints WHERE status = 'SUCCESS'),
		           (SELECT last FROM lines)
		       )`, pgutil.Optional(companyID),
	).Scan(&s.AccountsTracked, &s.TotalTransactions, &s.FailedConnections, &lastSync)
	if err != nil {
		return nil, fmt.Errorf("repository: failed to query sync summary: %w", err)
	}

	if lastSync.Valid {
		s.LastSyncAt = &lastSync.Time
	}

	return &s, nil
}
