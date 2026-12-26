# Managed Dolt listener ownership release gate

**Verdict:** **PASS**

Evaluated 2026-12-10T04:06:17.931058+00:00 for `ga-143gpzd2`.

- Review: `ga-252qixhd`, fresh PASS explicitly bound to replacement source `7f7b3ea8ab226cb139a50246b7e058f8e8172c65`.
- `deploy_mode: remote`; base repository `gastownhall/gascity`; `push_remote: fork`.
- Reviewed source: `7f7b3ea8ab226cb139a50246b7e058f8e8172c65`. Provenance branch `builder/ga-bcow66y` is not a publication target.
- `gate_base: bb850443bc17c315309edc5bd78b90d354281c1d`; `gate_base_kind: current-tip`.
- Canonical hook-disabled merge: `e656e82d708d72fae2e7f3e609d1de57026b5de6`; tree `0f2df2bbfcf44a994e59b596879d0e51cff9f65e`.
- `merge_state: clean (origin/main@bb850443bc17c315309edc5bd78b90d354281c1d)`.
- `merge_validation: merge result built and vetted here`.
- `criteria_source: deploy release-gate protocol; TESTING.md, Makefile and the merged CI workflow supply the commands` (`docs/PROJECT_MANIFEST.md` is absent).
- Full retained evidence: `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe`; canonical C3 record: `/var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/evidence/execution.json`.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Fresh review ga-252qixhd names the exact reviewed SHA; no reviewer-added tests and no review-carryover substitution. |
| 2 | Acceptance criteria met | PASS | Initial and confirmation probes check listener PID before SQL probing; a foreign live holder returns the typed port/holder/started-PID error immediately; unknown ownership remains retryable and fails closed. New regressions and the healthy CLI/reuse callers passed below. |
| 3 | Tests, policy, drift and required CI accounting | PASS | Complete five-phase remote suite, required split-strict lane, all 14 native floor steps, three owned tests by name, five successful base SKIP controls, and all six CI leaves accounted below. Native Windows runtime is deferred to PR CI. |
| 4 | No unresolved HIGH review findings | PASS | The source-bound review reports no blocker/major/high finding; informational limitations are preserved in the PR description. |
| 5 | Clean final code state | PASS | Canonical merge and publication worktree have clean tracked/untracked status before creation of this record. Publication adds only this record as a separate commit; the final clean-status guard runs before push. |
| 6 | Merge state recorded and build/vet pass | PASS | Clean merge on the frozen base; isolated remote-only bazel build/nogo //... completed 1,527 targets successfully in 243.295s. |
| 7 | One feature theme | PASS | Three feature files under cmd/gc: listener-PID readiness checks, their dedicated regressions, and registration in BUILD.bazel (+167/-4). All three source commits cite the original scope bead ga-a6xhcv. |

## Source and acceptance proof

The replacement source and rejected historical tip have the same complete tree, independently verified in `review-repair-tree-proof.json`; only the commit message was repaired. This gate uses the fresh review of the replacement SHA. Both Go file blobs are identical between reviewed source and the canonical merge; the BUILD change is the same sole test-file registration in main's newer list. BUILD context moved, so no context-sensitive patch-id carryover is claimed. Exact blob and edit evidence is `merged-feature-content-proof.json`.

Mandatory ancestry guard returned 0 using the absolute pack library with confirmed scope ids `ga-143gpzd2`, ga-a6xhcv, ga-bcow66y, ga-81zv37x and ga-252qixhd. Cascade resolver returned no marker and no live stack was found. Full arguments/output are retained in `ancestry.sh`, `ancestry.stdout`, `ancestry.stderr` and `ancestry-exit.txt`. No rebase or source-tip substitution occurred.

`gc dolt-state wait-ready` and existing managed-server reuse retain healthy-owner behavior. These existing acceptance callers passed in the complete integration-packages output:

