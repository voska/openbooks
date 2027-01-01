package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/store"
)

const (
	inviteTokenPrefix    = "obk_inv_"
	DefaultInviteTTL     = 7 * 24 * time.Hour
	SessionTTLShort      = 24 * time.Hour
	SessionTTLRemembered = 30 * 24 * time.Hour
	SessionCookieName    = "obk_session"
	OIDCFlowCookieName   = "obk_oidc_flow"
	OIDCFlowCookieMaxAge = 600 // 10 minutes
)

// UserStatus reflects the lifecycle state of a human OpenBooks user.
type UserStatus string

const (
	UserStatusInvited  UserStatus = "invited"
	UserStatusActive   UserStatus = "active"
	UserStatusDisabled UserStatus = "disabled"
)

// User represents a persisted human account (password, OIDC SSO, SCIM, or trusted proxy).
type User struct {
	ID                     string      `json:"id"`
	Email                  string      `json:"email"`
	DisplayName            string      `json:"display_name"`
	Role                   domain.Role `json:"role"`
	Pack                   PackName    `json:"pack"`
	EntityScope            []string    `json:"entity_scope,omitempty"`
	Status                 UserStatus  `json:"status"`
	ExpiresAt              *string     `json:"expires_at,omitempty"`
	PendingInviteExpiresAt *string     `json:"pending_invite_expires_at,omitempty"`
	ExternalID             *string     `json:"external_id,omitempty"`
	SCIMManaged            bool        `json:"scim_managed"`
	HasPassword            bool        `json:"has_password"`
	HasSSO                 bool        `json:"has_sso"`
	CreatedBy              string      `json:"created_by"`
	CreatedAt              string      `json:"created_at"`
	UpdatedAt              string      `json:"updated_at"`
	LastLoginAt            *string     `json:"last_login_at,omitempty"`
	DisabledAt             *string     `json:"disabled_at,omitempty"`
}

// CreateUserInput configures a directly created user (CLI, bootstrap, or SCIM).
type CreateUserInput struct {
	Email       string      `json:"email"`
	DisplayName string      `json:"display_name,omitempty"`
	Password    string      `json:"password,omitempty"`
	Role        domain.Role `json:"role"`
	Pack        PackName    `json:"pack,omitempty"`
	EntityScope []string    `json:"entity_scope,omitempty"`
	ExpiresAt   *string     `json:"expires_at,omitempty"`
	ExternalID  *string     `json:"external_id,omitempty"`
	SCIMManaged bool        `json:"scim_managed,omitempty"`
	Status      UserStatus  `json:"status,omitempty"`
}

// InviteUserInput configures a new or re-sent one-time user invite.
type InviteUserInput struct {
	Email       string        `json:"email"`
	DisplayName string        `json:"display_name,omitempty"`
	Role        domain.Role   `json:"role"`
	Pack        PackName      `json:"pack,omitempty"`
	EntityScope []string      `json:"entity_scope,omitempty"`
	ExpiresAt   *string       `json:"expires_at,omitempty"`
	InviteTTL   time.Duration `json:"-"`
}

// IssuedInvite pairs the user record with a one-time invite secret and path.
type IssuedInvite struct {
	User            User   `json:"user"`
	InviteID        string `json:"invite_id"`
	InviteToken     string `json:"invite_token"`
	InvitePath      string `json:"invite_path"`
	InviteExpiresAt string `json:"invite_expires_at"`
}

// InvitePreview exposes non-sensitive details shown on /invite/:token before acceptance.
type InvitePreview struct {
	Email           string      `json:"email"`
	DisplayName     string      `json:"display_name"`
	Role            domain.Role `json:"role"`
	Pack            PackName    `json:"pack"`
	EntityScope     []string    `json:"entity_scope,omitempty"`
	EntityNames     []string    `json:"entity_names,omitempty"`
	AccessExpiresAt *string     `json:"access_expires_at,omitempty"`
	InvitedBy       string      `json:"invited_by"`
	IsPasswordReset bool        `json:"is_password_reset"`
	ExpiresAt       string      `json:"expires_at"`
}

// UpdateUserInput edits mutable fields on an existing user.
type UpdateUserInput struct {
	DisplayName *string      `json:"display_name,omitempty"`
	Role        *domain.Role `json:"role,omitempty"`
	Pack        *PackName    `json:"pack,omitempty"`
	EntityScope *[]string    `json:"entity_scope,omitempty"`
	ExpiresAt   *string      `json:"expires_at,omitempty"`
	ClearExpiry bool         `json:"clear_expiry,omitempty"`
	Status      *UserStatus  `json:"status,omitempty"`
	Password    *string      `json:"password,omitempty"`
}

// SessionRecord captures a persisted HttpOnly browser session (secret never returned).
type SessionRecord struct {
	ID         string `json:"id"`
	UserID     string `json:"user_id"`
	AuthMethod string `json:"auth_method"`
	CreatedAt  string `json:"created_at"`
	ExpiresAt  string `json:"expires_at"`
	LastSeenAt string `json:"last_seen_at"`
}

