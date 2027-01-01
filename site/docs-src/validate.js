// Strict build-time docs & SEO/OG/GEO validation:
// - nav.js <-> pages/*.md parity
// - duplicate heading IDs
// - broken internal /docs/* links and #anchors
// - books CLI commands and flags verified against site/data/cli.json
// - SEO/OG/GEO gates: titles, descriptions, card summaries, OG PNGs (<300 KB),
//   raster favicons, robots.txt, sitemap.xml, valid JSON-LD, and llms.txt shape.

import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { resolve } from 'node:path';
import { FLAT_NAV } from './nav.js';
import { flattenCLILeaves } from './reference.js';
import { getDocsPageTitle } from './layout.js';
import { SITE_ORIGIN, ogImagePathForDocs } from './seo.js';

const MAX_TITLE_CHARS = 60;
const MIN_DESC_CHARS = 70;
const MAX_DESC_CHARS = 160;
const MAX_CARD_CHARS = 52;
const MAX_OG_BYTES = 300 * 1024; // WhatsApp strict link-preview limit

function buildCLILookup(cliData) {
  const globalFlags = new Set((cliData.flags || []).map((f) => f.name));
  // Include Kong flag aliases documented in cli.go
  for (const a of ['--help', '--machine', '--tsv', '--fields', '--yes', '--no-seed-chart']) {
    globalFlags.add(a);
  }
  const commands = new Map();
  for (const leaf of flattenCLILeaves(cliData, [])) {
    const own = new Set(globalFlags);
    for (const f of leaf.node.flags || []) {
      own.add(f.name);
      // Kong boolean flags also allow --no-<flag>
      if (f.name.startsWith('--')) {
        own.add('--no-' + f.name.slice(2));
      }
    }
    commands.set(leaf.path, own);
  }
  return { commands, globalFlags };
}

function tokenizeBashCommand(line) {
  const tokens = [];
  let cur = '';
  let quote = null;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (quote) {
      if (ch === '\\' && quote === '"' && i + 1 < line.length) {
        cur += line[++i];
      } else if (ch === quote) {
        quote = null;
      } else {
        cur += ch;
      }
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      continue;
    }
    if (/\s/.test(ch)) {
      if (cur) {
        tokens.push(cur);
        cur = '';
      }
      continue;
    }
    cur += ch;
  }
  if (cur) tokens.push(cur);
  return tokens;
}

