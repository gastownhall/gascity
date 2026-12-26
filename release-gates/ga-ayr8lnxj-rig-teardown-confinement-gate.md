**Verdict:** **PASS**

Bead: ga-ayr8lnxj | Build: ga-j704cy.1 | Review: ga-auhxq702
Reviewed source: 8cfc73ce127960df43be6a621b17f5762ebb9c08
Pinned base: origin/main@6723d9ccbfc9722b739dd2f052b9635894ab3c5c
Gated merge: c3fe340dcc284cd524d63e4d5efb6a963670875f | tree: e59e2776b55136fe172a0e65112091c8beefecdb
deploy_mode: remote
gate_base_kind: current-tip
merge_state: clean (origin/main@6723d9ccbfc9722b739dd2f052b9635894ab3c5c)
merge_validation: pinned merge built/vetted and fully tested; live main rules verified GitHub merge_queue SQUASH/ALLGREEN with required status checks, and ci.yml/bazel.yml both trigger on merge_group. MPR owns exact-head clearance and conflict handling; any changed head requires a new gate. Proof: /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.context/merge-time-verified.json

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-auhxq702 closed PASS at the exact reviewed source; no carryover or reviewer-added commit. Source resolved as a git commit. |
| 2 | Acceptance | PASS | os.OpenRoot(city) and Root.RemoveAll(rel) confine rollback deletion; first containment gate and errors.Join/best-effort/zero-manifest contracts preserved. Final rig symlink unlinked, city root refused, symlinked city supported. Optional BeforeMkdir callback and pre-clone check narrow the creation race, with explicit residual documentation. 13 added tests and 21 unchanged containment/rollback/clone regressions PASS by name. fsys.FS and git.Clone signatures unchanged. |
| 3 | Tests and required CI | PASS | Primary full suite 163318 PASS / 0 FAIL / 624 non-owned SKIP. Five fresh remote phases; strict workflow verdict PASS/30 fresh shards; native 14/14 commands exit0. All six ci-required leaf jobs accounted below. |
| 4 | Review findings | PASS | Unresolved HIGH=0. Cosmetic historical phrasing and missing direct missing-city-root branch coverage are nonblocking review notes; missing-target no-op is covered. |
| 5 | Clean tree | PASS | Merge scratch clean; isolated publication adds only this gate record, with normal pre-commit active. |
| 6 | Merge/build/vet | PASS | Clean pinned merge; scratch commit made with hooks disabled. Isolated detached bazel build --config=remote-exec --noremote_local_fallback //... exit0, 1526 targets, nogo included. |
| 7 | Single theme | PASS | Seven files implement one rig filesystem containment hardening, associated tests and BUILD registrations. Four source commits cite confirmed build/re-review lineage; no unrelated or internal-agent path. |

