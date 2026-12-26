# Loopback fixture twin ownership release gate

**Verdict:** **PASS**

Evaluated 2026-12-11T07:36:24.747246+00:00. Deploy bead ga-8dq8u215; build ga-bds6lca0; review ga-3ko5yddy.
Reviewed commit: aaf0d4cba9a92a80ec43ae23e6db27fe46558d23 (resolved with git). Branch: deploy/ga-8dq8u215-gate.
Tested merge: aaa92e41806aadaa992117ea258b9d1eecd57a2a; gate_base: cc0a2a5e3f4ea32007e1cd10bc0fc7de00c88499.
Publication main observed later: f96e0118057220dde080ae993b618faaa2df35b9; no rebase or source change.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-3ko5yddy explicitly approves the exact reviewed commit. No carryover or reviewer-added commit. |
| 2 | Acceptance met | PASS | The candidate fixture obtains its own plain IPv6 blocker, retains foreign-held IPv4 candidates until cleanup, and bounds retries. All four owned tests passed independently by name. The build bead has no separate acceptance field. |
| 3 | Tests and required lanes | PASS | Full canonical five-phase run, required split-strict, native floor, skip evidence, policy/drift, and all six CI-required leaf accounts below. No failed or skipped owned test; no waiver. |
| 4 | No unresolved HIGH review findings | PASS | Review PASS; no blocking finding. Reviewer explicitly classifies F1 as non-blocking and F2 as minor/pre-existing; both remain disclosed below. |
| 5 | Branch clean | PASS | Empty git status verified at 2026-12-11T07:34:41.843201+00:00, before adding this record. Publication also requires a clean post-commit check. |
| 6 | Merge state and build/vet | PASS | merge_state: clean (origin/main@cc0a2a5e3f4e). Materialized merge result passed remote Bazel build/nogo for 1531 targets, rc0. |
| 7 | Single feature theme | PASS | Net source diff is one loopback fixture test file, +76/-27. |

gate_base_kind: current-tip
merge_validation: merge result built and vetted here; merge authority validates the eventual merge against the then-current base.
Criterion-6 command: bazel build --config=remote-exec --noremote_local_fallback //... -> rc0, through gate-step-run.py and isolated-test-run.sh, detached. GATE_STEP_RUN no-wait/farm; no invented host-load sample.
policy_lane: make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix' -> rc0; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary -> rc0.
format_lane: run-pinned-lint.sh -- make fmt-check -> rc0; golangci-lint pin=resolved=2.14.0, mismatch=false. Earlier fmt-check-changed selected no files and is not credited.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code -> rc0. Gazelle's existing non-fatal merge-expression warning produced no drift.
Lane isolation: each fast/CI lane used fresh-tree-run.sh; gate-base.sh pinned policy and formatting to cc0a2a5e3f4ea32007e1cd10bc0fc7de00c88499. No lane modified the suite tree.
known_red_precheck: proceed, fix-carrying ga-bds6lca0 -> ga-buh46qhy.
heavy_mode: none (classifier result); no narrowed source test command.

## Test evidence

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 ISOLATED_TEST_BEAD=ga-8dq8u215 gate-criterion3.sh --repo /var/tmp/gc-merge-ga-8dq8u215.rV17Kw6Y --base cc0a2a5e3f4ea32007e1cd10bc0fc7de00c88499 --bead-json /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/evidence
All five phase invocations and their actual flags:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

test_cmd_scope: full-suite
test_exec_mode: remote-exec; fallback_reason: none.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/evidence/remote/logs
ci_lane_run: n/a (no CI-configuration change).
platform_lane_log: n/a (no Windows-tagged owned test).
waiver_ref: none; failure_attribution: none.

Independent lane-aware reread, using the launch's bead JSON and unchanged owned list:

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/evidence/remote/logs logs=605 logs_with_results=534
test_counts: PASS=166608 FAIL=0 SKIP=627
  (top-level result lines, column 0, summed over the 605 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+59 more)
