// Package pluggy talks to the Pluggy aggregator.
package pluggy

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// ItemStatus represents the state of a connected bank item in Pluggy.
type ItemStatus string

const (
	ItemStatusUpdated          ItemStatus = "UPDATED"
	ItemStatusUpdating         ItemStatus = "UPDATING"
	ItemStatusWaitingUserInput ItemStatus = "WAITING_USER_INPUT"
	ItemStatusLoginError       ItemStatus = "LOGIN_ERROR"
	ItemStatusOutdated         ItemStatus = "OUTDATED"
)

// ConnectTokenOptions defines configuration options for launching the Connect Widget.
type ConnectTokenOptions struct {
	WebhookURL       string `json:"webhookUrl,omitempty"`
	ClientUserID     string `json:"clientUserId,omitempty"`
	OAuthRedirectURI string `json:"oauthRedirectUri,omitempty"`
	AvoidDuplicates  bool   `json:"avoidDuplicates,omitempty"`
}

// ConnectTokenRequest payload sent to POST /connect_token.
type ConnectTokenRequest struct {
	ItemID  string               `json:"itemId,omitempty"`
	Options *ConnectTokenOptions `json:"options,omitempty"`
}

// ConnectTokenResponse returned from POST /connect_token.
type ConnectTokenResponse struct {
	AccessToken string `json:"accessToken"`
}

// PluggyItem represents an account aggregation item in Pluggy.
type PluggyItem struct {
	ID              string     `json:"id"`
	ConnectorID     int        `json:"connectorId"`
	Status          ItemStatus `json:"status"`
	ExecutionStatus string     `json:"executionStatus"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	LastUpdatedAt   *time.Time `json:"lastUpdatedAt,omitempty"`
	Error           *ItemError `json:"error,omitempty"`
	ClientUserID    string     `json:"clientUserId,omitempty"`
	Connector       *Connector `json:"connector,omitempty"`
}

// BelongsTo tells whether the item was created by the company. Every item belongs to an internal caller, without company.
func (i *PluggyItem) BelongsTo(companyID string) bool {
	return companyID == "" || i.ClientUserID == companyID
}

// connectorMeuPluggy brings to an application the banks a person connected at Meu Pluggy, whatever they are.
const connectorMeuPluggy = "MeuPluggy"

// Institution returns the bank of an account of the item, or empty.
func (i *PluggyItem) Institution(account *domain.BankAccount) string {
	named := ""
	if i.Connector != nil {
		named = i.Connector.Name
	}
	if named == connectorMeuPluggy {
		return firstFilled(domain.BankNameByCompe(account.CompeCode), account.BrandName, named)
	}
	return firstFilled(named, account.BrandName)
}

// Connector identifies the financial institution behind an item.
type Connector struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ItemError contains error details when an item synchronization fails.
type ItemError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Repository provides an interface for the calls to the Pluggy API v2.
//
//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=pluggy.go -destination=pluggy_mock.go -package=pluggy
type Repository interface {
	// GetName returns "pluggy", the name kept in the connections.
	GetName() string
	// Authenticate returns domain.ErrPluggyCredential when Pluggy does not accept the credential.
	Authenticate(ctx context.Context) error
	// CreateConnectToken generates an accessToken for the client-side Pluggy Connect Widget.
	CreateConnectToken(ctx context.Context, request *ConnectTokenRequest) (*ConnectTokenResponse, error)
	// GetItem returns the item or domain.ErrItemNotFound.
	GetItem(ctx context.Context, itemID string) (*PluggyItem, error)
	// DeleteItem revokes the bank authorization. An item that no longer exists is a success.
	DeleteItem(ctx context.Context, itemID string) error
	// ListAccounts returns the bank accounts of an item.
	ListAccounts(ctx context.Context, itemID string) ([]domain.BankAccount, error)
	// GetConsent returns the latest consent given to an item, or nil when it has none.
	GetConsent(ctx context.Context, itemID string) (*domain.BankConsent, error)
	// ListLoans returns the credit contracts of an item.
	ListLoans(ctx context.Context, itemID string) ([]domain.BankLoan, error)
	// FetchTransactions returns every line of the period as a single page: Pluggy pages by cursor, not by number.
	FetchTransactions(ctx context.Context, accountID string, fromDate, toDate time.Time, page, pageSize int) (*domain.TransactionPage, error)
	// FetchTransactionsByID returns the given lines of an account, as they are now.
	FetchTransactionsByID(ctx context.Context, accountID string, ids []string) ([]domain.BankTransaction, error)
	// FetchAllTransactionsFromLink returns every line behind the link of a webhook, or domain.ErrUntrustedLink.
	FetchAllTransactionsFromLink(ctx context.Context, link string) ([]domain.BankTransaction, error)
}

// Options are the credentials of the Pluggy application.
type Options struct {
	BaseURL      string
	ClientID     string
	ClientSecret string
}

// PluggyClient is the implementation of Repository over HTTP, and also a domain.OpenFinanceProvider.
type PluggyClient struct {
	options    Options
	httpClient *http.Client

	authMu    sync.Mutex // guards the two fields below: requests run concurrently
	apiKey    string
	apiKeyExp time.Time
}

// NewPluggyClient returns a PluggyClient.
func NewPluggyClient(options Options) *PluggyClient {
	return &PluggyClient{options: options, httpClient: &http.Client{Timeout: 30 * time.Second}}
}

// GetName returns the name of the provider.
func (c *PluggyClient) GetName() string {
	return "pluggy"
}

// Authenticate exchanges clientId and clientSecret for an apiKey.
func (c *PluggyClient) Authenticate(ctx context.Context) error {
	c.authMu.Lock()
	defer c.authMu.Unlock()

	if c.apiKey != "" && time.Now().Before(c.apiKeyExp) {
		return nil
	}

	authURL := fmt.Sprintf("%s/auth", c.options.BaseURL)
	payload := map[string]string{
		"clientId":     c.options.ClientID,
		"clientSecret": c.options.ClientSecret,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, authURL, bytes.NewBuffer(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBytes, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusBadRequest {
			return fmt.Errorf("%w: status %d, body: %s", domain.ErrPluggyCredential, resp.StatusCode, string(respBytes))
		}
		return fmt.Errorf("pluggy auth failed: status %d, body: %s", resp.StatusCode, string(respBytes))
	}

	var authResp struct {
		APIKey string `json:"apiKey"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&authResp); err != nil {
		return err
	}

	c.apiKey = authResp.APIKey
	c.apiKeyExp = time.Now().Add(2 * time.Hour) // Pluggy tokens typically valid for 2 hours

	return nil
}

