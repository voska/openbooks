package adapters

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
)

type qboImportCtx struct {
	ent                ledger.Entity
	idToCode           map[string]string
	nameToCode         map[string]string
	itemIncomeAcct     map[string]string // QBO Item ID -> Account Code
	itemExpenseAcct    map[string]string // QBO Item ID -> Account Code
	classIDToCode      map[string]string
	deptIDToCode       map[string]string
	defaultARCode      string
	defaultAPCode      string
	arByCurrency       map[domain.Currency]string
	apByCurrency       map[domain.Currency]string
	defaultUndepCode   string
	defaultTaxCode     string
	defaultDiscCode    string
	defaultIncomeCode  string
	defaultExpenseCode string
	defaultFXRoundCode string
	existingIdemKeys   map[string]bool
}

// ImportQBOBundle imports QBO Chart of Accounts, Dimensions (Classes/Departments),
// Customers & Vendors (1099 flags), AND all QBO transaction types (JournalEntries,
// Invoices, CreditMemos, SalesReceipts, Purchases, Bills, VendorCredits, Payments,
// BillPayments, Deposits, Transfers) idempotently, then verifies Trial Balance tie-out.
func ImportQBOBundle(ctx context.Context, svc *ledger.Service, actor auth.Actor, entitySlug string, b QBOBundle) (QBOImportReport, error) {
	ent, err := svc.GetEntity(ctx, actor, entitySlug)
	if err != nil {
		return QBOImportReport{}, err
	}
	rep := QBOImportReport{
		EntitySlug:   ent.Slug,
		CountsByType: map[string]int{},
	}

	existingAccts, err := svc.ListAccounts(ctx, actor, ent.Slug, true)
	if err != nil {
		return QBOImportReport{}, err
	}
	byCode := map[string]ledger.Account{}
	qctx := &qboImportCtx{
		ent:              ent,
		idToCode:         map[string]string{},
		nameToCode:       map[string]string{},
		itemIncomeAcct:   map[string]string{},
		itemExpenseAcct:  map[string]string{},
		classIDToCode:    map[string]string{},
		deptIDToCode:     map[string]string{},
		arByCurrency:     map[domain.Currency]string{},
		apByCurrency:     map[domain.Currency]string{},
		existingIdemKeys: map[string]bool{},
	}
	for _, a := range existingAccts {
		byCode[a.Code] = a
		qctx.nameToCode[strings.ToLower(strings.TrimSpace(a.Name))] = a.Code
		qctx.registerDefaultAccount(a)
	}

	// Preload existing idempotency keys for fast O(1) replay tracking even at 30,000+ transactions.
	idemRows, err := svc.DB().SQL.QueryContext(ctx, svc.DB().Rebind(`SELECT idem_key FROM idempotency_keys WHERE entity_id = ?`), ent.ID)
	if err == nil {
		for idemRows.Next() {
			var k string
			if idemRows.Scan(&k) == nil {
				qctx.existingIdemKeys[k] = true
			}
		}
		_ = idemRows.Close()
	}

	// 1. Chart of Accounts (handle duplicate QBO AcctNum collisions by falling back to QBO-<ID>).
	for _, qa := range b.Accounts {
		code := strings.TrimSpace(qa.AcctNum)
		if code == "" {
			code = "QBO-" + strings.TrimSpace(qa.ID)
		}
		name := strings.TrimSpace(qa.Name)
		if name == "" {
			name = strings.TrimSpace(qa.FullyQualified)
		}
		if existing, exists := byCode[code]; exists && !strings.EqualFold(existing.Name, name) && !strings.EqualFold(existing.Name, qa.FullyQualified) {
			code = "QBO-" + strings.TrimSpace(qa.ID)
		}

		qctx.idToCode[qa.ID] = code
		qctx.nameToCode[strings.ToLower(name)] = code
		if qa.FullyQualified != "" {
			qctx.nameToCode[strings.ToLower(strings.TrimSpace(qa.FullyQualified))] = code
		}

		if existing, exists := byCode[code]; exists {
			qctx.registerDefaultAccount(existing)
			rep.AccountsSkipped++
			continue
		}
		aType, subType := mapQBOAccountType(qa.AccountType, qa.AccountSubType)
		ccy := ent.FunctionalCurrency
		if qa.CurrencyRef != nil && qa.CurrencyRef.Value != "" {
			if parsed, pErr := domain.ParseCurrency(qa.CurrencyRef.Value); pErr == nil {
				ccy = parsed
			}
		}
		acct, err := svc.CreateAccount(ctx, actor, ent.Slug, ledger.CreateAccountInput{
			Code:        code,
			Name:        name,
			AccountType: aType,
			SubType:     subType,
			Currency:    ccy,
		})
		if err != nil {
			return rep, fmt.Errorf("import qbo account %s (%s): %w", code, name, err)
		}
		byCode[code] = acct
		qctx.registerDefaultAccount(acct)
		rep.AccountsImported++
	}

	// Ensure fallback system accounts exist if QBO transactions reference AR/AP/Undeposited/Tax/Discounts without explicit QBO accounts.
	ensureFallback := func(ptr *string, code, name string, aType domain.AccountType, sub string) error {
		if *ptr != "" {
			return nil
		}
		if _, exists := byCode[code]; !exists {
			acct, err := svc.CreateAccount(ctx, actor, ent.Slug, ledger.CreateAccountInput{
				Code: code, Name: name, AccountType: aType, SubType: sub, Currency: ent.FunctionalCurrency,
			})
			if err != nil {
				return err
			}
			byCode[code] = acct
		}
		*ptr = code
		return nil
	}
	if err := ensureFallback(&qctx.defaultARCode, "1100", "Accounts Receivable", domain.AccountAsset, "accounts_receivable"); err != nil {
		return rep, err
	}
	if err := ensureFallback(&qctx.defaultAPCode, "2000", "Accounts Payable", domain.AccountLiability, "accounts_payable"); err != nil {
		return rep, err
	}
	if err := ensureFallback(&qctx.defaultUndepCode, "1150", "Undeposited Funds", domain.AccountAsset, "undeposited_funds"); err != nil {
		return rep, err
	}
	if err := ensureFallback(&qctx.defaultTaxCode, "2250", "Sales Tax Payable", domain.AccountLiability, "sales_tax_payable"); err != nil {
		return rep, err
	}
	if err := ensureFallback(&qctx.defaultDiscCode, "4090", "Discounts Given", domain.AccountRevenue, "other"); err != nil {
		return rep, err
	}
	if err := ensureFallback(&qctx.defaultIncomeCode, "4000", "Uncategorized Income", domain.AccountRevenue, "other"); err != nil {
		return rep, err
	}
	if err := ensureFallback(&qctx.defaultExpenseCode, "6999", "Uncategorized Expense", domain.AccountExpense, "operating_expense"); err != nil {
		return rep, err
	}
	if err := ensureFallback(&qctx.defaultFXRoundCode, "7100", "Realized FX Gain/Loss", domain.AccountExpense, "fx_gain_loss"); err != nil {
		return rep, err
	}

	// 2. Map QBO Items -> GL Accounts.
	for _, it := range b.Items {
		if it.IncomeAccountRef != nil {
			if code := qctx.resolveRef(it.IncomeAccountRef); code != "" {
				qctx.itemIncomeAcct[it.ID] = code
			}
		}
		if it.ExpenseAccountRef != nil {
			if code := qctx.resolveRef(it.ExpenseAccountRef); code != "" {
				qctx.itemExpenseAcct[it.ID] = code
			}
		}
	}

	// 3. Dimensions: Classes & Departments.
	if len(b.Classes) > 0 {
		if _, err := svc.CreateDimension(ctx, actor, ent.Slug, "class", "Class"); err == nil {
			rep.DimensionsCreated++
		}
		for _, cl := range b.Classes {
			valCode := slugifyQBO(cl.Name, "class-"+cl.ID)
			qctx.classIDToCode[cl.ID] = valCode
			_, _ = svc.CreateDimensionValue(ctx, actor, ent.Slug, "class", valCode, cl.Name)
		}
	}
	if len(b.Departments) > 0 {
		if _, err := svc.CreateDimension(ctx, actor, ent.Slug, "department", "Department"); err == nil {
			rep.DimensionsCreated++
		}
		for _, dp := range b.Departments {
			valCode := slugifyQBO(dp.Name, "dept-"+dp.ID)
			qctx.deptIDToCode[dp.ID] = valCode
			_, _ = svc.CreateDimensionValue(ctx, actor, ent.Slug, "department", valCode, dp.Name)
		}
	}

	// 4. Counterparties: Customers & Vendors (preserving Vendor1099 flags!).
	existingCPs, _ := svc.ListCounterparties(ctx, actor, ent.Slug)
	cpCodes := map[string]bool{}
	for _, cp := range existingCPs {
		cpCodes[cp.Code] = true
	}
	for _, cu := range b.Customers {
		code := slugifyQBO("cust-"+cu.ID+"-"+cu.DisplayName, "cust-"+cu.ID)
		if cpCodes[code] {
			continue
		}
		email := ""
		if cu.PrimaryEmailAddr != nil {
			email = cu.PrimaryEmailAddr.Address
		}
		ccy := ent.FunctionalCurrency
		if cu.CurrencyRef != nil && cu.CurrencyRef.Value != "" {
			if p, pErr := domain.ParseCurrency(cu.CurrencyRef.Value); pErr == nil {
				ccy = p
			}
		}
		name := strings.TrimSpace(cu.DisplayName)
		if name == "" {
			name = "QBO Customer " + cu.ID
		}
		if _, err := svc.CreateCounterparty(ctx, actor, ent.Slug, ledger.CreateCounterpartyInput{
			Code: code, Name: name, Email: email, IsCustomer: true, DefaultCurrency: ccy,
		}); err == nil {
			cpCodes[code] = true
			rep.CounterpartiesImported++
		}
	}
	for _, ve := range b.Vendors {
		code := slugifyQBO("vend-"+ve.ID+"-"+ve.DisplayName, "vend-"+ve.ID)
		if cpCodes[code] {
			continue
		}
		email := ""
		if ve.PrimaryEmailAddr != nil {
			email = ve.PrimaryEmailAddr.Address
		}
		ccy := ent.FunctionalCurrency
		if ve.CurrencyRef != nil && ve.CurrencyRef.Value != "" {
			if p, pErr := domain.ParseCurrency(ve.CurrencyRef.Value); pErr == nil {
				ccy = p
			}
		}
		name := strings.TrimSpace(ve.DisplayName)
		if name == "" {
			name = "QBO Vendor " + ve.ID
		}
		if _, err := svc.CreateCounterparty(ctx, actor, ent.Slug, ledger.CreateCounterpartyInput{
			Code: code, Name: name, Email: email, IsVendor: true, DefaultCurrency: ccy, Is1099Eligible: ve.Vendor1099,
		}); err == nil {
			cpCodes[code] = true
			rep.CounterpartiesImported++
		}
	}

	// Helper to post any translated QBO transaction idempotently (with multi-line foreign FX rounding balancing).
	processed := 0
	postTxn := func(txnType string, in ledger.PostEntryInput) error {
		if len(in.Lines) < 2 {
			rep.SkippedZeroOrEmpty++
			return nil
		}
		if qctx.existingIdemKeys[in.IdempotencyKey] {
			rep.EntriesReplayed++
			return nil
		}
		qctx.balanceForeignFXRounding(&in)
		if _, err := svc.PostEntry(ctx, actor, ent.Slug, in); err != nil {
			return fmt.Errorf("import qbo %s (%s): %w", txnType, in.IdempotencyKey, err)
		}
		qctx.existingIdemKeys[in.IdempotencyKey] = true
		rep.EntriesImported++
		rep.CountsByType[txnType]++
		processed++
		if b.Progress != nil && processed%1000 == 0 {
			_, _ = fmt.Fprintf(b.Progress, "qbo import: %d entries posted (%s)...\n", rep.EntriesImported, txnType)
		}
		return nil
	}

	// 5. Journal Entries
	for _, je := range b.JournalEntries {
		in, ok, err := qctx.buildJournalEntry(je)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("journal_entry", in); err != nil {
			return rep, err
		}
	}
	// 6. Invoices
	for _, inv := range b.Invoices {
		ccy, _ := qctx.resolveCurrencyAndFX(inv.CurrencyRef, inv.ExchangeRate)
		in, ok, err := qctx.buildSalesDoc("invoice", domain.EntryKindInvoice, qctx.resolveARAccount(nil, ccy), false, inv)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("invoice", in); err != nil {
			return rep, err
		}
	}
	// 7. Credit Memos
	for _, cm := range b.CreditMemos {
		ccy, _ := qctx.resolveCurrencyAndFX(cm.CurrencyRef, cm.ExchangeRate)
		in, ok, err := qctx.buildSalesDoc("credit_memo", domain.EntryKindCreditNote, qctx.resolveARAccount(nil, ccy), true, cm)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("credit_memo", in); err != nil {
			return rep, err
		}
	}
	// 8. Sales Receipts
	for _, sr := range b.SalesReceipts {
		offset := qctx.resolveRef(sr.DepositToAccountRef)
		if offset == "" {
			offset = qctx.defaultUndepCode
		}
		in, ok, err := qctx.buildSalesDoc("sales_receipt", domain.EntryKindInvoice, offset, false, sr)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("sales_receipt", in); err != nil {
			return rep, err
		}
	}
	// 8b. Refund Receipts (legacy posting type: DR revenue lines + tax / CR RefundFrom DepositToAccountRef)
	for _, rr := range b.RefundReceipts {
		offset := qctx.resolveRef(rr.DepositToAccountRef)
		if offset == "" {
			offset = qctx.defaultUndepCode
		}
		in, ok, err := qctx.buildSalesDoc("refund_receipt", domain.EntryKindCreditNote, offset, true, rr)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("refund_receipt", in); err != nil {
			return rep, err
		}
	}
	// 9. Purchases (Check / Cash / CreditCard + CreditCard Refunds)
	for _, pu := range b.Purchases {
		in, ok, err := qctx.buildPurchase(pu)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("purchase", in); err != nil {
			return rep, err
		}
	}
	// 10. Bills
	for _, bl := range b.Bills {
		in, ok, err := qctx.buildBill("bill", domain.EntryKindBill, false, bl)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("bill", in); err != nil {
			return rep, err
		}
	}
	// 11. Vendor Credits
	for _, vc := range b.VendorCredits {
		in, ok, err := qctx.buildBill("vendor_credit", domain.EntryKindCreditNote, true, vc)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("vendor_credit", in); err != nil {
			return rep, err
		}
	}
	// 12. Customer Payments
	for _, pm := range b.Payments {
		in, ok, err := qctx.buildPayment(pm)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("payment", in); err != nil {
			return rep, err
		}
	}
	// 13. Vendor Bill Payments
	for _, bp := range b.BillPayments {
		in, ok, err := qctx.buildBillPayment(bp)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("bill_payment", in); err != nil {
			return rep, err
		}
	}
	// 13b. Credit Card Payments (QBO CreditCardPaymentTxn: DR CreditCard / CR Bank)
	for _, ccp := range b.CreditCardPayments {
		in, ok, err := qctx.buildCreditCardPayment(ccp)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("credit_card_payment", in); err != nil {
			return rep, err
		}
	}
	// 14. Deposits
	for _, dp := range b.Deposits {
		in, ok, err := qctx.buildDeposit(dp)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("deposit", in); err != nil {
			return rep, err
		}
	}
	// 15. Transfers
	for _, tr := range b.Transfers {
		in, ok, err := qctx.buildTransfer(tr)
		if err != nil {
			return rep, err
		}
		if !ok {
			rep.SkippedZeroOrEmpty++
			continue
		}
		if err := postTxn("transfer", in); err != nil {
			return rep, err
		}
	}

	// 16. Trial Balance Tie-Out Verification (penny-exact!).
	if len(b.TrialBalance) > 0 {
		rep.TieOutChecked = true
		asOf := b.AsOfDate
		if asOf == "" {
			asOf = domain.TodayUTC().String()
		}
		obTB, err := svc.TrialBalance(ctx, actor, ent.Slug, asOf, false)
		if err != nil {
			return rep, fmt.Errorf("compute openbooks trial balance for tie-out: %w", err)
		}
		obByCode := map[string]ledger.TrialBalanceRow{}
		for _, r := range obTB.Accounts {
			obByCode[r.Code] = r
		}

		qboByCode := map[string]QBOTrialBalanceRow{}
		for _, qr := range b.TrialBalance {
			code := ""
			if qr.AccountID != "" {
				code = qctx.idToCode[qr.AccountID]
			}
			if code == "" {
				code = qctx.nameToCode[strings.ToLower(strings.TrimSpace(qr.AccountName))]
			}
			if code == "" {
				code = qr.AccountName
			}
			qboByCode[code] = qr
		}

		allCodes := map[string]bool{}
		for c := range obByCode {
			allCodes[c] = true
		}
		for c := range qboByCode {
			allCodes[c] = true
		}
		sortedCodes := make([]string, 0, len(allCodes))
		for c := range allCodes {
			sortedCodes = append(sortedCodes, c)
		}
		sort.Strings(sortedCodes)

		for _, code := range sortedCodes {
			qr := qboByCode[code]
			or := obByCode[code]
			qboNet := qr.DebitMinor - qr.CreditMinor
			obNet := or.Debit.AmountMinor - or.Credit.AmountMinor
			if qboNet != obNet {
				name := or.Name
				if name == "" {
					name = qr.AccountName
				}
				rep.TieOutDiffs = append(rep.TieOutDiffs, QBOTieOutDiff{
					AccountCode:     code,
					AccountName:     name,
					QBODebitMinor:   qr.DebitMinor,
					QBOCreditMinor:  qr.CreditMinor,
					OpenDebitMinor:  or.Debit.AmountMinor,
					OpenCreditMinor: or.Credit.AmountMinor,
					VarianceMinor:   obNet - qboNet,
				})
			}
		}
		rep.TieOutMatched = len(rep.TieOutDiffs) == 0
		if !rep.TieOutMatched {
			return rep, errfmt.New(
				errfmt.ExitInvariantViolation,
				"qbo_tieout_mismatch",
				fmt.Sprintf("QBO Trial Balance tie-out found %d account variance(s)", len(rep.TieOutDiffs)),
				"Inspect tie_out_diffs for account-level variances before relying on migrated books.",
				nil,
			)
		}
	}

	return rep, nil
}

