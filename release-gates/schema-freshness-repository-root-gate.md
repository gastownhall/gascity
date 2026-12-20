# Release gate: schema freshness repository-root filter

**Verdict:** **PASS**

bead: ga-2psc8mkr; build/fix carrier: ga-1oomkms1; review: ga-5w77dk7h
reviewed_commit: e54b9e8f05740c3cace3dd3b343c6202ebe05929
DEPLOY_MODE: remote; PUSH_REMOTE: fork
base_ref: origin/main@be2ffccd98ae05fb26d20d8392ec998bfa88ad9d
merge_state: clean (origin/main@be2ffccd98ae05fb26d20d8392ec998bfa88ad9d)
gate_base_kind: current-tip
merge_commit: 300875fe0776756b0598e3f9ba25fbd9a6e1d5a5
merge_tree: 2c56170363c688ba30011e4ead8d752c0912db53
merge_validation: clean hooks-off scratch merge built and tested. MPR's required CI and merge queue validate the current merge tree before merging. No deployer rebase or merge.
evidence_root: /var/tmp/gc-gate-ga-2psc8mkr-20261207.1udm6wuq

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-5w77dk7h style/spec/security PASS binds the exact reviewed source. Normal builder commit path; no carryover or reviewer-added child. |
| 2 | Acceptance criteria met | PASS | AC1-4 verified by retained assertion RED, mechanical RED/GREEN lineage, fresh named regression/schema tests, whole docsync target and normal quality lanes. AC5's landing guard is preserved with an explicit exact-main test/PM callback obligation below. |
| 3 | Tests pass | PASS | Full fresh source chain: 163745 PASS / 0 FAIL / 624 SKIP. All 14 native commands pass; 309 helper-reachable skips independently match frozen base. Complete six-leaf required-CI accounting below. |
| 4 | No high-severity review findings open | PASS | Zero unresolved HIGH/blocker/major findings in the reviewed packet; no security finding. |
| 5 | Final branch is clean | PASS | The exact gated scratch tree is clean. Publication permits one record-only child above the reviewed source and checks the resulting branch clean before push. |
| 6 | Merge state recorded and build passes | PASS | Clean merge above. First farm attempt lost a CAS executable (exit34), not a branch verdict. The formula's one authorized same-tree recovery passed all 1527 build/nogo targets in 40.360s, 7 remote actions. Both attempts retained. |
| 7 | Single feature theme | PASS | Two internal/docgen files, one schema-comment lookup fix and its regression. Ancestry check accepts only this deploy and ga-1oomkms1; no stack or internal-document contamination. |

## Acceptance and landing contract

The pre-fix helper trusted a successful empty git directory list from an untracked directory inside an enclosing repository. With filterByGit=true and an empty set, addGoCommentsFiltered skipped every visible directory, omitting Go doc comments from the generated city schema and config reference. The original retained publication log shows both stale outputs in 0.02-0.03s. The fix accepts the tracked-directory filter only when git rev-parse --show-prefix reports the repository root; other layouts use the existing visible-directory walk.

TDD lineage independently resolved and compared: b0b7519e97b6b1822ee1e06c8958d82cf757e7c7 -> assertion RED 76c0ce1e07b78af1037ddf85ed9d61fc4b7b7a8e -> reviewed GREEN e54b9e8f05740c3cace3dd3b343c6202ebe05929. RED changes only schema_test.go and keeps the old implementation byte-identical; GREEN changes only schema.go and keeps the regression byte-identical. Historical raw RED reports an empty usable map in the nested case, while its repository-root control passes. Fresh full-gate GREEN runs both cases successfully. Retained tdd-lineage-verified.json and historical-red-green/manifest.json bind the evidence; the reviewer's separate 2x2 schema replay is supporting context, not a claimed deployer replay.

