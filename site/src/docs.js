import './site.css';
import './docs.css';
import { initCopyButtons, initTabs, initTheme } from './chrome.js';

function escapeHtml(s) {
  return String(s || '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

/* ---------- Mobile Navigation Drawer (<dialog>) ---------- */

function initDrawer() {
  const drawer = document.getElementById('docs-drawer');
  const openBtn = document.getElementById('docs-menu-btn');
  const closeBtn = document.getElementById('docs-drawer-close');
  if (!drawer || !openBtn) return;

  const closeDrawer = () => {
    if (!drawer.open) return;
    drawer.setAttribute('data-closing', 'true');
    const prefersReduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    window.setTimeout(() => {
      drawer.removeAttribute('data-closing');
      drawer.close();
      openBtn.focus();
    }, prefersReduced ? 0 : 160);
  };

  openBtn.addEventListener('click', () => {
    drawer.showModal();
  });

  if (closeBtn) {
    closeBtn.addEventListener('click', closeDrawer);
  }

  drawer.addEventListener('click', (e) => {
    if (e.target === drawer) closeDrawer();
  });

  drawer.addEventListener('cancel', (e) => {
    e.preventDefault();
    closeDrawer();
  });
}

/* ---------- Right-Rail "On this page" Scrollspy ---------- */

function initScrollspy() {
  const tocLinks = Array.from(document.querySelectorAll('.docs-toc .toc-link'));
  if (tocLinks.length === 0) return;

  const targets = tocLinks
    .map((a) => {
      const id = (a.getAttribute('href') || '').replace(/^#/, '');
      const el = id ? document.getElementById(id) : null;
      return el ? { a, el, id } : null;
    })
    .filter(Boolean);

  if (targets.length === 0) return;

  const setActive = (id) => {
    for (const item of targets) {
      if (item.id === id) {
        item.a.setAttribute('aria-current', 'true');
      } else {
        item.a.removeAttribute('aria-current');
      }
    }
  };

  const updateFromScroll = () => {
    const offset = 112;
    let active = targets[0].id;
    if (window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 24) {
      active = targets[targets.length - 1].id;
    } else {
      for (const item of targets) {
        if (item.el.getBoundingClientRect().top <= offset) {
          active = item.id;
        }
      }
    }
    setActive(active);
  };

  let ticking = false;
  window.addEventListener(
    'scroll',
    () => {
      if (ticking) return;
      ticking = true;
      window.requestAnimationFrame(() => {
        ticking = false;
        updateFromScroll();
      });
    },
    { passive: true }
  );

  updateFromScroll();
}

/* ---------- Docs Search (Cmd+K / '/', punctuation-preserving exact ranking) ---------- */

const DEFAULT_SUGGESTIONS = [
  { t: 'Install', p: 'Start', h: '/docs/install/', s: 'Homebrew, Scoop, Docker, Helm, and source' },
  { t: 'CLI', p: 'Reference', h: '/docs/cli/', s: 'Every command, flag, and dry-run check' },
  { t: 'REST API', p: 'Connect', h: '/docs/rest/', s: 'OpenAPI 3.1 endpoints, auth, and curl examples' },
  { t: 'Exit codes and errors', p: 'Reference', h: '/docs/errors/', s: 'Fixed codes 0–10 and HTTP error mapping' },
  { t: 'Self-hosting', p: 'Run a server', h: '/docs/self-hosting/', s: 'Docker Compose, Kubernetes Helm, Postgres, S3' },
];

function scoreItem(item, rawQuery) {
  const q = rawQuery.trim().toLowerCase();
  if (!q) return 0;

  const ident = (item.i || '').toLowerCase();
  const title = (item.t || '').toLowerCase();
  const section = (item.s || '').toLowerCase();
  const body = (item.b || '').toLowerCase();

  // Exact identifier match (e.g., "--ui-css", "exit 9", "/v1/packs", "reveal-tin")
  if (ident === q || title === q) return 1000;
  // Identifier ends with exact segment (e.g., "reveal-tin" matches "counterparty reveal-tin")
  if (ident && (ident.endsWith(' ' + q) || ident.endsWith('/' + q) || ident.includes(q))) {
    // Prefer shorter/closer identifier matches
    return 860 - Math.min(200, ident.length - q.length);
  }
  // Exact phrase in title
  if (title.startsWith(q)) return 740 - Math.min(120, title.length - q.length);
  if (title.includes(q)) return 640 - Math.min(120, title.length - q.length);
  // Section heading match
  if (section.includes(q)) return 460;

  // Tokenized multi-word matching preserving punctuation (--flag, /v1/..., 9)
  const tokens = q.split(/\s+/).filter(Boolean);
  if (tokens.length > 1) {
    const haystack = `${ident} ${title} ${section} ${body}`;
    let matched = 0;
    let bonus = 0;
    for (const tok of tokens) {
      if (haystack.includes(tok)) {
        matched += 1;
        if (ident.includes(tok) || title.includes(tok)) bonus += 60;
      }
    }
    if (matched === tokens.length) return 320 + bonus;
  }

  // Body substring match
  if (body.includes(q)) return 200;
  return 0;
}

function initSearch() {
  const trigger = document.getElementById('docs-search-trigger');
  const dialog = document.getElementById('docs-search-dialog');
  const input = document.getElementById('docs-search-input');
  const resultsEl = document.getElementById('docs-search-results');
  const closeBtn = document.getElementById('docs-search-close');
  if (!trigger || !dialog || !input || !resultsEl) return;

  // Show platform shortcut hint
  const kbd = trigger.querySelector('.search-kbd');
  if (kbd && /Mac|iPhone|iPad/i.test(navigator.platform || '')) {
    kbd.textContent = '\u2318K';
  }

  let index = null;
  let loadState = 'idle'; // idle | loading | ready | error
  let activeIdx = 0;
  let currentMatches = [];

  const loadIndex = async () => {
    if (loadState === 'ready' || loadState === 'loading') return;
    loadState = 'loading';
    try {
      const res = await fetch('/docs/search-index.json');
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      index = await res.json();
      loadState = 'ready';
      renderResults(input.value);
    } catch {
      loadState = 'error';
      renderResults(input.value);
    }
  };

  const renderResults = (rawQuery) => {
    const q = String(rawQuery || '').trim();
    if (loadState === 'error') {
      currentMatches = [];
      resultsEl.innerHTML =
        `<div class="search-empty"><p>Search didn&rsquo;t load.</p>` +
        `<button type="button" id="docs-search-retry" class="btn-secondary">Retry</button></div>`;
      const retryBtn = document.getElementById('docs-search-retry');
      if (retryBtn) {
        retryBtn.addEventListener('click', () => {
          loadState = 'idle';
          void loadIndex();
        });
      }
      return;
    }

    if (!q) {
      currentMatches = DEFAULT_SUGGESTIONS;
      activeIdx = 0;
      resultsEl.innerHTML =
        `<div class="search-group-label">Start here</div>` +
        currentMatches
          .map(
            (m, i) =>
              `<a id="search-opt-${i}" class="search-item${i === 0 ? ' is-active' : ''}" role="option" aria-selected="${i === 0}" href="${escapeHtml(m.h)}">` +
              `<span class="search-item-title">${escapeHtml(m.t)}</span>` +
              `<span class="search-item-meta">${escapeHtml(m.s)}</span></a>`
          )
          .join('');
      input.setAttribute('aria-activedescendant', currentMatches.length ? 'search-opt-0' : '');
      return;
    }

    if (!index) {
      resultsEl.innerHTML = `<div class="search-empty"><p>Loading index&hellip;</p></div>`;
      input.setAttribute('aria-activedescendant', '');
      return;
    }

    const scored = [];
    for (const item of index) {
      const score = scoreItem(item, q);
      if (score > 0) scored.push({ item, score });
    }
    scored.sort((a, b) => b.score - a.score || a.item.t.length - b.item.t.length);
    currentMatches = scored.slice(0, 12).map((s) => s.item);
    activeIdx = 0;

    if (currentMatches.length === 0) {
      resultsEl.innerHTML =
        `<div class="search-empty"><p>No results for <code>${escapeHtml(q)}</code>.</p>` +
        `<a href="/docs/cli/">Browse the CLI reference &rarr;</a></div>`;
      input.setAttribute('aria-activedescendant', '');
      return;
    }

    resultsEl.innerHTML = currentMatches
      .map((m, i) => {
        const titleCls = m.c ? 'search-item-title search-item-code' : 'search-item-title';
        let meta = '';
        if (m.m) {
          meta = m.m;
        } else if (m.s && m.s !== 'Page' && m.s !== m.p) {
          meta = `${m.p} · ${m.s}`;
        } else {
          meta = m.p;
        }
        return (
          `<a id="search-opt-${i}" class="search-item${i === 0 ? ' is-active' : ''}" role="option" aria-selected="${i === 0}" href="${escapeHtml(m.h)}">` +
          `<span class="${titleCls}">${escapeHtml(m.t)}</span>` +
          `<span class="search-item-meta">${escapeHtml(meta)}</span></a>`
        );
      })
      .join('');
    input.setAttribute('aria-activedescendant', 'search-opt-0');
  };

  const syncActiveHighlight = () => {
    const items = Array.from(resultsEl.querySelectorAll('.search-item'));
    items.forEach((el, idx) => {
      const on = idx === activeIdx;
      el.classList.toggle('is-active', on);
      el.setAttribute('aria-selected', on ? 'true' : 'false');
      if (on) {
        el.scrollIntoView({ block: 'nearest' });
        input.setAttribute('aria-activedescendant', el.id);
      }
    });
  };

  const openSearch = () => {
    void loadIndex();
    if (!dialog.open) dialog.showModal();
    input.focus();
    input.select();
    renderResults(input.value);
  };

  const closeSearch = () => {
    if (dialog.open) dialog.close();
  };

  trigger.addEventListener('click', openSearch);
  trigger.addEventListener('focus', () => void loadIndex(), { once: true });
  if (closeBtn) closeBtn.addEventListener('click', closeSearch);

  dialog.addEventListener('click', (e) => {
    if (e.target === dialog) closeSearch();
  });

  input.addEventListener('input', () => renderResults(input.value));
  input.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown') {
      if (currentMatches.length === 0) return;
      e.preventDefault();
      activeIdx = (activeIdx + 1) % currentMatches.length;
      syncActiveHighlight();
    } else if (e.key === 'ArrowUp') {
      if (currentMatches.length === 0) return;
      e.preventDefault();
      activeIdx = (activeIdx - 1 + currentMatches.length) % currentMatches.length;
      syncActiveHighlight();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      closeSearch();
    } else if (e.key === 'Enter') {
      const target = currentMatches[activeIdx];
      if (target && target.h) {
        e.preventDefault();
        closeSearch();
        window.location.assign(target.h);
      }
    }
  });

  document.addEventListener('keydown', (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      if (dialog.open) closeSearch();
      else openSearch();
      return;
    }
    if (e.key === '/' && !e.metaKey && !e.ctrlKey && !e.altKey) {
      const tag = (document.activeElement?.tagName || '').toLowerCase();
      const editable = document.activeElement?.isContentEditable;
      if (tag === 'input' || tag === 'textarea' || tag === 'select' || editable) return;
      e.preventDefault();
      openSearch();
    }
  });
}

