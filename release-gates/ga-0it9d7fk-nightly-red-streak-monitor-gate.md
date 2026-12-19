**Verdict:** **PASS**

Release gate for ga-0it9d7fk: configured scheduled workflow red-streak monitor.

Reviewed source: `47c9bf6413dafe550fd58dfffc92c94a7b30c013`.
gate_base: `7b8fe12c52201372714904511380f9d423a01ca2`
gate_head: `47c9bf6413dafe550fd58dfffc92c94a7b30c013`
validation_commit: `90a7b58c03aff35a61a40d68d2bec86567f863ca`
validation_tree: `a82598a883717ddacfe30322ae624898023d0542`
DEPLOY_MODE: remote; BASE_REF: origin/main; gate_base_kind: current-tip.
merge_state: clean (origin/main@7b8fe12c52201372714904511380f9d423a01ca2)
merge_validation: the clean merged result was built, vetted and tested; merge authority verifies the actual merge head.

No PROJECT_MANIFEST.md exists in this checkout. Commands follow TESTING.md, Makefile, the gated CI workflows and the deployer release criteria.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-ba534vdh closes pass on the exact reviewed source; no carryover or reviewer-added-test substitution. |
| 2 | Acceptance | PASS — AC2–AC9 checked in the CLI, config and redstreak implementation and the 44 owned tests below. AC1 (scheduled city Order) is explicitly descoped to open HQ gm-2u1ilc by the recorded mayor ruling, independently re-read; no scheduler or production deployment is claimed. |
| 3 | Tests and CI accounting | PASS — canonical full-suite remote chain, clear-probe latency, split-strict and all local floor steps; complete SKIP evidence and CI leaf accounting below. No waiver. |
| 4 | High-severity review findings | PASS — no unresolved high findings in the exact-source passing review; its prior validation defect is fixed and tested. |
| 5 | Clean tree | PASS — validation checkout has no tracked or untracked change; the gate record is the sole publication addition. Final committed-branch cleanliness is verified at publication. |
| 6 | Merge state/build/vet | PASS — clean merge against the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... succeeded over 1536 targets, including nogo. |
| 7 | Single theme | PASS — configuration, GitHub history client, CLI episode lifecycle, generated docs/census/BUILD data and tests all serve the same monitor. No independent feature bundled. |

## Acceptance evidence

- Aggregate-job conclusions and scheduled completed runs: history/client contract tests; workflow-level verdicts do not decide an episode.
- Streak reconstruction, 27-run backfill, first-run identity and workflow separation: history and CLI contract tests.
- Threshold creation, idempotent updates, recurrence after manual close and recovery without auto-close: CLI episode tests.
- Configurable route, priority, thresholds, job identity and activation cutoff: config validation and load-path tests.
- Errors, stalled calls, invalid timeouts and incomplete job pages: client and CLI tests.
- The dry-run prints counts/latest run ID and mutates no bead. Notify remains accepted/validated but unused.
- No new notification channel, persistent counter/database, PID/lock/status file or required-check change.

## Fast lane and test evidence

