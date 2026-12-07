# OpenAPI client base-spec symlink guard release gate

**Verdict:** **PASS**

Deploy bead: ga-7hduetco. Build: ga-xr55kz. Review: ga-aw13aeq6.
Recorded: 2026-12-01T15:45:22.757014+00:00
Reviewed source: 52dd091f7676140dc50ac9beaa361d6d3fa4ee3b
gate_base: c157b0e61e49062f8b6eceebae5720d9af2aed1b
merge_head: d81b1e3b354f79442c11fa6b7f5b0a7378c9358d
merge_state: clean (origin/main@c157b0e61e49062f8b6eceebae5720d9af2aed1b)
gate_base_kind: current-tip
merge_validation: merged result built and vetted here; no rebase performed
DEPLOY_MODE: remote; BASE_BRANCH: main; PUSH_REMOTE: fork

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — ga-aw13aeq6 records PASS for the exact resolved reviewed source above, including style, security and specification findings. |
| 2 | Acceptance criteria met | PASS — the exact historical symlink rule fails the intended assertion; the current copy rule passes. The reviewed diff is one test file, +14/-0, with no production, BUILD or census change. |
| 3 | Tests and required-job accounting | PASS — complete forced remote suite, clear-probe latency leg, all 16 local floor steps, and the Windows/Darwin compilation job exited 0. Native Windows execution is explicitly deferred to PR CI. |
| 4 | No unresolved HIGH review finding | PASS — reviewer reports none. |
| 5 | Final branch clean | PASS — worktree was clean before this sole gate-record addition; publication verifies the committed branch is clean before pushing. |
| 6 | Merge state and build/vet | PASS — clean merge on the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... completed, including nogo vet/lint (1505 targets). |
| 7 | Single feature theme | PASS — one regression guard for the client-supplied OpenAPI base-spec repository rule. |

```text
criterion2_mutation: exact historical rule 10255e4173665a3259101329f99ff756bd655444; focused Bazel exit 3 at the intended symlink assertion, then current rule exit 0 with named PASS. Mutation and restoration occurred only in a fresh disposable view.
criterion2_command: bazel test --config=remote-exec --noremote_local_fallback //scripts:scripts_test --test_filter=^TestOpenAPIBreakingBaseSpecDoesNotSymlinkClientFile$ --test_sharding_strategy=disabled --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all (focused acceptance proof, not suite evidence)
build_vet: bazel build --config=remote-exec --noremote_local_fallback //...; exit 0; 78.915s; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.c6/units/gate.w1.stderr.log
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; PASS
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; PASS
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback", then git diff --exit-code; PASS (no drift)
lane_isolation: every format/lint/drift lane used fresh-tree-run.sh and gate-base.sh run; FRESH_TREE_RECORD and GATE_BASE_RECORD lines retained in the fast-lane logs.
fast_lane: PASS 2026-12-01T14:33:21Z merge_head=d81b1e3b354f; completed before the suite was launched.
known_red_precheck: proceed nothing-known-red; check-routed-test-rows passed. Tracker ga-1ptv4jey may be stale; no hold added.
heavy_mode: none (heavy-composite-gate.sh classify)
test_runner: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.8oXga3 --base c157b0e61e49062f8b6eceebae5720d9af2aed1b --bead-json /var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence; GC_GATE_REMOTE_ENABLED=1 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3; exit 0
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote/logs
test_counts: PASS=160560 FAIL=0 SKIP=618 (top-level result lines summed per job, not unique tests)
diff_tests_executed:
  TestOpenAPIBreakingBaseSpecDoesNotSymlinkClientFile PASS (unit-db0feb4ad70da6248282.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
skip_justification: no diff-owned SKIP. The static added test reports PASS. All environment-absence cases selected by the runner were retried in the 16-step native floor; every step exited 0. Remaining unchanged tests require opt-in live sessions/replay data, an attached tmux session, optional br, or other inventoried platform/fixture conditions; this test-only guard cannot affect those paths.
native_floor_skips: 14 top-level lines: 4 attached-tmux binding tests, 7 opt-in live-herdr tests, 2 replay/simulation-data tests, and 1 optional-br conformance test.
failure_attribution: none (no failed test or policy lane)
waiver_ref: none (gascity has no waiver path)
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8oXga3 head=d81b1e3b354f tree=cc629046bb81 dir=/var/tmp/gc-fresh-tree.FRgViB modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.8oXga3,bazel-out
GATE_BASE_RECORD base=c157b0e61e49062f8b6eceebae5720d9af2aed1b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.FRgViB
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8oXga3 head=d81b1e3b354f tree=cc629046bb81 dir=/var/tmp/gc-fresh-tree.G6hkhw modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.8oXga3,bazel-out
GATE_BASE_RECORD base=c157b0e61e49062f8b6eceebae5720d9af2aed1b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.G6hkhw
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8oXga3 head=d81b1e3b354f tree=cc629046bb81 dir=/var/tmp/gc-fresh-tree.R6ZqD6 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.8oXga3,bazel-out
GATE_BASE_RECORD base=c157b0e61e49062f8b6eceebae5720d9af2aed1b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.R6ZqD6
ci_windows_lane_FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8oXga3 head=d81b1e3b354f tree=cc629046bb81 dir=/var/tmp/gc-fresh-tree.FAdJF7 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.8oXga3,bazel-out
ci_windows_lane_LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=26.80 run_max_load=29.02 run_mean_load=28.13 run_readings=4 wait_first_load=58.42 wait_max_load=85.58 wait_mean_load=65.19 wait_readings=61 read_errors=0
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 41.59
run_max_load: 48.66
run_mean_load: 45.23
run_readings: 13
latency_leg: measured under clear farm probe; both budget tests PASS; remote slot released before the local floor.
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.8oXga3 c157b0e61e49062f8b6eceebae5720d9af2aed1b 52dd091f7676140dc50ac9beaa361d6d3fa4ee3b fork; exit 0; 6 LEAF jobs.
ci_required_workflow_blob: 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1
ci_required_accounting:
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained output> python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.ci-required/runner-policy.outputs
- changes | LOCAL-PASS | ci_required_triggers.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.ci-required/closure.txt
- credential-provider-windows | NOT-TRIGGERED | credential_provider filter: no match; closure tool row retained.
- pack-gate | NOT-TRIGGERED | packs filter: no match; closure tool row retained.
- windows-lane | LOCAL-PASS | exact merged workflow run commands (Windows allowlist build/test compile, nogo Windows compile, all-package Darwin build/test compile), fresh-tree/load-gate/isolation wrappers, detached service; exit 0; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.ci-required/windows-lane.output.txt
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | resolved runner blacksmith-4vcpu-windows-2025; no changed file in the native job test-binary import closure.
windows_native_reach: none; GOOS=windows GOARCH=amd64 go list -mod=readonly -test -deps over .github/windows-lane/test.txt, compared with the pinned diff; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.ci-required/windows-native-reach.txt
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
docs/PROJECT_MANIFEST.md is absent from this checkout and its history; release criteria use the supplied release-gate-criteria protocol plus canonical TESTING.md and the actual merged CI workflow.
```

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote","gate_base":"c157b0e61e49062f8b6eceebae5720d9af2aed1b","gate_head":"52dd091f7676140dc50ac9beaa361d6d3fa4ee3b","admission":{"class":"remote","floor_gib":25.0,"free_gib":72.51238250732422,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"c157b0e61e49062f8b6eceebae5720d9af2aed1b","head":"52dd091f7676140dc50ac9beaa361d6d3fa4ee3b","merge":"d81b1e3b354f79442c11fa6b7f5b0a7378c9358d","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"05641c623291e108ecd5297d313a50ad37d61007acc4681c386871ab1aae599c"},"test_exec_bep":{"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":14768.52,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":80.18,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=47.68 load5=85.20 load15=50.89 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=10 max_load1=47.68 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.59 77.71 49.49 18/1019 56731"],"window":{"readings":10,"max_load1":"47.68","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":41.59,"run_max_load":48.66,"run_mean_load":45.23,"run_readings":13,"wait_first_load":77.84,"wait_max_load":77.84,"wait_mean_load":65.19,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216208}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":160560,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestOpenAPIBreakingBaseSpecDoesNotSymlinkClientFile PASS (unit-db0feb4ad70da6248282.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

