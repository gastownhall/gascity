# Worktree stale-marker recovery guidance

**Verdict:** **PASS**

Bead: ga-a50dq04r; build: ga-owvytd; review: ga-7gu2dt9r (PASS, no unresolved HIGH findings).
Evaluated: 2026-12-01T01:29:16.113259+00:00; deploy_mode: remote; base_branch: main; push_remote: fork.
reviewed_commit: 5b4137c27fdec4e2b52c0a7e9fa111208fef3f70
gate_base_sha: a7ad157ff8e9cf889f2eef3d9519ea669888ecd1
gate_merge_head: 2b0c209fc9240758d754e001fca8fd4d18908788; gate_tree: 901dbcf11dd8369361e995666677f5ae74523cb7
merge_state: clean (origin/main@a7ad157ff8e9cf889f2eef3d9519ea669888ecd1)
gate_base_kind: current-tip
merge_validation: the merge authority verifies the current merge result and required CI before landing; this gate authorizes PR-open only.
Evaluation order: preflight, 6, 1, 2, 3 (fast lanes first), 4, 5, 7. No rebase.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Review ga-7gu2dt9r passes this exact commit. Reviewer-added test helper independently returned reviewer-tests with the expected file. |
| 2 | Acceptance criteria | PASS | Full nonblocking header and reason-specific recovery text; bounded dirty-path listing; best-effort failure logging; writer identity; atomic symlink-safe replacement. All 12 owned tests PASS. |
| 3 | Tests and required-CI accounting | PASS | Valid full-suite execution record, zero failures, owned names below, base comparisons for shared-fixture skips, and all six required CI leaf jobs accounted below. |
| 4 | No unresolved high-severity findings | PASS | Final review has no unresolved HIGH findings; optional chmod hardening and cleanup wording observations are nonblocking. |
| 5 | Clean final branch | PASS | Source worktree was clean before adding this record; this record is the sole publication commit and final status is checked before push. |
| 6 | Merge state and build/vet | PASS | Clean materialized merge at the pinned base. Isolated remote bazel build --config=remote-exec --noremote_local_fallback --keep_going //... passed, including nogo lint/vet. |
| 7 | Single feature theme | PASS | Exactly cmd/gc/session_worktree_prune.go and its tests: recovery guidance for stale-worktree markers. Nine source commits cite the verified build lineage; no stack or internal-doc contamination. |

reviewer_tests_verified: 08763e6e3497964627289783974cc97b6918a6a8 -> 5b4137c27fdec4e2b52c0a7e9fa111208fef3f70 files=cmd/gc/session_worktree_prune_test.go
Ancestry scope: assert_deploy_ancestry_scope_stack_aware accepted this deploy plus verified build ga-owvytd; no stack.
Acceptance detail: headers branch/worktree/reason/blocking/at/written-by are machine-readable; blocking=no; WHAT HAPPENED / WHAT TO DO / NEVER cover uncommitted, unpushed and unknown reasons. Dirty paths are capped at 50, status columns retained with a legend, unpushed inspection needs no configured upstream, and guidance avoids destructive wholesale cleanup. Status-read errors are logged while marker writing continues. The former stash gate has no producer in the pinned base, so its historical guidance clause is moot. Tests pin safe replacement of an existing symlink and marker removal advice.

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_GATE_DELTA=shadow GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 GC_GATE_LOAD_DEFER_MAX=3 ISOLATED_TEST_BEAD=ga-a50dq04r DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.Hhp1km --base a7ad157ff8e9cf889f2eef3d9519ea669888ecd1 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-a50dq04r-GXtDmdh8/bead.json --owned /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-a50dq04r-GXtDmdh8/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-a50dq04r.c3/evidence
Suite phases: make -k check (unit //...); Bazel acceptance; integration-packages; full integration minus latency; separate latency lane. Each remote phase forces --nocache_test_results --noremote_local_fallback --config=ci and verbose retained logs.
test_cmd_scope: full-suite
test_counts: PASS=160394 FAIL=0 SKIP=618
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-a50dq04r.c3/evidence/remote/logs
waiver_ref: none
heavy_mode: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)
failure_attribution: none (zero failed result lines)
skip_justification: all owned tests PASS. The affected package's 261 farm skip events match the pinned base; its native skip events also match the same command at the pinned base. Other skips are unchanged platform, fixture/capability, explicit opt-in, helper-process or environment guards outside the changed package; computed plain/acceptance/integration import closures exclude cmd/gc. The native floor completed all 16 steps and exercised environment-absence cases; remaining non-owned skips are inventoried with their exact reasons. Shared hunks are the fake probe/status fields, imports, assertion helper and guidance-section helper; the skip sites are unchanged and both base comparisons resolve their reach.
load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 9.7; run_max_load: 17.08; run_mean_load: 15.36; run_readings: 8 (native floor).
test_exec_mode: remote-exec; test_exec_bep: 555/555 remote verdicts, zero cached, zero retries, all phase windows valid.
farm_test_seconds: 15360.993
admission: remote, 25 GiB floor, cap 2; admission wait 0.001 seconds; remote slot released before native floor.
rbe_state: rc marker present; kill switch absent; certificate and worker-image checks passed (full values in execution record).
fallback_reason: none
skip_inventory: retained separately with exact reasons; execution summary below.
owned_topup: none; floor_topup: complete, 16/16 steps; latency_leg: complete, measured, both names PASS after a clear probe.
delta_gate: shadow; decision=full; reason=not-gate-pr; applied=false.

