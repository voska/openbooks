import { Fragment, useCallback, useEffect, useMemo, useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { AccountPicker } from '../components/AccountPicker';
import { Drawer } from '../components/Drawer';
import { Figure } from '../components/Figure';
import { IconJournal, IconPlus, IconTie, IconX } from '../components/Icons';
import { ProofInline } from '../components/Proof';
import { Segmented } from '../components/Segmented';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import { formatDateCompact, todayISO } from '../lib/dates';
import { formatCount, moneyFromMinor } from '../lib/money';
import type { Account, EntryPreview, JournalEntry, PostEntryInput } from '../lib/types';

interface ComposerLine {
  key: string;
  account_code: string;
  debit: string;
  credit: string;
  currency: string;
  fx_rate: string;
  memo: string;
}

function makeIdemKey(): string {
  const rand =
    typeof crypto !== 'undefined' && 'randomUUID' in crypto
      ? crypto.randomUUID()
      : `${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
  return `web:${rand}`;
}

export function JournalPage() {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const { entities, can } = useApp();

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const canPost = can('entry:post');
  const canPostAdjusting = can('entry:post_adjusting');
  const canPropose = can('entry:propose');
  const canReverse = can('entry:reverse');

  const queryParam = searchParams.get('q') ?? '';
  const fromDate = searchParams.get('from') ?? '';
  const toDate = searchParams.get('to') ?? '';
  const viewMode: 'lines' | 'compact' = searchParams.get('view') === 'compact' ? 'compact' : 'lines';

  const setParam = useCallback(
    (k: string, v: string | null) => {
      setSearchParams(
        (prev) => {
          const p = new URLSearchParams(prev);
          if (v === null || v === '') p.delete(k);
          else p.set(k, v);
          return p;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const [entries, setEntries] = useState<JournalEntry[]>([]);
  const [total, setTotal] = useState(0);
  const [nextCursor, setNextCursor] = useState('');
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [reversingId, setReversingId] = useState<string | null>(null);
  const [reverseDate, setReverseDate] = useState('');
  const [reverseReason, setReverseReason] = useState('');
  const [reverseBusy, setReverseBusy] = useState(false);

  // 720px Native <dialog> Composer Drawer (§6)
  const [composerOpen, setComposerOpen] = useState(false);
  const [idemKey, setIdemKey] = useState('');
  const [entryDate, setEntryDate] = useState(todayISO());
  const [description, setDescription] = useState('');
  const [reference, setReference] = useState('');
  const [isAdjusting, setIsAdjusting] = useState(false);
  const [lines, setLines] = useState<ComposerLine[]>([]);
  const [preview, setPreview] = useState<EntryPreview | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [posting, setPosting] = useState(false);
  const [composerError, setComposerError] = useState<string | null>(null);

  const adjustingOnly = canPostAdjusting && !canPost;

  const openComposer = useCallback(() => {
    setComposerOpen(true);
    setIdemKey(makeIdemKey());
    setEntryDate(todayISO());
    setDescription('');
    setReference('');
    setIsAdjusting(adjustingOnly);
    setLines([
      { key: '1', account_code: '', debit: '', credit: '', currency: funcCurrency, fx_rate: '', memo: '' },
      { key: '2', account_code: '', debit: '', credit: '', currency: funcCurrency, fx_rate: '', memo: '' },
    ]);
    setPreview(null);
    setComposerError(null);
  }, [funcCurrency, adjustingOnly]);

  const headerBtn = useMemo(
    () =>
      canPost || canPostAdjusting || canPropose ? (
        <button type="button" className="btn btn-primary" onClick={openComposer}>
          <IconPlus size={15} />
          <span>New entry</span>
        </button>
      ) : null,
    [canPost, canPostAdjusting, canPropose, openComposer],
  );
  usePageHeader(headerBtn, loading ? '' : `${formatCount(total)} entries`);

  useEffect(() => {
    if (searchParams.get('new') === '1' && (canPost || canPostAdjusting || canPropose)) {
      openComposer();
      setParam('new', null);
    }
  }, [searchParams, canPost, canPostAdjusting, canPropose, openComposer, setParam]);

  useEffect(() => {
    if (!entitySlug) return;
    api.listAccounts(entitySlug, false).then(setAccounts).catch(() => {});
  }, [entitySlug]);

  const fetchEntries = useCallback(
    async (cursor = '') => {
      if (!entitySlug) return;
      if (cursor) {
        setLoadingMore(true);
      } else {
        setLoading(true);
      }
      setError(null);
      try {
        const page = await api.listEntries(entitySlug, {
          q: queryParam.trim() || undefined,
          from: fromDate || undefined,
          to: toDate || undefined,
          cursor: cursor || undefined,
          limit: 50,
        });
        setEntries((prev) => (cursor ? [...prev, ...page.entries] : page.entries));
        setTotal(page.total);
        setNextCursor(page.next_cursor ?? '');
      } catch (err) {
        setError(err instanceof ApiError ? err.detail : 'Failed to load journal entries');
      } finally {
        setLoading(false);
        setLoadingMore(false);
      }
    },
    [entitySlug, queryParam, fromDate, toDate],
  );

  useEffect(() => {
    const t = window.setTimeout(() => void fetchEntries(''), 180);
    return () => window.clearTimeout(t);
  }, [fetchEntries]);

  const composerPayload = useMemo<PostEntryInput | null>(() => {
    if (!composerOpen) return null;
    const builtLines: PostEntryInput['lines'] = [];
    for (const ln of lines) {
      const dr = ln.debit.trim();
      const cr = ln.credit.trim();
      if (!ln.account_code) continue;
      if (dr && !cr) {
        builtLines.push({
          account_code: ln.account_code,
          direction: 'debit',
          amount: dr,
          currency: ln.currency || funcCurrency,
          fx_rate: ln.fx_rate.trim() || undefined,
          memo: ln.memo.trim() || undefined,
        });
      } else if (cr && !dr) {
        builtLines.push({
          account_code: ln.account_code,
          direction: 'credit',
          amount: cr,
          currency: ln.currency || funcCurrency,
          fx_rate: ln.fx_rate.trim() || undefined,
          memo: ln.memo.trim() || undefined,
        });
      }
    }
    if (builtLines.length < 2) return null;
    return {
      entry_date: entryDate,
      description: description.trim() || 'Draft journal entry',
      reference: reference.trim() || undefined,
      is_adjusting: adjustingOnly || isAdjusting || undefined,
      idempotency_key: idemKey,
      lines: builtLines,
    };
  }, [composerOpen, lines, entryDate, description, reference, adjustingOnly, isAdjusting, idemKey, funcCurrency]);

  useEffect(() => {
    if (!composerPayload || !entitySlug) {
      setPreview(null);
      setPreviewLoading(false);
      return;
    }
    const ctrl = new AbortController();
    setPreviewLoading(true);
    const t = window.setTimeout(() => {
      api
        .previewEntry(entitySlug, composerPayload, ctrl.signal)
        .then((p) => {
          setPreview(p);
          setComposerError(null);
        })
        .catch((err) => {
          if (err?.name === 'AbortError') return;
          setPreview(null);
          setComposerError(err instanceof ApiError ? err.detail : 'Preview failed');
        })
        .finally(() => setPreviewLoading(false));
    }, 220);
    return () => {
      window.clearTimeout(t);
      ctrl.abort();
    };
  }, [composerPayload, entitySlug]);

  const canSubmitPost = Boolean(
    composerPayload &&
      description.trim() &&
      preview &&
      preview.balanced &&
      !preview.period_locked &&
      !posting &&
      !previewLoading,
  );

  const handleSubmitEntry = async (mode: 'post' | 'propose') => {
    if (!composerPayload || !description.trim()) return;
    setPosting(true);
    setComposerError(null);
    try {
      if (mode === 'post') {
        await api.postEntry(entitySlug, composerPayload);
      } else {
        await api.proposeEntry(entitySlug, composerPayload);
      }
      setComposerOpen(false);
      await fetchEntries('');
    } catch (err) {
      setComposerError(err instanceof ApiError ? err.detail : 'Could not save entry');
    } finally {
      setPosting(false);
    }
  };

  const handleReverse = async (entryId: string) => {
    setReverseBusy(true);
    try {
      await api.reverseEntry(entitySlug, entryId, {
        reverse_date: reverseDate || todayISO(),
        reason: reverseReason.trim() || 'Reversed in web UI',
      });
      setReversingId(null);
      setReverseReason('');
      await fetchEntries('');
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not reverse entry');
    } finally {
      setReverseBusy(false);
    }
  };

  const base = `/e/${encodeURIComponent(entitySlug)}`;
  const isFiltered = Boolean(queryParam.trim() || fromDate || toDate || nextCursor);

  const loadedTotals = useMemo(() => {
    let dr = 0;
    let cr = 0;
    for (const e of entries) {
      for (const ln of e.lines) {
        if (ln.direction === 'debit') dr += ln.functional.amount_minor;
        else cr += ln.functional.amount_minor;
      }
    }
    return {
      debits: moneyFromMinor(dr, funcCurrency),
      credits: moneyFromMinor(cr, funcCurrency),
      balanced: dr === cr,
    };
  }, [entries, funcCurrency]);

  return (
    <div className="wrap-table">
      <div className="filter-bar">
        <div className="hide-mobile">
          <Segmented
            options={[
              { value: 'lines', label: 'Lines' },
              { value: 'compact', label: 'Compact' },
            ]}
            value={viewMode}
            onChange={(v) => setParam('view', v === 'lines' ? null : v)}
            variant="pill"
            ariaLabel="Journal view mode"
          />
        </div>

        <input
          type="search"
          className="input mobile-search-full"
          aria-label="Search journal entries"
          placeholder="Search journal entries"
          value={queryParam}
          onChange={(e) => setParam('q', e.target.value)}
          style={{ width: '250px' }}
        />

        <input
          type="date"
          className="input date hide-mobile"
          aria-label="From date"
          value={fromDate}
          onChange={(e) => setParam('from', e.target.value)}
          style={{ width: '142px' }}
        />
        <span className="t-meta muted hide-mobile">&ndash;</span>
        <input
          type="date"
          className="input date hide-mobile"
          aria-label="To date"
          value={toDate}
          onChange={(e) => setParam('to', e.target.value)}
          style={{ width: '142px' }}
        />

        {(queryParam || fromDate || toDate) && (
          <button
            type="button"
            className="btn btn-sm"
            onClick={() => setSearchParams({}, { replace: true })}
          >
            Clear
          </button>
        )}
      </div>

      {error && (
        <div className="notice notice-danger" style={{ marginBottom: '16px' }} role="alert">
          <span>{error}</span>
          <button type="button" className="btn btn-sm" onClick={() => void fetchEntries('')}>
            Retry
          </button>
        </div>
      )}

      {/* Desktop Journal Register Card (44px rows, horizontal rules between entries only) */}
      <div className="card activity-density hide-mobile">
        <div className="table-scroll">
          <table className="lt">
            <thead>
              <tr>
                <th className="col-entry">Entry</th>
                <th className="col-date">Date</th>
                <th>Account / Description</th>
                {viewMode === 'lines' ? (
                  <>
                    <th className="money col-money">Debit</th>
                    <th className="money col-money">Credit</th>
                  </>
                ) : (
                  <th className="money col-money">Amount</th>
                )}
              </tr>
            </thead>

            <tbody>
              {loading ? (
                Array.from({ length: 6 }).map((_, i) => (
                  <tr key={i}>
                    <td><span className="skel" style={{ width: '36px' }} /></td>
                    <td><span className="skel" style={{ width: '62px' }} /></td>
                    <td><span className="skel" style={{ width: '260px' }} /></td>
                    <td className="money"><span className="skel" style={{ width: '76px' }} /></td>
                    {viewMode === 'lines' && <td className="money"><span className="skel" style={{ width: '76px' }} /></td>}
                  </tr>
                ))
              ) : entries.length === 0 ? (
                <tr>
                  <td colSpan={viewMode === 'lines' ? 5 : 4} className="muted" style={{ padding: '32px 16px' }}>
                    No journal entries found.
                  </td>
                </tr>
              ) : viewMode === 'compact' ? (
                entries.map((entry, idx) => {
                  const totalDr = entry.lines
                    .filter((l) => l.direction === 'debit')
                    .reduce((s, l) => s + l.functional.amount_minor, 0);
                  return (
                    <tr key={entry.id}>
                      <td className="mono muted">#{entry.entry_number}</td>
                      <td className="date muted">{formatDateCompact(entry.entry_date)}</td>
                      <td>
                        <span style={{ fontWeight: 500 }}>{entry.description}</span>
                        {entry.reference && (
                          <span className="mono muted" style={{ marginLeft: '8px' }}>
                            {entry.reference}
                          </span>
                        )}
                        {entry.is_adjusting && <span className="tag" style={{ marginLeft: '8px' }}>Adjusting</span>}
                      </td>
                      <td className="money">
                        <Figure
                          money={moneyFromMinor(totalDr, funcCurrency)}
                          functionalCurrency={funcCurrency}
                          showCurrency={idx === 0}
                          mode="unsigned"
                        />
                      </td>
                    </tr>
                  );
                })
              ) : (
                entries.map((entry, entryIdx) => {
                  const isReversing = reversingId === entry.id;
                  return (
                    <Fragment key={entry.id}>
                      <tr className="je-head-row">
                        <td className="mono muted">#{entry.entry_number}</td>
                        <td className="date muted">{formatDateCompact(entry.entry_date)}</td>
                        <td colSpan={3}>
                          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: '12px' }}>
                            <div style={{ display: 'flex', alignItems: 'center', gap: '8px', minWidth: 0 }}>
                              <span className="truncate">{entry.description}</span>
                              {entry.reference && <span className="mono muted">{entry.reference}</span>}
                              {entry.is_adjusting && <span className="tag">Adjusting</span>}
                              {entry.reverses_entry_id && <span className="tag">Reversal</span>}
                            </div>
                            {canReverse && !entry.reverses_entry_id && !isReversing && (
                              <button
                                type="button"
                                className="btn-link t-meta muted row-hover-action"
                                aria-label={`Reverse entry #${entry.entry_number}`}
                                onClick={() => {
                                  setReversingId(entry.id);
                                  setReverseDate(todayISO());
                                  setReverseReason('');
                                }}
                              >
                                Reverse
                              </button>
                            )}
                          </div>
                        </td>
                      </tr>

                      {isReversing && (
                        <tr>
                          <td colSpan={5} style={{ background: 'var(--subtle)', padding: '12px 16px' }}>
                            <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                              <span className="t-meta" style={{ fontWeight: 600 }}>Reverse #{entry.entry_number}</span>
                              <input
                                type="date"
                                className="input date"
                                value={reverseDate}
                                onChange={(e) => setReverseDate(e.target.value)}
                                style={{ width: '146px' }}
                              />
                              <input
                                type="text"
                                className="input"
                                placeholder="Reason for reversal"
                                value={reverseReason}
                                onChange={(e) => setReverseReason(e.target.value)}
                                style={{ width: '240px' }}
                              />
                              <button
                                type="button"
                                className="btn btn-danger-solid btn-sm"
                                disabled={reverseBusy}
                                onClick={() => void handleReverse(entry.id)}
                              >
                                {reverseBusy ? 'Reversing…' : 'Confirm reversal'}
                              </button>
                              <button
                                type="button"
                                className="btn btn-sm"
                                onClick={() => setReversingId(null)}
                              >
                                Cancel
                              </button>
                            </div>
                          </td>
                        </tr>
                      )}

                      {entry.lines.map((ln, lineIdx) => (
                        <tr
                          key={`${entry.id}-${ln.line_no}`}
                          className={
                            lineIdx === entry.lines.length - 1 ? 'je-line-last' : 'je-line-row'
                          }
                        >
                          <td />
                          <td className="mono muted">
                            <Link
                              to={`${base}/transactions/activity?account=${encodeURIComponent(ln.account_code)}`}
                              style={{ color: 'var(--ink-2)' }}
                            >
                              {ln.account_code}
                            </Link>
                          </td>
                          <td className={ln.direction === 'credit' ? 'je-credit-indent' : ''}>
                            <Link
                              to={`${base}/transactions/activity?account=${encodeURIComponent(ln.account_code)}`}
                              style={{ color: 'var(--ink)' }}
                            >
                              {ln.account_name}
                            </Link>
                            {ln.memo && ln.memo !== entry.description && (
                              <span className="t-meta muted"> — {ln.memo}</span>
                            )}
                          </td>
                          <td className="money">
                            {ln.direction === 'debit' ? (
                              <Figure
                                money={ln.functional}
                                functionalCurrency={funcCurrency}
                                showCurrency={entryIdx === 0 && lineIdx === 0}
                                mode="unsigned"
                              />
                            ) : null}
                          </td>
                          <td className="money">
                            {ln.direction === 'credit' ? (
                              <Figure
                                money={ln.functional}
                                functionalCurrency={funcCurrency}
                                showCurrency={entryIdx === 0 && lineIdx === 1}
                                mode="unsigned"
                              />
                            ) : null}
                          </td>
                        </tr>
                      ))}
                    </Fragment>
                  );
                })
              )}
            </tbody>

            {!loading && entries.length > 0 && viewMode === 'lines' && (
              <tfoot>
                <tr>
                  <td colSpan={3}>
                    <span style={{ marginRight: '10px' }}>
                      {isFiltered
                        ? `Loaded ${formatCount(entries.length)} of ${formatCount(total)}`
                        : `${formatCount(entries.length)} entries`}
                    </span>
                    {!isFiltered && loadedTotals.balanced && (
                      <span className="proof-badge">
                        <IconTie size={14} tied />
                        <span>Balanced</span>
                      </span>
                    )}
                  </td>
                  <td className={`money ${!isFiltered && loadedTotals.balanced ? 'lt-proven' : ''}`}>
                    <Figure money={loadedTotals.debits} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                  </td>
                  <td className={`money ${!isFiltered && loadedTotals.balanced ? 'lt-proven' : ''}`}>
                    <Figure money={loadedTotals.credits} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                  </td>
                </tr>
              </tfoot>
            )}
          </table>
        </div>
      </div>

      {/* Mobile 390px Journal Entries Card List (Blocker #2 — every amount visible, one line per account) */}
      <div className="card show-mobile">
        {loading ? (
          <div style={{ padding: '16px', display: 'flex', flexDirection: 'column', gap: '10px' }}>
            <span className="skel" style={{ width: '100%', height: '24px' }} />
            <span className="skel" style={{ width: '100%', height: '24px' }} />
          </div>
        ) : entries.length === 0 ? (
          <div className="muted" style={{ padding: '24px 16px' }}>
            No journal entries found.
          </div>
        ) : (
          entries.map((entry) => {
            const totalDr = entry.lines
              .filter((l) => l.direction === 'debit')
              .reduce((s, l) => s + l.functional.amount_minor, 0);
            const isReversing = reversingId === entry.id;
            return (
              <div key={entry.id} className="mobile-je-entry">
                <div style={{ display: 'flex', alignItems: 'baseline', justifyContent: 'space-between', gap: '10px' }}>
                  <span className="truncate" style={{ fontWeight: 600 }}>
                    {entry.description}
                  </span>
                  <span className="num" style={{ fontWeight: 600, flexShrink: 0 }}>
                    <Figure
                      money={moneyFromMinor(totalDr, funcCurrency)}
                      functionalCurrency={funcCurrency}
                      showCurrency
                      mode="unsigned"
                    />
                  </span>
                </div>

                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: '8px' }}>
                  <span className="t-meta muted">
                    <span className="date">{formatDateCompact(entry.entry_date)}</span> &middot;{' '}
                    <span className="mono">#{entry.entry_number}</span>
                    {entry.is_adjusting ? ' · Adjusting' : ''}
                    {entry.reverses_entry_id ? ' · Reversal' : ''}
                  </span>
                  {canReverse && !entry.reverses_entry_id && !isReversing && (
                    <button
                      type="button"
                      className="btn-link t-meta muted"
                      style={{ color: 'var(--ink-2)' }}
                      onClick={() => {
                        setReversingId(entry.id);
                        setReverseDate(todayISO());
                        setReverseReason('');
                      }}
                    >
                      Reverse
                    </button>
                  )}
                </div>

                {isReversing && (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: '8px', background: 'var(--subtle)', padding: '10px', borderRadius: 'var(--r-control)' }}>
                    <input
                      type="date"
                      className="input date"
                      value={reverseDate}
                      onChange={(e) => setReverseDate(e.target.value)}
                    />
                    <input
                      type="text"
                      className="input"
                      placeholder="Reason for reversal"
                      value={reverseReason}
                      onChange={(e) => setReverseReason(e.target.value)}
                    />
                    <div style={{ display: 'flex', gap: '8px' }}>
                      <button
                        type="button"
                        className="btn btn-danger-solid btn-sm"
                        style={{ flex: 1 }}
                        disabled={reverseBusy}
                        onClick={() => void handleReverse(entry.id)}
                      >
                        {reverseBusy ? 'Reversing…' : 'Confirm reversal'}
                      </button>
                      <button
                        type="button"
                        className="btn btn-sm"
                        onClick={() => setReversingId(null)}
                      >
                        Cancel
                      </button>
                    </div>
                  </div>
                )}

                <div className="mobile-je-lines">
                  {entry.lines.map((ln) => (
                    <div key={`${entry.id}-${ln.line_no}`} className="mobile-je-line">
                      <span className="truncate" style={{ color: 'var(--ink-2)' }}>
                        {ln.account_name}
                      </span>
                      <span className="num" style={{ flexShrink: 0, fontWeight: 500 }}>
                        <span className="t-meta muted" style={{ marginRight: '4px' }}>
                          {ln.direction === 'debit' ? 'Dr' : 'Cr'}
                        </span>
                        <Figure
                          money={ln.functional}
                          functionalCurrency={funcCurrency}
                          showCurrency
                          mode="unsigned"
                        />
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            );
          })
        )}
      </div>

      {nextCursor && (
        <div style={{ marginTop: '14px' }}>
          <button
            type="button"
            className="btn"
            disabled={loadingMore}
            onClick={() => void fetchEntries(nextCursor)}
          >
            {loadingMore ? 'Loading…' : 'Load older entries'}
          </button>
        </div>
      )}

      {/* 720px Native <dialog> Journal Composer Drawer (§6) */}
      <Drawer
        open={composerOpen}
        onClose={() => setComposerOpen(false)}
        title="New journal entry"
        icon={<IconJournal size={18} />}
        size={720}
        footer={
          <>
            <div style={{ display: 'flex', alignItems: 'center', gap: '12px', flexWrap: 'wrap' }}>
              {preview ? (
                <>
                  <span className="t-meta num">
                    Dr <Figure money={preview.total_debit} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                  </span>
                  <span className="t-meta num">
                    Cr <Figure money={preview.total_credit} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                  </span>
                  <ProofInline
                    proven={preview.balanced && !preview.period_locked}
                    loading={previewLoading}
                    label="Balanced"
                    outByMinor={preview.total_debit.amount_minor - preview.total_credit.amount_minor}
                    currency={funcCurrency}
                    failText={preview.period_locked ? 'Period locked' : undefined}
                  />
                </>
              ) : (
                <span className="t-meta muted">Add at least two balanced lines</span>
              )}
            </div>
            <div style={{ display: 'flex', gap: '8px' }}>
              <button type="button" className="btn" onClick={() => setComposerOpen(false)}>
                Cancel
              </button>
              {canPost ? (
                <button
                  type="button"
                  className="btn btn-primary"
                  disabled={!canSubmitPost}
                  onClick={() => void handleSubmitEntry('post')}
                >
                  {posting ? 'Posting…' : 'Post entry'}
                </button>
              ) : canPostAdjusting ? (
                <button
                  type="button"
                  className="btn btn-primary"
                  disabled={!canSubmitPost}
                  onClick={() => void handleSubmitEntry('post')}
                >
                  {posting ? 'Posting…' : 'Post adjusting entry'}
                </button>
              ) : canPropose ? (
                <button
                  type="button"
                  className="btn btn-primary"
                  disabled={!canSubmitPost}
                  onClick={() => void handleSubmitEntry('propose')}
                >
                  {posting ? 'Submitting…' : 'Propose entry'}
                </button>
              ) : null}
            </div>
          </>
        }
      >
        {composerError && <div className="notice notice-danger">{composerError}</div>}

        <div className="drawer-form-grid-2">
          <div className="field">
            <label className="field-label">Date</label>
            <input type="date" className="input date" value={entryDate} onChange={(e) => setEntryDate(e.target.value)} />
          </div>
          <div className="field">
            <label className="field-label">Reference</label>
            <input
              type="text"
              className="input mono"
              placeholder="Optional ref"
              value={reference}
              onChange={(e) => setReference(e.target.value)}
            />
          </div>
        </div>

        <div className="field">
          <label className="field-label">Description</label>
          <input
            type="text"
            className="input"
            placeholder="e.g. Monthly depreciation or accrual"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </div>

        {canPostAdjusting && (
          <div className="field">
            <label style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', cursor: adjustingOnly ? 'default' : 'pointer' }}>
              <input
                type="checkbox"
                checked={adjustingOnly || isAdjusting}
                disabled={adjustingOnly}
                onChange={(e) => setIsAdjusting(e.target.checked)}
              />
              <span className="t-meta">Adjusting entry (AJE)</span>
            </label>
            {adjustingOnly && (
              <span className="t-meta muted" style={{ paddingLeft: '24px' }}>
                Your access lets you post adjusting entries.
              </span>
            )}
          </div>
        )}

        <div className="inset" style={{ padding: 0, overflow: 'visible' }}>
          <table className="lt dense">
            <thead>
              <tr>
                <th style={{ position: 'static', width: '240px' }}>Account</th>
                <th style={{ position: 'static' }}>Memo</th>
                <th className="money" style={{ position: 'static', width: '110px' }}>Debit</th>
                <th className="money" style={{ position: 'static', width: '110px' }}>Credit</th>
                <th style={{ position: 'static', width: '36px' }} />
              </tr>
            </thead>
            <tbody>
              {lines.map((ln, idx) => (
                <tr key={ln.key}>
                  <td style={{ padding: '6px 8px' }}>
                    <AccountPicker
                      accounts={accounts}
                      value={ln.account_code}
                      ariaLabel={`Line ${idx + 1} account`}
                      onChange={(code) =>
                        setLines((prev) =>
                          prev.map((x) => (x.key === ln.key ? { ...x, account_code: code } : x)),
                        )
                      }
                    />
                  </td>
                  <td style={{ padding: '6px 8px' }}>
                    <input
                      type="text"
                      className="input"
                      style={{ width: '100%' }}
                      placeholder="Optional memo"
                      value={ln.memo}
                      onChange={(e) =>
                        setLines((prev) =>
                          prev.map((x) => (x.key === ln.key ? { ...x, memo: e.target.value } : x)),
                        )
                      }
                    />
                  </td>
                  <td className="money" style={{ padding: '6px 8px' }}>
                    <input
                      type="text"
                      inputMode="decimal"
                      className="input num"
                      style={{ width: '100%', textAlign: 'right' }}
                      placeholder="0.00"
                      value={ln.debit}
                      onChange={(e) =>
                        setLines((prev) =>
                          prev.map((x) =>
                            x.key === ln.key ? { ...x, debit: e.target.value, credit: e.target.value ? '' : x.credit } : x,
                          ),
                        )
                      }
                    />
                  </td>
                  <td className="money" style={{ padding: '6px 8px' }}>
                    <input
                      type="text"
                      inputMode="decimal"
                      className="input num"
                      style={{ width: '100%', textAlign: 'right' }}
                      placeholder="0.00"
                      value={ln.credit}
                      onChange={(e) =>
                        setLines((prev) =>
                          prev.map((x) =>
                            x.key === ln.key ? { ...x, credit: e.target.value, debit: e.target.value ? '' : x.debit } : x,
                          ),
                        )
                      }
                    />
                  </td>
                  <td style={{ textAlign: 'center', padding: '4px' }}>
                    {lines.length > 2 && (
                      <button
                        type="button"
                        className="btn-ghost btn-sm"
                        aria-label="Remove line"
                        onClick={() => setLines((prev) => prev.filter((x) => x.key !== ln.key))}
                      >
                        <IconX size={13} />
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        <div>
          <button
            type="button"
            className="btn btn-sm"
            onClick={() =>
              setLines((prev) => [
                ...prev,
                {
                  key: String(Date.now()),
                  account_code: '',
                  debit: '',
                  credit: '',
                  currency: funcCurrency,
                  fx_rate: '',
                  memo: '',
                },
              ])
            }
          >
            + Add line
          </button>
        </div>
      </Drawer>
    </div>
  );
}
