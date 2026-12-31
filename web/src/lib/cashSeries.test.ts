import { describe, expect, it } from 'vitest';
import { buildCashSeries, isCashAccount } from './cashSeries';
import { moneyFromMinor } from './money';

describe('isCashAccount', () => {
  it('matches server cash definition (bank and undeposited_funds assets only)', () => {
    expect(isCashAccount({ account_type: 'asset', sub_type: 'bank' })).toBe(true);
    expect(isCashAccount({ account_type: 'asset', sub_type: 'undeposited_funds' })).toBe(true);
    expect(isCashAccount({ account_type: 'asset', sub_type: 'accounts_receivable' })).toBe(false);
    expect(isCashAccount({ account_type: 'liability', sub_type: 'credit_card' })).toBe(false);
  });
});

describe('buildCashSeries', () => {
  it('carries opening balance across quiet days', () => {
    const pts = buildCashSeries(100_00, [], '2026-03-01', '2026-03-03');
    expect(pts).toEqual([
      { date: '2026-03-01', minor: 100_00 },
      { date: '2026-03-02', minor: 100_00 },
      { date: '2026-03-03', minor: 100_00 },
    ]);
  });

  it('aggregates multiple same-day debits and credits', () => {
    const pts = buildCashSeries(
      500_00,
      [
        { entry_date: '2026-03-02', direction: 'debit', functional: moneyFromMinor(120_00, 'USD') },
        { entry_date: '2026-03-02', direction: 'credit', functional: moneyFromMinor(45_00, 'USD') },
        { entry_date: '2026-03-02', direction: 'credit', functional: moneyFromMinor(25_00, 'USD') },
      ],
      '2026-03-01',
      '2026-03-03',
    );
    expect(pts).toEqual([
      { date: '2026-03-01', minor: 500_00 },
      { date: '2026-03-02', minor: 550_00 },
      { date: '2026-03-03', minor: 550_00 },
    ]);
  });

  it('handles credits and negative (overdrawn) cash cleanly across month boundaries', () => {
    const pts = buildCashSeries(
      50_00,
      [
        { entry_date: '2026-02-28', direction: 'credit', functional: moneyFromMinor(90_00, 'USD') },
        { entry_date: '2026-03-01', direction: 'debit', functional: moneyFromMinor(20_00, 'USD') },
      ],
      '2026-02-27',
      '2026-03-02',
    );
    expect(pts).toEqual([
      { date: '2026-02-27', minor: 50_00 },
      { date: '2026-02-28', minor: -40_00 },
      { date: '2026-03-01', minor: -20_00 },
      { date: '2026-03-02', minor: -20_00 },
    ]);
  });
});
