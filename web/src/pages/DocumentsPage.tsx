import { Fragment, useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { Navigate, useParams, useSearchParams } from 'react-router-dom';
import { AccountPicker } from '../components/AccountPicker';
import { Drawer } from '../components/Drawer';
import { Figure } from '../components/Figure';
import { IconBill, IconChevron, IconInvoice, IconPlus, IconTie } from '../components/Icons';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import { formatDateCompact, todayISO } from '../lib/dates';
import { moneyFromMinor, parseDecimalToMinor } from '../lib/money';
import type { Account, AgingReport, Counterparty, Document } from '../lib/types';

type DocTab = 'receivable' | 'payable';
type AgingBucketKey = 'all' | 'current' | '1-30' | '31-60' | '61-90' | '90+';

function statusBadge(
  status: Document['status'],
  daysPastDue: number,
): { cls: string; label: string } {
  if (status === 'paid') return { cls: 'tag-positive', label: 'Paid' };
  if (status === 'void') return { cls: '', label: 'Void' };
  if (status === 'draft') return { cls: '', label: 'Draft' };
  if (daysPastDue > 0) {
    return {
      cls: 'tag-warning',
      label: `${daysPastDue} ${daysPastDue === 1 ? 'day' : 'days'} overdue`,
    };
  }
  if (status === 'partial') return { cls: 'tag-warning', label: 'Partial' };
  return { cls: '', label: 'Issued' };
}

export function DocumentsPage() {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const { entities, can } = useApp();

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const canWrite = can('entry:post');

  const rawTab = searchParams.get('tab');
  const redirectCounterparties = rawTab === 'counterparties';
  const tab: DocTab = rawTab === 'payable' ? 'payable' : 'receivable';
  const rawBucket = searchParams.get('bucket');
  const bucketFilter: AgingBucketKey =
    rawBucket === 'current' ||
    rawBucket === '1-30' ||
    rawBucket === '31-60' ||
    rawBucket === '61-90' ||
    rawBucket === '90+'
      ? rawBucket
      : 'all';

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

  const [docs, setDocs] = useState<Document[]>([]);
  const [aging, setAging] = useState<AgingReport | null>(null);
  const [glControlMinor, setGlControlMinor] = useState<number | null>(null);
  const [counterparties, setCounterparties] = useState<Counterparty[]>([]);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [docDetailCache, setDocDetailCache] = useState<Record<string, Document>>({});
  const [busyId, setBusyId] = useState<string | null>(null);
  const [voidingId, setVoidingId] = useState<string | null>(null);
  const [voidReason, setVoidReason] = useState('');

  // New invoice / bill 720px drawer
  const [creatingDoc, setCreatingDoc] = useState(false);
  const [docCpCode, setDocCpCode] = useState('');
  const [docNum, setDocNum] = useState('');
  const [docIssueDate, setDocIssueDate] = useState(todayISO());
  const [docDueDate, setDocDueDate] = useState('');
  const [docMemo, setDocMemo] = useState('');
  const [docLines, setDocLines] = useState<Array<{ key: string; account_code: string; description: string; amount: string }>>([]);

  // Record payment 480px drawer
  const [payingDoc, setPayingDoc] = useState<Document | null>(null);
  const [payBankCode, setPayBankCode] = useState('1000');
  const [payDate, setPayDate] = useState(todayISO());
  const [payMethod, setPayMethod] = useState('ach');
  const [payCurrency, setPayCurrency] = useState('USD');
  const [payFxRate, setPayFxRate] = useState('');
  const [payAmount, setPayAmount] = useState('');
  const [payRef, setPayRef] = useState('');

  const openNewDoc = useCallback((prefillCpCode = '') => {
    setCreatingDoc(true);
    setDocCpCode(prefillCpCode);
    setDocNum('');
    setDocIssueDate(todayISO());
    setDocDueDate('');
    setDocMemo('');
    setDocLines([
      {
        key: '1',
        account_code: tab === 'payable' ? '6300' : '4000',
        description: '',
        amount: '',
      },
    ]);
  }, [tab]);

  useEffect(() => {
    if (searchParams.get('new') === '1' && canWrite) {
      const cpPrefill = searchParams.get('cp') ?? '';
      openNewDoc(cpPrefill);
      setSearchParams(
        (prev) => {
          const p = new URLSearchParams(prev);
          p.delete('new');
          p.delete('cp');
          return p;
        },
        { replace: true },
      );
    }
  }, [searchParams, canWrite, openNewDoc, setSearchParams]);

  const headerBtn = useMemo(() => {
    if (!canWrite) return null;
    return (
      <button type="button" className="btn btn-primary" onClick={() => openNewDoc()}>
        <IconPlus size={15} />
        <span>{tab === 'payable' ? 'New bill' : 'New invoice'}</span>
      </button>
    );
  }, [canWrite, tab, openNewDoc]);
  usePageHeader(headerBtn);

  const load = useCallback(async () => {
    if (!entitySlug) return;
    setLoading(true);
    setError(null);
    try {
      const [cps, accts] = await Promise.all([
        api.listCounterparties(entitySlug),
        api.listAccounts(entitySlug, false),
      ]);
      setCounterparties(cps);
      setAccounts(accts);

      const firstBank = accts.find((a) => a.sub_type === 'bank')?.code ?? '1000';
      setPayBankCode(firstBank);

      const side = tab === 'payable' ? 'ap' : 'ar';
      const docType = tab === 'payable' ? 'bill' : 'invoice';
      const controlCode = tab === 'payable' ? '2000' : '1100';

      const [docList, agingRep, tb] = await Promise.all([
        api.listDocuments(entitySlug, { doc_type: docType }),
        api.aging(entitySlug, side, todayISO()),
        api.trialBalance(entitySlug, { as_of: todayISO() }).catch(() => null),
      ]);
      setDocs(docList);
      setAging(agingRep);
      const ctrl = tb?.accounts.find((a) => a.code === controlCode);
      setGlControlMinor(ctrl ? ctrl.net.amount_minor : 0);
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Failed to load invoices and bills');
    } finally {
      setLoading(false);
    }
  }, [entitySlug, tab]);

  useEffect(() => {
    void load();
  }, [load]);

  // Support deep-linking ?open=<document_id> from Contact profile drawers
  useEffect(() => {
    const openId = searchParams.get('open');
    if (!openId || docs.length === 0) return;
    const match = docs.find((d) => d.id === openId);
    if (!match) return;
    setExpandedId(match.id);
    if (!docDetailCache[match.id]) {
      api
        .getDocument(entitySlug, match.id)
        .then((full) => setDocDetailCache((prev) => ({ ...prev, [match.id]: full })))
        .catch(() => {});
    }
    setParam('open', null);
  }, [searchParams, docs, entitySlug, docDetailCache, setParam]);

  const agingByDocId = useMemo(() => {
    const m = new Map<string, AgingReport['items'][number]>();
    if (aging) {
      for (const item of aging.items) m.set(item.document_id, item);
    }
    return m;
  }, [aging]);

  const filteredDocs = useMemo(() => {
    if (bucketFilter === 'all') return docs;
    return docs.filter((d) => agingByDocId.get(d.id)?.bucket === bucketFilter);
  }, [docs, agingByDocId, bucketFilter]);

  const toggleExpand = async (doc: Document) => {
    if (expandedId === doc.id) {
      setExpandedId(null);
      return;
    }
    setExpandedId(doc.id);
    if (!docDetailCache[doc.id]) {
      try {
        const full = await api.getDocument(entitySlug, doc.id);
        setDocDetailCache((prev) => ({ ...prev, [doc.id]: full }));
      } catch {
        // ignore
      }
    }
  };

  const handleIssue = async (id: string) => {
    setBusyId(id);
    setError(null);
    try {
      await api.issueDocument(entitySlug, id);
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not issue document');
    } finally {
      setBusyId(null);
    }
  };

  const handleVoid = async (id: string) => {
    if (!voidReason.trim()) return;
    setBusyId(id);
    setError(null);
    try {
      await api.voidDocument(entitySlug, id, voidReason.trim());
      setVoidingId(null);
      setVoidReason('');
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not void document');
    } finally {
      setBusyId(null);
    }
  };

  const handleCreateDoc = async (e: FormEvent) => {
    e.preventDefault();
    const validLines = docLines.filter((l) => l.account_code && l.description.trim() && l.amount.trim());
    if (!docCpCode || validLines.length === 0) return;
    setBusyId('create-doc');
    setError(null);
    try {
      await api.createDocument(entitySlug, {
        doc_type: tab === 'payable' ? 'bill' : 'invoice',
        doc_number: docNum.trim() || undefined,
        counterparty_code: docCpCode,
        issue_date: docIssueDate,
        due_date: docDueDate || undefined,
        memo: docMemo.trim() || undefined,
        lines: validLines.map((l) => ({
          account_code: l.account_code,
          description: l.description.trim(),
          amount: l.amount.trim(),
        })),
      });
      setCreatingDoc(false);
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not create document');
    } finally {
      setBusyId(null);
    }
  };

  const handleRecordPayment = async (e: FormEvent) => {
    e.preventDefault();
    if (!payingDoc || !payAmount.trim()) return;
    const cp = counterparties.find((c) => c.id === payingDoc.counterparty_id);
    if (!cp) {
      setError('Could not locate counterparty for payment');
      return;
    }
    setBusyId('record-pay');
    setError(null);
    try {
      await api.recordPayment(entitySlug, {
        direction: tab === 'payable' ? 'outflow' : 'inflow',
        counterparty_code: cp.code,
        bank_account_code: payBankCode,
        payment_date: payDate,
        payment_method: payMethod,
        currency: payCurrency || funcCurrency,
        fx_rate: payCurrency && payCurrency !== funcCurrency ? payFxRate.trim() || undefined : undefined,
        amount: payAmount.trim(),
        reference: payRef.trim() || undefined,
        allocations: [{ document_id: payingDoc.id, amount: payAmount.trim() }],
      });
      setPayingDoc(null);
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not record payment');
    } finally {
      setBusyId(null);
    }
  };

  const controlCode = tab === 'payable' ? '2000' : '1100';
  const agingBuckets: Array<{ key: AgingBucketKey; label: string; amount: AgingReport['current'] | undefined }> = [
    { key: 'current', label: 'Current', amount: aging?.current },
    { key: '1-30', label: '1–30 days', amount: aging?.days_1_30 },
    { key: '31-60', label: '31–60 days', amount: aging?.days_31_60 },
    { key: '61-90', label: '61–90 days', amount: aging?.days_61_90 },
    { key: '90+', label: '90+ days', amount: aging?.days_90_plus },
    { key: 'all', label: 'Total open', amount: aging?.total_open },
  ];

  const tieDiff =
    aging && glControlMinor !== null ? aging.total_open.amount_minor - glControlMinor : 0;

  const draftDocTotal = useMemo(() => {
    const minor = docLines.reduce(
      (sum, ln) => sum + parseDecimalToMinor(ln.amount, funcCurrency),
      0,
    );
    return moneyFromMinor(minor, funcCurrency);
  }, [docLines, funcCurrency]);

  if (redirectCounterparties) {
    return <Navigate to={`/e/${encodeURIComponent(entitySlug)}/contacts/customers`} replace />;
  }

  return (
    <div className="wrap-table">
      {/* 6-Cell Aging Strip inside Card (all amounts show $, highlight only when actively filtering) */}
      {aging && (
        <div className="card aging-strip" role="group" aria-label="Aging buckets">
          {agingBuckets.map((b) => {
            const active = bucketFilter === b.key && b.key !== 'all';
            return (
              <button
                key={b.key}
                type="button"
                className="aging-cell"
                aria-pressed={active}
                onClick={() => setParam('bucket', b.key === 'all' || active ? null : b.key)}
              >
                <span className="t-meta">{b.label}</span>
                <span className="t-card num">
                  <Figure
                    money={b.amount}
                    functionalCurrency={funcCurrency}
                    showCurrency
                    mode="signed"
                  />
                </span>
              </button>
            );
          })}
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

      {/* Receivable / Payable Table inside Card */}
      <>
          <div className="card hide-mobile">
            <div className="table-scroll">
              <table className="lt">
                <thead>
                  <tr>
                    <th style={{ width: '156px' }}>Number</th>
                    <th>{tab === 'payable' ? 'Vendor' : 'Customer'}</th>
                    <th className="col-date">Issued</th>
                    <th className="col-date">Due</th>
                    <th style={{ width: '140px' }}>Status</th>
                    <th className="money col-money">Total</th>
                    <th className="money col-money">Open</th>
                    <th style={{ width: '176px' }} />
                  </tr>
                </thead>
                <tbody>
                  {loading ? (
                    Array.from({ length: 5 }).map((_, i) => (
                      <tr key={i}>
                        <td colSpan={8}><span className="skel" style={{ width: '100%' }} /></td>
                      </tr>
                    ))
                  ) : filteredDocs.length === 0 ? (
                    <tr>
                      <td colSpan={8} className="muted" style={{ padding: '32px 16px' }}>
                        No {tab === 'payable' ? 'bills' : 'invoices'} in this view.
                      </td>
                    </tr>
                  ) : (
                    filteredDocs.map((d, i) => {
                      const openRow = agingByDocId.get(d.id);
                      const openMoney = openRow
                        ? openRow.open_functional
                        : moneyFromMinor(
                            d.status === 'draft' || d.status === 'void' || d.status === 'paid'
                              ? 0
                              : d.functional_total.amount_minor,
                            funcCurrency,
                          );
                      const daysPastDue = openRow?.days_past_due ?? 0;
                      const badge = statusBadge(d.status, daysPastDue);
                      const isExpanded = expandedId === d.id;
                      const full = docDetailCache[d.id];
                      const canVoidDoc = canWrite && d.status === 'issued';
                      const canPayDoc =
                        canWrite && (d.status === 'issued' || d.status === 'partial') && openMoney.amount_minor > 0;
                      return (
                        <Fragment key={d.id}>
                          <tr aria-selected={isExpanded} style={{ cursor: 'pointer' }} onClick={() => void toggleExpand(d)}>
                            <td className="mono" style={{ whiteSpace: 'nowrap' }}>
                              <span style={{ display: 'inline-flex', alignItems: 'center', gap: '4px' }}>
                                <IconChevron size={13} style={{ transform: isExpanded ? 'rotate(0deg)' : 'rotate(-90deg)' }} />
                                {d.doc_number}
                              </span>
                            </td>
                            <td className="truncate" style={{ fontWeight: 500 }}>
                              {d.counterparty_name || d.counterparty_id}
                            </td>
                            <td className="date muted">{formatDateCompact(d.issue_date)}</td>
                            <td className="date muted">{formatDateCompact(d.due_date)}</td>
                            <td>
                              <span className={`tag ${badge.cls}`}>{badge.label}</span>
                            </td>
                            <td className="money">
                              <Figure money={d.functional_total} functionalCurrency={funcCurrency} showCurrency={i === 0} mode="signed" />
                            </td>
                            <td className="money balance">
                              <Figure
                                money={openMoney}
                                functionalCurrency={funcCurrency}
                                showCurrency={i === 0 && openMoney.amount_minor > 0}
                                mode="signed"
                              />
                            </td>
                            <td onClick={(e) => e.stopPropagation()} style={{ textAlign: 'right' }}>
                              <div style={{ display: 'inline-flex', gap: '14px', alignItems: 'center' }}>
                                {canWrite && d.status === 'draft' && (
                                  <button
                                    type="button"
                                    className="btn-link t-meta"
                                    disabled={busyId === d.id}
                                    onClick={() => void handleIssue(d.id)}
                                  >
                                    Issue
                                  </button>
                                )}
                                {canPayDoc && (
                                  <button
                                    type="button"
                                    className="btn-link t-meta"
                                    onClick={() => {
                                      setVoidingId(null);
                                      setPayingDoc(d);
                                      const nativeMoney = openRow ? openRow.open_native : d.native_total;
                                      setPayCurrency(nativeMoney.currency || funcCurrency);
                                      setPayFxRate(d.fx_rate || '');
                                      setPayAmount(nativeMoney.amount);
                                      setPayDate(todayISO());
                                      setPayRef(d.doc_number);
                                    }}
                                  >
                                    {tab === 'payable' ? 'Record payment' : 'Record receipt'}
                                  </button>
                                )}
                                {canVoidDoc && (
                                  <button
                                    type="button"
                                    className="btn-link t-meta muted row-hover-action"
                                    disabled={busyId === d.id}
                                    onClick={() => {
                                      setPayingDoc(null);
                                      setVoidingId(d.id);
                                      setVoidReason('');
                                    }}
                                  >
                                    Void
                                  </button>
                                )}
                              </div>
                            </td>
                          </tr>
                          {voidingId === d.id && (
                            <tr>
                              <td colSpan={8} style={{ background: 'var(--subtle)', padding: '12px 16px' }}>
                                <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                                  <span className="t-meta" style={{ fontWeight: 600 }}>
                                    Void {d.doc_number} (posts an immutable reversing entry)
                                  </span>
                                  <input
                                    type="text"
                                    className="input"
                                    placeholder="Reason for voiding (required)"
                                    value={voidReason}
                                    onChange={(e) => setVoidReason(e.target.value)}
                                    style={{ width: '260px' }}
                                    autoFocus
                                  />
                                  <button
                                    type="button"
                                    className="btn btn-danger-solid btn-sm"
                                    disabled={!voidReason.trim() || busyId === d.id}
                                    onClick={() => void handleVoid(d.id)}
                                  >
                                    {busyId === d.id ? 'Voiding…' : 'Confirm void'}
                                  </button>
                                  <button
                                    type="button"
                                    className="btn btn-sm"
                                    onClick={() => setVoidingId(null)}
                                  >
                                    Cancel
                                  </button>
                                </div>
                              </td>
                            </tr>
                          )}
                          {isExpanded && (
                            <tr>
                              <td colSpan={8} style={{ background: 'var(--subtle)', padding: '14px 20px' }}>
                                {full?.lines && full.lines.length > 0 ? (
                                  <div style={{ background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 'var(--r-control)', overflow: 'clip' }}>
                                    <table className="lt dense">
                                      <tbody>
                                        {full.lines.map((ln) => (
                                          <tr key={ln.id}>
                                            <td className="mono muted col-code">{ln.account_code}</td>
                                            <td>{ln.description}</td>
                                            <td className="money col-money">
                                              <Figure money={ln.functional} functionalCurrency={funcCurrency} mode="signed" />
                                            </td>
                                          </tr>
                                        ))}
                                      </tbody>
                                    </table>
                                  </div>
                                ) : (
                                  <span className="t-meta muted">Loading document lines…</span>
                                )}
                              </td>
                            </tr>
                          )}
                        </Fragment>
                      );
                    })
                  )}
                </tbody>
              </table>
            </div>
          </div>

          {/* Mobile 60px Rows inside Card */}
          <div className="card show-mobile">
            {loading ? (
              <div style={{ padding: '16px' }}>
                <span className="skel" style={{ width: '100%', height: '24px' }} />
              </div>
            ) : filteredDocs.length === 0 ? (
              <div className="muted" style={{ padding: '24px 16px' }}>
                No {tab === 'payable' ? 'bills' : 'invoices'} in this view.
              </div>
            ) : (
              filteredDocs.map((d) => {
                const openRow = agingByDocId.get(d.id);
                const openMoney = openRow
                  ? openRow.open_functional
                  : moneyFromMinor(
                      d.status === 'draft' || d.status === 'void' || d.status === 'paid'
                        ? 0
                        : d.functional_total.amount_minor,
                      funcCurrency,
                    );
                const daysPastDue = openRow?.days_past_due ?? 0;
                const badge = statusBadge(d.status, daysPastDue);
                const canPayDoc =
                  canWrite && (d.status === 'issued' || d.status === 'partial') && openMoney.amount_minor > 0;
                return (
                  <div key={d.id} className="mobile-row" style={{ cursor: 'default' }}>
                    <div className="mobile-row-left">
                      <span className="truncate" style={{ fontWeight: 500 }}>
                        {d.counterparty_name || d.doc_number}
                      </span>
                      <span className="t-meta muted">
                        <span className="mono">{d.doc_number}</span> &middot;{' '}
                        <span className={`tag ${badge.cls}`}>{badge.label}</span>
                      </span>
                    </div>
                    <div className="mobile-row-right">
                      <span className="num" style={{ fontWeight: 600 }}>
                        <Figure money={openMoney.amount_minor > 0 ? openMoney : d.functional_total} functionalCurrency={funcCurrency} showCurrency mode="signed" />
                      </span>
                      {canPayDoc && (
                        <button
                          type="button"
                          className="btn-link t-meta"
                          onClick={() => {
                            setPayingDoc(d);
                            const nativeMoney = openRow ? openRow.open_native : d.native_total;
                            setPayCurrency(nativeMoney.currency || funcCurrency);
                            setPayFxRate(d.fx_rate || '');
                            setPayAmount(nativeMoney.amount);
                            setPayDate(todayISO());
                            setPayRef(d.doc_number);
                          }}
                        >
                          {tab === 'payable' ? 'Record payment' : 'Record receipt'}
                        </button>
                      )}
                    </div>
                  </div>
                );
              })
            )}
          </div>

          {aging && glControlMinor !== null && (
            <div
              className={`t-meta ${tieDiff !== 0 ? 'text-warning' : 'muted'}`}
              style={{ marginTop: '14px', display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}
            >
              <span>
                Open {tab === 'payable' ? 'bills' : 'invoices'}{' '}
                <strong style={{ color: 'var(--ink)' }}>
                  <Figure money={aging.total_open} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                </strong>{' '}
                &middot; Account <span className="mono">{controlCode}</span> balance{' '}
                <strong style={{ color: 'var(--ink)' }}>
                  <Figure money={moneyFromMinor(glControlMinor, funcCurrency)} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                </strong>
              </span>
              {tieDiff === 0 ? (
                <span className="proof-badge">
                  <IconTie size={13} tied />
                  <span>Tied to ledger</span>
                </span>
              ) : (
                <span>(Aging excludes unapplied credit notes)</span>
              )}
            </div>
          )}
        </>

      {/* 720px Drawer: New Invoice / Bill */}
      <Drawer
        open={creatingDoc}
        onClose={() => setCreatingDoc(false)}
        title={tab === 'payable' ? 'New vendor bill' : 'New customer invoice'}
        subtitle="Saved as a draft until issued"
        icon={tab === 'payable' ? <IconBill size={18} /> : <IconInvoice size={18} />}
        size={720}
        footer={
          <>
            <div className="num" style={{ fontWeight: 600 }}>
              <span className="t-meta muted" style={{ marginRight: '8px', fontWeight: 500 }}>
                Total
              </span>
              <Figure
                money={draftDocTotal}
                functionalCurrency={funcCurrency}
                showCurrency
                mode="proof"
              />
            </div>
            <div style={{ display: 'flex', gap: '8px' }}>
              <button type="button" className="btn" onClick={() => setCreatingDoc(false)}>
                Cancel
              </button>
              <button
                type="submit"
                form="obk-doc-form"
                className="btn btn-primary"
                disabled={busyId === 'create-doc'}
              >
                {busyId === 'create-doc' ? 'Saving…' : 'Create draft'}
              </button>
            </div>
          </>
        }
      >
        <form id="obk-doc-form" onSubmit={handleCreateDoc} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">{tab === 'payable' ? 'Vendor' : 'Customer'}</label>
              <select className="select" required value={docCpCode} onChange={(e) => setDocCpCode(e.target.value)}>
                <option value="">{tab === 'payable' ? 'Select vendor…' : 'Select customer…'}</option>
                {counterparties.map((c) => (
                  <option key={c.id} value={c.code}>
                    {c.name} ({c.code})
                  </option>
                ))}
              </select>
            </div>
            <div className="field">
              <label className="field-label">Document number</label>
              <input className="input mono" placeholder="Auto or INV-001" value={docNum} onChange={(e) => setDocNum(e.target.value)} />
            </div>
          </div>

          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">Issue date</label>
              <input type="date" className="input date" required value={docIssueDate} onChange={(e) => setDocIssueDate(e.target.value)} />
            </div>
            <div className="field">
              <label className="field-label">Due date</label>
              <input type="date" className="input date" value={docDueDate} onChange={(e) => setDocDueDate(e.target.value)} />
            </div>
          </div>

          <div className="t-meta">Line items</div>
          {docLines.map((ln) => (
            <div
              key={ln.key}
              style={{ display: 'grid', gridTemplateColumns: '280px minmax(0, 1fr) 124px', gap: '8px' }}
            >
              <AccountPicker
                accounts={accounts}
                value={ln.account_code}
                onChange={(code) =>
                  setDocLines((prev) => prev.map((x) => (x.key === ln.key ? { ...x, account_code: code } : x)))
                }
              />
              <input
                className="input"
                required
                placeholder="Description"
                value={ln.description}
                onChange={(e) =>
                  setDocLines((prev) => prev.map((x) => (x.key === ln.key ? { ...x, description: e.target.value } : x)))
                }
              />
              <input
                className="input num"
                required
                inputMode="decimal"
                placeholder="0.00"
                style={{ textAlign: 'right' }}
                value={ln.amount}
                onChange={(e) =>
                  setDocLines((prev) => prev.map((x) => (x.key === ln.key ? { ...x, amount: e.target.value } : x)))
                }
              />
            </div>
          ))}

          <div>
            <button
              type="button"
              className="btn btn-sm"
              onClick={() =>
                setDocLines((prev) => [
                  ...prev,
                  { key: String(Date.now()), account_code: tab === 'payable' ? '6300' : '4000', description: '', amount: '' },
                ])
              }
            >
              + Add line
            </button>
          </div>
        </form>
      </Drawer>

      {/* 480px Drawer: Record Payment / Receipt */}
      <Drawer
        open={Boolean(payingDoc)}
        onClose={() => setPayingDoc(null)}
        title={tab === 'payable' ? 'Record payment' : 'Record receipt'}
        subtitle={payingDoc ? `${payingDoc.doc_number} · ${payingDoc.counterparty_name}` : ''}
        icon={tab === 'payable' ? <IconBill size={18} /> : <IconInvoice size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setPayingDoc(null)}>
              Cancel
            </button>
            <button
              type="submit"
              form="obk-pay-form"
              className="btn btn-primary"
              disabled={busyId === 'record-pay'}
            >
              {busyId === 'record-pay' ? 'Posting…' : tab === 'payable' ? 'Record payment' : 'Record receipt'}
            </button>
          </>
        }
      >
        <form id="obk-pay-form" onSubmit={handleRecordPayment} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">Date</label>
              <input type="date" className="input date" required value={payDate} onChange={(e) => setPayDate(e.target.value)} />
            </div>
            <div className="field">
              <label className="field-label">Method</label>
              <select className="select" value={payMethod} onChange={(e) => setPayMethod(e.target.value)}>
                <option value="ach">ACH</option>
                <option value="wire">Wire</option>
                <option value="check">Check</option>
                <option value="card">Card</option>
                <option value="stripe">Stripe</option>
              </select>
            </div>
          </div>

          <div className="field">
            <label className="field-label">Bank account</label>
            <AccountPicker accounts={accounts} value={payBankCode} onChange={setPayBankCode} />
          </div>

          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">Amount ({payCurrency || funcCurrency})</label>
              <input
                className="input num"
                required
                value={payAmount}
                onChange={(e) => setPayAmount(e.target.value)}
                style={{ textAlign: 'right' }}
              />
            </div>
            {payCurrency && payCurrency !== funcCurrency ? (
              <div className="field">
                <label className="field-label">FX rate → {funcCurrency}</label>
                <input
                  className="input num"
                  required
                  placeholder="1.0000"
                  value={payFxRate}
                  onChange={(e) => setPayFxRate(e.target.value)}
                  style={{ textAlign: 'right' }}
                />
              </div>
            ) : (
              <div className="field">
                <label className="field-label">Reference</label>
                <input className="input" placeholder="Optional ref" value={payRef} onChange={(e) => setPayRef(e.target.value)} />
              </div>
            )}
          </div>

          {payCurrency && payCurrency !== funcCurrency && (
            <div className="field">
              <label className="field-label">Reference</label>
              <input className="input" placeholder="Optional ref" value={payRef} onChange={(e) => setPayRef(e.target.value)} />
            </div>
          )}
        </form>
      </Drawer>
    </div>
  );
}
