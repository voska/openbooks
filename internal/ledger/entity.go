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

// Entity represents one legal company or an ASC 810 consolidation elimination book.
type Entity struct {
	ID                   string                     `json:"id"`
	Slug                 string                     `json:"slug"`
	LegalName            string                     `json:"legal_name"`
	Country              string                     `json:"country"`
	EntityKind           domain.EntityKind          `json:"entity_kind"`
	EntityType           domain.EntityType          `json:"entity_type"`
	TaxForm              domain.TaxForm             `json:"tax_form"`
	ParentEntityID       *string                    `json:"parent_entity_id,omitempty"`
	OwnershipBPS         int                        `json:"ownership_bps"`
	ConsolidationMethod  domain.ConsolidationMethod `json:"consolidation_method"`
	FunctionalCurrency   domain.Currency            `json:"functional_currency"`
	FiscalYearStartMonth int                        `json:"fiscal_year_start_month"`
	DefaultBasis         domain.AccountingBasis     `json:"default_basis"`
	Timezone             string                     `json:"timezone"`
	CreatedAt            string                     `json:"created_at"`
}

// CreateEntityInput configures a new accounting entity.
type CreateEntityInput struct {
	Slug                 string                     `json:"slug"`
	LegalName            string                     `json:"legal_name"`
	Country              string                     `json:"country,omitempty"`
	EntityKind           domain.EntityKind          `json:"entity_kind,omitempty"`
	EntityType           domain.EntityType          `json:"entity_type,omitempty"`
	TaxForm              domain.TaxForm             `json:"tax_form,omitempty"`
	ParentSlug           string                     `json:"parent_slug,omitempty"`
	OwnershipBPS         *int                       `json:"ownership_bps,omitempty"`
	ConsolidationMethod  domain.ConsolidationMethod `json:"consolidation_method,omitempty"`
	FunctionalCurrency   domain.Currency            `json:"functional_currency,omitempty"`
	FiscalYearStartMonth int                        `json:"fiscal_year_start_month,omitempty"`
	DefaultBasis         domain.AccountingBasis     `json:"default_basis,omitempty"`
	Timezone             string                     `json:"timezone,omitempty"`
	SeedDefaultChart     bool                       `json:"seed_default_chart,omitempty"`
}

// Account is one Chart of Accounts ledger row scoped to an entity.
type Account struct {
	ID               string             `json:"id"`
	EntityID         string             `json:"entity_id"`
	Code             string             `json:"code"`
	Name             string             `json:"name"`
	AccountType      domain.AccountType `json:"account_type"`
	SubType          string             `json:"sub_type"`
	ParentID         *string            `json:"parent_id,omitempty"`
	Currency         domain.Currency    `json:"currency"`
	IsControlAccount bool               `json:"is_control_account"`
	IsSystem         bool               `json:"is_system"`
	IsActive         bool               `json:"is_active"`
	TaxLineCode      *string            `json:"tax_line_code,omitempty"`
	CreatedAt        string             `json:"created_at"`
}

// CreateAccountInput defines a new Chart of Accounts entry.
type CreateAccountInput struct {
	Code             string             `json:"code"`
	Name             string             `json:"name"`
	AccountType      domain.AccountType `json:"account_type"`
	SubType          string             `json:"sub_type,omitempty"`
	Currency         domain.Currency    `json:"currency,omitempty"`
	IsControlAccount bool               `json:"is_control_account,omitempty"`
	TaxLineCode      *string            `json:"tax_line_code,omitempty"`
}

// Dimension represents an analytical axis (e.g., class, department, project).
type Dimension struct {
	ID        string           `json:"id"`
	EntityID  string           `json:"entity_id"`
	Slug      string           `json:"slug"`
	Name      string           `json:"name"`
	Values    []DimensionValue `json:"values,omitempty"`
	CreatedAt string           `json:"created_at"`
}

