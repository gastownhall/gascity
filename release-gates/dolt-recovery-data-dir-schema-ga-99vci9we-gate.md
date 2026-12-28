# Dolt recovery documentation release gate

**Verdict:** **PASS**

- Deploy bead: ga-99vci9we; build: ga-fca59j; review: ga-3bejqm65.
- Reviewed deploy source: `0e6d59c7c637368a46d9a65acb2ceb66a569038f`.
- Tested merge: `d79217691dbd8fe7adba48b017fe79906ff305cc`.
- DEPLOY_MODE: remote; BASE_REF: origin/main; push remote: fork.
- gate_base: 3aaaf82cd704a2058a09519870a94ec0b4893f17
- gate_base_kind: current-tip
- merge_state: clean (origin/main@3aaaf82cd704)
- merge_validation: merge result built and vetted here; merge authority rechecks the actual landing tree.
- Evidence root: /var/tmp/deploy-ga-99vci9we.5oeEq2
- Evaluated: 2026-12-05T05:49:11.031819+00:00

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Review ga-3bejqm65 records PASS on the exact resolved source above; no review carryover or added-test exception. |
| 2 | Acceptance criteria | PASS | All three guides retain the outside-data-directory rule and schema recovery guidance. Canonical runbook names the crash-loop/root-hash signature, missing leases, expected schema output, server ordering and remote-backed refusal. Siblings link the runbook. Content test passes by name. |
| 3 | Tests and required lanes | PASS | Canonical five-phase suite and all 14 native floor steps pass; one owned test verified. Six CI leaf jobs accounted below; native Windows remains deferred to PR CI. |
| 4 | High-severity findings | PASS | Zero unresolved HIGH findings in the matching review's style, security and specification results. |
| 5 | Clean final branch | PASS | Reviewed source and tested merge were clean; publication commits only this record and verifies the final branch is clean. |
| 6 | Merge validation | PASS | Clean merge onto the pinned base; remote `bazel build --config=remote-exec --noremote_local_fallback //...` and `make vet` (nogo) exit 0. |
| 7 | Single feature theme | PASS | Dolt restore guidance: three documentation files and their one regression test; no unrelated implementation or configuration. |

## Acceptance and source checks

The canonical runbook is `examples/bd/dolt/docs/journal-corruption-recovery.md`. The sibling changes are `docs/troubleshooting/dolt-bloat-recovery.md` and `engdocs/contributors/dolt-maintenance.md`. `acceptance-presence.json` records the checked passages. Manual verification against the pinned merge's `finish_bd_schema_migrations` and city/rig initialization confirms the documented migration entry point and refusal behavior. The regression test is `test/docsync.TestDoltRecoveryDocsCarryDataDirAndSchemaRules`.

Ancestry scope check passed for ga-99vci9we and ga-fca59j. Preflight found no PR for the source. No rebase, source rewrite or waiver was used. No PROJECT_MANIFEST exists in this tree; the supplied release criteria and current TESTING.md/Makefile define the checks.

## Test evidence

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-99vci9we.gSdBgo --base 3aaaf82cd704a2058a09519870a94ec0b4893f17 --bead-json /var/tmp/deploy-ga-99vci9we.5oeEq2/bead.json --owned /var/tmp/deploy-ga-99vci9we.5oeEq2/owned.tsv --run-dir /var/tmp/deploy-ga-99vci9we.5oeEq2/criterion3/evidence

test_cmd_scope: full-suite
test_counts: PASS=162829 FAIL=0 SKIP=624
diff_tests_executed: TestDoltRecoveryDocsCarryDataDirAndSchemaRules PASS (unit-0bd6b0411e995bacc1c1.log)
test_log_dir: /var/tmp/deploy-ga-99vci9we.5oeEq2/criterion3/evidence/remote/logs
waiver_ref: none
failure_attribution: none
heavy_mode: none
test_exec_mode: remote-exec
test_exec_bep: /var/tmp/deploy-ga-99vci9we.5oeEq2/criterion3/evidence/remote/ (the five BEP files named below)
fallback_reason: none
farm_test_seconds: 14071.592
admission: {"class":"remote","floor_gib":25.0,"free_gib":57.44822692871094,"waited_seconds":0.001,"cap":2}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
owned_topup: none
floor_topup: complete; 14/14 steps exit 0; remote slot released before native floor
floor_topup.load: {"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":10.54,"run_max_load":15.01,"run_mean_load":13.83,"run_readings":7,"wait_first_load":10.54,"wait_max_load":10.54,"wait_mean_load":10.54,"wait_readings":1,"read_errors":0}
latency_leg: measured under clear probe; TestGcBdLatencyBudget PASS; TestGcSeatHookLatencyBudget PASS; attempt 1; threshold 50, 9 window readings, max load1 44.30, zero over threshold
delta_gate: shadow; full-suite; decision full, reason not-gate-pr (no PR record); no narrowing
split_strict: not-required, ok=true; no changed path matches the workflow's 17 storage globs
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-tagged owned test)

