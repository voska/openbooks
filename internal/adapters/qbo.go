package adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
)

// QBORef is Intuit QuickBooks Online's standard {value, name} foreign reference.
type QBORef struct {
	Value string `json:"value"`
	Name  string `json:"name"`
}

// QBOAccount mirrors QuickBooks Online Account JSON.
type QBOAccount struct {
	ID             string  `json:"Id"`
	AcctNum        string  `json:"AcctNum"`
	Name           string  `json:"Name"`
	FullyQualified string  `json:"FullyQualifiedName"`
	AccountType    string  `json:"AccountType"`
	AccountSubType string  `json:"AccountSubType"`
	Active         *bool   `json:"Active"`
	CurrencyRef    *QBORef `json:"CurrencyRef"`
}

// QBOClassOrDept mirrors QBO Class / Department JSON.
type QBOClassOrDept struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

// QBOItem mirrors QBO Product/Service Item JSON (maps line items to GL accounts).
type QBOItem struct {
	ID                string  `json:"Id"`
	Name              string  `json:"Name"`
	IncomeAccountRef  *QBORef `json:"IncomeAccountRef"`
	ExpenseAccountRef *QBORef `json:"ExpenseAccountRef"`
}

// QBOCustomer mirrors QBO Customer JSON.
type QBOCustomer struct {
	ID               string  `json:"Id"`
	DisplayName      string  `json:"DisplayName"`
	CompanyName      string  `json:"CompanyName"`
	CurrencyRef      *QBORef `json:"CurrencyRef"`
	PrimaryEmailAddr *struct {
		Address string `json:"Address"`
	} `json:"PrimaryEmailAddr"`
}

// QBOVendor mirrors QBO Vendor JSON (including Vendor1099 flag).
type QBOVendor struct {
	ID               string  `json:"Id"`
	DisplayName      string  `json:"DisplayName"`
	CompanyName      string  `json:"CompanyName"`
	Vendor1099       bool    `json:"Vendor1099"`
	CurrencyRef      *QBORef `json:"CurrencyRef"`
	PrimaryEmailAddr *struct {
		Address string `json:"Address"`
	} `json:"PrimaryEmailAddr"`
}

// QBOJournalEntry mirrors QBO JournalEntry JSON (zero float64 via json.Number).
type QBOJournalEntry struct {
	ID           string      `json:"Id"`
	DocNumber    string      `json:"DocNumber"`
	TxnDate      string      `json:"TxnDate"`
	PrivateNote  string      `json:"PrivateNote"`
	Adjustment   bool        `json:"Adjustment"`
	ExchangeRate json.Number `json:"ExchangeRate"`
	CurrencyRef  *QBORef     `json:"CurrencyRef"`
	Line         []struct {
		Description            string      `json:"Description"`
		Amount                 json.Number `json:"Amount"`
		DetailType             string      `json:"DetailType"`
		JournalEntryLineDetail *struct {
			PostingType   string  `json:"PostingType"` // Debit | Credit
			AccountRef    QBORef  `json:"AccountRef"`
			ClassRef      *QBORef `json:"ClassRef"`
			DepartmentRef *QBORef `json:"DepartmentRef"`
		} `json:"JournalEntryLineDetail"`
	} `json:"Line"`
}

