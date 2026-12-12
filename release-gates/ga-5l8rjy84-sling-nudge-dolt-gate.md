# Release gate: sling-nudge fixture isolation

**Verdict:** **PASS**

Bead: ga-5l8rjy84; build: ga-81likutr; review: ga-ahurkoul.
Recorded: 2026-12-02T02:53:10+00:00
reviewed_commit: fcfe530ba113e3842d7633b07a908ae49074026e
gate_base: 357b1c3740a957294b5ec34754e0c0af8539f31d
gate_head: fcfe530ba113e3842d7633b07a908ae49074026e
gated_merge_commit: a2aff3dd90d510de54ceed8ff38405abcfa9943f
merge_state: clean (origin/main@357b1c3740a9)
gate_base_kind: current-tip (snapshot at criterion 6)
merge_validation: merge result built and vetted here; the merge authority handles later base movement.
deploy_mode: remote; base_branch: main; push_remote: origin
deploy_branch: deploy/ga-5l8rjy84-gate
waiver_ref: none

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-ahurkoul is closed with PASS for the resolved reviewed SHA; no review carryover or added-test exception. |
| 2 | Acceptance criteria | PASS | Nine fixture tests use the file-provider helper and cleanup assertion; all nine pass by name in unit and integration. The recorded RED commit resolves and wires the assertion before the provider pin. Native D1 is established below. |
| 3 | Tests, policy, drift and required-job accounting | PASS | Full forced-fresh suite: 160629 PASS, 0 FAIL, 618 SKIP result lines; nine owned tests verified by name; all five farm phases and all 16 local floor steps pass. Six CI leaf jobs are accounted below. |
| 4 | No unresolved HIGH review findings | PASS | Reviewer recorded no security/style/spec blocker or HIGH finding. |
| 5 | Clean feature branch | PASS | Source branch clean; this record is the only release change. Publication requires a clean index/worktree after its commit. |
| 6 | Merge state and build/vet | PASS | Clean merge against the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... succeeded across 1505 targets, including nogo/vet. Scratch hooks disabled by materialize_merge_tree. |
| 7 | Single feature theme | PASS | Two cmd/gc test files, +37/-9 before this record; one fixture-isolation fix. Ancestry guards accepted only this deploy/build/review lineage; no internal-doc contamination or stack. |

## Test execution

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=160629 FAIL=0 SKIP=618
Counts are top-level result lines summed over jobs; a test exercised by multiple jobs is counted per job.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote/logs
floor_log_dir: /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote/floor-logs
heavy_mode: none
fallback_reason: none
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 65.8434944152832, "waited_seconds": 0.001}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
farm_test_seconds: 16657.639
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 16, "results": 16, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 428, "results": 428, "retried": 0, "window_ok": true}}
latency_leg: measured; both listed budget tests PASS, probe clear on attempt 1, nine readings below threshold 50.
owned_topup: []
floor_topup: complete; 16/16 commands exit 0; remote admission released before the native floor.

Actual detached command:
```text
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-5l8rjy84 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.aFmxSp --base 357b1c3740a957294b5ec34754e0c0af8539f31d --bead-json /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence
```

Canonical phases: unit make -k check; acceptance; integration-packages; integration-full excluding the declared latency tests; integration-latency only. The runner derived the split from gate-latency-tests.txt and verified full scope.
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

diff_tests_executed:
  TestBatchOnNudgeOnce PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-d9e667428f972d067bd3.log)
  TestDoSlingBatchNudgeOnceAfterAll PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-637c74c578a2b17fc654.log)
  TestDoSlingNudgeFixedAgent PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-64014bc0bb3833bc198c.log)
  TestDoSlingNudgeNamepoolInstanceReachesRunningSession PASS (integration-packages-830685c60d0c2dd88567.log, unit-64014bc0bb3833bc198c.log)
  TestDoSlingNudgeNoSession PASS (integration-packages-e5330b8c981927473156.log, unit-493754ea2d5b4d8858c8.log)
  TestDoSlingNudgePoolBeadDerivedSession PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-637c74c578a2b17fc654.log)
  TestDoSlingNudgePoolMember PASS (integration-packages-12697e2ea0d32c278115.log, unit-3d6d3036a2f5902472b5.log)
  TestDoSlingNudgePoolMemberBindingQualifiedCityScope PASS (integration-packages-821a75e4a503601af052.log, unit-1ab526405ace21879f85.log)
  TestDoSlingNudgePoolUsesCityStoreForSessionBeads PASS (integration-packages-e4245ddf6a37030111bc.log, unit-423c6a0da1986b90e9a7.log)
