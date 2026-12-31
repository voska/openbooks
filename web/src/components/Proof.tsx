import { formatMinorUnsigned, type MoneyDisplay } from '../lib/money';
import { Figure } from './Figure';
import { IconTie } from './Icons';

export interface ProofRowProps {
  proven: boolean;
  loading?: boolean;
  label: string;
  labelColSpan?: number;
  amount?: MoneyDisplay | null;
  secondAmount?: MoneyDisplay | null;
  functionalCurrency?: string;
  showCurrency?: boolean;
  outByMinor?: number;
  currency?: string;
  failText?: string;
  leadingEmptyHideMobile?: boolean;
}

/**
 * Accounting proof row (Reports & Double-entry totals):
 * - Loading: static rule, blank value.
 * - Proven: single rule above, 3px double rule below, signature tie mark (=) + "Balanced".
 * - Failed: no double rule, --danger-wash cell, shortened tie mark + "Out by X.XX".
 */
export function ProofRow({
  proven,
  loading = false,
  label,
  labelColSpan = 1,
  amount,
  secondAmount,
  functionalCurrency,
  showCurrency = true,
  outByMinor,
  currency = 'USD',
  failText,
  leadingEmptyHideMobile = false,
}: ProofRowProps) {
  const failureMessage =
    failText ??
    (outByMinor !== undefined
      ? `Out by ${formatMinorUnsigned(Math.abs(outByMinor), currency)}`
      : 'Out of balance');

  return (
    <tr className={proven && !loading ? 'lt-proof' : 'lt-subtotal'}>
      {leadingEmptyHideMobile && <td className="hide-mobile" />}
      <td
        colSpan={leadingEmptyHideMobile ? Math.max(labelColSpan - 1, 1) : labelColSpan}
        style={{ fontWeight: 600 }}
      >
        <span>{label}</span>
        {!loading && proven && (
          <span className="proof-badge" style={{ marginLeft: '10px' }}>
            <IconTie size={14} tied />
            <span>Balanced</span>
          </span>
        )}
      </td>
      {secondAmount !== undefined ? (
        <>
          <td className="money">
            {loading ? (
              <Figure loading />
            ) : (
              <Figure
                money={amount}
                functionalCurrency={functionalCurrency}
                showCurrency={showCurrency}
                mode="proof"
              />
            )}
          </td>
          <td className={`money ${!loading && !proven ? 'lt-cell-fail' : ''}`}>
            {loading ? (
              <Figure loading />
            ) : proven ? (
              <Figure
                money={secondAmount}
                functionalCurrency={functionalCurrency}
                showCurrency={showCurrency}
                mode="proof"
              />
            ) : (
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: '5px' }}>
                <IconTie size={14} tied={false} />
                <span>{failureMessage}</span>
              </span>
            )}
          </td>
        </>
      ) : (
        <td className={`money ${!loading && !proven ? 'lt-cell-fail' : ''}`}>
          {loading ? (
            <Figure loading />
          ) : proven ? (
            <Figure
              money={amount}
              functionalCurrency={functionalCurrency}
              showCurrency={showCurrency}
              mode="proof"
            />
          ) : (
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: '5px' }}>
              <IconTie size={14} tied={false} />
              <span>{failureMessage}</span>
            </span>
          )}
        </td>
      )}
    </tr>
  );
}

export interface ProofInlineProps {
  proven: boolean;
  loading?: boolean;
  label: string;
  outByMinor?: number;
  currency?: string;
  failText?: string;
}

export function ProofInline({
  proven,
  loading = false,
  label,
  outByMinor,
  currency = 'USD',
  failText,
}: ProofInlineProps) {
  if (loading) {
    return <span className="proof-badge-muted">&nbsp;</span>;
  }
  if (proven) {
    return (
      <span className="proof-badge num">
        <IconTie size={14} tied />
        <span>{label}</span>
      </span>
    );
  }
  const msg =
    failText ??
    (outByMinor !== undefined
      ? `Out by ${formatMinorUnsigned(Math.abs(outByMinor), currency)}`
      : 'Out of balance');
  return (
    <span className="proof-badge proof-badge-fail num">
      <IconTie size={14} tied={false} />
      <span>{msg}</span>
    </span>
  );
}
