package query

import (
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGetSyncStatus tests that one failed connection is enough to show it.
func TestGetSyncStatus(t *testing.T) {
	b := newBench(t)

	for failed, want := range map[int]string{0: SyncStatusHealthy, 1: SyncStatusDegraded} {
		b.checkpoints.EXPECT().FindSummary(whatever, companyA).Return(&domain.SyncSummary{AccountsTracked: 2, TotalTransactions: 30, FailedConnections: failed, LastSyncAt: &now}, nil)

		status, err := b.uc.GetSyncStatus(ctx, companyA)
		require.NoError(t, err)
		assert.Equal(t, &SyncStatus{Status: want, Provider: "pluggy", AccountsTracked: 2, TotalTransactionsIngested: 30, FailedConnections: failed, LastSyncAt: &now}, status)
	}

	b.checkpoints.EXPECT().FindSummary(whatever, "").Return(nil, errDown)

	_, err := b.uc.GetSyncStatus(ctx, "")
	require.ErrorIs(t, err, errDown)
}

// TestGetConnection tests that a connection that is over is still found: a deposit from before still has to be resolved.
func TestGetConnection(t *testing.T) {
	b := newBench(t)
	conn := &domain.BankConnection{ID: "conn", Status: domain.ConnectionClosed}

	b.connections.EXPECT().Find(whatever, "conn").Return(conn, nil)

	got, err := b.uc.GetConnection(ctx, "conn")
	require.NoError(t, err)
	assert.Equal(t, conn, got)

	b.connections.EXPECT().Find(whatever, "conn").Return(nil, nil)

	_, err = b.uc.GetConnection(ctx, "conn")
	require.ErrorIs(t, err, domain.ErrConnectionNotFound)

	b.connections.EXPECT().Find(whatever, "conn").Return(nil, errDown)

	_, err = b.uc.GetConnection(ctx, "conn")
	require.ErrorIs(t, err, errDown)
}

// TestGetLists tests the lists that come as they are stored.
func TestGetLists(t *testing.T) {
	b := newBench(t)
	filter := domain.HeldTransactionFilter{CompanyID: companyA, Limit: 1}

	b.connections.EXPECT().FindActive(whatever).Return([]domain.BankConnection{{ID: "conn"}}, nil)
	b.transactions.EXPECT().FindAwaiting(whatever, filter).Return([]domain.ProcessedTransaction{{ID: "line"}}, nil)
	b.ledger.EXPECT().ListMotherAccounts(whatever, companyA).Return([]domain.MidazAccount{{ID: "mother"}}, nil)

	active, err := b.uc.GetActiveConnections(ctx)
	require.NoError(t, err)
	assert.Equal(t, "conn", active[0].ID)

	awaiting, err := b.uc.GetAwaitingTransactions(ctx, filter)
	require.NoError(t, err)
	assert.Equal(t, "line", awaiting[0].ID)

	mothers, err := b.uc.GetMotherAccounts(ctx, companyA)
	require.NoError(t, err)
	assert.Equal(t, "mother", mothers[0].ID)
}

// TestGetItemAccounts tests that a company only sees the accounts of the bank logins it made.
func TestGetItemAccounts(t *testing.T) {
	b := newBench(t)
	item := &pluggy.PluggyItem{ID: "item", Status: pluggy.ItemStatusUpdated, ClientUserID: companyA, Connector: &pluggy.Connector{Name: "Itaú"}}
	accounts := []domain.BankAccount{{ID: "acc"}}

	b.bank.EXPECT().GetItem(whatever, "item").Return(item, nil).Times(3)
	b.bank.EXPECT().ListAccounts(whatever, "item").Return(accounts, nil)

	got, err := b.uc.GetItemAccounts(ctx, companyA, "item")
	require.NoError(t, err)
	assert.Equal(t, &ItemAccounts{ItemID: "item", Status: "UPDATED", Institution: "Itaú", Items: accounts, Count: 1}, got)

	_, err = b.uc.GetItemAccounts(ctx, companyB, "item")
	require.ErrorIs(t, err, domain.ErrNotFound)

	b.bank.EXPECT().ListAccounts(whatever, "item").Return(nil, errDown)

	_, err = b.uc.GetItemAccounts(ctx, "", "item")
	require.ErrorIs(t, err, errDown)

	b.bank.EXPECT().GetItem(whatever, "item").Return(nil, domain.ErrItemNotFound)

	_, err = b.uc.GetItemAccounts(ctx, companyA, "item")
	require.ErrorIs(t, err, domain.ErrItemNotFound)
}