GATE_TEST_EVIDENCE_RESULT ok: 9 diff-owned tests verified by name

## Skip integrity

skip_justification: none of the nine owned tests skipped or failed. The changed helper is called only by those nine tests; it has no production/package-import exposure. Other packages cannot import cmd/gc test helpers. Untouched skip conditions and the intentional unavailable-provider/unsupported-shape subtests are retained in the inventories.
cmd/gc shared-hunk proof: 164 distinct reported skip sites are UNCHANGED (line_in_hunk=no, func_touched=no). The helper changes are slingNudgeTestCity and assertNoManagedDoltLifecycle; all callers are the nine passing owned tests.
Unit baseline comparison: 189/189 SKIPs match the pinned base with the same reasons; new=0, reason-changed=0, diff-owned=0, no-reason=0.
Integration baseline comparison: 68/68 SKIPs match with integration tags/env; new=0, reason-changed=0, diff-owned=0, no-reason=0. This baseline probe selected the 36 skipped root tests and is focused evidence only, never suite credit.
Native floor inventory: 72 skip events, including subtests, none owned; reasons and sites are kept separately. These counts have a different denominator from the suite result-line tally.

## Native macOS acceptance

ci_lane_run: DISPATCHED https://github.com/gastownhall/gascity/actions/runs/46792378672 at fcfe530ba113e3842d7633b07a908ae49074026e; event, branch and head verified.
D1: all 12 cmd-gc process shard jobs SUCCESS, all 12 raw logs retained with SHA256, zero managed-Dolt leak signatures. The required pool/city-store test is selected by name in shard 11, job 143158200362, log line 1125; one successful cmd/gc chunk completes at line 2148.
Native logs contain no literal per-test PASS line. Mayor ruling gcg-21499905 accepts the test-specific proof at this SHA: the anchored selected test ran, the sole chunk succeeded, no -short was passed, and its body plus every helper receiving t has no skip path. The deployer independently checked all four source regions, runner selection, chunk count and retained hashes. This is the extra Mac D1 criterion; ordinary owned-test evidence remains the literal full-suite Linux PASS lines above. No failed or skipped owned test was excused.
Mac quality and acceptance jobs SUCCESS. The only failed test in Mac / make test is TestConditionEnvEnvironReportsRelativeGCHomeResolutionError with the known removed-CWD error; its summary consequently fails. This is the separate still-unlanded fix tracked by ga-4r15w4j8 and accepted as known-main outside D1 by gcg-21499905. Tracker opened/read; sighting comment df08a184-40c1-56b0-bf4e-331deef573b7 read back.
platform_lane_log: n/a (no Windows-tagged owned test)
failure_attribution: no failed Linux suite tests; native non-D1 make-test condition -> ga-4r15w4j8, unreachable from this test-only cmd/gc diff.

## Required CI jobs

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.aFmxSp 357b1c3740a957294b5ec34754e0c0af8539f31d fcfe530ba113e3842d7633b07a908ae49074026e origin; workflow blob 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1; 6 LEAF jobs.
| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; rc=0; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.ci-required/runner-policy.log |
| changes | LOCAL-PASS | /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.ci-required/closure.txt; ci_required_triggers.py rc=0 |
| credential-provider-windows | NOT-TRIGGERED | credential_provider filter=no match; exact closure row retained in /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.ci-required/closure.txt |
| pack-gate | NOT-TRIGGERED | packs filter=no match; exact closure row retained in /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.ci-required/closure.txt |
| windows-lane | LOCAL-PASS | Exact four run steps via bash /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.ci-required/windows-lane.sh; GATE_RUN_EXIT rc=0; fresh-tree/load-gate/isolation; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.ci-required/windows-lane-evidence.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows job; computed own Windows test import closure reaches no changed file: /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.ci-required/windows-lane-test-reach.json |

