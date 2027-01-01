package api_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/voska/openbooks/internal/api"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

func newTempLedger(t *testing.T) *ledger.Service {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "auth-e2e.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return ledger.New(db)
}

func doReq(t *testing.T, handler http.Handler, method, target string, body any, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, target, rdr)
	req.RemoteAddr = "127.0.0.1:54321"
	if body != nil && headers["Content-Type"] == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func findCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestUsersBootstrapInvitesSessionsCSRFAndCPAScope(t *testing.T) {
	svc := newTempLedger(t)
	ctx := context.Background()
	ownerLocal := auth.LocalOwnerActor("seed")
	for _, slug := range []string{"bannerman", "personal"} {
		if _, err := svc.CreateEntity(ctx, ownerLocal, ledger.CreateEntityInput{
			Slug: slug, LegalName: strings.ToUpper(slug[:1]) + slug[1:] + " Advisory, LLC",
			EntityType: domain.EntityTypeSMLLC, FunctionalCurrency: "USD", SeedDefaultChart: true,
		}); err != nil {
			t.Fatalf("seed entity %s: %v", slug, err)
		}
	}

	srv := api.New(svc, api.Options{
		Version:       "0.3.0-test",
		PublicURL:     "https://books.bannerman.example",
		BootstrapCode: "OBK-SETUP-TEST-9999",
	})
	h := srv.Handler()

	// 1. Auth config advertises setup_required=true before any user exists.
	rec := doReq(t, h, http.MethodGet, "/v1/auth/config", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"setup_required":true`) {
		t.Fatalf("expected setup_required=true, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Wrong setup code rejected.
	rec = doReq(t, h, http.MethodPost, "/v1/auth/setup", map[string]any{
		"setup_code": "WRONG-CODE", "display_name": "Matt", "email": "matt@bannerman.example", "password": "correct-horse-battery",
	}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bad setup code got %d, want 403", rec.Code)
	}

	// 3. Valid bootstrap creates owner and sets HttpOnly session cookie.
	rec = doReq(t, h, http.MethodPost, "/v1/auth/setup", map[string]any{
		"setup_code": "OBK-SETUP-TEST-9999", "display_name": "Matt Voska", "email": "matt@bannerman.example", "password": "correct-horse-battery",
	}, nil)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"permissions"`) {
		t.Fatalf("setup owner got %d: %s", rec.Code, rec.Body.String())
	}
	ownerCookie := findCookie(rec, auth.SessionCookieName)
	if ownerCookie == nil || !ownerCookie.HttpOnly || !ownerCookie.Secure || ownerCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("expected HttpOnly Secure SameSite=Lax session cookie, got %+v", ownerCookie)
	}

	// Second setup attempt must fail.
	rec = doReq(t, h, http.MethodPost, "/v1/auth/setup", map[string]any{
		"setup_code": "OBK-SETUP-TEST-9999", "display_name": "Intruder", "email": "evil@bannerman.example", "password": "correct-horse-battery",
	}, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second setup got %d, want 422", rec.Code)
	}

	// 4. Cookie authenticates /v1/whoami with real human identity; cross-origin POST is blocked by CSRF check.
	rec = doReq(t, h, http.MethodGet, "/v1/whoami", nil, nil, ownerCookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"auth_method":"password"`) || !strings.Contains(rec.Body.String(), `"matt@bannerman.example"`) {
		t.Fatalf("whoami with cookie failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, http.MethodPost, "/v1/users/invite", map[string]any{
		"email": "evil@example.com", "role": "read_only",
	}, map[string]string{"Origin": "https://attacker.example", "Sec-Fetch-Site": "cross-site"}, ownerCookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin cookie POST got %d, want 403", rec.Code)
	}

	// 5. Empty entity_scope with entity_scope_mode="selected" must be rejected.
	rec = doReq(t, h, http.MethodPost, "/v1/users/invite", map[string]any{
		"email": "dana@cpa.example", "role": "accountant", "pack": "tax-preparation",
		"entity_scope_mode": "selected", "entity_scope": []string{},
	}, nil, ownerCookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("selected scope with empty list got %d, want 400: %s", rec.Code, rec.Body.String())
	}

	// 6. Invite Bannerman CPA with scoped entity + expiry.
	rec = doReq(t, h, http.MethodPost, "/v1/users/invite", map[string]any{
		"email": "dana@cpa.example", "display_name": "Dana Lee",
		"role": "accountant", "pack": "tax-preparation",
		"entity_scope_mode": "selected", "entity_scope": []string{"bannerman"},
		"expires_at": "2030-05-01T00:00:00Z",
	}, nil, ownerCookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite CPA got %d: %s", rec.Code, rec.Body.String())
	}
	var invResp struct {
		User        auth.User `json:"user"`
		InviteToken string    `json:"invite_token"`
		InviteURL   string    `json:"invite_url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &invResp); err != nil {
		t.Fatalf("decode invite resp: %v", err)
	}
	if !strings.HasPrefix(invResp.InviteURL, "https://books.bannerman.example/invite/obk_inv_") {
		t.Fatalf("unexpected invite_url: %q", invResp.InviteURL)
	}

	// Preview invite must not consume it and must include inviter + company name + Referrer-Policy: no-referrer.
	rec = doReq(t, h, http.MethodGet, "/v1/auth/invites/"+invResp.InviteToken, nil, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("preview invite got %d (Referrer-Policy=%q): %s", rec.Code, rec.Header().Get("Referrer-Policy"), rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"invited_by":"Matt Voska"`) || !strings.Contains(rec.Body.String(), `"Bannerman Advisory, LLC"`) {
		t.Fatalf("preview invite missing expected metadata: %s", rec.Body.String())
	}

	// Accept invite -> sets password, activates CPA, issues cookie.
	rec = doReq(t, h, http.MethodPost, "/v1/auth/invites/"+invResp.InviteToken+"/accept", map[string]any{
		"display_name": "Dana Lee, CPA", "password": "bannerman-tax-season-2027", "remember": false,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("accept invite got %d: %s", rec.Code, rec.Body.String())
	}
	cpaCookie := findCookie(rec, auth.SessionCookieName)
	if cpaCookie == nil {
		t.Fatalf("expected session cookie on accept invite")
	}

	// Reusing the one-time invite link fails cleanly.
	rec = doReq(t, h, http.MethodPost, "/v1/auth/invites/"+invResp.InviteToken+"/accept", map[string]any{
		"password": "another-password-1234",
	}, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reused invite got %d, want 422", rec.Code)
	}

	// 7. Verify CPA permissions: CAN read bannerman & post adjusting entry, CANNOT read personal or manage users.
	rec = doReq(t, h, http.MethodGet, "/v1/entities/bannerman/accounts", nil, nil, cpaCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("CPA read bannerman accounts got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, http.MethodGet, "/v1/entities/personal/accounts", nil, nil, cpaCookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("CPA read personal accounts got %d, want 403", rec.Code)
	}
	rec = doReq(t, h, http.MethodPost, "/v1/entities/bannerman/entries", map[string]any{
		"entry_date": "2026-12-31", "description": "Year-end legal accrual", "is_adjusting": true,
		"lines": []map[string]any{
			{"account_code": "6300", "direction": "debit", "amount": "1500.00"},
			{"account_code": "2000", "direction": "credit", "amount": "1500.00"},
		},
	}, nil, cpaCookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("CPA post adjusting entry got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, http.MethodPost, "/v1/entities/bannerman/entries", map[string]any{
		"entry_date": "2026-12-31", "description": "Regular day-to-day entry", "is_adjusting": false,
		"lines": []map[string]any{
			{"account_code": "6300", "direction": "debit", "amount": "100.00"},
			{"account_code": "2000", "direction": "credit", "amount": "100.00"},
		},
	}, nil, cpaCookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("CPA post regular entry got %d, want 403", rec.Code)
	}
	rec = doReq(t, h, http.MethodGet, "/v1/users", nil, nil, cpaCookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("CPA list users got %d, want 403", rec.Code)
	}

	// 8. Owner cannot disable themselves when they are the last active owner.
	var listResp struct {
		Users []auth.User `json:"users"`
	}
	rec = doReq(t, h, http.MethodGet, "/v1/users", nil, nil, ownerCookie)
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	var ownerID string
	for _, u := range listResp.Users {
		if u.Email == "matt@bannerman.example" {
			ownerID = u.ID
		}
	}
	rec = doReq(t, h, http.MethodPatch, "/v1/users/"+ownerID, map[string]any{"status": "disabled"}, nil, ownerCookie)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("disabling last owner got %d, want 422: %s", rec.Code, rec.Body.String())
	}

	// 9. Disabling CPA immediately invalidates their active session cookie.
	rec = doReq(t, h, http.MethodPatch, "/v1/users/"+invResp.User.ID, map[string]any{"status": "disabled"}, nil, ownerCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable CPA got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, http.MethodGet, "/v1/whoami", nil, nil, cpaCookie)
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("disabled CPA cookie still worked: %d %s", rec.Code, rec.Body.String())
	}

	// 10. Sign out clears & revokes owner cookie.
	rec = doReq(t, h, http.MethodDelete, "/v1/auth/session", nil, nil, ownerCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("sign out got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, http.MethodGet, "/v1/whoami", nil, nil, ownerCookie)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked owner cookie got %d, want 401", rec.Code)
	}
}

func TestOIDCAuthorizationCodePKCEFlow(t *testing.T) {
	// Spin up a real local OIDC IdP with RSA-256 JWKS discovery & PKCE S256 verification.
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	pubJWK := jose.JSONWebKey{Key: &rsaKey.PublicKey, KeyID: "test-kid-1", Algorithm: string(jose.RS256), Use: "sig"}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: rsaKey}, (&jose.SignerOptions{}).WithHeader("kid", "test-kid-1").WithType("JWT"))
	if err != nil {
		t.Fatalf("jose signer: %v", err)
	}

	type issuedCode struct {
		nonce         string
		codeChallenge string
		email         string
		name          string
		subject       string
	}
	codes := map[string]issuedCode{}
	var idpURL string
	nextIdentity := struct{ sub, email, name string }{"sub-dana-1", "dana@cpa.example", "Dana Lee"}

	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                                idpURL,
				"authorization_endpoint":                idpURL + "/authorize",
				"token_endpoint":                        idpURL + "/token",
				"jwks_uri":                              idpURL + "/jwks",
				"id_token_signing_alg_values_supported": []string{"RS256"},
			})
		case "/jwks":
			_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{pubJWK}})
		case "/authorize":
			q := r.URL.Query()
			if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
				http.Error(w, "missing PKCE S256", http.StatusBadRequest)
				return
			}
			codes["auth-code-123"] = issuedCode{
				nonce:         q.Get("nonce"),
				codeChallenge: q.Get("code_challenge"),
				email:         nextIdentity.email,
				name:          nextIdentity.name,
				subject:       nextIdentity.sub,
			}
			cb, _ := url.Parse(q.Get("redirect_uri"))
			cbQ := cb.Query()
			cbQ.Set("code", "auth-code-123")
			cbQ.Set("state", q.Get("state"))
			cb.RawQuery = cbQ.Encode()
			http.Redirect(w, r, cb.String(), http.StatusFound)
		case "/token":
			_ = r.ParseForm()
			ic, ok := codes[r.FormValue("code")]
			if !ok {
				http.Error(w, "bad code", http.StatusBadRequest)
				return
			}
			sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != ic.codeChallenge {
				http.Error(w, "PKCE verifier mismatch", http.StatusBadRequest)
				return
			}
			now := time.Now().UTC()
			cl := struct {
				jwt.Claims
				Nonce         string `json:"nonce"`
				Email         string `json:"email"`
				EmailVerified bool   `json:"email_verified"`
				Name          string `json:"name"`
			}{
				Claims: jwt.Claims{
					Issuer:   idpURL,
					Subject:  ic.subject,
					Audience: jwt.Audience{"openbooks-client"},
					IssuedAt: jwt.NewNumericDate(now),
					Expiry:   jwt.NewNumericDate(now.Add(5 * time.Minute)),
				},
				Nonce:         ic.nonce,
				Email:         ic.email,
				EmailVerified: true,
				Name:          ic.name,
			}
			rawJWT, _ := jwt.Signed(signer).Claims(cl).Serialize()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "idp-access-tok",
				"token_type":   "Bearer",
				"id_token":     rawJWT,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer idp.Close()
	idpURL = idp.URL

	svc := newTempLedger(t)
	ctx := context.Background()
	owner := auth.LocalOwnerActor("seed")
	inv, err := svc.Users().InviteUser(ctx, owner, auth.InviteUserInput{
		Email: "dana@cpa.example", DisplayName: "Dana Lee",
		Role: domain.RoleAccountant, Pack: auth.PackTaxPreparation,
	})
	if err != nil {
		t.Fatalf("invite dana: %v", err)
	}

	srv := api.New(svc, api.Options{
		Version:   "0.3.0-test",
		PublicURL: "https://books.bannerman.example",
		OIDC: auth.OIDCConfig{
			Issuer:         idpURL,
			ClientID:       "openbooks-client",
			ClientSecret:   "secret",
			DisplayName:    "Google",
			AllowedDomains: []string{"bannerman.example"},
			DefaultRole:    domain.RoleReadOnly,
			HTTPClient:     idp.Client(),
		},
	})
	h := srv.Handler()

	// Helper to run start -> IdP authorize -> callback end-to-end.
	runOIDC := func(startTarget string) *httptest.ResponseRecorder {
		startRec := doReq(t, h, http.MethodGet, startTarget, nil, nil)
		if startRec.Code != http.StatusFound {
			t.Fatalf("oidc start got %d: %s", startRec.Code, startRec.Body.String())
		}
		flowCookie := findCookie(startRec, auth.OIDCFlowCookieName)
		if flowCookie == nil {
			t.Fatalf("missing oidc flow cookie")
		}
		// Hit mock IdP /authorize (don't follow redirect).
		idpClient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		idpResp, err := idpClient.Get(startRec.Header().Get("Location"))
		if err != nil {
			t.Fatalf("idp authorize: %v", err)
		}
		_ = idpResp.Body.Close()
		cbLoc, _ := url.Parse(idpResp.Header.Get("Location"))
		return doReq(t, h, http.MethodGet, cbLoc.RequestURI(), nil, nil, flowCookie)
	}

	// 1. Invited CPA accepts invite via OIDC when email matches -> gets HttpOnly session cookie!
	cbRec := runOIDC("/v1/auth/oidc/start?invite=" + url.QueryEscape(inv.InviteToken))
	if cbRec.Code != http.StatusFound || cbRec.Header().Get("Location") != "/" {
		t.Fatalf("OIDC invite accept failed: %d loc=%s", cbRec.Code, cbRec.Header().Get("Location"))
	}
	cpaCookie := findCookie(cbRec, auth.SessionCookieName)
	if cpaCookie == nil {
		t.Fatalf("expected session cookie after OIDC invite accept")
	}
	whoRec := doReq(t, h, http.MethodGet, "/v1/whoami", nil, nil, cpaCookie)
	if whoRec.Code != http.StatusOK || !strings.Contains(whoRec.Body.String(), `"auth_method":"oidc"`) || !strings.Contains(whoRec.Body.String(), `"role":"accountant"`) {
		t.Fatalf("OIDC whoami unexpected: %d %s", whoRec.Code, whoRec.Body.String())
	}

	// 2. Domain-allowed Bannerman employee gets JIT provisioned as read_only.
	nextIdentity = struct{ sub, email, name string }{"sub-alex-2", "alex@bannerman.example", "Alex Ops"}
	cbRec = runOIDC("/v1/auth/oidc/start?next=/e/bannerman/reports")
	if cbRec.Code != http.StatusFound || cbRec.Header().Get("Location") != "/e/bannerman/reports" {
		t.Fatalf("OIDC JIT login failed: %d loc=%s", cbRec.Code, cbRec.Header().Get("Location"))
	}
	alexCookie := findCookie(cbRec, auth.SessionCookieName)
	whoRec = doReq(t, h, http.MethodGet, "/v1/whoami", nil, nil, alexCookie)
	if whoRec.Code != http.StatusOK || !strings.Contains(whoRec.Body.String(), `"role":"read_only"`) {
		t.Fatalf("OIDC JIT whoami unexpected: %d %s", whoRec.Code, whoRec.Body.String())
	}

	// 3. Uninvited outside email is rejected cleanly back to /sign-in?oidc_error=user_not_invited.
	nextIdentity = struct{ sub, email, name string }{"sub-stranger-3", "stranger@other.example", "Stranger"}
	cbRec = runOIDC("/v1/auth/oidc/start")
	if cbRec.Code != http.StatusFound || !strings.Contains(cbRec.Header().Get("Location"), "oidc_error=user_not_invited") {
		t.Fatalf("expected user_not_invited redirect, got %d loc=%s", cbRec.Code, cbRec.Header().Get("Location"))
	}
}

func TestSCIM20UsersGroupsAndProxyAuth(t *testing.T) {
	svc := newTempLedger(t)
	srv := api.New(svc, api.Options{
		Version:   "0.3.0-test",
		SCIMToken: "scim-super-secret-token",
		TrustedProxy: auth.TrustedProxyConfig{
			CIDRs:             []string{"10.0.0.0/8"},
			EmailHeader:       "Cf-Access-Authenticated-User-Email",
			NameHeader:        "Cf-Access-Authenticated-User-Name",
			AutoProvisionRole: domain.RoleReadOnly,
		},
	})
	h := srv.Handler()
	scimHdr := map[string]string{"Authorization": "Bearer scim-super-secret-token"}

	// 1. SCIM rejects missing or wrong token.
	rec := doReq(t, h, http.MethodGet, "/scim/v2/Users", nil, map[string]string{"Authorization": "Bearer wrong"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad SCIM token got %d, want 401", rec.Code)
	}

	// 2. ServiceProviderConfig discovery works.
	rec = doReq(t, h, http.MethodGet, "/scim/v2/ServiceProviderConfig", nil, scimHdr)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/scim+json") {
		t.Fatalf("ServiceProviderConfig failed: %d ct=%s", rec.Code, rec.Header().Get("Content-Type"))
	}

	// 3. Provision user via SCIM POST /scim/v2/Users.
	rec = doReq(t, h, http.MethodPost, "/scim/v2/Users", map[string]any{
		"schemas":     []string{"urn:ietf:params:scim:schemas:core:2.0:User"},
		"externalId":  "okta-u-101",
		"userName":    "sam@bannerman.example",
		"displayName": "Sam Finance",
		"active":      true,
	}, scimHdr)
	if rec.Code != http.StatusCreated {
		t.Fatalf("SCIM create user got %d: %s", rec.Code, rec.Body.String())
	}
	var scimUser struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &scimUser)

	// Duplicate returns 409 uniqueness.
	rec = doReq(t, h, http.MethodPost, "/scim/v2/Users", map[string]any{
		"userName": "sam@bannerman.example", "active": true,
	}, scimHdr)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"uniqueness"`) {
		t.Fatalf("SCIM duplicate got %d: %s", rec.Code, rec.Body.String())
	}

	// Filter query works.
	rec = doReq(t, h, http.MethodGet, `/scim/v2/Users?filter=`+url.QueryEscape(`userName eq "sam@bannerman.example"`), nil, scimHdr)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"totalResults":1`) {
		t.Fatalf("SCIM filter failed: %d %s", rec.Code, rec.Body.String())
	}

	// 4. Create role-mapped SCIM Group "OpenBooks Accountants" with Sam -> promotes Sam to accountant + tax-preparation!
	rec = doReq(t, h, http.MethodPost, "/scim/v2/Groups", map[string]any{
		"displayName": "OpenBooks Accountants",
		"members":     []map[string]string{{"value": scimUser.ID}},
	}, scimHdr)
	if rec.Code != http.StatusCreated {
		t.Fatalf("SCIM create group got %d: %s", rec.Code, rec.Body.String())
	}
	uAfter, err := svc.Users().GetUser(context.Background(), scimUser.ID)
	if err != nil || uAfter.Role != domain.RoleAccountant || uAfter.Pack != auth.PackTaxPreparation {
		t.Fatalf("SCIM group role mapping failed: %+v err=%v", uAfter, err)
	}

	// 5. Mint a browser session for Sam, then deactivate Sam via Entra-style SCIM PATCH ("False" string bool) -> session immediately revoked!
	samCookieSecret, _, err := svc.Users().CreateSession(context.Background(), scimUser.ID, "oidc", "test", "10.0.0.1", true)
	if err != nil {
		t.Fatalf("create sam session: %v", err)
	}
	samCookie := &http.Cookie{Name: auth.SessionCookieName, Value: samCookieSecret}

	rec = doReq(t, h, http.MethodPatch, "/scim/v2/Users/"+scimUser.ID, map[string]any{
		"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
		"Operations": []map[string]any{
			{"op": "Replace", "path": "active", "value": "False"},
		},
	}, scimHdr)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"active":false`) {
		t.Fatalf("SCIM PATCH deactivate failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, http.MethodGet, "/v1/whoami", nil, nil, samCookie)
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("deactivated SCIM user session still active: %d", rec.Code)
	}

	// 6. Trusted reverse-proxy headers: untrusted IP rejected, trusted CIDR authenticated & JIT provisioned.
	untrustedReq := httptest.NewRequest(http.MethodGet, "/v1/whoami", nil)
	untrustedReq.RemoteAddr = "203.0.113.5:12345"
	untrustedReq.Header.Set("Cf-Access-Authenticated-User-Email", "spoof@bannerman.example")
	untrustedRec := httptest.NewRecorder()
	h.ServeHTTP(untrustedRec, untrustedReq)
	if untrustedRec.Code != http.StatusUnauthorized {
		t.Fatalf("untrusted proxy IP should be rejected with 401, got %d", untrustedRec.Code)
	}

	trustedReq := httptest.NewRequest(http.MethodGet, "/v1/whoami", nil)
	trustedReq.RemoteAddr = "10.1.2.3:443"
	trustedReq.Header.Set("Cf-Access-Authenticated-User-Email", "proxy-viewer@bannerman.example")
	trustedReq.Header.Set("Cf-Access-Authenticated-User-Name", "Proxy Viewer")
	trustedRec := httptest.NewRecorder()
	h.ServeHTTP(trustedRec, trustedReq)
	if trustedRec.Code != http.StatusOK || !strings.Contains(trustedRec.Body.String(), `"auth_method":"proxy"`) || !strings.Contains(trustedRec.Body.String(), `"role":"read_only"`) {
		t.Fatalf("trusted proxy header auth failed: %d %s", trustedRec.Code, trustedRec.Body.String())
	}
}
