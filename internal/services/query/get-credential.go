package query

import (
	"context"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// CredentialView tells which Pluggy application a company has, without the secret.
type CredentialView struct {
	Available  bool                     `json:"available"`  // whether credentials can be stored at all
	Credential *domain.PluggyCredential `json:"credential"` // null when the company uses the application of the plugin
}

// GetCredential returns the Pluggy application of a company.
func (uc *UseCase) GetCredential(ctx context.Context, companyID string) (*CredentialView, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_credential")
	defer span.End()

	if !uc.Passport.CredentialRepo.Available() {
		return &CredentialView{}, nil
	}

	found, err := uc.Passport.CredentialRepo.Find(ctx, companyID)
	if err != nil {
		return nil, err
	}

	return &CredentialView{Available: true, Credential: found}, nil
}
