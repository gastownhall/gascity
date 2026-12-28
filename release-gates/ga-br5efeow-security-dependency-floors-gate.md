# PR 9911 refresh release gate

**Verdict:** **PASS**

The reviewed refresh preserves the dependency security remediation, merges the pinned main, and regenerates the dashboard bundle. This record supersedes the earlier gate in this file. The native Windows job remains a PR CI requirement.

bead: ga-2nfw6gz1; build_bead: ga-1x5us74b; review_bead: ga-3uovwyo9 (fresh PASS)
deploy_source: bdfecb586a310ca9fde818ea71727bfe7cd6333b; provenance: builder/ga-1x5us74b (never a push target)
deploy_mode: remote; base_branch: main; push_remote: fork
publication: SAME-PR update to https://github.com/gastownhall/gascity/pull/9911; mayor grant gc.publish_onto_pr=9911, gc.publish_onto_bead=ga-br5efeow; no new PR
gate_base: fb4971f9dd34608bfb039970d6777861169ffb20
gate_head: bdfecb586a310ca9fde818ea71727bfe7cd6333b
merge_tree_commit: cd9aa2052d37385d87e0faef976e13a44f29a47c
gate_base_kind: current-tip
merge_state: clean (origin/main@fb4971f9dd34608bfb039970d6777861169ffb20)
merge_validation: the pinned clean merge result was built and tested; current merge readiness is checked by the merge authority under docs/merge-time-guarantee.md.
already_merged_preflight: PR9911 is OPEN, authored by quad341, no comments/reviews, at expected old head ed6fd6427cc009cdb52fd199894b2d1f602c26c3; no reconciliation needed.
gate_interlocks: deploy-ref interlock exit 0; round-cap check exit 0, round 1; deploy-base branch main exit 0.
release_criteria_source: the supplied release-gate-criteria.md.tmpl; docs/PROJECT_MANIFEST.md is absent from this repository.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Fresh style/security/spec review ga-3uovwyo9 approves the exact deploy source. Carryover is not used. |
| 2 | Acceptance criteria met | PASS | Source descends from the old PR head and pinned main; no unresolved entries; no non-dist change from the pure parent merge. Dashboard check, HTTP preview and repeat generator all passed without drift. Same-PR mayor binding verified. Publication and exact-head handoff follow this gate. |
| 3 | Full suite and required CI | PASS | Fresh complete remote unit/acceptance/integration/latency coverage, split-strict lane and 14 native floor commands pass. All six required CI leaf jobs have one account below. Five Python-owned cases pass by name. |
| 4 | No unresolved HIGH finding | PASS | Fresh review has no blocker/major/HIGH finding. The advisory-count comment nit is non-blocking; reviewer records no unaccepted HIGH/CRITICAL or reachable scanner finding at this candidate. |
| 5 | Final branch clean | PASS | Exact reviewed source and merge scratch have no tracked/untracked changes before this record. All generated BUILD/client/lock/dist checks pass. Publication adds only the refreshed record. |
| 6 | Merge state and build/vet | PASS | Pinned clean merge result builds all 1528 targets remotely with no fallback; nogo policy lane passes. |
| 7 | One feature theme | PASS | Mechanical refresh of the same dependency security remediation: normal main merge and generated dashboard regeneration. No independent feature or internal-doc contamination. |

## Acceptance and review

1. Both parents of the source are the exact old PR head and the pinned main. Independent merge-tree comparison has zero non-dist delta, zero unresolved index entries and no source conflict fix.
2. make dashboard-smoke regenerated the entire dashboard from merged sources and served the local preview; make dashboard-build-npm repeated it with zero tracked/untracked drift. No source, manifest, lockfile or BUILD file was rewritten by regeneration.
3. make dashboard-check BAZEL_FLAGS="--config=remote-exec --noremote_local_fallback" passed 10/10; preview, repeat build and all drift checks exit 0. The fresh full suite below includes these targets without cached test results.
4. review-carryover.sh check aea8701fe59f9324499edc206c7b653c0a30cd9f bdfecb586a310ca9fde818ea71727bfe7cd6333b --base fb4971f9dd34608bfb039970d6777861169ffb20 exits 1 and prints "none: the diffs differ outside the allowlist; a real review is owed". The recorded NONE verdict is confirmed, the allowlist is unchanged, and fresh review ga-3uovwyo9 satisfies that requirement.
5. Mayor supplied the exact PR9911/ga-br5efeow binding on this deploy bead. Complete fresh gate is finished; forward publication onto that PR and a new exact-head MERGE-REQUEST are required before closing the deploy bead.
post_merge_criteria: none (the deferred stage criterion is publication/handoff, not a runtime observation).