Fresh whole //test/docsync:docsync_test has literal PASS for TestSchemaFreshness (10.94s), TestSchemaFreshness/city-schema.json (4.93s) and TestSchemaFreshness/config.md (6.02s). The raw unit log SHA256 is ae6d3f2867061fceb5a2a2d83d377b2060c4674688b2b88b9442485043047c69. The standard reader rejects punctuation in those two subtest names, so their exact PASS lines, package binding, raw/normalized hashes and line numbers are retained separately in literal-schema-pass-unit.json; the parent/regression use the standard reader. This does not enlarge the one-test diff-ownership list. No configuration semantics, generated reference, resource allowance or publication policy was changed.

AC5 remains a landing obligation: ga-6a24iyhf is OPEN, unassigned and unrouted. A gate PASS, PR, pushed branch or blocked stage close does not satisfy it. After actual applicable main landing, the landing owner must run the whole docsync target and the diagnosed regression on that exact main tree, retain literal freshness parent/city-schema.json/config.md PASS evidence, and mail gascity/pm --notify with merge SHA/main ancestry, diagnosis and results. PM independently verifies and closes the tracker. This gate neither closes the tracker nor retires the notes-only publication policy.

## Source test evidence

FAST LANE FIRST: policy/nogo/format, four make-check shell guards and active hooks, BUILD regeneration drift, schema regeneration drift and complexity zero-growth completed in four separate fresh views through gate-base.sh before the suite. Complexity form(ii): base/head complexity-check both exit2 with byte-identical rows; COMPLEXITY_BASE_REF pinned to this gate's base gives complexity-diff: no threshold changes. No baseline or census change. heavy_mode: none. split_strict: not-required (none of 17 storage globs touched, owed=false, ok=true).

test_exec_mode: remote-exec
fallback_reason: none
test_cmd_scope: full-suite
waiver_ref: none
test_counts: PASS=163745 FAIL=0 SKIP=624
test_log_dir: /var/tmp/gc-gate-ga-2psc8mkr-20261207.1udm6wuq/runs/ga-2psc8mkr.c3/evidence/remote/logs
execution_record: /var/tmp/gc-gate-ga-2psc8mkr-20261207.1udm6wuq/runs/ga-2psc8mkr.c3/evidence/execution.json
execution_sha256: f73a6556b1110c85aadc98974452d230eaa2654531fdff6c53796d2adbde98fc
farm_test_seconds: 14454.686
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"class":"remote","floor_gib":25.0,"free_gib":45.288795471191406,"waited_seconds":0.001,"cap":2}
owned_topup: []
delta_gate: shadow / full / not-gate-pr; no narrowing applied

Canonical gate-criterion3.sh ran once through gate-base.sh against the immutable merge. All five phases force uncached tests and no remote-to-local fallback. Full raw phase commands and their BEP/log/XML remain retained:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-2psc8mkr-20261207.1udm6wuq/runs/ga-2psc8mkr.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-2psc8mkr-20261207.1udm6wuq/runs/ga-2psc8mkr.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-2psc8mkr-20261207.1udm6wuq/runs/ga-2psc8mkr.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-2psc8mkr-20261207.1udm6wuq/runs/ga-2psc8mkr.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-2psc8mkr-20261207.1udm6wuq/runs/ga-2psc8mkr.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

| Farm phase | Fresh remote results |
|---|---|
| unit | 434 |
| acceptance | 25 |
| integration-packages | 87 |
| integration-full | 17 |
| integration-latency | 1 |

All 564 results are remote, neither cache flag is set, attempt1, valid launch window, no retry. Build-cache reuse is not credited as a test result.

```text
diff_tests_executed:
  TestGitTrackedTopLevelDirsRequiresRepoRoot PASS (unit-62a09bb32376ae0bb5b6.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
```

floor_topup: complete, 14 commands all exit0; remote slot released before floor. {"threshold":15,"waited_seconds":240,"wait_timed_out":0,"run_start_load":14.87,"run_max_load":17.53,"run_mean_load":16.56,"run_readings":7,"wait_first_load":24.41,"wait_max_load":24.41,"wait_mean_load":19.02,"wait_readings":9,"read_errors":0}
latency_leg: first attempt PASS for both budgets, probe clear after10s, threshold50, readings6, max_load1=47.49, over_threshold0. Initial wait reading56.12 was before measurement; no failed or deferred measurement is credited.

