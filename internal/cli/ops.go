package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/voska/openbooks/internal/api"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/jobs"
)

// PeriodCmd manages period close locks.
type PeriodCmd struct {
	Lock   PeriodLockCmd   `cmd:"" help:"Lock an accounting period through a cutoff date."`
	Reopen PeriodReopenCmd `cmd:"" help:"Reopen a locked period (owner-only, audited)."`
	List   PeriodListCmd   `cmd:"" help:"List period locks for an entity."`
}

// PeriodLockCmd creates a soft_close or hard_close lock.
type PeriodLockCmd struct {
	Through string `required:"" help:"Lock cutoff date YYYY-MM-DD (inclusive)."`
	Mode    string `default:"soft_close" enum:"soft_close,hard_close" help:"Lock strictness."`
	Reason  string `help:"Audit reason for closing the period."`
}

// Run executes `books period lock`.
func (c *PeriodLockCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	lock, err := b.LockPeriod(ctx, entitySlug, c.Through, domain.PeriodLockMode(c.Mode), c.Reason)
	if err != nil {
		return err
	}
	rows := [][]string{{lock.ID, lock.LockThroughDate, string(lock.Mode), lock.Reason}}
	return emitResult(g, "period lock", entitySlug, lock, []string{"ID", "THROUGH", "MODE", "REASON"}, rows)
}

// PeriodReopenCmd reopens a locked period with an audit reason.
type PeriodReopenCmd struct {
	ID     string `arg:"" help:"Period lock ULID."`
	Reason string `required:"" help:"Mandatory audit reason for reopening."`
}

// Run executes `books period reopen`.
func (c *PeriodReopenCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	lock, err := b.ReopenPeriod(ctx, entitySlug, c.ID, c.Reason)
	if err != nil {
		return err
	}
	rows := [][]string{{lock.ID, lock.LockThroughDate, derefStr(lock.ReopenedAt), derefStr(lock.ReopenReason)}}
	return emitResult(g, "period reopen", entitySlug, lock, []string{"ID", "THROUGH", "REOPENED AT", "REASON"}, rows)
}

// PeriodListCmd lists period locks.
type PeriodListCmd struct {
	ActiveOnly bool `name:"active-only" help:"Only show active (non-reopened) locks."`
}

// Run executes `books period list`.
func (c *PeriodListCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	locks, err := b.ListPeriodLocks(ctx, entitySlug, c.ActiveOnly)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(locks))
	for _, l := range locks {
		state := "active"
		if l.ReopenedAt != nil {
			state = "reopened"
		}
		rows = append(rows, []string{l.ID, l.LockThroughDate, string(l.Mode), state, l.Reason})
	}
	return emitResult(g, "period list", entitySlug, locks, []string{"ID", "THROUGH", "MODE", "STATE", "REASON"}, rows)
}

// ReportCmd runs standalone entity financial reports.
type ReportCmd struct {
	TrialBalance TrialBalanceCmd `cmd:"" name:"trial-balance" help:"Compute deterministic point-in-time Trial Balance."`
	PnL          PnLCmd          `cmd:"" name:"pnl" help:"Compute Accrual or Cash Basis Profit & Loss statement."`
	BalanceSheet BalanceSheetCmd `cmd:"" name:"balance-sheet" help:"Compute point-in-time Balance Sheet."`
	CashFlow     CashFlowCmd     `cmd:"" name:"cash-flow" help:"Compute indirect-method Statement of Cash Flows."`
	GL           GLCmd           `cmd:"" name:"gl" help:"Show chronological General Ledger detail with running balances."`
	Aging        AgingCmd        `cmd:"" name:"aging" help:"Show point-in-time AR or AP Aging buckets."`
	Report1099   Report1099Cmd   `cmd:"" name:"1099" help:"Compute tax-year-versioned 1099-NEC/MISC vendor summary."`
	SanityCheck  SanityCheckCmd  `cmd:"" name:"sanity-check" help:"Run pre-export CPA readiness tie-out checks."`
}

// TrialBalanceCmd computes an entity Trial Balance.
type TrialBalanceCmd struct {
	AsOf             string `name:"as-of" help:"Cutoff date YYYY-MM-DD (defaults to today UTC)."`
	ExcludeAdjusting bool   `name:"exclude-adjusting" help:"Exclude CPA adjusting journal entries (is_adjusting=true)."`
}

