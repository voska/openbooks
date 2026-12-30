package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/export"
	"github.com/voska/openbooks/internal/ledger"
)

// CounterpartyCmd manages Customers, Vendors, Owners, and Employees.
type CounterpartyCmd struct {
	Create    CounterpartyCreateCmd    `cmd:"" help:"Create a customer, vendor, owner, or employee."`
	List      CounterpartyListCmd      `cmd:"" help:"List counterparties."`
	RevealTIN CounterpartyRevealTINCmd `cmd:"" name:"reveal-tin" help:"Decrypt a vendor's TIN (owner/accountant only, audited)."`
}

// CounterpartyCreateCmd adds a counterparty.
type CounterpartyCreateCmd struct {
	Code       string `arg:"" help:"Unique counterparty slug (e.g., acme-corp)."`
	Name       string `required:"" help:"Display/legal name."`
	Email      string `help:"Contact email."`
	Customer   bool   `help:"Mark as customer."`
	Vendor     bool   `help:"Mark as vendor."`
	Owner      bool   `help:"Mark as owner."`
	Employee   bool   `help:"Mark as employee."`
	Currency   string `default:"USD" help:"Default currency."`
	Terms      int    `default:"30" help:"Default payment terms in days."`
	Eligible10 bool   `name:"1099-eligible" help:"Track for US 1099-NEC/MISC reporting."`
	TaxClass   string `name:"tax-class" default:"other" help:"Tax classification (individual, llc_c, ccorp, etc.)."`
	W9Status   string `name:"w9-status" help:"W-9 status (missing, requested, received, exempt)."`
	TIN        string `help:"Optional SSN/EIN (encrypted via BOOKS_MASTER_KEY at rest)."`
}

// Run executes `books counterparty create`.
func (c *CounterpartyCreateCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	cp, err := b.CreateCounterparty(ctx, entitySlug, ledger.CreateCounterpartyInput{
		Code:              c.Code,
		Name:              c.Name,
		Email:             c.Email,
		IsCustomer:        c.Customer,
		IsVendor:          c.Vendor,
		IsOwner:           c.Owner,
		IsEmployee:        c.Employee,
		DefaultCurrency:   domain.Currency(c.Currency),
		PaymentTermsDays:  c.Terms,
		Is1099Eligible:    c.Eligible10,
		TaxClassification: c.TaxClass,
		W9Status:          c.W9Status,
		TIN:               c.TIN,
	})
	if err != nil {
		return err
	}
	rows := [][]string{{cp.Code, cp.Name, string(cp.DefaultCurrency), fmt.Sprintf("%t", cp.Is1099Eligible), cp.W9Status, fmt.Sprintf("%t", cp.HasTIN)}}
	return emitResult(g, "counterparty create", entitySlug, cp, []string{"CODE", "NAME", "CCY", "1099", "W9", "HAS TIN"}, rows)
}

// CounterpartyListCmd lists counterparties.
type CounterpartyListCmd struct{}

// Run executes `books counterparty list`.
func (c *CounterpartyListCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	list, err := b.ListCounterparties(ctx, entitySlug)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, cp := range list {
		rows = append(rows, []string{cp.Code, cp.Name, string(cp.DefaultCurrency), fmt.Sprintf("%t", cp.IsCustomer), fmt.Sprintf("%t", cp.IsVendor), fmt.Sprintf("%t", cp.Is1099Eligible), cp.W9Status})
	}
	return emitResult(g, "counterparty list", entitySlug, list, []string{"CODE", "NAME", "CCY", "CUST", "VEND", "1099", "W9"}, rows)
}

// CounterpartyRevealTINCmd decrypts a vendor TIN with audit logging.
type CounterpartyRevealTINCmd struct {
	Code string `arg:"" help:"Counterparty slug."`
}

// Run executes `books counterparty reveal-tin`.
func (c *CounterpartyRevealTINCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	tin, err := b.RevealCounterpartyTIN(ctx, entitySlug, c.Code)
	if err != nil {
		return err
	}
	res := map[string]string{"code": c.Code, "tin": tin}
	return emitResult(g, "counterparty reveal-tin", entitySlug, res, []string{"CODE", "TIN"}, [][]string{{c.Code, tin}})
}

