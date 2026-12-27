package bootstrap

import (
	"strings"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/stretchr/testify/assert"
)

func TestConfig_PostgreSQLDSN_DiscreteParams(t *testing.T) {
	cfg := &Config{
		DBHost:     "db.internal",
		DBPort:     "5432",
		DBUser:     "midaz_user",
		DBPassword: "secret_password",
		DBName:     "openfinance_db",
		DBSSLMode:  "disable",
	}

	assert.False(t, cfg.IsExternalDatabase())
	expectedDSN := "host=db.internal port=5432 user=midaz_user password=secret_password dbname=openfinance_db sslmode=disable"
	assert.Equal(t, expectedDSN, cfg.PostgreSQLDSN())
}

func TestConfig_PostgreSQLDSN_DatabaseURLPriority(t *testing.T) {
	url := "postgres://midaz_user:secret_password@aws-rds.amazonaws.com:5432/custom_db?sslmode=require"
	cfg := &Config{
		DatabaseURL: url,
		DBHost:      "localhost", // Should be ignored because DatabaseURL has priority
	}

	assert.True(t, cfg.IsExternalDatabase())
	assert.Equal(t, url, cfg.PostgreSQLDSN())
}

func TestConfig_PostgreSQLDSN_DBURIFallback(t *testing.T) {
	uri := "postgresql://neon_user:neon_pass@neon.tech/neondb?sslmode=require"
	cfg := &Config{
		DBURI:  uri,
		DBHost: "localhost",
	}

	assert.True(t, cfg.IsExternalDatabase())
	assert.Equal(t, uri, cfg.PostgreSQLDSN())
}

func TestConfig_Validate(t *testing.T) {
	valid := func() Config {
		return Config{
			DBPassword:          "db-pass",
			InternalAPIToken:    "internal-token-0123456789abcdef0123",
			Provider:            "pluggy",
			PluggyWebhookSecret: "whsec_abc",
		}
	}

	cfg := valid()
	assert.NoError(t, cfg.Validate())

	cfg = valid()
	cfg.DBPassword = ""
	assert.Error(t, cfg.Validate())
	cfg.DatabaseURL = "postgres://u:p@db:5432/x"
	assert.NoError(t, cfg.Validate())

	cfg = valid()
	cfg.InternalAPIToken = "short"
	assert.Error(t, cfg.Validate())

	cfg = valid()
	cfg.PluggyWebhookSecret = " , "
	assert.Error(t, cfg.Validate())
	cfg.Provider = "openfinance"
	assert.NoError(t, cfg.Validate(), "webhook secret only required when Pluggy is enabled")

	cfg = valid()
	cfg.GatewayAPIToken = "short"
	assert.Error(t, cfg.Validate())
	cfg.GatewayAPIToken = cfg.InternalAPIToken
	assert.Error(t, cfg.Validate())

	cfg = valid()
	cfg.EnableTelemetry = true
	assert.ErrorContains(t, cfg.Validate(), "OTEL_EXPORTER_OTLP_ENDPOINT")
	cfg.OtelColExporterEndpoint = "collector:4317"
	assert.NoError(t, cfg.Validate())

	cfg = valid()
	cfg.PluggyWebhookSecret = "whsec_old, whsec_new"
	assert.Equal(t, []string{"whsec_old", "whsec_new"}, cfg.PluggyWebhookSecrets())
}

// TestCommandOptions tests that the lookback is told in hours.
func TestCommandOptions(t *testing.T) {
	cfg := &Config{PluggyClientID: "client", MidazAccountType: "checking", LookbackWindowHours: 24}
	assert.Equal(t, command.Options{PluggyClientID: "client", AccountType: "checking", Lookback: 24 * time.Hour}, cfg.commandOptions())
}

// TestPluggyCredentialsKey tests that the key is optional, and that a wrong one does not start the service.
func TestPluggyCredentialsKey(t *testing.T) {
	for key, valid := range map[string]bool{"": true, strings.Repeat("0a", 32): true, "short": false} {
		cfg := &Config{DBPassword: "x", InternalAPIToken: strings.Repeat("i", MinSecretLength), PluggyCredentialsKey: key}
		if err := cfg.Validate(); (err == nil) != valid {
			t.Errorf("key %q: %v", key, err)
		}
	}
}
