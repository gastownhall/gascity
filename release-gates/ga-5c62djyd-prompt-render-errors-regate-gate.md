# Prompt template render errors: same-PR re-gate

**Verdict:** **PASS**

Evaluated: 2026-12-09T00:15:30.068388+00:00

This clears publication to the existing PR. Merge still requires current-head CI / required and the deferred native Windows job.

- Deploy bead: ga-5c62djyd; build ga-cdpeb4oa; PASS review ga-a35jxeav.
- Reviewed/deploy source: `db15c8912454af496c57d341b72889e4a37852cb`; builder/ga-cdpeb4oa is provenance only.
- deploy_mode: remote; base_branch: main; push_remote: fork.
- Same-PR grant: mayor-stamped gc.publish_onto_pr=9185 / gc.publish_onto_bead=ga-dlano3jn; target deploy/ga-dlano3jn-gate. The read-only helper verified its actual fork repository, exact head and non-queued state before this gate.
- gate_head: db15c8912454af496c57d341b72889e4a37852cb; gate_base: fb4971f9dd34608bfb039970d6777861169ffb20; gate_base_kind: current-tip.
- merge_state: clean (origin/main@fb4971f9dd34608bfb039970d6777861169ffb20); merge_validation: scratch f2d82bc07b8466e796ee134ecfb4558f8821787e built and tested under the merge-time guarantee.
- Evidence root: /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1; primary run: /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3.
- Already-merged preflight: own PR9185 OPEN at c962d080dc88da332515059e5c2015e51cc0b9bc, no merge commit; only self engagement. Aging check clean at10days. Round cap proceed round1. No rebase or source rewrite.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Exact source db15c8912454af496c57d341b72889e4a37852cb has style/security/spec PASS on ga-a35jxeav. The refresh resolution uses the selected implicit-agent prompt; no carryover substitution is used here. |
| 2 | Acceptance criteria met | PASS | Read-but-unrenderable prompts refuse session resolution; typed read error preserves the unreadable-file beacon fallback and error identity. All3 owned tests and8 preserved/implicit-prompt acceptance roots PASS by name. PM formally descoped changing non-strict prime behavior. |
| 3 | Full-scope tests and required CI | PASS | Complete fresh remote unit, acceptance, integration-package, full-integration and measured-latency phases; required split-strict and native floor pass. Zero failures;6 required CI LEAF jobs accounted below. |
| 4 | No unresolved HIGH finding | PASS | Exact-head reviewer found no blocker, major or minor security finding. Source changes no dependency manifest, API, credential or shell construction. |
| 5 | Final branch clean | PASS | Source/merge tree clean; policy, BUILD and generated-client/dist drift checks pass. Publication adds only this record and verifies the committed branch clean before push. |
| 6 | Merge state and build/vet valid | PASS | Clean merge at pinned base; bazel build --config=remote-exec --noremote_local_fallback //... and policy/nogo exit0. |
| 7 | Single feature theme | PASS | Six paths: prompt error discrimination/resolution, two regression test files, BUILD wiring and original release evidence. All belong to this same prompt-render-error feature. |

## Acceptance and limits

PromptRenderResult.Err already existed for parse/execute errors. The new private promptTemplateReadError preserves Error/Unwrap and errors.Is; errors.As distinguishes unreadable input without matching strings. resolveTemplate calls renderPromptWithMeta and refuses every non-read rendering error using the actual selected promptTemplate, including builtin implicit-agent prompts. renderPrompt retains its string signature and compatibility behavior.

Non-strict gc prime keeps raw-body stdout, exit0 and a loud stderr diagnostic. Replacing it with a generic worker prompt was formally DESCOPED, not delivered: PM ruling ga-3431hubq, opened live and retained as pm-ruling.json. Strict prime already rejects parse/execute failures. The new working-pool regression does not prove that every idle-session lifecycle behavior changed; the original legacy/v2 idle-session caveat remains a limitation, not a waived criterion.

