# Dependency security floors release gate

**Verdict:** **PASS**

Publication is cleared. Merge still requires CI / required and the deferred native Windows job to succeed on the exact PR head.

- Bead: ga-br5efeow (P1); build ga-arxleyvs; PASS review ga-a9ggqqzx.
- Reviewed/deploy source: `aea8701fe59f9324499edc206c7b653c0a30cd9f`; builder/ga-arxleyvs is provenance only.
- deploy_mode: remote; base_branch: main; push_remote: fork.
- gate_head: aea8701fe59f9324499edc206c7b653c0a30cd9f; gate_base: d7383109ee50730684a200c09bdc29118c9bc128; gate_base_kind: current-tip.
- merge_state: clean (origin/main@d7383109ee50730684a200c09bdc29118c9bc128); merge_validation: clean merged scratch 9c3c9759a9e1d3d26a18909c4ceb3808285bc073 built and tested under docs/merge-time-guarantee.md.
- Evidence root: /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1; primary run: /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3.
- Already-merged preflight: neither base nor fork commit-to-PR query returned a PR carrying the reviewed source. No existing PR to reconcile.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-a9ggqqzx independently reviewed style, security and specification at the exact source; PASS, no blocking finding. No SHA carryover. |
| 2 | Acceptance criteria met | PASS | Only the specified dependency moves plus obsolete tar dependencies; npm/pnpm locks and sorted overrides in sync. Pinned full-tree OSV JSON/SARIF scan and security gate exit0, no new allowlist entry. Five security-floor regression tests pass by name. Bridge targets, dashboard gate/build/preview, mayor-chat clean install and13 tests pass. |
| 3 | Full-scope tests and required CI | PASS | Fresh full remote unit, acceptance, integration-package, full integration and measured latency phases; strict split and14 native-floor commands pass. No failures. All6 required CI LEAF jobs accounted below. |
| 4 | No unresolved HIGH finding | PASS | Review has0 blocking/HIGH findings. OSV gate has0 unaccepted HIGH/CRITICAL or reachable findings; existing unrelated Python allowlist unchanged. |
| 5 | Final branch clean | PASS | Source and merged tree clean; generated BUILD, lock, client and dist drift checks clean. Publication adds only this record and checks the committed branch before push. |
| 6 | Merge state and build/vet valid | PASS | Clean merge at the pinned main above; full bazel build with remote execution/no local fallback and policy/nogo exit0. |
| 7 | Single feature theme | PASS | One security remediation across3 npm trees: four vulnerable dependency versions, matching generated dashboard assets and a regression floor test. No unrelated feature. |

## Acceptance evidence

Independently parsed all3 npm lockfiles against the pinned base. Version moves: cross-spawn7.0.6→7.1.2 in3 trees; ws8.22.0→8.23.1 in bridge/mayor-chat; tar7.5.22→8.1.4 in bridge; react-router7.18.4→7.18.7 in dashboard. The5 removed packages are tar7-only dependencies (@isaacs/fs-minipass, chownr, minipass, minizlib, yallist). No other version moved; all7 new resolved URLs use registry.npmjs.org, with no new install script.

Bridge npm/pnpm add exact tar8.1.4 and ws8.23.1 overrides; dashboard npm/pnpm add cross-spawn^7.1.1; frontend range becomes react-router^7.18.5. Overrides remain sorted and mirrored. Existing npm/undici/zod pins and OpenClaw version remain unchanged; generated lock-sync tests cover npm/pnpm agreement.

Tar8 has an API change. The bridge loader loads iMessage api.js, send/client chunks and Telegram runtime-api.js; the reviewed static-import analysis excludes tar from these connector paths. OpenClaw archive/backup tar callers are outside this bridge surface. Bundled npm tar remains inBundle and outside overrides; it is not silently replaced. Bridge entrypoint, client, inbound, lock-sync and loader Bazel tests are in the full unit phase. No test skip claims connector functionality ran live against external services.

