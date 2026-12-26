# Third-party sling route protection — release gate

**Verdict:** **PASS**

- Bead: ga-cnjhvvqp; review: ga-bwgmusd5; evaluated 2026-12-11T11:24:25.075928+00:00.
- deploy_mode: remote; base_ref: origin/main; push_remote: fork.
- reviewed_commit: e82ae8562d05bd4ce999b6f64ab246b0f8aabc0f; gate_base: f96e0118057220dde080ae993b618faaa2df35b9.
- merge_head: e54cd77316ea0db665f50ba3a77cd205ad9badd3; gate_base_kind: current-tip.
- merge_state: clean (origin/main@f96e0118057220dde080ae993b618faaa2df35b9).
- merge_validation: clean merge tested; merge authority must validate its final merge result and current-head CI before merging.
- preflight: no PR associated with the reviewed commit at intake; reviewed source resolves as a commit.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Closed review ga-bwgmusd5 explicitly passes the exact reviewed commit; no carryover substitution. |
| 2 | PASS | Refusal, caller-owned handoff, unresolved caller, idempotency, force and dry-run are pinned by the owned tests below. Built-CLI smoke passes five cases. The mayor-confirmed #6943 precedence permits a single-session bead already assigned to the target to re-route with a warning; other third-party routes remain refused. |
| 3 | PASS | Supported full gate chain: fresh remote unit, acceptance, integration-packages, full integration and latency phases; BEP predicates all pass. Required split-strict lane and all 14 local floor steps pass. CI accounting below is complete. |
| 4 | PASS | Review has no unresolved HIGH/blocker/major finding. Carried advisories below are non-blocking. |
| 5 | PASS | Reviewed and merged source trees clean; only this gate record is committed for publication. Final clean index/worktree is checked before push and PR creation. |
| 6 | PASS | Pinned clean merge built/vetted with bazel build --config=remote-exec --noremote_local_fallback //...: rc0, 1531 targets, 348.398s. Evidence /var/tmp/gc-gate-ga-cnjhvvqp.05TOrs0A/c6-output.txt. |
| 7 | PASS | One theme: direct-bead sling route conflict handling, regression tests and generated force help. Ancestry denylist/citation check passed; no stack or cascade. Accepted same-lineage IDs: ga-cnjhvvqp, ga-tioxl6, ga-53iy5kb, ga-7rgfhygj, ga-4myewvri. |

## Test evidence

```text
test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-ga-cnjhvvqp.GhVub2Gq --base f96e0118057220dde080ae993b618faaa2df35b9 --bead-json /var/tmp/gc-heavy-gate/runs/ga-cnjhvvqp.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-cnjhvvqp.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-cnjhvvqp.c3/evidence
test_cmd_scope: full-suite
test_counts: PASS=166694 FAIL=0 SKIP=627
test_exec_mode: remote-exec
criterion3_valid: true
waiver_ref: none
failure_attribution: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
heavy_mode: none
fallback_reason: None
farm_test_seconds: 15373.471
admission: {"class":"remote","floor_gib":25.0,"free_gib":54.252506256103516,"waited_seconds":0.001,"cap":2}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
test_exec_bep: {"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
split_strict: {"decision":"required","reason":"the change touches cmd/gc/cmd_sling.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1582.165}
delta_gate: mode=shadow decision=full reason=not-gate-pr applied=false
owned_topup: []
skip_inventory: counts_by_reason_class={"other":511,"environment-absence":101}; top_level_counts_by_reason_class={"other":252,"environment-absence":54}; raw=/var/tmp/gc-heavy-gate/runs/ga-cnjhvvqp.c3/evidence/remote/skip-inventory.json
floor_topup: complete=true steps=14/14 all_exit_code=0; load={"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":8.18,"run_max_load":10.79,"run_mean_load":10.02,"run_readings":7,"wait_first_load":8.18,"wait_max_load":8.18,"wait_mean_load":8.18,"wait_readings":1,"read_errors":0}; remote_slot={"released":true,"outcome":"released"}
latency_leg: verdict=measured; complete=true; results={"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}}
GATE_FARM_PROBE verdict=clear waited=0s load1=9.56 load5=46.45 load15=33.79 cpus=32 threshold=50 max_wait=600s
GATE_FARM_PROBE window readings=8 max_load1=9.56 over_threshold=0 threshold=50
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.81 run_max_load=14.43 run_mean_load=9.25 run_readings=54 wait_first_load=11.81 wait_max_load=11.81 wait_mean_load=11.81 wait_readings=1 read_errors=0
```