Acceptance roots read from the fresh full-run logs (only the3 canonical tool-derived rows are diff-owned):
```text
TestReconcileSessionBeads_BrokenPromptTemplateKeepsWorkingPoolSession PASS (2 result lines)
TestRenderPromptWithMetaReadErrorIsTyped PASS (2 result lines)
TestResolveTemplatePromptRenderFailure PASS (2 result lines)
TestDoPrimeStrictTemplateParseErrorFails PASS (2 result lines)
TestDoPrimeStrictTemplateExecuteErrorFails PASS (2 result lines)
TestDoPrimeBrokenTemplateWithoutStrictFallsBackToRawText PASS (2 result lines)
TestResolveSessionTemplate_MissingDeclaredPromptIsNotSilent PASS (2 result lines)
TestRenderPromptWithMeta_ErrReportsFallbacks PASS (2 result lines)
TestReconcileSessionBeads_UnresolvedNamedSessionTemplateIsNoConfigDrift PASS (2 result lines)
TestRenderPrompt_DeclaredButMissingTemplateWarnsToStderr PASS (2 result lines)
TestResolveTemplateImplicitAgentStartsWithSelectedWorkerPrompt PASS (2 result lines)
```

## Build and fast lane

C6: gate-step-run.py -- isolated-test-run.sh --bead ga-5c62djyd -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/c6-output.txt.
policy_lane: make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix"; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; all exit0.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback" then git diff --exit-code; exit0.
dashboard_lane: make dashboard-ci BAZEL_FLAGS="--config=remote-exec --noremote_local_fallback" then git diff --exit-code; exit0. This aliases dashboard-check and covers generated client/dist/lock drift. The source has no API/dashboard change; no new manual preview is claimed.
All three fast-lane lanes ran before the suite, each in its own fresh view through gate-base.sh run and isolated-test-run.sh. The suite tree was not written by an installer or drift check.
LOAD_GATE_SUMMARY threshold=15 waited_seconds=180 wait_timed_out=0 run_start_load=14.47 run_max_load=15.92 run_mean_load=14.34 run_readings=5 wait_first_load=16.96 wait_max_load=16.96 wait_mean_load=15.59 wait_readings=7 read_errors=0
known_red_precheck: check-routed-test-rows green on this merged tree; no failure attribution used.
Runtime wrapper selected gascity PASS-THROUGH, not an isolation clone. Fresh-tree views discard ignored outputs. Pinned bd, noninteractive credentials and the wrapper tripwire remain enabled; RBE rc provisioned through rbe-local-rc.sh.

## Criterion3

heavy_mode: none
test_cmd_scope: full-suite
test_exec_mode: remote-exec
ci_lane_run: n/a (no CI configuration changed)
platform_lane_log: n/a (no Windows-tagged owned test)
failure_attribution: none (zero failed tests)
waiver_ref: none (gascity has no waiver path)