// QBOTxnLine covers SalesItem, AccountBasedExpense, ItemBasedExpense, Deposit, and Discount lines.
type QBOTxnLine struct {
	Description string      `json:"Description"`
	Amount      json.Number `json:"Amount"`
	DetailType  string      `json:"DetailType"`
	LinkedTxn   []struct {
		TxnID   string `json:"TxnId"`
		TxnType string `json:"TxnType"`
	} `json:"LinkedTxn"`
	SalesItemLineDetail *struct {
		ItemRef        *QBORef `json:"ItemRef"`
		ItemAccountRef *QBORef `json:"ItemAccountRef"`
		ClassRef       *QBORef `json:"ClassRef"`
	} `json:"SalesItemLineDetail"`
	DiscountLineDetail *struct {
		DiscountAccountRef *QBORef `json:"DiscountAccountRef"`
		ClassRef           *QBORef `json:"ClassRef"`
	} `json:"DiscountLineDetail"`
	AccountBasedExpenseLineDetail *struct {
		AccountRef *QBORef `json:"AccountRef"`
		ClassRef   *QBORef `json:"ClassRef"`
	} `json:"AccountBasedExpenseLineDetail"`
	ItemBasedExpenseLineDetail *struct {
		ItemRef  *QBORef `json:"ItemRef"`
		ClassRef *QBORef `json:"ClassRef"`
	} `json:"ItemBasedExpenseLineDetail"`
	DepositLineDetail *struct {
		AccountRef *QBORef `json:"AccountRef"`
		ClassRef   *QBORef `json:"ClassRef"`
	} `json:"DepositLineDetail"`
	GroupLineDetail *struct {
		GroupItemRef *QBORef      `json:"GroupItemRef"`
		Line         []QBOTxnLine `json:"Line"`
	} `json:"GroupLineDetail"`
}

// QBOTxnTaxDetail captures QBO sales tax total on invoices/receipts/credit memos.
type QBOTxnTaxDetail struct {
	TotalTax json.Number `json:"TotalTax"`
}

// QBOSalesDoc represents QBO Invoice, CreditMemo, or SalesReceipt.
type QBOSalesDoc struct {
	ID                  string           `json:"Id"`
	DocNumber           string           `json:"DocNumber"`
	TxnDate             string           `json:"TxnDate"`
	DueDate             string           `json:"DueDate"`
	PrivateNote         string           `json:"PrivateNote"`
	TotalAmt            json.Number      `json:"TotalAmt"`
	ExchangeRate        json.Number      `json:"ExchangeRate"`
	CurrencyRef         *QBORef          `json:"CurrencyRef"`
	CustomerRef         *QBORef          `json:"CustomerRef"`
	DepartmentRef       *QBORef          `json:"DepartmentRef"`
	DepositToAccountRef *QBORef          `json:"DepositToAccountRef"`
	TxnTaxDetail        *QBOTxnTaxDetail `json:"TxnTaxDetail"`
	Line                []QBOTxnLine     `json:"Line"`
}

// QBOPurchase represents QBO Check, Cash, or CreditCard Purchase (including CreditCard refunds when Credit=true).
type QBOPurchase struct {
	ID            string           `json:"Id"`
	DocNumber     string           `json:"DocNumber"`
	TxnDate       string           `json:"TxnDate"`
	PrivateNote   string           `json:"PrivateNote"`
	PaymentType   string           `json:"PaymentType"` // Cash | Check | CreditCard
	Credit        bool             `json:"Credit"`      // True for credit card refund/credit
	TotalAmt      json.Number      `json:"TotalAmt"`
	ExchangeRate  json.Number      `json:"ExchangeRate"`
	CurrencyRef   *QBORef          `json:"CurrencyRef"`
	AccountRef    *QBORef          `json:"AccountRef"`
	EntityRef     *QBORef          `json:"EntityRef"`
	DepartmentRef *QBORef          `json:"DepartmentRef"`
	TxnTaxDetail  *QBOTxnTaxDetail `json:"TxnTaxDetail"`
	Line          []QBOTxnLine     `json:"Line"`
}

// QBOBill represents QBO Bill or VendorCredit.
type QBOBill struct {
	ID            string           `json:"Id"`
	DocNumber     string           `json:"DocNumber"`
	TxnDate       string           `json:"TxnDate"`
	DueDate       string           `json:"DueDate"`
	PrivateNote   string           `json:"PrivateNote"`
	TotalAmt      json.Number      `json:"TotalAmt"`
	ExchangeRate  json.Number      `json:"ExchangeRate"`
	CurrencyRef   *QBORef          `json:"CurrencyRef"`
	VendorRef     *QBORef          `json:"VendorRef"`
	APAccountRef  *QBORef          `json:"APAccountRef"`
	DepartmentRef *QBORef          `json:"DepartmentRef"`
	TxnTaxDetail  *QBOTxnTaxDetail `json:"TxnTaxDetail"`
	Line          []QBOTxnLine     `json:"Line"`
}

