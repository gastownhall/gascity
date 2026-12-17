**Verdict:** **PASS**

# Release gate: preserve root worktree evidence through session stamping

Recorded: 2026-12-05T02:47:55.921876+00:00
Bead: ga-0rrpxgib; build: ga-q8ol2y; review: ga-1ws2h4.
Reviewed source: 1cdc9e8249c35cc3d47d6e7388a59557eca996d0
Deploy source: 40bdd9e7dfef547a4c38e180b3684847f78b32ca
Validated merge tree: ae32d64dc169bafcc776f33e8ce9726c52c2f761
Deploy mode: remote; base branch main; push remote fork.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-1ws2h4 records style/security/spec PASS. Carryover independently recomputed as exact stable patch-id 8610763975551994b4141aeef3b29da1bebd615f. |
| 2 | Acceptance criteria met | PASS | The new regression follows step assignee/session lookup through root propagation, preserving existing gc.work_dir while stamping gc.session_name. Its named result is PASS in both fresh unit and integration-package logs. |
| 3 | Tests pass | PASS | Canonical full C3 completed with 162805 PASS / 0 FAIL / 624 SKIP. All 558 actions fresh remote; native floor complete, split-strict passes, unchanged-skip proof and six-leaf CI accounting below. |
| 4 | No unresolved HIGH review finding | PASS | Review has no style, security or spec finding; one in-memory regression test, no production code change. |
| 5 | Final branch clean | PASS | Source and merged scratch tracked trees clean. Publication adds only this gate record on the isolated deploy branch. |
| 6 | Merge state recorded; build/vet pass | PASS | Clean merge onto pinned main, hook-free materialization; bazel build/nogo //... passes all 1511 targets. |
| 7 | Single feature theme | PASS | One root-worktree evidence regression, 47 added lines in one test file. Ancestry scope helper passes with this deploy and its verified build bead; no stack or unrelated theme. |

merge_state: clean (origin/main@686ecd59af14b5daf3c325c6fbe4d5cbc7bdc8b7)
merge_validation: merge result built and vetted here; MPR owns merge and merge-queue validation.
gate_base_kind: current-tip
gate_base: 686ecd59af14b5daf3c325c6fbe4d5cbc7bdc8b7
gate_head: 40bdd9e7dfef547a4c38e180b3684847f78b32ca
merge_tree: ae32d64dc169bafcc776f33e8ce9726c52c2f761
review_carryover_verified: 1cdc9e8249c35cc3d47d6e7388a59557eca996d0 -> 40bdd9e7dfef547a4c38e180b3684847f78b32ca exact patch-id 8610763975551994b4141aeef3b29da1bebd615f

## Build and fast lane

C6: bazel build --config=remote-exec --noremote_local_fallback //...; exit 0; /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/c6/units.
policy_lane: PASS; make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix'; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary.
drift_lane: PASS; CI's make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback', then git diff --exit-code; no drift.
storeclass_lane: PASS; pinned-BASE generator verifies census, baseline, ceiling, allowlist and zero growth, without a baseline raise.
All lanes ran in separate fresh views through gate-base.sh run. FRESH_TREE_RECORD and GATE_BASE_RECORD retained in /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/fastlane-output.txt. The isolation wrapper reports PASS-THROUGH, not a scrubbed host environment. No lane wrote the suite scratch.
known_red_precheck: green; heavy_mode: none.
The initial fast-lane service was stopped during an unnecessary outer load wait before any lane executed; it is not evidence. Corrected fastlane-current is the passing run. No test was retried.

