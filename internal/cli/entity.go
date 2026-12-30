package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

// EntityCmd manages legal entities and ASC 810 subsidiary/elimination books.
type EntityCmd struct {
	Create EntityCreateCmd `cmd:"" help:"Create a new entity (optionally seeding a starter IRS-mapped Chart of Accounts)."`
	List   EntityListCmd   `cmd:"" help:"List all entities."`
	Show   EntityShowCmd   `cmd:"" help:"Show details for one entity."`
}

// EntityCreateCmd creates an entity.
type EntityCreateCmd struct {
	Slug          string `arg:"" help:"Entity slug (e.g., example-studio, example-holdings, example-services)."`
	Name          string `required:"" help:"Legal company name."`
	Country       string `default:"US" help:"2-letter country code."`
	Kind          string `default:"operating" enum:"operating,elimination" help:"operating or elimination."`
	Type          string `default:"smllc" enum:"smllc,ccorp,scorp,partnership,nonprofit,individual" help:"Entity legal structure."`
	TaxForm       string `name:"tax-form" default:"schedule_c" enum:"schedule_c,1120,1120s,1065,disregarded_sub,none" help:"IRS tax form."`
	Parent        string `help:"Parent entity slug for subsidiaries or elimination books."`
	OwnershipBPS  int    `name:"ownership-bps" default:"10000" help:"Ownership percentage in basis points (10000 = 100%)."`
	Consolidation string `default:"" help:"Consolidation method (full, equity, none)."`
	Currency      string `default:"USD" help:"ISO-4217 functional currency."`
	FYStartMonth  int    `name:"fy-start-month" default:"1" help:"Fiscal year start month (1..12)."`
	Basis         string `default:"cash" enum:"cash,accrual" help:"Default reporting basis."`
	Timezone      string `default:"America/Chicago" help:"IANA timezone."`
	SeedChart     bool   `name:"seed-chart" default:"true" negatable:"" help:"Seed a default US GAAP / IRS starter Chart of Accounts."`
}

// Run executes `books entity create`.
func (c *EntityCreateCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	own := c.OwnershipBPS
	ent, err := b.CreateEntity(ctx, ledger.CreateEntityInput{
		Slug:                 c.Slug,
		LegalName:            c.Name,
		Country:              c.Country,
		EntityKind:           domain.EntityKind(c.Kind),
		EntityType:           domain.EntityType(c.Type),
		TaxForm:              domain.TaxForm(c.TaxForm),
		ParentSlug:           c.Parent,
		OwnershipBPS:         &own,
		ConsolidationMethod:  domain.ConsolidationMethod(c.Consolidation),
		FunctionalCurrency:   domain.Currency(c.Currency),
		FiscalYearStartMonth: c.FYStartMonth,
		DefaultBasis:         domain.AccountingBasis(c.Basis),
		Timezone:             c.Timezone,
		SeedDefaultChart:     c.SeedChart,
	})
	if err != nil {
		return err
	}
	rows := [][]string{
		{"id", ent.ID},
		{"slug", ent.Slug},
		{"legal_name", ent.LegalName},
		{"kind", string(ent.EntityKind)},
		{"type", string(ent.EntityType)},
		{"tax_form", string(ent.TaxForm)},
		{"currency", string(ent.FunctionalCurrency)},
		{"basis", string(ent.DefaultBasis)},
	}
	return emitResult(g, "entity create", ent.Slug, ent, []string{"FIELD", "VALUE"}, rows)
}

// EntityListCmd lists all entities.
type EntityListCmd struct{}

// Run executes `books entity list`.
func (c *EntityListCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, _, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	list, err := b.ListEntities(ctx)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, e := range list {
		rows = append(rows, []string{
			e.Slug, e.LegalName, string(e.EntityKind), string(e.TaxForm),
			string(e.FunctionalCurrency), string(e.DefaultBasis), string(e.ConsolidationMethod),
		})
	}
	return emitResult(g, "entity list", "", list, []string{"SLUG", "LEGAL NAME", "KIND", "TAX FORM", "CCY", "BASIS", "CONSOLIDATION"}, rows)
}