```text
diff_tests_executed:
  TestWorktreeStaleGuidance PASS (integration-packages-830685c60d0c2dd88567.log, unit-64014bc0bb3833bc198c.log)
  TestWorktreeStaleGuidance_CapsDirtyPathList PASS (integration-packages-12697e2ea0d32c278115.log, unit-637c74c578a2b17fc654.log)
  TestWorktreeStaleGuidance_EveryBranchEndsWithMarkerRemoval PASS (integration-packages-b72a67a2f9444af705e3.log, unit-493754ea2d5b4d8858c8.log)
  TestWorktreeStaleGuidance_KeepsStatusColumnWithLegend PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-27b23e708b477fce4dad.log)
  TestWorktreeStaleGuidance_UncommittedAdviceCannotDestroyWork PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestWorktreeStaleGuidance_UnpushedHasNoOriginFallback PASS (integration-packages-e5330b8c981927473156.log, unit-3d6d3036a2f5902472b5.log)
  TestWriteWorktreeStaleMarker_HeaderIsMachineReadable PASS (integration-packages-821a75e4a503601af052.log, unit-fd986cf5bab8709b8d45.log)
  TestWriteWorktreeStaleMarker_ReplacesPlantedSymlink PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-1ab526405ace21879f85.log)
  TestWriteWorktreeStaleMarker_StatusErrorIsLoggedAndMarkerStillWritten PASS (integration-packages-9326181a736eb30b71ca.log, unit-423c6a0da1986b90e9a7.log)
  TestWriteWorktreeStaleMarker_UncommittedWorkListsDirtyPaths PASS (integration-packages-bc482d2ae768251ad47f.log, unit-2bde55fab377f50b4739.log)
  TestWriteWorktreeStaleMarker_UnpushedCommitsGuidanceIsReasonSpecific PASS (integration-packages-18745ddf7d62465654f5.log, unit-4d20b3d28497f844aa39.log)
  TestWriteWorktreeStaleMarker_UnpushedGuidanceMentionsRecoveryCommand PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-2ef13e1b6898c5544764.log)
```

