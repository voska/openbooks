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

// DefaultMercuryBaseURL is Mercury's production REST API base URL.
const DefaultMercuryBaseURL = "https://api.mercury.com"

// MercuryClient fetches read-only transactions from Mercury (Checking & IO Card).
type MercuryClient struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

type mercuryTxnResp struct {
	Total        int              `json:"total"`
	Transactions []mercuryTxnItem `json:"transactions"`
}

type mercuryTxnItem struct {
	ID               string      `json:"id"`
	Amount           json.Number `json:"amount"` // Exact decimal via json.Number (never float64!)
	Status           string      `json:"status"` // pending | sent | cancelled | failed
	CreatedAt        string      `json:"createdAt"`
	PostedAt         string      `json:"postedAt"`
	CounterpartyName string      `json:"counterpartyName"`
	BankDescription  string      `json:"bankDescription"`
	Note             string      `json:"note"`
	Kind             string      `json:"kind"`
}

// FetchTransactions pulls all paginated transactions for a Mercury account (checking,
// savings, or Mercury IO credit account) and maps them to IngestRecords.
func (c *MercuryClient) FetchTransactions(ctx context.Context, accountID, startDate, endDate string) ([]ledger.IngestRecord, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultMercuryBaseURL
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}

	const pageSize = 500
	offset := 0
	var records []ledger.IngestRecord

	for {
		q := url.Values{}
		q.Set("limit", fmt.Sprintf("%d", pageSize))
		if offset > 0 {
			q.Set("offset", fmt.Sprintf("%d", offset))
		}
		if startDate != "" {
			q.Set("start", startDate)
		}
		if endDate != "" {
			q.Set("end", endDate)
		}
		endpoint := fmt.Sprintf("%s/api/v1/account/%s/transactions?%s", base, url.PathEscape(accountID), q.Encode())
		if strings.TrimSpace(accountID) == "" {
			endpoint = fmt.Sprintf("%s/api/v1/transactions?%s", base, q.Encode())
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, fmt.Errorf("build mercury request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
		req.Header.Set("Accept", "application/json")

		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("mercury fetch: %w", err)
		}
		body, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read mercury response: %w", readErr)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("mercury API error (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}

		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		var parsed mercuryTxnResp
		if err := dec.Decode(&parsed); err != nil {
			return nil, fmt.Errorf("decode mercury json: %w", err)
		}

		for _, tx := range parsed.Transactions {
			status := strings.ToLower(strings.TrimSpace(tx.Status))
			if status == "cancelled" || status == "failed" {
				continue
			}
			amt, err := domain.ParseMoney(tx.Amount.String(), "USD")
			if err != nil {
				return nil, fmt.Errorf("mercury txn %s amount %q: %w", tx.ID, tx.Amount, err)
			}
			dtRaw := tx.PostedAt
			if dtRaw == "" {
				dtRaw = tx.CreatedAt
			}
			txDate, err := parseFlexibleDate(dtRaw)
			if err != nil {
				return nil, fmt.Errorf("mercury txn %s date %q: %w", tx.ID, dtRaw, err)
			}
			authDate := ""
			if tx.CreatedAt != "" {
				authDate, _ = parseFlexibleDate(tx.CreatedAt)
			}
			memo := tx.BankDescription
			if tx.Note != "" {
				if memo != "" {
					memo += " — "
				}
				memo += tx.Note
			}
			rawBytes, _ := json.Marshal(tx)
			records = append(records, ledger.IngestRecord{
				ExternalID:       tx.ID,
				EventType:        "mercury_" + tx.Kind,
				IsPending:        status == "pending",
				TransactionDate:  txDate,
				AuthorizedDate:   authDate,
				AmountMinor:      amt.AmountMinor,
				Currency:         "USD",
				CounterpartyName: tx.CounterpartyName,
				Memo:             memo,
				RawPayloadJSON:   string(rawBytes),
			})
		}

		if len(parsed.Transactions) < pageSize {
			break
		}
		offset += len(parsed.Transactions)
	}
	return records, nil
}
