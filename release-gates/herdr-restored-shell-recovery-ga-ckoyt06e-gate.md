**Verdict:** **PASS**

# Herdr restored-shell recovery release gate

Deploy bead: ga-ckoyt06e; build: ga-bfxv8q21; reviewed PASS: ga-4hwn39d9.
Completed: 2026-12-15T03:06:31.301047+00:00
Reviewed source: `e18412e91da83b7afcafbe7c167d6b8ebdcdd0bf`. Provenance branch `builder/ga-bfxv8q21` is not a push target.
deploy_mode: remote; isolated branch: deploy/ga-ckoyt06e-gate; push_remote: fork (quad341/gascity); base_branch: main.
merge_state: clean (origin/main@51b250aaeb472db9105e392f4d07d668fde43cea)
gate_base_kind: current-tip
gate_base: 51b250aaeb472db9105e392f4d07d668fde43cea
gate_head: e18412e91da83b7afcafbe7c167d6b8ebdcdd0bf
gated_merge_head: 77da9d2ce720f921bccf7e33474a3a93bda98716
gated_merge_tree: e4bd101b8d6bda851b4646b8b76bfe5d02fe026f
merge_validation: clean canonical merge built/vetted successfully by criterion-6; merge authority validates the actual merge-time tree. No deployer rebase or conflict resolution.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS. Review ga-4hwn39d9 names the exact resolved source SHA; verdict pass; no reviewer-added tests or carryover. |
| 2 | Acceptance | PASS. AC1-6 mapped below; 13 owned tests and 14 existing F6 guards pass by name. Live Tier L is explicitly descoped to its own pre-existing work. |
| 3 | Tests and required lanes | PASS. Fresh full suite: 167069 PASS, 0 FAIL, 630 SKIP; all five uncached remote phases, native floor, skip proof and six-leaf CI accounting complete below. |
| 4 | High-severity findings | PASS. Zero unresolved HIGH review findings; accepted residuals and live-trial scope remain explicit. |
| 5 | Clean branch | PASS. Reviewed source has no implementation edits; this release record is the sole deployer change. Publication verifies a clean committed head. |
| 6 | Merge state and build | PASS. Clean merge on the pinned base above; detached build and nogo exit 0. |
| 7 | Single theme | PASS. Herdr shell-root recovery and same-restart server-child reaping: 14 source files, +873/-95. Source ancestry check accepts only this deploy and ga-bfxv8q21; no unrelated commits or forbidden internal prompt paths. |

## Acceptance evidence

- AC1: Shell bindings compare root PID plus process start identity. A restored or reused root reports stopped without observational clear/reap/close/kill; normal Start replaces it. Classify, ProcessAlive, provider and replacement tests pass.
- AC2: Live Raw/exec roots remain running. Missing, partial or unparseable stored pairs keep compatibility behavior. Unknown root identity refuses Start before placement changes. Both binds capture fresh pairs; failed final capture removes both keys and returns to compatibility mode.
- AC3: No reconciler, timer or reset timestamp change. Eleven existing lifecycle guards below pass; no live recovery-time measurement is claimed.
- AC4: A goroutine waits for each server child gc starts; readiness and daemon lifetime remain unchanged. Child-reaping test and three endpoint/refusal guards pass.
- AC5/D7: 13 owned names in both original and canonical frames, no Windows-tagged owned row, 17 Windows-only files unchanged. Default and integration Windows vet of reached herdr inputs both exit 0 (compile/vet only). Complexity clause (ii): pinned base and merge each exit 2 with 294 identical offender rows; complexity-diff exit 0, no threshold changes; baseline untouched. Historical builder/reviewer mutation results are not claimed as deployer runs.
- AC6: Live trial ga-1bh2qynd behind readiness ga-5elpiz28 remains separate. No live lab action or main-runtime cutover is authorized. Fresh mayor go/deadline, custodian handover and H5 are required for that trial. ga-chydi5kl is actual-main landing only; after verified merge the landing owner must notify gascity/pm with build/review/deploy IDs, PR, actual main SHA, shipped work record and guard evidence. PM owns its close.
- Accepted residuals: older bindings need a restart to record an identity pair; other existing transport/registry flattening is ga-3pkqth5j and agent-mode ownership is ga-cjb1oc4q. No broader error-handling guarantee is claimed.