policy_lane: make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix' plus make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-gomod-replace check-core-boundary; rc=0.
format_lane: make fmt-check with golangci-lint 2.14.0 pinned/resolved, mismatch=false; rc=0.
drift_lane: make bazel-sync followed by git diff --exit-code; rc=0. All lanes use fresh views and the recorded base:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Hhp1km head=2b0c209fc924 tree=901dbcf11dd8 dir=/var/tmp/gc-fresh-tree.eP8Wrx modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Hhp1km,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=a7ad157ff8e9cf889f2eef3d9519ea669888ecd1 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.eP8Wrx
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Hhp1km head=2b0c209fc924 tree=901dbcf11dd8 dir=/var/tmp/gc-fresh-tree.Lb28My modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Hhp1km,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=a7ad157ff8e9cf889f2eef3d9519ea669888ecd1 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Lb28My
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Hhp1km head=2b0c209fc924 tree=901dbcf11dd8 dir=/var/tmp/gc-fresh-tree.67AH5m modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Hhp1km,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=a7ad157ff8e9cf889f2eef3d9519ea669888ecd1 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.67AH5m
```

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.Hhp1km a7ad157ff8e9cf889f2eef3d9519ea669888ecd1 5b4137c27fdec4e2b52c0a7e9fa111208fef3f70 fork; ci.yml blob=75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1; 6 LEAF jobs need a status.
ci_required_accounting:
| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=runner-policy.out python3 .github/workflows/scripts/runner_policy.py; rc=0; /var/tmp/gc-heavy-gate/runs/ga-a50dq04r.ci-required/runner-policy.log and runner-policy.out. Outputs resolve Linux jobs to Blacksmith Ubuntu and native Windows to blacksmith-4vcpu-windows-2025. |
| changes | LOCAL-PASS | Closure tool rc=0; all three filters no match; /var/tmp/gc-heavy-gate/runs/ga-a50dq04r.ci-required/closure.txt. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: NON-LINUX, NOT-TRIGGERED; credential_provider filter false. |
| pack-gate | NOT-TRIGGERED | Tool row: linux, NOT-TRIGGERED; packs filter false. |
| windows-lane | LOCAL-PASS | Exact job commands: Windows allowlist build and test compile, tools/nogo analyzers build and test compile, Darwin whole-tree build and test compile; script /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-a50dq04r-GXtDmdh8/ci-windows-lane.sh; rc=0; /var/tmp/gc-heavy-gate/runs/ga-a50dq04r.ci-required/windows-lane-output.txt and windows-lane/units/gate.w1.stderr.log. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows runner; its own Windows test-package import closure excludes the changed package. |
windows_reach: none (credential-provider helper and separately computed native Windows test-list closure; both exit 0).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Hhp1km head=2b0c209fc924 tree=901dbcf11dd8 dir=/var/tmp/gc-fresh-tree.otSefV modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.Hhp1km,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=0 run_start_load=13.99 run_max_load=15.68 run_mean_load=15.04 run_readings=3 wait_first_load=16.15 wait_max_load=16.15 wait_mean_load=15.08 wait_readings=3 read_errors=0
```

