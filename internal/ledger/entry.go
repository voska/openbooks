package ledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/store"
)

// JournalLineInput specifies one debit or credit leg when creating or previewing an entry.
type JournalLineInput struct {
	AccountCode string            `json:"account_code"`
	Direction   domain.Direction  `json:"direction"`
	Currency    domain.Currency   `json:"currency,omitempty"`
	Amount      string            `json:"amount,omitempty"`
	AmountMinor *int64            `json:"amount_minor,omitempty"`
	FXRate      string            `json:"fx_rate,omitempty"`
	FXRateNanos *int64            `json:"fx_rate_nanos,omitempty"`
	FXRateDate  string            `json:"fx_rate_date,omitempty"`
	FXSource    string            `json:"fx_source,omitempty"`
	Memo        string            `json:"memo,omitempty"`
	Dimensions  map[string]string `json:"dimensions,omitempty"` // dimension_slug -> value_code
}

// PostEntryInput is the canonical request payload for posting, previewing, or proposing a journal entry.
type PostEntryInput struct {
	EntryDate          string             `json:"entry_date"`
	EntryKind          domain.EntryKind   `json:"entry_kind,omitempty"`
	IsAdjusting        bool               `json:"is_adjusting,omitempty"`
	Description        string             `json:"description"`
	Reference          string             `json:"reference,omitempty"`
	Memo               string             `json:"memo,omitempty"`
	IdempotencyKey     string             `json:"idempotency_key,omitempty"`
	IntercompanyPairID *string            `json:"intercompany_pair_id,omitempty"`
	ReversesEntryID    *string            `json:"reverses_entry_id,omitempty"`
	Lines              []JournalLineInput `json:"lines"`
}

// JournalLine represents a persisted or previewed journal posting line.
type JournalLine struct {
	ID                string              `json:"id,omitempty"`
	LineNo            int                 `json:"line_no"`
	AccountID         string              `json:"account_id"`
	AccountCode       string              `json:"account_code"`
	AccountName       string              `json:"account_name"`
	Direction         domain.Direction    `json:"direction"`
	Native            domain.MoneyDisplay `json:"native"`
	FXRateNanos       int64               `json:"fx_rate_nanos"`
	FXRate            string              `json:"fx_rate"`
	FXRateDate        string              `json:"fx_rate_date"`
	FXRateSource      string              `json:"fx_rate_source"`
	Functional        domain.MoneyDisplay `json:"functional"`
	Memo              string              `json:"memo,omitempty"`
	DimensionValueIDs []string            `json:"dimension_value_ids,omitempty"`
	ReconciliationID  *string             `json:"reconciliation_id,omitempty"`
	ClearedAt         *string             `json:"cleared_at,omitempty"`
}

// JournalEntry represents a persisted journal entry and its lines.
type JournalEntry struct {
	ID                 string              `json:"id"`
	EntityID           string              `json:"entity_id"`
	EntitySlug         string              `json:"entity_slug,omitempty"`
	EntryNumber        int64               `json:"entry_number"`
	EntryDate          string              `json:"entry_date"`
	Status             domain.EntryStatus  `json:"status"`
	EntryKind          domain.EntryKind    `json:"entry_kind"`
	IsAdjusting        bool                `json:"is_adjusting"`
	Description        string              `json:"description"`
	Reference          *string             `json:"reference,omitempty"`
	Memo               *string             `json:"memo,omitempty"`
	ReversesEntryID    *string             `json:"reverses_entry_id,omitempty"`
	IntercompanyPairID *string             `json:"intercompany_pair_id,omitempty"`
	IdempotencyKey     *string             `json:"idempotency_key,omitempty"`
	PostedBy           *string             `json:"posted_by,omitempty"`
	ApprovedBy         *string             `json:"approved_by,omitempty"`
	PostedAt           *string             `json:"posted_at,omitempty"`
	CreatedAt          string              `json:"created_at"`
	TotalDebit         domain.MoneyDisplay `json:"total_debit"`
	TotalCredit        domain.MoneyDisplay `json:"total_credit"`
	Lines              []JournalLine       `json:"lines"`
}

// EntryPreview returns deterministic validation and functional totals without mutating the DB.
type EntryPreview struct {
	EntitySlug       string              `json:"entity_slug"`
	EntryDate        string              `json:"entry_date"`
	Balanced         bool                `json:"balanced"`
	PeriodLocked     bool                `json:"period_locked"`
	TotalDebit       domain.MoneyDisplay `json:"total_debit"`
	TotalCredit      domain.MoneyDisplay `json:"total_credit"`
	Lines            []JournalLine       `json:"lines"`
	ValidationErrors []string            `json:"validation_errors,omitempty"`
}

// Proposal holds a staged balanced journal entry awaiting review by a separate actor.
type Proposal struct {
	ID            string         `json:"id"`
	EntityID      string         `json:"entity_id"`
	EntitySlug    string         `json:"entity_slug,omitempty"`
	Kind          string         `json:"kind"`
	Status        string         `json:"status"`
	Payload       PostEntryInput `json:"payload"`
	ProposerID    string         `json:"proposer_id"`
	ProposerLabel string         `json:"proposer_label,omitempty"`
	ProposerRole  string         `json:"proposer_role"`
	ProposedAt    string         `json:"proposed_at"`
	ReviewerID    *string        `json:"reviewer_id,omitempty"`
	ReviewerLabel *string        `json:"reviewer_label,omitempty"`
	ReviewerRole  *string        `json:"reviewer_role,omitempty"`
	ReviewNote    *string        `json:"review_note,omitempty"`
	ResolvedAt    *string        `json:"resolved_at,omitempty"`
	PostedEntryID *string        `json:"posted_entry_id,omitempty"`
}

// IntercompanyInput posts two balanced entries atomically across two entities under one pair ID.
type IntercompanyInput struct {
	FromEntity  string             `json:"from_entity"`
	ToEntity    string             `json:"to_entity"`
	EntryDate   string             `json:"entry_date"`
	Description string             `json:"description"`
	Reference   string             `json:"reference,omitempty"`
	FromLines   []JournalLineInput `json:"from_lines"`
	ToLines     []JournalLineInput `json:"to_lines"`
}

// IntercompanyResult returns both linked journal entries sharing IntercompanyPairID.
type IntercompanyResult struct {
	IntercompanyPairID string       `json:"intercompany_pair_id"`
	FromEntry          JournalEntry `json:"from_entry"`
	ToEntry            JournalEntry `json:"to_entry"`
}

type resolvedEntry struct {
	entity      Entity
	entryDate   domain.Date
	entryKind   domain.EntryKind
	isAdjusting bool
	description string
	lines       []JournalLine
	totalDebit  int64
	totalCredit int64
}

