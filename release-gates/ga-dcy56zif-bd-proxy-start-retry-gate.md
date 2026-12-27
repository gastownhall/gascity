# Gastown bd proxy-start retry release gate

**Verdict:** **PASS**

Bead: `ga-dcy56zif`; build `ga-2k5pmfmd`; independent review `ga-0slvj7r6`.
Evaluated: 2026-12-27T05:02:42.558259+00:00.
Reviewed deploy source: `c1dfdc5e7f5c4c8b479339efae0437519e2577f9` (resolved commit, never a branch tip).
Validation merge: `6673a8b2e8c3157a7b7a6009bd2f9680452c2c03`; pinned gate base: `fc004cb58260d06552bd83e291f1080fc59d16b5`.
deploy_mode: remote; PR base: main; provenance only: builder/ga-2k5pmfmd.
merge_state: clean (origin/main@fc004cb58260d06552bd83e291f1080fc59d16b5)
gate_base_kind: current-tip
merge_validation: canonical clean merge built and tested; current-head CI and merge-time validation remain required under the merge authority's policy.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS. Closed review ga-0slvj7r6 explicitly approves the resolved source; no carryover or reviewer-added tests. |
| 2 | Acceptance | PASS. Literal safe-child-kill and hard-timeout-safe-child-kill messages trigger init/reset/init; second failure is returned; unrelated errors and a failed reset return immediately. Reset implementation unchanged. Parent and all eight subtests PASS; real-bd proxied, direct, mixed maintenance topology tests PASS. |
| 3 | Tests and CI accounting | PASS for PR opening. Fresh full-scope canonical C3: 170111 PASS, 0 FAIL, 626 SKIP, top-level results summed over 610 retained job logs. All owned tests PASS; required-job accounting below is complete, with native Windows execution deferred to PR CI. |
| 4 | No open HIGH findings | PASS. Zero unresolved HIGH findings in the independent review. The fourth hard-timeout wording is nonblocking follow-up ga-c9udoq6p. |
| 5 | Final branch clean | PASS. Isolated source checkout is clean before adding this report (publication-source-checkout.json). Unrelated local report parked intact outside it. Publication adds only this gate record; the guarded push requires a record-only commit. |
| 6 | Merge/build | PASS. C6 ran first: bazel build --config=remote-exec --noremote_local_fallback //... on the clean validation merge; terminal rc=0. No self-rebase or source rewrite. |
| 7 | Single theme | PASS. Three reviewed commits cite ga-2k5pmfmd and change only examples/gastown/maintenance_bd_integration_test.go (+59/-8): the fixture's bounded proxy-start retry. |

test_cmd: detached gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-dcy56zif.9Gj8uw --base fc004cb58260d06552bd83e291f1080fc59d16b5 --bead-json /var/tmp/gc-heavy-gate/runs/ga-dcy56zif.c3-fresh-20261226-0G1VYZte/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-dcy56zif.c3-fresh-20261226-0G1VYZte/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-dcy56zif.c3-fresh-20261226-0G1VYZte/evidence; GC_GATE_REMOTE_ENABLED=1. Exact NUL-separated argv retained at /var/tmp/gc-heavy-gate/runs/ga-dcy56zif.c3-fresh-20261226-0G1VYZte/cmd.argv.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-dcy56zif.c3-fresh-20261226-0G1VYZte/evidence/remote/logs
diff_tests_executed: TestRetryOnBdProxyStartTimeoutRetriesOnlyKnownSignature PASS, all eight subtests PASS, zero owned SKIP/FAIL/MISSING.
waiver_ref: none
failure_attribution: none (zero test failures)
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
heavy_mode: none; no heavy package is owned or reached.
delta_gate: shadow; decision=full, reason=not-gate-pr; no narrowing applied.
split_strict: not-required; no storage-path input touched; recorder ok=true.

