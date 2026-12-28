# Observable test log ownership and retention

**Verdict:** **PASS**

Repository docs/PROJECT_MANIFEST.md is absent; applicable criteria come from release-gate-criteria.md.tmpl and engdocs/contributors/release-gate-criteria-conventions.md.

2026-12-07. Deploy ga-6b1s6zl5, build ga-kjxikg, review ga-2j5jfvxk. This authorizes PR opening; merge requires current-head CI / required and every deferred lane green. MPR exclusively merges.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Exact pinned reviewer verdict pass; ordinary review, no carryover substitution. |
| 2 | Acceptance criteria met | PASS | TESTING.md B8 subsection explains wrapper/caller ownership, default private directory, 72h floor, opportunistic pruning, distinct keep-log paths and durable derived counts; current wrapper checked manually. |
| 3 | Tests pass | PASS | {"FAIL": 0, "PASS": 163842, "SKIP": 624}; five full phases, computed split-strict obligation, native floor, fast lanes, skip controls and required CI accounted below. |
| 4 | No open HIGH findings | PASS | No unresolved HIGH. Reviewer records minor output-order/retention-prefix wording and caller-umask nits; retained without silently editing the reviewed source. |
| 5 | Final branch clean | PASS | Exact source and tested merge clean; publication adds only this record. |
| 6 | Merge state and build/vet | PASS | Hook-less clean raw merge equals independent merge-tree; whole-tree remote build and nogo/vet exit0. |
| 7 | One feature theme | PASS | One file, TESTING.md +64, one ownership/retention documentation theme; no implementation, tests, BUILD or CI configuration change. |

## Source and acceptance

deploy_mode: remote
base_ref: origin/main
reviewed_commit: 8fc9cf0436ba5cd56027b8c0eeaaf1218a6c7e95
gate_head: 8fc9cf0436ba5cd56027b8c0eeaaf1218a6c7e95
gate_base: d28efafcc099fb86a1a968c2e9e0fcbb45535112
gate_base_kind: current-tip
merge_state: clean (origin/main@d28efafcc099fb86a1a968c2e9e0fcbb45535112)
merge_commit_tested: 6ca16c6c139853f30c56e4037cbdc8549f75efaa
merge_tree_tested: 021359d559aa521ed5fb13714f738bf88dadad05
merge_validation: MPR pins the cleared head and verifies the actual merge result if the base advances. No self-rebase, source edit or hand-resolved scratch.
preflight: origin fetched, gh auth0, exact source resolved, associated-PR API empty. Role freshened; aging18d clean; round-cap1; interlock0. RBE config installed before C6. Exact C6 argv/logs in c6-commands.sh/c6-final-output.txt.
Acceptance source proof: {"criterion1": "PASS: exact resolved review pin and verdict pass", "criterion2": "PASS: B8 documentation-only exit contract; implementation B1-B7/B9 already shipped", "criterion7": "PASS: one log ownership/retention documentation theme", "diff_tests_executed": "none (no diff-owned tests)", "manual_behavior_check": ["default private per-user directory", "72h/4320 minute age floor", "opportunistic direct-regular-file pruning", "caller path replaced at run start", "distinct retained paths outside reserved directory", "Bazel wrapper distinction", "durable derived gate counts"], "paths": ["TESTING.md"], "review_advisories": ["pruning/warnings can precede log= output; first is imprecise", "default retention message adds a parenthetical; fallback has no retention note", "caller-owned keep-log example inherits caller umask; private default directory does not govern that example"], "source_edits_by_deployer": false}
The latest PM exit contract narrows B8 to documentation; B1-B7/B9 runtime behavior already shipped in #9063. No fabricated RED or new test is required. Manual check confirms current log ownership and retention implementation. The log= line can follow housekeeping output, the quoted default retention message is a prefix and fallback emits no retention note. The caller-owned keep-log example inherits caller umask; default 0700/0600 privacy does not apply to it. Reviewer treats these as nonblocking nits. No API/OpenAPI/dashboard/schema or production statement changed; deployer preserves the reviewed source.