// SCIMGroup represents a SCIM 2.0 group with optional OpenBooks role/pack mapping.
type SCIMGroup struct {
	ID          string   `json:"id"`
	ExternalID  *string  `json:"external_id,omitempty"`
	DisplayName string   `json:"display_name"`
	Role        *string  `json:"role,omitempty"`
	Pack        *string  `json:"pack,omitempty"`
	EntityScope []string `json:"entity_scope,omitempty"`
	MemberIDs   []string `json:"member_ids"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
}

// UserStore manages human accounts, invites, browser sessions, OIDC links, and SCIM groups.
type UserStore struct {
	db *store.DB
}

// NewUserStore creates a UserStore bound to db.
func NewUserStore(db *store.DB) *UserStore {
	return &UserStore{db: db}
}

// NormalizeEmail trims, lowercases, and validates an email address.
func NormalizeEmail(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", errfmt.New(errfmt.ExitUsage, "invalid_email", "email address is required", "", nil)
	}
	parsed, err := mail.ParseAddress(trimmed)
	if err != nil || !strings.EqualFold(parsed.Address, trimmed) || !strings.Contains(trimmed, "@") {
		return "", errfmt.New(errfmt.ExitUsage, "invalid_email", fmt.Sprintf("invalid email address %q", raw), "", err)
	}
	return trimmed, nil
}

// ActorFromUser converts a human User into the canonical RBAC Actor.
func ActorFromUser(u User, authMethod string) Actor {
	label := strings.TrimSpace(u.DisplayName)
	if label != "" && !strings.EqualFold(label, u.Email) {
		label = fmt.Sprintf("%s (%s)", label, u.Email)
	} else {
		label = u.Email
	}
	return Actor{
		ID:          "user:" + u.ID,
		Label:       label,
		Email:       u.Email,
		DisplayName: u.DisplayName,
		AuthMethod:  authMethod,
		Role:        u.Role,
		Pack:        u.Pack,
		EntityScope: u.EntityScope,
	}
}

// HasAnyUsers reports whether at least one human user row exists in the database.
func (s *UserStore) HasAnyUsers(ctx context.Context) (bool, error) {
	var n int
	if err := s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	return n > 0, nil
}

// CountActiveOwners returns how many non-expired active owner users exist.
func (s *UserStore) CountActiveOwners(ctx context.Context) (int, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	q := s.db.Rebind(`SELECT COUNT(*) FROM users
		WHERE role = 'owner' AND status = 'active' AND disabled_at IS NULL
		  AND (expires_at IS NULL OR expires_at = '' OR expires_at > ?)`)
	var n int
	if err := s.db.SQL.QueryRowContext(ctx, q, now).Scan(&n); err != nil {
		return 0, fmt.Errorf("count active owners: %w", err)
	}
	return n, nil
}

// BootstrapOwner creates the very first owner user on a fresh server (fails if any user exists).
func (s *UserStore) BootstrapOwner(ctx context.Context, email, displayName, password string) (User, error) {
	normEmail, err := NormalizeEmail(email)
	if err != nil {
		return User{}, err
	}
	pwHash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}

	tx, err := s.db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("begin bootstrap tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return User{}, fmt.Errorf("check existing users: %w", err)
	}
	if count > 0 {
		return User{}, errfmt.New(errfmt.ExitInvariantViolation, "setup_already_complete", "an owner account already exists", "Sign in instead of running initial setup.", nil)
	}

	id := domain.NewID().String()
	now := time.Now().UTC().Format(time.RFC3339)
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = normEmail
	}

	q := s.db.Rebind(`INSERT INTO users
		(id, email, display_name, password_hash, role, pack, entity_scope_json, status, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'owner', 'all', '[]', 'active', 'system:bootstrap', ?, ?)`)
	if _, err := tx.ExecContext(ctx, q, id, normEmail, name, pwHash, now, now); err != nil {
		return User{}, mapUserWriteErr(err, normEmail)
	}
	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("commit bootstrap owner: %w", err)
	}
	return s.GetUser(ctx, id)
}

// CreateUser creates a new user directly (for CLI, admin provisioning, or SCIM).
func (s *UserStore) CreateUser(ctx context.Context, actor Actor, in CreateUserInput) (User, error) {
	if err := actor.Authorize(PermTokenManage, ""); err != nil {
		return User{}, err
	}
	return s.createUserInternal(ctx, actor.ID, in)
}

func (s *UserStore) createUserInternal(ctx context.Context, createdBy string, in CreateUserInput) (User, error) {
	normEmail, err := NormalizeEmail(in.Email)
	if err != nil {
		return User{}, err
	}
	if !in.Role.Valid() {
		return User{}, errfmt.New(errfmt.ExitUsage, "invalid_role", fmt.Sprintf("invalid role %q", in.Role), "", nil)
	}
	pack := in.Pack
	if pack == "" {
		pack = PackAll
	}
	if !ValidPack(pack) {
		return User{}, errfmt.New(errfmt.ExitUsage, "invalid_pack", fmt.Sprintf("unknown pack %q", pack), "", nil)
	}
	expPtr, err := normalizeExpiry(in.ExpiresAt)
	if err != nil {
		return User{}, err
	}

	var pwHash sql.NullString
	if strings.TrimSpace(in.Password) != "" {
		h, hErr := HashPassword(in.Password)
		if hErr != nil {
			return User{}, hErr
		}
		pwHash = sql.NullString{String: h, Valid: true}
	}

	status := in.Status
	if status == "" {
		status = UserStatusActive
	}
	if status != UserStatusActive && status != UserStatusInvited && status != UserStatusDisabled {
		return User{}, errfmt.New(errfmt.ExitUsage, "invalid_status", fmt.Sprintf("invalid user status %q", status), "", nil)
	}

	scope := sanitizeScope(in.EntityScope)
	scopeJSON, err := json.Marshal(scope)
	if err != nil {
		return User{}, fmt.Errorf("marshal entity scope: %w", err)
	}

	id := domain.NewID().String()
	now := time.Now().UTC().Format(time.RFC3339)
	name := strings.TrimSpace(in.DisplayName)
	var disabledAt sql.NullString
	if status == UserStatusDisabled {
		disabledAt = sql.NullString{String: now, Valid: true}
	}
	var extID sql.NullString
	if in.ExternalID != nil && strings.TrimSpace(*in.ExternalID) != "" {
		extID = sql.NullString{String: strings.TrimSpace(*in.ExternalID), Valid: true}
	}
	scimInt := 0
	if in.SCIMManaged {
		scimInt = 1
	}

	q := s.db.Rebind(`INSERT INTO users
		(id, email, display_name, password_hash, role, pack, entity_scope_json, status, expires_at, external_id, scim_managed, created_by, created_at, updated_at, disabled_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.db.SQL.ExecContext(ctx, q,
		id, normEmail, name, pwHash, string(in.Role), string(pack), string(scopeJSON), string(status),
		nullStrPtrVal(expPtr), extID, scimInt, createdBy, now, now, disabledAt,
	); err != nil {
		return User{}, mapUserWriteErr(err, normEmail)
	}

	return s.GetUser(ctx, id)
}

// InviteUser creates an invited user (or updates an existing invited user) and issues a one-time invite link.
func (s *UserStore) InviteUser(ctx context.Context, actor Actor, in InviteUserInput) (IssuedInvite, error) {
	if err := actor.Authorize(PermTokenManage, ""); err != nil {
		return IssuedInvite{}, err
	}
	normEmail, err := NormalizeEmail(in.Email)
	if err != nil {
		return IssuedInvite{}, err
	}
	if !in.Role.Valid() {
		return IssuedInvite{}, errfmt.New(errfmt.ExitUsage, "invalid_role", fmt.Sprintf("invalid role %q", in.Role), "", nil)
	}
	pack := in.Pack
	if pack == "" {
		pack = PackAll
	}
	if !ValidPack(pack) {
		return IssuedInvite{}, errfmt.New(errfmt.ExitUsage, "invalid_pack", fmt.Sprintf("unknown pack %q", pack), "", nil)
	}
	expPtr, err := normalizeExpiry(in.ExpiresAt)
	if err != nil {
		return IssuedInvite{}, err
	}

	var u User
	existing, lookupErr := s.GetUserByEmail(ctx, normEmail)
	if lookupErr == nil {
		if existing.Status == UserStatusActive {
			return IssuedInvite{}, errfmt.New(errfmt.ExitInvariantViolation, "already_exists",
				fmt.Sprintf("user %q is already active", normEmail),
				"Edit their access in Settings instead of creating a duplicate invite.", nil)
		}
		// Refresh invited/disabled user's access settings and re-invite.
		scope := sanitizeScope(in.EntityScope)
		statusInvited := UserStatusInvited
		upd := UpdateUserInput{
			Role:        &in.Role,
			Pack:        &pack,
			EntityScope: &scope,
			ExpiresAt:   expPtr,
			ClearExpiry: expPtr == nil,
			Status:      &statusInvited,
		}
		if strings.TrimSpace(in.DisplayName) != "" {
			dn := strings.TrimSpace(in.DisplayName)
			upd.DisplayName = &dn
		}
		u, err = s.UpdateUser(ctx, actor, existing.ID, upd)
		if err != nil {
			return IssuedInvite{}, err
		}
	} else {
		u, err = s.createUserInternal(ctx, actor.ID, CreateUserInput{
			Email:       normEmail,
			DisplayName: in.DisplayName,
			Role:        in.Role,
			Pack:        pack,
			EntityScope: in.EntityScope,
			ExpiresAt:   expPtr,
			Status:      UserStatusInvited,
		})
		if err != nil {
			return IssuedInvite{}, err
		}
	}

	return s.mintInviteForUser(ctx, actor.ID, u, in.InviteTTL)
}

// ReinviteUser mints a fresh one-time invite link for an existing invited (or passwordless) user,
// revoking any previous unused invites for that user.
func (s *UserStore) ReinviteUser(ctx context.Context, actor Actor, userID string, ttl time.Duration) (IssuedInvite, error) {
	if err := actor.Authorize(PermTokenManage, ""); err != nil {
		return IssuedInvite{}, err
	}
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return IssuedInvite{}, err
	}
	if u.Status == UserStatusDisabled {
		return IssuedInvite{}, errfmt.New(errfmt.ExitInvariantViolation, "user_disabled", "cannot invite a disabled user", "Re-enable the user first.", nil)
	}
	return s.mintInviteForUser(ctx, actor.ID, u, ttl)
}