windows_reach: windows-lane-test: none; credential-provider-windows: NOT-TRIGGERED
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
PASS authorizes opening the PR. Merge requires CI / required green on the exact head and all deferred jobs successful, or skipped solely by their own false path filters.

## Load observations

Farm tests executed remotely; the native floor and baseline/compile probes retained their host load gates.
floor_load: {"read_errors": 0, "run_max_load": 23.33, "run_mean_load": 18.97, "run_readings": 8, "run_start_load": 14.66, "threshold": 15, "wait_first_load": 16.02, "wait_max_load": 16.6, "wait_mean_load": 15.75, "wait_readings": 6, "wait_timed_out": 0, "waited_seconds": 150}
gate_chain_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=35.57 run_max_load=34.02 run_mean_load=17.84 run_readings=62 wait_first_load=35.57 wait_max_load=35.57 wait_mean_load=35.57 wait_readings=1 read_errors=0
base_unit_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=180 wait_timed_out=0 run_start_load=14.74 run_max_load=15.40 run_mean_load=15.21 run_readings=2 wait_first_load=17.31 wait_max_load=17.31 wait_mean_load=16.16 wait_readings=7 read_errors=0
base_integration_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=240 wait_timed_out=0 run_start_load=14.97 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=20.09 wait_max_load=20.09 wait_mean_load=17.52 wait_readings=9 read_errors=0
ci_windows_lane_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=180 wait_timed_out=0 run_start_load=14.61 run_max_load=23.18 run_mean_load=20.54 run_readings=5 wait_first_load=17.49 wait_max_load=17.49 wait_mean_load=16.00 wait_readings=7 read_errors=0
load_threshold: 15 (native floor)
load_waited_seconds: 150 (native floor)
load_wait_timed_out: 0 (native floor)
run_start_load: 14.66 (native floor)
run_max_load: 23.33 (native floor)
run_mean_load: 18.97 (native floor)
run_readings: 8 (native floor)

## Retained evidence

