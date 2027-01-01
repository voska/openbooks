package conformance_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/voska/openbooks/internal/adapters"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

// TestDualDBMilestone5 proves penny-exact 12-period schedules (rev-rec/depreciation),
// period-end auto-reversing unrealized FX revaluations, and 18-currency
// ledger integrity on BOTH SQLite and PostgreSQL.
func TestDualDBMilestone5(t *testing.T) {
	fixtures := []dbFixture{
		{name: "sqlite", open: openSQLiteFixture},
		{name: "postgres", open: openPostgresFixture},
	}
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			db := fx.open(t)
			if db == nil {
				return
			}
			runMilestone5Conformance(t, db)
		})
	}
}

func runMilestone5Conformance(t *testing.T, db *store.DB) {
	ctx := context.Background()
	svc := ledger.New(db)
	owner := auth.LocalOwnerActor("jordan")

	if _, err := svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug:             "example-trading",
		LegalName:        "Example Trading, Inc.",
		EntityType:       domain.EntityTypeCCorp,
		TaxForm:          domain.TaxForm1120,
		DefaultBasis:     domain.BasisAccrual,
		SeedDefaultChart: true,
	}); err != nil {
		t.Fatalf("create entity: %v", err)
	}

	// 1. Penny-exact 12-month Deferred Revenue Recognition schedule ($1,000.00 / 12 = 11 * $83.33 + 1 * $83.37 = $1,000.00)!
	// Book $1,000.00 deferred revenue first.
	if _, err := svc.PostEntry(ctx, owner, "example-trading", ledger.PostEntryInput{
		EntryDate:   "2026-01-01",
		Description: "Annual subscription prepayment",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1000", Direction: domain.DirectionDebit, Amount: "1000.00"},
			{AccountCode: "2300", Direction: domain.DirectionCredit, Amount: "1000.00"},
		},
	}); err != nil {
		t.Fatalf("book deferred rev: %v", err)
	}
	sched, err := svc.CreateSchedule(ctx, owner, "example-trading", ledger.CreateScheduleInput{
		Name:              "Annual Rev-Rec 2026",
		ScheduleKind:      "rev_rec",
		DebitAccountCode:  "2300",
		CreditAccountCode: "4100",
		TotalAmount:       "1000.00",
		TotalPeriods:      12,
		StartDate:         "2026-01-31",
	})
	if err != nil {
		t.Fatalf("CreateSchedule: %v", err)
	}

	var totalAmort int64
	for m := 1; m <= 12; m++ {
		pKey := fmt.Sprintf("2026-%02d", m)
		runDate := fmt.Sprintf("2026-%02d-28", m)
		run, err := svc.RunSchedulePeriod(ctx, owner, "example-trading", sched.ID, pKey, runDate)
		if err != nil {
			t.Fatalf("RunSchedulePeriod %s: %v", pKey, err)
		}
		totalAmort += run.Amount.AmountMinor
		if m < 12 && run.Amount.AmountMinor != 8333 {
			t.Fatalf("period %d expected 8333, got %d", m, run.Amount.AmountMinor)
		}
		if m == 12 && run.Amount.AmountMinor != 8337 {
			t.Fatalf("final period 12 expected 8337 (exact penny remainder), got %d", run.Amount.AmountMinor)
		}
		// Idempotent replay on same period_key must return identical run ID without double-posting.
		replay, err := svc.RunSchedulePeriod(ctx, owner, "example-trading", sched.ID, pKey, runDate)
		if err != nil || replay.ID != run.ID {
			t.Fatalf("schedule idempotent replay failed for %s: %+v vs %+v err=%v", pKey, replay, run, err)
		}
	}
	if totalAmort != 100000 {
		t.Fatalf("expected 12-month rev-rec total == $1,000.00 (100000), got %d", totalAmort)
	}

	// Verify 2300 Deferred Revenue cleared to EXACT $0.00 by Dec 31!
	tbYE, err := svc.TrialBalance(ctx, owner, "example-trading", "2026-12-31", false)
	if err != nil || !tbYE.Balanced {
		t.Fatalf("TB YE failed: %+v err=%v", tbYE, err)
	}
	for _, r := range tbYE.Accounts {
		if r.Code == "2300" && r.Net.AmountMinor != 0 {
			t.Fatalf("expected Deferred Revenue (2300) to amortize to $0.00, got %d", r.Net.AmountMinor)
		}
	}

	// 2. Period-end Auto-Reversing Unrealized FX Revaluation!
	// Create EUR Airwallex bank account (1020) and deposit 10,000.00 EUR @ 1.0500 = $10,500.00 USD.
	if _, err := svc.CreateAccount(ctx, owner, "example-trading", ledger.CreateAccountInput{
		Code: "1020", Name: "Airwallex EUR Global Account", AccountType: domain.AccountAsset, SubType: "bank", Currency: "EUR",
	}); err != nil {
		t.Fatalf("create EUR bank account: %v", err)
	}
	if _, err := svc.PostEntry(ctx, owner, "example-trading", ledger.PostEntryInput{
		EntryDate:   "2026-12-10",
		Description: "EUR sales proceeds",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1020", Direction: domain.DirectionDebit, Currency: "EUR", Amount: "10000.00", FXRate: "1.0500"},
			{AccountCode: "4000", Direction: domain.DirectionCredit, Currency: "USD", Amount: "10500.00"},
		},
	}); err != nil {
		t.Fatalf("post EUR deposit: %v", err)
	}

	// Revalue 1020 on 2026-12-31 at closing rate 1.1000 ($11,000 vs $10,500 carrying -> +$500.00 unrealized FX gain, auto-reversed 2027-01-01!).
	reval, err := svc.RunFXRevaluation(ctx, owner, "example-trading", ledger.FXRevaluationInput{
		AccountCode:   "1020",
		AsOfDate:      "2026-12-31",
		ClosingFXRate: "1.1000",
	})
	if err != nil || reval.UnrealizedDelta.AmountMinor != 50000 || reval.RevalEntryID == nil || reval.ReversalEntryID == nil {
		t.Fatalf("RunFXRevaluation unexpected: %+v err=%v", reval, err)
	}
	autoReversal, err := svc.GetEntry(ctx, owner, "example-trading", *reval.ReversalEntryID)
	if err != nil || autoReversal.EntryDate != "2027-01-01" || autoReversal.ReversesEntryID == nil || *autoReversal.ReversesEntryID != *reval.RevalEntryID {
		t.Fatalf("FX auto-reversal is not linked to its revaluation: %+v err=%v", autoReversal, err)
	}
	var fxLinks int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM journal_entries WHERE reverses_entry_id IS NOT NULL`).Scan(&fxLinks); err != nil || fxLinks != 1 {
		t.Fatalf("FX reversal links = %d, want 1, err=%v", fxLinks, err)
	}

	// On 2026-12-31, 1020 carries $11,000.00; on 2027-01-01 (after auto-reversal), 1020 returns cleanly to $10,500.00!
	tbDec31, _ := svc.TrialBalance(ctx, owner, "example-trading", "2026-12-31", false)
	tbJan01, _ := svc.TrialBalance(ctx, owner, "example-trading", "2027-01-01", false)
	findNet := func(tb ledger.TrialBalanceReport, code string) int64 {
		for _, r := range tb.Accounts {
			if r.Code == code {
				return r.Net.AmountMinor
			}
		}
		return 0
	}
	if got := findNet(tbDec31, "1020"); got != 1100000 {
		t.Fatalf("expected 1020 revalued to $11,000.00 on 2026-12-31, got %d", got)
	}
	if got := findNet(tbJan01, "1020"); got != 1050000 {
		t.Fatalf("expected 1020 auto-reversed back to $10,500.00 on 2027-01-01, got %d", got)
	}

	// 3. 18-Currency Scale Stress Test (incl. 0-decimal JPY/KRW/XAF/XOF and 3-decimal KWD!).
	currencies := []struct {
		ccy    domain.Currency
		amount string
		rate   string
	}{
		{"AED", "1000.00", "0.270000000"},
		{"AUD", "500.00", "0.650000000"},
		{"BRL", "2000.00", "0.180000000"},
		{"CAD", "750.00", "0.720000000"},
		{"CHF", "900.00", "1.120000000"},
		{"EUR", "800.00", "1.085000000"},
		{"GBP", "600.00", "1.270000000"},
		{"JPY", "150000", "0.006600000"},
		{"KRW", "1200000", "0.000720000"},
		{"KWD", "250.000", "3.250000000"},
		{"MAD", "3000.00", "0.100000000"},
		{"MXN", "15000.00", "0.055000000"},
		{"NZD", "850.00", "0.600000000"},
		{"SGD", "950.00", "0.750000000"},
		{"THB", "10000.00", "0.029000000"},
		{"USD", "1250.00", ""},
		{"XAF", "500000", "0.001650000"},
		{"XOF", "400000", "0.001650000"},
	}

	for round := range 5 {
		for idx, c := range currencies {
			if _, err := svc.PostEntry(ctx, owner, "example-trading", ledger.PostEntryInput{
				EntryDate:   fmt.Sprintf("2026-06-%02d", (idx%28)+1),
				Description: fmt.Sprintf("Multi-currency booking %s #%d", c.ccy, round),
				Lines: []ledger.JournalLineInput{
					{AccountCode: "1000", Direction: domain.DirectionDebit, Currency: c.ccy, Amount: c.amount, FXRate: c.rate},
					{AccountCode: "4000", Direction: domain.DirectionCredit, Currency: c.ccy, Amount: c.amount, FXRate: c.rate},
				},
			}); err != nil {
				t.Fatalf("post %s round %d failed: %v", c.ccy, round, err)
			}
		}
	}

	bs, err := svc.BalanceSheet(ctx, owner, "example-trading", "2027-01-31")
	if err != nil || !bs.Balanced {
		t.Fatalf("18-currency BalanceSheet unbalanced: %+v err=%v", bs, err)
	}
	vrep, err := svc.Verify(ctx, owner)
	if err != nil || !vrep.Healthy {
		t.Fatalf("18-currency Verify failed: %+v err=%v", vrep, err)
	}
}

func TestBrexAndAirwallexAdapters(t *testing.T) {
	ctx := context.Background()

	brexSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"next_cursor":"b_next","items":[
			{"id":"bx_1","description":"AWS","posted_at_date":"2026-12-05","type":"PURCHASE","merchant":{"raw_descriptor":"AMAZON WEB SERVICES"},"amount":{"amount":45025,"currency":"USD"}}
		]}`))
	}))
	defer brexSrv.Close()
	bc := &adapters.BrexClient{BaseURL: brexSrv.URL, Token: "bx_tok", HTTP: brexSrv.Client()}
	bRecs, bCur, err := bc.FetchCardTransactions(ctx, "")
	if err != nil || len(bRecs) != 1 || bRecs[0].AmountMinor != -45025 || bCur != "b_next" {
		t.Fatalf("Brex adapter failed: recs=%+v cur=%s err=%v", bRecs, bCur, err)
	}

	awSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"has_more":false,"items":[
			{"id":"aw_jpy","source_type":"DEPOSIT","currency":"JPY","amount":150000,"fee":500,"net":149500,"status":"SETTLED","settled_at":"2026-12-06T09:00:00Z","description":"Tokyo customer"},
			{"id":"aw_eur","source_type":"PAYOUT","currency":"EUR","amount":-200.50,"fee":2.00,"net":-202.50,"status":"SETTLED","settled_at":"2026-12-07T09:00:00Z","description":"Paris supplier"}
		]}`))
	}))
	defer awSrv.Close()
	ac := &adapters.AirwallexClient{BaseURL: awSrv.URL, Token: "aw_tok", HTTP: awSrv.Client()}
	aRecs, err := ac.FetchFinancialTransactions(ctx, "", "")
	if err != nil || len(aRecs) != 2 || aRecs[0].Currency != "JPY" || aRecs[0].AmountMinor != 149500 || aRecs[1].Currency != "EUR" || aRecs[1].AmountMinor != -20250 {
		t.Fatalf("Airwallex adapter failed: recs=%+v err=%v", aRecs, err)
	}
}
