package command

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// Bank account data kept in the metadata of the subaccount.
const (
	metadataBankAccountNumber = "bank_account_number"
	metadataBankBranch        = "bank_branch"
)

// companyOwns reports whether the account may be used for the company. Without a company (internal
// caller) every account may.
func companyOwns(companyID string, account *domain.MidazAccount) bool {
	return companyID == "" || metadataString(account.Metadata, midaz.MetadataCompanyID) == companyID
}

// resolveMotherAccount returns the account chosen, or creates one. The bool tells whether it was created.
func (uc *UseCase) resolveMotherAccount(ctx context.Context, input CreateConnectionInput) (*domain.MidazAccount, bool, error) {
	if input.NewMotherAccount != nil {
		mother, err := uc.createMotherAccount(ctx, input.CompanyID, *input.NewMotherAccount)

		return mother, err == nil, err
	}

	mother, err := uc.findMotherAccount(ctx, input)
	if err != nil {
		return nil, false, err
	}

	if !strings.EqualFold(mother.AssetCode, connectionAssetCode) {
		return nil, false, fmt.Errorf("%w: mother account %s uses asset %s; Open Finance subaccounts must use %s",
			domain.ErrInvalidInput, mother.AliasValue(), mother.AssetCode, connectionAssetCode)
	}

	return mother, false, nil
}

func (uc *UseCase) findMotherAccount(ctx context.Context, input CreateConnectionInput) (*domain.MidazAccount, error) {
	ref, find := input.MotherAccountID, uc.MidazRepo.GetAccountByID

	if ref == "" {
		alias, err := domain.NormalizeAlias(input.MotherAccountAlias)
		if err != nil {
			return nil, fmt.Errorf("%w: motherAccountAlias: %v", domain.ErrInvalidInput, err)
		}

		ref, find = alias, uc.MidazRepo.GetAccountByAlias
	}

	mother, err := find(ctx, ref)
	if errors.Is(err, domain.ErrAccountNotFound) || (err == nil && !companyOwns(input.CompanyID, mother)) {
		return nil, fmt.Errorf("%w: mother account %s does not exist in Midaz", domain.ErrNotFound, ref)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to load mother account %s: %w", ref, err)
	}

	if mother.ParentAccountID != nil && *mother.ParentAccountID != "" {
		return nil, fmt.Errorf("%w: account %s is itself a subaccount and cannot be used as mother account", domain.ErrInvalidInput, ref)
	}

	return mother, nil
}

