package command

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

const (
	providerPluggy = "pluggy"
	// accountTypeCredit is the Pluggy type of credit cards, whose balance is a debt.
	accountTypeCredit = "CREDIT"
)

// NewMotherAccountInput describes a mother account (the client's CNPJ account) to be created on connect.
type NewMotherAccountInput struct {
	Name     string `json:"name"`
	Document string `json:"document"`
	Alias    string `json:"alias,omitempty"`
}

// CreateConnectionInput contains what registers a newly connected Pluggy account.
//
// The mother account is either an existing Midaz account (motherAccountId or motherAccountAlias)
// or a new one (newMotherAccount). The Open Finance account is always created in Midaz as a
// subaccount of it. midazAccountAlias optionally overrides the generated subaccount alias.
type CreateConnectionInput struct {
	// CompanyID and CompanyDocument (CNPJ) come from the authenticated request, never from the body.
	// With a company, the item, the mother account and the receivables account must all be its own.
	CompanyID       string `json:"-"`
	CompanyDocument string `json:"-"`

	ItemID                           string                 `json:"itemId"`
	AccountID                        string                 `json:"accountId"`
	MidazAccountAlias                string                 `json:"midazAccountAlias,omitempty"`
	MotherAccountID                  string                 `json:"motherAccountId,omitempty"`
	MotherAccountAlias               string                 `json:"motherAccountAlias,omitempty"`
	NewMotherAccount                 *NewMotherAccountInput `json:"newMotherAccount,omitempty"`
	ReconciliationEnabled            bool                   `json:"reconciliationEnabled,omitempty"`
	ReconciliationReceivablesAccount string                 `json:"reconciliationReceivablesAccount,omitempty"`
}

// CreateConnectionResult is what the connect endpoint returns.
type CreateConnectionResult struct {
	Connection           *domain.BankConnection `json:"connection"`
	MotherAccount        *domain.MidazAccount   `json:"motherAccount"`
	MotherAccountCreated bool                   `json:"motherAccountCreated"`
	SubAccount           *domain.MidazAccount   `json:"subAccount"`
}

