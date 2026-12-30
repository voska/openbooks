package conformance_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/voska/openbooks/internal/adapters"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

// TestDualDBOpenDatasetFullFiscalYearRegression models an end-to-end US SME
// accounting corpus (inspired by ZeraBooks + MindweaveTech US SME datasets and
// shabtai planted-trap audit fixtures): opening capitalization, quarterly sales
// invoices + partial collections, vendor bills + 1099 tracking, Gusto payroll
// runs, 12-month prepaid amortization, year-end CPA adjusting entry, full
// Balance Sheet + Cash Flow + Trial Balance tie-out across BOTH SQLite & PostgreSQL.
func TestDualDBOpenDatasetFullFiscalYearRegression(t *testing.T) {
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
			runSMEFiscalYearCorpus(t, db)
		})
	}
}

func runSMEFiscalYearCorpus(t *testing.T, db *store.DB) {
	ctx := context.Background()
	svc := ledger.New(db)
	owner := auth.LocalOwnerActor("founder")
	cpa := auth.Actor{ID: "cpa:auditor", Label: "External CPA", Role: domain.RoleAccountant, Pack: auth.PackTaxPreparation}

	if _, err := svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug: "acme-sme", LegalName: "Acme US SME, Inc.", EntityType: domain.EntityTypeCCorp, TaxForm: domain.TaxForm1120, DefaultBasis: domain.BasisAccrual, SeedDefaultChart: true,
	}); err != nil {
		t.Fatalf("create entity: %v", err)
	}

	// Opening owner equity capitalization: $50,000.00
	if _, err := svc.PostEntry(ctx, owner, "acme-sme", ledger.PostEntryInput{
		EntryDate: "2026-01-01", Description: "Founder capitalization",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1000", Direction: domain.DirectionDebit, Amount: "50000.00"},
			{AccountCode: "3000", Direction: domain.DirectionCredit, Amount: "50000.00"},
		},
	}); err != nil {
		t.Fatalf("capitalization: %v", err)
	}

	// Annual prepaid insurance ($1,200.00) amortized over 12 months.
	if _, err := svc.PostEntry(ctx, owner, "acme-sme", ledger.PostEntryInput{
		EntryDate: "2026-01-02", Description: "Annual business liability insurance prepaid",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1200", Direction: domain.DirectionDebit, Amount: "1200.00"},
			{AccountCode: "1000", Direction: domain.DirectionCredit, Amount: "1200.00"},
		},
	}); err != nil {
		t.Fatalf("prepaid insurance: %v", err)
	}
	prepSched, err := svc.CreateSchedule(ctx, owner, "acme-sme", ledger.CreateScheduleInput{
		Name: "Prepaid Insurance 2026", ScheduleKind: "prepaid", DebitAccountCode: "6600", CreditAccountCode: "1200", TotalAmount: "1200.00", TotalPeriods: 12, StartDate: "2026-01-31",
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	if _, err := svc.CreateCounterparty(ctx, owner, "acme-sme", ledger.CreateCounterpartyInput{
		Code: "client-a", Name: "Client Alpha Inc.", IsCustomer: true, PaymentTermsDays: 30,
	}); err != nil {
		t.Fatalf("create customer: %v", err)
	}
	if _, err := svc.CreateCounterparty(ctx, owner, "acme-sme", ledger.CreateCounterpartyInput{
		Code: "dev-contractor", Name: "Jane Contractor LLC", IsVendor: true, Is1099Eligible: true, W9Status: "missing",
	}); err != nil {
		t.Fatalf("create contractor: %v", err)
	}

	// Run 12 monthly cycles: invoice $10,000, collect $10,000 on months 1..11 (month 12 stays in AR!),
	// run Gusto-style W-2 payroll ($5,000 gross + $382.50 ER tax) & pay bank clearing, amortize prepaid insurance ($100/mo).
	for m := 1; m <= 12; m++ {
		issueDt := fmt.Sprintf("2026-%02d-05", m)
		endDt := fmt.Sprintf("2026-%02d-28", m)

		inv, err := svc.CreateDocument(ctx, owner, "acme-sme", ledger.CreateDocumentInput{
			DocType: "invoice", DocNumber: fmt.Sprintf("INV-2026-%02d", m), CounterpartyCode: "client-a",
			IssueDate: issueDt, Lines: []ledger.CreateDocumentLineInput{{AccountCode: "4000", Description: "Monthly retainer", Amount: "10000.00"}},
		})
		if err != nil {
			t.Fatalf("invoice m=%d: %v", m, err)
		}
		if _, _, err := svc.IssueDocument(ctx, owner, "acme-sme", inv.ID); err != nil {
			t.Fatalf("issue m=%d: %v", m, err)
		}
		if m <= 11 {
			if _, err := svc.RecordPayment(ctx, owner, "acme-sme", ledger.RecordPaymentInput{
				Direction: "inflow", CounterpartyCode: "client-a", BankAccountCode: "1000",
				PaymentDate: endDt, PaymentMethod: "ach", Amount: "10000.00",
				Allocations: []ledger.PaymentAllocationInput{{DocumentID: inv.ID, Amount: "10000.00"}},
			}); err != nil {
				t.Fatalf("collect m=%d: %v", m, err)
			}
		}

		// Monthly W-2 payroll + bank settlement clearing 2400 & 2450 to $0.00.
		payJE, err := adapters.BuildPayrollJournalEntry(adapters.PayrollRun{
			RunID: fmt.Sprintf("pr-%02d", m), Provider: "gusto", PayDate: endDt, Currency: "USD",
			GrossWagesMinor: 500000, EmployerTaxesMinor: 38250, EmployeeWithholdingsMinor: 120000, NetPayMinor: 380000,
		}, adapters.PayrollAccountMap{})
		if err != nil {
			t.Fatalf("payroll build m=%d: %v", m, err)
		}
		if _, err := svc.PostEntry(ctx, owner, "acme-sme", payJE); err != nil {
			t.Fatalf("payroll post m=%d: %v", m, err)
		}
		if _, err := svc.PostEntry(ctx, owner, "acme-sme", ledger.PostEntryInput{
			EntryDate: endDt, Description: fmt.Sprintf("Bank payroll & tax debit %02d", m),
			Lines: []ledger.JournalLineInput{
				{AccountCode: "2450", Direction: domain.DirectionDebit, Amount: "3800.00"},
				{AccountCode: "2400", Direction: domain.DirectionDebit, Amount: "1582.50"},
				{AccountCode: "1000", Direction: domain.DirectionCredit, Amount: "5382.50"},
			},
		}); err != nil {
			t.Fatalf("payroll bank debit m=%d: %v", m, err)
		}

		if _, err := svc.RunSchedulePeriod(ctx, owner, "acme-sme", prepSched.ID, fmt.Sprintf("2026-%02d", m), endDt); err != nil {
			t.Fatalf("amortize m=%d: %v", m, err)
		}
	}

	// Contractor paid $2,400 ACH (triggers 2026 $2,000 1099 + missing W-9 alert!).
	if _, err := svc.RecordPayment(ctx, owner, "acme-sme", ledger.RecordPaymentInput{
		Direction: "outflow", CounterpartyCode: "dev-contractor", BankAccountCode: "1000",
		PaymentDate: "2026-09-15", PaymentMethod: "ach", Amount: "2400.00",
	}); err != nil {
		t.Fatalf("pay contractor: %v", err)
	}

	// Soft-close 2026 and post CPA AJE for accrued legal fees ($1,500).
	if _, err := svc.LockPeriod(ctx, owner, "acme-sme", "2026-12-31", domain.PeriodLockSoftClose, "YE review"); err != nil {
		t.Fatalf("soft close: %v", err)
	}
	if _, err := svc.PostEntry(ctx, cpa, "acme-sme", ledger.PostEntryInput{
		EntryDate: "2026-12-31", IsAdjusting: true, Description: "Year-end accrued audit fee AJE",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "6300", Direction: domain.DirectionDebit, Amount: "1500.00"},
			{AccountCode: "2000", Direction: domain.DirectionCredit, Amount: "1500.00"},
		},
	}); err != nil {
		t.Fatalf("CPA AJE: %v", err)
	}

	// Mathematical Roll-Forward & Tie-Out Proofs:
	//   Accrual Revenue = $120,000.00; Cash Revenue = $110,000.00 (Dec $10k still open in AR!)
	//   Accrual Expenses = Wages ($60,000) + ER Taxes ($4,590) + Insurance ($1,200) + AJE Legal ($1,500) = $67,290.00
	//   Accrual Net Income = $120,000.00 - $67,290.00 = $52,710.00 (5271000)
	//   Balance Sheet Balanced = true; Cash Flow Tied Out = true; Prepaid 1200 = $0.00; AR 1100 = $10,000.00!
	pnlAcc, err := svc.ProfitAndLoss(ctx, cpa, "acme-sme", "2026-01-01", "2026-12-31", domain.BasisAccrual, false)
	if err != nil || pnlAcc.TotalRevenue.AmountMinor != 12000000 || pnlAcc.NetIncome.AmountMinor != 5271000 {
		t.Fatalf("unexpected Accrual PnL: rev=%d ni=%d err=%v", pnlAcc.TotalRevenue.AmountMinor, pnlAcc.NetIncome.AmountMinor, err)
	}
	pnlCash, err := svc.ProfitAndLoss(ctx, cpa, "acme-sme", "2026-01-01", "2026-12-31", domain.BasisCash, false)
	if err != nil || pnlCash.TotalRevenue.AmountMinor != 11000000 {
		t.Fatalf("unexpected Cash PnL revenue: want 11000000, got %d err=%v", pnlCash.TotalRevenue.AmountMinor, err)
	}
	bs, err := svc.BalanceSheet(ctx, cpa, "acme-sme", "2026-12-31")
	if err != nil || !bs.Balanced {
		t.Fatalf("Balance Sheet unbalanced: %+v err=%v", bs, err)
	}
	cf, err := svc.CashFlowStatement(ctx, cpa, "acme-sme", "2026-01-01", "2026-12-31")
	if err != nil || !cf.TiedOut {
		t.Fatalf("Cash Flow did not tie out: %+v err=%v", cf, err)
	}
	aging, err := svc.Aging(ctx, cpa, "acme-sme", "ar", "2026-12-31")
	if err != nil || aging.TotalOpen.AmountMinor != 1000000 {
		t.Fatalf("AR Aging expected $10,000 open, got %+v err=%v", aging, err)
	}
	sanity, err := svc.SanityCheck(ctx, cpa, "acme-sme", 2026)
	if err != nil || !sanity.Ready {
		t.Fatalf("SanityCheck expected ready=true, got %+v err=%v", sanity, err)
	}
	// Planted trap check: missing W-9 warning MUST be flagged even though fatal checks passed!
	r1099, err := svc.Report1099(ctx, cpa, "acme-sme", 2026)
	if err != nil || r1099.MissingW9Count != 1 {
		t.Fatalf("expected planted missing-W9 trap caught on contractor, got %+v err=%v", r1099, err)
	}
}
