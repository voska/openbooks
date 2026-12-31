package conformance_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

func TestConcurrentPostStagedTransaction(t *testing.T) {
	for _, fx := range []dbFixture{{"sqlite", openSQLiteFixture}, {"postgres", openPostgresFixture}} {
		t.Run(fx.name, func(t *testing.T) {
			db := fx.open(t)
			peer, err := store.Open(t.Context(), db.DSN)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			db.SQL.SetMaxOpenConns(1)
			peer.SQL.SetMaxOpenConns(1)
			checkStagedPosts(t, db, peer)
		})
	}
}

func createStagedSource(t *testing.T, svc *ledger.Service, owner auth.Actor, slug string) ledger.Source {
	t.Helper()
	ctx := t.Context()
	_, err := svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug: slug, LegalName: "Example Studio, LLC", EntityType: domain.EntityTypeSMLLC,
		TaxForm: domain.TaxFormScheduleC, DefaultBasis: domain.BasisCash, SeedDefaultChart: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	src, err := svc.CreateSource(ctx, owner, slug, ledger.CreateSourceInput{
		Name: "checking", Adapter: "mercury", LedgerAccountCode: "1000",
	})
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func checkStagedPosts(t *testing.T, db, peer *store.DB) {
	ctx := t.Context()
	const slug = "example-studio"
	owner := auth.LocalOwnerActor("jordan")
	svc := ledger.New(db)
	src := createStagedSource(t, svc, owner, slug)

	checkState := func(id, status, entryID string, entries, keys int) {
		t.Helper()
		var got [6]int
		err := db.SQL.QueryRowContext(ctx, db.Rebind(`
			SELECT (SELECT COUNT(*) FROM journal_entries),
			       (SELECT COUNT(*) FROM journal_entries WHERE status = 'posted'),
			       (SELECT COUNT(*) FROM journal_lines),
			       (SELECT COUNT(*) FROM idempotency_keys),
			       (SELECT COUNT(*) FROM audit_events WHERE action = 'entry.post'),
			       (SELECT COUNT(*) FROM staged_transactions st
			        LEFT JOIN journal_entries je ON je.id = st.matched_entry_id
			        WHERE st.id = ? AND st.status = ? AND COALESCE(st.matched_entry_id, '') = ?
			          AND (st.matched_entry_id IS NULL OR je.status = 'posted'))`),
			id, status, entryID).Scan(&got[0], &got[1], &got[2], &got[3], &got[4], &got[5])
		want := [6]int{entries, entries, entries * 2, keys, entries, 1}
		if err != nil || got != want {
			t.Fatalf("headers/posted/lines/keys/audits/links = %v, want %v, err=%v", got, want, err)
		}
	}

	const rounds = 6
	rng := rand.New(rand.NewPCG(1, 2))
	var id, winner string
	for round := 1; round <= rounds; round++ {
		_, err := svc.IngestBatch(ctx, owner, slug, src.ID, []ledger.IngestRecord{{
			ExternalID: fmt.Sprintf("settled-%d", round), TransactionDate: "2026-01-11",
			AmountMinor: -1 - rng.Int64N(100000), Currency: "USD",
		}}, "")
		if err != nil {
			t.Fatal(err)
		}
		rows, err := svc.ListStagedTransactions(ctx, owner, slug, "unmatched", 2)
		if err != nil || len(rows) != 1 {
			t.Fatalf("unmatched count=%d, err=%v", len(rows), err)
		}
		id = rows[0].ID
		if _, err := svc.PostStagedTransaction(ctx, owner, slug, id, "missing", "", "", ""); errfmt.CodeOf(err) != errfmt.ExitNotFound {
			t.Fatalf("expected missing account, got %v", err)
		}
		checkState(id, "unmatched", "", round-1, round-1)

		winner = raceStagedPosts(t, db, peer, owner, slug, id)
		checkState(id, "posted", winner, round, round)
	}
	t.Logf("%d rounds with both callers waiting: each added one posted entry and returned one already_posted", rounds)

	if _, err := svc.ReverseEntry(ctx, owner, slug, winner, "", "recategorize"); err != nil {
		t.Fatal(err)
	}
	checkState(id, "unmatched", "", rounds+1, rounds)
	item := ledger.BulkPostStagedItem{StagedID: id, TargetAccountCode: "6200"}
	batch, err := svc.BulkPostStagedTransactions(ctx, owner, slug, ledger.BulkPostStagedInput{
		Items: []ledger.BulkPostStagedItem{item, item},
	})
	if err != nil || batch.PostedCount != 1 || batch.FailedCount != 1 || len(batch.Results) != 2 {
		t.Fatalf("bulk posted=%d failed=%d results=%d err=%v", batch.PostedCount, batch.FailedCount, len(batch.Results), err)
	}
	first, second := batch.Results[0], batch.Results[1]
	if !first.Posted || first.StagedID != id || first.Entry == nil || first.Entry.IdempotencyKey == nil ||
		*first.Entry.IdempotencyKey != "staged:"+id+":r2" || second.Posted || second.StagedID != id ||
		second.Entry != nil || second.Code != "already_posted" {
		t.Fatal("expected a repost with :r2 followed by already_posted")
	}
	checkState(id, "posted", first.Entry.ID, rounds+2, rounds+1)
	t.Log("reversal reopened the row, bulk repost used :r2 and rejected the duplicate")
}

func raceStagedPosts(t *testing.T, db, peer *store.DB, owner auth.Actor, slug, id string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	type result struct {
		entry ledger.JournalEntry
		err   error
	}
	results := make(chan result, 2)
	// Hold each pool's only connection until both service calls are blocked inside database/sql.
	var held []*sql.Conn
	for _, client := range []*store.DB{db, peer} {
		conn, err := client.SQL.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, conn)
		waits := client.SQL.Stats().WaitCount
		go func() {
			entry, err := ledger.New(client).PostStagedTransaction(ctx, owner, slug, id, "6100", "", "", "")
			results <- result{entry, err}
		}()
		for client.SQL.Stats().WaitCount == waits {
			if ctx.Err() != nil {
				t.Fatal("post did not reach the connection barrier")
			}
			time.Sleep(time.Millisecond)
		}
	}
	for _, conn := range held {
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
	}
	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}
	var coded *errfmt.CodedError
	if a.err != nil || a.entry.ID == "" || a.entry.IdempotencyKey == nil || *a.entry.IdempotencyKey != "staged:"+id ||
		errfmt.CodeOf(b.err) != errfmt.ExitInvariantViolation || !errors.As(b.err, &coded) || coded.Code != "already_posted" {
		t.Fatalf("expected one post and one already_posted, got %v and %v", a.err, b.err)
	}
	return a.entry.ID
}

