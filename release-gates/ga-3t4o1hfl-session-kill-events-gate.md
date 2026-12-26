# Release gate: session stop events (ga-3t4o1hfl)

**Verdict:** **PASS**

Evaluated 2026-12-22T16:10:11.347699+00:00. PASS authorizes publication; merge requires green required CI on the published head. The live-city runtime criterion is deferred to post-merge observation, not met or waived.

deploy_mode: remote
reviewed_commit: 137c03522d2faea99061e4ac06034ca3f8fece6b
review_bead: ga-dkn2tioj; build_bead: ga-2t51lm
accepted_ancestry_ids: ga-3t4o1hfl, ga-2t51lm, ga-393bmjdp
gate_base: 2859d495d9784d046cc29ead762c62e9925efc95
gate_head: 137c03522d2faea99061e4ac06034ca3f8fece6b
merge_validation_head: 470890e4adb51392c2c6db37c45a75ca6c817742
gate_tree: 19631b72b4159f96068a0169e86a3d64e782d1d7
merge_state: clean (origin/main@2859d495d9784d046cc29ead762c62e9925efc95)
gate_base_kind: current-tip
merge_validation: merged result built and vetted at the frozen base; merge-time checks remain required

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS. Closed review ga-dkn2tioj directly approves the resolved reviewed commit; no carryover or reviewer-added tests. |
| 2 | Acceptance criteria met | PASS for deploy-stage items: restart-request and session-retirement stop events, ordering before cleanup, negative dead/failed-stop cases, and live-kill-site guard verified by code and named tests. Manual live-city check is deferred to a post-merge observation. |
| 3 | Tests pass | PASS. Fresh five-phase remote execution, required split-strict workflow oracle, all 23 owned tests by name, native floor, fast policy/format/drift checks, skip proofs and required-CI accounting below. |
| 4 | No unresolved HIGH findings | PASS. Zero HIGH. Accepted follow-ups ga-5yt7fm1u (P3 typed lifecycle payload) and ga-7y7ps7l3 (P4 guard allowlist precision) remain explicitly open. |
| 5 | Final branch clean | PASS. Reviewed source was clean; only this gate record is added. Publication checks and commit hook verify the resulting clean branch before push. |
| 6 | Merge/build/vet | PASS. Clean merge built with remote nogo: 1532 targets, 198.501 s; exact result and command retained. Scratch merge committed with hooks disabled; normal publication hook remains active. |
| 7 | Single feature theme | PASS. Fifteen cmd/gc files implement stop-event recording, recorder plumbing and its tests. No independent feature or internal-document contamination. |

Acceptance evidence:

