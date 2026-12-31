package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
)

// EntryCmd manages double-entry journal postings.
type EntryCmd struct {
	Preview      EntryPreviewCmd      `cmd:"" help:"Validate and preview a journal entry without writing."`
	Post         EntryPostCmd         `cmd:"" help:"Post an immutable, balanced double-entry journal entry."`
	List         EntryListCmd         `cmd:"" help:"List posted journal entries."`
	Show         EntryShowCmd         `cmd:"" help:"Show one journal entry with all lines."`
	Reverse      EntryReverseCmd      `cmd:"" help:"Append a reversing journal entry."`
	Intercompany EntryIntercompanyCmd `cmd:"" help:"Atomically post paired intercompany entries across two entities."`
}

type entryFlags struct {
	File           string   `short:"f" help:"Read PostEntryInput JSON from file path or '-' for stdin."`
	Date           string   `help:"Entry date YYYY-MM-DD."`
	Desc           string   `help:"Entry description."`
	Ref            string   `help:"External reference number."`
	Memo           string   `help:"Optional memo."`
	Adjusting      bool     `help:"Mark as a CPA adjusting journal entry (is_adjusting=true)."`
	IdempotencyKey string   `name:"idempotency-key" help:"Idempotency key for safe retries."`
	Debit          []string `short:"d" help:"Debit line: CODE:AMOUNT[:CCY[@FXRATE]] (repeatable)."`
	Credit         []string `short:"c" help:"Credit line: CODE:AMOUNT[:CCY[@FXRATE]] (repeatable)."`
}

func (f *entryFlags) toInput(stdin io.Reader) (ledger.PostEntryInput, error) {
	if strings.TrimSpace(f.File) != "" {
		var raw []byte
		var err error
		if f.File == "-" {
			if stdin == nil {
				stdin = os.Stdin
			}
			raw, err = io.ReadAll(stdin)
		} else {
			raw, err = os.ReadFile(f.File) //nolint:gosec // explicit user-supplied input file
		}
		if err != nil {
			return ledger.PostEntryInput{}, errfmt.New(errfmt.ExitUsage, "read_input_failed", err.Error(), "", err)
		}
		var in ledger.PostEntryInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return ledger.PostEntryInput{}, errfmt.New(errfmt.ExitUsage, "invalid_json", err.Error(), "Provide valid PostEntryInput JSON.", err)
		}
		if f.IdempotencyKey != "" && in.IdempotencyKey == "" {
			in.IdempotencyKey = f.IdempotencyKey
		}
		return in, nil
	}

	lines := make([]ledger.JournalLineInput, 0, len(f.Debit)+len(f.Credit))
	for _, spec := range f.Debit {
		ln, err := parseLineSpec(spec, domain.DirectionDebit)
		if err != nil {
			return ledger.PostEntryInput{}, err
		}
		lines = append(lines, ln)
	}
	for _, spec := range f.Credit {
		ln, err := parseLineSpec(spec, domain.DirectionCredit)
		if err != nil {
			return ledger.PostEntryInput{}, err
		}
		lines = append(lines, ln)
	}

	dateStr := strings.TrimSpace(f.Date)
	if dateStr == "" {
		dateStr = domain.TodayUTC().String()
	}

	return ledger.PostEntryInput{
		EntryDate:      dateStr,
		IsAdjusting:    f.Adjusting,
		Description:    f.Desc,
		Reference:      f.Ref,
		Memo:           f.Memo,
		IdempotencyKey: f.IdempotencyKey,
		Lines:          lines,
	}, nil
}

// parseLineSpec parses CODE:AMOUNT[:CCY[@FXRATE]] into a JournalLineInput.
func parseLineSpec(spec string, dir domain.Direction) (ledger.JournalLineInput, error) {
	parts := strings.Split(strings.TrimSpace(spec), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return ledger.JournalLineInput{}, errfmt.New(
			errfmt.ExitUsage,
			"invalid_line_spec",
			fmt.Sprintf("invalid %s line %q", dir, spec),
			"Use CODE:AMOUNT or CODE:AMOUNT:CCY@FXRATE (e.g., 1000:250.00 or 6500:120.00:CAD@0.7250).",
			nil,
		)
	}
	ln := ledger.JournalLineInput{
		AccountCode: strings.TrimSpace(parts[0]),
		Direction:   dir,
		Amount:      strings.TrimSpace(parts[1]),
	}
	if len(parts) == 3 {
		ccyPart := strings.TrimSpace(parts[2])
		if ccy, rate, hasAt := strings.Cut(ccyPart, "@"); hasAt {
			ln.Currency = domain.Currency(strings.TrimSpace(ccy))
			ln.FXRate = strings.TrimSpace(rate)
		} else {
			ln.Currency = domain.Currency(ccyPart)
		}
	}
	return ln, nil
}

