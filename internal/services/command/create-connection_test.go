package command

import (
	"context"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const (
	cnpj     = "11222333000181"
	motherID = "cccccccc-0000-4000-8000-000000000001"
)

// book is the accounts of Midaz, and what was done to them.
type book struct {
	accounts []domain.MidazAccount
	created  []*midaz.CreateAccountInput
	deleted  []string
}

func mother(company string) domain.MidazAccount {
	metadata := map[string]any{midaz.MetadataRole: midaz.RoleMotherAccount, midaz.MetadataDocument: cnpj}
	if company != "" {
		metadata[midaz.MetadataCompanyID] = company
	}

	return domain.MidazAccount{ID: motherID, Name: "Loja Alfa", EntityID: ptr(cnpj), AssetCode: "BRL", Alias: ptr("@alfa"), Metadata: metadata}
}

// connecting is a bench where the bank has the item and its two accounts, nothing was connected before, and Midaz keeps
// the accounts given. Midaz answers a creation without the alias and the metadata, as its older versions do.
func connecting(t *testing.T, accounts ...domain.MidazAccount) (*bench, *book) {
	t.Helper()

	b, kept := newBench(t), &book{accounts: accounts}
	find := func(is func(domain.MidazAccount) bool) (*domain.MidazAccount, error) {
		for _, a := range kept.accounts {
			if is(a) {
				return &a, nil
			}
		}

		return nil, domain.ErrAccountNotFound
	}

	b.bank.EXPECT().GetItem(whatever, "item").Return(&pluggy.PluggyItem{
		ID: "item", Status: pluggy.ItemStatusUpdated, ClientUserID: companyA, Connector: &pluggy.Connector{Name: "Sicredi"},
	}, nil).AnyTimes()
	b.bank.EXPECT().ListAccounts(whatever, "item").Return([]domain.BankAccount{
		{ID: "savings", Number: "99887-1", BranchCode: "0101", Type: "BANK"},
		{ID: "checking", Number: "12345-6", BranchCode: "0101", Type: "BANK", Balance: ptr(money("100"))},
	}, nil).AnyTimes()
	b.bank.EXPECT().FetchTransactions(whatever, "checking", whatever, whatever, 1, 0).Return(&domain.TransactionPage{}, nil).AnyTimes()
	b.connections.EXPECT().FindByAccount(whatever, whatever).Return(nil, nil).AnyTimes()
	b.connections.EXPECT().FindOver(whatever, whatever).Return(nil, nil).AnyTimes()
	b.ledger.EXPECT().ListMotherAccounts(whatever, "").DoAndReturn(func(context.Context, string) ([]domain.MidazAccount, error) {
		return kept.accounts, nil
	}).AnyTimes()
	b.ledger.EXPECT().GetAccountByID(whatever, whatever).DoAndReturn(func(_ context.Context, id string) (*domain.MidazAccount, error) {
		return find(func(a domain.MidazAccount) bool { return a.ID == id })
	}).AnyTimes()
	b.ledger.EXPECT().GetAccountByAlias(whatever, whatever).DoAndReturn(func(_ context.Context, alias string) (*domain.MidazAccount, error) {
		return find(func(a domain.MidazAccount) bool { return a.AliasValue() == alias })
	}).AnyTimes()
	b.ledger.EXPECT().CreateAccount(whatever, whatever).DoAndReturn(func(_ context.Context, in *midaz.CreateAccountInput) (*domain.MidazAccount, error) {
		kept.created = append(kept.created, in)

		return &domain.MidazAccount{ID: "new" + *in.Alias, Name: in.Name, EntityID: in.EntityID, AssetCode: in.AssetCode}, nil
	}).AnyTimes()
	b.ledger.EXPECT().DeleteAccount(whatever, whatever).DoAndReturn(func(_ context.Context, id string) error {
		kept.deleted = append(kept.deleted, id)

		return nil
	}).AnyTimes()

	return b, kept
}

func (b *bench) saves() {
	b.connections.EXPECT().Save(whatever, whatever).Return(nil)
	b.checkpoints.EXPECT().Save(whatever, whatever).Return(nil)
}

func existing() CreateConnectionInput {
	return CreateConnectionInput{ItemID: "item", AccountID: "checking", MotherAccountID: motherID}
}

func newMother() CreateConnectionInput {
	return CreateConnectionInput{ItemID: "item", AccountID: "checking", NewMotherAccount: &NewMotherAccountInput{Name: "Mercadão São José", Document: "11.222.333/0001-81"}}
}

func of(company string, input CreateConnectionInput) CreateConnectionInput {
	input.CompanyID, input.CompanyDocument = company, cnpj

	return input
}

// TestCreateConnection tests the subaccount created under an existing mother account, and what is saved.
func TestCreateConnection(t *testing.T) {
	b, kept := connecting(t, mother(companyA), domain.MidazAccount{Alias: ptr("@receivables"), Metadata: map[string]any{midaz.MetadataCompanyID: companyA}})

	b.connections.EXPECT().Save(whatever, whatever).Return(nil)
	b.checkpoints.EXPECT().Save(whatever, whatever).DoAndReturn(func(_ context.Context, cp *domain.SyncCheckpoint) error {
		assert.Equal(t, domain.SyncIdle, cp.Status)

		return nil
	})

	input := of(companyA, existing())
	input.ReconciliationEnabled, input.ReconciliationReceivablesAccount = true, " @receivables "

	result, err := b.uc.CreateConnection(ctx, input)
	require.NoError(t, err)
	assert.False(t, result.MotherAccountCreated)

	require.Len(t, kept.created, 1)
	assert.Equal(t, &midaz.CreateAccountInput{
		Name: "Sicredi - Ag 0101 - Conta 12345-6 (Open Finance)", ParentAccountID: ptr(motherID), EntityID: ptr(cnpj), AssetCode: "BRL",
		Alias: ptr("@alfa_of_sicredi"), Type: "deposit", Metadata: map[string]any{
			midaz.MetadataRole: midaz.RoleOpenFinanceAccount, midaz.MetadataSource: midaz.SourceName, midaz.MetadataDocument: cnpj,
			midaz.MetadataCompanyID: companyA, "provider": "pluggy", "pluggy_item_id": "item", "pluggy_account_id": "checking", "bank_name": "Sicredi",
			"bank_account_number": "12345-6", "bank_branch": "0101",
		},
	}, kept.created[0])

	conn := result.Connection
	assert.NotEmpty(t, conn.ID)
	conn.ID = ""
	assert.Equal(t, &domain.BankConnection{
		CompanyID: companyA, Provider: "pluggy", BankCompe: "Sicredi", BankAccountID: "checking", MidazAccountAlias: "@alfa_of_sicredi",
		MotherAccountID: motherID, MotherAccountAlias: "@alfa", ReconciliationEnabled: true, ReconciliationReceivablesAccount: "@receivables",
		ConsentID: "item", Status: "ACTIVE", CreatedAt: now, UpdatedAt: now,
		OpeningAt: ptr(time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC)), OpeningBalance: ptr(money("100").Round(2)),
	}, conn)
}

