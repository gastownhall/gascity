# Optional Kubernetes kind smoke release gate

**Verdict:** **PASS**

Deploy bead: ga-bc8u97b7. Evaluated 2026-11-30T02:51:44+00:00.
Reviewed source: `6bec235a3dea044406c74bd9271630ae6c2b7f60`. Branch: `deploy/ga-bc8u97b7-gate`. PR: https://github.com/gastownhall/gascity/pull/9626.
Deploy mode: remote; push remote: fork; base branch: main. docs/PROJECT_MANIFEST.md is absent; commands come from AGENTS.md, TESTING.md, Makefile and the actual workflows.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-2cfoa8mw records verdict: pass for the exact reviewed source. One reviewer pass is the configured requirement. |
| 2 | Acceptance criteria | PASS | AC1–10 are mapped below; live Docker CI and the independently recorded local Podman run cover real cluster claim/close. Complexity has zero growth. |
| 3 | Tests and required CI | PASS | Fresh full-suite remote evidence: 160142 PASS, 0 FAIL, 618 non-owned SKIP; all 38 owned tests PASS by name. All six required CI leaf jobs and the changed workflow passed. |
| 4 | No unresolved HIGH findings | PASS | 0 HIGH findings. Final review has no security blocker; the remaining shell style nit is outside the scoped corrective round. |
| 5 | Clean branch | PASS | Reviewed source checkout is clean; publication adds only this gate record. The commit and push checks enforce a clean final tree and retain the reviewed source. |
| 6 | Build and merge state | PASS | Clean merge on the pinned base; bazel build --config=remote-exec --noremote_local_fallback --keep_going //... passed with nogo. |
| 7 | One feature theme | PASS | All eight source commits implement or test the optional kind smoke lane. Accepted lineage IDs: ga-2uj3sh46, ga-cxzfu7g4, ga-auwwpqkb. No internal prompt/config paths. |

```text
merge_state: clean (origin/main@88ae6fd2f8d50d64911df6f149204ca129f688b8)
gate_base: 88ae6fd2f8d50d64911df6f149204ca129f688b8
gate_head: 6bec235a3dea044406c74bd9271630ae6c2b7f60
merge_head: faf910eb2c5b70bee5e1c83ba1da1c0d79a3299b
gate_base_kind: current-tip
merge_validation: merge result built and vetted here; MPR owns merge-time validation and the merge queue tests its merge group
fast_lane: PASS (before any suite setup or launch)
policy_lane: make lint (Bazel nogo), make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary -> PASS
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test -> PASS
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code -> PASS
known_red_precheck: proceed reason=nothing-known-red; ga-1ptv4jey guard passes on this merge tree
complexity: base and merge make complexity-check both rc=2, complete output identical; pinned complexity-diff: no threshold changes
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=160142 FAIL=0 SKIP=618 (top-level verdict lines summed across 573 retained logs; repeats across jobs are counted)
diff_tests_executed: 38/38 PASS; no owned SKIP, FAIL or MISSING
heavy_mode: none
failure_attribution: none
waiver_ref: none
owned_topup: []
floor_topup: complete; 16/16 steps exit 0; remote slot released before the native floor
latency_leg: measured, probe clear, both budget tests PASS on attempt 1
farm_test_seconds: 12629.126
test_log_dir: /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/criterion3/evidence/remote/logs
platform_lane_log: n/a (no Windows-tagged owned test)
deferred_to_pr_ci: none
not_covered: none
windows_reach: n/a (Windows jobs have actual CI-PASS evidence, no deferral)
load_threshold: 15
load_waited_seconds: 30
load_wait_timed_out: 0
run_start_load: 14.65
run_max_load: 17.17
run_mean_load: 16.27
run_readings: 8
```

The load fields describe the native floor; remote admission does not wait on host load. Admission, all phase BEP results, the worker pin and latency-probe load window are in the compact execution record below. All 557 farm test results were remote, first attempt, in phase windows, with neither cached flag.

## Acceptance evidence

