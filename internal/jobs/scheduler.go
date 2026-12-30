// Package jobs implements a portable DB-leased background scheduler for automatic
// live bank/fintech source syncing across single-node SQLite and multi-replica PostgreSQL deployments.
package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/voska/openbooks/internal/adapters"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

// Scheduler periodically acquires a DB lease and syncs all active live sources.
type Scheduler struct {
	svc      *ledger.Service
	holderID string
	interval time.Duration
	leaseTTL time.Duration
	logOut   io.Writer
}

// NewScheduler constructs a DB-leased background Scheduler.
func NewScheduler(svc *ledger.Service, interval time.Duration, logOut io.Writer) *Scheduler {
	if interval <= 0 {
		interval = 6 * time.Hour
	}
	return &Scheduler{
		svc:      svc,
		holderID: "worker-" + domain.NewID().String(),
		interval: interval,
		leaseTTL: 5 * time.Minute,
		logOut:   logOut,
	}
}

// AcquireLease attempts to claim or renew a distributed DB lease for jobName.
func (s *Scheduler) AcquireLease(ctx context.Context, jobName string) (bool, error) {
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	untilStr := now.Add(s.leaseTTL).Format(time.RFC3339Nano)
	db := s.svc.DB()

	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin lease tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var curHolder, curUntil string
	err = tx.QueryRowContext(ctx, db.Rebind(`SELECT holder_id, leased_until FROM job_leases WHERE job_name = ?`), jobName).Scan(&curHolder, &curUntil)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := tx.ExecContext(ctx, db.Rebind(`INSERT INTO job_leases (job_name, holder_id, leased_until, updated_at) VALUES (?, ?, ?, ?)`),
			jobName, s.holderID, untilStr, nowStr); err != nil {
			return false, nil
		}
		return tx.Commit() == nil, nil
	}
	if err != nil {
		return false, fmt.Errorf("query lease: %w", err)
	}
	if curHolder != s.holderID && curUntil > nowStr {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, db.Rebind(`UPDATE job_leases SET holder_id = ?, leased_until = ?, updated_at = ? WHERE job_name = ?`),
		s.holderID, untilStr, nowStr, jobName); err != nil {
		return false, fmt.Errorf("renew lease: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit lease: %w", err)
	}
	return true, nil
}

// RunSyncSweep acquires the "source_sync_sweep" DB lease and syncs every active live bank/payroll source.
func (s *Scheduler) RunSyncSweep(ctx context.Context) (int, error) {
	acquired, err := s.AcquireLease(ctx, "source_sync_sweep")
	if err != nil || !acquired {
		return 0, err
	}
	actor := auth.LocalOwnerActor("scheduler")
	entities, err := s.svc.ListEntities(ctx, actor)
	if err != nil {
		return 0, err
	}
	synced := 0
	for _, ent := range entities {
		sources, err := s.svc.ListSources(ctx, actor, ent.Slug)
		if err != nil {
			continue
		}
		for _, src := range sources {
			if src.Status != "active" || src.Adapter == "ofxcsv" || src.Adapter == "manual" || src.Adapter == "qbo" {
				continue
			}
			if _, syncErr := adapters.SyncSourceLive(ctx, s.svc, actor, ent.Slug, src.ID, adapters.SyncOptions{}); syncErr != nil {
				if s.logOut != nil {
					_, _ = fmt.Fprintf(s.logOut, "scheduler: sync %s/%s failed: %v\n", ent.Slug, src.Name, syncErr)
				}
				continue
			}
			synced++
		}
	}
	return synced, nil
}

// Start runs the background scheduler loop until ctx is cancelled.
func (s *Scheduler) Start(ctx context.Context) {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = s.RunSyncSweep(ctx)
		}
	}
}
