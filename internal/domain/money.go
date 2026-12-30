package domain

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// FXRateScale is 10^9 (nano-scale fixed point). 1.000000000 == FXRateScale.
const FXRateScale int64 = 1_000_000_000

const fxDecimals = 9

var (
	// ErrInvalidMoney indicates a malformed decimal amount or currency mismatch.
	ErrInvalidMoney = errors.New("invalid monetary amount")
	// ErrCurrencyMismatch indicates arithmetic across differing currencies.
	ErrCurrencyMismatch = errors.New("currency mismatch")
	// ErrOverflow indicates an int64 overflow in monetary arithmetic.
	ErrOverflow = errors.New("monetary overflow")
	// ErrInvalidFXRate indicates a zero, negative, or malformed exchange rate.
	ErrInvalidFXRate = errors.New("invalid exchange rate")
)

// Money represents an exact monetary value stored in currency minor units.
// Floating-point numbers are never used anywhere in storage or arithmetic.
type Money struct {
	AmountMinor int64    `json:"amount_minor"`
	Currency    Currency `json:"currency"`
}

// MoneyDisplay is the canonical API/CLI representation carrying both exact minor units
// and a human/agent-safe decimal display string.
type MoneyDisplay struct {
	AmountMinor int64    `json:"amount_minor"`
	Amount      string   `json:"amount"`
	Currency    Currency `json:"currency"`
}

// NewMoney creates a validated Money value from minor units.
func NewMoney(minor int64, currency Currency) (Money, error) {
	if !currency.Valid() {
		return Money{}, fmt.Errorf("%w: %q", ErrInvalidCurrency, currency)
	}
	return Money{AmountMinor: minor, Currency: currency}, nil
}

// ParseMoney parses an exact decimal string (e.g. "123.45", "-1000", "1500.5")
// into integer minor units for the given currency. Extra precision beyond the
// currency's exponent is rejected rather than silently truncated.
func ParseMoney(raw string, currency Currency) (Money, error) {
	exp, err := currency.Exponent()
	if err != nil {
		return Money{}, err
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return Money{}, fmt.Errorf("%w: empty string", ErrInvalidMoney)
	}
	neg := false
	switch s[0] {
	case '-':
		neg = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" {
		return Money{}, fmt.Errorf("%w: %q", ErrInvalidMoney, raw)
	}

	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return Money{}, fmt.Errorf("%w: %q", ErrInvalidMoney, raw)
	}
	wholePart := parts[0]
	fracPart := ""
	if len(parts) == 2 {
		fracPart = parts[1]
	}
	if wholePart == "" && fracPart == "" {
		return Money{}, fmt.Errorf("%w: %q", ErrInvalidMoney, raw)
	}
	if wholePart == "" {
		wholePart = "0"
	}
	if !isAllDigits(wholePart) || !isAllDigits(fracPart) {
		return Money{}, fmt.Errorf("%w: %q", ErrInvalidMoney, raw)
	}
	if len(fracPart) > exp {
		// Allow trailing zeros beyond currency exponent (e.g., "100.000" for USD),
		// reject non-zero sub-minor digits to prevent silent truncation.
		for _, ch := range fracPart[exp:] {
			if ch != '0' {
				return Money{}, fmt.Errorf("%w: %q exceeds %d decimal places for %s", ErrInvalidMoney, raw, exp, currency)
			}
		}
		fracPart = fracPart[:exp]
	}
	for len(fracPart) < exp {
		fracPart += "0"
	}

	combined := wholePart + fracPart
	if neg {
		combined = "-" + combined
	}
	val, parseErr := strconv.ParseInt(combined, 10, 64)
	if parseErr != nil {
		return Money{}, fmt.Errorf("%w: %q: %w", ErrOverflow, raw, parseErr)
	}
	return Money{AmountMinor: val, Currency: currency}, nil
}

// Display returns the canonical structured display form (minor units + decimal string).
func (m Money) Display() (MoneyDisplay, error) {
	s, err := m.FormatDecimal()
	if err != nil {
		return MoneyDisplay{}, err
	}
	return MoneyDisplay{
		AmountMinor: m.AmountMinor,
		Amount:      s,
		Currency:    m.Currency,
	}, nil
}

