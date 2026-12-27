package query

import (
	"context"
	"sync"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// AccountView is a connected bank account. Balance, number and branch come live from the provider
// and are left out when it cannot inform them.
type AccountView struct {
	ID                    string           `json:"id"` // account ID at the provider, the one POST /v1/sync expects
	ConnectionID          string           `json:"connectionId"`
	Provider              string           `json:"provider"`
	InstitutionName       string           `json:"institutionName"`
	BranchCode            string           `json:"branchCode,omitempty"`
	Number                string           `json:"number,omitempty"`
	Type                  string           `json:"type,omitempty"`
	Balance               *decimal.Decimal `json:"balance,omitempty"`
	MidazAccountAlias     string           `json:"midazAccountAlias"`
	MotherAccountAlias    string           `json:"motherAccountAlias,omitempty"`
	ReconciliationEnabled bool             `json:"reconciliationEnabled"`
	Status                string           `json:"status"`
	LastSyncAt            *time.Time       `json:"lastSyncAt,omitempty"`
	LastSyncStatus        string           `json:"lastSyncStatus,omitempty"`
}

// GetAccounts returns the connected bank accounts of a company, or all of them without companyID.
func (uc *UseCase) GetAccounts(ctx context.Context, companyID string) ([]AccountView, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_accounts")
	defer span.End()

	conns, err := uc.ConnectionRepo.FindOverviews(ctx, companyID)
	if err != nil {
		return nil, err
	}

	var mu sync.Mutex

	byID := map[string]domain.BankAccount{}

	uc.forEachConsent(ctx, detailsTimeout, conns, func(ctx context.Context, c domain.ConnectionOverview) error {
		details, err := uc.detailsOf(ctx, c)
		if err != nil {
			return err
		}

		accounts, err := details.ListAccounts(ctx, c.ConsentID)
		if err != nil {
			return err
		}

		mu.Lock()
		defer mu.Unlock()

		for _, a := range accounts {
			byID[a.ID] = a
		}

		return nil
	})

	views := make([]AccountView, 0, len(conns))

	for _, c := range conns {
		bank := byID[c.BankAccountID] // zero value when the provider did not answer
		views = append(views, AccountView{
			ID:                    c.BankAccountID,
			ConnectionID:          c.ID,
			Provider:              c.Provider,
			InstitutionName:       c.BankName,
			BranchCode:            bank.BranchCode,
			Number:                bank.Number,
			Type:                  bank.Type,
			Balance:               bank.Balance,
			MidazAccountAlias:     c.MidazAccountAlias,
			MotherAccountAlias:    c.MotherAccountAlias,
			ReconciliationEnabled: c.ReconciliationEnabled,
			Status:                c.Status,
			LastSyncAt:            c.LastSyncAt,
			LastSyncStatus:        c.LastSyncStatus,
		})
	}

	return views, nil
}