test_cmd_scope: full-suite
test_cmd: ["/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh", "start", "--run-dir", "/var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3-run2", "--key", "e59e2776b55136fe172a0e65112091c8beefecdb", "--", "env", "GC_GATE_REMOTE_ENABLED=1", "GC_REMOTE_GATE_FLOOR_GIB=25", "GC_REMOTE_GATE_CAP=2", "ISOLATED_TEST_BEAD=ga-ayr8lnxj", "GC_GATE_DELTA=shadow", "GC_GATE_LOAD_DEFER_MAX=3", "/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh", "--repo", "/var/tmp/gc-merge-validate.uc1m6A", "--base", "6723d9ccbfc9722b739dd2f052b9635894ab3c5c", "--bead-json", "/var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.context/bead.json", "--owned", "/var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.context/diff-owned.txt", "--run-dir", "/var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3/evidence-2"]
test_counts: {"FAIL": 0, "PASS": 163318, "SKIP": 624}
diff_tests_executed: {"TestProvisionRigFromGitRechecksContainmentBeforeClone": "PASS", "TestProvision_BeforeMkdirAllowsCreation": "PASS", "TestProvision_BeforeMkdirRefusalPreventsDirCreation": "PASS", "TestProvision_BeforeMkdirSkippedWhenPathExists": "PASS", "TestRemoveRigDirConfinedMissingTargetIsNoOp": "PASS", "TestRemoveRigDirConfinedRefusesAncestorSwappedAfterValidation": "PASS", "TestRemoveRigDirConfinedRefusesAncestorSwappedToEscapingSymlink": "PASS", "TestRemoveRigDirConfinedRefusesCityRoot": "PASS", "TestRemoveRigDirConfinedRemovesContainedDir": "PASS", "TestRemoveRigDirConfinedUnderSymlinkedCity": "PASS", "TestRemoveRigDirConfinedUnlinksSymlinkedRigDirWithoutFollowing": "PASS", "TestRigProvisionDepsBeforeMkdirAssertsContainment": "PASS", "TestTeardownPartialRigRemovesRigUnderSymlinkedCity": "PASS"}
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3/evidence-2/remote/logs
platform_lane_log: n/a (no Windows-tagged owned test)
waiver_ref: none (gascity has no waiver path)
heavy_mode: none
fast_lane_order: ALL required policy/drift checks passed before this release-qualifying canonical chain. /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.context/final-chain-order.json
initial_full_run: retained as context, all tests passed; excluded from release qualification because storeclass policy was discovered afterwards. /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3/evidence
test_exec_mode: "remote-exec"
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 16, "results": 16, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 432, "results": 432, "retried": 0, "window_ok": true}}
fallback_reason: null
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 55.97642135620117, "waited_seconds": 0.001}
farm_test_seconds: 16045.274
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 95.193, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=13.38 load5=11.18 load15=23.74 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=11 max_load1=31.22 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 28.43 14.98 24.34 59/1574 58650"], "window": {"max_load1": "31.22", "over_threshold": 0, "readings": 11, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1462.879, "ok": true, "owed": true, "reason": "the change touches cmd/gc/BUILD.bazel", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
delta_gate: {"applied": false, "base": "6723d9ccbfc9722b739dd2f052b9635894ab3c5c", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "8cfc73ce127960df43be6a621b17f5762ebb9c08", "merge": "c3fe340dcc284cd524d63e4d5efb6a963670875f", "mode": "shadow", "phases": {}, "plan_sha256": "9e0661ddb2f96a23051623af6745abf536eb1ced75e02118bfecc49a3856f0c4", "prior": null, "reason": "not-gate-pr", "tests": {}}
floor_test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3/evidence-2/remote/floor-logs
floor_topup_steps: full commands/exit statuses/logs retained in /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3/evidence-2/execution.json (floor_topup.steps)
floor_topup: complete; 14/14 commands exit0
floor_load: {"read_errors": 0, "run_max_load": 75.67, "run_mean_load": 73.63, "run_readings": 5, "run_start_load": 65.09, "threshold": 15, "wait_first_load": 30.56, "wait_max_load": 65.09, "wait_mean_load": 44.15, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 600}
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 65.09
run_max_load: 75.67
run_mean_load: 73.63
run_readings: 5

split_strict_raw_test_counts: {"FAIL": 382, "PASS": 20849, "SKIP": 155}
split_strict_verdict: PASS under the unchanged checked-in workflow known-failure contract (mol-deployer-gate SPLIT-STRICT LANE, gm-8cyef6). Raw expected failures are separate from primary counts; no waiver or new attribution. Zero new failing-test shards, ratchet failures, combined line-cap failures or missing reports.
split_strict_bep: {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 30, "results": 30, "retried": 0, "window_ok": true}
split_strict_test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3/evidence-2/remote/split-strict/logs
### split-strict
- ratchet: PASS (0 of 30 shard(s) failed; combined line caps failed in 0 package(s))
- tests: PASS (0 of 30 shard(s) with new failing tests)
- shards without a report: 0

skip_inventory: 880 raw events, 320 unchanged sites, 0 owned SKIP. Raw logs and canonical execution record unchanged.
skip_justification: Every skip function/site is NOT-OWNED, UNCHANGED and line_in_hunk=no. Six complete test-binary import closures answer changed shared helpers/inputs. All 510 reached events reproduce the identical SKIP/reason on the exact pinned base; remaining guards have no changed shared test input in reach.
skip_reason_corrections: [{"canonical_reason": "", "log": "/var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3/evidence-2/remote/logs/unit-e7f4116e9a278807bf1e.log", "method": "Go RUN/NAME/CONT context; raw log unchanged; proof inventory only", "package": "internal/dispatch", "raw_reason": "call_budget_test.go:537: ga-vnycm2.27: interrupted abort-scope converges with different skip metadata", "raw_reason_lines": [833], "raw_result_line": 909, "test": "TestCrashInjectionCallBudgetMolecule/fail"}]
shared_test_inputs: ["SHARED-HUNKS cmd/gc/api_state_rig_toctou_test.go: 1", "SHARED-HUNKS internal/rig/provision_before_mkdir_test.go: 1"]
fresh_base_comparison_events: {"integration-packages-gc_test-57737f": 74, "native-cmd-gc": 36, "split-strict-api_split_strict_test-060319": 3, "split-strict-gc_split_strict_test-83fd5c": 195, "unit-api_test-3831d8": 3, "unit-gc_sim_exec_test-fa4310": 4, "unit-gc_test-57737f": 195}
skip_proofs: /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.context/not-owned-skip-evidence.json; shared-test-import-closures.json; all-skip-site-proofs.json
failure_attribution: none in primary suite; separate strict profile judged by its unchanged CI contract.
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a13, head rbe-a02)

