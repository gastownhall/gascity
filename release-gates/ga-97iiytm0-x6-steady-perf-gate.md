# X6 steady performance lane release gate

**Verdict:** **PASS**

Evaluated 2026-12-20T08:28:46+00:00. Bead ga-97iiytm0; review ga-60geizeb; build ga-bzskl7f.

reviewed_commit: 262d33bc29d809dbe14562aac4ba3351db2c88ae
tested_merge_head: 98d96093917e0926042cec413804b6fe3418f638
tested_tree: 08b3123de14fd1a8a89aeeb108947b9c4d1e51b4
deploy_mode: remote
push_remote: fork
base_branch: main
gate_base: ceb401fc4e48e9f43960a6d7722cd67f6361fde2
gate_base_kind: current-tip
merge_state: clean (origin/main@ceb401fc4e48e9f43960a6d7722cd67f6361fde2)
merge_validation: merge result built and vetted here; MPR owns merge-time validation
publication_shape: reviewed source plus one gate-record-only commit; clean status checked after that commit before push
manifest: docs/PROJECT_MANIFEST.md absent; canonical TESTING.md, AGENTS.md and actual workflows supplied the commands

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer closed pass on the exact resolved source. Configured single-pass review contract satisfied. |
| 2 | PASS | AC1–AC8 independently checked below against source, mutations, fresh runtime results and exact-head CI artifacts. |
| 3 | PASS | Five-phase fresh remote full-suite chain exit0, native floor complete, latency measured, all9 owned tests verified and all6 CI leaves accounted. |
| 4 | PASS | Zero unresolved HIGH findings. Accepted MINOR summary fallback is tracked by ga-0tvs4j6i; timeout-comment citation is a NIT. |
| 5 | PASS | Only this gate record is added to the reviewed source; working tree/index checked clean after committing it, before push. |
| 6 | PASS | Clean merge built/vetted by strict remote bazel build //..., exit0, 1531 targets. Initial malformed wrapper invocation ran no build; corrected c6-valid is the evidence. |
| 7 | PASS | One theme: X6 diagnostics, its nightly performance lane, guard, documentation and mechanical CI-policy pin. Ancestry/cascade scope guard passed; no stack/cascade. |

## Acceptance