// QBOPayment represents a QBO Customer Payment (DR DepositToAccount / CR AR).
type QBOPayment struct {
	ID                  string      `json:"Id"`
	TxnDate             string      `json:"TxnDate"`
	TotalAmt            json.Number `json:"TotalAmt"`
	ExchangeRate        json.Number `json:"ExchangeRate"`
	CurrencyRef         *QBORef     `json:"CurrencyRef"`
	CustomerRef         *QBORef     `json:"CustomerRef"`
	DepositToAccountRef *QBORef     `json:"DepositToAccountRef"`
	ARAccountRef        *QBORef     `json:"ARAccountRef"`
}

// QBOBillPayment represents a QBO Vendor BillPayment (DR AP / CR Bank or CreditCard).
type QBOBillPayment struct {
	ID           string      `json:"Id"`
	TxnDate      string      `json:"TxnDate"`
	PayType      string      `json:"PayType"` // Check | CreditCard
	TotalAmt     json.Number `json:"TotalAmt"`
	ExchangeRate json.Number `json:"ExchangeRate"`
	CurrencyRef  *QBORef     `json:"CurrencyRef"`
	VendorRef    *QBORef     `json:"VendorRef"`
	APAccountRef *QBORef     `json:"APAccountRef"`
	CheckPayment *struct {
		BankAccountRef *QBORef `json:"BankAccountRef"`
	} `json:"CheckPayment"`
	CreditCardPayment *struct {
		CCAccountRef *QBORef `json:"CCAccountRef"`
	} `json:"CreditCardPayment"`
}

// QBODepositCashBack represents cash withheld from a bank deposit into another account.
type QBODepositCashBack struct {
	AccountRef *QBORef     `json:"AccountRef"`
	Amount     json.Number `json:"Amount"`
	Memo       string      `json:"Memo"`
}

// QBODeposit represents a QBO Bank Deposit (DR DepositToAccount / CR Line Account or Undeposited Funds).
type QBODeposit struct {
	ID                  string              `json:"Id"`
	TxnDate             string              `json:"TxnDate"`
	PrivateNote         string              `json:"PrivateNote"`
	TotalAmt            json.Number         `json:"TotalAmt"`
	ExchangeRate        json.Number         `json:"ExchangeRate"`
	CurrencyRef         *QBORef             `json:"CurrencyRef"`
	DepositToAccountRef *QBORef             `json:"DepositToAccountRef"`
	DepartmentRef       *QBORef             `json:"DepartmentRef"`
	CashBack            *QBODepositCashBack `json:"CashBack"`
	Line                []QBOTxnLine        `json:"Line"`
}

// QBOTransfer represents a QBO Account Transfer (DR ToAccount / CR FromAccount).
type QBOTransfer struct {
	ID             string      `json:"Id"`
	TxnDate        string      `json:"TxnDate"`
	PrivateNote    string      `json:"PrivateNote"`
	Amount         json.Number `json:"Amount"`
	ExchangeRate   json.Number `json:"ExchangeRate"`
	CurrencyRef    *QBORef     `json:"CurrencyRef"`
	FromAccountRef *QBORef     `json:"FromAccountRef"`
	ToAccountRef   *QBORef     `json:"ToAccountRef"`
}

// QBOCreditCardPayment represents a QBO CreditCardPaymentTxn (DR CreditCardAccountRef / CR BankAccountRef).
type QBOCreditCardPayment struct {
	ID                   string      `json:"Id"`
	TxnDate              string      `json:"TxnDate"`
	Memo                 string      `json:"Memo"`
	PrivateNote          string      `json:"PrivateNote"`
	Amount               json.Number `json:"Amount"`
	ExchangeRate         json.Number `json:"ExchangeRate"`
	CurrencyRef          *QBORef     `json:"CurrencyRef"`
	BankAccountRef       *QBORef     `json:"BankAccountRef"`
	CreditCardAccountRef *QBORef     `json:"CreditCardAccountRef"`
	VendorRef            *QBORef     `json:"VendorRef"`
}

