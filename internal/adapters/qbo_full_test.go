package adapters_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voska/openbooks/internal/adapters"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

func TestQBOFullAllTransactionTypesAndTieOut(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "qbo-full.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	svc := ledger.New(db)
	owner := auth.LocalOwnerActor("jordan")
	if _, err := svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug: "example-trading", LegalName: "Example Trading, Inc.", EntityType: domain.EntityTypeCCorp, TaxForm: domain.TaxForm1120, DefaultBasis: domain.BasisAccrual, SeedDefaultChart: false,
	}); err != nil {
		t.Fatalf("create entity: %v", err)
	}

	qboDir := t.TempDir()
	writeFile(t, filepath.Join(qboDir, "accounts.json"), `[
		{"Id":"10","AcctNum":"1000","Name":"Operating Bank","AccountType":"Bank","AccountSubType":"Checking"},
		{"Id":"11","AcctNum":"1010","Name":"Savings Bank","AccountType":"Bank","AccountSubType":"Savings"},
		{"Id":"20","AcctNum":"1100","Name":"Accounts Receivable (A/R)","AccountType":"Accounts Receivable","AccountSubType":"AccountsReceivable"},
		{"Id":"30","AcctNum":"1150","Name":"Undeposited Funds","AccountType":"Other Current Asset","AccountSubType":"UndepositedFunds"},
		{"Id":"36","AcctNum":"2000","Name":"Accounts Payable (A/P)","AccountType":"Accounts Payable","AccountSubType":"AccountsPayable"},
		{"Id":"40","AcctNum":"2100","Name":"Corporate Card","AccountType":"Credit Card","AccountSubType":"CreditCard"},
		{"Id":"50","AcctNum":"4000","Name":"Product Revenue","AccountType":"Income","AccountSubType":"SalesOfProductIncome"},
		{"Id":"60","AcctNum":"6100","Name":"Software Expense","AccountType":"Expense","AccountSubType":"OfficeGeneralAdministrativeExpenses"}
	]`)
	writeFile(t, filepath.Join(qboDir, "items.json"), `[{"Id":"it1","Name":"Standard Widget","IncomeAccountRef":{"value":"50","name":"Product Revenue"},"ExpenseAccountRef":{"value":"60","name":"Software Expense"}}]`)
	writeFile(t, filepath.Join(qboDir, "customers.json"), `[{"Id":"cu1","DisplayName":"Acme Retail","CurrencyRef":{"value":"USD"}}]`)
	writeFile(t, filepath.Join(qboDir, "vendors.json"), `[{"Id":"ve1","DisplayName":"Supplier Partner LLC","Vendor1099":true}]`)
	writeFile(t, filepath.Join(qboDir, "classes.json"), `[{"Id":"cl1","Name":"Retail"}]`)
	writeFile(t, filepath.Join(qboDir, "departments.json"), `[{"Id":"dp1","Name":"West"}]`)

	// 1. Invoice: $500.00 (Subtotal ignored cleanly!) -> DR 1100 $500 / CR 4000 $500
	writeFile(t, filepath.Join(qboDir, "invoices.json"), `[{"Id":"inv1","DocNumber":"INV-1","TxnDate":"2026-12-01","TotalAmt":500,"CustomerRef":{"value":"cu1","name":"Acme Retail"},"Line":[
		{"Amount":500,"DetailType":"SalesItemLineDetail","SalesItemLineDetail":{"ItemRef":{"value":"it1"},"ClassRef":{"value":"cl1"}}},
		{"Amount":500,"DetailType":"SubTotalLineDetail"}
	]}]`)
	// 2. CreditMemo: $50.00 -> DR 4000 $50 / CR 1100 $50
	writeFile(t, filepath.Join(qboDir, "credit_memos.json"), `[{"Id":"cm1","DocNumber":"CM-1","TxnDate":"2026-12-02","TotalAmt":50,"Line":[
		{"Amount":50,"DetailType":"SalesItemLineDetail","SalesItemLineDetail":{"ItemAccountRef":{"value":"50"}}}
	]}]`)
	// 3. Payment: $450.00 -> DR 1150 Undeposited Funds $450 / CR 1100 AR $450 (AR now $0.00!)
	writeFile(t, filepath.Join(qboDir, "payments.json"), `[{"Id":"pm1","TxnDate":"2026-12-03","TotalAmt":450,"DepositToAccountRef":{"value":"30"}}]`)
	// 4. Deposit (LinkedTxn from Undeposited Funds): $450.00 -> DR 1000 Bank $450 / CR 1150 Undeposited Funds $450 (Undep now $0.00!)
	writeFile(t, filepath.Join(qboDir, "deposits.json"), `[{"Id":"dp1","TxnDate":"2026-12-04","TotalAmt":450,"DepositToAccountRef":{"value":"10"},"Line":[
		{"Amount":450,"LinkedTxn":[{"TxnId":"pm1","TxnType":"Payment"}]}
	]}]`)
	// 5. SalesReceipt ($100.00, with GroupLineDetail bundle!) + RefundReceipt ($25.00) -> net Bank +$75, Revenue +$75
	writeFile(t, filepath.Join(qboDir, "sales_receipts.json"), `[{"Id":"sr1","DocNumber":"SR-1","TxnDate":"2026-12-05","TotalAmt":100,"DepositToAccountRef":{"value":"10"},"Line":[
		{"DetailType":"GroupLineDetail","GroupLineDetail":{"Line":[
			{"Amount":60,"DetailType":"SalesItemLineDetail","SalesItemLineDetail":{"ItemRef":{"value":"it1"}}},
			{"Amount":40,"DetailType":"SalesItemLineDetail","SalesItemLineDetail":{"ItemRef":{"value":"it1"}}}
		]}}
	]}]`)
	writeFile(t, filepath.Join(qboDir, "refund_receipts.json"), `[{"Id":"rr1","DocNumber":"RR-1","TxnDate":"2026-12-05","TotalAmt":25,"DepositToAccountRef":{"value":"10"},"Line":[
		{"Amount":25,"DetailType":"SalesItemLineDetail","SalesItemLineDetail":{"ItemRef":{"value":"it1"}}}
	]}]`)
	// 6. Purchase (CreditCard spend $120) + Purchase (CreditCard refund Credit=true $20) -> net Corporate Card $100, Software $100
	writeFile(t, filepath.Join(qboDir, "purchases.json"), `[
		{"Id":"pu1","TxnDate":"2026-12-06","PaymentType":"CreditCard","Credit":false,"AccountRef":{"value":"40"},"TotalAmt":120,"Line":[
			{"Amount":120,"DetailType":"AccountBasedExpenseLineDetail","AccountBasedExpenseLineDetail":{"AccountRef":{"value":"60"}}}
		]},
		{"Id":"pu2","TxnDate":"2026-12-07","PaymentType":"CreditCard","Credit":true,"AccountRef":{"value":"40"},"TotalAmt":20,"Line":[
			{"Amount":20,"DetailType":"AccountBasedExpenseLineDetail","AccountBasedExpenseLineDetail":{"AccountRef":{"value":"60"}}}
		]}
	]`)
	// 7. Bill ($300) + VendorCredit ($50) + BillPayment ($250 Check from Bank 1000) -> AP clears to $0.00, Software +$250, Bank -$250
	writeFile(t, filepath.Join(qboDir, "bills.json"), `[{"Id":"bl1","DocNumber":"B-1","TxnDate":"2026-12-08","APAccountRef":{"value":"36"},"TotalAmt":300,"Line":[
		{"Amount":300,"DetailType":"AccountBasedExpenseLineDetail","AccountBasedExpenseLineDetail":{"AccountRef":{"value":"60"}}}
	]}]`)
	writeFile(t, filepath.Join(qboDir, "vendor_credits.json"), `[{"Id":"vc1","DocNumber":"VC-1","TxnDate":"2026-12-09","APAccountRef":{"value":"36"},"TotalAmt":50,"Line":[
		{"Amount":50,"DetailType":"AccountBasedExpenseLineDetail","AccountBasedExpenseLineDetail":{"AccountRef":{"value":"60"}}}
	]}]`)
	writeFile(t, filepath.Join(qboDir, "bill_payments.json"), `[{"Id":"bp1","TxnDate":"2026-12-10","PayType":"Check","APAccountRef":{"value":"36"},"TotalAmt":250,"CheckPayment":{"BankAccountRef":{"value":"10"}}}]`)
	// 8. Transfer ($200.00 from Operating Bank 1000 -> Savings Bank 1010) + CreditCardPayment ($50.00 from Bank 1000 -> Corporate Card 2100)
	writeFile(t, filepath.Join(qboDir, "transfers.json"), `[{"Id":"tr1","TxnDate":"2026-12-11","Amount":200,"FromAccountRef":{"value":"10"},"ToAccountRef":{"value":"11"}}]`)
	writeFile(t, filepath.Join(qboDir, "credit_card_payments.json"), `[{"Id":"ccp1","TxnDate":"2026-12-12","Amount":50,"BankAccountRef":{"value":"10"},"CreditCardAccountRef":{"value":"40"},"Memo":"Card autopay"}]`)

	// Exact expected Trial Balance as of 2026-12-31:
	//   1000 Operating Bank:  +450 +100 -25 -250 -200 -50 = +25.00 DR
	//   1010 Savings Bank:    +200.00 DR
	//   1100 AR:              0.00
	//   1150 Undeposited:     0.00
	//   2000 AP:              0.00
	//   2100 Corporate Card:  100.00 - 50.00 = 50.00 CR
	//   4000 Product Revenue:    +500 -50 +100 -25 = 525.00 CR
	//   6100 Software Exp:    +120 -20 +300 -50 = 350.00 DR
	//   Total DR = 25 + 200 + 350 = 575.00; Total CR = 50 + 525 = 575.00!
	writeFile(t, filepath.Join(qboDir, "trial_balance.json"), `{
		"Header":{"EndPeriod":"2026-12-31"},
		"Rows":{"Row":[
			{"ColData":[{"id":"10","value":"1000 Operating Bank"},{"value":"25.00"},{"value":""}]},
			{"type":"Data","ColData":[{"value":"Savings Bank"},{"value":"200.00"},{"value":""}]},
			{"type":"Data","ColData":[{"value":"Corporate Card"},{"value":""},{"value":"50.00"}]},
			{"type":"Data","ColData":[{"value":"Product Revenue"},{"value":""},{"value":"525.00"}]},
			{"type":"Data","ColData":[{"value":"Software Expense"},{"value":"350.00"},{"value":""}]},
			{"group":"TOTAL","Summary":{"ColData":[{"value":"TOTAL"},{"value":"575.00"},{"value":"575.00"}]}}
		]}
	}`)

	bundle, err := adapters.LoadQBOBundleFromDir(qboDir)
	if err != nil {
		t.Fatalf("LoadQBOBundleFromDir: %v", err)
	}
	rep, err := adapters.ImportQBOBundle(ctx, svc, owner, "example-trading", bundle)
	if err != nil {
		t.Fatalf("ImportQBOBundle failed: %v (rep=%+v)", err, rep)
	}
	if rep.EntriesImported != 13 || rep.CounterpartiesImported != 2 || !rep.TieOutChecked || !rep.TieOutMatched {
		t.Fatalf("unexpected full QBO import report: %+v", rep)
	}

	// Re-run must replay all 13 entries with 0 new posts.
	rep2, err := adapters.ImportQBOBundle(ctx, svc, owner, "example-trading", bundle)
	if err != nil || rep2.EntriesImported != 0 || rep2.EntriesReplayed != 13 || !rep2.TieOutMatched {
		t.Fatalf("idempotent re-import failed: %+v err=%v", rep2, err)
	}
}

