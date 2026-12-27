// Package bootstrap puts the service together.
package bootstrap

import (
	"database/sql"
	"time"

	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	libOpentelemetry "github.com/LerianStudio/lib-commons/v2/commons/opentelemetry"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/in"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/checkpoint"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/connection"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/credential"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/transaction"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/gofiber/fiber/v2"
)

// UseCases are the operations of the service.
type UseCases struct {
	Command *command.UseCase
	Query   *query.UseCase
}

// NewUseCases connects the use cases to the repositories.
func NewUseCases(db *sql.DB, ledger midaz.Repository, banks Banks, options command.Options) UseCases {
	connections := connection.NewPostgreSQLRepository(db)
	checkpoints := checkpoint.NewPostgreSQLRepository(db)
	transactions := transaction.NewPostgreSQLRepository(db)
	passport := &services.Passport{CredentialRepo: credential.NewPostgreSQLRepository(db, banks.Vault), Open: banks.OpenPluggy}
	now := func() time.Time { return time.Now().UTC() }

	return UseCases{
		Command: &command.UseCase{
			ConnectionRepo: connections, CheckpointRepo: checkpoints, TransactionRepo: transactions,
			MidazRepo: ledger, PluggyRepo: banks.Pluggy, Passport: passport, Provider: banks.Provider, Options: options, Now: now,
		},
		Query: &query.UseCase{
			ConnectionRepo: connections, CheckpointRepo: checkpoints, TransactionRepo: transactions,
			MidazRepo: ledger, PluggyRepo: banks.Pluggy, Passport: passport, Provider: banks.Provider, Now: now,
		},
	}
}

// AppOptions are the choices of who runs the service about its routes.
type AppOptions struct {
	Tokens         in.Tokens
	PluginHost     string
	WebhookSecrets []string // of Pluggy
	SyncNow        func()   // see in.ConnectionHandler
}

// NewApp puts the use cases behind their routes.
func NewApp(useCases UseCases, options AppOptions, logger libLog.Logger, telemetry *libOpentelemetry.Telemetry) *fiber.App {
	handlers := in.Handlers{
		Accounts:     &in.AccountHandler{Query: useCases.Query},
		Transactions: &in.TransactionHandler{Command: useCases.Command, Query: useCases.Query},
		Syncs:        &in.SyncHandler{Command: useCases.Command, Query: useCases.Query},
		Manifest:     &in.ManifestHandler{PluginHost: options.PluginHost},
	}

	if useCases.Command.PluggyRepo != nil {
		handlers.Connections = &in.ConnectionHandler{Command: useCases.Command, Query: useCases.Query, SyncNow: options.SyncNow}
		handlers.Credentials = &in.CredentialHandler{Command: useCases.Command, Query: useCases.Query}
		handlers.Webhooks = &in.WebhookHandler{Command: useCases.Command, SigningSecrets: options.WebhookSecrets}
	}

	return in.NewRouter(logger, telemetry, options.Tokens, handlers)
}
