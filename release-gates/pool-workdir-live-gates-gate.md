# Per-instance pool work directories at live validation gates

**Verdict:** **PASS**

Date: 2026-12-07. Deploy `ga-3uhp3r9u`; build `ga-by9x2k.1`; review `ga-3gqgizkd`; architecture ruling ga-by9x2k.
This authorizes PR-open. Merge still requires CI / required and every deferred job green on the exact published head.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-3gqgizkd records PASS at the resolved reviewed source. Pin verified; no carryover, reviewer-added commit or unresolved HIGH. |
| 2 | Acceptance criteria met | PASS | Eight required pack/fixture migrations; all three shipped-pack scan roots and four must-cover agents; six activation/edit gates. Sixteen owned tests plus tutorial/fixture execution individually verified below. config.Load remains unchanged. |
| 3 | Tests pass | PASS | 163788 PASS / 0 FAIL / 624 SKIP; five fresh full phases, required split-strict, native floor, all fast checks, SKIP controls and CI leaf accounting. |
| 4 | No open HIGH findings | PASS | Latest reviewer PASS; remaining observations are the disclosed nonblocking boundaries below. |
| 5 | Final branch clean | PASS | Clean tested merge; publication requires exactly one record-only child of the reviewed source and a clean final branch before push. |
| 6 | Merge state recorded; build/vet pass | PASS | Canonical clean merge matches independent merge-tree. Whole-tree remote Bazel build and nogo/vet exit0 in c6. |
| 7 | One feature theme | PASS | Three related build/rework commits, 34 files: pool work-directory isolation and atomic migration/coverage. No independent feature or internal-doc contamination. |

## Source and merge evidence

deploy_mode: remote
base_ref: origin/main
reviewed_commit: 014e29e0429a6345fb0b4992095e748165dbe077
gate_head: 014e29e0429a6345fb0b4992095e748165dbe077
gate_base: 2c7e90be168d08284933f302d5369596c78c6a5e
gate_base_kind: current-tip
merge_state: clean (origin/main@2c7e90be168d08284933f302d5369596c78c6a5e)
merge_commit_tested: c5464eb83b5116a333f0b7a7216587958b4cc54f
merge_tree_tested: 6c957324385bf3aa430ce74c3b649af8ba188a11
merge_validation: MPR checks the actual merge result and pins approval to the exact cleared PR head. A later base is not covered by this frozen merge proof.
preflight: commit-to-PR query empty. Aging check clean18d; round-cap proceed1; deploy-ref interlock0. Remote mode from GitHub URL shape; gh auth verified. Push dry-run origin failed by exit status, selecting configured fork; no builder branch is a push target.
build_vet: `bazel build --config=remote-exec --noremote_local_fallback //...`, then same whole-tree build with `--keep_going --output_groups=nogo_fix`; exit0/0. Scratch RBE config installed before invocation. Exact argv c6-commands.sh, logs c6 and c6-final-output.txt. Scratch merge hooks disabled; durable record commit runs active hooks.

## Acceptance and migration

The four migrated agents are contrib/k8s coder and hyperscale worker, lifecycle polecat, swarm coder. Their work_dir templates use AgentBase and Rig where rig-scoped. The four required fixture sites are writeE2EAgentSections, writeGasTownAgentFiles, setupReviewFormulaCity and TestGastown_Reconciler_PoolScaling. Five txtar fixtures, startup fixtures and the troubleshooting example are also migrated. TestShippedPacksIsolatePoolWorkDirs scans examples/, contrib/ and internal/bootstrap/packs/ and requires the four named agents to be reached.

The six live boundaries are gc start (stderr/exit1), supervisor preparation (validating_pool_workdir_isolation step), hot reload (failWithWarnings retaining previous cfg), gc doctor (StatusError), API config validation (valid=false/errors) and configedit validateForEdit (ErrValidation before writes). No internal/config file changes; config.Load remains usable for inspection. The reviewed schema2 validateLocalDiscoveredAgent deviation is retained: its accepted create/update fields cannot express pool signals.