func (q *qboImportCtx) registerDefaultAccount(a ledger.Account) {
	lowerName := strings.ToLower(a.Name)
	ccy := a.Currency
	if ccy == "" {
		ccy = q.ent.FunctionalCurrency
	}
	switch a.SubType {
	case "accounts_receivable":
		isSpecificAR := strings.Contains(lowerName, "receivable") || strings.Contains(lowerName, "a/r")
		if _, exists := q.arByCurrency[ccy]; !exists || isSpecificAR {
			q.arByCurrency[ccy] = a.Code
		}
		if q.defaultARCode == "" || (ccy == q.ent.FunctionalCurrency && isSpecificAR) {
			q.defaultARCode = a.Code
		}
	case "accounts_payable":
		isSpecificAP := strings.Contains(lowerName, "payable") || strings.Contains(lowerName, "a/p")
		if _, exists := q.apByCurrency[ccy]; !exists || isSpecificAP {
			q.apByCurrency[ccy] = a.Code
		}
		if q.defaultAPCode == "" || (ccy == q.ent.FunctionalCurrency && isSpecificAP) {
			q.defaultAPCode = a.Code
		}
	case "undeposited_funds":
		if q.defaultUndepCode == "" {
			q.defaultUndepCode = a.Code
		}
	case "sales_tax_payable":
		if q.defaultTaxCode == "" {
			q.defaultTaxCode = a.Code
		}
	}
	if q.defaultUndepCode == "" && strings.Contains(lowerName, "undeposited funds") {
		q.defaultUndepCode = a.Code
	}
}