// TestCreateConnectionNewMother tests the mother account made for a CNPJ that has none, for a company and for an internal caller.
func TestCreateConnectionNewMother(t *testing.T) {
	for _, company := range []string{companyA, ""} {
		b, kept := connecting(t)
		b.saves()

		result, err := b.uc.CreateConnection(ctx, of(company, newMother()))
		require.NoError(t, err)
		assert.True(t, result.MotherAccountCreated)
		require.Len(t, kept.created, 2)

		created := kept.created[0]
		assert.Equal(t, "@mercadao_sao_jose", *created.Alias)
		assert.Equal(t, cnpj, *created.EntityID)
		assert.Nil(t, created.ParentAccountID)
		assert.Equal(t, company != "", created.Metadata[midaz.MetadataCompanyID] == company, "only the account of a company has its id")
		assert.Equal(t, "@mercadao_sao_jose_of_sicredi", result.Connection.MidazAccountAlias)
		assert.Equal(t, result.MotherAccount.ID, *kept.created[1].ParentAccountID)
		assert.Equal(t, cnpj, kept.created[1].Metadata[midaz.MetadataDocument])
	}
}

// TestCreateConnectionAliases tests the aliases asked for, and the ones built when the first is taken.
func TestCreateConnectionAliases(t *testing.T) {
	taken := domain.MidazAccount{ID: "x", Alias: ptr("@alfa_of_sicredi"), AssetCode: "BRL"}
	nameless := mother("")
	nameless.Alias = nil

	asked, askedMother, byAlias := existing(), newMother(), existing()
	asked.MidazAccountAlias, askedMother.NewMotherAccount.Alias = "caixa", "matriz"
	byAlias.MotherAccountID, byAlias.MotherAccountAlias = "", "alfa"

	for name, tc := range map[string]struct {
		input    CreateConnectionInput
		accounts []domain.MidazAccount
		want     string
	}{
		"suffix of the account number":    {existing(), []domain.MidazAccount{mother(""), taken}, "@alfa_of_sicredi_3456"},
		"asked for":                       {asked, []domain.MidazAccount{mother("")}, "@caixa"},
		"mother account asked for":        {askedMother, nil, "@matriz_of_sicredi"},
		"mother account by alias":         {byAlias, []domain.MidazAccount{mother("")}, "@alfa_of_sicredi"},
		"mother account without an alias": {existing(), []domain.MidazAccount{nameless}, "@loja_alfa_of_sicredi"},
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := connecting(t, tc.accounts...)
			b.saves()

			result, err := b.uc.CreateConnection(ctx, tc.input)
			require.NoError(t, err)
			assert.Equal(t, tc.want, result.Connection.MidazAccountAlias)
		})
	}
}

