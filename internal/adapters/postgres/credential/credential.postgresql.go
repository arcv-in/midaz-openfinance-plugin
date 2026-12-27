// Package credential keeps the Pluggy applications of the companies.
package credential

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/vault"
)

// Repository provides an interface for operations related to the Pluggy credentials of the companies.
//
//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=credential.postgresql.go -destination=credential.postgresql_mock.go -package=credential
type Repository interface {
	// Available tells whether credentials can be stored, which takes an encryption key.
	Available() bool
	// Find returns the credential with its secret, or nil when the company has none.
	Find(ctx context.Context, companyID string) (*domain.PluggyCredential, error)
	// Save stores the credential in place of the one the company had. It fills in the date.
	Save(ctx context.Context, credential *domain.PluggyCredential) error
	// Delete is a success when there is none.
	Delete(ctx context.Context, companyID string) error
}

// PostgreSQLRepository is a PostgreSQL implementation of Repository.
type PostgreSQLRepository struct {
	db    *sql.DB
	vault *vault.Vault
}

// NewPostgreSQLRepository returns a PostgreSQLRepository on the given database. The vault can be nil: nothing is stored then.
func NewPostgreSQLRepository(db *sql.DB, v *vault.Vault) *PostgreSQLRepository {
	return &PostgreSQLRepository{db: db, vault: v}
}

// Available tells whether there is an encryption key.
func (r *PostgreSQLRepository) Available() bool { return r.vault != nil }

// Find opens the secret.
func (r *PostgreSQLRepository) Find(ctx context.Context, companyID string) (*domain.PluggyCredential, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.find_pluggy_credential")
	defer span.End()

	var sealed []byte

	found := domain.PluggyCredential{CompanyID: companyID}

	err := r.db.QueryRowContext(ctx, `SELECT client_id, client_secret, updated_at FROM pluggy_credentials WHERE company_id = $1`, companyID).
		Scan(&found.ClientID, &sealed, &found.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("repository: failed to query pluggy credential: %w", err)
	}

	if found.ClientSecret, err = r.vault.Open(companyID, sealed); err != nil {
		return nil, fmt.Errorf("repository: failed to read pluggy credential: %w", err)
	}

	return &found, nil
}

// Save also ends the connections made with another application, which can no longer be read.
func (r *PostgreSQLRepository) Save(ctx context.Context, credential *domain.PluggyCredential) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.save_pluggy_credential")
	defer span.End()

	sealed, err := r.vault.Seal(credential.CompanyID, credential.ClientSecret)
	if err != nil {
		return fmt.Errorf("repository: failed to save pluggy credential: %w", err)
	}

	credential.UpdatedAt = time.Now().UTC()

	return r.change(ctx, credential.CompanyID, credential.ClientID, `
		INSERT INTO pluggy_credentials (company_id, client_id, client_secret, updated_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (company_id) DO UPDATE SET
			client_id = EXCLUDED.client_id, client_secret = EXCLUDED.client_secret, updated_at = EXCLUDED.updated_at`,
		credential.CompanyID, credential.ClientID, sealed, credential.UpdatedAt)
}

// Delete also ends the connections made with the application, which can no longer be read.
func (r *PostgreSQLRepository) Delete(ctx context.Context, companyID string) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "postgres.delete_pluggy_credential")
	defer span.End()

	return r.change(ctx, companyID, "", `DELETE FROM pluggy_credentials WHERE company_id = $1`, companyID)
}

// change runs the statement and ends the connections of every application of the company other than clientID. They can be
// connected again, see BankConnection.IsOver.
func (r *PostgreSQLRepository) change(ctx context.Context, companyID, clientID, statement string, args ...any) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("repository: failed to change pluggy credential: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, statement, args...); err != nil {
		return fmt.Errorf("repository: failed to change pluggy credential: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE bank_connections SET status = $3, updated_at = $4
		WHERE company_id = $1 AND pluggy_client_id <> $2 AND status <> $3`,
		companyID, clientID, domain.ConnectionClosed, time.Now().UTC()); err != nil {
		return fmt.Errorf("repository: failed to end the connections of a pluggy credential: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("repository: failed to change pluggy credential: %w", err)
	}

	return nil
}
