# Mail image: remove vulnerable orjson

**Verdict:** **PASS**

Bead: ga-17bsyww3; build: ga-714h75kx; review: ga-3q7zzjpl.

Recorded: 2026-12-28T18:50:24.207327+00:00.

Reviewed source: `f93759f994a291968af17281bce73ac6e9ca3dcd`. Isolated branch: `deploy/ga-17bsyww3-gate`.

Gate base: `15e9e30dab12b87c32fd7865e6644d471401476e`; merge commit: `9e18488b8c46513778eff01361af6253586377c5`; tree: `701da193d6c3a62c8fa21a576b3b1e711082d718`.

merge_state: clean (origin/main@15e9e30dab12b87c32fd7865e6644d471401476e)
gate_base_kind: current-tip
merge_validation: GitHub main merge queue tests the merged result; MPR owns merge authority.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Live review ga-3q7zzjpl records PASS for the exact source above. |
| 2 | Acceptance criteria met | PASS | Only orjson leaves the lock (136→135 packages; no other pin changes). The override and regression assertion are present. The owned test executed PASS. PR Container Scan passes; live mail conformance has 40 PASS, 0 FAIL, 0 SKIP. Required scan-result prose is included verbatim in the PR. |
| 3 | Full-scope tests and required CI | PASS (attributed) | Complete canonical five-phase remote gate plus 14 native-floor commands. Raw exit 80/one unrelated named failure is preserved and attributed below. Sole diff-owned test PASS. All triggered ci-required leaves passed in the mayor-ordered exact-SHA draft. |
| 4 | No unresolved HIGH review findings | PASS | The reviewed diff has no blocker or major finding; unrelated npm findings are explicitly tracked separately. |
| 5 | Final branch clean | PASS | Source worktree was clean; this gate record is the only added path in the publication commit. |
| 6 | Merge state and build/vet | PASS | Clean merge on the pinned base. C6 build+nogo completed rc0 over 1543 targets; retained build receipt cited below. |
| 7 | Single feature theme | PASS | Three files and two reviewed commits implement one mail-image dependency removal and its regression guard; no independent theme or internal prompt/config path. |

## Acceptance evidence

