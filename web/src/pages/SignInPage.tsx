import { useState, type FormEvent } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { BrandMark } from '../components/Icons';
import { ApiError } from '../lib/api';
import { useApp } from '../lib/appContext';

export function signInError(err: unknown): string {
  if (!(err instanceof ApiError)) return 'Could not reach the OpenBooks API.';
  if (err.status !== 401) return err.detail;
  return err.detail === 'token has expired'
    ? 'This bearer token has expired. Sign in with a new one.'
    : 'Invalid or revoked bearer token.';
}

export function SignInPage() {
  const { signIn } = useApp();
  const navigate = useNavigate();
  const location = useLocation();
  const from = (location.state as { from?: string } | null)?.from ?? '/';

  const [token, setToken] = useState('');
  const [remember, setRemember] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!token.trim()) {
      setError('Paste an OpenBooks bearer token to sign in.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await signIn(token, remember);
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
          <div>
            <h1 className="t-page">OpenBooks</h1>
            <div className="t-meta muted">Double-entry accounting</div>
          </div>
        </div>

        <form onSubmit={handleSubmit} className="signin-form">
          {error && (
            <div className="notice notice-danger" role="alert">
              {error}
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
              autoFocus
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
                checked={remember}
                onChange={(e) => setRemember(e.target.checked)}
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
      </div>
    </main>
  );
}