Execution record (compact; full inventories and logs retained):
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-a50dq04r.c3/evidence/remote","gate_base":"a7ad157ff8e9cf889f2eef3d9519ea669888ecd1","gate_head":"5b4137c27fdec4e2b52c0a7e9fa111208fef3f70","admission":{"class":"remote","floor_gib":25.0,"free_gib":88.65769958496094,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"a7ad157ff8e9cf889f2eef3d9519ea669888ecd1","head":"5b4137c27fdec4e2b52c0a7e9fa111208fef3f70","merge":"2b0c209fc9240758d754e001fca8fd4d18908788","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"a343a689e03ed7a18a8213d2d554120c836b1126700c6c416c8f339956dcce14"},"test_exec_bep":{"unit":{"results":427,"remote_executed":427,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":15,"remote_executed":15,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":15360.993,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":131.184,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=87.17 load5=118.88 load15=80.29 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=40s load1=46.55 load5=104.43 load15=77.05 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=11 max_load1=46.55 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 33.46 94.86 74.86 17/965 57462"],"window":{"readings":11,"max_load1":"46.55","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-a50dq04r.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":9.7,"run_max_load":17.08,"run_mean_load":15.36,"run_readings":8,"wait_first_load":9.7,"wait_max_load":9.7,"wait_mean_load":9.7,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216208}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":160394,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestWorktreeStaleGuidance PASS (integration-packages-830685c60d0c2dd88567.log, unit-64014bc0bb3833bc198c.log)\n  TestWorktreeStaleGuidance_CapsDirtyPathList PASS (integration-packages-12697e2ea0d32c278115.log, unit-637c74c578a2b17fc654.log)\n  TestWorktreeStaleGuidance_EveryBranchEndsWithMarkerRemoval PASS (integration-packages-b72a67a2f9444af705e3.log, unit-493754ea2d5b4d8858c8.log)\n  TestWorktreeStaleGuidance_KeepsStatusColumnWithLegend PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-27b23e708b477fce4dad.log)\n  TestWorktreeStaleGuidance_UncommittedAdviceCannotDestroyWork PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-0e1499ad8e8a0a6b9d81.log)\n  TestWorktreeStaleGuidance_UnpushedHasNoOriginFallback PASS (integration-packages-e5330b8c981927473156.log, unit-3d6d3036a2f5902472b5.log)\n  TestWriteWorktreeStaleMarker_HeaderIsMachineReadable PASS (integration-packages-821a75e4a503601af052.log, unit-fd986cf5bab8709b8d45.log)\n  TestWriteWorktreeStaleMarker_ReplacesPlantedSymlink PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-1ab526405ace21879f85.log)\n  TestWriteWorktreeStaleMarker_StatusErrorIsLoggedAndMarkerStillWritten PASS (integration-packages-9326181a736eb30b71ca.log, unit-423c6a0da1986b90e9a7.log)\n  TestWriteWorktreeStaleMarker_UncommittedWorkListsDirtyPaths PASS (integration-packages-bc482d2ae768251ad47f.log, unit-2bde55fab377f50b4739.log)\n  TestWriteWorktreeStaleMarker_UnpushedCommitsGuidanceIsReasonSpecific PASS (integration-packages-18745ddf7d62465654f5.log, unit-4d20b3d28497f844aa39.log)\n  TestWriteWorktreeStaleMarker_UnpushedGuidanceMentionsRecoveryCommand PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-2ef13e1b6898c5544764.log)\nGATE_TEST_EVIDENCE_RESULT ok: 12 diff-owned tests verified by name\n"}
```

Full execution record retained: 6084 lines; /var/tmp/gc-heavy-gate/runs/ga-a50dq04r.c3/evidence/execution.json; SHA256 06fc6554bc2c26fa5fa093d5aa8f7af57464af8c42e18a2c71584fbc289f8a39.

Full combined skip inventory retained: 5415 lines; /var/tmp/gc-heavy-gate/runs/ga-a50dq04r.c3/evidence/remote/combined-skip-inventory.json; SHA256 7d297847acbf44ba703647182cb005b972a6e297d57873617701559a35168dc7.

Full skip import closures retained: 437 lines; /var/tmp/gc-heavy-gate/runs/ga-a50dq04r.c3/evidence/remote/skip-closure-proof.json; SHA256 7aa52d985cec493fb9e520d1882ef751096eb7be8f18499e963a01761fd49606.

Full farm skip comparison retained: 263 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-a50dq04r-GXtDmdh8/skip-proof/compare.txt; SHA256 353fd8fb2d8e5efd33ab218a92609ef965dfd7e07d9d954d4afa073c99e51529.

Full native skip comparison retained: 37 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-a50dq04r-GXtDmdh8/skip-proof/native-compare.txt; SHA256 20718ca174b4326e6dd20863f0f9837d3b040471accf063729bc34d9f9935a52.

Full skip-site proofs retained: 167 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-a50dq04r-GXtDmdh8/skip-proof/sites-evidence.txt; SHA256 e3fd4f1d4c7256e1932a5af4482b2b5b2d33e3f90200d658bdfad4844a9692ef.

Full test ownership retained: 58 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-a50dq04r-GXtDmdh8/skip-proof/ownership-explain.txt; SHA256 2c0250647a118cdf675210af0d6a2eac6a70a3f637569bdd8c2803842fa2074a.

Full Bazel framing manifest retained: 23 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-a50dq04r-GXtDmdh8/skip-proof/framing-manifest.json; SHA256 163337ae15123f545c93e2e8b31da74fc13a58a2294a7667fecd6f863a22984d.

Full required CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-a50dq04r.ci-required/closure.txt; SHA256 92e14a6ae0bbacc4b2fff0d73309ee44de5e03b0f620918e1640686d100d6806.

Full build/vet output retained: 125 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-a50dq04r-GXtDmdh8/c6-rbe-output.txt; SHA256 bf5c41a01ba8363b67219cc435c025d194d02fa59c6dfd9775c979245d6cc166.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-a50dq04r.c3/evidence
