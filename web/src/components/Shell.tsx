import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Link, Outlet, useLocation, useNavigate, useParams } from 'react-router-dom';
import { accessSummary } from '../lib/access';
import { setLastEntitySlug, useApp, type ThemePref } from '../lib/appContext';
import { formatTaxForm } from '../lib/dates';
import { formatCount } from '../lib/money';
import type { Entity } from '../lib/types';
import { BottomSheet } from './BottomSheet';
import { CommandPalette } from './CommandPalette';
import {
  BrandMark,
  IconAccounting,
  IconAccounts,
  IconActivity,
  IconAudit,
  IconBankReview,
  IconBill,
  IconCheck,
  IconChevron,
  IconContacts,
  IconCustomer,
  IconDocuments,
  IconHome,
  IconInbox,
  IconInvoice,
  IconJournal,
  IconMore,
  IconPerson,
  IconProposals,
  IconReceipt,
  IconReconcile,
  IconReimbursements,
  IconReports,
  IconSchedule,
  IconSearch,
  IconSettings,
  IconTie,
  IconTransactions,
  IconVendor,
} from './Icons';

export interface EntityTreeItem {
  entity: Entity;
  isChild: boolean;
}

export function buildEntityTree(entities: Entity[]): EntityTreeItem[] {
  const byId = new Map<string, Entity>();
  for (const e of entities) byId.set(e.id, e);

  const roots: Entity[] = [];
  const childrenByParent = new Map<string, Entity[]>();
  for (const e of entities) {
    if (e.parent_entity_id && byId.has(e.parent_entity_id)) {
      const list = childrenByParent.get(e.parent_entity_id) ?? [];
      list.push(e);
      childrenByParent.set(e.parent_entity_id, list);
    } else {
      roots.push(e);
    }
  }

  const ordered: EntityTreeItem[] = [];
  for (const root of roots) {
    ordered.push({ entity: root, isChild: false });
    const kids = childrenByParent.get(root.id) ?? [];
    kids.sort((a, b) => {
      if (a.entity_kind !== b.entity_kind) return a.entity_kind === 'operating' ? -1 : 1;
      return a.legal_name.localeCompare(b.legal_name);
    });
    for (const kid of kids) {
      ordered.push({ entity: kid, isChild: true });
    }
  }
  return ordered;
}

interface NavDef {
  key: string;
  to: string;
  matchPrefix: string;
  label: string;
  icon: ReactNode;
  badge?: string | null;
}

interface PageTabDef {
  key: string;
  to: string;
  label: string;
  icon: ReactNode;
  active: boolean;
  count?: number | null;
}

function pageTitleForPath(pathname: string): string {
  if (pathname.includes('/inbox')) return 'Inbox';
  if (pathname.includes('/transactions')) return 'Transactions';
  if (pathname.includes('/documents')) return 'Invoices & Bills';
  if (pathname.includes('/contacts')) return 'Contacts';
  if (pathname.includes('/reports')) return 'Reports';
  if (pathname.includes('/accounting')) return 'Accounting';
  if (pathname.includes('/settings')) return 'Settings';
  return 'Home';
}

