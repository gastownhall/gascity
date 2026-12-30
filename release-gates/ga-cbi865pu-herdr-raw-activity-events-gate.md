# Release gate: attribute verified Raw-session activity and status

**Verdict:** **PASS**

PR-open clearance. Merge remains MPR authority after required CI and every triggered deferred job succeeds on the exact published head. Live herdr0.9.5 C-a/C-b canaries and programme P10 PhaseC remain unproven and separately scoped; no live,lab,cutover or workflow dispatch was performed.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Reviewed source | PASS | Round2 reviewer ga-ajz1h4yy PASS names the Git-resolved source below; no carryover, source repin or branch-tip substitution. |
| 2 | Acceptance | PASS | Behavior mapped below to the independently read implementation and fresh named tests. Scope:4 Go files,3 production files,359 production changed lines,1687 total Go changed lines,one design note and BUILD entry. Complexity zero growth verified; reviewed mutation results distinguished from fresh deploy evidence. |
| 3 | Full suite and CI jobs | PASS | 594 fresh remote test actions; complete canonical chain valid=true/exit0;27 owned tests and11 guards verified by name; native floor and latency complete; non-owned skip audit includes same-command BASE comparisons. Every CI-required leaf accounted below. |
| 4 | Review findings | PASS | Latest review: no blocker,major or unresolved HIGH. The explicitly removed live canary remains unproven,not a failed deploy criterion or claimed result. |
| 5 | Clean final branch | PASS | Canonical scratch clean; publication guards enforce exact reviewed source plus one gate-record commit, clean porcelain and preservation of unrelated role drafts before push. |
| 6 | Merge state and build/vet | PASS | Clean hooks-off canonical merge at pinned main; full Bazel build/nogo completed0 with prelaunch-proven remote executor. Output retained below. |
| 7 | One theme | PASS | Verified Raw-session activity/status attribution and its tests form one feature. The same-feature removal-only correction is accepted explicitly. Ancestry/cascade scope guard0; no unrelated theme or internal-doc contamination. |

## Identity

deploy_bead: ga-cbi865pu
build_bead: ga-8yic28h4
review_bead: ga-ajz1h4yy
reviewed_commit: 206590ecc15d64dfbd5c71ef3932b11e0b4d0b12
gate_head: 206590ecc15d64dfbd5c71ef3932b11e0b4d0b12
gate_base: c7fa90fab14525e904bd4b818fb461dbcfe6a583
canonical_merge: 357d34e9d89005e68da3d7556ce47c7412e3ea65
merge_state: clean (origin/main@c7fa90fab14525e904bd4b818fb461dbcfe6a583); files: none
gate_base_kind: current-tip
merge_validation: clean merge result built and tested here; MPR validates the actual merge head.
deploy_mode: remote; push_remote: fork
recorded_utc: 2026-12-17T07:13:29.537685+00:00
preflight: primary source-to-PR lookup returned no PR; normal deploy path.
manifest: docs/PROJECT_MANIFEST.md absent; supplied release criteria, repository TESTING.md,Makefile and gate conventions applied.

## Acceptance evidence

Activity polling and existing idle/revision rules: TestRawBoundSessionReportsPaneActivity, TestRawBoundIdleSessionReadsFrozenStamp, TestRawActivityPreservesStatusAndRevisionRules — named PASS in canonical/guard reader; source semantics inspected.
Sole shell claimant and conservative registry precedence: TestRawBindingNeedsOneClaimant, TestRawBindingRequiresShellMode, TestRawBindingTabMustNotConflict, TestRawNamedEntriesTakePrecedence, TestRawCollidingRegistryKeysStayUnattributed, TestRawDuplicateOrEmptyPaneCannotAttribute, TestRawBoundNoProbeForRejectedCandidates, TestRawUnboundUnnamedPaneStaysZero — named PASS in canonical/guard reader; source semantics inspected.
Read-only F6 root identity proof and reused-pane rejection: TestRawBoundOwnershipGuard, TestRawStaleSoleClaimantOnReusedPaneActivity, TestRawStaleSoleClaimantOnReusedPaneFrame, TestRawStaleSoleClaimantOnReusedPaneInitialListing, TestRawStaleSoleClaimantOnReusedPaneRelist, TestRawClearedOrReboundBindingStopsAttributing — named PASS in canonical/guard reader; source semantics inspected.
Fresh status proof, subscribe ordering and relist retirement: TestRawBoundSessionGetsStatusEvents, TestRawBoundSessionRelistSubscribesAndAttributes, TestRawFillFenceProofPrecedesSubscribe, TestRawFrameProofFollowsFrame, TestRawProofFollowsListing, TestRawRetireClearsSubscribedSoRelistReproves, TestRawRelistFailedProofForcesNoResubscribe, TestRawFrameProofStallRetiresFill — named PASS in canonical/guard reader; source semantics inspected.
Bounded proof and terminal compatibility: TestRawProofHangIsBounded, TestRawTerminalFramesStayUnattributed — named PASS in canonical/guard reader; source semantics inspected.
Existing named-session and binding behavior: TestActivityIgnoresUnnamedPanes, TestSessionEventsSkipUnnamedPanes, TestActivityCapabilities, TestListRunningOmitsUnnamedRegistryEntries, TestSessionEventStreamAttributesGCSessionName, TestSessionEventStreamRelistAttributesGCSessionName, TestBindPlacementRewritesRootIdentityPair, TestStartBindsRootIdentity, TestClassifyBinding, TestProviderRootIdentityUnknown, TestStartReplacesRestoredShellPane — named PASS in canonical/guard reader; source semantics inspected.

