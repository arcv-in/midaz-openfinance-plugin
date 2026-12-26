package query

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// The statement is read from Midaz, the source of truth for what moved. The database of the plugin only tells
// which account belongs to whom and where the reconciliation of a line stands.

// firstBankDay is before any line: no bank gives a statement from so long ago.
var firstBankDay = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// StatementView is a line of the statement of a bank account.
type StatementView struct {
	ID                 string          `json:"id"`
	CompanyID          string          `json:"companyId,omitempty"`
	ConnectionID       string          `json:"connectionId"`
	Bank               string          `json:"bank"`
	Description        string          `json:"description"`
	CounterpartyName   string          `json:"counterpartyName,omitempty"` // who sent a credit or received a debit
	PaymentType        string          `json:"paymentType,omitempty"`      // PIX, TED, BOLETO...
	Type               string          `json:"type"`                       // CREDIT or DEBIT
	Amount             decimal.Decimal `json:"amount"`                     // always positive, see Type
	Day                string          `json:"day"`                        // YYYY-MM-DD
	BookingDate        time.Time       `json:"bookingDateTime"`
	Opening            bool            `json:"opening,omitempty"` // what the account already had, not money that came in
	MidazTransactionID string          `json:"midazTransactionId"`
	SyncedAt           *time.Time      `json:"syncedAt,omitempty"` // when it arrived; only for the internal services
}

// GetStatement returns every line of the filter, newest first, with when each one arrived. Limit and Offset are ignored.
func (uc *UseCase) GetStatement(ctx context.Context, filter domain.StatementFilter) ([]StatementView, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_statement")
	defer span.End()

	lines, err := uc.readStatement(ctx, filter)
	if err != nil {
		return nil, err
	}

	records, err := uc.records(ctx, lines)
	if err != nil {
		return nil, err
	}

	for i := range lines {
		if record, ok := records[lines[i].ID]; ok {
			lines[i].SyncedAt = &record.SyncedAt
		}
	}

	return lines, nil
}

// GetStatementLine returns one line of the statement by the id of the bank, or domain.ErrLineNotFound.
func (uc *UseCase) GetStatementLine(ctx context.Context, id string) (*StatementView, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_statement_line")
	defer span.End()

	record, err := uc.TransactionRepo.Find(ctx, id)
	if err != nil {
		return nil, err
	}

	if record == nil {
		return nil, domain.ErrLineNotFound
	}

	filter := domain.StatementFilter{ConnectionID: record.ConnectionID}

	if !record.BookingDate.IsZero() {
		day := record.BookingDate.UTC()
		filter.From, filter.To = &day, &day
	}

	lines, err := uc.readStatement(ctx, filter)
	if err != nil {
		return nil, err
	}

	for i := range lines {
		if lines[i].ID == id {
			lines[i].SyncedAt = &record.SyncedAt

			return &lines[i], nil
		}
	}

	return nil, domain.ErrLineNotFound
}

// records returns, by bank id, what the plugin keeps of the lines.
func (uc *UseCase) records(ctx context.Context, lines []StatementView) (map[string]domain.ProcessedTransaction, error) {
	ids := make([]string, 0, len(lines))
	for _, l := range lines {
		ids = append(ids, l.ID)
	}

	return uc.TransactionRepo.FindByIDs(ctx, ids)
}

func (uc *UseCase) readStatement(ctx context.Context, filter domain.StatementFilter) ([]StatementView, error) {
	conns, err := uc.ConnectionRepo.FindOverviews(ctx, filter.CompanyID)
	if err != nil {
		return nil, err
	}

	if filter.ConnectionID != "" {
		conns = slices.DeleteFunc(conns, func(c domain.ConnectionOverview) bool { return c.ID != filter.ConnectionID })
	}

	from, to := uc.period(filter)
	found, errs := make([][]StatementView, len(conns)), make([]error, len(conns))

	inParallel(len(conns), func(i int) {
		// A line dated ahead of the clock of Midaz is posted with the time it arrived: a day more on each side finds it.
		lines, err := uc.MidazRepo.ListBankLines(ctx, conns[i].MidazAccountAlias, from.AddDate(0, 0, -1), to.AddDate(0, 0, 1))
		if err != nil {
			errs[i] = fmt.Errorf("%w: %w", domain.ErrLedgerUnavailable, err)

			return
		}

		for _, l := range lines {
			if v := statementView(conns[i], l); v.matches(filter) {
				found[i] = append(found[i], v)
			}
		}
	})

	if err := errors.Join(errs...); err != nil { // a part of the money would look like the whole of it
		return nil, err
	}

	all := append([]StatementView{}, slices.Concat(found...)...)
	slices.SortFunc(all, func(a, b StatementView) int {
		return cmp.Or(b.BookingDate.Compare(a.BookingDate), cmp.Compare(b.ID, a.ID))
	})

	return all, nil
}

// period returns the days to ask Midaz for: the ones of the filter, without what is before any line or did not come yet.
func (uc *UseCase) period(filter domain.StatementFilter) (from, to time.Time) {
	from, to = firstBankDay, uc.Now()

	if filter.From != nil && filter.From.After(from) {
		from = *filter.From
	}

	if filter.To != nil && filter.To.Before(to) {
		to = *filter.To
	}

	if to.Before(from) {
		from = to
	}

	return from, to
}

func statementView(c domain.ConnectionOverview, l domain.LedgerLine) StatementView {
	at := l.BookedAt.UTC()

	return StatementView{
		ID: l.BankTransactionID, CompanyID: c.CompanyID, ConnectionID: c.ID, Bank: c.BankName,
		Description: l.Description, CounterpartyName: l.CounterpartyName, PaymentType: l.PaymentType,
		Type: l.Direction, Amount: l.Amount, Day: at.Format(time.DateOnly), BookingDate: at,
		Opening: strings.HasPrefix(l.BankTransactionID, domain.OpeningBalancePrefix), MidazTransactionID: l.MidazTransactionID,
	}
}

func (v StatementView) matches(f domain.StatementFilter) bool {
	return (f.From == nil || v.Day >= f.From.Format(time.DateOnly)) &&
		(f.To == nil || v.Day <= f.To.Format(time.DateOnly)) &&
		(f.Direction == "" || v.Type == f.Direction) &&
		strings.Contains(strings.ToLower(v.Description+"\n"+v.CounterpartyName), strings.ToLower(f.Search))
}