// createMotherAccount creates the account of a CNPJ, which has a single one.
func (uc *UseCase) createMotherAccount(ctx context.Context, companyID string, input NewMotherAccountInput) (*domain.MidazAccount, error) {
	mothers, err := uc.MidazRepo.ListMotherAccounts(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("failed to list mother accounts: %w", err)
	}

	for i := range mothers {
		if metadataString(mothers[i].Metadata, midaz.MetadataDocument) != input.Document {
			continue
		}

		if !companyOwns(companyID, &mothers[i]) {
			return nil, fmt.Errorf("%w: CNPJ %s already has a mother account that is not linked to this company",
				domain.ErrConflict, domain.FormatCNPJ(input.Document))
		}

		return nil, fmt.Errorf("%w: CNPJ %s already has mother account %s; select it instead of creating a new one",
			domain.ErrConflict, domain.FormatCNPJ(input.Document), mothers[i].AliasValue())
	}

	alias := input.Alias
	if alias == "" {
		if alias, err = domain.NormalizeAlias("@" + domain.Slugify(input.Name)); err != nil {
			return nil, fmt.Errorf("%w: cannot build an alias from name %q: %v", domain.ErrInvalidInput, input.Name, err)
		}
	}

	taken, err := uc.findByAlias(ctx, alias)
	if err != nil {
		return nil, err
	}

	if taken != nil {
		return nil, fmt.Errorf("%w: alias %s is already used by another Midaz account; choose another alias or select the existing account",
			domain.ErrConflict, alias)
	}

	metadata := map[string]any{
		midaz.MetadataRole:     midaz.RoleMotherAccount,
		midaz.MetadataDocument: input.Document,
		midaz.MetadataSource:   midaz.SourceName,
	}
	if companyID != "" {
		metadata[midaz.MetadataCompanyID] = companyID
	}

	mother, err := uc.MidazRepo.CreateAccount(ctx, &midaz.CreateAccountInput{
		Name:      input.Name,
		EntityID:  &input.Document,
		AssetCode: connectionAssetCode,
		Alias:     &alias,
		Type:      uc.accountType(),
		Metadata:  metadata,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create mother account %s: %w", alias, err)
	}

	if mother.Alias == nil {
		mother.Alias = &alias
	}

	if mother.Metadata == nil {
		mother.Metadata = metadata
	}

	return mother, nil
}

// createSubAccount creates the Open Finance account under the mother account.
func (uc *UseCase) createSubAccount(ctx context.Context, input CreateConnectionInput, mother *domain.MidazAccount, bankName string, account *domain.BankAccount) (*domain.MidazAccount, error) {
	alias, err := uc.resolveSubAccountAlias(ctx, input, mother, bankName, account)
	if err != nil {
		return nil, err
	}

	metadata := map[string]any{
		midaz.MetadataRole:   midaz.RoleOpenFinanceAccount,
		midaz.MetadataSource: midaz.SourceName,
		"provider":           providerPluggy,
		"pluggy_item_id":     input.ItemID,
		"pluggy_account_id":  input.AccountID,
		"bank_name":          bankName,
	}

	for key, value := range map[string]string{
		midaz.MetadataDocument:    metadataString(mother.Metadata, midaz.MetadataDocument),
		midaz.MetadataCompanyID:   input.CompanyID,
		metadataBankAccountNumber: account.Number,
		metadataBankBranch:        account.BranchCode,
	} {
		if value != "" {
			metadata[key] = value
		}
	}

	subAccount, err := uc.MidazRepo.CreateAccount(ctx, &midaz.CreateAccountInput{
		Name:            subAccountName(bankName, account),
		ParentAccountID: &mother.ID,
		EntityID:        mother.EntityID,
		AssetCode:       mother.AssetCode,
		Alias:           &alias,
		Type:            uc.accountType(),
		Metadata:        metadata,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create Open Finance subaccount %s under %s: %w", alias, mother.AliasValue(), err)
	}

	if subAccount.Alias == nil {
		subAccount.Alias = &alias
	}

	return subAccount, nil
}

// resolveSubAccountAlias returns the alias asked for, or the first free one made of the mother account and the bank.
func (uc *UseCase) resolveSubAccountAlias(ctx context.Context, input CreateConnectionInput, mother *domain.MidazAccount, bankName string, account *domain.BankAccount) (string, error) {
	if input.MidazAccountAlias != "" {
		taken, err := uc.findByAlias(ctx, input.MidazAccountAlias)
		if err != nil {
			return "", err
		}

		if taken != nil {
			return "", fmt.Errorf("%w: alias %s is already used by another Midaz account", domain.ErrConflict, input.MidazAccountAlias)
		}

		return input.MidazAccountAlias, nil
	}

	base := strings.TrimPrefix(mother.AliasValue(), "@")
	if base == "" {
		base = domain.Slugify(mother.Name)
	}

	candidates := []string{"@" + base + "_of_" + domain.Slugify(bankName)}
	if suffix := digitsSuffix(account.Number, 4); suffix != "" {
		candidates = append(candidates, candidates[0]+"_"+suffix)
	}

	for _, candidate := range candidates {
		alias, err := domain.NormalizeAlias(candidate)
		if err != nil {
			return "", fmt.Errorf("%w: cannot build subaccount alias %q: %v", domain.ErrInvalidInput, candidate, err)
		}

		taken, err := uc.findByAlias(ctx, alias)
		if err != nil {
			return "", err
		}

		if taken == nil {
			return alias, nil
		}

		// The provider gives new IDs to the account and to its lines when the bank is connected again, so
		// only the account number tells it is the same one. Its lines would be posted twice.
		if sameBankAccount(taken, account) {
			return "", fmt.Errorf("%w: bank account is already connected as %s", domain.ErrConflict, alias)
		}
	}

	return "", fmt.Errorf("%w: aliases %s are already used in Midaz; send midazAccountAlias to choose one",
		domain.ErrConflict, strings.Join(candidates, ", "))
}

// findByAlias returns nil when the alias is free.
func (uc *UseCase) findByAlias(ctx context.Context, alias string) (*domain.MidazAccount, error) {
	account, err := uc.MidazRepo.GetAccountByAlias(ctx, alias)
	if errors.Is(err, domain.ErrAccountNotFound) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("failed to check alias %s in Midaz: %w", alias, err)
	}

	return account, nil
}

// sameBankAccount tells whether the subaccount was created for this account of the same bank.
func sameBankAccount(subAccount *domain.MidazAccount, account *domain.BankAccount) bool {
	return account.Number != "" &&
		metadataString(subAccount.Metadata, metadataBankAccountNumber) == account.Number &&
		metadataString(subAccount.Metadata, metadataBankBranch) == account.BranchCode
}

func subAccountName(bankName string, account *domain.BankAccount) string {
	parts := []string{bankName}
	if account.BranchCode != "" {
		parts = append(parts, "Ag "+account.BranchCode)
	}

	if account.Number != "" {
		parts = append(parts, "Conta "+account.Number)
	}

	return strings.Join(parts, " - ") + " (Open Finance)"
}

// digitsSuffix returns the last n digits of a text.
func digitsSuffix(s string, n int) string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}

		return -1
	}, s)

	return digits[max(len(digits)-n, 0):]
}