The phase commands force --nocache_test_results and --noremote_local_fallback. BEP shows remote execution, zero cached results, attempt 1 and valid time windows. The main integration leg excludes the latency list; those tests pass in the dedicated clear-probe lane. Counts are top-level results across retained jobs, so a name run in several phases counts in each job.

skip_justification: non-owned platform, opt-in, helper-only and environment rows retain their explicit reasons in the inventory/logs. Every environment-absence row was selected into the 14-step local floor; all steps exited 0 and residual non-owned skips remain inventoried. No skipped test site is in a changed test file. The only shared test helpers added, setSlingCaller and routedBeadStore, are called by the added tests only. None of the changed production code introduces or changes a skip condition.

test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-cnjhvvqp.c3/evidence/remote/logs. Read with gate-test-evidence-lane.py using the launch's bead.json and owned list; the re-read agrees with execution.json and has no external-lane signal in either. The source tool derives 16 package-qualified owned functions; two names occur in both packages. A separate BEP-label-to-log read verifies all 16, avoiding name deduplication.

```text
diff_tests_executed:
  TestDoSlingAllowsRerouteOfCallersOwnRoute PASS (integration-packages-509ef0a6cd81866833cc.log, unit-423c6a0da1986b90e9a7.log)
  TestDoSlingForceOverridesThirdPartyRoute PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-05ce0601b02df1eb2a26.log +1 more)
  TestDoSlingRefusesThirdPartyRoute PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-05ce0601b02df1eb2a26.log +1 more)
  TestDoSlingRefusesThirdPartyRouteWithoutCallerEnv PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-637c74c578a2b17fc654.log)
  TestDryRunRoutedToCallerIsNotConflict PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-3d6d3036a2f5902472b5.log)
  TestDryRunRoutingConflict PASS (integration-packages-75af79934639abaae69c.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestCheckBeadStateWithOptions_RoutingConflict PASS (unit-05ce0601b02df1eb2a26.log)
  TestDoSlingAllowsCallerRouteWhenAssignedToTarget PASS (unit-05ce0601b02df1eb2a26.log)
  TestDoSlingAllowsSelfDirectedReroute PASS (unit-05ce0601b02df1eb2a26.log)
  TestDoSlingDryRunNeverRefusesConflict PASS (unit-05ce0601b02df1eb2a26.log)
  TestDoSlingForceOverridesThirdPartyRouteWhenAssignedToTarget PASS (unit-05ce0601b02df1eb2a26.log)
  TestDoSlingRefusesConflictWithUnresolvedCaller PASS (unit-05ce0601b02df1eb2a26.log)
  TestDoSlingReroutesThirdPartyRouteWhenAssignedToTarget PASS (unit-05ce0601b02df1eb2a26.log)
  TestDoSlingReroutesWhenAssignedToTargetAndCallerUnresolved PASS (unit-05ce0601b02df1eb2a26.log)
GATE_TEST_EVIDENCE_RESULT ok: 14 diff-owned tests verified by name
```

Full package-qualified mapping retained: /var/tmp/gc-gate-ga-cnjhvvqp.05TOrs0A/owned-package-verified.txt (sha256 9f4db6237db08f43d5a3b38b04fffce33cc3bce3e2a3bb1a355142721806b5a4).
Full execution record retained: /var/tmp/gc-heavy-gate/runs/ga-cnjhvvqp.c3/evidence/execution.json (sha256 995df912f943da3fd4fc725ed5ae399d1c40a5e543b3b0ef38a96b7cb28cb03e).
Split-strict verdict and result retained: /var/tmp/gc-gate-ga-cnjhvvqp.05TOrs0A/split-strict-receipt/.

