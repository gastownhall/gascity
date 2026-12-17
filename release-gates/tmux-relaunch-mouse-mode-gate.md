# Tmux relaunch reapplies mouse mode

**Verdict:** **PASS**

Repository docs/PROJECT_MANIFEST.md is absent; applicable criteria come from release-gate-criteria.md.tmpl and engdocs/contributors/release-gate-criteria-conventions.md.

2026-12-07. Deploy ga-7lacg6sy, build ga-1rin4uzs, review ga-8e2uihid. This authorizes PR opening; merge requires current-head CI / required and every deferred lane green. MPR exclusively merges.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Exact pinned reviewer verdict pass; ordinary review, no carryover substitution. |
| 2 | Acceptance criteria met | PASS | The relaunch re-applies session mouse and agent-window monitor-activity after respawn: false sets both off, true removes both overrides. Six changed tests pass; the real-tmux test and both directions have integration PASS evidence. SSH/k8s carry no corresponding MouseOn behavior at Start or Relaunch. |
| 3 | Tests pass | PASS | {"FAIL": 0, "PASS": 163860, "SKIP": 624}; five full phases, computed split-strict obligation, native floor, fast lanes, skip controls and required CI accounted below. |
| 4 | No open HIGH findings | PASS | No unresolved HIGH. Reviewer records nonblocking pane-target test gap, best-effort errors and reset of manual overrides. Followup ga-boanozi2 retained; manifest admin review is required before merge. |
| 5 | Final branch clean | PASS | Exact source and tested merge clean; publication adds only this record. |
| 6 | Merge state and build/vet | PASS | Hook-less clean raw merge equals independent merge-tree; whole-tree remote build and nogo/vet exit0. |
| 7 | One feature theme | PASS | Four paths implement and test one tmux relaunch mouse-option fix, plus required manifest registrations. No independent theme or CI job modification. |

## Source and acceptance

deploy_mode: remote
base_ref: origin/main
reviewed_commit: 37efddbc72bd3af135a5016b7fc1510185b066b0
gate_head: 37efddbc72bd3af135a5016b7fc1510185b066b0
gate_base: 3092f07e674aac477a2a8f17614f81bf8a6060cc
gate_base_kind: current-tip
merge_state: clean (origin/main@3092f07e674aac477a2a8f17614f81bf8a6060cc)
merge_commit_tested: 2e148f768ff89d07909d8bb7669b5a4c186cfb1d
merge_tree_tested: 0210fc76b99616be2ecdb7aa6ad41333be0dbc1a
merge_validation: MPR pins the cleared head and verifies the actual merge result if the base advances. No self-rebase, source edit or hand-resolved scratch.
preflight: origin fetched, gh auth0, exact source resolved, associated-PR API empty. Role freshened; aging18d clean; round-cap1; interlock0 checked after C6 launch and before outward publication. RBE config installed before C6. Exact C6 argv/logs in c6-commands.sh/c6-final-output.txt.
Acceptance source and completed test proof: {"advisories": ["scripts manifest admin review required by CODEOWNERS", "every MouseOn=true relaunch clears manually set session/window overrides, matching fresh Start", "agent-pane target mutation survived reviewer suite; nonblocking test followup ga-boanozi2", "applyMouseMode error best effort matches Start; disclosed by reviewer"], "criterion1": "PASS: reviewer PASS on exact source; no carryover or reviewer-added commit", "criterion2_source": "Source independently inspected; six owned tests now verified by name, including both real-tmux integration directions. Complete proofs below.", "criterion7": "PASS: one tmux relaunch option theme including required manifest registrations", "owned": ["internal/runtime/tmux\tTestDoRelaunchSession_AppliesMouseMode", "internal/runtime/tmux\tTestDoRelaunchSession_FireAndForget", "internal/runtime/tmux\tTestDoRelaunchSession_MouseModeFailureIsBestEffort", "internal/runtime/tmux\tTestDoRelaunchSession_OneShotSkipsOrchestration", "internal/runtime/tmux\tTestDoRelaunchSession_RespawnsThenOrchestrates", "internal/runtime/tmux\tTestProvider_RelaunchAppliesMouseOn"], "paths": ["internal/runtime/tmux/adapter.go", "internal/runtime/tmux/adapter_test.go", "internal/runtime/tmux/startup_test.go", "scripts/runtime-tmux-tests.manifest"]}
Source acceptance independently inspected: applyMouseMode targets the agent pane; false sets mouse/monitor-activity off and true removes both overrides, after respawn and before orchestration. Errors remain best effort as in Start. The real-tmux integration test proves off_to_on and on_to_off; the five fake-ops tests prove call order, values and best-effort handling. Source grep in ssh/k8s/exec/hybrid/subprocess finds no MouseOn/EnableMouseMode. Reviewer mutation evidence is context only, not a new deployer run. Pane-versus-session target coverage gap remains nonblocking followup ga-boanozi2. Every relaunch re-applies the setting, so true also clears manual session/window overrides. scripts/runtime-tmux-tests.manifest changes need admin review. The old relaunch-env source is not an ancestor of the frozen base; this merge is clean. No self-rebase or source edits.