test_exec_bep: unit 454/454; acceptance 26/26; integration-packages 98/98; integration-full 17/17; integration-latency 1/1. All 596 result actions remote, fresh, attempt 1, phase-window valid; zero cached or fallback results.
All phases used --config=remote-exec --config=ci --nocache_test_results --noremote_local_fallback and verbose retained logs. Full commands and BEP predicates are in execution.json.
rbe_state: ready; certificate expires Jan 9 2027; worker env hashes match; fallback_reason: none.
admission: remote cap=2, floor=25 GiB; 82.386 GiB free; remote slot returned before native floor.
farm_test_seconds: 13554.051
owned_topup: none required.
floor_topup: complete, 14/14 steps rc=0, including environment-absence top-ups, beadstest, Darwin compile and runner self-tests. Full commands and logs in execution.json; floor load {"threshold":15,"waited_seconds":601,"wait_timed_out":1,"run_start_load":117.87,"run_max_load":137.84,"run_mean_load":123.45,"run_readings":18,"wait_first_load":97.88,"wait_max_load":122.01,"wait_mean_load":110.07,"wait_readings":21,"read_errors":0}.
latency_leg: PASS, first attempt under clear farm probe; both latency tests PASS, seven readings, maximum load1=14.07 <50.

skip_justification: 684 remote/native SKIP events including subtests resolve to 318 unchanged sites, no unresolved site or unfinished native log. The Unix external-test-only diff cannot be imported into any other test binary. Same-package shared constant affects only proxied bd init; the tmux alternate-screen, zsh shell-token and locale-dependent awk skips do not use it. Identical pinned-base/merge focused commands and per-canonical-job comparisons prove all three same-package skipped names pre-existing, with no new or reason-changed skip. Native environment-absence top-ups completed; remaining unrelated skips and exact printed reasons stay in the inventories. No owned test skipped. The original pooled comparison's rc1 was a multiplicity diagnostic; corrected per-job comparisons use unchanged raw logs, not a test retry.

format_lane: pinned golangci-lint 2.14.0 format diff check PASS.
policy_lane: make lint; make check-hooks PASS; supplemental make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary PASS. Full //... test phase includes generated/policy/dashboard targets.
drift_lane: CI environment BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync, then git diff --exit-code PASS, in an independent fresh view.
complexity_zero_growth: PASS (ii): pinned base and canonical merge both red, no merge row worse; pinned COMPLEXITY_BASE_REF make complexity-diff reports no growth or surviving deleted function. Original receipts and comparison retained; no baseline edited.
isolation: canonical scratch, isolated-test-run.sh (reported PASS-THROUGH for scratch path), fresh-tree-run.sh outermost for lanes that write; pinned base exported through gate-base.sh. Pinned bd v1.4.0 / Dolt v2.6.0 used. No claim of a stripped environment where wrapper reported ambient pass-through.

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-dcy56zif.9Gj8uw fc004cb58260d06552bd83e291f1080fc59d16b5 c1dfdc5e7f5c4c8b479339efae0437519e2577f9 fork; origin/fork outputs identical. Merged workflow blob: 3e3d862bca69271ddf02df0848da25899b5a3293. Tool: 6 LEAF jobs need a status; check is an aggregator, not a leaf.
ci_required_accounting:

- changes | LOCAL-PASS | ci_required_triggers.py derived the merged path-filter result: packs MATCH; credential_provider/shared no match; retained ci-closure-origin.stdout.
- credential-provider-windows | NOT-TRIGGERED | tool row: NON-LINUX; NOT-TRIGGERED; if: needs.changes.outputs.credential_provider == 'true'.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to Windows; job allowlists and explicit herdr check reviewed; windows-native-reach-verified.json proves windows_reach=none.
- runner-policy | LOCAL-PASS | exact job run steps in /var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/ci-runner-policy.sh; rc=0; /var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/ci-runner-policy-output.stdout and /var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/ci-runner-policy-run/units/.
- windows-lane | LOCAL-PASS | exact job run steps in /var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/ci-cross-exact.sh; rc=0; /var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/ci-windows-lane-output.stdout and /var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/ci-windows-lane-run/units/.
- pack-gate | LOCAL-PASS | exact job run steps in /var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/ci-pack-exact.sh; rc=0; /var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/ci-pack-gate-output.stdout and /var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/ci-pack-gate-run/units/.

windows_reach: none for both native Windows jobs. windows_reach.sh on the pinned base/source returned rc0 and empty stdout for credential-provider-windows (resume-audit-20261227-0004.json). windows-native-reach-verified.json separately covers the Windows allowlists, selector and explicit herdr command. No native Windows PASS claimed.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

