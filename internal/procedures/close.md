# Month-End & Year-End Close Procedure

1. **Ingest & Clear All Feeds:** Ensure every active bank, credit card, processor, and payroll source has synced through period-end and zero `unmatched` items remain in `books queue list`.
2. **Process Personal Reimbursements:** For out-of-pocket spend, create/submit/approve/settle `books claim` vouchers with exact spot FX rates, IRS business purposes, receipts attached, and verify `2200 Reimbursements Payable` ties to open claims (`$0.00` when settled). Review any line flagged `de_minimis_flag=true` (`>=$2,500`) for capitalization / §179.
3. **Reconcile All Bank & Card Accounts:** Finalize every bank and credit card reconciliation through period end with `$0.00` variance and confirm `books reconcile coverage` reports `covered_completely=true`.
4. **Verify Multi-Entity Eliminations (If Applicable):** Run `books group trial-balance --parent <parent> --as-of YYYY-MM-DD --eliminate` and confirm intra-group Due To/Due From (`1400`/`2500`) and Intercompany Revenue/Expense (`4900`/`6900`) eliminate to `$0.00` while external related-party transactions remain intact.
5. **Run Integrity & Tie-Out Gates:**
   - `books verify` (SHA-256 audit hash chain + posted balances + intercompany pairs).
   - `books report sanity-check --year YYYY`.
   - Confirm `books report balance-sheet --as-of YYYY-MM-DD` has `balanced=true` and `books report cash-flow` has `tied_out=true`.
6. **Soft Close for CPA Review:** Run `books period lock --through YYYY-MM-DD --mode soft_close --reason "Month/Year-end close"` (allows CPA `is_adjusting=true` AJEs only).
7. **Export CPA Packet (Year-End):** Run `books export cpa-packet --year YYYY -o <entity>-YYYY-cpa.zip` and review `books report 1099 --year YYYY` for missing W-9 alerts.
8. **Hard Close After Filing:** Once tax returns are filed and CPA AJEs are posted, lock permanently with `books period lock --through YYYY-12-31 --mode hard_close --reason "Return filed"`.