func (q *qboImportCtx) resolveARAccount(ref *QBORef, ccy domain.Currency) string {
	if c := q.resolveRef(ref); c != "" {
		return c
	}
	if c := q.arByCurrency[ccy]; c != "" {
		return c
	}
	return q.defaultARCode
}

func (q *qboImportCtx) resolveAPAccount(ref *QBORef, ccy domain.Currency) string {
	if c := q.resolveRef(ref); c != "" {
		return c
	}
	if c := q.apByCurrency[ccy]; c != "" {
		return c
	}
	return q.defaultAPCode
}

func (q *qboImportCtx) resolveRef(ref *QBORef) string {
	if ref == nil {
		return ""
	}
	if c := q.idToCode[strings.TrimSpace(ref.Value)]; c != "" {
		return c
	}
	if c := q.nameToCode[strings.ToLower(strings.TrimSpace(ref.Name))]; c != "" {
		return c
	}
	return ""
}

func (q *qboImportCtx) resolveCurrencyAndFX(ref *QBORef, exRate json.Number) (domain.Currency, string) {
	ccy := q.ent.FunctionalCurrency
	if ref != nil && ref.Value != "" {
		if p, err := domain.ParseCurrency(ref.Value); err == nil {
			ccy = p
		}
	}
	fxStr := strings.TrimSpace(exRate.String())
	if ccy == q.ent.FunctionalCurrency {
		return ccy, ""
	}
	if fxStr == "" || fxStr == "0" {
		fxStr = "1"
	}
	return ccy, fxStr
}