func (s *UserStore) mintInviteForUser(ctx context.Context, createdBy string, u User, ttl time.Duration) (IssuedInvite, error) {
	if ttl <= 0 {
		ttl = DefaultInviteTTL
	}
	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		return IssuedInvite{}, fmt.Errorf("generate invite entropy: %w", err)
	}
	rawToken := inviteTokenPrefix + base64.RawURLEncoding.EncodeToString(rawBytes)
	tokenHash := hashToken(rawToken)
	inviteID := domain.NewID().String()
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	expStr := now.Add(ttl).Format(time.RFC3339)

	// Revoke prior unaccepted invites for this user so only the newest link works.
	_, _ = s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE user_invites SET revoked_at = ? WHERE user_id = ? AND accepted_at IS NULL AND revoked_at IS NULL`), nowStr, u.ID)

	q := s.db.Rebind(`INSERT INTO user_invites (id, user_id, token_hash, created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?)`)
	if _, err := s.db.SQL.ExecContext(ctx, q, inviteID, u.ID, tokenHash, createdBy, nowStr, expStr); err != nil {
		return IssuedInvite{}, fmt.Errorf("insert user invite: %w", err)
	}

	return IssuedInvite{
		User:            u,
		InviteID:        inviteID,
		InviteToken:     rawToken,
		InvitePath:      "/invite/" + rawToken,
		InviteExpiresAt: expStr,
	}, nil
}

// PreviewInvite validates a one-time invite secret without consuming it.
func (s *UserStore) PreviewInvite(ctx context.Context, rawToken string) (InvitePreview, error) {
	inv, u, err := s.lookupValidInvite(ctx, rawToken)
	if err != nil {
		return InvitePreview{}, err
	}
	inviterName := s.resolveInviterName(ctx, inv.createdBy)
	entityNames := s.resolveEntityNames(ctx, u.EntityScope)
	return InvitePreview{
		Email:           u.Email,
		DisplayName:     u.DisplayName,
		Role:            u.Role,
		Pack:            u.Pack,
		EntityScope:     u.EntityScope,
		EntityNames:     entityNames,
		AccessExpiresAt: u.ExpiresAt,
		InvitedBy:       inviterName,
		IsPasswordReset: u.Status == UserStatusActive,
		ExpiresAt:       inv.expiresAt,
	}, nil
}

type inviteRow struct {
	id        string
	userID    string
	createdBy string
	expiresAt string
}

func (s *UserStore) lookupValidInvite(ctx context.Context, rawToken string) (inviteRow, User, error) {
	trimmed := strings.TrimSpace(rawToken)
	if trimmed == "" {
		return inviteRow{}, User{}, errfmt.New(errfmt.ExitNotFound, "invite_not_found", "invite link is invalid", "", nil)
	}
	tokenHash := hashToken(trimmed)
	var (
		inv                 inviteRow
		acceptedAt, revoked sql.NullString
	)
	q := s.db.Rebind(`SELECT id, user_id, created_by, expires_at, accepted_at, revoked_at FROM user_invites WHERE token_hash = ?`)
	err := s.db.SQL.QueryRowContext(ctx, q, tokenHash).Scan(&inv.id, &inv.userID, &inv.createdBy, &inv.expiresAt, &acceptedAt, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return inviteRow{}, User{}, errfmt.New(errfmt.ExitNotFound, "invite_not_found", "this invite link is invalid or has already been replaced", "Ask your administrator to send a new invite link.", nil)
	}
	if err != nil {
		return inviteRow{}, User{}, fmt.Errorf("lookup invite: %w", err)
	}
	if acceptedAt.Valid && acceptedAt.String != "" {
		return inviteRow{}, User{}, errfmt.New(errfmt.ExitInvariantViolation, "invite_already_used", "this invite link has already been used", "Sign in with your account instead.", nil)
	}
	if revoked.Valid && revoked.String != "" {
		return inviteRow{}, User{}, errfmt.New(errfmt.ExitInvariantViolation, "invite_revoked", "this invite link is no longer valid", "Ask your administrator for a fresh invite link.", nil)
	}
	if exp, pErr := time.Parse(time.RFC3339, inv.expiresAt); pErr == nil && time.Now().UTC().After(exp) {
		inviter := s.resolveInviterName(ctx, inv.createdBy)
		msg := "This invite has expired. Ask an owner for a new link."
		if inviter != "" && inviter != "An owner" {
			msg = fmt.Sprintf("This invite has expired. Ask %s for a new link.", inviter)
		}
		return inviteRow{}, User{}, errfmt.New(errfmt.ExitInvariantViolation, "invite_expired", msg, "", nil)
	}
	u, err := s.GetUser(ctx, inv.userID)
	if err != nil {
		return inviteRow{}, User{}, err
	}
	if u.Status == UserStatusDisabled {
		return inviteRow{}, User{}, errfmt.New(errfmt.ExitForbidden, "user_disabled", "Your access has been turned off. Ask an owner if you need it back.", "", nil)
	}
	if isUserExpired(u) {
		return inviteRow{}, User{}, accessExpiredErr(u)
	}
	return inv, u, nil
}

// AcceptInvite consumes a one-time invite link, sets the user's Argon2id password, and activates the account.
func (s *UserStore) AcceptInvite(ctx context.Context, rawToken, displayName, password string) (User, error) {
	inv, u, err := s.lookupValidInvite(ctx, rawToken)
	if err != nil {
		return User{}, err
	}
	pwHash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = u.DisplayName
	}

	tx, err := s.db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("begin accept invite tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE user_invites SET accepted_at = ? WHERE id = ? AND accepted_at IS NULL AND revoked_at IS NULL`), now, inv.id)
	if err != nil {
		return User{}, fmt.Errorf("consume invite: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return User{}, errfmt.New(errfmt.ExitInvariantViolation, "invite_already_used", "this invite link has already been used", "", nil)
	}
	_, _ = tx.ExecContext(ctx, s.db.Rebind(`UPDATE user_invites SET revoked_at = ? WHERE user_id = ? AND id != ? AND accepted_at IS NULL AND revoked_at IS NULL`), now, u.ID, inv.id)

	if _, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE users SET display_name = ?, password_hash = ?, status = 'active', disabled_at = NULL, updated_at = ?, last_login_at = ? WHERE id = ?`),
		name, pwHash, now, now, u.ID,
	); err != nil {
		return User{}, fmt.Errorf("activate invited user: %w", err)
	}
	if u.Status == UserStatusActive {
		// Password reset revokes all older sessions for safety.
		_, _ = tx.ExecContext(ctx, s.db.Rebind(`UPDATE web_sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`), now, u.ID)
	}
	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("commit accept invite: %w", err)
	}
	return s.GetUser(ctx, u.ID)
}

// AcceptInviteViaOIDC activates an invited user via verified OIDC SSO identity (strictly requiring matching email).
func (s *UserStore) AcceptInviteViaOIDC(ctx context.Context, rawToken, issuer, subject, verifiedEmail, displayName string) (User, error) {
	inv, u, err := s.lookupValidInvite(ctx, rawToken)
	if err != nil {
		return User{}, err
	}
	normEmail, err := NormalizeEmail(verifiedEmail)
	if err != nil {
		return User{}, errfmt.New(errfmt.ExitForbidden, "oidc_email_missing", "your SSO provider did not return a verified email address", "", err)
	}
	if !strings.EqualFold(normEmail, u.Email) {
		return User{}, errfmt.New(errfmt.ExitForbidden, "invite_email_mismatch",
			fmt.Sprintf("this invite was sent to %s, but you signed in as %s", u.Email, normEmail),
			"Sign in with the invited email address or accept with a password instead.", nil)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	name := strings.TrimSpace(u.DisplayName)
	if name == "" {
		name = strings.TrimSpace(displayName)
	}

	tx, err := s.db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("begin oidc invite tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE user_invites SET accepted_at = ? WHERE id = ? AND accepted_at IS NULL AND revoked_at IS NULL`), now, inv.id)
	if err != nil {
		return User{}, fmt.Errorf("consume oidc invite: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return User{}, errfmt.New(errfmt.ExitInvariantViolation, "invite_already_used", "this invite link has already been used", "", nil)
	}
	_, _ = tx.ExecContext(ctx, s.db.Rebind(`UPDATE user_invites SET revoked_at = ? WHERE user_id = ? AND id != ? AND accepted_at IS NULL AND revoked_at IS NULL`), now, u.ID, inv.id)

	if _, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE users SET display_name = ?, oidc_issuer = ?, oidc_subject = ?, status = 'active', disabled_at = NULL, updated_at = ?, last_login_at = ? WHERE id = ?`),
		name, issuer, subject, now, now, u.ID,
	); err != nil {
		return User{}, fmt.Errorf("link oidc invited user: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("commit oidc invite: %w", err)
	}
	return s.GetUser(ctx, u.ID)
}

// AuthenticatePassword verifies email + password credentials using constant-time Argon2id comparison.
func (s *UserStore) AuthenticatePassword(ctx context.Context, email, password string) (User, error) {
	normEmail, err := NormalizeEmail(email)
	if err != nil {
		verifyDummyPassword(password)
		return User{}, errfmt.New(errfmt.ExitAuthRequired, "invalid_credentials", "invalid email or password", "", nil)
	}

	var (
		id, statusStr string
		pwHash        sql.NullString
		expiresAt     sql.NullString
		disabledAt    sql.NullString
	)
	q := s.db.Rebind(`SELECT id, status, password_hash, expires_at, disabled_at FROM users WHERE email = ?`)
	err = s.db.SQL.QueryRowContext(ctx, q, normEmail).Scan(&id, &statusStr, &pwHash, &expiresAt, &disabledAt)
	if errors.Is(err, sql.ErrNoRows) {
		verifyDummyPassword(password)
		return User{}, errfmt.New(errfmt.ExitAuthRequired, "invalid_credentials", "invalid email or password", "", nil)
	}
	if err != nil {
		return User{}, fmt.Errorf("query user for password auth: %w", err)
	}
	if !pwHash.Valid || pwHash.String == "" {
		verifyDummyPassword(password)
		return User{}, errfmt.New(errfmt.ExitAuthRequired, "invalid_credentials", "invalid email or password", "If your account uses SSO, click Continue with SSO instead.", nil)
	}
	if !VerifyPassword(password, pwHash.String) {
		return User{}, errfmt.New(errfmt.ExitAuthRequired, "invalid_credentials", "invalid email or password", "", nil)
	}

	u, err := s.GetUser(ctx, id)
	if err != nil {
		return User{}, err
	}
	if err := checkUserActive(u); err != nil {
		return User{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE users SET last_login_at = ? WHERE id = ?`), now, u.ID)
	u.LastLoginAt = &now
	return u, nil
}