Container Scan: [image policy](https://github.com/gastownhall/gascity/actions/runs/52359969706/job/161949299303) and [Dockerfile policy](https://github.com/gastownhall/gascity/actions/runs/52359969706/job/161949299317) both SUCCESS; image filelock-exit regression also succeeded.

[Mail conformance](https://github.com/gastownhall/gascity/actions/runs/52359969795/job/161949323375): 40 executed PASS, 0 FAIL, 0 SKIP; actual test step SUCCESS. Full job log: `/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.ci-required/proof/source-ci/mcp-mail-conformance.log`.

[CI / required](https://github.com/gastownhall/gascity/actions/runs/52359969844/job/161950949333):SUCCESS at the exact reviewed SHA.

Security Scan result, already included in the PR: pinned osv-scanner v2.7.0 plus security_scan_gate.py shows no orjson row on this source. Nine npm rows (es-toolkit, domutils) remain until the separate ga-7xuqwu0o change lands. No waiver or allowlist change.

## Criterion3 and kept test evidence


test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
waiver_ref: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)

Canonical launch (actual argv, rc 80; attributed under 3a):

```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence --key 701da193d6c3a62c8fa21a576b3b1e711082d718 -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 ISOLATED_TEST_MIN_FREE_GB=40 ISOLATED_TEST_BEAD=ga-17bsyww3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-17bsyww3.N1gZuqfd --base 15e9e30dab12b87c32fd7865e6644d471401476e --bead-json /var/tmp/gc-gate-ga-17bsyww3-20261228.XxpXsUmo/c3-bead-snapshot.stdout --owned /var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence
```

test_bd: GASCITY_TEST_BD version=v1.5.0-rc.2 bin=/home/jaword/.local/bd-versions/v1.5.0-rc.2/bd reports='bd version 1.5.0-rc.2 (441f485f2: HEAD@441f485f2fb9)' ref_check=match:441f485f2 origin=preexisting pin_source=/var/tmp/gc-merge-validate.ga-17bsyww3.N1gZuqfd/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'
fallback_reason: None

Host-load fields below describe the native floor; the main farm phases use remote admission without a local load wait.

```text
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 25.16
run_max_load: 31.63
run_mean_load: 30.44
run_readings: 12
```

Actual phase commands and flags:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```


GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/logs logs=608 logs_with_results=534
test_counts: PASS=174098 FAIL=1 SKIP=629
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+62 more)
failed: TestGcBdFixtureStopsCancelledOrderWriters (integration-full-35aa679f85944e59e6b9.log)
diff_tests_executed:
  TestMCPMailImagePinsPatchedPythonDependencies PASS (unit-b0c13e82fd961ff4f637.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name


test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/logs`
farm_test_seconds: 13565.907
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 239.2543487548828, "waited_seconds": 0.001}
owned_topup: none (owned test passed in the unit phase)
latency_leg: measured, both budgets PASS under clear farm probe; no deferred latency leg.


skip_justification: Non-owned fast-tier/platform exclusions, intentional fake-provider sentinel skips, unsupported store variants and unavailable optional integrations are retained in the inventory. Every environment-absence package was replayed by the native floor; remaining non-owned top-up skips are inventoried. None supplies owned-test coverage. The changed regression executed PASS and actual mail conformance executed 40 PASS without skips. This diff changes no production Go/runtime/fixture input.


Full skip inventory retained: 4916 lines; /var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/proof/skip-inventory.json; SHA256 a5f5da4303747d50e53cef1894039b69c4ba53e3c08c22c1962acfb7b8eb2600.


Full native floor details retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/proof/floor-topup.json; SHA256 556e28955cd79c9b494d3cffcf17b05d57776c4497bb3effd55031bf575dbc79.


Native floor commands (all exit 0):

```text
go test -tags integration -count=1 -v -run '^(TestCollectInputConvoyRootsAgreesWithTheFrozenReference|TestConvoyAutocloseAgreesWithTheFrozenReference|TestIsStaleCmdGCTestConfigPathKeepsLiveTempDirConfigSeenOnlyInItsOwnMountNamespace|TestIsStaleCmdGCTestConfigPathKeepsOwnerRootWhoseSentinelIsHeldInAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathKeepsSentinellessOwnerRootFromAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathReapsOwnerRootWhoseSentinelIsFree|TestIsStaleCmdGCTestConfigPathReapsSentinellessOwnerRootInThisPIDNamespaceOnlyWhenOwnerIsDead|TestIsStaleCmdGCTestConfigPathReapsTempDirConfigGoneInItsOwnMountNamespace|TestMoleculeAutocloseAgreesWithTheFrozenReference|TestReplay|TestSessionEventPumpLiveHerdr|TestSimCoverageGate|TestSweepStaleTmuxServers_KeepsServerWhoseRootExistsInItsOwnMountNamespace|TestSweepStaleTmuxServers_ReapsServerWhoseRootIsGoneInItsOwnMountNamespace)$' ./cmd/gc ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-0.log
go test -tags integration -count=1 -v -run '^(TestAttachedRigScopeShellToken|TestJsonlExportPushRetryDelayIsLocaleIndependent)$' ./examples/gastown ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-1.log
go test -tags integration -count=1 -v -run '^(TestMetadataEmptyStringClearContract|TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors|TestProbeVersionsAgainstHostBinaries)$' ./internal/beads ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-2.log
go test -tags integration -count=1 -v -run '^(TestPinnedBeadsModuleDirResolvesThisBuildsOwnCache)$' ./internal/beads/beadstest ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-3.log
go test -tags integration -count=1 -v -run '^(TestBrProviderConformance)$' ./internal/beads/exec ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-4.log
go test -tags integration -count=1 -v -run '^(TestCustomTypesCheck_ServerBackedStoreIgnoresAmbientEndpoint|TestCustomTypesCheck_TableDrift|TestCustomTypesCheck_TableDriftUsesTestOwnedDoltContext)$' ./internal/doctor ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-5.log
go test -tags integration -count=1 -v -run '^(TestActivityLive|TestHerdrConformance|TestProviderLive|TestProviderLiveClaudeKindPath|TestProviderLiveOccupantSwapKeepsLiveness|TestSessionEventsLive|TestShellIsolationLiveHerdr)$' ./internal/runtime/herdr ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-6.log
go test -tags integration -count=1 -v -run '^(TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors)$' ./internal/runtime/runtimetest ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-7.log
go test -tags integration -count=1 -v -run '^(TestGetKeyBinding_CapturesUserBinding|TestGetKeyBinding_SkipsGasTownBindings|TestIsGTBinding_DetectsGasTownBindings|TestSetBindings_PreserveFallbackOnRepeatedCalls)$' ./internal/runtime/tmux ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-8.log
go test -tags integration -count=1 -v -run '^(TestBdLatestSchemaVersionIsolatesHOMEFromSharedServerConfig|TestBdLatestSchemaVersionLeavesNothingInItsTempRoot|TestRealBdProvisionLeavesTheHostHomeAlone)$' ./test/acceptance/helpers ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-9.log
go test -tags integration -count=1 -v -run '^(TestStartDrift_SystemdManaged_RestartsToNewBuildID)$' ./test/integration ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-10.log
make test-fsys-darwin-compile ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-11.log
bash scripts/test-push-gate-lock.sh ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-12.log
bash scripts/test-local-concurrency.sh ; exit=0 ; log=/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs/floor-13.log
```


## Failure attribution (criterion3a)


failure_attribution: TestGcBdFixtureStopsCancelledOrderWriters -> ga-2urmcvbk | clause 3: a mechanism.

The named integration-full failure was an outcome-writer teardown socket barrier timeout. It remains in the raw counts and canonical execution.json (exit80, criterion3_valid=false, criterion3_valid_if_attributed=true). All other phases, measured latency and native floor completed. No failed test was retried.

Clause 1: test site 61 and helper site 258 are UNCHANGED, no shared hunks; the sole owned test is the mail-lock assertion. Clause 2: no open matching condition or closed tracker was found; new tracker ga-2urmcvbk and its sighting were read back. The gm-sf3238 timing exception applies because proof(a) landed and clauses 1/4 are clear; this is not a claim of historical sightings. Clause 3:a: the computed 69-package integration test-binary import closure reaches neither changed non-test input. Clause 4: no package/path overlap. No census/policy/build change, new test file, target or added test load.

Reach proof: `/var/tmp/gc-gate-ga-17bsyww3-20261228.XxpXsUmo/failure-reach-proof.json`. Failure log: `/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/proof/teardown-barrier-failure.log`. Attribution approval and exact execution digest: `/var/tmp/gc-gate-ga-17bsyww3-20261228.XxpXsUmo/c3-attribution-approved.json`. No waiver.

## Fast lane and build


C6: bazel build/nogo over 1543 targets, rc0; `/var/tmp/gc-gate-ga-17bsyww3-20261228.XxpXsUmo/c6-output.txt`.

policy_lane: make lint check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks — rc0.
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync && git diff --exit-code — rc0.
format_lane: //:go_format_test — one executed target PASS.

Each ran in a distinct fresh view at the pinned merge/base; no lane modified the suite's merge scratch.

```text
fast-format-resumed: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1803 wait_timed_out=1 run_start_load=40.40 run_max_load=38.91 run_mean_load=36.80 run_readings=3 wait_first_load=54.06 wait_max_load=56.60 wait_mean_load=48.89 wait_readings=61 read_errors=0
fast-policy-resumed: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=31.28 run_max_load=37.46 run_mean_load=36.67 run_readings=2 wait_first_load=36.92 wait_max_load=58.13 wait_mean_load=39.59 wait_readings=61 read_errors=0
fast-drift-resumed: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=25.10 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=36.16 wait_max_load=36.28 wait_mean_load=25.71 wait_readings=61 read_errors=0
floor_topup.load: {"read_errors": 0, "run_max_load": 31.63, "run_mean_load": 30.44, "run_readings": 12, "run_start_load": 25.16, "threshold": 15, "wait_first_load": 24.97, "wait_max_load": 31.13, "wait_mean_load": 27.64, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 600}
prepass: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=26.42 run_max_load=32.27 run_mean_load=28.73 run_readings=11
```

Normal pre-PASS push kept all hooks, with 320 unit targets PASS (319 cached, 1 executed); exact remote source SHA verified.

## Required CI accounting (criterion3e)


ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-17bsyww3.N1gZuqfd 15e9e30dab12b87c32fd7865e6644d471401476e f93759f994a291968af17281bce73ac6e9ca3dcd origin; exit 0; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

```text
diff 15e9e30dab12b87c32fd7865e6644d471401476e...f93759f994a291968af17281bce73ac6e9ca3dcd: 3 changed files
  filter packs                no match
  filter credential_provider  no match
  filter shared               no match
suite_mode: filtered  (shared filter did not match)

ci-required needs 7 jobs; transitive closure 7 jobs
job key                                  kind       runs-on                    trigger
runner-policy                            LEAF       linux                      EVERY-PR
changes                                  LEAF       linux                      EVERY-PR
check                                    AGGREGATOR linux                      EVERY-PR
  credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
  pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
  windows-lane                           LEAF       linux                      EVERY-PR
  windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR

6 LEAF jobs need a status; the rest are rolled up through their needs.

```


ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/52359969844/job/161949089319 |
| changes | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/52359969844/job/161949299683 |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/52359969844/job/161949299664 |
| windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/52359969844/job/161949299687 |


windows_reach: credential-provider-windows: none (maintained helper exit 0); windows-lane-test: actual native CI-PASS at reviewed SHA; no deferred Windows job; maintained-helper receipt: `/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.ci-required/windows-reach.json`.
deferred_to_pr_ci: none
not_covered: none

The aggregate and Check jobs roll up their needs and take no leaf status. These CI-PASS accounts are permitted by the specific exact-SHA draft order gcg-53875713. The gate clearance will bind only the final published head; merge still requires green CI on that head.


## Canonical execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":80,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote","gate_base":"15e9e30dab12b87c32fd7865e6644d471401476e","gate_head":"f93759f994a291968af17281bce73ac6e9ca3dcd","admission":{"class":"remote","floor_gib":25.0,"free_gib":239.2543487548828,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"15e9e30dab12b87c32fd7865e6644d471401476e","head":"f93759f994a291968af17281bce73ac6e9ca3dcd","merge":"9e18488b8c46513778eff01361af6253586377c5","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"b8cf4ef71898f7983e89835f2b683ef71a192e5a7f2a01ab917b3fd664625d23"},"test_exec_bep":{"unit":{"results":454,"remote_executed":454,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13565.907,"criterion3_valid":false,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":78.144,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=62.37 load5=69.54 load15=35.28 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=45.97 load5=65.33 load15=34.63 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=7 max_load1=45.97 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 34.42 60.22 34.05 13/1915 42189"],"window":{"readings":7,"max_load1":"45.97","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44793}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":25.16,"run_max_load":31.63,"run_mean_load":30.44,"run_readings":12,"wait_first_load":24.97,"wait_max_load":31.13,"wait_mean_load":27.64,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":510,"environment-absence":103},"top_level_counts_by_reason_class":{"other":253,"environment-absence":56},"tests":{"elided_array":{"items":613,"bytes":223771}}},"remote_exit_code":80,"pending_test_attribution":[{"test":"TestGcBdFixtureStopsCancelledOrderWriters","job":"//test/integration:integration_test","phase":"integration-full","log":"integration-full-35aa679f85944e59e6b9.log"}],"criterion3_valid_if_attributed":true,"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":174098,"FAIL":1,"SKIP":629},"diff_tests_executed":"diff_tests_executed:\n  TestMCPMailImagePinsPatchedPythonDependencies PASS (unit-b0c13e82fd961ff4f637.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```


Full canonical execution.json retained: 6247 lines; /var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/evidence/execution.json; SHA256 99526c80b31fd2ee5d44979e2cc36665c04b0fbbe7249c5aee80127f69bcd72a.


Full independent kept-log read retained: 8 lines; /var/tmp/gc-heavy-gate/runs/ga-17bsyww3.c3-evidence/proof/by-name-independent.txt; SHA256 14d0f8bddc2ac484bf4ea08c0d5b196e75a2526ceced87d407262c9c2a34f4b2.


Full CI job accounting retained: 51 lines; /var/tmp/gc-heavy-gate/runs/ga-17bsyww3.ci-required/accounting.json; SHA256 19c9b8023ff5bcbd08e5b9eced49d746169d391e365e7c1d7a888da7f2ec993a.
