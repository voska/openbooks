---
title: Companies and accounts
seoTitle: Companies, Accounts & Consolidation — OpenBooks Docs
description: Configure single or multi-entity groups, customize your Chart of Accounts, map IRS tax lines, tag dimensions, and run ASC 810 consolidations.
card: Charts of accounts, entities, consolidation.
---

One OpenBooks database can hold a single company or an entire multi-entity group. Every ledger table is isolated by `entity_id`, and parent-subsidiary trees share atomic intercompany postings and consolidating eliminations.

## Create a company (entity)

```bash Create a standalone entity
books entity create northwind \
  --name "Northwind Advisory, LLC" \
  --type smllc \
  --tax-form schedule_c \
  --basis cash \
  --currency USD
```

| Flag | Supported values | Notes |
|---|---|---|
| `--type` | `smllc`, `partnership`, `scorp`, `ccorp`, `nonprofit`, `individual` | Legal entity classification |
| `--tax-form` | `schedule_c`, `1065`, `1120s`, `1120`, `disregarded_sub`, `none` | Controls default tax-line mapping |
| `--kind` | `operating`, `elimination` | Use `elimination` for ASC 810 consolidation books |
| `--basis` | `cash`, `accrual` | Default reporting basis (both are always computable) |
| `--fy-start-month` | `1`–`12` | Fiscal year start month (default `1`) |
| `--seed-chart` / `--no-seed-chart` | boolean (default `true`) | Pass `--no-seed-chart` when importing a Chart of Accounts from QBO |

## Starter Chart of Accounts

By default, `books entity create` seeds 38 accounts with standard numeric ranges and IRS Schedule C tax-line codes:

| Code range | Category | Key starter accounts |
|---|---|---|
| `1000`–`1590` | Assets | `1000` Operating Checking, `1100` AR, `1150` Processor Clearing, `1200` Prepaid Expenses, `1400` Intercompany Receivable, `1500` Equipment, `1590` Accumulated Depreciation |
| `2000`–`2500` | Liabilities | `2000` AP, `2100` Business Credit Card, `2200` Reimbursements Payable, `2250` Sales Tax Payable, `2300` Deferred Revenue, `2400`/`2450` Payroll Clearing, `2500` Intercompany Payable |
| `3000`–`3300` | Equity | `3000` Owner Equity / Common Stock, `3100` Contributions, `3200` Draws, `3300` Retained Earnings |
| `4000`–`4900` | Revenue | `4000` Service & Consulting, `4100` Subscription / Product, `4900` Intercompany Revenue |
| `5000`–`5100` | Cost of goods sold | `5000` Cost of Services / Subcontractors, `5100` Payment Processing Fees |
| `6000`–`7110` | Operating expenses & FX | `6100` Software & Cloud, `6200` Office (<`$2,500` De Minimis), `6300` Legal & Professional, `6400`/`6410` Payroll, `6500` Travel, `6510` Meals, `6800` Depreciation, `6900` Intercompany Expense, `7100`/`7110` Realized & Unrealized FX |

Add custom accounts, update tax-line mappings, or archive unused accounts:

```bash Add an account and update its tax line
books account create 6150 \
  --name "Security & Compliance Audits" \
  --type expense \
  --sub-type operating_expense \
  --tax-line sched_c:legal_professional

books account tax-map 6150 --tax-line 1120:other_deductions
books account archive 6150
```

Accounts with posted history cannot be deleted; archiving hides them from new entry pickers while keeping historical reports intact.

## Dimensions (classes, departments, projects)

Dimensions replace rigid class/location/project fields with a typed key-value model attached at the journal-line level:

```bash Create a dimension and values
books dimension create class --name "Business Line"
books dimension add-value class advisory --name "Advisory"
books dimension add-value class products --name "Products"
books dimension list
```

## Subsidiaries and ASC 810 consolidation

Link a subsidiary to its parent with `--parent`, `--ownership-bps` (`10000` = 100%), and `--consolidation full`. Standalone books for both parent and subsidiary stay clean; consolidating eliminations live in a separate `--kind elimination` book.

```bash Create parent, subsidiary, and elimination book
books entity create holdings \
  --name "Northwind Holdings, Inc." \
  --type ccorp \
  --tax-form 1120 \
  --basis accrual

books entity create studio \
  --name "Northwind Studio, LLC" \
  --type smllc \
  --tax-form disregarded_sub \
  --parent holdings \
  --ownership-bps 10000 \
  --consolidation full

books entity create holdings-elim \
  --name "Northwind Eliminations" \
  --kind elimination \
  --parent holdings
```

Record paired intercompany entries atomically with [`books entry intercompany`](/docs/entries/#intercompany-entries), then generate the 4-column consolidating workpaper (`Parent | Subsidiaries | Eliminations | Consolidated`):

:::proof Inspect accounts and verify consolidated balance
books group trial-balance --parent holdings --as-of 2026-12-31 --eliminate --json
---output---
{
  "ok": true,
  "data": {
    "parent_slug": "holdings",
    "subsidiary_slugs": ["studio"],
    "auto_eliminated": true,
+   "balanced": true
  }
}
:::
