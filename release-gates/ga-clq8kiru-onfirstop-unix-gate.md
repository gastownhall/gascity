# Unix constraint for the FIFO runtime helper release gate

**Verdict:** **PASS**

Bead ga-clq8kiru; build ga-2rypunf4; review ga-cxu4x445.
Reviewed source: c4b6be7771847fc22117810abff54b69eb923169
Gate base: 20dfdcfb68ef307b35eebd161492edb78b453975
Scratch merge: fb770401932aaf8950ed440144502a964c0285ca; tree ca744aba7ea17432ea1b26af031ea11a95c7704f.
DEPLOY_MODE=remote; BASE_REF=origin/main; PUSH_REMOTE=fork.

| # | Criterion | Evidence |
|---|---|---|
| 1 | Review PASS | PASS — closed review binds the exact resolved source; no carryover or test repin. |
| 2 | Acceptance | PASS — helper body and moved tests verbatim; Unix constraints and callers verified; Linux name multisets equal the base; Windows type-check control improves as required. Details below. |
| 3 | Tests | PASS with the explicitly attributed non-owned pruning race below. Complete canonical five-phase suite and native floor; all four owned tests PASS by name; skip and required-job accounting complete. |
| 4 | HIGH findings | PASS — zero unresolved HIGH findings. |
| 5 | Branch clean | PASS — isolated deploy branch contains only the reviewed source plus its committed gate record; clean-tree/source guards required at publication. |
| 6 | Merge validation | PASS — make vet/nogo and Bazel link builds of gc, gc_test and gc-osc7501 exit0 on the pinned clean merge. |
| 7 | One theme | PASS —13 files relocate one Unix-only helper and exactly its callers, with generated build/census updates. |

merge_state: clean (origin/main@20dfdcfb68ef307b35eebd161492edb78b453975)
gate_base_kind: current-tip
fast_lane: PASS before suite — format, pinned policy, generated drift and complexity-diff in separate fresh views.
policy_lane: make -k check ran in canonical unit phase; only its test target failed on the attributed test. Other shell/policy guards completed. No second full suite was run to replace this failure.
complexity_diff: pinned base diff reports no threshold changes. Full make complexity-check output is byte-identical between base and merged head (zero-growth form ii); both raw exit statuses retained.
heavy_mode: none
delta_gate: {"applied": false, "base": "20dfdcfb68ef307b35eebd161492edb78b453975", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "c4b6be7771847fc22117810abff54b69eb923169", "merge": "fb770401932aaf8950ed440144502a964c0285ca", "mode": "shadow", "phases": {}, "plan_sha256": "399aa81020c7b367d798a2daac3a892f49d6b9e5b20796752cca8b04f05e58a7", "prior": null, "reason": "not-gate-pr", "tests": {}}
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
waiver_ref: none

## Test evidence

