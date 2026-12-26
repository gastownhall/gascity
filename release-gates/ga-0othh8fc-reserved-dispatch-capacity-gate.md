# Reserved dispatch capacity release gate

**Verdict:** **PASS**

Deploy bead: ga-0othh8fc. Build: ga-1ocm3f. Review: ga-6ygvxbde.
Evaluated: 2026-12-26T02:23:28.289183+00:00.
Reviewed source: `44d4e91043c35a6edc4232656c559eaf48eca98d` (resolved as a commit).
DEPLOY_MODE: remote. Base branch: main. Push remote: fork.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-6ygvxbde reviewed both source commits and names the exact source above; no blocking findings. |
| 2 | Acceptance criteria met | PASS | Six added tests pass by name below; existing reserved-order suspension, eligibility, open-work, explicit NoWorkGate and single-flight tests pass. Same fireCandidate path preserves timeout/failure/drain semantics. The reserved cursor has the existing dispatcher's rebuild lifetime. |
| 3 | Tests pass | PASS | Complete fresh remote five-phase gate, required split-strict lane and local floor; zero unaccounted owned tests. CI job accounting below records native Windows deferrals. |
| 4 | No unresolved high-severity findings | PASS | Review style/security/spec findings contain no blocker; existing doctor diagnostic limitation is separately tracked by ga-32lxhuuh. |
| 5 | Final branch clean | PASS | Source and index clean before writing this record; publication requires a clean worktree after the record commit. |
| 6 | Merge state recorded; gated tree builds | PASS | bazel build --config=remote-exec --noremote_local_fallback //... exited 0. Generated config reference conflicts with main; own-base tree equals the reviewed source tree. |
| 7 | Single feature theme | PASS | Eight files implement/test/document one separately bounded order-dispatch lane. Ancestry scope check passed for the deploy, build, validator-contract and review IDs. |

merge_state: conflicts (origin/main@a51cfea89e19; files: docs/reference/config.md)
gate_base_kind: own-base
gate_base: f085dde4f1566882939c1f4c39781dfa275302c4
gate_head: 44d4e91043c35a6edc4232656c559eaf48eca98d
gate_tree: f4d39a40601d7eb38c4cc0a29224e2e5a4b4f8fe
merge_validation: deferred to merge time — Gas City's merge queue validates merge entries; a conflicting PR requires merge-authority/builder resolution before it can merge. Deployer performs no rebase or conflict resolution.
build_cmd: bazel build --config=remote-exec --noremote_local_fallback //...; rc=0; evidence /var/tmp/gc-gate-ga-0othh8fc.l9XO4n/build-v3
format_lane: //:go_format_test PASS (cached fast-lane result permitted)
policy_lane: make lint (nogo, remote execution); rc=0
drift_lane: make bazel-sync; git diff --exit-code; rc=0
fast_lane_evidence: /var/tmp/gc-gate-ga-0othh8fc.l9XO4n/proof/fast-output.txt; /var/tmp/gc-gate-ga-0othh8fc.l9XO4n/proof/fast-stderr.txt (separate fresh views, gate-base.sh-pinned base)
heavy_mode: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
waiver_ref: none
failure_attribution: none
policy_attribution: none
skip_justification: no owned test skipped. Non-owned skips are recorded by name/reason in the retained inventory; all environment-absence packages were rechecked by the native floor. cmd/gc skip sites are outside every changed test body; its shared hunks are the strings import and countCallsWithPrefix, which only the six passing new tests call. 128 unchanged CLI test names that skipped in one phase passed by exact name in another; their retained log pointers are in /var/tmp/gc-gate-ga-0othh8fc.l9XO4n/proof/skip-comparison/unchanged-tests-pass-other-phases.json. Selected remaining skipped parents were compared by name against the pinned base in matching farm and native environments; proof: /var/tmp/gc-gate-ga-0othh8fc.l9XO4n/proof/skip-comparison/verdict.json and comparison.txt. Platform/opt-in/guard skips retain their documented prerequisites; native Windows CI is separately deferred below.
test_cmd_scope: full-suite
test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-0othh8fc.TQjjfb --base f085dde4f1566882939c1f4c39781dfa275302c4 --bead-json /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.c3-evidence/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.c3-evidence/evidence; rc=0
test_cmd_phases: make check; make test-acceptance; integration-packages; integration-full excluding the latency inventory; integration-latency; required split-strict. Exact Bazel phase flags and execution predicates are retained in execution.json below.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.c3-evidence/evidence/remote/logs
test_counts: {"PASS":169718,"FAIL":0,"SKIP":626}
load_scope: criterion-3 native floor; farm execution and the latency probe are recorded separately below.
load_threshold: 15
load_waited_seconds: 601
load_wait_timed_out: 1
run_start_load: 48.89
run_max_load: 54.85
run_mean_load: 50.28
run_readings: 14

