package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/voska/openbooks/internal/adapters"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
)

// AttachCmd manages content-addressed receipts, invoices, and statements.
type AttachCmd struct {
	Upload   AttachUploadCmd   `cmd:"" help:"Upload a file into content-addressed blob storage."`
	List     AttachListCmd     `cmd:"" help:"List attachments (--unlinked for receipt inbox)."`
	Download AttachDownloadCmd `cmd:"" help:"Download an attachment blob to disk."`
	Link     AttachLinkCmd     `cmd:"" help:"Link an attachment to a ledger resource."`
	Unlink   AttachUnlinkCmd   `cmd:"" help:"Unlink an attachment from a ledger resource."`
}

// AttachUploadCmd uploads a local file and optionally links it to a target resource.
type AttachUploadCmd struct {
	File          string `arg:"" help:"Path to receipt PDF, image, CSV, or OFX file."`
	MIME          string `help:"Optional MIME type override."`
	ExtractedText string `name:"extracted-text" help:"Optional OCR text."`
	Link          string `help:"Optional link target as TYPE:ID (e.g., journal_entry:01J...)."`
}

// Run executes `books attach upload`.
func (c *AttachUploadCmd) Run(g *Globals) error {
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
	f, err := os.Open(c.File) //nolint:gosec // user-selected attachment file
	if err != nil {
		return errfmt.New(errfmt.ExitUsage, "open_file_failed", err.Error(), "", err)
	}
	defer func() { _ = f.Close() }()

	att, err := b.UploadAttachment(ctx, entitySlug, filepath.Base(c.File), c.MIME, c.ExtractedText, f)
	if err != nil {
		return err
	}
	if strings.TrimSpace(c.Link) != "" {
		tType, tID, ok := strings.Cut(strings.TrimSpace(c.Link), ":")
		if !ok {
			return errfmt.New(errfmt.ExitUsage, "invalid_link", "expected --link TYPE:ID", "", nil)
		}
		link, lErr := b.LinkAttachment(ctx, entitySlug, att.ID, tType, tID)
		if lErr != nil {
			return lErr
		}
		att.Links = append(att.Links, link)
	}
	rows := [][]string{{att.ID, att.OriginalFilename, att.MIMEType, strconv.FormatInt(att.ByteSize, 10), att.SHA256[:16]}}
	return emitResult(g, "attach upload", entitySlug, att, []string{"ID", "FILENAME", "MIME", "BYTES", "SHA256"}, rows)
}

// AttachListCmd lists attachments.
type AttachListCmd struct {
	Unlinked bool `help:"Only show unlinked attachments (receipt inbox)."`
}

// Run executes `books attach list`.
func (c *AttachListCmd) Run(g *Globals) error {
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
	list, err := b.ListAttachments(ctx, entitySlug, c.Unlinked)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, a := range list {
		rows = append(rows, []string{a.ID, a.OriginalFilename, a.MIMEType, strconv.FormatInt(a.ByteSize, 10), a.SHA256[:12]})
	}
	return emitResult(g, "attach list", entitySlug, list, []string{"ID", "FILENAME", "MIME", "BYTES", "SHA256"}, rows)
}

// AttachDownloadCmd streams a stored blob to a local output path.
type AttachDownloadCmd struct {
	ID  string `arg:"" help:"Attachment ULID."`
	Out string `short:"o" required:"" help:"Destination output file path."`
}

// Run executes `books attach download`.
func (c *AttachDownloadCmd) Run(g *Globals) error {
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
	dst, err := os.Create(c.Out) //nolint:gosec // user-selected output file
	if err != nil {
		return errfmt.New(errfmt.ExitUsage, "create_output_failed", err.Error(), "", err)
	}
	defer func() { _ = dst.Close() }()

	att, n, err := b.DownloadAttachment(ctx, entitySlug, c.ID, dst)
	if err != nil {
		_ = dst.Close()
		_ = os.Remove(c.Out)
		return err
	}
	res := map[string]any{"id": att.ID, "out": c.Out, "bytes": n, "sha256": att.SHA256}
	return emitResult(g, "attach download", entitySlug, res, []string{"ID", "OUT", "BYTES"}, [][]string{{att.ID, c.Out, strconv.FormatInt(n, 10)}})
}

// AttachLinkCmd links an attachment to a resource.
type AttachLinkCmd struct {
	ID         string `arg:"" help:"Attachment ULID."`
	TargetType string `arg:"" help:"Target type (journal_entry, expense_claim_line, reconciliation, ...)."`
	TargetID   string `arg:"" help:"Target ULID."`
}

