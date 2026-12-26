// Package in is what the gateway, the other services and Pluggy can call.
package in

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/gofiber/fiber/v2"
)

const (
	invalidBody  = "invalid request body"
	invalidValue = "the request has an invalid value"
	unavailable  = "a service this request depends on is unavailable, try again"
)

var statuses = map[domain.Kind]int{
	domain.KindInvalid:      http.StatusBadRequest,
	domain.KindUnauthorized: http.StatusUnauthorized,
	domain.KindNotFound:     http.StatusNotFound,
	domain.KindConflict:     http.StatusConflict,
}

// WithError is the error handler of the app. What is not a refusal is logged, and the caller only learns that it failed.
func WithError(c *fiber.Ctx, err error) error {
	var routing *fiber.Error
	if errors.As(err, &routing) && routing.Code < http.StatusInternalServerError {
		return fail(c, routing.Code, http.StatusText(routing.Code))
	}

	return answer(c, err, http.StatusInternalServerError)
}

func fail(c *fiber.Ctx, status int, message string) error {
	return c.Status(status).JSON(fiber.Map{"error": message})
}

// orBadGateway answers 502 to an error nobody recognises: it is from Midaz or from the bank, which the route depends on.
func orBadGateway(c *fiber.Ctx, err error) error { return answer(c, err, http.StatusBadGateway) }

// answer turns an error into an answer. Errors it does not recognise get the fallback status. What the database or another
// service said is logged, never answered.
func answer(c *fiber.Ctx, err error, fallback int) error {
	var (
		refusal      *domain.Error
		fromDatabase interface{ SQLState() string }
	)

	status, message := fallback, err.Error()

	switch {
	case errors.As(err, &refusal):
		return fail(c, statuses[refusal.Kind], message)
	case errors.Is(err, domain.ErrItemNotFound):
		return fail(c, http.StatusNotFound, "bank item not found")
	case errors.Is(err, domain.ErrUntrustedLink),
		errors.As(err, &fromDatabase) && strings.HasPrefix(fromDatabase.SQLState(), "22"): // data exception: the caller's value does not fit
		status, message = http.StatusBadRequest, invalidValue
	case fromDatabase != nil:
		status, message = http.StatusInternalServerError, "internal error"
	case errors.Is(err, domain.ErrLedgerUnavailable), unreachable(err), fallback == http.StatusBadGateway:
		status, message = http.StatusBadGateway, unavailable
	case fallback == http.StatusInternalServerError:
		message = "internal error"
	}

	libCommons.NewLoggerFromContext(c.UserContext()).Errorf("%s %s: %v", c.Method(), c.Path(), err)

	return fail(c, status, message)
}

// unreachable tells whether a call to another service got no answer, or a failure of its own.
func unreachable(err error) bool {
	var (
		ledger  *domain.MidazError
		call    *url.Error
		network *net.OpError
	)

	if errors.As(err, &ledger) {
		return ledger.StatusCode >= http.StatusInternalServerError
	}

	return errors.As(err, &call) && (call.Timeout() || errors.As(err, &network) || errors.Is(err, io.EOF))
}

// list answers a list the way every route does.
func list[T any](c *fiber.Ctx, items []T) error {
	return c.JSON(fiber.Map{"items": items, "count": len(items)})
}

// queryCount reads an optional number that can not be negative.
func queryCount(c *fiber.Ctx, name string) (int, error) {
	value := c.Query(name)
	if value == "" {
		return 0, nil
	}

	n, err := strconv.ParseUint(value, 10, 31)
	if err != nil {
		return 0, domain.Invalid(name + " must be a non-negative integer")
	}

	return int(n), nil
}

// queryDay reads an optional day.
func queryDay(c *fiber.Ctx, name string) (*time.Time, error) {
	value := c.Query(name)
	if value == "" {
		return nil, nil
	}

	day, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return nil, domain.Invalid(name + " must be YYYY-MM-DD")
	}

	return &day, nil
}
