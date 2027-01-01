// Markdown processor built on marked with custom :::proof, :::tabs, :::note, :::warning, and @ref directives.

import { Marked } from 'marked';
import { escapeHtml, highlightCode } from './highlight.js';
import {
  renderAccessMatrix,
  renderCLIReference,
  renderEnvVars,
  renderExitCodes,
  renderMCPReference,
  renderRESTReference,
  renderTokenSwatches,
  slugify,
} from './reference.js';

export function decodeHtmlEntities(str) {
  return String(str)
    .replace(/&amp;/g, '&')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/&apos;/g, "'")
    .replace(/&rsquo;/g, "'")
    .replace(/&lsquo;/g, "'")
    .replace(/&ndash;/g, '–')
    .replace(/&mdash;/g, '—');
}

export function parseFrontmatter(raw) {
  const m = raw.match(/^---\r?\n([\s\S]*?)\r?\n---\r?\n([\s\S]*)$/);
  if (!m) return { meta: {}, body: raw };
  const meta = {};
  for (const line of m[1].split(/\r?\n/)) {
    const kv = line.match(/^([a-zA-Z0-9_-]+)\s*:\s*(.*)$/);
    if (kv) {
      meta[kv[1].trim()] = kv[2].trim().replace(/^["']|["']$/g, '');
    }
  }
  return { meta, body: m[2] };
}

function renderProofBlock(headerText, inner, idCounter) {
  const label = headerText.trim() || 'Verify';
  // Split command and output on `---output---` marker
  const parts = inner.split(/^---output---\s*$/m);
  const cmdRaw = (parts[0] || '').trim();
  const outRaw = (parts[1] || '').trim();
  const copyId = `proof-cmd-${idCounter.n++}`;

  const outLines = outRaw.split('\n').map((line) => {
    if (line.startsWith('+ ')) {
      return `<span class="code-proof">${escapeHtml(line.slice(2))}</span>`;
    }
    return escapeHtml(line);
  });

  const cmdHtml = highlightCode(cmdRaw, 'bash');
  const outPane = outRaw
    ? `<pre class="code-pre code-out proof-out">${outLines.join('\n')}</pre>`
    : '';

  return (
    `<div class="code-panel proof-panel">` +
    `<div class="code-head"><span class="code-label">${escapeHtml(label)}</span>` +
    `<button type="button" class="copy-btn" data-copy-target="${escapeHtml(copyId)}">Copy</button></div>` +
    `<pre id="${escapeHtml(copyId)}" class="code-pre">${cmdHtml}</pre>` +
    outPane +
    `</div>`
  );
}

function renderCallout(kind, title, innerMd, renderInlineMd) {
  const cls = kind === 'warning' ? 'callout callout-warning' : 'callout callout-note';
  const heading = title.trim() || (kind === 'warning' ? 'Warning' : 'Note');
  return `<div class="${cls}"><p class="callout-title">${escapeHtml(heading)}</p><div class="callout-body">${renderInlineMd(innerMd.trim())}</div></div>`;
}

function renderTabsBlock(syncGroup, inner, renderSubMd, idCounter) {
  const groupAttr = syncGroup.trim() ? ` data-sync-group="${escapeHtml(syncGroup.trim())}"` : '';
  const sections = [];
  let current = null;
  for (const line of inner.split('\n')) {
    const m = line.match(/^@tab\s+(.+)$/);
    if (m) {
      if (current) sections.push(current);
      current = { label: m[1].trim(), lines: [] };
    } else if (current) {
      current.lines.push(line);
    }
  }
  if (current) sections.push(current);
  if (sections.length === 0) return '';

  const baseId = `dtabs-${idCounter.n++}`;
  const buttons = sections
    .map((sec, idx) => {
      const tabId = `${baseId}-t-${idx}`;
      const panelId = `${baseId}-p-${idx}`;
      const key = slugify(sec.label);
      const selected = idx === 0 ? 'true' : 'false';
      const tabIdx = idx === 0 ? '' : ' tabindex="-1"';
      return `<button type="button" class="tab-btn" role="tab" id="${tabId}" aria-controls="${panelId}" aria-selected="${selected}" data-tab-key="${escapeHtml(key)}"${tabIdx}>${escapeHtml(sec.label)}</button>`;
    })
    .join('');

  const panels = sections
    .map((sec, idx) => {
      const tabId = `${baseId}-t-${idx}`;
      const panelId = `${baseId}-p-${idx}`;
      const hidden = idx === 0 ? '' : ' hidden';
      return `<div id="${panelId}" class="tab-panel" role="tabpanel" aria-labelledby="${tabId}"${hidden}>${renderSubMd(sec.lines.join('\n').trim())}</div>`;
    })
    .join('');

  return `<div class="docs-tabs" data-tabs${groupAttr}><div class="tab-bar" role="tablist">${buttons}</div>${panels}</div>`;
}

export function renderMarkdownPage({ raw, slug, pageHref, pageTitle, refData }) {
  const { meta, body } = parseFrontmatter(raw);
  const title = meta.title || pageTitle;
  const seoTitle = meta.seoTitle || '';
  const description = meta.description || '';
  const card = meta.card || '';

  const toc = [];
  const headings = new Set();
  const duplicateHeadings = [];
  const internalLinks = [];
  const bashBlocks = [];
  const records = [];
  const idCounter = { n: 1 };

  const collector = { toc, headings, records };

  // Replace :::proof, :::note, :::warning, :::tabs and <!-- @ref:... --> with HTML placeholders before marked runs
  const placeholders = new Map();
  const stash = (html) => {
    const token = `OBKBLOCKTOKEN${placeholders.size}ENDTOKEN`;
    placeholders.set(token, html);
    return `\n\n${token}\n\n`;
  };

  // Helper marked instance for sub-content (no TOC pollution inside tabs/callouts)
  const makeMarked = ({ collectToc }) => {
    const m = new Marked({ gfm: true, breaks: false });
    m.use({
      renderer: {
        heading({ tokens, depth }) {
          const rendered = this.parser.parseInline(tokens);
          const plain = decodeHtmlEntities(rendered.replace(/<[^>]+>/g, '')).trim();
          const id = slugify(plain);
          if (collectToc) {
            if (headings.has(id)) {
              duplicateHeadings.push(id);
            }
            headings.add(id);
            if (depth === 2 || depth === 3) {
              records.push({
                id: `${slug || 'index'}-${id}`,
                page: pageHref,
                pageTitle: title,
                title: plain,
                identifier: '',
                section: title,
                body: plain,
                href: `${pageHref}#${id}`,
              });
            }
          }
          return `<h${depth} id="${escapeHtml(id)}"><a class="heading-anchor" href="#${escapeHtml(id)}">${rendered}<span class="anchor-hash" aria-hidden="true">#</span></a></h${depth}>\n`;
        },
        code({ text, lang }) {
          const info = String(lang || '').trim();
          const [rawLang = '', ...labelParts] = info.split(/\s+/);
          const l = rawLang.toLowerCase();
          const label = labelParts.join(' ') || rawLang || 'code';

          if (l === 'bash' || l === 'sh' || l === 'shell') {
            bashBlocks.push(text);
          }

          const isOutput = l === 'output' || l === 'text' || l === 'plain';
          const highlighted = highlightCode(text, l);
          if (isOutput) {
            return `<div class="code-panel"><div class="code-head"><span class="code-label">${escapeHtml(labelParts.join(' ') || 'output')}</span></div><pre class="code-pre code-out">${highlighted}</pre></div>\n`;
          }
          const copyId = `code-${slug || 'index'}-${idCounter.n++}`;
          return (
            `<div class="code-panel">` +
            `<div class="code-head"><span class="code-label">${escapeHtml(label)}</span>` +
            `<button type="button" class="copy-btn" data-copy-target="${escapeHtml(copyId)}">Copy</button></div>` +
            `<pre id="${escapeHtml(copyId)}" class="code-pre">${highlighted}</pre>` +
            `</div>\n`
          );
        },
        table(token) {
          const firstHeadText = decodeHtmlEntities(
            this.parser.parseInline(token.header[0]?.tokens || []).replace(/<[^>]+>/g, '')
          )
            .trim()
            .toLowerCase();
          const codeFirstHeads = new Set([
            'flag',
            'code',
            'variable',
            'field',
            'command',
            'env',
            'method',
            'http status',
            'error code',
          ]);
          const tableCls = codeFirstHeads.has(firstHeadText) ? 'doc-table doc-table-code' : 'doc-table';
          const headerCells = token.header
            .map((cell) => `<th>${this.parser.parseInline(cell.tokens)}</th>`)
            .join('');
          const bodyRows = token.rows
            .map(
              (row) =>
                `<tr>${row.map((cell) => `<td>${this.parser.parseInline(cell.tokens)}</td>`).join('')}</tr>`
            )
            .join('');
          return `<div class="table-wrap"><table class="${tableCls}"><thead><tr>${headerCells}</tr></thead><tbody>${bodyRows}</tbody></table></div>\n`;
        },
        link({ href, title: linkTitle, tokens }) {
          const label = this.parser.parseInline(tokens);
          if (href && (href.startsWith('/docs') || href.startsWith('#'))) {
            internalLinks.push(href);
          }
          const titleAttr = linkTitle ? ` title="${escapeHtml(linkTitle)}"` : '';
          return `<a href="${escapeHtml(href || '')}"${titleAttr}>${label}</a>`;
        },
      },
    });
    return m;
  };

  const subMarked = makeMarked({ collectToc: false });
  const mainMarked = makeMarked({ collectToc: true });

  // Preprocess containers (non-greedy fenced :::kind ... :::)
  let processed = body.replace(
    /^:::(proof|note|warning|tabs)([^\n]*)\n([\s\S]*?)^:::\s*$/gm,
    (_, kind, arg, inner) => {
      if (kind === 'proof') {
        const cmdPart = (inner.split(/^---output---\s*$/m)[0] || '').trim();
        if (cmdPart) bashBlocks.push(cmdPart);
        return stash(renderProofBlock(arg, inner, idCounter));
      }
      if (kind === 'note' || kind === 'warning') {
        return stash(renderCallout(kind, arg, inner, (s) => subMarked.parse(s)));
      }
      if (kind === 'tabs') {
        return stash(renderTabsBlock(arg, inner, (s) => subMarked.parse(s), idCounter));
      }
      return '';
    }
  );

  // Preprocess <!-- @ref:... --> directives
  processed = processed.replace(/^<!--\s*@ref:([a-z-]+)\s*-->$/gm, (_, name) => {
    switch (name) {
      case 'cli':
        return stash(renderCLIReference(refData.cli, collector));
      case 'rest':
        return stash(renderRESTReference(refData.openapi, collector, refData.restExamples));
      case 'access':
        return stash(renderAccessMatrix(refData.access, collector));
      case 'errors':
        return stash(renderExitCodes(refData.errors, collector));
      case 'mcp':
        return stash(renderMCPReference(refData.mcp, collector));
      case 'tokens':
        return stash(renderTokenSwatches(refData.tokensCSS, collector));
      case 'env':
        return stash(renderEnvVars(refData.cli, collector));
      case 'setup-prompt': {
        const copyId = `setup-prompt-${idCounter.n++}`;
        return stash(
          `<div class="code-panel">` +
            `<div class="code-head"><span class="code-label">Paste into your coding agent</span>` +
            `<button type="button" class="copy-btn" data-copy-target="${escapeHtml(copyId)}">Copy</button></div>` +
            `<pre id="${escapeHtml(copyId)}" class="prompt-text">${escapeHtml(refData.setupPrompt)}</pre>` +
            `</div>` +
            `<p class="t-small prompt-note">Works with Claude Code, Codex, Cursor or any agent that can run commands. <a href="/setup-prompt.txt">Plain text</a> &middot; <a href="/setup.md">Full agent runbook</a></p>`
        );
      }
      default:
        throw new Error(`Unknown @ref directive: ${name}`);
    }
  });

  let html = mainMarked.parse(processed);

  // Restore stashed HTML blocks (strip wrapping <p>...</p> if marked wrapped the token)
  for (const [token, blockHtml] of placeholders.entries()) {
    html = html.replace(new RegExp(`<p>\\s*${token}\\s*</p>`, 'g'), blockHtml);
    html = html.replaceAll(token, blockHtml);
  }

  // Derive H2 TOC strictly in final rendered DOM order (so @ref blocks appear in place)
  const orderedToc = [];
  const h2Re = /<h2\s+id="([^"]+)">([\s\S]*?)<\/h2>/g;
  let hm;
  while ((hm = h2Re.exec(html)) !== null) {
    const id = hm[1];
    const cleanText = decodeHtmlEntities(
      hm[2].replace(/<span class="anchor-hash"[^>]*>.*?<\/span>/g, '').replace(/<[^>]+>/g, '')
    ).trim();
    orderedToc.push({ id, text: cleanText });
  }

  // Build plain-text snippet for page-level search record
  const plainBody = decodeHtmlEntities(
    html
      .replace(/<[^>]+>/g, ' ')
      .replace(/\s+/g, ' ')
      .trim()
  ).slice(0, 1400);

  records.unshift({
    id: `page-${slug || 'index'}`,
    page: pageHref,
    pageTitle: title,
    title,
    identifier: slug || 'docs',
    section: 'Page',
    meta: description,
    body: `${description} ${plainBody}`,
    href: pageHref,
  });

  return {
    slug,
    href: pageHref,
    title,
    seoTitle,
    description,
    card,
    rawBody: body,
    html,
    toc: orderedToc,
    headings,
    duplicateHeadings,
    internalLinks,
    bashBlocks,
    records,
  };
}