// Run executes `books report trial-balance`.
func (c *TrialBalanceCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	rep, err := b.TrialBalance(ctx, entitySlug, c.AsOf, c.ExcludeAdjusting)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(rep.Accounts)+1)
	for _, r := range rep.Accounts {
		rows = append(rows, []string{r.Code, r.Name, string(r.AccountType), fmtMoney(r.Debit), fmtMoney(r.Credit), fmtMoney(r.Net)})
	}
	rows = append(rows, []string{"TOTAL", "", "", fmtMoney(rep.TotalDebit), fmtMoney(rep.TotalCredit), fmt.Sprintf("balanced=%t", rep.Balanced)})
	return emitResult(g, "report trial-balance", entitySlug, rep, []string{"CODE", "ACCOUNT", "TYPE", "DEBIT", "CREDIT", "NET"}, rows)
}

// GroupCmd runs ASC 810 multi-entity consolidated reports.
type GroupCmd struct {
	TrialBalance GroupTrialBalanceCmd `cmd:"" name:"trial-balance" help:"Compute 4-column ASC 810 consolidating Trial Balance."`
}

// GroupTrialBalanceCmd computes a parent + subsidiaries + eliminations consolidating TB.
type GroupTrialBalanceCmd struct {
	Parent    string `required:"" help:"Parent entity slug (e.g., example-holdings)."`
	AsOf      string `name:"as-of" help:"Cutoff date YYYY-MM-DD (defaults to today UTC)."`
	Eliminate bool   `default:"true" negatable:"" help:"Apply ASC 810 intra-group intercompany and elimination book adjustments."`
}

// Run executes `books group trial-balance`.
func (c *GroupTrialBalanceCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	rep, err := b.ConsolidatedTrialBalance(ctx, c.Parent, c.AsOf, c.Eliminate)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(rep.Rows))
	for _, r := range rep.Rows {
		rows = append(rows, []string{
			r.Code, r.Name, fmtMoney(r.Parent), fmtMoney(r.Subsidiaries), fmtMoney(r.Eliminations), fmtMoney(r.Consolidated),
		})
	}
	return emitResult(g, "group trial-balance", c.Parent, rep, []string{"CODE", "ACCOUNT", "PARENT", "SUBSIDIARIES", "ELIMINATIONS", "CONSOLIDATED"}, rows)
}

// TokenCmd manages scoped RBAC API bearer tokens.
type TokenCmd struct {
	Create TokenCreateCmd `cmd:"" help:"Issue a scoped API bearer token (secret shown once)."`
	List   TokenListCmd   `cmd:"" help:"List issued API tokens (metadata only)."`
	Revoke TokenRevokeCmd `cmd:"" help:"Revoke an API token immediately."`
}

// TokenCreateCmd mints a bearer token.
type TokenCreateCmd struct {
	Label     string   `required:"" help:"Human-readable label for the token."`
	Role      string   `required:"" enum:"owner,accountant,bookkeeper,agent_proposer,read_only" help:"RBAC role."`
	Pack      string   `default:"all" enum:"all,tax-preparation,bank-sync,ar-automation,reporting-only,receipt-intake" help:"Capability pack."`
	Entities  []string `sep:"," help:"Optional entity slug allowlist (empty = all entities)."`
	ExpiresAt string   `name:"expires-at" help:"Optional RFC3339 UTC expiry timestamp."`
}

// Run executes `books token create`.
func (c *TokenCreateCmd) Run(g *Globals) error {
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
	tok, err := b.IssueToken(ctx, auth.IssueTokenInput{
		Label:       c.Label,
		Role:        domain.Role(c.Role),
		Pack:        auth.PackName(c.Pack),
		EntityScope: c.Entities,
		ExpiresAt:   expPtr,
	})
	if err != nil {
		return err
	}
	rows := [][]string{
		{"id", tok.ID},
		{"label", tok.Label},
		{"role", string(tok.Role)},
		{"pack", string(tok.Pack)},
		{"entities", strings.Join(tok.EntityScope, ",")},
		{"token", tok.Secret},
	}
	return emitResult(g, "token create", "", tok, []string{"FIELD", "VALUE"}, rows)
}

// TokenListCmd lists token records.
type TokenListCmd struct{}

