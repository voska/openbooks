# Month-End & Year-End Close Workflow

Load canonical embedded steps via `books procedures show close`.

## Pre-Close Checklist

1. **Sync & Drain Staged Queue:**
   - Run `books queue list --status pending --json` and `books queue list --status unmatched --json`.
   - Never force-post `pending` holds; wait for bank settlement (`PendingSettled` upgrades in place).
   - Inspect any row with `fuzzy_duplicate_of != null`; verify against existing entries and run `books queue ignore <id> --reason "duplicate"` if overlapping.
2. **Process Personal Reimbursements (`books claim`):**
   - Create voucher (`books claim create`), attach receipts (`books attach upload`), add lines with exact spot FX (`--currency CAD --fx-rate 0.7250`) and IRS business purpose.
   - Check `de_minimis_flag == true` on hardware/equipment `>= $2,500` USD — route to Fixed Assets (`1500`) or flag for CPA §179/bonus review.
   - Submit → Approve (posts `DR Expenses / CR 2200`) → Settle (posts `DR 2200 / CR 1000`). Confirm `2200 Reimbursements Payable` ties to open claims.
3. **Sync Payroll (Gusto CLI / Rippling):**
   - `books import payroll --from-gusto-cli` (or `--file runs.json`) posts balanced 4-line payroll entries (`6400`/`6410` vs `2400`/`2450`).
   - Match bank payroll/tax debits in `books queue match` against the payroll clearing accounts (`2450`/`2400`) so clearing nets to `$0.00`.
4. **Reconcile Every Bank & Credit Card Account:**
   - See `references/reconciliation.md`. Confirm `books reconcile coverage --account <code> --from YYYY-01-01 --to YYYY-MM-DD` returns `covered_completely: true`.
5. **Multi-Entity Consolidations (ASC 810):**
   - Run `books group trial-balance --parent <parent> --as-of YYYY-MM-DD --eliminate --json`.
   - Verify intra-group intercompany balances (`1400`, `2500`, `4900`, `6900`) and Investment-vs-Equity (`1600`, `3000`) consolidate to `$0.00`, while external related-party transactions remain intact.
6. **Integrity & Readiness Gates:**
   - Run `books verify --json --results-only`. Proceed only if it exits 0 and the report contains `"healthy": true`. Older CLIs can exit 0 on an unhealthy report from a v0.2.0 server. Upgrade the CLI to match the server.
   - `books report sanity-check --year YYYY --json` (`ready: true`)
   - `books report balance-sheet --as-of YYYY-MM-DD --json` (`balanced: true`)
   - `books report cash-flow --from YYYY-01-01 --to YYYY-MM-DD --json` (`tied_out: true`)
7. **Lock Period:**
   - Soft close for CPA AJE review: `books period lock --through YYYY-MM-DD --mode soft_close --reason "Ready for CPA"`
   - Hard close post-filing: `books period lock --through YYYY-12-31 --mode hard_close --reason "Return filed"`
