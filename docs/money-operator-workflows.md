# Withdrawals and opening balances

Use these approved-admin operator workflows alongside the [ledger API contract](../backend/internal/handlers/openapi.yaml). Amounts are integer AUD cents. The API records ledger movements. Payments are made separately.

## Record a withdrawal

Record a settled refund or payout with `POST /api/admin/transactions/withdrawal`. Supply a new UUID as `request_id`, the member's `user_id`, a positive `amount_cents`, a short `description` from the payment record, and its effective `occurred_at` in RFC3339. The amount reduces both the member's balance and the club bank balance. Confirm the dated movement in the ledger and check the club position. If the response is lost, retry the same payload with the same `request_id` to recover the original result. Use a new UUID for a separate withdrawal.

Withdrawals stay on the operator API because they reflect money already paid out and may require manual bank reconciliation. A mistaken top-up uses the reviewed reversal workflow in Money.

## Set opening balances

For a new club ledger, reconcile the member credits or debts, bank balance, court credit, and shuttle stock against the source records. Use the [reviewed import workflow](../specs/002-splitwise-history-import/quickstart.md) when migrating Splitwise history. For a simple go-live snapshot, `POST /api/admin/transactions/opening-balances` accepts a reviewed starting position. Supply each member's `user_id` and signed `balance_cents`, the bank and court-credit amounts, shuttle stock units and value, and the snapshot timestamp. The endpoint permits one opening snapshot.

Rehearse with a disposable database and verify `GET /api/admin/position/integrity` and the member balances before and after the authorized cutover. Use the audited asset-correction workflow for a later asset discrepancy. Opening balances stay an operator action because the source totals and cutover need joint review.