// Run executes `books token list`.
func (c *TokenListCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	list, err := b.ListTokens(ctx)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	now := time.Now()
	for _, t := range list {
		state := "active"
		if t.RevokedAt != nil {
			state = "revoked"
		} else if t.ExpiresAt != nil {
			if expiry, err := time.Parse(time.RFC3339, *t.ExpiresAt); err == nil && now.After(expiry) {
				state = "expired"
			}
		}
		rows = append(rows, []string{t.ID, t.Label, t.Prefix + "...", string(t.Role), string(t.Pack), strings.Join(t.EntityScope, ","), state})
	}
	return emitResult(g, "token list", "", list, []string{"ID", "LABEL", "PREFIX", "ROLE", "PACK", "ENTITIES", "STATE"}, rows)
}

// TokenRevokeCmd revokes a token by ID.
type TokenRevokeCmd struct {
	ID string `arg:"" help:"Token ULID to revoke."`
}

// Run executes `books token revoke`.
func (c *TokenRevokeCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	if err := b.RevokeToken(ctx, c.ID); err != nil {
		return err
	}
	res := map[string]any{"revoked": true, "id": c.ID}
	return emitResult(g, "token revoke", "", res, []string{"ID", "REVOKED"}, [][]string{{c.ID, "true"}})
}

// VerifyCmd runs full ledger integrity verification.
type VerifyCmd struct{}

// Run executes `books verify`.
func (c *VerifyCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	rep, err := b.Verify(ctx)
	rows := make([][]string, 0, len(rep.Checks)+1)
	for _, chk := range rep.Checks {
		rows = append(rows, []string{chk.Name, chk.Status, chk.Detail})
	}
	rows = append(rows, []string{"audit_head_hash", rep.Dialect, rep.AuditHeadHash})
	if emitErr := emitResult(g, "verify", "", rep, []string{"CHECK", "STATUS", "DETAIL"}, rows); emitErr != nil {
		return emitErr
	}
	return err
}

// AuditLogCmd prints the SHA-256 hash-chained audit trail.
type AuditLogCmd struct {
	Limit int `default:"50" help:"Maximum audit events to show."`
}

// Run executes `books audit-log`.
func (c *AuditLogCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	events, err := b.ListAuditLog(ctx, target.Entity, c.Limit)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(events))
	for _, ev := range events {
		shortHash := ev.RowHash
		if len(shortHash) > 12 {
			shortHash = shortHash[:12]
		}
		rows = append(rows, []string{
			strconv.FormatInt(ev.Seq, 10), ev.CreatedAt, ev.ActorID, ev.Action, ev.ResourceType, ev.ResourceID, shortHash,
		})
	}
	return emitResult(g, "audit-log", target.Entity, events, []string{"SEQ", "AT", "ACTOR", "ACTION", "TYPE", "RESOURCE", "HASH"}, rows)
}

