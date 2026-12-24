# Tasks

- [x] Extend native history response and OpenAPI documentation with stored session status.
- [x] Render cancellation and suppress settlement/game actions.
- [x] Cover native state propagation and cancelled/played/settled/imported cards.
- [x] Frontend build, lint (one existing hook warning), and all 533 tests pass.
- [x] Full backend race suite on disposable PostgreSQL 16 (including reminder/dispatcher/worker regressions).

The specific production record from 10 November was not accessed or changed. It will render as cancelled if its stored status is cancelled.

## Dashboard expense prompt follow-up (24 November)

- [x] Preserve stored status in outstanding-expense responses.
- [x] Exclude explicit cancellations from dashboard expense prompts and counts for admins and members; hide cancellation-only prompts.
- [x] Reproduce failures before fixing them; verify all 556 frontend tests, build and lint (one existing hook warning).
- [x] Full backend race suite passes against disposable PostgreSQL 16.
- [x] Verify the 24 November production record using read-only SQL after CLI sign-in. It is stored as open with no cancellation reason, settlement or game results, explaining the expense prompt. The defensive code change alone does not correct this record.
- [x] After user approval, apply the guarded retrospective cancellation correction to the 24 November production record. Confirmed status is cancelled. Only status, reason and updated timestamp changed; no notifications or money movements were created.
