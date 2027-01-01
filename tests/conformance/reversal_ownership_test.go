package conformance_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

const reversalSlug = "example"

// reversalBooks holds a posted original in A and a legacy entry in B that links to it.
type reversalBooks struct {
	db                *store.DB
	svc               *ledger.Service
	owner             auth.Actor
	original          ledger.JournalEntry
	otherID, legacyID string
}

func openReversalBooks(t *testing.T, open func(*testing.T) *store.DB) reversalBooks {
	t.Helper()
	db := open(t)
	b := reversalBooks{db: db, svc: ledger.New(db), owner: auth.LocalOwnerActor("jordan")}
	if _, err := b.svc.CreateEntity(t.Context(), b.owner, ledger.CreateEntityInput{
		Slug: reversalSlug, LegalName: "Example Inc.", EntityType: domain.EntityTypeCCorp,
		TaxForm: domain.TaxForm1120, DefaultBasis: domain.BasisAccrual, SeedDefaultChart: true,
	}); err != nil {
		t.Fatal(err)
	}
	var err error
	if b.original, err = b.svc.PostEntry(t.Context(), b.owner, reversalSlug, saleInput()); err != nil {
		t.Fatal(err)
	}
	b.otherID, b.legacyID = seedLegacyReversal(t, db, b.original)
	return b
}

func saleInput() ledger.PostEntryInput {
	return ledger.PostEntryInput{
		EntryDate: "2026-12-01", Description: "Example sale",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1000", Direction: domain.DirectionDebit, Amount: "10.00"},
			{AccountCode: "4000", Direction: domain.DirectionCredit, Amount: "10.00"},
		},
	}
}

// reversalState counts every row a refused or lost request could leave behind.
type reversalState struct{ entries, posted, lines, proposals, pending, audits, linksA, linksB int }

func (b reversalBooks) state(t *testing.T) reversalState {
	t.Helper()
	var s reversalState
	if err := b.db.SQL.QueryRowContext(t.Context(), b.db.Rebind(`SELECT
		(SELECT COUNT(*) FROM journal_entries),
		(SELECT COUNT(*) FROM journal_entries WHERE status = 'posted'),
		(SELECT COUNT(*) FROM journal_lines),
		(SELECT COUNT(*) FROM proposals),
		(SELECT COUNT(*) FROM proposals WHERE status = 'pending'),
		(SELECT COUNT(*) FROM audit_events),
		(SELECT COUNT(*) FROM journal_entries WHERE entity_id = ? AND reverses_entry_id = ?),
		(SELECT COUNT(*) FROM journal_entries WHERE entity_id = ? AND reverses_entry_id = ? AND id = ? AND status = 'posted')`),
		b.original.EntityID, b.original.ID, b.otherID, b.original.ID, b.legacyID,
	).Scan(&s.entries, &s.posted, &s.lines, &s.proposals, &s.pending, &s.audits, &s.linksA, &s.linksB); err != nil {
		t.Fatal(err)
	}
	return s
}

func (b reversalBooks) requireState(t *testing.T, want reversalState) {
	t.Helper()
	if got := b.state(t); got != want {
		t.Fatalf("state = %+v, want %+v", got, want)
	}
	if rep, err := b.svc.Verify(t.Context(), b.owner); err != nil || !rep.Healthy {
		t.Fatalf("Verify: %+v err=%v", rep, err)
	}
}

func requireCode(t *testing.T, err error, exit errfmt.ExitCode, code string) {
	t.Helper()
	if coded, ok := errors.AsType[*errfmt.CodedError](err); !ok || coded.Exit != exit || coded.Code != code {
		t.Fatalf("expected %s (exit %d), got %v", code, exit, err)
	}
}