fast_lane: PASS 2026-12-15T15:35:26Z, before criterion 3.
policy_lane: make lint with remote nogo flags -> PASS; gate-base.sh pinned the base.
format_lane: bazel test //:go_format_test -> PASS.
shell_guards: check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary -> PASS.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code -> PASS.
known_red_precheck: proceed reason=nothing-known-red; check-routed-test-rows is green (ga-1ptv4jey is stale, not an attribution).
test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.yKYTeD --base 7b8fe12c52201372714904511380f9d423a01ca2 --bead-json /var/tmp/gate-ga-0it9d7fk.pdH1vb/deploy-bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-0it9d7fk.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-0it9d7fk.c3/evidence
test_cmd_scope: full-suite
test_counts: {"FAIL": 0, "PASS": 167349, "SKIP": 630}; counts are the canonical retained-log reader's result-line counts, not unique-test totals.
test_exec_mode: remote-exec
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 97, "results": 97, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 453, "results": 453, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 45.855987548828125, "waited_seconds": 0.001}
farm_test_seconds: 15202.879
delta_gate: {"applied": false, "base": "7b8fe12c52201372714904511380f9d423a01ca2", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "47c9bf6413dafe550fd58dfffc92c94a7b30c013", "merge": "90a7b58c03aff35a61a40d68d2bec86567f863ca", "mode": "shadow", "phases": {}, "plan_sha256": "40549b7033e00962a3139f73cf23fd003288f3c56c5d8b0cb55c90975f7307ac", "prior": null, "reason": "not-gate-pr", "tests": {}}
heavy_mode: none
failure_attribution: none — no source test failed.
waiver_ref: none
ci_lane_run: n/a (no CI-config change).
platform_lane_log: n/a (no Windows-only owned test).
external_lane: n/a (none named by the bead).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0it9d7fk.c3/evidence/remote/logs
diff_owned_evidence: /var/tmp/gate-ga-0it9d7fk.pdH1vb/diff-owned-explain.txt
test_bd: GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.yKYTeD/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'
phase_test_commands: ["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0it9d7fk.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0it9d7fk.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0it9d7fk.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0it9d7fk.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0it9d7fk.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"]

