package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

// PeriodLock records a soft_close or hard_close accounting cutoff date.
type PeriodLock struct {
	ID              string                `json:"id"`
	EntityID        string                `json:"entity_id"`
	EntitySlug      string                `json:"entity_slug,omitempty"`
	LockThroughDate string                `json:"lock_through_date"`
	Mode            domain.PeriodLockMode `json:"mode"`
	LockedBy        string                `json:"locked_by"`
	LockedAt        string                `json:"locked_at"`
	Reason          string                `json:"reason"`
	ReopenedBy      *string               `json:"reopened_by,omitempty"`
	ReopenedAt      *string               `json:"reopened_at,omitempty"`
	ReopenReason    *string               `json:"reopen_reason,omitempty"`
}

// LockPeriod creates an active soft_close or hard_close period lock.
func (s *Service) LockPeriod(ctx context.Context, actor auth.Actor, entitySlug, throughDate string, mode domain.PeriodLockMode, reason string) (PeriodLock, error) {
	if err := actor.Authorize(auth.PermPeriodLock, entitySlug); err != nil {
		return PeriodLock{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return PeriodLock{}, err
	}
	parsedDate, err := domain.ParseDate(throughDate)
	if err != nil {
		return PeriodLock{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "Use YYYY-MM-DD.", err)
	}
	if mode == "" {
		mode = domain.PeriodLockSoftClose
	}
	if !mode.Valid() {
		return PeriodLock{}, errfmt.New(errfmt.ExitUsage, "invalid_lock_mode", fmt.Sprintf("invalid mode %q (use soft_close or hard_close)", mode), "", nil)
	}
	lock := PeriodLock{
		ID:              domain.NewID().String(),
		EntityID:        ent.ID,
		EntitySlug:      ent.Slug,
		LockThroughDate: parsedDate.String(),
		Mode:            mode,
		LockedBy:        actor.ID,
		LockedAt:        time.Now().UTC().Format(time.RFC3339),
		Reason:          strings.TrimSpace(reason),
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO period_locks (id, entity_id, lock_through_date, mode, locked_by, locked_at, reason) VALUES (?, ?, ?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, q, lock.ID, ent.ID, lock.LockThroughDate, string(lock.Mode), lock.LockedBy, lock.LockedAt, lock.Reason); err != nil {
			return mapDBErr(fmt.Errorf("insert period lock: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "period.lock", "period_lock", lock.ID, nil, lock)
		return err
	})
	if err != nil {
		return PeriodLock{}, err
	}
	return lock, nil
}

// ReopenPeriod marks an active period lock reopened (owner-only, reason required and audited).
func (s *Service) ReopenPeriod(ctx context.Context, actor auth.Actor, entitySlug, lockID, reason string) (PeriodLock, error) {
	if err := actor.Authorize(auth.PermPeriodReopen, entitySlug); err != nil {
		return PeriodLock{}, err
	}
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		return PeriodLock{}, errfmt.New(errfmt.ExitUsage, "reason_required", "an explicit audit reason is required to reopen a locked period", "", nil)
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return PeriodLock{}, err
	}

	var updated PeriodLock
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`SELECT id, entity_id, lock_through_date, mode, locked_by, locked_at, reason, reopened_by, reopened_at, reopen_reason
			FROM period_locks WHERE id = ? AND entity_id = ?`)
		before, scanErr := scanPeriodLock(tx.QueryRowContext(ctx, q, lockID, ent.ID), ent.Slug)
		if errors.Is(scanErr, sql.ErrNoRows) {
			return errfmt.New(errfmt.ExitNotFound, "period_lock_not_found", fmt.Sprintf("period lock %q not found", lockID), "", scanErr)
		}
		if scanErr != nil {
			return fmt.Errorf("lookup period lock: %w", scanErr)
		}
		if before.ReopenedAt != nil {
			return errfmt.New(errfmt.ExitInvariantViolation, "already_reopened", "period lock is already reopened", "", nil)
		}

		now := time.Now().UTC().Format(time.RFC3339)
		reopenedBy := actor.ID
		upd := s.db.Rebind(`UPDATE period_locks SET reopened_by = ?, reopened_at = ?, reopen_reason = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, upd, reopenedBy, now, cleanReason, lockID); err != nil {
			return fmt.Errorf("update period lock: %w", err)
		}

		updated = before
		updated.ReopenedBy = &reopenedBy
		updated.ReopenedAt = &now
		updated.ReopenReason = &cleanReason

		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "period.reopen", "period_lock", lockID, before, updated)
		return err
	})
	if err != nil {
		return PeriodLock{}, err
	}
	return updated, nil
}

// ListPeriodLocks returns period locks for an entity ordered by cutoff date descending.
func (s *Service) ListPeriodLocks(ctx context.Context, actor auth.Actor, entitySlug string, activeOnly bool) ([]PeriodLock, error) {
	if err := actor.Authorize(auth.PermEntityRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	query := `SELECT id, entity_id, lock_through_date, mode, locked_by, locked_at, reason, reopened_by, reopened_at, reopen_reason
		FROM period_locks WHERE entity_id = ?`
	if activeOnly {
		query += ` AND reopened_at IS NULL`
	}
	query += ` ORDER BY lock_through_date DESC, locked_at DESC`

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(query), ent.ID)
	if err != nil {
		return nil, fmt.Errorf("list period locks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]PeriodLock, 0)
	for rows.Next() {
		pl, err := scanPeriodLock(rows, ent.Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, pl)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate period locks: %w", err)
	}
	return out, nil
}

func (s *Service) isDateLocked(ctx context.Context, q queryRower, entityID, entryDate string, isAdjusting bool) (bool, error) {
	adjVal := boolInt(isAdjusting)
	sqlStr := s.db.Rebind(`SELECT COUNT(*) FROM period_locks
		WHERE entity_id = ?
		  AND reopened_at IS NULL
		  AND lock_through_date >= ?
		  AND (mode = 'hard_close' OR (mode = 'soft_close' AND ? != 1))`)
	var count int
	if err := q.QueryRowContext(ctx, sqlStr, entityID, entryDate, adjVal).Scan(&count); err != nil {
		return false, fmt.Errorf("check period lock: %w", err)
	}
	return count > 0, nil
}

func scanPeriodLock(sc scanner, entitySlug string) (PeriodLock, error) {
	var (
		pl                       PeriodLock
		modeStr                  string
		reopBy, reopAt, reopReas sql.NullString
	)
	if err := sc.Scan(&pl.ID, &pl.EntityID, &pl.LockThroughDate, &modeStr, &pl.LockedBy, &pl.LockedAt, &pl.Reason, &reopBy, &reopAt, &reopReas); err != nil {
		return PeriodLock{}, err
	}
	pl.EntitySlug = entitySlug
	pl.Mode = domain.PeriodLockMode(modeStr)
	pl.ReopenedBy = nullStrPtr(reopBy)
	pl.ReopenedAt = nullStrPtr(reopAt)
	pl.ReopenReason = nullStrPtr(reopReas)
	return pl, nil
}
