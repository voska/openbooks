import { useCallback, useEffect, useMemo, useState, type FormEvent, type ReactNode } from 'react';
import { NavLink, Navigate, useNavigate, useParams } from 'react-router-dom';
import { AccountPicker } from '../components/AccountPicker';
import { CompanyScopePicker } from '../components/CompanyScopePicker';
import { CopyButton } from '../components/CopyButton';
import { Drawer } from '../components/Drawer';
import {
  IconBank,
  IconCompany,
  IconContacts,
  IconDimensions,
  IconKey,
  IconPlus,
  IconRules,
  IconSync,
} from '../components/Icons';
import { buildEntityTree } from '../components/Shell';
import { formatCompanyScope } from '../lib/access';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import { addOneDayISO, formatDateCompact, formatTaxForm, formatTimeHHMM, todayISO } from '../lib/dates';
import settingsOptions from '../lib/settingsOptions.json';
import type {
  Account,
  CategorizationRule,
  Dimension,
  IssuedToken,
  Source,
  TokenRecord,
} from '../lib/types';
import { PeopleAccessSection } from './PeopleAccessSection';

type SettingsSection = 'people' | 'sources' | 'rules' | 'dimensions' | 'companies' | 'tokens';

interface DrawerFormProps {
  id: string;
  /** Rejections are shown inside this form, so the drawer stays open with its values. */
  onSubmit: () => Promise<void>;
  errorFallback: string;
  /** Shown when the server answers `already_exists`; its own text is a raw database error. */
  duplicateError?: string;
  /** Current field values; changing any of them clears the error. */
  values: string[];
  children: ReactNode;
}

/** Drawer unmounts its children on close, which also drops the error. */
function DrawerForm({ id, onSubmit, errorFallback, duplicateError, values, children }: DrawerFormProps) {
  const [error, setError] = useState<string | null>(null);
  const valuesKey = JSON.stringify(values);

  useEffect(() => setError(null), [valuesKey]);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    try {
      await onSubmit();
    } catch (err) {
      if (!(err instanceof ApiError)) setError(errorFallback);
      else setError((err.code === 'already_exists' && duplicateError) || err.detail);
    }
  };

  return (
    <form
      id={id}
      onSubmit={(e) => void handleSubmit(e)}
      style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}
    >
      {error && (
        <div className="notice notice-danger" role="alert">
          {error}
        </div>
      )}
      {children}
    </form>
  );
}

export function tokenExpiry(day: string, label = 'expiry date'): string | undefined {
  if (!day) return undefined;

  // A date-time without an offset uses the browser zone, including DST changes.
  const midnight = Date.parse(`${addOneDayISO(day)}T00:00:00`);
  if (day.length !== 10 || !Number.isFinite(midnight)) {
    throw new ApiError(400, `Check the year in the ${label}.`);
  }
  if (day < todayISO()) {
    throw new ApiError(400, `Choose today or a later date, or leave the ${label} blank.`);
  }
  // The server accepts the cutoff itself and compares at nanosecond precision.
  return new Date(midnight - 1).toISOString().replace('.999Z', '.999999999Z');
}

export function tokenState(token: Pick<TokenRecord, 'revoked_at' | 'expires_at'>) {
  if (token.revoked_at) return 'Revoked';
  if (token.expires_at && Date.now() > Date.parse(token.expires_at)) return 'Expired';
  return 'Active';
}

function TokenStatus({ token }: { token: TokenRecord }) {
  const state = tokenState(token);
  return <span className={`tag ${state === 'Active' ? 'tag-positive' : 'tag-danger'}`}>{state}</span>;
}

