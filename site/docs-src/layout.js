// Shared HTML page shell for all /docs/* pages.
import { escapeHtml } from './highlight.js';
import { DOCS_NAV, FLAT_NAV, OLD_ANCHOR_SLUGS } from './nav.js';
import {
  SITE_ORIGIN,
  buildDocsBreadcrumbs,
  buildDocsJsonLd,
  ogImageAltForDocs,
  ogImagePathForDocs,
  renderFaviconHead,
  renderSocialMeta,
  serializeJsonLd,
} from './seo.js';

function renderSidebarNav(currentHref) {
  return DOCS_NAV.map((group) => {
    const links = group.items
      .map((item) => {
        const href = item.slug ? `/docs/${item.slug}/` : '/docs/';
        const active = href === currentHref ? ' aria-current="page"' : '';
        return `<a class="rail-item" href="${href}"${active}>${escapeHtml(item.title)}</a>`;
      })
      .join('\n          ');
    return `<div class="nav-group"><div class="nav-group-label">${escapeHtml(group.group)}</div>\n          ${links}\n        </div>`;
  }).join('\n        ');
}

function renderBreadcrumbs(breadcrumbs) {
  if (!breadcrumbs || breadcrumbs.length === 0) return '';
  const items = breadcrumbs
    .map((crumb, idx) => {
      const isLast = idx === breadcrumbs.length - 1;
      if (isLast) {
        return `<li aria-current="page">${escapeHtml(crumb.name)}</li>`;
      }
      return `<li><a href="${escapeHtml(crumb.href)}">${escapeHtml(crumb.name)}</a></li>`;
    })
    .join('\n          ');
  return `
        <nav class="docs-crumbs" aria-label="Breadcrumb">
          <ol>
            ${items}
          </ol>
        </nav>`;
}

function renderTOC(toc) {
  if (!toc || toc.length < 3) return { aside: '', inline: '' };
  const items = toc
    .map((h) => `<a class="toc-link" href="#${escapeHtml(h.id)}">${escapeHtml(h.text)}</a>`)
    .join('\n            ');

  const aside = `
      <aside class="docs-toc" aria-label="On this page">
        <div class="toc-heading">On this page</div>
        <nav class="toc-list">
          ${items}
        </nav>
      </aside>`;

  const inline = `
      <details class="docs-toc-inline">
        <summary>On this page</summary>
        <nav class="toc-list">
          ${items}
        </nav>
      </details>`;

  return { aside, inline };
}

function renderPrevNext(currentHref) {
  const idx = FLAT_NAV.findIndex((i) => i.href === currentHref);
  if (idx < 0) return '';
  const prev = idx > 0 ? FLAT_NAV[idx - 1] : null;
  const next = idx < FLAT_NAV.length - 1 ? FLAT_NAV[idx + 1] : null;
  const prevHtml = prev
    ? `<a class="pager-link pager-prev" href="${prev.href}"><span class="pager-dir">&larr; Previous</span><span class="pager-title">${escapeHtml(prev.title)}</span></a>`
    : '<span></span>';
  const nextHtml = next
    ? `<a class="pager-link pager-next" href="${next.href}"><span class="pager-dir">Next &rarr;</span><span class="pager-title">${escapeHtml(next.title)}</span></a>`
    : '<span></span>';
  return `<nav class="docs-pager" aria-label="Documentation pagination">${prevHtml}${nextHtml}</nav>`;
}

function renderLegacyAnchorRedirect(slug) {
  if (slug !== '') return '';
  const slugsJson = JSON.stringify(OLD_ANCHOR_SLUGS);
  return `
    <script>
      (function () {
        var s = (location.hash || '').slice(1).toLowerCase();
        var known = ${slugsJson};
        if (known.indexOf(s) >= 0) location.replace('/docs/' + s + '/');
      })();
    </script>`;
}

export function getDocsPageTitle(page) {
  if (page.seoTitle) return page.seoTitle;
  return page.slug === ''
    ? 'OpenBooks Documentation — Guides & Reference'
    : `${page.title} — OpenBooks Docs`;
}