test_exec_mode: "remote-exec"
test_exec_bep: {"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"class":"remote","floor_gib":25.0,"free_gib":432.5667152404785,"waited_seconds":0.002,"cap":2}
farm_test_seconds: 14882.708
skip_inventory: {"counts_by_reason_class":{"other":507,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":610,"bytes":222078}}}
owned_topup: []
floor_topup: {"complete":true,"steps":{"elided_array":{"items":14,"bytes":44792}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-0othh8fc.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":601,"wait_timed_out":1,"run_start_load":48.89,"run_max_load":54.85,"run_mean_load":50.28,"run_readings":14,"wait_first_load":39.59,"wait_max_load":59.22,"wait_mean_load":50.74,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}}
latency_leg: {"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":60.092,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=62.64 load5=64.03 load15=32.46 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=45.02 load5=59.92 load15=31.77 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=45.02 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.72 55.57 31.08 8/938 41829"],"window":{"readings":6,"max_load1":"45.02","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0}
split_strict: {"decision":"required","reason":"the change touches cmd/gc/order_dispatch.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1453.436}
delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"f085dde4f1566882939c1f4c39781dfa275302c4","head":"44d4e91043c35a6edc4232656c559eaf48eca98d","merge":"0a317b044597b110388c402d24dbe274e19d8c16","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"7df5177b24d1cebbafc11aaaf064078be8cff9cd7719f5352f705d88737b1bc7"}

Full skip-inventory.json retained: 4882 lines; /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.c3-evidence/evidence/remote/skip-inventory.json; SHA256 66828cec9a535b4f4ed28c8484950cb3730b77058e85644abc5b7d4aab20ba63.

```
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-0othh8fc.c3-evidence/evidence/remote/logs logs=609 logs_with_results=536
test_counts: PASS=169718 FAIL=0 SKIP=626
  (top-level result lines, column 0, summed over the 609 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+61 more)
diff_tests_executed:
  TestOrderDispatchReservedCapacityDoesNotConsumeOrdinaryBudget PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-f679cd2551fcc64525aa.log)
  TestOrderDispatchReservedCapacityIsCappedAtThree PASS (integration-packages-e5330b8c981927473156.log, unit-23e7d9fc763496dd8095.log)
  TestOrderDispatchReservedDueConditionOrderTakesNoReservedSlot PASS (integration-packages-9326181a736eb30b71ca.log, unit-2ef13e1b6898c5544764.log)
  TestOrderDispatchReservedLaneAddsNoCapWithoutBudget PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-64014bc0bb3833bc198c.log)
  TestOrderDispatchReservedOverflowRotatesAcrossTicks PASS (integration-packages-12697e2ea0d32c278115.log, unit-4d20b3d28497f844aa39.log)
  TestOrderDispatchReservedUnusedCapacityDoesNotIncreaseOrdinaryBudget PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-2bde55fab377f50b4739.log)
GATE_TEST_EVIDENCE_RESULT ok: 6 diff-owned tests verified by name
```

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.ga-0othh8fc.TQjjfb f085dde4f1566882939c1f4c39781dfa275302c4 44d4e91043c35a6edc4232656c559eaf48eca98d fork; rc=0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status; the rest are rolled up through their needs.

| ci_required_accounting | Status | Command and evidence |
|---|---|---|
| changes | LOCAL-PASS | Closure tool above, rc=0; /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.ci-required/closure.txt. Shared config filter matches, suite_mode full. |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=... python3 .github/workflows/scripts/runner_policy.py; rc=0; /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.ci-required/runner-policy.log and runner-policy.out. Linux outputs resolve to Blacksmith Ubuntu; native outputs to Windows 2025. |
| windows-lane | LOCAL-PASS | All job commands: Windows whole-module build/test compile, tools/nogo analyzer build/test compile, Darwin whole-module build/test compile; rc=0; /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.ci-required/windows-lane.sh; /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.ci-required/proof/windows-lane/output.txt. |
| pack-gate | LOCAL-PASS | Job's bundled-pin check and GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live; rc=0; /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.ci-required/pack-gate.sh; /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.ci-required/proof/pack-gate/output.txt. Live network probe succeeded. |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows process-tree tests require the job's Windows runner. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows allowlists and launch-shell test require the job's Windows runner; cross-compiles above passed. |

windows_reach: credential-provider-windows: none; windows_reach.sh rc=0 (/var/tmp/gc-heavy-gate/runs/ga-0othh8fc.ci-required/windows-reach.txt). windows-lane-test own test-binary closure: internal/config/config.go and internal/orders/order.go; CGO_ENABLED=0 GOOS=windows go list -mod=readonly -test -deps over both native lists plus internal/runtime/herdr rc=0 (/var/tmp/gc-heavy-gate/runs/ga-0othh8fc.ci-required/windows-native-closure.txt, windows-native-reach.txt). Whole Windows module/test compilation above covers these changes.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

This PASS authorizes PR opening. Merge requires green CI / required and successful deferred native Windows jobs on the exact PR head. Conflict resolution and its merged result require merge-time validation.

Execution record (compact; inventories, per-test logs and step lists remain in retained evidence):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-0othh8fc.c3-evidence/evidence/remote","gate_base":"f085dde4f1566882939c1f4c39781dfa275302c4","gate_head":"44d4e91043c35a6edc4232656c559eaf48eca98d","admission":{"class":"remote","floor_gib":25.0,"free_gib":432.5667152404785,"waited_seconds":0.002,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"f085dde4f1566882939c1f4c39781dfa275302c4","head":"44d4e91043c35a6edc4232656c559eaf48eca98d","merge":"0a317b044597b110388c402d24dbe274e19d8c16","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"7df5177b24d1cebbafc11aaaf064078be8cff9cd7719f5352f705d88737b1bc7"},"test_exec_bep":{"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/order_dispatch.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1453.436},"farm_test_seconds":14882.708,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":60.092,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=62.64 load5=64.03 load15=32.46 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=45.02 load5=59.92 load15=31.77 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=45.02 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.72 55.57 31.08 8/938 41829"],"window":{"readings":6,"max_load1":"45.02","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44792}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-0othh8fc.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":601,"wait_timed_out":1,"run_start_load":48.89,"run_max_load":54.85,"run_mean_load":50.28,"run_readings":14,"wait_first_load":39.59,"wait_max_load":59.22,"wait_mean_load":50.74,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":507,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":610,"bytes":222078}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":169718,"FAIL":0,"SKIP":626},"diff_tests_executed":"diff_tests_executed:\n  TestOrderDispatchReservedCapacityDoesNotConsumeOrdinaryBudget PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-f679cd2551fcc64525aa.log)\n  TestOrderDispatchReservedCapacityIsCappedAtThree PASS (integration-packages-e5330b8c981927473156.log, unit-23e7d9fc763496dd8095.log)\n  TestOrderDispatchReservedDueConditionOrderTakesNoReservedSlot PASS (integration-packages-9326181a736eb30b71ca.log, unit-2ef13e1b6898c5544764.log)\n  TestOrderDispatchReservedLaneAddsNoCapWithoutBudget PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-64014bc0bb3833bc198c.log)\n  TestOrderDispatchReservedOverflowRotatesAcrossTicks PASS (integration-packages-12697e2ea0d32c278115.log, unit-4d20b3d28497f844aa39.log)\n  TestOrderDispatchReservedUnusedCapacityDoesNotIncreaseOrdinaryBudget PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-2bde55fab377f50b4739.log)\nGATE_TEST_EVIDENCE_RESULT ok: 6 diff-owned tests verified by name\n"}
```

Full execution record retained: 6213 lines; /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.c3-evidence/evidence/execution.json; SHA256 030eb4a5a7d97b7fdfdfb07009bfe9a67abf8c5c3d71f6f07b480af52ccf4163.

Acceptance mapping retained: /var/tmp/gc-gate-ga-0othh8fc.l9XO4n/proof/acceptance.txt; existing preservation and declaration tests by name: /var/tmp/gc-gate-ga-0othh8fc.l9XO4n/proof/preservation-tests.json.
Ancestry proof retained: /var/tmp/gc-gate-ga-0othh8fc.l9XO4n/proof/ancestry-result.txt.
No docs/PROJECT_MANIFEST.md exists in this tree; repository TESTING.md/Makefile and the deployer release criteria define the commands above.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0othh8fc.c3-evidence/evidence
