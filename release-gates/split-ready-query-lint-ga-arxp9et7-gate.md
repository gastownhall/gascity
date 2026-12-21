# Custom reader diagnostics for split storage release gate

**Verdict:** **PASS**

- Deploy bead: ga-arxp9et7; build: ga-zspenhc.4; review: ga-0mkk1wow.
- Reviewed deploy source: `83f854b45d60f3c173e9636329ae94e448305e31`.
- Tested merge: `6a057459941e8c4f7a480d7dcf37d89da8582d9e`.
- DEPLOY_MODE: remote; BASE_REF: origin/main; push remote: fork.
- gate_base: 3aaaf82cd704a2058a09519870a94ec0b4893f17
- gate_base_kind: current-tip
- merge_state: clean (origin/main@3aaaf82cd704)
- merge_validation: the recorded merge result built, vetted and tested; the merge authority checks the actual landing tree.
- Evidence root: /var/tmp/deploy-ga-arxp9et7.KTvuAD
- Evaluated: 2026-12-05T08:08:54.245229+00:00

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Review ga-0mkk1wow records PASS on this exact resolved source; no carryover or reviewer-added-test exception. |
| 2 | Acceptance criteria | PASS | Five advisory patterns, both resolved query fields, imported owner and effective overlay, preserved query/status, no execution, named reader controls and the runbook are covered by nine owned tests, each PASS by name. |
| 3 | Tests and required lanes | PASS | Five full-suite phases, required split-strict and 14 native floor steps pass. Required pinned-base skip comparisons and all six CI leaf accounts are recorded below. |
| 4 | High-severity findings | PASS | Zero unresolved HIGH findings in the matching style/security/specification review; documented textual limits and minor findings remain non-blocking. |
| 5 | Clean final branch | PASS | Source and tested merge have no tracked changes; publication commits only this record and checks the final tree is clean. |
| 6 | Merge validation | PASS | Clean merge onto the pinned current tip; full remote Bazel build and make vet/nogo both exit 0. |
| 7 | Single feature theme | PASS | Advisory custom-reader lint plus its operator runbook and regression tests. No selector, API, pack, runtime or cutover change. |

## Acceptance and source checks

The new lint feeds validation warnings in `gc config show`. It reads resolved `work_query` and `scale_check`, reports the owning agent and field, preserves authored text and validation status, and never executes a reader. The 28-case matrix runs against both fields. Additional tests exercise imported configuration, the effective scale-check overlay, no query execution, prompt/start-command exclusion and the real CLI script.

The runbook provides existing route-reader flags, repeated exclusions, an explicit bound and a top-level failure guard; it names the deliberate raw-reader exceptions, non-dispatch one-ledger scans and the E1-E4/P1/P2/T-A5 evidence order. Its content test passes. Executable pack-query tests remain in pack scope, as required by the accepted plan.

TDD provenance was checked in build/review notes and commit order: validator RED, same-theme overlay fixture correction (ga-5x1czdqq), then reviewed GREEN. The fixture correction uses supported scale_check patches and adds no config field. Ancestry scope passed for ga-arxp9et7, ga-zspenhc.4 and ga-5x1czdqq. Preflight found no existing PR. No rebase or waiver was used. No docs/PROJECT_MANIFEST.md exists in this tree; the supplied release criteria, TESTING.md and Makefile govern.

The advisory scan has the accepted textual ceiling: quoted command substitutions and dynamically assembled readers may escape it; complex shell can cause false positives and multiple readers share some checks. A clean advisory report is not proof that a query is safe. These are recorded limits, not unfinished gate criteria.

Acceptance inspection and test mapping: /var/tmp/deploy-ga-arxp9et7.KTvuAD/acceptance-inspection.json; SHA256 35c763076ca08158784c4c540c93f8d79a9f431358afe25659a1b588e40c9deb.

## Test evidence

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-arxp9et7.K55dzM --base 3aaaf82cd704a2058a09519870a94ec0b4893f17 --bead-json /var/tmp/deploy-ga-arxp9et7.KTvuAD/bead.json --owned /var/tmp/deploy-ga-arxp9et7.KTvuAD/owned.tsv --run-dir /var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.c3/evidence