// QBOTrialBalanceRow holds one account's Debit/Credit total from a QBO TrialBalance report.
type QBOTrialBalanceRow struct {
	AccountID   string `json:"account_id,omitempty"`
	AccountName string `json:"account_name"`
	DebitMinor  int64  `json:"debit_minor"`
	CreditMinor int64  `json:"credit_minor"`
}

// QBOBundle holds all extracted QBO datasets ready for deterministic OpenBooks import.
type QBOBundle struct {
	Accounts           []QBOAccount           `json:"accounts"`
	Classes            []QBOClassOrDept       `json:"classes"`
	Departments        []QBOClassOrDept       `json:"departments"`
	Items              []QBOItem              `json:"items"`
	Customers          []QBOCustomer          `json:"customers"`
	Vendors            []QBOVendor            `json:"vendors"`
	JournalEntries     []QBOJournalEntry      `json:"journal_entries"`
	Invoices           []QBOSalesDoc          `json:"invoices"`
	CreditMemos        []QBOSalesDoc          `json:"credit_memos"`
	SalesReceipts      []QBOSalesDoc          `json:"sales_receipts"`
	RefundReceipts     []QBOSalesDoc          `json:"refund_receipts"`
	Purchases          []QBOPurchase          `json:"purchases"`
	Bills              []QBOBill              `json:"bills"`
	VendorCredits      []QBOBill              `json:"vendor_credits"`
	Payments           []QBOPayment           `json:"payments"`
	BillPayments       []QBOBillPayment       `json:"bill_payments"`
	CreditCardPayments []QBOCreditCardPayment `json:"credit_card_payments"`
	Deposits           []QBODeposit           `json:"deposits"`
	Transfers          []QBOTransfer          `json:"transfers"`
	TrialBalance       []QBOTrialBalanceRow   `json:"trial_balance,omitempty"`
	AsOfDate           string                 `json:"as_of_date,omitempty"`
	Progress           io.Writer              `json:"-"`
}

// QBOLoadOptions filters paginated QBO CLI pulls (e.g. by date window or limit).
type QBOLoadOptions struct {
	RealmID   string
	StartDate string
	EndDate   string
	Sandbox   bool
	MaxPerObj int       // 0 = paginate all records
	Progress  io.Writer // Optional stderr progress stream
}

// QBOTieOutDiff reports any penny variance between QBO Trial Balance and OpenBooks Trial Balance.
type QBOTieOutDiff struct {
	AccountCode     string `json:"account_code"`
	AccountName     string `json:"account_name"`
	QBODebitMinor   int64  `json:"qbo_debit_minor"`
	QBOCreditMinor  int64  `json:"qbo_credit_minor"`
	OpenDebitMinor  int64  `json:"openbooks_debit_minor"`
	OpenCreditMinor int64  `json:"openbooks_credit_minor"`
	VarianceMinor   int64  `json:"variance_minor"`
}

// QBOImportReport summarizes full migration counts across every QBO entity & transaction type
// and proves penny-exact QBO-to-OpenBooks Trial Balance tie-out.
type QBOImportReport struct {
	EntitySlug             string          `json:"entity_slug"`
	AccountsImported       int             `json:"accounts_imported"`
	AccountsSkipped        int             `json:"accounts_skipped"`
	DimensionsCreated      int             `json:"dimensions_created"`
	CounterpartiesImported int             `json:"counterparties_imported"`
	EntriesImported        int             `json:"entries_imported"`
	EntriesReplayed        int             `json:"entries_replayed"`
	SkippedZeroOrEmpty     int             `json:"skipped_zero_or_empty"`
	CountsByType           map[string]int  `json:"counts_by_type"`
	TieOutChecked          bool            `json:"tie_out_checked"`
	TieOutMatched          bool            `json:"tie_out_matched"`
	TieOutDiffs            []QBOTieOutDiff `json:"tie_out_diffs,omitempty"`
}

