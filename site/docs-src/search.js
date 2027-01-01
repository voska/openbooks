// Build-time search index producer for /docs/search-index.json.

export function buildSearchIndex(pages) {
  const seen = new Set();
  const items = [];

  for (const page of pages) {
    for (const r of page.records || []) {
      const key = `${r.href}|${r.title}`;
      if (seen.has(key)) continue;
      seen.add(key);
      items.push({
        t: r.title,
        i: r.identifier || '',
        p: r.pageTitle,
        s: r.section || '',
        m: r.meta || '',
        c: r.mono ? 1 : 0,
        h: r.href,
        b: String(r.body || '').replace(/\s+/g, ' ').trim().slice(0, 260),
      });
    }
  }

  return items;
}