// PreviewEntry validates and computes exact functional amounts and lock state without writing.
func (s *Service) PreviewEntry(ctx context.Context, actor auth.Actor, entitySlug string, in PostEntryInput) (EntryPreview, error) {
	if err := actor.Authorize(auth.PermEntryPreview, entitySlug); err != nil {
		return EntryPreview{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return EntryPreview{}, err
	}

	res, valErr := s.resolveEntry(ctx, s.db.SQL, ent, in)
	preview := EntryPreview{
		EntitySlug: ent.Slug,
		EntryDate:  in.EntryDate,
	}
	if res != nil {
		preview.EntryDate = res.entryDate.String()
		preview.Lines = res.lines
		preview.Balanced = len(res.lines) >= 2 && res.totalDebit > 0 && res.totalDebit == res.totalCredit
		preview.TotalDebit, _ = domain.Money{AmountMinor: res.totalDebit, Currency: ent.FunctionalCurrency}.Display()
		preview.TotalCredit, _ = domain.Money{AmountMinor: res.totalCredit, Currency: ent.FunctionalCurrency}.Display()

		locked, lErr := s.isDateLocked(ctx, s.db.SQL, ent.ID, res.entryDate.String(), in.IsAdjusting)
		if lErr != nil {
			return EntryPreview{}, lErr
		}
		preview.PeriodLocked = locked
		if locked {
			preview.ValidationErrors = append(preview.ValidationErrors, fmt.Sprintf("entry_date %s falls inside a locked period", res.entryDate))
		}
	}
	if valErr != nil {
		preview.ValidationErrors = append(preview.ValidationErrors, valErr.Error())
	}
	return preview, nil
}

// refuseReversalLink keeps ReversesEntryID internal to ReverseEntry and FX revaluation.
func refuseReversalLink(in PostEntryInput) error {
	if in.ReversesEntryID == nil {
		return nil
	}
	return errfmt.New(errfmt.ExitUsage, "reversal_link_not_allowed", "reverses_entry_id is not allowed when posting or proposing an entry. Nothing was written.", "To reverse an entry, run `books entry reverse <id>`. For any other entry, remove reverses_entry_id and retry.", nil)
}

// PostEntry validates and atomically posts a balanced double-entry journal entry.
func (s *Service) PostEntry(ctx context.Context, actor auth.Actor, entitySlug string, in PostEntryInput) (JournalEntry, error) {
	perm := auth.PermEntryPost
	if in.IsAdjusting {
		perm = auth.PermEntryPostAdjusting
	}
	if err := actor.Authorize(perm, entitySlug); err != nil {
		return JournalEntry{}, err
	}
	if err := refuseReversalLink(in); err != nil {
		return JournalEntry{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return JournalEntry{}, err
	}

	// Idempotency replay check before creating new state.
	idemKey := strings.TrimSpace(in.IdempotencyKey)
	reqHash := hashJSON(in)
	if idemKey != "" {
		if existing, found, err := s.checkIdempotency(ctx, ent.ID, ent.Slug, idemKey, reqHash); err != nil {
			return JournalEntry{}, err
		} else if found {
			return existing, nil
		}
	}

	var posted JournalEntry
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var postErr error
		posted, postErr = s.postEntryTx(ctx, tx, actor, ent, in, reqHash, nil)
		return postErr
	})
	if err != nil {
		return JournalEntry{}, err
	}
	return posted, nil
}

