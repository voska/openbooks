import { Fragment, type ReactNode } from 'react';
import {
  currencySymbol,
  formatAmountStringUnsigned,
  isZeroDecimalCurrency,
  type MoneyDisplay,
} from '../lib/money';

export interface FigureProps {
  money?: MoneyDisplay | null;
  /** Functional currency of the entity — when money.currency differs, ISO code is shown. */
  functionalCurrency?: string;
  /** Show currency symbol (first row and totals only in tables). */
  showCurrency?: boolean;
  /**
   * Sign convention:
   * - 'signed': everyday pages — U+2212 minus on negatives (−$1,240.00), optional '+' on positive when showPlus is set
   * - 'statement': accounting/reports — negatives in hanging parentheses (1,234.56) + SR "negative", zero as en dash
   * - 'proof': zero rendered as 0.00 (never en dash), negatives in hanging parentheses
   * - 'unsigned': plain unsigned digits (journal debit/credit), zero as en dash
   * - 'mobile-queue': '+' prefix on inflows (>0), U+2212 minus on outflows (<0)
   */
  mode?: 'signed' | 'statement' | 'proof' | 'unsigned' | 'mobile-queue';
  /** In 'signed' mode, render '+' prefix on positive values (e.g. bank inflows and deltas). */
  showPlus?: boolean;
  /** On the 40px Home cash hero, render cents at 24px in --ink-2. */
  heroCents?: boolean;
  /** Render cents in --ink-2 at subtly reduced optical weight for KPI metrics. */
  mutedCents?: boolean;
  /** Render a blank placeholder (no fake numbers) while loading. */
  loading?: boolean;
  className?: string;
}

/**
 * Render formatted digits while wrapping commas and decimal points in proportional-nums
 * spans so tabular digits align without wide punctuation gaps.
 */
function renderFormattedDigits(
  text: string,
  centsStyle: 'none' | 'hero' | 'muted' = 'none',
): ReactNode {
  if (centsStyle !== 'none') {
    const dotIdx = text.indexOf('.');
    if (dotIdx !== -1) {
      const whole = text.slice(0, dotIdx);
      const frac = text.slice(dotIdx);
      return (
        <>
          {renderFormattedDigits(whole, 'none')}
          <span className={centsStyle === 'hero' ? 'fig-hero-cents' : 'fig-muted-cents'}>
            {renderFormattedDigits(frac, 'none')}
          </span>
        </>
      );
    }
  }
  const parts = text.split(/([,.])/);
  return parts.map((part, idx) =>
    part === ',' || part === '.' ? (
      <span key={idx} className="fig-sep">
        {part}
      </span>
    ) : (
      <Fragment key={idx}>{part}</Fragment>
    ),
  );
}

export function Figure({
  money,
  functionalCurrency,
  showCurrency = false,
  mode = 'statement',
  showPlus = false,
  heroCents = false,
  mutedCents = false,
  loading = false,
  className = '',
}: FigureProps) {
  const centsStyle = heroCents ? 'hero' : mutedCents ? 'muted' : 'none';
  if (loading || !money) {
    return (
      <span className={`fig ${className}`} aria-hidden="true">
        &nbsp;
      </span>
    );
  }

  const minor = money.amount_minor;
  const zeroDec = isZeroDecimalCurrency(money.currency);
  const foreign =
    Boolean(functionalCurrency) &&
    money.currency.toUpperCase() !== functionalCurrency!.toUpperCase();

  if (minor === 0) {
    if (mode === 'proof' || (mode === 'signed' && showCurrency)) {
      const sym = foreign
        ? `${money.currency.toUpperCase()} `
        : showCurrency
          ? currencySymbol(money.currency)
          : '';
      return (
        <span className={`fig ${className}`}>
          {sym}
          {zeroDec ? (
            <>
              0
              <span className="fig-pad" aria-hidden="true">
                <span className="fig-sep">.</span>00
              </span>
            </>
          ) : centsStyle !== 'none' ? (
            <>
              0
              <span className={centsStyle === 'hero' ? 'fig-hero-cents' : 'fig-muted-cents'}>
                <span className="fig-sep">.</span>00
              </span>
            </>
          ) : (
            <>
              0<span className="fig-sep">.</span>00
            </>
          )}
        </span>
      );
    }
    return (
      <span className={`fig muted ${className}`} aria-label="zero">
        &ndash;
      </span>
    );
  }

  const { negative, unsigned } = formatAmountStringUnsigned(money.amount);
  const prefix = foreign
    ? `${money.currency.toUpperCase()} `
    : showCurrency
      ? currencySymbol(money.currency)
      : '';

  const digits = (
    <>
      {renderFormattedDigits(unsigned, centsStyle)}
      {zeroDec && (
        <span className="fig-pad" aria-hidden="true">
          <span className="fig-sep">.</span>00
        </span>
      )}
    </>
  );

  if (mode === 'signed' || mode === 'mobile-queue') {
    const isNeg = negative || minor < 0;
    const sign = isNeg ? '\u2212' : showPlus || mode === 'mobile-queue' ? '+' : '';
    return (
      <span className={`fig ${className}`}>
        {isNeg && <span className="sr-only">negative </span>}
        {sign}
        {prefix}
        {digits}
      </span>
    );
  }

  if (mode === 'unsigned') {
    return (
      <span className={`fig ${className}`}>
        {prefix}
        {digits}
      </span>
    );
  }

  // Statement / Proof mode: negatives in parentheses with hanging close paren
  if (negative || minor < 0) {
    return (
      <span className={`fig fig-neg ${className}`}>
        <span className="sr-only">negative </span>({prefix}
        {digits}
        <span className="fig-paren-close">)</span>
      </span>
    );
  }

  return (
    <span className={`fig ${className}`}>
      {prefix}
      {digits}
    </span>
  );
}
