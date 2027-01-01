// Package ledger implements the "One Door" core accounting service shared by
// the CLI, HTTP OpenAPI REST server, and MCP server.
package ledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/blobs"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/store"
)

// GenesisAuditHash is the 64-zero predecessor hash for seq=1 in audit_events.
const GenesisAuditHash = "0000000000000000000000000000000000000000000000000000000000000000"

// Option configures optional dependencies on ledger.Service.
type Option func(*Service)

// WithBlobStore attaches a content-addressed BlobStore (local ./blobs/ or S3/RustFS).
func WithBlobStore(st blobs.Store) Option {
	return func(s *Service) { s.blobs = st }
}

// WithFieldCipher attaches an AES-256-GCM field cipher for encrypting bank tokens and TINs.
func WithFieldCipher(c *auth.FieldCipher) Option {
	return func(s *Service) { s.cipher = c }
}

// Service is the single canonical entrypoint for all accounting reads and writes.
type Service struct {
	db     *store.DB
	tokens *auth.TokenStore
	users  *auth.UserStore
	blobs  blobs.Store
	cipher *auth.FieldCipher
}

// New creates a core ledger Service backed by db and optional blob/crypto backends.
func New(db *store.DB, opts ...Option) *Service {
	svc := &Service{
		db:     db,
		tokens: auth.NewTokenStore(db),
		users:  auth.NewUserStore(db),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(svc)
		}
	}
	return svc
}

// DB returns the underlying store.DB handle.
func (s *Service) DB() *store.DB { return s.db }

// Tokens returns the RBAC API token store.
func (s *Service) Tokens() *auth.TokenStore { return s.tokens }

// Users returns the human user, invite, session, and SCIM store.
func (s *Service) Users() *auth.UserStore { return s.users }

// AuditEvent represents one immutable row in the SHA-256 hash-chained audit trail.
type AuditEvent struct {
	Seq          int64   `json:"seq"`
	ID           string  `json:"id"`
	EntityID     *string `json:"entity_id,omitempty"`
	ActorID      string  `json:"actor_id"`
	ActorLabel   string  `json:"actor_label,omitempty"`
	ActorRole    string  `json:"actor_role"`
	Action       string  `json:"action"`
	ResourceType string  `json:"resource_type"`
	ResourceID   string  `json:"resource_id"`
	BeforeJSON   *string `json:"before_json,omitempty"`
	AfterJSON    *string `json:"after_json,omitempty"`
	PrevHash     string  `json:"prev_hash"`
	RowHash      string  `json:"row_hash"`
	CreatedAt    string  `json:"created_at"`
}

// resolveActorLabelMap maps raw actor IDs ("token:<id>", "user:<id>", "local:<user>") to human labels.
func (s *Service) resolveActorLabelMap(ctx context.Context, actorIDs []string) map[string]string {
	out := make(map[string]string, len(actorIDs))
	tokenIDs := make([]string, 0)
	seenTok := map[string]bool{}
	userIDs := make([]string, 0)
	seenUser := map[string]bool{}
	for _, id := range actorIDs {
		if id == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(id, "token:"); ok && rest != "" {
			if !seenTok[rest] {
				seenTok[rest] = true
				tokenIDs = append(tokenIDs, rest)
			}
		} else if rest, ok := strings.CutPrefix(id, "user:"); ok && rest != "" {
			if !seenUser[rest] {
				seenUser[rest] = true
				userIDs = append(userIDs, rest)
			}
		} else if rest, ok := strings.CutPrefix(id, "local:"); ok && rest != "" {
			out[id] = rest
		} else {
			out[id] = id
		}
	}
	if len(tokenIDs) > 0 {
		placeholders := strings.TrimRight(strings.Repeat("?,", len(tokenIDs)), ",")
		args := make([]any, len(tokenIDs))
		for i, tid := range tokenIDs {
			args[i] = tid
		}
		rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(`SELECT id, label FROM api_tokens WHERE id IN (`+placeholders+`)`), args...)
		if err == nil {
			for rows.Next() {
				var tid, label string
				if err := rows.Scan(&tid, &label); err == nil && label != "" {
					out["token:"+tid] = label
				}
			}
			_ = rows.Close()
		}
	}
	if len(userIDs) > 0 {
		placeholders := strings.TrimRight(strings.Repeat("?,", len(userIDs)), ",")
		args := make([]any, len(userIDs))
		for i, uid := range userIDs {
			args[i] = uid
		}
		rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(`SELECT id, email, display_name FROM users WHERE id IN (`+placeholders+`)`), args...)
		if err == nil {
			for rows.Next() {
				var uid, email, displayName string
				if err := rows.Scan(&uid, &email, &displayName); err == nil {
					if strings.TrimSpace(displayName) != "" && !strings.EqualFold(displayName, email) {
						out["user:"+uid] = fmt.Sprintf("%s (%s)", strings.TrimSpace(displayName), email)
					} else {
						out["user:"+uid] = email
					}
				}
			}
			_ = rows.Close()
		}
	}
	return out
}

