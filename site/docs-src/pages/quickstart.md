---
title: Quickstart
seoTitle: Quickstart: First Company & Entry — OpenBooks Docs
description: Install books, create a local SQLite company folder, post a balanced journal entry, run Profit & Loss, and verify the SHA-256 ledger hash chain.
card: Create a company and post your first entry.
---

## Set up with a coding agent

Paste this into your agent. It asks how you want OpenBooks set up, then waits for your approval. To do it yourself, [start at step 1](#1-install-and-create-a-company-folder).

<!-- @ref:setup-prompt -->

## 1. Install and create a company folder

Install `books` with Homebrew (or see [Install](/docs/install/) for Scoop, Docker, Helm, and source builds), then initialize a local folder holding `books.db` and `blobs/`:

```bash Install and initialize Northwind Advisory
brew install voska/tap/books

books setup \
  --no-input \
  --name "Northwind Advisory, LLC" \
  --slug northwind \
  --type smllc \
  --dir ./northwind
```

`books setup` creates `./northwind/books.db` and `./northwind/blobs/`, seeds a starter US Chart of Accounts with IRS Schedule C tax lines, generates an AES-256-GCM encryption key in your OS keychain, and saves an active profile named `northwind` in `~/.config/books/config.toml`.

## 2. Preview and post a journal entry

Preview an entry before posting when scripting or checking account codes:

```bash Preview without writing
books entry preview \
  --date 2026-12-29 \
  --desc "December legal retainer" \
  --debit 6300:2750.00 \
  --credit 2000:2750.00
```

Once the accounts and totals look right, post the entry along with a client retainer deposit so Profit & Loss has both revenue and expense:

```bash Post balanced entries
books entry post \
  --date 2026-12-15 \
  --desc "December advisory retainer" \
  --debit 1000:18500.00 \
  --credit 4000:18500.00

books entry post \
  --date 2026-12-29 \
  --desc "December legal retainer" \
  --debit 6300:2750.00 \
  --credit 2000:2750.00
```

If debits and credits differ by even `$0.01`, OpenBooks refuses the write with exit code `9` (`unbalanced_entry`) and writes nothing to disk.

## 3. Run Profit & Loss

:::proof Run accrual P&L
books report pnl --from 2026-01-01 --to 2026-12-31 --basis accrual
---output---
SECTION               CODE  ACCOUNT                       AMOUNT
Revenue               4000  Service & Consulting Revenue  18500.00 USD
Expense               6300  Legal & Professional Fees     2750.00 USD
NET INCOME (accrual)                                      15750.00 USD
:::

Pass `--basis cash` to derive Cash Basis P&L directly from cash settlements and payment allocations without keeping a second ledger.

## 4. Open the embedded web UI

Start the local server to browse Home, Inbox, Transactions, Invoices & Bills, Contacts, Reports, and Accounting at `http://127.0.0.1:8080`, along with OpenAPI docs at `/v1/docs` and MCP at `/mcp`:

```bash Start local server
books serve --allow-local-owner
```

:::warning Local machine only
`--allow-local-owner` grants full owner access to unauthenticated requests on localhost. Never pass `--allow-local-owner` on a network-exposed server, and always issue a scoped `agent_proposer` token when connecting an AI agent.
:::

## 5. Verify ledger integrity

`books serve` stays running in the foreground, so open a second terminal (or stop the server with `Ctrl+C`) and verify the SHA-256 audit hash chain and double-entry invariants:

:::proof Verify the ledger
books verify
---output---
CHECK                 STATUS  DETAIL
+ audit_hash_chain      pass    Verified 3 chained audit events
+ double_entry_balance  pass    All posted journal entries balance
+ intercompany_pairs    pass    All intercompany pairs match across entities
audit_head_hash       sqlite  3b78207f2882…
:::

Next: [Move from QuickBooks](/docs/quickbooks/), connect [Banks and reconciliation](/docs/banking/), or wire up [Agents and MCP](/docs/agents/).
