# Starting-city dashboard recovery release gate

**Verdict:** **PASS**

This PASS authorizes PR publication. Merge still requires current-head CI, including the deferred native Windows job.

- Bead: ga-2tjraf84 (P1); build ga-abmwmbug; PASS review ga-cy30wt42.
- Reviewed/deploy source: `53e755c36ec906a630930eba42b0d376b85c3b72`; builder/ga-abmwmbug is provenance only.
- deploy_mode: remote; base_branch: main; push_remote: fork.
- gate_head: 53e755c36ec906a630930eba42b0d376b85c3b72; gate_base: d7383109ee50730684a200c09bdc29118c9bc128; gate_base_kind: current-tip.
- merge_state: clean (origin/main@d7383109ee50730684a200c09bdc29118c9bc128); merge_validation: clean-merge scratch bfeb088a6039c329d81710d3ea544fa03c58a4b1, built and tested under docs/merge-time-guarantee.md.
- Evidence root: /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1; primary run: /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3.
- Already-merged preflight: no PR carrying the reviewed source in either the base repo or fork. No PR existed for this work at evaluation.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-cy30wt42 reports style/security/spec clear and verdict pass at the exact reviewed source. No review carryover or reviewer-added commit. |
| 2 | Acceptance criteria met | PASS | 503 plus city_starting detail prefix reuses bounded retry and periodic revalidation; other 503s do not retry, and 404 city-not-found remains supported. Four added cases pass by name in the full 944-case Vitest suite. Tracked dist and generated client drift checks pass; npm rebuild has no tracked drift and local preview serves index/assets. Public API/client docs and the architecture paragraph match the backend contract; docsync passes. |
| 3 | Full-scope tests and required CI | PASS | Complete fresh remote unit, acceptance, integration-package, full-integration and measured-latency phases; required split-strict and14-step native floor pass. Zero failures. All 6 required CI LEAF jobs accounted below. |
| 4 | No unresolved HIGH finding | PASS | 0 HIGH findings; ga-cy30wt42 reports no style/security/spec defect. |
| 5 | Final branch clean | PASS | Source/merge scratch and every generated-file drift check clean. Publication adds only this record and checks the committed branch clean before push. |
| 6 | Merge state recorded and build/vet valid | PASS | Clean merge at the pinned base above; bazel build --config=remote-exec --noremote_local_fallback //... exit0; policy/nogo exit0. |
| 7 | Single feature theme | PASS | Starting-city dashboard recovery and the matching HTTP contract docs. Scope is the attention predicate/tests, regenerated dashboard bundle, two public docs and their architecture paragraph. |

## Acceptance evidence

The backend Go prefix and frontend constant both equal `city_starting: `. The predicate requires status 503 AND that detail prefix, preserves the status 404/code branch, and does not use service-unavailable alone. The backend already exposes the startup503 contract on typed routes, SSE and the workspace-service proxy; unknown, stopped and init_failed cases retain 404.

ui_diff_tests_executed:
```text
✓ src/attention/liveContributors.test.tsx > useLiveAttentionContributors > treats a 503 city_starting detail as city-unavailable: bounded retries, whole cohort marked 9ms
✓ src/attention/liveContributors.test.tsx > useLiveAttentionContributors > recovers after a starting-city 503 gap longer than 250ms 2ms
✓ src/attention/liveContributors.test.tsx > useLiveAttentionContributors > does not retry a 503 whose detail is not city_starting even with the same problem code 1ms
✓ src/attention/liveContributors.test.tsx > useLiveAttentionContributors > revalidates an exhausted starting-city 503 gap until the city recovers 14ms
```
ui_test_cmd: bazel test --config=remote-exec --noremote_local_fallback --nocache_test_results --test_arg=--reporter=verbose --test_output=all //internal/api/dashboardspa/web/frontend:vitest_test; exit0; scope=full Vitest suite, no test filter.
ui_test_counts: {"PASS":944,"FAIL":0,"SKIP":0}
The diff changes no Go test. The Go-only reader and canonical execution record below therefore report no Go-owned names; the four UI-owned tests above are the manual non-Go ownership account.

dashboard_serve: make dashboard-build-npm exit0; npm run preview -- --host 127.0.0.1 --strictPort --port 38767; index HTTP200 and both script/style assets HTTP200. Captured process group stopped; its disappearance independently checked. Result: /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/dashboard-preview-result.json.
docs_check: docs/reference/api.md, docs/guides/connected-clients.md and engdocs/architecture/api-control-plane.md describe startup503, Retry-After and city_starting versus the remaining404 cases. No new page, link, heading, TOML fence or diagram; docsync passed in the fresh unit phase.