// EntityShowCmd retrieves one entity.
type EntityShowCmd struct {
	Slug string `arg:"" optional:"" help:"Entity slug (defaults to --entity / profile)."`
}

// Run executes `books entity show`.
func (c *EntityShowCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	slug, err := g.requireEntity(target, c.Slug)
	if err != nil {
		return err
	}
	ent, err := b.GetEntity(ctx, slug)
	if err != nil {
		return err
	}
	rows := [][]string{
		{"id", ent.ID},
		{"slug", ent.Slug},
		{"legal_name", ent.LegalName},
		{"kind", string(ent.EntityKind)},
		{"type", string(ent.EntityType)},
		{"tax_form", string(ent.TaxForm)},
		{"currency", string(ent.FunctionalCurrency)},
		{"basis", string(ent.DefaultBasis)},
		{"ownership_bps", strconv.Itoa(ent.OwnershipBPS)},
		{"consolidation", string(ent.ConsolidationMethod)},
	}
	return emitResult(g, "entity show", ent.Slug, ent, []string{"FIELD", "VALUE"}, rows)
}

// AccountCmd manages Chart of Accounts entries.
type AccountCmd struct {
	Create  AccountCreateCmd  `cmd:"" help:"Add an account to an entity's Chart of Accounts."`
	List    AccountListCmd    `cmd:"" help:"List Chart of Accounts for an entity."`
	TaxMap  AccountTaxMapCmd  `cmd:"" name:"tax-map" help:"Assign or clear an IRS/GAAP tax line code."`
	Archive AccountArchiveCmd `cmd:"" help:"Archive a non-system account."`
}

// AccountCreateCmd adds an account.
type AccountCreateCmd struct {
	Code     string `arg:"" help:"Account code (e.g., 6150)."`
	Name     string `required:"" help:"Account display name."`
	Type     string `required:"" enum:"asset,liability,equity,revenue,expense" help:"Account type."`
	SubType  string `name:"sub-type" default:"other" help:"Account sub-type."`
	Currency string `help:"ISO-4217 currency (defaults to entity functional currency)."`
	Control  bool   `help:"Mark as subledger control account."`
	TaxLine  string `name:"tax-line" help:"Optional IRS/GAAP tax line code."`
}

// Run executes `books account create`.
func (c *AccountCreateCmd) Run(g *Globals) error {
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
	var taxPtr *string
	if strings.TrimSpace(c.TaxLine) != "" {
		v := strings.TrimSpace(c.TaxLine)
		taxPtr = &v
	}
	acct, err := b.CreateAccount(ctx, entitySlug, ledger.CreateAccountInput{
		Code:             c.Code,
		Name:             c.Name,
		AccountType:      domain.AccountType(c.Type),
		SubType:          c.SubType,
		Currency:         domain.Currency(c.Currency),
		IsControlAccount: c.Control,
		TaxLineCode:      taxPtr,
	})
	if err != nil {
		return err
	}
	rows := [][]string{{acct.Code, acct.Name, string(acct.AccountType), acct.SubType, string(acct.Currency), derefStr(acct.TaxLineCode)}}
	return emitResult(g, "account create", entitySlug, acct, []string{"CODE", "NAME", "TYPE", "SUBTYPE", "CCY", "TAX LINE"}, rows)
}

// AccountListCmd lists accounts.
type AccountListCmd struct {
	IncludeInactive bool `name:"include-inactive" help:"Include archived accounts."`
}

// Run executes `books account list`.
func (c *AccountListCmd) Run(g *Globals) error {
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
	accts, err := b.ListAccounts(ctx, entitySlug, c.IncludeInactive)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(accts))
	for _, a := range accts {
		rows = append(rows, []string{
			a.Code, a.Name, string(a.AccountType), a.SubType, string(a.Currency), derefStr(a.TaxLineCode), fmt.Sprintf("%t", a.IsActive),
		})
	}
	return emitResult(g, "account list", entitySlug, accts, []string{"CODE", "NAME", "TYPE", "SUBTYPE", "CCY", "TAX LINE", "ACTIVE"}, rows)
}

