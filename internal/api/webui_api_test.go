package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/voska/openbooks/internal/api"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/blobs"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

func TestSection7WebUIAPIGapsAndSPAEmbedding(t *testing.T) {
	ts, svc, ownerToken := setupTestServer(t)

	// 1. SPA embedding: / and /e/... serve HTML, unknown /v1/* returns JSON 404, /login stays CLI HTML.
	status, raw := doJSON(t, ts, http.MethodGet, "/", "", nil, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), "<!doctype html>") {
		t.Fatalf("GET / expected SPA html 200, got %d: %s", status, raw)
	}
	status, raw = doJSON(t, ts, http.MethodGet, "/e/northwind/queue", "", nil, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), "<!doctype html>") {
		t.Fatalf("GET /e/northwind/queue expected SPA fallback 200, got %d: %s", status, raw)
	}
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/does-not-exist", "", nil, nil)
	if status != http.StatusNotFound || !strings.Contains(string(raw), `"status":404`) {
		t.Fatalf("GET /v1/does-not-exist expected JSON 404, got %d: %s", status, raw)
	}
	status, raw = doJSON(t, ts, http.MethodGet, "/login?code=TEST-1234", "", nil, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), "Authorize OpenBooks CLI") {
		t.Fatalf("GET /login expected CLI approval HTML, got %d: %s", status, raw)
	}

	// 2. whoami returns effective permissions for owner and restricted pack tokens.
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/whoami", ownerToken, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("whoami owner got %d: %s", status, raw)
	}
	var whoOwner struct {
		ID          string            `json:"id"`
		Role        domain.Role       `json:"role"`
		Permissions []auth.Permission `json:"permissions"`
	}
	if err := json.Unmarshal(raw, &whoOwner); err != nil {
		t.Fatalf("decode whoami: %v", err)
	}
	if !slices.Contains(whoOwner.Permissions, auth.PermEntryPost) || !slices.Contains(whoOwner.Permissions, auth.PermPeriodReopen) {
		t.Fatalf("owner permissions missing expected capabilities: %v", whoOwner.Permissions)
	}

	status, raw = doJSON(t, ts, http.MethodPost, "/v1/tokens", ownerToken, nil, auth.IssueTokenInput{
		Label: "readonly-test",
		Role:  domain.RoleOwner,
		Pack:  auth.PackReportingOnly,
	})
	if status != http.StatusCreated {
		t.Fatalf("issue reporting-only token got %d: %s", status, raw)
	}
	var roTok auth.IssuedToken
	_ = json.Unmarshal(raw, &roTok)

	status, raw = doJSON(t, ts, http.MethodGet, "/v1/whoami", roTok.Secret, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("whoami reporting-only got %d: %s", status, raw)
	}
	var whoRO struct {
		Permissions []auth.Permission `json:"permissions"`
	}
	_ = json.Unmarshal(raw, &whoRO)
	if slices.Contains(whoRO.Permissions, auth.PermEntryPost) {
		t.Fatalf("reporting-only pack should not include entry:post: %v", whoRO.Permissions)
	}
	if !slices.Contains(whoRO.Permissions, auth.PermReportRead) {
		t.Fatalf("reporting-only pack should include report:read: %v", whoRO.Permissions)
	}

	// Setup entity + two sources (Checking 1000 & Credit Card 2100).
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities", ownerToken, nil, ledger.CreateEntityInput{
		Slug:             "northwind",
		LegalName:        "Northwind Advisory, LLC",
		EntityType:       domain.EntityTypeSMLLC,
		TaxForm:          domain.TaxFormScheduleC,
		DefaultBasis:     domain.BasisCash,
		SeedDefaultChart: true,
	})
	if status != http.StatusCreated {
		t.Fatalf("create northwind got %d: %s", status, raw)
	}

	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/northwind/sources", ownerToken, nil, ledger.CreateSourceInput{
		Name:              "checking",
		Adapter:           "mercury",
		LedgerAccountCode: "1000",
	})
	if status != http.StatusCreated {
		t.Fatalf("create checking source got %d: %s", status, raw)
	}
	var chkSrc ledger.Source
	_ = json.Unmarshal(raw, &chkSrc)

	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/northwind/sources", ownerToken, nil, ledger.CreateSourceInput{
		Name:              "card",
		Adapter:           "mercury",
		LedgerAccountCode: "2100",
	})
	if status != http.StatusCreated {
		t.Fatalf("create card source got %d: %s", status, raw)
	}
	var cardSrc ledger.Source
	_ = json.Unmarshal(raw, &cardSrc)

	// Ingest staged items: 3 AWS, 1 card payment outflow on checking, 1 pending hold, 1 card payment inflow on card.
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/northwind/sources/"+chkSrc.ID+"/ingest", ownerToken, nil, map[string]any{
		"records": []ledger.IngestRecord{
			{ExternalID: "aws-1", TransactionDate: "2026-12-01", AmountMinor: -12000, Currency: "USD", CounterpartyName: "Amazon Web Services", Memo: "AWS Dec"},
			{ExternalID: "aws-2", TransactionDate: "2026-11-01", AmountMinor: -11500, Currency: "USD", CounterpartyName: "Amazon Web Services", Memo: "AWS Nov"},
			{ExternalID: "aws-3", TransactionDate: "2026-10-01", AmountMinor: -11000, Currency: "USD", CounterpartyName: "Amazon Web Services", Memo: "AWS Oct"},
			{ExternalID: "cc-pay-out", TransactionDate: "2026-12-05", AmountMinor: -240000, Currency: "USD", CounterpartyName: "Mercury IO Autopay", Memo: "Card payment"},
			{ExternalID: "hold-1", IsPending: true, TransactionDate: "2026-12-10", AmountMinor: -4500, Currency: "USD", CounterpartyName: "Delta Air Lines", Memo: "Pending"},
		},
	})
	if status != http.StatusOK {
		t.Fatalf("ingest checking got %d: %s", status, raw)
	}
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/northwind/sources/"+cardSrc.ID+"/ingest", ownerToken, nil, map[string]any{
		"records": []ledger.IngestRecord{
			{ExternalID: "cc-pay-in", TransactionDate: "2026-12-06", AmountMinor: 240000, Currency: "USD", CounterpartyName: "Payment Thank You", Memo: "Autopay received"},
		},
	})
	if status != http.StatusOK {
		t.Fatalf("ingest card got %d: %s", status, raw)
	}

	// 3. Staged summary: counts, counterparty groups (largest first), and cross-source card payment pair.
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/entities/northwind/staged-transactions/summary", ownerToken, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("staged summary got %d: %s", status, raw)
	}
	var sum ledger.StagedSummary
	if err := json.Unmarshal(raw, &sum); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if sum.Counts.Unmatched != 5 || sum.Counts.Pending != 1 || sum.Counts.Total != 6 {
		t.Fatalf("unexpected staged counts: %+v", sum.Counts)
	}
	if len(sum.Groups) < 1 || sum.Groups[0].CounterpartyName != "Amazon Web Services" || sum.Groups[0].Count != 3 {
		t.Fatalf("expected AWS as largest group (3), got %+v", sum.Groups)
	}
	if len(sum.TransferPairs) != 1 || sum.TransferPairs[0].Amount.AmountMinor != 240000 {
		t.Fatalf("expected 1 cross-source transfer pair of 240000, got %+v", sum.TransferPairs)
	}
	// Verify transfer pairs are excluded from group postable_count!
	for _, g := range sum.Groups {
		if g.CounterpartyName == "Mercury IO Autopay" {
			if g.TransferPairCount != 1 || g.PostableCount != 0 {
				t.Fatalf("expected transfer pair excluded from postable_count, got %+v", g)
			}
		}
	}

	// 4. Staged pagination (limit=2 with cursor) returns all 5 unmatched rows cleanly.
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/entities/northwind/staged-transactions?status=unmatched&limit=2", ownerToken, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("staged page 1 got %d: %s", status, raw)
	}
	var p1 ledger.StagedListPage
	_ = json.Unmarshal(raw, &p1)
	if p1.Total != 5 || len(p1.StagedTransactions) != 2 || p1.NextCursor == "" {
		t.Fatalf("unexpected page 1: total=%d len=%d cursor=%q", p1.Total, len(p1.StagedTransactions), p1.NextCursor)
	}
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/entities/northwind/staged-transactions?status=unmatched&limit=2&cursor="+url.QueryEscape(p1.NextCursor), ownerToken, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("staged page 2 got %d: %s", status, raw)
	}
	var p2 ledger.StagedListPage
	_ = json.Unmarshal(raw, &p2)
	if len(p2.StagedTransactions) != 2 || p2.StagedTransactions[0].ID == p1.StagedTransactions[0].ID {
		t.Fatalf("unexpected page 2: %+v", p2)
	}

	// 5. Card payment workflow + hardened MatchStagedTransaction validation.
	pair := sum.TransferPairs[0]
	// Post checking outflow against Credit Card 2100.
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/northwind/staged-transactions/"+pair.OutflowStagedID+"/post", ownerToken, nil, map[string]string{
		"target_account_code": "2100",
	})
	if status != http.StatusCreated {
		t.Fatalf("post transfer outflow got %d: %s", status, raw)
	}
	var transferEntry ledger.JournalEntry
	_ = json.Unmarshal(raw, &transferEntry)

	// Matching an already-posted row must fail (422).
	status, _ = doJSON(t, ts, http.MethodPost, "/v1/entities/northwind/staged-transactions/"+pair.OutflowStagedID+"/match", ownerToken, nil, map[string]string{
		"entry_id": transferEntry.ID,
	})
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 matching already-posted row, got %d", status)
	}

	// Matching an unrelated AWS row to the $2,400 transfer entry must fail (422 match_mismatch).
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/entities/northwind/staged-transactions?status=unmatched&counterparty="+url.QueryEscape("Amazon Web Services"), ownerToken, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list aws staged got %d: %s", status, raw)
	}
	var awsPage ledger.StagedListPage
	_ = json.Unmarshal(raw, &awsPage)
	if len(awsPage.StagedTransactions) != 3 {
		t.Fatalf("expected 3 AWS rows, got %d", len(awsPage.StagedTransactions))
	}
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/northwind/staged-transactions/"+awsPage.StagedTransactions[0].ID+"/match", ownerToken, nil, map[string]string{
		"entry_id": transferEntry.ID,
	})
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for mismatched amount/account match, got %d: %s", status, raw)
	}

	// Matching the paired card inflow row to the $2,400 transfer entry succeeds!
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/northwind/staged-transactions/"+pair.InflowStagedID+"/match", ownerToken, nil, map[string]string{
		"entry_id": transferEntry.ID,
	})
	if status != http.StatusOK {
		t.Fatalf("expected 200 matching paired card transfer, got %d: %s", status, raw)
	}

	// 6. Bulk post the 3 AWS rows + one bad ID (partial result without aborting valid rows).
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/northwind/staged-transactions/bulk-post", ownerToken, nil, ledger.BulkPostStagedInput{
		Items: []ledger.BulkPostStagedItem{
			{StagedID: awsPage.StagedTransactions[0].ID, TargetAccountCode: "6100"},
			{StagedID: awsPage.StagedTransactions[1].ID, TargetAccountCode: "6100"},
			{StagedID: "nonexistent-id", TargetAccountCode: "6100"},
			{StagedID: awsPage.StagedTransactions[2].ID, TargetAccountCode: "6100"},
		},
	})
	if status != http.StatusOK {
		t.Fatalf("bulk-post got %d: %s", status, raw)
	}
	var bulkRes ledger.BulkPostStagedResult
	_ = json.Unmarshal(raw, &bulkRes)
	if bulkRes.PostedCount != 3 || bulkRes.FailedCount != 1 || len(bulkRes.Results) != 4 {
		t.Fatalf("unexpected bulk-post result: %+v", bulkRes)
	}

	// 7. Reversing a posted entry returns its linked staged row back to unmatched, and reposting succeeds!
	firstAWSEntryID := bulkRes.Results[0].Entry.ID
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/northwind/entries/"+firstAWSEntryID+"/reverse", ownerToken, nil, map[string]string{
		"reason": "wrong category",
	})
	if status != http.StatusCreated {
		t.Fatalf("reverse entry got %d: %s", status, raw)
	}

	// Repost the reopened AWS staged row to a different account (6200) -> succeeds with fresh idempotency key!
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/northwind/staged-transactions/"+awsPage.StagedTransactions[0].ID+"/post", ownerToken, nil, map[string]string{
		"target_account_code": "6200",
	})
	if status != http.StatusCreated {
		t.Fatalf("repost reversed staged row got %d: %s", status, raw)
	}

	// 8. Entries search (q) + cursor pagination + total.
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/entities/northwind/entries?q=AWS&limit=2", ownerToken, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("search entries got %d: %s", status, raw)
	}
	var ep1 ledger.EntryListPage
	_ = json.Unmarshal(raw, &ep1)
	if ep1.Total < 4 || len(ep1.Entries) != 2 || ep1.NextCursor == "" {
		t.Fatalf("unexpected search entries page 1: total=%d len=%d cursor=%q", ep1.Total, len(ep1.Entries), ep1.NextCursor)
	}
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/entities/northwind/entries?q=AWS&limit=2&cursor="+url.QueryEscape(ep1.NextCursor), ownerToken, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("search entries page 2 got %d: %s", status, raw)
	}
	var ep2 ledger.EntryListPage
	_ = json.Unmarshal(raw, &ep2)
	if len(ep2.Entries) == 0 || ep2.Entries[0].ID == ep1.Entries[0].ID {
		t.Fatalf("unexpected search entries page 2: %+v", ep2)
	}

	// 9. General ledger rows include line_id.
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/entities/northwind/reports/general-ledger?account=1000", ownerToken, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("general ledger got %d: %s", status, raw)
	}
	var glResp struct {
		Rows []ledger.GeneralLedgerRow `json:"rows"`
	}
	_ = json.Unmarshal(raw, &glResp)
	if len(glResp.Rows) == 0 || glResp.Rows[0].LineID == "" {
		t.Fatalf("expected non-empty line_id on general ledger rows, got %+v", glResp.Rows)
	}

	// 10. Tamper audit chain by appending an event with a forged row_hash -> GET /v1/verify returns HTTP 200 with healthy:false and checks array!
	var maxSeq int64
	var headHash string
	if err := svc.DB().SQL.QueryRowContext(context.Background(), `SELECT seq, row_hash FROM audit_events ORDER BY seq DESC LIMIT 1`).Scan(&maxSeq, &headHash); err != nil {
		t.Fatalf("read audit head: %v", err)
	}
	if _, err := svc.DB().SQL.ExecContext(context.Background(),
		`INSERT INTO audit_events (seq, id, entity_id, actor_id, actor_role, action, resource_type, resource_id, prev_hash, row_hash, created_at)
		 VALUES (?, 'forged_ev', NULL, 'attacker', 'owner', 'forged', 'test', '1', ?, 'tampered_hash', '2026-12-30T00:00:00Z')`,
		maxSeq+1, headHash,
	); err != nil {
		t.Fatalf("insert forged audit event: %v", err)
	}
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/verify", ownerToken, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("tampered /v1/verify expected HTTP 200 with healthy:false, got %d: %s", status, raw)
	}
	var badVerify ledger.VerifyReport
	if err := json.Unmarshal(raw, &badVerify); err != nil {
		t.Fatalf("decode bad verify report: %v", err)
	}
	if badVerify.Healthy || len(badVerify.Checks) < 3 || badVerify.Checks[0].Status != "fail" {
		t.Fatalf("expected unhealthy verify report with failing audit_hash_chain check, got %+v", badVerify)
	}
}

