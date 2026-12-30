package jobs_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/voska/openbooks/internal/jobs"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

func TestDBLeasedSchedulerExclusivity(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	svc := ledger.New(db)
	w1 := jobs.NewScheduler(svc, time.Hour, nil)
	w2 := jobs.NewScheduler(svc, time.Hour, nil)

	ok1, err := w1.AcquireLease(ctx, "source_sync_sweep")
	if err != nil || !ok1 {
		t.Fatalf("worker 1 should acquire lease: ok=%t err=%v", ok1, err)
	}
	ok2, err := w2.AcquireLease(ctx, "source_sync_sweep")
	if err != nil || ok2 {
		t.Fatalf("worker 2 must NOT steal active lease: ok=%t err=%v", ok2, err)
	}
	// Worker 1 can renew its own lease.
	ok1Again, err := w1.AcquireLease(ctx, "source_sync_sweep")
	if err != nil || !ok1Again {
		t.Fatalf("worker 1 should renew own lease: ok=%t err=%v", ok1Again, err)
	}
}
