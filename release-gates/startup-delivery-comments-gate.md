# Startup delivery flag and backstop comments

**Verdict:** **PASS**

2026-12-07. Deploy ga-07ua1uy7, build ga-zogqc1.2.5, review ga-10hx1hur. This authorizes PR opening; merge requires current-head CI / required and every deferred lane green. MPR exclusively merges.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Exact pinned reviewer verdict pass; ordinary review, no carryover substitution. |
| 2 | Acceptance criteria met | PASS | Production changes are plain comments only. Three named lexical regressions pass and BUILD srcs/source data are registered. Flag means selected/attempted, not receipt; pool claim nudging is one backstop. |
| 3 | Tests pass | PASS | {"FAIL": 0, "PASS": 163776, "SKIP": 624}; five full phases, required split-strict, native floor, fast lanes, skip controls and required CI accounted below. |
| 4 | No open HIGH findings | PASS | No unresolved HIGH; leftover primedEnv switch-case wording is the explicit reviewer nonblocking advisory. |
| 5 | Final branch clean | PASS | Exact source and tested merge clean; publication adds only this record. |
| 6 | Merge state and build/vet | PASS | Hook-less clean raw merge equals independent merge-tree; whole-tree remote build and nogo/vet exit0. |
| 7 | One feature theme | PASS | Six paths, one startup delivery-comment correction across the converger/provider, with wording tests; no runtime behavior change. |

## Source and acceptance

deploy_mode: remote
base_ref: origin/main
reviewed_commit: 6d5969cbc808da3d97be1b48010c74b005be0216
gate_head: 6d5969cbc808da3d97be1b48010c74b005be0216
gate_base: 9f82c5d5c28faed581f83135606f0ebb7c0cfcf7
gate_base_kind: current-tip
merge_state: clean (origin/main@9f82c5d5c28faed581f83135606f0ebb7c0cfcf7)
merge_commit_tested: 509a5fdfa7bb9c558e87ffc6a0b84aeea1a3ef6f
merge_tree_tested: 767f65ba64e56c9ce80508d4531c2a4cca1331e9
merge_validation: MPR pins the cleared head and verifies the actual merge result if the base advances. No self-rebase, source edit or hand-resolved scratch.
preflight: origin fetched, gh auth0, exact source resolved, associated-PR API empty. Role freshened; aging17d clean; round-cap1; interlock0. RBE config installed before C6. Exact C6 argv/logs in c6-commands.sh/c6-final-output.txt.
Acceptance source proof: {"changed_production_comment_lines": 22, "criterion1": "PASS, exact ordinary review pin", "criterion2_source": "PASS; fresh three owned by-name results remain required", "criterion7": "PASS, one startup delivery-comment semantics theme across converger/provider", "paths": ["cmd/gc/BUILD.bazel", "cmd/gc/session_level_converge.go", "cmd/gc/startup_delivered_flag_comment_test.go", "internal/runtime/herdr/BUILD.bazel", "internal/runtime/herdr/provider.go", "internal/runtime/herdr/startup_comment_wording_test.go"], "production_change": "comments only, no Go compiler directives", "review_advisory": "Unchanged primedEnv switch-case comment still says runtime got prompt; outside literal flag-mention AC, reviewer nonblocking. Lexical tests guard the selected phrases, not runtime receipt.", "test_registration_and_provider_data": true}
The three source-text tests guard selected comment phrases, not runtime delivery guarantees. The existing startup plan says MarkDelivered means delivery selected rather than consumed; execution_backstop.go and the pool-only nudge path support the plural-backstop description. No API/OpenAPI/dashboard/schema or production statement changed. The unchanged r.primedEnv switch-case still says the runtime got the prompt; reviewer accepted it as outside the literal-flag-mention AC, nonblocking. Deployer does not silently fix it.

