package adapters

import (
	"bytes"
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

// DefaultAirwallexBaseURL is Airwallex's production Global Accounts API base URL.
const DefaultAirwallexBaseURL = "https://api.airwallex.com"

// AirwallexClient fetches multi-currency global account financial transactions
// (including 0-decimal currencies such as JPY and 2-decimal currencies such as EUR).
type AirwallexClient struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

type airwallexTxnResp struct {
	HasMore bool               `json:"has_more"`
	Items   []airwallexTxnItem `json:"items"`
}

type airwallexTxnItem struct {
	ID          string      `json:"id"`
	SourceType  string      `json:"source_type"` // PAYOUT | DEPOSIT | CONVERSION | FEE | CARD_TRANSACTION
	Currency    string      `json:"currency"`
	Amount      json.Number `json:"amount"` // Exact decimal via json.Number (zero float64)
	Fee         json.Number `json:"fee"`
	Net         json.Number `json:"net"`
	Status      string      `json:"status"` // PENDING | SETTLED
	CreatedAt   string      `json:"created_at"`
	SettledAt   string      `json:"settled_at"`
	Description string      `json:"description"`
}

// FetchFinancialTransactions pulls multi-currency financial transactions from Airwallex.
func (c *AirwallexClient) FetchFinancialTransactions(ctx context.Context, currencyFilter, fromCreatedAt string) ([]ledger.IngestRecord, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultAirwallexBaseURL
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	q := url.Values{}
	q.Set("page_size", "100")
	if currencyFilter != "" {
		q.Set("currency", strings.ToUpper(currencyFilter))
	}
	if fromCreatedAt != "" {
		q.Set("from_created_at", fromCreatedAt)
	}
	endpoint := fmt.Sprintf("%s/api/v1/financial_transactions?%s", base, q.Encode())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build airwallex request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("airwallex fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read airwallex response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("airwallex API error (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var parsed airwallexTxnResp
	if err := dec.Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode airwallex json: %w", err)
	}

	recs := make([]ledger.IngestRecord, 0, len(parsed.Items))
	for _, tx := range parsed.Items {
		ccy, err := domain.ParseCurrency(tx.Currency)
		if err != nil {
			return nil, fmt.Errorf("airwallex txn %s currency %q: %w", tx.ID, tx.Currency, err)
		}
		amtStr := tx.Net.String()
		if amtStr == "" {
			amtStr = tx.Amount.String()
		}
		netM, err := domain.ParseMoney(amtStr, ccy)
		if err != nil {
			return nil, fmt.Errorf("airwallex txn %s net %q: %w", tx.ID, amtStr, err)
		}
		var feeMinor int64
		if tx.Fee.String() != "" {
			if fm, fErr := domain.ParseMoney(tx.Fee.String(), ccy); fErr == nil {
				if fm.AmountMinor < 0 {
					feeMinor = -fm.AmountMinor
				} else {
					feeMinor = fm.AmountMinor
				}
			}
		}
		dtRaw := tx.SettledAt
		if dtRaw == "" {
			dtRaw = tx.CreatedAt
		}
		txDate, err := parseFlexibleDate(dtRaw)
		if err != nil {
			return nil, fmt.Errorf("airwallex txn %s date %q: %w", tx.ID, dtRaw, err)
		}
		rawBytes, _ := json.Marshal(tx)
		recs = append(recs, ledger.IngestRecord{
			ExternalID:       tx.ID,
			EventType:        "airwallex_" + strings.ToLower(tx.SourceType),
			IsPending:        strings.EqualFold(tx.Status, "PENDING"),
			TransactionDate:  txDate,
			AmountMinor:      netM.AmountMinor,
			FeeMinor:         feeMinor,
			Currency:         ccy,
			CounterpartyName: "Airwallex " + tx.SourceType,
			Memo:             tx.Description,
			RawPayloadJSON:   string(rawBytes),
		})
	}
	return recs, nil
}
