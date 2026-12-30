# CPA Handoff, Tax-Year 1099s & Tax Elections Reference

## Pre-Export Readiness Gate

Before handing books to a CPA, run:
```bash
books report sanity-check --year 2026 --json
books report 1099 --year 2026 --json
books verify --json
```

## Tax-Year-Versioned 1099-NEC / 1099-MISC Rules

Thresholds are stored in `tax_rules` by tax year — never hardcoded:
- **2025:** `$600.00` (IRC §6041A)
- **2026+:** **`$2,000.00`** (OBBBA §70433)
- **IRC §6050W Exclusion:** Payments made via `card`, `stripe`, or `paypal` are automatically tracked in `excluded_card_total` and excluded from 1099-NEC/MISC filing totals.
- **Missing W-9 Alert:** Any `is_1099_eligible` vendor meeting the statutory threshold with `w9_status != "received"` or no encrypted TIN triggers `missing_w9_alert: true`.
- **TIN Protection:** Vendor TINs are encrypted at rest via AES-256-GCM (`BOOKS_MASTER_KEY`). Only `owner` or `accountant` (`tax-preparation` pack) can decrypt via `books counterparty reveal-tin <code>`, and every reveal is appended to `audit_events`.

## One-Command CPA Tax-Preparer Packet

```bash
books export cpa-packet --year 2026 -o ./example-studio-2026-cpa.zip
```
Refuses with exit `9` if fatal sanity checks fail (use `--override` only with explicit owner approval; override status is permanently stamped on `00-cover-and-tieout-checks.csv`).

Contents of the ZIP:
- `00-cpa-workpapers.xlsx` (styled 7-tab Excel workbook: Trial Balance, P&L, Balance Sheet, Cash Flow, Aging, Fixed Assets/§179, Vendor 1099)
- `00-executive-summary.pdf` (formatted PDF 1.4 executive summary + tie-out gate proof)
- `00-cover-and-tieout-checks.csv` + `00-manifest.json`
- `01-trial-balance.csv` (Tax Line Code, Unadjusted, Adjustments, Adjusted)
- `02-profit-and-loss.csv` (Accrual + Cash Basis)
- `03-balance-sheet.csv` & `04-cash-flow.csv`
- `05-general-ledger-detail.csv` & `06-ar-ap-aging.csv`
- `07-bank-reconciliations.csv`
- `08-fixed-assets-and-179.csv` (includes every `>= $2,500` de minimis hardware line for §179/bonus review)
- `09-vendor-1099-summary.csv` & `10-adjustments-and-reversals.csv`
- `attachments/` (all referenced receipt & statement blobs)

## Human-Only Tax Elections (Never Decide Autonomously)

Always escalate to the owner + CPA:
- §179 vs. Bonus Depreciation vs. MACRS elections on `>= $2,500` assets
- Cash vs. Accrual method changes (Form 3115)
- S-Corp reasonable compensation or entity classification changes
- Home office / vehicle mileage / owner draw vs. loan reclassifications