## Full criterion 3

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-6b1s6zl5 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-gate-ga-6b1s6zl5-20261207.62twd4ks/merge --base d28efafcc099fb86a1a968c2e9e0fcbb45535112 --bead-json /var/tmp/gc-gate-ga-6b1s6zl5-20261207.62twd4ks/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-6b1s6zl5.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-6b1s6zl5.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"FAIL": 0, "PASS": 163842, "SKIP": 624}
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 434, "results": 434, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 49.572078704833984, "waited_seconds": 0.001}
farm_test_seconds: 14417.482
delta_gate: {"applied": false, "base": "d28efafcc099fb86a1a968c2e9e0fcbb45535112", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "8fc9cf0436ba5cd56027b8c0eeaaf1218a6c7e95", "merge": "6ca16c6c139853f30c56e4037cbdc8549f75efaa", "mode": "shadow", "phases": {}, "plan_sha256": "feeb92792e096f7118aef5badb204776c42548a6c8d5bfb9fce5c6021eafefa0", "prior": null, "reason": "not-gate-pr", "tests": {}}
split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 82.181, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=18.02 load5=12.49 load15=5.27 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=10 max_load1=18.02 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 15.41 12.54 5.59 11/1011 55738"], "window": {"max_load1": "18.02", "over_threshold": 0, "readings": 10, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
Split-strict decision: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
Split-strict was not required by this workflow plan. No strict lane was executed or credited; the computed planner artifact is retained.
Latency attempt 1: qualified measurement; {"attempt": 1, "evidence_errors": [], "farm_test_seconds": 82.181, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=18.02 load5=12.49 load15=5.27 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=10 max_load1=18.02 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 15.41 12.54 5.59 11/1011 55738"], "window": {"max_load1": "18.02", "over_threshold": 0, "readings": 10, "threshold": 50}}
Raw artifact verification: {"verified_artifacts": 1128, "verified_bytes": 76615589}; all active and retired artifact SHA256 and URI sizes checked.
heavy_mode: none (classifier verified before launch)
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-6b1s6zl5/gate-20261207.1lrqgurr/c3/evidence/remote/logs
canonical_run_retained: /var/tmp/gc-heavy-gate/runs/ga-6b1s6zl5.c3
evidence_archive: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-6b1s6zl5/gate-20261207.1lrqgurr
floor_topup: complete, 14 commands all0; exact commands/skips/raw logs in c3/evidence/remote/floor-topup.json and floor-logs. Remote admission disposition: {"outcome": "released", "released": true}
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 10.06
run_max_load: 12.64
run_mean_load: 11.76
run_readings: 7
floor_load: {"read_errors": 0, "run_max_load": 12.64, "run_mean_load": 11.76, "run_readings": 7, "run_start_load": 10.06, "threshold": 15, "wait_first_load": 10.06, "wait_max_load": 10.06, "wait_mean_load": 10.06, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
All five credited phases require fresh remote strategy, attempt1, no cached test result, valid start window and terminal verdict. Retired latency attempts, if any, are retained separately and receive no credit. No farm/local suite stitching. Native floor supplements the full suite after remote admission release. Raw manifests, log/XML hashes, BEP and every attempt remain archived.
Environment: Podman socket ping200 before C3, paired Ryuk-disabled/allow-unreaped opt-outs; runtime/image references are retained separately from ordinary suite evidence. PASS-THROUGH isolation disclosures and bd1.3.4 provenance retained; fresh views are not claimed scrubbed. Native TMPDIR is disk-backed and shared GOCACHE untouched.

diff_tests_executed: none (no diff-owned tests); 0 owned phase proofs. Official reader confirms empty ownership and full-suite counts. Platform-tagged list/explain retained; no Windows-only owned test.

## Fast lanes and skips

policy_lane: PASS; pinned format, whole-tree remote nogo and actual shell guards through frozen gate-base.sh, separate fresh views. Exact argv/exits/timestamps in fast-results.json and policy.sh.
drift_lane: PASS; make bazel-sync then git diff --exit-code, zero drift. All three fast lanes completed before runtime setup and suite launch. No API/dashboard source change.
skip_inventory: c3/evidence/remote/skip-inventory.json and execution.json, with printed reasons and source-site ownership. skip_justification: 682 raw events/491 unique names/424 conservative sites, all unchanged, zero unresolved; 1128 raw artifact hashes/URI sizes verified.
Aggregate test counts follow the official reader: top-level result lines per job. The skip-site audit also includes nested and native-floor skip events, so its raw event count is a different metric. Split-strict did not run.
SHARED-HUNKS/HELPER-HUNKS: []. No Go test body, skip condition, helper or shared code changed. Conservative package import reach determines any required frozen-base control. All 52 closure contexts succeeded; none unchecked. Full explain/site/import evidence retained.

Frozen-base controls: none required. No test body, skip condition, shared hunk or helper changed; every source site is unchanged and all import-closure checks succeeded. The source/reach audit, rather than an invented reference run, establishes that these skips do not bear on this prose-only change.
failure_attribution: none; no runtime failure rerun or attributed
waiver_ref: none; Gas City has no waiver path

## Required CI accounting

ci_required_closure: actual ci_required_triggers.py /var/tmp/gc-gate-ga-6b1s6zl5-20261207.62twd4ks/merge d28efafcc099fb86a1a968c2e9e0fcbb45535112 8fc9cf0436ba5cd56027b8c0eeaaf1218a6c7e95 fork; exit0 after suite; merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs. Full output ci-required-closure.txt; aggregators take no status.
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
ci-runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.66 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=11.66 wait_max_load=11.66 wait_mean_load=11.66 wait_readings=1 read_errors=0
ci-windows-compile: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.58 run_max_load=17.41 run_mean_load=15.69 run_readings=7 wait_first_load=11.58 wait_max_load=11.58 wait_mean_load=11.58 wait_readings=1 read_errors=0

Publication: isolated deploy/ga-6b1s6zl5-gate at the exact reviewed source; add only this record with active hooks. Guard ancestry, reviewed SHA, record fit and safe push through gate-publish.sh. Verify own PR head before base-repo success clearance, then SHA-pinned peek-verified merge-request to mayor for MPR. Never push provenance branch, rebase, force-push or merge.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-6b1s6zl5.c3/evidence
