package query

import (
	"context"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// GetMotherAccounts returns the Midaz accounts (client CNPJ accounts) that Open Finance accounts hang under, of one company
// when companyID is given.
func (uc *UseCase) GetMotherAccounts(ctx context.Context, companyID string) ([]domain.MidazAccount, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_mother_accounts")
	defer span.End()

	return uc.MidazRepo.ListMotherAccounts(ctx, companyID)
}
