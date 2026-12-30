**Verdict:** **PASS**

Release gate for ga-3ym5eums: bounded acceptance setup deadlines.

Reviewed source: `c8f3181aa8cac80d3812f5090b3581f72a96efb5`.
gate_base: `7b8fe12c52201372714904511380f9d423a01ca2`
gate_head: `c8f3181aa8cac80d3812f5090b3581f72a96efb5`
validation_commit: `4116e90dc58af0efde219710d77a9c15a12071d0`
validation_tree: `5a28a803f8dd80fb4cdac84210ea67a349346d72`
DEPLOY_MODE: remote; BASE_REF: origin/main; gate_base_kind: current-tip.
merge_state: clean (origin/main@7b8fe12c52201372714904511380f9d423a01ca2)
merge_validation: the clean merged result was built, vetted and tested; the merge authority verifies the actual merge head.

No PROJECT_MANIFEST.md exists in this checkout. Commands follow TESTING.md, Makefile, the merged CI workflow and the deployer release criteria.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-3ajtr7qi round 2 verdict pass names the exact reviewed source. No carryover or substituted branch tip. |
| 2 | Acceptance | PASS — both real-bd contract targets PASSED in this run; setup deadline, finite bounds and truthful kill logging verified below. The prepared PR body explicitly cites ga-2y7do7uf and all three sightings; its persisted GitHub body is verified at publication. |
| 3 | Tests and required CI jobs | PASS — full canonical remote chain, clear-probe latency and all 14 local floor steps; all 6 owned tests PASS by name. Complete SKIP proofs and CI leaf accounting below. No waiver. |
| 4 | High findings | PASS — exact-source review has no unresolved high or security finding. Two accepted comment nits remain tracked in ga-9y7dllp1. |
| 5 | Clean branch | PASS — validation checkout has no tracked/untracked change. The gate record is the sole publication addition; final committed branch cleanliness is checked at publication. |
| 6 | Merge/build/vet | PASS — clean merged result; bazel build --config=remote-exec --noremote_local_fallback //... completed 1531 targets, 92.143s, 90 remote actions, exit0. |
| 7 | One theme | PASS — four reviewed-lineage commits change 7 files under test/acceptance/helpers only: setup deadlines and their tests. No production or independent feature added. |

## Acceptance evidence

- Both //test/acceptance:bd_cli_contract_current_test and bd_cli_contract_prev_test have overallStatus PASSED in the current unit phase BEP; exact summaries retained in contract-targets-unit.json.
- ToolCommand -> toolCommandTimeout grants 5min only when the first argument is init; assertion/list/show/version/no-argument and misplaced-init cases remain 60s. TestToolCommandDeadlineRule and TestToolCommandDeadlinesStayBounded PASS.
- Database provisioning uses acceptanceSetupCommandTimeout; TestProvisionCommandGetsTheSetupDeadline PASS.
- A hung command remains bounded. The shared cancel callback records a deadline cutoff; cleanup logs its command/deadline/elapsed. TestDeadlineKillMessageNamesCommandAndElapsedTime and all killed/exited0/exited3/never-started subtests of TestDeadlineKillIsLoggedOnlyWhenTheDeadlineCutTheCommandOff PASS.
- TestRealBdProvisionLeavesTheHostHomeAlone PASS natively with pinned bd; the remote no-bd SKIP is shown beside that PASS, never excused.
- Source inspection confirms no retry or test skip added; normal command timeout remains 60s.
- PR description draft includes build ga-2y7do7uf and the three 2026-10-29/10-31/12-09 sightings. The first is explicitly an assertion timeout, outside this setup fix. Publication verifies the actual PR body against the prepared text.
- Accepted nits: a kill log gives only the killed elapsed time and cannot distinguish a hang from a later-finishing init; the helpers target itself remains medium 300s. Completed slow-setup timing and comment accuracy are follow-up ga-9y7dllp1.

## Fast lane and full-suite evidence