func TestDualDBReversalLinkRefused(t *testing.T) {
	for _, fx := range []dbFixture{{"sqlite", openSQLiteFixture}, {"postgres", openPostgresFixture}} {
		t.Run(fx.name, func(t *testing.T) {
			ctx := t.Context()
			b := openReversalBooks(t, fx.open)
			const code = "reversal_link_not_allowed"
			agent := auth.Actor{ID: "agent:bookkeeper", Role: domain.RoleAgentProposer, Pack: auth.PackAll}

			keyed := saleInput()
			keyed.IdempotencyKey = "sale-1"
			if _, err := b.svc.PostEntry(ctx, b.owner, reversalSlug, keyed); err != nil {
				t.Fatalf("post without a link: %v", err)
			}
			prop, err := b.svc.ProposeEntry(ctx, agent, reversalSlug, saleInput())
			if err != nil {
				t.Fatalf("propose without a link: %v", err)
			}
			// Turn the clean proposal into one stored before links were refused.
			legacy := saleInput()
			legacy.ReversesEntryID = &b.original.ID
			payload, err := json.Marshal(legacy)
			if err != nil {
				t.Fatal(err)
			}
			execMust(t, b.db, "UPDATE proposals SET payload_json = ? WHERE id = ?", string(payload), prop.ID)
			before := b.state(t)

			for name, link := range map[string]string{
				"empty": "", "same entity": b.original.ID, "other entity": b.legacyID, "missing": domain.NewID().String(),
			} {
				t.Run(name, func(t *testing.T) {
					in := keyed
					in.ReversesEntryID = &link
					_, err := b.svc.PostEntry(ctx, b.owner, reversalSlug, in)
					requireCode(t, err, errfmt.ExitUsage, code)
					_, err = b.svc.PostEntry(ctx, agent, reversalSlug, in)
					requireCode(t, err, errfmt.ExitForbidden, "forbidden_role")
					in.IdempotencyKey, in.IsAdjusting = "", true
					_, err = b.svc.PostEntry(ctx, b.owner, reversalSlug, in)
					requireCode(t, err, errfmt.ExitUsage, code)
					in.IsAdjusting = false
					_, err = b.svc.ProposeEntry(ctx, agent, reversalSlug, in)
					requireCode(t, err, errfmt.ExitUsage, code)
					b.requireState(t, before)
				})
			}

			_, _, err = b.svc.ApproveProposal(ctx, agent, reversalSlug, prop.ID, "")
			requireCode(t, err, errfmt.ExitForbidden, "forbidden_role")
			self := b.owner
			self.ID = agent.ID
			_, _, err = b.svc.ApproveProposal(ctx, self, reversalSlug, prop.ID, "")
			requireCode(t, err, errfmt.ExitForbidden, "self_approval_forbidden")
			_, _, err = b.svc.ApproveProposal(ctx, b.owner, reversalSlug, prop.ID, "")
			requireCode(t, err, errfmt.ExitUsage, code)
			b.requireState(t, before)
			if _, err := b.svc.RejectProposal(ctx, b.owner, reversalSlug, prop.ID, ""); err != nil {
				t.Fatalf("reject the refused proposal: %v", err)
			}
			t.Logf("refused links left %+v unchanged", before)
		})
	}
}

func TestDualDBConcurrentReversal(t *testing.T) {
	for _, fx := range []dbFixture{{"sqlite", openSQLiteFixture}, {"postgres", openPostgresFixture}} {
		t.Run(fx.name, func(t *testing.T) {
			for _, tc := range []struct {
				name string
				run  func(*testing.T, reversalBooks)
			}{
				{"overlap", checkOverlappingReversals},
				{"index_conflict", func(t *testing.T, b reversalBooks) { checkLostReversal(t, b, true, false) }},
				{"number_conflict", func(t *testing.T, b reversalBooks) { checkLostReversal(t, b, true, true) }},
				{"number_conflict_other_entity_link", func(t *testing.T, b reversalBooks) { checkLostReversal(t, b, false, true) }},
			} {
				t.Run(tc.name, func(t *testing.T) { tc.run(t, openReversalBooks(t, fx.open)) })
			}
		})
	}
}

// Both callers pass the duplicate check on their own connection before either transaction starts.
func checkOverlappingReversals(t *testing.T, b reversalBooks) {
	before := b.state(t)
	ready := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	errs := make(chan error, 2)
	for i := range ready {
		client := b.client(t, false, func() {
			close(ready[i])
			select {
			case <-ready[1-i]:
			case <-time.After(10 * time.Second):
				t.Error("the other reversal never reached its transaction")
			}
		})
		go func() {
			_, err := client.ReverseEntry(context.Background(), b.owner, reversalSlug, b.original.ID, "", fmt.Sprintf("caller %d", i))
			errs <- err
		}()
	}
	lost := <-errs
	if other := <-errs; lost == nil {
		lost = other
	} else if other != nil {
		t.Fatalf("both reversals failed: %v and %v", lost, other)
	}
	requireCode(t, lost, errfmt.ExitInvariantViolation, "already_reversed")
	b.requireReversedOnce(t, before)
	t.Log("both callers began before either wrote: one reversal, one already_reversed")
}