// CreateConnection validates the input, resolves or creates the mother account, creates the Open Finance
// subaccount in Midaz and saves the connection. Any failure is returned; nothing is skipped silently.
// A bank that was connected before resumes where it stopped.
func (uc *UseCase) CreateConnection(ctx context.Context, input CreateConnectionInput) (*CreateConnectionResult, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "command.create_connection")
	defer span.End()

	if err := input.normalize(); err != nil {
		return nil, err
	}

	bank, err := uc.applicationOf(ctx, input.CompanyID)
	if err != nil {
		return nil, err
	}

	item, account, err := uc.findBankAccount(ctx, bank, input)
	if err != nil {
		return nil, err
	}

	// Refuse duplicates before touching Midaz.
	previous, err := uc.refuseConnected(ctx, input)
	if err != nil {
		return nil, err
	}

	bankName := account.BrandName
	if item.Connector != nil && item.Connector.Name != "" {
		bankName = item.Connector.Name
	}

	if bank.clientID != "" {
		bankName = item.Institution(account)
	}

	if strings.TrimSpace(bankName) == "" {
		return nil, fmt.Errorf("Pluggy item %s has no institution name; cannot name the subaccount", input.ItemID)
	}

	if err := uc.refuseSameAccount(ctx, bank, input.CompanyID, bankName, account); err != nil {
		return nil, err
	}

	if previous == nil {
		if previous, err = uc.findEnded(ctx, bank, input.CompanyID, bankName, account); err != nil {
			return nil, err
		}
	}

	if previous != nil {
		return uc.reopenConnection(ctx, bank, previous, item, account)
	}

	if err := uc.checkReceivablesAccount(ctx, input); err != nil {
		return nil, err
	}

	openingAt, openingBalance, err := uc.openingBalance(ctx, bank, item, account)
	if err != nil {
		return nil, err
	}

	mother, motherCreated, err := uc.resolveMotherAccount(ctx, input)
	if err != nil {
		return nil, err
	}

	// From here on, undo what was created in Midaz if a later step fails.
	undo := undoList{repo: uc.MidazRepo}
	if motherCreated {
		undo.add("mother account", mother)
	}

	subAccount, err := uc.createSubAccount(ctx, input, mother, bankName, account)
	if err != nil {
		return nil, undo.run(ctx, err)
	}

	undo.add("subaccount", subAccount)

	now := uc.Now()
	conn := &domain.BankConnection{
		ID:                               uuid.NewString(),
		CompanyID:                        input.CompanyID,
		Provider:                         providerPluggy,
		BankCompe:                        bankName,
		BankAccountID:                    input.AccountID,
		MidazAccountAlias:                subAccount.AliasValue(),
		MotherAccountID:                  mother.ID,
		MotherAccountAlias:               mother.AliasValue(),
		ReconciliationEnabled:            input.ReconciliationEnabled,
		ReconciliationReceivablesAccount: domain.NormalizeAccountAlias(input.ReconciliationReceivablesAccount),
		ConsentID:                        input.ItemID,
		PluggyClientID:                   bank.clientID,
		Status:                           connectionStatus(item.Status),
		CreatedAt:                        now,
		UpdatedAt:                        now,
		OpeningAt:                        openingAt,
		OpeningBalance:                   openingBalance,
	}

	if err := uc.ConnectionRepo.Save(ctx, conn); err != nil {
		return nil, undo.run(ctx, fmt.Errorf("failed to save bank connection: %w", err))
	}

	if err := uc.CheckpointRepo.Save(ctx, &domain.SyncCheckpoint{ConnectionID: conn.ID, Status: domain.SyncIdle, LastSyncedAt: now}); err != nil {
		return nil, fmt.Errorf("connection %s was saved (subaccount %s) but its sync checkpoint could not be created: %w",
			conn.ID, conn.MidazAccountAlias, err)
	}

	return &CreateConnectionResult{Connection: conn, MotherAccount: mother, MotherAccountCreated: motherCreated, SubAccount: subAccount}, nil
}

// undoList removes from Midaz what a connection that failed created, the last one first.
type undoList struct {
	repo  midaz.Repository
	steps []func(context.Context) string
}

func (u *undoList) add(what string, account *domain.MidazAccount) {
	step := func(ctx context.Context) string {
		if err := u.repo.DeleteAccount(ctx, account.ID); err != nil {
			return fmt.Sprintf("%s %s (%s) was not removed: %v", what, account.AliasValue(), account.ID, err)
		}

		return ""
	}

	u.steps = append([]func(context.Context) string{step}, u.steps...)
}

// run returns the cause, with what could not be removed.
func (u *undoList) run(ctx context.Context, cause error) error {
	var left []string

	for _, step := range u.steps {
		if failed := step(ctx); failed != "" {
			left = append(left, failed)
		}
	}

	if len(left) > 0 {
		return fmt.Errorf("%w; rollback incomplete: %s", cause, strings.Join(left, "; "))
	}

	return cause
}