Operator migration: expanded-identity agents with an explicit pool signal must resolve distinct work directories. Shipped packs are migrated; user-authored pools with shared/unset work_dir need an instance-dependent template. No exemption is added. These surfaces are one atomic change so validation cannot land ahead of the shipped migration.

- `cmd/gc TestCityRuntimePublishesPoolDeathHandlersAtStartAndReload`: PASS; phases unit, integration-packages.
- `cmd/gc TestCityRuntimeReloadRejectsPooledAgentWithSharedWorkDir`: PASS; phases unit, integration-packages.
- `cmd/gc TestPrepareCityForSupervisorRejectsPooledAgentWithSharedWorkDir`: PASS; phases unit, integration-packages.
- `cmd/gc TestStartRejectsPooledAgentWithSharedWorkDir`: PASS; phases unit, integration-packages.
- `cmd/gc TestStartStandaloneHoldsAParkedSeat`: PASS; phases unit, integration-packages.
- `cmd/gc TestStartStandalone_OrphanReleaseCallSite_RetainsLiveAndWakeProtectedWork`: PASS; phases unit, integration-packages.
- `cmd/gc TestStartStandalone_ReadsWorkThroughTheCityWorkStore`: PASS; phases unit, integration-packages.
- `internal/api TestHandleConfigValidate_PooledAgentSharedWorkDir`: PASS; phases unit, integration-packages.
- `internal/configedit TestCreateAgentLegacyAcceptsPooledAgentWithPerInstanceWorkDir`: PASS; phases unit.
- `internal/configedit TestCreateAgentLegacyRejectsPooledAgentWithSharedWorkDir`: PASS; phases unit.
- `internal/doctor TestConfigValidCheck_PooledAgentPerInstanceWorkDir`: PASS; phases unit.
- `internal/doctor TestConfigValidCheck_PooledAgentSharedWorkDir`: PASS; phases unit.
- `test/integration TestE2E_Pool_SharedDir`: PASS; phases integration-full.
- `test/integration TestE2E_Pool_WithDir`: PASS; phases integration-full.
- `test/integration TestGastown_Reconciler_PoolScaling`: PASS; phases integration-full.
- `test/packlint TestShippedPacksIsolatePoolWorkDirs`: PASS; phases unit.

diff_tests_executed: 16 owned tests; 24 raw package-bound full-run phase proofs. Every owned test has a literal PASS; no owned test/subtest SKIP/FAIL or missing name. Expected integration-tagged tests run in integration-full. Independent tutorial and table/subtest coverage is retained in acceptance-extra-proof.json. By-name reader: final-by-name.txt. No Windows-only owned test.

## Full criterion 3

