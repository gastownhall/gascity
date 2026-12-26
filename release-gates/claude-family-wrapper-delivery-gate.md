**Verdict:** **PASS**

# Claude-family wrapper prompt delivery

Bead: ga-bt60nene; active build/rework: ga-ddrr0428; review: ga-8ydzrenv.
Reviewed source: acfd6bfae39dd0b9c890cea4d0676f8b53f343ea
Gate base: origin/main@edaf4e5f93fd68b927b0e257c4776cee25b42e8f (current tip when this gate started).
merge_state: clean (origin/main@edaf4e5f93fd68b927b0e257c4776cee25b42e8f; files: none)
gate_base_kind: current-tip
gate_base_sha: edaf4e5f93fd68b927b0e257c4776cee25b42e8f
Canonical merge: 7155bcc76084fc8b7342c0b1ec99824fee532f32; tree: 50eabd3fd2e877f7a11af42c2b2b44aa030c2b4b
Evidence root: /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL
Written: 2026-12-06T22:31:02.650550+00:00

| # | Criterion | Evidence |
|---|---|---|
| 1 | PASS — Review | ga-8ydzrenv PASS binds to the resolved reviewed source. No carryover or reviewer-added commit. |
| 2 | PASS — Acceptance | Independent named suite covers empty-family legacy fresh/resume/prime behavior, explicit-family precedence, Claude Raw wrappers/chains, real API create/resume/alias family propagation, Codex/stale-marker behavior, safe nudge retention and Linux/Windows prompt-path round trips. Native Windows root, all eight path rows and Start apostrophe-metadata row pass. Scope is current PM revision5: 10 Go files, 12 total, 462 added/deleted lines within 560, no extra boundary. |
| 3 | PASS — Tests and CI accounting | Full canonical C3 rc0: 563 fresh main remote results plus required split-strict 30 fresh results; all first-attempt PASSED with no cache or local fallback. All 14 native floor steps rc0. Seven owned entries verified by name, all skip obligations discharged below. Six required CI leaves and CI / required successful on reviewed source, run 47701389835. |
| 4 | PASS — Findings | Review has no unresolved HIGH/security blocker. API k8s pre-trust/ownership behavior and batch/custom-root limitations are disclosed in PR body. |
| 5 | PASS — Clean | Role worktree and canonical merged source clean before isolated record-only publication commit. Active hook verified in fast lane; normal pre-PASS push ran all hooks and passed 314 targets. |
| 6 | PASS — Merge/build/vet | Clean merge materialized with scratch commit hooks off. Remote-only all-target Bazel build/nogo/vet rc0, 1526 targets; no rebase or conflict resolution. |
| 7 | PASS — Theme | One theme: preserve provider-family-safe Claude prompt delivery through wrappers and API callers, with portable file-argument quoting and its exact native CI contract. No independent feature or internal planning material bundled. |

