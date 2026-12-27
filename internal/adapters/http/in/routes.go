package in

import (
	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	libHTTP "github.com/LerianStudio/lib-commons/v2/commons/net/http"
	libOpentelemetry "github.com/LerianStudio/lib-commons/v2/commons/opentelemetry"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"
)

const appName = "midaz-plugin-openfinance"

// Handlers answer the routes. Connections, Credentials and Webhooks are nil when Pluggy is not configured, and their routes do not exist.
type Handlers struct {
	Accounts     *AccountHandler
	Connections  *ConnectionHandler
	Credentials  *CredentialHandler
	Transactions *TransactionHandler
	Syncs        *SyncHandler
	Webhooks     *WebhookHandler
	Manifest     *ManifestHandler
}

// Tokens say who is calling: the gateway, for a person, or another service. Without the one of the gateway, only the services can call.
type Tokens struct{ Internal, Gateway string }

// NewRouter registers the routes to the Server.
func NewRouter(logger libLog.Logger, telemetry *libOpentelemetry.Telemetry, tokens Tokens, h Handlers) *fiber.App {
	f := fiber.New(fiber.Config{
		DisableStartupMessage: true,
		AppName:               appName,
		Immutable:             true,
		ErrorHandler:          WithError,
	})

	f.Use(withLogging(logger))
	f.Use(recover.New())

	if telemetry != nil && telemetry.EnableTelemetry {
		f.Use(libHTTP.NewTelemetryMiddleware(telemetry).WithTelemetry(telemetry, "/health"))
	}

	// Probe and the manifest of the Midaz Console.
	f.Get("/health", func(c *fiber.Ctx) error { return c.JSON(fiber.Map{"status": "healthy", "app": appName}) })
	f.Get("/api/manifest", h.Manifest.GetManifest)

	// Pluggy, which signs what it sends.
	if h.Webhooks != nil {
		f.Post("/webhooks/pluggy", h.Webhooks.Receive)
	}

	v1 := f.Group("/v1", refuseNUL)

	// The reconciler, the receivables plugin and the other services, which see every company.
	internal := v1.Group("/internal", withInternalToken(tokens))
	internal.Get("/transactions/awaiting-reconciliation", h.Transactions.GetAwaiting)
	internal.Get("/transactions/changes", h.Transactions.GetChanges)
	internal.Post("/transactions/mark-processed", h.Transactions.Settle)
	internal.Post("/transactions/:bankTransactionId/post", h.Transactions.Release)
	internal.Get("/connections/:connectionId", h.Accounts.GetConnection)
	internal.Get("/statement", h.Transactions.GetStatement)
	internal.Get("/statement/:bankTransactionId", h.Transactions.GetStatementLine)
	internal.Get("/loans", h.Accounts.GetLoans)

	// Everything from here on needs a caller, and before the routes, so that who has no token does not learn which ones exist.
	v1.Use(withCaller(tokens))

	// What is connected, and what moved.
	v1.Get("/accounts", h.Accounts.GetAccounts)
	v1.Get("/consents", h.Accounts.GetConsents)
	v1.Get("/mother-accounts", h.Accounts.GetMotherAccounts)
	v1.Get("/transactions", h.Transactions.GetTransactions)
	v1.Get("/transactions/awaiting-reconciliation", h.Transactions.GetAwaiting)
	v1.Post("/sync", h.Syncs.TriggerSync)
	v1.Get("/sync/status", h.Syncs.GetStatus)

	// Connecting banks through Pluggy.
	if h.Connections != nil {
		v1.Post("/connect-token/pluggy", h.Connections.CreateConnectToken)
		v1.Get("/pluggy/items/:itemId/accounts", h.Connections.GetItemAccounts)
		v1.Post("/connections/pluggy", h.Connections.CreateConnection)
		v1.Post("/connections/:connectionId/renew", h.Connections.RenewConnection)
		v1.Post("/connections/:connectionId/refresh", h.Connections.RefreshConnection)
		v1.Delete("/connections/:connectionId", h.Connections.Disconnect)
	}

	// The Pluggy application of the company, used in place of the one of the plugin.
	if h.Credentials != nil {
		v1.Get("/pluggy/credential", companyOnly, h.Credentials.GetCredential)
		v1.Put("/pluggy/credential", companyOnly, ownerOnly, h.Credentials.SaveCredential)
		v1.Delete("/pluggy/credential", companyOnly, ownerOnly, h.Credentials.DeleteCredential)
	}

	return f
}
