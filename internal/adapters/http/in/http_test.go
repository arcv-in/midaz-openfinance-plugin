package in

import (
	"fmt"
	"io"
	"net"
	"net/url"
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
)

const (
	unavailableBody = `{"error":"a service this request depends on is unavailable, try again"}`
	internalBody    = `{"error":"internal error"}`
)

// TestFailures tests which errors the caller can read, in a route that only depends on the database and in one that depends on
// Midaz. What the database or another service said is only logged.
func TestFailures(t *testing.T) {
	refused := &net.OpError{Op: "dial", Err: errDown}

	for name, tc := range map[string]struct {
		err          error
		status       int
		body         string
		fromServices int // the status when the route depends on another service
	}{
		"invalid":              {domain.Invalid("bad day"), 400, `{"error":"bad day"}`, 400},
		"wrapped refusal":      {fmt.Errorf("%w: item 1", domain.ErrNotFound), 404, `{"error":"not found: item 1"}`, 404},
		"item gone":            {fmt.Errorf("password=secret: %w", domain.ErrItemNotFound), 404, `{"error":"bank item not found"}`, 404},
		"link to another host": {fmt.Errorf("%w to password=secret", domain.ErrUntrustedLink), 400, `{"error":"the request has an invalid value"}`, 400},
		"value does not fit":   {&pq.Error{Code: "22003", Message: "password=secret"}, 400, `{"error":"the request has an invalid value"}`, 400},
		"database":             {&pq.Error{Code: "42P01", Message: "password=secret"}, 500, internalBody, 500},
		"no statement":         {fmt.Errorf("%w: password=secret", domain.ErrLedgerUnavailable), 502, unavailableBody, 502},
		"midaz fails":          {&domain.MidazError{StatusCode: 503, Message: "password=secret"}, 502, unavailableBody, 502},
		"another service down": {&url.Error{Op: "Post", URL: "http://password=secret", Err: refused}, 502, unavailableBody, 502},
		"hung up":              {&url.Error{Op: "Post", URL: "http://x", Err: io.EOF}, 502, unavailableBody, 502},
		"bad address":          {&url.Error{Op: "parse", URL: "password=secret", Err: errDown}, 500, internalBody, 502},
		"midaz refuses":        {&domain.MidazError{StatusCode: 400, Message: "password=secret"}, 500, internalBody, 502},
		"anything else":        {errDown, 500, internalBody, 502},
		"fiber fails":          {fiber.ErrInternalServerError, 500, internalBody, 502},
	} {
		t.Run(name, func(t *testing.T) {
			s := ready(t)
			s.checkpoints.EXPECT().FindSummary(whatever, companyA).Return(nil, tc.err)

			status, body := s.person("GET", "/v1/sync/status", "")
			assert.Equal(t, tc.status, status)
			assert.JSONEq(t, tc.body, body)

			s.ledger.EXPECT().ListMotherAccounts(whatever, companyA).Return(nil, tc.err)

			status, body = s.person("GET", "/v1/mother-accounts", "")
			assert.Equal(t, tc.fromServices, status)

			if status == 502 {
				assert.JSONEq(t, unavailableBody, body)
			}
		})
	}
}