diff_tests_executed:
```text
diff_tests_executed:
  TestGitHubRunsEvaluateBoundsAStalledGitHubCallAndWritesNothing PASS (integration-packages-cb110414c557c0928e82.log, unit-3d6d3036a2f5902472b5.log)
  TestGitHubRunsEvaluateContractBreakBehindGreenStreakCreatesNoEpisodeAtThresholdOne PASS (integration-packages-bc482d2ae768251ad47f.log, unit-27b23e708b477fce4dad.log)
  TestGitHubRunsEvaluateCreatesNewEpisodeAfterManualCloseWhileStillRed PASS (integration-packages-75af79934639abaae69c.log, unit-f679cd2551fcc64525aa.log)
  TestGitHubRunsEvaluateCreatesNewEpisodeAfterRecoveredIncidentWasClosed PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-23e7d9fc763496dd8095.log)
  TestGitHubRunsEvaluateCreatesNothingBeforeThresholdOrForGreenHistory PASS (integration-packages-821a75e4a503601af052.log, unit-cd6930bb0d0da8646500.log)
  TestGitHubRunsEvaluateDoesNotOpenAnEpisodeOnAnUnfinishedRun PASS (integration-packages-830685c60d0c2dd88567.log, unit-1ab526405ace21879f85.log)
  TestGitHubRunsEvaluateDoesNotPartiallyWriteWhenAnotherMonitorFails PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-4d20b3d28497f844aa39.log)
  TestGitHubRunsEvaluateDryRunDoesNotMutateBeads PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-64014bc0bb3833bc198c.log)
  TestGitHubRunsEvaluateDryRunReportsEachMonitorOnStdout PASS (integration-packages-18745ddf7d62465654f5.log, unit-637c74c578a2b17fc654.log)
  TestGitHubRunsEvaluateEpisodeKeepsTheIncidentsFirstRun PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-423c6a0da1986b90e9a7.log)
  TestGitHubRunsEvaluateHasABoundedTimeoutFlag PASS (integration-packages-75f7330b9b673df65e4f.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestGitHubRunsEvaluateIsIdempotentForSameRunAndUpdatesForNewRedRun PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-5a9df316125cd0aeff2e.log)
  TestGitHubRunsEvaluateKeepsWorkflowEpisodesIsolated PASS (integration-packages-e4245ddf6a37030111bc.log, unit-088cc38d26d094729229.log)
  TestGitHubRunsEvaluateLeavesExistingEpisodeUntouchedOnObservationFailure PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-2bde55fab377f50b4739.log)
  TestGitHubRunsEvaluateMarksAggregateContractErrorRedWithoutDuplicatingEpisode PASS (integration-packages-509ef0a6cd81866833cc.log, unit-2ef13e1b6898c5544764.log)
  TestGitHubRunsEvaluateRecordsRecoveryWithoutAutoClosing PASS (integration-packages-074fc6c34a1fb2577127.log, unit-10cc7795c0ec199a5530.log)
  TestGitHubRunsEvaluateRejectsANonPositiveTimeoutUpFront PASS (integration-packages-b72a67a2f9444af705e3.log, unit-d9e667428f972d067bd3.log)
  TestGitHubRunsEvaluateRejectsAnInvalidMonitorPriority PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-fd986cf5bab8709b8d45.log)
  TestGitHubRunsEvaluateRejectsUnknownMonitorBeforeCallingGitHub PASS (integration-packages-568812e4d525bdd1f974.log, unit-493754ea2d5b4d8858c8.log)
  TestLoadWithIncludesValidatesGitHubRunMonitors PASS (unit-4bbf1267e0c4ccc54042.log)
  TestParseGitHubRunMonitorsKeepsWorkflowConfigurationIsolated PASS (unit-4bbf1267e0c4ccc54042.log)
  TestValidateGitHubRunMonitorsChecksPriorityIsP0ToP4 PASS (unit-4bbf1267e0c4ccc54042.log)
  TestValidateGitHubRunMonitorsRejectsDuplicateIdentity PASS (unit-4bbf1267e0c4ccc54042.log)
  TestValidateGitHubRunMonitorsRejectsInvalidEnrollment PASS (unit-4bbf1267e0c4ccc54042.log)
  TestClientEvaluateFailsLoudlyOnAnIncompleteJobsPage PASS (unit-72d80c538bd4048a7927.log)
  TestClientEvaluateIgnoresARunThatHasNotCompleted PASS (unit-72d80c538bd4048a7927.log)
  TestClientEvaluateRejectsARunWithoutStatus PASS (unit-72d80c538bd4048a7927.log)
  TestClientEvaluateReturnsAnErrorWhenTheContextExpiresInsteadOfHanging PASS (unit-72d80c538bd4048a7927.log)
  TestClientEvaluateUnfinishedRunWithoutAggregateJobIsNotADataContractError PASS (unit-72d80c538bd4048a7927.log)
  TestClientListJobsReadsTheAggregateJobsOwnConclusion PASS (unit-72d80c538bd4048a7927.log)
  TestClientListRunsRequestsConfiguredScheduledWorkflow PASS (unit-72d80c538bd4048a7927.log)
  TestClientRejectsMalformedAPIDataAndCommandFailure PASS (unit-72d80c538bd4048a7927.log)
  TestClientRequestsAFullPageOfRunsAndJobs PASS (unit-72d80c538bd4048a7927.log)
  TestEvaluateHistoryAppliesActivationBoundaryBeforeAggregateContract PASS (unit-72d80c538bd4048a7927.log)
  TestEvaluateHistoryContractBreakExtendsAnActiveRedStreak PASS (unit-72d80c538bd4048a7927.log)
  TestEvaluateHistoryCountsConsecutiveAggregateConclusions PASS (unit-72d80c538bd4048a7927.log)
  TestEvaluateHistoryFirstRunIncludesAContractBrokenStreakRun PASS (unit-72d80c538bd4048a7927.log)
  TestEvaluateHistoryFirstRunIsTheFirstRunOfTheRedStreak PASS (unit-72d80c538bd4048a7927.log)
  TestEvaluateHistoryHasNoFirstRunWhenTheLatestRunIsGreen PASS (unit-72d80c538bd4048a7927.log)
  TestEvaluateHistoryReconstructsTwentySevenRunBackfill PASS (unit-72d80c538bd4048a7927.log)
  TestEvaluateHistoryReportsContractErrorBehindAnActiveSuccessStreak PASS (unit-72d80c538bd4048a7927.log)
  TestEvaluateHistoryReportsMissingOrDuplicatePostActivationAggregateJobAsRed PASS (unit-72d80c538bd4048a7927.log)
  TestEvaluateHistoryUsesAggregateJobVerdictAndOnlyScheduledRuns PASS (unit-72d80c538bd4048a7927.log)
  TestNewClientDefaultHTTPClientHasATimeout PASS (unit-72d80c538bd4048a7927.log)
GATE_TEST_EVIDENCE_RESULT ok: 44 diff-owned tests verified by name

```