// LoadQBOBundleFromDir reads an offline directory of QBO JSON files covering all entities and transactions.
func LoadQBOBundleFromDir(dir string) (QBOBundle, error) {
	var b QBOBundle
	loaders := []struct {
		file string
		fn   func(string) error
	}{
		{"accounts.json", func(p string) error { return readOptionalQBOList(p, "Account", &b.Accounts) }},
		{"classes.json", func(p string) error { return readOptionalQBOList(p, "Class", &b.Classes) }},
		{"departments.json", func(p string) error { return readOptionalQBOList(p, "Department", &b.Departments) }},
		{"items.json", func(p string) error { return readOptionalQBOList(p, "Item", &b.Items) }},
		{"customers.json", func(p string) error { return readOptionalQBOList(p, "Customer", &b.Customers) }},
		{"vendors.json", func(p string) error { return readOptionalQBOList(p, "Vendor", &b.Vendors) }},
		{"journal_entries.json", func(p string) error { return readOptionalQBOList(p, "JournalEntry", &b.JournalEntries) }},
		{"invoices.json", func(p string) error { return readOptionalQBOList(p, "Invoice", &b.Invoices) }},
		{"credit_memos.json", func(p string) error { return readOptionalQBOList(p, "CreditMemo", &b.CreditMemos) }},
		{"sales_receipts.json", func(p string) error { return readOptionalQBOList(p, "SalesReceipt", &b.SalesReceipts) }},
		{"refund_receipts.json", func(p string) error { return readOptionalQBOList(p, "RefundReceipt", &b.RefundReceipts) }},
		{"purchases.json", func(p string) error { return readOptionalQBOList(p, "Purchase", &b.Purchases) }},
		{"bills.json", func(p string) error { return readOptionalQBOList(p, "Bill", &b.Bills) }},
		{"vendor_credits.json", func(p string) error { return readOptionalQBOList(p, "VendorCredit", &b.VendorCredits) }},
		{"payments.json", func(p string) error { return readOptionalQBOList(p, "Payment", &b.Payments) }},
		{"bill_payments.json", func(p string) error { return readOptionalQBOList(p, "BillPayment", &b.BillPayments) }},
		{"credit_card_payments.json", func(p string) error {
			return readOptionalQBOList(p, "CreditCardPaymentTxn", &b.CreditCardPayments)
		}},
		{"deposits.json", func(p string) error { return readOptionalQBOList(p, "Deposit", &b.Deposits) }},
		{"transfers.json", func(p string) error { return readOptionalQBOList(p, "Transfer", &b.Transfers) }},
	}
	for _, ld := range loaders {
		if err := ld.fn(filepath.Join(dir, ld.file)); err != nil {
			return b, err
		}
	}
	tbPath := filepath.Join(dir, "trial_balance.json")
	if raw, err := os.ReadFile(tbPath); err == nil { //nolint:gosec // user-selected import directory
		rows, asOf, parseErr := ParseQBOTrialBalanceJSON(raw, "USD")
		if parseErr != nil {
			return b, fmt.Errorf("parse %s: %w", tbPath, parseErr)
		}
		b.TrialBalance = rows
		b.AsOfDate = asOf
	}
	return b, nil
}

