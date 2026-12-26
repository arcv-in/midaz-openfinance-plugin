package query

import (
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestGetAccounts tests that the bank is asked once for each authorization, and that the accounts are still listed when it is
// down: a balance nobody knows must not become zero.
func TestGetAccounts(t *testing.T) {
	first := overview("a", "one", "ACTIVE")
	first.MotherAccountAlias, first.ReconciliationEnabled, first.LastSyncAt, first.LastSyncStatus = "@mother", true, &now, "SUCCESS"

	direct := overview("e", "five", "ACTIVE")
	direct.Provider = "openfinance"

	b := newBench(t)
	b.connections.EXPECT().FindOverviews(whatever, companyA).Return([]domain.ConnectionOverview{
		first, overview("b", "one", "ACTIVE"), overview("c", "down", "LOGIN_ERROR"), overview("d", "over", domain.ConnectionClosed), direct, overview("f", "", "ACTIVE"),
	}, nil)
	b.bank.EXPECT().ListAccounts(whatever, "one").Return([]domain.BankAccount{{ID: "acc-a", BranchCode: "0101", Number: "123-4", Type: "BANK", Balance: ptr(money("9.5"))}}, nil)
	b.bank.EXPECT().ListAccounts(whatever, "down").Return(nil, errDown)

	accounts, err := b.uc.GetAccounts(ctx, companyA)
	require.NoError(t, err)
	require.Len(t, accounts, 6)
	assert.Equal(t, AccountView{
		ID: "acc-a", ConnectionID: "a", Provider: "pluggy", InstitutionName: "Sicredi", BranchCode: "0101", Number: "123-4", Type: "BANK", Balance: ptr(money("9.5")),
		MidazAccountAlias: "@a", MotherAccountAlias: "@mother", ReconciliationEnabled: true, Status: "ACTIVE", LastSyncAt: &now, LastSyncStatus: "SUCCESS",
	}, accounts[0])

	for _, a := range accounts[1:] {
		assert.Nil(t, a.Balance, a.ID)
		assert.Equal(t, "Sicredi", a.InstitutionName)
	}
}

// TestGetConsents tests that the accounts of one authorization are one consent, and what the bank says about it now.
func TestGetConsents(t *testing.T) {
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	given := now.AddDate(0, -1, 0)

	b := newBench(t)
	b.connections.EXPECT().FindOverviews(whatever, "").Return([]domain.ConnectionOverview{
		overview("a", "live", "UPDATED"), overview("b", "live", "ACTIVE"), overview("c", "expired", "UPDATING"), overview("d", "revoked", "ACTIVE"),
		overview("e", "down", "LOGIN_ERROR"), overview("f", "none", "ACTIVE"), overview("g", "", "CLOSED"), overview("h", "", "CLOSED"),
	}, nil)
	b.bank.EXPECT().GetConsent(whatever, "live").Return(&domain.BankConsent{Permissions: []string{"ACCOUNTS_ALL"}, CreatedAt: given, ExpiresAt: &future}, nil)
	b.bank.EXPECT().GetConsent(whatever, "expired").Return(&domain.BankConsent{CreatedAt: given, ExpiresAt: &past}, nil)
	b.bank.EXPECT().GetConsent(whatever, "revoked").Return(&domain.BankConsent{CreatedAt: given, ExpiresAt: &past, RevokedAt: &past}, nil)
	b.bank.EXPECT().GetConsent(whatever, "down").Return(nil, errDown)
	b.bank.EXPECT().GetConsent(whatever, "none").Return(nil, nil)

	view := func(id, status string, created time.Time, expires *time.Time, accounts ...string) ConsentView {
		return ConsentView{ID: id, Institution: "Sicredi", Provider: "pluggy", Status: status, Permissions: []string{}, CreatedAt: created, ExpiresAt: expires, AccountIDs: accounts}
	}
	live := view("a", "ACTIVE", given, &future, "acc-a", "acc-b")
	live.Permissions = []string{"ACCOUNTS_ALL"}

	consents, err := b.uc.GetConsents(ctx, "")
	require.NoError(t, err)
	assert.Equal(t, []ConsentView{
		live, view("c", "EXPIRED", given, &past, "acc-c"), view("d", "REVOKED", given, &past, "acc-d"), view("e", "LOGIN_ERROR", now, nil, "acc-e"),
		view("f", "ACTIVE", now, nil, "acc-f"), view("g", "CLOSED", now, nil, "acc-g"), view("h", "CLOSED", now, nil, "acc-h"),
	}, consents)
}

// TestGetLoans tests the contracts of every company, and how many authorizations did not answer.
func TestGetLoans(t *testing.T) {
	other := overview("b", "two", "ACTIVE")
	other.CompanyID, other.BankName = companyB, "Itaú"

	b := newBench(t)
	b.connections.EXPECT().FindOverviews(whatever, "").Return([]domain.ConnectionOverview{overview("a", "one", "ACTIVE"), other, overview("c", "down", "ACTIVE")}, nil)
	b.bank.EXPECT().ListLoans(whatever, "one").Return(nil, nil)
	b.bank.EXPECT().ListLoans(whatever, "two").Return([]domain.BankLoan{{ID: "ipoc"}}, nil)
	b.bank.EXPECT().ListLoans(whatever, "down").Return(nil, errDown)

	loans, failed, err := b.uc.GetLoans(ctx, "")
	require.NoError(t, err)
	assert.Equal(t, 1, failed)
	assert.Equal(t, []LoanView{{CompanyID: companyB, BankLoan: domain.BankLoan{ID: "ipoc", Bank: "Itaú"}}}, loans)
}

// TestProviderThatCanNotDescribe tests the direct Open Finance provider, which only brings lines: what is stored is still listed.
func TestProviderThatCanNotDescribe(t *testing.T) {
	b := newBench(t)
	b.uc.Provider = domain.NewMockOpenFinanceProvider(gomock.NewController(t))
	b.connections.EXPECT().FindOverviews(whatever, "").Return([]domain.ConnectionOverview{overview("a", "one", "ACTIVE")}, nil).Times(3)

	accounts, err := b.uc.GetAccounts(ctx, "")
	require.NoError(t, err)
	assert.Len(t, accounts, 1)

	consents, err := b.uc.GetConsents(ctx, "")
	require.NoError(t, err)
	assert.Len(t, consents, 1)

	loans, failed, err := b.uc.GetLoans(ctx, "")
	require.NoError(t, err)
	assert.Equal(t, []LoanView{}, loans)
	assert.Zero(t, failed)
}

// TestOverviewFailures tests that the database being down does not look like nothing being connected.
func TestOverviewFailures(t *testing.T) {
	b := newBench(t)
	b.connections.EXPECT().FindOverviews(whatever, "").Return(nil, errDown).Times(4)

	_, err := b.uc.GetAccounts(ctx, "")
	require.ErrorIs(t, err, errDown)

	_, err = b.uc.GetConsents(ctx, "")
	require.ErrorIs(t, err, errDown)

	_, _, err = b.uc.GetLoans(ctx, "")
	require.ErrorIs(t, err, errDown)

	_, err = b.uc.GetStatement(ctx, domain.StatementFilter{})
	require.ErrorIs(t, err, errDown)
}
