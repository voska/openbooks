// Single source of truth for books.cash SEO, Open Graph, Twitter Cards,
// JSON-LD structured data, sitemap.xml, and developer-docs llms.txt / .md mirrors.

import { execFileSync } from 'node:child_process';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { escapeHtml } from './highlight.js';
import { DOCS_NAV } from './nav.js';
import { flattenCLILeaves } from './reference.js';

const __dirname = dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = resolve(__dirname, '../..');

export const SITE_ORIGIN = 'https://books.cash';
export const SITE_NAME = 'OpenBooks';
export const REPO_URL = 'https://github.com/voska/openbooks';
export const RELEASES_URL = 'https://github.com/voska/openbooks/releases';
export const LICENSE_URL = 'https://www.apache.org/licenses/LICENSE-2.0';
export const OG_WIDTH = 1200;
export const OG_HEIGHT = 630;
export const FALLBACK_VERSION = '0.3.0';

// Maps each docs page slug to any backing generated-reference data files whose
// edits meaningfully change the page's content (for honest sitemap lastmod / dateModified).
const PAGE_DATA_DEPS = {
  cli: ['site/data/cli.json'],
  rest: ['site/data/openapi.json', 'site/data/rest-examples.json'],
  agents: ['site/data/mcp.json'],
  access: ['site/data/access.json'],
  errors: ['site/data/errors.json'],
  configuration: ['site/data/cli.json'],
  interface: ['web/src/styles/tokens.css'],
};