test_cmd: gate-criterion3.sh — canonical unit make -k check/Bazel //..., acceptance, integration-packages, full integration minus the computed latency list, separate latency leg; no test-result cache or local fallback in every farm phase.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 160012 PASS, 1 FAIL, 618 SKIP (top-level lines; repeated jobs counted separately).
raw_engine_result: exit80; criterion3_valid=false; criterion3_valid_if_attributed=true. Raw execution.json is unchanged. Each pending failure is attributed below, not erased.
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 15, "results": 15, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 427, "results": 427, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: None
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 44.25233840942383, "waited_seconds": 0.001}
farm_test_seconds: 14354.118
owned_topup: []
floor_topup: complete; 16/16 steps exit0; includes every environment-absence package plus beadstest, Darwin compile and runner self-tests. Load: {"read_errors": 0, "run_max_load": 26.05, "run_mean_load": 21.47, "run_readings": 9, "run_start_load": 13.36, "threshold": 15, "wait_first_load": 13.36, "wait_max_load": 13.36, "wait_mean_load": 13.36, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}. Slot: {"outcome": "released", "released": true}.
latency_leg: complete; both named budget tests PASS under the farm probe; full attempts/windows retained in execution.json.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-clq8kiru.c3/evidence/remote/logs
skip_inventory: {"environment-absence": 90, "other": 514} remote events; residual native skips separately inventoried. All owned tests PASS. Environment-absence packages retried in native floor; other skips are deliberate capability/lane/helper conditions or external prerequisites, not changed helper behavior.
skip_justification: all remote/native source sites UNCHANGED with line_in_hunk=no. Ordinary and integration test-binary import closures computed for 42 packages; reached shared/helper/production paths: {"cmd/gc": ["internal/runtime/rppcheck/rppcheck_test.go", "internal/runtime/runtimecapability/runner_test.go", "internal/runtime/runtimecontract/reference/onfirstop_unix.go", "internal/runtime/runtimecontract/reference/reference.go", "internal/runtime/runtimecontract/runner_onfirstop_unix_test.go", "internal/runtime/runtimecontract/runner_test.go"], "internal/runtime/exec": ["internal/runtime/runtimecontract/reference/onfirstop_unix.go", "internal/runtime/runtimecontract/reference/reference.go"], "internal/runtime/runtimetest": ["internal/runtime/runtimecontract/reference/onfirstop_unix.go", "internal/runtime/runtimecontract/reference/reference.go"], "internal/session": ["internal/runtime/runtimecontract/reference/onfirstop_unix.go", "internal/runtime/runtimecontract/reference/reference.go"], "internal/worker/workertest": ["internal/runtime/runtimecontract/reference/onfirstop_unix.go", "internal/runtime/runtimecontract/reference/reference.go"]}. Every reached skip multiset is compared at the pinned base under the same command/configuration, with results below. Nonreached skip conditions cannot execute any changed helper. Source explain blocks, sites, import closures and reasons retained.

diff_tests_executed:
  TestRun_CanceledBareRunSendsServerStopToItsPrivateCity PASS (unit-0d931f48d021ead6d5e9.log)
  TestRun_CanceledProvisionLaunchStopsItsSession PASS (unit-0d931f48d021ead6d5e9.log)
  TestCanceledRunOutsideACitySendsServerStopToItsPrivateCity PASS (unit-7df78e171c2829b4d272.log)
  TestCanceledBareRunSendsServerStopToItsPrivateCity PASS (unit-5e9a2b2178bc4cbe188a.log)

failure_attribution: TestGoTestObservableConcurrentRunsKeepDistinctLogs -> ga-37v8laxt.
Clause1: scripts/go_test_observable_test.go:945 on the tested merge is UNCHANGED, line_in_hunk=no, func_touched=no, shared_hunks_in_file=0; entire scripts diff base-to-merge empty.
Clause2: opened existing tracker (created2026-11-11), read its exact find/prune expired.jsonl signature and prior sightings; appended this run. First hit on this deploy; no failed-test rerun.
Clause3(a): full scripts test-binary import closure has no nearest package directory of any changed non-test input. Its fixture runs the unchanged observable shell wrapper with fake Go JSON; the affected runtime helper is unreachable. Proof and source fixture retained.
Clause4: no scripts package path overlap. Resource call totals unchanged; only a listener_helper file-row relocation. No inconclusive exception or waiver used.
The exact merged-tree site proof is retained in failure-site-merged.txt.