func (q *qboImportCtx) buildDims(classRef, deptRef *QBORef) map[string]string {
	dims := map[string]string{}
	if classRef != nil {
		if c := q.classIDToCode[classRef.Value]; c != "" {
			dims["class"] = c
		}
	}
	if deptRef != nil {
		if d := q.deptIDToCode[deptRef.Value]; d != "" {
			dims["department"] = d
		}
	}
	if len(dims) == 0 {
		return nil
	}
	return dims
}

func parseQBONumberMinor(num json.Number, ccy domain.Currency) (int64, error) {
	s := strings.TrimSpace(num.String())
	if s == "" {
		return 0, nil
	}
	// Trim trailing decimal precision cleanly if QBO sent e.g. "10.500000" -> "10.50".
	if dot := strings.IndexByte(s, '.'); dot != -1 {
		exp, err := ccy.Exponent()
		if err != nil {
			return 0, err
		}
		frac := strings.TrimRight(s[dot+1:], "0")
		if len(frac) > exp {
			frac = frac[:exp]
		}
		if frac == "" {
			s = s[:dot]
		} else {
			s = s[:dot+1] + frac
		}
	}
	m, err := domain.ParseMoney(s, ccy)
	if err != nil {
		return 0, err
	}
	return m.AmountMinor, nil
}

func (q *qboImportCtx) buildJournalEntry(je QBOJournalEntry) (ledger.PostEntryInput, bool, error) {
	ccy, fxStr := q.resolveCurrencyAndFX(je.CurrencyRef, je.ExchangeRate)
	var lines []ledger.JournalLineInput
	for _, ln := range je.Line {
		if ln.JournalEntryLineDetail == nil {
			continue
		}
		det := ln.JournalEntryLineDetail
		amtMinor, err := parseQBONumberMinor(ln.Amount, ccy)
		if err != nil {
			return ledger.PostEntryInput{}, false, fmt.Errorf("qbo je %s amount: %w", je.ID, err)
		}
		if amtMinor == 0 {
			continue
		}
		acctCode := q.resolveRef(&det.AccountRef)
		if acctCode == "" {
			return ledger.PostEntryInput{}, false, fmt.Errorf("qbo je %s references unknown account %q (%s)", je.ID, det.AccountRef.Value, det.AccountRef.Name)
		}
		dir := domain.DirectionDebit
		if strings.EqualFold(det.PostingType, "Credit") {
			dir = domain.DirectionCredit
		}
		if amtMinor < 0 {
			amtMinor = -amtMinor
			dir = flipDir(dir)
		}
		amt := amtMinor
		lines = append(lines, ledger.JournalLineInput{
			AccountCode: acctCode,
			Direction:   dir,
			Currency:    ccy,
			AmountMinor: &amt,
			FXRate:      fxStr,
			Memo:        ln.Description,
			Dimensions:  q.buildDims(det.ClassRef, det.DepartmentRef),
		})
	}
	if len(lines) < 2 {
		return ledger.PostEntryInput{}, false, nil
	}
	desc := strings.TrimSpace(je.PrivateNote)
	if desc == "" {
		desc = fmt.Sprintf("QBO JournalEntry #%s", je.ID)
	}
	return ledger.PostEntryInput{
		EntryDate:      je.TxnDate,
		IsAdjusting:    je.Adjustment,
		Description:    desc,
		Reference:      je.DocNumber,
		IdempotencyKey: "qbo:je:" + je.ID,
		Lines:          lines,
	}, true, nil
}

