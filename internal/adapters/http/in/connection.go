package in

import (
	"errors"
	"net/http"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/gofiber/fiber/v2"
)

// ConnectionHandler connects and disconnects banks through Pluggy.
type ConnectionHandler struct {
	Command *command.UseCase
	Query   *query.UseCase
	// SyncNow starts a sync as soon as a bank is connected, instead of leaving it to the next cycle. It can be nil.
	SyncNow func()
}

// CreateConnectToken generates a temporary accessToken to initialize the client-side Pluggy Connect Widget.
func (h *ConnectionHandler) CreateConnectToken(c *fiber.Ctx) error {
	var request pluggy.ConnectTokenRequest

	// The payload is optional, but a malformed one must not be silently ignored.
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&request); err != nil {
			return domain.Invalid(invalidBody)
		}
	}

	token, err := h.Command.CreateConnectToken(c.UserContext(), callerCompany(c), request)
	if err != nil {
		return orBadGateway(c, err)
	}

	return c.JSON(token)
}

// GetItemAccounts lists the bank accounts of a Pluggy item, so the user picks the exact one to connect.
func (h *ConnectionHandler) GetItemAccounts(c *fiber.Ctx) error {
	accounts, err := h.Query.GetItemAccounts(c.UserContext(), callerCompany(c), c.Params("itemId"))
	if err != nil {
		return orBadGateway(c, err)
	}

	return c.JSON(accounts)
}

// CreateConnection creates (or reuses) the mother account, creates the Open Finance subaccount in Midaz and binds the Pluggy
// account to it.
func (h *ConnectionHandler) CreateConnection(c *fiber.Ctx) error {
	var input command.CreateConnectionInput
	if err := c.BodyParser(&input); err != nil {
		return domain.Invalid("invalid connection payload: " + err.Error())
	}

	input.CompanyID, input.CompanyDocument = callerCompany(c), callerCompanyDocument(c)

	result, err := h.Command.CreateConnection(c.UserContext(), input)
	if err != nil {
		var refused *domain.MidazError
		if errors.As(err, &refused) && refused.StatusCode >= 400 && refused.StatusCode < 500 { // what was asked for does not fit the ledger
			return answer(c, err, http.StatusUnprocessableEntity)
		}

		return orBadGateway(c, err)
	}

	if h.SyncNow != nil {
		h.SyncNow()
	}

	return c.Status(http.StatusCreated).JSON(result)
}

// RenewConnection answers the token and the item the Connect Widget needs to update the bank login of a connection.
func (h *ConnectionHandler) RenewConnection(c *fiber.Ctx) error {
	result, err := h.Command.RenewConnection(c.UserContext(), callerCompany(c), c.Params("connectionId"))
	if err != nil {
		return orBadGateway(c, err)
	}

	return c.JSON(result)
}

// RefreshConnection reads the status of the bank login at Pluggy and stores it.
func (h *ConnectionHandler) RefreshConnection(c *fiber.Ctx) error {
	status, err := h.Command.RefreshConnection(c.UserContext(), callerCompany(c), c.Params("connectionId"))
	if err != nil {
		return orBadGateway(c, err)
	}

	return c.JSON(fiber.Map{"status": status})
}

// Disconnect ends the connection of a bank account. What was already ingested stays.
func (h *ConnectionHandler) Disconnect(c *fiber.Ctx) error {
	if err := h.Command.Disconnect(c.UserContext(), callerCompany(c), c.Params("connectionId")); err != nil {
		return orBadGateway(c, err)
	}

	return c.SendStatus(http.StatusNoContent)
}
