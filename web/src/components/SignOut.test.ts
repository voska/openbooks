import { createElement, type ReactNode } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { App } from '../App';
import { Shell } from './Shell';

vi.mock('react-router-dom', async (importOriginal) => {
  const router = await importOriginal<typeof import('react-router-dom')>();
  return { ...router, BrowserRouter: router.MemoryRouter };
});

let localOwnerMode = false;
vi.mock('../lib/appContext', () => ({
  AppProvider: ({ children }: { children: ReactNode }) => children,
  getLastEntitySlug: () => null,
  useApp: () => ({
    actor: { label: 'Demo', role: 'owner' },
    localOwnerMode,
    entities: [],
    countsByEntity: {},
    verifyState: {},
    can: () => false,
    signOut: vi.fn(),
  }),
}));

// Render the open sheet inline because the server renderer has no portal target.
vi.mock('./BottomSheet', () => ({
  BottomSheet: ({ children }: { children: ReactNode }) => createElement('dialog', null, children),
}));

function moreSheet() {
  const html = renderToStaticMarkup(createElement(MemoryRouter, null, createElement(Shell)));
  const sheet = html.match(/<dialog>(.*?)<\/dialog>/s)?.[1] ?? '';
  expect(sheet).toContain('Theme');
  return sheet;
}

function noCompaniesCard() {
  const html = renderToStaticMarkup(createElement(App));
  expect(html).toContain('No companies yet');
  return html;
}

describe.each([
  { surface: 'More sheet', render: moreSheet },
  { surface: 'No companies yet', render: noCompaniesCard },
])('$surface', ({ render }) => {
  function buttonLabels() {
    return [...render().matchAll(/<button\b[^>]*>(.*?)<\/button>/gs)].map((match) =>
      match[1]!.replace(/<[^>]+>/g, '').trim(),
    );
  }

  it('offers a Sign out button in hosted mode', () => {
    localOwnerMode = false;
    expect(buttonLabels()).toContain('Sign out');
  });

  it('omits Sign out for the local owner', () => {
    localOwnerMode = true;
    expect(buttonLabels()).not.toContain('Sign out');
  });
});
