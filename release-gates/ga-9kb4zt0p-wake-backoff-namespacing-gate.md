# Wake-backoff namespacing release gate

**Verdict:** **PASS**

Gate PASS permits the same-PR publication below. Merge remains subject to the architectural hold and current-head CI.

- Bead: ga-9kb4zt0p; build ga-5s0j5uxy; PASS review ga-9mx60zbo.
- Reviewed namespacing commit: `f1a7eb06625c181880ecf5e7cb11f8b05782cdbd`.
- Mayor-authorized combined deploy source: `5dea4fb34cb41870d1937c2441f9802aa680ef14`, merging that reviewed commit into MPR continuation `e82f3f2afaa3db2d1e62064880c095ba22b80cd8`. Only the documented applyWakeBackoffMetadata comment conflict was resolved: preserve the grace-window sentence and use gc.* names. No rebase or history replacement.
- Target: existing gastownhall/gascity PR #9789, fork branch `deploy/ga-9v2n6v4r-gate`; gc.publish_onto_pr=9789 and gc.publish_onto_bead=ga-9v2n6v4r. No second PR and no action on #3982.
- deploy_mode: remote; base_branch: main; push_remote: fork.
- gate_base: d7383109ee50730684a200c09bdc29118c9bc128; gate_head: 5dea4fb34cb41870d1937c2441f9802aa680ef14; gate_base_kind: current-tip.
- merge_state: clean (origin/main@d7383109ee50730684a200c09bdc29118c9bc128); merge_validation: clean-merge scratch 77f09ac7982fbc0e7ed9c7b14baf3013392a6d32 built and tested; merge-time guarantee is docs/merge-time-guarantee.md.
- Evidence root: /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1; primary criterion-3 run: /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-9mx60zbo: style, security, spec clear, verdict pass at the reviewed commit. The mayor explicitly authorized combining it with the preserved MPR continuation; combined merge proof retained. |
| 2 | Acceptance met | PASS | Reader uses only beadmeta.BackoffUntilMetadataKey, BackoffCountMetadataKey and BackoffLastSetMetadataKey, declared as gc.backoff_until, gc.backoff_count and gc.backoff_last_set and registered in KnownMetadataKeys. No bare-key fallback or migration. Metadata declaration checks and every changed compute_awake/backoff test pass below. Same-PR body draft uses gc.* throughout; final body/head verification is required at publication. |
| 3 | Full-scope tests and required-CI account | PASS | Full remote suite, all 10 owned tests PASS, strict split lane PASS, measured latency PASS, native floor PASS; zero failures. All 6 CI LEAF jobs accounted below, including explicit native-Windows deferral. |
| 4 | No open HIGH review finding | PASS | 0 HIGH findings in ga-9mx60zbo; reviewer reports no style/security/spec defect. |
| 5 | Final branch clean | PASS | Tested source clean; generated-file drift clean. Publication adds only this gate record, with a clean-tree check after commit and before push. |
| 6 | Merge state recorded and build/vet valid | PASS | Clean merge onto the pinned current origin/main above. bazel build --config=remote-exec --noremote_local_fallback //... exit0, and policy/nogo exit0. |
| 7 | Single feature theme | PASS | Work-bead wake-backoff suppression and its three engine-owned metadata keys. Net source scope: cmd/gc plus internal/beadmeta/keys.go; historical release-gate record is bookkeeping. This supersedes the earlier gate description that said all source changes were under cmd/gc. |

## Fast lane and setup

C6 command: gate-step-run.py -- isolated-test-run.sh --bead ga-9kb4zt0p -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0; log /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/c6-output.txt.
Policy: make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix"; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary. Every exit0. Exact commands: /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/policy.sh.
Drift: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback"; git diff --exit-code; both exit0. Independent fresh views; gate-base.sh run pinned the base for both lanes. Log: /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/fastlane-final-output.txt.
Successful fast-lane load: threshold15, waited0s, run_start13.14, max16.57, mean16.12, readings3. An earlier wrapper setup stopped before executing a check because GC_CITY_ROOT was withheld by the detached service; corrected only temporary helper paths, with the original failure log retained. No source or test result was changed.
known_red_precheck: check-routed-test-rows green on the merge tree; tracker ga-1ptv4jey stale, no attribution used.
Runtime: isolated-test-run.sh reports gascity PASS-THROUGH (the configured repo list does not request cloning), pins bd v1.3.4 / 7ef2fd05e, disables interactive credentials and verifies its tripwire. Fresh-tree views discard existing ignored outputs. RBE definitions provisioned by rbe-local-rc.sh; certificate and worker-env equality are in rbe_state below.
heavy_mode: none. GC_GATE_DELTA=shadow; decision full, not-gate-pr; no suite narrowing.

