import { addOneDayISO } from './dates';
import type { Account, GeneralLedgerRow } from './types';

export interface CashPoint {
  date: string;
  minor: number;
}

/**
 * Matches server cash definition in internal/ledger/financial_reports.go:467:
 * asset accounts with sub_type 'bank' or 'undeposited_funds'.
 */
export function isCashAccount(account: Pick<Account, 'account_type' | 'sub_type'>): boolean {
  return (
    account.account_type === 'asset' &&
    (account.sub_type === 'bank' || account.sub_type === 'undeposited_funds')
  );
}

/**
 * Build daily closing cash balances in exact integer minor units across [from, to].
 * Assets are debit-normal: debits add to cash, credits subtract from cash.
 */
export function buildCashSeries(
  openingMinor: number,
  rows: ReadonlyArray<Pick<GeneralLedgerRow, 'entry_date' | 'direction' | 'functional'>>,
  from: string,
  to: string,
): CashPoint[] {
  if (!from || !to || from > to) return [];

  const delta = new Map<string, number>();
  for (const r of rows) {
    const m = r.functional.amount_minor;
    const signed = r.direction === 'debit' ? m : -m;
    delta.set(r.entry_date, (delta.get(r.entry_date) ?? 0) + signed);
  }

  const out: CashPoint[] = [];
  let balance = Math.trunc(openingMinor);
  for (let d = from; d <= to; d = addOneDayISO(d)) {
    balance += delta.get(d) ?? 0;
    out.push({ date: d, minor: balance });
  }
  return out;
}
