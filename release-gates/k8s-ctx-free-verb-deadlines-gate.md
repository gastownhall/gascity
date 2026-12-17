# Release gate: bound Kubernetes provider calls

**Verdict:** **PASS**

This gate authorizes PR publication. MPR owns merge after required CI and each triggered deferred job succeeds on the exact published head. No running gc installation,cluster mutation,issue or PR comment,upstream issue,workflow dispatch,rebase or merge was performed.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Reviewed source | PASS | Latest normal review ga-9lmmz6ph records PASS at the Git-resolved reviewed SHA below. The aging refresh received a fresh review; no carryover or branch-tip substitution. |
| 2 | Acceptance | PASS | Source and tests independently read against (a)–(g). Seven changed tests and77 controls have named PASS bound to their owning Kubernetes raw logs,including all66 Linux-selected Start cases. Required18-row public table checked against the reviewed source and retained verbatim; the publication step verifies the actual PR body before handoff. |
| 3 | Full suite and required CI | PASS | 594 fresh remote actions in the complete canonical chain; no cached test result or retry. Native floor and latency complete. Non-owned skips and required same-command BASE comparisons fully audited; all CI-required leaves accounted below. |
| 4 | Review findings | PASS | Latest review has no unresolved HIGH,major or blocker. Accepted boolean-timeout semantics and per-pass cost are disclosed in the required public text; caller and pass-budget follow-ups remain separate. |
| 5 | Clean publication | PASS | Canonical scratch is clean. Publication guards require exact reviewed source plus one gate-record commit,clean porcelain and preservation of all ten unrelated role drafts before push. |
| 6 | Merge state and build/vet | PASS | Clean hooks-off canonical merge at the pinned main. Full Bazel build/nogo completed0; remote executor and city reaper build precondition were primary-checked before launch. No self-rebase. |
| 7 | One feature theme | PASS | Three files in the Kubernetes runtime package: provider deadlines,their fake-clock tests and the BUILD srcs entry. Ancestry/cascade guard0. Runtime.Provider,configuration and unrelated callers are unchanged. |

## Identity

deploy_bead: ga-0uuata7s
build_bead: ga-0mi2bz
review_bead: ga-9lmmz6ph
reviewed_commit: bb37eacf5a43c3358a568396b85003cb4c481a59
gate_head: bb37eacf5a43c3358a568396b85003cb4c481a59
gate_base: a0bed95d03da007d331f3f7922113817cd5c200b
canonical_merge: b35d457d3527740ede4d96d482c9840542c27bb2
merge_state: clean (origin/main@a0bed95d03da007d331f3f7922113817cd5c200b); files: none
gate_base_kind: current-tip
merge_validation: clean canonical result built and tested here; MPR validates the actual merge result.
deploy_mode: remote; push_remote: fork
preflight: commit-to-associated-PR API completed200 with an empty array; no existing target PR.
recorded_utc: 2026-12-17T09:29:42.914439+00:00
manifest: docs/PROJECT_MANIFEST.md absent; supplied criteria,current TESTING.md,Makefile and CI workflow applied.

## Acceptance and scope

A 14 request methods/18 rows: TestRequestVerbsReturnWithinRequestBound.
B one shared deadline: TestStopHasOneDeadlineAcrossItsDeleteLoop, TestProcessAliveHasOneDeadlineAcrossItsProbeLoop.
C lookup bound/uncut attach: TestAttachBoundsOnlyItsLookup.
D copy120s shared/lookup nil: TestCopyToRunsUnderTheCopyBound.
E default15/120 and cancellation: TestBoundsDefaultToTheNamedConstants, TestVerbCtxCarriesTheBound.
F public method table/caller/cost/Refs criteria: PR body draft plus exact PR-DESCRIPTION; actual publication readback pending.
G existing package/Start-path controls: All66 Linux-selected Start cases and11 explicit runtime controls.