func TestPocketBaseStyleFlexibleUIAndCORS(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "flex.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := ledger.New(db)

	// 1. --no-ui disables the SPA while preserving /healthz and /v1/* JSON 404s.
	noUISrv := httptest.NewServer(api.New(svc, api.Options{Version: "test", NoUI: true}).Handler())
	t.Cleanup(noUISrv.Close)

	status, raw := doJSON(t, noUISrv, http.MethodGet, "/", "", nil, nil)
	if status != http.StatusNotFound || !strings.Contains(string(raw), "ui_disabled") {
		t.Fatalf("--no-ui GET / expected 404 ui_disabled, got %d: %s", status, raw)
	}
	status, _ = doJSON(t, noUISrv, http.MethodGet, "/healthz", "", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("--no-ui GET /healthz expected 200, got %d", status)
	}

	// 2. --ui-dir serves an external static SPA directory (PocketBase pb_public pattern).
	uiDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(uiDir, "assets"), 0o750); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("<!doctype html><html><head><title>Custom Skin</title></head><body>Custom SPA</body></html>"), 0o600); err != nil {
		t.Fatalf("write custom index.html: %v", err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "assets", "app.js"), []byte("console.log('custom');"), 0o600); err != nil {
		t.Fatalf("write custom asset: %v", err)
	}

	dirSrv := httptest.NewServer(api.New(svc, api.Options{Version: "test", UIDir: uiDir}).Handler())
	t.Cleanup(dirSrv.Close)

	status, raw = doJSON(t, dirSrv, http.MethodGet, "/e/acme/overview", "", nil, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), "Custom SPA") {
		t.Fatalf("--ui-dir SPA fallback expected Custom SPA, got %d: %s", status, raw)
	}
	resp, err := http.Get(dirSrv.URL + "/assets/app.js")
	if err != nil {
		t.Fatalf("GET custom asset: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("--ui-dir asset expected 200 immutable, got %d cache=%q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	status, raw = doJSON(t, dirSrv, http.MethodGet, "/v1/missing", "", nil, nil)
	if status != http.StatusNotFound || !strings.Contains(string(raw), `"status":404`) {
		t.Fatalf("--ui-dir unknown /v1/* must still return JSON 404, got %d: %s", status, raw)
	}

	// 3. --ui-css serves /custom.css live and links it into index.html.
	cssPath := filepath.Join(t.TempDir(), "skin.css")
	if err := os.WriteFile(cssPath, []byte(":root { --rail: #1a1b26; }\n"), 0o600); err != nil {
		t.Fatalf("write skin.css: %v", err)
	}
	cssSrv := httptest.NewServer(api.New(svc, api.Options{
		Version:     "test",
		UICSS:       cssPath,
		CORSOrigins: []string{"https://app.example.com, http://localhost:5173"},
	}).Handler())
	t.Cleanup(cssSrv.Close)

	status, raw = doJSON(t, cssSrv, http.MethodGet, "/", "", nil, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `<link rel="stylesheet" href="/custom.css" />`) {
		t.Fatalf("--ui-css expected injected link tag in index.html, got %d", status)
	}
	cssResp, err := http.Get(cssSrv.URL + "/custom.css")
	if err != nil {
		t.Fatalf("GET /custom.css: %v", err)
	}
	defer func() { _ = cssResp.Body.Close() }()
	if cssResp.StatusCode != http.StatusOK || !strings.Contains(cssResp.Header.Get("Content-Type"), "text/css") {
		t.Fatalf("GET /custom.css expected 200 text/css, got %d ct=%q", cssResp.StatusCode, cssResp.Header.Get("Content-Type"))
	}

	// 4. --cors-origin allows configured origins + preflight OPTIONS and rejects unconfigured origins.
	req, err := http.NewRequestWithContext(ctx, http.MethodOptions, cssSrv.URL+"/v1/entities", nil)
	if err != nil {
		t.Fatalf("new preflight req: %v", err)
	}
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	preResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("preflight req: %v", err)
	}
	_ = preResp.Body.Close()
	if preResp.StatusCode != http.StatusNoContent || preResp.Header.Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Fatalf("CORS preflight expected 204 + allow origin, got %d acao=%q", preResp.StatusCode, preResp.Header.Get("Access-Control-Allow-Origin"))
	}
	if !strings.Contains(preResp.Header.Get("Access-Control-Expose-Headers"), "Content-Disposition") {
		t.Fatalf("CORS expected Content-Disposition exposed, got %q", preResp.Header.Get("Access-Control-Expose-Headers"))
	}

	badReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, cssSrv.URL+"/healthz", nil)
	badReq.Header.Set("Origin", "https://evil.example.net")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("bad origin req: %v", err)
	}
	_ = badResp.Body.Close()
	if badResp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed origin must not get Access-Control-Allow-Origin, got %q", badResp.Header.Get("Access-Control-Allow-Origin"))
	}
}