// Let a second connection commit between the first caller's status read and
// its transaction. Both calls use the real driver, in a fixed order without sleeps.
type stagedConnector struct {
	db          *store.DB
	beforeBegin func()
}

func (c stagedConnector) Driver() driver.Driver { return c.db.SQL.Driver() }

func (c stagedConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.Driver().Open(c.db.DSN)
	if err != nil {
		return nil, err
	}
	return stagedConn{conn, c.beforeBegin}, nil
}

type stagedConn struct {
	driver.Conn
	beforeBegin func()
}

func (c stagedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	c.beforeBegin()
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
}

func TestStagedReviewVsPost(t *testing.T) {
	for _, fx := range []dbFixture{{"sqlite", openSQLiteFixture}, {"postgres", openPostgresFixture}} {
		t.Run(fx.name, func(t *testing.T) {
			db := fx.open(t)
			svc := ledger.New(db)
			const slug = "example-studio"
			owner := auth.LocalOwnerActor("jordan")
			src := createStagedSource(t, svc, owner, slug)
			rng := rand.New(rand.NewPCG(3, 4))
			checkRace := func(t *testing.T, winner, loser, code string) {
				ctx := t.Context()
				amount := 1 + rng.Int64N(100000)
				_, err := svc.IngestBatch(ctx, owner, slug, src.ID, []ledger.IngestRecord{{
					ExternalID: t.Name(), TransactionDate: "2026-01-11", AmountMinor: -amount, Currency: "USD",
				}}, "")
				if err != nil {
					t.Fatal(err)
				}
				rows, err := svc.ListStagedTransactions(ctx, owner, slug, "unmatched", 2)
				if err != nil || len(rows) != 1 {
					t.Fatalf("unmatched count=%d, err=%v", len(rows), err)
				}
				id := rows[0].ID
				existing, err := svc.PostEntry(ctx, owner, slug, ledger.PostEntryInput{
					EntryDate: "2026-01-11", Description: "Subscription",
					Lines: []ledger.JournalLineInput{
						{AccountCode: "6100", Direction: domain.DirectionDebit, AmountMinor: &amount, Currency: "USD"},
						{AccountCode: "1000", Direction: domain.DirectionCredit, AmountMinor: &amount, Currency: "USD"},
					},
				})
				if err != nil {
					t.Fatal(err)
				}

				apply := func(client *ledger.Service, action string) (string, error) {
					switch action {
					case "posted":
						entry, err := client.PostStagedTransaction(ctx, owner, slug, id, "6100", "", "", "")
						return entry.ID, err
					case "matched":
						_, err := client.MatchStagedTransaction(ctx, owner, slug, id, existing.ID)
						return existing.ID, err
					default:
						_, err := client.IgnoreStagedTransaction(ctx, owner, slug, id, "duplicate")
						return "", err
					}
				}
				var link string
				won := false
				peer := *db
				peer.SQL = sql.OpenDB(stagedConnector{db, func() {
					won = true
					link, err = apply(svc, winner)
					if err != nil {
						t.Fatalf("winner %s: %v", winner, err)
					}
				}})
				defer peer.Close()
				_, lost := apply(ledger.New(&peer), loser)
				if !won {
					t.Fatal("second caller never ran")
				}
				requireStagedConflict(t, lost, code)
				if winner == "matched" {
					_, err := apply(svc, "ignored")
					requireStagedConflict(t, err, "already_posted")
				}

				var status, entryID string
				var posts int
				wantPosts := 0
				if winner == "posted" {
					wantPosts = 1
				}
				err = db.SQL.QueryRowContext(ctx, db.Rebind(`SELECT status, COALESCE(matched_entry_id, ''),
						(SELECT COUNT(*) FROM journal_entries WHERE idempotency_key = ?)
						FROM staged_transactions WHERE id = ?`), "staged:"+id, id).Scan(&status, &entryID, &posts)
				if err != nil || status != winner || entryID != link || posts != wantPosts {
					t.Fatalf("status=%s link=%q posts=%d, want %s link=%q, err=%v", status, entryID, posts, winner, link, err)
				}
			}

			for _, tc := range []struct{ winner, loser, code string }{
				{"posted", "matched", "already_posted"},
				{"posted", "ignored", "already_posted"},
				{"matched", "posted", "already_posted"},
				{"ignored", "posted", "invalid_staged_status"},
			} {
				t.Run(tc.winner+"_before_"+tc.loser, func(t *testing.T) {
					checkRace(t, tc.winner, tc.loser, tc.code)
				})
			}
		})
	}
}

