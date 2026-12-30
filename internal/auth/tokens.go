package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/store"
)

const tokenPrefixMarker = "obk_live_"

// TokenRecord describes a persisted API token without ever exposing its secret.
type TokenRecord struct {
	ID          string      `json:"id"`
	Label       string      `json:"label"`
	Prefix      string      `json:"prefix"`
	Role        domain.Role `json:"role"`
	Pack        PackName    `json:"pack"`
	EntityScope []string    `json:"entity_scope,omitempty"`
	CreatedBy   string      `json:"created_by"`
	CreatedAt   string      `json:"created_at"`
	ExpiresAt   *string     `json:"expires_at,omitempty"`
	RevokedAt   *string     `json:"revoked_at,omitempty"`
}

// IssuedToken pairs the persisted record with the one-time plaintext bearer secret.
type IssuedToken struct {
	TokenRecord
	Secret string `json:"token"`
}

// IssueTokenInput configures a newly minted scoped API token.
type IssueTokenInput struct {
	Label       string      `json:"label"`
	Role        domain.Role `json:"role"`
	Pack        PackName    `json:"pack,omitempty"`
	EntityScope []string    `json:"entity_scope,omitempty"`
	ExpiresAt   *string     `json:"expires_at,omitempty"`
}

// TokenStore manages creation, lookup, listing, and revocation of API tokens.
type TokenStore struct {
	db *store.DB
}

// NewTokenStore creates a TokenStore bound to db.
func NewTokenStore(db *store.DB) *TokenStore {
	return &TokenStore{db: db}
}

// Issue mints a cryptographically random bearer token and persists only its SHA-256 hash.
func (s *TokenStore) Issue(ctx context.Context, actor Actor, in IssueTokenInput) (IssuedToken, error) {
	if err := actor.Authorize(PermTokenManage, ""); err != nil {
		return IssuedToken{}, err
	}
	label := strings.TrimSpace(in.Label)
	if label == "" {
		return IssuedToken{}, errfmt.New(errfmt.ExitUsage, "invalid_label", "token label is required", "", nil)
	}
	if !in.Role.Valid() {
		return IssuedToken{}, errfmt.New(errfmt.ExitUsage, "invalid_role", fmt.Sprintf("invalid role %q", in.Role), "", nil)
	}
	pack := in.Pack
	if pack == "" {
		pack = PackAll
	}
	if !ValidPack(pack) {
		return IssuedToken{}, errfmt.New(errfmt.ExitUsage, "invalid_pack", fmt.Sprintf("unknown pack %q", pack), "", nil)
	}
	if in.ExpiresAt != nil && strings.TrimSpace(*in.ExpiresAt) != "" {
		if _, err := time.Parse(time.RFC3339, *in.ExpiresAt); err != nil {
			return IssuedToken{}, errfmt.New(errfmt.ExitUsage, "invalid_expiry", "expires_at must be RFC3339 UTC", "", err)
		}
	}

	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		return IssuedToken{}, fmt.Errorf("generate token entropy: %w", err)
	}
	secret := tokenPrefixMarker + base64.RawURLEncoding.EncodeToString(rawBytes)
	hash := hashToken(secret)
	prefix := secret[:16]

	scope := in.EntityScope
	if scope == nil {
		scope = []string{}
	}
	scopeJSON, err := json.Marshal(scope)
	if err != nil {
		return IssuedToken{}, fmt.Errorf("marshal entity scope: %w", err)
	}

	id := domain.NewID().String()
	now := time.Now().UTC().Format(time.RFC3339)

	q := s.db.Rebind(`INSERT INTO api_tokens (id, label, token_prefix, token_hash, role, pack, entity_scope_json, created_by, created_at, expires_at)
	                  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.db.SQL.ExecContext(ctx, q, id, label, prefix, hash, string(in.Role), string(pack), string(scopeJSON), actor.ID, now, in.ExpiresAt); err != nil {
		return IssuedToken{}, fmt.Errorf("insert api token: %w", err)
	}

	rec := TokenRecord{
		ID:          id,
		Label:       label,
		Prefix:      prefix,
		Role:        in.Role,
		Pack:        pack,
		EntityScope: scope,
		CreatedBy:   actor.ID,
		CreatedAt:   now,
		ExpiresAt:   in.ExpiresAt,
	}
	return IssuedToken{TokenRecord: rec, Secret: secret}, nil
}

// Resolve authenticates a plaintext bearer token and returns its scoped Actor.
func (s *TokenStore) Resolve(ctx context.Context, secret string) (Actor, error) {
	trimmed := strings.TrimSpace(secret)
	if trimmed == "" {
		return Actor{}, errfmt.New(errfmt.ExitAuthRequired, "missing_token", "bearer token is required", "Pass Authorization: Bearer <token> or set BOOKS_TOKEN.", nil)
	}
	hash := hashToken(trimmed)
	q := s.db.Rebind(`SELECT id, label, role, pack, entity_scope_json, expires_at, revoked_at FROM api_tokens WHERE token_hash = ?`)
	var (
		id, label, roleStr, packStr, scopeJSON string
		expiresAt, revokedAt                   sql.NullString
	)
	err := s.db.SQL.QueryRowContext(ctx, q, hash).Scan(&id, &label, &roleStr, &packStr, &scopeJSON, &expiresAt, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Actor{}, errfmt.New(errfmt.ExitAuthRequired, "invalid_token", "token is invalid", "", nil)
	}
	if err != nil {
		return Actor{}, fmt.Errorf("query api token: %w", err)
	}
	if revokedAt.Valid && revokedAt.String != "" {
		return Actor{}, errfmt.New(errfmt.ExitAuthRequired, "token_revoked", "token has been revoked", "", nil)
	}
	if expiresAt.Valid && expiresAt.String != "" {
		exp, parseErr := time.Parse(time.RFC3339, expiresAt.String)
		if parseErr == nil && time.Now().UTC().After(exp) {
			return Actor{}, errfmt.New(errfmt.ExitAuthRequired, "token_expired", "token has expired", "", nil)
		}
	}

	var scope []string
	if err := json.Unmarshal([]byte(scopeJSON), &scope); err != nil {
		return Actor{}, fmt.Errorf("decode token entity scope: %w", err)
	}

	// Best-effort last_used_at update.
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE api_tokens SET last_used_at = ? WHERE id = ?`), now, id)

	return Actor{
		ID:          "token:" + id,
		Label:       label,
		Role:        domain.Role(roleStr),
		Pack:        PackName(packStr),
		EntityScope: scope,
	}, nil
}

