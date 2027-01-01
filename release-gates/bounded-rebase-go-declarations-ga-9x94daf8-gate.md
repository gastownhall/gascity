# Release gate: bounded rebase Go declaration checks

**Verdict:** **PASS**

- Deploy bead: ga-9x94daf8; source lineage: ga-nlvpzq, ga-x7rsyi9, ga-99czjsz4.
- Review: ga-d9fa22ht, PASS at the exact recorded source; no reviewer-added tests or review carryover.
- Reviewed source: `0cbd63b0658e47f7991c41e7a426cadbe1acab31`.
- Frozen base: `origin/main@bb850443bc17c315309edc5bd78b90d354281c1d`.
- Tested merge: `35fb38b90c6f99f954c728a81dff83ec3d0ac442`; tree `a80b3e49a7eb2a6bb3e4b2c2e4c41709a58656af`.
- Evidence root: `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-9x94daf8-gate-20261209.w22B8dQC`.
- Criterion-3 retained run: `/var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3`.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — ga-d9fa22ht binds its style/security/spec PASS to the exact source. Its attempted extra test was withdrawn; no extra-test commit is used. |
| 2 | Acceptance criteria met | PASS — the full-suite TestRebaseResolveLib PASS executes the complete Bash regression harness: the original malformed manifest conflict, nonempty diff3 bases, repeated top-level declarations/methods, shared import/local/heading edges, safe additive unions, and bounded sanitized diagnostics. Refusal cases assert rc12 with local/remote heads restored and no markers. The reviewed syntactic ceiling is preserved, below. |
| 3 | Tests, policy and required CI | PASS — the complete five-phase chain and all 14 native floor steps passed. The kept-log reader reports 164049 PASS, 0 FAIL, 624 SKIP; both tool-owned Go tests PASS by name. All skips have retained unchanged-site, guard and import-closure proofs. Six-leaf accounting is complete below; native Windows runtime remains for PR CI. |
| 4 | No unresolved HIGH findings | PASS — review records no blocking, major or minor security findings and no blocking style/spec finding. Documented nonblocking test gaps remain in follow-up ga-9onrwf90. |
| 5 | Final branch clean | PASS — the sanctioned worktree and the tested merge have empty git status before the gate record; publication adds only this record in a dedicated commit and re-checks final cleanliness. |
| 6 | Merge state and build | PASS — clean hook-disabled merge on the frozen current main. Remote-only bazel build/nogo //... passed all 1527 targets in 65.388s, no local fallback. The merged feature patch is byte-identical to the three-file reviewed feature patch. |
| 7 | Single feature theme | PASS — all six feature commits concern the repository bounded-rebase helper, its Bash fixtures and Go harness; all three net paths are under scripts/. All ancestry citations are confirmed lineage, not invented siblings. |

merge_state: clean (origin/main@bb850443bc17c315309edc5bd78b90d354281c1d)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
heavy_mode: none
failure_attribution: none (0 FAIL)
waiver_ref: none
ci_lane_run: n/a (no CI-config change in this feature patch)
platform_lane_log: n/a (no Windows-only owned rows)

## Execution and retained counts

test_exec_mode: remote-exec
test_cmd_scope: full-suite
farm_test_seconds: 13586.113
test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.GrVVxf --base bb850443bc17c315309edc5bd78b90d354281c1d --bead-json /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-9x94daf8-gate-20261209.w22B8dQC/bead-c3-launch.json --owned /var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3/evidence

The chain ran make -k check, acceptance, integration packages, full integration with the computed latency exclusion, then the separate latency leg. The exact recorded phase flags follow. Tests are uncached, attempt 1, remote-only, and inside each phase window; build/nogo may use its content cache.

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3/evidence/remote/logs logs=586 logs_with_results=515
test_counts: PASS=164049 FAIL=0 SKIP=624
  (top-level result lines, column 0, summed over the 586 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+59 more)
