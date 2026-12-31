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

// Counterparty is a unified Customer, Vendor, Owner, or Employee record.
// Tax IDs (SSN/EIN) are encrypted at rest and never returned on standard reads.
type Counterparty struct {
	ID                string          `json:"id"`
	EntityID          string          `json:"entity_id"`
	EntitySlug        string          `json:"entity_slug,omitempty"`
	Code              string          `json:"code"`
	Name              string          `json:"name"`
	Email             string          `json:"email,omitempty"`
	IsCustomer        bool            `json:"is_customer"`
	IsVendor          bool            `json:"is_vendor"`
	IsOwner           bool            `json:"is_owner"`
	IsEmployee        bool            `json:"is_employee"`
	DefaultCurrency   domain.Currency `json:"default_currency"`
	PaymentTermsDays  int             `json:"payment_terms_days"`
	Is1099Eligible    bool            `json:"is_1099_eligible"`
	TaxClassification string          `json:"tax_classification"`
	W9Status          string          `json:"w9_status"`
	HasTIN            bool            `json:"has_tin"`
	IsActive          bool            `json:"is_active"`
	CreatedAt         string          `json:"created_at"`
}

// CreateCounterpartyInput creates a Customer/Vendor/Owner/Employee (with optional encrypted TIN).
type CreateCounterpartyInput struct {
	Code              string          `json:"code"`
	Name              string          `json:"name"`
	Email             string          `json:"email,omitempty"`
	IsCustomer        bool            `json:"is_customer,omitempty"`
	IsVendor          bool            `json:"is_vendor,omitempty"`
	IsOwner           bool            `json:"is_owner,omitempty"`
	IsEmployee        bool            `json:"is_employee,omitempty"`
	DefaultCurrency   domain.Currency `json:"default_currency,omitempty"`
	PaymentTermsDays  int             `json:"payment_terms_days,omitempty"`
	Is1099Eligible    bool            `json:"is_1099_eligible,omitempty"`
	TaxClassification string          `json:"tax_classification,omitempty"`
	W9Status          string          `json:"w9_status,omitempty"`
	TIN               string          `json:"tin,omitempty"` // Encrypted via AES-256-GCM at rest; never logged or returned on GET.
}

// Document represents an Estimate, Invoice, Credit Note, Bill, or Vendor Credit.
type Document struct {
	ID               string              `json:"id"`
	EntityID         string              `json:"entity_id"`
	EntitySlug       string              `json:"entity_slug,omitempty"`
	DocType          string              `json:"doc_type"` // estimate | invoice | credit_note | bill | vendor_credit
	DocNumber        string              `json:"doc_number"`
	CounterpartyID   string              `json:"counterparty_id"`
	CounterpartyName string              `json:"counterparty_name,omitempty"`
	Status           string              `json:"status"` // draft | issued | partial | paid | void
	IssueDate        string              `json:"issue_date"`
	DueDate          string              `json:"due_date"`
	NativeTotal      domain.MoneyDisplay `json:"native_total"`
	FunctionalTotal  domain.MoneyDisplay `json:"functional_total"`
	TaxTotal         domain.MoneyDisplay `json:"tax_total"`
	FXRateNanos      int64               `json:"fx_rate_nanos"`
	FXRate           string              `json:"fx_rate"`
	FXRateDate       string              `json:"fx_rate_date"`
	Memo             string              `json:"memo,omitempty"`
	PostedEntryID    *string             `json:"posted_entry_id,omitempty"`
	VoidEntryID      *string             `json:"void_entry_id,omitempty"`
	CreatedBy        string              `json:"created_by"`
	CreatedAt        string              `json:"created_at"`
	Lines            []DocumentLine      `json:"lines,omitempty"`
}

// DocumentLine is one commercial line item on an Estimate, Invoice, Bill, or Credit Note.
type DocumentLine struct {
	ID          string              `json:"id"`
	LineNo      int                 `json:"line_no"`
	AccountCode string              `json:"account_code"`
	Description string              `json:"description"`
	Native      domain.MoneyDisplay `json:"native"`
	Functional  domain.MoneyDisplay `json:"functional"`
	TaxMinor    int64               `json:"tax_minor,omitempty"`
}

// CreateDocumentLineInput specifies one line on a new commercial document.
type CreateDocumentLineInput struct {
	AccountCode string `json:"account_code"`
	Description string `json:"description"`
	Amount      string `json:"amount"`
	TaxAmount   string `json:"tax_amount,omitempty"`
}

// CreateDocumentInput creates a draft commercial document.
type CreateDocumentInput struct {
	DocType          string                    `json:"doc_type"`
	DocNumber        string                    `json:"doc_number,omitempty"`
	CounterpartyCode string                    `json:"counterparty_code"`
	IssueDate        string                    `json:"issue_date"`
	DueDate          string                    `json:"due_date,omitempty"`
	Currency         domain.Currency           `json:"currency,omitempty"`
	FXRate           string                    `json:"fx_rate,omitempty"`
	Memo             string                    `json:"memo,omitempty"`
	Lines            []CreateDocumentLineInput `json:"lines"`
}

// Payment records cash received from a customer or paid to a vendor.
type Payment struct {
	ID               string              `json:"id"`
	EntityID         string              `json:"entity_id"`
	EntitySlug       string              `json:"entity_slug,omitempty"`
	Direction        string              `json:"direction"` // inflow | outflow
	CounterpartyID   string              `json:"counterparty_id"`
	CounterpartyName string              `json:"counterparty_name,omitempty"`
	BankAccountCode  string              `json:"bank_account_code"`
	PaymentDate      string              `json:"payment_date"`
	PaymentMethod    string              `json:"payment_method"` // ach | wire | check | card | stripe | paypal | airwallex | cash
	Native           domain.MoneyDisplay `json:"native"`
	Functional       domain.MoneyDisplay `json:"functional"`
	FXRateNanos      int64               `json:"fx_rate_nanos"`
	FXRate           string              `json:"fx_rate"`
	Reference        string              `json:"reference,omitempty"`
	Memo             string              `json:"memo,omitempty"`
	JournalEntryID   string              `json:"journal_entry_id"`
	Allocations      []Allocation        `json:"allocations,omitempty"`
	CreatedBy        string              `json:"created_by"`
	CreatedAt        string              `json:"created_at"`
}

// Allocation applies a payment (or credit note) to an open invoice or bill, recording realized FX gain/loss.
type Allocation struct {
	ID                  string              `json:"id"`
	PaymentID           *string             `json:"payment_id,omitempty"`
	DocumentID          string              `json:"document_id"`
	AllocationDate      string              `json:"allocation_date"`
	AllocatedNative     domain.MoneyDisplay `json:"allocated_native"`
	AllocatedFunctional domain.MoneyDisplay `json:"allocated_functional"`
	RealizedFXGainLoss  domain.MoneyDisplay `json:"realized_fx_gain_loss"` // Positive = gain, negative = loss
	CreatedAt           string              `json:"created_at"`
}

