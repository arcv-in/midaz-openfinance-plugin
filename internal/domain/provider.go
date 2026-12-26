package domain

import (
	"context"
	"time"
)

//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=provider.go -destination=provider_mock.go -package=domain

// OpenFinanceProvider is the unified port interface implemented by all banking providers
// (e.g., Direct Open Finance Brasil or aggregators like Pluggy).
type OpenFinanceProvider interface {
	// GetName returns the unique name of the provider driver.
	GetName() string

	// ListAccounts retrieves all authorized bank accounts for a given connection/consent.
	ListAccounts(ctx context.Context, connectionID string) ([]BankAccount, error)

	// FetchTransactions queries bank transactions within the requested date window.
	FetchTransactions(ctx context.Context, accountID string, fromDate, toDate time.Time, page, pageSize int) (*TransactionPage, error)
}
