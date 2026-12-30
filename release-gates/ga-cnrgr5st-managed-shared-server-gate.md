# Managed shared-server real-bd acceptance gate

**Verdict:** **PASS**

Bead: ga-cnrgr5st; build lineage: ga-9p8m2q / ga-98etakqk; review: ga-6lzpmwak.
Reviewed source: b035bcb66ce0bc653027f70b1dce50bca0a7cd59
gate_base: 576a36ba703e3e24f6a8857f62d18b06765e4558
Validation merge: 1187b26be861e19f48bbf2d60704afd40740d961
DEPLOY_MODE: remote; base: origin/main; publish remote: fork.
merge_state: clean (origin/main@576a36ba703e3e24f6a8857f62d18b06765e4558)
gate_base_kind: current-tip
merge_validation: merged result built and vetted; no rebase.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | ga-6lzpmwak records style, security and spec PASS at the reviewed source; no carryover or reviewer-added-test exception. |
| 2 | PASS | New real-bd test passed in 66.92s: polluted user config; managed city and rig pins; both reads under exclusive shared-server lock; explicit-endpoint control still reaches that lock. Code: test/acceptance/beads_managed_shared_server_test.go. Shard layout and heavy-test registration are covered by the unit policy checks and drift check. |
| 3 | PASS | Full criterion-3 chain and independent retained-log read pass; CI job accounting appears below. |
| 4 | PASS | No unresolved HIGH review finding; optional low style nit is non-blocking. |
| 5 | PASS | Isolated branch contains reviewed commits plus this record; publication checks require a clean working tree. |
| 6 | PASS | bazel build --config=remote-exec --noremote_local_fallback //... on the validation merge: 1531 targets; build/nogo exit 0. |
| 7 | PASS | One theme: real-bd acceptance coverage of managed shared-server isolation, with its shard bookkeeping. Three source files, +136/-1; no production-code change. |

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.jfnhNQ --base 576a36ba703e3e24f6a8857f62d18b06765e4558 --bead-json /var/tmp/gate-ga-cnrgr5st.Mf5wVj/bead.json --owned /var/tmp/gate-ga-cnrgr5st.Mf5wVj/owned.tsv --run-dir /var/tmp/gate-ga-cnrgr5st.Mf5wVj/c3/evidence
All five Bazel phases force --nocache_test_results --noremote_local_fallback --config=ci --keep_going and verbose Go test results. The unit phase runs make -k check; acceptance includes solo targets; integration-packages and the full integration suite run in their tagged lanes; latency budgets run separately.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_exec_bep: unit=452/452, acceptance=26/26, integration-packages=97/97, integration-full=17/17, integration-latency=1/1 fresh remote results; total 593; 0 cached locally/remotely, 0 retried, 0 other strategy; all phase windows verified.
Unit: 316/316 targets; acceptance: 8/8; integration-packages: 40/40; full integration: 17/17 shards (slowest 308.6s).
test_counts: PASS=167223 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 609 logs; a test that several jobs run counts once per job; sub-tests are not counted)
diff_tests_executed:
  TestBeadsManagedServerIgnoresUserLevelSharedServerGate PASS (acceptance-a5e8b4dd0a96f0473af0.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
test_log_dir: /var/tmp/gate-ga-cnrgr5st.Mf5wVj/c3/evidence/remote/logs
skip_justification: unchanged platform/opt-in/fixture-shape skips, inventoried in skip-inventory.json and rechecked by the native floor where required. This diff changes no shared helper or production input; its sole owned test ran and passed. Counts above sum repeated jobs and are not unique-test counts.
waiver_ref: none
failure_attribution: none (0 failures)
heavy_mode: none
split_strict: not-required, ok=true; none of the workflow's storage path globs match.
delta_gate: shadow, full, reason=not-gate-pr; no narrowing.
rbe_state: eligible; certificate valid; worker-env tree pin equals origin/main pin; details in execution.json.
fallback_reason: none
admission: remote, 25 GiB floor, 53.093 GiB free, cap 2, wait 0.001s; slot released before the floor.
farm_test_seconds: 13548.646
owned_topup: none required.
floor_topup: complete; 16/16 steps exit 0; cmd/gc namespace proof, compile and contained execution pass; suspect containment skips=0.
latency_leg: measured, both named budgets PASS on first attempt under clear probe; farm wait 10s; max_load1=47.29 < 50; 0 over-threshold samples.
load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 11.31; run_max_load: 14.15; run_mean_load: 13.37; run_readings: 7 (native floor).
platform_lane_log: n/a (no Windows-tagged owned test)
ci_lane_run: n/a (no CI-config diff)

policy_lane: make lint (nogo, remote-exec/no local fallback), bazel test //:go_format_test (1/1 PASS), make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary: PASS.
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.jfnhNQ head=1187b26be861 tree=a25d9c1aa3d1 dir=/var/tmp/gc-fresh-tree.0XTokv modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.jfnhNQ,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=576a36ba703e3e24f6a8857f62d18b06765e4558 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.0XTokv
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec then git diff --exit-code: PASS.
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.jfnhNQ head=1187b26be861 tree=a25d9c1aa3d1 dir=/var/tmp/gc-fresh-tree.DyDXZE modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.jfnhNQ,bazel-out
GATE_BASE_RECORD base=576a36ba703e3e24f6a8857f62d18b06765e4558 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.DyDXZE
known_red_precheck: proceed reason=nothing-known-red; check-routed-test-rows green.

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.jfnhNQ 576a36ba703e3e24f6a8857f62d18b06765e4558 b035bcb66ce0bc653027f70b1dce50bca0a7cd59 fork; ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.
ci_required_accounting:
- changes | LOCAL-PASS | ci_required_triggers.py exit 0; ci-required-triggers.txt.
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py; exit 0; runner-policy-output.txt.
- credential-provider-windows | NOT-TRIGGERED | credential_provider filter: no match.
- pack-gate | NOT-TRIGGERED | packs filter: no match.
- windows-lane | LOCAL-PASS | bash /var/tmp/gc-cnrgr5st-windows-cross.sh: workflow's own Windows build, whole-module test-binary compile, nogo analyzer build/compile, and Darwin build/whole-module test-binary compile; exit 0; windows-cross-output.txt. Compile-only commands use -run '^$' -exec /bin/true and are not runtime-test evidence.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows runner required.
windows_reach: none for windows-lane-test; GOOS=windows CGO_ENABLED=0 go list -mod=readonly -test -deps over every job package, including the extra herdr shell test; all changed paths are outside its closure. windows-native-reach-complete.txt.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
Cross-compile load: threshold=15, wait=0s, start=12.72, max=15.92, mean=14.65, readings=7. Runner-policy start=13.07, wait=0s.

Evidence root: /var/tmp/gate-ga-cnrgr5st.Mf5wVj; execution.json, independent evidence-read.txt, phase BEPs, retained per-job logs and lane outputs are kept. Canonical C3 discovery path resolves to this same completed run.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-cnrgr5st.c3/evidence
