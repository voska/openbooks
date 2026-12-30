package adapters_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voska/openbooks/internal/adapters"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

func TestOFXAndCSVStatementParsers(t *testing.T) {
	// 1. OFX SGML statement.
	ofx := `OFXHEADER:100
<OFX><BANKMSGSRSV1><STMTTRNRS><STMTRS><CURDEF>USD
<BANKTRANLIST>
<STMTTRN>
<TRNTYPE>DEBIT
<DTPOSTED>20261203120000[-5:EST]
<TRNAMT>-2640.00
<FITID>NET-001
<NAME>EXAMPLE NETWORKS INC
<MEMO>24-port switch
</STMTTRN>
<STMTTRN>
<TRNTYPE>CREDIT
<DTPOSTED>20261205
<TRNAMT>3750.00
<FITID>HLD-001
<NAME>EXAMPLE HOLDINGS INC
<MEMO>Monthly advisory
</STMTTRN>
</BANKTRANLIST></STMTRS></STMTTRNRS></BANKMSGSRSV1></OFX>`

	recs, err := adapters.ParseStatement([]byte(ofx), "mercury.ofx", "USD")
	if err != nil {
		t.Fatalf("ParseStatement OFX: %v", err)
	}
	if len(recs) != 2 || recs[0].AmountMinor != -264000 || recs[0].ExternalID != "NET-001" || recs[1].AmountMinor != 375000 {
		t.Fatalf("unexpected OFX records: %+v", recs)
	}

	// 2. Apple Card CSV (positive purchase -> negative bank-signed outflow).
	appleCSV := `Transaction Date,Clearing Date,Description,Merchant,Category,Type,Amount (USD),Purchased By
12/03/2026,12/04/2026,APPLE.COM/BILL,Apple,Services,Purchase,29.99,Jordan Example
12/10/2026,12/10/2026,ACH DEPOSIT INTERNET TRANSFER,Apple Card Payment,Payment,Payment,-500.00,Jordan Example`
	recs, err = adapters.ParseStatement([]byte(appleCSV), "apple-card.csv", "USD")
	if err != nil {
		t.Fatalf("ParseStatement Apple Card CSV: %v", err)
	}
	if len(recs) != 2 || recs[0].AmountMinor != -2999 || recs[1].AmountMinor != 50000 {
		t.Fatalf("expected Apple Card sign inversion (-2999, +50000), got %+v", recs)
	}
	// Determinism check: parsing twice yields identical ExternalIDs.
	recs2, _ := adapters.ParseStatement([]byte(appleCSV), "apple-card.csv", "USD")
	if recs2[0].ExternalID != recs[0].ExternalID {
		t.Fatalf("CSV ExternalID not deterministic: %s != %s", recs2[0].ExternalID, recs[0].ExternalID)
	}

	// 3. Standard bank CSV preserves signed amounts (+3750.00 inflow, -45.25 outflow).
	stdCSV := `Date,Description,Amount
2026-01-15,Example Holdings Inc,3750.00
2026-01-16,GitHub,-45.25`
	stdRecs, err := adapters.ParseStatement([]byte(stdCSV), "mercury.csv", "USD")
	if err != nil {
		t.Fatalf("ParseStatement standard CSV: %v", err)
	}
	if len(stdRecs) != 2 || stdRecs[0].AmountMinor != 375000 || stdRecs[1].AmountMinor != -4525 {
		t.Fatalf("standard CSV sign mismatch (got %+v)", stdRecs)
	}
}

