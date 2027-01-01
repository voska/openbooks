---
title: Documentation
seoTitle: OpenBooks Documentation — Guides & Reference
description: Self-hosted double-entry accounting in one binary. Run it on a local SQLite folder or a PostgreSQL server from the browser, CLI, REST API, or MCP.
card: Double-entry accounting in one binary.
---

## Start by job

| Guide | What it covers |
|---|---|
| [Install](/docs/install/) | Install the `books` binary, Docker Compose stack, or Helm chart |
| [Quickstart](/docs/quickstart/) | Create a company, post an entry, view P&L, and verify the ledger |
| [Move from QuickBooks](/docs/quickbooks/) | Import accounts, history, and tie out a QuickBooks Online company |
| [Companies and accounts](/docs/companies/) | Manage multiple entities, charts of accounts, tax lines, and consolidation |
| [Journal entries](/docs/entries/) | Preview, post, reverse, lock periods, and handle multi-currency FX |
| [Banks and reconciliation](/docs/banking/) | Connect bank feeds, write rules, and reconcile monthly statements |
| [Invoices, bills and reimbursements](/docs/invoices-bills/) | Issue invoices and bills, record payments, and settle expense claims |
| [Reports and close](/docs/close/) | Close a month or year, check 1099s, and export a CPA tax packet |
| [Agents and MCP](/docs/agents/) | Connect Claude or another MCP agent with separate-identity approval |
| [REST API](/docs/rest/) | Build against `/v1/*` with OpenAPI 3.1, Bearer auth, and curl examples |
| [Interface](/docs/interface/) | Restyle the embedded UI, serve your own frontend, or run headless |
| [Self-hosting](/docs/self-hosting/) | Deploy PostgreSQL and S3/RustFS with Docker Compose or Helm |
| [Access and keys](/docs/access/) | Issue role- and pack-scoped tokens and manage encryption keys |

## What the ledger guarantees

| Rule | Enforced by |
|---|---|
| Debits equal credits on every posted entry | Database trigger |
| Posted entries cannot be edited or deleted (correct via reversals only) | Database trigger |
| Closed periods reject backdated entries (`soft_close` allows `--adjusting`) | Database trigger |
| Audit log rows are append-only and SHA-256 hash-chained | Database trigger |
| Nobody can approve their own journal proposal | Service layer |
| Foreign-currency lines require an explicit FX rate | Service layer |
| Bank reconciliations finalize only at `$0.00` variance | Service layer |

All monetary values are stored as exact 64-bit integer minor units (`int64`) with explicit ISO-4217 currencies and nano-scale FX rates (`1.0` = `1_000_000_000`). Floating-point math is never used anywhere in storage or reporting.

## What OpenBooks does not do

OpenBooks stops at the accounting core and leaves specialized operational tools out of scope:

- Run payroll in Gusto or Rippling, then import balanced payroll journals with [`books import payroll`](/docs/banking/#payroll-sync).
- File federal and state returns through your CPA or tax software using the verified [CPA Tax-Preparer ZIP](/docs/close/#cpa-tax-preparer-packet).
- Calculate sales tax nexus and rates in Stripe Tax or Avalara, then book the collected liability to `2250 Sales Tax Payable`.
- Track perpetual physical inventory, warehouse bins, or FIFO/LIFO lot valuation in an external inventory system.

## Verify an installation

Every task in these docs ends with a verification command. On any OpenBooks database, `books verify` recomputes the audit hash chain, checks posted double-entry balances, and validates intercompany pairs:

:::proof Verify ledger integrity
books verify
---output---
CHECK                 STATUS  DETAIL
+ audit_hash_chain      pass    Verified 3 chained audit events
+ double_entry_balance  pass    All posted journal entries balance
+ intercompany_pairs    pass    All intercompany pairs match across entities
audit_head_hash       sqlite  3b78207f2882…
:::
