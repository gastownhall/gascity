# Graph-create serialization retry release gate

**Verdict:** **PASS**

- Evaluated: 2026-12-22T02:26:20Z; deploy ga-609r8bys; build ga-356hxr16; review ga-0zod7y3i.
- Reviewed source, resolved in this repository: 1a14e7ce4baeaa90e610988a6803051cae2b4ef7.
- Deploy mode: remote; push remote: fork; PR base: main.
- Gate base: ec2eaeb403b3dd818f5f517e9e2257c8d594cbbc; materialized and tested merge: 1eb216eb7d4da7275cde6aed39914282fe1d40b0.
- merge_state: clean (origin/main@ec2eaeb403b3dd818f5f517e9e2257c8d594cbbc).
- gate_base_kind: current-tip.
- merge_validation: clean merge built and vetted here; merge authority verifies the final merge and current required CI.
- Source scope: two files in internal/beads, +135/-1; no independent feature, internal-doc contamination, dependency or CI-config change.
- Upstream advanced after the run: fetch before publication saw origin/main@42e1c33bdd0595b5700827787f97ae66623b4c6d; the gate pin above is unchanged. Source remains unlanded. No rebase performed.
- Criteria: canonical pack release-gate-criteria fragment and repository TESTING.md. This repository has no docs/PROJECT_MANIFEST.md.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS: exact-source reviewer ga-0zod7y3i PASS; no carryover/reviewer-added commit. |
| 2 | Acceptance | PASS: all executable done-when checks independently verified below; required PR-body content prepared, with readback required before clearance/handoff. |
| 3 | Tests | PASS: full-suite validator true, exit0; 168136 PASS, 0 FAIL, 630 non-owned SKIP; all4 owned tests PASS by name, separate required split-strict PASS and all6 CI leaves accounted. |
| 4 | High review findings | PASS: zero unresolved high/security blockers. Optional comment wording/advisory follow-up ga-27hkef6l does not block. |
| 5 | Clean final branch | PASS: source worktree/index clean before this record; publication carries reviewed source plus one gate-record commit, followed by a clean-index push guard. |
| 6 | Merge state/build | PASS: clean merged tree above; bazel build --config=remote-exec --noremote_local_fallback //... exit0, including nogo/vet. |
| 7 | Single feature theme | PASS: bounded replay of graph creation after non-ambiguous transient write failures. Scope guard accepts only deploy/build lineage; no stack/cascade/ID-free binding. |

## Acceptance evidence

- Independent expected-RED control: actual test-only parent f4d373aa79ea3812d52a9261628f3dfb70548ac2 fails RetriesSerializationConflict and StopsAfterSerializationAttempts by name, with exactly one runner call and expected Bazel exit3. The control's verified exit0 means the expected failures were observed; it is separate from suite evidence. Proof: /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/proof/red-control/.
- Four owned regression tests each PASS by name in unit and integration-packages:
  TestBdStoreApplyGraphPlanRetriesSerializationConflict,
  TestBdStoreApplyGraphPlanStopsAfterSerializationAttempts,
  TestBdStoreApplyGraphPlanDoesNotReplayAmbiguousErrors,
  TestBdStoreApplyGraphPlanDoesNotRetryInvalidPlan.