## Full test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"PASS": 162805, "FAIL": 0, "SKIP": 624}
waiver_ref: none; failure_attribution: none.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0rrpxgib.c3/evidence/remote/logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-0rrpxgib.c3/evidence/execution.json
rbe_state: {"rc_marker_present": true, "kill_switch_absent": true, "cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"class": "remote", "floor_gib": 25.0, "free_gib": 49.01145935058594, "waited_seconds": 0.001, "cap": 2}
fallback_reason: none
farm_test_seconds: 15757.154
owned_topup: []
floor_topup: complete, all 14 steps exit 0; native, Darwin compile and runner self-test logs retained in /var/tmp/gc-heavy-gate/runs/ga-0rrpxgib.c3/evidence/remote/floor-logs.
latency_leg: both named budgets PASS under clear farm probe, one attempt; main integration leg excludes them as canonical.

| Phase | Remote test actions | Cached remote/local | Retried | Phase-window valid |
|---|---:|---|---:|---|
| unit | 429 | 0/0 | 0 | yes |
| acceptance | 25 | 0/0 | 0 | yes |
| integration-packages | 87 | 0/0 | 0 | yes |
| integration-full | 16 | 0/0 | 0 | yes |
| integration-latency | 1 | 0/0 | 0 | yes |

Every phase forces --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 and its own BEP. test_exec_bep: /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/remote-phase-proof.json; all 558 first-attempt results use strategy remote and start inside their phase window. The canonical launch and exact per-phase test_cmd are retained in execution.json and /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/c3-launch.txt.

diff_tests_executed:
  TestStampRunSessionIdentityPreservesRootEvidenceAgainstPoolSlotStepCwd PASS (integration-packages-074fc6c34a1fb2577127.log, unit-1cc8c8ab55e59a9e03a9.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
By-name independent read: /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/by-name-evidence.txt (572 retained logs, including native floor).

split_strict: required and PASS; 30 dual-verdict RATCHET/TESTS shards, combined caps PASS. Raw top-level counts {"PASS": 20816, "FAIL": 382, "SKIP": 155}; all 665 raw failure events map to the six unchanged pinned-BASE migration inputs, zero owned/unlisted failure. This is the repository's declared migration profile, not attribution or a waiver. Exact names, reasons, source hashes and shard verdicts: /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/split-strict-baseline-accounting.json.

skip_inventory: /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/all-skip-inventory.json (normal, strict and native per-event reasons, including subtests); canonical counts above are unchanged.
skip_justification: all 320 distinct sites are UNCHANGED and line_in_hunk=no; no unresolved site. The merged diff adds only an isolated in-memory test function, and changes no production input, import, shared helper, TestMain, environment or skip guard. Thus it cannot alter these pre-existing opt-in, platform, helper and fixture skip conditions. There are no diff-owned skips. Full evidence: /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/all-skip-site-proofs.json and merge-diff-explain.txt. No BASE comparison is owed because no shared/helper hunk exists.

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.rh8js7w3 686ecd59af14b5daf3c325c6fbe4d5cbc7bdc8b7 40bdd9e7dfef547a4c38e180b3684847f78b32ca fork
ci_workflow_blob: fbfaf408ae3231abc3cf786065b880f3e49fed47
ci_leaf_count: 6; actual merged-workflow closure retained at /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/ci-required/closure.txt.

| LEAF job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Actual workflow command with EVENT_NAME=pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH empty; exit 0; /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/ci-required/runner-policy-output.txt. |
| changes | LOCAL-PASS | Closure tool exit 0, actual path filters, not hand-evaluated. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: credential_provider filter false. |
| pack-gate | NOT-TRIGGERED | Tool row: packs filter false; no registry canary owed. |
| windows-lane | LOCAL-PASS | All four literal run steps, full job/step environment; Windows build, test compilation, analyzer build/test compilation and macOS build/test compilation; exit 0; /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/ci-required/windows-lane-output.txt. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual Windows runner blacksmith-4vcpu-windows-2025; seven native roots and both tag sets reach none of the changed inputs; /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/ci-required/windows-native-reach.json. |

ci_required_accounting: /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/ci-required/accounting.json
windows_reach: none; all 7 native roots under default and integration tag sets; credential-provider filter false
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none; host_gaps: none.
ci_lane_run: n/a (no CI-config change).
platform_lane_log: n/a (no Windows-only owned test).
PASS authorizes PR-open. MPR must require CI / required and the deferred native Windows job successful on the current PR head, plus live GitHub required checks, before merge. Live main rules: /var/tmp/gc-deploy-ga-0rrpxgib-fresh.zdx140l9/main-rules-live.json. No deployer merge is authorized.

Actual NOT-TRIGGERED tool rows:
```text
credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
```

## Load evidence

Fast-lane local storeclass: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=81.83 run_max_load=82.97 run_mean_load=81.37 run_readings=6 wait_first_load=63.34 wait_max_load=87.73 wait_mean_load=75.37 wait_readings=21 read_errors=0
Native floor: {"threshold": 15, "waited_seconds": 601, "wait_timed_out": 1, "run_start_load": 17.75, "run_max_load": 17.67, "run_mean_load": 17.38, "run_readings": 6, "wait_first_load": 57.37, "wait_max_load": 60.01, "wait_mean_load": 37.9, "wait_readings": 21, "read_errors": 0}
runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.24 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.45 wait_max_load=15.45 wait_mean_load=14.84 wait_readings=2 read_errors=0
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.00 run_max_load=16.80 run_mean_load=15.68 run_readings=7 wait_first_load=14.00 wait_max_load=14.00 wait_mean_load=14.00 wait_readings=1 read_errors=0

Remote build/test phases execute on the farm. Both ordinary bounded native waits are recorded even when timed out; they are not test failures. Pinned test bd v1.3.4 is verified in wrapper headers.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0rrpxgib.c3/evidence
