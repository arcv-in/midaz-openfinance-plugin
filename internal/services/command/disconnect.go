package command

import (
	"context"
	"errors"
	"fmt"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services"
)

// findOwnConnection returns a stored connection. The one of another company does not exist for the caller.
func (uc *UseCase) findOwnConnection(ctx context.Context, companyID, connectionID string) (*domain.BankConnection, error) {
	conn, err := uc.ConnectionRepo.Find(ctx, connectionID)
	if err != nil {
		return nil, fmt.Errorf("failed to look up connection %s: %w", connectionID, err)
	}

	if conn == nil || conn.ConsentID == "" || (companyID != "" && conn.CompanyID != companyID) {
		return nil, fmt.Errorf("%w: connection %s", domain.ErrNotFound, connectionID)
	}

	return conn, nil
}

// Disconnect ends a connection and withdraws the bank authorization, unless another connected account
// depends on it. The lines already ingested stay, and those awaiting reconciliation can still be reconciled.
func (uc *UseCase) Disconnect(ctx context.Context, companyID, connectionID string) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.disconnect")
	defer span.End()

	conn, err := uc.findOwnConnection(ctx, companyID, connectionID)
	if err != nil {
		return err
	}

	if conn.Status == domain.ConnectionClosed {
		return nil
	}

	if conn.Status != domain.ConnectionDisconnected {
		shared, err := uc.ConnectionRepo.IsConsentShared(ctx, conn.ConsentID, conn.ID)
		if err != nil {
			return fmt.Errorf("failed to look up the other accounts of Pluggy item %s: %w", conn.ConsentID, err)
		}

		if !shared {
			if err := uc.deleteItem(ctx, conn); err != nil {
				return err
			}
		}
	}

	if err := uc.ConnectionRepo.UpdateStatus(ctx, conn.ID, domain.ConnectionClosed); err != nil {
		return fmt.Errorf("failed to close connection %s: %w", conn.ID, err)
	}

	return nil
}

// deleteItem withdraws the bank authorization. Without a credential that works there is no way to, and the merchant still
// has to be able to disconnect.
func (uc *UseCase) deleteItem(ctx context.Context, conn *domain.BankConnection) error {
	bank, err := uc.pluggyOf(ctx, conn)
	if errors.Is(err, services.ErrCredentialGone) || errors.Is(err, services.ErrCredentialRefused) {
		libCommons.NewLoggerFromContext(ctx).Warnf("Pluggy item of connection %s was not deleted: %v", conn.ID, err)

		return nil
	}

	if err != nil {
		return err
	}

	return bank.DeleteItem(ctx, conn.ConsentID)
}
