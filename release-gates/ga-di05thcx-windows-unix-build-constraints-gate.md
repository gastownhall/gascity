# Windows test and fixture build constraints

**Verdict:** **PASS**

Deploy bead: `ga-di05thcx`. Review: `ga-5tmzh3rv`; build lineage: `ga-1buurzne`, `ga-9oqltzgk`.
Reviewed source: `ccfd99f0583e45f2a6956d5d80224ee785978da1`. Pinned base: `aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`.
Validated merge: `33f78553af0d146ce68ddc39ae295e593595cd8a`; tree `255ef405b7bdfa37a3d694e8a612355ec157c584`.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer round 2 explicitly passes the exact reviewed source; the one-commit two-file carve-out was independently checked. |
| 2 | PASS | Platform constraints match Unix-only fixtures; portable helpers remain portable. Static Windows-gap guard passes. Full suite, all four commands of the Windows/macOS cross-compile job, and exact carve-out assertions pass. The PR carries the per-file disposition and explicitly excludes the two restored Windows test repairs. |
| 3 | PASS | Fresh complete canonical suite, both diff-owned tests by name, fast lanes, native floor, skip proofs and all six required leaf jobs accounted for below. |
| 4 | PASS | No unresolved high-severity finding. Review carries only the unchanged moved-test comment nit. |
| 5 | PASS | Reviewed source and validation checkout clean before recording this checklist; publication adds only this record and verifies the committed checkout is clean. |
| 6 | PASS | Clean pinned merge builds and vets: `bazel build --config=remote-exec --noremote_local_fallback --keep_going //...`, exit 0. |
| 7 | PASS | One theme: repair Windows build selection for tests/fixtures while preserving portable helpers and Linux/macOS coverage. No independent behavior feature or CI configuration change. |

merge_state: clean (origin/main@aa76ef5838d3edbe77dbfd2bc88f378b56f119e4)
gate_base_kind: current-tip
gate_base_sha: aa76ef5838d3edbe77dbfd2bc88f378b56f119e4
merge_validation: live GitHub main ruleset 14017226 has active SQUASH/ALLGREEN merge queue; required checks run on merge groups. Snapshot: `/var/tmp/gc-gate-ga-di05thcx-q4ifrg6h/main-ruleset.json`. MPR owns merge-time resolution and the exact-head merge.

## Acceptance and fast lanes

Exactly one commit after the reviewed green restores only `internal/session/elevation_windows_test.go` and `internal/sling/beadid_windows_test.go`; both blobs equal the pinned base. All other reviewed content is preserved, and the original builder branch remains. These two Windows test repairs are excluded by the mayor's carve-out; their native-run-list work carries them separately.

`acceptance-static.json`, `gofmt-verified.json`, `c6-result.txt` and `fast-result.txt` under `/var/tmp/gc-gate-ga-di05thcx-q4ifrg6h` retain the assertions and command output. All 35 changed Go files pass gofmt.

policy_lane: pinned `run-pinned-lint.sh -- make lint`, exit 0 (nogo lint/vet).
format_lane: pinned `run-pinned-lint.sh -- make fmt-check`, exit 0.
drift_lane: `make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec && git diff --exit-code`, exit 0.
Each fast lane used a separate fresh view at the pinned merge; each FRESH_TREE_RECORD says modified=0, untracked=0, ignored=0. The format and policy GATE_BASE_RECORD pins match the base above. No fast lane wrote the suite checkout.

## Criterion 3

test_cmd: `gate-criterion3.sh --repo <pinned merge> --base aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 --bead-json <live bead> --owned <derived tests> --run-dir /var/tmp/gc-heavy-gate/runs/ga-di05thcx.c3/evidence` via `gate-detached-run.sh`. Its unit phase runs `make -k check` (whole `//...` plus shell guards); acceptance covers both Tier A targets; integration-packages covers its full suite; full integration excludes only the separately measured latency tests. Exact commands/flags are retained in `execution.json` and each phase stdout.
test_cmd_scope: full-suite
test_counts: 159865 PASS, 0 FAIL, 618 SKIP (top-level result lines summed over retained job logs; subtests excluded).
test_exec_mode: remote-exec
test_exec_bep: all 555 results remote, zero cached locally/remotely, zero other strategies/retries, attempt 1 and valid phase windows; per-phase BEP and reports are under `/var/tmp/gc-heavy-gate/runs/ga-di05thcx.c3/evidence/remote`.

| Phase | Fresh remote results | Result |
|---|---:|---|
| unit | 427 | PASS |
| acceptance | 25 | PASS |
| integration-packages | 87 | PASS |
| integration-full | 15 | PASS |
| integration-latency | 1 | PASS |

