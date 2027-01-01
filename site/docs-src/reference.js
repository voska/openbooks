// Generates structured reference HTML & search records from site/data/*.json and web/src/styles/tokens.css.

import { readFileSync } from 'node:fs';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { escapeHtml, highlightCode } from './highlight.js';

const __dirname = dirname(fileURLToPath(import.meta.url));
const SITE_DIR = resolve(__dirname, '..');
const DATA_DIR = resolve(SITE_DIR, 'data');
const TOKENS_CSS_PATH = resolve(SITE_DIR, '../web/src/styles/tokens.css');
const SETUP_PROMPT_PATH = resolve(SITE_DIR, 'public/setup-prompt.txt');

export function loadReferenceData() {
  const readJSON = (name) => JSON.parse(readFileSync(resolve(DATA_DIR, name), 'utf8'));
  return {
    cli: readJSON('cli.json'),
    openapi: readJSON('openapi.json'),
    restExamples: readJSON('rest-examples.json'),
    access: readJSON('access.json'),
    errors: readJSON('errors.json'),
    mcp: readJSON('mcp.json'),
    tokensCSS: readFileSync(TOKENS_CSS_PATH, 'utf8'),
    setupPrompt: readFileSync(SETUP_PROMPT_PATH, 'utf8').trim(),
  };
}

export function slugify(text) {
  return String(text)
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
}

function headingHtml(level, id, text) {
  const tag = `h${level}`;
  return `<${tag} id="${escapeHtml(id)}"><a class="heading-anchor" href="#${escapeHtml(id)}">${escapeHtml(text)}<span class="anchor-hash" aria-hidden="true">#</span></a></${tag}>`;
}