// ServeCmd starts the embedded OpenAPI 3.1 HTTP REST + Streamable HTTP MCP + Web UI server.
type ServeCmd struct {
	Bind            string        `default:"127.0.0.1:8080" env:"BOOKS_BIND" help:"Address and port to listen on."`
	PublicURL       string        `name:"public-url" env:"BOOKS_PUBLIC_URL" help:"External origin (e.g. https://books.example.com) used for OIDC callbacks and invite links."`
	AllowLocalOwner bool          `name:"allow-local-owner" help:"Allow unauthenticated requests as local owner (localhost dev only)."`
	BootstrapCode   string        `name:"bootstrap-code" env:"BOOKS_BOOTSTRAP_CODE" help:"One-time setup code for creating the first owner account in the web UI (auto-generated if empty)."`
	EnableScheduler bool          `name:"enable-scheduler" env:"BOOKS_ENABLE_SCHEDULER" help:"Run DB-leased background bank/payroll sync sweeps."`
	SyncInterval    time.Duration `name:"sync-interval" default:"6h" help:"Background sync sweep interval when --enable-scheduler is set."`
	UIDir           string        `name:"ui-dir" env:"BOOKS_UI_DIR" help:"Serve a custom static web UI directory instead of the embedded UI (PocketBase-style swap)."`
	NoUI            bool          `name:"no-ui" env:"BOOKS_NO_UI" help:"Disable the web UI completely (headless REST API + MCP only)."`
	UICSS           string        `name:"ui-css" env:"BOOKS_UI_CSS" help:"Path to a custom CSS skin file served at /custom.css and linked into the built-in UI."`
	CORSOrigins     []string      `name:"cors-origin" env:"BOOKS_CORS_ORIGINS" help:"Allowed CORS origins for externally hosted web UIs (comma-separated or repeatable)."`

	// OpenID Connect (OIDC) SSO
	OIDCIssuer         string   `name:"oidc-issuer" env:"BOOKS_OIDC_ISSUER" help:"OIDC issuer URL (e.g. https://accounts.google.com, Okta, Entra ID, Authentik)."`
	OIDCClientID       string   `name:"oidc-client-id" env:"BOOKS_OIDC_CLIENT_ID" help:"OIDC OAuth client ID."`
	OIDCClientSecret   string   `name:"oidc-client-secret" env:"BOOKS_OIDC_CLIENT_SECRET" help:"OIDC OAuth client secret (optional for public PKCE clients)."`
	OIDCDisplayName    string   `name:"oidc-display-name" env:"BOOKS_OIDC_DISPLAY_NAME" help:"Sign-in button label (e.g. Google, Microsoft, Okta)."`
	OIDCAllowedDomains []string `name:"oidc-allowed-domains" env:"BOOKS_OIDC_ALLOWED_DOMAINS" sep:"," help:"Optional email domains allowed to auto-provision accounts via OIDC."`
	OIDCDefaultRole    string   `name:"oidc-default-role" env:"BOOKS_OIDC_DEFAULT_ROLE" default:"read_only" enum:"owner,accountant,bookkeeper,read_only" help:"Role assigned to domain-JIT OIDC users."`

	// SCIM 2.0 Provisioning (/scim/v2/*)
	SCIMToken string `name:"scim-token" env:"BOOKS_SCIM_TOKEN" help:"Bearer secret enabling RFC 7643/7644 SCIM 2.0 user and group provisioning under /scim/v2."`

	// Trusted Reverse-Proxy Header Authentication
	TrustedProxyCIDRs             []string `name:"trusted-proxy-cidrs" env:"BOOKS_TRUSTED_PROXY_CIDRS" sep:"," help:"Explicit proxy peer IPs/CIDRs trusted to supply identity headers (e.g. 127.0.0.1/32,10.0.0.0/8)."`
	TrustedProxyEmailHeader       string   `name:"trusted-proxy-email-header" env:"BOOKS_TRUSTED_PROXY_EMAIL_HEADER" default:"Remote-Email" help:"Header carrying verified user email from a trusted reverse proxy."`
	TrustedProxyNameHeader        string   `name:"trusted-proxy-name-header" env:"BOOKS_TRUSTED_PROXY_NAME_HEADER" default:"Remote-Name" help:"Header carrying display name from a trusted reverse proxy."`
	TrustedProxyAutoProvisionRole string   `name:"trusted-proxy-auto-provision-role" env:"BOOKS_TRUSTED_PROXY_AUTO_PROVISION_ROLE" default:"" enum:",owner,accountant,bookkeeper,read_only" help:"Optional role to auto-provision unknown users authenticated by a trusted proxy."`
}