// PaymentAllocationInput applies part or all of a payment to one open invoice or bill.
type PaymentAllocationInput struct {
	DocumentID string `json:"document_id"`
	Amount     string `json:"amount"` // Native currency amount applied to this document
}

// RecordPaymentInput records cash inflow/outflow and optionally allocates it to open AR/AP documents
// with exact realized FX gain/loss calculation.
type RecordPaymentInput struct {
	Direction        string                   `json:"direction"` // inflow | outflow
	CounterpartyCode string                   `json:"counterparty_code"`
	BankAccountCode  string                   `json:"bank_account_code"`
	PaymentDate      string                   `json:"payment_date"`
	PaymentMethod    string                   `json:"payment_method"`
	Currency         domain.Currency          `json:"currency,omitempty"`
	Amount           string                   `json:"amount"`
	FXRate           string                   `json:"fx_rate,omitempty"`
	Reference        string                   `json:"reference,omitempty"`
	Memo             string                   `json:"memo,omitempty"`
	Allocations      []PaymentAllocationInput `json:"allocations,omitempty"`
}

// CreateCounterparty registers a customer, vendor, owner, or employee (encrypting any TIN with AES-256-GCM).
func (s *Service) CreateCounterparty(ctx context.Context, actor auth.Actor, entitySlug string, in CreateCounterpartyInput) (Counterparty, error) {
	if err := actor.Authorize(auth.PermAccountWrite, entitySlug); err != nil {
		return Counterparty{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Counterparty{}, err
	}
	code, err := domain.ValidateSlug(strings.ToLower(strings.TrimSpace(in.Code)))
	if err != nil {
		return Counterparty{}, errfmt.New(errfmt.ExitUsage, "invalid_code", err.Error(), "Use lowercase slug e.g. acme-corp.", err)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Counterparty{}, errfmt.New(errfmt.ExitUsage, "invalid_name", "counterparty name is required", "", nil)
	}
	ccy := in.DefaultCurrency
	if ccy == "" {
		ccy = ent.FunctionalCurrency
	}
	ccy, err = domain.ParseCurrency(string(ccy))
	if err != nil {
		return Counterparty{}, errfmt.New(errfmt.ExitUsage, "invalid_currency", err.Error(), "", err)
	}
	terms := in.PaymentTermsDays
	if terms == 0 {
		terms = 30
	}
	taxClass := strings.TrimSpace(in.TaxClassification)
	if taxClass == "" {
		taxClass = "other"
	}
	w9 := strings.TrimSpace(in.W9Status)
	if w9 == "" {
		if in.Is1099Eligible {
			w9 = "missing"
		} else {
			w9 = "exempt"
		}
	}

	cpID := domain.NewID().String()
	var encTIN *string
	if strings.TrimSpace(in.TIN) != "" {
		if s.cipher == nil {
			return Counterparty{}, errfmt.New(errfmt.ExitConfig, "missing_master_key", "encryption key is required to store vendor TINs at rest", s.DecryptHint(ctx), nil)
		}
		ct, cErr := s.cipher.Encrypt(strings.TrimSpace(in.TIN), "tin:"+ent.ID+":"+cpID)
		if cErr != nil {
			return Counterparty{}, fmt.Errorf("encrypt TIN: %w", cErr)
		}
		encTIN = &ct
		_ = s.RecordKeyFingerprintIfUnset(ctx, s.cipher.Fingerprint())
	}

	cp := Counterparty{
		ID:                cpID,
		EntityID:          ent.ID,
		EntitySlug:        ent.Slug,
		Code:              code,
		Name:              name,
		Email:             strings.TrimSpace(in.Email),
		IsCustomer:        in.IsCustomer,
		IsVendor:          in.IsVendor,
		IsOwner:           in.IsOwner,
		IsEmployee:        in.IsEmployee,
		DefaultCurrency:   ccy,
		PaymentTermsDays:  terms,
		Is1099Eligible:    in.Is1099Eligible,
		TaxClassification: taxClass,
		W9Status:          w9,
		HasTIN:            encTIN != nil,
		IsActive:          true,
		CreatedAt:         time.Now().UTC().Format(time.RFC3339),
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO counterparties
			(id, entity_id, code, name, email, is_customer, is_vendor, is_owner, is_employee, default_currency, payment_terms_days, is_1099_eligible, tax_classification, w9_status, encrypted_tin_blob, is_active, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?)`)
		if _, err := tx.ExecContext(ctx, q,
			cp.ID, ent.ID, cp.Code, cp.Name, cp.Email, boolInt(cp.IsCustomer), boolInt(cp.IsVendor),
			boolInt(cp.IsOwner), boolInt(cp.IsEmployee), string(cp.DefaultCurrency), cp.PaymentTermsDays,
			boolInt(cp.Is1099Eligible), cp.TaxClassification, cp.W9Status, encTIN, cp.CreatedAt,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert counterparty: %w", err))
		}
		// Audit event never includes raw or encrypted TIN.
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "counterparty.create", "counterparty", cp.ID, nil, cp)
		return err
	})
	if err != nil {
		return Counterparty{}, err
	}
	return cp, nil
}

// ListCounterparties lists counterparties for an entity (never returning TIN values).
func (s *Service) ListCounterparties(ctx context.Context, actor auth.Actor, entitySlug string) ([]Counterparty, error) {
	if err := actor.Authorize(auth.PermAccountRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	q := s.db.Rebind(`SELECT id, entity_id, code, name, email, is_customer, is_vendor, is_owner, is_employee,
		default_currency, payment_terms_days, is_1099_eligible, tax_classification, w9_status, encrypted_tin_blob, is_active, created_at
		FROM counterparties WHERE entity_id = ? ORDER BY name`)
	rows, err := s.db.SQL.QueryContext(ctx, q, ent.ID)
	if err != nil {
		return nil, fmt.Errorf("list counterparties: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]Counterparty, 0)
	for rows.Next() {
		cp, _, err := scanCounterparty(rows, ent.Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, cp)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate counterparties: %w", err)
	}
	return out, nil
}

// RevealCounterpartyTIN decrypts a vendor's TIN strictly for authorized owner/accountant 1099 filing
// and appends an immutable audit trail event recording the access.
func (s *Service) RevealCounterpartyTIN(ctx context.Context, actor auth.Actor, entitySlug, code string) (string, error) {
	if err := actor.Authorize(auth.PermExportTIN, entitySlug); err != nil {
		return "", err
	}
	if s.cipher == nil {
		return "", errfmt.New(errfmt.ExitConfig, "missing_master_key", "encryption key is required to decrypt vendor TIN", s.DecryptHint(ctx), nil)
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return "", err
	}
	cp, encTIN, err := s.getCounterpartyByCode(ctx, s.db.SQL, ent, code)
	if err != nil {
		return "", err
	}
	if encTIN == "" {
		return "", errfmt.New(errfmt.ExitNotFound, "tin_not_recorded", fmt.Sprintf("counterparty %q has no TIN on file", code), "", nil)
	}
	plain, err := s.cipher.Decrypt(encTIN, "tin:"+ent.ID+":"+cp.ID)
	if err != nil {
		return "", errfmt.New(errfmt.ExitConfig, "decrypt_failed", "failed to decrypt vendor TIN", s.DecryptHint(ctx), err)
	}
	// Audit every privileged TIN read (without recording the TIN itself); fail closed if audit write fails.
	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		_, aErr := s.appendAuditTx(ctx, tx, actor, &ent.ID, "counterparty.tin_reveal", "counterparty", cp.ID, nil, map[string]string{"code": cp.Code})
		return aErr
	}); err != nil {
		return "", fmt.Errorf("audit tin reveal: %w", err)
	}
	return plain, nil
}

// CreateDocument creates a draft Estimate, Invoice, Credit Note, Bill, or Vendor Credit.
func (s *Service) CreateDocument(ctx context.Context, actor auth.Actor, entitySlug string, in CreateDocumentInput) (Document, error) {
	if err := actor.Authorize(auth.PermEntryPost, entitySlug); err != nil {
		return Document{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Document{}, err
	}
	docType := strings.ToLower(strings.TrimSpace(in.DocType))
	switch docType {
	case "estimate", "invoice", "credit_note", "bill", "vendor_credit":
	default:
		return Document{}, errfmt.New(errfmt.ExitUsage, "invalid_doc_type", fmt.Sprintf("invalid doc_type %q", docType), "", nil)
	}
	cp, _, err := s.getCounterpartyByCode(ctx, s.db.SQL, ent, in.CounterpartyCode)
	if err != nil {
		return Document{}, err
	}
	issueDate, err := domain.ParseDate(in.IssueDate)
	if err != nil {
		return Document{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}
	dueDate := issueDate.AddDays(cp.PaymentTermsDays)
	if strings.TrimSpace(in.DueDate) != "" {
		dueDate, err = domain.ParseDate(in.DueDate)
		if err != nil {
			return Document{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
		}
	}
	if len(in.Lines) == 0 {
		return Document{}, errfmt.New(errfmt.ExitUsage, "empty_document", "document requires at least one line", "", nil)
	}

	ccy := in.Currency
	if ccy == "" {
		ccy = cp.DefaultCurrency
	}
	ccy, err = domain.ParseCurrency(string(ccy))
	if err != nil {
		return Document{}, errfmt.New(errfmt.ExitUsage, "invalid_currency", err.Error(), "", err)
	}

	var fx domain.FXRate
	if ccy == ent.FunctionalCurrency && strings.TrimSpace(in.FXRate) == "" {
		fx, err = domain.IdentityFXRate(ccy, issueDate)
	} else if strings.TrimSpace(in.FXRate) != "" {
		fx, err = domain.ParseFXRate(ccy, ent.FunctionalCurrency, in.FXRate, issueDate, "document")
	} else {
		return Document{}, errfmt.New(errfmt.ExitInvariantViolation, "missing_fx_rate", fmt.Sprintf("foreign currency %s document requires explicit fx_rate", ccy), "", nil)
	}
	if err != nil {
		return Document{}, errfmt.New(errfmt.ExitUsage, "invalid_fx_rate", err.Error(), "", err)
	}

	var (
		subMinor, taxMinor, funcTotal int64
		lines                         []DocumentLine
	)
	for i, li := range in.Lines {
		if _, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, strings.TrimSpace(li.AccountCode)); err != nil {
			return Document{}, err
		}
		amt, err := domain.ParseMoney(li.Amount, ccy)
		if err != nil || amt.AmountMinor <= 0 {
			return Document{}, errfmt.New(errfmt.ExitUsage, "invalid_amount", fmt.Sprintf("line %d amount must be positive", i+1), "", err)
		}
		var lTax int64
		if strings.TrimSpace(li.TaxAmount) != "" {
			tm, tErr := domain.ParseMoney(li.TaxAmount, ccy)
			if tErr != nil || tm.AmountMinor < 0 {
				return Document{}, errfmt.New(errfmt.ExitUsage, "invalid_tax", fmt.Sprintf("line %d invalid tax", i+1), "", tErr)
			}
			lTax = tm.AmountMinor
		}
		funcLine, err := fx.Convert(amt)
		if err != nil {
			return Document{}, errfmt.New(errfmt.ExitInvariantViolation, "fx_convert_failed", err.Error(), "", err)
		}
		natDisp, _ := amt.Display()
		fnDisp, _ := funcLine.Display()
		lines = append(lines, DocumentLine{
			ID:          domain.NewID().String(),
			LineNo:      i + 1,
			AccountCode: strings.TrimSpace(li.AccountCode),
			Description: strings.TrimSpace(li.Description),
			Native:      natDisp,
			Functional:  fnDisp,
			TaxMinor:    lTax,
		})
		subMinor += amt.AmountMinor
		taxMinor += lTax
		funcTotal += funcLine.AmountMinor
	}
	if taxMinor > 0 {
		funcTax, err := fx.Convert(domain.Money{AmountMinor: taxMinor, Currency: ccy})
		if err != nil {
			return Document{}, errfmt.New(errfmt.ExitInvariantViolation, "fx_convert_failed", err.Error(), "", err)
		}
		funcTotal += funcTax.AmountMinor
	}
	totMinor := subMinor + taxMinor

	var doc Document
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		docNum := strings.TrimSpace(in.DocNumber)
		if docNum == "" {
			var cnt int
			_ = tx.QueryRowContext(ctx, s.db.Rebind(`SELECT COUNT(*) FROM documents WHERE entity_id = ? AND doc_type = ?`), ent.ID, docType).Scan(&cnt)
			docNum = fmt.Sprintf("%s-%04d", strings.ToUpper(docType[:3]), cnt+1)
		}
		now := time.Now().UTC().Format(time.RFC3339)
		natTotDisp, _ := domain.Money{AmountMinor: totMinor, Currency: ccy}.Display()
		fnTotDisp, _ := domain.Money{AmountMinor: funcTotal, Currency: ent.FunctionalCurrency}.Display()
		taxDisp, _ := domain.Money{AmountMinor: taxMinor, Currency: ccy}.Display()

		doc = Document{
			ID:               domain.NewID().String(),
			EntityID:         ent.ID,
			EntitySlug:       ent.Slug,
			DocType:          docType,
			DocNumber:        docNum,
			CounterpartyID:   cp.ID,
			CounterpartyName: cp.Name,
			Status:           "draft",
			IssueDate:        issueDate.String(),
			DueDate:          dueDate.String(),
			NativeTotal:      natTotDisp,
			FunctionalTotal:  fnTotDisp,
			TaxTotal:         taxDisp,
			FXRateNanos:      fx.RateNanos,
			FXRate:           fx.FormatDecimal(),
			FXRateDate:       fx.Date.String(),
			Memo:             strings.TrimSpace(in.Memo),
			CreatedBy:        actor.ID,
			CreatedAt:        now,
			Lines:            lines,
		}

		insDoc := s.db.Rebind(`INSERT INTO documents
			(id, entity_id, doc_type, doc_number, counterparty_id, status, issue_date, due_date, currency, fx_rate_nanos, fx_rate_date, subtotal_minor, tax_minor, total_minor, functional_total_minor, memo, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, 'draft', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, insDoc,
			doc.ID, ent.ID, doc.DocType, doc.DocNumber, cp.ID, doc.IssueDate, doc.DueDate,
			string(ccy), fx.RateNanos, fx.Date.String(), subMinor, taxMinor, totMinor, funcTotal, doc.Memo, doc.CreatedBy, doc.CreatedAt,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert document: %w", err))
		}
		insLn := s.db.Rebind(`INSERT INTO document_lines (id, document_id, line_no, account_code, description, quantity_millis, unit_price_minor, amount_minor, functional_amount_minor, tax_minor)
			VALUES (?, ?, ?, ?, ?, 1000, ?, ?, ?, ?)`)
		for _, ln := range lines {
			if _, err := tx.ExecContext(ctx, insLn, ln.ID, doc.ID, ln.LineNo, ln.AccountCode, ln.Description, ln.Native.AmountMinor, ln.Native.AmountMinor, ln.Functional.AmountMinor, ln.TaxMinor); err != nil {
				return mapDBErr(fmt.Errorf("insert document line: %w", err))
			}
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "document.create", "document", doc.ID, nil, doc)
		return err
	})
	if err != nil {
		return Document{}, err
	}
	return doc, nil
}