## Criterion 3 evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
waiver_ref: none (gascity has no waiver path)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/logs
test_counts: {"PASS":163902,"FAIL":0,"SKIP":624}

Primary launcher (exit0):

```text
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-9kb4zt0p GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.aTN5pt --base d7383109ee50730684a200c09bdc29118c9bc128 --bead-json /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

The unit leg ran make -k check, which reaches bazel test //...; the remaining phases ran bazel test with the flags above and their full workflow targets: //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests (--config=acceptance); //test:integration_packages (--config=integration); //test/integration:integration_test (--config=integration, all17 shards, excluding only the two latency tests measured separately). The dedicated latency leg runs those two names with --test_sharding_strategy=disabled and the worker probe as --run_under. The documented make/Bazel chain covers //... (unit/policy/dashboard), acceptance, integration packages, full integration and the dedicated latency leg. BEP proves 434/25/87/17/1 fresh remote results respectively, zero cached tests, zero retries and valid phase windows. Split-strict additionally ran its 2 workflow targets across all30 shards, with workflow verdict exit0. Build cache hits are not test-result credit.

```text
diff_tests_executed:
  TestAssignedWork_WakeBackoffOneOfTwoBeadsStillWakes PASS (integration-packages-e5330b8c981927473156.log, unit-64014bc0bb3833bc198c.log)
  TestAssignedWork_WakeBackoffPastDoesNotSuppress PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-2ef13e1b6898c5544764.log)
  TestAssignedWork_WakeBackoffSuppressesDemand PASS (integration-packages-b72a67a2f9444af705e3.log, unit-4d20b3d28497f844aa39.log)
  TestBuildAwakeInputFromReconciler_BackoffInvalidatedByExternalUpdate PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-493754ea2d5b4d8858c8.log)
  TestBuildAwakeInputFromReconciler_BackoffMetadataSuppressesWake PASS (integration-packages-e5330b8c981927473156.log, unit-64014bc0bb3833bc198c.log)
  TestBuildAwakeInputFromReconciler_BackoffNotSelfInvalidatedWithinGraceWindow PASS (integration-packages-12697e2ea0d32c278115.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestBuildAwakeInputFromReconciler_BackoffWithoutLastSetWakesFailOpen PASS (integration-packages-9326181a736eb30b71ca.log, unit-3d6d3036a2f5902472b5.log)
  TestSessionHasAssignedWorkExcludesBackedOffBead PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-493754ea2d5b4d8858c8.log)
  TestSessionHasAssignedWorkMatchesConfiguredNamedSessionFallback PASS (integration-packages-830685c60d0c2dd88567.log, unit-2bde55fab377f50b4739.log)
  TestSessionHasAssignedWorkMatchesNamedIdentity PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-23e7d9fc763496dd8095.log)