// EntryPreviewCmd validates and previews a journal entry.
type EntryPreviewCmd struct {
	entryFlags
}

// Run executes `books entry preview`.
func (c *EntryPreviewCmd) Run(g *Globals) error {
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
	in, err := c.toInput(g.In)
	if err != nil {
		return err
	}
	prev, err := b.PreviewEntry(ctx, entitySlug, in)
	if err != nil {
		return err
	}
	return emitPreview(g, "entry preview", entitySlug, prev)
}

// EntryPostCmd posts a balanced journal entry (or previews when --dry-run is set).
type EntryPostCmd struct {
	entryFlags
}

// Run executes `books entry post`.
func (c *EntryPostCmd) Run(g *Globals) error {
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
	in, err := c.toInput(g.In)
	if err != nil {
		return err
	}
	if g.DryRun {
		prev, err := b.PreviewEntry(ctx, entitySlug, in)
		if err != nil {
			return err
		}
		return emitPreview(g, "entry post", entitySlug, prev)
	}
	entry, err := b.PostEntry(ctx, entitySlug, in)
	if err != nil {
		return err
	}
	return emitEntry(g, "entry post", entitySlug, entry)
}

// EntryListCmd lists recent journal entries.
type EntryListCmd struct {
	From  string `help:"Start date YYYY-MM-DD (inclusive)."`
	To    string `help:"End date YYYY-MM-DD (inclusive)."`
	Limit int    `default:"50" help:"Maximum entries to return."`
}

// Run executes `books entry list`.
func (c *EntryListCmd) Run(g *Globals) error {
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
	entries, err := b.ListEntries(ctx, entitySlug, c.From, c.To, c.Limit)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, []string{
			e.ID, "#" + strconv.FormatInt(e.EntryNumber, 10), e.EntryDate, string(e.EntryKind),
			fmtMoney(e.TotalDebit), e.Description,
		})
	}
	return emitResult(g, "entry list", entitySlug, entries, []string{"ID", "NO", "DATE", "KIND", "AMOUNT", "DESCRIPTION"}, rows)
}

// EntryShowCmd prints a single journal entry and its lines.
type EntryShowCmd struct {
	ID string `arg:"" help:"Journal entry ULID."`
}

// Run executes `books entry show`.
func (c *EntryShowCmd) Run(g *Globals) error {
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
	entry, err := b.GetEntry(ctx, entitySlug, c.ID)
	if err != nil {
		return err
	}
	return emitEntry(g, "entry show", entitySlug, entry)
}

// EntryReverseCmd reverses an immutable posted entry.
type EntryReverseCmd struct {
	ID     string `arg:"" help:"Journal entry ULID to reverse."`
	Date   string `help:"Reversal date YYYY-MM-DD (defaults to original entry date)."`
	Reason string `help:"Reason for reversal."`
}

// Run executes `books entry reverse`.
func (c *EntryReverseCmd) Run(g *Globals) error {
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
	if g.DryRun {
		orig, err := b.GetEntry(ctx, entitySlug, c.ID)
		if err != nil {
			return err
		}
		prev, err := b.PreviewEntry(ctx, entitySlug, ledger.ReversalInput(orig, c.Date, c.Reason))
		if err != nil {
			return err
		}
		return emitResult(g, "entry reverse", entitySlug, prev, previewHeaders, dryRunRows(prev))
	}
	rev, err := b.ReverseEntry(ctx, entitySlug, c.ID, c.Date, c.Reason)
	if err != nil {
		return err
	}
	return emitEntry(g, "entry reverse", entitySlug, rev)
}

// EntryIntercompanyCmd posts paired balanced entries across two entities atomically.
type EntryIntercompanyCmd struct {
	File       string   `short:"f" help:"Read IntercompanyInput JSON from file path or '-' for stdin."`
	FromEntity string   `name:"from-entity" help:"Source entity slug."`
	ToEntity   string   `name:"to-entity" help:"Counterparty entity slug."`
	Date       string   `help:"Entry date YYYY-MM-DD."`
	Desc       string   `help:"Description."`
	Ref        string   `help:"Reference."`
	FromDebit  []string `name:"from-debit" help:"Source entity debit line (CODE:AMOUNT)."`
	FromCredit []string `name:"from-credit" help:"Source entity credit line (CODE:AMOUNT)."`
	ToDebit    []string `name:"to-debit" help:"Target entity debit line (CODE:AMOUNT)."`
	ToCredit   []string `name:"to-credit" help:"Target entity credit line (CODE:AMOUNT)."`
}

