// Package openfinance talks to the banks through the Open Finance Brasil APIs.
package openfinance

import (
	"context"
	"net/http"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/openfinance/crypto"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/openfinance/statement"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// DirectOpenFinanceClient implements domain.OpenFinanceProvider for direct Open Finance Brasil APIs.
type DirectOpenFinanceClient struct {
	statementClient *statement.Client
}

// Options say where the directory is and which certificate opens the connections to the banks.
type Options struct {
	DirectoryURL      string
	TransportCertPath string
	TransportKeyPath  string
}

// NewDirectOpenFinanceClient initializes the mTLS and JWS client for Open Finance Brasil.
func NewDirectOpenFinanceClient(options Options) (*DirectOpenFinanceClient, error) {
	var httpClient *http.Client
	var err error

	// If mTLS certificates are supplied, construct the secure mTLS client
	if options.TransportCertPath != "" && options.TransportKeyPath != "" {
		httpClient, err = crypto.BuildMTLSClient(crypto.TLSConfigOptions{
			CertPath: options.TransportCertPath,
			KeyPath:  options.TransportKeyPath,
			Timeout:  30 * time.Second,
		})
		if err != nil {
			return nil, err
		}
	} else {
		// Fallback standard HTTP client (e.g. for testing / local sandbox mocks)
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}

	statementClient := statement.NewStatementClient(httpClient, options.DirectoryURL)

	return &DirectOpenFinanceClient{
		statementClient: statementClient,
	}, nil
}

// GetName returns the name of the provider.
func (c *DirectOpenFinanceClient) GetName() string {
	return "openfinance"
}

// ListAccounts returns the bank accounts of a consent.
func (c *DirectOpenFinanceClient) ListAccounts(ctx context.Context, connectionID string) ([]domain.BankAccount, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "openfinance.list_accounts")
	defer span.End()

	return c.statementClient.ListAccounts(ctx, connectionID)
}

// FetchTransactions returns one page of the lines of a period.
func (c *DirectOpenFinanceClient) FetchTransactions(ctx context.Context, accountID string, fromDate, toDate time.Time, page, pageSize int) (*domain.TransactionPage, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "openfinance.fetch_transactions")
	defer span.End()

	return c.statementClient.FetchTransactions(ctx, "", accountID, fromDate, toDate, page, pageSize, "")
}
