**Verdict:** **PASS**

# Reserved dispatch capacity — fresh re-gate

Date: 2026-12-27T19:49:24.397945+00:00
Deploy bead: ga-2u6yhf9v; review: ga-09emkh4i; feature: ga-1ocm3f; contract tests: ga-witkm9.
Reviewed source: `23ab368447705b5da944eddaa7abeb0bffbf9897` (`builder/ga-dkhzvsi8` is provenance only).
Gate base: `8c18b46cb2c30f648d7bae165338efcaf003691f`; materialized merge: `c62dbb7aca814a29706dfea77563176d2260e68f`; tree: `81c923a7ac1cc0fc080d6263746ee05a65560365`.
Publish target: existing gastownhall/gascity PR #10267, fork branch `deploy/ga-0othh8fc-gate`. No second PR.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-09emkh4i explicitly approves the exact reviewed source; no reviewer-added tests or unverified carryover used. |
| 2 | Acceptance | PASS — all six capacity tests pass by name; suspension, open-work policy, trigger eligibility and repeat-tick protection pass in unit and integration runs. Shared dispatch gates, cooldown, reload and drain paths remain in use. |
| 3 | Tests | PASS — fresh full-suite command, required split-strict lane, native floor, measured skip comparisons and six-leaf CI accounting below. |
| 4 | Review findings | PASS — no unresolved HIGH findings in the passed review; PR has no human reviews or engagement at the recorded prepublication check. |
| 5 | Clean tree | PASS — reviewed source and validation input trees are clean; this gate record is the sole permitted additional artifact. A clean committed head is checked before publishing. |
| 6 | Merge/build | PASS — clean materialized merge at the pinned base; farm build/nogo succeeded with no local fallback. |
| 7 | One theme | PASS — two reviewed commits, eight files, all reserved dispatch capacity, its tests and documentation; accepted feature/test bead IDs above. |

## Acceptance evidence

Reserved orders receive up to three successful launches independently of the ordinary budget; unused reserved capacity never increases ordinary capacity. The reserved cursor rotates overflow across ticks. Due condition orders consume neither budget, and budget zero introduces no reserved cap. Existing eligibility, suspension, work/tracking gates, cooldown and single-flight checks are shared through fireCandidate.

```text
diff_tests_executed:
  TestOrderDispatchReservedCapacityDoesNotConsumeOrdinaryBudget PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-10cc7795c0ec199a5530.log)
  TestOrderDispatchReservedCapacityIsCappedAtThree PASS (integration-packages-568812e4d525bdd1f974.log, unit-f679cd2551fcc64525aa.log)
  TestOrderDispatchReservedDueConditionOrderTakesNoReservedSlot PASS (integration-packages-bc482d2ae768251ad47f.log, unit-4d20b3d28497f844aa39.log)
  TestOrderDispatchReservedLaneAddsNoCapWithoutBudget PASS (integration-packages-18745ddf7d62465654f5.log, unit-2ef13e1b6898c5544764.log)
  TestOrderDispatchReservedOverflowRotatesAcrossTicks PASS (integration-packages-cb110414c557c0928e82.log, unit-2bde55fab377f50b4739.log)
  TestOrderDispatchReservedUnusedCapacityDoesNotIncreaseOrdinaryBudget PASS (integration-packages-75f7330b9b673df65e4f.log, unit-23e7d9fc763496dd8095.log)
GATE_TEST_EVIDENCE_RESULT ok: 6 diff-owned tests verified by name
```
Full acceptance preservation results retained: 8 lines; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/proof/acceptance-preservation-results.txt; SHA256 d1eb639344e5dcb32cdd259494317aab462e06b55f3fd14c37b1aab01ad6cbf1.

## Execution and provenance

