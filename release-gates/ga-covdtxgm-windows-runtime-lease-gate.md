# Windows runtime lease release gate

**Verdict:** **PASS**

Bead: ga-covdtxgm; build: ga-7ymq56qk; review: ga-b3m1afj8 (PASS).
Reviewed source: `2ae657d49f8a917f2da5a685a4a084a0a08b7874`.
gate_base: `6ef35bae4953b4247561154f6198bc00d23d54f3`; gate_head: `2ae657d49f8a917f2da5a685a4a084a0a08b7874`.
Canonical merged head: `f05e5e45c0e0a686d7b06de6e6f90c33d2286228`; tree: `5b4e911406a03acf486ed85ac9d2347bdd160607`.
merge_state: clean (origin/main@6ef35bae4953)
gate_base_kind: current-tip
merge_validation: Gas City merge queue tests the merge-group result; MPR checks the exact cleared head and PR CI before merge.
Evidence root: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds`; suite: `/var/tmp/gc-heavy-gate/runs/ga-covdtxgm.c3/evidence-2`.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-b3m1afj8 records PASS on the exact reviewed source; no carryover or reviewer-added commit. |
| 2 | Acceptance | PASS — boot identity uses decimal CurrentBoot with error fallback; nonblocking exclusive lock covers byte 2^40; holder note remains readable; shared filelock and process-scan guard untouched. Native nine-case proof below. Linux PASS-name sets are identical: 3320 = 3320, with the same three skips. Linux/macOS session source and test path/blob sets are identical at base and merge (238/237 files). Zero complexity growth, rule (ii), verified. |
| 3 | CI-equivalent tests | PASS — independent full-suite run, five fresh remote phases, required split-strict and 14 local floor steps, plus all six CI leaf jobs accounted below. No waiver. |
| 4 | Review findings | PASS — zero unresolved HIGH/major findings. Windows lock-range upgrade advisory is carried below and in the PR. |
| 5 | Final branch | PASS — deployer adds this gate record only; clean index/worktree checked after the gate commit and before push. |
| 6 | Build and merge state | PASS — clean canonical merge on the pinned base; full Bazel build/vet passed, 1531 targets, 124.723 s (`c6-output.txt`). |
| 7 | Single feature theme | PASS — four source files (+37/-4), all in internal/session: Windows runtime-lease recovery and holder reporting. |

## Suite evidence

fast_lane: PASS — separate fresh views for pinned formatter + //:go_format_test; four make guards + make lint (nogo); make bazel-sync + git diff --exit-code; complexity check at base and merge plus pinned complexity-diff.
policy_lane: PASS — check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary and nogo. policy_attribution: none.
drift_lane: PASS — make bazel-sync, then git diff --exit-code. complexity: base/merge raw checks both red, zero-growth rule (ii) passes; no baseline edit.
known_red_precheck: proceed, nothing known red. heavy_mode: none. ICU74: OK, recorded library hashes (`icu74.txt`). Podman /version probe passed; this tree has no testcontainers image pin.
test_cmd: gate-criterion3.sh full chain: make -k check (bazel test //...); acceptance; integration-packages; full integration excluding the separately measured latency tests; latency; computed split-strict; native floor/top-ups. All five farm phases use --nocache_test_results and --noremote_local_fallback.
test_cmd_scope: full-suite
test_counts: PASS=166733 FAIL=0 SKIP=627
Counts are top-level Go result lines per job across 605 retained logs; subtests are excluded. diff_tests_executed: none (no diff-owned tests; ownership tool exit 0). waiver_ref: none.
ci_lane_run: n/a (no CI-config change). platform_lane_log: n/a (no Windows-tagged diff-owned test).
test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-covdtxgm.c3/evidence-2/remote/logs`; read with gate-test-evidence-lane.py using the launch bead JSON, exit 0.
failure_attribution: none. test_exec_mode: remote-exec. fallback_reason: none. delta_gate: shadow/full, not-gate-pr; no narrowing applied.
farm_test_seconds: 14196.957

| Phase | BEP results / remote executed | Cached / retries | Window audit |
|---|---:|---:|---|
| unit | 451 / 451 | 0 / 0 | PASS |
| acceptance | 25 / 25 | 0 / 0 | PASS |
| integration-packages | 97 / 97 | 0 / 0 | PASS |
| integration-full | 17 / 17 | 0 / 0 | PASS |
| integration-latency | 1 / 1 | 0 / 0 | PASS |
test_exec_bep: five phase BEPs and audits retained under `/var/tmp/gc-heavy-gate/runs/ga-covdtxgm.c3/evidence-2/remote`.
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"class":"remote","floor_gib":25.0,"free_gib":45.63249588012695,"waited_seconds":0.001,"cap":2}
split_strict: required, PASS, 30 shards over two targets, workflow verdict exit 0. floor_topup: complete, 14/14 exit 0; remote slot released before local work. owned_topup: none (no owned test).
latency_leg: measured, clear probe, both listed tests PASS on attempt 1; 8 load readings, max 49.54, none at/above the configured 50 threshold.
load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 10.31; run_max_load: 13.11; run_mean_load: 12.57; run_readings: 7 (local floor).
skip_justification: no test-file hunks, SHARED-HUNKS or HELPER-HUNKS; all 319 skip sites are UNCHANGED, every reason is retained. The audit covers 883 skip occurrences including subtests and split-strict, with no unresolved site or missing reason. The changed Go inputs are excluded from Linux/macOS; build-input equality is independently recorded. Environment-absence packages were exercised by the computed local floor; remaining opt-in/platform/provider guards are unrelated. The session control reproduces its three skips with identical reasons (compare-skips exit 0).

