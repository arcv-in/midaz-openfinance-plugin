package command

import (
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func closed() domain.BankConnection {
	return domain.BankConnection{
		ID: "conn", BankCompe: "Sicredi", BankAccountID: "old", ConsentID: "old-item", MidazAccountAlias: "@sub", MotherAccountID: motherID,
		Status: domain.ConnectionClosed, OpeningAt: ptr(now.AddDate(0, -3, 0)),
	}
}

func subAccount(number string) *domain.MidazAccount {
	return &domain.MidazAccount{ID: "sub", Alias: ptr("@sub"), Metadata: map[string]any{"bank_account_number": number, "bank_branch": "0101", midaz.MetadataSource: midaz.SourceName}}
}

// back is a bench where the bank gave new ids, "new" in "new-item", to an account connected before.
func back(t *testing.T, status pluggy.ItemStatus, over ...domain.BankConnection) *bench {
	t.Helper()

	b := newBench(t)
	b.bank.EXPECT().GetItem(whatever, "new-item").Return(&pluggy.PluggyItem{ID: "new-item", Status: status, Connector: &pluggy.Connector{Name: "Sicredi"}}, nil)
	b.bank.EXPECT().ListAccounts(whatever, "new-item").Return([]domain.BankAccount{{ID: "new", Number: "12345-6", BranchCode: "0101"}}, nil)
	b.connections.EXPECT().FindByAccount(whatever, "new").Return(nil, nil)
	b.connections.EXPECT().FindOver(whatever, "").Return(over, nil)

	return b
}

func again() CreateConnectionInput {
	return CreateConnectionInput{ItemID: "new-item", AccountID: "new", MotherAccountID: motherID}
}

// TestReopenConnection tests that a bank connected again goes on from where it stopped: the lines that repeat under new ids are
// recognised one to one, and a third equal line of the same day is new.
func TestReopenConnection(t *testing.T) {
	day := now.AddDate(0, 0, -5)
	first := day.Truncate(24 * time.Hour)
	ingested := func(value string, at time.Time) domain.ProcessedTransaction {
		tx := line("", value, at)

		return domain.ProcessedTransaction{Amount: tx.Amount, CreditDebit: string(tx.CreditDebitType), BookingDate: at}
	}

	ended := closed()
	ended.OpeningAt = nil

	b := back(t, pluggy.ItemStatusUpdated, domain.BankConnection{BankCompe: "Itaú"}, ended)
	b.ledger.EXPECT().GetAccountByAlias(whatever, "@sub").Return(subAccount("12345-6"), nil).Times(2)
	b.ledger.EXPECT().GetAccountByID(whatever, motherID).Return(ptr(mother("")), nil)
	b.transactions.EXPECT().FindIngested(whatever, "conn").Return([]domain.ProcessedTransaction{
		ingested("-20", day.AddDate(0, 0, 1)), ingested("50", day), ingested("50", day),
	}, nil)
	b.bank.EXPECT().FetchTransactions(whatever, "new", first, now, 1, 0).Return(onePage(
		pending(line("p", "50", day)), line("a", "50", day), line("b", "50.00", day), line("c", "-20", day.AddDate(0, 0, 1)),
		line("d", "50", day), line("e", "-7", now),
	), nil)

	want := ended
	want.BankAccountID, want.ConsentID, want.Status, want.OpeningAt = "new", "new-item", "ACTIVE", &first
	b.connections.EXPECT().Reopen(whatever, &want, []string{"a", "b", "c"}).Return(nil)

	result, err := b.uc.CreateConnection(ctx, again())
	require.NoError(t, err)
	assert.Equal(t, &want, result.Connection)
	assert.Equal(t, motherID, result.MotherAccount.ID)
	assert.Equal(t, "sub", result.SubAccount.ID)
	assert.False(t, result.MotherAccountCreated)
}

// TestReopenConnectionSameIDs tests an account of a bank login that is still connected: the ids are the same, and no line repeats.
func TestReopenConnectionSameIDs(t *testing.T) {
	ended := closed()

	b := newBench(t)
	b.bank.EXPECT().GetItem(whatever, "old-item").Return(&pluggy.PluggyItem{ID: "old-item", Status: pluggy.ItemStatusUpdating, Connector: &pluggy.Connector{Name: "Sicredi"}}, nil)
	b.bank.EXPECT().ListAccounts(whatever, "old-item").Return([]domain.BankAccount{{ID: "old"}}, nil)
	b.connections.EXPECT().FindByAccount(whatever, "old").Return(&ended, nil)
	b.ledger.EXPECT().GetAccountByID(whatever, motherID).Return(ptr(mother("")), nil)
	b.ledger.EXPECT().GetAccountByAlias(whatever, "@sub").Return(subAccount(""), nil)
	b.connections.EXPECT().Reopen(whatever, whatever, nil).Return(nil)

	result, err := b.uc.CreateConnection(ctx, CreateConnectionInput{ItemID: "old-item", AccountID: "old", MotherAccountID: motherID})
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", result.Connection.Status)
}

// TestReopenConnectionWithoutLines tests an account that was disconnected before its first line.
func TestReopenConnectionWithoutLines(t *testing.T) {
	b := back(t, pluggy.ItemStatusUpdated, closed())
	b.ledger.EXPECT().GetAccountByAlias(whatever, "@sub").Return(subAccount("12345-6"), nil).Times(2)
	b.ledger.EXPECT().GetAccountByID(whatever, motherID).Return(ptr(mother("")), nil)
	b.transactions.EXPECT().FindIngested(whatever, "conn").Return(nil, nil)
	b.connections.EXPECT().Reopen(whatever, whatever, nil).Return(nil)

	_, err := b.uc.CreateConnection(ctx, again())
	require.NoError(t, err)
}

// TestFindEnded tests what is not the same bank account.
func TestFindEnded(t *testing.T) {
	account := &domain.BankAccount{Number: "12345-6", BranchCode: "0101"}

	b := newBench(t)
	b.connections.EXPECT().FindOver(whatever, companyA).Return([]domain.BankConnection{closed(), closed()}, nil)
	b.ledger.EXPECT().GetAccountByAlias(whatever, "@sub").Return(nil, domain.ErrAccountNotFound)
	b.ledger.EXPECT().GetAccountByAlias(whatever, "@sub").Return(subAccount("99887-1"), nil)

	ended, err := b.uc.findEnded(ctx, application{Repository: b.bank}, companyA, "Sicredi", account)
	require.NoError(t, err)
	assert.Nil(t, ended)

	b.connections.EXPECT().FindOver(whatever, companyA).Return([]domain.BankConnection{closed()}, nil)
	b.ledger.EXPECT().GetAccountByAlias(whatever, "@sub").Return(nil, errDown)

	_, err = b.uc.findEnded(ctx, application{Repository: b.bank}, companyA, "Sicredi", account)
	require.ErrorIs(t, err, errDown)
}

// TestReopenConnectionFailures tests that the connection stays closed when something can not be read.
func TestReopenConnectionFailures(t *testing.T) {
	lines := []domain.ProcessedTransaction{{Amount: money("1"), BookingDate: now}}

	for message, tc := range map[string]struct {
		status pluggy.ItemStatus
		want   error
		expect func(b *bench)
	}{
		"the bank is still sending the data": {pluggy.ItemStatusUpdating, domain.ErrConflict, func(*bench) {}},
		"failed to list the lines of connection conn": {pluggy.ItemStatusUpdated, errDown, func(b *bench) {
			b.transactions.EXPECT().FindIngested(whatever, "conn").Return(nil, errDown)
		}},
		"failed to fetch the lines of Pluggy account new": {pluggy.ItemStatusUpdated, errDown, func(b *bench) {
			b.transactions.EXPECT().FindIngested(whatever, "conn").Return(lines, nil)
			b.bank.EXPECT().FetchTransactions(whatever, "new", whatever, whatever, 1, 0).Return(nil, errDown)
		}},
		"failed to load mother account": {pluggy.ItemStatusUpdated, errDown, func(b *bench) {
			b.transactions.EXPECT().FindIngested(whatever, "conn").Return(nil, nil)
			b.ledger.EXPECT().GetAccountByID(whatever, motherID).Return(nil, errDown)
		}},
		"failed to load account @sub": {pluggy.ItemStatusUpdated, errDown, func(b *bench) {
			b.transactions.EXPECT().FindIngested(whatever, "conn").Return(nil, nil)
			b.ledger.EXPECT().GetAccountByID(whatever, motherID).Return(ptr(mother("")), nil)
			b.ledger.EXPECT().GetAccountByAlias(whatever, "@sub").Return(nil, errDown)
		}},
		"failed to reopen connection conn": {pluggy.ItemStatusUpdated, errDown, func(b *bench) {
			b.transactions.EXPECT().FindIngested(whatever, "conn").Return(nil, nil)
			b.ledger.EXPECT().GetAccountByID(whatever, motherID).Return(ptr(mother("")), nil)
			b.ledger.EXPECT().GetAccountByAlias(whatever, "@sub").Return(subAccount("12345-6"), nil)
			b.connections.EXPECT().Reopen(whatever, whatever, whatever).Return(errDown)
		}},
	} {
		t.Run(message, func(t *testing.T) {
			b := back(t, tc.status, closed())
			b.ledger.EXPECT().GetAccountByAlias(whatever, "@sub").Return(subAccount("12345-6"), nil)
			tc.expect(b)

			_, err := b.uc.CreateConnection(ctx, again())
			require.ErrorIs(t, err, tc.want)
			require.ErrorContains(t, err, message)
		})
	}
}
