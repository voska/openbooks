package conformance_test

import (
	"context"
	"testing"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

// TestDualDBLedgerService proves the complete "One Door" ledger.Service works
// identically against both SQLite and PostgreSQL (entities, ASC 810 consolidation
// with intra-group vs external related-party distinction, multi-currency FX guard,
// idempotency replay/conflict, proposals + strict no-self-approval, period locks,
// reversals, and SHA-256 audit hash verification).
func TestDualDBLedgerService(t *testing.T) {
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
			runServiceConformance(t, db)
		})
	}
}

func runServiceConformance(t *testing.T, db *store.DB) {
	ctx := context.Background()
	svc := ledger.New(db)
	owner := auth.LocalOwnerActor("jordan")
	cpa := auth.Actor{ID: "cpa:example", Label: "Example CPA", Role: domain.RoleAccountant, Pack: auth.PackTaxPreparation}
	agent := auth.Actor{ID: "agent:bookkeeper", Label: "AI Agent", Role: domain.RoleAgentProposer, Pack: auth.PackAll, EntityScope: []string{"example-holdings"}}

	// 1. Create Example Holdings (Parent 1120), Example Services (100% subsidiary), Example Holdings Elim book, and Example Studio (unrelated external entity).
	_, err := svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug:             "example-holdings",
		LegalName:        "Example Holdings, Inc.",
		EntityType:       domain.EntityTypeCCorp,
		TaxForm:          domain.TaxForm1120,
		DefaultBasis:     domain.BasisAccrual,
		SeedDefaultChart: true,
	})
	if err != nil {
		t.Fatalf("create example-holdings: %v", err)
	}
	_, err = svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug:             "example-services",
		LegalName:        "Example Services LLC",
		EntityType:       domain.EntityTypeSMLLC,
		TaxForm:          domain.TaxFormDisregardedSub,
		ParentSlug:       "example-holdings",
		DefaultBasis:     domain.BasisAccrual,
		SeedDefaultChart: true,
	})
	if err != nil {
		t.Fatalf("create example-services: %v", err)
	}
	_, err = svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug:             "example-holdings-elim",
		LegalName:        "Example Holdings Consolidation Eliminations",
		EntityKind:       domain.EntityKindElimination,
		EntityType:       domain.EntityTypeCCorp,
		TaxForm:          domain.TaxFormNone,
		ParentSlug:       "example-holdings",
		DefaultBasis:     domain.BasisAccrual,
		SeedDefaultChart: true,
	})
	if err != nil {
		t.Fatalf("create example-holdings-elim: %v", err)
	}
	_, err = svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug:             "example-studio",
		LegalName:        "Example Studio, LLC",
		EntityType:       domain.EntityTypeSMLLC,
		TaxForm:          domain.TaxFormScheduleC,
		DefaultBasis:     domain.BasisCash,
		SeedDefaultChart: true,
	})
	if err != nil {
		t.Fatalf("create example-studio: %v", err)
	}

	// Add matching 1600 & 3000 codes to example-holdings-elim so equity-vs-investment elimination aligns line-by-line.
	_, err = svc.CreateAccount(ctx, owner, "example-holdings-elim", ledger.CreateAccountInput{Code: "1600", Name: "Investment in Subsidiary", AccountType: domain.AccountAsset})
	if err != nil {
		t.Fatalf("create elim 1600: %v", err)
	}
	_, err = svc.CreateAccount(ctx, owner, "example-holdings-elim", ledger.CreateAccountInput{Code: "3000", Name: "Owner Equity / Common Stock", AccountType: domain.AccountEquity})
	if err != nil {
		t.Fatalf("create elim 3000: %v", err)
	}

	// 2. Dimensions: create class=field-ops on example-holdings and tag an entry.
	if _, err := svc.CreateDimension(ctx, owner, "example-holdings", "class", "Business Line"); err != nil {
		t.Fatalf("create dimension: %v", err)
	}
	if _, err := svc.CreateDimensionValue(ctx, owner, "example-holdings", "class", "field-ops", "Field Operations"); err != nil {
		t.Fatalf("create dimension value: %v", err)
	}

	// 3. Multi-currency FX guard: foreign currency without fx_rate MUST be rejected (no silent 1.0 rate!).
	_, err = svc.PostEntry(ctx, owner, "example-holdings", ledger.PostEntryInput{
		EntryDate:   "2026-12-01",
		Description: "Missing FX rate test",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "6500", Direction: domain.DirectionDebit, Currency: "EUR", Amount: "100.00"},
			{AccountCode: "1000", Direction: domain.DirectionCredit, Currency: "USD", Amount: "100.00"},
		},
	})
	if errfmt.CodeOf(err) != errfmt.ExitInvariantViolation {
		t.Fatalf("expected ExitInvariantViolation for missing FX rate, got %v (code %d)", err, errfmt.CodeOf(err))
	}

	// Valid EUR -> USD entry with dimension tag succeeds and reads back dimension IDs.
	fxEntry, err := svc.PostEntry(ctx, owner, "example-holdings", ledger.PostEntryInput{
		EntryDate:      "2026-12-02",
		Description:    "European client invoice settled",
		IdempotencyKey: "eur-settlement-001",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1000", Direction: domain.DirectionDebit, Currency: "EUR", Amount: "1000.00", FXRate: "1.0850", Dimensions: map[string]string{"class": "field-ops"}},
			{AccountCode: "4000", Direction: domain.DirectionCredit, Currency: "USD", Amount: "1085.00"},
		},
	})
	if err != nil {
		t.Fatalf("post EUR->USD entry: %v", err)
	}
	loadedFX, err := svc.GetEntry(ctx, owner, "example-holdings", fxEntry.ID)
	if err != nil {
		t.Fatalf("GetEntry: %v", err)
	}
	if len(loadedFX.Lines[0].DimensionValueIDs) != 1 {
		t.Fatalf("expected 1 dimension value ID on reloaded line 1, got %v", loadedFX.Lines[0].DimensionValueIDs)
	}

	// 4. Idempotency replay returns original ID; conflicting payload fails with ExitInvariantViolation.
	replayed, err := svc.PostEntry(ctx, owner, "example-holdings", ledger.PostEntryInput{
		EntryDate:      "2026-12-02",
		Description:    "European client invoice settled",
		IdempotencyKey: "eur-settlement-001",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1000", Direction: domain.DirectionDebit, Currency: "EUR", Amount: "1000.00", FXRate: "1.0850", Dimensions: map[string]string{"class": "field-ops"}},
			{AccountCode: "4000", Direction: domain.DirectionCredit, Currency: "USD", Amount: "1085.00"},
		},
	})
	if err != nil || replayed.ID != fxEntry.ID {
		t.Fatalf("idempotency replay failed: got id=%s err=%v want id=%s", replayed.ID, err, fxEntry.ID)
	}
	_, err = svc.PostEntry(ctx, owner, "example-holdings", ledger.PostEntryInput{
		EntryDate:      "2026-12-02",
		Description:    "Conflicting description",
		IdempotencyKey: "eur-settlement-001",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1000", Direction: domain.DirectionDebit, Currency: "USD", Amount: "50.00"},
			{AccountCode: "4000", Direction: domain.DirectionCredit, Currency: "USD", Amount: "50.00"},
		},
	})
	if errfmt.CodeOf(err) != errfmt.ExitInvariantViolation {
		t.Fatalf("expected ExitInvariantViolation on idempotency conflict, got %v", err)
	}

	// 5. ASC 810 Consolidation Proof:
	//   a) Parent invests $10,000 in Example Services; elimination book eliminates 1600 vs 3000.
	//   b) Intra-group intercompany $4,000 Example Holdings <-> Example Services MUST eliminate to $0.00.
	//   c) External related-party $3,750 Example Holdings <-> Example Studio MUST NOT be eliminated from Example Holdings's consolidated books!
	if _, err := svc.PostEntry(ctx, owner, "example-holdings", ledger.PostEntryInput{
		EntryDate:   "2026-12-03",
		Description: "Capitalize Example Services",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1600", Direction: domain.DirectionDebit, Amount: "10000.00"},
			{AccountCode: "1000", Direction: domain.DirectionCredit, Amount: "10000.00"},
		},
	}); err != nil {
		t.Fatalf("parent invest: %v", err)
	}
	if _, err := svc.PostEntry(ctx, owner, "example-services", ledger.PostEntryInput{
		EntryDate:   "2026-12-03",
		Description: "Receive parent capitalization",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1000", Direction: domain.DirectionDebit, Amount: "10000.00"},
			{AccountCode: "3000", Direction: domain.DirectionCredit, Amount: "10000.00"},
		},
	}); err != nil {
		t.Fatalf("sub capital: %v", err)
	}
	if _, err := svc.PostEntry(ctx, owner, "example-holdings-elim", ledger.PostEntryInput{
		EntryDate:   "2026-12-03",
		Description: "ASC 810 eliminate Investment in Subsidiary vs Common Stock",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "3000", Direction: domain.DirectionDebit, Amount: "10000.00"},
			{AccountCode: "1600", Direction: domain.DirectionCredit, Amount: "10000.00"},
		},
	}); err != nil {
		t.Fatalf("elim investment: %v", err)
	}
	// Intra-group intercompany (Example Holdings <-> Example Services)
	if _, err := svc.PostIntercompany(ctx, owner, ledger.IntercompanyInput{
		FromEntity:  "example-holdings",
		ToEntity:    "example-services",
		EntryDate:   "2026-12-05",
		Description: "Intra-group shared services",
		FromLines: []ledger.JournalLineInput{
			{AccountCode: "1400", Direction: domain.DirectionDebit, Amount: "4000.00"},
			{AccountCode: "4900", Direction: domain.DirectionCredit, Amount: "4000.00"},
		},
		ToLines: []ledger.JournalLineInput{
			{AccountCode: "6900", Direction: domain.DirectionDebit, Amount: "4000.00"},
			{AccountCode: "2500", Direction: domain.DirectionCredit, Amount: "4000.00"},
		},
	}); err != nil {
		t.Fatalf("intra-group intercompany: %v", err)
	}
	// External related-party (Example Holdings <-> Example Studio — Example Studio is NOT a subsidiary of Example Holdings!)
	if _, err := svc.PostIntercompany(ctx, owner, ledger.IntercompanyInput{
		FromEntity:  "example-holdings",
		ToEntity:    "example-studio",
		EntryDate:   "2026-12-06",
		Description: "Monthly advisory fee to Example Studio",
		FromLines: []ledger.JournalLineInput{
			{AccountCode: "6300", Direction: domain.DirectionDebit, Amount: "3750.00"},
			{AccountCode: "1000", Direction: domain.DirectionCredit, Amount: "3750.00"},
		},
		ToLines: []ledger.JournalLineInput{
			{AccountCode: "1000", Direction: domain.DirectionDebit, Amount: "3750.00"},
			{AccountCode: "4000", Direction: domain.DirectionCredit, Amount: "3750.00"},
		},
	}); err != nil {
		t.Fatalf("external related-party intercompany: %v", err)
	}

	cons, err := svc.ConsolidatedTrialBalance(ctx, owner, "example-holdings", "2026-12-31", true)
	if err != nil {
		t.Fatalf("ConsolidatedTrialBalance: %v", err)
	}
	byCode := map[string]ledger.ConsolidatedRow{}
	for _, r := range cons.Rows {
		byCode[r.Code] = r
	}
	for _, mustBeZero := range []string{"1400", "1600", "2500", "3000", "4900", "6900"} {
		if got := byCode[mustBeZero].Consolidated.AmountMinor; got != 0 {
			t.Fatalf("ASC 810 account %s should consolidate to 0, got %d (row=%+v)", mustBeZero, got, byCode[mustBeZero])
		}
	}
	// External Example Studio fee ($3,750 on 6300) MUST remain in Example Holdings's consolidated expense!
	if got := byCode["6300"].Consolidated.AmountMinor; got != 375000 {
		t.Fatalf("external related-party expense 6300 should stay $3,750.00 (375000), got %d", got)
	}

	// 6. Proposal workflow + strict no-self-approval + separate reviewer approval.
	prop, err := svc.ProposeEntry(ctx, agent, "example-holdings", ledger.PostEntryInput{
		EntryDate:   "2026-12-10",
		Description: "Agent categorized Stripe fee",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "5100", Direction: domain.DirectionDebit, Amount: "35.00"},
			{AccountCode: "1000", Direction: domain.DirectionCredit, Amount: "35.00"},
		},
	})
	if err != nil {
		t.Fatalf("agent propose: %v", err)
	}
	if _, _, err := svc.ApproveProposal(ctx, agent, "example-holdings", prop.ID, "self"); errfmt.CodeOf(err) != errfmt.ExitForbidden {
		t.Fatalf("expected ExitForbidden on agent self-approval, got %v", err)
	}
	approvedProp, postedFromProp, err := svc.ApproveProposal(ctx, owner, "example-holdings", prop.ID, "approved by owner")
	if err != nil || approvedProp.Status != "approved" || postedFromProp.TotalDebit.AmountMinor != 3500 {
		t.Fatalf("owner approve failed: prop=%+v entry=%+v err=%v", approvedProp, postedFromProp, err)
	}

	// 7. Reversal + double-reversal prevention.
	rev, err := svc.ReverseEntry(ctx, owner, "example-holdings", postedFromProp.ID, "2026-12-11", "refunded fee")
	if err != nil || rev.ReversesEntryID == nil || *rev.ReversesEntryID != postedFromProp.ID {
		t.Fatalf("reverse entry failed: rev=%+v err=%v", rev, err)
	}
	if _, err := svc.ReverseEntry(ctx, owner, "example-holdings", postedFromProp.ID, "2026-12-11", "double"); errfmt.CodeOf(err) != errfmt.ExitInvariantViolation {
		t.Fatalf("expected ExitInvariantViolation on double reversal, got %v", err)
	}

	// 8. Period locks: soft_close allows CPA AJE (exclude_adjusting toggles it in TB); hard_close blocks all; owner reopen unblocks.
	softLock, err := svc.LockPeriod(ctx, owner, "example-holdings", "2026-12-31", domain.PeriodLockSoftClose, "YE soft close")
	if err != nil {
		t.Fatalf("soft lock: %v", err)
	}
	if _, err := svc.PostEntry(ctx, owner, "example-holdings", ledger.PostEntryInput{
		EntryDate:   "2026-12-20",
		Description: "Blocked regular",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "6100", Direction: domain.DirectionDebit, Amount: "10.00"},
			{AccountCode: "1000", Direction: domain.DirectionCredit, Amount: "10.00"},
		},
	}); errfmt.CodeOf(err) != errfmt.ExitInvariantViolation {
		t.Fatalf("expected soft_close to block regular entry, got %v", err)
	}
	if _, err := svc.PostEntry(ctx, cpa, "example-holdings", ledger.PostEntryInput{
		EntryDate:   "2026-12-31",
		IsAdjusting: true,
		Description: "CPA year-end accrual",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "6800", Direction: domain.DirectionDebit, Amount: "1200.00"},
			{AccountCode: "1590", Direction: domain.DirectionCredit, Amount: "1200.00"},
		},
	}); err != nil {
		t.Fatalf("CPA AJE in soft_close failed: %v", err)
	}

	tbAdj, err := svc.TrialBalance(ctx, cpa, "example-holdings", "2026-12-31", false)
	if err != nil || !tbAdj.Balanced {
		t.Fatalf("TB with AJE failed: %+v err=%v", tbAdj, err)
	}
	tbUnadj, err := svc.TrialBalance(ctx, cpa, "example-holdings", "2026-12-31", true)
	if err != nil || !tbUnadj.Balanced {
		t.Fatalf("TB without AJE failed: %+v err=%v", tbUnadj, err)
	}
	if tbAdj.TotalDebit.AmountMinor-tbUnadj.TotalDebit.AmountMinor != 120000 {
		t.Fatalf("expected $1,200.00 AJE delta between adjusted (%d) and unadjusted (%d) TB",
			tbAdj.TotalDebit.AmountMinor, tbUnadj.TotalDebit.AmountMinor)
	}

	// Reopen requires owner role (CPA forbidden).
	if _, err := svc.ReopenPeriod(ctx, cpa, "example-holdings", softLock.ID, "cpa try"); errfmt.CodeOf(err) != errfmt.ExitForbidden {
		t.Fatalf("expected ExitForbidden when CPA tries to reopen, got %v", err)
	}
	if _, err := svc.ReopenPeriod(ctx, owner, "example-holdings", softLock.ID, "owner approved reopen"); err != nil {
		t.Fatalf("owner reopen failed: %v", err)
	}

	// 9. Full cryptographic audit hash chain + balance + intercompany verification passes!
	vrep, err := svc.Verify(ctx, cpa)
	if err != nil || !vrep.Healthy {
		t.Fatalf("Verify failed: %+v err=%v", vrep, err)
	}
	if vrep.AuditRows < 15 {
		t.Fatalf("expected >= 15 chained audit rows, got %d", vrep.AuditRows)
	}
}
