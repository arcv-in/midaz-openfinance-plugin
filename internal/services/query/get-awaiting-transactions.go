package query

import (
	"context"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// GetAwaitingTransactions returns the deposits the reconciler has not told what they are. They are already in Midaz.
func (uc *UseCase) GetAwaitingTransactions(ctx context.Context, filter domain.HeldTransactionFilter) ([]domain.ProcessedTransaction, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_awaiting_transactions")
	defer span.End()

	return uc.TransactionRepo.FindAwaiting(ctx, filter)
}
