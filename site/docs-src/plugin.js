// Vite plugin that compiles docs-src/pages/*.md + site/data/*.json into virtual HTML pages
// at /docs/<slug>/index.html and emits /docs/search-index.json.

import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { FLAT_NAV } from './nav.js';
import { loadReferenceData } from './reference.js';
import { renderMarkdownPage } from './markdown.js';
import { renderDocsPage } from './layout.js';
import { buildSearchIndex } from './search.js';
import { validateDocs } from './validate.js';

const __dirname = dirname(fileURLToPath(import.meta.url));
const SITE_DIR = resolve(__dirname, '..');
const PAGES_DIR = resolve(__dirname, 'pages');

function compileAllPages() {
  const refData = loadReferenceData();
  const pages = [];
  const byVirtualId = new Map();
  const byUrlPath = new Map();

  for (const item of FLAT_NAV) {
    const filePath = resolve(PAGES_DIR, item.file);
    const raw = readFileSync(filePath, 'utf8');
    const page = renderMarkdownPage({
      raw,
      slug: item.slug,
      pageHref: item.href,
      pageTitle: item.title,
      refData,
    });
    const html = renderDocsPage(page);
    const virtualPath = item.slug
      ? resolve(SITE_DIR, 'docs', item.slug, 'index.html')
      : resolve(SITE_DIR, 'docs', 'index.html');
    const entryKey = item.slug ? `docs/${item.slug}` : 'docs/index';

    const compiled = { ...page, html, virtualPath, entryKey };
    pages.push(compiled);
    byVirtualId.set(virtualPath, compiled);
    byUrlPath.set(item.href, compiled);
    byUrlPath.set(item.href.replace(/\/$/, ''), compiled);
    byUrlPath.set(`${item.href}index.html`, compiled);
  }

  validateDocs({ pagesDir: PAGES_DIR, pages, cliData: refData.cli });
  const searchIndex = buildSearchIndex(pages);

  return { pages, byVirtualId, byUrlPath, searchIndex };
}

export function docsPlugin() {
  let compiled = null;
  const ensureCompiled = () => {
    if (!compiled) compiled = compileAllPages();
    return compiled;
  };

  return {
    name: 'openbooks-docs',
    config() {
      const state = ensureCompiled();
      const inputs = {
        main: resolve(SITE_DIR, 'index.html'),
        docsRedirect: resolve(SITE_DIR, 'docs.html'),
      };
      for (const page of state.pages) {
        inputs[page.entryKey] = page.virtualPath;
      }
      return {
        build: {
          rollupOptions: {
            input: inputs,
          },
        },
      };
    },
    buildStart() {
      compiled = compileAllPages();
    },
    resolveId(id) {
      const state = ensureCompiled();
      if (state.byVirtualId.has(id)) return id;
      const abs = resolve(SITE_DIR, id.replace(/^\//, ''));
      if (state.byVirtualId.has(abs)) return abs;
      return null;
    },
    load(id) {
      const state = ensureCompiled();
      const page = state.byVirtualId.get(id);
      if (page) return page.html;
      return null;
    },
    generateBundle() {
      const state = ensureCompiled();
      this.emitFile({
        type: 'asset',
        fileName: 'docs/search-index.json',
        source: JSON.stringify(state.searchIndex),
      });
    },
    configureServer(server) {
      server.watcher.add(PAGES_DIR);
      server.watcher.on('change', (file) => {
        if (file.startsWith(PAGES_DIR) || file.startsWith(__dirname)) {
          compiled = null;
          server.ws.send({ type: 'full-reload' });
        }
      });

      server.middlewares.use(async (req, res, next) => {
        const url = (req.url || '/').split('?')[0];
        if (url === '/docs/search-index.json') {
          const state = ensureCompiled();
          res.setHeader('Content-Type', 'application/json; charset=utf-8');
          res.end(JSON.stringify(state.searchIndex));
          return;
        }
        if (url.startsWith('/docs') && !url.endsWith('.html') && !url.includes('.')) {
          const state = ensureCompiled();
          const page = state.byUrlPath.get(url) || state.byUrlPath.get(`${url}/`);
          if (page) {
            const transformed = await server.transformIndexHtml(url, page.html);
            res.setHeader('Content-Type', 'text/html; charset=utf-8');
            res.end(transformed);
            return;
          }
        }
        next();
      });
    },
  };
}
