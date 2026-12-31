package cli_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/voska/openbooks/internal/api"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

func TestDryRunRefusalNamesCanonicalCommand(t *testing.T) {
	const want = "dry_run_unsupported: books auth backup-key does not support --dry-run. Nothing was written."
	for _, name := range []string{"backup-key", "export-key"} {
		_, _, err := runCLI(t, "--dry-run", "auth", name)
		if errfmt.CodeOf(err) != errfmt.ExitUsage || err.Error() != want {
			t.Errorf("auth %s refusal: %v", name, err)
		}
	}
}

func TestDryRunEntries(t *testing.T) {
	for _, mode := range []string{"sqlite", "http"} {
		for _, flag := range []string{"--dry-run", "-n"} {
			t.Run(mode+"/"+flag, func(t *testing.T) { testDryRunEntries(t, mode == "http", flag) })
		}
	}
}

func testDryRunEntries(t *testing.T, remote bool, flag string) {
	ctx, dir := t.Context(), t.TempDir()
	path := filepath.Join(dir, "books.db")
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	svc := ledger.New(db)
	owner := auth.LocalOwnerActor("test")
	base := []string{"--config", filepath.Join(dir, "config.toml"), "--entity", "studio"}
	var mu sync.Mutex
	var paths []string
	if remote {
		tok, err := svc.Tokens().Issue(ctx, owner, auth.IssueTokenInput{Label: "test", Role: domain.RoleOwner, Pack: auth.PackAll})
		if err != nil {
			t.Fatal(err)
		}
		handler := api.New(svc, api.Options{Version: "test"}).Handler()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			paths = append(paths, r.Method+" "+r.URL.Path)
			mu.Unlock()
			handler.ServeHTTP(w, r)
		}))
		defer ts.Close()
		base = append(base, "--server", ts.URL, "--token", tok.Secret)
	} else {
		base = append(base, "--db", path)
	}
	run := func(args ...string) string {
		t.Helper()
		out, _, err := runCLI(t, slices.Concat(base, []string{"--json", "--results-only"}, args)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	entities := []string{"studio", "holdings", "services"}
	for _, slug := range entities {
		run("entity", "create", slug, "--name", "Example "+slug)
	}
	var posted ledger.JournalEntry
	post := []string{"entry", "post", "--date", "2026-12-03", "--desc", "Meal", "--debit", "6510:120.00:CAD@0.7250", "--credit", "2200:87.00:USD"}
	if err := json.Unmarshal([]byte(run(post...)), &posted); err != nil || posted.ID == "" {
		t.Fatalf("seed post: %v", err)
	}
	reverse := []string{"entry", "reverse", posted.ID, "--reason", "duplicate"}
	pair := []string{
		"entry", "intercompany", "--from-entity", "holdings", "--to-entity", "services", "--date", "2026-12-15", "--desc", "Management fee",
		"--from-debit", "1400:3000.00", "--from-credit", "4900:3000.00", "--to-debit", "6900:3000.00", "--to-credit", "2500:3000.00",
	}

	// Read all entries with lines and link IDs, and the entire fixture audit trail.
	snapshot := func() ([]ledger.JournalEntry, []ledger.AuditEvent) {
		t.Helper()
		var entries []ledger.JournalEntry
		for _, slug := range entities {
			rows, err := svc.ListEntries(ctx, owner, slug, "", "", 50)
			if err != nil {
				t.Fatal(err)
			}
			entries = append(entries, rows...)
		}
		audit, err := svc.ListAuditLog(ctx, owner, "", 50)
		if err != nil {
			t.Fatal(err)
		}
		return entries, audit
	}
	dry := func(args []string, want ...string) (string, error) {
		t.Helper()
		before, events := snapshot()
		mu.Lock()
		paths = nil
		mu.Unlock()
		out, _, err := runCLI(t, slices.Concat(base, []string{flag, "--force"}, args)...)
		after, updated := snapshot()
		if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(events, updated) {
			t.Errorf("%s changed ledger: entries %d -> %d, events %d -> %d", args[1], len(before), len(after), len(events), len(updated))
		}
		if remote {
			mu.Lock()
			defer mu.Unlock()
			t.Logf("%s requests %v", args[1], paths)
			if !slices.Equal(paths, want) {
				t.Errorf("requests %v, want %v", paths, want)
			}
		}
		return out, err
	}
	const preview = "POST /v1/entities/studio/entries/preview"
	const from = "POST /v1/entities/holdings/entries/preview"
	const to = "POST /v1/entities/services/entries/preview"
	get := "GET /v1/entities/studio/entries/" + posted.ID
	jsonArgs := []string{"--json", "--results-only"}
	out, err := dry(slices.Concat(reverse, jsonArgs), get, preview)
	var rev ledger.EntryPreview
	if err != nil || json.Unmarshal([]byte(out), &rev) != nil || !rev.Balanced || rev.EntryDate != "2026-12-03" ||
		len(rev.Lines) != 2 || rev.Lines[0].Direction != domain.DirectionCredit || rev.Lines[1].Direction != domain.DirectionDebit ||
		rev.Lines[0].Native.AmountMinor != 12000 || rev.TotalCredit.AmountMinor != 8700 || rev.TotalDebit.AmountMinor != 8700 {
		t.Errorf("reversal preview incorrect: %v", err)
	}
	out, err = dry(slices.Concat(pair, jsonArgs), from, to)
	var sides map[string]ledger.EntryPreview
	if err != nil || json.Unmarshal([]byte(out), &sides) != nil || sides["from"].EntitySlug != "holdings" || sides["to"].EntitySlug != "services" {
		t.Errorf("pair preview incorrect: %v", err)
	}
	for _, side := range []string{"from", "to"} {
		p := sides[side]
		if !p.Balanced || len(p.Lines) != 2 || p.TotalDebit.AmountMinor != 300000 || p.TotalCredit.AmountMinor != 300000 {
			t.Errorf("wrong %s totals", side)
		}
	}
	out, err = dry(pair, from, to)
	if err != nil || !strings.Contains(out, "holdings") || !strings.Contains(out, "services") || !strings.Contains(out, "3000.00") {
		t.Errorf("pair table: %v", err)
	}
	out, err = dry(append(reverse, "--date", "2026-12-05"), get, preview)
	if err != nil || !strings.Contains(out, "2026-12-05") || !strings.Contains(out, "87.00") {
		t.Errorf("dated reversal table: %v", err)
	}
	withoutDesc := slices.Concat(pair[:8], pair[10:])
	out, err = dry(withoutDesc, from, to)
	if err != nil || strings.Count(out, "Preview") != 2 || strings.Count(out, "Validation") != 2 || strings.Contains(out, "Total") {
		t.Errorf("unchecked pair: %v\n%s", err, out)
	}
	unknown := slices.Clone(pair)
	unknown[11] = "99999:3000.00"
	out, err = dry(unknown, from, to)
	if err != nil || !strings.Contains(out, "Validation") || strings.Count(out, "Total") != 2 {
		t.Errorf("checked pair with unknown first account: %v\n%s", err, out)
	}
	bad := slices.Clone(pair)
	bad[len(bad)-1] = "2500:1.00"
	out, err = dry(slices.Concat(bad, jsonArgs), from, to)
	if err != nil || json.Unmarshal([]byte(out), &sides) != nil || len(sides["to"].ValidationErrors) == 0 {
		t.Errorf("missing validation error: %v", err)
	}
	bad[5] = "missing"
	if _, err := dry(bad, from, "POST /v1/entities/missing/entries/preview"); err == nil {
		t.Error("missing entity accepted")
	}
	bad[5] = "holdings"
	if _, err := dry(bad); errfmt.CodeOf(err) != errfmt.ExitUsage {
		t.Error("same entity accepted")
	}
	if _, err := dry([]string{"entry", "reverse", "missing"}, "GET /v1/entities/studio/entries/missing"); err == nil {
		t.Error("missing entry accepted")
	}
	if _, err := dry([]string{"entry", "list"}, "GET /v1/entities/studio/entries"); err != nil {
		t.Error(err)
	}
	if _, err := dry(post, preview); err != nil {
		t.Error(err)
	}
	for _, args := range [][]string{{"period", "lock", "--through", "2026-01-01"}, {"source", "sync", "missing"}, {"proposal", "approve", "missing"}, {"counterparty", "reveal-tin", "example"}} {
		if _, err := dry(args); errfmt.CodeOf(err) != errfmt.ExitUsage || !strings.Contains(err.Error(), "--dry-run") {
			t.Errorf("%v was not refused: %v", args, err)
		}
	}
	run(reverse...)
	run(pair...)
	entries, _ := snapshot()
	if len(entries) != 4 || entries[0].ReversesEntryID == nil || *entries[0].ReversesEntryID != posted.ID ||
		entries[2].IntercompanyPairID == nil || entries[3].IntercompanyPairID == nil || *entries[2].IntercompanyPairID != *entries[3].IntercompanyPairID {
		t.Fatal("expected one reversal and a linked pair")
	}
	run("period", "lock", "--through", "2026-12-31", "--mode", "hard_close", "--reason", "closed")
	out, err = dry(slices.Concat([]string{"entry", "reverse", entries[0].ID}, jsonArgs), "GET /v1/entities/studio/entries/"+entries[0].ID, preview)
	if err != nil || json.Unmarshal([]byte(out), &rev) != nil || !rev.PeriodLocked || len(rev.ValidationErrors) == 0 {
		t.Errorf("locked period missing: %v", err)
	}
}

func TestDryRunNoInitialization(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	db := filepath.Join(dir, "missing", "books.db")
	for _, args := range [][]string{{"init", filepath.Dir(db)}, {"profile", "add", "local", "--db", db, "--use"}} {
		if _, _, err := runCLI(t, append([]string{"--config", cfg, "-n"}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := runCLI(t, "--config", cfg, "--dry-run", "--force", "--no-input", "setup", "--dir", filepath.Dir(db), "--name", "Example", "--type", "smllc"); errfmt.CodeOf(err) != errfmt.ExitUsage {
		t.Errorf("setup ran: %v", err)
	}
	for _, path := range []string{db, "file:" + db + "?mode=rwc"} {
		if _, _, err := runCLI(t, "--config", cfg, "--db", path, "entity", "list", "-n"); err == nil {
			t.Errorf("opened missing %s", path)
		}
	}
	for _, path := range []string{cfg, filepath.Dir(db)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("created %s", path)
		}
	}
	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, "--config", cfg, "-n", "--db", empty, "entity", "list"); err == nil {
		t.Error("migrated empty DB")
	}
	if stat, err := os.Stat(empty); err != nil || stat.Size() != 0 {
		t.Error("modified empty DB")
	}
	if _, err := os.Stat(filepath.Join(dir, "blobs")); !os.IsNotExist(err) {
		t.Error("created blobs")
	}
}

func FuzzDryRunMissingSQLiteURI(f *testing.F) {
	f.Add("example book", "section")
	f.Add("a?b#c", "")
	f.Fuzz(func(t *testing.T, name, fragment string) {
		if len(name) > 48 {
			return
		}
		dir := t.TempDir()
		path := filepath.Join(dir, url.PathEscape(name)+".db")
		uri := (&url.URL{Scheme: "file", Path: path, Fragment: fragment}).String()
		if _, _, err := runCLI(t, "--config", filepath.Join(dir, "config.toml"), "-n", "--db", uri, "entity", "list"); err == nil {
			t.Fatal("opened missing database")
		}
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatalf("dry run created files: %v, %v", files, err)
		}
	})
}
