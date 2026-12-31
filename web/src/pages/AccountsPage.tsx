import { Fragment, useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { Drawer } from '../components/Drawer';
import { Figure } from '../components/Figure';
import { IconAccounts, IconPlus, IconTie } from '../components/Icons';
import { Segmented } from '../components/Segmented';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import { todayISO } from '../lib/dates';
import { formatCount, moneyFromMinor, type MoneyDisplay } from '../lib/money';
import type { Account, TrialBalanceReport } from '../lib/types';

type AccountScope = 'non-zero' | 'all' | 'archived';

const ACCOUNT_GROUPS: Array<{ type: Account['account_type']; label: string }> = [
  { type: 'asset', label: 'Assets' },
  { type: 'liability', label: 'Liabilities' },
  { type: 'equity', label: 'Equity' },
  { type: 'revenue', label: 'Revenue' },
  { type: 'expense', label: 'Expenses' },
];

function formatSubtypeLabel(raw: string): string {
  const words = raw.replace(/_/g, ' ');
  return words ? words.charAt(0).toUpperCase() + words.slice(1) : '';
}

function formatTaxLineLabel(raw: string): string {
  const [prefix, rest] = raw.split(':');
  if (!rest) return raw;
  const formMap: Record<string, string> = {
    sched_c: 'Sch C',
    form_1120: '1120',
    form_1120s: '1120-S',
    form_1065: '1065',
  };
  const form = formMap[prefix ?? ''] ?? prefix ?? '';
  const words = rest.replace(/_/g, ' ');
  const titled = words.charAt(0).toUpperCase() + words.slice(1);
  return `${form} · ${titled}`;
}

export function AccountsPage() {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const { entities, can } = useApp();

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const canWrite = can('account:write');

  const rawScope = searchParams.get('scope');
  const scope: AccountScope =
    rawScope === 'all' || rawScope === 'archived' || rawScope === 'non-zero'
      ? rawScope
      : 'non-zero';
  const filter = searchParams.get('q') ?? '';
  const untaxedOnly = searchParams.get('untaxed') === '1';

  const setParam = (k: string, v: string | null) => {
    setSearchParams(
      (prev) => {
        const p = new URLSearchParams(prev);
        if (v === null || v === '') p.delete(k);
        else p.set(k, v);
        return p;
      },
      { replace: true },
    );
  };

  const [accounts, setAccounts] = useState<Account[]>([]);
  const [tb, setTb] = useState<TrialBalanceReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  // 480px Drawer for New Account
  const [adding, setAdding] = useState(false);
  const [code, setCode] = useState('');
  const [name, setName] = useState('');
  const [accountType, setAccountType] = useState<Account['account_type']>('expense');
  const [subType, setSubType] = useState('operating_expense');
  const [taxLine, setTaxLine] = useState('');
  const [saving, setSaving] = useState(false);

  const [editingTaxCode, setEditingTaxCode] = useState<string | null>(null);
  const [editingTaxVal, setEditingTaxVal] = useState('');

  const headerBtn = useMemo(
    () =>
      canWrite ? (
        <button type="button" className="btn btn-primary" onClick={() => setAdding(true)}>
          <IconPlus size={15} />
          <span>New account</span>
        </button>
      ) : null,
    [canWrite],
  );
  usePageHeader(headerBtn);

  const load = useCallback(async () => {
    if (!entitySlug) return;
    setLoading(true);
    setError(null);
    try {
      const [acctsRes, tbRes] = await Promise.all([
        api.listAccounts(entitySlug, true),
        api.trialBalance(entitySlug, { as_of: todayISO() }).catch(() => null),
      ]);
      setAccounts(acctsRes);
      setTb(tbRes);
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Failed to load chart of accounts');
    } finally {
      setLoading(false);
    }
  }, [entitySlug]);

  useEffect(() => {
    void load();
  }, [load]);

  const tbByCode = useMemo(() => {
    const m = new Map<string, { debit: MoneyDisplay; credit: MoneyDisplay; net: MoneyDisplay }>();
    if (tb) {
      for (const r of tb.accounts) {
        m.set(r.code, { debit: r.debit, credit: r.credit, net: r.net });
      }
    }
    return m;
  }, [tb]);

  const counts = useMemo(() => {
    let active = 0;
    let nonZero = 0;
    let archived = 0;
    let untaxed = 0;
    for (const a of accounts) {
      if (!a.is_active) {
        archived++;
        continue;
      }
      active++;
      if (!a.tax_line_code) untaxed++;
      const row = tbByCode.get(a.code);
      if (row && (row.debit.amount_minor !== 0 || row.credit.amount_minor !== 0 || row.net.amount_minor !== 0)) {
        nonZero++;
      }
    }
    return { active, nonZero, archived, untaxed };
  }, [accounts, tbByCode]);

  const filtered = useMemo(() => {
    const q = filter.trim().toLowerCase();
    return accounts.filter((a) => {
      if (scope === 'archived') {
        if (a.is_active) return false;
      } else {
        if (!a.is_active) return false;
        if (scope === 'non-zero') {
          const row = tbByCode.get(a.code);
          if (!row || (row.debit.amount_minor === 0 && row.credit.amount_minor === 0 && row.net.amount_minor === 0)) {
            return false;
          }
        }
      }
      if (untaxedOnly && a.tax_line_code) return false;
      if (!q) return true;
      return (
        a.code.toLowerCase().includes(q) ||
        a.name.toLowerCase().includes(q) ||
        a.sub_type.toLowerCase().includes(q) ||
        (a.tax_line_code ?? '').toLowerCase().includes(q)
      );
    });
  }, [accounts, scope, tbByCode, untaxedOnly, filter]);

  const handleAdd = async (e: FormEvent) => {
    e.preventDefault();
    if (!code.trim() || !name.trim()) return;
    setSaving(true);
    setError(null);
    try {
      await api.createAccount(entitySlug, {
        code: code.trim(),
        name: name.trim(),
        account_type: accountType,
        sub_type: subType.trim() || undefined,
        currency: funcCurrency,
        tax_line_code: taxLine.trim() || null,
      });
      setAdding(false);
      setCode('');
      setName('');
      setTaxLine('');
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not create account');
    } finally {
      setSaving(false);
    }
  };

  const handleSaveTaxLine = async (acctCode: string) => {
    try {
      await api.updateAccountTaxMap(entitySlug, acctCode, editingTaxVal.trim() || null);
      setEditingTaxCode(null);
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not update tax line');
    }
  };

  const base = `/e/${encodeURIComponent(entitySlug)}`;
  const zeroMoney = moneyFromMinor(0, funcCurrency);

  return (
    <div className="wrap-table">
      <div className="filter-bar">
        <Segmented
          options={[
            { value: 'non-zero', label: 'Non-zero', count: counts.nonZero },
            { value: 'all', label: 'All', count: counts.active },
            { value: 'archived', label: 'Archived', count: counts.archived },
          ]}
          value={scope}
          onChange={(v) => setParam('scope', v === 'non-zero' ? null : v)}
          variant="pill"
          ariaLabel="Account scope"
        />

        {counts.untaxed > 0 && scope !== 'archived' && (
          <button
            type="button"
            className="btn btn-sm"
            aria-pressed={untaxedOnly}
            style={
              untaxedOnly
                ? { background: 'var(--accent-wash)', borderColor: 'var(--accent)', color: 'var(--accent)' }
                : undefined
            }
            onClick={() => setParam('untaxed', untaxedOnly ? null : '1')}
          >
            {formatCount(counts.untaxed)} without tax line
          </button>
        )}

        <div className="filter-bar-spacer" />

        <input
          type="search"
          className="input"
          aria-label="Filter accounts"
          placeholder="Filter by code, name, or tax line…"
          value={filter}
          onChange={(e) => setParam('q', e.target.value)}
          style={{ width: '250px' }}
        />
      </div>

      {error && (
        <div className="notice notice-danger" style={{ marginBottom: '16px' }} role="alert">
          <span>{error}</span>
          <button type="button" className="btn btn-sm" onClick={() => void load()}>
            Retry
          </button>
        </div>
      )}

      <div className="card dense">
        <div className="table-scroll">
          <table className="lt">
            <thead>
              <tr>
                <th className="col-code">Code</th>
                <th>Account</th>
                <th className="hide-mobile" style={{ width: '168px' }}>Subtype</th>
                <th className="hide-mobile" style={{ width: '196px' }}>Tax line</th>
                <th className="money col-money hide-mobile">Debits</th>
                <th className="money col-money hide-mobile">Credits</th>
                <th className="money col-balance">Balance</th>
              </tr>
            </thead>

            <tbody>
              {loading ? (
                Array.from({ length: 8 }).map((_, i) => (
                  <tr key={i}>
                    <td><span className="skel" style={{ width: '44px' }} /></td>
                    <td><span className="skel" style={{ width: '200px' }} /></td>
                    <td className="hide-mobile"><span className="skel" style={{ width: '100px' }} /></td>
                    <td className="hide-mobile" />
                    <td className="money hide-mobile"><span className="skel" style={{ width: '76px' }} /></td>
                    <td className="money hide-mobile"><span className="skel" style={{ width: '76px' }} /></td>
                    <td className="money balance"><span className="skel" style={{ width: '88px' }} /></td>
                  </tr>
                ))
              ) : filtered.length === 0 ? (
                <tr>
                  <td colSpan={7} className="muted" style={{ padding: '32px 16px' }}>
                    No accounts match the current filter.{' '}
                    {scope === 'non-zero' && (
                      <button type="button" className="btn-link" onClick={() => setParam('scope', 'all')}>
                        Show all {formatCount(counts.active)} accounts
                      </button>
                    )}
                  </td>
                </tr>
              ) : (
                ACCOUNT_GROUPS.map((grp) => {
                  const rows = filtered.filter((a) => a.account_type === grp.type);
                  if (rows.length === 0) return null;
                  return (
                    <Fragment key={grp.type}>
                      <tr className="lt-section">
                        <td colSpan={7}>
                          {grp.label} <span className="whisper num" style={{ marginLeft: '6px' }}>{rows.length}</span>
                        </td>
                      </tr>
                      {rows.map((a, idx) => {
                        const row = tbByCode.get(a.code);
                        const dr = row?.debit ?? zeroMoney;
                        const cr = row?.credit ?? zeroMoney;
                        const net = row?.net ?? zeroMoney;
                        const isEditing = editingTaxCode === a.code;
                        return (
                          <tr key={a.id}>
                            <td className="mono muted">{a.code}</td>
                            <td style={{ fontWeight: 500 }}>
                              <Link
                                to={`${base}/transactions/activity?account=${encodeURIComponent(a.code)}`}
                                style={{ color: 'var(--ink)' }}
                              >
                                {a.name}
                              </Link>
                            </td>
                            <td className="t-meta muted hide-mobile">{formatSubtypeLabel(a.sub_type)}</td>
                            <td className="t-meta hide-mobile" style={{ whiteSpace: 'nowrap' }}>
                              {isEditing ? (
                                <span style={{ display: 'inline-flex', gap: '6px', alignItems: 'center' }}>
                                  <input
                                    type="text"
                                    className="input mono"
                                    style={{ height: '26px', width: '110px', padding: '0 8px' }}
                                    value={editingTaxVal}
                                    onChange={(e) => setEditingTaxVal(e.target.value)}
                                    onKeyDown={(e) => {
                                      if (e.key === 'Enter') void handleSaveTaxLine(a.code);
                                      if (e.key === 'Escape') setEditingTaxCode(null);
                                    }}
                                    autoFocus
                                  />
                                  <button
                                    type="button"
                                    className="btn-link t-meta"
                                    onClick={() => void handleSaveTaxLine(a.code)}
                                  >
                                    Save
                                  </button>
                                </span>
                              ) : a.tax_line_code ? (
                                canWrite ? (
                                  <button
                                    type="button"
                                    className="btn-link t-meta"
                                    style={{ color: 'var(--ink-2)' }}
                                    title={a.tax_line_code}
                                    aria-label={`Edit tax line for ${a.code} ${a.name}`}
                                    onClick={() => {
                                      setEditingTaxCode(a.code);
                                      setEditingTaxVal(a.tax_line_code ?? '');
                                    }}
                                  >
                                    {formatTaxLineLabel(a.tax_line_code)}
                                  </button>
                                ) : (
                                  <span className="t-meta muted" title={a.tax_line_code}>
                                    {formatTaxLineLabel(a.tax_line_code)}
                                  </span>
                                )
                              ) : canWrite ? (
                                <button
                                  type="button"
                                  className="btn-link t-meta tax-add-btn"
                                  aria-label={`Assign tax line to ${a.code} ${a.name}`}
                                  onClick={() => {
                                    setEditingTaxCode(a.code);
                                    setEditingTaxVal('');
                                  }}
                                >
                                  Add
                                </button>
                              ) : null}
                            </td>
                            <td className="money hide-mobile">
                              {dr.amount_minor > 0 ? (
                                <Figure money={dr} functionalCurrency={funcCurrency} showCurrency={idx === 0} mode="unsigned" />
                              ) : null}
                            </td>
                            <td className="money hide-mobile">
                              {cr.amount_minor > 0 ? (
                                <Figure money={cr} functionalCurrency={funcCurrency} showCurrency={idx === 0} mode="unsigned" />
                              ) : null}
                            </td>
                            <td className="money balance">
                              <Figure
                                money={net}
                                functionalCurrency={funcCurrency}
                                showCurrency={idx === 0 && net.amount_minor !== 0}
                                mode="statement"
                              />
                            </td>
                          </tr>
                        );
                      })}
                    </Fragment>
                  );
                })
              )}
            </tbody>

            {tb && !loading && (
              <tfoot>
                <tr>
                  <td colSpan={4}>
                    <span style={{ marginRight: '10px' }}>Trial balance total</span>
                    {tb.balanced ? (
                      <span className="proof-badge">
                        <IconTie size={14} tied />
                        <span>Balanced</span>
                      </span>
                    ) : (
                      <span className="proof-badge proof-badge-fail">
                        <IconTie size={14} tied={false} />
                        <span>Out of balance</span>
                      </span>
                    )}
                  </td>
                  <td className={`money hide-mobile ${tb.balanced ? 'lt-proven' : 'lt-cell-fail'}`}>
                    <Figure money={tb.total_debit} functionalCurrency={tb.currency} showCurrency mode="proof" />
                  </td>
                  <td className={`money hide-mobile ${tb.balanced ? 'lt-proven' : 'lt-cell-fail'}`}>
                    <Figure money={tb.total_credit} functionalCurrency={tb.currency} showCurrency mode="proof" />
                  </td>
                  <td className="money balance" />
                </tr>
              </tfoot>
            )}
          </table>
        </div>
      </div>

      {/* 480px Drawer: New Account */}
      <Drawer
        open={adding}
        onClose={() => setAdding(false)}
        title="New account"
        icon={<IconAccounts size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setAdding(false)}>
              Cancel
            </button>
            <button type="submit" form="obk-account-form" className="btn btn-primary" disabled={saving}>
              {saving ? 'Saving…' : 'Create account'}
            </button>
          </>
        }
      >
        <form id="obk-account-form" onSubmit={handleAdd} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">Code</label>
              <input className="input mono" required placeholder="6150" value={code} onChange={(e) => setCode(e.target.value)} />
            </div>
            <div className="field">
              <label className="field-label">Type</label>
              <select
                className="select"
                value={accountType}
                onChange={(e) => setAccountType(e.target.value as Account['account_type'])}
              >
                <option value="asset">Asset</option>
                <option value="liability">Liability</option>
                <option value="equity">Equity</option>
                <option value="revenue">Revenue</option>
                <option value="expense">Expense</option>
              </select>
            </div>
          </div>
          <div className="field">
            <label className="field-label">Account name</label>
            <input className="input" required placeholder="Software subscriptions" value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">Subtype</label>
              <input className="input" value={subType} onChange={(e) => setSubType(e.target.value)} />
            </div>
            <div className="field">
              <label className="field-label">Tax line (optional)</label>
              <input className="input mono" placeholder="sched_c:office" value={taxLine} onChange={(e) => setTaxLine(e.target.value)} />
            </div>
          </div>
        </form>
      </Drawer>
    </div>
  );
}