split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1598.081, "ok": true, "owed": true, "reason": "the change touches cmd/gc/BUILD.bazel", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 58.125, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=51.82 load5=53.19 load15=27.67 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=10s load1=43.85 load5=51.44 load15=27.38 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=6 max_load1=43.85 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 29.07 47.12 26.70 8/1000 40515"], "window": {"max_load1": "43.85", "over_threshold": 0, "readings": 6, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
owned_topup: []
floor_topup: complete=True; all 14 steps exit0; load={"read_errors": 0, "run_max_load": 13.6, "run_mean_load": 12.52, "run_readings": 7, "run_start_load": 11.2, "threshold": 15, "wait_first_load": 11.2, "wait_max_load": 11.2, "wait_mean_load": 11.2, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}; remote_slot={"outcome": "released", "released": true}; detailed commands/logs in execution.json.
skip_inventory: /var/tmp/gate-ga-0it9d7fk.pdH1vb/skip-inventory-all-lanes.json; 886 observations including subtests and the separate strict lane.
skip_justification: all 320 source sites are UNCHANGED, line_in_hunk=no; 24 fresh pinned-base groups compare ALL PRE-EXISTING where changed shared helpers are reachable. The remaining packages cannot import any changed shared/helper directory under the six computed tag sets. No owned SKIP is excused.
not_owned_skip_evidence: per-observation source/reason/log map at /var/tmp/gate-ga-0it9d7fk.pdH1vb/skip-source-map.json; canonical site lines at /var/tmp/gate-ga-0it9d7fk.pdH1vb/skip-site-proof.txt; six-tag import closures and each shared/helper entry at /var/tmp/gate-ga-0it9d7fk.pdH1vb/shared-helper-reach.json; per-job base commands, BEP predicates and comparison rows at /var/tmp/gate-ga-0it9d7fk.pdH1vb/skip-base-proof.json.
The changed shared fixtures are confined to the new GitHub-monitor tests and the session field-scanner key allowlist. They do not alter unrelated skip guards; the base measurements cover every package that can reach them. Config additions are inactive without run_monitor entries; platform/tool/store-shape/opt-in guards below are unchanged.