// FormatDecimal formats minor units as an exact base-10 string with fixed currency decimals.
func (m Money) FormatDecimal() (string, error) {
	exp, err := m.Currency.Exponent()
	if err != nil {
		return "", err
	}
	if exp == 0 {
		return strconv.FormatInt(m.AmountMinor, 10), nil
	}

	neg := m.AmountMinor < 0
	var digits string
	if neg {
		if m.AmountMinor == math.MinInt64 {
			digits = "9223372036854775808"
		} else {
			digits = strconv.FormatInt(-m.AmountMinor, 10)
		}
	} else {
		digits = strconv.FormatInt(m.AmountMinor, 10)
	}
	if len(digits) <= exp {
		digits = strings.Repeat("0", exp-len(digits)+1) + digits
	}
	split := len(digits) - exp
	out := digits[:split] + "." + digits[split:]
	if neg {
		return "-" + out, nil
	}
	return out, nil
}

// Add returns m + other with currency and int64 overflow checks.
func (m Money) Add(other Money) (Money, error) {
	if m.Currency != other.Currency {
		return Money{}, fmt.Errorf("%w: %s vs %s", ErrCurrencyMismatch, m.Currency, other.Currency)
	}
	if (other.AmountMinor > 0 && m.AmountMinor > math.MaxInt64-other.AmountMinor) ||
		(other.AmountMinor < 0 && m.AmountMinor < math.MinInt64-other.AmountMinor) {
		return Money{}, fmt.Errorf("%w: add %d + %d", ErrOverflow, m.AmountMinor, other.AmountMinor)
	}
	return Money{AmountMinor: m.AmountMinor + other.AmountMinor, Currency: m.Currency}, nil
}

// Sub returns m - other with currency and int64 overflow checks.
func (m Money) Sub(other Money) (Money, error) {
	if m.Currency != other.Currency {
		return Money{}, fmt.Errorf("%w: %s vs %s", ErrCurrencyMismatch, m.Currency, other.Currency)
	}
	if (other.AmountMinor < 0 && m.AmountMinor > math.MaxInt64+other.AmountMinor) ||
		(other.AmountMinor > 0 && m.AmountMinor < math.MinInt64+other.AmountMinor) {
		return Money{}, fmt.Errorf("%w: sub %d - %d", ErrOverflow, m.AmountMinor, other.AmountMinor)
	}
	return Money{AmountMinor: m.AmountMinor - other.AmountMinor, Currency: m.Currency}, nil
}

// FXRate represents an exact exchange rate scaled by 10^9 (FXRateScale):
// 1 major unit of Base currency equals (RateNanos / 1e9) major units of Quote currency.
type FXRate struct {
	Base      Currency `json:"base"`
	Quote     Currency `json:"quote"`
	RateNanos int64    `json:"rate_nanos"`
	Date      Date     `json:"date"`
	Source    string   `json:"source"`
}

// IdentityFXRate returns the exact 1.0 rate for a currency against itself.
func IdentityFXRate(currency Currency, date Date) (FXRate, error) {
	if !currency.Valid() {
		return FXRate{}, fmt.Errorf("%w: %q", ErrInvalidCurrency, currency)
	}
	return FXRate{
		Base:      currency,
		Quote:     currency,
		RateNanos: FXRateScale,
		Date:      date,
		Source:    "identity",
	}, nil
}

