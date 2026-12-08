# Starting-city service-unavailable release gate

**Verdict:** **PASS**

Gate date: 2026-12-07. Bead `ga-dauqqtm4`; build `ga-lkcyix`; review `ga-28o2bllr`.
This gate authorizes PR-open. Merge additionally requires CI / required and every deferred job green on the published head.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Closed review ga-28o2bllr records PASS on the resolved reviewed source below; no carryover or reviewer-added commit is used. |
| 2 | Acceptance criteria met | PASS | Starting-city 503, Retry-After 5, status-bearing detail, preserved genuine 404, disjoint predicates and human wait message verified against code and six independent regressions below. |
| 3 | Tests pass | PASS | Five full-scope phases: 163773 PASS / 0 FAIL / 624 SKIP. Required split-strict workflow verdict PASS; all 14 native-floor commands exit 0. Fast lanes, owned tests, skip controls and all six CI leaves accounted for below. |
| 4 | No unresolved HIGH findings | PASS | Reviewer has no unresolved HIGH/security finding. Two nonblocking follow-ups are disclosed below. |
| 5 | Final branch is clean | PASS | Source and tested merge have clean tracked trees; deployment adds only this record. Publication verifies source ancestry, record-only child and clean final branch before push. |
| 6 | Merge state recorded; build and vet pass | PASS | Clean synthetic merge onto the frozen base; whole-tree remote Bazel build then nogo/vet exit 0, retained c6 logs. No rebase. |
| 7 | Single feature theme | PASS | Four build-tagged commits, ten source files: starting-city HTTP classification, client/events handling, regressions and resource census. Scope guard exit 0 for deploy/build IDs; no stacked PR. |

## Source and criterion 6

deploy_mode: remote
base_ref: origin/main
reviewed_commit: 2ba8dc29a181145ba6a6bcb26ca4a7557b45f966
gate_head: 2ba8dc29a181145ba6a6bcb26ca4a7557b45f966
gate_base: 657c5fa7381d2e7ddc7144d4cda5013830130e7d
gate_base_kind: current-tip
merge_state: clean (origin/main@657c5fa7381d2e7ddc7144d4cda5013830130e7d)
merge_commit_tested: ba35a8a4151b703d12bf23cc75b6c1fe464a11cd
merge_tree_tested: a0b75937464c876f27e78a05d2393cea65928404
merge_validation: MPR validates the actual merged result and pins authorization to the exact cleared PR head; this record does not promise a moving base stays clean.
preflight: target not on frozen main; commit-to-PR query empty; no existing PR to reuse.
build_vet: whole `bazel build --config=remote-exec //...` and `bazel build --config=remote-exec --keep_going --output_groups=nogo_fix //...`; exit 0. See `c6-commands.sh`, `c6-final-output.txt` and `c6/` in the archive.
hook_policy: scratch materialization disables git hooks; durable gate commit runs the active pre-commit hook.

## Acceptance and independently executed tests

Known, non-running cities with no startup error and a nonempty status other than init_failed get 503, Retry-After 5 and `city_starting:` detail on typed routes, SSE prechecks and service proxy. Unknown, stopped and failed cities retain the genuine 404. The old not-found predicate stays separate. Read-client errors tell the human to wait/retry without falling back to an unavailable store; gc events keeps its local event-log fallback.

- `cmd/gc TestShouldUseLocalCityEventsFallbackForStartingCity`: literal PASS in both unit and integration-packages, no owned SKIP/FAIL.
- `internal/api TestCityDetailPredicatesDoNotOverlap`: literal PASS in both unit and integration-packages, no owned SKIP/FAIL.
- `internal/api TestCityScopedRequestToNonStartingCityKeeps404`: literal PASS in both unit and integration-packages, no owned SKIP/FAIL.
- `internal/api TestCityScopedRequestToStartingCityReturns503`: literal PASS in both unit and integration-packages, no owned SKIP/FAIL.
- `internal/api TestClientStartingCityIsWaitMessageNotFallback`: literal PASS in both unit and integration-packages, no owned SKIP/FAIL.
- `internal/api TestSupervisorCityScopedRoute503sWhileCityStarting`: literal PASS in both unit and integration-packages, no owned SKIP/FAIL.

diff_tests_executed: 6 tests, 12 package-bound unit/integration-packages PASS proofs in `owned-phase-proof.json`; source/merge extraction agrees. No owned top-up needed.
Source audit includes middleware's second 404 path: it can fire for a starting city and now uses writeCityStarting. OpenAPI remains unchanged, with its default error response covering 503; the full API target and dashboard sync checks pass.