Primary launch and exact full-scope commands, exit0:
```text
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-5c62djyd GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.PQ64sP --base fb4971f9dd34608bfb039970d6777861169ffb20 --bead-json /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
Unit ran make -k check including bazel test //... and shell guards. Acceptance ran both complete target sets; integration packages ran the whole integration target set; full integration ran all shards except the two official latency tests, which ran in their separate clear-probe leg. Delta shadow did not narrow this gate. Fresh remote BEP evidence (no cached test credit, no retries/other strategies, valid phase windows):
```json
{"unit":{"results":434,"remote_executed":434,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
```
split_strict: {"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1538.888}

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/logs logs=578 logs_with_results=507
test_counts: PASS=163914 FAIL=0 SKIP=624
  (top-level result lines, column 0, summed over the 578 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+59 more)
diff_tests_executed:
  TestReconcileSessionBeads_BrokenPromptTemplateKeepsWorkingPoolSession PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-d9e667428f972d067bd3.log)
  TestRenderPromptWithMetaReadErrorIsTyped PASS (integration-packages-9326181a736eb30b71ca.log, unit-752a0bf25b15b465517a.log)
  TestResolveTemplatePromptRenderFailure PASS (integration-packages-12697e2ea0d32c278115.log, unit-fd986cf5bab8709b8d45.log)
GATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name
```
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/logs

Native floor complete: 14 commands, all exit0; remote slot released before native work as the canonical record states.
```text
go test -tags integration -count=1 -v -run '^(TestCollectInputConvoyRootsAgreesWithTheFrozenReference|TestConvoyAutocloseAgreesWithTheFrozenReference|TestIsStaleCmdGCTestConfigPathKeepsLiveTempDirConfigSeenOnlyInItsOwnMountNamespace|TestIsStaleCmdGCTestConfigPathKeepsOwnerRootWhoseSentinelIsHeldInAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathKeepsSentinellessOwnerRootFromAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathReapsOwnerRootWhoseSentinelIsFree|TestIsStaleCmdGCTestConfigPathReapsSentinellessOwnerRootInThisPIDNamespaceOnlyWhenOwnerIsDead|TestIsStaleCmdGCTestConfigPathReapsTempDirConfigGoneInItsOwnMountNamespace|TestMoleculeAutocloseAgreesWithTheFrozenReference|TestReplay|TestSessionEventPumpLiveHerdr|TestSimCoverageGate|TestSweepStaleTmuxServers_KeepsServerWhoseRootExistsInItsOwnMountNamespace|TestSweepStaleTmuxServers_ReapsServerWhoseRootIsGoneInItsOwnMountNamespace)$' ./cmd/gc => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-0.log
go test -tags integration -count=1 -v -run '^(TestAttachedRigScopeShellToken|TestJsonlExportPushRetryDelayIsLocaleIndependent)$' ./examples/gastown => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-1.log
go test -tags integration -count=1 -v -run '^(TestMetadataEmptyStringClearContract|TestProbeVersionsAgainstHostBinaries)$' ./internal/beads => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-2.log
go test -tags integration -count=1 -v -run '^(TestPinnedBeadsModuleDirResolvesThisBuildsOwnCache)$' ./internal/beads/beadstest => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-3.log
go test -tags integration -count=1 -v -run '^(TestBrProviderConformance)$' ./internal/beads/exec => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-4.log
go test -tags integration -count=1 -v -run '^(TestCustomTypesCheck_ServerBackedStoreIgnoresAmbientEndpoint|TestCustomTypesCheck_TableDrift|TestCustomTypesCheck_TableDriftUsesTestOwnedDoltContext)$' ./internal/doctor => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-5.log
go test -tags integration -count=1 -v -run '^(TestActivityLive|TestHerdrConformance|TestProviderLive|TestProviderLiveClaudeKindPath|TestProviderLiveOccupantSwapKeepsLiveness|TestSessionEventsLive)$' ./internal/runtime/herdr => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-6.log
go test -tags integration -count=1 -v -run '^(TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors)$' ./internal/runtime/runtimetest => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-7.log
go test -tags integration -count=1 -v -run '^(TestGetKeyBinding_CapturesUserBinding|TestGetKeyBinding_SkipsGasTownBindings|TestIsGTBinding_DetectsGasTownBindings|TestSetBindings_PreserveFallbackOnRepeatedCalls)$' ./internal/runtime/tmux => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-8.log
go test -tags integration -count=1 -v -run '^(TestBdLatestSchemaVersionIsolatesHOMEFromSharedServerConfig|TestBdLatestSchemaVersionLeavesNothingInItsTempRoot|TestRealBdProvisionLeavesTheHostHomeAlone)$' ./test/acceptance/helpers => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-9.log
go test -tags integration -count=1 -v -run '^(TestStartDrift_SystemdManaged_RestartsToNewBuildID)$' ./test/integration => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-10.log
make test-fsys-darwin-compile => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-11.log
bash scripts/test-push-gate-lock.sh => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-12.log
bash scripts/test-local-concurrency.sh => exit0; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs/floor-13.log
```

Native-floor load:
```text
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 10.2
run_max_load: 15.13
run_mean_load: 13.58
run_readings: 8
wait_first_load: 10.2
wait_max_load: 10.2
wait_mean_load: 10.2
wait_readings: 1
read_errors: 0
```

skip_justification: 682 farm/native skip events at319 unique sites,0 diff-owned skips. Each site/function is UNCHANGED with line_in_hunk=no. Tool-derived ownership lists3 added roots and no shared/helper hunks; all three roots PASS by name. Six tag-set import-closure proofs for every skipped package show no shared-test reach, so no base comparison is owed. Per-event reasons and explanations are retained in the proof file. The changed renderer/resolver does not decide these existing pre-render lane, environment, capability and store-fixture guards; the crew-template fixture guard directly reads a fixture before rendering, and prime-hook slow guards run before prompt setup. SKIPs are not credited as PASS.

## Required CI account

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.PQ64sP fb4971f9dd34608bfb039970d6777861169ffb20 db15c8912454af496c57d341b72889e4a37852cb fork; exit0; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting:
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/ci-required/runner-policy-verified.out python3 .github/workflows/scripts/runner_policy.py; exit0; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/ci-required/runner-policy-output.txt
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.PQ64sP fb4971f9dd34608bfb039970d6777861169ffb20 db15c8912454af496c57d341b72889e4a37852cb fork; exit0; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/ci-required/closure.txt
credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | bash /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/accounting-windows.sh; all4 workflow commands exit0; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/ci-required/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; both native-test root lists plus direct herdr, Windows default/integration closure exit0, reach none; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/ci-required/windows-native-reach.json
windows_reach: none; separate native Windows closure over both test allowlists plus direct herdr, default/integration tags, Windows amd64 cgo0. This is a reach proof, not execution of the deferred runtime job.
Windows/macOS job commands, each exit0:
```text
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
(cd tools/nogo && GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...)
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```
runner-policy-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.95 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.95 wait_max_load=14.95 wait_mean_load=14.95 wait_readings=1 read_errors=0
windows-lane-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=150 wait_timed_out=0 run_start_load=14.71 run_max_load=25.47 run_mean_load=21.55 run_readings=8 wait_first_load=18.00 wait_max_load=18.00 wait_mean_load=16.74 wait_readings=6 read_errors=0
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Merge only when CI / required is green and windows-lane-test succeeds on the current PR head (or skips solely on its own false path filter). This PASS authorizes publication only.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote","gate_base":"fb4971f9dd34608bfb039970d6777861169ffb20","gate_head":"db15c8912454af496c57d341b72889e4a37852cb","admission":{"class":"remote","floor_gib":25.0,"free_gib":43.62310791015625,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"fb4971f9dd34608bfb039970d6777861169ffb20","head":"db15c8912454af496c57d341b72889e4a37852cb","merge":"f2d82bc07b8466e796ee134ecfb4558f8821787e","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"a0ad17f6a3f613d18bafbdd2569e659e99337001fee34f88e96f08ee074c9de6"},"test_exec_bep":{"unit":{"results":434,"remote_executed":434,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1538.888},"farm_test_seconds":13162.661,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":74.129,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=31.18 load5=24.00 load15=13.44 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=9 max_load1=31.18 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 20.50 22.09 13.14 13/1136 57420"],"window":{"readings":9,"max_load1":"31.18","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":42569}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":10.2,"run_max_load":15.13,"run_mean_load":13.58,"run_readings":8,"wait_first_load":10.2,"wait_max_load":10.2,"wait_mean_load":10.2,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":96},"top_level_counts_by_reason_class":{"other":256,"environment-absence":49},"tests":{"elided_array":{"items":610,"bytes":226133}}},"test_cmd":{"elided_array":{"items":5,"bytes":2058}},"test_counts":{"PASS":163914,"FAIL":0,"SKIP":624},"diff_tests_executed":"diff_tests_executed:\n  TestReconcileSessionBeads_BrokenPromptTemplateKeepsWorkingPoolSession PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-d9e667428f972d067bd3.log)\n  TestRenderPromptWithMetaReadErrorIsTyped PASS (integration-packages-9326181a736eb30b71ca.log, unit-752a0bf25b15b465517a.log)\n  TestResolveTemplatePromptRenderFailure PASS (integration-packages-12697e2ea0d32c278115.log, unit-fd986cf5bab8709b8d45.log)\nGATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name\n"}
```

## Retained proof pointers

Full canonical execution retained: 6154 lines; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/execution.json; SHA256 45f4cdc0db942fd7d73bda52697b5f979183f7aa4703e4f4db37657833f638de.
Full native floor retained: 1082 lines; /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence/remote/floor-topup.json; SHA256 9946fe98d3c9fe30afb74f18f811aa2c66bd1a623a4948b1a47dddbe9ca1372a.
Full full-run named reader retained: 9 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/by-name-reread.txt; SHA256 91cd9cfdba52541e16d07d9615224a5f00221d09023e4e3922ba332694966785.
Full acceptance roots retained: 164 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/acceptance-by-name.json; SHA256 0e702736f41140201c3b581a6f30b7c3bf3181a10e1b4e945bef904e23764677.
Full PM descope ruling retained: 68 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/pm-ruling.json; SHA256 2f8b25bb89b2ae86833d8c029df801455cf8a4355f803bd69521b9a701d1670f.
Full exact-head review retained: 90 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/review.json; SHA256 e38924819068b0be58e5a9d7c1b5bea812e5b10e1ce77bdea108ff29d8a5851c.
Full skip inventory retained: 5458 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/all-skip-inventory.json; SHA256 252e880e4871a411e563f92339e63aafed22d2c9a2a0981ed6dfefda9a3fa002.
Full skip proofs retained: 20473 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/not-owned-skip-evidence.json; SHA256 900fa156dc2064059aeedc00539a0416f9bb42cb4fb3fb15268eeffb590e6577.
Full site proofs retained: 14297 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/all-skip-site-proofs.json; SHA256 3531338d99d045a9818f135e28fb21a43f03052c6c58bb3903a66121ac06e7ea.
Full shared closures retained: 614 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/shared-test-import-closures.json; SHA256 bdded4f0d7314ac448182fc517f348cf0140ce93864a024617ec7a1c8bfba99f.
Full fast lane retained: 288 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/fastlane-output.txt; SHA256 860eedfd609fc21b3c422da1f0ddc8b78cc0bf4347f57b6e5d45a1007d38bd2d.
Full same-PR publication preflight retained: 1 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/same-pr-preflight.txt; SHA256 5eec6f5fc8c35f1fd44063743bc7bc675afc2ebc0a25aadfb768d64b145b9018.
Full CI trigger closure retained: 17 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/ci-required/closure.txt; SHA256 922ae6a41e9f4e99d633a4b807af8233b047f9892457aed2cb61e35c1915263d.
Full CI account retained: 39 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/ci-required/accounting.json; SHA256 3339b321cdf067b538e22e78641504826ee4b80955043b32a1a64e831b02589f.
Full native Windows reach retained: 283 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/ci-required/windows-native-reach.json; SHA256 af93ba189eebcd85871a0769b4c6d2c4e5b59813f28fc51287c3d6204171f490.
Full Windows/macOS job retained: 533 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/ci-required/windows-lane-output.txt; SHA256 a1508e3d01a8a746c4e3f8ebe2668c879ed66878841c09a461ec73266b6f1bf2.
Full runner-policy job retained: 11 lines; /var/tmp/gc-gate-ga-5c62djyd-20261208-35ivdj1/ci-required/runner-policy-output.txt; SHA256 73fab13a71a28113c99e611c4e2f079abc8a26869138e1852e79b98ed9d358c9.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-5c62djyd.c3/evidence
