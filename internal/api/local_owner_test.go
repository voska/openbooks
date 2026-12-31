package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voska/openbooks/internal/api"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

const localHost = "127.0.0.1:8080"

func newLocalOwnerService(t *testing.T) *ledger.Service {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "local.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := ledger.New(db)
	if _, err := svc.CreateEntity(ctx, auth.LocalOwnerActor("test"), ledger.CreateEntityInput{
		Slug: "northwind", LegalName: "Northwind Advisory", EntityType: domain.EntityTypeSMLLC,
		TaxForm: domain.TaxFormScheduleC, DefaultBasis: domain.BasisAccrual,
	}); err != nil {
		t.Fatalf("create entity: %v", err)
	}
	return svc
}

func serveFrom(h http.Handler, method, path, host, peer, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host, req.RemoteAddr = host, peer
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const createIntruder = `{"slug":"intruder","legal_name":"Intruder LLC","entity_type":"smllc","tax_form":"schedule_c","default_basis":"accrual"}`

func TestLocalOwnerRejectsForeignRequests(t *testing.T) {
	const peer = "127.0.0.1:50000"
	tests := []struct {
		name, host, peer string
		headers          map[string]string
	}{
		{"rebound host", "books.example.com:8080", peer, nil},
		{"rebound host claiming same origin", "books.example.com:8080", peer, map[string]string{"Origin": "http://books.example.com:8080", "Sec-Fetch-Site": "same-origin"}},
		{"localhost lookalike", "localhost.example.com", peer, nil},
		{"unspecified host", "0.0.0.0:8080", peer, nil},
		{"empty host", "", peer, nil},
		{"port out of range", "127.0.0.1:65536", peer, nil},
		{"port zero", "localhost:0", peer, nil},
		{"port not numeric", "localhost:http", peer, nil},
		{"remote IPv4 peer", localHost, "192.0.2.10:50000", nil},
		{"remote IPv6 peer", localHost, "[2001:db8::1]:50000", nil},
		{"unknown peer", localHost, "", nil},
		{"foreign origin", localHost, peer, map[string]string{"Origin": "https://evil.example.net"}},
		{"opaque origin", localHost, peer, map[string]string{"Origin": "null"}},
		{"other local port", localHost, peer, map[string]string{"Origin": "http://127.0.0.1:5173"}},
		{"other local name", localHost, peer, map[string]string{"Origin": "http://localhost:8080"}},
		{"other scheme", localHost, peer, map[string]string{"Origin": "https://127.0.0.1:8080"}},
		{"cross-site without origin", localHost, peer, map[string]string{"Sec-Fetch-Site": "cross-site"}},
		{"same-site without origin", localHost, peer, map[string]string{"Sec-Fetch-Site": "same-site"}},
		{"foreign origin from an extension", localHost, peer, map[string]string{"Origin": "chrome-extension://abc", "Sec-Fetch-Site": "none"}},
	}
	requests := []struct{ method, path, body string }{
		{http.MethodGet, "/v1/entities", ""},
		{http.MethodPost, "/v1/entities", createIntruder},
		{http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_entities","arguments":{}}}`},
		{http.MethodPost, "/login/approve", ""},
		{http.MethodOptions, "/v1/entities", ""},
	}
	svc := newLocalOwnerService(t)
	// Direct construction bypasses the CLI check, so CORS must be inert here too.
	h := api.New(svc, api.Options{AllowLocalOwner: true, CORSOrigins: []string{"*", "https://evil.example.net"}}).Handler()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, rq := range requests {
				rec := serveFrom(h, rq.method, rq.path, tt.host, tt.peer, rq.body, tt.headers)
				if rec.Code != http.StatusForbidden {
					t.Errorf("%s %s = %d, want 403", rq.method, rq.path, rec.Code)
				}
				if strings.Contains(rec.Body.String(), "Northwind") {
					t.Errorf("%s %s leaked ledger data", rq.method, rq.path)
				}
				if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
					t.Errorf("%s %s Access-Control-Allow-Origin = %q, want none", rq.method, rq.path, got)
				}
			}
		})
	}
	entities, err := svc.ListEntities(context.Background(), auth.LocalOwnerActor("test"))
	if err != nil || len(entities) != 1 {
		t.Fatalf("denied requests changed the ledger: %d entities, err=%v", len(entities), err)
	}
}

func TestLocalOwnerAllowsLocalRequests(t *testing.T) {
	tests := []struct {
		name, host, peer string
		headers          map[string]string
	}{
		{"CLI over IPv4", localHost, "127.0.0.1:50000", nil},
		{"CLI over IPv6", "[::1]:8080", "[::1]:50000", nil},
		{"localhost", "localhost:8080", "127.0.0.1:50000", nil},
		{"localhost any case", "LOCALHOST:8080", "[::1]:50000", nil},
		{"default port", "localhost", "127.0.0.1:50000", nil},
		{"IPv6 default port", "[::1]", "[::1]:50000", nil},
		{"typed address", localHost, "127.0.0.1:50000", map[string]string{"Sec-Fetch-Site": "none"}},
		{"embedded UI", localHost, "127.0.0.1:50000", map[string]string{"Origin": "http://127.0.0.1:8080", "Sec-Fetch-Site": "same-origin"}},
		{"embedded UI in an older browser", "localhost:8080", "127.0.0.1:50000", map[string]string{"Origin": "http://localhost:8080"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := api.New(newLocalOwnerService(t), api.Options{AllowLocalOwner: true}).Handler()
			rec := serveFrom(h, http.MethodGet, "/v1/entities", tt.host, tt.peer, "", tt.headers)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Northwind Advisory") {
				t.Errorf("read = %d: %s", rec.Code, rec.Body)
			}
			rec = serveFrom(h, http.MethodPost, "/v1/entities", tt.host, tt.peer, createIntruder, tt.headers)
			if rec.Code != http.StatusCreated {
				t.Errorf("write = %d: %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestCORSUnchangedWithoutLocalOwner(t *testing.T) {
	svc := newLocalOwnerService(t)
	tok, err := svc.Tokens().Issue(context.Background(), auth.LocalOwnerActor("test"), auth.IssueTokenInput{
		Label: "hosted-ui", Role: domain.RoleOwner, Pack: auth.PackAll,
	})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	h := api.New(svc, api.Options{CORSOrigins: []string{"*"}}).Handler()
	headers := map[string]string{"Origin": "https://app.example.com"}
	rec := serveFrom(h, http.MethodGet, "/v1/entities", "books.example.com", "192.0.2.10:50000", "", headers)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("without a token = %d, want 401", rec.Code)
	}
	headers["Authorization"] = "Bearer " + tok.Secret
	rec = serveFrom(h, http.MethodGet, "/v1/entities", "books.example.com", "192.0.2.10:50000", "", headers)
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("with a token = %d, allow-origin %q; want 200 and *", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
	}
}
