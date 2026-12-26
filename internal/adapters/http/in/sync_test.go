package in

import (
	"context"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
)

const queued = `{"status":"queued","message":"Synchronization triggered successfully"}`

// TestTriggerSync tests that the answer does not wait for the bank, and that a failure of the bank does not reach the caller.
func TestTriggerSync(t *testing.T) {
	from, to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)

	s := ready(t)
	answered, asked := make(chan struct{}), make(chan struct{})

	s.connections.EXPECT().FindByAccount(whatever, "acc").Return(connected(companyA), nil).Times(3)
	s.bank.EXPECT().FetchTransactions(whatever, "acc", from, to, 1, 100).DoAndReturn(
		func(ctx context.Context, _ string, _, _ time.Time, _, _ int) (*domain.TransactionPage, error) {
			<-answered

			_, limited := ctx.Deadline()
			assert.True(t, limited)
			asked <- struct{}{}

			return nil, errDown
		}).Times(2)

	status, body := s.person("POST", "/v1/sync", `{"bank_account_id":"acc","from_date":"2026-12-01","to_date":"2026-12-05"}`)
	assert.Equal(t, 202, status)
	assert.JSONEq(t, queued, body)

	status, _ = s.service("POST", "/v1/sync", `{"bank_account_id":"acc","target_midaz_account_alias":"@sub","from_date":"2026-12-01","to_date":"2026-12-05"}`)
	assert.Equal(t, 202, status)
	close(answered)

	for range 2 {
		select {
		case <-asked:
		case <-time.After(5 * time.Second):
			t.Fatal("the bank was never asked")
		}
	}
}

// TestTriggerSyncRefuses tests what does not start a sync.
func TestTriggerSyncRefuses(t *testing.T) {
	refuses(t, 400, "POST", map[string]string{
		"/v1/sync": `{`, "/v1/sync?a": `{}`, "/v1/sync?b": `{"bank_account_id":"acc","from_date":"x"}`, "/v1/sync?c": `{"bank_account_id":"acc","to_date":"x"}`,
	})

	s := ready(t)

	status, body := s.service("POST", "/v1/sync", `{"bank_account_id":"acc"}`)
	assert.Equal(t, 400, status)
	assert.JSONEq(t, `{"error":"bank_account_id and target_midaz_account_alias are required"}`, body)

	s.connections.EXPECT().FindByAccount(whatever, "acc").Return(connected(companyB), nil)

	status, _ = s.person("POST", "/v1/sync", `{"bank_account_id":"acc"}`)
	assert.Equal(t, 404, status, "an account of another company")
}

// TestGetSyncStatus tests the counts of the company.
func TestGetSyncStatus(t *testing.T) {
	s := ready(t)
	s.checkpoints.EXPECT().FindSummary(whatever, companyA).Return(&domain.SyncSummary{AccountsTracked: 1, TotalTransactions: 2, FailedConnections: 1}, nil)

	status, body := s.person("GET", "/v1/sync/status", "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"status":"degraded","provider":"pluggy","accountsTracked":1,"totalTransactionsIngested":2,"failedConnections":1}`, body)
}