```text
merge_state: clean (origin/main@8c18b46cb2c30f648d7bae165338efcaf003691f)
gate_base_kind: current-tip
merge_validation: merge authority validates the current merge/CI state; this record is pinned to the materialized merge above.
criterion_6_cmd: bazel build --config=remote-exec --noremote_local_fallback //... (rc=0)
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
format_lane: make fmt-check via pinned golangci-lint 2.14.0 (rc=0)
policy_lane: make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix'; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; make check-hooks (all rc=0)
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code (rc=0)
fast_lane: PASS before suite; each lane used its own fresh committed view and pinned gate base.
test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-2u6yhf9v.lkzx4a7k --base 8c18b46cb2c30f648d7bae165338efcaf003691f --bead-json /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=171148 FAIL=0 SKIP=626
test_counts_unit: top-level result lines summed per job; these are not distinct test functions.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/evidence/remote/logs
test_exec_bep: {"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: none
admission: {"class":"remote","floor_gib":25.0,"free_gib":65.33295059204102,"waited_seconds":0.002,"cap":2}
farm_test_seconds: 15571.508
heavy_mode: none (computed classifier)
delta_gate: shadow; full run, not-gate-pr, applied=false. No affected-test narrowing.
split_strict: required; pass; 30 shards; 2 targets; workflow verdict step rc=0; no evidence errors.
latency_leg: complete; both budget tests PASS under clear probe; no deferred latency work.
owned_topup: none required
floor_topup: complete; 14 steps, all rc=0; native log directory /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/evidence/remote/floor-logs; remote slot released before floor.
floor_topup.load: {"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":47.15,"run_max_load":84.86,"run_mean_load":63.24,"run_readings":27,"wait_first_load":77.38,"wait_max_load":79.1,"wait_mean_load":65.72,"wait_readings":21,"read_errors":0}
skip_inventory: canonical farm inventory 610 event rows (including subtests); full farm+floor inventory retained by pointer below.
failure_attribution: none (no failed test results)
waiver_ref: none; no gascity waiver path used.
ci_lane_run: n/a (no CI-configuration change)
platform_lane_log: n/a (no Windows-only owned tests)
uncovered_criteria: none
post_merge_criteria: none
```
Full full execution record retained: 6212 lines; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/evidence/execution.json; SHA256 eea2a06d971165470f56b70e335ec6fb1a42e81b8b0c9369ae85c88d2262a931.
Full independent by-name readback retained: 12 lines; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/proof/by-name-readback.txt; SHA256 90128bee13ebf0934cac901a80bcb18cd0af2500e44e251f02d12d12f2be7bed.

## Skip evidence

skip_justification: All 318 unique printed skip sites are outside changed hunks and unchanged functions. Both default and integration test-binary import graphs were measured for 41 packages: only cmd/gc reaches the shared test hunks. Those hunks are the strings import and countCallsWithPrefix helper in order_dispatch_reserved_test.go; the helper is used by the six added tests. The unchanged cmd/gc skips were nevertheless measured at the pinned base, separately for each actual command/variant. Other skip guards concern unchanged platform, tool, opt-in, subprocess-helper or provider-contract conditions; their binaries cannot import the changed dispatch implementation, and the other production-file diffs are comments.

