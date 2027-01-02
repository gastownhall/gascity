# Managed Dolt recovery release gate

**Verdict:** **PASS**

This PASS authorizes opening the replacement PR. Native Mac evidence, the two deferred Windows jobs and all required PR checks remain necessary before deploy clearance and merge.

| Criterion | Result | Evidence |
|---|---|---|
| 1. Review | PASS | Full-range content review and same-tree identity confirmation both closed with actual pass verdicts; source/tree/sole parent and identical patch independently verified. |
| 2. Acceptance | PASS | Linux provider-health and recovery regressions execute by name; native Mac acceptance is carried explicitly to the PR stage below. Publication follows the superseding replacement-PR authority. |
| 3. Tests | PASS | Fresh full canonical five-phase Bazel chain rc0; all 55 diff-owned tests PASS by name; strict raw-SKIP audit complete; split-strict 30 shards PASS; complete native floor and measured latency leg; six CI leaves accounted below. |
| 4. Findings | PASS | No unresolved high-severity findings. The nonblocking cadence requirement is included in the PR review notes. Local deployment/config coordination belongs to its separate delivery. |
| 5. Clean tree | PASS | Pinned source and merged scratch have no tracked or untracked changes; the sole publication addition is this gate record. |
| 6. Merge/build | PASS | Clean merge onto the pinned base; fresh Bazel build/nogo/vet rc0, 1543 targets. No rebase or source edit. |
| 7. Theme | PASS | One managed Dolt recovery theme, including its provider retry/config/tests/docs. The required ancestry guard must pass again immediately before publication. |

## Source and evidence

```text
deploy_source: 3b4726c52857ee167cf5e4065d56d7d3e6430a3d
gate_base: b2939fa6fd32b951f69ae25b9d442f4b1ccee918
gate_head: 78071c498a4232ea64550ae5f1ac549d0356a854
gate_tree: a5e9427d53b23a3b9f0e612b28b76f65d5e76673
merge_state: clean (origin/main@b2939fa6fd32b951f69ae25b9d442f4b1ccee918)
gate_base_kind: current-tip
merge_validation: this clean merged tree was gated; merge authority must validate any later merge result and pin the exact cleared PR head
content_review: passed on 26113eb61849deb2573ee231310b6a15916f767b
identity_confirmation: passed; sole parent 855bfe3943f192a978ced80163142fbc3f5c0012; identical source tree 16dd6fb13a233b1974e86965bed6843f32212d41
authority: superseding replacement-PR decision; old branches remain untouched; co-authorship preserved
evidence_manifest: original receipts and exact paths retained in the private release evidence packet
test_log_dir: evidence/remote/logs (retained private release packet)
test_cmd: gate-criterion3.sh canonical make check/unit, acceptance, integration-packages, integration-full, integration-latency chain; exact argv and BEPs retained in execution.json and phase logs
test_cmd_scope: full-suite
test_counts: {"PASS": 176619, "FAIL": 0, "SKIP": 637}
test_exec_mode: remote-exec
test_exec_bep: {"unit": {"results": 454, "remote_executed": 454, "cached_remotely": 0, "cached_locally": 0, "other_strategy": 0, "retried": 0, "window_ok": true}, "acceptance": {"results": 26, "remote_executed": 26, "cached_remotely": 0, "cached_locally": 0, "other_strategy": 0, "retried": 0, "window_ok": true}, "integration-packages": {"results": 96, "remote_executed": 96, "cached_remotely": 0, "cached_locally": 0, "other_strategy": 0, "retried": 0, "window_ok": true}, "integration-full": {"results": 17, "remote_executed": 17, "cached_remotely": 0, "cached_locally": 0, "other_strategy": 0, "retried": 0, "window_ok": true}, "integration-latency": {"results": 1, "remote_executed": 1, "cached_remotely": 0, "cached_locally": 0, "other_strategy": 0, "retried": 0, "window_ok": true}}
rbe_state: {"rc_marker_present": true, "kill_switch_absent": true, "cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: none
admission: {"class": "remote", "floor_gib": 40.0, "free_gib": 78.82106399536133, "waited_seconds": 0.001, "cap": 2}
farm_test_seconds: 16785.802
heavy_mode: none
skip_inventory: 637 top-level SKIPs; 695 raw events including subtests; {"owned": 8, "baseline-matched": 309, "unchanged-unreached": 378}; event-by-event reasons/sites/base comparisons retained in proof/skip-audit/audit-result.json
owned_topup: []
floor_topup: 14 steps complete rc0; remote slot released; load {"threshold": 15, "waited_seconds": 600, "wait_timed_out": 1, "run_start_load": 101.85, "run_max_load": 105.9, "run_mean_load": 88.42, "run_readings": 16, "wait_first_load": 92.66, "wait_max_load": 103.6, "wait_mean_load": 99.29, "wait_readings": 21, "read_errors": 0}
latency_leg: measured; clear-probe own lane PASS, no latency tests counted from main integration leg
split_strict: required; 30 shards PASS; exact targets and verdicts in execution.json
policy_lane: make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix'; fresh-tree-run.sh + gate-base.sh + isolation wrapper; rc0; policy-run-2-final.output
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback' then git diff --exit-code; fresh separate view pinned to gate base; rc0; drift-run-final.output
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; fresh separate view; rc0; format-run-final.output
make_check_guards: release-dist-ignore, routed-test-rows, split-topology-rows, residency-boundary self-test and ratchet PASS; original unit.make.log retained
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
failure_attribution: none
waiver_ref: none
```

