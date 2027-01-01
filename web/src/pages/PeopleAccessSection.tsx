import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import { CompanyScopePicker } from '../components/CompanyScopePicker';
import { Drawer } from '../components/Drawer';
import { IconCheck, IconContacts, IconCopy, IconPlus } from '../components/Icons';
import {
  ACCESS_PRESETS,
  PEOPLE_ROLES,
  accessParts,
  accessSummary,
  authSourceLabel,
  expiryInputDate,
  formatAccessDate,
  formatShortDay,
  matchAccessPreset,
  userDisplayStatus,
} from '../lib/access';
import { ApiError, api } from '../lib/api';
import { useApp } from '../lib/appContext';
import type { IssuedInvite, User, WhoAmI } from '../lib/types';

export interface PeopleAccessSectionProps {
  entitySlug: string;
  inviteOpen: boolean;
  onCloseInvite: () => void;
  onOpenInvite: () => void;
  onBannerChange?: (open: boolean) => void;
  parseExpiry: (day: string) => string | undefined;
}

function statusTagClass(tone: 'positive' | 'accent' | 'warning' | 'neutral'): string {
  switch (tone) {
    case 'positive':
      return 'tag tag-positive';
    case 'accent':
      return 'tag tag-accent';
    case 'warning':
      return 'tag tag-warning';
    default:
      return 'tag';
  }
}

function isLastActiveOwner(target: User, allUsers: User[]): boolean {
  if (target.role !== 'owner' || target.status !== 'active') return false;
  const activeOwners = allUsers.filter((u) => u.role === 'owner' && u.status === 'active');
  return activeOwners.length <= 1;
}

