// Package query has what the screens and the other services read.
package query

import (
	"context"
	"sync"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/checkpoint"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/connection"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/transaction"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services"
)

const (
	// detailsTimeout bounds the provider calls below the 15s timeout of the frontend.
	detailsTimeout = 8 * time.Second
	// loansTimeout is longer: another service waits for the loans, not a screen.
	loansTimeout = 45 * time.Second
	// concurrency is how many calls to the provider, or to Midaz, run at the same time.
	concurrency = 5
)

// UseCase is a struct that aggregates the repositories for simplified access in the use cases.
type UseCase struct {
	ConnectionRepo  connection.Repository
	CheckpointRepo  checkpoint.Repository
	TransactionRepo transaction.Repository
	MidazRepo       midaz.Repository
	// PluggyRepo is nil when Pluggy is not configured. Only the routes of Pluggy use it.
	PluggyRepo pluggy.Repository
	// Passport is the application of Pluggy of the companies that have their own, used in place of PluggyRepo and Provider.
	Passport *services.Passport
	// Provider is who brings the lines of the syncs. The details of an account are only read when it is also a
	// domain.ConnectionDetailsProvider.
	Provider domain.OpenFinanceProvider
	// Now is the clock, in UTC.
	Now func() time.Time
}

// details returns nil when the provider can not describe a connection.
func (uc *UseCase) details() domain.ConnectionDetailsProvider {
	provider, _ := uc.Provider.(domain.ConnectionDetailsProvider)

	return provider
}

// detailsOf returns who describes a connection that canDescribe accepts.
func (uc *UseCase) detailsOf(ctx context.Context, c domain.ConnectionOverview) (domain.ConnectionDetailsProvider, error) {
	if c.PluggyClientID == "" {
		return uc.details(), nil
	}

	return uc.Passport.OfConnection(ctx, c.CompanyID, c.PluggyClientID)
}

func (uc *UseCase) canDescribe(c domain.ConnectionOverview) bool {
	if domain.ConnectionIsOver(c.Status) || c.ConsentID == "" {
		return false
	}

	if c.PluggyClientID != "" {
		return true
	}

	provider := uc.details()

	return provider != nil && c.Provider == provider.GetName()
}

// forEachConsent calls the provider once per distinct consent, with the first connection that has it. A provider failure is
// logged and only leaves the live fields empty: the stored connections must still be listed when the bank is down.
func (uc *UseCase) forEachConsent(ctx context.Context, timeout time.Duration, conns []domain.ConnectionOverview, visit func(context.Context, domain.ConnectionOverview) error) {
	logger := libCommons.NewLoggerFromContext(ctx)

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var chosen []domain.ConnectionOverview

	seen := map[string]bool{}

	for _, c := range conns {
		if uc.canDescribe(c) && !seen[c.ConsentID] {
			seen[c.ConsentID] = true

			chosen = append(chosen, c)
		}
	}

	inParallel(len(chosen), func(i int) {
		if err := visit(ctx, chosen[i]); err != nil {
			logger.Warnf("Provider details unavailable for connection %s: %v", chosen[i].ID, err)
		}
	})
}

// inParallel runs n tasks, a few at a time, and waits for all.
func inParallel(n int, task func(i int)) {
	var wg sync.WaitGroup

	slots := make(chan struct{}, concurrency)

	for i := range n {
		wg.Add(1)

		go func() {
			defer wg.Done()

			slots <- struct{}{}

			defer func() { <-slots }()

			task(i)
		}()
	}

	wg.Wait()
}
