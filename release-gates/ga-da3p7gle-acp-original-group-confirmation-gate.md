# Release gate: original process-group termination confirmation

**Verdict:** **PASS**

PR-open clearance only. MPR owns the merge after required PR CI and deferred jobs are green. H1, the leader-only confirmation explanation of the historical ACP failure, remains an unproven leading hypothesis. This gate verifies an existing-contract repair.

| Field | Evidence |
|---|---|
| Deploy / build / review | ga-da3p7gle / ga-5vd5ebkm / ga-bj1ilu49 |
| Reviewed source | 699c23936759aeec133e292213cc2bfbf4513ff8 |
| Pinned gate base | 02151d4787d6edea90301388d383f99252480dd7 (origin/main at gate time) |
| Canonical clean merge | 664691106a90c614532bc0a8d4f8e588dfc89b7f |
| Mode / push remote | remote / fork (dry-run exit-status receipt) |
| Gate recorded | 2026-12-16T23:22:37.985415+00:00 |

merge_state: clean; conflict files: none
gate_base_kind: current-tip
gate_base: 02151d4787d6edea90301388d383f99252480dd7
gate_head: 699c23936759aeec133e292213cc2bfbf4513ff8
review_carryover_verified: n/a (review round2 explicitly PASS at this source)
preflight: commit-to-PR lookup returned []; source was not already merged.
No rebase, source rewrite or force-push. The builder branch is provenance only.

## Criteria

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Exact-source review PASS | PASS | ga-bj1ilu49 round2 verdict binds to 699c23936759aeec133e292213cc2bfbf4513ff8. Round1 escalation-test gap is closed by the new SIGKILL and survivor pins; no open HIGH findings. |
| 2 | Acceptance criteria | PASS | Seven-item map below; fresh original ACP case, all five changed tests, four existing safety guards and caller targets verified. PR wording prepared and checked; actual API check remains a mandatory PR-open step before reporting PASS to mayor. |
| 3 | CI-equivalent full scope | PASS | Complete official chain valid=true/exit0, 593 fresh remote actions plus14 native steps. Counts 167268 PASS/0 FAIL/630 explained SKIP. Every required CI leaf accounted. |
| 4 | No open HIGH findings | PASS | Style/spec/security review and its correction read in full; no blocker or major remains. |
| 5 | Clean branch | PASS | Canonical scratch clean after checks. Isolated deploy starts at exact source, receives only this record, and clean porcelain is required before push. |
| 6 | Recorded merge and build/vet | PASS | Hooks-off clean merge; remote Bazel build //... exit0,1531targets. Nogo/policy also pass. |
| 7 | Single theme | PASS | Process-group death confirmation, its contract comments, tests and exact subprocess-census sync. Four source files, +299/-6; no independent feature. |

## Acceptance and evidence limits

1. P1: the archived corrective worker-class observation was read without rerunning it. All8 manifest hashes verify. One invocation contains the actual probe and its XML-generation action, both remote/noncache/exit0. Ubuntu24.04.4/dash0.5.12/procps4.0.4/kernel6.6.141; sh85 remained parent of sleep86 in group85, and sleep86 became PPID1 after the leader was reaped. The earlier local/Fedora attempt is retained as ineligible history. This is positive class-premise evidence, not reconstruction of the lost original worker. The applied ruling hash and PM scope were read; owning code and worker inputs had no drift from the admitted base to this gate base.

2. P2 coordinates resolved as Git commits: RED 1865245b3e6132233fb78b7cb5865774d4b061c4; GREEN 3d3eef15b0d2ff9ee4e32854190324e5d49fb40d. Retained primary-session excerpts show named RED0.03s, the first implementation failure/capture-order correction, and named GREEN0.30s. Those are archived excerpts, not complete standalone logs. The exact delivered source adds the review-requested group SIGKILL and not-confirmed-dead pins; all five pass in this independent gate. Four existing low-PID, recycled-PID, identity and confirmed-dead guards also pass by name. No new diagnostic/stress/mutation probe was run by this deployer.

