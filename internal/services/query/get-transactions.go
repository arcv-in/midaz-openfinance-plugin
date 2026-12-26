package query

import (
	"context"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

const (
	defaultStatementLimit = 100
	maxStatementLimit     = 500
)

// TransactionView is a line of the statement and where its reconciliation stands.
type TransactionView struct {
	StatementView
	Status             string `json:"status,omitempty"`
	ReconciliationFlag bool   `json:"reconciliationFlag"`
}

// GetTransactions returns one page of the statement, newest first, and the totals of the filter.
func (uc *UseCase) GetTransactions(ctx context.Context, filter domain.StatementFilter) ([]TransactionView, *domain.StatementTotals, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_transactions")
	defer span.End()

	lines, err := uc.readStatement(ctx, filter)
	if err != nil {
		return nil, nil, err
	}

	totals := &domain.StatementTotals{Count: len(lines)}

	for _, l := range lines {
		switch {
		case l.Type == domain.DirectionDebit:
			totals.Debit = totals.Debit.Add(l.Amount)
		case !l.Opening:
			totals.Credit = totals.Credit.Add(l.Amount)
		}
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = defaultStatementLimit
	}

	lines = lines[min(max(filter.Offset, 0), len(lines)):]
	lines = lines[:min(limit, maxStatementLimit, len(lines))]

	records, err := uc.records(ctx, lines)
	if err != nil {
		return nil, nil, err
	}

	views := make([]TransactionView, 0, len(lines))

	for _, l := range lines {
		record := records[l.ID]
		views = append(views, TransactionView{StatementView: l, Status: record.Status, ReconciliationFlag: record.IsCardReconciliation()})
	}

	return views, totals, nil
}
