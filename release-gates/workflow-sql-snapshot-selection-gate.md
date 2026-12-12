# Workflow SQL snapshot selection refactor

**Verdict:** **PASS**

Repository docs/PROJECT_MANIFEST.md is absent; applicable criteria come from release-gate-criteria.md.tmpl and engdocs/contributors/release-gate-criteria-conventions.md.

2026-12-07. Deploy ga-0qrx9a5w, build ga-d4wdwx13, review ga-atpb0g5w. This authorizes PR opening; merge requires current-head CI / required and every deferred lane green. MPR exclusively merges.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Reviewer PASS plus independently verified test-only reviewer commit; the gated pin includes those tests. |
| 2 | Acceptance criteria met | PASS | SQL candidate probing, root/store selection and response assembly extracted without changing lookup behavior. Fresh named acceptance tests and pinned-base complexity evidence meet AC1-6. |
| 3 | Tests pass | PASS | {"FAIL": 0, "PASS": 163859, "SKIP": 624}; five full phases, computed split-strict obligation, native floor, fast lanes, skip controls and required CI accounted below. |
| 4 | No open HIGH findings | PASS | Zero unresolved HIGH findings; reviewer reports no blocker, major or minor security finding. |
| 5 | Final branch clean | PASS | Exact source and tested merge clean; publication adds only this record. |
| 6 | Merge state and build/vet | PASS | Hook-less clean raw merge equals independent merge-tree; whole-tree remote build and nogo/vet exit0. |
| 7 | One feature theme | PASS | Two files in internal/api, one SQL snapshot selection/refactor theme with three reviewer-added tests. No wire, endpoint, dependency or baseline change. |

## Source and acceptance

deploy_mode: remote
base_ref: origin/main
reviewed_commit: 681fbf04410fa41499b0a2738474e059ecf37f6d
gate_head: 681fbf04410fa41499b0a2738474e059ecf37f6d
gate_base: 3092f07e674aac477a2a8f17614f81bf8a6060cc
gate_base_kind: current-tip
merge_state: clean (origin/main@3092f07e674aac477a2a8f17614f81bf8a6060cc)
merge_commit_tested: f9173b3d3ba448d26c3907d2e46e66b23d2f592d
merge_tree_tested: 302c9d86ed98ee157b4f84587e5d84e85635689e
merge_validation: MPR pins the cleared head and verifies the actual merge result if the base advances. No self-rebase, source edit or hand-resolved scratch.
preflight: mode remote/fork; gh auth0; source resolves locally. Reviewed test-only SHA is unpublished (BASE/fork HTTP422 explicit missing commit); original reviewed SHA associated-PR query and all-state provenance-head PR query each succeeded with []. No target PR exists. Role freshened; aging18d clean; round-cap1; interlock0. RBE config installed before C6. Exact C6 argv/logs in c6-commands.sh/c6-final-output.txt.
Acceptance source proof: {"advisories": [], "criterion1": "PASS: ordinary review plus independently verified reviewer-added tests", "criterion2_source": "Behavior-preserving helper extraction checked; current-base complexity and fresh test results still required", "criterion7": "PASS: one SQL snapshot selection/refactor theme", "owned": ["internal/api\tTestSelectWorkflowSQLMatchRefusesWhatSelectionCannotPick", "internal/api\tTestSelectWorkflowSQLMatchReturnsTheStoreOfTheSelectedRoot", "internal/api\tTestWorkflowSQLSnapshotResponseNamesTheStoreItReadAndTheSnapshotIndex"], "paths": ["internal/api/convoy_sql.go", "internal/api/convoy_sql_test.go"], "reviewer_tests_verified": {"files": "internal/api/convoy_sql_test.go", "from": "2a05ad549024469be5672e7933976f5c92686c5c", "to": "681fbf04410fa41499b0a2738474e059ecf37f6d"}}
Acceptance source verification: the original probe loop, endpoint-less proxied-local skip before sqlStores increment, first genuine error, clean misses, root/store identity match and response construction are preserved. Graph-binding root and fallback orchestration are untouched. The three reviewer-added tests close the successful selection/provenance/snapshot-index gap; six existing AC tests independently pass in ordinary unit and integration-package logs. Existing split-strict diagnostic failures are judged only by its actual workflow ratchet/verdict, never excused as ordinary-suite failures.

