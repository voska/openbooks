package cli_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/voska/openbooks/internal/api"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/blobs"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

func TestRemoteServerCLIParityAndXLSXPDFCPAPacket(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(tmp, "server.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	blobStore, _ := blobs.NewLocalStore(filepath.Join(tmp, "blobs"), 0)
	svc := ledger.New(db, ledger.WithBlobStore(blobStore))

	ownerTok, err := svc.Tokens().Issue(ctx, auth.LocalOwnerActor("bootstrap"), auth.IssueTokenInput{
		Label: "remote-cli", Role: domain.RoleOwner, Pack: auth.PackAll,
	})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	srv := api.New(svc, api.Options{Version: "test-remote"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	cfgPath := filepath.Join(tmp, "empty-config.toml")
	baseArgs := []string{"--config", cfgPath, "--server", ts.URL, "--token", ownerTok.Secret}

	// 1. Remote `auth status`
	out, _, err := runCLI(t, append(append([]string{}, baseArgs...), "auth", "status", "--json")...)
	if err != nil || !bytes.Contains([]byte(out), []byte(`"mode": "remote"`)) {
		t.Fatalf("remote auth status failed: out=%s err=%v", out, err)
	}

	// 2. Remote `entity create`
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"entity", "create", "example-studio", "--name", "Example Studio, LLC", "--type", "smllc", "--tax-form", "schedule_c", "--basis", "cash", "--json")...); err != nil {
		t.Fatalf("remote entity create failed: %v", err)
	}

	// 3. Remote `entry post`
	out, _, err = runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "entry", "post", "--date", "2026-12-10", "--desc", "Remote posted advisory fee",
		"--debit", "1000:3750.00", "--credit", "4000:3750.00", "--json", "--results-only")...)
	if err != nil {
		t.Fatalf("remote entry post failed: %v", err)
	}
	var postedEntry ledger.JournalEntry
	_ = json.Unmarshal([]byte(out), &postedEntry)

	// 3b. Remote M2/M3/M5 commands: attach upload/list/link/download/unlink, source, rule, claim, counterparty, document, payment, schedule!
	receiptPath := filepath.Join(tmp, "receipt.txt")
	_ = os.WriteFile(receiptPath, []byte("Remote receipt proof"), 0o600)
	out, _, err = runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "attach", "upload", receiptPath, "--link", "journal_entry:"+postedEntry.ID, "--json", "--results-only")...)
	if err != nil {
		t.Fatalf("remote attach upload failed: %v", err)
	}
	var att ledger.Attachment
	_ = json.Unmarshal([]byte(out), &att)
	dlPath := filepath.Join(tmp, "downloaded.txt")
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "attach", "download", att.ID, "-o", dlPath, "--json")...); err != nil {
		t.Fatalf("remote attach download failed: %v", err)
	}
	dlBytes, _ := os.ReadFile(dlPath)
	if string(dlBytes) != "Remote receipt proof" {
		t.Fatalf("remote attachment content mismatch: %q", string(dlBytes))
	}
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "attach", "unlink", att.ID, "journal_entry", postedEntry.ID, "--json")...); err != nil {
		t.Fatalf("remote attach unlink failed: %v", err)
	}

	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "source", "add", "--name", "mercury-main", "--adapter", "mercury", "--account", "1000", "--json")...); err != nil {
		t.Fatalf("remote source add failed: %v", err)
	}
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "rule", "create", "--name", "AWS Rule", "--match-counterparty", "aws", "--account", "6100", "--json")...); err != nil {
		t.Fatalf("remote rule create failed: %v", err)
	}

	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "counterparty", "create", "acme-client", "--name", "Acme Client LLC", "--customer", "--json")...); err != nil {
		t.Fatalf("remote counterparty create failed: %v", err)
	}
	out, _, err = runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "document", "create", "--type", "invoice", "--counterparty", "acme-client", "--issue-date", "2026-12-12", "--line", "4000:500.00:Advisory", "--json", "--results-only")...)
	if err != nil {
		t.Fatalf("remote document create failed: %v", err)
	}
	var inv ledger.Document
	_ = json.Unmarshal([]byte(out), &inv)
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "document", "issue", inv.ID, "--json")...); err != nil {
		t.Fatalf("remote document issue failed: %v", err)
	}
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "payment", "record", "--direction", "inflow", "--counterparty", "acme-client", "--bank-account", "1000", "--date", "2026-12-15", "--amount", "500.00", "--allocate", inv.ID+":500.00", "--json")...); err != nil {
		t.Fatalf("remote payment record failed: %v", err)
	}

	out, _, err = runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "claim", "create", "--claimant", "Jordan Example", "--title", "Dec Travel", "--date", "2026-12-16", "--json", "--results-only")...)
	if err != nil {
		t.Fatalf("remote claim create failed: %v", err)
	}
	var cl ledger.ExpenseClaim
	_ = json.Unmarshal([]byte(out), &cl)
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "claim", "add-line", cl.ID, "--date", "2026-12-16", "--merchant", "Delta", "--account", "6200", "--amount", "200.00", "--purpose", "Client onsite", "--json")...); err != nil {
		t.Fatalf("remote claim add-line failed: %v", err)
	}
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "claim", "submit", cl.ID, "--json")...); err != nil {
		t.Fatalf("remote claim submit failed: %v", err)
	}
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "claim", "approve", cl.ID, "--json")...); err != nil {
		t.Fatalf("remote claim approve failed: %v", err)
	}
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "claim", "settle", cl.ID, "--date", "2026-12-18", "--json")...); err != nil {
		t.Fatalf("remote claim settle failed: %v", err)
	}

	out, _, err = runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "schedule", "create", "--name", "Insurance Prepaid", "--kind", "prepaid", "--debit-account", "6300", "--credit-account", "1200", "--total", "1200.00", "--periods", "12", "--start-date", "2026-12-01", "--json", "--results-only")...)
	if err != nil {
		t.Fatalf("remote schedule create failed: %v", err)
	}
	var sc ledger.Schedule
	_ = json.Unmarshal([]byte(out), &sc)
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "schedule", "run", sc.ID, "--period", "2026-12", "--date", "2026-12-31", "--json")...); err != nil {
		t.Fatalf("remote schedule run failed: %v", err)
	}

	// 4. Remote `report pnl` & `verify` ($3750 advisory + $500 collected invoice - $200 settled claim - $100 prepaid amort = $3950.00)
	out, _, err = runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "report", "pnl", "--from", "2026-01-01", "--to", "2026-12-31", "--json", "--results-only")...)
	if err != nil {
		t.Fatalf("remote report pnl failed: %v", err)
	}
	var pnl ledger.ProfitAndLossReport
	if err := json.Unmarshal([]byte(out), &pnl); err != nil || pnl.NetIncome.AmountMinor != 395000 {
		t.Fatalf("unexpected remote PnL: %+v err=%v", pnl, err)
	}

	out, _, err = runCLI(t, append(append([]string{}, baseArgs...), "verify", "--json", "--results-only")...)
	if err != nil {
		t.Fatalf("remote verify failed: %v", err)
	}
	var vrep ledger.VerifyReport
	_ = json.Unmarshal([]byte(out), &vrep)
	if !vrep.Healthy {
		t.Fatalf("remote verify unhealthy: %+v", vrep)
	}

	// 5. Remote `export cpa-packet` -> inspect valid multi-tab XLSX workbook AND PDF 1.4 summary!
	zipPath := filepath.Join(tmp, "remote-2026-cpa.zip")
	if _, _, err := runCLI(t, append(append([]string{}, baseArgs...),
		"--entity", "example-studio", "export", "cpa-packet", "--year", "2026", "-o", zipPath, "--json")...); err != nil {
		t.Fatalf("remote export cpa-packet failed: %v", err)
	}

	rawZip, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}

	var foundXLSX, foundPDF bool
	for _, f := range zr.File {
		switch f.Name {
		case "00-cpa-workpapers.xlsx":
			foundXLSX = true
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open xlsx: %v", err)
			}
			wb, err := excelize.OpenReader(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatalf("excelize.OpenReader failed: %v", err)
			}
			sheets := wb.GetSheetList()
			_ = wb.Close()
			if len(sheets) != 7 {
				t.Fatalf("expected 7 Excel sheets in CPA workbook, got %v", sheets)
			}
		case "00-executive-summary.pdf":
			foundPDF = true
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open pdf: %v", err)
			}
			var pdfBuf bytes.Buffer
			_, _ = pdfBuf.ReadFrom(rc)
			_ = rc.Close()
			if !bytes.HasPrefix(pdfBuf.Bytes(), []byte("%PDF-1.4")) || !bytes.Contains(pdfBuf.Bytes(), []byte("%%EOF")) {
				t.Fatalf("invalid PDF 1.4 executive summary")
			}
		}
	}
	if !foundXLSX || !foundPDF {
		t.Fatalf("expected both XLSX (%t) and PDF (%t) inside remote CPA packet", foundXLSX, foundPDF)
	}
}

