package in

import (
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/gofiber/fiber/v2"
)

// AccountHandler answers what is connected.
type AccountHandler struct{ Query *query.UseCase }

// GetAccounts returns the connected bank accounts.
func (h *AccountHandler) GetAccounts(c *fiber.Ctx) error {
	accounts, err := h.Query.GetAccounts(c.UserContext(), callerCompany(c))
	if err != nil {
		return err
	}

	return list(c, accounts)
}

// GetConsents returns the Open Finance authorizations behind the connected accounts.
func (h *AccountHandler) GetConsents(c *fiber.Ctx) error {
	consents, err := h.Query.GetConsents(c.UserContext(), callerCompany(c))
	if err != nil {
		return err
	}

	return list(c, consents)
}

// GetMotherAccounts returns the Midaz accounts marked as mother accounts. A company only sees its own.
func (h *AccountHandler) GetMotherAccounts(c *fiber.Ctx) error {
	accounts, err := h.Query.GetMotherAccounts(c.UserContext(), callerCompany(c))
	if err != nil {
		return orBadGateway(c, err)
	}

	return list(c, accounts)
}

// GetLoans returns the credit contracts the banks tell about, of one company or of all.
func (h *AccountHandler) GetLoans(c *fiber.Ctx) error {
	loans, failed, err := h.Query.GetLoans(c.UserContext(), c.Query("companyId"))
	if err != nil {
		return err
	}

	return c.JSON(fiber.Map{"items": loans, "failed": failed})
}

// connectionView is what the reconciler needs to know about a bank connection. Consent and tokens
// are deliberately left out.
type connectionView struct {
	ID                               string `json:"id"`
	CompanyID                        string `json:"companyId,omitempty"`
	BankCompe                        string `json:"bankCompe"`
	Status                           string `json:"status"`
	MidazAccountAlias                string `json:"midazAccountAlias"`
	MotherAccountAlias               string `json:"motherAccountAlias,omitempty"`
	ReconciliationEnabled            bool   `json:"reconciliationEnabled"`
	ReconciliationReceivablesAccount string `json:"reconciliationReceivablesAccount,omitempty"`
}

// GetConnection returns the ledger side of a bank connection.
func (h *AccountHandler) GetConnection(c *fiber.Ctx) error {
	conn, err := h.Query.GetConnection(c.UserContext(), c.Params("connectionId"))
	if err != nil {
		return err
	}

	return c.JSON(connectionView{
		ID:                               conn.ID,
		CompanyID:                        conn.CompanyID,
		BankCompe:                        conn.BankCompe,
		Status:                           conn.Status,
		MidazAccountAlias:                conn.MidazAccountAlias,
		MotherAccountAlias:               conn.MotherAccountAlias,
		ReconciliationEnabled:            conn.ReconciliationEnabled,
		ReconciliationReceivablesAccount: conn.ReconciliationReceivablesAccount,
	})
}
