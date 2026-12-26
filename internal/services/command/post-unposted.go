package command

import (
	"context"
	"errors"
	"fmt"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// PostUnposted posts the deposits an earlier version kept out of Midaz until they were reconciled. One that
// fails does not stop the others.
func (uc *UseCase) PostUnposted(ctx context.Context) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.post_unposted")
	defer span.End()

	lines, err := uc.TransactionRepo.FindUnposted(ctx)
	if err != nil {
		return err
	}

	var errs []error

	for _, l := range lines {
		if err := uc.postStored(ctx, l); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", l.BankTransactionID, err))
		}
	}

	return errors.Join(errs...)
}

func (uc *UseCase) postStored(ctx context.Context, line domain.ProcessedTransaction) error {
	if line.Transaction == nil {
		return errors.New("no stored payload")
	}

	conn, err := uc.ConnectionRepo.Find(ctx, line.ConnectionID)
	if err != nil {
		return err
	}

	if conn == nil {
		return fmt.Errorf("bank connection %s not found", line.ConnectionID)
	}

	if err := uc.MidazRepo.PostDoubleEntryTransaction(ctx, *line.Transaction, conn.MidazAccountAlias); err != nil {
		return err
	}

	return uc.TransactionRepo.SetPosted(ctx, line.BankTransactionID, midazCode(line.BankTransactionID), domain.ExternalBRLAccountAlias)
}