3. TestACPOrphanReapedAfterProviderRestart PASS0.03s in fresh Linux integration; its assertions are unchanged. Canonical BEP verdicts confirm proctable in unit and ACP/exec/subprocess/tmux in both unit and integration-packages. The unit owns the five new Linux/Darwin tests. The complete integration tier and native floor also pass.

4. Signal sites in killByPID/signalPIDWith/waitUntil are unchanged. The added originalGroup captures under the leader identity, retains member start identities and checks liveness/group membership through both waves. Grace constants and low-PID safeguards are unchanged. The census is four exec.Command call sites (2-to-4), with additional short-lived test processes explicitly acknowledged. No new SDK surface or committed P1 target. PR-open must link #7077 without a closing keyword and keep H1 explicitly unproven; the checked payload and later exact API read are required before handoff.

5. Complexity zero-growth(ii): base and merge checks both exit2 with byte-identical output SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90. Pinned-base diff exit0 prints no threshold changes, no new/regressed rows, no deleted-still-living function. No complexity-baseline edit.

6. Same single fix ga-5vd5ebkm remains gc.fixes_tracker=ga-6l9ls252; this is gate round1, with no budget or workflow reset. Tracker ga-6l9ls252 and held deploy ga-8qcawf9n remain unchanged until real landing and the documented release rail. No D/failure instrumentation or mixed-token hardening was added.

7. Review source is the SHA above; canonical merge/base and fresh receipts are recorded here. Landing remains pending MPR. The work outcome at PR-open is blocked until the actual merge reaches the consumer ref. H1 historical causality remains unproven.

Known non-blocking limits: unreadable process-table capture keeps the leader-only fallback; the not-confirmed-dead diagnostic names the leader even when another member survives; Darwin is compile-checked here. The committed snapshot/identity behavior is the scope of this repair.

## Commands and runtime

test_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.br15__ji --base 02151d4787d6edea90301388d383f99252480dd7 --bead-json /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/bead-c3.json --owned /var/tmp/gc-heavy-gate/runs/ga-da3p7gle.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-da3p7gle.c3/evidence (official detached complete chain)
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 167268 PASS / 0 FAIL / 630 SKIP (top-level, per-job sum; native floor included)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-da3p7gle.c3/evidence/remote/logs
criterion3_valid: true
waiver_ref: none
failure_attribution: none
heavy_mode: none; coverage_check: n/a
ci_lane_run: n/a (no workflow job/matrix/timeout/required-check-list change)
platform_lane_log: n/a (no Windows-only diff-owned test)
criterion3_evidence_commit: 8b3510607c09fbae7368b150c6f1ec520ae5bed5; PRE-launch UTC=2026-12-16T22:33:11.372708+00:00
delta_gate: shadow/full, reason=not-gate-pr; no narrowing
split_strict: not-required (actual17-storage-glob plan, no path matched); no strict failure attribution or waiver

Runtime wrapper: gascity PASS-THROUGH with pinned bd1.4.0; ambient environment is inherited. No scrubbed-container claim. Official remote admission floor25GiB/cap2, no local fallback. Exact pins, certificate, free space and admission receipts remain in execution.json.

C6 command: gate-step-run.py --threshold15 --max-wait1800 --poll-interval20 -- isolated-test-run.sh --bead ga-da3p7gle -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0,1531targets,29029actions (26179remote-cache,2850internal),58.835s elapsed/13.14s critical. Farm classification required no host wait.

Fast checks each used a fresh canonical view, load threshold15/maxwait1800, isolation wrapper, and gate-base.sh run. All completed before runtime/suite setup. Root TESTING.md is unchanged, and docs/PROJECT_MANIFEST.md is absent; supplied instructions, canonical Makefile/TESTING and actual CI define the gate.

### format

```text
#!/usr/bin/env bash
set -euo pipefail
/home/jaword/projects/gc-management/packs/actual/all/scripts/run-pinned-lint.sh -- make fmt-check
```

