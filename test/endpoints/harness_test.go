// Package endpoints calls every route of the plugin through the real handlers, services and repository, on the Postgres in
// TEST_DATABASE_URL. Only what is outside the plugin is faked, over HTTP: Midaz and Pluggy.
package endpoints

import (
	"bytes"
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	httpIn "github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/in"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

const (
	internalToken = "internal-token-internal-token-inter"
	gatewayToken  = "gateway-token-gateway-token-gateway"
	webhookSecret = "whsec_test"
)

// outside plays Midaz and Pluggy.
type outside struct {
	mu       sync.Mutex
	accounts map[string]map[string]any // Midaz accounts by id
	items    map[string]string         // company by Pluggy item; the item's only bank account has the id "acc-"+item
	apps     map[string]string         // secret by client ID of the Pluggy applications
	owned    map[string]string         // client ID by Pluggy item, for the items that are not of "client"
	numbers  map[string]string         // account number by Pluggy item, for the ones that are not the id of the item
	lines    []map[string]any          // of every bank account
	down     bool                      // Midaz answers 503
	strict   bool                      // Midaz refuses a debit above the balance, as the real one always does

	operations map[string][]map[string]any // Midaz operations by account id
}

// balance adds up the operations of a Midaz account.
func (o *outside) balance(account string) decimal.Decimal {
	total := decimal.Zero
	for _, op := range o.operations[account] {
		value := decimal.RequireFromString(fmt.Sprint(op["amount"].(map[string]any)["value"]))
		if op["type"] == "DEBIT" {
			value = value.Neg()
		}
		total = total.Add(value)
	}
	return total
}

// post keeps the legs of a transaction as operations, like Midaz does. It returns "" for a refused one.
func (o *outside) post(r *http.Request) string {
	type leg struct {
		AccountAlias string         `json:"accountAlias"`
		Amount       map[string]any `json:"amount"`
		Metadata     map[string]any `json:"metadata"`
	}
	var tx struct {
		Description     string    `json:"description"`
		TransactionDate time.Time `json:"transactionDate"`
		Send            struct {
			Source struct {
				From []leg `json:"from"`
			} `json:"source"`
			Distribute struct {
				To []leg `json:"to"`
			} `json:"distribute"`
		} `json:"send"`
	}
	_ = json.NewDecoder(r.Body).Decode(&tx)
	for _, l := range tx.Send.Source.From {
		for account, a := range o.accounts {
			if o.strict && a["alias"] == l.AccountAlias && o.balance(account).LessThan(decimal.RequireFromString(fmt.Sprint(l.Amount["value"]))) {
				return ""
			}
		}
	}
	id := uuid.NewString()
	for kind, legs := range map[string][]leg{"DEBIT": tx.Send.Source.From, "CREDIT": tx.Send.Distribute.To} {
		for _, l := range legs {
			for account, a := range o.accounts {
				if a["alias"] == l.AccountAlias {
					o.operations[account] = append(o.operations[account], map[string]any{"id": uuid.NewString(), "transactionId": id, "type": kind,
						"description": tx.Description, "amount": l.Amount, "createdAt": tx.TransactionDate, "metadata": l.Metadata})
				}
			}
		}
	}
	return id
}

func (o *outside) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	answer := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	_, ledger, isMidaz := strings.Cut(r.URL.Path, "/ledgers/")
	if !isMidaz {
		itemID := strings.TrimPrefix(r.URL.Path, "/items/")
		company, known := o.items[itemID]
		app := r.Header.Get("X-API-KEY")
		sees := func(item string) bool { return app == cmp.Or(o.owned[item], "client") }
		number := func(item string) string { return cmp.Or(o.numbers[item], item) }
		connector := "Banco Teste"
		if app != "client" { // what a person connected at Meu Pluggy
			connector = "MeuPluggy"
		}
		switch {
		case r.URL.Path == "/auth":
			var sent struct{ ClientID, ClientSecret string }
			_ = json.NewDecoder(r.Body).Decode(&sent)
			if secret, exists := o.apps[sent.ClientID]; !exists || secret != sent.ClientSecret {
				answer(401, map[string]any{"codeDescription": "CLIENT_KEYS_UNAUTHORIZED"})
				return
			}
			answer(200, map[string]any{"apiKey": sent.ClientID})
		case o.apps[app] == "":
			answer(403, map[string]any{})
		case r.URL.Path == "/connect_token":
			answer(200, map[string]any{"accessToken": strings.Replace("token-"+app, "token-client", "token", 1)})
		case r.URL.Path == "/accounts":
			item := r.URL.Query().Get("itemId")
			if !sees(item) {
				answer(404, map[string]any{})
				return
			}
			answer(200, map[string]any{"results": []any{map[string]any{"id": "acc-" + item, "name": "Conta", "number": number(item), "bankData": map[string]any{"transferNumber": "341/1/" + number(item)}, "agency": "1", "type": "BANK", "currencyCode": "BRL", "balance": 1000}}})
		case r.URL.Path == "/loans":
			answer(200, map[string]any{"page": 1, "totalPages": 1, "results": []any{map[string]any{"id": "loan-" + r.URL.Query().Get("itemId"), "productName": "Giro", "kind": "LOAN", "contractAmount": 1000}}})
		case r.URL.Path == "/v2/transactions" && !sees(strings.TrimPrefix(r.URL.Query().Get("accountId"), "acc-")):
			answer(404, map[string]any{})
		case r.URL.Path == "/v2/transactions":
			answer(200, map[string]any{"results": o.lines})
		case !known || !sees(itemID):
			answer(404, map[string]any{})
		case r.Method == "DELETE":
			answer(200, map[string]any{"count": 1})
		default:
			answer(200, map[string]any{"id": itemID, "status": "UPDATED", "clientUserId": company, "connector": map[string]any{"id": 1, "name": connector}})
		}
		return
	}
	if o.down {
		answer(503, map[string]any{"message": "down"})
		return
	}
	parts := strings.Split(ledger, "/")[1:]
	wanted := parts[len(parts)-1]
	switch {
	case parts[0] == "transactions":
		id := o.post(r)
		if id == "" {
			answer(422, map[string]any{"code": "0018", "message": "insufficient funds"})
			return
		}
		answer(201, map[string]any{"id": id})
	case wanted == "operations":
		answer(200, map[string]any{"items": o.operations[parts[1]]})
	case r.Method == "POST":
		var account map[string]any
		_ = json.NewDecoder(r.Body).Decode(&account)
		account["id"] = uuid.NewString()
		o.accounts[account["id"].(string)] = account
		answer(201, account)
	case len(parts) == 1:
		found := []any{}
		for _, account := range o.accounts {
			found = append(found, account)
		}
		answer(200, map[string]any{"items": found})
	default:
		for id, account := range o.accounts {
			if id == wanted || account["alias"] == wanted {
				answer(200, account)
				return
			}
		}
		answer(404, map[string]any{})
	}
}