function extractBookInvocations(bashText) {
  // Join backslash line continuations
  const joined = bashText.replace(/\\\r?\n\s*/g, ' ');
  const out = [];
  for (let rawLine of joined.split(/\r?\n/)) {
    rawLine = rawLine.trim();
    if (!rawLine || rawLine.startsWith('#')) continue;
    // Strip leading assignment like ATT=$(books ...) or docker compose exec books books ...
    const subMatch = rawLine.match(/\$\(([^)]+)\)/);
    if (subMatch && subMatch[1].trim().startsWith('books ')) {
      rawLine = subMatch[1].trim();
    }
    const execIdx = rawLine.indexOf('docker compose exec books books ');
    if (execIdx >= 0) {
      rawLine = rawLine.slice(execIdx + 'docker compose exec books '.length);
    }
    if (rawLine.startsWith('./bin/books ')) {
      rawLine = rawLine.slice('./bin/'.length);
    }
    if (!rawLine.startsWith('books ')) continue;
    // Cut at pipe / redirect / && / ; / # comment
    const cut = rawLine.split(/\s*(?:\||&&|;|#|>)\s*/)[0];
    out.push(cut.trim());
  }
  return out;
}

function validateOgImage(publicDir, ogPath, label, errors) {
  const rel = ogPath.replace(/^\//, '');
  const full = resolve(publicDir, rel);
  if (!existsSync(full)) {
    errors.push(`${label}: missing Open Graph image at public/${rel}`);
    return;
  }
  const sz = statSync(full).size;
  if (sz === 0) {
    errors.push(`${label}: Open Graph image public/${rel} is empty`);
  } else if (sz > MAX_OG_BYTES) {
    errors.push(
      `${label}: Open Graph image public/${rel} is ${Math.round(sz / 1024)} KB (must be <= 300 KB for WhatsApp)`
    );
  }
}

export function validateDocs({ siteDir, pagesDir, pages, cliData, llmsTxt, sitemapXml, homeJsonLd }) {
  const errors = [];

  // 1. Check every .md file in pagesDir is registered in nav.js
  const diskFiles = new Set(readdirSync(pagesDir).filter((f) => f.endsWith('.md')));
  const navFiles = new Set(FLAT_NAV.map((i) => i.file));
  for (const f of diskFiles) {
    if (!navFiles.has(f)) {
      errors.push(`Page file "${f}" exists in docs-src/pages/ but is missing from nav.js`);
    }
  }
  for (const f of navFiles) {
    if (!diskFiles.has(f)) {
      errors.push(`Page "${f}" is listed in nav.js but missing from docs-src/pages/`);
    }
  }

  // Build map of page href -> headings Set
  const pageByHref = new Map();
  for (const p of pages) {
    pageByHref.set(p.href, p);
    if (p.duplicateHeadings.length > 0) {
      errors.push(`${p.href}: duplicate heading IDs: ${p.duplicateHeadings.join(', ')}`);
    }
  }

  // 2. Check internal /docs/... links and #anchors
  for (const p of pages) {
    for (const rawHref of p.internalLinks) {
      if (rawHref.startsWith('#')) {
        const anchor = rawHref.slice(1);
        if (!p.headings.has(anchor)) {
          errors.push(`${p.href}: broken local anchor "${rawHref}"`);
        }
        continue;
      }
      const [pathPart, hashPart] = rawHref.split('#');
      const normalized = pathPart.endsWith('/') ? pathPart : `${pathPart}/`;
      const target = pageByHref.get(normalized);
      if (!target) {
        errors.push(`${p.href}: broken internal docs link "${rawHref}"`);
        continue;
      }
      if (hashPart && !target.headings.has(hashPart)) {
        errors.push(`${p.href}: broken anchor "${rawHref}" (missing #${hashPart} on ${target.href})`);
      }
    }
  }

  // 3. Validate books CLI invocations and flags against cli.json
  const { commands, globalFlags } = buildCLILookup(cliData);
  const globalBoolFlags = new Set([
    '--json',
    '--plain',
    '--results-only',
    '--quiet',
    '--dry-run',
    '--no-input',
    '--force',
    '--no-color',
    '-j',
    '-p',
    '-q',
    '-n',
  ]);

  for (const p of pages) {
    for (const block of p.bashBlocks) {
      for (const line of extractBookInvocations(block)) {
        const tokens = tokenizeBashCommand(line);
        if (tokens[0] !== 'books') continue;

        // Skip leading global flags before subcommand
        let i = 1;
        while (i < tokens.length && tokens[i].startsWith('-')) {
          const flagToken = tokens[i].split('=')[0];
          if (flagToken.startsWith('--') && !globalFlags.has(flagToken)) {
            errors.push(`${p.href}: unknown global flag "${flagToken}" in "${line}"`);
          }
          if (!tokens[i].includes('=') && !globalBoolFlags.has(flagToken)) {
            i += 2;
          } else {
            i += 1;
          }
        }
        if (i >= tokens.length) continue;

        // Match longest valid command path (up to 3 words, e.g. source connect plaid)
        let matchedPath = null;
        let matchLen = 0;
        for (let len = Math.min(3, tokens.length - i); len >= 1; len--) {
          const candidate = tokens.slice(i, i + len).join(' ');
          if (commands.has(candidate)) {
            matchedPath = candidate;
            matchLen = len;
            break;
          }
        }
        if (!matchedPath) {
          const guess = tokens.slice(i, i + 2).join(' ');
          errors.push(`${p.href}: unknown books command "${guess}" in "${line}"`);
          continue;
        }

        // Verify all --long flags after the command exist on that command
        const allowedFlags = commands.get(matchedPath);
        for (let j = i + matchLen; j < tokens.length; j++) {
          const t = tokens[j];
          if (!t.startsWith('--') || t === '--') continue;
          const flagName = t.split('=')[0];
          if (!allowedFlags.has(flagName)) {
            errors.push(`${p.href}: unknown flag "${flagName}" on "books ${matchedPath}" in "${line}"`);
          }
        }
      }
    }
  }

  // 4. SEO, Open Graph, Structured Data & Developer-Docs GEO gates
  const publicDir = resolve(siteDir, 'public');
  const requiredPublicFiles = [
    'CNAME',
    'robots.txt',
    'setup.md',
    'setup-prompt.txt',
    'favicon.ico',
    'favicon.svg',
    'favicon-48x48.png',
    'favicon-96x96.png',
    'apple-touch-icon.png',
    'icon-192.png',
    'icon-512.png',
    'site.webmanifest',
  ];
  for (const f of requiredPublicFiles) {
    if (!existsSync(resolve(publicDir, f))) {
      errors.push(`Missing required SEO/icon asset: site/public/${f}`);
    }
  }

  // Prevent GitHub Pages /docs extensionless collision bug from ever returning
  if (existsSync(resolve(siteDir, 'docs.html'))) {
    errors.push(
      'site/docs.html must not exist: on GitHub Pages it hijacks /docs with HTTP 200 instead of 301 -> /docs/'
    );
  }

  // Validate homepage HTML metadata & OG image
  const homePath = resolve(siteDir, 'index.html');
  const homeHtml = readFileSync(homePath, 'utf8');
  if (!homeHtml.includes(`rel="canonical" href="${SITE_ORIGIN}/"`)) {
    errors.push('index.html: missing self-referencing canonical URL');
  }
  for (const reqProp of ['og:type', 'og:site_name', 'og:url', 'og:title', 'og:description', 'og:image']) {
    if (!homeHtml.includes(`property="${reqProp}"`)) {
      errors.push(`index.html: missing meta property="${reqProp}"`);
    }
  }
  if (!homeHtml.includes('name="twitter:card" content="summary_large_image"')) {
    errors.push('index.html: missing twitter:card summary_large_image');
  }
  validateOgImage(publicDir, '/og/home.png', 'index.html', errors);
  if (homeJsonLd) {
    try {
      JSON.parse(homeJsonLd);
    } catch (e) {
      errors.push(`index.html: invalid JSON-LD (${e.message})`);
    }
  }

  // Validate every docs page's title, description, card summary, canonical, OG tags, and JSON-LD
  const seenTitles = new Map();
  const seenDescs = new Map();
  for (const p of pages) {
    const title = getDocsPageTitle(p);
    if (title.length > MAX_TITLE_CHARS) {
      errors.push(`${p.href}: <title> is ${title.length} chars (max ${MAX_TITLE_CHARS}): "${title}"`);
    }
    if (seenTitles.has(title)) {
      errors.push(`${p.href}: duplicate <title> with ${seenTitles.get(title)}: "${title}"`);
    }
    seenTitles.set(title, p.href);

    const desc = (p.description || '').trim();
    if (desc.length < MIN_DESC_CHARS || desc.length > MAX_DESC_CHARS) {
      errors.push(
        `${p.href}: description is ${desc.length} chars (expected ${MIN_DESC_CHARS}-${MAX_DESC_CHARS})`
      );
    }
    if (seenDescs.has(desc)) {
      errors.push(`${p.href}: duplicate description with ${seenDescs.get(desc)}`);
    }
    seenDescs.set(desc, p.href);

    const card = (p.card || '').trim();
    if (!card) {
      errors.push(`${p.href}: missing frontmatter "card:" summary for OG social card`);
    } else if (card.length > MAX_CARD_CHARS) {
      errors.push(`${p.href}: frontmatter "card:" is ${card.length} chars (max ${MAX_CARD_CHARS}): "${card}"`);
    }

    validateOgImage(publicDir, ogImagePathForDocs(p.slug), p.href, errors);

    if (p.html) {
      const ldMatch = p.html.match(/<script type="application\/ld\+json">([\s\S]*?)<\/script>/);
      if (!ldMatch) {
        errors.push(`${p.href}: missing JSON-LD structured data`);
      } else {
        try {
          JSON.parse(ldMatch[1]);
        } catch (e) {
          errors.push(`${p.href}: invalid JSON-LD (${e.message})`);
        }
      }
      if (!p.html.includes(`rel="canonical" href="${SITE_ORIGIN}${p.href}"`)) {
        errors.push(`${p.href}: missing self-referencing canonical URL`);
      }
    }
  }

  // Validate sitemap.xml and llms.txt shape
  if (sitemapXml) {
    if (!sitemapXml.includes(`<loc>${SITE_ORIGIN}/</loc>`)) {
      errors.push('sitemap.xml: missing homepage URL');
    }
    for (const p of pages) {
      if (!sitemapXml.includes(`<loc>${SITE_ORIGIN}${p.href}</loc>`)) {
        errors.push(`sitemap.xml: missing docs URL ${SITE_ORIGIN}${p.href}`);
      }
    }
    if (sitemapXml.includes('404.html') || sitemapXml.includes('docs.html')) {
      errors.push('sitemap.xml: must not contain 404.html or docs.html');
    }
  }

  if (llmsTxt) {
    const firstNonEmpty = llmsTxt.split('\n').find((l) => l.trim().length > 0) || '';
    if (!firstNonEmpty.startsWith('# ')) {
      errors.push('llms.txt: must start with an H1 heading (# ...)');
    }
    if (!llmsTxt.includes('](')) {
      errors.push('llms.txt: must contain Markdown links');
    }
  }

  // Validate setup.md CLI invocations & internal docs .md links against cli.json + emitted mirrors
  const setupMdPath = resolve(publicDir, 'setup.md');
  if (existsSync(setupMdPath)) {
    const setupMd = readFileSync(setupMdPath, 'utf8');
    const validMirrors = new Set(pages.map((p) => p.mdFile));
    for (const m of setupMd.matchAll(/https:\/\/books\.cash\/(docs\/[a-z0-9-]+\.md)/g)) {
      if (!validMirrors.has(m[1])) {
        errors.push(`setup.md: broken docs mirror link https://books.cash/${m[1]}`);
      }
    }
    for (const fence of setupMd.matchAll(/```(?:bash|sh|shell)[^\n]*\n([\s\S]*?)```/g)) {
      for (const line of extractBookInvocations(fence[1])) {
        const tokens = tokenizeBashCommand(line);
        if (tokens[0] !== 'books') continue;
        let i = 1;
        while (i < tokens.length && tokens[i].startsWith('-')) {
          const flagToken = tokens[i].split('=')[0];
          if (flagToken.startsWith('--') && !globalFlags.has(flagToken)) {
            errors.push(`setup.md: unknown global flag "${flagToken}" in "${line}"`);
          }
          if (!tokens[i].includes('=') && !globalBoolFlags.has(flagToken)) {
            i += 2;
          } else {
            i += 1;
          }
        }
        if (i >= tokens.length) continue;
        let matchedPath = null;
        let matchLen = 0;
        for (let len = Math.min(3, tokens.length - i); len >= 1; len--) {
          const candidate = tokens.slice(i, i + len).join(' ');
          if (commands.has(candidate)) {
            matchedPath = candidate;
            matchLen = len;
            break;
          }
        }
        if (!matchedPath) {
          errors.push(`setup.md: unknown books command "${tokens.slice(i, i + 2).join(' ')}" in "${line}"`);
          continue;
        }
        const allowedFlags = commands.get(matchedPath);
        for (let j = i + matchLen; j < tokens.length; j++) {
          const t = tokens[j];
          if (!t.startsWith('--') || t === '--') continue;
          const flagName = t.split('=')[0];
          if (!allowedFlags.has(flagName)) {
            errors.push(`setup.md: unknown flag "${flagName}" on "books ${matchedPath}" in "${line}"`);
          }
        }
      }
    }
  }

  if (errors.length > 0) {
    throw new Error(
      `OpenBooks docs validation failed (${errors.length} issue${errors.length === 1 ? '' : 's'}):\n  - ${errors.join('\n  - ')}`
    );
  }
}