exit_status: 0; log: /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/fast-format.log

### policy

```text
#!/usr/bin/env bash
set -euo pipefail
timeout -k 1 10 /home/jaword/projects/gc-management/packs/gastown/scripts/rbe-local-rc.sh "$PWD"
make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'
make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks
```

exit_status: 0; log: /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/fast-policy.log

### drift

```text
#!/usr/bin/env bash
set -euo pipefail
timeout -k 1 10 /home/jaword/projects/gc-management/packs/gastown/scripts/rbe-local-rc.sh "$PWD"
BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync || exit 70
git diff --exit-code || { git status --short >&2; exit 1; }
```

exit_status: 0; log: /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/fast-drift.log

### complexity

```text
#!/usr/bin/env bash
set -euo pipefail
python3 /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/complexity-check.py
```

exit_status: 0; log: /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/fast-complexity.log

known_red_precheck: exit0/proceed fix-carrying; no separate known-red test or gate round.

| Remote phase | Fresh actions | Cache / retries / window errors |
|---|---|---|
| unit | 452 | 0 / 0 / 0 |
| acceptance | 26 | 0 / 0 / 0 |
| integration-packages | 97 | 0 / 0 / 0 |
| integration-full | 17 | 0 / 0 / 0 |
| integration-latency | 1 | 0 / 0 / 0 |

Phase commands: unit env -u MAKEFLAGS -u GNUMAKEFLAGS -u MFLAGS -u MAKELEVEL -u MAKEOVERRIDES -u MAKEFILES LANGUAGE=C make -k check; its full test target runs bazel test //.... Common Bazel flags: --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1, with per-phase BEP output. Acceptance: --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests. Package integration: --config=integration //test:integration_packages. Full integration: --config=integration --test_arg=-test.v --test_arg=-test.skip=<official latency regex> //test/integration:integration_test. Latency: same target/config, --test_arg=-test.v --test_filter=<official latency regex> --test_sharding_strategy=disabled --run_under=<official farm probe>. Exact emitted flags and commands retained.

latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS; rc=0; complete=True
floor_topup: complete,14steps all exit0; slot released before host work; native counts24 PASS/0 FAIL/16 SKIP already included above.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 7.04
run_max_load: 8.31
run_mean_load: 7.85
run_readings: 6

## By-name evidence

diff_tests_executed:

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-da3p7gle.c3/evidence/remote/logs logs=607 logs_with_results=535
test_counts: PASS=167268 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 607 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed:
  TestKillByPIDEscalatesToTheGroupForAMemberThatIgnoresSIGTERM PASS (unit-92e7560e7c18d3d36e4b.log)
  TestKillByPIDIdentityWaitsForOriginalGroupMembers PASS (unit-92e7560e7c18d3d36e4b.log)
  TestKillByPIDReportsAGroupMemberThatSurvivesSIGKILL PASS (unit-92e7560e7c18d3d36e4b.log)
  TestOriginalGroupAnyLiveAnswersOnlyForTheLeader PASS (unit-92e7560e7c18d3d36e4b.log)
  TestOriginalGroupMemberLiveIsBoundToIdentityAndGroup PASS (unit-92e7560e7c18d3d36e4b.log)
