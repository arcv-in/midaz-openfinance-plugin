package command

import (
	"context"
	"errors"
	"fmt"
	"strings"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

const (
	maxClientID     = 100
	maxClientSecret = 500
)

// SaveCredential stores the Pluggy application of a company, after checking with Pluggy that it works.
func (uc *UseCase) SaveCredential(ctx context.Context, companyID, clientID, clientSecret string) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.save_credential")
	defer span.End()

	clientID, clientSecret = strings.TrimSpace(clientID), strings.TrimSpace(clientSecret)

	if clientID == "" || clientSecret == "" {
		return domain.Invalid("clientId and clientSecret are required")
	}

	if len(clientID) > maxClientID || len(clientSecret) > maxClientSecret {
		return domain.Invalid("clientId or clientSecret is too long")
	}

	if !uc.Passport.CredentialRepo.Available() {
		return &domain.Error{Kind: domain.KindConflict, Message: "credentials cannot be stored: PLUGGY_CREDENTIALS_ENCRYPTION_KEY is not configured"}
	}

	credential := domain.PluggyCredential{CompanyID: companyID, ClientID: clientID, ClientSecret: clientSecret}

	if err := uc.Passport.Open(credential).Authenticate(ctx); err != nil {
		if errors.Is(err, domain.ErrPluggyCredential) {
			return domain.Invalid("Pluggy refused this credential")
		}

		return fmt.Errorf("failed to check the credential at Pluggy: %w", err)
	}

	return uc.Passport.CredentialRepo.Save(ctx, &credential)
}

// DeleteCredential makes the company use the application of the plugin again. The banks connected with the credential are
// disconnected, and resume when they are connected again.
func (uc *UseCase) DeleteCredential(ctx context.Context, companyID string) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.delete_credential")
	defer span.End()

	return uc.Passport.CredentialRepo.Delete(ctx, companyID)
}

// application is who a company connects banks through.
type application struct {
	pluggy.Repository
	// clientID is empty for the application of the plugin.
	clientID string
}

// owns tells whether the company may use the item. Every item of its own application is its own, whoever created it: the
// ones authorized in the panel of Pluggy do not have the company in them.
func (a application) owns(companyID string, item *pluggy.PluggyItem) bool {
	return a.clientID != "" || item.BelongsTo(companyID)
}

// applicationOf returns the application of the company or, when it has none, the one of the plugin.
func (uc *UseCase) applicationOf(ctx context.Context, companyID string) (application, error) {
	own, clientID, err := uc.Passport.OfCompany(ctx, companyID)
	if err != nil {
		return application{}, err
	}

	if own == nil {
		return application{Repository: uc.PluggyRepo}, nil
	}

	return application{Repository: own, clientID: clientID}, nil
}

// pluggyOf returns the application a bank was connected with, whatever the company uses now: no other can read it.
func (uc *UseCase) pluggyOf(ctx context.Context, conn *domain.BankConnection) (pluggy.Repository, error) {
	if conn.PluggyClientID == "" {
		return uc.PluggyRepo, nil
	}

	return uc.Passport.OfConnection(ctx, conn.CompanyID, conn.PluggyClientID)
}

// providerOf returns who brings the lines of a connection.
func (uc *UseCase) providerOf(ctx context.Context, conn *domain.BankConnection) (domain.OpenFinanceProvider, error) {
	if conn.PluggyClientID == "" {
		return uc.Provider, nil
	}

	return uc.pluggyOf(ctx, conn)
}
