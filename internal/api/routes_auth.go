package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

const loginSessionTTL = 10 * time.Minute

func (s *Server) registerCLILoginRoutes() {
	type createSessionReq struct {
		Body struct {
			Label string `json:"label,omitempty" doc:"Friendly device/CLI label"`
		}
	}
	type createSessionResp struct {
		Body struct {
			SessionID  string `json:"session_id"`
			UserCode   string `json:"user_code"`
			PollSecret string `json:"poll_secret"`
			VerifyPath string `json:"verify_path"`
			ExpiresAt  string `json:"expires_at"`
		}
	}

	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-login-session",
		Method:        http.MethodPost,
		Path:          "/v1/auth/login-sessions",
		DefaultStatus: http.StatusCreated,
		Summary:       "Start a short-lived browser/device CLI login session (`books login`)",
		Tags:          []string{"Auth"},
	}, func(ctx context.Context, in *createSessionReq) (*createSessionResp, error) {
		sessionID := domain.NewID().String()
		userCode, err := randomUserCode()
		if err != nil {
			return nil, mapError(err)
		}
		pollSecret, err := randomHexToken(24)
		if err != nil {
			return nil, mapError(err)
		}
		pollHash := sha256Hex(pollSecret)
		label := strings.TrimSpace(in.Body.Label)
		if label == "" {
			label = "cli-login"
		}
		now := time.Now().UTC()
		expires := now.Add(loginSessionTTL)

		q := s.svc.DB().Rebind(`INSERT INTO cli_login_sessions
			(id, user_code, poll_secret_hash, status, label, expires_at, created_at)
			VALUES (?, ?, ?, 'pending', ?, ?, ?)`)
		if _, err := s.svc.DB().SQL.ExecContext(ctx, q,
			sessionID, userCode, pollHash, label, expires.Format(time.RFC3339), now.Format(time.RFC3339),
		); err != nil {
			return nil, mapError(fmt.Errorf("create login session: %w", err))
		}

		resp := &createSessionResp{}
		resp.Body.SessionID = sessionID
		resp.Body.UserCode = userCode
		resp.Body.PollSecret = pollSecret
		resp.Body.VerifyPath = "/login?code=" + userCode
		resp.Body.ExpiresAt = expires.Format(time.RFC3339)
		return resp, nil
	})

	type pollSessionReq struct {
		ID         string `path:"id"`
		PollSecret string `query:"poll_secret" required:"true"`
	}
	type pollSessionResp struct {
		Body struct {
			Status string `json:"status"` // pending | approved | expired
			Token  string `json:"token,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "poll-login-session",
		Method:      http.MethodGet,
		Path:        "/v1/auth/login-sessions/{id}",
		Summary:     "Poll a pending CLI login session (delivers the issued bearer token exactly once)",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *pollSessionReq) (*pollSessionResp, error) {
		var (
			pollHash  string
			status    string
			tokenText sql.NullString
			expiresAt string
		)
		q := s.svc.DB().Rebind(`SELECT poll_secret_hash, status, token_plaintext, expires_at FROM cli_login_sessions WHERE id = ?`)
		err := s.svc.DB().SQL.QueryRowContext(ctx, q, in.ID).Scan(&pollHash, &status, &tokenText, &expiresAt)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, mapError(errfmt.New(errfmt.ExitNotFound, "session_not_found", "login session not found", "", nil))
		}
		if err != nil {
			return nil, mapError(err)
		}
		providedHash := sha256Hex(strings.TrimSpace(in.PollSecret))
		if subtle.ConstantTimeCompare([]byte(pollHash), []byte(providedHash)) != 1 {
			return nil, mapError(errfmt.New(errfmt.ExitForbidden, "invalid_poll_secret", "invalid poll_secret", "", nil))
		}

		if exp, pErr := time.Parse(time.RFC3339, expiresAt); pErr == nil && time.Now().UTC().After(exp) {
			_, _ = s.svc.DB().SQL.ExecContext(ctx, s.svc.DB().Rebind(`UPDATE cli_login_sessions SET status = 'expired', token_plaintext = NULL WHERE id = ?`), in.ID)
			resp := &pollSessionResp{}
			resp.Body.Status = "expired"
			return resp, nil
		}

		resp := &pollSessionResp{}
		if status == "approved" && tokenText.Valid && tokenText.String != "" {
			// One-time delivery: immediately clear plaintext token and mark consumed.
			_, _ = s.svc.DB().SQL.ExecContext(ctx, s.svc.DB().Rebind(`UPDATE cli_login_sessions SET status = 'consumed', token_plaintext = NULL WHERE id = ?`), in.ID)
			resp.Body.Status = "approved"
			resp.Body.Token = tokenText.String
			return resp, nil
		}
		if status == "consumed" {
			resp.Body.Status = "expired"
			return resp, nil
		}
		resp.Body.Status = status
		return resp, nil
	})

	type approveSessionReq struct {
		ID   string `path:"id" doc:"Session ULID or 8-char user_code (ABCD-1234)"`
		Body struct {
			Role        domain.Role   `json:"role,omitempty" doc:"Role for issued CLI token (default: owner)"`
			Pack        auth.PackName `json:"pack,omitempty" doc:"API capability pack (default: all)"`
			EntityScope []string      `json:"entity_scope,omitempty"`
		}
	}
	type approveSessionResp struct {
		Body struct {
			Approved bool   `json:"approved"`
			UserCode string `json:"user_code"`
			TokenID  string `json:"token_id"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "approve-login-session",
		Method:      http.MethodPost,
		Path:        "/v1/auth/login-sessions/{id}/approve",
		Summary:     "Approve a pending CLI login session and mint a scoped bearer token for it",
		Tags:        []string{"Auth"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *approveSessionReq) (*approveSessionResp, error) {
		actor := actorFromCtx(ctx)
		userCode, tokID, err := s.approveLoginSession(ctx, actor, in.ID, in.Body.Role, in.Body.Pack, in.Body.EntityScope)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &approveSessionResp{}
		resp.Body.Approved = true
		resp.Body.UserCode = userCode
		resp.Body.TokenID = tokID
		return resp, nil
	})

	// Clean self-contained HTML browser approval flow for `books login <server-url>`.
	setLoginHeaders := func(h http.Header) {
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	}
	s.mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		setLoginHeaders(w.Header())
		code := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code")))
		authInputHTML := `<label>Admin / Owner Bearer Token<input name="token" type="password" required placeholder="obk_live_..." autocomplete="off"></label>`
		if actor, status, _, _ := s.resolveRequestActor(r); status == http.StatusOK && actor.Authorize(auth.PermTokenManage, "") == nil {
			authInputHTML = `<p class="hint">Signed in as <strong>` + html.EscapeString(actor.Label) + `</strong> — click Approve below to authorize this CLI.</p>`
		} else if s.opts.AllowLocalOwner {
			authInputHTML = `<p class="hint">Local owner mode is active — click Approve below to authorize this CLI.</p>`
		}
		_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Authorize OpenBooks CLI</title>
<style>
body{font-family:system-ui,-apple-system,sans-serif;max-width:440px;margin:4rem auto;padding:0 1.25rem;color:#111;background:#fafafa}
.card{background:#fff;border:1px solid #e5e7eb;border-radius:12px;padding:1.75rem;box-shadow:0 2px 8px rgba(0,0,0,.04)}
h1{font-size:1.25rem;margin:0 0 .5rem}p{color:#4b5563;font-size:.92rem;line-height:1.45}
label{display:block;font-size:.85rem;font-weight:600;margin-top:1rem}
input{display:block;width:100%%;box-sizing:border-box;margin-top:.35rem;padding:.6rem .75rem;border:1px solid #d1d5db;border-radius:8px;font-size:.95rem;font-family:ui-monospace,monospace}
button{margin-top:1.25rem;width:100%%;padding:.7rem;border:0;border-radius:8px;background:#111827;color:#fff;font-size:.95rem;font-weight:600;cursor:pointer}
button:hover{background:#1f2937}.hint{background:#f3f4f6;padding:.6rem .75rem;border-radius:8px;font-size:.85rem}
</style></head><body><div class="card">
<h1>Authorize OpenBooks CLI</h1>
<p>Confirm the code shown in your terminal to sign in.</p>
<form method="POST" action="/login/approve">
<label>Device Code<input name="code" value="%s" required placeholder="ABCD-1234"></label>
%s
<button type="submit">Approve CLI Login</button>
</form></div></body></html>`, html.EscapeString(code), authInputHTML)
	})

	s.mux.HandleFunc("POST /login/approve", func(w http.ResponseWriter, r *http.Request) {
		setLoginHeaders(w.Header())
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form submission", http.StatusBadRequest)
			return
		}
		code := strings.ToUpper(strings.TrimSpace(r.FormValue("code")))
		var actor auth.Actor
		if tok := strings.TrimSpace(r.FormValue("token")); tok != "" {
			resolved, err := s.svc.Tokens().Resolve(r.Context(), tok)
			if err != nil {
				http.Error(w, "invalid bearer token", http.StatusUnauthorized)
				return
			}
			actor = resolved
		} else if resolved, status, _, _ := s.resolveRequestActor(r); status == http.StatusOK {
			actor = resolved
		} else if s.opts.AllowLocalOwner {
			actor = auth.LocalOwnerActor("local-browser")
		} else {
			http.Error(w, "admin sign-in or bearer token required", http.StatusUnauthorized)
			return
		}
		if _, _, err := s.approveLoginSession(r.Context(), actor, code, domain.RoleOwner, auth.PackAll, nil); err != nil {
			status := http.StatusUnprocessableEntity
			if errfmt.CodeOf(err) == errfmt.ExitForbidden {
				status = http.StatusForbidden
			}
			http.Error(w, err.Error(), status)
			return
		}
		_, _ = fmt.Fprint(w, `<!doctype html><html><body style="font-family:system-ui;max-width:440px;margin:4rem auto;text-align:center"><h2>CLI Authorized</h2><p>You can close this tab and return to your terminal.</p></body></html>`)
	})
}

func (s *Server) approveLoginSession(ctx context.Context, actor auth.Actor, idOrCode string, role domain.Role, pack auth.PackName, scope []string) (string, string, error) {
	if err := actor.Authorize(auth.PermTokenManage, ""); err != nil {
		return "", "", err
	}
	var (
		sessionID string
		userCode  string
		status    string
		label     string
		expiresAt string
	)
	q := s.svc.DB().Rebind(`SELECT id, user_code, status, label, expires_at FROM cli_login_sessions WHERE id = ? OR user_code = ?`)
	err := s.svc.DB().SQL.QueryRowContext(ctx, q, strings.TrimSpace(idOrCode), strings.ToUpper(strings.TrimSpace(idOrCode))).Scan(&sessionID, &userCode, &status, &label, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", errfmt.New(errfmt.ExitNotFound, "session_not_found", "login session not found", "", nil)
	}
	if err != nil {
		return "", "", fmt.Errorf("lookup login session: %w", err)
	}
	if status != "pending" {
		return "", "", errfmt.New(errfmt.ExitInvariantViolation, "session_not_pending", fmt.Sprintf("login session is already %s", status), "", nil)
	}
	if exp, pErr := time.Parse(time.RFC3339, expiresAt); pErr == nil && time.Now().UTC().After(exp) {
		_, _ = s.svc.DB().SQL.ExecContext(ctx, s.svc.DB().Rebind(`UPDATE cli_login_sessions SET status = 'expired' WHERE id = ?`), sessionID)
		return "", "", errfmt.New(errfmt.ExitInvariantViolation, "session_expired", "login session has expired; run `books login` again", "", nil)
	}

	if role == "" {
		role = domain.RoleOwner
	}
	if pack == "" {
		pack = auth.PackAll
	}
	issued, err := s.svc.Tokens().Issue(ctx, actor, auth.IssueTokenInput{
		Label:       label,
		Role:        role,
		Pack:        pack,
		EntityScope: scope,
	})
	if err != nil {
		return "", "", err
	}

	upd := s.svc.DB().Rebind(`UPDATE cli_login_sessions SET status = 'approved', token_plaintext = ?, actor_id = ? WHERE id = ? AND status = 'pending'`)
	if _, err := s.svc.DB().SQL.ExecContext(ctx, upd, issued.Secret, actor.ID, sessionID); err != nil {
		return "", "", fmt.Errorf("approve login session: %w", err)
	}
	return userCode, issued.ID, nil
}

func randomUserCode() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate user code: %w", err)
	}
	var b strings.Builder
	for i, v := range raw {
		if i == 4 {
			b.WriteByte('-')
		}
		b.WriteByte(alphabet[int(v)%len(alphabet)])
	}
	return b.String(), nil
}

func randomHexToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
