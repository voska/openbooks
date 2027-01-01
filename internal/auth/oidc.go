package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/voska/openbooks/internal/domain"
)

// OIDCConfig configures standard OpenID Connect Authorization Code + PKCE SSO.
type OIDCConfig struct {
	Issuer         string
	ClientID       string
	ClientSecret   string
	DisplayName    string
	PublicURL      string
	AllowedDomains []string
	DefaultRole    domain.Role
	Scopes         []string
	// HTTPClient is optional (used in unit tests to talk to an httptest IdP).
	HTTPClient *http.Client
}

// Enabled reports whether OIDC SSO is configured.
func (c OIDCConfig) Enabled() bool {
	return strings.TrimSpace(c.Issuer) != "" && strings.TrimSpace(c.ClientID) != ""
}

// ProviderLabel returns the human button label (e.g. "Google", "Microsoft", or "SSO").
func (c OIDCConfig) ProviderLabel() string {
	if strings.TrimSpace(c.DisplayName) != "" {
		return strings.TrimSpace(c.DisplayName)
	}
	lower := strings.ToLower(c.Issuer)
	switch {
	case strings.Contains(lower, "accounts.google.com"):
		return "Google"
	case strings.Contains(lower, "login.microsoftonline.com"):
		return "Microsoft"
	case strings.Contains(lower, "okta.com"):
		return "Okta"
	default:
		return "SSO"
	}
}

// OIDCClaims captures the verified identity attributes returned by the IdP.
type OIDCClaims struct {
	Issuer        string
	Subject       string
	Email         string
	EmailVerified bool
	DisplayName   string
}

// OIDCFlowState is stored in an HMAC-signed, HttpOnly, SameSite=Lax transient cookie during login.
type OIDCFlowState struct {
	State        string `json:"s"`
	Nonce        string `json:"n"`
	CodeVerifier string `json:"v"`
	Next         string `json:"next,omitempty"`
	InviteToken  string `json:"inv,omitempty"`
	IssuedAt     int64  `json:"iat"`
}

// OIDCAuthenticator performs OIDC discovery, PKCE auth URL generation, token exchange, and ID token verification.
type OIDCAuthenticator struct {
	cfg        OIDCConfig
	cookieKey  []byte
	mu         sync.Mutex
	provider   *oidc.Provider
	verifier   *oidc.IDTokenVerifier
	oauth2Conf oauth2.Config
}

// NewOIDCAuthenticator creates an OIDCAuthenticator with lazy discovery and an ephemeral HMAC key for flow cookies.
func NewOIDCAuthenticator(cfg OIDCConfig) (*OIDCAuthenticator, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate oidc flow key: %w", err)
	}
	if !cfg.DefaultRole.Valid() {
		cfg.DefaultRole = domain.RoleReadOnly
	}
	return &OIDCAuthenticator{
		cfg:       cfg,
		cookieKey: key,
	}, nil
}

// Config returns the active OIDC configuration.
func (a *OIDCAuthenticator) Config() OIDCConfig { return a.cfg }

func (a *OIDCAuthenticator) ensureDiscovered(ctx context.Context, redirectURL string) (*oidc.IDTokenVerifier, oauth2.Config, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.provider == nil {
		discCtx := ctx
		if a.cfg.HTTPClient != nil {
			discCtx = oidc.ClientContext(ctx, a.cfg.HTTPClient)
		}
		prov, err := oidc.NewProvider(discCtx, strings.TrimRight(strings.TrimSpace(a.cfg.Issuer), "/"))
		if err != nil {
			return nil, oauth2.Config{}, fmt.Errorf("oidc discovery (%s): %w", a.cfg.Issuer, err)
		}
		scopes := a.cfg.Scopes
		if len(scopes) == 0 {
			scopes = []string{oidc.ScopeOpenID, "email", "profile"}
		}
		a.provider = prov
		a.verifier = prov.Verifier(&oidc.Config{ClientID: strings.TrimSpace(a.cfg.ClientID)})
		a.oauth2Conf = oauth2.Config{
			ClientID:     strings.TrimSpace(a.cfg.ClientID),
			ClientSecret: strings.TrimSpace(a.cfg.ClientSecret),
			Endpoint:     prov.Endpoint(),
			Scopes:       scopes,
		}
	}

	conf := a.oauth2Conf
	conf.RedirectURL = redirectURL
	return a.verifier, conf, nil
}

// BeginFlow constructs the IdP authorization URL with PKCE S256 + state + nonce and encodes a signed flow cookie.
func (a *OIDCAuthenticator) BeginFlow(ctx context.Context, redirectURL, nextPath, inviteToken, prompt string) (authURL string, cookieVal string, err error) {
	_, conf, err := a.ensureDiscovered(ctx, redirectURL)
	if err != nil {
		return "", "", err
	}

	state, err := randomURLToken(24)
	if err != nil {
		return "", "", err
	}
	nonce, err := randomURLToken(24)
	if err != nil {
		return "", "", err
	}
	codeVerifier := oauth2.GenerateVerifier()

	flow := OIDCFlowState{
		State:        state,
		Nonce:        nonce,
		CodeVerifier: codeVerifier,
		Next:         SanitizeNextPath(nextPath),
		InviteToken:  strings.TrimSpace(inviteToken),
		IssuedAt:     time.Now().UTC().Unix(),
	}
	signed, err := a.signFlowState(flow)
	if err != nil {
		return "", "", err
	}

	opts := []oauth2.AuthCodeOption{
		oauth2.S256ChallengeOption(codeVerifier),
		oidc.Nonce(nonce),
	}
	if strings.EqualFold(strings.TrimSpace(prompt), "select_account") {
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "select_account"))
	}
	u := conf.AuthCodeURL(state, opts...)
	return u, signed, nil
}

