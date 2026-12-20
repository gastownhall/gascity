**Verdict:** **PASS**

# zcode PTY prompt tests on macOS

Evaluated: 2026-12-20T13:01:03.637500+00:00
Bead: ga-42o45563. Review: ga-85rcdcz1. Build/fix: ga-bywkowzp. Tracker: ga-4kwlwn0y.
Reviewed source: d24c2c4142e58d259c19a2dee22443faff095e83.
Gate base: ceb401fc4e48e9f43960a6d7722cd67f6361fde2.
Merge test commit: f2d0dc6c7769f28e7e2abd8571d23051fcbb9614.
DEPLOY_MODE: remote. PUSH_REMOTE: fork. Base branch: main.
The checkout has no docs/PROJECT_MANIFEST.md; this record uses the seven release-gate criteria from the deployer protocol, TESTING.md, and the merged CI workflows.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-85rcdcz1 records reviewer PASS on the resolved source SHA above; no HIGH findings. |
| 2 | Acceptance criteria | PASS | Both changed prompt tests pass by name. Linux retains its original stop/send/starve/thaw sequence; other Unix platforms send normally and keep all lifecycle waits and assertions. The resource ledger changes fixed_sleep from 13 to 12 and its census passed. Native macOS runtime verification follows in the PR. |
| 3 | Tests and required lanes | PASS | Full fresh suite valid; 167870 PASS, 0 FAIL, 630 SKIP result lines. Both owned tests PASS. Policy, format, generated drift, and CI-job accounting below complete. Native Windows is deferred to PR CI. |
| 4 | No unresolved HIGH review findings | PASS | Reviewer reports none blocking; only an informational pre-existing Bash timer-edge limitation. |
| 5 | Clean feature branch | PASS | Reviewed checkout was clean before creating this record; this record is the only deploy addition. An empty post-commit git status is required before publication. Prior role scratch gate files are preserved outside the deploy checkout and restored afterward. |
| 6 | Merge state and build/vet | PASS | Clean merge materialized at the pinned base; full bazel build with nogo passed, 1531 targets. |
| 7 | One feature theme | PASS | One reviewed commit: the zcode PTY test helper and its required resource-census ledger adjustment. Ancestry accepts ga-42o45563 and its build bead ga-bywkowzp; no unrelated commit or internal-doc contamination. |

merge_state: clean (origin/main@ceb401fc4e48)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: ceb401fc4e48e9f43960a6d7722cd67f6361fde2
merge_scratch: /var/tmp/gc-merge-validate.ga-42o45563.N3tx7n
fast_lane: PASS 2026-12-20T12:19:06Z merge_head=f2d0dc6c7769
known_red_precheck: proceed reason=fix-carrying (ga-bywkowzp -> ga-4kwlwn0y)
heavy_mode: none
failure_attribution: none
waiver_ref: none

## Test evidence

Counts are top-level result lines across the retained logs, including repeated cases across phases; they are not a count of distinct tests.

```text
Criterion 3 full-suite evidence (CI-job accounting is recorded below):
test_exec_mode: "remote-exec"
test_cmd_scope: "full-suite"
test_counts: {"PASS":167870,"FAIL":0,"SKIP":630}
test_exec_bep: {"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"class":"remote","floor_gib":25.0,"free_gib":58.62025833129883,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 13335.485
owned_topup: []
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
diff_tests_executed:
  TestIdleSeparatedPromptsStaySeparate PASS (unit-88afabc17a014d82f49d.log)
  TestInterruptMidTurnContinuesTheLoop PASS (unit-88afabc17a014d82f49d.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence/remote/logs
waiver_ref: none
floor_topup: complete, 14/14 jobs exit 0; load: {"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":16.04,"run_max_load":16.75,"run_mean_load":16.32,"run_readings":7,"wait_first_load":36.9,"wait_max_load":36.9,"wait_mean_load":22.62,"wait_readings":21,"read_errors":0}
latency_leg: complete; both budget tests PASS, farm probe clear
skip_inventory: retained in /var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence/execution.json; no diff-owned SKIP; no skipped zcode tests; unrelated platform/configuration/helper skips retained and environment-absence cases topped up by the standard runner.
PUSH_REMOTE=fork: origin read-only dry-run exited 1 (non-fast-forward role ref); no ref was published.
```

