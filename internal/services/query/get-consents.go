package query

import (
	"context"
	"sync"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

const (
	statusExpired = "EXPIRED"
	statusRevoked = "REVOKED"
)

// ConsentView is one authorization given at a bank. It may cover several accounts.
// The provider's consent ID is a credential-like reference and is deliberately not exposed.
type ConsentView struct {
	ID          string     `json:"id"` // ID of the first connection made with this consent
	Institution string     `json:"institution"`
	Provider    string     `json:"provider"`
	Status      string     `json:"status"`
	Permissions []string   `json:"permissions"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	AccountIDs  []string   `json:"accountIds"`
}

// GetConsents groups the connections of a company, or all of them without companyID, by the consent that authorized them.
func (uc *UseCase) GetConsents(ctx context.Context, companyID string) ([]ConsentView, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_consents")
	defer span.End()

	conns, err := uc.ConnectionRepo.FindOverviews(ctx, companyID)
	if err != nil {
		return nil, err
	}

	var mu sync.Mutex

	byConsent := map[string]*domain.BankConsent{}

	uc.forEachConsent(ctx, detailsTimeout, conns, func(ctx context.Context, c domain.ConnectionOverview) error {
		details, err := uc.detailsOf(ctx, c)
		if err != nil {
			return err
		}

		consent, err := details.GetConsent(ctx, c.ConsentID)
		if err != nil {
			return err
		}

		mu.Lock()
		defer mu.Unlock()

		byConsent[c.ConsentID] = consent

		return nil
	})

	views, index := make([]ConsentView, 0, len(conns)), map[string]int{}

	for _, c := range conns {
		key := c.Provider + "|" + c.ConsentID
		if c.ConsentID == "" {
			key = c.ID // nothing to group by
		}

		if i, ok := index[key]; ok {
			views[i].AccountIDs = append(views[i].AccountIDs, c.BankAccountID)

			continue
		}

		view := ConsentView{
			ID:          c.ID,
			Institution: c.BankName,
			Provider:    c.Provider,
			Status:      consentStatus(c.Status),
			Permissions: []string{},
			CreatedAt:   c.CreatedAt,
			AccountIDs:  []string{c.BankAccountID},
		}

		if consent := byConsent[c.ConsentID]; consent != nil && uc.canDescribe(c) {
			view.describe(consent, uc.Now())
		}

		index[key] = len(views)

		views = append(views, view)
	}

	return views, nil
}

// describe fills in what the bank says about the consent now.
func (v *ConsentView) describe(consent *domain.BankConsent, now time.Time) {
	v.CreatedAt, v.ExpiresAt = consent.CreatedAt, consent.ExpiresAt

	if consent.Permissions != nil {
		v.Permissions = consent.Permissions
	}

	switch {
	case consent.RevokedAt != nil:
		v.Status = statusRevoked
	case consent.ExpiresAt != nil && !consent.ExpiresAt.After(now):
		v.Status = statusExpired
	}
}

// consentStatus translates the item status Pluggy reports at connection time: an item that is
// UPDATED or UPDATING has a valid authorization. Every other status is shown as stored.
func consentStatus(stored string) string {
	switch stored {
	case "UPDATED", "UPDATING":
		return domain.ConnectionActive
	default:
		return stored
	}
}
