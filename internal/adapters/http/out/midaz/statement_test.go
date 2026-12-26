package midaz

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const base = "/v1/organizations/org/ledgers/led/accounts"

// ledger is a client of a Midaz that answers these bodies, by method and address. What is not there is a 404.
func ledger(t *testing.T, answers map[string]string) *Client {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer token", r.Header.Get("Authorization"))

		answer, ok := answers[r.Method+" "+r.URL.RequestURI()]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}

		if status, body, failed := strings.Cut(answer, "|"); failed {
			var code int
			_, _ = fmt.Sscan(status, &code)
			w.WriteHeader(code)
			answer = body
		}

		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)

	return NewClient(Options{OnboardingURL: server.URL, TransactionURL: server.URL, OrganizationID: "org", LedgerID: "led", AuthToken: "token"})
}

// TestListBankLines tests that every page is read, that only what moved money is a line, and that a movement that did not come
// from the bank has the id and the date of Midaz.
func TestListBankLines(t *testing.T) {
	from, to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	booked := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)

	client := ledger(t, map[string]string{
		"GET " + base + "/alias/@bank": `{"id":"acc"}`,
		"GET " + base + "/acc/operations?end_date=2026-12-05&limit=100&start_date=2026-12-01": `{"next_cursor":"2","items":[
			{"id":"op1","transactionId":"m1","type":"CREDIT","description":"PIX","amount":{"value":"10.5"},"createdAt":"2026-12-03T00:00:00Z",
			 "metadata":{"open_finance_tx_id":"L1","booked_at":"2026-12-02T03:00:00Z","counterparty_name":"Loja","payment_type":"PIX"}},
			{"id":"op2","type":"ON_HOLD","amount":{"value":"1"}}]}`,
		"GET " + base + "/acc/operations?cursor=2&end_date=2026-12-05&limit=100&start_date=2026-12-01": `{"items":[
			{"id":"op3","transactionId":"m3","type":"DEBIT","description":"Ajuste","amount":{"value":"-4"},"createdAt":"2026-12-03T00:00:00Z"}]}`,
	})

	for range 2 { // the second time the id of the account is known
		lines, err := client.ListBankLines(context.Background(), "@bank", from, to)
		require.NoError(t, err)
		assert.Equal(t, []domain.LedgerLine{
			{BankTransactionID: "L1", MidazTransactionID: "m1", Direction: "CREDIT", Amount: decimal.RequireFromString("10.5"), BookedAt: booked,
				Description: "PIX", CounterpartyName: "Loja", PaymentType: "PIX"},
			{BankTransactionID: "op3", MidazTransactionID: "m3", Direction: "DEBIT", Amount: decimal.RequireFromString("4"),
				BookedAt: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), Description: "Ajuste"},
		}, lines)
	}
}

// TestListBankLinesFailures tests that a page that can not be read is an error, and never a shorter statement.
func TestListBankLinesFailures(t *testing.T) {
	const operations = "GET " + base + "/acc/operations?end_date=0001-01-01&limit=100&start_date=0001-01-01"

	for message, answer := range map[string]string{"HTTP 503": "503|down", "decoding response": "{"} {
		client := ledger(t, map[string]string{"GET " + base + "/alias/@bank": `{"id":"acc"}`, operations: answer})

		_, err := client.ListBankLines(context.Background(), "@bank", time.Time{}, time.Time{})
		require.ErrorContains(t, err, message)
	}

	_, err := ledger(t, nil).ListBankLines(context.Background(), "@bank", time.Time{}, time.Time{})
	require.ErrorIs(t, err, domain.ErrAccountNotFound)

	client := ledger(t, nil)
	client.accountIDs.Store("@bank", "acc")
	client.options.TransactionURL = "http://127.0.0.1:1"

	_, err = client.ListBankLines(context.Background(), "@bank", time.Time{}, time.Time{})
	require.ErrorContains(t, err, "midaz list operations")
}

// TestLineMetadata tests that a text Midaz would refuse is cut, whatever the letters it has.
func TestLineMetadata(t *testing.T) {
	assert.Equal(t, map[string]any{metaBankTxID: "L1"}, lineMetadata(domain.BankTransaction{ID: "L1"}))

	at := time.Date(2026, 12, 2, 0, 0, 0, 0, time.FixedZone("BRT", -3*60*60))
	assert.Equal(t, map[string]any{
		metaBankTxID: "L1", metaBookedAt: "2026-12-02T03:00:00Z", metaPaymentType: "PIX", metaCounterparty: strings.Repeat("ã", 2000),
	}, lineMetadata(domain.BankTransaction{ID: "L1", BookingDateTime: at, PaymentType: "PIX", CounterpartyName: strings.Repeat("ã", 2001)}))
}

// TestAccounts tests that an account read by alias comes with its metadata, which Midaz only gives by id, and what a removal answers.
func TestAccounts(t *testing.T) {
	client := ledger(t, map[string]string{
		"GET " + base + "/alias/@bank": `{"id":"acc"}`, "GET " + base + "/acc": `{"id":"acc","metadata":{"bank_name":"Itaú"}}`,
		"GET " + base + "/down": "500|", "GET " + base + "/odd": "{", "DELETE " + base + "/acc": "204|", "DELETE " + base + "/used": `409|{"code":"0110","title":"In use"}`,
	})

	account, err := client.GetAccountByAlias(context.Background(), "@bank")
	require.NoError(t, err)
	assert.Equal(t, "Itaú", account.Metadata["bank_name"])

	_, err = client.GetAccountByID(context.Background(), "down")
	require.EqualError(t, err, "midaz get account by id failed (HTTP 500): Internal Server Error")

	_, err = client.GetAccountByID(context.Background(), "odd")
	require.ErrorContains(t, err, "decoding response")

	require.NoError(t, client.DeleteAccount(context.Background(), "acc"))
	require.EqualError(t, client.DeleteAccount(context.Background(), "used"), "midaz delete account failed (HTTP 409, code 0110): In use")

	client.options.OnboardingURL = "http://127.0.0.1:1"

	_, err = client.GetAccountByID(context.Background(), "acc")
	require.ErrorContains(t, err, "midaz get account by id")
	require.ErrorContains(t, client.DeleteAccount(context.Background(), "acc"), "midaz delete account")
}
