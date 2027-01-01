// Shared chrome behaviors used by both the books.cash landing page and /docs/*.

const THEME_KEY = 'obk_site_theme';
const TAB_SYNC_PREFIX = 'obk_docs_tab_';

export function getActiveTheme() {
  return document.documentElement.getAttribute('data-theme') === 'dark' ? 'dark' : 'light';
}

export function applyTheme(theme, persist = false) {
  if (theme === 'dark') {
    document.documentElement.setAttribute('data-theme', 'dark');
  } else {
    document.documentElement.removeAttribute('data-theme');
  }
  if (persist) {
    try {
      localStorage.setItem(THEME_KEY, theme);
    } catch {
      // ignore storage errors
    }
  }

  document.querySelectorAll('source[data-light][data-dark]').forEach((srcEl) => {
    const target = theme === 'dark' ? srcEl.getAttribute('data-dark') : srcEl.getAttribute('data-light');
    if (target && srcEl.getAttribute('srcset') !== target) {
      srcEl.setAttribute('srcset', target);
    }
  });
  document.querySelectorAll('img[data-light][data-dark]').forEach((img) => {
    const target = theme === 'dark' ? img.getAttribute('data-dark') : img.getAttribute('data-light');
    if (target && img.getAttribute('src') !== target) {
      img.setAttribute('src', target);
    }
  });

  const btn = document.getElementById('theme-toggle');
  if (btn) {
    const nextLabel = theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme';
    btn.setAttribute('aria-label', nextLabel);
    btn.setAttribute('title', nextLabel);
    btn.setAttribute('data-mode', theme);
    const sun = btn.querySelector('[data-icon="sun"]');
    const moon = btn.querySelector('[data-icon="moon"]');
    if (sun) sun.style.display = theme === 'dark' ? 'block' : 'none';
    if (moon) moon.style.display = theme === 'dark' ? 'none' : 'block';
  }
}

export function initTheme() {
  applyTheme(getActiveTheme(), false);
  const btn = document.getElementById('theme-toggle');
  if (btn) {
    btn.addEventListener('click', () => {
      applyTheme(getActiveTheme() === 'dark' ? 'light' : 'dark', true);
    });
  }
}

export function initCopyButtons() {
  document.querySelectorAll('[data-copy-target], [data-copy-text]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      let text = btn.getAttribute('data-copy-text') || '';
      const targetId = btn.getAttribute('data-copy-target');
      if (targetId) {
        const el = document.getElementById(targetId);
        if (el) text = (el.textContent || '').trim();
      }
      if (!text) return;
      try {
        await navigator.clipboard.writeText(text);
      } catch {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        document.execCommand('copy');
        ta.remove();
      }
      const prev = btn.textContent;
      btn.textContent = 'Copied';
      window.setTimeout(() => {
        btn.textContent = prev;
      }, 1400);
    });
  });
}

export function initTabs() {
  const groups = Array.from(document.querySelectorAll('[data-tabs]'));

  const activateInGroup = (group, nextTab) => {
    const tabs = Array.from(group.querySelectorAll('[role="tab"]'));
    const panels = Array.from(group.querySelectorAll('[role="tabpanel"]'));
    const targetId = nextTab.getAttribute('aria-controls');
    tabs.forEach((t) => {
      const selected = t === nextTab;
      t.setAttribute('aria-selected', selected ? 'true' : 'false');
      t.setAttribute('tabindex', selected ? '0' : '-1');
    });
    panels.forEach((p) => {
      p.hidden = p.id !== targetId;
    });
  };

  const syncByKey = (syncGroup, key, originGroup) => {
    if (!syncGroup || !key) return;
    try {
      localStorage.setItem(TAB_SYNC_PREFIX + syncGroup, key);
    } catch {
      // ignore storage errors
    }
    for (const g of groups) {
      if (g === originGroup || g.getAttribute('data-sync-group') !== syncGroup) continue;
      const match = g.querySelector(`[role="tab"][data-tab-key="${CSS.escape(key)}"]`);
      if (match) activateInGroup(g, match);
    }
  };

  for (const group of groups) {
    const syncGroup = group.getAttribute('data-sync-group');
    const tabs = Array.from(group.querySelectorAll('[role="tab"]'));

    if (syncGroup) {
      try {
        const saved = localStorage.getItem(TAB_SYNC_PREFIX + syncGroup);
        if (saved) {
          const match = group.querySelector(`[role="tab"][data-tab-key="${CSS.escape(saved)}"]`);
          if (match) activateInGroup(group, match);
        }
      } catch {
        // ignore storage errors
      }
    }

    tabs.forEach((tab, idx) => {
      const choose = (focusNext) => {
        activateInGroup(group, tab);
        if (focusNext) tab.focus();
        syncByKey(syncGroup, tab.getAttribute('data-tab-key'), group);
      };

      tab.addEventListener('click', () => choose(false));
      tab.addEventListener('keydown', (e) => {
        let next = null;
        if (e.key === 'ArrowRight') next = tabs[(idx + 1) % tabs.length];
        else if (e.key === 'ArrowLeft') next = tabs[(idx - 1 + tabs.length) % tabs.length];
        else if (e.key === 'Home') next = tabs[0];
        else if (e.key === 'End') next = tabs[tabs.length - 1];
        if (!next) return;
        e.preventDefault();
        activateInGroup(group, next);
        next.focus();
        syncByKey(syncGroup, next.getAttribute('data-tab-key'), group);
      });
    });
  }
}
