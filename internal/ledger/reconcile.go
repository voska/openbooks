package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

// Reconciliation proves an account's posted ledger lines match an external bank/card statement to $0.00 variance.
type Reconciliation struct {
	ID                    string              `json:"id"`
	EntityID              string              `json:"entity_id"`
	EntitySlug            string              `json:"entity_slug,omitempty"`
	AccountID             string              `json:"account_id"`
	AccountCode           string              `json:"account_code"`
	StatementStartDate    string              `json:"statement_start_date"`
	StatementEndDate      string              `json:"statement_end_date"`
	StatementOpening      domain.MoneyDisplay `json:"statement_opening"`
	StatementEnding       domain.MoneyDisplay `json:"statement_ending"`
	ClearedBalance        domain.MoneyDisplay `json:"cleared_balance"`
	Variance              domain.MoneyDisplay `json:"variance"`
	Status                string              `json:"status"` // draft | finalized
	StatementAttachmentID *string             `json:"statement_attachment_id,omitempty"`
	FinalizedBy           *string             `json:"finalized_by,omitempty"`
	FinalizedAt           *string             `json:"finalized_at,omitempty"`
	CreatedBy             string              `json:"created_by"`
	CreatedAt             string              `json:"created_at"`
}

// StartReconciliationInput initiates a statement reconciliation session.
type StartReconciliationInput struct {
	AccountCode           string `json:"account_code"`
	StatementStartDate    string `json:"statement_start_date"`
	StatementEndDate      string `json:"statement_end_date"`
	StatementOpening      string `json:"statement_opening"`
	StatementEnding       string `json:"statement_ending"`
	StatementAttachmentID string `json:"statement_attachment_id,omitempty"`
}

// CoverageReport verifies 365-day statement coverage continuity and flags gaps or balance breaks.
type CoverageReport struct {
	EntitySlug         string           `json:"entity_slug"`
	AccountCode        string           `json:"account_code"`
	FromDate           string           `json:"from_date"`
	ToDate             string           `json:"to_date"`
	CoveredCompletely  bool             `json:"covered_completely"`
	Gaps               []string         `json:"gaps,omitempty"`
	UnclearedLineCount int              `json:"uncleared_line_count"`
	Reconciliations    []Reconciliation `json:"reconciliations"`
}

