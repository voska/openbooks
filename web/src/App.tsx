import { useState, type FormEvent } from 'react';
import {
  BrowserRouter,
  Navigate,
  Route,
  Routes,
  useLocation,
  useNavigate,
  useParams,
} from 'react-router-dom';
import { BrandMark } from './components/Icons';
import { Shell } from './components/Shell';
import { ApiError, api } from './lib/api';
import { AppProvider, getLastEntitySlug, useApp } from './lib/appContext';
import settingsOptions from './lib/settingsOptions.json';
import { AccountsPage } from './pages/AccountsPage';
import { ClosePage } from './pages/ClosePage';
import { ContactsPage } from './pages/ContactsPage';
import { DocumentsPage } from './pages/DocumentsPage';
import { GeneralLedgerPage } from './pages/GeneralLedgerPage';
import { InvitePage } from './pages/InvitePage';
import { JournalPage } from './pages/JournalPage';
import { OverviewPage } from './pages/OverviewPage';
import { ProposalsPage } from './pages/ProposalsPage';
import { QueuePage } from './pages/QueuePage';
import { ReceiptsPage } from './pages/ReceiptsPage';
import { ReimbursementsPage } from './pages/ReimbursementsPage';
import { ReportsPage } from './pages/ReportsPage';
import { SchedulesPage } from './pages/SchedulesPage';
import { SettingsPage } from './pages/SettingsPage';
import { SetupPage } from './pages/SetupPage';
import { SignInPage } from './pages/SignInPage';

function BootFrame() {
  return (
    <div className="app-shell" aria-busy="true" aria-label="Loading OpenBooks">
      <aside className="rail" aria-hidden="true">
        <div style={{ display: 'flex', alignItems: 'center', height: '48px', padding: '0 8px', gap: '10px' }}>
          <BrandMark size={24} />
          <span style={{ fontWeight: 600 }}>OpenBooks</span>
        </div>
      </aside>
      <div className="main-col">
        <header className="main-header" />
        <main className="main-scroll" />
      </div>
    </div>
  );
}

/** Redirect legacy entity-relative route while preserving query parameters. */
function EntityRedirect({ to }: { to: string }) {
  const { entity = '' } = useParams<{ entity: string }>();
  const location = useLocation();
  return <Navigate to={`/e/${encodeURIComponent(entity)}/${to}${location.search}`} replace />;
}

/** Redirect legacy /close route: ?tab=audit goes to /accounting/audit, else /accounting/close keeping query. */
function CloseLegacyRedirect() {
  const { entity = '' } = useParams<{ entity: string }>();
  const location = useLocation();
  const sp = new URLSearchParams(location.search);
  if (sp.get('tab') === 'audit') {
    sp.delete('tab');
    const qs = sp.toString();
    return (
      <Navigate
        to={`/e/${encodeURIComponent(entity)}/accounting/audit${qs ? `?${qs}` : ''}`}
        replace
      />
    );
  }
  return <Navigate to={`/e/${encodeURIComponent(entity)}/accounting/close${location.search}`} replace />;
}

function SettingsIndexRedirect() {
  const { can } = useApp();
  return <Navigate to={can('token:manage') ? 'people' : 'sources'} replace />;
}

function slugifyCompany(name: string): string {
  return name
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 48);
}

