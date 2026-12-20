**Verdict:** **PASS**

# Federated custom scale checks — ga-diecfsxa

- Date: 2026-12-20T06:48:49.473149+00:00; remote PR mode; base origin/main; push remote fork.
- Reviewed source: `3520a31ac22948c491d2ef0d702244df068443fa`; reviewer PASS `ga-3k590ico` (round 2); build lineage `ga-i7b6sl`.
- gate_base: `ceb401fc4e48e9f43960a6d7722cd67f6361fde2`; gate_base_kind: current-tip; merge_state: clean (origin/main@ceb401fc4e48e9f43960a6d7722cd67f6361fde2; files: none).
- Canonical merge `168b56005fa15839e12784756778b866cf8b276b`, tree `8d9d5f400c4b585f1a46fd52fa60dc4640e7d149`; merge_validation: this merge result built/vetted and tested here. No rebase.
- Retained evidence: `/var/tmp/gc-gate-ga-diecfsxa.wao1qaxn`; canonical discovery `/var/tmp/gc-heavy-gate/runs/ga-diecfsxa.c3`.
- This refreshes the historical gate at this path for the current reviewed source; old PR #7974 and its branch were not changed.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Closed reviewer PASS explicitly pins this resolved source. No branch-tip substitution, carryover or reviewer-added test repin. |
| 2 | PASS | AC1/4: one shared fan-out predicate serves generic pools, named-session backing pools and allocator reads; per-store goroutines use the caller semaphore without nesting. AC2/5: real multi-valued counts sum city+two active rigs and omit the suspended rig, with aggregate-only legacy clamps. AC3: existing suspended-rig filtering remains symmetric with claims. AC6: deterministic concurrency/semaphore tests pass. AC7: store-set/binding invariants are documented. All 19 owners pass by name in both test profiles. |
| 3 | PASS | Complete five-phase uncached gate, required split-strict workflow verdict, 14 native checks, named owners and audited skips; all required Linux CI jobs also pass. Two native Windows jobs are deferred to PR CI below. |
| 4 | PASS | Zero unresolved HIGH findings. The reviewed architecture sentence naming the worker's suspended-rig helper is a minor wording advisory, disclosed in the PR body for maintainer correction. |
| 5 | PASS | Canonical tree clean after testing. Publication adds only this refreshed gate record; the isolated branch must pass the empty-porcelain guard after that commit and before push. |
| 6 | PASS | `bazel build --config=remote-exec --noremote_local_fallback //...`, including nogo/vet: exit 0, 1531 targets. Exact logs in `c6/units/gate.w1.*.log`. GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc |
| 7 | PASS | One theme: city-scoped custom scale_check store federation. Fifteen source-diff paths contain its Go code/tests, BUILD registration, generated reference text and architecture/gate docs. No stack or cascade; ancestry guard passes with the same-feature lineage: ga-diecfsxa, ga-abn6hxii, ga-1nm1c7h, ga-z1rwpm9, ga-64hgmss, ga-c6p9zc, ga-i7b6sl, ga-drb140. Publication repeats the guards. |

## Runtime evidence

- test_cmd: `gate-criterion3.sh --repo /var/tmp/gc-merge-validate.d5fxtal3 --base ceb401fc4e48e9f43960a6d7722cd67f6361fde2 --bead-json /var/tmp/gc-gate-ga-diecfsxa.wao1qaxn/c3-bead-snapshot.stdout --owned /var/tmp/gc-gate-ga-diecfsxa.wao1qaxn/owned-tagged.stdout --run-dir /var/tmp/gc-gate-ga-diecfsxa.wao1qaxn/c3/evidence`; exact argv/env receipt: `c3-launch.receipt.json`. Unit runs `make -k check`; all acceptance/integration/latency phases follow. Remote test results are uncached, no local fallback, verbose, first attempt; complete commands are in `execution.json`.
- test_cmd_scope: full-suite; test_exec_mode: remote-exec; delta_gate: shadow/full, not applied (no prior gate-PR record).
- test_counts: 167915 PASS / 0 FAIL / 630 SKIP across 608 main/native logs, top-level result lines, repeated jobs counted separately. Native floor's 24/0/16 is already included.
- split_strict_counts (separate lane): 21118 PASS / 385 known-baseline FAIL / 155 SKIP across 30 logs. All 385 failing names are on the unchanged known-failure lists; unknown=0. Workflow verdict: ratchet PASS, combined caps PASS, new failures=0, missing reports=0. This is the workflow's baseline policy, not an attribution or waiver. `strict-failure-baseline-audit.json`, `split-strict-summary.md`, and `split-strict-verdicts.log` retain the proofs.
- All lanes combined: 189033 PASS / 385 known-baseline FAIL / 785 SKIP top-level lines across 638 logs. All 19 diff-owned tests PASS in both main and split-strict logs; no owned FAIL/SKIP/MISSING.