func TestMercuryStripePlaidSimpleFINAdapters(t *testing.T) {
	ctx := context.Background()

	// Mercury mock
	mercSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer merc_tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"total":2,"transactions":[
			{"id":"m1","amount":-49.99,"status":"pending","createdAt":"2026-12-01T10:00:00Z","counterpartyName":"GitHub","bankDescription":"GITHUB INC","kind":"debitCardTransaction"},
			{"id":"m2","amount":3750.00,"status":"sent","createdAt":"2026-12-02T10:00:00Z","postedAt":"2026-12-02T12:00:00Z","counterpartyName":"Example Holdings","bankDescription":"ACH IN","kind":"externalTransfer"}
		]}`))
	}))
	defer mercSrv.Close()
	mc := &adapters.MercuryClient{BaseURL: mercSrv.URL, Token: "merc_tok", HTTP: mercSrv.Client()}
	mRecs, err := mc.FetchTransactions(ctx, "acct_1", "2026-12-01", "2026-12-31")
	if err != nil || len(mRecs) != 2 || !mRecs[0].IsPending || mRecs[0].AmountMinor != -4999 || mRecs[1].AmountMinor != 375000 {
		t.Fatalf("Mercury fetch failed: recs=%+v err=%v", mRecs, err)
	}

	// Stripe mock (gross $100.00, fee $3.20, net $96.80)
	stripeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"has_more":false,"data":[
			{"id":"txn_1","amount":10000,"fee":320,"net":9680,"currency":"usd","created":1796256000,"status":"available","type":"charge","description":"Example Holdings SaaS"}
		]}`))
	}))
	defer stripeSrv.Close()
	sc := &adapters.StripeClient{BaseURL: stripeSrv.URL, APIKey: "rk_test", HTTP: stripeSrv.Client()}
	sRecs, cursor, err := sc.FetchBalanceTransactions(ctx, "")
	if err != nil || len(sRecs) != 1 || sRecs[0].AmountMinor != 9680 || sRecs[0].FeeMinor != 320 || cursor != "txn_1" {
		t.Fatalf("Stripe fetch failed: recs=%+v cursor=%s err=%v", sRecs, cursor, err)
	}

	// Plaid mock (outflow positive 84.50 -> signed -8450; pending_transaction_id preserved)
	plaidSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/link/token/create":
			_, _ = w.Write([]byte(`{"link_token":"link-sandbox-123"}`))
		case "/item/public_token/exchange":
			_, _ = w.Write([]byte(`{"access_token":"access-sandbox-xyz","item_id":"item_1"}`))
		case "/transactions/sync":
			_, _ = w.Write([]byte(`{"added":[
				{"transaction_id":"p_settled","pending_transaction_id":"p_hold","account_id":"acc1","amount":84.50,"iso_currency_code":"USD","date":"2026-12-04","pending":false,"merchant_name":"Delta Air Lines","name":"DELTA AIR"}
			],"modified":[],"next_cursor":"cur_2","has_more":false}`))
		}
	}))
	defer plaidSrv.Close()
	pc := &adapters.PlaidClient{BaseURL: plaidSrv.URL, ClientID: "cid", Secret: "sec", HTTP: plaidSrv.Client()}
	lt, err := pc.CreateLinkToken(ctx, "user-1")
	if err != nil || lt != "link-sandbox-123" || !strings.Contains(adapters.LocalPlaidLinkHTML(lt, "/cb"), lt) {
		t.Fatalf("Plaid link token failed: lt=%q err=%v", lt, err)
	}
	accTok, itemID, err := pc.ExchangePublicToken(ctx, "pub-1")
	if err != nil || accTok != "access-sandbox-xyz" || itemID != "item_1" {
		t.Fatalf("Plaid exchange failed: %v", err)
	}
	pRecs, pCur, err := pc.SyncTransactions(ctx, accTok, "acc1", "")
	if err != nil || len(pRecs) != 1 || pRecs[0].AmountMinor != -8450 || pRecs[0].PendingExternalID != "p_hold" || pCur != "cur_2" {
		t.Fatalf("Plaid sync failed: recs=%+v cur=%s err=%v", pRecs, pCur, err)
	}

	// SimpleFIN mock (claim + fetch)
	var sfSrv *httptest.Server
	sfSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/claim" && r.Method == http.MethodPost {
			_, _ = w.Write([]byte(sfSrv.URL + "/access"))
			return
		}
		if r.URL.Path == "/access/accounts" {
			_, _ = w.Write([]byte(`{"errors":[],"accounts":[{"id":"sf1","name":"Example Bank","currency":"USD","transactions":[{"id":"sftx1","posted":1796256000,"amount":"-125.40","payee":"AWS","description":"AWS CLOUD","pending":false}]}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer sfSrv.Close()
	sfClient := &adapters.SimpleFINClient{HTTP: sfSrv.Client()}
	setupTok := base64.StdEncoding.EncodeToString([]byte(sfSrv.URL + "/claim"))
	accessURL, err := sfClient.ClaimSetupToken(ctx, setupTok)
	if err != nil || !strings.HasSuffix(accessURL, "/access") {
		t.Fatalf("SimpleFIN claim failed: url=%q err=%v", accessURL, err)
	}
	sfRecs, err := sfClient.FetchTransactions(ctx, accessURL, "sf1", 0)
	if err != nil || len(sfRecs) != 1 || sfRecs[0].AmountMinor != -12540 {
		t.Fatalf("SimpleFIN fetch failed: recs=%+v err=%v", sfRecs, err)
	}
}

func TestPayrollRipplingAndGustoAdapters(t *testing.T) {
	ctx := context.Background()

	ripSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"id":"rip_01","check_date":"2026-12-15","pay_period_start":"2026-12-01","pay_period_end":"2026-12-15","currency":"USD","gross_pay":"10000.00","employer_taxes":"765.00","employee_withholdings":"2500.00","net_pay":"7500.00"}]`))
	}))
	defer ripSrv.Close()

	rc := &adapters.RipplingClient{BaseURL: ripSrv.URL, Token: "rip_tok", HTTP: ripSrv.Client()}
	runs, err := rc.FetchPayrollRuns(ctx, "2026-12-01")
	if err != nil || len(runs) != 1 {
		t.Fatalf("Rippling fetch failed: %+v err=%v", runs, err)
	}
	jeIn, err := adapters.BuildPayrollJournalEntry(runs[0], adapters.PayrollAccountMap{})
	if err != nil || len(jeIn.Lines) != 4 || jeIn.IdempotencyKey != "payroll:rippling:rip_01" {
		t.Fatalf("BuildPayrollJournalEntry failed: %+v err=%v", jeIn, err)
	}

	// Gusto CLI mock runner.
	gustoRuns, err := adapters.FetchGustoPayrollCLI(ctx, func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return []byte(`[{"payroll_uuid":"g_99","check_date":"2026-12-31","pay_period":{"start_date":"2026-12-16","end_date":"2026-12-31"},"totals":{"gross_pay":"8000.00","employer_taxes":"612.00","employee_taxes":"2000.00","net_pay":"6000.00"}}]`), nil
	}, "", "")
	if err != nil || len(gustoRuns) != 1 {
		t.Fatalf("Gusto CLI fetch failed: %+v err=%v", gustoRuns, err)
	}
	if _, err := adapters.BuildPayrollJournalEntry(gustoRuns[0], adapters.PayrollAccountMap{}); err != nil {
		t.Fatalf("Gusto payroll JE build failed: %v", err)
	}
}