export function PeopleAccessSection({
  entitySlug,
  inviteOpen,
  onCloseInvite,
  onOpenInvite,
  onBannerChange,
  parseExpiry,
}: PeopleAccessSectionProps) {
  const { authConfig, localOwnerMode, entities } = useApp();

  const [users, setUsers] = useState<User[]>([]);
  const [packs, setPacks] = useState<string[]>(['all', 'tax-preparation', 'reporting-only']);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  // One-time copyable link banner shown after inviting or issuing a new/reset link
  const [issuedInvite, setIssuedInvite] = useState<{
    invite: IssuedInvite;
    isReset: boolean;
  } | null>(null);
  const [linkCopied, setLinkCopied] = useState(false);
  const copyBtnRef = useRef<HTMLButtonElement | null>(null);
  const copyTimerRef = useRef<number | null>(null);

  // Invite drawer form state
  const [invEmail, setInvEmail] = useState('');
  const [invPresetKey, setInvPresetKey] = useState<string | null>(null);
  const [invCustomOpen, setInvCustomOpen] = useState(false);
  const [invRole, setInvRole] = useState<WhoAmI['role'] | ''>('');
  const [invPack, setInvPack] = useState<string>('all');
  const [invScopeMode, setInvScopeMode] = useState<'all' | 'selected'>('selected');
  const [invScopeSlugs, setInvScopeSlugs] = useState<string[]>(() =>
    entitySlug ? [entitySlug] : [],
  );
  const [invExpiry, setInvExpiry] = useState('');
  const [invError, setInvError] = useState<string | null>(null);
  const [invBusy, setInvBusy] = useState(false);

  // Edit person drawer state
  const [editingUser, setEditingUser] = useState<User | null>(null);
  const [editPresetKey, setEditPresetKey] = useState<string | null>(null);
  const [editCustomOpen, setEditCustomOpen] = useState(false);
  const [editRole, setEditRole] = useState<WhoAmI['role']>('read_only');
  const [editPack, setEditPack] = useState<string>('all');
  const [editScopeMode, setEditScopeMode] = useState<'all' | 'selected'>('all');
  const [editScopeSlugs, setEditScopeSlugs] = useState<string[]>([]);
  const [editExpiry, setEditExpiry] = useState('');
  const [editError, setEditError] = useState<string | null>(null);
  const [editBusy, setEditBusy] = useState(false);
  const [confirmDisable, setConfirmDisable] = useState(false);
  const confirmDisableRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (confirmDisable) {
      window.requestAnimationFrame(() =>
        confirmDisableRef.current?.scrollIntoView({ block: 'nearest' }),
      );
    }
  }, [confirmDisable]);

  const load = useCallback(async () => {
    if (localOwnerMode) {
      setLoading(false);
      return;
    }
    setLoading(true);
    setError(null);
    try {
      const [list, registeredPacks] = await Promise.all([api.listUsers(), api.listPacks()]);
      setUsers(list);
      if (registeredPacks.length > 0) setPacks(registeredPacks);
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Failed to load people');
    } finally {
      setLoading(false);
    }
  }, [localOwnerMode]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    };
  }, []);

  // Auto-focus Copy link button whenever a new invite link banner appears
  useEffect(() => {
    onBannerChange?.(Boolean(issuedInvite));
    if (issuedInvite) {
      setLinkCopied(false);
      window.setTimeout(() => copyBtnRef.current?.focus(), 20);
    }
  }, [issuedInvite, onBannerChange]);

  useEffect(() => () => onBannerChange?.(false), [onBannerChange]);

  // Reset Invite drawer cleanly each time it opens (nothing preselected for Access; current company checked)
  useEffect(() => {
    if (inviteOpen) {
      setInvEmail('');
      setInvPresetKey(null);
      setInvCustomOpen(false);
      setInvRole('');
      setInvPack('all');
      setInvScopeMode('selected');
      setInvScopeSlugs(entitySlug ? [entitySlug] : entities.slice(0, 1).map((e) => e.slug));
      setInvExpiry('');
      setInvError(null);
      setInvBusy(false);
    }
  }, [inviteOpen, entitySlug, entities]);

  const openEditDrawer = (u: User) => {
    setEditingUser(u);
    const matched = matchAccessPreset(u.role, u.pack);
    setEditPresetKey(matched?.key ?? null);
    setEditCustomOpen(!matched);
    setEditRole(u.role);
    setEditPack(u.pack || 'all');
    const hasScoped = u.role !== 'owner' && Boolean(u.entity_scope && u.entity_scope.length > 0);
    setEditScopeMode(hasScoped ? 'selected' : 'all');
    setEditScopeSlugs(
      hasScoped ? [...(u.entity_scope ?? [])] : entitySlug ? [entitySlug] : [],
    );
    setEditExpiry(expiryInputDate(u.expires_at));
    setEditError(null);
    setEditBusy(false);
    setConfirmDisable(false);
  };

  const closeEditDrawer = () => {
    setEditingUser(null);
    setConfirmDisable(false);
    setEditError(null);
  };

  const handleCopyInviteLink = async (url: string) => {
    try {
      await navigator.clipboard.writeText(url);
      setLinkCopied(true);
    } catch {
      const ta = document.createElement('textarea');
      ta.value = url;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      try {
        document.execCommand('copy');
        setLinkCopied(true);
      } finally {
        ta.remove();
      }
    }
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    copyTimerRef.current = window.setTimeout(() => setLinkCopied(false), 1800);
  };

  const invIsOwner = invRole === 'owner';
  const invCanSubmit = Boolean(
    invEmail.trim() &&
      invRole &&
      (invIsOwner || invScopeMode === 'all' || invScopeSlugs.length > 0) &&
      !invBusy,
  );

  const invPreviewSummary = useMemo(() => {
    if (!invRole) return '';
    return accessSummary({
      role: invRole,
      pack: invPack,
      entityScope: invIsOwner || invScopeMode === 'all' ? [] : invScopeSlugs,
      expiresAt: !invIsOwner && invExpiry ? `${invExpiry}T12:00:00Z` : undefined,
      entities,
    });
  }, [invRole, invPack, invIsOwner, invScopeMode, invScopeSlugs, invExpiry, entities]);

  const handleInviteSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!invEmail.trim()) {
      setInvError('Enter an email address.');
      return;
    }
    if (!invRole) {
      setInvError('Choose an access level.');
      return;
    }
    if (!invIsOwner && invScopeMode === 'selected' && invScopeSlugs.length === 0) {
      setInvError('Choose at least one company.');
      return;
    }

    let expiresISO: string | undefined;
    try {
      expiresISO = invIsOwner ? undefined : parseExpiry(invExpiry);
    } catch (err) {
      setInvError(err instanceof ApiError ? err.detail : 'Check the access end date.');
      return;
    }

    setInvBusy(true);
    setInvError(null);
    try {
      const issued = await api.inviteUser({
        email: invEmail.trim(),
        role: invRole,
        pack: invPack,
        entity_scope_mode: invIsOwner ? 'all' : invScopeMode,
        entity_scope: invIsOwner || invScopeMode === 'all' ? [] : invScopeSlugs,
        expires_at: expiresISO ?? null,
      });
      onCloseInvite();
      setNotice(null);
      setIssuedInvite({ invite: issued, isReset: false });
      await load();
    } catch (err) {
      if (err instanceof ApiError) {
        setInvError(
          err.code === 'already_exists'
            ? 'Someone with that email already has access. Select them in the list to change their access or create a new link.'
            : err.detail,
        );
      } else {
        setInvError('Could not create invite link.');
      }
    } finally {
      setInvBusy(false);
    }
  };

  const editIsOwner = editRole === 'owner';
  const editingLastOwner = editingUser ? isLastActiveOwner(editingUser, users) : false;
  const editCanSubmit = Boolean(
    editingUser &&
      !editingUser.scim_managed &&
      (editIsOwner || editScopeMode === 'all' || editScopeSlugs.length > 0) &&
      !editBusy,
  );

  const handleEditSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!editingUser || editingUser.scim_managed) return;
    if (!editIsOwner && editScopeMode === 'selected' && editScopeSlugs.length === 0) {
      setEditError('Choose at least one company.');
      return;
    }

    let expiresISO: string | undefined;
    try {
      expiresISO = editIsOwner ? undefined : parseExpiry(editExpiry);
    } catch (err) {
      setEditError(err instanceof ApiError ? err.detail : 'Check the access end date.');
      return;
    }

    setEditBusy(true);
    setEditError(null);
    try {
      await api.updateUser(editingUser.id, {
        role: editRole,
        pack: editPack,
        entity_scope_mode: editIsOwner ? 'all' : editScopeMode,
        entity_scope: editIsOwner || editScopeMode === 'all' ? [] : editScopeSlugs,
        expires_at: expiresISO ?? null,
        clear_expiry: editIsOwner || !editExpiry,
      });
      closeEditDrawer();
      setNotice(`Updated access for ${editingUser.display_name || editingUser.email}.`);
      await load();
    } catch (err) {
      setEditError(err instanceof ApiError ? err.detail : 'Could not save changes.');
    } finally {
      setEditBusy(false);
    }
  };

  const handleReinvite = async () => {
    if (!editingUser) return;
    setEditBusy(true);
    setEditError(null);
    try {
      const issued = await api.reinviteUser(editingUser.id);
      const isReset = editingUser.status === 'active';
      closeEditDrawer();
      setNotice(null);
      setIssuedInvite({ invite: issued, isReset });
      await load();
    } catch (err) {
      setEditError(err instanceof ApiError ? err.detail : 'Could not create link.');
    } finally {
      setEditBusy(false);
    }
  };

  const handleDisable = async () => {
    if (!editingUser) return;
    setEditBusy(true);
    setEditError(null);
    try {
      await api.updateUser(editingUser.id, { status: 'disabled' });
      const who = editingUser.display_name || editingUser.email;
      closeEditDrawer();
      setNotice(`Disabled access for ${who}.`);
      await load();
    } catch (err) {
      setEditError(err instanceof ApiError ? err.detail : 'Could not disable access.');
    } finally {
      setEditBusy(false);
    }
  };

  const handleRestore = async () => {
    if (!editingUser) return;
    setEditBusy(true);
    setEditError(null);
    try {
      const nextStatus = editingUser.has_password || editingUser.has_sso ? 'active' : 'invited';
      await api.updateUser(editingUser.id, { status: nextStatus });
      const who = editingUser.display_name || editingUser.email;
      closeEditDrawer();
      setNotice(`Restored access for ${who}.`);
      await load();
    } catch (err) {
      setEditError(err instanceof ApiError ? err.detail : 'Could not restore access.');
    } finally {
      setEditBusy(false);
    }
  };

  const providerName = authConfig?.oidc_display_name || 'your identity provider';

  return (
    <section aria-label="People and access">
      <div style={{ marginBottom: '14px' }}>
        <h2 className="t-card">People &amp; access</h2>
        <div className="t-meta muted">
          Invite your CPA, bookkeeper, or team and choose which companies they can see.
        </div>
      </div>

      {localOwnerMode ? (
        <div className="card card-pad">
          <p className="t-body" style={{ margin: 0 }}>
            OpenBooks is running on this computer only. To invite people, run it as a hosted server.
          </p>
        </div>
      ) : (
        <>
          {error && (
            <div className="notice notice-danger" style={{ marginBottom: '16px' }} role="alert">
              <span>{error}</span>
              <button type="button" className="btn btn-sm" onClick={() => void load()}>
                Retry
              </button>
            </div>
          )}

          {notice && (
            <div className="notice notice-positive" style={{ marginBottom: '16px' }}>
              <span>{notice}</span>
              <button type="button" className="btn-link t-meta" onClick={() => setNotice(null)}>
                Dismiss
              </button>
            </div>
          )}

          {issuedInvite && (() => {
            const bannerAccess = accessParts({
              role: issuedInvite.invite.user.role,
              pack: issuedInvite.invite.user.pack,
              entityScope: issuedInvite.invite.user.entity_scope,
              expiresAt: issuedInvite.invite.user.expires_at,
              entities,
            });
            return (
              <div className="invite-link-banner" role="status" aria-live="polite">
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: '12px' }}>
                  <div style={{ display: 'flex', flexDirection: 'column', gap: '2px' }}>
                    <div style={{ fontWeight: 600, color: 'var(--ink)' }}>
                      {issuedInvite.isReset
                        ? `Password reset link for ${issuedInvite.invite.user.email}`
                        : `Send this link to ${issuedInvite.invite.user.email}`}
                    </div>
                    <div className="t-body" style={{ fontWeight: 500 }}>
                      {bannerAccess.title}
                    </div>
                    <div className="t-meta muted">{bannerAccess.detail}</div>
                  </div>
                  <button
                    type="button"
                    className="btn-link t-meta"
                    onClick={() => setIssuedInvite(null)}
                  >
                    Dismiss
                  </button>
                </div>

                <div className="invite-link-row">
                  <code className="mono invite-link-url" title={issuedInvite.invite.invite_url}>
                    {issuedInvite.invite.invite_url}
                  </code>
                  <button
                    ref={copyBtnRef}
                    type="button"
                    className="btn btn-primary invite-copy-btn"
                    onClick={() => void handleCopyInviteLink(issuedInvite.invite.invite_url)}
                  >
                    {linkCopied ? <IconCheck size={14} /> : <IconCopy size={14} />}
                    <span>{linkCopied ? 'Copied' : 'Copy link'}</span>
                  </button>
                </div>

                <div className="t-meta muted">
                  Works once. Expires {formatShortDay(issuedInvite.invite.invite_expires_at)}. You
                  won&apos;t see it again, but you can make a new one.
                </div>
              </div>
            );
          })()}

          {/* Desktop table */}
          <div className="card hide-mobile">
            <div className="table-scroll">
              <table className="lt">
                <thead>
                  <tr>
                    <th style={{ position: 'static' }}>Person</th>
                    <th style={{ position: 'static', width: '118px' }}>Status</th>
                    <th style={{ position: 'static' }}>Access</th>
                    <th style={{ position: 'static', width: '148px' }}>Signs in with</th>
                    <th style={{ position: 'static', width: '124px' }}>Access ends</th>
                  </tr>
                </thead>
                <tbody>
                  {loading ? (
                    <tr>
                      <td colSpan={5}>
                        <span className="skel" style={{ width: '100%' }} />
                      </td>
                    </tr>
                  ) : users.length === 0 ? (
                    <tr>
                      <td colSpan={5} className="muted" style={{ padding: '24px 16px' }}>
                        No people added yet.
                      </td>
                    </tr>
                  ) : (
                    users.map((u) => {
                      const status = userDisplayStatus(u);
                      const rowAccess = accessParts({
                        role: u.role,
                        pack: u.pack,
                        entityScope: u.entity_scope,
                        entities,
                        includeExpiry: false,
                      });
                      const hasDistinctName = Boolean(
                        u.display_name &&
                          u.display_name.trim().toLowerCase() !== u.email.toLowerCase(),
                      );
                      return (
                        <tr
                          key={u.id}
                          className="people-row"
                          onClick={() => openEditDrawer(u)}
                        >
                          <td>
                            <div style={{ display: 'flex', flexDirection: 'column', gap: '1px', minWidth: 0 }}>
                              <button
                                type="button"
                                className="people-name-btn truncate"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  openEditDrawer(u);
                                }}
                              >
                                {u.display_name || u.email}
                              </button>
                              {hasDistinctName && (
                                <span className="t-meta muted truncate">{u.email}</span>
                              )}
                            </div>
                          </td>
                          <td>
                            <span className={statusTagClass(status.tone)}>{status.label}</span>
                          </td>
                          <td>
                            <div style={{ display: 'flex', flexDirection: 'column', gap: '1px', minWidth: 0 }}>
                              <span style={{ fontWeight: 500, color: 'var(--ink)' }}>
                                {rowAccess.title}
                              </span>
                              <span className="t-meta muted">{rowAccess.detail}</span>
                            </div>
                          </td>
                          <td className="t-meta muted">{authSourceLabel(u, authConfig)}</td>
                          <td className="t-meta muted date">
                            {u.role === 'owner' || !u.expires_at
                              ? '–'
                              : formatAccessDate(u.expires_at)}
                          </td>
                        </tr>
                      );
                    })
                  )}
                </tbody>
              </table>
            </div>
          </div>

          {/* Mobile 390px list */}
          <div className="card show-mobile">
            {loading ? (
              <div className="card-pad">
                <span className="skel" style={{ width: '100%', height: '42px' }} />
              </div>
            ) : users.length === 0 ? (
              <div className="card-pad muted">No people added yet.</div>
            ) : (
              users.map((u) => {
                const status = userDisplayStatus(u);
                const mobileAccess = accessParts({
                  role: u.role,
                  pack: u.pack,
                  entityScope: u.entity_scope,
                  expiresAt: u.expires_at,
                  entities,
                });
                return (
                  <button
                    key={u.id}
                    type="button"
                    className="mobile-row"
                    onClick={() => openEditDrawer(u)}
                  >
                    <div className="mobile-row-left">
                      <span className="truncate" style={{ fontWeight: 500, color: 'var(--ink)' }}>
                        {u.display_name || u.email}
                      </span>
                      <span className="t-meta" style={{ color: 'var(--ink)', fontWeight: 500 }}>
                        {mobileAccess.title}
                      </span>
                      <span className="t-meta muted" style={{ whiteSpace: 'normal' }}>
                        {mobileAccess.detail}
                      </span>
                    </div>
                    <div className="mobile-row-right">
                      <span className={statusTagClass(status.tone)}>{status.label}</span>
                    </div>
                  </button>
                );
              })
            )}
          </div>

          {!loading && users.length === 1 && (
            <div className="people-only-owner-card">
              <span className="t-body muted">
                Working with a CPA or bookkeeper? Invite them and choose what they can see.
              </span>
              <button type="button" className="btn" onClick={onOpenInvite}>
                <IconPlus size={14} />
                <span>Invite person</span>
              </button>
            </div>
          )}
        </>
      )}

      {/* Invite person drawer (480px) */}
      <Drawer
        open={inviteOpen}
        onClose={onCloseInvite}
        title="Invite person"
        icon={<IconContacts size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={onCloseInvite}>
              Cancel
            </button>
            <button
              type="submit"
              form="obk-invite-person-form"
              className="btn btn-primary"
              disabled={!invCanSubmit}
            >
              {invBusy ? 'Creating link…' : 'Create invite link'}
            </button>
          </>
        }
      >
        <form
          id="obk-invite-person-form"
          onSubmit={(e) => void handleInviteSubmit(e)}
          style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}
        >
          {invError && (
            <div className="notice notice-danger" role="alert">
              {invError}
            </div>
          )}

          <div className="field">
            <label htmlFor="obk-inv-email" className="field-label">
              Email
            </label>
            <input
              id="obk-inv-email"
              type="email"
              required
              className="input"
              placeholder="dana@firm.com"
              value={invEmail}
              onChange={(e) => {
                setInvEmail(e.target.value);
                setInvError(null);
              }}
            />
          </div>

          <div className="field">
            <span className="field-label">Access</span>
            <div className="choice-group" role="radiogroup" aria-label="Access level">
              {ACCESS_PRESETS.map((preset) => {
                const selected = invPresetKey === preset.key && !invCustomOpen;
                return (
                  <label
                    key={preset.key}
                    className={`choice-row ${selected ? 'choice-row-selected' : ''}`}
                  >
                    <input
                      type="radio"
                      name="invite-access-preset"
                      checked={selected}
                      onChange={() => {
                        setInvPresetKey(preset.key);
                        setInvCustomOpen(false);
                        setInvRole(preset.role);
                        setInvPack(preset.pack);
                        setInvError(null);
                      }}
                    />
                    <span className="choice-copy">
                      <span className="choice-title">{preset.label}</span>
                      <span className="t-meta muted">{preset.description}</span>
                    </span>
                  </label>
                );
              })}
            </div>

            {(!invCustomOpen || matchAccessPreset(invRole, invPack) !== null) && (
              <div>
                <button
                  type="button"
                  className="btn-link t-meta"
                  onClick={() => {
                    if (invCustomOpen) {
                      const matched = matchAccessPreset(invRole, invPack);
                      if (matched) {
                        setInvPresetKey(matched.key);
                        setInvCustomOpen(false);
                      }
                    } else {
                      setInvCustomOpen(true);
                      if (!invRole) {
                        setInvRole('read_only');
                        setInvPack('reporting-only');
                        setInvPresetKey('viewer');
                      } else {
                        setInvPresetKey(matchAccessPreset(invRole, invPack)?.key ?? null);
                      }
                    }
                  }}
                >
                  {invCustomOpen ? 'Hide custom access' : 'Custom access'}
                </button>
              </div>
            )}

            {invCustomOpen && (
              <div className="inset" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
                <div className="drawer-form-grid-2">
                  <div className="field">
                    <label htmlFor="obk-inv-role" className="field-label">
                      Role
                    </label>
                    <select
                      id="obk-inv-role"
                      className="select"
                      value={invRole || 'read_only'}
                      onChange={(e) => {
                        const r = e.target.value as WhoAmI['role'];
                        setInvRole(r);
                        setInvPresetKey(matchAccessPreset(r, invPack)?.key ?? null);
                      }}
                    >
                      {PEOPLE_ROLES.map((r) => (
                        <option key={r} value={r}>
                          {r}
                        </option>
                      ))}
                    </select>
                  </div>
                  <div className="field">
                    <label htmlFor="obk-inv-pack" className="field-label">
                      Permission pack
                    </label>
                    <select
                      id="obk-inv-pack"
                      className="select"
                      value={invPack}
                      onChange={(e) => {
                        const p = e.target.value;
                        setInvPack(p);
                        setInvPresetKey(matchAccessPreset(invRole || 'read_only', p)?.key ?? null);
                      }}
                    >
                      {packs.map((p) => (
                        <option key={p} value={p}>
                          {p}
                        </option>
                      ))}
                    </select>
                  </div>
                </div>
                <span className="t-meta muted">They can do only what both allow.</span>
              </div>
            )}
          </div>

          <CompanyScopePicker
            entities={entities}
            mode={invScopeMode}
            selectedSlugs={invScopeSlugs}
            onChange={(mode, slugs) => {
              setInvScopeMode(mode);
              setInvScopeSlugs(slugs);
              setInvError(null);
            }}
            lockedAll={invIsOwner}
            idPrefix="invite-person"
          />

          {!invIsOwner && (
            <div className="field">
              <label htmlFor="obk-inv-expiry" className="field-label">
                Access ends on (optional)
              </label>
              <input
                id="obk-inv-expiry"
                type="date"
                className="input date"
                value={invExpiry}
                onChange={(e) => setInvExpiry(e.target.value)}
                aria-describedby="obk-inv-expiry-help"
              />
              <span id="obk-inv-expiry-help" className="t-meta muted">
                They can sign in through the end of this day, your time.
              </span>
            </div>
          )}

          {invPreviewSummary && (
            <div className="inset">
              <div className="t-meta muted" style={{ marginBottom: '2px' }}>
                Access summary
              </div>
              <div style={{ fontWeight: 500, color: 'var(--ink)' }}>{invPreviewSummary}</div>
            </div>
          )}
        </form>
      </Drawer>

      {/* Edit person drawer (480px) */}
      <Drawer
        open={Boolean(editingUser)}
        onClose={closeEditDrawer}
        title={editingUser?.display_name || editingUser?.email || 'Person'}
        subtitle={editingUser?.email}
        icon={<IconContacts size={18} />}
        size={480}
        footer={
          editingUser?.scim_managed ? (
            <button type="button" className="btn" onClick={closeEditDrawer}>
              Close
            </button>
          ) : (
            <>
              <button type="button" className="btn" onClick={closeEditDrawer}>
                Cancel
              </button>
              <button
                type="submit"
                form="obk-edit-person-form"
                className="btn btn-primary"
                disabled={!editCanSubmit}
              >
                {editBusy ? 'Saving…' : 'Save changes'}
              </button>
            </>
          )
        }
      >
        {editingUser && (
          <form
            id="obk-edit-person-form"
            onSubmit={(e) => void handleEditSubmit(e)}
            style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}
          >
            {editError && (
              <div className="notice notice-danger" role="alert">
                {editError}
              </div>
            )}

            {editingUser.scim_managed && (
              <div className="notice">
                <span>
                  Managed in {providerName}. Update their role or disable access there.
                </span>
              </div>
            )}

            <div className="field">
              <span className="field-label">Access</span>
              <div className="choice-group" role="radiogroup" aria-label="Access level">
                {ACCESS_PRESETS.map((preset) => {
                  const selected = editPresetKey === preset.key && !editCustomOpen;
                  const lockedNonOwner = editingLastOwner && preset.role !== 'owner';
                  const rowDisabled = editingUser.scim_managed || lockedNonOwner;
                  return (
                    <label
                      key={preset.key}
                      className={`choice-row ${selected ? 'choice-row-selected' : ''} ${
                        rowDisabled ? 'choice-row-disabled' : ''
                      }`}
                    >
                      <input
                        type="radio"
                        name="edit-access-preset"
                        checked={selected}
                        disabled={rowDisabled}
                        onChange={() => {
                          setEditPresetKey(preset.key);
                          setEditCustomOpen(false);
                          setEditRole(preset.role);
                          setEditPack(preset.pack);
                          setEditError(null);
                        }}
                      />
                      <span className="choice-copy">
                        <span className="choice-title">{preset.label}</span>
                        <span className="t-meta muted">{preset.description}</span>
                      </span>
                    </label>
                  );
                })}
              </div>

              {!editingUser.scim_managed &&
                (!editCustomOpen || matchAccessPreset(editRole, editPack) !== null) && (
                  <div>
                    <button
                      type="button"
                      className="btn-link t-meta"
                      onClick={() => {
                        if (editCustomOpen) {
                          const matched = matchAccessPreset(editRole, editPack);
                          if (matched) {
                            setEditPresetKey(matched.key);
                            setEditCustomOpen(false);
                          }
                        } else {
                          setEditCustomOpen(true);
                          setEditPresetKey(matchAccessPreset(editRole, editPack)?.key ?? null);
                        }
                      }}
                    >
                      {editCustomOpen ? 'Hide custom access' : 'Custom access'}
                    </button>
                  </div>
                )}

              {editCustomOpen && (
                <div className="inset" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
                  <div className="drawer-form-grid-2">
                    <div className="field">
                      <label htmlFor="obk-edit-role" className="field-label">
                        Role
                      </label>
                      <select
                        id="obk-edit-role"
                        className="select"
                        disabled={editingUser.scim_managed || editingLastOwner}
                        value={editRole}
                        onChange={(e) => {
                          const r = e.target.value as WhoAmI['role'];
                          setEditRole(r);
                          setEditPresetKey(matchAccessPreset(r, editPack)?.key ?? null);
                        }}
                      >
                        {PEOPLE_ROLES.map((r) => (
                          <option key={r} value={r}>
                            {r}
                          </option>
                        ))}
                      </select>
                    </div>
                    <div className="field">
                      <label htmlFor="obk-edit-pack" className="field-label">
                        Permission pack
                      </label>
                      <select
                        id="obk-edit-pack"
                        className="select"
                        disabled={editingUser.scim_managed}
                        value={editPack}
                        onChange={(e) => {
                          const p = e.target.value;
                          setEditPack(p);
                          setEditPresetKey(matchAccessPreset(editRole, p)?.key ?? null);
                        }}
                      >
                        {packs.map((p) => (
                          <option key={p} value={p}>
                            {p}
                          </option>
                        ))}
                      </select>
                    </div>
                  </div>
                  <span className="t-meta muted">They can do only what both allow.</span>
                </div>
              )}

              {editingLastOwner && (
                <span className="t-meta muted">At least one active owner is required.</span>
              )}
            </div>

            <CompanyScopePicker
              entities={entities}
              mode={editScopeMode}
              selectedSlugs={editScopeSlugs}
              onChange={(mode, slugs) => {
                setEditScopeMode(mode);
                setEditScopeSlugs(slugs);
                setEditError(null);
              }}
              lockedAll={editIsOwner}
              disabled={editingUser.scim_managed}
              idPrefix="edit-person"
            />

            {!editIsOwner && (
              <div className="field">
                <label htmlFor="obk-edit-expiry" className="field-label">
                  Access ends on (optional)
                </label>
                <input
                  id="obk-edit-expiry"
                  type="date"
                  className="input date"
                  disabled={editingUser.scim_managed}
                  value={editExpiry}
                  onChange={(e) => setEditExpiry(e.target.value)}
                  aria-describedby="obk-edit-expiry-help"
                />
                <span id="obk-edit-expiry-help" className="t-meta muted">
                  They can sign in through the end of this day, your time.
                </span>
              </div>
            )}

            {!editingUser.scim_managed && (
              <div className="drawer-section-box" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
                {editingUser.status !== 'disabled' &&
                  (editingUser.status === 'invited' || editingUser.has_password) && (
                    <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
                      <button
                        type="button"
                        className="btn"
                        style={{ alignSelf: 'flex-start' }}
                        disabled={editBusy}
                        onClick={() => void handleReinvite()}
                      >
                        {editingUser.status === 'invited'
                          ? 'New invite link'
                          : 'Password reset link'}
                      </button>
                      <span className="t-meta muted">
                        A new link cancels any earlier unused link.
                      </span>
                    </div>
                  )}

                {editingUser.status !== 'disabled' ? (
                  editingLastOwner ? (
                    <span className="t-meta muted">
                      You can&apos;t disable the only active owner.
                    </span>
                  ) : !confirmDisable ? (
                    <div>
                      <button
                        type="button"
                        className="btn btn-danger"
                        disabled={editBusy}
                        onClick={() => setConfirmDisable(true)}
                      >
                        Disable access
                      </button>
                    </div>
                  ) : (
                    <div
                      ref={confirmDisableRef}
                      style={{
                        display: 'flex',
                        flexDirection: 'column',
                        gap: '10px',
                        padding: '12px',
                        borderRadius: 'var(--r-control)',
                        background: 'var(--danger-wash)',
                      }}
                    >
                      <div className="t-body" style={{ color: 'var(--ink)' }}>
                        {editingUser.display_name || editingUser.email} will be signed out now.
                        Their past entries stay in the books. API keys they created keep working.
                      </div>
                      <div style={{ display: 'flex', gap: '8px' }}>
                        <button
                          type="button"
                          className="btn btn-danger-solid btn-sm"
                          disabled={editBusy}
                          onClick={() => void handleDisable()}
                        >
                          {editBusy ? 'Disabling…' : 'Disable access'}
                        </button>
                        <button
                          type="button"
                          className="btn btn-sm"
                          disabled={editBusy}
                          onClick={() => setConfirmDisable(false)}
                        >
                          Keep access
                        </button>
                      </div>
                    </div>
                  )
                ) : (
                  <div>
                    <button
                      type="button"
                      className="btn"
                      disabled={editBusy}
                      onClick={() => void handleRestore()}
                    >
                      {editBusy ? 'Restoring…' : 'Restore access'}
                    </button>
                  </div>
                )}
              </div>
            )}
          </form>
        )}
      </Drawer>
    </section>
  );
}