GATE_TEST_EVIDENCE_RESULT ok: 10 diff-owned tests verified by name
--- PASS: TestNoUndeclaredMetadataKeys (0.66s)
--- PASS: TestKnownMetadataKeysWellFormed (0.00s)
```
Extra declaration-test source: /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/logs/unit-526163b3abc0bd7503a0.log. Independent kept-log read: gate-test-evidence-lane.py --bead-json /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/bead.json --logs /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/logs --owned /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/diff-owned.txt; exit0; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/by-name-reread.txt. No external lane claims.

Native floor (computed top-up, not a substitute for the suite): 14/14 commands exit0, remote admission slot released first. Load threshold15, waited600s, wait_timed_out1, run_start19.53, max22.34, mean21.17, readings10. The bounded native wait is the prescribed runner policy.
```text
go test -tags integration -count=1 -v -run '^(TestCollectInputConvoyRootsAgreesWithTheFrozenReference|TestConvoyAutocloseAgreesWithTheFrozenReference|TestIsStaleCmdGCTestConfigPathKeepsLiveTempDirConfigSeenOnlyInItsOwnMountNamespace|TestIsStaleCmdGCTestConfigPathKeepsOwnerRootWhoseSentinelIsHeldInAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathKeepsSentinellessOwnerRootFromAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathReapsOwnerRootWhoseSentinelIsFree|TestIsStaleCmdGCTestConfigPathReapsSentinellessOwnerRootInThisPIDNamespaceOnlyWhenOwnerIsDead|TestIsStaleCmdGCTestConfigPathReapsTempDirConfigGoneInItsOwnMountNamespace|TestMoleculeAutocloseAgreesWithTheFrozenReference|TestReplay|TestSessionEventPumpLiveHerdr|TestSimCoverageGate|TestSweepStaleTmuxServers_KeepsServerWhoseRootExistsInItsOwnMountNamespace|TestSweepStaleTmuxServers_ReapsServerWhoseRootIsGoneInItsOwnMountNamespace)$' ./cmd/gc => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-0.log
go test -tags integration -count=1 -v -run '^(TestAttachedRigScopeShellToken|TestJsonlExportPushRetryDelayIsLocaleIndependent)$' ./examples/gastown => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-1.log
go test -tags integration -count=1 -v -run '^(TestMetadataEmptyStringClearContract|TestProbeVersionsAgainstHostBinaries)$' ./internal/beads => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-2.log
go test -tags integration -count=1 -v -run '^(TestPinnedBeadsModuleDirResolvesThisBuildsOwnCache)$' ./internal/beads/beadstest => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-3.log
go test -tags integration -count=1 -v -run '^(TestBrProviderConformance)$' ./internal/beads/exec => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-4.log
go test -tags integration -count=1 -v -run '^(TestCustomTypesCheck_ServerBackedStoreIgnoresAmbientEndpoint|TestCustomTypesCheck_TableDrift|TestCustomTypesCheck_TableDriftUsesTestOwnedDoltContext)$' ./internal/doctor => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-5.log
go test -tags integration -count=1 -v -run '^(TestActivityLive|TestHerdrConformance|TestProviderLive|TestProviderLiveClaudeKindPath|TestProviderLiveOccupantSwapKeepsLiveness|TestSessionEventsLive)$' ./internal/runtime/herdr => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-6.log
go test -tags integration -count=1 -v -run '^(TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors)$' ./internal/runtime/runtimetest => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-7.log
go test -tags integration -count=1 -v -run '^(TestGetKeyBinding_CapturesUserBinding|TestGetKeyBinding_SkipsGasTownBindings|TestIsGTBinding_DetectsGasTownBindings|TestSetBindings_PreserveFallbackOnRepeatedCalls)$' ./internal/runtime/tmux => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-8.log
go test -tags integration -count=1 -v -run '^(TestBdLatestSchemaVersionIsolatesHOMEFromSharedServerConfig|TestBdLatestSchemaVersionLeavesNothingInItsTempRoot|TestRealBdProvisionLeavesTheHostHomeAlone)$' ./test/acceptance/helpers => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-9.log
go test -tags integration -count=1 -v -run '^(TestStartDrift_SystemdManaged_RestartsToNewBuildID)$' ./test/integration => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-10.log
make test-fsys-darwin-compile => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-11.log
bash scripts/test-push-gate-lock.sh => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-12.log
bash scripts/test-local-concurrency.sh => exit 0; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs/floor-13.log
```

skip_justification: 682 farm/native SKIP events across 319 unique sites; all NOT-OWNED, every site/function UNCHANGED, line_in_hunk=no; zero owned skips, zero unparsed sites, zero raw-reason corrections. Counts above are top-level result lines; the inventory also includes nested skip events.
Shared-test import closures were computed for all41 skipped packages under default, integration, acceptance_a, acceptance_bd_contract, gascity_native_beads and productmetrics_testhook. Only cmd/gc reaches the changed shared pool helper. Every reached skip has a fresh pinned-base comparison: 4 simulation,195 unit,74 integration and36 native-floor events. All compare-skips invocations exit0 and reproduce the same reason. Other binaries have unchanged guard/environment requirements and no changed shared test input in their import closure. No failure was attributed and no waiver was used.

COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a02, head rbe-a15)

Native pinned-base comparison load: threshold15, waited390s, wait_timed_out0, run_start14.80, max17.30, mean16.12, readings3; base command exit0. Native Windows vet load: waited210s, run_start14.86, exit0 for both commands. Windows/macOS job load: waited150s, run_start14.84, max22.15, exit0. Full LOAD_GATE_SUMMARY and LOAD_GATE_TELEMETRY are retained in the pointed output files.

## Required CI

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.aTN5pt d7383109ee50730684a200c09bdc29118c9bc128 5dea4fb34cb41870d1937c2441f9802aa680ef14 fork; exit0; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting:
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit0; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/ci-required/runner-policy.log
changes | LOCAL-PASS | ci_required_triggers.py /var/tmp/gc-merge-validate.aTN5pt d7383109ee50730684a200c09bdc29118c9bc128 5dea4fb34cb41870d1937c2441f9802aa680ef14 fork; exit0; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/ci-required/closure.txt
credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | bash /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/accounting-windows.sh; all four workflow commands exit0; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/ci-required/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; separate Windows reach exit0, internal/beadmeta/keys.go reached; default/integration vet both exit0; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/ci-required/windows-native-vet-output.txt
Windows/macOS job exact commands (each exit0):
```text
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
(cd tools/nogo && GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...)
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```
windows_reach: internal/beadmeta/keys.go (separate computation for windows-lane-test, both allowlists plus direct herdr test, Windows amd64 cgo0 default+integration closures; exit0).
windows_native_vet: default exit0; integration exit0; build/vet evidence only, native runtime remains deferred. Exact commands:
```text
env GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/credentialprovider ./internal/genshell/... ./internal/platform/livefile ./internal/processgroup ./internal/mail/exec ./internal/session ./internal/sling ./internal/runtime/herdr => exit0
env GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet -tags=integration ./internal/credentialprovider ./internal/genshell/... ./internal/platform/livefile ./internal/processgroup ./internal/mail/exec ./internal/session ./internal/sling ./internal/runtime/herdr => exit0
```
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Merge only when CI / required is green on the final PR head and windows-lane-test succeeds there (or is skipped solely for its own false path filter). This every-PR job has no path-filter exemption. The architectural hold stays present and automerge stays off; only the mayor can lift the hold through MPR clear-hold.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote","gate_base":"d7383109ee50730684a200c09bdc29118c9bc128","gate_head":"5dea4fb34cb41870d1937c2441f9802aa680ef14","admission":{"class":"remote","floor_gib":25.0,"free_gib":49.470218658447266,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"d7383109ee50730684a200c09bdc29118c9bc128","head":"5dea4fb34cb41870d1937c2441f9802aa680ef14","merge":"77f09ac7982fbc0e7ed9c7b14baf3013392a6d32","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"42fad554bedbe4463a811a02154a8cc90950cf4c7c797a9cdf0177b92c905cc7"},"test_exec_bep":{"unit":{"results":434,"remote_executed":434,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1447.848},"farm_test_seconds":16004.302,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":112.28,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=68.55 load5=93.43 load15=51.44 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=49.53 load5=87.48 load15=50.38 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=11 max_load1=49.53 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.73 77.09 48.61 39/1226 56150"],"window":{"readings":11,"max_load1":"49.53","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":41130}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":19.53,"run_max_load":22.34,"run_mean_load":21.17,"run_readings":10,"wait_first_load":20.21,"wait_max_load":20.21,"wait_mean_load":17.69,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":96},"top_level_counts_by_reason_class":{"other":256,"environment-absence":49},"tests":{"elided_array":{"items":610,"bytes":218797}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":163902,"FAIL":0,"SKIP":624},"diff_tests_executed":"diff_tests_executed:\n  TestAssignedWork_WakeBackoffOneOfTwoBeadsStillWakes PASS (integration-packages-e5330b8c981927473156.log, unit-64014bc0bb3833bc198c.log)\n  TestAssignedWork_WakeBackoffPastDoesNotSuppress PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-2ef13e1b6898c5544764.log)\n  TestAssignedWork_WakeBackoffSuppressesDemand PASS (integration-packages-b72a67a2f9444af705e3.log, unit-4d20b3d28497f844aa39.log)\n  TestBuildAwakeInputFromReconciler_BackoffInvalidatedByExternalUpdate PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-493754ea2d5b4d8858c8.log)\n  TestBuildAwakeInputFromReconciler_BackoffMetadataSuppressesWake PASS (integration-packages-e5330b8c981927473156.log, unit-64014bc0bb3833bc198c.log)\n  TestBuildAwakeInputFromReconciler_BackoffNotSelfInvalidatedWithinGraceWindow PASS (integration-packages-12697e2ea0d32c278115.log, unit-0e1499ad8e8a0a6b9d81.log)\n  TestBuildAwakeInputFromReconciler_BackoffWithoutLastSetWakesFailOpen PASS (integration-packages-9326181a736eb30b71ca.log, unit-3d6d3036a2f5902472b5.log)\n  TestSessionHasAssignedWorkExcludesBackedOffBead PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-493754ea2d5b4d8858c8.log)\n  TestSessionHasAssignedWorkMatchesConfiguredNamedSessionFallback PASS (integration-packages-830685c60d0c2dd88567.log, unit-2bde55fab377f50b4739.log)\n  TestSessionHasAssignedWorkMatchesNamedIdentity PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-23e7d9fc763496dd8095.log)\nGATE_TEST_EVIDENCE_RESULT ok: 10 diff-owned tests verified by name\n"}
```