export function renderDocsPage(page) {
  const sidebarHtml = renderSidebarNav(page.href);
  const breadcrumbs = buildDocsBreadcrumbs(page);
  const breadcrumbHtml = renderBreadcrumbs(breadcrumbs);
  const { aside: tocAside, inline: tocInline } = renderTOC(page.toc);
  const pagerHtml = renderPrevNext(page.href);
  const pageTitle = getDocsPageTitle(page);
  const metaDesc = page.description || 'OpenBooks self-hosted double-entry accounting documentation.';
  const canonicalUrl = `${SITE_ORIGIN}${page.href}`;
  const ogImagePath = ogImagePathForDocs(page.slug);
  const ogImageUrl = `${SITE_ORIGIN}${ogImagePath}`;
  const ogImageAlt = ogImageAltForDocs(page.title, page.card);
  const ogTitle = page.slug === '' ? 'OpenBooks Documentation' : `${page.title} — OpenBooks`;
  const ogType = page.slug === '' ? 'website' : 'article';
  const faviconHead = renderFaviconHead();
  const socialMeta = renderSocialMeta({
    canonicalUrl,
    ogType,
    ogTitle,
    description: metaDesc,
    ogImagePath,
    ogImageAlt,
  });
  const jsonLd = serializeJsonLd(
    buildDocsJsonLd({
      page,
      canonicalUrl,
      ogImageUrl,
      dateModified: page.lastmod,
      breadcrumbs,
    })
  );
  const legacyHashScript = renderLegacyAnchorRedirect(page.slug);

  return `<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>${escapeHtml(pageTitle)}</title>
    <meta name="description" content="${escapeHtml(metaDesc)}" />
    ${socialMeta}
    ${faviconHead}
    <script type="application/ld+json">${jsonLd}</script>
    <script>
      (function () {
        try {
          var saved = localStorage.getItem('obk_site_theme');
          var dark =
            saved === 'dark' ||
            (saved !== 'light' &&
              window.matchMedia &&
              window.matchMedia('(prefers-color-scheme: dark)').matches);
          if (dark) document.documentElement.setAttribute('data-theme', 'dark');
        } catch (e) {}
      })();
    </script>${legacyHashScript}
  </head>
  <body class="docs-body">
    <a class="skip-link" href="#docs-main">Skip to content</a>

    <header class="docs-header">
      <div class="docs-header-inner">
        <div class="docs-header-left">
          <button
            type="button"
            id="docs-menu-btn"
            class="icon-btn docs-menu-btn"
            aria-label="Open navigation menu"
            aria-controls="docs-drawer"
          >
            <svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true">
              <path d="M3.5 5.5H16.5M3.5 10H16.5M3.5 14.5H16.5" />
            </svg>
          </button>

          <a href="/" class="brand-link">
            <svg width="24" height="24" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <rect x="1" y="1" width="14" height="14" rx="4" fill="var(--accent)" />
              <rect x="4" y="5.25" width="8" height="2" rx="1" fill="var(--on-accent)" />
              <rect x="4" y="8.75" width="8" height="2" rx="1" fill="var(--on-accent)" />
            </svg>
            <span>OpenBooks</span>
          </a>
        </div>

        <button
          type="button"
          id="docs-search-trigger"
          class="docs-search-trigger"
          aria-label="Search documentation"
          aria-keyshortcuts="Meta+K Control+K /"
        >
          <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <circle cx="7.25" cy="7.25" r="4.75" />
            <path d="M13.75 13.75L10.75 10.75" />
          </svg>
          <span class="search-trigger-label">Search docs</span>
          <kbd class="search-kbd" aria-hidden="true">/</kbd>
        </button>

        <nav class="nav-links" aria-label="Primary">
          <a href="/docs/" class="nav-link" aria-current="page">Docs</a>
          <a href="https://github.com/voska/openbooks" class="nav-link">GitHub</a>
          <button type="button" id="theme-toggle" class="theme-btn" aria-label="Switch theme">
            <svg data-icon="moon" width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M14.5 10.75A5.75 5.75 0 0 1 7.25 3.5a5.75 5.75 0 1 0 7.25 7.25Z" />
            </svg>
            <svg data-icon="sun" width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" style="display: none" aria-hidden="true">
              <circle cx="9" cy="9" r="3.25" />
              <path d="M9 2.25V3.75M9 14.25V15.75M2.25 9H3.75M14.25 9H15.75M4.2 4.2L5.3 5.3M12.7 12.7L13.8 13.8M13.8 4.2L12.7 5.3M5.3 12.7L4.2 13.8" />
            </svg>
          </button>
        </nav>
      </div>
    </header>

    <div class="docs-shell">
      <aside class="docs-rail" aria-label="Documentation navigation">
        ${sidebarHtml}
      </aside>

      <main id="docs-main" class="docs-content">${breadcrumbHtml}
        <article class="docs-article">
          <h1 class="docs-h1">${escapeHtml(page.title)}</h1>
          ${page.description ? `<p class="docs-lead">${escapeHtml(page.description)}</p>` : ''}
          ${tocInline}
          <div class="docs-prose">
            ${page.html}
          </div>
          ${pagerHtml}
        </article>

        <footer class="site-footer docs-footer">
          <div class="footer-left">
            <svg width="20" height="20" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <rect x="1" y="1" width="14" height="14" rx="4" fill="var(--accent)" />
              <rect x="4" y="5.25" width="8" height="2" rx="1" fill="var(--on-accent)" />
              <rect x="4" y="8.75" width="8" height="2" rx="1" fill="var(--on-accent)" />
            </svg>
            <span>OpenBooks &middot; Apache-2.0</span>
          </div>
          <div class="footer-links">
            <a href="/">Home</a>
            <a href="https://github.com/voska/openbooks">GitHub</a>
            <a href="https://github.com/voska/openbooks/releases">Releases</a>
            <a href="/llms.txt">llms.txt</a>
          </div>
        </footer>
      </main>
      ${tocAside}
    </div>

    <dialog id="docs-drawer" class="docs-drawer" aria-label="Documentation navigation">
      <div class="docs-drawer-head">
        <span class="docs-drawer-title">Documentation</span>
        <button type="button" id="docs-drawer-close" class="icon-btn" aria-label="Close navigation menu">
          <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true">
            <path d="M4.5 4.5L13.5 13.5M13.5 4.5L4.5 13.5" />
          </svg>
        </button>
      </div>
      <div class="docs-drawer-body">
        ${sidebarHtml}
      </div>
    </dialog>

    <dialog id="docs-search-dialog" class="search-dialog" aria-label="Search documentation">
      <div class="search-input-row">
        <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <circle cx="7.25" cy="7.25" r="4.75" />
          <path d="M13.75 13.75L10.75 10.75" />
        </svg>
        <input
          id="docs-search-input"
          class="search-input"
          type="search"
          role="combobox"
          aria-expanded="true"
          aria-autocomplete="list"
          aria-controls="docs-search-results"
          aria-activedescendant=""
          placeholder="Search commands, flags, endpoints, exit codes..."
          autocomplete="off"
          spellcheck="false"
        />
        <button type="button" id="docs-search-close" class="search-esc">Esc</button>
      </div>
      <div id="docs-search-results" class="search-results" role="listbox" aria-label="Search results"></div>
    </dialog>

    <script type="module" src="/src/docs.js"></script>
  </body>
</html>`;
}
