package query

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

// bench is the use cases on mocks, at a fixed time. The provider is Pluggy, which can describe a connection.
type bench struct {
	uc           *UseCase
	connections  *connection.MockRepository
	checkpoints  *checkpoint.MockRepository
	transactions *transaction.MockRepository
	ledger       *midaz.MockRepository
	bank         *pluggy.MockRepository
}

func newBench(t *testing.T) *bench {
	t.Helper()

	ctrl := gomock.NewController(t)
	b := &bench{
		connections: connection.NewMockRepository(ctrl), checkpoints: checkpoint.NewMockRepository(ctrl), transactions: transaction.NewMockRepository(ctrl),
		ledger: midaz.NewMockRepository(ctrl), bank: pluggy.NewMockRepository(ctrl),
	}
	b.uc = &UseCase{
		ConnectionRepo: b.connections, CheckpointRepo: b.checkpoints, TransactionRepo: b.transactions, MidazRepo: b.ledger,
		PluggyRepo: b.bank, Provider: b.bank, Now: func() time.Time { return now },
	}
	b.bank.EXPECT().GetName().Return("pluggy").AnyTimes()

	return b
}

func ptr[T any](v T) *T { return &v }

func money(value string) decimal.Decimal { return decimal.RequireFromString(value) }

// overview is the connection of an account of Pluggy.
func overview(id, consent, status string) domain.ConnectionOverview {
	return domain.ConnectionOverview{
		ID: id, CompanyID: companyA, Provider: "pluggy", BankName: "Sicredi", BankAccountID: "acc-" + id, MidazAccountAlias: "@" + id,
		ConsentID: consent, Status: status, CreatedAt: now,
	}
}
