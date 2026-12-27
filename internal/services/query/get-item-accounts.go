package query

import (
	"context"
	"fmt"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// ItemAccounts are the bank accounts of a Pluggy item, so the user picks the exact one to connect.
type ItemAccounts struct {
	ItemID      string               `json:"itemId"`
	Status      pluggy.ItemStatus    `json:"status"`
	Institution string               `json:"institution"`
	Items       []domain.BankAccount `json:"items"`
	Count       int                  `json:"count"`
}

// GetItemAccounts returns domain.ErrNotFound when the item was not created by the company.
func (uc *UseCase) GetItemAccounts(ctx context.Context, companyID, itemID string) (*ItemAccounts, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_item_accounts")
	defer span.End()

	bank, ownClientID, err := uc.Passport.OfCompany(ctx, companyID)
	if err != nil {
		return nil, err
	}

	own := ownClientID != ""
	if !own {
		bank = uc.PluggyRepo
	}

	item, err := bank.GetItem(ctx, itemID)
	if err != nil {
		return nil, err
	}

	if !own && !item.BelongsTo(companyID) { // every item of the application of the company is its own
		return nil, fmt.Errorf("%w: Pluggy item %s", domain.ErrNotFound, itemID)
	}

	accounts, err := bank.ListAccounts(ctx, itemID)
	if err != nil {
		return nil, err
	}

	result := &ItemAccounts{ItemID: item.ID, Status: item.Status, Items: accounts, Count: len(accounts)}
	if item.Connector != nil {
		result.Institution = item.Connector.Name
	}

	if own && len(accounts) > 0 {
		result.Institution = item.Institution(&accounts[0])
	}

	return result, nil
}