## Build and fast lane

C6 command: gate-step-run.py -- isolated-test-run.sh --bead ga-2tjraf84 -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/c6-output.txt.
policy_lane: make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix"; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; each exit0.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback"; git diff --exit-code; each exit0.
dashboard_lane: make dashboard-ci BAZEL_FLAGS="--config=remote-exec --noremote_local_fallback"; git diff --exit-code; both exit0. dashboard-ci currently aliases dashboard-check and includes dist/client/lock drift tests. An additional uncached full verbose Vitest run supplies the owned names above.
All three fast-lane lanes ran before the primary suite, in independent fresh views through gate-base.sh run and isolated-test-run.sh.
LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.37 run_max_load=28.83 run_mean_load=24.29 run_readings=5 wait_first_load=16.53 wait_max_load=16.87 wait_mean_load=16.12 wait_readings=8 read_errors=0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=420 wait_timed_out=0 run_start_load=14.96 run_max_load=15.46 run_mean_load=15.46 run_readings=1 wait_first_load=31.69 wait_max_load=33.31 wait_mean_load=22.74 wait_readings=15 read_errors=0
known_red_precheck: check-routed-test-rows green on this merge tree; ga-1ptv4jey is stale, no failure attribution used.
Runtime wrapper: gascity is configured PASS-THROUGH; no isolation clone/env stripping claimed. Fresh-tree views omit ignored outputs. The wrapper pins bd v1.3.4 /7ef2fd05e, supplies noninteractive credentials and its marker tripwire. RBE definitions provisioned through rbe-local-rc.sh.

## Criterion 3

heavy_mode: none
test_cmd_scope: full-suite
test_exec_mode: remote-exec
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)
failure_attribution: none (zero failures)
waiver_ref: none (gascity has no waiver path)

Primary launch and flags, exit0:
```text
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-2tjraf84 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.plSWzK --base d7383109ee50730684a200c09bdc29118c9bc128 --bead-json /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
The unit leg ran make -k check (bazel test //... plus policy guards). Acceptance ran both full workflow target sets with --config=acceptance. Integration packages ran //test:integration_packages with --config=integration; full integration ran all17 shards of //test/integration:integration_test, excluding only the two latency tests measured in their dedicated clear-probe lane. No suite narrowing; delta shadow decision full/not-gate-pr.
BEP: unit434, acceptance25, integration-packages87, integration-full17 and integration-latency1 results, all freshly remote, zero cached results, retries or other strategies; phase windows valid. Split-strict owed because API assets changed: both workflow targets, all 30 fresh remote shards, verdict exit0.

Go-only kept-log reader output (counts cover top-level result lines, not unique names or Vitest cases):
```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/logs logs=578 logs_with_results=507
test_counts: PASS=163886 FAIL=0 SKIP=624
  (top-level result lines, column 0, summed over the 578 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+59 more)
