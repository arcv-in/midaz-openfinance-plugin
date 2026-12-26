package command

import (
	"context"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// Refusals of what the external reconciler decided about a deposit.
var (
	ErrTransactionNotFound    = &domain.Error{Kind: domain.KindNotFound, Message: "bank transaction not found"}
	ErrTransactionNotAwaiting = &domain.Error{Kind: domain.KindConflict, Message: "bank transaction is not awaiting reconciliation"}
	ErrTransactionResolved    = &domain.Error{Kind: domain.KindConflict, Message: "bank transaction was already resolved differently"}
	// ErrTransactionNotPosted: ingested by an earlier version and not in Midaz yet. The next sync cycle posts it.
	ErrTransactionNotPosted = &domain.Error{Kind: domain.KindConflict, Message: "bank transaction is not in Midaz yet"}
)

// ReleaseTransaction records that a deposit is not the money of sales. It posts nothing: the deposit went to Midaz when it
// arrived. A refusal comes with the line as it is.
func (uc *UseCase) ReleaseTransaction(ctx context.Context, bankTxID string) (*domain.ProcessedTransaction, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.release_transaction")
	defer span.End()

	line, err := uc.findTransaction(ctx, bankTxID)
	if err != nil {
		return nil, err
	}

	if line.Status != domain.TxStatusAwaitingReconciliation {
		return line, ErrTransactionNotAwaiting
	}

	return uc.resolveTransaction(ctx, line, domain.TxStatusPostedAfterReconciliation, "")
}

// SettleTransaction records that the sales a deposit paid were written off in Midaz by the receivables plugin, with the
// transaction that did it. Idempotent for the same transaction. A refusal comes with the line as it is.
func (uc *UseCase) SettleTransaction(ctx context.Context, bankTxID, midazTransactionCode string) (*domain.ProcessedTransaction, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.settle_transaction")
	defer span.End()

	line, err := uc.findTransaction(ctx, bankTxID)

	switch {
	case err != nil:
		return nil, err
	case line.Status == domain.TxStatusSettledViaReceivables && line.SettlementCode == midazTransactionCode:
		return line, nil
	case line.Status != domain.TxStatusAwaitingReconciliation:
		return line, ErrTransactionResolved
	}

	return uc.resolveTransaction(ctx, line, domain.TxStatusSettledViaReceivables, midazTransactionCode)
}

func (uc *UseCase) findTransaction(ctx context.Context, bankTxID string) (*domain.ProcessedTransaction, error) {
	line, err := uc.TransactionRepo.Find(ctx, bankTxID)
	if err != nil {
		return nil, err
	}

	if line == nil {
		return nil, ErrTransactionNotFound
	}

	return line, nil
}

func (uc *UseCase) resolveTransaction(ctx context.Context, line *domain.ProcessedTransaction, status, settlementCode string) (*domain.ProcessedTransaction, error) {
	if line.MidazTransactionCode == "" {
		return line, ErrTransactionNotPosted
	}

	resolved, err := uc.TransactionRepo.Resolve(ctx, line.BankTransactionID, status, settlementCode)
	if err != nil {
		return line, err
	}

	if !resolved {
		return line, ErrTransactionResolved
	}

	return uc.TransactionRepo.Find(ctx, line.BankTransactionID)
}
