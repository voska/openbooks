// Package export builds deterministic CPA Tax-Preparer ZIP packets containing
// tie-out verified financial schedules, 1099 summaries, §179 hardware flags, and bundled receipts.
package export

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
)

// CPAPacketOptions configures a tax-year CPA handoff ZIP export.
type CPAPacketOptions struct {
	TaxYear  int
	Basis    domain.AccountingBasis // Optional override; defaults to entity's default_basis
	Override bool                   // Allow export even if pre-export sanity-check fails (recorded on cover!)
}

// CPAPacketSummary reports generated schedules, tie-out status, and bundled attachment count.
type CPAPacketSummary struct {
	EntitySlug        string                   `json:"entity_slug"`
	TaxYear           int                      `json:"tax_year"`
	Basis             domain.AccountingBasis   `json:"basis"`
	SanityCheckReady  bool                     `json:"sanity_check_ready"`
	OverrideRecorded  bool                     `json:"override_recorded"`
	FilesIncluded     []string                 `json:"files_included"`
	AttachmentsPacked int                      `json:"attachments_packed"`
	SanityCheck       ledger.SanityCheckReport `json:"sanity_check"`
}

// BuildCPAPacket executes pre-export sanity checks and writes a complete CPA Tax-Preparer
// ZIP archive to w (all 11 schedules + referenced blobs from BlobStore).
func BuildCPAPacket(ctx context.Context, svc *ledger.Service, actor auth.Actor, entitySlug string, opts CPAPacketOptions, w io.Writer) (CPAPacketSummary, error) {
	if err := actor.Authorize(auth.PermExportCPA, entitySlug); err != nil {
		return CPAPacketSummary{}, err
	}
	ent, err := svc.GetEntity(ctx, actor, entitySlug)
	if err != nil {
		return CPAPacketSummary{}, err
	}
	if opts.TaxYear < 2000 || opts.TaxYear > 2100 {
		return CPAPacketSummary{}, errfmt.New(errfmt.ExitUsage, "invalid_tax_year", "tax_year must be a 4-digit year", "", nil)
	}
	basis := opts.Basis
	if basis == "" {
		basis = ent.DefaultBasis
	}

	sanity, err := svc.SanityCheck(ctx, actor, ent.Slug, opts.TaxYear)
	if err != nil {
		return CPAPacketSummary{}, err
	}
	if !sanity.Ready && !opts.Override {
		return CPAPacketSummary{
			EntitySlug:       ent.Slug,
			TaxYear:          opts.TaxYear,
			Basis:            basis,
			SanityCheckReady: false,
			SanityCheck:      sanity,
		}, errfmt.New(
			errfmt.ExitInvariantViolation,
			"cpa_packet_sanity_failed",
			"pre-export CPA sanity checks failed (unbalanced books, broken audit chain, or open review queue)",
			"Resolve failing checks first, or pass --override to record an explicit override warning on the cover sheet.",
			nil,
		)
	}

	fromDate := strconv.Itoa(opts.TaxYear) + "-01-01"
	toDate := strconv.Itoa(opts.TaxYear) + "-12-31"

	tbAdj, err := svc.TrialBalance(ctx, actor, ent.Slug, toDate, false)
	if err != nil {
		return CPAPacketSummary{}, err
	}
	tbUnadj, err := svc.TrialBalance(ctx, actor, ent.Slug, toDate, true)
	if err != nil {
		return CPAPacketSummary{}, err
	}
	pnlAccrual, err := svc.ProfitAndLoss(ctx, actor, ent.Slug, fromDate, toDate, domain.BasisAccrual, false)
	if err != nil {
		return CPAPacketSummary{}, err
	}
	pnlCash, err := svc.ProfitAndLoss(ctx, actor, ent.Slug, fromDate, toDate, domain.BasisCash, false)
	if err != nil {
		return CPAPacketSummary{}, err
	}
	bs, err := svc.BalanceSheet(ctx, actor, ent.Slug, toDate)
	if err != nil {
		return CPAPacketSummary{}, err
	}
	cf, err := svc.CashFlowStatement(ctx, actor, ent.Slug, fromDate, toDate)
	if err != nil {
		return CPAPacketSummary{}, err
	}
	gl, err := svc.GeneralLedger(ctx, actor, ent.Slug, fromDate, toDate, "")
	if err != nil {
		return CPAPacketSummary{}, err
	}
	arAging, err := svc.Aging(ctx, actor, ent.Slug, "ar", toDate)
	if err != nil {
		return CPAPacketSummary{}, err
	}
	apAging, err := svc.Aging(ctx, actor, ent.Slug, "ap", toDate)
	if err != nil {
		return CPAPacketSummary{}, err
	}
	recons, err := svc.ListReconciliations(ctx, actor, ent.Slug, "")
	if err != nil {
		return CPAPacketSummary{}, err
	}
	r1099, err := svc.Report1099(ctx, actor, ent.Slug, opts.TaxYear)
	if err != nil {
		return CPAPacketSummary{}, err
	}
	claims, err := svc.ListExpenseClaims(ctx, actor, ent.Slug, "")
	if err != nil {
		return CPAPacketSummary{}, err
	}
	attachments, err := svc.ListAttachments(ctx, actor, ent.Slug, false)
	if err != nil {
		return CPAPacketSummary{}, err
	}

	zw := zip.NewWriter(w)
	var files []string
	addCSV := func(name string, header []string, rows [][]string) error {
		var buf bytes.Buffer
		cw := csv.NewWriter(&buf)
		_ = cw.Write(header)
		for _, r := range rows {
			_ = cw.Write(r)
		}
		cw.Flush()
		if err := cw.Error(); err != nil {
			return fmt.Errorf("csv %s: %w", name, err)
		}
		f, err := zw.Create(name)
		if err != nil {
			return fmt.Errorf("zip create %s: %w", name, err)
		}
		if _, err := f.Write(buf.Bytes()); err != nil {
			return fmt.Errorf("zip write %s: %w", name, err)
		}
		files = append(files, name)
		return nil
	}

	// 00: Cover & Tie-Out Checks
	coverRows := [][]string{
		{"entity_slug", ent.Slug, "info"},
		{"legal_name", ent.LegalName, "info"},
		{"tax_form", string(ent.TaxForm), "info"},
		{"tax_year", strconv.Itoa(opts.TaxYear), "info"},
		{"default_basis", string(basis), "info"},
		{"sanity_ready", fmt.Sprintf("%t", sanity.Ready), "info"},
		{"override_recorded", fmt.Sprintf("%t", !sanity.Ready && opts.Override), "info"},
	}
	for _, chk := range sanity.Checks {
		coverRows = append(coverRows, []string{chk.Name, fmt.Sprintf("passed=%t (%s)", chk.Passed, chk.Detail), chk.Severity})
	}
	if err := addCSV("00-cover-and-tieout-checks.csv", []string{"CHECK", "RESULT", "SEVERITY"}, coverRows); err != nil {
		return CPAPacketSummary{}, err
	}

	// 01: Trial Balance (Unadjusted | Adjustments | Adjusted + Tax Line Code)
	unadjMap := map[string]int64{}
	for _, r := range tbUnadj.Accounts {
		unadjMap[r.Code] = r.Net.AmountMinor
	}
	tbRows := make([][]string, 0, len(tbAdj.Accounts))
	for _, r := range tbAdj.Accounts {
		unadj := unadjMap[r.Code]
		adjDelta := r.Net.AmountMinor - unadj
		uDisp, _ := domain.Money{AmountMinor: unadj, Currency: tbAdj.Currency}.FormatDecimal()
		aDisp, _ := domain.Money{AmountMinor: adjDelta, Currency: tbAdj.Currency}.FormatDecimal()
		taxCode := ""
		if r.TaxLineCode != nil {
			taxCode = *r.TaxLineCode
		}
		tbRows = append(tbRows, []string{r.Code, r.Name, string(r.AccountType), taxCode, uDisp, aDisp, r.Net.Amount})
	}
	if err := addCSV("01-trial-balance.csv", []string{"CODE", "ACCOUNT", "TYPE", "TAX_LINE_CODE", "UNADJUSTED", "ADJUSTMENTS", "ADJUSTED"}, tbRows); err != nil {
		return CPAPacketSummary{}, err
	}

	// 02: Profit & Loss (Accrual & Cash)
	pnlRows := [][]string{}
	appendPnL := func(label string, p ledger.ProfitAndLossReport) {
		for _, r := range p.Revenue {
			pnlRows = append(pnlRows, []string{label, "Revenue", r.Code, r.Name, derefPtr(r.TaxLineCode), r.Amount.Amount})
		}
		for _, r := range p.COGS {
			pnlRows = append(pnlRows, []string{label, "COGS", r.Code, r.Name, derefPtr(r.TaxLineCode), r.Amount.Amount})
		}
		for _, r := range p.OperatingExpense {
			pnlRows = append(pnlRows, []string{label, "Operating Expense", r.Code, r.Name, derefPtr(r.TaxLineCode), r.Amount.Amount})
		}
		pnlRows = append(pnlRows, []string{label, "NET INCOME", "", "", "", p.NetIncome.Amount})
	}
	appendPnL("accrual", pnlAccrual)
	appendPnL("cash", pnlCash)
	if err := addCSV("02-profit-and-loss.csv", []string{"BASIS", "SECTION", "CODE", "ACCOUNT", "TAX_LINE_CODE", "AMOUNT"}, pnlRows); err != nil {
		return CPAPacketSummary{}, err
	}

	// 03: Balance Sheet
	bsRows := [][]string{}
	for _, a := range bs.Assets {
		bsRows = append(bsRows, []string{"Asset", a.Code, a.Name, a.Amount.Amount})
	}
	bsRows = append(bsRows, []string{"TOTAL ASSETS", "", "", bs.TotalAssets.Amount})
	for _, l := range bs.Liabilities {
		bsRows = append(bsRows, []string{"Liability", l.Code, l.Name, l.Amount.Amount})
	}
	bsRows = append(bsRows, []string{"TOTAL LIABILITIES", "", "", bs.TotalLiabilities.Amount})
	for _, e := range bs.Equity {
		bsRows = append(bsRows, []string{"Equity", e.Code, e.Name, e.Amount.Amount})
	}
	bsRows = append(bsRows, []string{"Current Net Income", "", "", bs.CurrentNetIncome.Amount})
	bsRows = append(bsRows, []string{"TOTAL LIABILITIES + EQUITY", "", "", bs.TotalLiabilitiesAndEquity.Amount})
	if err := addCSV("03-balance-sheet.csv", []string{"SECTION", "CODE", "ACCOUNT", "AMOUNT"}, bsRows); err != nil {
		return CPAPacketSummary{}, err
	}

	// 04: Cash Flow Statement
	cfRows := [][]string{
		{"Net Income", cf.NetIncome.Amount},
		{"Operating Cash Flow", cf.OperatingCashFlow.Amount},
		{"Investing Cash Flow", cf.InvestingCashFlow.Amount},
		{"Financing Cash Flow", cf.FinancingCashFlow.Amount},
		{"Net Change in Cash", cf.NetChangeInCash.Amount},
		{"Opening Cash", cf.OpeningCash.Amount},
		{"Ending Cash", cf.EndingCash.Amount},
		{"Tied Out", fmt.Sprintf("%t", cf.TiedOut)},
	}
	if err := addCSV("04-cash-flow.csv", []string{"LINE", "AMOUNT"}, cfRows); err != nil {
		return CPAPacketSummary{}, err
	}

	// 05: General Ledger Detail
	glRows := make([][]string, 0, len(gl))
	for _, r := range gl {
		glRows = append(glRows, []string{
			r.EntryID, strconv.FormatInt(r.EntryNumber, 10), r.EntryDate, string(r.EntryKind),
			fmt.Sprintf("%t", r.IsAdjusting), r.AccountCode, r.AccountName, string(r.Direction),
			r.Native.Amount, string(r.Native.Currency), r.FXRate, r.Functional.Amount, r.RunningBalance.Amount,
			r.Description, derefPtr(r.Reference), r.Memo, fmt.Sprintf("%t", r.Reconciled),
		})
	}
	if err := addCSV("05-general-ledger-detail.csv", []string{
		"ENTRY_ID", "ENTRY_NO", "DATE", "KIND", "IS_AJE", "ACCT_CODE", "ACCOUNT", "DIRECTION",
		"NATIVE_AMOUNT", "CURRENCY", "FX_RATE", "FUNCTIONAL_AMOUNT", "RUNNING_BALANCE",
		"DESCRIPTION", "REFERENCE", "MEMO", "RECONCILED",
	}, glRows); err != nil {
		return CPAPacketSummary{}, err
	}

	// 06: AR & AP Aging
	agingRows := [][]string{}
	for _, it := range arAging.Items {
		agingRows = append(agingRows, []string{"AR", it.DocNumber, it.CounterpartyName, it.IssueDate, it.DueDate, strconv.Itoa(it.DaysPastDue), it.Bucket, it.OpenFunctional.Amount})
	}
	for _, it := range apAging.Items {
		agingRows = append(agingRows, []string{"AP", it.DocNumber, it.CounterpartyName, it.IssueDate, it.DueDate, strconv.Itoa(it.DaysPastDue), it.Bucket, it.OpenFunctional.Amount})
	}
	if err := addCSV("06-ar-ap-aging.csv", []string{"SIDE", "DOC_NUMBER", "COUNTERPARTY", "ISSUE_DATE", "DUE_DATE", "DAYS_PAST_DUE", "BUCKET", "OPEN_FUNCTIONAL"}, agingRows); err != nil {
		return CPAPacketSummary{}, err
	}

	// 07: Bank Reconciliations
	recRows := make([][]string, 0, len(recons))
	for _, r := range recons {
		recRows = append(recRows, []string{r.ID, r.AccountCode, r.StatementStartDate, r.StatementEndDate, r.StatementOpening.Amount, r.StatementEnding.Amount, r.ClearedBalance.Amount, r.Variance.Amount, r.Status})
	}
	if err := addCSV("07-bank-reconciliations.csv", []string{"ID", "ACCOUNT", "START", "END", "OPENING", "ENDING", "CLEARED", "VARIANCE", "STATUS"}, recRows); err != nil {
		return CPAPacketSummary{}, err
	}

	// 08: Fixed Assets & >=$2,500 De Minimis Safe Harbor (§179 / Bonus Review)
	assetRows := [][]string{}
	for _, a := range bs.Assets {
		if a.SubType == "fixed_asset" || a.SubType == "accumulated_depreciation" {
			assetRows = append(assetRows, []string{"balance_sheet_fixed_asset", a.Code, a.Name, "", a.Amount.Amount, "fixed asset balance"})
		}
	}
	for _, cl := range claims {
		fullCl, err := svc.GetExpenseClaim(ctx, actor, ent.Slug, cl.ID)
		if err != nil {
			continue
		}
		for _, ln := range fullCl.Lines {
			if ln.DeMinimisFlag && ln.ExpenseDate >= fromDate && ln.ExpenseDate <= toDate {
				assetRows = append(assetRows, []string{"de_minimis_flag_2500", ln.AccountCode, ln.Merchant, ln.ExpenseDate, ln.Functional.Amount, ln.BusinessPurpose})
			}
		}
	}
	if err := addCSV("08-fixed-assets-and-179.csv", []string{"SOURCE", "ACCT_CODE", "ITEM_OR_MERCHANT", "DATE", "AMOUNT", "NOTE"}, assetRows); err != nil {
		return CPAPacketSummary{}, err
	}

	// 09: Vendor 1099 Summary (Versioned Threshold + Excluded Card/Stripe Column)
	v1099Rows := make([][]string, 0, len(r1099.Vendors))
	for _, v := range r1099.Vendors {
		v1099Rows = append(v1099Rows, []string{
			v.CounterpartyCode, v.CounterpartyName, v.TaxClassification, v.W9Status,
			fmt.Sprintf("%t", v.HasTIN), v.ReportableTotal.Amount, v.ExcludedCardTotal.Amount,
			r1099.Threshold.Amount, fmt.Sprintf("%t", v.MeetsThreshold), fmt.Sprintf("%t", v.MissingW9Alert), r1099.RuleCitation,
		})
	}
	if err := addCSV("09-vendor-1099-summary.csv", []string{
		"VENDOR_CODE", "VENDOR_NAME", "TAX_CLASS", "W9_STATUS", "HAS_TIN",
		"REPORTABLE_AMOUNT", "EXCLUDED_CARD_6050W", "THRESHOLD", "FILING_REQUIRED", "MISSING_W9_ALERT", "CITATION",
	}, v1099Rows); err != nil {
		return CPAPacketSummary{}, err
	}

	// 10: Adjustments & Reversals Trace
	ajeRows := [][]string{}
	for _, r := range gl {
		if r.IsAdjusting || r.EntryKind == domain.EntryKindReversal {
			ajeRows = append(ajeRows, []string{r.EntryID, strconv.FormatInt(r.EntryNumber, 10), r.EntryDate, string(r.EntryKind), fmt.Sprintf("%t", r.IsAdjusting), r.AccountCode, string(r.Direction), r.Functional.Amount, r.Description})
		}
	}
	if err := addCSV("10-adjustments-and-reversals.csv", []string{"ENTRY_ID", "ENTRY_NO", "DATE", "KIND", "IS_AJE", "ACCT_CODE", "DIRECTION", "AMOUNT", "DESCRIPTION"}, ajeRows); err != nil {
		return CPAPacketSummary{}, err
	}

	// Styled multi-tab Excel (.xlsx) CPA workpaper workbook.
	xlsxBytes, err := buildCPAWorkbook([]sheetData{
		{name: "Trial Balance", headers: []string{"CODE", "ACCOUNT", "TYPE", "TAX_LINE_CODE", "UNADJUSTED", "ADJUSTMENTS", "ADJUSTED"}, rows: tbRows},
		{name: "Profit & Loss", headers: []string{"BASIS", "SECTION", "CODE", "ACCOUNT", "TAX_LINE_CODE", "AMOUNT"}, rows: pnlRows},
		{name: "Balance Sheet", headers: []string{"SECTION", "CODE", "ACCOUNT", "AMOUNT"}, rows: bsRows},
		{name: "Cash Flow", headers: []string{"LINE", "AMOUNT"}, rows: cfRows},
		{name: "AR & AP Aging", headers: []string{"SIDE", "DOC_NUMBER", "COUNTERPARTY", "ISSUE_DATE", "DUE_DATE", "DAYS_PAST_DUE", "BUCKET", "OPEN_FUNCTIONAL"}, rows: agingRows},
		{name: "Fixed Assets 179", headers: []string{"SOURCE", "ACCT_CODE", "ITEM_OR_MERCHANT", "DATE", "AMOUNT", "NOTE"}, rows: assetRows},
		{name: "Vendor 1099", headers: []string{"VENDOR_CODE", "VENDOR_NAME", "TAX_CLASS", "W9_STATUS", "HAS_TIN", "REPORTABLE_AMOUNT", "EXCLUDED_CARD_6050W", "THRESHOLD", "FILING_REQUIRED", "MISSING_W9_ALERT", "CITATION"}, rows: v1099Rows},
	})
	if err != nil {
		return CPAPacketSummary{}, fmt.Errorf("build xlsx workbook: %w", err)
	}
	if xf, err := zw.Create("00-cpa-workpapers.xlsx"); err != nil {
		return CPAPacketSummary{}, fmt.Errorf("zip create xlsx: %w", err)
	} else if _, err := xf.Write(xlsxBytes); err != nil {
		return CPAPacketSummary{}, fmt.Errorf("zip write xlsx: %w", err)
	}
	files = append(files, "00-cpa-workpapers.xlsx")

	// Formatted PDF 1.4 Executive Summary.
	pdfBytes := buildCPASummaryPDF(ent, opts.TaxYear, sanity, pnlAccrual, pnlCash, bs, cf, r1099)
	if pf, err := zw.Create("00-executive-summary.pdf"); err != nil {
		return CPAPacketSummary{}, fmt.Errorf("zip create pdf: %w", err)
	} else if _, err := pf.Write(pdfBytes); err != nil {
		return CPAPacketSummary{}, fmt.Errorf("zip write pdf: %w", err)
	}
	files = append(files, "00-executive-summary.pdf")

	// Bundle attachments from BlobStore into attachments/
	packed := 0
	for _, att := range attachments {
		_, rc, oErr := svc.OpenAttachment(ctx, actor, ent.Slug, att.ID)
		if oErr != nil {
			continue
		}
		entryName := "attachments/" + att.ID + "_" + strings.ReplaceAll(att.OriginalFilename, "/", "_")
		zf, zErr := zw.Create(entryName)
		if zErr == nil {
			_, _ = io.Copy(zf, rc)
			files = append(files, entryName)
			packed++
		}
		_ = rc.Close()
	}

	// Include machine-readable manifest JSON.
	summary := CPAPacketSummary{
		EntitySlug:        ent.Slug,
		TaxYear:           opts.TaxYear,
		Basis:             basis,
		SanityCheckReady:  sanity.Ready,
		OverrideRecorded:  !sanity.Ready && opts.Override,
		FilesIncluded:     files,
		AttachmentsPacked: packed,
		SanityCheck:       sanity,
	}
	if mf, err := zw.Create("00-manifest.json"); err == nil {
		enc := json.NewEncoder(mf)
		enc.SetIndent("", "  ")
		_ = enc.Encode(summary)
		summary.FilesIncluded = append(summary.FilesIncluded, "00-manifest.json")
	}

	if err := zw.Close(); err != nil {
		return CPAPacketSummary{}, fmt.Errorf("close cpa packet zip: %w", err)
	}
	return summary, nil
}

func derefPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