fast_lane: PASS 2026-12-15T17:55:53Z, before full suite.
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" -> PASS, gate-base.sh pinned to the recorded base.
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test -> PASS.
shell_guards: check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary -> PASS.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code -> PASS.
known_red_precheck: exit0 proceed reason=fix-carrying; original build ga-2y7do7uf stamps gc.fixes_tracker=ga-vkhfnj.
heavy_mode: none (classifier exit0).
test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.UR9yMd --base 7b8fe12c52201372714904511380f9d423a01ca2 --bead-json /var/tmp/gate-ga-3ym5eums.qllkelr3/deploy-bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-3ym5eums.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-3ym5eums.c3/evidence
test_cmd_scope: full-suite
test_counts: {"FAIL": 0, "PASS": 167240, "SKIP": 630}; top-level result lines summed across jobs, not unique test names.
test_exec_mode: "remote-exec"
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 97, "results": 97, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 46.83870315551758, "waited_seconds": 0.001}
farm_test_seconds: 14347.019
delta_gate: {"applied": false, "base": "7b8fe12c52201372714904511380f9d423a01ca2", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "c8f3181aa8cac80d3812f5090b3581f72a96efb5", "merge": "4116e90dc58af0efde219710d77a9c15a12071d0", "mode": "shadow", "phases": {}, "plan_sha256": "0ee004b67fbf70ee915aadf7942b8a0de60f1491bd30f3c523d32fd0a6fb2cec", "prior": null, "reason": "not-gate-pr", "tests": {}}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 94.171, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=63.12 load5=65.29 load15=31.43 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=20s load1=45.67 load5=61.18 load15=30.79 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=9 max_load1=45.67 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.57 56.41 30.16 55/1033 39910"], "window": {"max_load1": "45.67", "over_threshold": 0, "readings": 9, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
failure_attribution: none; no source test failed.
waiver_ref: none
ci_lane_run: n/a (no CI-config diff; the changed timeout belongs to the test helper).
platform_lane_log: n/a (no Windows-only owned test).
external_lane: n/a (none named).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-3ym5eums.c3/evidence/remote/logs
phase_test_commands: ["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3ym5eums.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3ym5eums.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3ym5eums.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3ym5eums.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3ym5eums.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"]
diff_owned_evidence: /var/tmp/gate-ga-3ym5eums.qllkelr3/diff-owned-explain.txt
test_bd: GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.UR9yMd/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'

diff_tests_executed:
```text
diff_tests_executed:
  TestDeadlineKillIsLoggedOnlyWhenTheDeadlineCutTheCommandOff PASS (unit-2af37a65322c095289c3.log)
  TestDeadlineKillMessageNamesCommandAndElapsedTime PASS (unit-2af37a65322c095289c3.log)
  TestProvisionCommandGetsTheSetupDeadline PASS (unit-2af37a65322c095289c3.log)
  TestRealBdProvisionLeavesTheHostHomeAlone PASS (floor-9.log; also SKIP: TestRealBdProvisionLeavesTheHostHomeAlone in unit-2af37a65322c095289c3.log (PASS in another job))
  skip_reason: TestRealBdProvisionLeavesTheHostHomeAlone (unit-2af37a65322c095289c3.log): tool_home_test.go:317: no bd available (set GC_ACCEPTANCE_BD_BIN)
  TestToolCommandDeadlineRule PASS (unit-2af37a65322c095289c3.log)
  TestToolCommandDeadlinesStayBounded PASS (unit-2af37a65322c095289c3.log)
GATE_TEST_EVIDENCE_RESULT ok: 6 diff-owned tests verified by name

```
floor_topup: complete=True; all 14 steps exit0; load={"read_errors": 0, "run_max_load": 13.14, "run_mean_load": 11.63, "run_readings": 7, "run_start_load": 8.49, "threshold": 15, "wait_first_load": 8.49, "wait_max_load": 8.49, "wait_mean_load": 8.49, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}; remote_slot={"outcome": "released", "released": true}; per-step commands and retained logs in execution.json.
runtime_setup: rootless Docker API probe exit0, server5.8.9. Canonical SDK suite imports no testcontainers or pinned testcontainer image; runner provisions pinned BD/Dolt for native definitions. No daemon installed, endpoint changed or image pulled.

## Skip evidence

