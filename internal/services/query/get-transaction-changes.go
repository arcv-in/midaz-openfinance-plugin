package query

import (
	"context"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// ChangeView is a bank line for the services that follow the statement of every company.
type ChangeView struct {
	ID               string          `json:"id"`
	CompanyID        string          `json:"companyId"`
	ConnectionID     string          `json:"connectionId"`
	Bank             string          `json:"bank"`
	Type             string          `json:"type"`   // CREDIT or DEBIT
	Amount           decimal.Decimal `json:"amount"` // always positive
	Day              string          `json:"day"`    // YYYY-MM-DD
	Description      string          `json:"description"`
	CounterpartyName string          `json:"counterpartyName,omitempty"`
	PaymentType      string          `json:"paymentType,omitempty"`
	SyncedAt         time.Time       `json:"syncedAt"`
}

// GetTransactionChanges returns the lines ingested after a point, oldest first.
func (uc *UseCase) GetTransactionChanges(ctx context.Context, since time.Time, afterID string, limit int) ([]ChangeView, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_transaction_changes")
	defer span.End()

	lines, err := uc.TransactionRepo.FindChanges(ctx, since, afterID, limit)
	if err != nil {
		return nil, err
	}

	views := make([]ChangeView, 0, len(lines))

	for _, l := range lines {
		day := l.BookingDate
		if day.IsZero() {
			day = l.SyncedAt
		}

		view := ChangeView{
			ID: l.BankTransactionID, CompanyID: l.CompanyID, ConnectionID: l.ConnectionID, Bank: l.BankName,
			Type: domain.CreditDebitType(l.CreditDebit).Direction(), Amount: l.Amount.Abs(),
			Day: day.UTC().Format(time.DateOnly), SyncedAt: l.SyncedAt,
		}

		if l.Transaction != nil {
			view.Description, view.CounterpartyName = l.Transaction.Description, l.Transaction.CounterpartyName
			view.PaymentType = l.Transaction.PaymentType
		}

		views = append(views, view)
	}

	return views, nil
}