// Run executes `books serve`.
func (c *ServeCmd) Run(g *Globals) error {
	if c.NoUI && c.UIDir != "" {
		return errfmt.New(errfmt.ExitUsage, "invalid_flags", "--no-ui and --ui-dir cannot be combined", "Pass either --no-ui for headless mode or --ui-dir <dir> to serve a custom UI.", nil)
	}
	if c.AllowLocalOwner && len(c.CORSOrigins) > 0 {
		return errfmt.New(errfmt.ExitUsage, "invalid_flags", "--allow-local-owner and --cors-origin cannot be combined", "Remove --allow-local-owner and sign in with a token to use a web UI hosted elsewhere, or unset --cors-origin and BOOKS_CORS_ORIGINS.", nil)
	}
	if (strings.TrimSpace(c.OIDCIssuer) != "") != (strings.TrimSpace(c.OIDCClientID) != "") {
		return errfmt.New(errfmt.ExitUsage, "invalid_oidc_config", "both --oidc-issuer and --oidc-client-id are required to enable OIDC SSO", "", nil)
	}
	proxyCfg := auth.TrustedProxyConfig{
		CIDRs:             c.TrustedProxyCIDRs,
		EmailHeader:       c.TrustedProxyEmailHeader,
		NameHeader:        c.TrustedProxyNameHeader,
		AutoProvisionRole: domain.Role(c.TrustedProxyAutoProvisionRole),
	}
	if _, err := auth.ParseTrustedProxy(proxyCfg); err != nil {
		return errfmt.New(errfmt.ExitConfig, "invalid_trusted_proxy", err.Error(), "Pass valid IPs or CIDRs such as 127.0.0.1/32,10.0.0.0/8.", err)
	}
	if c.UIDir != "" {
		info, statErr := os.Stat(c.UIDir)
		if statErr != nil || !info.IsDir() {
			return errfmt.New(errfmt.ExitConfig, "invalid_ui_dir", fmt.Sprintf("custom UI directory not found: %s", c.UIDir), "Point --ui-dir at a built static SPA directory containing index.html.", statErr)
		}
	}
	if c.UICSS != "" {
		info, statErr := os.Stat(c.UICSS)
		if statErr != nil || info.IsDir() {
			return errfmt.New(errfmt.ExitConfig, "invalid_ui_css", fmt.Sprintf("custom UI stylesheet not found: %s", c.UICSS), "Point --ui-css at a readable .css file.", statErr)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	svc, _, _, cleanup, err := g.openService(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	bootstrapCode := strings.TrimSpace(c.BootstrapCode)
	if !c.AllowLocalOwner {
		if hasUsers, uErr := svc.Users().HasAnyUsers(ctx); uErr == nil && !hasUsers {
			if bootstrapCode == "" {
				bootstrapCode = generateBootstrapCode()
			}
			_, _ = fmt.Fprintf(g.Err, "\nFirst-run owner setup code: %s\nOpen /setup in your browser to create the first owner account (or run `books user create`).\n\n", bootstrapCode)
		}
	}

	if c.EnableScheduler {
		sched := jobs.NewScheduler(svc, c.SyncInterval, g.Err)
		go sched.Start(ctx)
		_, _ = fmt.Fprintf(g.Err, "Background DB-leased scheduler enabled (interval=%s)\n", c.SyncInterval)
	}

	srv := api.New(svc, api.Options{
		Version:         g.Build.Version,
		AllowLocalOwner: c.AllowLocalOwner,
		UIDir:           c.UIDir,
		NoUI:            c.NoUI,
		UICSS:           c.UICSS,
		CORSOrigins:     c.CORSOrigins,
		PublicURL:       c.PublicURL,
		BootstrapCode:   bootstrapCode,
		OIDC: auth.OIDCConfig{
			Issuer:         c.OIDCIssuer,
			ClientID:       c.OIDCClientID,
			ClientSecret:   c.OIDCClientSecret,
			DisplayName:    c.OIDCDisplayName,
			PublicURL:      c.PublicURL,
			AllowedDomains: c.OIDCAllowedDomains,
			DefaultRole:    domain.Role(c.OIDCDefaultRole),
		},
		SCIMToken:    c.SCIMToken,
		TrustedProxy: proxyCfg,
	})
	httpSrv := &http.Server{
		Addr:              c.Bind,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		uiMode := "embedded"
		switch {
		case c.NoUI:
			uiMode = "disabled"
		case c.UIDir != "":
			uiMode = "dir:" + c.UIDir
		case c.UICSS != "":
			uiMode = "embedded+css:" + c.UICSS
		}
		_, _ = fmt.Fprintf(g.Err, "OpenBooks listening on http://%s (UI: %s, OpenAPI: http://%s/v1/openapi.json, Docs: http://%s/v1/docs)\n", c.Bind, uiMode, c.Bind, c.Bind)
		if len(c.CORSOrigins) > 0 {
			_, _ = fmt.Fprintf(g.Err, "CORS enabled for origins: %s\n", strings.Join(c.CORSOrigins, ", "))
		}
		if listenErr := httpSrv.ListenAndServe(); listenErr != nil && !errors.Is(listenErr, http.ErrServerClosed) {
			errCh <- listenErr
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
		return nil
	case listenErr := <-errCh:
		if listenErr != nil {
			return errfmt.New(errfmt.ExitGeneral, "server_failed", listenErr.Error(), "", listenErr)
		}
		return nil
	}
}

func generateBootstrapCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "OBK-SETUP-0000-0000"
	}
	var b strings.Builder
	b.WriteString("OBK-SETUP-")
	for i, v := range raw {
		if i == 4 {
			b.WriteByte('-')
		}
		b.WriteByte(alphabet[int(v)%len(alphabet)])
	}
	return b.String()
}
