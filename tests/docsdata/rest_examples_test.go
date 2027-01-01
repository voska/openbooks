package docsdata_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voska/openbooks/internal/api"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/blobs"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

func TestDocsRESTExamplesExecuteCleanly(t *testing.T) {
	ctx := context.Background()
	dataDir := filepath.Join("..", "..", "site", "data")

	rawOpenAPI, err := os.ReadFile(filepath.Join(dataDir, "openapi.json"))
	if err != nil {
		t.Fatalf("read openapi.json: %v", err)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			RequestBody *struct {
				Content map[string]any `json:"content"`
			} `json:"requestBody"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(rawOpenAPI, &spec); err != nil {
		t.Fatalf("unmarshal openapi.json: %v", err)
	}

	rawExamples, err := os.ReadFile(filepath.Join(dataDir, "rest-examples.json"))
	if err != nil {
		t.Fatalf("read rest-examples.json: %v", err)
	}
	var examples map[string]json.RawMessage
	if err := json.Unmarshal(rawExamples, &examples); err != nil {
		t.Fatalf("unmarshal rest-examples.json: %v", err)
	}

	// 1. Assert 100% coverage of all JSON-body operations in openapi.json (and zero orphans).
	expectedJSONOps := make(map[string]string)
	for path, methods := range spec.Paths {
		for method, op := range methods {
			if op.RequestBody == nil {
				continue
			}
			if _, ok := op.RequestBody.Content["application/json"]; ok {
				expectedJSONOps[op.OperationID] = strings.ToUpper(method) + " " + path
			}
		}
	}
	for opID, route := range expectedJSONOps {
		if _, ok := examples[opID]; !ok {
			t.Errorf("missing REST example payload in site/data/rest-examples.json for %s (%s)", opID, route)
		}
	}
	for opID := range examples {
		if _, ok := expectedJSONOps[opID]; !ok {
			t.Errorf("unused REST example payload %q in site/data/rest-examples.json", opID)
		}
	}
	if t.Failed() {
		return
	}

	// 2. Boot a real OpenBooks HTTP server with SQLite, local BlobStore, and AES-256-GCM cipher.
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "rest-examples.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	blobStore, err := blobs.NewLocalStore(filepath.Join(t.TempDir(), "blobs"), 10<<20)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	cipher, err := auth.NewFieldCipher(key)
	if err != nil {
		t.Fatalf("NewFieldCipher: %v", err)
	}

	svc := ledger.New(db, ledger.WithBlobStore(blobStore), ledger.WithFieldCipher(cipher))
	ownerActor := auth.LocalOwnerActor("docs-test")

	ownerTok, err := svc.Tokens().Issue(ctx, ownerActor, auth.IssueTokenInput{
		Label: "docs-owner",
		Role:  domain.RoleOwner,
		Pack:  auth.PackAll,
	})
	if err != nil {
		t.Fatalf("create owner token: %v", err)
	}
	agentTok, err := svc.Tokens().Issue(ctx, ownerActor, auth.IssueTokenInput{
		Label: "docs-agent",
		Role:  domain.RoleAgentProposer,
		Pack:  auth.PackAll,
	})
	if err != nil {
		t.Fatalf("create agent token: %v", err)
	}

	// Seed baseline entities & fixtures that documented endpoints reference.
	for _, ent := range []ledger.CreateEntityInput{
		{Slug: "northwind", LegalName: "Northwind Advisory, LLC", EntityType: domain.EntityTypeSMLLC, FunctionalCurrency: "USD", SeedDefaultChart: true},
		{Slug: "northwind-labs", LegalName: "Northwind Labs, LLC", EntityType: domain.EntityTypeSMLLC, FunctionalCurrency: "USD", SeedDefaultChart: true},
	} {
		if _, err := svc.CreateEntity(ctx, ownerActor, ent); err != nil {
			t.Fatalf("seed entity %s: %v", ent.Slug, err)
		}
	}
	if _, err := svc.CreateDimension(ctx, ownerActor, "northwind", "class", "Class"); err != nil {
		t.Fatalf("seed dimension class: %v", err)
	}
	if _, err := svc.CreateCounterparty(ctx, ownerActor, "northwind", ledger.CreateCounterpartyInput{
		Code:       "beacon-labs",
		Name:       "Beacon Labs Inc.",
		IsCustomer: true,
		Email:      "ap@beacon.example",
	}); err != nil {
		t.Fatalf("seed counterparty beacon-labs: %v", err)
	}
	// Seed a EUR foreign-currency bank account 1020 + balance so run-fx-revaluation executes cleanly.
	if _, err := svc.CreateAccount(ctx, ownerActor, "northwind", ledger.CreateAccountInput{
		Code:        "1020",
		Name:        "EUR Operating Account",
		AccountType: domain.AccountAsset,
		SubType:     "bank",
		Currency:    "EUR",
	}); err != nil {
		t.Fatalf("seed EUR account 1020: %v", err)
	}
	fxRate := int64(1_050_000_000)
	eurAmt := int64(100000) // 1000.00 EUR -> 1050.00 USD
	usdAmt := int64(105000)
	if _, err := svc.PostEntry(ctx, ownerActor, "northwind", ledger.PostEntryInput{
		EntryDate:   "2026-12-01",
		Description: "Seed EUR balance on 1020",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1020", Direction: domain.DirectionDebit, Currency: "EUR", AmountMinor: &eurAmt, FXRateNanos: &fxRate, FXSource: "manual"},
			{AccountCode: "3100", Direction: domain.DirectionCredit, Currency: "USD", AmountMinor: &usdAmt},
		},
	}); err != nil {
		t.Fatalf("seed EUR entry: %v", err)
	}

	handler := api.New(svc, api.Options{
		Version:       "0.2.0",
		PublicURL:     "https://books.northwind.example",
		BootstrapCode: "OBK-SETUP-DOCS-1234",
	}).Handler()

	testedOps := make(map[string]bool)

	callRaw := func(t *testing.T, opID, method, path, token string, body []byte, headers map[string]string) (int, map[string]any) {
		t.Helper()
		if opID != "" {
			testedOps[opID] = true
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if len(body) > 0 && headers["Content-Type"] == "" {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var decoded map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &decoded)
		if rec.Code == http.StatusBadRequest || rec.Code == http.StatusUnprocessableEntity {
			t.Fatalf("%s (%s %s) failed validation with HTTP %d: %s\npayload: %s",
				opID, method, path, rec.Code, rec.Body.String(), string(body))
		}
		return rec.Code, decoded
	}

	callDoc := func(t *testing.T, opID, method, path, token string, replace ...string) map[string]any {
		t.Helper()
		raw, ok := examples[opID]
		if !ok {
			t.Fatalf("missing example for %s", opID)
		}
		payload := string(raw)
		for i := 0; i+1 < len(replace); i += 2 {
			payload = strings.ReplaceAll(payload, replace[i], replace[i+1])
		}
		code, decoded := callRaw(t, opID, method, path, token, []byte(payload), nil)
		if code < 200 || code >= 300 {
			t.Fatalf("%s (%s %s) expected 2xx, got HTTP %d: %v\npayload: %s",
				opID, method, path, code, decoded, payload)
		}
		return decoded
	}

	strField := func(m map[string]any, key string) string {
		if v, ok := m[key].(string); ok {
			return v
		}
		return ""
	}

	// 3. Execute every single documented REST example against the live server.
	// Auth, users, invites & tokens
	callDoc(t, "setup-first-owner", http.MethodPost, "/v1/auth/setup", "")
	callDoc(t, "create-web-session", http.MethodPost, "/v1/auth/session", "")
	createdUser := callDoc(t, "create-user", http.MethodPost, "/v1/users", ownerTok.Secret)
	callDoc(t, "update-user", http.MethodPatch, "/v1/users/"+strField(createdUser, "id"), ownerTok.Secret)
	invited := callDoc(t, "invite-user", http.MethodPost, "/v1/users/invite", ownerTok.Secret)
	inviteToken := strField(invited, "invite_token")
	callDoc(t, "accept-invite", http.MethodPost, "/v1/auth/invites/"+inviteToken+"/accept", "")

	loginSession := callDoc(t, "create-login-session", http.MethodPost, "/v1/auth/login-sessions", "")
	sessionID := strField(loginSession, "session_id")
	callDoc(t, "approve-login-session", http.MethodPost, "/v1/auth/login-sessions/"+sessionID+"/approve", ownerTok.Secret)
	callDoc(t, "create-token", http.MethodPost, "/v1/tokens", ownerTok.Secret)

	// Entities, accounts, dimensions, counterparties
	callDoc(t, "create-entity", http.MethodPost, "/v1/entities", ownerTok.Secret)
	callDoc(t, "create-account", http.MethodPost, "/v1/entities/northwind/accounts", ownerTok.Secret)
	callDoc(t, "update-account-tax-map", http.MethodPatch, "/v1/entities/northwind/accounts/6300/tax-map", ownerTok.Secret)
	callDoc(t, "create-dimension", http.MethodPost, "/v1/entities/northwind/dimensions", ownerTok.Secret)
	callDoc(t, "create-dimension-value", http.MethodPost, "/v1/entities/northwind/dimensions/class/values", ownerTok.Secret)
	callDoc(t, "create-counterparty", http.MethodPost, "/v1/entities/northwind/counterparties", ownerTok.Secret)

	// Journal entries & intercompany
	callDoc(t, "preview-entry", http.MethodPost, "/v1/entities/northwind/entries/preview", ownerTok.Secret)
	postedEntry := callDoc(t, "post-entry", http.MethodPost, "/v1/entities/northwind/entries", ownerTok.Secret)
	entryID := strField(postedEntry, "id")
	callDoc(t, "reverse-entry", http.MethodPost, "/v1/entities/northwind/entries/"+entryID+"/reverse", ownerTok.Secret)
	callDoc(t, "post-intercompany", http.MethodPost, "/v1/intercompany/entries", ownerTok.Secret)

	// Proposals (created by agent_proposer, approved/rejected by owner — separate identities!)
	propApprove := callDoc(t, "create-proposal", http.MethodPost, "/v1/entities/northwind/proposals", agentTok.Secret)
	callDoc(t, "approve-proposal", http.MethodPost, "/v1/entities/northwind/proposals/"+strField(propApprove, "id")+"/approve", ownerTok.Secret)
	propReject := callDoc(t, "create-proposal", http.MethodPost, "/v1/entities/northwind/proposals", agentTok.Secret)
	callDoc(t, "reject-proposal", http.MethodPost, "/v1/entities/northwind/proposals/"+strField(propReject, "id")+"/reject", ownerTok.Secret)

	// Attachments (raw binary upload + link + download)
	attCode, att := callRaw(t, "upload-attachment", http.MethodPost, "/v1/entities/northwind/attachments", ownerTok.Secret,
		[]byte("%PDF-1.4\n% synthetic test receipt\n"), map[string]string{
			"Content-Type": "application/pdf",
			"X-Filename":   "receipt.pdf",
		})
	if attCode != http.StatusCreated {
		t.Fatalf("upload-attachment expected 201, got %d: %v", attCode, att)
	}
	attID := strField(att, "id")
	callDoc(t, "link-attachment", http.MethodPost, "/v1/entities/northwind/attachments/"+attID+"/links", ownerTok.Secret, "01J...", entryID)
	dlCode, _ := callRaw(t, "", http.MethodGet, "/v1/entities/northwind/attachments/"+attID+"/content", ownerTok.Secret, nil, nil)
	if dlCode != http.StatusOK {
		t.Fatalf("download-attachment-content expected 200, got %d", dlCode)
	}

	// Documents & payments (payment posts $18,500.00 to 1000 Checking, matching start-reconciliation!)
	doc := callDoc(t, "create-document", http.MethodPost, "/v1/entities/northwind/documents", ownerTok.Secret)
	docID := strField(doc, "id")
	issueCode, _ := callRaw(t, "", http.MethodPost, "/v1/entities/northwind/documents/"+docID+"/issue", ownerTok.Secret, nil, nil)
	if issueCode != http.StatusOK {
		t.Fatalf("issue-document expected 200, got %d", issueCode)
	}
	callDoc(t, "void-document", http.MethodPost, "/v1/entities/northwind/documents/"+docID+"/void", ownerTok.Secret)
	pay := callDoc(t, "record-payment", http.MethodPost, "/v1/entities/northwind/payments", ownerTok.Secret)
	payEntryID := strField(pay, "journal_entry_id")

	// Reconciliation (start for Dec 2026 matching the $18,500.00 checking deposit, then finalize!)
	recon := callDoc(t, "start-reconciliation", http.MethodPost, "/v1/entities/northwind/reconciliations", ownerTok.Secret)
	reconID := strField(recon, "id")
	// Look up the checking (1000) journal line ID from the payment entry to finalize cleanly at $0.00 variance.
	jeCode, jeDetail := callRaw(t, "", http.MethodGet, "/v1/entities/northwind/entries/"+payEntryID, ownerTok.Secret, nil, nil)
	if jeCode != http.StatusOK {
		t.Fatalf("get payment entry expected 200, got %d", jeCode)
	}
	var bankLineID string
	if lines, ok := jeDetail["lines"].([]any); ok {
		for _, rawLine := range lines {
			if lm, ok := rawLine.(map[string]any); ok && lm["account_code"] == "1000" {
				bankLineID = strField(lm, "id")
			}
		}
	}
	if bankLineID == "" {
		t.Fatalf("could not locate 1000 journal line id in payment entry %v", jeDetail)
	}
	callDoc(t, "finalize-reconciliation", http.MethodPost, "/v1/entities/northwind/reconciliations/"+reconID+"/finalize", ownerTok.Secret, "01J...", bankLineID)

	// Expense claims
	claim := callDoc(t, "create-expense-claim", http.MethodPost, "/v1/entities/northwind/expense-claims", ownerTok.Secret)
	claimID := strField(claim, "id")
	callDoc(t, "add-expense-claim-line", http.MethodPost, "/v1/entities/northwind/expense-claims/"+claimID+"/lines", ownerTok.Secret)
	subCode, _ := callRaw(t, "", http.MethodPost, "/v1/entities/northwind/expense-claims/"+claimID+"/submit", ownerTok.Secret, nil, nil)
	if subCode != http.StatusOK {
		t.Fatalf("submit-expense-claim expected 200, got %d", subCode)
	}
	callDoc(t, "approve-expense-claim", http.MethodPost, "/v1/entities/northwind/expense-claims/"+claimID+"/approve", ownerTok.Secret)
	callDoc(t, "settle-expense-claim", http.MethodPost, "/v1/entities/northwind/expense-claims/"+claimID+"/settle", ownerTok.Secret)

	// Period locks
	lock := callDoc(t, "lock-period", http.MethodPost, "/v1/entities/northwind/period-locks", ownerTok.Secret)
	callDoc(t, "reopen-period", http.MethodPost, "/v1/entities/northwind/period-locks/"+strField(lock, "id")+"/reopen", ownerTok.Secret)

	// Schedules & FX revaluation
	sched := callDoc(t, "create-schedule", http.MethodPost, "/v1/entities/northwind/schedules", ownerTok.Secret)
	callDoc(t, "run-schedule-period", http.MethodPost, "/v1/entities/northwind/schedules/"+strField(sched, "id")+"/run", ownerTok.Secret)
	callDoc(t, "run-fx-revaluation", http.MethodPost, "/v1/entities/northwind/fx-revaluations", ownerTok.Secret)

	// Bank feeds, rules, statement parsing, and staged queue
	callDoc(t, "create-rule", http.MethodPost, "/v1/entities/northwind/rules", ownerTok.Secret)
	callDoc(t, "parse-statement", http.MethodPost, "/v1/entities/northwind/statements/parse", ownerTok.Secret)
	src := callDoc(t, "create-source", http.MethodPost, "/v1/entities/northwind/sources", ownerTok.Secret)
	srcID := strField(src, "id")
	callDoc(t, "ingest-source-batch", http.MethodPost, "/v1/entities/northwind/sources/"+srcID+"/ingest", ownerTok.Secret)

	// Create 3 more staged rows so post, bulk-post, ignore, and match each operate on a real staged transaction!
	for _, extID := range []string{"merc_tx_20261216_02", "merc_tx_20261217_03", "merc_tx_20261218_04"} {
		callDoc(t, "ingest-source-batch", http.MethodPost, "/v1/entities/northwind/sources/"+srcID+"/ingest", ownerTok.Secret, "merc_tx_20261215_01", extID)
	}
	qCode, qResp := callRaw(t, "", http.MethodGet, "/v1/entities/northwind/staged-transactions", ownerTok.Secret, nil, nil)
	if qCode != http.StatusOK {
		t.Fatalf("list staged-transactions expected 200, got %d", qCode)
	}
	var stagedIDs []string
	if items, ok := qResp["staged_transactions"].([]any); ok {
		for _, it := range items {
			if m, ok := it.(map[string]any); ok {
				stagedIDs = append(stagedIDs, strField(m, "id"))
			}
		}
	}
	if len(stagedIDs) < 4 {
		t.Fatalf("expected >=4 staged transactions, got %d (%v)", len(stagedIDs), qResp)
	}
	// Seed an existing $149.00 checking outflow entry so match-staged-transaction matches a real leg.
	awsMinor := int64(14900)
	awsEntry, err := svc.PostEntry(ctx, ownerActor, "northwind", ledger.PostEntryInput{
		EntryDate:   "2026-12-15",
		Description: "AWS monthly hosting",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "6100", Direction: domain.DirectionDebit, Currency: "USD", AmountMinor: &awsMinor},
			{AccountCode: "1000", Direction: domain.DirectionCredit, Currency: "USD", AmountMinor: &awsMinor},
		},
	})
	if err != nil {
		t.Fatalf("seed matching AWS entry: %v", err)
	}
	callDoc(t, "post-staged-transaction", http.MethodPost, "/v1/entities/northwind/staged-transactions/"+stagedIDs[0]+"/post", ownerTok.Secret)
	callDoc(t, "bulk-post-staged-transactions", http.MethodPost, "/v1/entities/northwind/staged-transactions/bulk-post", ownerTok.Secret, "01J...", stagedIDs[1])
	callDoc(t, "ignore-staged-transaction", http.MethodPost, "/v1/entities/northwind/staged-transactions/"+stagedIDs[2]+"/ignore", ownerTok.Secret)
	callDoc(t, "match-staged-transaction", http.MethodPost, "/v1/entities/northwind/staged-transactions/"+stagedIDs[3]+"/match", ownerTok.Secret, "01J...", awsEntry.ID)

	// sync-source reaches an external bank API, so validate the request body parses without 400/422.
	syncPayload := examples["sync-source"]
	callRaw(t, "sync-source", http.MethodPost, "/v1/entities/northwind/sources/"+srcID+"/sync", ownerTok.Secret, syncPayload, nil)

	// Verify required-query-param GET endpoints & public routes.
	for _, tc := range []struct {
		path  string
		token string
	}{
		{"/healthz", ""},
		{"/v1/packs", ""},
		{"/v1/entities/northwind/reports/pnl?from=2026-01-01&to=2026-12-31", ownerTok.Secret},
		{"/v1/entities/northwind/exports/cpa-packet?year=2026&override=true", ownerTok.Secret},
	} {
		code, _ := callRaw(t, "", http.MethodGet, tc.path, tc.token, nil, nil)
		if code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d", tc.path, code)
		}
	}

	// 4. Confirm every single JSON-body operation in rest-examples.json was executed!
	for opID := range expectedJSONOps {
		if !testedOps[opID] {
			t.Errorf("REST example %q was defined in rest-examples.json but never executed in TestDocsRESTExamplesExecuteCleanly", opID)
		}
	}
}
