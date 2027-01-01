import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { BrandMark } from '../components/Icons';
import { accessParts, formatAccessDate, matchAccessPreset } from '../lib/access';
import { ApiError, api } from '../lib/api';
import { useApp } from '../lib/appContext';
import type { InvitePreview } from '../lib/types';

interface InviteErrorState {
  kind: 'expired' | 'used' | 'invalid';
  message: string;
}

function classifyInviteError(err: unknown): InviteErrorState {
  if (err instanceof ApiError) {
    if (err.code === 'invite_expired') {
      return {
        kind: 'expired',
        message: err.detail || 'This invite has expired. Ask an owner for a new link.',
      };
    }
    if (err.code === 'invite_already_used') {
      return {
        kind: 'used',
        message: 'This invite has already been used.',
      };
    }
    if (err.code === 'user_disabled') {
      return {
        kind: 'invalid',
        message: 'Your access has been turned off. Ask an owner if you need it back.',
      };
    }
    if (err.code === 'access_expired') {
      const iso = err.hint.startsWith('expired_at:') ? err.hint.slice('expired_at:'.length) : null;
      const formatted = iso ? formatAccessDate(iso) : '';
      return {
        kind: 'invalid',
        message: formatted
          ? `Your access ended on ${formatted}. Ask an owner to extend it.`
          : err.detail || 'Your access has ended. Ask an owner to extend it.',
      };
    }
    return {
      kind: 'invalid',
      message: 'This link no longer works. Ask for a new one.',
    };
  }
  return {
    kind: 'invalid',
    message: "Can't reach OpenBooks. Check your connection and try again.",
  };
}