// DocumentCmd manages commercial AR/AP documents.
type DocumentCmd struct {
	Create DocumentCreateCmd `cmd:"" help:"Create a draft Estimate, Invoice, Credit Note, Bill, or Vendor Credit."`
	Issue  DocumentIssueCmd  `cmd:"" help:"Issue a draft document and post its GL journal entry."`
	Void   DocumentVoidCmd   `cmd:"" help:"Void an issued document via immutable reversal."`
	List   DocumentListCmd   `cmd:"" help:"List commercial documents."`
}

// DocumentCreateCmd drafts a document.
type DocumentCreateCmd struct {
	Type         string   `required:"" enum:"estimate,invoice,credit_note,bill,vendor_credit" help:"Document type."`
	Number       string   `help:"Optional custom document number."`
	Counterparty string   `required:"" help:"Counterparty slug."`
	IssueDate    string   `name:"issue-date" required:"" help:"Issue date YYYY-MM-DD."`
	DueDate      string   `name:"due-date" help:"Due date YYYY-MM-DD."`
	Currency     string   `help:"ISO-4217 currency."`
	FXRate       string   `name:"fx-rate" help:"Explicit FX rate for foreign currency documents."`
	Memo         string   `help:"Optional memo."`
	Line         []string `required:"" help:"Line as ACCT:AMOUNT:DESCRIPTION (repeatable)."`
}

// Run executes `books document create`.
func (c *DocumentCreateCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	var lines []ledger.CreateDocumentLineInput
	for _, spec := range c.Line {
		parts := strings.SplitN(spec, ":", 3)
		if len(parts) < 2 {
			return errfmt.New(errfmt.ExitUsage, "invalid_line", fmt.Sprintf("invalid --line %q (use ACCT:AMOUNT[:DESCRIPTION])", spec), "", nil)
		}
		desc := ""
		if len(parts) == 3 {
			desc = parts[2]
		}
		lines = append(lines, ledger.CreateDocumentLineInput{AccountCode: parts[0], Amount: parts[1], Description: desc})
	}
	doc, err := b.CreateDocument(ctx, entitySlug, ledger.CreateDocumentInput{
		DocType:          c.Type,
		DocNumber:        c.Number,
		CounterpartyCode: c.Counterparty,
		IssueDate:        c.IssueDate,
		DueDate:          c.DueDate,
		Currency:         domain.Currency(c.Currency),
		FXRate:           c.FXRate,
		Memo:             c.Memo,
		Lines:            lines,
	})
	if err != nil {
		return err
	}
	rows := [][]string{{doc.ID, doc.DocType, doc.DocNumber, doc.CounterpartyName, fmtMoney(doc.NativeTotal), fmtMoney(doc.FunctionalTotal), doc.Status}}
	return emitResult(g, "document create", entitySlug, doc, []string{"ID", "TYPE", "NUMBER", "COUNTERPARTY", "NATIVE", "FUNCTIONAL", "STATUS"}, rows)
}

// DocumentIssueCmd issues a draft document.
type DocumentIssueCmd struct {
	ID string `arg:"" help:"Document ULID or number."`
}

// Run executes `books document issue`.
func (c *DocumentIssueCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	doc, je, err := b.IssueDocument(ctx, entitySlug, c.ID)
	if err != nil {
		return err
	}
	res := map[string]any{"document": doc, "entry": je}
	return emitResult(g, "document issue", entitySlug, res, []string{"ID", "NUMBER", "STATUS", "ENTRY"}, [][]string{{doc.ID, doc.DocNumber, doc.Status, derefStr(doc.PostedEntryID)}})
}

// DocumentVoidCmd voids an issued document.
type DocumentVoidCmd struct {
	ID     string `arg:"" help:"Document ULID or number."`
	Reason string `help:"Reason for voiding."`
}

// Run executes `books document void`.
func (c *DocumentVoidCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	doc, err := b.VoidDocument(ctx, entitySlug, c.ID, c.Reason)
	if err != nil {
		return err
	}
	return emitResult(g, "document void", entitySlug, doc, []string{"ID", "NUMBER", "STATUS", "VOID ENTRY"}, [][]string{{doc.ID, doc.DocNumber, doc.Status, derefStr(doc.VoidEntryID)}})
}

// DocumentListCmd lists commercial documents.
type DocumentListCmd struct {
	Type   string `help:"Filter by estimate, invoice, credit_note, bill, or vendor_credit."`
	Status string `help:"Filter by draft, issued, partial, paid, or void."`
}

