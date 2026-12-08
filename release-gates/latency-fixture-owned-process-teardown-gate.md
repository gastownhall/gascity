# Release gate: latency fixture process teardown

**Verdict:** **PASS**

bead: ga-d2cw8cnw
review: ga-0ij16zui; original fix carrier: ga-qv68dkl; rework: ga-dv2hy1s4; validator lineage: ga-8dbyd304
reviewed_commit: 0d145ec2223b394fdd84f967adef652997a01680
reviewer_tests_verified: 954616dd166318c847d68459b9e18471c645e84c -> 0d145ec2223b394fdd84f967adef652997a01680 files=test/integration/teardown_owned_process_test.go
DEPLOY_MODE: remote
base_ref: origin/main@cb56b73e5b718e21e00ce5f852e76249a8b5c052
merge_state: clean (origin/main@cb56b73e5b718e21e00ce5f852e76249a8b5c052)
gate_base_kind: current-tip
merge_commit: 93a2f490210fe5839c1229c8daf46d3ea2561762
merge_tree: 2fa06b75300f9f471d9044f239a7935037ab7abe
merge_validation: clean hooks-off scratch merge built and tested; required CI and the merge queue validate the actual merge tree at merge time. No deployer rebase or merge.
evidence_root: /var/tmp/gc-gate-ga-d2cw8cnw-20261207.nr14zq3v

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-0ij16zui style/spec/security verdict binds the source plus one reviewer-added test. The canonical reviewer-added-tests check independently accepts the declared test-only child; retained reviewer-added-test-check.txt. |
| 2 | Acceptance criteria met | PASS | Real cancelled-order writer regression, root-bound teardown and survivor/unreadable-snapshot tests pass. Original 1-second fastest-of-seven budget and all 15 shapes are unchanged and executed. Details below. |
| 3 | Tests pass | PASS | Fresh full-suite remote chain, all 14 native-floor commands, all seven owned tests, fast policy/generated lanes and complete current CI dependency accounting. Counts: 163687 PASS / 0 FAIL / 624 SKIP. |
| 4 | No high-severity review findings open | PASS | Zero unresolved HIGH/blocker/major findings. Minor independent-oracle hardening and the accepted snapshot/cwd-argv observability limits remain documented in the review. |
| 5 | Final branch is clean | PASS | Gated scratch tree is clean. Publication adds only this gate record as one commit above the exact reviewed source; the source and gate commit are checked clean before push. |
| 6 | Merge state recorded and build passes | PASS | Clean merge above. Canonical criterion-6 build/nogo passed all 1526 targets in 237.370s, 326 remote actions; retained c6-result.txt. |
| 7 | Single feature theme | PASS | Five files in test/integration implement and test latency-fixture teardown. No production lifecycle/API/config or independent feature change. Accepted ancestry IDs name only the same fix lineage. |

## Acceptance evidence

The fixture registers its final ownership sweep first, so it runs after city, supervisor and Dolt stops and before TempDir removal. It uses existing termination/reap helpers, bounded to three passes, and reports survivors. Nil process tables fail at entry, between passes and on the final read. Root checks exclude self, empty/dot/filesystem-wide roots and sibling-name prefixes. The deterministic regression holds a natural supervisor-dispatched cancelled exec-order outcome writer using a loopback barrier; it checks quiescence and proxy-state mtime changes before directory removal. It does not manufacture a sleeping writer or depend on the random ENOTEMPTY race recurring.

The historical FULL14 failure's writer identity remains UNKNOWN. The demonstrated writer mechanism and this fixture fix do not establish a production shutdown diagnosis. Ownership remains cwd/argv under the two fixture roots; partial process-table visibility and writers that cease to identify either root remain the review's accepted limitations.

Landing guard: ga-tt0ustm stays OPEN/unbuilt/unrouted, and ga-41nq62l stays held until verified applicable main landing of this fix, THEN a fresh complete discovering gate. This PASS, open PR and blocked handoff do not clear that guard.

## Criterion 3 evidence

FAST LANE FIRST: policy/lint/nogo/format and all generated checks completed before runtime suite setup. Four fresh clean views used gate-base.sh with the frozen base: policy, BUILD regeneration drift, schema drift, and complexity zero-growth form (ii). Shell guards and make check-hooks passed. Complexity base/head commands both return 2 with identical output and no threshold changes; the zero-growth rule is the scored evidence, not a claimed standalone complexity PASS. heavy-composite classification: mode=none.

test_exec_mode: remote-exec
fallback_reason: none
test_cmd_scope: full-suite
waiver_ref: none
test_counts: PASS=163687 FAIL=0 SKIP=624
test_log_dir: /var/tmp/gc-gate-ga-d2cw8cnw-20261207.nr14zq3v/runs/ga-d2cw8cnw.c3/evidence/remote/logs
execution_record: /var/tmp/gc-gate-ga-d2cw8cnw-20261207.nr14zq3v/runs/ga-d2cw8cnw.c3/evidence/execution.json
execution_sha256: d05aebada545f2df68220ba3d44d727a180eb272d1be4515f49af3ddb4d2e028