skip_inventory: 624 top-level SKIPs in the final reader, 682 raw events including subtests/repeated contexts, 328 unique source sites. All actual statements/functions unchanged. GoFiles closures of 231 test binaries in each of12 Linux tag/cgo contexts identify schema.go reach only in cmd/gc, internal/docgen and test/docsync. This includes changed production inputs, not just test helpers. The 309 reachable nonowned events were controlled at the pinned base with matching phase tags/env/sharding: unit199, integration-packages74, native36. Baseline runs are focused comparison evidence, not the source suite. All309 compare pre-existing; new0/reason-changed0/diff-owned0/no-reason0/not-judged0.

Source raw log/XML hashes: 1128 verified, zero errors. Base remote log/XML hashes: 104 verified, plus 1 native log, zero errors. Base BEP has28 and24 fresh remote attempt1 results, uncached and valid launch windows. Retained skip-comparisons.json and each comparison's raw log carry the exact accounts.

One inventory-parser gap was resolved without rewriting a raw log or rerunning a test: unit-e7f4116e9a278807bf1e.log lines997 CONT /998 printed reason /999 SKIP unambiguously bind unchanged TestCrashInjectionCallBudgetMolecule/fail at internal/dispatch/call_budget_test.go:537. Whole source file is byte-identical base/head, --site is UNCHANGED, and its binary imports no changed production/helper input. Initial audit plus manual-skip-resolutions.json and final audit are retained. The printed ga-vnycm2.27 reference is NOT FOUND live; no tracker existence or closure is claimed and no failure attribution or waiver is used.

Launch-guard audit: the first implicit-rig known-red check returned rig-unknown. An immediate explicit --rig gascity check returned proceed/fix-carrying (ga-1oomkms1 fixes ga-6a24iyhf); both outputs are preserved. The launcher now spells the rig explicitly; no suite retry or hold release occurred.

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.tpdnptIf be2ffccd98ae05fb26d20d8392ec998bfa88ad9d e54b9e8f05740c3cace3dd3b343c6202ebe05929 fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
closure_shape: 7 jobs including aggregate check; 6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting:

| Leaf job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= command in fresh/load/isolation wrapper, exit0; ci-required/runner-policy-wrapped-output.txt. |
| changes | LOCAL-PASS | Actual trigger tool/paths at frozen base/source, ci-closure.txt. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: credential_provider filter does not match. |
| pack-gate | NOT-TRIGGERED | Tool row: packs filter does not match. |
| windows-lane | LOCAL-PASS | Exact current Windows whole-tree and analyzer builds/test compilation plus Darwin whole-tree build/test compilation, exit0; ci-required/windows-lane-command.json and windows-lane-result.txt. Compile-only commands are not runtime test evidence. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual native allowlists plus explicit herdr step included in its Windows import closure; changed files reach none. |

windows_reach: none for both credential-provider-windows and windows-lane-test; actual closure exit0, no extra vet owed, windows-vet-results.json empty.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_config_diff: none

CI job load: threshold15, waited1800s, timeout1, run_start41.56/max39.00/mean36.39/readings8; wait_first19.78/max41.56/mean26.46/readings61, read_errors0. The normal bounded-wait rule proceeded after timeout; the job itself finished successfully. Native-floor and C6 recovery load are separately recorded above and in their original logs. BASE command logs retain their own waits, including unit330s and integration-packages0s; base-native-wrapper.txt records the native control.

Gate PASS authorizes PR opening. Merge requires current-head CI / required and every deferred job success; MPR owns that merge. AC5 exact-main evidence and the verified PM callback remain due after landing.

Comparison normalization notes (verbatim):
```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a12, head rbe-a06)
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-gate-ga-2psc8mkr-20261207.1udm6wuq/runs/ga-2psc8mkr.c3/evidence