| Phase | Result actions | Remote executed | Cached | Other strategy | Retried |
|---|---:|---:|---:|---:|---:|
| unit | 452 | 452 | 0 | 0 | 0 |
| acceptance | 26 | 26 | 0 | 0 | 0 |
| integration-packages | 98 | 98 | 0 | 0 | 0 |
| integration-full | 17 | 17 | 0 | 0 | 0 |
| integration-latency | 1 | 1 | 0 | 0 | 0 |
| split-strict | 30 | 30 | 0 | 0 | 0 |

- test_exec_bep: `c3/evidence/remote/{phase}.bep.json` and `remote/split-strict/split-strict.bep.json`; all windows valid, terminal verdicts present. Independently rehashed 1248 remote log/XML artifacts (1188 main + 60 strict).
- rbe_state: worker pins match, rc marker present, kill switch absent, client cert valid; raw metadata retained in execution.json. fallback_reason: none. admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 49.79627990722656, "waited_seconds": 0.001}.
- farm_test_seconds: 14764.57; heavy_mode: none; owned_topup: none.
- floor_topup: complete, 14/14 exit 0. load_threshold=15; load_waited_seconds=0; load_wait_timed_out=0; run_start_load=12.18; run_max_load=14.27; run_mean_load=13.54; run_readings=7. Remote slot released before the floor.
- latency_leg: measured, complete, exit 0; both budget tests PASS. Probe/window: GATE_FARM_PROBE waiting waited=0s load1=60.08 load5=64.45 load15=33.34 cpus=32 threshold=50 max_wait=600s; GATE_FARM_PROBE verdict=clear waited=20s load1=43.02 load5=60.28 load15=32.63 cpus=32 threshold=50 max_wait=600s; GATE_FARM_PROBE window readings=8 max_load1=43.02 over_threshold=0 threshold=50.
- split_strict: required, result=pass, 30 shard actions over the plan's two targets; no evidence errors. Its own source workflow verdict is the judge.
- skip_inventory / skip_justification: 614 main-farm + 74 native + 198 strict rows (including subtests) resolve to 320 unchanged source sites, untouched functions/skip lines, and no shared hunk in any skipped file. Required environment-absence top-ups ran. The four private test helpers fanOutProbe/newFanOutStoreFixture/writeFanOutCount/markFanOutRig are referenced only by their owned file; its globals are inert constants/types, with no new init/shared state. The other shared hunk imports filepath, already in the binary. Neither can reach skipped neighbours or other packages. Scale-check changes do not alter the unchanged profile/tool/platform/namespace/quarantine skip guards. The one strict-only site explicitly needs an unprojected raw engine (sling_typed_deps_test.go:367). Raw reasons, reference/site proofs and inventories are retained in skip-summary.json, skip-site-map.json and skip-sites.stdout. One empty inventory reason was recovered from its named parallel raw-log context (dispatch call_budget_test.go:537, log lines 746/748); canonical logs/inventories were not edited.
- diff_tests_executed (each PASS): TestAppendRigHookStoresExcludesSuspendedRig, TestBuildDemandTargetsGoldenAgainstInlineLoop, TestBuildDesiredState_CityScopedCustomScaleCheckSumsEveryActiveStore, TestCityScopedFanOutProbesBindEachProbeToItsOwnStore, TestCityScopedFanOutProbesIncludesCityAndNonSuspendedRigsOnly, TestCityScopedFanOutRigEnvFailureContributesZeroAndIsNeverRunUnderCityEnv, TestCustomScaleCheckFanOutProbesSkipsUnscopedAgent, TestEvaluatePendingPoolsFanOutPrefixesEachProbeWithItsOwnDoltEndpoint, TestEvaluatePendingPoolsFanOutRecoversPanickingProbe, TestEvaluatePoolFanOutSumBestEffortOnProbeError, TestEvaluatePoolFanOutSumClampsAggregateOnce, TestEvaluatePoolFanOutSumNewDemandLeavesAggregateUnclamped, TestEvaluatePoolFanOutSumRealRunnerSumsEachStoresOwnCount, TestEvaluatePoolFanOutSumRunsProbesConcurrently, TestEvaluatePoolFanOutSumSharesCallerSemaphoreNotNested, TestEvaluatePoolFanOutSumSumsAcrossProbes, TestRunCustomScaleChecks_CityScopedCustomScaleCheckSumsEveryActiveStore, TestRunCustomScaleChecks_CityScopedRigEnvFailureIsPartial, TestRunCustomScaleChecks_UnscopedAgentReadsOwnStoreOnly. Exact per-job lines: independent-test-evidence.stdout and strict-by-name.stdout.
- waiver_ref: none; failure_attribution: none; ci_lane_run: n/a (no CI-config diff); platform_lane_log: n/a (no platform-only owned test).
- Functional smoke: full acceptance/integration scenarios and the real-runner multistore-count tests. Tutorial/process evidence is retained in tutorial-smoke-results.json.
- test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.d5fxtal3/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'

