**Verdict:** **PASS**

# Orphan-assignment release lane — ga-2k8zodjy

Reviewed deploy source: `424fdf84a8b5379f27f90d187f77791898c6617c`. Build: ga-8uf72n; review: ga-zle0yxw.
Canonical tested merge: `20e13a6e8bf202bbb8ae9c4b8cb1926af50d789f`. Pinned base: `16499ebb1b265d7b15c14fc87af8e6320a718c7b`.
Deploy mode: remote; base branch: main; push remote: fork.
Mayor decision ga-73ix7qig granted this gate round; maintenance reopening gcg-30412801 and round grant gcg-30416897 were read live. This record carries no waiver.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Review PASS binds the reviewer-added tests; both bridge helpers were independently rerun and match the recorded files/patch ID. |
| 2 | Acceptance criteria met | PASS | Delta, five-minute backstop, published protection and trace behavior mapped to code and 19 named passing tests; PR body carries the required interim-gate supersession note. |
| 3 | Tests pass | PASS | Full remote suite valid; 19/19 owned tests verified; latency and split-strict pass; 14/14 native floor steps pass; required CI leaf accounting below. |
| 4 | No unresolved HIGH findings | PASS | Review ga-zle0yxw has no blocker/major; its recorded followups are nonblocking. |
| 5 | Final branch clean | PASS | Isolated source plus this gate-record commit only; clean status verified after commit and before push. Earlier untracked gate records are preserved outside this branch. |
| 6 | Merge state/build | PASS | Clean canonical merge on the pinned base; full-tree Bazel build/nogo completed; source branch untouched. |
| 7 | Single feature theme | PASS | 13 source files, all under cmd/gc, concern orphan-assignment release and its callsites/tests; ancestry scope check passed. |

merge_state: clean (origin/main@16499ebb1b265d7b15c14fc87af8e6320a718c7b)
gate_base_kind: current-tip
gate_base: 16499ebb1b265d7b15c14fc87af8e6320a718c7b
gate_head: 424fdf84a8b5379f27f90d187f77791898c6617c
merge_tree: 20e13a6e8bf202bbb8ae9c4b8cb1926af50d789f
merge_validation: canonical merge built and tested; merge authority remains MPR.

Review integrity:
- reviewer_tests_verified: fd12c9200d453c42f92b872475811a5bbd9f6257 -> 010b746d936c35dbc8421dfb2889cadcc0bf0348 files=cmd/gc/orphan_release_lane_test.go
- review_carryover_verified: 010b746d936c35dbc8421dfb2889cadcc0bf0348 -> 424fdf84a8b5379f27f90d187f77791898c6617c mechanical-conflict patch-id 4cb2d73ea9fd1c258dae0327bf3c46217a59a29c files=cmd/gc/BUILD.bazel

Criterion 6 command: bazel build --config=remote-exec --noremote_local_fallback //...
INFO: Found 1531 targets...
INFO: Elapsed time: 404.763s, Critical Path: 372.29s
INFO: Build completed successfully, 29029 total actions

Fast lane:
- format_lane: fresh-tree-run.sh -> gate-base.sh run -> run-pinned-lint.sh -- make fmt-check; exit 0. GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
- policy_lane: fresh-tree-run.sh -> gate-base.sh run -> isolated-test-run.sh --rbe -> make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'; then make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; exit 0.
- drift_lane: separate fresh view; shipped rbe-local-rc.sh provisions definitions; make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code; exit 0.
- known_red_precheck: proceed nothing-known-red; check-routed-test-rows passes on this tree (ga-1ptv4jey stale).
- Setup-only interrupted attempts are retained separately; none contributes a test result. Policy/drift evidence is fast4, format evidence is fast2-format.log.

Test evidence:
test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
waiver_ref: none
failure_attribution: none (zero failures; review-known TestConfirmControllerStopForStop failure did not recur)
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/remote/logs
test_counts: PASS=166735 FAIL=0 SKIP=627

