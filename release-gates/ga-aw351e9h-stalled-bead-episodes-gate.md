**Verdict:** **PASS**

# Stalled-bead episode foundation (ga-aw351e9h)

Recorded: 2026-12-04T16:47:38.197220+00:00
reviewed_source: a4d277cd7942fcb46ec2e6688e9bc60e0f0661db
gate_head: a4d277cd7942fcb46ec2e6688e9bc60e0f0661db
gate_base: 05508c8c304c032314c2dd97eacbbc7b64f69b10
gate_merge_head: a0bfac713aed8fbb11b9d4a437cf36280c1526bd
merge_state: clean (origin/main@05508c8c304c032314c2dd97eacbbc7b64f69b10)
gate_base_kind: current-tip (pinned at this gate's start)
merge_validation: clean merged tree built, vetted and tested; merge-time freshness belongs to MPR.
source_branch: builder/ga-fh5571.1.4 (provenance only)
manifest: docs/PROJECT_MANIFEST.md absent; commands resolved from AGENTS.md, TESTING.md, Makefile, merged CI and canonical gate protocol.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer ga-52l7wl0z PASS at the exact source. Reviewer-added tests independently verified as a single additive test commit on 3f6206fdabd69f8403c36a740777e1fd32807ab7; reviewer-tests-check.txt. |
| 2 | PASS | All six acceptance criteria inspected and mapped in manual-criteria.json; all 30 changed tests PASS by name. Defaults/overrides/fallback and invalid durations, configured recipient, pure injected-clock detection, episode transitions, persistent Load/Save/Clear, store errors and target immutability are covered. External-package exported API test PASS. |
| 3 | PASS | Five fresh remote phases, measured latency, required split-strict and all 14 native-floor steps PASS. Skip proofs below; six CI leaf jobs accounted. |
| 4 | PASS | No unresolved HIGH/blocker in the PASS review. Explicit nonblocking foundation-only findings are tracked in ga-3a6w74xl: formula/API ownership and Save-disposition validation. First readers remain behind the live landing guards and that fix; pm-sequencing-live.json. |
| 5 | PASS | Assigned and merged source worktrees clean before gate-record creation; hooks-clean.json. Publication also requires a clean isolated branch after its gate-only commit; that check is recorded on the bead before push. |
| 6 | PASS | Merged-tree isolated bazel build --config=remote-exec --noremote_local_fallback //... built/vetted all 1516 targets, exit 0; c6-output.txt. Hooks disabled only for the scratch merge commit. Exactly one EscalationTo field and EscalationRecipient method in the merged tree; none on pinned main before this feature. |
| 7 | PASS | One feature: stalled-bead threshold/detection/episode foundation, including registration, ownership and config. Six source commits/26 source files; validator/rework siblings independently confirmed. ancestry-proof.json and scope-siblings.json. |

reviewer_tests_verified: 3f6206fdabd69f8403c36a740777e1fd32807ab7 -> a4d277cd7942fcb46ec2e6688e9bc60e0f0661db files=internal/beadstall/stalled_bead_api_test.go
policy_lane: PASS — make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix'; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary.
drift_lane: PASS — make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback', git diff --exit-code; make check-schema and git diff --exit-code docs/reference/.
fast_lane: all lanes ran before suite, each in its own fresh view, through gate-base.sh run; fastlane-output.txt pins 05508c8c304c032314c2dd97eacbbc7b64f69b10.
hooks: make check-hooks PASS; normal publication commit keeps .githooks active.
known_red_precheck: proceed nothing-known-red; check-routed-test-rows green, stale tracker ga-1ptv4jey noted; known-red-precheck.txt.
heavy_mode: none
ci_lane_run: n/a (no CI-config diff)
waiver_ref: none
failure_attribution: none (no failed test or gate criterion)
test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: none
criterion3_valid: true
test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-aw351e9h GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.0G8FM7Jv --base 05508c8c304c032314c2dd97eacbbc7b64f69b10 --bead-json /var/tmp/gc-heavy-gate/runs/ga-aw351e9h.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-aw351e9h.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-aw351e9h.c3/evidence
test_counts: PASS=162823 FAIL=0 SKIP=612 (top-level Go results in 573 retained primary logs; subtests separately proved).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-aw351e9h.c3/evidence/remote/logs
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 16, "results": 16, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 430, "results": 430, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 49.501914978027344, "waited_seconds": 0.001}
farm_test_seconds: 17187.607
owned_topup: []
skip_inventory: 598 primary remote and 72 native skip events; 670 individually justified; 313 unchanged sites; no diff-owned skip. Canonical inventory in execution record; full per-event proof linked below.
floor_topup: complete=true, 14/14 steps exit 0; /var/tmp/gc-heavy-gate/runs/ga-aw351e9h.c3/evidence/remote/floor-topup.json and floor-logs/.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 13.24
run_max_load: 14.08
run_mean_load: 13.52
run_readings: 7
floor_load: {"read_errors": 0, "run_max_load": 14.08, "run_mean_load": 13.52, "run_readings": 7, "run_start_load": 13.24, "threshold": 15, "wait_first_load": 13.24, "wait_max_load": 13.24, "wait_mean_load": 13.24, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
remote_slot: released before native floor.
latency_leg: {"attempts": [{"attempt": 1, "probe_verdict": "clear", "rc": 0, "window": {"max_load1": "49.10", "over_threshold": 0, "readings": 6, "threshold": 50}}], "complete": true, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1503.504, "ok": true, "owed": true, "reason": "the change touches cmd/gc/beads_provider_custom_types_env_test.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.3.4 bin=/home/jaword/.local/bd-versions/v1.3.4/bd reports='bd version 1.3.4 (7ef2fd05e: HEAD@7ef2fd05eb0c)' ref_check=match:7ef2fd05e origin=preexisting pin_source=/var/tmp/gc-merge-validate.0G8FM7Jv/deps.env displaces='bd version 1.3.2 (9b65b9e19)'
platform_lane_log: n/a (no Windows-tagged diff-owned test)

```text
diff_tests_executed:
  TestGcBeadsBdInitKeepsMetadataAndReseedsForcedOnRetryAfterForcedFallback PASS (integration-packages-9326181a736eb30b71ca.log, unit-423c6a0da1986b90e9a7.log)
  TestGcBeadsBdInitMetadataOnlyFallsThroughToForcedBdInitWithPinnedDatabaseWhenSchemaMissing PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestGcBeadsBdInitRetriesPlainInitWhenSchemaStillMissingAfterSuccess PASS (integration-packages-12697e2ea0d32c278115.log, unit-637c74c578a2b17fc654.log)
  TestGcBeadsBdInitWaitsForSchemaVisibilityBeforeRuntimeRepair PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-27b23e708b477fce4dad.log)
  TestRegisterProviderOwnedScopeCustomTypesMergesAnExistingList PASS (integration-packages-cb110414c557c0928e82.log, unit-23e7d9fc763496dd8095.log)
  TestIsReadyExcludedType PASS (integration-packages-999a89ecc5b3d09abdd4.log, unit-8c9c804909a3bb579837.log)
  TestDefaultThresholdsCoverEveryPriorityAndFallback PASS (unit-bd4653bd01539bd871b0.log)
  TestDetectStalledBeadMissingPriorityReportsP2 PASS (unit-bd4653bd01539bd871b0.log)
  TestDetectStalledBeadUsesInjectedClockAndExactBoundary PASS (unit-bd4653bd01539bd871b0.log)
  TestEpisodeStoreClearMissingDoesNotCreateTrackingWork PASS (unit-bd4653bd01539bd871b0.log)
  TestEpisodeStoreCorruptMetadataReturnsContext PASS (unit-bd4653bd01539bd871b0.log)
  TestEpisodeStoreLoadsTheNewestEpisodeFirst PASS (unit-bd4653bd01539bd871b0.log)
  TestEpisodeStorePropagatesStoreErrorsWithContext PASS (unit-bd4653bd01539bd871b0.log)
  TestEpisodeStoreRefusesATrackerForAnotherBead PASS (unit-bd4653bd01539bd871b0.log)
  TestEpisodeStoreRoundTripsAndClearsMetadataBackedState PASS (unit-bd4653bd01539bd871b0.log)
  TestEpisodeStoreSaveAfterClearPreservesHistoryAndStartsFresh PASS (unit-bd4653bd01539bd871b0.log)
  TestEpisodeStoreTrackingNeverBecomesReadyOrMutatesTarget PASS (unit-bd4653bd01539bd871b0.log)
  TestEpisodeTransitionsAlertOncePerUpdatedAtEpisode PASS (unit-bd4653bd01539bd871b0.log)
  TestEpisodeTransitionsClearWhenStallEnds PASS (unit-bd4653bd01539bd871b0.log)
  TestExportedSurfaceDrivesAnEpisodeFromAnotherPackage PASS (unit-bd4653bd01539bd871b0.log)
  TestResolveThresholdsFailsClosedOnInvalidConfig PASS (unit-bd4653bd01539bd871b0.log)
  TestResolveThresholdsLayersDefaultsOverridesAndFallback PASS (unit-bd4653bd01539bd871b0.log)
  TestThresholdsAllowExplicitOverrides PASS (unit-bd4653bd01539bd871b0.log)
  TestComposeStalledBeadsSection PASS (unit-4bbf1267e0c4ccc54042.log)
  TestSessionEscalationRecipient PASS (unit-4bbf1267e0c4ccc54042.log)
  TestStalledBeadsInvalidOverridesHaveContext PASS (unit-4bbf1267e0c4ccc54042.log)
  TestStalledBeadsOverrides PASS (unit-4bbf1267e0c4ccc54042.log)
  TestClassifyGoldenTable PASS (unit-4ce75f592ee4d3f961fd.log)
  TestControllerOwned PASS (unit-4ce75f592ee4d3f961fd.log)
  TestCustomTypesCheck_RequiredTypesComplete PASS (unit-7bce503b7c011c7475f3.log)
GATE_TEST_EVIDENCE_RESULT ok: 30 diff-owned tests verified by name
```

not_owned_skip_evidence: /var/tmp/gc-deploy-ga-aw351e9h.9pho2p57/not-owned-skip-evidence.json; each event includes full printed reason, raw log line references, ownership/site output, all three shared-hunk entries and six-tag import reach, plus required base comparison.
shared_test_inputs: cmd/gc/beads_provider_lifecycle_test.go, internal/beadstall/stalled_bead_api_test.go, internal/beadstall/testenv_import_test.go (one SHARED-HUNK each). Only cmd/gc and internal/beadstall test binaries reach a changed shared package; the new beadstall tests all PASS.
skip_justification: 261 reached primary remote skip events freshly reproduced at exact base: unit gc_sim_exec_test 4, unit gc_test 189, integration-packages gc_test 68; all three official compare-skips results exit 0. Raw BEPs/logs retained in raw-base-skips/ and comparisons in base-skips/.
native_skip_justification: 36 reached cmd/gc events freshly reproduced at exact base, same canonical native command and scrubbed environment/bd pin; official comparison exit 0; native-skip-comparison.json. Private /var/tmp TMPDIR recipe matched the current floor and baseline temporary directory removal was verified.
other_skips: unchanged skip site/function and environment/lane guard; no changed shared test package reaches these binaries under any of six tag sets. Per-event rationale and measured closure in the proof above.
raw_reason_corrections: 0; canonical execution, raw logs, counts and statuses untouched.
floor_runtime: post-fix pack runtime; no remote/go-tmp directory; push-gate-lock self-test 67 passed/0 failed. Pack revision at launch in pack-commit.txt.
delta_gate: {"applied": false, "base": "05508c8c304c032314c2dd97eacbbc7b64f69b10", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "a4d277cd7942fcb46ec2e6688e9bc60e0f0661db", "merge": "a0bfac713aed8fbb11b9d4a437cf36280c1526bd", "mode": "shadow", "phases": {}, "plan_sha256": "caf64141af8fd69243ac73188cc7e6b1bfc40b50ff6abd1e371c3e703d241126", "prior": null, "reason": "not-gate-pr", "tests": {}}

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.0G8FM7Jv 05508c8c304c032314c2dd97eacbbc7b64f69b10 a4d277cd7942fcb46ec2e6688e9bc60e0f0661db fork
ci_required_workflow_blob: fbfaf408ae3231abc3cf786065b880f3e49fed47
ci_required_leaf_count: 6; tool run after suite; suite_mode=full. Exact MATCH/TRIGGERED rows: ci-required/closure.txt.

| ci_required_accounting | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained file> python3 .github/workflows/scripts/runner_policy.py; exit 0; ci-required/runner-policy-command.json and runner-policy.log. |
| changes | LOCAL-PASS | Post-suite closure command above, exit 0; ci-required/closure.txt. |
| credential-provider-windows | DEFERRED-TO-PR-CI | reason=non-linux-runner; blacksmith-4vcpu-windows-2025. windows_reach.sh exit 0 with empty output; ci-required/credential-windows-reach.json, full stderr retained. |
| pack-gate | LOCAL-PASS | Both literal CI run blocks and step environment, including retries/timeouts, in ci-required/pack-gate-plan.json and pack-gate.sh; exit 0; pack-gate-output.txt. Registry Git/HTTP precondition probes exit 0 with verbatim stderr retained in pack-preconditions.json. |
| windows-lane | LOCAL-PASS | Four literal Windows/macOS build and test-compilation blocks, preserving tools/nogo working-directory; ci-required/windows-lane-plan.json and windows-lane.sh; exit 0; windows-lane-output.txt. |
| windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; blacksmith-4vcpu-windows-2025. Own seven-root Windows test-binary closure, both committed lists/default+integration tags; reached inputs below, both Windows vet runs exit 0; ci-required/windows-native-reach.json and windows-vet-output.txt. |

windows_reach: credential-provider-windows=none (helper exit 0); windows-lane-test=examples/bd/assets/scripts/gc-beads-bd.sh, internal/beads/beads.go, internal/beads/custom_types.go, internal/config/BUILD.bazel, internal/config/compose.go, internal/config/config.go, internal/config/validate_durations.go, internal/coordclass/owned.go. Its own reach computation includes assets and BUILD inputs, not just Go files.
windows_vet: GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet <seven native-job roots>, default and -tags=integration, both exit 0; exact commands in ci-required/windows-vet-plan.json; detached fresh-tree/load-gated isolation. This proves build/vet; native execution remains deferred.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
merge_ready_requirement: CI / required green on the exact PR head, and both deferred Windows jobs success (or skipped solely for their own false path filter). Gate PASS authorizes PR publication; MPR owns the merge.

post_merge_PM_callback: pending actual main landing. Send gascity/pm the actual final main SHA and exported-surface proof taken on that commit (go doc -all ./internal/beadstall), then let PM independently verify before releasing ga-yxm7t78. ga-3a6w74xl and its landing guard ga-15hgdm9w must clear before ga-fh5571.1.5/.6 land. Build/review/local tests do not release them.
cross_deploy: ga-abyvypew withdrawn in favor of rebuild ga-bm5zn7rd. Exactly one EscalationTo field/method/schema/docs copy; whichever feature lands second drops its duplicate through normal reviewed rework and re-runs the gate. Carry this to MPR; the deployer never rebases or resolves it.

Full execution record retained: 5957 lines; /var/tmp/gc-heavy-gate/runs/ga-aw351e9h.c3/evidence/execution.json; SHA256 26d26fce71185fe07731b3156eb3b1fd8ce66f812be6cb1fb7da11179e3a384c.
Full concise execution summary retained: 281 lines; /var/tmp/gc-deploy-ga-aw351e9h.9pho2p57/criterion3-summary.json; SHA256 2d2af1ef42abce370b454d44f71bb50a3a8bb540c97e93f8af1567d3e6cf5a92.
Full per-event skip proofs retained: 41480 lines; /var/tmp/gc-deploy-ga-aw351e9h.9pho2p57/not-owned-skip-evidence.json; SHA256 ee6427a9ae0fd834aa7274a1d795502383dc82a292b20309df65b594334dbf5a.

Evidence root: /var/tmp/gc-deploy-ga-aw351e9h.9pho2p57

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-aw351e9h.c3/evidence
