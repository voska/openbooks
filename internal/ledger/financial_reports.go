package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

// ReportLine is one account balance row in P&L or Balance Sheet reports.
type ReportLine struct {
	Code        string              `json:"code"`
	Name        string              `json:"name"`
	AccountType domain.AccountType  `json:"account_type"`
	SubType     string              `json:"sub_type"`
	TaxLineCode *string             `json:"tax_line_code,omitempty"`
	Amount      domain.MoneyDisplay `json:"amount"`
}

// ProfitAndLossReport presents deterministic Accrual or Cash Basis Revenue, COGS, Expenses, and Net Income.
type ProfitAndLossReport struct {
	EntitySlug       string                 `json:"entity_slug"`
	FromDate         string                 `json:"from_date"`
	ToDate           string                 `json:"to_date"`
	Basis            domain.AccountingBasis `json:"basis"`
	ExcludeAdjusting bool                   `json:"exclude_adjusting"`
	Currency         domain.Currency        `json:"currency"`
	Revenue          []ReportLine           `json:"revenue"`
	COGS             []ReportLine           `json:"cogs"`
	OperatingExpense []ReportLine           `json:"operating_expenses"`
	TotalRevenue     domain.MoneyDisplay    `json:"total_revenue"`
	TotalCOGS        domain.MoneyDisplay    `json:"total_cogs"`
	GrossProfit      domain.MoneyDisplay    `json:"gross_profit"`
	TotalExpenses    domain.MoneyDisplay    `json:"total_expenses"`
	NetIncome        domain.MoneyDisplay    `json:"net_income"`
}

// MonthlyProfitBucket holds one calendar month's deterministic revenue, total expenses (COGS + OpEx),
// net income, and period-close state.
type MonthlyProfitBucket struct {
	Month     string              `json:"month"`     // YYYY-MM
	FromDate  string              `json:"from_date"` // YYYY-MM-DD
	ToDate    string              `json:"to_date"`   // YYYY-MM-DD
	Revenue   domain.MoneyDisplay `json:"revenue"`
	Expenses  domain.MoneyDisplay `json:"expenses"`
	NetIncome domain.MoneyDisplay `json:"net_income"`
	Closed    bool                `json:"closed"`
}

// MonthlyProfitReport returns a chronologically ordered monthly P&L series plus exact totals
// and active period-close boundary.
type MonthlyProfitReport struct {
	EntitySlug        string                 `json:"entity_slug"`
	FromDate          string                 `json:"from_date"`
	ToDate            string                 `json:"to_date"`
	Basis             domain.AccountingBasis `json:"basis"`
	Currency          domain.Currency        `json:"currency"`
	ClosedThroughDate *string                `json:"closed_through_date,omitempty"`
	TotalRevenue      domain.MoneyDisplay    `json:"total_revenue"`
	TotalExpenses     domain.MoneyDisplay    `json:"total_expenses"`
	NetIncome         domain.MoneyDisplay    `json:"net_income"`
	Months            []MonthlyProfitBucket  `json:"months"`
}

// BalanceSheetReport presents Assets, Liabilities, and Equity (including cumulative Net Income)
// proving Assets == Liabilities + Equity to the exact cent.
type BalanceSheetReport struct {
	EntitySlug                string              `json:"entity_slug"`
	AsOf                      string              `json:"as_of"`
	Currency                  domain.Currency     `json:"currency"`
	Assets                    []ReportLine        `json:"assets"`
	Liabilities               []ReportLine        `json:"liabilities"`
	Equity                    []ReportLine        `json:"equity"`
	CurrentNetIncome          domain.MoneyDisplay `json:"current_net_income"`
	TotalAssets               domain.MoneyDisplay `json:"total_assets"`
	TotalLiabilities          domain.MoneyDisplay `json:"total_liabilities"`
	TotalEquity               domain.MoneyDisplay `json:"total_equity"`
	TotalLiabilitiesAndEquity domain.MoneyDisplay `json:"total_liabilities_and_equity"`
	Balanced                  bool                `json:"balanced"`
}

// CashFlowReport presents an indirect-method Statement of Cash Flows tying Opening Cash + Net Change == Ending Cash.
type CashFlowReport struct {
	EntitySlug        string              `json:"entity_slug"`
	FromDate          string              `json:"from_date"`
	ToDate            string              `json:"to_date"`
	Currency          domain.Currency     `json:"currency"`
	NetIncome         domain.MoneyDisplay `json:"net_income"`
	OperatingCashFlow domain.MoneyDisplay `json:"operating_cash_flow"`
	InvestingCashFlow domain.MoneyDisplay `json:"investing_cash_flow"`
	FinancingCashFlow domain.MoneyDisplay `json:"financing_cash_flow"`
	NetChangeInCash   domain.MoneyDisplay `json:"net_change_in_cash"`
	OpeningCash       domain.MoneyDisplay `json:"opening_cash"`
	EndingCash        domain.MoneyDisplay `json:"ending_cash"`
	TiedOut           bool                `json:"tied_out"`
}

// GeneralLedgerRow is one chronological posting line with account running balance.
type GeneralLedgerRow struct {
	LineID         string              `json:"line_id"`
	EntryID        string              `json:"entry_id"`
	EntryNumber    int64               `json:"entry_number"`
	EntryDate      string              `json:"entry_date"`
	EntryKind      domain.EntryKind    `json:"entry_kind"`
	IsAdjusting    bool                `json:"is_adjusting"`
	AccountCode    string              `json:"account_code"`
	AccountName    string              `json:"account_name"`
	Direction      domain.Direction    `json:"direction"`
	Native         domain.MoneyDisplay `json:"native"`
	FXRate         string              `json:"fx_rate"`
	Functional     domain.MoneyDisplay `json:"functional"`
	RunningBalance domain.MoneyDisplay `json:"running_balance"`
	Description    string              `json:"description"`
	Reference      *string             `json:"reference,omitempty"`
	Memo           string              `json:"memo,omitempty"`
	Reconciled     bool                `json:"reconciled"`
}

