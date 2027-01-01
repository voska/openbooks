---
title: Move from QuickBooks
seoTitle: Migrate from QuickBooks Online — OpenBooks Docs
description: Import your QuickBooks Online Chart of Accounts, contacts, and history via CLI or JSON export, then verify every account against QBO's Trial Balance.
card: Import your history and match it to the penny.
---

OpenBooks imports QuickBooks Online books from either a live authenticated `qbo` CLI session (`--from-cli`) or an offline folder of QBO JSON exports (`--dir`). When QBO's Trial Balance is included, OpenBooks compares every account's net balance against its own Trial Balance and exits `9` if any account is off by `$0.01` or more.

:::warning Direct database access required
`books import qbo` runs directly against SQLite or PostgreSQL (`--db` or an active local profile). It does not run over `--server` against a remote HTTP API.
:::

## Create the destination entity without a starter chart

Pass `--no-seed-chart` so OpenBooks preserves your QuickBooks account codes verbatim instead of seeding the default starter chart first:

```bash Create clean target entity
books entity create northwind \
  --name "Northwind Advisory, LLC" \
  --type smllc \
  --tax-form schedule_c \
  --basis cash \
  --no-seed-chart
```

## Import methods

:::tabs qbo-mode
@tab From qbo CLI
If you already use `qbo` CLI (`github.com/voska/qbo-cli`), import directly without setting up a second OAuth app:
```bash Live import via qbo CLI
books --entity northwind import qbo \
  --from-cli \
  --start-date 2026-01-01 \
  --end-date 2026-12-31
```
Pass `--realm <id>` if your `qbo` CLI has multiple realms configured, or `--sandbox` for a QBO Sandbox company.
@tab From JSON directory
Place QBO JSON exports (either full `{"QueryResponse": {...}}` payloads or unwrapped arrays) in a directory and run:
```bash Offline directory import
books --entity northwind import qbo --dir ./qbo-export
```
:::

## Supported files in `--dir`

`LoadQBOBundleFromDir` reads 19 optional entity/transaction JSON files plus `trial_balance.json`. Missing or misnamed files are skipped silently, and without `trial_balance.json` no automatic tie-out runs.

| File | QBO object | Purpose |
|---|---|---|
| `accounts.json` | `Account` | Chart of Accounts, types, subtypes, currencies |
| `classes.json` | `Class` | Mapped to the `class` dimension |
| `departments.json` | `Department` | Mapped to the `department` dimension |
| `items.json` | `Item` | Service / non-inventory item catalog |
| `customers.json` | `Customer` | Unified counterparties (`is_customer=true`) |
| `vendors.json` | `Vendor` | Unified counterparties (`is_vendor=true`, 1099 flags) |
| `journal_entries.json` | `JournalEntry` | Manual journal entries |
| `invoices.json` | `Invoice` | Customer invoices |
| `credit_memos.json` | `CreditMemo` | Customer credit notes |
| `sales_receipts.json` | `SalesReceipt` | Immediate cash sales |
| `refund_receipts.json` | `RefundReceipt` | Customer refunds |
| `purchases.json` | `Purchase` | Checks, expenses, and credit card charges |
| `bills.json` | `Bill` | Vendor bills |
| `vendor_credits.json` | `VendorCredit` | Vendor credit memos |
| `payments.json` | `Payment` | Customer invoice payments |
| `bill_payments.json` | `BillPayment` | Vendor bill payments |
| `credit_card_payments.json` | `CreditCardPaymentTxn` | Bank-to-card payoff transfers |
| `deposits.json` | `Deposit` | Bank deposits |
| `transfers.json` | `Transfer` | Account-to-account transfers |
| `trial_balance.json` | `TrialBalance` report | Enables automatic penny-exact tie-out verification |

## Safe re-runs and reading variances

Every imported QBO transaction uses a deterministic idempotency key (`qbo:<type>:<id>`). Re-running `books import qbo` after fixing an export file replays already-imported entries cleanly (`entries_replayed` increments, zero duplicates).

If OpenBooks and QuickBooks disagree on any account balance, the command exits with code `9` (`qbo_tieout_mismatch`). Run with `--json` to inspect `tie_out_diffs`:

```bash Inspect exact tie-out variances
books --entity northwind import qbo --dir ./qbo-export --json
```

Common causes of tie-out variances:
- **Missing transaction file** — for example, omitting `credit_card_payments.json` or `transfers.json` leaves checking and credit card balances off by the transfer total.
- **Date window mismatch** — ensure `trial_balance.json` uses the same cutoff date as the exported transactions.
- **Foreign currency entries booked at `1.0` in QBO** — fix the source FX rate or inspect with `--skip-tie-out` only while diagnosing.

## Verify a clean tie-out

A clean migration finishes with exit `0`, `tie_out_checked true`, and `tie_out_matched true`:

:::proof Import and verify QuickBooks tie-out
books --entity legacy import qbo --dir ./qbo-export
---output---
METRIC                   VALUE
accounts_imported        2
accounts_skipped         0
dimensions_created       0
counterparties_imported  0
entries_imported         1
entries_replayed         0
skipped_zero_or_empty    0
tie_out_checked          true
+ tie_out_matched          true
:::
