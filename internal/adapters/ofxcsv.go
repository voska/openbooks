// Package adapters implements aggregator-proof bank, fintech, payroll, statement,
// and QuickBooks Online ingestion adapters (zero float64, zero CGO).
package adapters

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

// ParseStatement auto-detects OFX/QFX/QBO vs. CSV statement files and converts
// them into deterministic, idempotent ledger.IngestRecord items.
func ParseStatement(data []byte, filename string, defaultCurrency domain.Currency) ([]ledger.IngestRecord, error) {
	if defaultCurrency == "" {
		defaultCurrency = "USD"
	}
	trimmed := bytes.TrimSpace(data)
	lowerName := strings.ToLower(filename)
	if strings.HasSuffix(lowerName, ".ofx") || strings.HasSuffix(lowerName, ".qfx") || strings.HasSuffix(lowerName, ".qbo") ||
		bytes.Contains(trimmed[:min(len(trimmed), 512)], []byte("OFXHEADER")) ||
		bytes.Contains(trimmed[:min(len(trimmed), 512)], []byte("<OFX>")) {
		return ParseOFX(trimmed, defaultCurrency)
	}
	return ParseCSVStatement(trimmed, defaultCurrency)
}

var (
	reOFXBlock = regexp.MustCompile(`(?is)<STMTTRN>(.*?)</STMTTRN>`)
	reOFXTag   = regexp.MustCompile(`(?i)<([A-Z0-9_.]+)>([^<\r\n]+)`)
)

// ParseOFX parses SGML and XML OFX/QFX/QBO bank and credit card statements.
func ParseOFX(data []byte, defaultCurrency domain.Currency) ([]ledger.IngestRecord, error) {
	text := string(data)
	ccy := defaultCurrency
	if m := regexp.MustCompile(`(?i)<CURDEF>([A-Z]{3})`).FindStringSubmatch(text); len(m) == 2 {
		if parsed, err := domain.ParseCurrency(m[1]); err == nil {
			ccy = parsed
		}
	}

	blocks := reOFXBlock.FindAllStringSubmatch(text, -1)
	if len(blocks) == 0 {
		return nil, fmt.Errorf("no <STMTTRN> transactions found in OFX payload")
	}

	records := make([]ledger.IngestRecord, 0, len(blocks))
	for i, blk := range blocks {
		fields := map[string]string{}
		for _, m := range reOFXTag.FindAllStringSubmatch(blk[1], -1) {
			fields[strings.ToUpper(strings.TrimSpace(m[1]))] = strings.TrimSpace(m[2])
		}
		dtRaw := fields["DTPOSTED"]
		if dtRaw == "" {
			dtRaw = fields["DTUSER"]
		}
		txDate, err := parseFlexibleDate(dtRaw)
		if err != nil {
			return nil, fmt.Errorf("ofx txn %d date %q: %w", i+1, dtRaw, err)
		}
		amt, err := parseAmountString(fields["TRNAMT"], ccy)
		if err != nil {
			return nil, fmt.Errorf("ofx txn %d amount %q: %w", i+1, fields["TRNAMT"], err)
		}
		fitID := fields["FITID"]
		name := fields["NAME"]
		memo := fields["MEMO"]
		if fitID == "" {
			fitID = deterministicTxnID("ofx", txDate, amt, name, memo, i)
		}
		rawJSON, _ := json.Marshal(fields)
		records = append(records, ledger.IngestRecord{
			ExternalID:       fitID,
			EventType:        "ofx_stmttrn",
			TransactionDate:  txDate,
			AmountMinor:      amt,
			Currency:         ccy,
			CounterpartyName: name,
			Memo:             memo,
			RawPayloadJSON:   string(rawJSON),
		})
	}
	return records, nil
}