func (c *PluggyClient) currentAPIKey() string {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	return c.apiKey
}

// CreateConnectToken generates an accessToken for the client-side Pluggy Connect Widget.
func (c *PluggyClient) CreateConnectToken(ctx context.Context, reqPayload *ConnectTokenRequest) (*ConnectTokenResponse, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "pluggy.create_connect_token")
	defer span.End()

	if err := c.Authenticate(ctx); err != nil {
		return nil, err
	}

	urlEndpoint := fmt.Sprintf("%s/connect_token", c.options.BaseURL)
	body, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, urlEndpoint, bytes.NewBuffer(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-KEY", c.currentAPIKey())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBytes, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("create connect token failed: status %d, body: %s", resp.StatusCode, string(respBytes))
	}

	var tokenResp ConnectTokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		return nil, err
	}

	return &tokenResp, nil
}

// GetItem retrieves item details and current execution status from Pluggy.
func (c *PluggyClient) GetItem(ctx context.Context, itemID string) (*PluggyItem, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "pluggy.get_item")
	defer span.End()

	if err := c.Authenticate(ctx); err != nil {
		return nil, err
	}

	reqURL := fmt.Sprintf("%s/items/%s", c.options.BaseURL, url.PathEscape(itemID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-API-KEY", c.currentAPIKey())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadRequest { // 400: not an id of Pluggy
		return nil, fmt.Errorf("%w: status %d", domain.ErrItemNotFound, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("pluggy get item failed: status %d", resp.StatusCode)
	}

	var item PluggyItem
	if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
		return nil, err
	}

	return &item, nil
}

// DeleteItem revokes and deletes an Item connection in Pluggy.
func (c *PluggyClient) DeleteItem(ctx context.Context, itemID string) error {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "pluggy.delete_item")
	defer span.End()

	if err := c.Authenticate(ctx); err != nil {
		return err
	}

	reqURL := fmt.Sprintf("%s/items/%s", c.options.BaseURL, url.PathEscape(itemID))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, reqURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-KEY", c.currentAPIKey())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound: // 404: already deleted
		return nil
	default:
		return fmt.Errorf("pluggy delete item failed: status %d", resp.StatusCode)
	}
}

