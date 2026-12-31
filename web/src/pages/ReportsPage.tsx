import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { Figure } from '../components/Figure';
import {
  IconAging,
  IconBalanceSheet,
  IconCashFlow,
  IconPackage,
  IconPnL,
  IconTax1099,
  IconTie,
  IconTrialBalance,
} from '../components/Icons';
import { ProofRow } from '../components/Proof';
import { Segmented } from '../components/Segmented';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import {
  fiscalYearStartISO,
  formatDateCompact,
  formatDateLong,
  reportPeriodPresetRange,
  todayISO,
  type ReportPeriodPreset,
} from '../lib/dates';
import { formatCount, formatMinorUnsigned, moneyFromMinor, type MoneyDisplay } from '../lib/money';
import type {
  Account,
  AgingReport,
  BalanceSheetReport,
  CashFlowReport,
  ConsolidatedTrialBalanceReport,
  ProfitAndLossReport,
  Report1099,
  SanityCheckReport,
  TrialBalanceReport,
} from '../lib/types';

type ReportTab =
  | 'pnl'
  | 'balance-sheet'
  | 'trial-balance'
  | 'cash-flow'
  | 'ar-aging'
  | 'ap-aging'
  | '1099'
  | 'cpa-packet';

const REPORT_TABS: Array<{ value: ReportTab; label: string; icon: ReactNode }> = [
  { value: 'pnl', label: 'Profit & Loss', icon: <IconPnL size={16} /> },
  { value: 'balance-sheet', label: 'Balance Sheet', icon: <IconBalanceSheet size={16} /> },
  { value: 'trial-balance', label: 'Trial Balance', icon: <IconTrialBalance size={16} /> },
  { value: 'cash-flow', label: 'Cash Flow', icon: <IconCashFlow size={16} /> },
  { value: 'ar-aging', label: 'AR Aging', icon: <IconAging size={16} /> },
  { value: 'ap-aging', label: 'AP Aging', icon: <IconAging size={16} /> },
  { value: '1099', label: '1099 Summary', icon: <IconTax1099 size={16} /> },
  { value: 'cpa-packet', label: 'CPA Packet', icon: <IconPackage size={16} /> },
];

const PERIOD_PRESETS: Array<{ id: ReportPeriodPreset; label: string }> = [
  { id: 'mtd', label: 'MTD' },
  { id: 'qtd', label: 'QTD' },
  { id: 'ytd', label: 'YTD' },
  { id: 'last-month', label: 'Last mo' },
  { id: 'last-year', label: 'Last yr' },
];

function isCreditNormal(aType: Account['account_type']): boolean {
  return aType === 'liability' || aType === 'equity' || aType === 'revenue';
}

function toDebitSigned(m: MoneyDisplay, aType: Account['account_type']): MoneyDisplay {
  if (!isCreditNormal(aType) || m.amount_minor === 0) return m;
  return moneyFromMinor(-m.amount_minor, m.currency);
}

function formatSanityName(raw: string): string {
  const map: Record<string, string> = {
    trial_balance_balanced: 'Trial balance',
    audit_hash_chain: 'Audit hash chain',
    unmatched_staged_transactions: 'Unreviewed transactions',
    missing_w9_vendors: '1099 vendor W-9s',
    unreconciled_accounts: 'Bank reconciliations',
    period_locked: 'Month-end close',
    tax_line_mapping: 'IRS tax line mapping',
  };
  return map[raw] ?? raw.replace(/_/g, ' ');
}

function formatSanityDetail(detail: string, currency: string): string {
  const sym = currency === 'USD' ? '$' : `${currency} `;
  const out = detail.replace(
    /\b(debits|credits|diff|difference|total)=(\d+\.\d{2})\b/gi,
    (_m, label: string, num: string) => {
      const [intPart = '0', decPart = '00'] = num.split('.');
      return `${label.toLowerCase()} ${sym}${intPart.replace(/\B(?=(\d{3})+(?!\d))/g, ',')}.${decPart}`;
    },
  );
  return out ? out.charAt(0).toUpperCase() + out.slice(1) : out;
}