## Build and fast lane

Criterion6 command (exit 0):
```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-step-run.py -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-2nfw6gz1 -- bazel build --config=remote-exec --noremote_local_fallback //...
```
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
policy_lane: make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix"; exit 0, zero nogo findings.
drift_lane: make bazel-sync then git diff --exit-code; exit 0.
format_generated_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test //internal/api/dashboardspa:dist_in_sync_test //internal/api/dashboardspa/web/shared:generated_client_in_sync_test //internal/api/dashboardspa/web:lockfiles_in_sync_test //contrib/openclaw-bridge:lockfiles_in_sync_test; exit 0, 5/5.
shell_guards: make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; exit 0.
Fast lane completed before the full suite. Each mutating lane ran in a separate fresh view. First launcher failed before any lane ran because GC_CITY_ROOT was unavailable to its service; corrected absolute paths were used in fast-2. This was no test failure.
known_red_precheck: check-routed-test-rows green; proceed nothing-known-red; no failure attribution.
dashboard_acceptance_cmd: bash /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-2nfw6gz1/gate-20261209.xc5zAA5A/acceptance-dashboard.sh; exit 0 (dashboard-check, HTTP preview, repeat npm build, clean diff/status).
isolation: gascity selects PASS-THROUGH in isolated-test-run.sh; fresh-tree-run.sh provides a clean committed view for mutating lanes. No clone isolation is claimed.

## Criterion 3 evidence