func TestQBOImportAndTrialBalanceTieOut(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "qbo.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	svc := ledger.New(db)
	owner := auth.LocalOwnerActor("jordan")
	_, err = svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{
		Slug:             "example-trading",
		LegalName:        "Example Trading, Inc.",
		EntityType:       domain.EntityTypeCCorp,
		TaxForm:          domain.TaxForm1120,
		DefaultBasis:     domain.BasisAccrual,
		SeedDefaultChart: false,
	})
	if err != nil {
		t.Fatalf("create entity: %v", err)
	}

	// Build offline QBO dump dir with accounts, classes, multi-currency JE (EUR @ 1.0850), and matching Trial Balance.
	qboDir := t.TempDir()
	writeFile(t, filepath.Join(qboDir, "accounts.json"), `{"QueryResponse":{"Account":[
		{"Id":"1","AcctNum":"1000","Name":"Operating Cash","AccountType":"Bank","AccountSubType":"Checking"},
		{"Id":"2","AcctNum":"4000","Name":"Product Revenue","AccountType":"Income","AccountSubType":"SalesOfProductIncome"}
	]}}`)
	writeFile(t, filepath.Join(qboDir, "classes.json"), `[{"Id":"c1","Name":"Retail"}]`)
	writeFile(t, filepath.Join(qboDir, "journal_entries.json"), `{"QueryResponse":{"JournalEntry":[
		{
			"Id":"je_100","DocNumber":"JE-100","TxnDate":"2026-12-15","PrivateNote":"EUR order settlement",
			"CurrencyRef":{"value":"EUR"},"ExchangeRate":1.0850,
			"Line":[
				{"Amount":1000.00,"DetailType":"JournalEntryLineDetail","JournalEntryLineDetail":{"PostingType":"Debit","AccountRef":{"value":"1","name":"Operating Cash"},"ClassRef":{"value":"c1","name":"Retail"}}},
				{"Amount":1000.00,"DetailType":"JournalEntryLineDetail","JournalEntryLineDetail":{"PostingType":"Credit","AccountRef":{"value":"2","name":"Product Revenue"},"ClassRef":{"value":"c1","name":"Retail"}}}
			]
		}
	]}}`)
	writeFile(t, filepath.Join(qboDir, "trial_balance.json"), `{
		"Header":{"EndPeriod":"2026-12-31"},
		"Rows":{"Row":[
			{"type":"Data","ColData":[{"value":"Operating Cash"},{"value":"1085.00"},{"value":""}]},
			{"type":"Data","ColData":[{"value":"Product Revenue"},{"value":""},{"value":"1085.00"}]}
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
	if rep.AccountsImported != 2 || rep.DimensionsCreated != 1 || rep.EntriesImported != 1 || !rep.TieOutChecked || !rep.TieOutMatched {
		t.Fatalf("unexpected QBO import report: %+v", rep)
	}

	// Re-importing the exact same bundle must be 100% idempotent (0 new entries, 1 replayed, tie-out still matched).
	rep2, err := adapters.ImportQBOBundle(ctx, svc, owner, "example-trading", bundle)
	if err != nil || rep2.EntriesImported != 0 || rep2.EntriesReplayed != 1 || !rep2.TieOutMatched {
		t.Fatalf("idempotent re-import failed: %+v err=%v", rep2, err)
	}

	// Deliberate $0.01 QBO Trial Balance variance MUST fail with ExitInvariantViolation (9).
	badBundle := bundle
	badBundle.TrialBalance = []adapters.QBOTrialBalanceRow{
		{AccountName: "Operating Cash", DebitMinor: 108501},
		{AccountName: "Product Revenue", CreditMinor: 108501},
	}
	badRep, err := adapters.ImportQBOBundle(ctx, svc, owner, "example-trading", badBundle)
	if errfmt.CodeOf(err) != errfmt.ExitInvariantViolation || badRep.TieOutMatched || len(badRep.TieOutDiffs) != 2 {
		t.Fatalf("expected ExitInvariantViolation on $0.01 tie-out mismatch, got err=%v rep=%+v", err, badRep)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

var _ = json.Unmarshal
