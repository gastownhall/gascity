# Host protection for test-spawned gc binaries — release gate

**Verdict:** **PASS**

Bead: ga-0w31g35m. Build: ga-fuh0b8. Review: ga-a2rp0ets.
Recorded: 2026-12-11T14:58:28.544873+00:00
reviewed_commit: c42ddfcd3e18888e2c8d08f454fd881549a83439
gated_merge: 1acd2227894c54fe3a72c66a4ee57d7ace2925fd
gate_base: f96e0118057220dde080ae993b618faaa2df35b9
gate_base_kind: current-tip
merge_state: clean (origin/main@f96e01180572)
merge_validation: merge result built and vetted here; merge-time authority must validate the final merged result.
DEPLOY_MODE: remote; PUSH_REMOTE: fork; base_branch: main.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — ga-a2rp0ets records a PASS bound to the resolved reviewed commit above. |
| 2 | Acceptance criteria met | PASS — the mayor-ratified design activates host safety checks in marked executables, refuses the destructive empty-id scan, permits session-scoped scans, and preserves production behavior. Nine changed tests pass by name; the full integration run exercises the harness marker. |
| 3 | Tests pass | PASS — full-suite remote chain, required split-strict, local floor, skip comparisons and all six CI leaf accounts below. |
| 4 | No open HIGH findings | PASS — review security findings have no blocker or major; remaining notes are non-blocking follow-up ga-g5tames. |
| 5 | Final branch clean | PASS — the tested merge has an empty git status; the deploy source is committed. This gate record is the sole publication commit; publication requires a clean committed branch. |
| 6 | Merge state and build/vet | PASS — clean merge on the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... succeeded over 1531 targets, including nogo lint/vet. |
| 7 | Single feature theme | PASS — two implementation commits both cite ga-fuh0b8; all 13 changed paths implement or verify protection of host resources from test-spawned executables. Ancestry/cascade guards passed; no stack. |

## Acceptance map

- Marked executable safety: TestHostGuardedProcess, TestGuardSupervisorSocketDir_PanicsInSpawnedBinary and TestGuardDelegatedSystemctlPath_PanicsInSpawnedBinary.
- Empty-id refusal and scoped scans: TestOrphanScanGuard_RefusesEmptyIDWhenTestSpawned and TestOrphanScanGuard_AllowsSessionScopedScanWhenTestSpawned.
- Production behavior and marker detection: TestGuardSupervisorSocketDir_NoPanicInProduction, TestIsTestBinary_UnchangedForSpawnedBinary, TestOrphanScanGuard_AllowsProduction and TestTestSpawned_DetectsMarker.
- The harness stamps GC_TEST_SPAWNED in buildIntegrationEnv. Full integration passed all 17 fresh remote shards. The ratified design keeps general test-binary detection argv-based.

## Fast lane and suite evidence

C6 load record: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc.
fast_lane: PASS — format //:go_format_test; make lint (nogo); make check shell guards; make bazel-sync followed by git diff --exit-code. Every lane used its own fresh-tree view and the pinned gate base.
known_red_precheck: proceed nothing-known-red; check-routed-test-rows passes; ga-1ptv4jey was reported stale and was not closed here.
heavy_mode: none
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_log_dir: /var/tmp/ga-0w31g35m-gate.dQioGf/c3/evidence/remote/logs
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 97, "results": 97, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 451, "results": 451, "retried": 0, "window_ok": true}}
farm_test_seconds: 14431.842
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 52.93596267700195, "waited_seconds": 0.001}
fallback_reason: none
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1506.378, "ok": true, "owed": true, "reason": "the change touches cmd/gc/BUILD.bazel", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
delta_gate: shadow; decision=full; applied=false; reason=not-gate-pr.
owned_topup: none required.
floor_topup: complete=true; 14/14 steps exit 0. Includes environment-absence follow-ups, beadstest, Darwin compile and runner self-tests.
latency_leg: measured; both budget tests PASS under a clear farm probe, first attempt.
skip_inventory: {"environment-absence": 101, "other": 511}; full reasons retained in /var/tmp/ga-0w31g35m-gate.dQioGf/c3/evidence/remote/skip-inventory.json
skip_justification: unchanged platform/opt-in/helper/fixture skips are inventoried; environment-absence cases were followed up locally. Shared-helper skips are independently reproduced below.
failure_attribution: none (zero failed tests)
waiver_ref: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned tests)

