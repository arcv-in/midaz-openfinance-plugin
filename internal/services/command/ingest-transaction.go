package command

import (
	"context"
	"fmt"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// ingestOutcome tells what happened to a bank line.
type ingestOutcome string

const (
	ingestSkippedDuplicate ingestOutcome = "SKIPPED_DUPLICATE"
	ingestPosted           ingestOutcome = "POSTED"
	// ingestAwaiting: posted, and the external reconciler still has to tell what it is.
	ingestAwaiting ingestOutcome = "POSTED_AWAITING_RECONCILIATION"
	// ingestSkippedBeforeOpening: the line is older than the opening balance, which already includes it.
	ingestSkippedBeforeOpening ingestOutcome = "SKIPPED_BEFORE_OPENING"
	// ingestSkippedPending: the bank has not settled the line. It is not recorded, so that it is ingested
	// when the provider sends it again as settled.
	ingestSkippedPending ingestOutcome = "SKIPPED_PENDING"
)

// openingBalanceDescription names the opening balance in the statement.
const openingBalanceDescription = "Saldo inicial"

// midazCode is the Midaz transaction code of lines posted by this plugin
// (same as midaz.TransactionCode; Midaz dedup itself relies on the X-Idempotency header).
func midazCode(bankTxID string) string { return "OFP-" + bankTxID }

// awaitsReconciliation reports whether the external reconciler has to tell what a bank line is: only
// credits (deposits) on connections with reconciliation enabled. The line is posted to Midaz like any
// other, because the money is in the bank account whatever the reason. There is deliberately no timeout.
func awaitsReconciliation(conn *domain.BankConnection, tx domain.BankTransaction) bool {
	return conn.ReconciliationEnabled && tx.CreditDebitType == domain.CreditDebitCredit
}

// ingestion brings the lines of a connection into Midaz. It is the single way used by every sync path: the worker, the
// manual sync and the Pluggy webhook.
type ingestion struct {
	uc     *UseCase
	conn   *domain.BankConnection
	opened bool // the opening balance is known to be posted
}

// postOpeningBalance posts the balance the bank account had before its first imported line, once per
// connection. Without it Midaz would refuse the debits the older balance paid for. A negative balance
// is not posted: a Midaz account cannot go below zero.
func (i *ingestion) postOpeningBalance(ctx context.Context) error {
	if i.opened || i.conn.OpeningAt == nil || i.conn.OpeningBalance == nil || !i.conn.OpeningBalance.IsPositive() {
		return nil
	}

	_, err := i.post(ctx, domain.BankTransaction{
		ID:              domain.OpeningBalancePrefix + i.conn.ID,
		AccountID:       i.conn.BankAccountID,
		Amount:          *i.conn.OpeningBalance,
		CreditDebitType: domain.CreditDebitCredit,
		Description:     openingBalanceDescription,
		Currency:        connectionAssetCode,
		TransactionDate: *i.conn.OpeningAt,
		BookingDateTime: *i.conn.OpeningAt,
	}, false)
	if err != nil {
		return fmt.Errorf("opening balance: %w", err)
	}

	i.opened = true

	return nil
}

// ingest leaves out the lines the bank has not settled, makes sure the opening balance is posted,
// deduplicates, then posts the line against @external/BRL and records it.
func (i *ingestion) ingest(ctx context.Context, tx domain.BankTransaction) (ingestOutcome, error) {
	if tx.Pending {
		return ingestSkippedPending, nil
	}

	if i.conn.OpeningAt != nil && tx.BookingDateTime.Before(*i.conn.OpeningAt) {
		return ingestSkippedBeforeOpening, nil
	}

	if err := i.postOpeningBalance(ctx); err != nil {
		return "", err
	}

	return i.post(ctx, tx, awaitsReconciliation(i.conn, tx))
}

// post brings to Midaz a bank line that was not processed yet and records it. A line that was posted and could not be
// recorded has both an outcome and an error.
func (i *ingestion) post(ctx context.Context, tx domain.BankTransaction, awaits bool) (ingestOutcome, error) {
	processed, err := i.uc.TransactionRepo.IsProcessed(ctx, tx.ID)
	if err != nil {
		return "", fmt.Errorf("ingest: deduplication check failed for %s: %w", tx.ID, err)
	}

	if processed {
		return ingestSkippedDuplicate, nil
	}

	if err := i.uc.MidazRepo.PostDoubleEntryTransaction(ctx, tx, i.conn.MidazAccountAlias); err != nil {
		return "", fmt.Errorf("ingest: failed to post %s to Midaz: %w", tx.ID, err)
	}

	now := i.uc.Now()
	record := &domain.ProcessedTransaction{
		ConnectionID:         i.conn.ID,
		BankTransactionID:    tx.ID,
		MidazTransactionCode: midazCode(tx.ID),
		Amount:               tx.Amount,
		CreditDebit:          string(tx.CreditDebitType),
		Status:               domain.TxStatusPostedDirect,
		SourceAccountAlias:   domain.ExternalBRLAccountAlias,
		BookingDate:          tx.BookingDateTime,
		Transaction:          &tx,
		SyncedAt:             now,
	}

	outcome := ingestPosted
	if awaits {
		outcome, record.Status = ingestAwaiting, domain.TxStatusAwaitingReconciliation
	} else {
		record.ResolvedAt = &now
	}

	if err := i.uc.TransactionRepo.Create(ctx, record); err != nil {
		return outcome, fmt.Errorf("ingest: posted %s but failed to record it: %w", tx.ID, err)
	}

	return outcome, nil
}