// ProposeEntry validates a balanced journal entry and stores it as a pending proposal
// requiring approval from a different actor (no self-approval).
func (s *Service) ProposeEntry(ctx context.Context, actor auth.Actor, entitySlug string, in PostEntryInput) (Proposal, error) {
	if err := actor.Authorize(auth.PermEntryPropose, entitySlug); err != nil {
		return Proposal{}, err
	}
	if err := refuseReversalLink(in); err != nil {
		return Proposal{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Proposal{}, err
	}
	if _, err := s.resolveEntry(ctx, s.db.SQL, ent, in); err != nil {
		return Proposal{}, err
	}
	payloadBytes, err := json.Marshal(in)
	if err != nil {
		return Proposal{}, fmt.Errorf("marshal proposal payload: %w", err)
	}
	prop := Proposal{
		ID:           domain.NewID().String(),
		EntityID:     ent.ID,
		EntitySlug:   ent.Slug,
		Kind:         "journal_entry",
		Status:       "pending",
		Payload:      in,
		ProposerID:   actor.ID,
		ProposerRole: string(actor.Role),
		ProposedAt:   time.Now().UTC().Format(time.RFC3339),
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO proposals (id, entity_id, kind, status, payload_json, proposer_id, proposer_role, proposed_at)
			VALUES (?, ?, ?, 'pending', ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, q, prop.ID, ent.ID, prop.Kind, string(payloadBytes), prop.ProposerID, prop.ProposerRole, prop.ProposedAt); err != nil {
			return mapDBErr(fmt.Errorf("insert proposal: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "proposal.create", "proposal", prop.ID, nil, prop)
		return err
	})
	if err != nil {
		return Proposal{}, err
	}
	return prop, nil
}

// ListProposals lists pending or all proposals for an entity.
func (s *Service) ListProposals(ctx context.Context, actor auth.Actor, entitySlug, statusFilter string) ([]Proposal, error) {
	if err := actor.Authorize(auth.PermProposalRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	query := `SELECT id, entity_id, kind, status, payload_json, proposer_id, proposer_role, proposed_at, reviewer_id, reviewer_role, review_note, resolved_at, posted_entry_id
		FROM proposals WHERE entity_id = ?`
	args := []any{ent.ID}
	if statusFilter != "" {
		query += ` AND status = ?`
		args = append(args, statusFilter)
	}
	query += ` ORDER BY proposed_at DESC`

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list proposals: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Proposal, 0)
	for rows.Next() {
		p, err := scanProposal(rows, ent.Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate proposals: %w", err)
	}
	actorIDs := make([]string, 0, len(out)*2)
	for _, p := range out {
		actorIDs = append(actorIDs, p.ProposerID)
		if p.ReviewerID != nil {
			actorIDs = append(actorIDs, *p.ReviewerID)
		}
	}
	labels := s.resolveActorLabelMap(ctx, actorIDs)
	for i := range out {
		if lbl, ok := labels[out[i].ProposerID]; ok {
			out[i].ProposerLabel = lbl
		}
		if out[i].ReviewerID != nil {
			if lbl, ok := labels[*out[i].ReviewerID]; ok {
				v := lbl
				out[i].ReviewerLabel = &v
			}
		}
	}
	return out, nil
}

// ApproveProposal enforces strict no-self-approval and atomically posts the proposed entry.
func (s *Service) ApproveProposal(ctx context.Context, actor auth.Actor, entitySlug, proposalID, note string) (Proposal, JournalEntry, error) {
	if err := actor.Authorize(auth.PermProposalReview, entitySlug); err != nil {
		return Proposal{}, JournalEntry{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Proposal{}, JournalEntry{}, err
	}

	var (
		updatedProp Proposal
		postedEntry JournalEntry
	)
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`SELECT id, entity_id, kind, status, payload_json, proposer_id, proposer_role, proposed_at, reviewer_id, reviewer_role, review_note, resolved_at, posted_entry_id
			FROM proposals WHERE id = ? AND entity_id = ?`)
		prop, scanErr := scanProposal(tx.QueryRowContext(ctx, q, proposalID, ent.ID), ent.Slug)
		if errors.Is(scanErr, sql.ErrNoRows) {
			return errfmt.New(errfmt.ExitNotFound, "proposal_not_found", fmt.Sprintf("proposal %q not found", proposalID), "", scanErr)
		}
		if scanErr != nil {
			return fmt.Errorf("lookup proposal: %w", scanErr)
		}
		if prop.Status != "pending" {
			return errfmt.New(errfmt.ExitInvariantViolation, "proposal_already_resolved", fmt.Sprintf("proposal %q is already %s", proposalID, prop.Status), "", nil)
		}
		// Strict no-self-approval invariant.
		if prop.ProposerID == actor.ID {
			return errfmt.New(
				errfmt.ExitForbidden,
				"self_approval_forbidden",
				"proposer cannot approve their own proposal",
				"Have a different authorized reviewer approve this proposal.",
				nil,
			)
		}
		if prop.Payload.ReversesEntryID != nil {
			return errfmt.New(
				errfmt.ExitUsage,
				"reversal_link_not_allowed",
				"this proposal carries a reversal link (reverses_entry_id), so it can't be approved. It is still pending: reject it, then reverse the original entry.",
				"Run `books proposal reject <proposal-id>`, then `books entry reverse <entry-id>`.",
				nil,
			)
		}

		approvedBy := actor.ID
		entry, postErr := s.postEntryTx(ctx, tx, actor, ent, prop.Payload, hashJSON(prop.Payload), &approvedBy)
		if postErr != nil {
			return postErr
		}
		postedEntry = entry

		now := time.Now().UTC().Format(time.RFC3339)
		reviewerRole := string(actor.Role)
		var reviewNote *string
		if strings.TrimSpace(note) != "" {
			v := strings.TrimSpace(note)
			reviewNote = &v
		}
		upd := s.db.Rebind(`UPDATE proposals SET status = 'approved', reviewer_id = ?, reviewer_role = ?, review_note = ?, resolved_at = ?, posted_entry_id = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, upd, actor.ID, reviewerRole, reviewNote, now, entry.ID, prop.ID); err != nil {
			return fmt.Errorf("update proposal approved: %w", err)
		}

		updatedProp = prop
		updatedProp.Status = "approved"
		updatedProp.ReviewerID = &approvedBy
		updatedProp.ReviewerRole = &reviewerRole
		updatedProp.ReviewNote = reviewNote
		updatedProp.ResolvedAt = &now
		updatedProp.PostedEntryID = &entry.ID

		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "proposal.approve", "proposal", prop.ID, prop, updatedProp)
		return err
	})
	if err != nil {
		return Proposal{}, JournalEntry{}, err
	}
	return updatedProp, postedEntry, nil
}

// RejectProposal marks a pending proposal rejected with an audited review note.
func (s *Service) RejectProposal(ctx context.Context, actor auth.Actor, entitySlug, proposalID, note string) (Proposal, error) {
	if err := actor.Authorize(auth.PermProposalReview, entitySlug); err != nil {
		return Proposal{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Proposal{}, err
	}
	var updated Proposal
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`SELECT id, entity_id, kind, status, payload_json, proposer_id, proposer_role, proposed_at, reviewer_id, reviewer_role, review_note, resolved_at, posted_entry_id
			FROM proposals WHERE id = ? AND entity_id = ?`)
		prop, scanErr := scanProposal(tx.QueryRowContext(ctx, q, proposalID, ent.ID), ent.Slug)
		if errors.Is(scanErr, sql.ErrNoRows) {
			return errfmt.New(errfmt.ExitNotFound, "proposal_not_found", fmt.Sprintf("proposal %q not found", proposalID), "", scanErr)
		}
		if scanErr != nil {
			return fmt.Errorf("lookup proposal: %w", scanErr)
		}
		if prop.Status != "pending" {
			return errfmt.New(errfmt.ExitInvariantViolation, "proposal_already_resolved", fmt.Sprintf("proposal %q is already %s", proposalID, prop.Status), "", nil)
		}
		now := time.Now().UTC().Format(time.RFC3339)
		reviewerID := actor.ID
		reviewerRole := string(actor.Role)
		var reviewNote *string
		if strings.TrimSpace(note) != "" {
			v := strings.TrimSpace(note)
			reviewNote = &v
		}
		upd := s.db.Rebind(`UPDATE proposals SET status = 'rejected', reviewer_id = ?, reviewer_role = ?, review_note = ?, resolved_at = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, upd, reviewerID, reviewerRole, reviewNote, now, prop.ID); err != nil {
			return fmt.Errorf("update proposal rejected: %w", err)
		}
		updated = prop
		updated.Status = "rejected"
		updated.ReviewerID = &reviewerID
		updated.ReviewerRole = &reviewerRole
		updated.ReviewNote = reviewNote
		updated.ResolvedAt = &now

		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "proposal.reject", "proposal", prop.ID, prop, updated)
		return err
	})
	if err != nil {
		return Proposal{}, err
	}
	return updated, nil
}

// ReverseEntry creates a new immutable reversing journal entry with flipped debit/credit legs.
func (s *Service) ReverseEntry(ctx context.Context, actor auth.Actor, entitySlug, entryID, reverseDate, reason string) (JournalEntry, error) {
	if err := actor.Authorize(auth.PermEntryReverse, entitySlug); err != nil {
		return JournalEntry{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return JournalEntry{}, err
	}
	orig, err := s.getEntryByID(ctx, s.db.SQL, ent, entryID)
	if err != nil {
		return JournalEntry{}, err
	}
	if orig.Status != domain.EntryStatusPosted {
		return JournalEntry{}, errfmt.New(errfmt.ExitInvariantViolation, "not_posted", "only posted entries can be reversed", "", nil)
	}

	// Answer a repeat early. The unique index decides between concurrent reversals.
	reversed, err := s.hasReversal(ctx, ent.ID, orig.ID)
	if err != nil {
		return JournalEntry{}, err
	}
	if reversed {
		return JournalEntry{}, alreadyReversed(orig.ID, nil)
	}

	in := ReversalInput(orig, reverseDate, reason)

	var reversal JournalEntry
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if s.db.Dialect == store.DialectSQLite {
			// Write first so SQLite waits for a concurrent reversal instead of failing to upgrade a read snapshot.
			if _, err := tx.ExecContext(ctx, `UPDATE journal_entries SET id = id WHERE FALSE`); err != nil {
				return fmt.Errorf("lock ledger for reversal: %w", err)
			}
		}
		var postErr error
		reversal, postErr = s.postEntryTx(ctx, tx, actor, ent, in, hashJSON(in), nil)
		if postErr != nil {
			return postErr
		}
		// Return any linked staged bank feed rows back to unmatched so the user can recategorize and repost.
		now := time.Now().UTC().Format(time.RFC3339)
		reopenQ := s.db.Rebind(`UPDATE staged_transactions
			SET status = 'unmatched', matched_entry_id = NULL, updated_at = ?
			WHERE entity_id = ? AND matched_entry_id = ? AND status IN ('posted', 'matched')`)
		res, updErr := tx.ExecContext(ctx, reopenQ, now, ent.ID, orig.ID)
		if updErr != nil {
			return fmt.Errorf("reopen staged transactions for reversed entry: %w", updErr)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			_, auditErr := s.appendAuditTx(ctx, tx, actor, &ent.ID, "staged.reopen", "journal_entry", orig.ID, nil, map[string]any{
				"reopened_count":    n,
				"reversal_entry_id": reversal.ID,
			})
			if auditErr != nil {
				return auditErr
			}
		}
		return nil
	})
	if isUniqueConflict(err, "idx_journal_entries_reverses_entry_id", "journal_entries.entity_id, journal_entries.reverses_entry_id") {
		return JournalEntry{}, alreadyReversed(orig.ID, err)
	}
	if isUniqueConflict(err, "journal_entries_entity_id_entry_number_key", "journal_entries.entity_id, journal_entries.entry_number") {
		// Any concurrent entry can take the number. Only a committed link in this entity proves a reversal won.
		if reversed, checkErr := s.hasReversal(ctx, ent.ID, orig.ID); checkErr == nil && reversed {
			return JournalEntry{}, alreadyReversed(orig.ID, err)
		}
	}
	if err != nil {
		return JournalEntry{}, err
	}
	return reversal, nil
}