export function ReportsPage() {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const { entities, can } = useApp();

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const fyStartMonth = currentEntity?.fiscal_year_start_month ?? 1;
  const hasSubsidiaries = useMemo(
    () => Boolean(currentEntity && entities.some((e) => e.parent_entity_id === currentEntity.id)),
    [currentEntity, entities],
  );
  const canExportCPA = can('export:cpa');

  const today = useMemo(() => todayISO(), []);
  const defaultFrom = useMemo(() => fiscalYearStartISO(fyStartMonth, today), [fyStartMonth, today]);
  const currentYear = parseInt(today.slice(0, 4), 10);

  const rawTab = searchParams.get('tab');
  const tab: ReportTab = REPORT_TABS.some((t) => t.value === rawTab)
    ? (rawTab as ReportTab)
    : 'pnl';
  const fromDate = searchParams.get('from') || defaultFrom;
  const toDate = searchParams.get('to') || today;
  const asOfDate = searchParams.get('as_of') || today;
  const basis: 'cash' | 'accrual' =
    searchParams.get('basis') === 'cash'
      ? 'cash'
      : searchParams.get('basis') === 'accrual'
        ? 'accrual'
        : (currentEntity?.default_basis ?? 'accrual');
  const taxYear = parseInt(searchParams.get('year') || String(currentYear), 10) || currentYear;
  const excludeAdjusting = searchParams.get('exclude_adjusting') === '1';
  const consolidatedMode = searchParams.get('scope') === 'consolidated' && hasSubsidiaries;

  const setParams = (patch: Record<string, string | null>) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        for (const [k, v] of Object.entries(patch)) {
          if (v === null || v === '') next.delete(k);
          else next.set(k, v);
        }
        return next;
      },
      { replace: true },
    );
  };

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [pnl, setPnl] = useState<ProfitAndLossReport | null>(null);
  const [bs, setBs] = useState<BalanceSheetReport | null>(null);
  const [tb, setTb] = useState<TrialBalanceReport | null>(null);
  const [ctb, setCtb] = useState<ConsolidatedTrialBalanceReport | null>(null);
  const [cf, setCf] = useState<CashFlowReport | null>(null);
  const [aging, setAging] = useState<AgingReport | null>(null);
  const [r1099, setR1099] = useState<Report1099 | null>(null);
  const [sanity, setSanity] = useState<SanityCheckReport | null>(null);
  const [downloading, setDownloading] = useState(false);

  const handleDownloadPacket = useCallback(
    async (override: boolean) => {
      setDownloading(true);
      setError(null);
      try {
        const { blob, filename } = await api.downloadCPAPacket(entitySlug, taxYear, basis, override);
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = filename;
        document.body.appendChild(a);
        a.click();
        a.remove();
        URL.revokeObjectURL(url);
      } catch (err) {
        setError(err instanceof ApiError ? err.detail : 'Failed to download CPA packet');
      } finally {
        setDownloading(false);
      }
    },
    [entitySlug, taxYear, basis],
  );

  // §4 Header primary action: Print, or Download packet on CPA Packet
  const headerBtn = useMemo(() => {
    if (tab === 'cpa-packet') {
      if (!canExportCPA || !sanity) return null;
      return (
        <button
          type="button"
          className={sanity.ready ? 'btn btn-primary' : 'btn'}
          disabled={downloading}
          onClick={() => void handleDownloadPacket(!sanity.ready)}
        >
          {downloading
            ? 'Preparing ZIP…'
            : sanity.ready
              ? 'Download packet'
              : 'Download anyway'}
        </button>
      );
    }
    return (
      <button type="button" className="btn" onClick={() => window.print()}>
        Print
      </button>
    );
  }, [tab, canExportCPA, sanity, downloading, handleDownloadPacket]);
  usePageHeader(headerBtn);

  useEffect(() => {
    if (!entitySlug) return;
    let cancelled = false;
    setLoading(true);
    setError(null);

    const run = async () => {
      try {
        if (tab === 'pnl') {
          const r = await api.profitAndLoss(entitySlug, {
            from: fromDate,
            to: toDate,
            basis,
            exclude_adjusting: excludeAdjusting,
          });
          if (!cancelled) setPnl(r);
        } else if (tab === 'balance-sheet') {
          const r = await api.balanceSheet(entitySlug, asOfDate);
          if (!cancelled) setBs(r);
        } else if (tab === 'trial-balance') {
          if (consolidatedMode) {
            const r = await api.consolidatedTrialBalance(entitySlug, asOfDate, true);
            if (!cancelled) setCtb(r);
          } else {
            const r = await api.trialBalance(entitySlug, {
              as_of: asOfDate,
              exclude_adjusting: excludeAdjusting,
            });
            if (!cancelled) setTb(r);
          }
        } else if (tab === 'cash-flow') {
          const r = await api.cashFlow(entitySlug, fromDate, toDate);
          if (!cancelled) setCf(r);
        } else if (tab === 'ar-aging' || tab === 'ap-aging') {
          const r = await api.aging(entitySlug, tab === 'ar-aging' ? 'ar' : 'ap', asOfDate);
          if (!cancelled) setAging(r);
        } else if (tab === '1099') {
          const r = await api.report1099(entitySlug, taxYear);
          if (!cancelled) setR1099(r);
        } else if (tab === 'cpa-packet') {
          const r = await api.sanityCheck(entitySlug, taxYear);
          if (!cancelled) setSanity(r);
        }
      } catch (err) {
        if (!cancelled) {
          setError(err instanceof ApiError ? err.detail : 'Failed to load statement');
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    };
    void run();
    return () => {
      cancelled = true;
    };
  }, [
    entitySlug,
    tab,
    fromDate,
    toDate,
    asOfDate,
    basis,
    excludeAdjusting,
    consolidatedMode,
    taxYear,
  ]);

  const netTrialBalance = useMemo(() => {
    if (!tb) return null;
    let totalDr = 0;
    let totalCr = 0;
    const rows = tb.accounts.map((row) => {
      const signedDr = row.debit.amount_minor - row.credit.amount_minor;
      const drNet = signedDr > 0 ? signedDr : 0;
      const crNet = signedDr < 0 ? -signedDr : 0;
      totalDr += drNet;
      totalCr += crNet;
      return {
        ...row,
        netDebit: moneyFromMinor(drNet, tb.currency),
        netCredit: moneyFromMinor(crNet, tb.currency),
      };
    });
    return {
      rows,
      totalDebit: moneyFromMinor(totalDr, tb.currency),
      totalCredit: moneyFromMinor(totalCr, tb.currency),
      diff: totalDr - totalCr,
    };
  }, [tb]);

  const base = `/e/${encodeURIComponent(entitySlug)}`;
  const glLink = (code: string, range?: { from?: string; to: string; cash?: boolean }) => {
    const sp = new URLSearchParams({ account: code });
    if (range?.from) sp.set('from', range.from);
    if (range?.to) sp.set('to', range.to);
    if (range?.cash) sp.set('basis', 'cash');
    return `${base}/transactions/activity?${sp.toString()}`;
  };

  const activePreset = useMemo<ReportPeriodPreset | ''>(() => {
    for (const p of PERIOD_PRESETS) {
      const rng = reportPeriodPresetRange(p.id, fyStartMonth, today);
      if (fromDate === rng.from && toDate === rng.to) return p.id;
    }
    return '';
  }, [fromDate, toDate, fyStartMonth, today]);

  return (
    <div className="wrap-table">
      <div className="reports-layout">
        {/* Desktop 200px Left Report Picker (§6) */}
        <nav className="reports-nav" aria-label="Financial statements">
          {REPORT_TABS.map((t) => (
            <button
              key={t.value}
              type="button"
              className={`reports-nav-btn ${tab === t.value ? 'reports-nav-btn-active' : ''}`}
              aria-current={tab === t.value ? 'page' : undefined}
              onClick={() => setParams({ tab: t.value })}
            >
              {t.icon}
              <span>{t.label}</span>
            </button>
          ))}
        </nav>

        <div style={{ minWidth: 0 }}>
          {/* Mobile Report Selector (§6) */}
          <div className="show-mobile" style={{ marginBottom: '12px' }}>
            <select
              className="select"
              style={{ width: '100%' }}
              aria-label="Choose financial statement"
              value={tab}
              onChange={(e) => setParams({ tab: e.target.value })}
            >
              {REPORT_TABS.map((t) => (
                <option key={t.value} value={t.value}>
                  {t.label}
                </option>
              ))}
            </select>
          </div>

          {/* Filter Bar */}
          <div className="filter-bar">
            {(tab === 'pnl' || tab === 'cash-flow') && (
              <>
                <div className="hide-mobile">
                  <Segmented
                    options={PERIOD_PRESETS.map((p) => ({ value: p.id, label: p.label }))}
                    value={(activePreset || 'ytd') as ReportPeriodPreset}
                    onChange={(p) => {
                      const rng = reportPeriodPresetRange(p, fyStartMonth, today);
                      setParams({ from: rng.from, to: rng.to });
                    }}
                    variant="pill"
                    ariaLabel="Period presets"
                  />
                </div>
                <input
                  type="date"
                  className="input date"
                  aria-label="From date"
                  value={fromDate}
                  onChange={(e) => setParams({ from: e.target.value })}
                  style={{ width: '132px', padding: '0 8px' }}
                />
                <span className="t-meta muted">&ndash;</span>
                <input
                  type="date"
                  className="input date"
                  aria-label="To date"
                  value={toDate}
                  onChange={(e) => setParams({ to: e.target.value })}
                  style={{ width: '132px', padding: '0 8px' }}
                />
              </>
            )}

            {(tab === 'balance-sheet' || tab === 'trial-balance' || tab === 'ar-aging' || tab === 'ap-aging') && (
              <>
                <span className="t-meta">As of</span>
                <input
                  type="date"
                  className="input date"
                  aria-label="As of date"
                  value={asOfDate}
                  onChange={(e) => setParams({ as_of: e.target.value })}
                  style={{ width: '142px' }}
                />
              </>
            )}

            {(tab === 'pnl' || tab === 'cpa-packet') && (
              <Segmented
                options={[
                  { value: 'cash', label: 'Cash' },
                  { value: 'accrual', label: 'Accrual' },
                ]}
                value={basis}
                onChange={(v) => setParams({ basis: v })}
                variant="pill"
                ariaLabel="Accounting basis"
              />
            )}

            {tab === 'trial-balance' && hasSubsidiaries && (
              <Segmented
                options={[
                  { value: 'standalone', label: 'Standalone' },
                  { value: 'consolidated', label: 'Consolidated' },
                ]}
                value={consolidatedMode ? 'consolidated' : 'standalone'}
                onChange={(v) => setParams({ scope: v === 'consolidated' ? 'consolidated' : null })}
                variant="pill"
                ariaLabel="Consolidation scope"
              />
            )}

            {(tab === '1099' || tab === 'cpa-packet') && (
              <>
                <span className="t-meta">Tax year</span>
                <select
                  className="select num"
                  aria-label="Tax year"
                  value={taxYear}
                  onChange={(e) => setParams({ year: e.target.value })}
                  style={{ width: '100px' }}
                >
                  {[currentYear, currentYear - 1, currentYear - 2].map((y) => (
                    <option key={y} value={y}>
                      {y}
                    </option>
                  ))}
                </select>
              </>
            )}

            {(tab === 'pnl' || (tab === 'trial-balance' && !consolidatedMode)) && (
              <label style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', cursor: 'pointer' }}>
                <input
                  type="checkbox"
                  checked={excludeAdjusting}
                  onChange={(e) => setParams({ exclude_adjusting: e.target.checked ? '1' : null })}
                />
                <span className="t-meta muted">Exclude adjusting entries</span>
              </label>
            )}
          </div>

          {error && (
            <div className="notice notice-danger" style={{ marginBottom: '16px' }} role="alert">
              {error}
            </div>
          )}

          {/* Statement Card (.dense 36px rows) */}
          <div className="card card-pad dense">
            {/* 1. Profit & Loss */}
            {tab === 'pnl' && (
              <section aria-label="Profit and Loss">
                <div style={{ marginBottom: '18px' }}>
                  <div className="t-meta muted">{currentEntity?.legal_name}</div>
                  <h2 className="t-page">Profit &amp; Loss</h2>
                  <div className="t-meta muted">
                    {formatDateLong(fromDate)} &ndash; {formatDateLong(toDate)} &middot;{' '}
                    {basis === 'cash' ? 'Cash basis' : 'Accrual basis'}
                    {excludeAdjusting ? ' · Excluding AJE' : ''}
                  </div>
                </div>

                <div className="table-scroll">
                  <table className="lt lt-sticky-col">
                    <thead>
                      <tr>
                        <th style={{ position: 'static' }}>Account</th>
                        <th className="col-code hide-mobile" style={{ position: 'static' }}>Code</th>
                        <th className="money col-balance" style={{ position: 'static' }}>
                          Amount ({pnl?.currency ?? funcCurrency})
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {loading ? (
                        <LoadingRows cols={3} />
                      ) : pnl ? (
                        <>
                          <tr className="lt-section"><td colSpan={3}>Revenue</td></tr>
                          {pnl.revenue.length === 0 ? (
                            <tr>
                              <td className="muted">No revenue in period</td>
                              <td className="hide-mobile" />
                              <td className="money"><Figure money={moneyFromMinor(0, pnl.currency)} mode="statement" /></td>
                            </tr>
                          ) : (
                            pnl.revenue.map((r, i) => (
                              <tr key={r.code}>
                                <td>
                                  <Link
                                    to={glLink(r.code, { from: fromDate, to: toDate, cash: basis === 'cash' })}
                                    style={{ color: 'var(--ink)' }}
                                  >
                                    {r.name}
                                  </Link>
                                </td>
                                <td className="mono muted hide-mobile">{r.code}</td>
                                <td className="money">
                                  <Figure money={r.amount} functionalCurrency={pnl.currency} showCurrency={i === 0} mode="statement" />
                                </td>
                              </tr>
                            ))
                          )}
                          <tr className="lt-subtotal">
                            <td>Total revenue</td>
                            <td className="hide-mobile" />
                            <td className="money"><Figure money={pnl.total_revenue} functionalCurrency={pnl.currency} showCurrency mode="statement" /></td>
                          </tr>

                          {pnl.cogs.length > 0 && (
                            <>
                              <tr className="lt-section"><td colSpan={3}>Cost of goods sold</td></tr>
                              {pnl.cogs.map((r) => (
                                <tr key={r.code}>
                                  <td>
                                    <Link to={glLink(r.code, { from: fromDate, to: toDate, cash: basis === 'cash' })} style={{ color: 'var(--ink)' }}>
                                      {r.name}
                                    </Link>
                                  </td>
                                  <td className="mono muted hide-mobile">{r.code}</td>
                                  <td className="money"><Figure money={r.amount} functionalCurrency={pnl.currency} mode="statement" /></td>
                                </tr>
                              ))}
                              <tr className="lt-subtotal">
                                <td>Gross profit</td>
                                <td className="hide-mobile" />
                                <td className="money"><Figure money={pnl.gross_profit} functionalCurrency={pnl.currency} showCurrency mode="statement" /></td>
                              </tr>
                            </>
                          )}

                          <tr className="lt-section"><td colSpan={3}>Operating expenses</td></tr>
                          {pnl.operating_expenses.length === 0 ? (
                            <tr>
                              <td className="muted">No operating expenses in period</td>
                              <td className="hide-mobile" />
                              <td className="money"><Figure money={moneyFromMinor(0, pnl.currency)} mode="statement" /></td>
                            </tr>
                          ) : (
                            pnl.operating_expenses.map((r) => (
                              <tr key={r.code}>
                                <td>
                                  <Link to={glLink(r.code, { from: fromDate, to: toDate, cash: basis === 'cash' })} style={{ color: 'var(--ink)' }}>
                                    {r.name}
                                  </Link>
                                </td>
                                <td className="mono muted hide-mobile">{r.code}</td>
                                <td className="money"><Figure money={r.amount} functionalCurrency={pnl.currency} mode="statement" /></td>
                              </tr>
                            ))
                          )}
                          <tr className="lt-subtotal">
                            <td>Total operating expenses</td>
                            <td className="hide-mobile" />
                            <td className="money"><Figure money={pnl.total_expenses} functionalCurrency={pnl.currency} showCurrency mode="statement" /></td>
                          </tr>
                          <tr className="lt-subtotal">
                            <td>Net income</td>
                            <td className="hide-mobile" />
                            <td className="money balance">
                              <Figure money={pnl.net_income} functionalCurrency={pnl.currency} showCurrency mode="statement" />
                            </td>
                          </tr>
                        </>
                      ) : null}
                    </tbody>
                  </table>
                </div>
              </section>
            )}

            {/* 2. Balance Sheet */}
            {tab === 'balance-sheet' && (
              <section aria-label="Balance Sheet">
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-end', marginBottom: '18px', flexWrap: 'wrap', gap: '8px' }}>
                  <div>
                    <div className="t-meta muted">{currentEntity?.legal_name}</div>
                    <h2 className="t-page">Balance Sheet</h2>
                    <div className="t-meta muted">As of {formatDateLong(asOfDate)} &middot; Accrual</div>
                  </div>
                  {bs && !loading && (
                    bs.balanced ? (
                      <span className="proof-badge">
                        <IconTie size={14} tied />
                        <span>Assets = Liabilities + Equity</span>
                      </span>
                    ) : (
                      <span className="proof-badge proof-badge-fail">
                        <IconTie size={14} tied={false} />
                        <span>
                          Out by{' '}
                          {formatMinorUnsigned(
                            Math.abs(bs.total_assets.amount_minor - bs.total_liabilities_and_equity.amount_minor),
                            bs.currency,
                          )}
                        </span>
                      </span>
                    )
                  )}
                </div>

                {loading ? (
                  <table className="lt"><tbody><LoadingRows cols={3} /></tbody></table>
                ) : bs ? (
                  <div className="bs-two-col">
                    <div className="bs-col">
                      <table className="lt bs-table lt-sticky-col">
                        <thead>
                          <tr>
                            <th style={{ position: 'static' }}>Assets</th>
                            <th className="col-bs-code hide-mobile" style={{ position: 'static' }}>Code</th>
                            <th className="money col-bs-bal" style={{ position: 'static' }}>Balance ({bs.currency})</th>
                          </tr>
                        </thead>
                        <tbody>
                          {bs.assets.map((r, i) => (
                            <tr key={r.code}>
                              <td>
                                <Link to={glLink(r.code, { to: asOfDate })} style={{ color: 'var(--ink)' }}>
                                  {r.name}
                                </Link>
                              </td>
                              <td className="mono muted col-bs-code hide-mobile">{r.code}</td>
                              <td className="money col-bs-bal">
                                <Figure money={r.amount} functionalCurrency={bs.currency} showCurrency={i === 0} mode="statement" />
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                      <div className="bs-col-spacer" />
                      <table className="lt bs-table">
                        <tbody>
                          <tr className={bs.balanced ? 'lt-proof' : 'lt-subtotal'}>
                            <td style={{ fontWeight: 600 }}>Total assets</td>
                            <td className="col-bs-code hide-mobile" />
                            <td className={`money col-bs-bal ${!bs.balanced ? 'lt-cell-fail' : ''}`}>
                              <Figure money={bs.total_assets} functionalCurrency={bs.currency} showCurrency mode="proof" />
                            </td>
                          </tr>
                        </tbody>
                      </table>
                    </div>

                    <div className="bs-col">
                      <table className="lt bs-table lt-sticky-col">
                        <thead>
                          <tr>
                            <th style={{ position: 'static' }}>Liabilities &amp; Equity</th>
                            <th className="col-bs-code hide-mobile" style={{ position: 'static' }}>Code</th>
                            <th className="money col-bs-bal" style={{ position: 'static' }}>Balance ({bs.currency})</th>
                          </tr>
                        </thead>
                        <tbody>
                          <tr className="lt-section"><td colSpan={3}>Liabilities</td></tr>
                          {bs.liabilities.length === 0 ? (
                            <tr>
                              <td className="muted">None</td>
                              <td className="col-bs-code hide-mobile" />
                              <td className="money col-bs-bal"><Figure money={moneyFromMinor(0, bs.currency)} mode="statement" /></td>
                            </tr>
                          ) : (
                            bs.liabilities.map((r, i) => (
                              <tr key={r.code}>
                                <td>
                                  <Link to={glLink(r.code, { to: asOfDate })} style={{ color: 'var(--ink)' }}>
                                    {r.name}
                                  </Link>
                                </td>
                                <td className="mono muted col-bs-code hide-mobile">{r.code}</td>
                                <td className="money col-bs-bal">
                                  <Figure money={r.amount} functionalCurrency={bs.currency} showCurrency={i === 0} mode="statement" />
                                </td>
                              </tr>
                            ))
                          )}
                          <tr className="lt-subtotal">
                            <td>Total liabilities</td>
                            <td className="col-bs-code hide-mobile" />
                            <td className="money col-bs-bal"><Figure money={bs.total_liabilities} functionalCurrency={bs.currency} showCurrency mode="statement" /></td>
                          </tr>

                          <tr className="lt-section"><td colSpan={3}>Equity</td></tr>
                          {bs.equity.map((r) => (
                            <tr key={r.code}>
                              <td>
                                <Link to={glLink(r.code, { to: asOfDate })} style={{ color: 'var(--ink)' }}>
                                  {r.name}
                                </Link>
                              </td>
                              <td className="mono muted col-bs-code hide-mobile">{r.code}</td>
                              <td className="money col-bs-bal"><Figure money={r.amount} functionalCurrency={bs.currency} mode="statement" /></td>
                            </tr>
                          ))}
                          <tr>
                            <td>Unclosed earnings</td>
                            <td className="col-bs-code hide-mobile" />
                            <td className="money col-bs-bal"><Figure money={bs.current_net_income} functionalCurrency={bs.currency} mode="statement" /></td>
                          </tr>
                          <tr className="lt-subtotal">
                            <td>Total equity</td>
                            <td className="col-bs-code hide-mobile" />
                            <td className="money col-bs-bal"><Figure money={bs.total_equity} functionalCurrency={bs.currency} showCurrency mode="statement" /></td>
                          </tr>
                        </tbody>
                      </table>
                      <div className="bs-col-spacer" />
                      <table className="lt bs-table">
                        <tbody>
                          <tr className={bs.balanced ? 'lt-proof' : 'lt-subtotal'}>
                            <td style={{ fontWeight: 600 }}>Total liabilities &amp; equity</td>
                            <td className="col-bs-code hide-mobile" />
                            <td className={`money col-bs-bal ${!bs.balanced ? 'lt-cell-fail' : ''}`}>
                              <Figure money={bs.total_liabilities_and_equity} functionalCurrency={bs.currency} showCurrency mode="proof" />
                            </td>
                          </tr>
                        </tbody>
                      </table>
                    </div>
                  </div>
                ) : null}
              </section>
            )}

            {/* 3a. Standalone Trial Balance */}
            {tab === 'trial-balance' && !consolidatedMode && (
              <section aria-label="Trial Balance">
                <div style={{ marginBottom: '18px' }}>
                  <div className="t-meta muted">{currentEntity?.legal_name}</div>
                  <h2 className="t-page">Trial Balance</h2>
                  <div className="t-meta muted">
                    As of {formatDateLong(asOfDate)}
                    {excludeAdjusting ? ' · Excluding AJE' : ''}
                  </div>
                </div>
                <div className="table-scroll">
                  <table className="lt lt-sticky-col">
                    <thead>
                      <tr>
                        <th style={{ position: 'static' }}>Account</th>
                        <th className="col-code hide-mobile" style={{ position: 'static' }}>Code</th>
                        <th className="hide-mobile" style={{ position: 'static', width: '96px' }}>Type</th>
                        <th className="money col-money" style={{ position: 'static' }}>Debit</th>
                        <th className="money col-money" style={{ position: 'static' }}>Credit</th>
                      </tr>
                    </thead>
                    <tbody>
                      {loading ? (
                        <LoadingRows cols={5} />
                      ) : netTrialBalance && tb ? (
                        <>
                          {netTrialBalance.rows.map((r, i) => (
                            <tr key={r.code}>
                              <td>
                                <Link to={glLink(r.code, { to: asOfDate })} style={{ color: 'var(--ink)' }}>
                                  {r.name}
                                </Link>
                              </td>
                              <td className="mono muted hide-mobile">{r.code}</td>
                              <td className="t-meta muted hide-mobile">
                                {r.account_type.charAt(0).toUpperCase() + r.account_type.slice(1)}
                              </td>
                              <td className="money">
                                {r.netDebit.amount_minor > 0 ? (
                                  <Figure money={r.netDebit} functionalCurrency={tb.currency} showCurrency={i === 0} mode="unsigned" />
                                ) : null}
                              </td>
                              <td className="money">
                                {r.netCredit.amount_minor > 0 ? (
                                  <Figure money={r.netCredit} functionalCurrency={tb.currency} showCurrency={i === 0} mode="unsigned" />
                                ) : null}
                              </td>
                            </tr>
                          ))}
                          <ProofRow
                            proven={tb.balanced}
                            label="Total"
                            labelColSpan={3}
                            amount={netTrialBalance.totalDebit}
                            secondAmount={netTrialBalance.totalCredit}
                            functionalCurrency={tb.currency}
                            outByMinor={netTrialBalance.diff}
                            currency={tb.currency}
                          />
                        </>
                      ) : null}
                    </tbody>
                  </table>
                </div>
              </section>
            )}

            {/* 3b. ASC 810 Consolidated Trial Balance */}
            {tab === 'trial-balance' && consolidatedMode && (
              <section aria-label="Consolidated Trial Balance">
                <div style={{ marginBottom: '18px' }}>
                  <div className="t-meta muted">{currentEntity?.legal_name} &middot; ASC 810</div>
                  <h2 className="t-page">Consolidating Trial Balance</h2>
                  <div className="t-meta muted">As of {formatDateLong(asOfDate)}</div>
                </div>
                <div className="table-scroll">
                  <table className="lt lt-sticky-col">
                    <thead>
                      <tr>
                        <th style={{ position: 'static' }}>Account</th>
                        <th className="col-code" style={{ position: 'static' }}>Code</th>
                        <th className="money col-money" style={{ position: 'static' }}>Parent</th>
                        <th className="money col-money" style={{ position: 'static' }}>Subsidiaries</th>
                        <th className="money col-money" style={{ position: 'static' }}>Eliminations</th>
                        <th className="money col-balance" style={{ position: 'static' }}>Consolidated</th>
                      </tr>
                    </thead>
                    <tbody>
                      {loading ? (
                        <LoadingRows cols={6} />
                      ) : ctb ? (
                        <>
                          {ctb.rows.map((r, i) => (
                            <tr key={r.code}>
                              <td>{r.name}</td>
                              <td className="mono muted">{r.code}</td>
                              <td className="money"><Figure money={toDebitSigned(r.parent, r.account_type)} functionalCurrency={ctb.currency} showCurrency={i === 0} mode="statement" /></td>
                              <td className="money"><Figure money={toDebitSigned(r.subsidiaries, r.account_type)} functionalCurrency={ctb.currency} mode="statement" /></td>
                              <td className="money"><Figure money={toDebitSigned(r.eliminations, r.account_type)} functionalCurrency={ctb.currency} mode="statement" /></td>
                              <td className="money balance"><Figure money={toDebitSigned(r.consolidated, r.account_type)} functionalCurrency={ctb.currency} showCurrency={i === 0} mode="statement" /></td>
                            </tr>
                          ))}
                          <tr className={ctb.balanced ? 'lt-proof' : 'lt-subtotal'}>
                            <td>
                              Column difference
                              {ctb.balanced && (
                                <span className="proof-badge" style={{ marginLeft: '10px' }}>
                                  <IconTie size={14} tied />
                                  <span>Balanced</span>
                                </span>
                              )}
                            </td>
                            <td />
                            <td className="money"><Figure money={ctb.parent_diff} functionalCurrency={ctb.currency} mode="proof" /></td>
                            <td className="money"><Figure money={ctb.subsidiaries_diff} functionalCurrency={ctb.currency} mode="proof" /></td>
                            <td className="money"><Figure money={ctb.eliminations_diff} functionalCurrency={ctb.currency} mode="proof" /></td>
                            <td className="money balance"><Figure money={ctb.consolidated_diff} functionalCurrency={ctb.currency} mode="proof" /></td>
                          </tr>
                        </>
                      ) : null}
                    </tbody>
                  </table>
                </div>
              </section>
            )}

            {/* 4. Cash Flow */}
            {tab === 'cash-flow' && (
              <section aria-label="Cash Flow Statement">
                <div style={{ marginBottom: '18px' }}>
                  <div className="t-meta muted">{currentEntity?.legal_name}</div>
                  <h2 className="t-page">Statement of Cash Flows</h2>
                  <div className="t-meta muted">{formatDateLong(fromDate)} &ndash; {formatDateLong(toDate)} &middot; Indirect method</div>
                </div>
                <div className="table-scroll">
                  <table className="lt lt-sticky-col">
                    <thead>
                      <tr>
                        <th style={{ position: 'static' }}>Activity</th>
                        <th className="money col-balance" style={{ position: 'static' }}>Amount ({cf?.currency ?? funcCurrency})</th>
                      </tr>
                    </thead>
                    <tbody>
                      {loading ? (
                        <LoadingRows cols={2} />
                      ) : cf ? (
                        <>
                          <tr><td>Net income</td><td className="money"><Figure money={cf.net_income} functionalCurrency={cf.currency} showCurrency mode="statement" /></td></tr>
                          <tr><td>Cash flow from operating activities</td><td className="money"><Figure money={cf.operating_cash_flow} functionalCurrency={cf.currency} mode="statement" /></td></tr>
                          <tr><td>Cash flow from investing activities</td><td className="money"><Figure money={cf.investing_cash_flow} functionalCurrency={cf.currency} mode="statement" /></td></tr>
                          <tr><td>Cash flow from financing activities</td><td className="money"><Figure money={cf.financing_cash_flow} functionalCurrency={cf.currency} mode="statement" /></td></tr>
                          <tr className="lt-subtotal"><td>Net change in cash</td><td className="money"><Figure money={cf.net_change_in_cash} functionalCurrency={cf.currency} showCurrency mode="statement" /></td></tr>
                          <tr><td>Opening cash balance</td><td className="money"><Figure money={cf.opening_cash} functionalCurrency={cf.currency} mode="statement" /></td></tr>
                          <ProofRow
                            proven={cf.tied_out}
                            label="Ending cash balance"
                            amount={cf.ending_cash}
                            functionalCurrency={cf.currency}
                            currency={cf.currency}
                          />
                        </>
                      ) : null}
                    </tbody>
                  </table>
                </div>
              </section>
            )}

            {/* 5 & 6. AR / AP Aging */}
            {(tab === 'ar-aging' || tab === 'ap-aging') && (
              <section aria-label={tab === 'ar-aging' ? 'Accounts Receivable Aging' : 'Accounts Payable Aging'}>
                <div style={{ marginBottom: '18px' }}>
                  <div className="t-meta muted">{currentEntity?.legal_name}</div>
                  <h2 className="t-page">{tab === 'ar-aging' ? 'Accounts Receivable Aging' : 'Accounts Payable Aging'}</h2>
                  <div className="t-meta muted">As of {formatDateLong(asOfDate)}</div>
                </div>

                {aging && !loading && (
                  <div className="inset aging-strip" style={{ padding: 0, overflow: 'clip' }}>
                    {[
                      { label: 'Current', m: aging.current },
                      { label: '1–30', m: aging.days_1_30 },
                      { label: '31–60', m: aging.days_31_60 },
                      { label: '61–90', m: aging.days_61_90 },
                      { label: '90+', m: aging.days_90_plus },
                      { label: 'Total open', m: aging.total_open },
                    ].map((b, i) => (
                      <div key={b.label} className="aging-cell" style={{ cursor: 'default' }}>
                        <span className="t-meta">{b.label}</span>
                        <span className="t-body num" style={{ fontWeight: 600 }}>
                          <Figure money={b.m} functionalCurrency={aging.currency} showCurrency={i === 0 || i === 5} mode="statement" />
                        </span>
                      </div>
                    ))}
                  </div>
                )}

                <div className="table-scroll">
                  <table className="lt lt-sticky-col">
                    <thead>
                      <tr>
                        <th style={{ position: 'static', width: '132px' }}>Document</th>
                        <th style={{ position: 'static' }}>Counterparty</th>
                        <th className="col-date" style={{ position: 'static' }}>Due</th>
                        <th style={{ position: 'static', width: '92px' }}>Bucket</th>
                        <th className="money col-balance" style={{ position: 'static' }}>Open balance</th>
                      </tr>
                    </thead>
                    <tbody>
                      {loading ? (
                        <LoadingRows cols={5} />
                      ) : aging && aging.items.length === 0 ? (
                        <tr><td colSpan={5} className="muted" style={{ padding: '24px 16px' }}>No open balances as of {formatDateLong(asOfDate)}.</td></tr>
                      ) : (
                        aging?.items.map((item, i) => (
                          <tr key={item.document_id}>
                            <td className="mono">{item.doc_number}</td>
                            <td>{item.counterparty_name}</td>
                            <td className="date muted">{formatDateCompact(item.due_date)}</td>
                            <td>
                              <span className={`tag ${item.days_past_due > 0 ? 'tag-warning' : ''}`}>
                                {item.bucket}
                              </span>
                            </td>
                            <td className="money">
                              <Figure money={item.open_functional} functionalCurrency={aging.currency} showCurrency={i === 0} mode="statement" />
                            </td>
                          </tr>
                        ))
                      )}
                    </tbody>
                  </table>
                </div>
              </section>
            )}

            {/* 7. 1099 Summary */}
            {tab === '1099' && (
              <section aria-label="1099 Summary">
                <div style={{ marginBottom: '18px' }}>
                  <div className="t-meta muted">{currentEntity?.legal_name}</div>
                  <h2 className="t-page">1099-NEC / MISC Summary ({taxYear})</h2>
                  {r1099 && (
                    <div className="t-meta muted">
                      Threshold <Figure money={r1099.threshold} functionalCurrency={r1099.currency} showCurrency mode="unsigned" /> &middot; {r1099.rule_citation}
                    </div>
                  )}
                </div>
                <div className="table-scroll">
                  <table className="lt lt-sticky-col">
                    <thead>
                      <tr>
                        <th style={{ position: 'static' }}>Vendor</th>
                        <th style={{ position: 'static', width: '120px' }}>W-9</th>
                        <th className="money col-money" style={{ position: 'static' }}>Reportable</th>
                        <th className="money col-money" style={{ position: 'static' }}>Card excluded</th>
                        <th style={{ position: 'static', width: '120px' }}>Filing</th>
                      </tr>
                    </thead>
                    <tbody>
                      {loading ? (
                        <LoadingRows cols={5} />
                      ) : r1099 && r1099.vendors.length === 0 ? (
                        <tr><td colSpan={5} className="muted" style={{ padding: '24px 16px' }}>No 1099-eligible vendor payments recorded for {taxYear}.</td></tr>
                      ) : (
                        r1099?.vendors.map((v, i) => (
                          <tr key={v.counterparty_code}>
                            <td>
                              <div style={{ fontWeight: 500 }}>{v.counterparty_name}</div>
                              <div className="t-meta muted">{v.tax_classification.replace(/_/g, ' ')}</div>
                            </td>
                            <td>
                              <span className={`tag ${v.missing_w9_alert ? 'tag-danger' : v.w9_status === 'received' ? 'tag-positive' : 'tag-warning'}`}>
                                {v.missing_w9_alert ? 'Missing W-9' : v.w9_status}
                              </span>
                            </td>
                            <td className="money"><Figure money={v.reportable_total} functionalCurrency={r1099.currency} showCurrency={i === 0} mode="statement" /></td>
                            <td className="money muted"><Figure money={v.excluded_card_total} functionalCurrency={r1099.currency} mode="statement" /></td>
                            <td className="t-meta">{v.meets_threshold ? 'Required' : 'Below threshold'}</td>
                          </tr>
                        ))
                      )}
                    </tbody>
                  </table>
                </div>
              </section>
            )}

            {/* 8. CPA Packet */}
            {tab === 'cpa-packet' && (
              <section aria-label="CPA Tax-Preparer Packet">
                <div style={{ marginBottom: '18px' }}>
                  <div className="t-meta muted">{currentEntity?.legal_name}</div>
                  <h2 className="t-page">CPA Tax-Preparer Packet ({taxYear})</h2>
                  <div className="t-meta muted">
                    ZIP archive: 7-tab Excel workbook, PDF statements, Trial Balance, General Ledger, 1099 worksheet, and SHA-256 audit proof.
                  </div>
                </div>

                <div className="table-scroll">
                  <table className="lt">
                    <thead>
                      <tr>
                        <th style={{ position: 'static', width: '210px' }}>Pre-export check</th>
                        <th style={{ position: 'static', width: '100px' }}>Result</th>
                        <th style={{ position: 'static' }}>Detail</th>
                      </tr>
                    </thead>
                    <tbody>
                      {loading ? (
                        <LoadingRows cols={3} />
                      ) : (
                        sanity?.checks.map((chk) => (
                          <tr key={chk.name}>
                            <td style={{ fontWeight: 500 }}>{formatSanityName(chk.name)}</td>
                            <td>
                              <span className={`tag ${chk.passed ? 'tag-positive' : chk.severity === 'fatal' ? 'tag-danger' : 'tag-warning'}`}>
                                {chk.passed ? 'Pass' : chk.severity === 'fatal' ? 'Failed' : 'Warning'}
                              </span>
                            </td>
                            <td className="t-meta muted">{formatSanityDetail(chk.detail, funcCurrency)}</td>
                          </tr>
                        ))
                      )}
                    </tbody>
                  </table>
                </div>

                {sanity && !sanity.ready && (
                  <div className="t-meta text-warning" style={{ marginTop: '14px' }}>
                    {formatCount(sanity.checks.filter((c) => !c.passed && c.severity === 'fatal').length)} failed,{' '}
                    {formatCount(sanity.checks.filter((c) => !c.passed && c.severity !== 'fatal').length)} warnings.
                  </div>
                )}
              </section>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

function LoadingRows({ cols }: { cols: number }) {
  return (
    <>
      {Array.from({ length: 6 }).map((_, i) => (
        <tr key={i}>
          {Array.from({ length: cols }).map((__, j) => (
            <td key={j} className={j === cols - 1 ? 'money' : ''}>
              <span className="skel" style={{ width: j === cols - 1 ? '80px' : '140px' }} />
            </td>
          ))}
        </tr>
      ))}
    </>
  );
}