The detached canonical gate-criterion3.sh ran once through gate-base.sh against the clean merge, with GC_GATE_REMOTE_ENABLED=1 and delta shadow selecting full. Its documented five phases are unit (`bazel test //...`), acceptance, integration packages, full integration and a separately probed latency lane. Raw phase commands/BEP and per-job logs/XML are retained in the execution directory; this is not narrowed source evidence.

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-d2cw8cnw-20261207.nr14zq3v/runs/ga-d2cw8cnw.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-d2cw8cnw-20261207.nr14zq3v/runs/ga-d2cw8cnw.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-d2cw8cnw-20261207.nr14zq3v/runs/ga-d2cw8cnw.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-d2cw8cnw-20261207.nr14zq3v/runs/ga-d2cw8cnw.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-d2cw8cnw-20261207.nr14zq3v/runs/ga-d2cw8cnw.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

| Farm phase | Fresh remote results |
|---|---|
| unit | 433 |
| acceptance | 25 |
| integration-packages | 87 |
| integration-full | 17 |
| integration-latency | 1 |

All 563 results are remote, uncached locally/remotely, attempt 1, and in the launch time window; no local fallback or retry. Split-strict is NOT-REQUIRED: the diff touches none of its 17 storage globs (owed=false, ok=true). All 14 recorder-derived native floor commands exit 0; the remote slot was released before that floor. Native floor load: threshold15, waited0s, timeout0, start7.90, max12.89, mean11.20 over7 readings, read_errors0; retained floor logs carry the exact commands and skip reasons. No environment-absence skip is counted as runtime execution.

Latency measurement passed on its first attempt, probe clear: both TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget pass, 9 probe readings, max load1=24.33 at threshold50, over_threshold0. The owned budget is credited only from that lane.

```text
diff_tests_executed:
  TestGcBdFixtureStopsCancelledOrderWriters PASS (integration-full-35aa679f85944e59e6b9.log)
  TestGcBdLatencyBudget PASS (integration-latency-7d4ac9d558cbb4ddb291.log)
  TestGcBdTeardownProxyStateDetectsPostStopWrites PASS (integration-full-d0691e3dec42dbb78fd3.log)
  TestIntegrationOwnedProcessKillSet PASS (integration-full-35aa679f85944e59e6b9.log)
  TestStopIntegrationOwnedProcessesReportsSurvivors PASS (integration-full-d0691e3dec42dbb78fd3.log)
  TestStopIntegrationOwnedProcessesReportsUnreadableFinalSnapshot PASS (integration-full-70578ef33af95a4bb214.log)
  TestStopIntegrationOwnedProcessesReportsUnreadableSnapshot PASS (integration-full-f2838e6b07067de452aa.log)
GATE_TEST_EVIDENCE_RESULT ok: 7 diff-owned tests verified by name
```

SKIP accounting: the reader reports 624 top-level SKIPs; the raw inventory has 682 skip events, including subtests/repetitions, across 328 unique source sites. All actual skip statements/functions are unchanged (line_in_hunk=no, func_touched=no); no unresolved rows or unfinished native logs. Actual GoFiles closures of 231 test binaries across 12 tag/cgo contexts confine the changed shared helper reach to test/integration. Every helper-reachable nonowned skip (14 raw events in the integration-full context) was compared with a focused control on frozen BASE_REF, preserving tags/config/env/target sharding. The base control has 17 fresh uncached remote attempt-1 results, no fallback, valid launch window. Comparator: head_skips14, judged14, pre-existing14, new0, reason-changed0, diff-owned0, no-reason0, not-judged0. No normalization notes. These controls are supplementary skip evidence, never substituted for the full source suite. All 1126 source raw log/XML hashes and 34 baseline log/XML hashes match retained manifests; zero errors. No skip attribution uses an unverified tracker closure.

## Current required CI dependency accounting

ci_required_closure: complete (7-job transitive closure: 6 leaves and required aggregate)
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293

| Leaf job | Accounting | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact runner policy passed; wrapped result retained. |
| changes | LOCAL-PASS | Actual current path filters evaluated against frozen base/source. |
| credential-provider-windows | NOT-TRIGGERED | No credential-provider or shared filter match. |
| pack-gate | NOT-TRIGGERED | No packs or shared filter match. |
| windows-lane | LOCAL-PASS | All exact current Windows/Darwin compile commands passed through a fresh view, load gate and isolation wrapper. Compile-only results are not runtime tests. |
| windows-lane-test | DEFERRED-TO-PR-CI (non-linux-runner) | Native Windows runner required. Current native allowlist plus explicit herdr prompt-suffix step included in reach analysis; changed files reach none; no extra local vet owed. |

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_config_diff: none

Gate PASS authorizes PR opening. Merge requires current-head CI / required and the deferred native Windows job green. No CI result from another head is substituted.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-gate-ga-d2cw8cnw-20261207.nr14zq3v/runs/ga-d2cw8cnw.c3/evidence