// TestCreateConnectionRefuses tests that nothing is created in Midaz for what does not fit.
func TestCreateConnectionRefuses(t *testing.T) {
	with := func(change func(*CreateConnectionInput)) CreateConnectionInput {
		input := existing()
		change(&input)

		return input
	}
	named := func(change func(*NewMotherAccountInput)) CreateConnectionInput {
		input := newMother()
		change(input.NewMotherAccount)

		return input
	}
	changed := func(change func(*domain.MidazAccount)) domain.MidazAccount {
		account := mother("")
		change(&account)

		return account
	}
	// The same bank account under other ids of the provider: its lines would be posted twice.
	same := domain.MidazAccount{ID: "x", Alias: ptr("@alfa_of_sicredi"), Metadata: map[string]any{"bank_account_number": "12345-6", "bank_branch": "0101"}}
	other := domain.MidazAccount{ID: "x", Alias: ptr("@alfa_of_sicredi")}
	suffixed := domain.MidazAccount{ID: "y", Alias: ptr("@alfa_of_sicredi_3456")}

	for name, tc := range map[string]struct {
		input    CreateConnectionInput
		accounts []domain.MidazAccount
		want     error
		message  string
	}{
		"no ids":                    {CreateConnectionInput{MotherAccountID: motherID}, nil, domain.ErrInvalidInput, "itemId and accountId"},
		"no mother":                 {with(func(in *CreateConnectionInput) { in.MotherAccountID = "" }), nil, domain.ErrInvalidInput, "provide either"},
		"both mothers":              {with(func(in *CreateConnectionInput) { in.NewMotherAccount = newMother().NewMotherAccount }), nil, domain.ErrInvalidInput, "not both"},
		"mother twice":              {with(func(in *CreateConnectionInput) { in.MotherAccountAlias = "@alfa" }), nil, domain.ErrInvalidInput, "motherAccountId or motherAccountAlias"},
		"mother is not a uuid":      {with(func(in *CreateConnectionInput) { in.MotherAccountID = "abc" }), nil, domain.ErrInvalidInput, "must be a UUID"},
		"bad alias":                 {with(func(in *CreateConnectionInput) { in.MidazAccountAlias = "@alfa/sicredi" }), nil, domain.ErrInvalidInput, "midazAccountAlias"},
		"new mother without name":   {named(func(in *NewMotherAccountInput) { in.Name = " " }), nil, domain.ErrInvalidInput, "name is required"},
		"new mother bad cnpj":       {named(func(in *NewMotherAccountInput) { in.Document = "11222333000180" }), nil, domain.ErrInvalidInput, "document"},
		"new mother bad alias":      {named(func(in *NewMotherAccountInput) { in.Alias = "a/b" }), nil, domain.ErrInvalidInput, "newMotherAccount.alias"},
		"name that is not an alias": {named(func(in *NewMotherAccountInput) { in.Name = "!!" }), nil, domain.ErrInvalidInput, "cannot build an alias"},
		"company without a cnpj":    {func() CreateConnectionInput { in := of(companyA, newMother()); in.CompanyDocument = ""; return in }(), nil, domain.ErrInvalidInput, "company document"},
		"cnpj of another company": {func() CreateConnectionInput {
			in := of(companyA, newMother())
			in.CompanyDocument = "11444777000161"
			return in
		}(), nil, domain.ErrInvalidInput, "CNPJ of the company"},
		"item of another company":   {of(companyB, existing()), nil, domain.ErrNotFound, "Pluggy item item"},
		"account not in the item":   {with(func(in *CreateConnectionInput) { in.AccountID = "typo" }), nil, domain.ErrNotFound, "typo does not belong to Pluggy item item (item accounts: [savings, checking])"},
		"mother does not exist":     {existing(), nil, domain.ErrNotFound, "does not exist in Midaz"},
		"mother of another company": {of(companyA, existing()), []domain.MidazAccount{mother(companyB)}, domain.ErrNotFound, "does not exist in Midaz"},
		"mother of nobody":          {of(companyA, existing()), []domain.MidazAccount{mother("")}, domain.ErrNotFound, "does not exist in Midaz"},
		"mother is a subaccount":    {existing(), []domain.MidazAccount{changed(func(a *domain.MidazAccount) { a.ParentAccountID = ptr("p") })}, domain.ErrInvalidInput, "itself a subaccount"},
		"mother in dollars":         {existing(), []domain.MidazAccount{changed(func(a *domain.MidazAccount) { a.AssetCode = "USD" })}, domain.ErrInvalidInput, "uses asset USD"},
		"mother alias is not one":   {with(func(in *CreateConnectionInput) { in.MotherAccountID, in.MotherAccountAlias = "", "a/b" }), nil, domain.ErrInvalidInput, "motherAccountAlias"},
		"cnpj has a mother":         {newMother(), []domain.MidazAccount{mother("")}, domain.ErrConflict, "already has mother account @alfa"},
		"cnpj of another's mother":  {of(companyA, newMother()), []domain.MidazAccount{mother(companyB)}, domain.ErrConflict, "not linked to this company"},
		"new mother alias taken":    {named(func(in *NewMotherAccountInput) { in.Alias = "@x" }), []domain.MidazAccount{{Alias: ptr("@x")}}, domain.ErrConflict, "alias @x is already used"},
		"alias asked for taken":     {with(func(in *CreateConnectionInput) { in.MidazAccountAlias = "@alfa" }), []domain.MidazAccount{mother("")}, domain.ErrConflict, "alias @alfa is already used"},
		"same bank account":         {existing(), []domain.MidazAccount{mother(""), same}, domain.ErrConflict, "already connected as @alfa_of_sicredi"},
		"every alias taken":         {existing(), []domain.MidazAccount{mother(""), other, suffixed}, domain.ErrConflict, "send midazAccountAlias to choose one"},
		"alias too long":            {existing(), []domain.MidazAccount{changed(func(a *domain.MidazAccount) { a.Alias = ptr("@" + string(make([]byte, 300))) })}, domain.ErrInvalidInput, "cannot build subaccount alias"},
		"receivables of another": {func() CreateConnectionInput {
			in := of(companyA, existing())
			in.ReconciliationReceivablesAccount = "@r"
			return in
		}(), []domain.MidazAccount{{Alias: ptr("@r")}}, domain.ErrNotFound, "receivables account @r"},
		"receivables does not exist": {func() CreateConnectionInput {
			in := of(companyA, existing())
			in.ReconciliationReceivablesAccount = "@r"
			return in
		}(), nil, domain.ErrNotFound, "receivables account @r"},
	} {
		t.Run(name, func(t *testing.T) {
			b, kept := connecting(t, tc.accounts...)

			_, err := b.uc.CreateConnection(ctx, tc.input)
			require.ErrorIs(t, err, tc.want)
			require.ErrorContains(t, err, tc.message)
			assert.Empty(t, kept.created)
		})
	}
}

