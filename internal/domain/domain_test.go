package domain_test

import (
	"math"
	"testing"
	"time"

	"github.com/voska/openbooks/internal/domain"
)

func TestParseMoneyAndFormat(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		currency domain.Currency
		wantMin  int64
		wantFmt  string
		wantErr  bool
	}{
		{name: "usd cents", raw: "123.45", currency: "USD", wantMin: 12345, wantFmt: "123.45"},
		{name: "usd negative", raw: "-0.05", currency: "USD", wantMin: -5, wantFmt: "-0.05"},
		{name: "usd whole", raw: "3750", currency: "USD", wantMin: 375000, wantFmt: "3750.00"},
		{name: "usd trailing zeros ok", raw: "42.5000", currency: "USD", wantMin: 4250, wantFmt: "42.50"},
		{name: "usd sub-cent rejected", raw: "42.505", currency: "USD", wantErr: true},
		{name: "jpy zero exponent", raw: "1542", currency: "JPY", wantMin: 1542, wantFmt: "1542"},
		{name: "jpy decimals rejected", raw: "1542.5", currency: "JPY", wantErr: true},
		{name: "xof zero exponent", raw: "25000", currency: "XOF", wantMin: 25000, wantFmt: "25000"},
		{name: "kwd three decimals", raw: "12.345", currency: "KWD", wantMin: 12345, wantFmt: "12.345"},
		{name: "cad two decimals", raw: "3641.35", currency: "CAD", wantMin: 364135, wantFmt: "3641.35"},
		{name: "empty rejected", raw: "", currency: "USD", wantErr: true},
		{name: "bad currency", raw: "10.00", currency: "ZZZ", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := domain.ParseMoney(tc.raw, tc.currency)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q %s, got %+v", tc.raw, tc.currency, m)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if m.AmountMinor != tc.wantMin {
				t.Fatalf("minor got %d want %d", m.AmountMinor, tc.wantMin)
			}
			got, err := m.FormatDecimal()
			if err != nil {
				t.Fatalf("format error: %v", err)
			}
			if got != tc.wantFmt {
				t.Fatalf("format got %q want %q", got, tc.wantFmt)
			}
		})
	}
}

func TestMoneyArithmeticOverflowAndCurrencyGuard(t *testing.T) {
	usd1, _ := domain.NewMoney(100, "USD")
	eur1, _ := domain.NewMoney(100, "EUR")
	if _, err := usd1.Add(eur1); err == nil {
		t.Fatal("expected currency mismatch error on Add")
	}
	if _, err := usd1.Sub(eur1); err == nil {
		t.Fatal("expected currency mismatch error on Sub")
	}

	maxUSD, _ := domain.NewMoney(math.MaxInt64, "USD")
	if _, err := maxUSD.Add(usd1); err == nil {
		t.Fatal("expected overflow error on Add")
	}
	minUSD, _ := domain.NewMoney(math.MinInt64, "USD")
	if _, err := minUSD.Sub(usd1); err == nil {
		t.Fatal("expected overflow error on Sub")
	}
	// FormatDecimal must handle MinInt64 safely.
	if s, err := minUSD.FormatDecimal(); err != nil || s == "" {
		t.Fatalf("MinInt64 format failed: %q %v", s, err)
	}
}

func TestFXConvertExactBankersRounding(t *testing.T) {
	d, _ := domain.ParseDate("2026-12-03")

	// Example: C$3,641.35 CAD * 0.725005 = 2639.99695675 -> rounds up to $2,640.00 USD.
	cad, _ := domain.ParseMoney("3641.35", "CAD")
	rateCADUSD, err := domain.ParseFXRate("CAD", "USD", "0.725005", d, "bank_spot")
	if err != nil {
		t.Fatalf("ParseFXRate: %v", err)
	}
	usd, err := rateCADUSD.Convert(cad)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if usd.AmountMinor != 264000 || usd.Currency != "USD" {
		t.Fatalf("got %+v, want 264000 USD", usd)
	}

	// Cross-exponent: 1000 JPY (exp 0) -> USD (exp 2) at 0.0065 -> $6.50 USD.
	jpy, _ := domain.ParseMoney("1000", "JPY")
	rateJPYUSD, err := domain.ParseFXRate("JPY", "USD", "0.0065", d, "ecb")
	if err != nil {
		t.Fatalf("ParseFXRate JPY: %v", err)
	}
	usdFromJPY, err := rateJPYUSD.Convert(jpy)
	if err != nil {
		t.Fatalf("Convert JPY->USD: %v", err)
	}
	if usdFromJPY.AmountMinor != 650 {
		t.Fatalf("JPY->USD got %d want 650", usdFromJPY.AmountMinor)
	}

	// Cross-exponent half-even tie: 10.00 USD -> JPY at 154.25 = 1542.5 -> rounds to even 1542.
	usd10, _ := domain.ParseMoney("10.00", "USD")
	rateUSDJPY, err := domain.ParseFXRate("USD", "JPY", "154.25", d, "ecb")
	if err != nil {
		t.Fatalf("ParseFXRate USD->JPY: %v", err)
	}
	jpyOut, err := rateUSDJPY.Convert(usd10)
	if err != nil {
		t.Fatalf("Convert USD->JPY: %v", err)
	}
	if jpyOut.AmountMinor != 1542 {
		t.Fatalf("half-even tie got %d want 1542", jpyOut.AmountMinor)
	}

	// Next odd half-even tie: 10.00 USD -> JPY at 154.35 = 1543.5 -> rounds to even 1544.
	rateUSDJPY2, _ := domain.ParseFXRate("USD", "JPY", "154.35", d, "ecb")
	jpyOut2, err := rateUSDJPY2.Convert(usd10)
	if err != nil {
		t.Fatalf("Convert USD->JPY2: %v", err)
	}
	if jpyOut2.AmountMinor != 1544 {
		t.Fatalf("half-even odd tie got %d want 1544", jpyOut2.AmountMinor)
	}
}

func TestIDMonotonicAndValidation(t *testing.T) {
	ts := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	prev := domain.NewIDAt(ts)
	if _, err := domain.ParseID(prev.String()); err != nil {
		t.Fatalf("valid ULID rejected: %v", err)
	}
	for range 100 {
		next := domain.NewIDAt(ts)
		if next <= prev {
			t.Fatalf("ULID not strictly monotonic: %s <= %s", next, prev)
		}
		prev = next
	}

	for _, bad := range []string{"", "../etc/passwd", "01J?foo=bar", "01J0000000000000000000000I"} {
		if _, err := domain.ParseID(bad); err == nil {
			t.Fatalf("expected invalid ID error for %q", bad)
		}
	}
}

func TestDateAndSlugValidation(t *testing.T) {
	if _, err := domain.ParseDate("2026-12-31"); err != nil {
		t.Fatalf("valid date failed: %v", err)
	}
	for _, bad := range []string{"2026-02-30", "2026-12-31T00:00:00Z", "12/31/2026", ""} {
		if _, err := domain.ParseDate(bad); err == nil {
			t.Fatalf("expected invalid date error for %q", bad)
		}
	}
	if _, err := domain.ValidateSlug("example-studio"); err != nil {
		t.Fatalf("valid slug failed: %v", err)
	}
	for _, bad := range []string{"", "../evil", "Example Studio", "-leading", "a/b"} {
		if _, err := domain.ValidateSlug(bad); err == nil {
			t.Fatalf("expected invalid slug error for %q", bad)
		}
	}
}