// AgingBucketRow shows one open invoice/bill's point-in-time balance and past-due aging bucket.
type AgingBucketRow struct {
	DocumentID       string              `json:"document_id"`
	DocNumber        string              `json:"doc_number"`
	CounterpartyName string              `json:"counterparty_name"`
	IssueDate        string              `json:"issue_date"`
	DueDate          string              `json:"due_date"`
	DaysPastDue      int                 `json:"days_past_due"`
	Bucket           string              `json:"bucket"` // current | 1-30 | 31-60 | 61-90 | 90+
	OpenNative       domain.MoneyDisplay `json:"open_native"`
	OpenFunctional   domain.MoneyDisplay `json:"open_functional"`
}

// AgingReport aggregates point-in-time AR or AP open balances by aging bucket.
type AgingReport struct {
	EntitySlug string              `json:"entity_slug"`
	Side       string              `json:"side"` // ar | ap
	AsOf       string              `json:"as_of"`
	Currency   domain.Currency     `json:"currency"`
	Current    domain.MoneyDisplay `json:"current"`
	Days1To30  domain.MoneyDisplay `json:"days_1_30"`
	Days31To60 domain.MoneyDisplay `json:"days_31_60"`
	Days61To90 domain.MoneyDisplay `json:"days_61_90"`
	Days90Plus domain.MoneyDisplay `json:"days_90_plus"`
	TotalOpen  domain.MoneyDisplay `json:"total_open"`
	Items      []AgingBucketRow    `json:"items"`
}

// Vendor1099Row summarizes one vendor's reportable vs. IRC §6050W-excluded payments for a tax year.
type Vendor1099Row struct {
	CounterpartyCode  string              `json:"counterparty_code"`
	CounterpartyName  string              `json:"counterparty_name"`
	TaxClassification string              `json:"tax_classification"`
	W9Status          string              `json:"w9_status"`
	HasTIN            bool                `json:"has_tin"`
	ReportableTotal   domain.MoneyDisplay `json:"reportable_total"`    // ACH, Wire, Check, Cash
	ExcludedCardTotal domain.MoneyDisplay `json:"excluded_card_total"` // Card, Stripe, PayPal (IRC §6050W)
	MeetsThreshold    bool                `json:"meets_threshold"`
	MissingW9Alert    bool                `json:"missing_w9_alert"`
}

// Report1099 summarizes tax-year-versioned 1099-NEC/MISC candidates.
type Report1099 struct {
	EntitySlug     string              `json:"entity_slug"`
	TaxYear        int                 `json:"tax_year"`
	Currency       domain.Currency     `json:"currency"`
	Threshold      domain.MoneyDisplay `json:"threshold"`
	RuleCitation   string              `json:"rule_citation"`
	Vendors        []Vendor1099Row     `json:"vendors"`
	FilingRequired int                 `json:"filing_required_count"`
	MissingW9Count int                 `json:"missing_w9_count"`
}

// SanityCheckItem records one pre-export CPA readiness invariant check.
type SanityCheckItem struct {
	Name     string `json:"name"`
	Severity string `json:"severity"` // fatal | warning
	Passed   bool   `json:"passed"`
	Detail   string `json:"detail"`
}

// SanityCheckReport aggregates all mathematical and operational tie-out proofs prior to CPA export.
type SanityCheckReport struct {
	EntitySlug string            `json:"entity_slug"`
	TaxYear    int               `json:"tax_year"`
	Ready      bool              `json:"ready"`
	Checks     []SanityCheckItem `json:"checks"`
}