// TestCreateConnectionConnected tests an account that is connected: another company does not learn to what.
func TestCreateConnectionConnected(t *testing.T) {
	for company, message := range map[string]string{companyA: "is already connected to Midaz account @x", "": "is already connected to Midaz account @x"} {
		b := newBench(t)
		b.bank.EXPECT().GetItem(whatever, "item").Return(&pluggy.PluggyItem{ID: "item", ClientUserID: companyA}, nil)
		b.bank.EXPECT().ListAccounts(whatever, "item").Return([]domain.BankAccount{{ID: "checking"}}, nil)
		b.connections.EXPECT().FindByAccount(whatever, "checking").Return(&domain.BankConnection{CompanyID: companyA, MidazAccountAlias: "@x", Status: "ACTIVE"}, nil)

		_, err := b.uc.CreateConnection(ctx, of(company, existing()))
		require.ErrorIs(t, err, domain.ErrConflict)
		require.ErrorContains(t, err, message)
	}

	b := newBench(t)
	b.bank.EXPECT().GetItem(whatever, "item").Return(&pluggy.PluggyItem{ID: "item", ClientUserID: companyB}, nil)
	b.bank.EXPECT().ListAccounts(whatever, "item").Return([]domain.BankAccount{{ID: "checking"}}, nil)
	b.connections.EXPECT().FindByAccount(whatever, "checking").Return(&domain.BankConnection{CompanyID: companyA, MidazAccountAlias: "@x", Status: "ACTIVE"}, nil)

	_, err := b.uc.CreateConnection(ctx, of(companyB, existing()))
	require.ErrorIs(t, err, domain.ErrConflict)
	assert.NotContains(t, err.Error(), "@x")
}

