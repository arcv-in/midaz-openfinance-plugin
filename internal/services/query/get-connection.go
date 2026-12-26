package query

import (
	"context"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// GetConnection returns a bank connection whatever its status, or domain.ErrConnectionNotFound: a deposit from
// before the consent expired still has to be resolved.
func (uc *UseCase) GetConnection(ctx context.Context, id string) (*domain.BankConnection, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_connection")
	defer span.End()

	conn, err := uc.ConnectionRepo.Find(ctx, id)
	if err != nil {
		return nil, err
	}

	if conn == nil {
		return nil, domain.ErrConnectionNotFound
	}

	return conn, nil
}