- `TestDoltStateExistingManagedCmdReportsReusableOwnedServer` PASS: integration-packages-bf8ed8ba46004086b3b9.log
- `TestDoltStateWaitReadyCmdReturnsReady` PASS: integration-packages-9326181a736eb30b71ca.log
- `TestManagedDoltWaitReadyWithPasswordUsesDirectQueryProbe` PASS: integration-packages-75af79934639abaae69c.log

The parent ga-xbwqpw and historical build/review beads are outside this deploy's close scope. Source-lineage references are ga-a6xhcv and ga-bcow66y; the rejected prior verdict is not reused.

## Full test command and actual results

```text
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-143gpzd2 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.o8j7pyd8 --base bb850443bc17c315309edc5bd78b90d354281c1d --bead-json /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/bead-c3-launch.json --owned /var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/evidence

test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

`test_cmd_scope: full-suite`; `test_exec_mode: remote-exec`; `heavy_mode: none`; `fallback_reason: none`; `waiver_ref: none`; `failure_attribution: none`.

The canonical runner ran unit make -k check, acceptance, integration-packages, full integration minus the two named latency budgets, and their separate latency phase. No hand-selected suite subset or cached test result is credited. Build/nogo and generation may use cache.

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/evidence/remote/logs logs=586 logs_with_results=515
test_counts: PASS=164058 FAIL=0 SKIP=624
  (top-level result lines, column 0, summed over the 586 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+59 more)
diff_tests_executed:
  TestCheckManagedDoltPortOwner PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-10cc7795c0ec199a5530.log)
  TestConfirmManagedDoltStillReadyFailsWhenPortHolderChanged PASS (integration-packages-18745ddf7d62465654f5.log, unit-5a9df316125cd0aeff2e.log)
  TestWaitForManagedDoltReadyRefusesPortHeldByAnotherProcess PASS (integration-packages-bc482d2ae768251ad47f.log, unit-cd6930bb0d0da8646500.log)
GATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name
```

`test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/evidence/remote/logs`. Those 586 kept logs provide the canonical top-level PASS/FAIL/SKIP account; the separate strict lane and subtests also appear in the larger raw SKIP audit. No per-job logs are deleted.

| Phase | Results | Executed remotely | Remote/local cache | Retries | Phase window |
|---|---:|---:|---|---:|---|
| unit | 442 | 442 | 0 / 0 | 0 | valid |
| acceptance | 25 | 25 | 0 / 0 | 0 | valid |
| integration-packages | 87 | 87 | 0 / 0 | 0 | valid |
| integration-full | 17 | 17 | 0 / 0 | 0 | valid |
| integration-latency | 1 | 1 | 0 / 0 | 0 | valid |

`test_exec_bep:` every listed phase has strategy remote, attempt 1, zero cached flags and a valid phase window; full reports are the phase `.evidence.json` files and original BEPs. `farm_test_seconds: 15924.902` (includes strict lane). `admission: {"class":"remote","floor_gib":25.0,"free_gib":41.01249313354492,"waited_seconds":0.001,"cap":2}`. `rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}`.

`split_strict: required=true result=pass ok=true shards=30 targets=2`; both planned targets ran on the farm. The workflow's own verdict step exited 0: ratchet PASS, combined line caps PASS, zero shards with new failing tests and zero missing reports. Evidence: `/var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/evidence/remote/split-strict/result.json` and `split-strict-summary.md` beside it.

`latency_leg: measured`, attempt 1 only, both named budgets PASS under probe clear. Threshold 50; probe waited 20s, clear load1=45.33; measurement window 6 readings, max45.33, over-threshold0. Main integration ran neither latency test. Full probe/window/result data is in execution.json.latency_leg.

`floor_topup: complete=true 14/14 exit0`; `owned_topup: none` (all three owners passed in the main logs). Remote admission was released before native checks. Native checks: cmd/gc, examples/gastown, internal/beads, beadstest, beads/exec, doctor, herdr, runtimetest, tmux, acceptance/helpers, integration, Darwin fsys compile and the two runner self-tests.