// TestCreateConnectionFailures tests every service that can be down, in the order they are asked. Without an answer nothing is
// created, and what was created is removed.
func TestCreateConnectionFailures(t *testing.T) {
	var (
		item     = &pluggy.PluggyItem{ID: "item", Status: pluggy.ItemStatusUpdated, ClientUserID: companyA, Connector: &pluggy.Connector{Name: "Sicredi"}}
		accounts = []domain.BankAccount{{ID: "checking", Number: "12345-6", BranchCode: "0101", Balance: ptr(money("1")), BrandName: "Banco"}}
		found    = func(b *bench) {
			b.bank.EXPECT().GetItem(whatever, "item").Return(item, nil)
			b.bank.EXPECT().ListAccounts(whatever, "item").Return(accounts, nil)
		}
		unknown = func(b *bench) {
			found(b)
			b.connections.EXPECT().FindByAccount(whatever, "checking").Return(nil, nil)
			b.connections.EXPECT().FindOver(whatever, whatever).Return(nil, nil)
		}
		opened = func(b *bench) {
			unknown(b)
			b.bank.EXPECT().FetchTransactions(whatever, "checking", whatever, whatever, 1, 0).Return(&domain.TransactionPage{}, nil)
		}
		underMother = func(b *bench) {
			opened(b)
			b.ledger.EXPECT().GetAccountByID(whatever, motherID).Return(ptr(mother("")), nil)
		}
	)

	paired, asked := of(companyA, existing()), existing()
	paired.ReconciliationReceivablesAccount, asked.MidazAccountAlias = "@r", "@caixa"

	for message, tc := range map[string]struct {
		input  CreateConnectionInput
		expect func(b *bench)
	}{
		"failed to retrieve item item": {existing(), func(b *bench) { b.bank.EXPECT().GetItem(whatever, "item").Return(nil, errDown) }},
		"failed to list accounts": {existing(), func(b *bench) {
			b.bank.EXPECT().GetItem(whatever, "item").Return(item, nil)
			b.bank.EXPECT().ListAccounts(whatever, "item").Return(nil, errDown)
		}},
		"failed to check existing connections": {existing(), func(b *bench) {
			found(b)
			b.connections.EXPECT().FindByAccount(whatever, "checking").Return(nil, errDown)
		}},
		"failed to list ended connections": {existing(), func(b *bench) {
			found(b)
			b.connections.EXPECT().FindByAccount(whatever, "checking").Return(nil, nil)
			b.connections.EXPECT().FindOver(whatever, "").Return(nil, errDown)
		}},
		"failed to load receivables account @r": {paired, func(b *bench) {
			unknown(b)
			b.ledger.EXPECT().GetAccountByAlias(whatever, "@r").Return(nil, errDown)
		}},
		"failed to fetch the lines of Pluggy account checking": {existing(), func(b *bench) {
			unknown(b)
			b.bank.EXPECT().FetchTransactions(whatever, "checking", whatever, whatever, 1, 0).Return(nil, errDown)
		}},
		"failed to load mother account": {existing(), func(b *bench) {
			opened(b)
			b.ledger.EXPECT().GetAccountByID(whatever, motherID).Return(nil, errDown)
		}},
		"failed to list mother accounts": {newMother(), func(b *bench) {
			opened(b)
			b.ledger.EXPECT().ListMotherAccounts(whatever, "").Return(nil, errDown)
		}},
		"failed to check alias @mercadao_sao_jose": {newMother(), func(b *bench) {
			opened(b)
			b.ledger.EXPECT().ListMotherAccounts(whatever, "").Return(nil, nil)
			b.ledger.EXPECT().GetAccountByAlias(whatever, "@mercadao_sao_jose").Return(nil, errDown)
		}},
		"failed to create mother account @mercadao_sao_jose": {newMother(), func(b *bench) {
			opened(b)
			b.ledger.EXPECT().ListMotherAccounts(whatever, "").Return(nil, nil)
			b.ledger.EXPECT().GetAccountByAlias(whatever, whatever).Return(nil, domain.ErrAccountNotFound)
			b.ledger.EXPECT().CreateAccount(whatever, whatever).Return(nil, errDown)
		}},
		"failed to check alias @alfa_of_sicredi": {existing(), func(b *bench) {
			underMother(b)
			b.ledger.EXPECT().GetAccountByAlias(whatever, "@alfa_of_sicredi").Return(nil, errDown)
		}},
		"failed to check alias @caixa": {asked, func(b *bench) {
			underMother(b)
			b.ledger.EXPECT().GetAccountByAlias(whatever, "@caixa").Return(nil, errDown)
		}},
		"failed to create Open Finance subaccount @alfa_of_sicredi": {existing(), func(b *bench) {
			underMother(b)
			b.ledger.EXPECT().GetAccountByAlias(whatever, whatever).Return(nil, domain.ErrAccountNotFound)
			b.ledger.EXPECT().CreateAccount(whatever, whatever).Return(nil, errDown)
		}},
		"was saved (subaccount @alfa_of_sicredi) but its sync checkpoint": {existing(), func(b *bench) {
			underMother(b)
			b.ledger.EXPECT().GetAccountByAlias(whatever, whatever).Return(nil, domain.ErrAccountNotFound)
			b.ledger.EXPECT().CreateAccount(whatever, whatever).Return(&domain.MidazAccount{ID: "sub"}, nil)
			b.connections.EXPECT().Save(whatever, whatever).Return(nil)
			b.checkpoints.EXPECT().Save(whatever, whatever).Return(errDown)
		}},
	} {
		t.Run(message, func(t *testing.T) {
			b := newBench(t)
			tc.expect(b)

			_, err := b.uc.CreateConnection(ctx, tc.input)
			require.ErrorIs(t, err, errDown)
			require.ErrorContains(t, err, message)
		})
	}
}

