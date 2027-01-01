package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/client"
	"github.com/voska/openbooks/internal/config"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/export"
	"github.com/voska/openbooks/internal/ledger"
)

// Backend abstracts local SQLite/PostgreSQL service calls and remote HTTP REST calls
// behind one identical interface so every CLI command supports --db AND --server seamlessly.
type Backend interface {
	CreateEntity(ctx context.Context, in ledger.CreateEntityInput) (ledger.Entity, error)
	ListEntities(ctx context.Context) ([]ledger.Entity, error)
	GetEntity(ctx context.Context, slug string) (ledger.Entity, error)

	CreateAccount(ctx context.Context, entitySlug string, in ledger.CreateAccountInput) (ledger.Account, error)
	ListAccounts(ctx context.Context, entitySlug string, includeInactive bool) ([]ledger.Account, error)
	UpdateAccountTaxMap(ctx context.Context, entitySlug, code string, taxLine *string) (ledger.Account, error)
	ArchiveAccount(ctx context.Context, entitySlug, code string) (ledger.Account, error)

	CreateDimension(ctx context.Context, entitySlug, slug, name string) (ledger.Dimension, error)
	CreateDimensionValue(ctx context.Context, entitySlug, dimSlug, code, name string) (ledger.DimensionValue, error)
	ListDimensions(ctx context.Context, entitySlug string) ([]ledger.Dimension, error)

	PreviewEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.EntryPreview, error)
	PostEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.JournalEntry, error)
	ListEntries(ctx context.Context, entitySlug, from, to string, limit int) ([]ledger.JournalEntry, error)
	GetEntry(ctx context.Context, entitySlug, id string) (ledger.JournalEntry, error)
	ReverseEntry(ctx context.Context, entitySlug, id, reverseDate, reason string) (ledger.JournalEntry, error)
	PostIntercompany(ctx context.Context, in ledger.IntercompanyInput) (ledger.IntercompanyResult, error)

	ProposeEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.Proposal, error)
	ListProposals(ctx context.Context, entitySlug, status string) ([]ledger.Proposal, error)
	ApproveProposal(ctx context.Context, entitySlug, id, note string) (ledger.Proposal, ledger.JournalEntry, error)
	RejectProposal(ctx context.Context, entitySlug, id, note string) (ledger.Proposal, error)

	LockPeriod(ctx context.Context, entitySlug, through string, mode domain.PeriodLockMode, reason string) (ledger.PeriodLock, error)
	ReopenPeriod(ctx context.Context, entitySlug, id, reason string) (ledger.PeriodLock, error)
	ListPeriodLocks(ctx context.Context, entitySlug string, activeOnly bool) ([]ledger.PeriodLock, error)

	TrialBalance(ctx context.Context, entitySlug, asOf string, excludeAdjusting bool) (ledger.TrialBalanceReport, error)
	ConsolidatedTrialBalance(ctx context.Context, parentSlug, asOf string, eliminate bool) (ledger.ConsolidatedTrialBalanceReport, error)
	ProfitAndLoss(ctx context.Context, entitySlug, from, to string, basis domain.AccountingBasis, excludeAdjusting bool) (ledger.ProfitAndLossReport, error)
	BalanceSheet(ctx context.Context, entitySlug, asOf string) (ledger.BalanceSheetReport, error)
	CashFlowStatement(ctx context.Context, entitySlug, from, to string) (ledger.CashFlowReport, error)
	GeneralLedger(ctx context.Context, entitySlug, from, to, account string) ([]ledger.GeneralLedgerRow, error)
	Aging(ctx context.Context, entitySlug, side, asOf string) (ledger.AgingReport, error)
	Report1099(ctx context.Context, entitySlug string, year int) (ledger.Report1099, error)
	SanityCheck(ctx context.Context, entitySlug string, year int) (ledger.SanityCheckReport, error)

	Verify(ctx context.Context) (ledger.VerifyReport, error)
	ListAuditLog(ctx context.Context, entitySlug string, limit int) ([]ledger.AuditEvent, error)

	IssueToken(ctx context.Context, in auth.IssueTokenInput) (auth.IssuedToken, error)
	ListTokens(ctx context.Context) ([]auth.TokenRecord, error)
	RevokeToken(ctx context.Context, id string) error

	ListUsers(ctx context.Context) ([]auth.User, error)
	CreateUser(ctx context.Context, in auth.CreateUserInput) (auth.User, error)
	InviteUser(ctx context.Context, in auth.InviteUserInput) (client.IssuedInviteResult, error)
	ReinviteUser(ctx context.Context, idOrEmail string) (client.IssuedInviteResult, error)
	UpdateUser(ctx context.Context, idOrEmail string, in auth.UpdateUserInput) (auth.User, error)
	RevokeUserSessions(ctx context.Context, idOrEmail string) error

	UploadAttachment(ctx context.Context, entitySlug, filename, mimeType, extractedText string, r io.Reader) (ledger.Attachment, error)
	ListAttachments(ctx context.Context, entitySlug string, unlinkedOnly bool) ([]ledger.Attachment, error)
	DownloadAttachment(ctx context.Context, entitySlug, id string, w io.Writer) (ledger.Attachment, int64, error)
	LinkAttachment(ctx context.Context, entitySlug, id, targetType, targetID string) (ledger.AttachmentLink, error)
	UnlinkAttachment(ctx context.Context, entitySlug, id, targetType, targetID string) error

	CreateSource(ctx context.Context, entitySlug string, in ledger.CreateSourceInput) (ledger.Source, error)
	ListSources(ctx context.Context, entitySlug string) ([]ledger.Source, error)
	IngestBatch(ctx context.Context, entitySlug, sourceID string, records []ledger.IngestRecord, nextCursor string) (ledger.SyncSummary, error)
	CreateRule(ctx context.Context, entitySlug string, in ledger.CreateRuleInput) (ledger.CategorizationRule, error)
	ListRules(ctx context.Context, entitySlug string) ([]ledger.CategorizationRule, error)
	ListStagedTransactions(ctx context.Context, entitySlug, status string, limit int) ([]ledger.StagedTransaction, error)
	PostStagedTransaction(ctx context.Context, entitySlug, id, targetAccount, feeAccount, memo, fxRate string) (ledger.JournalEntry, error)
	MatchStagedTransaction(ctx context.Context, entitySlug, id, entryID string) (ledger.StagedTransaction, error)
	IgnoreStagedTransaction(ctx context.Context, entitySlug, id, reason string) (ledger.StagedTransaction, error)

	StartReconciliation(ctx context.Context, entitySlug string, in ledger.StartReconciliationInput) (ledger.Reconciliation, error)
	FinalizeReconciliation(ctx context.Context, entitySlug, id string, lineIDs []string) (ledger.Reconciliation, error)
	ListReconciliations(ctx context.Context, entitySlug, accountCode string) ([]ledger.Reconciliation, error)
	AccountCoverage(ctx context.Context, entitySlug, accountCode, from, to string) (ledger.CoverageReport, error)

	CreateExpenseClaim(ctx context.Context, entitySlug string, in ledger.CreateClaimInput) (ledger.ExpenseClaim, error)
	AddExpenseClaimLine(ctx context.Context, entitySlug, claimID string, in ledger.AddClaimLineInput) (ledger.ExpenseClaimLine, error)
	SubmitExpenseClaim(ctx context.Context, entitySlug, claimID string) (ledger.ExpenseClaim, error)
	ApproveExpenseClaim(ctx context.Context, entitySlug, claimID, payableAccount string) (ledger.ExpenseClaim, ledger.JournalEntry, error)
	SettleExpenseClaim(ctx context.Context, entitySlug, claimID, bankAccount, payableAccount, settleDate string) (ledger.ExpenseClaim, ledger.JournalEntry, error)
	GetExpenseClaim(ctx context.Context, entitySlug, claimID string) (ledger.ExpenseClaim, error)
	ListExpenseClaims(ctx context.Context, entitySlug, status string) ([]ledger.ExpenseClaim, error)

	CreateCounterparty(ctx context.Context, entitySlug string, in ledger.CreateCounterpartyInput) (ledger.Counterparty, error)
	ListCounterparties(ctx context.Context, entitySlug string) ([]ledger.Counterparty, error)
	RevealCounterpartyTIN(ctx context.Context, entitySlug, code string) (string, error)
	CreateDocument(ctx context.Context, entitySlug string, in ledger.CreateDocumentInput) (ledger.Document, error)
	IssueDocument(ctx context.Context, entitySlug, id string) (ledger.Document, *ledger.JournalEntry, error)
	VoidDocument(ctx context.Context, entitySlug, id, reason string) (ledger.Document, error)
	ListDocuments(ctx context.Context, entitySlug, docType, status string) ([]ledger.Document, error)
	RecordPayment(ctx context.Context, entitySlug string, in ledger.RecordPaymentInput) (ledger.Payment, error)

	CreateSchedule(ctx context.Context, entitySlug string, in ledger.CreateScheduleInput) (ledger.Schedule, error)
	ListSchedules(ctx context.Context, entitySlug string) ([]ledger.Schedule, error)
	RunSchedulePeriod(ctx context.Context, entitySlug, id, periodKey, runDate string) (ledger.ScheduleRun, error)
	RunFXRevaluation(ctx context.Context, entitySlug string, in ledger.FXRevaluationInput) (ledger.FXRevaluation, error)

	ExportCPAPacket(ctx context.Context, entitySlug string, opts export.CPAPacketOptions, w io.Writer) (export.CPAPacketSummary, error)
}

