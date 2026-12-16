**Verdict:** **PASS**

# Release gate: census growth and policy-row report

Recorded: 2026-12-05T04:04:36.659989+00:00
Bead: ga-dh16lngl; build: ga-3csxe0; review: ga-24b0rvez.
Reviewed/deploy source: 3af41bb907a85d290e9e31fdcede1ea59556403d
Validated merge: fe69f054279a58a9789e2df63c335e17df13c194
Deploy mode: remote; base branch main; push remote fork; draft PR https://github.com/gastownhall/gascity/pull/9805.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-24b0rvez records style/security/spec PASS for the exact reviewed source; no carryover or substituted branch tip. |
| 2 | Acceptance criteria met | PASS | All 22 owned tests pass by name, including classification/moves/rows, golden and 50-line cap, CLI matrix and workflow guards. Independent real-census CLI runs and the draft PR body cover growth 52→53, net-zero move, expiry-row change, admin review and report-only defaults. Existing resourcecensus derivations are reused. TESTING.md documents the report. |
| 3 | Tests and required CI | PASS | Canonical full suite: 162887 PASS / 0 FAIL / 624 SKIP; all 14 native floor steps exit0. First real Census workflow and all required CI leaf jobs succeeded on reviewed head. |
| 4 | No unresolved HIGH review findings | PASS | Review identifies only non-blocking minor findings; zero HIGH findings. |
| 5 | Final branch clean | PASS | Source and merge trees clean. Publication adds only this record on the isolated deploy branch and verifies no remaining changes after commit. |
| 6 | Merge state and build/vet | PASS | Clean materialization onto pinned main, hooks disabled; Bazel build/nogo //... passes all 1521 targets. |
| 7 | Single feature theme | PASS | One census-report feature through pure comparison, CLI and workflow; 15 source files. Ancestry/name/content guards accept only this deploy and its verified build bead; no stack or unrelated commits. |

merge_state: clean (origin/main@a457dcc111f2c7c002747f7b7f9a08df2eb1bf1c)
merge_validation: merge result built/vetted here; MPR owns merge and required-check/queue validation.
gate_base_kind: current-tip
gate_base: a457dcc111f2c7c002747f7b7f9a08df2eb1bf1c
gate_head: 3af41bb907a85d290e9e31fdcede1ea59556403d
merge_tree: fe69f054279a58a9789e2df63c335e17df13c194

## Fast lane and build

C6: bazel build --config=remote-exec --noremote_local_fallback //...; exit0; /var/tmp/gc-deploy-ga-dh16lngl-fresh.IUDi3qfu/c6-output.txt.
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
policy_lane: PASS; make lint with remote-exec/noremote_local_fallback, go_format_test and all four make check shell guards.
drift_lane: PASS; CI command make bazel-sync with remote-exec/noremote_local_fallback, then git diff --exit-code; no drift.
storeclass_lane: PASS; trusted pinned-BASE generator verifies baseline/census and zero growth.
Each lane used a fresh view and gate-base.sh run; FRESH_TREE_RECORD and GATE_BASE_RECORD are retained in /var/tmp/gc-deploy-ga-dh16lngl-fresh.IUDi3qfu/fastlane-output.txt. No lane wrote the suite scratch.
known_red_precheck: proceed; check-routed-test-rows passes; stale tracker ga-1ptv4jey not used to park.
heavy_mode: none; no platform-tagged owned tests.
docs/PROJECT_MANIFEST.md is absent; criteria are the supplied release protocol and TESTING.md/actual workflows.