// Run executes `books document list`.
func (c *DocumentListCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	list, err := b.ListDocuments(ctx, entitySlug, c.Type, c.Status)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, d := range list {
		rows = append(rows, []string{d.ID, d.DocType, d.DocNumber, d.IssueDate, d.DueDate, d.CounterpartyName, fmtMoney(d.NativeTotal), d.Status})
	}
	return emitResult(g, "document list", entitySlug, list, []string{"ID", "TYPE", "NUMBER", "ISSUE", "DUE", "COUNTERPARTY", "TOTAL", "STATUS"}, rows)
}

// PaymentCmd records customer receipts and vendor payouts.
type PaymentCmd struct {
	Record PaymentRecordCmd `cmd:"" help:"Record a payment and allocate against open AR/AP documents."`
}

// PaymentRecordCmd records a payment with allocations.
type PaymentRecordCmd struct {
	Direction    string   `required:"" enum:"inflow,outflow" help:"inflow (AR receipt) or outflow (AP payout)."`
	Counterparty string   `required:"" help:"Counterparty slug."`
	BankAccount  string   `name:"bank-account" default:"1000" help:"Bank/card ledger account code."`
	Date         string   `required:"" help:"Payment date YYYY-MM-DD."`
	Method       string   `default:"ach" enum:"ach,wire,check,card,stripe,paypal,airwallex,cash" help:"Payment method (drives IRC §6050W 1099 exclusion)."`
	Currency     string   `help:"Payment currency."`
	Amount       string   `required:"" help:"Payment amount."`
	FXRate       string   `name:"fx-rate" help:"Settlement FX rate for foreign currency payments."`
	Ref          string   `help:"External reference."`
	Memo         string   `help:"Optional memo."`
	Allocate     []string `help:"Allocation as DOC_ID_OR_NUM:AMOUNT (repeatable)."`
}

// Run executes `books payment record`.
func (c *PaymentRecordCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	var allocs []ledger.PaymentAllocationInput
	for _, spec := range c.Allocate {
		docID, amt, ok := strings.Cut(spec, ":")
		if !ok {
			return errfmt.New(errfmt.ExitUsage, "invalid_allocation", fmt.Sprintf("invalid --allocate %q (use DOC_ID:AMOUNT)", spec), "", nil)
		}
		allocs = append(allocs, ledger.PaymentAllocationInput{DocumentID: docID, Amount: amt})
	}
	pay, err := b.RecordPayment(ctx, entitySlug, ledger.RecordPaymentInput{
		Direction:        c.Direction,
		CounterpartyCode: c.Counterparty,
		BankAccountCode:  c.BankAccount,
		PaymentDate:      c.Date,
		PaymentMethod:    c.Method,
		Currency:         domain.Currency(c.Currency),
		Amount:           c.Amount,
		FXRate:           c.FXRate,
		Reference:        c.Ref,
		Memo:             c.Memo,
		Allocations:      allocs,
	})
	if err != nil {
		return err
	}
	rows := [][]string{{pay.ID, pay.Direction, pay.PaymentMethod, pay.PaymentDate, pay.CounterpartyName, fmtMoney(pay.Native), fmtMoney(pay.Functional), pay.JournalEntryID}}
	return emitResult(g, "payment record", entitySlug, pay, []string{"ID", "DIR", "METHOD", "DATE", "COUNTERPARTY", "NATIVE", "FUNCTIONAL", "ENTRY"}, rows)
}

// PnLCmd runs Accrual or Cash Basis Profit & Loss.
type PnLCmd struct {
	From             string `required:"" help:"Start date YYYY-MM-DD."`
	To               string `required:"" help:"End date YYYY-MM-DD."`
	Basis            string `help:"accrual or cash (defaults to entity default_basis)."`
	ExcludeAdjusting bool   `name:"exclude-adjusting" help:"Exclude CPA adjusting journal entries."`
}