skip-proof-v2/compare-0.txt: COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a01)
COMPARE-SUMMARY head_skips=68 judged=68 pre-existing=68 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
skip-proof-v2/compare-1.txt: COMPARE-SUMMARY head_skips=12 judged=12 pre-existing=12 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
skip-proof-v2/compare-2.txt: COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
skip-proof-v2/compare-3.txt: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
skip-proof-v2/compare-4.txt: COMPARE-SUMMARY head_skips=189 judged=189 pre-existing=189 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
skip-proof-v2/compare-5.txt: COMPARE-SUMMARY head_skips=12 judged=12 pre-existing=12 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
skip-proof-v2/compare-6.txt: COMPARE-SUMMARY head_skips=39 judged=39 pre-existing=39 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
skip-proof-v2/compare-7.txt: COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
skip-proof-v2/compare-8.txt: COMPARE-SUMMARY head_skips=108 judged=108 pre-existing=108 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
native-skip-proof-v2/compare-0.txt: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
native-skip-proof-v2/compare-1.txt: COMPARE-SUMMARY head_skips=21 judged=21 pre-existing=21 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

## Load evidence

remote C3 client (class remote, not farm-worker load): LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=18.09 run_max_load=26.05 run_mean_load=16.74 run_readings=50 wait_first_load=18.09 wait_max_load=18.09 wait_mean_load=18.09 wait_readings=1 read_errors=0
Windows base source proof: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=26.06 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=21.12 wait_max_load=26.06 wait_mean_load=18.98 wait_readings=21 read_errors=0
Windows head source proof: LOAD_GATE_SUMMARY threshold=15 waited_seconds=601 wait_timed_out=1 run_start_load=25.24 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=27.98 wait_max_load=30.32 wait_mean_load=26.94 wait_readings=21 read_errors=0
CI windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=46.66 run_max_load=59.12 run_mean_load=56.56 run_readings=8 wait_first_load=24.84 wait_max_load=46.66 wait_mean_load=26.59 wait_readings=61 read_errors=0
remote skip baseline (class remote): LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=44.47 run_max_load=42.76 run_mean_load=37.19 run_readings=6 wait_first_load=44.47 wait_max_load=44.47 wait_mean_load=44.47 wait_readings=1 read_errors=0
native skip baseline: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=22.77 run_max_load=26.76 run_mean_load=24.03 run_readings=3 wait_first_load=30.18 wait_max_load=30.18 wait_mean_load=25.32 wait_readings=21 read_errors=0

## Acceptance and CI accounting

OnFirstOp function body is byte-identical; only the required Unix/FIFO/shell doc sentence changes. All four moved test bodies and cancel helper are verbatim. Definition/callers start with //go:build unix; git grep finds no other caller. No runtime skip, Windows-only test, new API or native-Windows allowlist edit.
Linux per-target base/head PASS-name multisets are equal: {"internal/runtime/rppcheck": 81, "internal/runtime/runtimecapability": 12, "internal/runtime/runtimecontract": 250}; no owned skip. All resource call sums unchanged; listener_helper file rows27 to28 because its moved call occupies another file. Bazel files regenerate without drift.
Windows was TYPE-CHECKED, NOT RUN. Per-package controls additionally show reference=1 in every base importing root and none in every head root (the all-root invocation suppresses root packages from its dependency summary by design). Positive base control reports syscall.Mkfifo at reference.go:423; merged head reports zero reference-root errors and no undefined reference.OnFirstOp, no new error or changed-file diagnostic. Linux/Darwin select all moved files; Windows excludes them. This is NOT a clean Windows build: fshost.go:256 syscall.Kill and internal/runtime/exec remain (ga-3jwum92d). The separate Windows allowlist and Darwin whole-module compile job passes, without native execution claims.

ci_required_closure: ci_required_triggers.py /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/merge 20dfdcfb68ef307b35eebd161492edb78b453975 c4b6be7771847fc22117810abff54b69eb923169 fork; workflow blob fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612; 6 LEAF jobs (check aggregator receives no leaf status).
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | Trigger-tool exit0; /var/tmp/gc-heavy-gate/runs/ga-clq8kiru.ci-required/closure.txt |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= python3 .github/workflows/scripts/runner_policy.py exit0; runner-policy.log and .out |
| credential-provider-windows | NOT-TRIGGERED | Exact false-filter row retained in closure.txt |
| pack-gate | NOT-TRIGGERED | Exact false-filter row retained in closure.txt |
| windows-lane | LOCAL-PASS | Exact four workflow commands, same env/working directories, detached/fresh/load-gated/isolated; exit0 in windows-lane-result.txt. Windows allowlist build/test/nogo compile and Darwin whole-module/test compile only. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Resolved blacksmith-4vcpu-windows-2025; independent closure has 10 module directories and no changed path. |

