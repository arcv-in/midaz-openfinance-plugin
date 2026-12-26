package in

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCaller tests who can call, and for which company.
func TestCaller(t *testing.T) {
	const path = "/v1/transactions/awaiting-reconciliation"

	for name, tc := range map[string]struct {
		headers map[string]string
		want    int
	}{
		"no token":                {map[string]string{headerCompanyID: companyA}, 401},
		"wrong token":             {bearer("wrong", companyA), 401},
		"not a bearer":            {map[string]string{"Authorization": "Basic " + gatewayToken, headerCompanyID: companyA}, 401},
		"gateway without company": {bearer(gatewayToken, ""), 400},
		"gateway invalid company": {bearer(gatewayToken, "x"), 400},
		"gateway other casing":    {bearer(gatewayToken, strings.ToUpper(companyA)), 200},
		"another service":         {bearer(internalToken, ""), 200},
	} {
		s := ready(t)
		s.transactions.EXPECT().FindAwaiting(whatever, whatever).AnyTimes()

		status, _ := s.send("GET", path, "", tc.headers)
		assert.Equal(t, tc.want, status, name)
	}

	status, _ := newServer(t, Tokens{}).send("GET", path, "", bearer("", companyA))
	assert.Equal(t, 401, status, "no configured token means closed")
}

// TestInternalToken tests that the token of the gateway does not open the routes between services.
func TestInternalToken(t *testing.T) {
	for path, method := range map[string]string{
		"/v1/internal/transactions/awaiting-reconciliation": "GET", "/v1/internal/transactions/changes": "GET", "/v1/internal/transactions/mark-processed": "POST",
		"/v1/internal/transactions/L1/post": "POST", "/v1/internal/connections/conn": "GET", "/v1/internal/statement": "GET", "/v1/internal/statement/L1": "GET",
		"/v1/internal/loans": "GET",
	} {
		for _, token := range []string{"", "wrong", gatewayToken} {
			status, _ := ready(t).send(method, path, "{}", bearer(token, companyA))
			assert.Equal(t, 401, status, path)
		}

		status, _ := newServer(t, Tokens{}).send(method, path, "{}", bearer(internalToken, ""))
		assert.Equal(t, 503, status, "closed when no token is configured")
	}
}

// TestNUL tests the character the database can not store.
func TestNUL(t *testing.T) {
	refuses(t, 400, "POST", map[string]string{"/v1/connections/pluggy": `{"itemId":"a\u0000b"}`})
}

// TestRequestID tests that the id of the gateway is kept, and that anything else is replaced.
func TestRequestID(t *testing.T) {
	s := ready(t)

	for sent, kept := range map[string]bool{"req-1": true, "a b\r\nx": false, "": false} {
		request := httptest.NewRequest("GET", "/health", nil)
		request.Header.Set(headerRequestID, sent)

		response, err := s.app.Test(request)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		assert.Equal(t, kept, response.Header.Get(headerRequestID) == sent, sent)
	}
}