- Restart-requested live stop: TestReconcileSessionBeads_RestartRequestKillOfLiveSessionEmitsStoppedEvent; dead runtime: TestReconcileSessionBeads_RestartRequestOnDeadSessionEmitsNoStoppedEvent.
- Raw and Info retirement stop forms: TestStopRuntimeBeforeSessionBeadMutationRecordsStoppedEvent, TestStopRuntimeBeforeSessionBeadMutationInfoMatchesRaw; no runtime: TestStopRuntimeBeforeSessionBeadMutationNotRunningRecordsNothing.
- Removed/duplicate retirement paths and failed stops: the named retirement tests below. Each stop event is emitted after confirmed stop and before cell/hold/claim cleanup; intentional restart crash masking is unchanged.
- TestEveryLiveSessionKillSiteRecordsAnEvent guards controllerKillSessionRow callers at the current worker seam. The file-granular allowlist limitations are the accepted P4 follow-up, not a claim of complete control-flow proof.
- Event Type/Actor/Subject/Message/SessionID are filled in the envelope. A typed lifecycle Payload is not populated by these new emitters; the accepted P3 follow-up owns that gap.

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"PASS":168370,"FAIL":0,"SKIP":630}
test_exec_bep: {"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
farm_test_seconds: 14880.832
fallback_reason: None
admission: {"class":"remote","floor_gib":25.0,"free_gib":938.3451347351074,"waited_seconds":0.0,"cap":2}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
heavy_mode: none
waiver_ref: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no windows-tagged owned tests)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/logs
delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"2859d495d9784d046cc29ead762c62e9925efc95","head":"137c03522d2faea99061e4ac06034ca3f8fece6b","merge":"470890e4adb51392c2c6db37c45a75ca6c817742","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"0fbd2105a23b2946da032959bdc99267ea7bbb24b0749c68415f71ec3a0fd289"}
split_strict: {"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1474.005}
split_strict_raw_counts: {"PASS":21153,"FAIL":385,"SKIP":155}
split_strict_oracle: workflow Split-strict verdicts exited 0; raw baseline failures are recorded separately and do not replace this oracle. Zero new failing shards and zero ratchet/cap failures.
native_floor: {"complete":true,"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs","remote_slot":{"released":true,"outcome":"released"}}
native_floor_steps: [{"stage":null,"package":"cmd/gc","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-0.log"},{"stage":null,"package":"examples/gastown","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-1.log"},{"stage":null,"package":"internal/beads","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-2.log"},{"stage":null,"package":"internal/beads/beadstest","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-3.log"},{"stage":null,"package":"internal/beads/exec","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-4.log"},{"stage":null,"package":"internal/doctor","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-5.log"},{"stage":null,"package":"internal/runtime/herdr","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-6.log"},{"stage":null,"package":"internal/runtime/runtimetest","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-7.log"},{"stage":null,"package":"internal/runtime/tmux","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-8.log"},{"stage":null,"package":"test/acceptance/helpers","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-9.log"},{"stage":null,"package":"test/integration","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-10.log"},{"stage":null,"package":null,"exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-11.log"},{"stage":null,"package":null,"exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-12.log"},{"stage":null,"package":null,"exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-logs/floor-13.log"}]
latency_leg: {"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":53.092,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=51.22 load5=54.83 load15=28.48 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=43.34 load5=53.02 load15=28.18 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=43.34 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.00 49.81 27.65 7/982 40847"],"window":{"readings":6,"max_load1":"43.34","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0}
owned_topup: []
floor_load_threshold: 15
floor_load_waited_seconds: 601
floor_load_wait_timed_out: 1
floor_load_run_start_load: 71.39
floor_load_run_max_load: 72.66
floor_load_run_mean_load: 68.66
floor_load_run_readings: 10
floor_load_wait_first_load: 32.08
floor_load_wait_max_load: 71.39
floor_load_wait_mean_load: 51.04
floor_load_wait_readings: 21
floor_load_read_errors: 0

diff_tests_executed:
  TestControllerStopsWorkWithoutTheTestOptOut PASS (integration-packages-cb110414c557c0928e82.log, unit-abd97d2cb9b450225d57.log)
  TestDetectorFollowsTheStamp PASS (integration-packages-cb110414c557c0928e82.log, unit-3d6d3036a2f5902472b5.log)
  TestDetectorReAlertsWithoutAConditionalWriter PASS (integration-packages-821a75e4a503601af052.log, unit-2f2647bcbea0849ea83d.log)
  TestEveryLiveSessionKillSiteRecordsAnEvent PASS (integration-packages-12697e2ea0d32c278115.log, unit-f93a0ca96ccc61d0cae9.log)
  TestProductionOrderDeferredSingletonAliasReclaimsOnSecondTick PASS (integration-packages-e4245ddf6a37030111bc.log, unit-2f2647bcbea0849ea83d.log)
  TestReconcileSessionBeads_RestartRequestKillOfLiveSessionEmitsStoppedEvent PASS (integration-packages-830685c60d0c2dd88567.log, unit-2f2647bcbea0849ea83d.log)
  TestReconcileSessionBeads_RestartRequestOnDeadSessionEmitsNoStoppedEvent PASS (integration-packages-b72a67a2f9444af705e3.log, unit-263adabefbd9bcdb5787.log)
  TestRetireDuplicateConfiguredNamedSessionBeads_DoesNotStopWinnerSharingSessionName PASS (integration-packages-e5330b8c981927473156.log, unit-3d6d3036a2f5902472b5.log)
  TestRetireDuplicateConfiguredNamedSessionBeads_StopFailureKeepsRuntimeOwner PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-27b23e708b477fce4dad.log)
  TestRetireDuplicateRowsMatchesBeads PASS (integration-packages-9326181a736eb30b71ca.log, unit-912ab643330b35bd0b6b.log)
  TestRetireDuplicateRows_ClearsLoserCanonicalIdentity PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-493754ea2d5b4d8858c8.log)
  TestRetireRemovedConfiguredNamedSessionBeadClearsItsHolds PASS (integration-packages-509ef0a6cd81866833cc.log, unit-64014bc0bb3833bc198c.log)
  TestRetireRemovedConfiguredNamedSessionBeadRecordsStoppedEvent PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-fd5e3580c03ca31d577c.log)
  TestRetireRemovedConfiguredNamedSessionBead_StopFailureKeepsRuntimeOwner PASS (integration-packages-12697e2ea0d32c278115.log, unit-637c74c578a2b17fc654.log)
  TestRetireRemovedConfiguredNamedSessionReleasesIdentityAssignedWork PASS (integration-packages-509ef0a6cd81866833cc.log, unit-2ef13e1b6898c5544764.log)
  TestRetireRemovedNamedSessionAlertsOnKeptClaims PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-4d20b3d28497f844aa39.log)
  TestStopRuntimeBeforeSessionBeadMutationInfoMatchesRaw PASS (integration-packages-12697e2ea0d32c278115.log, unit-f93a0ca96ccc61d0cae9.log)
  TestStopRuntimeBeforeSessionBeadMutationNotRunningRecordsNothing PASS (integration-packages-e5330b8c981927473156.log, unit-88978a3e14c9f0ace1ab.log)
  TestStopRuntimeBeforeSessionBeadMutationRecordsStoppedEvent PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-7b779dc61ead4a4b202b.log)
  TestSyncDoesNotMintDuplicateForSameCycleSingletonCreate PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-baf91b347b5e19e9c902.log)
  TestSyncSessionBeadsWithSnapshotAndRigStoresLeavesOrphanedSessionBeadOpenWhenRigStoreWorkAssigned PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-baf91b347b5e19e9c902.log)
  TestSyncSessionBeadsWithSnapshotAndRigStoresRecordsLoadExistingPhase PASS (integration-packages-830685c60d0c2dd88567.log, unit-2f2647bcbea0849ea83d.log)
  TestSyncSessionBeadsWithSnapshotAndRigStoresRecordsLoadVisibleBySessionNamePhase PASS (integration-packages-b72a67a2f9444af705e3.log, unit-263adabefbd9bcdb5787.log)