test_cmd_scope: full-suite
test_counts: PASS=162969 FAIL=0 SKIP=624
test_log_dir: /var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.c3/evidence/remote/logs
waiver_ref: none
failure_attribution: none
heavy_mode: none
test_exec_mode: remote-exec
test_exec_bep: /var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.c3/evidence/remote/ (five phase files and the additional split-strict lane)
fallback_reason: none
farm_test_seconds: 17757.611
admission: {"class":"remote","floor_gib":25.0,"free_gib":57.40129089355469,"waited_seconds":0.001,"cap":2}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
owned_topup: none needed; all nine owned tests PASS in the full-suite logs
floor_topup: complete; all 14 steps exit 0; remote slot released before native floor
floor_topup.load: {"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":38.76,"run_max_load":36.6,"run_mean_load":33.18,"run_readings":7,"wait_first_load":24.88,"wait_max_load":42.94,"wait_mean_load":37.96,"wait_readings":21,"read_errors":0}
latency_leg: measured on attempt 1 under a clear probe; both budget tests PASS; threshold 50; waited 30 seconds; seven window readings; maximum load1 49.43; zero over threshold
split_strict: {"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1347.201}
delta_gate: shadow; decision full; reason not-gate-pr (no PR record); no narrowing
ci_lane_run: n/a (no CI job/matrix/timeout/required-list change)
platform_lane_log: n/a (no Windows-tagged owned test)

The unit phase is make -k check; acceptance is both acceptance targets; integration-packages is the full integration_packages suite; integration-full excludes only the separate latency list; latency runs that list under the farm probe. Actual phase flags:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

diff_tests_executed:

```text
diff_tests_executed:
  TestReadyQueryLintChecksTheEffectiveOverlay PASS (integration-packages-12697e2ea0d32c278115.log, unit-27b23e708b477fce4dad.log)
  TestReadyQueryLintDoesNotExecuteTheQuery PASS (integration-packages-9326181a736eb30b71ca.log, unit-637c74c578a2b17fc654.log)
  TestReadyQueryLintIgnoresPromptAndStartupScans PASS (integration-packages-e5330b8c981927473156.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestReadyQueryLintLeavesCustomQueriesVerbatim PASS (integration-packages-b72a67a2f9444af705e3.log, unit-64014bc0bb3833bc198c.log)
  TestReadyQueryLintPreservesValidationFailure PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-493754ea2d5b4d8858c8.log)
  TestReadyQueryLintReportsAdvisoriesForResolvedReaders PASS (integration-packages-830685c60d0c2dd88567.log, unit-2ef13e1b6898c5544764.log)
  TestReadyQueryLintScript PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-423c6a0da1986b90e9a7.log)
  TestReadyQueryLintUsesComposedOwnerAndEffectiveQuery PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-3d6d3036a2f5902472b5.log)
  TestRouteQueryRunbookShowsSupportedReader PASS (unit-0bd6b0411e995bacc1c1.log)
GATE_TEST_EVIDENCE_RESULT ok: 9 diff-owned tests verified by name
```

| Phase | Fresh remote test actions | Cached / retried | Result |
|---|---:|---|---|
| acceptance | 25 | 0 / 0 | PASS |
| integration-full | 16 | 0 / 0 | PASS |
| integration-latency | 1 | 0 / 0 | PASS |
| integration-packages | 87 | 0 / 0 | PASS |
| unit | 429 | 0 / 0 | PASS |
| split-strict | 30 | 0 / 0 | workflow verdict PASS |

All 558 standard and 30 split-strict actions have valid phase windows and terminal PASS results. Independent audits verified 1116 + 60 retained artifact digests. Counts are top-level result events summed across jobs; repeated executions contribute repeated events.

## Skip evidence

skip_inventory: 610 farm rows plus 72 native rows, including subtests; all 319 distinct source sites are UNCHANGED on the actual tested merge, with no touched or unresolved site and no unfinished native log. No owned test is SKIP, FAIL or MISSING.

SHARED-HUNKS cmd/gc/cmd_config_ready_query_lint_test.go: the added unexported helpers and file-level declarations are confined to that new test file; the reference audit and owned results are kept. The stricter pinned-base measurement was also performed for every existing cmd/gc SKIP in reach: the source phase's target/flags are preserved, each skipped parent is selected by name, and --compare-skips reads the original head and base logs. All judged rows are pre-existing with the same test and reason. The native comparison likewise preserves its command/tags/environment and clears all 36 rows. Comparison detail and any permitted normalization notes are retained.

Other skip packages do not import cmd/gc, an executable package; their skip sites and bodies have no diff hunk. Reasons remain the unchanged tier, platform, optional environment and fixture limitations. The canonical native floor ran every environment-absence selection.

control_setup_repair: the first base unit control had 24 fresh PASSED actions, but my evidence collector created its output root with mode 0755 and retention refused. That failed collection remains recorded. The directory setup was corrected to 0700 and one fresh control run under a new evidence directory supplied the retained comparison. No failed test verdict was retried or attributed; candidate suite results were unchanged.

Permitted comparison normalization notes, verbatim:

```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a05, head rbe-a09)
```

Pinned-base comparison summary: /var/tmp/deploy-ga-arxp9et7.KTvuAD/comparisons.json; SHA256 ef61fd827c700f01d273fa52e289f7f228b4a108608d24a1a700524b9b8f7b72.

Complete site audit: /var/tmp/deploy-ga-arxp9et7.KTvuAD/skip-sites-audit.json; SHA256 e429381985595d8386f2c600870a852a056fc9f74e8a475c99ca57007d3722e9.

All source-site proofs: /var/tmp/deploy-ga-arxp9et7.KTvuAD/skip-sites-evidence-merged.txt; SHA256 debbe7587d56724787b18f96aca9fc4653b3e697a72f02b4f772a7d38aa3e54a.

Named shared-helper reach review: /var/tmp/deploy-ga-arxp9et7.KTvuAD/shared-helper-reach.json; SHA256 0d83230635dac0a33b0d17f3f964c3b5557ead82ec3907e1df3a2dab8055e42f.

Native skip inventory: /var/tmp/deploy-ga-arxp9et7.KTvuAD/native-skip-inventory.json; SHA256 4693b9af6281675257c7126dd8917f42176c70f8b2db2f51638bfd9a49bc3ce7.

Independent final evidence reader: /var/tmp/deploy-ga-arxp9et7.KTvuAD/final-by-name.txt; SHA256 42550421932bc896822f802b219c7401bfbebfcae50b1cbb3262b527e443d4c1.

Standard phase/digest audit: /var/tmp/deploy-ga-arxp9et7.KTvuAD/farm-audit.json; SHA256 dc73cf7710f34184b8c55e6213eb7ef13c20ef7d8bf70e49a7f6bce3ac259e33.

Split-strict audit: /var/tmp/deploy-ga-arxp9et7.KTvuAD/split-strict-audit.json; SHA256 b20d8f9a92ab555b0820806a7bec8271c0046ee7d96631f93d62bca0215b580a.

Complete execution record: /var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.c3/evidence/execution.json; SHA256 c6c08c485ab6696dc30749d4159bd31098cab1ed8ec3afb59886fe8b169c326d.

## Fast lanes and CI accounting

policy_lane: make vet with NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback; release-dist ignore, routed-test rows, split-topology rows and residency-boundary guards PASS.
format/generated_lane: formatter, schema, spec, generated clients, dashboard assets and lockfiles; all eight selected targets PASS.
drift_lane: make bazel-sync with BAZEL_SYNC_FLAGS=--config=remote-exec, then git diff --exit-code; PASS.
complexity_lane: gate-base.sh run -- make complexity-diff; no threshold changes against the pinned base.
known_red_precheck: proceed reason=nothing-known-red; check-routed-test-rows green, ga-1ptv4jey stale for this tree; ran once before runtime/suite setup.
Runtime: ICU74 recorded provenance OK; pinned Dolt 2.6.0 and matching cached SQL-server image; rootless Podman socket and paired disabled-Ryuk opt-out. The prescribed wrapper reported PASS-THROUGH with the pinned bd and live-store selectors stripped, not an isolated clone. Each fast/CI lane used its own fresh view.

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-arxp9et7.K55dzM 3aaaf82cd704a2058a09519870a94ec0b4893f17 83f854b45d60f3c173e9636329ae94e448305e31 fork; workflow_blob=fbfaf408ae3231abc3cf786065b880f3e49fed47; six LEAF jobs need one status each.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact runner_policy.py command, EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH empty; exit 0; /var/tmp/deploy-ga-arxp9et7.KTvuAD/runner-policy.outputs |
| changes | LOCAL-PASS | ci_required_triggers.py on the recorded merge/base/source with push remote fork; exit 0; /var/tmp/deploy-ga-arxp9et7.KTvuAD/ci-closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential_provider/shared filters do not match; closure tool row. |
| pack-gate | NOT-TRIGGERED | packs/shared filters do not match; closure tool row. |
| windows-lane | LOCAL-PASS | Exact whole-module Windows build/test-link, Windows nogo analyzer build/test-link and macOS build/test-link; all exit 0; /var/tmp/deploy-ga-arxp9et7.KTvuAD/ci-windows-lane-output.txt |
| windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; own Windows/amd64 cgo=0 test dependency closure has 93 module packages and reaches none of the changed files; /var/tmp/deploy-ga-arxp9et7.KTvuAD/windows-native-reach.json |

windows_reach: none for the native Windows job’s own windows/amd64 cgo=0 test dependency closure (93 module packages, both native lists and selector included).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

PASS authorizes opening the PR. Merge requires CI / required and the deferred native Windows job green on the exact PR head. Merge authority belongs to MPR; the deployer does not merge.

## Load and lane isolation records

`criterion6-output.txt`:

```text
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
```

`fast-output.txt`:

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-arxp9et7.K55dzM head=6a057459941e tree=0166b263e8c6 dir=/var/tmp/gc-fresh-tree.vKZjw3 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-arxp9et7.K55dzM,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=3aaaf82cd704a2058a09519870a94ec0b4893f17 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.vKZjw3
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=50.91 run_max_load=52.83 run_mean_load=52.83 run_readings=1 wait_first_load=73.51 wait_max_load=81.69 wait_mean_load=56.72 wait_readings=61 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-arxp9et7.KTvuAD/fast/telemetry/gate.w1-432100 sweeps=53 gaps=0 source_errors=0 unsupported=6 bytes=176954 overhead_cpu_ms=530
GATE_BASE_RECORD base=3aaaf82cd704a2058a09519870a94ec0b4893f17 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.vKZjw3
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-arxp9et7.K55dzM head=6a057459941e tree=0166b263e8c6 dir=/var/tmp/gc-fresh-tree.ravkva modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-arxp9et7.K55dzM,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=720 wait_timed_out=0 run_start_load=14.47 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=51.81 wait_max_load=51.81 wait_mean_load=30.49 wait_readings=25 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-arxp9et7.KTvuAD/fast/telemetry/gate.w1-3691248 sweeps=28 gaps=0 source_errors=0 unsupported=6 bytes=93679 overhead_cpu_ms=227
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-arxp9et7.K55dzM head=6a057459941e tree=0166b263e8c6 dir=/var/tmp/gc-fresh-tree.LaEB0m modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-arxp9et7.K55dzM,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.43 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.43 wait_max_load=14.43 wait_mean_load=14.43 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-arxp9et7.KTvuAD/fast/telemetry/gate.w1-562172 sweeps=12 gaps=0 source_errors=0 unsupported=6 bytes=42973 overhead_cpu_ms=124
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-arxp9et7.K55dzM head=6a057459941e tree=0166b263e8c6 dir=/var/tmp/gc-fresh-tree.coG23C modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-arxp9et7.K55dzM,bazel-out
GATE_BASE_RECORD base=3aaaf82cd704a2058a09519870a94ec0b4893f17 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.coG23C
```

`criterion3-output.txt`:

```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.91 run_max_load=43.05 run_mean_load=25.34 run_readings=81 wait_first_load=13.91 wait_max_load=13.91 wait_mean_load=13.91 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.c3/telemetry/gate.w1-849212 sweeps=2454 gaps=0 source_errors=0 unsupported=6 bytes=8360217 overhead_cpu_ms=20087
```

`base-skips-repaired-output.txt`:

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-arxp9et7-base.3A56HD head=3aaaf82cd704 tree=ae90b238f2fc dir=/var/tmp/gc-fresh-tree.MEaF4a modified=0 untracked=0 ignored=0 ignored_names=-
LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.59 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=16.26 wait_max_load=16.69 wait_mean_load=15.79 wait_readings=8 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-arxp9et7.KTvuAD/base-skips-repaired/telemetry/gate.w1-643637 sweeps=25 gaps=0 source_errors=0 unsupported=6 bytes=82195 overhead_cpu_ms=212
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-arxp9et7-base.3A56HD head=3aaaf82cd704 tree=ae90b238f2fc dir=/var/tmp/gc-fresh-tree.hwFJDB modified=0 untracked=0 ignored=0 ignored_names=-
LOAD_GATE_SUMMARY threshold=15 waited_seconds=480 wait_timed_out=0 run_start_load=14.47 run_max_load=14.51 run_mean_load=14.48 run_readings=2 wait_first_load=16.19 wait_max_load=22.03 wait_mean_load=18.00 wait_readings=17 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-arxp9et7.KTvuAD/base-skips-repaired/telemetry/gate.w1-1081958 sweeps=69 gaps=0 source_errors=0 unsupported=6 bytes=231557 overhead_cpu_ms=514
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-arxp9et7-base.3A56HD head=3aaaf82cd704 tree=ae90b238f2fc dir=/var/tmp/gc-fresh-tree.ey9yqg modified=0 untracked=0 ignored=0 ignored_names=-
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.23 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.23 wait_max_load=14.23 wait_mean_load=14.23 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-arxp9et7.KTvuAD/base-skips-repaired/telemetry/gate.w1-1892974 sweeps=27 gaps=0 source_errors=0 unsupported=6 bytes=94479 overhead_cpu_ms=238
```

`native-base-skips-output.txt`:

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-arxp9et7-base.3A56HD head=3aaaf82cd704 tree=ae90b238f2fc dir=/var/tmp/gc-fresh-tree.quDWfi modified=0 untracked=0 ignored=0 ignored_names=-
LOAD_GATE_SUMMARY threshold=15 waited_seconds=300 wait_timed_out=0 run_start_load=14.23 run_max_load=17.70 run_mean_load=17.42 run_readings=3 wait_first_load=23.36 wait_max_load=23.36 wait_mean_load=17.86 wait_readings=11 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-arxp9et7.KTvuAD/native-base-skips/telemetry/gate.w1-3906075 sweeps=99 gaps=0 source_errors=0 unsupported=6 bytes=311416 overhead_cpu_ms=791
```

`ci-windows-lane-output.txt`:

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-arxp9et7.K55dzM head=6a057459941e tree=0166b263e8c6 dir=/var/tmp/gc-fresh-tree.ymue1i modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-arxp9et7.K55dzM,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=120 wait_timed_out=0 run_start_load=14.59 run_max_load=21.78 run_mean_load=19.10 run_readings=7 wait_first_load=16.69 wait_max_load=16.69 wait_mean_load=15.81 wait_readings=5 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.ci-required/windows-lane/telemetry/gate.w1-828299 sweeps=225 gaps=0 source_errors=0 unsupported=6 bytes=709254 overhead_cpu_ms=1756
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/deploy-ga-arxp9et7.KTvuAD/runs/ga-arxp9et7.c3/evidence