// Run executes `books attach link`.
func (c *AttachLinkCmd) Run(g *Globals) error {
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
	link, err := b.LinkAttachment(ctx, entitySlug, c.ID, c.TargetType, c.TargetID)
	if err != nil {
		return err
	}
	return emitResult(g, "attach link", entitySlug, link, []string{"ATTACHMENT", "TYPE", "TARGET"}, [][]string{{link.AttachmentID, link.TargetType, link.TargetID}})
}

// AttachUnlinkCmd removes an attachment link.
type AttachUnlinkCmd struct {
	ID         string `arg:"" help:"Attachment ULID."`
	TargetType string `arg:"" help:"Target type."`
	TargetID   string `arg:"" help:"Target ULID."`
}

// Run executes `books attach unlink`.
func (c *AttachUnlinkCmd) Run(g *Globals) error {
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
	if err := b.UnlinkAttachment(ctx, entitySlug, c.ID, c.TargetType, c.TargetID); err != nil {
		return err
	}
	res := map[string]any{"unlinked": true, "attachment_id": c.ID, "target_type": c.TargetType, "target_id": c.TargetID}
	return emitResult(g, "attach unlink", entitySlug, res, []string{"ATTACHMENT", "UNLINKED"}, [][]string{{c.ID, "true"}})
}

// SourceCmd manages bank/fintech/payroll connections.
type SourceCmd struct {
	Add     SourceAddCmd     `cmd:"" help:"Register a bank, card, processor, or statement source."`
	List    SourceListCmd    `cmd:"" help:"List configured sources."`
	Sync    SourceSyncCmd    `cmd:"" help:"Pull live transactions from a configured bank, card, processor, or payroll source."`
	Connect SourceConnectCmd `cmd:"" help:"Interactive/token onboarding for Plaid BYOK and SimpleFIN Bridge."`
}

// SourceAddCmd registers a source connection.
type SourceAddCmd struct {
	Name        string `required:"" help:"Unique source name (e.g., mercury-checking)."`
	Adapter     string `required:"" enum:"mercury,stripe,plaid,simplefin,ofxcsv,rippling,gusto,qbo,brex,airwallex,manual" help:"Adapter type."`
	Account     string `help:"Mapped ledger account code (e.g., 1000)."`
	ExternalID  string `name:"external-id" help:"External provider account ID."`
	Institution string `help:"Institution name (used for duplicate-connection guard)."`
	Mask        string `help:"Last 4 digits mask (used for duplicate-connection guard)."`
	CredsJSON   string `name:"credentials-json" help:"JSON credentials to encrypt at rest via BOOKS_MASTER_KEY."`
}

// Run executes `books source add`.
func (c *SourceAddCmd) Run(g *Globals) error {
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
	src, err := b.CreateSource(ctx, entitySlug, ledger.CreateSourceInput{
		Name:              c.Name,
		Adapter:           c.Adapter,
		LedgerAccountCode: c.Account,
		ExternalAccountID: c.ExternalID,
		InstitutionName:   c.Institution,
		AccountMask:       c.Mask,
		CredentialsJSON:   c.CredsJSON,
	})
	if err != nil {
		return err
	}
	rows := [][]string{{src.ID, src.Name, src.Adapter, derefStr(src.LedgerAccountCode), src.Status}}
	return emitResult(g, "source add", entitySlug, src, []string{"ID", "NAME", "ADAPTER", "ACCOUNT", "STATUS"}, rows)
}

// SourceListCmd lists sources.
type SourceListCmd struct{}

// Run executes `books source list`.
func (c *SourceListCmd) Run(g *Globals) error {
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
	list, err := b.ListSources(ctx, entitySlug)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, s := range list {
		rows = append(rows, []string{s.ID, s.Name, s.Adapter, derefStr(s.LedgerAccountCode), s.Status, derefStr(s.LastSyncedAt)})
	}
	return emitResult(g, "source list", entitySlug, list, []string{"ID", "NAME", "ADAPTER", "ACCOUNT", "STATUS", "LAST SYNC"}, rows)
}

// RuleCmd manages deterministic categorization rules.
type RuleCmd struct {
	Create RuleCreateCmd `cmd:"" help:"Create a deterministic categorization rule."`
	List   RuleListCmd   `cmd:"" help:"List active categorization rules."`
}

// RuleCreateCmd creates a rule.
type RuleCreateCmd struct {
	Name              string `required:"" help:"Rule name."`
	Priority          int    `default:"100" help:"Evaluation priority (lower runs first)."`
	MatchCounterparty string `name:"match-counterparty" help:"Case-insensitive regex against counterparty name."`
	MatchMemo         string `name:"match-memo" help:"Case-insensitive regex against memo."`
	Direction         string `default:"any" enum:"any,inflow,outflow" help:"Cashflow direction filter."`
	Account           string `required:"" help:"Target offset account code (e.g., 6100)."`
	FeeAccount        string `name:"fee-account" help:"Optional processor fee account code (e.g., 5100)."`
}

