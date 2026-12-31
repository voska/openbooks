package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/voska/openbooks/internal/api"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

func setupTestServer(t *testing.T) (*httptest.Server, *ledger.Service, string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	svc := ledger.New(db)
	ownerTok, err := svc.Tokens().Issue(ctx, auth.LocalOwnerActor("bootstrap"), auth.IssueTokenInput{
		Label: "owner-test",
		Role:  domain.RoleOwner,
		Pack:  auth.PackAll,
	})
	if err != nil {
		t.Fatalf("issue owner token: %v", err)
	}

	srv := api.New(svc, api.Options{Version: "test-1.0.0"})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, svc, ownerTok.Secret
}

func doJSON(t *testing.T, ts *httptest.Server, method, path, token string, headers map[string]string, body any) (int, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, ts.URL+path, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, raw
}

func TestBrowserLoginHeaders(t *testing.T) {
	ts, _, ownerToken := setupTestServer(t)
	status, raw := doJSON(t, ts, http.MethodPost, "/v1/auth/login-sessions", "", nil, struct{}{})
	var session struct {
		Code string `json:"user_code"`
	}
	if status != http.StatusCreated || json.Unmarshal(raw, &session) != nil || session.Code == "" {
		t.Fatalf("create login session failed (HTTP %d)", status)
	}

	check := func(resp *http.Response) {
		t.Helper()
		path := resp.Request.URL.Path
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s got %d want 200", path, resp.StatusCode)
		}
		const policy = "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
		if got := resp.Header.Get("Content-Security-Policy"); got != policy {
			t.Errorf("%s Content-Security-Policy = %q, want %q", path, got, policy)
		}
		if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s X-Content-Type-Options = %q, want nosniff", path, got)
		}
	}
	resp, err := ts.Client().Get(ts.URL + "/login?code=" + session.Code)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	check(resp)

	resp, err = ts.Client().PostForm(ts.URL+"/login/approve", url.Values{"code": {session.Code}, "token": {ownerToken}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	check(resp)
}

func TestScopedOwnerCannotManageTokensOrApproveLogin(t *testing.T) {
	ts, _, ownerToken := setupTestServer(t)
	input := auth.IssueTokenInput{
		Label: "scoped-owner", Role: domain.RoleOwner, Pack: auth.PackAll,
		EntityScope: []string{"example-holdings"},
	}
	status, raw := doJSON(t, ts, http.MethodPost, "/v1/tokens", ownerToken, nil, input)
	var scoped auth.IssuedToken
	if status != http.StatusCreated || json.Unmarshal(raw, &scoped) != nil || scoped.Secret == "" {
		t.Fatalf("issue scoped owner failed (HTTP %d)", status)
	}

	status, raw = doJSON(t, ts, http.MethodPost, "/v1/auth/login-sessions", "", nil, struct{}{})
	var session struct {
		ID   string `json:"session_id"`
		Code string `json:"user_code"`
	}
	if status != http.StatusCreated || json.Unmarshal(raw, &session) != nil || session.ID == "" || session.Code == "" {
		t.Fatalf("create login session failed (HTTP %d)", status)
	}

	input.EntityScope = nil
	approve := "/v1/auth/login-sessions/" + session.ID + "/approve"
	revoke := "/v1/tokens/" + scoped.ID + "/revoke"
	for _, req := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/v1/tokens", input},
		{http.MethodGet, "/v1/tokens", nil},
		{http.MethodPost, approve, struct{}{}},
		{http.MethodPost, revoke, nil},
	} {
		status, _ := doJSON(t, ts, req.method, req.path, scoped.Secret, nil, req.body)
		if status != http.StatusForbidden {
			t.Errorf("scoped %s %s got %d want 403", req.method, req.path, status)
		}
	}

	resp, err := ts.Client().PostForm(ts.URL+"/login/approve", url.Values{"code": {session.Code}, "token": {scoped.Secret}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("scoped browser approval got %d want 403", resp.StatusCode)
	}

	status, raw = doJSON(t, ts, http.MethodGet, "/v1/tokens", ownerToken, nil, nil)
	var list struct {
		Tokens []auth.TokenRecord `json:"tokens"`
	}
	if status != http.StatusOK || json.Unmarshal(raw, &list) != nil || len(list.Tokens) != 2 {
		t.Fatalf("expected only the two original tokens (HTTP %d, count %d)", status, len(list.Tokens))
	}
	for _, token := range list.Tokens {
		if token.RevokedAt != nil {
			t.Error("scoped owner revoked a token")
		}
	}
}

func TestOpenAPIAndEndToEndWorkflow(t *testing.T) {
	ts, _, ownerToken := setupTestServer(t)

	// 1. Public healthz & OpenAPI 3.1 schema work without auth.
	status, raw := doJSON(t, ts, http.MethodGet, "/healthz", "", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("healthz got %d: %s", status, raw)
	}

	status, raw = doJSON(t, ts, http.MethodGet, "/v1/openapi.json", "", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("openapi.json got %d: %s", status, raw)
	}
	var spec map[string]any
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("invalid openapi json: %v", err)
	}
	if spec["openapi"] != "3.1.0" {
		t.Fatalf("expected OpenAPI 3.1.0, got %v", spec["openapi"])
	}

	// 2. Unauthenticated protected route returns 401.
	status, _ = doJSON(t, ts, http.MethodGet, "/v1/entities", "", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /v1/entities got %d want 401", status)
	}

	// 3. Create Example Holdings + Example Services subsidiary with seeded CoA.
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities", ownerToken, nil, ledger.CreateEntityInput{
		Slug:             "example-holdings",
		LegalName:        "Example Holdings, Inc.",
		EntityType:       domain.EntityTypeCCorp,
		TaxForm:          domain.TaxForm1120,
		DefaultBasis:     domain.BasisAccrual,
		SeedDefaultChart: true,
	})
	if status != http.StatusCreated {
		t.Fatalf("create example-holdings got %d: %s", status, raw)
	}

	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities", ownerToken, nil, ledger.CreateEntityInput{
		Slug:             "example-services",
		LegalName:        "Example Services LLC",
		EntityType:       domain.EntityTypeSMLLC,
		TaxForm:          domain.TaxFormDisregardedSub,
		ParentSlug:       "example-holdings",
		DefaultBasis:     domain.BasisAccrual,
		SeedDefaultChart: true,
	})
	if status != http.StatusCreated {
		t.Fatalf("create example-services got %d: %s", status, raw)
	}

	// 4. Post entry with Idempotency-Key header: retry replays same ID; different payload returns 409.
	entryPayload := ledger.PostEntryInput{
		EntryDate:   "2026-12-10",
		Description: "Client retainer",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1000", Direction: domain.DirectionDebit, Amount: "2500.00"},
			{AccountCode: "4000", Direction: domain.DirectionCredit, Amount: "2500.00"},
		},
	}
	idemHeader := map[string]string{"Idempotency-Key": "retainer-2026-12-10"}
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/entries", ownerToken, idemHeader, entryPayload)
	if status != http.StatusCreated {
		t.Fatalf("post entry got %d: %s", status, raw)
	}
	var firstEntry ledger.JournalEntry
	if err := json.Unmarshal(raw, &firstEntry); err != nil {
		t.Fatalf("decode entry: %v", err)
	}

	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/entries", ownerToken, idemHeader, entryPayload)
	if status != http.StatusCreated {
		t.Fatalf("idempotent replay got %d: %s", status, raw)
	}
	var replayed ledger.JournalEntry
	_ = json.Unmarshal(raw, &replayed)
	if replayed.ID != firstEntry.ID {
		t.Fatalf("idempotent replay created new ID %s != %s", replayed.ID, firstEntry.ID)
	}

	conflictPayload := entryPayload
	conflictPayload.Description = "Different payload with same key"
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/entries", ownerToken, idemHeader, conflictPayload)
	if status != http.StatusConflict {
		t.Fatalf("idempotency conflict got %d want 409: %s", status, raw)
	}

	// 5. Issue scoped agent_proposer token & CPA tax-preparation token.
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/tokens", ownerToken, nil, auth.IssueTokenInput{
		Label:       "ai-bookkeeper",
		Role:        domain.RoleAgentProposer,
		Pack:        auth.PackAll,
		EntityScope: []string{"example-holdings"},
	})
	if status != http.StatusCreated {
		t.Fatalf("issue agent token got %d: %s", status, raw)
	}
	var agentTok auth.IssuedToken
	_ = json.Unmarshal(raw, &agentTok)

	// Agent cannot post directly (403) and cannot access example-services (403).
	status, _ = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/entries", agentTok.Secret, nil, entryPayload)
	if status != http.StatusForbidden {
		t.Fatalf("agent direct post got %d want 403", status)
	}
	status, _ = doJSON(t, ts, http.MethodGet, "/v1/entities/example-services/accounts", agentTok.Secret, nil, nil)
	if status != http.StatusForbidden {
		t.Fatalf("agent out-of-scope entity got %d want 403", status)
	}

	// Agent creates a proposal; owner approves agent's proposal cleanly.
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/proposals", agentTok.Secret, nil, ledger.PostEntryInput{
		EntryDate:   "2026-12-12",
		Description: "Cloud hosting invoice",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "6100", Direction: domain.DirectionDebit, Amount: "120.00"},
			{AccountCode: "1000", Direction: domain.DirectionCredit, Amount: "120.00"},
		},
	})
	if status != http.StatusCreated {
		t.Fatalf("agent create proposal got %d: %s", status, raw)
	}
	var prop ledger.Proposal
	_ = json.Unmarshal(raw, &prop)

	// Agent cannot approve its own proposal (403).
	status, _ = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/proposals/"+prop.ID+"/approve", agentTok.Secret, nil, map[string]string{"note": "self"})
	if status != http.StatusForbidden {
		t.Fatalf("agent approve got %d want 403", status)
	}

	// Owner approves agent's proposal -> 200 and posts entry.
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/proposals/"+prop.ID+"/approve", ownerToken, nil, map[string]string{"note": "looks good"})
	if status != http.StatusOK {
		t.Fatalf("owner approve got %d: %s", status, raw)
	}

	// Owner proposes & attempts self-approval -> 403 (strict no-self-approval even for owners!).
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/proposals", ownerToken, nil, ledger.PostEntryInput{
		EntryDate:   "2026-12-13",
		Description: "Owner self-proposed entry",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "6100", Direction: domain.DirectionDebit, Amount: "50.00"},
			{AccountCode: "1000", Direction: domain.DirectionCredit, Amount: "50.00"},
		},
	})
	if status != http.StatusCreated {
		t.Fatalf("owner propose got %d: %s", status, raw)
	}
	var ownerProp ledger.Proposal
	_ = json.Unmarshal(raw, &ownerProp)
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/proposals/"+ownerProp.ID+"/approve", ownerToken, nil, map[string]string{})
	if status != http.StatusForbidden {
		t.Fatalf("owner self-approval got %d want 403: %s", status, raw)
	}

	// 6. CPA tax-preparation pack: blocked from regular entries (403), allowed to post AJE inside soft_close!
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/tokens", ownerToken, nil, auth.IssueTokenInput{
		Label:       "cpa-example",
		Role:        domain.RoleAccountant,
		Pack:        auth.PackTaxPreparation,
		EntityScope: []string{"example-holdings"},
	})
	if status != http.StatusCreated {
		t.Fatalf("issue CPA token got %d: %s", status, raw)
	}
	var cpaTok auth.IssuedToken
	_ = json.Unmarshal(raw, &cpaTok)

	// Soft-close through 2026-12-31.
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/period-locks", ownerToken, nil, map[string]any{
		"through_date": "2026-12-31",
		"mode":         "soft_close",
		"reason":       "Year-end close for CPA",
	})
	if status != http.StatusCreated {
		t.Fatalf("lock period got %d: %s", status, raw)
	}

	// Regular entry in soft_close rejected (422).
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/entries", ownerToken, nil, ledger.PostEntryInput{
		EntryDate:   "2026-12-20",
		Description: "Late regular entry",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "6100", Direction: domain.DirectionDebit, Amount: "10.00"},
			{AccountCode: "1000", Direction: domain.DirectionCredit, Amount: "10.00"},
		},
	})
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("regular entry in soft_close got %d want 422: %s", status, raw)
	}

	// CPA AJE inside soft_close succeeds!
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/example-holdings/entries", cpaTok.Secret, nil, ledger.PostEntryInput{
		EntryDate:   "2026-12-31",
		IsAdjusting: true,
		Description: "Year-end depreciation AJE",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "6800", Direction: domain.DirectionDebit, Amount: "500.00"},
			{AccountCode: "1590", Direction: domain.DirectionCredit, Amount: "500.00"},
		},
	})
	if status != http.StatusCreated {
		t.Fatalf("CPA AJE in soft_close got %d: %s", status, raw)
	}

	// 7. Verify ledger integrity over HTTP.
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/verify", cpaTok.Secret, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("verify got %d: %s", status, raw)
	}
	var verifyRep ledger.VerifyReport
	if err := json.Unmarshal(raw, &verifyRep); err != nil {
		t.Fatalf("decode verify report: %v", err)
	}
	if !verifyRep.Healthy || verifyRep.AuditRows < 5 {
		t.Fatalf("unexpected verify report: %+v", verifyRep)
	}
}