// Run executes `books entry intercompany`.
func (c *EntryIntercompanyCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	var in ledger.IntercompanyInput
	if strings.TrimSpace(c.File) != "" {
		var raw []byte
		if c.File == "-" {
			stdin := g.In
			if stdin == nil {
				stdin = os.Stdin
			}
			raw, err = io.ReadAll(stdin)
		} else {
			raw, err = os.ReadFile(c.File) //nolint:gosec // explicit user-supplied input file
		}
		if err != nil {
			return errfmt.New(errfmt.ExitUsage, "read_input_failed", err.Error(), "", err)
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return errfmt.New(errfmt.ExitUsage, "invalid_json", err.Error(), "", err)
		}
	} else {
		dateStr := strings.TrimSpace(c.Date)
		if dateStr == "" {
			dateStr = domain.TodayUTC().String()
		}
		in = ledger.IntercompanyInput{
			FromEntity:  c.FromEntity,
			ToEntity:    c.ToEntity,
			EntryDate:   dateStr,
			Description: c.Desc,
			Reference:   c.Ref,
		}
		for _, s := range c.FromDebit {
			ln, lErr := parseLineSpec(s, domain.DirectionDebit)
			if lErr != nil {
				return lErr
			}
			in.FromLines = append(in.FromLines, ln)
		}
		for _, s := range c.FromCredit {
			ln, lErr := parseLineSpec(s, domain.DirectionCredit)
			if lErr != nil {
				return lErr
			}
			in.FromLines = append(in.FromLines, ln)
		}
		for _, s := range c.ToDebit {
			ln, lErr := parseLineSpec(s, domain.DirectionDebit)
			if lErr != nil {
				return lErr
			}
			in.ToLines = append(in.ToLines, ln)
		}
		for _, s := range c.ToCredit {
			ln, lErr := parseLineSpec(s, domain.DirectionCredit)
			if lErr != nil {
				return lErr
			}
			in.ToLines = append(in.ToLines, ln)
		}
	}

	if g.DryRun {
		fromIn, toIn, err := in.EntryInputs()
		if err != nil {
			return err
		}
		fromPreview, err := b.PreviewEntry(ctx, in.FromEntity, fromIn)
		if err != nil {
			return err
		}
		toPreview, err := b.PreviewEntry(ctx, in.ToEntity, toIn)
		if err != nil {
			return err
		}
		data := map[string]ledger.EntryPreview{"from": fromPreview, "to": toPreview}
		return emitResult(g, "entry intercompany", "", data, previewHeaders, dryRunRows(fromPreview, toPreview))
	}
	res, err := b.PostIntercompany(ctx, in)
	if err != nil {
		return err
	}
	rows := [][]string{
		{"pair_id", res.IntercompanyPairID},
		{"from_entry", res.FromEntry.EntitySlug + " #" + strconv.FormatInt(res.FromEntry.EntryNumber, 10) + " (" + res.FromEntry.ID + ")"},
		{"to_entry", res.ToEntry.EntitySlug + " #" + strconv.FormatInt(res.ToEntry.EntryNumber, 10) + " (" + res.ToEntry.ID + ")"},
	}
	return emitResult(g, "entry intercompany", "", res, []string{"FIELD", "VALUE"}, rows)
}

// ProposalCmd manages staged journal entry proposals.
type ProposalCmd struct {
	Create  ProposalCreateCmd  `cmd:"" help:"Stage a balanced journal entry proposal for separate review."`
	List    ProposalListCmd    `cmd:"" help:"List proposals for an entity."`
	Approve ProposalApproveCmd `cmd:"" help:"Approve a pending proposal and post its entry."`
	Reject  ProposalRejectCmd  `cmd:"" help:"Reject a pending proposal."`
}

// ProposalCreateCmd creates a pending proposal.
type ProposalCreateCmd struct {
	entryFlags
}

// Run executes `books proposal create`.
func (c *ProposalCreateCmd) Run(g *Globals) error {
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
	in, err := c.toInput(g.In)
	if err != nil {
		return err
	}
	prop, err := b.ProposeEntry(ctx, entitySlug, in)
	if err != nil {
		return err
	}
	rows := [][]string{{prop.ID, prop.Status, prop.ProposerID, prop.Payload.EntryDate, prop.Payload.Description}}
	return emitResult(g, "proposal create", entitySlug, prop, []string{"ID", "STATUS", "PROPOSER", "DATE", "DESCRIPTION"}, rows)
}

// ProposalListCmd lists proposals.
type ProposalListCmd struct {
	Status string `help:"Filter by pending, approved, or rejected."`
}