## Acceptance and skip evidence

- The real private frozen-listener/provider-health test and separate-process health check retain the same instance and truthful failure/deferral. The bounded bd retry, inconclusive first probe, replacement identity, healthy reset, journal/history faults, lock waits, zero-window compatibility and dead/refusing controls all execute in the canonical chain.
- The measured resource census honestly registers the added tests. Policy ceilings, complexity baseline, module pins and CI workflows have no net changes. Added test load is declared; no failure was attributed away.
- All 687 unowned raw skip sites are unique and unchanged (`line_in_hunk=no`), with original reason and guard source retained. The 378 events outside changed test-helper reach are recorded individually. The other 309 are matched to the pinned BASE and actual HEAD with the official comparator, including the original native-floor command for its distinct opt-in reason.
- Eleven `SHARED-HUNKS` test-helper files live in the unimportable `cmd/gc` main package; no `HELPER-HUNKS` exist. Each entry is retained in owned-explain.txt and the per-event reach proof. Eight owned skip events have exact-name actual PASS in another canonical lane; no skip was promoted to a pass by explanation.
- Supporting receipts from the historical failed gate are not used as this gate's verdict. Fresh C6, format, policy and drift results belong to this merge head; the old failure remains historical FAIL.

```text
diff_tests_executed:
  TestAcquireManagedDoltLifecycleLockContext PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-2f2647bcbea0849ea83d.log)
  TestBdRetryAfterDeferredManagedDoltRecovery PASS (integration-packages-568812e4d525bdd1f974.log; also SKIP: TestBdRetryAfterDeferredManagedDoltRecovery in unit-1cc8c8ab55e59a9e03a9.log (PASS in another job))
  skip_reason: TestBdRetryAfterDeferredManagedDoltRecovery (unit-1cc8c8ab55e59a9e03a9.log): dolt_recover_slow_probe_test.go:552: runs the gc-beads-bd recover operation against a listening dolt stand-in; set GC_FAST_UNIT=0 or run make test-cmd-gc-process for full process coverage
  TestBeadsHealthProcessesKeepFrozenManagedDolt PASS (integration-packages-251f1cf8cede4438b2d5.log; also SKIP: TestBeadsHealthProcessesKeepFrozenManagedDolt in unit-752a0bf25b15b465517a.log (PASS in another job))
  skip_reason: TestBeadsHealthProcessesKeepFrozenManagedDolt (unit-752a0bf25b15b465517a.log): dolt_recover_slow_probe_test.go:421: starts a real managed dolt server and waits out SQL timeouts; set GC_FAST_UNIT=0 or run make test-cmd-gc-process for full process coverage
  TestGcBeadsBdRecoverHelperDeferralPreservesStderrWithoutShellFallback PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-752a0bf25b15b465517a.log)
  TestHealthBeadsProviderAllowsRecoverAfterCooldown PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-f93a0ca96ccc61d0cae9.log)
  TestHealthBeadsProviderBacksOffSecondRecoverWithinCooldown PASS (integration-packages-18745ddf7d62465654f5.log, unit-fd5e3580c03ca31d577c.log)
  TestHealthBeadsProviderCooldownHelperProcess PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-3d6d3036a2f5902472b5.log)
  TestHealthBeadsProviderCooldownHoldsAConcurrentReservationAheadOfNow PASS (integration-packages-509ef0a6cd81866833cc.log, unit-423c6a0da1986b90e9a7.log)
  TestHealthBeadsProviderCooldownResetsAReservationAheadOfNow PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-637c74c578a2b17fc654.log)
  TestHealthBeadsProviderCooldownSpansProcesses PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-27b23e708b477fce4dad.log)
  TestHealthBeadsProviderHistoryFaultFallsBackToProcessCooldown PASS (integration-packages-568812e4d525bdd1f974.log, unit-d9e667428f972d067bd3.log)
  TestHealthBeadsProviderInsideCooldownSkipsTheLifecycleLock PASS (integration-packages-75f7330b9b673df65e4f.log, unit-fd986cf5bab8709b8d45.log)
  TestHealthBeadsProviderLifecycleLockWaitHonorsContext PASS (integration-packages-cb110414c557c0928e82.log, unit-752a0bf25b15b465517a.log)
  TestHealthBeadsProviderRecoverTagsTheCaller PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-baf91b347b5e19e9c902.log)
  TestHealthBeadsProviderReportsABusyLifecycleLockAsInFlight PASS (integration-packages-bc482d2ae768251ad47f.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestHealthBeadsProviderReturnsDataReadFailureWithoutRecover PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-2ef13e1b6898c5544764.log)
  TestHealthBeadsProviderSkipsRecoverWhenBreakerOpen PASS (integration-packages-bc482d2ae768251ad47f.log, unit-88978a3e14c9f0ace1ab.log)
  TestHealthBeadsProviderSuccessClearsUnresponsiveStreak PASS (integration-packages-b72a67a2f9444af705e3.log, unit-7b779dc61ead4a4b202b.log)
  TestManagedDoltLiveListenerIdentity PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-2ef13e1b6898c5544764.log)
  TestManagedDoltRecoveryState_HealthyResetBoundsLockWaitAndKeepsStreak PASS (integration-packages-18745ddf7d62465654f5.log, unit-baf91b347b5e19e9c902.log)
  TestManagedDoltRecoveryState_HealthyResetReportsWriteFailure PASS (integration-packages-830685c60d0c2dd88567.log, unit-263adabefbd9bcdb5787.log)
  TestManagedDoltRecoveryState_InaccessibleHistoryReturnsErrorWithoutStopping PASS (integration-packages-074fc6c34a1fb2577127.log, unit-23e7d9fc763496dd8095.log)
  TestManagedDoltRecoveryState_InvalidHistoryNeverAuthorizesRestart PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-f679cd2551fcc64525aa.log)
  TestManagedDoltRecoveryState_ResolvesUnresponsiveWindowFromCityConfig PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-f93a0ca96ccc61d0cae9.log)
  TestRecoverManagedBDCommandTagsTheCaller PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-2f2647bcbea0849ea83d.log)
  TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown PASS (integration-packages-75af79934639abaae69c.log; also SKIP: TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown in unit-637c74c578a2b17fc654.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown (unit-637c74c578a2b17fc654.log): dolt_recover_slow_probe_test.go:150: runs recovery against a listening dolt stand-in; set GC_FAST_UNIT=0 or run make test-cmd-gc-process for full process coverage
  TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess PASS (integration-packages-509ef0a6cd81866833cc.log; also SKIP: TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess in unit-fd986cf5bab8709b8d45.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess (unit-fd986cf5bab8709b8d45.log): dolt_recover_slow_probe_test.go:311: starts a listening dolt stand-in and waits out SQL timeouts; set GC_FAST_UNIT=0 or run make test-cmd-gc-process for full process coverage
  TestRecoverManagedDoltKeepsReplacementWhoseFirstHealthCheckIsInconclusive PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-1ab526405ace21879f85.log)
  TestRecoverManagedDoltProcess_LockWaitKeepClearsStreakAfterHolderReleases PASS (integration-packages-e5330b8c981927473156.log; also SKIP: TestRecoverManagedDoltProcess_LockWaitKeepClearsStreakAfterHolderReleases in unit-fd5e3580c03ca31d577c.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltProcess_LockWaitKeepClearsStreakAfterHolderReleases (unit-fd5e3580c03ca31d577c.log): dolt_recover_unresponsive_reset_test.go:486: spawns a lock-holding TCP listener process to emulate a concurrent managed dolt lifecycle; run make test-cmd-gc-process for full coverage
  TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-88978a3e14c9f0ace1ab.log; also SKIP: TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=false in unit-88978a3e14c9f0ace1ab.log; TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=true in unit-88978a3e14c9f0ace1ab.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=false (unit-88978a3e14c9f0ace1ab.log): dolt_recover_unresponsive_reset_test.go:408: spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for full coverage
  skip_reason: TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=true (unit-88978a3e14c9f0ace1ab.log): dolt_recover_unresponsive_reset_test.go:408: spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for full coverage
  TestRecoverManagedDoltStillCleansUpReplacementThatIsNotRetainable PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-d9e667428f972d067bd3.log)
  TestRecoverManagedDoltStillRecoversOwnedServerThatRefusesConnections PASS (integration-packages-514989cc035c0e9a8ff5.log; also SKIP: TestRecoverManagedDoltStillRecoversOwnedServerThatRefusesConnections in unit-423c6a0da1986b90e9a7.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltStillRecoversOwnedServerThatRefusesConnections (unit-423c6a0da1986b90e9a7.log): dolt_recover_slow_probe_test.go:194: runs recovery against a dolt stand-in that is not listening; set GC_FAST_UNIT=0 or run make test-cmd-gc-process for full process coverage
  TestRecoverManagedDolt_DefersLiveListenerBelowWindowAndPersistsIdentity PASS (integration-packages-12697e2ea0d32c278115.log, unit-912ab643330b35bd0b6b.log)
  TestRecoverManagedDolt_DefersStopOfLiveListeningServerOnSingleProbeTimeout PASS (integration-packages-e4245ddf6a37030111bc.log, unit-493754ea2d5b4d8858c8.log)
  TestRecoverManagedDolt_FailureDuringHealthyResetCannotReuseClearedStreak PASS (integration-packages-bc482d2ae768251ad47f.log, unit-5f5a383363926044dfbf.log)
  TestRecoverManagedDolt_HealthCheckErrorOnLiveListenerDefers PASS (integration-packages-9326181a736eb30b71ca.log, unit-088cc38d26d094729229.log)
  TestRecoverManagedDolt_HealthyCheckWithoutStreakJournalsNothing PASS (integration-packages-75af79934639abaae69c.log, unit-3c81fb4cd7a9082c6489.log)
  TestRecoverManagedDolt_HealthyResetWaitsForInFlightFailureWrite PASS (integration-packages-cb110414c557c0928e82.log, unit-3c81fb4cd7a9082c6489.log)
  TestRecoverManagedDolt_JournalFailureIsExposedWithoutHidingTheOutcome PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestRecoverManagedDolt_JournalRecordsConfigDiagnostic PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-5f5a383363926044dfbf.log)
  TestRecoverManagedDolt_JournalRecordsEachDeferralWithCaller PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-d9e667428f972d067bd3.log)
  TestRecoverManagedDolt_JournalRecordsHealthyReset PASS (integration-packages-074fc6c34a1fb2577127.log, unit-abd97d2cb9b450225d57.log)
  TestRecoverManagedDolt_JournalRecordsImmediateStops PASS (integration-packages-821a75e4a503601af052.log, unit-752a0bf25b15b465517a.log)
  TestRecoverManagedDolt_JournalRecordsStopAfterWindowWithDefaultCaller PASS (integration-packages-e4245ddf6a37030111bc.log, unit-fd986cf5bab8709b8d45.log)
  TestRecoverManagedDolt_MeasuredHealthyReturnsClearStreakAndKeepCooldown PASS (integration-packages-75f7330b9b673df65e4f.log, unit-abd97d2cb9b450225d57.log)
  TestRecoverManagedDolt_ProviderOwnedScopeRefusedBeforeUnresponsiveGate PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-4d20b3d28497f844aa39.log)
  TestRecoverManagedDolt_ReplacedBeforeStopRestartsTheStreak PASS (integration-packages-821a75e4a503601af052.log, unit-10cc7795c0ec199a5530.log)
  TestRecoverManagedDolt_ReplacementInstanceDoesNotInheritStreak PASS (integration-packages-e4245ddf6a37030111bc.log, unit-5a9df316125cd0aeff2e.log)
  TestRecoverManagedDolt_StreakReachingWindowIsConsumedByOneRecovery PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-cd6930bb0d0da8646500.log)
  TestRecoverManagedDolt_UnresponsiveWindowPreservesExistingRecoveryPaths PASS (integration-packages-75af79934639abaae69c.log, unit-2bde55fab377f50b4739.log)
  TestReserveManagedDoltProviderRecoverAttemptLocked PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-1ab526405ace21879f85.log)
  TestDaemonDoltUnresponsiveRestartAfterParsesFromTOML PASS (unit-4bbf1267e0c4ccc54042.log)
  TestDaemonDoltUnresponsiveRestartAfterRejectsNegative PASS (unit-4bbf1267e0c4ccc54042.log)
  TestDaemonDoltUnresponsiveRestartAfterResolves PASS (unit-4bbf1267e0c4ccc54042.log)
  TestDaemonDoltUnresponsiveRestartAfterWarnsOnMalformed PASS (unit-4bbf1267e0c4ccc54042.log)
GATE_TEST_EVIDENCE_RESULT ok: 55 diff-owned tests verified by name
```