diff_tests_executed: none (no diff-owned tests)
GATE_TEST_EVIDENCE_RESULT ok: the diff owns no test
```
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/logs

Native floor: 14/14 commands exit0, remote slot released before it. load={"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":13.99,"run_max_load":16.5,"run_mean_load":15.65,"run_readings":7,"wait_first_load":13.99,"wait_max_load":13.99,"wait_mean_load":13.99,"wait_readings":1,"read_errors":0}
```text
go test -tags integration -count=1 -v -run '^(TestCollectInputConvoyRootsAgreesWithTheFrozenReference|TestConvoyAutocloseAgreesWithTheFrozenReference|TestIsStaleCmdGCTestConfigPathKeepsLiveTempDirConfigSeenOnlyInItsOwnMountNamespace|TestIsStaleCmdGCTestConfigPathKeepsOwnerRootWhoseSentinelIsHeldInAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathKeepsSentinellessOwnerRootFromAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathReapsOwnerRootWhoseSentinelIsFree|TestIsStaleCmdGCTestConfigPathReapsSentinellessOwnerRootInThisPIDNamespaceOnlyWhenOwnerIsDead|TestIsStaleCmdGCTestConfigPathReapsTempDirConfigGoneInItsOwnMountNamespace|TestMoleculeAutocloseAgreesWithTheFrozenReference|TestReplay|TestSessionEventPumpLiveHerdr|TestSimCoverageGate|TestSweepStaleTmuxServers_KeepsServerWhoseRootExistsInItsOwnMountNamespace|TestSweepStaleTmuxServers_ReapsServerWhoseRootIsGoneInItsOwnMountNamespace)$' ./cmd/gc => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-0.log
go test -tags integration -count=1 -v -run '^(TestAttachedRigScopeShellToken|TestJsonlExportPushRetryDelayIsLocaleIndependent)$' ./examples/gastown => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-1.log
go test -tags integration -count=1 -v -run '^(TestMetadataEmptyStringClearContract|TestProbeVersionsAgainstHostBinaries)$' ./internal/beads => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-2.log
go test -tags integration -count=1 -v -run '^(TestPinnedBeadsModuleDirResolvesThisBuildsOwnCache)$' ./internal/beads/beadstest => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-3.log
go test -tags integration -count=1 -v -run '^(TestBrProviderConformance)$' ./internal/beads/exec => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-4.log
go test -tags integration -count=1 -v -run '^(TestCustomTypesCheck_ServerBackedStoreIgnoresAmbientEndpoint|TestCustomTypesCheck_TableDrift|TestCustomTypesCheck_TableDriftUsesTestOwnedDoltContext)$' ./internal/doctor => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-5.log
go test -tags integration -count=1 -v -run '^(TestActivityLive|TestHerdrConformance|TestProviderLive|TestProviderLiveClaudeKindPath|TestProviderLiveOccupantSwapKeepsLiveness|TestSessionEventsLive)$' ./internal/runtime/herdr => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-6.log
go test -tags integration -count=1 -v -run '^(TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors)$' ./internal/runtime/runtimetest => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-7.log
go test -tags integration -count=1 -v -run '^(TestGetKeyBinding_CapturesUserBinding|TestGetKeyBinding_SkipsGasTownBindings|TestIsGTBinding_DetectsGasTownBindings|TestSetBindings_PreserveFallbackOnRepeatedCalls)$' ./internal/runtime/tmux => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-8.log
go test -tags integration -count=1 -v -run '^(TestBdLatestSchemaVersionIsolatesHOMEFromSharedServerConfig|TestBdLatestSchemaVersionLeavesNothingInItsTempRoot|TestRealBdProvisionLeavesTheHostHomeAlone)$' ./test/acceptance/helpers => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-9.log
go test -tags integration -count=1 -v -run '^(TestStartDrift_SystemdManaged_RestartsToNewBuildID)$' ./test/integration => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-10.log
make test-fsys-darwin-compile => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-11.log
bash scripts/test-push-gate-lock.sh => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-12.log
bash scripts/test-local-concurrency.sh => exit0; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs/floor-13.log
```

skip_justification: 682 farm/native skip events, 319 unique sites, all NOT-OWNED. Every skip site/function is UNCHANGED with line_in_hunk=no; zero unparsed sites and raw-reason corrections. No Go test or shared Go test input changed, confirmed under all 6 gate tag sets across all 41 skipped packages. Existing Go lane/environment/setup guards do not execute the changed browser predicate; the full 944-case UI suite has zero skipped tests. No shared-test reach means no base comparisons owed. Every printed skip reason and its site proof are retained by pointer below.

## Required-CI account

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.plSWzK d7383109ee50730684a200c09bdc29118c9bc128 53e755c36ec906a630930eba42b0d376b85c3b72 fork; exit0; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting:
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit0; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/ci-required/runner-policy.log
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.plSWzK d7383109ee50730684a200c09bdc29118c9bc128 53e755c36ec906a630930eba42b0d376b85c3b72 fork; exit0; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/ci-required/closure.txt
credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | bash /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/accounting-windows.sh; all four workflow commands exit0; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/ci-required/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; separate Windows default/integration closure exit0, reach none; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/ci-required/windows-native-reach.json
windows_reach: none; separate windows-lane-test closure for both allowlists plus its direct herdr test, default+integration, Windows amd64 cgo0; exit0 for both. No Windows vet owed when reach is empty.
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.50 run_max_load=18.95 run_mean_load=17.76 run_readings=7 wait_first_load=14.50 wait_max_load=14.50 wait_mean_load=14.50 wait_readings=1 read_errors=0
Windows/macOS job commands, each exit0:
```text
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
(cd tools/nogo && GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...)
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Merge only when CI / required is green on the exact PR head AND windows-lane-test is success (or skipped solely because its own path filter is false; this job is every-PR). Publication PASS does not replace native Windows execution.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote","gate_base":"d7383109ee50730684a200c09bdc29118c9bc128","gate_head":"53e755c36ec906a630930eba42b0d376b85c3b72","admission":{"class":"remote","floor_gib":25.0,"free_gib":44.52544403076172,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"d7383109ee50730684a200c09bdc29118c9bc128","head":"53e755c36ec906a630930eba42b0d376b85c3b72","merge":"bfeb088a6039c329d81710d3ea544fa03c58a4b1","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"d4971c72880217fa1d3b50174937fa257a24ab6556c234e1368584cf582d7e1d"},"test_exec_bep":{"unit":{"results":434,"remote_executed":434,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches internal/api/dashboardspa/dist/assets/Activity-C8hs39xD.js","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1598.318},"farm_test_seconds":14984.297,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":77.26,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=46.09 load5=54.42 load15=32.26 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=9 max_load1=46.09 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 36.59 50.66 32.14 11/1316 57373"],"window":{"readings":9,"max_load1":"46.09","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":41130}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":13.99,"run_max_load":16.5,"run_mean_load":15.65,"run_readings":7,"wait_first_load":13.99,"wait_max_load":13.99,"wait_mean_load":13.99,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":96},"top_level_counts_by_reason_class":{"other":256,"environment-absence":49},"tests":{"elided_array":{"items":610,"bytes":218799}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":163886,"FAIL":0,"SKIP":624},"diff_tests_executed":"diff_tests_executed: none (no diff-owned tests)\nGATE_TEST_EVIDENCE_RESULT ok: the diff owns no test\n"}
```

## Retained proof pointers

Full execution.json retained: 6154 lines; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/execution.json; SHA256 a04540405cd1bf204ce3fd0ab6f32af92d435eab81bee5239399eda5092f971f.
Full native floor retained: 1082 lines; /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence/remote/floor-topup.json; SHA256 fc7f2d9faf4e8ba36d65567ccaa5091adfb83e48bf55702cd45a7bbc7822ccf1.
Full skip inventory retained: 5458 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/all-skip-inventory.json; SHA256 605daf1bd583993aa1d531b4a9b02710631f3ac4c30ccf47a96d2bc4251ff752.
Full not-owned skip proofs retained: 20473 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/not-owned-skip-evidence.json; SHA256 4be8300e13fccbe97930c7f85138a8ad06252d7905980de9df834ffd1d07405a.
Full skip site proofs retained: 14297 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/all-skip-site-proofs.json; SHA256 9359b9dc48ef8a6d91e66c2646829b73e9ecaf37a732e6a53611d884ced76f04.
Full shared-test closure proofs retained: 614 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/shared-test-import-closures.json; SHA256 1b345cf8cf2087c62ef2f2d285ff84942c12f643a2749e63fe36d896d62072a3.
Full UI ownership and named results retained: 33 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/ui-by-name.json; SHA256 b8e578eb5028d41d9dadb6a8d36c1eb4e66e4dd67116f66f784c59bec0a1cca8.
Full dashboard preview retained: 38 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/dashboard-preview-result.json; SHA256 a9d821b9dcc4550cb87c398c88f84821de79d73e3e5af525104ee4f205839b6a.
Full dashboard preview output retained: 13 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/dashboard-preview-output.txt; SHA256 b768a73ec0a8279d3dbc035ba1c09c5d617e74f8f8ce086f515f65ed92c04c82.
Full docs contract check retained: 11 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/docs-acceptance.json; SHA256 eb4ddaeb9ccc5688a700b4db81321d94367730c36b8d87247e4e2a57a07b2b5c.
Full backend contract source retained: 102 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/backend-starting-contract.txt; SHA256 5f6fcdf462cd2bce87520e0db2ea6a6386a75e85139c8e3404cb2679a8534d33.
Full CI trigger closure retained: 17 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/ci-required/closure.txt; SHA256 023759840c8b4b9f70cac9363fa3d5bc910f987a3184d6477e24f49ee6ae0070.
Full CI accounting retained: 39 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/ci-required/accounting.json; SHA256 ca7342e83b83efb3b09f9b67c5d74f9c3c5424b0fd3a1443dd0f019addf3de44.
Full Windows native reach retained: 307 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/ci-required/windows-native-reach.json; SHA256 1eeb7ecf38d05bbf5c26313a775f6ce8b88e8505095a428a92678b50046293f3.
Full Windows/macOS job output retained: 533 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/ci-required/windows-lane-output.txt; SHA256 1745d03520108ded59d0dbf705c36bfddb91ccdd7cf3766f4f42f1378b5d1935.
Full fast-lane output retained: 1355 lines; /var/tmp/gc-gate-ga-2tjraf84-20261208-35ivdj1/fastlane-output.txt; SHA256 dafb2c02cff4bef9453c055552d76a82f84a6263ca85e38234897970af8e4b52.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-2tjraf84.c3/evidence