| Phase BEP | Fresh remote actions | Cached / retried | Result |
|---|---:|---|---|
| unit.bep.json | 429 | 0 / 0 | PASS |
| acceptance.bep.json | 25 | 0 / 0 | PASS |
| integration-packages.bep.json | 87 | 0 / 0 | PASS |
| integration-full.bep.json | 16 | 0 / 0 | PASS |
| integration-latency.bep.json | 1 | 0 / 0 | PASS |

All 558 actions have valid phase windows and terminal PASS verdicts. Independent audit verified all 1,116 retained log/XML digests. Counts are the evidence reader's result events summed across jobs, including native floor logs; a test run in multiple jobs contributes multiple events.

skip_inventory: 610 farm skip rows (514 other, 96 environment absence) plus 72 native skip rows, including subtests. No skip belongs to test/docsync. All 319 distinct source sites resolve on the actual tested merge and are UNCHANGED, with zero shared hunks; native skips add no further sites. The only changed Go hunk adds the owned test; no production or shared helper Go body changed. Remaining reasons are unchanged tier selection, platform/capability/fixture restrictions and absent optional environments. Environment-absence rows received the canonical native floor; all floor steps exit 0. No owned SKIP, FAIL or MISSING result.

Full complete execution record retained: /var/tmp/deploy-ga-99vci9we.5oeEq2/criterion3/evidence/execution.json; SHA256 ccde69ef37fba30e1bb3b1255e8bc5dee5f9e41277d07677dd893a6560099be3.
Full phase and artifact digest audit retained: /var/tmp/deploy-ga-99vci9we.5oeEq2/criterion3/farm-audit.json; SHA256 4cd11dc11007f098497505bc851348981830108aa0229450b27b12ab8cfb2ba9.
Full skip-site summary retained: /var/tmp/deploy-ga-99vci9we.5oeEq2/criterion3/skip-sites-audit.json; SHA256 97603ed49f09288874b27f501ee9649d138128ba277016832e5c5331b4195253.
Full all skip-site proofs retained: /var/tmp/deploy-ga-99vci9we.5oeEq2/criterion3/skip-sites-evidence-merged.txt; SHA256 debbe7587d56724787b18f96aca9fc4653b3e697a72f02b4f772a7d38aa3e54a.
Full native skip inventory retained: /var/tmp/deploy-ga-99vci9we.5oeEq2/criterion3/native-skip-inventory.json; SHA256 21e2f6f19b51c54c5917f2ab84714b902049882dfcef67cf8b4458b211f543b6.
Full independent by-name/count reader output retained: /var/tmp/deploy-ga-99vci9we.5oeEq2/final-by-name.txt; SHA256 d4dd58ca713c60c9581928c1a44a91e43999d334dd6c4886e16f111926f61c2b.

## Fast lanes and CI accounting

policy_lane: make vet with NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback; all four make check shell guards PASS.
format/generated_lane: all eight selected formatter, schema/spec, generated-client, dashboard and lockfile targets PASS.
drift_lane: CI's make bazel-sync (BAZEL_SYNC_FLAGS=--config=remote-exec), then git diff --exit-code; PASS.
known_red_precheck: proceed, nothing-known-red; check-routed-test-rows green (ga-1ptv4jey stale for this tree).
Runtime: ICU74 recorded provenance OK; installed/pinned Dolt 2.6.0; rootless Podman socket and matching cached SQL-server image; paired disabled-Ryuk opt-out. Wrapper explicitly reports PASS-THROUGH, not an isolated clone; every lane uses a separate scratch/fresh view.

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.ga-99vci9we.gSdBgo 3aaaf82cd704a2058a09519870a94ec0b4893f17 0e6d59c7c637368a46d9a65acb2ceb66a569038f fork; workflow_blob=fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs need a status.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact runner_policy.py command, PR_AUTHOR=quad341, EVENT_NAME=pull_request; exit 0; /var/tmp/deploy-ga-99vci9we.5oeEq2/ci-runner-policy-output.txt. |
| changes | LOCAL-PASS | Path-filter/closure command above; exit 0; /var/tmp/deploy-ga-99vci9we.5oeEq2/ci-closure.txt. |
| credential-provider-windows | NOT-TRIGGERED | credential_provider/shared filters do not match. |
| pack-gate | NOT-TRIGGERED | packs/shared filters do not match. |
| windows-lane | LOCAL-PASS | Exact workflow whole-module Windows build/test-link, Windows nogo analyzer build/test-link and macOS build/test-link; exit 0; commands /var/tmp/deploy-ga-99vci9we.5oeEq2/ci-windows-lane.sh; log /var/tmp/deploy-ga-99vci9we.5oeEq2/ci-windows-lane-output.txt. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows runner required. Own Windows/cgo0 default-tag closure: 93 module packages, including the embedded canonical runbook. Whole-module cross-compile and Windows vet of native job roots exit 0; /var/tmp/deploy-ga-99vci9we.5oeEq2/windows-native-reach.json and /var/tmp/deploy-ga-99vci9we.5oeEq2/ci-windows-native-vet-output.txt. |

