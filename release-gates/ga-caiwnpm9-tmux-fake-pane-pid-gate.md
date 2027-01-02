# Release gate: safe fake pane PID in the tmux startup test

**Verdict:** **PASS**

bead: ga-caiwnpm9; review: ga-29qtmdfk; repair tracker: ga-07c8r3ff.
evaluated_at: 2027-01-01T06:02:54.350347+00:00
deploy_mode: remote; base_ref: origin/main; push_remote: origin (gc.needs_mac=yes).
reviewed_commit: 29a4653c1beb85da7dd706d44e7ff2cce893b87a
gate_base: 920375bbb5a26afd35d380bd41b63fc9c32e16e2
gate_head: 29a4653c1beb85da7dd706d44e7ff2cce893b87a
merge_head: fd1c23cbcdab594b48b7b47a4a6227acc1013482
gate_base_kind: current-tip
merge_state: clean (origin/main@920375bbb5a2)
merge_validation: the clean merged tree was built and vetted, then independently tested; merge authority must validate the eventual merge result.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Closed review ga-29qtmdfk records verdict: pass and binds exactly the reviewed commit above. No carryover or reviewer-added commit. |
| 2 | Acceptance | PASS | The fake pane uses noPaneProcess; the test checks paneProcessState before the real discard. The edited regression passes independently in unit and integration logs. Cause and regression proof are recorded on ga-07c8r3ff and ga-29qtmdfk; native Mac verification is required in the PR before merge. |
| 3 | Tests and required jobs | PASS | Full uncached remote suite and native floor passed; changed test PASS by name; all six required leaf jobs accounted below. Skip account includes source-site and pinned-base measurements. |
| 4 | Unresolved HIGH findings | PASS | 0. Reviewer security, spec and style findings read; the fakeAgentPaneRow default concern is explicitly nonblocking and outside this scoped repair. |
| 5 | Clean feature checkout | PASS | git status --porcelain --untracked-files=all exited 0 with empty output before this evidence file was created; merge scratch also clean. |
| 6 | Merge state and build | PASS | Clean merge at the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... exited 0, with nogo validation. |
| 7 | One feature theme | PASS | One commit, internal/runtime/tmux/startup_test.go only, +12/-2: remove an unintended real-process signal from a fake-pane unit test. |

The gate authorizes PR opening. It does not authorize merging. ga-07c8r3ff stays open until the repair lands; the mayor owns that tracker close.
criteria_source: release-gate-criteria.md.tmpl and the molecule instructions; docs/PROJECT_MANIFEST.md is absent in the pinned checkout.
preflight: gh api repos/gastownhall/gascity/commits/29a4653c1beb85da7dd706d44e7ff2cce893b87a/pulls exited 0 and returned []; no existing target PR.
post_merge_criteria: none declared; native Mac CI is a pre-merge requirement, not a post-merge observation.

## Independent suite evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=177674 FAIL=0 SKIP=629
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/logs
suite_driver: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence --key f0bb25e37b695d1274028d1b48a2709cbb47b61d -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-caiwnpm9 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-caiwnpm9.ooven2 --base 920375bbb5a26afd35d380bd41b63fc9c32e16e2 --bead-json /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence; terminal exit 0.
independent_reader: python3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-test-evidence-lane.py --bead-json /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/bead.json --logs /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/logs --owned /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/diff-owned.txt; exit 0.
diff_owned_evidence: /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/diff-owned-explain.txt
diff_tests_executed:
  TestStartOpsSendKeysDiscardsPartialStartupOnFreshStart PASS (integration-packages-15c091b746137e5c2921.log, unit-17bc9a08b1b88a1c7bbf.log)