## Fresh criterion 3

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_cmd: gate-criterion3.sh, detached canonical five-phase remote command retained below; bazel test //..., acceptance, integration-packages, full integration minus latency, then latency under a clear probe.
test_counts: PASS=167069 FAIL=0 SKIP=630 (top-level result lines across 605 logs; repeated jobs count separately)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-ckoyt06e.c3/evidence/remote/logs
waiver_ref: none; failure_attribution: none; ci_lane_run: n/a (no CI-config change); platform_lane_log: n/a (no Windows-tagged owned tests).
heavy_mode: none; coverage_check: n/a; delta_gate: shadow/full (not-gate-pr); split_strict: not-required, no touched path in the official 17-glob plan.
policy_lane: make lint with remote nogo, then make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary, exit 0.
format_lane: run-pinned-lint.sh -- make fmt-check, exit 0.
drift_lane: make bazel-sync and exact CI git diff --exit-code, exit 0.
Each fast lane used its own fresh tree with gate-base.sh, before runtime setup and suite launch. Rootless Podman and ICU74 preflight passed. The wrapper reported PASS-THROUGH for temporary paths; fresh-tree isolation supplied separate immutable source views, and this record makes no environment-scrubbing claim.
known_red_precheck: check-routed-test-rows green; proceed nothing-known-red (ga-1ptv4jey stale on this tree).
load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 10.56; run_max_load: 14.40; run_mean_load: 11.09; run_readings: 41.
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.56 run_max_load=14.40 run_mean_load=11.09 run_readings=41 wait_first_load=10.56 wait_max_load=10.56 wait_mean_load=10.56 wait_readings=1 read_errors=0
floor_topup: 14 steps exit 0; complete=true; load={"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":7.87,"run_max_load":13.26,"run_mean_load":11.77,"run_readings":7,"wait_first_load":7.87,"wait_max_load":7.87,"wait_mean_load":7.87,"wait_readings":1,"read_errors":0}; remote_slot released before floor.
latency_leg: measured, attempt 1, probe clear; TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget PASS, max_load1=49.87 against threshold 50; no main-suite latency result substituted.
owned_topup: []
admission: {"class":"remote","floor_gib":25.0,"free_gib":53.072547912597656,"waited_seconds":0.001,"cap":2}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null; farm_test_seconds: 12163.478
test_exec_bep: {"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
All remote results have remote strategy, neither cache flag, attempt 1 and in-window start/terminal evidence. No cache-credited test result was used.

diff_tests_executed:

```text
  TestBindPlacementRewritesRootIdentityPair PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClassifyBinding PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClassifyRoot PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestProcessAliveIgnoresRestoredShell PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestProviderLiveRawRootStaysRunning PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestProviderMissingIdentityKeepsLegacyVerdict PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestProviderRestoredShellIsNotRunning PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestProviderRootIdentityUnknown PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestResolveBindingAbsentWithoutBinding PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestResolveBindingNameHitWinsAndRuns PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestStartBindsRootIdentity PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestStartReplacesRestoredShellPane PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestStartServerReapsItsChildOnExit PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
```

Existing F6 lifecycle/refusal guards (supporting controls, not additional diff-owned tests):

```text
  TestDeadRuntimeAccrualMatchesLegacy PASS (integration-packages-509ef0a6cd81866833cc.log, unit-abd97d2cb9b450225d57.log)
  TestDeadRuntimeAccrualRestartsAStrandedSeatInPlace PASS (integration-packages-cb110414c557c0928e82.log, unit-2f2647bcbea0849ea83d.log)
  TestStartRecyclesTheRowsOwnDeadRuntime PASS (integration-packages-cb110414c557c0928e82.log, unit-d9e667428f972d067bd3.log)
  TestReconcileSessionBeads_ResetStallEvictionRetriesAfterKillFailure PASS (integration-packages-074fc6c34a1fb2577127.log, unit-88978a3e14c9f0ace1ab.log)
  TestResetStallEvictionDecidesOnItsRow PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-1ab526405ace21879f85.log)
  TestResetPendingCommittedAtInfo PASS (integration-packages-12697e2ea0d32c278115.log, unit-3c81fb4cd7a9082c6489.log)
  TestAwakeSetPassiveResetDesiresNoResetPendingWake PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-4d20b3d28497f844aa39.log)
  TestReconcileSessionBeads_RecycledSeatWithoutResetCommitStaysAsleep PASS (integration-packages-568812e4d525bdd1f974.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestRecordResetStallIgnoresHandoffStampAfterFreshWakeDrain PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-493754ea2d5b4d8858c8.log)
  TestRecordResetStallMeasuresFreshRestartStamp PASS (integration-packages-568812e4d525bdd1f974.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestWakeFairnessResetPendingRanksByResetCommit PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-2ef13e1b6898c5544764.log)
  TestStartServerStopsAtARefusedEndpoint PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestStartServerStopsWhenItsEndpointIsRefusedWhileWaiting PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestStartServerRefusesRelativeSocketPath PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
```

## Skip justification

skip_inventory: 614 classified inventory entries (511 other, 103 environment-absence), retained with full reasons. Its inventory units differ from the 630 top-level result-line tally. Environment-absence packages received the native floor. Optional live herdr/SSH/T3/container/systemd, other-OS, explicit opt-in fixtures, unit/process guards, re-exec helpers and pre-existing fixture limitations remain skips.
All 322 unique printed source sites are UNCHANGED: 307 direct plus 15 common helper sites. File --explain and --site output is retained. Shared-helper reach was computed from each actual test binary under default, integration, acceptance_a, acceptance_bd_contract, gascity_native_beads and productmetrics_testhook tag sets. Affected packages: cmd/gc, internal/runtime, internal/runtime/herdr.
SHARED-HUNKS answered: pane_identity_default_other_test.go (identity seam init); pane_identity_test.go (stubProcessIdentity); panebinding_provider_test.go (imports/seedShellRoot/sidecarFiles); panebinding_test.go (imports/opsForRec plumbing); serverreap_other_test.go (awaitServerFact). All under internal/runtime/herdr. No HELPER-HUNKS. All affected skip variants were freshly compared against the same pinned gate base, using actual head phase flags and native-floor command/environment. Nothing is excused solely because its printed source line is unchanged.

| Base comparison | Official result |
|---|---|
| unit-edf7a42149d6 | COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| unit-fa431076be05 | COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| unit-60999cfab1ad | COMPARE-SUMMARY head_skips=7 judged=7 pre-existing=7 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| unit-57737fffa073 | COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| integration-packages-60999cfab1ad | COMPARE-SUMMARY head_skips=7 judged=7 pre-existing=7 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| integration-packages-57737fffa073 | COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a09, head rbe-a13)
| native-0 | COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| native-6 | COMPARE-SUMMARY head_skips=7 judged=7 pre-existing=7 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |

Six remote groups have uncached, in-window, attempt-1 BEP evidence; two native groups have exact command/env and exit 0. Base/head raw logs and XML are retained. These targeted comparisons justify skips only; the full-scope suite above supplies criterion 3.

## Required CI closure

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ZW2WDk8t 51b250aaeb472db9105e392f4d07d668fde43cea e18412e91da83b7afcafbe7c167d6b8ebdcdd0bf fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs need a status; aggregators carry no status.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/ci-required/runner-policy-result.json; exit 0 |
| changes | LOCAL-PASS | /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/ci-required/closure-final.txt; exit 0 |
| credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/ci-required/windows-lane-output.txt; exit 0 |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runs-on resolves to blacksmith-4vcpu-windows-2025; changed herdr production inputs reached; all Windows default/integration vet checks pass; compilation is not native execution |

windows-lane ran the four literal CI commands: Windows whole-tree build; compile every Windows test with -run ^$ -exec /bin/true; Windows nogo analyzer build/test compilation; macOS whole-tree build/test compilation. These are compile checks, not native test execution. Commands and outputs are retained.
windows_reach.credential-provider-windows: none (official reach command exit 0).
windows_reach.windows-lane-test: internal/runtime/REQUIREMENTS.md, internal/runtime/herdr/BUILD.bazel, internal/runtime/herdr/client.go, internal/runtime/herdr/pane_identity.go, internal/runtime/herdr/pane_identity_other.go, internal/runtime/herdr/pane_identity_windows.go, internal/runtime/herdr/panebinding.go, internal/runtime/herdr/provider.go
The native job closure includes both Windows allowlists and the workflow's explicit herdr launch-shell test; Windows default/integration vet results: [{"command":["go","vet","./internal/runtime"],"exit_code":0},{"command":["go","vet","-tags=integration","./internal/runtime"],"exit_code":0},{"command":["go","vet","./internal/runtime/herdr"],"exit_code":0},{"command":["go","vet","-tags=integration","./internal/runtime/herdr"],"exit_code":0}]
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
The gate PASS permits PR-open. Merge requires CI / required green at the current PR head and the deferred native Windows job success (or only its own false path filter). Mayor/MPR owns this CI watch and any failed-job report/re-gate.

## Retained evidence