// buildSalesDoc translates QBO Invoice, CreditMemo, or SalesReceipt to a balanced JournalEntry.
// When isCredit==false (Invoice/SalesReceipt): DR offsetAcct (AR/Bank), CR revenue lines (+ CR sales tax).
// When isCredit==true (CreditMemo): DR revenue lines (+ DR sales tax), CR offsetAcct (AR).
func (q *qboImportCtx) buildSalesDoc(prefix string, kind domain.EntryKind, offsetAcct string, isCredit bool, doc QBOSalesDoc) (ledger.PostEntryInput, bool, error) {
	ccy, fxStr := q.resolveCurrencyAndFX(doc.CurrencyRef, doc.ExchangeRate)
	var (
		lines      []ledger.JournalLineInput
		netCredits int64
	)

	addLine := func(acct string, dir domain.Direction, minor int64, memo string, dims map[string]string) {
		if minor == 0 {
			return
		}
		if minor < 0 {
			minor = -minor
			dir = flipDir(dir)
		}
		amt := minor
		lines = append(lines, ledger.JournalLineInput{
			AccountCode: acct, Direction: dir, Currency: ccy, AmountMinor: &amt, FXRate: fxStr, Memo: memo, Dimensions: dims,
		})
		if dir == domain.DirectionCredit {
			netCredits += minor
		} else {
			netCredits -= minor
		}
	}

	revDir := domain.DirectionCredit
	if isCredit {
		revDir = domain.DirectionDebit
	}

	for _, ln := range flattenQBOLines(doc.Line) {
		switch ln.DetailType {
		case "SubTotalLineDetail", "DescriptionOnly", "":
			continue
		case "DiscountLineDetail":
			amt, err := parseQBONumberMinor(ln.Amount, ccy)
			if err != nil {
				return ledger.PostEntryInput{}, false, fmt.Errorf("qbo %s %s discount: %w", prefix, doc.ID, err)
			}
			discAcct := q.defaultDiscCode
			var classRef *QBORef
			if ln.DiscountLineDetail != nil {
				if c := q.resolveRef(ln.DiscountLineDetail.DiscountAccountRef); c != "" {
					discAcct = c
				}
				classRef = ln.DiscountLineDetail.ClassRef
			}
			// Discount opposes revenue direction.
			addLine(discAcct, flipDir(revDir), amt, ln.Description, q.buildDims(classRef, doc.DepartmentRef))
		case "SalesItemLineDetail":
			amt, err := parseQBONumberMinor(ln.Amount, ccy)
			if err != nil {
				return ledger.PostEntryInput{}, false, fmt.Errorf("qbo %s %s line: %w", prefix, doc.ID, err)
			}
			acct := ""
			var classRef *QBORef
			if ln.SalesItemLineDetail != nil {
				acct = q.resolveRef(ln.SalesItemLineDetail.ItemAccountRef)
				if acct == "" && ln.SalesItemLineDetail.ItemRef != nil {
					acct = q.itemIncomeAcct[ln.SalesItemLineDetail.ItemRef.Value]
				}
				classRef = ln.SalesItemLineDetail.ClassRef
			}
			if acct == "" {
				acct = q.defaultIncomeCode
			}
			addLine(acct, revDir, amt, ln.Description, q.buildDims(classRef, doc.DepartmentRef))
		}
	}

	if doc.TxnTaxDetail != nil {
		taxMinor, err := parseQBONumberMinor(doc.TxnTaxDetail.TotalTax, ccy)
		if err != nil {
			return ledger.PostEntryInput{}, false, fmt.Errorf("qbo %s %s tax: %w", prefix, doc.ID, err)
		}
		addLine(q.defaultTaxCode, revDir, taxMinor, "Sales tax", nil)
	}

	if netCredits == 0 || len(lines) == 0 {
		return ledger.PostEntryInput{}, false, nil
	}
	// Offset leg balances netCredits exactly.
	if netCredits > 0 {
		amt := netCredits
		lines = append(lines, ledger.JournalLineInput{AccountCode: offsetAcct, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &amt, FXRate: fxStr})
	} else {
		amt := -netCredits
		lines = append(lines, ledger.JournalLineInput{AccountCode: offsetAcct, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &amt, FXRate: fxStr})
	}

	custName := ""
	if doc.CustomerRef != nil {
		custName = doc.CustomerRef.Name
	}
	desc := fmt.Sprintf("QBO %s %s %s", prefix, doc.DocNumber, custName)
	return ledger.PostEntryInput{
		EntryDate:      doc.TxnDate,
		EntryKind:      kind,
		Description:    strings.TrimSpace(desc),
		Reference:      doc.DocNumber,
		Memo:           doc.PrivateNote,
		IdempotencyKey: fmt.Sprintf("qbo:%s:%s", prefix, doc.ID),
		Lines:          lines,
	}, true, nil
}