function formatInlineCode(text) {
  const escaped = escapeHtml(text || '');
  return escaped.replace(/`([^`]+)`/g, '<code>$1</code>');
}

function primarySchemaType(schema) {
  if (!schema) return 'object';
  if (Array.isArray(schema.type)) {
    return schema.type.find((t) => t !== 'null') || schema.type[0] || 'object';
  }
  if (schema.type) return schema.type;
  if (schema.anyOf) return 'string';
  if (schema.properties) return 'object';
  return 'object';
}

/* ---------- 1. CLI Reference ---------- */

export function flattenCLILeaves(node, prefix = []) {
  const leaves = [];
  const subs = node.subcommands || [];
  if (subs.length === 0) {
    leaves.push({
      path: prefix.join(' '),
      group: prefix[0] || node.name,
      node,
    });
    return leaves;
  }
  for (const sub of subs) {
    leaves.push(...flattenCLILeaves(sub, [...prefix, sub.name]));
  }
  return leaves;
}

export function renderCLIReference(cliData, collector) {
  const out = [];

  // Global flags section
  const globalFlags = (cliData.flags || []).filter((f) => f.name !== '--help');
  const gId = 'global-flags';
  collector.toc.push({ id: gId, text: 'Global flags' });
  collector.headings.add(gId);
  out.push(headingHtml(2, gId, 'Global flags'));
  out.push('<p>Global flags apply to every command and can be passed before or after the subcommand name.</p>');
  out.push('<div class="table-wrap"><table class="doc-table doc-table-code"><thead><tr><th>Flag</th><th>Env / Default</th><th>Description</th></tr></thead><tbody>');
  for (const f of globalFlags) {
    const names = f.short ? `${f.name}, ${f.short}` : f.name;
    const meta = [];
    if (f.env && f.env.length) meta.push(...f.env.map((e) => `<code>${escapeHtml(e)}</code>`));
    if (f.default) meta.push(`default <code>${escapeHtml(f.default)}</code>`);
    const flagId = `flag-${slugify(f.name)}`;
    collector.headings.add(flagId);
    collector.records.push({
      id: flagId,
      page: '/docs/cli/',
      pageTitle: 'CLI',
      title: f.name,
      identifier: f.name,
      section: 'Global flags',
      mono: true,
      body: `${names} ${(f.env || []).join(' ')} ${f.help || ''}`,
      href: `/docs/cli/#${flagId}`,
    });
    out.push(
      `<tr id="${escapeHtml(flagId)}"><td><code>${escapeHtml(names)}</code></td><td>${meta.join('<br>') || '&ndash;'}</td><td>${escapeHtml(f.help || '')}</td></tr>`
    );
  }
  out.push('</tbody></table></div>');

  // Group top-level commands logically
  const groups = [
    {
      id: 'commands-setup',
      title: 'Setup and profiles',
      roots: ['setup', 'init', 'login', 'logout', 'profile', 'auth'],
    },
    {
      id: 'commands-ledger',
      title: 'Entities, accounts and entries',
      roots: ['entity', 'account', 'dimension', 'entry', 'proposal', 'period', 'verify', 'audit-log'],
    },
    {
      id: 'commands-banking',
      title: 'Banks, queue and reconciliation',
      roots: ['source', 'rule', 'queue', 'reconcile', 'attach', 'import'],
    },
    {
      id: 'commands-subledger',
      title: 'Invoices, bills, claims and schedules',
      roots: ['counterparty', 'document', 'payment', 'claim', 'schedule', 'fx'],
    },
    {
      id: 'commands-reports',
      title: 'Reports and CPA export',
      roots: ['report', 'group', 'export'],
    },
    {
      id: 'commands-server',
      title: 'Server, tokens and introspection',
      roots: ['serve', 'mcp', 'token', 'procedures', 'version', 'exit-codes', 'schema'],
    },
  ];

  const topByName = new Map((cliData.subcommands || []).map((c) => [c.name, c]));

  for (const grp of groups) {
    collector.toc.push({ id: grp.id, text: grp.title });
    collector.headings.add(grp.id);
    out.push(headingHtml(2, grp.id, grp.title));

    for (const rootName of grp.roots) {
      const rootNode = topByName.get(rootName);
      if (!rootNode) continue;
      const leaves = flattenCLILeaves(rootNode, [rootNode.name]);
      for (const leaf of leaves) {
        const cmdText = `books ${leaf.path}`;
        const cmdId = `cmd-${slugify(leaf.path)}`;
        collector.headings.add(cmdId);
        const pos = (leaf.node.positionals || [])
          .map((p) => (p.required ? `<${p.name}>` : `[${p.name}]`))
          .join(' ');
        const usage = pos ? `${cmdText} ${pos}` : cmdText;
        const ownFlags = (leaf.node.flags || []).filter((f) => f.name !== '--help');

        collector.records.push({
          id: cmdId,
          page: '/docs/cli/',
          pageTitle: 'CLI',
          title: cmdText,
          identifier: leaf.path,
          section: grp.title,
          mono: true,
          body: `${cmdText} ${leaf.node.help || ''} ${ownFlags.map((f) => f.name).join(' ')}`,
          href: `/docs/cli/#${cmdId}`,
        });
        for (const f of ownFlags) {
          collector.records.push({
            id: `${cmdId}-${slugify(f.name)}`,
            page: '/docs/cli/',
            pageTitle: 'CLI',
            title: f.name,
            identifier: f.name,
            section: cmdText,
            mono: true,
            body: `${cmdText} ${f.name} ${(f.env || []).join(' ')} ${(f.enum || []).join(' ')} ${f.help || ''}`,
            href: `/docs/cli/#${cmdId}`,
          });
        }

        out.push(`<div class="cmd-block" id="${escapeHtml(cmdId)}">`);
        out.push(
          `<div class="cmd-head"><a class="heading-anchor cmd-name" href="#${escapeHtml(cmdId)}"><code>${escapeHtml(usage)}</code><span class="anchor-hash" aria-hidden="true">#</span></a>${leaf.node.dry_run ? '<span class="pill-neutral">--dry-run</span>' : ''}</div>`
        );
        if (leaf.node.help) {
          out.push(`<p class="cmd-desc">${escapeHtml(leaf.node.help)}</p>`);
        }
        if (ownFlags.length > 0) {
          out.push('<div class="table-wrap"><table class="doc-table doc-table-code doc-table-compact"><thead><tr><th>Flag</th><th>Details</th></tr></thead><tbody>');
          for (const f of ownFlags) {
            const label = f.short ? `${f.name}, ${f.short}` : f.name;
            const badges = [];
            const enums = (f.enum || []).filter(Boolean);
            if (f.required) badges.push('<span class="pill-accent">required</span>');
            if (enums.length) {
              badges.push(`values: ${enums.map((v) => `<code>${escapeHtml(v)}</code>`).join(', ')}`);
            }
            if (f.default) badges.push(`default: <code>${escapeHtml(f.default)}</code>`);
            if (f.env && f.env.length) badges.push(`env: ${f.env.map((e) => `<code>${escapeHtml(e)}</code>`).join(', ')}`);
            const metaLine = badges.length ? `<div class="flag-meta">${badges.join(' &middot; ')}</div>` : '';
            out.push(`<tr><td><code>${escapeHtml(label)}</code></td><td>${escapeHtml(f.help || '')}${metaLine}</td></tr>`);
          }
          out.push('</tbody></table></div>');
        }
        out.push('</div>');
      }
    }
  }

  return out.join('\n');
}