export function Shell() {
  const { entity: entityParam = '' } = useParams<{ entity: string }>();
  const location = useLocation();
  const navigate = useNavigate();
  const {
    actor,
    localOwnerMode,
    entities,
    theme,
    setTheme,
    signOut,
    countsByEntity,
    refreshEntityCounts,
    verifyState,
    setPaletteOpen,
    headerAction,
    headerSubtitle,
  } = useApp();

  const [switcherOpen, setSwitcherOpen] = useState(false);
  const [actorMenuOpen, setActorMenuOpen] = useState(false);
  const [mobileMoreOpen, setMobileMoreOpen] = useState(false);

  const switcherRef = useRef<HTMLDivElement | null>(null);
  const actorRef = useRef<HTMLDivElement | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const activeTabRef = useRef<HTMLAnchorElement | null>(null);

  const entityTree = useMemo(() => buildEntityTree(entities), [entities]);
  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entityParam) ?? null,
    [entities, entityParam],
  );

  useEffect(() => {
    if (entityParam) {
      setLastEntitySlug(entityParam);
      void refreshEntityCounts(entityParam);
    }
  }, [entityParam, refreshEntityCounts]);

  useEffect(() => {
    scrollRef.current?.scrollTo({ top: 0 });
    setMobileMoreOpen(false);
    activeTabRef.current?.scrollIntoView({ inline: 'nearest', block: 'nearest' });
  }, [location.pathname, location.search, entityParam]);

  useEffect(() => {
    const onOutside = (e: MouseEvent) => {
      if (switcherRef.current && !switcherRef.current.contains(e.target as Node)) {
        setSwitcherOpen(false);
      }
      if (actorRef.current && !actorRef.current.contains(e.target as Node)) {
        setActorMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onOutside);
    return () => document.removeEventListener('mousedown', onOutside);
  }, []);

  const counts = countsByEntity[entityParam];
  const bothLoaded =
    counts !== undefined && counts.unmatched !== null && counts.pendingProposals !== null;
  const inboxTotal = bothLoaded ? (counts.unmatched ?? 0) + (counts.pendingProposals ?? 0) : null;
  const inboxBadge =
    inboxTotal !== null && inboxTotal > 0 ? (inboxTotal > 99 ? '99+' : formatCount(inboxTotal)) : null;

  const base = `/e/${encodeURIComponent(entityParam)}`;

  const primaryNav: NavDef[] = [
    {
      key: 'home',
      to: `${base}/home`,
      matchPrefix: `${base}/home`,
      label: 'Home',
      icon: <IconHome size={18} />,
    },
    {
      key: 'inbox',
      to: `${base}/inbox/bank`,
      matchPrefix: `${base}/inbox`,
      label: 'Inbox',
      icon: <IconInbox size={18} />,
      badge: inboxBadge,
    },
    {
      key: 'transactions',
      to: `${base}/transactions/activity`,
      matchPrefix: `${base}/transactions`,
      label: 'Transactions',
      icon: <IconTransactions size={18} />,
    },
    {
      key: 'documents',
      to: `${base}/documents`,
      matchPrefix: `${base}/documents`,
      label: 'Invoices & Bills',
      icon: <IconDocuments size={18} />,
    },
    {
      key: 'contacts',
      to: `${base}/contacts/customers`,
      matchPrefix: `${base}/contacts`,
      label: 'Contacts',
      icon: <IconContacts size={18} />,
    },
    {
      key: 'reports',
      to: `${base}/reports`,
      matchPrefix: `${base}/reports`,
      label: 'Reports',
      icon: <IconReports size={18} />,
    },
    {
      key: 'accounting',
      to: `${base}/accounting/accounts`,
      matchPrefix: `${base}/accounting`,
      label: 'Accounting',
      icon: <IconAccounting size={18} />,
    },
  ];

  // Unified underlined page tabs with canonical 16px domain icons
  const pageTabs = useMemo<PageTabDef[] | null>(() => {
    if (location.pathname.startsWith(`${base}/inbox`)) {
      return [
        {
          key: 'bank',
          to: `${base}/inbox/bank`,
          label: 'Bank review',
          icon: <IconBankReview size={16} />,
          active: location.pathname.startsWith(`${base}/inbox/bank`),
          count: counts?.unmatched,
        },
        {
          key: 'proposals',
          to: `${base}/inbox/proposals`,
          label: 'Agent proposals',
          icon: <IconProposals size={16} />,
          active: location.pathname.startsWith(`${base}/inbox/proposals`),
          count: counts?.pendingProposals,
        },
      ];
    }
    if (location.pathname.startsWith(`${base}/transactions`)) {
      return [
        {
          key: 'activity',
          to: `${base}/transactions/activity`,
          label: 'All activity',
          icon: <IconActivity size={16} />,
          active: location.pathname.startsWith(`${base}/transactions/activity`),
        },
        {
          key: 'entries',
          to: `${base}/transactions/entries`,
          label: 'Journal entries',
          icon: <IconJournal size={16} />,
          active: location.pathname.startsWith(`${base}/transactions/entries`),
        },
        {
          key: 'reimbursements',
          to: `${base}/transactions/reimbursements`,
          label: 'Reimbursements',
          icon: <IconReimbursements size={16} />,
          active: location.pathname.startsWith(`${base}/transactions/reimbursements`),
        },
        {
          key: 'receipts',
          to: `${base}/transactions/receipts`,
          label: 'Receipts',
          icon: <IconReceipt size={16} />,
          active: location.pathname.startsWith(`${base}/transactions/receipts`),
        },
      ];
    }
    if (location.pathname.startsWith(`${base}/documents`)) {
      const sp = new URLSearchParams(location.search);
      const docTab = sp.get('tab') || 'receivable';
      return [
        {
          key: 'receivable',
          to: `${base}/documents`,
          label: 'Invoices',
          icon: <IconInvoice size={16} />,
          active: docTab !== 'payable',
        },
        {
          key: 'payable',
          to: `${base}/documents?tab=payable`,
          label: 'Bills',
          icon: <IconBill size={16} />,
          active: docTab === 'payable',
        },
      ];
    }
    if (location.pathname.startsWith(`${base}/contacts`)) {
      return [
        {
          key: 'customers',
          to: `${base}/contacts/customers`,
          label: 'Customers',
          icon: <IconCustomer size={16} />,
          active: location.pathname.startsWith(`${base}/contacts/customers`),
        },
        {
          key: 'vendors',
          to: `${base}/contacts/vendors`,
          label: 'Vendors',
          icon: <IconVendor size={16} />,
          active: location.pathname.startsWith(`${base}/contacts/vendors`),
        },
        {
          key: 'people',
          to: `${base}/contacts/people`,
          label: 'People',
          icon: <IconPerson size={16} />,
          active: location.pathname.startsWith(`${base}/contacts/people`),
        },
      ];
    }
    if (location.pathname.startsWith(`${base}/accounting`)) {
      return [
        {
          key: 'accounts',
          to: `${base}/accounting/accounts`,
          label: 'Chart of accounts',
          icon: <IconAccounts size={16} />,
          active: location.pathname.startsWith(`${base}/accounting/accounts`),
        },
        {
          key: 'schedules',
          to: `${base}/accounting/schedules`,
          label: 'Schedules',
          icon: <IconSchedule size={16} />,
          active: location.pathname.startsWith(`${base}/accounting/schedules`),
        },
        {
          key: 'close',
          to: `${base}/accounting/close`,
          label: 'Reconcile & close',
          icon: <IconReconcile size={16} />,
          active: location.pathname.startsWith(`${base}/accounting/close`),
        },
        {
          key: 'audit',
          to: `${base}/accounting/audit`,
          label: 'Audit log',
          icon: <IconAudit size={16} />,
          active: location.pathname.startsWith(`${base}/accounting/audit`),
        },
      ];
    }
    return null;
  }, [location.pathname, location.search, base, counts?.unmatched, counts?.pendingProposals]);

  const switchEntity = (slug: string) => {
    setSwitcherOpen(false);
    const suffix = location.pathname.replace(/^\/e\/[^/]+/, '') || '/home';
    navigate(`/e/${encodeURIComponent(slug)}${suffix}`);
  };

  const chainFailed = Boolean(verifyState.report && !verifyState.report.healthy);
  const chainVerified = Boolean(verifyState.report?.healthy);
  const unknownEntity = entities.length > 0 && !currentEntity;
  const pageTitle = unknownEntity ? 'Company not found' : pageTitleForPath(location.pathname);

  const actorName = localOwnerMode
    ? 'Local owner'
    : actor?.display_name || actor?.label || actor?.id || 'Signed in';

  const actorAccessLine = useMemo(() => {
    if (!actor || localOwnerMode) return '';
    return accessSummary({
      role: actor.role,
      pack: actor.pack,
      entityScope: actor.entity_scope,
      entities,
      includeExpiry: false,
    });
  }, [actor, localOwnerMode, entities]);

  const canSignOut = !localOwnerMode && actor?.auth_method !== 'proxy';

  const themeOptions: Array<{ value: ThemePref; label: string }> = [
    { value: 'system', label: 'System' },
    { value: 'light', label: 'Light' },
    { value: 'dark', label: 'Dark' },
  ];

  return (
    <div className="app-shell">
      {/* Desktop 240px Rail (§4) */}
      <aside className="rail" aria-label="Primary navigation">
        <div className="rail-switcher-wrap" ref={switcherRef}>
          <button
            type="button"
            className="rail-switcher-btn"
            aria-expanded={switcherOpen}
            aria-haspopup="menu"
            onClick={() => setSwitcherOpen((o) => !o)}
          >
            <BrandMark size={24} style={{ flexShrink: 0 }} />
            <span className="rail-switcher-name truncate">
              {currentEntity?.legal_name ?? entityParam}
            </span>
            <IconChevron size={15} className="muted" style={{ flexShrink: 0 }} />
          </button>

          {switcherOpen && (
            <div className="popover popover-switcher" role="menu" aria-label="Switch company">
              <div className="t-meta" style={{ padding: '4px 10px 6px' }}>
                Companies
              </div>
              {entityTree.map(({ entity: ent, isChild }) => (
                <button
                  key={ent.id}
                  type="button"
                  role="menuitem"
                  className={`popover-item ${isChild ? 'popover-item-child' : ''}`}
                  onClick={() => switchEntity(ent.slug)}
                >
                  <span style={{ minWidth: 0, display: 'flex', flexDirection: 'column' }}>
                    <span className="truncate" style={{ fontWeight: 500 }}>
                      {ent.legal_name}
                    </span>
                    <span className="t-meta muted truncate">
                      {formatTaxForm(ent.tax_form)} &middot; {ent.default_basis}
                    </span>
                  </span>
                  {ent.slug === entityParam && (
                    <IconCheck size={15} className="text-accent" style={{ flexShrink: 0 }} />
                  )}
                </button>
              ))}
              <div className="popover-divider" />
              <button
                type="button"
                role="menuitem"
                className="popover-item"
                onClick={() => {
                  setSwitcherOpen(false);
                  navigate(`${base}/settings/companies`);
                }}
              >
                <span>Manage companies</span>
                <span className="t-meta muted">&rarr;</span>
              </button>
            </div>
          )}
        </div>

        <nav className="rail-nav">
          {!unknownEntity &&
            primaryNav.map((item) => {
              const active = location.pathname.startsWith(item.matchPrefix);
              return (
                <Link
                  key={item.key}
                  to={item.to}
                  className={`rail-item ${active ? 'rail-item-active' : ''}`}
                  aria-current={active ? 'page' : undefined}
                >
                  {item.icon}
                  <span className="rail-item-label truncate">{item.label}</span>
                  {item.badge && <span className="rail-badge num">{item.badge}</span>}
                </Link>
              );
            })}
        </nav>

        <div className="rail-footer">
          {!unknownEntity && (
            <>
              <Link
                to={`${base}/settings`}
                className={`rail-item ${location.pathname.startsWith(`${base}/settings`) ? 'rail-item-active' : ''}`}
                aria-current={location.pathname.startsWith(`${base}/settings`) ? 'page' : undefined}
              >
                <IconSettings size={18} />
                <span className="rail-item-label">Settings</span>
              </Link>

              <Link
                to={`${base}/accounting/audit`}
                className={`rail-chain ${chainFailed ? 'rail-chain-fail' : ''}`}
                title="Inspect SHA-256 audit hash chain"
              >
                {chainFailed ? (
                  <>
                    <IconTie size={14} tied={false} />
                    <span>Audit check failed</span>
                  </>
                ) : chainVerified ? (
                  <>
                    <IconTie size={14} tied className="text-positive" />
                    <span>Books verified</span>
                  </>
                ) : (
                  <span>Checking books…</span>
                )}
              </Link>
            </>
          )}

          <div className="rail-actor-row" ref={actorRef}>
            <span className="truncate">{actorName}</span>
            <button
              type="button"
              className="rail-actor-btn"
              aria-label="Account and theme menu"
              aria-expanded={actorMenuOpen}
              onClick={() => setActorMenuOpen((o) => !o)}
            >
              <IconMore size={16} />
            </button>

            {actorMenuOpen && (
              <div className="popover popover-actor" role="menu">
                {!localOwnerMode && actor && (
                  <>
                    <div style={{ padding: '6px 10px 8px', display: 'flex', flexDirection: 'column', gap: '2px' }}>
                      <span className="truncate" style={{ fontWeight: 500, color: 'var(--ink)' }}>
                        {actor.display_name || actor.label || actor.id}
                      </span>
                      {actor.email && (
                        <span className="t-meta muted truncate">{actor.email}</span>
                      )}
                      {actorAccessLine && (
                        <span className="t-meta muted" style={{ whiteSpace: 'normal', marginTop: '2px' }}>
                          {actorAccessLine}
                        </span>
                      )}
                    </div>
                    <div className="popover-divider" />
                  </>
                )}
                <div className="t-meta" style={{ padding: '4px 10px 4px' }}>
                  Theme
                </div>
                {themeOptions.map((opt) => (
                  <button
                    key={opt.value}
                    type="button"
                    role="menuitemradio"
                    aria-checked={theme === opt.value}
                    className="popover-item"
                    onClick={() => {
                      setTheme(opt.value);
                      setActorMenuOpen(false);
                    }}
                  >
                    <span>{opt.label}</span>
                    {theme === opt.value && <IconCheck size={15} className="text-accent" />}
                  </button>
                ))}
                {canSignOut && (
                  <>
                    <div className="popover-divider" />
                    <button
                      type="button"
                      role="menuitem"
                      className="popover-item"
                      onClick={() => {
                        setActorMenuOpen(false);
                        void signOut();
                      }}
                    >
                      Sign out
                    </button>
                  </>
                )}
              </div>
            )}
          </div>
        </div>
      </aside>

      {/* Mobile 52px Top Bar */}
      <header className="mobile-topbar">
        <button
          type="button"
          className="btn btn-ghost"
          style={{ padding: '0 8px', maxWidth: '78%' }}
          onClick={() => setMobileMoreOpen(true)}
        >
          <BrandMark size={22} />
          <span className="truncate" style={{ fontWeight: 600, color: 'var(--ink)' }}>
            {currentEntity?.legal_name ?? entityParam}
          </span>
          <IconChevron size={15} />
        </button>
        <button
          type="button"
          className="icon-btn"
          aria-label="Search or jump"
          onClick={() => setPaletteOpen(true)}
        >
          <IconSearch size={16} />
        </button>
      </header>

      {/* Main Workspace Column */}
      <div className="main-col">
        {/* Desktop 64px Header — inner aligns cleanly to unified 1360px content axis */}
        <header className="main-header">
          <div className="main-header-inner">
            <div className="main-header-left">
              <h1 className="t-page truncate">{pageTitle}</h1>
              {!unknownEntity && headerSubtitle && (
                <span className="t-meta muted truncate">{headerSubtitle}</span>
              )}
            </div>
            <div className="main-header-right">
              <button
                type="button"
                className="header-search-btn"
                onClick={() => setPaletteOpen(true)}
              >
                <IconSearch size={15} />
                <span>Search or jump</span>
                <span className="header-search-kbd">⌘K</span>
              </button>
              {!unknownEntity && headerAction}
            </div>
          </div>
        </header>

        <main className="main-scroll" ref={scrollRef}>
          {/* Mobile Page Head scrolls away naturally while page tabs stick to top (Worth fixing #6) */}
          <div className="mobile-page-head">
            <div style={{ minWidth: 0 }}>
              <h1 className="t-page truncate">{pageTitle}</h1>
              {!unknownEntity && headerSubtitle && (
                <div className="t-meta muted truncate">{headerSubtitle}</div>
              )}
            </div>
            {!unknownEntity && headerAction && <div style={{ flexShrink: 0 }}>{headerAction}</div>}
          </div>

          {!unknownEntity && pageTabs && (
            <nav className="page-tabs-bar" aria-label={`${pageTitle} sections`}>
              <div className="page-tabs-inner">
                {pageTabs.map((t) => (
                  <Link
                    key={t.key}
                    ref={t.active ? activeTabRef : undefined}
                    to={t.to}
                    className={`page-tab-link ${t.active ? 'page-tab-link-active' : ''}`}
                    aria-current={t.active ? 'page' : undefined}
                  >
                    {t.icon}
                    <span>{t.label}</span>
                    {t.count !== undefined && t.count !== null && t.count > 0 && (
                      <span className="seg-count num">{formatCount(t.count)}</span>
                    )}
                  </Link>
                ))}
              </div>
            </nav>
          )}

          {unknownEntity ? (
            <div className="wrap-home">
              <section className="card card-pad" style={{ maxWidth: '520px' }} aria-label="Company not found">
                <h2 className="t-card" style={{ marginBottom: '6px' }}>
                  We couldn&rsquo;t find &ldquo;{entityParam}&rdquo;
                </h2>
                <p className="muted" style={{ margin: '0 0 18px' }}>
                  Choose one of your companies below to continue.
                </p>
                <div className="home-list home-list-bleed">
                  {entityTree.map(({ entity: ent }) => (
                    <button
                      key={ent.id}
                      type="button"
                      className="home-list-row"
                      style={{ width: '100%', borderLeft: 0, borderRight: 0, borderBottom: 0, background: 'transparent', cursor: 'pointer', textAlign: 'left' }}
                      onClick={() => navigate(`/e/${encodeURIComponent(ent.slug)}/home`)}
                    >
                      <span style={{ display: 'flex', flexDirection: 'column', minWidth: 0 }}>
                        <span className="truncate">{ent.legal_name}</span>
                        <span className="t-meta muted">
                          {formatTaxForm(ent.tax_form)} &middot; {ent.default_basis}
                        </span>
                      </span>
                      <span className="t-meta text-accent">Open &rarr;</span>
                    </button>
                  ))}
                </div>
              </section>
            </div>
          ) : (
            <Outlet />
          )}
        </main>
      </div>

      {/* Mobile 60px Bottom Nav */}
      <nav className="mobile-bottombar" aria-label="Mobile navigation">
        <Link
          to={`${base}/home`}
          className={`mobile-nav-item ${location.pathname.startsWith(`${base}/home`) ? 'mobile-nav-item-active' : ''}`}
        >
          <IconHome size={18} />
          <span>Home</span>
        </Link>
        <Link
          to={`${base}/inbox/bank`}
          className={`mobile-nav-item ${location.pathname.startsWith(`${base}/inbox`) ? 'mobile-nav-item-active' : ''}`}
        >
          <IconInbox size={18} />
          <span>Inbox</span>
          {inboxBadge && <span className="mobile-nav-badge num">{inboxBadge}</span>}
        </Link>
        <Link
          to={`${base}/transactions/activity`}
          className={`mobile-nav-item ${location.pathname.startsWith(`${base}/transactions`) ? 'mobile-nav-item-active' : ''}`}
        >
          <IconTransactions size={18} />
          <span>Transactions</span>
        </Link>
        <Link
          to={`${base}/documents`}
          className={`mobile-nav-item ${location.pathname.startsWith(`${base}/documents`) ? 'mobile-nav-item-active' : ''}`}
        >
          <IconDocuments size={18} />
          <span>Invoices</span>
        </Link>
        <button
          type="button"
          className={`mobile-nav-item ${
            location.pathname.startsWith(`${base}/contacts`) ||
            location.pathname.startsWith(`${base}/reports`) ||
            location.pathname.startsWith(`${base}/accounting`) ||
            location.pathname.startsWith(`${base}/settings`)
              ? 'mobile-nav-item-active'
              : ''
          }`}
          onClick={() => setMobileMoreOpen(true)}
        >
          <IconMore size={18} />
          <span>More</span>
        </button>
      </nav>

      {/* Mobile More Sheet */}
      <BottomSheet
        open={mobileMoreOpen}
        onClose={() => setMobileMoreOpen(false)}
        ariaLabel="More pages and company switcher"
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: '20px' }}>
          <div>
            <div className="t-meta" style={{ marginBottom: '6px' }}>
              More
            </div>
            <div style={{ display: 'flex', flexDirection: 'column', gap: '2px' }}>
              {[
                {
                  to: `${base}/contacts/customers`,
                  label: 'Contacts',
                  icon: <IconContacts size={18} />,
                },
                { to: `${base}/reports`, label: 'Reports', icon: <IconReports size={18} /> },
                {
                  to: `${base}/accounting/accounts`,
                  label: 'Accounting',
                  icon: <IconAccounting size={18} />,
                },
                {
                  to: `${base}/settings`,
                  label: 'Settings',
                  icon: <IconSettings size={18} />,
                },
              ].map((item) => (
                <Link
                  key={item.to}
                  to={item.to}
                  className="rail-item"
                  onClick={() => setMobileMoreOpen(false)}
                >
                  {item.icon}
                  <span>{item.label}</span>
                </Link>
              ))}
            </div>
          </div>

          <div>
            <div className="t-meta" style={{ marginBottom: '6px' }}>
              Companies
            </div>
            <div style={{ display: 'flex', flexDirection: 'column', gap: '2px' }}>
              {entityTree.map(({ entity: ent }) => (
                <button
                  key={ent.id}
                  type="button"
                  className={`popover-item ${ent.slug === entityParam ? 'rail-item-active' : ''}`}
                  onClick={() => switchEntity(ent.slug)}
                >
                  <span style={{ minWidth: 0, display: 'flex', flexDirection: 'column' }}>
                    <span className="truncate" style={{ fontWeight: 500 }}>
                      {ent.legal_name}
                    </span>
                    <span className="t-meta muted">
                      {formatTaxForm(ent.tax_form)} &middot; {ent.default_basis}
                    </span>
                  </span>
                  {ent.slug === entityParam && <IconCheck size={15} className="text-accent" />}
                </button>
              ))}
            </div>
          </div>

          <div>
            <div className="t-meta" style={{ marginBottom: '6px' }}>
              Integrity
            </div>
            <Link
              to={`${base}/accounting/audit`}
              className={`rail-chain ${chainFailed ? 'rail-chain-fail' : ''}`}
              onClick={() => setMobileMoreOpen(false)}
            >
              {chainFailed ? (
                <>
                  <IconTie size={14} tied={false} />
                  <span>Audit check failed</span>
                </>
              ) : chainVerified ? (
                <>
                  <IconTie size={14} tied className="text-positive" />
                  <span>Books verified</span>
                </>
              ) : (
                <span>Checking books…</span>
              )}
            </Link>
          </div>

          <div>
            <div className="t-meta" style={{ marginBottom: '6px' }}>
              Theme
            </div>
            <div className="seg seg-pill" style={{ width: '100%' }}>
              {themeOptions.map((opt) => (
                <button
                  key={opt.value}
                  type="button"
                  style={{ flex: 1, justifyContent: 'center' }}
                  className={`seg-btn ${theme === opt.value ? 'seg-btn-active' : ''}`}
                  onClick={() => setTheme(opt.value)}
                >
                  {opt.label}
                </button>
              ))}
            </div>
          </div>

          {!localOwnerMode && actor && (
            <div>
              <div className="t-meta" style={{ marginBottom: '4px' }}>
                Signed in
              </div>
              <div style={{ fontWeight: 500 }}>{actor.display_name || actor.label || actor.id}</div>
              {actor.email && <div className="t-meta muted">{actor.email}</div>}
              {actorAccessLine && <div className="t-meta muted">{actorAccessLine}</div>}
            </div>
          )}

          {canSignOut && (
            <div>
              <div className="popover-divider" />
              <button
                type="button"
                className="rail-item"
                style={{ width: '100%', background: 'transparent' }}
                onClick={() => {
                  setMobileMoreOpen(false);
                  void signOut();
                }}
              >
                <span>Sign out</span>
              </button>
            </div>
          )}
        </div>
      </BottomSheet>

      <CommandPalette entitySlug={entityParam} />
    </div>
  );
}