Gate PASS authorizes PR opening only. Merge requires CI / required green on the current PR head and every deferred job successful (or its own path filter false). Merge authority is MPR via mayor.

Load evidence (bounded local waits may time out and proceed; not test verdicts):

```text
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=115.32 run_max_load=160.19 run_mean_load=142.54 run_readings=24 wait_first_load=73.21 wait_max_load=116.19 wait_mean_load=99.58 wait_readings=61 read_errors=0
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1800 wait_timed_out=1 run_start_load=65.11 run_max_load=121.94 run_mean_load=103.73 run_readings=70 wait_first_load=80.79 wait_max_load=88.23 wait_mean_load=63.49 wait_readings=61 read_errors=0
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1803 wait_timed_out=1 run_start_load=94.03 run_max_load=98.49 run_mean_load=96.72 run_readings=2 wait_first_load=93.56 wait_max_load=95.43 wait_mean_load=79.78 wait_readings=61 read_errors=0
complexity: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1805 wait_timed_out=1 run_start_load=82.21 run_max_load=78.97 run_mean_load=78.97 run_readings=1 wait_first_load=96.19 wait_max_load=124.63 wait_mean_load=104.62 wait_readings=61 read_errors=0
suite: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=77.60 run_max_load=138.22 run_mean_load=99.31 run_readings=83 wait_first_load=77.60 wait_max_load=77.60 wait_mean_load=77.60 wait_readings=1 read_errors=0
ci-runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=93.59 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=104.88 wait_max_load=135.20 wait_mean_load=115.92 wait_readings=61 read_errors=0
ci-windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=125.28 run_max_load=125.47 run_mean_load=109.74 run_readings=17 wait_first_load=93.47 wait_max_load=129.15 wait_mean_load=107.68 wait_readings=61 read_errors=0
ci-pack-gate: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=69.76 run_max_load=68.06 run_mean_load=63.03 run_readings=13 wait_first_load=94.43 wait_max_load=94.43 wait_mean_load=60.00 wait_readings=61 read_errors=0
```

Full canonical execution retained: 6212 lines; `/var/tmp/gc-heavy-gate/runs/ga-dcy56zif.c3-fresh-20261226-0G1VYZte/evidence/execution.json`; SHA256 `050d8e54862fd2372e3cc8aad6e59589bff04b11c2bd68727f8797272e21eb37`.
Full by-name account retained: 7 lines; `/var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/resume-0346-by-name.stdout`; SHA256 `88fdefcc5a554a8b1a1004e2ac3b1a447855efdc6ec002a1cb6ffb19bf469d33`.
Full all skip-site audit retained: 13633 lines; `/var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/independent-all-skip-site-audit.json`; SHA256 `c40a487b04a2fcba20eb6c4675daa7d8e584d096e50da3750664357865e6bed7`.
Full skip comparisons retained: 26 lines; `/var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/skip-base-comparison-result.json`; SHA256 `88cad9101343f3e3eaea52ebe28ba0b87e74a035701d4fa294a0c8b1b0f0c08a`.
Full CI job results retained: 32 lines; `/var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/ci-local-results.json`; SHA256 `4f0e4da10e6d0506312cba91e331b3bd4ca812181764efdb97268acf64eb748b`.
Full native Windows reach retained: 36 lines; `/var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/windows-native-reach-verified.json`; SHA256 `4b72e8c66193f33e3cb1f2b23b0e440a99a903d48f97766cfe2d404b4a2eff61`.
Full complexity proof retained: 10 lines; `/var/tmp/gc-gate-ga-dcy56zif-20261226.0G1VYZte/complexity-result.json`; SHA256 `2197756cf4cfa4f1bad43a6389c69df0c835a03e464aa857b7b89c41bd246478`.

Limitations: normal real-bd success does not establish recovery during a genuine stalled-child safe-kill failure. The fourth hard-timeout/successful-kill wording remains follow-up ga-c9udoq6p. Neither is claimed by this gate.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-dcy56zif.c3-fresh-20261226-0G1VYZte/evidence
