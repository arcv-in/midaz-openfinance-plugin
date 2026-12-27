package in

import (
	"net/http"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/gofiber/fiber/v2"
)

// CredentialHandler keeps the Pluggy application of a company. The secret comes in and is never answered.
type CredentialHandler struct {
	Command *command.UseCase
	Query   *query.UseCase
}

// GetCredential answers the application of the company, or null.
func (h *CredentialHandler) GetCredential(c *fiber.Ctx) error {
	view, err := h.Query.GetCredential(c.UserContext(), callerCompany(c))
	if err != nil {
		return err
	}

	return c.JSON(view)
}

// SaveCredential stores the application of the company, or replaces it.
func (h *CredentialHandler) SaveCredential(c *fiber.Ctx) error {
	var input struct {
		ClientID     string `json:"clientId"`
		ClientSecret string `json:"clientSecret"`
	}

	if err := c.BodyParser(&input); err != nil {
		return domain.Invalid(invalidBody)
	}

	if err := h.Command.SaveCredential(c.UserContext(), callerCompany(c), input.ClientID, input.ClientSecret); err != nil {
		return orBadGateway(c, err)
	}

	return h.GetCredential(c)
}

// DeleteCredential makes the company use the application of the plugin again.
func (h *CredentialHandler) DeleteCredential(c *fiber.Ctx) error {
	if err := h.Command.DeleteCredential(c.UserContext(), callerCompany(c)); err != nil {
		return err
	}

	return c.SendStatus(http.StatusNoContent)
}

// companyOnly refuses the internal services, which act for no company.
func companyOnly(c *fiber.Ctx) error {
	if callerCompany(c) == "" {
		return fail(c, http.StatusBadRequest, "this route needs a company")
	}

	return c.Next()
}

// ownerOnly refuses who does not own the company, before anything they sent is read.
func ownerOnly(c *fiber.Ctx) error {
	if c.Get(headerRole) != roleOwner {
		return fail(c, http.StatusForbidden, "only an owner of the company can do this")
	}

	return c.Next()
}
