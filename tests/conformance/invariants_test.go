package conformance_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/store"
)

const genesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

type dbFixture struct {
	name string
	open func(t *testing.T) *store.DB
}

func TestDualDBAccountingInvariants(t *testing.T) {
	fixtures := []dbFixture{
		{
			name: "sqlite",
			open: openSQLiteFixture,
		},
		{
			name: "postgres",
			open: openPostgresFixture,
		},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			db := fx.open(t)
			if db == nil {
				return
			}
			runConformanceSuite(t, db)
		})
	}
}

func openSQLiteFixture(t *testing.T) *store.DB {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "conformance.db")
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}
	return db
}

// openPostgresFixture connects either to BOOKS_TEST_POSTGRES_URL (CI) or starts an
// ephemeral, host-isolated local PostgreSQL instance over a chmod-0700 Unix socket
// with listen_addresses=” (zero TCP listeners, zero exposure to other local users).
func openPostgresFixture(t *testing.T) *store.DB {
	t.Helper()
	ctx := context.Background()

	if envURL := strings.TrimSpace(os.Getenv("BOOKS_TEST_POSTGRES_URL")); envURL != "" {
		db, err := store.Open(ctx, envURL)
		if err != nil {
			t.Fatalf("open BOOKS_TEST_POSTGRES_URL: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		// Reset public schema cleanly for test isolation.
		if _, err := db.SQL.ExecContext(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public;"); err != nil {
			t.Fatalf("reset postgres schema: %v", err)
		}
		if err := db.Migrate(ctx); err != nil {
			t.Fatalf("migrate postgres: %v", err)
		}
		return db
	}

	initdbBin, err1 := exec.LookPath("initdb")
	pgBin, err2 := exec.LookPath("postgres")
	if err1 != nil || err2 != nil {
		t.Skip("postgres/initdb not installed and BOOKS_TEST_POSTGRES_URL unset; skipping local postgres conformance")
		return nil
	}

	rootDir, err := os.MkdirTemp("", "openbooks-pg-*")
	if err != nil {
		t.Fatalf("mktemp: %v", err)
	}
	if err := os.Chmod(rootDir, 0o700); err != nil {
		t.Fatalf("chmod 0700: %v", err)
	}
	dataDir := filepath.Join(rootDir, "data")
	sockDir := filepath.Join(rootDir, "sock")
	if err := os.Mkdir(sockDir, 0o700); err != nil {
		t.Fatalf("mkdir sock: %v", err)
	}

	pgUser := "postgres"
	if u, uErr := user.Current(); uErr == nil && u.Username != "" {
		pgUser = u.Username
	}

	initCmd := exec.Command(initdbBin, "-D", dataDir, "--no-locale", "-E", "UTF8", "-U", pgUser, "-A", "peer")
	if out, err := initCmd.CombinedOutput(); err != nil {
		_ = os.RemoveAll(rootDir)
		t.Fatalf("initdb failed: %v\n%s", err, out)
	}

	pgLogPath := filepath.Join(rootDir, "postgres.log")
	pgLogFile, err := os.Create(pgLogPath)
	if err != nil {
		_ = os.RemoveAll(rootDir)
		t.Fatalf("create pg log: %v", err)
	}

	pgCmd := exec.Command(pgBin,
		"-D", dataDir,
		"-c", "listen_addresses=",
		"-k", sockDir,
		"-c", "fsync=off",
		"-c", "synchronous_commit=off",
	)
	pgCmd.Stdout = pgLogFile
	pgCmd.Stderr = pgLogFile
	if err := pgCmd.Start(); err != nil {
		_ = pgLogFile.Close()
		_ = os.RemoveAll(rootDir)
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() {
		_ = pgCmd.Process.Signal(os.Interrupt)
		_, _ = pgCmd.Process.Wait()
		_ = pgLogFile.Close()
		_ = os.RemoveAll(rootDir)
	})

	// Connect strictly over the private 0700 Unix domain socket directory using peer auth.
	dsn := fmt.Sprintf("postgres://%s@/postgres?host=%s&sslmode=disable", pgUser, sockDir)
	var db *store.DB
	var lastErr error
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var openErr error
		db, openErr = store.Open(ctx, dsn)
		if openErr == nil {
			break
		}
		lastErr = openErr
		time.Sleep(100 * time.Millisecond)
	}
	if db == nil {
		logBytes, _ := os.ReadFile(pgLogPath)
		t.Fatalf("ephemeral postgres did not accept connections on %s within 10s (lastErr=%v)\n%s", sockDir, lastErr, string(logBytes))
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate ephemeral postgres: %v", err)
	}
	return db
}

func runConformanceSuite(t *testing.T, db *store.DB) {
	ctx := context.Background()

	// 1. Migration idempotency.
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate() should be idempotent: %v", err)
	}
	applied, err := db.AppliedMigrations(ctx)
	if err != nil {
		t.Fatalf("AppliedMigrations: %v", err)
	}
	if len(applied) < 2 {
		t.Fatalf("expected >=2 applied migrations, got %v", applied)
	}

	// Seed parent entity (Example Holdings) + wholly-owned subsidiary (Example Services) + 2 accounts.
	now := time.Now().UTC().Format(time.RFC3339)
	holdingsID := domain.NewID().String()
	servicesID := domain.NewID().String()
	execMust(t, db,
		`INSERT INTO entities (id, slug, legal_name, country, entity_kind, entity_type, tax_form, functional_currency, default_basis, created_at)
		 VALUES (?, ?, ?, 'US', 'operating', 'ccorp', '1120', 'USD', 'accrual', ?)`,
		holdingsID, "example-holdings", "Example Holdings, Inc.", now,
	)
	execMust(t, db,
		`INSERT INTO entities (id, slug, legal_name, country, entity_kind, entity_type, tax_form, parent_entity_id, ownership_bps, consolidation_method, functional_currency, default_basis, created_at)
		 VALUES (?, ?, ?, 'US', 'operating', 'smllc', 'disregarded_sub', ?, 10000, 'full', 'USD', 'accrual', ?)`,
		servicesID, "example-services", "Example Services LLC", holdingsID, now,
	)

	cashAcctID := domain.NewID().String()
	revAcctID := domain.NewID().String()
	execMust(t, db,
		`INSERT INTO accounts (id, entity_id, code, name, account_type, sub_type, currency, created_at)
		 VALUES (?, ?, '1000', 'Operating Cash', 'asset', 'bank', 'USD', ?)`,
		cashAcctID, holdingsID, now,
	)
	execMust(t, db,
		`INSERT INTO accounts (id, entity_id, code, name, account_type, sub_type, currency, created_at)
		 VALUES (?, ?, '4000', 'Consulting Revenue', 'revenue', 'other', 'USD', ?)`,
		revAcctID, holdingsID, now,
	)

	// 2. Direct insert with status='posted' must be blocked by DB trigger.
	t.Run("block_direct_posted_insert", func(t *testing.T) {
		err := execRaw(db,
			`INSERT INTO journal_entries (id, entity_id, entry_number, entry_date, status, entry_kind, description, created_at)
			 VALUES (?, ?, 999, '2026-12-30', 'posted', 'standard', 'Illegal direct post', ?)`,
			domain.NewID().String(), holdingsID, now,
		)
		if err == nil {
			t.Fatal("expected trigger to reject direct INSERT with status='posted'")
		}
	})

	// 3. Unbalanced draft cannot transition to posted.
	t.Run("block_unbalanced_post", func(t *testing.T) {
		jeID := domain.NewID().String()
		execMust(t, db,
			`INSERT INTO journal_entries (id, entity_id, entry_number, entry_date, status, entry_kind, description, created_at)
			 VALUES (?, ?, 1, '2026-12-30', 'draft', 'standard', 'Unbalanced test', ?)`,
			jeID, holdingsID, now,
		)
		execMust(t, db,
			`INSERT INTO journal_lines (id, entity_id, journal_entry_id, line_no, account_id, direction, currency, amount_minor, fx_rate_nanos, fx_rate_date, fx_rate_source, functional_amount_minor)
			 VALUES (?, ?, ?, 1, ?, 'debit', 'USD', 10000, 1000000000, '2026-12-30', 'identity', 10000)`,
			domain.NewID().String(), holdingsID, jeID, cashAcctID,
		)
		execMust(t, db,
			`INSERT INTO journal_lines (id, entity_id, journal_entry_id, line_no, account_id, direction, currency, amount_minor, fx_rate_nanos, fx_rate_date, fx_rate_source, functional_amount_minor)
			 VALUES (?, ?, ?, 2, ?, 'credit', 'USD', 5000, 1000000000, '2026-12-30', 'identity', 5000)`,
			domain.NewID().String(), holdingsID, jeID, revAcctID,
		)
		if err := execRaw(db, `UPDATE journal_entries SET status = 'posted', posted_at = ? WHERE id = ?`, now, jeID); err == nil {
			t.Fatal("expected trigger to reject unbalanced journal entry post")
		}
	})

	// 4. Single-line draft cannot transition to posted.
	t.Run("block_single_line_post", func(t *testing.T) {
		jeID := domain.NewID().String()
		execMust(t, db,
			`INSERT INTO journal_entries (id, entity_id, entry_number, entry_date, status, entry_kind, description, created_at)
			 VALUES (?, ?, 2, '2026-12-30', 'draft', 'standard', 'One-liner', ?)`,
			jeID, holdingsID, now,
		)
		execMust(t, db,
			`INSERT INTO journal_lines (id, entity_id, journal_entry_id, line_no, account_id, direction, currency, amount_minor, fx_rate_nanos, fx_rate_date, fx_rate_source, functional_amount_minor)
			 VALUES (?, ?, ?, 1, ?, 'debit', 'USD', 10000, 1000000000, '2026-12-30', 'identity', 10000)`,
			domain.NewID().String(), holdingsID, jeID, cashAcctID,
		)
		if err := execRaw(db, `UPDATE journal_entries SET status = 'posted', posted_at = ? WHERE id = ?`, now, jeID); err == nil {
			t.Fatal("expected trigger to reject single-line post")
		}
	})

	// 5. Balanced entry posts cleanly, then becomes strictly immutable except reconciliation clearing.
	t.Run("balanced_post_and_immutability", func(t *testing.T) {
		jeID := domain.NewID().String()
		line1ID := domain.NewID().String()
		line2ID := domain.NewID().String()
		execMust(t, db,
			`INSERT INTO journal_entries (id, entity_id, entry_number, entry_date, status, entry_kind, description, created_at)
			 VALUES (?, ?, 3, '2026-12-15', 'draft', 'standard', 'Client payment EUR->USD', ?)`,
			jeID, holdingsID, now,
		)
		// Multi-currency balanced in functional USD ($108.50) with EUR native (100.00 EUR @ 1.085).
		execMust(t, db,
			`INSERT INTO journal_lines (id, entity_id, journal_entry_id, line_no, account_id, direction, currency, amount_minor, fx_rate_nanos, fx_rate_date, fx_rate_source, functional_amount_minor)
			 VALUES (?, ?, ?, 1, ?, 'debit', 'EUR', 10000, 1085000000, '2026-12-15', 'ecb', 10850)`,
			line1ID, holdingsID, jeID, cashAcctID,
		)
		execMust(t, db,
			`INSERT INTO journal_lines (id, entity_id, journal_entry_id, line_no, account_id, direction, currency, amount_minor, fx_rate_nanos, fx_rate_date, fx_rate_source, functional_amount_minor)
			 VALUES (?, ?, ?, 2, ?, 'credit', 'USD', 10850, 1000000000, '2026-12-15', 'identity', 10850)`,
			line2ID, holdingsID, jeID, revAcctID,
		)
		execMust(t, db, `UPDATE journal_entries SET status = 'posted', posted_by = 'owner:jordan', posted_at = ? WHERE id = ?`, now, jeID)

		// Posted entry cannot be updated or deleted.
		if err := execRaw(db, `UPDATE journal_entries SET description = 'tampered' WHERE id = ?`, jeID); err == nil {
			t.Fatal("expected trigger to block UPDATE on posted journal_entry")
		}
		if err := execRaw(db, `DELETE FROM journal_entries WHERE id = ?`, jeID); err == nil {
			t.Fatal("expected trigger to block DELETE on posted journal_entry")
		}
		// Posted line cannot have financial columns modified, deleted, or new lines appended.
		if err := execRaw(db, `UPDATE journal_lines SET amount_minor = 99999 WHERE id = ?`, line1ID); err == nil {
			t.Fatal("expected trigger to block UPDATE on posted line financial field")
		}
		if err := execRaw(db, `DELETE FROM journal_lines WHERE id = ?`, line1ID); err == nil {
			t.Fatal("expected trigger to block DELETE on posted line")
		}
		if err := execRaw(db,
			`INSERT INTO journal_lines (id, entity_id, journal_entry_id, line_no, account_id, direction, currency, amount_minor, fx_rate_nanos, fx_rate_date, fx_rate_source, functional_amount_minor)
			 VALUES (?, ?, ?, 3, ?, 'debit', 'USD', 100, 1000000000, '2026-12-15', 'identity', 100)`,
			domain.NewID().String(), holdingsID, jeID, cashAcctID,
		); err == nil {
			t.Fatal("expected trigger to block INSERT on posted entry")
		}
		// Non-financial reconciliation clearing IS allowed on a posted line.
		execMust(t, db, `UPDATE journal_lines SET reconciliation_id = ?, cleared_at = ? WHERE id = ?`, domain.NewID().String(), now, line1ID)
	})

	// 6. Period locks: soft_close allows only is_adjusting=1; hard_close blocks all <= lock date.
	t.Run("period_locks_soft_and_hard_close", func(t *testing.T) {
		softLockID := domain.NewID().String()
		execMust(t, db,
			`INSERT INTO period_locks (id, entity_id, lock_through_date, mode, locked_by, locked_at, reason)
			 VALUES (?, ?, '2026-11-30', 'soft_close', 'owner:jordan', ?, 'November soft close')`,
			softLockID, holdingsID, now,
		)

		// Regular entry in locked November must fail.
		normalJE := stageBalancedEntry(t, db, holdingsID, 10, "2026-11-20", 0, cashAcctID, revAcctID, now)
		if err := execRaw(db, `UPDATE journal_entries SET status = 'posted', posted_at = ? WHERE id = ?`, now, normalJE); err == nil {
			t.Fatal("expected soft_close to reject non-adjusting entry dated <= 2026-11-30")
		}

		// CPA adjusting entry (is_adjusting=1) in soft_close period must succeed.
		aje := stageBalancedEntry(t, db, holdingsID, 11, "2026-11-30", 1, cashAcctID, revAcctID, now)
		execMust(t, db, `UPDATE journal_entries SET status = 'posted', posted_at = ? WHERE id = ?`, now, aje)

		// Add hard_close through 2026-10-31: even CPA adjusting entries must fail.
		execMust(t, db,
			`INSERT INTO period_locks (id, entity_id, lock_through_date, mode, locked_by, locked_at, reason)
			 VALUES (?, ?, '2026-10-31', 'hard_close', 'owner:jordan', ?, 'October hard close')`,
			domain.NewID().String(), holdingsID, now,
		)
		blockedAJE := stageBalancedEntry(t, db, holdingsID, 12, "2026-10-31", 1, cashAcctID, revAcctID, now)
		if err := execRaw(db, `UPDATE journal_entries SET status = 'posted', posted_at = ? WHERE id = ?`, now, blockedAJE); err == nil {
			t.Fatal("expected hard_close to reject even adjusting entries dated <= 2026-10-31")
		}
	})

	// 7. Audit events hash chain + strict append-only immutability.
	t.Run("audit_hash_chain_immutability", func(t *testing.T) {
		h1 := sha256Hex(genesisHash + "|row1")
		id1 := domain.NewID().String()
		execMust(t, db,
			`INSERT INTO audit_events (seq, id, entity_id, actor_id, actor_role, action, resource_type, resource_id, prev_hash, row_hash, created_at)
			 VALUES (1, ?, ?, 'owner:jordan', 'owner', 'entity.create', 'entity', ?, ?, ?, ?)`,
			id1, holdingsID, holdingsID, genesisHash, h1, now,
		)

		// Broken prev_hash must be rejected.
		if err := execRaw(db,
			`INSERT INTO audit_events (seq, id, entity_id, actor_id, actor_role, action, resource_type, resource_id, prev_hash, row_hash, created_at)
			 VALUES (2, ?, ?, 'owner:jordan', 'owner', 'account.create', 'account', ?, ?, ?, ?)`,
			domain.NewID().String(), holdingsID, cashAcctID, "badhash", sha256Hex("bad"), now,
		); err == nil {
			t.Fatal("expected trigger to reject broken prev_hash on audit_events")
		}

		// Valid linked row 2 succeeds.
		h2 := sha256Hex(h1 + "|row2")
		execMust(t, db,
			`INSERT INTO audit_events (seq, id, entity_id, actor_id, actor_role, action, resource_type, resource_id, prev_hash, row_hash, created_at)
			 VALUES (2, ?, ?, 'owner:jordan', 'owner', 'account.create', 'account', ?, ?, ?, ?)`,
			domain.NewID().String(), holdingsID, cashAcctID, h1, h2, now,
		)

		// UPDATE and DELETE on audit_events must be rejected.
		if err := execRaw(db, `UPDATE audit_events SET action = 'forged' WHERE seq = 1`); err == nil {
			t.Fatal("expected trigger to reject UPDATE on audit_events")
		}
		if err := execRaw(db, `DELETE FROM audit_events WHERE seq = 2`); err == nil {
			t.Fatal("expected trigger to reject DELETE on audit_events")
		}
	})
}