func TestV3StatementParseAndDocumentGetEndpoints(t *testing.T) {
	ts, _, ownerToken := setupTestServer(t)

	status, raw := doJSON(t, ts, http.MethodPost, "/v1/entities", ownerToken, nil, ledger.CreateEntityInput{
		Slug:             "ledger-v3",
		LegalName:        "Ledger v3 Co",
		EntityType:       domain.EntityTypeSMLLC,
		TaxForm:          domain.TaxFormScheduleC,
		DefaultBasis:     domain.BasisAccrual,
		SeedDefaultChart: true,
	})
	if status != http.StatusCreated {
		t.Fatalf("create entity: %d %s", status, raw)
	}

	// 1. POST /v1/entities/{entity}/statements/parse returns normalized IngestRecords.
	csvBody := "Date,Description,Amount\n2026-12-01,AWS Cloud,-125.50\n2026-12-02,Stripe Payout,2400.00\n"
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/ledger-v3/statements/parse", ownerToken, nil, map[string]any{
		"filename": "december.csv",
		"content":  csvBody,
	})
	if status != http.StatusOK {
		t.Fatalf("parse statement got %d: %s", status, raw)
	}
	var parsed struct {
		Records []ledger.IngestRecord `json:"records"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Records) != 2 {
		t.Fatalf("expected 2 parsed records, err=%v got=%+v", err, parsed)
	}
	if parsed.Records[0].AmountMinor != -12550 || parsed.Records[1].AmountMinor != 240000 {
		t.Fatalf("unexpected parsed amounts: %+v", parsed.Records)
	}

	// 2. GET /v1/entities/{entity}/documents/{id} returns full document with line items.
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/ledger-v3/counterparties", ownerToken, nil, ledger.CreateCounterpartyInput{
		Code:       "acme",
		Name:       "Acme Corp",
		IsCustomer: true,
	})
	if status != http.StatusCreated {
		t.Fatalf("create counterparty: %d %s", status, raw)
	}

	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/ledger-v3/documents", ownerToken, nil, ledger.CreateDocumentInput{
		DocType:          "invoice",
		DocNumber:        "INV-100",
		CounterpartyCode: "acme",
		IssueDate:        "2026-12-05",
		Lines: []ledger.CreateDocumentLineInput{
			{AccountCode: "4000", Description: "Advisory sprint", Amount: "3500.00"},
		},
	})
	if status != http.StatusCreated {
		t.Fatalf("create invoice: %d %s", status, raw)
	}
	var created ledger.Document
	_ = json.Unmarshal(raw, &created)

	status, raw = doJSON(t, ts, http.MethodGet, "/v1/entities/ledger-v3/documents/"+created.ID, ownerToken, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("get document got %d: %s", status, raw)
	}
	var fetched ledger.Document
	if err := json.Unmarshal(raw, &fetched); err != nil || len(fetched.Lines) != 1 || fetched.Lines[0].AccountCode != "4000" {
		t.Fatalf("expected document with 1 line on account 4000, err=%v got=%+v", err, fetched)
	}
}

func TestV41AttachmentsLinksUTF8HeadersAndScheduleMetrics(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "v41.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	blobStore, err := blobs.NewLocalStore(filepath.Join(t.TempDir(), "blobs"), 0)
	if err != nil {
		t.Fatalf("blob store: %v", err)
	}
	svc := ledger.New(db, ledger.WithBlobStore(blobStore))
	tok, err := svc.Tokens().Issue(ctx, auth.LocalOwnerActor("bootstrap"), auth.IssueTokenInput{
		Label: "owner-v41",
		Role:  domain.RoleOwner,
		Pack:  auth.PackAll,
	})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	srv := api.New(svc, api.Options{Version: "test-v41"})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	status, raw := doJSON(t, ts, http.MethodPost, "/v1/entities", tok.Secret, nil, ledger.CreateEntityInput{
		Slug:             "v41-co",
		LegalName:        "V41 Co LLC",
		EntityType:       domain.EntityTypeSMLLC,
		TaxForm:          domain.TaxFormScheduleC,
		DefaultBasis:     domain.BasisAccrual,
		SeedDefaultChart: true,
	})
	if status != http.StatusCreated {
		t.Fatalf("create entity: %d %s", status, raw)
	}

	// 1. UTF-8'' encoded X-Filename and X-Extracted-Text with curly quotes, middle dot, and newline.
	wantNote := "Café · “Q4”\nTotal $42.00"
	wantName := "café-receipt-q4.txt"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/v1/entities/v41-co/attachments", strings.NewReader("receipt body"))
	if err != nil {
		t.Fatalf("new upload req: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+tok.Secret)
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("X-Filename", "UTF-8''"+url.PathEscape(wantName))
	req.Header.Set("X-Extracted-Text", "UTF-8''"+url.PathEscape(wantNote))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload attachment: %v", err)
	}
	var uploaded ledger.Attachment
	if err := json.NewDecoder(resp.Body).Decode(&uploaded); err != nil {
		t.Fatalf("decode uploaded attachment: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload expected 201, got %d", resp.StatusCode)
	}
	if uploaded.OriginalFilename != wantName {
		t.Fatalf("filename mismatch: got %q want %q", uploaded.OriginalFilename, wantName)
	}
	if uploaded.ExtractedText == nil || *uploaded.ExtractedText != wantNote {
		t.Fatalf("extracted_text mismatch: got %v want %q", uploaded.ExtractedText, wantNote)
	}

	content := serveFrom(srv.Handler(), http.MethodGet, "/v1/entities/v41-co/attachments/"+uploaded.ID+"/content",
		localHost, "127.0.0.1:50000", "", map[string]string{"Authorization": "Bearer " + tok.Secret})
	if content.Code != http.StatusOK || content.Body.String() != "receipt body" {
		t.Fatalf("download attachment: %d %s", content.Code, content.Body)
	}
	if got := content.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("attachment X-Content-Type-Options = %q, want nosniff", got)
	}

	// 2. Link attachment and confirm GET /attachments list populates Links in batch.
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/v41-co/attachments/"+uploaded.ID+"/links", tok.Secret, nil, map[string]string{
		"target_type": "counterparty",
		"target_id":   "cp-demo-1",
	})
	if status != http.StatusCreated {
		t.Fatalf("link attachment: %d %s", status, raw)
	}

	status, raw = doJSON(t, ts, http.MethodGet, "/v1/entities/v41-co/attachments", tok.Secret, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list attachments: %d %s", status, raw)
	}
	var listResp struct {
		Attachments []ledger.Attachment `json:"attachments"`
	}
	if err := json.Unmarshal(raw, &listResp); err != nil || len(listResp.Attachments) != 1 {
		t.Fatalf("expected 1 attachment, err=%v got=%+v", err, listResp)
	}
	if len(listResp.Attachments[0].Links) != 1 || listResp.Attachments[0].Links[0].TargetID != "cp-demo-1" {
		t.Fatalf("ListAttachments must populate Links, got %+v", listResp.Attachments[0].Links)
	}

	// 3. Schedule returns server-computed next_period_amount (including penny-exact final remainder) and due_periods.
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/v41-co/schedules", tok.Secret, nil, ledger.CreateScheduleInput{
		Name:              "Prepaid $100 over 3 months",
		ScheduleKind:      "prepaid",
		DebitAccountCode:  "6100",
		CreditAccountCode: "1200",
		TotalAmount:       "100.00",
		TotalPeriods:      3,
		StartDate:         "2026-10-01",
	})
	if status != http.StatusCreated {
		t.Fatalf("create schedule: %d %s", status, raw)
	}
	var sc ledger.Schedule
	_ = json.Unmarshal(raw, &sc)
	if sc.NextPeriodAmount == nil || sc.NextPeriodAmount.AmountMinor != 3333 {
		t.Fatalf("expected period 1 next_period_amount=3333, got %+v", sc.NextPeriodAmount)
	}
	// Run 2 periods -> period 3 must report 3334 (penny-exact remainder)!
	for _, run := range []struct{ pk, rd string }{{"2026-10", "2026-10-31"}, {"2026-11", "2026-11-30"}} {
		status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/v41-co/schedules/"+sc.ID+"/run", tok.Secret, nil, map[string]string{
			"period_key": run.pk,
			"run_date":   run.rd,
		})
		if status != http.StatusCreated {
			t.Fatalf("run schedule %s: %d %s", run.pk, status, raw)
		}
	}
	status, raw = doJSON(t, ts, http.MethodGet, "/v1/entities/v41-co/schedules", tok.Secret, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list schedules: %d %s", status, raw)
	}
	var schedList struct {
		Schedules []ledger.Schedule `json:"schedules"`
	}
	_ = json.Unmarshal(raw, &schedList)
	if len(schedList.Schedules) != 1 || schedList.Schedules[0].NextPeriodAmount == nil || schedList.Schedules[0].NextPeriodAmount.AmountMinor != 3334 {
		t.Fatalf("expected final period next_period_amount=3334, got %+v", schedList.Schedules)
	}
	if schedList.Schedules[0].DuePeriods < 1 {
		t.Fatalf("expected due_periods >= 1 for 2026-10 schedule with 2/3 completed, got %d", schedList.Schedules[0].DuePeriods)
	}

	// 4. Monthly P&L returns deterministic monthly series with period-close boundary and ties exactly to P&L.
	amtRev := int64(500000) // $5,000.00
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/v41-co/entries", tok.Secret, nil, ledger.PostEntryInput{
		EntryDate:   "2026-10-15",
		Description: "October consulting",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1000", Direction: domain.DirectionDebit, AmountMinor: &amtRev},
			{AccountCode: "4000", Direction: domain.DirectionCredit, AmountMinor: &amtRev},
		},
	})
	if status != http.StatusCreated {
		t.Fatalf("post Oct entry: %d %s", status, raw)
	}
	status, raw = doJSON(t, ts, http.MethodPost, "/v1/entities/v41-co/period-locks", tok.Secret, nil, map[string]string{
		"through_date": "2026-10-31",
		"mode":         "soft_close",
		"reason":       "Oct close",
	})
	if status != http.StatusCreated {
		t.Fatalf("lock Oct: %d %s", status, raw)
	}

	status, raw = doJSON(t, ts, http.MethodGet, "/v1/entities/v41-co/reports/pnl/monthly?from=2026-10-01&to=2026-12-31&basis=accrual", tok.Secret, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("monthly pnl got %d: %s", status, raw)
	}
	var mRep ledger.MonthlyProfitReport
	if err := json.Unmarshal(raw, &mRep); err != nil {
		t.Fatalf("decode monthly pnl: %v", err)
	}
	if len(mRep.Months) != 3 {
		t.Fatalf("expected 3 months, got %d", len(mRep.Months))
	}
	if !mRep.Months[0].Closed || mRep.Months[1].Closed || mRep.Months[2].Closed {
		t.Fatalf("expected only Oct closed, got %+v", mRep.Months)
	}
	if mRep.TotalRevenue.AmountMinor != 500000 || mRep.Months[0].Revenue.AmountMinor != 500000 {
		t.Fatalf("unexpected monthly revenue totals: %+v", mRep)
	}
	if mRep.ClosedThroughDate == nil || *mRep.ClosedThroughDate != "2026-10-31" {
		t.Fatalf("expected closed_through_date 2026-10-31, got %v", mRep.ClosedThroughDate)
	}
}
