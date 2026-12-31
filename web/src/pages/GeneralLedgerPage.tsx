import { Fragment, useCallback, useEffect, useMemo, useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { AccountPicker } from '../components/AccountPicker';
import { BottomSheet } from '../components/BottomSheet';
import { Figure } from '../components/Figure';
import { IconChevron, IconPlus, IconTie } from '../components/Icons';
import { Segmented } from '../components/Segmented';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import {
  fiscalYearStartISO,
  formatDateCompact,
  formatDateLong,
  reportPeriodPresetRange,
  subtractOneDayISO,
  todayISO,
  type ReportPeriodPreset,
} from '../lib/dates';
import { formatCount, moneyFromMinor, type MoneyDisplay } from '../lib/money';
import type { Account, GeneralLedgerRow, JournalEntry, TrialBalanceReport } from '../lib/types';

const PRESETS: Array<{ id: ReportPeriodPreset; label: string }> = [
  { id: 'mtd', label: 'MTD' },
  { id: 'qtd', label: 'QTD' },
  { id: 'ytd', label: 'YTD' },
  { id: 'last-month', label: 'Last mo' },
  { id: 'last-year', label: 'Last yr' },
  { id: 'all', label: 'All' },
];

const PAGE_SIZE = 500;

export function GeneralLedgerPage() {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const { entities, can } = useApp();

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const fyStartMonth = currentEntity?.fiscal_year_start_month ?? 1;
  const base = `/e/${encodeURIComponent(entitySlug)}`;

  const canNewEntry = can('entry:post') || can('entry:propose');
  const headerBtn = useMemo(
    () =>
      canNewEntry ? (
        <Link to={`${base}/transactions/entries?new=1`} className="btn btn-primary">
          <IconPlus size={15} />
          <span>New entry</span>
        </Link>
      ) : null,
    [canNewEntry, base],
  );
  usePageHeader(headerBtn);

  const today = useMemo(() => todayISO(), []);
  const defaultFrom = useMemo(() => fiscalYearStartISO(fyStartMonth, today), [fyStartMonth, today]);

  const [accounts, setAccounts] = useState<Account[]>([]);
  const [accountsLoaded, setAccountsLoaded] = useState(false);

  const hasAccountParam = searchParams.has('account');
  const rawAccount = searchParams.get('account') ?? '';
  const fromParam = searchParams.has('from') ? (searchParams.get('from') ?? '') : defaultFrom;
  const toParam = searchParams.get('to') || today;
  const queryParam = searchParams.get('q') ?? '';
  const fromCashPnl = searchParams.get('basis') === 'cash';

  const defaultBankAccount = useMemo(() => {
    const bank = accounts.find((a) => a.is_active && a.sub_type === 'bank');
    return bank?.code ?? accounts.find((a) => a.is_active)?.code ?? '';
  }, [accounts]);

  const accountCode = hasAccountParam ? rawAccount : defaultBankAccount;

  const setParams = useCallback(
    (patch: Record<string, string | null>) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          for (const [k, v] of Object.entries(patch)) {
            if (v === null) {
              next.delete(k);
            } else {
              next.set(k, v);
            }
          }
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  useEffect(() => {
    if (!entitySlug) return;
    setAccountsLoaded(false);
    api
      .listAccounts(entitySlug, true)
      .then((list) => {
        setAccounts(list);
        setAccountsLoaded(true);
      })
      .catch(() => setAccountsLoaded(true));
  }, [entitySlug]);

  const [rows, setRows] = useState<GeneralLedgerRow[]>([]);
  const [tbOpening, setTbOpening] = useState<TrialBalanceReport | null>(null);
  const [tbClosing, setTbClosing] = useState<TrialBalanceReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [visibleCount, setVisibleCount] = useState(PAGE_SIZE);
  const [mobileFilterOpen, setMobileFilterOpen] = useState(false);

  const [expandedLineId, setExpandedLineId] = useState<string | null>(null);
  const [entryCache, setEntryCache] = useState<Record<string, JournalEntry>>({});
  const [entryLoadingId, setEntryLoadingId] = useState<string | null>(null);

  const loadLedger = useCallback(async () => {
    if (!entitySlug || !accountsLoaded) return;
    setLoading(true);
    setError(null);
    setVisibleCount(PAGE_SIZE);
    setExpandedLineId(null);

    try {
      const openingDate = fromParam ? subtractOneDayISO(fromParam) : '';
      const [glRows, openTB, closeTB] = await Promise.all([
        api.generalLedger(entitySlug, {
          account: accountCode || undefined,
          from: fromParam || undefined,
          to: toParam,
        }),
        openingDate
          ? api.trialBalance(entitySlug, { as_of: openingDate })
          : Promise.resolve(null),
        api.trialBalance(entitySlug, { as_of: toParam }),
      ]);
      setRows(glRows);
      setTbOpening(openTB);
      setTbClosing(closeTB);
    } catch (err) {
      setRows([]);
      setTbOpening(null);
      setTbClosing(null);
      setError(err instanceof ApiError ? err.detail : 'Failed to load activity and trial balance');
    } finally {
      setLoading(false);
    }
  }, [entitySlug, accountsLoaded, accountCode, fromParam, toParam]);

  useEffect(() => {
    void loadLedger();
  }, [loadLedger]);

  const toggleExpand = async (row: GeneralLedgerRow) => {
    if (expandedLineId === row.line_id) {
      setExpandedLineId(null);
      return;
    }
    setExpandedLineId(row.line_id);
    if (!entryCache[row.entry_id]) {
      setEntryLoadingId(row.entry_id);
      try {
        const je = await api.getEntry(entitySlug, row.entry_id);
        setEntryCache((prev) => ({ ...prev, [row.entry_id]: je }));
      } catch {
        // fallback handled cleanly
      } finally {
        setEntryLoadingId(null);
      }
    }
  };

  const accountByCode = useMemo(() => {
    const m = new Map<string, Account>();
    for (const a of accounts) m.set(a.code, a);
    return m;
  }, [accounts]);

  const openingByCode = useMemo(() => {
    const m = new Map<string, number>();
    if (tbOpening) {
      for (const a of tbOpening.accounts) m.set(a.code, a.net.amount_minor);
    }
    return m;
  }, [tbOpening]);

  const closingByCode = useMemo(() => {
    const m = new Map<string, number>();
    if (tbClosing) {
      for (const a of tbClosing.accounts) m.set(a.code, a.net.amount_minor);
    }
    return m;
  }, [tbClosing]);

  const selectedAccount = accountCode ? accountByCode.get(accountCode) ?? null : null;
  const isSingleAccount = Boolean(accountCode);
  const isBankAccount = selectedAccount?.sub_type === 'bank';
  const showReconciledCol = useMemo(
    () =>
      Boolean(
        selectedAccount &&
          (selectedAccount.sub_type === 'bank' || selectedAccount.sub_type === 'credit_card') &&
          rows.some((r) => r.reconciled),
      ),
    [selectedAccount, rows],
  );
  const showNativeCol = useMemo(
    () => rows.some((r) => r.native.currency !== funcCurrency),
    [rows, funcCurrency],
  );

  // Active preset for unified segmented control (Fix #8)
  const activePreset = useMemo<ReportPeriodPreset | ''>(() => {
    for (const p of PRESETS) {
      const rng = reportPeriodPresetRange(p.id, fyStartMonth, today);
      if (fromParam === rng.from && toParam === rng.to) return p.id;
    }
    return '';
  }, [fromParam, toParam, fyStartMonth, today]);

  // Sign a posting by its effect on that account's balance for everyday mobile display (Fix #2)
  const signedEffectMoney = useCallback(
    (r: GeneralLedgerRow): MoneyDisplay => {
      const acct = accountByCode.get(r.account_code);
      const creditNormal =
        acct?.account_type === 'liability' ||
        acct?.account_type === 'equity' ||
        acct?.account_type === 'revenue';
      const increases = creditNormal ? r.direction === 'credit' : r.direction === 'debit';
      const minor = increases ? r.functional.amount_minor : -r.functional.amount_minor;
      return moneyFromMinor(minor, funcCurrency);
    },
    [accountByCode, funcCurrency],
  );

  const enrichedRows = useMemo(() => {
    return rows.map((r) => {
      const openingMinor = fromParam ? (openingByCode.get(r.account_code) ?? 0) : 0;
      const trueBalMinor = openingMinor + r.running_balance.amount_minor;
      return {
        ...r,
        trueBalance: moneyFromMinor(trueBalMinor, funcCurrency),
      };
    });
  }, [rows, fromParam, openingByCode, funcCurrency]);

  const trimmedQ = queryParam.trim().toLowerCase();
  const filteredRows = useMemo(() => {
    if (!trimmedQ) return enrichedRows;
    return enrichedRows.filter(
      (r) =>
        r.description.toLowerCase().includes(trimmedQ) ||
        (r.memo ?? '').toLowerCase().includes(trimmedQ) ||
        (r.reference ?? '').toLowerCase().includes(trimmedQ) ||
        r.account_code.toLowerCase().includes(trimmedQ) ||
        r.account_name.toLowerCase().includes(trimmedQ) ||
        `#${r.entry_number}`.includes(trimmedQ),
    );
  }, [enrichedRows, trimmedQ]);

  const singleTotals = useMemo(() => {
    let debits = 0;
    let credits = 0;
    for (const r of filteredRows) {
      if (r.direction === 'debit') debits += r.functional.amount_minor;
      else credits += r.functional.amount_minor;
    }
    const openingMinor =
      isSingleAccount && fromParam ? (openingByCode.get(accountCode) ?? 0) : 0;
    const finalMinor =
      filteredRows.length > 0
        ? filteredRows[filteredRows.length - 1]!.trueBalance.amount_minor
        : openingMinor;
    const tbEndMinor = isSingleAccount ? (closingByCode.get(accountCode) ?? 0) : 0;
    const tiesToTB =
      isSingleAccount && !trimmedQ && tbClosing !== null && finalMinor === tbEndMinor;
    return {
      debits: moneyFromMinor(debits, funcCurrency),
      credits: moneyFromMinor(credits, funcCurrency),
      opening: moneyFromMinor(openingMinor, funcCurrency),
      final: moneyFromMinor(finalMinor, funcCurrency),
      tiesToTB,
    };
  }, [
    filteredRows,
    isSingleAccount,
    fromParam,
    openingByCode,
    accountCode,
    closingByCode,
    trimmedQ,
    tbClosing,
    funcCurrency,
  ]);

  const groupedAll = useMemo(() => {
    if (isSingleAccount) return [];
    const slice = filteredRows.slice(0, visibleCount);
    const groups: Array<{
      code: string;
      name: string;
      opening: MoneyDisplay;
      rows: typeof slice;
      closing: MoneyDisplay;
    }> = [];
    let current: (typeof groups)[number] | null = null;
    for (const r of slice) {
      if (!current || current.code !== r.account_code) {
        const openM = fromParam ? (openingByCode.get(r.account_code) ?? 0) : 0;
        current = {
          code: r.account_code,
          name: r.account_name,
          opening: moneyFromMinor(openM, funcCurrency),
          rows: [],
          closing: moneyFromMinor(openM, funcCurrency),
        };
        groups.push(current);
      }
      current.rows.push(r);
      current.closing = r.trueBalance;
    }
    return groups;
  }, [isSingleAccount, filteredRows, visibleCount, fromParam, openingByCode, funcCurrency]);

  const applyPreset = (preset: ReportPeriodPreset) => {
    const rng = reportPeriodPresetRange(preset, fyStartMonth, today);
    setParams({ from: rng.from, to: rng.to, basis: null });
  };

  const colCount = 6 + (showNativeCol ? 1 : 0) + (showReconciledCol ? 1 : 0);

  return (
    <div className="wrap-table">
      <div className="filter-bar">
        <div style={{ width: '240px', maxWidth: '100%', flexShrink: 0 }}>
          <AccountPicker
            accounts={accounts}
            value={accountCode}
            allowAll
            allLabel="All accounts"
            ariaLabel="Account"
            onChange={(code) => setParams({ account: code, basis: null })}
          />
        </div>

        <div className="hide-mobile">
          <Segmented
            options={PRESETS.map((p) => ({ value: p.id, label: p.label }))}
            value={(activePreset || 'ytd') as ReportPeriodPreset}
            onChange={(p) => applyPreset(p)}
            variant="pill"
            ariaLabel="Date range presets"
          />
        </div>

        <input
          type="date"
          className="input date hide-mobile"
          aria-label="From date"
          value={fromParam}
          onChange={(e) => setParams({ from: e.target.value, basis: null })}
          style={{ width: '132px', padding: '0 8px' }}
        />
        <span className="t-meta muted hide-mobile">&ndash;</span>
        <input
          type="date"
          className="input date hide-mobile"
          aria-label="To date"
          value={toParam}
          onChange={(e) => setParams({ to: e.target.value || today, basis: null })}
          style={{ width: '132px', padding: '0 8px' }}
        />

        <input
          type="search"
          className="input hide-mobile"
          aria-label="Search activity"
          placeholder="Search activity"
          value={queryParam}
          onChange={(e) => setParams({ q: e.target.value || null })}
          style={{ flex: '1 1 160px', minWidth: '150px', maxWidth: '240px', marginLeft: 'auto' }}
        />

        <button
          type="button"
          className="btn btn-sm show-mobile"
          onClick={() => setMobileFilterOpen(true)}
        >
          {fromParam ? `${formatDateCompact(fromParam)} – ${formatDateCompact(toParam)}` : `Through ${formatDateCompact(toParam)}`}
        </button>
      </div>

      {fromCashPnl && (
        <div className="notice notice-warning" style={{ marginBottom: '16px' }}>
          <span>Activity detail is accrual and may not match the cash-basis figure.</span>
          <button
            type="button"
            className="btn-link t-meta"
            onClick={() => setParams({ basis: null })}
          >
            Dismiss
          </button>
        </div>
      )}

      {error && (
        <div className="notice notice-danger" style={{ marginBottom: '16px' }} role="alert">
          <span>{error}</span>
          <button type="button" className="btn btn-sm" onClick={() => void loadLedger()}>
            Retry
          </button>
        </div>
      )}

      {/* Desktop Activity Table inside Card (44px rows, horizontal rules only) */}
      <div className="card activity-density hide-mobile">
        <div className="table-scroll">
          <table className="lt">
            <thead>
              <tr>
                <th className="col-date">Date</th>
                <th className="col-entry">Entry</th>
                <th>Description</th>
                <th style={{ width: '124px' }}>Ref</th>
                {showNativeCol && <th className="money col-money">Native</th>}
                <th className="money col-money">{isBankAccount ? 'Money in' : 'Debit'}</th>
                <th className="money col-money">{isBankAccount ? 'Money out' : 'Credit'}</th>
                <th className="money col-balance">Balance</th>
                {showReconciledCol && <th className="col-rec" title="Reconciled">Rec</th>}
              </tr>
            </thead>

            <tbody>
              {loading ? (
                Array.from({ length: 8 }).map((_, i) => (
                  <tr key={i}>
                    <td><span className="skel" style={{ width: '62px' }} /></td>
                    <td><span className="skel" style={{ width: '36px' }} /></td>
                    <td><span className="skel" style={{ width: '240px' }} /></td>
                    <td><span className="skel" style={{ width: '64px' }} /></td>
                    {showNativeCol && <td className="money"><span className="skel" style={{ width: '64px' }} /></td>}
                    <td className="money"><span className="skel" style={{ width: '76px' }} /></td>
                    <td className="money"><span className="skel" style={{ width: '76px' }} /></td>
                    <td className="money balance"><span className="skel" style={{ width: '88px' }} /></td>
                    {showReconciledCol && <td className="col-rec" />}
                  </tr>
                ))
              ) : isSingleAccount ? (
                <>
                  {fromParam && (
                    <tr className="lt-opening">
                      <td className="date muted">{formatDateCompact(fromParam)}</td>
                      <td />
                      <td>Opening balance</td>
                      <td />
                      {showNativeCol && <td className="money" />}
                      <td className="money" />
                      <td className="money" />
                      <td className="money balance">
                        <Figure
                          money={singleTotals.opening}
                          functionalCurrency={funcCurrency}
                          showCurrency
                          mode="signed"
                        />
                      </td>
                      {showReconciledCol && <td className="col-rec" />}
                    </tr>
                  )}

                  {filteredRows.length === 0 ? (
                    <tr>
                      <td colSpan={colCount} className="muted" style={{ padding: '32px 16px' }}>
                        {trimmedQ ? (
                          <>
                            No activity matches &ldquo;{queryParam}&rdquo;.{' '}
                            <button
                              type="button"
                              className="btn-link"
                              onClick={() => setParams({ q: null })}
                            >
                              Clear search
                            </button>
                          </>
                        ) : (
                          <>
                            No posted activity for this account in this period.{' '}
                            <Link to={`${base}/transactions/entries?new=1`}>
                              Post an entry
                            </Link>
                          </>
                        )}
                      </td>
                    </tr>
                  ) : (
                    filteredRows.slice(0, visibleCount).map((r, i) => {
                      const isExpanded = expandedLineId === r.line_id;
                      const fullEntry = entryCache[r.entry_id];
                      const showCcy = i === 0 && !fromParam;
                      return (
                        <Fragment key={r.line_id}>
                          <tr
                            aria-selected={isExpanded}
                            style={{ cursor: 'pointer' }}
                            onClick={() => void toggleExpand(r)}
                          >
                            <td className="date muted">{formatDateCompact(r.entry_date)}</td>
                            <td className="mono muted">
                              <span style={{ display: 'inline-flex', alignItems: 'center', gap: '4px' }}>
                                <IconChevron
                                  size={13}
                                  style={{
                                    transform: isExpanded ? 'rotate(0deg)' : 'rotate(-90deg)',
                                  }}
                                />
                                #{r.entry_number}
                              </span>
                            </td>
                            <td>
                              <div className="truncate" style={{ maxWidth: '480px', fontWeight: 500 }}>
                                {r.description}
                                {r.is_adjusting && (
                                  <span className="tag" style={{ marginLeft: '8px' }}>
                                    Adjusting
                                  </span>
                                )}
                              </div>
                            </td>
                            <td className="mono muted truncate" style={{ maxWidth: '124px' }}>
                              {r.reference ?? ''}
                            </td>
                            {showNativeCol && (
                              <td className="money muted">
                                {r.native.currency !== funcCurrency ? (
                                  <Figure
                                    money={r.native}
                                    functionalCurrency={funcCurrency}
                                    showCurrency
                                    mode="unsigned"
                                  />
                                ) : null}
                              </td>
                            )}
                            <td className="money">
                              {r.direction === 'debit' ? (
                                <Figure
                                  money={r.functional}
                                  functionalCurrency={funcCurrency}
                                  showCurrency={showCcy}
                                  mode="unsigned"
                                />
                              ) : null}
                            </td>
                            <td className="money">
                              {r.direction === 'credit' ? (
                                <Figure
                                  money={r.functional}
                                  functionalCurrency={funcCurrency}
                                  showCurrency={showCcy}
                                  mode="unsigned"
                                />
                              ) : null}
                            </td>
                            <td className="money balance">
                              <Figure
                                money={r.trueBalance}
                                functionalCurrency={funcCurrency}
                                showCurrency={showCcy}
                                mode="signed"
                              />
                            </td>
                            {showReconciledCol && (
                              <td className="col-rec text-positive" title={r.reconciled ? 'Reconciled' : ''}>
                                {r.reconciled ? <IconTie size={14} tied /> : ''}
                              </td>
                            )}
                          </tr>

                          {isExpanded && (
                            <tr>
                              <td colSpan={colCount} style={{ background: 'var(--subtle)', padding: '14px 20px' }}>
                                {entryLoadingId === r.entry_id ? (
                                  <span className="t-meta muted">Loading full entry…</span>
                                ) : fullEntry ? (
                                  <div>
                                    <div
                                      style={{
                                        display: 'flex',
                                        justifyContent: 'space-between',
                                        alignItems: 'baseline',
                                        marginBottom: '10px',
                                      }}
                                    >
                                      <span className="t-meta">
                                        Entry #{fullEntry.entry_number} &middot; {formatDateLong(fullEntry.entry_date)}
                                        {fullEntry.posted_by ? ` · Posted by ${fullEntry.posted_by}` : ''}
                                      </span>
                                      <Link
                                        to={`${base}/transactions/entries?q=${encodeURIComponent(`#${fullEntry.entry_number}`)}`}
                                        className="t-meta"
                                      >
                                        Open in Journal entries &rarr;
                                      </Link>
                                    </div>
                                    <div style={{ background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 'var(--r-control)', overflow: 'clip' }}>
                                      <table className="lt dense">
                                        <tbody>
                                          {fullEntry.lines.map((ln) => (
                                            <tr key={ln.line_no}>
                                              <td className="mono muted col-code">{ln.account_code}</td>
                                              <td className={ln.direction === 'credit' ? 'je-credit-indent' : ''}>
                                                {ln.account_name}
                                                {ln.memo && <span className="t-meta muted"> — {ln.memo}</span>}
                                              </td>
                                              <td className="money col-money">
                                                {ln.direction === 'debit' ? (
                                                  <Figure money={ln.functional} functionalCurrency={funcCurrency} mode="unsigned" />
                                                ) : null}
                                              </td>
                                              <td className="money col-money">
                                                {ln.direction === 'credit' ? (
                                                  <Figure money={ln.functional} functionalCurrency={funcCurrency} mode="unsigned" />
                                                ) : null}
                                              </td>
                                            </tr>
                                          ))}
                                        </tbody>
                                      </table>
                                    </div>
                                  </div>
                                ) : (
                                  <span className="t-meta muted">Entry details unavailable.</span>
                                )}
                              </td>
                            </tr>
                          )}
                        </Fragment>
                      );
                    })
                  )}
                </>
              ) : groupedAll.length === 0 ? (
                <tr>
                  <td colSpan={colCount} className="muted" style={{ padding: '32px 16px' }}>
                    No posted activity in this period.
                  </td>
                </tr>
              ) : (
                groupedAll.map((grp) => (
                  <Fragment key={grp.code}>
                    <tr className="lt-section">
                      <td colSpan={colCount}>
                        <button
                          type="button"
                          className="btn-link"
                          style={{ color: 'var(--ink)' }}
                          onClick={() => setParams({ account: grp.code })}
                        >
                          <span className="mono muted" style={{ marginRight: '8px' }}>
                            {grp.code}
                          </span>
                          {grp.name}
                        </button>
                      </td>
                    </tr>
                    {fromParam && (
                      <tr className="lt-opening">
                        <td className="date muted">{formatDateCompact(fromParam)}</td>
                        <td />
                        <td>Opening balance</td>
                        <td />
                        {showNativeCol && <td className="money" />}
                        <td className="money" />
                        <td className="money" />
                        <td className="money balance">
                          <Figure money={grp.opening} functionalCurrency={funcCurrency} showCurrency mode="signed" />
                        </td>
                      </tr>
                    )}
                    {grp.rows.map((r) => (
                      <tr key={r.line_id}>
                        <td className="date muted">{formatDateCompact(r.entry_date)}</td>
                        <td className="mono muted">#{r.entry_number}</td>
                        <td className="truncate" style={{ maxWidth: '480px', fontWeight: 500 }}>{r.description}</td>
                        <td className="mono muted">{r.reference ?? ''}</td>
                        {showNativeCol && (
                          <td className="money muted">
                            {r.native.currency !== funcCurrency ? (
                              <Figure money={r.native} functionalCurrency={funcCurrency} showCurrency mode="unsigned" />
                            ) : null}
                          </td>
                        )}
                        <td className="money">
                          {r.direction === 'debit' ? (
                            <Figure money={r.functional} functionalCurrency={funcCurrency} mode="unsigned" />
                          ) : null}
                        </td>
                        <td className="money">
                          {r.direction === 'credit' ? (
                            <Figure money={r.functional} functionalCurrency={funcCurrency} mode="unsigned" />
                          ) : null}
                        </td>
                        <td className="money balance">
                          <Figure money={r.trueBalance} functionalCurrency={funcCurrency} mode="signed" />
                        </td>
                      </tr>
                    ))}
                    <tr className="lt-subtotal">
                      <td />
                      <td />
                      <td className="t-meta muted">Closing · {grp.code} {grp.name}</td>
                      <td />
                      {showNativeCol && <td className="money" />}
                      <td className="money" />
                      <td className="money" />
                      <td className="money balance">
                        <Figure money={grp.closing} functionalCurrency={funcCurrency} showCurrency mode="signed" />
                      </td>
                    </tr>
                  </Fragment>
                ))
              )}
            </tbody>

            {!loading && isSingleAccount && (
              <tfoot>
                <tr>
                  <td />
                  <td colSpan={3}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
                      <span className="num">
                        {trimmedQ
                          ? `Filtered: ${formatCount(filteredRows.length)} of ${formatCount(enrichedRows.length)}`
                          : `${formatCount(filteredRows.length)} ${filteredRows.length === 1 ? 'posting' : 'postings'}`}
                      </span>
                      {!trimmedQ && tbClosing && (
                        singleTotals.tiesToTB ? (
                          <span className="proof-badge">
                            <IconTie size={14} tied />
                            <span>Ties to trial balance</span>
                          </span>
                        ) : (
                          <span className="proof-badge proof-badge-fail">
                            <IconTie size={14} tied={false} />
                            <span>Trial balance variance</span>
                          </span>
                        )
                      )}
                    </div>
                  </td>
                  {showNativeCol && <td className="money" />}
                  <td className="money">
                    <Figure money={singleTotals.debits} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                  </td>
                  <td className="money">
                    <Figure money={singleTotals.credits} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                  </td>
                  <td className={`money balance ${singleTotals.tiesToTB ? 'lt-proven' : ''}`}>
                    <Figure money={singleTotals.final} functionalCurrency={funcCurrency} showCurrency mode="signed" />
                  </td>
                  {showReconciledCol && <td className="col-rec" />}
                </tr>
              </tfoot>
            )}
          </table>
        </div>
      </div>

      {filteredRows.length > visibleCount && (
        <div style={{ marginTop: '14px' }}>
          <button
            type="button"
            className="btn"
            onClick={() => setVisibleCount((c) => c + PAGE_SIZE)}
          >
            Load next {PAGE_SIZE} rows ({formatCount(filteredRows.length - visibleCount)} remaining)
          </button>
        </div>
      )}

      {/* Mobile Two-Line 60px Rows inside Card */}
      <div className="card show-mobile">
        {loading ? (
          <div style={{ padding: '16px', display: 'flex', flexDirection: 'column', gap: '10px' }}>
            <span className="skel" style={{ width: '100%', height: '24px' }} />
            <span className="skel" style={{ width: '100%', height: '24px' }} />
          </div>
        ) : error ? null : (
          <>
            {isSingleAccount && fromParam && (
              <div className="mobile-row" style={{ background: 'var(--subtle)', cursor: 'default' }}>
                <span className="mobile-row-left">
                  <span style={{ fontWeight: 500, color: 'var(--ink-2)' }}>Opening balance</span>
                  <span className="t-meta muted date">{formatDateCompact(fromParam)}</span>
                </span>
                <span className="mobile-row-right">
                  <span className="num" style={{ fontWeight: 600 }}>
                    <Figure money={singleTotals.opening} functionalCurrency={funcCurrency} showCurrency mode="signed" />
                  </span>
                </span>
              </div>
            )}

            {filteredRows.length === 0 ? (
              <div className="muted" style={{ padding: '24px 16px' }}>
                No posted activity in this period.
              </div>
            ) : (
              filteredRows.slice(0, visibleCount).map((r) => {
                const isExpanded = expandedLineId === r.line_id;
                const fullEntry = entryCache[r.entry_id];
                return (
                  <Fragment key={r.line_id}>
                    <button
                      type="button"
                      className="mobile-row"
                      aria-expanded={isExpanded}
                      onClick={() => void toggleExpand(r)}
                    >
                      <span className="mobile-row-left">
                        <span className="truncate" style={{ fontWeight: 500 }}>{r.description}</span>
                        <span className="t-meta muted">
                          <span className="date">{formatDateCompact(r.entry_date)}</span> &middot;{' '}
                          <span className="mono">#{r.entry_number}</span>
                        </span>
                      </span>
                      <span className="mobile-row-right">
                        <span className="num" style={{ fontWeight: 500 }}>
                          <Figure
                            money={signedEffectMoney(r)}
                            functionalCurrency={funcCurrency}
                            showCurrency
                            mode="signed"
                            showPlus
                          />
                        </span>
                        <span className="t-meta muted num">
                          Bal <Figure money={r.trueBalance} functionalCurrency={funcCurrency} mode="signed" />
                        </span>
                      </span>
                    </button>
                    {isExpanded && (
                      <div style={{ background: 'var(--subtle)', padding: '12px 16px', borderBottom: '1px solid var(--border)' }}>
                        {entryLoadingId === r.entry_id ? (
                          <span className="t-meta muted">Loading entry…</span>
                        ) : fullEntry ? (
                          <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
                            {fullEntry.lines.map((ln) => (
                              <div
                                key={ln.line_no}
                                style={{ display: 'flex', justifyContent: 'space-between', gap: '8px', fontSize: '12px' }}
                              >
                                <span className="truncate">
                                  <span className="mono muted">{ln.account_code}</span> {ln.account_name}
                                </span>
                                <span className="num" style={{ flexShrink: 0 }}>
                                  {ln.direction === 'debit' ? 'Dr ' : 'Cr '}
                                  <Figure money={ln.functional} functionalCurrency={funcCurrency} mode="unsigned" />
                                </span>
                              </div>
                            ))}
                          </div>
                        ) : null}
                      </div>
                    )}
                  </Fragment>
                );
              })
            )}

            {isSingleAccount && (
              <div
                className="mobile-row"
                style={{ background: 'var(--subtle)', borderTop: 'var(--rule-sum)', cursor: 'default' }}
              >
                <span className="mobile-row-left">
                  <span style={{ fontWeight: 600 }}>Closing balance</span>
                  {!trimmedQ && tbClosing && singleTotals.tiesToTB && (
                    <span className="proof-badge">
                      <IconTie size={13} tied />
                      <span>Ties to trial balance</span>
                    </span>
                  )}
                </span>
                <span className="mobile-row-right">
                  <span className="num" style={{ fontWeight: 600 }}>
                    <Figure money={singleTotals.final} functionalCurrency={funcCurrency} showCurrency mode="signed" />
                  </span>
                </span>
              </div>
            )}
          </>
        )}
      </div>

      <BottomSheet
        open={mobileFilterOpen}
        onClose={() => setMobileFilterOpen(false)}
        ariaLabel="Filter date range and search"
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <div className="t-card">Filter activity</div>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, 1fr)', gap: '8px' }}>
            {PRESETS.map((p) => (
              <button
                key={p.id}
                type="button"
                className="btn btn-sm"
                onClick={() => {
                  applyPreset(p.id);
                  setMobileFilterOpen(false);
                }}
              >
                {p.label}
              </button>
            ))}
          </div>
          <div className="field">
            <label className="field-label">From</label>
            <input type="date" className="input date" value={fromParam} onChange={(e) => setParams({ from: e.target.value })} />
          </div>
          <div className="field">
            <label className="field-label">To</label>
            <input type="date" className="input date" value={toParam} onChange={(e) => setParams({ to: e.target.value || today })} />
          </div>
          <div className="field">
            <label className="field-label">Search</label>
            <input
              type="search"
              className="input"
              placeholder="Description, #entry, ref…"
              value={queryParam}
              onChange={(e) => setParams({ q: e.target.value || null })}
            />
          </div>
          <button type="button" className="btn btn-primary" onClick={() => setMobileFilterOpen(false)}>
            Done
          </button>
        </div>
      </BottomSheet>
    </div>
  );
}