// DimensionValue is one tag option within a Dimension (e.g., "Retail", "West").
type DimensionValue struct {
	ID          string `json:"id"`
	EntityID    string `json:"entity_id"`
	DimensionID string `json:"dimension_id"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	IsActive    bool   `json:"is_active"`
	CreatedAt   string `json:"created_at"`
}

// CreateEntity creates a new operating entity or consolidation elimination book
// and optionally seeds its US starter Chart of Accounts atomically.
func (s *Service) CreateEntity(ctx context.Context, actor auth.Actor, in CreateEntityInput) (Entity, error) {
	if err := actor.Authorize(auth.PermEntityWrite, ""); err != nil {
		return Entity{}, err
	}
	slug, err := domain.ValidateSlug(in.Slug)
	if err != nil {
		return Entity{}, errfmt.New(errfmt.ExitUsage, "invalid_slug", err.Error(), "Use lowercase letters, digits, hyphens, or underscores.", err)
	}
	legalName := strings.TrimSpace(in.LegalName)
	if legalName == "" {
		return Entity{}, errfmt.New(errfmt.ExitUsage, "invalid_legal_name", "legal_name is required", "", nil)
	}

	country := strings.ToUpper(strings.TrimSpace(in.Country))
	if country == "" {
		country = "US"
	}
	kind := in.EntityKind
	if kind == "" {
		kind = domain.EntityKindOperating
	}
	if !kind.Valid() {
		return Entity{}, errfmt.New(errfmt.ExitUsage, "invalid_entity_kind", fmt.Sprintf("invalid entity_kind %q", kind), "", nil)
	}
	etype := in.EntityType
	if etype == "" {
		etype = domain.EntityTypeSMLLC
	}
	if !etype.Valid() {
		return Entity{}, errfmt.New(errfmt.ExitUsage, "invalid_entity_type", fmt.Sprintf("invalid entity_type %q", etype), "", nil)
	}
	taxForm := in.TaxForm
	if taxForm == "" {
		taxForm = domain.TaxFormScheduleC
	}
	if !taxForm.Valid() {
		return Entity{}, errfmt.New(errfmt.ExitUsage, "invalid_tax_form", fmt.Sprintf("invalid tax_form %q", taxForm), "", nil)
	}
	curr := in.FunctionalCurrency
	if curr == "" {
		curr = "USD"
	}
	curr, err = domain.ParseCurrency(string(curr))
	if err != nil {
		return Entity{}, errfmt.New(errfmt.ExitUsage, "invalid_currency", err.Error(), "", err)
	}
	fyMonth := in.FiscalYearStartMonth
	if fyMonth == 0 {
		fyMonth = 1
	}
	if fyMonth < 1 || fyMonth > 12 {
		return Entity{}, errfmt.New(errfmt.ExitUsage, "invalid_fiscal_month", "fiscal_year_start_month must be 1..12", "", nil)
	}
	basis := in.DefaultBasis
	if basis == "" {
		basis = domain.BasisCash
	}
	if !basis.Valid() {
		return Entity{}, errfmt.New(errfmt.ExitUsage, "invalid_basis", fmt.Sprintf("invalid default_basis %q", basis), "", nil)
	}
	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = "America/Chicago"
	}

	ownershipBPS := 10000
	if in.OwnershipBPS != nil {
		ownershipBPS = *in.OwnershipBPS
	}
	if ownershipBPS < 0 || ownershipBPS > 10000 {
		return Entity{}, errfmt.New(errfmt.ExitUsage, "invalid_ownership", "ownership_bps must be 0..10000", "", nil)
	}

	consolidation := in.ConsolidationMethod
	if consolidation == "" {
		if in.ParentSlug != "" {
			consolidation = domain.ConsolidationFull
		} else {
			consolidation = domain.ConsolidationNone
		}
	}
	if !consolidation.Valid() {
		return Entity{}, errfmt.New(errfmt.ExitUsage, "invalid_consolidation", fmt.Sprintf("invalid consolidation_method %q", consolidation), "", nil)
	}

	var parentID *string
	if strings.TrimSpace(in.ParentSlug) != "" {
		parent, pErr := s.getEntityBySlug(ctx, s.db.SQL, strings.TrimSpace(in.ParentSlug))
		if pErr != nil {
			return Entity{}, errfmt.New(errfmt.ExitNotFound, "parent_entity_not_found", fmt.Sprintf("parent entity %q not found", in.ParentSlug), "", pErr)
		}
		parentID = &parent.ID
	}

	now := time.Now().UTC().Format(time.RFC3339)
	ent := Entity{
		ID:                   domain.NewID().String(),
		Slug:                 slug,
		LegalName:            legalName,
		Country:              country,
		EntityKind:           kind,
		EntityType:           etype,
		TaxForm:              taxForm,
		ParentEntityID:       parentID,
		OwnershipBPS:         ownershipBPS,
		ConsolidationMethod:  consolidation,
		FunctionalCurrency:   curr,
		FiscalYearStartMonth: fyMonth,
		DefaultBasis:         basis,
		Timezone:             tz,
		CreatedAt:            now,
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO entities
			(id, slug, legal_name, country, entity_kind, entity_type, tax_form, parent_entity_id, ownership_bps, consolidation_method, functional_currency, fiscal_year_start_month, default_basis, timezone, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, q,
			ent.ID, ent.Slug, ent.LegalName, ent.Country, string(ent.EntityKind), string(ent.EntityType),
			string(ent.TaxForm), ent.ParentEntityID, ent.OwnershipBPS, string(ent.ConsolidationMethod),
			string(ent.FunctionalCurrency), ent.FiscalYearStartMonth, string(ent.DefaultBasis), ent.Timezone, ent.CreatedAt,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert entity: %w", err))
		}

		if in.SeedDefaultChart {
			acctQ := s.db.Rebind(`INSERT INTO accounts
				(id, entity_id, code, name, account_type, sub_type, currency, is_control_account, is_system, is_active, tax_line_code, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`)
			for _, tpl := range DefaultChartTemplate(ent.EntityKind, ent.TaxForm) {
				var taxCode *string
				if tpl.TaxLineCode != "" {
					v := tpl.TaxLineCode
					taxCode = &v
				}
				if _, err := tx.ExecContext(ctx, acctQ,
					domain.NewID().String(), ent.ID, tpl.Code, tpl.Name, string(tpl.Type), tpl.SubType,
					string(ent.FunctionalCurrency), boolInt(tpl.IsControlAccount), boolInt(tpl.IsSystem), taxCode, now,
				); err != nil {
					return mapDBErr(fmt.Errorf("seed account %s: %w", tpl.Code, err))
				}
			}
		}

		if _, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "entity.create", "entity", ent.ID, nil, ent); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return Entity{}, err
	}
	return ent, nil
}

// GetEntity fetches one entity by slug after RBAC authorization.
func (s *Service) GetEntity(ctx context.Context, actor auth.Actor, slug string) (Entity, error) {
	if err := actor.Authorize(auth.PermEntityRead, slug); err != nil {
		return Entity{}, err
	}
	return s.getEntityBySlug(ctx, s.db.SQL, slug)
}

// ListEntities lists all entities visible to actor.
func (s *Service) ListEntities(ctx context.Context, actor auth.Actor) ([]Entity, error) {
	if err := actor.Authorize(auth.PermEntityRead, ""); err != nil {
		return nil, err
	}
	rows, err := s.db.SQL.QueryContext(ctx, `SELECT id, slug, legal_name, country, entity_kind, entity_type, tax_form,
		parent_entity_id, ownership_bps, consolidation_method, functional_currency, fiscal_year_start_month,
		default_basis, timezone, created_at
		FROM entities ORDER BY slug`)
	if err != nil {
		return nil, fmt.Errorf("list entities: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Entity, 0)
	for rows.Next() {
		ent, err := scanEntity(rows)
		if err != nil {
			return nil, err
		}
		if err := actor.Authorize(auth.PermEntityRead, ent.Slug); err != nil {
			continue
		}
		out = append(out, ent)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate entities: %w", err)
	}
	return out, nil
}

// CreateAccount adds a Chart of Accounts row to an entity.
func (s *Service) CreateAccount(ctx context.Context, actor auth.Actor, entitySlug string, in CreateAccountInput) (Account, error) {
	if err := actor.Authorize(auth.PermAccountWrite, entitySlug); err != nil {
		return Account{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Account{}, err
	}
	code := strings.TrimSpace(in.Code)
	name := strings.TrimSpace(in.Name)
	if code == "" || name == "" {
		return Account{}, errfmt.New(errfmt.ExitUsage, "invalid_account", "code and name are required", "", nil)
	}
	if !in.AccountType.Valid() {
		return Account{}, errfmt.New(errfmt.ExitUsage, "invalid_account_type", fmt.Sprintf("invalid account_type %q", in.AccountType), "", nil)
	}
	curr := in.Currency
	if curr == "" {
		curr = ent.FunctionalCurrency
	}
	curr, err = domain.ParseCurrency(string(curr))
	if err != nil {
		return Account{}, errfmt.New(errfmt.ExitUsage, "invalid_currency", err.Error(), "", err)
	}
	subType := strings.TrimSpace(in.SubType)
	if subType == "" {
		subType = "other"
	}

	acct := Account{
		ID:               domain.NewID().String(),
		EntityID:         ent.ID,
		Code:             code,
		Name:             name,
		AccountType:      in.AccountType,
		SubType:          subType,
		Currency:         curr,
		IsControlAccount: in.IsControlAccount,
		IsActive:         true,
		TaxLineCode:      in.TaxLineCode,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO accounts
			(id, entity_id, code, name, account_type, sub_type, currency, is_control_account, is_system, is_active, tax_line_code, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 1, ?, ?)`)
		if _, err := tx.ExecContext(ctx, q,
			acct.ID, acct.EntityID, acct.Code, acct.Name, string(acct.AccountType), acct.SubType,
			string(acct.Currency), boolInt(acct.IsControlAccount), acct.TaxLineCode, acct.CreatedAt,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert account: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "account.create", "account", acct.ID, nil, acct)
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return acct, nil
}

