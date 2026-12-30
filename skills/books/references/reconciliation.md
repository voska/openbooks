# Bank, Card & Processor Reconciliation Reference

Load embedded steps via `books procedures show reconcile`.

## Sign Conventions & Splits

- **Signed bank/card amounts in `staged_transactions`:** Positive (`> 0`) = Debit to source ledger account (bank deposit, credit card payment/refund); Negative (`< 0`) = Credit to source ledger account (bank spend, credit card charge).
- **Credit Card Payments:** Post or match as `DR 2100 Credit Card / CR 1000 Checking`. Never expense a card payment twice.
- **Stripe Gross/Fee Split:** When `fee_minor > 0`, `books queue post` automatically creates a 3-line balanced entry:
  `DR 1150 Stripe Clearing (net) + DR 5100 Processing Fees (fee) / CR 4100 Revenue (gross)`.
- **Plaid Sign Convention:** The Plaid adapter automatically inverts Plaid's outflow-positive sign and matches `pending_transaction_id` on settlement.

## Statement Reconciliation Flow

```bash
# 1. Store official monthly statement PDF
ATT=$(books attach upload 2026-12-mercury.pdf --json --results-only | jq -r '.id')

# 2. Start draft reconciliation
REC=$(books reconcile start --account 1000 \
  --start-date 2026-12-01 --end-date 2026-12-31 \
  --opening 10000.00 --ending 12345.67 --attachment "$ATT" \
  --json --results-only | jq -r '.id')

# 3. Inspect uncleared posted lines on account 1000 via GL
books report gl --account 1000 --from 2026-12-01 --to 2026-12-31 --json

# 4. Finalize (refuses with exit 9 unless variance == 0.00!)
books reconcile finalize "$REC" --line "<line_id_1>,<line_id_2>"

# 5. Verify 365-day continuity (zero date gaps, ending == next opening)
books reconcile coverage --account 1000 --from 2026-01-01 --to 2026-12-31 --json
```