GATE_TEST_EVIDENCE_RESULT ok: 23 diff-owned tests verified by name

Canonical phase commands (exact flags):
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

Required split-strict command:
```text
test_cmd: phase=split-strict BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/split-strict/split-strict.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

policy_lane: PASS; make lint with remote nogo flags; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary
format_lane: PASS; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test
drift_lane: PASS; make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code
fast_lane: PASS; separate fresh views before runtime setup and suite launch
known_red_precheck: proceed nothing-known-red; check-routed-test-rows passes; tracker ga-1ptv4jey stale
previous_hold: fresh gate after recorded fix ga-356hxr16 landed and deploy-hold-retest cleared its edge/basis; old failed logs retained separately, no attribution or waiver carried forward
failure_attribution: none; main/floor 0 FAIL, split-strict judged by its unchanged workflow oracle
skip_inventory: {"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56}}
skip_justification: no owned test left unexecuted. Shared cmd/gc test-helper hunks are conservatively measured at the frozen base under the same phase config and named filters; every compared skip is pre-existing with the same reason. Outside cmd/gc, no shared/helper hunk reaches a test binary: main is not importable; each remaining site and test body is unchanged. Native floor attempts every environment-absence package. Per-test sites, reasons, reach entries, comparisons and supplemental file --explain output are retained.
shared_hunks:
```text
SHARED-HUNKS cmd/gc/named_requalify_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
SHARED-HUNKS cmd/gc/reconcile_session_differential_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
SHARED-HUNKS cmd/gc/seat_work_helpers_test.go: 2  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
SHARED-HUNKS cmd/gc/session_kill_events_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
```

skip-compare-integration-packages.txt:
```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a02, head rbe-a12)
COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

skip-compare-native-floor.txt:
```text
COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

skip-compare-split-strict.txt:
```text
COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

skip-compare-unit-sim-exec.txt:
```text
COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

skip-compare-unit.txt:
```text
COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-3t4o1hfl.5fh0a_33 2859d495d9784d046cc29ead762c62e9925efc95 137c03522d2faea99061e4ac06034ca3f8fece6b fork; exit0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs require a status
ci_required_accounting:
```text
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.ci-required/runner-policy.output python3 .github/workflows/scripts/runner_policy.py; exit 0, /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.ci-required/runner-policy.log; output /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.ci-required/runner-policy.output
changes | LOCAL-PASS | ci_required_triggers.py /var/tmp/gc-merge-validate.ga-3t4o1hfl.5fh0a_33 2859d495d9784d046cc29ead762c62e9925efc95 137c03522d2faea99061e4ac06034ca3f8fece6b fork; exit 0, /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.ci-required/closure.txt
windows-lane | LOCAL-PASS | exact run steps extracted from merged workflow: /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.ci-required/windows-lane.sh; exit 0, /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.ci-required/proof/windows-lane/output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to blacksmith-4vcpu-windows-2025; Windows test import closure has no changed non-test inputs; /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.ci-required/windows-native-reach.json
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
```
windows_reach: {"packages":["./internal/credentialprovider","./internal/genshell/...","./internal/platform/livefile","./internal/processgroup","./internal/mail/exec","./internal/session","./internal/sling","./internal/runtime/herdr"],"package_closure_size":97,"changed_inputs":[],"method":"GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go list -mod=readonly -test -deps -json over both native lists AND direct native-test workflow packages; nearest enclosing module package input, excluding *_test.go"}
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

