package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/adapters"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
)

// SourceSyncCmd runs a live pull from a configured Mercury, Stripe, Plaid, SimpleFIN,
// Brex, Airwallex, Rippling, or Gusto source.
type SourceSyncCmd struct {
	Source    string `arg:"" help:"Source ULID or name."`
	StartDate string `name:"start-date" help:"Optional start date YYYY-MM-DD."`
	EndDate   string `name:"end-date" help:"Optional end date YYYY-MM-DD."`
}

// Run executes `books source sync`.
func (c *SourceSyncCmd) Run(g *Globals) error {
	ctx := context.Background()
	if cl, target, isRemote, err := g.openRemote(); err != nil {
		return err
	} else if isRemote {
		entitySlug, err := g.requireEntity(target, "")
		if err != nil {
			return err
		}
		sum, err := cl.SyncSource(ctx, entitySlug, c.Source, c.StartDate, c.EndDate)
		if err != nil {
			return err
		}
		return emitSyncSummary(g, "source sync", entitySlug, sum)
	}

	svc, actor, target, cleanup, err := g.openService(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	sum, err := adapters.SyncSourceLive(ctx, svc, actor, entitySlug, c.Source, adapters.SyncOptions{
		StartDate: c.StartDate,
		EndDate:   c.EndDate,
	})
	if err != nil {
		return err
	}
	return emitSyncSummary(g, "source sync", entitySlug, sum)
}

func emitSyncSummary(g *Globals, cmd, entitySlug string, sum ledger.SyncSummary) error {
	rows := [][]string{
		{"source_id", sum.SourceID},
		{"raw_events_stored", strconv.Itoa(sum.RawEventsStored)},
		{"staged_new", strconv.Itoa(sum.StagedNew)},
		{"pending_settled", strconv.Itoa(sum.PendingSettled)},
		{"duplicates_skipped", strconv.Itoa(sum.DuplicatesSkip)},
		{"fuzzy_duplicates", strconv.Itoa(sum.FuzzyDuplicates)},
		{"rules_matched", strconv.Itoa(sum.RulesMatched)},
		{"next_cursor", sum.NextCursor},
	}
	return emitResult(g, cmd, entitySlug, sum, []string{"METRIC", "VALUE"}, rows)
}

// SourceConnectCmd onboards live bank aggregators (Plaid BYOK Link helper & SimpleFIN token claim).
type SourceConnectCmd struct {
	Plaid     SourceConnectPlaidCmd     `cmd:"" help:"Connect a bank via Plaid BYOK using a temporary local Link page."`
	SimpleFIN SourceConnectSimpleFINCmd `cmd:"" help:"Claim a SimpleFIN setup token and store the encrypted access URL."`
}

// SourceConnectPlaidCmd launches a tiny localhost Plaid Link page and stores the exchanged token encrypted at rest.
type SourceConnectPlaidCmd struct {
	Name     string `required:"" help:"Unique source name (e.g., business-card)."`
	Account  string `required:"" help:"Target ledger account code (e.g., 2100)."`
	Env      string `default:"production" enum:"sandbox,production" help:"Plaid environment."`
	ClientID string `name:"client-id" env:"PLAID_CLIENT_ID" required:"" help:"Plaid Client ID."`
	Secret   string `env:"PLAID_SECRET" required:"" help:"Plaid Secret."`
	Timeout  int    `default:"300" help:"Seconds to wait for Link completion."`
}

// Run executes `books source connect plaid`.
func (c *SourceConnectPlaidCmd) Run(g *Globals) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(c.Timeout)*time.Second)
	defer cancel()

	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}

	pc := &adapters.PlaidClient{
		BaseURL:  adapters.PlaidEnvBaseURL(c.Env),
		ClientID: c.ClientID,
		Secret:   c.Secret,
	}
	linkToken, err := pc.CreateLinkToken(ctx, entitySlug+"-"+c.Name)
	if err != nil {
		return errfmt.New(errfmt.ExitRetryable, "plaid_link_token_failed", err.Error(), "Check PLAID_CLIENT_ID and PLAID_SECRET.", err)
	}

	type linkPayload struct {
		PublicToken string `json:"public_token"`
		Metadata    struct {
			Institution struct {
				Name string `json:"name"`
			} `json:"institution"`
			Accounts []struct {
				ID   string `json:"id"`
				Mask string `json:"mask"`
			} `json:"accounts"`
		} `json:"metadata"`
	}
	doneCh := make(chan linkPayload, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(adapters.LocalPlaidLinkHTML(linkToken, "/callback")))
	})
	mux.HandleFunc("POST /callback", func(w http.ResponseWriter, r *http.Request) {
		var p linkPayload
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil || p.PublicToken == "" {
			http.Error(w, "invalid public_token", http.StatusBadRequest)
			return
		}
		select {
		case doneCh <- p:
		default:
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen localhost plaid callback: %w", err)
	}
	httpSrv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() {
		shutCtx, sc := context.WithTimeout(context.Background(), 2*time.Second)
		defer sc()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	_, _ = fmt.Fprintf(g.Err, "Open http://%s in your browser to complete Plaid Link...\n", ln.Addr().String())

	var payload linkPayload
	select {
	case payload = <-doneCh:
	case <-ctx.Done():
		return errfmt.New(errfmt.ExitGeneral, "plaid_link_timeout", "timed out waiting for Plaid Link callback", "", ctx.Err())
	}

	accessToken, itemID, err := pc.ExchangePublicToken(ctx, payload.PublicToken)
	if err != nil {
		return errfmt.New(errfmt.ExitRetryable, "plaid_exchange_failed", err.Error(), "", err)
	}

	extAcct, mask := "", ""
	if len(payload.Metadata.Accounts) > 0 {
		extAcct = payload.Metadata.Accounts[0].ID
		mask = payload.Metadata.Accounts[0].Mask
	}
	credsBytes, _ := json.Marshal(map[string]string{
		"env":          c.Env,
		"client_id":    c.ClientID,
		"secret":       c.Secret,
		"access_token": accessToken,
		"item_id":      itemID,
	})
	src, err := b.CreateSource(ctx, entitySlug, ledger.CreateSourceInput{
		Name:              c.Name,
		Adapter:           "plaid",
		LedgerAccountCode: c.Account,
		ExternalAccountID: extAcct,
		InstitutionName:   payload.Metadata.Institution.Name,
		AccountMask:       mask,
		CredentialsJSON:   string(credsBytes),
	})
	if err != nil {
		return err
	}
	return emitResult(g, "source connect plaid", entitySlug, src, []string{"ID", "NAME", "INSTITUTION", "MASK", "ACCOUNT"}, [][]string{{src.ID, src.Name, derefStr(src.InstitutionName), derefStr(src.AccountMask), derefStr(src.LedgerAccountCode)}})
}

// SourceConnectSimpleFINCmd claims a SimpleFIN setup token and encrypts the resulting access URL at rest.
type SourceConnectSimpleFINCmd struct {
	Name       string `required:"" help:"Unique source name."`
	Account    string `required:"" help:"Target ledger account code."`
	SetupToken string `name:"setup-token" required:"" help:"Base64 SimpleFIN setup token."`
	ExternalID string `name:"external-id" help:"Optional SimpleFIN account ID filter."`
}

// Run executes `books source connect simplefin`.
func (c *SourceConnectSimpleFINCmd) Run(g *Globals) error {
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
	sf := &adapters.SimpleFINClient{}
	accessURL, err := sf.ClaimSetupToken(ctx, c.SetupToken)
	if err != nil {
		return errfmt.New(errfmt.ExitRetryable, "simplefin_claim_failed", err.Error(), "", err)
	}
	credsBytes, _ := json.Marshal(map[string]string{"access_url": accessURL})
	src, err := b.CreateSource(ctx, entitySlug, ledger.CreateSourceInput{
		Name:              c.Name,
		Adapter:           "simplefin",
		LedgerAccountCode: c.Account,
		ExternalAccountID: strings.TrimSpace(c.ExternalID),
		CredentialsJSON:   string(credsBytes),
	})
	if err != nil {
		return err
	}
	return emitResult(g, "source connect simplefin", entitySlug, src, []string{"ID", "NAME", "ADAPTER", "ACCOUNT"}, [][]string{{src.ID, src.Name, src.Adapter, derefStr(src.LedgerAccountCode)}})
}