let cachedVersion = null;
export function getReleaseVersion() {
  if (cachedVersion) return cachedVersion;
  try {
    const tag = execFileSync('git', ['describe', '--tags', '--abbrev=0'], {
      cwd: REPO_ROOT,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim();
    if (tag) {
      cachedVersion = tag.replace(/^v/, '');
      return cachedVersion;
    }
  } catch {
    // fallback if shallow clone or no git tags
  }
  cachedVersion = FALLBACK_VERSION;
  return cachedVersion;
}

const lastModCache = new Map();
export function getGitLastMod(repoRelativePaths) {
  const key = repoRelativePaths.join('|');
  if (lastModCache.has(key)) return lastModCache.get(key);
  try {
    const out = execFileSync(
      'git',
      ['log', '-1', '--format=%cI', '--', ...repoRelativePaths],
      {
        cwd: REPO_ROOT,
        encoding: 'utf8',
        stdio: ['ignore', 'pipe', 'ignore'],
      }
    ).trim();
    const value = out || null;
    lastModCache.set(key, value);
    return value;
  } catch {
    lastModCache.set(key, null);
    return null;
  }
}

export function getDocsPageLastMod(item) {
  const deps = [`site/docs-src/pages/${item.file}`, ...(PAGE_DATA_DEPS[item.slug] || [])];
  return getGitLastMod(deps);
}

export function getHomeLastMod() {
  return getGitLastMod(['site/index.html']);
}

export function ogImagePathForDocs(slug) {
  return slug ? `/og/docs-${slug}.png` : '/og/docs.png';
}

export function ogImageAltForDocs(title, cardSummary) {
  return cardSummary
    ? `OpenBooks documentation: ${title} — ${cardSummary}`
    : `OpenBooks documentation: ${title}`;
}

export function serializeJsonLd(obj) {
  // Prevent closing </script> injection in JSON-LD script blocks
  return JSON.stringify(obj).replace(/</g, '\\u003c');
}

export function renderFaviconHead() {
  return [
    '<link rel="icon" href="/favicon.ico" sizes="48x48" />',
    '<link rel="icon" type="image/svg+xml" href="/favicon.svg" />',
    '<link rel="icon" type="image/png" sizes="96x96" href="/favicon-96x96.png" />',
    '<link rel="icon" type="image/png" sizes="48x48" href="/favicon-48x48.png" />',
    '<link rel="apple-touch-icon" sizes="180x180" href="/apple-touch-icon.png" />',
    '<link rel="manifest" href="/site.webmanifest" />',
    '<meta name="theme-color" media="(prefers-color-scheme: light)" content="#F4F6F7" />',
    '<meta name="theme-color" media="(prefers-color-scheme: dark)" content="#0D1316" />',
  ].join('\n    ');
}

export function renderSocialMeta({
  canonicalUrl,
  ogType = 'website',
  ogTitle,
  description,
  ogImagePath,
  ogImageAlt,
}) {
  const absImage = ogImagePath.startsWith('http') ? ogImagePath : `${SITE_ORIGIN}${ogImagePath}`;
  return [
    `<link rel="canonical" href="${escapeHtml(canonicalUrl)}" />`,
    `<meta property="og:type" content="${escapeHtml(ogType)}" />`,
    `<meta property="og:site_name" content="${escapeHtml(SITE_NAME)}" />`,
    '<meta property="og:locale" content="en_US" />',
    `<meta property="og:url" content="${escapeHtml(canonicalUrl)}" />`,
    `<meta property="og:title" content="${escapeHtml(ogTitle)}" />`,
    `<meta property="og:description" content="${escapeHtml(description)}" />`,
    `<meta property="og:image" content="${escapeHtml(absImage)}" />`,
    `<meta property="og:image:width" content="${OG_WIDTH}" />`,
    `<meta property="og:image:height" content="${OG_HEIGHT}" />`,
    '<meta property="og:image:type" content="image/png" />',
    `<meta property="og:image:alt" content="${escapeHtml(ogImageAlt)}" />`,
    '<meta name="twitter:card" content="summary_large_image" />',
    `<meta name="twitter:title" content="${escapeHtml(ogTitle)}" />`,
    `<meta name="twitter:description" content="${escapeHtml(description)}" />`,
    `<meta name="twitter:image" content="${escapeHtml(absImage)}" />`,
    `<meta name="twitter:image:alt" content="${escapeHtml(ogImageAlt)}" />`,
  ].join('\n    ');
}

export function buildHomeJsonLd({ version, dateModified }) {
  const orgId = `${SITE_ORIGIN}/#organization`;
  const websiteId = `${SITE_ORIGIN}/#website`;
  const appId = `${SITE_ORIGIN}/#software`;

  const graph = [
    {
      '@type': 'Organization',
      '@id': orgId,
      name: SITE_NAME,
      url: `${SITE_ORIGIN}/`,
      logo: {
        '@type': 'ImageObject',
        url: `${SITE_ORIGIN}/icon-512.png`,
        width: 512,
        height: 512,
      },
      sameAs: [REPO_URL],
    },
    {
      '@type': 'WebSite',
      '@id': websiteId,
      name: SITE_NAME,
      alternateName: ['books.cash', 'openbooks'],
      url: `${SITE_ORIGIN}/`,
      description:
        'OpenBooks is a self-hosted double-entry ledger in a single binary for humans and AI agents. SQLite or PostgreSQL, CLI, REST, MCP, and an embedded web UI.',
      inLanguage: 'en',
      publisher: { '@id': orgId },
    },
    {
      '@type': 'SoftwareApplication',
      '@id': appId,
      name: SITE_NAME,
      alternateName: 'books',
      url: `${SITE_ORIGIN}/`,
      description:
        'Self-hosted double-entry accounting engine in a single Go binary with database-enforced ledger invariants, SQLite and PostgreSQL support, CLI, OpenAPI 3.1 REST API, MCP 2026-07-28 server, and embedded web UI.',
      applicationCategory: 'FinanceApplication',
      applicationSubCategory: 'Double-Entry Accounting Software',
      operatingSystem: 'macOS, Linux, Windows',
      softwareVersion: version,
      license: LICENSE_URL,
      isAccessibleForFree: true,
      offers: {
        '@type': 'Offer',
        price: '0',
        priceCurrency: 'USD',
      },
      codeRepository: REPO_URL,
      downloadUrl: RELEASES_URL,
      installUrl: `${SITE_ORIGIN}/docs/install/`,
      image: `${SITE_ORIGIN}/og/home.png`,
      screenshot: [
        `${SITE_ORIGIN}/shots/home-light.webp`,
        `${SITE_ORIGIN}/shots/proposals-light.webp`,
        `${SITE_ORIGIN}/shots/pnl-light.webp`,
      ],
      featureList: [
        'Database-enforced double-entry balance and immutability',
        'SQLite local folders and PostgreSQL multi-user servers',
        'Separate-identity proposal approval workflow for AI agents over MCP',
        'CLI, OpenAPI 3.1 REST API, MCP 2026-07-28 server, and embedded web UI',
        'QuickBooks Online import with penny-exact trial balance tie-out',
        'Multi-entity consolidation, multi-currency FX, bank feeds, invoices, bills, and CPA tax packet export',
      ],
      publisher: { '@id': orgId },
      ...(dateModified ? { dateModified } : {}),
    },
  ];

  return {
    '@context': 'https://schema.org',
    '@graph': graph,
  };
}

export function buildDocsBreadcrumbs(page) {
  if (!page.slug) return [];
  return [
    { name: 'Docs', href: '/docs/', url: `${SITE_ORIGIN}/docs/` },
    { name: page.title, href: page.href, url: `${SITE_ORIGIN}${page.href}` },
  ];
}

export function buildDocsJsonLd({ page, canonicalUrl, ogImageUrl, dateModified, breadcrumbs }) {
  const orgId = `${SITE_ORIGIN}/#organization`;
  const websiteId = `${SITE_ORIGIN}/#website`;

  const article = {
    '@type': 'TechArticle',
    '@id': `${canonicalUrl}#article`,
    headline: page.title,
    description: page.description,
    url: canonicalUrl,
    mainEntityOfPage: {
      '@type': 'WebPage',
      '@id': canonicalUrl,
    },
    image: {
      '@type': 'ImageObject',
      url: ogImageUrl,
      width: OG_WIDTH,
      height: OG_HEIGHT,
    },
    inLanguage: 'en',
    isPartOf: { '@id': websiteId },
    author: {
      '@type': 'Organization',
      '@id': orgId,
      name: SITE_NAME,
      url: `${SITE_ORIGIN}/`,
    },
    publisher: {
      '@type': 'Organization',
      '@id': orgId,
      name: SITE_NAME,
      url: `${SITE_ORIGIN}/`,
      logo: {
        '@type': 'ImageObject',
        url: `${SITE_ORIGIN}/icon-512.png`,
        width: 512,
        height: 512,
      },
    },
    ...(dateModified ? { dateModified } : {}),
  };

  const graph = [article];

  if (breadcrumbs && breadcrumbs.length > 0) {
    graph.push({
      '@type': 'BreadcrumbList',
      '@id': `${canonicalUrl}#breadcrumb`,
      itemListElement: breadcrumbs.map((crumb, idx) => ({
        '@type': 'ListItem',
        position: idx + 1,
        name: crumb.name,
        item: crumb.url,
      })),
    });
  }

  return {
    '@context': 'https://schema.org',
    '@graph': graph,
  };
}

export function renderSitemapXml(entries) {
  const rows = entries.map((entry) => {
    const lastmod = entry.lastmod ? `\n    <lastmod>${escapeHtml(entry.lastmod)}</lastmod>` : '';
    return `  <url>\n    <loc>${escapeHtml(entry.loc)}</loc>${lastmod}\n  </url>`;
  });
  return [
    '<?xml version="1.0" encoding="UTF-8"?>',
    '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">',
    ...rows,
    '</urlset>',
    '',
  ].join('\n');
}

/* ---------- Developer-Docs GEO: Clean Markdown Mirrors + llms.txt / llms-full.txt ---------- */

function renderCLIMarkdown(cliData) {
  const lines = ['## Global flags', '', '| Flag | Env / Default | Description |', '|---|---|---|'];
  for (const f of (cliData.flags || []).filter((x) => x.name !== '--help')) {
    const names = f.short ? `\`${f.name}\`, \`${f.short}\`` : `\`${f.name}\``;
    const meta = [];
    if (f.env && f.env.length) meta.push(...f.env.map((e) => `\`${e}\``));
    if (f.default) meta.push(`default \`${f.default}\``);
    lines.push(`| ${names} | ${meta.join(', ') || '—'} | ${f.help || ''} |`);
  }
  lines.push('', '## Commands', '');
  for (const sub of cliData.subcommands || []) {
    for (const leaf of flattenCLILeaves(sub, [sub.name])) {
      const pos = (leaf.node.positionals || [])
        .map((p) => (p.required ? `<${p.name}>` : `[${p.name}]`))
        .join(' ');
      const usage = pos ? `books ${leaf.path} ${pos}` : `books ${leaf.path}`;
      const dry = leaf.node.dry_run ? ' _(supports `--dry-run`)_' : '';
      lines.push(`### \`${usage}\`${dry}`, '');
      if (leaf.node.help) lines.push(leaf.node.help, '');
      const ownFlags = (leaf.node.flags || []).filter((f) => f.name !== '--help');
      if (ownFlags.length > 0) {
        for (const f of ownFlags) {
          const label = f.short ? `\`${f.name}\`, \`${f.short}\`` : `\`${f.name}\``;
          const details = [];
          if (f.required) details.push('required');
          if (f.enum && f.enum.filter(Boolean).length) {
            details.push(`values: ${f.enum.filter(Boolean).map((v) => `\`${v}\``).join(', ')}`);
          }
          if (f.default) details.push(`default: \`${f.default}\``);
          if (f.env && f.env.length) details.push(`env: ${f.env.map((e) => `\`${e}\``).join(', ')}`);
          const extra = details.length ? ` (${details.join('; ')})` : '';
          lines.push(`- ${label}: ${f.help || ''}${extra}`);
        }
        lines.push('');
      }
    }
  }
  return lines.join('\n').trim();
}

function renderRESTMarkdown(openapi) {
  const lines = [
    '## Endpoints',
    '',
    `Full OpenAPI 3.1 schema: ${SITE_ORIGIN}/openapi.json`,
    '',
    '| Method | Path | Summary |',
    '|---|---|---|',
  ];
  const methods = ['get', 'post', 'patch', 'put', 'delete'];
  for (const [pathStr, pathItem] of Object.entries(openapi.paths || {})) {
    for (const m of methods) {
      const op = pathItem[m];
      if (!op) continue;
      const summary = String(op.summary || op.operationId || '').replace(/\|/g, '\\|');
      lines.push(`| \`${m.toUpperCase()}\` | \`${pathStr}\` | ${summary} |`);
    }
  }
  return lines.join('\n').trim();
}

function renderAccessMarkdown(accessData) {
  const roles = accessData.roles || [];
  const perms = accessData.permissions || [];
  const packs = accessData.packs || [];
  const roleSets = roles.map((r) => new Set(r.permissions || []));

  const lines = [
    '## Role permission matrix',
    '',
    `| Permission | ${roles.map((r) => `\`${r.role}\``).join(' | ')} |`,
    `|---|${roles.map(() => '---').join('|')}|`,
  ];
  for (const p of perms) {
    lines.push(`| \`${p}\` | ${roleSets.map((s) => (s.has(p) ? 'Yes' : '—')).join(' | ')} |`);
  }
  lines.push('', '## Scoped API packs', '', '| Pack | Purpose | Permissions |', '|---|---|---|');
  for (const pk of packs) {
    const pList = pk.permissions && pk.permissions.length
      ? pk.permissions.map((x) => `\`${x}\``).join(', ')
      : 'All permissions granted by the token role';
    lines.push(`| \`${pk.key}\` | ${pk.description} | ${pList} |`);
  }
  return lines.join('\n').trim();
}

