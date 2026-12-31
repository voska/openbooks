import { useState, type FormEvent } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { BrandMark } from '../components/Icons';
import { ApiError } from '../lib/api';
import { useApp } from '../lib/appContext';

export function SignInPage() {
  const { signIn } = useApp();
  const navigate = useNavigate();
  const location = useLocation();
  const from = (location.state as { from?: string } | null)?.from ?? '/';

  const [token, setToken] = useState('');
  const [remember, setRemember] = useState(true);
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
      if (err instanceof ApiError && err.status === 401) {
        setError('Invalid or revoked bearer token.');
      } else {
        setError(err instanceof ApiError ? err.detail : 'Could not reach the OpenBooks API.');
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

          <label style={{ display: 'flex', alignItems: 'center', gap: '8px', cursor: 'pointer' }}>
            <input
              type="checkbox"
              checked={remember}
              onChange={(e) => setRemember(e.target.checked)}
            />
            <span className="t-meta">Remember token on this browser</span>
          </label>

          <button type="submit" className="btn btn-primary btn-full" disabled={busy}>
            {busy ? 'Signing in…' : 'Sign in'}
          </button>
        </form>
      </div>
    </main>
  );
}