policy_lane: gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix" PASS.
drift_lane: format/schema/docs targets, four make guards, make bazel-sync plus git diff --exit-code all PASS. Four separate fresh views, before suite.
hooks: core.hooksPath OK: .githooks gates are active.
known_red_precheck: known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)
ci_lane_run: n/a (no CI-config change)
ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.uc1m6A 6723d9ccbfc9722b739dd2f052b9635894ab3c5c 8cfc73ce127960df43be6a621b17f5762ebb9c08 fork; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs. CI path suite_mode=filtered; primary gate stayed full-suite.
supplemental_required_policy_lane: storeclass baseline census consistency and trusted-base growth gate PASS. Trusted binary built from 6723d9ccbfc9722b739dd2f052b9635894ab3c5c; evaluated identical gated merge c3fe340dcc284cd524d63e4d5efb6a963670875f; no allow-raise flag, no rewrite flags, tree unchanged. /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.storeclass-policy/result.json; /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.storeclass-policy/output.txt
policy_timing_disclosure: storeclass required check lies outside ci-required and was discovered after an initial full passing run. That immutable run is retained as context. A fresh complete standard chain was then launched after ALL policy/drift checks passed, restoring fast-lane-first order before release qualification. Code/config unchanged.
ci_required_accounting: runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py from merge scratch; exit 0; /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.ci-required/runner-policy.log
ci_required_accounting: changes | LOCAL-PASS | python3 ci_required_triggers.py /var/tmp/gc-merge-validate.uc1m6A 6723d9ccbfc9722b739dd2f052b9635894ab3c5c 8cfc73ce127960df43be6a621b17f5762ebb9c08 fork; exit 0; /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.ci-required/closure.txt
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
ci_required_accounting: pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
ci_required_accounting: windows-lane | LOCAL-PASS | Four literal workflow run blocks (full Windows/Darwin module and Windows nogo-analyzer builds/test compilation), in a fresh view behind the load gate and isolation wrapper; command exit 0; /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.ci-required/windows-lane-output.txt
ci_required_accounting: windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; own seven-root default/integration Windows test-binary closure reaches [] (empty reach, no Windows vet required). /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.ci-required/windows-native-reach.json
windows_reach: windows-lane-test own default/integration test-binary closure: []; see own reach/vet evidence. credential-provider-windows NOT-TRIGGERED per tool.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Merge only when CI / required and the deferred native-Windows job succeed on the actual PR head.
windows-lane: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.uc1m6A head=c3fe340dcc28 tree=e59e2776b551 dir=/var/tmp/gc-fresh-tree.Tu7b4d modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.uc1m6A,bazel-out
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=18.83 run_max_load=28.10 run_mean_load=24.79 run_readings=8 wait_first_load=114.06 wait_max_load=133.59 wait_mean_load=75.09 wait_readings=61 read_errors=0

GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3/evidence-2/remote/logs logs=575 logs_with_results=506
test_counts: PASS=163318 FAIL=0 SKIP=624
  (top-level result lines, column 0, summed over the 575 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestProvisionRigFromGitRechecksContainmentBeforeClone PASS (integration-packages-e4245ddf6a37030111bc.log, unit-cd6930bb0d0da8646500.log)
  TestRemoveRigDirConfinedMissingTargetIsNoOp PASS (integration-packages-b72a67a2f9444af705e3.log, unit-fd986cf5bab8709b8d45.log)
  TestRemoveRigDirConfinedRefusesAncestorSwappedAfterValidation PASS (integration-packages-e5330b8c981927473156.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestRemoveRigDirConfinedRefusesAncestorSwappedToEscapingSymlink PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-752a0bf25b15b465517a.log)
  TestRemoveRigDirConfinedRefusesCityRoot PASS (integration-packages-12697e2ea0d32c278115.log, unit-f93a0ca96ccc61d0cae9.log)
  TestRemoveRigDirConfinedRemovesContainedDir PASS (integration-packages-830685c60d0c2dd88567.log, unit-d9e667428f972d067bd3.log)
  TestRemoveRigDirConfinedUnderSymlinkedCity PASS (integration-packages-9326181a736eb30b71ca.log, unit-912ab643330b35bd0b6b.log)
  TestRemoveRigDirConfinedUnlinksSymlinkedRigDirWithoutFollowing PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-abd97d2cb9b450225d57.log)
  TestRigProvisionDepsBeforeMkdirAssertsContainment PASS (integration-packages-821a75e4a503601af052.log, unit-5a9df316125cd0aeff2e.log)
  TestTeardownPartialRigRemovesRigUnderSymlinkedCity PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-088cc38d26d094729229.log)
  TestProvision_BeforeMkdirAllowsCreation PASS (unit-9466c16e945cf9efb308.log)
  TestProvision_BeforeMkdirRefusalPreventsDirCreation PASS (unit-9466c16e945cf9efb308.log)
  TestProvision_BeforeMkdirSkippedWhenPathExists PASS (unit-9466c16e945cf9efb308.log)
