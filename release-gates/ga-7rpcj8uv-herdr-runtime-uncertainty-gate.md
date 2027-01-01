# Release gate: preserve herdr runtime uncertainty

**Verdict:** **PASS**

PR-open clearance. Merge remains MPR authority after required CI and every triggered deferred job succeeds on the exact published head. Native Windows herdr behavior and live-server Tier L observations remain unverified under their separate scope; no lab, cutover or workflow dispatch was performed.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Reviewed source | PASS | Round2 reviewer ga-9eevefz1 PASS names the Git-resolved source below; no carryover, source repin or branch-tip substitution. |
| 2 | Acceptance | PASS | FR01–06 mapped below to the independently read implementation and fresh named tests. Scope:8 Go files,110 production changed lines,605 total Go changed lines,one design paragraph. Complexity zero growth verified against the pinned base; reviewed compiling mutation evidence retained. |
| 3 | Full suite and CI jobs | PASS | 624 fresh remote test actions; complete canonical chain valid=true/exit0;14 owned tests and8 guards verified by name; native floor and latency complete; non-owned skip audit includes same-command BASE comparisons. Every CI-required leaf accounted below. |
| 4 | Review findings | PASS | Latest review: no blocker,major or unresolved HIGH. Optional wording residual and separately scoped native/lab verification are recorded, not presented as new evidence. |
| 5 | Clean final branch | PASS | Canonical scratch clean; publication guards enforce exact reviewed source plus one gate-record commit, clean porcelain and preservation of unrelated role drafts before push. |
| 6 | Merge state and build/vet | PASS | Clean hooks-off canonical merge at pinned main; full Bazel build/nogo completed0 with prelaunch-proven remote executor. Output retained below. |
| 7 | One theme | PASS | Runtime uncertainty propagation and its provider/worker tests form one feature. Ancestry/cascade scope guard0; no unrelated theme or internal-doc contamination. |

## Identity

deploy_bead: ga-7rpcj8uv
build_bead: ga-3pkqth5j
review_bead: ga-9eevefz1
reviewed_commit: 029251aa35dfe52e6b0dd1010cc95028b9a67a4c
gate_head: 029251aa35dfe52e6b0dd1010cc95028b9a67a4c
gate_base: c7fa90fab14525e904bd4b818fb461dbcfe6a583
canonical_merge: 30dc6cf9ca1e2eb73bcba2eb7b7687fb47379e7d
merge_state: clean (origin/main@c7fa90fab14525e904bd4b818fb461dbcfe6a583); files: none
gate_base_kind: current-tip
merge_validation: clean merge result built and tested here; MPR validates the actual merge head.
deploy_mode: remote; push_remote: fork
recorded_utc: 2026-12-17T06:13:21.479087+00:00
preflight: primary source-to-PR lookup returned no PR; normal deploy path.
manifest: docs/PROJECT_MANIFEST.md absent; supplied release criteria, repository TESTING.md,Makefile and gate conventions applied.

## Acceptance evidence

FR-01: TestHerdrObservationPreservesUnknown, TestHerdrUnreadableIdentityIsNeverAbsence — named PASS in canonical/guard reader; source semantics inspected.
FR-02: TestHerdrProbeRejectsGoneTextWithoutCode, TestHerdrUnknownStartPreservesWorkdirAndBinding — named PASS in canonical/guard reader; source semantics inspected.
FR-03: TestHerdrUnknownStartPreservesWorkdirAndBinding, TestHerdrWorkerUnavailableStartDefers — named PASS in canonical/guard reader; source semantics inspected.
FR-04: TestHerdrObservationClassifiesEndpointEvidence, TestHerdrUnreadableIdentityIsNeverAbsence — named PASS in canonical/guard reader; source semantics inspected.
FR-05: TestHerdrAnsweredObservationKeepsExistingVerdict, TestHerdrBoolObservationsKeepTheirShape, TestClassifyBinding, TestProviderRootIdentityUnknown, TestStartReplacesRestoredShellPane, TestBindPlacementRewritesRootIdentityPair, TestStartBindsRootIdentity — named PASS in canonical/guard reader; source semantics inspected.
FR-06: TestFakeProfilesMatchTheirBackends, TestHerdrWorkerObservationDefersUnknownBeforeStart, TestHerdrWorkerObservationDefersUnknownAfterStart, TestHerdrWorkerConfirmedDeathRetainsFailure, TestHerdrWorkerUnknownShutdownRetainsSession, TestHerdrWorkerUnknownStoreSweepRetainsSession — named PASS in canonical/guard reader; source semantics inspected.

