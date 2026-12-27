package query

import (
	"context"
	"sync"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// LoanView is a credit contract and the company that owes it.
type LoanView struct {
	CompanyID string `json:"companyId"`
	domain.BankLoan
}

// GetLoans asks the banks for the credit contracts of a company, or of all of them without companyID. failed counts the
// authorizations that did not answer: many do not include loans.
func (uc *UseCase) GetLoans(ctx context.Context, companyID string) (loans []LoanView, failed int, err error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_loans")
	defer span.End()

	conns, err := uc.ConnectionRepo.FindOverviews(ctx, companyID)
	if err != nil {
		return nil, 0, err
	}

	loans = []LoanView{}

	var mu sync.Mutex

	uc.forEachConsent(ctx, loansTimeout, conns, func(ctx context.Context, c domain.ConnectionOverview) error {
		found, err := uc.loansOf(ctx, c)

		mu.Lock()
		defer mu.Unlock()

		if err != nil {
			failed++

			return err
		}

		for _, l := range found {
			l.Bank = c.BankName
			loans = append(loans, LoanView{CompanyID: c.CompanyID, BankLoan: l})
		}

		return nil
	})

	return loans, failed, nil
}

// loansOf returns nothing when the provider of the connection does not know about loans.
func (uc *UseCase) loansOf(ctx context.Context, c domain.ConnectionOverview) ([]domain.BankLoan, error) {
	details, err := uc.detailsOf(ctx, c)
	if err != nil {
		return nil, err
	}

	provider, ok := details.(domain.LoanProvider)
	if !ok {
		return nil, nil
	}

	return provider.ListLoans(ctx, c.ConsentID)
}