`load_threshold: 15`; `load_waited_seconds: 0`; `load_wait_timed_out: 0`; `run_start_load: 10.08`; `run_max_load: 14.23`; `run_mean_load: 12.95`; `run_readings: 7`; `read_errors: 0` (native floor).

Runtime probe used the isolation wrapper and pinned tmux3.8/Dolt2.6.0/bd1.3.4 before the suite. GasCity uses the wrapper's pass-through mode; detached services removed role/live-store context and the wrapper pinned bd, rather than claiming a cloned clean environment. The preflight load wait was 210s, timeout0, start13.89, read_errors0. ICU74 hashes/provenance were checked, verdict OK (`icu74.txt`). Mayor's disk-headroom FYI gcg-28780545 was read and acknowledged (gcg-28794881, peek-verified); all native steps finished exit0 and no freeze was observed. No spoiled local result is used.

## SKIP evidence

`skip_inventory:` canonical inventory is execution.json.skip_inventory. The retained source audit verified 1,204 raw CAS log/XML artifacts by checksum and size, then mapped 880 raw events to 319 unchanged source sites; 114 ambiguous basenames were resolved with target-package/import evidence and none remain unresolved. Raw files are retained; derived logs only remove Go1.27's SYN transport byte.

`SHARED-HUNKS cmd/gc/dolt_wait_ready_test.go:1` names requireProcTCPTables, startLiveBystander, listenerPort and file-level imports. Every potentially reachable changed helper package is covered by the following base comparisons. Each used the same phase/target or native command at frozen base `bb850443bc17c315309edc5bd78b90d354281c1d` and canonical --compare-skips verified every selected SKIP has the same reason. Exact test lists, complete argv, output and hashes are in `base-skip-results.json`; these focused controls are counterexamples, not substitutes for the full source suite.

| Phase | Target/package | Selected parent names | Exit | Comparison | Kept base log |
|---|---|---:|---:|---|---|
| integration-packages | //cmd/gc:gc_test | 42 | 0 | ALL PRE-EXISTING | /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/0-integration-packages-gc_test.base.log |
| split-strict | //cmd/gc:gc_split_strict_test | 160 | 0 | ALL PRE-EXISTING | /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/1-split-strict-gc_split_strict_test.base.log |
| unit | //cmd/gc:gc_sim_exec_test | 4 | 0 | ALL PRE-EXISTING | /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/2-unit-gc_sim_exec_test.base.log |
| unit | //cmd/gc:gc_test | 160 | 0 | ALL PRE-EXISTING | /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/3-unit-gc_test.base.log |
| native-floor | cmd/gc | 6 | 0 | ALL PRE-EXISTING | /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/native-0.base.log |

COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a05, head rbe-a00)

Every remaining not-owned SKIP has its guard text, canonical file --explain and --site UNCHANGED proof, measured test-binary import closure, printed reason and cause proof in `not-owned-skip-evidence.json`. Complete support: `skip-files-explain.txt`, `skip-site-evidence.txt`, `skip-import-closures.json` and the resolved audit. All five controls passed. Baseline logs/XML were archived and hash-verified before the temporary base and its Bazel output base were removed.

## Fast lane and CI-required closure

`fast_lane: PASS` before environment setup and the suite. `policy_lane: make fmt-check; four shell guards; make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'; make check-schema -> PASS`. `drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code -> PASS`. Every lane used its own fresh committed view and the frozen gate base. Pinned golangci-lint2.14.0 resolved2.14.0, mismatch=false. Known-red precheck ran once, proceed=nothing-known-red; tracked guard ga-1ptv4jey now passes and is recorded as stale, not attributed or closed here.

C6 farm/load decision: `GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc`.

