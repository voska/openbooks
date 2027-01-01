package cli

import (
	"context"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
)

// UserCmd manages human accounts, one-time invite links, and browser sessions.
type UserCmd struct {
	List           UserListCmd           `cmd:"" help:"List human user accounts."`
	Create         UserCreateCmd         `cmd:"" help:"Create an active user directly (for headless setup or automation)."`
	Invite         UserInviteCmd         `cmd:"" help:"Invite a person and print a one-time invite link."`
	Reinvite       UserReinviteCmd       `cmd:"" help:"Issue a fresh one-time invite or password reset link."`
	Update         UserUpdateCmd         `cmd:"" help:"Update a user's display name, role, pack, company access, or expiry."`
	Disable        UserDisableCmd        `cmd:"" help:"Disable a user and revoke all active browser sessions."`
	Enable         UserEnableCmd         `cmd:"" help:"Re-enable a disabled user."`
	RevokeSessions UserRevokeSessionsCmd `cmd:"" name:"revoke-sessions" help:"Sign a user out of all active browser sessions."`
}

// UserListCmd lists human user accounts.
type UserListCmd struct{}

// Run executes `books user list`.
func (c *UserListCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	users, err := b.ListUsers(ctx)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(users))
	for _, u := range users {
		scope := "all"
		if len(u.EntityScope) > 0 {
			scope = strings.Join(u.EntityScope, ",")
		}
		source := "password"
		switch {
		case u.SCIMManaged && u.HasSSO:
			source = "scim+sso"
		case u.SCIMManaged:
			source = "scim"
		case u.HasSSO && u.HasPassword:
			source = "sso+password"
		case u.HasSSO:
			source = "sso"
		case !u.HasPassword:
			source = "invite"
		}
		rows = append(rows, []string{
			u.ID, u.Email, u.DisplayName, string(u.Role), string(u.Pack), scope, string(u.Status), source, derefStr(u.ExpiresAt),
		})
	}
	return emitResult(g, "user list", "", users,
		[]string{"ID", "EMAIL", "NAME", "ROLE", "PACK", "ENTITIES", "STATUS", "AUTH", "EXPIRES"}, rows)
}

// UserCreateCmd creates an active user directly.
type UserCreateCmd struct {
	Email     string   `required:"" help:"User email address."`
	Name      string   `help:"Display name."`
	Password  string   `help:"Initial password (12+ characters; omit for SSO/proxy-only accounts)."`
	Role      string   `required:"" enum:"owner,accountant,bookkeeper,read_only" help:"RBAC role."`
	Pack      string   `default:"all" enum:"all,tax-preparation,bank-sync,ar-automation,reporting-only,receipt-intake" help:"Capability pack."`
	Entities  []string `sep:"," help:"Optional entity slug allowlist (empty = all companies)."`
	ExpiresAt string   `name:"expires-at" help:"Optional RFC3339 UTC access expiry timestamp."`
}

// Run executes `books user create`.
func (c *UserCreateCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	var expPtr *string
	if strings.TrimSpace(c.ExpiresAt) != "" {
		v := strings.TrimSpace(c.ExpiresAt)
		expPtr = &v
	}
	u, err := b.CreateUser(ctx, auth.CreateUserInput{
		Email:       c.Email,
		DisplayName: c.Name,
		Password:    c.Password,
		Role:        domain.Role(c.Role),
		Pack:        auth.PackName(c.Pack),
		EntityScope: c.Entities,
		ExpiresAt:   expPtr,
	})
	if err != nil {
		return err
	}
	rows := [][]string{
		{"id", u.ID},
		{"email", u.Email},
		{"name", u.DisplayName},
		{"role", string(u.Role)},
		{"pack", string(u.Pack)},
		{"entities", strings.Join(u.EntityScope, ",")},
		{"status", string(u.Status)},
	}
	return emitResult(g, "user create", "", u, []string{"FIELD", "VALUE"}, rows)
}

// UserInviteCmd creates an invited user and prints a one-time invite link.
type UserInviteCmd struct {
	Email     string        `required:"" help:"Email address to invite."`
	Name      string        `help:"Optional display name."`
	Role      string        `required:"" enum:"owner,accountant,bookkeeper,read_only" help:"RBAC role."`
	Pack      string        `default:"all" enum:"all,tax-preparation,bank-sync,ar-automation,reporting-only,receipt-intake" help:"Capability pack."`
	Entities  []string      `sep:"," help:"Optional entity slug allowlist (empty = all companies)."`
	ExpiresAt string        `name:"expires-at" help:"Optional RFC3339 UTC access expiry timestamp."`
	PublicURL string        `name:"public-url" env:"BOOKS_PUBLIC_URL" help:"Optional public server URL to format a full copyable invite link."`
	InviteTTL time.Duration `name:"invite-ttl" default:"168h" help:"Invite link lifetime (default 7 days)."`
}