func requireStagedConflict(t *testing.T, err error, code string) {
	t.Helper()
	var coded *errfmt.CodedError
	if errfmt.CodeOf(err) != errfmt.ExitInvariantViolation || !errors.As(err, &coded) || coded.Code != code {
		t.Errorf("expected %s, got %v", code, err)
	}
}

func TestStagedMatchEntry(t *testing.T) {
	for _, fx := range []dbFixture{{"sqlite", openSQLiteFixture}, {"postgres", openPostgresFixture}} {
		t.Run(fx.name, func(t *testing.T) {
			db := fx.open(t)
			rng := rand.New(rand.NewPCG(5, 6))
			for _, scenario := range []string{"already-reversed", "reverse-first", "match-first", "same-source"} {
				t.Run(scenario, func(t *testing.T) {
					checkStagedMatch(t, db, scenario, 1+rng.Int64N(100000))
				})
			}
		})
	}
}

func checkStagedMatch(t *testing.T, db *store.DB, scenario string, amount int64) {
	ctx := t.Context()
	svc := ledger.New(db)
	owner := auth.LocalOwnerActor("jordan")
	slug := scenario
	src := createStagedSource(t, svc, owner, slug)
	_, err := svc.IngestBatch(ctx, owner, slug, src.ID, []ledger.IngestRecord{
		{ExternalID: "one", TransactionDate: "2026-01-11", AmountMinor: -amount, Currency: "USD"},
		{ExternalID: "two", TransactionDate: "2026-01-11", AmountMinor: -amount, Currency: "USD"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := svc.ListStagedTransactions(ctx, owner, slug, "unmatched", 2)
	if err != nil || len(rows) != 2 {
		t.Fatalf("unmatched count=%d, err=%v", len(rows), err)
	}
	entry, err := svc.PostEntry(ctx, owner, slug, ledger.PostEntryInput{
		EntryDate: "2026-01-11", Description: "Subscription",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "6100", Direction: domain.DirectionDebit, AmountMinor: &amount, Currency: "USD"},
			{AccountCode: "1000", Direction: domain.DirectionCredit, AmountMinor: &amount, Currency: "USD"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	match := func(client *ledger.Service, id string) error {
		_, err := client.MatchStagedTransaction(ctx, owner, slug, id, entry.ID)
		return err
	}
	reverse := func(client *ledger.Service) {
		t.Helper()
		if _, err := client.ReverseEntry(ctx, owner, slug, entry.ID, "", "recategorize"); err != nil {
			t.Fatal(err)
		}
	}
	first, second := rows[0].ID, rows[1].ID
	after := func(winner func()) *ledger.Service {
		peer := *db
		peer.SQL = sql.OpenDB(stagedConnector{db, winner})
		t.Cleanup(func() { _ = peer.Close() })
		return ledger.New(&peer)
	}
	matchFirst := func() {
		if err := match(svc, first); err != nil {
			t.Fatal(err)
		}
	}
	switch scenario {
	case "already-reversed":
		reverse(svc)
		requireStagedConflict(t, match(svc, first), "already_reversed")
	case "reverse-first":
		peer := after(func() { reverse(svc) })
		requireStagedConflict(t, match(peer, first), "already_reversed")
	case "match-first":
		reverse(after(matchFirst))
	case "same-source":
		requireStagedConflict(t, match(after(matchFirst), second), "entry_already_matched")
	}

	rows, err = svc.ListStagedTransactions(ctx, owner, slug, "", 2)
	if err != nil || len(rows) != 2 {
		t.Fatalf("staged count=%d, err=%v", len(rows), err)
	}
	for _, row := range rows {
		if scenario == "same-source" && row.ID == first {
			if row.Status != "matched" || row.MatchedEntryID == nil || *row.MatchedEntryID != entry.ID {
				t.Errorf("first match missing, status=%s link=%v", row.Status, row.MatchedEntryID)
			}
		} else if row.Status != "unmatched" || row.MatchedEntryID != nil {
			t.Errorf("expected unlinked item, status=%s link=%v", row.Status, row.MatchedEntryID)
		}
	}
}
