package command

import (
	"context"
	"fmt"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// SyncConnection brings the lines the bank has since the last sync, and stores where to go on from. A line that fails is
// logged and asked for again in the next one.
func (uc *UseCase) SyncConnection(ctx context.Context, conn domain.BankConnection) error {
	logger, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.sync_connection")
	defer span.End()

	checkpoint, err := uc.CheckpointRepo.Find(ctx, conn.ID)
	if err != nil {
		return fmt.Errorf("failed to read sync checkpoint for connection %s: %w", conn.ID, err)
	}

	now := uc.Now()
	from := uc.syncStart(conn, checkpoint, now)
	lines := &ingestion{uc: uc, conn: &conn}

	// Also here because an account without lines has a balance too.
	if err := lines.postOpeningBalance(ctx); err != nil {
		logger.Errorf("Failed to post the opening balance of connection %s: %v", conn.ID, err)
	}

	latest := from
	if checkpoint != nil && checkpoint.LastBookingDate.After(from) {
		latest = checkpoint.LastBookingDate // the lookback is for this cycle only
	}

	var (
		firstMissing time.Time // booking date of the oldest line still to be ingested
		posted, held int
	)

	status := domain.SyncSuccess

	err = uc.eachTransaction(ctx, conn.BankAccountID, from, now, func(tx domain.BankTransaction) {
		outcome, err := lines.ingest(ctx, tx)
		if err != nil {
			logger.Errorf("Failed to ingest transaction %s: %v", tx.ID, err)

			status = domain.SyncFailed
		}

		if (err != nil || outcome == ingestSkippedPending) && (firstMissing.IsZero() || tx.BookingDateTime.Before(firstMissing)) {
			firstMissing = tx.BookingDateTime
		}

		switch outcome {
		case ingestPosted:
			posted++
		case ingestAwaiting:
			held++
		default:
			return
		}

		if tx.BookingDateTime.After(latest) {
			latest = tx.BookingDateTime
		}
	})
	if err != nil {
		logger.Errorf("Failed to sync connection %s: %v", conn.ID, err)

		status = domain.SyncFailed
	}

	// A line the ledger refused, such as a debit above the balance, or that the bank has not settled yet
	// has to be asked for again: moving past it would lose it. The lines already ingested are skipped as
	// duplicates.
	if !firstMissing.IsZero() && firstMissing.Before(latest) {
		latest = firstMissing
	}

	if err := uc.CheckpointRepo.Save(ctx, &domain.SyncCheckpoint{
		ConnectionID: conn.ID, LastBookingDate: latest, Status: status, RecordsSynced: posted + held, LastSyncedAt: now,
	}); err != nil {
		return fmt.Errorf("failed to save sync checkpoint for connection %s: %w", conn.ID, err)
	}

	logger.Infof("Finished sync for connection %s: %d new transaction(s) posted to Midaz, plus %d awaiting reconciliation", conn.ID, posted, held)

	return nil
}

// syncStart is the first day to ask for: some time before the last line, to catch delayed postings, or the start of the
// import when the connection has no line yet.
func (uc *UseCase) syncStart(conn domain.BankConnection, checkpoint *domain.SyncCheckpoint, now time.Time) time.Time {
	switch {
	case checkpoint != nil && !checkpoint.LastBookingDate.IsZero():
		return checkpoint.LastBookingDate.Add(-uc.Options.Lookback)
	case conn.OpeningAt != nil:
		return *conn.OpeningAt
	default:
		return now.AddDate(0, -importMonths, 0)
	}
}