Full build and vet retained: 208 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/audit/build-evidence.txt; SHA256 b3d488cb0e7e62b019afc39850cabcd3f10d58ac9ba54d2f64a09fb52fca5b31.
Full format policy and drift retained: 153 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/audit/fast-evidence.txt; SHA256 a167daf8f2788a21586258de88b2789244f8f93b5bc3caeb252bc4f9aaa9e770.
Full execution.json retained: 6084 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/execution.json; SHA256 fd20d9fcceedeb73b25f406d48604c1822f89d02e8e1bbc05ca93ffbb8f8f916.
Full farm skip inventory retained: 4834 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote/skip-inventory.json; SHA256 24299090d6d1a0b91661566f7132d9e78957e3cecf2cfc062762a37cdf07353c.
Full native floor skip inventory retained: 578 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote/floor-skip-inventory.audit.json; SHA256 864dbf395fa0785e57ef207ad7cc9807055b157a4d5f2c37905019389d030f64.
Full native floor commands retained: 1074 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote/floor-topup.json; SHA256 4c87ad8bfaf2d6a1f8cdf9ff4ccba0e200cb23670b295c64d4ea1175529eb553.
Full unit baseline skip comparison retained: 190 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/base-skip-proof/compare-unit.txt; SHA256 f79e6bf1bb4addc4165e4f512c91d2cabbaaf4eed85f9fff1c8684e6b586bb1a.
Full integration baseline skip comparison retained: 70 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/base-skip-proof/compare-integration.txt; SHA256 70582fe008388faaa1f371c546c10730caf7a474e3435c16989e0d88c94d99b7.
Full skip-site proofs retained: 164 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/base-skip-proof/skip-sites.txt; SHA256 757a0250fba0931d9d475bf1f6d1fedd344ebc0a558027abb54e5ae857aae62f.
Full Mac log manifest retained: 150 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/mac-evidence/manifest.json; SHA256 59af9a9f10f87fdc4ef952c9e6420280d8d5f4d9568dbc70fb1dad05a7025f80.
Full Mac D1 proof retained: 18 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/mac-evidence/d1-proof.json; SHA256 fe90c0e2698667ca3fb91c5a4df6b4e468669de3e9418fe8941ab8379ff842fd.
Full Mac skip-free code regions retained: 115 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/mac-evidence/no-skip-source.txt; SHA256 2abf48ba9583a9ff4a8ecb7b9ea5b4994831fd9cb9050178cfa4fb3f381b9f96.
Full native other-job log retained: 52426 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/mac-evidence/other-jobs/make-test.log; SHA256 e0a63182b53459c07676001a9b3167f91b77871e777ed584f400f8fba6078c9c.
Full CI accounting retained: 40 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.ci-required/accounting.json; SHA256 a102c8dd3877c73af1916cc2cd824790e042ff847ca5d4ee9e0ec3aaacde491c.
Full Windows reach computation retained: 41 lines; /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.ci-required/windows-lane-test-reach.json; SHA256 54be1c8845689bbc6b9c4408cc35fb7c12163de77ae3d46fe6680432f5d53912.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote","gate_base":"357b1c3740a957294b5ec34754e0c0af8539f31d","gate_head":"fcfe530ba113e3842d7633b07a908ae49074026e","admission":{"class":"remote","floor_gib":25.0,"free_gib":65.8434944152832,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"357b1c3740a957294b5ec34754e0c0af8539f31d","head":"fcfe530ba113e3842d7633b07a908ae49074026e","merge":"a2aff3dd90d510de54ceed8ff38405abcfa9943f","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"64d4dfe636ee72effd1668c5f752732d2852c9c47e1c4d8a0501c8916ef1aa03"},"test_exec_bep":{"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":16657.639,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":94.123,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=68.94 load5=119.94 load15=95.19 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=49.49 load5=112.20 load15=93.17 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=9 max_load1=49.49 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.96 102.17 90.43 7/946 56597"],"window":{"readings":9,"max_load1":"49.49","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":150,"wait_timed_out":0,"run_start_load":14.66,"run_max_load":23.33,"run_mean_load":18.97,"run_readings":8,"wait_first_load":16.02,"wait_max_load":16.6,"wait_mean_load":15.75,"wait_readings":6,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216206}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":160629,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestBatchOnNudgeOnce PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-d9e667428f972d067bd3.log)\n  TestDoSlingBatchNudgeOnceAfterAll PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-637c74c578a2b17fc654.log)\n  TestDoSlingNudgeFixedAgent PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-64014bc0bb3833bc198c.log)\n  TestDoSlingNudgeNamepoolInstanceReachesRunningSession PASS (integration-packages-830685c60d0c2dd88567.log, unit-64014bc0bb3833bc198c.log)\n  TestDoSlingNudgeNoSession PASS (integration-packages-e5330b8c981927473156.log, unit-493754ea2d5b4d8858c8.log)\n  TestDoSlingNudgePoolBeadDerivedSession PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-637c74c578a2b17fc654.log)\n  TestDoSlingNudgePoolMember PASS (integration-packages-12697e2ea0d32c278115.log, unit-3d6d3036a2f5902472b5.log)\n  TestDoSlingNudgePoolMemberBindingQualifiedCityScope PASS (integration-packages-821a75e4a503601af052.log, unit-1ab526405ace21879f85.log)\n  TestDoSlingNudgePoolUsesCityStoreForSessionBeads PASS (integration-packages-e4245ddf6a37030111bc.log, unit-423c6a0da1986b90e9a7.log)\nGATE_TEST_EVIDENCE_RESULT ok: 9 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-5l8rjy84.c3/evidence
