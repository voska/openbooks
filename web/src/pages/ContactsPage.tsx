import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { CopyButton } from '../components/CopyButton';
import { Drawer } from '../components/Drawer';
import { Figure } from '../components/Figure';
import {
  IconBill,
  IconChevronRight,
  IconCustomer,
  IconEye,
  IconEyeOff,
  IconInvoice,
  IconPerson,
  IconPlus,
  IconReimbursements,
  IconVendor,
} from '../components/Icons';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import { formatDateCompact, todayISO } from '../lib/dates';
import { formatCount, moneyFromMinor } from '../lib/money';
import type { AgingReport, Counterparty, Document, ExpenseClaim } from '../lib/types';

export type ContactsMode = 'customers' | 'vendors' | 'people';

function slugifyCode(raw: string): string {
  return raw
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40);
}

function w9Badge(cp: Counterparty): { cls: string; label: string } | null {
  if (!cp.is_1099_eligible && cp.w9_status === 'exempt') return null;
  if (cp.w9_status === 'received') return { cls: 'tag-positive', label: 'W-9 received' };
  if (cp.w9_status === 'missing') return { cls: 'tag-warning', label: 'W-9 missing' };
  if (cp.w9_status === 'requested') return { cls: 'tag-warning', label: 'W-9 requested' };
  return { cls: '', label: `W-9 ${cp.w9_status}` };
}

function taxClassLabel(tc: string): string {
  const map: Record<string, string> = {
    individual: 'Individual / Sole prop',
    llc_single: 'Single-member LLC',
    llc_partnership: 'Partnership LLC',
    llc_c_corp: 'LLC (C-Corp)',
    llc_s_corp: 'LLC (S-Corp)',
    c_corp: 'C-Corporation',
    s_corp: 'S-Corporation',
    foreign: 'Foreign (W-8BEN)',
    other: 'Other',
  };
  return map[tc] ?? tc;
}