// AccountTaxMapCmd updates an account's tax line code.
type AccountTaxMapCmd struct {
	Code    string `arg:"" help:"Account code."`
	TaxLine string `name:"tax-line" help:"IRS/GAAP tax line code (empty to clear)."`
}

// Run executes `books account tax-map`.
func (c *AccountTaxMapCmd) Run(g *Globals) error {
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
	var ptr *string
	if strings.TrimSpace(c.TaxLine) != "" {
		v := strings.TrimSpace(c.TaxLine)
		ptr = &v
	}
	acct, err := b.UpdateAccountTaxMap(ctx, entitySlug, c.Code, ptr)
	if err != nil {
		return err
	}
	rows := [][]string{{acct.Code, acct.Name, derefStr(acct.TaxLineCode)}}
	return emitResult(g, "account tax-map", entitySlug, acct, []string{"CODE", "NAME", "TAX LINE"}, rows)
}

// AccountArchiveCmd archives a non-system account.
type AccountArchiveCmd struct {
	Code string `arg:"" help:"Account code to archive."`
}

// Run executes `books account archive`.
func (c *AccountArchiveCmd) Run(g *Globals) error {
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
	acct, err := b.ArchiveAccount(ctx, entitySlug, c.Code)
	if err != nil {
		return err
	}
	rows := [][]string{{acct.Code, acct.Name, fmt.Sprintf("%t", acct.IsActive)}}
	return emitResult(g, "account archive", entitySlug, acct, []string{"CODE", "NAME", "ACTIVE"}, rows)
}

// DimensionCmd manages reporting dimensions (Class, Department, Project).
type DimensionCmd struct {
	Create   DimensionCreateCmd   `cmd:"" help:"Create a dimension axis."`
	AddValue DimensionAddValueCmd `cmd:"" name:"add-value" help:"Add a value to a dimension."`
	List     DimensionListCmd     `cmd:"" help:"List dimensions and values."`
}

// DimensionCreateCmd creates a dimension.
type DimensionCreateCmd struct {
	Slug string `arg:"" help:"Dimension slug (e.g., class, department)."`
	Name string `required:"" help:"Dimension display name."`
}

// Run executes `books dimension create`.
func (c *DimensionCreateCmd) Run(g *Globals) error {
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
	dim, err := b.CreateDimension(ctx, entitySlug, c.Slug, c.Name)
	if err != nil {
		return err
	}
	return emitResult(g, "dimension create", entitySlug, dim, []string{"SLUG", "NAME"}, [][]string{{dim.Slug, dim.Name}})
}

// DimensionAddValueCmd adds a tag value to a dimension.
type DimensionAddValueCmd struct {
	Dimension string `arg:"" help:"Dimension slug."`
	Code      string `arg:"" help:"Value code slug (e.g., retail, west)."`
	Name      string `help:"Human-readable display name."`
}

// Run executes `books dimension add-value`.
func (c *DimensionAddValueCmd) Run(g *Globals) error {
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
	val, err := b.CreateDimensionValue(ctx, entitySlug, c.Dimension, c.Code, c.Name)
	if err != nil {
		return err
	}
	return emitResult(g, "dimension add-value", entitySlug, val, []string{"DIMENSION", "CODE", "NAME"}, [][]string{{c.Dimension, val.Code, val.Name}})
}

// DimensionListCmd lists dimensions and values.
type DimensionListCmd struct{}

// Run executes `books dimension list`.
func (c *DimensionListCmd) Run(g *Globals) error {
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
	dims, err := b.ListDimensions(ctx, entitySlug)
	if err != nil {
		return err
	}
	rows := make([][]string, 0)
	for _, d := range dims {
		vals := make([]string, 0, len(d.Values))
		for _, v := range d.Values {
			vals = append(vals, v.Code)
		}
		rows = append(rows, []string{d.Slug, d.Name, strings.Join(vals, ", ")})
	}
	return emitResult(g, "dimension list", entitySlug, dims, []string{"SLUG", "NAME", "VALUES"}, rows)
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