func (o *outside) setDown(down bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.down = down
}

type env struct {
	*outside
	t      *testing.T
	app    *fiber.App
	db     *sql.DB
	called map[string]bool   // "METHOD pattern" of the routes reached
	cnpjs  map[string]string // by company
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	// A database for each test: the migrations look for their types in every schema of the database.
	name := "t" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec("CREATE DATABASE " + name)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		admin.Close()
	})
	address, err := url.Parse(dsn)
	require.NoError(t, err)
	address.Path = "/" + name
	db, err := postgres.ConnectPostgres(address.String())
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, postgres.NewMigrator(db, &libLog.NoneLogger{}).MigrateUp(t.Context()))

	world := &outside{accounts: map[string]map[string]any{}, items: map[string]string{}, apps: map[string]string{"client": "secret"}, owned: map[string]string{}, numbers: map[string]string{},
		operations: map[string][]map[string]any{}}
	server := httptest.NewServer(world)
	t.Cleanup(server.Close)

	cfg := &bootstrap.Config{
		Provider: "pluggy", PluggyBaseURL: server.URL, PluggyClientID: "client", PluggyClientSecret: "secret", PluggyWebhookSecret: webhookSecret,
		PluggyCredentialsKey: strings.Repeat("0a", 32),
	}

	// From here on, the same wiring as InitServers, without the background worker.
	banks, err := bootstrap.NewBanks(cfg)
	require.NoError(t, err)
	useCases := bootstrap.NewUseCases(db, midaz.NewClient(midaz.Options{
		OnboardingURL: server.URL, TransactionURL: server.URL, OrganizationID: uuid.NewString(), LedgerID: uuid.NewString(), Provider: cfg.Provider,
	}), banks, command.Options{PluggyClientID: cfg.PluggyClientID})
	app := bootstrap.NewApp(useCases, bootstrap.AppOptions{
		Tokens: httpIn.Tokens{Internal: internalToken, Gateway: gatewayToken}, WebhookSecrets: cfg.PluggyWebhookSecrets(),
	}, &libLog.NoneLogger{}, nil)
	return &env{outside: world, t: t, app: app, db: db, called: map[string]bool{}, cnpjs: map[string]string{}}
}

