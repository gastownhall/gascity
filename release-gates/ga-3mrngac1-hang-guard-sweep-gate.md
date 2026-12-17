# Shared completion waits release gate

**Verdict:** **PASS**

Deploy `ga-3mrngac1`; build `ga-rzn7t1`; independent review `ga-6j98ixn4`.
Reviewed source: `479755626a8e89b83aa01aab15079cecd7d56f28`. Tested scratch merge: `637dee21da9e6036e378a0b9c2a0b64f800cdaae`.
Base: `origin/main@70e9d041ee2bba32ba45bc6bba958c96b829d21a`. Remote deploy; push remote `fork`.
Retained packet: `/var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6`; canonical run: `/var/tmp/gc-heavy-gate/runs/ga-3mrngac1.c3`.

## Criteria

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Independent reviewer verdict PASS on the exact reviewed source, recorded in ga-6j98ixn4; no carryover or reviewer-added commit substituted. |
| 2 | PASS | All six acceptance criteria checked below; 85 changed tests and the hang-detector self-test actually passed. |
| 3 | PASS | Fresh full-scope canonical run, all five phases plus required split-strict and native floor; counts, skip measurements and six CI job accounts below. No failure attribution or waiver. |
| 4 | PASS | Zero unresolved HIGH findings. Two reviewer nits are non-blocking: eight waits use helper timeout messages instead of captured stdout/stderr, and one wait description names a failure. |
| 5 | PASS | Tested merge is clean including untracked files. Publication adds only this report; clean final branch is checked again before push and recorded on the bead. |
| 6 | PASS | Clean merge at origin/main@70e9d041ee2bba32ba45bc6bba958c96b829d21a; full default Bazel build/nogo on 1,531 targets passed remotely, 192.083 s. |
| 7 | PASS | One theme: shared completion hang guards in cmd/gc tests. All 34 changed source files are cmd/gc/*_test.go; no production or infrastructure change. |

merge_state: clean (origin/main@70e9d041ee2bba32ba45bc6bba958c96b829d21a)
merge_validation: merge result built, vetted and tested here; merge-time authority must preserve exact-head CI guarantees
gate_base_kind: current-tip
gate_base: 70e9d041ee2bba32ba45bc6bba958c96b829d21a
merge_scratch: /var/tmp/gc-merge-validate.e3tx57e5

## Acceptance evidence

| AC | Result | Verification |
|---|---|---|
| 1 | PASS | Builder accounts for 103 survivor hunks: 94 clean + 8 hand-ported + 1 subsumed. Independently, the multiset of all 623 added lines is identical from original port d9be2375ce6a72a4aeccde68fe61b9a09ad4f8f0 through reviewed refresh and this merge: 42 awaitClose, 53 awaitCond and 7 direct hangBudget arms replace 102 raw waits. Entire 2,104-line diff read. None of the reviewed port additions was lost. |
| 2 | PASS | Only 34 existing test files modified; both hangbudget_test.go and hangbudget_helpers_test.go untouched. TestHangBudgetStaysAHangDetector PASS in the canonical unit logs named in hang-detector-selftest-log.json. |
| 3 | PASS | All converted receives still await the same signal/value before the original value checks. The four KEEP tests retain explicit 2 s / 10 s / 2 s / 20 s bounds and rationale; the 150 ms negative window and timeouts passed into the code under test remain unchanged. Seven direct budget arms retain custom recovery, race or best-effort semantics. No new go statement, sleep, test function or test target. |
| 4 | PASS | At the pinned base, acceptance grep 180→113 (67 removed); broader grep 250→148 (102 removed). Every remaining hit maps to its file,line,function and identical base line in ac-remaining-waits.json; the four KEEP functions are identified, the other raw waits lie outside the converted survivor set. No raw wait added. |
| 5 | PASS | Full default build/nogo and canonical unit, acceptance, integration-packages, full integration, latency and split-strict passed. All 85 changed tests passed by name. |
| 6 | PASS | Port d9be2375ce6a72a4aeccde68fe61b9a09ad4f8f0 has first parent 5eb5e794d73e66a4ac748c15e953cd732f1ba5f4, proven on main; reviewed refresh adds main parent f07b9739b7aa20c2ad5a989131c91a7c5186e0b2. Old sweep 5aafea2ac9c06e536fa54336dcbaf23d7076d4eb is not an ancestor. Publication uses only a newly resolved deploy branch at the reviewed source. |

Scope guard: real, unmodified stack-aware ancestry check passed with accepted IDs ga-3mrngac1, ga-rzn7t1, ga-c89dcl27. The last is independently opened and identifies the same build/source refresh. No stack or cascade. Rechecked before publication.

## Canonical tests

test_cmd_scope: full-suite
test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-3mrngac1 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.e3tx57e5 --base 70e9d041ee2bba32ba45bc6bba958c96b829d21a --bead-json /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/bead.json --owned /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/diff-owned-platforms.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-3mrngac1.c3/evidence
test_counts: 167241 PASS / 0 FAIL / 630 SKIP
Counts are top-level Go result lines, summed per job; subtests are not included. Split-strict is recorded as its separate required validation lane below.
test_exec_mode: remote-exec
farm_test_seconds: 14811.917
fallback_reason: none; no local restart
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-3mrngac1.c3/evidence/remote/logs
waiver_ref: none; failure_attribution: none; policy_attribution: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned row)
heavy_mode: none (classifier exit 0); delta_gate: shadow/full,not-gate-pr,applied=false
All test results are remote strategy, no cached flags, attempt 1, inside their phase window, with terminal verdicts. Build/nogo caching is allowed.

```json
{
  "admission": {
    "class": "remote",
    "floor_gib": 25.0,
    "free_gib": 50.04461669921875,
    "waited_seconds": 0.001,
    "cap": 2
  },
  "rbe_state": {
    "rc_marker_present": true,
    "kill_switch_absent": true,
    "cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT",
    "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021",
    "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"
  },
  "test_exec_bep": {
    "unit": {
      "results": 452,
      "remote_executed": 452,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    },
    "acceptance": {
      "results": 26,
      "remote_executed": 26,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    },
    "integration-packages": {
      "results": 97,
      "remote_executed": 97,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    },
    "integration-full": {
      "results": 17,
      "remote_executed": 17,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    },
    "integration-latency": {
      "results": 1,
      "remote_executed": 1,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    }
  },
  "split_strict": {
    "decision": "required",
    "reason": "the change touches cmd/gc/adoption_barrier_test.go",
    "owed": true,
    "ok": true,
    "result": "pass",
    "result_reason": "the workflow's Split-strict verdicts step exited 0",
    "shards": 30,
    "targets": [
      "//cmd/gc:gc_split_strict_test",
      "//internal/api:api_split_strict_test"
    ],
    "evidence_errors": [],
    "farm_test_seconds": 1433.587
  }
}
```

Latency: both named budget tests passed on attempt 1 under probe clear. Load1 declined from 64.44 to 46.15 after 20 s; threshold 50, 8 measured readings, max 46.15, 0 over-threshold. Their full-integration copies were excluded as required.
Native floor:14/14 own steps exit 0, including beadstest,Darwin compile and both runner self-tests; remote admission released before the floor. Owned top-up: none needed.

```json
{
  "threshold": 15,
  "waited_seconds": 0,
  "wait_timed_out": 0,
  "run_start_load": 7.83,
  "run_max_load": 11.32,
  "run_mean_load": 10.14,
  "run_readings": 7,
  "wait_first_load": 7.83,
  "wait_max_load": 7.83,
  "wait_mean_load": 7.83,
  "wait_readings": 1,
  "read_errors": 0
}
```

### Changed tests

Lane-aware independent reread:85/85 real PASS. Four unit-lane guards are accounted by the integration job, as measured below.

```text
diff_tests_executed:
  TestAcquireProviderSemaphore_IndependentCities PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-3c81fb4cd7a9082c6489.log)
  TestAcquireProviderSemaphore_SerializesConcurrentOps PASS (integration-packages-75af79934639abaae69c.log, unit-abd97d2cb9b450225d57.log)
  TestAdoptionBarrier_SerializesCreateWithSessionIdentifierLock PASS (integration-packages-b72a67a2f9444af705e3.log, unit-fd986cf5bab8709b8d45.log)
  TestCapstoneInflightReplayAndNameConflict PASS (integration-packages-cb110414c557c0928e82.log, unit-23e7d9fc763496dd8095.log)
  TestCityRuntimeBeadReconcileTick_BootDoesNotBlockOnWispSweep PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-4d20b3d28497f844aa39.log)
  TestCityRuntimeReloadRestartsConfigWatcherWithNewPackTargets PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-88978a3e14c9f0ace1ab.log)
  TestCityRuntimeReloadRetainsTimedOutDispatcherForShutdownDrain PASS (integration-packages-cb110414c557c0928e82.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestCityRuntimeShutdownBlockedDispatchPersistsOutcomeBeforeGracefulStop PASS (integration-packages-75f7330b9b673df65e4f.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestCityRuntimeShutdownWaitsForTrackedAsyncDrainAckStopsBeforeStopSnapshot PASS (integration-packages-75af79934639abaae69c.log, unit-27b23e708b477fce4dad.log)
  TestCityRuntimeShutdownWaitsForTrackedAsyncStartsBeforeStopSnapshot PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestCmdHandoff_Regression744_NamedSessionReturnsWithoutBlocking PASS (integration-packages-75f7330b9b673df65e4f.log, unit-7b779dc61ead4a4b202b.log)
  TestControllerDiscoversAddedCronOrderWithoutRestart PASS (integration-packages-75f7330b9b673df65e4f.log)
  TestControllerStateBeadEventWatcherConsumesExternalFileEvent PASS (integration-packages-18745ddf7d62465654f5.log, unit-423c6a0da1986b90e9a7.log)
  TestControllerStateBeadEventWatcherReplaysEventsAfterCachePrime PASS (integration-packages-cb110414c557c0928e82.log, unit-27b23e708b477fce4dad.log)
  TestControllerStateBeadEventWatcherRetriesSetupErrors PASS (integration-packages-bc482d2ae768251ad47f.log, unit-637c74c578a2b17fc654.log)
  TestConvergence_EnqueueTimeout PASS (integration-packages-75af79934639abaae69c.log, unit-5a9df316125cd0aeff2e.log)
  TestCreatePoolSessionBeadWithGuardedAliasSerializesResolvedTmuxAlias PASS (integration-packages-509ef0a6cd81866833cc.log, unit-cd6930bb0d0da8646500.log)
  TestDoRigRestart_UsesFullCityGraphForStopOrdering PASS (integration-packages-821a75e4a503601af052.log, unit-64014bc0bb3833bc198c.log)
  TestDoStop_UsesDependencyAwareOrdering PASS (integration-packages-821a75e4a503601af052.log, unit-27b23e708b477fce4dad.log)
  TestEmitComputeFactForBeadHungSinkReturnsPromptly PASS (integration-packages-12697e2ea0d32c278115.log, unit-23e7d9fc763496dd8095.log)
  TestEnqueuePingsWakeSocket PASS (integration-packages-bc482d2ae768251ad47f.log, unit-baf91b347b5e19e9c902.log)
  TestEnsureBundledLockedRemoteImportsCachedValidatesWarmCacheWithoutWriteLock PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-2f2647bcbea0849ea83d.log)
  TestExecutePlannedStartsTraced_AsyncRequestsFollowUpAfterCommit PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-1ab526405ace21879f85.log)
  TestExecuteTargetWave_BoundedByPerTargetTimeout PASS (integration-packages-9326181a736eb30b71ca.log, unit-912ab643330b35bd0b6b.log)
  TestGcBeadsBdStartDoesNotReplaceLiveLockFileInode PASS (integration-packages-12697e2ea0d32c278115.log; also SKIP: TestGcBeadsBdStartDoesNotReplaceLiveLockFileInode in unit-3c81fb4cd7a9082c6489.log (PASS in another job))
  skip_reason: TestGcBeadsBdStartDoesNotReplaceLiveLockFileInode (unit-3c81fb4cd7a9082c6489.log): beads_provider_lifecycle_processgroup_unix_test.go:164: starts the real gc-beads-bd lifecycle script; run make test-cmd-gc-process for full coverage
  TestHandleReloadSocketCmdAsyncAccepted PASS (integration-packages-9326181a736eb30b71ca.log, unit-637c74c578a2b17fc654.log)
  TestHandleReloadSocketCmdAsyncIgnoresInvalidTimeout PASS (integration-packages-e4245ddf6a37030111bc.log, unit-1ab526405ace21879f85.log)
  TestHandleReloadSocketCmdBusyOnAcceptTimeout PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-fd986cf5bab8709b8d45.log)
  TestHandleReloadSocketCmdPropagatesSoft PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-423c6a0da1986b90e9a7.log)
  TestHandleReloadSocketCmdSyncTimeout PASS (integration-packages-821a75e4a503601af052.log, unit-d9e667428f972d067bd3.log)
  TestHandleReloadSocketCmdWaitsForAcceptedAfterHandoff PASS (integration-packages-074fc6c34a1fb2577127.log, unit-752a0bf25b15b465517a.log)
  TestHandleSupervisorConnStopRecordsSocketAttribution PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-88978a3e14c9f0ace1ab.log)
  TestHookRunReturnsWithinTimeoutWhenStdinNeverEOFs PASS (integration-packages-18745ddf7d62465654f5.log, unit-2bde55fab377f50b4739.log)
  TestInstallSupervisorSystemdWarmRefreshStopsWorkspaceServicesBeforeStart PASS (integration-packages-18745ddf7d62465654f5.log; also SKIP: TestInstallSupervisorSystemdWarmRefreshStopsWorkspaceServicesBeforeStart in unit-88978a3e14c9f0ace1ab.log (PASS in another job))
  skip_reason: TestInstallSupervisorSystemdWarmRefreshStopsWorkspaceServicesBeforeStart (unit-88978a3e14c9f0ace1ab.log): cmd_supervisor_processgroup_unix_test.go:69: skipping real process signal test in unit lane; set GC_FAST_UNIT=0 or GC_REAL_PROCESS_SIGNAL_TESTS=1
  TestInterruptSessionsBounded_BroadcastsAllTargets PASS (integration-packages-074fc6c34a1fb2577127.log, unit-f679cd2551fcc64525aa.log)
  TestInterruptTargetsBounded_BroadcastsAllTargetsConcurrently PASS (integration-packages-9326181a736eb30b71ca.log, unit-5f5a383363926044dfbf.log)
  TestInterruptTargetsBounded_PoolManagedStopDoesNotWedge PASS (integration-packages-e4245ddf6a37030111bc.log, unit-cd6930bb0d0da8646500.log)
  TestInterruptTargetsBounded_RespectsInterruptCap PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-baf91b347b5e19e9c902.log)
  TestManagedDoltTestParentDoneClosesOnPipeEOF PASS (integration-packages-9326181a736eb30b71ca.log, unit-493754ea2d5b4d8858c8.log)
  TestManagedDoltWatchdogParentPipeEOFHonorsDisarm PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestNativeDoltOpenEnvForScopeContextCancelsManagedRecovery PASS (integration-packages-568812e4d525bdd1f974.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestOrderDispatchCancelsConditionCheckOnContextCancel PASS (integration-packages-b72a67a2f9444af705e3.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestOrderDispatchConditionUsesScopedEnv PASS (integration-packages-cb110414c557c0928e82.log, unit-3c81fb4cd7a9082c6489.log)
  TestOrderDispatcherDrainWaitsForInFlightDispatch PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-2f2647bcbea0849ea83d.log)
  TestPokeSupervisorReturnsWithoutWaitingForReloadAck PASS (integration-packages-75f7330b9b673df65e4f.log, unit-493754ea2d5b4d8858c8.log)
  TestQueueDrainAckAsyncStopDedupScopedToTracker PASS (integration-packages-12697e2ea0d32c278115.log, unit-2bde55fab377f50b4739.log)
  TestQueueDrainAckAsyncStopRecoversStopPanic PASS (integration-packages-9326181a736eb30b71ca.log, unit-4d20b3d28497f844aa39.log)
  TestQueueDrainAckAsyncStopTracksShutdownWait PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-23e7d9fc763496dd8095.log)
  TestReadManagedDoltTestWatchdogPIDTimeoutUnblocksReaderAfterClose PASS (integration-packages-9326181a736eb30b71ca.log, unit-5a9df316125cd0aeff2e.log)
  TestReconcileSessionBeads_DrainAckMarksStopPendingAndStopsAsync PASS (integration-packages-830685c60d0c2dd88567.log, unit-cd6930bb0d0da8646500.log)
  TestReconcileSessionBeads_DrainAckStopFailurePreservesMetadata PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-1ab526405ace21879f85.log)
  TestReconcileSessionBeads_StartsIndependentWaveInParallelBeforeDependentWave PASS (integration-packages-509ef0a6cd81866833cc.log, unit-64014bc0bb3833bc198c.log)
  TestRegistryBrowserLoginReturnsTokenEndToEnd PASS (integration-packages-75f7330b9b673df65e4f.log, unit-10cc7795c0ec199a5530.log)
  TestReloadControllerConfigUsesControllerReloadCommand PASS (integration-packages-568812e4d525bdd1f974.log, unit-64014bc0bb3833bc198c.log)
  TestRequestSupervisorShutdownRecordsBreadcrumbAndEvent PASS (integration-packages-75af79934639abaae69c.log, unit-263adabefbd9bcdb5787.log)
  TestRequestSupervisorShutdownWithoutRecorderStillLogsAndCancels PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-7b779dc61ead4a4b202b.log)
  TestRunDispatchGuardedRecoversPanic PASS (integration-packages-cb110414c557c0928e82.log, unit-f93a0ca96ccc61d0cae9.log)
  TestRunProviderOpKillsProcessGroupOnTimeout PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-752a0bf25b15b465517a.log)
  TestRunProviderOpWithEnvContextParentCancellationKillsProcessGroup PASS (integration-packages-e5330b8c981927473156.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestRunProviderProbeKillsProcessGroupOnTimeout PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-abd97d2cb9b450225d57.log)
  TestRunSupervisorEmitsSdNotifyLifecycle PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-088cc38d26d094729229.log)
  TestRunSupervisorEmitsStartedEventWithRestartCause PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestRunSupervisorNoNotifySocketIsSilentNoop PASS (integration-packages-e5330b8c981927473156.log, unit-cd6930bb0d0da8646500.log)
  TestRunSupervisorSIGTERMPreservesSessionsEndToEnd PASS (integration-packages-821a75e4a503601af052.log, unit-912ab643330b35bd0b6b.log)
  TestSelectOrCreatePoolSessionBead_SerializesAliasCheckAndCreate PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-912ab643330b35bd0b6b.log)
  TestSendReloadControlRequestInvalidConfig PASS (integration-packages-251f1cf8cede4438b2d5.log; also SKIP: TestSendReloadControlRequestInvalidConfig in unit-2f2647bcbea0849ea83d.log (PASS in another job))
  skip_reason: TestSendReloadControlRequestInvalidConfig (unit-2f2647bcbea0849ea83d.log): cmd_reload_test.go:719: starts real Dolt lifecycle; set GC_FAST_UNIT=0 or run make test-cmd-gc-process for full process coverage
  TestSendReloadControlRequestNoChange PASS (integration-packages-c2ab4e7d4735e1bd66a7.log; also SKIP: TestSendReloadControlRequestNoChange in unit-5f5a383363926044dfbf.log (PASS in another job))
  skip_reason: TestSendReloadControlRequestNoChange (unit-5f5a383363926044dfbf.log): cmd_reload_test.go:516: starts real Dolt lifecycle; set GC_FAST_UNIT=0 or run make test-cmd-gc-process for full process coverage
  TestStartNudgeWakeListenerSignalsOnConnect PASS (integration-packages-830685c60d0c2dd88567.log, unit-10cc7795c0ec199a5530.log)
  TestStopSessionsBounded_StopsDependentsBeforeDependencies PASS (integration-packages-e4245ddf6a37030111bc.log, unit-cd6930bb0d0da8646500.log)
  TestStopSessionsBounded_UsesLegacyAgentLabelTemplateForOrdering PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-10cc7795c0ec199a5530.log)
  TestStopSessionsBounded_UsesSessionBeadTemplateForCustomSessionNames PASS (integration-packages-821a75e4a503601af052.log, unit-5a9df316125cd0aeff2e.log)
  TestStopTargetsBounded_AllUnresolvedFallsBackToSerial PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-1ab526405ace21879f85.log)
  TestStopTargetsBounded_FallsBackToSerialWhenTemplateUnresolved PASS (integration-packages-18745ddf7d62465654f5.log, unit-423c6a0da1986b90e9a7.log)
  TestSupervisorCreatesControllerSocketForManagedCity PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-263adabefbd9bcdb5787.log)
  TestSupervisorSignalLoopHardExitsAfterSocketShutdownThenDestructiveSignal PASS (integration-packages-75f7330b9b673df65e4f.log, unit-cd6930bb0d0da8646500.log)
  TestSupervisorSignalLoopHardExitsOnDestructiveAfterPreserveEscalation PASS (integration-packages-cb110414c557c0928e82.log, unit-5a9df316125cd0aeff2e.log)
  TestSupervisorSignalLoopHardExitsOnSecondDestructiveSignal PASS (integration-packages-568812e4d525bdd1f974.log, unit-088cc38d26d094729229.log)
  TestSupervisorSignalLoopKeepsLateDestructiveEscalationUntilShutdownDone PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-baf91b347b5e19e9c902.log)
  TestSupervisorSignalLoopRecordsSignalAttribution PASS (integration-packages-074fc6c34a1fb2577127.log, unit-2f2647bcbea0849ea83d.log)
  TestSupervisorSignalLoopSIGHUPDoesNotCountTowardHardExit PASS (integration-packages-bc482d2ae768251ad47f.log, unit-10cc7795c0ec199a5530.log)
  TestTraceCloseDoesNotDependOnMutableFlushChannelField PASS (integration-packages-75af79934639abaae69c.log, unit-23e7d9fc763496dd8095.log)
  TestTraceControllerSocketInvalidRequestDoesNotPoke PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-4d20b3d28497f844aa39.log)
  TestUnregisterCityFromSupervisorWithForceSendsForceStop PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-27b23e708b477fce4dad.log)
  TestWaitForControllerRestartHandoffContextCancel PASS (integration-packages-b72a67a2f9444af705e3.log, unit-64014bc0bb3833bc198c.log)
  TestWaitForManagedDoltDataDirLockFreeRecoversOnRelease PASS (integration-packages-509ef0a6cd81866833cc.log, unit-88978a3e14c9f0ace1ab.log)
GATE_TEST_EVIDENCE_RESULT ok: 85 diff-owned tests verified by name

```

## Skips and shared helpers

315 non-owned farm sites and47 native-floor sites are UNCHANGED, with complete printed reasons. Four owned unit-lane SKIP sites are retained as configuration context; they have real integration PASS evidence. Native floor has74 nested skip records (16 top-level).
Import closures were computed under default,integration and acceptance tags: only the cmd/gc test binary reaches the changed test helpers. Relevant skips were measured at the pinned base; other packages have untouched platform/tool/provider/fixture guards outside that reach.
Shared hunks named by the ownership tool: bd_env_managed_recovery_unix_test.go (time import deletion); beads_provider_lifecycle_test.go (cancel-channel helper); cmd_supervisor_processgroup_unix_test.go (sentinel cleanup helper); cmd_trace_test.go (two reply helpers); dolt_start_managed_pipe_unix_test.go and legacy_pack_preflight_test.go (time import deletions); order_dispatch_test.go (environment helper). All are confined to cmd/gc. Each affected-package skip retains its base reason; none of those helper edits changed a skip guard.

Base comparisons, all test invocations exit 0: integration 73 pre-existing; simulation 4 pre-existing; unit 191 pre-existing plus 4 exact integration PASS accounts; native-floor 36 nested skips pre-existing. The original base-only unit comparison refused the four owned guards until supplied the other job via its documented --passed-in argument. No test was rerun into PASS.

```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a07)
COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

```text
COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

```text
COMPARE-NOTE 4 diff-owned SKIP(s) read as passed elsewhere, not as pre-existing: each is the lane's own guard (the words "starts real Dolt lifecycle; set GC_FAST_UNIT=0 or run make test-cmd-gc-process for full p…"; "starts the real gc-beads-bd lifecycle script; run make test-cmd-gc-process for full cover…"; "skipping real process signal test in unit lane; set GC_FAST_UNIT=0 or GC_REAL_PROCESS_SIG…", which a test the diff does not own SKIPs with in the base run) and its exact name printed --- PASS in another job of the same gate run: TestSendReloadControlRequestInvalidConfig (--- PASS in /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/owned-integration-proof/integration-packages-251f1cf8cede4438b2d5.log), TestGcBeadsBdStartDoesNotReplaceLiveLockFileInode (--- PASS in /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/owned-integration-proof/integration-packages-12697e2ea0d32c278115.log), TestSendReloadControlRequestNoChange (--- PASS in /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/owned-integration-proof/integration-packages-c2ab4e7d4735e1bd66a7.log), TestInstallSupervisorSystemdWarmRefreshStopsWorkspaceServicesBeforeStart (--- PASS in /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/owned-integration-proof/integration-packages-18745ddf7d62465654f5.log).  This is not a waiver: copy this line and the PASS line into the gate record.  A test name carries no package, and a PASS in another job shows that the test ran and passed where its environment exists, not how it behaves under this lane's own mode
COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=191 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=4 no-reason=0 not-judged=0  => ALL PRE-EXISTING OR PASSED ELSEWHERE
```

```text
COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

The exact four PASS lines from that same canonical integration job:

```text
--- PASS: TestSendReloadControlRequestInvalidConfig (0.18s)  # /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/owned-integration-proof/integration-packages-251f1cf8cede4438b2d5.log
--- PASS: TestGcBeadsBdStartDoesNotReplaceLiveLockFileInode (4.15s)  # /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/owned-integration-proof/integration-packages-12697e2ea0d32c278115.log
--- PASS: TestSendReloadControlRequestNoChange (0.16s)  # /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/owned-integration-proof/integration-packages-c2ab4e7d4735e1bd66a7.log
--- PASS: TestInstallSupervisorSystemdWarmRefreshStopsWorkspaceServicesBeforeStart (0.03s)  # /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/owned-integration-proof/integration-packages-18745ddf7d62465654f5.log
```

Supplemental setup record: the first base-skip launcher stopped on an own Python path typo before any test or worktree. It was corrected; the failed launcher and its output remain in base-skip-setup-failure.log. Canonical execution was neither changed nor repeated.

## Fast lane

Separate fresh view per lane; pinned gate-base.sh exports the recorded base. Format pinned 2.14.0, policy/nogo+shell guards+active hooks, generated-file drift (make bazel-sync;git diff --exit-code), complexity zero growth all exit 0. No fast lane wrote the canonical scratch.
Complexity form(ii): base and merge raw checks both exit 2 with identical diagnostics SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90. Pinned complexity-diff exits 0 and prints no threshold changes; baseline unchanged. This satisfies zero growth without attributing a failure.

format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.78 run_max_load=15.13 run_mean_load=13.00 run_readings=8 wait_first_load=12.78 wait_max_load=12.78 wait_mean_load=12.78 wait_readings=1 read_errors=0
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.17 run_max_load=15.82 run_mean_load=15.48 run_readings=2 wait_first_load=14.17 wait_max_load=14.17 wait_mean_load=14.17 wait_readings=1 read_errors=0
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.36 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.13 wait_max_load=15.13 wait_mean_load=14.75 wait_readings=2 read_errors=0
complexity: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.23 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.23 wait_max_load=14.23 wait_mean_load=14.23 wait_readings=1 read_errors=0

known_red_precheck: proceed,nothing-known-red; routed-row guard green; tracker ga-1ptv4jey stale,not a hold.

## Required CI accounts

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.e3tx57e5 70e9d041ee2bba32ba45bc6bba958c96b829d21a 479755626a8e89b83aa01aab15079cecd7d56f28 fork
ci_required_workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs; aggregator needs are not separate accounts.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | env EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/ci-required/runner-policy.log |
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.e3tx57e5 70e9d041ee2bba32ba45bc6bba958c96b829d21a 479755626a8e89b83aa01aab15079cecd7d56f28 fork; exit 0; /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | Four own run steps, each exit 0, at merged source with own working directory/env: /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/ci-required/windows-lane-steps.json; log /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/ci-required/windows-lane.log |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runs-on resolves blacksmith-4vcpu-windows-2025; own allowlists,selectors and herdr test-binary closures under default+integration have no changed input; /var/tmp/gc-gate-ga-3mrngac1-zkpsxhc6/ci-required/windows-native-reach.json |

Windows runner resolves to blacksmith-4vcpu-windows-2025. Native job reach: none; credential helper reach: none. Actual closures,allowlists,selectors,tag sets and commands retained in ci-required/windows-native-reach.json.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
PASS authorizes PR opening. Merge requires CI / required green on the current PR head and the deferred native Windows job successful; MPR alone has merge authority.

## Retained evidence

Full phase BEPs,digest-retained raw job logs,latency probe,floor environment/results,split-strict workflow verdict and execution.json remain under the canonical run. The packet retains source/review beads,complete diff,AC proofs,all skip site checks,base comparisons,both comparison modes,actual integration PASS lines,complexity output,CI workflow accounts and job logs. None of these per-job logs is deleted.

CI job load telemetry:

runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.98 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.98 wait_max_load=12.98 wait_mean_load=12.98 wait_readings=1 read_errors=0
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.45 run_max_load=23.72 run_mean_load=18.13 run_readings=7 wait_first_load=12.45 wait_max_load=12.45 wait_mean_load=12.45 wait_readings=1 read_errors=0

Windows-lane own commands (all exit 0, with their declared working directories and environment):

```sh
GOOS=windows go build ./...
```

```sh
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

```sh
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
```

```sh
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```


Criterion 6 command (run in the scratch merge):

```sh
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-step-run.py --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-3mrngac1 -- bazel build --config=remote-exec --noremote_local_fallback //...
```

Recorded phase flags:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3mrngac1.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3mrngac1.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3mrngac1.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3mrngac1.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3mrngac1.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

Pinned dependency environment (wrapper output):

```text
isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.e3tx57e5/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-3mrngac1.c3/evidence
