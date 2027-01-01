import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useNavigate } from 'react-router-dom';
import { api } from '../lib/api';
import { useApp } from '../lib/appContext';
import type { Account } from '../lib/types';
import {
  IconAccounts,
  IconActivity,
  IconAudit,
  IconBalanceSheet,
  IconBank,
  IconBankReview,
  IconBill,
  IconCompany,
  IconContacts,
  IconCustomer,
  IconDimensions,
  IconHome,
  IconInvoice,
  IconJournal,
  IconPerson,
  IconPnL,
  IconProposals,
  IconReceipt,
  IconReconcile,
  IconReimbursements,
  IconSchedule,
  IconSearch,
  IconSettings,
  IconTrialBalance,
  IconUpload,
  IconVendor,
} from './Icons';

interface PaletteItem {
  id: string;
  group: string;
  label: string;
  hint?: string;
  icon: ReactNode;
  run: () => void;
}

export function CommandPalette({ entitySlug }: { entitySlug: string }) {
  const { paletteOpen, setPaletteOpen, entities, theme, setTheme, can } = useApp();
  const navigate = useNavigate();
  const inputRef = useRef<HTMLInputElement | null>(null);
  const [query, setQuery] = useState('');
  const [activeIdx, setActiveIdx] = useState(0);
  const [accounts, setAccounts] = useState<Account[]>([]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setPaletteOpen(!paletteOpen);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [paletteOpen, setPaletteOpen]);

  useEffect(() => {
    if (!paletteOpen) return;
    setQuery('');
    setActiveIdx(0);
    window.requestAnimationFrame(() => inputRef.current?.focus());
    if (entitySlug) {
      api
        .listAccounts(entitySlug, false)
        .then(setAccounts)
        .catch(() => {});
    }
  }, [paletteOpen, entitySlug]);

  const items = useMemo<PaletteItem[]>(() => {
    const base = `/e/${encodeURIComponent(entitySlug)}`;
    const close = () => setPaletteOpen(false);
    const go = (path: string) => () => {
      close();
      navigate(path);
    };

    const list: PaletteItem[] = [
      { id: 'nav-home', group: 'Navigate', label: 'Home', hint: 'Cash & summary', icon: <IconHome size={16} />, run: go(`${base}/home`) },
      { id: 'nav-bank', group: 'Navigate', label: 'Inbox · Bank review', hint: 'Categorize & import', icon: <IconBankReview size={16} />, run: go(`${base}/inbox/bank`) },
      { id: 'nav-proposals', group: 'Navigate', label: 'Inbox · Agent proposals', hint: 'Pending approvals', icon: <IconProposals size={16} />, run: go(`${base}/inbox/proposals`) },
      { id: 'nav-activity', group: 'Navigate', label: 'Transactions · All activity', hint: 'Account running balances', icon: <IconActivity size={16} />, run: go(`${base}/transactions/activity`) },
      { id: 'nav-entries', group: 'Navigate', label: 'Transactions · Journal entries', hint: 'Double-entry register', icon: <IconJournal size={16} />, run: go(`${base}/transactions/entries`) },
      { id: 'nav-reimbursements', group: 'Navigate', label: 'Transactions · Reimbursements', hint: 'Expense claims', icon: <IconReimbursements size={16} />, run: go(`${base}/transactions/reimbursements`) },
      { id: 'nav-receipts', group: 'Navigate', label: 'Transactions · Receipts', hint: 'Evidence vault', icon: <IconReceipt size={16} />, run: go(`${base}/transactions/receipts`) },
      { id: 'nav-invoices', group: 'Navigate', label: 'Invoices & Bills · Invoices', hint: 'Accounts receivable', icon: <IconInvoice size={16} />, run: go(`${base}/documents`) },
      { id: 'nav-bills', group: 'Navigate', label: 'Invoices & Bills · Bills', hint: 'Accounts payable', icon: <IconBill size={16} />, run: go(`${base}/documents?tab=payable`) },
      { id: 'nav-customers', group: 'Navigate', label: 'Contacts · Customers', hint: 'AR directory', icon: <IconCustomer size={16} />, run: go(`${base}/contacts/customers`) },
      { id: 'nav-vendors', group: 'Navigate', label: 'Contacts · Vendors', hint: 'AP & 1099 directory', icon: <IconVendor size={16} />, run: go(`${base}/contacts/vendors`) },
      { id: 'nav-people', group: 'Navigate', label: 'Contacts · People', hint: 'Owners & employees', icon: <IconPerson size={16} />, run: go(`${base}/contacts/people`) },
      { id: 'nav-reports-pnl', group: 'Navigate', label: 'Reports · Profit & Loss', icon: <IconPnL size={16} />, run: go(`${base}/reports?tab=pnl`) },
      { id: 'nav-reports-bs', group: 'Navigate', label: 'Reports · Balance Sheet', icon: <IconBalanceSheet size={16} />, run: go(`${base}/reports?tab=balance-sheet`) },
      { id: 'nav-reports-tb', group: 'Navigate', label: 'Reports · Trial Balance', icon: <IconTrialBalance size={16} />, run: go(`${base}/reports?tab=trial-balance`) },
      { id: 'nav-accounts', group: 'Navigate', label: 'Accounting · Chart of accounts', icon: <IconAccounts size={16} />, run: go(`${base}/accounting/accounts`) },
      { id: 'nav-schedules', group: 'Navigate', label: 'Accounting · Schedules', hint: 'Prepaid, rev-rec, depreciation', icon: <IconSchedule size={16} />, run: go(`${base}/accounting/schedules`) },
      { id: 'nav-close', group: 'Navigate', label: 'Accounting · Reconcile & close', hint: 'Month-end close & recon', icon: <IconReconcile size={16} />, run: go(`${base}/accounting/close`) },
      { id: 'nav-audit', group: 'Navigate', label: 'Accounting · Audit log', hint: 'Hash-chain integrity', icon: <IconAudit size={16} />, run: go(`${base}/accounting/audit`) },
      { id: 'nav-dimensions', group: 'Navigate', label: 'Settings · Dimensions', hint: 'Classes, departments, projects', icon: <IconDimensions size={16} />, run: go(`${base}/settings/dimensions`) },
      ...(can('token:manage')
        ? [{ id: 'nav-people-access', group: 'Navigate', label: 'Settings · People & access', hint: 'Invite CPA, bookkeeper, team', icon: <IconContacts size={16} />, run: go(`${base}/settings/people`) }]
        : []),
      { id: 'nav-settings', group: 'Navigate', label: 'Settings', hint: 'People, sources, rules, companies', icon: <IconSettings size={16} />, run: go(`${base}/settings`) },
    ];

    if (can('entry:post')) {
      list.push(
        { id: 'act-new-invoice', group: 'Actions', label: 'New invoice', hint: 'Customer invoice', icon: <IconInvoice size={16} />, run: go(`${base}/documents?tab=receivable&new=1`) },
        { id: 'act-new-bill', group: 'Actions', label: 'New bill', hint: 'Vendor bill', icon: <IconBill size={16} />, run: go(`${base}/documents?tab=payable&new=1`) },
      );
    }
    if (can('account:write')) {
      list.push({ id: 'act-new-contact', group: 'Actions', label: 'New contact', hint: 'Customer, vendor, or person', icon: <IconContacts size={16} />, run: go(`${base}/contacts/customers?new=1`) });
    }
    if (can('claim:submit')) {
      list.push({ id: 'act-new-claim', group: 'Actions', label: 'New reimbursement', hint: 'Expense voucher', icon: <IconReimbursements size={16} />, run: go(`${base}/transactions/reimbursements?new=1`) });
    }
    if (can('entry:post') || can('entry:post_adjusting') || can('entry:propose')) {
      list.push({ id: 'act-new-entry', group: 'Actions', label: 'New journal entry', hint: 'Open composer', icon: <IconJournal size={16} />, run: go(`${base}/transactions/entries?new=1`) });
    }
    if (can('source:sync')) {
      list.push({ id: 'act-import', group: 'Actions', label: 'Import bank statement', hint: 'CSV, OFX, QFX, QBO', icon: <IconUpload size={16} />, run: go(`${base}/inbox/bank?import=1`) });
    }
    if (can('attachment:write')) {
      list.push({ id: 'act-upload-receipt', group: 'Actions', label: 'Upload receipt', hint: 'Evidence vault', icon: <IconReceipt size={16} />, run: go(`${base}/transactions/receipts?upload=1`) });
    }
    list.push({
      id: 'act-theme',
      group: 'Actions',
      label: `Switch theme (current: ${theme})`,
      hint: 'Light / Dark / System',
      icon: <IconSettings size={16} />,
      run: () => {
        const next = theme === 'dark' ? 'light' : theme === 'light' ? 'system' : 'dark';
        setTheme(next);
        close();
      },
    });

    for (const ent of entities) {
      if (ent.slug === entitySlug) continue;
      list.push({
        id: `ent-${ent.slug}`,
        group: 'Switch company',
        label: ent.legal_name,
        hint: ent.slug,
        icon: <IconCompany size={16} />,
        run: go(`/e/${encodeURIComponent(ent.slug)}/home`),
      });
    }

    for (const a of accounts) {
      list.push({
        id: `acct-${a.code}`,
        group: 'Account activity',
        label: `${a.code} ${a.name}`,
        hint: a.account_type,
        icon: a.sub_type === 'bank' ? <IconBank size={16} /> : <IconAccounts size={16} />,
        run: go(`${base}/transactions/activity?account=${encodeURIComponent(a.code)}`),
      });
    }

    const q = query.trim().toLowerCase();
    if (!q) return list.slice(0, 18);
    return list
      .filter(
        (it) =>
          it.label.toLowerCase().includes(q) ||
          (it.hint ?? '').toLowerCase().includes(q) ||
          it.group.toLowerCase().includes(q),
      )
      .slice(0, 20);
  }, [entitySlug, entities, accounts, query, theme, setTheme, can, navigate, setPaletteOpen]);

  useEffect(() => {
    setActiveIdx(0);
  }, [query]);

  if (!paletteOpen || typeof document === 'undefined') return null;

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      setPaletteOpen(false);
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActiveIdx((i) => Math.min(items.length - 1, i + 1));
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActiveIdx((i) => Math.max(0, i - 1));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      items[activeIdx]?.run();
    }
  };

  let lastGroup = '';

  return createPortal(
    <div
      className="palette-backdrop"
      role="presentation"
      onClick={(e) => {
        if (e.target === e.currentTarget) setPaletteOpen(false);
      }}
    >
      <div className="palette-box" role="dialog" aria-modal="true" aria-label="Search or jump">
        <div className="palette-input-row">
          <IconSearch size={16} className="muted" />
          <input
            ref={inputRef}
            type="text"
            className="palette-input"
            placeholder="Jump to account, page, contact, or action…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={handleKeyDown}
          />
          <span className="t-meta whisper mono">Esc</span>
        </div>
        <div className="palette-list">
          {items.length === 0 ? (
            <div className="t-meta muted" style={{ padding: '16px 10px' }}>
              No matches for &ldquo;{query}&rdquo;.
            </div>
          ) : (
            items.map((it, idx) => {
              const showGroup = it.group !== lastGroup;
              lastGroup = it.group;
              return (
                <div key={it.id}>
                  {showGroup && <div className="palette-group">{it.group}</div>}
                  <button
                    type="button"
                    className={`palette-row ${idx === activeIdx ? 'palette-row-active' : ''}`}
                    onMouseEnter={() => setActiveIdx(idx)}
                    onClick={it.run}
                  >
                    <span className="palette-row-left">
                      <span className="palette-row-icon">{it.icon}</span>
                      <span className="truncate">{it.label}</span>
                    </span>
                    {it.hint && <span className="t-meta muted">{it.hint}</span>}
                  </button>
                </div>
              );
            })
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
}