- Inspected production loop and assertions: at most3 identical argv/plan-file attempts; 25/50ms pauses; last error preserved; write-budget telemetry once. All5 ambiguous-error cells and invalid plan make one call; no doltlite auto-commit flag is introduced.
- Exact retry predicate is isBdTransientWriteError AND NOT isBdAmbiguousWriteError, as specified by the build bead. It includes the existing catalog/SQLite transient classes, so the PR body describes that predicate accurately rather than claiming every replay is necessarily Error1213.
- Pinned bd v1.4.0 source resolves to 98652e20e06d6e1f5d20c54533dd5640119f6bc2. Independently inspected internal/storage/uow/doltserver_tx.go: serialization failures return after rollback; post-durable-commit failures are logged rather than returned. Kept source: /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/proof/rollback/.
- Full internal/beads target passes in both suite configurations. Full make-check shell guards/policy and Bazel test //... pass. Full integration prints TestAdoptPRFormulaCompileAndRun PASS (233.66s); raw integration-full-0c1c194fca4897b865f3.log.
- PR publication guard: draft explains why timed out after, i/o timeout, invalid connection, broken pipe and deadline exceeded remain fail-fast (a committed graph may otherwise be duplicated; #5511); names the NativeDoltStore.ApplyGraphPlanWithStorage sibling gap in native_dolt_store.go, its bd15s budget, and separate #9438. Compare the actual PR body with the prepared body and check these facts before posting clearance. No already-open PR/body verification is claimed here.

## Fast lanes and suite

- Criterion6 proof: /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/proof/fast/build-result.log.
- Fast lane first, separate fresh view per lane: changed-Go gofmt and git diff --check; four make-check shell guards; full make-lint nogo recipe (bazel build --keep_going --output_groups=nogo_fix //... with remote-exec/no local fallback); make bazel-sync then git diff --exit-code. All exit0. Proof: /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/proof/fast/fast-result.log.
- GATE_ICU74: OK; exact recorded loader hashes at /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/icu74.txt.
- heavy_mode: none; known-red precheck: proceed, fix-carrying build ga-356hxr16 with gc.fixes_tracker=ga-dam21ir0.
- test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-609r8bys.RILu9t --base ec2eaeb403b3dd818f5f517e9e2257c8d594cbbc --bead-json /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/evidence.
- Environment: GC_GATE_REMOTE_ENABLED=1, GC_GATE_DELTA=shadow, remote floor25GiB/cap2, bounded local load wait. Service survives session recycling.
- test_cmd_scope: full-suite.
- test_exec_mode: remote-exec.
- test_counts: PASS=168136 FAIL=0 SKIP=630 (top-level result events over608 kept logs, summed across jobs, not unique tests). Split-strict is additionally certified in its own30-shard lane.
- diff_tests_executed: all4 names above PASS; independent reader /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/proof/by-name-final.txt.
- test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/evidence/remote/logs.
- test_exec_bep: five phase *.evidence.json below /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/evidence/remote, all remote/uncached/attempt1/in-window/no fallback.

| Phase | Results | Remote | Cached | Retried | Window valid |
|---|---:|---:|---:|---:|---|
| unit | 452 | 452 | 0 | 0 | True |
| acceptance | 26 | 26 | 0 | 0 | True |
| integration-packages | 98 | 98 | 0 | 0 | True |
| integration-full | 17 | 17 | 0 | 0 | True |
| integration-latency | 1 | 1 | 0 | 0 | True |

- split_strict: required, PASS; cmd/gc24 shards plus internal/api6 shards, remote30/30, cached0, retries0; workflow's own verdict rc0, ratchet/tests PASS, missing reports0. Evidence/logs kept under evidence/remote/split-strict/.
- farm_test_seconds: 15233.521.
- rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}.
- admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 940.7867240905762, "waited_seconds": 0.001}.
- fallback_reason: none; owned_topup: none needed.
- floor_topup: complete, all14 steps exit0, including beadstest, environment-absence groups, Darwin compile and runner self-tests.
- Local-floor load: {"read_errors": 0, "run_max_load": 11.01, "run_mean_load": 10.38, "run_readings": 6, "run_start_load": 9.82, "threshold": 15, "wait_first_load": 9.82, "wait_max_load": 9.82, "wait_mean_load": 9.82, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}.
- Whole driver: load_threshold15, load_waited_seconds0, load_wait_timed_out0, run_start_load12.15, run_max_load13.42, run_mean_load10.36, run_readings48.
- latency_leg: clear probe after20s, both budget tests PASS; max load1=44.87 below50 during measured window; full integration excludes the latency names.
- delta_gate: shadow/full, reason=not-gate-pr, applied=false; no previous clearance used.
- skip_inventory: execution.json contains names/reasons/classes; independent all-lane inventory /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/proof/skips/all-skip-rows.json has886 rows including subtests,480 unique source sites, all line_in_hunk=no/UNCHANGED; no unresolved site or unknown reason.
- SHARED-HUNKS: only internal/beads/bdstore_test.go (new constant and graphApplyRunner/graphApplyOnePlan helpers used solely by the4 new tests). No existing test body or skip guard changes; external binaries cannot import this _test.go file. Measured at the pinned base with the same configurations: all18 unit,17 integration-package and5 native-floor shared-package SKIPs pre-existing, zero new/reason-changed/owned/no-reason skips. Exact reasons/sites and comparisons: /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/proof/skip-baseline/. Other platform, opt-in, API-capability and environment reasons remain in the full inventory; every environment-absence group received its mandatory local top-up.
- ci_lane_run: n/a, no CI-config diff; failure_attribution: none; waiver_ref: none.
- Execution packet SHA256: 5f02545d49734080d1adcfe4cbc43a8103a4a3442cecc30e65f0f4066320abf5.