// Run executes `books rule create`.
func (c *RuleCreateCmd) Run(g *Globals) error {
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
	var feePtr *string
	if strings.TrimSpace(c.FeeAccount) != "" {
		v := strings.TrimSpace(c.FeeAccount)
		feePtr = &v
	}
	rule, err := b.CreateRule(ctx, entitySlug, ledger.CreateRuleInput{
		Name:              c.Name,
		Priority:          c.Priority,
		MatchCounterparty: c.MatchCounterparty,
		MatchMemo:         c.MatchMemo,
		Direction:         c.Direction,
		TargetAccountCode: c.Account,
		FeeAccountCode:    feePtr,
	})
	if err != nil {
		return err
	}
	rows := [][]string{{rule.ID, strconv.Itoa(rule.Priority), rule.Name, rule.MatchCounterparty, rule.TargetAccountCode}}
	return emitResult(g, "rule create", entitySlug, rule, []string{"ID", "PRIO", "NAME", "COUNTERPARTY", "TARGET"}, rows)
}

// RuleListCmd lists active categorization rules.
type RuleListCmd struct{}

// Run executes `books rule list`.
func (c *RuleListCmd) Run(g *Globals) error {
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
	list, err := b.ListRules(ctx, entitySlug)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, r := range list {
		rows = append(rows, []string{r.ID, strconv.Itoa(r.Priority), r.Name, r.Direction, r.MatchCounterparty, r.TargetAccountCode})
	}
	return emitResult(g, "rule list", entitySlug, list, []string{"ID", "PRIO", "NAME", "DIR", "MATCH", "TARGET"}, rows)
}

// QueueCmd reviews and resolves Layer-2 staged transactions.
type QueueCmd struct {
	List   QueueListCmd   `cmd:"" help:"List staged transactions."`
	Post   QueuePostCmd   `cmd:"" help:"Post a settled staged transaction to the ledger."`
	Match  QueueMatchCmd  `cmd:"" help:"Match a staged transaction to an existing journal entry."`
	Ignore QueueIgnoreCmd `cmd:"" help:"Ignore a duplicate or non-ledger staged transaction."`
}

// QueueListCmd lists staged items.
type QueueListCmd struct {
	Status string `help:"Filter by pending, unmatched, matched, posted, or ignored."`
	Limit  int    `default:"100" help:"Max rows."`
}

// Run executes `books queue list`.
func (c *QueueListCmd) Run(g *Globals) error {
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
	list, err := b.ListStagedTransactions(ctx, entitySlug, c.Status, c.Limit)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, st := range list {
		rows = append(rows, []string{
			st.ID, st.TransactionDate, st.Status, fmtMoney(st.Amount), st.CounterpartyName, derefStr(st.SuggestedAccountCode), derefStr(st.FuzzyDuplicateOf),
		})
	}
	return emitResult(g, "queue list", entitySlug, list, []string{"ID", "DATE", "STATUS", "AMOUNT", "COUNTERPARTY", "SUGGESTED", "FUZZY DUP"}, rows)
}

// QueuePostCmd posts a staged transaction.
type QueuePostCmd struct {
	ID         string `arg:"" help:"Staged transaction ULID."`
	Account    string `help:"Target offset account code (defaults to rule suggestion)."`
	FeeAccount string `name:"fee-account" help:"Optional fee account code (default 5100)."`
	Memo       string `help:"Optional entry description override."`
	FXRate     string `name:"fx-rate" help:"Optional FX rate if foreign currency."`
}

// Run executes `books queue post`.
func (c *QueuePostCmd) Run(g *Globals) error {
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
	entry, err := b.PostStagedTransaction(ctx, entitySlug, c.ID, c.Account, c.FeeAccount, c.Memo, c.FXRate)
	if err != nil {
		return err
	}
	return emitEntry(g, "queue post", entitySlug, entry)
}

// QueueMatchCmd matches a staged item to an existing entry.
type QueueMatchCmd struct {
	ID      string `arg:"" help:"Staged transaction ULID."`
	EntryID string `name:"entry" required:"" help:"Existing posted journal entry ULID."`
}

// Run executes `books queue match`.
func (c *QueueMatchCmd) Run(g *Globals) error {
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
	st, err := b.MatchStagedTransaction(ctx, entitySlug, c.ID, c.EntryID)
	if err != nil {
		return err
	}
	return emitResult(g, "queue match", entitySlug, st, []string{"ID", "STATUS", "ENTRY"}, [][]string{{st.ID, st.Status, derefStr(st.MatchedEntryID)}})
}