/* ---------- Live Skin Preview on /docs/interface/ ---------- */

function initSkinPreview() {
  const btn = document.getElementById('docs-skin-preview-btn');
  const note = document.getElementById('docs-skin-preview-note');
  if (!btn) return;

  let active = false;
  btn.addEventListener('click', () => {
    active = !active;
    if (active) {
      document.documentElement.setAttribute('data-skin-preview', 'espresso');
      btn.setAttribute('aria-pressed', 'true');
      btn.textContent = 'Reset default theme';
      if (note) note.textContent = 'Espresso brand.css accent tokens are live on this page.';
    } else {
      document.documentElement.removeAttribute('data-skin-preview');
      btn.setAttribute('aria-pressed', 'false');
      btn.textContent = 'Preview on this page';
      if (note) note.innerHTML = 'Applies the espresso-brown <code>brand.css</code> tokens live to these docs.';
    }
  });
}

/* ---------- Auto-open <details> endpoint when navigated via hash ---------- */

function openHashDetails() {
  const id = (window.location.hash || '').replace(/^#/, '');
  if (!id) return;
  const target = document.getElementById(id);
  if (target && target.tagName === 'DETAILS') {
    target.open = true;
  }
}

initTheme();
initCopyButtons();
initTabs();
initDrawer();
initScrollspy();
initSearch();
initSkinPreview();
openHashDetails();
window.addEventListener('hashchange', openHashDetails);
