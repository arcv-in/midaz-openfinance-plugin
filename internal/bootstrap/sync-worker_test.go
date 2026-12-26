package bootstrap

import (
	"context"
	"errors"
	"testing"
	"time"

	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
)

// fakeSync is the use cases the worker calls, and what it asked for.
type fakeSync struct {
	connections []domain.BankConnection
	err         error
	onSync      func()

	unposted int
	synced   []string
}

func (f *fakeSync) GetActiveConnections(context.Context) ([]domain.BankConnection, error) {
	return f.connections, f.err
}

func (f *fakeSync) PostUnposted(context.Context) error {
	f.unposted++

	return errors.New("one of them failed")
}

func (f *fakeSync) SyncConnection(_ context.Context, conn domain.BankConnection) error {
	f.synced = append(f.synced, conn.ID)
	if f.onSync != nil {
		f.onSync()
	}

	return errors.New("bank down")
}

// TestRunCycle tests that what fails does not stop the rest, and that being asked to stop does.
func TestRunCycle(t *testing.T) {
	fake := &fakeSync{connections: []domain.BankConnection{{ID: "a"}, {ID: "b"}}}
	worker := NewSyncWorker(fake, fake, 0, &libLog.NoneLogger{})
	assert.Equal(t, time.Hour, worker.interval)

	worker.RunCycle(context.Background())
	assert.Equal(t, []string{"a", "b"}, fake.synced)
	assert.Equal(t, 1, fake.unposted)

	ctx, cancel := context.WithCancel(context.Background())
	fake.synced, fake.onSync = nil, cancel

	worker.RunCycle(ctx)
	assert.Equal(t, []string{"a"}, fake.synced)

	fake.synced, fake.err = nil, errors.New("database down")

	worker.RunCycle(context.Background())
	assert.Empty(t, fake.synced)
}

// TestRunWorker tests that a cycle runs at once, at each interval and when it is asked for, until the context is done.
func TestRunWorker(t *testing.T) {
	for name, interval := range map[string]time.Duration{"interval": time.Millisecond, "asked for": time.Hour} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		fake := &fakeSync{connections: []domain.BankConnection{{ID: "a"}}}
		worker := NewSyncWorker(fake, fake, interval, &libLog.NoneLogger{})

		fake.onSync = func() {
			if len(fake.synced) == 3 {
				cancel()

				return
			}

			if interval == time.Hour {
				worker.TriggerNow()
				worker.TriggerNow() // one cycle is enough for both
			}
		}

		worker.Run(ctx)
		cancel()
		assert.Len(t, fake.synced, 3, name)
	}
}
