// Package domain defines the single-source-of-truth accounting primitives
// (Currency, Money, FXRate, Date, ID, and canonical enums) shared across the
// database, core ledger, CLI, HTTP OpenAPI, and MCP layers.
package domain

import (
	"errors"
	"fmt"
	"strings"
)

// ErrInvalidCurrency indicates an unsupported or malformed ISO-4217 currency code.
var ErrInvalidCurrency = errors.New("invalid currency code")

// Currency is an ISO-4217 3-letter uppercase currency code.
type Currency string

// CurrencyInfo describes formatting and minor-unit scaling for an ISO-4217 currency.
type CurrencyInfo struct {
	Code     Currency `json:"code"`
	Exponent int      `json:"exponent"`
	Symbol   string   `json:"symbol"`
	Name     string   `json:"name"`
}

// Supported major global currencies.
var currencyRegistry = map[Currency]CurrencyInfo{
	"USD": {Code: "USD", Exponent: 2, Symbol: "$", Name: "US Dollar"},
	"EUR": {Code: "EUR", Exponent: 2, Symbol: "€", Name: "Euro"},
	"BRL": {Code: "BRL", Exponent: 2, Symbol: "R$", Name: "Brazilian Real"},
	"AUD": {Code: "AUD", Exponent: 2, Symbol: "A$", Name: "Australian Dollar"},
	"CAD": {Code: "CAD", Exponent: 2, Symbol: "C$", Name: "Canadian Dollar"},
	"GBP": {Code: "GBP", Exponent: 2, Symbol: "£", Name: "British Pound"},
	"JPY": {Code: "JPY", Exponent: 0, Symbol: "¥", Name: "Japanese Yen"},
	"AED": {Code: "AED", Exponent: 2, Symbol: "AED", Name: "UAE Dirham"},
	"MAD": {Code: "MAD", Exponent: 2, Symbol: "MAD", Name: "Moroccan Dirham"},
	"THB": {Code: "THB", Exponent: 2, Symbol: "฿", Name: "Thai Baht"},
	"XAF": {Code: "XAF", Exponent: 0, Symbol: "FCFA", Name: "Central African CFA Franc"},
	"XOF": {Code: "XOF", Exponent: 0, Symbol: "CFA", Name: "West African CFA Franc"},
	"CHF": {Code: "CHF", Exponent: 2, Symbol: "CHF", Name: "Swiss Franc"},
	"CNY": {Code: "CNY", Exponent: 2, Symbol: "¥", Name: "Chinese Yuan"},
	"HKD": {Code: "HKD", Exponent: 2, Symbol: "HK$", Name: "Hong Kong Dollar"},
	"SGD": {Code: "SGD", Exponent: 2, Symbol: "S$", Name: "Singapore Dollar"},
	"NZD": {Code: "NZD", Exponent: 2, Symbol: "NZ$", Name: "New Zealand Dollar"},
	"MXN": {Code: "MXN", Exponent: 2, Symbol: "MX$", Name: "Mexican Peso"},
	"INR": {Code: "INR", Exponent: 2, Symbol: "₹", Name: "Indian Rupee"},
	"KRW": {Code: "KRW", Exponent: 0, Symbol: "₩", Name: "South Korean Won"},
	"CLP": {Code: "CLP", Exponent: 0, Symbol: "CLP$", Name: "Chilean Peso"},
	"VND": {Code: "VND", Exponent: 0, Symbol: "₫", Name: "Vietnamese Dong"},
	"SEK": {Code: "SEK", Exponent: 2, Symbol: "kr", Name: "Swedish Krona"},
	"NOK": {Code: "NOK", Exponent: 2, Symbol: "kr", Name: "Norwegian Krone"},
	"DKK": {Code: "DKK", Exponent: 2, Symbol: "kr", Name: "Danish Krone"},
	"PLN": {Code: "PLN", Exponent: 2, Symbol: "zł", Name: "Polish Zloty"},
	"ILS": {Code: "ILS", Exponent: 2, Symbol: "₪", Name: "Israeli New Shekel"},
	"ZAR": {Code: "ZAR", Exponent: 2, Symbol: "R", Name: "South African Rand"},
	"COP": {Code: "COP", Exponent: 2, Symbol: "COL$", Name: "Colombian Peso"},
	"ARS": {Code: "ARS", Exponent: 2, Symbol: "AR$", Name: "Argentine Peso"},
	"KWD": {Code: "KWD", Exponent: 3, Symbol: "KD", Name: "Kuwaiti Dinar"},
	"BHD": {Code: "BHD", Exponent: 3, Symbol: "BD", Name: "Bahraini Dinar"},
	"OMR": {Code: "OMR", Exponent: 3, Symbol: "OMR", Name: "Omani Rial"},
}

// ParseCurrency normalizes and validates a 3-letter ISO-4217 currency code.
func ParseCurrency(raw string) (Currency, error) {
	code := Currency(strings.ToUpper(strings.TrimSpace(raw)))
	if _, ok := currencyRegistry[code]; !ok {
		return "", fmt.Errorf("%w: %q", ErrInvalidCurrency, raw)
	}
	return code, nil
}

// Info returns metadata for a supported currency.
func (c Currency) Info() (CurrencyInfo, error) {
	info, ok := currencyRegistry[c]
	if !ok {
		return CurrencyInfo{}, fmt.Errorf("%w: %q", ErrInvalidCurrency, c)
	}
	return info, nil
}

// Exponent returns the number of decimal places for this currency.
func (c Currency) Exponent() (int, error) {
	info, err := c.Info()
	if err != nil {
		return 0, err
	}
	return info.Exponent, nil
}

// Valid reports whether c is a supported ISO-4217 currency.
func (c Currency) Valid() bool {
	_, ok := currencyRegistry[c]
	return ok
}

// String returns the 3-letter currency code.
func (c Currency) String() string {
	return string(c)
}

// SupportedCurrencies returns all registered ISO-4217 currency definitions.
func SupportedCurrencies() []CurrencyInfo {
	out := make([]CurrencyInfo, 0, len(currencyRegistry))
	for _, info := range currencyRegistry {
		out = append(out, info)
	}
	return out
}
