# Implementation execution record

Historical rollout record. Releases R1–R6 now appear on main. See [tasks.md](tasks.md)
for current status and [DEPLOY.md](../../DEPLOY.md#private-notification-worker) for
operational readiness.

Owner request on 2026-10-13 supersedes the earlier R1-only handoff: implement all six releases of issue81 with subagents and separate worktrees, one PR per release in one gh stack; review every release and address all P1/P2 findings before pushing implementation; CI must pass on all PRs. Use GPT 6 Luna for routine test/CI work. No merge to main is requested.

The requirements checklist has one open technical-readiness item. The owner explicitly requested commencement after the review and subsequent product decisions. Resolve each affected release's contracts before its implementation and preserve the checklist's honest status; no blanket completion claim.

## Integration sequence

- R1 branch codex/notifications-r1-status-links; worktree notification-release-1. Status and navigation use separate part worktrees/commits, integrated and reviewed together.
- R2 branch codex/notifications-r2-device-setup, based on reviewed R1.
- R3 branch codex/notifications-r3-durable-delivery, based on reviewed R2.
- R4 branch codex/notifications-r4-rsvp-reminders, based on R3.
- R5 branch codex/notifications-r5-session-charges, based on R4 (independent trigger implementation may be authored against R3, then integrated).
- R6 branch codex/notifications-r6-announcements, based on R5 (independent module implementation may be authored against R3, then integrated).

Final gh stack is main -> R1 -> R2 -> R3 -> R4 -> R5 -> R6. No planning-only seventh PR. R1 includes the original planning commit. Isolate shared-file integration and migrations; never simultaneously test branches against the same truncating database/schema.

## Validation

Disposable PostgreSQL16 container rally-notification-test bound to 127.0.0.1:55481; synthetic database badminton_club_test. Test-only credentials are held in the orchestration session, not committed. Baseline actual database-backed go test ./..., frontend lint/build and 329 Vitest cases passed. Lint has the pre-existing SessionDetail effect warning; no new warning is acceptable. Each release gets scoped/full appropriate tests and independent diff review before implementation is pushed; cheap-model helper monitors CI afterward.

## Review gates

Each release review compares only that release against its parent branch, including pending edits. Report P1/P2 findings, fix and rerun relevant tests/review until none remain. Do not push new implementation until this gate passes. Keep a release-specific review/validation entry below, then attach each created PR to this chat and link the six PRs using gh stack.

## Status

R1 is [PR #86](https://github.com/karthik-chejerla-hai/weekday-masters/pull/86), reviewed with no P1/P2 findings and all required/preview CI green. Local verification passed backend database race tests (72.0% coverage), frontend 351 unit tests (81.47% lines), lint/build/typecheck and all 122 desktop/mobile browser tests.

R2 is [PR #88](https://github.com/karthik-chejerla-hai/weekday-masters/pull/88), stacked on R1 and independently reviewed with no P1/P2 findings. Existing registrations, IDs and owners remain intact regardless of old flags; ordinary logout keeps registration. Explicit device setup, proof-based account-switch cleanup, invalidated legacy repair and cross-tab operation fencing replace notification preferences. Waitlist emission is removed while promotion/locking remains. Local validation: backend service/handler race suites, 381 frontend unit tests, device/browser regression cases, lint, build and typecheck. All PR CI and preview checks pass.

R3 is locally implemented and independently reviewed with no P1/P2 findings. Durable event/outbox transactions, fenced per-device attempts, bounded retries and remaining-expiry FCM TTL replace immediate sends. Provider outages preserve pending intent; definite stale-token rejection can retry a healthy same-owner rotation. Deployment stops capture suppression. Legacy timing stays until the persisted R4 marker, with shared transaction/dispatch fencing. Private OIDC worker plus independent scheduled backlog health checks, deployment protocol tests, fixed $20 reporting and queued/suppressed nudge feedback are included. Production queue activation fails closed without worker provisioning; stopped preparation is supported. Terminal failed/partial/uncertain outcomes emit safe ERROR aggregate counters. Operators must configure identities, Scheduler API/IAM and alert routing before activation. No cloud provisioning was performed locally. Backend scratch-DB race/CI coverage (70.7%), frontend 358 tests (81.71% lines), lint/build and mocked deployment protocol checks pass. Final stacked CI remains to run.

R3 is [PR #89](https://github.com/karthik-chejerla-hai/weekday-masters/pull/89), stacked on R2. Independent review found no P1/P2; backend, frontend, browser and both preview deploy checks pass.

R4 is [PR #90](https://github.com/karthik-chejerla-hai/weekday-masters/pull/90), stacked on R3. It preserves configurable RSVP deadlines from PR #95 (initial club default: 50 elapsed hours), creates 96h/60h reminders only for members with no RSVP while their stored window is open, and retires the legacy reminder scheduler. Notification cutover does not rewrite deadlines. An explicit deadline extension can restore a future unpublished reminder stage, without replaying a past-due or published stage. Independent review caught and cleared three P2s: lost status-close mapping, deletion blocked by reminder-stage rows, and safe handling of in-flight/partially accepted reminders during deletion. A follow-up audit removed accidentally retained rebase markers and obsolete timing variables from `.env.example` and both deploy workflows; the follow-up review is clear. Local verification passes the backend suites, frontend 376 tests, lint and production build. The production build reports the existing large-chunk advisory. Stacked CI is running.

R5 is [PR #92](https://github.com/karthik-chejerla-hai/weekday-masters/pull/92), stacked on R4 and independently reviewed with no P1/P2 findings. Atomic settlement/expense receipts snapshot each liable member's exact charge and post-settlement balance; below-$20/negative warnings share one push. Reversals suppress unsent original receipts, preserve any accepted/uncertain outcome and issue a correction linked to the original settlement. Manual nudges use stable request IDs, same-ID retries, a 24-hour per-member cooldown and send-time eligibility checks. Members can nudge from Manage Members or Balances, and session-charge alerts open the exact historical split. OpenAPI documents request/response IDs, durable delivery states and historical settlement lookup. Local author validation passed the real-DB full Go race suite, 367 frontend tests, lint/build/typecheck and 16 desktop/mobile navigation checks. R5 is rebased onto final R4; stacked CI is running.

R6 is locally implemented, stacked on R5 and independently reviewed with no P1/P2 findings. Announcements and cancellations use one transaction for publication, recipient history and outbox intent; stable request IDs make retries idempotent and conflicting reuse returns 409. Audience/count snapshots stay stable, and pause state suppresses delivery without blocking saved history. Admin copy reports truthful saved/queued/suppressed counts and preserves request identity through retry/reload. R5 API contracts remain in the merged OpenAPI and notification docs. Local post-integration checks pass full `go test ./...`, 391 frontend tests, lint, production build, and author validation included a real-DB backend race suite plus desktop/mobile announcement tests. Final API/category copy and architecture docs are being recorded; the sixth PR and its preview CI remain.