```text
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```

## Fast lane and required CI

Formatting (pinned make fmt-check), full nogo/lint, four shell guards, active hooks, BUILD regeneration/drift, and CGO_ENABLED=0 make check-schema all PASS in separate fresh views. No lane rewrote the suite's scratch. Exact commands/receipts are retained. Known-red precheck: proceed, check-routed-test-rows green. Static docs lane's initial waiting unit ran no command and was stopped before executing; its normal static wrapper run passed.

```text
GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.d5fxtal3 head=168b56005fa1 tree=8d9d5f400c4b dir=/var/tmp/gc-fresh-tree.LOargv modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.d5fxtal3,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.LOargv
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.d5fxtal3 head=168b56005fa1 tree=8d9d5f400c4b dir=/var/tmp/gc-fresh-tree.3SiBef modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.d5fxtal3,bazel-out
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.3SiBef
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.d5fxtal3 head=168b56005fa1 tree=8d9d5f400c4b dir=/var/tmp/gc-fresh-tree.myFGlD modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.d5fxtal3,bazel-out
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.myFGlD
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.d5fxtal3 head=168b56005fa1 tree=8d9d5f400c4b dir=/var/tmp/gc-fresh-tree.TM0eT7 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.d5fxtal3,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.TM0eT7
```

- ci_required_closure: `python3 ci_required_triggers.py /var/tmp/gc-merge-validate.d5fxtal3 ceb401fc4e48e9f43960a6d7722cd67f6361fde2 3520a31ac22948c491d2ef0d702244df068443fa fork`; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; 6 LEAF jobs. Raw tool output: ci-closure.stdout. Aggregate check takes no independent status.