osv_scan: CI-pinned v2.7.0; SHA256160c6253e2922e9e0a6a9771c5c4c40a4b3c6090b34a3cdd5e80c96cc2e4218b verified; empty no-ignores.toml; recursive source scan plus explicit mcp-agent-mail hashed requirements; no-call-analysis=all; both JSON and SARIF complete. Scanner exits0/1 are interpreted exactly as CI; its findings are judged by security_scan_gate.py, exit0.
osv_gate: No unaccepted HIGH/CRITICAL or reachable finding. Existing6 accepted Python findings expire2027-01-26;70 below-gate rows remain, including Go module rows reserved for govulncheck. The allowlist and .trivyignore are unchanged. These existing accepted entries are not a deployer waiver_ref.

python_diff_tests_executed:
```text
test_below_floor_flags_only_low_copies (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_below_floor_flags_only_low_copies) ... ok
test_every_listed_lockfile_exists (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_every_listed_lockfile_exists) ... ok
test_package_lock_floors (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_package_lock_floors) ... ok
test_pnpm_lock_floors (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_pnpm_lock_floors) ... ok
test_version_key_orders_semver (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_version_key_orders_semver) ... ok
```
python_owned_test_cmd: bazel test --config=remote-exec --noremote_local_fallback --nocache_test_results --test_output=all //tools/bazel/rules:lockfile_security_floors_test; exit0. Additional full five-case unittest discovery supplies names because this test entrypoint discards argv. No filter or source mutation;5PASS/0FAIL/0SKIP.
Go-only ownership reader reports no owned Go test, correctly: the diff owns the5 Python cases above and changes no Go test. The full Bazel unit leg includes the new Python target (316 targets).
mayor_chat: npm ci --ignore-scripts then npm test in contrib/mayor-chat; exit0;13PASS/0FAIL/0SKIP. Installer and tests ran together in a fresh view.
dashboard: make dashboard-ci with remote Bazel/no fallback; typecheck, Vitest, build and client/dist/lock drift exit0. Separate fresh-view make dashboard-build-npm exit0 without tracked drift; npm run preview -- --host 127.0.0.1 --strictPort --port 39333 served index/assets HTTP200. Captured own process group stopped and its disappearance independently verified.

## Build and fast lane

C6: gate-step-run.py -- isolated-test-run.sh --bead ga-br5efeow -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/c6-output.txt. First attempted launch referenced a nonexistent wrapper path and ran no build (rc127); that launcher log is retained in c6/. Corrected all/scripts wrapper ran the build in c6-build/. No test failure was attributed or waived.
policy_lane: make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix"; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; all exit0.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback" then git diff --exit-code; exit0.
dashboard_lane: make dashboard-ci BAZEL_FLAGS="--config=remote-exec --noremote_local_fallback" then git diff --exit-code; exit0. This target aliases dashboard-check.
Fast-lane policy, drift, dashboard, floors, OSV and mayor-chat each used its own fresh view, gate-base.sh run and isolated-test-run.sh; all passed before criterion3 launched.
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.19 run_max_load=14.79 run_mean_load=14.54 run_readings=4 wait_first_load=14.19 wait_max_load=14.19 wait_mean_load=14.19 wait_readings=1 read_errors=0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=120 wait_timed_out=0 run_start_load=14.75 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=17.07 wait_max_load=17.13 wait_mean_load=16.18 wait_readings=5 read_errors=0
known_red_precheck: merge check-routed-test-rows green; no active known-red condition and no failure attribution.
Runtime isolation wrapper selected gascity PASS-THROUGH; fresh-tree-run provides clean installer views. No container clone claimed. Noninteractive credentials, pinned bd and marker tripwire remain active. Farm-only build may use gate-step-run no-wait proof; local work waits for load.

## Criterion3

heavy_mode: none
test_cmd_scope: full-suite
test_exec_mode: remote-exec
ci_lane_run: n/a (no CI configuration changed)
platform_lane_log: n/a (no Windows-only owned test)
failure_attribution: none
waiver_ref: none (gascity has no waiver path)

