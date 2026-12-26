# Release gate: honor future budget deferrals in worker demand

**Verdict:** **PASS**

PR-open clearance. Merge remains MPR authority after required CI and every triggered deferred job succeeds on the exact published head. Two rollout criteria remain pending post-merge observations; they are registered once the PR exists and are neither met nor waived at this code gate. No running binary install,deploy,rollback,stopgap removal or workflow dispatch was performed.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Reviewed source | PASS | Round1 reviewer ga-5zvlhfac PASS binds the Git-resolved reviewer test child below; official reviewer-added-tests check recomputed0 (one direct child,test-only additions). No branch-tip substitution. |
| 2 | Acceptance | PASS | AC1–10 mapped below to the independently read production/test diffs and fresh named results. Scope:15 Go files,6 production files,101 production changed lines,597 total Go changed lines,11 owning AGENTS lines. Clock,gate and coupled mirrors ship together; complexity zero growth verified. |
| 3 | Full suite and CI jobs | PASS | 624 fresh remote test actions; complete canonical chain valid=true/exit0;19 owned tests and25 guards verified by name; native floor and latency complete; non-owned skip audit includes same-command BASE comparisons. Every CI-required leaf accounted below. |
| 4 | Review findings | PASS | Latest review: no blocker,major or unresolved HIGH. Accepted minor comment-width/two optional corpus-row nits are documented; no unresolved HIGH or blocker. Rollout observations are not claimed as evidence here. |
| 5 | Clean final branch | PASS | Canonical scratch clean; publication guards enforce exact reviewed source plus one gate-record commit, clean porcelain and preservation of unrelated role drafts before push. |
| 6 | Merge state and build/vet | PASS | Clean hooks-off canonical merge at pinned main; full Bazel build/nogo completed0 with prelaunch-proven remote executor. Output retained below. |
| 7 | One theme | PASS | Future budget deferral in collector,diagnostics,assigned demand and parked-seat handling is one coupled feature. Ancestry/cascade scope guard0; no unrelated theme or internal-doc contamination. |

## Identity

deploy_bead: ga-0ig68f6p
build_bead: ga-0vzcazqb
review_bead: ga-5zvlhfac
reviewed_commit: 7ea6ce97b7847d376d0827dd50ad76051eafa97d
gate_head: 7ea6ce97b7847d376d0827dd50ad76051eafa97d
gate_base: c7fa90fab14525e904bd4b818fb461dbcfe6a583
canonical_merge: 16ac7debc2aea4b4ff976ea08082cbdbbb191214
merge_state: clean (origin/main@c7fa90fab14525e904bd4b818fb461dbcfe6a583); files: none
gate_base_kind: current-tip
merge_validation: clean merge result built and tested here; MPR validates the actual merge head.
deploy_mode: remote; push_remote: fork
recorded_utc: 2026-12-17T08:30:54.144709+00:00
preflight: reviewer test-only child is unpublished (GitHub422); parent-commit associated-PR lookup and exact own provenance-head lookup both completed successfully with empty arrays. Receipt retained; normal deploy path.
manifest: docs/PROJECT_MANIFEST.md absent; supplied release criteria, repository TESTING.md,Makefile and gate conventions applied.

## Acceptance evidence