// ResolveOIDCLogin authenticates or JIT-provisions a user from a verified OIDC ID token.
func (s *UserStore) ResolveOIDCLogin(
	ctx context.Context,
	issuer, subject, email string,
	emailVerified bool,
	displayName string,
	allowedDomains []string,
	defaultRole domain.Role,
) (User, error) {
	now := time.Now().UTC().Format(time.RFC3339)

	// 1. Exact (issuer, subject) lookup first (survives email renames at the IdP).
	var existingID string
	qSub := s.db.Rebind(`SELECT id FROM users WHERE oidc_issuer = ? AND oidc_subject = ?`)
	if err := s.db.SQL.QueryRowContext(ctx, qSub, issuer, subject).Scan(&existingID); err == nil && existingID != "" {
		u, uErr := s.GetUser(ctx, existingID)
		if uErr != nil {
			return User{}, uErr
		}
		if err := checkUserActive(u); err != nil {
			return User{}, err
		}
		_, _ = s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE users SET last_login_at = ? WHERE id = ?`), now, u.ID)
		u.LastLoginAt = &now
		return u, nil
	}

	// 2. Match by verified email (links pre-invited, SCIM-provisioned, or existing users).
	if !emailVerified {
		return User{}, errfmt.New(errfmt.ExitForbidden, "oidc_email_unverified", "your SSO provider has not verified this email address", "", nil)
	}
	normEmail, err := NormalizeEmail(email)
	if err != nil {
		return User{}, errfmt.New(errfmt.ExitForbidden, "oidc_email_missing", "your SSO provider did not return an email address", "", err)
	}

	if u, uErr := s.GetUserByEmail(ctx, normEmail); uErr == nil {
		if u.Status == UserStatusDisabled {
			return User{}, errfmt.New(errfmt.ExitForbidden, "user_disabled", "Your access has been turned off. Ask an owner if you need it back.", "", nil)
		}
		if isUserExpired(u) {
			return User{}, accessExpiredErr(u)
		}
		name := strings.TrimSpace(u.DisplayName)
		if name == "" {
			name = strings.TrimSpace(displayName)
		}
		if _, err := s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE users SET oidc_issuer = ?, oidc_subject = ?, display_name = ?, status = 'active', updated_at = ?, last_login_at = ? WHERE id = ?`),
			issuer, subject, name, now, now, u.ID,
		); err != nil {
			return User{}, fmt.Errorf("link oidc user: %w", err)
		}
		_, _ = s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE user_invites SET accepted_at = ? WHERE user_id = ? AND accepted_at IS NULL AND revoked_at IS NULL`), now, u.ID)
		return s.GetUser(ctx, u.ID)
	}

	// 3. Optional domain-based JIT provisioning (only when operator explicitly configured allowedDomains).
	if len(allowedDomains) > 0 && emailMatchesDomain(normEmail, allowedDomains) {
		role := defaultRole
		if !role.Valid() {
			role = domain.RoleReadOnly
		}
		pack := PackAll
		if role == domain.RoleReadOnly {
			pack = PackReportingOnly
		}
		u, cErr := s.createUserInternal(ctx, "system:oidc", CreateUserInput{
			Email:       normEmail,
			DisplayName: strings.TrimSpace(displayName),
			Role:        role,
			Pack:        pack,
			Status:      UserStatusActive,
		})
		if cErr != nil {
			return User{}, cErr
		}
		_, _ = s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE users SET oidc_issuer = ?, oidc_subject = ?, last_login_at = ? WHERE id = ?`), issuer, subject, now, u.ID)
		return s.GetUser(ctx, u.ID)
	}

	return User{}, errfmt.New(errfmt.ExitForbidden, "user_not_invited",
		fmt.Sprintf("%s doesn't have access here. Try another account, or ask for an invite to this address.", normEmail),
		"", nil)
}

// ResolveProxyUser resolves a user authenticated by a trusted reverse proxy header.
func (s *UserStore) ResolveProxyUser(ctx context.Context, email, displayName string, autoProvisionRole domain.Role) (User, error) {
	normEmail, err := NormalizeEmail(email)
	if err != nil {
		return User{}, errfmt.New(errfmt.ExitAuthRequired, "proxy_email_invalid", "invalid reverse-proxy user email header", "", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if u, uErr := s.GetUserByEmail(ctx, normEmail); uErr == nil {
		if u.Status == UserStatusDisabled {
			return User{}, errfmt.New(errfmt.ExitForbidden, "user_disabled", "this account has been disabled", "", nil)
		}
		if isUserExpired(u) {
			return User{}, errfmt.New(errfmt.ExitForbidden, "access_expired", "access for this account has expired", "", nil)
		}
		if u.Status == UserStatusInvited {
			name := strings.TrimSpace(u.DisplayName)
			if name == "" {
				name = strings.TrimSpace(displayName)
			}
			_, _ = s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE users SET status = 'active', display_name = ?, updated_at = ?, last_login_at = ? WHERE id = ?`), name, now, now, u.ID)
			_, _ = s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE user_invites SET accepted_at = ? WHERE user_id = ? AND accepted_at IS NULL AND revoked_at IS NULL`), now, u.ID)
			return s.GetUser(ctx, u.ID)
		}
		return u, nil
	}

	if autoProvisionRole.Valid() {
		pack := PackAll
		if autoProvisionRole == domain.RoleReadOnly {
			pack = PackReportingOnly
		}
		return s.createUserInternal(ctx, "system:proxy", CreateUserInput{
			Email:       normEmail,
			DisplayName: strings.TrimSpace(displayName),
			Role:        autoProvisionRole,
			Pack:        pack,
			Status:      UserStatusActive,
		})
	}

	return User{}, errfmt.New(errfmt.ExitForbidden, "user_not_invited",
		fmt.Sprintf("no OpenBooks account exists for %s", normEmail),
		"Ask an owner to invite this email in Settings → People.", nil)
}