Production scope: one15s context over each of14 request methods; Stop/delete and ProcessAlive/probe loops share that context. Attach cancels its15s lookup context immediately,then runs the terminal stream with no deadline. CopyTo shares120s over lookup and tar. Two unexported fields inject test bounds; zero uses the documented constants. No new configuration,flag,environment variable,exported field,dependency,role,event,API or provider-interface change. The Provider type comment documents the bounds. Pod Security and informer contracts remain as the owning AGENTS describes.
Test scope: seven added tests use testing/synctest and fake k8sOps; no live cluster or real kubectl stream was exercised. Existing source-selected startup and interface/liveness/identity/transport/cleanup controls are independently bound to the package-labelled raw logs,so another package sharing a Linux test name cannot verify them. Reviewer red/mutation results are input evidence only; no fresh deploy mutation run claimed.
PR content: literal Refs #7170 and no closing keyword; exact reviewer-supplied PR-DESCRIPTION appended as Maintainer notes. All16 method rows and both unchanged cleanup rows checked against the source. Direct caller functions and one serial reapStaleSessionBeads loop independently read; upward wrapper reach and other callers remain explicitly conditional. Both unchanged cleanup paths discard cleanup errors,which is explained outside the verbatim table. Actual PR body/head readback remains a publication postcondition,never inferred from this draft.
Known limits: IsRunning,IsAttached and ProcessAlive still fold a deadline into false. Destructive callers using a bare false are not thereby behind a three-outcome observation. K8s has none of the fresh-read capability methods; FreshReadable and confirmStopped remain fail-closed as inspected. GetMeta identity keys keep their existing tighter10s error-bearing path; this diff adds no test for a deadline there. The informer/cache-specific deadline route is not separately pinned by a new test. No accepted finding was silently widened into a new implementation.
Per-pass cost: verified creating-session sweep is serial; an unresponsive server costs eligible rows times15s. Other serial paths remain conditional on their call pattern: N x calls-per-session x15s;50 sessions with one call take up to12m30s. Existing destructive-caller and pass-budget follow-ups read OPEN live. No upstream issue or comment was filed. No post-merge criterion is declared for this bead.
Complexity: base/merge/diff results retained and scored by zero-growth clauses(i)/(ii),not a bare red baseline check. No baseline or exemption edited.

## Build and fast lane

INFO: Found 1531 targets...
INFO: Elapsed time: 164.440s, Critical Path: 132.15s
INFO: 29029 processes: 26097 remote cache hit, 2850 internal, 82 remote.
INFO: Build completed successfully, 29029 total actions
C6_prelaunch: executor classification no-wait/executor-rc,rc installed before launch; city gc config show resolves GC_REAPER_SESSION_PURGE_AGE=876000h before C6 and before C3. Reaper-pause/fix receipts are build preconditions,not a running-binary rollout proof.
format_lane: pinned run-pinned-lint.sh -- make fmt-check PASS.
policy_lane: make lint remote-exec/no local fallback; release-dist,routed-test,split-topology,residency and active-hooks guards PASS.
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code PASS.
complexity_lane: base/merge/diff zero-growth via pinned gate-base.sh run PASS.
Each lane uses its own fresh view,load gate and wrapper. Wrapper PASS-THROUGH and inherited GC variables are recorded honestly; no separate environment scrubbing is claimed. Rootless Podman ping/rootless status and ICU74 readiness checked before suite. Build cache hits are build evidence,never fresh runtime credit.
known_red_precheck: known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)

## Runtime evidence

