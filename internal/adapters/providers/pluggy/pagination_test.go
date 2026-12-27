package pluggy

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchTransactionsFollowsTheCursor(t *testing.T) {
	next := map[string]string{
		"":     `"?accountId=acc&after=p2"`,
		"p2":   `null`,
		"loop": `"?accountId=acc&after=loop"`,
		"evil": `"https://attacker.example/steal"`,
	}
	first := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" {
			_, _ = w.Write([]byte(`{"apiKey": "key"}`))
			return
		}
		after := r.URL.Query().Get("after")
		cursor := next[after]
		if after == "" {
			assert.Equal(t, "2026-12-01", r.URL.Query().Get("dateFrom"))
			if first != "" {
				cursor = next[first]
			}
		}
		_, _ = fmt.Fprintf(w, `{"results": [{"id": "tx-%s", "amount": 1, "type": "CREDIT", "date": "2026-12-02"}], "next": %s}`, after, cursor)
	}))
	defer server.Close()

	client := NewPluggyClient(Options{BaseURL: server.URL})
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	fetch := func() (int, error) {
		page, err := client.FetchTransactions(context.Background(), "acc", from, time.Time{}, 1, 100)
		if err != nil {
			return 0, err
		}
		assert.Equal(t, "acc", page.Transactions[len(page.Transactions)-1].AccountID)
		return page.TotalRecords, nil
	}

	n, err := fetch()
	require.NoError(t, err)
	assert.Equal(t, 2, n)

	first = "loop"
	_, err = fetch()
	assert.ErrorContains(t, err, "repeats")

	first = "evil"
	_, err = fetch()
	assert.ErrorContains(t, err, "refusing transactions link")
}

// TestLinesComeOldestFirst tests the order of the lines, across pages, in every way of asking for them.
func TestLinesComeOldestFirst(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/auth":
			_, _ = w.Write([]byte(`{"apiKey": "key"}`))
		case r.URL.Query().Get("after") == "":
			_, _ = w.Write([]byte(`{"results": [
				{"id": "newest", "amount": -9, "type": "DEBIT", "date": "2026-12-04T10:00:00Z"},
				{"id": "same-debit", "amount": -5, "type": "DEBIT", "date": "2026-12-03T10:00:00Z"}
			], "next": "?accountId=acc&after=p2"}`))
		default:
			_, _ = w.Write([]byte(`{"results": [
				{"id": "same-credit", "amount": 5, "type": "CREDIT", "date": "2026-12-03T10:00:00Z"},
				{"id": "oldest", "amount": 9, "type": "CREDIT", "date": "2026-12-02T10:00:00Z"}
			], "next": null}`))
		}
	}))
	defer server.Close()

	client := NewPluggyClient(Options{BaseURL: server.URL})
	for name, fetch := range map[string]func() ([]domain.BankTransaction, error){
		"period": func() ([]domain.BankTransaction, error) {
			page, err := client.FetchTransactions(context.Background(), "acc", time.Time{}, time.Time{}, 1, 100)
			if err != nil {
				return nil, err
			}
			return page.Transactions, nil
		},
		"link": func() ([]domain.BankTransaction, error) {
			return client.FetchAllTransactionsFromLink(context.Background(), "?accountId=acc")
		},
		"ids": func() ([]domain.BankTransaction, error) {
			return client.FetchTransactionsByID(context.Background(), "acc", []string{"newest"})
		},
	} {
		lines, err := fetch()
		require.NoError(t, err, name)

		var ids []string
		for _, line := range lines {
			ids = append(ids, line.ID)
		}
		assert.Equal(t, []string{"oldest", "same-credit", "same-debit", "newest"}, ids, name)
	}
}
