import { useCallback, useEffect, useMemo, useState } from 'react';
import { useParams, useSearchParams } from 'react-router-dom';
import { Figure } from '../components/Figure';
import { ProofInline } from '../components/Proof';
import { Segmented } from '../components/Segmented';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import { formatDateCompact, formatDateLong } from '../lib/dates';
import { formatCount, moneyFromMinor, parseDecimalToMinor } from '../lib/money';
import type { Account, EntryPreview, Proposal } from '../lib/types';

type ProposalFilter = 'pending' | 'approved' | 'rejected' | 'all';

function formatRoleLabel(role: string): string {
  switch (role) {
    case 'agent_proposer':
      return 'Agent';
    case 'accountant':
      return 'Accountant';
    case 'owner':
      return 'Owner';
    case 'cpa_readonly':
      return 'CPA';
    default:
      return role.replace(/_/g, ' ');
  }
}

export function ProposalsPage() {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const { actor, entities, can, setEntityProposalCount } = useApp();

  // Primary CTA ("Approve & post") lives in the detail footer — no header CTA (§4)
  usePageHeader(null, '', { hideDefaultCTA: true });

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const canApprove = can('proposal:review');

  const rawStatus = searchParams.get('status');
  const statusFilter: ProposalFilter =
    rawStatus === 'approved' || rawStatus === 'rejected' || rawStatus === 'all'
      ? rawStatus
      : 'pending';

  const [proposals, setProposals] = useState<Proposal[]>([]);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [selectedId, setSelectedId] = useState<string>('');
  const [serverPreview, setServerPreview] = useState<EntryPreview | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    if (!entitySlug) return;
    setLoading(true);
    setError(null);
    try {
      const [list, accts] = await Promise.all([
        api.listProposals(entitySlug, statusFilter === 'all' ? undefined : statusFilter),
        api.listAccounts(entitySlug, true),
      ]);
      setProposals(list);
      setAccounts(accts);
      if (statusFilter === 'pending') {
        setEntityProposalCount(entitySlug, list.length);
      }
      setSelectedId((prev) => (list.some((p) => p.id === prev) ? prev : (list[0]?.id ?? '')));
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Failed to load agent proposals');
    } finally {
      setLoading(false);
    }
  }, [entitySlug, statusFilter, setEntityProposalCount]);

  useEffect(() => {
    void load();
  }, [load]);

  const accountByCode = useMemo(() => {
    const m = new Map<string, Account>();
    for (const a of accounts) m.set(a.code, a);
    return m;
  }, [accounts]);

  const selected = useMemo(
    () => proposals.find((p) => p.id === selectedId) ?? proposals[0] ?? null,
    [proposals, selectedId],
  );

  const verifySelected = useCallback(
    (proposal: Proposal, signal?: AbortSignal) => {
      setPreviewLoading(true);
      setPreviewError(null);
      setServerPreview(null);
      api
        .previewEntry(entitySlug, proposal.payload, signal)
        .then(setServerPreview)
        .catch((err) => {
          if (err?.name === 'AbortError') return;
          setServerPreview(null);
          setPreviewError(err instanceof ApiError ? err.detail : 'Could not verify balance with server');
        })
        .finally(() => {
          if (!signal?.aborted) setPreviewLoading(false);
        });
    },
    [entitySlug],
  );

  useEffect(() => {
    if (!selected || !entitySlug) {
      setServerPreview(null);
      setPreviewError(null);
      setPreviewLoading(false);
      return;
    }
    const ctrl = new AbortController();
    verifySelected(selected, ctrl.signal);
    return () => ctrl.abort();
  }, [selected, entitySlug, verifySelected]);

  const isSelfProposal = Boolean(selected && actor && selected.proposer_id === actor.id);

  // §0 Bug fix: require confirmed serverPreview?.balanced && !serverPreview.period_locked before enabling Approve!
  const approveAllowed = Boolean(
    canApprove &&
      !busy &&
      !previewLoading &&
      serverPreview?.balanced &&
      !serverPreview.period_locked,
  );

  const handleDecision = async (action: 'approve' | 'reject') => {
    if (!selected) return;
    setBusy(true);
    setError(null);
    try {
      if (action === 'approve') {
        await api.approveProposal(entitySlug, selected.id, note.trim() || undefined);
      } else {
        await api.rejectProposal(entitySlug, selected.id, note.trim() || 'Rejected in web UI');
      }
      setNote('');
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : `Could not ${action} proposal`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="wrap-table">
      <div className="filter-bar">
        <Segmented
          options={[
            { value: 'pending', label: 'Pending' },
            { value: 'approved', label: 'Approved' },
            { value: 'rejected', label: 'Rejected' },
            { value: 'all', label: 'All' },
          ]}
          value={statusFilter}
          onChange={(v) => setSearchParams(v === 'pending' ? {} : { status: v }, { replace: true })}
          variant="pill"
          ariaLabel="Proposal status"
        />
        <span className="t-meta muted num">
          {loading ? '' : `${formatCount(proposals.length)} ${proposals.length === 1 ? 'proposal' : 'proposals'}`}
        </span>
      </div>

      {error && (
        <div className="notice notice-danger" style={{ marginBottom: '16px' }} role="alert">
          <span>{error}</span>
          <button type="button" className="btn btn-sm" onClick={() => void load()}>
            Retry
          </button>
        </div>
      )}

      {loading ? (
        <div className="card card-pad">
          <span className="skel" style={{ width: '100%', height: '32px' }} />
        </div>
      ) : proposals.length === 0 ? (
        <div className="card card-pad">
          <p className="muted" style={{ margin: 0 }}>
            No {statusFilter === 'all' ? '' : `${statusFilter} `}agent proposals.
          </p>
        </div>
      ) : (
        <div className="split-proposals">
          <div className="card" role="listbox" aria-label="Agent proposals">
            {proposals.map((p) => {
              const drMinor = p.payload.lines
                .filter((l) => l.direction === 'debit')
                .reduce(
                  (s, l) =>
                    s +
                    (l.amount_minor !== undefined
                      ? l.amount_minor
                      : parseDecimalToMinor(l.amount, l.currency || funcCurrency)),
                  0,
                );
              return (
                <button
                  key={p.id}
                  type="button"
                  role="option"
                  aria-selected={selected?.id === p.id}
                  className="proposal-list-item"
                  onClick={() => {
                    setSelectedId(p.id);
                    setNote('');
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', gap: '10px', alignItems: 'baseline' }}>
                    <span style={{ fontWeight: 500 }} className="truncate">
                      {p.payload.description}
                    </span>
                    <span className="num" style={{ fontWeight: 500, flexShrink: 0 }}>
                      <Figure
                        money={moneyFromMinor(drMinor, funcCurrency)}
                        functionalCurrency={funcCurrency}
                        showCurrency
                        mode="unsigned"
                      />
                    </span>
                  </div>
                  <div className="t-meta muted" style={{ display: 'flex', justifyContent: 'space-between', gap: '8px' }}>
                    <span className="truncate">
                      {p.proposer_label || p.proposer_id} &middot; {formatRoleLabel(p.proposer_role)}
                    </span>
                    <span className="date">{formatDateCompact(p.payload.entry_date)}</span>
                  </div>
                </button>
              );
            })}
          </div>

          {selected && (
            <div className="card">
              <div className="proposal-detail-body card-pad">
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: '12px', marginBottom: '16px' }}>
                  <div>
                    <h2 className="t-card" style={{ marginBottom: '4px' }}>
                      {selected.payload.description}
                    </h2>
                    <div className="t-meta muted">
                      Entry date {formatDateLong(selected.payload.entry_date)} &middot; Proposed by{' '}
                      <strong>{selected.proposer_label || selected.proposer_id}</strong> ({formatRoleLabel(selected.proposer_role)})
                      {selected.payload.reference ? ` · Ref ${selected.payload.reference}` : ''}
                    </div>
                  </div>
                  <span
                    className={`tag ${
                      selected.status === 'approved'
                        ? 'tag-positive'
                        : selected.status === 'rejected'
                          ? 'tag-danger'
                          : 'tag-accent'
                    }`}
                  >
                    {selected.status === 'pending'
                      ? 'Pending'
                      : selected.status === 'approved'
                        ? 'Approved'
                        : 'Rejected'}
                  </span>
                </div>

                {selected.payload.memo && (
                  <p className="muted" style={{ margin: '0 0 16px' }}>
                    {selected.payload.memo}
                  </p>
                )}

                {previewError && (
                  <div className="notice notice-danger" style={{ marginBottom: '14px' }} role="alert">
                    <span>{previewError}</span>
                    <button
                      type="button"
                      className="btn btn-sm"
                      onClick={() => verifySelected(selected)}
                    >
                      Retry
                    </button>
                  </div>
                )}

                <div className="table-scroll">
                  <table className="lt dense">
                      <thead>
                        <tr>
                          <th className="col-code" style={{ position: 'static' }}>Code</th>
                          <th style={{ position: 'static' }}>Account / Memo</th>
                          <th className="money col-money" style={{ position: 'static' }}>Debit</th>
                          <th className="money col-money" style={{ position: 'static' }}>Credit</th>
                        </tr>
                      </thead>
                      <tbody>
                        {(serverPreview?.lines ?? []).length > 0
                          ? serverPreview!.lines.map((ln, idx) => (
                              <tr key={ln.line_no}>
                                <td className="mono muted">{ln.account_code}</td>
                                <td className={ln.direction === 'credit' ? 'je-credit-indent' : ''}>
                                  <span style={{ fontWeight: 500 }}>
                                    {ln.account_name || accountByCode.get(ln.account_code)?.name || ln.account_code}
                                  </span>
                                  {ln.memo && <span className="t-meta muted"> — {ln.memo}</span>}
                                </td>
                                <td className="money">
                                  {ln.direction === 'debit' ? (
                                    <Figure money={ln.functional} functionalCurrency={funcCurrency} showCurrency={idx === 0} mode="unsigned" />
                                  ) : null}
                                </td>
                                <td className="money">
                                  {ln.direction === 'credit' ? (
                                    <Figure money={ln.functional} functionalCurrency={funcCurrency} showCurrency={idx === 1} mode="unsigned" />
                                  ) : null}
                                </td>
                              </tr>
                            ))
                          : selected.payload.lines.map((ln, idx) => {
                              const ccy = ln.currency || funcCurrency;
                              const minor =
                                ln.amount_minor !== undefined
                                  ? ln.amount_minor
                                  : parseDecimalToMinor(ln.amount, ccy);
                              const money = moneyFromMinor(minor, ccy);
                              const acctName = accountByCode.get(ln.account_code)?.name ?? ln.account_code;
                              return (
                                <tr key={idx}>
                                  <td className="mono muted">{ln.account_code}</td>
                                  <td className={ln.direction === 'credit' ? 'je-credit-indent' : ''}>
                                    <span style={{ fontWeight: 500 }}>{acctName}</span>
                                    {ln.memo && <span className="t-meta muted"> — {ln.memo}</span>}
                                  </td>
                                  <td className="money">
                                    {ln.direction === 'debit' ? (
                                      <Figure money={money} functionalCurrency={funcCurrency} showCurrency={idx === 0} mode="unsigned" />
                                    ) : null}
                                  </td>
                                  <td className="money">
                                    {ln.direction === 'credit' ? (
                                      <Figure money={money} functionalCurrency={funcCurrency} showCurrency={idx === 1} mode="unsigned" />
                                    ) : null}
                                  </td>
                                </tr>
                              );
                            })}

                        {serverPreview && (
                          <tr className={serverPreview.balanced && !serverPreview.period_locked ? 'lt-proof' : 'lt-subtotal'}>
                            <td />
                            <td>
                              Total{' '}
                              <span style={{ marginLeft: '10px' }}>
                                <ProofInline
                                  proven={serverPreview.balanced && !serverPreview.period_locked}
                                  loading={previewLoading}
                                  label="Balanced"
                                  outByMinor={
                                    serverPreview.total_debit.amount_minor -
                                    serverPreview.total_credit.amount_minor
                                  }
                                  currency={funcCurrency}
                                  failText={serverPreview.period_locked ? 'Period locked' : undefined}
                                />
                              </span>
                            </td>
                            <td className="money">
                              <Figure money={serverPreview.total_debit} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                            </td>
                            <td className="money">
                              <Figure money={serverPreview.total_credit} functionalCurrency={funcCurrency} showCurrency mode="proof" />
                            </td>
                          </tr>
                        )}
                      </tbody>
                    </table>
                </div>

                {selected.status !== 'pending' && selected.review_note && (
                  <div className="t-meta muted" style={{ marginTop: '14px' }}>
                    Decision note: {selected.review_note}
                  </div>
                )}
              </div>

              {selected.status === 'pending' && (
                <div className="proposal-sticky-foot">
                  <input
                    type="text"
                    className="input"
                    placeholder="Optional audit note…"
                    value={note}
                    onChange={(e) => setNote(e.target.value)}
                  />
                  {isSelfProposal ? (
                    <span className="t-meta text-warning">
                      No self-approval: a different actor must approve.
                    </span>
                  ) : (
                    <>
                      <button
                        type="button"
                        className="btn btn-danger"
                        disabled={!canApprove || busy}
                        onClick={() => void handleDecision('reject')}
                      >
                        Reject
                      </button>
                      <button
                        type="button"
                        className="btn btn-primary"
                        disabled={!approveAllowed}
                        onClick={() => void handleDecision('approve')}
                      >
                        {busy ? 'Posting…' : 'Approve & post'}
                      </button>
                    </>
                  )}
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
