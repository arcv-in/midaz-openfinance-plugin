package command

import (
	"context"
	"fmt"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// ErrSyncConnectionNotFound is returned when no bank connection exists for the requested account.
var ErrSyncConnectionNotFound = &domain.Error{Kind: domain.KindNotFound, Message: "sync: no bank connection found for account"}

// SyncTransactionsInput is a period of a bank account to be brought on request.
type SyncTransactionsInput struct {
	CompanyID     string // Optional: refuse connections of any other company
	BankAccountID string
	FromDate      time.Time
	ToDate        time.Time
}

// SyncResult captures the statistics of a completed sync.
type SyncResult struct {
	RecordsFetched int
	RecordsPosted  int
	RecordsHeld    int // posted too, and awaiting reconciliation
	RecordsSkipped int
	RecordsFailed  int
}

// FindSyncConnection returns the connection of a bank account, or ErrSyncConnectionNotFound unless it is connected, and by
// the company when there is one.
func (uc *UseCase) FindSyncConnection(ctx context.Context, companyID, bankAccountID string) (*domain.BankConnection, error) {
	conn, err := uc.ConnectionRepo.FindByAccount(ctx, bankAccountID)
	if err != nil {
		return nil, fmt.Errorf("sync: failed to look up connection for account %s: %w", bankAccountID, err)
	}

	if conn == nil || conn.IsOver() || (companyID != "" && conn.CompanyID != companyID) {
		return nil, fmt.Errorf("%w: %s", ErrSyncConnectionNotFound, bankAccountID)
	}

	return conn, nil
}

// SyncTransactions brings the lines of a period, page by page. It does not touch the checkpoint: the worker goes on from
// where it was.
func (uc *UseCase) SyncTransactions(ctx context.Context, input SyncTransactionsInput) (SyncResult, error) {
	logger, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.sync_transactions")
	defer span.End()

	var result SyncResult

	conn, err := uc.FindSyncConnection(ctx, input.CompanyID, input.BankAccountID)
	if err != nil {
		return result, err
	}

	lines := &ingestion{uc: uc, conn: conn}

	err = uc.eachTransaction(ctx, conn, input.FromDate, input.ToDate, func(tx domain.BankTransaction) {
		result.RecordsFetched++

		outcome, err := lines.ingest(ctx, tx)
		if err != nil {
			logger.Errorf("Failed to ingest transaction %s: %v", tx.ID, err)
		}

		switch outcome {
		case "":
			result.RecordsFailed++
		case ingestPosted:
			result.RecordsPosted++
		case ingestAwaiting:
			result.RecordsHeld++
		default:
			result.RecordsSkipped++
		}
	})

	return result, err
}

// eachTransaction reads every page of a period of the provider of a connection.
func (uc *UseCase) eachTransaction(ctx context.Context, conn *domain.BankConnection, from, to time.Time, visit func(domain.BankTransaction)) error {
	provider, err := uc.providerOf(ctx, conn)
	if err != nil {
		return err
	}

	for current := 1; ; current++ {
		page, err := provider.FetchTransactions(ctx, conn.BankAccountID, from, to, current, pageSize)
		if err != nil {
			return fmt.Errorf("provider error fetching page %d of %s: %w", current, conn.BankAccountID, err)
		}

		if page == nil || len(page.Transactions) == 0 {
			return nil
		}

		for _, tx := range page.Transactions {
			visit(tx)
		}

		if page.TotalPages > 0 && current >= page.TotalPages {
			return nil
		}
	}
}
