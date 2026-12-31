import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { AccountPicker } from '../components/AccountPicker';
import { Drawer } from '../components/Drawer';
import { Figure } from '../components/Figure';
import {
  IconPaperclip,
  IconPlus,
  IconReimbursements,
  IconTie,
} from '../components/Icons';
import { Segmented } from '../components/Segmented';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import { formatDateCompact, todayISO } from '../lib/dates';
import { formatCount } from '../lib/money';
import type { Account, Attachment, Counterparty, ExpenseClaim } from '../lib/types';

type ClaimFilter = 'all' | 'draft' | 'submitted' | 'approved' | 'settled';

function statusBadge(status: ExpenseClaim['status']): { cls: string; label: string } {
  if (status === 'settled') return { cls: 'tag-positive', label: 'Settled' };
  if (status === 'approved') return { cls: 'tag-accent', label: 'Approved' };
  if (status === 'submitted') return { cls: 'tag-warning', label: 'Submitted' };
  return { cls: '', label: 'Draft' };
}

export function ReimbursementsPage() {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const { entities, can } = useApp();

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const base = `/e/${encodeURIComponent(entitySlug)}`;

  const canSubmit = can('claim:submit');
  const canApprove = can('claim:approve');
  const canSettle = can('claim:settle');

  const rawStatus = searchParams.get('status');
  const filter: ClaimFilter =
    rawStatus === 'draft' ||
    rawStatus === 'submitted' ||
    rawStatus === 'approved' ||
    rawStatus === 'settled'
      ? rawStatus
      : 'all';

  const setStatusFilter = (next: ClaimFilter) => {
    setSearchParams(
      (prev) => {
        const p = new URLSearchParams(prev);
        if (next === 'all') p.delete('status');
        else p.set('status', next);
        return p;
      },
      { replace: true },
    );
  };

  const [claims, setClaims] = useState<ExpenseClaim[]>([]);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [people, setPeople] = useState<Counterparty[]>([]);
  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  // Selected claim detail (560px Drawer)
  const [activeClaim, setActiveClaim] = useState<ExpenseClaim | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [actionBusy, setActionBusy] = useState(false);
  const [drawerError, setDrawerError] = useState<string | null>(null);
  const [drawerNotice, setDrawerNotice] = useState<string | null>(null);

  // Add expense line form inside draft drawer
  const [lineDate, setLineDate] = useState(todayISO());
  const [lineMerchant, setLineMerchant] = useState('');
  const [lineAccount, setLineAccount] = useState('6500');
  const [lineCurrency, setLineCurrency] = useState(funcCurrency);
  const [lineAmount, setLineAmount] = useState('');
  const [lineFxRate, setLineFxRate] = useState('');
  const [linePurpose, setLinePurpose] = useState('');
  const [lineTrip, setLineTrip] = useState('');
  const [lineAttachmentId, setLineAttachmentId] = useState('');

  // Settle inputs inside approved drawer
  const [settleBankCode, setSettleBankCode] = useState('1000');
  const [settleDate, setSettleDate] = useState(todayISO());

  // New claim drawer (480px)
  const [creating, setCreating] = useState(false);
  const [claimant, setClaimant] = useState('');
  const [title, setTitle] = useState('');
  const [claimDate, setClaimDate] = useState(todayISO());
  const [createError, setCreateError] = useState<string | null>(null);

  const openCreateDrawer = useCallback((prefillClaimant = '') => {
    setCreateError(null);
    setClaimant(prefillClaimant);
    setTitle('');
    setClaimDate(todayISO());
    setCreating(true);
  }, []);

  useEffect(() => {
    if (searchParams.get('new') === '1' && canSubmit) {
      const prefill = searchParams.get('claimant') ?? '';
      openCreateDrawer(prefill);
      setSearchParams(
        (prev) => {
          const p = new URLSearchParams(prev);
          p.delete('new');
          p.delete('claimant');
          return p;
        },
        { replace: true },
      );
    }
  }, [searchParams, canSubmit, openCreateDrawer, setSearchParams]);

  const headerBtn = useMemo(() => {
    if (!canSubmit) return null;
    return (
      <button type="button" className="btn btn-primary" onClick={() => openCreateDrawer()}>
        <IconPlus size={15} />
        <span>New reimbursement</span>
      </button>
    );
  }, [canSubmit, openCreateDrawer]);
  usePageHeader(headerBtn);

  const load = useCallback(async () => {
    if (!entitySlug) return;
    setLoading(true);
    setError(null);
    try {
      const [list, accts, cps, atts] = await Promise.all([
        api.listExpenseClaims(entitySlug),
        api.listAccounts(entitySlug, false),
        api.listCounterparties(entitySlug).catch(() => []),
        api.listAttachments(entitySlug).catch(() => []),
      ]);
      setClaims(list);
      setAccounts(accts);
      setPeople(cps.filter((c) => c.is_owner || c.is_employee));
      setAttachments(atts);
      const firstBank = accts.find((a) => a.sub_type === 'bank')?.code ?? '1000';
      setSettleBankCode(firstBank);
      const defaultExp =
        accts.find((a) => a.code === '6500')?.code ??
        accts.find((a) => a.account_type === 'expense')?.code ??
        '';
      if (defaultExp) setLineAccount(defaultExp);
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Failed to load reimbursements');
    } finally {
      setLoading(false);
    }
  }, [entitySlug]);

  useEffect(() => {
    void load();
  }, [load]);

  const openClaimDetail = useCallback(
    async (claim: ExpenseClaim) => {
      setActiveClaim(claim);
      setDrawerError(null);
      setDrawerNotice(null);
      setDetailLoading(true);
      setLineCurrency(funcCurrency);
      setLineDate(todayISO());
      setSettleDate(todayISO());
      try {
        const full = await api.getExpenseClaim(entitySlug, claim.id);
        setActiveClaim(full);
      } catch (err) {
        setDrawerError(err instanceof ApiError ? err.detail : 'Could not load claim lines');
      } finally {
        setDetailLoading(false);
      }
    },
    [entitySlug, funcCurrency],
  );

  // Support deep-linking ?open=<claim_id> from Contact profile drawers
  useEffect(() => {
    const openId = searchParams.get('open');
    if (!openId || claims.length === 0) return;
    const match = claims.find((c) => c.id === openId);
    if (!match) return;
    void openClaimDetail(match);
    setSearchParams(
      (prev) => {
        const p = new URLSearchParams(prev);
        p.delete('open');
        return p;
      },
      { replace: true },
    );
  }, [searchParams, claims, openClaimDetail, setSearchParams]);

  const handleCreateClaim = async (e: FormEvent) => {
    e.preventDefault();
    if (!claimant.trim() || !title.trim()) return;
    setActionBusy(true);
    setCreateError(null);
    try {
      const created = await api.createExpenseClaim(entitySlug, {
        claimant: claimant.trim(),
        title: title.trim(),
        claim_date: claimDate || undefined,
      });
      setCreating(false);
      await load();
      await openClaimDetail(created);
    } catch (err) {
      setCreateError(err instanceof ApiError ? err.detail : 'Could not create reimbursement');
    } finally {
      setActionBusy(false);
    }
  };

  const handleAddLine = async (e: FormEvent) => {
    e.preventDefault();
    if (!activeClaim || !lineMerchant.trim() || !lineAccount || !lineAmount.trim() || !linePurpose.trim()) {
      return;
    }
    setActionBusy(true);
    setDrawerError(null);
    setDrawerNotice(null);
    try {
      const added = await api.addExpenseClaimLine(entitySlug, activeClaim.id, {
        expense_date: lineDate,
        merchant: lineMerchant.trim(),
        account_code: lineAccount,
        currency: lineCurrency || funcCurrency,
        amount: lineAmount.trim(),
        fx_rate: lineCurrency && lineCurrency !== funcCurrency ? lineFxRate.trim() || undefined : undefined,
        business_purpose: linePurpose.trim(),
        attendees_or_trip: lineTrip.trim() || undefined,
        attachment_id: lineAttachmentId || undefined,
      });
      setLineMerchant('');
      setLineAmount('');
      setLineFxRate('');
      setLinePurpose('');
      setLineTrip('');
      setLineAttachmentId('');
      const refreshed = await api.getExpenseClaim(entitySlug, activeClaim.id);
      setActiveClaim(refreshed);
      await load();
      if (added.de_minimis_flag) {
        setDrawerNotice('Line added — flagged as >= $2,500 de minimis safe harbor for CPA review.');
      }
    } catch (err) {
      setDrawerError(err instanceof ApiError ? err.detail : 'Could not add expense line');
    } finally {
      setActionBusy(false);
    }
  };

  const handleSubmitClaim = async () => {
    if (!activeClaim) return;
    setActionBusy(true);
    setDrawerError(null);
    setDrawerNotice(null);
    try {
      const updated = await api.submitExpenseClaim(entitySlug, activeClaim.id);
      setActiveClaim(updated);
      setDrawerNotice('Submitted for approval.');
      await load();
    } catch (err) {
      setDrawerError(err instanceof ApiError ? err.detail : 'Could not submit reimbursement');
    } finally {
      setActionBusy(false);
    }
  };

  const handleApproveClaim = async () => {
    if (!activeClaim) return;
    setActionBusy(true);
    setDrawerError(null);
    setDrawerNotice(null);
    try {
      const res = await api.approveExpenseClaim(entitySlug, activeClaim.id);
      setActiveClaim(res.claim);
      setDrawerNotice(`Approved and posted accrual journal entry #${res.entry.entry_number}.`);
      await load();
    } catch (err) {
      setDrawerError(err instanceof ApiError ? err.detail : 'Could not approve reimbursement');
    } finally {
      setActionBusy(false);
    }
  };

  const handleSettleClaim = async () => {
    if (!activeClaim) return;
    setActionBusy(true);
    setDrawerError(null);
    setDrawerNotice(null);
    try {
      const res = await api.settleExpenseClaim(entitySlug, activeClaim.id, {
        bank_account_code: settleBankCode,
        settle_date: settleDate || undefined,
      });
      setActiveClaim(res.claim);
      setDrawerNotice(`Settled from account ${settleBankCode} (entry #${res.entry.entry_number}).`);
      await load();
    } catch (err) {
      setDrawerError(err instanceof ApiError ? err.detail : 'Could not settle reimbursement');
    } finally {
      setActionBusy(false);
    }
  };

  const filtered = useMemo(() => {
    if (filter === 'all') return claims;
    return claims.filter((c) => c.status === filter);
  }, [claims, filter]);

  const counts = useMemo(() => {
    const c = { draft: 0, submitted: 0, approved: 0, settled: 0 };
    for (const item of claims) {
      c[item.status] = (c[item.status] ?? 0) + 1;
    }
    return c;
  }, [claims]);

  return (
    <div className="wrap-table">
      <div className="filter-bar">
        <Segmented
          options={[
            { value: 'all', label: 'All' },
            { value: 'draft', label: 'Draft', count: counts.draft || undefined },
            { value: 'submitted', label: 'Submitted', count: counts.submitted || undefined },
            { value: 'approved', label: 'Approved', count: counts.approved || undefined },
            { value: 'settled', label: 'Settled' },
          ]}
          value={filter}
          onChange={setStatusFilter}
          variant="pill"
          ariaLabel="Filter reimbursements by status"
        />
        <div className="filter-bar-spacer hide-mobile" />
        {!loading && (
          <span className="t-meta muted">
            {formatCount(filtered.length)} {filtered.length === 1 ? 'claim' : 'claims'}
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

      {/* Desktop Table inside Card */}
      <div className="card hide-mobile">
        <div className="table-scroll">
          <table className="lt">
            <thead>
              <tr>
                <th style={{ width: '92px' }}>Claim</th>
                <th>Title</th>
                <th style={{ width: '172px' }}>Claimant</th>
                <th className="col-date">Date</th>
                <th style={{ width: '124px' }}>Status</th>
                <th className="money col-money">Total</th>
                <th style={{ width: '100px' }} />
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
                        {filter === 'all'
                          ? 'No owner or employee reimbursements yet.'
                          : `No ${filter} reimbursements.`}
                      </span>
                      {filter === 'all' && canSubmit && (
                        <button type="button" className="btn btn-sm" onClick={() => openCreateDrawer()}>
                          <IconPlus size={14} />
                          <span>New reimbursement</span>
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              ) : (
                filtered.map((c, i) => {
                  const badge = statusBadge(c.status);
                  return (
                    <tr
                      key={c.id}
                      aria-selected={activeClaim?.id === c.id}
                      style={{ cursor: 'pointer' }}
                      onClick={() => void openClaimDetail(c)}
                    >
                      <td className="mono muted">#{c.claim_number}</td>
                      <td className="truncate" style={{ fontWeight: 500 }}>{c.title}</td>
                      <td className="truncate muted">{c.claimant}</td>
                      <td className="date muted">{formatDateCompact(c.claim_date)}</td>
                      <td>
                        <span className={`tag ${badge.cls}`}>{badge.label}</span>
                      </td>
                      <td className="money balance">
                        <Figure
                          money={c.total_functional}
                          functionalCurrency={funcCurrency}
                          showCurrency={i === 0}
                          mode="signed"
                        />
                      </td>
                      <td style={{ textAlign: 'right' }}>
                        <span className="btn-link t-meta row-hover-action">
                          {c.status === 'submitted' && canApprove
                            ? 'Review'
                            : c.status === 'approved' && canSettle
                              ? 'Settle'
                              : 'Open'}
                        </span>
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
            No reimbursements in this view.
          </div>
        ) : (
          filtered.map((c) => {
            const badge = statusBadge(c.status);
            return (
              <button
                key={c.id}
                type="button"
                className="mobile-row"
                onClick={() => void openClaimDetail(c)}
              >
                <div className="mobile-row-left">
                  <span className="truncate" style={{ fontWeight: 500 }}>{c.title}</span>
                  <span className="t-meta muted">
                    {c.claimant} &middot; <span className={`tag ${badge.cls}`}>{badge.label}</span>
                  </span>
                </div>
                <div className="mobile-row-right">
                  <span className="num" style={{ fontWeight: 600 }}>
                    <Figure money={c.total_functional} functionalCurrency={funcCurrency} showCurrency mode="signed" />
                  </span>
                  <span className="t-meta muted date">{formatDateCompact(c.claim_date)}</span>
                </div>
              </button>
            );
          })
        )}
      </div>

      {/* 560px Claim Detail Drawer */}
      <Drawer
        open={Boolean(activeClaim)}
        onClose={() => setActiveClaim(null)}
        title={activeClaim ? `Claim #${activeClaim.claim_number} · ${activeClaim.title}` : ''}
        subtitle={
          activeClaim
            ? `${activeClaim.claimant} · ${formatDateCompact(activeClaim.claim_date)}`
            : ''
        }
        icon={<IconReimbursements size={18} />}
        size={560}
        autoFocusField={false}
        footer={
          activeClaim ? (
            <>
              <div className="num" style={{ fontWeight: 600 }}>
                <span className="t-meta muted" style={{ marginRight: '8px', fontWeight: 500 }}>
                  Total
                </span>
                <Figure
                  money={activeClaim.total_functional}
                  functionalCurrency={funcCurrency}
                  showCurrency
                  mode="proof"
                />
              </div>
              <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
                {activeClaim.status === 'draft' && canSubmit && (
                  <button
                    type="button"
                    className="btn btn-primary"
                    disabled={actionBusy || (activeClaim.lines?.length ?? 0) === 0}
                    onClick={() => void handleSubmitClaim()}
                  >
                    {actionBusy ? 'Submitting…' : 'Submit for approval'}
                  </button>
                )}
                {activeClaim.status === 'submitted' && canApprove && (
                  <button
                    type="button"
                    className="btn btn-primary"
                    disabled={actionBusy}
                    onClick={() => void handleApproveClaim()}
                  >
                    {actionBusy ? 'Approving…' : 'Approve'}
                  </button>
                )}
                {activeClaim.status === 'approved' && canSettle && (
                  <button
                    type="button"
                    className="btn btn-primary"
                    disabled={actionBusy || !settleBankCode}
                    onClick={() => void handleSettleClaim()}
                  >
                    {actionBusy ? 'Settling…' : 'Settle from bank'}
                  </button>
                )}
              </div>
            </>
          ) : undefined
        }
      >
        {activeClaim && (
          <>
            {drawerError && (
              <div className="notice notice-danger" role="alert">
                {drawerError}
              </div>
            )}
            {drawerNotice && (
              <div className="notice notice-positive">
                <span>{drawerNotice}</span>
              </div>
            )}

            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: '10px', flexWrap: 'wrap' }}>
              <span className={`tag ${statusBadge(activeClaim.status).cls}`}>
                {statusBadge(activeClaim.status).label}
              </span>
              {activeClaim.status === 'settled' && (
                <span className="proof-badge">
                  <IconTie size={13} tied />
                  <span>Reimbursements payable cleared</span>
                </span>
              )}
              {(activeClaim.accrual_entry_id || activeClaim.settlement_entry_id) && (
                <Link
                  to={`${base}/transactions/entries`}
                  className="t-meta"
                  onClick={() => setActiveClaim(null)}
                >
                  View posted entries &rarr;
                </Link>
              )}
            </div>

            {/* Substantiated Receipt Lines */}
            <div>
              <div className="t-meta" style={{ fontWeight: 600, color: 'var(--ink)', marginBottom: '8px' }}>
                Expense lines ({formatCount(activeClaim.lines?.length ?? 0)})
              </div>

              {detailLoading ? (
                <span className="skel" style={{ width: '100%', height: '64px' }} />
              ) : !activeClaim.lines || activeClaim.lines.length === 0 ? (
                <div className="drawer-section-box muted t-meta">
                  No receipt lines yet. Add at least one substantiated expense line before submitting.
                </div>
              ) : (
                <div className="card">
                  <div className="table-scroll">
                    <table className="lt dense">
                      <thead>
                        <tr>
                          <th style={{ position: 'static' }}>Merchant &amp; purpose</th>
                          <th style={{ position: 'static', width: '76px' }}>Acct</th>
                          <th className="money" style={{ position: 'static', width: '112px' }}>Amount</th>
                        </tr>
                      </thead>
                      <tbody>
                        {activeClaim.lines.map((ln) => (
                          <tr key={ln.id}>
                            <td>
                              <div style={{ fontWeight: 500 }}>{ln.merchant}</div>
                              <div className="t-meta muted">
                                {formatDateCompact(ln.expense_date)} &middot; {ln.business_purpose}
                                {ln.attendees_or_trip ? ` (${ln.attendees_or_trip})` : ''}
                              </div>
                              <div style={{ display: 'flex', gap: '6px', flexWrap: 'wrap', marginTop: '4px' }}>
                                {ln.native.currency !== funcCurrency && (
                                  <span className="tag mono">
                                    {ln.native.currency} {ln.native.amount} @ {ln.fx_rate}
                                  </span>
                                )}
                                {ln.de_minimis_flag && (
                                  <span className="tag tag-warning">De minimis &ge; $2,500</span>
                                )}
                                {ln.attachment_id ? (
                                  <span className="tag" style={{ display: 'inline-flex', alignItems: 'center', gap: '4px' }}>
                                    <IconPaperclip size={11} />
                                    <span>Receipt</span>
                                  </span>
                                ) : (
                                  <span className="tag tag-warning">No receipt</span>
                                )}
                              </div>
                            </td>
                            <td className="mono muted">{ln.account_code}</td>
                            <td className="money">
                              <Figure
                                money={ln.functional}
                                functionalCurrency={funcCurrency}
                                showCurrency
                                mode="signed"
                              />
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              )}
            </div>

            {/* Inline Add Line Form for Draft Claims */}
            {activeClaim.status === 'draft' && canSubmit && (
              <form onSubmit={handleAddLine} className="drawer-section-box" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
                <div className="t-meta" style={{ fontWeight: 600, color: 'var(--ink)' }}>
                  Add expense line
                </div>
                <div className="drawer-form-grid-2">
                  <div className="field">
                    <label className="field-label">Expense date</label>
                    <input
                      type="date"
                      className="input date"
                      required
                      value={lineDate}
                      onChange={(e) => setLineDate(e.target.value)}
                    />
                  </div>
                  <div className="field">
                    <label className="field-label">Merchant</label>
                    <input
                      className="input"
                      required
                      placeholder="Delta Air Lines"
                      value={lineMerchant}
                      onChange={(e) => setLineMerchant(e.target.value)}
                    />
                  </div>
                </div>

                <div className="field">
                  <label className="field-label">Expense category</label>
                  <AccountPicker accounts={accounts} value={lineAccount} onChange={setLineAccount} />
                </div>

                <div className="drawer-form-grid-3">
                  <div className="field">
                    <label className="field-label">Currency</label>
                    <input
                      className="input mono"
                      maxLength={3}
                      value={lineCurrency}
                      onChange={(e) => setLineCurrency(e.target.value.toUpperCase())}
                    />
                  </div>
                  <div className="field">
                    <label className="field-label">Amount</label>
                    <input
                      className="input num"
                      required
                      inputMode="decimal"
                      placeholder="0.00"
                      style={{ textAlign: 'right' }}
                      value={lineAmount}
                      onChange={(e) => setLineAmount(e.target.value)}
                    />
                  </div>
                  <div className="field">
                    <label className="field-label">
                      {lineCurrency !== funcCurrency ? `FX → ${funcCurrency}` : 'Trip / attendees'}
                    </label>
                    {lineCurrency !== funcCurrency ? (
                      <input
                        className="input num"
                        required
                        placeholder="1.0850"
                        style={{ textAlign: 'right' }}
                        value={lineFxRate}
                        onChange={(e) => setLineFxRate(e.target.value)}
                      />
                    ) : (
                      <input
                        className="input"
                        placeholder="Optional"
                        value={lineTrip}
                        onChange={(e) => setLineTrip(e.target.value)}
                      />
                    )}
                  </div>
                </div>

                <div className="field">
                  <label className="field-label">Business purpose</label>
                  <input
                    className="input"
                    required
                    placeholder="Client onsite architecture workshop"
                    value={linePurpose}
                    onChange={(e) => setLinePurpose(e.target.value)}
                  />
                </div>

                {attachments.length > 0 && (
                  <div className="field">
                    <label className="field-label">Attach uploaded receipt (optional)</label>
                    <select
                      className="select"
                      value={lineAttachmentId}
                      onChange={(e) => setLineAttachmentId(e.target.value)}
                    >
                      <option value="">None</option>
                      {attachments.map((att) => (
                        <option key={att.id} value={att.id}>
                          {att.original_filename}
                        </option>
                      ))}
                    </select>
                  </div>
                )}

                <div>
                  <button type="submit" className="btn btn-sm" disabled={actionBusy}>
                    <IconPlus size={14} />
                    <span>{actionBusy ? 'Adding…' : 'Add line'}</span>
                  </button>
                </div>
              </form>
            )}

            {/* Settlement Controls for Approved Claims */}
            {activeClaim.status === 'approved' && canSettle && (
              <div className="drawer-section-box" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
                <div className="t-meta" style={{ fontWeight: 600, color: 'var(--ink)' }}>
                  Settle reimbursement
                </div>
                <div className="t-meta muted">
                  Posts DR Reimbursements Payable (2200) and CR selected bank account.
                </div>
                <div className="drawer-form-grid-2">
                  <div className="field">
                    <label className="field-label">Pay from bank account</label>
                    <AccountPicker accounts={accounts} value={settleBankCode} onChange={setSettleBankCode} />
                  </div>
                  <div className="field">
                    <label className="field-label">Settlement date</label>
                    <input
                      type="date"
                      className="input date"
                      value={settleDate}
                      onChange={(e) => setSettleDate(e.target.value)}
                    />
                  </div>
                </div>
              </div>
            )}
          </>
        )}
      </Drawer>

      {/* 480px New Reimbursement Drawer */}
      <Drawer
        open={creating}
        onClose={() => setCreating(false)}
        title="New reimbursement"
        subtitle="Start a draft expense voucher for an owner or employee"
        icon={<IconReimbursements size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setCreating(false)}>
              Cancel
            </button>
            <button
              type="submit"
              form="obk-claim-form"
              className="btn btn-primary"
              disabled={actionBusy}
            >
              {actionBusy ? 'Creating…' : 'Create draft'}
            </button>
          </>
        }
      >
        <form id="obk-claim-form" onSubmit={handleCreateClaim} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          {createError && (
            <div className="notice notice-danger" role="alert">
              {createError}
            </div>
          )}
          <div className="field">
            <label className="field-label">Claimant</label>
            <input
              className="input"
              list="obk-people-list"
              required
              placeholder="Jordan Reyes"
              value={claimant}
              onChange={(e) => setClaimant(e.target.value)}
            />
            <datalist id="obk-people-list">
              {people.map((p) => (
                <option key={p.id} value={p.name} />
              ))}
            </datalist>
          </div>
          <div className="field">
            <label className="field-label">Title</label>
            <input
              className="input"
              required
              placeholder="Q4 client travel & meals"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
            />
          </div>
          <div className="field">
            <label className="field-label">Claim date</label>
            <input
              type="date"
              className="input date"
              value={claimDate}
              onChange={(e) => setClaimDate(e.target.value)}
            />
          </div>
        </form>
      </Drawer>
    </div>
  );
}