criterion3_start_utc: 2026-12-17T08:52:25.427885+00:00
evidence_pack_commit_before_command: f611e07bcea7030d8af4170cbc8f5ad330d16d62
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_cmd: official gate-criterion3.sh complete canonical chain; exact argv/cwd and phase commands retained.
test_counts: PASS=167570 FAIL=0 SKIP=630 (top-level per job,not unique cases).
diff_tests_executed: all7 owned tests and77 source-derived regression controls have real named PASS,also independently read over their exact owning-package raw logs.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0uuata7s.c3/evidence/remote/logs
platform_lane_log: n/a (no Windows-tagged owned test).
ci_lane_run: n/a (no CI configuration change).
waiver_ref: none
failure_attribution: none
heavy_mode: none
farm_test_seconds: 13134.383
per_lane_test_counts: {"canonical-main-and-floor": {"counts": {"FAIL": 0, "PASS": 167570, "SKIP": 630}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-0uuata7s.c3/evidence/remote/logs", "named_owned_tests": []}, "floor": {"counts": {"FAIL": 0, "PASS": 24, "SKIP": 16}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-0uuata7s.c3/evidence/remote/floor-logs", "named_owned_tests": []}}
storage_split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 76.104, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=56.68 load5=63.56 load15=34.81 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=10s load1=47.97 load5=61.47 load15=34.44 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=8 max_load1=47.97 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 36.62 58.01 33.87 42/946 41372"], "window": {"max_load1": "47.97", "over_threshold": 0, "readings": 8, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
skip_justification: {"base_comparison_jobs_complete": 4, "base_comparison_jobs_owed": 4, "base_skip_observations_compared": 308, "comparisons": [{"compare_log": "/var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/base-skip-job-0-compare.txt", "job": 0, "judged": 73, "pre_existing": 73}, {"compare_log": "/var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/base-skip-job-1-compare.txt", "job": 1, "judged": 4, "pre_existing": 4}, {"compare_log": "/var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/base-skip-job-2-compare.txt", "job": 2, "judged": 195, "pre_existing": 195}, {"compare_log": "/var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/base-skip-job-3-compare.txt", "job": 3, "judged": 36, "pre_existing": 36}], "floor_nested_skip_records": 74, "floor_unchanged_sites": 47, "main_remote_skip_records": 614, "owned_tests": "All7 owned tests and77 compatibility guards have real named PASS; no owned skip attributed.", "pass": true, "reason": "Each non-owned printed skip site is unchanged. The ownership tool identifies shared helpers in internal/runtime/k8s; own test-binary import closures were computed for unit/integration/acceptance. Each skipped test in reach was rerun at the pinned base with its same phase command/tags and its skip reason compared by the official tool. No other shared/helper package exists in the actual explain output. Native floor skips were likewise inventoried and compared wherever owed.", "remote_unchanged_sites": 319, "shared_reach": {"acceptance": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-tags=acceptance_a", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s\") (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s [github.com/gastownhall/gascity/internal/runtime/k8s.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s_test\") (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s_test [github.com/gastownhall/gascity/internal/runtime/k8s.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc", "internal/runtime/k8s"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the shared-hunk internal/runtime/k8s package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["internal/runtime/k8s/provider_deadline_test.go: 1 SHARED-HUNKS"], "stderr": ""}, "integration": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-tags=integration", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s\") (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s [github.com/gastownhall/gascity/internal/runtime/k8s.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s_test\") (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s_test [github.com/gastownhall/gascity/internal/runtime/k8s.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc", "internal/runtime/k8s"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the shared-hunk internal/runtime/k8s package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["internal/runtime/k8s/provider_deadline_test.go: 1 SHARED-HUNKS"], "stderr": ""}, "unit": {"command": ["go", "list", "-mod=readonly", "-test", "-deps", "-f", "{{.ImportPath}}\t{{range .Deps}}{{if or (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s\") (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s [github.com/gastownhall/gascity/internal/runtime/k8s.test]\") (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s_test\") (eq . \"github.com/gastownhall/gascity/internal/runtime/k8s_test [github.com/gastownhall/gascity/internal/runtime/k8s.test]\")}}{{.}} {{end}}{{end}}", "./..."], "packages": ["cmd/gc", "internal/runtime/k8s"], "rc": 0, "scope": "Full own test-binary transitive .Deps, projected conservatively to the shared-hunk internal/runtime/k8s package and their test variants. Raw projection retained under 1 MiB.", "shared_hunks": ["internal/runtime/k8s/provider_deadline_test.go: 1 SHARED-HUNKS"], "stderr": ""}}}
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 7.09
run_max_load: 12.75
run_mean_load: 11.3
run_readings: 7
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 48.263084411621094, "waited_seconds": 0.001}
skip_inventory: Full field retained in canonical execution.json and compact receipt below.
owned_topup: []
floor_topup: Full field retained in canonical execution.json and compact receipt below.
delta_gate: {"applied": false, "base": "a0bed95d03da007d331f3f7922113817cd5c200b", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "bb37eacf5a43c3358a568396b85003cb4c481a59", "merge": "b35d457d3527740ede4d96d482c9840542c27bb2", "mode": "shadow", "phases": {}, "plan_sha256": "09b634c37b01785393eb6e1fdebafa8ca4f024375b6b9d235b00ef7729746964", "prior": null, "reason": "not-gate-pr", "tests": {}}