// Run executes `books user invite`.
func (c *UserInviteCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	var expPtr *string
	if strings.TrimSpace(c.ExpiresAt) != "" {
		v := strings.TrimSpace(c.ExpiresAt)
		expPtr = &v
	}
	res, err := b.InviteUser(ctx, auth.InviteUserInput{
		Email:       c.Email,
		DisplayName: c.Name,
		Role:        domain.Role(c.Role),
		Pack:        auth.PackName(c.Pack),
		EntityScope: c.Entities,
		ExpiresAt:   expPtr,
		InviteTTL:   c.InviteTTL,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(c.PublicURL) != "" && strings.HasPrefix(res.InviteURL, "/") {
		res.InviteURL = strings.TrimRight(strings.TrimSpace(c.PublicURL), "/") + res.InviteURL
	}
	rows := [][]string{
		{"id", res.User.ID},
		{"email", res.User.Email},
		{"role", string(res.User.Role)},
		{"pack", string(res.User.Pack)},
		{"entities", strings.Join(res.User.EntityScope, ",")},
		{"invite_url", res.InviteURL},
		{"invite_expires_at", res.InviteExpiresAt},
	}
	return emitResult(g, "user invite", "", res, []string{"FIELD", "VALUE"}, rows)
}

// UserReinviteCmd issues a fresh one-time invite or password reset link.
type UserReinviteCmd struct {
	User      string `arg:"" help:"User ULID or email address."`
	PublicURL string `name:"public-url" env:"BOOKS_PUBLIC_URL" help:"Optional public server URL to format a full copyable invite link."`
}

// Run executes `books user reinvite`.
func (c *UserReinviteCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := b.ReinviteUser(ctx, c.User)
	if err != nil {
		return err
	}
	if strings.TrimSpace(c.PublicURL) != "" && strings.HasPrefix(res.InviteURL, "/") {
		res.InviteURL = strings.TrimRight(strings.TrimSpace(c.PublicURL), "/") + res.InviteURL
	}
	rows := [][]string{
		{"id", res.User.ID},
		{"email", res.User.Email},
		{"invite_url", res.InviteURL},
		{"invite_expires_at", res.InviteExpiresAt},
	}
	return emitResult(g, "user reinvite", "", res, []string{"FIELD", "VALUE"}, rows)
}

// UserUpdateCmd updates a user's access settings.
type UserUpdateCmd struct {
	User        string   `arg:"" help:"User ULID or email address."`
	Name        string   `help:"New display name."`
	Role        string   `default:"" enum:",owner,accountant,bookkeeper,read_only" help:"New RBAC role."`
	Pack        string   `default:"" enum:",all,tax-preparation,bank-sync,ar-automation,reporting-only,receipt-intake" help:"New capability pack."`
	Entities    []string `sep:"," help:"Replace company slug allowlist."`
	AllEntities bool     `name:"all-entities" help:"Clear company restriction so user can access all companies."`
	ExpiresAt   string   `name:"expires-at" help:"New RFC3339 UTC access expiry timestamp."`
	ClearExpiry bool     `name:"clear-expiry" help:"Remove access expiration date."`
}

// Run executes `books user update`.
func (c *UserUpdateCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	var in auth.UpdateUserInput
	if strings.TrimSpace(c.Name) != "" {
		v := strings.TrimSpace(c.Name)
		in.DisplayName = &v
	}
	if c.Role != "" {
		r := domain.Role(c.Role)
		in.Role = &r
	}
	if c.Pack != "" {
		p := auth.PackName(c.Pack)
		in.Pack = &p
	}
	if c.AllEntities {
		empty := []string{}
		in.EntityScope = &empty
	} else if len(c.Entities) > 0 {
		sc := c.Entities
		in.EntityScope = &sc
	}
	if c.ClearExpiry {
		in.ClearExpiry = true
	} else if strings.TrimSpace(c.ExpiresAt) != "" {
		v := strings.TrimSpace(c.ExpiresAt)
		in.ExpiresAt = &v
	}

	u, err := b.UpdateUser(ctx, c.User, in)
	if err != nil {
		return err
	}
	rows := [][]string{
		{"id", u.ID},
		{"email", u.Email},
		{"name", u.DisplayName},
		{"role", string(u.Role)},
		{"pack", string(u.Pack)},
		{"entities", strings.Join(u.EntityScope, ",")},
		{"status", string(u.Status)},
		{"expires_at", derefStr(u.ExpiresAt)},
	}
	return emitResult(g, "user update", "", u, []string{"FIELD", "VALUE"}, rows)
}

// UserDisableCmd disables a user and revokes all active browser sessions.
type UserDisableCmd struct {
	User string `arg:"" help:"User ULID or email address."`
}

// Run executes `books user disable`.
func (c *UserDisableCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	st := auth.UserStatusDisabled
	u, err := b.UpdateUser(ctx, c.User, auth.UpdateUserInput{Status: &st})
	if err != nil {
		return err
	}
	return emitResult(g, "user disable", "", u, []string{"ID", "EMAIL", "STATUS"}, [][]string{{u.ID, u.Email, string(u.Status)}})
}

// UserEnableCmd re-enables a disabled user.
type UserEnableCmd struct {
	User string `arg:"" help:"User ULID or email address."`
}

// Run executes `books user enable`.
func (c *UserEnableCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	st := auth.UserStatusActive
	u, err := b.UpdateUser(ctx, c.User, auth.UpdateUserInput{Status: &st})
	if err != nil {
		return err
	}
	return emitResult(g, "user enable", "", u, []string{"ID", "EMAIL", "STATUS"}, [][]string{{u.ID, u.Email, string(u.Status)}})
}

// UserRevokeSessionsCmd signs a user out of all active browser sessions.
type UserRevokeSessionsCmd struct {
	User string `arg:"" help:"User ULID or email address."`
}

// Run executes `books user revoke-sessions`.
func (c *UserRevokeSessionsCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	if err := b.RevokeUserSessions(ctx, c.User); err != nil {
		return err
	}
	res := map[string]any{"user": c.User, "sessions_revoked": true}
	return emitResult(g, "user revoke-sessions", "", res, []string{"USER", "SESSIONS REVOKED"}, [][]string{{c.User, "true"}})
}
