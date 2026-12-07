**Verdict:** **PASS**

Bead: ga-azt3mlq8 | Reviewed source: 2f0008cd77ec0b1be2851173ce3006f477f1d82e
Pinned base: origin/main@7f7f3f5d98f16b224f9ee557112cb8e9d99a7530
Gated merge: 7eea447d95dc674ea302a9dfb1cf59458729b08b | tree: 1b33612bae8e550622c85999fbb8652308ae4a3c
deploy_mode: remote
gate_base_kind: current-tip
merge_state: clean (origin/main@7f7f3f5d98f16b224f9ee557112cb8e9d99a7530)
merge_validation: pinned merge built/vetted first and tested here. MPR owns final merged-result validation against current main.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-5ej4icif closed PASS at the exact source. Official reviewer-added-tests check verifies one additive test commit on its reviewed parent, files=cmd/gc/doctor_unreachable_routed_work_test.go. Current identity scan clean, 1 new commit. |
| 2 | Acceptance | PASS | Report-only warning filters open/unassigned/routed Ready-excluded beads, exempts deliberate gates, scans city/non-suspended rigs/relocated graph binding at TierBoth; no writes or demand/order/type changes. Merged count/list26 and two-rig skipped count32 agree. Eight owned tests PASS. Read-only fleet smoke exit0 found only verified stranded step ga-6visv1yg, no false positives. |
| 3 | Tests and required CI | PASS | Primary full suite 163319 PASS / 0 FAIL / 624 non-owned SKIP. Five fresh remote phases; strict workflow verdict PASS/30 fresh shards; native14/14 exit0. All6 ci-required leaf jobs accounted below. |
| 4 | Review findings | PASS | Unresolved HIGH=0. Nonblocking graph-read-error and combined skip-suffix test gaps disclosed; tested sibling error handling and N=0 suffix behavior stand. |
| 5 | Clean tree | PASS | Merge scratch clean. Publication adds only this gate record on the isolated reviewed-source branch; normal pre-commit remains active. |
| 6 | Merge/build/vet | PASS | Clean pinned merge, scratch commit hooks disabled. bazel build --config=remote-exec --noremote_local_fallback //... PASS, 1526 targets including nogo. |
| 7 | Single theme | PASS | Seven files in cmd/gc add one read-only doctor diagnostic and its registration, tests, count and golden. No unrelated theme or agent-internal paths. |

reviewer_tests_verified: a1bbbdf7159f81a13eaae673972a59e0951257e1 -> 2f0008cd77ec0b1be2851173ce3006f477f1d82e files=cmd/gc/doctor_unreachable_routed_work_test.go
test_cmd_scope: full-suite
test_cmd: ["/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh", "start", "--run-dir", "/var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.c3-run2", "--key", "1b33612bae8e550622c85999fbb8652308ae4a3c", "--", "env", "GC_GATE_REMOTE_ENABLED=1", "GC_REMOTE_GATE_FLOOR_GIB=25", "GC_REMOTE_GATE_CAP=2", "ISOLATED_TEST_BEAD=ga-azt3mlq8", "GC_GATE_DELTA=shadow", "GC_GATE_LOAD_DEFER_MAX=3", "/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh", "--repo", "/var/tmp/gc-merge-validate.NJbwVC", "--base", "7f7f3f5d98f16b224f9ee557112cb8e9d99a7530", "--bead-json", "/var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.context/bead-array.json", "--owned", "/var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.c3/diff-owned.txt", "--run-dir", "/var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.c3/evidence-2"]
test_counts: {"FAIL": 0, "PASS": 163319, "SKIP": 624}
diff_tests_executed: {"TestBuildDoctorChecks_SkipsStoreChecksWhenStoreUnreachable": "PASS", "TestUnreachableRoutedWorkFlagsReadyExcludedRoutedBead": "PASS", "TestUnreachableRoutedWorkIgnoresBeadsThatCanStillRun": "PASS", "TestUnreachableRoutedWorkIsReportOnly": "PASS", "TestUnreachableRoutedWorkOmitsSkipSuffixWhenNothingWasSkipped": "PASS", "TestUnreachableRoutedWorkReportsUnreadableStore": "PASS", "TestUnreachableRoutedWorkScansTheGraphBindingOnASplitCity": "PASS", "TestUnreachableRoutedWorkScansTheGraphBindingWispTier": "PASS"}
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.c3/evidence-2/remote/logs
platform_lane_log: n/a (no Windows-tagged owned test)
waiver_ref: none (gascity has no waiver path)
heavy_mode: none
test_exec_mode: "remote-exec"
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 16, "results": 16, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 432, "results": 432, "retried": 0, "window_ok": true}}
fallback_reason: null
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 59.28683853149414, "waited_seconds": 0.001}
farm_test_seconds: 15669.669
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 105.232, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=56.51 load5=80.95 load15=46.41 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=20s load1=48.90 load5=77.61 load15=46.04 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=10 max_load1=48.90 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 35.26 69.94 44.94 9/1170 58867"], "window": {"max_load1": "48.90", "over_threshold": 0, "readings": 10, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1466.614, "ok": true, "owed": true, "reason": "the change touches cmd/gc/BUILD.bazel", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
delta_gate: {"applied": false, "base": "7f7f3f5d98f16b224f9ee557112cb8e9d99a7530", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "2f0008cd77ec0b1be2851173ce3006f477f1d82e", "merge": "7eea447d95dc674ea302a9dfb1cf59458729b08b", "mode": "shadow", "phases": {}, "plan_sha256": "accfbe99f55d78ca17d3047486c662bd6f53905b06e6728ebf7ef45e2034c858", "prior": null, "reason": "not-gate-pr", "tests": {}}
floor_topup: complete, 14/14 commands exit0
floor_load: {"read_errors": 0, "run_max_load": 63.8, "run_mean_load": 53.59, "run_readings": 9, "run_start_load": 63.49, "threshold": 15, "wait_first_load": 85.56, "wait_max_load": 85.56, "wait_mean_load": 73.91, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 600}
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 63.49
run_max_load: 63.8
run_mean_load: 53.59
run_readings: 9

