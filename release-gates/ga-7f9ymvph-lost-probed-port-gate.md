# Lost-probed-port fixture release gate

**Verdict:** **PASS**

bead: ga-7f9ymvph; build_bead: ga-0qsnqrew; review_bead: ga-9l4dhcir; evaluated: 2026-12-06T05:00:13.592677+00:00
reviewed_commit: 2a219bda17627654a417dfc9a7b03f158ed836fb
merge_state: clean (origin/main@cef6ca2d74710a1017b5210ef664b8f859ac20c5)
gate_base_kind: current-tip
merge_head: c9a86374315f4cf2e9888c297f05e10a39b460c0

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer verdict PASS at the resolved reviewed commit; no carryover or reviewer-added tests. |
| 2 | PASS | Both owned integration tests pass by name. Static diff confirms kernel-assigned LocalAddr, reserved-port redraw bounded at 20, platform probe and cleanup retained, plain client socket, unchanged pickUnreservedTestDoltPort, and new test appended last. Bead shard-separation guard PASS by name. |
| 3 | PASS | Fresh complete canonical suite, native floor and split-strict verdicts pass; named owned results, skip audit and required-CI accounting below. |
| 4 | PASS | No unresolved HIGH review finding. Minor test limitations retained below. |
| 5 | PASS | Clean implementation tree; publication adds only this gate record. Final clean status is checked before push. |
| 6 | PASS | Pinned clean merge: bazel build --config=remote-exec --noremote_local_fallback //... builds/vets all 1526 targets. CLI downloaded from that build and gc version exits 0 (dev). |
| 7 | PASS | One fixture theme, one source file: internal/beads/zz_lost_dolt_port_integration_test.go. |

policy_lane: PASS; make lint via gate-base.sh run on fresh merge-tree view; tagged nogo explicitly builds //internal/beads:beads_test with --define=gotags=integration. Format/schema/docs tests, shell guards and trusted-base storeclass census/growth PASS before the suite.
drift_lane: PASS; fresh-tree make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec, git diff --exit-code.
fast_lane: all six lanes plus storeclass passed before suite launch; command plan and full logs retained below.

heavy_mode: none (heavy-composite-gate.sh classify).
```text
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```
container_runtime_setup: owned tests use local Dolt processes on the farm; no container prerequisite. Native floor uses the runner’s pinned bd v1.3.4 and unmodified host library loader.
test_cmd_scope: full-suite
test_cmd: gate-detached-run.sh -> gate-criterion3.sh --repo MERGE_SCRATCH --base GATE_BASE --bead-json bead.json --owned diff-owned.txt --run-dir evidence; exact argv retained in criterion3-launch-command.json.
phases: unit //...; acceptance; integration-packages; full integration excluding the two latency tests; dedicated integration-latency; required split-strict. Every farm phase uses --config=remote-exec --nocache_test_results --noremote_local_fallback; no narrowed-suite substitution.
test_counts: 163366 PASS, 0 FAIL, 624 SKIP (canonical main/floor result lines, as gate-test-evidence.py counts them).
diff_tests_executed: TestHoldLostPortWithClientSocketTakesAKernelChosenPort PASS; TestStartTestDoltServerSurvivesALostProbedPort PASS; both in the fresh integration-packages phase.
TestBeadsShardsKeepHeavyTestsApart: PASS (0.08s), explicit verbose fast-lane log.
latency_leg: measured, attempt 1, clear probe; both latency-budget tests PASS. Farm threshold 50, waited 30s, clear load1 46.87; no over-threshold reading in measured window.
split_strict: PASS, 30/30 shards report, 2 targets; workflow verdict_rc=0; combined line caps PASS and zero new failing tests. Raw counts (separate known-failure lane): {"PASS":20863,"FAIL":382,"SKIP":155}; its baselined FAIL lines are expected and are not ordinary-suite failures.
test_exec_mode: remote-exec; test_exec_bep: 561 main-phase plus 30 split-strict results; remote, no cached flags, attempt 1, phase windows valid.
farm_test_seconds: 15897.616; fallback_reason: none; owned_topup: none; floor_topup: complete, 14/14 steps exit 0.
admission: {"class":"remote","floor_gib":25.0,"free_gib":60.641300201416016,"waited_seconds":0.001,"cap":2}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
load_threshold: 15; load_waited_seconds: 60; load_wait_timed_out: 0; run_start_load: 14.51; run_max_load: 51.02; run_mean_load: 33.63; run_readings: 11 (native floor; remote suite has no host load wait).
delta_gate: shadow/full, not-gate-pr; no narrowing applied.
waiver_ref: none; failure_attribution: none (no ordinary-suite failure).
skip_inventory: 880 audit events including split-strict; 320 unchanged skip locations; zero owned SKIPs. Every event has its source site, reason and shared-input reach proof. Reached cases independently reproduce the same SKIP/reason at the pinned base, with identical phase flags or native-floor command. Other skips are unchanged environment/lane/capability guards outside the changed helper’s reach. Raw logs and canonical record remain unchanged.
ci_lane_run: n/a (no CI-config change); platform_lane_log: n/a (no Windows-tagged owned test).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.c3/evidence/remote/logs; split-strict/logs and floor-logs retained alongside it.

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.CtwaXd cef6ca2d74710a1017b5210ef664b8f859ac20c5 2a219bda17627654a417dfc9a7b03f158ed836fb fork; workflow_blob=fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs need a status. Runner labels resolve to Linux except the two Windows jobs.
ci_required_accounting:

