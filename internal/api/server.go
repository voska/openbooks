// Package api exposes the OpenBooks OpenAPI 3.1 HTTP REST surface via Huma v2
// on top of Go's standard library net/http ServeMux.
package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	booksmcp "github.com/voska/openbooks/internal/mcp"
	"github.com/voska/openbooks/internal/webui"
)

type (
	actorCtxKey       struct{}
	httpRequestCtxKey struct{}
)

// Options configures the OpenBooks HTTP API server.
type Options struct {
	Version string
	// AllowLocalOwner permits unauthenticated requests to act as local owner.
	// All requests must then come from this machine and, in a browser, from the
	// UI this server hosts; CORSOrigins is ignored.
	AllowLocalOwner bool
	// UIDir serves a custom static SPA directory instead of the embedded Web UI.
	UIDir string
	// NoUI disables the Web UI completely (headless API + MCP mode).
	NoUI bool
	// UICSS injects an operator-configured CSS skin at /custom.css into the Web UI.
	UICSS string
	// CORSOrigins enables cross-origin API access for externally hosted Web UIs.
	CORSOrigins []string
	// PublicURL is the external origin (e.g. https://books.example.com) used for OIDC callbacks and invite links.
	PublicURL string
	// BootstrapCode guards first-run web owner setup (/v1/auth/setup) when zero users exist.
	BootstrapCode string
	// OIDC configures optional OpenID Connect SSO.
	OIDC auth.OIDCConfig
	// SCIMToken activates SCIM 2.0 provisioning under /scim/v2/* when non-empty.
	SCIMToken string
	// TrustedProxy configures optional reverse-proxy identity headers behind trusted peer CIDRs.
	TrustedProxy auth.TrustedProxyConfig
}

// Server wires the Huma v2 OpenAPI 3.1 router and authentication middleware
// directly onto the single-source-of-truth ledger.Service.
type Server struct {
	svc           *ledger.Service
	mux           *http.ServeMux
	humaAPI       huma.API
	opts          Options
	oidcAuth      *auth.OIDCAuthenticator
	proxyMatcher  *auth.TrustedProxyMatcher
	bootstrapCode string
}

// New creates a fully wired OpenBooks HTTP API Server.
func New(svc *ledger.Service, opts Options) *Server {
	if opts.Version == "" {
		opts.Version = "0.1.0-dev"
	}

	mux := http.NewServeMux()
	cfg := huma.DefaultConfig("OpenBooks API", opts.Version)
	cfg.Info.Description = "Headless, self-hosted, double-entry accounting engine for humans and AI agents."
	cfg.OpenAPIPath = "/v1/openapi"
	cfg.DocsPath = "/v1/docs"
	cfg.DocsRenderer = huma.DocsRendererScalar
	cfg.SchemasPath = "/v1/schemas"
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"bearerAuth": { //nolint:gosec // OpenAPI SecurityScheme metadata, not a credential
			Type:         "http",
			Scheme:       "bearer",
			BearerFormat: "opaque",
			Description:  "Scoped OpenBooks API bearer auth issued via `books token create` or `POST /v1/tokens`.",
		},
	}

	humaAPI := humago.New(mux, cfg)

	var oidcAuth *auth.OIDCAuthenticator
	if opts.OIDC.Enabled() {
		if a, err := auth.NewOIDCAuthenticator(opts.OIDC); err == nil {
			oidcAuth = a
		}
	}
	var proxyMatcher *auth.TrustedProxyMatcher
	if pm, err := auth.ParseTrustedProxy(opts.TrustedProxy); err == nil {
		proxyMatcher = pm
	}

	s := &Server{
		svc:           svc,
		mux:           mux,
		humaAPI:       humaAPI,
		opts:          opts,
		oidcAuth:      oidcAuth,
		proxyMatcher:  proxyMatcher,
		bootstrapCode: strings.TrimSpace(opts.BootstrapCode),
	}

	humaAPI.UseMiddleware(s.authMiddleware)
	s.registerSystemRoutes()
	s.registerUserAndAuthRoutes()
	s.registerCLILoginRoutes()
	s.registerSCIMRoutes()
	s.registerLedgerRoutes()
	s.registerMilestone2Routes()
	s.registerMilestone3Routes()
	s.registerMilestone5Routes()

	// Mount stateless Streamable HTTP MCP 2026-07-28 server at /mcp behind identical auth.
	s.mux.Handle("/mcp", booksmcp.NewHTTPHandler(s.svc, s.opts.Version, s.authenticateHTTPRequest))

	// Mount embedded (or --ui-dir / --no-ui) SPA at / with no HTTP method prefix so it
	// never conflicts with /mcp or /scim, while returning JSON 404 for unknown /v1/* paths.
	s.mux.Handle("/", webui.HandlerWithOptions(webui.Options{
		Dir:           opts.UIDir,
		Disabled:      opts.NoUI,
		CustomCSSPath: opts.UICSS,
	}))

	return s
}

