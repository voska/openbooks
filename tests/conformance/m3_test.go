package conformance_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"strings"
	"testing"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/blobs"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/export"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

// TestDualDBMilestone3 proves Counterparties (encrypted TIN RBAC), Multi-Currency
// AR/AP Subledgers + Realized FX Gain/Loss, Dual Accrual vs. Cash Basis P&L across
// year boundaries, Balance Sheet, Indirect Cash Flow, Point-in-Time Aging,
// Versioned 2025 ($600) vs 2026 ($2,000) 1099s with IRC §6050W card exclusion,
// and One-Command CPA ZIP export work identically on BOTH SQLite and PostgreSQL.
func TestDualDBMilestone3(t *testing.T) {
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
			runMilestone3Conformance(t, db)
		})
	}
}

func runMilestone3Conformance(t *testing.T, db *store.DB) {
	ctx := context.Background()
	blobStore, err := blobs.NewLocalStore(t.TempDir(), 0)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	masterKey := make([]byte, 32)
	_, _ = rand.Read(masterKey)
	cipher, err := auth.NewFieldCipher(masterKey)
	if err != nil {
		t.Fatalf("NewFieldCipher: %v", err)
	}

	svc := ledger.New(db, ledger.WithBlobStore(blobStore), ledger.WithFieldCipher(cipher))
	owner := auth.LocalOwnerActor("jordan")
	cpa := auth.Actor{ID: "cpa:example", Label: "Example CPA", Role: domain.RoleAccountant, Pack: auth.PackTaxPreparation}
	bookkeeper := auth.Actor{ID: "bk:sam", Label: "Bookkeeper", Role: domain.RoleBookkeeper, Pack: auth.PackAll}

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

	// Upload a sample receipt blob so CPA packet bundles attachments/.
	if _, err := svc.UploadAttachment(ctx, owner, "example-trading", "2026-vendor-w9.pdf", "application/pdf", "", bytes.NewReader([]byte("%PDF-1.4 W9"))); err != nil {
		t.Fatalf("UploadAttachment: %v", err)
	}

	// 1. Counterparties with encrypted TIN + strict RBAC isolation.
	if _, err := svc.CreateCounterparty(ctx, owner, "example-trading", ledger.CreateCounterpartyInput{
		Code:             "eu-customer",
		Name:             "Example Europe GmbH",
		IsCustomer:       true,
		DefaultCurrency:  "EUR",
		PaymentTermsDays: 15,
	}); err != nil {
		t.Fatalf("create customer: %v", err)
	}
	if _, err := svc.CreateCounterparty(ctx, owner, "example-trading", ledger.CreateCounterpartyInput{
		Code:              "contractor-alex",
		Name:              "Alex Contractor LLC",
		IsVendor:          true,
		Is1099Eligible:    true,
		TaxClassification: "llc_p",
		W9Status:          "received",
		TIN:               "12-3456789",
	}); err != nil {
		t.Fatalf("create vendor alex: %v", err)
	}
	if _, err := svc.CreateCounterparty(ctx, owner, "example-trading", ledger.CreateCounterpartyInput{
		Code:              "contractor-now9",
		Name:              "NoW9 Freelancer",
		IsVendor:          true,
		Is1099Eligible:    true,
		TaxClassification: "individual",
		W9Status:          "missing",
	}); err != nil {
		t.Fatalf("create vendor now9: %v", err)
	}

	// Bookkeeper CANNOT reveal vendor TIN (ExitForbidden); CPA CAN reveal TIN and it's audited!
	if _, err := svc.RevealCounterpartyTIN(ctx, bookkeeper, "example-trading", "contractor-alex"); errfmt.CodeOf(err) != errfmt.ExitForbidden {
		t.Fatalf("expected ExitForbidden for bookkeeper TIN reveal, got %v", err)
	}
	tin, err := svc.RevealCounterpartyTIN(ctx, cpa, "example-trading", "contractor-alex")
	if err != nil || tin != "12-3456789" {
		t.Fatalf("CPA RevealCounterpartyTIN got %q err=%v", tin, err)
	}

	// 2. Estimate does NOT hit GL when issued.
	est, err := svc.CreateDocument(ctx, owner, "example-trading", ledger.CreateDocumentInput{
		DocType:          "estimate",
		DocNumber:        "EST-001",
		CounterpartyCode: "eu-customer",
		IssueDate:        "2026-12-01",
		Currency:         "EUR",
		FXRate:           "1.0500",
		Lines:            []ledger.CreateDocumentLineInput{{AccountCode: "4000", Description: "Quote", Amount: "1000.00"}},
	})
	if err != nil {
		t.Fatalf("create estimate: %v", err)
	}
	if _, je, err := svc.IssueDocument(ctx, owner, "example-trading", est.ID); err != nil || je != nil {
		t.Fatalf("estimate should issue without GL entry: je=%+v err=%v", je, err)
	}

	// 3. Multi-Currency EUR Invoice (1,000.00 EUR @ 1.0500 = $1,050.00 USD) issued 2026-12-01 (due 2026-12-16):
	//    - Partial payment 1 on 2026-12-20: 400.00 EUR @ 1.0800 ($432.00 vs $420.00 booked -> +$12.00 FX GAIN!)
	//    - Final payment 2 on 2027-01-10:   600.00 EUR @ 1.0200 ($612.00 vs $630.00 booked -> -$18.00 FX LOSS!)
	inv, err := svc.CreateDocument(ctx, owner, "example-trading", ledger.CreateDocumentInput{
		DocType:          "invoice",
		DocNumber:        "INV-EUR-1",
		CounterpartyCode: "eu-customer",
		IssueDate:        "2026-12-01",
		DueDate:          "2026-12-16",
		Currency:         "EUR",
		FXRate:           "1.0500",
		Lines:            []ledger.CreateDocumentLineInput{{AccountCode: "4000", Description: "Europe order", Amount: "1000.00"}},
	})
	if err != nil {
		t.Fatalf("create EUR invoice: %v", err)
	}
	inv, _, err = svc.IssueDocument(ctx, owner, "example-trading", inv.ID)
	if err != nil {
		t.Fatalf("issue EUR invoice: %v", err)
	}

	pay1, err := svc.RecordPayment(ctx, owner, "example-trading", ledger.RecordPaymentInput{
		Direction:        "inflow",
		CounterpartyCode: "eu-customer",
		BankAccountCode:  "1000",
		PaymentDate:      "2026-12-20",
		PaymentMethod:    "wire",
		Currency:         "EUR",
		Amount:           "400.00",
		FXRate:           "1.0800",
		Allocations:      []ledger.PaymentAllocationInput{{DocumentID: inv.ID, Amount: "400.00"}},
	})
	if err != nil || pay1.Allocations[0].RealizedFXGainLoss.AmountMinor != 1200 {
		t.Fatalf("partial payment 1 FX gain expected +1200, got %+v err=%v", pay1, err)
	}

	pay2, err := svc.RecordPayment(ctx, owner, "example-trading", ledger.RecordPaymentInput{
		Direction:        "inflow",
		CounterpartyCode: "eu-customer",
		BankAccountCode:  "1000",
		PaymentDate:      "2027-01-10",
		PaymentMethod:    "wire",
		Currency:         "EUR",
		Amount:           "600.00",
		FXRate:           "1.0200",
		Allocations:      []ledger.PaymentAllocationInput{{DocumentID: inv.ID, Amount: "600.00"}},
	})
	if err != nil || pay2.Allocations[0].RealizedFXGainLoss.AmountMinor != -1800 {
		t.Fatalf("final payment 2 FX loss expected -1800, got %+v err=%v", pay2, err)
	}

	// Proof A: AR control account (1100) cleared to EXACT $0.00 as of 2027-01-31!
	tb2027, err := svc.TrialBalance(ctx, cpa, "example-trading", "2027-01-31", false)
	if err != nil || !tb2027.Balanced {
		t.Fatalf("TB 2027 failed: %+v err=%v", tb2027, err)
	}
	for _, r := range tb2027.Accounts {
		if r.Code == "1100" && r.Net.AmountMinor != 0 {
			t.Fatalf("expected AR (1100) to clear to $0.00 after full EUR payment, got %d", r.Net.AmountMinor)
		}
		if r.Code == "7100" && r.Net.AmountMinor != 600 {
			t.Fatalf("expected Realized FX Gain/Loss (7100) net debit $6.00 (600), got %d", r.Net.AmountMinor)
		}
	}

	// Proof B: Point-in-time AR Aging as of 2026-12-31 shows 600 EUR ($630.00 USD) in 1-30 bucket (15 days past due),
	// and as of 2027-01-31 shows $0.00 open!
	aging2026, err := svc.Aging(ctx, cpa, "example-trading", "ar", "2026-12-31")
	if err != nil || aging2026.TotalOpen.AmountMinor != 63000 || aging2026.Days1To30.AmountMinor != 63000 {
		t.Fatalf("unexpected 2026-12-31 AR aging: %+v err=%v", aging2026, err)
	}
	aging2027, err := svc.Aging(ctx, cpa, "example-trading", "ar", "2027-01-31")
	if err != nil || aging2027.TotalOpen.AmountMinor != 0 {
		t.Fatalf("expected 0 open AR as of 2027-01-31, got %+v err=%v", aging2027, err)
	}

	// Proof C: Dual Accrual vs. Cash Basis P&L across the 2026 / 2027 boundary!
	// 2026 Accrual Revenue = $1,050.00 (100% of INV-EUR-1).
	// 2026 Cash Basis Revenue = $420.00 (40% allocated on 2026-12-20).
	// 2027 Cash Basis Revenue = $630.00 (60% allocated on 2027-01-10).
	pnl2026Acc, err := svc.ProfitAndLoss(ctx, cpa, "example-trading", "2026-01-01", "2026-12-31", domain.BasisAccrual, false)
	if err != nil || pnl2026Acc.TotalRevenue.AmountMinor != 105000 {
		t.Fatalf("2026 accrual revenue want 105000, got %+v err=%v", pnl2026Acc.TotalRevenue, err)
	}
	pnl2026Cash, err := svc.ProfitAndLoss(ctx, cpa, "example-trading", "2026-01-01", "2026-12-31", domain.BasisCash, false)
	if err != nil || pnl2026Cash.TotalRevenue.AmountMinor != 42000 {
		t.Fatalf("2026 cash revenue want 42000 (40%% paid), got %+v err=%v", pnl2026Cash.TotalRevenue, err)
	}
	pnl2027Cash, err := svc.ProfitAndLoss(ctx, cpa, "example-trading", "2027-01-01", "2027-12-31", domain.BasisCash, false)
	if err != nil || pnl2027Cash.TotalRevenue.AmountMinor != 63000 {
		t.Fatalf("2027 cash revenue want 63000 (60%% paid), got %+v err=%v", pnl2027Cash.TotalRevenue, err)
	}

	// 4. Tax-Year-Versioned 1099-NEC/MISC (2025 $600 vs 2026 $2,000 OBBBA §70433 + IRC §6050W card exclusion).
	// Pay contractor-alex $1,200 ACH + $3,000 Card in BOTH 2025 and 2026; pay contractor-now9 $2,500 Wire in 2026.
	for _, dt := range []string{"2025-06-15", "2026-06-15"} {
		if _, err := svc.RecordPayment(ctx, owner, "example-trading", ledger.RecordPaymentInput{
			Direction: "outflow", CounterpartyCode: "contractor-alex", BankAccountCode: "1000",
			PaymentDate: dt, PaymentMethod: "ach", Currency: "USD", Amount: "1200.00",
		}); err != nil {
			t.Fatalf("pay alex ACH %s: %v", dt, err)
		}
		if _, err := svc.RecordPayment(ctx, owner, "example-trading", ledger.RecordPaymentInput{
			Direction: "outflow", CounterpartyCode: "contractor-alex", BankAccountCode: "2100",
			PaymentDate: dt, PaymentMethod: "card", Currency: "USD", Amount: "3000.00",
		}); err != nil {
			t.Fatalf("pay alex Card %s: %v", dt, err)
		}
	}
	if _, err := svc.RecordPayment(ctx, owner, "example-trading", ledger.RecordPaymentInput{
		Direction: "outflow", CounterpartyCode: "contractor-now9", BankAccountCode: "1000",
		PaymentDate: "2026-07-01", PaymentMethod: "wire", Currency: "USD", Amount: "2500.00",
	}); err != nil {
		t.Fatalf("pay now9 wire: %v", err)
	}

	r2025, err := svc.Report1099(ctx, cpa, "example-trading", 2025)
	if err != nil || r2025.Threshold.AmountMinor != 60000 || r2025.FilingRequired != 1 {
		t.Fatalf("2025 1099 ($600 threshold) expected 1 filing (alex $1200 ACH), got %+v err=%v", r2025, err)
	}
	if r2025.Vendors[0].ExcludedCardTotal.AmountMinor != 300000 {
		t.Fatalf("expected $3,000 card payment excluded under IRC §6050W, got %+v", r2025.Vendors[0])
	}

	r2026, err := svc.Report1099(ctx, cpa, "example-trading", 2026)
	if err != nil || r2026.Threshold.AmountMinor != 200000 || r2026.FilingRequired != 1 || r2026.MissingW9Count != 1 {
		t.Fatalf("2026 1099 ($2,000 threshold) expected alex exempt ($1200 < $2000) & now9 flagged ($2500, missing W9), got %+v err=%v", r2026, err)
	}

	// 5. Balance Sheet (Assets == Liabilities + Equity) & Indirect Cash Flow (Opening + NetChange == Ending Cash).
	bs2026, err := svc.BalanceSheet(ctx, cpa, "example-trading", "2026-12-31")
	if err != nil || !bs2026.Balanced {
		t.Fatalf("BalanceSheet 2026 unbalanced: %+v err=%v", bs2026, err)
	}
	cf2026, err := svc.CashFlowStatement(ctx, cpa, "example-trading", "2026-01-01", "2026-12-31")
	if err != nil || !cf2026.TiedOut {
		t.Fatalf("CashFlow 2026 did not tie out: %+v err=%v", cf2026, err)
	}

	// 6. Planted-trap pre-export gate: an open staged bank item blocks CPA export unless overridden;
	//    once resolved, `export.BuildCPAPacket` produces a valid ZIP with all 11 CSVs + manifest + attachments/.
	src, err := svc.CreateSource(ctx, owner, "example-trading", ledger.CreateSourceInput{Name: "bank", Adapter: "ofxcsv", LedgerAccountCode: "1000"})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	if _, err := svc.IngestBatch(ctx, owner, "example-trading", src.ID, []ledger.IngestRecord{
		{ExternalID: "trap_open_1", TransactionDate: "2026-12-28", AmountMinor: -1500, Currency: "USD", CounterpartyName: "Unreviewed Bank Fee"},
	}, ""); err != nil {
		t.Fatalf("ingest trap item: %v", err)
	}

	var blockedBuf bytes.Buffer
	if _, err := export.BuildCPAPacket(ctx, svc, cpa, "example-trading", export.CPAPacketOptions{TaxYear: 2026}, &blockedBuf); errfmt.CodeOf(err) != errfmt.ExitInvariantViolation {
		t.Fatalf("expected ExitInvariantViolation (9) when open staged queue exists, got %v", err)
	}

	// Resolve the open staged item and export clean CPA packet!
	openItems, _ := svc.ListStagedTransactions(ctx, owner, "example-trading", "unmatched", 10)
	if _, err := svc.PostStagedTransaction(ctx, owner, "example-trading", openItems[0].ID, "5100", "", "", ""); err != nil {
		t.Fatalf("post trap item: %v", err)
	}

	var zipBuf bytes.Buffer
	sum, err := export.BuildCPAPacket(ctx, svc, cpa, "example-trading", export.CPAPacketOptions{TaxYear: 2026}, &zipBuf)
	if err != nil || !sum.SanityCheckReady || sum.AttachmentsPacked != 1 {
		t.Fatalf("BuildCPAPacket failed: sum=%+v err=%v", sum, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatalf("invalid zip output: %v", err)
	}
	foundFiles := map[string]bool{}
	for _, f := range zr.File {
		foundFiles[f.Name] = true
	}
	for _, required := range []string{
		"00-cover-and-tieout-checks.csv",
		"00-manifest.json",
		"01-trial-balance.csv",
		"02-profit-and-loss.csv",
		"03-balance-sheet.csv",
		"04-cash-flow.csv",
		"05-general-ledger-detail.csv",
		"06-ar-ap-aging.csv",
		"07-bank-reconciliations.csv",
		"08-fixed-assets-and-179.csv",
		"09-vendor-1099-summary.csv",
		"10-adjustments-and-reversals.csv",
	} {
		if !foundFiles[required] {
			t.Fatalf("CPA packet ZIP missing required schedule %q (found: %v)", required, sum.FilesIncluded)
		}
	}
	hasAttachment := false
	for name := range foundFiles {
		if strings.HasPrefix(name, "attachments/") && strings.HasSuffix(name, "2026-vendor-w9.pdf") {
			hasAttachment = true
		}
	}
	if !hasAttachment {
		t.Fatalf("CPA packet ZIP missing bundled receipt PDF in attachments/ (found: %v)", sum.FilesIncluded)
	}
}