- changes | LOCAL-PASS | closure tool exit 0, suite_mode full, shared filter MATCH; /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.context/ci-jobs/closure.txt
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=file python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.context/ci-jobs/runner-policy-console.log
- windows-lane | LOCAL-PASS | GOOS=windows go build ./...; GOOS=windows go test -count=1 -vet=off -run ^$ -exec /bin/true ./...; Windows tools/nogo analyzers build/tests compile; GOOS=darwin build/tests compile; all exit 0; /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.context/ci-jobs/windows-lane-console.log; individual commands/results in /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.context/ci-jobs/windows-lane-results.json
- pack-gate | LOCAL-PASS | scripts/update-bundled-gastown-pack --check; GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live (CI retry loops unchanged); both exit 0; /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.context/ci-jobs/pack-gate-console.log; individual commands/results in /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.context/ci-jobs/pack-gate-results.json
- credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | windows_reach: none; command, raw closure and exit 0 in /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.context/ci-jobs/windows-reach-results.json
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows_reach: none; command, raw closure and exit 0 in /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.context/ci-jobs/windows-reach-results.json

deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
CI job load observations:
runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=34.37 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=50.56 wait_max_load=50.56 wait_mean_load=34.16 wait_readings=21 read_errors=0
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=601 wait_timed_out=1 run_start_load=80.04 run_max_load=112.10 run_mean_load=104.96 run_readings=11 wait_first_load=35.17 wait_max_load=80.04 wait_mean_load=54.20 wait_readings=21 read_errors=0
pack-gate: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=52.94 run_max_load=68.24 run_mean_load=61.06 run_readings=7 wait_first_load=98.76 wait_max_load=98.76 wait_mean_load=76.13 wait_readings=21 read_errors=0

Final native base-control load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=601 wait_timed_out=1 run_start_load=94.72 run_max_load=96.79 run_mean_load=96.79 run_readings=1 wait_first_load=65.64 wait_max_load=94.72 wait_mean_load=73.23 wait_readings=21 read_errors=0

Coverage limit: the new test pins held-port postconditions; the RED helper is a stub returning zero, not a deterministic TIME_WAIT reproduction. Reserved-port redraw is bounded but not deterministically injected. These are the reviewer’s nonblocking observations, not waived criteria.

Full canonical execution record retained: 6155 lines; /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.c3/evidence/execution.json; SHA256 14a101800e598c03d16d24f96c52a78663c6130e1f9fa2fb444131b446a6fb5e.
Full not-owned skip proofs retained: 46733 lines; /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.context/not-owned-skip-evidence.json; SHA256 6cb0002b772d1b94d3d9559263c50096bb801b4eddb67272dfef2a88afbd8178.
Full fast lane command plan retained: 56 lines; /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.fast/plan.json; SHA256 6db80d8fc77be48ab1186b4a02a67337741332ad5c214c9ea1086da275963ee4.
Full native floor load and steps retained: 1082 lines; /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.c3/evidence/remote/floor-topup.json; SHA256 82e814ded3de6a71231aba26497af337b39b325b3a61f4e6155ea95fe004f952.
Full fast-lane output: /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.fast-run/units/gate.w1.stdout.log. Full criterion-6 output: /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.context/c6-output.txt. Full exact suite launch: /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.context/criterion3-launch-command.json.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-7f9ymvph.c3/evidence