test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-3uhp3r9u GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-gate-ga-3uhp3r9u-20261207.1bwpevks/merge --base 2c7e90be168d08284933f302d5369596c78c6a5e --bead-json /var/tmp/gc-gate-ga-3uhp3r9u-20261207.1bwpevks/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-3uhp3r9u.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-3uhp3r9u.c3/evidence`
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"FAIL": 0, "PASS": 163788, "SKIP": 624}
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-3uhp3r9u/gate-20261207.2mz54h1_/c3/evidence/remote/logs
canonical_run_retained: /var/tmp/gc-heavy-gate/runs/ga-3uhp3r9u.c3
evidence_archive: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-3uhp3r9u/gate-20261207.2mz54h1_
Whole unit/policy/generated, acceptance TierA, integration-packages, full integration minus separately measured latency names, then the latency lane. Native floor and base controls supplement this complete run. No hand-picked package/name subset replaces the suite.

| Phase | Results | Fresh remote | Cache credited | Retries | Window valid |
|---|---:|---:|---:|---:|---|
| unit | 434 | 434 | 0 | 0 | True |
| acceptance | 25 | 25 | 0 | 0 | True |
| integration-packages | 87 | 87 | 0 | 0 | True |
| integration-full | 17 | 17 | 0 | 0 | True |
| integration-latency | 1 | 1 | 0 | 0 | True |

test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 434, "results": 434, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 50.61970901489258, "waited_seconds": 0.001}
farm_test_seconds: 15633.66
heavy_mode: none (classifier exit0 before launch).
delta_gate: shadow; actual scope full-suite; no hand narrowing.
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1719.992, "ok": true, "owed": true, "reason": "the change touches cmd/gc/city_runtime_test.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
The split-strict workflow verdict passed; expected baseline diagnostic FAIL lines are accounted separately from ordinary runtime failures.
owned_topup: []
floor_topup: complete; 14 commands all exit0. Full commands/logs/remaining skip reasons in remote/floor-topup.json and floor-logs. Remote-slot disposition {"outcome": "released", "released": true}.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 8.71
run_max_load: 10.21
run_mean_load: 9.6
run_readings: 6
floor_load: {"read_errors": 0, "run_max_load": 10.21, "run_mean_load": 9.6, "run_readings": 6, "run_start_load": 8.71, "threshold": 15, "wait_first_load": 8.71, "wait_max_load": 8.71, "wait_mean_load": 8.71, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 67.142, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=55.34 load5=71.30 load15=38.73 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=10s load1=46.90 load5=68.97 load15=38.32 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=7 max_load1=46.90 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 29.32 62.12 37.16 5/961 55466"], "window": {"max_load1": "46.90", "over_threshold": 0, "readings": 7, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
Environment: rootless Podman socket ping200; paired Ryuk opt-outs; no repository-pinned container image. Pinned bd1.3.4 provenance and wrapper PASS-THROUGH disclosures retained. Remote execution and native runner environments are recorded separately; temporary views are not called scrubbed. Native TMPDIR is disk-backed /var/tmp; shared GOCACHE untouched.

## Fast lanes and SKIP integrity

policy_lane: PASS; pinned format, whole-tree nogo and all documented shell guards through gate-base.sh at frozen base. Exact argv/exits/timings in fast-results.json and policy.sh.
drift_lane: PASS; make bazel-sync then git diff --exit-code in its own fresh tree, zero tracked drift. All five isolated fast views passed before suite/runtime launch: format, policy, drift, dashboard-check and dashboard-build-npm/manual preview. Preview served HTML and assets HTTP200; captured process group stopped and port closure checked. Receipts preview-result.json and preview logs.
skip_inventory: runner remote/skip-inventory.json plus native floor inventory.
skip_justification: 880 raw events, 492 unique skipped names, 425 conservative source sites all UNCHANGED, zero unresolved. 1188 raw artifacts independently hash/size verified; normalized logs equal raw bytes minus documented byte0x16. Every skip's reason/site is retained in skip-source-audit.json. Full changed shared/helper entries:

- SHARED-HUNKS cmd/gc/claim_loop_guard_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
- SHARED-HUNKS cmd/gc/script_resolve_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
- SHARED-HUNKS test/integration/e2e_helpers_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
- SHARED-HUNKS test/integration/e2e_pool_test.go: 3  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
- SHARED-HUNKS test/integration/gastown_helpers_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
- SHARED-HUNKS test/integration/review_formula_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
- SHARED-HUNKS test/packlint/pool_workdir_isolation_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)

All 52 relevant test-binary/tag import closures succeeded. Reach of any shared package triggers same-context frozen-base controls; no unchecked closure is accepted. 6 runtime/compare pairs all exit0; all 518 examined skips are pre-existing with the same reason, zero new/reason-changed/diff-owned/no-reason/unjudged. Unreachable contexts and platform/environment/static reasons are retained, not counted as executed tests. Comparison notes below are verbatim.

- `integration-full //test/integration:integration_test`: command0 / compare-skips0; 0-integration-full-integration_test.base.log.
  COMPARE-SUMMARY head_skips=14 judged=14 pre-existing=14 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- `integration-packages //cmd/gc:gc_test`: command0 / compare-skips0; 1-integration-packages-gc_test.base.log.
  COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a03, head rbe-a09)
  COMPARE-SUMMARY head_skips=74 judged=74 pre-existing=74 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- `split-strict //cmd/gc:gc_split_strict_test`: command0 / compare-skips0; 2-split-strict-gc_split_strict_test.base.log.
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- `unit //cmd/gc:gc_sim_exec_test`: command0 / compare-skips0; 3-unit-gc_sim_exec_test.base.log.
  COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- `unit //cmd/gc:gc_test`: command0 / compare-skips0; 4-unit-gc_test.base.log.
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- `native-floor cmd/gc`: command0 / compare-skips0; native-0.base.log.
  COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

