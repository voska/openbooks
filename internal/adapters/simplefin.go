package adapters

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

// SimpleFINClient implements the lightweight SimpleFIN Bridge protocol ($15/yr zero-approval bank sync).
type SimpleFINClient struct {
	HTTP *http.Client
}

// ClaimSetupToken decodes a Base64 SimpleFIN setup token and claims the permanent access URL.
func (c *SimpleFINClient) ClaimSetupToken(ctx context.Context, setupToken string) (string, error) {
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(setupToken))
	if err != nil {
		return "", fmt.Errorf("decode simplefin setup token: %w", err)
	}
	claimURL := strings.TrimSpace(string(decoded))
	if !strings.HasPrefix(claimURL, "https://") && !strings.HasPrefix(claimURL, "http://") {
		return "", fmt.Errorf("invalid simplefin claim URL")
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, claimURL, nil)
	if err != nil {
		return "", fmt.Errorf("build simplefin claim request: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("simplefin claim: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read simplefin claim: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("simplefin claim failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return strings.TrimSpace(string(raw)), nil
}

type simpleFINResponse struct {
	Errors   []string           `json:"errors"`
	Accounts []simpleFINAccount `json:"accounts"`
}

type simpleFINAccount struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Currency     string         `json:"currency"`
	Transactions []simpleFINTxn `json:"transactions"`
}

type simpleFINTxn struct {
	ID           string `json:"id"`
	Posted       int64  `json:"posted"` // Unix epoch seconds (0 if pending)
	TransactedAt int64  `json:"transacted_at"`
	Amount       string `json:"amount"` // Exact decimal string
	Description  string `json:"description"`
	Payee        string `json:"payee"`
	Memo         string `json:"memo"`
	Pending      bool   `json:"pending"`
}

// FetchTransactions pulls transactions from a claimed SimpleFIN access URL.
func (c *SimpleFINClient) FetchTransactions(ctx context.Context, accessURL, accountID string, startUnix int64) ([]ledger.IngestRecord, error) {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	u, err := url.Parse(strings.TrimRight(accessURL, "/") + "/accounts")
	if err != nil {
		return nil, fmt.Errorf("parse simplefin access URL: %w", err)
	}
	if startUnix > 0 {
		q := u.Query()
		q.Set("start-date", strconv.FormatInt(startUnix, 10))
		u.RawQuery = q.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build simplefin request: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("simplefin fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read simplefin response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("simplefin error (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var parsed simpleFINResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode simplefin json: %w", err)
	}

	var records []ledger.IngestRecord
	for _, acct := range parsed.Accounts {
		if accountID != "" && acct.ID != accountID {
			continue
		}
		ccy := domain.Currency("USD")
		if acct.Currency != "" {
			if p, pErr := domain.ParseCurrency(acct.Currency); pErr == nil {
				ccy = p
			}
		}
		for _, tx := range acct.Transactions {
			m, err := domain.ParseMoney(tx.Amount, ccy)
			if err != nil {
				return nil, fmt.Errorf("simplefin txn %s amount %q: %w", tx.ID, tx.Amount, err)
			}
			ts := tx.Posted
			if ts == 0 {
				ts = tx.TransactedAt
			}
			txDate := time.Unix(ts, 0).UTC().Format("2006-01-02")
			cp := tx.Payee
			if cp == "" {
				cp = tx.Description
			}
			memo := tx.Memo
			if memo == "" {
				memo = tx.Description
			}
			rawBytes, _ := json.Marshal(tx)
			records = append(records, ledger.IngestRecord{
				ExternalID:       tx.ID,
				EventType:        "simplefin",
				IsPending:        tx.Pending || tx.Posted == 0,
				TransactionDate:  txDate,
				AmountMinor:      m.AmountMinor,
				Currency:         ccy,
				CounterpartyName: cp,
				Memo:             memo,
				RawPayloadJSON:   string(rawBytes),
			})
		}
	}
	return records, nil
}
