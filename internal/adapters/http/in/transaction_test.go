package in

import (
	"strings"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

func (s *server) hasStatement(company string) {
	s.connections.EXPECT().FindOverviews(whatever, company).Return([]domain.ConnectionOverview{overview()}, nil)
	s.ledger.EXPECT().ListBankLines(whatever, "@sub", whatever, whatever).Return([]domain.LedgerLine{
		{BankTransactionID: "in", MidazTransactionID: "m1", Direction: "CREDIT", Amount: decimal.NewFromInt(10), BookedAt: today, Description: "PIX"},
		{BankTransactionID: "out", MidazTransactionID: "m2", Direction: "DEBIT", Amount: decimal.NewFromInt(4), BookedAt: today.AddDate(0, 0, -1), Description: "Tarifa"},
	}, nil)
}

const lineIn = `{"id":"in","companyId":"` + companyA + `","connectionId":"conn","bank":"Itaú","description":"PIX","type":"CREDIT","amount":"10","day":"2026-12-19",
	"bookingDateTime":"2026-12-19T12:00:00Z","midazTransactionId":"m1"`

// TestGetTransactions tests a page of the company, with the totals of the whole filter.
func TestGetTransactions(t *testing.T) {
	s := ready(t)
	s.hasStatement(companyA)
	s.transactions.EXPECT().FindByIDs(whatever, []string{"in"}).Return(map[string]domain.ProcessedTransaction{"in": {Status: "AWAITING_RECONCILIATION"}}, nil)

	status, body := s.person("GET", "/v1/transactions?limit=1&connectionId=conn&companyId="+companyB, "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"items":[`+lineIn+`,"status":"AWAITING_RECONCILIATION","reconciliationFlag":true}],"count":1,"total":2,"credit":"10","debit":"4"}`, body)

	refuses(t, 400, "GET", map[string]string{
		"/v1/transactions?limit=x": "", "/v1/transactions?offset=-1": "", "/v1/transactions?type=pix": "", "/v1/transactions?from=19/12/2026": "", "/v1/transactions?to=x": "",
	})

	s.connections.EXPECT().FindOverviews(whatever, companyA).Return(nil, errDown)

	status, _ = s.person("GET", "/v1/transactions", "")
	assert.Equal(t, 500, status)
}

// TestGetStatement tests what another service reads: the company is the one it asks for.
func TestGetStatement(t *testing.T) {
	s := ready(t)
	s.hasStatement(companyA)
	s.transactions.EXPECT().FindByIDs(whatever, []string{"in"}).Return(map[string]domain.ProcessedTransaction{"in": {SyncedAt: today}}, nil)

	status, body := s.service("GET", "/v1/internal/statement?type=credit&from=2026-12-01&to=2026-12-19&companyId="+companyA, "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"items":[`+lineIn+`,"syncedAt":"2026-12-19T12:00:00Z"}]}`, body)

	status, _ = s.service("GET", "/v1/internal/statement?from=x", "")
	assert.Equal(t, 400, status)

	s.connections.EXPECT().FindOverviews(whatever, "").Return([]domain.ConnectionOverview{overview()}, nil)
	s.ledger.EXPECT().ListBankLines(whatever, whatever, whatever, whatever).Return(nil, errDown)

	status, body = s.service("GET", "/v1/internal/statement", "")
	assert.Equal(t, 502, status, "never a part of the statement")
	assert.JSONEq(t, unavailableBody, body)
}

// TestGetStatementLine tests one line, and one that is not there.
func TestGetStatementLine(t *testing.T) {
	s := ready(t)
	s.hasStatement("")
	s.transactions.EXPECT().Find(whatever, "in").Return(&domain.ProcessedTransaction{ConnectionID: "conn", SyncedAt: today}, nil)

	status, body := s.service("GET", "/v1/internal/statement/in", "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, lineIn+`,"syncedAt":"2026-12-19T12:00:00Z"}`, body)

	s.transactions.EXPECT().Find(whatever, "x").Return(nil, nil)

	status, body = s.service("GET", "/v1/internal/statement/x", "")
	assert.Equal(t, 404, status)
	assert.JSONEq(t, `{"error":"bank line not found"}`, body)
}

// TestGetChanges tests the position from which another service goes on reading.
func TestGetChanges(t *testing.T) {
	s := ready(t)
	s.transactions.EXPECT().FindChanges(whatever, today, "L0", 2).Return([]domain.StatementLine{}, nil)

	status, body := s.service("GET", "/v1/internal/transactions/changes?since=2026-12-19T12:00:00Z&afterId=L0&limit=2", "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"items":[]}`, body)

	for _, wrong := range []string{"since=yesterday", "limit=x"} {
		status, _ = s.service("GET", "/v1/internal/transactions/changes?"+wrong, "")
		assert.Equal(t, 400, status, wrong)
	}

	s.transactions.EXPECT().FindChanges(whatever, time.Time{}, "", 0).Return(nil, errDown)

	status, _ = s.service("GET", "/v1/internal/transactions/changes", "")
	assert.Equal(t, 500, status)
}

// TestGetAwaiting tests that a person sees the deposits of the company, and the reconciler the ones of everybody.
func TestGetAwaiting(t *testing.T) {
	s := ready(t)
	s.transactions.EXPECT().FindAwaiting(whatever, domain.HeldTransactionFilter{CompanyID: companyA, ConnectionID: "conn", Limit: 2, Offset: 4}).
		Return([]domain.ProcessedTransaction{{ID: "line", BankTransactionID: "L1"}}, nil)

	status, body := s.person("GET", "/v1/transactions/awaiting-reconciliation?connectionId=conn&limit=2&offset=4", "")
	assert.Equal(t, 200, status)
	assert.Contains(t, body, `"count":1`)

	s.transactions.EXPECT().FindAwaiting(whatever, domain.HeldTransactionFilter{}).Return(nil, errDown)

	status, _ = s.service("GET", "/v1/internal/transactions/awaiting-reconciliation?limit=x&offset=y", "")
	assert.Equal(t, 500, status)
}

// TestDecisions tests what the reconciler tells about a deposit, and that a conflict comes with the line as it is.
func TestDecisions(t *testing.T) {
	const (
		release = "/v1/internal/transactions/L1/post"
		settle  = "/v1/internal/transactions/mark-processed"
		settled = `{"bankTransactionId":"L1","midazTransactionCode":"tx-9"}`
	)

	awaiting := &domain.ProcessedTransaction{BankTransactionID: "L1", MidazTransactionCode: "OFP-L1", Status: domain.TxStatusAwaitingReconciliation}
	done := &domain.ProcessedTransaction{BankTransactionID: "L1", Status: domain.TxStatusPostedDirect}

	s := ready(t)
	s.transactions.EXPECT().Find(whatever, "L1").Return(awaiting, nil).Times(4)
	s.transactions.EXPECT().Resolve(whatever, "L1", domain.TxStatusPostedAfterReconciliation, "").Return(true, nil)
	s.transactions.EXPECT().Resolve(whatever, "L1", domain.TxStatusSettledViaReceivables, "tx-9").Return(true, nil)

	status, body := s.service("POST", release, "")
	assert.Equal(t, 200, status)
	assert.True(t, strings.HasPrefix(body, `{"id":`), body)

	status, body = s.service("POST", settle, settled)
	assert.Equal(t, 200, status)
	assert.Contains(t, body, `"status":"recorded"`)

	for path, sent := range map[string]string{release: "", settle: settled} {
		s.transactions.EXPECT().Find(whatever, "L1").Return(done, nil)

		status, body = s.service("POST", path, sent)
		assert.Equal(t, 409, status)
		assert.Contains(t, body, `"transaction":{"id":"","connectionId":"","bankTransactionId":"L1"`)

		s.transactions.EXPECT().Find(whatever, "L1").Return(nil, nil)

		status, _ = s.service("POST", path, sent)
		assert.Equal(t, 404, status)

		s.transactions.EXPECT().Find(whatever, "L1").Return(nil, errDown)

		status, _ = s.service("POST", path, sent)
		assert.Equal(t, 502, status)
	}

	for _, wrong := range []string{`{`, `{"midazTransactionCode":"tx-9"}`, `{"bankTransactionId":"L1"}`} {
		status, _ = s.service("POST", settle, wrong)
		assert.Equal(t, 400, status, wrong)
	}
}
