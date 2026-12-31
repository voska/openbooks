package ledger

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/errfmt"
)

// VerifyCheck reports one integrity verification check result.
type VerifyCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // pass | fail
	Detail string `json:"detail"`
}

// VerifyReport summarizes full database integrity, audit chain health, and balance proofs.
type VerifyReport struct {
	Healthy       bool          `json:"healthy"`
	Dialect       string        `json:"dialect"`
	EntityCount   int           `json:"entity_count"`
	AccountCount  int           `json:"account_count"`
	PostedEntries int           `json:"posted_entries"`
	AuditRows     int64         `json:"audit_rows"`
	AuditHeadHash string        `json:"audit_head_hash"`
	Checks        []VerifyCheck `json:"checks"`
}

// Verify runs deterministic full-ledger cryptographic and accounting integrity checks.
func (s *Service) Verify(ctx context.Context, actor auth.Actor) (VerifyReport, error) {
	if err := actor.Authorize(auth.PermAuditVerify, ""); err != nil {
		return VerifyReport{}, err
	}
	rep := VerifyReport{
		Healthy:       true,
		Dialect:       string(s.db.Dialect),
		AuditHeadHash: GenesisAuditHash,
	}

	_ = s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM entities`).Scan(&rep.EntityCount)
	_ = s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts`).Scan(&rep.AccountCount)
	_ = s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM journal_entries WHERE status = 'posted'`).Scan(&rep.PostedEntries)

	// Check 1: Recompute entire SHA-256 audit hash chain from seq=1.
	auditCheck, rowsCount, headHash, err := s.verifyAuditChain(ctx)
	if err != nil {
		return VerifyReport{}, err
	}
	rep.AuditRows = rowsCount
	rep.AuditHeadHash = headHash
	rep.Checks = append(rep.Checks, auditCheck)
	if auditCheck.Status != "pass" {
		rep.Healthy = false
	}

	// Check 2: Verify every posted journal entry is strictly balanced in functional currency (>=2 lines).
	balCheck, err := s.verifyPostedBalances(ctx)
	if err != nil {
		return VerifyReport{}, err
	}
	rep.Checks = append(rep.Checks, balCheck)
	if balCheck.Status != "pass" {
		rep.Healthy = false
	}

	// Check 3: Verify intercompany pairs have >=2 posted entries (no orphan side).
	icCheck, err := s.verifyIntercompanyPairs(ctx)
	if err != nil {
		return VerifyReport{}, err
	}
	rep.Checks = append(rep.Checks, icCheck)
	if icCheck.Status != "pass" {
		rep.Healthy = false
	}

	if !rep.Healthy {
		return rep, errfmt.New(errfmt.ExitInvariantViolation, "verify_failed", "ledger integrity check failed", "Inspect verify checks for failing invariant.", nil)
	}
	return rep, nil
}

func (s *Service) verifyAuditChain(ctx context.Context) (VerifyCheck, int64, string, error) {
	rows, err := s.db.SQL.QueryContext(ctx, `SELECT seq, id, entity_id, actor_id, actor_role, action, resource_type, resource_id, before_json, after_json, prev_hash, row_hash, created_at
		FROM audit_events ORDER BY seq ASC`)
	if err != nil {
		return VerifyCheck{}, 0, "", fmt.Errorf("query audit_events: %w", err)
	}
	defer func() { _ = rows.Close() }()

	expectedSeq := int64(1)
	expectedPrev := GenesisAuditHash
	var count int64

	for rows.Next() {
		var (
			ev                     AuditEvent
			entID, beforeJ, afterJ sql.NullString
		)
		if err := rows.Scan(&ev.Seq, &ev.ID, &entID, &ev.ActorID, &ev.ActorRole, &ev.Action, &ev.ResourceType, &ev.ResourceID, &beforeJ, &afterJ, &ev.PrevHash, &ev.RowHash, &ev.CreatedAt); err != nil {
			return VerifyCheck{}, 0, "", fmt.Errorf("scan audit event: %w", err)
		}
		ev.EntityID = nullStrPtr(entID)
		ev.BeforeJSON = nullStrPtr(beforeJ)
		ev.AfterJSON = nullStrPtr(afterJ)

		if ev.Seq != expectedSeq {
			return VerifyCheck{Name: "audit_hash_chain", Status: "fail", Detail: fmt.Sprintf("sequence gap: expected seq %d, got %d", expectedSeq, ev.Seq)}, count, expectedPrev, nil
		}
		if ev.PrevHash != expectedPrev {
			return VerifyCheck{Name: "audit_hash_chain", Status: "fail", Detail: fmt.Sprintf("broken prev_hash at seq %d", ev.Seq)}, count, expectedPrev, nil
		}
		recomputed, err := ComputeAuditHash(ev.PrevHash, ev.Seq, ev.CreatedAt, ev.ActorID, ev.EntityID, ev.Action, ev.ResourceType, ev.ResourceID, ev.BeforeJSON, ev.AfterJSON)
		if err != nil {
			return VerifyCheck{}, 0, "", err
		}
		if recomputed != ev.RowHash {
			return VerifyCheck{Name: "audit_hash_chain", Status: "fail", Detail: fmt.Sprintf("tampered row_hash at seq %d", ev.Seq)}, count, expectedPrev, nil
		}
		expectedPrev = ev.RowHash
		expectedSeq++
		count++
	}
	if err := rows.Err(); err != nil {
		return VerifyCheck{}, 0, "", fmt.Errorf("iterate audit events: %w", err)
	}
	noun := "events"
	if count == 1 {
		noun = "event"
	}
	return VerifyCheck{
		Name:   "audit_hash_chain",
		Status: "pass",
		Detail: fmt.Sprintf("Verified %d chained audit %s", count, noun),
	}, count, expectedPrev, nil
}

func (s *Service) verifyPostedBalances(ctx context.Context) (VerifyCheck, error) {
	const q = `
