package in

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/gofiber/fiber/v2"
)

// WebhookHandler receives the notifications of Pluggy.
type WebhookHandler struct {
	Command *command.UseCase
	// SigningSecrets are the ones accepted. With no secrets all deliveries are rejected (fail closed).
	SigningSecrets []string
}

// Receive processes an event. The signature covers the raw body, and is verified before trusting anything in it.
func (h *WebhookHandler) Receive(c *fiber.Ctx) error {
	if err := pluggy.VerifyWebhookSignature(c.Get(pluggy.SignatureHeader), c.Body(), h.SigningSecrets, time.Now()); err != nil {
		return fail(c, http.StatusUnauthorized, "invalid webhook signature")
	}

	var event pluggy.WebhookEvent
	if err := json.Unmarshal(c.Body(), &event); err != nil {
		return domain.Invalid("invalid webhook json payload")
	}

	if event.Event == "" {
		return domain.Invalid("missing event type")
	}

	if err := h.Command.ReceiveWebhook(c.UserContext(), event); err != nil {
		return err
	}

	return c.JSON(fiber.Map{"status": "received", "eventId": event.EventID})
}
