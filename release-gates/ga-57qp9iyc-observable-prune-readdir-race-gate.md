# Observable-log prune readdir race release gate

**Verdict:** **PASS**

Deploy bead: ga-57qp9iyc; build/fix bead: ga-4j77c7ns; review bead: ga-1ndpqccm.
Reviewed source: 0c69999bb9d53cb2bb83f83ea66f8aaa4f563233
Gate base: d58440a06326afa490d78a67abbb74fb954ff96b
Merge commit tested: cea2a996b6d15ba29a526fca23b987cf34c84b77
Evaluated: 2026-12-02T12:27:27.002852+00:00
Deploy mode: remote; base: main; push remote: fork.
PR: https://github.com/gastownhall/gascity/pull/9716

| # | Criterion | Evidence |
|---|---|---|
| 1 | Review PASS | PASS. ga-1ndpqccm records reviewer PASS on the exact reviewed source. No carryover, waiver, or added reviewer commit. |
| 2 | Acceptance criteria met | PASS. The prune uses -ignore_readdir_race and its retention guard pins the option. Independently reran the deterministic strace race: old wrapper warns, reviewed wrapper stays silent. Normal pruning removes and counts one log; a missing root and permission errors still fail. Evidence: /var/tmp/gc-gate-ga-57qp9iyc.e5AdVnOS/race-repro.log. |
| 3 | Tests pass | PASS. Full fresh remote unit, acceptance, integration-package, full integration and latency phases, plus all 16 local floor steps. 160755 PASS, 0 FAIL, 618 SKIP result lines. Changed test passes by name; all six required CI leaves accounted below. |
| 4 | No high-severity finding open | PASS. Reviewer style, security and spec findings contain no blocker. Placement-specific guard note is informational. |
| 5 | Branch clean | PASS. Reviewed source checkout was clean; this gate record is the sole publication change. Final cleanliness is verified before push. |
| 6 | Merge state and build/vet | PASS. Merged result built with bazel build --config=remote-exec --noremote_local_fallback //..., including nogo/vet; detached C6 rc=0. |
| 7 | Single feature theme | PASS. Two source files under scripts/ address one prune race. Ancestry scope guard passed with deploy and build IDs; no stack or unrelated commit. |

merge_state: clean (origin/main@d58440a06326afa490d78a67abbb74fb954ff96b)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
heavy_mode: none
known_red_precheck: proceed reason=fix-carrying (ga-4j77c7ns fixes ga-37v8laxt)
fast_lane: PASS before suite
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" -> PASS; /var/tmp/gc-gate-ga-57qp9iyc.e5AdVnOS/fast-policy.log
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test -> PASS; /var/tmp/gc-gate-ga-57qp9iyc.e5AdVnOS/fast-format.log
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code -> PASS; /var/tmp/gc-gate-ga-57qp9iyc.e5AdVnOS/fast-drift.log
hooks: make check-hooks PASS; normal pre-push hook PASS, 310 targets (7 executed, 303 cached).

## Criterion 3 evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=160755 FAIL=0 SKIP=618
diff_tests_executed: TestGoTestObservableRetentionSourceGuard PASS (unit-81d8a9af827e251f6b12.log)
additional_behavior_test: TestGoTestObservableConcurrentRunsKeepDistinctLogs PASS (unit-ee115c844954da53d34d.log)
waiver_ref: none
failure_attribution: none (no failed test)
ci_lane_run: n/a (no CI-config diff); mayor ordered exact-source draft for 3e in gcg-21823489.
platform_lane_log: n/a (no Windows-tagged owned test)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-57qp9iyc.c3/evidence/remote/logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-57qp9iyc.c3/evidence/execution.json
execution_sha256: 2ba7e57e05bc36437d78295db43c04cf78354a9ad791b46dbf2eb908248a6f23
skip_inventory: /var/tmp/gc-heavy-gate/runs/ga-57qp9iyc.c3/evidence/remote/skip-inventory.json
floor_topup: complete; 16/16 steps exit 0. Commands and retained logs: /var/tmp/gc-heavy-gate/runs/ga-57qp9iyc.c3/evidence/remote/floor-topup.json.
skip_justification: skips are outside the changed test. Farm skips are inventoried as environment absences or intentional/helper/platform/opt-in exclusions; all environment-absence selections were re-run locally by package. Remaining native skips are retained in the floor logs. Other packages' test bodies and skip conditions are unchanged; the changed shell find option and source-guard assertion do not change those skip conditions. No owned test skipped.
owned_topup: none required; owned test found in full-suite logs
latency_leg: measured under clear probe; both budget tests PASS, no main-leg latency verdict.
load_threshold: 15
load_waited_seconds: 90
load_wait_timed_out: 0
run_start_load: 14.82
run_max_load: 20.76
run_mean_load: 16.31
run_readings: 8

Exact phase flags from the runner; it invokes make -k check for unit, then acceptance, integration-packages, integration-full excluding the dedicated latency names, and the latency-only lane. Delta shadow chose a full gate (not-gate-pr).
~~~
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-57qp9iyc.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-57qp9iyc.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-57qp9iyc.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-57qp9iyc.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-57qp9iyc.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
~~~

