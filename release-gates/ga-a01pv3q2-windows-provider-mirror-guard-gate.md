# Release gate: Windows provider mirror guard

**Verdict:** **PASS**

Deploy bead: ga-a01pv3q2. Build: ga-ckf9l493. Review: ga-7fjallbt.
Reviewed source: a6647701b3193e7ea7f2193bf02c47587a54fd93. Gate base: origin/main@141b2f8bf5b201298a3bfd6bd04029880a8bbb8f.
Gate merge: 1ae415b49c5802d3348c677ba151d4e807f6f47c. Deploy mode: remote; push remote: fork.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS. Closed review ga-7fjallbt records verdict pass at the reviewed source. reviewer-added-tests.sh independently returned reviewer-tests files=cmd/gc/provider_owned_native_mirror_test.go for the single additive test commit above 13b79ee1e236f39545211f7d0744411bf8cb8dfc. |
| 2 | Acceptance criteria met | PASS. Source prerequisite exists on the pinned base. The new untagged guard reads both embedded scripts and all native source files, rejects absent input, validates 11 independently recomputed pins matching the read-only contributor evidence kit, and finds 17 unique strict markers. Six existing differences remain explicit in separate pending R1/R2/R3 blocks. The native change is comment-only (noncomment content identical to base). All six required mutation cases, real_sources, remaining boundaries, and the reviewer's added row passed by name; 20 subtests plus their parent. BUILD source registration and regeneration checked. |
| 3 | Tests pass | PASS. Fresh full-scope five-phase gate, no cached or retried farm results, complete local floor, and passing by-name owned test. Counts: 160180 PASS, 0 FAIL, 618 SKIP. Non-owned skips audited as below. Six required CI leaf jobs accounted below. |
| 4 | No unresolved HIGH review finding | PASS. Review records no security findings or blocking findings. One header wording nit is nonblocking. |
| 5 | Final branch clean | PASS. Reviewed source and gate scratch were clean before the gate record; publication adds only this record. |
| 6 | Merge state recorded; build/vet | PASS. merge_state: clean (origin/main@141b2f8bf5b201298a3bfd6bd04029880a8bbb8f); gate_base_kind: current-tip. The materialized merge built/vetted all 1505 targets with bazel build --config=remote-exec --noremote_local_fallback //... (nogo active). |
| 7 | Single feature theme | PASS. Three source paths implement one provider drift guard: one test file, its BUILD registration, and native comments/markers. No production behavior change or unrelated theme. |

reviewer_tests_verified: 13b79ee1e236f39545211f7d0744411bf8cb8dfc -> a6647701b3193e7ea7f2193bf02c47587a54fd93 files=cmd/gc/provider_owned_native_mirror_test.go
merge_state: clean (origin/main@141b2f8bf5b201298a3bfd6bd04029880a8bbb8f)
gate_base_kind: current-tip
merge_validation: clean materialized merge built/vetted; merge-time CI/authority still required.

## Test evidence

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-a01pv3q2.Cl9fKV --base 141b2f8bf5b201298a3bfd6bd04029880a8bbb8f --bead-json /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.c3/evidence; launched detached through the isolation wrapper. Phases: unit (make -k check), acceptance, integration-packages, integration-full, integration-latency. The runner supplies forced fresh remote execution and the registered latency split.
test_cmd_scope: full-suite
test_counts: PASS=160180 FAIL=0 SKIP=618 (top-level per-job result lines; repeats across jobs count separately).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.c3/evidence/remote/logs
diff_tests_executed: TestNativeBdProviderMirrorsTheScript PASS in unit-493754ea2d5b4d8858c8.log and integration-packages-bc482d2ae768251ad47f.log; all 20 subtests PASS.
platform_lane_log: n/a (no Windows-tagged owned test).
waiver_ref: none
failure_attribution: none (no failed tests).
heavy_mode: none
ci_lane_run: n/a (no CI configuration changed).
policy_lane: PASS; build/nogo plus format target and make check's shell guards (release-dist-ignore, routed-test-rows, split-topology-rows, residency-boundary).
drift_lane: PASS; make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec, then git diff --exit-code, in a separate fresh view.

skip_justification: No owned skip. diff-owned-tests.py marks only the new guard owned; its shared helpers are new, pure, and referenced only in that test file, with no TestMain/init or side effects. All 322 inspected source sites are UNCHANGED. At the pinned base without this diff, named comparison confirms all 189 cmd/gc unit skips and all 68 integration-package skips pre-existing. The exact native cmd/gc floor command also reproduces all 36 floor skip rows at that base. Other packages cannot import cmd/gc and no production behavior changed. Remaining skips cover disabled live journeys, unavailable optional backends/credentials, absent replay/coverage input, provider capability cases, platform restrictions, and explicit placeholders; the local floor revisits environment-absence rows. Every floor skip has a printed reason; supplemental dispatch context identifies the existing interrupted-abort-scope skip. Detailed inventories, site proofs and comparisons are retained by pointer below.

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 18.63
run_max_load: 40.92
run_mean_load: 27.12
run_readings: 50
Remote execution has no host-load admission; these are the outer runner's host telemetry, not farm test load. Local floor: threshold=15, waited_seconds=60, wait_timed_out=0, run_start_load=14.55, run_max_load=15.4, run_mean_load=14.87, run_readings=7. Latency lane passed both registered budget tests under a clear farm probe.

