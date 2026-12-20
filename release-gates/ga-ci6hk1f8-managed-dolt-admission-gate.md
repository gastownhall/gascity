# Managed Dolt start admission release gate

**Verdict:** **PASS**

Evaluated 2026-12-20T09:52:03+00:00. Deploy bead ga-ci6hk1f8; review ga-a9x5hvuc; feature ga-2o0h0c.

reviewed_commit: 2a2557070e9dbc24b6f24833b9b3892ed54685fd
tested_merge_head: 67006548f7fc06b3aa576b2b69e4f757db4b9ea1
tested_tree: 55bc6a4635c4fae60b882231e6647d2b6f680382
deploy_mode: remote
push_remote: fork
base_branch: main
gate_base: ceb401fc4e48e9f43960a6d7722cd67f6361fde2
gate_head: 2a2557070e9dbc24b6f24833b9b3892ed54685fd
gate_base_kind: current-tip
merge_state: clean (origin/main@ceb401fc4e48e9f43960a6d7722cd67f6361fde2)
merge_validation: clean merge result built and tested; MPR owns validation at merge time
publication_shape: exact reviewed source plus one gate-record commit; clean index/worktree verified before push
manifest: docs/PROJECT_MANIFEST.md absent; TESTING.md, AGENTS.md and merged workflows supplied the commands

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer closed PASS on the exact resolved source; configured single-pass review contract satisfied. |
| 2 | PASS | Redirect, stray-root, real-city and recovery contracts checked against source and fresh named results; architect replacement ruling ga-bwvn5ulz, mayor decision ga-dxdllwx6 and mail gcg-37622785 define S2-a..e. |
| 3 | PASS | Fresh full-suite chain exit 0, all 17 owned tests verified, latency measured, required split-strict PASS, native floor complete, all skips accounted and all six CI leaves accounted below. |
| 4 | PASS | Zero unresolved HIGH findings. Reviewer minors and the provider-stop limitation are accepted follow-ups under the architect ruling. |
| 5 | PASS | Source unchanged; only this gate record added. Inherited untracked reports are preserved separately; final clean status is checked after the record commit, before push. |
| 6 | PASS | Clean merge over the pinned base built/vetted by strict remote bazel build //..., exit 0, 1531 targets; detached c6 receipt retained. |
| 7 | PASS | One feature: managed Dolt creation admission in Go and the bundled lifecycle script, with recovery fixtures, regressions and mechanical census updates. Ancestry scope passed for ga-ci6hk1f8, ga-2o0h0c, ga-qq195va; no stack or cascade. |

## Acceptance

- Sighting 1: a scope redirecting to another store is classified non-owning; start/recover refuse with the scope and redirect target named, CLI exit 3, no server launch or managed data directory. The redirect, CLI and bundled-script regressions PASS. Inspection/stop admission remains available.
- S2-a/b: a stray .gc/.beads root without city.toml is refused by start admission; recovery reports the refusal and creates no managed data directory. TestStrayRuntimeRootWithoutCityTomlDoesNotOwnAManagedDoltStore PASS; its body tests refusal, despite its name.
- S2-c/d: admit-start, start-managed and recover-managed report exit 3 naming the stray scope; script start/restart/recover refuse without launching Dolt or leaving start artifacts. Both refusal tests and their subtests PASS.
- S2-e: the approved gate-only addition asserts admitLegacyManagedDoltLifecycle(stray) returns nil. It PASSes by name in a disposable fresh view; source and canonical merge scratch are unchanged. No predicate assertion is made for a city.toml-less scope.
- Controls: real cities and relative/absolute self-redirects remain admitted; TestManagedDoltPreconditionsLeaveRealCitiesAlone PASS.
- All seven process-backed recover regressions, including CleanupCarriesProcessIdentity, PASS by name in integration-packages. Unit/strict process guards are separately accounted below.

Known limitation accepted for this land: provider-level gc stop on a redirecting scope can clear published state without stopping a server started there before this fix. Explicit dolt-state stop-managed with that scope/port remains the cleanup path. Mayor owns one optional bundled follow-up after merge, per ga-bwvn5ulz.

## Test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=167919 FAIL=0 SKIP=630
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs
heavy_mode: none (classifier exit 0)
waiver_ref: none
failure_attribution: none
policy_attribution: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)
external_lane: n/a (bead names none)

GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs logs=608 logs_with_results=536
test_counts: PASS=167919 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed:
  TestDoltStateRecoverManagedCmdReportsReadOnlyAndRestarts PASS (integration-packages-568812e4d525bdd1f974.log; also SKIP: TestDoltStateRecoverManagedCmdReportsReadOnlyAndRestarts in unit-493754ea2d5b4d8858c8.log (PASS in another job))
  skip_reason: TestDoltStateRecoverManagedCmdReportsReadOnlyAndRestarts (unit-493754ea2d5b4d8858c8.log): cmd_dolt_state_test.go:3306: spawns managed dolt recovery processes; run make test-cmd-gc-process for full coverage
  TestDoltStateStartAndRecoverRefusalHasItsOwnExitCode PASS (integration-packages-75af79934639abaae69c.log, unit-423c6a0da1986b90e9a7.log)
  TestGcBeadsBdRefusesManagedStartInRefusedScopes PASS (integration-packages-074fc6c34a1fb2577127.log, unit-637c74c578a2b17fc654.log)
  TestManagedDoltPreconditionsLeaveRealCitiesAlone PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-88978a3e14c9f0ace1ab.log)
  TestRecoverManagedDoltObservedPortUsesAlternatePublishedState PASS (integration-packages-830685c60d0c2dd88567.log, unit-3d6d3036a2f5902472b5.log)
  TestRecoverManagedDoltProcessKeepsUnmeasuredServerWithoutReportingItHealthy PASS (integration-packages-bc482d2ae768251ad47f.log; also SKIP: TestRecoverManagedDoltProcessKeepsUnmeasuredServerWithoutReportingItHealthy in unit-27b23e708b477fce4dad.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltProcessKeepsUnmeasuredServerWithoutReportingItHealthy (unit-27b23e708b477fce4dad.log): cmd_dolt_state_test.go:3695: spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for full coverage
  TestRecoverManagedDoltProcessReturnsWhenConcurrentStarterBecomesReady PASS (integration-packages-75f7330b9b673df65e4f.log; also SKIP: TestRecoverManagedDoltProcessReturnsWhenConcurrentStarterBecomesReady in unit-0e1499ad8e8a0a6b9d81.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltProcessReturnsWhenConcurrentStarterBecomesReady (unit-0e1499ad8e8a0a6b9d81.log): cmd_dolt_state_test.go:3473: spawns a delayed TCP listener process to emulate managed dolt recovery; run make test-cmd-gc-process for full coverage
  TestRecoverManagedDoltProcessReusesHealthyManagedServerOnReboundPort PASS (integration-packages-cb110414c557c0928e82.log; also SKIP: TestRecoverManagedDoltProcessReusesHealthyManagedServerOnReboundPort in unit-3d6d3036a2f5902472b5.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltProcessReusesHealthyManagedServerOnReboundPort (unit-3d6d3036a2f5902472b5.log): cmd_dolt_state_test.go:3571: spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for full coverage
  TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured PASS (integration-packages-18745ddf7d62465654f5.log, unit-637c74c578a2b17fc654.log; also SKIP: TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/refused_server in unit-637c74c578a2b17fc654.log; TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/unmeasured_server in unit-637c74c578a2b17fc654.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/refused_server (unit-637c74c578a2b17fc654.log): cmd_dolt_state_test.go:3771: spawns a delayed TCP listener process to emulate managed dolt recovery; run make test-cmd-gc-process for full coverage
  skip_reason: TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/unmeasured_server (unit-637c74c578a2b17fc654.log): cmd_dolt_state_test.go:3771: spawns a delayed TCP listener process to emulate managed dolt recovery; run make test-cmd-gc-process for full coverage
  TestRecoverManagedDoltProcessWithOps PASS (integration-packages-cb110414c557c0928e82.log, unit-2ef13e1b6898c5544764.log)
  TestRecoverManagedDoltProcessWithOps_CleanupCarriesProcessIdentity PASS (integration-packages-9326181a736eb30b71ca.log, unit-fd986cf5bab8709b8d45.log)
  TestRecoverManagedDoltProcessWithPasswordReusesHealthyRealServer PASS (integration-packages-75af79934639abaae69c.log; also SKIP: TestRecoverManagedDoltProcessWithPasswordReusesHealthyRealServer in unit-088cc38d26d094729229.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltProcessWithPasswordReusesHealthyRealServer (unit-088cc38d26d094729229.log): dolt_project_id_test.go:603: requires a managed dolt server; run make test-cmd-gc-process for full coverage
  TestRecoverManagedDoltRefusesProviderOwnedScopesBeforeLifecycleOps PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-10cc7795c0ec199a5530.log)
  TestRecoverManagedDoltRefusesRedirectingWorktree PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-263adabefbd9bcdb5787.log)
  TestRedirectingWorktreeDoesNotOwnAManagedDoltStore PASS (integration-packages-830685c60d0c2dd88567.log, unit-baf91b347b5e19e9c902.log)
  TestRedirectingWorktreeStaysInspectableAndStoppable PASS (integration-packages-b72a67a2f9444af705e3.log, unit-2f2647bcbea0849ea83d.log)
  TestStrayRuntimeRootWithoutCityTomlDoesNotOwnAManagedDoltStore PASS (integration-packages-e5330b8c981927473156.log, unit-7b779dc61ead4a4b202b.log)
GATE_TEST_EVIDENCE_RESULT ok: 17 diff-owned tests verified by name


The result counts are top-level events summed over 608 logs. The native floor includes compile-only/self-test logs without Go result lines; their command exits are recorded separately. Split-strict is a separate passing 30-shard lane and is not substituted for ordinary test coverage.

### Skip accounting

skip_justification: all 630 top-level SKIP events are retained. The detailed proof has 886 rows when subtests and the separate strict lane are included. Every printed site is outside the diff's hunks (320 unique sites, zero unresolved). All 503 cmd/gc skip rows are independently compared at the pinned base in the same target/environment; the remaining packages have unchanged guards and no changed shared test helper in their test-binary import closure.

not_owned_skip_evidence: per-row printed reason, exact SITE evidence, lane comparison and shared-helper/reach explanation are retained in skip-evidence-complete.json. The three SHARED-HUNKS are city_discovery_redirect_repro_test.go:1, dolt_recover_managed_test.go:1 and gc_beads_bd_refusal_test.go:1, all in cmd/gc. No HELPER-HUNKS. New redirect/refusal helpers serve their own fixtures; the recovery helper writes city.toml. Existing guards are unchanged and measured at base. Default, integration and acceptance import closures for other skipped packages all computed successfully and exclude cmd/gc. Their platform/capability/manual/environment guards do not invoke the changed script's start/recover admission.

The unit comparison is partitioned by gc_test and gc_sim_exec_test, preserving the latter's GC_V2_SIM_LEAF=exec backend. A combined-target diagnostic is retained as invalid comparison input; no suite was rerun to replace its result.

```text
unit:
COMPARE-NOTE 6 diff-owned SKIP(s) read as passed elsewhere, not as pre-existing: each is the lane's own guard (the words "requires a managed dolt server; run make test-cmd-gc-process for full coverage"; "spawns a delayed TCP listener process to emulate managed dolt recovery; run make test-cmd…"; "spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for f…", which a test the diff does not own SKIPs with in the base run) and its exact name printed --- PASS in another job of the same gate run: TestRecoverManagedDoltProcessWithPasswordReusesHealthyRealServer (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-75af79934639abaae69c.log), TestRecoverManagedDoltProcessReturnsWhenConcurrentStarterBecomesReady (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-75f7330b9b673df65e4f.log), TestRecoverManagedDoltProcessKeepsUnmeasuredServerWithoutReportingItHealthy (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-bc482d2ae768251ad47f.log), TestRecoverManagedDoltProcessReusesHealthyManagedServerOnReboundPort (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-cb110414c557c0928e82.log), TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/unmeasured_server (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-18745ddf7d62465654f5.log), TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/refused_server (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-18745ddf7d62465654f5.log).  This is not a waiver: copy this line and the PASS line into the gate record.  A test name carries no package, and a PASS in another job shows that the test ran and passed where its environment exists, not how it behaves under this lane's own mode
COMPARE-NOTE 1 diff-owned SKIP(s) read as passed elsewhere, not as pre-existing: each is the same test's own SKIP at the base (the base run SKIPs the same exact name, printed by the same file, with the same words, which are on its COMPARE row; the line may differ) and its exact name printed --- PASS in another job of the same gate run: TestDoltStateRecoverManagedCmdReportsReadOnlyAndRestarts (base SKIP at cmd_dolt_state_test.go:3306; --- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-568812e4d525bdd1f974.log).  This is not a waiver: copy this line and the PASS line into the gate record.  A test name carries no package, and a PASS in another job shows that the test ran and passed where its environment exists, not how it behaves under this lane's own mode
COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=188 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=7 no-reason=0 not-judged=0  => ALL PRE-EXISTING OR PASSED ELSEWHERE
unit-sim-exec:
COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages:
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a03, head rbe-a02)
COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
split-strict:
COMPARE-NOTE 6 diff-owned SKIP(s) read as passed elsewhere, not as pre-existing: each is the lane's own guard (the words "spawns a delayed TCP listener process to emulate managed dolt recovery; run make test-cmd…"; "spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for f…"; "requires a managed dolt server; run make test-cmd-gc-process for full coverage", which a test the diff does not own SKIPs with in the base run) and its exact name printed --- PASS in another job of the same gate run: TestRecoverManagedDoltProcessReturnsWhenConcurrentStarterBecomesReady (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-75f7330b9b673df65e4f.log), TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/unmeasured_server (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-18745ddf7d62465654f5.log), TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/refused_server (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-18745ddf7d62465654f5.log), TestRecoverManagedDoltProcessKeepsUnmeasuredServerWithoutReportingItHealthy (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-bc482d2ae768251ad47f.log), TestRecoverManagedDoltProcessWithPasswordReusesHealthyRealServer (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-75af79934639abaae69c.log), TestRecoverManagedDoltProcessReusesHealthyManagedServerOnReboundPort (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-cb110414c557c0928e82.log).  This is not a waiver: copy this line and the PASS line into the gate record.  A test name carries no package, and a PASS in another job shows that the test ran and passed where its environment exists, not how it behaves under this lane's own mode
COMPARE-NOTE 1 diff-owned SKIP(s) read as passed elsewhere, not as pre-existing: each is the same test's own SKIP at the base (the base run SKIPs the same exact name, printed by the same file, with the same words, which are on its COMPARE row; the line may differ) and its exact name printed --- PASS in another job of the same gate run: TestDoltStateRecoverManagedCmdReportsReadOnlyAndRestarts (base SKIP at cmd_dolt_state_test.go:3306; --- PASS in /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/logs/integration-packages-568812e4d525bdd1f974.log).  This is not a waiver: copy this line and the PASS line into the gate record.  A test name carries no package, and a PASS in another job shows that the test ran and passed where its environment exists, not how it behaves under this lane's own mode
COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=188 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=7 no-reason=0 not-judged=0  => ALL PRE-EXISTING OR PASSED ELSEWHERE
native-floor:
COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

The seven owned guard skips in each of unit and strict have exact named PASS lines in integration-packages, shown above. The comparison notes identify the independent base guards and the passing logs. No owned skip or missing result is excused by a waiver.

### Actual suite commands

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

### Compact recorder result

test_exec_bep, rbe_state, admission, fallback_reason, farm_test_seconds, skip_inventory, owned_topup, floor_topup, latency_leg and delta_gate are retained below. All five ordinary farm phases used fresh remote attempt-1 executions inside their phase windows, with neither cache flag. Split-strict independently passed the same freshness predicate. Both latency tests PASS under a clear probe. Delta shadow selected the full gate.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote","gate_base":"ceb401fc4e48e9f43960a6d7722cd67f6361fde2","gate_head":"2a2557070e9dbc24b6f24833b9b3892ed54685fd","admission":{"class":"remote","floor_gib":25.0,"free_gib":53.09809494018555,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"ceb401fc4e48e9f43960a6d7722cd67f6361fde2","head":"2a2557070e9dbc24b6f24833b9b3892ed54685fd","merge":"67006548f7fc06b3aa576b2b69e4f757db4b9ea1","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"8109c6ecc37dea2a1fee0f50d781e8594e240c1194ae8bfad5da7fca229e729f"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1409.444},"farm_test_seconds":14990.298,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":58.088,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=59.83 load5=57.36 load15=27.84 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=42.92 load5=53.66 load15=27.25 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=42.92 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.67 49.89 26.70 7/974 40503"],"window":{"readings":5,"max_load1":"42.92","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43739}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":11.48,"run_max_load":14.52,"run_mean_load":13.67,"run_readings":7,"wait_first_load":11.48,"wait_max_load":11.48,"wait_mean_load":11.48,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":220093}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":167919,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestDoltStateRecoverManagedCmdReportsReadOnlyAndRestarts PASS (integration-packages-568812e4d525bdd1f974.log; also SKIP: TestDoltStateRecoverManagedCmdReportsReadOnlyAndRestarts in unit-493754ea2d5b4d8858c8.log (PASS in another job))\n  skip_reason: TestDoltStateRecoverManagedCmdReportsReadOnlyAndRestarts (unit-493754ea2d5b4d8858c8.log): cmd_dolt_state_test.go:3306: spawns managed dolt recovery processes; run make test-cmd-gc-process for full coverage\n  TestDoltStateStartAndRecoverRefusalHasItsOwnExitCode PASS (integration-packages-75af79934639abaae69c.log, unit-423c6a0da1986b90e9a7.log)\n  TestGcBeadsBdRefusesManagedStartInRefusedScopes PASS (integration-packages-074fc6c34a1fb2577127.log, unit-637c74c578a2b17fc654.log)\n  TestManagedDoltPreconditionsLeaveRealCitiesAlone PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-88978a3e14c9f0ace1ab.log)\n  TestRecoverManagedDoltObservedPortUsesAlternatePublishedState PASS (integration-packages-830685c60d0c2dd88567.log, unit-3d6d3036a2f5902472b5.log)\n  TestRecoverManagedDoltProcessKeepsUnmeasuredServerWithoutReportingItHealthy PASS (integration-packages-bc482d2ae768251ad47f.log; also SKIP: TestRecoverManagedDoltProcessKeepsUnmeasuredServerWithoutReportingItHealthy in unit-27b23e708b477fce4dad.log (PASS in another job))\n  skip_reason: TestRecoverManagedDoltProcessKeepsUnmeasuredServerWithoutReportingItHealthy (unit-27b23e708b477fce4dad.log): cmd_dolt_state_test.go:3695: spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for full coverage\n  TestRecoverManagedDoltProcessReturnsWhenConcurrentStarterBecomesReady PASS (integration-packages-75f7330b9b673df65e4f.log; also SKIP: TestRecoverManagedDoltProcessReturnsWhenConcurrentStarterBecomesReady in unit-0e1499ad8e8a0a6b9d81.log (PASS in another job))\n  skip_reason: TestRecoverManagedDoltProcessReturnsWhenConcurrentStarterBecomesReady (unit-0e1499ad8e8a0a6b9d81.log): cmd_dolt_state_test.go:3473: spawns a delayed TCP listener process to emulate managed dolt recovery; run make test-cmd-gc-process for full coverage\n  TestRecoverManagedDoltProcessReusesHealthyManagedServerOnReboundPort PASS (integration-packages-cb110414c557c0928e82.log; also SKIP: TestRecoverManagedDoltProcessReusesHealthyManagedServerOnReboundPort in unit-3d6d3036a2f5902472b5.log (PASS in another job))\n  skip_reason: TestRecoverManagedDoltProcessReusesHealthyManagedServerOnReboundPort (unit-3d6d3036a2f5902472b5.log): cmd_dolt_state_test.go:3571: spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for full coverage\n  TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured PASS (integration-packages-18745ddf7d62465654f5.log, unit-637c74c578a2b17fc654.log; also SKIP: TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/refused_server in unit-637c74c578a2b17fc654.log; TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/unmeasured_server in unit-637c74c578a2b17fc654.log (PASS in another job))\n  skip_reason: TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/refused_server (unit-637c74c578a2b17fc654.log): cmd_dolt_state_test.go:3771: spawns a delayed TCP listener process to emulate managed dolt recovery; run make test-cmd-gc-process for full coverage\n  skip_reason: TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured/unmeasured_server (unit-637c74c578a2b17fc654.log): cmd_dolt_state_test.go:3771: spawns a delayed TCP listener process to emulate managed dolt recovery; run make test-cmd-gc-process for full coverage\n  TestRecoverManagedDoltProcessWithOps PASS (integration-packages-cb110414c557c0928e82.log, unit-2ef13e1b6898c5544764.log)\n  TestRecoverManagedDoltProcessWithOps_CleanupCarriesProcessIdentity PASS (integration-packages-9326181a736eb30b71ca.log, unit-fd986cf5bab8709b8d45.log)\n  TestRecoverManagedDoltProcessWithPasswordReusesHealthyRealServer PASS (integration-packages-75af79934639abaae69c.log; also SKIP: TestRecoverManagedDoltProcessWithPasswordReusesHealthyRealServer in unit-088cc38d26d094729229.log (PASS in another job))\n  skip_reason: TestRecoverManagedDoltProcessWithPasswordReusesHealthyRealServer (unit-088cc38d26d094729229.log): dolt_project_id_test.go:603: requires a managed dolt server; run make test-cmd-gc-process for full coverage\n  TestRecoverManagedDoltRefusesProviderOwnedScopesBeforeLifecycleOps PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-10cc7795c0ec199a5530.log)\n  TestRecoverManagedDoltRefusesRedirectingWorktree PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-263adabefbd9bcdb5787.log)\n  TestRedirectingWorktreeDoesNotOwnAManagedDoltStore PASS (integration-packages-830685c60d0c2dd88567.log, unit-baf91b347b5e19e9c902.log)\n  TestRedirectingWorktreeStaysInspectableAndStoppable PASS (integration-packages-b72a67a2f9444af705e3.log, unit-2f2647bcbea0849ea83d.log)\n  TestStrayRuntimeRootWithoutCityTomlDoesNotOwnAManagedDoltStore PASS (integration-packages-e5330b8c981927473156.log, unit-7b779dc61ead4a4b202b.log)\nGATE_TEST_EVIDENCE_RESULT ok: 17 diff-owned tests verified by name\n"}
```

## Fast lanes and load

format_lane: pinned golangci-lint fmt --diff ./... PASS (pin=resolved=2.14.0)
policy_lane: full make lint/nogo, check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary/self-test and check-hooks PASS
drift_lane: make bazel-sync then git diff --exit-code PASS
isolation: separate fresh view per fast/CI/base lane, pinned gate base. Wrapper reports PASS-THROUGH rather than an environment scrub; the suite's runner controls its own environment.
known_red_precheck: routed-test-rows green; nothing parked
test_environment: ICU74 check OK, rootless podman socket ping OK; pinned bd v1.4.0/ref verified by the isolation wrapper.

The following load fields describe the native floor; the farm phases execute remotely.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 11.48
run_max_load: 14.52
run_mean_load: 13.67
run_readings: 7

```text
c6:
fast:
GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.uqq2eqjc head=67006548f7fc tree=55bc6a4635c4 dir=/var/tmp/gc-fresh-tree.WAmI1R modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.uqq2eqjc,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.WAmI1R
LOAD_GATE_SUMMARY threshold=15 waited_seconds=390 wait_timed_out=0 run_start_load=14.48 run_max_load=14.08 run_mean_load=13.15 run_readings=7 wait_first_load=24.02 wait_max_load=24.02 wait_mean_load=18.55 wait_readings=14 read_errors=0
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.uqq2eqjc head=67006548f7fc tree=55bc6a4635c4 dir=/var/tmp/gc-fresh-tree.4QCQyV modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.uqq2eqjc,bazel-out
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.4QCQyV
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.89 run_max_load=14.77 run_mean_load=14.42 run_readings=2 wait_first_load=12.89 wait_max_load=12.89 wait_mean_load=12.89 wait_readings=1 read_errors=0
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.uqq2eqjc head=67006548f7fc tree=55bc6a4635c4 dir=/var/tmp/gc-fresh-tree.IPkwcH modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.uqq2eqjc,bazel-out
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.IPkwcH
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.94 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.94 wait_max_load=13.94 wait_mean_load=13.94 wait_readings=1 read_errors=0
s2e:
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.uqq2eqjc head=67006548f7fc tree=55bc6a4635c4 dir=/var/tmp/gc-fresh-tree.YMTVVI modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.uqq2eqjc,bazel-out
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.YMTVVI
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.48 run_max_load=13.89 run_mean_load=12.69 run_readings=6 wait_first_load=13.48 wait_max_load=13.48 wait_mean_load=13.48 wait_readings=1 read_errors=0
```

## Required CI jobs

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.uqq2eqjc ceb401fc4e48e9f43960a6d7722cd67f6361fde2 2a2557070e9dbc24b6f24833b9b3892ed54685fd fork; exit 0; merged ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temporary file> python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/after-c3/runner-policy.stdout |
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.uqq2eqjc ceb401fc4e48e9f43960a6d7722cd67f6361fde2 2a2557070e9dbc24b6f24833b9b3892ed54685fd fork; exit 0; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/after-c3/closure.stdout |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/ci-cross-platform.sh (all four exact job commands); exit 0; /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.ci-required/windows-lane/units/gate.w1.stdout.log |
| windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; Separate actual native job package/tool/herdr closure: examples/bd/assets/scripts/gc-beads-bd.sh is reached; Windows default and integration vet both PASS. Native test execution remains PR CI. |

windows_reach: windows-lane-test has its own GOOS=windows CGO_ENABLED=0 closure over the actual native package lists, selector and herdr command; it reaches examples/bd/assets/scripts/gc-beads-bd.sh. Default and integration Windows vet both passed. This is compile/vet evidence; native execution remains deferred. credential-provider-windows is NOT-TRIGGERED by the closure tool.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

This PASS authorizes PR publication. Merge readiness requires CI / required green on the published head and the deferred native job successful. MPR owns those checks and the merge.

## Retained evidence

Full execution.json retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence/execution.json; SHA256 ee8133262316fe930558f1d065dc93190d43d7d4bae155f9d73e8ea43a0c437c.
Full owned by-name read retained: 30 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/by-name-final.txt; SHA256 94d62f1dc08aeef4a5a23578646b54c2ff3b4c9567e07861c914e1b8f1e3151c.
Full ownership explanation retained: 150 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/diff-owned-explain.txt; SHA256 ec41ff6afc23fdf5463893613427e5c30efde6773367d8e6dc62954eb38c52ab.
Full per-row skip proof retained: 15304 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/skip-evidence-complete.json; SHA256 9900670bca49b1b7cb63e89fda2693644cf38cd5da0674b7fdd4763d8b19c2c9.
Full skip import closures retained: 382 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/skip-import-closures.json; SHA256 9e3a71288caf7d28c258ca0681953f6600e15c3f3ab1b57f160b57c2fa6c2e9d.
Full CI closure retained: 17 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/after-c3/closure.stdout; SHA256 01ba02005e5e5ae6a743baad2b6bd73cd40933f974f100fa166b60add163f728.
Full Windows native reach retained: 180 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/native-windows-reach.json; SHA256 86636746e6d687848430940c189ba5ffd18e13d947453ef7bdbc09475d7d3848.
Full S2-e probe retained: 26 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/s2e/units/gate.w1.stdout.log; SHA256 385af60b44802d45f28275abc3285b96cdc9ed0e30c0a28c4aa2c0e37e85f67f.
Full skip comparison unit retained: 198 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/skip-compare-unit.txt; SHA256 8103436344f1a1c7d5c4190bbdffd889076b573bc1ec1ad91c76dc5e6903b754.
Full skip comparison unit-sim-exec retained: 5 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/skip-compare-unit-sim-exec.txt; SHA256 ef12492e73956dd7bcf129a15b8fa0d7245cc13495b3e3e06d14ff988ff77b04.
Full skip comparison integration-packages retained: 75 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/skip-compare-integration-packages.txt; SHA256 8feaed077458e6ca275a5dc36eec19932c64c5b3aae7d4bd828a0c2e381bd78a.
Full skip comparison split-strict retained: 198 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/skip-compare-split-strict.txt; SHA256 ceaaa5c2075850893f7a501e9db1c9251fae55e1967301e12394aeee9a54a247.
Full skip comparison native-floor retained: 37 lines; /var/tmp/gc-gate-ga-ci6hk1f8.HAZp1uQv/skip-compare-native-floor.txt; SHA256 6d1a8fab97b168dc979da9e5f11e5b07861c49293238fd3558db328ca23b4ce9.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-ci6hk1f8.c3/evidence