// IssueDocument issues a draft commercial document and posts its exact double-entry GL posting
// (estimates issue cleanly with no GL impact).
func (s *Service) IssueDocument(ctx context.Context, actor auth.Actor, entitySlug, docID string) (Document, *JournalEntry, error) {
	if err := actor.Authorize(auth.PermEntryPost, entitySlug); err != nil {
		return Document{}, nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Document{}, nil, err
	}
	doc, err := s.getDocumentByID(ctx, ent, docID)
	if err != nil {
		return Document{}, nil, err
	}
	if doc.Status != "draft" {
		return Document{}, nil, errfmt.New(errfmt.ExitInvariantViolation, "document_not_draft", fmt.Sprintf("document %s is already %s", doc.DocNumber, doc.Status), "", nil)
	}

	// Estimates never hit the general ledger.
	if doc.DocType == "estimate" {
		err = s.withTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE documents SET status = 'issued' WHERE id = ?`), doc.ID); err != nil {
				return fmt.Errorf("issue estimate: %w", err)
			}
			_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "document.issue", "document", doc.ID, doc, map[string]string{"status": "issued"})
			return err
		})
		if err != nil {
			return Document{}, nil, err
		}
		doc.Status = "issued"
		return doc, nil, nil
	}

	// Build exact double-entry lines for invoice, credit_note, bill, or vendor_credit.
	ccy := doc.NativeTotal.Currency
	rate := doc.FXRateNanos
	totNat := doc.NativeTotal.AmountMinor
	var (
		jeKind domain.EntryKind
		lines  []JournalLineInput
	)
	switch doc.DocType {
	case "invoice":
		jeKind = domain.EntryKindInvoice
		lines = append(lines, JournalLineInput{AccountCode: "1100", Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &totNat, FXRateNanos: &rate, FXRateDate: doc.FXRateDate, FXSource: "document", Memo: doc.DocNumber})
		for _, ln := range doc.Lines {
			amt := ln.Native.AmountMinor
			lines = append(lines, JournalLineInput{AccountCode: ln.AccountCode, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &amt, FXRateNanos: &rate, FXRateDate: doc.FXRateDate, FXSource: "document", Memo: ln.Description})
		}
		if doc.TaxTotal.AmountMinor > 0 {
			tax := doc.TaxTotal.AmountMinor
			lines = append(lines, JournalLineInput{AccountCode: "2250", Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &tax, FXRateNanos: &rate, FXRateDate: doc.FXRateDate, FXSource: "document", Memo: "Sales tax"})
		}
	case "credit_note":
		jeKind = domain.EntryKindCreditNote
		for _, ln := range doc.Lines {
			amt := ln.Native.AmountMinor
			lines = append(lines, JournalLineInput{AccountCode: ln.AccountCode, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &amt, FXRateNanos: &rate, FXRateDate: doc.FXRateDate, FXSource: "document", Memo: ln.Description})
		}
		if doc.TaxTotal.AmountMinor > 0 {
			tax := doc.TaxTotal.AmountMinor
			lines = append(lines, JournalLineInput{AccountCode: "2250", Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &tax, FXRateNanos: &rate, FXRateDate: doc.FXRateDate, FXSource: "document", Memo: "Sales tax credit"})
		}
		lines = append(lines, JournalLineInput{AccountCode: "1100", Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &totNat, FXRateNanos: &rate, FXRateDate: doc.FXRateDate, FXSource: "document", Memo: doc.DocNumber})
	case "bill":
		jeKind = domain.EntryKindBill
		for _, ln := range doc.Lines {
			amt := ln.Native.AmountMinor
			lines = append(lines, JournalLineInput{AccountCode: ln.AccountCode, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &amt, FXRateNanos: &rate, FXRateDate: doc.FXRateDate, FXSource: "document", Memo: ln.Description})
		}
		if doc.TaxTotal.AmountMinor > 0 {
			tax := doc.TaxTotal.AmountMinor
			lines = append(lines, JournalLineInput{AccountCode: "2250", Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &tax, FXRateNanos: &rate, FXRateDate: doc.FXRateDate, FXSource: "document", Memo: "Tax"})
		}
		lines = append(lines, JournalLineInput{AccountCode: "2000", Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &totNat, FXRateNanos: &rate, FXRateDate: doc.FXRateDate, FXSource: "document", Memo: doc.DocNumber})
	case "vendor_credit":
		jeKind = domain.EntryKindCreditNote
		lines = append(lines, JournalLineInput{AccountCode: "2000", Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &totNat, FXRateNanos: &rate, FXRateDate: doc.FXRateDate, FXSource: "document", Memo: doc.DocNumber})
		for _, ln := range doc.Lines {
			amt := ln.Native.AmountMinor
			lines = append(lines, JournalLineInput{AccountCode: ln.AccountCode, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &amt, FXRateNanos: &rate, FXRateDate: doc.FXRateDate, FXSource: "document", Memo: ln.Description})
		}
	}

	docLabel := formatDocTypeTitle(doc.DocType)
	docRef := doc.DocNumber
	if trimmed, ok := strings.CutPrefix(strings.ToUpper(docRef), strings.ToUpper(docLabel)+"-"); ok && trimmed != "" {
		docRef = docRef[len(docRef)-len(trimmed):]
	}
	postIn := PostEntryInput{
		EntryDate:      doc.IssueDate,
		EntryKind:      jeKind,
		Description:    fmt.Sprintf("%s %s, %s", docLabel, docRef, doc.CounterpartyName),
		Reference:      doc.DocNumber,
		Memo:           doc.Memo,
		IdempotencyKey: "doc-issue:" + doc.ID,
		Lines:          lines,
	}

	var posted JournalEntry
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var postErr error
		posted, postErr = s.postEntryTx(ctx, tx, actor, ent, postIn, hashJSON(postIn), nil)
		if postErr != nil {
			return postErr
		}
		upd := s.db.Rebind(`UPDATE documents SET status = 'issued', posted_entry_id = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, upd, posted.ID, doc.ID); err != nil {
			return fmt.Errorf("mark document issued: %w", err)
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "document.issue", "document", doc.ID, doc, map[string]string{"posted_entry_id": posted.ID})
		return err
	})
	if err != nil {
		return Document{}, nil, err
	}
	doc.Status = "issued"
	doc.PostedEntryID = &posted.ID
	return doc, &posted, nil
}

