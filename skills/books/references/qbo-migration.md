# QuickBooks Online (QBO) Migration & Tie-Out Reference

OpenBooks imports QBO books cleanly without requiring duplicate OAuth setup when `qbo` CLI is already authenticated.

## Option A: Direct Import via Authenticated `qbo` CLI (`--from-cli`)

```bash
# 1. Verify QBO target company (read-only)
qbo company info --json

# 2. Create destination OpenBooks entity (skip default starter chart to preserve QBO codes verbatim)
books entity create example-trading --name "Example Trading, Inc." --type ccorp --tax-form 1120 --basis accrual --no-seed-chart

# 3. Import CoA, Classes, Departments, Journal Entries, and run penny-exact Trial Balance tie-out
books --entity example-trading import qbo --from-cli --end-date 2026-12-31 --json
```

## Option B: Offline QBO JSON Dump (`--dir`)

Place QBO JSON exports (either wrapped `{"QueryResponse": {...}}` or unwrapped `--results-only` arrays) into a folder:
- `accounts.json`
- `classes.json` (optional)
- `departments.json` (optional)
- `journal_entries.json`
- `trial_balance.json` (optional; triggers automatic penny-exact tie-out!)

Run:
```bash
books --entity example-trading import qbo --dir ./qbo-dump --json
```

## Tie-Out Guarantee & Idempotency

- Every imported QBO journal entry uses `idempotency_key: "qbo:je:<QBO_ID>"`, so re-running `import qbo` is 100% idempotent (`entries_replayed` increments, zero duplicates).
- If `trial_balance.json` (or live QBO Trial Balance) is present, OpenBooks compares every account's net debit/credit balance to the penny. Any `$0.01+` difference fails with exit code `9` (`qbo_tieout_mismatch`) and lists exact per-account variances in `tie_out_diffs`.