skip_justification: Every skipped test is outside the changed zcode test package; zcode has zero SKIPs. Unchanged platform/configuration/subprocess-helper conditions are inventoried in execution.json; every environment-absence package received the standard local top-up. No test target or declared test load was added.

test_cmd entry point: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-42o45563.N3tx7n --base ceb401fc4e48e9f43960a6d7722cd67f6361fde2 --bead-json /var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence

## Policy and generated files

policy_lane: make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback"; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary. Exit 0.
drift_lane: make bazel-sync; git diff --exit-code. Exit 0.
Build/nogo and drift may use cache; the full suite used fresh test results in all five phases.

```text
policy-errors.txt:
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-42o45563.N3tx7n head=f2d0dc6c7769 tree=435f8900dab6 dir=/var/tmp/gc-fresh-tree.OYRZ41 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-42o45563.N3tx7n,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.OYRZ41
LOAD_GATE_SUMMARY threshold=15 waited_seconds=400 wait_timed_out=0 run_start_load=14.67 run_max_load=19.10 run_mean_load=18.21 run_readings=3 wait_first_load=16.43 wait_max_load=17.71 wait_mean_load=16.05 wait_readings=21 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate.ga-42o45563/policy/telemetry/gate.w1-1072848 sweeps=80 gaps=0 source_errors=0 unsupported=6 bytes=275564 overhead_cpu_ms=703
drift-errors.txt:
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-42o45563.N3tx7n head=f2d0dc6c7769 tree=435f8900dab6 dir=/var/tmp/gc-fresh-tree.t8xr0F modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-42o45563.N3tx7n,bazel-out,bazel-testlogs
runner-policy-errors.txt:
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-42o45563.N3tx7n head=f2d0dc6c7769 tree=435f8900dab6 dir=/var/tmp/gc-fresh-tree.fy3iUf modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-42o45563.N3tx7n,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.24 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.24 wait_max_load=14.24 wait_mean_load=14.24 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate.ga-42o45563/acct-runner-policy/telemetry/gate.w1-3655564 sweeps=1 gaps=0 source_errors=0 unsupported=6 bytes=5138 overhead_cpu_ms=34
windows-lane-errors.txt:
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-42o45563.N3tx7n head=f2d0dc6c7769 tree=435f8900dab6 dir=/var/tmp/gc-fresh-tree.c8Ye5R modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-42o45563.N3tx7n,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.31 run_max_load=21.99 run_mean_load=19.12 run_readings=11 wait_first_load=14.31 wait_max_load=14.31 wait_mean_load=14.31 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate.ga-42o45563/acct-windows-lane/telemetry/gate.w1-3690102 sweeps=223 gaps=0 source_errors=0 unsupported=6 bytes=728843 overhead_cpu_ms=2041
c3-errors.txt:
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=15.44 run_max_load=45.82 run_mean_load=27.19 run_readings=58 wait_first_load=15.44 wait_max_load=15.44 wait_mean_load=15.44 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/telemetry/gate.w1-1747104 sweeps=1770 gaps=0 source_errors=0 unsupported=6 bytes=6251116 overhead_cpu_ms=15972
```

Local floor load (this is the required local top-up, separate from the farm execution):
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 16.04
run_max_load: 16.75
run_mean_load: 16.32
run_readings: 7
wait_first_load: 36.9
wait_max_load: 36.9
wait_mean_load: 22.62
wait_readings: 21
read_errors: 0

## CI-required closure