// Run executes `books proposal list`.
func (c *ProposalListCmd) Run(g *Globals) error {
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
	list, err := b.ListProposals(ctx, entitySlug, c.Status)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, p := range list {
		rows = append(rows, []string{p.ID, p.Status, p.ProposerID, p.Payload.EntryDate, p.Payload.Description})
	}
	return emitResult(g, "proposal list", entitySlug, list, []string{"ID", "STATUS", "PROPOSER", "DATE", "DESCRIPTION"}, rows)
}

// ProposalApproveCmd approves a pending proposal.
type ProposalApproveCmd struct {
	ID   string `arg:"" help:"Proposal ULID."`
	Note string `help:"Optional approval note."`
}

// Run executes `books proposal approve`.
func (c *ProposalApproveCmd) Run(g *Globals) error {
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
	prop, entry, err := b.ApproveProposal(ctx, entitySlug, c.ID, c.Note)
	if err != nil {
		return err
	}
	res := map[string]any{"proposal": prop, "entry": entry}
	rows := [][]string{{prop.ID, prop.Status, entry.ID, fmtMoney(entry.TotalDebit)}}
	return emitResult(g, "proposal approve", entitySlug, res, []string{"PROPOSAL", "STATUS", "POSTED ENTRY", "AMOUNT"}, rows)
}

// ProposalRejectCmd rejects a pending proposal.
type ProposalRejectCmd struct {
	ID   string `arg:"" help:"Proposal ULID."`
	Note string `help:"Rejection reason."`
}

// Run executes `books proposal reject`.
func (c *ProposalRejectCmd) Run(g *Globals) error {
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
	prop, err := b.RejectProposal(ctx, entitySlug, c.ID, c.Note)
	if err != nil {
		return err
	}
	rows := [][]string{{prop.ID, prop.Status, derefStr(prop.ReviewNote)}}
	return emitResult(g, "proposal reject", entitySlug, prop, []string{"PROPOSAL", "STATUS", "NOTE"}, rows)
}

func emitEntry(g *Globals, cmd, entitySlug string, e ledger.JournalEntry) error {
	rows := make([][]string, 0, len(e.Lines))
	for _, ln := range e.Lines {
		dr, cr := "", ""
		if ln.Direction == domain.DirectionDebit {
			dr = fmtMoney(ln.Functional)
		} else {
			cr = fmtMoney(ln.Functional)
		}
		rows = append(rows, []string{
			strconv.Itoa(ln.LineNo), ln.AccountCode, ln.AccountName, dr, cr, fmtMoney(ln.Native), ln.FXRate,
		})
	}
	return emitResult(g, cmd, entitySlug, e, []string{"LINE", "CODE", "ACCOUNT", "DEBIT", "CREDIT", "NATIVE", "FX RATE"}, rows)
}

func emitPreview(g *Globals, cmd, entitySlug string, p ledger.EntryPreview) error {
	return emitResult(g, cmd, entitySlug, p, previewHeaders, previewRows(p))
}

var previewHeaders = []string{"LINE", "CODE", "ACCOUNT", "DEBIT", "CREDIT", "NATIVE"}

func dryRunRows(previews ...ledger.EntryPreview) [][]string {
	var rows [][]string
	for _, p := range previews {
		rows = append(rows, []string{"Preview", p.EntryDate, p.EntitySlug, "", "", ""})
		rows = append(rows, previewRows(p)...)
		if p.TotalDebit.Currency != "" {
			rows = append(rows, []string{"Total", "", fmt.Sprintf("Balanced %t, locked %t", p.Balanced, p.PeriodLocked), fmtMoney(p.TotalDebit), fmtMoney(p.TotalCredit), ""})
		}
		for _, msg := range p.ValidationErrors {
			rows = append(rows, []string{"Validation", "", msg, "", "", ""})
		}
	}
	return rows
}

func previewRows(p ledger.EntryPreview) [][]string {
	rows := make([][]string, 0, len(p.Lines))
	for _, ln := range p.Lines {
		dr, cr := "", ""
		if ln.Direction == domain.DirectionDebit {
			dr = fmtMoney(ln.Functional)
		} else {
			cr = fmtMoney(ln.Functional)
		}
		rows = append(rows, []string{
			strconv.Itoa(ln.LineNo), ln.AccountCode, ln.AccountName, dr, cr, fmtMoney(ln.Native),
		})
	}
	return rows
}

func fmtMoney(m domain.MoneyDisplay) string {
	if m.Currency == "" {
		return m.Amount
	}
	return m.Amount + " " + string(m.Currency)
}
