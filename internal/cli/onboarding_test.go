package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/voska/openbooks/internal/api"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

func TestInitAutoKeyAutoProfileBackupRotateAndRestore(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("BOOKS_KEYRING_BACKEND", "file")

	booksDir := filepath.Join(t.TempDir(), "my-books")

	// 1. Single `books init <dir>` silently provisions encryption key + default profile!
	out, _, err := runCLI(t, "init", booksDir, "--json", "--results-only")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	var initRes map[string]any
	if err := json.Unmarshal([]byte(out), &initRes); err != nil {
		t.Fatalf("decode init json: %v", err)
	}
	fp1, _ := initRes["key_fingerprint"].(string)
	if !strings.HasPrefix(fp1, "obk_fp_") || initRes["profile"] != "default" {
		t.Fatalf("expected auto key fingerprint & default profile, got: %+v", initRes)
	}

	// 2. Follow-up commands work with ZERO --db flag AND encrypt bank creds + TINs out of the box!
	if _, _, err := runCLI(t, "entity", "create", "example-studio", "--name", "Example Studio, LLC", "--type", "smllc", "--tax-form", "schedule_c", "--basis", "cash", "--json"); err != nil {
		t.Fatalf("entity create without --db failed: %v", err)
	}
	if _, _, err := runCLI(t, "--entity", "example-studio", "source", "add", "--name", "mercury-main", "--adapter", "mercury", "--account", "1000", "--credentials-json", `{"token":"secret_merc_123"}`, "--json"); err != nil {
		t.Fatalf("source add with auto-provisioned key failed: %v", err)
	}
	if _, _, err := runCLI(t, "--entity", "example-studio", "counterparty", "create", "jane-dev", "--name", "Jane Dev LLC", "--vendor", "--1099-eligible", "--w9-status", "received", "--tin", "12-3456789", "--json"); err != nil {
		t.Fatalf("counterparty create with encrypted TIN failed: %v", err)
	}

	// 3. Re-running `auth set-master-key --generate` MUST fail safely without --force!
	_, _, err = runCLI(t, "auth", "set-master-key", "--generate", "--json")
	if errfmt.CodeOf(err) != errfmt.ExitInvariantViolation {
		t.Fatalf("expected overwrite protection ExitInvariantViolation, got %v", err)
	}

	// 4. `auth backup-key` emits OBK1-... recovery code matching fingerprint.
	out, _, err = runCLI(t, "auth", "backup-key", "--json", "--results-only")
	if err != nil {
		t.Fatalf("auth backup-key failed: %v", err)
	}
	var bk struct {
		Fingerprint  string `json:"fingerprint"`
		RecoveryCode string `json:"recovery_code"`
	}
	_ = json.Unmarshal([]byte(out), &bk)
	if bk.Fingerprint != fp1 || !strings.HasPrefix(bk.RecoveryCode, "OBK1-") {
		t.Fatalf("unexpected backup-key response: %+v", bk)
	}

	// 5. `auth rotate-key` atomically re-encrypts both the Mercury source and Jane's TIN!
	out, _, err = runCLI(t, "auth", "rotate-key", "--json", "--results-only")
	if err != nil {
		t.Fatalf("auth rotate-key failed: %v", err)
	}
	var rot struct {
		PreviousFingerprint string `json:"previous_fingerprint"`
		NewFingerprint      string `json:"new_fingerprint"`
		SourcesReencrypted  int    `json:"sources_reencrypted"`
		TINsReencrypted     int    `json:"tins_reencrypted"`
	}
	_ = json.Unmarshal([]byte(out), &rot)
	if rot.PreviousFingerprint != fp1 || rot.NewFingerprint == fp1 || rot.SourcesReencrypted != 1 || rot.TINsReencrypted != 1 {
		t.Fatalf("unexpected rotate-key result: %+v", rot)
	}

	// 6. Reveal TIN still decrypts exact value after rotation.
	out, _, err = runCLI(t, "--entity", "example-studio", "counterparty", "reveal-tin", "jane-dev", "--json", "--results-only")
	if err != nil || !strings.Contains(out, `"12-3456789"`) {
		t.Fatalf("reveal-tin after rotate failed: out=%s err=%v", out, err)
	}

	// 7. Backup the rotated key, wipe keyring (simulating a new laptop), verify helpful error hint, then restore!
	out, _, err = runCLI(t, "auth", "backup-key", "--json", "--results-only")
	if err != nil {
		t.Fatalf("backup rotated key failed: %v", err)
	}
	_ = json.Unmarshal([]byte(out), &bk)
	if bk.Fingerprint != rot.NewFingerprint {
		t.Fatalf("expected rotated fingerprint %s, got %s", rot.NewFingerprint, bk.Fingerprint)
	}

	_ = auth.DeleteSecret("master_key")
	_, _, err = runCLI(t, "--entity", "example-studio", "counterparty", "reveal-tin", "jane-dev", "--json")
	if err == nil || !strings.Contains(errfmt.HintOf(err), rot.NewFingerprint) {
		t.Fatalf("expected recovery hint referencing %s, got err=%v hint=%q", rot.NewFingerprint, err, errfmt.HintOf(err))
	}

	if _, _, err := runCLI(t, "auth", "restore-key", bk.RecoveryCode, "--json"); err != nil {
		t.Fatalf("auth restore-key failed: %v", err)
	}
	out, _, err = runCLI(t, "--entity", "example-studio", "counterparty", "reveal-tin", "jane-dev", "--json", "--results-only")
	if err != nil || !strings.Contains(out, `"12-3456789"`) {
		t.Fatalf("reveal-tin after restore failed: out=%s err=%v", out, err)
	}

	// 8. Audit hash chain stays 100% valid across init, encrypt, rotate, and TIN reveal!
	out, _, err = runCLI(t, "verify", "--json", "--results-only")
	if err != nil || !strings.Contains(out, `"healthy": true`) {
		t.Fatalf("verify after key rotation failed: out=%s err=%v", out, err)
	}
}