// QueueIgnoreCmd marks a staged item ignored.
type QueueIgnoreCmd struct {
	ID     string `arg:"" help:"Staged transaction ULID."`
	Reason string `help:"Reason for ignoring."`
}

// Run executes `books queue ignore`.
func (c *QueueIgnoreCmd) Run(g *Globals) error {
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
	st, err := b.IgnoreStagedTransaction(ctx, entitySlug, c.ID, c.Reason)
	if err != nil {
		return err
	}
	return emitResult(g, "queue ignore", entitySlug, st, []string{"ID", "STATUS"}, [][]string{{st.ID, st.Status}})
}

// ReconcileCmd manages bank and credit card statement reconciliations.
type ReconcileCmd struct {
	Start    ReconcileStartCmd    `cmd:"" help:"Start a draft statement reconciliation."`
	Finalize ReconcileFinalizeCmd `cmd:"" help:"Clear lines and finalize ($0.00 variance enforced)."`
	List     ReconcileListCmd     `cmd:"" help:"List reconciliations."`
	Coverage ReconcileCoverageCmd `cmd:"" help:"Check statement coverage continuity across a date range."`
}

// ReconcileStartCmd starts a draft reconciliation.
type ReconcileStartCmd struct {
	Account    string `required:"" help:"Account code (e.g., 1000)."`
	StartDate  string `name:"start-date" required:"" help:"Statement start YYYY-MM-DD."`
	EndDate    string `name:"end-date" required:"" help:"Statement end YYYY-MM-DD."`
	Opening    string `required:"" help:"Statement opening balance."`
	Ending     string `required:"" help:"Statement ending balance."`
	Attachment string `help:"Optional statement PDF attachment ULID."`
}

// Run executes `books reconcile start`.
func (c *ReconcileStartCmd) Run(g *Globals) error {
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
	rec, err := b.StartReconciliation(ctx, entitySlug, ledger.StartReconciliationInput{
		AccountCode:           c.Account,
		StatementStartDate:    c.StartDate,
		StatementEndDate:      c.EndDate,
		StatementOpening:      c.Opening,
		StatementEnding:       c.Ending,
		StatementAttachmentID: c.Attachment,
	})
	if err != nil {
		return err
	}
	rows := [][]string{{rec.ID, rec.AccountCode, rec.StatementStartDate + ".." + rec.StatementEndDate, fmtMoney(rec.StatementOpening), fmtMoney(rec.StatementEnding), rec.Status}}
	return emitResult(g, "reconcile start", entitySlug, rec, []string{"ID", "ACCT", "PERIOD", "OPENING", "ENDING", "STATUS"}, rows)
}

// ReconcileFinalizeCmd clears lines and finalizes a reconciliation.
type ReconcileFinalizeCmd struct {
	ID    string   `arg:"" help:"Reconciliation ULID."`
	Lines []string `name:"line" sep:"," help:"Journal line ULIDs to clear (repeatable or comma-separated)."`
}

// Run executes `books reconcile finalize`.
func (c *ReconcileFinalizeCmd) Run(g *Globals) error {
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
	rec, err := b.FinalizeReconciliation(ctx, entitySlug, c.ID, c.Lines)
	if err != nil {
		return err
	}
	rows := [][]string{{rec.ID, rec.AccountCode, fmtMoney(rec.ClearedBalance), fmtMoney(rec.Variance), rec.Status}}
	return emitResult(g, "reconcile finalize", entitySlug, rec, []string{"ID", "ACCT", "CLEARED", "VARIANCE", "STATUS"}, rows)
}

// ReconcileListCmd lists reconciliations.
type ReconcileListCmd struct {
	Account string `help:"Optional account code filter."`
}

// Run executes `books reconcile list`.
func (c *ReconcileListCmd) Run(g *Globals) error {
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
	list, err := b.ListReconciliations(ctx, entitySlug, c.Account)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, r := range list {
		rows = append(rows, []string{r.ID, r.AccountCode, r.StatementStartDate + ".." + r.StatementEndDate, fmtMoney(r.StatementEnding), fmtMoney(r.Variance), r.Status})
	}
	return emitResult(g, "reconcile list", entitySlug, list, []string{"ID", "ACCT", "PERIOD", "ENDING", "VARIANCE", "STATUS"}, rows)
}

