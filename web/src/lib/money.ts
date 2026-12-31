// Exact integer-only money formatting and parsing.
// Never uses parseFloat or floating-point arithmetic on money amounts.

export interface MoneyDisplay {
  amount_minor: number;
  currency: string;
  amount: string;
}

const ZERO_DECIMAL_CURRENCIES = new Set([
  'BIF',
  'CLP',
  'DJF',
  'GNF',
  'ISK',
  'JPY',
  'KMF',
  'KRW',
  'PYG',
  'RWF',
  'UGX',
  'VND',
  'VUV',
  'XAF',
  'XOF',
  'XPF',
]);

const THREE_DECIMAL_CURRENCIES = new Set(['BHD', 'IQD', 'JOD', 'KWD', 'LYD', 'OMR', 'TND']);

const CURRENCY_SYMBOLS: Record<string, string> = {
  USD: '$',
  EUR: '€',
  GBP: '£',
  JPY: '¥',
  CNY: '¥',
  CAD: 'CA$',
  AUD: 'A$',
  BRL: 'R$',
  CHF: 'CHF ',
  MXN: 'MX$',
  INR: '₹',
  KRW: '₩',
};

export function currencyDecimals(currency: string): number {
  const code = currency.toUpperCase();
  if (ZERO_DECIMAL_CURRENCIES.has(code)) return 0;
  if (THREE_DECIMAL_CURRENCIES.has(code)) return 3;
  return 2;
}

export function currencySymbol(currency: string): string {
  const code = currency.toUpperCase();
  return CURRENCY_SYMBOLS[code] ?? `${code} `;
}

export function isZeroDecimalCurrency(currency: string): boolean {
  return currencyDecimals(currency) === 0;
}

/** Add ASCII comma grouping to an unsigned integer string. */
export function addThousandsSeparators(intPart: string): string {
  const digits = intPart.replace(/^0+(?=\d)/, '') || '0';
  let out = '';
  for (let i = 0; i < digits.length; i++) {
    if (i > 0 && (digits.length - i) % 3 === 0) {
      out += ',';
    }
    out += digits[i];
  }
  return out;
}

/** Format an integer minor-unit amount as an unsigned decimal string with commas (no sign). */
export function formatMinorUnsigned(absMinor: number, currency: string): string {
  const dec = currencyDecimals(currency);
  const abs = Math.abs(Math.trunc(absMinor));
  const raw = String(abs);
  if (dec === 0) {
    return addThousandsSeparators(raw);
  }
  const padded = raw.padStart(dec + 1, '0');
  const intPart = padded.slice(0, padded.length - dec);
  const fracPart = padded.slice(padded.length - dec);
  return `${addThousandsSeparators(intPart)}.${fracPart}`;
}

/**
 * Format an API `amount` string (e.g. "-12345.67" or "12345") with thousands separators,
 * preserving the API's exact digits without ever touching parseFloat.
 */
export function formatAmountStringUnsigned(amountStr: string): { negative: boolean; unsigned: string } {
  const trimmed = amountStr.trim();
  const negative = trimmed.startsWith('-');
  const body = negative || trimmed.startsWith('+') ? trimmed.slice(1) : trimmed;
  const dotIdx = body.indexOf('.');
  if (dotIdx === -1) {
    return { negative, unsigned: addThousandsSeparators(body || '0') };
  }
  const intPart = body.slice(0, dotIdx);
  const fracPart = body.slice(dotIdx + 1);
  return {
    negative,
    unsigned: `${addThousandsSeparators(intPart || '0')}.${fracPart}`,
  };
}

/** Format integer count with thousands separators (e.g., 1114 -> "1,114"). */
export function formatCount(n: number): string {
  const neg = n < 0;
  const grouped = addThousandsSeparators(String(Math.abs(Math.trunc(n))));
  return neg ? `-${grouped}` : grouped;
}

/** Build a MoneyDisplay strictly from integer minor units (no floats). */
export function moneyFromMinor(minor: number, currency: string): MoneyDisplay {
  const dec = currencyDecimals(currency);
  const neg = minor < 0;
  const abs = Math.abs(Math.trunc(minor));
  let plain: string;
  if (dec === 0) {
    plain = String(abs);
  } else {
    const padded = String(abs).padStart(dec + 1, '0');
    plain = `${padded.slice(0, padded.length - dec)}.${padded.slice(padded.length - dec)}`;
  }
  return {
    amount_minor: Math.trunc(minor),
    currency: currency.toUpperCase(),
    amount: neg && abs !== 0 ? `-${plain}` : plain,
  };
}

/** Format a compact label amount like "$4,210.11" or "EUR 120.00" using integer minor units only. */
export function formatInlineMoney(money: MoneyDisplay, functionalCurrency?: string): string {
  const { negative, unsigned } = formatAmountStringUnsigned(money.amount);
  const foreign =
    functionalCurrency && money.currency.toUpperCase() !== functionalCurrency.toUpperCase();
  const prefix = foreign ? `${money.currency.toUpperCase()} ` : currencySymbol(money.currency);
  return negative ? `(${prefix}${unsigned})` : `${prefix}${unsigned}`;
}

/** Escape regex metacharacters so counterparty names become literal regex patterns in rules. */
export function escapeRegExp(literal: string): string {
  return literal.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/**
 * Parse a decimal amount string (e.g. "2750.00", "1500" for JPY, "12.345" for KWD)
 * into integer minor units using pure string/integer arithmetic (zero floats).
 */
export function parseDecimalToMinor(raw: string | undefined | null, currency: string): number {
  if (!raw) return 0;
  const cleaned = raw.trim().replace(/,/g, '');
  if (!cleaned) return 0;
  const neg = cleaned.startsWith('-');
  const body = neg || cleaned.startsWith('+') ? cleaned.slice(1) : cleaned;
  const [intRaw = '0', fracRaw = ''] = body.split('.');
  const dec = currencyDecimals(currency);
  const intDigits = intRaw.replace(/\D/g, '') || '0';
  const fracDigits = fracRaw.replace(/\D/g, '').padEnd(dec, '0').slice(0, dec);
  const combined = parseInt(`${intDigits}${fracDigits}`, 10);
  if (!Number.isFinite(combined)) return 0;
  return neg ? -combined : combined;
}

/** Format a partial or full bulk-post batch failure returned by POST /staged-transactions/bulk-post. */
export function formatBulkPostFailure(res: {
  posted_count: number;
  failed_count: number;
  results: Array<{ staged_id: string; posted: boolean; error?: string; hint?: string }>;
}): string | null {
  if (res.failed_count <= 0) return null;
  const total = res.posted_count + res.failed_count;
  const details = res.results
    .filter((r) => !r.posted)
    .map((r) => [r.error || 'Failed', r.hint].filter(Boolean).join(' — '))
    .join('; ');
  return `${formatCount(res.posted_count)} of ${formatCount(total)} posted. ${formatCount(res.failed_count)} failed: ${details}`;
}