// CreateSession mints a cryptographically random HttpOnly cookie secret and persists its SHA-256 hash.
func (s *UserStore) CreateSession(ctx context.Context, userID, authMethod, userAgent, ipAddr string, remember bool) (string, SessionRecord, error) {
	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		return "", SessionRecord{}, fmt.Errorf("generate session entropy: %w", err)
	}
	secret := base64.RawURLEncoding.EncodeToString(rawBytes)
	sessHash := hashToken(secret)
	id := domain.NewID().String()
	now := time.Now().UTC()
	ttl := SessionTTLShort
	if remember {
		ttl = SessionTTLRemembered
	}
	nowStr := now.Format(time.RFC3339)
	expStr := now.Add(ttl).Format(time.RFC3339)
	if len(userAgent) > 256 {
		userAgent = userAgent[:256]
	}

	q := s.db.Rebind(`INSERT INTO web_sessions (id, user_id, session_hash, auth_method, user_agent, ip_address, created_at, expires_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.db.SQL.ExecContext(ctx, q, id, userID, sessHash, authMethod, userAgent, ipAddr, nowStr, expStr, nowStr); err != nil {
		return "", SessionRecord{}, fmt.Errorf("insert web session: %w", err)
	}
	return secret, SessionRecord{
		ID:         id,
		UserID:     userID,
		AuthMethod: authMethod,
		CreatedAt:  nowStr,
		ExpiresAt:  expStr,
		LastSeenAt: nowStr,
	}, nil
}

// ResolveSession validates an HttpOnly cookie secret and returns the active user's Actor.
func (s *UserStore) ResolveSession(ctx context.Context, rawSecret string) (Actor, User, error) {
	trimmed := strings.TrimSpace(rawSecret)
	if trimmed == "" {
		return Actor{}, User{}, errfmt.New(errfmt.ExitAuthRequired, "missing_session", "session cookie missing", "", nil)
	}
	sessHash := hashToken(trimmed)
	var (
		sessID, userID, authMethod, expiresAt string
		revokedAt                             sql.NullString
	)
	q := s.db.Rebind(`SELECT id, user_id, auth_method, expires_at, revoked_at FROM web_sessions WHERE session_hash = ?`)
	err := s.db.SQL.QueryRowContext(ctx, q, sessHash).Scan(&sessID, &userID, &authMethod, &expiresAt, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Actor{}, User{}, errfmt.New(errfmt.ExitAuthRequired, "invalid_session", "session is invalid", "", nil)
	}
	if err != nil {
		return Actor{}, User{}, fmt.Errorf("lookup web session: %w", err)
	}
	if revokedAt.Valid && revokedAt.String != "" {
		return Actor{}, User{}, errfmt.New(errfmt.ExitAuthRequired, "session_revoked", "session has been signed out", "", nil)
	}
	if exp, pErr := time.Parse(time.RFC3339, expiresAt); pErr == nil && time.Now().UTC().After(exp) {
		return Actor{}, User{}, errfmt.New(errfmt.ExitAuthRequired, "session_expired", "session has expired", "", nil)
	}

	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return Actor{}, User{}, err
	}
	if err := checkUserActive(u); err != nil {
		return Actor{}, User{}, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE web_sessions SET last_seen_at = ? WHERE id = ?`), now, sessID)
	return ActorFromUser(u, authMethod), u, nil
}

// RevokeSession signs out a single browser session.
func (s *UserStore) RevokeSession(ctx context.Context, rawSecret string) error {
	trimmed := strings.TrimSpace(rawSecret)
	if trimmed == "" {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE web_sessions SET revoked_at = ? WHERE session_hash = ? AND revoked_at IS NULL`), now, hashToken(trimmed)); err != nil {
		return fmt.Errorf("revoke web session: %w", err)
	}
	return nil
}

// RevokeAllUserSessions revokes every active browser session for userID.
func (s *UserStore) RevokeAllUserSessions(ctx context.Context, actor Actor, userID string) error {
	if err := actor.Authorize(PermTokenManage, ""); err != nil {
		return err
	}
	return s.revokeAllUserSessionsInternal(ctx, userID)
}

func (s *UserStore) revokeAllUserSessionsInternal(ctx context.Context, userID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE web_sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`), now, userID); err != nil {
		return fmt.Errorf("revoke user web sessions: %w", err)
	}
	return nil
}

// ListUsers returns all users ordered newest first.
func (s *UserStore) ListUsers(ctx context.Context, actor Actor) ([]User, error) {
	if err := actor.Authorize(PermTokenManage, ""); err != nil {
		return nil, err
	}
	return s.listUsersInternal(ctx)
}