// ParseFXRate parses a positive decimal FX rate string (up to 9 decimal places).
func ParseFXRate(base, quote Currency, raw string, date Date, source string) (FXRate, error) {
	if !base.Valid() {
		return FXRate{}, fmt.Errorf("%w: %q", ErrInvalidCurrency, base)
	}
	if !quote.Valid() {
		return FXRate{}, fmt.Errorf("%w: %q", ErrInvalidCurrency, quote)
	}
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "-") {
		return FXRate{}, fmt.Errorf("%w: %q", ErrInvalidFXRate, raw)
	}
	s = strings.TrimPrefix(s, "+")
	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return FXRate{}, fmt.Errorf("%w: %q", ErrInvalidFXRate, raw)
	}
	wholePart := parts[0]
	fracPart := ""
	if len(parts) == 2 {
		fracPart = parts[1]
	}
	if wholePart == "" {
		wholePart = "0"
	}
	if !isAllDigits(wholePart) || !isAllDigits(fracPart) {
		return FXRate{}, fmt.Errorf("%w: %q", ErrInvalidFXRate, raw)
	}
	if len(fracPart) > fxDecimals {
		return FXRate{}, fmt.Errorf("%w: %q exceeds %d decimal places", ErrInvalidFXRate, raw, fxDecimals)
	}
	for len(fracPart) < fxDecimals {
		fracPart += "0"
	}
	nanos, err := strconv.ParseInt(wholePart+fracPart, 10, 64)
	if err != nil || nanos <= 0 {
		return FXRate{}, fmt.Errorf("%w: %q", ErrInvalidFXRate, raw)
	}
	return FXRate{
		Base:      base,
		Quote:     quote,
		RateNanos: nanos,
		Date:      date,
		Source:    strings.TrimSpace(source),
	}, nil
}

// FormatDecimal formats RateNanos as an exact decimal string trimmed of trailing zeros
// (preserving at least one fractional digit, e.g. "1.0" or "0.725005").
func (r FXRate) FormatDecimal() string {
	digits := strconv.FormatInt(r.RateNanos, 10)
	if len(digits) <= fxDecimals {
		digits = strings.Repeat("0", fxDecimals-len(digits)+1) + digits
	}
	split := len(digits) - fxDecimals
	whole := digits[:split]
	frac := strings.TrimRight(digits[split:], "0")
	if frac == "" {
		frac = "0"
	}
	return whole + "." + frac
}

// Convert converts m (in r.Base) into r.Quote using exact big.Int rational arithmetic
// and banker's half-even rounding.
func (r FXRate) Convert(m Money) (Money, error) {
	if m.Currency != r.Base {
		return Money{}, fmt.Errorf("%w: money=%s rate.base=%s", ErrCurrencyMismatch, m.Currency, r.Base)
	}
	if r.RateNanos <= 0 {
		return Money{}, fmt.Errorf("%w: rate must be positive", ErrInvalidFXRate)
	}
	if r.Base == r.Quote && r.RateNanos == FXRateScale {
		return m, nil
	}
	baseExp, err := r.Base.Exponent()
	if err != nil {
		return Money{}, err
	}
	quoteExp, err := r.Quote.Exponent()
	if err != nil {
		return Money{}, err
	}

	// target_minor = amount_minor * rate_nanos * 10^(quoteExp - baseExp) / 10^9
	num := new(big.Int).Mul(big.NewInt(m.AmountMinor), big.NewInt(r.RateNanos))
	den := big.NewInt(FXRateScale)

	expDiff := quoteExp - baseExp
	if expDiff > 0 {
		num.Mul(num, pow10Big(expDiff))
	} else if expDiff < 0 {
		den.Mul(den, pow10Big(-expDiff))
	}

	rounded, ok := divRoundHalfEvenInt64(num, den)
	if !ok {
		return Money{}, fmt.Errorf("%w: fx conversion overflow", ErrOverflow)
	}
	return Money{AmountMinor: rounded, Currency: r.Quote}, nil
}

// divRoundHalfEvenInt64 computes num/den with IEEE banker's half-even rounding.
func divRoundHalfEvenInt64(num, den *big.Int) (int64, bool) {
	neg := num.Sign() < 0
	absNum := new(big.Int).Abs(num)

	quo, rem := new(big.Int).QuoRem(absNum, den, new(big.Int))
	if rem.Sign() != 0 {
		twiceRem := new(big.Int).Lsh(rem, 1)
		cmp := twiceRem.Cmp(den)
		if cmp > 0 || (cmp == 0 && quo.Bit(0) == 1) {
			quo.Add(quo, big.NewInt(1))
		}
	}
	if neg {
		quo.Neg(quo)
	}
	if !quo.IsInt64() {
		return 0, false
	}
	return quo.Int64(), true
}

func pow10Big(n int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
}

func isAllDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