Ownership: read-only sidecar/pane/root PID-start identity proof. Legacy,unreadable,unverified,mismatched or reused ownership fails closed. Sole shell claimant,unique nonempty pane,tab compatibility and named registry precedence are exercised. Poll entries are rebuilt from fresh snapshots and proofs. No new provider API,event kind,config,role,registry naming,cache,retry or durable state.
Event scope: initial listing alone writes Raw fills; proof precedes subscribe and follows status-frame receipt. Relist does not open fills; stale proof clears fills and subscribed so later relist reproves. Each frame costs one serial uncached pane process-info call bounded at10s; no rate limit. This accepted effort tradeoff can delay other frames in the stream.
Raw terminal/exit/closed frames stay unattributed under Mayor ruling D-F7-4; normal resync/patrol recovers them. No end-to-end30s retirement bound claimed. D-F7-5 permits no wrong-session status residual.
Complexity: base/merge complexity-check each exit2 with byte-identical threshold rows; pinned-base complexity-diff exits0 without growth or deleted still-live function. Reviewer separately observed runCycle29to21. No threshold baseline changed.
Reviewed mutation evidence: builder reports28/28 compiling kills; reviewer independently killed QA,QB,QC,QE,QF. Original mutation directory no longer exists,so no retained original raw log or newly run deploy mutation is claimed. Source correction changes no surviving test body or production blob. Fresh canonical runtime evidence independently checks27 owned tests and11 guards.
Live C-a first later idle and C-b no reissued highest pane ID on herdr0.9.5: UNPROVEN,descoped by PM ga-abcsebuj option(a) to held ga-cahsdknn. P10 actual merge/deploy plus authorized lab PhaseC idle sleep/stall recycle remains programme-owned,not a deploy_stage_criteria or post_merge_criteria item. No live/native/lab/cutover operation authorized or performed.
Contract version: pinned herdr0.9.5 source contract. Source reread and actual live evidence required before validated version moves; no runtime upgrade detector added.
Landing callback registration only: after actual F7 merge,the final landing owner/mayor must send gascity/pm --notify naming ga-1z2slxea with merged PR,final reviewed/gated head,merge SHA and ancestry or squash-aware source/tree evidence. Explain any difference from reviewed source. A closed build/review/deploy is never landing proof; ga-1z2slxea remains OPEN and unclaimed.

## Build and fast lane

Prelaunch C6 classification: no-wait/executor-rc; remote rc installed before launch. Build cache hits are build evidence only,never fresh runtime credit.
INFO: Found 1531 targets...
INFO: Elapsed time: 232.254s, Critical Path: 206.15s
INFO: 29029 processes: 26117 remote cache hit, 2850 internal, 62 remote.
INFO: Build completed successfully, 29029 total actions
format_lane: pinned run-pinned-lint.sh -- make fmt-check PASS.
policy_lane: make lint with remote executor/no local fallback; check-release-dist-ignore,check-routed-test-rows,check-split-topology-rows,check-residency-boundary,check-hooks PASS.
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync then git diff --exit-code PASS.
complexity_lane: pinned gate-base.sh run of zero-growth base/merge/diff measurement PASS.
Every lane uses its own fresh view; host commands are load-gated and wrapped. Wrapper PASS-THROUGH and ambient GC names are recorded,without claiming separate environment scrubbing. Runtime readiness checked rootless Podman ping and ICU74; actual suite provisioning occurs inside the canonical runner.
known_red_precheck: known-red-precheck: proceed reason=rig-unknown (no --rig and no GC_RIG)

