package ledger

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

// TrialBalanceRow represents one account's cumulative debit, credit, and net balance.
type TrialBalanceRow struct {
	Code        string              `json:"code"`
	Name        string              `json:"name"`
	AccountType domain.AccountType  `json:"account_type"`
	SubType     string              `json:"sub_type"`
	TaxLineCode *string             `json:"tax_line_code,omitempty"`
	Debit       domain.MoneyDisplay `json:"debit"`
	Credit      domain.MoneyDisplay `json:"credit"`
	Net         domain.MoneyDisplay `json:"net"` // Signed in account's normal balance direction.
}

// TrialBalanceReport is a point-in-time standalone trial balance for one entity.
type TrialBalanceReport struct {
	EntitySlug       string              `json:"entity_slug"`
	AsOf             string              `json:"as_of"`
	Currency         domain.Currency     `json:"currency"`
	ExcludeAdjusting bool                `json:"exclude_adjusting"`
	Balanced         bool                `json:"balanced"`
	TotalDebit       domain.MoneyDisplay `json:"total_debit"`
	TotalCredit      domain.MoneyDisplay `json:"total_credit"`
	Accounts         []TrialBalanceRow   `json:"accounts"`
}

// ConsolidatedRow is one row in the ASC 810 4-column CPA consolidating workpaper:
// Parent | Subsidiaries | Eliminations | Consolidated (all in Parent's functional currency).
type ConsolidatedRow struct {
	Code         string              `json:"code"`
	Name         string              `json:"name"`
	AccountType  domain.AccountType  `json:"account_type"`
	Parent       domain.MoneyDisplay `json:"parent"`
	Subsidiaries domain.MoneyDisplay `json:"subsidiaries"`
	Eliminations domain.MoneyDisplay `json:"eliminations"`
	Consolidated domain.MoneyDisplay `json:"consolidated"`
}

// ConsolidatedTrialBalanceReport presents the 4-column GAAP ASC 810 consolidating workpaper.
type ConsolidatedTrialBalanceReport struct {
	ParentSlug           string              `json:"parent_slug"`
	SubsidiarySlugs      []string            `json:"subsidiary_slugs"`
	EliminationSlugs     []string            `json:"elimination_slugs,omitempty"`
	AsOf                 string              `json:"as_of"`
	Currency             domain.Currency     `json:"currency"`
	AutoEliminated       bool                `json:"auto_eliminated"`
	ParentBalanced       bool                `json:"parent_balanced"`
	SubsidiariesBalanced bool                `json:"subsidiaries_balanced"`
	EliminationsBalanced bool                `json:"eliminations_balanced"`
	Balanced             bool                `json:"balanced"`
	ParentDiff           domain.MoneyDisplay `json:"parent_diff"`
	SubsidiariesDiff     domain.MoneyDisplay `json:"subsidiaries_diff"`
	EliminationsDiff     domain.MoneyDisplay `json:"eliminations_diff"`
	ConsolidatedDiff     domain.MoneyDisplay `json:"consolidated_diff"`
	TotalDebit           domain.MoneyDisplay `json:"total_debit"`
	TotalCredit          domain.MoneyDisplay `json:"total_credit"`
	Rows                 []ConsolidatedRow   `json:"rows"`
}

// TrialBalance computes a deterministic Trial Balance through asOfDate (inclusive).
func (s *Service) TrialBalance(ctx context.Context, actor auth.Actor, entitySlug, asOfDate string, excludeAdjusting bool) (TrialBalanceReport, error) {
	if err := actor.Authorize(auth.PermReportRead, entitySlug); err != nil {
		return TrialBalanceReport{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return TrialBalanceReport{}, err
	}
	if asOfDate == "" {
		asOfDate = domain.TodayUTC().String()
	}
	if _, err := domain.ParseDate(asOfDate); err != nil {
		return TrialBalanceReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "Use YYYY-MM-DD.", err)
	}

	return s.trialBalanceForEntity(ctx, ent, asOfDate, excludeAdjusting, nil)
}

