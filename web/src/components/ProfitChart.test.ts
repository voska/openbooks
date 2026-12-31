import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { moneyFromMinor } from '../lib/money';
import type { MonthlyProfitBucket } from '../lib/types';
import { ProfitChart } from './ProfitChart';

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** Twelve months of 2026, the first `closedCount` of them closed. */
function year(closedCount: number): MonthlyProfitBucket[] {
  return MONTHS.map((_, i) => {
    const month = `2026-${String(i + 1).padStart(2, '0')}`;
    return {
      month,
      from_date: `${month}-01`,
      to_date: `${month}-28`,
      revenue: moneyFromMinor(900_00, 'USD'),
      expenses: moneyFromMinor(400_00, 'USD'),
      net_income: moneyFromMinor(500_00, 'USD'),
      closed: i < closedCount,
    };
  });
}

/** Renders at the chart's initial 640px width: the plot starts at x=50 and each of 12 slots is 48 wide. */
function render(months: MonthlyProfitBucket[]) {
  const html = renderToStaticMarkup(
    createElement(ProfitChart, { months, currency: 'USD', hoveredMonth: null, onHover: () => {}, onSelect: () => {} }),
  );
  const texts = [...html.matchAll(/<text[^>]*>([^<]*)<\/text>/g)].map((m) => m[1]!);
  const span = html.match(/<line[^>]*class="profit-open-span"[^>]*>/)?.[0];
  const x = (name: string) => Number(span?.match(new RegExp(`${name}="([^"]+)"`))?.[1]);
  return {
    monthLabels: texts.filter((t) => MONTHS.some((m) => t.startsWith(m))),
    openLabels: texts.filter((t) => /open/i.test(t)),
    openSpan: span ? [x('x1'), x('x2')] : null,
    names: [...html.matchAll(/role="button" aria-label="([^":]*)/g)].map((m) => m[1]!),
  };
}

describe('ProfitChart open months', () => {
  it.each([
    { state: 'all open', closed: 0, openSpan: [52, 624] },
    { state: 'closed through September', closed: 9, openSpan: [484, 624] },
    { state: 'only December open', closed: 11, openSpan: [580, 624] },
  ])('marks the open months once: $state', ({ closed, openSpan }) => {
    const chart = render(year(closed));
    expect(chart.monthLabels).toEqual(MONTHS);
    expect(chart.openLabels).toEqual(['Open']);
    expect(chart.openSpan).toEqual(openSpan);
    expect(chart.names).toEqual(MONTHS.map((m, i) => `${m} 2026${i < closed ? '' : ' (open period)'}`));
  });

  it.each([
    { state: 'all closed', months: year(12), labels: MONTHS },
    { state: 'no months', months: [], labels: [] },
  ])('shows no open marker: $state', ({ months, labels }) => {
    const chart = render(months);
    expect(chart.monthLabels).toEqual(labels);
    expect(chart.openLabels).toEqual([]);
    expect(chart.openSpan).toBeNull();
  });
});