| Job | Accounting | Evidence |
|---|---|---|
| changes | LOCAL-PASS | Closure tool exit 0: shared filter MATCH internal/config/config.go, suite_mode full, pack/credential jobs triggered. |
| runner-policy | LOCAL-PASS | Actual workflow command with pull_request/quad341/empty FORCE_BLACKSMITH and temp GITHUB_OUTPUT, exit 0; ci-runner-policy receipt/stdout/stderr. |
| windows-lane | LOCAL-PASS | Exact workflow Windows build+test compilation, nested nogo-module build+test compilation, and Darwin build+test compilation all exit 0; ci-windows-lane and per-step scripts/receipts. Compilation only. |
| pack-gate | LOCAL-PASS | Git registry host probe exit 0; exact pin-check and live-registry smoke commands/step env, exit 0; ci-pack-gate, pack-probe, pack-gate-step scripts. |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | Its own reach helper exit 0 with empty result; no Windows-only owner. Native execution belongs to PR CI. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Separate job-specific closure over its allowlist plus herdr step under plain/integration tags, cgo=0; reached internal/config/config.go. Both lists plus herdr are included. Plain/integration Windows vet over the complete package selection exits 0; native execution remains deferred. windows-native-reach.json, windows-reach-vet.result.json and closure logs. |

- windows_reach: credential-provider-windows=none; windows-lane-test=internal/config/config.go. Both native test lists and the separate herdr step are included; the earlier incomplete closure is retained explicitly as windows-native-reach.incomplete.json, never used as the final proof. Required Windows vet over every selected package passes under plain and integration tags (windows-reach-vet.result.json).
- deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner); not_covered: none; host_gaps: none.
- Local CI jobs ran sequentially, each detached and through fresh-tree/base-pin/load/isolation. Gate PASS authorizes opening the PR. Merge authority must require CI / required and both deferred jobs green on its exact head.

```text
runner-policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.d5fxtal3 head=168b56005fa1 tree=8d9d5f400c4b dir=/var/tmp/gc-fresh-tree.qA2BwD modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.d5fxtal3,bazel-out
runner-policy: GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.qA2BwD
runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.45 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=11.45 wait_max_load=11.45 wait_mean_load=11.45 wait_readings=1 read_errors=0
runner-policy: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-diecfsxa.wao1qaxn/ci-local/telemetry/gate.w1-634991 sweeps=1 gaps=0 source_errors=0 unsupported=6 bytes=5815 overhead_cpu_ms=34
windows-lane: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.d5fxtal3 head=168b56005fa1 tree=8d9d5f400c4b dir=/var/tmp/gc-fresh-tree.GtTTyK modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.d5fxtal3,bazel-out
windows-lane: GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.GtTTyK
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.45 run_max_load=22.64 run_mean_load=18.36 run_readings=8 wait_first_load=11.45 wait_max_load=11.45 wait_mean_load=11.45 wait_readings=1 read_errors=0
windows-lane: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-diecfsxa.wao1qaxn/ci-local/telemetry/gate.w1-638003 sweeps=248 gaps=0 source_errors=0 unsupported=6 bytes=798470 overhead_cpu_ms=2396
pack-gate: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.d5fxtal3 head=168b56005fa1 tree=8d9d5f400c4b dir=/var/tmp/gc-fresh-tree.LaynxQ modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.d5fxtal3,bazel-out
pack-gate: GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.LaynxQ
pack-gate: LOAD_GATE_SUMMARY threshold=15 waited_seconds=270 wait_timed_out=0 run_start_load=14.46 run_max_load=16.66 run_mean_load=15.87 run_readings=5 wait_first_load=22.26 wait_max_load=22.26 wait_mean_load=18.44 wait_readings=10 read_errors=0
pack-gate: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-diecfsxa.wao1qaxn/ci-local/telemetry/gate.w1-1194724 sweeps=150 gaps=0 source_errors=0 unsupported=6 bytes=490304 overhead_cpu_ms=1242
native-Windows reach vet: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.d5fxtal3 head=168b56005fa1 tree=8d9d5f400c4b dir=/var/tmp/gc-fresh-tree.YjirqZ modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.d5fxtal3,bazel-out
native-Windows reach vet: GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.YjirqZ
native-Windows reach vet: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.60 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=11.60 wait_max_load=11.60 wait_mean_load=11.60 wait_readings=1 read_errors=0
native-Windows reach vet: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-diecfsxa.wao1qaxn/ci-reach-vet/telemetry/gate.w1-2506606 sweeps=13 gaps=0 source_errors=0 unsupported=6 bytes=45661 overhead_cpu_ms=121
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-diecfsxa.c3/evidence