diff_tests_executed:
  TestHoldLoopbackPortFDsGivesUpAtTheTryBound PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-7b779dc61ead4a4b202b.log)
  TestHoldLoopbackPortFDsKeepsRejectedCandidatesOpenUntilThePickEnds PASS (integration-packages-830685c60d0c2dd88567.log, unit-88978a3e14c9f0ace1ab.log)
  TestHoldLoopbackPortSkipsCandidateWhoseV6TwinIsTaken PASS (integration-packages-568812e4d525bdd1f974.log, unit-3c81fb4cd7a9082c6489.log)
  TestTwinTakenCandidateTakesTheTwinItself PASS (integration-packages-18745ddf7d62465654f5.log, unit-263adabefbd9bcdb5787.log)
GATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name
```

latency_leg: measured, clear probe, attempt1, both registered budget tests PASS; farm probe waited10s, window max_load1=48.93, threshold50, over_threshold0.
split_strict: required, PASS, 30 uncached remote attempt1 shard results; judged by the pinned base workflow's verdict step.
floor_topup: complete; 14 steps rc0, including environment-absence top-ups, beadstest, Darwin compile and runner self-tests. Remaining non-owned native skips inventoried; no failed top-up.
load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 8.96; run_max_load: 12.99; run_mean_load: 11.46; run_readings: 7 (scope: native floor, not an invented whole-farm host-load average).
Fast format's original load wait was300s, timed_out0, then the full formatter ran at start14.07/max13.27/mean12.71. CI cross-compile start10.83/max15.98/mean13.52; runner-policy start12.59. All telemetry had gaps0/source_errors0.

skip_justification: Four owned tests PASS with no owned/subtest SKIP. All cmd/gc shared-helper skip conditions were reproduced independently at the pinned base under matching unit, integration and native-floor environments. Other packages have no changed test body or imported helper: the only changed file is cmd/gc's Linux-only test fixture. 150 mapped reason/caller sites are UNCHANGED, including the shared runtime conformance helper. Remaining skips are lane/OS/explicit opt-in guards or inventoried non-owned environment absences; reasons are retained. No reasonless skip. Base controls are focused skip proof only and never substitute for the full source suite.

```text
COMPARE-SUMMARY head_skips=199 judged=199 pre-existing=199 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

Setup/accounting corrections: the initial fast script stopped before any check because a detached service strips GC_CITY_ROOT; absolute paths repaired setup. The native skip comparator first also named eight tests that had PASSed at the head; it refused that call. The same retained logs were reread naming only actual skipped owners; rc0, no test rerun.

## CI-required closure

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-ga-8dq8u215.rV17Kw6Y cc0a2a5e3f4ea32007e1cd10bc0fc7de00c88499 aaf0d4cba9a92a80ec43ae23e6db27fe46558d23 fork -> rc0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs, one Check aggregator. All three path filters did not match. Runner expressions were traced to runner-policy outputs.
ci_required_accounting:

```text
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py; rc0 | /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/ci-policy-output.txt
changes | LOCAL-PASS | ci_required_triggers.py; rc0, all three path filters no match | /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/ci-required-closure.txt
credential-provider-windows | NOT-TRIGGERED | needs.changes.outputs.credential_provider == 'true' evaluates false | /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/ci-required-closure.txt
pack-gate | NOT-TRIGGERED | needs.changes.outputs.packs == 'true' evaluates false | /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/ci-required-closure.txt
windows-lane | LOCAL-PASS | All Windows package builds/test links, nogo analyzer builds/test links, and Darwin package builds/test links; rc0 | /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/ci-cross-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025 (runner-policy resolved runner_windows); reach none: only changed file ignored by Windows Go builds under default/integration tags | /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/native-windows-reach.json
```

windows_reach: credential-provider-windows none (official windows_reach.sh rc0); windows-lane-test none (sole changed file appears in Windows IgnoredGoFiles under default and integration tags, CGO_ENABLED=0). Windows compile/link rc0 is not claimed as native test execution.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.
Gate PASS authorizes PR opening. Merge requires CI / required green on the PR head and the deferred native Windows job successful; the merge authority owns CI monitoring and merge.