test_cmd_scope: full-suite
test_cmd: gate-base.sh run -- gate-criterion3.sh (full make -k check / bazel test //...; acceptance; integration packages; full integration excluding the separately inventoried latency pair; latency farm probe; required split-strict workflow; mandatory native floor).
test_counts: {"PASS": 163584, "FAIL": 0, "SKIP": 624} (main-chain top-level result lines, repeated jobs counted repeatedly; split-strict is an additional 30 passed shards, excluded from these counts).
waiver_ref: none; Gas City has no waiver path.
failure_attribution: none; no candidate test failed or was retried.
test_log_dir: /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/runs/ga-bt60nene.c3/evidence/remote/logs
Native logs: /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/runs/ga-bt60nene.c3/evidence/remote/floor-logs
Split-strict logs: /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/runs/ga-bt60nene.c3/evidence/remote/split-strict/logs
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 26.43
run_max_load: 78.28
run_mean_load: 50.41
run_readings: 63
Main admission: remote class, cap 2, 25 GiB floor, 61.541 GiB free; local wait not required for the forced-remote main chain. The observed load is recorded, not represented as below threshold.
Native floor load record: {"threshold": 15, "waited_seconds": 600, "wait_timed_out": 1, "run_start_load": 21.55, "run_max_load": 20.94, "run_mean_load": 19.93, "run_readings": 7, "wait_first_load": 69.97, "wait_max_load": 69.97, "wait_mean_load": 37.68, "wait_readings": 21, "read_errors": 0}
Dashboard preview load record: threshold=15 waited_seconds=1801 wait_timed_out=0 run_start_load=14.51 run_max_load=14.29 run_mean_load=14.29 run_readings=1.
Isolation: PASS-THROUGH / NOT ISOLATED as the wrapper reported, no claim of a scrubbed ambient environment.
Heavy classification: mode=none, verified; no heavy path or waiver.
Policy/format lane: make lint, go_format_test, shell guards, make check-hooks rc0, before runtime/full suite.
Drift lane: make bazel-sync and git diff --exit-code rc0; make check-schema rc0.
Complexity: zero-growth form (ii); pinned-base and merged-tree raw outputs byte-identical (raw checks rc2 against the existing baseline); complexity-diff names the pinned base and reports no threshold changes. No baseline edit or waiver.
Dashboard/API gate: full suite covers the 10 dashboard checks; independent production build and loopback preview returned HTTP 200 for index plus JS/CSS assets. Node 22.23.1/npm 10.9.8; server stopped by its captured process group. dashboard-preview-proof.json binds the tested tree.
Preflight: no prior source PR; ancestry scope passed for confirmed deploy/current-build/original-build IDs; no stack. The criterion-3c draft exception was used solely to obtain real CI for the changed lane, with the normal pre-PASS push hook intact. No clearance or ready-for-review before this PASS.

## Named acceptance evidence

diff_tests_executed:
  TestAPISessionStartCarriesTheResolvedProviderFamily PASS (integration-packages-63c7d97723fb0dfb0c24.log, unit-db3541b73ee5ae9379c2.log)
  TestClaudeSafeNudgePrunesOnlyExpiredNudgeFiles PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClaudeSessionFollowsTheResolvedFamily PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClaudeSessionsNeverReceiveMultilinePastes PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClaudeSystemPromptFileSuffixSurvivesTheLaunchShell PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClaudeSystemPromptFileSuffixSurvivesTheLaunchShell VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/runtime/herdr)
  TestWindowsNativePromptStepContract PASS (unit-db0feb4ad70da6248282.log)
  platform_logs: windows dir=/var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/runs/ga-bt60nene.c3/platform-logs-acfd6bfae39dd0b9c890cea4d0676f8b53f343ea logs=1 logs_with_results=1
  platform_log: windows Windows_lane___native_tests__windows-native.log sha256=142c88e0e676c9495e39362db59917a851192753574924fc761745ae39248dc9
GATE_TEST_EVIDENCE_RESULT ok: 7 diff-owned tests verified by name

platform_lane_log: run=47701389835 attempt=1 job=Windows_lane___native_tests#146246123754 conclusion=success head_sha=acfd6bfae39dd0b9c890cea4d0676f8b53f343ea artifact=windows-lane-test-acfd6bfae39dd0b9c890cea4d0676f8b53f343ea-1#16009337417 file=Windows_lane___native_tests__windows-native.log sha256=142c88e0e676c9495e39362db59917a851192753574924fc761745ae39248dc9
Native header: head=acfd6bfae39dd0b9c890cea4d0676f8b53f343ea merge=fd27cb163bfc93643ad1b8e5edd35771855b7157 go=go version go1.27.4 windows/amd64 GOFLAGS= cgo=0.
The root and its eight path subtests (space, ASCII apostrophe, four Unicode apostrophes, shell punctuation, full Windows path) and Start_wrapper_with_apostrophe_metadata each print literal PASS, no owned SKIP/FAIL.

PM final-head requirement remains an additional publication condition: after this record-only commit is pushed, keep draft and withhold clearance until a new native Windows artifact names that exact final head and repeats all these literal PASS rows. Record its run/job/artifact/hash in PR body and bead notes, without another commit.
Fixes #9799 and backticked reporter credit/reproduction retained in PR. Reporter-PR callback must be repeated before final push; an external contributor PR or engagement stops publication and goes to mayor.

## Retention and skip integrity

1186 retained raw test.log/test.xml digests independently verified, zero mismatches. Main and split-strict BEP prove fresh first attempts; no fallback, cache-only evidence or narrowed C3 command.
All 880 raw SKIP events (including subtests and split-strict/native repetitions) have reasons and source-site evidence. No owned entry skipped. All 329 candidate sites are unchanged, outside changed test functions/hunks; 30 ambiguous helper references retain every candidate checked, none silently selected.
Shared hunks are explicitly accounted: herdr/claude_text_test.go import; herdr/rawlaunch_other_test.go import/helper; herdr/rawlaunch_windows_test.go import/helper; scripts/ci_windows_native_evidence_test.go comment. No separate HELPER-HUNKS entry. Go test-binary import closures across all six Linux tag sets with cgo 0 and 1 (12 successful inventories, 231 binaries each) conservatively reach cmd/gc, internal/runtime, internal/runtime/herdr, scripts. scripts has no SKIP. For these reached packages, site stability alone was not used: seven exact-context RBE base runs plus two exact native-floor base runs measured all 524 head skips against immutable base edaf4e5f93fd68b927b0e257c4776cee25b42e8f.