// ListAccounts retrieves bank accounts linked to a connection (Item ID).
func (c *PluggyClient) ListAccounts(ctx context.Context, connectionID string) ([]domain.BankAccount, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "pluggy.list_accounts")
	defer span.End()

	if err := c.Authenticate(ctx); err != nil {
		return nil, err
	}

	reqURL := fmt.Sprintf("%s/accounts?itemId=%s", c.options.BaseURL, url.QueryEscape(connectionID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-API-KEY", c.currentAPIKey())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("pluggy accounts fetch failed: status %d", resp.StatusCode)
	}

	var pluggyAccounts struct {
		Results []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Number   string `json:"number"`
			Agency   string `json:"agency"`
			Type     string `json:"type"`
			Currency string `json:"currencyCode"`

			Balance  *decimal.Decimal `json:"balance"`
			BankData struct {
				Name string `json:"name"`
			} `json:"connector"`
			Details struct {
				TransferNumber string `json:"transferNumber"` // compe/branch/account
			} `json:"bankData"`
		} `json:"results"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&pluggyAccounts); err != nil {
		return nil, err
	}

	accounts := make([]domain.BankAccount, 0, len(pluggyAccounts.Results))
	for _, acc := range pluggyAccounts.Results {
		compe, _, _ := strings.Cut(acc.Details.TransferNumber, "/")
		accounts = append(accounts, domain.BankAccount{
			ID:         acc.ID,
			BrandName:  acc.BankData.Name,
			CompeCode:  compe,
			BranchCode: acc.Agency,
			Number:     acc.Number,
			Type:       acc.Type,
			Currency:   acc.Currency,
			Balance:    acc.Balance,
		})
	}

	return accounts, nil
}

// GetConsent returns the latest consent given to an item (GET /consents), or nil when it has none.
func (c *PluggyClient) GetConsent(ctx context.Context, itemID string) (*domain.BankConsent, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "pluggy.get_consent")
	defer span.End()

	if err := c.Authenticate(ctx); err != nil {
		return nil, err
	}

	reqURL := fmt.Sprintf("%s/consents?itemId=%s", c.options.BaseURL, url.QueryEscape(itemID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-API-KEY", c.currentAPIKey())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("pluggy consents fetch failed: status %d", resp.StatusCode)
	}

	var page struct {
		Results []struct {
			Products    []string   `json:"products"`
			Permissions []string   `json:"openFinancePermissionsGranted"`
			CreatedAt   time.Time  `json:"createdAt"`
			ExpiresAt   *time.Time `json:"expiresAt"`
			RevokedAt   *time.Time `json:"revokedAt"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return nil, err
	}

	var latest *domain.BankConsent
	for _, r := range page.Results {
		if latest != nil && !r.CreatedAt.After(latest.CreatedAt) {
			continue
		}
		permissions := r.Permissions
		if len(permissions) == 0 { // connectors outside Open Finance only inform the products
			permissions = r.Products
		}
		latest = &domain.BankConsent{
			Permissions: permissions,
			CreatedAt:   r.CreatedAt,
			ExpiresAt:   r.ExpiresAt,
			RevokedAt:   r.RevokedAt,
		}
	}
	return latest, nil
}

// RawPluggyTransaction is the wire representation of a transaction in Pluggy API v2.
type RawPluggyTransaction struct {
	ID          string         `json:"id"`
	Description string         `json:"description"`
	Amount      float64        `json:"amount"`
	Type        string         `json:"type"` // "DEBIT" or "CREDIT"
	Date        string         `json:"date"`
	Status      string         `json:"status"` // PENDING until the bank settles it, then POSTED
	Currency    string         `json:"currencyCode"`
	PaymentData RawPaymentData `json:"paymentData"`
	Operation   string         `json:"operationType"` // PIX, TED, BOLETO, CARTAO...
	Merchant    struct {
		Name         string `json:"name"`
		BusinessName string `json:"businessName"`
	} `json:"merchant"`
}

// RawPaymentData identifies the parties of a transfer. Pluggy omits what the bank does not inform.
type RawPaymentData struct {
	PaymentMethod string `json:"paymentMethod"`
	Receiver      struct {
		Name string `json:"name"`
	} `json:"receiver"`
	Payer struct {
		Name           string `json:"name"`
		DocumentNumber struct {
			Value string `json:"value"` // formatted CPF or CNPJ
		} `json:"documentNumber"`
	} `json:"payer"`
}