// CompleteFlow verifies state, exchanges the authorization code with PKCE, and validates the ID token signature & nonce.
func (a *OIDCAuthenticator) CompleteFlow(ctx context.Context, redirectURL, signedCookie, gotState, code string) (OIDCClaims, OIDCFlowState, error) {
	flow, err := a.verifyFlowState(signedCookie)
	if err != nil {
		return OIDCClaims{}, OIDCFlowState{}, err
	}
	if time.Since(time.Unix(flow.IssuedAt, 0)) > time.Duration(OIDCFlowCookieMaxAge)*time.Second {
		return OIDCClaims{}, OIDCFlowState{}, errors.New("SSO login timed out; please try again")
	}
	if flow.State == "" || !hmac.Equal([]byte(flow.State), []byte(strings.TrimSpace(gotState))) {
		return OIDCClaims{}, OIDCFlowState{}, errors.New("SSO state verification failed")
	}
	if strings.TrimSpace(code) == "" {
		return OIDCClaims{}, OIDCFlowState{}, errors.New("missing authorization code")
	}

	verifier, conf, err := a.ensureDiscovered(ctx, redirectURL)
	if err != nil {
		return OIDCClaims{}, OIDCFlowState{}, err
	}
	exCtx := ctx
	if a.cfg.HTTPClient != nil {
		exCtx = context.WithValue(ctx, oauth2.HTTPClient, a.cfg.HTTPClient)
	}
	tok, err := conf.Exchange(exCtx, code, oauth2.VerifierOption(flow.CodeVerifier))
	if err != nil {
		return OIDCClaims{}, OIDCFlowState{}, fmt.Errorf("exchange authorization code: %w", err)
	}
	rawIDToken, ok := tok.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return OIDCClaims{}, OIDCFlowState{}, errors.New("SSO provider did not return an id_token")
	}
	idToken, err := verifier.Verify(exCtx, rawIDToken)
	if err != nil {
		return OIDCClaims{}, OIDCFlowState{}, fmt.Errorf("verify id_token: %w", err)
	}
	if !hmac.Equal([]byte(idToken.Nonce), []byte(flow.Nonce)) {
		return OIDCClaims{}, OIDCFlowState{}, errors.New("SSO nonce mismatch")
	}

	var raw struct {
		Email         string `json:"email"`
		EmailVerified *bool  `json:"email_verified"`
		Name          string `json:"name"`
		GivenName     string `json:"given_name"`
		FamilyName    string `json:"family_name"`
	}
	if err := idToken.Claims(&raw); err != nil {
		return OIDCClaims{}, OIDCFlowState{}, fmt.Errorf("decode id_token claims: %w", err)
	}

	verified := true
	if raw.EmailVerified != nil {
		verified = *raw.EmailVerified
	}
	name := strings.TrimSpace(raw.Name)
	if name == "" {
		name = strings.TrimSpace(strings.TrimSpace(raw.GivenName) + " " + strings.TrimSpace(raw.FamilyName))
	}

	return OIDCClaims{
		Issuer:        idToken.Issuer,
		Subject:       idToken.Subject,
		Email:         raw.Email,
		EmailVerified: verified,
		DisplayName:   name,
	}, flow, nil
}

func (a *OIDCAuthenticator) signFlowState(flow OIDCFlowState) (string, error) {
	payload, err := json.Marshal(flow)
	if err != nil {
		return "", fmt.Errorf("marshal oidc flow state: %w", err)
	}
	encPayload := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, a.cookieKey)
	_, _ = mac.Write([]byte(encPayload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return encPayload + "." + sig, nil
}

func (a *OIDCAuthenticator) verifyFlowState(cookieVal string) (OIDCFlowState, error) {
	encPayload, encSig, ok := strings.Cut(strings.TrimSpace(cookieVal), ".")
	if !ok || encPayload == "" || encSig == "" {
		return OIDCFlowState{}, errors.New("missing or malformed SSO state cookie")
	}
	mac := hmac.New(sha256.New, a.cookieKey)
	_, _ = mac.Write([]byte(encPayload))
	wantSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(wantSig), []byte(encSig)) {
		return OIDCFlowState{}, errors.New("invalid SSO state cookie signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encPayload)
	if err != nil {
		return OIDCFlowState{}, errors.New("corrupted SSO state cookie")
	}
	var flow OIDCFlowState
	if err := json.Unmarshal(raw, &flow); err != nil {
		return OIDCFlowState{}, errors.New("invalid SSO state payload")
	}
	return flow, nil
}

// SanitizeNextPath ensures post-login redirect paths stay strictly relative to this origin (prevents open redirects).
func SanitizeNextPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") || strings.Contains(trimmed, "\\") {
		return "/"
	}
	if u, err := url.Parse(trimmed); err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return trimmed
}

func randomURLToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
