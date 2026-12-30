**Verdict:** **PASS**

Bead: ga-75og7r8t | Reviewed source: 06fb6a41ec8998828b5d2f29d12139e61b66c411
Gated merge: 4a36d88dc6aa681b9f89bc7eefe5dd5081c7468c | tree: 79e8d39ed73d26e1aae60743b60ed1209c02675b
Pinned base: origin/main@78664828618519b13fc77120ed940fd0e22daf36
deploy_mode: remote
gate_base_kind: current-tip
merge_state: clean (origin/main@78664828618519b13fc77120ed940fd0e22daf36)
merge_validation: criterion 6 ran first; the pinned merged tree built/vetted and was tested here. MPR owns the final merge result against current main.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-9fbwkq42 is closed PASS and names the exact reviewed source. No carryover or branch-tip substitution. Current identity scan: clean, 0 new commits for a new ref. |
| 2 | Acceptance | PASS | Typed GraphStore, already-loaded root, Pass-only canonical RFC3339 hint, non-blank work-dir guard and nonfatal write failure checked in code; four regression tests and all three existing call-budget fixtures PASS by name. The authoritative borrow-veto scan already landed through #4655. |
| 3 | Required tests and CI | PASS | Primary canonical full-suite: 163094 PASS / 0 FAIL / 624 non-owned SKIP; four owned tests PASS. Five phases fresh remote; required split-strict workflow verdict PASS, 30 fresh shards; native 14/14 exit 0. All six ci-required leaf jobs accounted below. |
| 4 | Review findings | PASS | Unresolved HIGH=0. The disclosed trace-output assertion gap remains nonblocking; failure swallowing is tested. Carried internal commit identities pass the current guard. |
| 5 | Clean tree | PASS | Pinned merge scratch clean; publication adds only this gate record to the isolated source branch. |
| 6 | Merge/build/vet | PASS | Clean pinned merge; bazel build --config=remote-exec --noremote_local_fallback //... passes 1521 targets with nogo. Scratch merge hooks disabled. |
| 7 | Single theme | PASS | Three reviewed files provide one work-directory release-hint behavior: metadata key, workflow finalizer and four tests. No agent-internal paths or unrelated theme. |

