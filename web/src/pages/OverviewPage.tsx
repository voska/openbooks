import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { Figure } from '../components/Figure';
import {
  IconBank,
  IconBankReview,
  IconBill,
  IconCard,
  IconChevron,
  IconContacts,
  IconInvoice,
  IconJournal,
  IconPlus,
  IconProposals,
  IconReceipt,
  IconReimbursements,
  IconSchedule,
  IconUpload,
} from '../components/Icons';
import { ProfitChart } from '../components/ProfitChart';
import { Segmented } from '../components/Segmented';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import {
  fiscalYearStartISO,
  formatDateCompact,
  todayISO,
} from '../lib/dates';
import { formatCount, moneyFromMinor, parseDecimalToMinor } from '../lib/money';
import type {
  Account,
  AgingReport,
  BalanceSheetReport,
  ExpenseClaim,
  MonthlyProfitBucket,
  MonthlyProfitReport,
  Proposal,
  Schedule,
  StagedSummary,
} from '../lib/types';

type ProfitRange = 'ytd' | '12m';

interface BlockState<T> {
  data: T | null;
  loading: boolean;
  error: string | null;
}

function initBlock<T>(): BlockState<T> {
  return { data: null, loading: true, error: null };
}

function useDelayedFlag(active: boolean, delayMs = 150): boolean {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    if (!active) {
      setShown(false);
      return;
    }
    const id = window.setTimeout(() => setShown(true), delayMs);
    return () => window.clearTimeout(id);
  }, [active, delayMs]);
  return shown;
}

const MONTH_NAMES_LONG = [
  'January',
  'February',
  'March',
  'April',
  'May',
  'June',
  'July',
  'August',
  'September',
  'October',
  'November',
  'December',
];

function formatMonthLong(ym: string): string {
  const [yStr, mStr] = ym.split('-');
  const m = parseInt(mStr ?? '', 10);
  if (!yStr || Number.isNaN(m) || m < 1 || m > 12) return ym;
  return `${MONTH_NAMES_LONG[m - 1]} ${yStr}`;
}

/** First calendar day of the month 11 months before asOf (inclusive 12-month window). */
function startOf12MonthWindow(asOfISO: string): string {
  const [yStr, mStr] = asOfISO.split('-');
  const y = parseInt(yStr ?? '2026', 10);
  const m = parseInt(mStr ?? '1', 10);
  const d = new Date(Date.UTC(y, m - 1 - 11, 1));
  const yy = d.getUTCFullYear();
  const mm = String(d.getUTCMonth() + 1).padStart(2, '0');
  return `${yy}-${mm}-01`;
}

function sumProposalDebitsMinor(proposals: Proposal[], funcCurrency: string): number {
  let total = 0;
  for (const p of proposals) {
    for (const ln of p.payload?.lines ?? []) {
      if (ln.direction !== 'debit') continue;
      if (typeof ln.amount_minor === 'number' && Number.isFinite(ln.amount_minor)) {
        total += Math.abs(ln.amount_minor);
      } else if (ln.amount) {
        total += Math.abs(parseDecimalToMinor(ln.amount, ln.currency || funcCurrency));
      }
    }
  }
  return total;
}