## CI-required accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.3MEYz5 6ef35bae4953b4247561154f6198bc00d23d54f3 2ae657d49f8a917f2da5a685a4a084a0a08b7874 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs. Check is an aggregator and takes no separate status.

| Leaf job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/ci-runner-policy-output.txt |
| changes | LOCAL-PASS | python3 ci_required_triggers.py /var/tmp/gc-merge-validate.3MEYz5 6ef35bae4953b4247561154f6198bc00d23d54f3 2ae657d49f8a917f2da5a685a4a084a0a08b7874 fork; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/ci-required-triggers.txt |
| windows-lane | LOCAL-PASS | Exact four run steps from merged ci.yml: Windows module build/test-link; Windows nogo analyzer build/test-link; macOS module build/test-link; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/ci-windows-cross-output.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Windows 2025 runner; own closure and Windows vet default/integration both pass, exit 0; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/ci-native-windows-reach-output.txt |
windows_reach: internal/session/BUILD.bazel, internal/session/runtime_lease_boot_other.go, internal/session/runtime_lease_boot_windows.go, internal/session/runtime_lease_windows.go. Own native-job closure computed with GOOS=windows GOARCH=amd64 CGO_ENABLED=0, default/integration tags, both native lists and runtime/herdr. GOOS=windows go vet ./internal/session and -tags=integration both exit 0.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none. PASS authorizes PR opening; merge requires CI / required and the native Windows job green on the PR head.

## Native acceptance and upgrade

Historical native acceptance: own scratch PR #9710, run 46815292175, job 143235420934, head `459ae59631b9f0af1615b2aa3df2d59c8817ecf4`, artifact 15572878946, 139 s. All nine required lease cases PASS by name, none SKIP. Source/native seven lease files are blob-identical; canonical merge matches six raw blobs and differs in the seventh only by a TTL doc comment. Whole historical job was red on a separate queue-order test; it is neither a current CI-PASS nor a substitute for the full-suite result.
Native cases: TestRuntimeLeaseCrossProcess/crash_releases_on_one_host, TestKillFenceStaysWhenTheLeaseReleaseFails, TestRuntimeLeaseExcludesSharersAndKeepsTheEpoch, TestRuntimeLeaseAbandon, TestRuntimeLeaseTakesOverADeadSharer, TestRuntimeLeaseFailedAcquireKeepsTheProof, TestRuntimeLeaseRecordTakenAfterAClone, TestTakeRecordFailureKeepsTheProof, TestRuntimeLeaseAbandonedRecordHoldsButTheFlockIsFree.
Native log SHA256: `ad77c1f4660bf72373a0752176ddd613331c7b61ab099afa580ef86e2c994653`; zip SHA256: `50ddfbce8f7483b07395a528ddaeb2de90bf000245c1502b820648f80b36189f`.
Stop all Windows controllers before upgrading across this lease change. Old and new binaries lock different byte ranges and cannot safely overlap on one host.

## Retained artifacts

The first C3 launch refused the deployer’s symlinked evidence path before any test; all logs remain. The corrected complete run is evidence-2 alone. The earlier fast-lane disk-floor refusal also ran no check. Neither attempt contributes a result to this PASS.

execution-compact.json: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/execution-compact.json`; SHA256 `72103f678f47beca9031f91c4cb7e5395e18f0ff1fc41be0bf757b2995873722`.
ci-accounting.json: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/ci-accounting.json`; SHA256 `15de3094aa494e69b40748649eb003781e90f6fe53fdc27d34b01afd7cf623fd`.
baseline-parity.json: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/baseline-parity.json`; SHA256 `fc0403ec5ae132f7561d05c4696c1d198cce95d867025cc509cbb50db3641281`.
baseline-session-compare-skips.txt: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/baseline-session-compare-skips.txt`; SHA256 `a4095a86fd78f01383d4714f16a495dfd5080dc74f9f6374631732efbc90e8ca`.
platform-inputs.json: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/platform-inputs.json`; SHA256 `2b9de128fcbe4e216f7733e619b2841341889585f8b06b6d6afc21544257fb11`.
native-acceptance-resume-verified.json: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/native-acceptance-resume-verified.json`; SHA256 `7750599af1c8782663db2d852e32da0e93ca457c4450f477c5c01f416565873f`.
skip-audit.json: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/skip-audit.json`; SHA256 `46233cfc8bb352522b346701b8c7b2ff940229ad5a0494263cfd96f3c9519ada`.
skip-all-sites.txt: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/skip-all-sites.txt`; SHA256 `94849358434117e6cd1f19d5732ed0ecb8c00332ddfa9816535be554aebf8577`.
audit-skips-output.txt: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/audit-skips-output.txt`; SHA256 `7778b86d1157c88031ff33f556ec93e664e364ec3c3460e63497cec041957673`.
complexity-verified.json: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/complexity-verified.json`; SHA256 `e2f1f997c3ae407d983f799d2ce4b32bbbd5f366c58b800dea0ec0d952ff96f6`.
fast-complete-output.txt: `/home/jaword/projects/gc-management/.gc/artifacts/ga-covdtxgm-gate.yn0cf0ds/fast-complete-output.txt`; SHA256 `fdfb13b68ba2def1c76dbd2578c1a11c44c23b37b60760a0296f45102dfb22e2`.
execution.json: `/var/tmp/gc-heavy-gate/runs/ga-covdtxgm.c3/evidence-2/execution.json`; SHA256 `e7b4e26c5a82dd93a9c88afbfb9978f2c5bbea6b0da3a903e1ffce05f9b3a210`.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-covdtxgm.c3/evidence-2
