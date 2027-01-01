// Single source of truth for OpenBooks docs IA (sidebar, prev/next, Vite inputs, redirects).

export const DOCS_NAV = [
  {
    group: 'Start',
    items: [
      { slug: '', title: 'Overview', file: 'index.md' },
      { slug: 'install', title: 'Install', file: 'install.md' },
      { slug: 'quickstart', title: 'Quickstart', file: 'quickstart.md' },
      { slug: 'quickbooks', title: 'Move from QuickBooks', file: 'quickbooks.md' },
    ],
  },
  {
    group: 'Keep the books',
    items: [
      { slug: 'companies', title: 'Companies and accounts', file: 'companies.md' },
      { slug: 'entries', title: 'Journal entries', file: 'entries.md' },
      { slug: 'banking', title: 'Banks and reconciliation', file: 'banking.md' },
      { slug: 'invoices-bills', title: 'Invoices, bills and reimbursements', file: 'invoices-bills.md' },
      { slug: 'close', title: 'Reports and close', file: 'close.md' },
    ],
  },
  {
    group: 'Connect',
    items: [
      { slug: 'agents', title: 'Agents and MCP', file: 'mcp-agents.md' },
      { slug: 'rest', title: 'REST API', file: 'rest.md' },
      { slug: 'interface', title: 'Interface', file: 'interface.md' },
    ],
  },
  {
    group: 'Run a server',
    items: [
      { slug: 'self-hosting', title: 'Self-hosting', file: 'self-hosting.md' },
      { slug: 'access', title: 'Access and keys', file: 'access.md' },
    ],
  },
  {
    group: 'Reference',
    items: [
      { slug: 'cli', title: 'CLI', file: 'cli.md' },
      { slug: 'configuration', title: 'Configuration', file: 'configuration.md' },
      { slug: 'errors', title: 'Exit codes and errors', file: 'errors.md' },
    ],
  },
];

export const FLAT_NAV = DOCS_NAV.flatMap((g) =>
  g.items.map((item) => ({
    ...item,
    group: g.group,
    href: item.slug ? `/docs/${item.slug}/` : '/docs/',
  }))
);

export const OLD_ANCHOR_SLUGS = [
  'quickstart',
  'cli',
  'rest',
  'agents',
  'self-hosting',
  'interface',
  'quickbooks',
];