func (q *qboImportCtx) buildPurchase(pu QBOPurchase) (ledger.PostEntryInput, bool, error) {
	ccy, fxStr := q.resolveCurrencyAndFX(pu.CurrencyRef, pu.ExchangeRate)
	payAcct := q.resolveRef(pu.AccountRef)
	if payAcct == "" {
		return ledger.PostEntryInput{}, false, fmt.Errorf("qbo purchase %s missing AccountRef", pu.ID)
	}

	// Normal purchase (Credit=false): DR Expense lines, CR payAcct.
	// Credit card refund (Credit=true): CR Expense lines, DR payAcct.
	expDir := domain.DirectionDebit
	if pu.Credit {
		expDir = domain.DirectionCredit
	}

	var (
		lines     []ledger.JournalLineInput
		netDebits int64
	)
	for _, ln := range flattenQBOLines(pu.Line) {
		amt, err := parseQBONumberMinor(ln.Amount, ccy)
		if err != nil {
			return ledger.PostEntryInput{}, false, fmt.Errorf("qbo purchase %s line: %w", pu.ID, err)
		}
		if amt == 0 {
			continue
		}
		acct := ""
		var classRef *QBORef
		switch ln.DetailType {
		case "AccountBasedExpenseLineDetail":
			if ln.AccountBasedExpenseLineDetail != nil {
				acct = q.resolveRef(ln.AccountBasedExpenseLineDetail.AccountRef)
				classRef = ln.AccountBasedExpenseLineDetail.ClassRef
			}
		case "ItemBasedExpenseLineDetail":
			if ln.ItemBasedExpenseLineDetail != nil {
				if ln.ItemBasedExpenseLineDetail.ItemRef != nil {
					acct = q.itemExpenseAcct[ln.ItemBasedExpenseLineDetail.ItemRef.Value]
				}
				classRef = ln.ItemBasedExpenseLineDetail.ClassRef
			}
		default:
			continue
		}
		if acct == "" {
			acct = q.defaultExpenseCode
		}
		dir := expDir
		if amt < 0 {
			amt = -amt
			dir = flipDir(dir)
		}
		a := amt
		lines = append(lines, ledger.JournalLineInput{
			AccountCode: acct, Direction: dir, Currency: ccy, AmountMinor: &a, FXRate: fxStr, Memo: ln.Description, Dimensions: q.buildDims(classRef, pu.DepartmentRef),
		})
		if dir == domain.DirectionDebit {
			netDebits += amt
		} else {
			netDebits -= amt
		}
	}
	if pu.TxnTaxDetail != nil {
		taxMinor, err := parseQBONumberMinor(pu.TxnTaxDetail.TotalTax, ccy)
		if err != nil {
			return ledger.PostEntryInput{}, false, fmt.Errorf("qbo purchase %s tax: %w", pu.ID, err)
		}
		if taxMinor != 0 {
			dir := expDir
			if taxMinor < 0 {
				taxMinor = -taxMinor
				dir = flipDir(dir)
			}
			a := taxMinor
			lines = append(lines, ledger.JournalLineInput{
				AccountCode: q.defaultTaxCode, Direction: dir, Currency: ccy, AmountMinor: &a, FXRate: fxStr, Memo: "Purchase tax",
			})
			if dir == domain.DirectionDebit {
				netDebits += taxMinor
			} else {
				netDebits -= taxMinor
			}
		}
	}
	if netDebits == 0 || len(lines) == 0 {
		return ledger.PostEntryInput{}, false, nil
	}
	if netDebits > 0 {
		amt := netDebits
		lines = append(lines, ledger.JournalLineInput{AccountCode: payAcct, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &amt, FXRate: fxStr})
	} else {
		amt := -netDebits
		lines = append(lines, ledger.JournalLineInput{AccountCode: payAcct, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &amt, FXRate: fxStr})
	}

	entityName := ""
	if pu.EntityRef != nil {
		entityName = pu.EntityRef.Name
	}
	return ledger.PostEntryInput{
		EntryDate:      pu.TxnDate,
		EntryKind:      domain.EntryKindStandard,
		Description:    strings.TrimSpace(fmt.Sprintf("QBO Purchase (%s) %s", pu.PaymentType, entityName)),
		Reference:      pu.DocNumber,
		Memo:           pu.PrivateNote,
		IdempotencyKey: "qbo:purchase:" + pu.ID,
		Lines:          lines,
	}, true, nil
}

func (q *qboImportCtx) buildBill(prefix string, kind domain.EntryKind, isVendorCredit bool, bl QBOBill) (ledger.PostEntryInput, bool, error) {
	ccy, fxStr := q.resolveCurrencyAndFX(bl.CurrencyRef, bl.ExchangeRate)
	apAcct := q.resolveAPAccount(bl.APAccountRef, ccy)
	expDir := domain.DirectionDebit
	if isVendorCredit {
		expDir = domain.DirectionCredit
	}

	var (
		lines     []ledger.JournalLineInput
		netDebits int64
	)
	for _, ln := range flattenQBOLines(bl.Line) {
		amt, err := parseQBONumberMinor(ln.Amount, ccy)
		if err != nil {
			return ledger.PostEntryInput{}, false, fmt.Errorf("qbo %s %s line: %w", prefix, bl.ID, err)
		}
		if amt == 0 {
			continue
		}
		acct := ""
		var classRef *QBORef
		switch ln.DetailType {
		case "AccountBasedExpenseLineDetail":
			if ln.AccountBasedExpenseLineDetail != nil {
				acct = q.resolveRef(ln.AccountBasedExpenseLineDetail.AccountRef)
				classRef = ln.AccountBasedExpenseLineDetail.ClassRef
			}
		case "ItemBasedExpenseLineDetail":
			if ln.ItemBasedExpenseLineDetail != nil {
				if ln.ItemBasedExpenseLineDetail.ItemRef != nil {
					acct = q.itemExpenseAcct[ln.ItemBasedExpenseLineDetail.ItemRef.Value]
				}
				classRef = ln.ItemBasedExpenseLineDetail.ClassRef
			}
		default:
			continue
		}
		if acct == "" {
			acct = q.defaultExpenseCode
		}
		dir := expDir
		if amt < 0 {
			amt = -amt
			dir = flipDir(dir)
		}
		a := amt
		lines = append(lines, ledger.JournalLineInput{
			AccountCode: acct, Direction: dir, Currency: ccy, AmountMinor: &a, FXRate: fxStr, Memo: ln.Description, Dimensions: q.buildDims(classRef, bl.DepartmentRef),
		})
		if dir == domain.DirectionDebit {
			netDebits += amt
		} else {
			netDebits -= amt
		}
	}
	if bl.TxnTaxDetail != nil {
		taxMinor, err := parseQBONumberMinor(bl.TxnTaxDetail.TotalTax, ccy)
		if err != nil {
			return ledger.PostEntryInput{}, false, fmt.Errorf("qbo %s %s tax: %w", prefix, bl.ID, err)
		}
		if taxMinor != 0 {
			dir := expDir
			if taxMinor < 0 {
				taxMinor = -taxMinor
				dir = flipDir(dir)
			}
			a := taxMinor
			lines = append(lines, ledger.JournalLineInput{
				AccountCode: q.defaultTaxCode, Direction: dir, Currency: ccy, AmountMinor: &a, FXRate: fxStr, Memo: "Bill tax",
			})
			if dir == domain.DirectionDebit {
				netDebits += taxMinor
			} else {
				netDebits -= taxMinor
			}
		}
	}
	if netDebits == 0 || len(lines) == 0 {
		return ledger.PostEntryInput{}, false, nil
	}
	if netDebits > 0 {
		amt := netDebits
		lines = append(lines, ledger.JournalLineInput{AccountCode: apAcct, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &amt, FXRate: fxStr})
	} else {
		amt := -netDebits
		lines = append(lines, ledger.JournalLineInput{AccountCode: apAcct, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &amt, FXRate: fxStr})
	}

	vName := ""
	if bl.VendorRef != nil {
		vName = bl.VendorRef.Name
	}
	return ledger.PostEntryInput{
		EntryDate:      bl.TxnDate,
		EntryKind:      kind,
		Description:    strings.TrimSpace(fmt.Sprintf("QBO %s %s %s", prefix, bl.DocNumber, vName)),
		Reference:      bl.DocNumber,
		Memo:           bl.PrivateNote,
		IdempotencyKey: fmt.Sprintf("qbo:%s:%s", prefix, bl.ID),
		Lines:          lines,
	}, true, nil
}

