# Read-only JSONL retention planner

**Verdict:** **PASS**

Date: 2026-12-12T14:25:58.517945+00:00
Bead: ga-bhva9kzt; build: ga-5msudh98; review: ga-doeuvcze.
Reviewed source: 968737a5fc527569f7472680f87e069d7195da79
Source branch: builder/ga-5msudh98 (provenance).
Deploy branch: deploy/ga-bhva9kzt-gate.
deploy_mode: remote; push_remote: fork; target: main.
gate_base: 16499ebb1b265d7b15c14fc87af8e6320a718c7b
merge_head: dd6582a15daf00b850ad86e0481400452d6459f5
merge_state: clean (origin/main@16499ebb1b265d7b15c14fc87af8e6320a718c7b)
gate_base_kind: current-tip
merge_validation: canonical merge result built, vetted and tested.
Evidence root: /home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Closed review ga-doeuvcze records pass at the exact reviewed source; source resolved as a commit. |
| 2 | Acceptance | PASS | All 14 owned tests PASS by name; independent synthetic-archive demo and complexity comparison below. |
| 3 | Tests and required CI jobs | PASS | Full five-phase run: 166934 PASS, 0 FAIL, 627 SKIP. 591 fresh remote results, 14 successful native-floor steps, six CI leaf jobs accounted below. |
| 4 | Open HIGH findings | PASS | Zero unresolved HIGH findings. Malformed spike-alert-shape hardening and diagnostic spacing are non-blocking review notes. |
| 5 | Clean branch | PASS | Isolated checkout clean at reviewed source. This record is the sole deployment change; clean status is required after its commit and before push. Seven unrelated untracked records are preserved outside this branch. |
| 6 | Merge state/build/vet | PASS | Clean canonical merge against the pinned base; full Bazel build with nogo, 1531 targets, exit 0. |
| 7 | One feature theme | PASS | Planner, asset registration, tests and resource census only. Ancestry/citation/denylist guard passed for ga-bhva9kzt and ga-5msudh98; no stack or cascade. |

## Acceptance

The executable core pack asset implements flag/environment precedence, days=0 by default, decimal/bounded knobs, seal validation, ordered eligibility checks, primary/backup state precedence, root-to-tip first-parent committer-time anchoring, hysteresis and typed plan JSON. Tests cover due/not-due boundaries, backdated/future history, shallow history, unsupported headers, pending spikes, ambient Git selectors and read-only behavior.

Independent 16-commit scratch demo: planned/due with 8 dropped and 8 retained, not-due/history-inside-window, and skipped/remote-configured. All 73 archive/worktree/state file hashes remained identical before/after each invocation. No live archive was read or changed. Raw plans: /home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/demo-result.txt.

Complexity zero-growth form (ii): base and merge both report the same 293 lines; no row worsened. Pinned-base complexity-diff printed no threshold changes. Complexity baseline unchanged. Raw files: complexity-base.txt, complexity-merge.txt, complexity-diff.txt.

## Fast lane

All lanes completed before suite setup and runtime launch, in separate fresh views of the same canonical merge and pinned base.

- Format: pinned make fmt-check and Bazel //:go_format_test PASS.
- Policy: make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; full nogo make lint PASS.
- Drift: make bazel-sync followed by git diff --exit-code PASS.

    GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
    FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Ca0348Mu head=dd6582a15daf tree=74fa0482e33d dir=/var/tmp/gc-fresh-tree.iAjYZu modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Ca0348Mu,bazel-out,bazel-testlogs
    GATE_BASE_RECORD base=16499ebb1b265d7b15c14fc87af8e6320a718c7b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.iAjYZu
    FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Ca0348Mu head=dd6582a15daf tree=74fa0482e33d dir=/var/tmp/gc-fresh-tree.cqXg4v modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Ca0348Mu,bazel-out,bazel-testlogs
    GATE_BASE_RECORD base=16499ebb1b265d7b15c14fc87af8e6320a718c7b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.cqXg4v
    FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Ca0348Mu head=dd6582a15daf tree=74fa0482e33d dir=/var/tmp/gc-fresh-tree.6qj7rW modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Ca0348Mu,bazel-out,bazel-testlogs
    GATE_BASE_RECORD base=16499ebb1b265d7b15c14fc87af8e6320a718c7b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.6qj7rW

Initial driver setup ran no check; one policy build without executor configuration was interrupted before a verdict. Its output is retained. Completed policy/drift evidence is fast3. No failed test was retried.

## Criterion 3

test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
delta_gate: shadow; full; reason=not-gate-pr
test_counts: PASS=166934 FAIL=0 SKIP=627 (top-level result lines summed across jobs)
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/c3/evidence/remote/logs
test_exec_bep: unit 451/451, acceptance 25/25, integration-packages 97/97, integration-full 17/17, integration-latency 1/1 fresh remote results. Cached flags, other strategies and retried counts all 0; every phase window passed.
farm_test_seconds: 13837.778
admission: remote, floor 25 GiB, cap 2; released before native floor.
floor_topup: complete, 14/14 commands exit 0.
owned_topup: none needed.
latency_leg: TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget PASS under a clear probe, first attempt.
failure_attribution: none (0 FAIL).
waiver_ref: none.
ci_lane_run: n/a (no CI configuration diff).
platform_lane_log: n/a (no Windows-only owned test).

Actual phase commands copied from execution.json:


    [
      "test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
      "test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
      "test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
      "test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
      "test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"
    ]