split_strict_raw_test_counts: {"FAIL": 382, "PASS": 20846, "SKIP": 155}
split_strict_verdict: PASS under the unchanged checked-in workflow known-failure contract (mol-deployer-gate SPLIT-STRICT LANE, gm-8cyef6). Raw expected failures are separate from the primary counts and are neither a new attribution nor a waiver. Zero new failing-test shards, ratchet failures, combined line-cap failures or missing reports.
split_strict_bep: {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 30, "results": 30, "retried": 0, "window_ok": true}
split_strict_test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.c3/evidence-2/remote/split-strict/logs
### split-strict
- ratchet: PASS (0 of 30 shard(s) failed; combined line caps failed in 0 package(s))
- tests: PASS (0 of 30 shard(s) with new failing tests)
- shards without a report: 0

skip_inventory: 880 raw skip events across primary/native and strict-profile logs, 320 unchanged sites, 0 owned SKIP. One empty canonical reason recovered from original RUN/NAME/CONT context only in the proof inventory; raw logs and canonical execution record unchanged.
skip_justification: Every skip function/site is NOT-OWNED, UNCHANGED and line_in_hunk=no. Six complete test-binary import closures answer every shared helper/input. All504 reached events reproduce identical SKIP/reasons at the exact pinned base; remaining guards have no changed shared test input in reach.
shared_test_inputs: ["SHARED-HUNKS cmd/gc/doctor_store_preflight_test.go: 1", "SHARED-HUNKS cmd/gc/doctor_unreachable_routed_work_test.go: 1"]
fresh_base_comparison_events: {"integration-packages-gc_test-57737f": 74, "native-cmd-gc": 36, "split-strict-gc_split_strict_test-83fd5c": 195, "unit-gc_sim_exec_test-fa4310": 4, "unit-gc_test-57737f": 195}
skip_proofs: /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.context/not-owned-skip-evidence.json; shared-test-import-closures.json; all-skip-site-proofs.json
failure_attribution: none in the primary suite; separate strict profile judged by its unchanged CI contract.
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a08, head rbe-a12)

policy_lane: gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix" PASS.
drift_lane: format/schema/docs targets, four make guards, make bazel-sync plus git diff --exit-code all PASS. Four checks each used a fresh view before suite launch.
hooks: make check-hooks PASS; gate-record commit runs normal pre-commit.
known_red_precheck: known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)
ci_lane_run: n/a (no CI-config change)
ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.NJbwVC 7f7f3f5d98f16b224f9ee557112cb8e9d99a7530 2f0008cd77ec0b1be2851173ce3006f477f1d82e fork; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47;6 LEAF jobs. CI suite_mode=filtered; primary gate stayed full-suite.
ci_required_accounting: runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py from merge scratch; exit 0; /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.ci-required/runner-policy.log
ci_required_accounting: changes | LOCAL-PASS | python3 ci_required_triggers.py /var/tmp/gc-merge-validate.NJbwVC 7f7f3f5d98f16b224f9ee557112cb8e9d99a7530 2f0008cd77ec0b1be2851173ce3006f477f1d82e fork; exit 0; /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.ci-required/closure.txt
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
ci_required_accounting: pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
ci_required_accounting: windows-lane | LOCAL-PASS | Four literal workflow run blocks (full Windows/Darwin module and Windows nogo-analyzer builds/test compilation), in a fresh view behind the load gate and isolation wrapper; command exit 0; /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.ci-required/windows-lane-output.txt
ci_required_accounting: windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; own seven-root default/integration Windows test-binary closure reaches [] (empty reach, no Windows vet required). /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.ci-required/windows-native-reach.json
windows_reach: windows-lane-test own seven-root default/integration Windows closure: [] (none); credential-provider-windows NOT-TRIGGERED per tool row. No added Windows vet required for empty reach.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Merge only when CI / required and the deferred native-Windows job succeed on the actual PR head.
windows-lane: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.NJbwVC head=7eea447d95dc tree=1b33612bae8e dir=/var/tmp/gc-fresh-tree.NBsGhC modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.NJbwVC,bazel-out
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.14 run_max_load=22.10 run_mean_load=17.91 run_readings=7 wait_first_load=13.14 wait_max_load=13.14 wait_mean_load=13.14 wait_readings=1 read_errors=0

