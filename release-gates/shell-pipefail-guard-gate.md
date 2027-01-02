# Shell pipefail guard release gate

**Verdict:** **PASS**

bead: ga-ctmcxcvc
review: ga-cp13448j (closed PASS; final authorized round), root ga-1gn23y; refresh ga-ai12x4zd
replacement: PR#10506 replaces#9246; no old PR touched
deploy_mode: remote; base_branch: main; push_remote: origin
reviewed_commit: 7efd16b55cf75081a24a26060c4ff578b7e4cae5
gate_base_sha: f94e2b0a3792731e6cc75c70b58f40b97873618f
base_ref: origin/main
validation_merge: cbf2ab8b00bf2a439891c25800a294e44f6684da
validation_tree: 324c1839c6d556bbda79e775faff0f5ab54bf1bc
merge_state: clean (no conflicts)
base_kind: current-tip at gate start; later main0b merge-tree remains clean; pinned continuation authorized by mayor gcg-63665153
isolation: canonical own validation checkout; isolation wrapper explicitly reported PASS-THROUGH, not a cloned/stripped environment. Native environment and pinned bd retained in raw receipts; farm actions ran remotely.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Closed review ga-cp13448j records verdict pass on exact reviewed source, deploy_bead and deploy_commit match. Final authorized review covers nine new mechanical sites, rebase conflicts, drain form and symlink discovery fix; prior guard design already passed. No carryover substitution. |
| 2 | Acceptance criteria | PASS | Source inspected and all17 owned tests PASS by name within full canonical chain. Fixtures cover parser readers/scope/wrappers/parse-errors/discovery/symlinks/historical incidents. Canary floor296 and required directories enforced. Whole-source literal guard PASS0.11s. Generated BUILD/schema/docs/census drift clean, build+nogo and required policy guards green. Current Bazel/AGENTS commands supersede historical native ordinary-test wording; canonical native floors are separate mandatory coverage. Historical RED evidence retained in builder/review records, not claimed as new measurement. Sweep-review.diff examined completely: rewrites preserve polarity, producer stderr and status; byte prefix archive path uses explicit drain because process substitution is prohibited there. Sequencing fixes are ancestors of gate base. |
| 3 | Tests and required CI | PASS | Canonical complete chain rc0: PASS177974 FAIL0 SKIP633; all17 owned tests PASS by name; all691 raw skip occurrences qualified. Five fresh uncached farm phases and14 native steps passed. All three modified workflows completed their first actual runs successfully; six CI-required leaves CI-PASS on exact reviewed source. No waiver or unaccounted leaf. |
| 4 | No unresolved HIGH | PASS | Review records no security finding or blocker; zero unresolved HIGH. Informational limitations: read/break consumers and compound group readers remain outside analyzer; no live compound-reader miss in tracked shell at review. Document drain-table addition and git/walk symlink-set comment are info, no HIGH. |
| 5 | Clean final branch | PASS | Reviewed source and canonical scratch tracked clean at evaluation. The sole added publication artifact is this gate record; publisher enforces tracked/untracked cleanliness after its normal hooked commit before pushing. |
| 6 | Merge/build | PASS | Pinned f94 plus reviewed source built and nogo-vetted in scratch cbf2ab8b00bf2a439891c25800a294e44f6684da. C6 detached rc0. Current main0b also merge-tree clean before CI publication; no source rebase/merge by deployer. Both tree/base receipts retained. |
| 7 | One theme | PASS | One theme: prevent early-exit pipeline readers from changing shell checks under pipefail, including AST guard, source discovery, mechanical sweep, generated test BUILD deps, execution fingerprint update and contributor conventions. Cross-directory sweep is necessary to land whole-source guard green; no independent SDK feature or internal-only document contamination. |

## Criterion 3 evidence

test_exec_mode: remote-exec
test_cmd_scope: full-suite
test_counts: PASS177974 FAIL0 SKIP633
criterion3_valid: true
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/evidence/remote/logs
test_execution_record: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/evidence/execution.json
test_bead_json: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/proof/bead-c3.json (the actual saved launch bead; no external keys or prior-PR credit)
waiver_ref: none
failure_attribution: n/a (zero failures)
test_cmd:
```bash
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-ctmcxcvc GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-ctmcxcvc.jn6yu2vb --base f94e2b0a3792731e6cc75c70b58f40b97873618f --bead-json /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/proof/bead-c3.json --owned /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/evidence
```

