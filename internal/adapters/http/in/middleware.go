package in

import (
	"bytes"
	"crypto/subtle"
	"net/http"
	"regexp"
	"strings"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

const (
	headerRequestID = "X-Request-Id"
	// headerCompanyID carries the company the gateway already checked the user belongs to.
	headerCompanyID = "X-Arcv-Company-Id"
	// headerCompanyDocument carries the CNPJ of that company.
	headerCompanyDocument = "X-Arcv-Company-Document"

	// headerRole carries what the person is in that company.
	headerRole = "X-Arcv-Role"
	roleOwner  = "owner"

	localCompanyID = "arcv_company_id"
)

var safeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

// withLogging puts the logger in the context and logs each request. The body and the query stay out on purpose:
// names and documents of people go through here.
func withLogging(logger libLog.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		id := c.Get(headerRequestID)
		if !safeID.MatchString(id) {
			id = uuid.NewString()
		}

		c.Set(headerRequestID, id)

		requestLogger := logger.WithFields(headerRequestID, id)
		c.SetUserContext(libCommons.ContextWithLogger(libCommons.ContextWithHeaderID(c.UserContext(), id), requestLogger))

		start := time.Now()

		if err := c.Next(); err != nil {
			if err := WithError(c, err); err != nil {
				return err
			}
		}

		if c.Path() != "/health" {
			requestLogger.Infof("%s %s %d %s", c.Method(), c.Path(), c.Response().StatusCode(), time.Since(start).Round(time.Millisecond))
		}

		return nil
	}
}

// refuseNUL answers 400 to a JSON body with the character U+0000: the database cannot store it, and finding that out there is
// too late when the request already created something in Midaz.
func refuseNUL(c *fiber.Ctx) error {
	if bytes.Contains(c.Body(), []byte(`\u0000`)) {
		return fail(c, http.StatusBadRequest, invalidValue)
	}

	return c.Next()
}

// withInternalToken protects /v1/internal/*, called by the reconciler, the receivables plugin and the other Arcv services. When no token is
// configured the routes stay closed (503) instead of silently accepting any caller.
func withInternalToken(tokens Tokens) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if tokens.Internal == "" {
			return fail(c, http.StatusServiceUnavailable, "internal API is disabled: INTERNAL_API_TOKEN is not configured")
		}

		if !matches(bearerToken(c), tokens.Internal) {
			return fail(c, http.StatusUnauthorized, "invalid or missing internal API token (Authorization: Bearer)")
		}

		return c.Next()
	}
}

// withCaller protects the user-facing /v1 routes. Two callers are accepted:
//   - an internal service, with the internal token: sees every company;
//   - the Arcv gateway, with its own: acts for the company in X-Arcv-Company-Id, and only reaches what belongs to it.
//
// X-Arcv-* headers are only trusted together with the gateway token.
func withCaller(tokens Tokens) fiber.Handler {
	return func(c *fiber.Ctx) error {
		token := bearerToken(c)

		if matches(token, tokens.Internal) {
			return c.Next()
		}

		if !matches(token, tokens.Gateway) {
			return fail(c, http.StatusUnauthorized, "invalid or missing API token (Authorization: Bearer)")
		}

		company, err := uuid.Parse(c.Get(headerCompanyID))
		if err != nil {
			return fail(c, http.StatusBadRequest, headerCompanyID+" must be a UUID")
		}

		c.Locals(localCompanyID, company.String())

		return c.Next()
	}
}

// callerCompany returns the company the request is restricted to, or "" for internal services.
func callerCompany(c *fiber.Ctx) string {
	company, _ := c.Locals(localCompanyID).(string)

	return company
}

// callerCompanyDocument returns the CNPJ of the caller company, as registered in the gateway.
func callerCompanyDocument(c *fiber.Ctx) string {
	if callerCompany(c) == "" {
		return ""
	}

	return c.Get(headerCompanyDocument)
}

func bearerToken(c *fiber.Ctx) string {
	auth := strings.TrimSpace(c.Get(fiber.HeaderAuthorization))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		return strings.TrimSpace(auth[7:])
	}

	return ""
}

// matches never accepts an empty (not configured) token.
func matches(given, token string) bool {
	return token != "" && subtle.ConstantTimeCompare([]byte(given), []byte(token)) == 1
}
