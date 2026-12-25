# Workflow delete-source rig scope release gate

**Verdict:** **PASS**

deploy_bead: ga-58zxd953
build_bead: ga-grk7rk
review_bead: ga-19iu208y
run_utc: 2026-12-20T21:50:02.957538+00:00
deploy_mode: remote
base_ref: origin/main
push_remote: fork
reviewed_commit: a0fcb16f6b8c551c2a461fca9ee87dc599db554f
gate_base: 9441a5423865dde5ae58aea8a8e8747e8a48265e
gate_merge_head: 6dfd0ac6a8f2bafb15398d5f738fd9355d9e413e
gate_base_kind: current-tip
merge_state: clean (origin/main@9441a5423865dde5ae58aea8a8e8747e8a48265e)
merge_validation: merge result built and vetted here; Gas City merge-group CI validates the result again at merge time.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Review ga-19iu208y records verdict pass for the exact reviewed commit. No carryover or reviewer-added commit is used. |
| 2 | Acceptance criteria met | PASS | A rig-selected operation keeps the binding live row and retained source metadata intact, and uses the selected rig lock. The new regression and existing rig-resident and city-selector cases passed in the full unit run. |
| 3 | Tests pass | PASS | Full-suite execution exited 0; criterion3_valid=true. All five farm phases, the required split-strict lane and all 14 local coverage steps passed. |
| 4 | No high-severity review findings open | PASS | Review ga-19iu208y reports no blocking style, security or specification findings. |
| 5 | Final branch clean | PASS | Isolated source branch was clean before adding this record. Existing role-worktree gate artifacts were preserved outside the checkout. Publication requires a clean status after committing this record. |
| 6 | Merge state recorded; merged result builds/vets | PASS | Clean merge at the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... exited 0, including nogo; 1,531 targets, 209.528 seconds. |
| 7 | Single feature theme | PASS | Two commits implement and test the workflow delete-source rig write/lock scope boundary; only cmd/gc/cmd_convoy_dispatch.go and its test file change before this record. |

## Acceptance evidence

- TestWorkflowDeleteSourceKeepsARigSelectorOutOfTheCityScopeForABindingOwnedSource: PASS in unit and integration-packages; checks both source rows and distinguishes rig/city locks.
- TestWorkflowDeleteSourceClearsTheRigsCopyForARigSelector: PASS in the full unit run.
- TestWorkflowDeleteSourceClearsTheOwningCopyForACitySelector: PASS in the full unit run.
- Ancestry scope guard passed for ga-58zxd953 and its confirmed build bead ga-grk7rk. No stack or cascade claim is used.

## Test evidence

heavy_mode: none
test_cmd_scope: full-suite
test_exec_mode: remote-exec
criterion3_valid: true
waiver_ref: none
failure_attribution: none (zero failures)
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-only diff-owned test)
owned_topup: [] (the owned test passed in the full farm phases)
farm_test_seconds: 15150.287
criterion3_run: /var/tmp/gc-gate.ga-58zxd953.NKcTls/c3
test_log_dir: /var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/logs

Launch: gate-detached-run.sh -> gate-criterion3.sh with the recorded merge scratch, pinned base, bead JSON and diff-owned.txt; GC_GATE_REMOTE_ENABLED=1, GC_GATE_DELTA=shadow. Delta selection was full (no prior gated PR).

Exact per-phase flags from the runner:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