test_cmd_scope: full-suite
test_counts: {"FAIL": 0, "PASS": 163094, "SKIP": 624}
test_counts_scope: canonical primary suite and native floor; strict profile raw results are separate below.
test_cmd: ["/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh", "start", "--run-dir", "/var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3", "--key", "79e8d39ed73d26e1aae60743b60ed1209c02675b", "--", "env", "GC_GATE_REMOTE_ENABLED=1", "GC_REMOTE_GATE_FLOOR_GIB=25", "GC_REMOTE_GATE_CAP=2", "ISOLATED_TEST_BEAD=ga-75og7r8t", "GC_GATE_DELTA=shadow", "GC_GATE_LOAD_DEFER_MAX=3", "/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh", "--repo", "/var/tmp/gc-merge-validate.KVVA9z", "--base", "78664828618519b13fc77120ed940fd0e22daf36", "--bead-json", "/var/tmp/gc-heavy-gate/runs/ga-75og7r8t.context/bead.json", "--owned", "/var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3/diff-owned.txt", "--run-dir", "/var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3/evidence"]
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3/evidence/remote/logs
platform_lane_log: n/a (no Windows-tagged owned test)
waiver_ref: none (gascity has no waiver path)
heavy_mode: none
test_exec_mode: "remote-exec"
fallback_reason: null
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 48.15845489501953, "waited_seconds": 0.001}
farm_test_seconds: 15935.212
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 16, "results": 16, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 431, "results": 431, "retried": 0, "window_ok": true}}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 135.618, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=2.46 load5=7.20 load15=8.69 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=15 max_load1=88.35 over_threshold=6 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 38.42 16.53 11.79 78/2975 56418"], "window": {"max_load1": "88.35", "over_threshold": 6, "readings": 15, "threshold": 50}}, {"attempt": 2, "evidence_errors": [], "farm_test_seconds": 76.228, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=29.16 load5=72.42 load15=55.36 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=9 max_load1=32.18 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 26.50 65.37 53.88 16/1319 57939"], "window": {"max_load1": "32.18", "over_threshold": 0, "readings": 9, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 135.618, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1605.916, "ok": true, "owed": true, "reason": "the change touches internal/beadmeta/keys.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
delta_gate: {"applied": false, "base": "78664828618519b13fc77120ed940fd0e22daf36", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "06fb6a41ec8998828b5d2f29d12139e61b66c411", "merge": "4a36d88dc6aa681b9f89bc7eefe5dd5081c7468c", "mode": "shadow", "phases": {}, "plan_sha256": "4bf3da6049138a14cee3af49fcceb00d6b92befcad6e779bbee1d7f245d7a86d", "prior": null, "reason": "not-gate-pr", "tests": {}}
floor_topup: complete, 14/14 exit 0
floor_load: {"read_errors": 0, "run_max_load": 26.14, "run_mean_load": 23.98, "run_readings": 7, "run_start_load": 26.57, "threshold": 15, "wait_first_load": 23.15, "wait_max_load": 42.4, "wait_mean_load": 33.36, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 600}
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 26.57
run_max_load: 26.14
run_mean_load: 23.98
run_readings: 7

split_strict_raw_test_counts: {"FAIL": 382, "PASS": 20838, "SKIP": 155}
split_strict_verdict: PASS under the workflow’s unchanged checked-in known-failure contract (mol-deployer-gate SPLIT-STRICT LANE, gm-8cyef6). Its raw known failures are not new attributions or a waiver; no unexpected failing test, ratchet failure, combined line-cap failure or missing report. No workflow/list policy changed in this feature.
split_strict_bep: {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 30, "results": 30, "retried": 0, "window_ok": true}
split_strict_test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3/evidence/remote/split-strict/logs
### split-strict
- ratchet: PASS (0 of 30 shard(s) failed; combined line caps failed in 0 package(s))
- tests: PASS (0 of 30 shard(s) with new failing tests)
- shards without a report: 0
split_strict_verdict_log: /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3/evidence/remote/split-strict/split-strict-verdicts.log
retired_latency_attempt: first PASS results not credited because the run window exceeded threshold; original artifacts retained with SHA256 verification in /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.context/retired-latency-attempt1/manifest.json.

skip_inventory: 880 raw skip events (682 primary/native plus 198 strict-profile), 320 unchanged sites; 0 owned SKIP. One empty canonical reason recovered from original RUN/NAME/CONT log context; canonical record/logs untouched.
skip_justification: Every test is not owned, every skip site is UNCHANGED with line_in_hunk=no, and all shared helper inputs are answered with six complete test-binary import closures. All 511 reached events independently reproduce the same SKIP/reason at the exact pinned base; remaining guards have no changed shared test input in reach.
shared_test_inputs: ["SHARED-HUNKS internal/dispatch/runtime_test.go: 2"]
fresh_base_comparison_events: {"unit-gc_test-57737f": 195, "integration-packages-gc_test-57737f": 74, "unit-gc_sim_exec_test-fa4310": 4, "unit-api_test-3831d8": 3, "unit-dispatch_test-6ca1ce": 1, "split-strict-gc_split_strict_test-83fd5c": 195, "split-strict-api_split_strict_test-060319": 3, "native-cmd-gc": 36}
skip_proofs: /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.context/not-owned-skip-evidence.json; /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.context/shared-test-import-closures.json; /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.context/all-skip-site-proofs.json
failure_attribution: none in the primary suite; the separate strict profile is judged by the unchanged CI contract above.
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a06, head rbe-a12)

policy_lane: gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix" -> PASS.
drift_lane: format/schema/docs Bazel targets, four make guards, make bazel-sync and git diff --exit-code -> PASS, all in a dedicated fresh view before the full suite.
hooks: make check-hooks PASS; normal pre-commit remains active for the gate-record commit.
known_red_precheck: known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)
ci_lane_run: n/a (no CI-config change)
ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.KVVA9z 78664828618519b13fc77120ed940fd0e22daf36 06fb6a41ec8998828b5d2f29d12139e61b66c411 fork; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs. CI suite_mode=filtered; the independent primary gate stayed full-suite.
ci_required_accounting: runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-75og7r8t.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py from merge scratch; exit 0; /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.ci-required/runner-policy.log
ci_required_accounting: changes | LOCAL-PASS | python3 ci_required_triggers.py /var/tmp/gc-merge-validate.KVVA9z 78664828618519b13fc77120ed940fd0e22daf36 06fb6a41ec8998828b5d2f29d12139e61b66c411 fork; exit 0; /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.ci-required/closure.txt
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
ci_required_accounting: pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
ci_required_accounting: windows-lane | LOCAL-PASS | Four literal workflow run blocks (full Windows/Darwin module and Windows nogo-analyzer builds/test compilation), in a fresh view behind the load gate and isolation wrapper; command exit 0; /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.ci-required/windows-lane-output.txt
ci_required_accounting: windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; own seven-root default/integration Windows test-binary closure reaches ["internal/beadmeta/keys.go"]; both required Windows vet commands exit 0. /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.ci-required/windows-native-reach.json; /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.ci-required/windows-vet-plan.json
windows_reach: windows-lane-test own seven-root default/integration Windows closure: ["internal/beadmeta/keys.go"]; credential-provider-windows NOT-TRIGGERED per the tool row.
windows_vet: both commands from windows-vet-plan.json exit 0; compilation/vet proof, no native Windows runtime claim.
ci_job_wrapper_mode: PASS-THROUGH on the fresh temporary path; no container claim.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Merge only when CI / required and the deferred native-Windows job are success on the actual PR head.
windows-lane: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.KVVA9z head=4a36d88dc6aa tree=79e8d39ed73d dir=/var/tmp/gc-fresh-tree.RJrDgb modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.KVVA9z,bazel-out
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1800 wait_timed_out=1 run_start_load=31.60 run_max_load=56.02 run_mean_load=46.26 run_readings=13 wait_first_load=23.60 wait_max_load=31.60 wait_mean_load=21.93 wait_readings=61 read_errors=0

GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3/evidence/remote/logs logs=574 logs_with_results=505
test_counts: PASS=163094 FAIL=0 SKIP=624
  (top-level result lines, column 0, summed over the 574 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestProcessWorkflowFinalizeDoesNotStampWorkDirReleasedAtOnFailure PASS (unit-e7f4116e9a278807bf1e.log)
  TestProcessWorkflowFinalizeSkipsWorkDirReleasedAtWhenNoWorkDir PASS (unit-737a794d625976217762.log)
  TestProcessWorkflowFinalizeStampsWorkDirReleasedAtOnPass PASS (unit-796656e90654e6d447de.log)
  TestProcessWorkflowFinalizeWorkDirReleaseStampFailureDoesNotAbortFinalize PASS (unit-af466f6a08fcb0b2f1e8.log)
GATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name

Call-budget evidence: /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3/evidence/remote/logs/unit-0e5740f223cc2aaa6c65.log:71:--- PASS: TestControlCallBudgetsFailPath (0.00s)
/var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3/evidence/remote/logs/unit-af466f6a08fcb0b2f1e8.log:71:--- PASS: TestControlCallBudgetsPassPath (0.00s)
/var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3/evidence/remote/logs/unit-796656e90654e6d447de.log:95:--- PASS: TestControlCallBudgetsRetryPath (0.00s)
Acceptance map: {"best_effort": "SetMetadata errors are traced and swallowed; finalization still succeeds and closes the workflow.", "call_budget": "Existing PassPath/FailPath/RetryPath fixtures PASS at unchanged budgets; success with a work directory adds one best-effort metadata write (architect estimate about 0.2s), disclosed in the PR.", "coverage": "Four diff-owned tests and three existing call-budget fixtures PASS by name in fresh unit logs. Full canonical suite, native floor and CI leaf accounting still required before final PASS.", "pass_only": "Workflow Pass plus non-blank gc.work_dir writes the canonical gc.work_dir_released_at as a fresh RFC3339 timestamp. Failure outcomes and roots without a work directory receive no hint.", "sequencing": "Authoritative borrow-veto scan already landed through own PR #4655, resolved/reachable on origin/main. The hint does not change reaping authority.", "typed_store": "stampWorkDirReleasedAt takes beads.GraphStore and uses the already-loaded root; no extra store.Get and no storeclass baseline/ceiling change."}
Nonblocking review notes: ["No test directly asserts the trace line; the write-failure swallow is tested.", "Two carried internal author identities end in .local; prior review guard scan was clean because these commits already exist on the remote. A new push refusal must never be bypassed."]
Publication/supersession: fresh deploy branch from the reviewed source, no rebase/force push. Replacement for #4603; mayor/MPR owns the old PR’s supersession close/link action.
Retained artifact: /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3/evidence/execution.json; SHA256 ab5046e6a105e7d5632a0fbfee44c93c46585360226272d827ec3207168f282f
Retained artifact: /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.context/not-owned-skip-evidence.json; SHA256 3683d64928dd0c5196f5320a6712d951eea82e7287ee2668cda5de86f74d3c13
Retained artifact: /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.ci-required/accounting.json; SHA256 4a7d2cecb4db3678275b3e00982c489bd7d53e78f5f7cd2778a5052bfce1246f

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-75og7r8t.c3/evidence