// StartReconciliation creates a draft statement reconciliation for an account.
func (s *Service) StartReconciliation(ctx context.Context, actor auth.Actor, entitySlug string, in StartReconciliationInput) (Reconciliation, error) {
	if err := actor.Authorize(auth.PermReconcileWrite, entitySlug); err != nil {
		return Reconciliation{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Reconciliation{}, err
	}
	acct, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, strings.TrimSpace(in.AccountCode))
	if err != nil {
		return Reconciliation{}, err
	}
	startDate, err := domain.ParseDate(in.StatementStartDate)
	if err != nil {
		return Reconciliation{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}
	endDate, err := domain.ParseDate(in.StatementEndDate)
	if err != nil {
		return Reconciliation{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}
	if endDate < startDate {
		return Reconciliation{}, errfmt.New(errfmt.ExitUsage, "invalid_range", "statement_end_date must be >= statement_start_date", "", nil)
	}
	openMoney, err := domain.ParseMoney(in.StatementOpening, acct.Currency)
	if err != nil {
		return Reconciliation{}, errfmt.New(errfmt.ExitUsage, "invalid_amount", "statement_opening: "+err.Error(), "", err)
	}
	endMoney, err := domain.ParseMoney(in.StatementEnding, acct.Currency)
	if err != nil {
		return Reconciliation{}, errfmt.New(errfmt.ExitUsage, "invalid_amount", "statement_ending: "+err.Error(), "", err)
	}

	openDisp, _ := openMoney.Display()
	endDisp, _ := endMoney.Display()
	varDisp, _ := domain.Money{AmountMinor: endMoney.AmountMinor - openMoney.AmountMinor, Currency: acct.Currency}.Display()

	rec := Reconciliation{
		ID:                    domain.NewID().String(),
		EntityID:              ent.ID,
		EntitySlug:            ent.Slug,
		AccountID:             acct.ID,
		AccountCode:           acct.Code,
		StatementStartDate:    startDate.String(),
		StatementEndDate:      endDate.String(),
		StatementOpening:      openDisp,
		StatementEnding:       endDisp,
		ClearedBalance:        openDisp,
		Variance:              varDisp,
		Status:                "draft",
		StatementAttachmentID: optStrPtr(in.StatementAttachmentID),
		CreatedBy:             actor.ID,
		CreatedAt:             time.Now().UTC().Format(time.RFC3339),
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO reconciliations
			(id, entity_id, account_id, statement_start_date, statement_end_date, statement_opening_minor, statement_ending_minor, cleared_balance_minor, variance_minor, status, statement_attachment_id, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'draft', ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, q,
			rec.ID, ent.ID, acct.ID, rec.StatementStartDate, rec.StatementEndDate,
			openMoney.AmountMinor, endMoney.AmountMinor, openMoney.AmountMinor, endMoney.AmountMinor-openMoney.AmountMinor,
			rec.StatementAttachmentID, rec.CreatedBy, rec.CreatedAt,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert reconciliation: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "reconciliation.start", "reconciliation", rec.ID, nil, rec)
		return err
	})
	if err != nil {
		return Reconciliation{}, err
	}
	return rec, nil
}

// FinalizeReconciliation clears the specified posted journal_line IDs against the reconciliation
// and strictly requires variance_minor == 0 before finalizing.
func (s *Service) FinalizeReconciliation(ctx context.Context, actor auth.Actor, entitySlug, reconID string, lineIDs []string) (Reconciliation, error) {
	if err := actor.Authorize(auth.PermReconcileWrite, entitySlug); err != nil {
		return Reconciliation{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Reconciliation{}, err
	}

	var finalized Reconciliation
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		rec, acct, err := s.getReconciliationTx(ctx, tx, ent, reconID)
		if err != nil {
			return err
		}
		if rec.Status != "draft" {
			return errfmt.New(errfmt.ExitInvariantViolation, "reconciliation_already_finalized", "reconciliation is already finalized", "", nil)
		}

		// Sum signed ledger movement of every line being cleared in this statement period.
		var movement int64
		seen := map[string]bool{}
		for _, lid := range lineIDs {
			if seen[lid] {
				continue
			}
			seen[lid] = true

			var (
				dirStr          string
				amountMinor     int64
				existingReconID sql.NullString
				entryStatus     string
				entryDate       string
			)
			lq := s.db.Rebind(`SELECT jl.direction, jl.amount_minor, jl.reconciliation_id, je.status, je.entry_date
				FROM journal_lines jl
				JOIN journal_entries je ON je.id = jl.journal_entry_id
				WHERE jl.id = ? AND jl.entity_id = ? AND jl.account_id = ?`)
			if err := tx.QueryRowContext(ctx, lq, lid, ent.ID, acct.ID).Scan(&dirStr, &amountMinor, &existingReconID, &entryStatus, &entryDate); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return errfmt.New(errfmt.ExitNotFound, "line_not_found", fmt.Sprintf("journal line %q not found on account %s", lid, acct.Code), "", err)
				}
				return fmt.Errorf("lookup journal line %s: %w", lid, err)
			}
			if entryStatus != string(domain.EntryStatusPosted) {
				return errfmt.New(errfmt.ExitInvariantViolation, "line_not_posted", fmt.Sprintf("journal line %q is not posted", lid), "", nil)
			}
			if existingReconID.Valid && existingReconID.String != "" {
				return errfmt.New(errfmt.ExitInvariantViolation, "line_already_reconciled", fmt.Sprintf("journal line %q is already cleared in reconciliation %s", lid, existingReconID.String), "", nil)
			}
			if entryDate > rec.StatementEndDate {
				return errfmt.New(errfmt.ExitInvariantViolation, "line_after_statement_end", fmt.Sprintf("journal line %q dated %s is after statement_end_date %s", lid, entryDate, rec.StatementEndDate), "", nil)
			}

			// Normal balance sign: for Asset (bank) Debit increases balance; for Liability (credit card) Credit increases balance.
			dir := domain.Direction(dirStr)
			if dir == acct.AccountType.NormalBalance() {
				movement += amountMinor
			} else {
				movement -= amountMinor
			}
		}

		clearedMinor := rec.StatementOpening.AmountMinor + movement
		varianceMinor := rec.StatementEnding.AmountMinor - clearedMinor
		if varianceMinor != 0 {
			varDisp, _ := domain.Money{AmountMinor: varianceMinor, Currency: acct.Currency}.FormatDecimal()
			return errfmt.New(
				errfmt.ExitInvariantViolation,
				"reconciliation_variance_nonzero",
				fmt.Sprintf("cannot finalize reconciliation with non-zero variance (%s %s)", varDisp, acct.Currency),
				"Verify opening balance, cleared transactions, bank fees, or missing statement entries until variance equals 0.00.",
				nil,
			)
		}

		now := time.Now().UTC().Format(time.RFC3339)
		// Mark cleared lines (explicitly allowed by DB immutability triggers!).
		clearQ := s.db.Rebind(`UPDATE journal_lines SET reconciliation_id = ?, cleared_at = ? WHERE id = ?`)
		for lid := range seen {
			if _, err := tx.ExecContext(ctx, clearQ, rec.ID, now, lid); err != nil {
				return mapDBErr(fmt.Errorf("clear journal line %s: %w", lid, err))
			}
		}

		updRec := s.db.Rebind(`UPDATE reconciliations SET cleared_balance_minor = ?, variance_minor = 0, status = 'finalized', finalized_by = ?, finalized_at = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, updRec, clearedMinor, actor.ID, now, rec.ID); err != nil {
			return fmt.Errorf("finalize reconciliation: %w", err)
		}

		finalized = rec
		finalized.ClearedBalance, _ = domain.Money{AmountMinor: clearedMinor, Currency: acct.Currency}.Display()
		finalized.Variance, _ = domain.Money{AmountMinor: 0, Currency: acct.Currency}.Display()
		finalized.Status = "finalized"
		finBy := actor.ID
		finalized.FinalizedBy = &finBy
		finalized.FinalizedAt = &now

		_, err = s.appendAuditTx(ctx, tx, actor, &ent.ID, "reconciliation.finalize", "reconciliation", rec.ID, rec, finalized)
		return err
	})
	if err != nil {
		return Reconciliation{}, err
	}
	return finalized, nil
}

// ListReconciliations lists reconciliations for an entity (optionally filtered by account code).
func (s *Service) ListReconciliations(ctx context.Context, actor auth.Actor, entitySlug, accountCode string) ([]Reconciliation, error) {
	if err := actor.Authorize(auth.PermReportRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}

	q := `SELECT r.id, r.entity_id, r.account_id, a.code, a.currency, r.statement_start_date, r.statement_end_date,
		r.statement_opening_minor, r.statement_ending_minor, r.cleared_balance_minor, r.variance_minor,
		r.status, r.statement_attachment_id, r.finalized_by, r.finalized_at, r.created_by, r.created_at
		FROM reconciliations r
		JOIN accounts a ON a.id = r.account_id
		WHERE r.entity_id = ?`
	args := []any{ent.ID}
	if strings.TrimSpace(accountCode) != "" {
		q += ` AND a.code = ?`
		args = append(args, strings.TrimSpace(accountCode))
	}
	q += ` ORDER BY r.statement_start_date ASC`

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(q), args...)
	if err != nil {
		return nil, fmt.Errorf("list reconciliations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Reconciliation, 0)
	for rows.Next() {
		r, err := scanReconciliation(rows, ent.Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate reconciliations: %w", err)
	}
	return out, nil
}

// AccountCoverage checks statement coverage continuity across [fromDate, toDate] for an account.
func (s *Service) AccountCoverage(ctx context.Context, actor auth.Actor, entitySlug, accountCode, fromDate, toDate string) (CoverageReport, error) {
	if err := actor.Authorize(auth.PermReportRead, entitySlug); err != nil {
		return CoverageReport{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return CoverageReport{}, err
	}
	acct, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, accountCode)
	if err != nil {
		return CoverageReport{}, err
	}
	fromD, err := domain.ParseDate(fromDate)
	if err != nil {
		return CoverageReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}
	toD, err := domain.ParseDate(toDate)
	if err != nil {
		return CoverageReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}

	allRecs, err := s.ListReconciliations(ctx, actor, entitySlug, acct.Code)
	if err != nil {
		return CoverageReport{}, err
	}
	var finalized []Reconciliation
	for _, r := range allRecs {
		if r.Status == "finalized" && r.StatementEndDate >= fromD.String() && r.StatementStartDate <= toD.String() {
			finalized = append(finalized, r)
		}
	}

	var gaps []string
	if len(finalized) == 0 {
		gaps = append(gaps, fmt.Sprintf("no finalized reconciliations covering %s to %s", fromD, toD))
	} else {
		if finalized[0].StatementStartDate > fromD.String() {
			gaps = append(gaps, fmt.Sprintf("uncovered start period: %s to %s", fromD, finalized[0].StatementStartDate))
		}
		for i := 1; i < len(finalized); i++ {
			prev := finalized[i-1]
			cur := finalized[i]
			prevEnd, _ := domain.ParseDate(prev.StatementEndDate)
			expectedStart := prevEnd.AddDays(1).String()
			if cur.StatementStartDate > expectedStart {
				gaps = append(gaps, fmt.Sprintf("date gap between %s and %s", prev.StatementEndDate, cur.StatementStartDate))
			}
			if prev.StatementEnding.AmountMinor != cur.StatementOpening.AmountMinor {
				gaps = append(gaps, fmt.Sprintf("balance discontinuity between %s (%s) and %s (%s)",
					prev.StatementEndDate, prev.StatementEnding.Amount, cur.StatementStartDate, cur.StatementOpening.Amount))
			}
		}
		last := finalized[len(finalized)-1]
		if last.StatementEndDate < toD.String() {
			gaps = append(gaps, fmt.Sprintf("uncovered tail period: %s to %s", last.StatementEndDate, toD))
		}
	}

	var uncleared int
	uq := s.db.Rebind(`SELECT COUNT(*) FROM journal_lines jl
		JOIN journal_entries je ON je.id = jl.journal_entry_id
		WHERE jl.entity_id = ? AND jl.account_id = ? AND je.status = 'posted'
		  AND je.entry_date >= ? AND je.entry_date <= ?
		  AND jl.reconciliation_id IS NULL`)
	_ = s.db.SQL.QueryRowContext(ctx, uq, ent.ID, acct.ID, fromD.String(), toD.String()).Scan(&uncleared)

	return CoverageReport{
		EntitySlug:         ent.Slug,
		AccountCode:        acct.Code,
		FromDate:           fromD.String(),
		ToDate:             toD.String(),
		CoveredCompletely:  len(gaps) == 0,
		Gaps:               gaps,
		UnclearedLineCount: uncleared,
		Reconciliations:    finalized,
	}, nil
}

func (s *Service) getReconciliationTx(ctx context.Context, tx *sql.Tx, ent Entity, reconID string) (Reconciliation, Account, error) {
	q := s.db.Rebind(`SELECT r.id, r.entity_id, r.account_id, a.code, a.currency, r.statement_start_date, r.statement_end_date,
		r.statement_opening_minor, r.statement_ending_minor, r.cleared_balance_minor, r.variance_minor,
		r.status, r.statement_attachment_id, r.finalized_by, r.finalized_at, r.created_by, r.created_at
		FROM reconciliations r
		JOIN accounts a ON a.id = r.account_id
		WHERE r.entity_id = ? AND r.id = ?`)
	rec, err := scanReconciliation(tx.QueryRowContext(ctx, q, ent.ID, reconID), ent.Slug)
	if errors.Is(err, sql.ErrNoRows) {
		return Reconciliation{}, Account{}, errfmt.New(errfmt.ExitNotFound, "reconciliation_not_found", fmt.Sprintf("reconciliation %q not found", reconID), "", err)
	}
	if err != nil {
		return Reconciliation{}, Account{}, fmt.Errorf("lookup reconciliation: %w", err)
	}
	acct, err := s.getAccountByCode(ctx, tx, ent.ID, rec.AccountCode)
	if err != nil {
		return Reconciliation{}, Account{}, err
	}
	return rec, acct, nil
}

func scanReconciliation(sc scanner, entitySlug string) (Reconciliation, error) {
	var (
		r                         Reconciliation
		ccyStr                    string
		openM, endM, clearM, varM int64
		stmtAtt, finBy, finAt     sql.NullString
	)
	if err := sc.Scan(
		&r.ID, &r.EntityID, &r.AccountID, &r.AccountCode, &ccyStr, &r.StatementStartDate, &r.StatementEndDate,
		&openM, &endM, &clearM, &varM, &r.Status, &stmtAtt, &finBy, &finAt, &r.CreatedBy, &r.CreatedAt,
	); err != nil {
		return Reconciliation{}, err
	}
	ccy := domain.Currency(ccyStr)
	r.EntitySlug = entitySlug
	r.StatementOpening, _ = domain.Money{AmountMinor: openM, Currency: ccy}.Display()
	r.StatementEnding, _ = domain.Money{AmountMinor: endM, Currency: ccy}.Display()
	r.ClearedBalance, _ = domain.Money{AmountMinor: clearM, Currency: ccy}.Display()
	r.Variance, _ = domain.Money{AmountMinor: varM, Currency: ccy}.Display()
	r.StatementAttachmentID = nullStrPtr(stmtAtt)
	r.FinalizedBy = nullStrPtr(finBy)
	r.FinalizedAt = nullStrPtr(finAt)
	return r, nil
}