Full record: /home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/c3/evidence/execution.json.
Compact fields: /home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/execution-compact.json.
Retained-log reader: gate-test-evidence.py --logs <test_log_dir> --owned <evidence>/owned.tsv; all 14 owned tests verified by name. Reader output: kept-test-evidence.txt.

diff_tests_executed:

- TestJsonlArchiveRetainFixtureBoundaries: PASS
- TestJsonlArchiveRetainPlanAnchorAtCutoffBoundary: PASS
- TestJsonlArchiveRetainPlanAnchorIgnoresBackdatedCommitNearTip: PASS
- TestJsonlArchiveRetainPlanDryRunMutatesNothing: PASS
- TestJsonlArchiveRetainPlanDueAndNotDue: PASS
- TestJsonlArchiveRetainPlanIgnoresAmbientGitEnv: PASS
- TestJsonlArchiveRetainPlanKnobValidation: PASS
- TestJsonlArchiveRetainPlanLiveCityShapeStaysEligible: PASS
- TestJsonlArchiveRetainPlanReportsPushedBefore: PASS
- TestJsonlArchiveRetainPlanShallowArchiveStaysEligible: PASS
- TestJsonlArchiveRetainPlanSkipsEveryIneligibleShape: PASS
- TestJsonlArchiveRetainPlanStateProbePrecedence: PASS
- TestJsonlArchiveRetainPlanValidationPrecedence: PASS
- TestCoreMaintenanceExecAssets: PASS

## SKIP proof and load

Audit: 685 SKIP events including indented subtests; all 318 unique source sites UNCHANGED; no unresolved site or missing reason. Reasons are existing platform/provider limits, opt-in/fast-unit and placeholder gates, subprocess-helper entry points, and tool/environment absence. The only production input added is an uninvoked shell asset. No existing skip predicate, shared Go production helper, TestMain or init changed. The shared test hunks are the two new planner files in examples/gastown, used by the new tests.

All three skips in that package were measured at the pinned base separately under unit and integration settings. Each comparison reports 3/3 pre-existing, no new/reason-changed/diff-owned/no-reason rows: missing de_DE locale, missing zsh, and the embedded-pack alternate-screen feature gate. The native floor exercised these cases successfully. Runtime fencing skips resolve from their printed caller sites to unchanged fencedStart. Details: skip-audit.json, skip-all-sites.txt, skip-compare-unit.txt and skip-compare-integration.txt. Raw base logs retained; readable copies remove only test2json 0x16 transport markers.

Local floor load: {"read_errors": 0, "run_max_load": 22.32, "run_mean_load": 18.61, "run_readings": 8, "run_start_load": 14.31, "threshold": 15, "wait_first_load": 18.45, "wait_max_load": 18.45, "wait_mean_load": 16.26, "wait_readings": 6, "wait_timed_out": 0, "waited_seconds": 150}
Unit base proof: threshold=15 waited=810s timed_out=0 start=14.31.
Integration base proof: threshold=15 waited=0s timed_out=0 start=14.69.
Outer farm-chain and every native/job load report remain in retained run outputs. Rootless Podman/socket, ICU 74 and pinned test bd 1.4.0 verified before the suite. Runtime test invocations ran in the canonical merge, never a builder branch.

## CI-required accounting

ci_required_closure: ci_required_triggers.py on canonical merge, base 16499ebb1b265d7b15c14fc87af8e6320a718c7b, source 968737a5fc527569f7472680f87e069d7195da79, fork.
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
closure: 6 LEAF jobs; aggregators roll up needs and have no independent status.

| Job | Account | Command and evidence |
|---|---|---|

| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<evidence>/runner-policy.outputs python3 .github/workflows/scripts/runner_policy.py; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/ci-runner-result.txt |
| changes | LOCAL-PASS | ci_required_triggers.py on canonical merge/base/source/fork; suite_mode=filtered, packs=MATCH, shared/credential=no-match; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/ci-required-closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential_provider path filter false; /home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/ci-required-closure.txt |
| pack-gate | LOCAL-PASS | scripts/update-bundled-gastown-pack --check; GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live; exact workflow step retries/env; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/ci-pack-result.txt |
| windows-lane | LOCAL-PASS | all four Windows/analyzer/macOS build and test-compile steps verbatim, with tools/nogo cwd; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/ci-windows-result.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | native Windows on runner_windows=blacksmith-4vcpu-windows-2025; /home/jaword/projects/gc-management/.gc/artifacts/ga-bhva9kzt-gate.h8mMJOv9/windows-native-reach.json |

Windows compile job ran all workflow steps verbatim, including tools/nogo cwd. Pack job ran both original steps and retries/env; its make target ran both the cmd/gc catalog and acceptance import-every-pack canaries. Exact commands: ci-windows-lane-commands.json and ci-pack-gate-commands.json. These CI job Go invocations do not replace the Bazel suite.

windows_reach: windows-lane-test, Windows/CGO=0/default tags, 98 module directories including explicit herdr test and selector tool. Reachable changed inputs: internal/bootstrap/packs/core/BUILD.bazel and internal/bootstrap/packs/core/assets/scripts/jsonl-archive-retain.sh. Evidence: windows-native-reach.json and windows-native-closure.txt. Full-tree Windows compilation passed; native Windows execution belongs to PR CI.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

This PASS authorizes opening the PR. Merge requires CI / required and the deferred native Windows job to succeed on the published head. Refs #8931; this planner slice leaves the umbrella issue open.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-bhva9kzt.c3/evidence
