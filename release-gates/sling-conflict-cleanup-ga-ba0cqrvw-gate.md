# Sling conflict cleanup release gate

**Verdict:** **PASS**

Bead: ga-ba0cqrvw; build: ga-x9hgdu; review: ga-3nbrhxv8.
Reviewed source: `7abd126add379d87bc320b80b9ef4b1d3fff44b2`.
Gate base: `a34ec576179ab4ee6f6a394c11244254cb34f28a`; tested merge: `55aaececa63b62c1de0ec77803252870568be886`.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-3nbrhxv8 records PASS on the exact reviewed source; SHA resolved with git. |
| 2 | Acceptance | PASS — E1-E4: source-only roots name delete-source; convoy-only roots name workflow delete with --force; mixed roots name both. CLI and both API surfaces share the root facts. Blocking and override decisions are unchanged. Four owned tests pass by name. |
| 3 | Tests and required jobs | PASS — the full fresh remote chain, split-strict, all native floor steps, policy, generated drift, CI accounting, dashboard checks and preview pass; details below. |
| 4 | Review findings | PASS — no unresolved HIGH finding in the reviewed record. |
| 5 | Clean branch | PASS — reviewed tree is clean; publication checks require a clean commit containing only this gate record beyond the reviewed source. |
| 6 | Merge/build | PASS — clean merge into the recorded base; remote Bazel build/nogo //... succeeds, 1511 targets, 197.783 seconds. |
| 7 | Single theme | PASS — nine Go files implement one conflict-cleanup hint change. Ancestry scope helper passes with ga-ba0cqrvw and ga-x9hgdu; no stack or internal documentation leak. |

merge_state: clean (origin/main@a34ec576179a)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: a34ec576179ab4ee6f6a394c11244254cb34f28a

Fast lane: PASS. Policy is make lint with remote nogo, //:go_format_test, and the four make check guards. Each lane uses a fresh view and gate-base.sh. BUILD drift is make bazel-sync then git diff --exit-code; schema drift is make check-schema then git diff --exit-code docs/reference/. Both are empty. Known-red precheck proceeds: check-routed-test-rows green; ga-1ptv4jey is a stale tracker.

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.eHHQCtt6 --base a34ec576179ab4ee6f6a394c11244254cb34f28a --bead-json /var/tmp/gc-heavy-gate/runs/ga-ba0cqrvw.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-ba0cqrvw.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-ba0cqrvw.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 162701 PASS / 0 FAIL / 612 SKIP (top-level main/floor result lines, summed per job)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-ba0cqrvw.c3/evidence/remote/logs
heavy_mode: none
waiver_ref: none
failure_attribution: none
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-only owned tests)

diff_tests_executed:
  TestPrintSourceWorkflowConflictCleanupMatchesRootShape PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-2bde55fab377f50b4739.log)
  TestSlingChildOutcomesHintMatchesRootShape PASS (integration-packages-6056d61afb686e183ed4.log, unit-00130d8c2aec306b5e94.log)
  TestCheckLegacySourceWorkflowConflictLeavesSourceBeadRootsUnmarked PASS (unit-05ce0601b02df1eb2a26.log)
  TestCheckLegacySourceWorkflowConflictMarksConvoyTrackedRoots PASS (unit-05ce0601b02df1eb2a26.log)
GATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name

| Remote phase | Fresh first-attempt results |
|---|---|
| unit | 429 |
| acceptance | 25 |
| integration-packages | 87 |
| integration-full | 16 |
| integration-latency | 1 |
| split-strict | 30 |

test_exec_bep: phase *.bep.json and *.evidence.json under the remote evidence directory; 558 core and 30 split-strict results. Every result is remote, uncached, attempt 1 and inside its phase window. Split-strict owes both targets and its workflow verdict is pass; its compatibility logs and baseline verdict are separate from the main/floor counts above.
farm_test_seconds: 15471.866
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 55.09705352783203, "waited_seconds": 0.001}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none
owned_topup: none needed; all four owners passed in the core output
latency_leg: complete, attempt 1, clear farm probe; both budget tests PASS. Probe waited 20 seconds; six window readings, max load1 49.55 against threshold 50, zero readings over threshold.
floor_topup: complete, all 14 steps exit 0; includes 11 package groups, Darwin compile and both runner self-tests. Remote slot released before this local work. Load: {"read_errors": 0, "run_max_load": 14.65, "run_mean_load": 13.85, "run_readings": 7, "run_start_load": 13.74, "threshold": 15, "wait_first_load": 13.74, "wait_max_load": 13.74, "wait_mean_load": 13.74, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
skip_inventory: execution.json retains every reason. Unit process exclusions are exercised in integration; environment-absence groups are rerun natively. Remaining helper, platform and fixture exclusions are unowned; the four changed test files have no skip call and every owned test reports PASS. No owned skip is excused.

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.eHHQCtt6 a34ec576179ab4ee6f6a394c11244254cb34f28a 7abd126add379d87bc320b80b9ef4b1d3fff44b2 fork; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs need a status.

| Leaf job | Account | Evidence |
|---|---|---|
| changes | LOCAL-PASS | ci-required/closure.txt |
| runner-policy | LOCAL-PASS | own script with pull_request/quad341; runner-policy.out and runner-policy.log |
| credential-provider-windows | NOT-TRIGGERED | credential_provider filter does not match |
| pack-gate | NOT-TRIGGERED | packs filter does not match |
| windows-lane | LOCAL-PASS | Own Windows build/tests and macOS build/tests: windows-lane-output.txt. Own analyzer build/tests from tools/nogo: windows-nogo-and-vet-output.txt. All required commands exit 0. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to blacksmith-4vcpu-windows-2025. Native closure and Windows vet below. |

windows_reach: native allowlist/selector computed under Windows amd64 CGO=0, default and integration (92 module directories each): internal/sling/sling_core.go, internal/sling/sling_test.go, internal/sling/source_workflow_graph_leg_test.go, internal/sourceworkflow/sourceworkflow.go. Both tag-set vet runs on the native roots plus sourceworkflow pass. Credential-provider closure has no changed path.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

Dashboard: make dashboard-check with remote-exec/no-local-fallback, 10/10 targets pass (Playwright freshly executed); tracked diff remains empty. make dashboard-build-npm followed by npm run preview serves the HTML and JavaScript asset, then the owned process group is stopped.
DASHBOARD_PREVIEW PASS url=http://127.0.0.1:41209/ asset=/assets/index-BOJb5U98.js pid=633505 pgid=633505

Evidence root: `/var/tmp/gc-deploy-ga-ba0cqrvw.NcxiLu5M`. C6: c6-output.txt; policy: fastlane-2-output.txt; drift: drift-output.txt; suite: c3-output.txt and test-evidence.txt; CI: ci-required/; dashboard: dashboard-output.txt. FRESH_TREE_RECORD, GATE_BASE_RECORD and load records remain in those logs.

Load policy: threshold 15. Policy lane waited 300 seconds, no timeout, start 14.80, max 18.37, mean 18.05, two run readings. Native floor waited zero, no timeout; its full load record is above. CI load records remain in its two output files. No suite result was reused or stitched across attempts.

Release criteria source: supplied release-gate protocol plus repository AGENTS.md, TESTING.md, Makefile and merged CI; docs/PROJECT_MANIFEST.md is absent. This PASS authorizes PR opening. Merge requires CI / required and the deferred Windows native job green on the PR head.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-ba0cqrvw.c3/evidence
