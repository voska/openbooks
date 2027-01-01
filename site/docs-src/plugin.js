// Vite plugin that compiles docs-src/pages/*.md + site/data/*.json into virtual HTML pages
// at /docs/<slug>/index.html, injects homepage JSON-LD, and emits:
//   - /docs/search-index.json
//   - /sitemap.xml (canonical HTML pages only, honest git lastmod)
//   - /llms.txt, /llms-full.txt, /docs/*.md, /openapi.json (developer/agent docs mirrors)

import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { escapeHtml } from './highlight.js';
import { FLAT_NAV } from './nav.js';
import { loadReferenceData } from './reference.js';
import { renderMarkdownPage } from './markdown.js';
import { renderDocsPage } from './layout.js';
import { buildSearchIndex } from './search.js';
import { validateDocs } from './validate.js';
import {
  SITE_ORIGIN,
  buildHomeJsonLd,
  buildLlmsFullTxt,
  buildLlmsTxt,
  getDocsPageLastMod,
  getHomeLastMod,
  getReleaseVersion,
  markdownMirrorPath,
  renderCleanMarkdown,
  renderSitemapXml,
  serializeJsonLd,
} from './seo.js';

const __dirname = dirname(fileURLToPath(import.meta.url));
const SITE_DIR = resolve(__dirname, '..');
const PAGES_DIR = resolve(__dirname, 'pages');
const OPENAPI_PATH = resolve(SITE_DIR, 'data/openapi.json');

function compileAllPages() {
  const refData = loadReferenceData();
  const version = getReleaseVersion();
  const homeLastMod = getHomeLastMod();
  const pages = [];
  const byVirtualId = new Map();
  const byUrlPath = new Map();
  const markdownByUrl = new Map();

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
    const lastmod = getDocsPageLastMod(item);
    const canonicalUrl = `${SITE_ORIGIN}${item.href}`;
    const cleanMarkdown = renderCleanMarkdown({
      body: page.rawBody,
      title: page.title,
      description: page.description,
      canonicalUrl,
      refData,
    });
    const pageWithMeta = { ...page, lastmod, cleanMarkdown };
    const html = renderDocsPage(pageWithMeta);
    const virtualPath = item.slug
      ? resolve(SITE_DIR, 'docs', item.slug, 'index.html')
      : resolve(SITE_DIR, 'docs', 'index.html');
    const entryKey = item.slug ? `docs/${item.slug}` : 'docs/index';
    const mdFile = markdownMirrorPath(item.slug);

    const compiled = { ...pageWithMeta, html, virtualPath, entryKey, mdFile };
    pages.push(compiled);
    byVirtualId.set(virtualPath, compiled);
    byUrlPath.set(item.href, compiled);
    byUrlPath.set(item.href.replace(/\/$/, ''), compiled);
    byUrlPath.set(`${item.href}index.html`, compiled);
    markdownByUrl.set(`/${mdFile}`, cleanMarkdown);
  }

  const sitemapEntries = [
    { loc: `${SITE_ORIGIN}/`, lastmod: homeLastMod },
    ...pages.map((p) => ({
      loc: `${SITE_ORIGIN}${p.href}`,
      lastmod: p.lastmod,
    })),
  ];
  const sitemapXml = renderSitemapXml(sitemapEntries);
  const llmsTxt = buildLlmsTxt(pages, version);
  const llmsFullTxt = buildLlmsFullTxt(pages, version);
  const openapiRaw = readFileSync(OPENAPI_PATH, 'utf8');
  const homeJsonLd = serializeJsonLd(buildHomeJsonLd({ version, dateModified: homeLastMod }));
  const searchIndex = buildSearchIndex(pages);

  validateDocs({
    siteDir: SITE_DIR,
    pagesDir: PAGES_DIR,
    pages,
    cliData: refData.cli,
    llmsTxt,
    sitemapXml,
    homeJsonLd,
  });

  return {
    pages,
    byVirtualId,
    byUrlPath,
    markdownByUrl,
    searchIndex,
    sitemapXml,
    llmsTxt,
    llmsFullTxt,
    openapiRaw,
    homeJsonLd,
    setupPrompt: refData.setupPrompt,
  };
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
        notFound: resolve(SITE_DIR, '404.html'),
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
    transformIndexHtml(html) {
      let out = html;
      if (out.includes('<!-- @seo:home-jsonld -->')) {
        const state = ensureCompiled();
        out = out.replace(
          '<!-- @seo:home-jsonld -->',
          `<script type="application/ld+json">${state.homeJsonLd}</script>`
        );
      }
      if (out.includes('<!-- @content:setup-prompt -->')) {
        const state = ensureCompiled();
        out = out.replace('<!-- @content:setup-prompt -->', escapeHtml(state.setupPrompt));
      }
      return out;
    },
    generateBundle() {
      const state = ensureCompiled();
      this.emitFile({
        type: 'asset',
        fileName: 'docs/search-index.json',
        source: JSON.stringify(state.searchIndex),
      });
      this.emitFile({
        type: 'asset',
        fileName: 'sitemap.xml',
        source: state.sitemapXml,
      });
      this.emitFile({
        type: 'asset',
        fileName: 'llms.txt',
        source: state.llmsTxt,
      });
      this.emitFile({
        type: 'asset',
        fileName: 'llms-full.txt',
        source: state.llmsFullTxt,
      });
      this.emitFile({
        type: 'asset',
        fileName: 'openapi.json',
        source: state.openapiRaw,
      });
      for (const page of state.pages) {
        this.emitFile({
          type: 'asset',
          fileName: page.mdFile,
          source: page.cleanMarkdown,
        });
      }
    },
    configureServer(server) {
      server.watcher.add(PAGES_DIR);
      server.watcher.add(resolve(SITE_DIR, 'public/setup-prompt.txt'));
      server.watcher.on('change', (file) => {
        if (file.startsWith(PAGES_DIR) || file.startsWith(__dirname) || file.endsWith('setup-prompt.txt')) {
          compiled = null;
          server.ws.send({ type: 'full-reload' });
        }
      });

      server.middlewares.use(async (req, res, next) => {
        const url = (req.url || '/').split('?')[0];
        const state = ensureCompiled();
        if (url === '/docs/search-index.json') {
          res.setHeader('Content-Type', 'application/json; charset=utf-8');
          res.end(JSON.stringify(state.searchIndex));
          return;
        }
        if (url === '/sitemap.xml') {
          res.setHeader('Content-Type', 'application/xml; charset=utf-8');
          res.end(state.sitemapXml);
          return;
        }
        if (url === '/llms.txt') {
          res.setHeader('Content-Type', 'text/plain; charset=utf-8');
          res.end(state.llmsTxt);
          return;
        }
        if (url === '/llms-full.txt') {
          res.setHeader('Content-Type', 'text/plain; charset=utf-8');
          res.end(state.llmsFullTxt);
          return;
        }
        if (url === '/openapi.json') {
          res.setHeader('Content-Type', 'application/json; charset=utf-8');
          res.end(state.openapiRaw);
          return;
        }
        if (state.markdownByUrl.has(url)) {
          res.setHeader('Content-Type', 'text/markdown; charset=utf-8');
          res.end(state.markdownByUrl.get(url));
          return;
        }
        if (url.startsWith('/docs') && !url.endsWith('.html') && !url.includes('.')) {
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
