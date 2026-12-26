package query

import (
	"context"
	"time"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
)

// Sync status values.
const (
	SyncStatusHealthy  = "healthy"
	SyncStatusDegraded = "degraded" // the last sync of at least one connection failed
)

// SyncStatus is the health and the counts of the synchronization.
type SyncStatus struct {
	Status                    string     `json:"status"`
	Provider                  string     `json:"provider"`
	AccountsTracked           int        `json:"accountsTracked"`
	TotalTransactionsIngested int        `json:"totalTransactionsIngested"`
	FailedConnections         int        `json:"failedConnections"`
	LastSyncAt                *time.Time `json:"lastSyncAt,omitempty"` // absent until the first sync
}

// GetSyncStatus returns the status computed from what is stored, for one company when companyID is given.
func (uc *UseCase) GetSyncStatus(ctx context.Context, companyID string) (*SyncStatus, error) {
	_, tracer, _, _ := libCommons.NewTrackingFromContext(ctx)

	ctx, span := tracer.Start(ctx, "query.get_sync_status")
	defer span.End()

	summary, err := uc.CheckpointRepo.FindSummary(ctx, companyID)
	if err != nil {
		return nil, err
	}

	status := SyncStatusHealthy
	if summary.FailedConnections > 0 {
		status = SyncStatusDegraded
	}

	return &SyncStatus{
		Status:                    status,
		Provider:                  uc.Provider.GetName(),
		AccountsTracked:           summary.AccountsTracked,
		TotalTransactionsIngested: summary.TotalTransactions,
		FailedConnections:         summary.FailedConnections,
		LastSyncAt:                summary.LastSyncAt,
	}, nil
}
