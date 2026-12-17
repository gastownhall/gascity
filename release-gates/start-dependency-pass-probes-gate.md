# Release gate: start-dependency probe passes

**Verdict:** **PASS**

This gate authorizes PR publication. MPR owns merge after required CI and all triggered deferred jobs succeed on this exact head. Prepared PR scope is verified; actual published body/head readback is a required postcondition before clearance and handoff.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Fresh review ga-13vh72sy directly covers the exact resolved source,including the carried prior reviewer tests. No branch-tip substitution or review carryover is claimed. |
| 2 | Acceptance | PASS | Complete production and new-test inspection,17 owned tests and5 unchanged compatibility controls verified. Required public scope and historical evidence are preserved in the prepared body; actual body readback remains a publication postcondition. |
| 3 | Full suite and required CI | PASS | 594 fresh remote reports across five phases,plus 30 strict reports. Native floor,latency,skip accounting and every CI-required leaf accounted. |
| 4 | Review findings | PASS | No unresolved HIGH,major or blocker. Optional blank-name hardening in sessionAlive remains minor and unreachable from valid current production callers per review. |
| 5 | Clean publication | PASS | Canonical tree clean; guarded publication requires exact source plus only the gate record,clean porcelain and preservation of ten unrelated drafts. |
| 6 | Merge state/build | PASS | Canonical merged tree build/nogo completed0 with RBE executor independently checked. No self-rebase. |
| 7 | One feature theme | PASS | Legacy start-dependency probe memoization,bounds and city/session key,its tests and owning requirements row. |

## Identity

deploy_bead: ga-6r85rp6y
build_bead: ga-j515qq
review_bead: ga-13vh72sy
reviewed_commit: 6bd8567cbebb81fc9e7196312d74136bcbd40fc8
gate_head: 6bd8567cbebb81fc9e7196312d74136bcbd40fc8
gate_base: a0bed95d03da007d331f3f7922113817cd5c200b
canonical_merge: 79dec9bb89a5b4cf359590d14ab629c49190932c
merge_state: clean (origin/main@a0bed95d03da007d331f3f7922113817cd5c200b); files: none
gate_base_kind: current-tip
merge_validation: Canonical merge built and tested here; MPR validates the actual merge result.
deploy_mode: remote
push_remote: fork
manifest: docs/PROJECT_MANIFEST.md absent; provided criteria,repository AGENTS.md,TESTING.md,Makefile and merged workflow applied.
recorded_utc: 2026-12-17T14:20:17.885747+00:00

## Acceptance and scope

AC1/2: openSessions caches one list and its error per pass;alive memo retains even unanswered observations. Wave order,each wave first filter and each recheck construct a fresh pass carrying the planner cityPath.
AC3: exactly one nonblank open bead ID is the observation target;zero/several matching beads use the prior name path. Six-row answer equivalence and explicit by-id call log have named PASS.
AC4/5/6: bounded observation derives from planner context and shares postStartObservationKey(cityPath,name). Unknown keeps dependents waiting and logs unverifiable. Three consecutive abandoned waits exhaust the pass budget;a timely answer resets it;an outstanding refusal neither counts nor resets. Planner tests prove bounded return,zero dependent starts and zero new calls under an outstanding key.
AC7: existing compatibility guards and signature-only old test edits pass. Test fixtures use fake runtimes and persisted memory stores;no runtime binary deployment was performed.
Requirement SESSION-RUNTIME-041 is unique in source and free at the pinned base. Pending cached-liveness correction ga-8snm9fb3 also proposes041;whichever lands second must take the next free ID through short review and re-gate. No conflict is silently resolved here.
Public text: Refs #7170 only;umbrella remains open. adoption_barrier.go:150 keeps the old cityPath-less workerSessionTargetAliveWithConfig call. No shared abandon-budget type exists at the pinned base,so this branch defines abandonBudget. SiblingK ga-oh6k1u and its review ga-3wxc98hv are closed but its current Git-resolved work remains unlanded;the live proof is retained.
Outside this slice: tick-wide cache;batch-size/three-stage changes;start wave;pre-Start calls;commit phase;prepareStartCandidateForCity;making the name path cheaper for every caller;v2 reconciler.
Historical RED is reviewer-recorded context: ad2160c2c731ac0e12645fdab8d0b182185be159 on its resolved parent fddac02db445954ba307b13e1ed1b73ff58a2f07 gives9/10 builder tests FAIL;the answer-equivalence table passes by design. Original review raw logs were removed;no new historical run/raw-log audit is claimed. Current canonical GREEN is independently established by this gate. The three planner mutation checks remain historical review evidence.