```text
baseline_variant: unit //cmd/gc:gc_test
COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
baseline_variant: integration-packages //cmd/gc:gc_test
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a13, head rbe-a05)
COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
baseline_variant: unit //cmd/gc:gc_sim_exec_test
COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
baseline_variant: native floor-0.log
COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
BASE remote evidence: 60 fresh remote test actions; no cached/retried/failed actions. Native measurement uses the actual floor environment and umask 0022.
```
Full skip inventory retained: 5474 lines; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/proof/all-skip-inventory.json; SHA256 2d367e138bc805f385b0a251ce729eff446a7e6fb5aabab0c9d1e7c6d5044a8c.
Full skip site proof retained: 341 lines; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/proof/all-skip-sites-proof-v2.txt; SHA256 c32a640afba59d6c2126c0868f57f172cb261d9931c57712023e1a75812610b8.
Full skip import closures retained: 3312 lines; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/proof/skip-import-closures.json; SHA256 f59d3b0b1976c6edc5aa1375dad849bfd3fdd484ef1be3661aa6756812f236e4.
Full base comparison index retained: 245 lines; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/proof/base-skip-measurements.json; SHA256 4dc9a6fa061f9180eb4a66128b07e54ffee919976c10eb2ca893c6e40550cfbf.

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-2u6yhf9v.lkzx4a7k 8c18b46cb2c30f648d7bae165338efcaf003691f 23ab368447705b5da944eddaa7abeb0bffbf9897 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/runner-policy.log; rc=0 |
| changes | LOCAL-PASS | ci_required_triggers.py /var/tmp/gc-merge-validate.ga-2u6yhf9v.lkzx4a7k 8c18b46cb2c30f648d7bae165338efcaf003691f 23ab368447705b5da944eddaa7abeb0bffbf9897 fork; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/closure.txt; rc=0 |
| credential-provider-windows | DEFERRED-TO-PR-CI | reason=non-linux-runner; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/credential-windows-reach.stdout |
| pack-gate | LOCAL-PASS | both exact workflow run blocks; script /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/pack-gate.sh; live registry env GC_TEST_GASCITY_PACKS_REGISTRY=main; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/proof/pack-gate/output.txt; rc=0 |
| windows-lane | LOCAL-PASS | four exact workflow run blocks; script /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/windows-lane.sh; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/proof/windows-lane/output.txt; rc=0 |
| windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/native-windows-reach.json |

windows_reach (credential-provider-windows): none; canonical reach command rc=0.
windows_reach (windows-lane-test): internal/config/config.go, internal/orders/order.go; computed from its own allowlist, Windows-only list and herdr suffix-step closure with CGO_ENABLED=0. Full-module Windows builds/test links passed; runtime execution remains deferred.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner).
not_covered: none.
Merge requires CI / required green on the refreshed head and success of both deferred native Windows jobs.
Full CI accounting retained: 59 lines; /var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/accounting.json; SHA256 2d3052d86ab500066710127bc1b623a316cd23bfbd9a37bebab0940e63b7d946.

## Load and isolation receipts

