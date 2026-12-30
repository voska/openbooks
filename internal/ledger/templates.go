package ledger

import "github.com/voska/openbooks/internal/domain"

// AccountTemplate defines one standard Chart of Accounts seed row.
type AccountTemplate struct {
	Code             string
	Name             string
	Type             domain.AccountType
	SubType          string
	IsControlAccount bool
	IsSystem         bool
	TaxLineCode      string
}

// DefaultChartTemplate returns a clean, US-GAAP / IRS-mapped starter Chart of Accounts
// tailored to the entity's tax form and entity kind.
func DefaultChartTemplate(kind domain.EntityKind, taxForm domain.TaxForm) []AccountTemplate {
	if kind == domain.EntityKindElimination {
		return []AccountTemplate{
			{Code: "1990", Name: "Intercompany Elimination — Receivables/Investment", Type: domain.AccountAsset, SubType: "intercompany_receivable", IsSystem: true},
			{Code: "2990", Name: "Intercompany Elimination — Payables", Type: domain.AccountLiability, SubType: "intercompany_payable", IsSystem: true},
			{Code: "3990", Name: "Intercompany Elimination — Subsidiary Equity", Type: domain.AccountEquity, SubType: "owner_equity", IsSystem: true},
			{Code: "4990", Name: "Intercompany Elimination — Revenue", Type: domain.AccountRevenue, SubType: "intercompany_revenue", IsSystem: true},
			{Code: "5990", Name: "Intercompany Elimination — Expense", Type: domain.AccountExpense, SubType: "intercompany_expense", IsSystem: true},
		}
	}

	prefix := taxLinePrefix(taxForm)
	base := []AccountTemplate{
		// Assets
		{Code: "1000", Name: "Operating Checking", Type: domain.AccountAsset, SubType: "bank"},
		{Code: "1010", Name: "Savings / Treasury", Type: domain.AccountAsset, SubType: "bank"},
		{Code: "1100", Name: "Accounts Receivable", Type: domain.AccountAsset, SubType: "accounts_receivable", IsControlAccount: true, IsSystem: true},
		{Code: "1150", Name: "Undeposited Funds / Processor Clearing", Type: domain.AccountAsset, SubType: "undeposited_funds"},
		{Code: "1200", Name: "Prepaid Expenses", Type: domain.AccountAsset, SubType: "prepaid_expense"},
		{Code: "1400", Name: "Intercompany Receivable (Due From)", Type: domain.AccountAsset, SubType: "intercompany_receivable"},
		{Code: "1500", Name: "Computer & Office Equipment", Type: domain.AccountAsset, SubType: "fixed_asset"},
		{Code: "1590", Name: "Accumulated Depreciation", Type: domain.AccountAsset, SubType: "accumulated_depreciation"},
		// Liabilities
		{Code: "2000", Name: "Accounts Payable", Type: domain.AccountLiability, SubType: "accounts_payable", IsControlAccount: true, IsSystem: true},
		{Code: "2100", Name: "Business Credit Card", Type: domain.AccountLiability, SubType: "credit_card"},
		{Code: "2200", Name: "Reimbursements Payable", Type: domain.AccountLiability, SubType: "reimbursements_payable", IsSystem: true},
		{Code: "2250", Name: "Sales Tax Payable", Type: domain.AccountLiability, SubType: "sales_tax_payable"},
		{Code: "2300", Name: "Deferred Revenue", Type: domain.AccountLiability, SubType: "deferred_revenue"},
		{Code: "2400", Name: "Payroll Taxes & Withholdings Payable", Type: domain.AccountLiability, SubType: "other"},
		{Code: "2450", Name: "Net Pay Clearing", Type: domain.AccountLiability, SubType: "other"},
		{Code: "2500", Name: "Intercompany Payable (Due To)", Type: domain.AccountLiability, SubType: "intercompany_payable"},
		// Equity
		{Code: "3000", Name: "Owner Equity / Common Stock", Type: domain.AccountEquity, SubType: "owner_equity", IsSystem: true},
		{Code: "3100", Name: "Owner Contributions", Type: domain.AccountEquity, SubType: "owner_equity"},
		{Code: "3200", Name: "Owner Draws / Distributions", Type: domain.AccountEquity, SubType: "owner_equity"},
		{Code: "3300", Name: "Retained Earnings", Type: domain.AccountEquity, SubType: "retained_earnings", IsSystem: true},
		// Revenue
		{Code: "4000", Name: "Service & Consulting Revenue", Type: domain.AccountRevenue, SubType: "other", TaxLineCode: prefix + ":gross_receipts"},
		{Code: "4100", Name: "Subscription / Product Revenue", Type: domain.AccountRevenue, SubType: "other", TaxLineCode: prefix + ":gross_receipts"},
		{Code: "4900", Name: "Intercompany Revenue", Type: domain.AccountRevenue, SubType: "intercompany_revenue"},
		// COGS & Operating Expenses
		{Code: "5000", Name: "Cost of Services / Subcontractors", Type: domain.AccountExpense, SubType: "cogs", TaxLineCode: prefix + ":contract_labor"},
		{Code: "5100", Name: "Payment Processing Fees", Type: domain.AccountExpense, SubType: "cogs", TaxLineCode: prefix + ":bank_fees"},
		{Code: "6000", Name: "Advertising & Marketing", Type: domain.AccountExpense, SubType: "operating_expense", TaxLineCode: prefix + ":advertising"},
		{Code: "6100", Name: "Software & Cloud Hosting", Type: domain.AccountExpense, SubType: "operating_expense", TaxLineCode: prefix + ":office_software"},
		{Code: "6200", Name: "Office & Equipment (<$2,500 De Minimis)", Type: domain.AccountExpense, SubType: "operating_expense", TaxLineCode: prefix + ":office_supplies"},
		{Code: "6300", Name: "Legal & Professional Fees", Type: domain.AccountExpense, SubType: "operating_expense", TaxLineCode: prefix + ":legal_professional"},
		{Code: "6400", Name: "Payroll — Gross Wages", Type: domain.AccountExpense, SubType: "operating_expense", TaxLineCode: prefix + ":wages"},
		{Code: "6410", Name: "Payroll — Employer Taxes", Type: domain.AccountExpense, SubType: "operating_expense", TaxLineCode: prefix + ":payroll_taxes"},
		{Code: "6500", Name: "Travel (Flights & Lodging)", Type: domain.AccountExpense, SubType: "operating_expense", TaxLineCode: prefix + ":travel"},
		{Code: "6510", Name: "Business Meals (50% Deductible)", Type: domain.AccountExpense, SubType: "operating_expense", TaxLineCode: prefix + ":meals"},
		{Code: "6600", Name: "Insurance", Type: domain.AccountExpense, SubType: "operating_expense", TaxLineCode: prefix + ":insurance"},
		{Code: "6700", Name: "Taxes, Licenses & Franchise Fees", Type: domain.AccountExpense, SubType: "operating_expense", TaxLineCode: prefix + ":taxes_licenses"},
		{Code: "6800", Name: "Depreciation Expense", Type: domain.AccountExpense, SubType: "operating_expense", TaxLineCode: prefix + ":depreciation"},
		{Code: "6900", Name: "Intercompany Expense", Type: domain.AccountExpense, SubType: "intercompany_expense"},
		{Code: "7100", Name: "Realized FX Gain / Loss", Type: domain.AccountExpense, SubType: "fx_gain_loss", IsSystem: true},
		{Code: "7110", Name: "Unrealized FX Gain / Loss", Type: domain.AccountExpense, SubType: "fx_gain_loss", IsSystem: true},
	}

	if taxForm == domain.TaxForm1120 || taxForm == domain.TaxForm1120S {
		base = append(base, AccountTemplate{
			Code: "1600", Name: "Investment in Subsidiary", Type: domain.AccountAsset, SubType: "investment_in_subsidiary",
		})
	}
	return base
}

func taxLinePrefix(f domain.TaxForm) string {
	switch f {
	case domain.TaxFormScheduleC:
		return "sched_c"
	case domain.TaxForm1120:
		return "form_1120"
	case domain.TaxForm1120S:
		return "form_1120s"
	case domain.TaxForm1065:
		return "form_1065"
	default:
		return "tax"
	}
}
