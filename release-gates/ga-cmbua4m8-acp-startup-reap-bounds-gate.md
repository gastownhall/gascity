# ACP startup reap bounds — release gate (ga-cmbua4m8)

**Verdict:** **PASS**

reviewed_commit: db8f70d68a154153f29e2649099995622054e7e9
review_bead: ga-7lu3ny0u
build_bead: ga-mcl1l9
gate_base: 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562
merge_head: a2fcacfb57892f8302f2d392faeb32491876929d
merge_state: clean (origin/main@77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562)
gate_base_kind: current-tip
merge_validation: merge result built and vetted here
deploy_mode: remote
push_remote: fork (origin dry-run exit 1)
run_root: /var/tmp/ga-cmbua4m8-gate.k78e49_d

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Review ga-7lu3ny0u passes the exact source. Independently verified additive reviewer tests with reviewer-added-tests.sh; no carryover. |
| 2 | Acceptance criteria met | PASS | Six bounded post-kill waits, retained reservation/drain, bounded startup Stop and lock polling, typed non-gone errors and release ordering checked against code and all 10 owned passing tests. Whole ACP race: 441 PASS, 0 FAIL, 0 SKIP, no DATA RACE. Contract docs travel with the change. Required caller follow-ups are separate, as item 7 requires; PR body carries the caller table and Refs #7170. |
| 3 | Required tests and lanes pass | PASS | Canonical complete full-suite run is valid, exit 0. 166747 PASS / 0 FAIL / 627 SKIP; 10/10 owned tests pass by name. Five uncached remote phases, native floor and CI accounting below. No failure attribution or waiver. |
| 4 | No unresolved HIGH review findings | PASS | Review records no blocker/major. Minor doc/test-pinning follow-up: ga-bhgj9o66. |
| 5 | Source clean | PASS | Tested merged source has empty git status --porcelain after the run. Publication carries only this evidence record above the reviewed source; clean publish checkout is verified on the bead before push. |
| 6 | Merge state, build and vet | PASS | bazel build --config=remote-exec --noremote_local_fallback //...; 1531 targets, 29029 actions, exit 0 (nogo includes vet), 202.830s. c6-result.log. |
| 7 | One feature theme | PASS | ACP bounded startup/Stop waits and reservation ownership, its tests and contract notes. Ancestry guard passed for ga-cmbua4m8, ga-mcl1l9 and ga-7lu3ny0u. No stack/cascade or internal-doc contamination. |

reviewer_tests_verified: 66bdb5a57c1258e2e53a7d4777015c2433da7a46 -> db8f70d68a154153f29e2649099995622054e7e9 files=internal/runtime/acp/startup_reap_bound_test.go

## Fast lane

fast_lane: PASS before canonical launch. Each lane used its own fresh-tree-run.sh view and gate-base.sh pin; FRESH_TREE_RECORD and GATE_BASE_RECORD are retained in format.log, policy.log and drift.log.
policy_lane: make lint (nogo), then make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary — all PASS. make check-hooks confirms .githooks active.
format_lane: remote bazel test //:go_format_test — PASS.
drift_lane: CI's make bazel-sync then git diff --exit-code — PASS.
known_red_precheck: proceed reason=nothing-known-red; ga-1ptv4jey's routed-test guard passes this merge.