// ReconcileCoverageCmd checks statement coverage continuity.
type ReconcileCoverageCmd struct {
	Account string `required:"" help:"Account code."`
	From    string `required:"" help:"Coverage start YYYY-MM-DD."`
	To      string `required:"" help:"Coverage end YYYY-MM-DD."`
}

// Run executes `books reconcile coverage`.
func (c *ReconcileCoverageCmd) Run(g *Globals) error {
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
	rep, err := b.AccountCoverage(ctx, entitySlug, c.Account, c.From, c.To)
	if err != nil {
		return err
	}
	rows := [][]string{
		{"covered_completely", fmt.Sprintf("%t", rep.CoveredCompletely)},
		{"uncleared_lines", strconv.Itoa(rep.UnclearedLineCount)},
		{"gaps", strings.Join(rep.Gaps, "; ")},
	}
	return emitResult(g, "reconcile coverage", entitySlug, rep, []string{"FIELD", "VALUE"}, rows)
}

// ClaimCmd manages first-class owner/employee reimbursements.
type ClaimCmd struct {
	Create  ClaimCreateCmd  `cmd:"" help:"Start a draft reimbursement voucher."`
	AddLine ClaimAddLineCmd `cmd:"" name:"add-line" help:"Add a substantiated receipt line (supports foreign FX + >=$2,500 flag)."`
	Submit  ClaimSubmitCmd  `cmd:"" help:"Submit a draft claim."`
	Approve ClaimApproveCmd `cmd:"" help:"Approve a submitted claim and post its accrual journal entry."`
	Settle  ClaimSettleCmd  `cmd:"" help:"Settle an approved claim from a bank account."`
	List    ClaimListCmd    `cmd:"" help:"List expense claims."`
	Show    ClaimShowCmd    `cmd:"" help:"Show claim header and receipt lines."`
}

// ClaimCreateCmd starts a draft claim.
type ClaimCreateCmd struct {
	Claimant string `required:"" help:"Person being reimbursed."`
	Title    string `required:"" help:"Claim title (e.g., Dec 2026 Personal Card Reimbursements)."`
	Date     string `help:"Claim date YYYY-MM-DD."`
}

// Run executes `books claim create`.
func (c *ClaimCreateCmd) Run(g *Globals) error {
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
	claim, err := b.CreateExpenseClaim(ctx, entitySlug, ledger.CreateClaimInput{
		Claimant:  c.Claimant,
		Title:     c.Title,
		ClaimDate: c.Date,
	})
	if err != nil {
		return err
	}
	rows := [][]string{{claim.ID, "#" + strconv.FormatInt(claim.ClaimNumber, 10), claim.Claimant, claim.Title, claim.Status}}
	return emitResult(g, "claim create", entitySlug, claim, []string{"ID", "NO", "CLAIMANT", "TITLE", "STATUS"}, rows)
}

// ClaimAddLineCmd adds a receipt line to a claim.
type ClaimAddLineCmd struct {
	ClaimID       string `arg:"" help:"Expense claim ULID."`
	Date          string `required:"" help:"Expense date YYYY-MM-DD."`
	Merchant      string `required:"" help:"Merchant name."`
	Account       string `required:"" help:"Expense or Fixed Asset account code."`
	Amount        string `required:"" help:"Native receipt amount."`
	Currency      string `help:"Native ISO-4217 currency (defaults to entity functional currency)."`
	FXRate        string `name:"fx-rate" help:"Spot FX rate (required for foreign currencies)."`
	Purpose       string `required:"" help:"IRS substantiation business purpose."`
	Attendees     string `help:"Attendees or trip metadata (travel/meals)."`
	PaymentMethod string `name:"payment-method" help:"Personal card used (e.g., Personal Visa, Apple Card)."`
	Attachment    string `help:"Receipt attachment ULID."`
}

// Run executes `books claim add-line`.
func (c *ClaimAddLineCmd) Run(g *Globals) error {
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
	ln, err := b.AddExpenseClaimLine(ctx, entitySlug, c.ClaimID, ledger.AddClaimLineInput{
		ExpenseDate:     c.Date,
		Merchant:        c.Merchant,
		AccountCode:     c.Account,
		Currency:        domain.Currency(c.Currency),
		Amount:          c.Amount,
		FXRate:          c.FXRate,
		BusinessPurpose: c.Purpose,
		AttendeesOrTrip: c.Attendees,
		PaymentMethod:   c.PaymentMethod,
		AttachmentID:    c.Attachment,
	})
	if err != nil {
		return err
	}
	rows := [][]string{{ln.ID, strconv.Itoa(ln.LineNo), ln.Merchant, ln.AccountCode, fmtMoney(ln.Native), fmtMoney(ln.Functional), fmt.Sprintf("%t", ln.DeMinimisFlag)}}
	return emitResult(g, "claim add-line", entitySlug, ln, []string{"ID", "LINE", "MERCHANT", "ACCT", "NATIVE", "FUNCTIONAL", "DE MINIMIS >=$2500"}, rows)
}