export function OverviewPage() {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const navigate = useNavigate();
  const { entities, can, paletteOpen, setEntityUnmatchedCount, setEntityProposalCount } = useApp();

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const basis = currentEntity?.default_basis ?? 'accrual';
  const asOf = useMemo(() => todayISO(), []);
  const fyStart = useMemo(
    () => fiscalYearStartISO(currentEntity?.fiscal_year_start_month ?? 1, asOf),
    [currentEntity?.fiscal_year_start_month, asOf],
  );
  const start12m = useMemo(() => startOf12MonthWindow(asOf), [asOf]);
  const base = `/e/${encodeURIComponent(entitySlug)}`;

  const [newMenuOpen, setNewMenuOpen] = useState(false);
  const newMenuRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (paletteOpen) setNewMenuOpen(false);
  }, [paletteOpen]);

  useEffect(() => {
    if (!newMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (newMenuRef.current && !newMenuRef.current.contains(e.target as Node)) {
        setNewMenuOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setNewMenuOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey);
    };
  }, [newMenuOpen]);

  const canPost = can('entry:post');
  const canPropose = can('entry:propose');
  const canSync = can('source:sync');
  const canContact = can('account:write');
  const canClaim = can('claim:submit');
  const canUploadReceipt = can('attachment:write');

  const headerCTA = useMemo(() => {
    if (!canPost && !canPropose && !canSync && !canContact && !canClaim && !canUploadReceipt) {
      return null;
    }
    return (
      <div className="popover-anchor" ref={newMenuRef}>
        <button
          type="button"
          className="btn btn-primary"
          aria-expanded={newMenuOpen}
          aria-haspopup="menu"
          onClick={() => setNewMenuOpen((o) => !o)}
        >
          <IconPlus size={15} />
          <span>New</span>
          <IconChevron size={14} />
        </button>
        {newMenuOpen && (
          <div className="popover popover-right" role="menu" aria-label="Create new">
            {canPost && (
              <>
                <button
                  type="button"
                  role="menuitem"
                  className="popover-item"
                  onClick={() => {
                    setNewMenuOpen(false);
                    navigate(`${base}/documents?tab=receivable&new=1`);
                  }}
                >
                  <span className="popover-item-left">
                    <IconInvoice size={16} />
                    <span>Invoice</span>
                  </span>
                </button>
                <button
                  type="button"
                  role="menuitem"
                  className="popover-item"
                  onClick={() => {
                    setNewMenuOpen(false);
                    navigate(`${base}/documents?tab=payable&new=1`);
                  }}
                >
                  <span className="popover-item-left">
                    <IconBill size={16} />
                    <span>Bill</span>
                  </span>
                </button>
              </>
            )}
            {canContact && (
              <button
                type="button"
                role="menuitem"
                className="popover-item"
                onClick={() => {
                  setNewMenuOpen(false);
                  navigate(`${base}/contacts/customers?new=1`);
                }}
              >
                <span className="popover-item-left">
                  <IconContacts size={16} />
                  <span>Contact</span>
                </span>
              </button>
            )}
            {canClaim && (
              <button
                type="button"
                role="menuitem"
                className="popover-item"
                onClick={() => {
                  setNewMenuOpen(false);
                  navigate(`${base}/transactions/reimbursements?new=1`);
                }}
              >
                <span className="popover-item-left">
                  <IconReimbursements size={16} />
                  <span>Reimbursement</span>
                </span>
              </button>
            )}
            {(canPost || canPropose) && (
              <button
                type="button"
                role="menuitem"
                className="popover-item"
                onClick={() => {
                  setNewMenuOpen(false);
                  navigate(`${base}/transactions/entries?new=1`);
                }}
              >
                <span className="popover-item-left">
                  <IconJournal size={16} />
                  <span>Journal entry</span>
                </span>
              </button>
            )}
            {(canSync || canUploadReceipt) && <div className="popover-divider" />}
            {canSync && (
              <button
                type="button"
                role="menuitem"
                className="popover-item"
                onClick={() => {
                  setNewMenuOpen(false);
                  navigate(`${base}/inbox/bank?import=1`);
                }}
              >
                <span className="popover-item-left">
                  <IconUpload size={16} />
                  <span>Import statement</span>
                </span>
              </button>
            )}
            {canUploadReceipt && (
              <button
                type="button"
                role="menuitem"
                className="popover-item"
                onClick={() => {
                  setNewMenuOpen(false);
                  navigate(`${base}/transactions/receipts?upload=1`);
                }}
              >
                <span className="popover-item-left">
                  <IconReceipt size={16} />
                  <span>Upload receipt</span>
                </span>
              </button>
            )}
          </div>
        )}
      </div>
    );
  }, [canPost, canPropose, canSync, canContact, canClaim, canUploadReceipt, newMenuOpen, navigate, base]);

  usePageHeader(headerCTA, '', { hideDefaultCTA: true });

  const [profitRange, setProfitRange] = useState<ProfitRange>('ytd');
  const [hoveredBucket, setHoveredBucket] = useState<MonthlyProfitBucket | null>(null);

  const [position, setPosition] = useState<{
    loading: boolean;
    error: string | null;
    bs: BalanceSheetReport | null;
    accounts: Account[];
  }>({ loading: true, error: null, bs: null, accounts: [] });

  const [monthlyPnl, setMonthlyPnl] = useState<BlockState<MonthlyProfitReport>>(initBlock);
  const [arAging, setArAging] = useState<BlockState<AgingReport>>(initBlock);
  const [apAging, setApAging] = useState<BlockState<AgingReport>>(initBlock);
  const [queueSum, setQueueSum] = useState<BlockState<StagedSummary>>(initBlock);
  const [proposals, setProposals] = useState<BlockState<Proposal[]>>(initBlock);
  const [claims, setClaims] = useState<BlockState<ExpenseClaim[]>>(initBlock);
  const [schedules, setSchedules] = useState<BlockState<Schedule[]>>(initBlock);

  const pnlReqSeqRef = useRef(0);
  const opReqSeqRef = useRef(0);
  const posReqSeqRef = useRef(0);

  const loadPosition = useCallback(async () => {
    if (!entitySlug) return;
    const seq = ++posReqSeqRef.current;
    setPosition((p) => ({ ...p, loading: true, error: null }));
    try {
      const [bs, accounts] = await Promise.all([
        api.balanceSheet(entitySlug, asOf),
        api.listAccounts(entitySlug, false),
      ]);
      if (posReqSeqRef.current !== seq) return;
      setPosition({ loading: false, error: null, bs, accounts });
    } catch (e) {
      if (posReqSeqRef.current !== seq) return;
      setPosition({
        loading: false,
        error: e instanceof ApiError ? e.detail : 'Failed to load balances',
        bs: null,
        accounts: [],
      });
    }
  }, [entitySlug, asOf]);

  const pnlFrom = profitRange === 'ytd' ? fyStart : start12m;

  const loadMonthlyPnl = useCallback(() => {
    if (!entitySlug) return;
    const seq = ++pnlReqSeqRef.current;
    setMonthlyPnl({ data: null, loading: true, error: null });
    api
      .monthlyProfitAndLoss(entitySlug, { from: pnlFrom, to: asOf, basis })
      .then((d) => {
        if (pnlReqSeqRef.current !== seq) return;
        setMonthlyPnl({ data: d, loading: false, error: null });
      })
      .catch((e) => {
        if (pnlReqSeqRef.current !== seq) return;
        setMonthlyPnl({
          data: null,
          loading: false,
          error: e instanceof ApiError ? e.detail : 'Failed to load profit & loss',
        });
      });
  }, [entitySlug, pnlFrom, asOf, basis]);

  const loadOperational = useCallback(() => {
    if (!entitySlug) return;
    const seq = ++opReqSeqRef.current;
    setQueueSum({ data: null, loading: true, error: null });
    setProposals({ data: null, loading: true, error: null });
    setClaims({ data: null, loading: true, error: null });
    setSchedules({ data: null, loading: true, error: null });
    setArAging({ data: null, loading: true, error: null });
    setApAging({ data: null, loading: true, error: null });

    api
      .stagedSummary(entitySlug)
      .then((d) => {
        if (opReqSeqRef.current !== seq) return;
        setQueueSum({ data: d, loading: false, error: null });
        setEntityUnmatchedCount(entitySlug, d.counts.unmatched);
      })
      .catch((e) => {
        if (opReqSeqRef.current !== seq) return;
        setQueueSum({
          data: null,
          loading: false,
          error: e instanceof ApiError ? e.detail : 'Bank review unavailable',
        });
      });

    api
      .listProposals(entitySlug, 'pending')
      .then((d) => {
        if (opReqSeqRef.current !== seq) return;
        setProposals({ data: d, loading: false, error: null });
        setEntityProposalCount(entitySlug, d.length);
      })
      .catch((e) => {
        if (opReqSeqRef.current !== seq) return;
        setProposals({
          data: null,
          loading: false,
          error: e instanceof ApiError ? e.detail : 'Proposals unavailable',
        });
      });

    api
      .listExpenseClaims(entitySlug)
      .then((d) => {
        if (opReqSeqRef.current !== seq) return;
        setClaims({ data: d, loading: false, error: null });
      })
      .catch((e) => {
        if (opReqSeqRef.current !== seq) return;
        setClaims({
          data: null,
          loading: false,
          error: e instanceof ApiError ? e.detail : 'Reimbursements unavailable',
        });
      });

    api
      .listSchedules(entitySlug)
      .then((d) => {
        if (opReqSeqRef.current !== seq) return;
        setSchedules({ data: d, loading: false, error: null });
      })
      .catch((e) => {
        if (opReqSeqRef.current !== seq) return;
        setSchedules({
          data: null,
          loading: false,
          error: e instanceof ApiError ? e.detail : 'Schedules unavailable',
        });
      });

    api
      .aging(entitySlug, 'ar', asOf)
      .then((d) => {
        if (opReqSeqRef.current !== seq) return;
        setArAging({ data: d, loading: false, error: null });
      })
      .catch((e) => {
        if (opReqSeqRef.current !== seq) return;
        setArAging({
          data: null,
          loading: false,
          error: e instanceof ApiError ? e.detail : 'Receivables unavailable',
        });
      });

    api
      .aging(entitySlug, 'ap', asOf)
      .then((d) => {
        if (opReqSeqRef.current !== seq) return;
        setApAging({ data: d, loading: false, error: null });
      })
      .catch((e) => {
        if (opReqSeqRef.current !== seq) return;
        setApAging({
          data: null,
          loading: false,
          error: e instanceof ApiError ? e.detail : 'Payables unavailable',
        });
      });
  }, [entitySlug, asOf, setEntityUnmatchedCount, setEntityProposalCount]);

  useEffect(() => {
    void loadPosition();
    loadOperational();
  }, [loadPosition, loadOperational]);

  useEffect(() => {
    setHoveredBucket(null);
    loadMonthlyPnl();
  }, [loadMonthlyPnl]);

  /* ---------- Exact Integer KPI Calculations (Fail-Closed on Partial Errors) ---------- */
  const obligationsLoading = position.loading || apAging.loading || claims.loading;
  const obligationsError = Boolean(position.error || apAging.error || claims.error);

  const kpis = useMemo(() => {
    const bs = position.bs;
    const cashMinor = bs
      ? bs.assets
          .filter((a) => a.sub_type === 'bank' || a.sub_type === 'undeposited_funds')
          .reduce((s, a) => s + a.amount.amount_minor, 0)
      : 0;
    const cardLiabilityMinor = bs
      ? bs.liabilities
          .filter((l) => l.sub_type === 'credit_card')
          .reduce((s, l) => s + Math.max(0, l.amount.amount_minor), 0)
      : 0;
    const openAPMinor = apAging.data?.total_open.amount_minor ?? 0;
    const approvedClaimsMinor = (claims.data ?? [])
      .filter((c) => c.status === 'approved')
      .reduce((s, c) => s + c.total_functional.amount_minor, 0);

    const youOweMinor = openAPMinor + cardLiabilityMinor + approvedClaimsMinor;
    const afterBillsAndCardsMinor = cashMinor - youOweMinor;

    const owedToYouMinor = arAging.data?.total_open.amount_minor ?? 0;
    const overdueARMinor = (arAging.data?.items ?? [])
      .filter((i) => i.days_past_due > 0)
      .reduce((s, i) => s + i.open_functional.amount_minor, 0);

    return {
      cash: moneyFromMinor(cashMinor, funcCurrency),
      afterBillsAndCards: moneyFromMinor(afterBillsAndCardsMinor, funcCurrency),
      owedToYou: moneyFromMinor(owedToYouMinor, funcCurrency),
      overdueAR: moneyFromMinor(overdueARMinor, funcCurrency),
      youOwe: moneyFromMinor(youOweMinor, funcCurrency),
      hasObligations: youOweMinor > 0,
      hasOverdueAR: overdueARMinor > 0,
    };
  }, [position.bs, arAging.data, apAging.data, claims.data, funcCurrency]);

  /* ---------- Accounts Card (Cash + Credit Cards; debt labeled explicitly as "owed") ---------- */
  const displayedAccounts = useMemo(() => {
    if (!position.bs) return [];
    const balByCode = new Map<string, number>();
    for (const a of position.bs.assets) balByCode.set(a.code, a.amount.amount_minor);
    for (const l of position.bs.liabilities) balByCode.set(l.code, l.amount.amount_minor);

    const banks = position.accounts
      .filter((a) => a.sub_type === 'bank' || a.sub_type === 'undeposited_funds')
      .map((a) => ({
        code: a.code,
        name: a.name,
        isCard: false,
        minor: balByCode.get(a.code) ?? 0,
      }));
    const nonZeroBanks = banks.filter((b) => b.minor !== 0);
    const shownBanks = nonZeroBanks.length > 0 ? nonZeroBanks : banks.slice(0, 1);

    const cards = position.accounts
      .filter((a) => a.sub_type === 'credit_card')
      .map((a) => ({
        code: a.code,
        name: a.name,
        isCard: true,
        minor: balByCode.get(a.code) ?? 0,
      }));

    return [...shownBanks, ...cards];
  }, [position.bs, position.accounts]);

  /* ---------- Needs You List (exclude matched transfers, show both directions, amounts in ink) ---------- */
  const needsItems = useMemo(() => {
    const items: Array<{
      key: string;
      label: string;
      to: string;
      icon: ReactNode;
      rightNode: ReactNode;
      tone?: 'warning';
    }> = [];

    const unmatched = queueSum.data?.counts.unmatched ?? 0;
    if (unmatched > 0) {
      let rawOut = 0;
      let rawIn = 0;
      for (const g of queueSum.data?.groups ?? []) {
        rawOut += Math.abs(g.outflow_total.amount_minor);
        rawIn += Math.abs(g.inflow_total.amount_minor);
      }
      // Subtract matched inter-account transfers (which appear on both outflow and inflow sides)
      let transferMinor = 0;
      for (const tp of queueSum.data?.transfer_pairs ?? []) {
        transferMinor += Math.abs(tp.amount.amount_minor);
      }
      const outMinor = Math.max(0, rawOut - transferMinor);
      const inMinor = Math.max(0, rawIn - transferMinor);

      let rightNode: ReactNode = null;
      if (outMinor > 0 && inMinor > 0) {
        rightNode = (
          <span className="home-list-amount home-list-amount-dual num">
            <span>
              <Figure money={moneyFromMinor(outMinor, funcCurrency)} functionalCurrency={funcCurrency} showCurrency mode="signed" />
              <span className="t-meta muted"> out</span>
            </span>
            <span className="t-meta muted">
              <Figure money={moneyFromMinor(inMinor, funcCurrency)} functionalCurrency={funcCurrency} showCurrency mode="signed" />
              <span> in</span>
            </span>
          </span>
        );
      } else if (outMinor > 0) {
        rightNode = (
          <span className="home-list-amount num">
            <Figure money={moneyFromMinor(outMinor, funcCurrency)} functionalCurrency={funcCurrency} showCurrency mode="signed" />
            <span className="t-meta muted" style={{ marginLeft: '4px' }}>out</span>
          </span>
        );
      } else if (inMinor > 0) {
        rightNode = (
          <span className="home-list-amount num">
            <Figure money={moneyFromMinor(inMinor, funcCurrency)} functionalCurrency={funcCurrency} showCurrency mode="signed" />
            <span className="t-meta muted" style={{ marginLeft: '4px' }}>in</span>
          </span>
        );
      }

      items.push({
        key: 'bank',
        label: `${formatCount(unmatched)} to review`,
        to: `${base}/inbox/bank`,
        icon: <IconBankReview size={16} />,
        rightNode,
      });
    }

    const pendingProps = proposals.data ?? [];
    if (pendingProps.length > 0) {
      const propMinor = sumProposalDebitsMinor(pendingProps, funcCurrency);
      items.push({
        key: 'proposals',
        label: `${formatCount(pendingProps.length)} agent ${pendingProps.length === 1 ? 'proposal' : 'proposals'}`,
        to: `${base}/inbox/proposals`,
        icon: <IconProposals size={16} />,
        rightNode:
          propMinor > 0 ? (
            <span className="home-list-amount num">
              <Figure money={moneyFromMinor(propMinor, funcCurrency)} functionalCurrency={funcCurrency} showCurrency mode="signed" />
            </span>
          ) : null,
      });
    }

    const submittedClaims = (claims.data ?? []).filter((c) => c.status === 'submitted');
    if (submittedClaims.length > 0) {
      const claimMinor = submittedClaims.reduce((s, c) => s + c.total_functional.amount_minor, 0);
      items.push({
        key: 'claims',
        label: `${formatCount(submittedClaims.length)} ${submittedClaims.length === 1 ? 'reimbursement' : 'reimbursements'}`,
        to: `${base}/transactions/reimbursements?status=submitted`,
        icon: <IconReimbursements size={16} />,
        rightNode:
          claimMinor > 0 ? (
            <span className="home-list-amount num">
              <Figure money={moneyFromMinor(claimMinor, funcCurrency)} functionalCurrency={funcCurrency} showCurrency mode="signed" />
            </span>
          ) : null,
      });
    }

    const dueSchedules = (schedules.data ?? []).filter((sc) => sc.due_periods > 0);
    const duePeriodsTotal = dueSchedules.reduce((s, sc) => s + sc.due_periods, 0);
    if (duePeriodsTotal > 0) {
      const dueMinor = dueSchedules.reduce(
        (s, sc) => s + (sc.next_period_amount?.amount_minor ?? 0) * sc.due_periods,
        0,
      );
      items.push({
        key: 'schedules',
        label: `${formatCount(duePeriodsTotal)} schedule ${duePeriodsTotal === 1 ? 'period' : 'periods'} due`,
        to: `${base}/accounting/schedules`,
        icon: <IconSchedule size={16} />,
        rightNode:
          dueMinor > 0 ? (
            <span className="home-list-amount num">
              <Figure money={moneyFromMinor(dueMinor, funcCurrency)} functionalCurrency={funcCurrency} showCurrency mode="signed" />
            </span>
          ) : null,
        tone: 'warning',
      });
    }

    const overdueInvoices = (arAging.data?.items ?? []).filter((i) => i.days_past_due > 0);
    if (overdueInvoices.length > 0) {
      const arOverdueMinor = overdueInvoices.reduce((s, i) => s + i.open_functional.amount_minor, 0);
      items.push({
        key: 'ar-overdue',
        label: `${formatCount(overdueInvoices.length)} overdue ${overdueInvoices.length === 1 ? 'invoice' : 'invoices'}`,
        to: `${base}/documents`,
        icon: <IconInvoice size={16} />,
        rightNode:
          arOverdueMinor > 0 ? (
            <span className="home-list-amount num">
              <Figure money={moneyFromMinor(arOverdueMinor, funcCurrency)} functionalCurrency={funcCurrency} showCurrency mode="signed" />
            </span>
          ) : null,
        tone: 'warning',
      });
    }

    const overdueBills = (apAging.data?.items ?? []).filter((i) => i.days_past_due > 0);
    if (overdueBills.length > 0) {
      const apOverdueMinor = overdueBills.reduce((s, i) => s + i.open_functional.amount_minor, 0);
      items.push({
        key: 'ap-overdue',
        label: `${formatCount(overdueBills.length)} overdue ${overdueBills.length === 1 ? 'bill' : 'bills'}`,
        to: `${base}/documents?tab=payable`,
        icon: <IconBill size={16} />,
        rightNode:
          apOverdueMinor > 0 ? (
            <span className="home-list-amount num">
              <Figure money={moneyFromMinor(apOverdueMinor, funcCurrency)} functionalCurrency={funcCurrency} showCurrency mode="signed" />
            </span>
          ) : null,
        tone: 'warning',
      });
    }

    return items;
  }, [queueSum.data, proposals.data, claims.data, schedules.data, arAging.data, apAging.data, base, funcCurrency]);

  // Only show monthlyPnl when its entity & range match the current selection (never stale data!)
  const matchedPnl =
    monthlyPnl.data &&
    monthlyPnl.data.entity_slug === entitySlug &&
    monthlyPnl.data.from_date === pnlFrom &&
    monthlyPnl.data.to_date === asOf
      ? monthlyPnl.data
      : null;

  const showPosSkel = useDelayedFlag(position.loading);
  const showPnlSkel = useDelayedFlag(monthlyPnl.loading || (!matchedPnl && !monthlyPnl.error));
  const needsLoading =
    queueSum.loading ||
    proposals.loading ||
    claims.loading ||
    schedules.loading ||
    arAging.loading ||
    apAging.loading;
  const showNeedsSkel = useDelayedFlag(needsLoading);
  const needsError =
    queueSum.error ||
    proposals.error ||
    claims.error ||
    schedules.error ||
    arAging.error ||
    apAging.error;

  const activeProfit = hoveredBucket
    ? {
        heading: `Profit in ${formatMonthLong(hoveredBucket.month)}`,
        net: hoveredBucket.net_income,
        revenue: hoveredBucket.revenue,
        expenses: hoveredBucket.expenses,
        isOpenMonth: !hoveredBucket.closed,
      }
    : matchedPnl
      ? {
          heading: profitRange === 'ytd' ? 'Profit this year' : 'Profit, last 12 months',
          net: matchedPnl.net_income,
          revenue: matchedPnl.total_revenue,
          expenses: matchedPnl.total_expenses,
          isOpenMonth: false,
        }
      : null;

  const closedThrough = matchedPnl?.closed_through_date ?? null;
  const unmatchedCount = queueSum.data?.counts.unmatched ?? 0;
  const basisLabel = basis === 'cash' ? 'Cash basis' : 'Accrual basis';

  return (
    <div className="wrap-home">
      {/* Quiet CPA/Founder trust status line (never hides errors as good news) */}
      <div className="home-status-line" aria-live="polite">
        {monthlyPnl.error ? (
          <span className="text-danger">
            Close status unavailable{' '}
            <button type="button" className="btn-link t-meta" onClick={loadMonthlyPnl}>
              Retry
            </button>
          </span>
        ) : matchedPnl ? (
          <Link to={`${base}/accounting/close`} className="home-status-link">
            {closedThrough
              ? `Closed through ${formatDateCompact(closedThrough)}`
              : 'No period closed yet'}
          </Link>
        ) : (
          <span>&nbsp;</span>
        )}

        {(matchedPnl || monthlyPnl.error) && !queueSum.loading && (
          <>
            <span className="home-status-sep whisper" aria-hidden="true">&middot;</span>
            {queueSum.error ? (
              <span className="text-danger">
                Bank review status unavailable{' '}
                <button type="button" className="btn-link t-meta" onClick={loadOperational}>
                  Retry
                </button>
              </span>
            ) : unmatchedCount > 0 ? (
              <Link to={`${base}/inbox/bank`} className="home-status-link">
                {formatCount(unmatchedCount)}{' '}
                {unmatchedCount === 1 ? 'transaction isn’t' : 'transactions aren’t'} in these numbers yet
              </Link>
            ) : (
              <span className="muted">All bank transactions reviewed</span>
            )}
          </>
        )}
      </div>

      {/* Unboxed Top KPI Strip — subgrid aligned directly to the 2-column cards below */}
      <section className="home-kpi-strip" aria-label="Financial position">
        {/* 1. Cash */}
        <div className="home-kpi-item home-kpi-cash">
          <div className="t-meta muted">Cash</div>
          {position.error ? (
            <div className="home-kpi-error">
              <span className="t-kpi-unavailable">Unavailable</span>
              <button type="button" className="btn-link t-meta" onClick={() => void loadPosition()}>
                Retry
              </button>
            </div>
          ) : position.loading ? (
            showPosSkel ? (
              <span className="skel" style={{ width: '210px', height: '42px', marginTop: '4px' }} />
            ) : (
              <div style={{ height: '44px' }} />
            )
          ) : (
            <div className="t-hero">
              <Figure
                money={kpis.cash}
                functionalCurrency={funcCurrency}
                showCurrency
                mode="signed"
                heroCents
              />
            </div>
          )}
          <div className="home-kpi-sub num">
            {position.error ? (
              <span className="muted">Balance sheet unavailable</span>
            ) : obligationsError ? (
              <span className="text-danger">
                After bills &amp; cards unavailable{' '}
                <button type="button" className="btn-link t-meta" onClick={loadOperational}>
                  Retry
                </button>
              </span>
            ) : !obligationsLoading ? (
              kpis.hasObligations ? (
                <>
                  <Figure
                    money={kpis.afterBillsAndCards}
                    functionalCurrency={funcCurrency}
                    showCurrency
                    mode="signed"
                  />{' '}
                  after bills &amp; cards
                </>
              ) : (
                <span>No open bills or cards</span>
              )
            ) : (
              <span>&nbsp;</span>
            )}
          </div>
        </div>

        {/* 2. Owed to you */}
        <div className="home-kpi-item">
          <div className="t-meta muted">Owed to you</div>
          {arAging.error ? (
            <div className="home-kpi-error">
              <span className="t-kpi-unavailable">Unavailable</span>
              <button type="button" className="btn-link t-meta" onClick={loadOperational}>
                Retry
              </button>
            </div>
          ) : arAging.loading ? (
            showPosSkel ? (
              <span className="skel" style={{ width: '148px', height: '32px', marginTop: '4px' }} />
            ) : (
              <div style={{ height: '34px' }} />
            )
          ) : (
            <Link to={`${base}/documents`} className="home-kpi-figure-link">
              <span className="t-kpi-secondary">
                <Figure
                  money={kpis.owedToYou}
                  functionalCurrency={funcCurrency}
                  showCurrency
                  mode="signed"
                  mutedCents
                />
              </span>
            </Link>
          )}
          <div className="home-kpi-sub num">
            {arAging.error ? (
              <span className="muted">Receivables couldn&rsquo;t load</span>
            ) : !arAging.loading ? (
              kpis.hasOverdueAR ? (
                <Link to={`${base}/documents`} className="home-status-link">
                  <Figure
                    money={kpis.overdueAR}
                    functionalCurrency={funcCurrency}
                    showCurrency
                    mode="signed"
                  />{' '}
                  overdue
                </Link>
              ) : kpis.owedToYou.amount_minor > 0 ? (
                <span>All current</span>
              ) : (
                <span>No open invoices</span>
              )
            ) : (
              <span>&nbsp;</span>
            )}
          </div>
        </div>

        {/* 3. You owe */}
        <div className="home-kpi-item">
          <div className="t-meta muted">You owe</div>
          {obligationsError ? (
            <div className="home-kpi-error">
              <span className="t-kpi-unavailable">Unavailable</span>
              <button
                type="button"
                className="btn-link t-meta"
                onClick={() => {
                  void loadPosition();
                  loadOperational();
                }}
              >
                Retry
              </button>
            </div>
          ) : obligationsLoading ? (
            showPosSkel ? (
              <span className="skel" style={{ width: '148px', height: '32px', marginTop: '4px' }} />
            ) : (
              <div style={{ height: '34px' }} />
            )
          ) : (
            <Link to={`${base}/documents?tab=payable`} className="home-kpi-figure-link">
              <span className="t-kpi-secondary">
                <Figure
                  money={kpis.youOwe}
                  functionalCurrency={funcCurrency}
                  showCurrency
                  mode="signed"
                  mutedCents
                />
              </span>
            </Link>
          )}
          <div className="home-kpi-sub">
            {obligationsError ? (
              <span className="muted">Payables or claims couldn&rsquo;t load</span>
            ) : (
              <span>Bills, cards, reimbursements</span>
            )}
          </div>
        </div>
      </section>

      {/* Main 2-Column Workspace: 3 Cards Total (Profit Chart + Needs You + Accounts) */}
      <div className="home-grid">
        {/* Left Card: Profit + Monthly Paired Bars */}
        <section className="card card-pad home-card-profit" aria-label="Profit by month">
          <div className="home-profit-head">
            <div>
              <div style={{ display: 'flex', alignItems: 'center', gap: '8px', minHeight: '24px' }}>
                <h2 className="t-card">
                  {activeProfit?.heading ?? (profitRange === 'ytd' ? 'Profit this year' : 'Profit, last 12 months')}
                </h2>
                {activeProfit?.isOpenMonth && <span className="tag">Open</span>}
              </div>

              {monthlyPnl.error ? null : !matchedPnl ? (
                showPnlSkel ? (
                  <span className="skel" style={{ width: '180px', height: '34px', marginTop: '6px' }} />
                ) : (
                  <div style={{ height: '40px' }} />
                )
              ) : activeProfit ? (
                <div className="t-profit-hero" style={{ marginTop: '4px' }}>
                  <Figure
                    money={activeProfit.net}
                    functionalCurrency={funcCurrency}
                    showCurrency
                    mode="signed"
                    mutedCents
                  />
                </div>
              ) : null}
            </div>

            <Segmented
              options={[
                { value: 'ytd', label: 'This year' },
                { value: '12m', label: 'Last 12 months' },
              ]}
              value={profitRange}
              onChange={(v) => {
                setHoveredBucket(null);
                setProfitRange(v);
              }}
              variant="pill"
              ariaLabel="Profit period range"
            />
          </div>

          {activeProfit && !monthlyPnl.error && (
            <div className="home-profit-subbar">
              <div className="home-profit-totals">
                <span className="home-profit-stat">
                  <span className="profit-dot profit-dot-rev" aria-hidden="true" />
                  <span className="muted">Revenue</span>
                  <span className="home-profit-stat-val num">
                    <Figure
                      money={activeProfit.revenue}
                      functionalCurrency={funcCurrency}
                      showCurrency
                      mode="signed"
                    />
                  </span>
                </span>
                <span className="home-profit-stat">
                  <span className="profit-dot profit-dot-exp" aria-hidden="true" />
                  <span className="muted">Expenses</span>
                  <span className="home-profit-stat-val num">
                    <Figure
                      money={activeProfit.expenses}
                      functionalCurrency={funcCurrency}
                      showCurrency
                      mode="signed"
                    />
                  </span>
                </span>
              </div>

              <div style={{ display: 'inline-flex', alignItems: 'center', gap: '10px' }}>
                <span className="t-meta whisper">{basisLabel}</span>
                <Link
                  to={`${base}/reports?tab=pnl&from=${encodeURIComponent(pnlFrom)}&to=${encodeURIComponent(asOf)}&basis=${basis}`}
                  className="t-meta"
                >
                  Full report &rarr;
                </Link>
              </div>
            </div>
          )}

          {monthlyPnl.error ? (
            <div className="notice notice-danger" style={{ marginTop: '16px' }} role="alert">
              <span>{monthlyPnl.error}</span>
              <button type="button" className="btn btn-sm" onClick={loadMonthlyPnl}>
                Retry
              </button>
            </div>
          ) : !matchedPnl ? (
            showPnlSkel ? (
              <div style={{ marginTop: '20px' }}>
                <span className="skel" style={{ width: '100%', height: '216px', borderRadius: 'var(--r-control)' }} />
              </div>
            ) : (
              <div style={{ height: '232px' }} />
            )
          ) : matchedPnl.months.length > 0 ? (
            <ProfitChart
              months={matchedPnl.months}
              currency={matchedPnl.currency}
              hoveredMonth={hoveredBucket?.month ?? null}
              onHover={setHoveredBucket}
              onSelect={(bucket) =>
                navigate(
                  `${base}/reports?tab=pnl&from=${encodeURIComponent(bucket.from_date)}&to=${encodeURIComponent(bucket.to_date)}&basis=${basis}`,
                )
              }
            />
          ) : (
            <div className="cash-chart-empty">
              <span className="muted">Post entries or import a bank statement to see monthly revenue and expenses.</span>
              {canSync && (
                <Link to={`${base}/inbox/bank?import=1`} className="btn btn-primary btn-sm">
                  Import a statement
                </Link>
              )}
            </div>
          )}
        </section>

        {/* Right Column: Needs You + Accounts */}
        <div className="home-col home-col-right">
          <section className="card home-card-attention" aria-label="Needs you">
            <div className="card-head">
              <h2 className="t-card">Needs you</h2>
            </div>

            {needsError && (
              <div style={{ padding: '0 var(--card-p) 12px' }}>
                <div className="notice notice-danger" role="alert">
                  <span className="t-meta">{needsError}</span>
                  <button type="button" className="btn btn-sm" onClick={loadOperational}>
                    Retry
                  </button>
                </div>
              </div>
            )}

            {needsLoading && needsItems.length === 0 ? (
              showNeedsSkel ? (
                <div style={{ padding: '0 var(--card-p) 20px', display: 'flex', flexDirection: 'column', gap: '10px' }}>
                  <span className="skel" style={{ width: '100%', height: '24px' }} />
                  <span className="skel" style={{ width: '80%', height: '24px' }} />
                </div>
              ) : (
                <div style={{ height: '72px' }} />
              )
            ) : needsItems.length === 0 && !needsError ? (
              <div style={{ padding: '0 var(--card-p) 20px' }} className="muted">
                Nothing waiting on you.
              </div>
            ) : needsItems.length > 0 ? (
              <div className="home-list">
                {needsItems.map((it) => (
                  <Link key={it.key} to={it.to} className="home-list-row">
                    <span className="home-list-left">
                      <span className={`home-list-icon ${it.tone === 'warning' ? 'text-warning' : ''}`}>
                        {it.icon}
                      </span>
                      <span className={`truncate ${it.tone === 'warning' ? 'text-warning' : ''}`}>
                        {it.label}
                      </span>
                    </span>
                    {it.rightNode}
                  </Link>
                ))}
              </div>
            ) : null}
          </section>

          <section className="card home-card-accounts" aria-label="Accounts">
            <div className="card-head">
              <h2 className="t-card">Accounts</h2>
            </div>

            {position.error ? (
              <div style={{ padding: '0 var(--card-p) 20px' }} className="t-meta muted">
                Accounts unavailable.
              </div>
            ) : position.loading ? (
              showPosSkel ? (
                <div style={{ padding: '0 var(--card-p) 20px', display: 'flex', flexDirection: 'column', gap: '10px' }}>
                  <span className="skel" style={{ width: '100%', height: '24px' }} />
                  <span className="skel" style={{ width: '85%', height: '24px' }} />
                </div>
              ) : (
                <div style={{ height: '72px' }} />
              )
            ) : displayedAccounts.length === 0 ? (
              <div style={{ padding: '0 var(--card-p) 20px' }} className="muted">
                No bank or card accounts yet.
              </div>
            ) : (
              <div className="home-list">
                {displayedAccounts.map((acct) => (
                  <Link
                    key={acct.code}
                    to={`${base}/transactions/activity?account=${encodeURIComponent(acct.code)}`}
                    className="home-list-row"
                  >
                    <span className="home-list-left">
                      <span className="home-list-icon">
                        {acct.isCard ? <IconCard size={16} /> : <IconBank size={16} />}
                      </span>
                      <span className="truncate">{acct.name}</span>
                    </span>
                    <span className="home-list-amount num">
                      {acct.minor === 0 ? (
                        <span className="whisper">&ndash;</span>
                      ) : acct.isCard && acct.minor > 0 ? (
                        <>
                          <Figure
                            money={moneyFromMinor(acct.minor, funcCurrency)}
                            functionalCurrency={funcCurrency}
                            showCurrency
                            mode="signed"
                          />
                          <span className="t-meta muted" style={{ marginLeft: '4px' }}>owed</span>
                        </>
                      ) : (
                        <Figure
                          money={moneyFromMinor(acct.minor, funcCurrency)}
                          functionalCurrency={funcCurrency}
                          showCurrency
                          mode="signed"
                        />
                      )}
                    </span>
                  </Link>
                ))}
              </div>
            )}
          </section>
        </div>
      </div>
    </div>
  );
}