func (s *Service) trialBalanceForEntity(ctx context.Context, ent Entity, asOfDate string, excludeAdjusting bool, eliminateWithinGroup []string) (TrialBalanceReport, error) {
	// Use explicit je.id IS NOT NULL inside SUM(CASE ...) so filtered-out entries don't leak into totals.
	safeQuery := `
SELECT
    a.code,
    a.name,
    a.account_type,
    a.sub_type,
    a.tax_line_code,
    COALESCE(SUM(CASE WHEN je.id IS NOT NULL AND jl.direction = 'debit' THEN jl.functional_amount_minor ELSE 0 END), 0) AS debit_total,
    COALESCE(SUM(CASE WHEN je.id IS NOT NULL AND jl.direction = 'credit' THEN jl.functional_amount_minor ELSE 0 END), 0) AS credit_total
FROM accounts a
LEFT JOIN journal_lines jl ON jl.account_id = a.id
LEFT JOIN journal_entries je ON je.id = jl.journal_entry_id
    AND je.status = 'posted'
    AND je.entry_date <= ?`
	args := []any{asOfDate}
	if excludeAdjusting {
		safeQuery += ` AND je.is_adjusting = 0`
	}
	if len(eliminateWithinGroup) > 0 {
		placeholders := strings.TrimRight(strings.Repeat("?,", len(eliminateWithinGroup)), ",")
		// Only eliminate intercompany pairs whose every posted leg belongs to this consolidation group
		// (e.g., Example Holdings <-> Example Services eliminates, while Example Holdings <-> external related-party Example Studio stays).
		safeQuery += fmt.Sprintf(` AND NOT (
			je.intercompany_pair_id IS NOT NULL
			AND NOT EXISTS (
				SELECT 1 FROM journal_entries je2
				WHERE je2.intercompany_pair_id = je.intercompany_pair_id
				  AND je2.status = 'posted'
				  AND je2.entity_id NOT IN (%s)
			)
		)`, placeholders)
		for _, id := range eliminateWithinGroup {
			args = append(args, id)
		}
	}
	safeQuery += `
WHERE a.entity_id = ?
GROUP BY a.id, a.code, a.name, a.account_type, a.sub_type, a.tax_line_code
HAVING COALESCE(SUM(CASE WHEN je.id IS NOT NULL THEN jl.functional_amount_minor ELSE 0 END), 0) > 0
ORDER BY a.code`
	args = append(args, ent.ID)

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(safeQuery), args...)
	if err != nil {
		return TrialBalanceReport{}, fmt.Errorf("query trial balance: %w", err)
	}
	defer func() { _ = rows.Close() }()

	rep := TrialBalanceReport{
		EntitySlug:       ent.Slug,
		AsOf:             asOfDate,
		Currency:         ent.FunctionalCurrency,
		ExcludeAdjusting: excludeAdjusting,
		Accounts:         make([]TrialBalanceRow, 0),
	}
	var sumDr, sumCr int64
	for rows.Next() {
		var (
			code, name, acctTypeStr, subType string
			taxCode                          *string
			drMinor, crMinor                 int64
		)
		if err := rows.Scan(&code, &name, &acctTypeStr, &subType, &taxCode, &drMinor, &crMinor); err != nil {
			return TrialBalanceReport{}, fmt.Errorf("scan trial balance row: %w", err)
		}
		aType := domain.AccountType(acctTypeStr)
		netMinor := drMinor - crMinor
		if aType.NormalBalance() == domain.DirectionCredit {
			netMinor = crMinor - drMinor
		}
		drDisp, _ := domain.Money{AmountMinor: drMinor, Currency: ent.FunctionalCurrency}.Display()
		crDisp, _ := domain.Money{AmountMinor: crMinor, Currency: ent.FunctionalCurrency}.Display()
		netDisp, _ := domain.Money{AmountMinor: netMinor, Currency: ent.FunctionalCurrency}.Display()

		rep.Accounts = append(rep.Accounts, TrialBalanceRow{
			Code:        code,
			Name:        name,
			AccountType: aType,
			SubType:     subType,
			TaxLineCode: taxCode,
			Debit:       drDisp,
			Credit:      crDisp,
			Net:         netDisp,
		})
		sumDr += drMinor
		sumCr += crMinor
	}
	if err := rows.Err(); err != nil {
		return TrialBalanceReport{}, fmt.Errorf("iterate trial balance: %w", err)
	}

	rep.Balanced = sumDr == sumCr
	rep.TotalDebit, _ = domain.Money{AmountMinor: sumDr, Currency: ent.FunctionalCurrency}.Display()
	rep.TotalCredit, _ = domain.Money{AmountMinor: sumCr, Currency: ent.FunctionalCurrency}.Display()
	return rep, nil
}

