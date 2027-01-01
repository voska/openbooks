---
title: Banks and reconciliation
seoTitle: Bank Feeds & Reconciliation — OpenBooks Docs
description: Connect Mercury, Stripe, Plaid, SimpleFIN, Brex, Airwallex, OFX, and CSV feeds through an immutable 3-stage pipeline and reconcile to $0.00 variance.
card: Connect feeds and reconcile to $0.00.
---

External feeds never write directly into the General Ledger. Every sync passes through three layers:

1. **`raw_events`** — append-only verbatim JSON, XML, or CSV payloads with SHA-256 digests.
2. **`staged_transactions`** — normalized review queue with deduplication, `pending -> posted` settlement matching, and deterministic rules.
3. **`journal_entries`** — balanced posted ledger entries traceable back to their source event.

## Supported adapters

Register sources with `books source add` (or interactive helpers `books source connect plaid` and `books source connect simple-fin`). Credentials passed via `--credentials-json` are encrypted at rest with AES-256-GCM using `BOOKS_MASTER_KEY`.

| Adapter | Auth / credential JSON keys | Notes |
|---|---|---|
| `mercury` | `{"token":"..."}` + `--external-id <account-id>` | Direct read-only API token; auto-paginates full history |
| `stripe` | `{"api_key":"rk_live_..."}` | Preserves gross revenue vs. processing fee splits (`fee_minor`) |
| `plaid` | `books source connect plaid` (`client_id`, `secret`, `access_token`) | Opens localhost Link page; auto-inverts outflow signs and matches `pending_transaction_id` |
| `simplefin` | `books source connect simple-fin --setup-token <b64>` (`access_url`) | Zero-approval bridge for US banks and cards |
| `brex` | `{"token":"..."}` | Direct card transactions feed |
| `airwallex` | `{"token":"...","currency":"USD"}` | Multi-currency global account transactions |
| `rippling` | `{"token":"..."}` | Pulls finalized pay runs into balanced 4-line payroll entries |
| `gusto` | `{"company_id":"..."}` or `books import payroll --from-gusto-cli` | Uses official `gusto` CLI; zero paid middleware |
| `ofxcsv` | Offline file (`books import statement`) | Supports `.ofx`, `.qfx`, `.qbo`, and `.csv` statements |

## Connect and sync a source

```bash Register Mercury and run a sync
books source add \
  --name mercury-checking \
  --adapter mercury \
  --account 1000 \
  --external-id "acct_01..." \
  --institution "Mercury" \
  --mask "4821" \
  --credentials-json '{"token":"secret-token"}'

books source sync mercury-checking --start-date 2026-12-01
```

For Plaid or SimpleFIN, use the guided connect commands:

```bash Connect Plaid or SimpleFIN
books source connect plaid --name business-card --account 2100 --env production
books source connect simple-fin --name travel-card --account 2100 --setup-token "$SIMPLEFIN_TOKEN"
```

For offline bank or card exports, import directly into the staging queue:

```bash Import an OFX or CSV statement
books import statement 2026-12-statement.ofx --source mercury-checking --currency USD
```

## Rules and review queue

Deterministic rules match incoming staged rows by regex against counterparty name or memo:

```bash Create a categorization rule and review the queue
books rule create \
  --name "AWS hosting" \
  --match-counterparty "(?i)amazon web services|aws" \
  --direction outflow \
  --account 6100

books queue list --status unmatched
books queue post 01J... --account 6100
books queue match 01J... --entry 01J...
books queue ignore 01J... --reason "Duplicate CSV overlap"
```

- **Sign convention:** positive staged amounts (`> 0`) debit the source ledger account (bank deposit, card refund); negative amounts (`< 0`) credit the source ledger account (bank spend, card charge).
- **Pending holds:** never force-post `pending` transactions; OpenBooks updates them in place when the settled transaction arrives.
- **Stripe gross/fee split:** when `fee_minor > 0`, `books queue post` writes a 3-line entry (`DR 1150 Clearing (net) + DR 5100 Processing Fees (fee) / CR 4100 Revenue (gross)`).
- **Credit card payments:** post or match as `DR 2100 Credit Card / CR 1000 Checking` so card spend is never expensed twice.

## Payroll sync

Sync finalized pay runs from Gusto CLI or JSON into balanced 4-line payroll entries (`6400` Gross Wages + `6410` Employer Taxes vs. `2400` Payroll Taxes Payable + `2450` Net Pay Clearing), then match bank payroll debits in `books queue match` until clearing nets to `$0.00`:

```bash Import finalized payroll runs
books import payroll --from-gusto-cli --start-date 2026-12-01
```

## Monthly statement reconciliation

OpenBooks refuses to finalize a reconciliation unless the cleared balance matches the statement ending balance to `$0.00` (exit `9` otherwise). Once finalized, cleared journal lines are locked against accidental modification.

```bash Attach statement PDF, start draft, and finalize at $0.00 variance
ATT=$(books attach upload 2026-12-mercury.pdf --json --results-only | jq -r '.id')

REC=$(books reconcile start \
  --account 1000 \
  --start-date 2026-12-01 \
  --end-date 2026-12-31 \
  --opening 10000.00 \
  --ending 22587.50 \
  --attachment "$ATT" \
  --json --results-only | jq -r '.id')

books reconcile finalize "$REC" --line "01JLINE1,01JLINE2"
```

## Verify continuous coverage

Confirm zero date gaps and exact `prev.ending == next.opening` continuity across the year:

:::proof Check 365-day statement coverage
books reconcile coverage --account 1000 --from 2026-01-01 --to 2026-12-31 --json
---output---
{
  "ok": true,
  "data": {
    "account_code": "1000",
    "periods_finalized": 12,
    "gaps": [],
+   "covered_completely": true
  }
}
:::