function renderErrorsMarkdown(errorsData) {
  const lines = ['| Code | Name | Meaning |', '|---|---|---|'];
  for (const item of errorsData || []) {
    lines.push(`| \`${item.code}\` | \`${item.name}\` | ${item.description} |`);
  }
  return lines.join('\n').trim();
}

function renderMCPMarkdown(mcpData) {
  const lines = [
    `## Tools reference (MCP \`${mcpData.protocol}\`)`,
    '',
    `The MCP server exposes ${mcpData.tools.length} semantic tools. None posts directly to the ledger.`,
    '',
  ];
  for (const tool of mcpData.tools || []) {
    lines.push(`### \`${tool.name}\``, '');
    if (tool.description) lines.push(tool.description, '');
    const props = tool.inputSchema?.properties ? Object.entries(tool.inputSchema.properties) : [];
    const reqSet = new Set(tool.inputSchema?.required || []);
    for (const [k, v] of props) {
      const t = Array.isArray(v.type) ? v.type.join(' | ') : v.type || 'object';
      const req = reqSet.has(k) ? ', required' : '';
      lines.push(`- \`${k}\` (\`${t}\`${req}): ${v.description || ''}`);
    }
    if (props.length) lines.push('');
  }
  if (mcpData.resource_templates && mcpData.resource_templates.length) {
    lines.push('## Resource templates', '', '| URI template | Purpose |', '|---|---|');
    for (const r of mcpData.resource_templates) {
      lines.push(`| \`${r.uriTemplate}\` | ${r.description || r.title || ''} |`);
    }
  }
  return lines.join('\n').trim();
}