diff_tests_executed: `scripts/TestFanOutWorkerReceivesExportedGitConfigGlobal` PASS; `scripts/TestWindowsBuildHasNoUnixOnlyGaps` PASS, including all 12 package subtests. The ownership tool derives exactly these two; neither skips or fails. Evidence: `remote/by-name.txt` and `owned.explain.txt`.
heavy_mode: none (classifier exit 0).
waiver_ref: none (gascity has no waiver path).
ci_lane_run: n/a (no CI-config diff).
fallback_reason: none.
rbe_state: own-code eligibility; kill switch absent, rc present, certificate expires Jan 9 2027; tree/main worker-env pins match `sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72`.
admission: remote, floor 25 GiB, free 44.88 GiB, cap 2; waited 0.001 seconds. Remote slot returned before native floor.
farm_test_seconds: 12167.403
owned_topup: none required.
floor_topup: complete, all 16 steps exit 0, including every environment-absence selection, pinned beadstest, Darwin filesystem compile and runner self-tests. Logs: `/var/tmp/gc-heavy-gate/runs/ga-di05thcx.c3/evidence/remote/floor-logs`.
floor_topup.load: {"read_errors": 0, "run_max_load": 24.11, "run_mean_load": 20.19, "run_readings": 8, "run_start_load": 14.87, "threshold": 15, "wait_first_load": 21.77, "wait_max_load": 21.77, "wait_mean_load": 18.51, "wait_readings": 11, "wait_timed_out": 0, "waited_seconds": 300}
load_threshold: 15; load_waited_seconds: 300; load_wait_timed_out: 0; run_start_load: 14.87; run_max_load: 24.11; run_mean_load: 20.19; run_readings: 8.
latency_leg: measured, clear probe on attempt 1; both budget tests PASS; worker threshold 50, max load1 37.29, six readings, none over threshold. Main integration excluded those two tests, as required.
test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-di05thcx.c3/evidence/remote/logs`; native floor logs retained separately above. `gate-test-evidence.py` verifies both diff-owned names. ICU74 check says OK (`/var/tmp/gc-gate-ga-di05thcx-q4ifrg6h/icu74.txt`).
skip_inventory: `/var/tmp/gc-heavy-gate/runs/ga-di05thcx.c3/evidence/remote/skip-inventory.json` retains 604 farm skip events (514 other, 90 environment absence); floor retries every environment-absence parent/package. These are configuration, platform/capability, fixture-refusal and environment skips; none belongs to either changed test.
skip_proof_cmd_scope: focused (pinned-base attribution only; the full-suite evidence above is unchanged). Exact filters, phase tags and targets: `skip-proof-3/plan.json` and retained phase commands/logs.
skip_justification: touched-package skip sites are UNCHANGED with line_in_hunk=no, and each original phase/target skip multiset reproduces at the pinned base. Every shared/helper hunk is preserved in `owned.explain.txt`; helpers are moved unchanged or files gain platform constraints that still select Linux/macOS. Remaining skipped packages have no changed test/helper input; the only changed non-test Go files are platform constraints on three main programs, whose Linux contents are unchanged. Per-site proofs and exact comparisons: `/var/tmp/gc-gate-ga-di05thcx-q4ifrg6h/skip-proof-3/sites.txt`, `plan.json`, `base-*.log`, `head-*.log`, `compare-*.txt`.

```
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a05, head rbe-a10)
COMPARE-SUMMARY head_skips=68 judged=68 pre-existing=68 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=13 judged=13 pre-existing=13 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=189 judged=189 pre-existing=189 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=39 judged=39 pre-existing=39 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

## Required CI accounting

ci_required_closure: `ci_required_triggers.py <merge> aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 ccfd99f0583e45f2a6956d5d80224ee785978da1 fork`, exit 0; merged ci.yml blob `fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612`; 6 LEAF jobs. Full tool rows: `/var/tmp/gc-heavy-gate/runs/ga-di05thcx.ci-required/closure.txt`.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact script with EVENT_NAME=pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH empty, GITHUB_OUTPUT captured; exit 0, runner-policy.log/out. |
| changes | LOCAL-PASS | Closure tool exit 0; packs, credential_provider and shared all no match. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: credential_provider filter false. |
| pack-gate | NOT-TRIGGERED | Tool row: packs filter false. |
| windows-lane | LOCAL-PASS | Its own four run steps, including Windows build/test compile, Windows nogo build/test compile and whole-module Darwin build/test compile; exit 0. Commands: `/var/tmp/gc-gate-ga-di05thcx-q4ifrg6h/windows-lane.sh`; log: `/var/tmp/gc-heavy-gate/runs/ga-di05thcx.ci-required/windows-lane-result.txt`. This is compile proof, not native Windows test execution. Fresh view, detached, load-gated and wrapped. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Runs on runner_windows (Windows); its own allowlist closure was computed under GOOS=windows and has no changed file. `/var/tmp/gc-heavy-gate/runs/ga-di05thcx.ci-required/native-windows-reach.json`. |

windows_reach: windows-lane-test: none, derived from its own three allowlist roots (not the credential-provider-only helper).
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.
windows_lane_load: FRESH_TREE_RECORD from=/var/tmp/gc-gate-ga-di05thcx-q4ifrg6h/merge head=33f78553af0d tree=255ef405b7bd dir=/var/tmp/gc-fresh-tree.L0lY3a modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-merge,bazel-out; LOAD_GATE_SUMMARY threshold=15 waited_seconds=960 wait_timed_out=0 run_start_load=14.86 run_max_load=32.35 run_mean_load=22.08 run_readings=4 wait_first_load=21.90 wait_max_load=25.17 wait_mean_load=19.56 wait_readings=33 read_errors=0

This PASS authorizes PR-open. Merge only when CI / required is green on the PR head and the deferred native Windows job succeeds (or a job skips solely because its own path filter is false). No host-gap deferral, no waiver, and no merger action by the deployer.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-di05thcx.c3/evidence
