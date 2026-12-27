// Package command has what changes something: bank connections, their lines and where the reconciliation of a line stands.
package command

import (
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/checkpoint"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/connection"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/transaction"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services"
)

const (
	// connectionAssetCode is the asset used by every Open Finance subaccount (transactions are posted in BRL).
	connectionAssetCode = "BRL"
	// defaultAccountType is used when MIDAZ_ACCOUNT_TYPE is not configured.
	defaultAccountType = "deposit"
	// importMonths is how far back the lines of a new connection are imported.
	importMonths = 3
	// pageSize is how many lines are asked for at once.
	pageSize = 100
)

// Options are the choices of who runs the service.
type Options struct {
	PluggyClientID string        // the application whose webhooks are accepted
	AccountType    string        // of the accounts created in Midaz
	Lookback       time.Duration // how much of the last sync is asked for again, for the lines the bank sends late
}

// UseCase is a struct that aggregates the repositories for simplified access in the use cases.
type UseCase struct {
	ConnectionRepo  connection.Repository
	CheckpointRepo  checkpoint.Repository
	TransactionRepo transaction.Repository
	MidazRepo       midaz.Repository
	// PluggyRepo is nil when Pluggy is not configured. Only the routes of Pluggy use it.
	PluggyRepo pluggy.Repository
	// Passport is the application of Pluggy of the companies that have their own, used in place of PluggyRepo and Provider.
	Passport *services.Passport
	// Provider is who brings the lines of the syncs.
	Provider domain.OpenFinanceProvider
	Options  Options
	// Now is the clock, in UTC.
	Now func() time.Time
}

func (uc *UseCase) accountType() string {
	if configured := strings.TrimSpace(uc.Options.AccountType); configured != "" {
		return configured
	}

	return defaultAccountType
}

// connectionStatus translates the Pluggy item status. An item that is synced or syncing is ACTIVE, the
// only status the sync worker picks up. The others are kept until an item/updated webhook clears them.
func connectionStatus(s pluggy.ItemStatus) string {
	switch s {
	case pluggy.ItemStatusUpdated, pluggy.ItemStatusUpdating:
		return domain.ConnectionActive
	default:
		return string(s)
	}
}

func metadataString(m map[string]any, key string) string {
	value, _ := m[key].(string)

	return value
}