type request struct {
	method, path, body string
	company            string // acts for it, through the gateway; empty is an internal service
	headers            map[string]string
}

func (e *env) send(r request) (int, string) {
	e.t.Helper()
	req := httptest.NewRequest(r.method, r.path, bytes.NewBufferString(r.body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+internalToken)
	if r.company != "" {
		req.Header.Set("Authorization", "Bearer "+gatewayToken)
		req.Header.Set("X-Arcv-Company-Id", r.company)
		req.Header.Set("X-Arcv-Role", "owner")
		req.Header.Set("X-Arcv-Company-Document", e.cnpjs[r.company])
	}
	for name, value := range r.headers {
		req.Header.Set(name, value)
	}
	resp, err := e.app.Test(req, int(20*time.Second/time.Millisecond))
	require.NoError(e.t, err, "%s %s", r.method, r.path)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(e.t, err)
	return resp.StatusCode, string(body)
}

// call requires the status and decodes the answer. pattern is the route as registered.
func (e *env) call(company, method, path, body string, want int) any {
	e.t.Helper()
	return e.with(request{method: method, path: path, body: body, company: company}, want)
}

func (e *env) with(r request, want int) any {
	e.t.Helper()
	status, body := e.send(r)
	require.Equal(e.t, want, status, "%s %s %s: %s", r.method, r.path, r.body, body)
	if status < 300 {
		e.called[r.method+" "+e.pattern(r.method, r.path)] = true
	}
	var out any
	_ = json.Unmarshal([]byte(body), &out)
	return out
}

// pattern finds the registered route a path belongs to.
func (e *env) pattern(method, path string) string {
	path, _, _ = strings.Cut(path, "?")
	parts := strings.Split(strings.TrimSuffix(path, "/"), "/")
	for _, route := range e.routes() {
		itsMethod, pattern, _ := strings.Cut(route, " ")
		itsParts := strings.Split(pattern, "/")
		if itsMethod != method || len(itsParts) != len(parts) {
			continue
		}
		same := true
		for i := range parts {
			same = same && (itsParts[i] == parts[i] || strings.HasPrefix(itsParts[i], ":"))
		}
		if same {
			return pattern
		}
	}
	e.t.Fatalf("no route for %s %s", method, path)
	return ""
}

// routes lists what the plugin answers to, fixed paths before the ones with parameters.
func (e *env) routes() []string {
	var fixed, open []string
	for _, r := range e.app.GetRoutes(true) {
		if r.Method == http.MethodHead {
			continue
		}
		route := r.Method + " " + strings.TrimSuffix(r.Path, "/")
		if strings.Contains(route, ":") {
			open = append(open, route)
		} else {
			fixed = append(fixed, route)
		}
	}
	return append(fixed, open...)
}

func field(m any, name string) string {
	value, _ := m.(map[string]any)[name].(string)
	return value
}

// signed is the header Pluggy sends with a webhook.
func signed(body string) map[string]string {
	at := fmt.Sprint(time.Now().Unix())
	mac := hmac.New(sha256.New, []byte(webhookSecret))
	mac.Write([]byte(at + "." + body))
	return map[string]string{pluggy.SignatureHeader: "t=" + at + ",v1=" + hex.EncodeToString(mac.Sum(nil))}
}

func quoted(format string, args ...any) string { return fmt.Sprintf(format, args...) }
