package adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

// PayrollRun is the canonical provider-agnostic W-2 payroll run summary
// produced by Gusto CLI, Rippling REST API, or JSON imports.
type PayrollRun struct {
	RunID                     string          `json:"run_id"`
	Provider                  string          `json:"provider"` // gusto | rippling | manual
	PayDate                   string          `json:"pay_date"`
	PeriodStart               string          `json:"period_start,omitempty"`
	PeriodEnd                 string          `json:"period_end,omitempty"`
	Currency                  domain.Currency `json:"currency"`
	GrossWagesMinor           int64           `json:"gross_wages_minor"`
	EmployerTaxesMinor        int64           `json:"employer_taxes_minor"`
	EmployeeWithholdingsMinor int64           `json:"employee_withholdings_minor"`
	NetPayMinor               int64           `json:"net_pay_minor"`
	Memo                      string          `json:"memo,omitempty"`
}

// PayrollAccountMap configures target GL account codes for payroll journal entries.
type PayrollAccountMap struct {
	GrossWagesCode     string // default 6400
	EmployerTaxesCode  string // default 6410
	TaxesPayableCode   string // default 2400
	NetPayClearingCode string // default 2450
}

// BuildPayrollJournalEntry turns a PayrollRun into a strictly balanced, idempotent
// double-entry PostEntryInput that clears bank payroll & tax debits to $0.00:
//
//	DR Gross Wages (6400)
//	DR Employer Payroll Taxes (6410)
//	  CR Payroll Taxes & Withholdings Payable (2400) = employer_taxes + employee_withholdings
//	  CR Net Pay Clearing (2450)                     = net_pay
func BuildPayrollJournalEntry(run PayrollRun, acctMap PayrollAccountMap) (ledger.PostEntryInput, error) {
	if run.RunID == "" || run.PayDate == "" {
		return ledger.PostEntryInput{}, fmt.Errorf("payroll run requires run_id and pay_date")
	}
	ccy := run.Currency
	if ccy == "" {
		ccy = "USD"
	}
	if acctMap.GrossWagesCode == "" {
		acctMap.GrossWagesCode = "6400"
	}
	if acctMap.EmployerTaxesCode == "" {
		acctMap.EmployerTaxesCode = "6410"
	}
	if acctMap.TaxesPayableCode == "" {
		acctMap.TaxesPayableCode = "2400"
	}
	if acctMap.NetPayClearingCode == "" {
		acctMap.NetPayClearingCode = "2450"
	}

	// Verify accounting equation: Gross + EmployerTaxes == (EmployerTaxes + EmployeeWithholdings) + NetPay
	// i.e. Gross == EmployeeWithholdings + NetPay.
	totalTaxesPayable := run.EmployerTaxesMinor + run.EmployeeWithholdingsMinor
	if run.GrossWagesMinor+run.EmployerTaxesMinor != totalTaxesPayable+run.NetPayMinor {
		return ledger.PostEntryInput{}, fmt.Errorf(
			"payroll run %s does not balance: gross(%d)+er_tax(%d) != taxes_payable(%d)+net_pay(%d)",
			run.RunID, run.GrossWagesMinor, run.EmployerTaxesMinor, totalTaxesPayable, run.NetPayMinor,
		)
	}

	var lines []ledger.JournalLineInput
	if run.GrossWagesMinor > 0 {
		v := run.GrossWagesMinor
		lines = append(lines, ledger.JournalLineInput{AccountCode: acctMap.GrossWagesCode, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &v, Memo: "Gross wages"})
	}
	if run.EmployerTaxesMinor > 0 {
		v := run.EmployerTaxesMinor
		lines = append(lines, ledger.JournalLineInput{AccountCode: acctMap.EmployerTaxesCode, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &v, Memo: "Employer payroll taxes"})
	}
	if totalTaxesPayable > 0 {
		v := totalTaxesPayable
		lines = append(lines, ledger.JournalLineInput{AccountCode: acctMap.TaxesPayableCode, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &v, Memo: "Payroll taxes & withholdings payable"})
	}
	if run.NetPayMinor > 0 {
		v := run.NetPayMinor
		lines = append(lines, ledger.JournalLineInput{AccountCode: acctMap.NetPayClearingCode, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &v, Memo: "Net pay clearing"})
	}

	desc := fmt.Sprintf("Payroll run %s (%s)", run.RunID, run.Provider)
	if run.PeriodStart != "" && run.PeriodEnd != "" {
		desc = fmt.Sprintf("Payroll %s..%s (%s %s)", run.PeriodStart, run.PeriodEnd, run.Provider, run.RunID)
	}
	return ledger.PostEntryInput{
		EntryDate:      run.PayDate,
		EntryKind:      domain.EntryKindPayroll,
		Description:    desc,
		Reference:      run.RunID,
		Memo:           run.Memo,
		IdempotencyKey: fmt.Sprintf("payroll:%s:%s", run.Provider, run.RunID),
		Lines:          lines,
	}, nil
}

// RipplingClient fetches finalized payroll runs using a company admin REST API token.
type RipplingClient struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// DefaultRipplingBaseURL is Rippling's REST API base URL.
const DefaultRipplingBaseURL = "https://api.rippling.com"