func (s *Service) withTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return mapDBErr(fmt.Errorf("commit tx: %w", err))
	}
	return nil
}

// appendAuditTx writes a tamper-evident SHA-256 hash-chained audit event inside tx.
func (s *Service) appendAuditTx(
	ctx context.Context,
	tx *sql.Tx,
	actor auth.Actor,
	entityID *string,
	action, resourceType, resourceID string,
	beforeObj, afterObj any,
) (AuditEvent, error) {
	var (
		prevSeq  sql.NullInt64
		prevHash sql.NullString
	)
	err := tx.QueryRowContext(ctx, `SELECT seq, row_hash FROM audit_events ORDER BY seq DESC LIMIT 1`).Scan(&prevSeq, &prevHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return AuditEvent{}, fmt.Errorf("read audit head: %w", err)
	}
	seq := int64(1)
	head := GenesisAuditHash
	if prevSeq.Valid {
		seq = prevSeq.Int64 + 1
		head = prevHash.String
	}

	var beforeStr, afterStr *string
	if beforeObj != nil {
		b, mErr := json.Marshal(beforeObj)
		if mErr != nil {
			return AuditEvent{}, fmt.Errorf("marshal audit before: %w", mErr)
		}
		str := string(b)
		beforeStr = &str
	}
	if afterObj != nil {
		b, mErr := json.Marshal(afterObj)
		if mErr != nil {
			return AuditEvent{}, fmt.Errorf("marshal audit after: %w", mErr)
		}
		str := string(b)
		afterStr = &str
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	id := domain.NewID().String()
	rowHash, err := ComputeAuditHash(head, seq, now, actor.ID, entityID, action, resourceType, resourceID, beforeStr, afterStr)
	if err != nil {
		return AuditEvent{}, err
	}

	q := s.db.Rebind(`INSERT INTO audit_events
		(seq, id, entity_id, actor_id, actor_role, action, resource_type, resource_id, before_json, after_json, prev_hash, row_hash, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := tx.ExecContext(ctx, q, seq, id, entityID, actor.ID, string(actor.Role), action, resourceType, resourceID, beforeStr, afterStr, head, rowHash, now); err != nil {
		return AuditEvent{}, mapDBErr(fmt.Errorf("insert audit event: %w", err))
	}

	return AuditEvent{
		Seq:          seq,
		ID:           id,
		EntityID:     entityID,
		ActorID:      actor.ID,
		ActorRole:    string(actor.Role),
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		BeforeJSON:   beforeStr,
		AfterJSON:    afterStr,
		PrevHash:     head,
		RowHash:      rowHash,
		CreatedAt:    now,
	}, nil
}

// ComputeAuditHash calculates the canonical SHA-256 chain digest for an audit_events row.
func ComputeAuditHash(
	prevHash string,
	seq int64,
	createdAt, actorID string,
	entityID *string,
	action, resourceType, resourceID string,
	beforeJSON, afterJSON *string,
) (string, error) {
	tuple := []any{
		"books.audit.v1",
		seq,
		createdAt,
		actorID,
		entityID,
		action,
		resourceType,
		resourceID,
		beforeJSON,
		afterJSON,
	}
	canonical, err := json.Marshal(tuple)
	if err != nil {
		return "", fmt.Errorf("marshal canonical audit row: %w", err)
	}
	h := sha256.New()
	_, _ = h.Write([]byte(prevHash))
	_, _ = h.Write(canonical)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// isUniqueConflict reports whether err violates exactly this PostgreSQL constraint or SQLite column list.
func isUniqueConflict(err error, constraint, columns string) bool {
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pg.Code == "23505" && pg.ConstraintName == constraint
	}
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: "+columns+" (")
}

func mapDBErr(err error) error {
	if err == nil {
		return nil
	}
	var coded *errfmt.CodedError
	if errors.As(err, &coded) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "invariant:") {
		return errfmt.New(errfmt.ExitInvariantViolation, "invariant_violation", msg, "", err)
	}
	if strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "duplicate key value violates unique constraint") {
		return errfmt.New(errfmt.ExitInvariantViolation, "already_exists", msg, "Use a unique slug, account code, or idempotency key.", err)
	}
	return err
}
