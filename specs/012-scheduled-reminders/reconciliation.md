# Scheduled-reminder draft and notification release overlap

This is the 14 November 2026 comparison of the scheduled-reminder draft and
notification releases R3 and R4. Those releases shipped. Use [spec 011](../011-notification-delivery/spec.md)
for recipient and reminder policy and the [deployment guide](../../DEPLOY.md#private-notification-worker)
for the current scheduler and operational checks.

## Implementation to reuse

Issue #99 asks for reminder execution independent of an idle/scaled-to-zero API.
Notification R3 (#89) already contains the intended private scheduled worker,
durable outbox and fenced per-device dispatcher. R4 (#90) adds persistent RSVP
reminder scanning and replaces the legacy scheduler. The mapping below records
where those requirements landed.

- FR-001/002/008/009/010/012: map to R3 worker invocation, device retention,
  monitoring and operational guide. Inspect `.github/scripts/notification-worker.sh`
  and its deployment-protocol tests; verify actual IAM/Scheduler/readiness in a
  separately recorded operational step.
- FR-004: map to R3 outbox identity/lease and acceptance/uncertainty tests, including
  `TestDeliveryOutboxConcurrentAtomicIdentityAndRollback`,
  `TestDeliveryRecoverUnsentAndFenceInflightUncertainty` and
  `TestDeliveryAcceptancePersistenceFailureRecoversUncertain` in
  `backend/internal/services/notification_dispatcher_test.go` on #89.
- FR-005/007/011: map to R4 scanner/cutover and R3 fake-provider/private-worker
  checks. R4 tests include `TestRSVPScannerExactBoundariesAndEveryResponseStopsReminders`,
  `TestRSVPScannerOutageAndLateCreationPublishOnlyLatestUsefulStage`,
  `TestRSVPScannerRolloutCutoffAtomicAndRepeatSafe` and
  `TestRSVPScannerDSTAndCancellationClosure`.
- Issues #96 (deduplication) and #97 (partial acceptance) overlap these same
  tests/services. Link their exact acceptance criteria to executed tests before
  closing issues; shared implementation alone is not proof of completion.

## How the draft differed from the shipped policy

1. **Timing:** the draft preserves legacy 24h/12h session reminders plus a 6h
   deadline alert. R4 instead implements 96h/60h RSVP reminders for members with
   no response, bounded by stored deadlines. The initial deadline default is
   50 elapsed hours. Spec 011 records the policy delivered by issue #81 and R4.
2. **Pause/resume:** draft FR-006 says suppression must not consume an identity
   that prevents later eligible delivery. R3/R4 explicitly preserve suppressed
   origin/publication without replay after a pause lifts (for example
   `TestDeliverySuppressedOriginNeverReplaysAfterPauseLift` and
   `TestRSVPScannerPausedPublicationDoesNotReplayOnResume`). A suppressed
   publication retains its historical record after a pause lifts.
3. **Catch-up:** the draft describes useful-window catch-up generally; R4 uses
   a rollout cutoff and publishes only the latest useful stage after a missed run.
4. **Uncertain acceptance:** an ambiguous provider attempt is recorded without
   automatic resubmission. A known transient failure can receive a bounded retry.

R3 and R4 shipped the spec 011 policy. The checklist below records the
validation proposed at the November review. See the current deployment guide
for operational verification.

## Historical validation checklist

- [ ] Map the four policy differences above to an explicit agreed contract.
- [ ] Run relevant tests on the rebased R3/R4 release heads with a disposable DB.
- [ ] Prove worker authorization and duplicate/uncertain/partial outcomes with
  synthetic recipients and fake providers.
- [ ] Validate migration repeatability, old/new sender cutover and safe rollback.
- [ ] Record operational prerequisites and separately authorized rollout results.
- [ ] Only then reconcile/close #99/#96/#97 or document the precise remainder.

No production infrastructure, real member data or live notification sends were
used for this mapping. Test names identify existing acceptance candidates, not
tests executed during this documentation step.
