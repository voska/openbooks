import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { getStoredToken, setStoredToken } from '../lib/api';
import { SignInPage } from './SignInPage';

vi.mock('../lib/appContext', () => ({ useApp: () => ({ signIn: vi.fn() }) }));

function renderCheckbox() {
  const html = renderToStaticMarkup(createElement(MemoryRouter, null, createElement(SignInPage)));
  const checkbox = html.match(/<input[^>]*type="checkbox"[^>]*>/)?.[0] ?? '';
  const helpId = checkbox.match(/aria-describedby="([^"]+)"/)?.[1];
  const help = helpId ? html.match(new RegExp(`id="${helpId}"[^>]*>([^<]+)<`))?.[1] : undefined;
  return { checkbox, help };
}

describe('SignInPage remember choice', () => {
  it('starts unchecked', () => {
    const { checkbox } = renderCheckbox();
    expect(checkbox).toContain('type="checkbox"');
    expect(checkbox).not.toMatch(/\schecked\b/);
  });

  it('describes what each choice does before the user signs in', () => {
    const { help } = renderCheckbox();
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
