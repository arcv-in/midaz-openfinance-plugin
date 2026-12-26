package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

// Processed transaction statuses.
const (
	// TxStatusPostedDirect: posted to Midaz right away against the connection's clearing account.
	TxStatusPostedDirect = "POSTED_DIRECT"
	// TxStatusAwaitingReconciliation: credit on a connection with reconciliation enabled. It is in Midaz
	// like any other line; what waits, without a timeout, is the external reconciler telling whether it
	// is the money of sales.
	TxStatusAwaitingReconciliation = "AWAITING_RECONCILIATION"
	// TxStatusPostedAfterReconciliation: the reconciler decided it is not the money of sales.
	TxStatusPostedAfterReconciliation = "POSTED_AFTER_RECONCILIATION"
	// TxStatusSettledViaReceivables: the receivables plugin wrote off the sales this deposit paid.
	TxStatusSettledViaReceivables = "SETTLED_VIA_RECEIVABLES"
)

// ProcessedTransaction records that a bank line was posted to Midaz, which is where the money and the
// statement are. It is the deduplication record and keeps where the reconciliation of the line stands.
type ProcessedTransaction struct {
	ID                   string           `json:"id"`
	ConnectionID         string           `json:"connectionId"`
	BankTransactionID    string           `json:"bankTransactionId"`
	MidazTransactionCode string           `json:"midazTransactionCode,omitempty"`      // empty only for deposits ingested before they were posted on arrival
	SettlementCode       string           `json:"settlementTransactionCode,omitempty"` // Midaz transaction that wrote off the sales
	Amount               decimal.Decimal  `json:"amount"`
	CreditDebit          string           `json:"creditDebit"`
	Status               string           `json:"status,omitempty"`             // see TxStatus* constants; empty means POSTED_DIRECT
	SourceAccountAlias   string           `json:"sourceAccountAlias,omitempty"` // Midaz account on the other side
	BookingDate          time.Time        `json:"bookingDate,omitempty"`
	Transaction          *BankTransaction `json:"transaction,omitempty"` // as the bank sent it
	SyncedAt             time.Time        `json:"syncedAt"`
	ResolvedAt           *time.Time       `json:"resolvedAt,omitempty"`
}

// HeldTransactionFilter narrows the listing of lines awaiting reconciliation.
type HeldTransactionFilter struct {
	CompanyID    string // Optional: only connections of this company
	ConnectionID string
	Limit        int
	Offset       int
}

// IsCardReconciliation reports whether the line is, or may still turn out to be, a card settlement:
// waiting for the reconciler, or already posted against a receivables account.
func (t *ProcessedTransaction) IsCardReconciliation() bool {
	switch t.Status {
	case TxStatusAwaitingReconciliation, TxStatusSettledViaReceivables:
		return true
	case TxStatusPostedAfterReconciliation:
		return t.SourceAccountAlias != "" && t.SourceAccountAlias != ExternalBRLAccountAlias
	default:
		return false
	}
}
