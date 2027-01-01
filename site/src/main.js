import './site.css';
import { initCopyButtons, initTabs, initTheme } from './chrome.js';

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
