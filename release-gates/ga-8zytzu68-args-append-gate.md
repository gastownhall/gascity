# Release gate: provider append arguments across agent overrides

**Verdict:** **PASS**

- Bead: ga-8zytzu68; build: ga-grqmiy.1; review: ga-mqemtag.
- Evaluated: 2026-12-11T16:38:30.119824+00:00.
- Deploy mode: remote; push target: fork (origin dry-run exit 1); PR base: main.
- Reviewed refresh: `8da809dce7b99f2056bc2ea364c0c793ae638beb`.
- Original reviewed commit: `889e670044ea4fe1ba318c3b779e4906bd907551`.
- Base: `f96e0118057220dde080ae993b618faaa2df35b9`; merged scratch commit: `4c013883a8f7dd97964a9b1ae5e5ee00c355261e`; tested tree: `352c68fb65376749e590a755b5164bc633c1bf5a`.
- Machinery: gc-management `c2466dea19bda626dd15272748de743f9fb2f7ca`; reflog confirms it preceded this gate.
- Evidence directory: `/var/tmp/ga-8zytzu68-gate.lkiqg5xz`; complete criterion-3 packet: `/var/tmp/gc-heavy-gate/runs/ga-8zytzu68.c3/evidence`.
- Criteria follow the deployed release-gate protocol; docs/PROJECT_MANIFEST.md is absent. Coverage comes from the pinned Makefile, TESTING.md and merged CI workflows.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-mqemtag PASS; independently verified mechanical review carryover below. |
| 2 | Acceptance criteria met | PASS | Provider append preservation, schema stripping, rig overrides and doctor warning implementation checked; nine changed tests passed; acceptance mapping below. |
| 3 | Tests pass | PASS | Prescribed full runtime chain and local floor passed; all required CI leaf jobs accounted below. Split-strict uses its committed known-failure ratchet, with raw counts disclosed separately. |
| 4 | No unresolved HIGH review findings | PASS | Reviewer reports no blocker/major/HIGH; existing minor follow-ups remain ga-c50npxxc. |
| 5 | Final branch clean | PASS | Gated scratch clean after all checks; publication carries the reviewed source plus only this gate record, with a clean-tree guard before push. |
| 6 | Merge state and build/vet | PASS | Clean merged tree built/vetted across all 1531 targets with remote Bazel and local fallback disabled; C6 rc 0. |
| 7 | Single feature theme | PASS | Nine source files, +402/-6: preserve provider append arguments across agent overrides and check that same invariant through doctor. |

## Review and acceptance

`review_carryover_verified: 889e670044ea4fe1ba318c3b779e4906bd907551 -> 8da809dce7b99f2056bc2ea364c0c793ae638beb mechanical-conflict files=cmd/gc/BUILD.bazel`

`review-carryover.sh check` returned exit 0, patch-id `62b881677ef3f04f55a96e4ea961305c0bc863c2`, with the exact declared mechanical file list. No branch tip was substituted. Commit-to-PR preflight returned no PR. Source ancestry is scoped to ga-8zytzu68 and ga-grqmiy.1; cascade/stack checks precede publication.

1. ResolvedProvider.ArgsAppend exists and is documented. This adds no config.Agent field.
2. specToResolved copies append entries and strips schema-managed flags using the same allFlags/inferredDefaults map as Args.
3. mergeAgentOverrides re-appends inside the existing agent-Args replacement branch; the no-override case is pinned by a passing test.
4. Plain agent overrides, rig patches, mixed schema/bespoke arguments and unchanged no-override resolution pass by name.
5. The StartCommand short-circuit and ProviderPatch composition remain unchanged; the full config target passes. Fifteen existing StartCommand, ProviderPatch and doctor-registration tests are independently verified by name in acceptance-existing-by-name.json.
6. The doctor check is registered, returns WARNING with agent/missing-entry details, and its helper is tested with constructed missing/repeated entries. Existing nonblocking follow-up ga-c50npxxc covers direct Run-WARNING coverage, deep-copy isolation and a later provider layer replacing inherited appends.
7. Whole-tree nogo/vet and the full documented Bazel runtime chain pass.
8. Quota/configuration restoration and other repositories are outside this source diff.