heavy_mode: none
test_cmd_scope: full-suite
test_exec_mode: remote-exec
ci_lane_run: n/a (this diff changes no CI configuration)
platform_lane_log: n/a (no Windows-only diff-owned test)
external_lane: n/a (bead names no external lane)
failure_attribution: none
waiver_ref: none (gascity has no waiver path)
test_bd: GASCITY_TEST_BD version=v1.3.4; resolved pinned binary reports bd version 1.3.4 (7ef2fd05e: HEAD@7ef2fd05eb0c), ref_check=match:7ef2fd05e.
Detached suite launch (exit 0):
```text
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-2nfw6gz1 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.LO62w9 --base fb4971f9dd34608bfb039970d6777861169ffb20 --bead-json /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence
```
test_cmd: full suite via gate-criterion3.sh (unit make -k check, complete acceptance, integration-packages, full integration with measured latency separated). Per-phase flags, all exit 0:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
Unit 316/316 targets, acceptance 8/8, integration-packages 38/38, full integration 17/17 shards. All BEP results execute remotely on first attempt inside phase windows with no cached or other-strategy result. Split-strict 2 targets/30 shards pass.
```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/logs logs=579 logs_with_results=507
test_counts: PASS=163902 FAIL=0 SKIP=624
  (top-level result lines, column 0, summed over the 579 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed: none (no diff-owned tests)
GATE_TEST_EVIDENCE_RESULT ok: the diff owns no test
```
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/logs
diff_owned_evidence: /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/diff-explain.txt; the reader is Go-only; no Go test function changed.
python_diff_tests_executed:
```text
test_below_floor_flags_only_low_copies (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_below_floor_flags_only_low_copies) ... ok
test_every_listed_lockfile_exists (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_every_listed_lockfile_exists) ... ok
test_package_lock_floors (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_package_lock_floors) ... ok
test_pnpm_lock_floors (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_pnpm_lock_floors) ... ok
test_version_key_orders_semver (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_version_key_orders_semver) ... ok
```
python_by_name_cmd: bash /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-2nfw6gz1/gate-20261209.xc5zAA5A/python-by-name.sh; exit 0. Full five-case unittest discovery through a temporary Bazel driver in a disposable fresh view; source/helper SHA256 are unchanged. The original security-floor target also passed in the fresh full unit phase.
latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS
split_strict: {"decision":"required","reason":"the change touches internal/api/dashboardspa/dist/assets/Activity-BZNTVats.js","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1485.045}
floor_topup: 14/14 commands exit 0 after remote admission was released. Each command and exit status:
```text
go test -tags integration -count=1 -v -run '^(TestCollectInputConvoyRootsAgreesWithTheFrozenReference|TestConvoyAutocloseAgreesWithTheFrozenReference|TestIsStaleCmdGCTestConfigPathKeepsLiveTempDirConfigSeenOnlyInItsOwnMountNamespace|TestIsStaleCmdGCTestConfigPathKeepsOwnerRootWhoseSentinelIsHeldInAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathKeepsSentinellessOwnerRootFromAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathReapsOwnerRootWhoseSentinelIsFree|TestIsStaleCmdGCTestConfigPathReapsSentinellessOwnerRootInThisPIDNamespaceOnlyWhenOwnerIsDead|TestIsStaleCmdGCTestConfigPathReapsTempDirConfigGoneInItsOwnMountNamespace|TestMoleculeAutocloseAgreesWithTheFrozenReference|TestReplay|TestSessionEventPumpLiveHerdr|TestSimCoverageGate|TestSweepStaleTmuxServers_KeepsServerWhoseRootExistsInItsOwnMountNamespace|TestSweepStaleTmuxServers_ReapsServerWhoseRootIsGoneInItsOwnMountNamespace)$' ./cmd/gc => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-0.log
go test -tags integration -count=1 -v -run '^(TestAttachedRigScopeShellToken|TestJsonlExportPushRetryDelayIsLocaleIndependent)$' ./examples/gastown => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-1.log
go test -tags integration -count=1 -v -run '^(TestMetadataEmptyStringClearContract|TestProbeVersionsAgainstHostBinaries)$' ./internal/beads => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-2.log
go test -tags integration -count=1 -v -run '^(TestPinnedBeadsModuleDirResolvesThisBuildsOwnCache)$' ./internal/beads/beadstest => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-3.log
go test -tags integration -count=1 -v -run '^(TestBrProviderConformance)$' ./internal/beads/exec => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-4.log
go test -tags integration -count=1 -v -run '^(TestCustomTypesCheck_ServerBackedStoreIgnoresAmbientEndpoint|TestCustomTypesCheck_TableDrift|TestCustomTypesCheck_TableDriftUsesTestOwnedDoltContext)$' ./internal/doctor => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-5.log
go test -tags integration -count=1 -v -run '^(TestActivityLive|TestHerdrConformance|TestProviderLive|TestProviderLiveClaudeKindPath|TestProviderLiveOccupantSwapKeepsLiveness|TestSessionEventsLive)$' ./internal/runtime/herdr => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-6.log
go test -tags integration -count=1 -v -run '^(TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors)$' ./internal/runtime/runtimetest => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-7.log
go test -tags integration -count=1 -v -run '^(TestGetKeyBinding_CapturesUserBinding|TestGetKeyBinding_SkipsGasTownBindings|TestIsGTBinding_DetectsGasTownBindings|TestSetBindings_PreserveFallbackOnRepeatedCalls)$' ./internal/runtime/tmux => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-8.log
go test -tags integration -count=1 -v -run '^(TestBdLatestSchemaVersionIsolatesHOMEFromSharedServerConfig|TestBdLatestSchemaVersionLeavesNothingInItsTempRoot|TestRealBdProvisionLeavesTheHostHomeAlone)$' ./test/acceptance/helpers => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-9.log
go test -tags integration -count=1 -v -run '^(TestStartDrift_SystemdManaged_RestartsToNewBuildID)$' ./test/integration => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-10.log
make test-fsys-darwin-compile => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-11.log
bash scripts/test-push-gate-lock.sh => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-12.log
bash scripts/test-local-concurrency.sh => exit 0; log=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs/floor-13.log
```
native_floor_load: {"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":19.19,"run_max_load":20.17,"run_mean_load":18.9,"run_readings":7,"wait_first_load":77.44,"wait_max_load":77.44,"wait_mean_load":38.94,"wait_readings":21,"read_errors":0}
load_threshold: 15; load_waited_seconds: 600; load_wait_timed_out: 1; run_start_load: 19.19; run_max_load: 20.17; run_mean_load: 18.90; run_readings: 7 (native floor, bounded soft timeout).
skip_justification: 682 farm/native SKIP events including subtests, at 319 unchanged Go sites; the top-level result count is 624 SKIP. Every printed skip reason and site is retained, line_in_hunk=no. No Go code, test helper or skip guard changed. Six tag-set closures over all 41 skipped packages show no shared-test input reach; no base comparison is owed. The five Python-owned cases execute with no skips.
not_owned_skip_evidence: /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/not-owned-skip-evidence.json; 682 per-event reasons/site proofs, no reason corrections, zero diff-owned skips.

## Required CI job account

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.LO62w9 fb4971f9dd34608bfb039970d6777861169ffb20 bdfecb586a310ca9fde818ea71727bfe7cd6333b fork; exit 0; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting:
```text
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/runner-policy.log
changes | LOCAL-PASS | ci_required_triggers.py closure-resumed.txt; exit 0; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/closure-resumed.txt
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | bash /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/windows-lane.sh; all six commands in four workflow steps exit 0; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; Windows default/integration import closures over both test lists and direct herdr root exit 0; reach none; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/windows-native-reach.json
```
windows_reach: none; own windows-lane-test closure computed for both native test lists and direct herdr, Windows amd64/CGO_ENABLED=0 under default and integration tags. Both probes exit 0. This is not the credential-provider-only helper.
runner_resolution: runner_16vcpu=blacksmith-16vcpu-ubuntu-2404 (Linux); runner_windows=blacksmith-4vcpu-windows-2025.
Windows/macOS job commands (all exit 0):
```text
run_step windows-build env GOOS=windows go build ./...
run_step windows-test-compile env GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
cd tools/nogo
run_step windows-nogo-build env GOOS=windows go build ./analyzers/...
run_step windows-nogo-test-compile env GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
cd ../..
run_step darwin-build env GOOS=darwin go build ./...
run_step darwin-test-compile env GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.LO62w9 head=cd9aa2052d37 tree=8acc8d8f04a0 dir=/var/tmp/gc-fresh-tree.14aiNg modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.LO62w9,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=7.83 run_max_load=15.46 run_mean_load=12.81 run_readings=7 wait_first_load=7.83 wait_max_load=7.83 wait_mean_load=7.83 wait_readings=1 read_errors=0
GATE_RUN_EXIT rc=0 state=complete
disk_preflight: initial refusal at 38.4 GiB ran no job; resumed at floor_gb=40 free_gb=40.1 and all job commands completed.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Merge requires CI / required green on the exact PR head and windows-lane-test success there. A gate PASS authorizes publication and does not assert the native Windows job ran on Linux.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote","gate_base":"fb4971f9dd34608bfb039970d6777861169ffb20","gate_head":"bdfecb586a310ca9fde818ea71727bfe7cd6333b","admission":{"class":"remote","floor_gib":25.0,"free_gib":45.90459060668945,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"fb4971f9dd34608bfb039970d6777861169ffb20","head":"bdfecb586a310ca9fde818ea71727bfe7cd6333b","merge":"cd9aa2052d37385d87e0faef976e13a44f29a47c","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"93d241ab2f9b917c0b6b7076bd66d3a1bae4228df24f268d263694c410c652af"},"test_exec_bep":{"unit":{"results":435,"remote_executed":435,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches internal/api/dashboardspa/dist/assets/Activity-BZNTVats.js","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1485.045},"farm_test_seconds":15355.714,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":75.281,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=46.56 load5=51.72 load15=29.24 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=9 max_load1=46.56 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.42 47.74 28.62 8/1016 55755"],"window":{"readings":9,"max_load1":"46.56","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":41130}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":19.19,"run_max_load":20.17,"run_mean_load":18.9,"run_readings":7,"wait_first_load":77.44,"wait_max_load":77.44,"wait_mean_load":38.94,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":96},"top_level_counts_by_reason_class":{"other":256,"environment-absence":49},"tests":{"elided_array":{"items":610,"bytes":218797}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":163902,"FAIL":0,"SKIP":624},"diff_tests_executed":"diff_tests_executed: none (no diff-owned tests)\nGATE_TEST_EVIDENCE_RESULT ok: the diff owns no test\n"}
```

## Retained evidence

Full execution.json retained: 6154 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/execution.json; SHA256 8ff5eb9e32f2e232153bcec8a43435bf2dfa26cf96067c56691315f8f13e136e.
Full floor_topup.steps retained: 1082 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/floor-topup.json; SHA256 0255ed445fb84cc6bffaf5bd2f97498a3cf7315d1c8f0a8e55d1525b800f3cfa.
Full farm skip inventory retained: 4882 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence/remote/skip-inventory.json; SHA256 ac3f6df5fe78c7ae9cb1415ef992e5485dd5ba4b6f2c3b431e7bc8114c3802fe.
Full farm and native skip inventory retained: 5458 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/all-skip-inventory.json; SHA256 1cdf8933cf891de3793e6c0aa9c9c9dba81dd13f7bfec9698edb06263d70160b.
Full not-owned skip evidence retained: 20473 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/not-owned-skip-evidence.json; SHA256 5119a54bac0a5eb8757824cd09e873065bb4725377217d1e4d70bd75eb3010c4.
Full skip site proofs retained: 14297 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/all-skip-site-proofs.json; SHA256 9d3534b51b061f1577783bd520ff73c169478befce53ffed42fb61941da636c9.
Full shared test import closures retained: 614 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/shared-test-import-closures.json; SHA256 cb3174417d53815a9181fb2688c48f7348e7590b2fd85a6af4dc7c00cf0f2e24.
Full retained log SHA256 manifest retained: 579 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/retained-log-SHA256SUMS.txt; SHA256 473a5eef789332168028d94d0b0044f3319295bc0ceabe4c8db190eb72288289.
Full Go named-result reread retained: 6 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/by-name-reread.txt; SHA256 94b2b6a0b36efbd8a32940a603a6caf87e1e4096622f8afb6712ade398ee821f.
Full Python named-result evidence retained: 27 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/python-by-name.json; SHA256 c4391d7c85ee2838dadb3fa6d68ebe6a539d49156da040a54daea670eb9101f9.
Full Windows job output retained: 547 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/windows-lane-output.txt; SHA256 930d4fd35e3a90a953be109b8337f89d92c20b148f3e5af6710f666551c6d8da.
Full native Windows reach proof retained: 317 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/windows-native-reach.json; SHA256 5250634be7d5adb4153a3311a838742e0fa6b0b19615570a9342743b08d09183.
Full required CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/closure-resumed.txt; SHA256 9bd3a1f41fd073ee9b2870bbe20cbbb6ec0c15e0415f9236d4d5be9cff34cf61.
Full required CI account retained: 46 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/accounting.json; SHA256 106b2911ce2e30b805c05fdaf075b0240b24f84387ac908b9eb994bd97fcc6e4.
Full carryover verdict retained: 2 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/acceptance-carryover.txt; SHA256 877a8c088724b0ef9364a91a07f8758b01cbbafedc48cdcb54bb55aa5f185ee4.
Full acceptance pure merge proof retained: 11 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/prerequisite-evidence/acceptance-static.json; SHA256 35e15db79ef3ad7935f4ff3054b4c9f94718a819a8322273789915cfd94116b5.
Full dashboard stdout retained: 143 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/prerequisite-evidence/dashboard/units/gate.w1.stdout.log; SHA256 da0565b672a189325ef19cf9e79d9ea932cdc59e484cc4cc5a7192c865b7ca70.
Full dashboard stderr retained: 111 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/prerequisite-evidence/dashboard/units/gate.w1.stderr.log; SHA256 394ef1c3e806a4a11c09869a6978b5331dd6aff9ddcc36a3b1b00acb0bc4b1ab.
Full build stderr retained: 124 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/prerequisite-evidence/c6/units/gate.w1.stderr.log; SHA256 9ffdc48beafb476623d933cdf724c04789e3504cd2032bc8a44fda54feb1b0e3.
Full fast-lane stdout retained: 8 lines; /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.ci-required/prerequisite-evidence/fast-2/units/gate.w1.stdout.log; SHA256 dab58ee180d4c500b3af75f9ab715a210f22cf1d3483a392ad0232e16b6397e3.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-2nfw6gz1.c3/evidence