## Full criterion 3

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-07ua1uy7 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-gate-ga-07ua1uy7-20261207.qt13wcwf/merge --base 9f82c5d5c28faed581f83135606f0ebb7c0cfcf7 --bead-json /var/tmp/gc-gate-ga-07ua1uy7-20261207.qt13wcwf/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-07ua1uy7.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-07ua1uy7.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"FAIL": 0, "PASS": 163776, "SKIP": 624}
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 434, "results": 434, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 50.943058013916016, "waited_seconds": 0.001}
farm_test_seconds: 14948.079
delta_gate: {"applied": false, "base": "9f82c5d5c28faed581f83135606f0ebb7c0cfcf7", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "6d5969cbc808da3d97be1b48010c74b005be0216", "merge": "509a5fdfa7bb9c558e87ffc6a0b84aeea1a3ef6f", "mode": "shadow", "phases": {}, "plan_sha256": "fa4c916153e09608ba4d0e2de5bc093b51926d3885fa7bda3130172e22568c0c", "prior": null, "reason": "not-gate-pr", "tests": {}}
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1460.235, "ok": true, "owed": true, "reason": "the change touches cmd/gc/BUILD.bazel", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 61.102, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=50.37 load5=63.75 load15=32.74 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=10s load1=42.62 load5=61.65 load15=32.39 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=7 max_load1=42.62 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 29.57 56.61 31.64 9/1053 55960"], "window": {"max_load1": "42.62", "over_threshold": 0, "readings": 7, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
Split-strict is judged by the actual workflow verdict. Its expected baseline diagnostic failures are separate from ordinary-suite counts; no runtime failure is excused by those diagnostics. Raw shard reports/verdict script remain retained.
heavy_mode: none (classifier verified before launch)
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-07ua1uy7/gate-20261207.7a9lcu2p/c3/evidence/remote/logs
canonical_run_retained: /var/tmp/gc-heavy-gate/runs/ga-07ua1uy7.c3
evidence_archive: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-07ua1uy7/gate-20261207.7a9lcu2p
floor_topup: complete, 14 commands all0; exact commands/skips/raw logs in c3/evidence/remote/floor-topup.json and floor-logs. Remote admission disposition: {"outcome": "released", "released": true}
load_threshold: 15
load_waited_seconds: 90
load_wait_timed_out: 0
run_start_load: 14.48
run_max_load: 14.83
run_mean_load: 13.85
run_readings: 7
floor_load: {"read_errors": 0, "run_max_load": 14.83, "run_mean_load": 13.85, "run_readings": 7, "run_start_load": 14.48, "threshold": 15, "wait_first_load": 16.64, "wait_max_load": 16.64, "wait_mean_load": 15.73, "wait_readings": 4, "wait_timed_out": 0, "waited_seconds": 90}
All five credited phases require fresh remote strategy, attempt1, no cached test result, valid start window and terminal verdict. Retired latency attempts, if any, are retained separately and receive no credit. No farm/local suite stitching. Native floor supplements the full suite after remote admission release. Raw manifests, log/XML hashes, BEP and every attempt remain archived.
Environment: Podman socket ping200 before C3, paired Ryuk-disabled/allow-unreaped opt-outs; no pinned container image used by this suite. PASS-THROUGH isolation disclosures and bd1.3.4 provenance retained; fresh views are not claimed scrubbed. Native TMPDIR is disk-backed and shared GOCACHE untouched.

- `cmd/gc TestConvergeCommentsDescribeDeliveredFlagAsAttemptNotReceipt`: PASS, phases unit, integration-packages.
- `internal/runtime/herdr TestProviderCommentsDescribeDeliveredFlagAsAttemptNotReceipt`: PASS, phases unit, integration-packages.
- `internal/runtime/herdr TestProviderCommentsDoNotCallPoolClaimNudgeLastResort`: PASS, phases unit, integration-packages.
diff_tests_executed: three owned tests, 6 package-bound phase proofs. Official reader PASS; raw logs have literal PASS and no owned SKIP/FAIL at any indentation. Platform-tagged list/explain retained; no Windows-only owned test.

## Fast lanes and skips

policy_lane: PASS; pinned format, whole-tree remote nogo and actual shell guards through frozen gate-base.sh, separate fresh views. Exact argv/exits/timestamps in fast-results.json and policy.sh.
drift_lane: PASS; make bazel-sync then git diff --exit-code, zero drift. All three fast lanes completed before runtime setup and suite launch. No API/dashboard source change.
skip_inventory: c3/evidence/remote/skip-inventory.json and execution.json, with printed reasons and source-site ownership. skip_justification: 880 raw events/492 unique names/425 conservative sites, all unchanged, zero unresolved; 1188 raw artifact hashes/URI sizes verified.
Aggregate test counts follow the official reader: top-level result lines per job. The skip-site audit also includes nested and split-strict skip events, so its raw event count is a different metric.
SHARED-HUNKS/HELPER-HUNKS: ["internal/runtime/herdr"]. New commentText helper serves only the two owned herdr tests; conservative package import reach still triggers every computed frozen-base control. All 52 closure contexts succeeded; none unchecked. Full explain/site/import evidence retained.

- integration-packages //cmd/gc:gc_test: runtime0, compare0, 0-integration-packages-gc_test.base.log
  COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a12, head rbe-a04)
  COMPARE-SUMMARY head_skips=74 judged=74 pre-existing=74 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- integration-packages //internal/runtime/herdr:herdr_test: runtime0, compare0, 1-integration-packages-herdr_test.base.log
  COMPARE-SUMMARY head_skips=6 judged=6 pre-existing=6 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- split-strict //cmd/gc:gc_split_strict_test: runtime0, compare0, 2-split-strict-gc_split_strict_test.base.log
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //cmd/gc:gc_sim_exec_test: runtime0, compare0, 3-unit-gc_sim_exec_test.base.log
  COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //cmd/gc:gc_test: runtime0, compare0, 4-unit-gc_test.base.log
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/runtime/herdr:herdr_test: runtime0, compare0, 5-unit-herdr_test.base.log
  COMPARE-SUMMARY head_skips=6 judged=6 pre-existing=6 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/runtime:runtime_test: runtime0, compare0, 6-unit-runtime_test.base.log
  COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- native-floor cmd/gc: runtime0, compare0, native-0.base.log
  COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- native-floor internal/runtime/herdr: runtime0, compare0, native-1.base.log
  COMPARE-SUMMARY head_skips=6 judged=6 pre-existing=6 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
