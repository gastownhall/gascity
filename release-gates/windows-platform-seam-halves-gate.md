**Verdict:** **PASS**

# Windows platform seam halves — ga-0l27xpjj

Evaluated 2026-11-28T22:46:42+00:00. DEPLOY_MODE: remote; publication remote: fork.
Reviewed source: `f83d02b7238c94b7603a08f977a8a8fc138de87a`; base: `aa76ef5838d3edbe77dbfd2bc88f378b56f119e4` (`origin/main`).
Tested merge: `6fdae8df18c4238c45cb7a738f3cc2fde4abc597`; tree: `adec00c34d343c197e5f2205aaf3ce9aa4b79d5b`.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Review ga-9eyr54za records verdict pass for this exact source, build ga-dtx980qf. Single review pass per policy; no carryover or reviewer-added commit. |
| 2 | PASS | The 12 named Windows seams and both missing helpers resolve in an independent source type-check. Regression guard passed by name. Source retains the required coauthor trailer; the PR credits and links the original work. Details and remaining Windows errors below. |
| 3 | PASS | All five canonical Bazel phases, native floor, by-name owned test and CI-required accounting completed. Zero failed tests. |
| 4 | PASS | Zero unresolved HIGH blockers. Review explicitly classifies the provider provisioning gap as latent/nonblocking under the mayor's mechanical-port scope; ga-3sj6rd1a owns parity before Windows becomes usable. Minor/nit findings remain nonblocking. |
| 5 | PASS | Source and tested merge have no tracked edits; publication adds only this gate record. Final clean status verified after its commit. |
| 6 | PASS | Clean pinned merge builds with nogo: bazel build --config=remote-exec --noremote_local_fallback --keep_going //..., rc0. `/var/tmp/gc-gate-ga-0l27xpjj-muk1gz2n/c6-result.txt`. No rebase or conflict resolution. |
| 7 | PASS | One theme: missing Windows counterparts of existing cmd/gc platform seams, their helper definitions and the matching regression guard/BUILD source list. Both commits belong to ga-dtx980qf. |

merge_state: clean (origin/main@aa76ef5838d3edbe77dbfd2bc88f378b56f119e4)
gate_base_kind: current-tip
merge_validation: clean pinned merge tested; the merge authority verifies the current PR head and merge result before merging.

## Acceptance and scope

- Fresh GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go/packages source type-check at the tested merge continues past broken dependencies: controllerStateStoreUpdateAllowed, trackRetiringBeadStoreHandle, afterControllerStateStoreSwapForTest, managedCityPlatformState, markPublished, waitForCityStoreQuiesce, stopBeadsProviderAfterQuiesceDrain, quiesceCityStoreWork, refreshDrainAckedOrExitedClaimedWorkForDemand, providerOwnedDirectProbeTarget, builtinProviderOwnedOp and generatedProgram all resolve, as do installFakeBdOnPath and shellLifecycleHookForTest. No error occurs in any of the ten changed files. Receipt: `/var/tmp/gc-gate-ga-0l27xpjj-muk1gz2n/windows-acceptance-verified.json`.
- This is not a clean Windows build: cmd/gc has six remaining errors, its test variant twenty, and four dependency packages still fail. They include unrelated Getpgrp, unix.Stat/Flock and missing Windows process/test support. The type-check is evidence for the missing-definition criteria only.
- TestNotWindowsSeamsHaveWindowsHalves passed in both unit and integration-package output. The three Windows-only test files add helpers, not top-level tests. All nine changed Go files independently passed gofmt -l; BUILD regeneration produced no drift.
- The reviewed green commit retains `Co-authored-by: trowsey <3449066+trowsey@users.noreply.github.com>`. The public PR must thank/credit trowsey for code from #8559 and link #8559, #9215 and #9296. The original contributor PR/branch is not a deploy target and was not touched by this gate.
- Provider-owned Windows provisioning parity (project identity, fresh-directory anchoring, shared-server pinning, proxied idle-timeout projection (Windows pins 0) and other script changes) is a known latent gap tracked by ga-3sj6rd1a, explicitly not a blocker for this bounded port. LiveReader semantics remain on ga-7pzy2dam.
- Post-merge landing-SHA criterion on ga-bib4redc is deferred to a separate observation minted after PR creation; it is not met or waived at this gate. Window: 24 hours after merge.

