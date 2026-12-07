# Wrapped Codex interrupt boundary release gate

**Verdict:** **PASS**

- Bead: ga-8tjtex12; build: ga-muiw3v; review: ga-92gyca7x.
- Evaluated: 2026-12-01T05:35:03.520924+00:00.
- DEPLOY_MODE: remote; PUSH_REMOTE: fork; base branch: main.
- Reviewed source: `ce9c595994ac8a0ece0966b79b23dd27b5f458b4` (all three feature commits cite ga-muiw3v).
- gate_base_sha: `fbb26df7bfe85b4fd6b5deec5a07b5c4f3d3cae5`; gate_head: `ce9c595994ac8a0ece0966b79b23dd27b5f458b4`.
- merge_head: `ede6f8f6f53fd2710bf229e5b60c3eeb52cbcfbf`; merge_tree: `39ecc4d84373a2a00b0f931b87114113005aac8d`.
- merge_state: clean (origin/main@fbb26df7bfe85b4fd6b5deec5a07b5c4f3d3cae5).
- gate_base_kind: current-tip. No rebase or conflict resolution was performed.
- merge_validation: this clean merge result was independently built and tested; MPR owns merging and must verify current-head CI and any later merge result.
- Evidence root: `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8tjtex12-hWv3rKlp`; test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-8tjtex12.c3/evidence/remote/logs` (573 retained logs, including the local top-ups).
- Canonical manifest: docs/PROJECT_MANIFEST.md is absent; supplied release criteria and TESTING.md govern this gate.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS. Closed review ga-92gyca7x names the exact resolved source above; its spec/security findings contain no blocking findings. |
| 2 | Acceptance criteria | PASS. Independently confirmed the reviewed scope narrowing: composer resend and rollout discovery fixes already exist on the base. This diff normalizes wrapped Codex provider names before the interrupt-boundary wait. The added test checks timeout while a turn runs and success after its abort. All 24 checks mapped to the original exit contract passed by name in this gate's complete unit/integration-package logs. |
| 3 | Tests pass | PASS with one attributed pre-existing failure, under criterion 3a, without a waiver. Complete five-phase suite, native floor and isolated latency leg finished; 160453 PASS / 1 FAIL / 618 SKIP top-level result lines. The sole failure and all SKIPs are accounted below; no test was retried into a PASS. |
| 4 | No open HIGH findings | PASS. Reviewer reports no blocker/major/minor security finding and no unresolved HIGH; remaining observations are informational. |
| 5 | Clean final branch | PASS. Source and validation trees were clean; the only publication addition is this gate record. Publication requires a clean status after its commit. |
| 6 | Merge state/build | PASS. Clean pinned-base merge; isolated `bazel build --config=remote-exec --noremote_local_fallback --keep_going //...` returned 0, including build/vet/nogo. Full log: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8tjtex12-hWv3rKlp/c6-output.txt. |
| 7 | Single theme | PASS. One tmux interrupt-boundary behavior, its regression test and existing test-manifest entry: three files, +39/-3. |

## Test evidence