## Required CI accounting

```text
ci_required_closure: python3 ci_required_triggers.py <merged tree> b2939fa6fd32b951f69ae25b9d442f4b1ccee918 3b4726c52857ee167cf5e4065d56d7d3e6430a3d origin; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status
ci_required_accounting:
  runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temporary file> python3 .github/workflows/scripts/runner_policy.py; rc0; proof/ci-required/runner-policy.log
  changes | LOCAL-PASS | ci_required_triggers.py over the pinned merged workflow; proof/ci-required/closure.txt
  credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | native Windows runner; credential reach and Windows default/integration vet rc0; proof/ci-required/credential-windows-reach.stdout and windows-vet-run
  pack-gate | LOCAL-PASS | literal workflow run steps and environment in proof/ci-required/pack-gate.sh; rc0; pack-gate-run
  windows-lane | LOCAL-PASS | literal four workflow compile steps, including tools/nogo working directory, in proof/ci-required/windows-lane.sh; rc0; windows-lane-run
  windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | separate native Windows package/test closure in proof/ci-required/windows-native-reach.json; Windows default/integration vet rc0; windows-vet-run
skip_compare_note: COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base <worker-account>, head <worker-account>)
skip_compare_note: HEAD bridge: COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base <worker-account>, head <worker-account>)
skip_compare_note: retained_log_resolution: {"original": "<suite-evidence>/remote/floor-logs/floor-0.log", "retained": "<suite-evidence>/remote/logs/floor-0.log", "sha256": "fde0b6f6680cac4a483a8a18aebbc4211dd97b8870cd2c9f9947dcc49406a8ef", "basis": "gate-floor-topup.py retains logs/ copies; run-finish.py drops floor-logs/"}
skip_compare_note: integration-pair: COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base <worker-account>, head <worker-account>)
windows_reach: credential-provider-windows -> internal/testenv/testdata/gc_env_read_baseline.golden
windows_reach: windows-lane-test -> examples/bd/assets/scripts/gc-beads-bd.sh, internal/config/config.go, internal/config/config_test.go, internal/config/validate_durations.go, internal/testenv/testdata/gc_env_read_baseline.golden
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
```