// CursorPageResponse is the wire structure of GET /v2/transactions.
type CursorPageResponse struct {
	Results []RawPluggyTransaction `json:"results"`
	Next    *string                `json:"next"`
}

// FetchTransactions retrieves every transaction of the period from the Pluggy API v2. Pluggy pages by
// cursor, not by number, so all pages are followed here and returned as a single one.
func (c *PluggyClient) FetchTransactions(ctx context.Context, accountID string, fromDate, toDate time.Time, page, pageSize int) (*domain.TransactionPage, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "pluggy.fetch_transactions")
	defer span.End()

	if err := c.Authenticate(ctx); err != nil {
		return nil, err
	}

	u, err := url.Parse(fmt.Sprintf("%s/v2/transactions", c.options.BaseURL))
	if err != nil {
		return nil, err
	}

	q := u.Query()
	q.Set("accountId", accountID)
	if !fromDate.IsZero() {
		q.Set("dateFrom", fromDate.Format("2006-01-02"))
	}
	if !toDate.IsZero() {
		q.Set("dateTo", toDate.Format("2006-01-02"))
	}
	u.RawQuery = q.Encode()

	txs := []domain.BankTransaction{}
	reqURL := u.String()
	seen := map[string]bool{}
	for {
		if seen[reqURL] {
			return nil, fmt.Errorf("pluggy: transactions cursor of account %s repeats", accountID)
		}
		seen[reqURL] = true

		pageTxs, next, err := c.fetchTransactionsURL(ctx, accountID, reqURL)
		if err != nil {
			return nil, err
		}
		txs = append(txs, pageTxs...)
		if next == "" {
			break
		}
		if reqURL, err = c.transactionsLinkURL(next); err != nil {
			return nil, err
		}
	}

	oldestFirst(txs)

	return &domain.TransactionPage{
		Transactions: txs,
		CurrentPage:  1,
		TotalPages:   1,
		TotalRecords: len(txs),
	}, nil
}

// idsPerRequest keeps the URL of FetchTransactionsByID short. Pluggy accepts up to 500.
const idsPerRequest = 100

// FetchTransactionsByID retrieves the given transactions of an account, as they are now.
func (c *PluggyClient) FetchTransactionsByID(ctx context.Context, accountID string, ids []string) ([]domain.BankTransaction, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "pluggy.fetch_transactions_by_id")
	defer span.End()

	var txs []domain.BankTransaction
	for chunk := range slices.Chunk(ids, idsPerRequest) {
		query := url.Values{"accountId": {accountID}, "ids": {strings.Join(chunk, ",")}}
		found, err := c.FetchAllTransactionsFromLink(ctx, "?"+query.Encode())
		if err != nil {
			return nil, err
		}
		txs = append(txs, found...)
	}

	oldestFirst(txs)

	return txs, nil
}

// oldestFirst puts the lines in the order they happened. Pluggy answers the newest first, and the ledger refuses a debit
// above the balance, so a debit must not be posted before the credits that paid for it. Credits go first at the same time.
func oldestFirst(txs []domain.BankTransaction) {
	slices.SortStableFunc(txs, func(a, b domain.BankTransaction) int {
		return cmp.Or(a.BookingDateTime.Compare(b.BookingDateTime), cmp.Compare(a.CreditDebitType, b.CreditDebitType))
	})
}

// FetchTransactionsFromLink fetches transactions from a relative or absolute URL (such as createdTransactionsLink).
func (c *PluggyClient) FetchTransactionsFromLink(ctx context.Context, link string) ([]domain.BankTransaction, *string, error) {
	if err := c.Authenticate(ctx); err != nil {
		return nil, nil, err
	}

	fetchURL, err := c.transactionsLinkURL(link)
	if err != nil {
		return nil, nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fetchURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("X-API-KEY", c.currentAPIKey())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBytes, _ := io.ReadAll(resp.Body)
		return nil, nil, fmt.Errorf("fetch transactions failed: status %d, body: %s", resp.StatusCode, string(respBytes))
	}

	var pageResp CursorPageResponse
	if err := json.NewDecoder(resp.Body).Decode(&pageResp); err != nil {
		return nil, nil, err
	}

	txs := make([]domain.BankTransaction, 0, len(pageResp.Results))
	for _, raw := range pageResp.Results {
		tx, err := mapRawTransaction(raw, "")
		if err != nil {
			return nil, nil, err
		}
		txs = append(txs, tx)
	}

	return txs, pageResp.Next, nil
}