// ListAccounts returns the entity's Chart of Accounts ordered by account code.
func (s *Service) ListAccounts(ctx context.Context, actor auth.Actor, entitySlug string, includeInactive bool) ([]Account, error) {
	if err := actor.Authorize(auth.PermAccountRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	query := `SELECT id, entity_id, code, name, account_type, sub_type, parent_id, currency, is_control_account, is_system, is_active, tax_line_code, created_at
		FROM accounts WHERE entity_id = ?`
	if !includeInactive {
		query += ` AND is_active = 1`
	}
	query += ` ORDER BY code`

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(query), ent.ID)
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Account, 0)
	for rows.Next() {
		acct, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, acct)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate accounts: %w", err)
	}
	return out, nil
}

// UpdateAccountTaxMap assigns or clears an IRS/GAAP tax line code on an account.
func (s *Service) UpdateAccountTaxMap(ctx context.Context, actor auth.Actor, entitySlug, accountCode string, taxLineCode *string) (Account, error) {
	if err := actor.Authorize(auth.PermAccountWrite, entitySlug); err != nil {
		return Account{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Account{}, err
	}
	before, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, accountCode)
	if err != nil {
		return Account{}, err
	}
	after := before
	after.TaxLineCode = taxLineCode

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`UPDATE accounts SET tax_line_code = ? WHERE id = ? AND entity_id = ?`)
		if _, err := tx.ExecContext(ctx, q, taxLineCode, before.ID, ent.ID); err != nil {
			return mapDBErr(fmt.Errorf("update account tax map: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "account.tax_map", "account", before.ID, before, after)
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return after, nil
}

// ArchiveAccount marks a non-system account inactive without deleting historical lines.
func (s *Service) ArchiveAccount(ctx context.Context, actor auth.Actor, entitySlug, accountCode string) (Account, error) {
	if err := actor.Authorize(auth.PermAccountWrite, entitySlug); err != nil {
		return Account{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Account{}, err
	}
	before, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, accountCode)
	if err != nil {
		return Account{}, err
	}
	if before.IsSystem {
		return Account{}, errfmt.New(errfmt.ExitInvariantViolation, "system_account", fmt.Sprintf("system account %q cannot be archived", accountCode), "", nil)
	}
	after := before
	after.IsActive = false

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`UPDATE accounts SET is_active = 0 WHERE id = ? AND entity_id = ?`)
		if _, err := tx.ExecContext(ctx, q, before.ID, ent.ID); err != nil {
			return mapDBErr(fmt.Errorf("archive account: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "account.archive", "account", before.ID, before, after)
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return after, nil
}

// CreateDimension creates a reporting dimension axis (e.g., "class", "department").
func (s *Service) CreateDimension(ctx context.Context, actor auth.Actor, entitySlug, slug, name string) (Dimension, error) {
	if err := actor.Authorize(auth.PermDimensionWrite, entitySlug); err != nil {
		return Dimension{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Dimension{}, err
	}
	cleanSlug, err := domain.ValidateSlug(slug)
	if err != nil {
		return Dimension{}, errfmt.New(errfmt.ExitUsage, "invalid_slug", err.Error(), "", err)
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return Dimension{}, errfmt.New(errfmt.ExitUsage, "invalid_name", "dimension name is required", "", nil)
	}
	dim := Dimension{
		ID:        domain.NewID().String(),
		EntityID:  ent.ID,
		Slug:      cleanSlug,
		Name:      cleanName,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO dimensions (id, entity_id, slug, name, created_at) VALUES (?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, q, dim.ID, dim.EntityID, dim.Slug, dim.Name, dim.CreatedAt); err != nil {
			return mapDBErr(fmt.Errorf("insert dimension: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "dimension.create", "dimension", dim.ID, nil, dim)
		return err
	})
	if err != nil {
		return Dimension{}, err
	}
	return dim, nil
}

// CreateDimensionValue adds a tag option to an existing dimension.
func (s *Service) CreateDimensionValue(ctx context.Context, actor auth.Actor, entitySlug, dimSlug, code, name string) (DimensionValue, error) {
	if err := actor.Authorize(auth.PermDimensionWrite, entitySlug); err != nil {
		return DimensionValue{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return DimensionValue{}, err
	}
	var dimID string
	err = s.db.SQL.QueryRowContext(ctx, s.db.Rebind(`SELECT id FROM dimensions WHERE entity_id = ? AND slug = ?`), ent.ID, dimSlug).Scan(&dimID)
	if errors.Is(err, sql.ErrNoRows) {
		return DimensionValue{}, errfmt.New(errfmt.ExitNotFound, "dimension_not_found", fmt.Sprintf("dimension %q not found", dimSlug), "", err)
	}
	if err != nil {
		return DimensionValue{}, fmt.Errorf("lookup dimension: %w", err)
	}
	cleanCode, err := domain.ValidateSlug(code)
	if err != nil {
		return DimensionValue{}, errfmt.New(errfmt.ExitUsage, "invalid_code", err.Error(), "", err)
	}
	val := DimensionValue{
		ID:          domain.NewID().String(),
		EntityID:    ent.ID,
		DimensionID: dimID,
		Code:        cleanCode,
		Name:        strings.TrimSpace(name),
		IsActive:    true,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	if val.Name == "" {
		val.Name = cleanCode
	}
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO dimension_values (id, entity_id, dimension_id, code, name, is_active, created_at) VALUES (?, ?, ?, ?, ?, 1, ?)`)
		if _, err := tx.ExecContext(ctx, q, val.ID, val.EntityID, val.DimensionID, val.Code, val.Name, val.CreatedAt); err != nil {
			return mapDBErr(fmt.Errorf("insert dimension value: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "dimension_value.create", "dimension_value", val.ID, nil, val)
		return err
	})
	if err != nil {
		return DimensionValue{}, err
	}
	return val, nil
}

// ListDimensions returns all dimensions and their values for an entity.
func (s *Service) ListDimensions(ctx context.Context, actor auth.Actor, entitySlug string) ([]Dimension, error) {
	if err := actor.Authorize(auth.PermAccountRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(`SELECT id, entity_id, slug, name, created_at FROM dimensions WHERE entity_id = ? ORDER BY slug`), ent.ID)
	if err != nil {
		return nil, fmt.Errorf("list dimensions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	dims := make([]Dimension, 0)
	byID := map[string]int{}
	for rows.Next() {
		var d Dimension
		if err := rows.Scan(&d.ID, &d.EntityID, &d.Slug, &d.Name, &d.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan dimension: %w", err)
		}
		byID[d.ID] = len(dims)
		dims = append(dims, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate dimensions: %w", err)
	}

	vRows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(`SELECT id, entity_id, dimension_id, code, name, is_active, created_at FROM dimension_values WHERE entity_id = ? ORDER BY code`), ent.ID)
	if err != nil {
		return nil, fmt.Errorf("list dimension values: %w", err)
	}
	defer func() { _ = vRows.Close() }()

	for vRows.Next() {
		var v DimensionValue
		var active int
		if err := vRows.Scan(&v.ID, &v.EntityID, &v.DimensionID, &v.Code, &v.Name, &active, &v.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan dimension value: %w", err)
		}
		v.IsActive = active == 1
		if idx, ok := byID[v.DimensionID]; ok {
			dims[idx].Values = append(dims[idx].Values, v)
		}
	}
	if err := vRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate dimension values: %w", err)
	}
	return dims, nil
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Service) getEntityBySlug(ctx context.Context, q queryRower, slug string) (Entity, error) {
	sqlStr := s.db.Rebind(`SELECT id, slug, legal_name, country, entity_kind, entity_type, tax_form,
		parent_entity_id, ownership_bps, consolidation_method, functional_currency, fiscal_year_start_month,
		default_basis, timezone, created_at
		FROM entities WHERE slug = ?`)
	row := q.QueryRowContext(ctx, sqlStr, slug)
	ent, err := scanEntity(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Entity{}, errfmt.New(errfmt.ExitNotFound, "entity_not_found", fmt.Sprintf("entity %q not found", slug), "Run `books entity list` to see available entities.", err)
	}
	if err != nil {
		return Entity{}, fmt.Errorf("lookup entity %q: %w", slug, err)
	}
	return ent, nil
}

func (s *Service) getAccountByCode(ctx context.Context, q queryRower, entityID, code string) (Account, error) {
	sqlStr := s.db.Rebind(`SELECT id, entity_id, code, name, account_type, sub_type, parent_id, currency, is_control_account, is_system, is_active, tax_line_code, created_at
		FROM accounts WHERE entity_id = ? AND code = ?`)
	acct, err := scanAccount(q.QueryRowContext(ctx, sqlStr, entityID, code))
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, errfmt.New(errfmt.ExitNotFound, "account_not_found", fmt.Sprintf("account code %q not found", code), "Run `books account list` to inspect the chart of accounts.", err)
	}
	if err != nil {
		return Account{}, fmt.Errorf("lookup account %q: %w", code, err)
	}
	return acct, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanEntity(sc scanner) (Entity, error) {
	var (
		ent                                                  Entity
		kind, etype, taxForm, consolidation, currency, basis string
		parentID                                             sql.NullString
	)
	if err := sc.Scan(
		&ent.ID, &ent.Slug, &ent.LegalName, &ent.Country, &kind, &etype, &taxForm,
		&parentID, &ent.OwnershipBPS, &consolidation, &currency, &ent.FiscalYearStartMonth,
		&basis, &ent.Timezone, &ent.CreatedAt,
	); err != nil {
		return Entity{}, fmt.Errorf("scan entity: %w", err)
	}
	ent.EntityKind = domain.EntityKind(kind)
	ent.EntityType = domain.EntityType(etype)
	ent.TaxForm = domain.TaxForm(taxForm)
	ent.ConsolidationMethod = domain.ConsolidationMethod(consolidation)
	ent.FunctionalCurrency = domain.Currency(currency)
	ent.DefaultBasis = domain.AccountingBasis(basis)
	if parentID.Valid {
		v := parentID.String
		ent.ParentEntityID = &v
	}
	return ent, nil
}

func scanAccount(sc scanner) (Account, error) {
	var (
		a                           Account
		acctType, curr              string
		parentID, taxCode           sql.NullString
		isControl, isSystem, active int
	)
	if err := sc.Scan(
		&a.ID, &a.EntityID, &a.Code, &a.Name, &acctType, &a.SubType, &parentID, &curr,
		&isControl, &isSystem, &active, &taxCode, &a.CreatedAt,
	); err != nil {
		return Account{}, fmt.Errorf("scan account: %w", err)
	}
	a.AccountType = domain.AccountType(acctType)
	a.Currency = domain.Currency(curr)
	a.IsControlAccount = isControl == 1
	a.IsSystem = isSystem == 1
	a.IsActive = active == 1
	if parentID.Valid {
		v := parentID.String
		a.ParentID = &v
	}
	if taxCode.Valid {
		v := taxCode.String
		a.TaxLineCode = &v
	}
	return a, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