// hasReversal reports whether an entry in the same entity already reverses entryID.
func (s *Service) hasReversal(ctx context.Context, entityID, entryID string) (bool, error) {
	var count int
	if err := s.db.SQL.QueryRowContext(ctx, s.db.Rebind(`SELECT COUNT(*) FROM journal_entries WHERE entity_id = ? AND reverses_entry_id = ?`), entityID, entryID).Scan(&count); err != nil {
		return false, fmt.Errorf("check existing reversal: %w", err)
	}
	return count > 0, nil
}

func alreadyReversed(entryID string, cause error) error {
	return errfmt.New(errfmt.ExitInvariantViolation, "already_reversed", fmt.Sprintf("entry %s has already been reversed", entryID), "", cause)
}

// ReversalInput flips a journal entry's lines for preview or posting.
func ReversalInput(orig JournalEntry, reverseDate, reason string) PostEntryInput {
	dateStr := strings.TrimSpace(reverseDate)
	if dateStr == "" {
		dateStr = orig.EntryDate
	}
	revLines := make([]JournalLineInput, 0, len(orig.Lines))
	for _, ln := range orig.Lines {
		flipped := domain.DirectionCredit
		if ln.Direction == domain.DirectionCredit {
			flipped = domain.DirectionDebit
		}
		amt := ln.Native.AmountMinor
		rate := ln.FXRateNanos
		revLines = append(revLines, JournalLineInput{
			AccountCode: ln.AccountCode,
			Direction:   flipped,
			Currency:    ln.Native.Currency,
			AmountMinor: &amt,
			FXRateNanos: &rate,
			FXRateDate:  ln.FXRateDate,
			FXSource:    ln.FXRateSource,
			Memo:        ln.Memo,
		})
	}
	desc := fmt.Sprintf("Reversal of #%d (%s)", orig.EntryNumber, orig.Description)
	if strings.TrimSpace(reason) != "" {
		desc += " — " + strings.TrimSpace(reason)
	}

	revID := orig.ID
	return PostEntryInput{
		EntryDate:       dateStr,
		EntryKind:       domain.EntryKindReversal,
		Description:     desc,
		ReversesEntryID: &revID,
		Lines:           revLines,
	}
}

// EntryInputs prepares both sides without assigning a pair ID.
func (in IntercompanyInput) EntryInputs() (PostEntryInput, PostEntryInput, error) {
	if in.FromEntity == in.ToEntity {
		return PostEntryInput{}, PostEntryInput{}, errfmt.New(errfmt.ExitUsage, "same_entity", "intercompany posting requires two distinct entities", "", nil)
	}
	from := PostEntryInput{
		EntryDate:   in.EntryDate,
		EntryKind:   domain.EntryKindStandard,
		Description: in.Description,
		Reference:   in.Reference,
		Lines:       in.FromLines,
	}
	to := from
	to.Lines = in.ToLines
	return from, to, nil
}

// PostIntercompany atomically posts paired balanced entries across two entities
// sharing a single intercompany_pair_id for ASC 810 consolidation eliminations.
func (s *Service) PostIntercompany(ctx context.Context, actor auth.Actor, in IntercompanyInput) (IntercompanyResult, error) {
	fromIn, toIn, err := in.EntryInputs()
	if err != nil {
		return IntercompanyResult{}, err
	}
	if err := actor.Authorize(auth.PermEntryPost, in.FromEntity); err != nil {
		return IntercompanyResult{}, err
	}
	if err := actor.Authorize(auth.PermEntryPost, in.ToEntity); err != nil {
		return IntercompanyResult{}, err
	}
	fromEnt, err := s.getEntityBySlug(ctx, s.db.SQL, in.FromEntity)
	if err != nil {
		return IntercompanyResult{}, err
	}
	toEnt, err := s.getEntityBySlug(ctx, s.db.SQL, in.ToEntity)
	if err != nil {
		return IntercompanyResult{}, err
	}

	pairID := domain.NewID().String()
	fromIn.IntercompanyPairID = &pairID
	toIn.IntercompanyPairID = &pairID

	var res IntercompanyResult
	res.IntercompanyPairID = pairID
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		e1, err := s.postEntryTx(ctx, tx, actor, fromEnt, fromIn, hashJSON(fromIn), nil)
		if err != nil {
			return err
		}
		e2, err := s.postEntryTx(ctx, tx, actor, toEnt, toIn, hashJSON(toIn), nil)
		if err != nil {
			return err
		}
		res.FromEntry = e1
		res.ToEntry = e2
		return nil
	})
	if err != nil {
		return IntercompanyResult{}, err
	}
	return res, nil
}