function renderTokensMarkdown(tokensCSS) {
  const extractBlock = (selectorRe) => {
    const m = tokensCSS.match(selectorRe);
    if (!m) return new Map();
    const map = new Map();
    for (const line of m[1].split('\n')) {
      const kv = line.match(/^\s*(--[a-zA-Z0-9_-]+)\s*:\s*([^;]+);/);
      if (kv) map.set(kv[1].trim(), kv[2].trim());
    }
    return map;
  };
  const light = extractBlock(/:root\s*\{([\s\S]*?)\n\}/);
  const dark = extractBlock(/\[data-theme='dark'\]\s*\{([\s\S]*?)\n\}/);
  const lines = ['## Design tokens (`@layer books-base`)', '', '| Token | Light | Dark |', '|---|---|---|'];
  for (const [k, v] of light.entries()) {
    lines.push(`| \`${k}\` | \`${v}\` | \`${dark.get(k) || v}\` |`);
  }
  return lines.join('\n').trim();
}

function renderEnvMarkdown(cliData) {
  const envMap = new Map();
  const collect = (flags) => {
    for (const f of flags || []) {
      for (const e of f.env || []) {
        if (!envMap.has(e)) {
          envMap.set(e, { env: e, flag: f.name, def: f.default || '', help: f.help || '' });
        }
      }
    }
  };
  collect(cliData.flags);
  const serveNode = (cliData.subcommands || []).find((c) => c.name === 'serve');
  if (serveNode) collect(serveNode.flags);
  envMap.set('BOOKS_KEYRING_BACKEND', {
    env: 'BOOKS_KEYRING_BACKEND',
    flag: '',
    def: 'os-keychain',
    help: 'Set to "file" to force the encrypted file keyring instead of the OS keychain (useful on headless Linux).',
  });
  const rows = Array.from(envMap.values()).sort((a, b) => a.env.localeCompare(b.env));
  const lines = ['| Variable | Flag | Default | Description |', '|---|---|---|---|'];
  for (const r of rows) {
    lines.push(
      `| \`${r.env}\` | ${r.flag ? `\`${r.flag}\`` : '—'} | ${r.def ? `\`${r.def}\`` : '—'} | ${r.help} |`
    );
  }
  return lines.join('\n').trim();
}

export function renderCleanMarkdown({ body, title, description, canonicalUrl, refData }) {
  let md = body.trim();

  // Convert :::proof, :::note, :::warning, :::tabs to plain standard Markdown
  md = md.replace(
    /^:::(proof|note|warning|tabs)([^\n]*)\n([\s\S]*?)^:::\s*$/gm,
    (_, kind, arg, inner) => {
      if (kind === 'proof') {
        const parts = inner.split(/^---output---\s*$/m);
        const cmd = (parts[0] || '').trim();
        const out = (parts[1] || '')
          .trim()
          .split('\n')
          .map((l) => (l.startsWith('+ ') ? l.slice(2) : l))
          .join('\n');
        const label = arg.trim() ? `**${arg.trim()}**\n\n` : '';
        const outBlock = out ? `\n\n\`\`\`text\n${out}\n\`\`\`` : '';
        return `${label}\`\`\`bash\n${cmd}\n\`\`\`${outBlock}`;
      }
      if (kind === 'note' || kind === 'warning') {
        const label = arg.trim() || (kind === 'warning' ? 'Warning' : 'Note');
        const quoted = inner
          .trim()
          .split('\n')
          .map((l) => `> ${l}`)
          .join('\n');
        return `> **${label}**\n>\n${quoted}`;
      }
      if (kind === 'tabs') {
        const sections = [];
        let cur = null;
        for (const line of inner.split('\n')) {
          const m = line.match(/^@tab\s+(.+)$/);
          if (m) {
            if (cur) sections.push(cur);
            cur = { label: m[1].trim(), lines: [] };
          } else if (cur) {
            cur.lines.push(line);
          }
        }
        if (cur) sections.push(cur);
        return sections
          .map((s) => `### ${s.label}\n\n${s.lines.join('\n').trim()}`)
          .join('\n\n');
      }
      return '';
    }
  );

  // Strip custom label suffixes on fenced code blocks (e.g. ```bash Install -> ```bash)
  md = md.replace(/^```([a-zA-Z0-9_-]+)[ \t]+[^\n]+$/gm, '```$1');

  // Expand <!-- @ref:... --> directives into real Markdown
  md = md.replace(/^<!--\s*@ref:([a-z-]+)\s*-->$/gm, (_, name) => {
    switch (name) {
      case 'cli':
        return renderCLIMarkdown(refData.cli);
      case 'rest':
        return renderRESTMarkdown(refData.openapi);
      case 'access':
        return renderAccessMarkdown(refData.access);
      case 'errors':
        return renderErrorsMarkdown(refData.errors);
      case 'mcp':
        return renderMCPMarkdown(refData.mcp);
      case 'tokens':
        return renderTokensMarkdown(refData.tokensCSS);
      case 'env':
        return renderEnvMarkdown(refData.cli);
      case 'setup-prompt':
        return `Agent setup runbook: ${SITE_ORIGIN}/setup.md\nUser prompt (plain text): ${SITE_ORIGIN}/setup-prompt.txt`;
      default:
        return '';
    }
  });

  // Resolve internal /docs/* links to absolute URLs for standalone consumption
  md = md.replace(/\]\(\/docs\/([^)]*)\)/g, `](${SITE_ORIGIN}/docs/$1)`);

  return [
    `# ${title}`,
    '',
    `> ${description}`,
    '',
    `Canonical HTML: ${canonicalUrl}`,
    '',
    md,
    '',
  ].join('\n');
}