Post-merge runtime observation: deferred; not run, met or waived. An observation bead will be minted after the real PR is verified, before closing this deploy bead. The hourly sweep arms the 24-hour window at merge. A window without a matching restart event or without deployment containing the merge is inconclusive and repeats, never a pass.
```text
POST_MERGE_CRITERION: A restart-requested kill of a live session is visible in gc events as a session.stopped event naming the session, without reading supervisor.log (build bead ga-2t51lm Done-when item 5, the manual check the builder could not run because it needs a live city running a gc built from this change).
POST_MERGE_CHECK: gc events --type session.stopped --since 24h, then read the output for an event whose Message is "restart requested: stopped live session" (its Subject is the session's display name and its SessionID the session bead id); first confirm the running gc contains the merge commit: scripts/deploy-freshness.sh in the city root prints the gc row with its DEPLOYED commit, and git merge-base --is-ancestor <the merge commit> <that DEPLOYED commit> must succeed.
POST_MERGE_BASELINE: none recorded (before this change a restart-requested kill left no session.stopped event; the Message text is new in this change)
POST_MERGE_WINDOW_HOURS: 24
POST_MERGE_PASS: at least one session.stopped event with Message "restart requested: stopped live session" and a non-empty Subject appears in the window, on a gc that contains the merge commit; a window with no restart request, or one in which the deployed gc does not yet contain the merge commit, is inconclusive and is repeated over the next window, never marked met.
```