// Run executes `books report pnl`.
func (c *PnLCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	rep, err := b.ProfitAndLoss(ctx, entitySlug, c.From, c.To, domain.AccountingBasis(c.Basis), c.ExcludeAdjusting)
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, r := range rep.Revenue {
		rows = append(rows, []string{"Revenue", r.Code, r.Name, fmtMoney(r.Amount)})
	}
	for _, r := range rep.COGS {
		rows = append(rows, []string{"COGS", r.Code, r.Name, fmtMoney(r.Amount)})
	}
	for _, r := range rep.OperatingExpense {
		rows = append(rows, []string{"Expense", r.Code, r.Name, fmtMoney(r.Amount)})
	}
	rows = append(rows, []string{"NET INCOME (" + string(rep.Basis) + ")", "", "", fmtMoney(rep.NetIncome)})
	return emitResult(g, "report pnl", entitySlug, rep, []string{"SECTION", "CODE", "ACCOUNT", "AMOUNT"}, rows)
}

// BalanceSheetCmd computes a point-in-time Balance Sheet.
type BalanceSheetCmd struct {
	AsOf string `name:"as-of" help:"Cutoff date YYYY-MM-DD."`
}

// Run executes `books report balance-sheet`.
func (c *BalanceSheetCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	rep, err := b.BalanceSheet(ctx, entitySlug, c.AsOf)
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, a := range rep.Assets {
		rows = append(rows, []string{"Asset", a.Code, a.Name, fmtMoney(a.Amount)})
	}
	rows = append(rows, []string{"TOTAL ASSETS", "", "", fmtMoney(rep.TotalAssets)})
	for _, l := range rep.Liabilities {
		rows = append(rows, []string{"Liability", l.Code, l.Name, fmtMoney(l.Amount)})
	}
	for _, e := range rep.Equity {
		rows = append(rows, []string{"Equity", e.Code, e.Name, fmtMoney(e.Amount)})
	}
	rows = append(rows, []string{"Current Net Income", "", "", fmtMoney(rep.CurrentNetIncome)})
	rows = append(rows, []string{"TOTAL L + E (balanced=" + fmt.Sprintf("%t", rep.Balanced) + ")", "", "", fmtMoney(rep.TotalLiabilitiesAndEquity)})
	return emitResult(g, "report balance-sheet", entitySlug, rep, []string{"SECTION", "CODE", "ACCOUNT", "AMOUNT"}, rows)
}

// CashFlowCmd computes indirect-method Cash Flow Statement.
type CashFlowCmd struct {
	From string `required:"" help:"Start date YYYY-MM-DD."`
	To   string `required:"" help:"End date YYYY-MM-DD."`
}

// Run executes `books report cash-flow`.
func (c *CashFlowCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	rep, err := b.CashFlowStatement(ctx, entitySlug, c.From, c.To)
	if err != nil {
		return err
	}
	rows := [][]string{
		{"Net Income", fmtMoney(rep.NetIncome)},
		{"Operating Cash Flow", fmtMoney(rep.OperatingCashFlow)},
		{"Investing Cash Flow", fmtMoney(rep.InvestingCashFlow)},
		{"Financing Cash Flow", fmtMoney(rep.FinancingCashFlow)},
		{"Net Change in Cash", fmtMoney(rep.NetChangeInCash)},
		{"Opening Cash", fmtMoney(rep.OpeningCash)},
		{"Ending Cash", fmtMoney(rep.EndingCash)},
		{"Tied Out", fmt.Sprintf("%t", rep.TiedOut)},
	}
	return emitResult(g, "report cash-flow", entitySlug, rep, []string{"LINE", "AMOUNT"}, rows)
}

// GLCmd outputs General Ledger detail.
type GLCmd struct {
	From    string `help:"Start date YYYY-MM-DD."`
	To      string `help:"End date YYYY-MM-DD."`
	Account string `help:"Optional account code filter."`
}

// Run executes `books report gl`.
func (c *GLCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	list, err := b.GeneralLedger(ctx, entitySlug, c.From, c.To, c.Account)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, r := range list {
		rows = append(rows, []string{r.EntryDate, "#" + strconv.FormatInt(r.EntryNumber, 10), r.AccountCode, string(r.Direction), fmtMoney(r.Functional), fmtMoney(r.RunningBalance), r.Description})
	}
	return emitResult(g, "report gl", entitySlug, list, []string{"DATE", "NO", "ACCT", "DIR", "AMOUNT", "RUNNING", "DESCRIPTION"}, rows)
}

// AgingCmd runs AR or AP Aging.
type AgingCmd struct {
	Side string `default:"ar" enum:"ar,ap" help:"ar or ap."`
	AsOf string `name:"as-of" help:"Cutoff date YYYY-MM-DD."`
}