export function SettingsPage() {
  const { entity: entitySlug = '', section: rawSection = 'sources' } = useParams<{
    entity: string;
    section?: string;
  }>();
  const navigate = useNavigate();
  const { entities, refreshEntities, can, localOwnerMode } = useApp();
  const canManageAccess = can('token:manage');

  const section: SettingsSection =
    rawSection === 'people' ||
    rawSection === 'rules' ||
    rawSection === 'dimensions' ||
    rawSection === 'companies' ||
    rawSection === 'tokens'
      ? rawSection
      : 'sources';

  const [invitingPerson, setInvitingPerson] = useState(false);
  const [inviteBannerOpen, setInviteBannerOpen] = useState(false);

  const [sources, setSources] = useState<Source[]>([]);
  const [rules, setRules] = useState<CategorizationRule[]>([]);
  const [dimensions, setDimensions] = useState<Dimension[]>([]);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [tokens, setTokens] = useState<TokenRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [syncingId, setSyncingId] = useState<string | null>(null);

  // 480px Drawers
  const [addingSource, setAddingSource] = useState(false);
  const [srcName, setSrcName] = useState('');
  const [srcAdapter, setSrcAdapter] = useState('ofxcsv');
  const [srcAccount, setSrcAccount] = useState('1000');

  const [addingRule, setAddingRule] = useState(false);
  const [ruleName, setRuleName] = useState('');
  const [rulePattern, setRulePattern] = useState('');
  const [ruleDir, setRuleDir] = useState<'any' | 'inflow' | 'outflow'>('outflow');
  const [ruleAccount, setRuleAccount] = useState('');

  const [addingEntity, setAddingEntity] = useState(false);
  const [entSlug, setEntSlug] = useState('');
  const [entName, setEntName] = useState('');
  const [entType, setEntType] = useState('smllc');
  const [entTaxForm, setEntTaxForm] = useState('schedule_c');
  const [entBasis, setEntBasis] = useState<'cash' | 'accrual'>('cash');

  const [addingToken, setAddingToken] = useState(false);
  const [tokExpiry, setTokExpiry] = useState('');
  const [tokLabel, setTokLabel] = useState('');
  const [tokRole, setTokRole] = useState(settingsOptions.defaultToken.role);
  const [tokPack, setTokPack] = useState(settingsOptions.defaultToken.pack);
  const [tokScopeMode, setTokScopeMode] = useState<'all' | 'selected'>('all');
  const [tokScopeSlugs, setTokScopeSlugs] = useState<string[]>(() =>
    entitySlug ? [entitySlug] : [],
  );
  const [packs, setPacks] = useState([settingsOptions.defaultToken.pack]);
  const [newlyIssued, setNewlyIssued] = useState<IssuedToken | null>(null);

  const [addingDim, setAddingDim] = useState(false);
  const [dimSlug, setDimSlug] = useState('');
  const [dimName, setDimName] = useState('');
  const [openAddValSlug, setOpenAddValSlug] = useState<string | null>(null);
  const [valNameBySlug, setValNameBySlug] = useState<Record<string, string>>({});

  const settingsHeaderCTA = useMemo(() => {
    if (section === 'people' && canManageAccess && !localOwnerMode) {
      return (
        <button
          type="button"
          className={`btn ${inviteBannerOpen ? '' : 'btn-primary'}`}
          onClick={() => setInvitingPerson(true)}
        >
          <IconPlus size={15} />
          <span>Invite person</span>
        </button>
      );
    }
    if (section === 'sources' && can('source:manage')) {
      return (
        <button type="button" className="btn btn-primary" onClick={() => setAddingSource(true)}>
          <IconPlus size={15} />
          <span>Add source</span>
        </button>
      );
    }
    if (section === 'rules' && (can('source:manage') || can('entry:post'))) {
      return (
        <button type="button" className="btn btn-primary" onClick={() => setAddingRule(true)}>
          <IconPlus size={15} />
          <span>New rule</span>
        </button>
      );
    }
    if (section === 'dimensions' && can('dimension:write')) {
      return (
        <button type="button" className="btn btn-primary" onClick={() => setAddingDim(true)}>
          <IconPlus size={15} />
          <span>New dimension</span>
        </button>
      );
    }
    if (section === 'companies' && can('entity:write')) {
      return (
        <button type="button" className="btn btn-primary" onClick={() => setAddingEntity(true)}>
          <IconPlus size={15} />
          <span>Add company</span>
        </button>
      );
    }
    if (section === 'tokens' && canManageAccess) {
      return (
        <button type="button" className="btn btn-primary" onClick={() => setAddingToken(true)}>
          <IconPlus size={15} />
          <span>Issue key</span>
        </button>
      );
    }
    return null;
  }, [section, can, canManageAccess, localOwnerMode, inviteBannerOpen]);
  usePageHeader(settingsHeaderCTA, '', { hideDefaultCTA: true });

  const load = useCallback(async () => {
    if (!entitySlug || section === 'people') {
      setLoading(false);
      return;
    }
    if (section === 'tokens' && !canManageAccess) {
      setLoading(false);
      return;
    }
    setLoading(true);
    setError(null);
    try {
      if (section === 'sources') {
        const [srcs, accts] = await Promise.all([
          api.listSources(entitySlug),
          api.listAccounts(entitySlug, false),
        ]);
        setSources(srcs);
        setAccounts(accts);
      } else if (section === 'rules') {
        const [rls, accts] = await Promise.all([
          api.listRules(entitySlug),
          api.listAccounts(entitySlug, false),
        ]);
        setRules(rls);
        setAccounts(accts);
      } else if (section === 'dimensions') {
        const dims = await api.listDimensions(entitySlug);
        setDimensions(dims);
      } else if (section === 'companies') {
        await refreshEntities();
      } else if (section === 'tokens') {
        const [toks, registeredPacks] = await Promise.all([api.listTokens(), api.listPacks()]);
        setTokens(toks);
        setPacks(registeredPacks);
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Failed to load settings');
    } finally {
      setLoading(false);
    }
  }, [entitySlug, section, refreshEntities]);

  useEffect(() => {
    void load();
  }, [load]);

  const handleSync = async (src: Source) => {
    setSyncingId(src.id);
    setError(null);
    setNotice(null);
    try {
      const sum = await api.syncSource(entitySlug, src.id);
      setNotice(`Synced ${src.name}: ${sum.staged_new} new, ${sum.duplicates_skipped} skipped.`);
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : `Sync failed for ${src.name}`);
    } finally {
      setSyncingId(null);
    }
  };

  const handleCreateSource = async () => {
    if (!srcName.trim() || !srcAccount) return;
    await api.createSource(entitySlug, {
      name: srcName.trim(),
      adapter: srcAdapter,
      ledger_account_code: srcAccount,
    });
    setAddingSource(false);
    setSrcName('');
    await load();
  };

  const handleCreateRule = async () => {
    if (!ruleName.trim() || !rulePattern.trim() || !ruleAccount) return;
    await api.createRule(entitySlug, {
      name: ruleName.trim(),
      match_counterparty: rulePattern.trim(),
      direction: ruleDir,
      target_account_code: ruleAccount,
    });
    setAddingRule(false);
    setRuleName('');
    setRulePattern('');
    setRuleAccount('');
    await load();
  };

  const handleCreateEntity = async () => {
    if (!entSlug.trim() || !entName.trim()) return;
    const created = await api.createEntity({
      slug: entSlug.trim().toLowerCase(),
      legal_name: entName.trim(),
      entity_type: entType,
      tax_form: entTaxForm,
      default_basis: entBasis,
      seed_default_chart: true,
    });
    setAddingEntity(false);
    setEntSlug('');
    setEntName('');
    // The company exists by now, so a failed refresh belongs to the page, not the form.
    await refreshEntities().then(() => navigate(`/e/${encodeURIComponent(created.slug)}/home`), load);
  };

  /** Reopening always starts from the default, never from an earlier `owner` or `all` choice. */
  const closeTokenDrawer = () => {
    setAddingToken(false);
    setTokExpiry('');
    setTokRole(settingsOptions.defaultToken.role);
    setTokPack(settingsOptions.defaultToken.pack);
    setTokScopeMode('all');
    setTokScopeSlugs(entitySlug ? [entitySlug] : []);
  };

  const handleIssueToken = async () => {
    if (!tokLabel.trim()) return;
    const isOwnerRole = tokRole === 'owner';
    if (!isOwnerRole && tokScopeMode === 'selected' && tokScopeSlugs.length === 0) {
      throw new ApiError(400, 'Choose at least one company.');
    }
    const issued = await api.createToken({
      label: tokLabel.trim(),
      role: tokRole,
      pack: tokPack,
      entity_scope_mode: isOwnerRole ? 'all' : tokScopeMode,
      entity_scope: isOwnerRole || tokScopeMode === 'all' ? [] : tokScopeSlugs,
      expires_at: tokenExpiry(tokExpiry),
    });
    setNewlyIssued(issued);
    closeTokenDrawer();
    setTokLabel('');
    await load();
  };

  const handleRevokeToken = async (id: string) => {
    setError(null);
    try {
      await api.revokeToken(id);
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not revoke token');
    }
  };

  const handleCreateDimension = async () => {
    if (!dimSlug.trim() || !dimName.trim()) return;
    await api.createDimension(entitySlug, {
      slug: dimSlug.trim().toLowerCase(),
      name: dimName.trim(),
    });
    setAddingDim(false);
    setDimSlug('');
    setDimName('');
    setNotice(`Created dimension "${dimName.trim()}".`);
    await load();
  };

  const handleAddDimensionValue = async (e: FormEvent, slug: string) => {
    e.preventDefault();
    const rawName = (valNameBySlug[slug] ?? '').trim();
    const generatedCode = rawName
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-+|-+$/g, '')
      .slice(0, 40);
    if (!rawName || !generatedCode) return;
    setError(null);
    try {
      await api.createDimensionValue(entitySlug, slug, {
        code: generatedCode,
        name: rawName,
      });
      setValNameBySlug((prev) => ({ ...prev, [slug]: '' }));
      setOpenAddValSlug(null);
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not add dimension value');
    }
  };

  const entityTree = useMemo(() => buildEntityTree(entities), [entities]);
  const base = `/e/${encodeURIComponent(entitySlug)}/settings`;

  if (!canManageAccess && (section === 'people' || section === 'tokens')) {
    return <Navigate to={`${base}/sources`} replace />;
  }

  const navItems: Array<{ key: SettingsSection; label: string; icon: ReactNode }> = [
    ...(canManageAccess
      ? [{ key: 'people' as const, label: 'People & access', icon: <IconContacts size={16} /> }]
      : []),
    { key: 'sources', label: 'Bank sources', icon: <IconBank size={16} /> },
    { key: 'rules', label: 'Rules', icon: <IconRules size={16} /> },
    { key: 'dimensions', label: 'Dimensions', icon: <IconDimensions size={16} /> },
    { key: 'companies', label: 'Companies', icon: <IconCompany size={16} /> },
    ...(canManageAccess
      ? [{ key: 'tokens' as const, label: 'API keys', icon: <IconKey size={16} /> }]
      : []),
  ];

  return (
    <div className="wrap-home">
      <div className="settings-layout">
        <nav className="settings-subnav" aria-label="Settings sections">
          {navItems.map((s) => (
            <NavLink
              key={s.key}
              to={`${base}/${s.key}`}
              className={({ isActive }) => `rail-item ${isActive ? 'rail-item-active' : ''}`}
            >
              {s.icon}
              <span>{s.label}</span>
            </NavLink>
          ))}
        </nav>

        <div className="settings-content">
          {section === 'people' && canManageAccess && (
            <PeopleAccessSection
              entitySlug={entitySlug}
              inviteOpen={invitingPerson}
              onOpenInvite={() => setInvitingPerson(true)}
              onCloseInvite={() => setInvitingPerson(false)}
              onBannerChange={setInviteBannerOpen}
              parseExpiry={(day) => tokenExpiry(day, 'access end date')}
            />
          )}

          {section !== 'people' && error && (
            <div className="notice notice-danger" style={{ marginBottom: '16px' }} role="alert">
              <span>{error}</span>
              <button type="button" className="btn btn-sm" onClick={() => void load()}>
                Retry
              </button>
            </div>
          )}
          {section !== 'people' && notice && (
            <div className="notice notice-positive" style={{ marginBottom: '16px' }}>
              <span>{notice}</span>
              <button type="button" className="btn-link t-meta" onClick={() => setNotice(null)}>
                Dismiss
              </button>
            </div>
          )}

          {/* 1. Sources */}
          {section === 'sources' && (
            <section aria-label="Bank and feed sources">
              <div style={{ marginBottom: '14px' }}>
                <h2 className="t-card">Bank sources</h2>
                <div className="t-meta muted">
                  Connected bank, card, and statement feeds. For Plaid or SimpleFIN, run{' '}
                  <code className="mono">books source connect</code>.
                </div>
              </div>

              <div className="card">
                <div className="table-scroll">
                  <table className="lt">
                    <thead>
                      <tr>
                        <th style={{ position: 'static' }}>Name</th>
                        <th style={{ position: 'static', width: '112px' }}>Adapter</th>
                        <th style={{ position: 'static', width: '100px' }}>Account</th>
                        <th style={{ position: 'static', width: '96px' }}>Status</th>
                        <th style={{ position: 'static', width: '140px' }}>Last sync</th>
                        <th style={{ position: 'static', width: '96px' }} />
                      </tr>
                    </thead>
                    <tbody>
                      {loading ? (
                        <tr><td colSpan={6}><span className="skel" style={{ width: '100%' }} /></td></tr>
                      ) : sources.length === 0 ? (
                        <tr><td colSpan={6} className="muted" style={{ padding: '24px 16px' }}>No bank sources configured yet.</td></tr>
                      ) : (
                        sources.map((s) => (
                          <tr key={s.id}>
                            <td style={{ fontWeight: 500 }}>{s.name}</td>
                            <td className="mono muted">{s.adapter}</td>
                            <td className="mono muted">{s.ledger_account_code}</td>
                            <td>
                              <span className={`tag ${s.status === 'active' ? 'tag-positive' : 'tag-warning'}`}>
                                {s.status.charAt(0).toUpperCase() + s.status.slice(1)}
                              </span>
                            </td>
                            <td className="t-meta muted date">
                              {s.last_synced_at
                                ? `${formatDateCompact(s.last_synced_at)} ${formatTimeHHMM(s.last_synced_at)}`
                                : 'Never'}
                            </td>
                            <td style={{ textAlign: 'right' }}>
                              {can('source:sync') && s.adapter !== 'ofxcsv' && (
                                <button
                                  type="button"
                                  className="btn btn-sm"
                                  disabled={syncingId === s.id}
                                  onClick={() => void handleSync(s)}
                                >
                                  <IconSync size={13} />
                                  <span>{syncingId === s.id ? 'Syncing…' : 'Sync'}</span>
                                </button>
                              )}
                            </td>
                          </tr>
                        ))
                      )}
                    </tbody>
                  </table>
                </div>
              </div>
            </section>
          )}

          {/* 2. Rules */}
          {section === 'rules' && (
            <section aria-label="Categorization rules">
              <div style={{ marginBottom: '14px' }}>
                <h2 className="t-card">Categorization rules</h2>
                <div className="t-meta muted">Applied automatically when transactions arrive in Bank review.</div>
              </div>

              <div className="card">
                <div className="table-scroll">
                  <table className="lt">
                    <thead>
                      <tr>
                        <th style={{ position: 'static', width: '76px' }}>Priority</th>
                        <th style={{ position: 'static' }}>Name</th>
                        <th style={{ position: 'static' }}>Match</th>
                        <th style={{ position: 'static', width: '96px' }}>Direction</th>
                        <th style={{ position: 'static', width: '100px' }}>Category</th>
                        <th style={{ position: 'static', width: '84px' }}>Active</th>
                      </tr>
                    </thead>
                    <tbody>
                      {loading ? (
                        <tr><td colSpan={6}><span className="skel" style={{ width: '100%' }} /></td></tr>
                      ) : rules.length === 0 ? (
                        <tr><td colSpan={6} className="muted" style={{ padding: '24px 16px' }}>No categorization rules yet.</td></tr>
                      ) : (
                        rules.map((r) => (
                          <tr key={r.id}>
                            <td className="mono muted">{r.priority}</td>
                            <td style={{ fontWeight: 500 }}>{r.name}</td>
                            <td className="mono muted">{r.match_counterparty || r.match_memo || '–'}</td>
                            <td className="t-meta muted">
                              {r.direction.charAt(0).toUpperCase() + r.direction.slice(1)}
                            </td>
                            <td className="mono">{r.target_account_code}</td>
                            <td className="t-meta">{r.is_active ? 'Yes' : 'No'}</td>
                          </tr>
                        ))
                      )}
                    </tbody>
                  </table>
                </div>
              </div>
            </section>
          )}

          {/* 2b. Dimensions */}
          {section === 'dimensions' && (
            <section aria-label="Analytical dimensions">
              <div style={{ marginBottom: '14px' }}>
                <h2 className="t-card">Dimensions</h2>
                <div className="t-meta muted">
                  Analytical tags (classes, departments, projects) for slicing journal entries and reports.
                </div>
              </div>

              {loading ? (
                <div className="card card-pad">
                  <span className="skel" style={{ width: '100%', height: '48px' }} />
                </div>
              ) : dimensions.length === 0 ? (
                <div className="card card-pad">
                  <div className="muted" style={{ marginBottom: can('dimension:write') ? '12px' : 0 }}>
                    No dimensions defined yet. Create axes like department, class, or project.
                  </div>
                  {can('dimension:write') && (
                    <button type="button" className="btn btn-sm" onClick={() => setAddingDim(true)}>
                      <IconPlus size={14} />
                      <span>New dimension</span>
                    </button>
                  )}
                </div>
              ) : (
                <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
                  {dimensions.map((dim) => {
                    const draftName = valNameBySlug[dim.slug] ?? '';
                    const isAddingVal = openAddValSlug === dim.slug;
                    return (
                      <div key={dim.id} className="card card-pad">
                        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: '12px', marginBottom: '12px' }}>
                          <div>
                            <h3 className="t-card">{dim.name}</h3>
                            <span className="t-meta muted">
                              {(dim.values?.length ?? 0)} {(dim.values?.length ?? 0) === 1 ? 'value' : 'values'}
                            </span>
                          </div>
                          {can('dimension:write') && !isAddingVal && (
                            <button
                              type="button"
                              className="btn btn-sm"
                              onClick={() => setOpenAddValSlug(dim.slug)}
                            >
                              <IconPlus size={14} />
                              <span>Add value</span>
                            </button>
                          )}
                        </div>

                        <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
                          {dim.values && dim.values.length > 0 ? (
                            dim.values.map((v) => (
                              <span key={v.id} className="tag" title={v.code}>
                                {v.name}
                              </span>
                            ))
                          ) : (
                            <span className="t-meta muted">No values yet.</span>
                          )}
                        </div>

                        {can('dimension:write') && isAddingVal && (
                          <form
                            onSubmit={(e) => void handleAddDimensionValue(e, dim.slug)}
                            style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', alignItems: 'center', marginTop: '14px', paddingTop: '12px', borderTop: '1px solid var(--border)' }}
                          >
                            <input
                              className="input"
                              placeholder={`New ${dim.name.toLowerCase()} value…`}
                              style={{ flex: '1 1 200px' }}
                              autoFocus
                              value={draftName}
                              onChange={(e) =>
                                setValNameBySlug((prev) => ({
                                  ...prev,
                                  [dim.slug]: e.target.value,
                                }))
                              }
                            />
                            <button type="submit" className="btn btn-primary btn-sm" disabled={!draftName.trim()}>
                              Save
                            </button>
                            <button
                              type="button"
                              className="btn btn-sm"
                              onClick={() => setOpenAddValSlug(null)}
                            >
                              Cancel
                            </button>
                          </form>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </section>
          )}

          {/* 3. Companies */}
          {section === 'companies' && (
            <section aria-label="Companies">
              <div style={{ marginBottom: '14px' }}>
                <h2 className="t-card">Companies</h2>
                <div className="t-meta muted">Multi-entity hierarchy and accounting defaults.</div>
              </div>

              <div className="card">
                <div className="table-scroll">
                  <table className="lt">
                    <thead>
                      <tr>
                        <th style={{ position: 'static' }}>Legal name</th>
                        <th style={{ position: 'static', width: '140px' }}>Slug</th>
                        <th style={{ position: 'static', width: '132px' }}>Tax form</th>
                        <th style={{ position: 'static', width: '92px' }}>Basis</th>
                        <th style={{ position: 'static', width: '92px' }}>Currency</th>
                      </tr>
                    </thead>
                    <tbody>
                      {entityTree.map(({ entity: ent, isChild }) => (
                        <tr key={ent.id}>
                          <td style={{ paddingLeft: isChild ? '32px' : '16px', fontWeight: 500 }}>
                            {isChild && <span className="whisper" style={{ marginRight: '6px' }}>↳</span>}
                            {ent.legal_name}
                          </td>
                          <td className="mono muted">{ent.slug}</td>
                          <td className="t-meta muted">{formatTaxForm(ent.tax_form)}</td>
                          <td className="t-meta muted">{ent.default_basis}</td>
                          <td className="mono muted">{ent.functional_currency}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            </section>
          )}

          {/* 4. API keys */}
          {section === 'tokens' && (
            <section aria-label="API keys">
              <div style={{ marginBottom: '14px' }}>
                <h2 className="t-card">API keys</h2>
                <div className="t-meta muted">
                  For scripts, the CLI and AI agents. To give a person access, use People &amp; access.
                </div>
              </div>

              {newlyIssued && (
                <div className="notice notice-positive" style={{ marginBottom: '16px', flexDirection: 'column', alignItems: 'stretch' }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                    <strong>Copy this bearer token now — it will never be shown again.</strong>
                    <button type="button" className="btn-link t-meta" onClick={() => setNewlyIssued(null)}>
                      Dismiss
                    </button>
                  </div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '8px', marginTop: '6px' }}>
                    <code className="mono" style={{ wordBreak: 'break-all' }}>{newlyIssued.token}</code>
                    <CopyButton value={newlyIssued.token} label="Copy token" />
                  </div>
                </div>
              )}

              <div className="card">
                <div className="table-scroll">
                  <table className="lt">
                    <thead>
                      <tr>
                        <th style={{ position: 'static' }}>Label</th>
                        <th style={{ position: 'static', width: '96px' }}>State</th>
                        <th style={{ position: 'static' }}>Expires</th>
                        <th style={{ position: 'static', width: '148px' }}>Prefix</th>
                        <th style={{ position: 'static', width: '132px' }}>Role</th>
                        <th style={{ position: 'static', width: '132px' }}>Pack</th>
                        <th style={{ position: 'static', width: '84px' }} />
                      </tr>
                    </thead>
                    <tbody>
                      {loading ? (
                        <tr><td colSpan={7}><span className="skel" style={{ width: '100%' }} /></td></tr>
                      ) : tokens.length === 0 ? (
                        <tr><td colSpan={7} className="muted" style={{ padding: '24px 16px' }}>No API keys issued yet.</td></tr>
                      ) : (
                        tokens.map((t) => (
                          <tr key={t.id}>
                            <td>
                              <div style={{ fontWeight: 500 }}>{t.label}</div>
                              {t.entity_scope && t.entity_scope.length > 0 && (
                                <div className="t-meta muted">
                                  {formatCompanyScope(t.role, t.entity_scope, entities)}
                                </div>
                              )}
                            </td>
                            <td><TokenStatus token={t} /></td>
                            <td style={{ whiteSpace: 'nowrap' }}>
                              {t.expires_at
                                ? new Date(t.expires_at).toLocaleDateString('en-US', { dateStyle: 'medium' })
                                : 'Never'}
                            </td>
                            <td className="mono muted">{t.prefix}…</td>
                            <td className="mono muted">{t.role}</td>
                            <td className="mono muted">{t.pack}</td>
                            <td style={{ textAlign: 'right' }}>
                              {!t.revoked_at && can('token:manage') && (
                                <button
                                  type="button"
                                  className="btn-link t-meta text-danger"
                                  onClick={() => void handleRevokeToken(t.id)}
                                >
                                  Revoke
                                </button>
                              )}
                            </td>
                          </tr>
                        ))
                      )}
                    </tbody>
                  </table>
                </div>
              </div>
            </section>
          )}
        </div>
      </div>

      {/* Drawers (480px) */}
      <Drawer
        open={addingSource}
        onClose={() => setAddingSource(false)}
        title="Add bank source"
        icon={<IconBank size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setAddingSource(false)}>Cancel</button>
            <button type="submit" form="obk-src-form" className="btn btn-primary">Add source</button>
          </>
        }
      >
        <DrawerForm id="obk-src-form" onSubmit={handleCreateSource} errorFallback="Could not add source" duplicateError="That name is already in use. Choose a different one." values={[srcName, srcAdapter, srcAccount]}>
          <div className="field">
            <label className="field-label">Name</label>
            <input className="input" required placeholder="mercury-checking" value={srcName} onChange={(e) => setSrcName(e.target.value)} />
          </div>
          <div className="field">
            <label className="field-label">Adapter</label>
            <select className="select" value={srcAdapter} onChange={(e) => setSrcAdapter(e.target.value)}>
              <option value="ofxcsv">OFX / CSV</option>
              <option value="mercury">Mercury</option>
              <option value="stripe">Stripe</option>
              <option value="brex">Brex</option>
              <option value="airwallex">Airwallex</option>
            </select>
          </div>
          <div className="field">
            <label className="field-label">Ledger account</label>
            <AccountPicker accounts={accounts} value={srcAccount} onChange={setSrcAccount} />
          </div>
        </DrawerForm>
      </Drawer>

      <Drawer
        open={addingRule}
        onClose={() => setAddingRule(false)}
        title="New categorization rule"
        icon={<IconRules size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setAddingRule(false)}>Cancel</button>
            <button type="submit" form="obk-rule-form" className="btn btn-primary">Save rule</button>
          </>
        }
      >
        <DrawerForm id="obk-rule-form" onSubmit={handleCreateRule} errorFallback="Could not create rule" values={[ruleName, rulePattern, ruleDir, ruleAccount]}>
          <div className="field">
            <label className="field-label">Rule name</label>
            <input className="input" required placeholder="AWS hosting" value={ruleName} onChange={(e) => setRuleName(e.target.value)} />
          </div>
          <div className="field">
            <label className="field-label">Match counterparty</label>
            <input className="input" required placeholder="Amazon Web Services" value={rulePattern} onChange={(e) => setRulePattern(e.target.value)} />
          </div>
          <div className="field">
            <label className="field-label">Direction</label>
            <select className="select" value={ruleDir} onChange={(e) => setRuleDir(e.target.value as 'any' | 'inflow' | 'outflow')}>
              <option value="any">Any</option>
              <option value="outflow">Outflow</option>
              <option value="inflow">Inflow</option>
            </select>
          </div>
          <div className="field">
            <label className="field-label">Category</label>
            <AccountPicker accounts={accounts} value={ruleAccount} onChange={setRuleAccount} />
          </div>
        </DrawerForm>
      </Drawer>

      <Drawer
        open={addingEntity}
        onClose={() => setAddingEntity(false)}
        title="Add company"
        icon={<IconCompany size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setAddingEntity(false)}>Cancel</button>
            <button type="submit" form="obk-ent-form" className="btn btn-primary">Create company</button>
          </>
        }
      >
        <DrawerForm id="obk-ent-form" onSubmit={handleCreateEntity} errorFallback="Could not create company" duplicateError="That slug is already in use. Choose a different one." values={[entSlug, entName, entType, entTaxForm, entBasis]}>
          <div className="field">
            <label className="field-label">Legal name</label>
            <input className="input" required placeholder="Northwind Advisory, LLC" value={entName} onChange={(e) => setEntName(e.target.value)} />
          </div>
          <div className="field">
            <label className="field-label">Slug</label>
            <input className="input mono" required placeholder="northwind" value={entSlug} onChange={(e) => setEntSlug(e.target.value)} />
          </div>
          <div className="drawer-form-grid-2">
            <div className="field">
              <label className="field-label">Entity type</label>
              <select className="select" value={entType} onChange={(e) => setEntType(e.target.value)}>
                {settingsOptions.entityTypes.map((o) => (
                  <option key={o.value} value={o.value}>{o.label}</option>
                ))}
              </select>
            </div>
            <div className="field">
              <label className="field-label">Tax form</label>
              <select className="select" value={entTaxForm} onChange={(e) => setEntTaxForm(e.target.value)}>
                {settingsOptions.taxForms.map((o) => (
                  <option key={o.value} value={o.value}>{o.label}</option>
                ))}
              </select>
            </div>
          </div>
          <div className="field">
            <label className="field-label">Default basis</label>
            <select className="select" value={entBasis} onChange={(e) => setEntBasis(e.target.value as 'cash' | 'accrual')}>
              <option value="cash">Cash</option>
              <option value="accrual">Accrual</option>
            </select>
          </div>
        </DrawerForm>
      </Drawer>

      <Drawer
        open={addingToken}
        onClose={closeTokenDrawer}
        title="Issue API key"
        icon={<IconKey size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={closeTokenDrawer}>Cancel</button>
            <button
              type="submit"
              form="obk-tok-form"
              className="btn btn-primary"
              disabled={tokRole !== 'owner' && tokScopeMode === 'selected' && tokScopeSlugs.length === 0}
            >
              Issue key
            </button>
          </>
        }
      >
        <DrawerForm
          id="obk-tok-form"
          onSubmit={handleIssueToken}
          errorFallback="Could not issue key"
          values={[tokLabel, tokRole, tokPack, tokExpiry, tokScopeMode, tokScopeSlugs.join(',')]}
        >
          <div className="field">
            <label className="field-label">Label</label>
            <input className="input" required placeholder="claude-bookkeeper" value={tokLabel} onChange={(e) => setTokLabel(e.target.value)} />
          </div>
          <div className="field">
            <label className="field-label">Role</label>
            <select className="select" value={tokRole} onChange={(e) => setTokRole(e.target.value)}>
              {settingsOptions.tokenRoles.map((role) => (
                <option key={role} value={role}>{role}</option>
              ))}
            </select>
          </div>
          <div className="field">
            <label className="field-label">Permission pack</label>
            <select className="select" value={tokPack} onChange={(e) => setTokPack(e.target.value)}>
              {packs.map((pack) => (
                <option key={pack} value={pack}>{pack}</option>
              ))}
            </select>
          </div>
          <CompanyScopePicker
            entities={entities}
            mode={tokScopeMode}
            selectedSlugs={tokScopeSlugs}
            onChange={(mode, slugs) => {
              setTokScopeMode(mode);
              setTokScopeSlugs(slugs);
            }}
            lockedAll={tokRole === 'owner'}
            lockedHint="Owner keys have access to all companies."
            showSlugs
            idPrefix="issue-token"
          />
          <div className="field">
            <label htmlFor="obk-tok-expiry" className="field-label">Expiry date (optional)</label>
            <input
              id="obk-tok-expiry"
              type="date"
              className="input date"
              value={tokExpiry}
              onChange={(e) => setTokExpiry(e.target.value)}
              aria-describedby="obk-tok-expiry-help"
            />
            <span id="obk-tok-expiry-help" className="t-meta muted">
              The key works through the end of this day in your time zone. Leave blank for a key that never expires.
            </span>
          </div>
        </DrawerForm>
      </Drawer>

      <Drawer
        open={addingDim}
        onClose={() => setAddingDim(false)}
        title="New dimension"
        subtitle="Add an analytical axis such as department, project, or class"
        icon={<IconDimensions size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setAddingDim(false)}>Cancel</button>
            <button type="submit" form="obk-dim-form" className="btn btn-primary">Create dimension</button>
          </>
        }
      >
        <DrawerForm id="obk-dim-form" onSubmit={handleCreateDimension} errorFallback="Could not create dimension" duplicateError="That slug is already in use. Choose a different one." values={[dimSlug, dimName]}>
          <div className="field">
            <label className="field-label">Name</label>
            <input
              className="input"
              required
              placeholder="Department"
              value={dimName}
              onChange={(e) => {
                setDimName(e.target.value);
                if (!dimSlug) {
                  setDimSlug(
                    e.target.value
                      .toLowerCase()
                      .trim()
                      .replace(/[^a-z0-9]+/g, '-'),
                  );
                }
              }}
            />
          </div>
          <div className="field">
            <label className="field-label">Slug</label>
            <input
              className="input mono"
              required
              placeholder="department"
              value={dimSlug}
              onChange={(e) => setDimSlug(e.target.value)}
            />
          </div>
        </DrawerForm>
      </Drawer>
    </div>
  );
}