policy_lane: PASS; pinned golangci-lint 2.14.0 make fmt-check; make lint over all 1531 targets with remote nogo; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary. All rc0, each in a fresh-tree view pinned through gate-base.sh.
drift_lane: PASS; make bazel-sync followed by git diff --exit-code, rc0 in its own fresh-tree view. Evidence /var/tmp/gc-gate-ga-cnjhvvqp.05TOrs0A/fast-output.txt.
GATE_ICU74: verdict=OK provenance=recorded, all three library digests retained at /var/tmp/gc-heavy-gate/runs/ga-cnjhvvqp.c3/icu74.txt.

## CI-required accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-ga-cnjhvvqp.GhVub2Gq f96e0118057220dde080ae993b618faaa2df35b9 e82ae8562d05bd4ce999b6f64ab246b0f8aabc0f fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status. Exact filter/closure output: /var/tmp/gc-gate-ga-cnjhvvqp.05TOrs0A/ci-accounting/closure.txt.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py, rc0; /var/tmp/gc-gate-ga-cnjhvvqp.05TOrs0A/ci-accounting/runner-policy.log and runner-policy.out. Linux outputs followed to Blacksmith Ubuntu; Windows output followed to Blacksmith Windows. |
| changes | LOCAL-PASS | Closure tool rc0; packs, credential_provider and shared all no match. |
| credential-provider-windows | NOT-TRIGGERED | needs.changes.outputs.credential_provider == 'true'; tool row says NOT-TRIGGERED. |
| pack-gate | NOT-TRIGGERED | needs.changes.outputs.packs == 'true'; tool row says NOT-TRIGGERED. |
| windows-lane | LOCAL-PASS | Job's exact Windows module build/test compile, nogo analyzer build/test compile and Darwin module build/test compile commands, rc0; fresh-tree → load-gate-run → isolated-test-run → windows-lane.sh; /var/tmp/gc-gate-ga-cnjhvvqp.05TOrs0A/ci-accounting/windows-lane-output.txt. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Blacksmith Windows runner. Own import closure computed from both Windows test lists plus the herdr step, rc0: /var/tmp/gc-gate-ga-cnjhvvqp.05TOrs0A/ci-accounting/native-windows-reach.txt. Reaches five changed internal/sling source/test files; whole-module Windows compilation passed locally, native execution still owed in PR CI. |

```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.07 run_max_load=16.81 run_mean_load=14.18 run_readings=7 wait_first_load=10.07 wait_max_load=10.07 wait_mean_load=10.07 wait_readings=1 read_errors=0
windows_reach: credential-provider-windows=none (windows_reach.sh rc0); windows-lane-test=internal/sling/sling.go,internal/sling/sling_attachment.go,internal/sling/sling_attachment_test.go,internal/sling/sling_core.go,internal/sling/sling_core_test.go (own Windows test-binary import closure, not credential-provider reach)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
```

Gate PASS permits PR opening. Merge requires current-head CI / required and the deferred native Windows job to be green. No host-precondition gap was excused.

## Built CLI smoke and review limits

smoke: PASS; built gc from the same pinned merge, file-backed disposable city, GC_ALIAS=rig/reviewer. Caller-owned route succeeds and moves; third-party route exits 1 with force hint and remains intact; dry-run prints Routing conflict and preserves the route; force moves it; assigned-target single-session handoff moves it with the re-routing warning. All five assertions passed. Fixtures removed; raw output /var/tmp/gc-gate-ga-cnjhvvqp.05TOrs0A/smoke.log; binary digest 107149216aa5a5854892db5487a1c049d2f9133bf12571ba5f8d3869fa0cb65b.

Carried review advisories: refusal prefix cosmetic; API/remote slings resolve no caller and fail closed on existing third-party routes; batch-child route checks remain warnings; assignee and pool labels remain warnings; an unaliased pool session may need force for its template-directed route. dryRunSingle complexity 33 vs reviewed base 32 remains the explicitly confirmed advisory, not a waived gate. The #6943 precedence is confirmed by the mayor's live note on ga-cnjhvvqp; no blanket-refusal requirement remains for assignee == target.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-cnjhvvqp.c3/evidence