// ProfitAndLoss computes a deterministic Accrual or Cash Basis Profit & Loss statement over [fromDate, toDate].
func (s *Service) ProfitAndLoss(ctx context.Context, actor auth.Actor, entitySlug, fromDate, toDate string, basis domain.AccountingBasis, excludeAdjusting bool) (ProfitAndLossReport, error) {
	if err := actor.Authorize(auth.PermReportRead, entitySlug); err != nil {
		return ProfitAndLossReport{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return ProfitAndLossReport{}, err
	}
	if _, err := domain.ParseDate(fromDate); err != nil {
		return ProfitAndLossReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date", "from_date: "+err.Error(), "", err)
	}
	if _, err := domain.ParseDate(toDate); err != nil {
		return ProfitAndLossReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date", "to_date: "+err.Error(), "", err)
	}
	if basis == "" {
		basis = ent.DefaultBasis
	}
	if !basis.Valid() {
		return ProfitAndLossReport{}, errfmt.New(errfmt.ExitUsage, "invalid_basis", fmt.Sprintf("invalid basis %q", basis), "", nil)
	}

	accts, err := s.ListAccounts(ctx, actor, entitySlug, true)
	if err != nil {
		return ProfitAndLossReport{}, err
	}
	acctByCode := map[string]Account{}
	for _, a := range accts {
		acctByCode[a.Code] = a
	}

	netByCode := map[string]int64{}

	if basis == domain.BasisAccrual {
		q := `SELECT a.code, a.account_type,
			COALESCE(SUM(CASE WHEN jl.direction = 'debit' THEN jl.functional_amount_minor ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN jl.direction = 'credit' THEN jl.functional_amount_minor ELSE 0 END), 0)
			FROM journal_lines jl
			JOIN journal_entries je ON je.id = jl.journal_entry_id
			JOIN accounts a ON a.id = jl.account_id
			WHERE je.entity_id = ? AND je.status = 'posted'
			  AND je.entry_date >= ? AND je.entry_date <= ?
			  AND a.account_type IN ('revenue', 'expense')`
		if excludeAdjusting {
			q += ` AND je.is_adjusting = 0`
		}
		q += ` GROUP BY a.code, a.account_type`
		rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(q), ent.ID, fromDate, toDate)
		if err != nil {
			return ProfitAndLossReport{}, fmt.Errorf("query accrual pnl: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var code, aType string
			var dr, cr int64
			if err := rows.Scan(&code, &aType, &dr, &cr); err != nil {
				return ProfitAndLossReport{}, fmt.Errorf("scan accrual pnl: %w", err)
			}
			if domain.AccountType(aType) == domain.AccountRevenue {
				netByCode[code] += cr - dr
			} else {
				netByCode[code] += dr - cr
			}
		}
		if err := rows.Err(); err != nil {
			return ProfitAndLossReport{}, fmt.Errorf("iterate accrual pnl: %w", err)
		}
	} else {
		// Deterministic Cash Basis derived from Accrual books:
		// 1) Direct non-AR/AP/unsettled-reimbursement entries posted in [fromDate, toDate].
		qDirect := `SELECT a.code, a.account_type,
			COALESCE(SUM(CASE WHEN jl.direction = 'debit' THEN jl.functional_amount_minor ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN jl.direction = 'credit' THEN jl.functional_amount_minor ELSE 0 END), 0)
			FROM journal_lines jl
			JOIN journal_entries je ON je.id = jl.journal_entry_id
			JOIN accounts a ON a.id = jl.account_id
			WHERE je.entity_id = ? AND je.status = 'posted'
			  AND je.entry_date >= ? AND je.entry_date <= ?
			  AND je.entry_kind NOT IN ('invoice', 'bill', 'credit_note', 'vendor_credit', 'reimbursement')
			  AND a.account_type IN ('revenue', 'expense')`
		if excludeAdjusting {
			qDirect += ` AND je.is_adjusting = 0`
		}
		qDirect += ` GROUP BY a.code, a.account_type`
		rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(qDirect), ent.ID, fromDate, toDate)
		if err != nil {
			return ProfitAndLossReport{}, fmt.Errorf("query cash direct pnl: %w", err)
		}
		for rows.Next() {
			var code, aType string
			var dr, cr int64
			if err := rows.Scan(&code, &aType, &dr, &cr); err != nil {
				_ = rows.Close()
				return ProfitAndLossReport{}, fmt.Errorf("scan cash direct pnl: %w", err)
			}
			if domain.AccountType(aType) == domain.AccountRevenue {
				netByCode[code] += cr - dr
			} else {
				netByCode[code] += dr - cr
			}
		}
		_ = rows.Close()

		// 2) Pro-rata revenue/expense lines from paid Invoices & Bills whose allocation_date falls in [fromDate, toDate].
		allocQ := s.db.Rebind(`SELECT d.doc_type, d.total_minor, dl.account_code, dl.functional_amount_minor, al.allocated_native_minor
			FROM allocations al
			JOIN documents d ON d.id = al.document_id
			JOIN document_lines dl ON dl.document_id = d.id
			WHERE al.entity_id = ? AND al.allocation_date >= ? AND al.allocation_date <= ?
			  AND d.status != 'void' AND d.total_minor > 0`)
		aRows, err := s.db.SQL.QueryContext(ctx, allocQ, ent.ID, fromDate, toDate)
		if err != nil {
			return ProfitAndLossReport{}, fmt.Errorf("query cash allocations pnl: %w", err)
		}
		for aRows.Next() {
			var docType, acctCode string
			var docTotNat, lineFunc, allocNat int64
			if err := aRows.Scan(&docType, &docTotNat, &acctCode, &lineFunc, &allocNat); err != nil {
				_ = aRows.Close()
				return ProfitAndLossReport{}, fmt.Errorf("scan cash allocation pnl: %w", err)
			}
			proRata := mulDivHalfEven(lineFunc, allocNat, docTotNat)
			if acct, ok := acctByCode[acctCode]; ok && (acct.AccountType == domain.AccountRevenue || acct.AccountType == domain.AccountExpense) {
				netByCode[acctCode] += proRata
			}
		}
		_ = aRows.Close()

		// 3) Settled expense claims whose settlement payment date falls in [fromDate, toDate].
		claimQ := s.db.Rebind(`SELECT ecl.account_code, ecl.functional_amount_minor
			FROM expense_claim_lines ecl
			JOIN expense_claims ec ON ec.id = ecl.claim_id
			JOIN journal_entries je ON je.id = ec.settlement_entry_id
			WHERE ec.entity_id = ? AND ec.status = 'settled'
			  AND je.entry_date >= ? AND je.entry_date <= ?`)
		cRows, err := s.db.SQL.QueryContext(ctx, claimQ, ent.ID, fromDate, toDate)
		if err != nil {
			return ProfitAndLossReport{}, fmt.Errorf("query cash settled claims pnl: %w", err)
		}
		for cRows.Next() {
			var acctCode string
			var fnMinor int64
			if err := cRows.Scan(&acctCode, &fnMinor); err != nil {
				_ = cRows.Close()
				return ProfitAndLossReport{}, fmt.Errorf("scan cash claim pnl: %w", err)
			}
			if acct, ok := acctByCode[acctCode]; ok && acct.AccountType == domain.AccountExpense {
				netByCode[acctCode] += fnMinor
			}
		}
		_ = cRows.Close()
	}

	codes := make([]string, 0, len(netByCode))
	for c, v := range netByCode {
		if v != 0 {
			codes = append(codes, c)
		}
	}
	sort.Strings(codes)

	rep := ProfitAndLossReport{
		EntitySlug:       ent.Slug,
		FromDate:         fromDate,
		ToDate:           toDate,
		Basis:            basis,
		ExcludeAdjusting: excludeAdjusting,
		Currency:         ent.FunctionalCurrency,
		Revenue:          make([]ReportLine, 0),
		COGS:             make([]ReportLine, 0),
		OperatingExpense: make([]ReportLine, 0),
	}

	var totRev, totCOGS, totOpEx int64
	for _, c := range codes {
		a := acctByCode[c]
		amt := netByCode[c]
		disp, _ := domain.Money{AmountMinor: amt, Currency: ent.FunctionalCurrency}.Display()
		line := ReportLine{
			Code:        a.Code,
			Name:        a.Name,
			AccountType: a.AccountType,
			SubType:     a.SubType,
			TaxLineCode: a.TaxLineCode,
			Amount:      disp,
		}
		switch {
		case a.AccountType == domain.AccountRevenue:
			rep.Revenue = append(rep.Revenue, line)
			totRev += amt
		case a.SubType == "cogs":
			rep.COGS = append(rep.COGS, line)
			totCOGS += amt
		default:
			rep.OperatingExpense = append(rep.OperatingExpense, line)
			totOpEx += amt
		}
	}

	grossProfit := totRev - totCOGS
	netInc := grossProfit - totOpEx
	rep.TotalRevenue, _ = domain.Money{AmountMinor: totRev, Currency: ent.FunctionalCurrency}.Display()
	rep.TotalCOGS, _ = domain.Money{AmountMinor: totCOGS, Currency: ent.FunctionalCurrency}.Display()
	rep.GrossProfit, _ = domain.Money{AmountMinor: grossProfit, Currency: ent.FunctionalCurrency}.Display()
	rep.TotalExpenses, _ = domain.Money{AmountMinor: totOpEx, Currency: ent.FunctionalCurrency}.Display()
	rep.NetIncome, _ = domain.Money{AmountMinor: netInc, Currency: ent.FunctionalCurrency}.Display()
	return rep, nil
}

