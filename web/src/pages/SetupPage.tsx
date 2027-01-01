import { useState, type FormEvent } from 'react';
import { Navigate, useNavigate } from 'react-router-dom';
import { BrandMark } from '../components/Icons';
import { ApiError, api } from '../lib/api';
import { useApp } from '../lib/appContext';

export function SetupPage() {
  const { booting, actor, authConfig, completeSessionAuth, refreshAuthConfig } = useApp();
  const navigate = useNavigate();

  const [setupCode, setSetupCode] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (!booting && actor) {
    return <Navigate to="/" replace />;
  }
  if (!booting && authConfig && !authConfig.setup_required) {
    return <Navigate to="/sign-in" replace />;
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!setupCode.trim()) {
      setError('Enter the setup code printed in the server log.');
      return;
    }
    if (!displayName.trim() || !email.trim()) {
      setError('Enter your name and email address.');
      return;
    }
    if (password.length < 12) {
      setError('Choose a password that is at least 12 characters long.');
      return;
    }

    setBusy(true);
    setError(null);
    try {
      const res = await api.setupOwner({
        setup_code: setupCode.trim(),
        display_name: displayName.trim(),
        email: email.trim(),
        password,
      });
      await completeSessionAuth(res.actor);
      await refreshAuthConfig();
      navigate('/', { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.code === 'invalid_setup_code') {
          setError("That code isn't right. Use the most recent one in the server log.");
        } else {
          setError(err.detail);
        }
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
            <h1 className="t-page">Set up OpenBooks</h1>
            <div className="t-meta muted">Create the owner account for this server.</div>
          </div>
        </div>

        <form onSubmit={(e) => void handleSubmit(e)} className="signin-form">
          {error && (
            <div className="notice notice-danger" role="alert">
              {error}
            </div>
          )}

          <div className="field">
            <label htmlFor="obk-setup-code" className="field-label">
              Setup code
            </label>
            <input
              id="obk-setup-code"
              type="text"
              autoComplete="off"
              className="input mono"
              placeholder="OBK-SETUP-XXXX-XXXX"
              value={setupCode}
              onChange={(e) => setSetupCode(e.target.value)}
            />
            <span className="t-meta muted">Printed in the server log at first start</span>
          </div>

          <div className="field">
            <label htmlFor="obk-setup-name" className="field-label">
              Your name
            </label>
            <input
              id="obk-setup-name"
              type="text"
              autoComplete="name"
              className="input"
              placeholder="Dana Lee"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
            />
          </div>

          <div className="field">
            <label htmlFor="obk-setup-email" className="field-label">
              Email
            </label>
            <input
              id="obk-setup-email"
              type="email"
              autoComplete="email"
              className="input"
              placeholder="you@company.com"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
          </div>

          <div className="field">
            <label htmlFor="obk-setup-password" className="field-label">
              Password
            </label>
            <input
              id="obk-setup-password"
              type="password"
              autoComplete="new-password"
              className="input"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
            <span className="t-meta muted">At least 12 characters</span>
          </div>

          <button type="submit" className="btn btn-primary btn-full" disabled={busy}>
            {busy ? 'Creating owner account…' : 'Create owner account'}
          </button>
        </form>
      </div>
    </main>
  );
}
