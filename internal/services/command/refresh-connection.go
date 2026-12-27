package command

import (
	"context"
	"fmt"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
)

// RefreshConnection reads the status of the bank login at Pluggy and stores it in every connection that uses it, so that
// a renewed connection goes back to syncing without waiting for the webhook.
func (uc *UseCase) RefreshConnection(ctx context.Context, companyID, connectionID string) (string, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.refresh_connection")
	defer span.End()

	conn, err := uc.findOwnConnection(ctx, companyID, connectionID)
	if err != nil {
		return "", err
	}

	bank, err := uc.pluggyOf(ctx, conn)
	if err != nil {
		return "", err
	}

	item, err := bank.GetItem(ctx, conn.ConsentID)
	if err != nil {
		return "", err
	}

	status := connectionStatus(item.Status)
	if err := uc.ConnectionRepo.UpdateStatus(ctx, conn.ConsentID, status); err != nil {
		return "", fmt.Errorf("failed to update connection %s: %w", conn.ID, err)
	}

	return status, nil
}