export function markdownMirrorPath(slug) {
  return slug ? `docs/${slug}.md` : 'docs/index.md';
}

export function buildLlmsTxt(pages, version) {
  const bySlug = new Map(pages.map((p) => [p.slug, p]));
  const lines = [
    '# OpenBooks',
    '',
    '> OpenBooks (`books`) is a self-hosted, Apache-2.0 double-entry accounting engine in a single static Go binary for humans and AI agents. Runs on local SQLite folders or hosted PostgreSQL servers across CLI, OpenAPI 3.1 REST, MCP `2026-07-28`, and an embedded web UI.',
    '',
    `Current release: v${version}. Source repository: ${REPO_URL}.`,
    '',
    'Key accounting invariants enforced at the database and service layers:',
    '- Debits equal credits on every posted journal entry (SQLite & PostgreSQL triggers).',
    '- Posted journal lines are immutable; corrections use explicit reversing entries.',
    '- Money is stored as exact 64-bit integer minor units (`int64`) with explicit ISO-4217 currencies and nano-scale FX rates (never floating-point).',
    '- MCP exposes 12 semantic tools; none posts directly to the ledger, and nobody can approve their own proposal.',
    '',
    '## Setup',
    '',
    'Set up OpenBooks end-to-end with an interactive interview, plan confirmation, safe secret handling, and verification.',
    '',
    `- [Agent setup runbook (setup.md)](${SITE_ORIGIN}/setup.md): Canonical step-by-step setup guide for coding agents (local SQLite, Docker Compose, Helm, QuickBooks tie-out, bank feeds, OIDC/SCIM, and MCP).`,
    `- [Copy-and-paste user prompt (setup-prompt.txt)](${SITE_ORIGIN}/setup-prompt.txt): Short trigger prompt users paste into Claude Code, Codex, Cursor, or any coding agent.`,
    '',
  ];

  for (const group of DOCS_NAV) {
    lines.push(`## ${group.group}`, '');
    for (const item of group.items) {
      const page = bySlug.get(item.slug);
      const mirrorUrl = `${SITE_ORIGIN}/${markdownMirrorPath(item.slug)}`;
      const summary = page?.description || item.title;
      lines.push(`- [${item.title}](${mirrorUrl}): ${summary}`);
    }
    lines.push('');
  }

  lines.push(
    '## Machine-readable artifacts',
    '',
    `- [Agent setup runbook (setup.md)](${SITE_ORIGIN}/setup.md): Canonical interactive setup runbook for coding agents.`,
    `- [Copy-and-paste setup prompt (setup-prompt.txt)](${SITE_ORIGIN}/setup-prompt.txt): Short plain-text prompt to paste into Claude Code, Codex, Cursor, or any coding agent.`,
    `- [Full documentation corpus (llms-full.txt)](${SITE_ORIGIN}/llms-full.txt): All 17 OpenBooks documentation guides and generated references in a single Markdown document.`,
    `- [OpenAPI 3.1 specification](${SITE_ORIGIN}/openapi.json): Complete HTTP REST schema for all \`/v1/*\` endpoints.`,
    `- [GitHub repository](${REPO_URL}): Go source code, Helm chart, Docker Compose stack, and canonical agent skill (\`skills/books/SKILL.md\`).`,
    ''
  );

  return lines.join('\n');
}

export function buildLlmsFullTxt(pages, version) {
  const header = [
    '# OpenBooks — Full Documentation Corpus',
    '',
    `> Self-hosted, Apache-2.0 double-entry accounting engine in a single Go binary (v${version}). SQLite or PostgreSQL, CLI, OpenAPI 3.1 REST, MCP 2026-07-28, and embedded web UI.`,
    '',
    `Website: ${SITE_ORIGIN}/`,
    `OpenAPI 3.1 schema: ${SITE_ORIGIN}/openapi.json`,
    `Repository: ${REPO_URL}`,
    '',
    '---',
    '',
  ].join('\n');

  const sections = pages.map((p) => p.cleanMarkdown.trim());
  return `${header}${sections.join('\n\n---\n\n')}\n`;
}