export function InvitePage() {
  const { token = '' } = useParams<{ token: string }>();
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();
  const { booting, actor, localOwnerMode, authConfig, completeSessionAuth, signOut } = useApp();

  const [preview, setPreview] = useState<InvitePreview | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<InviteErrorState | null>(null);

  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [signingOut, setSigningOut] = useState(false);

  const oidcErrorCode = searchParams.get('oidc_error');
  const oidcErrorEmail = searchParams.get('oidc_email');
  const oidcErrorDetail = searchParams.get('oidc_detail');

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError(null);
    api
      .previewInvite(token)
      .then((res) => {
        if (cancelled) return;
        setPreview(res);
        setDisplayName(res.display_name || '');
      })
      .catch((err) => {
        if (cancelled) return;
        setPreview(null);
        setLoadError(classifyInviteError(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [token]);

  const preset = useMemo(
    () => (preview ? matchAccessPreset(preview.role, preview.pack) : null),
    [preview],
  );

  const parts = useMemo(() => {
    if (!preview) return null;
    return accessParts({
      role: preview.role,
      pack: preview.pack,
      entityScope: preview.entity_scope,
      entityNames: preview.entity_names,
      expiresAt: preview.access_expires_at,
    });
  }, [preview]);

  const oidcEnabled = Boolean(authConfig?.oidc_enabled && preview && !preview.is_password_reset);
  const oidcProvider = authConfig?.oidc_display_name || 'SSO';
  const oidcInviteHref = `${authConfig?.oidc_login_url || '/v1/auth/oidc/start'}?invite=${encodeURIComponent(token)}`;
  const oidcSelectAccountHref = `${oidcInviteHref}&prompt=select_account`;

  const oidcBannerMessage = useMemo(() => {
    if (!oidcErrorCode) return null;
    if (oidcErrorCode === 'invite_email_mismatch' && preview) {
      return `This invite is for ${preview.email}, but you signed in as ${oidcErrorEmail || 'another account'}.`;
    }
    return oidcErrorDetail || 'Could not complete single sign-on for this invite.';
  }, [oidcErrorCode, oidcErrorEmail, oidcErrorDetail, preview]);

  const handleAccept = async (e: FormEvent) => {
    e.preventDefault();
    if (!preview) return;
    if (!preview.is_password_reset && !displayName.trim()) {
      setSubmitError('Enter your name to continue.');
      return;
    }
    if (password.length < 12) {
      setSubmitError('Choose a password that is at least 12 characters long.');
      return;
    }

    setBusy(true);
    setSubmitError(null);
    try {
      const res = await api.acceptInvite(token, {
        display_name: displayName.trim() || preview.display_name,
        password,
        remember: false,
      });
      await completeSessionAuth(res.actor);
      navigate('/', { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.code === 'invite_expired' || err.code === 'invite_already_used' || err.code === 'invite_revoked') {
          setLoadError(classifyInviteError(err));
          setPreview(null);
        } else {
          setSubmitError(err.detail);
        }
      } else {
        setSubmitError("Can't reach OpenBooks. Check your connection and try again.");
      }
    } finally {
      setBusy(false);
    }
  };

  const handleSignOutForInvite = async () => {
    setSigningOut(true);
    try {
      await signOut();
    } finally {
      setSigningOut(false);
    }
  };

  const heading = preview
    ? preview.is_password_reset
      ? 'Reset your OpenBooks password'
      : `${preview.invited_by || 'An owner'} invited you to OpenBooks`
    : 'OpenBooks invite';

  return (
    <main className="signin-stage">
      <div className="signin-card">
        <div className="signin-brand">
          <BrandMark size={28} />
          <h1 className="t-page">{heading}</h1>
        </div>

        {loading || booting ? (
          <div className="signin-form" aria-busy="true">
            <span className="skel" style={{ width: '80%', height: '18px' }} />
            <span className="skel" style={{ width: '100%', height: '40px' }} />
            <span className="skel" style={{ width: '100%', height: '40px' }} />
          </div>
        ) : loadError ? (
          <div className="signin-form">
            <div className="notice notice-danger" role="alert">
              {loadError.message}
            </div>
            {loadError.kind === 'used' && (
              <Link to="/sign-in" className="btn btn-primary btn-full">
                Sign in
              </Link>
            )}
          </div>
        ) : actor && !localOwnerMode ? (
          <div className="signin-form">
            <p className="t-body" style={{ margin: 0 }}>
              You&apos;re signed in as <strong>{actor.display_name || actor.label || actor.id}</strong>.
            </p>
            {actor.auth_method === 'proxy' ? (
              <p className="t-meta muted" style={{ margin: 0 }}>
                Sign out from your identity proxy first, then reopen this invite link.
              </p>
            ) : (
              <button
                type="button"
                className="btn btn-primary btn-full"
                disabled={signingOut}
                onClick={() => void handleSignOutForInvite()}
              >
                {signingOut
                  ? 'Signing out…'
                  : preview?.is_password_reset
                    ? 'Sign out to reset your password'
                    : 'Sign out to accept this invite'}
              </button>
            )}
          </div>
        ) : preview ? (
          <div className="signin-form">
            <div className="inset" style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
              {parts && (
                <>
                  <div style={{ fontWeight: 600, color: 'var(--ink)' }}>{parts.title}</div>
                  <div className="t-meta muted">{parts.detail}</div>
                </>
              )}
              {preset && (
                <div className="t-meta muted" style={{ marginTop: '4px' }}>
                  {preset.description}
                </div>
              )}
            </div>

            {oidcBannerMessage && (
              <div className="notice notice-danger" role="alert" style={{ flexDirection: 'column', alignItems: 'stretch' }}>
                <span>{oidcBannerMessage}</span>
                {oidcErrorCode === 'invite_email_mismatch' && oidcEnabled && (
                  <a href={oidcSelectAccountHref} className="btn btn-sm" style={{ alignSelf: 'flex-start' }}>
                    Use another account
                  </a>
                )}
              </div>
            )}

            {submitError && (
              <div className="notice notice-danger" role="alert">
                {submitError}
              </div>
            )}

            {oidcEnabled && (
              <>
                <a href={oidcInviteHref} className="btn btn-primary btn-full">
                  Continue with {oidcProvider}
                </a>
                <div className="signin-divider" role="separator">
                  <span>or</span>
                </div>
              </>
            )}

            <form
              onSubmit={(e) => void handleAccept(e)}
              style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}
            >
              {!preview.is_password_reset && (
                <div className="field">
                  <label htmlFor="obk-invite-name" className="field-label">
                    Your name
                  </label>
                  <input
                    id="obk-invite-name"
                    type="text"
                    autoComplete="name"
                    className="input"
                    placeholder="Dana Lee"
                    value={displayName}
                    onChange={(e) => setDisplayName(e.target.value)}
                  />
                </div>
              )}

              <div className="field">
                <label htmlFor="obk-invite-email" className="field-label">
                  Email
                </label>
                <input
                  id="obk-invite-email"
                  type="email"
                  readOnly
                  className="input input-readonly"
                  value={preview.email}
                />
              </div>

              <div className="field">
                <label htmlFor="obk-invite-password" className="field-label">
                  {preview.is_password_reset ? 'New password' : 'Password'}
                </label>
                <input
                  id="obk-invite-password"
                  type="password"
                  autoComplete="new-password"
                  className="input"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                />
                <span className="t-meta muted">At least 12 characters</span>
              </div>

              <button
                type="submit"
                className={`btn ${oidcEnabled ? '' : 'btn-primary'} btn-full`}
                disabled={busy}
              >
                {busy
                  ? preview.is_password_reset
                    ? 'Saving password…'
                    : 'Accepting invite…'
                  : preview.is_password_reset
                    ? 'Save new password'
                    : 'Accept invite'}
              </button>
            </form>
          </div>
        ) : null}
      </div>
    </main>
  );
}