// GetEntry returns one journal entry with all its lines.
func (s *Service) GetEntry(ctx context.Context, actor auth.Actor, entitySlug, entryID string) (JournalEntry, error) {
	if err := actor.Authorize(auth.PermEntryRead, entitySlug); err != nil {
		return JournalEntry{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return JournalEntry{}, err
	}
	return s.getEntryByID(ctx, s.db.SQL, ent, entryID)
}

// EntryListQuery configures filtering and keyset pagination for journal entries.
type EntryListQuery struct {
	FromDate string
	ToDate   string
	Search   string
	Cursor   string
	Limit    int
}

// EntryListPage returns a paginated slice of journal entries plus total matching count.
type EntryListPage struct {
	Entries    []JournalEntry `json:"entries"`
	Total      int            `json:"total"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

// ListEntries returns recent journal entries for an entity ordered newest first.
func (s *Service) ListEntries(ctx context.Context, actor auth.Actor, entitySlug, fromDate, toDate string, limit int) ([]JournalEntry, error) {
	page, err := s.ListEntriesPage(ctx, actor, entitySlug, EntryListQuery{
		FromDate: fromDate,
		ToDate:   toDate,
		Limit:    limit,
	})
	if err != nil {
		return nil, err
	}
	return page.Entries, nil
}

// ListEntriesPage returns filtered, keyset-paginated journal entries and the total matching count.
func (s *Service) ListEntriesPage(ctx context.Context, actor auth.Actor, entitySlug string, q EntryListQuery) (EntryListPage, error) {
	if err := actor.Authorize(auth.PermEntryRead, entitySlug); err != nil {
		return EntryListPage{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return EntryListPage{}, err
	}
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 50
	}

	where := `WHERE entity_id = ?`
	args := []any{ent.ID}
	if strings.TrimSpace(q.FromDate) != "" {
		where += ` AND entry_date >= ?`
		args = append(args, strings.TrimSpace(q.FromDate))
	}
	if strings.TrimSpace(q.ToDate) != "" {
		where += ` AND entry_date <= ?`
		args = append(args, strings.TrimSpace(q.ToDate))
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		like := "%" + strings.ToLower(search) + "%"
		numStr := strings.TrimPrefix(search, "#")
		if num, parseErr := strconv.ParseInt(numStr, 10, 64); parseErr == nil && num > 0 {
			where += ` AND (entry_number = ? OR LOWER(description) LIKE ? OR LOWER(COALESCE(reference, '')) LIKE ? OR LOWER(COALESCE(memo, '')) LIKE ? OR EXISTS (SELECT 1 FROM journal_lines jl JOIN accounts a ON a.id = jl.account_id WHERE jl.journal_entry_id = journal_entries.id AND (LOWER(a.code) LIKE ? OR LOWER(a.name) LIKE ? OR LOWER(COALESCE(jl.memo, '')) LIKE ?)))`
			args = append(args, num, like, like, like, like, like, like)
		} else {
			where += ` AND (LOWER(description) LIKE ? OR LOWER(COALESCE(reference, '')) LIKE ? OR LOWER(COALESCE(memo, '')) LIKE ? OR EXISTS (SELECT 1 FROM journal_lines jl JOIN accounts a ON a.id = jl.account_id WHERE jl.journal_entry_id = journal_entries.id AND (LOWER(a.code) LIKE ? OR LOWER(a.name) LIKE ? OR LOWER(COALESCE(jl.memo, '')) LIKE ?)))`
			args = append(args, like, like, like, like, like, like)
		}
	}

	var total int
	countSQL := `SELECT COUNT(*) FROM journal_entries ` + where
	if err := s.db.SQL.QueryRowContext(ctx, s.db.Rebind(countSQL), args...).Scan(&total); err != nil {
		return EntryListPage{}, fmt.Errorf("count entries: %w", err)
	}

	pageWhere := where
	pageArgs := append([]any(nil), args...)
	if cur := strings.TrimSpace(q.Cursor); cur != "" {
		curDate, curNum, err := decodeEntryCursor(cur)
		if err != nil {
			return EntryListPage{}, errfmt.New(errfmt.ExitUsage, "invalid_cursor", err.Error(), "", err)
		}
		pageWhere += ` AND (entry_date < ? OR (entry_date = ? AND entry_number < ?))`
		pageArgs = append(pageArgs, curDate, curDate, curNum)
	}

	query := `SELECT id, entry_date, entry_number FROM journal_entries ` + pageWhere + ` ORDER BY entry_date DESC, entry_number DESC LIMIT ?`
	pageArgs = append(pageArgs, limit+1)

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(query), pageArgs...)
	if err != nil {
		return EntryListPage{}, fmt.Errorf("list entries: %w", err)
	}
	type rowMeta struct {
		id   string
		date string
		num  int64
	}
	var metas []rowMeta
	for rows.Next() {
		var m rowMeta
		if err := rows.Scan(&m.id, &m.date, &m.num); err != nil {
			_ = rows.Close()
			return EntryListPage{}, fmt.Errorf("scan entry id: %w", err)
		}
		metas = append(metas, m)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return EntryListPage{}, fmt.Errorf("iterate entries: %w", err)
	}
	_ = rows.Close()

	var nextCursor string
	if len(metas) > limit {
		metas = metas[:limit]
		last := metas[len(metas)-1]
		nextCursor = encodeEntryCursor(last.date, last.num)
	}

	out := make([]JournalEntry, 0, len(metas))
	for _, m := range metas {
		e, err := s.getEntryByID(ctx, s.db.SQL, ent, m.id)
		if err != nil {
			return EntryListPage{}, err
		}
		out = append(out, e)
	}
	return EntryListPage{
		Entries:    out,
		Total:      total,
		NextCursor: nextCursor,
	}, nil
}

func encodeEntryCursor(entryDate string, entryNum int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%d", entryDate, entryNum)))
}

func decodeEntryCursor(cursor string) (string, int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", 0, fmt.Errorf("malformed cursor")
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return "", 0, fmt.Errorf("malformed cursor")
	}
	num, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", 0, fmt.Errorf("malformed cursor")
	}
	return parts[0], num, nil
}

func (s *Service) postEntryTx(
	ctx context.Context,
	tx *sql.Tx,
	actor auth.Actor,
	ent Entity,
	in PostEntryInput,
	reqHash string,
	approvedBy *string,
) (JournalEntry, error) {
	resolved, err := s.resolveEntry(ctx, tx, ent, in)
	if err != nil {
		return JournalEntry{}, err
	}

	var nextNum int64
	if err := tx.QueryRowContext(ctx, s.db.Rebind(`SELECT COALESCE(MAX(entry_number), 0) + 1 FROM journal_entries WHERE entity_id = ?`), ent.ID).Scan(&nextNum); err != nil {
		return JournalEntry{}, fmt.Errorf("allocate entry number: %w", err)
	}

	jeID := domain.NewID().String()
	now := time.Now().UTC().Format(time.RFC3339)

	var refPtr, memoPtr, idemPtr *string
	if v := strings.TrimSpace(in.Reference); v != "" {
		refPtr = &v
	}
	if v := strings.TrimSpace(in.Memo); v != "" {
		memoPtr = &v
	}
	if v := strings.TrimSpace(in.IdempotencyKey); v != "" {
		idemPtr = &v
	}

	// Step 1: Insert draft header.
	insHeader := s.db.Rebind(`INSERT INTO journal_entries
		(id, entity_id, entry_number, entry_date, status, entry_kind, is_adjusting, description, reference, memo, reverses_entry_id, intercompany_pair_id, idempotency_key, posted_by, approved_by, created_at)
		VALUES (?, ?, ?, ?, 'draft', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := tx.ExecContext(ctx, insHeader,
		jeID, ent.ID, nextNum, resolved.entryDate.String(), string(resolved.entryKind),
		boolInt(resolved.isAdjusting), resolved.description, refPtr, memoPtr,
		in.ReversesEntryID, in.IntercompanyPairID, idemPtr, actor.ID, approvedBy, now,
	); err != nil {
		return JournalEntry{}, mapDBErr(fmt.Errorf("insert draft journal entry: %w", err))
	}

	// Step 2: Insert all lines and dimension bindings.
	insLine := s.db.Rebind(`INSERT INTO journal_lines
		(id, entity_id, journal_entry_id, line_no, account_id, direction, currency, amount_minor, fx_rate_nanos, fx_rate_date, fx_rate_source, functional_amount_minor, memo)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	insDim := s.db.Rebind(`INSERT INTO journal_line_dimensions (journal_line_id, dimension_value_id) VALUES (?, ?)`)
	for i := range resolved.lines {
		ln := &resolved.lines[i]
		ln.ID = domain.NewID().String()
		var lineMemo *string
		if ln.Memo != "" {
			v := ln.Memo
			lineMemo = &v
		}
		if _, err := tx.ExecContext(ctx, insLine,
			ln.ID, ent.ID, jeID, ln.LineNo, ln.AccountID, string(ln.Direction),
			string(ln.Native.Currency), ln.Native.AmountMinor, ln.FXRateNanos,
			ln.FXRateDate, ln.FXRateSource, ln.Functional.AmountMinor, lineMemo,
		); err != nil {
			return JournalEntry{}, mapDBErr(fmt.Errorf("insert journal line %d: %w", ln.LineNo, err))
		}
		for _, dvID := range ln.DimensionValueIDs {
			if _, err := tx.ExecContext(ctx, insDim, ln.ID, dvID); err != nil {
				return JournalEntry{}, mapDBErr(fmt.Errorf("attach dimension to line %d: %w", ln.LineNo, err))
			}
		}
	}

	// Step 3: Transition status -> 'posted' (fires DB balance + period-lock triggers!).
	updPost := s.db.Rebind(`UPDATE journal_entries SET status = 'posted', posted_at = ? WHERE id = ?`)
	if _, err := tx.ExecContext(ctx, updPost, now, jeID); err != nil {
		return JournalEntry{}, mapDBErr(fmt.Errorf("post journal entry: %w", err))
	}

	// Step 4: Persist idempotency key if supplied.
	if idemPtr != nil {
		insIdem := s.db.Rebind(`INSERT INTO idempotency_keys (entity_id, idem_key, request_hash, resource_type, resource_id, created_at) VALUES (?, ?, ?, 'journal_entry', ?, ?)`)
		if _, err := tx.ExecContext(ctx, insIdem, ent.ID, *idemPtr, reqHash, jeID, now); err != nil {
			return JournalEntry{}, mapDBErr(fmt.Errorf("record idempotency key: %w", err))
		}
	}

	totDr, _ := domain.Money{AmountMinor: resolved.totalDebit, Currency: ent.FunctionalCurrency}.Display()
	totCr, _ := domain.Money{AmountMinor: resolved.totalCredit, Currency: ent.FunctionalCurrency}.Display()
	postedBy := actor.ID
	postedAt := now

	entry := JournalEntry{
		ID:                 jeID,
		EntityID:           ent.ID,
		EntitySlug:         ent.Slug,
		EntryNumber:        nextNum,
		EntryDate:          resolved.entryDate.String(),
		Status:             domain.EntryStatusPosted,
		EntryKind:          resolved.entryKind,
		IsAdjusting:        resolved.isAdjusting,
		Description:        resolved.description,
		Reference:          refPtr,
		Memo:               memoPtr,
		ReversesEntryID:    in.ReversesEntryID,
		IntercompanyPairID: in.IntercompanyPairID,
		IdempotencyKey:     idemPtr,
		PostedBy:           &postedBy,
		ApprovedBy:         approvedBy,
		PostedAt:           &postedAt,
		CreatedAt:          now,
		TotalDebit:         totDr,
		TotalCredit:        totCr,
		Lines:              resolved.lines,
	}

	if _, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "entry.post", "journal_entry", jeID, nil, entry); err != nil {
		return JournalEntry{}, err
	}
	return entry, nil
}

func (s *Service) resolveEntry(ctx context.Context, q queryRower, ent Entity, in PostEntryInput) (*resolvedEntry, error) {
	entryDate, err := domain.ParseDate(in.EntryDate)
	if err != nil {
		return nil, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "Use YYYY-MM-DD.", err)
	}
	desc := strings.TrimSpace(in.Description)
	if desc == "" {
		return nil, errfmt.New(errfmt.ExitUsage, "invalid_description", "description is required", "", nil)
	}
	if len(in.Lines) < 2 {
		return nil, errfmt.New(errfmt.ExitInvariantViolation, "too_few_lines", "a double-entry transaction requires at least 2 lines", "", nil)
	}
	kind := in.EntryKind
	if kind == "" {
		if in.IsAdjusting {
			kind = domain.EntryKindAdjusting
		} else {
			kind = domain.EntryKindStandard
		}
	}

	res := &resolvedEntry{
		entity:      ent,
		entryDate:   entryDate,
		entryKind:   kind,
		isAdjusting: in.IsAdjusting,
		description: desc,
		lines:       make([]JournalLine, 0, len(in.Lines)),
	}

	currenciesSeen := map[domain.Currency]struct{}{}
	var natDebit, natCredit int64

	for i, li := range in.Lines {
		acct, err := s.getAccountByCode(ctx, q, ent.ID, strings.TrimSpace(li.AccountCode))
		if err != nil {
			return res, err
		}
		if !acct.IsActive {
			return res, errfmt.New(errfmt.ExitInvariantViolation, "account_archived", fmt.Sprintf("account %q is archived", acct.Code), "", nil)
		}
		if !li.Direction.Valid() {
			return res, errfmt.New(errfmt.ExitUsage, "invalid_direction", fmt.Sprintf("line %d direction must be debit or credit", i+1), "", nil)
		}
		curr := li.Currency
		if curr == "" {
			curr = ent.FunctionalCurrency
		}
		curr, err = domain.ParseCurrency(string(curr))
		if err != nil {
			return res, errfmt.New(errfmt.ExitUsage, "invalid_currency", err.Error(), "", err)
		}

		var nativeMoney domain.Money
		switch {
		case li.AmountMinor != nil:
			nativeMoney, err = domain.NewMoney(*li.AmountMinor, curr)
		case strings.TrimSpace(li.Amount) != "":
			nativeMoney, err = domain.ParseMoney(li.Amount, curr)
		default:
			return res, errfmt.New(errfmt.ExitUsage, "missing_amount", fmt.Sprintf("line %d requires amount or amount_minor", i+1), "", nil)
		}
		if err != nil {
			return res, errfmt.New(errfmt.ExitUsage, "invalid_amount", err.Error(), "", err)
		}
		if nativeMoney.AmountMinor <= 0 {
			return res, errfmt.New(errfmt.ExitInvariantViolation, "non_positive_amount", fmt.Sprintf("line %d amount must be strictly positive", i+1), "", nil)
		}

		fxDate := entryDate
		if strings.TrimSpace(li.FXRateDate) != "" {
			fxDate, err = domain.ParseDate(li.FXRateDate)
			if err != nil {
				return res, errfmt.New(errfmt.ExitUsage, "invalid_fx_date", err.Error(), "", err)
			}
		}

		var fx domain.FXRate
		switch {
		case curr == ent.FunctionalCurrency && li.FXRate == "" && li.FXRateNanos == nil:
			fx, err = domain.IdentityFXRate(curr, fxDate)
		case li.FXRateNanos != nil:
			src := li.FXSource
			if src == "" {
				src = "manual"
			}
			fx = domain.FXRate{
				Base:      curr,
				Quote:     ent.FunctionalCurrency,
				RateNanos: *li.FXRateNanos,
				Date:      fxDate,
				Source:    src,
			}
		case strings.TrimSpace(li.FXRate) != "":
			src := li.FXSource
			if src == "" {
				src = "manual"
			}
			fx, err = domain.ParseFXRate(curr, ent.FunctionalCurrency, li.FXRate, fxDate, src)
		default:
			return res, errfmt.New(
				errfmt.ExitInvariantViolation,
				"missing_fx_rate",
				fmt.Sprintf("line %d uses foreign currency %s (entity functional currency is %s) without an explicit fx_rate", i+1, curr, ent.FunctionalCurrency),
				"Provide fx_rate or fx_rate_nanos to prevent rate=1.0 FX distortion.",
				nil,
			)
		}
		if err != nil {
			return res, errfmt.New(errfmt.ExitUsage, "invalid_fx_rate", err.Error(), "", err)
		}

		funcMoney, err := fx.Convert(nativeMoney)
		if err != nil {
			return res, errfmt.New(errfmt.ExitInvariantViolation, "fx_convert_failed", err.Error(), "", err)
		}
		if funcMoney.AmountMinor <= 0 {
			return res, errfmt.New(errfmt.ExitInvariantViolation, "zero_functional_amount", fmt.Sprintf("line %d functional amount rounded to zero", i+1), "", nil)
		}

		// Resolve any dimension tags (slug -> code) to dimension_value IDs.
		var dimIDs []string
		for dimSlug, valCode := range li.Dimensions {
			var dvID string
			dq := s.db.Rebind(`SELECT dv.id FROM dimension_values dv
				JOIN dimensions d ON d.id = dv.dimension_id
				WHERE d.entity_id = ? AND d.slug = ? AND dv.code = ? AND dv.is_active = 1`)
			if err := q.QueryRowContext(ctx, dq, ent.ID, dimSlug, valCode).Scan(&dvID); err != nil {
				return res, errfmt.New(errfmt.ExitNotFound, "dimension_value_not_found", fmt.Sprintf("dimension %s=%s not found", dimSlug, valCode), "", err)
			}
			dimIDs = append(dimIDs, dvID)
		}

		natDisp, _ := nativeMoney.Display()
		funcDisp, _ := funcMoney.Display()
		res.lines = append(res.lines, JournalLine{
			LineNo:            i + 1,
			AccountID:         acct.ID,
			AccountCode:       acct.Code,
			AccountName:       acct.Name,
			Direction:         li.Direction,
			Native:            natDisp,
			FXRateNanos:       fx.RateNanos,
			FXRate:            fx.FormatDecimal(),
			FXRateDate:        fx.Date.String(),
			FXRateSource:      fx.Source,
			Functional:        funcDisp,
			Memo:              strings.TrimSpace(li.Memo),
			DimensionValueIDs: dimIDs,
		})

		currenciesSeen[curr] = struct{}{}
		if li.Direction == domain.DirectionDebit {
			res.totalDebit += funcMoney.AmountMinor
			natDebit += nativeMoney.AmountMinor
		} else {
			res.totalCredit += funcMoney.AmountMinor
			natCredit += nativeMoney.AmountMinor
		}
	}

	if res.totalDebit <= 0 || res.totalDebit != res.totalCredit {
		drDisp, _ := domain.Money{AmountMinor: res.totalDebit, Currency: ent.FunctionalCurrency}.FormatDecimal()
		crDisp, _ := domain.Money{AmountMinor: res.totalCredit, Currency: ent.FunctionalCurrency}.FormatDecimal()
		return res, errfmt.New(
			errfmt.ExitInvariantViolation,
			"unbalanced_entry",
			fmt.Sprintf("debits (%s %s) != credits (%s %s)", drDisp, ent.FunctionalCurrency, crDisp, ent.FunctionalCurrency),
			"Ensure total debits strictly equal total credits before posting.",
			nil,
		)
	}
	if len(currenciesSeen) == 1 && natDebit != natCredit {
		return res, errfmt.New(
			errfmt.ExitInvariantViolation,
			"unbalanced_native_entry",
			fmt.Sprintf("native debits (%d) != native credits (%d)", natDebit, natCredit),
			"",
			nil,
		)
	}
	return res, nil
}

func (s *Service) checkIdempotency(ctx context.Context, entityID, entitySlug, key, reqHash string) (JournalEntry, bool, error) {
	var storedHash, resID string
	q := s.db.Rebind(`SELECT request_hash, resource_id FROM idempotency_keys WHERE entity_id = ? AND idem_key = ?`)
	err := s.db.SQL.QueryRowContext(ctx, q, entityID, key).Scan(&storedHash, &resID)
	if errors.Is(err, sql.ErrNoRows) {
		return JournalEntry{}, false, nil
	}
	if err != nil {
		return JournalEntry{}, false, fmt.Errorf("check idempotency: %w", err)
	}
	if storedHash != reqHash {
		return JournalEntry{}, false, errfmt.New(
			errfmt.ExitInvariantViolation,
			"idempotency_conflict",
			fmt.Sprintf("idempotency_key %q was previously used with a different payload", key),
			"Reuse the exact original payload when retrying, or mint a new idempotency key for a distinct entry.",
			nil,
		)
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return JournalEntry{}, false, err
	}
	existing, err := s.getEntryByID(ctx, s.db.SQL, ent, resID)
	if err != nil {
		return JournalEntry{}, false, err
	}
	return existing, true, nil
}

func (s *Service) getEntryByID(ctx context.Context, q queryRower, ent Entity, entryID string) (JournalEntry, error) {
	sqlStr := s.db.Rebind(`SELECT id, entity_id, entry_number, entry_date, status, entry_kind, is_adjusting,
		description, reference, memo, reverses_entry_id, intercompany_pair_id, idempotency_key, posted_by, approved_by, posted_at, created_at
		FROM journal_entries WHERE entity_id = ? AND id = ?`)
	var (
		e                                                            JournalEntry
		statusStr, kindStr                                           string
		isAdj                                                        int
		ref, memo, revID, icID, idem, postedBy, approvedBy, postedAt sql.NullString
	)
	err := q.QueryRowContext(ctx, sqlStr, ent.ID, entryID).Scan(
		&e.ID, &e.EntityID, &e.EntryNumber, &e.EntryDate, &statusStr, &kindStr, &isAdj,
		&e.Description, &ref, &memo, &revID, &icID, &idem, &postedBy, &approvedBy, &postedAt, &e.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return JournalEntry{}, errfmt.New(errfmt.ExitNotFound, "entry_not_found", fmt.Sprintf("journal entry %q not found", entryID), "", err)
	}
	if err != nil {
		return JournalEntry{}, fmt.Errorf("lookup entry %q: %w", entryID, err)
	}
	e.EntitySlug = ent.Slug
	e.Status = domain.EntryStatus(statusStr)
	e.EntryKind = domain.EntryKind(kindStr)
	e.IsAdjusting = isAdj == 1
	e.Reference = nullStrPtr(ref)
	e.Memo = nullStrPtr(memo)
	e.ReversesEntryID = nullStrPtr(revID)
	e.IntercompanyPairID = nullStrPtr(icID)
	e.IdempotencyKey = nullStrPtr(idem)
	e.PostedBy = nullStrPtr(postedBy)
	e.ApprovedBy = nullStrPtr(approvedBy)
	e.PostedAt = nullStrPtr(postedAt)

	lineQ := s.db.Rebind(`SELECT jl.id, jl.line_no, jl.account_id, a.code, a.name, jl.direction, jl.currency,
		jl.amount_minor, jl.fx_rate_nanos, jl.fx_rate_date, jl.fx_rate_source, jl.functional_amount_minor,
		jl.memo, jl.reconciliation_id, jl.cleared_at
		FROM journal_lines jl
		JOIN accounts a ON a.id = jl.account_id
		WHERE jl.journal_entry_id = ?
		ORDER BY jl.line_no`)
	rows, err := s.db.SQL.QueryContext(ctx, lineQ, e.ID)
	if err != nil {
		return JournalEntry{}, fmt.Errorf("query journal lines: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var totDr, totCr int64
	for rows.Next() {
		var (
			ln                           JournalLine
			dirStr, currStr              string
			natMinor, fxNanos, funcMinor int64
			lineMemo, reconID, clearedAt sql.NullString
		)
		if err := rows.Scan(
			&ln.ID, &ln.LineNo, &ln.AccountID, &ln.AccountCode, &ln.AccountName, &dirStr, &currStr,
			&natMinor, &fxNanos, &ln.FXRateDate, &ln.FXRateSource, &funcMinor, &lineMemo, &reconID, &clearedAt,
		); err != nil {
			return JournalEntry{}, fmt.Errorf("scan journal line: %w", err)
		}
		ln.Direction = domain.Direction(dirStr)
		ln.Native, _ = domain.Money{AmountMinor: natMinor, Currency: domain.Currency(currStr)}.Display()
		ln.FXRateNanos = fxNanos
		ln.FXRate = domain.FXRate{RateNanos: fxNanos}.FormatDecimal()
		ln.Functional, _ = domain.Money{AmountMinor: funcMinor, Currency: ent.FunctionalCurrency}.Display()
		if lineMemo.Valid {
			ln.Memo = lineMemo.String
		}
		ln.ReconciliationID = nullStrPtr(reconID)
		ln.ClearedAt = nullStrPtr(clearedAt)

		if ln.Direction == domain.DirectionDebit {
			totDr += funcMinor
		} else {
			totCr += funcMinor
		}
		e.Lines = append(e.Lines, ln)
	}
	if err := rows.Err(); err != nil {
		return JournalEntry{}, fmt.Errorf("iterate journal lines: %w", err)
	}

	// Load dimension bindings for all lines in one query.
	dimQ := s.db.Rebind(`SELECT jld.journal_line_id, jld.dimension_value_id
		FROM journal_line_dimensions jld
		JOIN journal_lines jl ON jl.id = jld.journal_line_id
		WHERE jl.journal_entry_id = ?
		ORDER BY jld.dimension_value_id`)
	dimRows, err := s.db.SQL.QueryContext(ctx, dimQ, e.ID)
	if err != nil {
		return JournalEntry{}, fmt.Errorf("query line dimensions: %w", err)
	}
	defer func() { _ = dimRows.Close() }()
	byLine := map[string][]string{}
	for dimRows.Next() {
		var lineID, dvID string
		if err := dimRows.Scan(&lineID, &dvID); err != nil {
			return JournalEntry{}, fmt.Errorf("scan line dimension: %w", err)
		}
		byLine[lineID] = append(byLine[lineID], dvID)
	}
	if err := dimRows.Err(); err != nil {
		return JournalEntry{}, fmt.Errorf("iterate line dimensions: %w", err)
	}
	for i := range e.Lines {
		if dvs, ok := byLine[e.Lines[i].ID]; ok {
			e.Lines[i].DimensionValueIDs = dvs
		}
	}

	e.TotalDebit, _ = domain.Money{AmountMinor: totDr, Currency: ent.FunctionalCurrency}.Display()
	e.TotalCredit, _ = domain.Money{AmountMinor: totCr, Currency: ent.FunctionalCurrency}.Display()
	return e, nil
}

func scanProposal(sc scanner, entitySlug string) (Proposal, error) {
	var (
		p                                             Proposal
		payloadJSON                                   string
		revID, revRole, revNote, resolvedAt, postedID sql.NullString
	)
	if err := sc.Scan(&p.ID, &p.EntityID, &p.Kind, &p.Status, &payloadJSON, &p.ProposerID, &p.ProposerRole, &p.ProposedAt, &revID, &revRole, &revNote, &resolvedAt, &postedID); err != nil {
		return Proposal{}, err
	}
	p.EntitySlug = entitySlug
	if err := json.Unmarshal([]byte(payloadJSON), &p.Payload); err != nil {
		return Proposal{}, fmt.Errorf("decode proposal payload: %w", err)
	}
	p.ReviewerID = nullStrPtr(revID)
	p.ReviewerRole = nullStrPtr(revRole)
	p.ReviewNote = nullStrPtr(revNote)
	p.ResolvedAt = nullStrPtr(resolvedAt)
	p.PostedEntryID = nullStrPtr(postedID)
	return p, nil
}

func nullStrPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

func hashJSON(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
