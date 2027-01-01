import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { getStoredToken, setStoredToken } from '../lib/api';
import { SignInPage } from './SignInPage';

vi.mock('../lib/appContext', () => ({
  useApp: () => ({
    authConfig: {
      setup_required: false,
      password_enabled: true,
      oidc_enabled: true,
      oidc_display_name: 'Google',
      oidc_login_url: '/v1/auth/oidc/start',
      proxy_auth_enabled: false,
      scim_enabled: false,
      local_owner_mode: false,
    },
    signIn: vi.fn(),
    signInWithPassword: vi.fn(),
  }),
}));

function renderCheckbox(initialEntry: string) {
  const html = renderToStaticMarkup(
    createElement(MemoryRouter, { initialEntries: [initialEntry] }, createElement(SignInPage)),
  );
  const checkbox = html.match(/<input[^>]*type="checkbox"[^>]*>/)?.[0] ?? '';
  const helpId = checkbox.match(/aria-describedby="([^"]+)"/)?.[1];
  const help = helpId ? html.match(new RegExp(`id="${helpId}"[^>]*>([^<]+)<`))?.[1] : undefined;
  return { html, checkbox, help };
}

describe('SignInPage', () => {
  it('renders SSO link and password form on /sign-in with unchecked keep-signed-in choice', () => {
    const { html, checkbox, help } = renderCheckbox('/sign-in');
    expect(html).toContain('Sign in to OpenBooks');
    expect(html).toContain('href="/v1/auth/oidc/start"');
    expect(html).toContain('Continue with Google');
    expect(html).toContain('Sign in with an API key');
    expect(checkbox).toContain('type="checkbox"');
    expect(checkbox).not.toMatch(/\schecked\b/);
    expect(help).toMatch(/shared computer/i);
  });

  it('renders the API key remember choice unchecked on /sign-in?method=key', () => {
    const { html, checkbox, help } = renderCheckbox('/sign-in?method=key');
    expect(html).toContain('Back to sign in');
    expect(checkbox).toContain('type="checkbox"');
    expect(checkbox).not.toMatch(/\schecked\b/);
    expect(help).toMatch(/until you sign out/i);
    expect(help).toMatch(/shared computer/i);
    expect(help).toMatch(/each new tab/i);
  });
});

function memoryStorage(): Storage {
  const items = new Map<string, string>();
  return {
    get length() {
      return items.size;
    },
    clear: () => items.clear(),
    getItem: (key) => items.get(key) ?? null,
    key: (index) => [...items.keys()][index] ?? null,
    removeItem: (key) => void items.delete(key),
    setItem: (key, value) => void items.set(key, value),
  };
}

/** An independent tab: its own sessionStorage, the browser's shared localStorage. */
function openTab(browser: Storage) {
  vi.stubGlobal('localStorage', browser);
  vi.stubGlobal('sessionStorage', memoryStorage());
}

describe('stored sign-in', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('keeps an unremembered token in its own tab only', () => {
    const browser = memoryStorage();
    openTab(browser);
    setStoredToken('fictional-token', false);
    expect(getStoredToken()).toBe('fictional-token');
    openTab(browser);
    expect(getStoredToken()).toBeNull();
  });

  it('reads a remembered token in a new tab until sign-out clears it', () => {
    const browser = memoryStorage();
    openTab(browser);
    setStoredToken('fictional-token', true);
    openTab(browser);
    expect(getStoredToken()).toBe('fictional-token');
    setStoredToken(null);
    openTab(browser);
    expect(getStoredToken()).toBeNull();
  });
});
