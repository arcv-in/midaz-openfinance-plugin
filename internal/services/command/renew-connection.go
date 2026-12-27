package command

import (
	"context"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
)

// RenewConnectionResult is what the Connect Widget needs to update a bank login.
type RenewConnectionResult struct {
	AccessToken string `json:"accessToken"`
	ItemID      string `json:"itemId"`
}

// RenewConnection opens the bank login of an existing connection again, instead of creating a new one.
func (uc *UseCase) RenewConnection(ctx context.Context, companyID, connectionID string) (*RenewConnectionResult, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.renew_connection")
	defer span.End()

	conn, err := uc.findOwnConnection(ctx, companyID, connectionID)
	if err != nil {
		return nil, err
	}

	bank, err := uc.pluggyOf(ctx, conn)
	if err != nil {
		return nil, err
	}

	token, err := bank.CreateConnectToken(ctx, &pluggy.ConnectTokenRequest{
		ItemID:  conn.ConsentID,
		Options: &pluggy.ConnectTokenOptions{ClientUserID: conn.CompanyID},
	})
	if err != nil {
		return nil, err
	}

	return &RenewConnectionResult{AccessToken: token.AccessToken, ItemID: conn.ConsentID}, nil
}
