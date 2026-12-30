# Bank & Credit Card Reconciliation Procedure

1. **Verify Sync Completeness:** Run `books queue list --status pending` and `--status unmatched`. Never post `pending` card holds; wait for bank settlement.
2. **Clear Review Queue & Duplicates:**
   - Check `fuzzy_duplicate_of` flags for CSV vs. live-feed overlaps; `books queue ignore <id> --reason "duplicate"` after verifying the matching entry.
   - Recognize internal transfers & credit card payments (`DR Credit Card Liability / CR Checking`), never double-counting card payments as expenses.
   - For Stripe payouts/charges, preserve gross revenue vs. `5100 Payment Processing Fees` split.
3. **Attach Official Statement:** Upload the monthly statement PDF via `books attach upload statement.pdf` and note its attachment ULID.
4. **Start Reconciliation:** `books reconcile start --account <code> --start-date YYYY-MM-DD --end-date YYYY-MM-DD --opening X.XX --ending Y.YY --attachment <att-id>`.
5. **Tie Out to Exact $0.00 Variance:** Match cleared `journal_lines` against the statement and run `books reconcile finalize <recon-id> --line <id1>,<id2>,...`. OpenBooks refuses finalization unless `variance == 0.00`.
6. **Prove Continuity:** Run `books reconcile coverage --account <code> --from YYYY-01-01 --to YYYY-MM-DD` to verify zero date gaps and exact `prev.ending == next.opening` balance continuity.
