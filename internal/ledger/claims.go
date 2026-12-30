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

// DeMinimisSafeHarborMinor is $2,500.00 in USD cents (IRS Treas. Reg. §1.263(a)-1(f)).
// Equipment/asset purchases at or above this threshold are flagged for CPA §179 / bonus depreciation review.
const DeMinimisSafeHarborMinor int64 = 250_000

// ExpenseClaim is a first-class owner/employee reimbursement voucher supporting mixed
// foreign currencies, spot FX conversion, IRS substantiation, and settlement clearing.
type ExpenseClaim struct {
	ID                string              `json:"id"`
	EntityID          string              `json:"entity_id"`
	EntitySlug        string              `json:"entity_slug,omitempty"`
	ClaimNumber       int64               `json:"claim_number"`
	Claimant          string              `json:"claimant"`
	Title             string              `json:"title"`
	ClaimDate         string              `json:"claim_date"`
	Status            string              `json:"status"` // draft | submitted | approved | settled
	TotalFunctional   domain.MoneyDisplay `json:"total_functional"`
	SubmittedBy       *string             `json:"submitted_by,omitempty"`
	SubmittedAt       *string             `json:"submitted_at,omitempty"`
	ApprovedBy        *string             `json:"approved_by,omitempty"`
	ApprovedAt        *string             `json:"approved_at,omitempty"`
	AccrualEntryID    *string             `json:"accrual_entry_id,omitempty"`
	SettlementEntryID *string             `json:"settlement_entry_id,omitempty"`
	CreatedBy         string              `json:"created_by"`
	CreatedAt         string              `json:"created_at"`
	Lines             []ExpenseClaimLine  `json:"lines,omitempty"`
}

// ExpenseClaimLine is one substantiated personal-card or cash receipt line on an ExpenseClaim.
type ExpenseClaimLine struct {
	ID              string              `json:"id"`
	ClaimID         string              `json:"claim_id"`
	LineNo          int                 `json:"line_no"`
	ExpenseDate     string              `json:"expense_date"`
	Merchant        string              `json:"merchant"`
	AccountCode     string              `json:"account_code"`
	Native          domain.MoneyDisplay `json:"native"`
	FXRateNanos     int64               `json:"fx_rate_nanos"`
	FXRate          string              `json:"fx_rate"`
	FXRateDate      string              `json:"fx_rate_date"`
	FXRateSource    string              `json:"fx_rate_source"`
	Functional      domain.MoneyDisplay `json:"functional"`
	BusinessPurpose string              `json:"business_purpose"`
	AttendeesOrTrip string              `json:"attendees_or_trip,omitempty"`
	PaymentMethod   string              `json:"payment_method,omitempty"`
	DeMinimisFlag   bool                `json:"de_minimis_flag"`
	AttachmentID    *string             `json:"attachment_id,omitempty"`
}

// CreateClaimInput starts a new draft reimbursement voucher.
type CreateClaimInput struct {
	Claimant  string `json:"claimant"`
	Title     string `json:"title"`
	ClaimDate string `json:"claim_date,omitempty"`
}

// AddClaimLineInput adds one substantiated expense receipt (including foreign currency + spot FX) to a claim.
type AddClaimLineInput struct {
	ExpenseDate     string          `json:"expense_date"`
	Merchant        string          `json:"merchant"`
	AccountCode     string          `json:"account_code"`
	Currency        domain.Currency `json:"currency,omitempty"`
	Amount          string          `json:"amount"`
	FXRate          string          `json:"fx_rate,omitempty"`
	FXRateDate      string          `json:"fx_rate_date,omitempty"`
	FXRateSource    string          `json:"fx_rate_source,omitempty"`
	BusinessPurpose string          `json:"business_purpose"`
	AttendeesOrTrip string          `json:"attendees_or_trip,omitempty"`
	PaymentMethod   string          `json:"payment_method,omitempty"`
	AttachmentID    string          `json:"attachment_id,omitempty"`
}