The runner executed unit `make -k check`, acceptance (including solo tests), integration-packages, full integration minus the latency list, then the latency list alone. Split-strict was required and passed with the workflow's own verdict step (two targets, 30 shard results). Build caches were allowed; test results were not cached. All test-result attempts were first attempts, remote, within their phase windows.

Actual phase flags (from execution.json):
```
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

By-name evidence (top-level counts sum result lines over jobs; subtests are not counted):
```
GATE_TEST_EVIDENCE logs_dir=/home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/remote/logs logs=605 logs_with_results=534
test_counts: PASS=166735 FAIL=0 SKIP=627
  (top-level result lines, column 0, summed over the 605 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+59 more)
diff_tests_executed:
  TestBeadReconcileTick_OrphanReleaseCallSite_RetainsLiveAndWakeProtectedWork PASS (integration-packages-75f7330b9b673df65e4f.log, unit-7b779dc61ead4a4b202b.log)
  TestCityRuntimeBeadReconcileTick_ReleasesTrimmedSeatClaimAfterClose PASS (integration-packages-12697e2ea0d32c278115.log, unit-5a9df316125cd0aeff2e.log)
  TestLegacyRenamedRowOwnsAClaimUnderItsNamedRuntimeName PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestOrphanReleaseLane_BackstopAlwaysReportsItselfAndItsAge PASS (integration-packages-830685c60d0c2dd88567.log, unit-cd6930bb0d0da8646500.log)
  TestOrphanReleaseLane_BackstopDefersToPublishedSetWhenNoOtherGateRetains PASS (integration-packages-12697e2ea0d32c278115.log, unit-2bde55fab377f50b4739.log)
  TestOrphanReleaseLane_BackstopHonorsQuiescence PASS (integration-packages-b72a67a2f9444af705e3.log, unit-5a9df316125cd0aeff2e.log)
  TestOrphanReleaseLane_BackstopLoopReArmsPastItsStartupPass PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-10cc7795c0ec199a5530.log)
  TestOrphanReleaseLane_BackstopRetainsLiveAndProtectedWork PASS (integration-packages-bc482d2ae768251ad47f.log, unit-f93a0ca96ccc61d0cae9.log)
  TestOrphanReleaseLane_BackstopScheduling PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-263adabefbd9bcdb5787.log)
  TestOrphanReleaseLane_BackstopSkipsWithoutCompleteInputs PASS (integration-packages-18745ddf7d62465654f5.log, unit-912ab643330b35bd0b6b.log)
  TestOrphanReleaseLane_CadenceIsLowMinutes PASS (integration-packages-509ef0a6cd81866833cc.log, unit-2f2647bcbea0849ea83d.log)
  TestOrphanReleaseLane_DeltaNarrowsToQueuedAssignees PASS (integration-packages-cb110414c557c0928e82.log, unit-fd5e3580c03ca31d577c.log)
  TestOrphanReleaseLane_ObserveSessionsQueuesVanishedAssignees PASS (integration-packages-568812e4d525bdd1f974.log, unit-7b779dc61ead4a4b202b.log)
  TestOrphanReleaseLane_PublishedSnapshotIsACopy PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-088cc38d26d094729229.log)
  TestOrphanReleaseLane_SteadyDeltaIssuesZeroStoreReads PASS (integration-packages-75f7330b9b673df65e4f.log, unit-88978a3e14c9f0ace1ab.log)
  TestOrphanReleaseLane_TickDeltaFiresOnSessionTransition PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-23e7d9fc763496dd8095.log)
  TestOrphanReleaseLane_TickPublishesAndDefersTheSweep PASS (integration-packages-e5330b8c981927473156.log, unit-f679cd2551fcc64525aa.log)
  TestOrphanReleaseLane_TickSetReachesDeltaPassAndPublishedBackstop PASS (integration-packages-9326181a736eb30b71ca.log, unit-4d20b3d28497f844aa39.log)
  TestReleaseOrphanedPoolAssignmentsWhenSnapshotsComplete_PartialSkipsCompleteReleases PASS (integration-packages-830685c60d0c2dd88567.log, unit-423c6a0da1986b90e9a7.log)
