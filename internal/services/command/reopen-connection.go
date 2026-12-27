package command

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// findEnded returns the ended connection of the same bank account, or nil. The provider gives new IDs to
// an account connected again, so it is recognised by the bank, branch and number.
func (uc *UseCase) findEnded(ctx context.Context, bank application, companyID, bankName string, account *domain.BankAccount) (*domain.BankConnection, error) {
	if account.Number == "" {
		return nil, nil
	}

	ended, err := uc.ConnectionRepo.FindOver(ctx, companyID)
	if err != nil {
		return nil, fmt.Errorf("failed to list ended connections: %w", err)
	}

	for i := range ended {
		// The two applications may not give the same name to a bank.
		moved := bank.clientID != ended[i].PluggyClientID && domain.SameBank(ended[i].BankCompe, bankName)
		if ended[i].BankCompe != bankName && !moved {
			continue
		}

		subAccount, err := uc.MidazRepo.GetAccountByAlias(ctx, ended[i].MidazAccountAlias)
		if errors.Is(err, domain.ErrAccountNotFound) {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("failed to load account %s: %w", ended[i].MidazAccountAlias, err)
		}

		if sameBankAccount(subAccount, account) {
			return &ended[i], nil
		}
	}

	return nil, nil
}

// reopenConnection resumes an ended connection where it stopped: same Midaz account, no second opening balance,
// and the lines ingested before are not ingested again under their new IDs.
func (uc *UseCase) reopenConnection(ctx context.Context, bank application, conn *domain.BankConnection, item *pluggy.PluggyItem, account *domain.BankAccount) (*CreateConnectionResult, error) {
	var repeated []string

	if account.ID != conn.BankAccountID {
		// A line the bank has not sent yet would not be recognised, and would be posted twice later.
		if err := refuseWhileSyncing(item); err != nil {
			return nil, err
		}

		ingested, err := uc.TransactionRepo.FindIngested(ctx, conn.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to list the lines of connection %s: %w", conn.ID, err)
		}

		first := firstDay(ingested)
		if conn.OpeningAt == nil { // what is older than the first import stays out
			conn.OpeningAt = first
		}

		if first != nil {
			page, err := bank.FetchTransactions(ctx, account.ID, *first, uc.Now(), 1, 0)
			if err != nil {
				return nil, fmt.Errorf("failed to fetch the lines of Pluggy account %s: %w", account.ID, err)
			}

			repeated = repeatedLines(ingested, page.Transactions)
		}
	}

	mother, err := uc.MidazRepo.GetAccountByID(ctx, conn.MotherAccountID)
	if err != nil {
		return nil, fmt.Errorf("failed to load mother account %s: %w", conn.MotherAccountID, err)
	}

	subAccount, err := uc.MidazRepo.GetAccountByAlias(ctx, conn.MidazAccountAlias)
	if err != nil {
		return nil, fmt.Errorf("failed to load account %s: %w", conn.MidazAccountAlias, err)
	}

	conn.BankAccountID = account.ID
	conn.ConsentID = item.ID
	conn.PluggyClientID = bank.clientID
	conn.Status = connectionStatus(item.Status)

	if err := uc.ConnectionRepo.Reopen(ctx, conn, repeated); err != nil {
		return nil, fmt.Errorf("failed to reopen connection %s: %w", conn.ID, err)
	}

	return &CreateConnectionResult{Connection: conn, MotherAccount: mother, SubAccount: subAccount}, nil
}

// lineKey is what a line keeps when the provider gives it another ID. The description may change.
type lineKey struct{ day, direction, amount string }

func newLineKey(at time.Time, direction string, amount decimal.Decimal) lineKey {
	return lineKey{at.UTC().Format(time.DateOnly), direction, amount.StringFixed(2)}
}

// repeatedLines returns the IDs of the fetched lines that were already ingested. Equal lines of the same
// day are matched one to one, so that a third one is still new.
func repeatedLines(ingested []domain.ProcessedTransaction, fetched []domain.BankTransaction) []string {
	known := map[lineKey]int{}
	for _, tx := range ingested {
		known[newLineKey(tx.BookingDate, tx.CreditDebit, tx.Amount)]++
	}

	var ids []string

	for _, tx := range fetched {
		key := newLineKey(tx.BookingDateTime, string(tx.CreditDebitType), tx.Amount)
		if !tx.Pending && known[key] > 0 {
			known[key]--

			ids = append(ids, tx.ID)
		}
	}

	return ids
}

// firstDay returns the start of the day of the oldest line, or nil without lines.
func firstDay(lines []domain.ProcessedTransaction) *time.Time {
	var first *time.Time

	for _, tx := range lines {
		if day := tx.BookingDate.UTC().Truncate(24 * time.Hour); first == nil || day.Before(*first) {
			first = &day
		}
	}

	return first
}