Frozen-base controls: 9 pairs, 524 examined skips allpreexisting; no new/changed-reason/diff-owned/no-reason/unjudged row. Raw and normalized logs/hashes and all load receipts retained. Normalization strips only documented byte22; original logs untouched.
failure_attribution: none; no runtime failure rerun or attributed
waiver_ref: none; Gas City has no waiver path

## Required CI accounting

ci_required_closure: actual ci_required_triggers.py /var/tmp/gc-gate-ga-07ua1uy7-20261207.qt13wcwf/merge 9f82c5d5c28faed581f83135606f0ebb7c0cfcf7 6d5969cbc808da3d97be1b48010c74b005be0216 fork; exit0 after suite; merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs. Full output ci-required-closure.txt; aggregators take no status.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Actual workflow Python command with pull_request/quad341 inputs, exit0, retained output. |
| changes | LOCAL-PASS | Actual closure/path-filter tool, exit0. |
| credential-provider-windows | NOT-TRIGGERED | Tool false path-filter row; dedicated reach helper0/no output. |
| pack-gate | NOT-TRIGGERED | Tool false path-filter row. |
| windows-lane | LOCAL-PASS | All four exact Windows/Darwin compile command groups, unchanged job/step env, exit0; script/steps/output retained. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual runner policy selects Windows; compile/vet are not native tests. |
windows_reach: [["internal/runtime/herdr/BUILD.bazel", "internal/runtime/herdr/provider.go", "internal/runtime/herdr/startup_comment_wording_test.go"], ["internal/runtime/herdr/BUILD.bazel", "internal/runtime/herdr/provider.go", "internal/runtime/herdr/startup_comment_wording_test.go"]]. Actual native allowlists plus explicit herdr package expanded under Windows amd64 CGO0, default/integration; closures0. Required Windows vet supplements: both PASS; exact commands/output retained.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)
ci-runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=0 run_start_load=14.76 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.07 wait_max_load=15.71 wait_mean_load=15.18 wait_readings=3 read_errors=0
ci-windows-compile: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.67 run_max_load=34.03 run_mean_load=22.49 run_readings=9 wait_first_load=14.67 wait_max_load=14.67 wait_mean_load=14.67 wait_readings=1 read_errors=0
ci-windows-native-vet: LOAD_GATE_SUMMARY threshold=15 waited_seconds=840 wait_timed_out=0 run_start_load=14.95 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=35.46 wait_max_load=36.37 wait_mean_load=29.35 wait_readings=29 read_errors=0
integration-packages //cmd/gc:gc_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.02 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.02 wait_max_load=13.02 wait_mean_load=13.02 wait_readings=1 read_errors=0
integration-packages //internal/runtime/herdr:herdr_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=13.93 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.12 wait_max_load=15.12 wait_mean_load=14.52 wait_readings=2 read_errors=0
split-strict //cmd/gc:gc_split_strict_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.97 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.97 wait_max_load=13.97 wait_mean_load=13.97 wait_readings=1 read_errors=0
unit //cmd/gc:gc_sim_exec_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.52 run_max_load=12.78 run_mean_load=12.78 run_readings=1 wait_first_load=13.52 wait_max_load=13.52 wait_mean_load=13.52 wait_readings=1 read_errors=0
unit //cmd/gc:gc_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.20 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.20 wait_max_load=12.20 wait_mean_load=12.20 wait_readings=1 read_errors=0
unit //internal/runtime/herdr:herdr_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.08 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.08 wait_max_load=12.08 wait_mean_load=12.08 wait_readings=1 read_errors=0
unit //internal/runtime:runtime_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.13 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.13 wait_max_load=12.13 wait_mean_load=12.13 wait_readings=1 read_errors=0
native-floor cmd/gc: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.06 run_max_load=15.08 run_mean_load=14.64 run_readings=3 wait_first_load=12.06 wait_max_load=12.06 wait_mean_load=12.06 wait_readings=1 read_errors=0
native-floor internal/runtime/herdr: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=0 run_start_load=14.67 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.14 wait_max_load=15.50 wait_mean_load=15.10 wait_readings=3 read_errors=0

Publication: isolated deploy/ga-07ua1uy7-gate at the exact reviewed source; add only this record with active hooks. Guard ancestry, reviewed SHA, record fit and safe push through gate-publish.sh. Verify own PR head before base-repo success clearance, then SHA-pinned peek-verified merge-request to mayor for MPR. Never push provenance branch, rebase, force-push or merge.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-07ua1uy7.c3/evidence