## Test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"PASS": 162887, "FAIL": 0, "SKIP": 624}
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-dh16lngl.c3/evidence/remote/logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-dh16lngl.c3/evidence/execution.json
waiver_ref: none; failure_attribution: none.
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 54.675777435302734, "waited_seconds": 0.001}
fallback_reason: None
farm_test_seconds: 15650.864
test_exec_bep: /var/tmp/gc-deploy-ga-dh16lngl-fresh.IUDi3qfu/remote-phase-proof.json; 560 accepted remote results, cached0/retried0, each first attempt inside its phase window. 1122 retained artifact digests match, including retired latency sample1.
test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.U0NT21 --base a457dcc111f2c7c002747f7b7f9a08df2eb1bf1c --bead-json /var/tmp/gc-deploy-ga-dh16lngl-fresh.IUDi3qfu/bead.json --owned /var/tmp/gc-deploy-ga-dh16lngl-fresh.IUDi3qfu/owned.tsv --run-dir /var/tmp/gc-heavy-gate/runs/ga-dh16lngl.c3/evidence; full per-phase commands are retained in execution.json.
floor_topup: complete; all 14 native/compile/self-test steps exit0; /var/tmp/gc-heavy-gate/runs/ga-dh16lngl.c3/evidence/remote/floor-topup.json.
owned_topup: []
split_strict: not-required, ok=true; change touches none of the workflow storage path globs (tool-generated plan, no manual narrowing).
latency_leg: measured PASS/PASS. Sample1 printed PASS/PASS but its farm window exceeded50 (max82.78, 8/17 over); canonical runner retired it as inconclusive. Sample2 stayed clear (max45.13, 0/10 over) and both tests PASS. Original sample and manifests retained; no failed test was retried into PASS.
skip_inventory: /var/tmp/gc-deploy-ga-dh16lngl-fresh.IUDi3qfu/all-skip-inventory.json; 319 distinct sites are UNCHANGED and line_in_hunk=no. 682 per-event rows include subtests; canonical top-level SKIP624 unchanged.
skip_justification: no owned skip and no skip in the three packages carrying shared/helper hunks. Added helpers are private to those tests and absent from skipped tests; skip guards/production paths at these sites are unchanged, so no BASE skip comparison is owed. Platform, opt-in, external-fixture and existing tracked-migration reasons retained per event.
One parallel-log reason omitted by the inventory parser was copied from the line immediately before TestCrashInjectionCallBudgetMolecule/fail: call_budget_test.go:537, ga-vnycm2.27 interrupted abort-scope skip. Tool proves that site UNCHANGED; raw inventory/log were preserved. /var/tmp/gc-deploy-ga-dh16lngl-fresh.IUDi3qfu/all-skip-site-proofs.json.
platform_lane_log: n/a (no Windows-only owned test).

diff_tests_executed:
  TestCompareBaseWithoutCountsFile PASS (unit-b963f54164e1dd6ac6a0.log)
  TestCompareClassification PASS (unit-b963f54164e1dd6ac6a0.log)
  TestCompareFileChangeKinds PASS (unit-b963f54164e1dd6ac6a0.log)
  TestCompareFlagsInMarkdown PASS (unit-b963f54164e1dd6ac6a0.log)
  TestCompareHeadWithoutCountsFileIsAnError PASS (unit-b963f54164e1dd6ac6a0.log)
  TestCompareMoves PASS (unit-b963f54164e1dd6ac6a0.log)
  TestComparePolicyRows PASS (unit-b963f54164e1dd6ac6a0.log)
  TestCompareRejectsMalformedInput PASS (unit-b963f54164e1dd6ac6a0.log)
  TestCompareTaggedFlip PASS (unit-b963f54164e1dd6ac6a0.log)
  TestGrowthUsesResourcecensusDerivations PASS (unit-b963f54164e1dd6ac6a0.log)
  TestMarkdownCapsFileDetailAtFiftyLines PASS (unit-b963f54164e1dd6ac6a0.log)
  TestMarkdownGolden PASS (unit-b963f54164e1dd6ac6a0.log)
  TestRunBaseWithoutCountsFileIsNoDeltaAndExitsZero PASS (unit-abbb6fb78422c23fda76.log)
  TestRunEnforceApprovedMatrix PASS (unit-abbb6fb78422c23fda76.log)
  TestRunHeadWithoutCountsFileIsAnError PASS (unit-abbb6fb78422c23fda76.log)
  TestRunMalformedInputExitsOne PASS (unit-abbb6fb78422c23fda76.log)
  TestRunUsageErrorsExitTwo PASS (unit-abbb6fb78422c23fda76.log)
  TestCensusGrowthScriptIsAThinWrapper PASS (unit-81d8a9af827e251f6b12.log)
  TestCensusGrowthStickyCommentIsSameRepoOnly PASS (unit-b0c13e82fd961ff4f637.log)
  TestCensusGrowthWorkflowIsReportOnlyOnPullRequests PASS (unit-9f907e0fea7ca680f21c.log)
  TestCensusGrowthWorkflowRunsNoMakeTestTarget PASS (unit-ee115c844954da53d34d.log)
  TestTestingMDDocumentsTheCensusGrowthReport PASS (unit-db0feb4ad70da6248282.log)
