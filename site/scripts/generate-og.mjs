// Reproducible generator for all 18 books.cash Open Graph social cards (1200x630 PNG).
// Uses local @fontsource-variable Figtree + Spline Sans Mono fonts and agent-browser Chromium.
//
// Usage: node scripts/generate-og.mjs

import { execFile, execFileSync } from 'node:child_process';
import { promisify } from 'node:util';
import { createServer } from 'node:http';
import { mkdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { FLAT_NAV } from '../docs-src/nav.js';
import { parseFrontmatter } from '../docs-src/markdown.js';
import { escapeHtml } from '../docs-src/highlight.js';

const execFileAsync = promisify(execFile);

const __dirname = dirname(fileURLToPath(import.meta.url));
const SITE_DIR = resolve(__dirname, '..');
const PAGES_DIR = resolve(SITE_DIR, 'docs-src/pages');
const OUT_DIR = resolve(SITE_DIR, 'public/og');
const SESSION = `obk-og-${process.pid}`;

const FIGTREE_LATIN = resolve(
  SITE_DIR,
  'node_modules/@fontsource-variable/figtree/files/figtree-latin-wght-normal.woff2'
);
const SPLINE_LATIN = resolve(
  SITE_DIR,
  'node_modules/@fontsource-variable/spline-sans-mono/files/spline-sans-mono-latin-wght-normal.woff2'
);

const SHARED_CSS = `
@font-face {
  font-family: 'Figtree Variable';
  font-style: normal;
  font-display: block;
  font-weight: 300 900;
  src: url('/fonts/figtree.woff2') format('woff2-variations');
}
@font-face {
  font-family: 'Spline Sans Mono Variable';
  font-style: normal;
  font-display: block;
  font-weight: 300 700;
  src: url('/fonts/spline-mono.woff2') format('woff2-variations');
}
*, *::before, *::after { box-sizing: border-box; }
html, body {
  margin: 0;
  padding: 0;
  width: 1200px;
  height: 630px;
  overflow: hidden;
  background: #F4F6F7;
  color: #12202A;
  font-family: 'Figtree Variable', system-ui, sans-serif;
  font-synthesis: none;
  text-rendering: optimizeLegibility;
  -webkit-font-smoothing: antialiased;
}
.card {
  position: relative;
  width: 1200px;
  height: 630px;
  padding: 80px 80px 100px 80px;
  background: #F4F6F7;
}
.brand-row {
  position: absolute;
  top: 80px;
  left: 80px;
  right: 80px;
  height: 44px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
}
.brand-left {
  display: inline-flex;
  align-items: center;
  gap: 14px;
  flex-shrink: 0;
}
.wordmark {
  font-family: 'Figtree Variable', system-ui, sans-serif;
  font-size: 36px;
  line-height: 44px;
  font-weight: 600;
  letter-spacing: -0.01em;
  color: #12202A;
}
.address {
  font-family: 'Spline Sans Mono Variable', ui-monospace, monospace;
  font-size: 36px;
  line-height: 44px;
  font-weight: 400;
  color: #46555F;
  white-space: nowrap;
  text-align: right;
}

/* Homepage Card */
.home-headline {
  position: absolute;
  top: 156px;
  left: 80px;
  right: 80px;
  margin: 0;
  font-size: 96px;
  line-height: 96px;
  font-weight: 600;
  letter-spacing: -0.03em;
  color: #12202A;
}
.home-support {
  position: absolute;
  top: 372px;
  left: 80px;
  right: 80px;
  margin: 0;
  font-size: 36px;
  line-height: 48px;
  font-weight: 400;
  color: #46555F;
}
.total-row {
  position: absolute;
  top: 452px;
  left: 80px;
  width: 1040px;
  height: 78px;
  border-top: 3px solid #12202A;
  border-bottom: 9px double #12202A;
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.tie-left {
  display: inline-flex;
  align-items: center;
  gap: 14px;
  font-size: 36px;
  line-height: 44px;
  font-weight: 500;
  color: #2F6B1F;
}
.tie-right {
  display: inline-flex;
  align-items: baseline;
  gap: 64px;
  font-size: 36px;
  line-height: 44px;
  font-variant-numeric: tabular-nums lining-nums;
}
.tie-col {
  display: inline-flex;
  align-items: baseline;
  gap: 14px;
}
.tie-lbl {
  font-weight: 400;
  color: #46555F;
}
.tie-val {
  font-weight: 600;
  color: #12202A;
}

/* Docs Card (title bottom-anchored at y=458, grows upward) */
.docs-title {
  position: absolute;
  bottom: 172px; /* 630 - 458 = 172 */
  left: 80px;
  right: 80px;
  margin: 0;
  font-size: 96px;
  line-height: 96px;
  font-weight: 600;
  letter-spacing: -0.03em;
  color: #12202A;
  text-wrap: balance;
}
.docs-summary {
  position: absolute;
  top: 482px;
  left: 80px;
  right: 80px;
  margin: 0;
  font-size: 36px;
  line-height: 48px;
  font-weight: 400;
  color: #46555F;
  white-space: nowrap;
}
`;

// Cropped viewBox 1 1 14 14 so the Lagoon rounded square's left edge sits at exact x=80
const BRAND_MARK_SVG = `<svg width="44" height="44" viewBox="1 1 14 14" fill="none" xmlns="http://www.w3.org/2000/svg">
  <rect x="1" y="1" width="14" height="14" rx="4" fill="#086A84"/>
  <rect x="4" y="5.25" width="8" height="2" rx="1" fill="#FFFFFF"/>
  <rect x="4" y="8.75" width="8" height="2" rx="1" fill="#FFFFFF"/>
</svg>`;

const TIE_MARK_SVG = `<svg width="36" height="36" viewBox="0 0 16 16" fill="#2F6B1F" xmlns="http://www.w3.org/2000/svg">
  <rect x="2.5" y="4.75" width="11" height="2.25" rx="1.125"/>
  <rect x="2.5" y="9" width="11" height="2.25" rx="1.125"/>
</svg>`;

function renderHomeCardHtml() {
  return `<!doctype html>
<html lang="en">
<head><meta charset="UTF-8"><style>${SHARED_CSS}</style></head>
<body>
  <div class="card">
    <div class="brand-row">
      <div class="brand-left">${BRAND_MARK_SVG}<span class="wordmark">OpenBooks</span></div>
      <div class="address">books.cash</div>
    </div>
    <h1 class="home-headline">Self-hosted accounting<br>that has to balance.</h1>
    <p class="home-support">Double-entry on SQLite or PostgreSQL. CLI, REST, MCP.</p>
    <div class="total-row">
      <div class="tie-left">${TIE_MARK_SVG}<span>Balanced</span></div>
      <div class="tie-right">
        <span class="tie-col"><span class="tie-lbl">Dr</span><span class="tie-val">$2,750.00</span></span>
        <span class="tie-col"><span class="tie-lbl">Cr</span><span class="tie-val">$2,750.00</span></span>
      </div>
    </div>
  </div>
</body>
</html>`;
}

function renderDocsCardHtml({ address, title, summary }) {
  return `<!doctype html>
<html lang="en">
<head><meta charset="UTF-8"><style>${SHARED_CSS}</style></head>
<body>
  <div class="card">
    <div class="brand-row">
      <div class="brand-left">${BRAND_MARK_SVG}<span class="wordmark">OpenBooks</span></div>
      <div class="address">${escapeHtml(address)}</div>
    </div>
    <h1 class="docs-title">${escapeHtml(title)}</h1>
    <p class="docs-summary">${escapeHtml(summary)}</p>
  </div>
</body>
</html>`;
}

function collectCards() {
  const cards = [
    {
      name: 'home',
      outFile: 'home.png',
      html: renderHomeCardHtml(),
    },
  ];
  for (const item of FLAT_NAV) {
    const raw = readFileSync(resolve(PAGES_DIR, item.file), 'utf8');
    const { meta } = parseFrontmatter(raw);
    const title = meta.title || item.title;
    const summary = meta.card || '';
    if (!summary) throw new Error(`Missing card: frontmatter in ${item.file}`);
    const address = item.slug ? `books.cash/docs/${item.slug}/` : 'books.cash/docs/';
    const outFile = item.slug ? `docs-${item.slug}.png` : 'docs.png';
    cards.push({
      name: item.slug || 'docs',
      outFile,
      html: renderDocsCardHtml({ address, title, summary }),
    });
  }
  return cards;
}

async function runBrowser(args) {
  const { stdout } = await execFileAsync('agent-browser', ['--session', SESSION, ...args], {
    encoding: 'utf8',
    maxBuffer: 4 * 1024 * 1024,
  });
  return stdout;
}

async function main() {
  mkdirSync(OUT_DIR, { recursive: true });
  const cards = collectCards();
  const byRoute = new Map(cards.map((c) => [`/card/${c.name}`, c.html]));
  const figtreeBuf = readFileSync(FIGTREE_LATIN);
  const splineBuf = readFileSync(SPLINE_LATIN);

  const server = createServer((req, res) => {
    const url = (req.url || '/').split('?')[0];
    if (url === '/fonts/figtree.woff2') {
      res.writeHead(200, { 'Content-Type': 'font/woff2' });
      res.end(figtreeBuf);
      return;
    }
    if (url === '/fonts/spline-mono.woff2') {
      res.writeHead(200, { 'Content-Type': 'font/woff2' });
      res.end(splineBuf);
      return;
    }
    if (byRoute.has(url)) {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(byRoute.get(url));
      return;
    }
    res.writeHead(404);
    res.end('Not found');
  });

  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  const { port } = server.address();
  const baseUrl = `http://127.0.0.1:${port}`;

  try {
    await runBrowser(['set', 'viewport', '1200', '630']);
    for (const card of cards) {
      const outPath = resolve(OUT_DIR, card.outFile);
      await runBrowser(['open', `${baseUrl}/card/${card.name}`]);
      await runBrowser(['wait', '--fn', 'document.fonts.status === "loaded"']);
      // Measure text boxes so we catch any overflow or 3-line wrap immediately
      const metricsRaw = await runBrowser([
        'eval',
        'JSON.stringify({titleRect: document.querySelector("h1")?.getBoundingClientRect(), summaryRect: document.querySelector(".docs-summary,.home-support")?.getBoundingClientRect(), addrRect: document.querySelector(".address")?.getBoundingClientRect(), brandRect: document.querySelector(".brand-left")?.getBoundingClientRect(), titleScrollW: document.querySelector("h1")?.scrollWidth, summaryScrollW: document.querySelector(".docs-summary,.home-support")?.scrollWidth})',
      ]);
      await runBrowser(['screenshot', outPath]);
      // Ensure exact 1200x630 (in case HiDPI DPR=2 doubled pixels) and strip metadata for tiny PNG
      const dims = execFileSync('magick', ['identify', '-format', '%wx%h', outPath], {
        encoding: 'utf8',
      }).trim();
      if (dims !== '1200x630') {
        execFileSync('magick', [outPath, '-resize', '1200x630!', '-strip', outPath]);
      } else {
        execFileSync('magick', [outPath, '-strip', outPath]);
      }
      const sz = statSync(outPath).size;
      const m = JSON.parse(JSON.parse(metricsRaw));
      const lines = m.titleRect ? Math.round(m.titleRect.height / 96) : 0;
      const addrOverlap = m.brandRect && m.addrRect ? m.addrRect.left - m.brandRect.right : 999;
      const summaryOverflow = m.summaryScrollW ? m.summaryScrollW - 1040 : 0;
      const titleTop = m.titleRect ? Math.round(m.titleRect.top) : 0;
      console.log(
        `${card.outFile.padEnd(28)} ${String(Math.round(sz / 1024)).padStart(3)} KB | lines=${lines} titleTop=${titleTop} addrGap=${Math.round(addrOverlap)}px summaryOver=${Math.round(summaryOverflow)}px`
      );
    }
  } finally {
    try {
      await runBrowser(['close']);
    } catch {
      // ignore close errors
    }
    server.close();
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