AC1-2 held-only and eligible sibling requests: TestBuildDesiredStateFutureBudgetStampStartsNoSeat, TestDefaultScaleCheckCountsAndDemandSkipsBudgetHeldRows, TestBudgetStampAllocationAcceptsOnlyEligibleRows, TestAllocationDifferentialFixtures/budget-stamp-future-and-expired — named PASS in retained canonical/guard evidence (fixture subtest separately anchored); source semantics inspected.
AC3-4 strict-future fail-open timestamps and expiry gap: TestDemandServableForTemplatesBudgetStampContract, TestDemandAndClaimGateAgreeOnBudgetStamp, TestGoPredicateAndGeneratedQueryAgreeRowByRow — named PASS in retained canonical/guard evidence (fixture subtest separately anchored); source semantics inspected.
AC5 diagnostics and drain-ack: TestDivergenceClassification, TestBudgetStampDeferralPrecedesOtherClaimabilityCauses, TestDrainAckOpenArm_BudgetHeldOpenWorkIsProvablyNonClaimable, TestDrainAckOpenArm_ExpiredBudgetStampOpenWorkStillFires — named PASS in retained canonical/guard evidence (fixture subtest separately anchored); source semantics inspected.
AC6 assigned demand and parked seats: TestFilterAssignedWorkBeadsForPoolDemandAtDropsBudgetHeldBead, TestFilterAssignedWorkBudgetStampControlsIdentityWake, TestParkSeatsClassifiesOneSeat, TestParkSeatsContinuesThroughTheWake — named PASS in retained canonical/guard evidence (fixture subtest separately anchored); source semantics inspected.
AC7 read,deferral and scope controls: TestDemandGateTrustsReadyForOrdinaryDeferral, TestCollectOpenUnassignedRoutedWorkExcludesBlocked, TestCollectOpenUnassignedRoutedWorkReportsPartialOnLiveOutage, TestBuildDesiredStateRetainsControlDispatcherOnRoutedDemandOutage, TestLegacyDemandReadsByteIdenticalToDirectCalls, TestDemandCountsExactlyTheClaimableRows, TestDemandCountsControlRowsOnlyForTheirScopeDispatcher, TestExecutionStalledDrainConvergesToAReclaimableRow — named PASS in retained canonical/guard evidence (fixture subtest separately anchored); source semantics inspected.
AC8 deterministic pass clocks: TestDemandReadsNowIsThePassClock — named PASS in retained canonical/guard evidence (fixture subtest separately anchored); source semantics inspected.

AC9 scope: existing demandReads clock seam extended; one shared strict-future/fail-open claim predicate. Only the budget-stamp term is tested in the ready collector; raw classifier/assigned/parked paths read both deferral axes. No extra backing read,new role,primitive,configuration,event,wire shape,API,pack,host mutation,blanket suppression or source-row write. No new branch in the two baselined core functions. Owning AGENTS records the expired-uncleared pack gap and nil-store shell-count exception.
AC10 complexity: pinned-base and canonical check outputs retained; zero-growth helper validates clause(i) when base is green,otherwise clause(ii) no worse rows and diff output with no new/regressed/deleted-live function. No complexity-baseline edit or exemption.
Mutation evidence is review input: reviewer reproduced12/13 compiling production kills; the13th survivor was an ordinary-deferral recheck at a skewed clock. The checked reviewer test-only child adds TestDemandGateTrustsReadyForOrdinaryDeferral and killed that mutant. No fresh deploy mutation run claimed; current full suite independently verifies19 owned tests and25 controls.
Nonblocking review nits:111-column doc comment; optional literal past-offset-looking-future and Unicode-junk rows absent from the18-shape corpus. Unchanged RFC3339 parser/fail-open predicate and accepted instant-boundary coverage remain.
Post-merge registration: two corrected POST_MERGE blocks in the deploy description must mint observations once the PR exists,before close. Both24h. First proves actual merge is in main and the running binary plus deploy-point rule. Second,only after first holds,observes one read-only20-minute window/3controller ticks outside a claims-stall hold. No rollout criterion run,met or waived here. Observation IDs are recorded in the verified PR note and merge-request after mint,never invented in this gate file.
Mayor-owned be-r6jcc stopgap remains untouched; this PR/merge authorizes no removal or protected-build launch. Running gc deployment remains operator-gated.
Build-precondition timing correction: initial C6 validation build launched before the city reaper check was re-read. Subsequent primary gc config show confirms GC_REAPER_SESSION_PURGE_AGE=876000h; both source and canonical contain the fail-closed fix. That receipt is explicitly late,not prelaunch proof. A second primary config check preceded C3. No running binary was installed or changed.

## Build and fast lane

