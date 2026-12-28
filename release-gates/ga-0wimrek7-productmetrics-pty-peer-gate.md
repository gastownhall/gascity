# Release gate: productmetrics PTY peer

**Verdict:** **PASS**

Bead: ga-0wimrek7; build: ga-x9m2li; review: ga-73b7jefx.
Recorded: 2026-12-04T20:26:13.664432+00:00
Reviewed source: b0d40b3ac0ffc9be6e73ec094ccec82509c4bdfb
Validated merge tree: 44d7f99ff24c206a84720788731de10f6ce48815
deploy_mode: remote; branch: deploy/ga-0wimrek7-gate; push_remote: fork
PASS authorizes opening the PR. MPR owns the merge; required PR CI and both deferred native Windows jobs must succeed on its exact head.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Review explicitly binds the pinned source. The reviewer-added test-only commit was independently verified by reviewer-added-tests.sh. |
| 2 | Acceptance criteria met | PASS | The helper uses TIOCGPTPEER on its master; only ENOTTY/EINVAL fall back to the path. Both owned tests, all six peer subtests, and the existing control-flow contract pass by name. Darwin is unchanged. Fresh BUILD regeneration, format and nogo pass. Exact fleet-wrapper follow-through is disclosed below. |
| 3 | Tests pass | PASS | 162,756 PASS / 0 FAIL / 612 top-level SKIP; full five-phase chain, required split-strict lane, native floor, per-test SKIP proofs and all six CI leaves accounted below. |
| 4 | No unresolved high-severity findings | PASS | No security finding or HIGH/blocking review finding. Missing O_CLOEXEC on the test-helper peer remains the recorded, nonblocking P4 follow-up. |
| 5 | Final branch clean | PASS | The isolated branch was cut at the exact reviewed source with clean status. This gate record is the sole publication addition; commit and push guards verify the resulting clean tree. |
| 6 | Merge state recorded; merged tree builds/vets | PASS | Clean materialization on the pinned main tip. All 1,511 Bazel targets built successfully with nogo; the full suite ran on that same merge tree. |
| 7 | Single feature theme | PASS | Three source commits and four files implement and register one Linux PTY test-helper fix. Ancestry denylist/citation checks passed for the deploy and linked build IDs; there is no stack. |

merge_state: clean (origin/main@7d17f8fcd8608370ce60c53e417b0e1dd7450dbc)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc
gate_head: b0d40b3ac0ffc9be6e73ec094ccec82509c4bdfb
merge_tree: 44d7f99ff24c206a84720788731de10f6ce48815

## Review and acceptance evidence

reviewer_tests_verified: 15cd1b1a8f1e5e8813d58dabd853ea147fbcc952 -> b0d40b3ac0ffc9be6e73ec094ccec82509c4bdfb files=cmd/gc/productmetrics_controls_pty_linux_test.go
Verification: /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/reviewer-tests-check.txt; exit 0.
Source walk and named results: /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/manual-criteria.json and /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/owned-pty-pass-evidence.json.
The review discriminated the original EACCES with base/fixed tagged binaries in a synthetic nodev-devpts namespace. The exact fleet private-runtime wrapper is absent. This gate independently exercised the merged tagged peer tests and existing control-flow test; it does not claim to have recreated the missing fleet wrapper.
AFTER LANDING: re-run the control-flow subtest under the real private-runtime wrapper if available before closing tracker ga-rfnyc9. That tracker remains OPEN; this deploy does not close it.
Preflight: the unpublished reviewer-test source has no GitHub commit object (API 422), the isolated deploy-branch PR query returned empty, and the source still contains the four-file fix relative to main. No target PR was found.
PROJECT_MANIFEST.md is absent; the explicit seven-criterion protocol, TESTING.md, Makefile and merged workflows supply the gate commands.

Source commits:
```text
b0d40b3ac0ffc9be6e73ec094ccec82509c4bdfb test: reviewer-added coverage (refs ga-x9m2li)
15cd1b1a8f1e5e8813d58dabd853ea147fbcc952 feat: green — Fix: productmetrics control PTY opens the slave via TIOCGPTPEER instead of reopening /dev/pts/N by path (fails EACCES in nested private-runtime sandboxes) (refs ga-x9m2li)
3c8ca7a53f0a182bc1dcb82f49c2755a4fe51088 test(feat): red — Fix: productmetrics control PTY opens the slave via TIOCGPTPEER instead of reopening /dev/pts/N by path (fails EACCES in nested private-runtime sandboxes) (refs ga-x9m2li)
```