function NoCompaniesScreen() {
  const { actor, localOwnerMode, can, refreshEntities, signOut } = useApp();
  const navigate = useNavigate();
  const canCreate = can('entity:write');
  const canSignOut = !localOwnerMode && actor?.auth_method !== 'proxy';

  const [legalName, setLegalName] = useState('');
  const [slug, setSlug] = useState('');
  const [slugTouched, setSlugTouched] = useState(false);
  const [entityType, setEntityType] = useState('smllc');
  const [taxForm, setTaxForm] = useState('schedule_c');
  const [basis, setBasis] = useState<'cash' | 'accrual'>('cash');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    const cleanSlug = slug.trim().toLowerCase();
    const cleanName = legalName.trim();
    if (!cleanName || !cleanSlug) {
      setError('Enter a legal name and short URL slug.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const created = await api.createEntity({
        slug: cleanSlug,
        legal_name: cleanName,
        entity_type: entityType,
        tax_form: taxForm,
        default_basis: basis,
        seed_default_chart: true,
      });
      await refreshEntities();
      navigate(`/e/${encodeURIComponent(created.slug)}/home`, { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        setError(
          err.code === 'already_exists'
            ? 'That slug is already in use. Choose a different one.'
            : err.detail,
        );
      } else {
        setError("Can't reach OpenBooks. Check your connection and try again.");
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <main className="signin-stage">
      <div className="signin-card">
        <div className="signin-brand">
          <BrandMark size={28} />
          <div>
            <h1 className="t-page">{canCreate ? 'Add your first company' : 'No companies yet'}</h1>
            {canCreate && (
              <div className="t-meta muted">Set up the company you want to track in OpenBooks.</div>
            )}
          </div>
        </div>

        {canCreate ? (
          <form onSubmit={(e) => void handleCreate(e)} className="signin-form">
            {error && (
              <div className="notice notice-danger" role="alert">
                {error}
              </div>
            )}
            <div className="field">
              <label htmlFor="obk-first-ent-name" className="field-label">
                Legal name
              </label>
              <input
                id="obk-first-ent-name"
                className="input"
                required
                placeholder="Northwind Advisory, LLC"
                value={legalName}
                onChange={(e) => {
                  setLegalName(e.target.value);
                  if (!slugTouched) setSlug(slugifyCompany(e.target.value));
                }}
              />
            </div>
            <div className="field">
              <label htmlFor="obk-first-ent-slug" className="field-label">
                Short name for web addresses
              </label>
              <input
                id="obk-first-ent-slug"
                className="input mono"
                required
                placeholder="northwind"
                value={slug}
                onChange={(e) => {
                  setSlugTouched(true);
                  setSlug(e.target.value);
                }}
              />
            </div>
            <div className="drawer-form-grid-2">
              <div className="field">
                <label htmlFor="obk-first-ent-type" className="field-label">
                  Entity type
                </label>
                <select
                  id="obk-first-ent-type"
                  className="select"
                  value={entityType}
                  onChange={(e) => setEntityType(e.target.value)}
                >
                  {settingsOptions.entityTypes.map((o) => (
                    <option key={o.value} value={o.value}>
                      {o.label}
                    </option>
                  ))}
                </select>
              </div>
              <div className="field">
                <label htmlFor="obk-first-ent-tax" className="field-label">
                  Tax form
                </label>
                <select
                  id="obk-first-ent-tax"
                  className="select"
                  value={taxForm}
                  onChange={(e) => setTaxForm(e.target.value)}
                >
                  {settingsOptions.taxForms.map((o) => (
                    <option key={o.value} value={o.value}>
                      {o.label}
                    </option>
                  ))}
                </select>
              </div>
            </div>
            <div className="field">
              <label htmlFor="obk-first-ent-basis" className="field-label">
                Default basis
              </label>
              <select
                id="obk-first-ent-basis"
                className="select"
                value={basis}
                onChange={(e) => setBasis(e.target.value as 'cash' | 'accrual')}
              >
                <option value="cash">Cash</option>
                <option value="accrual">Accrual</option>
              </select>
            </div>
            <button type="submit" className="btn btn-primary btn-full" disabled={busy}>
              {busy ? 'Creating company…' : 'Create company'}
            </button>
          </form>
        ) : (
          <div className="signin-form">
            <p className="muted" style={{ margin: 0 }}>
              No companies have been shared with you yet. Ask the person who invited you.
            </p>
          </div>
        )}

        {canSignOut && (
          <div className="signin-alt">
            <button type="button" className="btn btn-ghost" onClick={() => void signOut()}>
              Sign out
            </button>
          </div>
        )}
      </div>
    </main>
  );
}

function RedirectToLastEntity({ targetView }: { targetView: string }) {
  const { entities } = useApp();
  const location = useLocation();
  const last = getLastEntitySlug();
  const chosen =
    (last && entities.find((e) => e.slug === last)?.slug) ?? entities[0]?.slug ?? null;

  if (!chosen) {
    return <NoCompaniesScreen />;
  }
  return (
    <Navigate
      to={`/e/${encodeURIComponent(chosen)}/${targetView}${location.search}`}
      replace
    />
  );
}

function RequireAuth({ children }: { children: React.ReactNode }) {
  const { booting, actor, authConfig } = useApp();
  const location = useLocation();

  if (booting) return <BootFrame />;
  if (!actor) {
    if (authConfig?.setup_required) {
      return <Navigate to="/setup" replace />;
    }
    return <Navigate to="/sign-in" replace state={{ from: location.pathname + location.search }} />;
  }
  return <>{children}</>;
}

/** Key OverviewPage by entity slug so switching companies never flashes the prior company's numbers. */
function KeyedOverviewPage() {
  const { entity = '' } = useParams<{ entity: string }>();
  return <OverviewPage key={entity} />;
}

function AppRoutes() {
  const { actor, booting } = useApp();

  return (
    <Routes>
      <Route path="/setup" element={booting ? <BootFrame /> : <SetupPage />} />
      <Route path="/invite/:token" element={<InvitePage />} />
      <Route
        path="/sign-in"
        element={
          booting ? (
            <BootFrame />
          ) : actor ? (
            <RedirectToLastEntity targetView="home" />
          ) : (
            <SignInPage />
          )
        }
      />

      <Route
        path="/e/:entity"
        element={
          <RequireAuth>
            <Shell />
          </RequireAuth>
        }
      >
        <Route index element={<Navigate to="home" replace />} />
        <Route path="home" element={<KeyedOverviewPage />} />

        {/* Inbox: Bank review + Agent proposals */}
        <Route path="inbox" element={<Navigate to="bank" replace />} />
        <Route path="inbox/bank" element={<QueuePage />} />
        <Route path="inbox/proposals" element={<ProposalsPage />} />

        {/* Transactions: All activity + Journal entries + Reimbursements + Receipts */}
        <Route path="transactions" element={<Navigate to="activity" replace />} />
        <Route path="transactions/activity" element={<GeneralLedgerPage />} />
        <Route path="transactions/entries" element={<JournalPage />} />
        <Route path="transactions/reimbursements" element={<ReimbursementsPage />} />
        <Route path="transactions/receipts" element={<ReceiptsPage />} />

        {/* Invoices & Bills */}
        <Route path="documents" element={<DocumentsPage />} />

        {/* Contacts: Customers + Vendors + People */}
        <Route path="contacts" element={<Navigate to="customers" replace />} />
        <Route path="contacts/customers" element={<ContactsPage mode="customers" />} />
        <Route path="contacts/vendors" element={<ContactsPage mode="vendors" />} />
        <Route path="contacts/people" element={<ContactsPage mode="people" />} />

        {/* Reports */}
        <Route path="reports" element={<ReportsPage />} />

        {/* Accounting: Chart of accounts + Schedules + Reconcile & close + Audit log */}
        <Route path="accounting" element={<Navigate to="accounts" replace />} />
        <Route path="accounting/accounts" element={<AccountsPage />} />
        <Route path="accounting/schedules" element={<SchedulesPage />} />
        <Route path="accounting/close" element={<ClosePage mode="close" />} />
        <Route path="accounting/audit" element={<ClosePage mode="audit" />} />

        {/* Settings */}
        <Route path="settings" element={<SettingsIndexRedirect />} />
        <Route path="settings/:section" element={<SettingsPage />} />

        {/* Legacy v3 & convenience routes redirected cleanly with query preserved */}
        <Route path="overview" element={<EntityRedirect to="home" />} />
        <Route path="queue" element={<EntityRedirect to="inbox/bank" />} />
        <Route path="proposals" element={<EntityRedirect to="inbox/proposals" />} />
        <Route path="gl" element={<EntityRedirect to="transactions/activity" />} />
        <Route path="journal" element={<EntityRedirect to="transactions/entries" />} />
        <Route path="reimbursements" element={<EntityRedirect to="transactions/reimbursements" />} />
        <Route path="receipts" element={<EntityRedirect to="transactions/receipts" />} />
        <Route path="customers" element={<EntityRedirect to="contacts/customers" />} />
        <Route path="vendors" element={<EntityRedirect to="contacts/vendors" />} />
        <Route path="accounts" element={<EntityRedirect to="accounting/accounts" />} />
        <Route path="schedules" element={<EntityRedirect to="accounting/schedules" />} />
        <Route path="dimensions" element={<EntityRedirect to="settings/dimensions" />} />
        <Route path="close" element={<CloseLegacyRedirect />} />
      </Route>

      <Route
        path="/"
        element={
          <RequireAuth>
            <RedirectToLastEntity targetView="home" />
          </RequireAuth>
        }
      />
      <Route
        path="*"
        element={
          <RequireAuth>
            <RedirectToLastEntity targetView="home" />
          </RequireAuth>
        }
      />
    </Routes>
  );
}

export function App() {
  return (
    <AppProvider>
      <BrowserRouter>
        <AppRoutes />
      </BrowserRouter>
    </AppProvider>
  );
}