skip_inventory: /var/tmp/gate-ga-3ym5eums.qllkelr3/skip-inventory-all-lanes.json; 687 non-owned observations plus 1 owned remote SKIP accounted by same-run native PASS.
skip_justification: all 318 distinct non-owned source sites say line_in_hunk=no and UNCHANGED. Six tag-set import closures find changed helpers reachable in test/acceptance, test/acceptance/helpers and test/integration; all 6 fresh pinned-base comparison groups succeed. Other skipping packages cannot import the changed helper package under those closures. No owned SKIP is treated as pre-existing.
not_owned_skip_evidence: per-observation source line/reason/log at /var/tmp/gate-ga-3ym5eums.qllkelr3/skip-source-map.json; site tool output /var/tmp/gate-ga-3ym5eums.qllkelr3/skip-site-proof.txt; all six closure commands/results and shared/helper entries /var/tmp/gate-ga-3ym5eums.qllkelr3/shared-helper-reach.json; exact base commands/BEP/hash evidence/comparisons /var/tmp/gate-ga-3ym5eums.qllkelr3/skip-base-proof.json.
Reach entries: SHARED-HUNKS tool_command_cutoff_test.go (recordingToolT methods, only tests); HELPER-HUNKS beads_topology.go ProvisionBeadsDatabase, bounded_tool_command.go boundedToolCommand/newBoundedToolCommand, tool_home.go ToolCommand. The changed deadlines and cancellation logging do not alter unrelated platform/tool/store/opt-in skip guards. Every reachable package is measured at the pinned base with the same phase flags and selected parent names.

