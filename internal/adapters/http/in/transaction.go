package in

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/gofiber/fiber/v2"
)

// TransactionHandler answers the bank statement, and takes what the external Arcv reconciler decided about its lines.
type TransactionHandler struct {
	Command *command.UseCase
	Query   *query.UseCase
}

// GetTransactions returns one page of the bank statement as Midaz has it, newest first.
// Query params: connectionId, type (CREDIT or DEBIT), from, to, q, limit, offset.
func (h *TransactionHandler) GetTransactions(c *fiber.Ctx) error {
	limit, err := queryCount(c, "limit")
	if err != nil {
		return err
	}

	offset, err := queryCount(c, "offset")
	if err != nil {
		return err
	}

	filter, err := statementFilter(c, callerCompany(c))
	if err != nil {
		return err
	}

	filter.Limit, filter.Offset = limit, offset

	lines, totals, err := h.Query.GetTransactions(c.UserContext(), filter)
	if err != nil {
		return err
	}

	return c.JSON(fiber.Map{
		"items": lines, "count": len(lines), "total": totals.Count, "credit": totals.Credit, "debit": totals.Debit,
	})
}

// GetStatement gives another service every line of a period, of one company or of all, with the filters of GetTransactions.
func (h *TransactionHandler) GetStatement(c *fiber.Ctx) error {
	filter, err := statementFilter(c, c.Query("companyId"))
	if err != nil {
		return err
	}

	lines, err := h.Query.GetStatement(c.UserContext(), filter)
	if err != nil {
		return err
	}

	return c.JSON(fiber.Map{"items": lines})
}

// GetStatementLine gives another service one line of the statement.
func (h *TransactionHandler) GetStatementLine(c *fiber.Ctx) error {
	line, err := h.Query.GetStatementLine(c.UserContext(), c.Params("bankTransactionId"))
	if err != nil {
		return err
	}

	return c.JSON(line)
}

// GetChanges lets another service follow the statement of every company. since is the syncedAt, and afterId the id, of
// the last line it read.
func (h *TransactionHandler) GetChanges(c *fiber.Ctx) error {
	var since time.Time

	if value := c.Query("since"); value != "" {
		var err error
		if since, err = time.Parse(time.RFC3339Nano, value); err != nil {
			return domain.Invalid("since must be an RFC 3339 time")
		}
	}

	limit, err := queryCount(c, "limit")
	if err != nil {
		return err
	}

	changes, err := h.Query.GetTransactionChanges(c.UserContext(), since, c.Query("afterId"), limit)
	if err != nil {
		return err
	}

	return c.JSON(fiber.Map{"items": changes})
}

// GetAwaiting lists the deposits the reconciler has not told what they are. They are already in Midaz.
// Query params: connectionId, limit, offset. A limit or an offset that is not a number counts as none.
func (h *TransactionHandler) GetAwaiting(c *fiber.Ctx) error {
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))

	lines, err := h.Query.GetAwaitingTransactions(c.UserContext(), domain.HeldTransactionFilter{
		CompanyID:    callerCompany(c),
		ConnectionID: strings.TrimSpace(c.Query("connectionId")),
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		return err
	}

	return list(c, lines)
}

// Release records that a deposit is not the money of sales. The name of the route is from when the deposit was only
// posted to Midaz here.
func (h *TransactionHandler) Release(c *fiber.Ctx) error {
	line, err := h.Command.ReleaseTransaction(c.UserContext(), c.Params("bankTransactionId"))
	if err != nil {
		return refuseWithLine(c, err, line)
	}

	return c.JSON(line)
}

// settleRequest says which Midaz transaction wrote off the sales a deposit paid.
type settleRequest struct {
	BankTransactionID    string `json:"bankTransactionId"`
	MidazTransactionCode string `json:"midazTransactionCode"`
}

// Settle records that the receivables plugin wrote off in Midaz the sales a deposit paid.
func (h *TransactionHandler) Settle(c *fiber.Ctx) error {
	var request settleRequest
	if err := c.BodyParser(&request); err != nil {
		return domain.Invalid(invalidBody)
	}

	if request.BankTransactionID == "" {
		return domain.Invalid("bankTransactionId is required")
	}

	if request.MidazTransactionCode == "" {
		return domain.Invalid("midazTransactionCode is required")
	}

	line, err := h.Command.SettleTransaction(c.UserContext(), request.BankTransactionID, request.MidazTransactionCode)
	if err != nil {
		return refuseWithLine(c, err, line)
	}

	return c.JSON(fiber.Map{"status": "recorded", "bankTransactionId": request.BankTransactionID, "transaction": line})
}

// refuseWithLine answers a conflict with the line as it is, so that the reconciler sees what was decided before.
func refuseWithLine(c *fiber.Ctx, err error, line *domain.ProcessedTransaction) error {
	var refusal *domain.Error
	if errors.As(err, &refusal) && refusal.Kind == domain.KindConflict {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": err.Error(), "transaction": line})
	}

	return orBadGateway(c, err)
}

// statementFilter reads the filters of the statement.
func statementFilter(c *fiber.Ctx, companyID string) (domain.StatementFilter, error) {
	filter := domain.StatementFilter{
		CompanyID:    companyID,
		ConnectionID: strings.TrimSpace(c.Query("connectionId")),
		Direction:    strings.ToUpper(strings.TrimSpace(c.Query("type"))),
		Search:       strings.TrimSpace(c.Query("q")),
	}

	if filter.Direction != "" && filter.Direction != domain.DirectionCredit && filter.Direction != domain.DirectionDebit {
		return filter, domain.Invalid("type must be CREDIT or DEBIT")
	}

	var err error
	if filter.From, err = queryDay(c, "from"); err != nil {
		return filter, err
	}

	filter.To, err = queryDay(c, "to")

	return filter, err
}