Farm phase commands, exactly as recorded:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

diff_tests_executed:
  TestFormatPipefailFinding PASS (unit-81d8a9af827e251f6b12.log)
  TestGitAndWalkDiscoveryAgree PASS (unit-b0c13e82fd961ff4f637.log)
  TestPipefailGuardCatchesTheHistoricalIncidents PASS (unit-81d8a9af827e251f6b12.log)
  TestPipefailGuardDoesNotFlagSafeShapes PASS (unit-ee115c844954da53d34d.log)
  TestPipefailGuardFailsOnAParseError PASS (unit-b0c13e82fd961ff4f637.log)
  TestPipefailGuardFindsReadersAcrossLines PASS (unit-b0c13e82fd961ff4f637.log)
  TestPipefailGuardFlagsEarlyExitReaders PASS (unit-81d8a9af827e251f6b12.log)
  TestPipefailGuardFlagsMidPipelineStage PASS (unit-9f907e0fea7ca680f21c.log)
  TestPipefailGuardIgnoresCommentsHeredocsAndStrings PASS (unit-db0feb4ad70da6248282.log)
  TestPipefailGuardReportsProducerAndRewrite PASS (unit-271bc77ad6715453dfe1.log)
  TestPipefailGuardSortsFindingsByFileThenLine PASS (unit-9f907e0fea7ca680f21c.log)
  TestPipefailScopeRules PASS (unit-db0feb4ad70da6248282.log)
  TestPipefailWorkflowRunBlocks PASS (unit-271bc77ad6715453dfe1.log)
  TestShellNoEarlyExitReaderUnderPipefail PASS (unit-db0feb4ad70da6248282.log)
  TestShellSourceDiscoveryByContent PASS (unit-ee115c844954da53d34d.log)
  TestWalkShellSourcesFindsShellByContentAndPrunes PASS (unit-9f907e0fea7ca680f21c.log)
  TestWalkShellSourcesReadsThroughFileSymlinks PASS (unit-ee115c844954da53d34d.log)
GATE_TEST_EVIDENCE_RESULT ok: 17 diff-owned tests verified by name

test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 96, "results": 96, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 454, "results": 454, "retried": 0, "window_ok": true}}
split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
latency_leg: both TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget PASS under clear probe in original first attempt, retired seconds0.
native_floor: all14 steps complete rc0; canonical soft wait601s expired at unchanged threshold15, then native floor completed. This does not claim a low-load start.
native_floor_load: {"read_errors": 0, "run_max_load": 92.92, "run_mean_load": 77.25, "run_readings": 18, "run_start_load": 88.35, "threshold": 15, "wait_first_load": 51.2, "wait_max_load": 88.35, "wait_mean_load": 54.76, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 601}
native_floor_log_dir: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/evidence/remote/floor-logs
remote_slot: released before native floor.

skip_qualification: all691 raw occurrences qualified, comprising633 column-0 and58 indented lines; exact canonical counter crosscheck passed. No owned SKIP, no unqualified row.
skip_proof: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/proof/skip-audit/inventory-qualified.json
shared_hunks: two new scripts test files; actual41 skipping-package default/integration import closures reach neither scripts test-only helpers nor cipolicy. Root scripts has only test files plus six ignored standalone main generators, so it is not an importable library. No scripts-package SKIP occurred.
skip_base_comparisons_required: 0; all printed guard/declaration blobs byte-identical and no changed shared helper reaches a skipping binary.
skip_counter_and_reach_proof: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/proof/skip-audit/qualification-summary.json; /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/proof/skip-import-reach.json
skip_site_correction: program_status.go filename collision resolved to runtimetest/program_status.go:141, the t.Skip(s.reason) call. Exact reason originates in unchanged checkPS016:803-804 (Nudged fixture nil), not internal/runtime/program_status.go:141.

## Fast lanes and acceptance