// CreateExpenseClaim opens a draft reimbursement claim.
func (s *Service) CreateExpenseClaim(ctx context.Context, actor auth.Actor, entitySlug string, in CreateClaimInput) (ExpenseClaim, error) {
	if err := actor.Authorize(auth.PermClaimSubmit, entitySlug); err != nil {
		return ExpenseClaim{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return ExpenseClaim{}, err
	}
	claimant := strings.TrimSpace(in.Claimant)
	title := strings.TrimSpace(in.Title)
	if claimant == "" || title == "" {
		return ExpenseClaim{}, errfmt.New(errfmt.ExitUsage, "invalid_claim", "claimant and title are required", "", nil)
	}
	dateStr := strings.TrimSpace(in.ClaimDate)
	if dateStr == "" {
		dateStr = domain.TodayUTC().String()
	}
	if _, err := domain.ParseDate(dateStr); err != nil {
		return ExpenseClaim{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}

	var claim ExpenseClaim
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var nextNum int64
		if err := tx.QueryRowContext(ctx, s.db.Rebind(`SELECT COALESCE(MAX(claim_number), 0) + 1 FROM expense_claims WHERE entity_id = ?`), ent.ID).Scan(&nextNum); err != nil {
			return fmt.Errorf("allocate claim number: %w", err)
		}
		now := time.Now().UTC().Format(time.RFC3339)
		zeroDisp, _ := domain.Money{AmountMinor: 0, Currency: ent.FunctionalCurrency}.Display()
		claim = ExpenseClaim{
			ID:              domain.NewID().String(),
			EntityID:        ent.ID,
			EntitySlug:      ent.Slug,
			ClaimNumber:     nextNum,
			Claimant:        claimant,
			Title:           title,
			ClaimDate:       dateStr,
			Status:          "draft",
			TotalFunctional: zeroDisp,
			CreatedBy:       actor.ID,
			CreatedAt:       now,
		}
		q := s.db.Rebind(`INSERT INTO expense_claims (id, entity_id, claim_number, claimant, title, claim_date, status, currency, total_functional_minor, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, 'draft', ?, 0, ?, ?)`)
		if _, err := tx.ExecContext(ctx, q, claim.ID, ent.ID, claim.ClaimNumber, claim.Claimant, claim.Title, claim.ClaimDate, string(ent.FunctionalCurrency), claim.CreatedBy, claim.CreatedAt); err != nil {
			return mapDBErr(fmt.Errorf("insert expense claim: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "claim.create", "expense_claim", claim.ID, nil, claim)
		return err
	})
	if err != nil {
		return ExpenseClaim{}, err
	}
	return claim, nil
}

// AddExpenseClaimLine adds a validated receipt line (with spot FX conversion and IRS >=$2,500 de minimis flagging).
func (s *Service) AddExpenseClaimLine(ctx context.Context, actor auth.Actor, entitySlug, claimID string, in AddClaimLineInput) (ExpenseClaimLine, error) {
	if err := actor.Authorize(auth.PermClaimSubmit, entitySlug); err != nil {
		return ExpenseClaimLine{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return ExpenseClaimLine{}, err
	}
	if _, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, strings.TrimSpace(in.AccountCode)); err != nil {
		return ExpenseClaimLine{}, err
	}
	expDate, err := domain.ParseDate(in.ExpenseDate)
	if err != nil {
		return ExpenseClaimLine{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}
	merchant := strings.TrimSpace(in.Merchant)
	purpose := strings.TrimSpace(in.BusinessPurpose)
	if merchant == "" || purpose == "" {
		return ExpenseClaimLine{}, errfmt.New(errfmt.ExitUsage, "substantiation_required", "merchant and business_purpose are required for IRS substantiation", "", nil)
	}

	ccy := in.Currency
	if ccy == "" {
		ccy = ent.FunctionalCurrency
	}
	ccy, err = domain.ParseCurrency(string(ccy))
	if err != nil {
		return ExpenseClaimLine{}, errfmt.New(errfmt.ExitUsage, "invalid_currency", err.Error(), "", err)
	}
	natMoney, err := domain.ParseMoney(in.Amount, ccy)
	if err != nil || natMoney.AmountMinor <= 0 {
		return ExpenseClaimLine{}, errfmt.New(errfmt.ExitUsage, "invalid_amount", "line amount must be a positive decimal", "", err)
	}

	fxDate := expDate
	if strings.TrimSpace(in.FXRateDate) != "" {
		fxDate, err = domain.ParseDate(in.FXRateDate)
		if err != nil {
			return ExpenseClaimLine{}, errfmt.New(errfmt.ExitUsage, "invalid_fx_date", err.Error(), "", err)
		}
	}
	var fx domain.FXRate
	if ccy == ent.FunctionalCurrency && strings.TrimSpace(in.FXRate) == "" {
		fx, err = domain.IdentityFXRate(ccy, fxDate)
	} else if strings.TrimSpace(in.FXRate) != "" {
		src := strings.TrimSpace(in.FXRateSource)
		if src == "" {
			src = "spot"
		}
		fx, err = domain.ParseFXRate(ccy, ent.FunctionalCurrency, in.FXRate, fxDate, src)
	} else {
		return ExpenseClaimLine{}, errfmt.New(errfmt.ExitInvariantViolation, "missing_fx_rate", fmt.Sprintf("foreign currency %s requires explicit spot fx_rate", ccy), "", nil)
	}
	if err != nil {
		return ExpenseClaimLine{}, errfmt.New(errfmt.ExitUsage, "invalid_fx_rate", err.Error(), "", err)
	}
	funcMoney, err := fx.Convert(natMoney)
	if err != nil || funcMoney.AmountMinor <= 0 {
		return ExpenseClaimLine{}, errfmt.New(errfmt.ExitInvariantViolation, "fx_convert_failed", "failed converting claim line to functional currency", "", err)
	}

	// Flag purchases >= $2,500 USD for IRS §179 / bonus depreciation review.
	deMinimis := ent.FunctionalCurrency == "USD" && funcMoney.AmountMinor >= DeMinimisSafeHarborMinor

	var line ExpenseClaimLine
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var status string
		if err := tx.QueryRowContext(ctx, s.db.Rebind(`SELECT status FROM expense_claims WHERE entity_id = ? AND id = ?`), ent.ID, claimID).Scan(&status); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errfmt.New(errfmt.ExitNotFound, "claim_not_found", fmt.Sprintf("expense claim %q not found", claimID), "", err)
			}
			return fmt.Errorf("lookup claim: %w", err)
		}
		if status != "draft" {
			return errfmt.New(errfmt.ExitInvariantViolation, "claim_not_draft", fmt.Sprintf("cannot add lines to %s claim", status), "", nil)
		}
		var nextLine int
		if err := tx.QueryRowContext(ctx, s.db.Rebind(`SELECT COALESCE(MAX(line_no), 0) + 1 FROM expense_claim_lines WHERE claim_id = ?`), claimID).Scan(&nextLine); err != nil {
			return fmt.Errorf("allocate claim line_no: %w", err)
		}

		natDisp, _ := natMoney.Display()
		funcDisp, _ := funcMoney.Display()
		line = ExpenseClaimLine{
			ID:              domain.NewID().String(),
			ClaimID:         claimID,
			LineNo:          nextLine,
			ExpenseDate:     expDate.String(),
			Merchant:        merchant,
			AccountCode:     strings.TrimSpace(in.AccountCode),
			Native:          natDisp,
			FXRateNanos:     fx.RateNanos,
			FXRate:          fx.FormatDecimal(),
			FXRateDate:      fx.Date.String(),
			FXRateSource:    fx.Source,
			Functional:      funcDisp,
			BusinessPurpose: purpose,
			AttendeesOrTrip: strings.TrimSpace(in.AttendeesOrTrip),
			PaymentMethod:   strings.TrimSpace(in.PaymentMethod),
			DeMinimisFlag:   deMinimis,
			AttachmentID:    optStrPtr(in.AttachmentID),
		}

		ins := s.db.Rebind(`INSERT INTO expense_claim_lines
			(id, entity_id, claim_id, line_no, expense_date, merchant, account_code, currency, amount_minor, fx_rate_nanos, fx_rate_date, fx_rate_source, functional_amount_minor, business_purpose, attendees_or_trip, payment_method, de_minimis_flag, attachment_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, ins,
			line.ID, ent.ID, claimID, line.LineNo, line.ExpenseDate, line.Merchant, line.AccountCode,
			string(ccy), natMoney.AmountMinor, fx.RateNanos, fx.Date.String(), fx.Source, funcMoney.AmountMinor,
			line.BusinessPurpose, line.AttendeesOrTrip, line.PaymentMethod, boolInt(line.DeMinimisFlag), line.AttachmentID,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert claim line: %w", err))
		}

		upd := s.db.Rebind(`UPDATE expense_claims SET total_functional_minor = total_functional_minor + ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, upd, funcMoney.AmountMinor, claimID); err != nil {
			return fmt.Errorf("update claim total: %w", err)
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "claim.add_line", "expense_claim", claimID, nil, line)
		return err
	})
	if err != nil {
		return ExpenseClaimLine{}, err
	}
	return line, nil
}

