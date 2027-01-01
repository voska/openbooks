import { useMemo, useState, type FormEvent } from 'react';
import { Link, Navigate, useLocation, useNavigate, useSearchParams } from 'react-router-dom';
import { BrandMark } from '../components/Icons';
import { formatAccessDate } from '../lib/access';
import { ApiError } from '../lib/api';
import { useApp } from '../lib/appContext';

export function signInError(err: unknown): string {
  if (!(err instanceof ApiError)) return "Can't reach OpenBooks. Check your connection and try again.";
  if (err.status !== 401) return err.detail;
  return err.detail === 'token has expired'
    ? 'This bearer token has expired. Sign in with a new one.'
    : 'Invalid or revoked bearer token.';
}

function formatExpiredAccessMessage(expiredAtISO?: string | null, fallback?: string): string {
  if (expiredAtISO) {
    const formatted = formatAccessDate(expiredAtISO);
    if (formatted) {
      return `Your access ended on ${formatted}. Ask an owner to extend it.`;
    }
  }
  return fallback || 'Your access has ended. Ask an owner to extend it.';
}

export function passwordSignInError(err: unknown): string {
  if (!(err instanceof ApiError)) return "Can't reach OpenBooks. Check your connection and try again.";
  if (err.code === 'invalid_credentials' || err.status === 401) {
    return "That email and password don't match.";
  }
  if (err.code === 'user_disabled') {
    return 'Your access has been turned off. Ask an owner if you need it back.';
  }
  if (err.code === 'access_expired') {
    const iso = err.hint.startsWith('expired_at:') ? err.hint.slice('expired_at:'.length) : null;
    return formatExpiredAccessMessage(iso, err.detail);
  }
  return err.detail;
}

function oidcQueryError(
  code: string | null,
  email: string | null,
  expiredAt: string | null,
  detail: string | null,
): string | null {
  if (!code) return null;
  if (code === 'user_not_invited') {
    return email
      ? `${email} doesn't have access here. Try another account, or ask for an invite to this address.`
      : detail || "That account doesn't have access here. Ask an owner for an invite.";
  }
  if (code === 'user_disabled') {
    return 'Your access has been turned off. Ask an owner if you need it back.';
  }
  if (code === 'access_expired') {
    return formatExpiredAccessMessage(expiredAt, detail || undefined);
  }
  return detail || 'Could not complete single sign-on. Please try again.';
}