## Required CI job accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.oiowv2wj a0bed95d03da007d331f3f7922113817cd5c200b bb37eacf5a43c3358a568396b85003cb4c481a59 fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs; aggregators have no independent status.

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.oiowv2wj a0bed95d03da007d331f3f7922113817cd5c200b bb37eacf5a43c3358a568396b85003cb4c481a59 fork; exit0; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ci-required-closure-output.txt |
| runner-policy | LOCAL-PASS | python3 .github/workflows/scripts/runner_policy.py [cwd=.]; all exit0; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ci-required-runner-policy-result.json |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./... [cwd=.]; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/... [cwd=tools/nogo]; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; all exit0; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ci-required-windows-lane-result.json |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; reach none; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ci-required-windows-native-reach.json |

windows_reach: credential-provider-windows=none; windows-lane-test=none
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

## Retained proof

Full gate-context-snapshot.json retained: 67 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gate-context-snapshot.json; SHA256 e632d5926498f92352217994f94715ae7928df29e58bb91a3ad4f00b1f6889ee.
Full bead-intake.json retained: 37 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/bead-intake.json; SHA256 103ef006518cbc33e22b599f53162dd51b35ab9d9f5b85a33338d1545fb87f4f.
Full ga-0mi2bz.json retained: 73 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ga-0mi2bz.json; SHA256 1388b40666da16cb7c320b15e7ac39665db44afef5417078448ee037952ae6da.
Full ga-9lmmz6ph.json retained: 89 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ga-9lmmz6ph.json; SHA256 ae194d82d326bd9080f926c6099d7c6b6cbfb41cc98beae53273368f31d0fa65.
Full canonical-scope-proof.json retained: 32 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/canonical-scope-proof.json; SHA256 a2b4075cbbe68cd4cb7ddc803b95032bb59ec20de2193da605df14e88bab5529.
Full production-diff.txt retained: 266 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/production-diff.txt; SHA256 a27b366448b656d75d138f5bf18b23c16b6312ed576eed1ce831d2cf04e3c8fe.
Full test-diff.txt retained: 619 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/test-diff.txt; SHA256 f2885e19310cb2c0d5b407dd1b43a33d938e535058094f154c2cd8a50807d3ee.
Full protocol-reading.jsonl retained: 4 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/protocol-reading.jsonl; SHA256 90c04f5e7ee32a7e12fddf66f008cda04631e5866db1698d0d871b9e33b3bc6f.
Full pr-protocol-reading.json retained: 27 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/pr-protocol-reading.json; SHA256 0c43b6bb200e3354b4bd5a6b76982499903f3faa65253b816e2ee541f887fdd4.
Full manifest-resolution.json retained: 11 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/manifest-resolution.json; SHA256 b3ef6b0b23545d4ede46c4894f0bcd58047e4b13c3f6d86fcb9456c041d64bb3.
Full preflight-associated-prs.json retained: 10 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/preflight-associated-prs.json; SHA256 7501736327bb3af6afdce351c6319b953092ee28ffc7ab5ee122ede124e8fe5b.
Full build-precondition-input-correction.json retained: 6 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/build-precondition-input-correction.json; SHA256 e03b57ff2ec0ffca08f9c79e324c769048daf87f871260cd29cea0af8be49bf4.
Full acceptance-inspection.json retained: 33 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/acceptance-inspection.json; SHA256 a686e021ad1d2f1bf8b807aa7a29da0babe396100b0f4f4e3f43cc63d5ee53f7.
Full owned.txt retained: 7 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/owned.txt; SHA256 d59a755ff1ad5152490eabf93c4e97f77914868ebe340c3ada8f892d71402684.
Full owned-explain.txt retained: 33 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/owned-explain.txt; SHA256 b0fdadcbd5ff876ba72d00c4005edc8786c53945a3c38c749ae37bd9829b55e3.
Full guard-tests.txt retained: 77 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/guard-tests.txt; SHA256 b2fb78f0f3ad0f20294f553202e8f7367abc3a0247a8f010c5bb596b250910ec.
Full guard-source-derivation.json retained: 423 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/guard-source-derivation.json; SHA256 e73a71c645f7e8d7bb49176a852d39819ff0c7de1810b256aa8b44fe709f9e1b.
Full k8s-case-binding.json retained: 20 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/k8s-case-binding.json; SHA256 7cf39ad7786388d9a0e5a1737021200906ad4b7803b61fc528734472c87f0f68.
Full k8s-bound-owned.txt retained: 12 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/k8s-bound-owned.txt; SHA256 bdfb4a2f3f77cfc243d81f68529d590cc68e3f41d36abb3a1824b8b940cba7e4.
Full k8s-bound-owned-receipt.json retained: 16 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/k8s-bound-owned-receipt.json; SHA256 0616b03df40664f6e5678705e66612f33aafa835eda9761da2895586f35a37e5.
Full k8s-bound-guards.txt retained: 82 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/k8s-bound-guards.txt; SHA256 b21004fade0b7800a1f5553995e9688d037c92867fe2d934fac258d4bd9ef127.
Full k8s-bound-guards-receipt.json retained: 16 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/k8s-bound-guards-receipt.json; SHA256 8491301b3692d16ad00d6ffea4c07ac5ed8e0389161cd3225444fbd15d38436c.
Full k8s-fresh-capability-proof.json retained: 34 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/k8s-fresh-capability-proof.json; SHA256 7b08c0424e0e2ee2a1cc91f3953bf3c5820cf09ad08e944717613aaab777ed27.
Full pr-table-verification.json retained: 96 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/pr-table-verification.json; SHA256 770d9a54344b44551e9c298203e735f48e4fe2536cbd41eee463402aa0934ac4.
Full pr-sites-source.txt retained: 336 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/pr-sites-source.txt; SHA256 f838b5548a109f18cf8aa6e23a036485d2fc74363a516e74546df83c1e77294e.
Full pr-caller-source.txt retained: 388 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/pr-caller-source.txt; SHA256 69b3e61cc1d4efacc76fd2700ac4377b09370a8a58e4a7f5248b8b0ea89fca7f.
Full pr-backstop-source.txt retained: 47 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/pr-backstop-source.txt; SHA256 ba986dad7b57290f69e8371503f78056523dfa5523eaca794e95840f8d1871c9.
Full pr-caller-source-index.json retained: 62 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/pr-caller-source-index.json; SHA256 755f65f938d6ed098a7ce255c89f5a72d3c008a78a8d9ce71fb7ead0a75b5cf6.
Full scope-followups-live.json retained: 122 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/scope-followups-live.json; SHA256 7ab8299a361cb94379af9d81b1adf260e4ab31542f267937b208a6c6b8ccae5d.
Full pr-description-extra.md retained: 40 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/pr-description-extra.md; SHA256 3391dbc2f8db0da69506c2f84e8b3be43db16f3290dae297626c9cc50785f94a.
Full pr-main-draft.md retained: 15 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/pr-main-draft.md; SHA256 dc6770e87a5d688abfa97f760e076a2101d1b99d75469c2c56bb2ed4b538d5c4.
Full test-evidence-canonical.txt retained: 13 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/test-evidence-canonical.txt; SHA256 eacd38048149e164d177b544d87220837c04432314357e05d08585edec37f740.
Full test-evidence-canonical-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/test-evidence-canonical-receipt.json; SHA256 6c119dabf0b21765ed6d89be4d9ef16b84bcc1d3f4f90750c90ca1205d37fc40.
Full test-evidence-guards.txt retained: 83 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/test-evidence-guards.txt; SHA256 b982a3dc1192ffdd045dc9e30b2a55499ad4155d0276d7341f806d08dbf46dde.
Full test-evidence-guards-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/test-evidence-guards-receipt.json; SHA256 6b97645d0ae9420bfba52e4a11b6144d5b23494db1f55c75485e9cd481167e92.
Full lane-case-counts.json retained: 20 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/lane-case-counts.json; SHA256 f397709da603dc50bc05d5d4c11e703f04ba57fa6d5dbf12fdad59f26c82ce66.
Full canonical-command-ledger.json retained: 27 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/canonical-command-ledger.json; SHA256 4255a4b39ce52445f34baac04eedd52f96250bd198c0b227b19861cf49dedbf5.
Full execution-compact.json retained: 1 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/execution-compact.json; SHA256 d99d849c79950783070ab0426318408e061730cd6f361d496f8bc067582f5878.
Full skip-audit-summary.json retained: 108 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/skip-audit-summary.json; SHA256 7ecc222adb2ad9cdfb66c1c629f2cb48f3f53a113e648add5a02375cac5f75ac.
Full skip-sites-merged.txt retained: 319 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/skip-sites-merged.txt; SHA256 09dacd3e5af35e089a55deb3fee47d4afa60db21104411b3696d29688e866e85.
Full floor-skip-sites-merged.txt retained: 47 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full skip-reach.json retained: 70 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/skip-reach.json; SHA256 6b6cf6a9a6306a8e7948c795fe90f48d071969b28bde5939edc997d7cf4aeb3b.
Full base-skip-plan-final.json retained: 320 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/base-skip-plan-final.json; SHA256 a75e359163a7a8f8099afdf50fa580fdd5439100507b3b2c75f9e024df0d4f2c.
Full base-skip-results.json retained: 114 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/base-skip-results.json; SHA256 c60a52f6c2a8793fce229115240cbe3a846f26c87c99748731123c03506accec.
Full c6-command.json retained: 28 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/c6-command.json; SHA256 784c25b58e9657688913a9ce446c6d56b69e86111b1f422964630e75b9281de5.
Full c6-output.txt retained: 151 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/c6-output.txt; SHA256 fd1178723ca8ba36710735d4d014e6432cc9af4b43584a0cdcd04f6f8ffda115.
Full c6-prelaunch-classification.json retained: 22 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/c6-prelaunch-classification.json; SHA256 745bca026a14a8789f9b6fd97f64c27b0db93e037fb022a24d627811a01e0e44.
Full fast-results.tsv retained: 5 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/fast-results.tsv; SHA256 23b7b19c26b6d7a867e6b4bc1d4be1fa7928e379aa08305c7c10492d2e259acc.
Full fast-format.log retained: 13 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/fast-format.log; SHA256 9f2d84a4e92c0f6bc216846df21b0b5b02265a541a8ce756f747a87143ff9728.
Full fast-policy.log retained: 116 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/fast-policy.log; SHA256 0211a95d883205a3b5cdcdb9d75fbe228aebef676ad6448887ddeb2e702e7c4c.
Full fast-drift.log retained: 58 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/fast-drift.log; SHA256 a37fb42fd47a53ff22ec0f62f6c0d18266f6f352388d10a48a49054e03e77458.
Full fast-complexity.log retained: 15 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/fast-complexity.log; SHA256 082b148d5d9840a5575e4150c78a2d9aedd87332369c7ad5f490e580fcfd6e0d.
Full fast-runtime.log retained: 21 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/fast-runtime.log; SHA256 fd82ff49f0f2e88151124db31f9099b58cdecf4f1f8fbe52e615074b7561b985.
Full complexity-results.json retained: 19 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/complexity-results.json; SHA256 66d9170489a9756acb61f9c507a66f9fdfa81b8217902257ed8cf74c32fcfbfd.
Full complexity-base.log retained: 296 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/complexity-base.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-merge.log retained: 296 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/complexity-merge.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-diff.log retained: 2 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/complexity-diff.log; SHA256 dc6834eb93a63dc1c7e4c5f0aa72fd8984ab23b4400bb96d56a86598161c2afc.
Full known-red-precheck.json retained: 21 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/known-red-precheck.json; SHA256 7df8889c97e29f4ff01103d0460f143f3f21caa7ffafe7edb49b1938c2022927.
Full heavy-classify.txt retained: 2 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/heavy-classify.txt; SHA256 63e4b5b931f4148fd9fae82ac652db05ecaf72baeb0b019a88deabed6225ef75.
Full deploy-test-mode.txt retained: 1 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/deploy-test-mode.txt; SHA256 d390373c289bd56b396da563cbd849c64e8551b0c31d9d7740eec5ff403f4464.
Full ancestry-scope-receipt.json retained: 12 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ancestry-scope-receipt.json; SHA256 b0ea8f84e80501ec57d6ded308fd428c07858cba2050f71f9ddfe71cc92d536e.
Full ci-required-accounting-retained.json retained: 127 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ci-required-accounting-retained.json; SHA256 37fb1b110c6466a0573a2c736f32d36d8937d1ecdf87bba0e8667ceaffda6955.
Full ci-required-closure.json retained: 14 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ci-required-closure.json; SHA256 ccd6b7df3b993d69f01159c434bce7012c5bda78785ff6f4285b898df73743e0.
Full ci-required-credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ci-required-credential-windows-reach.json; SHA256 df8077bbc61bd708509dd4818bb48d5648d0bd180b0c6fa4814bf99a6d4840ab.
Full ci-required-windows-native-reach.json retained: 178 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ci-required-windows-native-reach.json; SHA256 68422baad36be40739fd686a16ec37c8ac0cd6614d48ca27b7e2b388ac160fb6.
Full ci-required-retained-manifest.json retained: 140 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/ci-required-retained-manifest.json; SHA256 88d9e9e51deffeadc74dd2af1c10672a698c35c7fc5536e29a6f1374e4d6ba09.
Full push-target-probe.json retained: 15 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/push-target-probe.json; SHA256 ed94a697a65f6f89e0019468ab243310dd97b349c33058e27554259a06798d09.
Full gc-build-reaper-precondition-before-base-skips.json retained: 18 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gc-build-reaper-precondition-before-base-skips.json; SHA256 552bc365ed6c93c7e893808b235dc3580cb65bb1c0293394f444cde05f57ec46.
Full gc-build-reaper-precondition-before-ci-runner-policy.json retained: 17 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gc-build-reaper-precondition-before-ci-runner-policy.json; SHA256 9ce27ab080bd5770bf2d36fd9e726abb4b5a4eff5afe8f428f1c085951d6bab3.
Full gc-build-reaper-precondition-before-ci-windows-lane.json retained: 17 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gc-build-reaper-precondition-before-ci-windows-lane.json; SHA256 b899ad272a6fbf3a68fa0fe225da45fb9c08b51402c41a466f62cd92704ca1ec.
Full gc-build-reaper-precondition-before-complexity-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gc-build-reaper-precondition-before-complexity-lane.json; SHA256 ce390b3c727e78e44afdd82d51e398a1176732bc98eb8a5f15bb03b4fbddfcd9.
Full gc-build-reaper-precondition-before-criterion-six.json retained: 18 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gc-build-reaper-precondition-before-criterion-six.json; SHA256 caec17acd3a0a3db26866b20a645e9279a84bc0051d0f07fd70b5a9dc43cb78f.
Full gc-build-reaper-precondition-before-criterion-three.json retained: 18 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gc-build-reaper-precondition-before-criterion-three.json; SHA256 42322068f04f20d8ffd465fa00042fd0472601a9af804da2fe68a058e0fcb98c.
Full gc-build-reaper-precondition-before-drift-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gc-build-reaper-precondition-before-drift-lane.json; SHA256 0963fe64856e34793a7c33e816c89a5ddf9000b4dfdfd8697666bbebbed17036.
Full gc-build-reaper-precondition-before-format-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gc-build-reaper-precondition-before-format-lane.json; SHA256 85c6f15187f978da3dbbe45909c567b923638d12bb2e07f49ecb7ef9c9d70c47.
Full gc-build-reaper-precondition-before-policy-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gc-build-reaper-precondition-before-policy-lane.json; SHA256 db6dc8a3e297b1a290ad7c32222627b13a3298d6ee6e388182c092b2314778e2.
Full gc-build-reaper-precondition-before-publish.json retained: 18 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gc-build-reaper-precondition-before-publish.json; SHA256 0f455c349484a3dc386cae5264a77ead018f3bbb70a1a77fd4a0bc9be984c50b.
Full gc-build-reaper-precondition-before-runtime-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-0uuata7s-xq98e_dz/gc-build-reaper-precondition-before-runtime-lane.json; SHA256 67c52827dcd19e7c32ec215fa6bda8477770f0d02e0d73b6a25a926492f5d819.
Full Canonical execution receipt retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-0uuata7s.c3/evidence/execution.json; SHA256 a28f4adbd108ae8fab8d772232646ac0235af121ea05fca2c8593b42a2802e97.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0uuata7s.c3/evidence