func stageBalancedEntry(t *testing.T, db *store.DB, entityID string, num int64, date string, isAdjusting int, acct1, acct2, now string) string {
	t.Helper()
	jeID := domain.NewID().String()
	execMust(t, db,
		`INSERT INTO journal_entries (id, entity_id, entry_number, entry_date, status, entry_kind, is_adjusting, description, created_at)
		 VALUES (?, ?, ?, ?, 'draft', 'standard', ?, 'Test balanced', ?)`,
		jeID, entityID, num, date, isAdjusting, now,
	)
	execMust(t, db,
		`INSERT INTO journal_lines (id, entity_id, journal_entry_id, line_no, account_id, direction, currency, amount_minor, fx_rate_nanos, fx_rate_date, fx_rate_source, functional_amount_minor)
		 VALUES (?, ?, ?, 1, ?, 'debit', 'USD', 25000, 1000000000, ?, 'identity', 25000)`,
		domain.NewID().String(), entityID, jeID, acct1, date,
	)
	execMust(t, db,
		`INSERT INTO journal_lines (id, entity_id, journal_entry_id, line_no, account_id, direction, currency, amount_minor, fx_rate_nanos, fx_rate_date, fx_rate_source, functional_amount_minor)
		 VALUES (?, ?, ?, 2, ?, 'credit', 'USD', 25000, 1000000000, ?, 'identity', 25000)`,
		domain.NewID().String(), entityID, jeID, acct2, date,
	)
	return jeID
}

func execRaw(db *store.DB, query string, args ...any) error {
	_, err := db.SQL.ExecContext(context.Background(), db.Rebind(query), args...)
	return err
}

func execMust(t *testing.T, db *store.DB, query string, args ...any) {
	t.Helper()
	if err := execRaw(db, query, args...); err != nil {
		t.Fatalf("exec %q failed: %v", query, err)
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