| Context/target | Measured pre-existing SKIPs |
|---|---:|
| unit cmd/gc:gc_test | 195 |
| unit cmd/gc:gc_sim_exec_test | 4 |
| unit internal/runtime:runtime_test | 2 |
| unit internal/runtime/herdr:herdr_test | 6 |
| integration-packages cmd/gc:gc_test | 74 |
| integration-packages herdr:herdr_test | 6 |
| split-strict cmd/gc:gc_split_strict_test | 195 |
| native floor cmd/gc | 36 |
| native floor herdr | 6 |

Every comparison rc0: new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0. One official normalizer note: TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd differs only in remote worker account (base rbe-a02, head rbe-a10); raw logs unchanged. No generated-path normalization used.
The remaining 356 raw skip events are outside the shared-hunk import reach in every enumerated context and have unchanged sites/reasons. Environment-absence parents received the mandatory native top-ups; all 14 steps completed rc0. No pending/unjudged failure or skip obligation.
The first base witness command passed once; its collector invocation was corrected and original BEP retained without re-running the test. All other base commands ran once. Tooling diagnostics remain in the evidence root.

## Required CI leaf accounting

ci_required_closure: ci_required_triggers.py on canonical merged tree, pinned base and reviewed source, fork mode; six LEAF jobs. Shared path filter matches ci.yml and internal/config/launch_command.go, so full suite triggers all six. Aggregators also succeeded.
ci_lane_run: https://github.com/gastownhall/gascity/actions/runs/47701389835 (pull_request, attempt 1, exact reviewed head).
ci_required_accounting:

| Job key | Status | Successful job ID |
|---|---|---:|
| runner-policy | CI-PASS | 146246021122 |
| changes | CI-PASS | 146246123816 |
| credential-provider-windows | CI-PASS | 146246238759 |
| pack-gate | CI-PASS | 146246238767 |
| windows-lane | CI-PASS | 146246123801 |
| windows-lane-test | CI-PASS | 146246123754 |

Check job 146247245497 and CI / required job 146247316915: success.
windows_reach: native changed test executed and independently verified by name, cgo=0.
deferred_to_pr_ci: none.
not_covered: none.
This PASS authorizes record-only publication; the separate exact-final-head native Windows condition above still precedes clearance and merge-request. MPR owns the merge.

## Compact execution evidence

