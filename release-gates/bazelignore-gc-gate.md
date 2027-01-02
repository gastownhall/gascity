# Release gate: ignore runtime checkouts in Bazel

**Verdict:** **PASS**

Deploy bead: ga-1qxg8qll. Review: ga-cqhbs25i. Build: ga-8a4cwvm6.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Review ga-cqhbs25i ends verdict: pass and names the resolved reviewed commit below; no carryover or reviewer-added commit. |
| 2 | Acceptance criteria | PASS | The only .bazelignore edit adds .gc. The new regression asserts that entry and passes by name. Root and scripts BUILD edits declare its runfiles/source. Resolved RED and GREEN commits differ only by the .gc entry. No cleanup or other ignore-list change. |
| 3 | Tests, policy and CI job accounting | PASS | Full-suite collector valid; five fresh remote phases, 16/16 native-floor steps, by-name regression and exact windows-lane cross-compilation job PASS. Native Windows execution is deferred to PR CI below. |
| 4 | No open HIGH findings | PASS | Live review records no spec/style/security blocker; no unresolved HIGH finding. |
| 5 | Final branch clean | PASS | Assigned checkout and merge scratch clean before record creation; the gate record is the sole publication change. Final status checked after the record-only commit. |
| 6 | Merge state and build | PASS | Clean merge on the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... exited 0 (1543 targets). Build/nogo may use cache. |
| 7 | Single feature theme | PASS | Four source files implement one Bazel runtime-directory exclusion and its regression/runfile wiring. |

```text
deploy_mode: remote
base_ref: origin/main
reviewed_commit: c993ce8d05c6adc2784c27b7fc4b7f417f5b0759
gate_base: 0c1116df35b7751ec051bb41cbc9d1f23deb9304
gate_head: c993ce8d05c6adc2784c27b7fc4b7f417f5b0759
merge_head: 9be5d7720515a260219b077908e742eab23835bb
merge_state: clean (origin/main@0c1116df35b7751ec051bb41cbc9d1f23deb9304)
gate_base_kind: current-tip
merge_validation: gastownhall/gascity merge authority and PR CI validate the eventual merge result; no deployer rebase
preflight: reviewed commit has no associated PR
scope: .bazelignore; BUILD.bazel; scripts/BUILD.bazel; scripts/bazel_ignore_test.go
ancestry_scope: PASS (live guard accepted ga-1qxg8qll, ga-cqhbs25i and ga-8a4cwvm6; no stack, cascade or ID-free claim)
ci_lane_run: n/a (no workflow, matrix, timeout or required-check edit)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
waiver_ref: none
failure_attribution: none (0 FAIL)
heavy_mode: none
split_strict: not-required (none of 17 storage path globs changed; collector ok=true)
test_cmd: gate-criterion3.sh (detached canonical five-phase run; full command retained in the run cmd.argv and execution.json)
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_exec_bep: evidence/remote/{unit,acceptance,integration-packages,integration-full,integration-latency}.bep.json; 594/594 results remote, 0 cache, 0 retries, all windows valid
fallback_reason: none
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1qxg8qll.c3-evidence/evidence/remote/logs
test_counts: 171988 PASS, 0 FAIL, 627 SKIP (top-level results over 610 logs; repeated jobs counted separately)
diff_tests_executed: scripts/TestBazelignoreListsDirectoriesGCCreatesInWorktrees PASS (unit-b0c13e82fd961ff4f637.log)
farm_test_seconds: 13004.277
owned_topup: none required
load_threshold: 15
load_waited_seconds: 601 (native floor)
load_wait_timed_out: 1 (native floor)
run_start_load: 39.14 (native floor)
run_max_load: 55.40 (native floor)
run_mean_load: 49.47 (native floor)
run_readings: 17 (native floor)
floor_topup: complete, 16/16 steps exit 0; cmd/gc namespace proof/compile/run, environment-absence packages, beadstest, Darwin compile and runner self-tests
latency_leg: complete; clear probe; TestGcBdLatencyBudget PASS and TestGcSeatHookLatencyBudget PASS
skip_inventory: evidence/remote/skip-inventory.json and execution.json (individual names and reasons; native top-up skips retained)
skip_justification: no skipped diff-owned test. Remaining skips concern pre-existing provider/platform/fixture/manual opt-ins; all environment-absence packages received native top-ups. No production Go code changed; scripts test/runfile additions reach none of those packages.
admission: remote cap 2; floor 25 GiB; 101.835 GiB free; waited 0.001s; released before native floor
rbe_state: rc marker present; kill switch absent; cert expires Jan 9 2027; worker-env tree and main equal sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021
farm_receipts: SHA256 rechecked independently; 10/10 BEP and phase-evidence files match interrupted-floor-before-release/farm-receipt-sha256.json
isolation_mode: fresh-tree view per fast lane/job; canonical isolation wrapper reports gascity PASS-THROUGH; farm tests remote; native cmd/gc floor has verified private PID namespace and /tmp
```

