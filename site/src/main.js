import './site.css';

/* ---------- Theme Toggle (syncs <html data-theme> + light/dark product screenshots) ---------- */

const THEME_KEY = 'obk_site_theme';

function getActiveTheme() {
  return document.documentElement.getAttribute('data-theme') === 'dark' ? 'dark' : 'light';
}

function applyTheme(theme, persist = false) {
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
  // Swap all theme-reactive <picture> sources and <img> shots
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

function initTheme() {
  applyTheme(getActiveTheme(), false);
  const btn = document.getElementById('theme-toggle');
  if (btn) {
    btn.addEventListener('click', () => {
      applyTheme(getActiveTheme() === 'dark' ? 'light' : 'dark', true);
    });
  }
}

/* ---------- Copy Buttons (44px accessible, always visible without hover) ---------- */

function initCopyButtons() {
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

/* ---------- Accessible Plain Underlined Tabs ---------- */

function initTabs() {
  document.querySelectorAll('[data-tabs]').forEach((group) => {
    const tabs = Array.from(group.querySelectorAll('[role="tab"]'));
    const panels = Array.from(group.querySelectorAll('[role="tabpanel"]'));

    const activate = (nextTab) => {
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

    tabs.forEach((tab, idx) => {
      tab.addEventListener('click', () => activate(tab));
      tab.addEventListener('keydown', (e) => {
        if (e.key === 'ArrowRight') {
          e.preventDefault();
          const next = tabs[(idx + 1) % tabs.length];
          activate(next);
          next.focus();
        } else if (e.key === 'ArrowLeft') {
          e.preventDefault();
          const prev = tabs[(idx - 1 + tabs.length) % tabs.length];
          activate(prev);
          prev.focus();
        } else if (e.key === 'Home') {
          e.preventDefault();
          activate(tabs[0]);
          tabs[0].focus();
        } else if (e.key === 'End') {
          e.preventDefault();
          activate(tabs[tabs.length - 1]);
          tabs[tabs.length - 1].focus();
        }
      });
    });
  });
}

/* ---------- Integer-Only Interactive "Try to break it" Entry Demo ---------- */

function parseCents(raw) {
  const clean = String(raw || '').replace(/[$,\s]/g, '');
  if (!/^\d*(\.\d{0,2})?$/.test(clean) || clean === '' || clean === '.') {
    return null;
  }
  const [wholeStr = '0', fracStr = ''] = clean.split('.');
  const whole = parseInt(wholeStr || '0', 10);
  const frac = parseInt((fracStr + '00').slice(0, 2), 10);
  if (!Number.isSafeInteger(whole) || !Number.isSafeInteger(frac)) return null;
  return whole * 100 + frac;
}

function formatCentsPlain(cents) {
  const neg = cents < 0;
  const abs = Math.abs(cents);
  const whole = Math.floor(abs / 100);
  const frac = String(abs % 100).padStart(2, '0');
  return `${neg ? '-' : ''}${whole}.${frac}`;
}

function formatCentsUSD(cents) {
  const neg = cents < 0;
  const abs = Math.abs(cents);
  const whole = Math.floor(abs / 100).toLocaleString('en-US');
  const frac = String(abs % 100).padStart(2, '0');
  return `${neg ? '\u2212' : ''}$${whole}.${frac}`;
}

function escapeHtml(s) {
  return s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

function initEntryDemo() {
  const debitInput = document.getElementById('demo-debit');
  const creditInput = document.getElementById('demo-credit');
  const debitWrap = document.getElementById('demo-debit-wrap');
  const creditWrap = document.getElementById('demo-credit-wrap');
  const totalDebitEl = document.getElementById('demo-total-debit');
  const totalCreditEl = document.getElementById('demo-total-credit');
  const totalRow = document.getElementById('demo-total-row');
  const statusEl = document.getElementById('demo-tie-status');
  const statusText = document.getElementById('demo-tie-text');
  const actionBtn = document.getElementById('demo-action-btn');
  const resetBtn = document.getElementById('demo-reset-btn');
  const terminalEl = document.getElementById('demo-terminal-pre');
  const liveEl = document.getElementById('demo-aria-live');

  if (!debitInput || !creditInput || !actionBtn || !terminalEl) return;

  let posted = false;
  let postedCents = 275000;
  let lastAction = 'idle'; // idle | unbalanced_error | posted | edit_refused

  const cmdString = (drCents, crCents) =>
    `$ books entry post \\\n` +
    `  --date 2026-12-29 \\\n` +
    `  --desc "December legal retainer" \\\n` +
    `  --debit 6300:${formatCentsPlain(drCents)} \\\n` +
    `  --credit 2000:${formatCentsPlain(crCents)}`;

  const render = () => {
    const drCents = parseCents(debitInput.value);
    const crCents = parseCents(creditInput.value);
    const drValid = drCents !== null && drCents > 0;
    const crValid = crCents !== null && crCents > 0;
    const dr = drCents ?? 0;
    const cr = crCents ?? 0;
    const diff = Math.abs(dr - cr);
    const balanced = drValid && crValid && dr === cr;

    if (totalDebitEl) totalDebitEl.textContent = formatCentsUSD(dr);
    if (totalCreditEl) totalCreditEl.textContent = formatCentsUSD(cr);
    if (totalRow) totalRow.setAttribute('data-balanced', balanced ? 'true' : 'false');

    if (statusEl && statusText) {
      statusEl.setAttribute('data-state', balanced ? 'balanced' : 'unbalanced');
      if (!drValid || !crValid) {
        statusText.textContent = 'Enter a positive amount';
      } else if (balanced) {
        statusText.textContent = posted ? 'Posted · Immutable' : 'Balanced';
      } else {
        statusText.textContent = `Out by ${formatCentsUSD(diff)}`;
      }
    }

    debitInput.disabled = posted;
    creditInput.disabled = posted;
    if (debitWrap) debitWrap.setAttribute('data-locked', posted ? 'true' : 'false');
    if (creditWrap) creditWrap.setAttribute('data-locked', posted ? 'true' : 'false');

    actionBtn.disabled = !posted && (!drValid || !crValid);
    actionBtn.textContent = posted ? 'Now try to edit it' : 'Post entry';
    if (resetBtn) resetBtn.hidden = !posted && dr === 275000 && cr === 275000 && lastAction === 'idle';

    // Render terminal panel cleanly using exact OpenBooks CLI & SQLite trigger output
    const cmdHtml = escapeHtml(cmdString(dr, cr));
    if (lastAction === 'unbalanced_error') {
      const errMsg = `error: unbalanced_entry: debits (${formatCentsPlain(dr)} USD) != credits (${formatCentsPlain(cr)} USD) (hint: Ensure total debits strictly equal total credits before posting.)`;
      terminalEl.innerHTML =
        `${cmdHtml}\n\n` +
        `<span class="code-err">${escapeHtml(errMsg)}</span>\n` +
        `<span class="code-comment">exit 9</span>`;
    } else if (lastAction === 'posted') {
      const amt = `${formatCentsPlain(postedCents)} USD`;
      const colW = Math.max(11, amt.length);
      const pad = (s) => s.padEnd(colW, ' ');
      const blank = ' '.repeat(colW);
      const header = `LINE  CODE  ACCOUNT                    ${pad('DEBIT')}  ${pad('CREDIT')}  ${pad('NATIVE')}  FX RATE`;
      const row1 = `1     6300  Legal & Professional Fees  ${pad(amt)}  ${blank}  ${pad(amt)}  1.0`;
      const row2 = `2     2000  Accounts Payable           ${blank}  ${pad(amt)}  ${pad(amt)}  1.0`;
      terminalEl.innerHTML =
        `${escapeHtml(cmdString(postedCents, postedCents))}\n\n` +
        `<span class="code-table-wrap">` +
        `<span class="code-out code-table-scroll" tabindex="0" role="region" aria-label="Posted journal entry output; scroll horizontally to see credit and native columns">` +
        `${escapeHtml(header)}\n${escapeHtml(row1)}\n${escapeHtml(row2)}` +
        `</span></span>`;
    } else if (lastAction === 'edit_refused') {
      const attemptMinor = Math.max(100, postedCents - 25000);
      terminalEl.innerHTML =
        `$ sqlite3 ./northwind/books.db &lt;&lt;'SQL'\n` +
        `UPDATE journal_lines\n` +
        `SET functional_amount_minor = ${attemptMinor}\n` +
        `WHERE journal_entry_id = '01MB6AMS1E01P2TDD5VPV7K8QK' AND line_no = 2;\n` +
        `SQL\n\n` +
        `<span class="code-err">Error near line 1: invariant: posted journal line financial fields are immutable</span>`;
    } else {
      const hint = !drValid || !crValid
        ? '# Enter a positive amount on both lines'
        : balanced
          ? '# Ready to post — debits equal credits'
          : `# Out by ${formatCentsUSD(diff)} — try posting it`;
      terminalEl.innerHTML =
        `${cmdHtml}\n\n` +
        `<span class="code-comment">${escapeHtml(hint)}</span>`;
    }
  };

  const onInputChange = () => {
    if (posted) return;
    lastAction = 'idle';
    render();
  };

  const onInputKeydown = (e) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      if (!actionBtn.disabled) actionBtn.click();
    }
  };

  debitInput.addEventListener('input', onInputChange);
  creditInput.addEventListener('input', onInputChange);
  debitInput.addEventListener('keydown', onInputKeydown);
  creditInput.addEventListener('keydown', onInputKeydown);

  actionBtn.addEventListener('click', () => {
    if (posted) {
      lastAction = 'edit_refused';
      render();
      if (liveEl) {
        liveEl.textContent = 'Edit refused by database trigger: invariant: posted journal line financial fields are immutable.';
      }
      return;
    }

    const drCents = parseCents(debitInput.value);
    const crCents = parseCents(creditInput.value);
    if (drCents === null || crCents === null || drCents <= 0 || crCents <= 0) {
      return;
    }
    if (drCents !== crCents) {
      lastAction = 'unbalanced_error';
      render();
      if (liveEl) {
        const diff = Math.abs(drCents - crCents);
        liveEl.textContent = `Posting rejected with exit 9: entry is out by ${formatCentsUSD(diff)}.`;
      }
      return;
    }

    posted = true;
    postedCents = drCents;
    lastAction = 'posted';
    render();
    actionBtn.focus();
    if (liveEl) {
      liveEl.textContent = `Entry posted for ${formatCentsUSD(postedCents)} and locked against edits.`;
    }
  });

  if (resetBtn) {
    resetBtn.addEventListener('click', () => {
      posted = false;
      postedCents = 275000;
      lastAction = 'idle';
      debitInput.value = '2750.00';
      creditInput.value = '2750.00';
      render();
      debitInput.focus();
      if (liveEl) liveEl.textContent = 'Demo reset to balanced $2,750.00 entry.';
    });
  }

  render();
}

initTheme();
initCopyButtons();
initTabs();
initEntryDemo();
