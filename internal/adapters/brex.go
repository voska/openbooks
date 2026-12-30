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

// DefaultBrexBaseURL is Brex's production Transactions API base URL.
const DefaultBrexBaseURL = "https://platform.brexapis.com"

// BrexClient fetches Cash & Card transactions (supporting multi-sub-account corporate cards).
// Brex returns exact integer minor-unit amounts natively (zero float64).
type BrexClient struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

type brexTxnResp struct {
	NextCursor string        `json:"next_cursor"`
	Items      []brexTxnItem `json:"items"`
}

type brexTxnItem struct {
	ID           string `json:"id"`
	Description  string `json:"description"`
	PostedAtDate string `json:"posted_at_date"`
	InitiatedAt  string `json:"initiated_at_date"`
	Type         string `json:"type"`
	Merchant     *struct {
		RawDescriptor string `json:"raw_descriptor"`
	} `json:"merchant"`
	Amount struct {
		Amount   int64  `json:"amount"`   // Exact integer minor units
		Currency string `json:"currency"` // ISO-4217
	} `json:"amount"`
}

// FetchCardTransactions pulls Brex primary card transactions and normalizes sign to bank convention
// (Brex card charges are positive -> inverted to negative credit card outflows).
func (c *BrexClient) FetchCardTransactions(ctx context.Context, cursor string) ([]ledger.IngestRecord, string, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultBrexBaseURL
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	u := base + "/v2/transactions/card/primary?limit=100"
	if cursor != "" {
		u += "&cursor=" + url.QueryEscape(cursor)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, cursor, fmt.Errorf("build brex request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, cursor, fmt.Errorf("brex fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, cursor, fmt.Errorf("read brex response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, cursor, fmt.Errorf("brex API error (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var parsed brexTxnResp
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, cursor, fmt.Errorf("decode brex json: %w", err)
	}

	recs := make([]ledger.IngestRecord, 0, len(parsed.Items))
	for _, it := range parsed.Items {
		ccy, err := domain.ParseCurrency(it.Amount.Currency)
		if err != nil {
			return nil, cursor, fmt.Errorf("brex txn %s currency: %w", it.ID, err)
		}
		txDate := it.PostedAtDate
		isPending := false
		if txDate == "" {
			txDate = it.InitiatedAt
			isPending = true
		}
		cp := it.Description
		if it.Merchant != nil && it.Merchant.RawDescriptor != "" {
			cp = it.Merchant.RawDescriptor
		}
		rawBytes, _ := json.Marshal(it)
		recs = append(recs, ledger.IngestRecord{
			ExternalID:       it.ID,
			EventType:        "brex_" + strings.ToLower(it.Type),
			IsPending:        isPending,
			TransactionDate:  txDate,
			AuthorizedDate:   it.InitiatedAt,
			AmountMinor:      -it.Amount.Amount, // Brex card purchase positive -> outflow negative
			Currency:         ccy,
			CounterpartyName: cp,
			Memo:             it.Description,
			RawPayloadJSON:   string(rawBytes),
		})
	}
	return recs, parsed.NextCursor, nil
}
