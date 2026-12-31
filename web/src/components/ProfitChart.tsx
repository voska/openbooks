import { useEffect, useMemo, useRef, useState } from 'react';
import {
  currencyDecimals,
  currencySymbol,
  formatInlineMoney,
  moneyFromMinor,
} from '../lib/money';
import type { MonthlyProfitBucket } from '../lib/types';

export interface ProfitChartProps {
  months: MonthlyProfitBucket[];
  currency: string;
  hoveredMonth: string | null;
  onHover: (bucket: MonthlyProfitBucket | null) => void;
  onSelect: (bucket: MonthlyProfitBucket) => void;
}

const MONTH_SHORT = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const MONTH_LETTER = ['J', 'F', 'M', 'A', 'M', 'J', 'J', 'A', 'S', 'O', 'N', 'D'];
const NICE_MULTIPLIERS = [1, 1.5, 2, 2.5, 3, 4, 5, 7.5, 10];

function monthLabel(ym: string, compact: boolean): string {
  const m = parseInt(ym.slice(5, 7), 10);
  if (Number.isNaN(m) || m < 1 || m > 12) return ym;
  return compact ? MONTH_LETTER[m - 1]! : MONTH_SHORT[m - 1]!;
}

/**
 * Pick tight, clean round Y-axis ticks (supporting negative months / net refunds)
 * so the tallest bar uses the full chart height cleanly.
 */
function computeSignedNiceScale(
  posMaxMinor: number,
  negMinMinor: number,
  unitScale: number,
): { min: number; max: number; ticks: number[] } {
  const minCeiling = 100 * unitScale; // 100 major units minimum when all zero
  const posRaw = Math.max(posMaxMinor, 0);
  const negRaw = Math.abs(Math.min(negMinMinor, 0));
  const totalSpan = Math.max(posRaw + negRaw, minCeiling);

  // Target 3 intervals across the dominant span
  const roughStep = totalSpan / 3;
  const pow10 = Math.pow(10, Math.floor(Math.log10(Math.max(roughStep, 1))));
  const norm = roughStep / pow10;
  let niceNorm = 10;
  for (const mult of NICE_MULTIPLIERS) {
    if (norm <= mult + 1e-9) {
      niceNorm = mult;
      break;
    }
  }
  const step = Math.max(1, Math.round(niceNorm * pow10));

  const posSteps = posRaw > 0 ? Math.ceil(posRaw / step) : negRaw > 0 ? 1 : 3;
  const negSteps = negRaw > 0 ? Math.ceil(negRaw / step) : 0;

  const max = posSteps * step;
  const min = -negSteps * step;
  const ticks: number[] = [];
  for (let i = -negSteps; i <= posSteps; i++) {
    ticks.push(i * step);
  }
  return { min, max, ticks };
}

function formatAxisTick(minor: number, currency: string, unitScale: number): string {
  const sym = currencySymbol(currency);
  if (minor === 0) return `${sym}0`;
  const neg = minor < 0;
  const major = Math.abs(minor) / unitScale;
  const prefix = neg ? `\u2212${sym}` : sym;
  if (major >= 1_000_000) {
    const val = major / 1_000_000;
    return `${prefix}${Number.isInteger(val) ? val : val.toFixed(1)}M`;
  }
  if (major >= 1_000) {
    const val = major / 1_000;
    return `${prefix}${Number.isInteger(val) ? val : val.toFixed(1)}K`;
  }
  return `${prefix}${Math.round(major)}`;
}

/**
 * First-principles monthly Revenue vs. Expenses paired bar chart:
 * - Zero baseline, 3–4 faint hairline gridlines, tight nice Y ticks using currencyDecimals
 * - Supports negative months (net refunds / expense credits) drawn cleanly below zero
 * - Slim paired bars (up to 12px wide, 2px corners): Revenue in teal, Expenses in neutral slate
 * - OpenBooks trust encoding: closed months draw solid; open months draw lighter fill + outline
 *   and share one "Open" marker under their month labels (no template legend footer)
 * - Touch: first tap selects/previews the month; second tap opens that month's P&L
 * - Accessible: role="group" with keyboard-focusable month buttons & accent focus ring
 */