GATE_TEST_EVIDENCE_RESULT ok: 5 diff-owned tests verified by name
```

Required original ACP case: {"test":"TestACPOrphanReapedAfterProviderRestart","status":"PASS","source":"canonical fresh integration-packages phase","rows":[{"log":"/var/tmp/gc-heavy-gate/runs/ga-da3p7gle.c3/evidence/remote/logs/integration-packages-cc430839a756656daa1e.log","line":"--- PASS: TestACPOrphanReapedAfterProviderRestart (0.03s)"}]}

## SKIP proof

skip_justification: All319 remote skip sites and47 floor sites are UNCHANGED, with no unresolved site. None belongs to the five changed test bodies. The only shared hunks are the proctable test import/helper. Go test-binary .Deps were computed under unit/integration/acceptance tags and projected to that package with raw projections retained. Every reached skipped test has a same-name pinned-base comparison; all 36 comparison jobs and compare-skips judgments exited0/pre-existing. Unreached binaries contain no shared/helper hunk in their Go closure; their unchanged skip guards concern opt-in fixtures, static capability/platform branches or environment prerequisites before tested process work. Skipped behavior is not claimed as executed coverage.

Inventories:614 nested remote rows and74 floor rows; top-level counts are reported separately. Detailed reasons, source-line/explain proof, import reach and every comparison remain external files by hash. No canonical receipt was rewritten.

Base command: bazel test --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --test_sharding_strategy=disabled --test_output=all --test_filter=^(selected_parent_names)$, phase tag config and target below. Native comparisons use the original floor command/test_environment. Every job runs serially fresh/load-gated/isolated; selected names and exact scripts remain in the ledger.

| Comparison | Phase / target | Exit / compare | Verdict |
|---|---|---|---|
| 0 | acceptance / //test/acceptance:acceptance_test | 0 / 0 | COMPARE-SUMMARY head_skips=11 judged=11 pre-existing=11 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 1 | acceptance / //test/acceptance:beads_topology_matrix_doctor_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 2 | acceptance / //test/acceptance:beads_topology_matrix_native_lane_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 3 | acceptance / //test/acceptance:beads_topology_matrix_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 4 | integration-packages / //cmd/gc:gc_test | 0 / 0 | COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 5 | integration-packages / //examples/gastown:gastown_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 6 | integration-packages / //internal/doctor:doctor_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 7 | integration-packages / //internal/runtime/exec:exec_test | 0 / 0 | COMPARE-SUMMARY head_skips=12 judged=12 pre-existing=12 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 8 | integration-packages / //internal/runtime/herdr:herdr_test | 0 / 0 | COMPARE-SUMMARY head_skips=7 judged=7 pre-existing=7 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 9 | integration-packages / //internal/runtime/ssh:ssh_test | 0 / 0 | COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 10 | integration-packages / //internal/runtime/subprocess:subprocess_test | 0 / 0 | COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 11 | integration-packages / //internal/runtime/tmux:tmux_test | 0 / 0 | COMPARE-SUMMARY head_skips=13 judged=13 pre-existing=13 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 12 | integration-packages / //internal/session:session_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 13 | integration-packages / //test/containerhost:containerhost_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 14 | integration-packages / //test/conversationlane:conversationlane_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 15 | unit / //cmd/gc:gc_sim_exec_test | 0 / 0 | COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 16 | unit / //cmd/gc:gc_test | 0 / 0 | COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 17 | unit / //examples/gastown:gastown_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 18 | unit / //internal/api:api_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 19 | unit / //internal/beads/splittest:splittest_test | 0 / 0 | COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 20 | unit / //internal/connect/tokenrender:tokenrender_test | 0 / 0 | COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 21 | unit / //internal/dispatch:dispatch_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 22 | unit / //internal/doctor:doctor_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 23 | unit / //internal/formula:formula_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 24 | unit / //internal/runtime/exec:exec_test | 0 / 0 | COMPARE-SUMMARY head_skips=12 judged=12 pre-existing=12 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 25 | unit / //internal/runtime/herdr:herdr_test | 0 / 0 | COMPARE-SUMMARY head_skips=7 judged=7 pre-existing=7 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 26 | unit / //internal/runtime/runtimetest:runtimetest_test | 0 / 0 | COMPARE-SUMMARY head_skips=39 judged=39 pre-existing=39 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 27 | unit / //internal/runtime/subprocess:subprocess_test | 0 / 0 | COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 28 | unit / //internal/runtime/t3bridge:t3bridge_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 29 | unit / //internal/runtime/tmux:tmux_test | 0 / 0 | COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 30 | unit / //internal/session:session_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 31 | unit / //internal/worker/workertest:workertest_test | 0 / 0 | COMPARE-SUMMARY head_skips=108 judged=108 pre-existing=108 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 32 | floor / cmd/gc | 0 / 0 | COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 33 | floor / internal/runtime/herdr | 0 / 0 | COMPARE-SUMMARY head_skips=7 judged=7 pre-existing=7 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 34 | floor / internal/runtime/runtimetest | 0 / 0 | COMPARE-SUMMARY head_skips=21 judged=21 pre-existing=21 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 35 | floor / internal/runtime/tmux | 0 / 0 | COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |

Permitted normalization (raw logs unchanged):

```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a03)
```

## Required CI jobs

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.br15__ji 02151d4787d6edea90301388d383f99252480dd7 699c23936759aeec133e292213cc2bfbf4513ff8 fork; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.br15__ji 02151d4787d6edea90301388d383f99252480dd7 699c23936759aeec133e292213cc2bfbf4513ff8 fork; exit0; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/ci-required/closure.txt |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; every step exit0; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/ci-required/runner-policy.log |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./...; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; every step exit0; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/ci-required/windows-lane.log |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; own test-binary reach internal/runtime/acp/proctable.go, internal/runtime/proctable/kill_unix.go, internal/runtime/proctable/kill_unix_test.go; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/ci-required/windows-native-reach.json |

windows_reach: credential-provider-windows=none (official helper exit0); windows-lane-test=internal/runtime/acp/proctable.go, internal/runtime/proctable/kill_unix.go, internal/runtime/proctable/kill_unix_test.go (own conservative Windows default/integration test-binary closure)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

Non-Linux job reach is computed for its own actual roots; the credential-specific helper is not reused for the native allowlist. Cross-compilation is build evidence. Deferred runtime tests and CI / required must pass on the PR head before merge.

## Compact canonical receipt

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-da3p7gle.c3/evidence/remote","gate_base":"02151d4787d6edea90301388d383f99252480dd7","gate_head":"699c23936759aeec133e292213cc2bfbf4513ff8","admission":{"class":"remote","floor_gib":25.0,"free_gib":49.605262756347656,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"02151d4787d6edea90301388d383f99252480dd7","head":"699c23936759aeec133e292213cc2bfbf4513ff8","merge":"664691106a90c614532bc0a8d4f8e588dfc89b7f","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"13859ff4040cd0a9e1590d45be9cbc77000944c51b0c8ba43d1c41d596e3cf3d"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13449.435,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":76.112,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=54.82 load5=65.60 load15=33.18 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=46.39 load5=63.44 load15=32.83 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=46.39 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 35.04 59.75 32.26 10/936 40968"],"window":{"readings":8,"max_load1":"46.39","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43740}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-da3p7gle.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":7.04,"run_max_load":8.31,"run_mean_load":7.85,"run_readings":6,"wait_first_load":7.04,"wait_max_load":7.04,"wait_mean_load":7.04,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":220093}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":167268,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestKillByPIDEscalatesToTheGroupForAMemberThatIgnoresSIGTERM PASS (unit-92e7560e7c18d3d36e4b.log)\n  TestKillByPIDIdentityWaitsForOriginalGroupMembers PASS (unit-92e7560e7c18d3d36e4b.log)\n  TestKillByPIDReportsAGroupMemberThatSurvivesSIGKILL PASS (unit-92e7560e7c18d3d36e4b.log)\n  TestOriginalGroupAnyLiveAnswersOnlyForTheLeader PASS (unit-92e7560e7c18d3d36e4b.log)\n  TestOriginalGroupMemberLiveIsBoundToIdentityAndGroup PASS (unit-92e7560e7c18d3d36e4b.log)\nGATE_TEST_EVIDENCE_RESULT ok: 5 diff-owned tests verified by name\n"}
```