diff_tests_executed:
  TestRebaseResolveLibHoldsNoColumnOneConflictMarkers PASS (unit-271bc77ad6715453dfe1.log)
  TestRebaseResolveLibUsesBash3Syntax PASS (unit-db0feb4ad70da6248282.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
```

test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3/evidence/remote/logs

Additional whole-script coverage: the unchanged Go driver TestRebaseResolveLib reports PASS in unit-81d8a9af827e251f6b12.log. It executes scripts/test-rebase-resolve.sh as one harness and fails on a nonzero script exit. Its run_all calls every added fixture unconditionally; the script fails when its failure counter is nonzero. No separate Bash per-case result lines are claimed from the Go log.

test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 442, "results": 442, "retried": 0, "window_ok": true}}
rbe_state: active and verified by the run; full record at /var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3/evidence/rbe-state.json
fallback_reason: none
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 47.7856330871582, "waited_seconds": 0.001}
split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
floor_topup: complete, 14/14 steps exit0; commands/logs at /var/tmp/gc-heavy-gate/runs/ga-9x94daf8.c3/evidence/remote/floor-topup.json
floor_remote_slot: {"outcome": "released", "released": true}
floor_load: {"read_errors": 0, "run_max_load": 12.85, "run_mean_load": 10.8, "run_readings": 7, "run_start_load": 9.3, "threshold": 15, "wait_first_load": 9.3, "wait_max_load": 9.3, "wait_mean_load": 9.3, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS; complete=true; rc=0; first attempt only.
GATE_FARM_PROBE waiting waited=0s load1=64.22 load5=62.69 load15=30.04 cpus=32 threshold=50 max_wait=600s
GATE_FARM_PROBE verdict=clear waited=20s load1=45.99 load5=58.63 load15=29.40 cpus=32 threshold=50 max_wait=600s
GATE_FARM_PROBE window readings=7 max_load1=45.99 over_threshold=0 threshold=50

## Policy, drift and skip integrity

policy_lane: make fmt-check; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; explicit remote-only make lint/nogo; make check-schema — all PASS.
drift_lane: make bazel-sync with remote-only build flags, then git diff --exit-code — PASS.
known_red_precheck: proceed nothing-known-red; check-routed-test-rows passes; ga-1ptv4jey is a stale tracker, not an attribution or a hold.
ICU74: OK, operator-recorded loader hashes; native probes tmux3.8, dolt2.6.0, pinned bd1.3.4 passed.
fast-policy.log: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.GrVVxf head=35fb38b90c6f tree=a80b3e49a7eb dir=/var/tmp/gc-fresh-tree.CIQMR9 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.GrVVxf,bazel-out,bazel-testlogs
fast-policy.log: GATE_BASE_RECORD base=bb850443bc17c315309edc5bd78b90d354281c1d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.CIQMR9
fast-policy.log: GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
fast-extra.log: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.GrVVxf head=35fb38b90c6f tree=a80b3e49a7eb dir=/var/tmp/gc-fresh-tree.c4kTa5 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.GrVVxf,bazel-out,bazel-testlogs
fast-extra.log: GATE_BASE_RECORD base=bb850443bc17c315309edc5bd78b90d354281c1d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.c4kTa5
fast-extra.log: GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
drift.log: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.GrVVxf head=35fb38b90c6f tree=a80b3e49a7eb dir=/var/tmp/gc-fresh-tree.ZVn6zC modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.GrVVxf,bazel-out,bazel-testlogs
drift.log: GATE_BASE_RECORD base=bb850443bc17c315309edc5bd78b90d354281c1d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.ZVn6zC

skip_justification: 682 raw SKIP events resolved to 318 unchanged source sites, 109 ambiguous basenames resolved,zero unresolved. All 52 import-closure queries succeeded. The only changed shared Go package is scripts, which no skipped test binary imports; there are no SKIP events in scripts. Zero base controls are required. Every retained row names its unchanged guard, printed reason and reach proof. All 1144 farm log/XML artifacts were re-hashed against their CAS digests.
skip_inventory: full inventory in the immutable execution record; per-row source/guard proof at /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-9x94daf8-gate-20261209.w22B8dQC/not-owned-skip-evidence.json; canonical explain/site output at /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-9x94daf8-gate-20261209.w22B8dQC/skip-files-explain.txt.

## Required-CI accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.GrVVxf bb850443bc17c315309edc5bd78b90d354281c1d 0cbd63b0658e47f7991c41e7a426cadbe1acab31 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

ci_required_accounting: runner-policy | LOCAL-PASS | {"command": "EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py", "evidence": "/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-9x94daf8-gate-20261209.w22B8dQC/ci-runner-policy-output.txt", "exit_code": 0}
ci_required_accounting: changes | LOCAL-PASS | {"command": "ci_required_triggers.py /var/tmp/gc-merge-validate.GrVVxf bb850443bc17c315309edc5bd78b90d354281c1d 0cbd63b0658e47f7991c41e7a426cadbe1acab31 fork", "evidence": "/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-9x94daf8-gate-20261209.w22B8dQC/ci-required-closure.txt", "exit_code": 0}
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED | {"row": "credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'"}
ci_required_accounting: pack-gate | NOT-TRIGGERED | {"row": "pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'"}
ci_required_accounting: windows-lane | LOCAL-PASS | {"command": "/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-9x94daf8-gate-20261209.w22B8dQC/ci-windows-cross.sh", "evidence": "/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-9x94daf8-gate-20261209.w22B8dQC/ci-windows-cross-output.txt", "exit_code": 0}
ci_required_accounting: windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | {"evidence": "/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-9x94daf8-gate-20261209.w22B8dQC/windows-native-reach.txt", "reach": "none", "runner": "blacksmith-4vcpu-windows-2025"}

windows_reach: windows-lane-test none (its own Windows build/test import closure, CGO0, amd64); credential-provider-windows none (filter not triggered).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

The cross lane used its exact CI commands: Windows build/test compilation for ./..., Windows build/test compilation for tools/nogo/analyzers/..., and Darwin build/test compilation for ./.... Its tests compile with -run ^$ -exec /bin/true; native Windows runtime is not scored LOCAL-PASS. Runner policy resolves the deferred runner to blacksmith-4vcpu-windows-2025.

## Scope and limits

The mandatory stack-aware ancestry guard passed using only confirmed lineage ids ga-9x94daf8, ga-nlvpzq, ga-x7rsyi9 and ga-99czjsz4. No cascade, carry-proof escape or live stack was used. No source rebase, history rewrite or branch-tip substitution occurred.

The detector is syntactic: it checks Go parsing, column-one top-level declarations/methods, nonempty Go diff3 bases, and shared leading/trailing nontrivial lines. Grouped declarations, in-block locals, middle-of-hunk repetitions and the header's raw-string limitations still rely on the existing build/vet backstop. Do not describe this change as detecting every duplicated declaration. The city pack maintains a separate helper copy.

## Local CI lane admission

ci-runner-policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.GrVVxf head=35fb38b90c6f tree=a80b3e49a7eb dir=/var/tmp/gc-fresh-tree.Fkax54 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.GrVVxf,bazel-out
ci-runner-policy: GATE_BASE_RECORD base=bb850443bc17c315309edc5bd78b90d354281c1d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Fkax54
ci-runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.01 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.01 wait_max_load=12.01 wait_mean_load=12.01 wait_readings=1 read_errors=0
ci-windows-cross: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.GrVVxf head=35fb38b90c6f tree=a80b3e49a7eb dir=/var/tmp/gc-fresh-tree.BPF5V7 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.GrVVxf,bazel-out
ci-windows-cross: GATE_BASE_RECORD base=bb850443bc17c315309edc5bd78b90d354281c1d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.BPF5V7
ci-windows-cross: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=8.79 run_max_load=17.80 run_mean_load=14.24 run_readings=7 wait_first_load=8.79 wait_max_load=8.79 wait_mean_load=8.79 wait_readings=1 read_errors=0

Opening this PR is the gate outcome. Merge requires CI / required green on the exact PR head and windows-lane-test success; that runtime job runs on every PR.

## Phase entry commands

BAZEL_FLAGS is the per-phase value recorded above; the latency expression is derived from the one committed gate-latency-tests list, not selected by hand.

```text
unit: make -k check
acceptance: bazel test $BAZEL_FLAGS --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests
integration-packages: bazel test $BAZEL_FLAGS --config=integration //test:integration_packages
integration-full: bazel test $BAZEL_FLAGS --config=integration --test_arg=-test.v --test_arg=-test.skip=$latency_re //test/integration:integration_test
integration-latency: bazel test $BAZEL_FLAGS --config=integration --test_arg=-test.v --test_filter=$latency_re --test_sharding_strategy=disabled --run_under=$probe //test/integration:integration_test
GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$
```