// VoidDocument voids an issued document by appending an immutable reversing entry.
func (s *Service) VoidDocument(ctx context.Context, actor auth.Actor, entitySlug, docID, reason string) (Document, error) {
	if err := actor.Authorize(auth.PermEntryReverse, entitySlug); err != nil {
		return Document{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Document{}, err
	}
	doc, err := s.getDocumentByID(ctx, ent, docID)
	if err != nil {
		return Document{}, err
	}
	if doc.Status == "void" {
		return Document{}, errfmt.New(errfmt.ExitInvariantViolation, "already_void", "document is already void", "", nil)
	}
	var allocCount int
	_ = s.db.SQL.QueryRowContext(ctx, s.db.Rebind(`SELECT COUNT(*) FROM allocations WHERE document_id = ?`), doc.ID).Scan(&allocCount)
	if allocCount > 0 {
		return Document{}, errfmt.New(errfmt.ExitInvariantViolation, "document_has_allocations", "cannot void a document with active payment allocations", "", nil)
	}

	var voidEntryID *string
	if doc.PostedEntryID != nil {
		rev, err := s.ReverseEntry(ctx, actor, entitySlug, *doc.PostedEntryID, doc.IssueDate, "Void "+doc.DocNumber+": "+reason)
		if err != nil {
			return Document{}, err
		}
		voidEntryID = &rev.ID
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE documents SET status = 'void', void_entry_id = ? WHERE id = ?`), voidEntryID, doc.ID); err != nil {
			return fmt.Errorf("void document: %w", err)
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "document.void", "document", doc.ID, doc, map[string]any{"status": "void", "reason": reason})
		return err
	})
	if err != nil {
		return Document{}, err
	}
	doc.Status = "void"
	doc.VoidEntryID = voidEntryID
	return doc, nil
}

// GetDocument returns a single commercial document including all of its line items.
func (s *Service) GetDocument(ctx context.Context, actor auth.Actor, entitySlug, docID string) (Document, error) {
	if err := actor.Authorize(auth.PermEntryRead, entitySlug); err != nil {
		return Document{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Document{}, err
	}
	return s.getDocumentByID(ctx, ent, docID)
}

// ListDocuments lists commercial documents filtered by optional docType and status.
func (s *Service) ListDocuments(ctx context.Context, actor auth.Actor, entitySlug, docType, statusFilter string) ([]Document, error) {
	if err := actor.Authorize(auth.PermEntryRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	q := `SELECT d.id, d.entity_id, d.doc_type, d.doc_number, d.counterparty_id, c.name, d.status, d.issue_date, d.due_date,
		d.currency, d.fx_rate_nanos, d.fx_rate_date, d.tax_minor, d.total_minor, d.functional_total_minor, d.memo, d.posted_entry_id, d.void_entry_id, d.created_by, d.created_at
		FROM documents d
		JOIN counterparties c ON c.id = d.counterparty_id
		WHERE d.entity_id = ?`
	args := []any{ent.ID}
	if docType != "" {
		q += ` AND d.doc_type = ?`
		args = append(args, docType)
	}
	if statusFilter != "" {
		q += ` AND d.status = ?`
		args = append(args, statusFilter)
	}
	q += ` ORDER BY d.issue_date DESC, d.doc_number DESC`

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(q), args...)
	if err != nil {
		return nil, fmt.Errorf("list documents: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Document, 0)
	for rows.Next() {
		d, err := scanDocument(rows, ent.Slug, ent.FunctionalCurrency)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate documents: %w", err)
	}
	return out, nil
}

// RecordPayment records a customer payment (inflow) or vendor disbursement (outflow),
// applies partial/full allocations against open AR/AP documents, and automatically
// posts exact Realized FX Gain/Loss to account 7100 so AR/AP clears to $0.00!
func (s *Service) RecordPayment(ctx context.Context, actor auth.Actor, entitySlug string, in RecordPaymentInput) (Payment, error) {
	if err := actor.Authorize(auth.PermEntryPost, entitySlug); err != nil {
		return Payment{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Payment{}, err
	}
	dir := strings.ToLower(strings.TrimSpace(in.Direction))
	if dir != "inflow" && dir != "outflow" {
		return Payment{}, errfmt.New(errfmt.ExitUsage, "invalid_direction", "direction must be inflow or outflow", "", nil)
	}
	cp, _, err := s.getCounterpartyByCode(ctx, s.db.SQL, ent, in.CounterpartyCode)
	if err != nil {
		return Payment{}, err
	}
	bankCode := strings.TrimSpace(in.BankAccountCode)
	if bankCode == "" {
		bankCode = "1000"
	}
	if _, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, bankCode); err != nil {
		return Payment{}, err
	}
	payDate, err := domain.ParseDate(in.PaymentDate)
	if err != nil {
		return Payment{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}
	method := strings.ToLower(strings.TrimSpace(in.PaymentMethod))
	if method == "" {
		method = "ach"
	}

	ccy := in.Currency
	if ccy == "" {
		ccy = cp.DefaultCurrency
	}
	ccy, err = domain.ParseCurrency(string(ccy))
	if err != nil {
		return Payment{}, errfmt.New(errfmt.ExitUsage, "invalid_currency", err.Error(), "", err)
	}
	natMoney, err := domain.ParseMoney(in.Amount, ccy)
	if err != nil || natMoney.AmountMinor <= 0 {
		return Payment{}, errfmt.New(errfmt.ExitUsage, "invalid_amount", "payment amount must be strictly positive", "", err)
	}

	var payFX domain.FXRate
	if ccy == ent.FunctionalCurrency && strings.TrimSpace(in.FXRate) == "" {
		payFX, err = domain.IdentityFXRate(ccy, payDate)
	} else if strings.TrimSpace(in.FXRate) != "" {
		payFX, err = domain.ParseFXRate(ccy, ent.FunctionalCurrency, in.FXRate, payDate, "settlement")
	} else {
		return Payment{}, errfmt.New(errfmt.ExitInvariantViolation, "missing_fx_rate", fmt.Sprintf("foreign currency %s payment requires settlement fx_rate", ccy), "", nil)
	}
	if err != nil {
		return Payment{}, errfmt.New(errfmt.ExitUsage, "invalid_fx_rate", err.Error(), "", err)
	}
	payFuncMoney, err := payFX.Convert(natMoney)
	if err != nil {
		return Payment{}, errfmt.New(errfmt.ExitInvariantViolation, "fx_convert_failed", err.Error(), "", err)
	}

	// Resolve allocations and calculate exact AR/AP clearing amount at original booking rates + realized FX gain/loss.
	type plannedAlloc struct {
		doc          Document
		allocNat     int64
		allocFuncPay int64 // at settlement FX rate R2
		allocFuncDoc int64 // at original document FX rate R1
		realizedFXGL int64 // >0 gain, <0 loss
		newStatus    string
	}
	var planned []plannedAlloc
	var totalAllocNat, totalDocFunc, totalPayFuncAllocated int64

	for _, ai := range in.Allocations {
		doc, dErr := s.getDocumentByID(ctx, ent, ai.DocumentID)
		if dErr != nil {
			return Payment{}, dErr
		}
		if doc.Status != "issued" && doc.Status != "partial" {
			return Payment{}, errfmt.New(errfmt.ExitInvariantViolation, "document_not_open", fmt.Sprintf("document %s is %s", doc.DocNumber, doc.Status), "", nil)
		}
		if doc.NativeTotal.Currency != ccy {
			return Payment{}, errfmt.New(errfmt.ExitInvariantViolation, "currency_mismatch", fmt.Sprintf("payment currency %s != document currency %s", ccy, doc.NativeTotal.Currency), "", nil)
		}
		allocM, aErr := domain.ParseMoney(ai.Amount, ccy)
		if aErr != nil || allocM.AmountMinor <= 0 {
			return Payment{}, errfmt.New(errfmt.ExitUsage, "invalid_allocation_amount", "allocation amount must be positive", "", aErr)
		}
		var prevAlloc int64
		_ = s.db.SQL.QueryRowContext(ctx, s.db.Rebind(`SELECT COALESCE(SUM(allocated_native_minor), 0) FROM allocations WHERE document_id = ?`), doc.ID).Scan(&prevAlloc)
		remaining := doc.NativeTotal.AmountMinor - prevAlloc
		if allocM.AmountMinor > remaining {
			return Payment{}, errfmt.New(errfmt.ExitInvariantViolation, "over_allocation", fmt.Sprintf("allocation %d exceeds remaining open balance %d on %s", allocM.AmountMinor, remaining, doc.DocNumber), "", nil)
		}

		docFX := domain.FXRate{Base: ccy, Quote: ent.FunctionalCurrency, RateNanos: doc.FXRateNanos, Date: payDate, Source: "document"}
		funcAtDoc, err := docFX.Convert(allocM)
		if err != nil {
			return Payment{}, errfmt.New(errfmt.ExitInvariantViolation, "fx_convert_failed", err.Error(), "", err)
		}
		funcAtPay, err := payFX.Convert(allocM)
		if err != nil {
			return Payment{}, errfmt.New(errfmt.ExitInvariantViolation, "fx_convert_failed", err.Error(), "", err)
		}

		// Realized FX Gain/Loss sign:
		//   Inflow (AR): received > booked => GAIN (+); received < booked => LOSS (-)
		//   Outflow (AP): paid < booked => GAIN (+); paid > booked => LOSS (-)
		var gl int64
		if dir == "inflow" {
			gl = funcAtPay.AmountMinor - funcAtDoc.AmountMinor
		} else {
			gl = funcAtDoc.AmountMinor - funcAtPay.AmountMinor
		}

		newStatus := "partial"
		if prevAlloc+allocM.AmountMinor == doc.NativeTotal.AmountMinor {
			newStatus = "paid"
		}
		planned = append(planned, plannedAlloc{
			doc:          doc,
			allocNat:     allocM.AmountMinor,
			allocFuncPay: funcAtPay.AmountMinor,
			allocFuncDoc: funcAtDoc.AmountMinor,
			realizedFXGL: gl,
			newStatus:    newStatus,
		})
		totalAllocNat += allocM.AmountMinor
		totalDocFunc += funcAtDoc.AmountMinor
		totalPayFuncAllocated += funcAtPay.AmountMinor
	}
	if totalAllocNat > natMoney.AmountMinor {
		return Payment{}, errfmt.New(errfmt.ExitInvariantViolation, "allocation_exceeds_payment", "sum of allocations exceeds payment amount", "", nil)
	}

	// Build balanced double-entry journal lines for bank + AR/AP control + optional realized FX gain/loss (7100).
	controlAcct := "1100"
	if dir == "outflow" {
		controlAcct = "2000"
	}
	unallocNat := natMoney.AmountMinor - totalAllocNat
	unallocFunc := payFuncMoney.AmountMinor - totalPayFuncAllocated
	arApFuncClear := totalDocFunc + unallocFunc
	fxDelta := payFuncMoney.AmountMinor - arApFuncClear // inflow: >0 gain (CR 7100), <0 loss (DR 7100); outflow: >0 loss (DR 7100), <0 gain (CR 7100)

	var jeLines []JournalLineInput
	payAmt := natMoney.AmountMinor
	payRate := payFX.RateNanos

	if dir == "inflow" {
		jeLines = append(jeLines, JournalLineInput{AccountCode: bankCode, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &payAmt, FXRateNanos: &payRate, FXRateDate: payDate.String(), FXSource: "settlement", Memo: in.Reference})
		// Clear AR in functional currency at original booking rate(s) so AR control reaches exact $0.00!
		arAmt := arApFuncClear
		jeLines = append(jeLines, JournalLineInput{AccountCode: controlAcct, Direction: domain.DirectionCredit, Currency: ent.FunctionalCurrency, AmountMinor: &arAmt, Memo: "AR settlement — " + cp.Name})
		if fxDelta > 0 {
			g := fxDelta
			jeLines = append(jeLines, JournalLineInput{AccountCode: "7100", Direction: domain.DirectionCredit, Currency: ent.FunctionalCurrency, AmountMinor: &g, Memo: "Realized FX gain"})
		} else if fxDelta < 0 {
			l := -fxDelta
			jeLines = append(jeLines, JournalLineInput{AccountCode: "7100", Direction: domain.DirectionDebit, Currency: ent.FunctionalCurrency, AmountMinor: &l, Memo: "Realized FX loss"})
		}
	} else {
		apAmt := arApFuncClear
		jeLines = append(jeLines, JournalLineInput{AccountCode: controlAcct, Direction: domain.DirectionDebit, Currency: ent.FunctionalCurrency, AmountMinor: &apAmt, Memo: "AP settlement — " + cp.Name})
		if fxDelta > 0 {
			// Paid more USD than booked AP -> FX Loss (DR 7100)
			l := fxDelta
			jeLines = append(jeLines, JournalLineInput{AccountCode: "7100", Direction: domain.DirectionDebit, Currency: ent.FunctionalCurrency, AmountMinor: &l, Memo: "Realized FX loss"})
		} else if fxDelta < 0 {
			// Paid fewer USD than booked AP -> FX Gain (CR 7100)
			g := -fxDelta
			jeLines = append(jeLines, JournalLineInput{AccountCode: "7100", Direction: domain.DirectionCredit, Currency: ent.FunctionalCurrency, AmountMinor: &g, Memo: "Realized FX gain"})
		}
		jeLines = append(jeLines, JournalLineInput{AccountCode: bankCode, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &payAmt, FXRateNanos: &payRate, FXRateDate: payDate.String(), FXSource: "settlement", Memo: in.Reference})
	}
	_ = unallocNat

	postIn := PostEntryInput{
		EntryDate:   payDate.String(),
		EntryKind:   domain.EntryKindPayment,
		Description: fmt.Sprintf("%s, %s", formatPaymentTitle(dir, method), cp.Name),
		Reference:   in.Reference,
		Memo:        in.Memo,
		Lines:       jeLines,
	}

	var pay Payment
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		je, postErr := s.postEntryTx(ctx, tx, actor, ent, postIn, hashJSON(postIn), nil)
		if postErr != nil {
			return postErr
		}
		now := time.Now().UTC().Format(time.RFC3339)
		natDisp, _ := natMoney.Display()
		fnDisp, _ := payFuncMoney.Display()
		pay = Payment{
			ID:               domain.NewID().String(),
			EntityID:         ent.ID,
			EntitySlug:       ent.Slug,
			Direction:        dir,
			CounterpartyID:   cp.ID,
			CounterpartyName: cp.Name,
			BankAccountCode:  bankCode,
			PaymentDate:      payDate.String(),
			PaymentMethod:    method,
			Native:           natDisp,
			Functional:       fnDisp,
			FXRateNanos:      payFX.RateNanos,
			FXRate:           payFX.FormatDecimal(),
			Reference:        strings.TrimSpace(in.Reference),
			Memo:             strings.TrimSpace(in.Memo),
			JournalEntryID:   je.ID,
			CreatedBy:        actor.ID,
			CreatedAt:        now,
		}
		insPay := s.db.Rebind(`INSERT INTO payments
			(id, entity_id, direction, counterparty_id, bank_account_code, payment_date, payment_method, currency, amount_minor, fx_rate_nanos, functional_amount_minor, reference, memo, journal_entry_id, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, insPay,
			pay.ID, ent.ID, pay.Direction, cp.ID, bankCode, pay.PaymentDate, method,
			string(ccy), natMoney.AmountMinor, payFX.RateNanos, payFuncMoney.AmountMinor, pay.Reference, pay.Memo, je.ID, actor.ID, now,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert payment: %w", err))
		}

		insAlloc := s.db.Rebind(`INSERT INTO allocations
			(id, entity_id, payment_id, document_id, allocation_date, allocated_native_minor, allocated_functional_minor, realized_fx_gain_loss_minor, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		updDoc := s.db.Rebind(`UPDATE documents SET status = ? WHERE id = ?`)
		for _, pa := range planned {
			aID := domain.NewID().String()
			if _, err := tx.ExecContext(ctx, insAlloc, aID, ent.ID, pay.ID, pa.doc.ID, pay.PaymentDate, pa.allocNat, pa.allocFuncPay, pa.realizedFXGL, now); err != nil {
				return mapDBErr(fmt.Errorf("insert allocation: %w", err))
			}
			if _, err := tx.ExecContext(ctx, updDoc, pa.newStatus, pa.doc.ID); err != nil {
				return fmt.Errorf("update document status: %w", err)
			}
			aNatDisp, _ := domain.Money{AmountMinor: pa.allocNat, Currency: ccy}.Display()
			aFnDisp, _ := domain.Money{AmountMinor: pa.allocFuncPay, Currency: ent.FunctionalCurrency}.Display()
			glDisp, _ := domain.Money{AmountMinor: pa.realizedFXGL, Currency: ent.FunctionalCurrency}.Display()
			payIDCopy := pay.ID
			pay.Allocations = append(pay.Allocations, Allocation{
				ID:                  aID,
				PaymentID:           &payIDCopy,
				DocumentID:          pa.doc.ID,
				AllocationDate:      pay.PaymentDate,
				AllocatedNative:     aNatDisp,
				AllocatedFunctional: aFnDisp,
				RealizedFXGainLoss:  glDisp,
				CreatedAt:           now,
			})
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "payment.record", "payment", pay.ID, nil, pay)
		return err
	})
	if err != nil {
		return Payment{}, err
	}
	return pay, nil
}

func (s *Service) getCounterpartyByCode(ctx context.Context, q queryRower, ent Entity, code string) (Counterparty, string, error) {
	sqlStr := s.db.Rebind(`SELECT id, entity_id, code, name, email, is_customer, is_vendor, is_owner, is_employee,
		default_currency, payment_terms_days, is_1099_eligible, tax_classification, w9_status, encrypted_tin_blob, is_active, created_at
		FROM counterparties WHERE entity_id = ? AND (code = ? OR id = ?)`)
	cp, encTIN, err := scanCounterparty(q.QueryRowContext(ctx, sqlStr, ent.ID, strings.TrimSpace(code), strings.TrimSpace(code)), ent.Slug)
	if errors.Is(err, sql.ErrNoRows) {
		return Counterparty{}, "", errfmt.New(errfmt.ExitNotFound, "counterparty_not_found", fmt.Sprintf("counterparty %q not found", code), "", err)
	}
	if err != nil {
		return Counterparty{}, "", fmt.Errorf("lookup counterparty: %w", err)
	}
	return cp, encTIN, nil
}

func scanCounterparty(sc scanner, entitySlug string) (Counterparty, string, error) {
	var (
		cp                             Counterparty
		ccyStr                         string
		isC, isV, isO, isE, is1099, ac int
		encTIN                         sql.NullString
	)
	if err := sc.Scan(
		&cp.ID, &cp.EntityID, &cp.Code, &cp.Name, &cp.Email, &isC, &isV, &isO, &isE,
		&ccyStr, &cp.PaymentTermsDays, &is1099, &cp.TaxClassification, &cp.W9Status, &encTIN, &ac, &cp.CreatedAt,
	); err != nil {
		return Counterparty{}, "", err
	}
	cp.EntitySlug = entitySlug
	cp.IsCustomer = isC == 1
	cp.IsVendor = isV == 1
	cp.IsOwner = isO == 1
	cp.IsEmployee = isE == 1
	cp.DefaultCurrency = domain.Currency(ccyStr)
	cp.Is1099Eligible = is1099 == 1
	cp.HasTIN = encTIN.Valid && encTIN.String != ""
	cp.IsActive = ac == 1
	return cp, encTIN.String, nil
}

func (s *Service) getDocumentByID(ctx context.Context, ent Entity, docID string) (Document, error) {
	q := s.db.Rebind(`SELECT d.id, d.entity_id, d.doc_type, d.doc_number, d.counterparty_id, c.name, d.status, d.issue_date, d.due_date,
		d.currency, d.fx_rate_nanos, d.fx_rate_date, d.tax_minor, d.total_minor, d.functional_total_minor, d.memo, d.posted_entry_id, d.void_entry_id, d.created_by, d.created_at
		FROM documents d
		JOIN counterparties c ON c.id = d.counterparty_id
		WHERE d.entity_id = ? AND (d.id = ? OR d.doc_number = ?)`)
	doc, err := scanDocument(s.db.SQL.QueryRowContext(ctx, q, ent.ID, docID, docID), ent.Slug, ent.FunctionalCurrency)
	if errors.Is(err, sql.ErrNoRows) {
		return Document{}, errfmt.New(errfmt.ExitNotFound, "document_not_found", fmt.Sprintf("document %q not found", docID), "", err)
	}
	if err != nil {
		return Document{}, fmt.Errorf("lookup document: %w", err)
	}

	lq := s.db.Rebind(`SELECT id, line_no, account_code, description, amount_minor, functional_amount_minor, tax_minor FROM document_lines WHERE document_id = ? ORDER BY line_no ASC`)
	rows, err := s.db.SQL.QueryContext(ctx, lq, doc.ID)
	if err != nil {
		return Document{}, fmt.Errorf("query document lines: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			ln              DocumentLine
			natM, fnM, taxM int64
		)
		if err := rows.Scan(&ln.ID, &ln.LineNo, &ln.AccountCode, &ln.Description, &natM, &fnM, &taxM); err != nil {
			return Document{}, fmt.Errorf("scan document line: %w", err)
		}
		ln.Native, _ = domain.Money{AmountMinor: natM, Currency: doc.NativeTotal.Currency}.Display()
		ln.Functional, _ = domain.Money{AmountMinor: fnM, Currency: ent.FunctionalCurrency}.Display()
		ln.TaxMinor = taxM
		doc.Lines = append(doc.Lines, ln)
	}
	if err := rows.Err(); err != nil {
		return Document{}, fmt.Errorf("iterate document lines: %w", err)
	}
	return doc, nil
}

func scanDocument(sc scanner, entitySlug string, funcCcy domain.Currency) (Document, error) {
	var (
		d                  Document
		ccyStr             string
		taxM, totM, fnTotM int64
		postID, voidID     sql.NullString
	)
	if err := sc.Scan(
		&d.ID, &d.EntityID, &d.DocType, &d.DocNumber, &d.CounterpartyID, &d.CounterpartyName, &d.Status,
		&d.IssueDate, &d.DueDate, &ccyStr, &d.FXRateNanos, &d.FXRateDate, &taxM, &totM, &fnTotM, &d.Memo,
		&postID, &voidID, &d.CreatedBy, &d.CreatedAt,
	); err != nil {
		return Document{}, err
	}
	ccy := domain.Currency(ccyStr)
	d.EntitySlug = entitySlug
	d.FXRate = domain.FXRate{RateNanos: d.FXRateNanos}.FormatDecimal()
	d.NativeTotal, _ = domain.Money{AmountMinor: totM, Currency: ccy}.Display()
	d.FunctionalTotal, _ = domain.Money{AmountMinor: fnTotM, Currency: funcCcy}.Display()
	d.TaxTotal, _ = domain.Money{AmountMinor: taxM, Currency: ccy}.Display()
	d.PostedEntryID = nullStrPtr(postID)
	d.VoidEntryID = nullStrPtr(voidID)
	return d, nil
}

func formatDocTypeTitle(docType string) string {
	switch strings.ToLower(docType) {
	case "invoice":
		return "Invoice"
	case "bill":
		return "Bill"
	case "credit_note":
		return "Credit note"
	case "vendor_credit":
		return "Vendor credit"
	case "estimate":
		return "Estimate"
	default:
		return docType
	}
}

func formatPaymentTitle(dir, method string) string {
	m := strings.ToLower(strings.TrimSpace(method))
	var mLabel string
	switch m {
	case "ach":
		mLabel = "ACH"
	case "wire":
		mLabel = "Wire"
	case "card":
		mLabel = "Card"
	case "check":
		mLabel = "Check"
	case "stripe":
		mLabel = "Stripe"
	case "paypal":
		mLabel = "PayPal"
	case "cash":
		mLabel = "Cash"
	default:
		mLabel = strings.ToUpper(m)
	}
	if dir == "inflow" {
		if mLabel == "" {
			return "Customer receipt"
		}
		return mLabel + " receipt"
	}
	if mLabel == "" {
		return "Payment"
	}
	return mLabel + " payment"
}