Full unit lane: make -k check. Acceptance, integration-packages and integration-full use the runner’s full Bazel phase targets. The isolated integration-latency lane uses the shipped latency-test list. The required split-strict lane ran both workflow targets across 30 shards and the workflow verdict step exited 0.

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/logs logs=608 logs_with_results=536
test_counts: PASS=167880 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed:
  TestWorkflowDeleteSourceKeepsARigSelectorOutOfTheCityScopeForABindingOwnedSource PASS (integration-packages-074fc6c34a1fb2577127.log, unit-10cc7795c0ec199a5530.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
```

skip_justification: All skipped tests are outside the added regression. The touched test file has only the added test hunk and no shared/helper hunks; its skipped neighbour reports UNCHANGED at cmd/gc/cmd_convoy_dispatch_test.go:4385. All 322 distinct Go source sites in the farm skip inventory were independently checked as UNCHANGED. The 30 basename-ambiguous inventory rows resolve to the unchanged runFencedInputTests helper. No skip condition changed. The inventory retains each printed reason (platform, subprocess helper, fast-unit/process-only or optional capability); environment-absence coverage was rerun locally in all 14 required steps, each exit 0. Non-owned top-up skips remain inventoried; none substitutes for the owned test’s PASS.

## Fast lane

policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" -> exit 0.
format_lane: isolated-test-run.sh --bead ga-58zxd953 -- bazel test --config=remote-exec --noremote_local_fallback //:go_format_test -> exit 0.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code -> exit 0.
policy_attribution: none
known_red_precheck: proceed reason=nothing-known-red; check-routed-test-rows passed on this merge tree.

Every fast-lane job used a separate fresh-tree-run view. The base pin was supplied by gate-base.sh run for lint. The suite scratch stayed unchanged.
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-58zxd953.NnnI0z head=6dfd0ac6a8f2 tree=b4aedbb2234e dir=/var/tmp/gc-fresh-tree.2dBotm modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-58zxd953.NnnI0z,bazel-out
GATE_BASE_RECORD base=9441a5423865dde5ae58aea8a8e8747e8a48265e knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.2dBotm
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-58zxd953.NnnI0z head=6dfd0ac6a8f2 tree=b4aedbb2234e dir=/var/tmp/gc-fresh-tree.omXIi4 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-58zxd953.NnnI0z,bazel-out
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-58zxd953.NnnI0z head=6dfd0ac6a8f2 tree=b4aedbb2234e dir=/var/tmp/gc-fresh-tree.wZruEC modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-58zxd953.NnnI0z,bazel-out
```

## Load and environment

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 19.15
run_max_load: 23.03
run_mean_load: 14.19
run_readings: 45
The outer command is class=remote and does not wait on host load. Its local floor independently waited for threshold 15 and started at 10.81; maximum 14.96, mean 13.78, 8 readings, wait 0 seconds, no timeout.
The latency lane measured both budget tests on attempt 1 after a clear farm probe; wait 10 seconds, maximum load1 47.88 below threshold 50.
The isolation wrapper selected the pinned bd v1.4.0 binary with ref_check=match. Gas City has no testcontainers dependency; native bd/Dolt coverage was exercised by the local floor.

## CI-required accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-58zxd953.NnnI0z 9441a5423865dde5ae58aea8a8e8747e8a48265e a0fcb16f6b8c551c2a461fca9ee87dc599db554f fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained output> python3 .github/workflows/scripts/runner_policy.py; exit 0. |
| changes | LOCAL-PASS | CI closure tool exit 0; packs, credential_provider and shared filters do not match. |
| credential-provider-windows | NOT-TRIGGERED | Closure row: credential_provider filter false. |
| pack-gate | NOT-TRIGGERED | Closure row: packs filter false. |
| windows-lane | LOCAL-PASS | The job’s own four Windows/macOS build and test-compilation steps ran in an isolated fresh view through load-gate-run.sh and isolated-test-run.sh; exit 0. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Its runner resolves to blacksmith-4vcpu-windows-2025. The Windows native test package closure has 92 module directories; neither changed cmd/gc file is in that closure. |

windows_reach.windows-lane-test: none (computed from both native package lists, GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go list -test -deps).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

The gate PASS authorizes PR opening. Merge still requires CI / required green on the current head and success for the deferred native Windows job.

Cross-compile job commands:

```bash
#!/usr/bin/env bash
set -euo pipefail
GATE_REPO=$PWD
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
cd tools/nogo
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
cd "$GATE_REPO"
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote","gate_base":"9441a5423865dde5ae58aea8a8e8747e8a48265e","gate_head":"a0fcb16f6b8c551c2a461fca9ee87dc599db554f","admission":{"class":"remote","floor_gib":25.0,"free_gib":55.676185607910156,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"9441a5423865dde5ae58aea8a8e8747e8a48265e","head":"a0fcb16f6b8c551c2a461fca9ee87dc599db554f","merge":"6dfd0ac6a8f2bafb15398d5f738fd9355d9e413e","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"524fed7936655b227bb4426373791183fbf607a67d7524e417580143a4890be8"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/cmd_convoy_dispatch.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1606.23},"farm_test_seconds":15150.287,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":49.098,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=56.58 load5=66.30 load15=36.49 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=47.88 load5=64.12 load15=36.10 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=47.88 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 37.72 60.74 35.58 9/1001 40962"],"window":{"readings":5,"max_load1":"47.88","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43271}},"log_dir":"/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":10.81,"run_max_load":14.96,"run_mean_load":13.78,"run_readings":8,"wait_first_load":10.81,"wait_max_load":10.81,"wait_mean_load":10.81,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":217637}}},"test_cmd":["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"],"test_counts":{"PASS":167880,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestWorkflowDeleteSourceKeepsARigSelectorOutOfTheCityScopeForABindingOwnedSource PASS (integration-packages-074fc6c34a1fb2577127.log, unit-10cc7795c0ec199a5530.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

## Retained proof

Full execution record retained: 6245 lines; /var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/execution.json; SHA256 0ecefcc1ad5b3b346440ba627e095aec68350fde6cf26e06bf8f31e275470aea.
Full skip inventory retained: 4914 lines; /var/tmp/gc-gate.ga-58zxd953.NKcTls/c3/evidence/remote/skip-inventory.json; SHA256 69ea6892f454273cabb59c0f380e5a394d93eac90013c927a3ff5efe66d89ab1.
Full skip-site proofs retained: 323 lines; /var/tmp/gc-gate.ga-58zxd953.NKcTls/skip-site-proofs.txt; SHA256 d3fe24feac155b61532267a35849f2e89741c625b96d21c02c4c1142643d01ed.
Full diff-owned explanation retained: 234 lines; /var/tmp/gc-gate.ga-58zxd953.NKcTls/diff-owned-explain.txt; SHA256 6ecbe3853800ede8725b6a1644922fec64a2d5f26cfd7febef1e3e94d94490c4.
Full full-suite by-name results retained: 7 lines; /var/tmp/gc-gate.ga-58zxd953.NKcTls/final-by-name.txt; SHA256 4d72981e03a2ee17a5a5a694f021dfda46aa666658e4e8e70d3789a4773c505b.
Full CI closure retained: 17 lines; /var/tmp/gc-gate.ga-58zxd953.NKcTls/ci-required/closure.txt; SHA256 2621fc4c361703d15259855a581b390577b8978db3ae3b92675d2879d1ce4e38.
Full cross-compile job output retained: 531 lines; /var/tmp/gc-gate.ga-58zxd953.NKcTls/ci-required/windows-lane-complete.txt; SHA256 11bd7495d0dda1535ce3b4a5632738133cd0890104da2bca32617c44505a5685.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-58zxd953.c3/evidence