## Retained proof pointers

Full execution.json retained: 6155 lines; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/execution.json; SHA256 02600c58186cb8a331b4f12b1d63939660f4134d04fb21949cdf217e8a71059b.
Full native floor retained: 1082 lines; /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence/remote/floor-topup.json; SHA256 ac989b2d905138ecf904a020341d40be8ab8580323a6a7fe63fe12c3cff690fc.
Full skip inventory retained: 5458 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/all-skip-inventory.json; SHA256 a0b6c92c9fa117a8264e6f07c75317001d373c2c9ba019fc99ac43f724d3d33e.
Full not-owned skip proofs retained: 36786 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/not-owned-skip-evidence.json; SHA256 e5b0374498165047df351937138adaf4230230fbffcde3b3bd284a96d5764f10.
Full skip site proofs retained: 14297 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/all-skip-site-proofs.json; SHA256 3aee0a6565073f0620427b8711698304d0dbe322e5ed8ffe4cdc486d34dc50f4.
Full shared-test closure proofs retained: 1130 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/shared-test-import-closures.json; SHA256 a922b5180b052198201bc9da3585e953a80efa63a5e644b7c75127fdbee4927c.
Full farm base comparisons retained: 468 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/skip-comparisons.json; SHA256 79e1a16a57161b80309bfa4b705d0dafa6cf17e52cac5a41372907a64c9b11a2.
Full native base comparison retained: 37 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/native-skip-comparison.txt; SHA256 20718ca174b4326e6dd20863f0f9837d3b040471accf063729bc34d9f9935a52.
Full native base command result retained: 20 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/base-native-skip-result.json; SHA256 5cba2f35f88b80ab720c0171e51f19b5f084e1a6c6bd71c429a3296ff3a68848.
Full CI trigger closure retained: 17 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/ci-required/closure.txt; SHA256 0ad202ffedab6fa9861d9cfcfe3b06861aafb89abf9c743f28d0acb1ee67b60e.
Full CI accounting retained: 42 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/ci-required/accounting.json; SHA256 c86e3f0f64c4d42f9646fa42d60517ea1401035dc8bb8a842ace3b58c01f5cb6.
Full native Windows reach retained: 291 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/ci-required/windows-native-reach.json; SHA256 8fc6ddff9d09301b118fd6e740fb0657a128b888bd5c69b7193342a2f8f937ff.
Full Windows/macOS job output retained: 523 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/ci-required/windows-lane-output.txt; SHA256 5c179718c30d0b4b64d571a445d9495fdad3a9bfba817c5961f23e57573c5d3c.
Full Windows native vet output retained: 4 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/ci-required/windows-native-vet-output.txt; SHA256 82b1b57c752104ec59cddadd7908d76e66e4226934b9a74e8011a52a9660376e.
Full combined merge proof retained: 38 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/combined-merge-proof.txt; SHA256 6086d01968b4c17ca064326eadfffa71919b402eb6bc0c6f6d2cf1159cd4c334.
Full final ancestry scope retained: 17 lines; /var/tmp/gc-gate-ga-9kb4zt0p-20261208-recovery-35ivdj1/final-scope-account.json; SHA256 cde49ada5c43015071d00ac84d1ef6f335d7366a3a48ccc916155fc03d30d287.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-9kb4zt0p.c3/evidence