## Canonical test evidence

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-cmbua4m8 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.RLlEBz --base 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 --bead-json /var/tmp/ga-cmbua4m8-gate.k78e49_d/bead.json --owned /var/tmp/ga-cmbua4m8-gate.k78e49_d/diff-owned.txt --run-dir /var/tmp/ga-cmbua4m8-gate.k78e49_d/c3/evidence
test_cmd_scope: full-suite
test_run_complete: true
test_exec_mode: remote-exec
fallback_reason: none
heavy_mode: none
waiver_ref: none
failure_attribution: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
test_log_dir: /var/tmp/ga-cmbua4m8-gate.k78e49_d/c3/evidence/remote/logs
execution_json: /var/tmp/ga-cmbua4m8-gate.k78e49_d/c3/evidence/execution.json
farm_test_seconds: 13654.669
admission: remote, 25 GiB floor, 53.935375 GiB free, cap 2, immediate admission; slot returned before native floor.
rbe_state: kill switch absent, certificate valid until 2027-01-09, worker-env tree pin equals origin/main pin.
delta_gate: shadow, full, not-gate-pr; no narrowing applied.
owned_topup: none needed.
floor_topup: complete, 14 steps exit 0 (environment-absence packages, beadstest and mandatory Darwin/runner self-checks).
latency_leg: measured, clear-probe, both named budget tests PASS; main integration leg ran neither.
split_strict: not-required, no match in the workflow's 17 storage path globs; ok=true.

| Phase | Fresh remote receipts | Cached / retries | Result |
|---|---:|---|---|
| unit | 451 | 0 remote + 0 local / 0 retries | PASS, window valid |
| acceptance | 25 | 0 remote + 0 local / 0 retries | PASS, window valid |
| integration-packages | 97 | 0 remote + 0 local / 0 retries | PASS, window valid |
| integration-full | 17 | 0 remote + 0 local / 0 retries | PASS, window valid |
| integration-latency | 1 | 0 remote + 0 local / 0 retries | PASS, window valid |

GATE_TEST_EVIDENCE logs_dir=/var/tmp/ga-cmbua4m8-gate.k78e49_d/c3/evidence/remote/logs logs=605 logs_with_results=534
test_counts: PASS=166747 FAIL=0 SKIP=627
  (top-level result lines, column 0, summed over the 605 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+59 more)
diff_tests_executed:
  TestReapBoundDefaultsAreTheGraceConstants PASS (integration-packages-cc430839a756656daa1e.log, unit-b286b5fdbb07f0525a4e.log)
  TestStartReapDrainClearsTheSentinelBeforeItReleasesTheLock PASS (integration-packages-cc430839a756656daa1e.log, unit-b286b5fdbb07f0525a4e.log)
  TestStartReapDrainReleasesAfterProcessConfirmedDead PASS (integration-packages-cc430839a756656daa1e.log, unit-b286b5fdbb07f0525a4e.log)
  TestStartReapHandoverIsSingleOwner PASS (integration-packages-cc430839a756656daa1e.log, unit-b286b5fdbb07f0525a4e.log)
  TestStartReapWaitExpiryKeepsReservation PASS (integration-packages-cc430839a756656daa1e.log, unit-b286b5fdbb07f0525a4e.log)
  TestStopDuringStartupIsBounded PASS (integration-packages-cc430839a756656daa1e.log, unit-b286b5fdbb07f0525a4e.log)
  TestStopLifecycleLockErrorReturnsAtOnce PASS (integration-packages-cc430839a756656daa1e.log, unit-b286b5fdbb07f0525a4e.log)
  TestStopLifecycleLockWaitIsBounded PASS (integration-packages-cc430839a756656daa1e.log, unit-b286b5fdbb07f0525a4e.log)
  TestStopWaitsOutALifecycleLockReleasedWithinTheBound PASS (integration-packages-cc430839a756656daa1e.log, unit-b286b5fdbb07f0525a4e.log)
  TestStopWhileStartDrainsThenSucceeds PASS (integration-packages-cc430839a756656daa1e.log, unit-b286b5fdbb07f0525a4e.log)
GATE_TEST_EVIDENCE_RESULT ok: 10 diff-owned tests verified by name