Primary commands and launch (full scope, exit0):
```text
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-br5efeow GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.MuHxjQ --base d7383109ee50730684a200c09bdc29118c9bc128 --bead-json /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
Unit runs make -k check including bazel test //... and shell guards; acceptance both full target sets; integration packages all38 targets; full integration all17 shards with only the2 measured-latency tests in their dedicated clear-probe lane. Delta shadow selected full/not-gate-pr. Every BEP phase has0 cached results/retries/other strategies, valid windows and full fresh remote results.
fresh_remote_bep: {"unit":{"results":435,"remote_executed":435,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
split_strict: {"decision":"required","reason":"the change touches internal/api/dashboardspa/dist/assets/Activity-C8hs39xD.js","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1623.711}

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/logs logs=579 logs_with_results=507
test_counts: PASS=163886 FAIL=0 SKIP=624
  (top-level result lines, column 0, summed over the 579 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed: none (no diff-owned tests)
GATE_TEST_EVIDENCE_RESULT ok: the diff owns no test
```
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/logs

Native floor:14/14 commands exit0, after releasing the remote slot. load={"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":9.31,"run_max_load":13.0,"run_mean_load":12.11,"run_readings":7,"wait_first_load":9.31,"wait_max_load":9.31,"wait_mean_load":9.31,"wait_readings":1,"read_errors":0}
```text
go test -tags integration -count=1 -v -run '^(TestCollectInputConvoyRootsAgreesWithTheFrozenReference|TestConvoyAutocloseAgreesWithTheFrozenReference|TestIsStaleCmdGCTestConfigPathKeepsLiveTempDirConfigSeenOnlyInItsOwnMountNamespace|TestIsStaleCmdGCTestConfigPathKeepsOwnerRootWhoseSentinelIsHeldInAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathKeepsSentinellessOwnerRootFromAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathReapsOwnerRootWhoseSentinelIsFree|TestIsStaleCmdGCTestConfigPathReapsSentinellessOwnerRootInThisPIDNamespaceOnlyWhenOwnerIsDead|TestIsStaleCmdGCTestConfigPathReapsTempDirConfigGoneInItsOwnMountNamespace|TestMoleculeAutocloseAgreesWithTheFrozenReference|TestReplay|TestSessionEventPumpLiveHerdr|TestSimCoverageGate|TestSweepStaleTmuxServers_KeepsServerWhoseRootExistsInItsOwnMountNamespace|TestSweepStaleTmuxServers_ReapsServerWhoseRootIsGoneInItsOwnMountNamespace)$' ./cmd/gc => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-0.log
go test -tags integration -count=1 -v -run '^(TestAttachedRigScopeShellToken|TestJsonlExportPushRetryDelayIsLocaleIndependent)$' ./examples/gastown => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-1.log
go test -tags integration -count=1 -v -run '^(TestMetadataEmptyStringClearContract|TestProbeVersionsAgainstHostBinaries)$' ./internal/beads => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-2.log
go test -tags integration -count=1 -v -run '^(TestPinnedBeadsModuleDirResolvesThisBuildsOwnCache)$' ./internal/beads/beadstest => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-3.log
go test -tags integration -count=1 -v -run '^(TestBrProviderConformance)$' ./internal/beads/exec => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-4.log
go test -tags integration -count=1 -v -run '^(TestCustomTypesCheck_ServerBackedStoreIgnoresAmbientEndpoint|TestCustomTypesCheck_TableDrift|TestCustomTypesCheck_TableDriftUsesTestOwnedDoltContext)$' ./internal/doctor => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-5.log
go test -tags integration -count=1 -v -run '^(TestActivityLive|TestHerdrConformance|TestProviderLive|TestProviderLiveClaudeKindPath|TestProviderLiveOccupantSwapKeepsLiveness|TestSessionEventsLive)$' ./internal/runtime/herdr => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-6.log
go test -tags integration -count=1 -v -run '^(TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors)$' ./internal/runtime/runtimetest => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-7.log
go test -tags integration -count=1 -v -run '^(TestGetKeyBinding_CapturesUserBinding|TestGetKeyBinding_SkipsGasTownBindings|TestIsGTBinding_DetectsGasTownBindings|TestSetBindings_PreserveFallbackOnRepeatedCalls)$' ./internal/runtime/tmux => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-8.log
go test -tags integration -count=1 -v -run '^(TestBdLatestSchemaVersionIsolatesHOMEFromSharedServerConfig|TestBdLatestSchemaVersionLeavesNothingInItsTempRoot|TestRealBdProvisionLeavesTheHostHomeAlone)$' ./test/acceptance/helpers => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-9.log
go test -tags integration -count=1 -v -run '^(TestStartDrift_SystemdManaged_RestartsToNewBuildID)$' ./test/integration => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-10.log
make test-fsys-darwin-compile => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-11.log
bash scripts/test-push-gate-lock.sh => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-12.log
bash scripts/test-local-concurrency.sh => exit0; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs/floor-13.log
```

