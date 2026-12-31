import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { useParams, useSearchParams } from 'react-router-dom';
import { AccountPicker } from '../components/AccountPicker';
import { CopyButton } from '../components/CopyButton';
import { Drawer } from '../components/Drawer';
import { Figure } from '../components/Figure';
import { IconPeriodLock, IconReconcile, IconTie } from '../components/Icons';
import { Segmented } from '../components/Segmented';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import { formatDateCompact, formatDateLong, todayISO } from '../lib/dates';
import { formatCount, moneyFromMinor } from '../lib/money';
import type { Account, AuditEvent, GeneralLedgerRow, PeriodLock, Reconciliation } from '../lib/types';

type CloseSubTab = 'periods' | 'reconciliations';

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

function formatCheckLabel(raw: string): string {
  const map: Record<string, string> = {
    audit_hash_chain: 'Audit hash chain',
    double_entry_balance: 'Double-entry balance',
    intercompany_pairs: 'Intercompany pairs',
  };
  if (map[raw]) return map[raw];
  const words = raw.replace(/_/g, ' ');
  return words ? words.charAt(0).toUpperCase() + words.slice(1) : '';
}

export function ClosePage({ mode = 'close' }: { mode?: 'close' | 'audit' }) {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const { entities, can, verifyState, runVerify } = useApp();

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const canLock = can('period:lock');
  const canReopen = can('period:reopen');
  const canReconcile = can('reconcile:write');

  const rawTab = searchParams.get('tab');
  const subTab: CloseSubTab = rawTab === 'reconciliations' ? 'reconciliations' : 'periods';

  const setSubTab = (next: CloseSubTab) => {
    setSearchParams(next === 'periods' ? {} : { tab: next }, { replace: true });
  };

  const [locks, setLocks] = useState<PeriodLock[]>([]);
  const [recons, setRecons] = useState<Reconciliation[]>([]);
  const [events, setEvents] = useState<AuditEvent[]>([]);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  // Lock 480px Drawer
  const [lockOpen, setLockOpen] = useState(false);
  const [lockThrough, setLockThrough] = useState(todayISO());
  const [lockMode, setLockMode] = useState<'soft_close' | 'hard_close'>('soft_close');
  const [lockReason, setLockReason] = useState('');
  const [reopeningId, setReopeningId] = useState<string | null>(null);
  const [reopenReason, setReopenReason] = useState('');

  // Reconciliation 480px Drawer & worksheet
  const [reconStartOpen, setReconStartOpen] = useState(false);
  const [reconAcct, setReconAcct] = useState('1000');
  const [reconStartDate, setReconStartDate] = useState('');
  const [reconEndDate, setReconEndDate] = useState(todayISO());
  const [reconOpening, setReconOpening] = useState('0.00');
  const [reconEnding, setReconEnding] = useState('');

  const [activeDraft, setActiveDraft] = useState<Reconciliation | null>(null);
  const [draftLines, setDraftLines] = useState<GeneralLedgerRow[]>([]);
  const [checkedLineIds, setCheckedLineIds] = useState<Record<string, boolean>>({});
  const [busy, setBusy] = useState(false);

  const headerBtn = useMemo(() => {
    if (mode === 'audit') {
      return (
        <button type="button" className="btn btn-primary" disabled={verifyState.loading} onClick={() => void runVerify()}>
          {verifyState.loading ? 'Verifying…' : 'Verify chain'}
        </button>
      );
    }
    if (subTab === 'periods' && canLock) {
      return (
        <button type="button" className="btn btn-primary" onClick={() => setLockOpen(true)}>
          Close a period
        </button>
      );
    }
    if (subTab === 'reconciliations' && canReconcile && !activeDraft) {
      return (
        <button type="button" className="btn btn-primary" onClick={() => setReconStartOpen(true)}>
          Start reconciliation
        </button>
      );
    }
    return null;
  }, [mode, subTab, canLock, canReconcile, activeDraft, verifyState.loading, runVerify]);
  usePageHeader(headerBtn);

  const load = useCallback(async () => {
    if (!entitySlug) return;
    setLoading(true);
    setError(null);
    try {
      const [lockList, reconList, eventList, acctList] = await Promise.all([
        api.listPeriodLocks(entitySlug, false),
        api.listReconciliations(entitySlug),
        api.listAuditLog(entitySlug, 50),
        api.listAccounts(entitySlug, false),
      ]);
      setLocks(lockList);
      setRecons(reconList);
      setEvents(eventList);
      setAccounts(acctList);
      const firstBank = acctList.find((a) => a.sub_type === 'bank')?.code ?? '1000';
      setReconAcct(firstBank);
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Failed to load accounting status');
    } finally {
      setLoading(false);
    }
  }, [entitySlug]);

  useEffect(() => {
    void load();
  }, [load]);

  const activeLocks = useMemo(() => locks.filter((l) => !l.reopened_at), [locks]);
  const today = useMemo(() => todayISO(), []);
  const yearNum = parseInt(today.slice(0, 4), 10);

  const monthCells = useMemo(() => {
    return MONTHS.map((label, idx) => {
      const monthEnd = `${yearNum}-${String(idx + 1).padStart(2, '0')}-28`;
      const hard = activeLocks.some((l) => l.mode === 'hard_close' && l.lock_through_date >= monthEnd);
      const soft = activeLocks.some((l) => l.lock_through_date >= monthEnd);
      return {
        label,
        state: hard ? ('hard' as const) : soft ? ('soft' as const) : ('open' as const),
      };
    });
  }, [activeLocks, yearNum]);

  const handleLock = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await api.lockPeriod(entitySlug, {
        through_date: lockThrough,
        mode: lockMode,
        reason: lockReason.trim() || 'Period closed',
      });
      setLockOpen(false);
      setLockReason('');
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not close period');
    } finally {
      setBusy(false);
    }
  };

  const handleReopen = async (lockId: string) => {
    if (!reopenReason.trim()) return;
    setBusy(true);
    setError(null);
    try {
      await api.reopenPeriod(entitySlug, lockId, reopenReason.trim());
      setReopeningId(null);
      setReopenReason('');
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not reopen period');
    } finally {
      setBusy(false);
    }
  };

  const openWorksheet = async (r: Reconciliation) => {
    setActiveDraft(r);
    setCheckedLineIds({});
    try {
      const rows = await api.generalLedger(entitySlug, {
        account: r.account_code,
        to: r.statement_end_date,
      });
      setDraftLines(rows.filter((x) => !x.reconciled));
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not load uncleared ledger lines');
    }
  };

  const handleStartRecon = async (e: FormEvent) => {
    e.preventDefault();
    if (!reconStartDate || !reconEndDate || !reconEnding.trim()) return;
    setBusy(true);
    setError(null);
    try {
      const created = await api.startReconciliation(entitySlug, {
        account_code: reconAcct,
        statement_start_date: reconStartDate,
        statement_end_date: reconEndDate,
        statement_opening: reconOpening.trim() || '0.00',
        statement_ending: reconEnding.trim(),
      });
      setReconStartOpen(false);
      await load();
      await openWorksheet(created);
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not start reconciliation');
    } finally {
      setBusy(false);
    }
  };

  const worksheetTotals = useMemo(() => {
    if (!activeDraft) return null;
    const acct = accounts.find((a) => a.code === activeDraft.account_code);
    const creditNormal = acct?.account_type === 'liability' || acct?.account_type === 'equity';
    let clearedDelta = 0;
    for (const ln of draftLines) {
      if (!checkedLineIds[ln.line_id]) continue;
      const amt = ln.functional.amount_minor;
      if (creditNormal) {
        clearedDelta += ln.direction === 'credit' ? amt : -amt;
      } else {
        clearedDelta += ln.direction === 'debit' ? amt : -amt;
      }
    }
    const opening = activeDraft.statement_opening.amount_minor;
    const ending = activeDraft.statement_ending.amount_minor;
    const clearedTotal = opening + clearedDelta;
    const variance = ending - clearedTotal;
    return {
      opening: moneyFromMinor(opening, funcCurrency),
      clearedDelta: moneyFromMinor(clearedDelta, funcCurrency),
      clearedTotal: moneyFromMinor(clearedTotal, funcCurrency),
      ending: moneyFromMinor(ending, funcCurrency),
      variance: moneyFromMinor(variance, funcCurrency),
      varianceMinor: variance,
    };
  }, [activeDraft, accounts, draftLines, checkedLineIds, funcCurrency]);

  const handleFinalize = async () => {
    if (!activeDraft || !worksheetTotals || worksheetTotals.varianceMinor !== 0) return;
    setBusy(true);
    setError(null);
    try {
      const ids = Object.entries(checkedLineIds)
        .filter(([, v]) => v)
        .map(([k]) => k);
      await api.finalizeReconciliation(entitySlug, activeDraft.id, ids);
      setActiveDraft(null);
      setDraftLines([]);
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not finalize reconciliation');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="wrap-table">
      {mode === 'close' && !activeDraft && (
        <div className="filter-bar">
          <Segmented
            options={[
              { value: 'periods', label: 'Month-end close' },
              {
                value: 'reconciliations',
                label: 'Reconciliations',
                count: recons.filter((r) => r.status === 'draft').length,
              },
            ]}
            value={subTab}
            onChange={(v) => {
              setActiveDraft(null);
              setSubTab(v);
            }}
            variant="pill"
            ariaLabel="Close and reconciliation views"
          />
        </div>
      )}

      {error && (
        <div className="notice notice-danger" style={{ marginBottom: '16px' }} role="alert">
          <span>{error}</span>
          <button type="button" className="btn btn-sm" onClick={() => void load()}>
            Retry
          </button>
        </div>
      )}

      {/* 1. Month-end close */}
      {mode === 'close' && subTab === 'periods' && (
        <>
          <div className="card period-months" aria-label={`${yearNum} monthly close status`}>
            {monthCells.map((m) => (
              <div
                key={m.label}
                className={`period-month ${m.state === 'hard' ? 'period-month-hard' : m.state === 'soft' ? 'period-month-soft' : ''}`}
              >
                <span className="t-meta">{m.label}</span>
                <span
                  className={`t-meta ${
                    m.state === 'hard' ? 'text-positive' : m.state === 'soft' ? 'muted' : 'whisper'
                  }`}
                >
                  {m.state === 'hard' ? 'Locked' : m.state === 'soft' ? 'Soft-closed' : 'Open'}
                </span>
              </div>
            ))}
          </div>

          <div className="card dense">
            <div className="table-scroll">
              <table className="lt">
                <thead>
                  <tr>
                    <th style={{ position: 'static', width: '140px' }}>Through</th>
                    <th style={{ position: 'static', width: '120px' }}>Mode</th>
                    <th style={{ position: 'static' }}>Reason</th>
                    <th style={{ position: 'static', width: '110px' }}>State</th>
                    <th style={{ position: 'static', width: '130px' }} />
                  </tr>
                </thead>
                <tbody>
                  {loading ? (
                    <tr><td colSpan={5}><span className="skel" style={{ width: '100%' }} /></td></tr>
                  ) : locks.length === 0 ? (
                    <tr><td colSpan={5} className="muted" style={{ padding: '24px 16px' }}>No periods closed yet.</td></tr>
                  ) : (
                    locks.map((l) => (
                      <tr key={l.id}>
                        <td className="date">{formatDateLong(l.lock_through_date)}</td>
                        <td className="t-meta">{l.mode === 'hard_close' ? 'Hard close' : 'Soft close'}</td>
                        <td>
                          {l.reason}
                          {l.reopen_reason && <div className="t-meta muted">Reopened: {l.reopen_reason}</div>}
                        </td>
                        <td>
                          <span className={`tag ${l.reopened_at ? '' : 'tag-positive'}`}>
                            {l.reopened_at ? 'Reopened' : 'Active'}
                          </span>
                        </td>
                        <td style={{ textAlign: 'right' }}>
                          {!l.reopened_at && canReopen && (
                            reopeningId === l.id ? (
                              <div style={{ display: 'inline-flex', gap: '6px' }}>
                                <input
                                  className="input"
                                  style={{ width: '140px', height: '28px' }}
                                  placeholder="Reason"
                                  value={reopenReason}
                                  onChange={(e) => setReopenReason(e.target.value)}
                                />
                                <button type="button" className="btn btn-sm btn-danger-solid" onClick={() => void handleReopen(l.id)}>
                                  Confirm
                                </button>
                              </div>
                            ) : (
                              <button type="button" className="btn-link t-meta muted" onClick={() => setReopeningId(l.id)}>
                                Reopen
                              </button>
                            )
                          )}
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </div>
        </>
      )}

      {/* 2. Reconciliations */}
      {mode === 'close' && subTab === 'reconciliations' && (
        activeDraft && worksheetTotals ? (
          <>
            <div className="card recon-strip">
              <div className="recon-eq">
                <div>
                  <div className="t-meta">Account {activeDraft.account_code}</div>
                  <div className="t-meta muted">
                    {formatDateLong(activeDraft.statement_start_date)} &ndash; {formatDateLong(activeDraft.statement_end_date)}
                  </div>
                </div>
                <div>
                  <div className="t-meta muted">Opening</div>
                  <div className="num" style={{ fontWeight: 600 }}>
                    <Figure money={worksheetTotals.opening} functionalCurrency={funcCurrency} showCurrency mode="statement" />
                  </div>
                </div>
                <span className="muted">+</span>
                <div>
                  <div className="t-meta muted">Cleared</div>
                  <div className="num" style={{ fontWeight: 600 }}>
                    <Figure money={worksheetTotals.clearedDelta} functionalCurrency={funcCurrency} mode="statement" />
                  </div>
                </div>
                <span className="muted">=</span>
                <div>
                  <div className="t-meta muted">Statement ending</div>
                  <div className="num" style={{ fontWeight: 600 }}>
                    <Figure money={worksheetTotals.ending} functionalCurrency={funcCurrency} showCurrency mode="statement" />
                  </div>
                </div>
                <div>
                  <div className="t-meta muted">Variance</div>
                  <div className={`num ${worksheetTotals.varianceMinor === 0 ? 'text-positive' : 'text-warning'}`} style={{ fontWeight: 600 }}>
                    {worksheetTotals.varianceMinor === 0 ? (
                      <span className="proof-badge">
                        <IconTie size={14} tied />
                        <span>$0.00</span>
                      </span>
                    ) : (
                      <Figure money={worksheetTotals.variance} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                    )}
                  </div>
                </div>
              </div>

              <div style={{ display: 'flex', gap: '8px' }}>
                <button type="button" className="btn" onClick={() => setActiveDraft(null)}>
                  Back
                </button>
                <button
                  type="button"
                  className="btn btn-primary"
                  disabled={worksheetTotals.varianceMinor !== 0 || busy}
                  onClick={() => void handleFinalize()}
                >
                  {busy ? 'Finalizing…' : 'Finalize reconciliation'}
                </button>
              </div>
            </div>

            <div className="card dense">
              <div className="table-scroll">
                <table className="lt">
                  <thead>
                    <tr>
                      <th style={{ width: '44px' }} />
                      <th className="col-date">Date</th>
                      <th className="col-entry">Entry</th>
                      <th>Description</th>
                      <th className="money col-money">Debit</th>
                      <th className="money col-money">Credit</th>
                    </tr>
                  </thead>
                  <tbody>
                    {draftLines.length === 0 ? (
                      <tr><td colSpan={6} className="muted" style={{ padding: '24px 16px' }}>No uncleared ledger lines through {formatDateLong(activeDraft.statement_end_date)}.</td></tr>
                    ) : (
                      draftLines.map((ln) => {
                        const checked = Boolean(checkedLineIds[ln.line_id]);
                        return (
                          <tr
                            key={ln.line_id}
                            aria-selected={checked}
                            style={{ cursor: 'pointer' }}
                            onClick={() =>
                              setCheckedLineIds((prev) => ({ ...prev, [ln.line_id]: !prev[ln.line_id] }))
                            }
                          >
                            <td style={{ textAlign: 'center' }} onClick={(e) => e.stopPropagation()}>
                              <input
                                type="checkbox"
                                checked={checked}
                                onChange={(e) =>
                                  setCheckedLineIds((prev) => ({ ...prev, [ln.line_id]: e.target.checked }))
                                }
                              />
                            </td>
                            <td className="date muted">{formatDateCompact(ln.entry_date)}</td>
                            <td className="mono muted">#{ln.entry_number}</td>
                            <td>{ln.description}</td>
                            <td className="money">
                              {ln.direction === 'debit' ? <Figure money={ln.functional} functionalCurrency={funcCurrency} mode="unsigned" /> : null}
                            </td>
                            <td className="money">
                              {ln.direction === 'credit' ? <Figure money={ln.functional} functionalCurrency={funcCurrency} mode="unsigned" /> : null}
                            </td>
                          </tr>
                        );
                      })
                    )}
                  </tbody>
                </table>
              </div>
            </div>
          </>
        ) : (
          <div className="card dense">
            <div className="table-scroll">
              <table className="lt">
                <thead>
                  <tr>
                    <th style={{ position: 'static', width: '96px' }}>Account</th>
                    <th style={{ position: 'static' }}>Statement period</th>
                    <th className="money col-balance" style={{ position: 'static' }}>Statement ending</th>
                    <th style={{ position: 'static', width: '132px' }}>Status</th>
                    <th style={{ position: 'static', width: '100px' }} />
                  </tr>
                </thead>
                <tbody>
                  {loading ? (
                    <tr><td colSpan={5}><span className="skel" style={{ width: '100%' }} /></td></tr>
                  ) : recons.length === 0 ? (
                    <tr><td colSpan={5} className="muted" style={{ padding: '24px 16px' }}>No statement reconciliations recorded yet.</td></tr>
                  ) : (
                    recons.map((r, i) => (
                      <tr key={r.id}>
                        <td className="mono">{r.account_code}</td>
                        <td className="date">
                          {formatDateLong(r.statement_start_date)} &ndash; {formatDateLong(r.statement_end_date)}
                        </td>
                        <td className="money">
                          <Figure money={r.statement_ending} functionalCurrency={funcCurrency} showCurrency={i === 0} mode="statement" />
                        </td>
                        <td>
                          {r.status === 'draft' ? (
                            <span className="tag tag-accent">In progress</span>
                          ) : (
                            <span className="tag tag-positive">
                              <IconTie size={12} tied />
                              <span>Finalized</span>
                            </span>
                          )}
                        </td>
                        <td style={{ textAlign: 'right' }}>
                          {r.status === 'draft' && canReconcile && (
                            <button type="button" className="btn-link t-meta" onClick={() => void openWorksheet(r)}>
                              Resume
                            </button>
                          )}
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </div>
        )
      )}

      {/* 3. Audit log */}
      {mode === 'audit' && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '20px' }}>
          <section className="card card-pad dense" aria-label="Cryptographic integrity checks">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: '14px', flexWrap: 'wrap', gap: '8px' }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
                <h2 className="t-card">Ledger integrity</h2>
                {verifyState.report && (
                  verifyState.report.healthy ? (
                    <span className="proof-badge">
                      <IconTie size={14} tied />
                      <span>Books verified ({formatCount(verifyState.report.audit_rows)} events)</span>
                    </span>
                  ) : (
                    <span className="proof-badge proof-badge-fail">
                      <IconTie size={14} tied={false} />
                      <span>Audit check failed</span>
                    </span>
                  )
                )}
              </div>
              {verifyState.report && (
                <div style={{ display: 'inline-flex', alignItems: 'center', gap: '8px' }}>
                  <span className="t-meta muted">Head hash</span>
                  <code className="mono">{verifyState.report.audit_head_hash.slice(0, 16)}</code>
                  <CopyButton value={verifyState.report.audit_head_hash} label="Copy" />
                </div>
              )}
            </div>

            <div className="table-scroll">
              <table className="lt">
                <thead>
                  <tr>
                    <th style={{ position: 'static', width: '220px' }}>Check</th>
                    <th style={{ position: 'static', width: '96px' }}>Status</th>
                    <th style={{ position: 'static' }}>Detail</th>
                  </tr>
                </thead>
                <tbody>
                  {verifyState.report?.checks.map((c) => (
                    <tr key={c.name}>
                      <td style={{ fontWeight: 500 }}>{formatCheckLabel(c.name)}</td>
                      <td>
                        <span className={`tag ${c.status === 'pass' ? 'tag-positive' : 'tag-danger'}`}>
                          {c.status === 'pass' ? 'Pass' : 'Failed'}
                        </span>
                      </td>
                      <td className="t-meta muted">{c.detail}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>

          <section className="card card-pad dense" aria-label="Audit event log">
            <h2 className="t-card" style={{ marginBottom: '14px' }}>
              Recent events for {currentEntity?.legal_name ?? entitySlug}
            </h2>
            <div className="table-scroll">
              <table className="lt">
                <thead>
                  <tr>
                    <th style={{ position: 'static', width: '64px' }}>Seq</th>
                    <th style={{ position: 'static', width: '176px' }}>Action</th>
                    <th style={{ position: 'static', width: '148px' }}>Actor</th>
                    <th style={{ position: 'static' }}>Resource</th>
                    <th style={{ position: 'static', width: '148px' }}>Row hash</th>
                  </tr>
                </thead>
                <tbody>
                  {events.map((ev) => (
                    <tr key={ev.id}>
                      <td className="mono muted">{ev.seq}</td>
                      <td className="mono">{ev.action}</td>
                      <td className="t-meta muted">{ev.actor_label || ev.actor_id}</td>
                      <td className="mono muted">{ev.resource_type} {ev.resource_id.slice(0, 12)}</td>
                      <td className="mono muted">{ev.row_hash.slice(0, 12)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
        </div>
      )}

      {/* 480px Drawer: Close a period */}
      <Drawer
        open={lockOpen}
        onClose={() => setLockOpen(false)}
        title="Close accounting period"
        icon={<IconPeriodLock size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setLockOpen(false)}>
              Cancel
            </button>
            <button type="submit" form="obk-lock-form" className="btn btn-primary" disabled={busy}>
              {busy ? 'Locking…' : 'Lock period'}
            </button>
          </>
        }
      >
        <form id="obk-lock-form" onSubmit={handleLock} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <div className="field">
            <label className="field-label">Close through</label>
            <input type="date" className="input date" required value={lockThrough} onChange={(e) => setLockThrough(e.target.value)} />
          </div>
          <div className="field">
            <label className="field-label">Mode</label>
            <select className="select" value={lockMode} onChange={(e) => setLockMode(e.target.value as 'soft_close' | 'hard_close')}>
              <option value="soft_close">Soft close (adjusting entries allowed)</option>
              <option value="hard_close">Hard close (immutable)</option>
            </select>
          </div>
          <div className="field">
            <label className="field-label">Audit reason</label>
            <input className="input" placeholder="Monthly books reviewed" value={lockReason} onChange={(e) => setLockReason(e.target.value)} />
          </div>
        </form>
      </Drawer>

      {/* 480px Drawer: Start reconciliation */}
      <Drawer
        open={reconStartOpen}
        onClose={() => setReconStartOpen(false)}
        title="Start reconciliation"
        icon={<IconReconcile size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setReconStartOpen(false)}>
              Cancel
            </button>
            <button type="submit" form="obk-recon-form" className="btn btn-primary" disabled={busy}>
              {busy ? 'Starting…' : 'Start'}
            </button>
          </>
        }
      >
        <form id="obk-recon-form" onSubmit={handleStartRecon} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <div className="field">
            <label className="field-label">Account</label>
            <AccountPicker accounts={accounts} value={reconAcct} onChange={setReconAcct} />
          </div>
          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">Statement start</label>
              <input type="date" className="input date" required value={reconStartDate} onChange={(e) => setReconStartDate(e.target.value)} />
            </div>
            <div className="field">
              <label className="field-label">Statement end</label>
              <input type="date" className="input date" required value={reconEndDate} onChange={(e) => setReconEndDate(e.target.value)} />
            </div>
          </div>
          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">Opening balance</label>
              <input className="input num" value={reconOpening} onChange={(e) => setReconOpening(e.target.value)} style={{ textAlign: 'right' }} />
            </div>
            <div className="field">
              <label className="field-label">Ending balance</label>
              <input className="input num" required placeholder="0.00" value={reconEnding} onChange={(e) => setReconEnding(e.target.value)} style={{ textAlign: 'right' }} />
            </div>
          </div>
        </form>
      </Drawer>
    </div>
  );
}