export function ProfitChart({
  months,
  currency,
  hoveredMonth,
  onHover,
  onSelect,
}: ProfitChartProps) {
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const lastPointerTypeRef = useRef<string>('mouse');
  const [width, setWidth] = useState(640);

  useEffect(() => {
    const el = wrapRef.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver((entries) => {
      const rect = entries[0]?.contentRect;
      if (rect && rect.width > 0) setWidth(Math.round(rect.width));
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const decimals = currencyDecimals(currency);
  const unitScale = Math.pow(10, decimals);

  const compact = width < 520;
  // Closing locks every month through a date, so the open months are the ones after the last closed one.
  const openFrom = months.map((m) => m.closed).lastIndexOf(true) + 1;
  const hasOpen = openFrom < months.length;
  const padBottom = hasOpen ? 38 : 26;
  const chartHeight = (compact ? 186 : 216) + (compact && hasOpen ? 8 : 0);
  const padLeft = compact ? 44 : 50;
  const padRight = 14;
  const padTop = 10;
  const plotW = Math.max(120, width - padLeft - padRight);
  const plotH = Math.max(80, chartHeight - padTop - padBottom);

  const scale = useMemo(() => {
    let posMax = 0;
    let negMin = 0;
    for (const m of months) {
      if (m.revenue.amount_minor > posMax) posMax = m.revenue.amount_minor;
      if (m.expenses.amount_minor > posMax) posMax = m.expenses.amount_minor;
      if (m.revenue.amount_minor < negMin) negMin = m.revenue.amount_minor;
      if (m.expenses.amount_minor < negMin) negMin = m.expenses.amount_minor;
    }
    return computeSignedNiceScale(posMax, negMin, unitScale);
  }, [months, unitScale]);

  const count = Math.max(months.length, 1);
  const slotW = plotW / count;
  const barGap = compact ? 2 : 3;
  const barW = Math.max(4, Math.min(12, Math.floor((slotW - barGap - 10) / 2)));
  const pairW = barW * 2 + barGap;
  const range = Math.max(scale.max - scale.min, 1);

  const yFor = (minor: number) => padTop + ((scale.max - minor) / range) * plotH;
  const zeroY = yFor(0);

  const ariaLabel = useMemo(() => {
    if (months.length === 0) return 'Monthly revenue and expenses';
    const first = months[0]!;
    const last = months[months.length - 1]!;
    const totRev = months.reduce((s, m) => s + m.revenue.amount_minor, 0);
    const totExp = months.reduce((s, m) => s + m.expenses.amount_minor, 0);
    return `Monthly revenue and expenses from ${first.month} to ${last.month}. Total revenue ${formatInlineMoney(moneyFromMinor(totRev, currency), currency)}, total expenses ${formatInlineMoney(moneyFromMinor(totExp, currency), currency)}.`;
  }, [months, currency]);

  const handleMonthActivate = (m: MonthlyProfitBucket) => {
    const isTouch =
      lastPointerTypeRef.current === 'touch' ||
      (typeof window !== 'undefined' &&
        window.matchMedia &&
        window.matchMedia('(pointer: coarse)').matches &&
        lastPointerTypeRef.current !== 'mouse');
    if (isTouch && hoveredMonth !== m.month) {
      onHover(m);
      return;
    }
    onSelect(m);
  };

  return (
    <div
      ref={wrapRef}
      className="profit-chart-wrap"
      onPointerDown={(e) => {
        lastPointerTypeRef.current = e.pointerType || 'mouse';
      }}
      onMouseLeave={() => onHover(null)}
    >
      <svg
        role="group"
        aria-label={ariaLabel}
        width="100%"
        height={chartHeight}
        viewBox={`0 0 ${width} ${chartHeight}`}
        className="profit-chart-svg"
      >
        {/* Faint horizontal gridlines + Y-axis labels */}
        {scale.ticks.map((tick) => {
          const y = yFor(tick);
          const isZero = tick === 0;
          return (
            <g key={tick} aria-hidden="true">
              <line
                x1={padLeft}
                y1={y}
                x2={padLeft + plotW}
                y2={y}
                stroke={isZero ? 'var(--border-strong)' : 'var(--border)'}
                strokeWidth={1}
                strokeDasharray={isZero ? undefined : '2 3'}
              />
              <text
                x={padLeft - 8}
                y={y + 3.5}
                textAnchor="end"
                className="profit-axis-label"
              >
                {formatAxisTick(tick, currency, unitScale)}
              </text>
            </g>
          );
        })}

        {/* Month columns + slim paired bars */}
        {months.map((m, idx) => {
          const slotX = padLeft + idx * slotW;
          const centerX = slotX + slotW / 2;
          const revX = centerX - pairW / 2;
          const expX = revX + barW + barGap;

          const revVal = m.revenue.amount_minor;
          const expVal = m.expenses.amount_minor;

          const revY = revVal >= 0 ? yFor(revVal) : zeroY;
          const revH = revVal !== 0 ? Math.max(2, Math.abs(yFor(revVal) - zeroY)) : 0;

          const expY = expVal >= 0 ? yFor(expVal) : zeroY;
          const expH = expVal !== 0 ? Math.max(2, Math.abs(yFor(expVal) - zeroY)) : 0;

          const isHovered = hoveredMonth === m.month;
          const shortName = monthLabel(m.month, compact);

          return (
            <g
              key={m.month}
              className="profit-month-group"
              tabIndex={0}
              role="button"
              aria-label={`${monthLabel(m.month, false)} ${m.month.slice(0, 4)}${m.closed ? '' : ' (open period)'}: Revenue ${formatInlineMoney(m.revenue, currency)}, Expenses ${formatInlineMoney(m.expenses, currency)}`}
              onMouseEnter={() => {
                if (lastPointerTypeRef.current !== 'touch') onHover(m);
              }}
              onFocus={(e) => {
                if (e.currentTarget.matches(':focus-visible')) onHover(m);
              }}
              onBlur={() => onHover(null)}
              onClick={() => handleMonthActivate(m)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault();
                  onSelect(m);
                }
              }}
            >
              {/* Hover highlight band */}
              <rect
                x={slotX + 2}
                y={padTop}
                width={Math.max(4, slotW - 4)}
                height={plotH}
                rx={4}
                fill={isHovered ? 'var(--hover)' : 'transparent'}
              />

              {/* Revenue bar (upward if >=0, downward below zero if net refunds) */}
              {revH > 0 && (
                <rect
                  x={revX}
                  y={revY}
                  width={barW}
                  height={revH}
                  rx={2}
                  className={m.closed ? 'profit-bar-rev-closed' : 'profit-bar-rev-open'}
                />
              )}

              {/* Expenses bar */}
              {expH > 0 && (
                <rect
                  x={expX}
                  y={expY}
                  width={barW}
                  height={expH}
                  rx={2}
                  className={m.closed ? 'profit-bar-exp-closed' : 'profit-bar-exp-open'}
                />
              )}

              {/* Month X-axis label */}
              <text
                x={centerX}
                y={padTop + plotH + 17}
                textAnchor="middle"
                className={`profit-axis-label ${isHovered ? 'profit-axis-label-active' : ''}`}
              >
                {shortName}
              </text>
            </g>
          );
        })}

        {/* One marker spanning the open months; each month's own status is in its accessible name */}
        {hasOpen && (
          <g aria-hidden="true">
            <line
              x1={padLeft + openFrom * slotW + 2}
              x2={padLeft + plotW - 2}
              y1={padTop + plotH + 23}
              y2={padTop + plotH + 23}
              stroke="var(--accent)"
              className="profit-open-span"
            />
            <text
              x={padLeft + ((openFrom + months.length) / 2) * slotW}
              y={padTop + plotH + 35}
              textAnchor="middle"
              className="profit-axis-open-sub"
            >
              Open
            </text>
          </g>
        )}
      </svg>
    </div>
  );
}