```text
fast-policy.log
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.o8j7pyd8 head=e656e82d708d tree=0f2df2bbfcf4 dir=/var/tmp/gc-fresh-tree.hwqNNg modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.o8j7pyd8,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=bb850443bc17c315309edc5bd78b90d354281c1d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.hwqNNg
GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
fast-extra.log
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.o8j7pyd8 head=e656e82d708d tree=0f2df2bbfcf4 dir=/var/tmp/gc-fresh-tree.Aiujp1 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.o8j7pyd8,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=bb850443bc17c315309edc5bd78b90d354281c1d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Aiujp1
GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
drift.log
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.o8j7pyd8 head=e656e82d708d tree=0f2df2bbfcf4 dir=/var/tmp/gc-fresh-tree.vXyPFn modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.o8j7pyd8,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=bb850443bc17c315309edc5bd78b90d354281c1d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.vXyPFn
ci-runner-policy-output.txt
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.o8j7pyd8 head=e656e82d708d tree=0f2df2bbfcf4 dir=/var/tmp/gc-fresh-tree.5Ledz0 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.o8j7pyd8,bazel-out
GATE_BASE_RECORD base=bb850443bc17c315309edc5bd78b90d354281c1d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.5Ledz0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=330 wait_timed_out=0 run_start_load=14.32 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=19.64 wait_max_load=24.23 wait_mean_load=19.66 wait_readings=12 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/ci-runner-policy/telemetry/gate.w1-146930 sweeps=1 gaps=0 source_errors=0 unsupported=6 bytes=5468 overhead_cpu_ms=47
ci-windows-cross-output.txt
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.o8j7pyd8 head=e656e82d708d tree=0f2df2bbfcf4 dir=/var/tmp/gc-fresh-tree.USczWP modified=0 untracked=0 ignored=2 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/
GATE_BASE_RECORD base=bb850443bc17c315309edc5bd78b90d354281c1d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.USczWP
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=7.05 run_max_load=105.47 run_mean_load=61.38 run_readings=14 wait_first_load=7.05 wait_max_load=7.05 wait_mean_load=7.05 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/ci-windows-cross/telemetry/gate.w1-2897639 sweeps=442 gaps=0 source_errors=0 unsupported=6 bytes=1455641 overhead_cpu_ms=4913
```

`ci_lane_run: n/a (no CI-config change)`; `platform_lane_log: n/a (no Windows-only owned test)`.

`ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.o8j7pyd8 bb850443bc17c315309edc5bd78b90d354281c1d 7f7b3ea8ab226cb139a50246b7e058f8e8172c65 fork`; merged workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; 6 LEAF jobs require a status. It was derived after the full suite. Aggregators check/ci-required only roll up these jobs.

| CI leaf | Accounting status | Exact command/trigger and evidence |
|---|---|---|
| changes | LOCAL-PASS | ci_required_triggers.py /var/tmp/gc-merge-validate.o8j7pyd8 bb850443bc17c315309edc5bd78b90d354281c1d 7f7b3ea8ab226cb139a50246b7e058f8e8172c65 fork; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/ci-required-closure.txt |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/ci-runner-policy-output.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'; tool row |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'; tool row |
| windows-lane | LOCAL-PASS | /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/ci-windows-cross.sh; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/ci-windows-cross-output.txt |
| windows-lane-test | DEFERRED-TO-PR-CI (non-linux-runner) | runner blacksmith-4vcpu-windows-2025; changed reach none; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-143gpzd2-gate-20261209.mah7vfoe/windows-native-reach.txt |

The windows-lane command script ran its six exact CI commands, including tools/nogo's Windows analyzer build/test compilation and Darwin build/test compilation. Its Go commands are the exact-job exception ga-f4hzfz5; cross-compilation is not native Windows runtime test evidence. Linux jobs ran one at a time, through fresh-tree/gate-base/load/isolation wrappers. Both independently computed Windows reach sets exited0 with no changed inputs; native Windows uses its own listed package closure, not the credential lane's graph. No Windows vet add-on is owed. Job/step environment and resolved runner are recorded with the workflow and outputs.

`windows_reach: none (credential and native-Windows jobs independently)`.
`deferred_to_pr_ci: windows-lane-test (non-linux-runner)`.
`not_covered: none`.

This PASS authorizes PR opening. Merge authority must require CI / required and the deferred native-Windows job to be green on the exact published head.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-143gpzd2.c3/evidence