func (q *qboImportCtx) buildPayment(pm QBOPayment) (ledger.PostEntryInput, bool, error) {
	ccy, fxStr := q.resolveCurrencyAndFX(pm.CurrencyRef, pm.ExchangeRate)
	amt, err := parseQBONumberMinor(pm.TotalAmt, ccy)
	if err != nil {
		return ledger.PostEntryInput{}, false, fmt.Errorf("qbo payment %s amount: %w", pm.ID, err)
	}
	if amt <= 0 {
		return ledger.PostEntryInput{}, false, nil
	}
	depAcct := q.resolveRef(pm.DepositToAccountRef)
	if depAcct == "" {
		depAcct = q.defaultUndepCode
	}
	arAcct := q.resolveARAccount(pm.ARAccountRef, ccy)
	if depAcct == arAcct {
		return ledger.PostEntryInput{}, false, nil
	}
	cName := ""
	if pm.CustomerRef != nil {
		cName = pm.CustomerRef.Name
	}
	a1, a2 := amt, amt
	return ledger.PostEntryInput{
		EntryDate:      pm.TxnDate,
		EntryKind:      domain.EntryKindPayment,
		Description:    strings.TrimSpace("QBO Customer Payment " + cName),
		IdempotencyKey: "qbo:payment:" + pm.ID,
		Lines: []ledger.JournalLineInput{
			{AccountCode: depAcct, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &a1, FXRate: fxStr},
			{AccountCode: arAcct, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &a2, FXRate: fxStr},
		},
	}, true, nil
}

func (q *qboImportCtx) buildBillPayment(bp QBOBillPayment) (ledger.PostEntryInput, bool, error) {
	ccy, fxStr := q.resolveCurrencyAndFX(bp.CurrencyRef, bp.ExchangeRate)
	amt, err := parseQBONumberMinor(bp.TotalAmt, ccy)
	if err != nil {
		return ledger.PostEntryInput{}, false, fmt.Errorf("qbo billpayment %s amount: %w", bp.ID, err)
	}
	if amt <= 0 {
		return ledger.PostEntryInput{}, false, nil
	}
	apAcct := q.resolveAPAccount(bp.APAccountRef, ccy)
	var bankAcct string
	if bp.CheckPayment != nil {
		bankAcct = q.resolveRef(bp.CheckPayment.BankAccountRef)
	}
	if bankAcct == "" && bp.CreditCardPayment != nil {
		bankAcct = q.resolveRef(bp.CreditCardPayment.CCAccountRef)
	}
	if bankAcct == "" {
		return ledger.PostEntryInput{}, false, fmt.Errorf("qbo billpayment %s missing bank/card account ref", bp.ID)
	}
	vName := ""
	if bp.VendorRef != nil {
		vName = bp.VendorRef.Name
	}
	a1, a2 := amt, amt
	return ledger.PostEntryInput{
		EntryDate:      bp.TxnDate,
		EntryKind:      domain.EntryKindPayment,
		Description:    strings.TrimSpace("QBO Bill Payment " + vName),
		IdempotencyKey: "qbo:billpayment:" + bp.ID,
		Lines: []ledger.JournalLineInput{
			{AccountCode: apAcct, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &a1, FXRate: fxStr},
			{AccountCode: bankAcct, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &a2, FXRate: fxStr},
		},
	}, true, nil
}

func (q *qboImportCtx) buildCreditCardPayment(ccp QBOCreditCardPayment) (ledger.PostEntryInput, bool, error) {
	ccy, fxStr := q.resolveCurrencyAndFX(ccp.CurrencyRef, ccp.ExchangeRate)
	amt, err := parseQBONumberMinor(ccp.Amount, ccy)
	if err != nil {
		return ledger.PostEntryInput{}, false, fmt.Errorf("qbo creditcardpayment %s amount: %w", ccp.ID, err)
	}
	if amt <= 0 {
		return ledger.PostEntryInput{}, false, nil
	}
	ccAcct := q.resolveRef(ccp.CreditCardAccountRef)
	bankAcct := q.resolveRef(ccp.BankAccountRef)
	if ccAcct == "" || bankAcct == "" {
		return ledger.PostEntryInput{}, false, fmt.Errorf("qbo creditcardpayment %s missing bank or credit card account ref", ccp.ID)
	}
	desc := strings.TrimSpace(ccp.Memo)
	if desc == "" {
		desc = fmt.Sprintf("QBO Credit Card Payment %s -> %s", bankAcct, ccAcct)
	}
	a1, a2 := amt, amt
	return ledger.PostEntryInput{
		EntryDate:      ccp.TxnDate,
		EntryKind:      domain.EntryKindPayment,
		Description:    desc,
		Memo:           ccp.PrivateNote,
		IdempotencyKey: "qbo:creditcardpayment:" + ccp.ID,
		Lines: []ledger.JournalLineInput{
			{AccountCode: ccAcct, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &a1, FXRate: fxStr},
			{AccountCode: bankAcct, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &a2, FXRate: fxStr},
		},
	}, true, nil
}