## Build and fast lane

INFO: Found 1531 targets...
INFO: Elapsed time: 189.719s, Critical Path: 155.75s
INFO: 29029 processes: 26030 remote cache hit, 2850 internal, 149 remote.
INFO: Build completed successfully, 29029 total actions
format_lane: pinned make fmt-check PASS
policy_lane: remote nogo/lint,shell guards and active hooks PASS
drift_lane: remote make bazel-sync then git diff --exit-code PASS
complexity_lane: zero-growth(ii) PASS;base/merge rolling-baseline stderr identical and pinned diff reports no threshold changes. No baseline edit.
Every fast lane ran in its own fresh view through load-gate-run,isolation wrapper and gate-base.sh. Wrapper PASS-THROUGH is disclosed in raw receipts,never called a scrubbed environment. Rootless Podman and ICU74 verified. Build cache is not fresh runtime credit.

## Runtime evidence

criterion3_start_utc: 2026-12-17T13:39:43.213505+00:00
evidence_pack_commit_before_command: 561d264694ed0a3f7262704653ca14acdda29978
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_cmd: Official gate-criterion3.sh complete chain; exact argv/cwd and phase commands retained.
test_counts: PASS=167596 FAIL=0 SKIP=630 (top-level per job,not unique tests)
diff_tests_executed: 17 owned and5 unchanged controls,all named PASS in their owning package logs
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-6r85rp6y.c3/evidence/remote/logs
platform_lane_log: n/a (no Windows-owned test)
ci_lane_run: n/a (no CI-config change)
waiver_ref: none
failure_attribution: none
heavy_mode: none
farm_test_seconds: 14929.712
per_lane_test_counts: {"canonical-main-and-floor": {"counts": {"FAIL": 0, "PASS": 167596, "SKIP": 630}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-6r85rp6y.c3/evidence/remote/logs", "named_owned_tests": []}, "floor": {"counts": {"FAIL": 0, "PASS": 24, "SKIP": 16}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-6r85rp6y.c3/evidence/remote/floor-logs", "named_owned_tests": []}, "split-strict": {"counts": {"FAIL": 385, "PASS": 21075, "SKIP": 155}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-6r85rp6y.c3/evidence/remote/split-strict/logs", "named_owned_tests": ["TestCandidateWaveOrder_FallsBackToSerialOnCycle", "TestCandidateWaveOrder_UsesLegacyAgentLabelTemplate", "TestDependencyProbe_AbandonBudgetNeedsConsecutiveWaits", "TestDependencyProbe_AbandonBudgetStopsAfterThreeConsecutiveWaits", "TestDependencyProbe_AnswerIsTheSameByIdAndByName", "TestDependencyProbe_OneBeadResolvesByIdOtherwiseByName", "TestDependencyProbe_OneOpenSessionListPerPass", "TestDependencyProbe_OutstandingAnswerNeitherCountsNorResets", "TestDependencyProbe_PlannerKeysTheProbeByItsCityPath", "TestDependencyProbe_PlannerProbesASharedDependencyOncePerPass", "TestDependencyProbe_PlannerWaitsOnAWedgedDependencyOnce", "TestDependencyProbe_ProbesEachDependencyOncePerPass", "TestDependencyProbe_UnansweredProbeIsMemoizedForThePass", "TestDependencyProbe_UsesTheCityPathKey", "TestDependencyProbe_WedgedDependencyIsBoundedAndKeyed", "TestDependencySessionStartInFlightFailsClosedOnSessionListError", "TestDependencySessionStartInFlightIgnoresClosedMetadataMatches"]}}
storage_split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1404.482, "ok": true, "owed": true, "reason": "the change touches cmd/gc/BUILD.bazel", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
strict_baseline_accounting: {"criterion": "Split-strict uses the workflow own verdict,not ordinary zero-FAIL accounting. Owned failures still block; lane-guard skips require CLAUSE3 passed-in measurement.", "every_raw_failure_is_listed": true, "known_failure_baseline_blobs": [{"blob": "b67e281670f87c3f759c0e257f53a6dea0875c90", "path": "cmd/gc/testdata/split_strict_known_failures.list", "unchanged_at_pinned_base": true}, {"blob": "569c1ba963514aef039301fda66b007062d85e77", "path": "internal/api/testdata/split_strict_known_failures.list", "unchanged_at_pinned_base": true}], "new_owned_cmd_tests": {"guard_skips_pending": [], "missing": [], "pass": 17, "total": 17}, "package_bound_membership_verified": true, "ratchet": {"phase_rc": 0, "reason": "the workflow's Split-strict verdicts step exited 0", "required": true, "schema": "split-strict-result/1", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"], "verdict": "pass", "verdict_from": "tree", "verdict_rc": 0}, "raw_counts": {"FAIL": 385, "PASS": 21075, "SKIP": 155}, "raw_failed_observations": 385, "raw_observations": "/var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/strict-raw-observations.json", "unlisted": []}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 80.106, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=63.58 load5=73.12 load15=37.80 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=20s load1=45.53 load5=68.38 load15=37.00 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=8 max_load1=45.53 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 34.00 64.27 36.31 8/963 41055"], "window": {"max_load1": "45.53", "over_threshold": 0, "readings": 8, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
skip_justification: {"base_comparison_jobs_complete": 5, "base_comparison_jobs_owed": 5, "base_skip_observations_compared": 503, "comparisons": [{"compare_log": "/var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/base-skip-job-0-compare.txt", "job": 0, "judged": 73, "pre_existing": 73}, {"compare_log": "/var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/base-skip-job-1-compare.txt", "job": 1, "judged": 195, "pre_existing": 195}, {"compare_log": "/var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/base-skip-job-2-compare.txt", "job": 2, "judged": 4, "pre_existing": 4}, {"compare_log": "/var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/base-skip-job-3-compare.txt", "job": 3, "judged": 195, "pre_existing": 195}, {"compare_log": "/var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/base-skip-job-4-compare.txt", "job": 4, "judged": 36, "pre_existing": 36}], "floor_nested_skip_records": 74, "floor_unchanged_sites": 47, "main_remote_skip_records": 812, "owned_tests": "All17 owned tests have real named PASS; no owned skip attributed.", "pass": true, "reason": "Each non-owned printed skip site is unchanged. The ownership tool identifies shared test helpers in cmd/gc/session_dependency_probe_test.go; own test-binary import closures decide affected package reach; own test-binary import closures were computed for unit/integration/acceptance. Each skipped test in reach was rerun at the pinned base with its same phase command/tags and its skip reason compared by the official tool. No other shared/helper package exists in the actual explain output. Native floor skips were likewise inventoried and compared wherever owed.", "remote_unchanged_sites": 320, "shared_reach": {"acceptance": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-tags=acceptance_a", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/cmd/gc\") (eq . \"github.com/gastownhall/gascity/cmd/gc [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test [github.com/gastownhall/gascity/cmd/gc.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the actual shared-hunk cmd/gc package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["cmd/gc/session_dependency_probe_test.go: 1 SHARED-HUNKS"], "stderr": ""}, "integration": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-tags=integration", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/cmd/gc\") (eq . \"github.com/gastownhall/gascity/cmd/gc [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test [github.com/gastownhall/gascity/cmd/gc.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the actual shared-hunk cmd/gc package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["cmd/gc/session_dependency_probe_test.go: 1 SHARED-HUNKS"], "stderr": ""}, "unit": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/cmd/gc\") (eq . \"github.com/gastownhall/gascity/cmd/gc [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test [github.com/gastownhall/gascity/cmd/gc.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the actual shared-hunk cmd/gc package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["cmd/gc/session_dependency_probe_test.go: 1 SHARED-HUNKS"], "stderr": ""}}}
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 9.46
run_max_load: 12.87
run_mean_load: 11.8
run_readings: 7
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 48.09920120239258, "waited_seconds": 0.001}
skip_inventory: Full field retained in execution receipt and compact proof.
owned_topup: []
floor_topup: Full field retained in execution receipt and compact proof.
delta_gate: {"applied": false, "base": "a0bed95d03da007d331f3f7922113817cd5c200b", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "6bd8567cbebb81fc9e7196312d74136bcbd40fc8", "merge": "79dec9bb89a5b4cf359590d14ab629c49190932c", "mode": "shadow", "phases": {}, "plan_sha256": "719debdb1f8667cad2aec8817b89b30287a3a50f2ea0debd437361d4dc43521b", "prior": null, "reason": "not-gate-pr", "tests": {}}

## CI-required accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.hfgxcozp a0bed95d03da007d331f3f7922113817cd5c200b 6bd8567cbebb81fc9e7196312d74136bcbd40fc8 fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs;aggregators have no separate status.

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.hfgxcozp a0bed95d03da007d331f3f7922113817cd5c200b 6bd8567cbebb81fc9e7196312d74136bcbd40fc8 fork; exit0; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ci-required-closure-output.txt |
| runner-policy | LOCAL-PASS | python3 .github/workflows/scripts/runner_policy.py [cwd=.]; all exit0; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ci-required-runner-policy-result.json |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./... [cwd=.]; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/... [cwd=tools/nogo]; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; all exit0; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ci-required-windows-lane-result.json |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; reach internal/session/REQUIREMENTS.md; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ci-required-windows-native-reach.json |

windows_reach: credential-provider-windows=none; windows-lane-test=internal/session/REQUIREMENTS.md
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

## Retained proof

Full gate-context-snapshot.json retained: 58 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gate-context-snapshot.json; SHA256 c80db9f88f6580a13c3589dc6982d6541eb506795b04cb8612497baac4179e60.
Full bead-before-claim.json retained: 29 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/bead-before-claim.json; SHA256 10bde0c0911a48a3c01ebb707c20417513c5e2b23fd4531cc97e64aa5b85a2d9.
Full ga-j515qq.json retained: 96 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ga-j515qq.json; SHA256 9a2b3dfb49f216c3b3d0b5fb1e0d906e6fc39f7ee70a57917fbbb1f6bf662e79.
Full ga-13vh72sy.json retained: 34 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ga-13vh72sy.json; SHA256 8fdcae7f644857e95be80026ec01429398fe165e381a49e622c67fa6a12f8175.
Full review-source-proof.json retained: 10 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/review-source-proof.json; SHA256 4123a5bbc33df8dae8265ad1e6b5b5c78d8e7541c657d19f3b1e8d8558be9120.
Full team-source-provenance.json retained: 22 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/team-source-provenance.json; SHA256 f1ad9258227bfbb7fc635bfe0bbf36d61580647f8df7bde4a2304e159fd54725.
Full acceptance-inspection.json retained: 22 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/acceptance-inspection.json; SHA256 c9da2df362c8349423f41bb39060c7a93d55e4f82124622b821fd20319a954b7.
Full public-scope-verification.json retained: 190 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/public-scope-verification.json; SHA256 83010a6efb44318e0e50d0bc98822a96476671286516974185ead0f2629d2ce7.
Full historical-red-record.json retained: 17 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/historical-red-record.json; SHA256 e5e1b9f99f745ff1b98f37ce152d69d218136c9870bf62b341f8813c6b0c7dde.
Full public-scope-draft-proof.json retained: 27 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/public-scope-draft-proof.json; SHA256 83e8ff64f0e4b1bca8afcd380b498bf2a7573cb87f8f39651c768cd70166b61d.
Full pr-body.md retained: 26 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/pr-body.md; SHA256 1dfc1ba2fc96aa59bafa77237322ac5fc09492154d3db3ece8c873deb17df8b6.
Full manifest-resolution.json retained: 11 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/manifest-resolution.json; SHA256 2473cdd8a56d9d6cfc1f804c42d5cb8b36530ef789c47820da2c1d2ae10d5b4d.
Full preflight-commit-pulls.json retained: 1 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/preflight-commit-pulls.json; SHA256 4f53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945.
Full source-paths.txt retained: 7 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/source-paths.txt; SHA256 e492a4ac2ec75c85f9d4f5a0c4fe550ea3f01a5acfef0e34e6b11e22ed7820c1.
Full owned.txt retained: 17 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/owned.txt; SHA256 ec02446bcb02428f95ff1c99cb3b7aaa8c476e4d7f281e060bd9eeb778a6fa36.
Full owned-explain.txt retained: 239 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/owned-explain.txt; SHA256 8092c84fbaacfafbfd23845846b74d456511f928fad9d2449fe611f9b65ca670.
Full guard-tests.txt retained: 5 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/guard-tests.txt; SHA256 ef1680ecfff2d242ac96c14dee26f8a01a909031bf3470fe1548c55e3ddb0566.
Full package-case-binding.json retained: 1038 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/package-case-binding.json; SHA256 e65b5f76577a903f34d4a64430d8a516a156c8a40b7e7e15634281241bb886c3.
Full test-evidence-canonical.txt retained: 23 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/test-evidence-canonical.txt; SHA256 099ddd371c31402ccb5f5e4d5d91f2ec111641432ad044703f57255a4ed6b7e5.
Full test-evidence-guards.txt retained: 11 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/test-evidence-guards.txt; SHA256 ee1e8692f0ab38580aa7a4a97aa956502abeb06fd5166a4d16fc1dcb40db7c79.
Full lane-case-counts.json retained: 47 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/lane-case-counts.json; SHA256 d66f030186efd9d6e25db167e496b73be4c0faa8feb47daa76944dcb268ee26e.
Full canonical-command-ledger.json retained: 27 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/canonical-command-ledger.json; SHA256 cb76cbaa7bdb56c918d5f9cba8f333d239f814f268865f2f36f2257947f29f21.
Full all-retained-raw-log-manifest.json retained: 3192 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/all-retained-raw-log-manifest.json; SHA256 54fb828185c3d44f0d6cd6bf45ad687c2d5237cc8a88c17ec69319450129bc28.
Full floor-log-retention-map.json retained: 86 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/floor-log-retention-map.json; SHA256 b8d80636db46b75f5eb0339f0e0b0cb0aa60efdb92a3532cfb95ce4458c590e6.
Full execution-compact.json retained: 1 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/execution-compact.json; SHA256 c03cf68ac14b0db33d55d7bcdf46d1baaa91be5268539ccebc6b217ba5933f37.
Full skip-audit-summary.json retained: 111 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/skip-audit-summary.json; SHA256 8cebee49794efdc7f1a7aa45d812f3c28af94ee772abc460b96a8a19251bedc5.
Full skip-sites-merged.txt retained: 320 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/skip-sites-merged.txt; SHA256 11b76ee4a93e4f977bb1aac0577c1c0e5acbd1aeaedf42e08b6d06a27f031fc9.
Full floor-skip-sites-merged.txt retained: 47 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full skip-reach.json retained: 67 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/skip-reach.json; SHA256 f83ae2ecf5bddb7caeb283855b3d730a37fc1967c0b2bc418fb669901bdd5b04.
Full base-skip-plan-final.json retained: 511 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/base-skip-plan-final.json; SHA256 40e78ffd6184cefb1b54affc4b74e72a8ef8caa465edccfdd240a795f75328a5.
Full base-skip-results.json retained: 142 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/base-skip-results.json; SHA256 4c331185e613995dcb92c19c563a2f20e38ba8916a584337e85572077e1cb11e.
Full c6-command.json retained: 28 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/c6-command.json; SHA256 c4646363a887b0758b4e39a454543a79156ca29471aa69218f9bc714b9bcbfc5.
Full c6-output.txt retained: 156 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/c6-output.txt; SHA256 665097e4ecd06199f08949cf474c43d99456c6e2b89e9432ce65ac604c30931a.
Full c6-prelaunch-classification.json retained: 22 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/c6-prelaunch-classification.json; SHA256 175767f4dafd885312afa5afb1b474cf725530f4369725c973e8202128e83904.
Full fast-results.tsv retained: 5 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/fast-results.tsv; SHA256 b83621306c98b3b16fe096048623d65cfb0e99ef496c7fbbbecd9181918d6be1.
Full fast-format.log retained: 13 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/fast-format.log; SHA256 7a315cdea2de0a2c4d7f17bcbcd9c7f3cacea01c38cef10653a6325f867f01ac.
Full fast-policy.log retained: 117 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/fast-policy.log; SHA256 02b7f9b800033f6493a245b1e9ac95a5714d37084c87dc99be27d5c9d20804a8.
Full fast-drift.log retained: 59 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/fast-drift.log; SHA256 eb14ad6063e0fbe89df56baeee49e6018ffdb8cc78a7fdccd913e36767dde76e.
Full fast-complexity.log retained: 15 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/fast-complexity.log; SHA256 5f77006ee0c26de4f570565d879c0983b6a07a6fb4540ad6580cd286b9aa951d.
Full fast-runtime.log retained: 21 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/fast-runtime.log; SHA256 f9f731671cb95ee3842c8474e6799b77c300525179d22d8b2de25ad7e6159cc0.
Full complexity-results.json retained: 19 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/complexity-results.json; SHA256 913aa94a9448a738fe1dd0e1b898f4d8716c9b9377d369664286144567d0936e.
Full complexity-base.log retained: 296 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/complexity-base.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-merge.log retained: 296 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/complexity-merge.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-diff.log retained: 2 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/complexity-diff.log; SHA256 dc6834eb93a63dc1c7e4c5f0aa72fd8984ab23b4400bb96d56a86598161c2afc.
Full known-red-precheck.json retained: 21 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/known-red-precheck.json; SHA256 bd963a87a24bff409d3b57eda3b1e7f25e4bc0a628b25cebea80bb05e00e018f.
Full heavy-classify.txt retained: 2 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/heavy-classify.txt; SHA256 63e4b5b931f4148fd9fae82ac652db05ecaf72baeb0b019a88deabed6225ef75.
Full deploy-test-mode.txt retained: 1 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/deploy-test-mode.txt; SHA256 d390373c289bd56b396da563cbd849c64e8551b0c31d9d7740eec5ff403f4464.
Full ancestry-scope-receipt.json retained: 12 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ancestry-scope-receipt.json; SHA256 0645488aa9ecf978778b4e50a42304e6fcc8221cf5d8cb9e2571658360fce2c5.
Full ci-required-accounting-retained.json retained: 129 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ci-required-accounting-retained.json; SHA256 59a65194514d5eca09631a8f90464db2732604a828c152a4a25679f813779c8e.
Full ci-required-closure.json retained: 14 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ci-required-closure.json; SHA256 abe7f0fbf812db43e3f7029a3996c1d21f938d9da346b1b5e19cddeb5e086462.
Full ci-required-credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ci-required-credential-windows-reach.json; SHA256 ec2f289ee33af2e9f459f80072e847febf5a9898c35d19323fda7c9029161413.
Full ci-required-windows-native-reach.json retained: 200 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ci-required-windows-native-reach.json; SHA256 d7936b501224f0aa3073b4478ca904a280630a6fad4bbb33f7d0753573ac7681.
Full ci-required-retained-manifest.json retained: 140 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/ci-required-retained-manifest.json; SHA256 913b281ce6240a9d8118a51bed43d5450f99a822129481a1c0abfbc902fc4b24.
Full strict-baseline-accounting.json retained: 45 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/strict-baseline-accounting.json; SHA256 5835f6a4a835b28a57f0bceaa5f84830f84595274dce0e3ccf6d01a49a5b7000.
Full split-strict-evidence.json retained: 16 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/split-strict-evidence.json; SHA256 f744dd02fe129097ac7f987ce87dba048dec9f7841579382ec137025c64f49b1.
Full gc-build-reaper-precondition-before-base-skip-job-a.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-base-skip-job-a.json; SHA256 5aa36dbaa3a44f25c048d36a5012e8dd86c205616f98d48d573c73fe1b422c10.
Full gc-build-reaper-precondition-before-base-skip-job-b.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-base-skip-job-b.json; SHA256 64af5abd37834d5a1d6540efcb2577dc53822d909c029598b320b8a61e55d78c.
Full gc-build-reaper-precondition-before-base-skip-job-c.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-base-skip-job-c.json; SHA256 6542a9f0f4220ba3cfc3f26654d9dfeae9bfcfb992b876942261faa3686c882a.
Full gc-build-reaper-precondition-before-base-skip-job-d.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-base-skip-job-d.json; SHA256 245e8e9a6cc14e66d81775be6d571a5de4430a6faedd346805038e09714c3663.
Full gc-build-reaper-precondition-before-base-skip-job-e.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-base-skip-job-e.json; SHA256 6abeee2be01e42929345e333d1250bede3b85064575bd65252c06f5bbc0de90b.
Full gc-build-reaper-precondition-before-ci-runner-policy.json retained: 17 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-ci-runner-policy.json; SHA256 3186ec486a0d62d60b8c994c355b1500f46b492595ad48d3c4a028b938efc76f.
Full gc-build-reaper-precondition-before-ci-windows-lane.json retained: 17 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-ci-windows-lane.json; SHA256 95006d0d4a7cd4c37891134a5f40f04a8a4b75dd428b9e5bfc0a3cbfdaa43bbc.
Full gc-build-reaper-precondition-before-complexity-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-complexity-lane.json; SHA256 7f4707668e2972f3982ddcd46955a762378a444c2b090b7c91024598cd6e7324.
Full gc-build-reaper-precondition-before-criterion-six.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-criterion-six.json; SHA256 3d3f6383130b1a85d162d7f339f8127fc22a2297215927041884fe72c91d1808.
Full gc-build-reaper-precondition-before-criterion-three.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-criterion-three.json; SHA256 8a1e105b0144752cec648a7e157d1bee1b9668323df6ec3144fac26d17e3390c.
Full gc-build-reaper-precondition-before-drift-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-drift-lane.json; SHA256 f48675608c6b4e79ac492f799357a53d26848a928d242a017b7418b8818328ed.
Full gc-build-reaper-precondition-before-format-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-format-lane.json; SHA256 505da5cb3f51ca0e931980c23a43cd3e4e42e37f8131c3293ae796aa83186251.
Full gc-build-reaper-precondition-before-policy-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-policy-lane.json; SHA256 9435787325426f77660f5d652baa501008e0314d435c66e97ae8f9b863c6b25d.
Full gc-build-reaper-precondition-before-publish.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-publish.json; SHA256 b1b432ffed8f054f91239971c112625c2c649fecbd0687297c7dd2104851186c.
Full gc-build-reaper-precondition-before-runtime-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-6r85rp6y-q_g5y9h5/gc-build-reaper-precondition-before-runtime-lane.json; SHA256 3e1357108b5f22677b0b72d4e368a157a58f70ec02c5c002b465d56749b818e6.
Full Canonical execution receipt retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-6r85rp6y.c3/evidence/execution.json; SHA256 85273f5ce2b407f03c19fd2570c4d2c5a83043e38d7cca61141bcf51f9435ce2.

## Compared skip reason normalization

COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a14)

The raw logs were not changed. The ordinary pre-push hook will run: this additive checklist correction is a second record commit above the reviewed source,so the single-record-commit skip does not apply.