## Required-CI accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-609r8bys.RILu9t ec2eaeb403b3dd818f5f517e9e2257c8d594cbbc 1a14e7ce4baeaa90e610988a6803051cae2b4ef7 fork
Workflow blob: 3e3d862bca69271ddf02df0848da25899b5a3293. Tool reports6 LEAF jobs; aggregators receive no status. Closure: /var/tmp/gc-heavy-gate/runs/ga-609r8bys.ci-required/closure.txt.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact runner_policy.py command: EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH empty, GITHUB_OUTPUT=runner-policy.out; exit0; /var/tmp/gc-heavy-gate/runs/ga-609r8bys.ci-required/runner-policy.log and .out. |
| changes | LOCAL-PASS | ci_required_triggers.py command below, exit0; shared filter matches both changed files, suite_mode full. |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | Triggered by shared filter; own windows_reach.sh exits0 with no changed file in its plain/integration Windows closure. No extra vet required. |
| pack-gate | LOCAL-PASS | Exact bundled-pin check and live-registry-smoke CI retry loops, GC_TEST_GASCITY_PACKS_REGISTRY=main for smoke; exit0. Both read-only network probes exit0. /var/tmp/gc-heavy-gate/runs/ga-609r8bys.ci-required/proof/pack-gate/output.txt. |
| windows-lane | LOCAL-PASS | Exact GOOS=windows build/test compilation, tools/nogo analyzer build/test compilation, GOOS=darwin build/test compilation; exit0. /var/tmp/gc-heavy-gate/runs/ga-609r8bys.ci-required/proof/windows-lane/output.txt. Compilation only. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Independently computed CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go list -test -deps closure of test.txt plus herdr; transitional Windows-only list empty. Neither changed file reaches this job. Own proof: native-windows-main-closure.json and native-windows-reach.txt. |

windows_reach: credential-provider-windows none (windows_reach.sh plain/integration closures); windows-lane-test none (its own native allowlist/herdr closure, computed independently). Retained command outputs and main-module compiled inputs under /var/tmp/gc-heavy-gate/runs/ga-609r8bys.ci-required.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none

- Windows/Darwin load: threshold15 wait0 start12.11 max17.31 mean16.17,8 run samples; exact summary in proof/windows-lane/output.txt.
- Pack-job load: see exact LOAD_GATE_SUMMARY in proof/pack-gate/output.txt.
- Network preconditions: git ls-remote https://github.com/gastownhall/gascity-packs.git HEAD and curl --fail --location https://raw.githubusercontent.com/gastownhall/gascity-packs/main/registry.toml, both exit0; stderr empty. Own CI commands then ran locally, in a separate fresh view after windows-lane finished. No host-gap deferral.
- This PASS authorizes PR-open. Merge requires CI / required and both deferred native Windows jobs green on the exact PR head. Merge authority remains MPR.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-609r8bys.c3/evidence