// TestCreateConnectionUndo tests that a connection that could not be saved leaves nothing in Midaz, or says what it left.
func TestCreateConnectionUndo(t *testing.T) {
	b, kept := connecting(t)
	b.connections.EXPECT().Save(whatever, whatever).Return(errDown)

	_, err := b.uc.CreateConnection(ctx, newMother())
	require.ErrorIs(t, err, errDown)
	assert.Equal(t, []string{"new@mercadao_sao_jose_of_sicredi", "new@mercadao_sao_jose"}, kept.deleted, "the subaccount goes first")

	b = newBench(t)
	b.ledger.EXPECT().DeleteAccount(whatever, "sub").Return(errDown)

	undo := undoList{repo: b.ledger}
	undo.add("subaccount", &domain.MidazAccount{ID: "sub", Alias: ptr("@sub")})
	assert.EqualError(t, undo.run(ctx, domain.ErrConflict), "conflict; rollback incomplete: subaccount @sub (sub) was not removed: connection refused")
}

// TestCreateConnectionBankName tests that the subaccount is named after the bank, whoever says its name.
func TestCreateConnectionBankName(t *testing.T) {
	b := newBench(t)
	b.bank.EXPECT().GetItem(whatever, "item").Return(&pluggy.PluggyItem{ID: "item"}, nil)
	b.bank.EXPECT().ListAccounts(whatever, "item").Return([]domain.BankAccount{{ID: "checking", BrandName: " "}}, nil)
	b.connections.EXPECT().FindByAccount(whatever, "checking").Return(nil, nil)

	_, err := b.uc.CreateConnection(ctx, existing())
	require.ErrorContains(t, err, "has no institution name")

	b = newBench(t)
	b.bank.EXPECT().GetItem(whatever, "item").Return(&pluggy.PluggyItem{ID: "item"}, nil)
	b.bank.EXPECT().ListAccounts(whatever, "item").Return([]domain.BankAccount{{ID: "checking", BrandName: "Itaú"}}, nil)
	b.connections.EXPECT().FindByAccount(whatever, "checking").Return(nil, nil)
	b.ledger.EXPECT().GetAccountByID(whatever, motherID).Return(ptr(mother("")), nil)
	b.ledger.EXPECT().GetAccountByAlias(whatever, "@alfa_of_itau").Return(nil, domain.ErrAccountNotFound)
	b.ledger.EXPECT().CreateAccount(whatever, gomock.Cond(func(in *midaz.CreateAccountInput) bool { return in.Name == "Itaú (Open Finance)" })).
		Return(&domain.MidazAccount{ID: "sub"}, nil)
	b.saves()

	result, err := b.uc.CreateConnection(ctx, existing())
	require.NoError(t, err)
	assert.Equal(t, "Itaú", result.Connection.BankCompe)
	assert.Nil(t, result.Connection.OpeningBalance, "the bank did not inform the balance")
}