skip_justification: 682 farm/native skip events at319 unique Go sites;0 diff-owned skips. Every printed reason has an UNCHANGED site/function with line_in_hunk=no. No Go test, helper or skip guard changed; six tag-set import closure proofs for all skipped packages show no shared-test input reach. The new Python and mayor-chat cases all executed with0 skips. These unchanged Go environment/lane/setup guards are independent of the refreshed npm versions; no shared-Go-input baseline comparison is owed. Per-event reasons/site proofs retained below.

## Required CI account

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.MuHxjQ d7383109ee50730684a200c09bdc29118c9bc128 aea8701fe59f9324499edc206c7b653c0a30cd9f fork; exit0; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting:
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/ci-required/runner-policy-verified.out python3 .github/workflows/scripts/runner_policy.py; exit0; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/ci-required/runner-policy-output.txt
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.MuHxjQ d7383109ee50730684a200c09bdc29118c9bc128 aea8701fe59f9324499edc206c7b653c0a30cd9f fork; exit0; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/ci-required/closure.txt
credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | bash /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/accounting-windows.sh; all4 workflow commands exit0; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/ci-required/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; both native-test root lists plus direct herdr, Windows default/integration closure exit0, reach none; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/ci-required/windows-native-reach.json
windows_reach: none; separate Windows default+integration closure for both native test allowlists and direct herdr root, amd64/cgo0. Native job remains deferred, never counted as executed on Linux.
Windows/macOS workflow commands, each exit0:
```text
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
(cd tools/nogo && GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...)
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Merge requires current-head CI / required green AND windows-lane-test success (or skip solely on its own false path filter). A gate PASS authorizes opening the PR.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote","gate_base":"d7383109ee50730684a200c09bdc29118c9bc128","gate_head":"aea8701fe59f9324499edc206c7b653c0a30cd9f","admission":{"class":"remote","floor_gib":25.0,"free_gib":44.37094497680664,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"d7383109ee50730684a200c09bdc29118c9bc128","head":"aea8701fe59f9324499edc206c7b653c0a30cd9f","merge":"9c3c9759a9e1d3d26a18909c4ceb3808285bc073","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"0279f314dc9287f514094be7f4d9f1ce450f09db4f0408645f64a8d12188bbca"},"test_exec_bep":{"unit":{"results":435,"remote_executed":435,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches internal/api/dashboardspa/dist/assets/Activity-C8hs39xD.js","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1623.711},"farm_test_seconds":17973.718,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":120.206,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=86.88 load5=137.27 load15=86.80 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=40s load1=47.50 load5=120.74 load15=83.36 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=10 max_load1=47.50 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 33.73 109.16 80.86 8/1210 54824"],"window":{"readings":10,"max_load1":"47.50","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":42569}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":9.31,"run_max_load":13.0,"run_mean_load":12.11,"run_readings":7,"wait_first_load":9.31,"wait_max_load":9.31,"wait_mean_load":9.31,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":96},"top_level_counts_by_reason_class":{"other":256,"environment-absence":49},"tests":{"elided_array":{"items":610,"bytes":226133}}},"test_cmd":{"elided_array":{"items":5,"bytes":2058}},"test_counts":{"PASS":163886,"FAIL":0,"SKIP":624},"diff_tests_executed":"diff_tests_executed: none (no diff-owned tests)\nGATE_TEST_EVIDENCE_RESULT ok: the diff owns no test\n"}
```

