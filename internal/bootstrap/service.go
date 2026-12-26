package bootstrap

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	libOpentelemetry "github.com/LerianStudio/lib-commons/v2/commons/opentelemetry"
	libZap "github.com/LerianStudio/lib-commons/v2/commons/zap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/in"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres"
	"github.com/gofiber/fiber/v2"
)

const shutdownTimeout = 10 * time.Second

// Service is the application glue where we put all top level components to be used.
type Service struct {
	App     *fiber.App
	Address string
	// Worker runs until its context is done. It can be nil.
	Worker    func(context.Context)
	Logger    libLog.Logger
	Telemetry *libOpentelemetry.Telemetry
	Close     func() error
}

// InitServers initiates the server and everything it needs.
func InitServers() *Service {
	logger := libZap.InitializeLogger()

	cfg := &Config{}
	if err := libCommons.SetConfigFromEnvVars(cfg); err != nil {
		logger.Fatalf("Invalid configuration: %v", err)
	}

	if err := cfg.Validate(); err != nil {
		logger.Fatalf("Invalid configuration: %v", err)
	}

	telemetry := libOpentelemetry.InitializeTelemetry(&libOpentelemetry.TelemetryConfig{
		LibraryName:               ApplicationName,
		ServiceName:               ApplicationName,
		ServiceVersion:            cfg.OtelServiceVersion,
		DeploymentEnv:             cfg.OtelDeploymentEnv,
		CollectorExporterEndpoint: cfg.OtelColExporterEndpoint,
		EnableTelemetry:           cfg.EnableTelemetry,
		Logger:                    logger,
	})

	db, err := postgres.ConnectPostgres(cfg.PostgreSQLDSN())
	if err != nil {
		logger.Fatalf("Database: %v", err)
	}

	ctx := libCommons.ContextWithLogger(context.Background(), logger)

	if cfg.DBAutoMigrate {
		if err := postgres.NewMigrator(db, logger).MigrateUp(ctx); err != nil {
			logger.Fatalf("Database migration failed: %v", err)
		}
	}

	banks, err := NewBanks(cfg)
	if err != nil {
		logger.Fatalf("Failed to initialize provider: %v", err)
	}

	logger.Infof("Initialized banking provider: %s", banks.Provider.GetName())

	useCases := NewUseCases(db, midaz.NewClient(midaz.Options{
		OnboardingURL: cfg.MidazOnboardingURL, TransactionURL: cfg.MidazTransactionURL,
		OrganizationID: cfg.MidazOrganizationID, LedgerID: cfg.MidazLedgerID,
		AuthToken: cfg.MidazAuthToken, IdempotencyTTLSeconds: cfg.MidazIdempotencyTTLSeconds,
		Provider: cfg.Provider,
	}), banks, cfg.commandOptions())

	worker := NewSyncWorker(useCases.Query, useCases.Command, time.Duration(cfg.SyncIntervalMinutes)*time.Minute, logger)

	return &Service{
		App: NewApp(useCases, AppOptions{
			Tokens:         in.Tokens{Internal: cfg.InternalAPIToken, Gateway: cfg.GatewayAPIToken},
			PluginHost:     cfg.PluginHost,
			WebhookSecrets: cfg.PluggyWebhookSecrets(),
			SyncNow:        worker.TriggerNow,
		}, logger, telemetry),
		Address: cfg.ServerAddress, Worker: worker.Run, Logger: logger, Telemetry: telemetry, Close: db.Close,
	}
}

// Run serves until the process is asked to stop, and lets what is in progress finish. A server that can not
// listen ends the process, instead of staying up without answering.
func (s *Service) Run() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	failed := make(chan error, 1)

	go func() { failed <- s.App.Listen(s.Address) }()

	worker := make(chan struct{})

	go func() {
		defer close(worker)

		if s.Worker != nil {
			s.Worker(ctx)
		}
	}()

	s.Logger.Infof("%s listening on %s", ApplicationName, s.Address)

	select {
	case err := <-failed:
		s.Logger.Fatalf("Server: %v", err)
	case <-ctx.Done():
	}

	s.Logger.Info("Shutting down")
	<-worker

	if err := s.App.ShutdownWithTimeout(shutdownTimeout); err != nil {
		s.Logger.Errorf("Shutdown: %v", err)
	}

	s.Telemetry.ShutdownTelemetry()

	if err := s.Close(); err != nil {
		s.Logger.Errorf("Close database: %v", err)
	}
}
