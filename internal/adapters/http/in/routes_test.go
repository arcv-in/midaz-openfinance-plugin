package in

import (
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	libOpentelemetry "github.com/LerianStudio/lib-commons/v2/commons/opentelemetry"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/checkpoint"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/connection"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres/transaction"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const (
	gatewayToken  = "gateway-token"
	internalToken = "internal-token"
	webhookSecret = "whsec_test"

	companyA = "aaaaaaaa-0000-4000-8000-000000000001"
	companyB = "bbbbbbbb-0000-4000-8000-000000000001"
	cnpj     = "11222333000181"
)

var (
	whatever = gomock.Any()
	errDown  = errors.New("connection refused: password=secret")
	today    = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
)

// server is the app over mocks, with Pluggy configured.
type server struct {
	*testing.T
	app          *fiber.App
	connections  *connection.MockRepository
	checkpoints  *checkpoint.MockRepository
	transactions *transaction.MockRepository
	ledger       *midaz.MockRepository
	bank         *pluggy.MockRepository
	synced       int // how many times a sync was asked to the worker
}

func newServer(t *testing.T, tokens Tokens) *server {
	t.Helper()

	ctrl := gomock.NewController(t)
	s := &server{
		T:           t,
		connections: connection.NewMockRepository(ctrl), checkpoints: checkpoint.NewMockRepository(ctrl), transactions: transaction.NewMockRepository(ctrl),
		ledger: midaz.NewMockRepository(ctrl), bank: pluggy.NewMockRepository(ctrl),
	}
	s.bank.EXPECT().GetName().Return("pluggy").AnyTimes()

	now := func() time.Time { return today }
	commands := &command.UseCase{
		ConnectionRepo: s.connections, CheckpointRepo: s.checkpoints, TransactionRepo: s.transactions, MidazRepo: s.ledger,
		PluggyRepo: s.bank, Provider: s.bank, Options: command.Options{PluggyClientID: "client"}, Now: now,
	}
	queries := &query.UseCase{
		ConnectionRepo: s.connections, CheckpointRepo: s.checkpoints, TransactionRepo: s.transactions, MidazRepo: s.ledger,
		PluggyRepo: s.bank, Provider: s.bank, Now: now,
	}

	logger := &libLog.NoneLogger{}
	telemetry := libOpentelemetry.InitializeTelemetry(&libOpentelemetry.TelemetryConfig{LibraryName: "test", Logger: logger})
	telemetry.EnableTelemetry = true // the middleware works the same without a collector

	s.app = NewRouter(logger, telemetry, tokens, Handlers{
		Accounts:     &AccountHandler{Query: queries},
		Connections:  &ConnectionHandler{Command: commands, Query: queries, SyncNow: func() { s.synced++ }},
		Transactions: &TransactionHandler{Command: commands, Query: queries},
		Syncs:        &SyncHandler{Command: commands, Query: queries},
		Webhooks:     &WebhookHandler{Command: commands, SigningSecrets: []string{webhookSecret}},
		Manifest:     &ManifestHandler{PluginHost: "http://localhost:8085"},
	})

	return s
}

// ready is a server with both tokens.
func ready(t *testing.T) *server {
	t.Helper()

	return newServer(t, Tokens{Internal: internalToken, Gateway: gatewayToken})
}

// send makes a request with these headers and returns the status and the body.
func (s *server) send(method, path, body string, headers map[string]string) (int, string) {
	s.Helper()

	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	for name, value := range headers {
		request.Header.Set(name, value)
	}

	response, err := s.app.Test(request, -1)
	require.NoError(s, err)

	defer response.Body.Close()

	raw, err := io.ReadAll(response.Body)
	require.NoError(s, err)
	assert.NotEmpty(s, response.Header.Get(headerRequestID))
	assert.NotContains(s, string(raw), "password=secret")

	return response.StatusCode, string(raw)
}

func bearer(token, company string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token, headerCompanyID: company, headerCompanyDocument: cnpj}
}

// person makes a request for company A, through the gateway.
func (s *server) person(method, path, body string) (int, string) {
	s.Helper()

	return s.send(method, path, body, bearer(gatewayToken, companyA))
}

// service makes a request as another service.
func (s *server) service(method, path, body string) (int, string) {
	s.Helper()

	return s.send(method, path, body, bearer(internalToken, ""))
}

// refuses tests that each of these requests of a person gets this status, before it reaches anything.
func refuses(t *testing.T, status int, method string, requests map[string]string) {
	t.Helper()

	for path, body := range requests {
		got, answer := ready(t).person(method, path, body)
		assert.Equal(t, status, got, "%s %s: %s", path, body, answer)
	}
}

func connected(company string) *domain.BankConnection {
	return &domain.BankConnection{
		ID: "conn", CompanyID: company, Provider: "pluggy", BankCompe: "Itaú", BankAccountID: "acc", ConsentID: "item-secret", AccessToken: "token-secret",
		MidazAccountAlias: "@sub", MotherAccountAlias: "@mother", ReconciliationEnabled: true, ReconciliationReceivablesAccount: "@receivables", Status: "ACTIVE",
	}
}

func overview() domain.ConnectionOverview {
	return domain.ConnectionOverview{
		ID: "conn", CompanyID: companyA, Provider: "pluggy", BankName: "Itaú", BankAccountID: "acc", MidazAccountAlias: "@sub", ConsentID: "item-secret",
		Status: "ACTIVE", CreatedAt: today,
	}
}

// TestProbes tests the routes that need no token.
func TestProbes(t *testing.T) {
	s := ready(t)

	status, body := s.send("GET", "/health", "", nil)
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"status":"healthy","app":"midaz-plugin-openfinance"}`, body)

	status, body = s.send("GET", "/api/manifest", "", nil)
	assert.Equal(t, 200, status)

	var manifest map[string]any

	require.NoError(t, json.Unmarshal([]byte(body), &manifest))
	assert.Equal(t, "plugin-openfinance", manifest["name"])
	assert.Equal(t, "/openfinance", manifest["route"])
	assert.Equal(t, "http://localhost:8085/remoteEntry.js", manifest["entry"])
	assert.Equal(t, "http://localhost:8085", manifest["host"])
	assert.Equal(t, true, manifest["enabled"])
}

// TestUnknownRoutes tests that who has no token does not learn which routes exist.
func TestUnknownRoutes(t *testing.T) {
	s := ready(t)

	status, _ := s.send("GET", "/v1/nothing", "", nil)
	assert.Equal(t, 401, status)

	status, body := s.service("GET", "/v1/nothing", "")
	assert.Equal(t, 404, status)
	assert.JSONEq(t, `{"error":"Not Found"}`, body)
}

// TestWithoutPluggy tests that its routes do not exist when it is not configured.
func TestWithoutPluggy(t *testing.T) {
	s := ready(t)
	s.app = NewRouter(&libLog.NoneLogger{}, nil, Tokens{Internal: internalToken}, Handlers{
		Accounts: &AccountHandler{}, Transactions: &TransactionHandler{}, Syncs: &SyncHandler{}, Manifest: &ManifestHandler{},
	})

	for path, method := range map[string]string{
		"/webhooks/pluggy": "POST", "/v1/connect-token/pluggy": "POST", "/v1/connections/pluggy": "POST", "/v1/pluggy/items/item/accounts": "GET",
		"/v1/connections/conn/renew": "POST", "/v1/connections/conn/refresh": "POST", "/v1/connections/conn": "DELETE",
	} {
		status, _ := s.service(method, path, "{}")
		assert.Equal(t, 404, status, path)
	}
}
