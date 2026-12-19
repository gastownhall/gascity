**Verdict:** **PASS**

# Managed Dolt recovery process identity — ga-an6ox8kp
Date: 2026-12-18T18:22:23.882682+00:00
gate_head: 63a791ce7d773af3960a98bd31623b3986cc9948
gate_base: a73abd94c5c9d4eb216453fd69f4f2484d45903e
gate_merge: b2abf5259a71bdd520ebf45c7ae95d634e8c69a3
merge_tree: efb31c633415b3712dbd0384dac60042372998f0
deploy_mode: remote
base_ref: origin/main
merge_state: clean (origin/main@a73abd94c5c9d4eb216453fd69f4f2484d45903e; files: none)
gate_base_kind: current-tip
merge_validation: canonical clean merge validated at the recorded base. MPR must validate the current merge result and CI on the exact PR head at merge time, per the deployer pack docs/merge-time-guarantee.md. No deployer rebase or merge.
Evidence root: /var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke

| # | Verdict | Evidence |
|---|---|---|
| 1 | PASS | Current review ga-8vyaattl contains a real PASS at the exact resolved source, with style, security and specification findings. Build ga-4tsarc; prior review ga-lf5f69h and rework ga-c1keqfyt explain the same feature lineage. No review carryover or branch-tip substitution. |
| 2 | PASS | All four identity-plumbing requirements and the required PID-reuse refusal test independently checked in source and fresh by-name output. Ten owned parent tests and their subtests PASS. The guard mechanism and sole-holder exception remain unchanged. |
| 3 | PASS | Complete fresh remote five-phase suite, strict lane where required, native floor, measured latency, owned names, retained evidence hashes, same-base skip comparisons and six required CI leaf accounts below. No failure attribution or waiver. |
| 4 | PASS | Current review reports zero HIGH or blocking findings. Existing unavailable-identity fallback and check-to-signal window are explicit residual limits, not newly claimed protections. |
| 5 | PASS | A temporary source-only checkout at the reviewed SHA was fully clean, including untracked files. Thirteen inherited role drafts have separate verified backups and hashes. Publication adds exactly this qualified gate record; final publication tree is checked clean before push. |
| 6 | PASS | Canonical merge built first: bazel build --config=remote-exec --noremote_local_fallback //..., exit0, including nogo/vet. Build facts retained below. Scratch merge committed with hooks off; no source edits. |
| 7 | PASS | One managed-Dolt recovery-cleanup identity handoff: seven files, +305/-18, three same-theme commits. Start/stop reports, cleanup target, tests and resource census belong to this change. Ancestry/cascade/stack checks accepted only confirmed feature lineage. |

## Acceptance evidence
reviewed_commit: 63a791ce7d773af3960a98bd31623b3986cc9948 (hex-guarded and resolved in the actual Git object store)
Start report: copies StartTimeTicks and StartIdentity directly from the already-captured started process alongside its PID; no new spawn-time process read.
Stop report: captures /proc start ticks before SIGTERM, falling back to ps lstart only when ticks are unavailable. Both stop tests return no identity after the process exits, so moving capture after termination fails their assertion.
Cleanup target: bundles PID, ticks and ps identity. Preflight failure uses the stopped old process; each of the four post-start failures uses the replacement process. A start report with PID zero preserves the old target.
All five failedCleanup call sites carry the target. cleanupFailedManagedDoltRecovery builds the managedDoltPIDStartIdentityMatches closure and calls terminateManagedDoltPIDGuarded.
The existing guarded termination function is byte-identical to the pinned base, SHA256 37577532be25a18320c94337169065c11fac7574c4b3f36bcb4e9f24bdd66265. Its identity checks occur before TERM and KILL. The existing sole-holder exception is preserved.
Required refusal: TestCleanupFailedManagedDoltRecoverySkipsReusedPID observes the changed-identity refusal diagnostic and a surviving live process. TestCleanupFailedManagedDoltRecoveryTerminatesMatchingProcess is the positive control.
Current contract evidence: 10 parent tests / 29 named parent-and-subtest results PASS; exact names and retained raw log paths in acceptance-current-test-results.json.
Residual limits: existing fail-open behavior when identity cannot be captured or re-read; an earlier observation with no stop PID can still have only a PID; check-to-signal race remains without pidfd. This change does not claim universal protection from PID reuse.
Public CLI output fields are unchanged (start/stop projection bodies independently compared byte-for-byte to the pinned base; cli-field-projection-check.json). No API, OpenAPI, dashboard, module, BUILD or CI configuration changes; dashboard preview and CI-config-diff lane are n/a.
added_test_load: true; subprocess census lifecycle row 2 -> 4 and a new recovery subprocess row of 2. No load-contention attribution was used.

