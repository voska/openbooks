package conformance_test

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"testing/quick"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

const (
	reversalVersion = "common/0008_single_reversal.sql"
	reversalIndex   = "idx_journal_entries_reverses_entry_id"
)

func TestDualDBSingleReversalMigration(t *testing.T) {
	for _, fx := range []dbFixture{
		{name: "sqlite", open: openSQLiteFixture},
		{name: "postgres", open: openPostgresFixture},
	} {
		for _, scenario := range []string{"fresh", "duplicates", "upgrade"} {
			t.Run(fx.name+"/"+scenario, func(t *testing.T) {
				db := fx.open(t)
				if scenario != "fresh" {
					// Recreate 0007 on an empty fixture, before posting any entries.
					execMust(t, db, "DROP INDEX IF EXISTS "+reversalIndex)
					execMust(t, db, "DELETE FROM schema_migrations WHERE version = ?", reversalVersion)
				}
				checkSingleReversal(t, db, scenario == "duplicates")
			})
		}
	}
}

func checkSingleReversal(t *testing.T, db *store.DB, duplicates bool) {
	ctx := t.Context()
	svc := ledger.New(db)
	owner := auth.LocalOwnerActor("jordan")
	entity, err := svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug: "example", LegalName: "Example Inc.", EntityType: domain.EntityTypeCCorp,
		TaxForm: domain.TaxForm1120, DefaultBasis: domain.BasisAccrual, SeedDefaultChart: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var original ledger.JournalEntry
	for i := range 2 {
		original, err = svc.PostEntry(ctx, owner, entity.Slug, ledger.PostEntryInput{
			EntryDate: "2026-12-01", Description: "Example sale",
			Lines: []ledger.JournalLineInput{
				{AccountCode: "1000", Direction: domain.DirectionDebit, Amount: "10.00"},
				{AccountCode: "4000", Direction: domain.DirectionCredit, Amount: "10.00"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 && !duplicates {
			break
		}
		if _, err := svc.ReverseEntry(ctx, owner, entity.Slug, original.ID, "", "Correction"); err != nil {
			t.Fatal(err)
		}
	}

	insert := func(number int64) error {
		return execRaw(db, `INSERT INTO journal_entries
			(id, entity_id, entry_number, entry_date, description, reverses_entry_id, created_at)
			VALUES (?, ?, ?, '2026-12-02', 'Another reversal', ?, ?)`,
			domain.NewID().String(), entity.ID, number, original.ID, original.CreatedAt)
	}
	var otherID, legacyID string
	if !duplicates {
		otherID, legacyID = seedLegacyReversal(t, db, original)
	} else if err := insert(5); err != nil {
		t.Fatal(err)
	}
	tables := []string{"journal_entries", "journal_lines", "audit_events"}
	for _, table := range tables {
		execMust(t, db, "CREATE TEMP TABLE prior_"+table+" AS SELECT * FROM "+table)
	}

	err = db.Migrate(ctx)
	if duplicates {
		if !isReversalConflict(db, err) {
			t.Fatalf("expected duplicate links to stop migration, got %v", err)
		}
	} else {
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx); err != nil {
			t.Fatalf("repeat migration: %v", err)
		}
	}

	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := db.SQL.QueryRowContext(ctx, db.Rebind(query), args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, table := range tables {
		before := "SELECT * FROM prior_" + table
		after := "SELECT * FROM " + table
		for _, diff := range []string{before + " EXCEPT " + after, after + " EXCEPT " + before} {
			if count("SELECT count(*) FROM ("+diff+") AS changes") != 0 {
				t.Fatalf("migration changed %s", table)
			}
		}
		t.Logf("%s unchanged (%d rows)", table, count("SELECT count(*) FROM "+table))
	}
	if count("SELECT count(*) FROM journal_entries WHERE reverses_entry_id IS NULL") != 2 ||
		count("SELECT count(DISTINCT reverses_entry_id) FROM journal_entries") != 2 {
		t.Fatal("expected two originals with separate reversals")
	}
	const linkCount = "SELECT count(*) FROM journal_entries WHERE entity_id = ? AND reverses_entry_id = ?"
	if !duplicates {
		if _, err := svc.ReverseEntry(ctx, owner, entity.Slug, original.ID, "", "Correction"); err != nil {
			t.Fatalf("reverse in A with a posted link in B: %v", err)
		}
		_, err := svc.ReverseEntry(ctx, owner, entity.Slug, original.ID, "", "Repeat")
		if coded, ok := errors.AsType[*errfmt.CodedError](err); !ok || coded.Code != "already_reversed" {
			t.Fatalf("expected already_reversed in A, got %v", err)
		}
		// A new ID and unused number leave only the original link in conflict.
		if err := quick.Check(func(n uint32) bool {
			err := insert(int64(n) + 5)
			if !isReversalConflict(db, err) {
				t.Logf("expected reversal uniqueness violation, got %v", err)
				return false
			}
			return true
		}, nil); err != nil {
			t.Fatal(err)
		}
		if count(linkCount, otherID, original.ID) != 1 ||
			count(linkCount+" AND id = ? AND status = 'posted'", otherID, original.ID, legacyID) != 1 {
			t.Fatal("missing original posted link in B")
		}
		t.Log("A reversed once, repeat already_reversed, B retained its posted link")
	}
	links := count(linkCount, entity.ID, original.ID)
	versions := count("SELECT count(*) FROM schema_migrations WHERE version = ?", reversalVersion)
	indexQuery := "SELECT sql FROM sqlite_schema WHERE type = 'index' AND name = ?"
	if db.Dialect == store.DialectPostgres {
		indexQuery = `SELECT CASE WHEN indisvalid THEN pg_get_indexdef(indexrelid) ELSE 'INVALID' END
			FROM pg_index WHERE indexrelid = to_regclass(?)`
	}
	var definition string
	err = db.SQL.QueryRowContext(ctx, db.Rebind(indexQuery), reversalIndex).Scan(&definition)
	t.Logf("A links to original=%d migration records=%d index=%q", links, versions, definition)
	if duplicates {
		if links != 2 || versions != 0 || !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("expected rollback without an index: %v", err)
		}
		return
	}
	if err != nil || links != 1 || versions != 1 {
		t.Fatalf("expected one reversal, migration and index: %v", err)
	}
	want := "CREATE UNIQUE INDEX " + reversalIndex + " ON journal_entries(entity_id, reverses_entry_id) WHERE reverses_entry_id IS NOT NULL"
	if db.Dialect == store.DialectPostgres {
		want = "CREATE UNIQUE INDEX " + reversalIndex + " ON public.journal_entries USING btree (entity_id, reverses_entry_id) WHERE (reverses_entry_id IS NOT NULL)"
	}
	if strings.Join(strings.Fields(definition), " ") != want {
		t.Fatalf("unexpected index definition: %s", definition)
	}
}

// seedLegacyReversal posts an entry in a second entity linked to original, without relying on public posting accepting it.
func seedLegacyReversal(t *testing.T, db *store.DB, original ledger.JournalEntry) (otherID, legacyID string) {
	t.Helper()
	otherID = domain.NewID().String()
	cash, revenue := domain.NewID().String(), domain.NewID().String()
	execMust(t, db, "INSERT INTO entities (id, slug, legal_name, created_at) VALUES (?, 'other', 'Other LLC', ?)", otherID, original.CreatedAt)
	execMust(t, db, `INSERT INTO accounts (id, entity_id, code, name, account_type, created_at)
		VALUES (?, ?, '1000', 'Cash', 'asset', ?), (?, ?, '4000', 'Sales', 'revenue', ?)`,
		cash, otherID, original.CreatedAt, revenue, otherID, original.CreatedAt)
	legacyID = stageBalancedEntry(t, db, otherID, 1, original.EntryDate, 0, cash, revenue, original.CreatedAt)
	execMust(t, db, `UPDATE journal_entries SET reverses_entry_id = ?, status = 'posted', posted_at = created_at WHERE id = ?`, original.ID, legacyID)
	return otherID, legacyID
}

func isReversalConflict(db *store.DB, err error) bool {
	if db.Dialect == store.DialectPostgres {
		pg, ok := errors.AsType[*pgconn.PgError](err)
		return ok && pg.Code == "23505" && pg.ConstraintName == reversalIndex
	}
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: journal_entries.entity_id, journal_entries.reverses_entry_id")
}