Base comparison summaries:
```text
unit-8d0e68a87515 COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-2ed09a007542 COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-b9c244c6831e COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-3c96928dcd6f COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-82b9fad5f124 COMPARE-SUMMARY head_skips=108 judged=108 pre-existing=108 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-fa431076be05 COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-674856a7e3e2 COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-6ca1ceeffd5b COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-3831d873d0fc COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-57737fffa073 COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-6d9586c526b0 COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
acceptance-12c714393f38 COMPARE-SUMMARY head_skips=11 judged=11 pre-existing=11 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
acceptance-c080fb4f777a COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
acceptance-c56b3b0488a8 COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
acceptance-b98ddddfc59d COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages-3c96928dcd6f COMPARE-SUMMARY head_skips=13 judged=13 pre-existing=13 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages-674856a7e3e2 COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages-6d9586c526b0 COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages-931a6cd10157 COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages-57737fffa073 COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a04, head rbe-a13)
native-0 COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
native-8 COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
strict-06031928479f COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
strict-83fd5cd29e58 COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

The first strict BASE evidence directory was incorrectly mode0755, and RBE_RC_CHECK refused before any test. Its logs remain retained; a new mode0700 directory ran the same exact-source comparisons successfully. No failed test was attributed or re-run into a pass.

## Required CI jobs

ci_required_closure: /var/tmp/gate-ga-0it9d7fk.pdH1vb/ci-closure-fork.txt (fork/origin outputs independently computed and identical); workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | ci_required_triggers.py using the merged workflow and its matcher; shared filter matches, suite_mode full. |
| runner-policy | LOCAL-PASS | Exact workflow run commands, exit0, serialized detached/fresh/load-gated/isolated; /var/tmp/gate-ga-0it9d7fk.pdH1vb/ci-required/runner-policy-output.txt. |
| pack-gate | LOCAL-PASS | Exact workflow run commands, exit0, serialized detached/fresh/load-gated/isolated; /var/tmp/gate-ga-0it9d7fk.pdH1vb/ci-required/pack-gate-output.txt. |
| windows-lane | LOCAL-PASS | Exact workflow run commands, exit0, serialized detached/fresh/load-gated/isolated; /var/tmp/gate-ga-0it9d7fk.pdH1vb/ci-required/windows-lane-output.txt. |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows process tree tests; windows_reach.sh exits0 with empty changed-file output. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows tests. Independent Windows test-binary closure finds config inputs reachable from session and sling; both packages vet for Windows with default/integration tags, four calls exit0. |
windows_reach: credential provider none; native lane full closure /var/tmp/gate-ga-0it9d7fk.pdH1vb/native-windows-reach.json; vet logs /var/tmp/gate-ga-0it9d7fk.pdH1vb/ci-required/windows-native-vet-output.txt.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
This PASS authorizes PR opening. Merge requires CI / required and both native Windows jobs to succeed on the exact PR head.

## Execution records

evidence_root: /var/tmp/gate-ga-0it9d7fk.pdH1vb
canonical_execution: /var/tmp/gc-heavy-gate/runs/ga-0it9d7fk.c3/evidence/execution.json
retained_artifacts_manifest: /var/tmp/gate-ga-0it9d7fk.pdH1vb/retained-artifacts-manifest.json
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
policy:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.yKYTeD head=90a7b58c03af tree=a82598a88371 dir=/var/tmp/gc-fresh-tree.E6f3NW modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.yKYTeD,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=7b8fe12c52201372714904511380f9d423a01ca2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.E6f3NW
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=8.64 run_max_load=9.34 run_mean_load=9.34 run_readings=1 wait_first_load=8.64 wait_max_load=8.64 wait_mean_load=8.64 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-0it9d7fk.pdH1vb/fastlane/telemetry/gate.w1-2927042 sweeps=51 gaps=0 source_errors=0 unsupported=6 bytes=172708 overhead_cpu_ms=430
```
format-guards:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.yKYTeD head=90a7b58c03af tree=a82598a88371 dir=/var/tmp/gc-fresh-tree.CJRNov modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.yKYTeD,bazel-out,bazel-testlogs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=9.63 run_max_load=10.64 run_mean_load=10.64 run_readings=1 wait_first_load=9.63 wait_max_load=9.63 wait_mean_load=9.63 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-0it9d7fk.pdH1vb/fastlane/telemetry/gate.w1-3002848 sweeps=32 gaps=0 source_errors=0 unsupported=6 bytes=121535 overhead_cpu_ms=277
```
drift:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.yKYTeD head=90a7b58c03af tree=a82598a88371 dir=/var/tmp/gc-fresh-tree.Nn69Dy modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.yKYTeD,bazel-out,bazel-testlogs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.64 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.64 wait_max_load=10.64 wait_mean_load=10.64 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-0it9d7fk.pdH1vb/fastlane/telemetry/gate.w1-3064964 sweeps=13 gaps=0 source_errors=0 unsupported=6 bytes=49573 overhead_cpu_ms=134
```