## Build and full test evidence
```text
INFO: Found 1531 targets...
INFO: Elapsed time: 221.823s, Critical Path: 157.51s
INFO: 29029 processes: 26122 remote cache hit, 2850 internal, 57 remote.
INFO: Build completed successfully, 29029 total actions
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-an6ox8kp.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-an6ox8kp.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-an6ox8kp.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-an6ox8kp.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-an6ox8kp.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
test_counts: {"FAIL": 0, "PASS": 167699, "SKIP": 630}
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 49.577938079833984, "waited_seconds": 0.001}
fallback_reason: null
farm_test_seconds: 15434.265
delta_gate: {"applied": false, "base": "a73abd94c5c9d4eb216453fd69f4f2484d45903e", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "63a791ce7d773af3960a98bd31623b3986cc9948", "merge": "b2abf5259a71bdd520ebf45c7ae95d634e8c69a3", "mode": "shadow", "phases": {}, "plan_sha256": "cb17608b16522cda1aa115216007f916cb8cb48b08768a75dec0de0ffc790e68", "prior": null, "reason": "not-gate-pr", "tests": {}}
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1439.607, "ok": true, "owed": true, "reason": "the change touches cmd/gc/dolt_lifecycle_race_test.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
test_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-an6ox8kp.c3 --key efb31c633415b3712dbd0384dac60042372998f0 -- env GC_GATE_REMOTE_ENABLED=1 GC_GATE_DELTA=shadow /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.lp3brz1q --base a73abd94c5c9d4eb216453fd69f4f2484d45903e --bead-json /var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/bead-c3.json --owned /var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/owned.tsv --run-dir /var/tmp/gc-heavy-gate/runs/ga-an6ox8kp.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-an6ox8kp.c3/evidence/remote/logs
waiver_ref: none (gascity has no waiver path)
failure_attribution: none
heavy_mode: none
coverage_check: n/a (complete suite)
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-only owned tests)
floor_topup: complete; all 14 native steps exit0; exact commands/logs retained in remote/floor-topup.json.
latency_leg: {"attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured"}
skip_inventory: {"environment-absence": 103, "other": 511}
skip_justification: no owned SKIP or FAIL. All observed skip sites are outside the diff. Shared cmd/gc import/helper reach is conservatively measured for unit, integration and acceptance; every reached skip is compared by name and reason on the pinned base. No SKIP counted as PASS.
skip_site_audit: {"all_sites_unchanged": true, "plans": [{"label": "//cmd/gc:gc_test", "phase": "unit", "tests": 160}, {"label": "//cmd/gc:gc_test", "phase": "integration-packages", "tests": 41}, {"label": "//cmd/gc:gc_sim_exec_test", "phase": "unit", "tests": 4}, {"label": "cmd/gc", "phase": "floor", "tests": 6}], "sites": 319}
base_skip_comparisons: [{"command": ["/home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh", "--from", "/var/tmp/gc-base-skips.53f3wwgd", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh", "--threshold", "15", "--max-wait", "1800", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh", "--bead", "ga-an6ox8kp", "--", "bash", "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-0/run.sh"], "compare_rc": 0, "job": 0, "label": "//cmd/gc:gc_test", "log": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-0/base.log", "phase": "unit", "rc": 0}, {"command": ["/home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh", "--from", "/var/tmp/gc-base-skips.53f3wwgd", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh", "--threshold", "15", "--max-wait", "1800", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh", "--bead", "ga-an6ox8kp", "--", "bash", "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-1/run.sh"], "compare_rc": 0, "job": 1, "label": "//cmd/gc:gc_test", "log": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-1/base.log", "phase": "integration-packages", "rc": 0}, {"command": ["/home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh", "--from", "/var/tmp/gc-base-skips.53f3wwgd", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh", "--threshold", "15", "--max-wait", "1800", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh", "--bead", "ga-an6ox8kp", "--", "bash", "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-2/run.sh"], "compare_rc": 0, "job": 2, "label": "//cmd/gc:gc_sim_exec_test", "log": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-2/base.log", "phase": "unit", "rc": 0}, {"command": ["/home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh", "--from", "/var/tmp/gc-base-skips.53f3wwgd", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh", "--threshold", "15", "--max-wait", "600", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh", "--bead", "ga-an6ox8kp", "--", "bash", "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-3/run.sh"], "compare_rc": 0, "job": 3, "label": "cmd/gc", "log": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-3/base.log", "phase": "floor", "rc": 0}]
base_skip_result_summaries: [   {     "job": "job-0",     "summary": "COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING",     "counts": {       "head_skips": 195,       "judged": 195,       "pre-existing": 195,       "new": 0,       "reason-changed": 0,       "diff-owned": 0,       "no-reason": 0,       "not-judged": 0     },     "compare_notes": [],     "log": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-0/compare.txt"   },   {     "job": "job-1",     "summary": "COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING",     "counts": {       "head_skips": 73,       "judged": 73,       "pre-existing": 73,       "new": 0,       "reason-changed": 0,       "diff-owned": 0,       "no-reason": 0,       "not-judged": 0     },     "compare_notes": [       "COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a11)"     ],     "log": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-1/compare.txt"   },   {     "job": "job-2",     "summary": "COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING",     "counts": {       "head_skips": 4,       "judged": 4,       "pre-existing": 4,       "new": 0,       "reason-changed": 0,       "diff-owned": 0,       "no-reason": 0,       "not-judged": 0     },     "compare_notes": [],     "log": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-2/compare.txt"   },   {     "job": "job-3",     "summary": "COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING",     "counts": {       "head_skips": 36,       "judged": 36,       "pre-existing": 36,       "new": 0,       "reason-changed": 0,       "diff-owned": 0,       "no-reason": 0,       "not-judged": 0     },     "compare_notes": [],     "log": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/base-skips/job-3/compare.txt"   } ] 
skip_reader_recovery: [   {     "test": "TestCrashInjectionCallBudgetMolecule/fail",     "package": "internal/dispatch",     "log": "/var/tmp/gc-heavy-gate/runs/ga-an6ox8kp.c3/evidence/remote/logs/unit-e7f4116e9a278807bf1e.log",     "log_sha256": "d6329d712243803dce53523d1ef93bf98387fd1d7a9d4629e2bdf4a1d1965e27",     "cont_line": 752,     "reason_line": 753,     "recovered_reason": "call_budget_test.go:537: ga-vnycm2.27: interrupted abort-scope converges with different skip metadata",     "raw_log_modified": false,     "source_file_identical_to_base": true,     "source_file_sha256": "78f26ab0a9e28f1d152e1ba161f567f7ffd4eae7aa2dd60b5393dc1eaf3de395",     "changed_package_reach": false,     "quarantine_id_lookup": "ga-vnycm2.27 not found in live ledger; source marker only, not a tracker citation or grant"   } ] 
The original planner/parser-stop receipt is retained. One parallel-output reason was restored only in the audit copy from the explicitly framed raw lines; source, raw logs and execution.json are unchanged. No test rerun, failure attribution, waiver or extra gate round.
```text
diff_tests_executed:
  TestCleanupFailedManagedDoltRecoverySkipsReusedPID PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-637c74c578a2b17fc654.log)
  TestCleanupFailedManagedDoltRecoveryTerminatesMatchingProcess PASS (integration-packages-e5330b8c981927473156.log, unit-423c6a0da1986b90e9a7.log)
  TestCleanupFailedManagedDoltRecovery_ClearsRuntimeAndPublishedState PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-23e7d9fc763496dd8095.log)
  TestCleanupFailedManagedDoltRecovery_NilCause PASS (integration-packages-509ef0a6cd81866833cc.log, unit-f679cd2551fcc64525aa.log)
  TestRecoverManagedDoltProcessWithOps PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-10cc7795c0ec199a5530.log)
  TestRecoverManagedDoltProcessWithOps_CleanupCarriesProcessIdentity PASS (integration-packages-b72a67a2f9444af705e3.log, unit-27b23e708b477fce4dad.log)
  TestRecoverManagedDoltRefusesProviderOwnedScopesBeforeLifecycleOps PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-f93a0ca96ccc61d0cae9.log)
  TestStartManagedDoltProcessWithOptions_ReportCarriesStartIdentity PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-10cc7795c0ec199a5530.log)
  TestStopManagedDoltReportCarriesPsStartIdentityWithoutProc PASS (integration-packages-b72a67a2f9444af705e3.log, unit-23e7d9fc763496dd8095.log)
  TestStopManagedDoltReportCarriesStartIdentity PASS (integration-packages-830685c60d0c2dd88567.log, unit-f679cd2551fcc64525aa.log)