// ClaimSubmitCmd submits a draft claim.
type ClaimSubmitCmd struct {
	ClaimID string `arg:"" help:"Expense claim ULID."`
}

// Run executes `books claim submit`.
func (c *ClaimSubmitCmd) Run(g *Globals) error {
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
	claim, err := b.SubmitExpenseClaim(ctx, entitySlug, c.ClaimID)
	if err != nil {
		return err
	}
	return emitResult(g, "claim submit", entitySlug, claim, []string{"ID", "STATUS", "TOTAL"}, [][]string{{claim.ID, claim.Status, fmtMoney(claim.TotalFunctional)}})
}

// ClaimApproveCmd approves a submitted claim.
type ClaimApproveCmd struct {
	ClaimID        string `arg:"" help:"Expense claim ULID."`
	PayableAccount string `name:"payable-account" default:"2200" help:"Reimbursements Payable account code."`
}

// Run executes `books claim approve`.
func (c *ClaimApproveCmd) Run(g *Globals) error {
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
	claim, entry, err := b.ApproveExpenseClaim(ctx, entitySlug, c.ClaimID, c.PayableAccount)
	if err != nil {
		return err
	}
	res := map[string]any{"claim": claim, "entry": entry}
	return emitResult(g, "claim approve", entitySlug, res, []string{"CLAIM", "STATUS", "ACCRUAL ENTRY", "TOTAL"}, [][]string{{claim.ID, claim.Status, entry.ID, fmtMoney(claim.TotalFunctional)}})
}

// ClaimSettleCmd settles an approved claim from a bank account.
type ClaimSettleCmd struct {
	ClaimID        string `arg:"" help:"Expense claim ULID."`
	BankAccount    string `name:"bank-account" default:"1000" help:"Bank account code paying the reimbursement."`
	PayableAccount string `name:"payable-account" default:"2200" help:"Reimbursements Payable account code."`
	Date           string `help:"Settlement date YYYY-MM-DD."`
}

// Run executes `books claim settle`.
func (c *ClaimSettleCmd) Run(g *Globals) error {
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
	claim, entry, err := b.SettleExpenseClaim(ctx, entitySlug, c.ClaimID, c.BankAccount, c.PayableAccount, c.Date)
	if err != nil {
		return err
	}
	res := map[string]any{"claim": claim, "entry": entry}
	return emitResult(g, "claim settle", entitySlug, res, []string{"CLAIM", "STATUS", "SETTLEMENT ENTRY", "TOTAL"}, [][]string{{claim.ID, claim.Status, entry.ID, fmtMoney(claim.TotalFunctional)}})
}

// ClaimListCmd lists claims.
type ClaimListCmd struct {
	Status string `help:"Filter by draft, submitted, approved, or settled."`
}

// Run executes `books claim list`.
func (c *ClaimListCmd) Run(g *Globals) error {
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
	list, err := b.ListExpenseClaims(ctx, entitySlug, c.Status)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, cl := range list {
		rows = append(rows, []string{cl.ID, "#" + strconv.FormatInt(cl.ClaimNumber, 10), cl.ClaimDate, cl.Claimant, cl.Title, fmtMoney(cl.TotalFunctional), cl.Status})
	}
	return emitResult(g, "claim list", entitySlug, list, []string{"ID", "NO", "DATE", "CLAIMANT", "TITLE", "TOTAL", "STATUS"}, rows)
}

// ClaimShowCmd displays one claim with lines.
type ClaimShowCmd struct {
	ClaimID string `arg:"" help:"Expense claim ULID."`
}

// Run executes `books claim show`.
func (c *ClaimShowCmd) Run(g *Globals) error {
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
	cl, err := b.GetExpenseClaim(ctx, entitySlug, c.ClaimID)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(cl.Lines))
	for _, ln := range cl.Lines {
		rows = append(rows, []string{strconv.Itoa(ln.LineNo), ln.ExpenseDate, ln.Merchant, ln.AccountCode, fmtMoney(ln.Native), fmtMoney(ln.Functional), ln.BusinessPurpose})
	}
	return emitResult(g, "claim show", entitySlug, cl, []string{"LINE", "DATE", "MERCHANT", "ACCT", "NATIVE", "FUNCTIONAL", "PURPOSE"}, rows)
}