failure_attribution: none; no runtime failure retried or attributed. Reviewer historical flake is context only: current acceptance raw log has literal TestProxiedSuspensionIsQuiescenceSuspendedRig PASS70.36s (historical-flake-current-proof.json), so no historical attribution is borrowed.
waiver_ref: none; Gas City has no waiver path.

## Required CI closure

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-gate-ga-3uhp3r9u-20261207.1bwpevks/merge 2c7e90be168d08284933f302d5369596c78c6a5e 014e29e0429a6345fb0b4992095e748165dbe077 fork`; exit0 after suite, frozen workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status. Full rows ci-required-closure.txt; Check is an aggregator, no leaf status.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact workflow Python command, pull_request/quad341 inputs, exit0; ci-runner-policy-final-output.txt. |
| changes | LOCAL-PASS | Closure tool exit0, actual path-filter rows retained. |
| credential-provider-windows | NOT-TRIGGERED | Tool row false; dedicated Windows reach helper exit0/no output. |
| pack-gate | NOT-TRIGGERED | Tool row false; no shared or relevant gastown-pack path match. |
| windows-lane | LOCAL-PASS | Four exact unchanged workflow command groups: whole-tree Windows build/test compile via exec true, tools/nogo analyzers, whole-tree Darwin build/test compile. Exit0, windows-exact.sh and ci-windows-compile-final-output.txt. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual runner-policy runner_windows output; Windows-native execution remains owed. |

windows_reach: [[], []]. Both actual Windows allowlists plus explicit herdr package, default/integration tags, Windows amd64 CGO0. Closures all exit0. Full commands/directories windows-native-reach.json. Default/integration vet supplements: not required; no changed input. Compile/vet is not native test execution. Credential reach exit0/none.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)

ci-runner-policy: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.35 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.35 wait_max_load=13.35 wait_mean_load=13.35 wait_readings=1 read_errors=0`
ci-windows-compile: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.24 run_max_load=21.14 run_mean_load=17.46 run_readings=7 wait_first_load=13.24 wait_max_load=13.24 wait_mean_load=13.24 wait_readings=1 read_errors=0`
Native base control: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.49 run_max_load=12.81 run_mean_load=12.34 run_readings=2 wait_first_load=11.49 wait_max_load=11.49 wait_mean_load=11.49 wait_readings=1 read_errors=0`

## Review boundaries and publication

Nonblocking reviewer observations are disclosed: gc config show --validate has no new gate; the documentation sentence is broader than the explicit-pool-signal predicate; TestE2E_Pool_SharedDir keeps its old name; internal/bootstrap/packs has no explicit must-cover sentinel; ga-yq48qr.1.2 overlap is for its owner to reconcile. Evidence bookkeeping correction: the initial post-suite reader expected the three integration-tagged owned tests in the default unit logs. It stopped on a missing literal line, without launching tests or changing source. go list compiled-file contexts bind those three to integration-full and the other13 to unit. The independent official reader verified all16 before this mapping correction. No test rerun was performed. Original stopped-reader logs and compiled-file contexts are retained. No source edits are made by deploy.
Mechanically named isolated deploy branch is cut at the exact reviewed source. Publication checks safe target, ancestry scope accepting this build/review lineage, reviewed source presence, gate-record size, active hooks, clean record-only child and exact remote/PR head. Canonical fresh C3 may qualify only the duplicate pre-push suite skip; all other guards run. Exact-head base-repo deploy clearance precedes peek-verified mayor handoff; MPR exclusively merges.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-3uhp3r9u.c3/evidence
