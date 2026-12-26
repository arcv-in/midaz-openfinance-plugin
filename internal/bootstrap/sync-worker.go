package bootstrap

import (
	"context"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

const defaultSyncInterval = time.Hour

// activeConnections is the part of the queries the worker needs.
type activeConnections interface {
	GetActiveConnections(ctx context.Context) ([]domain.BankConnection, error)
}

// bankSync is the part of the commands the worker needs.
type bankSync interface {
	PostUnposted(ctx context.Context) error
	SyncConnection(ctx context.Context, conn domain.BankConnection) error
}

// SyncWorker imports to Midaz the lines of every active bank connection, one connection after the other.
type SyncWorker struct {
	queries  activeConnections
	commands bankSync
	interval time.Duration
	logger   libLog.Logger
	trigger  chan struct{}
}

// NewSyncWorker returns a worker that is not running yet. An interval that is not positive gets the default.
func NewSyncWorker(queries activeConnections, commands bankSync, interval time.Duration, logger libLog.Logger) *SyncWorker {
	if interval <= 0 {
		interval = defaultSyncInterval
	}

	// One waiting trigger is enough: the cycle it starts reads every connection there is by then.
	return &SyncWorker{queries: queries, commands: commands, interval: interval, logger: logger, trigger: make(chan struct{}, 1)}
}

// TriggerNow asks for a cycle without waiting for the next one. It never blocks.
func (w *SyncWorker) TriggerNow() {
	select {
	case w.trigger <- struct{}{}:
	default:
	}
}

// Run works until the context is done. The first cycle runs immediately.
func (w *SyncWorker) Run(ctx context.Context) {
	ctx = libCommons.ContextWithLogger(ctx, w.logger)

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		w.RunCycle(ctx)

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-w.trigger:
		}
	}
}

// RunCycle syncs every active connection. One that fails does not stop the others.
func (w *SyncWorker) RunCycle(ctx context.Context) {
	if err := w.commands.PostUnposted(ctx); err != nil {
		w.logger.Errorf("Failed to post deposits kept out of Midaz by an earlier version: %v", err)
	}

	connections, err := w.queries.GetActiveConnections(ctx)
	if err != nil {
		w.logger.Errorf("Failed to retrieve active bank connections: %v", err)

		return
	}

	for _, conn := range connections {
		if ctx.Err() != nil {
			return
		}

		if err := w.commands.SyncConnection(ctx, conn); err != nil {
			w.logger.Errorf("Failed to sync connection %s: %v", conn.ID, err)
		}
	}
}
