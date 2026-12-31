import { BrowserRouter, Navigate, Route, Routes, useLocation, useParams } from 'react-router-dom';
import { BrandMark } from './components/Icons';
import { Shell } from './components/Shell';
import { AppProvider, getLastEntitySlug, useApp } from './lib/appContext';
import { AccountsPage } from './pages/AccountsPage';
import { ClosePage } from './pages/ClosePage';
import { ContactsPage } from './pages/ContactsPage';
import { DocumentsPage } from './pages/DocumentsPage';
import { GeneralLedgerPage } from './pages/GeneralLedgerPage';
import { JournalPage } from './pages/JournalPage';
import { OverviewPage } from './pages/OverviewPage';
import { ProposalsPage } from './pages/ProposalsPage';
import { QueuePage } from './pages/QueuePage';
import { ReceiptsPage } from './pages/ReceiptsPage';
import { ReimbursementsPage } from './pages/ReimbursementsPage';
import { ReportsPage } from './pages/ReportsPage';
import { SchedulesPage } from './pages/SchedulesPage';
import { SettingsPage } from './pages/SettingsPage';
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

function RedirectToLastEntity({ targetView }: { targetView: string }) {
  const { entities, localOwnerMode, signOut } = useApp();
  const location = useLocation();
  const last = getLastEntitySlug();
  const chosen =
    (last && entities.find((e) => e.slug === last)?.slug) ?? entities[0]?.slug ?? null;

  if (!chosen) {
    return (
      <main className="signin-stage">
        <div className="signin-card">
          <div className="signin-brand">
            <BrandMark size={28} />
            <h1 className="t-page">No companies yet</h1>
          </div>
          <p className="muted" style={{ margin: 0 }}>
            Create your first company with <code className="mono">books entity create</code> or{' '}
            <code className="mono">books setup</code>.
          </p>
          {!localOwnerMode && (
            <button type="button" className="btn btn-ghost" onClick={signOut}>
              <span className="text-danger">Sign out</span>
            </button>
          )}
        </div>
      </main>
    );
  }
  return (
    <Navigate
      to={`/e/${encodeURIComponent(chosen)}/${targetView}${location.search}`}
      replace
    />
  );
}

function RequireAuth({ children }: { children: React.ReactNode }) {
  const { booting, actor } = useApp();
  const location = useLocation();

  if (booting) return <BootFrame />;
  if (!actor) {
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
        <Route path="settings" element={<Navigate to="sources" replace />} />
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