func (s *UserStore) listUsersInternal(ctx context.Context) ([]User, error) {
	rows, err := s.db.SQL.QueryContext(ctx, `
		SELECT u.id, u.email, u.display_name, u.password_hash, u.role, u.pack, u.entity_scope_json, u.status,
		       u.expires_at,
		       (SELECT MAX(i.expires_at) FROM user_invites i WHERE i.user_id = u.id AND i.accepted_at IS NULL AND i.revoked_at IS NULL) AS pending_invite_expires_at,
		       u.external_id, u.scim_managed, u.oidc_issuer, u.oidc_subject,
		       u.created_by, u.created_at, u.updated_at, u.last_login_at, u.disabled_at
		FROM users u
		ORDER BY u.created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]User, 0)
	for rows.Next() {
		u, err := scanUserRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate users: %w", err)
	}
	return out, nil
}

// GetUser fetches a user by ULID.
func (s *UserStore) GetUser(ctx context.Context, userID string) (User, error) {
	q := s.db.Rebind(`
		SELECT u.id, u.email, u.display_name, u.password_hash, u.role, u.pack, u.entity_scope_json, u.status,
		       u.expires_at,
		       (SELECT MAX(i.expires_at) FROM user_invites i WHERE i.user_id = u.id AND i.accepted_at IS NULL AND i.revoked_at IS NULL) AS pending_invite_expires_at,
		       u.external_id, u.scim_managed, u.oidc_issuer, u.oidc_subject,
		       u.created_by, u.created_at, u.updated_at, u.last_login_at, u.disabled_at
		FROM users u
		WHERE u.id = ?`)
	u, err := scanUserRow(s.db.SQL.QueryRowContext(ctx, q, strings.TrimSpace(userID)))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, errfmt.New(errfmt.ExitNotFound, "user_not_found", fmt.Sprintf("user %q not found", userID), "", nil)
	}
	return u, err
}

// GetUserByEmail fetches a user by normalized email.
func (s *UserStore) GetUserByEmail(ctx context.Context, email string) (User, error) {
	normEmail, err := NormalizeEmail(email)
	if err != nil {
		return User{}, err
	}
	q := s.db.Rebind(`
		SELECT u.id, u.email, u.display_name, u.password_hash, u.role, u.pack, u.entity_scope_json, u.status,
		       u.expires_at,
		       (SELECT MAX(i.expires_at) FROM user_invites i WHERE i.user_id = u.id AND i.accepted_at IS NULL AND i.revoked_at IS NULL) AS pending_invite_expires_at,
		       u.external_id, u.scim_managed, u.oidc_issuer, u.oidc_subject,
		       u.created_by, u.created_at, u.updated_at, u.last_login_at, u.disabled_at
		FROM users u
		WHERE u.email = ?`)
	u, err := scanUserRow(s.db.SQL.QueryRowContext(ctx, q, normEmail))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, errfmt.New(errfmt.ExitNotFound, "user_not_found", fmt.Sprintf("user %q not found", normEmail), "", nil)
	}
	return u, err
}

// GetUserByIDOrEmail resolves a user by ULID or email address.
func (s *UserStore) GetUserByIDOrEmail(ctx context.Context, idOrEmail string) (User, error) {
	trimmed := strings.TrimSpace(idOrEmail)
	if strings.Contains(trimmed, "@") {
		return s.GetUserByEmail(ctx, trimmed)
	}
	return s.GetUser(ctx, trimmed)
}

// UpdateUser updates role, pack, entity scope, expiry, status, display name, or password.
// Refuses disabling or demoting the last active owner.
func (s *UserStore) UpdateUser(ctx context.Context, actor Actor, userID string, in UpdateUserInput) (User, error) {
	if err := actor.Authorize(PermTokenManage, ""); err != nil {
		return User{}, err
	}
	return s.updateUserInternal(ctx, userID, in)
}

func (s *UserStore) updateUserInternal(ctx context.Context, userID string, in UpdateUserInput) (User, error) {
	cur, err := s.GetUser(ctx, userID)
	if err != nil {
		return User{}, err
	}

	nextName := cur.DisplayName
	if in.DisplayName != nil {
		nextName = strings.TrimSpace(*in.DisplayName)
	}
	nextRole := cur.Role
	if in.Role != nil {
		if !in.Role.Valid() {
			return User{}, errfmt.New(errfmt.ExitUsage, "invalid_role", fmt.Sprintf("invalid role %q", *in.Role), "", nil)
		}
		nextRole = *in.Role
	}
	nextPack := cur.Pack
	if in.Pack != nil {
		if !ValidPack(*in.Pack) {
			return User{}, errfmt.New(errfmt.ExitUsage, "invalid_pack", fmt.Sprintf("unknown pack %q", *in.Pack), "", nil)
		}
		nextPack = *in.Pack
	}
	nextScope := cur.EntityScope
	if in.EntityScope != nil {
		nextScope = sanitizeScope(*in.EntityScope)
	}
	nextStatus := cur.Status
	if in.Status != nil {
		if *in.Status != UserStatusActive && *in.Status != UserStatusInvited && *in.Status != UserStatusDisabled {
			return User{}, errfmt.New(errfmt.ExitUsage, "invalid_status", fmt.Sprintf("invalid user status %q", *in.Status), "", nil)
		}
		nextStatus = *in.Status
	}
	nextExp := cur.ExpiresAt
	if in.ClearExpiry {
		nextExp = nil
	} else if in.ExpiresAt != nil {
		expPtr, eErr := normalizeExpiry(in.ExpiresAt)
		if eErr != nil {
			return User{}, eErr
		}
		nextExp = expPtr
	}

	// Safety invariant: never demote or disable the last active owner.
	wasActiveOwner := cur.Role == domain.RoleOwner && cur.Status == UserStatusActive && !isUserExpired(cur)
	willBeActiveOwner := nextRole == domain.RoleOwner && nextStatus == UserStatusActive && (nextExp == nil || !isTimeExpired(*nextExp))
	if wasActiveOwner && !willBeActiveOwner {
		owners, cErr := s.CountActiveOwners(ctx)
		if cErr != nil {
			return User{}, cErr
		}
		if owners <= 1 {
			return User{}, errfmt.New(errfmt.ExitInvariantViolation, "last_owner_protected",
				"cannot disable or demote the last active owner",
				"Promote another active user to owner first.", nil)
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	var disabledAt sql.NullString
	if nextStatus == UserStatusDisabled {
		if cur.DisabledAt != nil {
			disabledAt = sql.NullString{String: *cur.DisabledAt, Valid: true}
		} else {
			disabledAt = sql.NullString{String: now, Valid: true}
		}
	}
	scopeJSON, err := json.Marshal(nextScope)
	if err != nil {
		return User{}, fmt.Errorf("marshal entity scope: %w", err)
	}

	if in.Password != nil && strings.TrimSpace(*in.Password) != "" {
		pwHash, hErr := HashPassword(*in.Password)
		if hErr != nil {
			return User{}, hErr
		}
		q := s.db.Rebind(`UPDATE users SET display_name = ?, role = ?, pack = ?, entity_scope_json = ?, status = ?, expires_at = ?, disabled_at = ?, password_hash = ?, updated_at = ? WHERE id = ?`)
		if _, err := s.db.SQL.ExecContext(ctx, q, nextName, string(nextRole), string(nextPack), string(scopeJSON), string(nextStatus), nullStrPtrVal(nextExp), disabledAt, pwHash, now, cur.ID); err != nil {
			return User{}, fmt.Errorf("update user with password: %w", err)
		}
	} else {
		q := s.db.Rebind(`UPDATE users SET display_name = ?, role = ?, pack = ?, entity_scope_json = ?, status = ?, expires_at = ?, disabled_at = ?, updated_at = ? WHERE id = ?`)
		if _, err := s.db.SQL.ExecContext(ctx, q, nextName, string(nextRole), string(nextPack), string(scopeJSON), string(nextStatus), nullStrPtrVal(nextExp), disabledAt, now, cur.ID); err != nil {
			return User{}, fmt.Errorf("update user: %w", err)
		}
	}

	if nextStatus == UserStatusDisabled {
		_ = s.revokeAllUserSessionsInternal(ctx, cur.ID)
	}
	return s.GetUser(ctx, cur.ID)
}

/* ---------- SCIM 2.0 Store Operations ---------- */

// SCIMListUsers returns users optionally filtered by userName or externalId (RFC 7644).
func (s *UserStore) SCIMListUsers(ctx context.Context, filterAttr, filterVal string) ([]User, error) {
	all, err := s.listUsersInternal(ctx)
	if err != nil {
		return nil, err
	}
	if filterAttr == "" {
		return all, nil
	}
	want := strings.ToLower(strings.TrimSpace(filterVal))
	out := make([]User, 0)
	for _, u := range all {
		switch strings.ToLower(filterAttr) {
		case "username", "emails.value":
			if strings.EqualFold(u.Email, want) {
				out = append(out, u)
			}
		case "externalid":
			if u.ExternalID != nil && strings.EqualFold(*u.ExternalID, want) {
				out = append(out, u)
			}
		}
	}
	return out, nil
}

// SCIMCreateUser provisions a SCIM-managed user.
func (s *UserStore) SCIMCreateUser(ctx context.Context, in CreateUserInput) (User, error) {
	in.SCIMManaged = true
	if in.Role == "" {
		in.Role = domain.RoleReadOnly
	}
	if in.Pack == "" {
		if in.Role == domain.RoleReadOnly {
			in.Pack = PackReportingOnly
		} else {
			in.Pack = PackAll
		}
	}
	return s.createUserInternal(ctx, "system:scim", in)
}

// SCIMReplaceUser replaces mutable SCIM fields (email, displayName, externalId, active, role).
func (s *UserStore) SCIMReplaceUser(ctx context.Context, userID, email, displayName string, externalID *string, active bool, role *domain.Role) (User, error) {
	cur, err := s.GetUser(ctx, userID)
	if err != nil {
		return User{}, err
	}
	nextEmail := cur.Email
	if strings.TrimSpace(email) != "" {
		norm, eErr := NormalizeEmail(email)
		if eErr != nil {
			return User{}, eErr
		}
		nextEmail = norm
	}
	status := UserStatusActive
	if !active {
		status = UserStatusDisabled
	}
	upd := UpdateUserInput{
		DisplayName: &displayName,
		Status:      &status,
		Role:        role,
	}
	if _, err := s.updateUserInternal(ctx, userID, upd); err != nil {
		return User{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var ext sql.NullString
	if externalID != nil && strings.TrimSpace(*externalID) != "" {
		ext = sql.NullString{String: strings.TrimSpace(*externalID), Valid: true}
	} else if cur.ExternalID != nil {
		ext = sql.NullString{String: *cur.ExternalID, Valid: true}
	}
	if _, err := s.db.SQL.ExecContext(ctx, s.db.Rebind(`UPDATE users SET email = ?, external_id = ?, scim_managed = 1, updated_at = ? WHERE id = ?`), nextEmail, ext, now, userID); err != nil {
		return User{}, mapUserWriteErr(err, nextEmail)
	}
	return s.GetUser(ctx, userID)
}

// SCIMDeactivateUser soft-disables a SCIM user and revokes all active browser sessions.
func (s *UserStore) SCIMDeactivateUser(ctx context.Context, userID string) error {
	st := UserStatusDisabled
	_, err := s.updateUserInternal(ctx, userID, UpdateUserInput{Status: &st})
	return err
}

// SCIMListGroups lists SCIM 2.0 groups with member IDs.
func (s *UserStore) SCIMListGroups(ctx context.Context, displayNameFilter string) ([]SCIMGroup, error) {
	rows, err := s.db.SQL.QueryContext(ctx, `SELECT id, external_id, display_name, role, pack, entity_scope_json, created_at, updated_at FROM scim_groups ORDER BY display_name ASC`)
	if err != nil {
		return nil, fmt.Errorf("list scim groups: %w", err)
	}
	defer func() { _ = rows.Close() }()

	groups := make([]SCIMGroup, 0)
	for rows.Next() {
		g, err := scanSCIMGroupRow(rows)
		if err != nil {
			return nil, err
		}
		if displayNameFilter != "" && !strings.EqualFold(g.DisplayName, displayNameFilter) {
			continue
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate scim groups: %w", err)
	}
	for i := range groups {
		m, err := s.listSCIMGroupMemberIDs(ctx, groups[i].ID)
		if err != nil {
			return nil, err
		}
		groups[i].MemberIDs = m
	}
	return groups, nil
}

// SCIMGetGroup fetches a single SCIM 2.0 group by ID.
func (s *UserStore) SCIMGetGroup(ctx context.Context, id string) (SCIMGroup, error) {
	q := s.db.Rebind(`SELECT id, external_id, display_name, role, pack, entity_scope_json, created_at, updated_at FROM scim_groups WHERE id = ?`)
	g, err := scanSCIMGroupRow(s.db.SQL.QueryRowContext(ctx, q, strings.TrimSpace(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return SCIMGroup{}, errfmt.New(errfmt.ExitNotFound, "group_not_found", fmt.Sprintf("SCIM group %q not found", id), "", nil)
	}
	if err != nil {
		return SCIMGroup{}, err
	}
	m, err := s.listSCIMGroupMemberIDs(ctx, g.ID)
	if err != nil {
		return SCIMGroup{}, err
	}
	g.MemberIDs = m
	return g, nil
}

// SCIMCreateGroup creates a SCIM 2.0 group and optionally maps well-known names to OpenBooks roles.
func (s *UserStore) SCIMCreateGroup(ctx context.Context, displayName string, externalID *string, memberIDs []string) (SCIMGroup, error) {
	name := strings.TrimSpace(displayName)
	if name == "" {
		return SCIMGroup{}, errfmt.New(errfmt.ExitUsage, "invalid_group_name", "group displayName is required", "", nil)
	}
	id := domain.NewID().String()
	now := time.Now().UTC().Format(time.RFC3339)
	mappedRole, mappedPack := inferSCIMGroupRole(name)

	var ext sql.NullString
	if externalID != nil && strings.TrimSpace(*externalID) != "" {
		ext = sql.NullString{String: strings.TrimSpace(*externalID), Valid: true}
	}
	q := s.db.Rebind(`INSERT INTO scim_groups (id, external_id, display_name, role, pack, entity_scope_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, '[]', ?, ?)`)
	if _, err := s.db.SQL.ExecContext(ctx, q, id, ext, name, nullStrPtrVal(mappedRole), nullStrPtrVal(mappedPack), now, now); err != nil {
		return SCIMGroup{}, mapGroupWriteErr(err, name)
	}
	if err := s.SCIMSetGroupMembers(ctx, id, memberIDs); err != nil {
		return SCIMGroup{}, err
	}
	return s.SCIMGetGroup(ctx, id)
}

// SCIMSetGroupMembers replaces membership on a SCIM group and recalculates affected users' mapped roles.
func (s *UserStore) SCIMSetGroupMembers(ctx context.Context, groupID string, memberIDs []string) error {
	prev, err := s.listSCIMGroupMemberIDs(ctx, groupID)
	if err != nil {
		return fmt.Errorf("query scim group roles: %w", err)
	}
	tx, err := s.db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin scim group members tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, s.db.Rebind(`DELETE FROM scim_group_members WHERE group_id = ?`), groupID); err != nil {
		return fmt.Errorf("clear scim group members: %w", err)
	}
	seen := map[string]bool{}
	for _, uid := range memberIDs {
		uid = strings.TrimSpace(uid)
		if uid == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		if _, err := tx.ExecContext(ctx, s.db.Rebind(`INSERT INTO scim_group_members (group_id, user_id) VALUES (?, ?)`), groupID, uid); err != nil {
			return fmt.Errorf("insert scim group member: %w", err)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = tx.ExecContext(ctx, s.db.Rebind(`UPDATE scim_groups SET updated_at = ? WHERE id = ?`), now, groupID)
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit scim group members: %w", err)
	}

	affected := map[string]bool{}
	for _, uid := range prev {
		affected[uid] = true
	}
	for uid := range seen {
		affected[uid] = true
	}
	for uid := range affected {
		_ = s.reconcileSCIMGroupRoleForUser(ctx, uid)
	}
	return nil
}

// SCIMUpdateGroupDisplayName updates a SCIM group's display name and optional externalId.
func (s *UserStore) SCIMUpdateGroupDisplayName(ctx context.Context, groupID, displayName string, externalID *string) (SCIMGroup, error) {
	name := strings.TrimSpace(displayName)
	if name == "" {
		return SCIMGroup{}, errfmt.New(errfmt.ExitUsage, "invalid_group_name", "group displayName is required", "", nil)
	}
	mappedRole, mappedPack := inferSCIMGroupRole(name)
	now := time.Now().UTC().Format(time.RFC3339)
	var ext sql.NullString
	if externalID != nil && strings.TrimSpace(*externalID) != "" {
		ext = sql.NullString{String: strings.TrimSpace(*externalID), Valid: true}
	}
	q := s.db.Rebind(`UPDATE scim_groups SET display_name = ?, external_id = COALESCE(?, external_id), role = COALESCE(?, role), pack = COALESCE(?, pack), updated_at = ? WHERE id = ?`)
	res, err := s.db.SQL.ExecContext(ctx, q, name, ext, nullStrPtrVal(mappedRole), nullStrPtrVal(mappedPack), now, groupID)
	if err != nil {
		return SCIMGroup{}, mapGroupWriteErr(err, name)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return SCIMGroup{}, errfmt.New(errfmt.ExitNotFound, "group_not_found", fmt.Sprintf("SCIM group %q not found", groupID), "", nil)
	}
	return s.SCIMGetGroup(ctx, groupID)
}

// SCIMDeleteGroup removes a SCIM group.
func (s *UserStore) SCIMDeleteGroup(ctx context.Context, groupID string) error {
	prev, _ := s.listSCIMGroupMemberIDs(ctx, groupID)
	res, err := s.db.SQL.ExecContext(ctx, s.db.Rebind(`DELETE FROM scim_groups WHERE id = ?`), groupID)
	if err != nil {
		return fmt.Errorf("delete scim group: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errfmt.New(errfmt.ExitNotFound, "group_not_found", fmt.Sprintf("SCIM group %q not found", groupID), "", nil)
	}
	for _, uid := range prev {
		_ = s.reconcileSCIMGroupRoleForUser(ctx, uid)
	}
	return nil
}

// reconcileSCIMGroupRoleForUser updates a user's highest-privilege role from their role-mapped SCIM groups.
func (s *UserStore) reconcileSCIMGroupRoleForUser(ctx context.Context, userID string) error {
	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(`
		SELECT g.role, g.pack
		FROM scim_groups g
		JOIN scim_group_members m ON m.group_id = g.id
		WHERE m.user_id = ? AND g.role IS NOT NULL AND g.role != ''`), userID)
	if err != nil {
		return fmt.Errorf("query scim group roles: %w", err)
	}
	defer func() { _ = rows.Close() }()

	roleRank := map[domain.Role]int{
		domain.RoleReadOnly:      1,
		domain.RoleAgentProposer: 2,
		domain.RoleBookkeeper:    3,
		domain.RoleAccountant:    4,
		domain.RoleOwner:         5,
	}
	var bestRole domain.Role
	var bestPack PackName
	bestScore := 0
	for rows.Next() {
		var rStr string
		var pStr sql.NullString
		if err := rows.Scan(&rStr, &pStr); err != nil {
			continue
		}
		r := domain.Role(rStr)
		if score := roleRank[r]; score > bestScore {
			bestScore = score
			bestRole = r
			if pStr.Valid && ValidPack(PackName(pStr.String)) {
				bestPack = PackName(pStr.String)
			} else if r == domain.RoleReadOnly {
				bestPack = PackReportingOnly
			} else {
				bestPack = PackAll
			}
		}
	}
	if bestScore == 0 {
		return nil
	}
	_, err = s.updateUserInternal(ctx, userID, UpdateUserInput{Role: &bestRole, Pack: &bestPack})
	return err
}

func inferSCIMGroupRole(displayName string) (*string, *string) {
	norm := strings.ToLower(strings.TrimSpace(displayName))
	strPtr := func(v string) *string { return &v }
	switch norm {
	case "openbooks:owner", "openbooks owners", "owners":
		return strPtr(string(domain.RoleOwner)), strPtr(string(PackAll))
	case "openbooks:accountant", "openbooks:cpa", "openbooks accountants", "openbooks cpa":
		return strPtr(string(domain.RoleAccountant)), strPtr(string(PackTaxPreparation))
	case "openbooks:bookkeeper", "openbooks bookkeepers":
		return strPtr(string(domain.RoleBookkeeper)), strPtr(string(PackAll))
	case "openbooks:read_only", "openbooks viewers", "openbooks readers":
		return strPtr(string(domain.RoleReadOnly)), strPtr(string(PackReportingOnly))
	default:
		return nil, nil
	}
}

func (s *UserStore) listSCIMGroupMemberIDs(ctx context.Context, groupID string) ([]string, error) {
	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(`SELECT user_id FROM scim_group_members WHERE group_id = ? ORDER BY user_id ASC`), groupID)
	if err != nil {
		return nil, fmt.Errorf("list scim group members: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]string, 0)
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return nil, fmt.Errorf("scan scim group member: %w", err)
		}
		out = append(out, uid)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate scim group members: %w", err)
	}
	return out, nil
}

/* ---------- Helpers ---------- */

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUserRow(rs rowScanner) (User, error) {
	var (
		u                                                              User
		pwHash, exp, pendInvExp, extID, oidcIss, oidcSub, lastL, disAt sql.NullString
		roleStr, packStr, scopeJSON, statusStr                         string
		scimInt                                                        int
	)
	if err := rs.Scan(
		&u.ID, &u.Email, &u.DisplayName, &pwHash,
		&roleStr, &packStr, &scopeJSON, &statusStr,
		&exp, &pendInvExp, &extID, &scimInt, &oidcIss, &oidcSub,
		&u.CreatedBy, &u.CreatedAt, &u.UpdatedAt, &lastL, &disAt,
	); err != nil {
		return User{}, err
	}
	u.Role = domain.Role(roleStr)
	u.Pack = PackName(packStr)
	u.Status = UserStatus(statusStr)
	u.SCIMManaged = scimInt == 1
	u.HasPassword = pwHash.Valid && pwHash.String != ""
	u.HasSSO = oidcIss.Valid && oidcIss.String != "" && oidcSub.Valid && oidcSub.String != ""
	_ = json.Unmarshal([]byte(scopeJSON), &u.EntityScope)
	if exp.Valid && exp.String != "" {
		v := exp.String
		u.ExpiresAt = &v
	}
	if pendInvExp.Valid && pendInvExp.String != "" {
		v := pendInvExp.String
		u.PendingInviteExpiresAt = &v
	}
	if extID.Valid && extID.String != "" {
		v := extID.String
		u.ExternalID = &v
	}
	if lastL.Valid && lastL.String != "" {
		v := lastL.String
		u.LastLoginAt = &v
	}
	if disAt.Valid && disAt.String != "" {
		v := disAt.String
		u.DisabledAt = &v
	}
	return u, nil
}

func (s *UserStore) resolveInviterName(ctx context.Context, actorID string) string {
	if rest, ok := strings.CutPrefix(actorID, "user:"); ok && rest != "" {
		var name, email string
		if err := s.db.SQL.QueryRowContext(ctx, s.db.Rebind(`SELECT display_name, email FROM users WHERE id = ?`), rest).Scan(&name, &email); err == nil {
			if strings.TrimSpace(name) != "" {
				return strings.TrimSpace(name)
			}
			return email
		}
	}
	return "An owner"
}

func (s *UserStore) resolveEntityNames(ctx context.Context, slugs []string) []string {
	if len(slugs) == 0 {
		return nil
	}
	placeholders := strings.TrimRight(strings.Repeat("?,", len(slugs)), ",")
	args := make([]any, len(slugs))
	for i, sl := range slugs {
		args[i] = sl
	}
	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(`SELECT slug, legal_name FROM entities WHERE slug IN (`+placeholders+`)`), args...)
	if err != nil {
		return slugs
	}
	defer func() { _ = rows.Close() }()
	bySlug := make(map[string]string, len(slugs))
	for rows.Next() {
		var sl, name string
		if err := rows.Scan(&sl, &name); err == nil {
			bySlug[sl] = name
		}
	}
	out := make([]string, 0, len(slugs))
	for _, sl := range slugs {
		if n, ok := bySlug[sl]; ok && n != "" {
			out = append(out, n)
		} else {
			out = append(out, sl)
		}
	}
	return out
}

func scanSCIMGroupRow(rs rowScanner) (SCIMGroup, error) {
	var (
		g             SCIMGroup
		ext, role, pk sql.NullString
		scopeJSON     string
	)
	if err := rs.Scan(&g.ID, &ext, &g.DisplayName, &role, &pk, &scopeJSON, &g.CreatedAt, &g.UpdatedAt); err != nil {
		return SCIMGroup{}, err
	}
	if ext.Valid && ext.String != "" {
		v := ext.String
		g.ExternalID = &v
	}
	if role.Valid && role.String != "" {
		v := role.String
		g.Role = &v
	}
	if pk.Valid && pk.String != "" {
		v := pk.String
		g.Pack = &v
	}
	_ = json.Unmarshal([]byte(scopeJSON), &g.EntityScope)
	g.MemberIDs = []string{}
	return g, nil
}

func checkUserActive(u User) error {
	if u.Status == UserStatusDisabled || u.DisabledAt != nil {
		return errfmt.New(errfmt.ExitForbidden, "user_disabled", "Your access has been turned off. Ask an owner if you need it back.", "", nil)
	}
	if u.Status == UserStatusInvited {
		return errfmt.New(errfmt.ExitAuthRequired, "invite_pending", "Your invitation has not been accepted yet. Open your invite link to activate your account.", "", nil)
	}
	if isUserExpired(u) {
		return accessExpiredErr(u)
	}
	return nil
}

func accessExpiredErr(u User) error {
	msg := "Your access has ended. Ask an owner to extend it."
	hint := ""
	if u.ExpiresAt != nil && *u.ExpiresAt != "" {
		hint = "expired_at:" + *u.ExpiresAt
		if exp, err := time.Parse(time.RFC3339, *u.ExpiresAt); err == nil {
			msg = fmt.Sprintf("Your access ended on %s. Ask an owner to extend it.", exp.UTC().Format("Jan 2, 2006"))
		}
	}
	return errfmt.New(errfmt.ExitForbidden, "access_expired", msg, hint, nil)
}

func isUserExpired(u User) bool {
	if u.ExpiresAt == nil || *u.ExpiresAt == "" {
		return false
	}
	return isTimeExpired(*u.ExpiresAt)
}

func isTimeExpired(ts string) bool {
	exp, err := time.Parse(time.RFC3339, ts)
	return err == nil && time.Now().UTC().After(exp)
}

func normalizeExpiry(raw *string) (*string, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*raw)
	if _, err := time.Parse(time.RFC3339, trimmed); err != nil {
		return nil, errfmt.New(errfmt.ExitUsage, "invalid_expiry", "expires_at must be RFC3339 UTC", "", err)
	}
	return &trimmed, nil
}

func sanitizeScope(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		trimmed := strings.ToLower(strings.TrimSpace(s))
		if trimmed != "" && !slices.Contains(out, trimmed) {
			out = append(out, trimmed)
		}
	}
	return out
}

func emailMatchesDomain(email string, allowedDomains []string) bool {
	_, dom, ok := strings.Cut(email, "@")
	if !ok || dom == "" {
		return false
	}
	for _, d := range allowedDomains {
		clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "@"))
		if clean != "" && strings.EqualFold(dom, clean) {
			return true
		}
	}
	return false
}

func nullStrPtrVal(p *string) sql.NullString {
	if p == nil || strings.TrimSpace(*p) == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: strings.TrimSpace(*p), Valid: true}
}

func mapUserWriteErr(err error, email string) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate key") {
		return errfmt.New(errfmt.ExitInvariantViolation, "already_exists",
			fmt.Sprintf("a user with email %q already exists", email), "", err)
	}
	return fmt.Errorf("write user: %w", err)
}

func mapGroupWriteErr(err error, name string) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate key") {
		return errfmt.New(errfmt.ExitInvariantViolation, "already_exists",
			fmt.Sprintf("SCIM group %q already exists", name), "", err)
	}
	return fmt.Errorf("write scim group: %w", err)
}
