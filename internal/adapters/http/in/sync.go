package in

import (
	"context"
	"net/http"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/gofiber/fiber/v2"
)

const manualSyncTimeout = 10 * time.Minute

// SyncHandler handles manual sync triggers and status queries.
type SyncHandler struct {
	Command *command.UseCase
	Query   *query.UseCase
}

// syncRequest is the body of a manual sync trigger.
type syncRequest struct {
	BankAccountID           string `json:"bank_account_id"`
	TargetMidazAccountAlias string `json:"target_midaz_account_alias"`
	FromDate                string `json:"from_date,omitempty"`
	ToDate                  string `json:"to_date,omitempty"`
}

// TriggerSync starts a sync in the background and answers without waiting for it.
func (h *SyncHandler) TriggerSync(c *fiber.Ctx) error {
	var request syncRequest
	if err := c.BodyParser(&request); err != nil {
		return domain.Invalid(invalidBody)
	}

	// The posting target is always the one stored in the connection, so a company does not inform it.
	company := callerCompany(c)
	if request.BankAccountID == "" || (company == "" && request.TargetMidazAccountAlias == "") {
		return domain.Invalid("bank_account_id and target_midaz_account_alias are required")
	}

	from, err := optionalDate(request.FromDate, "from_date")
	if err != nil {
		return err
	}

	to, err := optionalDate(request.ToDate, "to_date")
	if err != nil {
		return err
	}

	if company != "" {
		if _, err := h.Command.FindSyncConnection(c.UserContext(), company, request.BankAccountID); err != nil {
			return err
		}
	}

	logger := libCommons.NewLoggerFromContext(c.UserContext())

	go func() {
		ctx, cancel := context.WithTimeout(libCommons.ContextWithLogger(context.Background(), logger), manualSyncTimeout)
		defer cancel()

		if _, err := h.Command.SyncTransactions(ctx, command.SyncTransactionsInput{
			CompanyID: company, BankAccountID: request.BankAccountID, FromDate: from, ToDate: to,
		}); err != nil {
			logger.Errorf("Manual sync for bank account %s failed: %v", request.BankAccountID, err)
		}
	}()

	return c.Status(http.StatusAccepted).JSON(fiber.Map{"status": "queued", "message": "Synchronization triggered successfully"})
}

// GetStatus returns the current sync status and counts.
func (h *SyncHandler) GetStatus(c *fiber.Ctx) error {
	status, err := h.Query.GetSyncStatus(c.UserContext(), callerCompany(c))
	if err != nil {
		return err
	}

	return c.JSON(status)
}

// optionalDate parses a YYYY-MM-DD date. An empty one is the zero time.
func optionalDate(value, name string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}

	date, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return time.Time{}, domain.Invalid(name + " must be in YYYY-MM-DD format")
	}

	return date, nil
}