func TestSetupWizardInteractiveAndNonInteractive(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("BOOKS_KEYRING_BACKEND", "file")

	// 1. Interactive terminal flow via stdin: local mode (1), custom folder, company name, Single-Member LLC (1), no QBO.
	localDir := filepath.Join(t.TempDir(), "example-studio-books")
	answers := strings.Join([]string{"1", localDir, "Example Studio, LLC", "1", "n"}, "\n") + "\n"
	out, _, err := runCLIWithInput(t, strings.NewReader(answers), "setup", "--json", "--results-only")
	if err != nil {
		t.Fatalf("interactive setup failed: %v (out=%s)", err, out)
	}
	var setupRes struct {
		Profile string        `json:"profile"`
		Entity  ledger.Entity `json:"entity"`
	}
	if err := json.Unmarshal([]byte(out), &setupRes); err != nil {
		t.Fatalf("decode setup json: %v", err)
	}
	if setupRes.Profile != "example-studio" || setupRes.Entity.Slug != "example-studio" || setupRes.Entity.TaxForm != domain.TaxFormScheduleC || setupRes.Entity.DefaultBasis != domain.BasisCash {
		t.Fatalf("unexpected interactive setup result: %+v", setupRes)
	}

	// Immediately run P&L with ZERO --db and ZERO --entity flags!
	if _, _, err := runCLI(t, "report", "pnl", "--from", "2026-01-01", "--to", "2026-12-31", "--json"); err != nil {
		t.Fatalf("follow-up report pnl without flags failed: %v", err)
	}

	// 2. Non-interactive agent flow (`--no-input`).
	corpDir := filepath.Join(t.TempDir(), "example-holdings-books")
	out, _, err = runCLI(t, "setup", "--no-input", "--dir", corpDir, "--name", "Example Holdings, Inc.", "--type", "ccorp", "--json", "--results-only")
	if err != nil {
		t.Fatalf("non-interactive setup failed: %v", err)
	}
	if err := json.Unmarshal([]byte(out), &setupRes); err != nil {
		t.Fatalf("decode corp setup json: %v", err)
	}
	if setupRes.Entity.Slug != "example-holdings" || setupRes.Entity.TaxForm != domain.TaxForm1120 || setupRes.Entity.DefaultBasis != domain.BasisAccrual {
		t.Fatalf("unexpected ccorp setup presets: %+v", setupRes)
	}
}