## Test evidence

Run root: `/var/tmp/gc-gate-ga-0l27xpjj-muk1gz2n`. Canonical evidence: `/var/tmp/gc-heavy-gate/runs/ga-0l27xpjj.c3/evidence`.

test_cmd: `gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-0l27xpjj.ZqvpP0 --base aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 --bead-json /var/tmp/gc-gate-ga-0l27xpjj-muk1gz2n/bead.json --owned /var/tmp/gc-gate-ga-0l27xpjj-muk1gz2n/owned.tsv --run-dir /var/tmp/gc-heavy-gate/runs/ga-0l27xpjj.c3/evidence` (detached systemd service).
The full unit phase runs make -k check, including bazel test //... and the shell guards; acceptance, integration-packages, full integration excluding the latency list, then the separate latency phase follow. Every farm phase forces --config=remote-exec --nocache_test_results --noremote_local_fallback. Full exact commands, raw BEP and per-job logs are retained.

test_cmd_scope: full-suite
test_counts: 159854 PASS / 0 FAIL / 618 SKIP (top-level result lines once per job, including repeated tests).
diff_tests_executed: TestNotWindowsSeamsHaveWindowsHalves PASS (unit-0e1499ad8e8a0a6b9d81.log and integration-packages-074fc6c34a1fb2577127.log).
test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-0l27xpjj.c3/evidence/remote/logs` (571 retained logs).
heavy_mode: none
waiver_ref: none
failure_attribution: n/a (no failed tests)
ci_lane_run: n/a (no CI configuration change)
format_lane: pinned make fmt-check PASS; policy_lane: pinned make lint / remote nogo PASS; drift_lane: make bazel-sync then git diff --exit-code PASS. Each used a separate fresh view of the tested merge before canonical C3.

skip_justification: full reasons remain in execution.json. Farm inventory has 514 other/platform/opt-in rows and 90 environment-absence rows, including subtests; every environment-absence root received its required native floor selection. No diff-owned test skipped. SHARED-HUNKS from Windows helper files were answered with fresh controls at the exact pinned base: 189/189 unit, 68/68 integration and 36/36 native floor SKIPs are pre-existing, new0 reason-changed0 diff-owned0. All 164 candidate skip sites are outside changed lines/functions. The native comparison reused the floor's exact cmd/gc command and scrubbed environment, so the installed-herdr opt-in reason is also proven at base; earlier cross-profile diagnostic comparisons are superseded. Receipts: skip-compare-unit.txt, skip-compare-integration.txt, skip-compare-native-exact.txt and skip-sites-verified.txt under the run root.

COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a15, head rbe-a13)

floor_topup: complete, 16/16 steps; beadstest, environment-absence roots, Darwin compile and runner self-tests. owned_topup: empty (owned guard ran on the farm). latency_leg: measured under a clear probe, both configured budgets PASS.
load_threshold: 15; load_waited_seconds: 600; load_wait_timed_out: 1; run_start_load: 33.63; run_max_load: 31.90; run_mean_load: 28.35; run_readings: 8 (native floor).
Remote outer load: waited0 timeout0 start38.89 max53.45 mean29.48 readings71; remote admission does not wait for local load and was released before the floor.
Native base control: threshold15 waited600 timeout0 start14.90 max16.08 mean15.68 readings2; waitfirst19.83 max19.83 mean16.76 readings21.
Windows source measurement: threshold15 waited1801 timeout1 start28.12 runmax/mean NA readings0 (shorter than sampler interval); waitfirst35.13 max53.08 mean29.71 readings61. The bounded ordinary wait proceeded as prescribed; no threshold was raised.

Compact execution record (large arrays retained at the full pointer):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-0l27xpjj.c3/evidence/remote","gate_base":"aa76ef5838d3edbe77dbfd2bc88f378b56f119e4","gate_head":"f83d02b7238c94b7603a08f977a8a8fc138de87a","admission":{"class":"remote","floor_gib":25.0,"free_gib":54.14995574951172,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"aa76ef5838d3edbe77dbfd2bc88f378b56f119e4","head":"f83d02b7238c94b7603a08f977a8a8fc138de87a","merge":"6fdae8df18c4238c45cb7a738f3cc2fde4abc597","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"5d6cb578f41d9a6a301d033421a94820c89e7de02dc7ad0a0db6bce4f83b1726"},"test_exec_bep":{"unit":{"results":427,"remote_executed":427,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":15,"remote_executed":15,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":15314.911,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":{"elided_array":{"items":1,"bytes":873}},"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-0l27xpjj.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":33.63,"run_max_load":31.9,"run_mean_load":28.35,"run_readings":8,"wait_first_load":15.51,"wait_max_load":34.77,"wait_mean_load":28.86,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216206}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":159854,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestNotWindowsSeamsHaveWindowsHalves PASS (integration-packages-074fc6c34a1fb2577127.log, unit-0e1499ad8e8a0a6b9d81.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

Full execution.json retained: 6083 lines; /var/tmp/gc-heavy-gate/runs/ga-0l27xpjj.c3/evidence/execution.json; SHA256 13482861d85640585081d65801cfbbc8f5941763b1780580adcba9b13a245a58.

## Required CI job accounting

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-0l27xpjj.ZqvpP0 aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 f83d02b7238c94b7603a08f977a8a8fc138de87a fork`; workflow blob `fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612`; 6 LEAF jobs. Tool output: `/var/tmp/gc-gate-ga-0l27xpjj-muk1gz2n/ci-required-triggers.txt`.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temporary output> python3 .github/workflows/scripts/runner_policy.py; exit0; `/var/tmp/gc-gate-ga-0l27xpjj-muk1gz2n/runner-policy.log` and runner-policy.out. |
| changes | LOCAL-PASS | Closure tool command above exit0, all path filters no match; ci-required-triggers.txt. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: needs.changes.outputs.credential_provider == 'true'; filter no match. |
| pack-gate | NOT-TRIGGERED | Tool row: needs.changes.outputs.packs == 'true'; filter no match. |
| windows-lane | LOCAL-PASS | All four exact workflow run commands, including tools/nogo working directory and whole-module Darwin build/test compilation, exit0. `/var/tmp/gc-gate-ga-0l27xpjj-muk1gz2n/windows-lane.sh`; `/var/tmp/gc-gate-ga-0l27xpjj-muk1gz2n/windows-lane-result.txt`; detached run `/var/tmp/gc-heavy-gate/runs/ga-0l27xpjj.ci-required/windows-lane`. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Runner resolves to blacksmith-4vcpu-windows-2025. Its own allowlist/import closure computed successfully: 10 module packages, no changed non-test input reached; `/var/tmp/gc-gate-ga-0l27xpjj-muk1gz2n/windows-native-reach.json`. |

windows_reach: none (windows-lane-test's own credentialprovider/genshell/processgroup allowlist, not another job's helper).
windows-lane load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.93 run_max_load=22.17 run_mean_load=19.02 run_readings=4 wait_first_load=15.61 wait_max_load=16.32 wait_mean_load=15.67 wait_readings=8 read_errors=0
The CI command used fresh-tree-run.sh outside the load wait/isolation wrapper. The wrapper reports PASS-THROUGH for the temporary path, so this is a fresh checkout with pinned bd, not a container-isolation claim; GC_GATE_DELTA and GC_GATE_REMOTE_ENABLED were inherited. Windows/Mac builds compile without running their foreign test executables.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

This PASS authorizes PR opening. Merge requires CI / required and the deferred native Windows job to succeed on the current PR head (or a job skipped by its own false path filter).

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0l27xpjj.c3/evidence