Full execution.json retained: 6083 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/execution.json; SHA256 939972eb1adc13412782f4e885d01f9152453c0ac2d5915deb2925b10e0a1f5a.
Full skip inventory retained: 4834 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote/skip-inventory.json; SHA256 72554fd7f175cda89149215a0bf3e50cbe20e364569ca6b4324d85362028b1bf.
Full floor steps and load measurements retained: 1074 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote/floor-topup.json; SHA256 6a76bf92edaebcdd02bbd7d94ea261d30c12e576827e3a4e13b442382e986da9.
Full latency evidence retained: 62 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote/latency-leg.json; SHA256 1e5ca6d2e4e7f36c366500136c81d168a8da81ba95d9839de4f474f7d5b6465d.
Full diff-owned by-name evidence retained: 7 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence/remote/by-name.txt; SHA256 345cb49b62c5c3f59149c91ffdb3ba238a40d275786eb5726e84a32a1138dc26.
Full required-job closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.ci-required/closure.txt; SHA256 532030485986d79791638c8c20b2d3165af7d4b8f25e43142b92b92bfdc885ca.
Full Windows/Darwin job output retained: 358 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.ci-required/windows-lane.output.txt; SHA256 c58f9c444330605c276b364fea147e6d1781a0fbf34e80a54c36d5afb6fa80e2.
Full Windows/Darwin exact run commands retained: 14 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.ci-required/windows-lane.sh; SHA256 80491ffb28198f6f23a70b87bc018bb1c2f2c97ae0a1aa4b10994bac82691be9.
Full native Windows reach computation retained: 15 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.ci-required/windows-native-reach.sh; SHA256 987917319f84183f16373958eacc010d97a9c7885a7e708902bee900beaa1614.
Full fast-lane stdout retained: 16 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.fast/units/gate.w1.stdout.log; SHA256 0554468dcbf03a329a8c015b37267544174e28e798d2edcb2a8ac50f02d65e59.
Full fast-lane isolation/base evidence retained: 204 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.fast/units/gate.w1.stderr.log; SHA256 d498ff8f7fa46f088310d7d622fd530a9ce267a3427f2428064cdcc1e4c14ea4.
Full mutation proof retained: 50 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.acceptance/mutation.log; SHA256 01c35ced9adf6388ca14429f63947d1158ee5b5c820559d9ce295e4a691b96d5.
Full current-rule acceptance proof retained: 27 lines; /var/tmp/gc-heavy-gate/runs/ga-7hduetco.acceptance/current.log; SHA256 5c465dc707a4c2dafd39d0551d489df50ca77aa147e96e73fd62f5e175aef381.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-7hduetco.c3/evidence
