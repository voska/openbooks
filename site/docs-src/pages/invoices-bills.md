---
title: Invoices, bills and reimbursements
seoTitle: Invoices, Bills & Reimbursements — OpenBooks Docs
description: Manage customers and vendors, issue invoices and bills, record partial payments with realized FX, substantiate expense claims, and store receipts.
card: Track invoices, bills, payments, and receipts.
---

Subledger documents do not drift from the General Ledger: issuing an invoice or bill posts its balanced double-entry journal entry, and payments clear open balances through explicit allocations.

## Counterparties (customers, vendors, people)

Customers, vendors, owners, and employees share one `counterparties` table so a single business can hold multiple roles without duplicate records:

```bash Create a customer and a 1099-eligible vendor
books counterparty create acme \
  --name "Acme Corp" \
  --email billing@acme.example \
  --customer \
  --terms 30

books counterparty create rivera-design \
  --name "Rivera Design Studio" \
  --vendor \
  --1099-eligible \
  --w9-status received \
  --tin "12-3456789"
```

Vendor TINs are encrypted at rest with AES-256-GCM using `BOOKS_MASTER_KEY` and never appear in standard list endpoints or agent responses. Only `owner` and `accountant` roles can decrypt a TIN via `books counterparty reveal-tin <code>`, and every reveal writes a fail-closed audit event.

## Invoices, bills, estimates and credit notes

The `document` command handles `estimate`, `invoice`, `credit_note`, `bill`, and `vendor_credit`. Each `--line` uses `<account_code>:<amount>[:<description>]`:

```bash Draft and issue an invoice
DOC_ID=$(books document create \
  --type invoice \
  --number INV-1001 \
  --counterparty acme \
  --issue-date 2026-12-01 \
  --due-date 2026-12-31 \
  --line "4000:4500.00:December advisory retainer" \
  --json --results-only | jq -r '.id')

books document issue "$DOC_ID"
```

- Issuing an `invoice` posts `DR 1100 Accounts Receivable / CR Revenue`.
- Issuing a `bill` posts `DR Expense / CR 2000 Accounts Payable`.
- `estimate` stays non-posting.
- `books document void <id> --reason "..."` posts a linked reversing journal entry instead of deleting the document.

## Payments, partial allocations and realized FX

Record inflows and outflows and allocate them across one or more open documents (`--allocate <doc_id>:<amount>`, repeatable):

```bash Record a customer payment and allocate it to INV-1001
books payment record \
  --direction inflow \
  --counterparty acme \
  --bank-account 1000 \
  --date 2026-12-10 \
  --method ach \
  --amount 4500.00 \
  --allocate "${DOC_ID}:4500.00"
```

When a foreign-currency invoice issued at one FX rate settles at a different payment FX rate (`--currency EUR --fx-rate 1.0920`), OpenBooks automatically posts the exact settlement difference to `7100 Realized FX Gain / Loss`.

The `--method` flag (`ach`, `wire`, `check`, `card`, `stripe`, `paypal`, `airwallex`, `cash`) also feeds the [1099 report](/docs/close/#1099-reporting) so credit card and third-party network payments are excluded per IRC §6050W.

## Personal reimbursements (expense claims)

Out-of-pocket owner or employee spend moves through an explicit `draft -> submitted -> approved -> settled` lifecycle so personal card splits never collide with bank feeds:

```bash Create, substantiate, approve, and settle an expense claim
CL_ID=$(books claim create \
  --claimant "Alex Rivera" \
  --title "December client travel" \
  --date 2026-12-20 \
  --json --results-only | jq -r '.id')

books claim add-line "$CL_ID" \
  --date 2026-12-18 \
  --merchant "Delta Air Lines" \
  --account 6500 \
  --amount 412.50 \
  --purpose "Client onsite review"

books claim submit "$CL_ID"
books claim approve "$CL_ID"
books claim settle "$CL_ID" --bank-account 1000 --date 2026-12-28
```

- Foreign-currency receipts accept `--currency CAD --fx-rate 0.7250`.
- Any single equipment/office line `>= $2,500` USD sets `de_minimis_flag = true` for CPA §179 review.
- Approving posts `DR Expense / CR 2200 Reimbursements Payable` (or pass `--payable-account 3100` to book directly to Owner Contributions on a disregarded SMLLC).

## Receipts and attachments

Files are content-addressed by SHA-256 inside `./blobs/` (local SQLite) or your configured S3/RustFS bucket (hosted). One receipt or statement PDF can link to multiple journal entries, documents, or claim lines without duplicating bytes:

```bash Upload a receipt and link it to an entry
books attach upload receipt.pdf --link journal_entry:01J...
books attach list --unlinked
books attach download 01J... --out ./receipt.pdf
```

## Schedules and period-end FX revaluation

Automate prepaid amortization, monthly deferred revenue recognition, straight-line depreciation, and recurring journals:

```bash Create and run a 12-month prepaid amortization schedule
books schedule create \
  --name "Annual cloud hosting" \
  --kind prepaid \
  --debit-account 6100 \
  --credit-account 1200 \
  --total 1200.00 \
  --periods 12 \
  --start-date 2026-01-01

books schedule run 01J... --period 1 --date 2026-01-31
```

For foreign-currency balance sheet accounts at period end, `books fx revalue` books an unrealized gain/loss to `7110` with an optional auto-reversing entry on the first day of the next period:

```bash Revalue a EUR bank account at month end
books fx revalue \
  --account 1050 \
  --as-of 2026-12-31 \
  --rate 1.0850 \
  --auto-reverse
```

## Verify subledger tie-out

:::proof Confirm claim settlement and balanced AR/AP
books claim settle 01J... --bank-account 1000 --date 2026-12-28
---output---
CLAIM                       STATUS   SETTLEMENT ENTRY            TOTAL
+ 01MB760S2DTVNE23Q292DW3Y72  settled  01MB760S49FSB7B7DB186ZEF07  412.50 USD
:::