// SubmitExpenseClaim transitions a non-empty draft claim to submitted.
func (s *Service) SubmitExpenseClaim(ctx context.Context, actor auth.Actor, entitySlug, claimID string) (ExpenseClaim, error) {
	if err := actor.Authorize(auth.PermClaimSubmit, entitySlug); err != nil {
		return ExpenseClaim{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return ExpenseClaim{}, err
	}
	claim, err := s.getClaimByID(ctx, ent, claimID)
	if err != nil {
		return ExpenseClaim{}, err
	}
	if claim.Status != "draft" {
		return ExpenseClaim{}, errfmt.New(errfmt.ExitInvariantViolation, "claim_not_draft", fmt.Sprintf("claim is already %s", claim.Status), "", nil)
	}
	if len(claim.Lines) == 0 {
		return ExpenseClaim{}, errfmt.New(errfmt.ExitInvariantViolation, "empty_claim", "cannot submit an expense claim with zero lines", "", nil)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	subBy := actor.ID
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		upd := s.db.Rebind(`UPDATE expense_claims SET status = 'submitted', submitted_by = ?, submitted_at = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, upd, subBy, now, claim.ID); err != nil {
			return fmt.Errorf("submit claim: %w", err)
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "claim.submit", "expense_claim", claim.ID, claim, map[string]string{"status": "submitted"})
		return err
	})
	if err != nil {
		return ExpenseClaim{}, err
	}
	claim.Status = "submitted"
	claim.SubmittedBy = &subBy
	claim.SubmittedAt = &now
	return claim, nil
}

// ApproveExpenseClaim approves a submitted claim and atomically posts its accrual journal entry:
// DR Expense account(s) (preserving native currency & spot FX) / CR Reimbursements Payable (default 2200).
func (s *Service) ApproveExpenseClaim(ctx context.Context, actor auth.Actor, entitySlug, claimID, payableAccountCode string) (ExpenseClaim, JournalEntry, error) {
	if err := actor.Authorize(auth.PermClaimApprove, entitySlug); err != nil {
		return ExpenseClaim{}, JournalEntry{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return ExpenseClaim{}, JournalEntry{}, err
	}
	claim, err := s.getClaimByID(ctx, ent, claimID)
	if err != nil {
		return ExpenseClaim{}, JournalEntry{}, err
	}
	if claim.Status != "submitted" {
		return ExpenseClaim{}, JournalEntry{}, errfmt.New(errfmt.ExitInvariantViolation, "claim_not_submitted", fmt.Sprintf("claim must be submitted before approval (status=%s)", claim.Status), "", nil)
	}
	if strings.TrimSpace(payableAccountCode) == "" {
		payableAccountCode = "2200"
	}

	jeLines := make([]JournalLineInput, 0, len(claim.Lines)+1)
	for _, ln := range claim.Lines {
		amt := ln.Native.AmountMinor
		rate := ln.FXRateNanos
		memo := fmt.Sprintf("%s — %s", ln.Merchant, ln.BusinessPurpose)
		if ln.AttendeesOrTrip != "" {
			memo += " (" + ln.AttendeesOrTrip + ")"
		}
		jeLines = append(jeLines, JournalLineInput{
			AccountCode: ln.AccountCode,
			Direction:   domain.DirectionDebit,
			Currency:    ln.Native.Currency,
			AmountMinor: &amt,
			FXRateNanos: &rate,
			FXRateDate:  ln.FXRateDate,
			FXSource:    ln.FXRateSource,
			Memo:        memo,
		})
	}
	totalFunc := claim.TotalFunctional.AmountMinor
	jeLines = append(jeLines, JournalLineInput{
		AccountCode: payableAccountCode,
		Direction:   domain.DirectionCredit,
		Currency:    ent.FunctionalCurrency,
		AmountMinor: &totalFunc,
		Memo:        fmt.Sprintf("Reimbursement payable to %s", claim.Claimant),
	})

	postIn := PostEntryInput{
		EntryDate:      claim.ClaimDate,
		EntryKind:      domain.EntryKindReimbursement,
		Description:    fmt.Sprintf("Expense Claim #%d — %s (%s)", claim.ClaimNumber, claim.Title, claim.Claimant),
		Reference:      fmt.Sprintf("CLAIM-%d", claim.ClaimNumber),
		IdempotencyKey: "claim-approve:" + claim.ID,
		Lines:          jeLines,
	}

	var entry JournalEntry
	now := time.Now().UTC().Format(time.RFC3339)
	appBy := actor.ID

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var postErr error
		entry, postErr = s.postEntryTx(ctx, tx, actor, ent, postIn, hashJSON(postIn), &appBy)
		if postErr != nil {
			return postErr
		}
		upd := s.db.Rebind(`UPDATE expense_claims SET status = 'approved', approved_by = ?, approved_at = ?, accrual_entry_id = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, upd, appBy, now, entry.ID, claim.ID); err != nil {
			return fmt.Errorf("approve claim: %w", err)
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "claim.approve", "expense_claim", claim.ID, claim, map[string]string{"accrual_entry_id": entry.ID})
		return err
	})
	if err != nil {
		return ExpenseClaim{}, JournalEntry{}, err
	}
	claim.Status = "approved"
	claim.ApprovedBy = &appBy
	claim.ApprovedAt = &now
	claim.AccrualEntryID = &entry.ID
	return claim, entry, nil
}