func (g *Globals) openBackend(ctx context.Context) (Backend, config.Profile, func(), error) {
	if cl, target, isRemote, err := g.openRemote(); err != nil {
		return nil, config.Profile{}, nil, err
	} else if isRemote {
		return &remoteBackend{cl: cl}, target, func() {}, nil
	}
	svc, actor, target, cleanup, err := g.openService(ctx)
	if err != nil {
		return nil, config.Profile{}, nil, err
	}
	return &localBackend{svc: svc, actor: actor}, target, cleanup, nil
}

type localBackend struct {
	svc   *ledger.Service
	actor auth.Actor
}

func (b *localBackend) CreateEntity(ctx context.Context, in ledger.CreateEntityInput) (ledger.Entity, error) {
	return b.svc.CreateEntity(ctx, b.actor, in)
}

func (b *localBackend) ListEntities(ctx context.Context) ([]ledger.Entity, error) {
	return b.svc.ListEntities(ctx, b.actor)
}

func (b *localBackend) GetEntity(ctx context.Context, slug string) (ledger.Entity, error) {
	return b.svc.GetEntity(ctx, b.actor, slug)
}

func (b *localBackend) CreateAccount(ctx context.Context, entitySlug string, in ledger.CreateAccountInput) (ledger.Account, error) {
	return b.svc.CreateAccount(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) ListAccounts(ctx context.Context, entitySlug string, includeInactive bool) ([]ledger.Account, error) {
	return b.svc.ListAccounts(ctx, b.actor, entitySlug, includeInactive)
}

func (b *localBackend) UpdateAccountTaxMap(ctx context.Context, entitySlug, code string, taxLine *string) (ledger.Account, error) {
	return b.svc.UpdateAccountTaxMap(ctx, b.actor, entitySlug, code, taxLine)
}

func (b *localBackend) ArchiveAccount(ctx context.Context, entitySlug, code string) (ledger.Account, error) {
	return b.svc.ArchiveAccount(ctx, b.actor, entitySlug, code)
}

func (b *localBackend) CreateDimension(ctx context.Context, entitySlug, slug, name string) (ledger.Dimension, error) {
	return b.svc.CreateDimension(ctx, b.actor, entitySlug, slug, name)
}

func (b *localBackend) CreateDimensionValue(ctx context.Context, entitySlug, dimSlug, code, name string) (ledger.DimensionValue, error) {
	return b.svc.CreateDimensionValue(ctx, b.actor, entitySlug, dimSlug, code, name)
}

func (b *localBackend) ListDimensions(ctx context.Context, entitySlug string) ([]ledger.Dimension, error) {
	return b.svc.ListDimensions(ctx, b.actor, entitySlug)
}

func (b *localBackend) PreviewEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.EntryPreview, error) {
	return b.svc.PreviewEntry(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) PostEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.JournalEntry, error) {
	return b.svc.PostEntry(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) ListEntries(ctx context.Context, entitySlug, from, to string, limit int) ([]ledger.JournalEntry, error) {
	return b.svc.ListEntries(ctx, b.actor, entitySlug, from, to, limit)
}

func (b *localBackend) GetEntry(ctx context.Context, entitySlug, id string) (ledger.JournalEntry, error) {
	return b.svc.GetEntry(ctx, b.actor, entitySlug, id)
}

func (b *localBackend) ReverseEntry(ctx context.Context, entitySlug, id, reverseDate, reason string) (ledger.JournalEntry, error) {
	return b.svc.ReverseEntry(ctx, b.actor, entitySlug, id, reverseDate, reason)
}

func (b *localBackend) PostIntercompany(ctx context.Context, in ledger.IntercompanyInput) (ledger.IntercompanyResult, error) {
	return b.svc.PostIntercompany(ctx, b.actor, in)
}

func (b *localBackend) ProposeEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.Proposal, error) {
	return b.svc.ProposeEntry(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) ListProposals(ctx context.Context, entitySlug, status string) ([]ledger.Proposal, error) {
	return b.svc.ListProposals(ctx, b.actor, entitySlug, status)
}

func (b *localBackend) ApproveProposal(ctx context.Context, entitySlug, id, note string) (ledger.Proposal, ledger.JournalEntry, error) {
	return b.svc.ApproveProposal(ctx, b.actor, entitySlug, id, note)
}

func (b *localBackend) RejectProposal(ctx context.Context, entitySlug, id, note string) (ledger.Proposal, error) {
	return b.svc.RejectProposal(ctx, b.actor, entitySlug, id, note)
}

func (b *localBackend) LockPeriod(ctx context.Context, entitySlug, through string, mode domain.PeriodLockMode, reason string) (ledger.PeriodLock, error) {
	return b.svc.LockPeriod(ctx, b.actor, entitySlug, through, mode, reason)
}

func (b *localBackend) ReopenPeriod(ctx context.Context, entitySlug, id, reason string) (ledger.PeriodLock, error) {
	return b.svc.ReopenPeriod(ctx, b.actor, entitySlug, id, reason)
}

func (b *localBackend) ListPeriodLocks(ctx context.Context, entitySlug string, activeOnly bool) ([]ledger.PeriodLock, error) {
	return b.svc.ListPeriodLocks(ctx, b.actor, entitySlug, activeOnly)
}

func (b *localBackend) TrialBalance(ctx context.Context, entitySlug, asOf string, excludeAdjusting bool) (ledger.TrialBalanceReport, error) {
	return b.svc.TrialBalance(ctx, b.actor, entitySlug, asOf, excludeAdjusting)
}

func (b *localBackend) ConsolidatedTrialBalance(ctx context.Context, parentSlug, asOf string, eliminate bool) (ledger.ConsolidatedTrialBalanceReport, error) {
	return b.svc.ConsolidatedTrialBalance(ctx, b.actor, parentSlug, asOf, eliminate)
}

func (b *localBackend) ProfitAndLoss(ctx context.Context, entitySlug, from, to string, basis domain.AccountingBasis, excludeAdjusting bool) (ledger.ProfitAndLossReport, error) {
	return b.svc.ProfitAndLoss(ctx, b.actor, entitySlug, from, to, basis, excludeAdjusting)
}

func (b *localBackend) BalanceSheet(ctx context.Context, entitySlug, asOf string) (ledger.BalanceSheetReport, error) {
	return b.svc.BalanceSheet(ctx, b.actor, entitySlug, asOf)
}

func (b *localBackend) CashFlowStatement(ctx context.Context, entitySlug, from, to string) (ledger.CashFlowReport, error) {
	return b.svc.CashFlowStatement(ctx, b.actor, entitySlug, from, to)
}

func (b *localBackend) GeneralLedger(ctx context.Context, entitySlug, from, to, account string) ([]ledger.GeneralLedgerRow, error) {
	return b.svc.GeneralLedger(ctx, b.actor, entitySlug, from, to, account)
}

func (b *localBackend) Aging(ctx context.Context, entitySlug, side, asOf string) (ledger.AgingReport, error) {
	return b.svc.Aging(ctx, b.actor, entitySlug, side, asOf)
}

func (b *localBackend) Report1099(ctx context.Context, entitySlug string, year int) (ledger.Report1099, error) {
	return b.svc.Report1099(ctx, b.actor, entitySlug, year)
}

func (b *localBackend) SanityCheck(ctx context.Context, entitySlug string, year int) (ledger.SanityCheckReport, error) {
	return b.svc.SanityCheck(ctx, b.actor, entitySlug, year)
}

func (b *localBackend) Verify(ctx context.Context) (ledger.VerifyReport, error) {
	return b.svc.Verify(ctx, b.actor)
}

func (b *localBackend) ListAuditLog(ctx context.Context, entitySlug string, limit int) ([]ledger.AuditEvent, error) {
	return b.svc.ListAuditLog(ctx, b.actor, entitySlug, limit)
}

func (b *localBackend) IssueToken(ctx context.Context, in auth.IssueTokenInput) (auth.IssuedToken, error) {
	return b.svc.Tokens().Issue(ctx, b.actor, in)
}

func (b *localBackend) ListTokens(ctx context.Context) ([]auth.TokenRecord, error) {
	return b.svc.Tokens().List(ctx, b.actor)
}

func (b *localBackend) RevokeToken(ctx context.Context, id string) error {
	return b.svc.Tokens().Revoke(ctx, b.actor, id)
}

func (b *localBackend) ListUsers(ctx context.Context) ([]auth.User, error) {
	return b.svc.Users().ListUsers(ctx, b.actor)
}

func (b *localBackend) CreateUser(ctx context.Context, in auth.CreateUserInput) (auth.User, error) {
	return b.svc.Users().CreateUser(ctx, b.actor, in)
}

func (b *localBackend) InviteUser(ctx context.Context, in auth.InviteUserInput) (client.IssuedInviteResult, error) {
	inv, err := b.svc.Users().InviteUser(ctx, b.actor, in)
	if err != nil {
		return client.IssuedInviteResult{}, err
	}
	return client.IssuedInviteResult{IssuedInvite: inv, InviteURL: inv.InvitePath}, nil
}

func (b *localBackend) ReinviteUser(ctx context.Context, idOrEmail string) (client.IssuedInviteResult, error) {
	u, err := b.svc.Users().GetUserByIDOrEmail(ctx, idOrEmail)
	if err != nil {
		return client.IssuedInviteResult{}, err
	}
	inv, err := b.svc.Users().ReinviteUser(ctx, b.actor, u.ID, auth.DefaultInviteTTL)
	if err != nil {
		return client.IssuedInviteResult{}, err
	}
	return client.IssuedInviteResult{IssuedInvite: inv, InviteURL: inv.InvitePath}, nil
}

func (b *localBackend) UpdateUser(ctx context.Context, idOrEmail string, in auth.UpdateUserInput) (auth.User, error) {
	u, err := b.svc.Users().GetUserByIDOrEmail(ctx, idOrEmail)
	if err != nil {
		return auth.User{}, err
	}
	return b.svc.Users().UpdateUser(ctx, b.actor, u.ID, in)
}

func (b *localBackend) RevokeUserSessions(ctx context.Context, idOrEmail string) error {
	u, err := b.svc.Users().GetUserByIDOrEmail(ctx, idOrEmail)
	if err != nil {
		return err
	}
	return b.svc.Users().RevokeAllUserSessions(ctx, b.actor, u.ID)
}

func (b *localBackend) UploadAttachment(ctx context.Context, entitySlug, filename, mimeType, extractedText string, r io.Reader) (ledger.Attachment, error) {
	return b.svc.UploadAttachment(ctx, b.actor, entitySlug, filename, mimeType, extractedText, r)
}

func (b *localBackend) ListAttachments(ctx context.Context, entitySlug string, unlinkedOnly bool) ([]ledger.Attachment, error) {
	return b.svc.ListAttachments(ctx, b.actor, entitySlug, unlinkedOnly)
}

func (b *localBackend) DownloadAttachment(ctx context.Context, entitySlug, id string, w io.Writer) (ledger.Attachment, int64, error) {
	att, rc, err := b.svc.OpenAttachment(ctx, b.actor, entitySlug, id)
	if err != nil {
		return ledger.Attachment{}, 0, err
	}
	defer func() { _ = rc.Close() }()
	n, err := io.Copy(w, rc)
	if err != nil {
		return ledger.Attachment{}, n, fmt.Errorf("copy attachment: %w", err)
	}
	return att, n, nil
}

func (b *localBackend) LinkAttachment(ctx context.Context, entitySlug, id, targetType, targetID string) (ledger.AttachmentLink, error) {
	return b.svc.LinkAttachment(ctx, b.actor, entitySlug, id, targetType, targetID)
}

func (b *localBackend) UnlinkAttachment(ctx context.Context, entitySlug, id, targetType, targetID string) error {
	return b.svc.UnlinkAttachment(ctx, b.actor, entitySlug, id, targetType, targetID)
}

func (b *localBackend) CreateSource(ctx context.Context, entitySlug string, in ledger.CreateSourceInput) (ledger.Source, error) {
	return b.svc.CreateSource(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) ListSources(ctx context.Context, entitySlug string) ([]ledger.Source, error) {
	return b.svc.ListSources(ctx, b.actor, entitySlug)
}

func (b *localBackend) IngestBatch(ctx context.Context, entitySlug, sourceID string, records []ledger.IngestRecord, nextCursor string) (ledger.SyncSummary, error) {
	return b.svc.IngestBatch(ctx, b.actor, entitySlug, sourceID, records, nextCursor)
}

func (b *localBackend) CreateRule(ctx context.Context, entitySlug string, in ledger.CreateRuleInput) (ledger.CategorizationRule, error) {
	return b.svc.CreateRule(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) ListRules(ctx context.Context, entitySlug string) ([]ledger.CategorizationRule, error) {
	return b.svc.ListRules(ctx, b.actor, entitySlug)
}

func (b *localBackend) ListStagedTransactions(ctx context.Context, entitySlug, status string, limit int) ([]ledger.StagedTransaction, error) {
	return b.svc.ListStagedTransactions(ctx, b.actor, entitySlug, status, limit)
}

func (b *localBackend) PostStagedTransaction(ctx context.Context, entitySlug, id, targetAccount, feeAccount, memo, fxRate string) (ledger.JournalEntry, error) {
	return b.svc.PostStagedTransaction(ctx, b.actor, entitySlug, id, targetAccount, feeAccount, memo, fxRate)
}

func (b *localBackend) MatchStagedTransaction(ctx context.Context, entitySlug, id, entryID string) (ledger.StagedTransaction, error) {
	return b.svc.MatchStagedTransaction(ctx, b.actor, entitySlug, id, entryID)
}

func (b *localBackend) IgnoreStagedTransaction(ctx context.Context, entitySlug, id, reason string) (ledger.StagedTransaction, error) {
	return b.svc.IgnoreStagedTransaction(ctx, b.actor, entitySlug, id, reason)
}

func (b *localBackend) StartReconciliation(ctx context.Context, entitySlug string, in ledger.StartReconciliationInput) (ledger.Reconciliation, error) {
	return b.svc.StartReconciliation(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) FinalizeReconciliation(ctx context.Context, entitySlug, id string, lineIDs []string) (ledger.Reconciliation, error) {
	return b.svc.FinalizeReconciliation(ctx, b.actor, entitySlug, id, lineIDs)
}

func (b *localBackend) ListReconciliations(ctx context.Context, entitySlug, accountCode string) ([]ledger.Reconciliation, error) {
	return b.svc.ListReconciliations(ctx, b.actor, entitySlug, accountCode)
}

func (b *localBackend) AccountCoverage(ctx context.Context, entitySlug, accountCode, from, to string) (ledger.CoverageReport, error) {
	return b.svc.AccountCoverage(ctx, b.actor, entitySlug, accountCode, from, to)
}

func (b *localBackend) CreateExpenseClaim(ctx context.Context, entitySlug string, in ledger.CreateClaimInput) (ledger.ExpenseClaim, error) {
	return b.svc.CreateExpenseClaim(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) AddExpenseClaimLine(ctx context.Context, entitySlug, claimID string, in ledger.AddClaimLineInput) (ledger.ExpenseClaimLine, error) {
	return b.svc.AddExpenseClaimLine(ctx, b.actor, entitySlug, claimID, in)
}

func (b *localBackend) SubmitExpenseClaim(ctx context.Context, entitySlug, claimID string) (ledger.ExpenseClaim, error) {
	return b.svc.SubmitExpenseClaim(ctx, b.actor, entitySlug, claimID)
}

func (b *localBackend) ApproveExpenseClaim(ctx context.Context, entitySlug, claimID, payableAccount string) (ledger.ExpenseClaim, ledger.JournalEntry, error) {
	return b.svc.ApproveExpenseClaim(ctx, b.actor, entitySlug, claimID, payableAccount)
}

func (b *localBackend) SettleExpenseClaim(ctx context.Context, entitySlug, claimID, bankAccount, payableAccount, settleDate string) (ledger.ExpenseClaim, ledger.JournalEntry, error) {
	return b.svc.SettleExpenseClaim(ctx, b.actor, entitySlug, claimID, bankAccount, payableAccount, settleDate)
}

func (b *localBackend) GetExpenseClaim(ctx context.Context, entitySlug, claimID string) (ledger.ExpenseClaim, error) {
	return b.svc.GetExpenseClaim(ctx, b.actor, entitySlug, claimID)
}

func (b *localBackend) ListExpenseClaims(ctx context.Context, entitySlug, status string) ([]ledger.ExpenseClaim, error) {
	return b.svc.ListExpenseClaims(ctx, b.actor, entitySlug, status)
}

func (b *localBackend) CreateCounterparty(ctx context.Context, entitySlug string, in ledger.CreateCounterpartyInput) (ledger.Counterparty, error) {
	return b.svc.CreateCounterparty(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) ListCounterparties(ctx context.Context, entitySlug string) ([]ledger.Counterparty, error) {
	return b.svc.ListCounterparties(ctx, b.actor, entitySlug)
}

func (b *localBackend) RevealCounterpartyTIN(ctx context.Context, entitySlug, code string) (string, error) {
	return b.svc.RevealCounterpartyTIN(ctx, b.actor, entitySlug, code)
}

func (b *localBackend) CreateDocument(ctx context.Context, entitySlug string, in ledger.CreateDocumentInput) (ledger.Document, error) {
	return b.svc.CreateDocument(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) IssueDocument(ctx context.Context, entitySlug, id string) (ledger.Document, *ledger.JournalEntry, error) {
	return b.svc.IssueDocument(ctx, b.actor, entitySlug, id)
}

func (b *localBackend) VoidDocument(ctx context.Context, entitySlug, id, reason string) (ledger.Document, error) {
	return b.svc.VoidDocument(ctx, b.actor, entitySlug, id, reason)
}

func (b *localBackend) ListDocuments(ctx context.Context, entitySlug, docType, status string) ([]ledger.Document, error) {
	return b.svc.ListDocuments(ctx, b.actor, entitySlug, docType, status)
}

func (b *localBackend) RecordPayment(ctx context.Context, entitySlug string, in ledger.RecordPaymentInput) (ledger.Payment, error) {
	return b.svc.RecordPayment(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) CreateSchedule(ctx context.Context, entitySlug string, in ledger.CreateScheduleInput) (ledger.Schedule, error) {
	return b.svc.CreateSchedule(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) ListSchedules(ctx context.Context, entitySlug string) ([]ledger.Schedule, error) {
	return b.svc.ListSchedules(ctx, b.actor, entitySlug)
}

func (b *localBackend) RunSchedulePeriod(ctx context.Context, entitySlug, id, periodKey, runDate string) (ledger.ScheduleRun, error) {
	return b.svc.RunSchedulePeriod(ctx, b.actor, entitySlug, id, periodKey, runDate)
}

func (b *localBackend) RunFXRevaluation(ctx context.Context, entitySlug string, in ledger.FXRevaluationInput) (ledger.FXRevaluation, error) {
	return b.svc.RunFXRevaluation(ctx, b.actor, entitySlug, in)
}

func (b *localBackend) ExportCPAPacket(ctx context.Context, entitySlug string, opts export.CPAPacketOptions, w io.Writer) (export.CPAPacketSummary, error) {
	return export.BuildCPAPacket(ctx, b.svc, b.actor, entitySlug, opts, w)
}

type remoteBackend struct {
	cl *client.Client
}

func (b *remoteBackend) CreateEntity(ctx context.Context, in ledger.CreateEntityInput) (ledger.Entity, error) {
	return b.cl.CreateEntity(ctx, in)
}

func (b *remoteBackend) ListEntities(ctx context.Context) ([]ledger.Entity, error) {
	return b.cl.ListEntities(ctx)
}

func (b *remoteBackend) GetEntity(ctx context.Context, slug string) (ledger.Entity, error) {
	return b.cl.GetEntity(ctx, slug)
}

func (b *remoteBackend) CreateAccount(ctx context.Context, entitySlug string, in ledger.CreateAccountInput) (ledger.Account, error) {
	return b.cl.CreateAccount(ctx, entitySlug, in)
}

func (b *remoteBackend) ListAccounts(ctx context.Context, entitySlug string, includeInactive bool) ([]ledger.Account, error) {
	return b.cl.ListAccounts(ctx, entitySlug, includeInactive)
}

func (b *remoteBackend) UpdateAccountTaxMap(ctx context.Context, entitySlug, code string, taxLine *string) (ledger.Account, error) {
	return b.cl.UpdateAccountTaxMap(ctx, entitySlug, code, taxLine)
}

func (b *remoteBackend) ArchiveAccount(ctx context.Context, entitySlug, code string) (ledger.Account, error) {
	return b.cl.ArchiveAccount(ctx, entitySlug, code)
}

func (b *remoteBackend) CreateDimension(ctx context.Context, entitySlug, slug, name string) (ledger.Dimension, error) {
	return b.cl.CreateDimension(ctx, entitySlug, slug, name)
}

func (b *remoteBackend) CreateDimensionValue(ctx context.Context, entitySlug, dimSlug, code, name string) (ledger.DimensionValue, error) {
	return b.cl.CreateDimensionValue(ctx, entitySlug, dimSlug, code, name)
}

func (b *remoteBackend) ListDimensions(ctx context.Context, entitySlug string) ([]ledger.Dimension, error) {
	return b.cl.ListDimensions(ctx, entitySlug)
}

func (b *remoteBackend) PreviewEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.EntryPreview, error) {
	return b.cl.PreviewEntry(ctx, entitySlug, in)
}

func (b *remoteBackend) PostEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.JournalEntry, error) {
	return b.cl.PostEntry(ctx, entitySlug, in)
}

func (b *remoteBackend) ListEntries(ctx context.Context, entitySlug, from, to string, limit int) ([]ledger.JournalEntry, error) {
	return b.cl.ListEntries(ctx, entitySlug, from, to, limit)
}

func (b *remoteBackend) GetEntry(ctx context.Context, entitySlug, id string) (ledger.JournalEntry, error) {
	return b.cl.GetEntry(ctx, entitySlug, id)
}

func (b *remoteBackend) ReverseEntry(ctx context.Context, entitySlug, id, reverseDate, reason string) (ledger.JournalEntry, error) {
	return b.cl.ReverseEntry(ctx, entitySlug, id, reverseDate, reason)
}

func (b *remoteBackend) PostIntercompany(ctx context.Context, in ledger.IntercompanyInput) (ledger.IntercompanyResult, error) {
	return b.cl.PostIntercompany(ctx, in)
}

func (b *remoteBackend) ProposeEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.Proposal, error) {
	return b.cl.ProposeEntry(ctx, entitySlug, in)
}

func (b *remoteBackend) ListProposals(ctx context.Context, entitySlug, status string) ([]ledger.Proposal, error) {
	return b.cl.ListProposals(ctx, entitySlug, status)
}

func (b *remoteBackend) ApproveProposal(ctx context.Context, entitySlug, id, note string) (ledger.Proposal, ledger.JournalEntry, error) {
	return b.cl.ApproveProposal(ctx, entitySlug, id, note)
}

func (b *remoteBackend) RejectProposal(ctx context.Context, entitySlug, id, note string) (ledger.Proposal, error) {
	return b.cl.RejectProposal(ctx, entitySlug, id, note)
}

func (b *remoteBackend) LockPeriod(ctx context.Context, entitySlug, through string, mode domain.PeriodLockMode, reason string) (ledger.PeriodLock, error) {
	return b.cl.LockPeriod(ctx, entitySlug, through, mode, reason)
}

func (b *remoteBackend) ReopenPeriod(ctx context.Context, entitySlug, id, reason string) (ledger.PeriodLock, error) {
	return b.cl.ReopenPeriod(ctx, entitySlug, id, reason)
}

func (b *remoteBackend) ListPeriodLocks(ctx context.Context, entitySlug string, activeOnly bool) ([]ledger.PeriodLock, error) {
	return b.cl.ListPeriodLocks(ctx, entitySlug, activeOnly)
}

func (b *remoteBackend) TrialBalance(ctx context.Context, entitySlug, asOf string, excludeAdjusting bool) (ledger.TrialBalanceReport, error) {
	return b.cl.TrialBalance(ctx, entitySlug, asOf, excludeAdjusting)
}

func (b *remoteBackend) ConsolidatedTrialBalance(ctx context.Context, parentSlug, asOf string, eliminate bool) (ledger.ConsolidatedTrialBalanceReport, error) {
	return b.cl.ConsolidatedTrialBalance(ctx, parentSlug, asOf, eliminate)
}

func (b *remoteBackend) ProfitAndLoss(ctx context.Context, entitySlug, from, to string, basis domain.AccountingBasis, excludeAdjusting bool) (ledger.ProfitAndLossReport, error) {
	return b.cl.ProfitAndLoss(ctx, entitySlug, from, to, basis, excludeAdjusting)
}

func (b *remoteBackend) BalanceSheet(ctx context.Context, entitySlug, asOf string) (ledger.BalanceSheetReport, error) {
	return b.cl.BalanceSheet(ctx, entitySlug, asOf)
}

func (b *remoteBackend) CashFlowStatement(ctx context.Context, entitySlug, from, to string) (ledger.CashFlowReport, error) {
	return b.cl.CashFlowStatement(ctx, entitySlug, from, to)
}

func (b *remoteBackend) GeneralLedger(ctx context.Context, entitySlug, from, to, account string) ([]ledger.GeneralLedgerRow, error) {
	return b.cl.GeneralLedger(ctx, entitySlug, from, to, account)
}

func (b *remoteBackend) Aging(ctx context.Context, entitySlug, side, asOf string) (ledger.AgingReport, error) {
	return b.cl.Aging(ctx, entitySlug, side, asOf)
}

func (b *remoteBackend) Report1099(ctx context.Context, entitySlug string, year int) (ledger.Report1099, error) {
	return b.cl.Report1099(ctx, entitySlug, year)
}

func (b *remoteBackend) SanityCheck(ctx context.Context, entitySlug string, year int) (ledger.SanityCheckReport, error) {
	return b.cl.SanityCheck(ctx, entitySlug, year)
}

func (b *remoteBackend) Verify(ctx context.Context) (ledger.VerifyReport, error) {
	return b.cl.Verify(ctx)
}

func (b *remoteBackend) ListAuditLog(ctx context.Context, entitySlug string, limit int) ([]ledger.AuditEvent, error) {
	return b.cl.ListAuditLog(ctx, entitySlug, limit)
}

func (b *remoteBackend) IssueToken(ctx context.Context, in auth.IssueTokenInput) (auth.IssuedToken, error) {
	return b.cl.IssueToken(ctx, in)
}

func (b *remoteBackend) ListTokens(ctx context.Context) ([]auth.TokenRecord, error) {
	return b.cl.ListTokens(ctx)
}

func (b *remoteBackend) RevokeToken(ctx context.Context, id string) error {
	return b.cl.RevokeToken(ctx, id)
}

func (b *remoteBackend) resolveRemoteUserID(ctx context.Context, idOrEmail string) (string, error) {
	if !strings.Contains(idOrEmail, "@") {
		return idOrEmail, nil
	}
	users, err := b.cl.ListUsers(ctx)
	if err != nil {
		return "", err
	}
	for _, u := range users {
		if strings.EqualFold(u.Email, strings.TrimSpace(idOrEmail)) {
			return u.ID, nil
		}
	}
	return "", errfmt.New(errfmt.ExitNotFound, "user_not_found", fmt.Sprintf("user %q not found", idOrEmail), "", nil)
}

func (b *remoteBackend) ListUsers(ctx context.Context) ([]auth.User, error) {
	return b.cl.ListUsers(ctx)
}

func (b *remoteBackend) CreateUser(ctx context.Context, in auth.CreateUserInput) (auth.User, error) {
	return b.cl.CreateUser(ctx, in)
}

func (b *remoteBackend) InviteUser(ctx context.Context, in auth.InviteUserInput) (client.IssuedInviteResult, error) {
	return b.cl.InviteUser(ctx, in)
}

func (b *remoteBackend) ReinviteUser(ctx context.Context, idOrEmail string) (client.IssuedInviteResult, error) {
	id, err := b.resolveRemoteUserID(ctx, idOrEmail)
	if err != nil {
		return client.IssuedInviteResult{}, err
	}
	return b.cl.ReinviteUser(ctx, id)
}

func (b *remoteBackend) UpdateUser(ctx context.Context, idOrEmail string, in auth.UpdateUserInput) (auth.User, error) {
	id, err := b.resolveRemoteUserID(ctx, idOrEmail)
	if err != nil {
		return auth.User{}, err
	}
	return b.cl.UpdateUser(ctx, id, in)
}

func (b *remoteBackend) RevokeUserSessions(ctx context.Context, idOrEmail string) error {
	id, err := b.resolveRemoteUserID(ctx, idOrEmail)
	if err != nil {
		return err
	}
	return b.cl.RevokeUserSessions(ctx, id)
}

func (b *remoteBackend) UploadAttachment(ctx context.Context, entitySlug, filename, mimeType, extractedText string, r io.Reader) (ledger.Attachment, error) {
	return b.cl.UploadAttachment(ctx, entitySlug, filename, mimeType, extractedText, r)
}

func (b *remoteBackend) ListAttachments(ctx context.Context, entitySlug string, unlinkedOnly bool) ([]ledger.Attachment, error) {
	return b.cl.ListAttachments(ctx, entitySlug, unlinkedOnly)
}

func (b *remoteBackend) DownloadAttachment(ctx context.Context, entitySlug, id string, w io.Writer) (ledger.Attachment, int64, error) {
	return b.cl.DownloadAttachment(ctx, entitySlug, id, w)
}

func (b *remoteBackend) LinkAttachment(ctx context.Context, entitySlug, id, targetType, targetID string) (ledger.AttachmentLink, error) {
	return b.cl.LinkAttachment(ctx, entitySlug, id, targetType, targetID)
}

func (b *remoteBackend) UnlinkAttachment(ctx context.Context, entitySlug, id, targetType, targetID string) error {
	return b.cl.UnlinkAttachment(ctx, entitySlug, id, targetType, targetID)
}

func (b *remoteBackend) CreateSource(ctx context.Context, entitySlug string, in ledger.CreateSourceInput) (ledger.Source, error) {
	return b.cl.CreateSource(ctx, entitySlug, in)
}

func (b *remoteBackend) ListSources(ctx context.Context, entitySlug string) ([]ledger.Source, error) {
	return b.cl.ListSources(ctx, entitySlug)
}

func (b *remoteBackend) IngestBatch(ctx context.Context, entitySlug, sourceID string, records []ledger.IngestRecord, nextCursor string) (ledger.SyncSummary, error) {
	return b.cl.IngestBatch(ctx, entitySlug, sourceID, records, nextCursor)
}

func (b *remoteBackend) CreateRule(ctx context.Context, entitySlug string, in ledger.CreateRuleInput) (ledger.CategorizationRule, error) {
	return b.cl.CreateRule(ctx, entitySlug, in)
}

func (b *remoteBackend) ListRules(ctx context.Context, entitySlug string) ([]ledger.CategorizationRule, error) {
	return b.cl.ListRules(ctx, entitySlug)
}

func (b *remoteBackend) ListStagedTransactions(ctx context.Context, entitySlug, status string, limit int) ([]ledger.StagedTransaction, error) {
	return b.cl.ListStagedTransactions(ctx, entitySlug, status, limit)
}

func (b *remoteBackend) PostStagedTransaction(ctx context.Context, entitySlug, id, targetAccount, feeAccount, memo, fxRate string) (ledger.JournalEntry, error) {
	return b.cl.PostStagedTransaction(ctx, entitySlug, id, targetAccount, feeAccount, memo, fxRate)
}

func (b *remoteBackend) MatchStagedTransaction(ctx context.Context, entitySlug, id, entryID string) (ledger.StagedTransaction, error) {
	return b.cl.MatchStagedTransaction(ctx, entitySlug, id, entryID)
}

func (b *remoteBackend) IgnoreStagedTransaction(ctx context.Context, entitySlug, id, reason string) (ledger.StagedTransaction, error) {
	return b.cl.IgnoreStagedTransaction(ctx, entitySlug, id, reason)
}

func (b *remoteBackend) StartReconciliation(ctx context.Context, entitySlug string, in ledger.StartReconciliationInput) (ledger.Reconciliation, error) {
	return b.cl.StartReconciliation(ctx, entitySlug, in)
}

func (b *remoteBackend) FinalizeReconciliation(ctx context.Context, entitySlug, id string, lineIDs []string) (ledger.Reconciliation, error) {
	return b.cl.FinalizeReconciliation(ctx, entitySlug, id, lineIDs)
}

func (b *remoteBackend) ListReconciliations(ctx context.Context, entitySlug, accountCode string) ([]ledger.Reconciliation, error) {
	return b.cl.ListReconciliations(ctx, entitySlug, accountCode)
}

func (b *remoteBackend) AccountCoverage(ctx context.Context, entitySlug, accountCode, from, to string) (ledger.CoverageReport, error) {
	return b.cl.AccountCoverage(ctx, entitySlug, accountCode, from, to)
}

func (b *remoteBackend) CreateExpenseClaim(ctx context.Context, entitySlug string, in ledger.CreateClaimInput) (ledger.ExpenseClaim, error) {
	return b.cl.CreateExpenseClaim(ctx, entitySlug, in)
}

func (b *remoteBackend) AddExpenseClaimLine(ctx context.Context, entitySlug, claimID string, in ledger.AddClaimLineInput) (ledger.ExpenseClaimLine, error) {
	return b.cl.AddExpenseClaimLine(ctx, entitySlug, claimID, in)
}

func (b *remoteBackend) SubmitExpenseClaim(ctx context.Context, entitySlug, claimID string) (ledger.ExpenseClaim, error) {
	return b.cl.SubmitExpenseClaim(ctx, entitySlug, claimID)
}

func (b *remoteBackend) ApproveExpenseClaim(ctx context.Context, entitySlug, claimID, payableAccount string) (ledger.ExpenseClaim, ledger.JournalEntry, error) {
	return b.cl.ApproveExpenseClaim(ctx, entitySlug, claimID, payableAccount)
}

func (b *remoteBackend) SettleExpenseClaim(ctx context.Context, entitySlug, claimID, bankAccount, payableAccount, settleDate string) (ledger.ExpenseClaim, ledger.JournalEntry, error) {
	return b.cl.SettleExpenseClaim(ctx, entitySlug, claimID, bankAccount, payableAccount, settleDate)
}

func (b *remoteBackend) GetExpenseClaim(ctx context.Context, entitySlug, claimID string) (ledger.ExpenseClaim, error) {
	return b.cl.GetExpenseClaim(ctx, entitySlug, claimID)
}

func (b *remoteBackend) ListExpenseClaims(ctx context.Context, entitySlug, status string) ([]ledger.ExpenseClaim, error) {
	return b.cl.ListExpenseClaims(ctx, entitySlug, status)
}

func (b *remoteBackend) CreateCounterparty(ctx context.Context, entitySlug string, in ledger.CreateCounterpartyInput) (ledger.Counterparty, error) {
	return b.cl.CreateCounterparty(ctx, entitySlug, in)
}

func (b *remoteBackend) ListCounterparties(ctx context.Context, entitySlug string) ([]ledger.Counterparty, error) {
	return b.cl.ListCounterparties(ctx, entitySlug)
}

func (b *remoteBackend) RevealCounterpartyTIN(ctx context.Context, entitySlug, code string) (string, error) {
	return b.cl.RevealCounterpartyTIN(ctx, entitySlug, code)
}

func (b *remoteBackend) CreateDocument(ctx context.Context, entitySlug string, in ledger.CreateDocumentInput) (ledger.Document, error) {
	return b.cl.CreateDocument(ctx, entitySlug, in)
}

func (b *remoteBackend) IssueDocument(ctx context.Context, entitySlug, id string) (ledger.Document, *ledger.JournalEntry, error) {
	return b.cl.IssueDocument(ctx, entitySlug, id)
}

func (b *remoteBackend) VoidDocument(ctx context.Context, entitySlug, id, reason string) (ledger.Document, error) {
	return b.cl.VoidDocument(ctx, entitySlug, id, reason)
}

func (b *remoteBackend) ListDocuments(ctx context.Context, entitySlug, docType, status string) ([]ledger.Document, error) {
	return b.cl.ListDocuments(ctx, entitySlug, docType, status)
}

func (b *remoteBackend) RecordPayment(ctx context.Context, entitySlug string, in ledger.RecordPaymentInput) (ledger.Payment, error) {
	return b.cl.RecordPayment(ctx, entitySlug, in)
}

func (b *remoteBackend) CreateSchedule(ctx context.Context, entitySlug string, in ledger.CreateScheduleInput) (ledger.Schedule, error) {
	return b.cl.CreateSchedule(ctx, entitySlug, in)
}

func (b *remoteBackend) ListSchedules(ctx context.Context, entitySlug string) ([]ledger.Schedule, error) {
	return b.cl.ListSchedules(ctx, entitySlug)
}

func (b *remoteBackend) RunSchedulePeriod(ctx context.Context, entitySlug, id, periodKey, runDate string) (ledger.ScheduleRun, error) {
	return b.cl.RunSchedulePeriod(ctx, entitySlug, id, periodKey, runDate)
}

func (b *remoteBackend) RunFXRevaluation(ctx context.Context, entitySlug string, in ledger.FXRevaluationInput) (ledger.FXRevaluation, error) {
	return b.cl.RunFXRevaluation(ctx, entitySlug, in)
}

func (b *remoteBackend) ExportCPAPacket(ctx context.Context, entitySlug string, opts export.CPAPacketOptions, w io.Writer) (export.CPAPacketSummary, error) {
	if err := b.cl.DownloadCPAPacket(ctx, entitySlug, opts.TaxYear, opts.Basis, opts.Override, w); err != nil {
		return export.CPAPacketSummary{}, err
	}
	return export.CPAPacketSummary{EntitySlug: entitySlug, TaxYear: opts.TaxYear, Basis: opts.Basis, SanityCheckReady: true}, nil
}