| AC | Evidence |
|---|---|
| 1 | Owned contrib harness, one local/CI entry point; engine-selection and inventory provenance tests pass. |
| 2 | CI probe closed ci-2fj in 11s, independently verified by host-gc-bd-show; no model credential. |
| 3 | Workflow event/path matrix passes; draft PR routing and smoke ran successfully. Schedule registration and investigator enrollment remain the separate activation record ga-d1jggu84/ga-cxsrr9yy, not a pre-merge execution claim. |
| 4 | Advisory isolation and failure-visible summary tests pass; the workflow is outside ci-required. |
| 5 | Deadline, cancellation and cleanup tests pass; first CI smoke job wall 367s, build 216s, within its 40m job and 30m harness caps. |
| 6 | Pinned actions/tools, available-context and fork-safe credential-free probe tests pass. |
| 7 | Ownership/refusal/sanitization tests pass; CI cleanup reports no leftovers. |
| 8 | Missing-report, failure diagnostics and unanswered image-probe tests pass; downloaded CI artifact is explicit pass. |
| 9 | Derived mode-aware inventory tests pass; report: 13 applied, 1 unexercised, 0 removed-with-proof; necessity not measured. |
| 10 | Named RED/GREEN and three discriminating reviewer mutations are on the build/review lineage; fresh gate verifies all 38 owned tests. Independently inspected local Podman report on the reviewed source: 664s, ci-dmj closed in 22s, clean teardown (ga-6vfn1sy1). |

## Full-scope test command and skip accounting

Runner: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.kONFAb --base 88ae6fd2f8d50d64911df6f149204ca129f688b8 --bead-json /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/bead.json --owned /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/diff-owned.txt --run-dir /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/criterion3/evidence, launched by gate-detached-run.sh.

The generated phase commands retain these actual flags:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/criterion3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/criterion3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/criterion3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/criterion3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/criterion3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

skip_justification: the 618 raw skips are non-owned platform, explicitly gated/external-mode or unavailable-environment cases, inventoried by test, package, site and reason in execution.json. Every environment-absence case received a native top-up; remaining non-owned skips stay inventoried. scripts has no skipped test. The new kind test helpers have no TestMain/init or caller outside their own kind fixtures. For the 14 integration-package neighbours, every skip site is UNCHANGED, and the identical focused Bazel command at the pinned base and merge gives the same reason: 14/14 pre-existing, 0 new/reason-changed/owned. Raw logs are retained; comparison text removes only Go test2json SYN (0x16) line prefixes, with digest receipts. These focused checks establish skip provenance and do not replace the full suite.

Full skip comparison retained: 15 lines; /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/skip-compare.txt; SHA256 64ac115b24ad3110e1e6a5cddc6b5c9bc9ab629e177bd4973824bee68f48b9fe.
Full skip-site evidence retained: 41 lines; /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/skip-site-proof.txt; SHA256 e22249ed5f049d35e537360ddacae323474109c5f96000a48ec620996dc52241.
Full skip log normalization receipt retained: 19 lines; /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/skip-normalization.json; SHA256 8f034774ded09a92ca85d4818c0de4aa715e9c65036b0773cb391c49078b59c4.
Full diff ownership explanation retained: 111 lines; /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/diff-owned-explain.txt; SHA256 35c6d5cef07c6f8092f9e017f570d2c19ec998884cc35b821ab883026e28d6dc.
Full independent by-name verification retained: 44 lines; /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/by-name-verified.txt; SHA256 3def2429f13b1bfa2a3d78c98dc5cc51f2fbaa7f5b7533f7fac963d66866b8b8.

## CI-required closure

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.kONFAb 88ae6fd2f8d50d64911df6f149204ca129f688b8 6bec235a3dea044406c74bd9271630ae6c2b7f60 fork; workflow blob fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612; 6 LEAF jobs.

```text
diff 88ae6fd2f8d50d64911df6f149204ca129f688b8...6bec235a3dea044406c74bd9271630ae6c2b7f60: 11 changed files
  filter packs                no match
  filter credential_provider  no match
  filter shared               MATCH .github/workflows/k8s-kind-smoke.yml
suite_mode: full  (shared filter matched)

ci-required needs 7 jobs; transitive closure 7 jobs
job key                                  kind       runs-on                    trigger
runner-policy                            LEAF       linux                      EVERY-PR
changes                                  LEAF       linux                      EVERY-PR
check                                    AGGREGATOR linux                      EVERY-PR
  credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
  pack-gate                              LEAF       linux                      TRIGGERED  if: needs.changes.outputs.packs == 'true'
  windows-lane                           LEAF       linux                      EVERY-PR
  windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR

6 LEAF jobs need a status; the rest are rolled up through their needs.
```

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46341400143; exact reviewed head, job conclusion success. |
| changes | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46341400143; exact reviewed head, job conclusion success. |
| credential-provider-windows | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46341400143; exact reviewed head, job conclusion success. |
| pack-gate | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46341400143; exact reviewed head, job conclusion success. |
| windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46341400143; exact reviewed head, job conclusion success. |
| windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46341400143; exact reviewed head, job conclusion success. |