Base comparisons:
```text
unit-49fd26e2b442 COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=2 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=1 no-reason=0 not-judged=0  => ALL PRE-EXISTING OR PASSED ELSEWHERE
COMPARE-NOTE 1 diff-owned SKIP(s) read as passed elsewhere, not as pre-existing: each is the same test's own SKIP at the base (the base run SKIPs the same exact name, printed by the same file, with the same words, which are on its COMPARE row; the line may differ) and its exact name printed --- PASS in another job of the same gate run: TestRealBdProvisionLeavesTheHostHomeAlone (base SKIP at tool_home_test.go:317; --- PASS in /var/tmp/gc-heavy-gate/runs/ga-3ym5eums.c3/evidence/remote/logs/floor-9.log).  This is not a waiver: copy this line and the PASS line into the gate record.  A test name carries no package, and a PASS in another job shows that the test ran and passed where its environment exists, not how it behaves under this lane's own mode
acceptance-12c714393f38 COMPARE-SUMMARY head_skips=11 judged=11 pre-existing=11 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
acceptance-c080fb4f777a COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
acceptance-c56b3b0488a8 COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
acceptance-b98ddddfc59d COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-full-c7d7e6ef50ab COMPARE-SUMMARY head_skips=14 judged=14 pre-existing=14 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

## Required CI jobs

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.UR9yMd 7b8fe12c52201372714904511380f9d423a01ca2 c8f3181aa8cac80d3812f5090b3581f72a96efb5 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs, tool output /var/tmp/gate-ga-3ym5eums.qllkelr3/ci-closure-fork.txt.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | Tool evaluates merged path filters: packs/credential_provider/shared no match; suite_mode filtered. |
| runner-policy | LOCAL-PASS | Exact job run commands and env in /var/tmp/gate-ga-3ym5eums.qllkelr3/runner-policy.sh, exit0, detached/fresh/load-gated/isolated; /var/tmp/gate-ga-3ym5eums.qllkelr3/ci-required/runner-policy-output.txt. |
| windows-lane | LOCAL-PASS | Exact job run commands and env in /var/tmp/gate-ga-3ym5eums.qllkelr3/windows-lane.sh, exit0, detached/fresh/load-gated/isolated; /var/tmp/gate-ga-3ym5eums.qllkelr3/ci-required/windows-lane-output.txt. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: NON-LINUX, needs.changes.outputs.credential_provider == true, no match. |
| pack-gate | NOT-TRIGGERED | Tool row: needs.changes.outputs.packs == true, no match. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows tests. Independent Windows test-binary closure covers all 9 binaries and reaches no changed input; runtime result belongs to PR CI. |
windows_reach: credential windows_reach.sh exit0 empty; native independent closure /var/tmp/gate-ga-3ym5eums.qllkelr3/native-windows-reach.json, 9 test binaries, no changed helper input reachable.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
This PASS authorizes PR opening. Merge requires CI / required and the native Windows job to succeed on the exact PR head.

## Execution records

evidence_root: /var/tmp/gate-ga-3ym5eums.qllkelr3
canonical_execution: /var/tmp/gc-heavy-gate/runs/ga-3ym5eums.c3/evidence/execution.json
retained_artifacts_manifest: /var/tmp/gate-ga-3ym5eums.qllkelr3/retained-artifacts-manifest.json
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
policy:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.UR9yMd head=4116e90dc58a tree=5a28a803f8dd dir=/var/tmp/gc-fresh-tree.K4Bgk8 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.UR9yMd,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=7b8fe12c52201372714904511380f9d423a01ca2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.K4Bgk8
LOAD_GATE_SUMMARY threshold=15 waited_seconds=150 wait_timed_out=0 run_start_load=14.53 run_max_load=16.23 run_mean_load=16.23 run_readings=1 wait_first_load=18.71 wait_max_load=18.71 wait_mean_load=16.58 wait_readings=6 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-3ym5eums.qllkelr3/fastlane/telemetry/gate.w1-255947 sweeps=54 gaps=0 source_errors=0 unsupported=6 bytes=181896 overhead_cpu_ms=482
```
format-guards:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.UR9yMd head=4116e90dc58a tree=5a28a803f8dd dir=/var/tmp/gc-fresh-tree.Mptp9y modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.UR9yMd,bazel-out,bazel-testlogs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=120 wait_timed_out=0 run_start_load=14.24 run_max_load=13.40 run_mean_load=13.40 run_readings=1 wait_first_load=18.58 wait_max_load=18.58 wait_mean_load=16.40 wait_readings=5 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-3ym5eums.qllkelr3/fastlane/telemetry/gate.w1-536535 sweeps=37 gaps=0 source_errors=0 unsupported=6 bytes=134755 overhead_cpu_ms=281
```
drift:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.UR9yMd head=4116e90dc58a tree=5a28a803f8dd dir=/var/tmp/gc-fresh-tree.A4R3Ab modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.UR9yMd,bazel-out,bazel-testlogs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.08 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.08 wait_max_load=13.08 wait_mean_load=13.08 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-3ym5eums.qllkelr3/fastlane/telemetry/gate.w1-648020 sweeps=14 gaps=0 source_errors=0 unsupported=6 bytes=51661 overhead_cpu_ms=131
```
runner-policy:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.UR9yMd head=4116e90dc58a tree=5a28a803f8dd dir=/var/tmp/gc-fresh-tree.exirQD modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.UR9yMd,bazel-out
GATE_BASE_RECORD base=7b8fe12c52201372714904511380f9d423a01ca2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.exirQD
LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.59 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.46 wait_max_load=15.46 wait_mean_load=15.03 wait_readings=2 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-3ym5eums.qllkelr3/ci-required/runner-policy/telemetry/gate.w1-2582402 sweeps=1 gaps=0 source_errors=0 unsupported=6 bytes=4812 overhead_cpu_ms=34
```
windows-lane:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.UR9yMd head=4116e90dc58a tree=5a28a803f8dd dir=/var/tmp/gc-fresh-tree.tzLNhp modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.UR9yMd,bazel-out
GATE_BASE_RECORD base=7b8fe12c52201372714904511380f9d423a01ca2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.tzLNhp
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.08 run_max_load=17.60 run_mean_load=15.71 run_readings=7 wait_first_load=14.08 wait_max_load=14.08 wait_mean_load=14.08 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-3ym5eums.qllkelr3/ci-required/windows-lane/telemetry/gate.w1-2649634 sweeps=225 gaps=0 source_errors=0 unsupported=6 bytes=717336 overhead_cpu_ms=1850
```

Ancestry scope and cascade checks are repeated before publication. Branch provenance is never a push target. No source rebase, force-push or merge is performed.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-3ym5eums.c3/evidence