// ImportCmd imports external bank statements, QuickBooks Online books, or payroll runs.
type ImportCmd struct {
	Statement ImportStatementCmd `cmd:"" help:"Import an OFX, QFX, QBO, or CSV bank/card statement into the review queue."`
	QBO       ImportQBOCmd       `cmd:"" help:"Import QuickBooks Online CoA, dimensions, entries, and run Trial Balance tie-out."`
	Payroll   ImportPayrollCmd   `cmd:"" help:"Import payroll runs (JSON file or Gusto CLI) as balanced payroll journal entries."`
}

// ImportStatementCmd parses an OFX/QFX/QBO/CSV file and ingests it into a source.
type ImportStatementCmd struct {
	File     string `arg:"" help:"Path to .ofx, .qfx, .qbo, or .csv statement file."`
	Source   string `required:"" help:"Source ID or name (create with 'books source add')."`
	Currency string `default:"USD" help:"Default currency when statement omits currency."`
}

// Run executes `books import statement`.
func (c *ImportStatementCmd) Run(g *Globals) error {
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
	raw, err := os.ReadFile(c.File) //nolint:gosec // user-selected statement file
	if err != nil {
		return errfmt.New(errfmt.ExitUsage, "read_file_failed", err.Error(), "", err)
	}
	recs, err := adapters.ParseStatement(raw, filepath.Base(c.File), domain.Currency(c.Currency))
	if err != nil {
		return errfmt.New(errfmt.ExitUsage, "parse_statement_failed", err.Error(), "", err)
	}
	sum, err := b.IngestBatch(ctx, entitySlug, c.Source, recs, "")
	if err != nil {
		return err
	}
	rows := [][]string{
		{"raw_events_stored", strconv.Itoa(sum.RawEventsStored)},
		{"staged_new", strconv.Itoa(sum.StagedNew)},
		{"pending_settled", strconv.Itoa(sum.PendingSettled)},
		{"duplicates_skipped", strconv.Itoa(sum.DuplicatesSkip)},
		{"fuzzy_duplicates", strconv.Itoa(sum.FuzzyDuplicates)},
		{"rules_matched", strconv.Itoa(sum.RulesMatched)},
	}
	return emitResult(g, "import statement", entitySlug, sum, []string{"METRIC", "COUNT"}, rows)
}

// ImportQBOCmd imports from QuickBooks Online via --from-cli or offline --dir.
type ImportQBOCmd struct {
	FromCLI    bool   `name:"from-cli" help:"Pull read-only data from your authenticated local 'qbo' CLI."`
	Dir        string `help:"Directory containing exported QBO JSON files."`
	Realm      string `help:"QBO Realm / Company ID (optional with --from-cli; falls back to QBO_COMPANY_ID)."`
	StartDate  string `name:"start-date" help:"Optional transaction start date filter YYYY-MM-DD (for --from-cli)."`
	EndDate    string `name:"end-date" help:"Trial Balance tie-out & transaction cutoff date YYYY-MM-DD."`
	MaxPerObj  int    `name:"max-per-object" default:"0" help:"Optional cap per QBO object type (0 = paginate all records)."`
	SkipTieOut bool   `name:"skip-tie-out" help:"Skip automatic QBO Trial Balance tie-out check after import."`
	Sandbox    bool   `help:"Use QBO sandbox with --from-cli."`
}

