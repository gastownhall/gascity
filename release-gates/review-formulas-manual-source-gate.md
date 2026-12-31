# Review Formulas manual-run hardening release gate

**Verdict:** **PASS**

Evaluated 2026-12-27T08:46:45.945421+00:00. Deploy bead: ga-1mb9hf8h; build: ga-42clxotg; review: ga-5gky9nqf.

source_commit: 7dca9d3bd1e38d178ff9e0d266519902b82486a6
deploy_branch: deploy/ga-1mb9hf8h-gate
validation_merge: 85e3da649f778eb1a1087cca759fae005b64ed0e
gate_base: a389789c5255f9262bc4fe39695c03d2efab9641
gate_base_kind: current-tip
merge_state: clean (origin/main@a389789c5255f9262bc4fe39695c03d2efab9641)

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Closed review PASS read; reviewer-added tests independently verified below. |
| 2 | Acceptance met | PASS | AC1–5: all five local-fixture regression tests ran; AC6: native dispatch proof explicitly UNPROVEN; AC7: bounded three-file change and zero complexity growth; AC8: actual PR title/body verified as manual-run hardening. |
| 3 | Tests pass | PASS | Full canonical C3, fresh farm execution, local floor 14/14, named regressions, first real changed-workflow run and all six required CI jobs verified below. |
| 4 | No unresolved HIGH findings | PASS | Zero HIGH findings in the PASS review; actual PR has no review/comment blockers at the final intake read. |
| 5 | Clean source branch | PASS | Source checkout and validation tracked tree were clean before this record; the publication checks the clean record-only tip before pushing. |
| 6 | Merge/build validated | PASS | Clean pinned merge; bazel build --config=remote-exec --noremote_local_fallback //... returned 0 for 1533 targets; policy/nogo lane also returned 0. |
| 7 | Single feature theme | PASS | Workflow source verification, its fixture tests and required Bazel registration only. |

reviewer_tests_verified: c63c25876849aa8358369d695ba1fd07c9526942 -> 7dca9d3bd1e38d178ff9e0d266519902b82486a6 files=scripts/review_formulas_source_test.go

The verification binds the requested commit to both workflow checkouts and credential consumers. The fixture matrix checks branch/tag membership, verification failures, checkout bindings, existing execution modes and conditional farm configuration. Read-only permissions and disabled checkout credential persistence remain in place.

native_manual_dispatch_proof: UNPROVEN. The PR run is pull_request, so its dispatch-only verification step was skipped. This records the AC6 boundary; no native experiment, workflow dispatch or credential-boundary probe was performed.

## Canonical tests and smoke

criterion3_valid: true
test_exec_mode: remote-exec
test_cmd_scope: full-suite
waiver_ref: none
failure_attribution: none (no test FAIL)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence/remote/logs
test_counts: PASS=170559 FAIL=0 SKIP=626

Counts are top-level result lines summed over 606 retained logs; repeated tests count once per job.

diff_tests_executed:
  TestReviewFormulasCheckoutBindings PASS (unit-9f907e0fea7ca680f21c.log)
  TestReviewFormulasExecutionModeControls PASS (unit-271bc77ad6715453dfe1.log)
  TestReviewFormulasManualSourceMembership PASS (unit-ee115c844954da53d34d.log)
  TestReviewFormulasSourceVerificationFailsClosed PASS (unit-db0feb4ad70da6248282.log)
  TestReviewFormulasUnverifiedSourceGetsNoFarmCredentials PASS (unit-81d8a9af827e251f6b12.log)

Actual launcher: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-1mb9hf8h.oiWSoI --base a389789c5255f9262bc4fe39695c03d2efab9641 --bead-json /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence.

The phases are unit (make -k check), acceptance, integration-packages, full integration and the separate latency lane. Exact per-phase invocation flags from execution.json:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

