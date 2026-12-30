package conformance_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"testing"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/blobs"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

// TestDualDBMilestone2 proves Attachments (BlobStore), Encrypted Sources,
// 3-Layer Ingestion + Rules + Pending->Posted Settlement + Stripe Gross/Fee Split,
// Statement Reconciliations + Coverage, and Multi-Currency Expense Claims work
// identically on BOTH SQLite and PostgreSQL.
func TestDualDBMilestone2(t *testing.T) {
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
			runMilestone2Conformance(t, db)
		})
	}
}

func runMilestone2Conformance(t *testing.T, db *store.DB) {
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
	svcNoKey := ledger.New(db, ledger.WithBlobStore(blobStore))
	owner := auth.LocalOwnerActor("jordan")

	if _, err := svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug:             "example-studio",
		LegalName:        "Example Studio, LLC",
		EntityType:       domain.EntityTypeSMLLC,
		TaxForm:          domain.TaxFormScheduleC,
		DefaultBasis:     domain.BasisCash,
		SeedDefaultChart: true,
	}); err != nil {
		t.Fatalf("create entity: %v", err)
	}

	// 1. Content-addressed attachments: upload, dedupe, receipt inbox, link/unlink, stream back bytes.
	pdfBytes := []byte("%PDF-1.7 Example Networks Switch Receipt $2640.00")
	att1, err := svc.UploadAttachment(ctx, owner, "example-studio", "switch-receipt.pdf", "application/pdf", "Example Networks $2640.00", bytes.NewReader(pdfBytes))
	if err != nil {
		t.Fatalf("UploadAttachment 1: %v", err)
	}
	attDup, err := svc.UploadAttachment(ctx, owner, "example-studio", "switch-receipt-copy.pdf", "application/pdf", "", bytes.NewReader(pdfBytes))
	if err != nil || attDup.ID != att1.ID {
		t.Fatalf("expected deduplicated attachment ID %s, got %+v err=%v", att1.ID, attDup, err)
	}
	inbox, err := svc.ListAttachments(ctx, owner, "example-studio", true)
	if err != nil || len(inbox) != 1 {
		t.Fatalf("expected 1 unlinked receipt in inbox, got %+v err=%v", inbox, err)
	}
	_, rc, err := svc.OpenAttachment(ctx, owner, "example-studio", att1.ID)
	if err != nil {
		t.Fatalf("OpenAttachment: %v", err)
	}
	gotPDF, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(gotPDF, pdfBytes) {
		t.Fatal("downloaded attachment bytes mismatch")
	}

	// 2. Encrypted sources + Plaid Trial duplicate-slot protection + fail-closed without master key.
	if _, err := svcNoKey.CreateSource(ctx, owner, "example-studio", ledger.CreateSourceInput{
		Name:              "fail-no-key",
		Adapter:           "mercury",
		LedgerAccountCode: "1000",
		CredentialsJSON:   `{"token":"secret"}`,
	}); errfmt.CodeOf(err) != errfmt.ExitConfig {
		t.Fatalf("expected ExitConfig when BOOKS_MASTER_KEY missing, got %v", err)
	}

	mercurySrc, err := svc.CreateSource(ctx, owner, "example-studio", ledger.CreateSourceInput{
		Name:              "mercury-checking",
		Adapter:           "mercury",
		LedgerAccountCode: "1000",
		InstitutionName:   "Mercury",
		AccountMask:       "1234",
		CredentialsJSON:   `{"token":"merc_live_secret"}`,
	})
	if err != nil {
		t.Fatalf("CreateSource mercury: %v", err)
	}
	// Duplicate institution + mask on same adapter blocked!
	if _, err := svc.CreateSource(ctx, owner, "example-studio", ledger.CreateSourceInput{
		Name:              "mercury-checking-dup",
		Adapter:           "mercury",
		LedgerAccountCode: "1000",
		InstitutionName:   "Mercury",
		AccountMask:       "1234",
	}); errfmt.CodeOf(err) != errfmt.ExitInvariantViolation {
		t.Fatalf("expected duplicate_source_account rejection, got %v", err)
	}
	_, plainCreds, err := svc.LoadSourceCredentials(ctx, owner, "example-studio", mercurySrc.ID)
	if err != nil || string(plainCreds) != `{"token":"merc_live_secret"}` {
		t.Fatalf("LoadSourceCredentials mismatch: %q err=%v", plainCreds, err)
	}

	stripeSrc, err := svc.CreateSource(ctx, owner, "example-studio", ledger.CreateSourceInput{
		Name:              "stripe-clearing",
		Adapter:           "stripe",
		LedgerAccountCode: "1150",
	})
	if err != nil {
		t.Fatalf("CreateSource stripe: %v", err)
	}

	// 3. Deterministic categorization rule + 3-layer ingestion + pending->posted settlement + fuzzy duplicate.
	if _, err := svc.CreateRule(ctx, owner, "example-studio", ledger.CreateRuleInput{
		Name:              "GitHub Software",
		Priority:          10,
		MatchCounterparty: "github",
		Direction:         "outflow",
		TargetAccountCode: "6100",
	}); err != nil {
		t.Fatalf("CreateRule: %v", err)
	}

	// Ingest pending hold first.
	sum1, err := svc.IngestBatch(ctx, owner, "example-studio", mercurySrc.ID, []ledger.IngestRecord{
		{
			ExternalID:       "hold_gh_1",
			IsPending:        true,
			TransactionDate:  "2026-01-10",
			AmountMinor:      -2000,
			Currency:         "USD",
			CounterpartyName: "GitHub",
			Memo:             "Pending auth",
		},
	}, "cur1")
	if err != nil || sum1.StagedNew != 1 {
		t.Fatalf("ingest pending failed: %+v err=%v", sum1, err)
	}
	stagedPending, _ := svc.ListStagedTransactions(ctx, owner, "example-studio", "pending", 10)
	if len(stagedPending) != 1 {
		t.Fatalf("expected 1 pending txn, got %d", len(stagedPending))
	}
	// Pending hold CANNOT be posted to GL!
	if _, err := svc.PostStagedTransaction(ctx, owner, "example-studio", stagedPending[0].ID, "6100", "", "", ""); errfmt.CodeOf(err) != errfmt.ExitInvariantViolation {
		t.Fatalf("expected pending_transaction refusal, got %v", err)
	}

	// Now ingest settled record referencing PendingExternalID + a fuzzy duplicate + a deposit.
	sum2, err := svc.IngestBatch(ctx, owner, "example-studio", mercurySrc.ID, []ledger.IngestRecord{
		{
			ExternalID:        "settled_gh_1",
			PendingExternalID: "hold_gh_1",
			IsPending:         false,
			TransactionDate:   "2026-01-11",
			AmountMinor:       -2000,
			Currency:          "USD",
			CounterpartyName:  "GitHub Inc.",
			Memo:              "Copilot Pro",
		},
		{
			ExternalID:       "csv_dup_gh_1",
			TransactionDate:  "2026-01-12",
			AmountMinor:      -2000,
			Currency:         "USD",
			CounterpartyName: "GITHUB",
			Memo:             "CSV duplicate overlap",
		},
		{
			ExternalID:       "ach_deposit_jan",
			TransactionDate:  "2026-01-15",
			AmountMinor:      375000,
			Currency:         "USD",
			CounterpartyName: "Example Holdings Inc",
			Memo:             "Jan advisory",
		},
	}, "cur2")
	if err != nil || sum2.PendingSettled != 1 || sum2.FuzzyDuplicates != 1 || sum2.RulesMatched < 1 {
		t.Fatalf("unexpected settlement/fuzzy/rule summary: %+v err=%v", sum2, err)
	}

	// Post the settled GitHub transaction using the rule's suggested account (empty target arg!).
	unmatched, _ := svc.ListStagedTransactions(ctx, owner, "example-studio", "unmatched", 20)
	var ghEntry, depEntry ledger.JournalEntry
	for _, st := range unmatched {
		switch st.ExternalID {
		case "settled_gh_1":
			if st.SuggestedAccountCode == nil || *st.SuggestedAccountCode != "6100" {
				t.Fatalf("expected rule suggestion 6100, got %+v", st.SuggestedAccountCode)
			}
			ghEntry, err = svc.PostStagedTransaction(ctx, owner, "example-studio", st.ID, "", "", "", "")
			if err != nil {
				t.Fatalf("PostStagedTransaction GitHub: %v", err)
			}
		case "csv_dup_gh_1":
			if st.FuzzyDuplicateOf == nil {
				t.Fatal("expected fuzzy_duplicate_of to be set on CSV overlap")
			}
			if _, err := svc.IgnoreStagedTransaction(ctx, owner, "example-studio", st.ID, "CSV duplicate"); err != nil {
				t.Fatalf("IgnoreStagedTransaction: %v", err)
			}
		case "ach_deposit_jan":
			depEntry, err = svc.PostStagedTransaction(ctx, owner, "example-studio", st.ID, "4000", "", "", "")
			if err != nil {
				t.Fatalf("PostStagedTransaction deposit: %v", err)
			}
		}
	}

	// Stripe gross ($100.00) / fee ($3.20) / net ($96.80) split posting!
	if _, err := svc.IngestBatch(ctx, owner, "example-studio", stripeSrc.ID, []ledger.IngestRecord{
		{
			ExternalID:       "ch_stripe_1",
			TransactionDate:  "2026-01-20",
			AmountMinor:      9680,
			FeeMinor:         320,
			Currency:         "USD",
			CounterpartyName: "Stripe (charge)",
			Memo:             "SaaS subscription",
		},
	}, ""); err != nil {
		t.Fatalf("ingest stripe: %v", err)
	}
	stripeStaged, _ := svc.ListStagedTransactions(ctx, owner, "example-studio", "unmatched", 10)
	if len(stripeStaged) != 1 {
		t.Fatalf("expected 1 unmatched stripe txn, got %d", len(stripeStaged))
	}
	stripeJE, err := svc.PostStagedTransaction(ctx, owner, "example-studio", stripeStaged[0].ID, "4100", "5100", "", "")
	if err != nil || len(stripeJE.Lines) != 3 || stripeJE.TotalDebit.AmountMinor != 10000 {
		t.Fatalf("expected 3-line $100.00 gross Stripe entry, got %+v err=%v", stripeJE, err)
	}

	// 4. Statement Reconciliations ($0.00 variance enforced) + Coverage continuity!
	// Checking 1000 January activity: +$3,750.00 - $20.00 = $3,730.00 (opening $0.00 -> ending $3,730.00).
	janRec, err := svc.StartReconciliation(ctx, owner, "example-studio", ledger.StartReconciliationInput{
		AccountCode:           "1000",
		StatementStartDate:    "2026-01-01",
		StatementEndDate:      "2026-01-31",
		StatementOpening:      "0.00",
		StatementEnding:       "3730.00",
		StatementAttachmentID: att1.ID,
	})
	if err != nil {
		t.Fatalf("StartReconciliation Jan: %v", err)
	}

	var checkingLineIDs []string
	for _, je := range []ledger.JournalEntry{ghEntry, depEntry} {
		for _, ln := range je.Lines {
			if ln.AccountCode == "1000" {
				checkingLineIDs = append(checkingLineIDs, ln.ID)
			}
		}
	}
	// Attempting to finalize with only 1 line -> non-zero variance -> ExitInvariantViolation!
	if _, err := svc.FinalizeReconciliation(ctx, owner, "example-studio", janRec.ID, checkingLineIDs[:1]); errfmt.CodeOf(err) != errfmt.ExitInvariantViolation {
		t.Fatalf("expected reconciliation_variance_nonzero, got %v", err)
	}
	// Finalize with both lines -> $0.00 variance -> succeeds and updates journal_lines.reconciliation_id!
	finalJan, err := svc.FinalizeReconciliation(ctx, owner, "example-studio", janRec.ID, checkingLineIDs)
	if err != nil || finalJan.Status != "finalized" || finalJan.Variance.AmountMinor != 0 {
		t.Fatalf("FinalizeReconciliation Jan failed: %+v err=%v", finalJan, err)
	}

	// Coverage across Jan..Feb has gap for Feb until Feb statement finalized.
	covBefore, err := svc.AccountCoverage(ctx, owner, "example-studio", "1000", "2026-01-01", "2026-02-28")
	if err != nil || covBefore.CoveredCompletely {
		t.Fatalf("expected Feb coverage gap, got %+v err=%v", covBefore, err)
	}
	febRec, err := svc.StartReconciliation(ctx, owner, "example-studio", ledger.StartReconciliationInput{
		AccountCode:        "1000",
		StatementStartDate: "2026-02-01",
		StatementEndDate:   "2026-02-28",
		StatementOpening:   "3730.00",
		StatementEnding:    "3730.00",
	})
	if err != nil {
		t.Fatalf("StartReconciliation Feb: %v", err)
	}
	if _, err := svc.FinalizeReconciliation(ctx, owner, "example-studio", febRec.ID, nil); err != nil {
		t.Fatalf("FinalizeReconciliation Feb: %v", err)
	}
	covAfter, err := svc.AccountCoverage(ctx, owner, "example-studio", "1000", "2026-01-01", "2026-02-28")
	if err != nil || !covAfter.CoveredCompletely || covAfter.UnclearedLineCount != 0 {
		t.Fatalf("expected complete coverage with 0 uncleared lines, got %+v err=%v", covAfter, err)
	}

	// 5. First-Class Multi-Currency Expense Claim (CAD meal + $2,640.00 network hardware).
	claim, err := svc.CreateExpenseClaim(ctx, owner, "example-studio", ledger.CreateClaimInput{
		Claimant:  "Jordan Example",
		Title:     "Q1 2026 Personal Card Reimbursements",
		ClaimDate: "2026-03-01",
	})
	if err != nil {
		t.Fatalf("CreateExpenseClaim: %v", err)
	}
	lnCAD, err := svc.AddExpenseClaimLine(ctx, owner, "example-studio", claim.ID, ledger.AddClaimLineInput{
		ExpenseDate:     "2026-02-14",
		Merchant:        "Bistro Toronto",
		AccountCode:     "6510",
		Currency:        "CAD",
		Amount:          "120.00",
		FXRate:          "0.7250",
		BusinessPurpose: "Client dinner",
		AttendeesOrTrip: "Jordan + client (Toronto trip)",
		PaymentMethod:   "Personal Visa",
	})
	if err != nil || lnCAD.Functional.AmountMinor != 8700 || lnCAD.DeMinimisFlag {
		t.Fatalf("CAD claim line unexpected: %+v err=%v", lnCAD, err)
	}
	lnHW, err := svc.AddExpenseClaimLine(ctx, owner, "example-studio", claim.ID, ledger.AddClaimLineInput{
		ExpenseDate:     "2026-02-20",
		Merchant:        "Example Networks Inc.",
		AccountCode:     "1500",
		Currency:        "USD",
		Amount:          "2640.00",
		BusinessPurpose: "Office networking switch",
		PaymentMethod:   "Apple Card",
		AttachmentID:    att1.ID,
	})
	if err != nil || !lnHW.DeMinimisFlag {
		t.Fatalf("expected DeMinimisFlag=true on $2,640.00 hardware, got %+v err=%v", lnHW, err)
	}
	if _, err := svc.LinkAttachment(ctx, owner, "example-studio", att1.ID, "expense_claim_line", lnHW.ID); err != nil {
		t.Fatalf("LinkAttachment to claim line: %v", err)
	}
	if _, err := svc.SubmitExpenseClaim(ctx, owner, "example-studio", claim.ID); err != nil {
		t.Fatalf("SubmitExpenseClaim: %v", err)
	}
	approvedClaim, accrualJE, err := svc.ApproveExpenseClaim(ctx, owner, "example-studio", claim.ID, "2200")
	if err != nil || approvedClaim.Status != "approved" || accrualJE.TotalDebit.AmountMinor != 272700 {
		t.Fatalf("ApproveExpenseClaim failed: claim=%+v je=%+v err=%v", approvedClaim, accrualJE, err)
	}
	settledClaim, _, err := svc.SettleExpenseClaim(ctx, owner, "example-studio", claim.ID, "1000", "2200", "2026-03-02")
	if err != nil || settledClaim.Status != "settled" {
		t.Fatalf("SettleExpenseClaim failed: %+v err=%v", settledClaim, err)
	}

	// Verify 2200 Reimbursements Payable cleared cleanly to $0.00!
	tb, err := svc.TrialBalance(ctx, owner, "example-studio", "2026-03-31", false)
	if err != nil || !tb.Balanced {
		t.Fatalf("TrialBalance failed: %+v err=%v", tb, err)
	}
	for _, r := range tb.Accounts {
		if r.Code == "2200" && r.Net.AmountMinor != 0 {
			t.Fatalf("expected Reimbursements Payable (2200) to settle to $0.00, got %d", r.Net.AmountMinor)
		}
	}

	// 6. Full cryptographic audit hash chain + balance verification passes!
	vrep, err := svc.Verify(ctx, owner)
	if err != nil || !vrep.Healthy {
		t.Fatalf("Verify failed: %+v err=%v", vrep, err)
	}
}