- AC1: disposable 1ms-limit mutation: gate unset exit0, `--- PASS: TestX6FanIn/steady (27.43s)`; gate set exit3, `--- FAIL: TestX6FanIn/steady (27.43s)`. Failure at x6_test.go:526 names p99 3.04109595s/max3.090893816s against1ms. Focused mutation evidence only, never the suite result.
- AC2: TestX6FanIn is byte-identical to the pinned base; bounds5s/7s, relative drain assertion and existing skip are unchanged. No Skip call added.
- AC3: passing steady logs have injection ages, producer gap, invocation count/spacing. All7 helper tests passed fresh. Historical red/green objects were resolved and inspected: six helpers have calls but no definitions at red; round2 attribution red is an empty-string stub against nonempty assertions. No historical red process execution is claimed.
- AC4: separately setting the nightly gate to0 produces exit3 and `--- FAIL: TestX6PerfGateHasALane`; message names the missing gate/test pairing. Both unmutated guard tests PASS in the full unit phase.
- AC5: existing fake-clock tests TestLaneHostBusyBoundaryWakesAtItsDeadline, TestPlanTakeBoundaryHint and TestLaneExecProbeBoundaryAt retained; fresh whole unit/integration coverage passed.
- AC6: all316 unit/policy targets pass. Full nogo, format and make bazel-sync followed by git diff --exit-code PASS in separate fresh views; no generated drift.
- AC7: [X6 Nightly lane](https://github.com/gastownhall/gascity/actions/runs/50576107182/job/156058748112) at exact reviewed source, all14 steps success,9m24s. Artifact17346390554: five PASSED events, runs1–5, attempt1, local strategy, neither cached flag. Every log carries asserted gate, figures, tail and attribution. p99=3.248–3.290s; max=3.265–3.564s. TESTING.md documents the variable/local command.
- AC8: all quiet-runner samples meet existing5s/7s limits; no headroom or threshold edit.

The source Nightly's overall red is its pre-existing waiver-expiry audit and fail-closed summary (ga-aohoshzt); this record never claims the whole workflow passed. Scheduled run50589546199 at this exact base has the same red pair. The new X6 leaf passed; the modified summary includes that success while retaining the existing audit failure.

## Full-suite evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=167930 FAIL=0 SKIP=630
test_log_dir: /var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/logs
heavy_mode: none (classifier exit0)
waiver_ref: none
failure_attribution: none (no failure in the gate source test chain)
policy_attribution: none
platform_lane_log: n/a (no Windows-only owned test)
ci_lane_run: exact-source X6 Nightly leaf PASS; URL and whole-workflow context above

GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/logs logs=608 logs_with_results=536
test_counts: PASS=167930 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed:
  TestX6PerfGateHasALane PASS (unit-9f907e0fea7ca680f21c.log)
  TestX6PerfLanes PASS (unit-81d8a9af827e251f6b12.log)
  TestX6AttributionLine PASS (integration-packages-8ecc4094e08f9bfd6d51.log)
  TestX6InStreamGap PASS (integration-packages-8ecc4094e08f9bfd6d51.log)
  TestX6InvocationTimes PASS (integration-packages-8ecc4094e08f9bfd6d51.log)
  TestX6LongestGap PASS (integration-packages-8ecc4094e08f9bfd6d51.log)
  TestX6NoticeAges PASS (integration-packages-8ecc4094e08f9bfd6d51.log)
  TestX6WallClockLine PASS (integration-packages-8ecc4094e08f9bfd6d51.log)
  TestX6Within PASS (integration-packages-8ecc4094e08f9bfd6d51.log)
GATE_TEST_EVIDENCE_RESULT ok: 9 diff-owned tests verified by name


skip_justification: all630 skipped top-level result lines are non-owned manual/platform/helper or compatibility-debt cases; the full inventory is retained below. Every environment-absence package was replayed in the mandatory native floor; all14 groups passed, residual non-owned skips inventoried. The only skip in a changed Go package is TestX6FanIn/full: site531 UNCHANGED, shared helpers cannot reach its early manual opt-in skip, and independent pinned-base reproduction gives pre-existing=1 new=0 reason-changed=0 diff-owned=0. No owned skip or missing result accepted.

### Actual recorded phase flags

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

### Compact recorder result

The record includes test_exec_bep, rbe_state, admission, fallback_reason, farm_test_seconds, skip_inventory, owned_topup, floor_topup and latency_leg. All594 farm result events are fresh remote attempt1 events inside their own phase windows; neither cache flag or other execution strategy appears. Both budget tests PASS under a clear isolated latency probe. Split-strict is computed not-required (17 storage globs untouched), ok=true.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote","gate_base":"ceb401fc4e48e9f43960a6d7722cd67f6361fde2","gate_head":"262d33bc29d809dbe14562aac4ba3351db2c88ae","admission":{"class":"remote","floor_gib":25.0,"free_gib":49.95457077026367,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"ceb401fc4e48e9f43960a6d7722cd67f6361fde2","head":"262d33bc29d809dbe14562aac4ba3351db2c88ae","merge":"98d96093917e0926042cec413804b6fe3418f638","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"d045a486fdbcc3f1a3cda63a09f94bc53c8b0b057418b856ddca7cfdfdc64337"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":12412.973,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":87.111,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=59.60 load5=46.71 load15=23.68 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=42.68 load5=43.68 load15=23.17 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=42.68 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 29.25 40.43 22.64 10/971 41363"],"window":{"readings":8,"max_load1":"42.68","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43506}},"log_dir":"/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":10.55,"run_max_load":14.58,"run_mean_load":13.09,"run_readings":7,"wait_first_load":10.55,"wait_max_load":10.55,"wait_mean_load":10.55,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":218727}}},"test_cmd":["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"],"test_counts":{"PASS":167930,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestX6PerfGateHasALane PASS (unit-9f907e0fea7ca680f21c.log)\n  TestX6PerfLanes PASS (unit-81d8a9af827e251f6b12.log)\n  TestX6AttributionLine PASS (integration-packages-8ecc4094e08f9bfd6d51.log)\n  TestX6InStreamGap PASS (integration-packages-8ecc4094e08f9bfd6d51.log)\n  TestX6InvocationTimes PASS (integration-packages-8ecc4094e08f9bfd6d51.log)\n  TestX6LongestGap PASS (integration-packages-8ecc4094e08f9bfd6d51.log)\n  TestX6NoticeAges PASS (integration-packages-8ecc4094e08f9bfd6d51.log)\n  TestX6WallClockLine PASS (integration-packages-8ecc4094e08f9bfd6d51.log)\n  TestX6Within PASS (integration-packages-8ecc4094e08f9bfd6d51.log)\nGATE_TEST_EVIDENCE_RESULT ok: 9 diff-owned tests verified by name\n"}
```

Full execution.json retained: 6245 lines; /var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/c3/evidence/execution.json; SHA256 ff5f08f69d0babd9dec2d6ebe3c18a9a05c64fda27cacefd307a2b6886310ce4.
Full by-name reader retained: 15 lines; /var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/by-name-final.txt; SHA256 a89bc6f54415759a5ca28a4eed4bd38d30772cd15d8d5f6bc1dd2ee06245d7dc.
Full historical red/green structure retained: 12 lines; /var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/historical-tdd-structure.txt; SHA256 3865fa72380df15456a79ea2718586bd6f0f290522b829366027514255e050c2.
Full X6 skip comparison retained: 2 lines; /var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/x6-skip-compare.txt; SHA256 262ef7fea379d9441e699dee94022a40aa9f3f71e846fea545ec0751958ca27e.

## Fast lanes and local load

format_lane: run-pinned-lint.sh -- make fmt-check PASS; pin=resolved=2.14.0
policy_lane: make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback', then check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary and check-hooks: PASS
drift_lane: BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback' make bazel-sync; git diff --exit-code PASS. Existing internal/git/BUILD.bazel Gazelle warning was nonfatal, generated diff empty.
known_red_precheck: routed-test-rows green, nothing parked
isolation: fresh view per lane, pinned gate-base. Wrapper reports PASS-THROUGH, not a scrubbed environment.
test_environment: pinned bd1.4.0 verified; ICU74 check OK with recorded hashes; rootless podman socket probe OK.

The following top-level load fields describe the native floor; the farm phases execute remotely. Other lanes' exact load and freshness receipts follow.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 10.55
run_max_load: 14.58
run_mean_load: 13.09
run_readings: 7

```text
c6 receipts:
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
fast receipts:
GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ejQrA970 head=98d96093917e tree=08b3123de14f dir=/var/tmp/gc-fresh-tree.RIObyh modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ejQrA970,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.RIObyh
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.39 run_max_load=15.29 run_mean_load=14.71 run_readings=8 wait_first_load=14.39 wait_max_load=14.39 wait_mean_load=14.39 wait_readings=1 read_errors=0
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ejQrA970 head=98d96093917e tree=08b3123de14f dir=/var/tmp/gc-fresh-tree.7rJsDL modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ejQrA970,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.7rJsDL
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.58 run_max_load=15.93 run_mean_load=15.65 run_readings=2 wait_first_load=14.58 wait_max_load=14.58 wait_mean_load=14.58 wait_readings=1 read_errors=0
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ejQrA970 head=98d96093917e tree=08b3123de14f dir=/var/tmp/gc-fresh-tree.qanldk modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ejQrA970,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.qanldk
LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=0 run_start_load=14.99 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.82 wait_max_load=15.82 wait_mean_load=15.49 wait_readings=3 read_errors=0
final-checks receipts:
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.16 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.16 wait_max_load=13.16 wait_mean_load=13.16 wait_readings=1 read_errors=0
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ejQrA970 head=98d96093917e tree=08b3123de14f dir=/var/tmp/gc-fresh-tree.CYNtQ3 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ejQrA970,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.68 run_max_load=24.82 run_mean_load=20.62 run_readings=8 wait_first_load=14.68 wait_max_load=14.68 wait_mean_load=14.68 wait_readings=1 read_errors=0
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ejQrA970 head=98d96093917e tree=08b3123de14f dir=/var/tmp/gc-fresh-tree.BPHdVQ modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ejQrA970,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=510 wait_timed_out=0 run_start_load=14.74 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=24.82 wait_max_load=26.33 wait_mean_load=20.74 wait_readings=18 read_errors=0
pack-gate receipts:
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ejQrA970 head=98d96093917e tree=08b3123de14f dir=/var/tmp/gc-fresh-tree.LjMqb7 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ejQrA970,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.78 run_max_load=21.50 run_mean_load=18.94 run_readings=4 wait_first_load=14.78 wait_max_load=14.78 wait_mean_load=14.78 wait_readings=1 read_errors=0
```

## Required-job accounting

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.ejQrA970 ceb401fc4e48e9f43960a6d7722cd67f6361fde2 262d33bc29d809dbe14562aac4ba3351db2c88ae fork; exit0; merged ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact Python command; EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH empty; final-checks-receipt.txt exit0. |
| changes | LOCAL-PASS | ci_required_triggers.py over merged tree, pinned base/source, fork mode; exit0. |
| credential-provider-windows | DEFERRED-TO-PR-CI | reason=non-linux-runner; credential-provider reach helper exit0, empty stdout; all-package Windows compile passed. |
| pack-gate | LOCAL-PASS | Both exact step commands: pins match registry0.1.13; live catalog and import canaries pass. pack-gate-receipt.txt exit0. |
| windows-lane | LOCAL-PASS | All four exact job commands: Windows build/test compilation, nested nogo Windows compile, Darwin build/test compilation. final-checks-receipt.txt exit0; compile evidence only. |
| windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; its own native allowlist/tool/herdr test-binary closure under GOOS=windows CGO_ENABLED=0 reaches no changed non-test input, exit0. Not the credential-provider closure. |

windows_reach: none for credential-provider-windows (helper exit0, empty stdout). The native windows-lane-test closure was computed separately from its actual package lists, selector tool and herdr invocation; GOOS=windows CGO_ENABLED=0, exit0, no changed non-test input reached. No reuse of the credential-provider-only closure.

deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none

This PASS authorizes PR publication. Merge readiness requires CI / required green on the published head and both deferred native jobs success (or a skip only when that job's own path filter is false). MPR owns that check and merge authority.

Full CI closure retained: 17 lines; /var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/ci-required-closure.txt; SHA256 210944e9acd4069f5965a209bc0ac68e0c7e1913d47f945a7e5f8960da6cd600.
Full local CI jobs retained: 578 lines; /var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/final-checks-receipt.txt; SHA256 32b1610396dd9cd0ca81ce0c52e2f38fec37d4f8cd06225d6dc755d785a4d1f9.
Full live pack job retained: 20 lines; /var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/pack-gate-receipt.txt; SHA256 7bedf0b9b753425c2efa36e8598568abaa46a4f1cd7b343009412cd0e7dfa119.
Full native Windows reach retained: 143 lines; /var/tmp/gc-gate-ga-97iiytm0.H9FJEZBm/native-windows-reach.json; SHA256 04791cd9dda8b639867ab2f587c084b2e90d8e7bc55e717a4901ea9340c1a280.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-97iiytm0.c3/evidence
