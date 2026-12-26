package command

import (
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/require"
)

// TestReceiveWebhookStatus tests the events that change the status of the connections of a login.
func TestReceiveWebhookStatus(t *testing.T) {
	for event, status := range map[string]string{
		"item/updated": "ACTIVE", "item/login_succeeded": "ACTIVE", "item/error": "LOGIN_ERROR", "item/deleted": "DISCONNECTED",
		"item/waiting_user_input": "WAITING_USER_INPUT", "item/waiting_user_action": "WAITING_USER_INPUT",
	} {
		b := newBench(t)
		b.connections.EXPECT().UpdateStatus(whatever, "item", status).Return(nil)
		require.NoError(t, b.uc.ReceiveWebhook(ctx, pluggy.WebhookEvent{Event: event, ItemID: "item"}), event)
	}

	b := newBench(t)
	b.uc.Options.PluggyClientID = "client"
	require.NoError(t, b.uc.ReceiveWebhook(ctx, pluggy.WebhookEvent{Event: "connector/status_updated", ClientID: "client"}), "nothing to do")
	require.ErrorIs(t, b.uc.ReceiveWebhook(ctx, pluggy.WebhookEvent{Event: "item/deleted", ClientID: "other"}), ErrWebhookUnauthorized)
}

// TestReceiveWebhookTransactions tests the three ways of an event to say which lines it brings. The date the worker goes on from
// does not move.
func TestReceiveWebhookTransactions(t *testing.T) {
	resume := now.AddDate(0, 0, -9)

	reconciled := connected("ACTIVE")
	reconciled.ReconciliationEnabled = true

	for name, tc := range map[string]struct {
		event pluggy.WebhookEvent
		fetch func(b *bench, lines ...domain.BankTransaction)
	}{
		"link": {pluggy.WebhookEvent{Event: "transactions/created", AccountID: "acc", CreatedTransactionsLinkV2: "https://link"}, func(b *bench, lines ...domain.BankTransaction) {
			b.bank.EXPECT().FetchAllTransactionsFromLink(whatever, "https://link").Return(lines, nil)
		}},
		"account": {pluggy.WebhookEvent{Event: "transactions/created", AccountID: "acc"}, func(b *bench, lines ...domain.BankTransaction) {
			b.bank.EXPECT().FetchTransactions(whatever, "acc", time.Time{}, time.Time{}, 1, 100).Return(onePage(lines...), nil)
		}},
		"lines that were settled": {pluggy.WebhookEvent{Event: "transactions/updated", AccountID: "acc", TransactionIDs: []string{"c", "d"}}, func(b *bench, lines ...domain.BankTransaction) {
			b.bank.EXPECT().FetchTransactionsByID(whatever, "acc", []string{"c", "d"}).Return(lines, nil)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.connections.EXPECT().FindByAccount(whatever, "acc").Return(reconciled, nil)
			tc.fetch(b, line("c", "10", now), line("d", "-5", now), pending(line("p", "1", now)), line("refused", "-9", now))
			b.isNew("c", domain.TxStatusAwaitingReconciliation)
			b.isNew("d", domain.TxStatusPostedDirect)
			b.transactions.EXPECT().IsProcessed(whatever, "refused").Return(false, nil)
			b.ledger.EXPECT().PostDoubleEntryTransaction(whatever, line("refused", "-9", now), "@sub").Return(domain.ErrConflict)
			b.checkpoints.EXPECT().Find(whatever, "conn").Return(&domain.SyncCheckpoint{LastBookingDate: resume}, nil)
			b.checkpoints.EXPECT().Save(whatever, &domain.SyncCheckpoint{
				ConnectionID: "conn", LastBookingDate: resume, Status: domain.SyncSuccess, RecordsSynced: 2, LastSyncedAt: now,
			}).Return(nil)

			require.NoError(t, b.uc.ReceiveWebhook(ctx, tc.event))
		})
	}
}

// TestReceiveWebhookIgnores tests the events of accounts that are not, or no longer, connected, and one that brings no lines.
func TestReceiveWebhookIgnores(t *testing.T) {
	b := newBench(t)
	event := pluggy.WebhookEvent{Event: "transactions/created", ItemID: "item", AccountID: "acc"}

	b.connections.EXPECT().FindByAccount(whatever, "acc").Return(nil, nil)
	b.connections.EXPECT().Find(whatever, "item").Return(nil, nil)
	require.NoError(t, b.uc.ReceiveWebhook(ctx, event))

	b.connections.EXPECT().FindByAccount(whatever, "acc").Return(connected(domain.ConnectionClosed), nil)
	require.NoError(t, b.uc.ReceiveWebhook(ctx, event))

	event.AccountID = ""

	b.connections.EXPECT().FindByAccount(whatever, "").Return(nil, nil)
	b.connections.EXPECT().Find(whatever, "item").Return(connected("ACTIVE"), nil)
	b.checkpoints.EXPECT().Find(whatever, "conn").Return(nil, errDown)
	require.NoError(t, b.uc.ReceiveWebhook(ctx, event), "the lines are in: failing would only make Pluggy send them again")
}

// TestReceiveWebhookFailures tests that Pluggy learns that it has to send the event again.
func TestReceiveWebhookFailures(t *testing.T) {
	created := pluggy.WebhookEvent{Event: "transactions/created", ItemID: "item", AccountID: "acc"}
	linked := pluggy.WebhookEvent{Event: "transactions/created", AccountID: "acc", CreatedTransactionsLink: "https://link"}
	updated := pluggy.WebhookEvent{Event: "transactions/updated", AccountID: "acc"}

	for message, tc := range map[string]struct {
		event  pluggy.WebhookEvent
		expect func(b *bench)
	}{
		"failed to lookup bank connection for account acc": {created, func(b *bench) {
			b.connections.EXPECT().FindByAccount(whatever, "acc").Return(nil, errDown)
		}},
		"failed to lookup bank connection for item item": {created, func(b *bench) {
			b.connections.EXPECT().FindByAccount(whatever, "acc").Return(nil, nil)
			b.connections.EXPECT().Find(whatever, "item").Return(nil, errDown)
		}},
		"failed to fetch transactions for account acc": {created, func(b *bench) {
			b.connections.EXPECT().FindByAccount(whatever, "acc").Return(connected("ACTIVE"), nil)
			b.bank.EXPECT().FetchTransactions(whatever, "acc", whatever, whatever, 1, 100).Return(nil, errDown)
		}},
		"failed to fetch transactions from link": {linked, func(b *bench) {
			b.connections.EXPECT().FindByAccount(whatever, "acc").Return(connected("ACTIVE"), nil)
			b.bank.EXPECT().FetchAllTransactionsFromLink(whatever, "https://link").Return(nil, errDown)
		}},
		"failed to fetch updated transactions of account acc": {updated, func(b *bench) {
			b.connections.EXPECT().FindByAccount(whatever, "acc").Return(connected("ACTIVE"), nil)
			b.bank.EXPECT().FetchTransactionsByID(whatever, "acc", whatever).Return(nil, errDown)
		}},
	} {
		t.Run(message, func(t *testing.T) {
			b := newBench(t)
			tc.expect(b)

			err := b.uc.ReceiveWebhook(ctx, tc.event)
			require.ErrorIs(t, err, errDown)
			require.ErrorContains(t, err, message)
		})
	}
}
