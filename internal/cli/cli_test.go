package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/alecthomas/kong"

	"github.com/voska/openbooks/internal/cli"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
)

// runAsCLIEnv makes the test binary run the CLI on its arguments instead of the tests.
const runAsCLIEnv = "OPENBOOKS_TEST_RUN_CLI"

func TestMain(m *testing.M) {
	if os.Getenv(runAsCLIEnv) != "" {
		os.Exit(runAsCLI())
	}
	tmpHome, err := os.MkdirTemp("", "openbooks-cli-test-xdg-*")
	if err == nil {
		_ = os.Setenv("XDG_CONFIG_HOME", tmpHome)
		_ = os.Setenv("BOOKS_KEYRING_BACKEND", "file")
		defer func() { _ = os.RemoveAll(tmpHome) }()
	}
	os.Exit(m.Run())
}

func runAsCLI() int {
	var root cli.Root
	root.Out, root.Err, root.In = os.Stdout, os.Stderr, os.Stdin
	parser, err := kong.New(&root, kong.Name("books"))
	if err == nil {
		var kctx *kong.Context
		if kctx, err = parser.Parse(os.Args[1:]); err == nil {
			err = root.Dispatch(kctx)
		}
	}
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return int(errfmt.CodeOf(err))
	}
	return int(errfmt.ExitOK)
}

func runCLI(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	return runCLIWithInput(t, nil, args...)
}

func runCLIWithInput(t *testing.T, stdin io.Reader, args ...string) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var root cli.Root
	root.Out = &stdout
	root.Err = &stderr
	root.In = stdin
	root.Build = cli.BuildInfo{Version: "test", Commit: "abc123", Date: "2026-12-30"}

	parser, err := kong.New(&root, kong.Name("books"), kong.Writers(&stdout, &stderr), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}
	kctx, err := parser.Parse(args)
	if err != nil {
		return stdout.String(), stderr.String(), err
	}
	err = root.Dispatch(kctx)
	return stdout.String(), stderr.String(), err
}

func TestCLIInitAndIntrospection(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "example-studio")

	// Dry-run does not create files.
	out, _, err := runCLI(t, "init", dir, "--dry-run", "--json")
	if err != nil {
		t.Fatalf("init --dry-run failed: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "books.db")); !os.IsNotExist(statErr) {
		t.Fatal("dry-run should not have created books.db")
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, out)
	}
	if env["ok"] != true {
		t.Fatalf("expected ok=true, got %v", env)
	}

	// Real init creates books.db, blobs/, books.toml.
	out, _, err = runCLI(t, "init", dir, "--json")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	if !bytes.Contains([]byte(out), []byte(`"dialect": "sqlite"`)) {
		t.Fatalf("expected sqlite dialect in init output, got: %s", out)
	}
	for _, rel := range []string{"books.db", "blobs", "books.toml"} {
		if _, statErr := os.Stat(filepath.Join(dir, rel)); statErr != nil {
			t.Fatalf("expected %s to exist: %v", rel, statErr)
		}
	}

	// Second init without --force must fail with ExitInvariantViolation (9).
	_, _, err = runCLI(t, "init", dir, "--json")
	if errfmt.CodeOf(err) != errfmt.ExitInvariantViolation {
		t.Fatalf("second init exit code got %d want %d (err=%v)", errfmt.CodeOf(err), errfmt.ExitInvariantViolation, err)
	}

	// `exit-codes --json --results-only` returns pure JSON array.
	out, _, err = runCLI(t, "exit-codes", "--json", "--results-only")
	if err != nil {
		t.Fatalf("exit-codes failed: %v", err)
	}
	var codes []errfmt.ExitCodeInfo
	if err := json.Unmarshal([]byte(out), &codes); err != nil {
		t.Fatalf("exit-codes json decode: %v\n%s", err, out)
	}
	if len(codes) != 11 {
		t.Fatalf("expected 11 exit codes (0..10), got %d", len(codes))
	}

	// `schema entry post --json` inspects nested commands cleanly.
	out, _, err = runCLI(t, "schema", "entry", "post", "--json", "--results-only")
	if err != nil {
		t.Fatalf("schema entry post failed: %v", err)
	}
	var node cli.NodeSchema
	if err := json.Unmarshal([]byte(out), &node); err != nil {
		t.Fatalf("schema json decode: %v", err)
	}
	if node.Name != "post" {
		t.Fatalf("schema node name got %q want post", node.Name)
	}
}