// normalize cleans the input and refuses what can not work.
func (in *CreateConnectionInput) normalize() error {
	in.ItemID = strings.TrimSpace(in.ItemID)
	in.AccountID = strings.TrimSpace(in.AccountID)
	in.MotherAccountID = strings.TrimSpace(in.MotherAccountID)
	in.MotherAccountAlias = strings.TrimSpace(in.MotherAccountAlias)
	in.MidazAccountAlias = strings.TrimSpace(in.MidazAccountAlias)

	if in.ItemID == "" || in.AccountID == "" {
		return fmt.Errorf("%w: itemId and accountId are required", domain.ErrInvalidInput)
	}

	existing := in.MotherAccountID != "" || in.MotherAccountAlias != ""
	if existing == (in.NewMotherAccount != nil) {
		return fmt.Errorf("%w: provide either an existing mother account (motherAccountId or motherAccountAlias) or newMotherAccount, not both", domain.ErrInvalidInput)
	}

	if in.MotherAccountID != "" && in.MotherAccountAlias != "" {
		return fmt.Errorf("%w: provide motherAccountId or motherAccountAlias, not both", domain.ErrInvalidInput)
	}

	if in.MotherAccountID != "" && uuid.Validate(in.MotherAccountID) != nil {
		return fmt.Errorf("%w: motherAccountId must be a UUID", domain.ErrInvalidInput)
	}

	if in.NewMotherAccount != nil {
		if err := in.NewMotherAccount.normalize(in.CompanyID, in.CompanyDocument); err != nil {
			return err
		}
	}

	if in.MidazAccountAlias != "" {
		alias, err := domain.NormalizeAlias(in.MidazAccountAlias)
		if err != nil {
			return fmt.Errorf("%w: midazAccountAlias: %v", domain.ErrInvalidInput, err)
		}

		in.MidazAccountAlias = alias
	}

	return nil
}

func (in *NewMotherAccountInput) normalize(companyID, companyDocument string) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Alias = strings.TrimSpace(in.Alias)

	if in.Name == "" {
		return fmt.Errorf("%w: newMotherAccount.name is required", domain.ErrInvalidInput)
	}

	document, err := domain.NormalizeCNPJ(in.Document)
	if err != nil {
		return fmt.Errorf("%w: newMotherAccount.document: %v", domain.ErrInvalidInput, err)
	}

	in.Document = document

	if companyID != "" {
		own, err := domain.NormalizeCNPJ(companyDocument)
		if err != nil {
			return fmt.Errorf("%w: company document: %v", domain.ErrInvalidInput, err)
		}

		if document != own {
			return fmt.Errorf("%w: newMotherAccount.document must be the CNPJ of the company", domain.ErrInvalidInput)
		}
	}

	if in.Alias != "" {
		if in.Alias, err = domain.NormalizeAlias(in.Alias); err != nil {
			return fmt.Errorf("%w: newMotherAccount.alias: %v", domain.ErrInvalidInput, err)
		}
	}

	return nil
}

// findBankAccount verifies the item and the exact account in Pluggy. There is no fallback to another account.
func (uc *UseCase) findBankAccount(ctx context.Context, bank application, input CreateConnectionInput) (*pluggy.PluggyItem, *domain.BankAccount, error) {
	item, err := bank.GetItem(ctx, input.ItemID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to retrieve item %s from Pluggy: %w", input.ItemID, err)
	}

	if !bank.owns(input.CompanyID, item) {
		return nil, nil, fmt.Errorf("%w: Pluggy item %s", domain.ErrNotFound, input.ItemID)
	}

	accounts, err := bank.ListAccounts(ctx, input.ItemID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list accounts for Pluggy item %s: %w", input.ItemID, err)
	}

	ids := make([]string, 0, len(accounts))

	for i := range accounts {
		if accounts[i].ID == input.AccountID {
			return item, &accounts[i], nil
		}

		ids = append(ids, accounts[i].ID)
	}

	return nil, nil, fmt.Errorf("%w: account %s does not belong to Pluggy item %s (item accounts: [%s])",
		domain.ErrNotFound, input.AccountID, input.ItemID, strings.Join(ids, ", "))
}

// refuseConnected returns the connection the account had when it is over, or nil when it never had one.
func (uc *UseCase) refuseConnected(ctx context.Context, input CreateConnectionInput) (*domain.BankConnection, error) {
	existing, err := uc.ConnectionRepo.FindByAccount(ctx, input.AccountID)
	if err != nil {
		return nil, fmt.Errorf("failed to check existing connections: %w", err)
	}

	if existing != nil && input.CompanyID != "" && existing.CompanyID != input.CompanyID {
		return nil, fmt.Errorf("%w: Pluggy account %s is already connected", domain.ErrConflict, input.AccountID)
	}

	if existing != nil && !existing.IsOver() {
		return nil, fmt.Errorf("%w: Pluggy account %s is already connected to Midaz account %s",
			domain.ErrConflict, input.AccountID, existing.MidazAccountAlias)
	}

	return existing, nil
}