func TestRemoteVerify(t *testing.T) {
	verify := func(t *testing.T, handler http.HandlerFunc, want errfmt.ExitCode) string {
		t.Helper()
		mux := http.NewServeMux()
		mux.HandleFunc("GET /v1/verify", handler)
		srv := httptest.NewServer(mux)
		defer srv.Close()

		out, _, err := runCLI(t, "verify", "--config", filepath.Join(t.TempDir(), "empty.toml"),
			"--server", srv.URL, "--token", "fictional", "--json", "--results-only")
		if got := errfmt.CodeOf(err); got != want {
			t.Fatalf("exit %d, want %d (err=%v)", got, want, err)
		}
		return out
	}

	for _, tc := range []struct {
		name    string
		healthy bool
		check   ledger.VerifyCheck
		exit    errfmt.ExitCode
	}{
		{
			name:    "healthy",
			healthy: true,
			check:   ledger.VerifyCheck{Name: "audit_hash_chain", Status: "pass", Detail: "Verified 1 chained audit event"},
			exit:    errfmt.ExitOK,
		},
		{
			name:    "unhealthy",
			healthy: false,
			check:   ledger.VerifyCheck{Name: "audit_hash_chain", Status: "fail", Detail: "tampered row_hash at seq 1"},
			exit:    errfmt.ExitInvariantViolation,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := verify(t, func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(ledger.VerifyReport{
					Healthy: tc.healthy, Checks: []ledger.VerifyCheck{tc.check},
				})
			}, tc.exit)

			var report struct {
				Healthy *bool                `json:"healthy"`
				Checks  []ledger.VerifyCheck `json:"checks"`
			}
			if err := json.Unmarshal([]byte(out), &report); err != nil {
				t.Fatalf("decode verify report: %v", err)
			}
			if report.Healthy == nil || *report.Healthy != tc.healthy || len(report.Checks) != 1 || report.Checks[0] != tc.check {
				t.Fatalf("unexpected verify report: %s", out)
			}
		})
	}

	t.Run("forbidden", func(t *testing.T) {
		verify(t, func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "forbidden", http.StatusForbidden)
		}, errfmt.ExitForbidden)
	})
	t.Run("transport", func(t *testing.T) {
		verify(t, func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		}, errfmt.ExitRetryable)
	})
}

