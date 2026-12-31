# OpenBooks

Self-hosted double-entry accounting in a single binary, for people and AI agents.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/home-dark.png">
  <img src="docs/assets/home-light.png" alt="OpenBooks Home showing cash, profit by month, and items that need review">
</picture>

OpenBooks runs on a local SQLite file or a PostgreSQL server. Use it from the browser, the command line, a REST API, or an MCP client.

[Website](https://books.cash) · [Documentation](https://books.cash/docs.html) · [Releases](https://github.com/voska/openbooks/releases)

## Quickstart

```bash
brew install voska/tap/books
books setup --name "Northwind Advisory, LLC" --slug northwind --type smllc --dir ./northwind
books entry post --date 2026-12-29 --desc "December legal retainer" \
  --debit 6300:2750.00 --credit 2000:2750.00
books serve --allow-local-owner   # local use only; opens on http://127.0.0.1:8080
```

## Three ways in

| Surface | Use it for | Start here |
|---|---|---|
| **CLI** | Scripts, imports, and daily bookkeeping | `books schema --json` |
| **REST** | Apps, scripts, and external integrations | `/v1/docs` (OpenAPI 3.1) |
| **MCP** | Agents that inspect books and draft entries | `/mcp` (MCP `2026-07-28`) |

### Connect an agent

The MCP server exposes 12 tools, and none of them posts directly to the ledger. An agent reads reports, previews an entry, and submits a proposal. Approval must come from a different identity.

```bash
books token create --label bookkeeper-agent --role agent_proposer
books serve --allow-local-owner
claude mcp add --transport http openbooks http://127.0.0.1:8080/mcp \
  --header "Authorization: Bearer obk_live_..."
```

> `--allow-local-owner` is for your own machine only. An agent with shell access or a `--stdio` connection acts as the local owner, so issue a scoped `agent_proposer` token to keep roles separate.

## What the ledger enforces

| Rule | Enforced by |
|---|---|
| Debits equal credits | Database trigger |
| Posted entries cannot be edited or deleted | Database trigger |
| Closed periods reject new entries* | Database trigger |
| Audit log rows are append-only | Database trigger |
| Nobody approves their own proposal | Service layer |
| Foreign currency entries require an explicit FX rate | Service layer |
| Bank reconciliations finalize at zero variance | Service layer |

*\*A `soft_close` lock still accepts adjusting journal entries (`--adjusting`).*

All money values are stored as integer minor units (`int64`), never floating-point numbers.

`books verify` checks the SHA-256 audit hash chain, posted entry balances, and intercompany pairs. Older CLIs can exit 0 even when a v0.2.0 server reports `"healthy": false`. Upgrade the CLI to match the server.

In automation, require both exit 0 and `"healthy": true`. Set `BOOKS_SERVER` to the server URL and `BOOKS_TOKEN` to a token for that server, then check the report with `jq`. The example ignores saved profiles and `BOOKS_DB`, because a database set in either one overrides `--server`.

Run this example in a script. If you paste it into an interactive shell, `exit` closes the shell on failure.

```sh
report=$(BOOKS_CONFIG=/dev/null BOOKS_DB= BOOKS_PROFILE= books verify --server "${BOOKS_SERVER:?}" --json --results-only) &&
  printf '%s\n' "$report" | jq -e '.healthy == true' || exit
```

## Interface

OpenBooks embeds its web UI inside the Go binary, or lets you override it without forking:

| Flag | Result |
|---|---|
| `--ui-css ./brand.css` | Override `@layer books-base` CSS tokens live via `/custom.css` |
| `--ui-dir ./dist` | Serve your own static frontend while keeping `/v1/*` and `/mcp` intact |
| `--no-ui` | Run headless API and MCP only (pair with `--cors-origin`) |

## Deploy

### Docker Compose (PostgreSQL 16 + RustFS)

```bash
cp .env.example .env
# Set POSTGRES_PASSWORD, RUSTFS_ACCESS_KEY, RUSTFS_SECRET_KEY, and BOOKS_MASTER_KEY
docker compose up -d
# Create the openbooks-blobs bucket in RustFS (http://127.0.0.1:9001) for receipt uploads

# Create your first company and issue an owner token for the browser UI
docker compose exec books books entity create northwind --name "Northwind Advisory, LLC" --type smllc
docker compose exec books books token create --label owner --role owner
```

### Kubernetes (Helm)

A Helm chart lives in [charts/openbooks](charts/openbooks/) and publishes to `oci://ghcr.io/voska/charts/openbooks` on release tags:

```bash
helm upgrade --install openbooks oci://ghcr.io/voska/charts/openbooks \
  -n openbooks --create-namespace \
  -f ./values.yaml
```

### Upgrade note: remembered sign-ins

The web UI now remembers your token only if you check **Remember token on this browser** when you sign in. Earlier versions checked the box for you. Tokens that a browser already remembered stay saved after the upgrade:

- On a shared computer, open OpenBooks and choose **Sign out**.
- If you no longer have access to that browser, find the token's ID with `books token list` and run `books token revoke <id>`.

## Import from QuickBooks

```bash
books import qbo --dir ./qbo-export
```

The importer loads your Chart of Accounts, dimensions, counterparties, and historical entries, then compares OpenBooks' Trial Balance against QuickBooks Online. If any account differs, the command exits non-zero and prints the exact variances.

## What it covers (and doesn't)

- **Ledger:** multiple companies, multi-currency FX, period locks, reversals, ASC 810 consolidations
- **Subledgers:** invoices, bills, payments, reimbursements, receipt vault, amortization schedules
- **Feeds:** Mercury, Stripe, Plaid, SimpleFIN, Brex, Airwallex, OFX/QFX/QBO, CSV
- **Year end:** cash and accrual P&L, Balance Sheet, Trial Balance, Cash Flow, 1099 summary, CPA ZIP packet

**Not included:** running payroll, filing tax returns, calculating sales tax, or tracking inventory.

## Development

```bash
make ci              # fmt-check + golangci-lint + go test -race (SQLite & PostgreSQL) + build
make build-web build # build embedded Web UI and static bin/books
```

Install the canonical agent skill from [skills/books/](skills/books/).

## License

Apache-2.0 — see [LICENSE](LICENSE).
