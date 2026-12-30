package adapters

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
)

// SyncOptions overrides optional sync parameters (date windows, custom HTTP client for testing).
type SyncOptions struct {
	StartDate     string
	EndDate       string
	HTTPClient    *http.Client
	CommandRunner CommandRunner
}

// SyncSourceLive decrypts a registered source's credentials and executes a live pull
// through the corresponding bank, card, processor, or payroll adapter.
func SyncSourceLive(ctx context.Context, svc *ledger.Service, actor auth.Actor, entitySlug, sourceID string, opts SyncOptions) (ledger.SyncSummary, error) {
	src, credsBytes, err := svc.LoadSourceCredentials(ctx, actor, entitySlug, sourceID)
	if err != nil {
		return ledger.SyncSummary{}, err
	}

	var creds map[string]string
	if len(credsBytes) > 0 {
		if err := json.Unmarshal(credsBytes, &creds); err != nil {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitConfig, "invalid_source_credentials", "source credentials must be a JSON object", "", err)
		}
	}
	if creds == nil {
		creds = map[string]string{}
	}

	cursor := ""
	if src.SyncCursor != nil {
		cursor = *src.SyncCursor
	}
	extAcct := ""
	if src.ExternalAccountID != nil {
		extAcct = *src.ExternalAccountID
	}

	var (
		records    []ledger.IngestRecord
		nextCursor string
	)

	switch src.Adapter {
	case "mercury":
		if creds["token"] == "" || extAcct == "" {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitConfig, "missing_mercury_config", "mercury source requires credentials.token and external_account_id", "", nil)
		}
		mc := &MercuryClient{BaseURL: creds["base_url"], Token: creds["token"], HTTP: opts.HTTPClient}
		records, err = mc.FetchTransactions(ctx, extAcct, opts.StartDate, opts.EndDate)
		if err != nil {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitRetryable, "mercury_sync_failed", err.Error(), "", err)
		}
	case "stripe":
		if creds["api_key"] == "" {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitConfig, "missing_stripe_config", "stripe source requires credentials.api_key", "", nil)
		}
		sc := &StripeClient{BaseURL: creds["base_url"], APIKey: creds["api_key"], HTTP: opts.HTTPClient}
		records, nextCursor, err = sc.FetchBalanceTransactions(ctx, cursor)
		if err != nil {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitRetryable, "stripe_sync_failed", err.Error(), "", err)
		}
	case "plaid":
		if creds["client_id"] == "" || creds["secret"] == "" || creds["access_token"] == "" {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitConfig, "missing_plaid_config", "plaid source requires client_id, secret, and access_token", "", nil)
		}
		baseURL := creds["base_url"]
		if baseURL == "" {
			baseURL = PlaidEnvBaseURL(creds["env"])
		}
		pc := &PlaidClient{BaseURL: baseURL, ClientID: creds["client_id"], Secret: creds["secret"], HTTP: opts.HTTPClient}
		records, nextCursor, err = pc.SyncTransactions(ctx, creds["access_token"], extAcct, cursor)
		if err != nil {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitRetryable, "plaid_sync_failed", err.Error(), "", err)
		}
	case "simplefin":
		if creds["access_url"] == "" {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitConfig, "missing_simplefin_config", "simplefin source requires credentials.access_url", "", nil)
		}
		var startUnix int64
		if opts.StartDate != "" {
			if t, tErr := time.Parse("2006-01-02", opts.StartDate); tErr == nil {
				startUnix = t.UTC().Unix()
			}
		}
		sf := &SimpleFINClient{HTTP: opts.HTTPClient}
		records, err = sf.FetchTransactions(ctx, creds["access_url"], extAcct, startUnix)
		if err != nil {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitRetryable, "simplefin_sync_failed", err.Error(), "", err)
		}
	case "brex":
		if creds["token"] == "" {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitConfig, "missing_brex_config", "brex source requires credentials.token", "", nil)
		}
		bc := &BrexClient{BaseURL: creds["base_url"], Token: creds["token"], HTTP: opts.HTTPClient}
		records, nextCursor, err = bc.FetchCardTransactions(ctx, cursor)
		if err != nil {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitRetryable, "brex_sync_failed", err.Error(), "", err)
		}
	case "airwallex":
		if creds["token"] == "" {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitConfig, "missing_airwallex_config", "airwallex source requires credentials.token", "", nil)
		}
		ac := &AirwallexClient{BaseURL: creds["base_url"], Token: creds["token"], HTTP: opts.HTTPClient}
		records, err = ac.FetchFinancialTransactions(ctx, creds["currency"], opts.StartDate)
		if err != nil {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitRetryable, "airwallex_sync_failed", err.Error(), "", err)
		}
	case "rippling", "gusto":
		return syncPayrollSourceLive(ctx, svc, actor, entitySlug, src, creds, opts)
	default:
		return ledger.SyncSummary{}, errfmt.New(errfmt.ExitUsage, "adapter_not_syncable", fmt.Sprintf("adapter %q does not support live sync (use 'books import statement' or 'books import qbo')", src.Adapter), "", nil)
	}

	return svc.IngestBatch(ctx, actor, entitySlug, src.ID, records, nextCursor)
}

func syncPayrollSourceLive(ctx context.Context, svc *ledger.Service, actor auth.Actor, entitySlug string, src ledger.Source, creds map[string]string, opts SyncOptions) (ledger.SyncSummary, error) {
	var (
		runs []PayrollRun
		err  error
	)
	if src.Adapter == "rippling" {
		if creds["token"] == "" {
			return ledger.SyncSummary{}, errfmt.New(errfmt.ExitConfig, "missing_rippling_config", "rippling source requires credentials.token", "", nil)
		}
		rc := &RipplingClient{BaseURL: creds["base_url"], Token: creds["token"], HTTP: opts.HTTPClient}
		runs, err = rc.FetchPayrollRuns(ctx, opts.StartDate)
	} else {
		runs, err = FetchGustoPayrollCLI(ctx, opts.CommandRunner, strings.TrimSpace(creds["company_id"]), opts.StartDate)
	}
	if err != nil {
		return ledger.SyncSummary{}, errfmt.New(errfmt.ExitRetryable, "payroll_sync_failed", err.Error(), "", err)
	}

	sum := ledger.SyncSummary{SourceID: src.ID}
	for _, run := range runs {
		jeIn, err := BuildPayrollJournalEntry(run, PayrollAccountMap{})
		if err != nil {
			return sum, errfmt.New(errfmt.ExitInvariantViolation, "unbalanced_payroll", err.Error(), "", err)
		}
		if _, err := svc.PostEntry(ctx, actor, entitySlug, jeIn); err != nil {
			return sum, err
		}
		sum.StagedNew++
	}
	return sum, nil
}