## Build and fast lane

Evaluation order: C6 build -> fresh policy/format -> fresh generated drift -> known-red precheck -> full suite -> required CI accounting.
criterion-6 command: bazel build --config=remote-exec --noremote_local_fallback //...; exit 0. Log: /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/c6-output.txt
policy_lane: PASS; make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix'; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary.
drift_lane: PASS; make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback'; git diff --exit-code. Found from .github/workflows/bazel.yml's generated-file drift step.
Each fast lane used its own fresh-tree-run.sh view, gate-base.sh run and isolated-test-run.sh; logs: /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/fastlane/units.
known_red_precheck: known-red-precheck: proceed reason=fix-carrying (its build bead ga-x9m2li is stamped gc.fixes_tracker=ga-rfnyc9)

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.epzm3j4l head=44d7f99ff24c tree=ed547ffc317a dir=/var/tmp/gc-fresh-tree.SrBFEu modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.gc-no-reap,bazel-bin,bazel-gc-merge-validate.epzm3j4l,bazel-out
GATE_BASE_RECORD base=7d17f8fcd8608370ce60c53e417b0e1dd7450dbc knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.SrBFEu
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.epzm3j4l head=44d7f99ff24c tree=ed547ffc317a dir=/var/tmp/gc-fresh-tree.CzqMzW modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.gc-no-reap,bazel-bin,bazel-gc-merge-validate.epzm3j4l,bazel-out
GATE_BASE_RECORD base=7d17f8fcd8608370ce60c53e417b0e1dd7450dbc knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.CzqMzW
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.47 run_max_load=16.31 run_mean_load=16.14 run_readings=2 wait_first_load=14.47 wait_max_load=14.47 wait_mean_load=14.47 wait_readings=1 read_errors=0
```

## Full-suite evidence

test_cmd_scope: "full-suite"
test_counts: {"PASS":162756,"FAIL":0,"SKIP":612}
test_exec_mode: "remote-exec"
test_exec_bep: {"unit":{"results":429,"remote_executed":429,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"class":"remote","floor_gib":25.0,"free_gib":55.66105270385742,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 14891.192
delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"7d17f8fcd8608370ce60c53e417b0e1dd7450dbc","head":"b0d40b3ac0ffc9be6e73ec094ccec82509c4bdfb","merge":"44d7f99ff24c206a84720788731de10f6ce48815","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"de06b57259da6772d2d6039b3f204df91ea3e867271c161cd30ed6b6c22bedc3"}
split_strict: {"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1345.08}
owned_topup: []
skip_inventory: {"counts_by_reason_class":{"other":514,"environment-absence":84},"top_level_counts_by_reason_class":{"other":256,"environment-absence":37},"test_events":598}
heavy_mode: none (classifier exit 0; /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/heavy-classify.txt)
test_cmd: gate-criterion3.sh full five-phase chain, with fresh results and no local fallback in each farm phase. Actual commands:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0wimrek7.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0wimrek7.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0wimrek7.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0wimrek7.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0wimrek7.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

floor_topup: complete=true; 14/14 steps exit 0; log_dir=/var/tmp/gc-heavy-gate/runs/ga-0wimrek7.c3/evidence/remote/floor-logs; remote_slot={"released":true,"outcome":"released"}
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 0
run_start_load: 14.63
run_max_load: 18.08
run_mean_load: 16.56
run_readings: 7
latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS; clear-probe evidence: /var/tmp/gc-heavy-gate/runs/ga-0wimrek7.c3/evidence/remote/latency-leg.json
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0wimrek7.c3/evidence/remote/logs
canonical_execution: /var/tmp/gc-heavy-gate/runs/ga-0wimrek7.c3/evidence/execution.json
compact_execution: /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/criterion3-summary.json
ci_lane_run: n/a (no CI job, matrix, timeout or required-check configuration changed)
platform_lane_log: n/a (no Windows-tagged owned test)
failure_attribution: none (zero failed tests/checks)
waiver_ref: none (gascity has no waiver path)

```text
diff_tests_executed:
  TestProductMetricsControlPTYPeer PASS (unit-bc6ba7ef38cca0dcca73.log)
  TestProductMetricsTesthookProfileIsFocusedAndRequired PASS (unit-271bc77ad6715453dfe1.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
```

skip_justification: 670 raw SKIP events at 313 unchanged sites. Zero unparsed sites, zero owned SKIPs and zero raw-context reason corrections.
SHARED-HUNKS in cmd/gc/productmetrics_controls_pty_linux_test.go cover imports and the peer/open/round-trip/probe helpers. Test-binary import closures for all 41 skipped packages were measured under default, integration, acceptance_a, acceptance_bd_contract, gascity_native_beads and productmetrics_testhook; only cmd/gc reaches the changed shared test input.
Same-reason pinned-base comparisons: {"unit-gc_test-57737f":189,"integration-packages-gc_test-57737f":68,"native-cmd-gc":36,"unit-gc_sim_exec_test-fa4310":4}; full event reasons, site commands, closure proofs and comparison results: /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/not-owned-skip-evidence.json
Baseline raw logs came from independent measurements by this deployer earlier in this same session at the exact same base SHA, with matching phase, target and selected tests, and the identical native command/environment recipe. Only the baseline is reused; every current-head result and comparison is new. Raw-log hashes/provenance: /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/base-comparison-reuse.json and /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/native-skip-comparison.json.
Other skip guards are unchanged and unreachable from the changed shared input under every checked tag set. Raw logs and the canonical execution were kept unchanged.
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a06, head rbe-a14)

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.epzm3j4l 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc b0d40b3ac0ffc9be6e73ec094ccec82509c4bdfb fork; exit 0; workflow_blob=fbfaf408ae3231abc3cf786065b880f3e49fed47
6 LEAF jobs need a status; the rest are rolled up through their needs.
suite_mode: full  (shared filter matched)
ci_required_accounting:
runner-policy | LOCAL-PASS | exit 0; /home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 600 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-0wimrek7 -- env EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; log /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ci-required/runner-policy-output.txt
changes | LOCAL-PASS | ci_required_triggers.py exit 0; /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ci-required/closure.txt
credential-provider-windows | DEFERRED-TO-PR-CI | reason=non-linux-runner; runner=blacksmith-4vcpu-windows-2025; windows_reach none; /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ci-required/credential-windows-reach.json; credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | LOCAL-PASS | exit 0; /home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 600 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-0wimrek7 -- bash /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ci-required/pack-gate.sh; log /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ci-required/pack-gate-output.txt; exact workflow steps /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ci-required/pack-gate-plan.json
windows-lane | LOCAL-PASS | exit 0; /home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 600 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-0wimrek7 -- bash /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ci-required/windows-lane.sh; log /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ci-required/windows-lane-output.txt; exact workflow steps /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ci-required/windows-lane-plan.json
windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; runner=blacksmith-4vcpu-windows-2025; windows_reach none; /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ci-required/windows-native-reach.json; windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR
Local jobs ran one at a time in fresh views through load-gate-run.sh, isolated-test-run.sh and gate-detached-run.sh. Job plans retain the exact workflow run commands, step env and working directories.
windows_reach: {"credential-provider-windows":"none","windows-lane-test":"none"}
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Merge requires CI / required green and both deferred native Windows jobs successful on the exact PR head.

## Publication and audit

Ancestry/citation check: exit 0; /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ancestry-scope.stdout and /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye/ancestry-scope.stderr.
The isolated branch starts at the exact reviewed source. Its sole additional commit records this gate; the builder provenance branch is never a push target.
Wrapper disclosure: gascity runs PASS-THROUGH, NOT ISOLATED. Fresh views prevent tree contamination; farm actions are verified by BEP and worker-environment hashes, and native floor commands use the pinned-bd/private-TMPDIR recipe. Ambient execution is not claimed to be a clean clone.
All raw logs, proofs and CI accounting remain under /var/tmp/gc-deploy-ga-0wimrek7.o4es8zye and /var/tmp/gc-heavy-gate/runs/ga-0wimrek7.c3.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0wimrek7.c3/evidence
