# Ready type exclusion contract release gate

**Verdict:** **PASS**

Deploy bead: ga-3e73b19e. Build: ga-tzh9bl. Review: ga-9pksau9i.
Reviewed source: `2c55e35fa501cb21c5cdbdbe53f516891fe78278`; provenance `builder/ga-tzh9bl`.
Gate base: `ceb401fc4e48e9f43960a6d7722cd67f6361fde2` (`origin/main`); merge head: `7796f000e5a691e0c54c4af7d315bede3b5bbdd8`; tree: `664258ff58eaed566b3b46856023366902ca2eb7`.
Deploy mode: remote; push remote: fork. One source commit, two files, +54/-2.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Review ga-9pksau9i records PASS on the exact resolved source SHA; no carryover or reviewer-added commit. |
| 2 | PASS | Comment describes the bd/gc exclusion divergence. New ReadyNativeTypeExclusion subtest creates the twelve original types and verifies exactly the five gc-only returned types. It and TestBdBasicCRUD PASS in both bd 1.4.0 contract cells. Existing Bazel cells and advisory contract-radar invoke this test. deps.env/go.mod/go.sum unchanged. |
| 3 | PASS | Fresh full-scope remote chain, required split-strict, all 14 native floor groups and by-name read verified. Required-job accounting below is complete; native Windows jobs await PR CI. |
| 4 | PASS | No unresolved HIGH, blocker or major finding in the review. The reviewer records only a P4 empty-ID guard observation. |
| 5 | PASS | Isolated deploy branch contains the reviewed source plus this record only; commit requires an empty tracked/untracked status. The 23 inherited scratch reports are preserved separately and restored after handoff. |
| 6 | PASS | Clean merge result built/vetted with strict-remote bazel build //..., exit 0 (1531 targets). Scratch created with hooks disabled; no rebase. |
| 7 | PASS | One theme: external bd ready compatibility coverage and its explanatory comment. Ancestry guard accepts ga-3e73b19e and its confirmed build ga-tzh9bl; no stack/cascade. |

merge_state: clean (origin/main@ceb401fc4e48e9f43960a6d7722cd67f6361fde2)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: ceb401fc4e48e9f43960a6d7722cd67f6361fde2

Criterion 2 uses the current executable external CLI contract in test/acceptance, which is selected by test-bd-cli-contract and advisory-probes.yml. The task's older suggested internal/beads/contract location holds domain contract code. Non-blocking comment drift: the test comment says twelve types; main has since added stalled-bead-episode as a thirteenth. This test verifies the original seven/five subset named by the task.

criterion6_command: gate-step-run.py through isolated-test-run.sh --bead ga-3e73b19e -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0; /var/tmp/gc-gate-ga-3e73b19e.mz1YvIeG/c6-output.txt

## Test evidence

test_cmd: gate-detached-run.sh -> gate-criterion3.sh, base/source above; unit make -k check, acceptance, integration-packages, integration-full, integration-latency, required split-strict and native floor. Exact phase flags:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_exec_bep: unit452 + acceptance26 + integration-packages98 + integration-full17 + latency1 = 594 fresh remote attempt-1 results; cached=0, other_strategy=0, retried=0, every window valid. Split-strict separately adds 30 fresh remote results.
test_counts: 167873 PASS, 0 FAIL, 630 SKIP top-level lines (raw occurrence counts across 608 retained logs).
diff_tests_executed: TestBdBasicCRUD PASS in both contract-cell logs; ReadyNativeTypeExclusion PASS in each, 4.40s/4.43s. Kept-log reader: one owned test verified by name; no owned SKIP/FAIL.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/evidence/remote/logs
platform_lane_log: n/a (no Windows-only owned tests)
heavy_mode: none
ci_lane_run: n/a (no CI-config diff)
waiver_ref: none
failure_attribution: none
owned_topup: []
floor_topup: complete; all 14 steps exit0, including native packages, Darwin compile and runner self-tests; remote slot released before floor.
latency_leg: both budget tests PASS, attempt1, clear probe after30s wait, max load1 45.65 below50.
skip_inventory: 511 other / 103 environment-absence inventory rows; raw top-level count above. Every 319 unique source site is UNCHANGED (line_in_hunk=no), with no shared/helper hunks in this diff. The 14 acceptance skips match retained results on this exact pinned base and exact filter; that comparison is a retained baseline, not a new test run. Remaining skips are existing platform/provider/placeholder/helper or optional-environment cases. Nothing skipped belongs to the changed test; environment-absence cases received native top-ups. Pack-live coverage also runs in the separate job below.

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 11.78
run_max_load: 13.53
run_mean_load: 12.9
run_readings: 7
The load fields are the native floor's; farm phases have their own probe/admission evidence. C6: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc.