## Criterion 3 command and fresh execution

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"FAIL": 0, "PASS": 163773, "SKIP": 624}
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-dauqqtm4/gate-20261207.viqcevx4/c3/evidence/remote/logs
evidence_archive: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-dauqqtm4/gate-20261207.viqcevx4
canonical_run_retained: /var/tmp/gc-heavy-gate/runs/ga-dauqqtm4.c3
test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-dauqqtm4 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-gate-ga-dauqqtm4-20261207.wt88_gcd/merge --base 657c5fa7381d2e7ddc7144d4cda5013830130e7d --bead-json /var/tmp/gc-gate-ga-dauqqtm4-20261207.wt88_gcd/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-dauqqtm4.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-dauqqtm4.c3/evidence`

The runner executes whole unit/policy/generated targets, acceptance Tier A, integration-tagged package targets, full integration apart from the separately measured latency leg, then that latency leg. Each phase forces no test-result cache and no local fallback. The native floor and base SKIP controls are prescribed supplements, not replacements for whole-suite coverage. Full command flags are retained in execution.json and per-phase stdout/BEP.

| Phase | Results | Remote | Cache credited | Retries | Window valid |
|---|---:|---:|---:|---:|---|
| unit | 434 | 434 | 0 | 0 | True |
| acceptance | 25 | 25 | 0 | 0 | True |
| integration-packages | 87 | 87 | 0 | 0 | True |
| integration-full | 17 | 17 | 0 | 0 | True |
| integration-latency | 1 | 1 | 0 | 0 | True |

test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 434, "results": 434, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 50.91304016113281, "waited_seconds": 0.001}
farm_test_seconds: 15509.443
heavy_mode: none (verified classify); no heavy package is owned or reached.
delta_gate: shadow; runner selected full-suite; no narrowing claimed.
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1432.691, "ok": true, "owed": true, "reason": "the change touches cmd/gc/cmd_events.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
Split-strict's actual workflow verdict exited 0: all 30 shards reported, zero new failing tests or ratchet failures. Its recorded expected baseline diagnostic FAIL lines are separate from ordinary-suite counts, not an attributed runtime failure. Raw reports and workflow verdict script are retained.
owned_topup: []
floor_topup: complete; 14 commands exit 0; exact argv, native logs and remaining SKIPs retained in c3/evidence/remote/floor-topup.json and floor-logs. Remote admission released before floor: {"outcome": "released", "released": true}.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 14.67
run_max_load: 14.94
run_mean_load: 14.2
run_readings: 7
floor_load: {"read_errors": 0, "run_max_load": 14.94, "run_mean_load": 14.2, "run_readings": 7, "run_start_load": 14.67, "threshold": 15, "wait_first_load": 14.67, "wait_max_load": 14.67, "wait_mean_load": 14.67, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 103.132, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=79.74 load5=149.69 load15=95.43 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=30s load1=48.37 load5=135.40 load15=92.40 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=9 max_load1=48.37 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 33.53 123.43 89.78 9/905 56271"], "window": {"max_load1": "48.37", "over_threshold": 0, "readings": 9, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
Runtime setup: rootless Podman socket ping returned HTTP 200 before criterion 3; required testcontainer environment was passed. Gas City has no pinned Dolt container image in the suite. `runtime-probe.json` retains the actual probe. Farm phases use remote admission rather than a host load wait; native supplements keep the local bounded wait.
isolation: every lane went through fresh-tree/isolation tooling. The wrapper explicitly reports PASS-THROUGH for temporary views, with retained ambient-variable inventory and pinned bd v1.3.4 provenance. This is not a claim that the wrapper scrubbed the host environment. The C3 runner owns its test environment. Native temporary files use disk-backed /var/tmp; shared GOCACHE is untouched.

## Fast lanes and dashboard

All ran before criterion 3, each in its own fresh view of the same merge tree, exit 0. `fast-results.json` retains exact command argv and timestamps.

- policy_lane: pinned golangci-lint 2.14 format check; whole-tree remote nogo, release-dist-ignore, routed-test rows, split-topology rows, residency boundary, go.mod replace, core boundary, eventexport isolation and hook ownership guards.
- drift_lane: make bazel-sync followed by git diff --exit-code; no generated drift. Gazelle embed/glob warnings are retained, not hidden.
- dashboard: make dashboard-check; 30 targets, 10 tests passed, including browser coverage and generated API checks; no drift.
- preview: make dashboard-build-npm plus local npm preview; root and both JS/CSS assets returned HTTP 200. Hashes in preview-result.json. Captured process group was stopped and loopback port independently confirmed closed. Build warnings are retained.

## SKIP integrity

skip_inventory: c3/evidence/remote/skip-inventory.json and execution.json retain the runner inventory and native floor decisions; source audit covers all normalized logs including split-strict/native evidence.
skip_justification: 880 raw events, 492 unique names, 425 conservative source sites; every site unchanged, zero unresolved. All 1188 raw log/XML artifacts were size/hash checked; normalized logs match raw bytes with only the documented control-byte removal. See skip-source-audit.json.
SHARED-HUNKS: the new API test file adds startingCityInfo/newMuxListing/problemResponse/serveProblem, used only by owned tests. Conservative imported-package reach still required frozen-base controls for API and CLI consumers. All 52 successful test import-closure contexts are retained in skip-import-closures.json; no failed/unknown closure.
The following seven frozen-base controls matched all 510 reachable SKIPs. Both the runtime and compare-skips exited 0; zero new, reason-changed, diff-owned, no-reason or unjudged skips. Full head/base logs, raw and normalized hashes, argv, source sites and comparison output are retained. Remote controls use the remote gate-step wrapper; native control uses a bounded host load wait.

- `integration-packages //cmd/gc:gc_test`: runtime exit 0; comparison exit 0; `0-integration-packages-gc_test.base.log`.
  COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a11, head rbe-a07)
  COMPARE-SUMMARY head_skips=74 judged=74 pre-existing=74 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- `split-strict //cmd/gc:gc_split_strict_test`: runtime exit 0; comparison exit 0; `1-split-strict-gc_split_strict_test.base.log`.
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- `split-strict //internal/api:api_split_strict_test`: runtime exit 0; comparison exit 0; `2-split-strict-api_split_strict_test.base.log`.
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- `unit //cmd/gc:gc_sim_exec_test`: runtime exit 0; comparison exit 0; `3-unit-gc_sim_exec_test.base.log`.
  COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- `unit //cmd/gc:gc_test`: runtime exit 0; comparison exit 0; `4-unit-gc_test.base.log`.
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- `unit //internal/api:api_test`: runtime exit 0; comparison exit 0; `5-unit-api_test.base.log`.
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- `native-floor cmd/gc`: runtime exit 0; comparison exit 0; `native-0.base.log`.
  COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

