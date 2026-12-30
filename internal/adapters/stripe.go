package adapters

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

// DefaultStripeBaseURL is Stripe's production REST API base URL.
const DefaultStripeBaseURL = "https://api.stripe.com"

// StripeClient fetches Stripe Balance Transactions with exact integer gross/fee/net splits
// so revenue and Stripe processing fees are never conflated by bank-feed netting.
type StripeClient struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

type stripeListResp struct {
	HasMore bool           `json:"has_more"`
	Data    []stripeBalTxn `json:"data"`
}

type stripeBalTxn struct {
	ID          string `json:"id"`
	Amount      int64  `json:"amount"`   // Exact gross integer minor units
	Fee         int64  `json:"fee"`      // Exact positive Stripe fee minor units
	Net         int64  `json:"net"`      // Exact net integer minor units (amount - fee)
	Currency    string `json:"currency"` // lowercase ISO-4217 e.g. "usd"
	Created     int64  `json:"created"`  // Unix timestamp
	Status      string `json:"status"`   // available | pending
	Type        string `json:"type"`     // charge | refund | payout | adjustment | stripe_fee
	Description string `json:"description"`
	Source      string `json:"source"`
}

// FetchBalanceTransactions pulls balance transactions and preserves gross vs. fee splits.
func (c *StripeClient) FetchBalanceTransactions(ctx context.Context, startingAfter string) ([]ledger.IngestRecord, string, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultStripeBaseURL
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}

	q := url.Values{}
	q.Set("limit", "100")
	if startingAfter != "" {
		q.Set("starting_after", startingAfter)
	}
	endpoint := fmt.Sprintf("%s/v1/balance_transactions?%s", base, q.Encode())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", fmt.Errorf("build stripe request: %w", err)
	}
	req.SetBasicAuth(c.APIKey, "")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("stripe fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("read stripe response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("stripe API error (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed stripeListResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, "", fmt.Errorf("decode stripe json: %w", err)
	}

	records := make([]ledger.IngestRecord, 0, len(parsed.Data))
	lastID := startingAfter
	for _, tx := range parsed.Data {
		ccy, err := domain.ParseCurrency(tx.Currency)
		if err != nil {
			return nil, "", fmt.Errorf("stripe txn %s currency %q: %w", tx.ID, tx.Currency, err)
		}
		txDate := time.Unix(tx.Created, 0).UTC().Format("2006-01-02")
		rawBytes, _ := json.Marshal(tx)
		records = append(records, ledger.IngestRecord{
			ExternalID:       tx.ID,
			EventType:        "stripe_" + tx.Type,
			IsPending:        strings.EqualFold(tx.Status, "pending"),
			TransactionDate:  txDate,
			AmountMinor:      tx.Net,
			FeeMinor:         tx.Fee,
			Currency:         ccy,
			CounterpartyName: "Stripe (" + tx.Type + ")",
			Memo:             tx.Description,
			RawPayloadJSON:   string(rawBytes),
		})
		lastID = tx.ID
	}
	return records, lastID, nil
}