Compact execution record (inventories stay at the retained paths above):
~~~json
{
  "criterion3_valid": true,
  "exit_code": 0,
  "test_cmd_scope": "full-suite",
  "test_exec_mode": "remote-exec",
  "test_counts": {
    "PASS": 160755,
    "FAIL": 0,
    "SKIP": 618
  },
  "gate_base": "d58440a06326afa490d78a67abbb74fb954ff96b",
  "gate_head": "0c69999bb9d53cb2bb83f83ea66f8aaa4f563233",
  "test_exec_bep": {
    "unit": {
      "results": 428,
      "remote_executed": 428,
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
      "results": 16,
      "remote_executed": 16,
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
  "farm_test_seconds": 12783.03,
  "admission": {
    "class": "remote",
    "floor_gib": 25.0,
    "free_gib": 71.7721939086914,
    "waited_seconds": 0.001,
    "cap": 2
  },
  "rbe_state": {
    "rc_marker_present": true,
    "kill_switch_absent": true,
    "cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT",
    "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72",
    "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"
  },
  "fallback_reason": null,
  "diff_tests_executed": "diff_tests_executed:\n  TestGoTestObservableRetentionSourceGuard PASS (unit-81d8a9af827e251f6b12.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n",
  "owned_topup": [],
  "floor_topup": {
    "complete": true,
    "load": {
      "threshold": 15,
      "waited_seconds": 90,
      "wait_timed_out": 0,
      "run_start_load": 14.82,
      "run_max_load": 20.76,
      "run_mean_load": 16.31,
      "run_readings": 8,
      "wait_first_load": 16.83,
      "wait_max_load": 16.83,
      "wait_mean_load": 15.72,
      "wait_readings": 4,
      "read_errors": 0
    },
    "remote_slot": {
      "released": true,
      "outcome": "released"
    },
    "steps": [
      {
        "name": "cmd/gc",
        "exit_code": 0
      },
      {
        "name": "examples/gastown",
        "exit_code": 0
      },
      {
        "name": "internal/beads",
        "exit_code": 0
      },
      {
        "name": "internal/beads/beadstest",
        "exit_code": 0
      },
      {
        "name": "internal/beads/contract",
        "exit_code": 0
      },
      {
        "name": "internal/beads/exec",
        "exit_code": 0
      },
      {
        "name": "internal/doctor",
        "exit_code": 0
      },
      {
        "name": "internal/mail/exec",
        "exit_code": 0
      },
      {
        "name": "internal/runtime/herdr",
        "exit_code": 0
      },
      {
        "name": "internal/runtime/runtimetest",
        "exit_code": 0
      },
      {
        "name": "internal/runtime/tmux",
        "exit_code": 0
      },
      {
        "name": "test/acceptance/helpers",
        "exit_code": 0
      },
      {
        "name": "test/integration",
        "exit_code": 0
      },
      {
        "name": "fsys-darwin-compile",
        "exit_code": 0
      },
      {
        "name": "push-gate-lock-selftest",
        "exit_code": 0
      },
      {
        "name": "local-concurrency-selftest",
        "exit_code": 0
      }
    ]
  },
  "skip_inventory": {
    "counts_by_reason_class": {
      "other": 514,
      "environment-absence": 90
    },
    "top_level_counts_by_reason_class": {
      "other": 256,
      "environment-absence": 43
    }
  },
  "latency_leg": {
    "complete": true,
    "verdict": "measured",
    "rc": 0,
    "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS"
  },
  "execution_sha256": "2ba7e57e05bc36437d78295db43c04cf78354a9ad791b46dbf2eb908248a6f23"
}
~~~

## Criterion 3e CI accounting

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-gate-ga-57qp9iyc.e5AdVnOS/merge d58440a06326afa490d78a67abbb74fb954ff96b 0c69999bb9d53cb2bb83f83ea66f8aaa4f563233 fork
workflow_blob: 93d2efa56ec26656a33f163292c75c22c68ce771
closure: 6 LEAF jobs need a status; aggregators roll up their needs.
ci_run: https://github.com/gastownhall/gascity/actions/runs/46880159401 — completed success at the exact reviewed source. Check and CI / required both success.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | CI-PASS | [Exact-source job](https://github.com/gastownhall/gascity/actions/runs/46880159401/job/143456746787), success. |
| changes | CI-PASS | [Exact-source job](https://github.com/gastownhall/gascity/actions/runs/46880159401/job/143456946414), success. |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'; CI confirms skipped. |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'; CI confirms skipped. |
| windows-lane | CI-PASS | [Exact-source job](https://github.com/gastownhall/gascity/actions/runs/46880159401/job/143456946281), success. |
| windows-lane-test | CI-PASS | [Exact-source job](https://github.com/gastownhall/gascity/actions/runs/46880159401/job/143456946252), success. |

windows_reach: windows-lane-test none; computed from its actual package list and Windows test-binary import closure (10 module directories); /var/tmp/gc-gate-ga-57qp9iyc.e5AdVnOS/windows-native-reach.txt. Credential-provider-windows is NOT-TRIGGERED.
deferred_to_pr_ci: none
not_covered: none
merge_condition: CI / required must be green on the current PR head. Gate PASS authorizes publication; mpr holds merge authority.

## Fresh-view evidence

~~~
FRESH_TREE_RECORD from=/var/tmp/gc-gate-ga-57qp9iyc.e5AdVnOS/merge head=cea2a996b6d1 tree=eda06070f59b dir=/var/tmp/gc-fresh-tree.Hfj550 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-merge,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=d58440a06326afa490d78a67abbb74fb954ff96b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Hfj550
FRESH_TREE_RECORD from=/var/tmp/gc-gate-ga-57qp9iyc.e5AdVnOS/merge head=cea2a996b6d1 tree=eda06070f59b dir=/var/tmp/gc-fresh-tree.ubUQbo modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-merge,bazel-out
FRESH_TREE_RECORD from=/var/tmp/gc-gate-ga-57qp9iyc.e5AdVnOS/merge head=cea2a996b6d1 tree=eda06070f59b dir=/var/tmp/gc-fresh-tree.OuAYfw modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-merge,bazel-out
~~~

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-57qp9iyc.c3/evidence