// FetchAllTransactionsFromLink exhaustively pages a cursor link until all records are collected.
func (c *PluggyClient) FetchAllTransactionsFromLink(ctx context.Context, link string) ([]domain.BankTransaction, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "pluggy.fetch_transactions_from_link")
	defer span.End()

	var allTxs []domain.BankTransaction
	currentLink := link

	for currentLink != "" {
		txs, next, err := c.FetchTransactionsFromLink(ctx, currentLink)
		if err != nil {
			return nil, err
		}
		allTxs = append(allTxs, txs...)

		if next == nil || *next == "" {
			break
		}
		currentLink = *next
	}

	oldestFirst(allTxs)

	return allTxs, nil
}

func (c *PluggyClient) fetchTransactionsURL(ctx context.Context, accountID, reqURL string) ([]domain.BankTransaction, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("X-API-KEY", c.currentAPIKey())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("pluggy v2 transactions fetch failed: status %d", resp.StatusCode)
	}

	var pageResp CursorPageResponse
	if err := json.NewDecoder(resp.Body).Decode(&pageResp); err != nil {
		return nil, "", err
	}

	txs := make([]domain.BankTransaction, 0, len(pageResp.Results))
	for _, raw := range pageResp.Results {
		tx, err := mapRawTransaction(raw, accountID)
		if err != nil {
			return nil, "", err
		}
		txs = append(txs, tx)
	}

	next := ""
	if pageResp.Next != nil {
		next = *pageResp.Next
	}
	return txs, next, nil
}

// transactionsLinkURL resolves a transactions link or page cursor, which may be absolute, a path or
// only a query string. It comes from a payload: never send the API key anywhere other than the
// configured Pluggy API host.
func (c *PluggyClient) transactionsLinkURL(link string) (string, error) {
	resolved := fmt.Sprintf("%s/v2/transactions%s", c.options.BaseURL, link)
	if strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "https://") {
		resolved = link
	} else if strings.HasPrefix(link, "/") {
		resolved = c.options.BaseURL + link
	}
	return resolved, c.ensurePluggyURL(resolved)
}

func mapRawTransaction(raw RawPluggyTransaction, defaultAccountID string) (domain.BankTransaction, error) {
	amountDec := decimal.NewFromFloat(raw.Amount).Abs()

	creditDebit := domain.CreditDebitCredit
	if raw.Type == "DEBIT" || raw.Amount < 0 {
		creditDebit = domain.CreditDebitDebit
	}

	dt, parseErr := time.Parse(time.RFC3339, raw.Date)
	if parseErr != nil {
		var fallbackErr error
		dt, fallbackErr = time.Parse("2006-01-02", raw.Date)
		if fallbackErr != nil {
			return domain.BankTransaction{}, fmt.Errorf("pluggy: invalid date %q for transaction %s: %w", raw.Date, raw.ID, parseErr)
		}
	}

	payer, counterparty := "", ""
	if creditDebit == domain.CreditDebitCredit { // on a debit the payer is the account holder
		payer = domain.CompanyDocument(raw.PaymentData.Payer.DocumentNumber.Value)
		counterparty = firstFilled(raw.PaymentData.Payer.Name)
	} else {
		counterparty = firstFilled(raw.PaymentData.Receiver.Name, raw.Merchant.Name, raw.Merchant.BusinessName)
	}

	return domain.BankTransaction{
		ID:               raw.ID,
		AccountID:        defaultAccountID,
		Amount:           amountDec,
		CreditDebitType:  creditDebit,
		Description:      raw.Description,
		PayerDocument:    payer,
		PaymentType:      firstFilled(raw.PaymentData.PaymentMethod, raw.Operation),
		CounterpartyName: counterparty,
		Currency:         raw.Currency,
		TransactionDate:  dt,
		BookingDateTime:  dt,
		Pending:          raw.Status == "PENDING",
	}, nil
}

// firstFilled returns the first value that is not blank, trimmed.
func firstFilled(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// ensurePluggyURL rejects any URL whose scheme or host differs from PLUGGY_BASE_URL.
func (c *PluggyClient) ensurePluggyURL(raw string) error {
	base, err := url.Parse(c.options.BaseURL)
	if err != nil || base.Host == "" {
		return fmt.Errorf("pluggy: invalid PLUGGY_BASE_URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: invalid URL", domain.ErrUntrustedLink)
	}
	if !strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host) || u.User != nil {
		return fmt.Errorf("%w: only %s is accepted", domain.ErrUntrustedLink, base.Host)
	}
	return nil
}
