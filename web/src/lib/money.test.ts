import { describe, expect, it } from 'vitest';
import {
  escapeRegExp,
  formatAmountStringUnsigned,
  formatBulkPostFailure,
  formatCount,
  formatInlineMoney,
  formatMinorUnsigned,
  isZeroDecimalCurrency,
  moneyFromMinor,
  parseDecimalToMinor,
} from './money';

describe('money formatting (zero parseFloat)', () => {
  it('formats API decimal strings with thousands separators', () => {
    expect(formatAmountStringUnsigned('18300.00')).toEqual({
      negative: false,
      unsigned: '18,300.00',
    });
    expect(formatAmountStringUnsigned('-4210.11')).toEqual({
      negative: true,
      unsigned: '4,210.11',
    });
    expect(formatAmountStringUnsigned('0.00')).toEqual({
      negative: false,
      unsigned: '0.00',
    });
  });

  it('handles 0-decimal and 3-decimal currencies accurately', () => {
    expect(isZeroDecimalCurrency('JPY')).toBe(true);
    expect(isZeroDecimalCurrency('XAF')).toBe(true);
    expect(isZeroDecimalCurrency('XOF')).toBe(true);
    expect(isZeroDecimalCurrency('USD')).toBe(false);
    expect(formatMinorUnsigned(150000, 'JPY')).toBe('150,000');
    expect(formatMinorUnsigned(123456, 'KWD')).toBe('123.456');
    expect(formatMinorUnsigned(1, 'USD')).toBe('0.01');
  });

  it('constructs MoneyDisplay from integer minor units', () => {
    expect(moneyFromMinor(-105, 'USD')).toEqual({
      amount_minor: -105,
      currency: 'USD',
      amount: '-1.05',
    });
    expect(moneyFromMinor(0, 'USD')).toEqual({
      amount_minor: 0,
      currency: 'USD',
      amount: '0.00',
    });
  });

  it('formats inline money with ISO code when foreign', () => {
    const usd = moneyFromMinor(421011, 'USD');
    expect(formatInlineMoney(usd, 'USD')).toBe('$4,210.11');
    const brl = moneyFromMinor(50000, 'BRL');
    expect(formatInlineMoney(brl, 'USD')).toBe('BRL 500.00');
  });

  it('formats counts and escapes counterparty regexes', () => {
    expect(formatCount(1114)).toBe('1,114');
    expect(formatCount(41785)).toBe('41,785');
    expect(escapeRegExp('AWS (EMEA) + Co. [US]')).toBe('AWS \\(EMEA\\) \\+ Co\\. \\[US\\]');
  });

  it('parses decimal strings into exact integer minor units without floats', () => {
    expect(parseDecimalToMinor('2,750.00', 'USD')).toBe(275000);
    expect(parseDecimalToMinor('19.99', 'USD')).toBe(1999);
    expect(parseDecimalToMinor('-0.05', 'USD')).toBe(-5);
    expect(parseDecimalToMinor('150000', 'JPY')).toBe(150000);
    expect(parseDecimalToMinor('12.345', 'KWD')).toBe(12345);
  });

  it('surfaces partial bulk-post failures with error and hint details', () => {
    expect(
      formatBulkPostFailure({
        posted_count: 5,
        failed_count: 0,
        results: [{ staged_id: '1', posted: true }],
      }),
    ).toBeNull();

    expect(
      formatBulkPostFailure({
        posted_count: 3,
        failed_count: 2,
        results: [
          { staged_id: '1', posted: true },
          { staged_id: '2', posted: false, error: 'period locked', hint: 'reopen Nov 2026' },
          { staged_id: '3', posted: false, error: 'duplicate entry' },
        ],
      }),
    ).toBe('3 of 5 posted. 2 failed: period locked — reopen Nov 2026; duplicate entry');
  });
});