## Full criterion 3

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-0qrx9a5w GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-gate-ga-0qrx9a5w-20261207.lfb1f_1f/merge --base 3092f07e674aac477a2a8f17614f81bf8a6060cc --bead-json /var/tmp/gc-gate-ga-0qrx9a5w-20261207.lfb1f_1f/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-0qrx9a5w.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-0qrx9a5w.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"FAIL": 0, "PASS": 163859, "SKIP": 624}
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 434, "results": 434, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 49.99296188354492, "waited_seconds": 0.001}
farm_test_seconds: 15830.043
delta_gate: {"applied": false, "base": "3092f07e674aac477a2a8f17614f81bf8a6060cc", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "681fbf04410fa41499b0a2738474e059ecf37f6d", "merge": "f9173b3d3ba448d26c3907d2e46e66b23d2f592d", "mode": "shadow", "phases": {}, "plan_sha256": "3aeb648c1e35d60651ec9105fd40aace685afa01b669b570bbc65d9f2f273e76", "prior": null, "reason": "not-gate-pr", "tests": {}}
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1538.996, "ok": true, "owed": true, "reason": "the change touches internal/api/convoy_sql.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 65.097, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=63.64 load5=86.31 load15=43.70 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=20s load1=45.57 load5=80.72 load15=42.77 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=6 max_load1=45.57 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.42 73.89 41.70 8/931 55410"], "window": {"max_load1": "45.57", "over_threshold": 0, "readings": 6, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
Split-strict decision: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1538.996, "ok": true, "owed": true, "reason": "the change touches internal/api/convoy_sql.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
Split-strict was required and passed the actual workflow verdict. All three new API tests also have literal PASS in its own package logs. Expected baseline diagnostic failures are separate from ordinary-suite counts; raw shard reports/verdict are retained, with no hand-added allowlist or weakened assertion.
Latency attempt 1: qualified measurement; {"attempt": 1, "evidence_errors": [], "farm_test_seconds": 65.097, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=63.64 load5=86.31 load15=43.70 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=20s load1=45.57 load5=80.72 load15=42.77 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=6 max_load1=45.57 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.42 73.89 41.70 8/931 55410"], "window": {"max_load1": "45.57", "over_threshold": 0, "readings": 6, "threshold": 50}}
Raw artifact verification: {"verified_artifacts": 1188, "verified_bytes": 98444065}; all active and retired artifact SHA256 and URI sizes checked.
heavy_mode: none (classifier verified before launch)
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-0qrx9a5w/gate-20261207.82qzfast/c3/evidence/remote/logs
canonical_run_retained: /var/tmp/gc-heavy-gate/runs/ga-0qrx9a5w.c3
evidence_archive: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-0qrx9a5w/gate-20261207.82qzfast
floor_topup: complete, 14 commands all0; exact commands/skips/raw logs in c3/evidence/remote/floor-topup.json and floor-logs. Remote admission disposition: {"outcome": "released", "released": true}
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 28.86
run_max_load: 27.79
run_mean_load: 24.86
run_readings: 6
floor_load: {"read_errors": 0, "run_max_load": 27.79, "run_mean_load": 24.86, "run_readings": 6, "run_start_load": 28.86, "threshold": 15, "wait_first_load": 26.89, "wait_max_load": 40.65, "wait_mean_load": 35.24, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 600}
All five credited phases require fresh remote strategy, attempt1, no cached test result, valid start window and terminal verdict. Retired latency attempts, if any, are retained separately and receive no credit. No farm/local suite stitching. Native floor supplements the full suite after remote admission release. Raw manifests, log/XML hashes, BEP and every attempt remain archived.
Environment: Podman socket ping200 before C3, paired Ryuk-disabled/allow-unreaped opt-outs; runtime/image references are retained separately from ordinary suite evidence. PASS-THROUGH isolation disclosures and bd1.3.4 provenance retained; fresh views are not claimed scrubbed. Native TMPDIR is disk-backed and shared GOCACHE untouched.

- `internal/api TestSelectWorkflowSQLMatchRefusesWhatSelectionCannotPick`: PASS, phases unit, integration-packages, split-strict.
- `internal/api TestSelectWorkflowSQLMatchReturnsTheStoreOfTheSelectedRoot`: PASS, phases unit, integration-packages, split-strict.
- `internal/api TestWorkflowSQLSnapshotResponseNamesTheStoreItReadAndTheSnapshotIndex`: PASS, phases unit, integration-packages, split-strict.
diff_tests_executed: three reviewer-added owned tests; 9 owned phase proofs across unit, integration-packages and actual API split-strict. Official reader verifies each owned root by name; raw logs show no owned SKIP/FAIL, including subtests. Platform-tagged list/explain retained; no Windows-only owned test.

## Fast lanes and skips

policy_lane: PASS; pinned format, whole-tree remote nogo and actual shell guards through frozen gate-base.sh, separate fresh views. Exact argv/exits/timestamps in fast-results.json and policy.sh.
drift_lane: PASS; make bazel-sync then git diff --exit-code, zero drift. All six fast lanes (format, policy, BUILD drift, complexity, dashboard-check and local preview) completed before runtime setup and suite launch. No schema/dashboard source change.
skip_inventory: c3/evidence/remote/skip-inventory.json and execution.json, with printed reasons and source-site ownership. skip_justification: 880 raw events/492 unique names/425 conservative sites, all unchanged, zero unresolved; 1188 raw artifact hashes/URI sizes verified.
Aggregate test counts follow the official reader: top-level result lines per job. The skip-site audit also includes nested, split-strict and native-floor skip events, so its raw event count is a different metric.
SHARED-HUNKS/HELPER-HUNKS: ["internal/api"]. The import additions in convoy_sql_test.go are conservatively shared; every changed helper/import in test-binary reach triggers the computed frozen-base comparison. All 52 closure contexts succeeded; none unchecked. Full explain/site/import evidence retained.

- integration-packages //cmd/gc:gc_test: runtime0, compare0, 0-integration-packages-gc_test.base.log
  COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a11, head rbe-a09)
  COMPARE-SUMMARY head_skips=74 judged=74 pre-existing=74 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- split-strict //cmd/gc:gc_split_strict_test: runtime0, compare0, 1-split-strict-gc_split_strict_test.base.log
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- split-strict //internal/api:api_split_strict_test: runtime0, compare0, 2-split-strict-api_split_strict_test.base.log
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //cmd/gc:gc_sim_exec_test: runtime0, compare0, 3-unit-gc_sim_exec_test.base.log
  COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //cmd/gc:gc_test: runtime0, compare0, 4-unit-gc_test.base.log
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/api:api_test: runtime0, compare0, 5-unit-api_test.base.log
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- native-floor cmd/gc: runtime0, compare0, native-0.base.log
  COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
Frozen-base controls: 7 pairs, 510 examined skips all pre-existing; runtime/compare exit0 for every required pair. Raw and normalized logs/hashes and load receipts retained.

## Complexity, acceptance and dashboard evidence

complexity_zero_growth: PASS clause ii; pinned base 3092f07e674aac477a2a8f17614f81bf8a6060cc; base offender rows 290, merge rows 289. Every merge row is no worse than its matching base row; no baseline edit. Direct gocyclo v0.6.0: {"base": {"(*Server).buildWorkflowSnapshot": 18, "(*Server).tryFullWorkflowSQL": 24}, "merge": {"(*Server).buildWorkflowSnapshot": 18, "(*Server).probeWorkflowSQLRoots": 11, "(*Server).tryFullWorkflowSQL": 8, "selectWorkflowSQLMatch": 6, "workflowSQLSnapshotResponse": 3}}
Command make complexity-check (complexity-base), exit 2:

```text
complexity: changes relative to baseline:
regressed: 639 main reconcileSessionBeadsTracedWithNamedDemand cmd/gc/session_reconciler.go (baseline 614)
regressed: 192 main doStorageRecoverStranded cmd/gc/infra_class_recover.go (baseline 95)
regressed: 153 main computeAwakeSetKeyed cmd/gc/compute_awake_set.go (baseline 149)
regressed: 131 main runPreparedStartCandidate cmd/gc/session_lifecycle_parallel.go (baseline 51)
new: 114 main planReverse cmd/gc/storage_reverse_plan.go
regressed: 111 main resolveTemplate cmd/gc/template_resolve.go (baseline 87)
regressed: 110 main executePlannedStartsTraced cmd/gc/session_lifecycle_parallel.go (baseline 94)
regressed: 107 config expandPacks internal/config/pack.go (baseline 106)
new: 98 beads (*CachingStore).applyEventFor internal/beads/caching_store_events.go
new: 95 runtime scanPowerShellCommand internal/runtime/shellunavailable_windows.go
regressed: 93 config expandCityPacks internal/config/pack.go (baseline 92)
regressed: 91 main (*CityRuntime).reloadConfigTraced cmd/gc/city_runtime.go (baseline 86)
regressed: 82 config loadPackWithCacheOptionsLocked internal/config/pack.go (baseline 81)
regressed: 81 main desiredRowIdentity cmd/gc/reconcile_arms_metadata.go (baseline 80)
regressed: 75 main clearRetainedInfraCopies cmd/gc/infra_class_clear.go (baseline 54)
regressed: 69 main cmdSessionNew cmd/gc/cmd_session.go (baseline 68)
regressed: 67 main startOneCity cmd/gc/cmd_supervisor.go (baseline 60)
regressed: 66 main (*CityRuntime).run cmd/gc/city_runtime.go (baseline 65)
new: 66 main computePoolDesiredStatesParkedAt cmd/gc/pool_desired_state.go
regressed: 65 workladder Decide internal/workladder/decide.go (baseline 53)
new: 64 main doStorageReverse cmd/gc/storage_reverse.go
regressed: 64 opjournal planRules internal/opjournal/lane_plan.go (baseline 60)
regressed: 63 sling DoSlingBatch internal/sling/sling_core.go (baseline 59)
regressed: 61 main buildDoctorChecks cmd/gc/cmd_doctor.go (baseline 55)
regressed: 61 main runSupervisor cmd/gc/cmd_supervisor.go (baseline 60)
new: 60 main importRig cmd/gc/rig_import.go
regressed: 57 api (*Server).humaHandleSling internal/api/huma_handlers_sling.go (baseline 56)
regressed: 57 main startPreparedStartCandidate cmd/gc/session_lifecycle_parallel.go (baseline 24)
regressed: 55 main doOrderCheckWithStoresResolverScopedJSON cmd/gc/cmd_order.go (baseline 49)
regressed: 55 main newFormulaCookCmd cmd/gc/cmd_formula.go (baseline 50)
regressed: 54 main cmdNudgeDrainWithFormat cmd/gc/cmd_nudge.go (baseline 45)
regressed: 53 api (*Server).humaHandleAgentList internal/api/huma_handlers_agents.go (baseline 51)
regressed: 53 config applyAgentMutation internal/config/patch.go (baseline 52)
regressed: 53 main buildDemandTargets cmd/gc/build_desired_state.go (baseline 51)
regressed: 53 materialize Run internal/materialize/skills.go (baseline 44)
regressed: 52 main syncConfiguredDoltPortFiles cmd/gc/beads_provider_lifecycle.go (baseline 44)
regressed: 51 main doBd cmd/gc/cmd_bd.go (baseline 40)
new: 51 main doStorageStatusCity cmd/gc/cmd_storage.go
new: 51 main refreshDrainAckedOrExitedClaimedWorkForDemand cmd/gc/claimed_work_refresh_windows.go
regressed: 51 migrate isZeroAgentConfig internal/migrate/migrate.go (baseline 50)
regressed: 50 main runInfraClassMigrationFrom cmd/gc/infra_class_migrate.go (baseline 28)
regressed: 48 acp (*Provider).Start internal/runtime/acp/acp.go (baseline 40)
regressed: 48 main cmdHookWithOptions cmd/gc/cmd_hook.go (baseline 40)
new: 48 main doStoragePurgeStranded cmd/gc/infra_class_purge.go
regressed: 48 t3bridge (*Provider).Start internal/runtime/t3bridge/provider.go (baseline 40)
regressed: 48 tmux (*Tmux).nudgeSession internal/runtime/tmux/tmux.go (baseline 28)
regressed: 46 config MergeProviderOverBuiltin internal/config/resolve.go (baseline 45)
new: 46 main doStorageAbortReverse cmd/gc/storage_reverse.go
new: 46 main rigImportClear cmd/gc/rig_import.go
regressed: 45 k8s (*Provider).Start internal/runtime/k8s/provider.go (baseline 27)
regressed: 45 main tryDeliverQueuedNudgesByPoller cmd/gc/cmd_nudge.go (baseline 32)
regressed: 44 main doInit cmd/gc/cmd_init.go (baseline 38)
new: 43 main (*reverseRun).plan cmd/gc/storage_reverse.go
new: 42 beads (*CachingStore).RefreshRowReport internal/beads/caching_store_reads.go
new: 42 genshell runJQ internal/genshell/jq.go
new: 41 main (*workMoleculeGC).pass cmd/gc/wisp_gc_work_lane.go
new: 41 session (*Manager).StopTurnWith internal/session/stop_turn_with.go
regressed: 40 main releaseOrphanedPoolAssignments cmd/gc/pool_session_name.go (baseline 37)
new: 39 api (*Server).acceptSessionCreate internal/api/huma_handlers_sessions_command.go
new: 39 main (*reverseRun).phases cmd/gc/storage_reverse.go
regressed: 39 main defaultScaleCheckCountsAndDemand cmd/gc/build_desired_state.go (baseline 33)
regressed: 39 main stopManagedDoltProcessWithOptions cmd/gc/dolt_stop_managed.go (baseline 34)
new: 38 dispatch ReleaseCrossStoreGates internal/dispatch/cross_store_gate.go
new: 38 main buildDesiredStateWithSessionBeadsAtOpts cmd/gc/build_desired_state.go
new: 38 main resolveBdInventory cmd/gc/bd_inventory_trust.go
regressed: 38 opjournal (*takePlan).planContent internal/opjournal/lane_plan.go (baseline 33)
regressed: 37 config mergeFragment internal/config/compose.go (baseline 27)
regressed: 37 main (*hookClaimOps).applyDefaults cmd/gc/cmd_hook_claim.go (baseline 31)
regressed: 37 main doInitFromDirWithOptionsFSInternal cmd/gc/cmd_init.go (baseline 32)
regressed: 37 tmux parseRuntimeInventory internal/runtime/tmux/tmux.go (baseline 30)
new: 37 worker OperatorKill internal/worker/operator_kill.go
regressed: 36 dispatch expandDrain internal/dispatch/drain.go (baseline 33)
regressed: 36 main cmdInitFromTOMLFileWithOptionsInternal cmd/gc/cmd_init.go (baseline 34)
new: 36 main verifyInfraCopy cmd/gc/infra_class_migrate.go
regressed: 36 sling finalizeInStore internal/sling/sling_core.go (baseline 31)
regressed: 35 api (*Server).createProviderSession internal/api/handler_session_create.go (baseline 34)
regressed: 35 config resolvedChainToSpec internal/config/resolve.go (baseline 31)
regressed: 35 main (*CityRuntime).emitDueComputeFacts cmd/gc/usage_compute.go (baseline 27)
new: 35 main doStorageSplit cmd/gc/cmd_storage_split.go
regressed: 35 main healStatePatchWithRollbackInfo cmd/gc/session_reconcile.go (baseline 32)
new: 35 main startBeadsLifecycleResolvingCityDatabase cmd/gc/beads_provider_lifecycle.go
regressed: 35 tmux buildProcessKillPlan internal/runtime/tmux/tmux.go (baseline 31)
new: 34 k8s buildPod internal/runtime/k8s/pod.go
new: 34 main (*danglingBlockingEdgesCheck).collect cmd/gc/doctor_cross_store.go
regressed: 34 main bdRigQualifiedMetadataRefusal cmd/gc/cmd_bd.go (baseline 31)
regressed: 34 main classRoutedHookClaimOps cmd/gc/claim_class_route.go (baseline 23)
regressed: 34 main cmdSlingWithJSON cmd/gc/cmd_sling.go (baseline 24)
regressed: 34 main commitStartResultTraced cmd/gc/session_lifecycle_parallel.go (baseline 24)
new: 34 main initAndHookDirResolvingDatabase cmd/gc/beads_provider_lifecycle.go
regressed: 34 main mergeScaleCheckDemand cmd/gc/build_desired_state.go (baseline 31)
new: 34 main parkSeats cmd/gc/seat_parked.go
new: 34 tmux closeClaudeBackgroundShells internal/runtime/tmux/claude_background_stop.go
regressed: 33 formula CompileExpansionFragment internal/formula/fragment.go (baseline 32)
regressed: 33 tmux (*tmuxFetcher).FetchState internal/runtime/tmux/state_cache.go (baseline 26)
new: 33 workladder (Policy).rateLimit internal/workladder/ratelimit.go
regressed: 32 api (*Server).streamSessionTranscriptLogRawHuma internal/api/handler_session_stream.go (baseline 31)
regressed: 32 dispatch runRalphCheck internal/dispatch/ralph.go (baseline 31)
regressed: 32 doctor (*OrderFiringCurrentCheck).run internal/doctor/checks_order_firing.go (baseline 31)
regressed: 32 main (*doltDriftCheck).Run cmd/gc/cmd_doctor_drift.go (baseline 23)
new: 32 main (*reverseRun).recopyRows cmd/gc/storage_reverse.go
regressed: 32 main dryRunSingle cmd/gc/cmd_sling.go (baseline 26)
new: 32 main executePreparedStartWaveForCity cmd/gc/session_lifecycle_parallel.go
regressed: 32 opjournal (*ConversationLane).Pass internal/opjournal/lane.go (baseline 24)
regressed: 32 workspacesvc (*Manager).Reload internal/workspacesvc/manager.go (baseline 24)
regressed: 31 api (*Server).execSling internal/api/handler_sling.go (baseline 29)
regressed: 31 beads OpenSQLiteStore internal/beads/sqlite_store.go (baseline 30)
new: 31 hooks normalizeHookSource internal/hooks/hooks.go
regressed: 31 main parseBdByIDUpdateArgs cmd/gc/cmd_bd_by_id.go (baseline 30)
new: 31 main planRigImport cmd/gc/rig_import_plan.go
regressed: 31 main prepareCityForSupervisor cmd/gc/cmd_supervisor.go (baseline 29)
regressed: 31 main startManagedDoltProcessWithOptions cmd/gc/dolt_start_managed.go (baseline 30)
regressed: 30 api (*Server).streamSessionTranscriptLogStructuredHuma internal/api/handler_session_stream.go (baseline 29)
new: 30 main (*sessionCircuitBreaker).restoreEntrySnapshot cmd/gc/session_circuit_breaker.go
regressed: 30 main registerCityWithSupervisorNamed cmd/gc/cmd_supervisor_city.go (baseline 27)
regressed: 30 main runNudgeBackstop cmd/gc/nudge_backstop.go (baseline 21)
new: 30 main storageBootGateWith cmd/gc/storage_boot.go
new: 30 opjournal (*rulesPlan).planNowInterrupt internal/opjournal/lane_now.go
regressed: 30 sessionlog ReadCodexFile internal/sessionlog/codex_reader.go (baseline 23)
new: 29 main censusRig cmd/gc/rig_import_census.go
regressed: 29 main collectAssignedWorkBeadsWithStores cmd/gc/build_desired_state.go (baseline 27)
regressed: 29 main commitAsyncStartResultWithContext cmd/gc/session_lifecycle_parallel.go (baseline 23)
regressed: 29 main doSessionWake cmd/gc/cmd_session_wake.go (baseline 27)
new: 29 main doStorageSnapshot cmd/gc/storage_snapshot.go
regressed: 29 main finalizeInit cmd/gc/init_provider_readiness.go (baseline 28)
new: 29 main fixDanglingEdge cmd/gc/doctor_cross_store.go
new: 29 main prepareInfraDestination cmd/gc/infra_class_migrate.go
new: 29 main readInfraCopyManifestRecordAt cmd/gc/infra_copy_manifest.go
new: 29 main restorePreWakeStateWithIdentity cmd/gc/session_lifecycle_parallel.go
new: 29 main rigImportVerify cmd/gc/rig_import.go
new: 28 contract resolveDoltConnectionTarget internal/beads/contract/connection.go
regressed: 28 main (*routeRecoveryLane).backstopLeg cmd/gc/route_recovery_lane.go (baseline 22)
new: 28 main deliverSessionNudgeLegacy cmd/gc/cmd_nudge.go
regressed: 28 main handleControllerConn cmd/gc/controller.go (baseline 21)
new: 28 main rigImportReprove cmd/gc/rig_import.go
regressed: 28 session (*Manager).Suspend internal/session/manager.go (baseline 24)
regressed: 28 tmux launchOrchestration internal/runtime/tmux/adapter.go (baseline 23)
regressed: 27 coordclass classifyFields internal/coordclass/classify.go (baseline 23)
regressed: 27 dispatch walkSourceBeadChain internal/dispatch/runtime.go (baseline 26)
new: 27 main (*reverseRun).recopyAfterClear cmd/gc/storage_reverse.go
regressed: 27 main armClose cmd/gc/reconcile_arms_close.go (baseline 23)
regressed: 27 main chooseManagedDoltPort cmd/gc/dolt_port_selection.go (baseline 26)
regressed: 27 opjournal (*ConversationLane).settle internal/opjournal/lane_done.go (baseline 23)
new: 27 runtime (FullFake).HealProgramCapture internal/runtime/fake_program_status.go
regressed: 27 worker (*SessionHandle).State internal/worker/handle_lifecycle.go (baseline 26)
regressed: 27 workladder DecodeLadder internal/workladder/codec.go (baseline 21)
new: 26 bdflags ParseArgs internal/bdflags/commands.go
new: 26 beads (*CachingStore).cachedReadyJudgment internal/beads/caching_store_handles.go
new: 26 config deepMergeProvider internal/config/compose.go
new: 26 main (*conversationLaneWorker).await cmd/gc/conversation_lane_worker.go
regressed: 26 main (*runtimeInventoryLane).readIdentities cmd/gc/runtime_inventory_lane.go (baseline 25)
regressed: 26 main claimFirstReadyHookAssignment cmd/gc/cmd_hook_claim.go (baseline 21)
regressed: 26 main computePoolTriggerBindingPatch cmd/gc/build_desired_state.go (baseline 25)
regressed: 26 main doConfigShow cmd/gc/cmd_config.go (baseline 25)
new: 26 main infraSourceEdgePayloadRefusal cmd/gc/infra_class_migrate.go
new: 26 main newStorageMigrateCmd cmd/gc/cmd_storage.go
new: 26 main openReverseTarget cmd/gc/storage_reverse_copy.go
regressed: 26 main sweepProcessTableOrphans cmd/gc/session_beads.go (baseline 23)
regressed: 26 opjournal (*ConversationLane).reconcile internal/opjournal/lane_done.go (baseline 23)
regressed: 26 runtimecapability Run internal/runtime/runtimecapability/runner.go (baseline 21)
new: 25 api (*Server).resolveRefByPrefix internal/api/handler_beads.go
regressed: 25 api (*Server).streamSessionTranscriptLogHuma internal/api/handler_session_stream.go (baseline 24)
regressed: 25 api (*SupervisorMux).streamGlobalEvents internal/api/huma_handlers_supervisor.go (baseline 24)
new: 25 dispatch processWorkflowFinalize internal/dispatch/runtime.go
regressed: 25 dispatch spawnNextAttempt internal/dispatch/control.go (baseline 24)
regressed: 25 main (*CityRuntime).beadReconcileTick cmd/gc/city_runtime.go (baseline 24)
new: 25 main (*bdInventoryCheck).Run cmd/gc/doctor_bd_inventory.go
new: 25 main claimFirstEligibleHookCandidate cmd/gc/cmd_hook_claim.go
new: 25 main dispatchReadyWaitNudgesWithSnapshot cmd/gc/cmd_wait.go
new: 25 main doStorageAbandonRigStore cmd/gc/rig_import.go
new: 25 main doStorageSplitAbandon cmd/gc/cmd_storage_split.go
new: 25 main k8sSessionStoreIdentityEnv cmd/gc/bd_env.go
new: 25 main reverseCopyInto cmd/gc/storage_reverse_copy.go
regressed: 25 main v2ClassStoreCapabilities cmd/gc/city_runtime_v2.go (baseline 24)
new: 25 programstatus (*machine).step internal/runtime/programstatus/scanner.go
regressed: 25 session lookupConfiguredNamedSession internal/session/named_config.go (baseline 21)
regressed: 24 api (*Server).streamSessionPeekStructuredHuma internal/api/handler_session_stream.go (baseline 23)
regressed: 24 api (*Server).tryFullWorkflowSQL internal/api/convoy_sql.go (baseline 22)
regressed: 24 beads sqliteListSQL internal/beads/sqlite_store.go (baseline 22)
new: 24 exec inventoryEntry internal/runtime/exec/inventory.go
new: 24 main (*ledgerFeed).refreshRows cmd/gc/ledger_feed.go
new: 24 main (*reverseRun).clearRigRowsFromBinding cmd/gc/storage_reverse.go
new: 24 main (*sessionReconcilerDoctorCheck).Run cmd/gc/reconcile_mode.go
regressed: 24 main (*tx).decide cmd/gc/reconcile_effect_tx.go (baseline 23)
regressed: 24 main cmdOrderSweepTrackingWithOptions cmd/gc/cmd_order.go (baseline 20)
new: 24 main cmdSessionSubmit cmd/gc/cmd_session.go
regressed: 24 main doStartWithNameOverrideJSON cmd/gc/cmd_start.go (baseline 23)
new: 24 main mergeCollectedDemand cmd/gc/build_desired_state.go
new: 24 main normalizeCanonicalBdScopeFilesResolvingCityDatabase cmd/gc/beads_provider_lifecycle.go
regressed: 24 main readTraceRecordsFile cmd/gc/session_reconciler_trace_store.go (baseline 20)
new: 24 main resolveBdSplitCommand cmd/gc/bd_split_allowlist.go
new: 24 materialize (MCPProjection).applyWithStderr internal/materialize/mcp_project.go
new: 24 nudgequeue JudgeStartupTurns internal/nudgequeue/startup.go
regressed: 24 worker (*SessionHandle).Nudge internal/worker/handle_lifecycle.go (baseline 21)
new: 23 herdr (*client).deliverStartupTurn internal/runtime/herdr/client.go
new: 23 main bdReadyInternalExclusions cmd/gc/bd_ready_internal.go
regressed: 23 main commitStartFailure cmd/gc/session_lifecycle_parallel.go (baseline 22)
regressed: 23 main dispatchQueuedNudges cmd/gc/nudge_dispatcher.go (baseline 22)
new: 23 main judgeSplit cmd/gc/cmd_storage_split.go
regressed: 23 main newAwakeInputFromSnapshot cmd/gc/compute_awake_bridge.go (baseline 22)
new: 23 main prepareStartCandidateForCity cmd/gc/session_lifecycle_parallel.go
regressed: 23 main resolvedRuntimeCityDoltTargetContext cmd/gc/bd_env.go (baseline 22)
new: 23 main reverseVerify cmd/gc/storage_reverse_copy.go
new: 23 main selectOrPlanPoolSessionBeadAvoiding cmd/gc/build_desired_state.go
new: 23 main startLaunch cmd/gc/reconcile_effect_launch.go
new: 23 main verifyRunMapDirNotWritableByOthers cmd/gc/cmd_hook_claim_runmap_dir_windows.go
new: 23 main writeHookClaimWorkResultForBead cmd/gc/cmd_hook_claim.go
regressed: 23 opjournal (*ConversationLane).writeDone internal/opjournal/lane_done.go (baseline 20)
regressed: 23 processenv ProviderProcessPassthroughEnv internal/processenv/provider.go (baseline 22)
new: 23 programstatus ParseBody internal/runtime/programstatus/parse.go
regressed: 23 rig Provision internal/rig/provision.go (baseline 20)
regressed: 23 session (*Store).CommitClose internal/session/store.go (baseline 21)
new: 23 sling checkBatchNoMoleculeChildren internal/sling/sling_attachment.go
new: 23 storeref (Stores).planWorkFederation internal/storeref/stores_plan.go
new: 22 acp (*Provider).Stop internal/runtime/acp/acp.go
regressed: 22 api apiErrorFromResponse internal/api/client.go (baseline 21)
new: 22 doctor (*ProgramCaptureCheck).Run internal/doctor/checks_program_capture.go
new: 22 events readFilteredTrackedContext internal/events/reader_context.go
regressed: 22 exec (*Provider).startStartupWatch internal/runtime/exec/exec.go (baseline 21)
new: 22 genshell Parse internal/genshell/genshell.go
new: 22 herdr (*Provider).terminateSessionOrphans internal/runtime/herdr/pane_close_windows.go
new: 22 k8s buildPodRigProjection internal/runtime/k8s/provider.go
new: 22 main (*conversationLaneWorker).nextDelay cmd/gc/conversation_lane_worker.go
new: 22 main (*laneTurnObserver).writeOnce cmd/gc/conversation_lane_turns.go
new: 22 main (*memoryOrderDispatcher).fireCandidate cmd/gc/order_dispatch.go
new: 22 main bestStoreWithWork cmd/gc/hook_cross_store.go
new: 22 main closeWorkStep cmd/gc/reconcile_effect_close.go
new: 22 main collectExpiredBeadClosureStatus cmd/gc/wisp_gc.go
regressed: 22 main computeNamedSessionDemandOn cmd/gc/build_desired_state.go (baseline 21)
new: 22 main dryRunBatch cmd/gc/cmd_sling.go
new: 22 main judgeBdCreateGraph cmd/gc/bd_split_graph_judge.go
regressed: 22 main openStoreResultAtForCityScoped cmd/gc/main.go (baseline 21)
regressed: 22 main relaunchAgentForLaunchDrift cmd/gc/session_reconciler.go (baseline 21)
regressed: 22 main supervisorStatusWithOptions cmd/gc/cmd_supervisor.go (baseline 21)
new: 22 main takeStorageSnapshot cmd/gc/storage_snapshot.go
regressed: 22 opjournal (*takePlan).formBatch internal/opjournal/lane_plan.go (baseline 20)
new: 22 opjournal planTake internal/opjournal/lane_plan.go
regressed: 22 opjournal validateRequestShape internal/opjournal/request.go (baseline 20)
new: 22 proctable treeChildren internal/runtime/proctable/kill_windows.go
new: 22 programstatus Decode internal/runtime/programstatus/codec.go
new: 22 subprocess (*Provider).Start internal/runtime/subprocess/subprocess.go
new: 22 tmux authBannerRegion internal/runtime/tmux/tmux.go
regressed: 21 api (*Server).agentByName internal/api/huma_handlers_agents.go (baseline 20)
regressed: 21 api humaSessionManagerError internal/api/huma_handlers_sessions.go (baseline 20)
new: 21 beads (*BdStore).ChildrenOfAny internal/beads/children_batch.go
regressed: 21 config ValidateDurations internal/config/validate_durations.go (baseline 20)
new: 21 genshell runXargs internal/genshell/shims.go
new: 21 main (*controllerState).ConditionalWritesStatus cmd/gc/api_state_conditional_writes.go
new: 21 main (*ladderPass).commit cmd/gc/work_ladder_lane.go
new: 21 main (*splitRun).finish cmd/gc/cmd_storage_split.go
new: 21 main (*storageSplitCheck).split cmd/gc/doctor_storage_split.go
new: 21 main bdAssigneeShapeRefusal cmd/gc/bd_assignee_shape.go
new: 21 main bindPoolSessionTriggerBead cmd/gc/build_desired_state.go
new: 21 main doStorageSplitPreflight cmd/gc/storage_preflight_split.go
new: 21 main importInfraSnapshot cmd/gc/infra_class_migrate.go
new: 21 main infraMigrationOperatorAdvice cmd/gc/infra_class_migrate.go
new: 21 main installSnapshotBinding cmd/gc/storage_snapshot_restore.go
new: 21 main rigClearChunks cmd/gc/rig_import.go
new: 21 main stopCityWithoutControllerForStop cmd/gc/cmd_stop.go
new: 21 main tryHookClaim cmd/gc/cmd_hook_claim.go
new: 21 readywork (*crossStore).blockedRows internal/readywork/crossstore.go
new: 21 tmux (*Provider).DisarmProgramCaptures internal/runtime/tmux/program_capture_heal.go
new: 21 tmux stripDimText internal/runtime/tmux/composer_clear.go
new: 20 api writeSessionManagerError internal/api/handler_session_errors.go
new: 20 beads (*BdStore).fetchViaBDList internal/beads/bdstore.go
new: 20 beads (*CachingStore).updateEventDepsLocked internal/beads/caching_store_events.go
new: 20 dispatch drainProjectedBlockerIDs internal/dispatch/drain.go
new: 20 doctor (*NudgeUnconfirmedCheck).Run internal/doctor/checks_nudge_unconfirmed.go
new: 20 formula (*Parser).resolve internal/formula/parser.go
new: 20 main (*conversationLaneExec).look cmd/gc/conversation_lane_exec.go
new: 20 main (*ladderPass).act cmd/gc/work_ladder_lane.go
new: 20 main (*nativeBdProvider).lifecycle cmd/gc/provider_owned_native_windows.go
new: 20 main (*opSweeper).sweep cmd/gc/op_sweep.go
new: 20 main closeAbandonedRootCandidatesMode cmd/gc/wisp_gc.go
new: 20 main cmdNudgeStatus cmd/gc/cmd_nudge.go
new: 20 main cmdWaitSetStateResult cmd/gc/cmd_wait.go
new: 20 main deliverMailNotifyLegacy cmd/gc/cmd_nudge.go
new: 20 main detachInfraClearedRow cmd/gc/infra_class_clear.go
new: 20 main escalateWedgedDrainAckStopPending cmd/gc/drain_ack_escalation.go
new: 20 main judgeBdImport cmd/gc/bd_split_judges.go
new: 20 main preassignHookContinuationGroup cmd/gc/cmd_hook_claim.go
new: 20 main purgeExpiredBeadClosuresWith cmd/gc/wisp_gc.go
new: 20 main recoverRunningPendingCreate cmd/gc/session_lifecycle_parallel.go
new: 20 main resolveProjectedMCPForTarget cmd/gc/mcp_integration.go
new: 20 main worktreeSpecForBead cmd/gc/pool_desired_state.go
new: 20 opjournal (RuntimeRow).validateShape internal/opjournal/runtime_row.go
new: 20 processgroup StartCommand internal/processgroup/processgroup_windows.go
new: 20 session (*Manager).killOrphanPass internal/session/manager.go
new: 20 session (*Manager).transcriptPathClassified internal/session/chat.go
new: 20 session checkElevatedSessions internal/session/elevation_windows.go
new: 20 tmux readCodexSubmitRecord internal/runtime/tmux/submit_turn_guard.go
make: *** [Makefile:227: complexity-check] Error 1
```

Command make complexity-check (complexity-merge), exit 2:

```text
complexity: changes relative to baseline:
regressed: 639 main reconcileSessionBeadsTracedWithNamedDemand cmd/gc/session_reconciler.go (baseline 614)
regressed: 192 main doStorageRecoverStranded cmd/gc/infra_class_recover.go (baseline 95)
regressed: 153 main computeAwakeSetKeyed cmd/gc/compute_awake_set.go (baseline 149)
regressed: 131 main runPreparedStartCandidate cmd/gc/session_lifecycle_parallel.go (baseline 51)
new: 114 main planReverse cmd/gc/storage_reverse_plan.go
regressed: 111 main resolveTemplate cmd/gc/template_resolve.go (baseline 87)
regressed: 110 main executePlannedStartsTraced cmd/gc/session_lifecycle_parallel.go (baseline 94)
regressed: 107 config expandPacks internal/config/pack.go (baseline 106)
new: 98 beads (*CachingStore).applyEventFor internal/beads/caching_store_events.go
new: 95 runtime scanPowerShellCommand internal/runtime/shellunavailable_windows.go
regressed: 93 config expandCityPacks internal/config/pack.go (baseline 92)
regressed: 91 main (*CityRuntime).reloadConfigTraced cmd/gc/city_runtime.go (baseline 86)
regressed: 82 config loadPackWithCacheOptionsLocked internal/config/pack.go (baseline 81)
regressed: 81 main desiredRowIdentity cmd/gc/reconcile_arms_metadata.go (baseline 80)
regressed: 75 main clearRetainedInfraCopies cmd/gc/infra_class_clear.go (baseline 54)
regressed: 69 main cmdSessionNew cmd/gc/cmd_session.go (baseline 68)
regressed: 67 main startOneCity cmd/gc/cmd_supervisor.go (baseline 60)
regressed: 66 main (*CityRuntime).run cmd/gc/city_runtime.go (baseline 65)
new: 66 main computePoolDesiredStatesParkedAt cmd/gc/pool_desired_state.go
regressed: 65 workladder Decide internal/workladder/decide.go (baseline 53)
new: 64 main doStorageReverse cmd/gc/storage_reverse.go
regressed: 64 opjournal planRules internal/opjournal/lane_plan.go (baseline 60)
regressed: 63 sling DoSlingBatch internal/sling/sling_core.go (baseline 59)
regressed: 61 main buildDoctorChecks cmd/gc/cmd_doctor.go (baseline 55)
regressed: 61 main runSupervisor cmd/gc/cmd_supervisor.go (baseline 60)
new: 60 main importRig cmd/gc/rig_import.go
regressed: 57 api (*Server).humaHandleSling internal/api/huma_handlers_sling.go (baseline 56)
regressed: 57 main startPreparedStartCandidate cmd/gc/session_lifecycle_parallel.go (baseline 24)
regressed: 55 main doOrderCheckWithStoresResolverScopedJSON cmd/gc/cmd_order.go (baseline 49)
regressed: 55 main newFormulaCookCmd cmd/gc/cmd_formula.go (baseline 50)
regressed: 54 main cmdNudgeDrainWithFormat cmd/gc/cmd_nudge.go (baseline 45)
regressed: 53 api (*Server).humaHandleAgentList internal/api/huma_handlers_agents.go (baseline 51)
regressed: 53 config applyAgentMutation internal/config/patch.go (baseline 52)
regressed: 53 main buildDemandTargets cmd/gc/build_desired_state.go (baseline 51)
regressed: 53 materialize Run internal/materialize/skills.go (baseline 44)
regressed: 52 main syncConfiguredDoltPortFiles cmd/gc/beads_provider_lifecycle.go (baseline 44)
regressed: 51 main doBd cmd/gc/cmd_bd.go (baseline 40)
new: 51 main doStorageStatusCity cmd/gc/cmd_storage.go
new: 51 main refreshDrainAckedOrExitedClaimedWorkForDemand cmd/gc/claimed_work_refresh_windows.go
regressed: 51 migrate isZeroAgentConfig internal/migrate/migrate.go (baseline 50)
regressed: 50 main runInfraClassMigrationFrom cmd/gc/infra_class_migrate.go (baseline 28)
regressed: 48 acp (*Provider).Start internal/runtime/acp/acp.go (baseline 40)
regressed: 48 main cmdHookWithOptions cmd/gc/cmd_hook.go (baseline 40)
new: 48 main doStoragePurgeStranded cmd/gc/infra_class_purge.go
regressed: 48 t3bridge (*Provider).Start internal/runtime/t3bridge/provider.go (baseline 40)
regressed: 48 tmux (*Tmux).nudgeSession internal/runtime/tmux/tmux.go (baseline 28)
regressed: 46 config MergeProviderOverBuiltin internal/config/resolve.go (baseline 45)
new: 46 main doStorageAbortReverse cmd/gc/storage_reverse.go
new: 46 main rigImportClear cmd/gc/rig_import.go
regressed: 45 k8s (*Provider).Start internal/runtime/k8s/provider.go (baseline 27)
regressed: 45 main tryDeliverQueuedNudgesByPoller cmd/gc/cmd_nudge.go (baseline 32)
regressed: 44 main doInit cmd/gc/cmd_init.go (baseline 38)
new: 43 main (*reverseRun).plan cmd/gc/storage_reverse.go
new: 42 beads (*CachingStore).RefreshRowReport internal/beads/caching_store_reads.go
new: 42 genshell runJQ internal/genshell/jq.go
new: 41 main (*workMoleculeGC).pass cmd/gc/wisp_gc_work_lane.go
new: 41 session (*Manager).StopTurnWith internal/session/stop_turn_with.go
regressed: 40 main releaseOrphanedPoolAssignments cmd/gc/pool_session_name.go (baseline 37)
new: 39 api (*Server).acceptSessionCreate internal/api/huma_handlers_sessions_command.go
new: 39 main (*reverseRun).phases cmd/gc/storage_reverse.go
regressed: 39 main defaultScaleCheckCountsAndDemand cmd/gc/build_desired_state.go (baseline 33)
regressed: 39 main stopManagedDoltProcessWithOptions cmd/gc/dolt_stop_managed.go (baseline 34)
new: 38 dispatch ReleaseCrossStoreGates internal/dispatch/cross_store_gate.go
new: 38 main buildDesiredStateWithSessionBeadsAtOpts cmd/gc/build_desired_state.go
new: 38 main resolveBdInventory cmd/gc/bd_inventory_trust.go
regressed: 38 opjournal (*takePlan).planContent internal/opjournal/lane_plan.go (baseline 33)
regressed: 37 config mergeFragment internal/config/compose.go (baseline 27)
regressed: 37 main (*hookClaimOps).applyDefaults cmd/gc/cmd_hook_claim.go (baseline 31)
regressed: 37 main doInitFromDirWithOptionsFSInternal cmd/gc/cmd_init.go (baseline 32)
regressed: 37 tmux parseRuntimeInventory internal/runtime/tmux/tmux.go (baseline 30)
new: 37 worker OperatorKill internal/worker/operator_kill.go
regressed: 36 dispatch expandDrain internal/dispatch/drain.go (baseline 33)
regressed: 36 main cmdInitFromTOMLFileWithOptionsInternal cmd/gc/cmd_init.go (baseline 34)
new: 36 main verifyInfraCopy cmd/gc/infra_class_migrate.go
regressed: 36 sling finalizeInStore internal/sling/sling_core.go (baseline 31)
regressed: 35 api (*Server).createProviderSession internal/api/handler_session_create.go (baseline 34)
regressed: 35 config resolvedChainToSpec internal/config/resolve.go (baseline 31)
regressed: 35 main (*CityRuntime).emitDueComputeFacts cmd/gc/usage_compute.go (baseline 27)
new: 35 main doStorageSplit cmd/gc/cmd_storage_split.go
regressed: 35 main healStatePatchWithRollbackInfo cmd/gc/session_reconcile.go (baseline 32)
new: 35 main startBeadsLifecycleResolvingCityDatabase cmd/gc/beads_provider_lifecycle.go
regressed: 35 tmux buildProcessKillPlan internal/runtime/tmux/tmux.go (baseline 31)
new: 34 k8s buildPod internal/runtime/k8s/pod.go
new: 34 main (*danglingBlockingEdgesCheck).collect cmd/gc/doctor_cross_store.go
regressed: 34 main bdRigQualifiedMetadataRefusal cmd/gc/cmd_bd.go (baseline 31)
regressed: 34 main classRoutedHookClaimOps cmd/gc/claim_class_route.go (baseline 23)
regressed: 34 main cmdSlingWithJSON cmd/gc/cmd_sling.go (baseline 24)
regressed: 34 main commitStartResultTraced cmd/gc/session_lifecycle_parallel.go (baseline 24)
new: 34 main initAndHookDirResolvingDatabase cmd/gc/beads_provider_lifecycle.go
regressed: 34 main mergeScaleCheckDemand cmd/gc/build_desired_state.go (baseline 31)
new: 34 main parkSeats cmd/gc/seat_parked.go
new: 34 tmux closeClaudeBackgroundShells internal/runtime/tmux/claude_background_stop.go
regressed: 33 formula CompileExpansionFragment internal/formula/fragment.go (baseline 32)
regressed: 33 tmux (*tmuxFetcher).FetchState internal/runtime/tmux/state_cache.go (baseline 26)
new: 33 workladder (Policy).rateLimit internal/workladder/ratelimit.go
regressed: 32 api (*Server).streamSessionTranscriptLogRawHuma internal/api/handler_session_stream.go (baseline 31)
regressed: 32 dispatch runRalphCheck internal/dispatch/ralph.go (baseline 31)
regressed: 32 doctor (*OrderFiringCurrentCheck).run internal/doctor/checks_order_firing.go (baseline 31)
regressed: 32 main (*doltDriftCheck).Run cmd/gc/cmd_doctor_drift.go (baseline 23)
new: 32 main (*reverseRun).recopyRows cmd/gc/storage_reverse.go
regressed: 32 main dryRunSingle cmd/gc/cmd_sling.go (baseline 26)
new: 32 main executePreparedStartWaveForCity cmd/gc/session_lifecycle_parallel.go
regressed: 32 opjournal (*ConversationLane).Pass internal/opjournal/lane.go (baseline 24)
regressed: 32 workspacesvc (*Manager).Reload internal/workspacesvc/manager.go (baseline 24)
regressed: 31 api (*Server).execSling internal/api/handler_sling.go (baseline 29)
regressed: 31 beads OpenSQLiteStore internal/beads/sqlite_store.go (baseline 30)
new: 31 hooks normalizeHookSource internal/hooks/hooks.go
regressed: 31 main parseBdByIDUpdateArgs cmd/gc/cmd_bd_by_id.go (baseline 30)
new: 31 main planRigImport cmd/gc/rig_import_plan.go
regressed: 31 main prepareCityForSupervisor cmd/gc/cmd_supervisor.go (baseline 29)
regressed: 31 main startManagedDoltProcessWithOptions cmd/gc/dolt_start_managed.go (baseline 30)
regressed: 30 api (*Server).streamSessionTranscriptLogStructuredHuma internal/api/handler_session_stream.go (baseline 29)
new: 30 main (*sessionCircuitBreaker).restoreEntrySnapshot cmd/gc/session_circuit_breaker.go
regressed: 30 main registerCityWithSupervisorNamed cmd/gc/cmd_supervisor_city.go (baseline 27)
regressed: 30 main runNudgeBackstop cmd/gc/nudge_backstop.go (baseline 21)
new: 30 main storageBootGateWith cmd/gc/storage_boot.go
new: 30 opjournal (*rulesPlan).planNowInterrupt internal/opjournal/lane_now.go
regressed: 30 sessionlog ReadCodexFile internal/sessionlog/codex_reader.go (baseline 23)
new: 29 main censusRig cmd/gc/rig_import_census.go
regressed: 29 main collectAssignedWorkBeadsWithStores cmd/gc/build_desired_state.go (baseline 27)
regressed: 29 main commitAsyncStartResultWithContext cmd/gc/session_lifecycle_parallel.go (baseline 23)
regressed: 29 main doSessionWake cmd/gc/cmd_session_wake.go (baseline 27)
new: 29 main doStorageSnapshot cmd/gc/storage_snapshot.go
regressed: 29 main finalizeInit cmd/gc/init_provider_readiness.go (baseline 28)
new: 29 main fixDanglingEdge cmd/gc/doctor_cross_store.go
new: 29 main prepareInfraDestination cmd/gc/infra_class_migrate.go
new: 29 main readInfraCopyManifestRecordAt cmd/gc/infra_copy_manifest.go
new: 29 main restorePreWakeStateWithIdentity cmd/gc/session_lifecycle_parallel.go
new: 29 main rigImportVerify cmd/gc/rig_import.go
new: 28 contract resolveDoltConnectionTarget internal/beads/contract/connection.go
regressed: 28 main (*routeRecoveryLane).backstopLeg cmd/gc/route_recovery_lane.go (baseline 22)
new: 28 main deliverSessionNudgeLegacy cmd/gc/cmd_nudge.go
regressed: 28 main handleControllerConn cmd/gc/controller.go (baseline 21)
new: 28 main rigImportReprove cmd/gc/rig_import.go
regressed: 28 session (*Manager).Suspend internal/session/manager.go (baseline 24)
regressed: 28 tmux launchOrchestration internal/runtime/tmux/adapter.go (baseline 23)
regressed: 27 coordclass classifyFields internal/coordclass/classify.go (baseline 23)
regressed: 27 dispatch walkSourceBeadChain internal/dispatch/runtime.go (baseline 26)
new: 27 main (*reverseRun).recopyAfterClear cmd/gc/storage_reverse.go
regressed: 27 main armClose cmd/gc/reconcile_arms_close.go (baseline 23)
regressed: 27 main chooseManagedDoltPort cmd/gc/dolt_port_selection.go (baseline 26)
regressed: 27 opjournal (*ConversationLane).settle internal/opjournal/lane_done.go (baseline 23)
new: 27 runtime (FullFake).HealProgramCapture internal/runtime/fake_program_status.go
regressed: 27 worker (*SessionHandle).State internal/worker/handle_lifecycle.go (baseline 26)
regressed: 27 workladder DecodeLadder internal/workladder/codec.go (baseline 21)
new: 26 bdflags ParseArgs internal/bdflags/commands.go
new: 26 beads (*CachingStore).cachedReadyJudgment internal/beads/caching_store_handles.go
new: 26 config deepMergeProvider internal/config/compose.go
new: 26 main (*conversationLaneWorker).await cmd/gc/conversation_lane_worker.go
regressed: 26 main (*runtimeInventoryLane).readIdentities cmd/gc/runtime_inventory_lane.go (baseline 25)
regressed: 26 main claimFirstReadyHookAssignment cmd/gc/cmd_hook_claim.go (baseline 21)
regressed: 26 main computePoolTriggerBindingPatch cmd/gc/build_desired_state.go (baseline 25)
regressed: 26 main doConfigShow cmd/gc/cmd_config.go (baseline 25)
new: 26 main infraSourceEdgePayloadRefusal cmd/gc/infra_class_migrate.go
new: 26 main newStorageMigrateCmd cmd/gc/cmd_storage.go
new: 26 main openReverseTarget cmd/gc/storage_reverse_copy.go
regressed: 26 main sweepProcessTableOrphans cmd/gc/session_beads.go (baseline 23)
regressed: 26 opjournal (*ConversationLane).reconcile internal/opjournal/lane_done.go (baseline 23)
regressed: 26 runtimecapability Run internal/runtime/runtimecapability/runner.go (baseline 21)
new: 25 api (*Server).resolveRefByPrefix internal/api/handler_beads.go
regressed: 25 api (*Server).streamSessionTranscriptLogHuma internal/api/handler_session_stream.go (baseline 24)
regressed: 25 api (*SupervisorMux).streamGlobalEvents internal/api/huma_handlers_supervisor.go (baseline 24)
new: 25 dispatch processWorkflowFinalize internal/dispatch/runtime.go
regressed: 25 dispatch spawnNextAttempt internal/dispatch/control.go (baseline 24)
regressed: 25 main (*CityRuntime).beadReconcileTick cmd/gc/city_runtime.go (baseline 24)
new: 25 main (*bdInventoryCheck).Run cmd/gc/doctor_bd_inventory.go
new: 25 main claimFirstEligibleHookCandidate cmd/gc/cmd_hook_claim.go
new: 25 main dispatchReadyWaitNudgesWithSnapshot cmd/gc/cmd_wait.go
new: 25 main doStorageAbandonRigStore cmd/gc/rig_import.go
new: 25 main doStorageSplitAbandon cmd/gc/cmd_storage_split.go
new: 25 main k8sSessionStoreIdentityEnv cmd/gc/bd_env.go
new: 25 main reverseCopyInto cmd/gc/storage_reverse_copy.go
regressed: 25 main v2ClassStoreCapabilities cmd/gc/city_runtime_v2.go (baseline 24)
new: 25 programstatus (*machine).step internal/runtime/programstatus/scanner.go
regressed: 25 session lookupConfiguredNamedSession internal/session/named_config.go (baseline 21)
regressed: 24 api (*Server).streamSessionPeekStructuredHuma internal/api/handler_session_stream.go (baseline 23)
regressed: 24 beads sqliteListSQL internal/beads/sqlite_store.go (baseline 22)
new: 24 exec inventoryEntry internal/runtime/exec/inventory.go
new: 24 main (*ledgerFeed).refreshRows cmd/gc/ledger_feed.go
new: 24 main (*reverseRun).clearRigRowsFromBinding cmd/gc/storage_reverse.go
new: 24 main (*sessionReconcilerDoctorCheck).Run cmd/gc/reconcile_mode.go
regressed: 24 main (*tx).decide cmd/gc/reconcile_effect_tx.go (baseline 23)
regressed: 24 main cmdOrderSweepTrackingWithOptions cmd/gc/cmd_order.go (baseline 20)
new: 24 main cmdSessionSubmit cmd/gc/cmd_session.go
regressed: 24 main doStartWithNameOverrideJSON cmd/gc/cmd_start.go (baseline 23)
new: 24 main mergeCollectedDemand cmd/gc/build_desired_state.go
new: 24 main normalizeCanonicalBdScopeFilesResolvingCityDatabase cmd/gc/beads_provider_lifecycle.go
regressed: 24 main readTraceRecordsFile cmd/gc/session_reconciler_trace_store.go (baseline 20)
new: 24 main resolveBdSplitCommand cmd/gc/bd_split_allowlist.go
new: 24 materialize (MCPProjection).applyWithStderr internal/materialize/mcp_project.go
new: 24 nudgequeue JudgeStartupTurns internal/nudgequeue/startup.go
regressed: 24 worker (*SessionHandle).Nudge internal/worker/handle_lifecycle.go (baseline 21)
new: 23 herdr (*client).deliverStartupTurn internal/runtime/herdr/client.go
new: 23 main bdReadyInternalExclusions cmd/gc/bd_ready_internal.go
regressed: 23 main commitStartFailure cmd/gc/session_lifecycle_parallel.go (baseline 22)
regressed: 23 main dispatchQueuedNudges cmd/gc/nudge_dispatcher.go (baseline 22)
new: 23 main judgeSplit cmd/gc/cmd_storage_split.go
regressed: 23 main newAwakeInputFromSnapshot cmd/gc/compute_awake_bridge.go (baseline 22)
new: 23 main prepareStartCandidateForCity cmd/gc/session_lifecycle_parallel.go
regressed: 23 main resolvedRuntimeCityDoltTargetContext cmd/gc/bd_env.go (baseline 22)
new: 23 main reverseVerify cmd/gc/storage_reverse_copy.go
new: 23 main selectOrPlanPoolSessionBeadAvoiding cmd/gc/build_desired_state.go
new: 23 main startLaunch cmd/gc/reconcile_effect_launch.go
new: 23 main verifyRunMapDirNotWritableByOthers cmd/gc/cmd_hook_claim_runmap_dir_windows.go
new: 23 main writeHookClaimWorkResultForBead cmd/gc/cmd_hook_claim.go
regressed: 23 opjournal (*ConversationLane).writeDone internal/opjournal/lane_done.go (baseline 20)
regressed: 23 processenv ProviderProcessPassthroughEnv internal/processenv/provider.go (baseline 22)
new: 23 programstatus ParseBody internal/runtime/programstatus/parse.go
regressed: 23 rig Provision internal/rig/provision.go (baseline 20)
regressed: 23 session (*Store).CommitClose internal/session/store.go (baseline 21)
new: 23 sling checkBatchNoMoleculeChildren internal/sling/sling_attachment.go
new: 23 storeref (Stores).planWorkFederation internal/storeref/stores_plan.go
new: 22 acp (*Provider).Stop internal/runtime/acp/acp.go
regressed: 22 api apiErrorFromResponse internal/api/client.go (baseline 21)
new: 22 doctor (*ProgramCaptureCheck).Run internal/doctor/checks_program_capture.go
new: 22 events readFilteredTrackedContext internal/events/reader_context.go
regressed: 22 exec (*Provider).startStartupWatch internal/runtime/exec/exec.go (baseline 21)
new: 22 genshell Parse internal/genshell/genshell.go
new: 22 herdr (*Provider).terminateSessionOrphans internal/runtime/herdr/pane_close_windows.go
new: 22 k8s buildPodRigProjection internal/runtime/k8s/provider.go
new: 22 main (*conversationLaneWorker).nextDelay cmd/gc/conversation_lane_worker.go
new: 22 main (*laneTurnObserver).writeOnce cmd/gc/conversation_lane_turns.go
new: 22 main (*memoryOrderDispatcher).fireCandidate cmd/gc/order_dispatch.go
new: 22 main bestStoreWithWork cmd/gc/hook_cross_store.go
new: 22 main closeWorkStep cmd/gc/reconcile_effect_close.go
new: 22 main collectExpiredBeadClosureStatus cmd/gc/wisp_gc.go
regressed: 22 main computeNamedSessionDemandOn cmd/gc/build_desired_state.go (baseline 21)
new: 22 main dryRunBatch cmd/gc/cmd_sling.go
new: 22 main judgeBdCreateGraph cmd/gc/bd_split_graph_judge.go
regressed: 22 main openStoreResultAtForCityScoped cmd/gc/main.go (baseline 21)
regressed: 22 main relaunchAgentForLaunchDrift cmd/gc/session_reconciler.go (baseline 21)
regressed: 22 main supervisorStatusWithOptions cmd/gc/cmd_supervisor.go (baseline 21)
new: 22 main takeStorageSnapshot cmd/gc/storage_snapshot.go
regressed: 22 opjournal (*takePlan).formBatch internal/opjournal/lane_plan.go (baseline 20)
new: 22 opjournal planTake internal/opjournal/lane_plan.go
regressed: 22 opjournal validateRequestShape internal/opjournal/request.go (baseline 20)
new: 22 proctable treeChildren internal/runtime/proctable/kill_windows.go
new: 22 programstatus Decode internal/runtime/programstatus/codec.go
new: 22 subprocess (*Provider).Start internal/runtime/subprocess/subprocess.go
new: 22 tmux authBannerRegion internal/runtime/tmux/tmux.go
regressed: 21 api (*Server).agentByName internal/api/huma_handlers_agents.go (baseline 20)
regressed: 21 api humaSessionManagerError internal/api/huma_handlers_sessions.go (baseline 20)
new: 21 beads (*BdStore).ChildrenOfAny internal/beads/children_batch.go
regressed: 21 config ValidateDurations internal/config/validate_durations.go (baseline 20)
new: 21 genshell runXargs internal/genshell/shims.go
new: 21 main (*controllerState).ConditionalWritesStatus cmd/gc/api_state_conditional_writes.go
new: 21 main (*ladderPass).commit cmd/gc/work_ladder_lane.go
new: 21 main (*splitRun).finish cmd/gc/cmd_storage_split.go
new: 21 main (*storageSplitCheck).split cmd/gc/doctor_storage_split.go
new: 21 main bdAssigneeShapeRefusal cmd/gc/bd_assignee_shape.go
new: 21 main bindPoolSessionTriggerBead cmd/gc/build_desired_state.go
new: 21 main doStorageSplitPreflight cmd/gc/storage_preflight_split.go
new: 21 main importInfraSnapshot cmd/gc/infra_class_migrate.go
new: 21 main infraMigrationOperatorAdvice cmd/gc/infra_class_migrate.go
new: 21 main installSnapshotBinding cmd/gc/storage_snapshot_restore.go
new: 21 main rigClearChunks cmd/gc/rig_import.go
new: 21 main stopCityWithoutControllerForStop cmd/gc/cmd_stop.go
new: 21 main tryHookClaim cmd/gc/cmd_hook_claim.go
new: 21 readywork (*crossStore).blockedRows internal/readywork/crossstore.go
new: 21 tmux (*Provider).DisarmProgramCaptures internal/runtime/tmux/program_capture_heal.go
new: 21 tmux stripDimText internal/runtime/tmux/composer_clear.go
new: 20 api writeSessionManagerError internal/api/handler_session_errors.go
new: 20 beads (*BdStore).fetchViaBDList internal/beads/bdstore.go
new: 20 beads (*CachingStore).updateEventDepsLocked internal/beads/caching_store_events.go
new: 20 dispatch drainProjectedBlockerIDs internal/dispatch/drain.go
new: 20 doctor (*NudgeUnconfirmedCheck).Run internal/doctor/checks_nudge_unconfirmed.go
new: 20 formula (*Parser).resolve internal/formula/parser.go
new: 20 main (*conversationLaneExec).look cmd/gc/conversation_lane_exec.go
new: 20 main (*ladderPass).act cmd/gc/work_ladder_lane.go
new: 20 main (*nativeBdProvider).lifecycle cmd/gc/provider_owned_native_windows.go
new: 20 main (*opSweeper).sweep cmd/gc/op_sweep.go
new: 20 main closeAbandonedRootCandidatesMode cmd/gc/wisp_gc.go
new: 20 main cmdNudgeStatus cmd/gc/cmd_nudge.go
new: 20 main cmdWaitSetStateResult cmd/gc/cmd_wait.go
new: 20 main deliverMailNotifyLegacy cmd/gc/cmd_nudge.go
new: 20 main detachInfraClearedRow cmd/gc/infra_class_clear.go
new: 20 main escalateWedgedDrainAckStopPending cmd/gc/drain_ack_escalation.go
new: 20 main judgeBdImport cmd/gc/bd_split_judges.go
new: 20 main preassignHookContinuationGroup cmd/gc/cmd_hook_claim.go
new: 20 main purgeExpiredBeadClosuresWith cmd/gc/wisp_gc.go
new: 20 main recoverRunningPendingCreate cmd/gc/session_lifecycle_parallel.go
new: 20 main resolveProjectedMCPForTarget cmd/gc/mcp_integration.go
new: 20 main worktreeSpecForBead cmd/gc/pool_desired_state.go
new: 20 opjournal (RuntimeRow).validateShape internal/opjournal/runtime_row.go
new: 20 processgroup StartCommand internal/processgroup/processgroup_windows.go
new: 20 session (*Manager).killOrphanPass internal/session/manager.go
new: 20 session (*Manager).transcriptPathClassified internal/session/chat.go
new: 20 session checkElevatedSessions internal/session/elevation_windows.go
new: 20 tmux readCodexSubmitRecord internal/runtime/tmux/submit_turn_guard.go
make: *** [Makefile:227: complexity-check] Error 1
```

Command make complexity-diff (complexity-diff), exit 0:

```text
complexity: diff against 3092f07e674aac477a2a8f17614f81bf8a6060cc
improved: 8 api (*Server).tryFullWorkflowSQL internal/api/convoy_sql.go (base 24)
```

Complexity is scored by zero growth against the pinned base and the actual diff lines, never the advisory exit0 alone. No new/regressed/deleted diff row, no extracted threshold offender or out-of-scan function.

- Existing AC test `TestTryFullWorkflowSQLSurfacesDirectEndpointFailureBesideProxiedLocal`: PASS in unit and integration-packages, package-bound logs retained in acceptance-phase-proof.json.
- Existing AC test `TestTryFullWorkflowSQLTreatsProxiedLocalScopesAsNoSQLStores`: PASS in unit and integration-packages, package-bound logs retained in acceptance-phase-proof.json.
- Existing AC test `TestWorkflowGetDoesNotProbeARefusedGraphBinding`: PASS in unit and integration-packages, package-bound logs retained in acceptance-phase-proof.json.
- Existing AC test `TestWorkflowGetReadsGraphNamespaceRootFromTheBindingOnly`: PASS in unit and integration-packages, package-bound logs retained in acceptance-phase-proof.json.
- Existing AC test `TestWorkflowGetServesTheBindingCopyOverAWorkStoreTwin`: PASS in unit and integration-packages, package-bound logs retained in acceptance-phase-proof.json.
- Existing AC test `TestWorkflowGetSweepsWorkStoresWhenTheBindingMissesAGraphNamespaceID`: PASS in unit and integration-packages, package-bound logs retained in acceptance-phase-proof.json.
dashboard_lane: make dashboard-check with remote/no-fallback build flags, exit0, plus git diff --exit-code; the frontend typecheck/Vitest/build/drift targets are retained in dashboard stdout/stderr.
manual_preview: make dashboard-build-npm, then npm run preview bound to loopback; HTML and referenced assets HTTP200, captured preview process group stopped. {"assets": [{"bytes": 613641, "path": "/assets/index-CkThTb79.js", "sha256": "f56e70d7a1a6c1e4b893043940a86c0810ae04a9379fc51f14c879c0a09d0005", "status": 200}, {"bytes": 34974, "path": "/assets/index-3CR_Qhva.css", "sha256": "913b5b4efd8b44cc8899cca60dd026c3a9ed6d4a96554c00d8da07a8e63928d9", "status": 200}], "captured_pgid": 267928, "captured_pid": 267928, "html_sha256": "ed21a62e4fc549392a0d165ac101b63708445307a9189ae1a989af0438221cc1", "html_status": 200, "port": 36847, "preview_process_stopped": true}
failure_attribution: none; no runtime failure rerun or attributed
waiver_ref: none; Gas City has no waiver path

## Required CI accounting

ci_required_closure: actual ci_required_triggers.py /var/tmp/gc-gate-ga-0qrx9a5w-20261207.lfb1f_1f/merge 3092f07e674aac477a2a8f17614f81bf8a6060cc 681fbf04410fa41499b0a2738474e059ecf37f6d fork; exit0 after suite; merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs. Full output ci-required-closure.txt; aggregators take no status.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Actual workflow Python command with pull_request/quad341 inputs, exit0, retained output. |
| changes | LOCAL-PASS | Actual closure/path-filter tool, exit0. |
| credential-provider-windows | NOT-TRIGGERED | Tool false path-filter row; dedicated reach helper0/no output. |
| pack-gate | NOT-TRIGGERED | Tool false path-filter row. |
| windows-lane | LOCAL-PASS | All four exact Windows/Darwin compile command groups, unchanged job/step env, exit0; script/steps/output retained. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual runner policy selects Windows; compile/vet are not native tests. |
windows_reach: [[], []]. Actual native allowlists plus explicit herdr package expanded under Windows amd64 CGO0, default/integration; closures0. Required Windows vet supplements: none needed, no changed input.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)
ci-runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=0 run_start_load=14.77 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.07 wait_max_load=15.07 wait_mean_load=14.97 wait_readings=3 read_errors=0
ci-windows-compile: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.76 run_max_load=17.35 run_mean_load=16.43 run_readings=7 wait_first_load=14.76 wait_max_load=14.76 wait_mean_load=14.76 wait_readings=1 read_errors=0
integration-packages //cmd/gc:gc_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=150 wait_timed_out=0 run_start_load=13.96 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=18.27 wait_max_load=18.27 wait_mean_load=16.09 wait_readings=6 read_errors=0
split-strict //cmd/gc:gc_split_strict_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.54 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.54 wait_max_load=13.54 wait_mean_load=13.54 wait_readings=1 read_errors=0
split-strict //internal/api:api_split_strict_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.45 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.45 wait_max_load=14.45 wait_mean_load=14.45 wait_readings=1 read_errors=0
unit //cmd/gc:gc_sim_exec_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.45 run_max_load=14.76 run_mean_load=14.52 run_readings=2 wait_first_load=14.45 wait_max_load=14.45 wait_mean_load=14.45 wait_readings=1 read_errors=0
unit //cmd/gc:gc_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.73 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.73 wait_max_load=13.73 wait_mean_load=13.73 wait_readings=1 read_errors=0
unit //internal/api:api_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.78 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.78 wait_max_load=13.78 wait_mean_load=13.78 wait_readings=1 read_errors=0
native-floor cmd/gc: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.78 run_max_load=14.69 run_mean_load=14.05 run_readings=2 wait_first_load=13.78 wait_max_load=13.78 wait_mean_load=13.78 wait_readings=1 read_errors=0

Publication: isolated deploy/ga-0qrx9a5w-gate at the exact reviewed source; add only this record with active hooks. Guard ancestry, reviewed SHA, record fit and safe push through gate-publish.sh. Verify own PR head before base-repo success clearance, then SHA-pinned peek-verified merge-request to mayor for MPR. Never push provenance branch, rebase, force-push or merge.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0qrx9a5w.c3/evidence