This CI-config diff qualifies for actual-CI accounting under criterion 3e. All six leaf jobs ran; no job is described as local, deferred or uncovered. The CI workflow blob is identical between the gate tree and the actual PR merge. The final record-only push still requires green CI on its own PR head before MPR merges.

ci_lane_run: DRAFT-PR, PASS: https://github.com/gastownhall/gascity/actions/runs/46341400515; Actions head `6bec235a3dea044406c74bd9271630ae6c2b7f60`, report synthetic merge `fc25e589adc8cd2184b6e36ce3c40fb9ada12e6b` (fetched and git-resolved). All route/smoke/summary jobs succeeded.
Full CI smoke report retained: 101 lines; /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/ci-kind-report/report.json; SHA256 55b9a48bc8f2008b5074410ecc5877eeefac8bf0bb797078a2d649f84d7a2a9d.

## Retained execution evidence

Full execution.json retained: 6083 lines; /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/criterion3/evidence/execution.json; SHA256 0c14d912290976a93cfb79ac5dedd98463890b239d8a6ef1f1bbfc96f7f65516.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/criterion3/evidence/remote","gate_base":"88ae6fd2f8d50d64911df6f149204ca129f688b8","gate_head":"6bec235a3dea044406c74bd9271630ae6c2b7f60","admission":{"class":"remote","floor_gib":25.0,"free_gib":52.33014678955078,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"88ae6fd2f8d50d64911df6f149204ca129f688b8","head":"6bec235a3dea044406c74bd9271630ae6c2b7f60","merge":"faf910eb2c5b70bee5e1c83ba1da1c0d79a3299b","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"3839fefca47515e91cfb36043e6a4d00a1c694574377ac428d748e5ae32a859e"},"test_exec_bep":{"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":12629.126,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":81.222,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=11.42 load5=15.10 load15=8.56 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=10 max_load1=29.54 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 27.35 19.09 10.34 5/1078 57472"],"window":{"readings":10,"max_load1":"29.54","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38935}},"log_dir":"/var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/criterion3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":30,"wait_timed_out":0,"run_start_load":14.65,"run_max_load":17.17,"run_mean_load":16.27,"run_readings":8,"wait_first_load":15.4,"wait_max_load":15.4,"wait_mean_load":15.03,"wait_readings":2,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":218624}}},"test_cmd":{"elided_array":{"items":5,"bytes":2074}},"test_counts":{"PASS":160142,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestKindSmokeBoundsConcurrencyAndArtifactRetention PASS (unit-ee115c844954da53d34d.log)\n  TestKindSmokeExportsRunnerPathsFromAStepBeforeTheyAreUsed PASS (unit-81d8a9af827e251f6b12.log)\n  TestKindSmokeForkSafePinnedRunnerAndCredentialFreeProbe PASS (unit-db0feb4ad70da6248282.log)\n  TestKindSmokeInventoryParsesQualifiedMarkersAndRejectsAmbiguity PASS (unit-9f907e0fea7ca680f21c.log)\n  TestKindSmokePortedInventoryBindsMarkersToDefectOwners PASS (unit-b0c13e82fd961ff4f637.log)\n  TestKindSmokeRemainsAdvisoryAndFailureVisible PASS (unit-9f907e0fea7ca680f21c.log)\n  TestKindSmokeRemovalRequiresPassingRelevantPath PASS (unit-9f907e0fea7ca680f21c.log)\n  TestKindSmokeReportKeepsBeforeReportFailureExplicit PASS (unit-81d8a9af827e251f6b12.log)\n  TestKindSmokeReportKeepsRunIdentityAndRejectsFalsePass PASS (unit-ee115c844954da53d34d.log)\n  TestKindSmokeReportNeverTreatsMissingEvidenceAsZeroWorkarounds PASS (unit-271bc77ad6715453dfe1.log)\n  TestKindSmokeReportRejectsMissingDuplicateAndMalformedInventoryIDs PASS (unit-db0feb4ad70da6248282.log)\n  TestKindSmokeRoutingUsesChangedPathsAndAlwaysRunsDaily PASS (unit-81d8a9af827e251f6b12.log)\n  TestKindSmokeSummaryDistinguishesAllowedPRSkipFromMissingSmoke PASS (unit-b0c13e82fd961ff4f637.log)\n  TestKindSmokeVerifiedNeededComesFromAFailedRemovalExperimentAtItsStage PASS (unit-b0c13e82fd961ff4f637.log)\n  TestKindSmokeVerifiedNeededIsNotMeasuredWithoutARemovalExperiment PASS (unit-ee115c844954da53d34d.log)\n  TestKindSmokeWorkaroundCountsFollowModeAndExecutedEvidence PASS (unit-db0feb4ad70da6248282.log)\n  TestKindSmokeWorkflowIdentityTriggersAndFailureInjection PASS (unit-271bc77ad6715453dfe1.log)\n  TestKindSmokeWorkflowUsesOnlyContextsAvailableAtEachKey PASS (unit-271bc77ad6715453dfe1.log)\n  TestKindHarnessAnImageThatIsGoneIsNotALeftover PASS (integration-full-35aa679f85944e59e6b9.log)\n  TestKindHarnessBoundsItsDownloads PASS (integration-full-65412ec6e874f54aa912.log)\n  TestKindHarnessBuildFailureStillReportsAndCleansOwnedResources PASS (integration-full-018c976b648ae474d224.log)\n  TestKindHarnessCancellationPreservesReportAndScopedCleanup PASS (integration-full-23490fe556f84649266a.log)\n  TestKindHarnessCannotPassOnOpenWrongOrUnreadableBead PASS (integration-full-35aa679f85944e59e6b9.log)\n  TestKindHarnessCleanupFailureStaysVisible PASS (integration-full-70578ef33af95a4bb214.log)\n  TestKindHarnessDoesNotReadAnUnansweredImageProbeAsGone PASS (integration-full-b2288f9e45f57dd8ece2.log)\n  TestKindHarnessExplicitClaudeModeRequiresCredentials PASS (integration-full-b2288f9e45f57dd8ece2.log)\n  TestKindHarnessHungToolStillYieldsReportDiagnosticsAndTeardown PASS (integration-full-5bb45aeaf433c2072f8e.log)\n  TestKindHarnessPinsTheRegistryImageByDigest PASS (integration-full-32d834be5a6949c28fca.log)\n  TestKindHarnessProbeClosesTheSpecificSlungBead PASS (integration-full-d41f611925a4b41fb744.log)\n  TestKindHarnessPublishesSanitizedDiagnosticsWithoutPIDState PASS (integration-full-0c1c194fca4897b865f3.log)\n  TestKindHarnessRefusedInvocationLeavesAnEarlierRunAlone PASS (integration-full-82ff0c4322b44203e167.log)\n  TestKindHarnessRefusesAnUnsafeStateDirectory PASS (integration-full-74361f5d5d8b4aa37563.log)\n  TestKindHarnessRefusesPreExistingResources PASS (integration-full-d0691e3dec42dbb78fd3.log)\n  TestKindHarnessRemovesOnlyImagesItTaggedAndNeverForcesRemoval PASS (integration-full-d41f611925a4b41fb744.log)\n  TestKindHarnessReusesBdAndDoltOnlyWithAVerifiedChecksum PASS (integration-full-8e315f95edb09e5631cb.log)\n  TestKindHarnessRunNamesAndCleanupRemainOwned PASS (integration-full-f2838e6b07067de452aa.log)\n  TestKindHarnessSelectsDockerAndPodmanWithoutCrossEngineCleanup PASS (integration-full-40a57ff329ade1bacee5.log)\n  TestKindHarnessSpentWindowDoesNotUncapAHostCommand PASS (integration-full-d0691e3dec42dbb78fd3.log)\nGATE_TEST_EVIDENCE_RESULT ok: 38 diff-owned tests verified by name\n"}
```

Build/fast-lane/complexity logs: /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/c6-build-rbe, /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/fast-lane, /var/tmp/gc-gate-ga-bc8u97b7.hU7SKA/complexity-{base,merge,diff}.log. Every fast-lane check ran in its own fresh view; FRESH_TREE_RECORD and GATE_BASE_RECORD lines are retained. make check-hooks confirms active hooks; the gate-record commit must pass the actual pre-commit hook before publication.

ICU 74 host check (no library-path overrides):

```text
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-bc8u97b7.c3/evidence