// refuseSameAccount refuses, for a company with its own application, an account that is already connected under other IDs,
// such as through the application of the plugin: its lines would be posted twice. In the application of the plugin, Pluggy
// refuses the second login by itself, see CreateConnectToken.
func (uc *UseCase) refuseSameAccount(ctx context.Context, bank application, companyID, bankName string, account *domain.BankAccount) error {
	if bank.clientID == "" || account.Number == "" {
		return nil
	}

	connected, err := uc.ConnectionRepo.FindOverviews(ctx, companyID)
	if err != nil {
		return fmt.Errorf("failed to list the connections of company %s: %w", companyID, err)
	}

	for _, c := range connected {
		if domain.ConnectionIsOver(c.Status) || !domain.SameBank(c.BankName, bankName) {
			continue
		}

		subAccount, err := uc.findByAlias(ctx, c.MidazAccountAlias)
		if err != nil {
			return err
		}

		if subAccount != nil && sameBankAccount(subAccount, account) {
			return fmt.Errorf("%w: bank account is already connected as %s", domain.ErrConflict, c.MidazAccountAlias)
		}
	}

	return nil
}

// checkReceivablesAccount refuses pairing the connection with another company's receivables.
func (uc *UseCase) checkReceivablesAccount(ctx context.Context, input CreateConnectionInput) error {
	alias := domain.NormalizeAccountAlias(input.ReconciliationReceivablesAccount)
	if input.CompanyID == "" || alias == "" {
		return nil
	}

	account, err := uc.MidazRepo.GetAccountByAlias(ctx, alias)
	if errors.Is(err, domain.ErrAccountNotFound) || (err == nil && !companyOwns(input.CompanyID, account)) {
		return fmt.Errorf("%w: receivables account %s", domain.ErrNotFound, alias)
	}

	if err != nil {
		return fmt.Errorf("failed to load receivables account %s: %w", alias, err)
	}

	return nil
}

// openingBalance returns the start of the imported period and the balance the account had then: the
// current balance without the lines booked since. Returns nil when the bank does not inform a balance.
func (uc *UseCase) openingBalance(ctx context.Context, bank application, item *pluggy.PluggyItem, account *domain.BankAccount) (*time.Time, *decimal.Decimal, error) {
	if account.Balance == nil || account.Type == accountTypeCredit {
		return nil, nil, nil
	}

	// While the bank is syncing the lines may be behind the balance, and a posted opening cannot be fixed.
	if err := refuseWhileSyncing(item); err != nil {
		return nil, nil, err
	}

	now := uc.Now()
	from := now.AddDate(0, -importMonths, 0).Truncate(24 * time.Hour)

	page, err := bank.FetchTransactions(ctx, account.ID, from, now, 1, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to fetch the lines of Pluggy account %s: %w", account.ID, err)
	}

	opening := *account.Balance

	for _, tx := range page.Transactions {
		switch {
		case tx.Pending, tx.BookingDateTime.Before(from):
		case tx.CreditDebitType == domain.CreditDebitDebit:
			opening = opening.Add(tx.Amount)
		default:
			opening = opening.Sub(tx.Amount)
		}
	}

	opening = opening.Round(2)

	return &from, &opening, nil
}

func refuseWhileSyncing(item *pluggy.PluggyItem) error {
	if item.Status == pluggy.ItemStatusUpdating {
		return fmt.Errorf("%w: the bank is still sending the data of Pluggy item %s; try again shortly", domain.ErrConflict, item.ID)
	}

	return nil
}