waiver_ref: none; failure_attribution: none; policy_attribution: none.
platform_lane_log: n/a (no Windows-tagged diff-owned test).
external_lane: n/a (launch bead has none; independent and launch readers both have no external_lane lines).
heavy_mode: none; heavy_units: n/a; coverage_check: n/a (ordinary full suite).
split_strict: not-required; no storage path glob touched.
fallback_reason: none
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
admission: {"class":"remote","floor_gib":25.0,"free_gib":228.33347702026367,"waited_seconds":0.002,"cap":2}
farm_test_seconds: 13419.651
test_exec_bep: {"unit":{"results":454,"remote_executed":454,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
owned_topup: [] (owned test already passed in the suite).
floor_topup: complete=true, 14/14 steps exited 0; remote_slot released before native floor.
latency_leg: clear-probe attempt 1; TestGcBdLatencyBudget PASS; TestGcSeatHookLatencyBudget PASS; neither ran in integration-full.
delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"920375bbb5a26afd35d380bd41b63fc9c32e16e2","head":"29a4653c1beb85da7dd706d44e7ff2cce893b87a","merge":"fd1c23cbcdab594b48b7b47a4a6227acc1013482","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"eedf8306d993f1e6bfcebacb550a098cb3891f313c64f7d0c23200a6a8821f7d"}

Each phase below exited test_rc=0 and predicate_rc=0. All 594 result actions executed remotely, without cached test results, retries, another execution strategy, or a phase-window error.

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
phase_command: unit bazel test --startup_time=56 --command_wait_time=0 --binary_path=/home/jaword/.cache/bazelisk/downloads/sha256/7f775b54bbec487efaf0f49ccda1d2ed02cd34f582edfdd6aeeec76e39ef585c/bin/bazel --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/unit.bep.json --keep_going //...; test exit 0; predicate exit 0.
phase_command: acceptance bazel test --startup_time=21 --command_wait_time=0 --binary_path=/home/jaword/.cache/bazelisk/downloads/sha256/7f775b54bbec487efaf0f49ccda1d2ed02cd34f582edfdd6aeeec76e39ef585c/bin/bazel --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/acceptance.bep.json --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests; test exit 0; predicate exit 0.
phase_command: integration-packages bazel test --startup_time=72 --command_wait_time=0 --binary_path=/home/jaword/.cache/bazelisk/downloads/sha256/7f775b54bbec487efaf0f49ccda1d2ed02cd34f582edfdd6aeeec76e39ef585c/bin/bazel --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/integration-packages.bep.json --config=integration //test:integration_packages; test exit 0; predicate exit 0.
phase_command: integration-full bazel test --startup_time=134 --command_wait_time=0 --binary_path=/home/jaword/.cache/bazelisk/downloads/sha256/7f775b54bbec487efaf0f49ccda1d2ed02cd34f582edfdd6aeeec76e39ef585c/bin/bazel --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/integration-full.bep.json --config=integration --test_arg=-test.v '--test_arg=-test.skip=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$' //test/integration:integration_test; test exit 0; predicate exit 0.
phase_command: integration-latency bazel test --startup_time=40 --command_wait_time=0 --binary_path=/home/jaword/.cache/bazelisk/downloads/sha256/7f775b54bbec487efaf0f49ccda1d2ed02cd34f582edfdd6aeeec76e39ef585c/bin/bazel --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/integration-latency.bep.json --config=integration --test_arg=-test.v '--test_filter=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$' --test_sharding_strategy=disabled //test/integration:integration_test; test exit 0; predicate exit 0 (latency --run_under text is retained in the exact argv pointer below).
unit_entrypoint: env -u MAKEFLAGS -u GNUMAKEFLAGS -u MFLAGS -u MAKELEVEL -u MAKEOVERRIDES -u MAKEFILES LANGUAGE=C make -k check; exit 0 (shell guards and full Bazel unit target).
GATE_PHASE phase=unit test_rc=0 predicate_rc=0 start_ms=1798774620303 end_ms=1798774819968
GATE_PHASE phase=acceptance test_rc=0 predicate_rc=0 start_ms=1798774821881 end_ms=1798774946451
GATE_PHASE phase=integration-packages test_rc=0 predicate_rc=0 start_ms=1798774948367 end_ms=1798775182941
GATE_PHASE phase=integration-full test_rc=0 predicate_rc=0 start_ms=1798775209211 end_ms=1798775566271
GATE_PHASE phase=integration-latency test_rc=0 predicate_rc=0 start_ms=1798775574042 end_ms=1798775647148

## Fast checks and native floor

format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; exit 0 (cached formatting evidence, separate from uncached suite).
policy_lane: make lint with NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; exit 0.
drift_lane: make bazel-sync (BAZEL_FLAGS=--config=remote-exec), then git diff --exit-code; exit 0.
Each fast lane ran in its own fresh view of merge_head; retained receipts include FRESH_TREE_RECORD.
ci_lane_run: n/a (no CI configuration changed).
load_threshold: 15; load_waited_seconds: 600; load_wait_timed_out: 1
run_start_load: 86.41; run_max_load: 89.92; run_mean_load: 81.68; run_readings: 20
These one-line load fields describe the native floor. The remote suite used farm admission; a bounded native wait timing out is recorded and is not itself a failed test.

format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1804 wait_timed_out=1 run_start_load=76.51 run_max_load=75.87 run_mean_load=75.87 run_readings=1 wait_first_load=69.96 wait_max_load=98.02 wait_mean_load=58.08 wait_readings=181 read_errors=0
policy-prescribed: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1806 wait_timed_out=1 run_start_load=65.55 run_max_load=77.05 run_mean_load=73.18 run_readings=9 wait_first_load=74.52 wait_max_load=129.21 wait_mean_load=102.47 wait_readings=181 read_errors=0
drift-prescribed: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1804 wait_timed_out=1 run_start_load=95.02 run_max_load=94.87 run_mean_load=94.21 run_readings=3 wait_first_load=76.40 wait_max_load=107.34 wait_mean_load=80.26 wait_readings=181 read_errors=0
required_windows_cross_compile: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=38.81 run_max_load=66.44 run_mean_load=56.16 run_readings=17 wait_first_load=73.81 wait_max_load=90.52 wait_mean_load=71.55 wait_readings=61 read_errors=0
pinned_base_skip_measurement: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=60.71 run_max_load=85.10 run_mean_load=76.74 run_readings=4 wait_first_load=73.52 wait_max_load=83.26 wait_mean_load=67.31 wait_readings=61 read_errors=0
test_bd: GASCITY_TEST_BD version=v1.5.1 bin=/home/jaword/.local/bd-versions/v1.5.1/bd reports='bd version 1.5.1 (cdca88866: HEAD@cdca88866aa1)' ref_check=match:cdca88866 origin=preexisting pin_source=/var/tmp/gc-merge-validate.ga-caiwnpm9.ooven2/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'

| Native floor command | Exit |
|---|---|
| `go test -tags integration -count=1 -v -run '^(TestCollectInputConvoyRootsAgreesWithTheFrozenReference\|TestConvoyAutocloseAgreesWithTheFrozenReference\|TestIsStaleCmdGCTestConfigPathKeepsLiveTempDirConfigSeenOnlyInItsOwnMountNamespace\|TestIsStaleCmdGCTestConfigPathKeepsOwnerRootWhoseSentinelIsHeldInAnotherPIDNamespace\|TestIsStaleCmdGCTestConfigPathKeepsSentinellessOwnerRootFromAnotherPIDNamespace\|TestIsStaleCmdGCTestConfigPathReapsOwnerRootWhoseSentinelIsFree\|TestIsStaleCmdGCTestConfigPathReapsSentinellessOwnerRootInThisPIDNamespaceOnlyWhenOwnerIsDead\|TestIsStaleCmdGCTestConfigPathReapsTempDirConfigGoneInItsOwnMountNamespace\|TestMoleculeAutocloseAgreesWithTheFrozenReference\|TestReplay\|TestSessionEventPumpLiveHerdr\|TestSimCoverageGate\|TestSweepStaleTmuxServers_KeepsServerWhoseRootExistsInItsOwnMountNamespace\|TestSweepStaleTmuxServers_ReapsServerWhoseRootIsGoneInItsOwnMountNamespace)$' ./cmd/gc` | 0 |
| `go test -tags integration -count=1 -v -run '^(TestAttachedRigScopeShellToken\|TestJsonlExportPushRetryDelayIsLocaleIndependent)$' ./examples/gastown` | 0 |
| `go test -tags integration -count=1 -v -run '^(TestMetadataEmptyStringClearContract\|TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors\|TestProbeVersionsAgainstHostBinaries)$' ./internal/beads` | 0 |
| `go test -tags integration -count=1 -v -run '^(TestPinnedBeadsModuleDirResolvesThisBuildsOwnCache)$' ./internal/beads/beadstest` | 0 |
| `go test -tags integration -count=1 -v -run '^(TestBrProviderConformance)$' ./internal/beads/exec` | 0 |
| `go test -tags integration -count=1 -v -run '^(TestCustomTypesCheck_ServerBackedStoreIgnoresAmbientEndpoint\|TestCustomTypesCheck_TableDrift\|TestCustomTypesCheck_TableDriftUsesTestOwnedDoltContext)$' ./internal/doctor` | 0 |
| `go test -tags integration -count=1 -v -run '^(TestActivityLive\|TestHerdrConformance\|TestProviderLive\|TestProviderLiveClaudeKindPath\|TestProviderLiveOccupantSwapKeepsLiveness\|TestSessionEventsLive\|TestShellIsolationLiveHerdr)$' ./internal/runtime/herdr` | 0 |
| `go test -tags integration -count=1 -v -run '^(TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors)$' ./internal/runtime/runtimetest` | 0 |
| `go test -tags integration -count=1 -v -run '^(TestGetKeyBinding_CapturesUserBinding\|TestGetKeyBinding_SkipsGasTownBindings\|TestIsGTBinding_DetectsGasTownBindings\|TestSetBindings_PreserveFallbackOnRepeatedCalls)$' ./internal/runtime/tmux` | 0 |
| `go test -tags integration -count=1 -v -run '^(TestBdLatestSchemaVersionIsolatesHOMEFromSharedServerConfig\|TestBdLatestSchemaVersionLeavesNothingInItsTempRoot\|TestRealBdProvisionLeavesTheHostHomeAlone)$' ./test/acceptance/helpers` | 0 |
| `go test -tags integration -count=1 -v -run '^(TestStartDrift_SystemdManaged_RestartsToNewBuildID)$' ./test/integration` | 0 |
| `make test-fsys-darwin-compile` | 0 |
| `bash scripts/test-push-gate-lock.sh` | 0 |
| `bash scripts/test-local-concurrency.sh` | 0 |

## Skip account

skip_justification: no owned test skipped. The retained account covers 687 skip events (613 farm inventory rows and 74 native-floor rows, including subtests), with 319 unique source sites: all line_in_hunk=no and UNCHANGED. The suite total of 629 counts top-level results per log; it is a different denominator.
not_owned_skip_evidence: the per-event source site, printed reason, reach proof and base account are retained in proof/skip-account-final.json.
The only shared hunk is partialPasteExecutor.execute in internal/runtime/tmux/startup_test.go. It is absent from other packages test binaries. The skipped tmux tests use other fakes or real tmux; the named base measurements below additionally reproduce each skip under its own unit, integration or native-floor context.

COMPARE pre-existing   TestProcessSnapshotPSArgsRejectsLinuxSyntaxOnDarwin  head=state_cache_test.go:929  the base run SKIPs it for the same reason  reason="Darwin-specific syntax guard"
COMPARE pre-existing   TestPokeActivityRealTmux  head=activity_poke_integration_test.go:21  the base run SKIPs it for the same reason  reason="set GC_TMUX_INTEGRATION=1 to run this real-tmux dogfood (spins a throwaway tmux server)"
COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

COMPARE pre-existing   TestNudgeConfirmBusyRenderLag  head=nudge_confirm_lag_integration_test.go:36  the base run SKIPs it for the same reason  reason="set GC_TMUX_INTEGRATION=1 to run this real-tmux reproduction (spins a throwaway tmux serv…"
COMPARE pre-existing   TestIsGTBinding_DetectsGasTownBindings  head=tmux_test.go:3793  the base run SKIPs it for the same reason  reason="not inside tmux — need server for bind-key"
COMPARE pre-existing   TestTmuxStopContract/StopContract_UnreachableRuntimeIsError  head=contracts.go:81  the base run SKIPs it for the same reason  reason="no unreachable-provider fixture"
COMPARE pre-existing   TestNudgePokeRealTmux  head=nudge_poke_integration_test.go:27  the base run SKIPs it for the same reason  reason="set GC_TMUX_INTEGRATION=1 to run this real-tmux dogfood (spins a throwaway tmux server)"
COMPARE pre-existing   TestProcessSnapshotPSArgsRejectsLinuxSyntaxOnDarwin  head=state_cache_test.go:929  the base run SKIPs it for the same reason  reason="Darwin-specific syntax guard"
COMPARE pre-existing   TestCleanupOrphanedSessions  head=tmux_test.go:1717  the base run SKIPs it for the same reason  reason="Skipping: GT_TEST_ALLOW_CLEANUP_TEST=1 required (this test kills sessions)"
COMPARE pre-existing   TestGetKeyBinding_SkipsGasTownBindings  head=tmux_test.go:3741  the base run SKIPs it for the same reason  reason="not inside tmux — need server for bind-key"
COMPARE pre-existing   TestNudgeRecoversStagedDraftSwallowedByPasteIngest  head=nudge_staged_draft_integration_test.go:26  the base run SKIPs it for the same reason  reason="set GC_TMUX_INTEGRATION=1 to run this real-tmux reproduction (spins a throwaway tmux serv…"
COMPARE pre-existing   TestCleanupOrphanedSessions_NoSessions  head=tmux_test.go:1815  the base run SKIPs it for the same reason  reason="Skipping: GT_TEST_ALLOW_CLEANUP_TEST=1 required (this test kills sessions)"
COMPARE pre-existing   TestGetKeyBinding_CapturesUserBinding  head=tmux_test.go:3767  the base run SKIPs it for the same reason  reason="not inside tmux — need server for bind-key"
COMPARE pre-existing   TestPokeActivityRealTmux  head=activity_poke_integration_test.go:21  the base run SKIPs it for the same reason  reason="set GC_TMUX_INTEGRATION=1 to run this real-tmux dogfood (spins a throwaway tmux server)"
COMPARE pre-existing   TestNudgeConfirmBudgetThreshold  head=nudge_confirm_lag_integration_test.go:174  the base run SKIPs it for the same reason  reason="set GC_TMUX_INTEGRATION=1 to run this real-tmux measurement"
COMPARE pre-existing   TestSetBindings_PreserveFallbackOnRepeatedCalls  head=tmux_test.go:3823  the base run SKIPs it for the same reason  reason="not inside tmux — need server for bind-key"
COMPARE-SUMMARY head_skips=13 judged=13 pre-existing=13 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

COMPARE pre-existing   TestGetKeyBinding_SkipsGasTownBindings  head=tmux_test.go:3741  the base run SKIPs it for the same reason  reason="not inside tmux — need server for bind-key"
COMPARE pre-existing   TestGetKeyBinding_CapturesUserBinding  head=tmux_test.go:3767  the base run SKIPs it for the same reason  reason="not inside tmux — need server for bind-key"
COMPARE pre-existing   TestIsGTBinding_DetectsGasTownBindings  head=tmux_test.go:3793  the base run SKIPs it for the same reason  reason="not inside tmux — need server for bind-key"
COMPARE pre-existing   TestSetBindings_PreserveFallbackOnRepeatedCalls  head=tmux_test.go:3823  the base run SKIPs it for the same reason  reason="not inside tmux — need server for bind-key"
COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

baseline_accounting: the initial unit measurement passed. Its comparison command then exited 2 because --base and --head were missing; the corrected read-only comparison exited 0. The successful unit measurement was retained, and only the previously unrun integration and native baseline checks continued in ga-caiwnpm9.base-skips-remaining. No suite or successful unit sample was rerun; all three final comparisons above must pass.

## CI-required accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-caiwnpm9.ooven2 920375bbb5a26afd35d380bd41b63fc9c32e16e2 29a4653c1beb85da7dd706d44e7ff2cce893b87a origin; exit 0; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.

| ci_required_accounting | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | Closure tool above, exit 0; suite_mode=filtered; packs, credential_provider and shared filters no match. |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.ci-required/runner-policy.out |
| credential-provider-windows | NOT-TRIGGERED | Tool row: NON-LINUX runner_windows; needs.changes.outputs.credential_provider == true; NOT-TRIGGERED. |
| pack-gate | NOT-TRIGGERED | Tool row: linux; needs.changes.outputs.packs == true; NOT-TRIGGERED. |
| windows-lane | LOCAL-PASS | Exact four job run commands in /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.ci-required/windows-lane.sh; fresh view, load wait, isolation wrapper; exit 0; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.ci-required/proof/windows-lane/output.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; native Windows runtime tests require their OS. |

windows-lane command: GOOS=windows go build ./...
windows-lane command: GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
windows-lane command: (
windows-lane command:   cd tools/nogo
windows-lane command:   GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
windows-lane command: )
windows-lane command: GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
windows_reach: none for windows-lane-test; its own GOOS=windows, CGO_ENABLED=0 selected test build inputs were computed, rather than reusing credential-provider-windows reach. tmux production code is reachable but startup_test.go is not compiled by any selected native Windows test binary.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none
additional_pre_merge_ci: gc.needs_mac=yes; publish on origin, label needs-mac, verify real Mac jobs appear on the exact PR head. The first actual Darwin runtime proof is the PR Mac tier.
PR merge readiness requires CI / required green, deferred Windows native tests success (or a false own path filter), and the required real Mac tier success on that PR head.

## Retained evidence

Full full execution.json retained: 6236 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/execution.full.json; SHA256 72762b162d14e745f46f1502b86d377b86d073f510407948db60bba09f5391d6.
Full exact suite phase argv from BEP retained: 119 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/suite-commands-from-bep.json; SHA256 f22da600fd5da6589c5c1cb95e2a18c128817a4cb7387ee3ff35725fdb344f73.
Full farm skip inventory retained: 4906 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/farm-skip-inventory.json; SHA256 42e905c37a6fc3e017aa2a4eb1df525679997a42301b3ea15d2cd5641f97a330.
Full native skip inventory retained: 594 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/native-skip-inventory.json; SHA256 a981f24fe2a7da7cf70e78af3c09e8bf466bea20ec6a05152c462018f9aeec69.
Full per-event skip proofs retained: 23495 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/proof/skip-account-final.json; SHA256 4f1c8f13dd68941bd09f4ca60d221c6b20782bc069903ef8b33d887856c95e2f.
Full retained log SHA256 manifest retained: 608 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/retained-log-SHA256SUMS.txt; SHA256 b329dc9896df03400770d80793220cbf33c170e29ef55b016f3a1a25e2fea36b.
Full floor topup steps retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/floor-topup.full.json; SHA256 b22f4c986305d188bd29cd4a7d48794673999899bce1fdc0389fb7813b78ec19.
Full owned-test explanation retained: 129 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/diff-owned-explain.txt; SHA256 95e24dd319fd3fb3d5604c2c7fdb8cd4fc12004d49ebf3a9bb95526e0183df61.
Full independent by-name results retained: 7 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/independent-recovery-by-name.txt; SHA256 bfbb07c725eecf8d2e7e772b1f86168a7b22c57264317c612c5e007ca27966e3.
Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.ci-required/closure-final.txt; SHA256 ec41ff6efbc5d98521ef03cc78730739383f4c5d0316bd01647aab4e01c7da62.
Full native Windows reach proof retained: 40 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.ci-required/proof/windows-native-reach.json; SHA256 c5910a96984bb90d7629490459a856e6dae8224b992ca08231ca023355892cf2.
Full required windows-lane output retained: 535 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.ci-required/proof/windows-lane/output.txt; SHA256 412badd1384460b00fd1c4e9a78772700ea6c828ecb63bc0bffc4a8d1c1553ff.
Full base skip measurement output retained: 37 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/proof/tmux-baseline/terminal-output.txt; SHA256 ff415d50053d35e1bd2b900682cb2a477e22208aa27e7b927bb3a431ad7a7063.
Full initial baseline comparator setup error retained: 133 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/proof/tmux-baseline/initial-terminal-output.txt; SHA256 7dd54ff71829d16ddd84dda6a11abc217c984fd02b428d4d46dac54b00a35f6a.
Full baseline invocation correction retained: 12 lines; /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/base-skip-invocation-correction.json; SHA256 dcfb517867df93146ce179b36d3df496d2bb977bd13ecce7281dd2a3d974eb02.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote","gate_base":"920375bbb5a26afd35d380bd41b63fc9c32e16e2","gate_head":"29a4653c1beb85da7dd706d44e7ff2cce893b87a","admission":{"class":"remote","floor_gib":25.0,"free_gib":228.33347702026367,"waited_seconds":0.002,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"920375bbb5a26afd35d380bd41b63fc9c32e16e2","head":"29a4653c1beb85da7dd706d44e7ff2cce893b87a","merge":"fd1c23cbcdab594b48b7b47a4a6227acc1013482","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"eedf8306d993f1e6bfcebacb550a098cb3891f313c64f7d0c23200a6a8821f7d"},"test_exec_bep":{"unit":{"results":454,"remote_executed":454,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13419.651,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":64.109,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=46.83 load5=71.54 load15=44.79 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=46.83 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 33.32 66.36 43.79 8/870 39038"],"window":{"readings":8,"max_load1":"46.83","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44792}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":86.41,"run_max_load":89.92,"run_mean_load":81.68,"run_readings":20,"wait_first_load":111.65,"wait_max_load":111.65,"wait_mean_load":98.21,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":510,"environment-absence":103},"top_level_counts_by_reason_class":{"other":253,"environment-absence":56},"tests":{"elided_array":{"items":613,"bytes":223767}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":177674,"FAIL":0,"SKIP":629},"diff_tests_executed":"diff_tests_executed:\n  TestStartOpsSendKeysDiscardsPartialStartupOnFreshStart PASS (integration-packages-15c091b746137e5c2921.log, unit-17bc9a08b1b88a1c7bbf.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-caiwnpm9.c3-evidence/evidence