## Policy, drift and CI-required accounting

fast_lane: PASS before full-suite launch. In independent fresh views: make lint with --keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback, bazel test --config=remote-exec --noremote_local_fallback //:go_format_test, and make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary all exit0.
policy_lane: PASS
policy_attribution: none
drift_lane: make bazel-sync; git diff --exit-code; no untracked files — PASS.
known_red_precheck: proceed; check-routed-test-rows is green on this tree (stale tracker ga-1ptv4jey).

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-3e73b19e.JTW2Vx head=7796f000e5a6 tree=664258ff58ea dir=/var/tmp/gc-fresh-tree.DHRFas modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-3e73b19e.JTW2Vx,bazel-out,bazel-testlogs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=420 wait_timed_out=0 run_start_load=14.99 run_max_load=16.92 run_mean_load=16.81 run_readings=2 wait_first_load=33.04 wait_max_load=33.04 wait_mean_load=21.91 wait_readings=22 read_errors=0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=80 wait_timed_out=0 run_start_load=14.77 run_max_load=14.62 run_mean_load=14.62 run_readings=1 wait_first_load=16.89 wait_max_load=16.89 wait_mean_load=15.88 wait_readings=5 read_errors=0
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-3e73b19e.JTW2Vx head=7796f000e5a6 tree=664258ff58ea dir=/var/tmp/gc-fresh-tree.WCX1gp modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-3e73b19e.JTW2Vx,bazel-out,bazel-testlogs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.53 run_max_load=14.15 run_mean_load=14.15 run_readings=1 wait_first_load=14.53 wait_max_load=14.53 wait_mean_load=14.53 wait_readings=1 read_errors=0
```

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-3e73b19e.JTW2Vx ceb401fc4e48e9f43960a6d7722cd67f6361fde2 2c55e35fa501cb21c5cdbdbe53f516891fe78278 fork; ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs, check is an aggregator.

ci_required_accounting: all 6 LEAF jobs below, four LOCAL-PASS and two DEFERRED-TO-PR-CI.

| Job | Status | Command / evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=temp python3 .github/workflows/scripts/runner_policy.py; exit0; /var/tmp/gc-gate-ga-3e73b19e.mz1YvIeG/ci-runner-policy-output.txt |
| changes | LOCAL-PASS | ci_required_triggers.py command above; shared filter MATCH, suite_mode full; /var/tmp/gc-gate-ga-3e73b19e.mz1YvIeG/ci-required-closure.txt |
| windows-lane | LOCAL-PASS | Exact windows-lane.sh commands below, exit0; /var/tmp/gc-gate-ga-3e73b19e.mz1YvIeG/ci-windows-lane-output.txt |
| pack-gate | LOCAL-PASS | scripts/update-bundled-gastown-pack --check, then GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live, CI's retry loops; exit0; /var/tmp/gc-gate-ga-3e73b19e.mz1YvIeG/ci-pack-gate-output.txt |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; windows_reach.sh exit0, no changed input in its Windows closure. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Same native Windows runner. Its own 97-package Windows/cgo0 import closure reaches comment-only internal/beads/beads.go; external CLI test file is outside its inputs. Cross-compilation passes, native execution awaits PR CI. |

windows_reach: credential-provider-windows=none; windows-lane-test=internal/beads/beads.go (comment only), own closure retained.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none (live registry network probe exit0)
A merge requires CI / required and both deferred native Windows jobs to succeed on the current PR head.

Exact Windows lane (CI job, compile/link checks only):
```bash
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

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/evidence/remote","gate_base":"ceb401fc4e48e9f43960a6d7722cd67f6361fde2","gate_head":"2c55e35fa501cb21c5cdbdbe53f516891fe78278","admission":{"class":"remote","floor_gib":25.0,"free_gib":54.32152557373047,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"ceb401fc4e48e9f43960a6d7722cd67f6361fde2","head":"2c55e35fa501cb21c5cdbdbe53f516891fe78278","merge":"7796f000e5a691e0c54c4af7d315bede3b5bbdd8","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"51400b81125911113ba948fa8acd27e45679e3c193a3b51392bc623d0e309800"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches internal/beads/beads.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1485.184},"farm_test_seconds":15739.161,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":94.115,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=75.33 load5=93.38 load15=49.42 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=30s load1=45.65 load5=84.45 load15=47.85 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=45.65 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.80 78.07 46.71 11/989 41544"],"window":{"readings":8,"max_load1":"45.65","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43740}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":11.78,"run_max_load":13.53,"run_mean_load":12.9,"run_readings":7,"wait_first_load":11.78,"wait_max_load":11.78,"wait_mean_load":11.78,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":220093}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":167873,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestBdBasicCRUD PASS (unit-09466829de2c66713eb9.log, unit-b72e51c7b1126c945386.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

Full skip inventory retained: 4924 lines; /var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/skip-inventory.json; SHA256 476b46f8643f1599782fd9118522f15277a8b6ebc45b62f6db5d6e15bbfabc32.
Full native floor steps retained: 1118 lines; /var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/floor-topup-steps.json; SHA256 9395254be5dd280ac0c77be4856da2c2cc075176b4267bc399dd0ea4b35898fd.
Full execution.json retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/evidence/execution.json; SHA256 98e19268ba43661364ab2a4a7586a590f9ed0d78e32cf23e7351993d2cc76031.
Full skip-site proofs retained: 319 lines; /var/tmp/gc-gate-ga-3e73b19e.mz1YvIeG/skip-site-proofs.txt; SHA256 09dacd3e5af35e089a55deb3fee47d4afa60db21104411b3696d29688e866e85.
Full acceptance skip comparison retained: 15 lines; /var/tmp/gc-gate-ga-3e73b19e.mz1YvIeG/acceptance-skip-compare.txt; SHA256 86f4ff58ae35c0a34f7374e0eb5b87aa9c76b8a602e099c10b14409861ba24f8.
Full retained base skip evidence retained: 214 lines; /var/tmp/gc-gate-ga-3e73b19e.mz1YvIeG/retained-base-acceptance-skips.log; SHA256 10986cca99d0204d12edd2b94324c1e8ef72fdf07691c739cc489fd081107048.
Full contract-cell digests retained: 24 lines; /var/tmp/gc-gate-ga-3e73b19e.mz1YvIeG/ready-contract-proof.json; SHA256 025bdc0a941adbdd6c9210aac5e682f583717a0473126c12c17b4aca5226dfd2.
Full native Windows reach retained: 130 lines; /var/tmp/gc-gate-ga-3e73b19e.mz1YvIeG/windows-native-reach.json; SHA256 5d1ad898ef087e0c011de49ea49be7553fea6177839a4f2bc36702c86c750280.

ci-runner-policy isolation/load:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-3e73b19e.JTW2Vx head=7796f000e5a6 tree=664258ff58ea dir=/var/tmp/gc-fresh-tree.WZn2zr modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-3e73b19e.JTW2Vx,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.47 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.47 wait_max_load=10.47 wait_mean_load=10.47 wait_readings=1 read_errors=0
```

ci-windows-lane isolation/load:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-3e73b19e.JTW2Vx head=7796f000e5a6 tree=664258ff58ea dir=/var/tmp/gc-fresh-tree.wWM0dX modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-3e73b19e.JTW2Vx,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.79 run_max_load=26.27 run_mean_load=19.98 run_readings=12 wait_first_load=12.79 wait_max_load=12.79 wait_mean_load=12.79 wait_readings=1 read_errors=0
```

ci-pack-gate isolation/load:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-3e73b19e.JTW2Vx head=7796f000e5a6 tree=664258ff58ea dir=/var/tmp/gc-fresh-tree.0uoysW modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-3e73b19e.JTW2Vx,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=580 wait_timed_out=0 run_start_load=14.61 run_max_load=16.07 run_mean_load=15.06 run_readings=7 wait_first_load=22.76 wait_max_load=22.76 wait_mean_load=18.67 wait_readings=30 read_errors=0
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-3e73b19e.c3/evidence