// Handler returns the root http.Handler serving /healthz, /v1/*, /v1/openapi.json, /v1/docs, /mcp, /scim/v2/*, and /.
func (s *Server) Handler() http.Handler {
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), httpRequestCtxKey{}, r)
		s.mux.ServeHTTP(w, r.WithContext(ctx))
	})
	if s.opts.AllowLocalOwner {
		return localOwnerMiddleware(h)
	}
	if len(s.opts.CORSOrigins) == 0 {
		return h
	}
	return corsMiddleware(s.opts.CORSOrigins, h)
}

func httpRequestFromCtx(ctx context.Context) *http.Request {
	if r, ok := ctx.Value(httpRequestCtxKey{}).(*http.Request); ok {
		return r
	}
	return nil
}

// localOwnerMiddleware confines unauthenticated owner access to processes on this
// machine and the UI this server hosts. It covers reads as well as writes, and
// checks Host so a DNS name rebound to loopback cannot pass as same-origin.
func localOwnerMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackAddr(r.Host) || !isLoopbackAddr(r.RemoteAddr) || !isSameOrigin(r) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"type":"urn:openbooks:error:local_only","title":"Forbidden","status":403,"detail":"Local owner mode only accepts requests from the computer this server runs on and, in a browser, from this server's own web UI. On that computer, use the 127.0.0.1 or localhost address; in a browser, type it in directly. To connect from another computer, restart the server without --allow-local-owner and use a token."}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isLoopbackAddr reports whether a host with an optional port names this machine.
func isLoopbackAddr(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		if host, port, err = net.SplitHostPort(addr + ":80"); err != nil {
			return false
		}
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return strings.EqualFold(host, "localhost") || (err == nil && ip.IsLoopback())
}

// isSameOrigin accepts requests without browser origin headers, such as the CLI's.
// Unlike http.CrossOriginProtection it also applies to safe methods, and it does not
// let Sec-Fetch-Site: none, which browser extensions can send, excuse a foreign Origin.
func isSameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin":
		return true
	case "", "none":
		origin := r.Header.Get("Origin")
		scheme := "http://"
		if r.TLS != nil {
			scheme = "https://"
		}
		return origin == "" || strings.EqualFold(origin, scheme+r.Host)
	default:
		return false
	}
}

