package command

import (
	"context"
	"fmt"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// CreateConnectToken returns what opens the Pluggy Connect Widget.
func (uc *UseCase) CreateConnectToken(ctx context.Context, companyID string, request pluggy.ConnectTokenRequest) (*pluggy.ConnectTokenResponse, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.create_connect_token")
	defer span.End()

	if companyID != "" {
		if request.ItemID != "" {
			item, err := uc.PluggyRepo.GetItem(ctx, request.ItemID)
			if err != nil {
				return nil, err
			}

			if !item.BelongsTo(companyID) {
				return nil, fmt.Errorf("%w: Pluggy item %s", domain.ErrNotFound, request.ItemID)
			}
		}

		var options pluggy.ConnectTokenOptions
		if request.Options != nil {
			options = *request.Options
		}

		// The item created with this token is tied to the company, which is what authorizes it to
		// read the item later. The webhook is the one configured in Pluggy.
		options.ClientUserID = companyID
		options.WebhookURL = ""
		// A second item for the same bank login would bring every line again under new IDs, and they
		// would be posted twice.
		options.AvoidDuplicates = true
		request.Options = &options
	}

	return uc.PluggyRepo.CreateConnectToken(ctx, &request)
}