Prelaunch C6 executor classification: no-wait/executor-rc; remote rc installed before launch. This proves executor setup,not the timing of the separately documented reaper check. Build cache hits are build evidence only,never fresh runtime credit.
INFO: Found 1531 targets...
INFO: Elapsed time: 201.552s, Critical Path: 170.03s
INFO: 29029 processes: 26122 remote cache hit, 2850 internal, 57 remote.
INFO: Build completed successfully, 29029 total actions
format_lane: pinned run-pinned-lint.sh -- make fmt-check PASS.
policy_lane: make lint with remote executor/no local fallback; check-release-dist-ignore,check-routed-test-rows,check-split-topology-rows,check-residency-boundary,check-hooks PASS.
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync then git diff --exit-code PASS.
complexity_lane: pinned gate-base.sh run of zero-growth base/merge/diff measurement PASS.
Every lane uses its own fresh view; host commands are load-gated and wrapped. Wrapper PASS-THROUGH and ambient GC names are recorded,without claiming separate environment scrubbing. Runtime readiness checked rootless Podman ping and ICU74; actual suite provisioning occurs inside the canonical runner.
known_red_precheck: known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)

## Runtime evidence

criterion3_start_utc: 2026-12-17T07:36:09.454483+00:00
evidence_pack_commit_before_command: f611e07bcea7030d8af4170cbc8f5ad330d16d62
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_cmd: official gate-criterion3.sh full canonical chain; exact argv/cwd and phase commands retained.
test_counts: PASS=167598 FAIL=0 SKIP=630 (top-level per job; subtests excluded,not unique cases).
diff_tests_executed: all19 derived owned tests PASS by name; all25 supplemental controls PASS by name (includes the new differential fixture case).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0ig68f6p.c3/evidence/remote/logs
platform_lane_log: n/a (no Windows-tagged owned test).
ci_lane_run: n/a (no CI configuration changed).
waiver_ref: none
failure_attribution: none
supplemental_audit_input: reader rejected the hyphenated fixture subtest syntax. Original no-evidence receipt retained;24 top-level controls use the official reader,the25th has exact anchored PASS lines in unit,integration and strict logs. No runtime rerun or source change.
heavy_mode: none
farm_test_seconds: 14191.51
per_lane_test_counts: {"canonical-main-and-floor": {"counts": {"FAIL": 0, "PASS": 167598, "SKIP": 630}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-0ig68f6p.c3/evidence/remote/logs", "named_owned_tests": []}, "floor": {"counts": {"FAIL": 0, "PASS": 24, "SKIP": 16}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-0ig68f6p.c3/evidence/remote/floor-logs", "named_owned_tests": []}, "split-strict": {"counts": {"FAIL": 385, "PASS": 21073, "SKIP": 155}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-0ig68f6p.c3/evidence/remote/split-strict/logs", "named_owned_tests": ["TestBudgetStampAllocationAcceptsOnlyEligibleRows", "TestBudgetStampDeferralPrecedesOtherClaimabilityCauses", "TestBuildDesiredStateFutureBudgetStampStartsNoSeat", "TestDefaultScaleCheckCountsAndDemandSkipsBudgetHeldRows", "TestDemandAndClaimGateAgreeOnBudgetStamp", "TestDemandCountsControlRowsOnlyForTheirScopeDispatcher", "TestDemandCountsExactlyTheClaimableRows", "TestDemandGateTrustsReadyForOrdinaryDeferral", "TestDemandReadsNowIsThePassClock", "TestDemandServableForTemplatesBudgetStampContract", "TestDivergenceClassification", "TestDrainAckOpenArm_BudgetHeldOpenWorkIsProvablyNonClaimable", "TestDrainAckOpenArm_ExpiredBudgetStampOpenWorkStillFires", "TestExecutionStalledDrainConvergesToAReclaimableRow", "TestFilterAssignedWorkBeadsForPoolDemandAtDropsBudgetHeldBead", "TestFilterAssignedWorkBudgetStampControlsIdentityWake", "TestGoPredicateAndGeneratedQueryAgreeRowByRow", "TestParkSeatsClassifiesOneSeat", "TestParkSeatsContinuesThroughTheWake"]}}
storage_split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1435.747, "ok": true, "owed": true, "reason": "the change touches cmd/gc/allocator_demand_reads.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
split_strict_raw_accounting: {"criterion": "Split-strict uses the workflow own verdict,not ordinary zero-FAIL accounting. Owned failures still block; lane-guard skips require CLAUSE3 passed-in measurement.", "every_raw_failure_is_listed": true, "known_failure_baseline_blobs": [{"blob": "b67e281670f87c3f759c0e257f53a6dea0875c90", "path": "cmd/gc/testdata/split_strict_known_failures.list", "unchanged_at_pinned_base": true}, {"blob": "569c1ba963514aef039301fda66b007062d85e77", "path": "internal/api/testdata/split_strict_known_failures.list", "unchanged_at_pinned_base": true}], "new_owned_cmd_tests": {"guard_skips_pending": [], "missing": [], "pass": 19, "total": 19}, "package_bound_membership_verified": true, "ratchet": {"phase_rc": 0, "reason": "the workflow's Split-strict verdicts step exited 0", "required": true, "schema": "split-strict-result/1", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"], "verdict": "pass", "verdict_from": "tree", "verdict_rc": 0}, "raw_counts": {"FAIL": 385, "PASS": 21073, "SKIP": 155}, "raw_failed_observations": 385, "raw_observations": "/var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/strict-raw-observations.json", "unlisted": []}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 88.103, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=67.27 load5=64.35 load15=30.59 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=20s load1=48.44 load5=60.25 load15=29.95 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=8 max_load1=48.44 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 34.70 56.05 29.37 7/935 41175"], "window": {"max_load1": "48.44", "over_threshold": 0, "readings": 8, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
skip_justification: {"base_comparison_jobs_complete": 5, "base_comparison_jobs_owed": 5, "base_skip_observations_compared": 503, "comparisons": [{"compare_log": "/var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/base-skip-job-0-compare.txt", "job": 0, "judged": 73, "pre_existing": 73}, {"compare_log": "/var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/base-skip-job-1-compare.txt", "job": 1, "judged": 195, "pre_existing": 195}, {"compare_log": "/var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/base-skip-job-2-compare.txt", "job": 2, "judged": 4, "pre_existing": 4}, {"compare_log": "/var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/base-skip-job-3-compare.txt", "job": 3, "judged": 195, "pre_existing": 195}, {"compare_log": "/var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/base-skip-job-4-compare.txt", "job": 4, "judged": 36, "pre_existing": 36}], "floor_nested_skip_records": 74, "floor_unchanged_sites": 47, "main_remote_skip_records": 812, "owned_tests": "All19 owned tests and25 compatibility guards have real named PASS; no owned skip attributed.", "pass": true, "reason": "Each non-owned printed skip site is unchanged. The ownership tool identifies shared helpers in cmd/gc; own test-binary import closures were computed for unit/integration/acceptance. Each skipped test in reach was rerun at the pinned base with its same phase command/tags and its skip reason compared by the official tool. No other shared/helper package exists in the actual explain output. Native floor skips were likewise inventoried and compared wherever owed.", "remote_unchanged_sites": 320, "shared_reach": {"acceptance": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-tags=acceptance_a", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/cmd/gc\") (eq . \"github.com/gastownhall/gascity/cmd/gc [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test [github.com/gastownhall/gascity/cmd/gc.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the shared-hunk cmd/gc package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["cmd/gc/allocator_differential_test.go: 2 SHARED-HUNKS", "cmd/gc/build_desired_state_blocked_demand_test.go: 2 SHARED-HUNKS", "cmd/gc/demand_serve_agreement_test.go: 1 SHARED-HUNKS", "cmd/gc/seat_parked_test.go: 1 SHARED-HUNKS"], "stderr": ""}, "integration": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-tags=integration", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/cmd/gc\") (eq . \"github.com/gastownhall/gascity/cmd/gc [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test [github.com/gastownhall/gascity/cmd/gc.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the shared-hunk cmd/gc package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["cmd/gc/allocator_differential_test.go: 2 SHARED-HUNKS", "cmd/gc/build_desired_state_blocked_demand_test.go: 2 SHARED-HUNKS", "cmd/gc/demand_serve_agreement_test.go: 1 SHARED-HUNKS", "cmd/gc/seat_parked_test.go: 1 SHARED-HUNKS"], "stderr": ""}, "unit": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/cmd/gc\") (eq . \"github.com/gastownhall/gascity/cmd/gc [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test [github.com/gastownhall/gascity/cmd/gc.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the shared-hunk cmd/gc package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["cmd/gc/allocator_differential_test.go: 2 SHARED-HUNKS", "cmd/gc/build_desired_state_blocked_demand_test.go: 2 SHARED-HUNKS", "cmd/gc/demand_serve_agreement_test.go: 1 SHARED-HUNKS", "cmd/gc/seat_parked_test.go: 1 SHARED-HUNKS"], "stderr": ""}}}
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 6.97
run_max_load: 10.56
run_mean_load: 8.61
run_readings: 7
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 48.33680725097656, "waited_seconds": 0.001}
skip_inventory: Full field preserved in retained canonical execution receipt and execution-compact.json below.
owned_topup: []
floor_topup: Full field preserved in retained canonical execution receipt and execution-compact.json below.
delta_gate: {"applied": false, "base": "c7fa90fab14525e904bd4b818fb461dbcfe6a583", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "7ea6ce97b7847d376d0827dd50ad76051eafa97d", "merge": "16ac7debc2aea4b4ff976ea08082cbdbbb191214", "mode": "shadow", "phases": {}, "plan_sha256": "706b296c0cc83ebf0986c30eb5c173cf3960cdb6ee6e8f91af7639e2cababa4e", "prior": null, "reason": "not-gate-pr", "tests": {}}

## Required CI job accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.kcw9i663 c7fa90fab14525e904bd4b818fb461dbcfe6a583 7ea6ce97b7847d376d0827dd50ad76051eafa97d fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs; aggregator carries no independent status.

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.kcw9i663 c7fa90fab14525e904bd4b818fb461dbcfe6a583 7ea6ce97b7847d376d0827dd50ad76051eafa97d fork; exit0; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ci-required-closure-output.txt |
| runner-policy | LOCAL-PASS | python3 .github/workflows/scripts/runner_policy.py [cwd=.]; all exit0; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ci-required-runner-policy-result.json |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./... [cwd=.]; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/... [cwd=tools/nogo]; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; all exit0; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ci-required-windows-lane-result.json |
| pack-gate | LOCAL-PASS | for attempt in 1 2 3; do   if scripts/update-bundled-gastown-pack --check; then     exit 0   fi   if [ "$attempt" = "3" ]; then     exit 1   fi   sleep $((attempt * 10)) done [cwd=.]; for attempt in 1 2 3; do   if make test-pack-registry-live; then     exit 0   fi   if [ "$attempt" = "3" ]; then     exit 1   fi   sleep $((attempt * 10)) done [cwd=.]; all exit0; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ci-required-pack-gate-result.json |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'; resolved blacksmith-4vcpu-windows-2025; reach none; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ci-required-credential-windows-reach.json |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; reach internal/config/AGENTS.md; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ci-required-windows-native-reach.json |

windows_reach: credential-provider-windows=none; windows-lane-test=internal/config/AGENTS.md
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

## Retained proof

Full lane-case-counts.json retained: 49 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/lane-case-counts.json; SHA256 5b79ac5e500fde8197992d1c66c71814beccab0c4a3dd270b39679d1616b5935.
Full gate-context-snapshot.json retained: 70 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/gate-context-snapshot.json; SHA256 2ed7526ee13f8583d8e8cb34e78918a227046dd124a10290c6dc4b6f1f9dd933.
Full bead-intake.json retained: 31 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/bead-intake.json; SHA256 8b88cf085b2c2d976664f0b425858f65580a887d5296c405fc5a92a800f0dfe0.
Full ga-0vzcazqb.json retained: 75 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ga-0vzcazqb.json; SHA256 4a420022e957b1f44ef2c3e21c0cff3f0ded648728f584cb48fc5459ac620f7d.
Full ga-5zvlhfac.json retained: 87 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ga-5zvlhfac.json; SHA256 baf12e181887ca8ed8bf89fc06f789eb9cc0812ee0e9ddaf83149702c91d63c9.
Full reviewer-added-tests-proof.json retained: 15 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/reviewer-added-tests-proof.json; SHA256 c5b3b78b0790bb5c84a456f70229ba25d19b01b4adefe5e4fa9618a229b939cb.
Full guard-source-derivation.json retained: 1678 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/guard-source-derivation.json; SHA256 f067b93e5b0f00595437cce423761630032cbd66d28bcfc89ee4dfd48aed9d0d.
Full guard-reader-input.txt retained: 24 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/guard-reader-input.txt; SHA256 9056733d9286470e3b62ee4a4663c5a5cc0e491cd60a36e44e4d97f49219da22.
Full nested-fixture-case-evidence.json retained: 31 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/nested-fixture-case-evidence.json; SHA256 1854c1366a02486b3ab8ea3ce594b43e3ece468d5fbcb2709d68ce9c4899230e.
Full guard-input-format-repair.json retained: 27 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/guard-input-format-repair.json; SHA256 598f96711025101ca885cb5e046cef02951a4026c727e2172c3043a156bc00f9.
Full guard-input-before-repair-test-evidence-guards-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/guard-input-before-repair-test-evidence-guards-receipt.json; SHA256 9babb59aefa5b018a316e2e45ac0ae5ef4250780385172ccbea0779acafdec22.
Full protocol-reading.json retained: 9 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/protocol-reading.json; SHA256 45345f76c73840bf9030272d5064b9776e1203f6166a2b34491c573bc43267ef.
Full pr-protocol-reading.json retained: 9 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/pr-protocol-reading.json; SHA256 4f95b548cff5eda8847855a4637092c031cba52b583f7eb0ae42cfeb7b0b52dc.
Full preflight-associated-prs.json retained: 12 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/preflight-associated-prs.json; SHA256 373a2763de03ffc1778a88306e6806852998bd97db3ba3f86554f6636a9acdb5.
Full preflight-local-reviewer-child.json retained: 53 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/preflight-local-reviewer-child.json; SHA256 de20719af2cbee78d40f2092728b25e9e81d7a25573a492e8eb0e0f08ad45cbb.
Full gc-build-reaper-precondition-late.json retained: 26 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/gc-build-reaper-precondition-late.json; SHA256 25874bc2600de163dd39cf42fde4d482e57fe4a61ca809575f229e28fd747b78.
Full gc-build-reaper-precondition-before-c3.json retained: 15 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/gc-build-reaper-precondition-before-c3.json; SHA256 ccf762bbe33b7346f8fbb6be81390ef9a8ecea43e725b5e00ccc0b8ba9596448.
Full acceptance-inspection.json retained: 152 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/acceptance-inspection.json; SHA256 223a18d34faa40ae8f7a21aa32fe5ef8a7d937c2b8ec7c68a58cd0c9324a23e6.
Full scope-envelope.json retained: 88 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/scope-envelope.json; SHA256 103d263619bdd796239df85275cca7301822842130b184744a6c58baa238c11b.
Full canonical-scope-proof.json retained: 8 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/canonical-scope-proof.json; SHA256 e8b7df0c6df317cb22a72cf953b1e973f73eabbfc131cb8219d25f21a68b5b8f.
Full owned.txt retained: 19 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/owned.txt; SHA256 ece5a465d30050f7b5b98177366f64cc586f870198f861d386994a20f3339fc9.
Full owned-explain.txt retained: 151 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/owned-explain.txt; SHA256 1d0f378e98283bdeb6b1f8b4653ef71931376cb7b7bb24bbdb3236e1f359824e.
Full test-evidence-canonical.txt retained: 25 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/test-evidence-canonical.txt; SHA256 b1b7c92cc027a8699cb6f964d85554c75ef2d686b8e1dd821ef41446784f96cb.
Full test-evidence-canonical-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/test-evidence-canonical-receipt.json; SHA256 2b6bbcab311ca19ac515aee3bb2acbcfa680562ba7c1cb5a78b6de65f8ff6387.
Full test-evidence-guards.txt retained: 30 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/test-evidence-guards.txt; SHA256 260aad5d4b8188f148ffc5bb009b68747eb8800e5b70824f971cad9fe0b76491.
Full test-evidence-guards-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/test-evidence-guards-receipt.json; SHA256 990e96a041acbb12f5a0998e37f2e61a93896653445176acf2ddb336692e33e2.
Full execution-compact.json retained: 1 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/execution-compact.json; SHA256 0dbb25373f981333a2650274dd31c9a5b88d0fa3e3b7941f50b307b91431607f.
Full canonical-command-ledger.json retained: 27 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/canonical-command-ledger.json; SHA256 dfa88525bc7554ffebe48398939891f2340902cd45ab16dfe822e8e3c5d262c3.
Full skip-audit-summary.json retained: 120 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/skip-audit-summary.json; SHA256 4e147bd16bf0e07cf8151ddb78a41da61e929156bc0f53b4f5c1bd7390226643.
Full skip-sites-merged.txt retained: 320 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/skip-sites-merged.txt; SHA256 11b76ee4a93e4f977bb1aac0577c1c0e5acbd1aeaedf42e08b6d06a27f031fc9.
Full floor-skip-sites-merged.txt retained: 47 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full skip-reach.json retained: 76 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/skip-reach.json; SHA256 40d6cfd45a646dc6d987e6e8130bf2aa3c1de7e5b653ef6186070c57d6ee27f6.
Full base-skip-plan-final.json retained: 512 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/base-skip-plan-final.json; SHA256 96fc476a9c9a958c3fe91d9bc4e9b98acd9a013b259dc2203a998ba5b933ee2e.
Full base-skip-results.json retained: 142 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/base-skip-results.json; SHA256 59e531d4fd185e81c65eb3448bb138d633ae919b2fe0435696b2623e07ff6da1.
Full c6-output.txt retained: 155 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/c6-output.txt; SHA256 4e7ab26703f72f9a506033e549bd64a7011acbf0b38ba761786f024439eea38e.
Full c6-command.json retained: 28 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/c6-command.json; SHA256 2b676e71f39467923b3f01a0fd82e4b349c121185f0d5fee78096ed8528c31ab.
Full c6-prelaunch-classification.json retained: 22 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/c6-prelaunch-classification.json; SHA256 8f7a6d585a8a7518acf69e9a529634de7933ad3806a5f4d8cfccf6df67e48564.
Full fast-results.tsv retained: 5 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/fast-results.tsv; SHA256 e0dc75fe31d9fb9bb1594ad71020f9d88be64bc960e8741fa8d4d4fdc2248e2f.
Full fast-format.log retained: 13 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/fast-format.log; SHA256 1cbd56f67fc1c7cf096c1752f2e033bf9f40b86362b1362b6c3023aa8e570534.
Full fast-policy.log retained: 120 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/fast-policy.log; SHA256 e0ee5a36fd7b5a66d947d255e8b09d2d3dfbfcc49187fe0863ca828c41d620bd.
Full fast-drift.log retained: 60 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/fast-drift.log; SHA256 8976a85dec63a6245d79121e3c11644f1bf6e0991833000663386aec512e4b16.
Full fast-complexity.log retained: 15 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/fast-complexity.log; SHA256 907299cb5939ba30d2fc3ab5f0420643a828fa17747bebf0108d2e581809045f.
Full fast-runtime.log retained: 21 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/fast-runtime.log; SHA256 11bf5101df5b30b10e0fa6b603018d61f39d0ed4139b049a7c899c1e01d51c41.
Full complexity-results.json retained: 19 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/complexity-results.json; SHA256 d7c090ccb8bb2109042d728f737ff4003c11d63dd66e19481dbf4b2a245fdc0b.
Full complexity-base.log retained: 296 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/complexity-base.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-merge.log retained: 296 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/complexity-merge.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-diff.log retained: 2 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/complexity-diff.log; SHA256 d2945be6ba0e0d14a70bb243658db1bf2bb71adfa6988aaf0a01d19fd6474974.
Full known-red-precheck.json retained: 21 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/known-red-precheck.json; SHA256 136ec39aecc722301c6f7b2de0d3b8349469d9ccc46e7d0aee29fe3d04f9b479.
Full heavy-classify.txt retained: 2 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/heavy-classify.txt; SHA256 63e4b5b931f4148fd9fae82ac652db05ecaf72baeb0b019a88deabed6225ef75.
Full deploy-test-mode.txt retained: 1 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/deploy-test-mode.txt; SHA256 d390373c289bd56b396da563cbd849c64e8551b0c31d9d7740eec5ff403f4464.
Full ancestry-scope-receipt.json retained: 12 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ancestry-scope-receipt.json; SHA256 b843e8e4dd49fb7172eadb50d6e9384342fc0d0a19dbbd2ff87f5aa89e789fed.
Full ci-required-accounting-retained.json retained: 163 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ci-required-accounting-retained.json; SHA256 bf03bfa0c3a09f4edf477ac4d3435ee15cedafbbefd2d7d556539d18acba90a0.
Full ci-required-closure.json retained: 14 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ci-required-closure.json; SHA256 8b4cb25b2ce4c634d8f04f541b7a12eb4181690d7d46c48bb2f88020a5e7f871.
Full ci-required-credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ci-required-credential-windows-reach.json; SHA256 96f90d3683c7658bc61925bd75c0701bc51af890ffe53eafff567ee3d6c03adc.
Full ci-required-windows-native-reach.json retained: 245 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ci-required-windows-native-reach.json; SHA256 65bde5d2e490064b9fe44cfa712c7ae81a25fcc57df9546206e799c3df77b7ff.
Full ci-required-retained-manifest.json retained: 194 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/ci-required-retained-manifest.json; SHA256 cfeee5b3b241e4793ebf012fb4414c0c76433fea217a78e902a794459b9a5bb2.
Full push-target-probe.json retained: 14 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/push-target-probe.json; SHA256 92a045f52bd0284e19ae6c8c3386fed22f808bc41cd7c3edcf825a533f500b01.
Full pr-main-draft.md retained: 13 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/pr-main-draft.md; SHA256 b325a13b312cb137077ae1c5ac460e42c6d9e6bcc07edbafb39f435d48877e3e.
Full split-strict-evidence.json retained: 16 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/split-strict-evidence.json; SHA256 14b21b93ae0e68aa6a906eac534c6908d3e175382b9cc1f10086ec35a39b1f38.
Full strict-baseline-accounting.json retained: 45 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/strict-baseline-accounting.json; SHA256 0c38ea3f13bcfaa4f49f562f09a29217c734f4e44018661f94e5733967a911ee.
Full strict-raw-observations.json retained: 3294 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/strict-raw-observations.json; SHA256 f8cf807dd80c241a551f50be1dcb69f305d333cfe9750c95258a22ebc25141ba.
Full gc-build-reaper-precondition-before-ci-pack-gate.json retained: 17 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/gc-build-reaper-precondition-before-ci-pack-gate.json; SHA256 6b2a24059d485401126f7e9e87dc5b6fe31fe07d808e4077ed469f9ab55006ba.
Full gc-build-reaper-precondition-before-ci-runner-policy.json retained: 17 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/gc-build-reaper-precondition-before-ci-runner-policy.json; SHA256 b12bc961cad419b99b34d274348bcac0025de70b0848496a6656f015e4819a07.
Full gc-build-reaper-precondition-before-ci-windows-lane.json retained: 17 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/gc-build-reaper-precondition-before-ci-windows-lane.json; SHA256 62a1896bf220572ed5c33f4a2d4c40bd45958ea79d15a4298f0a63bb040967e7.
Full gc-build-reaper-precondition-before-publish.json retained: 18 lines; /var/tmp/gc-gate-ga-0ig68f6p-mru3twj_/gc-build-reaper-precondition-before-publish.json; SHA256 6043d33c3d5120dbe37eb5b8f0997cf79a7067db724d6a4e946434798bcd6ce0.
Full Canonical execution receipt retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-0ig68f6p.c3/evidence/execution.json; SHA256 5dde7fcc2937cdade9b9edd22d08561ffdb5d326267374ac69714c669f40a3f3.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0ig68f6p.c3/evidence