func TestVerifyServerPrecedence(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "config.toml")
	db := filepath.Join(dir, "books.db")
	t.Setenv("BOOKS_PROFILE", "")
	t.Setenv("BOOKS_SERVER", "")
	t.Setenv("BOOKS_DB", "")
	t.Setenv("BOOKS_TOKEN", "fictional")
	if _, _, err := runCLI(t, "init", dir, "--config", profile); err != nil {
		t.Fatal(err)
	}

	var requests atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/verify", func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_ = json.NewEncoder(w).Encode(ledger.VerifyReport{Healthy: false})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	server := []string{"--server", srv.URL}
	for _, tc := range []struct {
		name, config, envDB string
		flags               []string
		wantRequests        int32
		wantExit            errfmt.ExitCode
	}{
		{"remote only", os.DevNull, "", server, 1, errfmt.ExitInvariantViolation},
		{"server over profile", profile, "", server, 1, errfmt.ExitInvariantViolation},
		{"server over env", os.DevNull, db, server, 1, errfmt.ExitInvariantViolation},
		{"server over both", profile, db, server, 1, errfmt.ExitInvariantViolation},
		{"profile", profile, "", nil, 0, errfmt.ExitOK},
		{"env", os.DevNull, db, nil, 0, errfmt.ExitOK},
		{"both", profile, db, nil, 0, errfmt.ExitOK},
		{"explicit db", profile, db, []string{"--db", db, "--server", srv.URL}, 0, errfmt.ExitOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("BOOKS_DB", tc.envDB)
			requests.Store(0)
			args := []string{"verify", "--config", tc.config, "--json", "--results-only"}
			out, _, err := runCLI(t, append(args, tc.flags...)...)
			var report struct{ Healthy *bool }
			if decodeErr := json.Unmarshal([]byte(out), &report); decodeErr != nil {
				t.Fatalf("decode verify report: %v", decodeErr)
			}
			if got := requests.Load(); got != tc.wantRequests || errfmt.CodeOf(err) != tc.wantExit ||
				report.Healthy == nil || *report.Healthy != (tc.wantExit == errfmt.ExitOK) {
				t.Fatalf("requests=%d exit=%d report=%s", got, errfmt.CodeOf(err), out)
			}
		})
	}
}

func TestInitRespectsExplicitDBFlag(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "custom.db")
	cfgPath := filepath.Join(tmp, "empty.toml")
	out, _, err := runCLI(t, "--config", cfgPath, "--db", dbPath, "init", "--json")
	if err != nil {
		t.Fatalf("books --db <path> init failed: %v out=%s", err, out)
	}
	if _, statErr := os.Stat(dbPath); statErr != nil {
		t.Fatalf("expected custom db to be created at %s: %v", dbPath, statErr)
	}
}
