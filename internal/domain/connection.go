package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

// BankConnection stores the authorization and link between an external bank and a Midaz account,
// supporting subaccount hierarchy under a Mother Account (CNPJ master) and reconciliation configuration.
type BankConnection struct {
	ID                               string    `json:"id"`
	CompanyID                        string    `json:"companyId,omitempty"` // Owner company in the Arcv gateway, empty for connections created before companies existed
	Provider                         string    `json:"provider"`            // "openfinance" or "pluggy"
	BankCompe                        string    `json:"bankCompe"`
	BankAccountID                    string    `json:"bankAccountId"`
	MidazAccountAlias                string    `json:"midazAccountAlias"`
	MotherAccountID                  string    `json:"motherAccountId,omitempty"`
	MotherAccountAlias               string    `json:"motherAccountAlias,omitempty"`
	ReconciliationEnabled            bool      `json:"reconciliationEnabled"`
	ReconciliationReceivablesAccount string    `json:"reconciliationReceivablesAccount,omitempty"`
	ConsentID                        string    `json:"consentId"`
	PluggyClientID                   string    `json:"-"` // Application of the company it was connected with, empty for the one of the plugin
	AccessToken                      string    `json:"accessToken"`
	RefreshToken                     string    `json:"refreshToken"`
	TokenExpiresAt                   time.Time `json:"tokenExpiresAt"`
	Status                           string    `json:"status"` // "ACTIVE", "EXPIRED", "REVOKED"
	CreatedAt                        time.Time `json:"createdAt"`
	UpdatedAt                        time.Time `json:"updatedAt"`

	// Balance the bank account had at OpeningAt, before the first imported line. Both are nil for
	// connections created before it existed and when the bank does not inform the balance.
	OpeningAt      *time.Time       `json:"openingAt,omitempty"`
	OpeningBalance *decimal.Decimal `json:"openingBalance,omitempty"`
}

// ConnectionActive is the only status the sync worker picks up.
const ConnectionActive = "ACTIVE"

// Statuses of a connection that is over. Both can be connected again, see Reopen.
const (
	// ConnectionDisconnected: the bank or the provider ended it.
	ConnectionDisconnected = "DISCONNECTED"
	// ConnectionClosed: the merchant disconnected it. Provider events do not change it anymore.
	ConnectionClosed = "CLOSED"
)

// IsOver tells whether the connection was ended, by the merchant or by the bank.
func (c *BankConnection) IsOver() bool {
	return ConnectionIsOver(c.Status)
}

// ConnectionIsOver is BankConnection.IsOver for a status alone.
func ConnectionIsOver(status string) bool {
	return status == ConnectionClosed || status == ConnectionDisconnected
}

// SyncCheckpoint records the incremental cursor for continuous bank sync.
type SyncCheckpoint struct {
	ID              string    `json:"id"`
	ConnectionID    string    `json:"connectionId"`
	LastBookingDate time.Time `json:"lastBookingDate"`
	PaginationKey   string    `json:"paginationKey"`
	Status          string    `json:"status"` // see the Sync* constants
	RecordsSynced   int       `json:"recordsSynced"`
	LastSyncedAt    time.Time `json:"lastSyncedAt"`
}

// Statuses of a sync checkpoint.
const (
	SyncIdle    = "IDLE" // nothing was synced yet
	SyncSuccess = "SUCCESS"
	SyncFailed  = "FAILED"
)
