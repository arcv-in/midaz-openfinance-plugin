package command

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/checkpoint"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/connection"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/transaction"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

const (
	companyA = "aaaaaaaa-0000-4000-8000-000000000001"
	companyB = "bbbbbbbb-0000-4000-8000-000000000001"
)

var (
	errDown  = errors.New("connection refused")
	whatever = gomock.Any()
	ctx      = context.Background()
	now      = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
)

// bench is the use cases on mocks, at a fixed time.
type bench struct {
	uc           *UseCase
	connections  *connection.MockRepository
	checkpoints  *checkpoint.MockRepository
	transactions *transaction.MockRepository
	ledger       *midaz.MockRepository
	bank         *pluggy.MockRepository
	provider     *domain.MockOpenFinanceProvider
}

func newBench(t *testing.T) *bench {
	t.Helper()

	ctrl := gomock.NewController(t)
	b := &bench{
		connections: connection.NewMockRepository(ctrl), checkpoints: checkpoint.NewMockRepository(ctrl), transactions: transaction.NewMockRepository(ctrl),
		ledger: midaz.NewMockRepository(ctrl), bank: pluggy.NewMockRepository(ctrl), provider: domain.NewMockOpenFinanceProvider(ctrl),
	}
	b.uc = &UseCase{
		ConnectionRepo: b.connections, CheckpointRepo: b.checkpoints, TransactionRepo: b.transactions, MidazRepo: b.ledger,
		PluggyRepo: b.bank, Provider: b.provider, Now: func() time.Time { return now },
	}

	return b
}

func ptr[T any](v T) *T { return &v }

func money(value string) decimal.Decimal { return decimal.RequireFromString(value) }

// line is a settled line of the bank. A negative value is a debit.
func line(id, value string, at time.Time) domain.BankTransaction {
	amount, kind := money(value), domain.CreditDebitCredit
	if amount.IsNegative() {
		kind = domain.CreditDebitDebit
	}

	return domain.BankTransaction{ID: id, AccountID: "acc", Amount: amount.Abs(), CreditDebitType: kind, BookingDateTime: at}
}

func pending(tx domain.BankTransaction) domain.BankTransaction {
	tx.Pending = true

	return tx
}

func onePage(lines ...domain.BankTransaction) *domain.TransactionPage {
	return &domain.TransactionPage{Transactions: lines, TotalPages: 1}
}

// TestConnectionStatus tests that a bank that is synced or syncing is the one the worker picks up.
func TestConnectionStatus(t *testing.T) {
	assert.Equal(t, "ACTIVE", connectionStatus(pluggy.ItemStatusUpdated))
	assert.Equal(t, "ACTIVE", connectionStatus(pluggy.ItemStatusUpdating))
	assert.Equal(t, "LOGIN_ERROR", connectionStatus(pluggy.ItemStatusLoginError))
}

// TestAccountType tests that the type of the accounts created in Midaz can be configured.
func TestAccountType(t *testing.T) {
	assert.Equal(t, "deposit", (&UseCase{Options: Options{AccountType: " "}}).accountType())
	assert.Equal(t, "checking", (&UseCase{Options: Options{AccountType: "checking"}}).accountType())
}