GATE_TEST_EVIDENCE_RESULT ok: 22 diff-owned tests verified by name

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.U0NT21 a457dcc111f2c7c002747f7b7f9a08df2eb1bf1c 3af41bb907a85d290e9e31fdcede1ea59556403d fork
ci_workflow_blob: fbfaf408ae3231abc3cf786065b880f3e49fed47; identical to actual PR-merge workflow blob; 6 LEAF jobs.
ci_lane_run: https://github.com/gastownhall/gascity/actions/runs/47475765687 PASS; draft-PR-triggered first real run of .github/workflows/census-growth.yml at reviewed head.
CI-PASS is the documented 3e path here because 3c applies; each URL below names an actual completed job at the exact reviewed source, not an invented local surrogate.

| LEAF job | Account | Evidence |
|---|---|---|
| runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47475765697/job/145534716764 |
| changes | LOCAL-PASS | Closure tool exit0; /var/tmp/gc-deploy-ga-dh16lngl-fresh.IUDi3qfu/ci-closure-final.txt |
| credential-provider-windows | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47475765697/job/145534865974 |
| pack-gate | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47475765697/job/145534866005 |
| windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47475765697/job/145534798633 |
| windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47475765697/job/145534798585 |

ci_required_accounting: /var/tmp/gc-deploy-ga-dh16lngl-fresh.IUDi3qfu/ci-accounting.json
windows_reach: credential-provider none (script exit0); both Windows jobs actually executed successfully via the CI-PASS accounts above; no reach-based deferral.
deferred_to_pr_ci: none
not_covered: none; host_gaps: none.
PASS authorizes PR-ready, not merge. Require CI / required and all live required checks green on the final published head before MPR merges. Live main rules retained at /var/tmp/gc-deploy-ga-dh16lngl-fresh.IUDi3qfu/main-rules-live.json.

## Load and retained diagnostics

fastlane-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.56 run_max_load=13.94 run_mean_load=13.68 run_readings=4 wait_first_load=13.56 wait_max_load=13.56 wait_mean_load=13.56 wait_readings=1 read_errors=0
e2e-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.41 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.41 wait_max_load=13.41 wait_mean_load=13.41 wait_readings=1 read_errors=0
c3-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.46 run_max_load=16.23 run_mean_load=13.98 run_readings=55 wait_first_load=13.46 wait_max_load=13.46 wait_mean_load=13.46 wait_readings=1 read_errors=0
prepass-push-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.16 run_max_load=70.93 run_mean_load=55.50 run_readings=29 wait_first_load=11.16 wait_max_load=11.16 wait_mean_load=11.16 wait_readings=1 read_errors=0
native_floor_load: {"read_errors": 0, "run_max_load": 14.82, "run_mean_load": 13.92, "run_readings": 7, "run_start_load": 12.79, "threshold": 15, "wait_first_load": 12.79, "wait_max_load": 12.79, "wait_mean_load": 12.79, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
prepass_push: normal hooks passed 308/308 unit targets on the reviewed source; older worker-env pin selected fork-cache. This was the mandatory pre-PASS draft push, separate from the canonical merged-tree gate. No hook bypass.
The isolation wrapper reported PASS-THROUGH, not a scrubbed host environment. Test bd v1.3.4 was pinned for the merged-tree lanes. All full logs and evidence under /var/tmp/gc-deploy-ga-dh16lngl-fresh.IUDi3qfu and /var/tmp/gc-heavy-gate/runs/ga-dh16lngl.c3 remain retained.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-dh16lngl.c3/evidence