After actual landing, the mayor owns refreshing gc-management's comments and agent-argument shell fixture, then confirming doctor provider-args-append reports OK. This city-side follow-up is not a criterion of this repository gate.

## Criterion 6 and fast lane

merge_state: clean (origin/main@f96e0118057220dde080ae993b618faaa2df35b9)
gate_base_kind: current-tip
gate_base: f96e0118057220dde080ae993b618faaa2df35b9
merge_validation: merge result built and vetted here; merge authority checks the eventual merged result

C6: `bazel build --config=remote-exec --noremote_local_fallback //...`, exit 0; 1531 targets, 204.679 seconds. Logs: `/var/tmp/ga-8zytzu68-gate.lkiqg5xz/c6-result.log` and `c6/units/gate.w1.stderr.log`. Scratch materialization disabled commit hooks and matched the git merge-tree result.

fast_lane: PASS. Each lane ran through fresh-tree-run, the pinned gate-base wrapper, load gate and isolation wrapper; no lane rewrote the suite scratch.
policy_lane: `make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'` plus `make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary`, exit 0.
format_lane: `bazel test --config=remote-exec --noremote_local_fallback //:go_format_test`, exit 0.
drift_lane: `make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec` then `git diff --exit-code`, exit 0, no drift. Gazelle diagnostics are retained in the log; the command succeeded and produced no tree changes.
Logs: `/var/tmp/ga-8zytzu68-gate.lkiqg5xz/fast-logs/`. Known-red precheck proceeded with check-routed-test-rows green; stale tracker ga-1ptv4jey was not closed by this gate. Active .githooks verified with make check-hooks; normal pre-commit runs for the gate commit.

## Criterion 3 runtime evidence

test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-8zytzu68 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.kzmht8kh --base f96e0118057220dde080ae993b618faaa2df35b9 --bead-json /var/tmp/ga-8zytzu68-gate.lkiqg5xz/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-8zytzu68.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-8zytzu68.c3/evidence`
test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
fallback_reason: none
waiver_ref: none (Gas City has no waiver path)
ci_lane_run: n/a (no CI-config changes)
platform_lane_log: n/a (no Windows-only changed test)

The launcher runs full `make -k check`, acceptance, integration packages, full integration with latency tests separated, dedicated latency, required split-strict, and the native floor. Runtime actions force uncached test results and prohibit local fallback. Build-cache reuse is separate from test-result execution.

| Phase | Targets | Fresh remote results | Cached/retried/other strategy | Result |
|---|---:|---:|---|---|
| Unit | 316 | 451 | 0 / 0 / 0 | PASS |
| Acceptance | 8 | 25 | 0 / 0 / 0 | PASS |
| Integration packages | 40 | 97 | 0 / 0 / 0 | PASS |
| Full integration | 1 | 17 | 0 / 0 / 0 | PASS |
| Dedicated latency | 1 | 1 | 0 / 0 / 0 | PASS |
| Split-strict | 2 | 30 | 0 / 0 / 0 | PASS under its prescribed ratchet |

`test_exec_bep`: 621/621 remote results, attempt 1, neither cache flag, valid phase windows; no transport failure. Independent re-read: `/var/tmp/ga-8zytzu68-gate.lkiqg5xz/runtime-evidence-audit.json`, including SHA256 verification of all 1242 retained raw log/XML artifacts.
farm_test_seconds: 15141.232
admission: remote, 25 GiB floor, cap 2, free 53.009 GiB, waited 0.001s.
rbe_state: definitions present, kill switch absent, certificate valid through 2027-01-09; tree/base worker environment both `sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72`.
test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-8zytzu68.c3/evidence/remote/logs` (605 logs: five main phases plus fourteen native-floor steps).
test_counts: 166697 PASS / 0 FAIL / 627 SKIP top-level result lines across those 605 logs; repeated executions count per log, not as unique tests.