Ancestry scope guard PASS with confirmed monitor lineage ids; no stack and no cascade marker. Source branches are provenance only. No source rebase, reset, force-push, production deployment or merge was performed.

Execution environment: fresh-tree-run supplied clean tracked/untracked source views. The gascity isolation wrapper explicitly reported PASS-THROUGH (ambient environment retained); this record makes no clean-environment claim. The wrapper pinned the recorded bd and disabled interactive credential prompts.

Shared/helper ownership inputs (each covered by the retained six-tag closure and measured BASE comparisons):
```text
SHARED-HUNKS cmd/gc/cmd_github_runs_contract_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
SHARED-HUNKS cmd/gc/cmd_github_runs_rework_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
SHARED-HUNKS internal/redstreak/client_contract_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
SHARED-HUNKS internal/redstreak/client_status_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
SHARED-HUNKS internal/redstreak/history_contract_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
SHARED-HUNKS internal/redstreak/testenv_import_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
SHARED-HUNKS internal/session/fields_universe_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
```

Retained audit content hashes (sha256):
```text
0b19315267f89739ea43b8d06d8e3453dd7c2d6143cb19d0fe9928256faf5b64  /var/tmp/gate-ga-0it9d7fk.pdH1vb/skip-inventory-all-lanes.json
6ee6870a2042f1f80a83c1a0c876efb9bf46329c8388e9bf0290275228886b32  /var/tmp/gate-ga-0it9d7fk.pdH1vb/skip-source-map.json
19d865ac18ff050e89c27af14c0b9b8b777b370b22d5dc9ea629308786bbf049  /var/tmp/gate-ga-0it9d7fk.pdH1vb/skip-site-proof.txt
dfb2e019acb4c17bb27262c51b0ce64736c9cbeb31c32d1c52a275e184a6202b  /var/tmp/gate-ga-0it9d7fk.pdH1vb/shared-helper-reach.json
7cba6f22df73e78840e11a9c8350883bef28b07455b2273b7a9b9013fa0365a2  /var/tmp/gate-ga-0it9d7fk.pdH1vb/skip-base-proof.json
48b006741ce466eb249a01243e5fe8a537992c9fce0c3c32ac4f84bfe54e37ef  /var/tmp/gate-ga-0it9d7fk.pdH1vb/native-windows-reach.json
1fa8da2193f2691b72e845e5ec9ff6ea5d2efd8f31716ed05617acde93f7ab11  /var/tmp/gate-ga-0it9d7fk.pdH1vb/ci-closure-fork.txt
```


Publication hooks: mayor rulings gcg-33283073 and gcg-33325057 select GC_PRECOMMIT_DOCS=go for this record-only commit because the reviewed source pins the retired worker-env54ea. The normal docs hook passed on the first record commit (8.124s), and the remade record runs the same hook. Final commit logs: /var/tmp/gate-ga-0it9d7fk.pdH1vb/commit-qualified.

The completed full remote criterion-3 evidence qualifies for the standing guard-preserving gate-publish.sh path (gm-3wg97x/gm-23rebm), explicitly reaffirmed by mayor gcg-33325057. That publisher checks the known hook set and runs every identity hook, the beads chain and the push-ownership guard before skipping only the duplicate local suite. Its guard refusal prevents a push. Final publish logs: /var/tmp/gate-ga-0it9d7fk.pdH1vb/push-qualified. Direct hand-typed no-verify pushes remain prohibited.

The earlier normal native push invocation was stopped after shared-memory pressure, with no reported test failure; all logs remain retained. Its serial retry was stopped during its load wait after the qualified path was reaffirmed. Neither interrupted attempt replaces or weakens the full criterion-3 proof above. If a local Go suite is needed, LOCAL_TEST_JOBS=1 is required by mayor amendment gcg-33319937 until city fix gm-htza6l lands. No source rebase, platform override or test waiver.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0it9d7fk.c3/evidence