## Retained evidence

Full canonical execution retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-da3p7gle.c3/evidence/execution.json; SHA256 0df05eb27121bee7ad455707245e6ed5cf3e29c039006ab0084166ac3c6bb8f9.
Full canonical emitted commands retained: 7 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/canonical-command-output.log; SHA256 f7996bf6411d664162afea1d6503f2976d0f201c69f4c3fc02390d912d748f8b.
Full C3 kept-log reader retained: 11 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/test-evidence-canonical.txt; SHA256 16253ae708e0cb648310a2e0a7a64df2d3a004acabab785d482a587f23d52667.
Full required ACP case retained: 11 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/required-acp-case.json; SHA256 2a5a026077de3aa75e5f42db84c04e326cfe6519af107c9023c7fbdd9f49d680.
Full safety guards and caller targets retained: 76 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/acceptance-guards-and-callers.json; SHA256 845439c35a09f797b9d025f966bdf04365db56cef3498f967c4d2b0ed4e51946.
Full P1 retained artifact verification retained: 78 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/p1-artifact-audit.json; SHA256 946c9130f761a272268e7fdbe527a9b2c339aba801c0136bd64fdfcea9057280.
Full P2 retained primary excerpts retained: 149 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/p2-artifact-audit.json; SHA256 b8ae8782c78edd509d88fd2fff95ce3d27cf653de320a486645c80bef0418463.
Full resolved TDD commits retained: 4 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/tdd-coordinates-resolved.json; SHA256 0f31e3c501bc5a1a521d744f569a88210a96dabe375e92093a7410458c9f85f0.
Full PR prepared wording verification retained: 9 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/pr-payload-wording-verified.json; SHA256 21f535a3b29b5614c067db4d376a2aef571c6e5f1b91390faf1f57a4305d936b.
Full remote SKIP inventory retained: 5528 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/all-remote-skip-inventory.json; SHA256 508fb50f2607ff2c6bb6a5812882b40d6863be5b457293548a546cdd7d4204dc.
Full remote skip source proof retained: 319 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/skip-sites-merged.txt; SHA256 09dacd3e5af35e089a55deb3fee47d4afa60db21104411b3696d29688e866e85.
Full floor skip inventory retained: 520 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/floor-skip-reasons.json; SHA256 9e670c469d102a21145722457ec58d2658687a44c80d2fd56617ecb994b019bf.
Full floor skip source proof retained: 47 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full shared ownership explain retained: 25 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/diff-owned-explain.txt; SHA256 7f2bc09e6d3380d6a8fe4c6551a544226077de85444960332c557939c3dbd09c.
Full test binary import reach retained: 194 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/skip-reach.json; SHA256 ecbc083655682ce6322a810249adb5454a6244f651af76273f7bf475b97f646f.
Full unit import projection retained: 2635 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/skip-import-unit.tsv; SHA256 732e67fa7313f4607862ed25b505de655b2b58535078b41a0c383044db1c5d7d.
Full integration import projection retained: 2642 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/skip-import-integration.tsv; SHA256 1477418e325af8accb177a3513b520519794c2ac0bf6d7a67a7f7061285627a0.
Full acceptance import projection retained: 2635 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/skip-import-acceptance.tsv; SHA256 afea4df9936f6749c051f0502fd35cf8ee80ca7f51d3ea2cc00093cbb53d446e.
Full base comparison plan retained: 795 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-plan-final.json; SHA256 d683b7cb944b6406da57960277df60b56e4f461e32cc635dc6e7e71626872e13.
Full base comparison results retained: 1010 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-results.json; SHA256 09881aa9a48a82700e75bc1877049253a346ee4c85d4db7c8fe5337de51c7e3a.
Full base comparison command ledger retained: 902 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-command-ledger.json; SHA256 55697aaf423c80b5cc97656e3cbd790a055ce5837f375a3d7771b4b70e7cdb2c.
Full complexity scores retained: 19 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/complexity-results.json; SHA256 1da40b68e6b96950201e19e260bea1e5347f82a12b1cf07c9a47ee1505dc66dd.
Full CI accounting.json retained: 87 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/ci-accounting.json; SHA256 d636eab894b6d628b3a9a40667dae3b20f9253cf2259736d37dbb65438dc331c.
Full CI closure.txt retained: 17 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/ci-closure.txt; SHA256 83f2ebc8deaeb9b8a080c861b262b7877957d24437d3d07e719d3c8f1ba109b0.
Full CI windows-native-reach.json retained: 187 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/ci-windows-native-reach.json; SHA256 21bc6e2ffa12b9605cc5db44a8c87483f927a6287385222976b9af311dc1c8bc.
Full CI credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/ci-credential-windows-reach.json; SHA256 3c0fb2deee7ccad56d884205353eacb35af607d0f0a7aeba222001a02237398e.
Full CI runner-policy.log retained: 14 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/ci-runner-policy.log; SHA256 04ad7023ba36b3a1f160df4a067880f65ed6dfae2c33de4637009560b3c29281.
Full CI windows-lane.log retained: 540 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/ci-windows-lane.log; SHA256 758ef1e38f04b6f51c9809a1175c58f109798ff0b1d0d1a260065ac58b1f000d.
Full base comparison job 0 retained: 12 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-0-compare.txt; SHA256 7ee0fbd9ebdcd9e01e0a8fe26e2bea4d56de3aa356fc4e9a319aa13f63486d55.
Full base comparison job 1 retained: 2 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-1-compare.txt; SHA256 2c434eb2de92311e1ad07faf07265aab199e6594f93984964eb13f2d1cb2de15.
Full base comparison job 2 retained: 2 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-2-compare.txt; SHA256 2c434eb2de92311e1ad07faf07265aab199e6594f93984964eb13f2d1cb2de15.
Full base comparison job 3 retained: 2 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-3-compare.txt; SHA256 2c434eb2de92311e1ad07faf07265aab199e6594f93984964eb13f2d1cb2de15.
Full base comparison job 4 retained: 75 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-4-compare.txt; SHA256 499766eaf83e723fcabdd387e4cd6337ac58f5d6e23f320ffe0ee18416b6a123.
Full base comparison job 5 retained: 4 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-5-compare.txt; SHA256 d3a95483e466c5420c820748010ee2251f47bfe511249b763ac92617b6c9939d.
Full base comparison job 6 retained: 4 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-6-compare.txt; SHA256 e4c0fc9f85d322a15d09772154eb09caaa33e2f3e15a7b57f8648f1d79f029a5.
Full base comparison job 7 retained: 13 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-7-compare.txt; SHA256 0491a8668509cab969433e62c2568baedd508b887273f0856e2f80fb5da4aad6.
Full base comparison job 8 retained: 8 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-8-compare.txt; SHA256 8c4da203ccf7a29ca7663079943db95c2f4905bba797d52479c53a03872c2452.
Full base comparison job 9 retained: 5 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-9-compare.txt; SHA256 f384d339e5f27926e18b711f5d3471a3dea4f2334106b8489df6e313dcb695c5.
Full base comparison job 10 retained: 3 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-10-compare.txt; SHA256 d66e998932e4b855febcd1daa4724396e6ba05499179e79561a1a865993451db.
Full base comparison job 11 retained: 14 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-11-compare.txt; SHA256 2b62765ce18cabb0e63b737922fafa604d3a2d6e9b781910698f372a7e9076bc.
Full base comparison job 12 retained: 4 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-12-compare.txt; SHA256 a4095a86fd78f01383d4714f16a495dfd5080dc74f9f6374631732efbc90e8ca.
Full base comparison job 13 retained: 4 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-13-compare.txt; SHA256 062153b24ee2d8fdb48c48e51d9c5b861a0825728b4a07d2538756a4b27b4222.
Full base comparison job 14 retained: 2 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-14-compare.txt; SHA256 ced7a196343add7aa9b45895d2fd937692337d757924a62995706c02edd0e5d5.
Full base comparison job 15 retained: 5 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-15-compare.txt; SHA256 3d397bc7e44176c97685a79878ecce7dc48835491c501d5224a928a976b0b973.
Full base comparison job 16 retained: 196 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-16-compare.txt; SHA256 a30524da56df860dcf23b97a9387321aaf7499e9454a22aacb65c2ce0479b749.
Full base comparison job 17 retained: 4 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-17-compare.txt; SHA256 542e85ce8880d44cc02d8afd6e01f4ecaf820c4c819532800e5ee64051169431.
Full base comparison job 18 retained: 4 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-18-compare.txt; SHA256 8825dbd490bfae1b2fc5034c93a566851245d4116ce146446ea7028a824be4e9.
Full base comparison job 19 retained: 3 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-19-compare.txt; SHA256 e00c0c405d544aadf2913625e5f5cef48b0a52d5e229ead3bff28ef2b45499d0.
Full base comparison job 20 retained: 3 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-20-compare.txt; SHA256 f4d2b63156b263a7b51b3b7408c10097f4466b1e1f521352567d53d93b9ff50c.
Full base comparison job 21 retained: 2 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-21-compare.txt; SHA256 d33006d7cad3bd8f2d1dbebcb97e78cbddcc37b74388627fe875eee979ab18f6.
Full base comparison job 22 retained: 4 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-22-compare.txt; SHA256 e4c0fc9f85d322a15d09772154eb09caaa33e2f3e15a7b57f8648f1d79f029a5.
Full base comparison job 23 retained: 2 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-23-compare.txt; SHA256 cdce5114a87372c276187cef7089902fd73864d150b1d6df41b52aa783b21f7e.
Full base comparison job 24 retained: 13 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-24-compare.txt; SHA256 477c07a090148737554fb6ed8a60d9299f375ef31094210f6d46532cff9b2069.
Full base comparison job 25 retained: 8 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-25-compare.txt; SHA256 8c4da203ccf7a29ca7663079943db95c2f4905bba797d52479c53a03872c2452.
Full base comparison job 26 retained: 40 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-26-compare.txt; SHA256 cc0f4b7c8a69cad7ae3b439cfb7ff9b564571b5f61095627abf6572ac5176c24.
Full base comparison job 27 retained: 3 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-27-compare.txt; SHA256 d66e998932e4b855febcd1daa4724396e6ba05499179e79561a1a865993451db.
Full base comparison job 28 retained: 2 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-28-compare.txt; SHA256 f18b68a2775fc4a1f47e72c9ab513219e046c727722151aa27820a5f666d6d2e.
Full base comparison job 29 retained: 3 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-29-compare.txt; SHA256 771405ff0a5240a7e90fa8d9697e001f358d0aa159f3208a3152f3fe991085d7.
Full base comparison job 30 retained: 4 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-30-compare.txt; SHA256 a4095a86fd78f01383d4714f16a495dfd5080dc74f9f6374631732efbc90e8ca.
Full base comparison job 31 retained: 109 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-31-compare.txt; SHA256 f8659b6b99aa4222e1e958f21b7c3e192769a7ec33f16a98c73fb423a1e131fd.
Full base comparison job 32 retained: 37 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-32-compare.txt; SHA256 20718ca174b4326e6dd20863f0f9837d3b040471accf063729bc34d9f9935a52.
Full base comparison job 33 retained: 8 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-33-compare.txt; SHA256 824a08f2da523bcfc3bd9c4f52aabfd46005b214ded59dba0c2c8d4ff7b43aa1.
Full base comparison job 34 retained: 22 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-34-compare.txt; SHA256 e1c730aa8b92bcffa825978574b75e4dfe3a8bb53b10839dda2607a6e01c6301.
Full base comparison job 35 retained: 5 lines; /var/tmp/gc-gate-ga-da3p7gle-ltbfn6gw/base-skip-job-35-compare.txt; SHA256 0d186793c6937fa2cdc9835bddb81650fe6edd1b2158e08cef37fb86d11c2874.

Only the gate record is committed above the reviewed source. Existing unrelated role-branch gate drafts are backed up by hash, excluded here and restored on the role branch. Safe-target, source-presence, record-size and official publish guards are mandatory before push.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-da3p7gle.c3/evidence