skip_inventory: /var/tmp/ga-cmbua4m8-gate.k78e49_d/all-skip-inventory.json; 685 skip events including subtests (545 other, 140 environment-absence), versus the reader's 627 column-zero events. No ACP skip. Platform, opt-in, provider capability and fixture skips retain their reasons; unit-lane process skips have integration coverage, and the environment-absence selections ran in the native floor. No owned SKIP was accepted.
skip_justification: 317 resolved source sites checked. Six sites belong to a main-side test file absent from the older reviewed source; identical pinned-base/tested-merge blobs and --site on the already-recorded tested merge prove that file unchanged. Four shared runtime helper sites resolved by t.Helper callsite and reason. Exact outputs: skip-site-checks.json and skip-proof-supplement.json. The only SHARED-HUNKS are in the new ACP test file; default and integration import closures of all 41 skip packages contain zero ACP test variants (skip-helper-import-closure.json). New ACP helpers cannot reach these skips. No remaining unresolved source site.

load_threshold: 15
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.31 run_max_load=20.58 run_mean_load=14.84 run_readings=38 wait_first_load=13.31 wait_max_load=13.31 wait_mean_load=13.31 wait_readings=1 read_errors=0
floor_load: {"read_errors": 0, "run_max_load": 15.22, "run_mean_load": 13.59, "run_readings": 7, "run_start_load": 10.96, "threshold": 15, "wait_first_load": 10.96, "wait_max_load": 10.96, "wait_mean_load": 10.96, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}

## CI job accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.RLlEBz 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 db8f70d68a154153f29e2649099995622054e7e9 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs, output ci-closure-final.txt. check is an aggregator.
ci_required_accounting:
- runner-policy | LOCAL-PASS | Workflow command with EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= and captured GITHUB_OUTPUT; exit 0; ci-runner-policy-result.log
- changes | LOCAL-PASS | ci_required_triggers.py tool account; exit 0; ci-closure-final.txt
- credential-provider-windows | NOT-TRIGGERED | credential_provider filter false; ci-closure-final.txt
- pack-gate | NOT-TRIGGERED | packs filter false; ci-closure-final.txt
- windows-lane | LOCAL-PASS | All four workflow cross-build/test-compile commands for Windows, nogo and macOS; exit 0; ci-windows-lane-result.log
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows runner required; own allowlist + Windows-only list + herdr-test import closure measured in windows-native-reach.txt
windows_reach: credential-provider-windows none (windows_reach.sh exit 0); windows-lane-test own native-list closure: internal/runtime/REQUIREMENTS.md, internal/runtime/acp/AGENTS.md, internal/runtime/acp/BUILD.bazel, internal/runtime/acp/acp.go; cross-build/test compilation passes. Native results remain deferred, never claimed here.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

## Acceptance audit and limits

The PR body carries the source bead's caller audit, 3 s reap / 8 s Stop bounds, 50 ms lock polling, drain lifetime (confirmed exit or gc exit), retry cost, unchanged FindRuntimesBySessionID and Refs #7170. New caller follow-up ga-9sxh35lb covers Manager.Create's matching-sidecar recovery masking the typed error; source-confirmed, no Manager reproduction in this gate. PM verified its validator route in gcg-30126081 and explicitly introduced no deploy blocker. Existing ga-5twg4tte covers failed-create Stop discarding the typed error; ga-5lpng0by proposes reducing repeated 8 s serial Stop cost. These are separate from the provider scope, as required by source item 7.

Supplementary race proof: acp-race-result.log, --nocache_test_results --@rules_go//go/config:race --norun_validations; full separate nogo lane already passed. Go console SYN markers were removed from a copy solely for gate-test-evidence.py, with raw/copy SHA256 receipts in acp-race-log-normalization.json. Raw log preserved; 441 PASS / 0 FAIL / 0 SKIP, all 10 owned names, no DATA RACE. The original unusable 0/0/0 hand count is retained as acp-race-counts-unusable.json and is not evidence. The process-outliving-SIGKILL condition uses the injected reap seam, not a real D-state process.

C6 setup correction: the first launcher rejected an unsupported telemetry argument before any build, rc 2; corrected to documented wait-record under c6-corrected. Both receipts retained. No source correction or test retry. docs/PROJECT_MANIFEST.md is absent; the deployment pack criteria and repository TESTING.md govern this gate.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/ga-cmbua4m8-gate.k78e49_d/runs/ga-cmbua4m8.c3/evidence