Native base control load:
`LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.05 run_max_load=13.87 run_mean_load=13.78 run_readings=2 wait_first_load=13.05 wait_max_load=13.05 wait_mean_load=13.05 wait_readings=1 read_errors=0`

failure_attribution: none; ordinary gate, floor and base-control commands all succeeded. No failed test was retried into a pass.
waiver_ref: none; Gas City has no waiver path.

## Required CI closure and platform accounting

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-gate-ga-dauqqtm4-20261207.wt88_gcd/merge 657c5fa7381d2e7ddc7144d4cda5013830130e7d 2ba8dc29a181145ba6a6bcb26ca4a7557b45f966 fork`; exit 0; frozen HEAD:.github/workflows/ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; tool output: 6 LEAF jobs need a status. Full rows retained in ci-required-closure.txt and identical ci-closure-verified.txt.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Actual workflow Python command, pull_request/quad341 inputs; exit 0; ci-runner-policy-final-output.txt, ci-runner-output. Selects blacksmith-4vcpu-windows-2025 for Windows. |
| changes | LOCAL-PASS | Derived path filters and transitive closure: ci-required-closure.txt, exit 0; packs=false, credential_provider=false, shared=false. |
| credential-provider-windows | NOT-TRIGGERED | Credential-provider path filter false; credential-windows-reach.json independently reports no reached input. |
| pack-gate | NOT-TRIGGERED | packs path filter false. |
| windows-lane | LOCAL-PASS | Exact four workflow step groups, including Windows whole-tree compile/test-with-exec, tools/nogo analyzers and Darwin whole-tree compile/test-with-exec; exit 0. windows-exact.sh / windows-exact.steps.json / ci-windows-compile-final-output.txt. Compile-only commands are not native Windows execution. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual runner label blacksmith-4vcpu-windows-2025; no Linux substitute claimed. |

CI / check is an aggregator, not an unaccounted leaf. All six leaves have one status.
windows_reach: none. Both actual Windows allowlists plus the explicit herdr package were expanded with default/integration tags under Windows amd64 CGO=0. Both 97-module-dir closures succeeded with no changed input; windows-native-reach.json retains argv/paths. Credential closure likewise succeeds with no reach. No Windows-only owned test or local Windows-vet supplement is owed.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned tests)

Exact CI job host load receipts:

`LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.35 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.35 wait_max_load=14.35 wait_mean_load=14.35 wait_readings=1 read_errors=0`

`LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.17 run_max_load=22.76 run_mean_load=19.44 run_readings=7 wait_first_load=14.17 wait_max_load=14.17 wait_mean_load=14.17 wait_readings=1 read_errors=0`

## Nonblocking follow-ups and publication boundary

ga-abmwmbug is OPEN P2 for dashboard startup retry handling and public/engineering startup documentation. Coordinate its landing with this API change or immediately afterward: until it lands, the dashboard startup retry loop does not recognize the new 503. This known reviewer caveat is carried into the PR and merge-request.
ga-98cyktvg is OPEN P3 for the masked init_failed/error exclusion test cases, request-time problem JSON style, two test comments and the cosmetic events-rotate detail prefix. Neither was classified HIGH or a send-back by review.
No upstream contributor PR is used, and no contributor interaction is authorized. The deployer publishes only the reviewed source plus this record; MPR alone decides and executes merge.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-dauqqtm4.c3/evidence