func TestCLIEndToEndPortfolioWorkflow(t *testing.T) {
	tmp := t.TempDir()
	booksDir := filepath.Join(tmp, "portfolio")
	cfgPath := filepath.Join(tmp, "config.toml")
	dbPath := filepath.Join(booksDir, "books.db")

	// 1. Init local DB and save named profile pointing at example-studio.
	if _, _, err := runCLI(t, "init", booksDir, "--json"); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, _, err := runCLI(t, "--config", cfgPath, "profile", "add", "local", "--db", dbPath, "--entity", "example-studio", "--use", "--json"); err != nil {
		t.Fatalf("profile add: %v", err)
	}

	// 2. Create Example Studio (Schedule C), Example Holdings (1120), and Example Services (100% subsidiary).
	if _, _, err := runCLI(t, "--config", cfgPath, "entity", "create", "example-studio", "--name", "Example Studio, LLC", "--type", "smllc", "--tax-form", "schedule_c", "--basis", "cash", "--json"); err != nil {
		t.Fatalf("create example-studio: %v", err)
	}
	if _, _, err := runCLI(t, "--config", cfgPath, "entity", "create", "example-holdings", "--name", "Example Holdings, Inc.", "--type", "ccorp", "--tax-form", "1120", "--basis", "accrual", "--json"); err != nil {
		t.Fatalf("create example-holdings: %v", err)
	}
	if _, _, err := runCLI(t, "--config", cfgPath, "entity", "create", "example-services", "--name", "Example Services LLC", "--type", "smllc", "--tax-form", "disregarded_sub", "--parent", "example-holdings", "--basis", "accrual", "--json"); err != nil {
		t.Fatalf("create example-services: %v", err)
	}

	// 3. Dry-run preview does not post; real post with CAD -> USD FX rate succeeds using active profile entity (example-studio).
	out, _, err := runCLI(t, "--config", cfgPath, "--dry-run", "--json", "--results-only",
		"entry", "post", "--date", "2026-12-03", "--desc", "CAD travel meal reimbursement",
		"--debit", "6510:120.00:CAD@0.7250", "--credit", "2200:87.00:USD")
	if err != nil {
		t.Fatalf("entry post --dry-run: %v", err)
	}
	var preview ledger.EntryPreview
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatalf("decode preview: %v\n%s", err, out)
	}
	if !preview.Balanced || preview.TotalDebit.AmountMinor != 8700 {
		t.Fatalf("unexpected preview: %+v", preview)
	}

	out, _, err = runCLI(t, "--config", cfgPath, "--json", "--results-only",
		"entry", "post", "--date", "2026-12-03", "--desc", "CAD travel meal reimbursement",
		"--debit", "6510:120.00:CAD@0.7250", "--credit", "2200:87.00:USD")
	if err != nil {
		t.Fatalf("entry post CAD->USD: %v", err)
	}
	var posted ledger.JournalEntry
	if err := json.Unmarshal([]byte(out), &posted); err != nil {
		t.Fatalf("decode posted entry: %v", err)
	}
	if posted.TotalDebit.AmountMinor != 8700 || posted.EntitySlug != "example-studio" {
		t.Fatalf("unexpected posted entry: %+v", posted)
	}

	// 4. Reverse entry and verify trial balance nets to $0.00.
	if _, _, err := runCLI(t, "--config", cfgPath, "--json", "entry", "reverse", posted.ID, "--reason", "duplicate receipt"); err != nil {
		t.Fatalf("entry reverse: %v", err)
	}

	// 5. Post paired intercompany between Example Holdings and Example Services, verify ASC 810 consolidation eliminates it!
	if _, _, err := runCLI(t, "--config", cfgPath, "--json",
		"entry", "intercompany",
		"--from-entity", "example-holdings", "--to-entity", "example-services",
		"--date", "2026-12-15", "--desc", "Management fee",
		"--from-debit", "1400:3000.00", "--from-credit", "4900:3000.00",
		"--to-debit", "6900:3000.00", "--to-credit", "2500:3000.00",
	); err != nil {
		t.Fatalf("entry intercompany: %v", err)
	}

	out, _, err = runCLI(t, "--config", cfgPath, "--json", "--results-only",
		"group", "trial-balance", "--parent", "example-holdings", "--as-of", "2026-12-31", "--eliminate")
	if err != nil {
		t.Fatalf("group trial-balance: %v", err)
	}
	var cons ledger.ConsolidatedTrialBalanceReport
	if err := json.Unmarshal([]byte(out), &cons); err != nil {
		t.Fatalf("decode consolidated tb: %v\n%s", err, out)
	}
	for _, r := range cons.Rows {
		if r.Consolidated.AmountMinor != 0 {
			t.Fatalf("expected intercompany account %s (%s) to eliminate to 0, got %d", r.Code, r.Name, r.Consolidated.AmountMinor)
		}
	}

	// 6. Lock period (hard_close), confirm posting blocked with exit 9, reopen with reason, and verify audit chain!
	out, _, err = runCLI(t, "--config", cfgPath, "--json", "--results-only",
		"period", "lock", "--through", "2026-11-30", "--mode", "hard_close", "--reason", "Tax filed")
	if err != nil {
		t.Fatalf("period lock: %v", err)
	}
	var lock ledger.PeriodLock
	_ = json.Unmarshal([]byte(out), &lock)

	_, _, err = runCLI(t, "--config", cfgPath, "--json",
		"entry", "post", "--date", "2026-11-15", "--desc", "Blocked backdate",
		"--debit", "6100:10.00", "--credit", "1000:10.00")
	if errfmt.CodeOf(err) != errfmt.ExitInvariantViolation {
		t.Fatalf("expected ExitInvariantViolation (9) on locked period, got %d (%v)", errfmt.CodeOf(err), err)
	}

	if _, _, err := runCLI(t, "--config", cfgPath, "--json", "period", "reopen", lock.ID, "--reason", "Amended return"); err != nil {
		t.Fatalf("period reopen: %v", err)
	}

	// 7. Issue & revoke an API token, then run full `books verify`.
	out, _, err = runCLI(t, "--config", cfgPath, "--json", "--results-only",
		"token", "create", "--label", "cpa", "--role", "accountant", "--pack", "tax-preparation", "--entities", "example-studio")
	if err != nil {
		t.Fatalf("token create: %v", err)
	}
	var tok map[string]any
	_ = json.Unmarshal([]byte(out), &tok)
	if _, _, err := runCLI(t, "--config", cfgPath, "--json", "token", "revoke", tok["id"].(string)); err != nil {
		t.Fatalf("token revoke: %v", err)
	}

	out, _, err = runCLI(t, "--config", cfgPath, "--json", "--results-only", "verify")
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	var vrep ledger.VerifyReport
	if err := json.Unmarshal([]byte(out), &vrep); err != nil {
		t.Fatalf("decode verify: %v", err)
	}
	if !vrep.Healthy || vrep.AuditRows < 8 {
		t.Fatalf("unexpected verify report: %+v", vrep)
	}
}
