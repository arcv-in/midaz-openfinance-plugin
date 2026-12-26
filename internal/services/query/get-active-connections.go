package query

import (
	"context"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// GetActiveConnections returns the connections of every company to be synced.
func (uc *UseCase) GetActiveConnections(ctx context.Context) ([]domain.BankConnection, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_active_connections")
	defer span.End()

	return uc.ConnectionRepo.FindActive(ctx)
}