func TestRemoteLoginBrowserDeviceFlowAndLogout(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("BOOKS_KEYRING_BACKEND", "file")

	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "hosted.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := ledger.New(db)
	owner := auth.LocalOwnerActor("admin")
	if _, err := svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug: "example-studio", LegalName: "Example Studio, LLC", SeedDefaultChart: true,
	}); err != nil {
		t.Fatalf("create entity: %v", err)
	}
	adminTok, err := svc.Tokens().Issue(ctx, owner, auth.IssueTokenInput{
		Label: "server-admin", Role: domain.RoleOwner, Pack: auth.PackAll,
	})
	if err != nil {
		t.Fatalf("issue admin token: %v", err)
	}

	srv := api.New(svc, api.Options{Version: "test-hosted"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Run `books login <server>` in background while simulating the user approving the browser page!
	type loginOutcome struct {
		out string
		err error
	}
	done := make(chan loginOutcome, 1)

	// Capture stderr via pipe-like goroutine? Even simpler: create session via login command while approving via DB poll!
	go func() {
		// Wait briefly for `books login` to create the pending session, then approve via POST /login/approve just like a browser!
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var code string
			err := db.SQL.QueryRowContext(ctx, `SELECT user_code FROM cli_login_sessions WHERE status = 'pending' LIMIT 1`).Scan(&code)
			if err == nil && code != "" {
				form := url.Values{"code": {code}, "token": {adminTok.Secret}}
				resp, pErr := http.PostForm(ts.URL+"/login/approve", form)
				if pErr == nil {
					_ = resp.Body.Close()
				}
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()

	go func() {
		out, _, lErr := runCLI(t, "login", ts.URL, "--profile-name", "cloud", "--poll-ms", "25", "--timeout", "10", "--json", "--results-only")
		done <- loginOutcome{out: out, err: lErr}
	}()

	res := <-done
	if res.err != nil {
		t.Fatalf("books login browser device flow failed: %v (out=%s)", res.err, res.out)
	}
	var loginRes struct {
		SignedIn bool   `json:"signed_in"`
		Profile  string `json:"profile"`
		Entity   string `json:"entity"`
	}
	if err := json.Unmarshal([]byte(res.out), &loginRes); err != nil {
		t.Fatalf("decode login json: %v", err)
	}
	if !loginRes.SignedIn || loginRes.Profile != "cloud" || loginRes.Entity != "example-studio" {
		t.Fatalf("unexpected login result: %+v", loginRes)
	}

	// Follow-up command works with ZERO --server, ZERO --token, ZERO --entity flags!
	out, _, err := runCLI(t, "auth", "status", "--json", "--results-only")
	if err != nil || !bytes.Contains([]byte(out), []byte(`"mode": "remote"`)) {
		t.Fatalf("post-login auth status failed: out=%s err=%v", out, err)
	}
	if _, _, err := runCLI(t, "report", "pnl", "--from", "2026-01-01", "--to", "2026-12-31", "--json"); err != nil {
		t.Fatalf("post-login remote report pnl without flags failed: %v", err)
	}

	// Logout clears saved token cleanly; remote call now returns ExitAuthRequired (4)!
	if _, _, err := runCLI(t, "logout", "cloud", "--json"); err != nil {
		t.Fatalf("books logout failed: %v", err)
	}
	_, _, err = runCLI(t, "report", "pnl", "--from", "2026-01-01", "--to", "2026-12-31", "--json")
	if errfmt.CodeOf(err) != errfmt.ExitAuthRequired {
		t.Fatalf("expected ExitAuthRequired after logout, got %d (%v)", errfmt.CodeOf(err), err)
	}
}

var _ = regexp.MustCompile
