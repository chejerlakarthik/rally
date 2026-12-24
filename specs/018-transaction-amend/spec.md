# Amend and reverse transactions

The later [member money follow-up](../014-member-transaction-corrections/tasks.md#delivery-status)
extends these routes to native top-ups. Top-up reviews bind member and bank balances before
confirming an amendment or exact reversal. The rules below describe sessions and shared expenses.

An admin can **amend** or **reverse** a session settlement or a shared expense from one place, with the
same rules for both. Members can see the shares of a shared expense the same way they see the shares
of a session.

Origin: the 22 Dec 2026 session was settled with the extra court at $30/h, but the venue charged
$29/h. The app had a reversal endpoint for settlements but no screen for it, and no amend at all, so
the only fix was a $2 balance correction that left each player 25c overcharged.

## Decisions

These were agreed with the club owner on 2026-12-24.

1. **A reason is required** to amend or reverse. It shows in the ledger beside the entry.
2. **One notice per member whose amount changed** on amend, showing old amount, new amount, new
   balance and the reason. Members whose amount is unchanged get no notice. A member added or removed
   by the amend gets a notice with $0 as the old or new amount. A plain reversal keeps its current
   behaviour: one "reversed" notice to each affected member.
3. **One ledger row per chain.** The original, its reversal and each replacement form a chain. The
   ledger shows one row at the original date, with the current amounts and an "Amended" or
   "Reversed" label. The history is inside the row. The reversal and replacement are dated at the
   original's date, so running balances read as if the current version was always there.
4. **One set of routes for every kind**, with a handler per kind (`TransactionCorrector`). Kinds with no
   handler are refused, so imported history, opening balances, top-ups, withdrawals and asset
   purchases keep their existing rules (spec 014 FR-025).

This spec replaces the open correction parts of spec 014 (FR-010 to FR-013, FR-019, FR-022) for
session settlements and shared expenses. It also replaces spec 016's "Corrections" section and its
"Member view" difference: members now see shared expense shares.

## Terms

- **Amend**: replace a transaction with a corrected version in one atomic step.
- **Reverse**: undo a transaction with its exact inverse, leaving nothing in its place.
- **Chain**: an original transaction, its reversal and its replacement, followed through each later
  amend.
- **Current version**: the transaction in a chain that nothing has reversed. Only the current version
  can be amended or reversed.
- **Replacement**: the new transaction an amend posts. Its `corrects_transaction_id` points to the
  version it replaces.

## 1. Shared rules

An amend runs in one database transaction:

1. Take the financial table locks (`lockFinancialTransactions`), lock the original transaction, and lock
   its kind's state (for a settlement: the session row, then the settlement row).
2. Check that the original is the current version: no transaction has `reverses_transaction_id` equal to
   it.
3. Post the exact inverse of the original, kind `reversal`, **dated at the original's `occurred_at`**,
   with `correction_reason` set.
4. Post the replacement with `corrects_transaction_id` = original, `correction_reason` set, and the
   original's `occurred_at` unless the admin changed the date (shared expense only).
5. Queue the notices (section 5).

A failure at any step writes nothing.

A reverse is steps 1 to 3 and a reversal notice. Reversals are now dated at the original's
`occurred_at` (previously: now). Existing reversals are not changed.

Rules for both kinds:

- Only approved admins can amend or reverse.
- The reason is required, 1 to 1,000 characters after trimming, with no control characters except
  newlines.
- Only the current version can be changed. A replacement can be amended again. A reversal cannot be
  amended or reversed.
- An amend that changes nothing is refused (`no_change`). For a shared expense, a change to only the
  description or the date is a change.
- Preview returns a `fingerprint` over the original transaction ID, the new inputs and the resulting
  amounts. Confirm must send it as `expected_fingerprint`; a mismatch is refused with
  `stale_preview` and the form previews again.
- Confirm carries a client `request_id` and runs through `runMoneyOperation` with action
  `amend_transaction` or `reverse_transaction`. A retry with the same ID and contents returns the first
  result and posts nothing. The same ID with different contents is refused with `request_conflict`.
- Debt is allowed. The club-position identity check runs on every post, as now.

Data: no new table and no new column. The links are `transactions.reverses_transaction_id`,
`corrects_transaction_id`, `correction_reason`, `created_by` and `money_operation_id`. For a settlement,
the old settlement row gets `reversed_at` and `reversed_by`, and a new settlement row references the
replacement transaction, so a session always has at most one live settlement.

## 2. Session settlement handler

Admins see **Amend** and **Reverse** on a session's settlement page and on its ledger row.

The amend form is the advanced settlement form in amend mode. It opens with the live settlement's
recorded values, never current club defaults. The admin can change the base and extra-hour court
rates, the extra hours, the actual shuttle count and each charge line (member, guest charged to them,
hours played, comped). Base hours and shuttles per hour come from the recorded settlement and are
shown but not edited, as in the normal settlement form; a request that changes either is refused with
`fixed_field_changed`. "No change" compares the lines in any order. The form previews on every change, asks for the reason, and shows each
member's old charge, new charge and difference, plus court credit and shuttle stock before and after.
Negative results are shown clearly.

Checks: a cancelled or imported session cannot be amended. A member who is now removed may stay if they
were on the original; a removed member cannot be added. An amend that changes a removed member's amount,
including dropping them, is refused with `removed_member_changed`, because a removed member must hold a
zero balance. The stock check runs after the reversal.

Shuttle value does not recost unchanged usage at today's average price. Let the original consume
`(U0, V0)` (units, cents) in total and the amend use `U1` units:

- `U1 = U0`: value `V0`.
- `U1 < U0`: value `round_half_up(V0 × U1 / U0)`; zero units is zero value. The rest returns to stock.
- `U1 > U0`: `V0` plus the value of `U1 − U0` units consumed from the stock held after the reversal,
  using the existing nearest-cent stock rule.

The whole-session value is then spread across bands with the existing actual-count rules. A settlement
recorded without an actual count opens with its recorded unit total as the count and becomes an
actual-count settlement after the amend. A per-shuttle price is never stored.

Reverse leaves the session unsettled. It returns to "awaiting settlement" and can be settled with the
normal form.

## 3. Shared expense handler and shares view

Admins see **Amend** and **Reverse** on each shared expense row. Amend opens the expense form in amend
mode with the stored inputs from `money_operations.canonical_payload` (description, date, total, payer,
split method, participants with amounts or weights). Every field can change, with the same limits as a
new expense. A removed member may stay if they were on the original; a removed member cannot be added.
An amend that changes a removed member's share or payment, including dropping them, is refused with
`removed_member_changed`.
The preview shows each member's old share, new share and difference, and the payer's old and new
credit. The replacement's money operation stores its own inputs, so a later amend starts from them.
If an expense has no stored inputs, the form opens with the ledger amounts as an exact split.

In the ledger, each shared expense is one grouped row like a session: description, date, total,
participant count, payer ("Paid by Karthik" or "Paid by club bank"), and "Your share" in My ledger.
**View shares** shows Member, Share, Balance after; the payer's line says "Paid $X for the group.
Balance change +$Y". A payer who is not a participant shows a $0 share. Every approved member can see
the shares. My ledger shows the expenses a member is on; All members shows every expense.

The ledger alone cannot give the payer's share (the payer has one net entry), so the history query
rebuilds shares from the stored inputs with `internal/services/money` and checks them against the
ledger entries. If the inputs are missing or disagree, the row shows only the net ledger amounts with
the note "Shares unavailable; showing balance changes."

## 4. Ledger display and history

One row per chain, at the current version's date (a settlement uses its session date). Grouping
happens before filtering and paging. An amended chain shows the current amounts and an "Amended"
label. A reversed chain shows the reversed amounts in grey with a "Reversed" label; they do not count
in totals. Reversal transactions that belong to a chain are not shown as separate rows.

The expanded row shows the shares and then the history, newest first:

> Amended on 24 Dec 2026 by Karthik. Reason: Venue charged $29/h for the extra court.
> Total $194.99 → $192.99
> Hari $24.38 → $24.13 · Karthik $48.75 → $48.25

or "Reversed on … by …. Reason: …". The note under the table reads "Balances are recalculated from the
amended figures." when the chain is amended.

A member removed by an amend still sees the chain in My ledger, with a $0 share and a history line with
their old amount. The session settlement page shows the live version, an "Amended" banner and the
same history. Badminton spend counts only the live version; shared expenses stay out of it.

Older reversals of other kinds (such as the 25 Oct shuttle purchase) are out of scope and unchanged.

## 5. Notifications

- New notification type `transaction_amended`. For each member whose amount differs between the old
  and new version (a missing member counts as $0), queue one notice: title "<title> amended", body
  "Your share $old → $new. Balance $balance. Reason: <reason>". It opens the session settlement page
  for a settlement and `/money` for a shared expense.
- An amend sends no reversal notice and no new charge or share notice. It suppresses unsent receipts of
  the original, as a reversal does today.
- A plain reverse keeps today's notices: settlement reversal re-queues the charges with the reversal;
  shared expense reversal sends "Shared expense reversed". The reason is added to the body.
- Notices are queued inside the posting transaction through the existing outbox, so a rolled-back amend
  sends nothing.

## 6. API, errors and tests

All routes are on the `/api/admin` group.

- `GET /transactions/:id/amend` returns the form seed:
  `{ kind, transaction_id, actionable, settlement?: { session_id, session_title, settlement_id, input },
  expense?: { input, from_ledger } }`. `input` uses the same JSON shape as the existing settlement
  request (`per_hour`, `actual_shuttles`, `base_hours`, `base_rate_cents`, `extra_hours`,
  `extra_rate_cents`, `shuttles_per_hour`, `lines[]`) or shared expense request (`description`,
  `occurred_on`, `total_cents`, `payer_user_id`, `split_method`, `participants[]`).
- `POST /transactions/:id/amend/preview` with `{ settlement?: <settlement request>, expense?: <expense
  request> }` returns `{ kind, transaction_id, fingerprint, title, old_total_cents, new_total_cents,
  changes: [{ user_id, member_name, old_cents, new_cents }], assets: { bank_cents, court_credit_cents,
  shuttle_units, shuttle_value_cents } before and after as { before, after },
  settlement_preview?, expense_preview? }`. `changes` holds every member on either version; a guest
  line counts toward its host.
- `POST /transactions/:id/amend` with the preview body plus `{ reason, request_id,
  expected_fingerprint }` returns `201 { replacement, reversal }` (both transactions).
- `POST /transactions/:id/reverse` with `{ reason, request_id }` returns `201` with the reversal. A
  session settlement delegates to the settlement reversal path. `POST /settlements/:id/reverse` stays
  and also requires a reason.

Errors use the existing `{ code, message }` shape: `reason_required`, `not_current` (already reversed or
amended), `not_correctable` (kind has no handler, or a reversal), `no_change`, `stale_preview`,
`request_conflict`, `removed_member_changed` (422: the amend changes a removed member's amount;
reinstate them first), `fixed_field_changed` (422: a settlement amend changes base hours or shuttles per
hour), plus the existing settlement and shared expense validation codes.

Ledger activity (`GET /api/accounts/activity`) gains, additively:

- on `game`: `transaction_id`, `settlement_id`, `amended`, `reason`, `history[]`;
- a new `expense` group: `{ transaction_id, description, occurred_on, total_cents, payer: { user_id?,
  name, bank }, split_method, reversed, amended, reason, shares_available, shares: [{ id, user_id,
  member_name, inactive, share_cents, paid_cents, amount_cents, balance_after_cents }], history[] }`;
- `history[]` items: `{ action: "amended" | "reversed", recorded_at, actor_name, reason,
  old_total_cents, new_total_cents?, changes: [{ user_id, member_name, old_cents, new_cents }] }`.

Tests:

- Backend, database-backed: amend and reverse for both kinds; the date rule; reason, current-version,
  no-change, stale-fingerprint and retry rules; the shuttle value cases; removed-member rules; the
  identity after every operation; concurrent amends produce one success; notices go only to changed
  members; activity grouping with history and rebuilt shares.
- Frontend unit: reason dialog, amend mode of both forms, grouped expense row, history, admin-only
  actions.
- Browser: an admin amends a settlement's extra-hour rate and reverses a shared expense, on desktop and
  mobile.

## Outside this change

Amend or reverse of top-ups, withdrawals, asset purchases, opening balances and imported history;
guests as payers; multiple payers; bulk amend; an undo of an amend other than amending again.