- test_cmd: `gate-criterion3.sh --repo /var/tmp/gc-merge-validate.p9uQxr --base fbb26df7bfe85b4fd6b5deec5a07b5c4f3d3cae5 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8tjtex12-hWv3rKlp/bead-before-c3.json --owned /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8tjtex12-hWv3rKlp/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-8tjtex12.c3/evidence` via gate-detached-run.sh. It ran the documented unit/check, acceptance, integration-package, full integration and isolated latency phases; all farm phases enforce fresh results and no local fallback.
- test_cmd_scope: full-suite; heavy_mode: none; delta_gate: shadow, full (not-gate-pr).
- test_exec_mode: remote-exec; fallback_reason: none; test_exec_bep: unit: 428/428 remote, cached=0, retry=0, window=valid; acceptance: 25/25 remote, cached=0, retry=0, window=valid; integration-packages: 87/87 remote, cached=0, retry=0, window=valid; integration-full: 16/16 remote, cached=0, retry=0, window=valid; integration-latency: 1/1 remote, cached=0, retry=0, window=valid.
- rbe_state: pins equal on the merge tree and origin/main; kill switch absent; certificate valid to 2027-01-09. farm_test_seconds: 14504.547.
- admission: remote floor 25 GiB, cap 2, 78.80 GiB available, waited 0 seconds; remote slot released before the local floor.
- diff_tests_executed: TestCodexInterruptBoundaryWaitsForAWrappedCodexSeat PASS in unit-ef2749222a71266756ae.log and integration-packages-15c091b746137e5c2921.log. owned_topup: none. platform_lane_log: n/a (no Windows-only owned test).
- floor_topup: complete, 16/16 steps exit 0; native environment-absence top-ups, beadstest, Darwin compile and runner self-tests. load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 14.4; run_max_load: 16.29; run_mean_load: 15.47; run_readings: 7. These describe the local floor; remote test admission has no host-load wait.
- latency_leg: complete, first attempt, probe clear after 30 seconds; maximum measured load1 49.71 below threshold 50; both TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget PASS. Neither ran in the full-integration leg.
- skip_inventory: 676 events including subtests; 319 source sites. 128 environment-absence events received the floor's prescribed package-level top-ups; remaining non-owned SKIPs are inventoried. Every skip site is unchanged and outside a diff hunk; no shared/helper hunk exists, so no base comparison is required. Reasons are existing OS/tool/fixture prerequisites, opt-in measurements, subprocess helpers and tracked placeholders; they do not cover the changed wait or its added test.
- failure_attribution: TestGoTestObservableConcurrentRunsKeepDistinctLogs -> ga-37v8laxt; clause 3(b) CROSS-PR. This is this deploy's first hit. Exact merged-tree failure site scripts/go_test_observable_test.go:945 is UNCHANGED, no shared hunks; test, wrapper and BUILD blobs are identical to base. Tracker predates this run. Our PR #9492's retained independent gate reproduces the identical prune ENOENT and shares no changed file with this diff. Its original log hash was verified; latest green PR CI is not the failing evidence being cited. Clause-4 guard: same_package=yes, proof=b, added_test_load=no (no census/policy increase, new target or new scripts test file). The tracker sighting was appended and independently read back. Full proof is retained below.
- Runner raw exit: 80, criterion3_valid=false, criterion3_valid_if_attributed=true. The sole pending test attribution above is resolved by the deployer; the raw machine record is preserved unchanged. waiver_ref: none.
- policy_lane: PASS, `make lint` with remote nogo and the release-ignore, routed-row, split-topology, residency, go.mod-replace and core-boundary shell guards. format_lane: PASS. drift_lane: PASS, `make bazel-sync` then `git diff --exit-code`. Each lane ran in its own fresh view through gate-base.sh and isolated-test-run.sh BEFORE the suite; receipts: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8tjtex12-hWv3rKlp/evaluation/units/gate.w1.stdout.log and fast-*.stderr.
- ci_lane_run: n/a (no workflow/job/matrix/timeout/required-check change).

## CI-required accounting

- ci_required_closure: `python3 $GC_CITY_ROOT/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.p9uQxr fbb26df7bfe85b4fd6b5deec5a07b5c4f3d3cae5 ce9c595994ac8a0ece0966b79b23dd27b5f458b4 fork`, exit 0; workflow blob `75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1`; 6 LEAF jobs need a status. Full output: /var/tmp/gc-heavy-gate/runs/ga-8tjtex12.ci-required/closure.txt.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-8tjtex12.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-8tjtex12.ci-required/runner-policy.log. Its output resolves Linux compile runners and native Windows to blacksmith-4vcpu-windows-2025. |
| changes | LOCAL-PASS | Closure tool exit 0; /var/tmp/gc-heavy-gate/runs/ga-8tjtex12.ci-required/closure.txt. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: NON-LINUX; NOT-TRIGGERED; if: needs.changes.outputs.credential_provider == 'true'. |
| pack-gate | NOT-TRIGGERED | Tool row: linux; NOT-TRIGGERED; if: needs.changes.outputs.packs == 'true'. |
| windows-lane | LOCAL-PASS | Exact merged-workflow commands in /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8tjtex12-hWv3rKlp/windows-lane.sh, including Windows builds/test compilation/nogo and whole-tree Darwin build/test compilation; fresh-tree/load-gate/isolated/detached run exit 0; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8tjtex12-hWv3rKlp/ci-windows-output.txt. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows runner required; its own allowlist's GOOS=windows test-binary closure was computed successfully (10 module directories), with no changed input in reach; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8tjtex12-hWv3rKlp/native-windows-reach.json. |

- windows_reach: windows-lane-test own allowlist closure: none; credential-provider-windows is NOT-TRIGGERED.
- deferred_to_pr_ci: windows-lane-test (non-linux-runner).
- not_covered: none.
- Gate PASS permits PR-open; merge still requires CI / required and the deferred native Windows job green at the exact current head. MPR owns the merge.

## Retained evidence

Full raw execution record retained: 6118 lines; /var/tmp/gc-heavy-gate/runs/ga-8tjtex12.c3/evidence/execution.json; SHA256 430df0efe422ef4d58488a6a245d800e0f3c78f77bd681e2f14757b51384d5fd.
Full test-name results retained: 8 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8tjtex12-hWv3rKlp/final-test-evidence.txt; SHA256 1f74d7ced9551bb2636498954e812575927ad16f533089ca3b6e81554b862aa8.
Full attribution proof retained: 51 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8tjtex12-hWv3rKlp/observable-failure-attribution.json; SHA256 41805508771dc30c16e6de168531ead5f25c2eb3272db705fbe13d86042bda11.
Full SKIP sites and reasons retained: 7438 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8tjtex12-hWv3rKlp/skip-rows.json; SHA256 d3e2b0a340073d1ea3e9e2a8c0983bc658a391ffd24820cdb6d726883713069d.