retired_setup_attempt: {"input_path": "/var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.context/bead.json", "input_sha256": "c791758d53286df80111b015127c4646785fb7d92cb2c19edd2500658a8bb26c", "no_execution_record": true, "reason": "deployer supplied a JSON object where deploy-test-mode expects the bd show array", "reproduction": "jq Cannot index object with number; selection local/not-own-author:no-deploy-commit; stopped during load wait, no suite launched", "retired_run": "/var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.c3", "service_state": "inactive", "test_bep_count": 0, "test_log_count": 0}
setup_correction: original object-shaped bead JSON chose local/no-deploy-commit; stopped by captured service unit during load wait before any test. Kept all original logs/input. Correct array input independently selected remote-exec; the fresh evidence-2 directory alone supplies this verdict.

GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.c3/evidence-2/remote/logs logs=575 logs_with_results=506
test_counts: PASS=163319 FAIL=0 SKIP=624
  (top-level result lines, column 0, summed over the 575 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestBuildDoctorChecks_SkipsStoreChecksWhenStoreUnreachable PASS (integration-packages-830685c60d0c2dd88567.log, unit-f679cd2551fcc64525aa.log)
  TestUnreachableRoutedWorkFlagsReadyExcludedRoutedBead PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestUnreachableRoutedWorkIgnoresBeadsThatCanStillRun PASS (integration-packages-e4245ddf6a37030111bc.log, unit-3d6d3036a2f5902472b5.log)
  TestUnreachableRoutedWorkIsReportOnly PASS (integration-packages-821a75e4a503601af052.log, unit-27b23e708b477fce4dad.log)
  TestUnreachableRoutedWorkOmitsSkipSuffixWhenNothingWasSkipped PASS (integration-packages-75af79934639abaae69c.log, unit-1ab526405ace21879f85.log)
  TestUnreachableRoutedWorkReportsUnreadableStore PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-637c74c578a2b17fc654.log)
  TestUnreachableRoutedWorkScansTheGraphBindingOnASplitCity PASS (integration-packages-074fc6c34a1fb2577127.log, unit-423c6a0da1986b90e9a7.log)
  TestUnreachableRoutedWorkScansTheGraphBindingWispTier PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-d9e667428f972d067bd3.log)
GATE_TEST_EVIDENCE_RESULT ok: 8 diff-owned tests verified by name

Fleet smoke: {"blocking_failed": 0, "failed": 0, "fixed": 0, "ok": true, "passed": 0, "results": [{"details": ["rig gascity bead ga-6visv1yg (type step) is routed to \"gascity/validator\": the controller's demand probe cannot see type step, so \"gascity/validator\" will never be woken by it even though gc hook displays it"], "fix_hint": "close each stale bead, or re-create the work as an actionable bead such as a vapor/root-only wisp; gc doctor --fix does not change them", "message": "1 routed bead(s) can never wake their route target", "name": "unreachable-routed-work", "severity": "blocking", "status": "warning"}], "warned": 1}
Nonblocking review notes: ["Graph-binding read-error branch lacks direct test; sibling scope error is tested.", "No test combines findings with skipped scopes; N=0 omission is pinned.", "Status-filter mutant is equivalent for closed rows because default List omits them."]
Retained artifact: /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.c3/evidence-2/execution.json; SHA256 e26fa748d39f2d92b6dc8a43e912f4d44c45d4422acc20ef14c772b9ea5c5d92
Retained artifact: /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.context/not-owned-skip-evidence.json; SHA256 6b8881b949e39a477b0459ea6687d37622df09852cad25457f1bc71fe4560d9a
Retained artifact: /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.ci-required/accounting.json; SHA256 1972188bc6488d705f683fcebaacf9da4a8eaad9fb8c1b4bcc89e5e576125804
Retained artifact: /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.context/retired-setup-attempt1.json; SHA256 a6cea93d5ebbbdfd664e985f4a5a9ff44f65bbba398f42e757cb32b57eb29f30

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-azt3mlq8.c3/evidence-2