The additional split-strict directory has 30 logs and raw counts 21052 PASS / 385 FAIL / 155 SKIP. The deployed formula's SPLIT-STRICT LANE explicitly judges by the workflow's known-failure ratchet. All 280 cmd/gc and 105 API failures are in unchanged, ruled known-failure lists; no changed test failed. Every shard reports RATCHET PASS and TESTS PASS, with zero new/triage/out-of-scope/cap regressions; combined line caps pass. The four changed CLI tests also pass in this lane. This is its prescribed method, not failure attribution or a waiver. Lists/blobs and every failure name are independently audited in `/var/tmp/ga-8zytzu68-gate.lkiqg5xz/strict-known-failure-audit.json`; raw counts in `strict-test-evidence.txt`; final verdict in `/var/tmp/gc-heavy-gate/runs/ga-8zytzu68.c3/evidence/remote/split-strict/result.json`.

latency_leg: both TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget PASS on attempt 1 after a clear farm probe; waited 10s, clear load1 48.58, threshold 50, six window readings, max 48.58, none over threshold. Neither test ran in the main integration phase.
floor_topup: complete, 14/14 steps exit 0, including environment-absence top-ups, beadstest, Darwin compile and runner self-tests; remote admission returned before the native floor.
owned_topup: no missing changed test after the complete chain.
skip_inventory: retained verbatim in execution.json and floor-topup.json; no skip is silently counted as a pass.

Required host-load observations are for the native floor (remote phase execution is farm-side):
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 11.49
run_max_load: 15.5
run_mean_load: 14.88
run_readings: 8
Load summaries/telemetry remain under the canonical run and its floor-topup.stdout. All other job/load waits remain in their own retained logs, including any timed-out wait.

`diff_tests_executed` (all PASS by name in the kept full-suite logs):
- TestMissingArgsAppend — PASS
- TestProviderArgsAppendDoctorCheckIsAWarning — PASS
- TestProviderArgsAppendDoctorCheckPassesWhenArgsOverrideKeepsAppend — PASS
- TestProviderArgsAppendDoctorCheckSkipsUnloadableConfig — PASS
- TestResolveProviderAgentArgsOverrideKeepsProviderArgsAppend — PASS
- TestResolveProviderAgentArgsOverrideMixedSchemaAndBespokeArgsAppend — PASS
- TestResolveProviderNoAgentArgsLeavesArgsAppendUnchanged — PASS
- TestResolveProviderRigPatchArgsOverrideKeepsProviderArgsAppend — PASS
- TestResolveProviderWorkspaceStartCommandIgnoresArgsAppend — PASS

Canonical reader output: `/var/tmp/ga-8zytzu68-gate.lkiqg5xz/test-evidence.txt` (gate-test-evidence-lane.py, bead metadata supplied).

skip_justification: 883 skip events including subtests and the separate ratchet lane map to 331 checked source candidates, every one UNCHANGED and none unresolved. For ambiguous short filenames, every candidate origin was checked unchanged. Shared helper countSequence is confined to the new config tests; no changed test skipped. Import-closure reach selected the unit controls; all remaining lane/native skips were compared too. The untouched pinned base reproduced identical reasons for 359 unit, 14 acceptance, 141 integration-package, 14 full-integration, 198 split-strict and 73 native events. Remaining unit skips have no imported changed-helper path and unchanged sites. Evidence: all-skip-site-summary.json, all-skip-sites.txt, all-skip-records.json, the source/merged --explain files, test-imports-*.tsv and skip-compare-*-retained.txt. Native commands/environment and comparisons: native-skip-base-results.json. Supplemental base log retention uses the official BEP predicate and verifies every consumed test.log digest; its packet does not consume or certify XML. All original BEPs and failed setup receipts remain retained. The initial baseline plan-reader KeyError occurred before any Bazel/test invocation; fixing that launcher did not rerun a failed test.