Compact execution record (large arrays elided; original retained below):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.c3/evidence/remote","gate_base":"141b2f8bf5b201298a3bfd6bd04029880a8bbb8f","gate_head":"a6647701b3193e7ea7f2193bf02c47587a54fd93","admission":{"class":"remote","floor_gib":25.0,"free_gib":100.35506057739258,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"141b2f8bf5b201298a3bfd6bd04029880a8bbb8f","head":"a6647701b3193e7ea7f2193bf02c47587a54fd93","merge":"1ae415b49c5802d3348c677ba151d4e807f6f47c","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"820791712fc1b2f5314325305aff3f9bd696fde2964c3b452c68a9fa7eb9e40b"},"test_exec_bep":{"unit":{"results":427,"remote_executed":427,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":15,"remote_executed":15,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":14758.191,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":{"elided_array":{"items":1,"bytes":982}},"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":60,"wait_timed_out":0,"run_start_load":14.55,"run_max_load":15.4,"run_mean_load":14.87,"run_readings":7,"wait_first_load":16.14,"wait_max_load":16.14,"wait_mean_load":15.39,"wait_readings":3,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216107}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":160180,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestNativeBdProviderMirrorsTheScript PASS (integration-packages-bc482d2ae768251ad47f.log, unit-493754ea2d5b4d8858c8.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

## Required CI job accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-a01pv3q2.Cl9fKV 141b2f8bf5b201298a3bfd6bd04029880a8bbb8f a6647701b3193e7ea7f2193bf02c47587a54fd93 fork; workflow blob 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1; 6 LEAF jobs need a status. check is an aggregator and takes no independent status.

| Leaf job | Account |
|---|---|
| runner-policy | LOCAL-PASS; EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= python3 .github/workflows/scripts/runner_policy.py, exit 0; Blacksmith Linux runners and blacksmith-4vcpu-windows-2025 resolved. |
| changes | LOCAL-PASS; closure tool exit 0; packs, credential_provider and shared filters do not match. |
| credential-provider-windows | NOT-TRIGGERED; tool row: credential_provider filter does not match. |
| pack-gate | NOT-TRIGGERED; tool row: packs filter does not match. |
| windows-lane | LOCAL-PASS; workflow's exact Windows allowlist build/test compile, tools/nogo analyzer build/test compile and all-package Darwin build/test compile commands; detached, load-gated, isolated fresh view; GATE_RUN_EXIT rc=0. Compile evidence only. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner; native Windows runtime test job. |

windows_reach: none for native allowlist test closure; GOOS=windows GOARCH=amd64 go list -mod=readonly -test -deps over that job's own three packages resolved 20 module directories and none of the changed paths. The credential-provider job is not triggered.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

This PASS authorizes PR-open only. The merge authority must require CI / required and the deferred native job to succeed on the exact PR head.

## Retained evidence

Full execution.json retained: 6084 lines; /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.c3/evidence/execution.json; SHA256 bdf7093e592e96fb9656d1941450bd3cb289179d4ec974f64f15e1fb3225e269.

Full skip inventory retained: 4834 lines; /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.c3/evidence/remote/skip-inventory.json; SHA256 8f6af3ed8c06005b383f8e4d1cf78a9958edad38b24555b842a0fb6b134e6d64.

Full skip sites retained: 318 lines; /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.ci-required/skip-sites-resolved.txt; SHA256 e5230f0bbbc21f12510b910717717892309d77da12fcec20da2cdea7aceb1080.

Full shared skip sites retained: 4 lines; /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.ci-required/skip-sites-shared.txt; SHA256 54e473b1500369c8301f29d18859ff03257e95b7dd620549a8810812c20e925a.

Full unit skip comparison retained: 190 lines; /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.ci-required/compare-unit-complete.txt; SHA256 f4eea00b56fc04b65322e28715a621bffced584c0dd29ada6df31efb46804e3d.

Full integration skip comparison retained: 70 lines; /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.ci-required/compare-integration.txt; SHA256 7909d63a6f40977bfbd098a7772d5dfb186d5fc6261db47249924b1747bee12f.

Full floor skip comparison retained: 37 lines; /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.ci-required/compare-cmd-floor-exact.txt; SHA256 20718ca174b4326e6dd20863f0f9837d3b040471accf063729bc34d9f9935a52.

Full floor skip audit retained: 434 lines; /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.ci-required/floor-skip-audit.json; SHA256 e7b04dafd3e406989d52efcae52b04bb509262b70b3873db4db580b0284800b5.

Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.ci-required/closure.txt; SHA256 3b45a7ed4606c7f13380fdbd676e505a3b6acc1d69739ba9c5c655fe0ba232b8.

Full native Windows reach retained: 31 lines; /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.ci-required/windows-native-reach.log; SHA256 4f756c901bd50931603a652642689748cb6fbdbef4ee96d7236d5585a8eabde1.

Full compile lane retained: 345 lines; /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.ci-required/windows-lane-output.txt; SHA256 c11589ed99167cb5988910da2078569b5b918ca27e5fa9172a3384a2ae143b3c.

Full fast lane retained: 197 lines; /var/tmp/gc-ga-a01pv3q2-fast-rbe.log; SHA256 e8bdedf4acc1c6d83086b1d56c6d78c95b6cdeb86cd9769bea4daa810fbf2522.

test_bd: GASCITY_TEST_BD version=v1.3.4 bin=/home/jaword/.local/bd-versions/v1.3.4/bd reports="bd version 1.3.4 (7ef2fd05e: HEAD@7ef2fd05eb0c)" ref_check=match:7ef2fd05e origin=preexisting; pin_source=gate scratch deps.env; displaces=bd version 1.3.2 (9b65b9e19).

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-a01pv3q2.c3/evidence