## Runtime evidence

criterion3_start_utc: 2026-12-17T06:38:24.755340+00:00
evidence_pack_commit_before_command: f611e07bcea7030d8af4170cbc8f5ad330d16d62
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_cmd: official gate-criterion3.sh full canonical chain; exact argv/cwd and phase commands retained.
test_counts: PASS=167540 FAIL=0 SKIP=630 (top-level per job; subtests excluded,not unique cases).
diff_tests_executed: all27 derived owned tests PASS by name; all11 compatibility guards PASS by name.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-cbi865pu.c3/evidence/remote/logs
platform_lane_log: n/a (no Windows-tagged owned test).
ci_lane_run: n/a (no CI configuration changed).
waiver_ref: none
failure_attribution: none
supplemental_guard_audit: one nonexistent name was a deployer transcription error; exact source name corrected and original MISSING receipt retained; existing unit/integration logs already contain its PASS. No tests rerun.
heavy_mode: none
farm_test_seconds: 13394.459
per_lane_test_counts: {"canonical-main-and-floor": {"counts": {"FAIL": 0, "PASS": 167540, "SKIP": 630}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-cbi865pu.c3/evidence/remote/logs"}, "floor": {"counts": {"FAIL": 0, "PASS": 24, "SKIP": 16}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-cbi865pu.c3/evidence/remote/floor-logs"}}
storage_split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
split_strict_raw_accounting: n/a
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 77.112, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=56.18 load5=55.92 load15=26.94 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=10s load1=47.54 load5=54.08 load15=26.65 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=8 max_load1=47.54 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.38 50.00 26.02 10/973 41044"], "window": {"max_load1": "47.54", "over_threshold": 0, "readings": 8, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
skip_justification: {"base_comparison_jobs_complete": 7, "base_comparison_jobs_owed": 7, "base_skip_observations_compared": 329, "comparisons": [{"compare_log": "/var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/base-skip-job-0-compare.txt", "job": 0, "judged": 73, "pre_existing": 73}, {"compare_log": "/var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/base-skip-job-1-compare.txt", "job": 1, "judged": 7, "pre_existing": 7}, {"compare_log": "/var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/base-skip-job-2-compare.txt", "job": 2, "judged": 4, "pre_existing": 4}, {"compare_log": "/var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/base-skip-job-3-compare.txt", "job": 3, "judged": 195, "pre_existing": 195}, {"compare_log": "/var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/base-skip-job-4-compare.txt", "job": 4, "judged": 7, "pre_existing": 7}, {"compare_log": "/var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/base-skip-job-5-compare.txt", "job": 5, "judged": 36, "pre_existing": 36}, {"compare_log": "/var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/base-skip-job-6-compare.txt", "job": 6, "judged": 7, "pre_existing": 7}], "floor_nested_skip_records": 74, "floor_unchanged_sites": 47, "main_remote_skip_records": 614, "owned_tests": "All27 owned tests and11 compatibility guards have real named PASS; no owned skip attributed.", "pass": true, "reason": "Each non-owned printed skip site is unchanged. The ownership tool identifies shared helpers in herdr; own test-binary import closures were computed for unit/integration/acceptance. Each skipped test in reach was rerun at the pinned base with its same phase command/tags and its skip reason compared by the official tool. No other shared/helper package exists in the actual explain output. Native floor skips were likewise inventoried and compared wherever owed.", "remote_unchanged_sites": 319, "shared_reach": {"acceptance": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-tags=acceptance_a", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr [github.com/gastownhall/gascity/internal/runtime/herdr.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test [github.com/gastownhall/gascity/internal/runtime/herdr.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc", "internal/runtime/herdr"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the shared-hunk herdr package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["internal/runtime/herdr/raw_attribution_test.go: 1 SHARED-HUNKS"], "stderr": ""}, "integration": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-tags=integration", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr [github.com/gastownhall/gascity/internal/runtime/herdr.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test [github.com/gastownhall/gascity/internal/runtime/herdr.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc", "internal/runtime/herdr"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the shared-hunk herdr package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["internal/runtime/herdr/raw_attribution_test.go: 1 SHARED-HUNKS"], "stderr": ""}, "unit": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr [github.com/gastownhall/gascity/internal/runtime/herdr.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test [github.com/gastownhall/gascity/internal/runtime/herdr.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc", "internal/runtime/herdr"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the shared-hunk herdr package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["internal/runtime/herdr/raw_attribution_test.go: 1 SHARED-HUNKS"], "stderr": ""}}}
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 5.49
run_max_load: 9.03
run_mean_load: 7.98
run_readings: 6
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 48.79764938354492, "waited_seconds": 0.001}
skip_inventory: Full field preserved in retained canonical execution receipt and execution-compact.json below.
owned_topup: []
floor_topup: Full field preserved in retained canonical execution receipt and execution-compact.json below.
delta_gate: {"applied": false, "base": "c7fa90fab14525e904bd4b818fb461dbcfe6a583", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "206590ecc15d64dfbd5c71ef3932b11e0b4d0b12", "merge": "357d34e9d89005e68da3d7556ce47c7412e3ea65", "mode": "shadow", "phases": {}, "plan_sha256": "f68cfee1d41c439b1056d2a7ac7a962c574906afe81e5f6cb8fd93a7397b8f6d", "prior": null, "reason": "not-gate-pr", "tests": {}}

## Required CI job accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.6mkrgaay c7fa90fab14525e904bd4b818fb461dbcfe6a583 206590ecc15d64dfbd5c71ef3932b11e0b4d0b12 fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs; aggregator carries no independent status.

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.6mkrgaay c7fa90fab14525e904bd4b818fb461dbcfe6a583 206590ecc15d64dfbd5c71ef3932b11e0b4d0b12 fork; exit0; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ci-required-closure-output.txt |
| runner-policy | LOCAL-PASS | python3 .github/workflows/scripts/runner_policy.py [cwd=.]; all exit0; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ci-required-runner-policy-result.json |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./... [cwd=.]; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/... [cwd=tools/nogo]; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; all exit0; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ci-required-windows-lane-result.json |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; reach internal/runtime/herdr-provider-design.md, internal/runtime/herdr/BUILD.bazel, internal/runtime/herdr/activity.go, internal/runtime/herdr/events.go, internal/runtime/herdr/panebinding.go, internal/runtime/herdr/raw_attribution_test.go; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ci-required-windows-native-reach.json |

windows_reach: credential-provider-windows=none; windows-lane-test=internal/runtime/herdr-provider-design.md, internal/runtime/herdr/BUILD.bazel, internal/runtime/herdr/activity.go, internal/runtime/herdr/events.go, internal/runtime/herdr/panebinding.go, internal/runtime/herdr/raw_attribution_test.go
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

## Retained proof

Full lane-case-counts.json retained: 18 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/lane-case-counts.json; SHA256 7760a2d8f1c220bd1f4f86e1b9ea3876a7361f199d94c23b0234adc85c600f6f.
Full gate-context-snapshot.json retained: 66 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/gate-context-snapshot.json; SHA256 b872b513520180b892eaece81eb0baa6dc2e3021f702c94a1abcde5a58095edb.
Full bead-intake.json retained: 35 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/bead-intake.json; SHA256 45650aae63bfa2803839a64646fbffcc42cb753ca003786456d86bf962c6c962.
Full ga-8yic28h4.json retained: 167 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ga-8yic28h4.json; SHA256 081286ecf7ddd6b9f57928b32d19078b4a6bc42ffb28a74bb04a646dba4f3f70.
Full ga-ajz1h4yy.json retained: 93 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ga-ajz1h4yy.json; SHA256 3c95db6fb346bea031d2293f236cc96307f6f11ed3873be8b542395f8a1ebf3e.
Full ga-00jvz1sl.json retained: 155 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ga-00jvz1sl.json; SHA256 5c9549f9a0a85782ff1bd023f61168188a220ac36c1d3c0b311c94462c21b7d1.
Full scope-correction-and-callback.json retained: 15 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/scope-correction-and-callback.json; SHA256 e211f0f1ed25184c1dbd5254b5e54cae21a6b102af38ea4fb66634f8cb00ef78.
Full correction-owned-delta-receipt.json retained: 16 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/correction-owned-delta-receipt.json; SHA256 986a62222a37bcae9b29df7e81868505f5411be5914568ea976204c74f8a723d.
Full mayor-workflow-ruling.txt retained: 25 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/mayor-workflow-ruling.txt; SHA256 d6c333765ff8f3e5bd4dbecd07a1e7c668dd684a0a8fe80eaad16fc61a396abf.
Full mayor-event-scope-ruling.txt retained: 19 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/mayor-event-scope-ruling.txt; SHA256 7a33bf7ed7bd3aad18d66b4dc6de5706a1f8b5691f0dd99faa59586929b754f3.
Full pr-protocol-reading.json retained: 9 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/pr-protocol-reading.json; SHA256 4c3df589614b060715205516903a29c22077e74d056a43ee88747e0f136afe66.
Full guard-name-repair.json retained: 34 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/guard-name-repair.json; SHA256 b85eb1ea85b911aae107b748d0e6b4f79596a5fba5f5305a79da283dbdedd48b.
Full skip-context-repair.json retained: 16 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/skip-context-repair.json; SHA256 0e9ec09dba70e92f91c5446496d148121694d679c8f988ce674dee11c700af93.
Full skip-adjacent-site-recoveries.json retained: 12 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/skip-adjacent-site-recoveries.json; SHA256 82e980356cca833d19317bcb498173dd770bca8899e1c5a48f05d3fec09747bb.
Full guard-name-before-repair-test-evidence-guards-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/guard-name-before-repair-test-evidence-guards-receipt.json; SHA256 57118362e17dfb3eead224c8c642eac21f99de5c221dc6a30449fb9869137018.
Full acceptance-inspection.json retained: 107 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/acceptance-inspection.json; SHA256 637ce121587da08e44f8e648c0c03e2428bbdab05a580df83526fdd10a7a6d0e.
Full scope-envelope.json retained: 40 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/scope-envelope.json; SHA256 0994332f8aa9580d47c2a6d6af3ac3c0105f2ee9a72f895639fd96360aeaa084.
Full canonical-scope-proof.json retained: 8 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/canonical-scope-proof.json; SHA256 b7a3af70bdbca23c58eab0ad764c6f1d439ddfad376f35145a6126d89cd41922.
Full owned.txt retained: 27 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/owned.txt; SHA256 8fabeb6e670032e70bca929a254f238447c994659271946345be0ec05b4f169a.
Full owned-explain.txt retained: 94 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/owned-explain.txt; SHA256 5eef58763f4f8ae157c9aeb23972496933340a85600a3fead531199672f20c48.
Full test-evidence-canonical.txt retained: 33 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/test-evidence-canonical.txt; SHA256 cef9b462008b173d5df514cbbd399cc4e9a6d616c09c0e7cb2078696e3578e9f.
Full test-evidence-canonical-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/test-evidence-canonical-receipt.json; SHA256 a4fd0dd573a169bc04623ae05b21a39d6114d2e81a0c51a0420843189b2de6c1.
Full test-evidence-guards.txt retained: 17 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/test-evidence-guards.txt; SHA256 c1e3a16efeb71eeff772f4cb237244ee7c07bd28cbe32a53241daaafe4c594da.
Full test-evidence-guards-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/test-evidence-guards-receipt.json; SHA256 61fbe0641003b896bc982aed5d9e44054d401c11d258f1970f714d9971888ea0.
Full execution-compact.json retained: 1 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/execution-compact.json; SHA256 b1b2e957e5393ebdcc62ad5848629bb144844dd172009a524142256848f24e68.
Full canonical-command-ledger.json retained: 27 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/canonical-command-ledger.json; SHA256 388f0a9568aed8c59be8f2b15f311c3df6467e97e6ec462c1c5451e2db3e4e2c.
Full skip-audit-summary.json retained: 126 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/skip-audit-summary.json; SHA256 e3d0d31e310ce5f1cc244873bbc7685eb09d2d6f27412a11152bbacbe51f1378.
Full skip-sites-merged.txt retained: 319 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/skip-sites-merged.txt; SHA256 09dacd3e5af35e089a55deb3fee47d4afa60db21104411b3696d29688e866e85.
Full floor-skip-sites-merged.txt retained: 47 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full skip-reach.json retained: 70 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/skip-reach.json; SHA256 b44b6de4e1c101e57657f7afa3b53fc056cb2baabbf64aa8e7dacad7d6da8e98.
Full base-skip-plan-final.json retained: 383 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/base-skip-plan-final.json; SHA256 2b3cc88e246166d14dab0c33f1dec5e93d5588b444ea453fd756b54a11b5a67e.
Full base-skip-results.json retained: 198 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/base-skip-results.json; SHA256 fe45fde348e02b59d6fc70270dc92ff273887d8980dcdd9db6d62092e7e74764.
Full c6-output.txt retained: 152 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/c6-output.txt; SHA256 41972955bef8ae72f15453cf39a97e88276d19a22f30d55b32c589ac69b02ec1.
Full c6-command.json retained: 28 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/c6-command.json; SHA256 9511a79f44451d74bd6481431194ee6430f9ea731ec8733be361b7a3d95dd51a.
Full c6-prelaunch-classification.json retained: 22 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/c6-prelaunch-classification.json; SHA256 06a0adfe3be3c839d6df776b2a79fa4ede943abbfb5a725749bc67fc9e5239b2.
Full fast-results.tsv retained: 5 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/fast-results.tsv; SHA256 0c978dfd7abeb7d29508273072153cff313bd1dbb3791e99f81b338bb3157f7e.
Full fast-format.log retained: 13 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/fast-format.log; SHA256 f9d1039c4d95d4cdcf5d7dcfbc3cfa8a41bf2a14aeac5ee6cb6c1a44e36c5121.
Full fast-policy.log retained: 117 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/fast-policy.log; SHA256 65889c19d5b760fada8f33115ab2324f9929bb7c7c840d0572b5f3d3d2082692.
Full fast-drift.log retained: 59 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/fast-drift.log; SHA256 65bb85cc01481d5f99b672a8d64a1b6cfdbe3d4b913284d963e14c041e122933.
Full fast-complexity.log retained: 15 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/fast-complexity.log; SHA256 f2590e2a545b0161f5c1f9974af87ef10fe004a6a95b4003726125cc6fc1db6f.
Full fast-runtime.log retained: 21 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/fast-runtime.log; SHA256 1041f9760b7dfd2159b1f702fddd94193c275de98ef6028f42f28f35b8354dff.
Full complexity-results.json retained: 19 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/complexity-results.json; SHA256 7497c8df18d33a570a222c29acec8e8855df895cab9368fc0392f632f5046a46.
Full complexity-base.log retained: 296 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/complexity-base.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-merge.log retained: 296 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/complexity-merge.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-diff.log retained: 2 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/complexity-diff.log; SHA256 890fea5184d46a38b421bf91801dac5399b009794650beb2f126daee24435b72.
Full known-red-precheck.json retained: 19 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/known-red-precheck.json; SHA256 3301fbe1022ab87d87855c76f6beac40b370a8016421c0f4ac5672ddf78ba75c.
Full heavy-classify.txt retained: 2 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/heavy-classify.txt; SHA256 63e4b5b931f4148fd9fae82ac652db05ecaf72baeb0b019a88deabed6225ef75.
Full deploy-test-mode.txt retained: 1 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/deploy-test-mode.txt; SHA256 d390373c289bd56b396da563cbd849c64e8551b0c31d9d7740eec5ff403f4464.
Full ancestry-scope-receipt.json retained: 12 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ancestry-scope-receipt.json; SHA256 e215619ebfb3657635879f142db5e8187c4583bb7cc75459f0d2bbb0ad09d0cc.
Full ci-required-accounting-retained.json retained: 134 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ci-required-accounting-retained.json; SHA256 8fdec705b7eef92bbf74e71a188b8733f13d2ff02da33d3ee93a2ae5e0d6fb26.
Full ci-required-closure.json retained: 14 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ci-required-closure.json; SHA256 bf00ace1a404ae45e89cd18787656e5f70aa7fd3f6f8e468eccf9c07dc87a25d.
Full ci-required-credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ci-required-credential-windows-reach.json; SHA256 2a61037933db3502b4e805a44c0fbb1e6eede757300a6017e7514b266e9742f9.
Full ci-required-windows-native-reach.json retained: 200 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ci-required-windows-native-reach.json; SHA256 2243459bfaf1137eaf9a26b1c4baa7caf4f0614c47a9e1964b505acdf98ca36c.
Full ci-required-retained-manifest.json retained: 140 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/ci-required-retained-manifest.json; SHA256 7508f0478d75495ad6830da596c6d506053b8a365bb75f5c2edc3e56b3ea8dc5.
Full push-target-probe.json retained: 12 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/push-target-probe.json; SHA256 4ad9483a848680b2c119e95bb4ca4f872ada42eb556dec821ae0253de7ac91e4.
Full pr-main-draft.md retained: 12 lines; /var/tmp/gc-gate-ga-cbi865pu-wxhj_nsa/pr-main-draft.md; SHA256 e054069fdc7ec313e54640673c78a60af302c5b68079ed333d900842bb2cf916.
Full Canonical execution receipt retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-cbi865pu.c3/evidence/execution.json; SHA256 397f7d089ca6f4341f357c4db7b627db6b706e54bf60f7a81ecb26975d76693a.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-cbi865pu.c3/evidence
