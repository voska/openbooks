// Strict build-time docs validation:
// - nav.js <-> pages/*.md parity
// - duplicate heading IDs
// - broken internal /docs/* links and #anchors
// - books CLI commands and flags verified against site/data/cli.json

import { readdirSync } from 'node:fs';
import { FLAT_NAV } from './nav.js';
import { flattenCLILeaves } from './reference.js';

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

export function validateDocs({ pagesDir, pages, cliData }) {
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
  const globalBoolFlags = new Set(['--json', '--plain', '--results-only', '--quiet', '--dry-run', '--no-input', '--force', '--no-color', '-j', '-p', '-q', '-n']);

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

  if (errors.length > 0) {
    throw new Error(`OpenBooks docs validation failed (${errors.length} issue${errors.length === 1 ? '' : 's'}):\n  - ${errors.join('\n  - ')}`);
  }
}