## Full criterion 3

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-7lacg6sy GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-gate-ga-7lacg6sy-20261207.4ll0m54r/merge --base 3092f07e674aac477a2a8f17614f81bf8a6060cc --bead-json /var/tmp/gc-gate-ga-7lacg6sy-20261207.4ll0m54r/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-7lacg6sy.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-7lacg6sy.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"FAIL": 0, "PASS": 163860, "SKIP": 624}
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 434, "results": 434, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 49.920196533203125, "waited_seconds": 0.001}
farm_test_seconds: 13870.29
delta_gate: {"applied": false, "base": "3092f07e674aac477a2a8f17614f81bf8a6060cc", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "37efddbc72bd3af135a5016b7fc1510185b066b0", "merge": "2e148f768ff89d07909d8bb7669b5a4c186cfb1d", "mode": "shadow", "phases": {}, "plan_sha256": "5cbacebbde9f8bf0a0bf83e66a1942f92482e4c33c8ef772bbe395f9bbfa43c6", "prior": null, "reason": "not-gate-pr", "tests": {}}
split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 104.286, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=9.10 load5=2.39 load15=0.81 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=12 max_load1=29.12 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 26.69 7.91 2.76 50/2172 58054"], "window": {"max_load1": "29.12", "over_threshold": 0, "readings": 12, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
Split-strict decision: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
Split-strict: computed plan and verdict above are authoritative; no unrequired lane execution is claimed.
Latency attempt 1: qualified measurement; {"attempt": 1, "evidence_errors": [], "farm_test_seconds": 104.286, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=9.10 load5=2.39 load15=0.81 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=12 max_load1=29.12 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 26.69 7.91 2.76 50/2172 58054"], "window": {"max_load1": "29.12", "over_threshold": 0, "readings": 12, "threshold": 50}}
Raw artifact verification: {"verified_artifacts": 1128, "verified_bytes": 76655678}; all active and retired artifact SHA256 and URI sizes checked.
heavy_mode: none (classifier verified before launch)
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-7lacg6sy/gate-20261207.37x0bdk1/c3/evidence/remote/logs
canonical_run_retained: /var/tmp/gc-heavy-gate/runs/ga-7lacg6sy.c3
evidence_archive: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-7lacg6sy/gate-20261207.37x0bdk1
floor_topup: complete, 14 commands all0; exact commands/skips/raw logs in c3/evidence/remote/floor-topup.json and floor-logs. Remote admission disposition: {"outcome": "released", "released": true}
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 8.72
run_max_load: 15.14
run_mean_load: 12.22
run_readings: 7
floor_load: {"read_errors": 0, "run_max_load": 15.14, "run_mean_load": 12.22, "run_readings": 7, "run_start_load": 8.72, "threshold": 15, "wait_first_load": 8.72, "wait_max_load": 8.72, "wait_mean_load": 8.72, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
All five credited phases require fresh remote strategy, attempt1, no cached test result, valid start window and terminal verdict. Retired latency attempts, if any, are retained separately and receive no credit. No farm/local suite stitching. Native floor supplements the full suite after remote admission release. Raw manifests, log/XML hashes, BEP and every attempt remain archived.
Environment: Podman socket ping200 before C3, paired Ryuk-disabled/allow-unreaped opt-outs; runtime/image references are retained separately from ordinary suite evidence. PASS-THROUGH isolation disclosures and bd1.3.4 provenance retained; fresh views are not claimed scrubbed. Native TMPDIR is disk-backed and shared GOCACHE untouched.
Optional host footprint telemetry: unavailable. The gate-rbe-run.py snapshot thread ended when its initial du -sb of shared GOCACHE returned1 for a disappearing cache object; original traceback retained in canonical units/gate.w1.stderr.log and footprint-telemetry-diagnostic.json. No footprint or cache-growth measurement is credited. Required phase BEP predicates, latency window, native-floor load, by-name verification and criterion3_valid above are independent and passed; this diagnostic is not a test failure attribution or rerun.

- `internal/runtime/tmux TestDoRelaunchSession_AppliesMouseMode`: PASS, phases unit, integration-packages.
- `internal/runtime/tmux TestDoRelaunchSession_FireAndForget`: PASS, phases unit, integration-packages.
- `internal/runtime/tmux TestDoRelaunchSession_MouseModeFailureIsBestEffort`: PASS, phases unit, integration-packages.
- `internal/runtime/tmux TestDoRelaunchSession_OneShotSkipsOrchestration`: PASS, phases unit, integration-packages.
- `internal/runtime/tmux TestDoRelaunchSession_RespawnsThenOrchestrates`: PASS, phases unit, integration-packages.
- `internal/runtime/tmux TestProvider_RelaunchAppliesMouseOn`: PASS, phases integration-packages.
diff_tests_executed: six owned tests PASS, five in unit plus all six in integration-packages (11 phase proofs). TestProvider_RelaunchAppliesMouseOn is integration && unix, so absent from unit compilation; its root and off_to_on/on_to_off children have literal integration PASS. Official reader confirms ownership and full-suite counts. Platform-tagged list/explain retained; no Windows-only owned test.
Manifest policy: TestRuntimeTmuxManifestMatchesCanonicalLinuxIntegrationInventory PASS in the unit suite (scripts is not a member of integration_packages); literal raw log paths retained in manifest-test-proof.json; corresponding hashes are in unit-artifacts.json. Both real-tmux directions retained in real-tmux-direction-proof.json.

## Fast lanes and skips

policy_lane: PASS; pinned format, whole-tree remote nogo and actual shell guards through frozen gate-base.sh, separate fresh views. Exact argv/exits/timestamps in fast-results.json and policy.sh.
drift_lane: PASS; make bazel-sync then git diff --exit-code, zero drift. All three fast lanes completed before runtime setup and suite launch. No API/dashboard source change.
skip_inventory: c3/evidence/remote/skip-inventory.json and execution.json, with printed reasons and source-site ownership. skip_justification: 682 raw events/491 unique names/424 conservative sites, all unchanged, zero unresolved; 1128 raw artifact hashes/URI sizes verified.
Aggregate test counts follow the official reader: top-level result lines per job. The skip-site audit also includes nested and native-floor skip events, so its raw event count is a different metric. Split-strict is accounted by its computed obligation and verdict, separately from ordinary suite counts.
SHARED-HUNKS/HELPER-HUNKS: ["internal/runtime/tmux"]. Three shared hunks in internal/runtime/tmux/startup_test.go change the fake-ops fields/method. Conservative default/integration/acceptance import closures determine every required frozen-base comparison, including tmux itself and its importers. All 52 closure contexts succeeded; none unchecked. Full explain/site/import evidence retained.

- integration-packages //cmd/gc:gc_test: runtime0, compare0, 0-integration-packages-gc_test.base.log
  COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a01, head rbe-a13)
  COMPARE-SUMMARY head_skips=74 judged=74 pre-existing=74 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- integration-packages //internal/runtime/exec:exec_test: runtime0, compare0, 1-integration-packages-exec_test.base.log
  COMPARE-SUMMARY head_skips=12 judged=12 pre-existing=12 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- integration-packages //internal/runtime/tmux:tmux_test: runtime0, compare0, 2-integration-packages-tmux_test.base.log
  COMPARE-SUMMARY head_skips=13 judged=13 pre-existing=13 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- integration-packages //internal/session:session_test: runtime0, compare0, 3-integration-packages-session_test.base.log
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- integration-packages //test/containerhost:containerhost_test: runtime0, compare0, 4-integration-packages-containerhost_test.base.log
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //cmd/gc:gc_sim_exec_test: runtime0, compare0, 5-unit-gc_sim_exec_test.base.log
  COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //cmd/gc:gc_test: runtime0, compare0, 6-unit-gc_test.base.log
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/doctor:doctor_test: runtime0, compare0, 7-unit-doctor_test.base.log
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/runtime/exec:exec_test: runtime0, compare0, 8-unit-exec_test.base.log
  COMPARE-SUMMARY head_skips=12 judged=12 pre-existing=12 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/runtime/runtimetest:runtimetest_test: runtime0, compare0, 9-unit-runtimetest_test.base.log
  COMPARE-SUMMARY head_skips=39 judged=39 pre-existing=39 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/runtime/tmux:tmux_test: runtime0, compare0, 10-unit-tmux_test.base.log
  COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/runtime:runtime_test: runtime0, compare0, 11-unit-runtime_test.base.log
  COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/session:session_test: runtime0, compare0, 12-unit-session_test.base.log
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/worker/workertest:workertest_test: runtime0, compare0, 13-unit-workertest_test.base.log
  COMPARE-SUMMARY head_skips=108 judged=108 pre-existing=108 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- native-floor cmd/gc: runtime0, compare0, native-0.base.log
  COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- native-floor internal/runtime/runtimetest: runtime0, compare0, native-1.base.log
  COMPARE-SUMMARY head_skips=21 judged=21 pre-existing=21 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- native-floor internal/runtime/tmux: runtime0, compare0, native-2.base.log
  COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
Frozen-base controls: 17 pairs, 534 examined skips all pre-existing; runtime/compare exit0 for every required pair. Raw and normalized logs/hashes and load receipts retained.
failure_attribution: none; no failed test was rerun or attributed
waiver_ref: none; Gas City has no waiver path

## Required CI accounting

ci_required_closure: actual ci_required_triggers.py /var/tmp/gc-gate-ga-7lacg6sy-20261207.4ll0m54r/merge 3092f07e674aac477a2a8f17614f81bf8a6060cc 37efddbc72bd3af135a5016b7fc1510185b066b0 fork; exit0 after suite; merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs. Full output ci-required-closure.txt; aggregators take no status.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Actual workflow Python command with pull_request/quad341 inputs, exit0, retained output. |
| changes | LOCAL-PASS | Actual closure/path-filter tool, exit0. |
| credential-provider-windows | NOT-TRIGGERED | Tool false path-filter row; dedicated reach helper0/no output. |
| pack-gate | NOT-TRIGGERED | Tool false path-filter row. |
| windows-lane | LOCAL-PASS | All four exact Windows/Darwin compile command groups, unchanged job/step env, exit0; script/steps/output retained. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual runner policy selects Windows; compile/vet are not native tests. |
windows_reach: [["internal/runtime/tmux/adapter.go", "internal/runtime/tmux/adapter_test.go", "internal/runtime/tmux/startup_test.go"], ["internal/runtime/tmux/adapter.go", "internal/runtime/tmux/adapter_test.go", "internal/runtime/tmux/startup_test.go"]]. Actual native allowlists plus explicit herdr package expanded under Windows amd64 CGO0, default/integration; closures0. Required Windows vet supplements: both PASS; exact commands/output retained.
Windows vet supplement exits: default tags = 0; integration tags = 0, proven by ordered set -e commands in windows-native-vet.sh and ci-windows-native-vet RESULT complete/failed0. GOOS=windows GOARCH=amd64 CGO_ENABLED=0; exact expanded package lists, commands and retained job output are archived. These are compile/vet results; native test execution remains deferred.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)
ci-runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.52 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.52 wait_max_load=14.52 wait_mean_load=14.52 wait_readings=1 read_errors=0
ci-windows-compile: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.45 run_max_load=23.62 run_mean_load=19.49 run_readings=8 wait_first_load=14.45 wait_max_load=14.45 wait_mean_load=14.45 wait_readings=1 read_errors=0
ci-windows-native-vet: LOAD_GATE_SUMMARY threshold=15 waited_seconds=660 wait_timed_out=0 run_start_load=14.40 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=23.10 wait_max_load=23.10 wait_mean_load=17.75 wait_readings=23 read_errors=0
integration-packages //cmd/gc:gc_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=420 wait_timed_out=0 run_start_load=14.71 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=17.02 wait_max_load=17.31 wait_mean_load=16.26 wait_readings=15 read_errors=0
integration-packages //internal/runtime/exec:exec_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=120 wait_timed_out=0 run_start_load=14.61 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.39 wait_max_load=15.90 wait_mean_load=15.29 wait_readings=5 read_errors=0
integration-packages //internal/runtime/tmux:tmux_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.52 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.52 wait_max_load=14.52 wait_mean_load=14.52 wait_readings=1 read_errors=0
integration-packages //internal/session:session_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.41 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.41 wait_max_load=14.41 wait_mean_load=14.41 wait_readings=1 read_errors=0
integration-packages //test/containerhost:containerhost_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.45 run_max_load=14.96 run_mean_load=14.96 run_readings=1 wait_first_load=14.45 wait_max_load=14.45 wait_mean_load=14.45 wait_readings=1 read_errors=0
unit //cmd/gc:gc_sim_exec_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=330 wait_timed_out=0 run_start_load=14.86 run_max_load=15.18 run_mean_load=15.12 run_readings=2 wait_first_load=16.06 wait_max_load=17.06 wait_mean_load=16.02 wait_readings=12 read_errors=0
unit //cmd/gc:gc_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.77 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.77 wait_max_load=14.77 wait_mean_load=14.77 wait_readings=1 read_errors=0
unit //internal/doctor:doctor_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.62 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.62 wait_max_load=14.62 wait_mean_load=14.62 wait_readings=1 read_errors=0
unit //internal/runtime/exec:exec_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.54 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.54 wait_max_load=14.54 wait_mean_load=14.54 wait_readings=1 read_errors=0
unit //internal/runtime/runtimetest:runtimetest_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.34 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.34 wait_max_load=14.34 wait_mean_load=14.34 wait_readings=1 read_errors=0
unit //internal/runtime/tmux:tmux_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.24 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.24 wait_max_load=14.24 wait_mean_load=14.24 wait_readings=1 read_errors=0
unit //internal/runtime:runtime_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.23 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.23 wait_max_load=14.23 wait_mean_load=14.23 wait_readings=1 read_errors=0
unit //internal/session:session_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.78 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.78 wait_max_load=14.78 wait_mean_load=14.78 wait_readings=1 read_errors=0
unit //internal/worker/workertest:workertest_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.77 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.77 wait_max_load=14.77 wait_mean_load=14.77 wait_readings=1 read_errors=0
native-floor cmd/gc: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.62 run_max_load=19.03 run_mean_load=17.59 run_readings=3 wait_first_load=14.62 wait_max_load=14.62 wait_mean_load=14.62 wait_readings=1 read_errors=0
native-floor internal/runtime/runtimetest: LOAD_GATE_SUMMARY threshold=15 waited_seconds=270 wait_timed_out=0 run_start_load=14.66 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=18.90 wait_max_load=18.90 wait_mean_load=17.09 wait_readings=10 read_errors=0
native-floor internal/runtime/tmux: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.66 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.66 wait_max_load=14.66 wait_mean_load=14.66 wait_readings=1 read_errors=0

Publication: isolated deploy/ga-7lacg6sy-gate at the exact reviewed source; add only this record with active hooks. Guard ancestry, reviewed SHA, record fit and safe push through gate-publish.sh. Verify own PR head before base-repo success clearance, then SHA-pinned peek-verified merge-request to mayor for MPR. Never push provenance branch, rebase, force-push or merge.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-7lacg6sy.c3/evidence
