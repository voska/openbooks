---
title: Reports and close
seoTitle: Financial Reports, Close & CPA Packet — OpenBooks Docs
description: Run accrual and cash financial statements, lock closed periods, track tax-year 1099 thresholds, and export a verified CPA Tax-Preparer ZIP packet.
card: Run reports, lock periods, hand off to your CPA.
---

All reports are deterministic queries over posted `journal_entries`, `journal_lines`, and `allocations`. Cash Basis P&L is derived from direct cash entries plus pro-rata allocations settled during the report window — no separate cash ledger is needed.

## Financial reports

```bash Core financial statements
books report trial-balance --as-of 2026-12-31
books report pnl --from 2026-01-01 --to 2026-12-31 --basis cash
books report pnl --from 2026-01-01 --to 2026-12-31 --basis accrual
books report balance-sheet --as-of 2026-12-31
books report cash-flow --from 2026-01-01 --to 2026-12-31
books report gl --account 1000 --from 2026-01-01 --to 2026-12-31
books report aging --side ar --as-of 2026-12-31
books report aging --side ap --as-of 2026-12-31
```

Pass `--exclude-adjusting` to `trial-balance` or `pnl` to view unadjusted management numbers separately from CPA year-end adjusting journal entries (`--adjusting`). For multi-entity groups, run `books group trial-balance --parent <slug> --as-of 2026-12-31 --eliminate`.

## Month-end and year-end close checklist

Load the canonical embedded checklist anytime with `books procedures show close`:

1. **Drain the staged queue:** Confirm `books queue list --status pending` and `--status unmatched` are clear through period end.
2. **Settle reimbursements and payroll:** Verify `2200 Reimbursements Payable` and payroll clearing accounts (`2400`/`2450`) tie out.
3. **Finalize reconciliations:** Reconcile every bank and credit card account at `$0.00` variance and confirm `books reconcile coverage` reports `covered_completely: true`.
4. **Verify consolidations (if multi-entity):** Run `books group trial-balance --eliminate` and check that intra-group accounts eliminate to `$0.00`.
5. **Run integrity gates:** Run `books verify`, `books report balance-sheet`, `books report cash-flow`, and `books report sanity-check --year 2026`.
6. **Lock the period:** Apply a `soft_close` for CPA review, then a `hard_close` after the return is filed.

## Period locks (soft close vs. hard close)

Period locks are enforced by database triggers on both SQLite and PostgreSQL:

| Mode | Effect on dates `<= --through` |
|---|---|
| `soft_close` | Rejects regular postings; allows `owner` or `accountant` to post adjusting entries (`--adjusting`) |
| `hard_close` | Rejects every posting until an `owner` explicitly reopens the lock with an audited reason |

```bash Soft close for CPA review, then hard close after filing
books period lock --through 2026-12-31 --mode soft_close --reason "Ready for CPA review"
books period lock --through 2026-12-31 --mode hard_close --reason "2026 return filed"
books period list
```

Reopening a lock requires owner authority and records a mandatory audit reason: `books period reopen <lock-id> --reason "Post CPA AJE #3"`.

## 1099 reporting

Thresholds are versioned by tax year in the `tax_rules` table rather than hardcoded:

- **2025:** `$600.00` (IRC §6041A)
- **2026 and later:** `$2,000.00` (OBBBA §70433)
- **IRC §6050W exclusion:** Payments recorded with `--method card`, `stripe`, or `paypal` are separated into `excluded_card_total` and excluded from 1099-NEC/MISC totals.
- **Missing W-9 alerts:** Any `is_1099_eligible` vendor above threshold without `w9_status = received` and an encrypted TIN raises `missing_w9_alert: true`.

```bash Check 1099 candidates and missing W-9s
books report 1099 --year 2026
```

## CPA Tax-Preparer packet

Export a verified year-end ZIP for your accountant (directly importable into UltraTax CS, Lacerte, CCH Axcess, and Drake):

```bash Export year-end CPA ZIP
books export cpa-packet --year 2026 --basis cash --out ./northwind-2026-cpa.zip
```

The command runs `books report sanity-check` first and exits `9` if any fatal check fails (unbalanced books, broken audit chain, or open review queue items). Passing `--override` exports anyway and stamps the override permanently onto `00-cover-and-tieout-checks.csv`.

The ZIP contains:
- `00-cpa-workpapers.xlsx` (7-tab Excel workbook: Trial Balance, P&L, Balance Sheet, Cash Flow, Aging, Fixed Assets / §179, Vendor 1099)
- `00-executive-summary.pdf` and `00-cover-and-tieout-checks.csv` + `00-manifest.json`
- `01-trial-balance.csv` through `10-adjustments-and-reversals.csv`
- `attachments/` containing every receipt and statement linked to the tax year

## Verify close readiness

:::proof Run the pre-close sanity gate
books report sanity-check --year 2026
---output---
CHECK                    SEVERITY  PASSED  DETAIL
audit_integrity          fatal     true    verified 17 audit event(s), head=37ce8ab227b1
trial_balance_balanced   fatal     true    debits=28325.00 credits=28325.00
balance_sheet_equation   fatal     true    assets=22587.50 liabilities+equity=22587.50
review_queue_empty       fatal     true    0 open staged transaction(s) through 2026-12-31
+ vendor_1099_w9_complete  warning   true    0 vendor(s) require 1099; 0 missing W-9/TIN
:::