// ParseCSVStatement parses common US bank/card CSV exports (Mercury, Apple Card,
// other US bank and card exports, generic Date/Description/Amount or Debit/Credit).
func ParseCSVStatement(data []byte, defaultCurrency domain.Currency) ([]ledger.IngestRecord, error) {
	// Strip UTF-8 BOM if present.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true

	header, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("read csv header: %w", err)
	}
	colIdx := map[string]int{}
	for i, h := range header {
		norm := strings.ToLower(strings.TrimSpace(h))
		colIdx[norm] = i
	}

	dateCol := firstCol(colIdx, "date", "transaction date", "clearing date", "posted date", "post date", "date (utc)")
	descCol := firstCol(colIdx, "description", "merchant", "name", "payee", "counterparty", "bank description")
	memoCol := firstCol(colIdx, "memo", "note", "notes", "category", "reference", "extended details")
	amtCol := firstCol(colIdx, "amount", "amount (usd)", "transaction amount")
	debitCol := firstCol(colIdx, "debit", "withdrawal", "outflow")
	creditCol := firstCol(colIdx, "credit", "deposit", "inflow")
	idCol := firstCol(colIdx, "id", "transaction id", "reference number", "fitid")
	statusCol := firstCol(colIdx, "status")
	ccyCol := firstCol(colIdx, "currency")

	if dateCol < 0 {
		return nil, fmt.Errorf("csv missing recognizable date column (headers: %v)", header)
	}
	if amtCol < 0 && debitCol < 0 && creditCol < 0 {
		return nil, fmt.Errorf("csv missing amount or debit/credit columns (headers: %v)", header)
	}

	// Apple Card CSV puts purchases as positive numbers ("Amount (USD)") with Type="Purchase" and payments as negative.
	_, hasClearing := colIdx["clearing date"]
	_, hasPurchasedBy := colIdx["purchased by"]
	isAppleCard := hasClearing && hasPurchasedBy
	typeCol := firstCol(colIdx, "type")

	seenCounts := map[string]int{}
	var records []ledger.IngestRecord
	rowNum := 1
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read csv row %d: %w", rowNum+1, err)
		}
		rowNum++
		if len(row) == 0 || strings.TrimSpace(cellAt(row, dateCol)) == "" {
			continue
		}

		txDate, err := parseFlexibleDate(cellAt(row, dateCol))
		if err != nil {
			return nil, fmt.Errorf("csv row %d date %q: %w", rowNum, cellAt(row, dateCol), err)
		}

		ccy := defaultCurrency
		if ccyCol >= 0 && strings.TrimSpace(cellAt(row, ccyCol)) != "" {
			if parsed, pErr := domain.ParseCurrency(cellAt(row, ccyCol)); pErr == nil {
				ccy = parsed
			}
		}

		var amtMinor int64
		if amtCol >= 0 && strings.TrimSpace(cellAt(row, amtCol)) != "" {
			amtMinor, err = parseAmountString(cellAt(row, amtCol), ccy)
			if err != nil {
				return nil, fmt.Errorf("csv row %d amount %q: %w", rowNum, cellAt(row, amtCol), err)
			}
			if isAppleCard {
				// Apple Card exports charges positive and payments negative; invert to bank-signed convention.
				amtMinor = -amtMinor
			}
		} else {
			var dr, cr int64
			if debitCol >= 0 && strings.TrimSpace(cellAt(row, debitCol)) != "" {
				dr, err = parseAmountString(cellAt(row, debitCol), ccy)
				if err != nil {
					return nil, fmt.Errorf("csv row %d debit: %w", rowNum, err)
				}
				if dr < 0 {
					dr = -dr
				}
			}
			if creditCol >= 0 && strings.TrimSpace(cellAt(row, creditCol)) != "" {
				cr, err = parseAmountString(cellAt(row, creditCol), ccy)
				if err != nil {
					return nil, fmt.Errorf("csv row %d credit: %w", rowNum, err)
				}
				if cr < 0 {
					cr = -cr
				}
			}
			// Bank statement Debit = outflow (-), Credit = inflow (+).
			amtMinor = cr - dr
		}

		if amtMinor == 0 {
			continue
		}

		counterparty := strings.TrimSpace(cellAt(row, descCol))
		memo := strings.TrimSpace(cellAt(row, memoCol))
		if typeCol >= 0 && memo == "" {
			memo = strings.TrimSpace(cellAt(row, typeCol))
		}
		isPending := strings.EqualFold(strings.TrimSpace(cellAt(row, statusCol)), "pending")

		extID := strings.TrimSpace(cellAt(row, idCol))
		if extID == "" {
			sig := fmt.Sprintf("%s|%d|%s|%s", txDate, amtMinor, counterparty, memo)
			seenCounts[sig]++
			extID = deterministicTxnID("csv", txDate, amtMinor, counterparty, memo, seenCounts[sig])
		}

		rawObj := map[string]string{}
		for i, h := range header {
			if i < len(row) {
				rawObj[h] = row[i]
			}
		}
		rawBytes, _ := json.Marshal(rawObj)

		records = append(records, ledger.IngestRecord{
			ExternalID:       extID,
			EventType:        "csv_row",
			IsPending:        isPending,
			TransactionDate:  txDate,
			AmountMinor:      amtMinor,
			Currency:         ccy,
			CounterpartyName: counterparty,
			Memo:             memo,
			RawPayloadJSON:   string(rawBytes),
		})
	}
	return records, nil
}

func firstCol(m map[string]int, names ...string) int {
	for _, n := range names {
		if idx, ok := m[n]; ok {
			return idx
		}
	}
	return -1
}

func cellAt(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return row[idx]
}

func parseAmountString(raw string, ccy domain.Currency) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty amount")
	}
	neg := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		neg = true
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	s = strings.ReplaceAll(s, "$", "")
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, " ", "")
	if neg && !strings.HasPrefix(s, "-") {
		s = "-" + s
	}
	m, err := domain.ParseMoney(s, ccy)
	if err != nil {
		return 0, fmt.Errorf("parse money %q: %w", raw, err)
	}
	return m.AmountMinor, nil
}

func parseFlexibleDate(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if len(s) >= 8 && isAllDigits(s[:8]) {
		// OFX timestamp e.g. 20261203120000[-5:EST] -> 2026-12-03
		cand := s[0:4] + "-" + s[4:6] + "-" + s[6:8]
		if d, err := domain.ParseDate(cand); err == nil {
			return d.String(), nil
		}
	}
	if len(s) >= 10 {
		if d, err := domain.ParseDate(s[:10]); err == nil {
			return d.String(), nil
		}
	}
	layouts := []string{
		"2006-01-02",
		"01/02/2006",
		"1/2/2006",
		"01-02-2006",
		"2006/01/02",
		time.RFC3339,
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02"), nil
		}
	}
	return "", fmt.Errorf("unrecognized date format %q", raw)
}

func isAllDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func deterministicTxnID(prefix, txDate string, amountMinor int64, counterparty, memo string, seq int) string {
	payload := fmt.Sprintf("%s|%s|%d|%s|%s|%d", prefix, txDate, amountMinor, counterparty, memo, seq)
	sum := sha256.Sum256([]byte(payload))
	return prefix + "_" + hex.EncodeToString(sum[:12])
}