```text
format:
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-2u6yhf9v.lkzx4a7k head=c62dbb7aca81 tree=81c923a7ac1c dir=/var/tmp/gc-fresh-tree.JTLlyQ modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-2u6yhf9v.lkzx4a7k,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=8c18b46cb2c30f648d7bae165338efcaf003691f knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.JTLlyQ
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=83.88 run_max_load=116.48 run_mean_load=101.28 run_readings=25 wait_first_load=74.26 wait_max_load=83.88 wait_mean_load=65.81 wait_readings=61 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-2u6yhf9v-20261227.5khxoomt/fast-format/telemetry/gate.w1-4096070 sweeps=756 gaps=7 source_errors=0 unsupported=6 bytes=2685049 overhead_cpu_ms=9394
policy:
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-2u6yhf9v.lkzx4a7k head=c62dbb7aca81 tree=81c923a7ac1c dir=/var/tmp/gc-fresh-tree.1yL9rW modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-2u6yhf9v.lkzx4a7k,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=8c18b46cb2c30f648d7bae165338efcaf003691f knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.1yL9rW
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=63.24 run_max_load=67.18 run_mean_load=66.20 run_readings=3 wait_first_load=79.75 wait_max_load=86.20 wait_mean_load=56.17 wait_readings=61 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-2u6yhf9v-20261227.5khxoomt/fast-policy/telemetry/gate.w1-436837 sweeps=119 gaps=2 source_errors=0 unsupported=6 bytes=435502 overhead_cpu_ms=1460
drift:
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-2u6yhf9v.lkzx4a7k head=c62dbb7aca81 tree=81c923a7ac1c dir=/var/tmp/gc-fresh-tree.nVhICF modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-2u6yhf9v.lkzx4a7k,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=8c18b46cb2c30f648d7bae165338efcaf003691f knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.nVhICF
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=67.34 run_max_load=83.94 run_mean_load=79.03 run_readings=3 wait_first_load=69.65 wait_max_load=126.50 wait_mean_load=92.85 wait_readings=61 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-2u6yhf9v-20261227.5khxoomt/fast-drift/telemetry/gate.w1-2409787 sweeps=117 gaps=0 source_errors=0 unsupported=6 bytes=409203 overhead_cpu_ms=1658
suite:
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=82.70 run_max_load=154.05 run_mean_load=90.38 run_readings=99 wait_first_load=82.70 wait_max_load=82.70 wait_mean_load=82.70 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=degraded reason=governor mode=on mode_source=default mode_word=- dir=/var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/telemetry/gate.w1-227969 sweeps=2923 gaps=25 source_errors=0 unsupported=6 bytes=8500389 overhead_cpu_ms=20649
Windows compile:
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-2u6yhf9v.lkzx4a7k head=c62dbb7aca81 tree=81c923a7ac1c dir=/var/tmp/gc-fresh-tree.zbnrX0 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-2u6yhf9v.lkzx4a7k,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=50.89 run_max_load=61.07 run_mean_load=52.29 run_readings=35 wait_first_load=81.06 wait_max_load=122.52 wait_mean_load=85.50 wait_readings=61 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/windows-lane/telemetry/gate.w1-1882930 sweeps=1067 gaps=0 source_errors=0 unsupported=6 bytes=3549475 overhead_cpu_ms=12164
pack compatibility:
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-2u6yhf9v.lkzx4a7k head=c62dbb7aca81 tree=81c923a7ac1c dir=/var/tmp/gc-fresh-tree.TEjfbI modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-2u6yhf9v.lkzx4a7k,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=63.16 run_max_load=65.70 run_mean_load=63.93 run_readings=8 wait_first_load=56.20 wait_max_load=81.69 wait_mean_load=57.60 wait_readings=61 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.ci-required/pack-gate/telemetry/gate.w1-286608 sweeps=255 gaps=0 source_errors=0 unsupported=6 bytes=857044 overhead_cpu_ms=2972
BASE comparisons:
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=77.27 run_max_load=94.68 run_mean_load=82.10 run_readings=36 wait_first_load=52.24 wait_max_load=79.11 wait_mean_load=52.14 wait_readings=61 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/base-skip-run/telemetry/gate.w1-574886 sweeps=1090 gaps=0 source_errors=0 unsupported=6 bytes=3607451 overhead_cpu_ms=12886
BASE native:
LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=70.99 run_max_load=77.49 run_mean_load=74.78 run_readings=8 wait_first_load=85.85 wait_max_load=86.10 wait_mean_load=82.11 wait_readings=21 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-heavy-gate/runs/ga-2u6yhf9v.c3-evidence/base-skip-run/telemetry/gate.w1-2108949 sweeps=241 gaps=1 source_errors=0 unsupported=6 bytes=819658 overhead_cpu_ms=3155
```

## Same-PR publication boundary

ancestry_scope: PASS against origin/main@974c790fd73bee4be74aee27f16089f0f26d638d with accepted ga-2u6yhf9v, ga-1ocm3f and ga-witkm9; cascade/ID-free resolvers completed.

The mayor authorizes one push_deploy_update call only, after this gate passes, to fork deploy/ga-0othh8fc-gate with exact expected old head b0c9f501881aedacb82b99a7c23c575f6624949a. The new head must be the reviewed source plus only this gate-record commit. No rebase, no merge of main into the branch, no second PR, no protected same-PR binding metadata, and no pre-push skip claim. GC_PREPUSH_SUITE=rbe keeps the normal push hook on the farm. Fresh engagement/head and pr-push guards, reviewed-source presence and record-size checks precede the call; exact new-head readback, clearance and verified merge-request follow it.
The rebase post guard does not apply: the deployer rebased nothing. Retained git range-diff shows the first real commit identical and the second changed only in generated-doc context next to strict_pool_route_visibility. Only the old one-file, 113-line gate-record commit is replaced. Evidence: /var/tmp/gc-gate-ga-2u6yhf9v-20261227.5khxoomt/source-refresh-range-diff.txt; authority: mayor mail gcg-50590721 and the recorded exact-lease decision.
Post-publication target/head/clearance/mail verification is recorded on ga-2u6yhf9v before its work is reported complete. Merge authority remains MPR.