// MonthlyProfitAndLoss computes a deterministic calendar-month series of Revenue, total Expenses
// (COGS + Operating Expenses), Net Income, and active period-close flags over [fromDate, toDate].
func (s *Service) MonthlyProfitAndLoss(ctx context.Context, actor auth.Actor, entitySlug, fromDate, toDate string, basis domain.AccountingBasis, excludeAdjusting bool) (MonthlyProfitReport, error) {
	if err := actor.Authorize(auth.PermReportRead, entitySlug); err != nil {
		return MonthlyProfitReport{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return MonthlyProfitReport{}, err
	}
	if _, err := domain.ParseDate(fromDate); err != nil {
		return MonthlyProfitReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date", "from_date: "+err.Error(), "", err)
	}
	if _, err := domain.ParseDate(toDate); err != nil {
		return MonthlyProfitReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date", "to_date: "+err.Error(), "", err)
	}
	if fromDate > toDate {
		return MonthlyProfitReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date_range", "from_date must be <= to_date", "", nil)
	}
	if basis == "" {
		basis = ent.DefaultBasis
	}
	if !basis.Valid() {
		return MonthlyProfitReport{}, errfmt.New(errfmt.ExitUsage, "invalid_basis", fmt.Sprintf("invalid basis %q", basis), "", nil)
	}

	startT, err := time.Parse("2006-01-02", fromDate)
	if err != nil {
		return MonthlyProfitReport{}, fmt.Errorf("parse from_date: %w", err)
	}
	endT, err := time.Parse("2006-01-02", toDate)
	if err != nil {
		return MonthlyProfitReport{}, fmt.Errorf("parse to_date: %w", err)
	}
	monthSpan := (endT.Year()-startT.Year())*12 + int(endT.Month()-startT.Month()) + 1
	if monthSpan > 36 {
		return MonthlyProfitReport{}, errfmt.New(errfmt.ExitUsage, "date_range_too_large", "monthly P&L supports at most 36 months per request", "", nil)
	}

	// Determine highest active period lock boundary for closed-month indicator.
	var closedThrough string
	lockQ := s.db.Rebind(`SELECT COALESCE(MAX(lock_through_date), '') FROM period_locks WHERE entity_id = ? AND reopened_at IS NULL`)
	if err := s.db.SQL.QueryRowContext(ctx, lockQ, ent.ID).Scan(&closedThrough); err != nil {
		return MonthlyProfitReport{}, fmt.Errorf("query period locks: %w", err)
	}

	var closedPtr *string
	if closedThrough != "" {
		closedPtr = &closedThrough
	}

	months := make([]MonthlyProfitBucket, 0, monthSpan)
	var totRev, totExp, totNet int64

	curYear, curMonth := startT.Year(), startT.Month()
	for i := 0; i < monthSpan; i++ {
		firstOfMonth := time.Date(curYear, curMonth, 1, 0, 0, 0, 0, time.UTC)
		lastOfMonth := firstOfMonth.AddDate(0, 1, -1)

		mFrom := firstOfMonth.Format("2006-01-02")
		if mFrom < fromDate {
			mFrom = fromDate
		}
		mEndStr := lastOfMonth.Format("2006-01-02")
		mTo := mEndStr
		if mTo > toDate {
			mTo = toDate
		}

		rep, err := s.ProfitAndLoss(ctx, actor, entitySlug, mFrom, mTo, basis, excludeAdjusting)
		if err != nil {
			return MonthlyProfitReport{}, err
		}
		expMinor := rep.TotalCOGS.AmountMinor + rep.TotalExpenses.AmountMinor
		expDisp, _ := (domain.Money{AmountMinor: expMinor, Currency: ent.FunctionalCurrency}).Display()

		totRev += rep.TotalRevenue.AmountMinor
		totExp += expMinor
		totNet += rep.NetIncome.AmountMinor

		months = append(months, MonthlyProfitBucket{
			Month:     firstOfMonth.Format("2006-01"),
			FromDate:  mFrom,
			ToDate:    mTo,
			Revenue:   rep.TotalRevenue,
			Expenses:  expDisp,
			NetIncome: rep.NetIncome,
			Closed:    closedThrough != "" && mEndStr <= closedThrough,
		})

		nextM := firstOfMonth.AddDate(0, 1, 0)
		curYear, curMonth = nextM.Year(), nextM.Month()
	}

	totRevDisp, _ := (domain.Money{AmountMinor: totRev, Currency: ent.FunctionalCurrency}).Display()
	totExpDisp, _ := (domain.Money{AmountMinor: totExp, Currency: ent.FunctionalCurrency}).Display()
	totNetDisp, _ := (domain.Money{AmountMinor: totNet, Currency: ent.FunctionalCurrency}).Display()

	return MonthlyProfitReport{
		EntitySlug:        ent.Slug,
		FromDate:          fromDate,
		ToDate:            toDate,
		Basis:             basis,
		Currency:          ent.FunctionalCurrency,
		ClosedThroughDate: closedPtr,
		TotalRevenue:      totRevDisp,
		TotalExpenses:     totExpDisp,
		NetIncome:         totNetDisp,
		Months:            months,
	}, nil
}

// BalanceSheet computes a point-in-time Balance Sheet proving Assets == Liabilities + Equity.
func (s *Service) BalanceSheet(ctx context.Context, actor auth.Actor, entitySlug, asOfDate string) (BalanceSheetReport, error) {
	if err := actor.Authorize(auth.PermReportRead, entitySlug); err != nil {
		return BalanceSheetReport{}, err
	}
	tb, err := s.TrialBalance(ctx, actor, entitySlug, asOfDate, false)
	if err != nil {
		return BalanceSheetReport{}, err
	}

	rep := BalanceSheetReport{
		EntitySlug:  tb.EntitySlug,
		AsOf:        tb.AsOf,
		Currency:    tb.Currency,
		Assets:      make([]ReportLine, 0),
		Liabilities: make([]ReportLine, 0),
		Equity:      make([]ReportLine, 0),
	}

	var totAssets, totLiab, totEq, cumRev, cumExp int64
	for _, r := range tb.Accounts {
		line := ReportLine{
			Code:        r.Code,
			Name:        r.Name,
			AccountType: r.AccountType,
			SubType:     r.SubType,
			TaxLineCode: r.TaxLineCode,
			Amount:      r.Net,
		}
		switch r.AccountType {
		case domain.AccountAsset:
			rep.Assets = append(rep.Assets, line)
			totAssets += r.Net.AmountMinor
		case domain.AccountLiability:
			rep.Liabilities = append(rep.Liabilities, line)
			totLiab += r.Net.AmountMinor
		case domain.AccountEquity:
			rep.Equity = append(rep.Equity, line)
			totEq += r.Net.AmountMinor
		case domain.AccountRevenue:
			cumRev += r.Net.AmountMinor
		case domain.AccountExpense:
			cumExp += r.Net.AmountMinor
		}
	}

	curNetInc := cumRev - cumExp
	totEqWithNI := totEq + curNetInc
	totLE := totLiab + totEqWithNI

	rep.CurrentNetIncome, _ = domain.Money{AmountMinor: curNetInc, Currency: tb.Currency}.Display()
	rep.TotalAssets, _ = domain.Money{AmountMinor: totAssets, Currency: tb.Currency}.Display()
	rep.TotalLiabilities, _ = domain.Money{AmountMinor: totLiab, Currency: tb.Currency}.Display()
	rep.TotalEquity, _ = domain.Money{AmountMinor: totEqWithNI, Currency: tb.Currency}.Display()
	rep.TotalLiabilitiesAndEquity, _ = domain.Money{AmountMinor: totLE, Currency: tb.Currency}.Display()
	rep.Balanced = totAssets == totLE
	return rep, nil
}

// CashFlowStatement computes an indirect-method Statement of Cash Flows across [fromDate, toDate],
// tying Opening Cash + Operating + Investing + Financing == Ending Cash.
func (s *Service) CashFlowStatement(ctx context.Context, actor auth.Actor, entitySlug, fromDate, toDate string) (CashFlowReport, error) {
	if err := actor.Authorize(auth.PermReportRead, entitySlug); err != nil {
		return CashFlowReport{}, err
	}
	fromD, err := domain.ParseDate(fromDate)
	if err != nil {
		return CashFlowReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}
	if _, err := domain.ParseDate(toDate); err != nil {
		return CashFlowReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}
	priorDate := fromD.AddDays(-1).String()

	pnl, err := s.ProfitAndLoss(ctx, actor, entitySlug, fromDate, toDate, domain.BasisAccrual, false)
	if err != nil {
		return CashFlowReport{}, err
	}
	bsStart, err := s.BalanceSheet(ctx, actor, entitySlug, priorDate)
	if err != nil {
		return CashFlowReport{}, err
	}
	bsEnd, err := s.BalanceSheet(ctx, actor, entitySlug, toDate)
	if err != nil {
		return CashFlowReport{}, err
	}

	isCashSub := func(sub string) bool {
		return sub == "bank" || sub == "undeposited_funds"
	}
	isInvestingSub := func(sub string) bool {
		return sub == "fixed_asset" || sub == "investment_in_subsidiary"
	}

	sumBalances := func(bs BalanceSheetReport) (cash, depr, opAssets, invAssets, liab, eq int64) {
		for _, a := range bs.Assets {
			switch {
			case isCashSub(a.SubType):
				cash += a.Amount.AmountMinor
			case a.SubType == "accumulated_depreciation":
				depr += a.Amount.AmountMinor // contra-asset (negative debit net)
			case isInvestingSub(a.SubType):
				invAssets += a.Amount.AmountMinor
			default:
				opAssets += a.Amount.AmountMinor
			}
		}
		for _, l := range bs.Liabilities {
			liab += l.Amount.AmountMinor
		}
		for _, e := range bs.Equity {
			eq += e.Amount.AmountMinor
		}
		return
	}

	cash0, depr0, opA0, invA0, liab0, eq0 := sumBalances(bsStart)
	cash1, depr1, opA1, invA1, liab1, eq1 := sumBalances(bsEnd)

	// Indirect cash flow derivation from accounting identity:
	// ΔCash = NetIncome - ΔOperatingAssets - ΔAccumDepr + ΔLiabilities - ΔInvestingAssets + ΔEquity
	netInc := pnl.NetIncome.AmountMinor
	operating := netInc - (opA1 - opA0) - (depr1 - depr0) + (liab1 - liab0)
	investing := -(invA1 - invA0)
	financing := eq1 - eq0
	netChange := operating + investing + financing

	ccy := pnl.Currency
	rep := CashFlowReport{EntitySlug: pnl.EntitySlug, FromDate: fromDate, ToDate: toDate, Currency: ccy}
	rep.NetIncome, _ = domain.Money{AmountMinor: netInc, Currency: ccy}.Display()
	rep.OperatingCashFlow, _ = domain.Money{AmountMinor: operating, Currency: ccy}.Display()
	rep.InvestingCashFlow, _ = domain.Money{AmountMinor: investing, Currency: ccy}.Display()
	rep.FinancingCashFlow, _ = domain.Money{AmountMinor: financing, Currency: ccy}.Display()
	rep.NetChangeInCash, _ = domain.Money{AmountMinor: netChange, Currency: ccy}.Display()
	rep.OpeningCash, _ = domain.Money{AmountMinor: cash0, Currency: ccy}.Display()
	rep.EndingCash, _ = domain.Money{AmountMinor: cash1, Currency: ccy}.Display()
	rep.TiedOut = (cash0 + netChange) == cash1
	return rep, nil
}

// GeneralLedger returns chronological posted lines with per-account running balances over [fromDate, toDate].
func (s *Service) GeneralLedger(ctx context.Context, actor auth.Actor, entitySlug, fromDate, toDate, accountCode string) ([]GeneralLedgerRow, error) {
	if err := actor.Authorize(auth.PermReportRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}

	q := `SELECT jl.id, je.id, je.entry_number, je.entry_date, je.entry_kind, je.is_adjusting, je.description, je.reference,
		a.code, a.name, a.account_type, jl.direction, jl.currency, jl.amount_minor, jl.fx_rate_nanos,
		jl.functional_amount_minor, jl.memo, jl.reconciliation_id
		FROM journal_lines jl
		JOIN journal_entries je ON je.id = jl.journal_entry_id
		JOIN accounts a ON a.id = jl.account_id
		WHERE je.entity_id = ? AND je.status = 'posted'`
	args := []any{ent.ID}
	if fromDate != "" {
		q += ` AND je.entry_date >= ?`
		args = append(args, fromDate)
	}
	if toDate != "" {
		q += ` AND je.entry_date <= ?`
		args = append(args, toDate)
	}
	if strings.TrimSpace(accountCode) != "" {
		q += ` AND a.code = ?`
		args = append(args, strings.TrimSpace(accountCode))
	}
	q += ` ORDER BY a.code ASC, je.entry_date ASC, je.entry_number ASC, jl.line_no ASC`

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(q), args...)
	if err != nil {
		return nil, fmt.Errorf("query general ledger: %w", err)
	}
	defer func() { _ = rows.Close() }()

	running := map[string]int64{}
	out := make([]GeneralLedgerRow, 0)
	for rows.Next() {
		var (
			r                         GeneralLedgerRow
			kindStr, aTypeStr, dirStr string
			ccyStr                    string
			isAdj                     int
			natM, fxNanos, fnM        int64
			ref, memo, reconID        sql.NullString
		)
		if err := rows.Scan(
			&r.LineID, &r.EntryID, &r.EntryNumber, &r.EntryDate, &kindStr, &isAdj, &r.Description, &ref,
			&r.AccountCode, &r.AccountName, &aTypeStr, &dirStr, &ccyStr, &natM, &fxNanos,
			&fnM, &memo, &reconID,
		); err != nil {
			return nil, fmt.Errorf("scan general ledger row: %w", err)
		}
		aType := domain.AccountType(aTypeStr)
		dir := domain.Direction(dirStr)
		if dir == aType.NormalBalance() {
			running[r.AccountCode] += fnM
		} else {
			running[r.AccountCode] -= fnM
		}
		r.EntryKind = domain.EntryKind(kindStr)
		r.IsAdjusting = isAdj == 1
		r.Direction = dir
		r.Native, _ = domain.Money{AmountMinor: natM, Currency: domain.Currency(ccyStr)}.Display()
		r.FXRate = domain.FXRate{RateNanos: fxNanos}.FormatDecimal()
		r.Functional, _ = domain.Money{AmountMinor: fnM, Currency: ent.FunctionalCurrency}.Display()
		r.RunningBalance, _ = domain.Money{AmountMinor: running[r.AccountCode], Currency: ent.FunctionalCurrency}.Display()
		r.Reference = nullStrPtr(ref)
		if memo.Valid {
			r.Memo = memo.String
		}
		r.Reconciled = reconID.Valid && reconID.String != ""
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate general ledger: %w", err)
	}
	return out, nil
}