GATE_TEST_EVIDENCE_RESULT ok: 19 diff-owned tests verified by name
```

skip_justification: no owned SKIP. The farm inventory records unchanged lane guards, platform/capability/opt-in guards and environment absences; all environment-absence packages received the native floor top-ups. Every one of the 272 cmd/gc SKIP observations was independently reproduced at the pinned base in its matching unit, integration or exec-simulation variant. All 172 unique cmd/gc source sites are UNCHANGED (zero touched sites). Shared hunks are callsite comments, new test-local orphan fixtures, and the differential fixture tick call; the base comparison measures their lack of effect on skipped neighbors. No changed helper exists outside cmd/gc; other packages' skipped paths are untouched. Full reasons and native residual SKIPs stay in the inventories/logs, rather than being counted as passes.
```
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a04, head rbe-a06)
COMPARE-SUMMARY head_skips=272 judged=272 pre-existing=272 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```
The exec variant comparison uses exactly //cmd/gc:gc_sim_exec_test (GC_V2_SIM_LEAF=exec); ordinary //cmd/gc:gc_test alone cannot reproduce its capability guards. Preliminary comparison/setup outputs are retained; compare-final.txt is the completed proof.

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 6.85
run_max_load: 9.29
run_mean_load: 8.78
run_readings: 6
Load fields above describe the native floor. Core farm admission was immediate (25 GiB floor, cap 2); its slot was released before the floor. The latency lane measured both named budgets under a clear probe (10-second probe wait). Windows cross-compile load: start 7.87, max 16.14, mean 12.50, 7 readings, no wait (threshold 15).

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.k9oynjs6 16499ebb1b265d7b15c14fc87af8e6320a718c7b 424fdf84a8b5379f27f90d187f77791898c6617c fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.
ci_required_accounting:
```
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/ci-required/runner-policy.log
changes | LOCAL-PASS | ci_required_triggers.py; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/ci-required-closure.txt
credential-provider-windows | NOT-TRIGGERED | if: needs.changes.outputs.credential_provider == 'true'; filter credential_provider no match; closure row retained
pack-gate | NOT-TRIGGERED | if: needs.changes.outputs.packs == 'true'; filter packs no match; closure row retained
windows-lane | LOCAL-PASS | workflow run commands (Windows build, Windows test compile, analyzer build/test compile, Darwin build/test compile), behind fresh-tree/load/isolation/detached wrappers; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/ci-required/windows-lane-result.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | native Windows runner; own import closure (both workflow package lists, Windows selector/verify tool, explicit herdr test), 98 module package directories, changed reach none; /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/ci-required/native-windows-reach.json
```
windows_reach: credential-provider-windows none (not triggered); windows-lane-test none (own closure, 98 module packages).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
The gate authorizes PR-open. Merge requires CI / required green on the exact PR head and the deferred native Windows job successful (or skipped only by its own false path filter).

Acceptance mapping:
Acceptance mapping for ga-8uf72n, source 424fdf84a8b5379f27f90d187f77791898c6617c, canonical merge 20e13a6e8bf202bbb8ae9c4b8cb1926af50d789f. Mapping verified against the completed suite.

- Delta/backstop split: cmd/gc/orphan_release_lane.go defines the lazy sync.Once lane, mutex-protected pending identities and published inputs, single-flight backstop, and safeTick background ticker. route_recovery.go starts the backstop loop alongside the existing delta lanes.
- Delta trigger and steady-state work: observeSessions diffs complete open-session observations. deltaPass returns before planning or store reads with no pending identity; partial inputs requeue pending identities. runOrphanReleaseDelta in city_runtime.go publishes the tick snapshot and runs only queued assignees. Existing tick release events/filtering remain at the call site.
- Low-minute cadence: default backstop interval five minutes, partial retry two minutes. TestOrphanReleaseLane_CadenceIsLowMinutes and BackstopScheduling pin the timing; BackstopLoopReArmsPastItsStartupPass pins recurrence. Missing publication, partial inputs and quiescence retain work.
- Published wake protection: orphanReleaseInputs.clone copies sessions, assigned-work slices and bead metadata, and maps.Clone copies protected keys. Both delta and backstop pass the protected set through the existing live/conditional release loop. PublishedSnapshotIsACopy exercises copy ownership.
- Extended correctness test: the real tick callsite test now queues W1/W2/W3 and requires the true orphan W3 to release while retaining live W1 and wake-protected W2. The two reviewer-added tests use a manual session so other gates cannot retain W2: an empty-set control releases W2; publication retains it; mutating the caller's map cannot change the published set; the real tick's protected set reaches both its delta and a subsequent backstop.
- Sequencing / deploy-stage PR note: draft PR body says the lane supersedes interim cadence PR #6673 and that it must be closed or dropped rather than merged after this change. That PR has not been read or mutated during this gate. Verify the opened PR's body before reporting PASS/handoff.

Single theme: 13 files, all cmd/gc, concern orphan-assignment release and its callsites/tests. The one-shot and v2 paths retain their full-sweep behavior; changed calls there adapt the removed trace callback parameter. Review ga-zle0yxw has verdict pass and no unresolved HIGH finding; its nonblocking followups are retained in review notes.

PR sequencing note: this lane supersedes the interim cadence gate in PR #6673. Once it lands and is trusted, close or drop #6673 rather than merging that interim gate after this lane. No action was taken on #6673. The published body is read back before clearance/handoff.

Compact execution record:
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/remote","gate_base":"16499ebb1b265d7b15c14fc87af8e6320a718c7b","gate_head":"424fdf84a8b5379f27f90d187f77791898c6617c","admission":{"class":"remote","floor_gib":25.0,"free_gib":55.61117935180664,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"16499ebb1b265d7b15c14fc87af8e6320a718c7b","head":"424fdf84a8b5379f27f90d187f77791898c6617c","merge":"20e13a6e8bf202bbb8ae9c4b8cb1926af50d789f","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"155d37dcd9eaf05efc0513d126c7bb3ff3d1a045bf6f64b4bf7bdc1b28a5f0c4"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1476.399},"farm_test_seconds":14257.426,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":50.096,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=58.57 load5=49.18 load15=21.90 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=49.56 load5=47.56 load15=21.66 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=49.56 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 34.11 44.08 21.20 10/934 41262"],"window":{"readings":6,"max_load1":"49.56","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":47236}},"log_dir":"/home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":6.85,"run_max_load":9.29,"run_mean_load":8.78,"run_readings":6,"wait_first_load":6.85,"wait_max_load":6.85,"wait_mean_load":6.85,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":101},"top_level_counts_by_reason_class":{"other":252,"environment-absence":54},"tests":{"elided_array":{"items":612,"bytes":241540}}},"test_cmd":{"elided_array":{"items":5,"bytes":2234}},"test_counts":{"PASS":166735,"FAIL":0,"SKIP":627},"diff_tests_executed":"diff_tests_executed:\n  TestBeadReconcileTick_OrphanReleaseCallSite_RetainsLiveAndWakeProtectedWork PASS (integration-packages-75f7330b9b673df65e4f.log, unit-7b779dc61ead4a4b202b.log)\n  TestCityRuntimeBeadReconcileTick_ReleasesTrimmedSeatClaimAfterClose PASS (integration-packages-12697e2ea0d32c278115.log, unit-5a9df316125cd0aeff2e.log)\n  TestLegacyRenamedRowOwnsAClaimUnderItsNamedRuntimeName PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-0e1499ad8e8a0a6b9d81.log)\n  TestOrphanReleaseLane_BackstopAlwaysReportsItselfAndItsAge PASS (integration-packages-830685c60d0c2dd88567.log, unit-cd6930bb0d0da8646500.log)\n  TestOrphanReleaseLane_BackstopDefersToPublishedSetWhenNoOtherGateRetains PASS (integration-packages-12697e2ea0d32c278115.log, unit-2bde55fab377f50b4739.log)\n  TestOrphanReleaseLane_BackstopHonorsQuiescence PASS (integration-packages-b72a67a2f9444af705e3.log, unit-5a9df316125cd0aeff2e.log)\n  TestOrphanReleaseLane_BackstopLoopReArmsPastItsStartupPass PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-10cc7795c0ec199a5530.log)\n  TestOrphanReleaseLane_BackstopRetainsLiveAndProtectedWork PASS (integration-packages-bc482d2ae768251ad47f.log, unit-f93a0ca96ccc61d0cae9.log)\n  TestOrphanReleaseLane_BackstopScheduling PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-263adabefbd9bcdb5787.log)\n  TestOrphanReleaseLane_BackstopSkipsWithoutCompleteInputs PASS (integration-packages-18745ddf7d62465654f5.log, unit-912ab643330b35bd0b6b.log)\n  TestOrphanReleaseLane_CadenceIsLowMinutes PASS (integration-packages-509ef0a6cd81866833cc.log, unit-2f2647bcbea0849ea83d.log)\n  TestOrphanReleaseLane_DeltaNarrowsToQueuedAssignees PASS (integration-packages-cb110414c557c0928e82.log, unit-fd5e3580c03ca31d577c.log)\n  TestOrphanReleaseLane_ObserveSessionsQueuesVanishedAssignees PASS (integration-packages-568812e4d525bdd1f974.log, unit-7b779dc61ead4a4b202b.log)\n  TestOrphanReleaseLane_PublishedSnapshotIsACopy PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-088cc38d26d094729229.log)\n  TestOrphanReleaseLane_SteadyDeltaIssuesZeroStoreReads PASS (integration-packages-75f7330b9b673df65e4f.log, unit-88978a3e14c9f0ace1ab.log)\n  TestOrphanReleaseLane_TickDeltaFiresOnSessionTransition PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-23e7d9fc763496dd8095.log)\n  TestOrphanReleaseLane_TickPublishesAndDefersTheSweep PASS (integration-packages-e5330b8c981927473156.log, unit-f679cd2551fcc64525aa.log)\n  TestOrphanReleaseLane_TickSetReachesDeltaPassAndPublishedBackstop PASS (integration-packages-9326181a736eb30b71ca.log, unit-4d20b3d28497f844aa39.log)\n  TestReleaseOrphanedPoolAssignmentsWhenSnapshotsComplete_PartialSkipsCompleteReleases PASS (integration-packages-830685c60d0c2dd88567.log, unit-423c6a0da1986b90e9a7.log)\nGATE_TEST_EVIDENCE_RESULT ok: 19 diff-owned tests verified by name\n"}
```