// TestOpeningBalance tests that it is what the account had before the imported lines: current - credits + debits.
func TestOpeningBalance(t *testing.T) {
	account := &domain.BankAccount{ID: "acc", Type: "BANK", Balance: ptr(money("18432.55"))}
	updated := &pluggy.PluggyItem{ID: "item", Status: pluggy.ItemStatusUpdated}
	from := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC)

	b := newBench(t)
	b.bank.EXPECT().FetchTransactions(whatever, "acc", from, now, 1, 0).Return(onePage(
		line("1", "147", now), line("2", "1850", now), line("3", "-420.9", now), line("4", "9999", from.AddDate(0, 0, -1)), pending(line("5", "-77", now)),
	), nil)

	at, opening, err := b.uc.openingBalance(ctx, application{Repository: b.bank}, updated, account)
	require.NoError(t, err)
	assert.Equal(t, "16856.45", opening.String())
	assert.Equal(t, from, *at)

	_, _, err = b.uc.openingBalance(ctx, application{Repository: b.bank}, &pluggy.PluggyItem{ID: "item", Status: pluggy.ItemStatusUpdating}, account)
	require.ErrorIs(t, err, domain.ErrConflict, "the lines may be incomplete while the bank is syncing")

	for _, without := range []domain.BankAccount{{ID: "acc", Type: "BANK"}, {ID: "acc", Type: "CREDIT", Balance: account.Balance}} {
		at, opening, err = b.uc.openingBalance(ctx, application{Repository: b.bank}, updated, &without)
		require.NoError(t, err)
		assert.Nil(t, at)
		assert.Nil(t, opening)
	}
}