C6: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/proof/c6-receipt.log; build+nogo PASS.
fast_lane: six independent fresh-view detached checks all rc0; format, policy/nogo plus required shell guards/check-hooks, real-source parser guard, generated Bazel BUILD drift, schema/docs drift, command census drift.
fast_lane_receipts: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/proof/fast-results.json
guard_wall_time: literal whole-source PASS0.11s; diagnostic only, no whole-suite substitution.
acceptance_details: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/proof/non-ci-criteria-review.json and complete /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/proof/sweep-review.diff
TDD: historical RED is builder/reviewer evidence, not a newly claimed gate measurement. New symlink fixture RED/GREEN and historical incident fixtures are retained in review ga-cp13448j.
sequencing: original orphan-sweep and pre-push fixes are on gate base; eventexport go-list failure already fails closed on current base, so the early observation is resolved.
known_red_precheck: check-routed-test-rows green on canonical merge; stale trackerga-1ptv4jey did not block.
review_info: no HIGH; known read/loop and compound group reader limitations remain. jsonl byte prefix path uses an explicit drain to preserve producer status while obeying its existing no-process-substitution invariant.

## Criterion 3c first real workflow runs

ci_lane_run: .github/workflows/bazel.yml | PASS | DRAFT-PR pre-PASS | https://github.com/gastownhall/gascity/actions/runs/53142147086 | attempt 1; 9 successful jobs, 5 skipped jobs; no rerun.
ci_lane_run: .github/workflows/bazel-nightly.yml | PASS | DISPATCHED pre-PASS | https://github.com/gastownhall/gascity/actions/runs/53142156344 | attempt 1; 15 successful jobs, 5 skipped jobs; no rerun.
ci_lane_run: .github/workflows/nightly.yml | PASS | DISPATCHED pre-PASS | https://github.com/gastownhall/gascity/actions/runs/53142166570 | attempt 1; 6 successful jobs, 0 skipped jobs; no rerun.

Dispatch set was exactly bazel-nightly.yml and nightly.yml; covered-by returned3 for each, and exact-SHA dispatch-run lookup returned no existing run before one request each. bazel.yml ran once through the draft, not directly dispatched. Raw run/job JSON and idempotency receipts: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/proof

## Criterion 3e required job accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-ctmcxcvc.jn6yu2vb f94e2b0a3792731e6cc75c70b58f40b97873618f 7efd16b55cf75081a24a26060c4ff578b7e4cae5 origin; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.
ci_required_closure_proof: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.ci-required/closure.txt
ci_required_accounting:
runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/53142147147/job/164562112350; exact reviewed head, attempt1; runner labels blacksmith-2vcpu-ubuntu-2404
changes | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/53142147147/job/164562231854; exact reviewed head, attempt1; runner labels blacksmith-2vcpu-ubuntu-2404
credential-provider-windows | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/53142147147/job/164562317847; exact reviewed head, attempt1; runner labels blacksmith-4vcpu-windows-2025
pack-gate | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/53142147147/job/164562317802; exact reviewed head, attempt1; runner labels blacksmith-32vcpu-ubuntu-2404
windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/53142147147/job/164562231873; exact reviewed head, attempt1; runner labels blacksmith-16vcpu-ubuntu-2404
windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/53142147147/job/164562231797; exact reviewed head, attempt1; runner labels blacksmith-4vcpu-windows-2025
windows_reach: credential-provider-windows none (helper rc0, empty stdout); windows-lane-test actual native CI-PASS, no deferral. Native evidence is not a claim of local execution.
deferred_to_pr_ci: none
not_covered: none
ci_required_green: https://github.com/gastownhall/gascity/actions/runs/53142147147
accounting_proof: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.ci-required/proof/accounting.json

## Publication and durable raw evidence

deploy_branch: deploy/ga-ctmcxcvc-gate
published_PR: https://github.com/gastownhall/gascity/pull/10506
ancestry_scope: required before publication; accepted bead IDs ga-ctmcxcvc, ga-1gn23y, ga-ai12x4zd; no cascade/id-free grant. Final guard receipt must be rc0; no reviewed-source rewrite.
cleanliness: only this gate record may be added; normal pre-commit active, status clean after commit is enforced before push.
canonical_archive: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-ctmcxcvc/canonical-chain-7efd16b55cf7-20270101T130518Z/raw-canonical-chain.tar.gz
canonical_archive_sha256: afb8856b80f8d0512d2277fe6479f7ca5079f0eac5c6b121c9395dc68fe77a04
canonical_archive_verified_members: 1886 (1862 raw evidence files); original files retained and rechecked unchanged.
other_evidence: completed fast/job/CI/publication receipts are preserved separately before run-finish.
merge_authority: MPR through mayor; no deployer merge. Clearance must be success on the exact PR head after this record is committed.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-ctmcxcvc.c3-evidence/evidence