Full execution.json retained: 6212 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/execution.json; SHA256 fa7f30e4430aabec063412f4f0fdc2dd77ec13e2376a9b84b33fd0a1b4cad63b.
Full farm skip inventory retained: 4898 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/remote/skip-inventory.json; SHA256 0c902eb8da99a0dedd258f7cec927aa153186a67b78813d4c2172c0c305b5219.
Full native floor retained: 1123 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/c3/evidence/remote/floor-topup.json; SHA256 0c0377635aeb8009570e43d7bac4c4a2dc5933c0fd727bb16d77ec33a20c07b8.
Full SKIP comparison retained: 274 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/skip-proof/compare-final.txt; SHA256 15c1ed1bdbd439cd728410c08a287ec146ead5ad54ea0e9abd3c6c66db4c54b5.
Full SKIP source-site proofs retained: 172 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/skip-proof/sites-merged.txt; SHA256 4062958a736057afa2bf81b7a835f962c19a6d9504ee6ac9e02b5e31a0d83d5a.
Full CI closure retained: 17 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/ci-required-closure.txt; SHA256 3279afc82362b8bee1c28368362352a3aee5a548155637e9394162f4ab0ea21d.
Full native Windows reach retained: 134 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-2k8zodjy-gate.m24rh5op/ci-required/native-windows-reach.json; SHA256 7d66fab81f6020c34f45db4de0057a8eca547ab94bb52388da5d35386892283c.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-2k8zodjy.c3/evidence