Canonical raw packet: 1196 original log/XML files plus 605 reader logs (1801 manifest entries), re-hashed successfully after session recovery. Fresh base packet: 353 retained files. No raw evidence was deleted.
Mayor host coordination gcg-32603137 delayed new jobs until mc-03c2znm returned open/unassigned with a terminal protection stop. Live return was verified, and resume mail gcg-32616449 was recipient/subject/body peek-verified. Canonical C3 was not relaunched.
Full canonical launch command retained: 1 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/c3-command.txt; SHA256 e0c6cfe633b15f358afee0e687b75dcb820894192a9d9156aa87841f893f0281.
Full canonical execution retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-ckoyt06e.c3/evidence/execution.json; SHA256 b92985beeb9ab2612bb83b6761bdbbc4ec3adddc2b0ac0f47ef72745d8a66777.
Full canonical BEP/log manifest retained: 8993 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/retained-artifacts-manifest.json; SHA256 5ce29dcb976c941053b5388e7120c14f752800e3095dff38164eda6d046e7b2c.
Full merge build retained: 166 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/c6-output.txt; SHA256 62e0f5f1f7c201ceb07019ac48045513252ba43677d9266e1cf8e741fdee00c9.
Full format lane retained: 14 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/fast-format-output.txt; SHA256 1639dac76cbff644637a2edaca66f3b1652b245beb3d6719842b9128d0f466a6.
Full policy lane retained: 118 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/fast-policy-output.txt; SHA256 a15d65ac46461a5ad9991518ebaa7247200447e7fcac800f26abf87b1437e117.
Full drift lane retained: 60 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/fast-drift-output.txt; SHA256 ed8e7f7f50f03c2c80a75ef0069276dd2255afb0818c0706c2a8935ae751600d.
Full complexity proof retained: 15 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/complexity-zero-growth-proof.json; SHA256 5e247588c9c454834f94f59c18ee3483ad6a4c848b82869fbecd31d9ab86488b.
Full acceptance mapping retained: 97 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/acceptance-evidence.json; SHA256 3378afca12dcfa691181c9c966b5074b5e1a31ecc4b426ba78af2fd583d2f72d.
Full owned-test explanation retained: 81 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/diff-owned-explain.txt; SHA256 89a76ae433f4d00b9895f72b89da30e75ca1750f0dc9eef5e6ac8316eb696af4.
Full skip inventory retained: 4914 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/skip-inventory-combined.json; SHA256 3d31d0bc47f2aa6ad1494fbaee33f005fc0d5da8159f84c639d62372abfd0fa2.
Full direct source sites retained: 307 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/skip-sites-proof.txt; SHA256 c5f0442a05d7c0edf1b1e113dc00357f1678232cab2adecce75c9802a64b97d3.
Full common helper sites retained: 15 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/skip-common-sites-proof.txt; SHA256 bf8b5cdaf59cdf1a025703ea1af140dbf065b61760fc1ce4a30995f35a139bde.
Full shared helper reach retained: 1859 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/shared-helper-reach.json; SHA256 d979b77db2f407d33f63dff12185ea223b1505fe96e9487ce3f221201f14cc9b.
Full fresh base comparisons retained: 247 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/skip-base/proof.json; SHA256 25d1a15749c5bbb42851b271a2596a9c941dd95243e69a8b3aa12243885ccec6.
Full fresh base artifact hashes retained: 1414 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/skip-base/retained-manifest.json; SHA256 934e3e6fa10d60601c701e37c79515461cd6c42d95612fdcb8134cee4af2241c.
Full CI accounting retained: 55 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/ci-required/accounting.json; SHA256 3f3ee10e2ec34aa66ccdbdcc3e966dc4f934305572d6b7e012ca08af9b149e42.
Full runner policy retained: 14 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/ci-required/runner-policy-output.txt; SHA256 1390d0ecbac5c7cf602f050d8259684548ea1cd766634ad98d1ffaa053cb5dab.
Full compile and Windows vet retained: 547 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/ci-required/windows-lane-output.txt; SHA256 5251f14e380191e1efe0544895a4a7f641365b3af6c17089aa35a8ecc3a2739c.
Full Windows reach proof retained: 87 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/ci-required/windows-native-reach.json; SHA256 252a4f3591615f0b953ede2076332d78a4934a09cc7b6b7f691b01e386ef568e.
Full source ancestry retained: 3 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-ckoyt06e-y9d03y10/ancestry-final.txt; SHA256 db692b2bba28b9add861cd66ea913663f7e4d0eb2c9139b0390deda3f6507c4a.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-ckoyt06e.c3/evidence