// ConsolidatedTrialBalance builds the 4-column ASC 810 CPA workpaper across a parent
// entity, all full-consolidation subsidiaries (e.g., Example Services under Example Holdings),
// dedicated elimination books, and optional automatic intercompany pair elimination.
func (s *Service) ConsolidatedTrialBalance(ctx context.Context, actor auth.Actor, parentSlug, asOfDate string, eliminate bool) (ConsolidatedTrialBalanceReport, error) {
	if err := actor.Authorize(auth.PermReportRead, parentSlug); err != nil {
		return ConsolidatedTrialBalanceReport{}, err
	}
	parent, err := s.getEntityBySlug(ctx, s.db.SQL, parentSlug)
	if err != nil {
		return ConsolidatedTrialBalanceReport{}, err
	}
	if asOfDate == "" {
		asOfDate = domain.TodayUTC().String()
	}
	if _, err := domain.ParseDate(asOfDate); err != nil {
		return ConsolidatedTrialBalanceReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}

	// Find all child entities (operating subsidiaries + elimination books).
	childRows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(`SELECT id, slug, legal_name, country, entity_kind, entity_type, tax_form,
		parent_entity_id, ownership_bps, consolidation_method, functional_currency, fiscal_year_start_month,
		default_basis, timezone, created_at
		FROM entities WHERE parent_entity_id = ? ORDER BY slug`), parent.ID)
	if err != nil {
		return ConsolidatedTrialBalanceReport{}, fmt.Errorf("list subsidiaries: %w", err)
	}
	var subs, elims []Entity
	for childRows.Next() {
		c, err := scanEntity(childRows)
		if err != nil {
			_ = childRows.Close()
			return ConsolidatedTrialBalanceReport{}, err
		}
		if err := actor.Authorize(auth.PermReportRead, c.Slug); err != nil {
			_ = childRows.Close()
			return ConsolidatedTrialBalanceReport{}, err
		}
		if c.EntityKind == domain.EntityKindElimination {
			elims = append(elims, c)
		} else if c.ConsolidationMethod == domain.ConsolidationFull {
			subs = append(subs, c)
		}
	}
	if err := childRows.Err(); err != nil {
		_ = childRows.Close()
		return ConsolidatedTrialBalanceReport{}, fmt.Errorf("iterate subsidiaries: %w", err)
	}
	_ = childRows.Close()

	type accum struct {
		code  string
		name  string
		aType domain.AccountType
		par   int64
		sub   int64
		elim  int64
	}
	byCode := map[string]*accum{}
	getAcc := func(r TrialBalanceRow) *accum {
		a, ok := byCode[r.Code]
		if !ok {
			a = &accum{code: r.Code, name: r.Name, aType: r.AccountType}
			byCode[r.Code] = a
		}
		return a
	}

	groupIDs := make([]string, 0, 1+len(subs))
	groupIDs = append(groupIDs, parent.ID)
	for _, sub := range subs {
		groupIDs = append(groupIDs, sub.ID)
	}

	// Standalone parent balances.
	parentFull, err := s.trialBalanceForEntity(ctx, parent, asOfDate, false, nil)
	if err != nil {
		return ConsolidatedTrialBalanceReport{}, err
	}
	for _, r := range parentFull.Accounts {
		getAcc(r).par += r.Net.AmountMinor
	}
	if eliminate {
		// Auto-eliminate paired intra-group intercompany postings on parent.
		parentNoIC, err := s.trialBalanceForEntity(ctx, parent, asOfDate, false, groupIDs)
		if err != nil {
			return ConsolidatedTrialBalanceReport{}, err
		}
		noICMap := map[string]int64{}
		for _, r := range parentNoIC.Accounts {
			noICMap[r.Code] = r.Net.AmountMinor
		}
		for _, r := range parentFull.Accounts {
			delta := noICMap[r.Code] - r.Net.AmountMinor
			if delta != 0 {
				getAcc(r).elim += delta
			}
		}
	}

	// Standalone subsidiary balances + auto-elimination of paired intra-group intercompany legs.
	subSlugs := make([]string, 0, len(subs))
	for _, sub := range subs {
		subSlugs = append(subSlugs, sub.Slug)
		subFull, err := s.trialBalanceForEntity(ctx, sub, asOfDate, false, nil)
		if err != nil {
			return ConsolidatedTrialBalanceReport{}, err
		}
		for _, r := range subFull.Accounts {
			getAcc(r).sub += r.Net.AmountMinor
		}
		if eliminate {
			subNoIC, err := s.trialBalanceForEntity(ctx, sub, asOfDate, false, groupIDs)
			if err != nil {
				return ConsolidatedTrialBalanceReport{}, err
			}
			noICMap := map[string]int64{}
			for _, r := range subNoIC.Accounts {
				noICMap[r.Code] = r.Net.AmountMinor
			}
			for _, r := range subFull.Accounts {
				delta := noICMap[r.Code] - r.Net.AmountMinor
				if delta != 0 {
					getAcc(r).elim += delta
				}
			}
		}
	}

	// Dedicated elimination entity postings (e.g., Investment in Subsidiary vs. Common Stock).
	elimSlugs := make([]string, 0, len(elims))
	for _, el := range elims {
		elimSlugs = append(elimSlugs, el.Slug)
		if !eliminate {
			continue
		}
		elTB, err := s.trialBalanceForEntity(ctx, el, asOfDate, false, nil)
		if err != nil {
			return ConsolidatedTrialBalanceReport{}, err
		}
		for _, r := range elTB.Accounts {
			getAcc(r).elim += r.Net.AmountMinor
		}
	}

	codes := make([]string, 0, len(byCode))
	for c := range byCode {
		codes = append(codes, c)
	}
	sort.Strings(codes)

	rowsOut := make([]ConsolidatedRow, 0, len(codes))
	var parDiff, subDiff, elimDiff, consDiff, consDr, consCr int64
	for _, c := range codes {
		a := byCode[c]
		cons := a.par + a.sub + a.elim
		// Signed in debit direction so debits (+) + credits (-) == 0 proves each column foots cleanly.
		sign := int64(1)
		if a.aType.NormalBalance() == domain.DirectionCredit {
			sign = -1
		}
		parDiff += sign * a.par
		subDiff += sign * a.sub
		elimDiff += sign * a.elim
		signedCons := sign * cons
		consDiff += signedCons
		if signedCons > 0 {
			consDr += signedCons
		} else if signedCons < 0 {
			consCr += -signedCons
		}
		pDisp, _ := domain.Money{AmountMinor: a.par, Currency: parent.FunctionalCurrency}.Display()
		sDisp, _ := domain.Money{AmountMinor: a.sub, Currency: parent.FunctionalCurrency}.Display()
		eDisp, _ := domain.Money{AmountMinor: a.elim, Currency: parent.FunctionalCurrency}.Display()
		cDisp, _ := domain.Money{AmountMinor: cons, Currency: parent.FunctionalCurrency}.Display()
		rowsOut = append(rowsOut, ConsolidatedRow{
			Code:         a.code,
			Name:         a.name,
			AccountType:  a.aType,
			Parent:       pDisp,
			Subsidiaries: sDisp,
			Eliminations: eDisp,
			Consolidated: cDisp,
		})
	}

	totDrDisp, _ := domain.Money{AmountMinor: consDr, Currency: parent.FunctionalCurrency}.Display()
	totCrDisp, _ := domain.Money{AmountMinor: consCr, Currency: parent.FunctionalCurrency}.Display()
	parDiffDisp, _ := domain.Money{AmountMinor: parDiff, Currency: parent.FunctionalCurrency}.Display()
	subDiffDisp, _ := domain.Money{AmountMinor: subDiff, Currency: parent.FunctionalCurrency}.Display()
	elimDiffDisp, _ := domain.Money{AmountMinor: elimDiff, Currency: parent.FunctionalCurrency}.Display()
	consDiffDisp, _ := domain.Money{AmountMinor: consDiff, Currency: parent.FunctionalCurrency}.Display()

	return ConsolidatedTrialBalanceReport{
		ParentSlug:           parent.Slug,
		SubsidiarySlugs:      subSlugs,
		EliminationSlugs:     elimSlugs,
		AsOf:                 asOfDate,
		Currency:             parent.FunctionalCurrency,
		AutoEliminated:       eliminate,
		ParentBalanced:       parDiff == 0,
		SubsidiariesBalanced: subDiff == 0,
		EliminationsBalanced: elimDiff == 0,
		Balanced:             consDiff == 0,
		ParentDiff:           parDiffDisp,
		SubsidiariesDiff:     subDiffDisp,
		EliminationsDiff:     elimDiffDisp,
		ConsolidatedDiff:     consDiffDisp,
		TotalDebit:           totDrDisp,
		TotalCredit:          totCrDisp,
		Rows:                 rowsOut,
	}, nil
}
