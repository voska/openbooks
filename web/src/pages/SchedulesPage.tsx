import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { useParams, useSearchParams } from 'react-router-dom';
import { AccountPicker } from '../components/AccountPicker';
import { Drawer } from '../components/Drawer';
import { Figure } from '../components/Figure';
import { IconPlus, IconSchedule, IconTie } from '../components/Icons';
import { Segmented } from '../components/Segmented';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import { formatDateCompact, todayISO } from '../lib/dates';
import { formatCount } from '../lib/money';
import type { Account, Schedule, ScheduleRun } from '../lib/types';

type KindFilter = 'all' | Schedule['schedule_kind'];

function kindLabel(kind: Schedule['schedule_kind']): string {
  const map: Record<Schedule['schedule_kind'], string> = {
    prepaid: 'Prepaid',
    rev_rec: 'Deferred revenue',
    depreciation: 'Depreciation',
    recurring: 'Recurring',
  };
  return map[kind] ?? kind;
}

/** Suggest next YYYY-MM period key and month-end date from start_date + completed_periods. */
function suggestNextPeriod(startDate: string, completedPeriods: number): { periodKey: string; runDate: string } {
  const parts = startDate.split('-').map((n) => parseInt(n, 10));
  if (parts.length < 2 || Number.isNaN(parts[0]) || Number.isNaN(parts[1])) {
    const today = todayISO();
    return { periodKey: today.slice(0, 7), runDate: today };
  }
  const startMonthIndex = parts[0]! * 12 + (parts[1]! - 1) + completedPeriods;
  const year = Math.floor(startMonthIndex / 12);
  const month = (startMonthIndex % 12) + 1;
  const lastDay = new Date(Date.UTC(year, month, 0)).getUTCDate();
  const mm = String(month).padStart(2, '0');
  const dd = String(lastDay).padStart(2, '0');
  return { periodKey: `${year}-${mm}`, runDate: `${year}-${mm}-${dd}` };
}