// Aging computes point-in-time AR ("ar") or AP ("ap") Aging as of asOfDate.
func (s *Service) Aging(ctx context.Context, actor auth.Actor, entitySlug, side, asOfDate string) (AgingReport, error) {
	if err := actor.Authorize(auth.PermReportRead, entitySlug); err != nil {
		return AgingReport{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return AgingReport{}, err
	}
	docType := "invoice"
	if strings.EqualFold(side, "ap") {
		side = "ap"
		docType = "bill"
	} else {
		side = "ar"
	}
	if asOfDate == "" {
		asOfDate = domain.TodayUTC().String()
	}
	asOfD, err := domain.ParseDate(asOfDate)
	if err != nil {
		return AgingReport{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}
	asOfTime, _ := time.Parse("2006-01-02", asOfD.String())

	q := s.db.Rebind(`SELECT d.id, d.doc_number, c.name, d.issue_date, d.due_date, d.currency, d.fx_rate_nanos, d.total_minor,
		COALESCE((SELECT SUM(al.allocated_native_minor) FROM allocations al WHERE al.document_id = d.id AND al.allocation_date <= ?), 0) AS paid_native
		FROM documents d
		JOIN counterparties c ON c.id = d.counterparty_id
		WHERE d.entity_id = ? AND d.doc_type = ? AND d.status IN ('issued', 'partial', 'paid') AND d.issue_date <= ?
		ORDER BY d.due_date ASC, d.doc_number ASC`)
	rows, err := s.db.SQL.QueryContext(ctx, q, asOfD.String(), ent.ID, docType, asOfD.String())
	if err != nil {
		return AgingReport{}, fmt.Errorf("query aging: %w", err)
	}
	defer func() { _ = rows.Close() }()

	rep := AgingReport{
		EntitySlug: ent.Slug,
		Side:       side,
		AsOf:       asOfD.String(),
		Currency:   ent.FunctionalCurrency,
		Items:      make([]AgingBucketRow, 0),
	}
	var bCur, b30, b60, b90, b90p int64
	for rows.Next() {
		var (
			id, docNum, cpName, issueDt, dueDt, ccyStr string
			fxNanos, totNat, paidNat                   int64
		)
		if err := rows.Scan(&id, &docNum, &cpName, &issueDt, &dueDt, &ccyStr, &fxNanos, &totNat, &paidNat); err != nil {
			return AgingReport{}, fmt.Errorf("scan aging row: %w", err)
		}
		openNat := totNat - paidNat
		if openNat <= 0 {
			continue
		}
		ccy := domain.Currency(ccyStr)
		docFX := domain.FXRate{Base: ccy, Quote: ent.FunctionalCurrency, RateNanos: fxNanos, Date: asOfD, Source: "document"}
		openFuncM, _ := docFX.Convert(domain.Money{AmountMinor: openNat, Currency: ccy})

		dueT, _ := time.Parse("2006-01-02", dueDt)
		days := int(asOfTime.Sub(dueT).Hours() / 24)
		if days < 0 {
			days = 0
		}
		var bucket string
		switch {
		case days == 0:
			bucket = "current"
			bCur += openFuncM.AmountMinor
		case days <= 30:
			bucket = "1-30"
			b30 += openFuncM.AmountMinor
		case days <= 60:
			bucket = "31-60"
			b60 += openFuncM.AmountMinor
		case days <= 90:
			bucket = "61-90"
			b90 += openFuncM.AmountMinor
		default:
			bucket = "90+"
			b90p += openFuncM.AmountMinor
		}

		openNatDisp, _ := domain.Money{AmountMinor: openNat, Currency: ccy}.Display()
		openFnDisp, _ := openFuncM.Display()
		rep.Items = append(rep.Items, AgingBucketRow{
			DocumentID:       id,
			DocNumber:        docNum,
			CounterpartyName: cpName,
			IssueDate:        issueDt,
			DueDate:          dueDt,
			DaysPastDue:      days,
			Bucket:           bucket,
			OpenNative:       openNatDisp,
			OpenFunctional:   openFnDisp,
		})
	}
	if err := rows.Err(); err != nil {
		return AgingReport{}, fmt.Errorf("iterate aging: %w", err)
	}

	tot := bCur + b30 + b60 + b90 + b90p
	rep.Current, _ = domain.Money{AmountMinor: bCur, Currency: ent.FunctionalCurrency}.Display()
	rep.Days1To30, _ = domain.Money{AmountMinor: b30, Currency: ent.FunctionalCurrency}.Display()
	rep.Days31To60, _ = domain.Money{AmountMinor: b60, Currency: ent.FunctionalCurrency}.Display()
	rep.Days61To90, _ = domain.Money{AmountMinor: b90, Currency: ent.FunctionalCurrency}.Display()
	rep.Days90Plus, _ = domain.Money{AmountMinor: b90p, Currency: ent.FunctionalCurrency}.Display()
	rep.TotalOpen, _ = domain.Money{AmountMinor: tot, Currency: ent.FunctionalCurrency}.Display()
	return rep, nil
}

// Report1099 computes tax-year-versioned US 1099-NEC/MISC vendor totals, applying statutory thresholds
// ($600 for 2025; $2,000 for 2026 OBBBA §70433) and excluding IRC §6050W card/Stripe/PayPal payments.
func (s *Service) Report1099(ctx context.Context, actor auth.Actor, entitySlug string, taxYear int) (Report1099, error) {
	if err := actor.Authorize(auth.PermReportRead, entitySlug); err != nil {
		return Report1099{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Report1099{}, err
	}
	if taxYear < 2000 || taxYear > 2100 {
		return Report1099{}, errfmt.New(errfmt.ExitUsage, "invalid_tax_year", "tax_year must be a 4-digit year", "", nil)
	}

	// Look up versioned statutory threshold (fallback to closest prior year rule if future year).
	var thresholdMinor int64 = 200000
	citation := "OBBBA §70433 ($2,000 default)"
	rq := s.db.Rebind(`SELECT value_minor, citation FROM tax_rules WHERE rule_key = '1099_nec_threshold' AND tax_year <= ? ORDER BY tax_year DESC LIMIT 1`)
	if err := s.db.SQL.QueryRowContext(ctx, rq, taxYear).Scan(&thresholdMinor, &citation); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Report1099{}, fmt.Errorf("lookup tax_rules: %w", err)
	}

	fromDate := strconv.Itoa(taxYear) + "-01-01"
	toDate := strconv.Itoa(taxYear) + "-12-31"

	// Exclude card, stripe, paypal under IRC §6050W (reported on 1099-K by payment processor).
	q := s.db.Rebind(`SELECT c.code, c.name, c.tax_classification, c.w9_status, (c.encrypted_tin_blob IS NOT NULL) AS has_tin,
		COALESCE(SUM(CASE WHEN p.payment_method NOT IN ('card', 'stripe', 'paypal') THEN p.functional_amount_minor ELSE 0 END), 0) AS reportable,
		COALESCE(SUM(CASE WHEN p.payment_method IN ('card', 'stripe', 'paypal') THEN p.functional_amount_minor ELSE 0 END), 0) AS excluded_card
		FROM counterparties c
		JOIN payments p ON p.counterparty_id = c.id
		WHERE c.entity_id = ? AND c.is_1099_eligible = 1 AND p.direction = 'outflow'
		  AND p.payment_date >= ? AND p.payment_date <= ?
		GROUP BY c.id, c.code, c.name, c.tax_classification, c.w9_status, c.encrypted_tin_blob
		ORDER BY c.name ASC`)
	rows, err := s.db.SQL.QueryContext(ctx, q, ent.ID, fromDate, toDate)
	if err != nil {
		return Report1099{}, fmt.Errorf("query 1099 summary: %w", err)
	}
	defer func() { _ = rows.Close() }()

	threshDisp, _ := domain.Money{AmountMinor: thresholdMinor, Currency: ent.FunctionalCurrency}.Display()
	rep := Report1099{
		EntitySlug:   ent.Slug,
		TaxYear:      taxYear,
		Currency:     ent.FunctionalCurrency,
		Threshold:    threshDisp,
		RuleCitation: citation,
		Vendors:      make([]Vendor1099Row, 0),
	}

	for rows.Next() {
		var (
			code, name, taxClass, w9 string
			hasTIN                   bool
			reportable, exclCard     int64
		)
		if err := rows.Scan(&code, &name, &taxClass, &w9, &hasTIN, &reportable, &exclCard); err != nil {
			return Report1099{}, fmt.Errorf("scan 1099 row: %w", err)
		}
		meets := reportable >= thresholdMinor
		missW9 := meets && (w9 != "received" || !hasTIN)
		if meets {
			rep.FilingRequired++
		}
		if missW9 {
			rep.MissingW9Count++
		}
		repDisp, _ := domain.Money{AmountMinor: reportable, Currency: ent.FunctionalCurrency}.Display()
		exclDisp, _ := domain.Money{AmountMinor: exclCard, Currency: ent.FunctionalCurrency}.Display()
		rep.Vendors = append(rep.Vendors, Vendor1099Row{
			CounterpartyCode:  code,
			CounterpartyName:  name,
			TaxClassification: taxClass,
			W9Status:          w9,
			HasTIN:            hasTIN,
			ReportableTotal:   repDisp,
			ExcludedCardTotal: exclDisp,
			MeetsThreshold:    meets,
			MissingW9Alert:    missW9,
		})
	}
	if err := rows.Err(); err != nil {
		return Report1099{}, fmt.Errorf("iterate 1099 rows: %w", err)
	}
	return rep, nil
}

// SanityCheck runs all pre-export CPA tie-out and operational readiness checks for a tax year.
func (s *Service) SanityCheck(ctx context.Context, actor auth.Actor, entitySlug string, taxYear int) (SanityCheckReport, error) {
	if err := actor.Authorize(auth.PermReportRead, entitySlug); err != nil {
		return SanityCheckReport{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return SanityCheckReport{}, err
	}
	yearEnd := strconv.Itoa(taxYear) + "-12-31"
	rep := SanityCheckReport{EntitySlug: ent.Slug, TaxYear: taxYear, Ready: true}

	// 1. Audit hash chain & ledger integrity.
	vrep, vErr := s.Verify(ctx, actor)
	auditOK := vErr == nil && vrep.Healthy
	rep.Checks = append(rep.Checks, SanityCheckItem{
		Name:     "audit_integrity",
		Severity: "fatal",
		Passed:   auditOK,
		Detail:   fmt.Sprintf("verified %d audit event(s), head=%s", vrep.AuditRows, vrep.AuditHeadHash[:12]),
	})
	if !auditOK {
		rep.Ready = false
	}

	// 2. Trial Balance balanced.
	tb, err := s.TrialBalance(ctx, actor, entitySlug, yearEnd, false)
	if err != nil {
		return SanityCheckReport{}, err
	}
	rep.Checks = append(rep.Checks, SanityCheckItem{
		Name:     "trial_balance_balanced",
		Severity: "fatal",
		Passed:   tb.Balanced,
		Detail:   fmt.Sprintf("debits=%s credits=%s", tb.TotalDebit.Amount, tb.TotalCredit.Amount),
	})
	if !tb.Balanced {
		rep.Ready = false
	}

	// 3. Balance Sheet balanced (Assets == Liabilities + Equity).
	bs, err := s.BalanceSheet(ctx, actor, entitySlug, yearEnd)
	if err != nil {
		return SanityCheckReport{}, err
	}
	rep.Checks = append(rep.Checks, SanityCheckItem{
		Name:     "balance_sheet_equation",
		Severity: "fatal",
		Passed:   bs.Balanced,
		Detail:   fmt.Sprintf("assets=%s liabilities+equity=%s", bs.TotalAssets.Amount, bs.TotalLiabilitiesAndEquity.Amount),
	})
	if !bs.Balanced {
		rep.Ready = false
	}

	// 4. Open review queue items in tax year.
	var openQueue int
	_ = s.db.SQL.QueryRowContext(ctx, s.db.Rebind(`SELECT COUNT(*) FROM staged_transactions WHERE entity_id = ? AND status IN ('pending', 'unmatched') AND transaction_date <= ?`), ent.ID, yearEnd).Scan(&openQueue)
	rep.Checks = append(rep.Checks, SanityCheckItem{
		Name:     "review_queue_empty",
		Severity: "fatal",
		Passed:   openQueue == 0,
		Detail:   fmt.Sprintf("%d open staged transaction(s) through %s", openQueue, yearEnd),
	})
	if openQueue > 0 {
		rep.Ready = false
	}

	// 5. Missing W-9 warning for 1099 vendors above statutory threshold.
	r1099, err := s.Report1099(ctx, actor, entitySlug, taxYear)
	if err != nil {
		return SanityCheckReport{}, err
	}
	rep.Checks = append(rep.Checks, SanityCheckItem{
		Name:     "vendor_1099_w9_complete",
		Severity: "warning",
		Passed:   r1099.MissingW9Count == 0,
		Detail:   fmt.Sprintf("%d vendor(s) require 1099; %d missing W-9/TIN", r1099.FilingRequired, r1099.MissingW9Count),
	})

	return rep, nil
}

// mulDivHalfEven computes exact round_half_even(a * num / den) with zero float64.
func mulDivHalfEven(a, num, den int64) int64 {
	if den == 0 {
		return 0
	}
	prod := new(big.Int).Mul(big.NewInt(a), big.NewInt(num))
	denom := big.NewInt(den)
	neg := prod.Sign() < 0
	if neg {
		prod.Neg(prod)
	}
	q, r := new(big.Int).QuoRem(prod, denom, new(big.Int))
	twoR := new(big.Int).Lsh(r, 1)
	cmp := twoR.Cmp(denom)
	if cmp > 0 || (cmp == 0 && q.Bit(0) == 1) {
		q.Add(q, big.NewInt(1))
	}
	if neg {
		q.Neg(q)
	}
	return q.Int64()
}