func (q *qboImportCtx) buildDeposit(dp QBODeposit) (ledger.PostEntryInput, bool, error) {
	ccy, fxStr := q.resolveCurrencyAndFX(dp.CurrencyRef, dp.ExchangeRate)
	depAcct := q.resolveRef(dp.DepositToAccountRef)
	if depAcct == "" {
		return ledger.PostEntryInput{}, false, fmt.Errorf("qbo deposit %s missing DepositToAccountRef", dp.ID)
	}

	var (
		lines      []ledger.JournalLineInput
		netCredits int64
	)
	for _, ln := range dp.Line {
		amt, err := parseQBONumberMinor(ln.Amount, ccy)
		if err != nil {
			return ledger.PostEntryInput{}, false, fmt.Errorf("qbo deposit %s line: %w", dp.ID, err)
		}
		if amt == 0 {
			continue
		}
		var acct string
		var classRef *QBORef
		if ln.DepositLineDetail != nil {
			acct = q.resolveRef(ln.DepositLineDetail.AccountRef)
			classRef = ln.DepositLineDetail.ClassRef
		}
		// LinkedTxn lines without DepositLineDetail come from Undeposited Funds!
		if acct == "" {
			acct = q.defaultUndepCode
		}
		dir := domain.DirectionCredit
		if amt < 0 {
			amt = -amt
			dir = domain.DirectionDebit
		}
		a := amt
		lines = append(lines, ledger.JournalLineInput{
			AccountCode: acct, Direction: dir, Currency: ccy, AmountMinor: &a, FXRate: fxStr, Memo: ln.Description, Dimensions: q.buildDims(classRef, dp.DepartmentRef),
		})
		if dir == domain.DirectionCredit {
			netCredits += amt
		} else {
			netCredits -= amt
		}
	}
	if dp.CashBack != nil {
		cbAmt, err := parseQBONumberMinor(dp.CashBack.Amount, ccy)
		if err != nil {
			return ledger.PostEntryInput{}, false, fmt.Errorf("qbo deposit %s cashback: %w", dp.ID, err)
		}
		if cbAmt > 0 {
			cbAcct := q.resolveRef(dp.CashBack.AccountRef)
			if cbAcct == "" {
				cbAcct = q.defaultExpenseCode
			}
			a := cbAmt
			lines = append(lines, ledger.JournalLineInput{
				AccountCode: cbAcct, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &a, FXRate: fxStr, Memo: dp.CashBack.Memo,
			})
			netCredits -= cbAmt
		}
	}
	if netCredits == 0 || len(lines) == 0 {
		return ledger.PostEntryInput{}, false, nil
	}
	if netCredits > 0 {
		amt := netCredits
		lines = append(lines, ledger.JournalLineInput{AccountCode: depAcct, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &amt, FXRate: fxStr})
	} else {
		amt := -netCredits
		lines = append(lines, ledger.JournalLineInput{AccountCode: depAcct, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &amt, FXRate: fxStr})
	}
	return ledger.PostEntryInput{
		EntryDate:      dp.TxnDate,
		EntryKind:      domain.EntryKindStandard,
		Description:    "QBO Deposit #" + dp.ID,
		Memo:           dp.PrivateNote,
		IdempotencyKey: "qbo:deposit:" + dp.ID,
		Lines:          lines,
	}, true, nil
}

func (q *qboImportCtx) buildTransfer(tr QBOTransfer) (ledger.PostEntryInput, bool, error) {
	ccy, fxStr := q.resolveCurrencyAndFX(tr.CurrencyRef, tr.ExchangeRate)
	amt, err := parseQBONumberMinor(tr.Amount, ccy)
	if err != nil {
		return ledger.PostEntryInput{}, false, fmt.Errorf("qbo transfer %s amount: %w", tr.ID, err)
	}
	if amt <= 0 {
		return ledger.PostEntryInput{}, false, nil
	}
	fromAcct := q.resolveRef(tr.FromAccountRef)
	toAcct := q.resolveRef(tr.ToAccountRef)
	if fromAcct == "" || toAcct == "" {
		return ledger.PostEntryInput{}, false, fmt.Errorf("qbo transfer %s missing from/to account ref", tr.ID)
	}
	a1, a2 := amt, amt
	return ledger.PostEntryInput{
		EntryDate:      tr.TxnDate,
		EntryKind:      domain.EntryKindStandard,
		Description:    fmt.Sprintf("QBO Transfer %s -> %s", fromAcct, toAcct),
		Memo:           tr.PrivateNote,
		IdempotencyKey: "qbo:transfer:" + tr.ID,
		Lines: []ledger.JournalLineInput{
			{AccountCode: toAcct, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &a1, FXRate: fxStr},
			{AccountCode: fromAcct, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &a2, FXRate: fxStr},
		},
	}, true, nil
}

func flipDir(d domain.Direction) domain.Direction {
	if d == domain.DirectionDebit {
		return domain.DirectionCredit
	}
	return domain.DirectionDebit
}

// flattenQBOLines expands nested GroupLineDetail bundles into their component posting lines.
func flattenQBOLines(lines []QBOTxnLine) []QBOTxnLine {
	out := make([]QBOTxnLine, 0, len(lines))
	for _, ln := range lines {
		if ln.DetailType == "GroupLineDetail" && ln.GroupLineDetail != nil && len(ln.GroupLineDetail.Line) > 0 {
			out = append(out, flattenQBOLines(ln.GroupLineDetail.Line)...)
			continue
		}
		out = append(out, ln)
	}
	return out
}

// balanceForeignFXRounding reconciles sub-cent functional rounding residuals when multi-line
// foreign-currency QBO transactions round each line individually to functional currency.
func (q *qboImportCtx) balanceForeignFXRounding(in *ledger.PostEntryInput) {
	var drFunc, crFunc int64
	hasForeign := false
	for _, ln := range in.Lines {
		if ln.AmountMinor == nil {
			continue
		}
		ccy := ln.Currency
		if ccy == "" {
			ccy = q.ent.FunctionalCurrency
		}
		m := domain.Money{AmountMinor: *ln.AmountMinor, Currency: ccy}
		if ccy == q.ent.FunctionalCurrency {
			if ln.Direction == domain.DirectionDebit {
				drFunc += m.AmountMinor
			} else {
				crFunc += m.AmountMinor
			}
			continue
		}
		hasForeign = true
		entryDate, _ := domain.ParseDate(in.EntryDate)
		fx, err := domain.ParseFXRate(ccy, q.ent.FunctionalCurrency, ln.FXRate, entryDate, "qbo")
		if err != nil {
			return
		}
		conv, err := fx.Convert(m)
		if err != nil {
			return
		}
		if ln.Direction == domain.DirectionDebit {
			drFunc += conv.AmountMinor
		} else {
			crFunc += conv.AmountMinor
		}
	}
	if !hasForeign || drFunc == crFunc {
		return
	}
	diff := drFunc - crFunc
	absDiff := diff
	if absDiff < 0 {
		absDiff = -absDiff
	}
	// Only absorb tiny per-line FX rounding residuals (never mask genuinely unbalanced entries).
	maxResidual := int64(len(in.Lines)) + 2
	if absDiff > maxResidual {
		return
	}
	amt := absDiff
	dir := domain.DirectionCredit
	if diff < 0 {
		dir = domain.DirectionDebit
	}
	in.Lines = append(in.Lines, ledger.JournalLineInput{
		AccountCode: q.defaultFXRoundCode,
		Direction:   dir,
		Currency:    q.ent.FunctionalCurrency,
		AmountMinor: &amt,
		Memo:        "QBO multi-line FX rounding",
	})
}