GATE_TEST_EVIDENCE_RESULT ok: 10 diff-owned tests verified by name
```
main_load_summary: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=28.28 run_max_load=29.79 run_mean_load=18.61 run_readings=47 wait_first_load=28.28 wait_max_load=28.28 wait_mean_load=28.28 wait_readings=1 read_errors=0
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 14.56
run_max_load: 17.71
run_mean_load: 15.04
run_readings: 8

## Fast lanes and required CI jobs
Fast lanes ran first, each in a separate fresh tree: format, full policy/nogo and shell guards, generated BUILD drift; all exit0. Complexity diff used the pinned base and is advisory, with no baseline edits. Exact commands and log paths are in fast-results.json.
Complexity advisory: stopManagedDoltProcessWithOptions rises from 39 to 40; the additional fallback branch is recorded, with no acceptance threshold or baseline change.
Wrapper evidence: each command passed through isolated-test-run.sh; scratch paths are explicitly PASS-THROUGH, not environment-isolated. Fresh views prevent source contamination, and farm actions use their declared Bazel environment. Pinned bd identity and ambient-name disclosure are retained in the raw wrapper logs.
Runtime was verified before C3: rootless Podman socket/API, pinned cached Dolt image and ICU74; runtime.txt retains the actual checks. Selection is not execution evidence.
known_red_precheck: known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.lp3brz1q a73abd94c5c9d4eb216453fd69f4f2484d45903e 63a791ce7d773af3960a98bd31623b3986cc9948 fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
runner_platform_resolution: {   "use_blacksmith": "true",   "reason": "Blacksmith for every event (OSS repository)",   "runner_2vcpu": "blacksmith-2vcpu-ubuntu-2404",   "runner_8vcpu": "blacksmith-8vcpu-ubuntu-2404",   "runner_16vcpu": "blacksmith-16vcpu-ubuntu-2404",   "runner_32vcpu": "blacksmith-32vcpu-ubuntu-2404",   "runner_macos": "blacksmith-6vcpu-macos-15",   "runner_windows": "blacksmith-4vcpu-windows-2025" } 
6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting:
- changes | LOCAL-PASS | {"command": "ci_required_triggers.py", "job": "changes", "log": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/ci-required-closure.txt", "rc": 0, "status": "LOCAL-PASS"}
- windows-lane | LOCAL-PASS | {"command": ["/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh", "start", "--run-dir", "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/ci-required/windows-lane-run", "--key", "efb31c633415b3712dbd0384dac60042372998f0", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh", "--from", "/var/tmp/gc-merge-validate.lp3brz1q", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh", "--threshold", "15", "--max-wait", "1800", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh", "--bead", "ga-an6ox8kp", "--", "bash", "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/ci-required/windows-lane.sh"], "job": "windows-lane", "log": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/ci-required/windows-lane-output.txt", "rc": 0, "status": "LOCAL-PASS"}
- credential-provider-windows | NOT-TRIGGERED | {"job": "credential-provider-windows", "status": "NOT-TRIGGERED", "tool_row": "credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'"}
- pack-gate | NOT-TRIGGERED | {"job": "pack-gate", "status": "NOT-TRIGGERED", "tool_row": "pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'"}
- windows-lane-test | DEFERRED-TO-PR-CI | {"job": "windows-lane-test", "proof": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/ci-required/native-windows-reach.json", "reason": "non-linux-runner", "status": "DEFERRED-TO-PR-CI", "windows_reach": "none"}
- runner-policy | LOCAL-PASS | {"command": ["/home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh", "--from", "/var/tmp/gc-merge-validate.lp3brz1q", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh", "--threshold", "15", "--max-wait", "1800", "--", "/home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh", "--bead", "ga-an6ox8kp", "--", "bash", "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/ci-required/runner-policy.sh"], "job": "runner-policy", "log": "/var/tmp/gc-gate-ga-an6ox8kp.4vqqx_ke/ci-required/runner-policy.txt", "rc": 0, "status": "LOCAL-PASS"}
windows_reach: windows-lane-test=none, independently computed from both package lists plus herdr and selector tests, including transitive test imports. credential-provider-windows NOT-TRIGGERED.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
The job run scripts retain every own run command, working directory and environment; Windows/macOS compile commands and runner policy ran sequentially through load/isolation/detached wrappers. Native Windows runtime tests await PR CI.

## Evidence integrity and handoff
Raw execution SHA256: 51a3c96e72e0c468ee4373e1eac2188adb902ecd58689faad6a5513d94ee0e40
Retained artifact hashes independently checked: 1262; mismatches: 0.
Raw C3 logs/XML, BEP, base comparison logs and job accounts are retained. Reviewer results are context, never reused as this gate execution.
This PASS authorizes PR-open only. MPR watches CI and requires CI / required plus every deferred job green at the exact head and validates the current merge result. New source requires review and a new gate. The deployer does not merge.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-an6ox8kp.c3/evidence
