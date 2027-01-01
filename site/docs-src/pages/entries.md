---
title: Journal entries
seoTitle: Journal Entries, FX & Proposals — OpenBooks Docs
description: Post balanced double-entry journals with integer minor-unit precision, multi-currency FX rates, immutable reversals, intercompany pairs, and proposals.
card: Post, reverse, and review balanced entries.
---

Every posted invoice, bill, payment, reimbursement, payroll run, and manual adjustment lands in `journal_entries` and `journal_lines`. Once posted, database triggers forbid modifying or deleting financial columns.

## Line syntax and foreign currency

Each `--debit` and `--credit` flag accepts:

```text Line syntax
<account_code>:<amount>[:<currency>[@<fx_rate>]]
```

- Single-currency line in the entity's functional currency: `--debit 6300:2750.00`
- Foreign-currency line with explicit spot FX rate: `--debit 6510:120.00:CAD@0.7250`

Every line stores native minor units (`amount_minor`), nano-scale FX rate (`fx_rate_nanos`), and functional minor units (`functional_amount_minor`). Posting a foreign-currency line without `@<fx_rate>` fails with exit code `9` (`missing_fx_rate`) — OpenBooks never silently assumes a `1.0` exchange rate.

## Preview before posting

Preview validates account codes, double-entry balance, FX conversion, and period locks without touching the database:

```bash Preview an entry (or pass --dry-run to entry post)
books entry preview \
  --date 2026-12-29 \
  --desc "December legal retainer" \
  --debit 6300:2750.00 \
  --credit 2000:2750.00
```

You can also load multi-line entries from JSON with `--file entry.json` and protect automated retries with `--idempotency-key`:

```bash Post with an idempotency key
books entry post \
  --date 2026-12-29 \
  --desc "December legal retainer" \
  --idempotency-key "retainer-2026-12" \
  --debit 6300:2750.00 \
  --credit 2000:2750.00
```

Replaying the same `--idempotency-key` with identical payload returns the original entry; replaying with a different payload fails with exit `9` (`idempotency_conflict`).

## Reversals (never silent edits)

Posted entries are immutable at the SQLite and PostgreSQL trigger level. To fix a mistake, reverse the original entry and post a corrected replacement:

```bash Preview and post a reversal
books entry reverse 01J... --date 2026-12-30 --reason "Booked to wrong account" --dry-run
books entry reverse 01J... --date 2026-12-30 --reason "Booked to wrong account"
```

Reversing an entry also reopens any linked staged bank feed rows back to `unmatched` so you can recategorize them cleanly. Attempting to reverse the same entry twice fails with `already_reversed`.

## Intercompany entries

Post balanced entries across two entities linked by one `intercompany_pair_id` in a single atomic transaction:

```bash Pair an intercompany charge across parent and subsidiary
books entry intercompany \
  --from-entity holdings \
  --to-entity studio \
  --date 2026-12-31 \
  --desc "Q4 management fee" \
  --from-debit 1400:10000.00 \
  --from-credit 4900:10000.00 \
  --to-debit 6900:10000.00 \
  --to-credit 2500:10000.00 \
  --dry-run
```

Remove `--dry-run` to commit both sides atomically.

## Proposals and no-self-approval

Agents and delegated bookkeepers submit draft entries into the proposal queue instead of posting directly:

```bash Submit, inspect, and review a proposal
books proposal create \
  --date 2026-12-30 \
  --desc "Prepaid annual hosting" \
  --debit 1200:1200.00 \
  --credit 1000:1200.00

books proposal list --status pending
books proposal approve 01J... --note "Verified invoice #4401"
books proposal reject 01J... --note "Split across Q1-Q4"
```

The service layer rejects any approval where `approver_id == proposer_id` with exit `6` (`self_approval_forbidden`).

## Verify posted entries

:::proof Post and confirm balanced double-entry lines
books entry post \
  --date 2026-12-29 \
  --desc "December legal retainer" \
  --debit 6300:2750.00 \
  --credit 2000:2750.00
---output---
LINE  CODE  ACCOUNT                    DEBIT        CREDIT       NATIVE       FX RATE
1     6300  Legal & Professional Fees  2750.00 USD               2750.00 USD  1.0
2     2000  Accounts Payable                        2750.00 USD  2750.00 USD  1.0
+ exit 0 (balanced)
:::