func corsMiddleware(rawOrigins []string, next http.Handler) http.Handler {
	allowAll := false
	allowed := make(map[string]struct{}, len(rawOrigins))
	for _, raw := range rawOrigins {
		for _, part := range strings.Split(raw, ",") {
			origin := strings.TrimSpace(strings.TrimRight(part, "/"))
			if origin == "" {
				continue
			}
			if origin == "*" {
				allowAll = true
				continue
			}
			allowed[strings.ToLower(origin)] = struct{}{}
		}
	}
	if !allowAll && len(allowed) == 0 {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		w.Header().Add("Vary", "Origin")

		matched := ""
		if origin != "" {
			if allowAll {
				matched = "*"
			} else if _, ok := allowed[strings.ToLower(strings.TrimRight(origin, "/"))]; ok {
				matched = origin
			}
		}

		if matched != "" {
			w.Header().Set("Access-Control-Allow-Origin", matched)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, Idempotency-Key")
			w.Header().Set("Access-Control-Expose-Headers", "Content-Disposition")
			w.Header().Set("Access-Control-Max-Age", "600")
		}

		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.Header().Add("Vary", "Access-Control-Request-Method")
			w.Header().Add("Vary", "Access-Control-Request-Headers")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// OpenAPI returns the live OpenAPI 3.1 document generated from Go types.
func (s *Server) OpenAPI() *huma.OpenAPI {
	return s.humaAPI.OpenAPI()
}

var publicOperations = map[string]bool{
	"healthz":              true,
	"list-packs":           true,
	"create-login-session": true,
	"poll-login-session":   true,
	"get-auth-config":      true,
	"setup-first-owner":    true,
	"create-web-session":   true,
	"delete-web-session":   true,
	"preview-invite":       true,
	"accept-invite":        true,
}

func (s *Server) isSameOriginBrowserRequest(r *http.Request) bool {
	if r == nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "same-origin":
		return true
	case "", "none":
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin == "" {
			return true
		}
		if pub := strings.TrimRight(strings.TrimSpace(s.opts.PublicURL), "/"); pub != "" && strings.EqualFold(origin, pub) {
			return true
		}
		if u, err := url.Parse(origin); err == nil && strings.EqualFold(u.Host, r.Host) {
			return true
		}
		return false
	default:
		return false
	}
}

func isUnsafeHTTPMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

// resolveRequestActor resolves authentication in strict precedence order:
// 1. Authorization: Bearer <token>
// 2. HttpOnly obk_session cookie (with same-origin CSRF check on unsafe methods)
// 3. Trusted reverse-proxy identity header (strict CIDR allowlist + CSRF check on unsafe methods)
// 4. Local owner fallback (loopback + same-origin only)
func (s *Server) resolveRequestActor(r *http.Request) (auth.Actor, int, string, string) {
	if r == nil {
		return auth.Actor{}, http.StatusUnauthorized, "authentication required", ""
	}
	rawAuth := strings.TrimSpace(r.Header.Get("Authorization"))
	if rawAuth != "" {
		scheme, token, ok := strings.Cut(rawAuth, " ")
		if !ok || !strings.EqualFold(scheme, "bearer") || strings.TrimSpace(token) == "" {
			return auth.Actor{}, http.StatusUnauthorized, "malformed Authorization header", "Expected format: Authorization: Bearer <token>"
		}
		actor, err := s.svc.Tokens().Resolve(r.Context(), token)
		if err != nil {
			detail := err.Error()
			var coded *errfmt.CodedError
			if errors.As(err, &coded) {
				detail = coded.Detail
			}
			return auth.Actor{}, http.StatusUnauthorized, detail, ""
		}
		actor.AuthMethod = "token"
		return actor, http.StatusOK, "", ""
	}

	if c, err := r.Cookie(auth.SessionCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		if isUnsafeHTTPMethod(r.Method) && !s.isSameOriginBrowserRequest(r) {
			return auth.Actor{}, http.StatusForbidden, "cross-origin cookie request rejected", ""
		}
		actor, _, err := s.svc.Users().ResolveSession(r.Context(), c.Value)
		if err == nil {
			return actor, http.StatusOK, "", ""
		}
		if s.proxyMatcher == nil && !s.opts.AllowLocalOwner {
			detail := err.Error()
			status := http.StatusUnauthorized
			var coded *errfmt.CodedError
			if errors.As(err, &coded) {
				detail = coded.Detail
				if coded.Exit == errfmt.ExitForbidden {
					status = http.StatusForbidden
				}
			}
			return auth.Actor{}, status, detail, ""
		}
	}

	if s.proxyMatcher != nil {
		if email, name, ok := s.proxyMatcher.ExtractIdentity(r); ok {
			if isUnsafeHTTPMethod(r.Method) && !s.isSameOriginBrowserRequest(r) {
				return auth.Actor{}, http.StatusForbidden, "cross-origin browser request rejected", ""
			}
			u, err := s.svc.Users().ResolveProxyUser(r.Context(), email, name, s.proxyMatcher.AutoProvisionRole())
			if err != nil {
				detail := err.Error()
				status := http.StatusForbidden
				var coded *errfmt.CodedError
				if errors.As(err, &coded) {
					detail = coded.Detail
					if coded.Exit == errfmt.ExitAuthRequired {
						status = http.StatusUnauthorized
					}
				}
				return auth.Actor{}, status, detail, ""
			}
			return auth.ActorFromUser(u, "proxy"), http.StatusOK, "", ""
		}
	}

	if s.opts.AllowLocalOwner {
		actor := auth.LocalOwnerActor("local-http")
		actor.AuthMethod = "local"
		return actor, http.StatusOK, "", ""
	}

	return auth.Actor{}, http.StatusUnauthorized, "authentication required", "Sign in to the web UI or pass Authorization: Bearer <token>"
}

func (s *Server) authMiddleware(ctx huma.Context, next func(huma.Context)) {
	op := ctx.Operation()
	if op != nil && publicOperations[op.OperationID] {
		if op.OperationID == "delete-web-session" {
			if r := httpRequestFromCtx(ctx.Context()); r != nil && !s.isSameOriginBrowserRequest(r) {
				_ = huma.WriteErr(s.humaAPI, ctx, http.StatusForbidden, "cross-origin session logout rejected")
				return
			}
		}
		next(ctx)
		return
	}

	r := httpRequestFromCtx(ctx.Context())
	actor, status, detail, hint := s.resolveRequestActor(r)
	if status != http.StatusOK {
		if hint != "" {
			_ = huma.WriteErr(s.humaAPI, ctx, status, detail, &huma.ErrorDetail{Message: hint, Location: "header.Authorization"})
		} else {
			_ = huma.WriteErr(s.humaAPI, ctx, status, detail)
		}
		return
	}

	ctx = huma.WithValue(ctx, actorCtxKey{}, actor)
	next(ctx)
}

func actorFromCtx(ctx context.Context) auth.Actor {
	if actor, ok := ctx.Value(actorCtxKey{}).(auth.Actor); ok {
		return actor
	}
	return auth.Actor{}
}

// mapError translates internal errfmt.CodedError values into RFC 9457 Problem Details.
func mapError(err error) error {
	if err == nil {
		return nil
	}
	var coded *errfmt.CodedError
	if !errors.As(err, &coded) {
		return &huma.ErrorModel{
			Type:   "urn:openbooks:error:internal",
			Title:  http.StatusText(http.StatusInternalServerError),
			Status: http.StatusInternalServerError,
			Detail: "internal server error",
		}
	}

	status := http.StatusInternalServerError
	switch coded.Exit {
	case errfmt.ExitUsage:
		status = http.StatusBadRequest
	case errfmt.ExitAuthRequired:
		status = http.StatusUnauthorized
	case errfmt.ExitForbidden:
		status = http.StatusForbidden
	case errfmt.ExitNotFound:
		status = http.StatusNotFound
	case errfmt.ExitRateLimited:
		status = http.StatusTooManyRequests
	case errfmt.ExitRetryable:
		status = http.StatusServiceUnavailable
	case errfmt.ExitInvariantViolation:
		if coded.Code == "idempotency_conflict" || coded.Code == "already_exists" || coded.Code == "already_reversed" || coded.Code == "proposal_already_resolved" || coded.Code == "already_reopened" {
			status = http.StatusConflict
		} else {
			status = http.StatusUnprocessableEntity
		}
	case errfmt.ExitConfig:
		status = http.StatusInternalServerError
	}

	model := &huma.ErrorModel{
		Type:   "urn:openbooks:error:" + coded.Code,
		Title:  http.StatusText(status),
		Status: status,
		Detail: coded.Detail,
	}
	if coded.Hint != "" {
		model.Errors = []*huma.ErrorDetail{
			{Message: coded.Hint, Location: "hint"},
		}
	}
	return model
}

var bearerSecurity = []map[string][]string{{"bearerAuth": {}}}

func (s *Server) registerSystemRoutes() {
	type healthBody struct {
		Status  string `json:"status"`
		Version string `json:"version"`
		Dialect string `json:"dialect"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "healthz",
		Method:      http.MethodGet,
		Path:        "/healthz",
		Summary:     "Service health check",
		Tags:        []string{"System"},
	}, func(_ context.Context, _ *struct{}) (*struct{ Body healthBody }, error) {
		return &struct{ Body healthBody }{
			Body: healthBody{
				Status:  "ok",
				Version: s.opts.Version,
				Dialect: string(s.svc.DB().Dialect),
			},
		}, nil
	})

	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "whoami",
		Method:      http.MethodGet,
		Path:        "/v1/whoami",
		Summary:     "Inspect authenticated actor, role, API pack, entity scope, and effective permissions",
		Tags:        []string{"Auth"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body whoamiBody }, error) {
		return &struct{ Body whoamiBody }{
			Body: buildWhoAmI(actorFromCtx(ctx)),
		}, nil
	})

	type packsResp struct {
		Body struct {
			Packs []auth.PackSpec `json:"packs"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-packs",
		Method:      http.MethodGet,
		Path:        "/v1/packs",
		Summary:     "List available scoped API capability packs",
		Tags:        []string{"Auth"},
	}, func(_ context.Context, _ *struct{}) (*packsResp, error) {
		resp := &packsResp{}
		resp.Body.Packs = auth.AllPacks()
		return resp, nil
	})

	// Token management
	type issueTokenReq struct {
		Body struct {
			auth.IssueTokenInput
			EntityScopeMode string `json:"entity_scope_mode,omitempty" doc:"Optional 'all' or 'selected' (when 'selected', entity_scope must be non-empty)"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-token",
		Method:        http.MethodPost,
		Path:          "/v1/tokens",
		DefaultStatus: http.StatusCreated,
		Summary:       "Issue a scoped RBAC API bearer token (secret shown once)",
		Tags:          []string{"Auth"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *issueTokenReq) (*struct{ Body auth.IssuedToken }, error) {
		if strings.EqualFold(strings.TrimSpace(in.Body.EntityScopeMode), "selected") && len(in.Body.EntityScope) == 0 {
			return nil, mapError(errfmt.New(errfmt.ExitUsage, "entity_scope_required", "select at least one company when restricting access to specific companies", "", nil))
		}
		tok, err := s.svc.Tokens().Issue(ctx, actorFromCtx(ctx), in.Body.IssueTokenInput)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body auth.IssuedToken }{Body: tok}, nil
	})

	type listTokensResp struct {
		Body struct {
			Tokens []auth.TokenRecord `json:"tokens"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-tokens",
		Method:      http.MethodGet,
		Path:        "/v1/tokens",
		Summary:     "List issued API token metadata (never exposes secrets)",
		Tags:        []string{"Auth"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, _ *struct{}) (*listTokensResp, error) {
		list, err := s.svc.Tokens().List(ctx, actorFromCtx(ctx))
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listTokensResp{}
		resp.Body.Tokens = list
		return resp, nil
	})

	type revokeTokenReq struct {
		ID string `path:"id" doc:"Token ULID to revoke"`
	}
	type revokeTokenResp struct {
		Body struct {
			Revoked bool   `json:"revoked"`
			ID      string `json:"id"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "revoke-token",
		Method:      http.MethodPost,
		Path:        "/v1/tokens/{id}/revoke",
		Summary:     "Revoke an API token immediately",
		Tags:        []string{"Auth"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *revokeTokenReq) (*revokeTokenResp, error) {
		if err := s.svc.Tokens().Revoke(ctx, actorFromCtx(ctx), in.ID); err != nil {
			return nil, mapError(err)
		}
		resp := &revokeTokenResp{}
		resp.Body.Revoked = true
		resp.Body.ID = in.ID
		return resp, nil
	})

	// Integrity verification & audit trail
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "verify-ledger",
		Method:      http.MethodGet,
		Path:        "/v1/verify",
		Summary:     "Verify SHA-256 audit hash chain, posted entry balances, and intercompany pairs",
		Tags:        []string{"Audit"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body ledger.VerifyReport }, error) {
		rep, err := s.svc.Verify(ctx, actorFromCtx(ctx))
		if err != nil {
			var coded *errfmt.CodedError
			if errors.As(err, &coded) && coded.Code == "verify_failed" {
				// Return the full diagnostic report with healthy:false and checks intact.
				return &struct{ Body ledger.VerifyReport }{Body: rep}, nil
			}
			return nil, mapError(err)
		}
		return &struct{ Body ledger.VerifyReport }{Body: rep}, nil
	})

	type auditLogReq struct {
		Entity string `query:"entity" doc:"Optional entity slug filter"`
		Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"500"`
	}
	type auditLogResp struct {
		Body struct {
			Events []ledger.AuditEvent `json:"events"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-audit-log",
		Method:      http.MethodGet,
		Path:        "/v1/audit-log",
		Summary:     "List tamper-evident SHA-256 hash-chained audit events",
		Tags:        []string{"Audit"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *auditLogReq) (*auditLogResp, error) {
		events, err := s.svc.ListAuditLog(ctx, actorFromCtx(ctx), in.Entity, in.Limit)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &auditLogResp{}
		resp.Body.Events = events
		return resp, nil
	})
}