export function ContactsPage({ mode }: { mode: ContactsMode }) {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const navigate = useNavigate();
  const { entities, can } = useApp();

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const base = `/e/${encodeURIComponent(entitySlug)}`;

  const canCreateContact = can('account:write');
  const canCreateDoc = can('entry:post');
  const canCreateClaim = can('claim:submit');
  const canRevealTIN = can('export:tin');

  const [counterparties, setCounterparties] = useState<Counterparty[]>([]);
  const [arAging, setArAging] = useState<AgingReport | null>(null);
  const [apAging, setApAging] = useState<AgingReport | null>(null);
  const [invoices, setInvoices] = useState<Document[]>([]);
  const [bills, setBills] = useState<Document[]>([]);
  const [claims, setClaims] = useState<ExpenseClaim[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [query, setQuery] = useState('');

  // Profile Drawer (560px)
  const [selectedCp, setSelectedCp] = useState<Counterparty | null>(null);
  const selectedCpIdRef = useRef<string | null>(null);
  const [revealedTin, setRevealedTin] = useState<string | null>(null);
  const [tinLoading, setTinLoading] = useState(false);
  const [tinError, setTinError] = useState<string | null>(null);

  // New Contact Drawer (480px)
  const [creating, setCreating] = useState(false);
  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const [name, setName] = useState('');
  const [code, setCode] = useState('');
  const [codeTouched, setCodeTouched] = useState(false);
  const [email, setEmail] = useState('');
  const [isCustomer, setIsCustomer] = useState(mode === 'customers');
  const [isVendor, setIsVendor] = useState(mode === 'vendors');
  const [isOwner, setIsOwner] = useState(false);
  const [isEmployee, setIsEmployee] = useState(mode === 'people');
  const [termsDays, setTermsDays] = useState('30');
  const [currency, setCurrency] = useState(funcCurrency);
  const [is1099, setIs1099] = useState(false);
  const [taxClass, setTaxClass] = useState('individual');
  const [w9Status, setW9Status] = useState('missing');
  const [tin, setTin] = useState('');

  const openCreateDrawer = useCallback(() => {
    setFormError(null);
    setName('');
    setCode('');
    setCodeTouched(false);
    setEmail('');
    setIsCustomer(mode === 'customers');
    setIsVendor(mode === 'vendors');
    setIsOwner(false);
    setIsEmployee(mode === 'people');
    setTermsDays('30');
    setCurrency(funcCurrency);
    setIs1099(false);
    setTaxClass('individual');
    setW9Status('missing');
    setTin('');
    setCreating(true);
  }, [mode, funcCurrency]);

  useEffect(() => {
    if (searchParams.get('new') === '1' && canCreateContact) {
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
  }, [searchParams, canCreateContact, openCreateDrawer, setSearchParams]);

  const ctaLabel =
    mode === 'vendors' ? 'New vendor' : mode === 'people' ? 'New person' : 'New customer';

  const headerBtn = useMemo(() => {
    if (!canCreateContact) return null;
    return (
      <button type="button" className="btn btn-primary" onClick={openCreateDrawer}>
        <IconPlus size={15} />
        <span>{ctaLabel}</span>
      </button>
    );
  }, [canCreateContact, openCreateDrawer, ctaLabel]);
  usePageHeader(headerBtn);

  const load = useCallback(async () => {
    if (!entitySlug) return;
    setLoading(true);
    setError(null);
    try {
      const today = todayISO();
      const [cps, ar, ap, invs, bls, clms] = await Promise.all([
        api.listCounterparties(entitySlug),
        api.aging(entitySlug, 'ar', today).catch(() => null),
        api.aging(entitySlug, 'ap', today).catch(() => null),
        api.listDocuments(entitySlug, { doc_type: 'invoice' }).catch(() => []),
        api.listDocuments(entitySlug, { doc_type: 'bill' }).catch(() => []),
        api.listExpenseClaims(entitySlug).catch(() => []),
      ]);
      setCounterparties(cps);
      setArAging(ar);
      setApAging(ap);
      setInvoices(invs);
      setBills(bls);
      setClaims(clms);
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Failed to load contacts');
    } finally {
      setLoading(false);
    }
  }, [entitySlug]);

  useEffect(() => {
    void load();
  }, [load]);

  // Clear decrypted TIN whenever selection changes or drawer closes; track active ID to prevent races
  useEffect(() => {
    selectedCpIdRef.current = selectedCp?.id ?? null;
    setRevealedTin(null);
    setTinError(null);
    setTinLoading(false);
  }, [selectedCp?.id]);

  // Automatically re-mask revealed TIN after 30 seconds
  useEffect(() => {
    if (!revealedTin) return;
    const timer = window.setTimeout(() => setRevealedTin(null), 30_000);
    return () => window.clearTimeout(timer);
  }, [revealedTin]);

  // Map open AR/AP balances by counterparty ID using document_id -> counterparty_id
  const docCounterpartyMap = useMemo(() => {
    const m = new Map<string, string>();
    for (const d of invoices) m.set(d.id, d.counterparty_id);
    for (const d of bills) m.set(d.id, d.counterparty_id);
    return m;
  }, [invoices, bills]);

  const openARByCpId = useMemo(() => {
    const m = new Map<string, number>();
    for (const item of arAging?.items ?? []) {
      const cpId = docCounterpartyMap.get(item.document_id);
      if (cpId) {
        m.set(cpId, (m.get(cpId) ?? 0) + item.open_functional.amount_minor);
      }
    }
    return m;
  }, [arAging, docCounterpartyMap]);

  const openAPByCpId = useMemo(() => {
    const m = new Map<string, number>();
    for (const item of apAging?.items ?? []) {
      const cpId = docCounterpartyMap.get(item.document_id);
      if (cpId) {
        m.set(cpId, (m.get(cpId) ?? 0) + item.open_functional.amount_minor);
      }
    }
    return m;
  }, [apAging, docCounterpartyMap]);

  const invoiceCountByCpId = useMemo(() => {
    const m = new Map<string, number>();
    for (const d of invoices) {
      if (d.status !== 'void') m.set(d.counterparty_id, (m.get(d.counterparty_id) ?? 0) + 1);
    }
    return m;
  }, [invoices]);

  const openClaimsForPerson = useCallback(
    (cp: Counterparty) => {
      const cpName = cp.name.trim().toLowerCase();
      const cpCode = cp.code.trim().toLowerCase();
      return claims.filter((c) => {
        const cl = c.claimant.trim().toLowerCase();
        return cl === cpName || cl === cpCode;
      });
    },
    [claims],
  );

  const modeFiltered = useMemo(() => {
    return counterparties.filter((cp) => {
      if (mode === 'customers') return cp.is_customer;
      if (mode === 'vendors') return cp.is_vendor;
      // People tab: owners, employees, or any uncategorized contact so nothing is orphaned
      return cp.is_owner || cp.is_employee || (!cp.is_customer && !cp.is_vendor);
    });
  }, [counterparties, mode]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return modeFiltered;
    return modeFiltered.filter(
      (cp) =>
        cp.name.toLowerCase().includes(q) ||
        cp.code.toLowerCase().includes(q) ||
        (cp.email ?? '').toLowerCase().includes(q),
    );
  }, [modeFiltered, query]);

  const summaryText = useMemo(() => {
    const n = filtered.length;
    if (mode === 'customers') {
      const totalOpen = filtered.reduce((sum, cp) => sum + (openARByCpId.get(cp.id) ?? 0), 0);
      return { countLabel: `${formatCount(n)} ${n === 1 ? 'customer' : 'customers'}`, openMinor: totalOpen };
    }
    if (mode === 'vendors') {
      const totalOpen = filtered.reduce((sum, cp) => sum + (openAPByCpId.get(cp.id) ?? 0), 0);
      const missingW9 = filtered.filter((cp) => cp.is_1099_eligible && cp.w9_status !== 'received').length;
      return {
        countLabel: `${formatCount(n)} ${n === 1 ? 'vendor' : 'vendors'}`,
        openMinor: totalOpen,
        missingW9,
      };
    }
    return { countLabel: `${formatCount(n)} ${n === 1 ? 'person' : 'people'}`, openMinor: 0 };
  }, [filtered, mode, openARByCpId, openAPByCpId]);

  const handleRevealTIN = async () => {
    if (!selectedCp) return;
    const targetId = selectedCp.id;
    const targetCode = selectedCp.code;
    setTinLoading(true);
    setTinError(null);
    try {
      const res = await api.revealCounterpartyTIN(entitySlug, targetCode);
      if (selectedCpIdRef.current !== targetId) return;
      setRevealedTin(res.tin);
    } catch (err) {
      if (selectedCpIdRef.current !== targetId) return;
      setTinError(err instanceof ApiError ? err.detail : 'Could not decrypt TIN');
    } finally {
      if (selectedCpIdRef.current === targetId) {
        setTinLoading(false);
      }
    }
  };

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    const cleanName = name.trim();
    const cleanCode = (code.trim() || slugifyCode(cleanName)).toLowerCase();
    if (!cleanName || !cleanCode) {
      setFormError('Name and code are required.');
      return;
    }
    if (!isCustomer && !isVendor && !isOwner && !isEmployee) {
      setFormError('Select at least one role.');
      return;
    }
    setSaving(true);
    setFormError(null);
    try {
      const created = await api.createCounterparty(entitySlug, {
        code: cleanCode,
        name: cleanName,
        email: email.trim() || undefined,
        is_customer: isCustomer,
        is_vendor: isVendor,
        is_owner: isOwner,
        is_employee: isEmployee,
        default_currency: currency || funcCurrency,
        payment_terms_days: parseInt(termsDays, 10) || 30,
        is_1099_eligible: isVendor && is1099,
        tax_classification: isVendor ? taxClass : undefined,
        w9_status: isVendor && is1099 ? w9Status : undefined,
        tin: isVendor && tin.trim() ? tin.trim() : undefined,
      });
      setCreating(false);
      await load();
      // Navigate to the tab where the new contact lives if user switched roles
      if (mode === 'customers' && !created.is_customer && created.is_vendor) {
        navigate(`${base}/contacts/vendors`);
      } else if (mode === 'vendors' && !created.is_vendor && created.is_customer) {
        navigate(`${base}/contacts/customers`);
      }
    } catch (err) {
      setFormError(err instanceof ApiError ? err.detail : 'Could not create contact');
    } finally {
      setSaving(false);
    }
  };

  const selectedInvoices = useMemo(
    () => (selectedCp ? invoices.filter((d) => d.counterparty_id === selectedCp.id) : []),
    [selectedCp, invoices],
  );
  const selectedBills = useMemo(
    () => (selectedCp ? bills.filter((d) => d.counterparty_id === selectedCp.id) : []),
    [selectedCp, bills],
  );
  const selectedClaims = useMemo(
    () => (selectedCp ? openClaimsForPerson(selectedCp) : []),
    [selectedCp, openClaimsForPerson],
  );

  const firstNonZeroIdx = useMemo(() => {
    return filtered.findIndex((cp) => {
      if (mode === 'customers') return (openARByCpId.get(cp.id) ?? 0) !== 0;
      if (mode === 'vendors') return (openAPByCpId.get(cp.id) ?? 0) !== 0;
      return (
        openClaimsForPerson(cp)
          .filter((c) => c.status !== 'settled')
          .reduce((s, c) => s + c.total_functional.amount_minor, 0) !== 0
      );
    });
  }, [filtered, mode, openARByCpId, openAPByCpId, openClaimsForPerson]);

  const ModeIcon =
    mode === 'vendors' ? IconVendor : mode === 'people' ? IconPerson : IconCustomer;

  return (
    <div className="wrap-table">
      <div className="filter-bar">
        <input
          type="search"
          className="input mobile-search-full"
          placeholder={`Search ${mode}…`}
          aria-label={`Search ${mode}`}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          style={{ width: '260px' }}
        />
        <div className="filter-bar-spacer hide-mobile" />
        {!loading && (
          <div className="t-meta muted" style={{ display: 'flex', alignItems: 'center', gap: '10px', flexWrap: 'wrap' }}>
            <span>{summaryText.countLabel}</span>
            {mode !== 'people' && summaryText.openMinor > 0 && (
              <span>
                &middot;{' '}
                <strong style={{ color: 'var(--ink)' }}>
                  <Figure
                    money={moneyFromMinor(summaryText.openMinor, funcCurrency)}
                    functionalCurrency={funcCurrency}
                    showCurrency
                    mode="signed"
                  />
                </strong>{' '}
                open
              </span>
            )}
            {mode === 'vendors' && (summaryText.missingW9 ?? 0) > 0 && (
              <span className="tag tag-warning">
                {formatCount(summaryText.missingW9 ?? 0)} missing W-9
              </span>
            )}
          </div>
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

      {/* Desktop 48px Table inside Card */}
      <div className="card hide-mobile">
        <div className="table-scroll">
          <table className="lt">
            <thead>
              {mode === 'customers' && (
                <tr>
                  <th>Customer</th>
                  <th style={{ width: '132px' }}>Code</th>
                  <th className="money col-money">Open receivable</th>
                  <th style={{ width: '104px' }}>Invoices</th>
                  <th style={{ width: '104px' }}>Terms</th>
                  <th style={{ width: '132px' }} />
                </tr>
              )}
              {mode === 'vendors' && (
                <tr>
                  <th>Vendor</th>
                  <th style={{ width: '132px' }}>Code</th>
                  <th className="money col-money">Open payable</th>
                  <th style={{ width: '156px' }}>1099 / W-9</th>
                  <th style={{ width: '104px' }}>Terms</th>
                  <th style={{ width: '112px' }} />
                </tr>
              )}
              {mode === 'people' && (
                <tr>
                  <th>Person</th>
                  <th style={{ width: '132px' }}>Code</th>
                  <th style={{ width: '164px' }}>Roles</th>
                  <th className="money col-money">Open reimbursements</th>
                  <th style={{ width: '164px' }} />
                </tr>
              )}
            </thead>
            <tbody>
              {loading ? (
                Array.from({ length: 4 }).map((_, i) => (
                  <tr key={i}>
                    <td colSpan={mode === 'people' ? 5 : 6}>
                      <span className="skel" style={{ width: '100%' }} />
                    </td>
                  </tr>
                ))
              ) : filtered.length === 0 ? (
                <tr>
                  <td colSpan={mode === 'people' ? 5 : 6} style={{ padding: '36px 16px' }}>
                    <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-start', gap: '10px' }}>
                      <span className="muted">
                        {query.trim()
                          ? `No ${mode} matching "${query.trim()}".`
                          : mode === 'customers'
                            ? 'No customers added yet.'
                            : mode === 'vendors'
                              ? 'No vendors added yet.'
                              : 'No owners or employees added yet.'}
                      </span>
                      {!query.trim() && canCreateContact && (
                        <button type="button" className="btn btn-sm" onClick={openCreateDrawer}>
                          <IconPlus size={14} />
                          <span>{ctaLabel}</span>
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              ) : (
                filtered.map((cp, i) => {
                  if (mode === 'customers') {
                    const openMinor = openARByCpId.get(cp.id) ?? 0;
                    const invCount = invoiceCountByCpId.get(cp.id) ?? 0;
                    return (
                      <tr
                        key={cp.id}
                        aria-selected={selectedCp?.id === cp.id}
                        style={{ cursor: 'pointer' }}
                        onClick={() => setSelectedCp(cp)}
                      >
                        <td>
                          <div className="truncate" style={{ fontWeight: 500 }}>{cp.name}</div>
                          {cp.email && <div className="t-meta muted truncate">{cp.email}</div>}
                        </td>
                        <td className="mono muted">{cp.code}</td>
                        <td className="money balance">
                          {openMinor === 0 ? (
                            <span className="whisper">&ndash;</span>
                          ) : (
                            <Figure
                              money={moneyFromMinor(openMinor, funcCurrency)}
                              functionalCurrency={funcCurrency}
                              showCurrency={i === firstNonZeroIdx}
                              mode="signed"
                            />
                          )}
                        </td>
                        <td className="t-meta muted num">
                          {invCount > 0 ? `${formatCount(invCount)}` : '–'}
                        </td>
                        <td className="t-meta muted num">Net {cp.payment_terms_days}</td>
                        <td style={{ textAlign: 'right' }} onClick={(e) => e.stopPropagation()}>
                          {canCreateDoc && (
                            <Link
                              to={`${base}/documents?tab=receivable&new=1&cp=${encodeURIComponent(cp.code)}`}
                              className="btn-link t-meta row-hover-action"
                            >
                              New invoice
                            </Link>
                          )}
                        </td>
                      </tr>
                    );
                  }

                  if (mode === 'vendors') {
                    const openMinor = openAPByCpId.get(cp.id) ?? 0;
                    const badge = w9Badge(cp);
                    return (
                      <tr
                        key={cp.id}
                        aria-selected={selectedCp?.id === cp.id}
                        style={{ cursor: 'pointer' }}
                        onClick={() => setSelectedCp(cp)}
                      >
                        <td>
                          <div className="truncate" style={{ fontWeight: 500 }}>{cp.name}</div>
                          {cp.email && <div className="t-meta muted truncate">{cp.email}</div>}
                        </td>
                        <td className="mono muted">{cp.code}</td>
                        <td className="money balance">
                          {openMinor === 0 ? (
                            <span className="whisper">&ndash;</span>
                          ) : (
                            <Figure
                              money={moneyFromMinor(openMinor, funcCurrency)}
                              functionalCurrency={funcCurrency}
                              showCurrency={i === firstNonZeroIdx}
                              mode="signed"
                            />
                          )}
                        </td>
                        <td>
                          {badge ? (
                            <span className={`tag ${badge.cls}`}>{badge.label}</span>
                          ) : (
                            <span className="whisper">–</span>
                          )}
                        </td>
                        <td className="t-meta muted num">Net {cp.payment_terms_days}</td>
                        <td style={{ textAlign: 'right' }} onClick={(e) => e.stopPropagation()}>
                          {canCreateDoc && (
                            <Link
                              to={`${base}/documents?tab=payable&new=1&cp=${encodeURIComponent(cp.code)}`}
                              className="btn-link t-meta row-hover-action"
                            >
                              New bill
                            </Link>
                          )}
                        </td>
                      </tr>
                    );
                  }

                  const personClaims = openClaimsForPerson(cp);
                  const openPersonClaims = personClaims.filter((c) => c.status !== 'settled');
                  const openClaimsMinor = openPersonClaims.reduce(
                    (sum, c) => sum + c.total_functional.amount_minor,
                    0,
                  );
                  const roles = [
                    cp.is_owner && 'Owner',
                    cp.is_employee && 'Employee',
                    cp.is_customer && 'Customer',
                    cp.is_vendor && 'Vendor',
                  ]
                    .filter(Boolean)
                    .join(', ');

                  return (
                    <tr
                      key={cp.id}
                      aria-selected={selectedCp?.id === cp.id}
                      style={{ cursor: 'pointer' }}
                      onClick={() => setSelectedCp(cp)}
                    >
                      <td>
                        <div className="truncate" style={{ fontWeight: 500 }}>{cp.name}</div>
                        {cp.email && <div className="t-meta muted truncate">{cp.email}</div>}
                      </td>
                      <td className="mono muted">{cp.code}</td>
                      <td className="t-meta muted">{roles || 'Contact'}</td>
                      <td className="money balance">
                        {openClaimsMinor === 0 ? (
                          <span className="whisper">&ndash;</span>
                        ) : (
                          <Figure
                            money={moneyFromMinor(openClaimsMinor, funcCurrency)}
                            functionalCurrency={funcCurrency}
                            showCurrency={i === firstNonZeroIdx}
                            mode="signed"
                          />
                        )}
                      </td>
                      <td style={{ textAlign: 'right' }} onClick={(e) => e.stopPropagation()}>
                        {canCreateClaim && (
                          <Link
                            to={`${base}/transactions/reimbursements?new=1&claimant=${encodeURIComponent(cp.name)}`}
                            className="btn-link t-meta row-hover-action"
                          >
                            New reimbursement
                          </Link>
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

      {/* Mobile 60px Rows inside Card */}
      <div className="card show-mobile">
        {loading ? (
          <div style={{ padding: '16px' }}>
            <span className="skel" style={{ width: '100%', height: '24px' }} />
          </div>
        ) : filtered.length === 0 ? (
          <div className="muted" style={{ padding: '24px 16px' }}>
            No {mode} in this view.
          </div>
        ) : (
          filtered.map((cp) => {
            const openMinor =
              mode === 'customers'
                ? (openARByCpId.get(cp.id) ?? 0)
                : mode === 'vendors'
                  ? (openAPByCpId.get(cp.id) ?? 0)
                  : openClaimsForPerson(cp)
                      .filter((c) => c.status !== 'settled')
                      .reduce((s, c) => s + c.total_functional.amount_minor, 0);
            const badge = mode === 'vendors' ? w9Badge(cp) : null;
            return (
              <button
                key={cp.id}
                type="button"
                className="mobile-row"
                onClick={() => setSelectedCp(cp)}
              >
                <div className="mobile-row-left">
                  <span className="truncate" style={{ fontWeight: 500 }}>{cp.name}</span>
                  <span className="t-meta muted">
                    <span className="mono">{cp.code}</span>
                    {badge && (
                      <>
                        {' '}
                        &middot; <span className={`tag ${badge.cls}`}>{badge.label}</span>
                      </>
                    )}
                  </span>
                </div>
                <div className="mobile-row-right">
                  <span className="num" style={{ fontWeight: 600 }}>
                    {openMinor === 0 ? (
                      <span className="whisper">&ndash;</span>
                    ) : (
                      <Figure
                        money={moneyFromMinor(openMinor, funcCurrency)}
                        functionalCurrency={funcCurrency}
                        showCurrency
                        mode="signed"
                      />
                    )}
                  </span>
                  <span className="t-meta muted">Net {cp.payment_terms_days}</span>
                </div>
              </button>
            );
          })
        )}
      </div>

      {/* 560px Contact Profile Drawer */}
      <Drawer
        open={Boolean(selectedCp)}
        onClose={() => setSelectedCp(null)}
        title={selectedCp?.name ?? ''}
        subtitle={
          selectedCp
            ? [
                selectedCp.code,
                selectedCp.email || null,
                `Net ${selectedCp.payment_terms_days}`,
              ]
                .filter(Boolean)
                .join(' · ')
            : ''
        }
        icon={
          selectedCp?.is_vendor && !selectedCp.is_customer ? (
            <IconVendor size={18} />
          ) : selectedCp?.is_owner || selectedCp?.is_employee ? (
            <IconPerson size={18} />
          ) : (
            <IconCustomer size={18} />
          )
        }
        size={560}
        autoFocusField={false}
        footer={
          selectedCp ? (
            <>
              <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
                {selectedCp.is_customer && canCreateDoc && (
                  <button
                    type="button"
                    className="btn btn-primary"
                    onClick={() => {
                      const c = selectedCp.code;
                      setSelectedCp(null);
                      navigate(`${base}/documents?tab=receivable&new=1&cp=${encodeURIComponent(c)}`);
                    }}
                  >
                    <IconInvoice size={15} />
                    <span>New invoice</span>
                  </button>
                )}
                {selectedCp.is_vendor && canCreateDoc && (
                  <button
                    type="button"
                    className={selectedCp.is_customer ? 'btn' : 'btn btn-primary'}
                    onClick={() => {
                      const c = selectedCp.code;
                      setSelectedCp(null);
                      navigate(`${base}/documents?tab=payable&new=1&cp=${encodeURIComponent(c)}`);
                    }}
                  >
                    <IconBill size={15} />
                    <span>New bill</span>
                  </button>
                )}
                {(selectedCp.is_owner || selectedCp.is_employee) && canCreateClaim && (
                  <button
                    type="button"
                    className={!selectedCp.is_customer && !selectedCp.is_vendor ? 'btn btn-primary' : 'btn'}
                    onClick={() => {
                      const n = selectedCp.name;
                      setSelectedCp(null);
                      navigate(`${base}/transactions/reimbursements?new=1&claimant=${encodeURIComponent(n)}`);
                    }}
                  >
                    <IconReimbursements size={15} />
                    <span>New reimbursement</span>
                  </button>
                )}
              </div>
              <button type="button" className="btn" onClick={() => setSelectedCp(null)}>
                Close
              </button>
            </>
          ) : undefined
        }
      >
        {selectedCp && (
          <>
            {/* Metadata overview */}
            <div className="detail-kv-grid">
              <div>
                <div className="t-meta muted">Roles</div>
                <div style={{ display: 'flex', gap: '6px', flexWrap: 'wrap', marginTop: '4px' }}>
                  {selectedCp.is_customer && <span className="tag">Customer</span>}
                  {selectedCp.is_vendor && <span className="tag">Vendor</span>}
                  {selectedCp.is_owner && <span className="tag">Owner</span>}
                  {selectedCp.is_employee && <span className="tag">Employee</span>}
                </div>
              </div>
              <div>
                <div className="t-meta muted">Currency &amp; terms</div>
                <div style={{ marginTop: '4px', fontWeight: 500 }}>
                  <span className="mono">{selectedCp.default_currency}</span> &middot; Net {selectedCp.payment_terms_days}
                </div>
              </div>
              {selectedCp.is_customer && (
                <div>
                  <div className="t-meta muted">Open receivable</div>
                  <div className="t-card num" style={{ marginTop: '2px' }}>
                    <Figure
                      money={moneyFromMinor(openARByCpId.get(selectedCp.id) ?? 0, funcCurrency)}
                      functionalCurrency={funcCurrency}
                      showCurrency
                      mode="signed"
                    />
                  </div>
                </div>
              )}
              {selectedCp.is_vendor && (
                <div>
                  <div className="t-meta muted">Open payable</div>
                  <div className="t-card num" style={{ marginTop: '2px' }}>
                    <Figure
                      money={moneyFromMinor(openAPByCpId.get(selectedCp.id) ?? 0, funcCurrency)}
                      functionalCurrency={funcCurrency}
                      showCurrency
                      mode="signed"
                    />
                  </div>
                </div>
              )}
            </div>

            {/* 1099 / W-9 & Encrypted TIN Section (for vendors or contacts with TIN) */}
            {(selectedCp.is_vendor || selectedCp.is_1099_eligible || selectedCp.has_tin) && (
              <div className="drawer-section-box">
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: '8px' }}>
                  <div>
                    <div className="t-meta" style={{ color: 'var(--ink)', fontWeight: 600 }}>
                      Tax &amp; 1099 compliance
                    </div>
                    <div className="t-meta muted">
                      {taxClassLabel(selectedCp.tax_classification)}
                      {selectedCp.is_1099_eligible ? ' · 1099-NEC eligible' : ' · Not 1099 reportable'}
                    </div>
                  </div>
                  {(() => {
                    const b = w9Badge(selectedCp);
                    return b ? <span className={`tag ${b.cls}`}>{b.label}</span> : null;
                  })()}
                </div>

                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: '10px', marginTop: '12px', paddingTop: '12px', borderTop: '1px solid var(--border)' }}>
                  <div>
                    <div className="t-meta muted">Taxpayer ID (TIN / EIN)</div>
                    {revealedTin ? (
                      <div style={{ display: 'flex', alignItems: 'center', gap: '8px', marginTop: '2px' }}>
                        <code className="mono" style={{ fontSize: '14px', color: 'var(--ink)' }}>
                          {revealedTin}
                        </code>
                        <CopyButton value={revealedTin} label="Copy TIN" />
                      </div>
                    ) : (
                      <div className="mono muted" style={{ marginTop: '2px' }}>
                        {selectedCp.has_tin ? '•••-••-•••• (encrypted at rest)' : 'Not on file'}
                      </div>
                    )}
                  </div>

                  {selectedCp.has_tin && canRevealTIN && (
                    revealedTin ? (
                      <button
                        type="button"
                        className="btn btn-sm"
                        onClick={() => setRevealedTin(null)}
                      >
                        <IconEyeOff size={14} />
                        <span>Hide</span>
                      </button>
                    ) : (
                      <button
                        type="button"
                        className="btn btn-sm"
                        disabled={tinLoading}
                        onClick={() => void handleRevealTIN()}
                      >
                        <IconEye size={14} />
                        <span>{tinLoading ? 'Decrypting…' : 'Reveal TIN'}</span>
                      </button>
                    )
                  )}
                </div>

                {revealedTin && (
                  <div className="t-meta muted" style={{ marginTop: '8px' }}>
                    This view was recorded in the audit log.
                  </div>
                )}
                {tinError && (
                  <div className="t-meta text-danger" style={{ marginTop: '8px' }} role="alert">
                    {tinError}
                  </div>
                )}
              </div>
            )}

            {/* Related Invoices */}
            {selectedInvoices.length > 0 && (
              <div>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: '8px' }}>
                  <span className="t-meta" style={{ fontWeight: 600, color: 'var(--ink)' }}>
                    Invoices ({formatCount(selectedInvoices.length)})
                  </span>
                  <Link to={`${base}/documents`} className="t-meta" onClick={() => setSelectedCp(null)}>
                    All invoices &rarr;
                  </Link>
                </div>
                <div className="card">
                  <div className="home-list">
                    {selectedInvoices.slice(0, 6).map((d) => (
                      <Link
                        key={d.id}
                        to={`${base}/documents?open=${encodeURIComponent(d.id)}`}
                        className="home-list-row"
                        onClick={() => setSelectedCp(null)}
                      >
                        <span style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', minWidth: 0 }}>
                          <IconInvoice size={16} className="muted" />
                          <span className="mono">{d.doc_number}</span>
                          <span className="t-meta muted">{formatDateCompact(d.issue_date)}</span>
                        </span>
                        <span style={{ display: 'inline-flex', alignItems: 'center', gap: '10px' }}>
                          <span className="num">
                            <Figure money={d.functional_total} functionalCurrency={funcCurrency} showCurrency mode="signed" />
                          </span>
                          <IconChevronRight size={14} className="muted" />
                        </span>
                      </Link>
                    ))}
                  </div>
                </div>
              </div>
            )}

            {/* Related Bills */}
            {selectedBills.length > 0 && (
              <div>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: '8px' }}>
                  <span className="t-meta" style={{ fontWeight: 600, color: 'var(--ink)' }}>
                    Vendor bills ({formatCount(selectedBills.length)})
                  </span>
                  <Link to={`${base}/documents?tab=payable`} className="t-meta" onClick={() => setSelectedCp(null)}>
                    All bills &rarr;
                  </Link>
                </div>
                <div className="card">
                  <div className="home-list">
                    {selectedBills.slice(0, 6).map((d) => (
                      <Link
                        key={d.id}
                        to={`${base}/documents?tab=payable&open=${encodeURIComponent(d.id)}`}
                        className="home-list-row"
                        onClick={() => setSelectedCp(null)}
                      >
                        <span style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', minWidth: 0 }}>
                          <IconBill size={16} className="muted" />
                          <span className="mono">{d.doc_number}</span>
                          <span className="t-meta muted">{formatDateCompact(d.issue_date)}</span>
                        </span>
                        <span style={{ display: 'inline-flex', alignItems: 'center', gap: '10px' }}>
                          <span className="num">
                            <Figure money={d.functional_total} functionalCurrency={funcCurrency} showCurrency mode="signed" />
                          </span>
                          <IconChevronRight size={14} className="muted" />
                        </span>
                      </Link>
                    ))}
                  </div>
                </div>
              </div>
            )}

            {/* Related Reimbursements */}
            {selectedClaims.length > 0 && (
              <div>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: '8px' }}>
                  <span className="t-meta" style={{ fontWeight: 600, color: 'var(--ink)' }}>
                    Reimbursements ({formatCount(selectedClaims.length)})
                  </span>
                  <Link to={`${base}/transactions/reimbursements`} className="t-meta" onClick={() => setSelectedCp(null)}>
                    All claims &rarr;
                  </Link>
                </div>
                <div className="card">
                  <div className="home-list">
                    {selectedClaims.slice(0, 6).map((c) => (
                      <Link
                        key={c.id}
                        to={`${base}/transactions/reimbursements?open=${encodeURIComponent(c.id)}`}
                        className="home-list-row"
                        onClick={() => setSelectedCp(null)}
                      >
                        <span style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', minWidth: 0 }}>
                          <IconReimbursements size={16} className="muted" />
                          <span className="truncate">{c.title}</span>
                          <span className={`tag ${c.status === 'settled' ? 'tag-positive' : c.status === 'submitted' ? 'tag-warning' : ''}`}>
                            {c.status}
                          </span>
                        </span>
                        <span className="num">
                          <Figure money={c.total_functional} functionalCurrency={funcCurrency} showCurrency mode="signed" />
                        </span>
                      </Link>
                    ))}
                  </div>
                </div>
              </div>
            )}
          </>
        )}
      </Drawer>

      {/* 480px New Contact Drawer */}
      <Drawer
        open={creating}
        onClose={() => setCreating(false)}
        title={ctaLabel}
        subtitle="Customers, vendors, owners, and employees share one unified directory"
        icon={<ModeIcon size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setCreating(false)}>
              Cancel
            </button>
            <button
              type="submit"
              form="obk-contact-form"
              className="btn btn-primary"
              disabled={saving}
            >
              {saving ? 'Saving…' : 'Create contact'}
            </button>
          </>
        }
      >
        <form id="obk-contact-form" onSubmit={handleCreate} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          {formError && (
            <div className="notice notice-danger" role="alert">
              {formError}
            </div>
          )}

          <div className="field">
            <label className="field-label">Display / legal name</label>
            <input
              className="input"
              required
              placeholder={mode === 'vendors' ? 'Pinecrest Design Co.' : mode === 'people' ? 'Jordan Reyes' : 'Cedar Creek Partners'}
              value={name}
              onChange={(e) => {
                const v = e.target.value;
                setName(v);
                if (!codeTouched) setCode(slugifyCode(v));
              }}
            />
          </div>

          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">Code (slug)</label>
              <input
                className="input mono"
                required
                placeholder="cedar-creek"
                value={code}
                onChange={(e) => {
                  setCodeTouched(true);
                  setCode(e.target.value);
                }}
              />
            </div>
            <div className="field">
              <label className="field-label">Email</label>
              <input
                type="email"
                className="input"
                placeholder="billing@company.com"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
              />
            </div>
          </div>

          <div className="field">
            <span className="field-label">Roles</span>
            <div style={{ display: 'flex', gap: '16px', flexWrap: 'wrap', paddingTop: '4px' }}>
              <label style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', cursor: 'pointer' }}>
                <input type="checkbox" checked={isCustomer} onChange={(e) => setIsCustomer(e.target.checked)} />
                <span>Customer</span>
              </label>
              <label style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', cursor: 'pointer' }}>
                <input type="checkbox" checked={isVendor} onChange={(e) => setIsVendor(e.target.checked)} />
                <span>Vendor</span>
              </label>
              <label style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', cursor: 'pointer' }}>
                <input type="checkbox" checked={isOwner} onChange={(e) => setIsOwner(e.target.checked)} />
                <span>Owner</span>
              </label>
              <label style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', cursor: 'pointer' }}>
                <input type="checkbox" checked={isEmployee} onChange={(e) => setIsEmployee(e.target.checked)} />
                <span>Employee</span>
              </label>
            </div>
          </div>

          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">Payment terms (days)</label>
              <input
                type="number"
                min={0}
                max={365}
                className="input num"
                value={termsDays}
                onChange={(e) => setTermsDays(e.target.value)}
              />
            </div>
            <div className="field">
              <label className="field-label">Default currency</label>
              <input
                className="input mono"
                maxLength={3}
                value={currency}
                onChange={(e) => setCurrency(e.target.value.toUpperCase())}
              />
            </div>
          </div>

          {isVendor && (
            <div className="drawer-section-box" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
              <label style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', cursor: 'pointer', fontWeight: 500 }}>
                <input type="checkbox" checked={is1099} onChange={(e) => setIs1099(e.target.checked)} />
                <span>Track for 1099-NEC reporting</span>
              </label>

              <div className="drawer-form-grid-2">
                <div className="field">
                  <label className="field-label">Tax classification</label>
                  <select className="select" value={taxClass} onChange={(e) => setTaxClass(e.target.value)}>
                    <option value="individual">Individual / Sole prop</option>
                    <option value="llc_single">Single-member LLC</option>
                    <option value="llc_partnership">Partnership LLC</option>
                    <option value="llc_s_corp">LLC (S-Corp)</option>
                    <option value="llc_c_corp">LLC (C-Corp)</option>
                    <option value="s_corp">S-Corporation</option>
                    <option value="c_corp">C-Corporation</option>
                    <option value="foreign">Foreign (W-8BEN)</option>
                    <option value="other">Other</option>
                  </select>
                </div>
                {is1099 && (
                  <div className="field">
                    <label className="field-label">W-9 status</label>
                    <select className="select" value={w9Status} onChange={(e) => setW9Status(e.target.value)}>
                      <option value="missing">Missing</option>
                      <option value="requested">Requested</option>
                      <option value="received">Received</option>
                    </select>
                  </div>
                )}
              </div>

              <div className="field">
                <label className="field-label">TIN / EIN (optional, encrypted at rest)</label>
                <input
                  className="input mono"
                  placeholder="XX-XXXXXXX"
                  autoComplete="off"
                  value={tin}
                  onChange={(e) => setTin(e.target.value)}
                />
              </div>
            </div>
          )}
        </form>
      </Drawer>
    </div>
  );
}