Review carry-forward: F1's rare foreign-socket-release race in the new probe remains explicitly non-blocking per ga-3ko5yddy and tracked by ga-0w8vxso2. The F2 post-release probe race is tracked by ga-786qh71w. Neither failed this gate; no patch was added by the deployer.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/evidence/remote","gate_base":"cc0a2a5e3f4ea32007e1cd10bc0fc7de00c88499","gate_head":"aaf0d4cba9a92a80ec43ae23e6db27fe46558d23","admission":{"class":"remote","floor_gib":25.0,"free_gib":55.34120178222656,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"cc0a2a5e3f4ea32007e1cd10bc0fc7de00c88499","head":"aaf0d4cba9a92a80ec43ae23e6db27fe46558d23","merge":"aaa92e41806aadaa992117ea258b9d1eecd57a2a","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"696c73b15248476c47440a63c3081ee883f48887fb5e3491d4dbfd25c303c502"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/loopback_port_hold_guard_linux_test.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1654.705},"farm_test_seconds":14575.481,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":88.249,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=57.82 load5=59.82 load15=29.55 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=48.93 load5=57.85 load15=29.23 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=9 max_load1=48.93 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 39.11 53.74 29.18 41/1706 40505"],"window":{"readings":9,"max_load1":"48.93","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43096}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":8.96,"run_max_load":12.99,"run_mean_load":11.46,"run_readings":7,"wait_first_load":8.96,"wait_max_load":8.96,"wait_mean_load":8.96,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":101},"top_level_counts_by_reason_class":{"other":252,"environment-absence":54},"tests":{"elided_array":{"items":612,"bytes":219508}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":166608,"FAIL":0,"SKIP":627},"diff_tests_executed":"diff_tests_executed:\n  TestHoldLoopbackPortFDsGivesUpAtTheTryBound PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-7b779dc61ead4a4b202b.log)\n  TestHoldLoopbackPortFDsKeepsRejectedCandidatesOpenUntilThePickEnds PASS (integration-packages-830685c60d0c2dd88567.log, unit-88978a3e14c9f0ace1ab.log)\n  TestHoldLoopbackPortSkipsCandidateWhoseV6TwinIsTaken PASS (integration-packages-568812e4d525bdd1f974.log, unit-3c81fb4cd7a9082c6489.log)\n  TestTwinTakenCandidateTakesTheTwinItself PASS (integration-packages-18745ddf7d62465654f5.log, unit-263adabefbd9bcdb5787.log)\nGATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name\n"}
```

Full full execution record retained: 6212 lines; /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/execution-full.json; SHA256 5cc7fae6dae6d799b8ad6a4d1641de3b5605e0870d609c2f6d635f78bd17e6d9.
Full skip inventory retained: 4908 lines; /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/skip-inventory.json; SHA256 0efa4cfb5fd96707d4788bfe66a7fa5577af65a79793f77a4e1279347a1573ad.
Full skip site proofs retained: 150 lines; /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/skip-sites.txt; SHA256 049f441e759513bb280963b0c7eddaa41200ed548a720a5268c6fb1ab90e984f.
Full base skip comparison summary retained: 3 lines; /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/skip-proof-summary.txt; SHA256 be03c2cd385937844ec99c550b4b38cdde644d0a5149cfdda5666d93b87393bb.
Full native floor steps retained: 1101 lines; /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/floor-topup-steps.json; SHA256 ac0a72595e551466be3421dce1e90589058bb835d6d62ba27e9cb1d8ed85f597.
Full CI job accounting retained: 43 lines; /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/ci-required-accounting.json; SHA256 5b059fdcd4cdc85e977f9e082afe3246d477576ac1bf00e5d052d194b14bf7f1.
Full CI cross-compilation retained: 532 lines; /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/ci-cross-output.txt; SHA256 eff3cb9bb2e1ad2af2da60a8c4eca49fcb916ea3f789986af499d01bce33518b.
Full CI runner-policy retained: 19 lines; /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/ci-policy-output.txt; SHA256 b602116eb4eab720003043f8e8e3ae79bc6436ba9b78c6f86462c7cf0a75df77.
Base per-test logs retained: /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.skip-base/logs; native base log and corrected comparison: /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.skip-native/logs and native-compare-corrected.txt.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-8dq8u215.c3/evidence
