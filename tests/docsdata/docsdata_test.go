package docsdata_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/voska/openbooks/internal/api"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/cli"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	obkmcp "github.com/voska/openbooks/internal/mcp"
	"github.com/voska/openbooks/internal/store"
)

var update = flag.Bool("update", false, "regenerate committed site/data/*.json reference files")

func TestDocsReferenceDataUpToDate(t *testing.T) {
	ctx := context.Background()
	dataDir := filepath.Join("..", "..", "site", "data")

	// 1. CLI schema (commands, flags, enums, required, env vars, dry-run support)
	cliSchema, err := cli.BuildRootSchema()
	if err != nil {
		t.Fatalf("BuildRootSchema: %v", err)
	}
	assertGoldenJSON(t, filepath.Join(dataDir, "cli.json"), cliSchema)

	// 2. Access control (roles, permissions matrix, API capability packs)
	accessData := struct {
		Roles       []auth.RoleSpec   `json:"roles"`
		Permissions []auth.Permission `json:"permissions"`
		Packs       []auth.PackSpec   `json:"packs"`
	}{
		Roles:       auth.AllRoles(),
		Permissions: auth.AllPermissions(),
		Packs:       auth.AllPacks(),
	}
	assertGoldenJSON(t, filepath.Join(dataDir, "access.json"), accessData)

	// 3. Semantic exit codes (0..10)
	assertGoldenJSON(t, filepath.Join(dataDir, "errors.json"), errfmt.AllExitCodes())

	// 4. OpenAPI 3.1 document + non-Huma streaming endpoints
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "docsdata.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	svc := ledger.New(db)
	apiSrv := api.New(svc, api.Options{Version: "docs"})
	req := httptest.NewRequest(http.MethodGet, "/v1/openapi.json", nil)
	rec := httptest.NewRecorder()
	apiSrv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/openapi.json returned %d: %s", rec.Code, rec.Body.String())
	}

	var spec map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("unmarshal openapi.json: %v", err)
	}
	if paths, ok := spec["paths"].(map[string]any); ok {
		paths["/v1/entities/{entity}/attachments/{id}/content"] = map[string]any{
			"get": map[string]any{
				"operationId": "download-attachment-content",
				"summary":     "Download raw attachment bytes (PDF, image, or statement)",
				"description": "Streams the immutable content-addressed blob with ETag matching its SHA-256 digest and Content-Disposition: attachment.",
				"tags":        []string{"Attachments"},
				"security":    []map[string]any{{"BearerAuth": []string{}}},
				"parameters": []map[string]any{
					{"name": "entity", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
					{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
				},
				"responses": map[string]any{
					"200": map[string]any{"description": "Binary attachment stream"},
				},
			},
		}
		paths["/v1/entities/{entity}/exports/cpa-packet"] = map[string]any{
			"get": map[string]any{
				"operationId": "export-cpa-packet",
				"summary":     "Export verified CPA Tax-Preparer ZIP packet",
				"description": "Runs pre-export sanity checks (refusing with 422 unless override=true) and streams a ZIP containing Excel workpapers, executive summary PDF, CSVs, and linked attachments.",
				"tags":        []string{"Reports"},
				"security":    []map[string]any{{"BearerAuth": []string{}}},
				"parameters": []map[string]any{
					{"name": "entity", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
					{"name": "year", "in": "query", "required": true, "schema": map[string]any{"type": "integer"}},
					{"name": "basis", "in": "query", "required": false, "schema": map[string]any{"type": "string", "enum": []string{"accrual", "cash"}}},
					{"name": "override", "in": "query", "required": false, "schema": map[string]any{"type": "boolean"}},
				},
				"responses": map[string]any{
					"200": map[string]any{"description": "application/zip CPA Tax-Preparer packet"},
				},
			},
		}
	}
	assertGoldenJSON(t, filepath.Join(dataDir, "openapi.json"), spec)

	// 5. MCP (2026-07-28) tools & resource templates
	mcpSrv := obkmcp.NewServer(svc, auth.LocalOwnerActor("docs"), "docs")
	srvTransport, cliTransport := sdkmcp.NewInMemoryTransports()
	srvSession, err := mcpSrv.Connect(ctx, srvTransport, nil)
	if err != nil {
		t.Fatalf("mcp server connect: %v", err)
	}
	t.Cleanup(func() { _ = srvSession.Close() })

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "docsdata", Version: "1.0.0"}, nil)
	cliSession, err := client.Connect(ctx, cliTransport, nil)
	if err != nil {
		t.Fatalf("mcp client connect: %v", err)
	}
	t.Cleanup(func() { _ = cliSession.Close() })

	toolsRes, err := cliSession.ListTools(ctx, &sdkmcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("mcp ListTools: %v", err)
	}
	sort.Slice(toolsRes.Tools, func(i, j int) bool {
		return toolsRes.Tools[i].Name < toolsRes.Tools[j].Name
	})

	tmplRes, err := cliSession.ListResourceTemplates(ctx, &sdkmcp.ListResourceTemplatesParams{})
	if err != nil {
		t.Fatalf("mcp ListResourceTemplates: %v", err)
	}
	sort.Slice(tmplRes.ResourceTemplates, func(i, j int) bool {
		return tmplRes.ResourceTemplates[i].URITemplate < tmplRes.ResourceTemplates[j].URITemplate
	})

	mcpData := struct {
		Protocol          string                     `json:"protocol"`
		MaxBlobBytes      int64                      `json:"max_blob_bytes"`
		Tools             []*sdkmcp.Tool             `json:"tools"`
		ResourceTemplates []*sdkmcp.ResourceTemplate `json:"resource_templates"`
	}{
		Protocol:          "2026-07-28",
		MaxBlobBytes:      obkmcp.MaxMCPBlobBytes,
		Tools:             toolsRes.Tools,
		ResourceTemplates: tmplRes.ResourceTemplates,
	}
	assertGoldenJSON(t, filepath.Join(dataDir, "mcp.json"), mcpData)
}

func assertGoldenJSON(t *testing.T, path string, v any) {
	t.Helper()
	got, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	got = append(got, '\n')

	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s (run `go test ./tests/docsdata -update` to regenerate): %v", path, err)
	}
	if !bytes.Equal(want, got) {
		t.Fatalf("docs reference data %s drifted from Go source; run `go test ./tests/docsdata -update` and commit the updated file", path)
	}
}