Canonical reader:

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/ga-0w31g35m-gate.dQioGf/c3/evidence/remote/logs logs=605 logs_with_results=534
test_counts: PASS=166683 FAIL=0 SKIP=627
  (top-level result lines, column 0, summed over the 605 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+59 more)
diff_tests_executed:
  TestGuardDelegatedSystemctlPath_PanicsInSpawnedBinary PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-5f5a383363926044dfbf.log)
  TestGuardSupervisorSocketDir_NoPanicInProduction PASS (integration-packages-18745ddf7d62465654f5.log, unit-3c81fb4cd7a9082c6489.log)
  TestGuardSupervisorSocketDir_PanicsInSpawnedBinary PASS (integration-packages-bc482d2ae768251ad47f.log, unit-abd97d2cb9b450225d57.log)
  TestHostGuardedProcess PASS (integration-packages-cb110414c557c0928e82.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestIsTestBinary_UnchangedForSpawnedBinary PASS (integration-packages-75f7330b9b673df65e4f.log, unit-752a0bf25b15b465517a.log)
  TestOrphanScanGuard_AllowsProduction PASS (unit-92e7560e7c18d3d36e4b.log)
  TestOrphanScanGuard_AllowsSessionScopedScanWhenTestSpawned PASS (unit-92e7560e7c18d3d36e4b.log)
  TestOrphanScanGuard_RefusesEmptyIDWhenTestSpawned PASS (unit-92e7560e7c18d3d36e4b.log)
  TestTestSpawned_DetectsMarker PASS (unit-92e7560e7c18d3d36e4b.log)
GATE_TEST_EVIDENCE_RESULT ok: 9 diff-owned tests verified by name
```

Primary full-suite launch (captured command argv):

```text
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-0w31g35m GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.QrIhxl --base f96e0118057220dde080ae993b618faaa2df35b9 --bead-json /var/tmp/ga-0w31g35m-gate.dQioGf/bead.json --owned /var/tmp/ga-0w31g35m-gate.dQioGf/diff-owned.txt --run-dir /var/tmp/ga-0w31g35m-gate.dQioGf/c3/evidence
```

Commands retained verbatim:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0w31g35m-gate.dQioGf/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0w31g35m-gate.dQioGf/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0w31g35m-gate.dQioGf/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0w31g35m-gate.dQioGf/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0w31g35m-gate.dQioGf/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

## Shared-helper skip proof

All 186 inspected cmd/gc and integration skip sites are UNCHANGED. The changed withArgv0 helper is confined to the new guard tests. The integration shared hunks are the proctable import and marker in buildIntegrationEnv. Controls at the exact pinned base reproduce the skipped conditions without this change.
Control scope: focused supplemental base proof; the source gate remains the full-suite run above. No source retry and no control test rerun.
Original BEPs are kept. Every consumed test.log was digest-checked against its original BEP using the official retention routine; optional control test.xml metadata is not consumed or certified by the skip comparison.
The first control log read lacked canonical normalization; the same completed unit control was adopted and its original logs recovered. Rejected log-reader/optional-XML receipts are retained separately and are not counted as successful evidence.

unit: COMPARE-SUMMARY head_skips=199 judged=199 pre-existing=199 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
  base logs: /var/tmp/ga-0w31g35m-gate.dQioGf/skip-logs-only/unit/logs
integration-packages: COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
  base logs: /var/tmp/ga-0w31g35m-gate.dQioGf/skip-logs-only/integration-packages/logs
integration-full: COMPARE-SUMMARY head_skips=14 judged=14 pre-existing=14 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
  base logs: /var/tmp/ga-0w31g35m-gate.dQioGf/skip-logs-only/integration-full/logs

## Required CI accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.QrIhxl f96e0118057220dde080ae993b618faaa2df35b9 c42ddfcd3e18888e2c8d08f454fd881549a83439 fork; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact job command, EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH empty, exit 0; ci-runner-policy-result.log. |
| changes | LOCAL-PASS | The trigger tool above, exit 0; ci-required-final.txt. |
| windows-lane | LOCAL-PASS | All job commands: Windows module build and test link, Windows analyzer build and test link, Darwin module build and test link; exit 0; ci-windows-cross-result.log. This is compilation evidence. |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to blacksmith-4vcpu-windows-2025. Windows reach includes internal/testenv/testdata/gc_env_read_baseline.golden. GOOS=windows GOARCH=amd64 go vet ./internal/credentialprovider and -tags=integration each exit 0; ci-windows-vet-result.log. |
| pack-gate | NOT-TRIGGERED | Tool row: needs.changes.outputs.packs is false. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows job. Its own Windows/cgo=0 import closure reaches changed proctable and testenv inputs; closure and paths retained in windows-native-closure.txt and windows-native-reach.txt. Windows vet of proctable and testenv exits 0; ci-windows-vet-result.log. |

windows_reach: internal/testenv/testdata/gc_env_read_baseline.golden
windows_native_reach: internal/runtime/proctable/BUILD.bazel, internal/runtime/proctable/guard.go, internal/runtime/proctable/scan_darwin.go, internal/runtime/proctable/scan_linux.go, internal/runtime/proctable/testspawned_test.go, internal/testenv/testdata/gc_env_read_baseline.golden
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
Merge readiness still requires CI / required green on the PR head and both deferred jobs successful (or skipped only by their own path filters). This PASS authorizes PR publication.

## Load and retained receipts

c3-result.log: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.60 run_max_load=14.78 run_mean_load=10.65 run_readings=44 wait_first_load=10.60 wait_max_load=10.60 wait_mean_load=10.60 wait_readings=1 read_errors=0
c3-result.log: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-0w31g35m-gate.dQioGf/c3/telemetry/gate.w1-1202729 sweeps=1323 gaps=0 source_errors=0 unsupported=6 bytes=4540749 overhead_cpu_ms=9864
ci-windows-cross-result.log: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.57 run_max_load=20.81 run_mean_load=18.01 run_readings=7 wait_first_load=13.57 wait_max_load=13.57 wait_mean_load=13.57 wait_readings=1 read_errors=0
ci-windows-cross-result.log: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-0w31g35m-gate.dQioGf/ci-windows-cross/telemetry/gate.w1-2718209 sweeps=233 gaps=0 source_errors=0 unsupported=6 bytes=742624 overhead_cpu_ms=1964
ci-windows-vet-result.log: LOAD_GATE_SUMMARY threshold=15 waited_seconds=330 wait_timed_out=0 run_start_load=14.09 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=18.24 wait_max_load=19.88 wait_mean_load=17.62 wait_readings=12 read_errors=0
ci-windows-vet-result.log: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-0w31g35m-gate.dQioGf/ci-windows-vet/telemetry/gate.w1-3049049 sweeps=8 gaps=0 source_errors=0 unsupported=6 bytes=26230 overhead_cpu_ms=76

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 10.60
run_max_load: 14.78
run_mean_load: 10.65
run_readings: 44
Full run retained: /var/tmp/ga-0w31g35m-gate.dQioGf
Source execution.json SHA256: 6ca39f7017ac955bf3fe5e82e521cfbd66545a663dba0b158e07c5faadf3f987
Identical complete packet registered for publication at: /var/tmp/gc-heavy-gate/runs/ga-0w31g35m.c3/evidence
Pack evidence commit: cca8adb55894c3dd42b899cfa859ce5c99453ba7

## Landing follow-up

ga-fbmitnu remains OPEN until ga-fuh0b8 actually lands on main. The merge authority records the PR-to-main mapping, freshly fetched main SHA, and the landed TestSpawned marker plus harness stamp, then closes that guard or notifies PM. Builder/reviewer closure and branch publication do not establish landing.

docs/PROJECT_MANIFEST.md is absent in this checkout; this gate applies the supplied deployment criteria. No source files were edited by the deployer.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0w31g35m.c3/evidence