Local CI job commands ran serially with their literal workflow environment, isolated fresh views and normal admission. The pack network precondition probe passed. Both native Windows leaves retain their deferred status after Windows default/integration vet succeeds; cross-compilation does not prove native test execution.

Load waits are bounded soft waits, not claims of an unloaded host. The native floor timed out its 600-second wait. The auxiliary proofs and CI jobs used their original 1800-second wait; their actual telemetry is retained below.

```text
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=48.98 run_max_load=58.14 run_mean_load=54.92 run_readings=17 wait_first_load=133.05 wait_max_load=133.05 wait_mean_load=81.64 wait_readings=61 read_errors=0
pack-gate: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=92.24 run_max_load=98.10 run_mean_load=93.85 run_readings=10 wait_first_load=46.84 wait_max_load=108.52 wait_mean_load=55.75 wait_readings=61 read_errors=0
windows-vet: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=61.35 run_max_load=69.44 run_mean_load=66.64 run_readings=3 wait_first_load=77.40 wait_max_load=77.40 wait_mean_load=51.64 wait_readings=61 read_errors=0
unit-pair/base: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=125.93 run_max_load=137.69 run_mean_load=133.60 run_readings=8 wait_first_load=100.32 wait_max_load=128.61 wait_mean_load=91.25 wait_readings=61 read_errors=0
unit-pair/head: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=54.79 run_max_load=57.50 run_mean_load=55.56 run_readings=9 wait_first_load=129.51 wait_max_load=129.51 wait_mean_load=77.16 wait_readings=61 read_errors=0
integration-pair/base: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=62.80 run_max_load=64.91 run_mean_load=63.70 run_readings=3 wait_first_load=77.04 wait_max_load=136.84 wait_mean_load=103.39 wait_readings=61 read_errors=0
integration-pair/head: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1805 wait_timed_out=1 run_start_load=70.15 run_max_load=78.07 run_mean_load=74.80 run_readings=4 wait_first_load=61.05 wait_max_load=72.20 wait_mean_load=54.18 wait_readings=61 read_errors=0
native-base/base: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1803 wait_timed_out=1 run_start_load=39.14 run_max_load=38.49 run_mean_load=36.49 run_readings=5 wait_first_load=56.24 wait_max_load=103.99 wait_mean_load=65.38 wait_readings=61 read_errors=0
```

## Still required before clearance

The origin PR must carry `needs-mac`. At its final published head, native macOS must actually RUN and PASS `TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown` plus `this_platform's_inspection` and `lsof_times_out_on_a_host_without_kernel_socket_tables`. Linux injection, skipped tests, a Darwin compile and a run of another head do not satisfy this condition. Record the genuine run/job/head and by-name results in the deploy bead before clearance; do not change this commit after collecting them.

`CI / required`, both deferred Windows leaves and the normal required checks must pass for this head before merge. This PR replaces #8670 and closes #8669. Closing the old PR and contributor replies belong to the authorized maintainer after the replacement exists.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-3mxey8jo.c3-snapshot/evidence