windows_reach: windows-lane-test reaches examples/bd/dolt/docs/journal-corruption-recovery.md (embedded input); own closure includes both native package lists and the Windows-only selector.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

PASS authorizes PR opening. Merge requires CI / required and the deferred native Windows job green on the exact PR head. The deployer does not merge.

## Load and lane isolation records

`criterion6-output.txt`:

```text
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
```

`fast-output.txt`:

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-99vci9we.gSdBgo head=d79217691dbd tree=3f8c4fb50465 dir=/var/tmp/gc-fresh-tree.dkvfP5 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-99vci9we.gSdBgo,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=3aaaf82cd704a2058a09519870a94ec0b4893f17 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.dkvfP5
LOAD_GATE_SUMMARY threshold=15 waited_seconds=270 wait_timed_out=0 run_start_load=14.63 run_max_load=15.86 run_mean_load=15.86 run_readings=1 wait_first_load=15.99 wait_max_load=16.14 wait_mean_load=15.43 wait_readings=10 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-99vci9we.5oeEq2/fast/telemetry/gate.w1-2071387 sweeps=46 gaps=0 source_errors=0 unsupported=6 bytes=158683 overhead_cpu_ms=408
GATE_BASE_RECORD base=3aaaf82cd704a2058a09519870a94ec0b4893f17 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.dkvfP5
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-99vci9we.gSdBgo head=d79217691dbd tree=3f8c4fb50465 dir=/var/tmp/gc-fresh-tree.jo48yW modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-99vci9we.gSdBgo,bazel-out,bazel-testlogs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=150 wait_timed_out=0 run_start_load=14.37 run_max_load=14.61 run_mean_load=14.31 run_readings=7 wait_first_load=16.10 wait_max_load=16.46 wait_mean_load=15.73 wait_readings=6 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-99vci9we.5oeEq2/fast/telemetry/gate.w1-3032926 sweeps=212 gaps=0 source_errors=0 unsupported=6 bytes=708447 overhead_cpu_ms=1554
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-99vci9we.gSdBgo head=d79217691dbd tree=3f8c4fb50465 dir=/var/tmp/gc-fresh-tree.5kJCT6 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-99vci9we.gSdBgo,bazel-out,bazel-testlogs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.97 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.97 wait_max_load=13.97 wait_mean_load=13.97 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-99vci9we.5oeEq2/fast/telemetry/gate.w1-340542 sweeps=11 gaps=0 source_errors=0 unsupported=6 bytes=43009 overhead_cpu_ms=112
```

`criterion3-output.txt`:

```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.82 run_max_load=14.91 run_mean_load=12.57 run_readings=48 wait_first_load=12.82 wait_max_load=12.82 wait_mean_load=12.82 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-99vci9we.5oeEq2/criterion3/telemetry/gate.w1-604900 sweeps=1442 gaps=0 source_errors=0 unsupported=6 bytes=4946137 overhead_cpu_ms=9970
```

`ci-runner-policy-output.txt`:

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-99vci9we.gSdBgo head=d79217691dbd tree=3f8c4fb50465 dir=/var/tmp/gc-fresh-tree.U5rRQo modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-99vci9we.gSdBgo,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.36 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.36 wait_max_load=13.36 wait_mean_load=13.36 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-99vci9we.5oeEq2/ci-runner-policy/telemetry/gate.w1-3889418 sweeps=1 gaps=0 source_errors=0 unsupported=6 bytes=5481 overhead_cpu_ms=30
```

`ci-windows-lane-output.txt`:

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-99vci9we.gSdBgo head=d79217691dbd tree=3f8c4fb50465 dir=/var/tmp/gc-fresh-tree.tP3i0P modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-99vci9we.gSdBgo,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.93 run_max_load=19.63 run_mean_load=17.92 run_readings=7 wait_first_load=12.93 wait_max_load=12.93 wait_mean_load=12.93 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-99vci9we.5oeEq2/ci-windows-lane/telemetry/gate.w1-3914013 sweeps=226 gaps=0 source_errors=0 unsupported=6 bytes=716368 overhead_cpu_ms=1821
```

`ci-windows-native-vet-output.txt`:

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-99vci9we.gSdBgo head=d79217691dbd tree=3f8c4fb50465 dir=/var/tmp/gc-fresh-tree.TgThcS modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-99vci9we.gSdBgo,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=180 wait_timed_out=0 run_start_load=14.53 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=17.79 wait_max_load=18.31 wait_mean_load=16.58 wait_readings=7 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/deploy-ga-99vci9we.5oeEq2/ci-windows-native-vet/telemetry/gate.w1-851138 sweeps=11 gaps=0 source_errors=0 unsupported=6 bytes=37546 overhead_cpu_ms=105
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/deploy-ga-99vci9we.5oeEq2/runs/ga-99vci9we.c3/evidence