```text
ci_required_closure: python3 $GC_CITY_ROOT/packs/actual/deployer/scripts/ci_required_triggers.py $MERGE_SCRATCH ceb401fc4e48e9f43960a6d7722cd67f6361fde2 d24c2c4142e58d259c19a2dee22443faff095e83 fork; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.
ci_required_accounting:
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained output> python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-gate.ga-42o45563/runner-policy-output.txt
changes | LOCAL-PASS | python3 $GC_CITY_ROOT/packs/actual/deployer/scripts/ci_required_triggers.py $MERGE_SCRATCH ceb401fc4e48e9f43960a6d7722cd67f6361fde2 d24c2c4142e58d259c19a2dee22443faff095e83 fork; exit 0; /var/tmp/gc-gate.ga-42o45563/ci-required-closure.txt
credential-provider-windows | NOT-TRIGGERED | credential_provider filter: no match; tool row retained in ci-required-closure.txt
pack-gate | NOT-TRIGGERED | packs filter: no match; tool row retained in ci-required-closure.txt
windows-lane | LOCAL-PASS | exact run commands in /var/tmp/gc-gate.ga-42o45563/windows-lane.sh; exit 0; /var/tmp/gc-gate.ga-42o45563/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner-policy resolves runner_windows=blacksmith-4vcpu-windows-2025; own native Windows closure proof: /var/tmp/gc-gate.ga-42o45563/windows-native-reach.json
windows_reach: none (windows-lane-test; GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go list -mod=readonly -test -deps over both native lists and the explicit herdr step: 97 module packages; changed Go test is excluded, resource ledger is outside that closure).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no windows-tagged diff-owned test)
mac_runtime: PR must carry needs-mac; both owned tests must pass by name in Mac / make test and Mac / test-cover. Linux does not supply native macOS runtime evidence.
```

The windows-lane commands ran in a fresh view, one job at a time:

```bash
#!/usr/bin/env bash
set -euo pipefail
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
(
  cd tools/nogo
  GOOS=windows go build ./analyzers/...
  GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
)
GOOS=darwin go build ./...
GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

Merge requires CI / required and the deferred native Windows job to pass on the current PR head. Apply needs-mac and inspect both owned test results in Mac / make test and Mac / test-cover; native macOS execution has not been claimed here.

## Retained execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence/remote","gate_base":"ceb401fc4e48e9f43960a6d7722cd67f6361fde2","gate_head":"d24c2c4142e58d259c19a2dee22443faff095e83","admission":{"class":"remote","floor_gib":25.0,"free_gib":58.62025833129883,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"ceb401fc4e48e9f43960a6d7722cd67f6361fde2","head":"d24c2c4142e58d259c19a2dee22443faff095e83","merge":"f2d0dc6c7769f28e7e2abd8571d23051fcbb9614","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"a3505b276efcc189d9eeb99bac66ffb909e78f22ed254e040d709d248727e78b"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13335.485,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":77.102,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=56.79 load5=61.26 load15=29.91 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=48.06 load5=59.24 load15=29.59 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=48.06 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 36.56 55.89 29.12 8/1033 40963"],"window":{"readings":8,"max_load1":"48.06","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43739}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":16.04,"run_max_load":16.75,"run_mean_load":16.32,"run_readings":7,"wait_first_load":36.9,"wait_max_load":36.9,"wait_mean_load":22.62,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":219992}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":167870,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestIdleSeparatedPromptsStaySeparate PASS (unit-88afabc17a014d82f49d.log)\n  TestInterruptMidTurnContinuesTheLoop PASS (unit-88afabc17a014d82f49d.log)\nGATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name\n"}
```

Full execution.json retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence/execution.json; SHA256 a977f482805cd21158d16738c758c75e922a5590d3a01b39fc95654ecba31342.
Full native-Windows reach retained: 128 lines; /var/tmp/gc-gate.ga-42o45563/windows-native-reach.json; SHA256 9ac5df3802b8ad5b75ae3b08820f0813933809697fcd4e6fbf69546eb8738ecf.
Full CI closure retained: 17 lines; /var/tmp/gc-gate.ga-42o45563/ci-required-closure.txt; SHA256 cab782e7b89799b414dfcb687ac0eaa09b2126cfd013cd703e23982c703ea2bf.

test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence/remote/logs
Per-job logs are retained; no log directory is deleted by this gate.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-42o45563.c3/evidence