// checkLostReversal fixes the order: when reversed, the winner commits between the caller's duplicate
// check and its transaction. When numberTaken, the caller's insert also conflicts on the entry number.
func checkLostReversal(t *testing.T, b reversalBooks, reversed, numberTaken bool) {
	before := b.state(t)
	client := b.client(t, numberTaken, func() {
		if reversed {
			if _, err := b.svc.ReverseEntry(t.Context(), b.owner, reversalSlug, b.original.ID, "", "first"); err != nil {
				t.Errorf("winning reversal: %v", err)
			}
		}
	})
	_, err := client.ReverseEntry(t.Context(), b.owner, reversalSlug, b.original.ID, "", "second")
	// With both conflicts present, SQLite reports the reversal index and PostgreSQL the entry number.
	if numberTaken && (!reversed || b.db.Dialect == store.DialectPostgres) && !strings.Contains(fmt.Sprint(errors.Unwrap(err)), "entry_number") {
		t.Fatalf("expected an entry number conflict, got %v", errors.Unwrap(err))
	}
	if reversed {
		requireCode(t, err, errfmt.ExitInvariantViolation, "already_reversed")
		b.requireReversedOnce(t, before)
		return
	}
	requireCode(t, err, errfmt.ExitInvariantViolation, "already_exists")
	b.requireState(t, before)
	if _, err := b.svc.ReverseEntry(t.Context(), b.owner, reversalSlug, b.original.ID, "", "retry"); err != nil {
		t.Fatalf("reverse after an unrelated conflict: %v", err)
	}
	b.requireReversedOnce(t, before)
}

func (b reversalBooks) requireReversedOnce(t *testing.T, before reversalState) {
	t.Helper()
	want := before
	want.entries++
	want.posted++
	want.lines += 2
	want.audits++
	want.linksA = 1
	b.requireState(t, want)
}

// client opens an independent connection to the same books that runs beforeBegin ahead of each transaction.
func (b reversalBooks) client(t *testing.T, numberTaken bool, beforeBegin func()) *ledger.Service {
	t.Helper()
	db := *b.db
	if db.Dialect == store.DialectSQLite {
		// store.Open sets these on its own connection.
		db.DSN = "file:" + (&url.URL{Path: db.DSN}).EscapedPath() + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	}
	connector := reversalConnector{stagedConnector: stagedConnector{&store.DB{SQL: b.db.SQL, DSN: db.DSN}, beforeBegin}}
	if numberTaken {
		connector.takeNumberIn = b.original.EntityID
	}
	db.SQL = sql.OpenDB(connector)
	db.SQL.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.SQL.Close() })
	return ledger.New(&db)
}

type reversalConnector struct {
	stagedConnector
	takeNumberIn string
}

func (c reversalConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.stagedConnector.Connect(ctx)
	if err != nil || c.takeNumberIn == "" {
		return conn, err
	}
	return numberTakenConn{conn.(stagedConn), c.takeNumberIn}, nil
}

// numberTakenConn uses up the next entry number just before the service inserts its own entry.
type numberTakenConn struct {
	stagedConn
	entityID string
}

func (c numberTakenConn) Prepare(query string) (driver.Stmt, error) {
	if strings.HasPrefix(query, "INSERT INTO journal_entries") {
		_, err := c.Conn.(driver.ExecerContext).ExecContext(context.Background(), fmt.Sprintf(`INSERT INTO journal_entries
			(id, entity_id, entry_number, entry_date, description, created_at)
			SELECT '%s', entity_id, MAX(entry_number) + 1, MAX(entry_date), 'Other entry', MAX(created_at)
			FROM journal_entries WHERE entity_id = '%s' GROUP BY entity_id`, domain.NewID(), c.entityID), nil)
		if err != nil {
			return nil, err
		}
	}
	return c.stagedConn.Prepare(query)
}