// Run executes `books import qbo`.
func (c *ImportQBOCmd) Run(g *Globals) error {
	ctx := context.Background()
	svc, actor, target, cleanup, err := g.openService(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}

	var bundle adapters.QBOBundle
	switch {
	case c.FromCLI:
		bundle, err = adapters.LoadQBOBundleFromCLI(ctx, nil, adapters.QBOLoadOptions{
			RealmID:   c.Realm,
			StartDate: c.StartDate,
			EndDate:   c.EndDate,
			Sandbox:   c.Sandbox,
			MaxPerObj: c.MaxPerObj,
			Progress:  g.Err,
		})
	case strings.TrimSpace(c.Dir) != "":
		bundle, err = adapters.LoadQBOBundleFromDir(c.Dir)
		bundle.Progress = g.Err
	default:
		return errfmt.New(errfmt.ExitUsage, "qbo_source_required", "specify either --from-cli or --dir <path>", "", nil)
	}
	if err != nil {
		return errfmt.New(errfmt.ExitGeneral, "qbo_load_failed", err.Error(), "", err)
	}

	if c.SkipTieOut {
		bundle.TrialBalance = nil
	}

	rep, importErr := adapters.ImportQBOBundle(ctx, svc, actor, entitySlug, bundle)
	if importErr != nil {
		if len(rep.TieOutDiffs) > 0 {
			_, _ = fmt.Fprintf(g.Err, "QBO Trial Balance tie-out variances (%d):\n", len(rep.TieOutDiffs))
			for i, d := range rep.TieOutDiffs {
				if i >= 20 {
					_, _ = fmt.Fprintf(g.Err, "  ... and %d more\n", len(rep.TieOutDiffs)-20)
					break
				}
				_, _ = fmt.Fprintf(g.Err, "  %s (%s): qbo_dr=%d qbo_cr=%d ob_dr=%d ob_cr=%d var=%d\n",
					d.AccountCode, d.AccountName, d.QBODebitMinor, d.QBOCreditMinor, d.OpenDebitMinor, d.OpenCreditMinor, d.VarianceMinor)
			}
		}
		return importErr
	}
	rows := [][]string{
		{"accounts_imported", strconv.Itoa(rep.AccountsImported)},
		{"accounts_skipped", strconv.Itoa(rep.AccountsSkipped)},
		{"dimensions_created", strconv.Itoa(rep.DimensionsCreated)},
		{"counterparties_imported", strconv.Itoa(rep.CounterpartiesImported)},
		{"entries_imported", strconv.Itoa(rep.EntriesImported)},
		{"entries_replayed", strconv.Itoa(rep.EntriesReplayed)},
		{"skipped_zero_or_empty", strconv.Itoa(rep.SkippedZeroOrEmpty)},
		{"tie_out_checked", fmt.Sprintf("%t", rep.TieOutChecked)},
		{"tie_out_matched", fmt.Sprintf("%t", rep.TieOutMatched)},
	}
	return emitResult(g, "import qbo", entitySlug, rep, []string{"METRIC", "VALUE"}, rows)
}

// ImportPayrollCmd imports payroll runs from JSON or Gusto CLI and posts balanced entries.
type ImportPayrollCmd struct {
	File       string `short:"f" help:"JSON file containing []PayrollRun."`
	FromGusto  bool   `name:"from-gusto-cli" help:"Pull processed payroll runs from local 'gusto' CLI."`
	CompanyID  string `name:"company-id" help:"Optional Gusto company ID."`
	StartDate  string `name:"start-date" help:"Optional start date YYYY-MM-DD."`
	WagesAcct  string `name:"wages-account" default:"6400"`
	TaxExpAcct string `name:"tax-expense-account" default:"6410"`
	TaxPayAcct string `name:"tax-payable-account" default:"2400"`
	NetPayAcct string `name:"net-pay-account" default:"2450"`
}

// Run executes `books import payroll`.
func (c *ImportPayrollCmd) Run(g *Globals) error {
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

	var runs []adapters.PayrollRun
	switch {
	case c.FromGusto:
		runs, err = adapters.FetchGustoPayrollCLI(ctx, nil, c.CompanyID, c.StartDate)
		if err != nil {
			return errfmt.New(errfmt.ExitGeneral, "gusto_cli_failed", err.Error(), "", err)
		}
	case strings.TrimSpace(c.File) != "":
		raw, rErr := os.ReadFile(c.File) //nolint:gosec // user-selected payroll file
		if rErr != nil {
			return errfmt.New(errfmt.ExitUsage, "read_file_failed", rErr.Error(), "", rErr)
		}
		if err := json.Unmarshal(raw, &runs); err != nil {
			return errfmt.New(errfmt.ExitUsage, "invalid_json", err.Error(), "", err)
		}
	default:
		return errfmt.New(errfmt.ExitUsage, "payroll_source_required", "specify --file <runs.json> or --from-gusto-cli", "", nil)
	}

	acctMap := adapters.PayrollAccountMap{
		GrossWagesCode:     c.WagesAcct,
		EmployerTaxesCode:  c.TaxExpAcct,
		TaxesPayableCode:   c.TaxPayAcct,
		NetPayClearingCode: c.NetPayAcct,
	}

	posted := make([]ledger.JournalEntry, 0, len(runs))
	for _, run := range runs {
		jeIn, err := adapters.BuildPayrollJournalEntry(run, acctMap)
		if err != nil {
			return errfmt.New(errfmt.ExitInvariantViolation, "unbalanced_payroll", err.Error(), "", err)
		}
		entry, err := b.PostEntry(ctx, entitySlug, jeIn)
		if err != nil {
			return err
		}
		posted = append(posted, entry)
	}

	rows := make([][]string, 0, len(posted))
	for _, e := range posted {
		rows = append(rows, []string{e.ID, e.EntryDate, fmtMoney(e.TotalDebit), e.Description})
	}
	return emitResult(g, "import payroll", entitySlug, posted, []string{"ENTRY ID", "DATE", "TOTAL", "DESCRIPTION"}, rows)
}