export function SignInPage() {
  const { authConfig, signIn, signInWithPassword } = useApp();
  const navigate = useNavigate();
  const location = useLocation();
  const [searchParams] = useSearchParams();
  const from = (location.state as { from?: string } | null)?.from ?? '/';

  const passwordEnabled = authConfig ? authConfig.password_enabled : true;
  const oidcEnabled = Boolean(authConfig?.oidc_enabled);
  const oidcProvider = authConfig?.oidc_display_name || 'SSO';
  const hasHumanSignIn = passwordEnabled || oidcEnabled;
  const isKeyMode = searchParams.get('method') === 'key' || !hasHumanSignIn;

  const initialOIDCError = useMemo(
    () =>
      oidcQueryError(
        searchParams.get('oidc_error'),
        searchParams.get('oidc_email'),
        searchParams.get('oidc_expired_at'),
        searchParams.get('oidc_detail'),
      ),
    [searchParams],
  );

  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [keepSignedIn, setKeepSignedIn] = useState(false);

  const [token, setToken] = useState('');
  const [rememberToken, setRememberToken] = useState(false);

  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const oidcHref = useMemo(() => {
    const base = authConfig?.oidc_login_url || '/v1/auth/oidc/start';
    if (!from || from === '/' || !from.startsWith('/') || from.startsWith('//')) {
      return base;
    }
    return `${base}?next=${encodeURIComponent(from)}`;
  }, [authConfig?.oidc_login_url, from]);

  if (authConfig?.setup_required) {
    return <Navigate to="/setup" replace />;
  }

  const displayedError = error ?? (!isKeyMode ? initialOIDCError : null);

  const handlePasswordSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!email.trim() || !password) {
      setError('Enter your email and password to sign in.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await signInWithPassword(email, password, keepSignedIn);
      navigate(from, { replace: true });
    } catch (err) {
      setError(passwordSignInError(err));
    } finally {
      setBusy(false);
    }
  };

  const handleTokenSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!token.trim()) {
      setError('Paste an OpenBooks bearer token to sign in.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await signIn(token, rememberToken);
      navigate(from, { replace: true });
    } catch (err) {
      setError(signInError(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <main className="signin-stage">
      <div className="signin-card">
        <div className="signin-brand">
          <BrandMark size={28} />
          <h1 className="t-page">Sign in to OpenBooks</h1>
        </div>

        {isKeyMode ? (
          <>
            <form onSubmit={(e) => void handleTokenSubmit(e)} className="signin-form">
              {displayedError && (
                <div className="notice notice-danger" role="alert">
                  {displayedError}
                </div>
              )}

              <div className="field">
                <label htmlFor="obk-token" className="field-label">
                  API bearer token
                </label>
                <input
                  id="obk-token"
                  type="password"
                  autoComplete="off"
                  className="input mono"
                  placeholder="obk_live_…"
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                />
                <span className="t-meta muted">
                  Generate one with <code className="mono">books token create --label web --role owner</code>
                </span>
              </div>

              <div className="field">
                <label style={{ display: 'flex', alignItems: 'center', gap: '8px', cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    aria-describedby="obk-remember-help"
                    checked={rememberToken}
                    onChange={(e) => setRememberToken(e.target.checked)}
                  />
                  <span className="field-label">Remember token on this browser</span>
                </label>
                <span id="obk-remember-help" className="t-meta muted" style={{ paddingLeft: '24px' }}>
                  If checked, your token stays on this browser until you sign out. Don’t check this on a shared computer. If
                  unchecked, you sign in again in each new tab.
                </span>
              </div>

              <button type="submit" className="btn btn-primary btn-full" disabled={busy}>
                {busy ? 'Signing in…' : 'Sign in'}
              </button>
            </form>

            {hasHumanSignIn && (
              <div className="signin-alt">
                <Link
                  to="/sign-in"
                  state={location.state}
                  className="btn-link t-meta"
                  onClick={() => setError(null)}
                >
                  Back to sign in
                </Link>
              </div>
            )}
          </>
        ) : (
          <>
            <div className="signin-form">
              {displayedError && (
                <div className="notice notice-danger" role="alert">
                  {displayedError}
                </div>
              )}

              {oidcEnabled && (
                <a href={oidcHref} className="btn btn-primary btn-full">
                  Continue with {oidcProvider}
                </a>
              )}

              {oidcEnabled && passwordEnabled && (
                <div className="signin-divider" role="separator">
                  <span>or</span>
                </div>
              )}

              {passwordEnabled && (
                <form
                  onSubmit={(e) => void handlePasswordSubmit(e)}
                  style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}
                >
                  <div className="field">
                    <label htmlFor="obk-email" className="field-label">
                      Email
                    </label>
                    <input
                      id="obk-email"
                      type="email"
                      autoComplete="username"
                      className="input"
                      placeholder="you@company.com"
                      value={email}
                      onChange={(e) => setEmail(e.target.value)}
                    />
                  </div>

                  <div className="field">
                    <label htmlFor="obk-password" className="field-label">
                      Password
                    </label>
                    <input
                      id="obk-password"
                      type="password"
                      autoComplete="current-password"
                      className="input"
                      value={password}
                      onChange={(e) => setPassword(e.target.value)}
                    />
                  </div>

                  <div className="field">
                    <label style={{ display: 'flex', alignItems: 'center', gap: '8px', cursor: 'pointer' }}>
                      <input
                        type="checkbox"
                        aria-describedby="obk-keep-signed-in-help"
                        checked={keepSignedIn}
                        onChange={(e) => setKeepSignedIn(e.target.checked)}
                      />
                      <span className="field-label">Keep me signed in</span>
                    </label>
                    <span
                      id="obk-keep-signed-in-help"
                      className="t-meta muted"
                      style={{ paddingLeft: '24px' }}
                    >
                      Don&apos;t use this on a shared computer.
                    </span>
                  </div>

                  <button
                    type="submit"
                    className={`btn ${oidcEnabled ? '' : 'btn-primary'} btn-full`}
                    disabled={busy}
                  >
                    {busy ? 'Signing in…' : 'Sign in'}
                  </button>

                  <p className="t-meta muted" style={{ margin: 0 }}>
                    Forgot your password? Ask an owner for a new link.
                  </p>
                </form>
              )}
            </div>

            <div className="signin-alt">
              <Link
                to="/sign-in?method=key"
                state={location.state}
                className="btn-link t-meta"
                onClick={() => setError(null)}
              >
                Sign in with an API key
              </Link>
            </div>
          </>
        )}
      </div>
    </main>
  );
}