test_exec_bep: {"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}

farm_test_seconds: 13709.799
fallback_reason: none
owned_topup: [] (all owned tests already passed)
floor_topup: complete; 14/14 steps returned 0, including native environment follow-up, beadstest, Darwin compilation and runner self-checks.
latency_leg: measured under a clear probe; both budget tests PASS, attempt 1; no latency verdict was borrowed from the full integration phase.
heavy_mode: none
split_strict: not required; none of the storage-path globs is touched.

skip_justification: no skipped test belongs to the changed scripts package. Farm inventory: 610 rows (103 environment-absence, 507 other); environment follow-up ran in the native floor. Native inventory: 74 rows (39 environment-absence, 35 other), all outside scripts. Existing conditional/fixture skips retain their printed reasons in the inventories; they are not new or modified tests. All five diff-owned tests passed by name.

smoke_inventory: 13 PASS, 0 FAIL, 1 pre-existing SKIP, 0 MISSING, read from the full-integration logs using integration_smoke_test's own name list. TestBdStoreConformance has an explicit existing contract skip at test/integration/bdstore_test.go:44. The site tool reports UNCHANGED, no hunk or shared hunk; an import-closure check shows neither changed non-test input reaches that test. Its source message's historical tracker reference does not resolve live; no live tracker or failure attribution is claimed.

## CI lane and required-job accounting

ci_lane_run: https://github.com/gastownhall/gascity/actions/runs/52079747051 PASS (draft-PR-triggered pre-PASS; official ci-lane-run.sh pr-run lookup). review-formulas routing job 161033532139 completed success at 7dca9d3bd1e38d178ff9e0d266519902b82486a6. Verify the requested source commit was skipped on this PR event; native dispatch proof remains UNPROVEN.

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-1mb9hf8h.oiWSoI a389789c5255f9262bc4fe39695c03d2efab9641 7dca9d3bd1e38d178ff9e0d266519902b82486a6 origin
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs need a status; aggregators receive no status of their own.

ci_required_accounting:
- runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/52079746973/job/161033427038 | reviewed source 7dca9d3bd1e38d178ff9e0d266519902b82486a6
- changes | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/52079746973/job/161033531755 | reviewed source 7dca9d3bd1e38d178ff9e0d266519902b82486a6
- credential-provider-windows | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/52079746973/job/161033611764 | reviewed source 7dca9d3bd1e38d178ff9e0d266519902b82486a6
- pack-gate | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/52079746973/job/161033611744 | reviewed source 7dca9d3bd1e38d178ff9e0d266519902b82486a6
- windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/52079746973/job/161033531765 | reviewed source 7dca9d3bd1e38d178ff9e0d266519902b82486a6
- windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/52079746973/job/161033531753 | reviewed source 7dca9d3bd1e38d178ff9e0d266519902b82486a6

windows_reach: none (windows_reach.sh returned 0, empty stdout).
deferred_to_pr_ci: none
not_covered: Review Formulas manual-dispatch source verification (dispatch-only step; native proof UNPROVEN). Mayor was notified before PASS, including verified mail gcg-50112513.

A gate PASS authorizes this PR's publication. MPR must verify CI / required on the current head before merging; the record commit starts a new head. The deployer does not merge.

## Complexity, fast lane and observed load

Complexity zero-growth uses the base-red form. Base and merge checks both returned 2 with byte-identical 314-line output; no merge row is worse. The baseline was not edited. Exact measured diff output:

```text
complexity: diff against a389789c5255f9262bc4fe39695c03d2efab9641
complexity: no threshold changes
```

policy_lane: make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix' — PASS
format_lane: run-pinned-lint.sh -- make fmt-check — PASS
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code — PASS
Each fast lane ran in its own fresh view through the pinned base and isolation/load wrappers. Raw summaries:

```text
fast-format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=53.01 run_max_load=52.90 run_mean_load=51.16 run_readings=15 wait_first_load=36.83 wait_max_load=79.16 wait_mean_load=53.37 wait_readings=61 read_errors=0
fast-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=62.86 run_max_load=70.90 run_mean_load=70.00 run_readings=3 wait_first_load=48.02 wait_max_load=62.86 wait_mean_load=52.16 wait_readings=61 read_errors=0
fast-drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=59.99 run_max_load=69.85 run_mean_load=66.80 run_readings=3 wait_first_load=68.82 wait_max_load=78.46 wait_mean_load=58.81 wait_readings=61 read_errors=0
complexity: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=101.22 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=68.94 wait_max_load=108.40 wait_mean_load=86.21 wait_readings=61 read_errors=0
```

Farm phases used remote admission (25 GiB provisional, cap 2); no host-load wait for farm execution. Native-floor load:

load_threshold: 15
load_waited_seconds: 601
load_wait_timed_out: 1
run_start_load: 127.7
run_max_load: 149.75
run_mean_load: 135.34
run_readings: 29

The bounded wait timed out and proceeded under the documented ordinary-floor policy; that timeout is not a test failure. Remote admission was returned before the floor.

## Retained evidence

Full execution retained: 6212 lines; /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence/execution.json; SHA256 89da8fed9e1a6ed1f976a05e5abbd7475ec971716047687178de0b13b54a16ec.

Full farm skip inventory retained: 4882 lines; /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence/remote/skip-inventory.json; SHA256 ab425c9c412bd6d559462321f35c02da8d259f75925bf1a736f2abb79d2f444f.

Full native skip inventory retained: 594 lines; /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/proof/native-floor-skip-inventory.json; SHA256 c0a53d4782bb1b452e3982f218c11f5c0a1594549411fc467250bbbe9b3e7cda.

Full native floor retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence/remote/floor-topup.json; SHA256 32f1e97863ec71cb3ed0ad0898b85e66e4ce0a8299cc95ff727c1493331d5457.

Full smoke names and skip retained: 113 lines; /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/proof/smoke-results.json; SHA256 b8b5c94bc69e4404cb86ffd4d235f805962fea68fb86caec5b0c33555eba88d9.

Full base complexity-check retained: 314 lines; /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/proof/complexity/base.stderr; SHA256 aac21621d40080954cef2cd95080aa691fa26d5bc81a842e0a89efc5eecbefaf.

Full merge complexity-check retained: 314 lines; /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/proof/complexity/merge.stderr; SHA256 aac21621d40080954cef2cd95080aa691fa26d5bc81a842e0a89efc5eecbefaf.

Full required CI accounting retained: 73 lines; /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.ci-required/proof/accounting.json; SHA256 d68a433768ece00e6a46205dca692f21b0035aff811097420309b3b876136074.

Full final by-name read retained: 11 lines; /var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/final-evidence-read.txt; SHA256 f28f8f2dc15441ab6f45bf135471ba998efe80837983e27fa08bb12deb27a633.

Compact execution record (large arrays are represented by counted pointers):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence/remote","gate_base":"a389789c5255f9262bc4fe39695c03d2efab9641","gate_head":"7dca9d3bd1e38d178ff9e0d266519902b82486a6","admission":{"class":"remote","floor_gib":25.0,"free_gib":128.69460678100586,"waited_seconds":0.002,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"a389789c5255f9262bc4fe39695c03d2efab9641","head":"7dca9d3bd1e38d178ff9e0d266519902b82486a6","merge":"85e3da649f778eb1a1087cca759fae005b64ed0e","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"495c709a12c1d1a4946e9941c76f144216bec4ca9e5d51475ce2e63ef0de2d97"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13709.799,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":65.382,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=27.04 load5=27.26 load15=12.54 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=45.14 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 23.75 26.36 12.70 19/1190 40582"],"window":{"readings":8,"max_load1":"45.14","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44793}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-1mb9hf8h.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":601,"wait_timed_out":1,"run_start_load":127.7,"run_max_load":149.75,"run_mean_load":135.34,"run_readings":29,"wait_first_load":125.83,"wait_max_load":127.7,"wait_mean_load":108.06,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":507,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":610,"bytes":222180}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":170559,"FAIL":0,"SKIP":626},"diff_tests_executed":"diff_tests_executed:\n  TestReviewFormulasCheckoutBindings PASS (unit-9f907e0fea7ca680f21c.log)\n  TestReviewFormulasExecutionModeControls PASS (unit-271bc77ad6715453dfe1.log)\n  TestReviewFormulasManualSourceMembership PASS (unit-ee115c844954da53d34d.log)\n  TestReviewFormulasSourceVerificationFailsClosed PASS (unit-db0feb4ad70da6248282.log)\n  TestReviewFormulasUnverifiedSourceGetsNoFarmCredentials PASS (unit-81d8a9af827e251f6b12.log)\nGATE_TEST_EVIDENCE_RESULT ok: 5 diff-owned tests verified by name\n"}
```