SELECT je.id
FROM journal_entries je
LEFT JOIN journal_lines jl ON jl.journal_entry_id = je.id
WHERE je.status = 'posted'
GROUP BY je.id
HAVING COUNT(jl.id) < 2
    OR COALESCE(SUM(CASE WHEN jl.direction = 'debit' THEN jl.functional_amount_minor ELSE 0 END), 0) <= 0
    OR COALESCE(SUM(CASE WHEN jl.direction = 'debit' THEN jl.functional_amount_minor ELSE 0 END), 0)
       != COALESCE(SUM(CASE WHEN jl.direction = 'credit' THEN jl.functional_amount_minor ELSE 0 END), 0)
LIMIT 1`
	var badID string
	err := s.db.SQL.QueryRowContext(ctx, q).Scan(&badID)
	if err == nil {
		return VerifyCheck{
			Name:   "double_entry_balance",
			Status: "fail",
			Detail: fmt.Sprintf("posted journal entry %s failed balance invariant", badID),
		}, nil
	}
	if err != sql.ErrNoRows {
		return VerifyCheck{}, fmt.Errorf("verify posted balances: %w", err)
	}
	return VerifyCheck{
		Name:   "double_entry_balance",
		Status: "pass",
		Detail: "All posted journal entries balance",
	}, nil
}

func (s *Service) verifyIntercompanyPairs(ctx context.Context) (VerifyCheck, error) {
	const q = `
SELECT intercompany_pair_id
FROM journal_entries
WHERE status = 'posted' AND intercompany_pair_id IS NOT NULL
GROUP BY intercompany_pair_id
HAVING COUNT(*) < 2
LIMIT 1`
	var orphanPair string
	err := s.db.SQL.QueryRowContext(ctx, q).Scan(&orphanPair)
	if err == nil {
		return VerifyCheck{
			Name:   "intercompany_pairs",
			Status: "fail",
			Detail: fmt.Sprintf("orphaned intercompany_pair_id %s (fewer than 2 posted entries)", orphanPair),
		}, nil
	}
	if err != sql.ErrNoRows {
		return VerifyCheck{}, fmt.Errorf("verify intercompany pairs: %w", err)
	}
	return VerifyCheck{
		Name:   "intercompany_pairs",
		Status: "pass",
		Detail: "All intercompany pairs match across entities",
	}, nil
}

// ListAuditLog returns recent audit events (optionally filtered by entity slug).
func (s *Service) ListAuditLog(ctx context.Context, actor auth.Actor, entitySlug string, limit int) ([]AuditEvent, error) {
	if err := actor.Authorize(auth.PermAuditRead, entitySlug); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	query := `SELECT seq, id, entity_id, actor_id, actor_role, action, resource_type, resource_id, before_json, after_json, prev_hash, row_hash, created_at FROM audit_events`
	var args []any
	if entitySlug != "" {
		ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
		if err != nil {
			return nil, err
		}
		query += ` WHERE entity_id = ?`
		args = append(args, ent.ID)
	} else if len(actor.EntityScope) > 0 {
		placeholders := strings.TrimRight(strings.Repeat("?,", len(actor.EntityScope)), ",")
		query += ` WHERE entity_id IN (SELECT id FROM entities WHERE slug IN (` + placeholders + `))`
		for _, slug := range actor.EntityScope {
			args = append(args, slug)
		}
	}
	query += ` ORDER BY seq DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list audit log: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]AuditEvent, 0)
	for rows.Next() {
		var (
			ev                     AuditEvent
			entID, beforeJ, afterJ sql.NullString
		)
		if err := rows.Scan(&ev.Seq, &ev.ID, &entID, &ev.ActorID, &ev.ActorRole, &ev.Action, &ev.ResourceType, &ev.ResourceID, &beforeJ, &afterJ, &ev.PrevHash, &ev.RowHash, &ev.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan audit log: %w", err)
		}
		ev.EntityID = nullStrPtr(entID)
		ev.BeforeJSON = nullStrPtr(beforeJ)
		ev.AfterJSON = nullStrPtr(afterJ)
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit log: %w", err)
	}
	actorIDs := make([]string, 0, len(out))
	for _, ev := range out {
		actorIDs = append(actorIDs, ev.ActorID)
	}
	labels := s.resolveActorLabelMap(ctx, actorIDs)
	for i := range out {
		if lbl, ok := labels[out[i].ActorID]; ok {
			out[i].ActorLabel = lbl
		}
	}
	return out, nil
}