NFR01: scope-envelope.json and canonical-scope-proof.json prove the reviewed/canonical file and line envelopes agree. No new generic interface,type,primitive,freshness claim,timer,retry or persistent state. The new public provider method implements the existing optional interface; the private error wrapper gains standard Unwrap behavior to preserve its sanitized exit cause. cmd/gc production change is a comment correction; no worker/session production logic or Windows-only test changed.
NFR02: base and canonical complexity-check each exit2 with byte-identical rows; complexity-diff prints diff against the pinned SHA then no threshold changes. This satisfies zero-growth clause(ii); no baseline edit or deleted still-live function.
NFR03: reviewer independently reproduced M1–M12 (12 compiling kills), plus X1/X3/X7 kills. Round2 token identity preserves that reviewed behavior; these are reviewer evidence,not newly run deploy mutations. Deploy fresh tests independently verify14 owned tests and8 guards.
Native Windows: UNVERIFIED for herdr behavior; Linux-injected listener-unavailable shapes do not claim native runtime evidence. CI-native deferrals remain separately listed.
Tier L L1–L3: existing PM-owned ga-1bh2qynd/readiness ga-5elpiz28 retain separate execution authority. This gate did not operate any live herdr server,lab or cutover.
Minor non-blocking review note: the design paragraph names pane_not_found narrowly; the existing typed classifier also accepts not_found/*_not_found. Error text alone cannot establish absence.

## Build and fast lane

Prelaunch C6 classification: no-wait/executor-rc; remote rc installed before launch. Build cache hits are build evidence only,never fresh runtime credit.
INFO: Found 1531 targets...
INFO: Elapsed time: 207.242s, Critical Path: 163.94s
INFO: 29029 processes: 25172 remote cache hit, 2850 internal, 1007 remote.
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

criterion3_start_utc: 2026-12-17T05:33:36.782483+00:00
evidence_pack_commit_before_command: f611e07bcea7030d8af4170cbc8f5ad330d16d62
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_cmd: official gate-criterion3.sh full canonical chain; exact argv/cwd and phase commands retained.
test_counts: PASS=167413 FAIL=0 SKIP=630 (top-level per job; subtests excluded,not unique cases).
diff_tests_executed: all14 derived owned tests PASS by name; all8 compatibility guards PASS by name.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-7rpcj8uv.c3/evidence/remote/logs
platform_lane_log: n/a (no Windows-tagged owned test).
ci_lane_run: n/a (no CI configuration changed).
waiver_ref: none
failure_attribution: none
heavy_mode: none
farm_test_seconds: 13653.81
per_lane_test_counts: {"canonical-main-and-floor": {"counts": {"FAIL": 0, "PASS": 167413, "SKIP": 630}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-7rpcj8uv.c3/evidence/remote/logs", "named_owned_tests": []}, "floor": {"counts": {"FAIL": 0, "PASS": 24, "SKIP": 16}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-7rpcj8uv.c3/evidence/remote/floor-logs", "named_owned_tests": []}, "split-strict": {"counts": {"FAIL": 385, "PASS": 21067, "SKIP": 155}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-7rpcj8uv.c3/evidence/remote/split-strict/logs", "named_owned_tests": ["TestHerdrWorkerConfirmedDeathRetainsFailure", "TestHerdrWorkerObservationDefersUnknownAfterStart", "TestHerdrWorkerObservationDefersUnknownBeforeStart", "TestHerdrWorkerUnavailableStartDefers", "TestHerdrWorkerUnknownShutdownRetainsSession", "TestHerdrWorkerUnknownStoreSweepRetainsSession"]}}
storage_split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1419.203, "ok": true, "owed": true, "reason": "the change touches cmd/gc/BUILD.bazel", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
split_strict_raw_accounting: {"criterion": "split-strict judged by workflow own verdict,not ordinary zero-failure tally; explicit mol-deployer-gate SPLIT-STRICT LANE", "every_raw_failure_is_listed": true, "known_failure_baseline_blobs": [{"blob": "b67e281670f87c3f759c0e257f53a6dea0875c90", "path": "cmd/gc/testdata/split_strict_known_failures.list", "unchanged_at_pinned_base": true}, {"blob": "569c1ba963514aef039301fda66b007062d85e77", "path": "internal/api/testdata/split_strict_known_failures.list", "unchanged_at_pinned_base": true}], "new_owned_cmd_tests": "All6 PASS,0FAIL,0SKIP in strict logs", "ordinary_suite": "167413PASS/0FAIL/630SKIP; no ordinary failure attributed", "package_bound_membership_verified": true, "ratchet": "PASS,30/30 reports,0newfailures,0combined-line-capproblems", "raw_counts": {"FAIL": 385, "PASS": 21067, "SKIP": 155}, "raw_failed_observations": 385, "raw_observations": "/var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/strict-raw-observations.json", "unlisted": []}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 78.111, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=52.59 load5=51.03 load15=25.01 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=10s load1=44.50 load5=49.35 load15=24.74 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=8 max_load1=44.50 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.11 45.79 24.22 8/971 40902"], "window": {"max_load1": "44.50", "over_threshold": 0, "readings": 8, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
skip_justification: {"base_comparison_jobs_complete": 8, "base_comparison_jobs_owed": 8, "base_skip_observations_compared": 524, "comparisons": [{"compare_log": "/var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/base-skip-job-0-compare.txt", "job": 0, "judged": 73, "pre_existing": 73}, {"compare_log": "/var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/base-skip-job-1-compare.txt", "job": 1, "judged": 7, "pre_existing": 7}, {"compare_log": "/var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/base-skip-job-2-compare.txt", "job": 2, "judged": 195, "pre_existing": 195}, {"compare_log": "/var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/base-skip-job-3-compare.txt", "job": 3, "judged": 4, "pre_existing": 4}, {"compare_log": "/var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/base-skip-job-4-compare.txt", "job": 4, "judged": 195, "pre_existing": 195}, {"compare_log": "/var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/base-skip-job-5-compare.txt", "job": 5, "judged": 7, "pre_existing": 7}, {"compare_log": "/var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/base-skip-job-6-compare.txt", "job": 6, "judged": 36, "pre_existing": 36}, {"compare_log": "/var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/base-skip-job-7-compare.txt", "job": 7, "judged": 7, "pre_existing": 7}], "floor_nested_skip_records": 74, "floor_unchanged_sites": 47, "main_remote_skip_records": 812, "owned_tests": "All14 owned tests and8 compatibility guards have real named PASS; no owned skip attributed.", "pass": true, "reason": "Each non-owned printed skip site is unchanged. The ownership tool identifies shared helpers in cmd/gc and herdr; own test-binary import closures were computed for unit/integration/acceptance. Each skipped test in reach was rerun at the pinned base with its same phase command/tags and its skip reason compared by the official tool. No other shared/helper package exists in the actual explain output. Native floor skips were likewise inventoried and compared wherever owed.", "remote_unchanged_sites": 320, "shared_reach": {"acceptance": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-tags=acceptance_a", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/cmd/gc\") (eq . \"github.com/gastownhall/gascity/cmd/gc [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr [github.com/gastownhall/gascity/internal/runtime/herdr.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test [github.com/gastownhall/gascity/internal/runtime/herdr.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc", "internal/runtime/herdr"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to both shared-hunk packages and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["cmd/gc/herdr_observation_uncertainty_test.go: 1 SHARED-HUNKS", "internal/runtime/herdr/observation_uncertainty_test.go: 1 SHARED-HUNKS"], "stderr": ""}, "integration": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-tags=integration", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/cmd/gc\") (eq . \"github.com/gastownhall/gascity/cmd/gc [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr [github.com/gastownhall/gascity/internal/runtime/herdr.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test [github.com/gastownhall/gascity/internal/runtime/herdr.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc", "internal/runtime/herdr"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to both shared-hunk packages and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["cmd/gc/herdr_observation_uncertainty_test.go: 1 SHARED-HUNKS", "internal/runtime/herdr/observation_uncertainty_test.go: 1 SHARED-HUNKS"], "stderr": ""}, "unit": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/cmd/gc\") (eq . \"github.com/gastownhall/gascity/cmd/gc [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test\") (eq . \"github.com/gastownhall/gascity/cmd/gc_test [github.com/gastownhall/gascity/cmd/gc.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr [github.com/gastownhall/gascity/internal/runtime/herdr.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test\") (eq . \"github.com/gastownhall/gascity/internal/runtime/herdr_test [github.com/gastownhall/gascity/internal/runtime/herdr.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc", "internal/runtime/herdr"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to both shared-hunk packages and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["cmd/gc/herdr_observation_uncertainty_test.go: 1 SHARED-HUNKS", "internal/runtime/herdr/observation_uncertainty_test.go: 1 SHARED-HUNKS"], "stderr": ""}}}
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 6.87
run_max_load: 8.77
run_mean_load: 8.33
run_readings: 7
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 48.187374114990234, "waited_seconds": 0.001}
skip_inventory: Full field preserved in retained canonical execution receipt and execution-compact.json below.
owned_topup: []
floor_topup: Full field preserved in retained canonical execution receipt and execution-compact.json below.
delta_gate: {"applied": false, "base": "c7fa90fab14525e904bd4b818fb461dbcfe6a583", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "029251aa35dfe52e6b0dd1010cc95028b9a67a4c", "merge": "30dc6cf9ca1e2eb73bcba2eb7b7687fb47379e7d", "mode": "shadow", "phases": {}, "plan_sha256": "74932e1b62c44db105dec5b6cd6ee0825e7f9310a73e645a28886b99201967c0", "prior": null, "reason": "not-gate-pr", "tests": {}}

## Required CI job accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.apsjpt21 c7fa90fab14525e904bd4b818fb461dbcfe6a583 029251aa35dfe52e6b0dd1010cc95028b9a67a4c fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs; aggregator carries no independent status.

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.apsjpt21 c7fa90fab14525e904bd4b818fb461dbcfe6a583 029251aa35dfe52e6b0dd1010cc95028b9a67a4c fork; exit0; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ci-required-closure-output.txt |
| runner-policy | LOCAL-PASS | python3 .github/workflows/scripts/runner_policy.py [cwd=.]; all exit0; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ci-required-runner-policy-result.json |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./... [cwd=.]; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/... [cwd=tools/nogo]; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; all exit0; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ci-required-windows-lane-result.json |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; reach internal/runtime/fake_profile.go, internal/runtime/herdr-provider-design.md, internal/runtime/herdr/BUILD.bazel, internal/runtime/herdr/capabilities.go, internal/runtime/herdr/client.go, internal/runtime/herdr/observation_uncertainty_test.go, internal/runtime/herdr/panebinding.go, internal/runtime/herdr/provider.go; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ci-required-windows-native-reach.json |

windows_reach: credential-provider-windows=none; windows-lane-test=internal/runtime/fake_profile.go, internal/runtime/herdr-provider-design.md, internal/runtime/herdr/BUILD.bazel, internal/runtime/herdr/capabilities.go, internal/runtime/herdr/client.go, internal/runtime/herdr/observation_uncertainty_test.go, internal/runtime/herdr/panebinding.go, internal/runtime/herdr/provider.go
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

## Retained proof

Full lane-case-counts.json retained: 36 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/lane-case-counts.json; SHA256 bca09e31249fac5f9f1359e779608d25b26804c1e7bb0a60ef1f3215113c8ab2.
Full gate-context-snapshot.json retained: 53 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/gate-context-snapshot.json; SHA256 8b156f0a0f46854b3ab6ed5a5e55353d00c10be3604544f0d8765e23fba96c3c.
Full bead-intake.json retained: 34 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/bead-intake.json; SHA256 cc003ded242182f939dcaf69d72120d96237f64dcd9a8b727bf4afd0396ddaee.
Full ga-3pkqth5j.json retained: 157 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ga-3pkqth5j.json; SHA256 359a6d79baa2c69101cbbe5ff7d69b126c1d7f544768db37bedb68ac776c19e6.
Full ga-9eevefz1.json retained: 103 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ga-9eevefz1.json; SHA256 841bf085bbfe130ccd2574958529d88c29a7ef50bd97bff44fdb1dfe06d6998f.
Full acceptance-inspection.json retained: 113 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/acceptance-inspection.json; SHA256 25efe05c9b7ef5c97f4cc5e6b0c51a4614c5afcbf3abbc435fc97198393e108d.
Full scope-envelope.json retained: 64 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/scope-envelope.json; SHA256 1a94fc645af5608a08d3e3784fccb7401d0e1ef54c3475d91284f8c0c78dfd85.
Full canonical-scope-proof.json retained: 8 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/canonical-scope-proof.json; SHA256 723010a224c50931b8f8fedebb8575bd64a2980bc60a6541792867c58b0b14be.
Full owned.txt retained: 14 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/owned.txt; SHA256 aebd3fb512f44dde0fb5fc3207c311a8170b524531a3c539f1d09e11128a2af1.
Full owned-explain.txt retained: 42 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/owned-explain.txt; SHA256 81fce36f59035b536b73702c85b796bd740d729a368618d699e94297b52c44fa.
Full test-evidence-canonical.txt retained: 20 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/test-evidence-canonical.txt; SHA256 c0b2a051a5faae2626cf1b1b8fd87a18d5336906eeb40c9c46acf1b9a9e6a212.
Full test-evidence-canonical-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/test-evidence-canonical-receipt.json; SHA256 3b551b5eb0be07e6551eac89f85419dac4bbacab439bf2816b39e8fe54fcb32b.
Full test-evidence-guards.txt retained: 14 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/test-evidence-guards.txt; SHA256 b22487cc903a6875f7646e100fd26a560a06b213a167c508645ad08439f1e4c8.
Full test-evidence-guards-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/test-evidence-guards-receipt.json; SHA256 f865a500e8e9060ea5cad141cacdc2094a4d4cc6f9641dd08fea295295b352de.
Full execution-compact.json retained: 1 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/execution-compact.json; SHA256 719b8244e68d66327012e415d5c3454d387db186440e2f46475d8138964186bd.
Full canonical-command-ledger.json retained: 27 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/canonical-command-ledger.json; SHA256 d7b11ea620b39339e4bf96cd31ea6409aacb4937650f29c31305321f7060532e.
Full skip-audit-summary.json retained: 135 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/skip-audit-summary.json; SHA256 6aa6eff4466338b0b6b1c6dce6d33408d0862052af556fc94cab50a08a68f6dd.
Full skip-sites-merged.txt retained: 320 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/skip-sites-merged.txt; SHA256 11b76ee4a93e4f977bb1aac0577c1c0e5acbd1aeaedf42e08b6d06a27f031fc9.
Full floor-skip-sites-merged.txt retained: 47 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full skip-reach.json retained: 73 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/skip-reach.json; SHA256 4801dcb088fee802547cea28489841720cde5e6e3980433ffe7e44cf0771dcfe.
Full base-skip-plan-final.json retained: 574 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/base-skip-plan-final.json; SHA256 2fa356d7ac77c747a114de1046a933c35db52f7cc5b8c58940a2a97553b403ca.
Full base-skip-results.json retained: 226 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/base-skip-results.json; SHA256 4b05db18419d9946c89451c2a36168d9b10e480cd00828ff109ceeba4f7de3a0.
Full c6-output.txt retained: 205 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/c6-output.txt; SHA256 7d41d7b0eb4113223d79a0407026f89a9799076f74cf0fa294786377b1d83ef5.
Full c6-command.json retained: 28 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/c6-command.json; SHA256 b5f737598c292518a78420115a138be5b020174f49b25cb3b5a3859c1f740709.
Full c6-prelaunch-classification.json retained: 22 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/c6-prelaunch-classification.json; SHA256 baea578579d1e59d0ed5a73cd0d76d6cec55cdcbd148ab7d769bc23c3755c277.
Full fast-results.tsv retained: 5 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/fast-results.tsv; SHA256 7291cb0f97c25712a8cb4eac4bfd0802fa0ce5eb93ed952b5bb930fc2302f4bb.
Full fast-format.log retained: 13 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/fast-format.log; SHA256 3592e7690598915d3be7cf8ebc3e69c0b9ced9ae93544a53fcab0ea1cde3e61f.
Full fast-policy.log retained: 112 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/fast-policy.log; SHA256 91e9fd127bc86747fae20e42ccabde8d43b68f2c92dddda7e4139f8b0593bd87.
Full fast-drift.log retained: 58 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/fast-drift.log; SHA256 662b1714dce65482c1b1c5585a6a4f56e8c8c95bff910f286ec1fe5cd34dd617.
Full fast-complexity.log retained: 15 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/fast-complexity.log; SHA256 891ca6adc619676eefcbf87a15fc0bb76b93c8d2acf71d27295fb6305e8ef16b.
Full fast-runtime.log retained: 19 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/fast-runtime.log; SHA256 1ef309909a1b4af45da874ea2cc8a9e1b7612fb6c1c9b625a2d7fc0271bac575.
Full complexity-results.json retained: 19 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/complexity-results.json; SHA256 70e3d81b1d386a90f1c5eaff0d1685d2c53d401f6809f0728023776ff521b593.
Full complexity-base.log retained: 296 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/complexity-base.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-merge.log retained: 296 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/complexity-merge.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-diff.log retained: 2 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/complexity-diff.log; SHA256 d2945be6ba0e0d14a70bb243658db1bf2bb71adfa6988aaf0a01d19fd6474974.
Full known-red-precheck.json retained: 6 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/known-red-precheck.json; SHA256 b93e102141eb566aa6cfbdb636830cf9d901c49e2a8958b31c646dcdd537bee0.
Full heavy-classify.txt retained: 2 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/heavy-classify.txt; SHA256 63e4b5b931f4148fd9fae82ac652db05ecaf72baeb0b019a88deabed6225ef75.
Full deploy-test-mode.txt retained: 1 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/deploy-test-mode.txt; SHA256 d390373c289bd56b396da563cbd849c64e8551b0c31d9d7740eec5ff403f4464.
Full ancestry-scope-receipt.json retained: 12 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ancestry-scope-receipt.json; SHA256 0bfffa13e64197508ba42b5c7cf36afdc9e4334af2860b977fb0335ef0adacf8.
Full ci-required-accounting-retained.json retained: 136 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ci-required-accounting-retained.json; SHA256 98f880a5ed651a6c70c254c86a77edd272b695575c54d4b4f93e8fb6cb1aaed8.
Full ci-required-closure.json retained: 14 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ci-required-closure.json; SHA256 b06ac775d6e9334536917a4f234a76f3024839197af28c6c82760650f6773a7f.
Full ci-required-credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ci-required-credential-windows-reach.json; SHA256 93b089e1aa2b2c10dbe3bfc81f6ae5e5cdd34e3caea2eb00509f09ce309b016a.
Full ci-required-windows-native-reach.json retained: 227 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ci-required-windows-native-reach.json; SHA256 067a7998d06ed9c73e86b4bc9a7b83e96d8f359ecad556bba0382f8cbde64251.
Full ci-required-retained-manifest.json retained: 140 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/ci-required-retained-manifest.json; SHA256 0745f7d4f0df4f76dd10040907ae355a8fb5c309f04a1e5b501dbb4a5bb551ac.
Full push-target-probe.json retained: 12 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/push-target-probe.json; SHA256 4ad9483a848680b2c119e95bb4ca4f872ada42eb556dec821ae0253de7ac91e4.
Full pr-main-draft.md retained: 5 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/pr-main-draft.md; SHA256 ac782bf45774b46d2148149da62839c2ddd2146bcc0faef7ee7124c33f192038.
Full split-strict-evidence.json retained: 16 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/split-strict-evidence.json; SHA256 8dc3b96c12ccbb3b2d0f65902560e7789121673560251d4b8fd2a73a70de4c61.
Full strict-baseline-accounting.json retained: 28 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/strict-baseline-accounting.json; SHA256 6b8935c19c3e918028b03e03d1a7b1049b045c07f024babed5241355b8f26c51.
Full strict-raw-observations.json retained: 1607 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/strict-raw-observations.json; SHA256 e48b2f2148184a0aee9e2031ba1a8dd00794d27f54f1b60f4cec1d8b457c547e.
Full collector-strict-reader-repair.json retained: 9 lines; /var/tmp/gc-gate-ga-7rpcj8uv-gn8r0h0a/collector-strict-reader-repair.json; SHA256 d735d0ea578df759ae86a77849a70cd3343db5d3fde3f4a66e40b42e2293b5cf.
Full Canonical execution receipt retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-7rpcj8uv.c3/evidence/execution.json; SHA256 60a313c615489b69ddce564a5d6063d286e4caafc0e18f7fac92a27872871407.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-7rpcj8uv.c3/evidence
