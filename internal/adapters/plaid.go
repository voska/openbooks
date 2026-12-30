package adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

// PlaidEnvBaseURL maps Plaid environment names (sandbox, production) to API base URLs.
func PlaidEnvBaseURL(env string) string {
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "production", "prod":
		return "https://production.plaid.com"
	default:
		return "https://sandbox.plaid.com"
	}
}

// PlaidClient implements Plaid BYOK Link + /transactions/sync (zero float64).
type PlaidClient struct {
	BaseURL  string
	ClientID string
	Secret   string
	HTTP     *http.Client
}

type plaidSyncResp struct {
	Added      []plaidTxn `json:"added"`
	Modified   []plaidTxn `json:"modified"`
	NextCursor string     `json:"next_cursor"`
	HasMore    bool       `json:"has_more"`
}

type plaidTxn struct {
	TransactionID        string      `json:"transaction_id"`
	PendingTransactionID string      `json:"pending_transaction_id"`
	AccountID            string      `json:"account_id"`
	Amount               json.Number `json:"amount"` // Plaid sign: POSITIVE = outflow, NEGATIVE = inflow!
	ISOCurrencyCode      string      `json:"iso_currency_code"`
	Date                 string      `json:"date"`
	AuthorizedDate       string      `json:"authorized_date"`
	Pending              bool        `json:"pending"`
	Name                 string      `json:"name"`
	MerchantName         string      `json:"merchant_name"`
}

// CreateLinkToken requests a short-lived Plaid Link token for OAuth bank onboarding.
func (c *PlaidClient) CreateLinkToken(ctx context.Context, clientUserID string) (string, error) {
	payload := map[string]any{
		"client_id":     c.ClientID,
		"secret":        c.Secret,
		"client_name":   "OpenBooks",
		"country_codes": []string{"US"},
		"language":      "en",
		"products":      []string{"transactions"},
		"user":          map[string]string{"client_user_id": clientUserID},
	}
	raw, err := c.postJSON(ctx, "/link/token/create", payload)
	if err != nil {
		return "", err
	}
	var res struct {
		LinkToken string `json:"link_token"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", fmt.Errorf("decode plaid link token: %w", err)
	}
	return res.LinkToken, nil
}

// ExchangePublicToken swaps a Plaid Link public_token for an encrypted-at-rest access_token and item_id.
func (c *PlaidClient) ExchangePublicToken(ctx context.Context, publicToken string) (accessToken, itemID string, err error) {
	payload := map[string]any{
		"client_id":    c.ClientID,
		"secret":       c.Secret,
		"public_token": publicToken,
	}
	raw, err := c.postJSON(ctx, "/item/public_token/exchange", payload)
	if err != nil {
		return "", "", err
	}
	var res struct {
		AccessToken string `json:"access_token"`
		ItemID      string `json:"item_id"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", "", fmt.Errorf("decode plaid exchange: %w", err)
	}
	return res.AccessToken, res.ItemID, nil
}

// SyncTransactions calls Plaid /transactions/sync with cursor pagination and maps
// Plaid's inverted sign convention (outflow positive) into OpenBooks bank-signed amounts (outflow negative).
func (c *PlaidClient) SyncTransactions(ctx context.Context, accessToken, accountFilter, cursor string) ([]ledger.IngestRecord, string, error) {
	cur := cursor
	var all []ledger.IngestRecord

	for {
		payload := map[string]any{
			"client_id":    c.ClientID,
			"secret":       c.Secret,
			"access_token": accessToken,
			"count":        500,
		}
		if cur != "" {
			payload["cursor"] = cur
		}
		raw, err := c.postJSON(ctx, "/transactions/sync", payload)
		if err != nil {
			return nil, cur, err
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var page plaidSyncResp
		if err := dec.Decode(&page); err != nil {
			return nil, cur, fmt.Errorf("decode plaid sync: %w", err)
		}

		combined := make([]plaidTxn, 0, len(page.Added)+len(page.Modified))
		combined = append(combined, page.Added...)
		combined = append(combined, page.Modified...)

		for _, tx := range combined {
			if accountFilter != "" && tx.AccountID != accountFilter {
				continue
			}
			ccy := domain.Currency("USD")
			if tx.ISOCurrencyCode != "" {
				parsed, pErr := domain.ParseCurrency(tx.ISOCurrencyCode)
				if pErr != nil {
					return nil, cur, fmt.Errorf("plaid txn %s currency: %w", tx.TransactionID, pErr)
				}
				ccy = parsed
			}
			m, err := domain.ParseMoney(tx.Amount.String(), ccy)
			if err != nil {
				return nil, cur, fmt.Errorf("plaid txn %s amount: %w", tx.TransactionID, err)
			}
			// Invert Plaid sign convention: Plaid positive=outflow -> OpenBooks negative=outflow.
			signedMinor := -m.AmountMinor
			counterparty := tx.MerchantName
			if counterparty == "" {
				counterparty = tx.Name
			}
			rawBytes, _ := json.Marshal(tx)
			all = append(all, ledger.IngestRecord{
				ExternalID:        tx.TransactionID,
				PendingExternalID: tx.PendingTransactionID,
				EventType:         "plaid_sync",
				IsPending:         tx.Pending,
				TransactionDate:   tx.Date,
				AuthorizedDate:    tx.AuthorizedDate,
				AmountMinor:       signedMinor,
				Currency:          ccy,
				CounterpartyName:  counterparty,
				Memo:              tx.Name,
				RawPayloadJSON:    string(rawBytes),
			})
		}

		cur = page.NextCursor
		if !page.HasMore {
			break
		}
	}
	return all, cur, nil
}

// LocalPlaidLinkHTML renders a minimal temporary localhost page for completing Plaid Link OAuth
// cleanly during `books source connect plaid`.
func LocalPlaidLinkHTML(linkToken, callbackPath string) string {
	escapedTok := html.EscapeString(linkToken)
	escapedCB := html.EscapeString(callbackPath)
	return fmt.Sprintf(`<!doctype html>
<html><head><meta charset="utf-8"><title>OpenBooks — Connect Bank via Plaid</title>
<script src="https://cdn.plaid.com/link/v2/stable/link-initialize.js"></script></head>
<body style="font-family:system-ui,sans-serif;max-width:480px;margin:64px auto;padding:0 16px;">
<h2>Connect bank account to OpenBooks</h2>
<p id="status">Opening Plaid Link...</p>
<script>
const handler = Plaid.create({
  token: %q,
  onSuccess: async (public_token, metadata) => {
    document.getElementById('status').textContent = 'Exchanging token locally...';
    const res = await fetch(%q, {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({public_token, metadata})
    });
    document.getElementById('status').textContent = res.ok
      ? 'Connected! You can close this tab and return to the terminal.'
      : 'Connection failed: ' + await res.text();
  },
  onExit: (err) => {
    document.getElementById('status').textContent = err ? ('Cancelled: ' + err.display_message) : 'Closed.';
  }
});
handler.open();
</script></body></html>`, escapedTok, escapedCB)
}

func (c *PlaidClient) postJSON(ctx context.Context, path string, body any) ([]byte, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = PlaidEnvBaseURL("sandbox")
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal plaid body: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("build plaid request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("plaid %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read plaid %s: %w", path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("plaid %s error (%d): %s", path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}