// List returns all non-secret token metadata ordered newest first.
func (s *TokenStore) List(ctx context.Context, actor Actor) ([]TokenRecord, error) {
	if err := actor.Authorize(PermTokenManage, ""); err != nil {
		return nil, err
	}
	rows, err := s.db.SQL.QueryContext(ctx, `SELECT id, label, token_prefix, role, pack, entity_scope_json, created_by, created_at, expires_at, revoked_at FROM api_tokens ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list api tokens: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]TokenRecord, 0)
	for rows.Next() {
		var (
			rec                  TokenRecord
			roleStr, packStr     string
			scopeJSON            string
			expiresAt, revokedAt sql.NullString
		)
		if err := rows.Scan(&rec.ID, &rec.Label, &rec.Prefix, &roleStr, &packStr, &scopeJSON, &rec.CreatedBy, &rec.CreatedAt, &expiresAt, &revokedAt); err != nil {
			return nil, fmt.Errorf("scan api token: %w", err)
		}
		rec.Role = domain.Role(roleStr)
		rec.Pack = PackName(packStr)
		_ = json.Unmarshal([]byte(scopeJSON), &rec.EntityScope)
		if expiresAt.Valid {
			v := expiresAt.String
			rec.ExpiresAt = &v
		}
		if revokedAt.Valid {
			v := revokedAt.String
			rec.RevokedAt = &v
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate api tokens: %w", err)
	}
	return out, nil
}

// Revoke marks an API token revoked immediately.
func (s *TokenStore) Revoke(ctx context.Context, actor Actor, tokenID string) error {
	if err := actor.Authorize(PermTokenManage, ""); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE api_tokens SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`), now, tokenID)
	if err != nil {
		return fmt.Errorf("revoke api token: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("revoke rows affected: %w", err)
	}
	if n == 0 {
		return errfmt.New(errfmt.ExitNotFound, "token_not_found", fmt.Sprintf("active token %q not found", tokenID), "", nil)
	}
	return nil
}

func hashToken(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