// LoadQBOBundleFromCLI invokes the user's already-authenticated local `qbo` CLI read-only
// with full pagination (1,000 rows/page) across all QBO entities and transactions.
func LoadQBOBundleFromCLI(ctx context.Context, runner CommandRunner, opts QBOLoadOptions) (QBOBundle, error) {
	if runner == nil {
		runner = DefaultCommandRunner
	}

	var b QBOBundle
	b.Progress = opts.Progress
	if err := fetchPaginatedQBO(ctx, runner, opts, "account", "Account", false, &b.Accounts); err != nil {
		return b, fmt.Errorf("qbo accounts: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "class", "Class", false, &b.Classes); err != nil {
		return b, fmt.Errorf("qbo classes: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "department", "Department", false, &b.Departments); err != nil {
		return b, fmt.Errorf("qbo departments: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "item", "Item", false, &b.Items); err != nil {
		return b, fmt.Errorf("qbo items: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "customer", "Customer", false, &b.Customers); err != nil {
		return b, fmt.Errorf("qbo customers: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "vendor", "Vendor", false, &b.Vendors); err != nil {
		return b, fmt.Errorf("qbo vendors: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "journalentry", "JournalEntry", true, &b.JournalEntries); err != nil {
		return b, fmt.Errorf("qbo journalentries: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "invoice", "Invoice", true, &b.Invoices); err != nil {
		return b, fmt.Errorf("qbo invoices: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "creditmemo", "CreditMemo", true, &b.CreditMemos); err != nil {
		return b, fmt.Errorf("qbo creditmemos: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "salesreceipt", "SalesReceipt", true, &b.SalesReceipts); err != nil {
		return b, fmt.Errorf("qbo salesreceipts: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "refundreceipt", "RefundReceipt", true, &b.RefundReceipts); err != nil {
		return b, fmt.Errorf("qbo refundreceipts: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "purchase", "Purchase", true, &b.Purchases); err != nil {
		return b, fmt.Errorf("qbo purchases: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "bill", "Bill", true, &b.Bills); err != nil {
		return b, fmt.Errorf("qbo bills: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "vendorcredit", "VendorCredit", true, &b.VendorCredits); err != nil {
		return b, fmt.Errorf("qbo vendorcredits: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "payment", "Payment", true, &b.Payments); err != nil {
		return b, fmt.Errorf("qbo payments: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "billpayment", "BillPayment", true, &b.BillPayments); err != nil {
		return b, fmt.Errorf("qbo billpayments: %w", err)
	}
	if err := fetchPaginatedQBOQuery(ctx, runner, opts, "CreditCardPayment", "CreditCardPaymentTxn", true, &b.CreditCardPayments); err != nil {
		return b, fmt.Errorf("qbo creditcardpayments: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "deposit", "Deposit", true, &b.Deposits); err != nil {
		return b, fmt.Errorf("qbo deposits: %w", err)
	}
	if err := fetchPaginatedQBO(ctx, runner, opts, "transfer", "Transfer", true, &b.Transfers); err != nil {
		return b, fmt.Errorf("qbo transfers: %w", err)
	}

	tbArgs := []string{"report", "trial-balance"}
	if opts.StartDate == "" {
		if opts.RealmID != "" {
			tbArgs = append(tbArgs, "--company-id", opts.RealmID)
		}
		if opts.Sandbox {
			tbArgs = append(tbArgs, "--sandbox")
		}
		tbArgs = append(tbArgs, "--start-date", "2000-01-01")
		if opts.EndDate != "" {
			tbArgs = append(tbArgs, "--end-date", opts.EndDate)
		}
		tbArgs = append(tbArgs, "--json")
		if raw, err := runner(ctx, "qbo", tbArgs...); err == nil {
			rows, asOf, pErr := ParseQBOTrialBalanceJSON(raw, "USD")
			if pErr == nil {
				b.TrialBalance = rows
				b.AsOfDate = asOf
			}
		}
	}
	return b, nil
}

func fetchPaginatedQBO[T any](ctx context.Context, runner CommandRunner, opts QBOLoadOptions, cliEntity, qboKey string, filterTxnDate bool, dest *[]T) error {
	const pageSize = 1000
	offset := 1
	// Master data (accounts, items, classes, departments, customers, vendors) must never be
	// truncated by MaxPerObj (transactions need full Account/Item lookup tables) and must
	// include inactive historical records (`Active IN (true, false)`).
	maxObj := 0
	if filterTxnDate {
		maxObj = opts.MaxPerObj
	}
	includeInactive := !filterTxnDate
	for {
		limit := pageSize
		if maxObj > 0 && len(*dest)+limit > maxObj {
			limit = maxObj - len(*dest)
			if limit <= 0 {
				break
			}
		}
		args := []string{"list", cliEntity, "--limit", strconv.Itoa(limit), "--offset", strconv.Itoa(offset), "--json", "--results-only"}
		if opts.RealmID != "" {
			args = append(args, "--company-id", opts.RealmID)
		}
		if opts.Sandbox {
			args = append(args, "--sandbox")
		}
		if filterTxnDate {
			var clauses []string
			if opts.StartDate != "" {
				clauses = append(clauses, fmt.Sprintf("TxnDate >= '%s'", opts.StartDate))
			}
			if opts.EndDate != "" {
				clauses = append(clauses, fmt.Sprintf("TxnDate <= '%s'", opts.EndDate))
			}
			if len(clauses) > 0 {
				args = append(args, "--where", strings.Join(clauses, " AND "))
			}
		} else if includeInactive {
			args = append(args, "--where", "Active IN (true, false)")
		}

		raw, err := runner(ctx, "qbo", args...)
		if err != nil {
			// qbo CLI exits with semantic code 3 ("empty") when a query matches zero records.
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == 3 {
				break
			}
			if includeInactive && offset == 1 {
				// Fallback if a mock/sandbox entity does not support Active filter.
				includeInactive = false
				continue
			}
			if offset == 1 {
				return err
			}
			break
		}
		var page []T
		if err := decodeQBOList(raw, qboKey, &page); err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		*dest = append(*dest, page...)
		if opts.Progress != nil && (len(*dest)%2000 == 0 || len(page) < limit) {
			_, _ = fmt.Fprintf(opts.Progress, "qbo pull: %-14s %d\n", cliEntity, len(*dest))
		}
		if len(page) < limit || (maxObj > 0 && len(*dest) >= maxObj) {
			break
		}
		offset += len(page)
	}
	return nil
}

// fetchPaginatedQBOQuery uses `qbo query` directly for QBO entities (such as CreditCardPayment)
// that do not have a `qbo list <alias>` shorthand.
func fetchPaginatedQBOQuery[T any](ctx context.Context, runner CommandRunner, opts QBOLoadOptions, qboTable, qboKey string, filterTxnDate bool, dest *[]T) error {
	const pageSize = 1000
	offset := 1
	maxObj := 0
	if filterTxnDate {
		maxObj = opts.MaxPerObj
	}
	for {
		limit := pageSize
		if maxObj > 0 && len(*dest)+limit > maxObj {
			limit = maxObj - len(*dest)
			if limit <= 0 {
				break
			}
		}
		query := "SELECT * FROM " + qboTable
		if filterTxnDate {
			var clauses []string
			if opts.StartDate != "" {
				clauses = append(clauses, fmt.Sprintf("TxnDate >= '%s'", opts.StartDate))
			}
			if opts.EndDate != "" {
				clauses = append(clauses, fmt.Sprintf("TxnDate <= '%s'", opts.EndDate))
			}
			if len(clauses) > 0 {
				query += " WHERE " + strings.Join(clauses, " AND ")
			}
		}
		query += fmt.Sprintf(" STARTPOSITION %d MAXRESULTS %d", offset, limit)

		args := []string{"query", query, "--json"}
		if opts.RealmID != "" {
			args = append(args, "--company-id", opts.RealmID)
		}
		if opts.Sandbox {
			args = append(args, "--sandbox")
		}
		raw, err := runner(ctx, "qbo", args...)
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == 3 {
				break
			}
			if offset == 1 {
				return err
			}
			break
		}
		var page []T
		if err := decodeQBOList(raw, qboKey, &page); err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		*dest = append(*dest, page...)
		if opts.Progress != nil && (len(*dest)%2000 == 0 || len(page) < limit) {
			_, _ = fmt.Fprintf(opts.Progress, "qbo pull: %-14s %d\n", strings.ToLower(qboTable), len(*dest))
		}
		if len(page) < limit || (maxObj > 0 && len(*dest) >= maxObj) {
			break
		}
		offset += len(page)
	}
	return nil
}

// ParseQBOTrialBalanceJSON extracts account debit/credit minor units from a QBO TrialBalance report JSON.
func ParseQBOTrialBalanceJSON(raw []byte, ccy domain.Currency) ([]QBOTrialBalanceRow, string, error) {
	if ccy == "" {
		ccy = "USD"
	}
	var doc struct {
		Header struct {
			EndPeriod string `json:"EndPeriod"`
		} `json:"Header"`
		Rows struct {
			Row []qboReportRow `json:"Row"`
		} `json:"Rows"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, "", fmt.Errorf("decode qbo trial balance: %w", err)
	}
	var out []QBOTrialBalanceRow
	var walk func(rows []qboReportRow) error
	walk = func(rows []qboReportRow) error {
		for _, r := range rows {
			// QBO TrialBalance rows may have type="Data" OR omit "type" on leaf ColData rows (excluding Summary/Section headers).
			if (r.Type == "Data" || r.Type == "") && len(r.ColData) >= 3 && r.Group == "" {
				acctID := strings.TrimSpace(r.ColData[0].ID)
				acctName := strings.TrimSpace(r.ColData[0].Value)
				if acctName == "" || strings.EqualFold(acctName, "TOTAL") {
					continue
				}
				var dr, cr int64
				if v := strings.TrimSpace(r.ColData[1].Value); v != "" {
					m, err := parseAmountString(v, ccy)
					if err != nil {
						return fmt.Errorf("qbo tb debit %q for %s: %w", v, acctName, err)
					}
					dr = m
				}
				if v := strings.TrimSpace(r.ColData[2].Value); v != "" {
					m, err := parseAmountString(v, ccy)
					if err != nil {
						return fmt.Errorf("qbo tb credit %q for %s: %w", v, acctName, err)
					}
					cr = m
				}
				out = append(out, QBOTrialBalanceRow{AccountID: acctID, AccountName: acctName, DebitMinor: dr, CreditMinor: cr})
			}
			if len(r.Rows.Row) > 0 {
				if err := walk(r.Rows.Row); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(doc.Rows.Row); err != nil {
		return nil, "", err
	}
	return out, doc.Header.EndPeriod, nil
}

type qboReportRow struct {
	Type    string `json:"type"`
	Group   string `json:"group"`
	ColData []struct {
		Value string `json:"value"`
		ID    string `json:"id"`
	} `json:"ColData"`
	Rows struct {
		Row []qboReportRow `json:"Row"`
	} `json:"Rows"`
}

func readOptionalQBOList[T any](path, entityKey string, dest *[]T) error {
	raw, err := os.ReadFile(path) //nolint:gosec // user-selected import directory
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	return decodeQBOList(raw, entityKey, dest)
}

func decodeQBOList[T any](raw []byte, entityKey string, dest *[]T) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '[' {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		if err := dec.Decode(dest); err != nil {
			return fmt.Errorf("decode %s array: %w", entityKey, err)
		}
		return nil
	}
	var wrapper struct {
		QueryResponse map[string]json.RawMessage `json:"QueryResponse"`
	}
	if err := json.Unmarshal(trimmed, &wrapper); err != nil {
		return fmt.Errorf("decode %s wrapper: %w", entityKey, err)
	}
	if inner, ok := wrapper.QueryResponse[entityKey]; ok {
		dec := json.NewDecoder(bytes.NewReader(inner))
		dec.UseNumber()
		if err := dec.Decode(dest); err != nil {
			return fmt.Errorf("decode QueryResponse.%s: %w", entityKey, err)
		}
	}
	return nil
}

func mapQBOAccountType(qboType, qboSubType string) (domain.AccountType, string) {
	sub := strings.ToLower(strings.TrimSpace(qboSubType))
	if sub == "" {
		sub = "other"
	}
	switch strings.ToLower(strings.TrimSpace(qboType)) {
	case "bank":
		return domain.AccountAsset, "bank"
	case "accounts receivable":
		return domain.AccountAsset, "accounts_receivable"
	case "other current asset", "fixed asset", "other asset":
		if strings.Contains(sub, "undeposited") {
			return domain.AccountAsset, "undeposited_funds"
		}
		return domain.AccountAsset, sub
	case "accounts payable":
		return domain.AccountLiability, "accounts_payable"
	case "credit card":
		return domain.AccountLiability, "credit_card"
	case "other current liability", "long term liability":
		return domain.AccountLiability, sub
	case "equity":
		return domain.AccountEquity, sub
	case "income", "other income":
		return domain.AccountRevenue, sub
	case "cost of goods sold":
		return domain.AccountExpense, "cogs"
	default:
		return domain.AccountExpense, sub
	}
}

func slugifyQBO(name, fallback string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 48 {
		s = strings.TrimRight(s[:48], "-")
	}
	if _, err := domain.ValidateSlug(s); err != nil {
		return strings.ToLower(fallback)
	}
	return s
}

var (
	_ = sort.Strings
	_ = auth.LocalOwnerActor
	_ = errfmt.ExitInvariantViolation
	_ = ledger.New
)
