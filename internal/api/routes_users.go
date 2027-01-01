package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

type whoamiBody struct {
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Email       string            `json:"email,omitempty"`
	DisplayName string            `json:"display_name,omitempty"`
	AuthMethod  string            `json:"auth_method,omitempty"`
	Role        domain.Role       `json:"role"`
	Pack        auth.PackName     `json:"pack"`
	EntityScope []string          `json:"entity_scope,omitempty"`
	Permissions []auth.Permission `json:"permissions"`
}

func buildWhoAmI(actor auth.Actor) whoamiBody {
	return whoamiBody{
		ID:          actor.ID,
		Label:       actor.Label,
		Email:       actor.Email,
		DisplayName: actor.DisplayName,
		AuthMethod:  actor.AuthMethod,
		Role:        actor.Role,
		Pack:        actor.Pack,
		EntityScope: actor.EntityScope,
		Permissions: actor.EffectivePermissions(),
	}
}

func (s *Server) registerUserAndAuthRoutes() {
	// 1. Public auth capabilities discovery (used by SignInPage, InvitePage, SetupPage)
	type authConfigResp struct {
		Body struct {
			SetupRequired    bool   `json:"setup_required"`
			PasswordEnabled  bool   `json:"password_enabled"`
			OIDCEnabled      bool   `json:"oidc_enabled"`
			OIDCDisplayName  string `json:"oidc_display_name,omitempty"`
			OIDCLoginURL     string `json:"oidc_login_url,omitempty"`
			ProxyAuthEnabled bool   `json:"proxy_auth_enabled"`
			SCIMEnabled      bool   `json:"scim_enabled"`
			LocalOwnerMode   bool   `json:"local_owner_mode"`
			PublicURL        string `json:"public_url,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "get-auth-config",
		Method:      http.MethodGet,
		Path:        "/v1/auth/config",
		Summary:     "Inspect enabled authentication methods (password, OIDC SSO, proxy headers, initial owner setup)",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, _ *struct{}) (*authConfigResp, error) {
		hasUsers, err := s.svc.Users().HasAnyUsers(ctx)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &authConfigResp{}
		resp.Body.SetupRequired = !hasUsers && !s.opts.AllowLocalOwner && strings.TrimSpace(s.bootstrapCode) != ""
		resp.Body.PasswordEnabled = !s.opts.AllowLocalOwner
		resp.Body.OIDCEnabled = s.oidcAuth != nil
		if s.oidcAuth != nil {
			resp.Body.OIDCDisplayName = s.oidcAuth.Config().ProviderLabel()
			resp.Body.OIDCLoginURL = "/v1/auth/oidc/start"
		}
		resp.Body.ProxyAuthEnabled = s.proxyMatcher != nil
		resp.Body.SCIMEnabled = strings.TrimSpace(s.opts.SCIMToken) != ""
		resp.Body.LocalOwnerMode = s.opts.AllowLocalOwner
		resp.Body.PublicURL = strings.TrimRight(strings.TrimSpace(s.opts.PublicURL), "/")
		return resp, nil
	})

	// 2. First-run hosted owner setup (guarded by one-time bootstrap code printed to server stderr)
	type setupReq struct {
		Body struct {
			SetupCode   string `json:"setup_code" required:"true"`
			DisplayName string `json:"display_name" required:"true"`
			Email       string `json:"email" required:"true"`
			Password    string `json:"password" required:"true"`
		}
	}
	type sessionAuthResp struct {
		SetCookie http.Cookie `header:"Set-Cookie"`
		Body      struct {
			User  auth.User  `json:"user"`
			Actor whoamiBody `json:"actor"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "setup-first-owner",
		Method:        http.MethodPost,
		Path:          "/v1/auth/setup",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create the first owner account on a fresh hosted server using the one-time setup code",
		Tags:          []string{"Auth"},
	}, func(ctx context.Context, in *setupReq) (*sessionAuthResp, error) {
		if strings.TrimSpace(s.bootstrapCode) == "" {
			return nil, mapError(errfmt.New(errfmt.ExitForbidden, "setup_disabled", "initial web setup is disabled on this server", "", nil))
		}
		got := strings.ToUpper(strings.TrimSpace(in.Body.SetupCode))
		want := strings.ToUpper(strings.TrimSpace(s.bootstrapCode))
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			return nil, mapError(errfmt.New(errfmt.ExitForbidden, "invalid_setup_code", "That code isn't right. Use the most recent one in the server log.", "", nil))
		}
		u, err := s.svc.Users().BootstrapOwner(ctx, in.Body.Email, in.Body.DisplayName, in.Body.Password)
		if err != nil {
			return nil, mapError(err)
		}
		req := httpRequestFromCtx(ctx)
		secret, _, err := s.svc.Users().CreateSession(ctx, u.ID, "password", reqUserAgent(req), reqClientIP(req), true)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &sessionAuthResp{}
		resp.SetCookie = s.buildSessionCookie(req, secret, true)
		resp.Body.User = u
		resp.Body.Actor = buildWhoAmI(auth.ActorFromUser(u, "password"))
		return resp, nil
	})

	// 3. Email + password session sign-in (sets HttpOnly; SameSite=Lax cookie)
	type signInReq struct {
		Body struct {
			Email    string `json:"email" required:"true"`
			Password string `json:"password" required:"true"`
			Remember bool   `json:"remember,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "create-web-session",
		Method:      http.MethodPost,
		Path:        "/v1/auth/session",
		Summary:     "Sign in with email and password, setting an HttpOnly browser session cookie",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *signInReq) (*sessionAuthResp, error) {
		u, err := s.svc.Users().AuthenticatePassword(ctx, in.Body.Email, in.Body.Password)
		if err != nil {
			return nil, mapError(err)
		}
		req := httpRequestFromCtx(ctx)
		secret, _, err := s.svc.Users().CreateSession(ctx, u.ID, "password", reqUserAgent(req), reqClientIP(req), in.Body.Remember)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &sessionAuthResp{}
		resp.SetCookie = s.buildSessionCookie(req, secret, in.Body.Remember)
		resp.Body.User = u
		resp.Body.Actor = buildWhoAmI(auth.ActorFromUser(u, "password"))
		return resp, nil
	})

	// 4. Sign out (revokes active HttpOnly session cookie in DB + clears cookie)
	type signOutResp struct {
		SetCookie http.Cookie `header:"Set-Cookie"`
		Body      struct {
			SignedOut bool `json:"signed_out"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "delete-web-session",
		Method:      http.MethodDelete,
		Path:        "/v1/auth/session",
		Summary:     "Sign out the active browser session and clear the session cookie",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, _ *struct{}) (*signOutResp, error) {
		req := httpRequestFromCtx(ctx)
		if req != nil {
			if c, err := req.Cookie(auth.SessionCookieName); err == nil && c.Value != "" {
				_ = s.svc.Users().RevokeSession(ctx, c.Value)
			}
		}
		resp := &signOutResp{}
		resp.SetCookie = s.clearSessionCookie(req)
		resp.Body.SignedOut = true
		return resp, nil
	})

	// 5. Public one-time invite preview & password acceptance (Referrer-Policy: no-referrer, Cache-Control: no-store)
	type previewInviteReq struct {
		Token string `path:"token"`
	}
	type previewInviteResp struct {
		CacheControl   string `header:"Cache-Control"`
		ReferrerPolicy string `header:"Referrer-Policy"`
		Body           auth.InvitePreview
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "preview-invite",
		Method:      http.MethodGet,
		Path:        "/v1/auth/invites/{token}",
		Summary:     "Inspect a one-time invite link without consuming it",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *previewInviteReq) (*previewInviteResp, error) {
		prev, err := s.svc.Users().PreviewInvite(ctx, in.Token)
		if err != nil {
			return nil, mapError(err)
		}
		return &previewInviteResp{
			CacheControl:   "no-store",
			ReferrerPolicy: "no-referrer",
			Body:           prev,
		}, nil
	})

	type acceptInviteReq struct {
		Token string `path:"token"`
		Body  struct {
			DisplayName string `json:"display_name,omitempty"`
			Password    string `json:"password" required:"true"`
			Remember    bool   `json:"remember,omitempty"`
		}
	}
	type acceptInviteResp struct {
		SetCookie      http.Cookie `header:"Set-Cookie"`
		CacheControl   string      `header:"Cache-Control"`
		ReferrerPolicy string      `header:"Referrer-Policy"`
		Body           struct {
			User  auth.User  `json:"user"`
			Actor whoamiBody `json:"actor"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "accept-invite",
		Method:      http.MethodPost,
		Path:        "/v1/auth/invites/{token}/accept",
		Summary:     "Accept a one-time invite link with a password and start a signed-in browser session",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *acceptInviteReq) (*acceptInviteResp, error) {
		u, err := s.svc.Users().AcceptInvite(ctx, in.Token, in.Body.DisplayName, in.Body.Password)
		if err != nil {
			return nil, mapError(err)
		}
		req := httpRequestFromCtx(ctx)
		secret, _, err := s.svc.Users().CreateSession(ctx, u.ID, "password", reqUserAgent(req), reqClientIP(req), in.Body.Remember)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &acceptInviteResp{
			SetCookie:      s.buildSessionCookie(req, secret, in.Body.Remember),
			CacheControl:   "no-store",
			ReferrerPolicy: "no-referrer",
		}
		resp.Body.User = u
		resp.Body.Actor = buildWhoAmI(auth.ActorFromUser(u, "password"))
		return resp, nil
	})

	// 6. OIDC Authorization Code + PKCE browser redirects (plain GET links, compatible with CSP form-action 'none')
	s.mux.HandleFunc("GET /v1/auth/oidc/start", s.handleOIDCStart)
	s.mux.HandleFunc("GET /v1/auth/oidc/callback", s.handleOIDCCallback)

	// 7. Owner user management endpoints (Settings → People & access + CLI)
	type listUsersResp struct {
		Body struct {
			Users []auth.User `json:"users"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-users",
		Method:      http.MethodGet,
		Path:        "/v1/users",
		Summary:     "List human accounts (owner only)",
		Tags:        []string{"Auth"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, _ *struct{}) (*listUsersResp, error) {
		list, err := s.svc.Users().ListUsers(ctx, actorFromCtx(ctx))
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listUsersResp{}
		resp.Body.Users = list
		return resp, nil
	})

	type createUserReq struct {
		Body struct {
			Email           string        `json:"email" required:"true"`
			DisplayName     string        `json:"display_name,omitempty"`
			Password        string        `json:"password,omitempty"`
			Role            domain.Role   `json:"role" required:"true"`
			Pack            auth.PackName `json:"pack,omitempty"`
			EntityScope     []string      `json:"entity_scope,omitempty"`
			EntityScopeMode string        `json:"entity_scope_mode,omitempty" doc:"Optional 'all' or 'selected' (when 'selected', entity_scope must be non-empty)"`
			ExpiresAt       *string       `json:"expires_at,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-user",
		Method:        http.MethodPost,
		Path:          "/v1/users",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create a human user directly (owner only)",
		Tags:          []string{"Auth"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createUserReq) (*struct{ Body auth.User }, error) {
		if err := validateScopeMode(in.Body.EntityScopeMode, in.Body.EntityScope, in.Body.Role); err != nil {
			return nil, mapError(err)
		}
		u, err := s.svc.Users().CreateUser(ctx, actorFromCtx(ctx), auth.CreateUserInput{
			Email:       in.Body.Email,
			DisplayName: in.Body.DisplayName,
			Password:    in.Body.Password,
			Role:        in.Body.Role,
			Pack:        in.Body.Pack,
			EntityScope: in.Body.EntityScope,
			ExpiresAt:   in.Body.ExpiresAt,
		})
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body auth.User }{Body: u}, nil
	})

	type inviteUserReq struct {
		Body struct {
			Email           string        `json:"email" required:"true"`
			DisplayName     string        `json:"display_name,omitempty"`
			Role            domain.Role   `json:"role" required:"true"`
			Pack            auth.PackName `json:"pack,omitempty"`
			EntityScope     []string      `json:"entity_scope,omitempty"`
			EntityScopeMode string        `json:"entity_scope_mode,omitempty" doc:"Optional 'all' or 'selected' (when 'selected', entity_scope must be non-empty)"`
			ExpiresAt       *string       `json:"expires_at,omitempty"`
		}
	}
	type issuedInviteResp struct {
		Body struct {
			auth.IssuedInvite
			InviteURL string `json:"invite_url"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "invite-user",
		Method:        http.MethodPost,
		Path:          "/v1/users/invite",
		DefaultStatus: http.StatusCreated,
		Summary:       "Invite a person and generate a one-time invite link (owner only)",
		Tags:          []string{"Auth"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *inviteUserReq) (*issuedInviteResp, error) {
		if err := validateScopeMode(in.Body.EntityScopeMode, in.Body.EntityScope, in.Body.Role); err != nil {
			return nil, mapError(err)
		}
		inv, err := s.svc.Users().InviteUser(ctx, actorFromCtx(ctx), auth.InviteUserInput{
			Email:       in.Body.Email,
			DisplayName: in.Body.DisplayName,
			Role:        in.Body.Role,
			Pack:        in.Body.Pack,
			EntityScope: in.Body.EntityScope,
			ExpiresAt:   in.Body.ExpiresAt,
		})
		if err != nil {
			return nil, mapError(err)
		}
		req := httpRequestFromCtx(ctx)
		resp := &issuedInviteResp{}
		resp.Body.IssuedInvite = inv
		resp.Body.InviteURL = s.absoluteURL(req, inv.InvitePath)
		return resp, nil
	})

	type getUserReq struct {
		ID string `path:"id"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "get-user",
		Method:      http.MethodGet,
		Path:        "/v1/users/{id}",
		Summary:     "Fetch one user by ID (owner only)",
		Tags:        []string{"Auth"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *getUserReq) (*struct{ Body auth.User }, error) {
		if err := actorFromCtx(ctx).Authorize(auth.PermTokenManage, ""); err != nil {
			return nil, mapError(err)
		}
		u, err := s.svc.Users().GetUser(ctx, in.ID)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body auth.User }{Body: u}, nil
	})

	type updateUserReq struct {
		ID   string `path:"id"`
		Body struct {
			DisplayName     *string          `json:"display_name,omitempty"`
			Role            *domain.Role     `json:"role,omitempty"`
			Pack            *auth.PackName   `json:"pack,omitempty"`
			EntityScope     *[]string        `json:"entity_scope,omitempty"`
			EntityScopeMode string           `json:"entity_scope_mode,omitempty"`
			ExpiresAt       *string          `json:"expires_at,omitempty"`
			ClearExpiry     bool             `json:"clear_expiry,omitempty"`
			Status          *auth.UserStatus `json:"status,omitempty"`
			Password        *string          `json:"password,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "update-user",
		Method:      http.MethodPatch,
		Path:        "/v1/users/{id}",
		Summary:     "Update a user's role, company access, expiry, or disabled state (owner only)",
		Tags:        []string{"Auth"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *updateUserReq) (*struct{ Body auth.User }, error) {
		if in.Body.EntityScopeMode == "selected" && (in.Body.EntityScope == nil || len(*in.Body.EntityScope) == 0) {
			return nil, mapError(errfmt.New(errfmt.ExitUsage, "entity_scope_required", "select at least one company when restricting access to specific companies", "", nil))
		}
		if in.Body.Role != nil && *in.Body.Role == domain.RoleOwner && in.Body.EntityScope != nil && len(*in.Body.EntityScope) > 0 {
			return nil, mapError(errfmt.New(errfmt.ExitUsage, "owner_requires_all_entities", "owners must have access to all companies", "", nil))
		}
		u, err := s.svc.Users().UpdateUser(ctx, actorFromCtx(ctx), in.ID, auth.UpdateUserInput{
			DisplayName: in.Body.DisplayName,
			Role:        in.Body.Role,
			Pack:        in.Body.Pack,
			EntityScope: in.Body.EntityScope,
			ExpiresAt:   in.Body.ExpiresAt,
			ClearExpiry: in.Body.ClearExpiry,
			Status:      in.Body.Status,
			Password:    in.Body.Password,
		})
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body auth.User }{Body: u}, nil
	})

	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "reinvite-user",
		Method:      http.MethodPost,
		Path:        "/v1/users/{id}/reinvite",
		Summary:     "Issue a fresh one-time invite or password reset link (owner only)",
		Tags:        []string{"Auth"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *getUserReq) (*issuedInviteResp, error) {
		inv, err := s.svc.Users().ReinviteUser(ctx, actorFromCtx(ctx), in.ID, auth.DefaultInviteTTL)
		if err != nil {
			return nil, mapError(err)
		}
		req := httpRequestFromCtx(ctx)
		resp := &issuedInviteResp{}
		resp.Body.IssuedInvite = inv
		resp.Body.InviteURL = s.absoluteURL(req, inv.InvitePath)
		return resp, nil
	})

	type revokeSessResp struct {
		Body struct {
			Revoked bool   `json:"revoked"`
			UserID  string `json:"user_id"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "revoke-user-sessions",
		Method:      http.MethodPost,
		Path:        "/v1/users/{id}/revoke-sessions",
		Summary:     "Sign a user out of all active browser sessions immediately (owner only)",
		Tags:        []string{"Auth"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *getUserReq) (*revokeSessResp, error) {
		if err := s.svc.Users().RevokeAllUserSessions(ctx, actorFromCtx(ctx), in.ID); err != nil {
			return nil, mapError(err)
		}
		resp := &revokeSessResp{}
		resp.Body.Revoked = true
		resp.Body.UserID = in.ID
		return resp, nil
	})
}

func validateScopeMode(mode string, scope []string, role domain.Role) error {
	if strings.EqualFold(strings.TrimSpace(mode), "selected") && len(scope) == 0 {
		return errfmt.New(errfmt.ExitUsage, "entity_scope_required", "select at least one company when restricting access to specific companies", "", nil)
	}
	if role == domain.RoleOwner && len(scope) > 0 {
		return errfmt.New(errfmt.ExitUsage, "owner_requires_all_entities", "owners must have access to all companies", "", nil)
	}
	return nil
}

/* ---------- OIDC Authorization Code + PKCE HTTP Handlers ---------- */

func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	if s.oidcAuth == nil {
		http.Error(w, "SSO is not configured on this server", http.StatusNotFound)
		return
	}
	nextPath := auth.SanitizeNextPath(r.URL.Query().Get("next"))
	inviteToken := strings.TrimSpace(r.URL.Query().Get("invite"))
	prompt := strings.TrimSpace(r.URL.Query().Get("prompt"))
	redirectURI := s.absoluteURL(r, "/v1/auth/oidc/callback")

	authURL, flowCookie, err := s.oidcAuth.BeginFlow(r.Context(), redirectURI, nextPath, inviteToken, prompt)
	if err != nil {
		s.redirectOIDCError(w, r, inviteToken, "oidc_unavailable", "", "", "Could not connect to your SSO provider. Please try again.")
		return
	}

	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is dynamically set for HTTPS and omitted only for localhost HTTP dev
		Name:     auth.OIDCFlowCookieName,
		Value:    flowCookie,
		Path:     "/v1/auth/oidc",
		HttpOnly: true,
		Secure:   s.isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   auth.OIDCFlowCookieMaxAge,
	})
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, authURL, http.StatusFound) //nolint:gosec // authURL comes from operator-configured OIDC IdP discovery
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidcAuth == nil {
		http.Error(w, "SSO is not configured on this server", http.StatusNotFound)
		return
	}
	// Clear the transient flow cookie regardless of outcome.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is dynamically set for HTTPS and omitted only for localhost HTTP dev
		Name:     auth.OIDCFlowCookieName,
		Value:    "",
		Path:     "/v1/auth/oidc",
		HttpOnly: true,
		Secure:   s.isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")

	if errParam := strings.TrimSpace(r.URL.Query().Get("error")); errParam != "" {
		desc := strings.TrimSpace(r.URL.Query().Get("error_description"))
		if desc == "" {
			desc = "SSO sign-in was cancelled or denied."
		}
		s.redirectOIDCError(w, r, "", errParam, "", "", desc)
		return
	}

	flowCookie, err := r.Cookie(auth.OIDCFlowCookieName)
	if err != nil || flowCookie.Value == "" {
		s.redirectOIDCError(w, r, "", "oidc_state_missing", "", "", "Your sign-in session expired. Please try again.")
		return
	}

	redirectURI := s.absoluteURL(r, "/v1/auth/oidc/callback")
	claims, flow, err := s.oidcAuth.CompleteFlow(r.Context(), redirectURI, flowCookie.Value, r.URL.Query().Get("state"), r.URL.Query().Get("code"))
	if err != nil {
		s.redirectOIDCError(w, r, flow.InviteToken, "oidc_failed", "", "", err.Error())
		return
	}

	var u auth.User
	if flow.InviteToken != "" {
		if !claims.EmailVerified {
			s.redirectOIDCError(w, r, flow.InviteToken, "oidc_email_unverified", claims.Email, "", "Your SSO provider has not verified this email address.")
			return
		}
		u, err = s.svc.Users().AcceptInviteViaOIDC(r.Context(), flow.InviteToken, claims.Issuer, claims.Subject, claims.Email, claims.DisplayName)
	} else {
		cfg := s.oidcAuth.Config()
		u, err = s.svc.Users().ResolveOIDCLogin(r.Context(), claims.Issuer, claims.Subject, claims.Email, claims.EmailVerified, claims.DisplayName, cfg.AllowedDomains, cfg.DefaultRole)
	}
	if err != nil {
		code := "oidc_denied"
		detail := err.Error()
		expiredAt := ""
		var coded *errfmt.CodedError
		if errors.As(err, &coded) {
			code = coded.Code
			detail = coded.Detail
			if ts, ok := strings.CutPrefix(coded.Hint, "expired_at:"); ok {
				expiredAt = ts
			}
		}
		s.redirectOIDCError(w, r, flow.InviteToken, code, claims.Email, expiredAt, detail)
		return
	}

	secret, _, err := s.svc.Users().CreateSession(r.Context(), u.ID, "oidc", reqUserAgent(r), reqClientIP(r), true)
	if err != nil {
		s.redirectOIDCError(w, r, flow.InviteToken, "session_failed", "", "", "Could not start your session. Please try again.")
		return
	}
	c := s.buildSessionCookie(r, secret, true)
	http.SetCookie(w, &c)
	http.Redirect(w, r, auth.SanitizeNextPath(flow.Next), http.StatusFound)
}

func (s *Server) redirectOIDCError(w http.ResponseWriter, r *http.Request, inviteToken, code, email, expiredAt, detail string) {
	q := url.Values{}
	q.Set("oidc_error", code)
	if email != "" {
		q.Set("oidc_email", email)
	}
	if expiredAt != "" {
		q.Set("oidc_expired_at", expiredAt)
	}
	if detail != "" {
		q.Set("oidc_detail", detail)
	}
	target := "/sign-in?" + q.Encode()
	if inviteToken != "" {
		target = "/invite/" + url.PathEscape(inviteToken) + "?" + q.Encode()
	}
	http.Redirect(w, r, target, http.StatusFound)
}

/* ---------- Cookie & URL Helpers ---------- */

func (s *Server) isHTTPSRequest(r *http.Request) bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(s.opts.PublicURL)), "https://") {
		return true
	}
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	if s.proxyMatcher != nil && s.proxyMatcher.IsTrustedPeer(r) {
		return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
	}
	return false
}

func (s *Server) absoluteURL(r *http.Request, path string) string {
	base := strings.TrimRight(strings.TrimSpace(s.opts.PublicURL), "/")
	if base == "" && r != nil {
		scheme := "http"
		if s.isHTTPSRequest(r) {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	if base == "" {
		return path
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + path
}

func (s *Server) buildSessionCookie(r *http.Request, secret string, remember bool) http.Cookie {
	c := http.Cookie{ //nolint:gosec // Secure is dynamically set for HTTPS and omitted only for localhost HTTP dev
		Name:     auth.SessionCookieName,
		Value:    secret,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
	}
	if remember {
		c.MaxAge = int(auth.SessionTTLRemembered / time.Second)
		c.Expires = time.Now().UTC().Add(auth.SessionTTLRemembered)
	}
	return c
}

func (s *Server) clearSessionCookie(r *http.Request) http.Cookie {
	return http.Cookie{ //nolint:gosec // Secure is dynamically set for HTTPS and omitted only for localhost HTTP dev
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
	}
}

func reqUserAgent(r *http.Request) string {
	if r == nil {
		return ""
	}
	return r.UserAgent()
}

func reqClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	return r.RemoteAddr
}

// writeJSON is a compact helper for raw handlers (SCIM / errors).
func writeJSON(w http.ResponseWriter, status int, contentType string, v any) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