export function SchedulesPage() {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const { entities, can } = useApp();

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const canWrite = can('entry:post');

  const [schedules, setSchedules] = useState<Schedule[]>([]);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [kindFilter, setKindFilter] = useState<KindFilter>('all');
  const [notice, setNotice] = useState<string | null>(null);

  // New Schedule Drawer (560px)
  const [creating, setCreating] = useState(false);
  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const [name, setName] = useState('');
  const [kind, setKind] = useState<Schedule['schedule_kind']>('prepaid');
  const [debitAccount, setDebitAccount] = useState('6100');
  const [creditAccount, setCreditAccount] = useState('1200');
  const [amount, setAmount] = useState('');
  const [totalPeriods, setTotalPeriods] = useState('12');
  const [startDate, setStartDate] = useState(todayISO().slice(0, 8) + '01');
  const [memo, setMemo] = useState('');

  // Run Period Drawer (480px)
  const [runningSchedule, setRunningSchedule] = useState<Schedule | null>(null);
  const [periodKey, setPeriodKey] = useState('');
  const [runDate, setRunDate] = useState(todayISO());
  const [runError, setRunError] = useState<string | null>(null);
  const [lastRun, setLastRun] = useState<ScheduleRun | null>(null);

  const openCreateDrawer = useCallback(() => {
    setFormError(null);
    setName('');
    setKind('prepaid');
    setAmount('');
    setTotalPeriods('12');
    setStartDate(todayISO().slice(0, 8) + '01');
    setMemo('');
    setCreating(true);
  }, []);

  useEffect(() => {
    if (searchParams.get('new') === '1' && canWrite) {
      openCreateDrawer();
      setSearchParams(
        (prev) => {
          const p = new URLSearchParams(prev);
          p.delete('new');
          return p;
        },
        { replace: true },
      );
    }
  }, [searchParams, canWrite, openCreateDrawer, setSearchParams]);

  const headerBtn = useMemo(() => {
    if (!canWrite) return null;
    return (
      <button type="button" className="btn btn-primary" onClick={openCreateDrawer}>
        <IconPlus size={15} />
        <span>New schedule</span>
      </button>
    );
  }, [canWrite, openCreateDrawer]);
  usePageHeader(headerBtn);

  const load = useCallback(async () => {
    if (!entitySlug) return;
    setLoading(true);
    setError(null);
    try {
      const [list, accts] = await Promise.all([
        api.listSchedules(entitySlug),
        api.listAccounts(entitySlug, false),
      ]);
      setSchedules(list);
      setAccounts(accts);
      // Pick sensible starter account defaults if present
      const prepaidAcct = accts.find((a) => a.sub_type === 'prepaid_expense' || a.code === '1200')?.code;
      const expAcct = accts.find((a) => a.code === '6100' || a.account_type === 'expense')?.code;
      if (expAcct) setDebitAccount(expAcct);
      if (prepaidAcct) setCreditAccount(prepaidAcct);
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Failed to load schedules');
    } finally {
      setLoading(false);
    }
  }, [entitySlug]);

  useEffect(() => {
    void load();
  }, [load]);

  const accountNameByCode = useMemo(() => {
    const m = new Map<string, string>();
    for (const a of accounts) m.set(a.code, a.name);
    return m;
  }, [accounts]);

  const filtered = useMemo(() => {
    if (kindFilter === 'all') return schedules;
    return schedules.filter((s) => s.schedule_kind === kindFilter);
  }, [schedules, kindFilter]);

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    const periods = parseInt(totalPeriods, 10);
    if (!name.trim() || !debitAccount || !creditAccount || !amount.trim() || !periods || periods < 1) {
      setFormError('All required schedule fields must be completed.');
      return;
    }
    setSaving(true);
    setFormError(null);
    try {
      await api.createSchedule(entitySlug, {
        name: name.trim(),
        schedule_kind: kind,
        debit_account_code: debitAccount,
        credit_account_code: creditAccount,
        currency: funcCurrency,
        total_amount: amount.trim(),
        total_periods: periods,
        start_date: startDate,
        memo: memo.trim() || undefined,
      });
      setCreating(false);
      setNotice(`Created ${kindLabel(kind).toLowerCase()} schedule "${name.trim()}".`);
      await load();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.detail : 'Could not create schedule');
    } finally {
      setSaving(false);
    }
  };

  const openRunDrawer = (sc: Schedule) => {
    const next = suggestNextPeriod(sc.start_date, sc.completed_periods);
    setPeriodKey(next.periodKey);
    setRunDate(next.runDate);
    setRunError(null);
    setLastRun(null);
    setRunningSchedule(sc);
  };

  const handleRunPeriod = async (e: FormEvent) => {
    e.preventDefault();
    if (!runningSchedule || !periodKey.trim() || !runDate) return;
    setSaving(true);
    setRunError(null);
    try {
      const res = await api.runSchedulePeriod(entitySlug, runningSchedule.id, {
        period_key: periodKey.trim(),
        run_date: runDate,
      });
      setLastRun(res);
      setNotice(
        `Posted period ${res.period_key} (${res.amount.currency} ${res.amount.amount}) for ${runningSchedule.name}.`,
      );
      await load();
    } catch (err) {
      setRunError(err instanceof ApiError ? err.detail : 'Could not run schedule period');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="wrap-table">
      <div className="filter-bar">
        <Segmented
          options={[
            { value: 'all', label: 'All' },
            { value: 'prepaid', label: 'Prepaid' },
            { value: 'rev_rec', label: 'Deferred revenue' },
            { value: 'depreciation', label: 'Depreciation' },
            { value: 'recurring', label: 'Recurring' },
          ]}
          value={kindFilter}
          onChange={setKindFilter}
          variant="pill"
          ariaLabel="Filter schedules by kind"
        />
        <div className="filter-bar-spacer hide-mobile" />
        {!loading && (
          <span className="t-meta muted">
            {formatCount(filtered.length)} {filtered.length === 1 ? 'schedule' : 'schedules'}
          </span>
        )}
      </div>

      {error && (
        <div className="notice notice-danger" style={{ marginBottom: '16px' }} role="alert">
          <span>{error}</span>
          <button type="button" className="btn btn-sm" onClick={() => void load()}>
            Retry
          </button>
        </div>
      )}
      {notice && (
        <div className="notice notice-positive" style={{ marginBottom: '16px' }}>
          <span>{notice}</span>
          <button type="button" className="btn-link t-meta" onClick={() => setNotice(null)}>
            Dismiss
          </button>
        </div>
      )}

      {/* Desktop Table inside Card */}
      <div className="card hide-mobile">
        <div className="table-scroll">
          <table className="lt">
            <thead>
              <tr>
                <th>Schedule</th>
                <th style={{ width: '132px' }}>Type</th>
                <th style={{ width: '250px' }}>Accounts</th>
                <th className="money col-money">Total</th>
                <th style={{ width: '148px' }}>Progress</th>
                <th style={{ width: '132px' }}>Status</th>
                <th style={{ width: '116px' }} />
              </tr>
            </thead>
            <tbody>
              {loading ? (
                Array.from({ length: 4 }).map((_, i) => (
                  <tr key={i}>
                    <td colSpan={7}><span className="skel" style={{ width: '100%' }} /></td>
                  </tr>
                ))
              ) : filtered.length === 0 ? (
                <tr>
                  <td colSpan={7} style={{ padding: '36px 16px' }}>
                    <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-start', gap: '10px' }}>
                      <span className="muted">
                        No amortization, deferred revenue, depreciation, or recurring schedules yet.
                      </span>
                      {canWrite && (
                        <button type="button" className="btn btn-sm" onClick={openCreateDrawer}>
                          <IconPlus size={14} />
                          <span>New schedule</span>
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              ) : (
                filtered.map((sc, i) => {
                  const done = sc.completed_periods >= sc.total_periods || sc.status === 'completed';
                  const pct = Math.min(
                    100,
                    sc.total_periods > 0 ? Math.round((sc.completed_periods / sc.total_periods) * 100) : 0,
                  );
                  return (
                    <tr key={sc.id}>
                      <td>
                        <div className="truncate" style={{ fontWeight: 500 }}>{sc.name}</div>
                        <div className="t-meta muted">
                          Starts {formatDateCompact(sc.start_date)}
                          {sc.memo ? ` · ${sc.memo}` : ''}
                        </div>
                      </td>
                      <td>
                        <span className="tag">{kindLabel(sc.schedule_kind)}</span>
                      </td>
                      <td className="t-meta">
                        <div className="truncate">
                          <span className="mono">{sc.debit_account_code}</span>{' '}
                          {accountNameByCode.get(sc.debit_account_code) ?? ''}
                        </div>
                        <div className="t-meta muted truncate">
                          &rarr; <span className="mono">{sc.credit_account_code}</span>{' '}
                          {accountNameByCode.get(sc.credit_account_code) ?? ''}
                        </div>
                      </td>
                      <td className="money balance">
                        <Figure
                          money={sc.total_amount}
                          functionalCurrency={funcCurrency}
                          showCurrency={i === 0}
                          mode="signed"
                        />
                        {sc.schedule_kind === 'recurring' && (
                          <span className="t-meta muted" style={{ marginLeft: '4px' }}>/mo</span>
                        )}
                      </td>
                      <td>
                        <div style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
                          <span className="t-meta num">
                            {formatCount(sc.completed_periods)} / {formatCount(sc.total_periods)} periods
                          </span>
                          <div className="progress-track" aria-hidden="true">
                            <div className="progress-fill" style={{ width: `${pct}%` }} />
                          </div>
                        </div>
                      </td>
                      <td>
                        {done ? (
                          <span className="tag tag-positive">Completed</span>
                        ) : sc.due_periods > 0 ? (
                          <span className="tag tag-warning">
                            {formatCount(sc.due_periods)} {sc.due_periods === 1 ? 'period' : 'periods'} due
                          </span>
                        ) : (
                          <span className="tag">On track</span>
                        )}
                      </td>
                      <td style={{ textAlign: 'right' }}>
                        {canWrite && !done && (
                          <button
                            type="button"
                            className="btn btn-sm"
                            onClick={() => openRunDrawer(sc)}
                          >
                            Run period
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>
      </div>

      {/* Mobile Cards */}
      <div className="card show-mobile">
        {loading ? (
          <div style={{ padding: '16px' }}>
            <span className="skel" style={{ width: '100%', height: '24px' }} />
          </div>
        ) : filtered.length === 0 ? (
          <div className="muted" style={{ padding: '24px 16px' }}>
            No schedules in this view.
          </div>
        ) : (
          filtered.map((sc) => {
            const done = sc.completed_periods >= sc.total_periods || sc.status === 'completed';
            return (
              <div key={sc.id} className="mobile-row" style={{ cursor: 'default' }}>
                <div className="mobile-row-left">
                  <span className="truncate" style={{ fontWeight: 500 }}>{sc.name}</span>
                  <span className="t-meta muted">
                    {kindLabel(sc.schedule_kind)} &middot; {sc.completed_periods}/{sc.total_periods} periods
                    {!done && sc.due_periods > 0 && (
                      <>
                        {' '}
                        &middot;{' '}
                        <span className="tag tag-warning">
                          {sc.due_periods} due
                        </span>
                      </>
                    )}
                  </span>
                </div>
                <div className="mobile-row-right">
                  <span className="num" style={{ fontWeight: 600 }}>
                    <Figure money={sc.total_amount} functionalCurrency={funcCurrency} showCurrency mode="signed" />
                  </span>
                  {canWrite && !done && (
                    <button type="button" className="btn-link t-meta" onClick={() => openRunDrawer(sc)}>
                      Run period
                    </button>
                  )}
                </div>
              </div>
            );
          })
        )}
      </div>

      {/* 560px New Schedule Drawer */}
      <Drawer
        open={creating}
        onClose={() => setCreating(false)}
        title="New schedule"
        subtitle="Spread a cost or revenue evenly over time"
        icon={<IconSchedule size={18} />}
        size={560}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setCreating(false)}>
              Cancel
            </button>
            <button
              type="submit"
              form="obk-schedule-form"
              className="btn btn-primary"
              disabled={saving}
            >
              {saving ? 'Creating…' : 'Create schedule'}
            </button>
          </>
        }
      >
        <form id="obk-schedule-form" onSubmit={handleCreate} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          {formError && (
            <div className="notice notice-danger" role="alert">
              {formError}
            </div>
          )}

          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">Schedule name</label>
              <input
                className="input"
                required
                placeholder="Annual Figma Enterprise prepaid"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </div>
            <div className="field">
              <label className="field-label">Kind</label>
              <select
                className="select"
                value={kind}
                onChange={(e) => setKind(e.target.value as Schedule['schedule_kind'])}
              >
                <option value="prepaid">Prepaid amortization</option>
                <option value="rev_rec">Deferred revenue (rev-rec)</option>
                <option value="depreciation">Fixed-asset depreciation</option>
                <option value="recurring">Recurring journal entry</option>
              </select>
            </div>
          </div>

          <div className="field">
            <label className="field-label">Debit account</label>
            <AccountPicker accounts={accounts} value={debitAccount} onChange={setDebitAccount} />
          </div>

          <div className="field">
            <label className="field-label">Credit account</label>
            <AccountPicker accounts={accounts} value={creditAccount} onChange={setCreditAccount} />
          </div>

          <div className="drawer-form-grid-3">
            <div className="field">
              <label className="field-label">
                {kind === 'recurring' ? `Per-period (${funcCurrency})` : `Total (${funcCurrency})`}
              </label>
              <input
                className="input num"
                required
                inputMode="decimal"
                placeholder="1200.00"
                style={{ textAlign: 'right' }}
                value={amount}
                onChange={(e) => setAmount(e.target.value)}
              />
            </div>
            <div className="field">
              <label className="field-label">Periods</label>
              <input
                type="number"
                min={1}
                max={360}
                className="input num"
                required
                value={totalPeriods}
                onChange={(e) => setTotalPeriods(e.target.value)}
              />
            </div>
            <div className="field">
              <label className="field-label">Start date</label>
              <input
                type="date"
                className="input date"
                required
                value={startDate}
                onChange={(e) => setStartDate(e.target.value)}
              />
            </div>
          </div>

          <div className="field">
            <label className="field-label">Memo (optional)</label>
            <input
              className="input"
              placeholder="Straight-line over 12 months"
              value={memo}
              onChange={(e) => setMemo(e.target.value)}
            />
          </div>
        </form>
      </Drawer>

      {/* 480px Run Period Drawer */}
      <Drawer
        open={Boolean(runningSchedule)}
        onClose={() => setRunningSchedule(null)}
        title="Run schedule period"
        subtitle={
          runningSchedule
            ? `${runningSchedule.name} · Period ${runningSchedule.completed_periods + 1} of ${runningSchedule.total_periods}`
            : ''
        }
        icon={<IconSchedule size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setRunningSchedule(null)}>
              {lastRun ? 'Done' : 'Cancel'}
            </button>
            {!lastRun && (
              <button
                type="submit"
                form="obk-run-sched-form"
                className="btn btn-primary"
                disabled={saving}
              >
                {saving ? 'Posting…' : 'Post period entry'}
              </button>
            )}
          </>
        }
      >
        {runningSchedule && (
          <form id="obk-run-sched-form" onSubmit={handleRunPeriod} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
            {runError && (
              <div className="notice notice-danger" role="alert">
                {runError}
              </div>
            )}
            {lastRun && (
              <div className="notice notice-positive">
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: '8px' }}>
                  <IconTie size={14} tied />
                  <span>
                    Posted period <strong className="mono">{lastRun.period_key}</strong> for{' '}
                    <Figure money={lastRun.amount} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                  </span>
                </span>
              </div>
            )}

            <div className="drawer-section-box">
              <div style={{ display: 'flex', alignItems: 'baseline', justifyContent: 'space-between', gap: '12px' }}>
                <span className="t-meta muted">Entry to post</span>
                {runningSchedule.next_period_amount && (
                  <span className="t-card num">
                    <Figure
                      money={runningSchedule.next_period_amount}
                      functionalCurrency={funcCurrency}
                      showCurrency
                      mode="proof"
                    />
                  </span>
                )}
              </div>
              <div style={{ marginTop: '8px', display: 'flex', flexDirection: 'column', gap: '4px', fontSize: '13px' }}>
                <div>
                  <span className="t-meta muted" style={{ display: 'inline-block', width: '48px' }}>Debit</span>
                  <span className="mono">{runningSchedule.debit_account_code}</span>{' '}
                  {accountNameByCode.get(runningSchedule.debit_account_code) ?? ''}
                </div>
                <div>
                  <span className="t-meta muted" style={{ display: 'inline-block', width: '48px' }}>Credit</span>
                  <span className="mono">{runningSchedule.credit_account_code}</span>{' '}
                  {accountNameByCode.get(runningSchedule.credit_account_code) ?? ''}
                </div>
              </div>
            </div>

            <div className="drawer-form-grid-2">
              <div className="field">
                <label className="field-label">Period key</label>
                <input
                  className="input mono"
                  required
                  placeholder="2026-12"
                  value={periodKey}
                  onChange={(e) => setPeriodKey(e.target.value)}
                />
              </div>
              <div className="field">
                <label className="field-label">Posting date</label>
                <input
                  type="date"
                  className="input date"
                  required
                  value={runDate}
                  onChange={(e) => setRunDate(e.target.value)}
                />
              </div>
            </div>
          </form>
        )}
      </Drawer>
    </div>
  );
}
