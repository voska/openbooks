import { afterEach, describe, expect, it, vi } from 'vitest';
import { api } from '../lib/api';
import { tokenExpiry, tokenState } from './SettingsPage';
import { signInError } from './SignInPage';

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('API key expiry', () => {
  it('omits expiry when left blank', async () => {
    const fetch = vi.fn(async (_url: string, _opts: RequestInit) => Response.json({}));
    vi.stubGlobal('fetch', fetch);
    await api.createToken({ label: 'permanent', role: 'read_only', expires_at: tokenExpiry('') });
    expect(JSON.parse(fetch.mock.calls[0]![1].body as string)).not.toHaveProperty('expires_at');
  });

  it('accepts today and checks the local date again at submission', () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(2026, 11, 31, 23, 59));
    expect(tokenExpiry('2026-12-31')).toBeDefined();
    vi.setSystemTime(new Date(2027, 0, 1));
    expect(() => tokenExpiry('2026-12-31')).toThrow(/today/i);
  });

  it.each(['0202-12-31', '9999-12-31'])('flags the unsupported expiry year in %s', (day) => {
    expect(() => tokenExpiry(day)).toThrow('Check the year in the expiry date.');
  });

  it.each([
    ['2026-03-08', '2026-03-09T03:59:59', '2026-03-08T14:59:59'],
    ['2026-11-01', '2026-11-02T04:59:59', '2026-11-01T14:59:59'],
    ['2026-12-31', '2027-01-01T04:59:59', '2026-12-31T14:59:59'],
  ])('sends the final local instant on %s', async (day, newYork, tokyo) => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(2026, 0, 1));
    const fetch = vi.fn(async (_url: string, _opts: RequestInit) => Response.json({}));
    vi.stubGlobal('fetch', fetch);
    await api.createToken({ label: 'temporary', role: 'read_only', expires_at: tokenExpiry(day) });
    const { expires_at } = JSON.parse(fetch.mock.calls[0]![1].body as string);
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (zone === 'America/New_York') expect(expires_at).toBe(newYork + '.999999999Z');
    if (zone === 'Asia/Tokyo') expect(expires_at).toBe(tokyo + '.999999999Z');
    expect(expires_at).toMatch(/\.999999999Z$/);
    expect(new Date(expires_at).getTime()).toBe(new Date(day + 'T23:59:59.999').getTime());
  });

  it('round-trips calendar days to the instant just before the following local day', () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(2027, 0, 1));
    for (let i = 1; i <= 366; i++) {
      const day = new Date(Date.UTC(2028, 0, i)).toISOString().slice(0, 10);
      const expiry = Date.parse(tokenExpiry(day)!);
      expect(expiry + 1).toBe(new Date(2028, 0, i + 1).getTime());
    }
  });

  it('compares instants strictly and gives revocation priority', () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-31T22:00:00Z'));
    const expires_at = '2027-01-01T00:00:00+02:00';
    expect(tokenState({})).toBe('Active');
    expect(tokenState({ expires_at })).toBe('Active');
    vi.advanceTimersByTime(1);
    expect(tokenState({ expires_at })).toBe('Expired');
    expect(tokenState({ expires_at, revoked_at: expires_at })).toBe('Revoked');
  });
});

describe('API key sign-in', () => {
  it.each([
    ['token has expired', 'This bearer token has expired. Sign in with a new one.'],
    ['token has been revoked', 'Invalid or revoked bearer token.'],
    ['token has expired unexpectedly', 'Invalid or revoked bearer token.'],
    ['untrusted detail', 'Invalid or revoked bearer token.'],
  ])('maps the 401 detail "%s" to safe feedback', async (detail, expected) => {
    vi.stubGlobal('fetch', async () => Response.json({ detail }, { status: 401 }));
    const error = await api.whoami().catch((err: unknown) => err);
    expect(signInError(error)).toBe(expected);
  });
});
