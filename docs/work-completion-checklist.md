# Work completion and dead-code removal checklist

Updated 24 December 2026 (Australia/Sydney).

## Shipped work

- [x] Notification releases R1–R6 landed in PRs #86, #88, #89, #90, #92 and #93.
  See the [notification checklist](../specs/011-notification-delivery/tasks.md)
  for validation and the [deployment guide](../DEPLOY.md#private-notification-worker)
  for activation and operator checks.
- [x] Shared expense entry and grouped history shipped in #124.
- [x] Reviewed amendments and reversals for native settlements and shared expenses,
  plus expandable shared expense shares, shipped in #143.
- [x] PR #145 contains the PWA and preview cleanup fixes and removal of the confirmed
  unused code. Its merge and hosted checks are tracked in that PR.

## Follow-up scope

- [x] Add reviewed native top-up amendments and reversals.
- [x] Add Sessions and Shared expenses filters beside All and Top-ups.
- [x] Document [operator workflows](money-operator-workflows.md) for withdrawals and opening balances.

See the [money status and historical task plan](../specs/014-member-transaction-corrections/tasks.md).
Hosted delivery activation and real-device receipt are operational checks.

## November rollout evidence

This section records what was observed during the 13–14 November rollout. The current
status is above.

- 13 November audit: frontend build and 426 tests passed; Go tests passed with DB
  cases skipped. This is baseline evidence only, not validation of integration work.
- 14 November: checklist created; preservation and R2 integration work started.
- Preservation: original #99 Markdown copied unchanged to
  `specs/012-scheduled-reminders/`; requirements mapping and unresolved timing,
  suppression and catch-up differences are in `reconciliation.md` there.
  No policy change is implied by the mapping; R2 does not depend on that decision.
- Local backups: `tmp/dead-code-audit/2026-11-14/` contains worktree/status snapshots,
  the two-line R1 patch and validation logs. Originals are untouched.
- R2 integration worktree:
  `/Users/karthikchejerla/.codex/worktrees/rally-r2-integration-20261114/weekday-masters`,
  branch `work/notification-r2-integration`. Current main merged at `f50f235`.
  There were no Git conflicts, but real-DB execution exposed three stale guest
  constructor calls and three obsolete promotion-alert assertions; those are
  adapted while retaining actual promotion/capacity checks.
- Independent review found a first-login legacy-token discovery failure could
  bypass former-account cleanup. Three new regression cases failed before the
  fix; the SDK lookup now propagates failures and persisted discovery state is
  retried before sign-in completes. A fourth regression covers configuration loss
  with a surviving browser subscription. Targeted Firebase/device suite: 49 passed.
- R2 final local checks: full PostgreSQL 16 backend race suite passed, 72.3%
  coverage; 467 frontend tests, build, lint/coverage and E2E typecheck passed;
  148 desktop/mobile browser tests passed. Lint retains one pre-existing
  `SessionDetail` dependency warning. Both independent reviews found no remaining
  actionable P1/P2 issues after fixes.
- Published R2 integration: merge `f50f235` and privacy/guest fix `0d3734e` are
  pushed to PR #88. Evidence is
  `specs/011-notification-delivery/r2-integration-validation.md` on that PR.
- Fresh #88 CI at `0d3734e`: backend/frontend coverage, desktop/mobile browser
  tests, all CodeQL analyses, aggregate coverage and both preview deployments
  passed. GitHub reports CLEAN. Production/image/badge jobs are intentionally
  skipped on this PR. Evidence: Actions runs `43523175597`, `43523175503` and
  `43523167800`; [PR #88](https://github.com/karthik-chejerla-hai/weekday-masters/pull/88).
  The PR is merge-ready; no main merge or production activation was performed.
- Fresh #88 preview passed database branch creation and migrations; the old #89
  HTTP 401 should be rechecked on its updated head before changing credentials.
- Non-checkout R3 merge probe against updated R2 found ten conflict files:
  database migrations, notification service/cancellation tests, browser worker,
  Firebase, notification destinations, device state/tests, and two release docs.
  R3 must retain the R2 discovery-retry privacy fix during resolution; no R3
  source worktree was changed by this probe.
- 14 November stack implementation: R3/R4/R5/R6 are integrated on isolated
  branches and pushed to #89/#90/#92/#93. Actual `gh stack link` created GitHub
  stack #113 with #88 as the unmerged bottom dependency; merged #86 is excluded.
  Verified each stack entry and base through GitHub's stack API.
- Incremental local validation: full real-DB race suites passed on all four
  releases (71.9% / 73.1% / 73.3% / 73.3% coverage). Frontend suites passed
  469 / 470 / 479 / 485 tests; the combined top passed 154 desktop/mobile browser
  tests. Build/lint/coverage/typecheck passed. Existing lint/chunk advisories remain.
- Reviews: separate standards/spec reviews cleared all four releases after R3
  producer/status fixes and R5 generic-reversal/config regression coverage.
- Historical #89 preview 401 did not reproduce: its fresh preview created the
  database branch and migrated it successfully. Hosted checks/previews for all
  published heads are being monitored; no main merge/production activation.
- Combined testing instructions are in `docs/notification-stack-testing.md` on
  #93. Its newest successful preview contains every layer together; preview
  member push stays stopped. Main merges and live worker activation remain open.