```json
{
  "test_exec_mode": "remote-exec",
  "fallback_reason": null,
  "test_cmd_scope": "full-suite",
  "test_exec_bep": {
    "unit": {
      "results": 433,
      "remote_executed": 433,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    },
    "acceptance": {
      "results": 25,
      "remote_executed": 25,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    },
    "integration-packages": {
      "results": 87,
      "remote_executed": 87,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    },
    "integration-full": {
      "results": 17,
      "remote_executed": 17,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    },
    "integration-latency": {
      "results": 1,
      "remote_executed": 1,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    }
  },
  "rbe_state": {
    "rc_marker_present": true,
    "kill_switch_absent": true,
    "cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT",
    "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72",
    "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"
  },
  "admission": {
    "class": "remote",
    "floor_gib": 25.0,
    "free_gib": 61.540653228759766,
    "waited_seconds": 0.001,
    "cap": 2
  },
  "farm_test_seconds": 14257.214,
  "split_strict": {
    "decision": "required",
    "reason": "the change touches internal/api/session_runtime.go",
    "owed": true,
    "ok": true,
    "result": "pass",
    "result_reason": "the workflow's Split-strict verdicts step exited 0",
    "shards": 30,
    "targets": [
      "//cmd/gc:gc_split_strict_test",
      "//internal/api:api_split_strict_test"
    ],
    "evidence_errors": [],
    "farm_test_seconds": 1447.065
  },
  "delta_gate": {
    "mode": "shadow",
    "decision": "full",
    "reason": "not-gate-pr",
    "detail": "no PR record (pr.json)",
    "applied": false,
    "base": "edaf4e5f93fd68b927b0e257c4776cee25b42e8f",
    "head": "acfd6bfae39dd0b9c890cea4d0676f8b53f343ea",
    "merge": "7155bcc76084fc8b7342c0b1ec99824fee532f32",
    "prior": null,
    "delta": {},
    "changed_labels": [],
    "changed_label_count": 0,
    "tests": {},
    "phases": {},
    "plan_sha256": "0037121983eaa6fb58d7a31ec3abba5e95de74f5604eae13439c26b461497d81"
  },
  "latency_leg": {
    "complete": true,
    "phase": "integration-latency",
    "tests": [
      "TestGcBdLatencyBudget",
      "TestGcSeatHookLatencyBudget"
    ],
    "attempts_allowed": 2,
    "attempts": [
      {
        "attempt": 1,
        "rc": 0,
        "probe_verdict": "clear",
        "phase": [
          "GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$",
          "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"
        ],
        "results": {
          "TestGcBdLatencyBudget": {
            "PASS": 1
          },
          "TestGcSeatHookLatencyBudget": {
            "PASS": 1
          }
        },
        "farm_test_seconds": 45.099,
        "evidence_errors": [],
        "probe": [
          "GATE_FARM_PROBE verdict=clear waited=0s load1=43.36 load5=44.57 load15=26.08 cpus=32 threshold=50 max_wait=600s",
          "GATE_FARM_PROBE window readings=6 max_load1=43.36 over_threshold=0 threshold=50"
        ],
        "test": [
          "stores: city proxied-server, rig proxied-server; cpus 32; loadavg 28.51 40.82 25.42 11/998 56265"
        ],
        "window": {
          "readings": 6,
          "max_load1": "43.36",
          "over_threshold": 0,
          "threshold": 50
        }
      }
    ],
    "retired_farm_test_seconds": 0.0,
    "main_leg": [
      "GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"
    ],
    "main_leg_verdicts": {
      "TestGcBdLatencyBudget": {},
      "TestGcSeatHookLatencyBudget": {}
    },
    "verdicts": {
      "TestGcBdLatencyBudget": {
        "PASS": 1
      },
      "TestGcSeatHookLatencyBudget": {
        "PASS": 1
      }
    },
    "verdict": "measured",
    "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS",
    "rc": 0
  }
}
```
Full context.json: 15 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/context.json; SHA256 eb2e50914636f070e231d7b180b668ab1cebf1e3edfa04e841e0d56fdcf96049.
Full runs/ga-bt60nene.c3/evidence/execution.json: 6154 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/runs/ga-bt60nene.c3/evidence/execution.json; SHA256 881367f48721a84213c65189d6dda62064427f9cd5deb07102728053a1b576ce.
Full all-skip-inventory.json: 7042 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/all-skip-inventory.json; SHA256 8070a422eadda4e0ab81784a28a186ef5613c75f12c1db18d8f1d8982a9b4b63.
Full skip-source-sites.txt: 329 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/skip-source-sites.txt; SHA256 b20d1d1914851407cd2ed19bd2ac1037d058a45625dc5bde1a9aca5edea1dab9.
Full evidence-audit.json: 387 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/evidence-audit.json; SHA256 6a07561d6502342e21b7a639d8c96f8b8738fcaf3c07e6aa4b2d143b62366e97.
Full owned-explain.txt: 82 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/owned-explain.txt; SHA256 cfc65b3afc4cb318e2b5b2f80960127bfc96b3e1805a5cf7b29a0f2b4b563a5b.
Full helper-import-closure.json: 452 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/helper-import-closure.json; SHA256 b1bf0f8d8e046d0066e6aced015eb4e38afbbc7465c454680509a6e598d98ad2.
Full base-skip-witness-results.json: 4478 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/base-skip-witness-results.json; SHA256 055edd1649de09bd7988e1252fbed1229eece4c38edece73bc1ad10a4d6455b1.
Full base-native-witness-results.json: 56 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/base-native-witness-results.json; SHA256 dde4d8b23ca35d5adefbdb7da2fd247c581f8205e8917431e57fcf512e0e8624.
Full skip-comparisons.json: 85 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/skip-comparisons.json; SHA256 5d0350140fa06b3f53173126fc26decbc3ef4fa6834cb35476505e7f7c0ecac5.
Full named-reader-final.txt: 15 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/named-reader-final.txt; SHA256 de086b28c45f0a9c94a738e567efdd9c8e3890de044327c025415d1389a873a1.
Full dashboard-preview-proof.json: 17 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/dashboard-preview-proof.json; SHA256 2e36a60570bd5b69eba5c4fe39c233b79dd0c9572c54bfe05c4c99370d7f9389.
Full ci-required/closure.txt: 17 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/ci-required/closure.txt; SHA256 6cfca5e1b62cb7b58a4c381a39504db7d27a6383c3632cb310d1551f41d1c19f.
Full ci-required/jobs-pages.json: 1 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/ci-required/jobs-pages.json; SHA256 24da1ccf18f302d6099b7213a92673069a860483fcc2edd1534d70acbed5e11b.
Full windows-native-preflight.json: 19 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/windows-native-preflight.json; SHA256 bb45b17e781b2c670c779d9bf36a0d58e15780117091c943ab3a1c64cc2e28d5.
Full c6-result.txt: 119 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/c6-result.txt; SHA256 908013044f66bbb404fc3303f40cd6e89ca847c602a8a1daa7896d497be9bbf4.
Full fast-result.txt: 10 lines; /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/fast-result.txt; SHA256 11f0de8ed29f7d4049addfabed044b31160c6bcf093727c066f5185a403e8cd1.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-gate-ga-bt60nene-20261206.2qISrHDL/runs/ga-bt60nene.c3/evidence