The suite command was the canonical `gate-criterion3.sh --repo <merge scratch> --base <gate_base> --bead-json <this bead> --owned <computed list> --run-dir <run>/evidence`, launched detached with remote mode enabled. It runs `bazel test //...`, acceptance, integration-packages, integration-full excluding the latency names, then the separate latency phase. All phases use `--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --test_env=GO_TEST_WRAP_TESTV=1` and retained BEP. Every result used strategy remote, attempt 1, neither cache flag and a start within its phase window:

| Phase | Fresh remote results | Cached / other / retries | Window |
|---|---:|---|---|
| unit | 454 | 0 / 0 / 0 | PASS |
| acceptance | 26 | 0 / 0 / 0 | PASS |
| integration-packages | 96 | 0 / 0 / 0 | PASS |
| integration-full | 17 | 0 / 0 / 0 | PASS |
| integration-latency | 1 | 0 / 0 / 0 | PASS |

Fast lane ran sequentially before the suite, with `fresh-tree-run.sh` and `gate-base.sh run` in each view:

- format_lane: `bazel test --config=remote-exec --noremote_local_fallback //:go_format_test`, PASS, exit 0.
- policy_lane: `make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'`, PASS, exit 0.
- drift_lane: `make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec` then `git diff --exit-code`, PASS, exit 0.

Load records (threshold 15; bounded wait timeout proceeds for these ordinary lanes):

| Lane | waited seconds | timed out | run start / max / mean | readings |
|---|---:|---:|---|---:|
| format | 1801 | 1 | 69.88 / 79.20 / 77.42 | 2 |
| policy | 1801 | 1 | 43.16 / 50.53 / 49.45 | 2 |
| drift | 1802 | 1 | 59.91 / 64.47 / 64.47 | 1 |
| native floor | 601 | 1 | 39.14 / 55.40 / 49.47 | 17 |
| windows-lane | 1801 | 1 | 37.34 / 56.80 / 47.58 | 14 |

## Required CI job accounting

`ci_required_closure`: `python3 packs/actual/deployer/scripts/ci_required_triggers.py <merge scratch> <gate_base> <reviewed_commit> fork`; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; `6 LEAF jobs need a status`.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact job command: EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= python3 .github/workflows/scripts/runner_policy.py; exit 0; ci-required/runner-policy.log and runner-policy.out. |
| changes | LOCAL-PASS | Closure tool applies workflow path filters; closure-fork.txt, exit 0. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: credential_provider filter no match. |
| pack-gate | NOT-TRIGGERED | Tool row: packs filter no match. |
| windows-lane | LOCAL-PASS | Exact workflow Windows/Darwin build and test-compilation commands, including tools/nogo cwd; exit 0, GATE_RUN_EXIT rc=0 state=complete. Fresh view with CPUWeight=10, admission/load/isolation wrappers; proof/windows-lane/output.txt, RESULT and status.log retained. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Windows native job. Its own 97-directory import closure computed with GOOS=windows GOARCH=amd64 CGO_ENABLED=0, exit 0; changed_files_in_reach=[] in ci-required/windows-native-reach.json. No Windows-only diff-owned test. |

```text
windows_reach: none (windows-lane-test native closure, not the credentialprovider-only helper)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
```

Merge-ready requires `CI / required` green on the PR head and the deferred native Windows job successful (or skipped solely because its own path filter is false). This gate authorizes PR publication; merge belongs to mpr. Mayor mail gcg-53015553 still forbids MPR runs, gc deployment and supervisor restart until released; the merge-request is for queueing.

Retained evidence root: `/var/tmp/gc-gate-ga-1qxg8qll-20261228.hij428zr` (context.json, build-corrected, fast-lane outputs, verified-by-name.txt, ci-required/). Canonical C3 record/logs: `/var/tmp/gc-heavy-gate/runs/ga-1qxg8qll.c3-evidence/evidence/`. Final CI-job proof: `/var/tmp/gc-heavy-gate/runs/ga-1qxg8qll.ci-required/proof/windows-lane/`.

The operator-paused native floor resumed once under mayor mail gcg-53015553, preserving all five completed farm phases and receipts. All 16 canonical native-floor steps completed and the canonical collector returned criterion3_valid=true, exit_code=0. Final cross-compilation was separately authorized by mayor mail gcg-53164033. No completed suite was relaunched.

Final job LOAD_GATE_SUMMARY: `threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=37.34 run_max_load=56.80 run_mean_load=47.58 run_readings=14 wait_first_load=97.64 wait_max_load=97.64 wait_mean_load=50.21 wait_readings=62 read_errors=0 prewait_s=1801`. Local-heavy admission: 40 GiB floor, 82.359 GiB free, slot wait 0.01s; prewait 1801.082s. Both runner and notifier verified inactive/dead, MainPID=0 after completion.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-1qxg8qll.c3-evidence/evidence