/* ---------- 2. REST API Reference ---------- */

const QUERY_DEFAULTS = {
  from: '2026-01-01',
  to: '2026-12-31',
  year: '2026',
  account_code: '1000',
  parent: 'northwind',
  poll_secret: 'sec_...',
  target_type: 'journal_entry',
  target_id: '01J...',
};

function resolveSchemaRef(spec, schema) {
  if (!schema) return null;
  if (schema.$ref && typeof schema.$ref === 'string') {
    const parts = schema.$ref.replace(/^#\//, '').split('/');
    let cur = spec;
    for (const p of parts) {
      cur = cur?.[p];
    }
    return cur || null;
  }
  return schema;
}

const TAG_DISPLAY_NAME = {
  Ingestion: 'Bank feeds',
  Subledger: 'Invoices, bills and contacts',
};

export function renderRESTReference(openapi, collector, restExamples = {}) {
  const paths = openapi.paths || {};
  const byTag = new Map();
  const methodOrder = ['get', 'post', 'patch', 'put', 'delete'];

  for (const [pathStr, pathItem] of Object.entries(paths)) {
    for (const method of methodOrder) {
      const op = pathItem[method];
      if (!op) continue;
      const rawTag = (op.tags && op.tags[0]) || 'General';
      const tag = TAG_DISPLAY_NAME[rawTag] || rawTag;
      if (!byTag.has(tag)) byTag.set(tag, []);
      byTag.get(tag).push({ method: method.toUpperCase(), path: pathStr, op });
    }
  }

  const preferredOrder = [
    'System',
    'Auth',
    'Tokens',
    'Entities',
    'Accounts',
    'Dimensions',
    'Journal Entries',
    'Proposals',
    'Periods',
    'Bank feeds',
    'Invoices, bills and contacts',
    'Reconciliations',
    'Expense Claims',
    'Attachments',
    'Schedules',
    'FX',
    'Reports',
    'Audit',
  ];

  const tags = Array.from(byTag.keys()).sort((a, b) => {
    const ia = preferredOrder.indexOf(a);
    const ib = preferredOrder.indexOf(b);
    if (ia >= 0 && ib >= 0) return ia - ib;
    if (ia >= 0) return -1;
    if (ib >= 0) return 1;
    return a.localeCompare(b);
  });

  const out = [];
  for (const tag of tags) {
    const tagId = `tag-${slugify(tag)}`;
    collector.toc.push({ id: tagId, text: tag });
    collector.headings.add(tagId);
    out.push(headingHtml(2, tagId, tag));

    const ops = byTag.get(tag).sort((a, b) => a.path.localeCompare(b.path) || a.method.localeCompare(b.method));
    for (const { method, path, op } of ops) {
      const epId = `ep-${slugify(`${method}-${path}`)}`;
      collector.headings.add(epId);
      const isRead = method === 'GET';
      const summary = op.summary || op.operationId || '';

      collector.records.push({
        id: epId,
        page: '/docs/rest/',
        pageTitle: 'REST API',
        title: `${method} ${path}`,
        identifier: path,
        section: tag,
        mono: true,
        body: `${method} ${path} ${summary} ${op.description || ''}`,
        href: `/docs/rest/#${epId}`,
      });

      const params = (op.parameters || []).filter((p) => p.name !== '$schema');
      const jsonBodySchema = op.requestBody?.content?.['application/json']?.schema;
      const bodyResolved = resolveSchemaRef(openapi, jsonBodySchema);
      const bodyProps = bodyResolved?.properties
        ? Object.entries(bodyResolved.properties).filter(([k]) => k !== '$schema')
        : [];
      const reqFields = new Set(bodyResolved?.required || []);

      // Context-aware path & required query parameters
      const codeReplacement = path.includes('/counterparties/{code}') ? 'acme-legal' : '6300';
      let examplePath = path
        .replace('{entity}', 'northwind')
        .replace('{id}', '01J...')
        .replace('{code}', codeReplacement)
        .replace('{slug}', 'class');

      const reqQuery = params.filter((p) => p.in === 'query' && p.required);
      if (reqQuery.length > 0) {
        const qs = reqQuery
          .map((p) => {
            const val = QUERY_DEFAULTS[p.name];
            if (!val) {
              throw new Error(
                `Missing required query default for ${method} ${path} parameter "${p.name}" in site/docs-src/reference.js`
              );
            }
            return `${p.name}=${val}`;
          })
          .join('&');
        examplePath = `${examplePath}?${qs}`;
      }

      const rawUrl = `http://127.0.0.1:8080${examplePath}`;
      const formattedUrl = examplePath.includes('?') ? `"${rawUrl}"` : rawUrl;
      const needsAuth = Array.isArray(op.security) && op.security.length > 0;
      const isBinaryUpload = Boolean(op.requestBody?.content?.['application/octet-stream']);
      const curlLines = [];
      if (isRead) {
        if (needsAuth) {
          curlLines.push(`curl ${formattedUrl} \\`);
          curlLines.push(`  -H "Authorization: Bearer $BOOKS_TOKEN"`);
        } else {
          curlLines.push(`curl ${formattedUrl}`);
        }
      } else {
        curlLines.push(`curl -X ${method} ${formattedUrl} \\`);
        if (needsAuth) {
          curlLines.push(`  -H "Authorization: Bearer $BOOKS_TOKEN" \\`);
        }
        if (isBinaryUpload) {
          curlLines.push(`  -H "Content-Type: application/pdf" \\`);
          curlLines.push(`  -H "X-Filename: receipt.pdf" \\`);
          curlLines.push(`  --data-binary @receipt.pdf`);
        } else if (bodyProps.length > 0) {
          const sample = op.operationId ? restExamples[op.operationId] : undefined;
          if (!sample) {
            throw new Error(
              `Missing verified REST example payload for operation "${op.operationId}" (${method} ${path}) in site/data/rest-examples.json`
            );
          }
          const payloadLines = JSON.stringify(sample, null, 2).split('\n');
          const indented = payloadLines
            .map((line, idx) => (idx === 0 ? line : `  ${line}`))
            .join('\n');
          curlLines.push(`  -H "Content-Type: application/json" \\`);
          curlLines.push(`  -d '${indented}'`);
        } else {
          curlLines[curlLines.length - 1] = curlLines[curlLines.length - 1].replace(/ \\$/, '');
        }
      }
      const curlCmd = curlLines.join('\n');
      const copyId = `copy-${epId}`;

      out.push(`<details class="endpoint-row" id="${escapeHtml(epId)}">`);
      const descSpan = summary ? `<span class="endpoint-desc">${formatInlineCode(summary)}</span>` : '';
      const breakablePath = escapeHtml(path).replace(/\//g, '/<wbr>');
      out.push(
        `<summary class="endpoint-summary"><span class="endpoint-main"><span class="endpoint-top"><span class="method-pill ${isRead ? 'method-get' : 'method-write'}">${escapeHtml(method)}</span><code class="endpoint-path">${breakablePath}</code></span>${descSpan}</span></summary>`
      );
      out.push('<div class="endpoint-body">');
      if (op.description && op.description !== summary) {
        out.push(`<p>${formatInlineCode(op.description)}</p>`);
      }
      if (params.length > 0) {
        const hasParamDesc = params.some((p) => Boolean(p.description));
        out.push('<p class="endpoint-subhead">Parameters</p>');
        out.push(
          `<div class="table-wrap"><table class="doc-table doc-table-code doc-table-compact endpoint-table"><thead><tr><th>Name</th><th>In</th><th>Type</th>${hasParamDesc ? '<th>Description</th>' : ''}</tr></thead><tbody>`
        );
        for (const p of params) {
          const pType = primarySchemaType(p.schema);
          const reqBadge = p.required ? ' <span class="pill-accent">required</span>' : '';
          out.push(
            `<tr><td data-col="Name"><code>${escapeHtml(p.name)}</code>${reqBadge}</td><td data-col="In">${escapeHtml(p.in)}</td><td data-col="Type"><code>${escapeHtml(pType)}</code></td>${hasParamDesc ? `<td data-col="Description">${formatInlineCode(p.description || '')}</td>` : ''}</tr>`
          );
        }
        out.push('</tbody></table></div>');
      }
      if (bodyProps.length > 0) {
        const hasBodyDesc = bodyProps.some(([, v]) => Boolean((resolveSchemaRef(openapi, v) || v)?.description));
        out.push('<p class="endpoint-subhead">JSON body</p>');
        out.push(
          `<div class="table-wrap"><table class="doc-table doc-table-code doc-table-compact endpoint-table"><thead><tr><th>Field</th><th>Type</th>${hasBodyDesc ? '<th>Description</th>' : ''}</tr></thead><tbody>`
        );
        for (const [k, v] of bodyProps) {
          const vr = resolveSchemaRef(openapi, v) || v;
          const tName = primarySchemaType(vr);
          const reqBadge = reqFields.has(k) ? ' <span class="pill-accent">required</span>' : '';
          out.push(
            `<tr><td data-col="Field"><code>${escapeHtml(k)}</code>${reqBadge}</td><td data-col="Type"><code>${escapeHtml(tName)}</code></td>${hasBodyDesc ? `<td data-col="Description">${formatInlineCode(vr?.description || '')}</td>` : ''}</tr>`
          );
        }
        out.push('</tbody></table></div>');
      }
      out.push(
        `<div class="code-panel"><div class="code-head"><span class="code-label">curl</span><button type="button" class="copy-btn" data-copy-target="${escapeHtml(copyId)}">Copy</button></div><pre id="${escapeHtml(copyId)}" class="code-pre">${highlightCode(curlCmd, 'bash')}</pre></div>`
      );
      out.push('</div></details>');
    }
  }

  return out.join('\n');
}

/* ---------- 3. Access Control Matrix & Packs ---------- */

export function renderAccessMatrix(accessData, collector) {
  const roles = accessData.roles || [];
  const perms = accessData.permissions || [];
  const packs = accessData.packs || [];
  const roleSets = roles.map((r) => new Set(r.permissions || []));

  const out = [];
  const mId = 'role-matrix';
  collector.toc.push({ id: mId, text: 'Role permission matrix' });
  collector.headings.add(mId);
  out.push(headingHtml(2, mId, 'Role permission matrix'));
  out.push('<p>Every CLI, REST, and MCP call checks the same role and pack intersection before touching the database.</p>');
  out.push('<div class="table-wrap"><table class="doc-table doc-table-code role-matrix"><thead><tr><th>Permission</th>');
  for (const r of roles) {
    out.push(`<th class="role-th">${escapeHtml(r.role)}</th>`);
  }
  out.push('</tr></thead><tbody>');
  for (const p of perms) {
    out.push(`<tr><td><code>${escapeHtml(p)}</code></td>`);
    for (const s of roleSets) {
      out.push(s.has(p) ? '<td class="role-yes">Yes</td>' : '<td class="role-no">&ndash;</td>');
    }
    out.push('</tr>');
  }
  out.push('</tbody></table></div>');

  const pId = 'api-packs';
  collector.toc.push({ id: pId, text: 'Scoped API packs' });
  collector.headings.add(pId);
  out.push(headingHtml(2, pId, 'Scoped API packs'));
  out.push('<p>Attach a pack with <code>--pack</code> when minting a token to further intersect its role permissions. Inspect live packs via <code>GET /v1/packs</code>.</p>');
  out.push('<div class="table-wrap"><table class="doc-table doc-table-code"><thead><tr><th>Pack</th><th>Purpose</th><th>Permissions</th></tr></thead><tbody>');
  for (const pk of packs) {
    const pkId = `pack-${slugify(pk.key)}`;
    collector.headings.add(pkId);
    collector.records.push({
      id: pkId,
      page: '/docs/access/',
      pageTitle: 'Access and keys',
      title: pk.key,
      identifier: pk.key,
      section: 'Scoped API packs',
      mono: true,
      body: `${pk.key} ${pk.title} ${pk.description}`,
      href: `/docs/access/#${pkId}`,
    });
    const permList = pk.permissions && pk.permissions.length
      ? pk.permissions.map((x) => `<code>${escapeHtml(x)}</code>`).join(', ')
      : 'All permissions granted by the token role';
    out.push(
      `<tr id="${escapeHtml(pkId)}"><td><code>${escapeHtml(pk.key)}</code></td><td>${escapeHtml(pk.description)}</td><td class="pack-perms">${permList}</td></tr>`
    );
  }
  out.push('</tbody></table></div>');

  return out.join('\n');
}

/* ---------- 4. Exit Codes Table ---------- */

export function renderExitCodes(errorsData, collector) {
  const out = [];
  out.push('<div class="table-wrap"><table class="doc-table doc-table-code"><thead><tr><th>Code</th><th>Name</th><th>Meaning</th></tr></thead><tbody>');
  for (const item of errorsData) {
    const id = `exit-${item.code}`;
    collector.headings.add(id);
    collector.records.push({
      id,
      page: '/docs/errors/',
      pageTitle: 'Exit codes and errors',
      title: `exit ${item.code} (${item.name})`,
      identifier: `exit ${item.code}`,
      section: 'Exit codes',
      mono: true,
      body: `exit ${item.code} ${item.name} ${item.description}`,
      href: `/docs/errors/#${id}`,
    });
    out.push(
      `<tr id="${escapeHtml(id)}"><td><code>${escapeHtml(item.code)}</code></td><td><code>${escapeHtml(item.name)}</code></td><td>${escapeHtml(item.description)}</td></tr>`
    );
  }
  out.push('</tbody></table></div>');
  return out.join('\n');
}

/* ---------- 5. MCP Tools & Resources ---------- */

export function renderMCPReference(mcpData, collector) {
  const out = [];
  const tId = 'mcp-tools';
  collector.toc.push({ id: tId, text: 'Tools reference' });
  collector.headings.add(tId);
  out.push(headingHtml(2, tId, 'Tools reference'));
  out.push(
    `<p>The MCP server (protocol <code>${escapeHtml(mcpData.protocol)}</code>) exposes ${mcpData.tools.length} semantic tools. None of them posts directly to the ledger.</p>`
  );

  for (const tool of mcpData.tools) {
    const id = `tool-${slugify(tool.name)}`;
    collector.headings.add(id);
    collector.records.push({
      id,
      page: '/docs/agents/',
      pageTitle: 'Agents and MCP',
      title: tool.name,
      identifier: tool.name,
      section: 'MCP tools',
      mono: true,
      body: `${tool.name} ${tool.description || ''}`,
      href: `/docs/agents/#${id}`,
    });

    out.push(`<div class="cmd-block" id="${escapeHtml(id)}">`);
    out.push(
      `<div class="cmd-head"><a class="heading-anchor cmd-name" href="#${escapeHtml(id)}"><code>${escapeHtml(tool.name)}</code><span class="anchor-hash" aria-hidden="true">#</span></a></div>`
    );
    out.push(`<p class="cmd-desc">${escapeHtml(tool.description || '')}</p>`);

    const props = tool.inputSchema?.properties ? Object.entries(tool.inputSchema.properties) : [];
    const reqSet = new Set(tool.inputSchema?.required || []);
    if (props.length > 0) {
      out.push('<div class="table-wrap"><table class="doc-table doc-table-code doc-table-compact"><thead><tr><th>Argument</th><th>Type</th><th>Description</th></tr></thead><tbody>');
      for (const [k, v] of props) {
        const typeStr = Array.isArray(v.type) ? v.type.join(' | ') : v.type || 'object';
        const reqBadge = reqSet.has(k) ? ' <span class="pill-accent">required</span>' : '';
        out.push(
          `<tr><td><code>${escapeHtml(k)}</code>${reqBadge}</td><td><code>${escapeHtml(typeStr)}</code></td><td>${escapeHtml(v.description || '')}</td></tr>`
        );
      }
      out.push('</tbody></table></div>');
    }
    out.push('</div>');
  }

  const rId = 'mcp-resources';
  collector.toc.push({ id: rId, text: 'Resource templates' });
  collector.headings.add(rId);
  out.push(headingHtml(2, rId, 'Resource templates'));
  out.push('<div class="table-wrap"><table class="doc-table doc-table-code"><thead><tr><th>URI template</th><th>Purpose</th></tr></thead><tbody>');
  for (const r of mcpData.resource_templates || []) {
    out.push(`<tr><td><code>${escapeHtml(r.uriTemplate)}</code></td><td>${escapeHtml(r.description || r.title || '')}</td></tr>`);
  }
  out.push('</tbody></table></div>');

  return out.join('\n');
}

/* ---------- 6. CSS Token Swatches (parsed live from web/src/styles/tokens.css) ---------- */

function parseTokensFromCSS(css) {
  const extractBlock = (selectorRe) => {
    const m = css.match(selectorRe);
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
  return { light, dark };
}

function isColorValue(v) {
  return /^(#[0-9a-fA-F]{3,8}|rgb\(|rgba\(|hsl\()/.test(v || '');
}

export function renderTokenSwatches(tokensCSS, collector) {
  const { light, dark } = parseTokensFromCSS(tokensCSS);
  const id = 'css-tokens';
  collector.toc.push({ id, text: 'Design tokens' });
  collector.headings.add(id);

  const out = [];
  out.push(headingHtml(2, id, 'Design tokens'));
  out.push(
    '<p>These default values come directly from <code>web/src/styles/tokens.css</code> inside <code>@layer books-base</code>. Override both <code>:root</code> and <code>[data-theme=\'dark\']</code> in your <code>--ui-css</code> stylesheet.</p>'
  );
  out.push(
    '<div class="skin-preview-bar"><button type="button" id="docs-skin-preview-btn" class="btn-secondary" aria-pressed="false">Preview on this page</button><span id="docs-skin-preview-note" class="t-small">Applies the espresso-brown <code>brand.css</code> tokens live to these docs.</span></div>'
  );
  out.push('<p class="token-table-caption">Default values</p>');
  out.push('<div class="table-wrap"><table class="doc-table doc-table-code token-table"><thead><tr><th>Token</th><th>Default light</th><th>Default dark</th></tr></thead><tbody>');

  for (const [key, lightVal] of light.entries()) {
    const darkVal = dark.get(key) || lightVal;
    const swLight = isColorValue(lightVal)
      ? `<span class="swatch" style="background:${escapeHtml(lightVal)}" aria-hidden="true"></span>`
      : '';
    const swDark = isColorValue(darkVal)
      ? `<span class="swatch" style="background:${escapeHtml(darkVal)}" aria-hidden="true"></span>`
      : '';
    out.push(
      `<tr><td><code>${escapeHtml(key)}</code></td><td class="token-cell">${swLight}<code>${escapeHtml(lightVal)}</code></td><td class="token-cell">${swDark}<code>${escapeHtml(darkVal)}</code></td></tr>`
    );
  }
  out.push('</tbody></table></div>');
  return out.join('\n');
}

/* ---------- 7. Environment Variables Reference ---------- */

export function renderEnvVars(cliData, collector) {
  const envMap = new Map();
  const collectFlags = (flags, scope) => {
    for (const f of flags || []) {
      for (const e of f.env || []) {
        if (!envMap.has(e)) {
          envMap.set(e, { env: e, flag: f.name, def: f.default || '', help: f.help || '', scope });
        }
      }
    }
  };
  collectFlags(cliData.flags, 'Global');
  const serveNode = (cliData.subcommands || []).find((c) => c.name === 'serve');
  if (serveNode) collectFlags(serveNode.flags, 'serve');

  envMap.set('BOOKS_KEYRING_BACKEND', {
    env: 'BOOKS_KEYRING_BACKEND',
    flag: '',
    def: 'os-keychain',
    help: 'Set to "file" to force the encrypted file keyring instead of the OS keychain (useful on headless Linux).',
    scope: 'Auth',
  });

  const rows = Array.from(envMap.values()).sort((a, b) => a.env.localeCompare(b.env));
  const out = [];
  out.push('<div class="table-wrap"><table class="doc-table doc-table-code"><thead><tr><th>Variable</th><th>Flag</th><th>Default</th><th>Description</th></tr></thead><tbody>');
  for (const r of rows) {
    const id = `env-${slugify(r.env)}`;
    collector.headings.add(id);
    collector.records.push({
      id,
      page: '/docs/configuration/',
      pageTitle: 'Configuration',
      title: r.env,
      identifier: r.env,
      section: 'Environment variables',
      mono: true,
      body: `${r.env} ${r.flag} ${r.help}`,
      href: `/docs/configuration/#${id}`,
    });
    out.push(
      `<tr id="${escapeHtml(id)}"><td><code>${escapeHtml(r.env)}</code></td><td>${r.flag ? `<code>${escapeHtml(r.flag)}</code>` : '&ndash;'}</td><td>${r.def ? `<code>${escapeHtml(r.def)}</code>` : '&ndash;'}</td><td>${escapeHtml(r.help)}</td></tr>`
    );
  }
  out.push('</tbody></table></div>');
  return out.join('\n');
}