// FetchPayrollRuns fetches finalized Rippling payroll runs using exact decimal strings (zero float64).
func (c *RipplingClient) FetchPayrollRuns(ctx context.Context, startDate string) ([]PayrollRun, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultRipplingBaseURL
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	endpoint := base + "/platform/api/v1/payroll_runs"
	if startDate != "" {
		endpoint += "?start_date=" + startDate
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build rippling request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rippling fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read rippling response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("rippling API error (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var rawRuns []struct {
		ID                   string      `json:"id"`
		CheckDate            string      `json:"check_date"`
		PeriodStart          string      `json:"pay_period_start"`
		PeriodEnd            string      `json:"pay_period_end"`
		Currency             string      `json:"currency"`
		GrossPay             json.Number `json:"gross_pay"`
		EmployerTaxes        json.Number `json:"employer_taxes"`
		EmployeeWithholdings json.Number `json:"employee_withholdings"`
		NetPay               json.Number `json:"net_pay"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&rawRuns); err != nil {
		return nil, fmt.Errorf("decode rippling payroll json: %w", err)
	}

	out := make([]PayrollRun, 0, len(rawRuns))
	for _, r := range rawRuns {
		ccy := domain.Currency("USD")
		if r.Currency != "" {
			if p, pErr := domain.ParseCurrency(r.Currency); pErr == nil {
				ccy = p
			}
		}
		gross, err := domain.ParseMoney(r.GrossPay.String(), ccy)
		if err != nil {
			return nil, fmt.Errorf("rippling run %s gross_pay: %w", r.ID, err)
		}
		erTax, err := domain.ParseMoney(r.EmployerTaxes.String(), ccy)
		if err != nil {
			return nil, fmt.Errorf("rippling run %s employer_taxes: %w", r.ID, err)
		}
		eeWith, err := domain.ParseMoney(r.EmployeeWithholdings.String(), ccy)
		if err != nil {
			return nil, fmt.Errorf("rippling run %s employee_withholdings: %w", r.ID, err)
		}
		net, err := domain.ParseMoney(r.NetPay.String(), ccy)
		if err != nil {
			return nil, fmt.Errorf("rippling run %s net_pay: %w", r.ID, err)
		}
		out = append(out, PayrollRun{
			RunID:                     r.ID,
			Provider:                  "rippling",
			PayDate:                   r.CheckDate,
			PeriodStart:               r.PeriodStart,
			PeriodEnd:                 r.PeriodEnd,
			Currency:                  ccy,
			GrossWagesMinor:           gross.AmountMinor,
			EmployerTaxesMinor:        erTax.AmountMinor,
			EmployeeWithholdingsMinor: eeWith.AmountMinor,
			NetPayMinor:               net.AmountMinor,
		})
	}
	return out, nil
}

// CommandRunner abstracts executing an external CLI (e.g., `gusto` or `qbo`) for testability.
type CommandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

// DefaultCommandRunner executes a binary on PATH using os/exec.
func DefaultCommandRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // explicit adapter binary invocation
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("run %s %v: %w (%s)", name, args, err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// FetchGustoPayrollCLI reads processed payroll runs via the official `gusto` CLI (`Gusto/gusto-cli`).
func FetchGustoPayrollCLI(ctx context.Context, runner CommandRunner, companyID, startDate string) ([]PayrollRun, error) {
	if runner == nil {
		runner = DefaultCommandRunner
	}
	args := []string{"payroll", "list", "--processed", "--json"}
	if companyID != "" {
		args = append(args, "--company", companyID)
	}
	if startDate != "" {
		args = append(args, "--start-date", startDate)
	}
	raw, err := runner(ctx, "gusto", args...)
	if err != nil {
		return nil, err
	}
	var gustoRuns []struct {
		PayrollUUID string `json:"payroll_uuid"`
		CheckDate   string `json:"check_date"`
		PayPeriod   struct {
			StartDate string `json:"start_date"`
			EndDate   string `json:"end_date"`
		} `json:"pay_period"`
		Totals struct {
			GrossPay      json.Number `json:"gross_pay"`
			EmployerTaxes json.Number `json:"employer_taxes"`
			EmployeeTaxes json.Number `json:"employee_taxes"`
			NetPay        json.Number `json:"net_pay"`
		} `json:"totals"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&gustoRuns); err != nil {
		return nil, fmt.Errorf("decode gusto payroll json: %w", err)
	}

	out := make([]PayrollRun, 0, len(gustoRuns))
	for _, r := range gustoRuns {
		gross, err := domain.ParseMoney(r.Totals.GrossPay.String(), "USD")
		if err != nil {
			return nil, fmt.Errorf("gusto run %s gross_pay: %w", r.PayrollUUID, err)
		}
		erTax, err := domain.ParseMoney(r.Totals.EmployerTaxes.String(), "USD")
		if err != nil {
			return nil, fmt.Errorf("gusto run %s employer_taxes: %w", r.PayrollUUID, err)
		}
		eeTax, err := domain.ParseMoney(r.Totals.EmployeeTaxes.String(), "USD")
		if err != nil {
			return nil, fmt.Errorf("gusto run %s employee_taxes: %w", r.PayrollUUID, err)
		}
		net, err := domain.ParseMoney(r.Totals.NetPay.String(), "USD")
		if err != nil {
			return nil, fmt.Errorf("gusto run %s net_pay: %w", r.PayrollUUID, err)
		}
		out = append(out, PayrollRun{
			RunID:                     r.PayrollUUID,
			Provider:                  "gusto",
			PayDate:                   r.CheckDate,
			PeriodStart:               r.PayPeriod.StartDate,
			PeriodEnd:                 r.PayPeriod.EndDate,
			Currency:                  "USD",
			GrossWagesMinor:           gross.AmountMinor,
			EmployerTaxesMinor:        erTax.AmountMinor,
			EmployeeWithholdingsMinor: eeTax.AmountMinor,
			NetPayMinor:               net.AmountMinor,
		})
	}
	return out, nil
}