## Required CI accounting

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.kzmht8kh f96e0118057220dde080ae993b618faaa2df35b9 8da809dce7b99f2056bc2ea364c0c793ae638beb fork`; merged `.github/workflows/ci.yml` blob `3e3d862bca69271ddf02df0848da25899b5a3293`; 6 LEAF jobs. Derived after the suite; full output `/var/tmp/ga-8zytzu68-gate.lkiqg5xz/ci-required-final.txt`.

ci_required_accounting:
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH=, temporary GITHUB_OUTPUT, python3 .github/workflows/scripts/runner_policy.py; exit 0; `/var/tmp/ga-8zytzu68-gate.lkiqg5xz/ci-runner-policy-result.log`.
- changes | LOCAL-PASS | ci_required_triggers.py exit 0; shared filter matches internal/config; suite_mode full; `/var/tmp/ga-8zytzu68-gate.lkiqg5xz/ci-required-final.txt`.
- windows-lane | LOCAL-PASS | Windows whole-module build/test compilation, nogo analyzer build/test compilation, Darwin whole-module build/test compilation; all exact job commands exit 0; `/var/tmp/ga-8zytzu68-gate.lkiqg5xz/ci-windows-lane-result.log` and ci-windows-cross.sh.
- pack-gate | LOCAL-PASS | Public registry probe exit 0 with empty stderr; bundled pin check and both live registry tests via the job's exact commands/env; exit 0; `/var/tmp/ga-8zytzu68-gate.lkiqg5xz/ci-pack-gate-result.log` and ci-pack-gate.sh.
- credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | Triggered by the shared filter; own Windows closure reports no changed input (windows_reach.sh exit 0); native execution remains for PR CI.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Own CGO_ENABLED=0 Windows closure from the native allowlist, Windows-only list and herdr special test reaches internal/config; GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/config exit 0; `/var/tmp/ga-8zytzu68-gate.lkiqg5xz/ci-windows-native-reach-result.log`.

windows_reach: none for credential-provider-windows (helper exit 0). Separate windows-lane-test reach: internal/config/BUILD.bazel, internal/config/provider.go, internal/config/resolve.go; original closure and computed reach retained in windows-native-closure.log and windows-native-reach.txt. Whole-module Windows test compilation additionally covers all packages.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

Every local job ran sequentially in its own fresh pinned view through the load gate and isolation wrapper. CI / required and both deferred jobs must be green on the PR head before merge. The open repo-wide scanner condition ga-6cndd10j and budget-deferred repair ga-8nfk5jc9 remain separate merge conditions; this PR-open gate grants no security waiver or merge authority.

Local-job load summaries (including any bounded wait timeout):

- native-skip-baseline: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.17 run_max_load=15.31 run_mean_load=14.72 run_readings=3 wait_first_load=13.17 wait_max_load=13.17 wait_mean_load=13.17 wait_readings=1 read_errors=0`
- runner-policy: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.33 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.17 wait_max_load=15.17 wait_mean_load=14.75 wait_readings=2 read_errors=0`
- windows-lane: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.56 run_max_load=17.52 run_mean_load=14.55 run_readings=7 wait_first_load=13.56 wait_max_load=13.56 wait_mean_load=13.56 wait_readings=1 read_errors=0`
- windows-native-reach: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=17.32 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=16.86 wait_max_load=115.46 wait_mean_load=59.94 wait_readings=61 read_errors=0`
- pack-gate: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=120 wait_timed_out=0 run_start_load=14.21 run_max_load=17.82 run_mean_load=16.43 run_readings=4 wait_first_load=16.94 wait_max_load=16.94 wait_mean_load=15.63 wait_readings=5 read_errors=0`

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-8zytzu68.c3/evidence