windows_reach: none (native windows-lane-test closure computed independently)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

## Retained evidence

Full execution retained: 6118 lines; /var/tmp/gc-heavy-gate/runs/ga-clq8kiru.c3/evidence/execution.json; SHA256 aad8f225f12e27d1ebce7b7efd3ae4c0a4b0db7438ff3ebefef0b623465ec263.

Full final test audit retained: 11 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/final-test-evidence.txt; SHA256 e03df001f935aff1a59a0e91d65a813e53d6c182a64ccc740628b06a320eaf93.

Full source acceptance retained: 1 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/acceptance-source.txt; SHA256 8e742d6f64ba42a54613864c4053749da312473e71a94ee6b5eedf438a256861.

Full root controls retained: 12 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/root-controls/result.json; SHA256 280369453d0a2390c292edf4c0cf16666313a2f61e8f60d7925066804193d2c2.

Full raw Linux PASS names retained: 705 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/raw-pass-name-proof.json; SHA256 720f75de0e1d50dfa675f7851d65e71775cd7b65f1322a8ba0f1db23ac45d60f.

Full acceptance result retained: 4 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/acceptance-proof/result.json; SHA256 cab6129e8fdf324696c65f1ff00ed6465a8b34ac872addf29924f6b760cf044d.

Full Linux names retained: 709 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/acceptance-proof/linux-name-sets.json; SHA256 dd5742635fe5901cfa1fbc3a986496fd530b6459755f0675667c8e8a9ef9e1f2.

Full Windows base retained: 14 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/acceptance-proof/base.txt; SHA256 f142c988c5082a6212f02ad059520a0b58d84c9dcfdcd4291b95b176cbed8688.

Full Windows head retained: 13 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/acceptance-proof/head.txt; SHA256 806ccf4513513721b517ea35ff729b154615fe09afbabf9ca0483954a2a5ba8f.

Full fast lane retained: 163 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/fast-result.txt; SHA256 eaf119b35fb516f5c5342e95647ed881d07df67e88f7d96c19aa6f1eea591ff0.

Full base complexity retained: 275 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/complexity-base.txt; SHA256 e5fa50a40c110bb56aaf4f082a9675daee7c275ed175a0f36a04e3b481980dca.

Full head complexity retained: 275 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/complexity-merge.txt; SHA256 e5fa50a40c110bb56aaf4f082a9675daee7c275ed175a0f36a04e3b481980dca.

Full failure attribution retained: 26 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/failure-attribution.json; SHA256 f848314d8258e785a8326e71fea25a228590d751ddd64bbbfc742a5118fba657.

Full failure site retained: 1 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/failure-site-merged.txt; SHA256 65a2e714ca7b1105e00e51885e83db55dbef462aa0b9e946afc3a6575e008cf4.

Full remote skip sites retained: 319 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/skip-proof-v2/sites.txt; SHA256 bf5013f6a91bc493a631bae480dcb0dc3b46b2350c7abe77d1d77b36de17a22d.

Full native skip sites retained: 45 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/native-skip-proof-v2/sites.txt; SHA256 fab90da0e03590bc2fe97f49f38752c090cd25a773ded1bca53c2c4c7ca1f8d4.

Full native skip inventory retained: 434 lines; /var/tmp/gc-gate-ga-clq8kiru-g4fms2e5/native-skip-inventory.json; SHA256 db89a5d8838b50764babd019d1f53d27a2070bf0165d259333e084e5590e7f00.

