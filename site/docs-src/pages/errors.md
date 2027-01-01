---
title: Exit codes and errors
seoTitle: Exit Codes (0–10) & HTTP Errors — OpenBooks Docs
description: Fixed semantic CLI exit codes (0–10), HTTP RFC 9457 Problem Details status mapping, and how to diagnose common accounting and policy refusals.
card: What each exit code and HTTP error means.
---

OpenBooks returns deterministic exit codes from `0` to `10` so shell scripts, CI jobs, and AI agents can branch reliably without grepping error prose. Inspect the live table anytime with `books exit-codes --json`.

## Semantic exit codes

<!-- @ref:errors -->

## HTTP status mapping

REST endpoints under `/v1/*` return `application/problem+json` (RFC 9457) with the error code encoded in the `type` URN (`urn:openbooks:error:<code>`), a human explanation in `detail`, and an actionable hint in `errors[0].message` (`location: "hint"`). The remote CLI maps HTTP status codes back to the exact same semantic exit codes:

| HTTP status | Common `urn:openbooks:error:*` codes | CLI exit code |
|---|---|---|
| `400 Bad Request` | `invalid_amount`, `invalid_date`, `invalid_slug`, `dry_run_unsupported` | `2` (`usage`) |
| `401 Unauthorized` | `missing_token`, `invalid_token`, `token_revoked`, `token_expired` | `4` (`auth_required`) |
| `403 Forbidden` | `forbidden_role`, `forbidden_pack`, `forbidden_entity`, `self_approval_forbidden`, `forbidden_token_management_scope` | `6` (`forbidden`) |
| `404 Not Found` | `entity_not_found`, `account_not_found`, `entry_not_found`, `proposal_not_found` | `5` (`not_found`) |
| `409 Conflict` | `idempotency_conflict`, `already_exists`, `already_reversed` | `9` (`invariant_violation`) |
| `422 Unprocessable Entity` | `unbalanced_entry`, `missing_fx_rate`, `period_locked`, `reconciliation_variance`, `qbo_tieout_mismatch` | `9` (`invariant_violation`) |
| `429 Too Many Requests` | `rate_limited` | `7` (`rate_limited`) |
| `503 Service Unavailable` | `mercury_sync_failed`, `stripe_sync_failed`, `plaid_sync_failed` | `8` (`retryable`) |

## Common errors and fixes

| Error code | Why it happened | How to fix |
|---|---|---|
| `unbalanced_entry` (exit `9`) | Total functional debits do not equal total functional credits | Check amounts on each `--debit` and `--credit` line; run `books entry preview` first |
| `missing_fx_rate` (exit `9`) | A foreign-currency line omitted an explicit FX rate | Append `@<rate>` (for example, `--debit 6510:120.00:CAD@0.7250`) |
| `period_locked` (exit `9`) | Entry date is on or before a locked period cutoff | Post on a later date, pass `--adjusting` (on `soft_close` as owner/accountant), or reopen with `books period reopen` |
| `self_approval_forbidden` (exit `6`) | The approving actor created the proposal | Approve using a separate user or owner token |
| `reconciliation_variance` (exit `9`) | Cleared lines do not match statement ending balance | Check missing or duplicate lines in `books report gl`; variance must equal `0.00` |
| `qbo_tieout_mismatch` (exit `9`) | Imported Trial Balance differs from QuickBooks | Re-run with `--json` and inspect `tie_out_diffs` for missing transaction files |
| `profile_not_found` / missing DB (exit `10`) | Active profile missing or `--db` unset | Run `books auth status`, pass `--db`, or configure a profile with `books setup` / `books login` |

## Verify exit codes from the binary

:::proof Check machine-readable exit code catalog
books exit-codes --json --results-only | jq 'map(select(.code == 9))[0]'
---output---
{
+ "code": 9,
  "name": "invariant_violation",
  "description": "Accounting invariant refused mutation (unbalanced entry, locked period, failed tie-out, CAS conflict)"
}
:::
