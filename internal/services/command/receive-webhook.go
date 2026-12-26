package command

import (
	"context"
	"fmt"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// ErrWebhookUnauthorized is returned when the event is of another Pluggy application.
var ErrWebhookUnauthorized = &domain.Error{Kind: domain.KindUnauthorized, Message: "unauthorized webhook"}

const (
	eventTransactionsCreated = "transactions/created"
	eventTransactionsUpdated = "transactions/updated"
)

// itemEvents are the events that only change the status of the connections of an item.
var itemEvents = map[string]string{
	"item/updated":             domain.ConnectionActive,
	"item/login_succeeded":     domain.ConnectionActive,
	"item/error":               string(pluggy.ItemStatusLoginError),
	"item/waiting_user_input":  string(pluggy.ItemStatusWaitingUserInput),
	"item/waiting_user_action": string(pluggy.ItemStatusWaitingUserInput),
	"item/deleted":             domain.ConnectionDisconnected,
}

// ReceiveWebhook processes a notification of Pluggy, whose signature was already verified.
func (uc *UseCase) ReceiveWebhook(ctx context.Context, event pluggy.WebhookEvent) error {
	logger, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.receive_webhook")
	defer span.End()

	if uc.Options.PluggyClientID != "" && event.ClientID != "" && event.ClientID != uc.Options.PluggyClientID {
		return fmt.Errorf("%w client_id: %s", ErrWebhookUnauthorized, event.ClientID)
	}

	logger.Infof("Processing Pluggy webhook event: %s (eventId: %s, itemId: %s)", event.Event, event.EventID, event.ItemID)

	// An update is how a pending line becomes settled. The lines already ingested are skipped.
	if event.Event == eventTransactionsCreated || event.Event == eventTransactionsUpdated {
		return uc.receiveTransactions(ctx, event)
	}

	status, known := itemEvents[event.Event]
	if !known {
		logger.Infof("Ignoring unhandled Pluggy event: %s", event.Event)

		return nil
	}

	return uc.ConnectionRepo.UpdateStatus(ctx, event.ItemID, status)
}

func (uc *UseCase) receiveTransactions(ctx context.Context, event pluggy.WebhookEvent) error {
	logger := libCommons.NewLoggerFromContext(ctx)

	conn, err := uc.findEventConnection(ctx, event)
	if err != nil {
		return err
	}

	if conn == nil {
		logger.Warnf("No active bank connection found for webhook accountId %s (itemId: %s)", event.AccountID, event.ItemID)

		return nil
	}

	if conn.IsOver() { // another account of the same bank login is still connected
		return nil
	}

	txs, err := uc.fetchEventTransactions(ctx, event)
	if err != nil {
		return err
	}

	lines := &ingestion{uc: uc, conn: conn}
	posted, held := 0, 0

	for _, tx := range txs {
		outcome, err := lines.ingest(ctx, tx)
		if err != nil {
			logger.Errorf("Failed to ingest transaction %s: %v", tx.ID, err)
		}

		switch outcome {
		case ingestPosted:
			posted++
		case ingestAwaiting:
			held++
		}
	}

	logger.Infof("Webhook ingestion: %d transaction(s) posted to Midaz, plus %d awaiting reconciliation", posted, held)

	// Without moving the date the worker resumes from. The lines are already in: failing would only make Pluggy send them again.
	if err := uc.markSynced(ctx, conn.ID, posted+held); err != nil {
		logger.Errorf("Failed to update sync checkpoint for connection %s: %v", conn.ID, err)
	}

	return nil
}

// findEventConnection looks for the connection of the account, then of the item. Returns nil when there is none.
func (uc *UseCase) findEventConnection(ctx context.Context, event pluggy.WebhookEvent) (*domain.BankConnection, error) {
	conn, err := uc.ConnectionRepo.FindByAccount(ctx, event.AccountID)
	if err != nil {
		return nil, fmt.Errorf("failed to lookup bank connection for account %s: %w", event.AccountID, err)
	}

	if conn != nil {
		return conn, nil
	}

	if conn, err = uc.ConnectionRepo.Find(ctx, event.ItemID); err != nil {
		return nil, fmt.Errorf("failed to lookup bank connection for item %s: %w", event.ItemID, err)
	}

	return conn, nil
}

// fetchEventTransactions reads the lines of the event by ID, or with the link Pluggy sent.
func (uc *UseCase) fetchEventTransactions(ctx context.Context, event pluggy.WebhookEvent) ([]domain.BankTransaction, error) {
	link := event.GetTransactionsLink()

	switch {
	case event.Event == eventTransactionsUpdated:
		txs, err := uc.PluggyRepo.FetchTransactionsByID(ctx, event.AccountID, event.TransactionIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch updated transactions of account %s: %w", event.AccountID, err)
		}

		return txs, nil
	case link != "":
		txs, err := uc.PluggyRepo.FetchAllTransactionsFromLink(ctx, link)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch transactions from link %s: %w", link, err)
		}

		return txs, nil
	case event.AccountID != "":
		page, err := uc.PluggyRepo.FetchTransactions(ctx, event.AccountID, time.Time{}, time.Time{}, 1, pageSize)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch transactions for account %s: %w", event.AccountID, err)
		}

		return page.Transactions, nil
	default:
		return nil, nil
	}
}

func (uc *UseCase) markSynced(ctx context.Context, connectionID string, records int) error {
	checkpoint := &domain.SyncCheckpoint{ConnectionID: connectionID, Status: domain.SyncSuccess, RecordsSynced: records, LastSyncedAt: uc.Now()}

	previous, err := uc.CheckpointRepo.Find(ctx, connectionID)
	if err != nil {
		return err
	}

	if previous != nil {
		checkpoint.LastBookingDate = previous.LastBookingDate
	}

	return uc.CheckpointRepo.Save(ctx, checkpoint)
}