Retained evidence:
Full execution record retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/execution.json; SHA256 3f8be3b15710dff55962b796394b98a7dddd59e979418b67ad6957a874bb48b2.
Full skip inventory retained: 4914 lines; /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/skip-inventory.json; SHA256 3b11e35a2b85308f83bdcf3e885fd32dba8eb392e319292c4d6865101a81c86f.
Full floor results retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/floor-topup.json; SHA256 f88ee1e6c7f00329bd1804fa605972bc423a59b586f2f0753c7f6e9a26bc3315.
Full Go by-name re-read retained: 29 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/by-name-reviewed.txt; SHA256 902a7c92ec67185debf6ef69674a787e7bf5a27bc74a162c94418755d35cfb0a.
Full owned mapping retained: 613 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/owned-explain.txt; SHA256 0b613851aac7007df8a289818fdc35b07e56ca46560b1a24412de69db7dbbab4.
Full build/vet retained: 146 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/c6-result.log; SHA256 6a433e4dc7e6d4ef37c81271437ede63d90d6e8a53ccc7e99ad69c445050c459.
Full format retained: 51 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/fast-format.log; SHA256 eb9499c0e57742a26cbec30a8c6fc122d8f6b53211dc74adfc0536e02f6e9f07.
Full policy retained: 115 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/fast-policy.log; SHA256 294c4513e9a7bcaffa5019285ecbdd4aa72101dd96d9fa8cd895ff9e9e96b1ed.
Full drift retained: 57 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/fast-drift.log; SHA256 5ac1d19da91b2dff99cad3592a435acb4afd441494ee768d6cc0cd942d1ada5c.
Full known-red precheck retained: 3 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/known-red-precheck.txt; SHA256 48bca42e947c38bee3209d91ce78f7a1a93ddda70a2e77e66768e62fb5cd7aa2.
Full runtime setup retained: 1 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/runtime-setup.txt; SHA256 252a98cc45f107175a019dd86e5bb9505e4d386ed3a5da6647d4332ae2ae3bb5.
Full split-strict workflow verdict retained: 14 lines; /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/split-strict/result.json; SHA256 9b62495bb6def88cc7dab516578fd5488d39701a083eb036a907b33bdf51e0a0.
Full split-strict execution audit retained: 16 lines; /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1/remote/split-strict/split-strict.evidence.json; SHA256 3eea633b94e985cad30377bfd941fcae512ff0305ea87c5b9036ac1fba1dae0d.
Full split-strict by-name counts retained: 79 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/split-strict-by-name-reviewed.txt; SHA256 25cc3e9dbe316bdda9c04aeee08e9f83898d5f18417b89e1d62e2ec105c008e9.
Full unchanged strict baselines retained: 14 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/split-strict-baseline-proof.json; SHA256 f2c031a73d9dcd311744418a5c5194ae894c9cf29f0bd81b9fe17129cd471d2b.
Full exact test import reach retained: 43 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/test-import-reach.json; SHA256 9fa032c61af081616f9f81a6160c99fe7e5d33f35992f3e3d402e5631f486d41.
Full skip test bodies and sites retained: 19392 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-all-evidence.json; SHA256 94cef39af709d7ad87ad4a8cdad52ece3ae0e4cab0f1dca2b112446b19f2ac2a.
Full cmd/gc skip analysis retained: 5898 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-cmd-evidence.json; SHA256 eb848af92e53ff6aad9e59ee8fe23155fcc38892b027328007a1020d5c3ea717.
Full cmd/gc skip sites retained: 169 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-cmd-site-evidence.txt; SHA256 b525471b77164f332bb7a9eef17a7cc3a038c98103c0f34dde2933503c132bd4.
Full cmd/gc skip file analysis retained: 3519 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-cmd-file-explain.txt; SHA256 81f3ff35a6649e5718bea7a206f1898e31b1b075cb73a3b46a91cb1b774429e6.
Full other skip file analysis retained: 5707 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-other-file-explain.txt; SHA256 a108ec45ea6bf279e1e9815adb714dada92c3b449e275344c7f3fb792012a1a4.
Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.ci-required/closure.txt; SHA256 abc1b7098c6ac741cea802f40e2728f5196357cdf00c7ed2e8d42012d2681c25.
Full Windows cross-compile output retained: 532 lines; /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.ci-required/proof/windows-lane/output.txt; SHA256 3ec004150bcc0215f5ae30dfc1c3d0c5e8a8f1a2cabee8448cbe7bd0c9d5f303.
Full native Windows reach retained: 15 lines; /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.ci-required/windows-native-reach.json; SHA256 dccd2586213f593bb27c36e6225978d71bcd778768845f86f74698b0b5879f74.
Full skip-compare-integration-packages.txt retained: 75 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-compare-integration-packages.txt; SHA256 b220da1c60871b2d6691db756ef64eceeb6c724043db9da6bbb3c1c07e3e8670.
Full skip-compare-native-floor.txt retained: 37 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-compare-native-floor.txt; SHA256 20718ca174b4326e6dd20863f0f9837d3b040471accf063729bc34d9f9935a52.
Full skip-compare-split-strict.txt retained: 196 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-compare-split-strict.txt; SHA256 95f3dd838c4e840d5cbea5bfb63894f10dd0fac2397d77f74c66404bed4492ed.
Full skip-compare-unit-sim-exec.txt retained: 5 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-compare-unit-sim-exec.txt; SHA256 d8d22b15afeecf63b2966645184ddf2b9cd7d1d4c1855df7f6a95660c3b23ebe.
Full skip-compare-unit.txt retained: 196 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-compare-unit.txt; SHA256 c085208233f2cb750d02b149c6061e3cb4a2e59f715672275e031315006eaef8.

auxiliary_setup: two pre-test launcher refusals (missing helper path, then missing per-view remote rc) were corrected and preflighted before the supplemental base proof. No test failure was retried and no suite evidence was replaced.
Full auxiliary setup failure retained: 9 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-base-unit.setup-failed.output; SHA256 7d0f1156b49dcfb398d5eba8ee6ad54dc3dee9e28af3c82a110a26d26acf60b7.
Full auxiliary rc refusal retained: 10 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-base-unit.rc-refused.output; SHA256 fe399ffa6ea48de27c9f13debc248f785f15440e40160d4f9b0f1962ebdb463a.
Full successful auxiliary preflight retained: 4 lines; /var/tmp/gc-gate-ga-3t4o1hfl-deploy.uwqs9723/skip-base-preflight-corrected.txt; SHA256 1cf9c7dc1e4653bb42d889ad36de5557b972acf2a06436dfb347af201a20a83a.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-3t4o1hfl.c3/evidence-1