// SettleExpenseClaim pays an approved reimbursement voucher, clearing Reimbursements Payable to $0.00:
// DR Reimbursements Payable (2200) / CR Bank Account (e.g. 1000).
func (s *Service) SettleExpenseClaim(ctx context.Context, actor auth.Actor, entitySlug, claimID, bankAccountCode, payableAccountCode, settleDate string) (ExpenseClaim, JournalEntry, error) {
	if err := actor.Authorize(auth.PermClaimSettle, entitySlug); err != nil {
		return ExpenseClaim{}, JournalEntry{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return ExpenseClaim{}, JournalEntry{}, err
	}
	claim, err := s.getClaimByID(ctx, ent, claimID)
	if err != nil {
		return ExpenseClaim{}, JournalEntry{}, err
	}
	if claim.Status != "approved" {
		return ExpenseClaim{}, JournalEntry{}, errfmt.New(errfmt.ExitInvariantViolation, "claim_not_approved", fmt.Sprintf("claim must be approved before settlement (status=%s)", claim.Status), "", nil)
	}
	if strings.TrimSpace(bankAccountCode) == "" {
		bankAccountCode = "1000"
	}
	if strings.TrimSpace(payableAccountCode) == "" {
		payableAccountCode = "2200"
	}
	if strings.TrimSpace(settleDate) == "" {
		settleDate = domain.TodayUTC().String()
	}

	amt := claim.TotalFunctional.AmountMinor
	postIn := PostEntryInput{
		EntryDate:      settleDate,
		EntryKind:      domain.EntryKindPayment,
		Description:    fmt.Sprintf("Settle Expense Claim #%d to %s", claim.ClaimNumber, claim.Claimant),
		Reference:      fmt.Sprintf("CLAIM-%d-PAY", claim.ClaimNumber),
		IdempotencyKey: "claim-settle:" + claim.ID,
		Lines: []JournalLineInput{
			{AccountCode: payableAccountCode, Direction: domain.DirectionDebit, Currency: ent.FunctionalCurrency, AmountMinor: &amt},
			{AccountCode: bankAccountCode, Direction: domain.DirectionCredit, Currency: ent.FunctionalCurrency, AmountMinor: &amt},
		},
	}

	var entry JournalEntry
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var postErr error
		entry, postErr = s.postEntryTx(ctx, tx, actor, ent, postIn, hashJSON(postIn), nil)
		if postErr != nil {
			return postErr
		}
		upd := s.db.Rebind(`UPDATE expense_claims SET status = 'settled', settlement_entry_id = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, upd, entry.ID, claim.ID); err != nil {
			return fmt.Errorf("settle claim: %w", err)
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "claim.settle", "expense_claim", claim.ID, claim, map[string]string{"settlement_entry_id": entry.ID})
		return err
	})
	if err != nil {
		return ExpenseClaim{}, JournalEntry{}, err
	}
	claim.Status = "settled"
	claim.SettlementEntryID = &entry.ID
	return claim, entry, nil
}

// GetExpenseClaim returns an expense claim with all receipt lines.
func (s *Service) GetExpenseClaim(ctx context.Context, actor auth.Actor, entitySlug, claimID string) (ExpenseClaim, error) {
	if err := actor.Authorize(auth.PermEntryRead, entitySlug); err != nil {
		return ExpenseClaim{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return ExpenseClaim{}, err
	}
	return s.getClaimByID(ctx, ent, claimID)
}

// ListExpenseClaims lists expense claims for an entity.
func (s *Service) ListExpenseClaims(ctx context.Context, actor auth.Actor, entitySlug, statusFilter string) ([]ExpenseClaim, error) {
	if err := actor.Authorize(auth.PermEntryRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	q := `SELECT id, entity_id, claim_number, claimant, title, claim_date, status, currency, total_functional_minor, submitted_by, submitted_at, approved_by, approved_at, accrual_entry_id, settlement_entry_id, created_by, created_at
		FROM expense_claims WHERE entity_id = ?`
	args := []any{ent.ID}
	if statusFilter != "" {
		q += ` AND status = ?`
		args = append(args, statusFilter)
	}
	q += ` ORDER BY claim_number DESC`

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(q), args...)
	if err != nil {
		return nil, fmt.Errorf("list expense claims: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]ExpenseClaim, 0)
	for rows.Next() {
		c, err := scanExpenseClaim(rows, ent.Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate expense claims: %w", err)
	}
	return out, nil
}

func (s *Service) getClaimByID(ctx context.Context, ent Entity, claimID string) (ExpenseClaim, error) {
	q := s.db.Rebind(`SELECT id, entity_id, claim_number, claimant, title, claim_date, status, currency, total_functional_minor, submitted_by, submitted_at, approved_by, approved_at, accrual_entry_id, settlement_entry_id, created_by, created_at
		FROM expense_claims WHERE entity_id = ? AND id = ?`)
	c, err := scanExpenseClaim(s.db.SQL.QueryRowContext(ctx, q, ent.ID, claimID), ent.Slug)
	if errors.Is(err, sql.ErrNoRows) {
		return ExpenseClaim{}, errfmt.New(errfmt.ExitNotFound, "claim_not_found", fmt.Sprintf("expense claim %q not found", claimID), "", err)
	}
	if err != nil {
		return ExpenseClaim{}, fmt.Errorf("lookup claim: %w", err)
	}

	lq := s.db.Rebind(`SELECT id, claim_id, line_no, expense_date, merchant, account_code, currency, amount_minor, fx_rate_nanos, fx_rate_date, fx_rate_source, functional_amount_minor, business_purpose, attendees_or_trip, payment_method, de_minimis_flag, attachment_id
		FROM expense_claim_lines WHERE claim_id = ? ORDER BY line_no ASC`)
	rows, err := s.db.SQL.QueryContext(ctx, lq, c.ID)
	if err != nil {
		return ExpenseClaim{}, fmt.Errorf("query claim lines: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			ln                         ExpenseClaimLine
			ccyStr                     string
			natMinor, fxNanos, fnMinor int64
			deMin                      int
			attID                      sql.NullString
		)
		if err := rows.Scan(
			&ln.ID, &ln.ClaimID, &ln.LineNo, &ln.ExpenseDate, &ln.Merchant, &ln.AccountCode, &ccyStr,
			&natMinor, &fxNanos, &ln.FXRateDate, &ln.FXRateSource, &fnMinor,
			&ln.BusinessPurpose, &ln.AttendeesOrTrip, &ln.PaymentMethod, &deMin, &attID,
		); err != nil {
			return ExpenseClaim{}, fmt.Errorf("scan claim line: %w", err)
		}
		ln.Native, _ = domain.Money{AmountMinor: natMinor, Currency: domain.Currency(ccyStr)}.Display()
		ln.FXRateNanos = fxNanos
		ln.FXRate = domain.FXRate{RateNanos: fxNanos}.FormatDecimal()
		ln.Functional, _ = domain.Money{AmountMinor: fnMinor, Currency: ent.FunctionalCurrency}.Display()
		ln.DeMinimisFlag = deMin == 1
		ln.AttachmentID = nullStrPtr(attID)
		c.Lines = append(c.Lines, ln)
	}
	if err := rows.Err(); err != nil {
		return ExpenseClaim{}, fmt.Errorf("iterate claim lines: %w", err)
	}
	return c, nil
}

func scanExpenseClaim(sc scanner, entitySlug string) (ExpenseClaim, error) {
	var (
		c                                              ExpenseClaim
		ccyStr                                         string
		totalMinor                                     int64
		subBy, subAt, appBy, appAt, accEntry, setEntry sql.NullString
	)
	if err := sc.Scan(
		&c.ID, &c.EntityID, &c.ClaimNumber, &c.Claimant, &c.Title, &c.ClaimDate, &c.Status, &ccyStr, &totalMinor,
		&subBy, &subAt, &appBy, &appAt, &accEntry, &setEntry, &c.CreatedBy, &c.CreatedAt,
	); err != nil {
		return ExpenseClaim{}, err
	}
	c.EntitySlug = entitySlug
	c.TotalFunctional, _ = domain.Money{AmountMinor: totalMinor, Currency: domain.Currency(ccyStr)}.Display()
	c.SubmittedBy = nullStrPtr(subBy)
	c.SubmittedAt = nullStrPtr(subAt)
	c.ApprovedBy = nullStrPtr(appBy)
	c.ApprovedAt = nullStrPtr(appAt)
	c.AccrualEntryID = nullStrPtr(accEntry)
	c.SettlementEntryID = nullStrPtr(setEntry)
	return c, nil
}
