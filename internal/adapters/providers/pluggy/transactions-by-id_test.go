package pluggy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFetchTransactionsByID tests that many lines are asked for in parts, and that a part that fails is not left out.
func TestFetchTransactionsByID(t *testing.T) {
	var asked []int

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" {
			_, _ = w.Write([]byte(`{"apiKey":"key"}`))
			return
		}

		ids := strings.Split(r.URL.Query().Get("ids"), ",")
		asked = append(asked, len(ids))

		assert.Equal(t, "acc", r.URL.Query().Get("accountId"))

		if ids[0] == "down" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}

		_, _ = w.Write([]byte(`{"results":[{"id":"` + ids[0] + `","type":"CREDIT","amount":5,"date":"2026-12-02T00:00:00Z"}]}`))
	}))
	defer server.Close()

	client := NewPluggyClient(Options{BaseURL: server.URL})
	ids := make([]string, 101)
	ids[0], ids[100] = "first", "last"

	lines, err := client.FetchTransactionsByID(context.Background(), "acc", ids)
	require.NoError(t, err)
	assert.Equal(t, []int{100, 1}, asked)
	assert.Equal(t, "first", lines[0].ID)
	assert.Equal(t, "last", lines[1].ID)

	ids[100] = "down"

	_, err = client.FetchTransactionsByID(context.Background(), "acc", ids)
	require.Error(t, err)

	lines, err = client.FetchTransactionsByID(context.Background(), "acc", nil)
	require.NoError(t, err)
	assert.Empty(t, lines)
}