GATE_TEST_EVIDENCE_RESULT ok: 13 diff-owned tests verified by name

Additional unchanged acceptance regression account (the reader labels its input generically; these 21 are not added/modified tests):
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3/evidence-2/remote/logs logs=575 logs_with_results=506
test_counts: PASS=163318 FAIL=0 SKIP=624
  (top-level result lines, column 0, summed over the 575 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestAssertRigPathWithinCityRejectsSymlinkEscape PASS (integration-packages-bc482d2ae768251ad47f.log, unit-637c74c578a2b17fc654.log)
  TestBothContainmentPassesRejectSymlinkEscapeIndependently PASS (integration-packages-18745ddf7d62465654f5.log, unit-423c6a0da1986b90e9a7.log)
  TestSymlinkAwareContainmentIsLoadBearing PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-1ab526405ace21879f85.log)
  TestControllerStateCreateRigRejectsSymlinkEscape PASS (integration-packages-b72a67a2f9444af705e3.log, unit-fd986cf5bab8709b8d45.log)
  TestProvisionRigFromGitRejectsSymlinkEscape PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-752a0bf25b15b465517a.log)
  TestTeardownPartialRigRefusesUncanonicalizablePathThroughGlue PASS (integration-packages-e5330b8c981927473156.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestAssertRigPathWithinCityAcceptsResolvedTargetUnderSymlinkedCity PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-abd97d2cb9b450225d57.log)
  TestAssertRigPathWithinCityAcceptsWhenBothSidesResolved PASS (integration-packages-12697e2ea0d32c278115.log, unit-f93a0ca96ccc61d0cae9.log)
  TestTeardownPartialRigRemovesDirAndDropsDB PASS (integration-packages-9326181a736eb30b71ca.log, unit-912ab643330b35bd0b6b.log)
  TestTeardownPartialRigRederivesDoltDBFromDisk PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-088cc38d26d094729229.log)
  TestTeardownPartialRigZeroManifestIsNoOp PASS (integration-packages-e4245ddf6a37030111bc.log, unit-cd6930bb0d0da8646500.log)
  TestProvisionRigFromGitRejectsPreexistingPath PASS (integration-packages-074fc6c34a1fb2577127.log, unit-f679cd2551fcc64525aa.log)
  TestProvisionRigFromGitManifestsThenWrapsCloneError PASS (integration-packages-75af79934639abaae69c.log, unit-23e7d9fc763496dd8095.log)
  TestProvisionRigFromGitAbortsWhenPreCloneManifestPersistFails PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-2bde55fab377f50b4739.log)
  TestProvisionRigFromGitRejectsEscapingRelativePath PASS (integration-packages-509ef0a6cd81866833cc.log, unit-64014bc0bb3833bc198c.log)
  TestProvisionRigFromGitRejectsAbsoluteClientPath PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-493754ea2d5b4d8858c8.log)
  TestProvisionRigFromGitRejectsSymlinkedParent PASS (integration-packages-568812e4d525bdd1f974.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestTeardownPartialRigRefusesEscapingDir PASS (integration-packages-75f7330b9b673df65e4f.log, unit-3d6d3036a2f5902472b5.log)
  TestTeardownPartialRigRefusesCityDatabaseDrop PASS (integration-packages-cb110414c557c0928e82.log, unit-27b23e708b477fce4dad.log)
  TestTeardownPartialRigGuardsLegacyHQForEveryCity PASS (integration-packages-bc482d2ae768251ad47f.log, unit-637c74c578a2b17fc654.log)
  TestTeardownPartialRigRefusesOtherRigDatabaseDrop PASS (integration-packages-18745ddf7d62465654f5.log, unit-423c6a0da1986b90e9a7.log)
GATE_TEST_EVIDENCE_RESULT ok: 21 diff-owned tests verified by name

Nonblocking limitation: creation checks narrow rather than close same-user TOCTOU; full Root-shaped FS and post-clone redesign is outside this reviewed change.
Retained artifact: /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3/evidence-2/execution.json; SHA256 fdb2e7a1187c84e6d16473abeb1e801ec147b3c4d78a22b6c1689d2be3da2c94
Retained artifact: /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.context/not-owned-skip-evidence.json; SHA256 bd7af5c165eac533c0ab098644c6974a3aa4aae1dd4b8ad6d574c788b670715f
Retained artifact: /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.ci-required/accounting.json; SHA256 3803bfc0ec4514663ddee857b7dafc6240d6b520d7ae5b431832195ca02069fb

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-ayr8lnxj.c3/evidence-2