// Run executes `books report aging`.
func (c *AgingCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	rep, err := b.Aging(ctx, entitySlug, c.Side, c.AsOf)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(rep.Items)+1)
	for _, it := range rep.Items {
		rows = append(rows, []string{it.DocNumber, it.CounterpartyName, it.DueDate, strconv.Itoa(it.DaysPastDue), it.Bucket, fmtMoney(it.OpenFunctional)})
	}
	rows = append(rows, []string{"TOTAL OPEN", "", "", "", "", fmtMoney(rep.TotalOpen)})
	return emitResult(g, "report aging", entitySlug, rep, []string{"DOC", "COUNTERPARTY", "DUE", "PAST DUE", "BUCKET", "OPEN"}, rows)
}

// Report1099Cmd runs tax-year-versioned 1099-NEC/MISC summary.
type Report1099Cmd struct {
	Year int `required:"" help:"Tax year (e.g., 2025 or 2026)."`
}

// Run executes `books report 1099`.
func (c *Report1099Cmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	rep, err := b.Report1099(ctx, entitySlug, c.Year)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(rep.Vendors))
	for _, v := range rep.Vendors {
		rows = append(rows, []string{v.CounterpartyCode, v.CounterpartyName, fmtMoney(v.ReportableTotal), fmtMoney(v.ExcludedCardTotal), fmt.Sprintf("%t", v.MeetsThreshold), v.W9Status, fmt.Sprintf("%t", v.MissingW9Alert)})
	}
	return emitResult(g, "report 1099", entitySlug, rep, []string{"CODE", "VENDOR", "REPORTABLE", "EXCLUDED (CARD/6050W)", "FILE 1099", "W9", "MISSING W9"}, rows)
}

// SanityCheckCmd runs pre-export CPA tie-out checks.
type SanityCheckCmd struct {
	Year int `required:"" help:"Tax year."`
}

// Run executes `books report sanity-check`.
func (c *SanityCheckCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	rep, err := b.SanityCheck(ctx, entitySlug, c.Year)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(rep.Checks))
	for _, ch := range rep.Checks {
		rows = append(rows, []string{ch.Name, ch.Severity, fmt.Sprintf("%t", ch.Passed), ch.Detail})
	}
	return emitResult(g, "report sanity-check", entitySlug, rep, []string{"CHECK", "SEVERITY", "PASSED", "DETAIL"}, rows)
}

// ExportCmd exports accountant-ready handoff archives.
type ExportCmd struct {
	CPAPacket ExportCPAPacketCmd `cmd:"" name:"cpa-packet" help:"Export a verified CPA Tax-Preparer ZIP packet."`
}

// ExportCPAPacketCmd writes a CPA ZIP packet to disk.
type ExportCPAPacketCmd struct {
	Year     int    `required:"" help:"Tax year (e.g., 2026)."`
	Out      string `short:"o" required:"" help:"Destination .zip file path."`
	Basis    string `help:"Optional accounting basis override (accrual or cash)."`
	Override bool   `help:"Export even if pre-export sanity-check fails (recorded on cover sheet)."`
}

// Run executes `books export cpa-packet`.
func (c *ExportCPAPacketCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	f, err := os.Create(c.Out) //nolint:gosec // user-selected export zip path
	if err != nil {
		return errfmt.New(errfmt.ExitUsage, "create_zip_failed", err.Error(), "", err)
	}
	defer func() { _ = f.Close() }()

	sum, expErr := b.ExportCPAPacket(ctx, entitySlug, export.CPAPacketOptions{
		TaxYear:  c.Year,
		Basis:    domain.AccountingBasis(c.Basis),
		Override: c.Override,
	}, f)
	if expErr != nil {
		_ = f.Close()
		_ = os.Remove(c.Out)
		return expErr
	}
	rows := [][]string{
		{"out", c.Out},
		{"entity", sum.EntitySlug},
		{"tax_year", strconv.Itoa(sum.TaxYear)},
		{"basis", string(sum.Basis)},
		{"files_included", strconv.Itoa(len(sum.FilesIncluded))},
		{"attachments_packed", strconv.Itoa(sum.AttachmentsPacked)},
		{"sanity_ready", fmt.Sprintf("%t", sum.SanityCheckReady)},
	}
	return emitResult(g, "export cpa-packet", entitySlug, sum, []string{"FIELD", "VALUE"}, rows)
}
