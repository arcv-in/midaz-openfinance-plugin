// Package services has what the commands and the queries share.
package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/credential"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// Refusals of the application of a company.
var (
	// ErrCredentialRefused is returned when Pluggy no longer accepts the credential.
	ErrCredentialRefused = &domain.Error{Kind: domain.KindConflict, Message: "Pluggy refused the credential of the company"}
	// ErrCredentialGone is returned for a bank whose application is not the one of the company anymore.
	ErrCredentialGone = &domain.Error{Kind: domain.KindConflict, Message: "the Pluggy credential this bank was connected with was removed"}
)

// Passport opens Pluggy with the credential of a company. A nil Passport is of a plugin where no company has one.
type Passport struct {
	CredentialRepo credential.Repository
	Open           func(domain.PluggyCredential) pluggy.Repository
}

// OfCompany returns the application the company connects banks with, and its client ID. It is nil when the company has
// none, and the one of the plugin is used. A credential that does not work is an error: the company is never moved to the
// application of the plugin, which is paid, without knowing.
func (p *Passport) OfCompany(ctx context.Context, companyID string) (pluggy.Repository, string, error) {
	if p == nil || companyID == "" {
		return nil, "", nil
	}

	found, err := p.CredentialRepo.Find(ctx, companyID)
	if err != nil || found == nil {
		return nil, "", err
	}

	client := p.Open(*found)

	if err := client.Authenticate(ctx); err != nil {
		if errors.Is(err, domain.ErrPluggyCredential) {
			return nil, "", ErrCredentialRefused
		}

		return nil, "", fmt.Errorf("failed to authenticate at Pluggy with the credential of company %s: %w", companyID, err)
	}

	return client, found.ClientID, nil
}

// OfConnection returns the application a bank was connected with, or ErrCredentialGone.
func (p *Passport) OfConnection(ctx context.Context, companyID, clientID string) (pluggy.Repository, error) {
	client, current, err := p.OfCompany(ctx, companyID)
	if err != nil {
		return nil, err
	}

	if client == nil || current != clientID {
		return nil, ErrCredentialGone
	}

	return client, nil
}