## Retained evidence

Full canonical execution retained: 6155 lines; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/execution.json; SHA256 ebcb52db4e32a730de160705a4894ce59ecc1b586bc2e5471ae2da5369e0eb80.
Full native floor retained: 1082 lines; /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence/remote/floor-topup.json; SHA256 abe1cffdca4d2d91c2a7844098d4096158762be207e68e3313fdd1928f5b5f52.
Full skip inventory retained: 5458 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/all-skip-inventory.json; SHA256 287d3e4144f4ce5438cd986b1410e50fa75ecbbab8955476a80f1d2f508d82cb.
Full not-owned skip proof retained: 20473 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/not-owned-skip-evidence.json; SHA256 6ecc829de585045bedef569e9788a7019e4ec12bf64cf90c9db5b131977eb5fa.
Full site proofs retained: 14297 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/all-skip-site-proofs.json; SHA256 baddabaa794732b9e04993d2a1b7fe364b961681bcd5334288231b733a3cd6a4.
Full shared closures retained: 614 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/shared-test-import-closures.json; SHA256 cc940e98c1745b25d3b0653936888e57ad1f4da517322d9f4a5adc0471c84613.
Full Python named cases retained: 37 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/python-by-name.json; SHA256 02e19c6192058a4a4e17e83324351a08a5b1afcb39bc9c0cae7c721610e05ccb.
Full lock version audit retained: 139 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/lock-audit.json; SHA256 e7392427591d1f6d5eefdcdc1eaace7ff96b3c9d81df7db1a8ed52a1de7101b4.
Full OSV JSON retained: 12231 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/security-scan/osv.json; SHA256 a3d505b274edbf277f85e69273b01734fa948fdcc1287299bda6bd131608cac4.
Full OSV SARIF retained: 4163 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/security-scan/osv.sarif; SHA256 75b8ce27da5f7c7f90598a752907e54db4c6bc6cb216e5941e9b41971901cbea.
Full security summary retained: 89 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/security-scan/summary.md; SHA256 64dba656bec927bac35f9ce95f5a459ff9042e53581cbd3ec211d701112dbf16.
Full tar advisories retained: 1 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/tar-advisories.json; SHA256 664ffb96a2846c9c47bbac440ceeade8f5654acac18c1174a580eaa2c8a57da6.
Full fast lane retained: 636 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/fastlane-output.txt; SHA256 b5e968d95319bdd7e3da0a6cf363cee257294f3f17a8125c4d75a4a45150070e.
Full dashboard preview retained: 38 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/dashboard-preview-result.json; SHA256 17f4a0c7f095c5278dae0945ce35cd54d2379eb7bbbfcffb02056af2147d9248.
Full CI closure retained: 17 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/ci-required/closure.txt; SHA256 031fdf0a322db28991de3735169b8c49e531ce90afb52a5fd4e8ab9d87da545f.
Full CI accounting retained: 39 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/ci-required/accounting.json; SHA256 9c7787f691b7e7b244b77935d7a18656b87197fc23fba4f91449fbe37fe919ab.
Full Windows reach retained: 316 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/ci-required/windows-native-reach.json; SHA256 9b7668a2c5f0b27cd04cc481f4e4b39955fb53cd7f71dc83db974896d56ac325.
Full Windows job retained: 533 lines; /var/tmp/gc-gate-ga-br5efeow-20261208-35ivdj1/ci-required/windows-lane-output.txt; SHA256 f1753b05a8b22e7d3e78974cdf0142d39f8f296aed00efb33538338c59753940.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-br5efeow.c3/evidence