func TestSyncSourceLiveEncryptedRunner(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "sync.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	masterKey := make([]byte, 32)
	_, _ = rand.Read(masterKey)
	cipher, _ := auth.NewFieldCipher(masterKey)
	svc := ledger.New(db, ledger.WithFieldCipher(cipher))
	owner := auth.LocalOwnerActor("jordan")

	if _, err := svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug: "example-studio", LegalName: "Example Studio, LLC", SeedDefaultChart: true,
	}); err != nil {
		t.Fatalf("create entity: %v", err)
	}

	mockMercury := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer live_merc_tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"total":1,"transactions":[{"id":"m_live_1","amount":3750.00,"status":"sent","postedAt":"2026-12-15T10:00:00Z","counterpartyName":"Example Holdings Inc","bankDescription":"ACH","kind":"externalTransfer"}]}`))
	}))
	defer mockMercury.Close()

	credsJSON, _ := json.Marshal(map[string]string{"token": "live_merc_tok", "base_url": mockMercury.URL})
	src, err := svc.CreateSource(ctx, owner, "example-studio", ledger.CreateSourceInput{
		Name:              "mercury-live",
		Adapter:           "mercury",
		LedgerAccountCode: "1000",
		ExternalAccountID: "acct_123",
		CredentialsJSON:   string(credsJSON),
	})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}

	sum, err := adapters.SyncSourceLive(ctx, svc, owner, "example-studio", src.ID, adapters.SyncOptions{HTTPClient: mockMercury.Client()})
	if err != nil || sum.RawEventsStored != 1 || sum.StagedNew != 1 {
		t.Fatalf("SyncSourceLive failed: %+v err=%v", sum, err)
	}
}

func TestMercuryPaginationDoesNotStopOnPageTotal(t *testing.T) {
	pagesServed := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pagesServed++
		offset := r.URL.Query().Get("offset")
		if offset == "" || offset == "0" {
			// Mercury's live API returns "total" equal to the page count (500), NOT the grand total!
			txns := make([]map[string]any, 500)
			for i := range 500 {
				txns[i] = map[string]any{
					"id":               "m_p1_" + string(rune('a'+i%26)) + "_" + r.URL.Query().Get("limit") + "_" + string(rune('0'+i/100)) + string(rune('0'+(i/10)%10)) + string(rune('0'+i%10)),
					"amount":           -10.00,
					"status":           "sent",
					"postedAt":         "2026-12-01T10:00:00Z",
					"counterpartyName": "Vendor",
					"kind":             "creditCardTransaction",
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"total": 500, "transactions": txns})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total": 1,
			"transactions": []map[string]any{{
				"id":               "m_p2_last",
				"amount":           -25.00,
				"status":           "sent",
				"postedAt":         "2026-11-30T10:00:00Z",
				"counterpartyName": "Vendor 2",
				"kind":             "creditCardTransaction",
			}},
		})
	}))
	defer srv.Close()

	mc := &adapters.MercuryClient{BaseURL: srv.URL, Token: "tok", HTTP: srv.Client()}
	recs, err := mc.FetchTransactions(context.Background(), "acct_1", "", "")
	if err != nil {
		t.Fatalf("FetchTransactions: %v", err)
	}
	if pagesServed != 2 || len(recs) != 501 {
		t.Fatalf("expected 2 pages / 501 records, got pages=%d len=%d", pagesServed, len(recs))
	}
}

func TestLoadQBOBundleFromCLI_MasterDataNotTruncatedAndIncludesInactive(t *testing.T) {
	var seenAccountArgs, seenInvoiceArgs []string
	var sawTB bool
	runner := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "qbo" || len(args) < 2 {
			t.Fatalf("unexpected command: %s %v", name, args)
		}
		if args[0] == "report" && args[1] == "trial-balance" {
			sawTB = true
			return []byte(`{"Header":{"EndPeriod":"2026-12-31"},"Rows":{"Row":[]}}`), nil
		}
		if args[0] == "list" {
			switch args[1] {
			case "account":
				seenAccountArgs = append([]string(nil), args...)
				return []byte(`[{"Id":"1","Name":"Bank","AccountType":"Bank","Active":true},{"Id":"2","Name":"Old Bank","AccountType":"Bank","Active":false}]`), nil
			case "invoice":
				seenInvoiceArgs = append([]string(nil), args...)
				return []byte(`[]`), nil
			}
		}
		return []byte(`[]`), nil
	}

	b, err := adapters.LoadQBOBundleFromCLI(context.Background(), runner, adapters.QBOLoadOptions{
		RealmID:   "1234567890",
		StartDate: "2026-12-01",
		EndDate:   "2026-12-15",
		MaxPerObj: 25,
	})
	if err != nil {
		t.Fatalf("LoadQBOBundleFromCLI failed: %v", err)
	}
	if len(b.Accounts) != 2 {
		t.Fatalf("expected 2 accounts (including inactive), got %d", len(b.Accounts))
	}
	acctJoined := strings.Join(seenAccountArgs, " ")
	if !strings.Contains(acctJoined, "--limit 1000") {
		t.Fatalf("accounts must not be capped by MaxPerObj=25, got args: %s", acctJoined)
	}
	if !strings.Contains(acctJoined, "Active IN (true, false)") {
		t.Fatalf("accounts query must include inactive accounts, got args: %s", acctJoined)
	}
	invJoined := strings.Join(seenInvoiceArgs, " ")
	if !strings.Contains(invJoined, "--limit 25") || !strings.Contains(invJoined, "TxnDate >= '2026-12-01'") {
		t.Fatalf("transactions should apply MaxPerObj and date window, got args: %s", invJoined)
	}
	if sawTB {
		t.Fatalf("trial-balance should be skipped for bounded StartDate imports")
	}
}
