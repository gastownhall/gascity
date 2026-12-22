# Release gate: session-start hook fingerprint drift

**Verdict:** **PASS**

| Criterion | Result | Evidence |
| --- | --- | --- |
| 1. Review PASS | PASS | Reviewer ga-63szdoup approved the original source; mayor-authorized no-content bridge independently verified by parents, identical tree, empty diff and matching stable patch ID. |
| 2. Acceptance | PASS | Installer ownership and hook-presence fingerprint rules, startup stability, managed-entry deduplication, silent rebaseline and timeline/golden guards pass by name. Existing real-drift guards remain green. |
| 3. Tests and required CI accounting | PASS | Fresh canonical full suite: 168016 PASS, 0 FAIL, 630 justified top-level SKIP. Every owned test passes by name; split-strict and native floor pass. Six required CI leaf jobs accounted below; native Windows execution deferred to PR CI. |
| 4. High review findings | PASS | Zero unresolved HIGH findings; non-blocking follow-ups disclosed below. |
| 5. Clean branch | PASS | Bound isolated PR branch is clean at the exact source before adding this record; the publication commit contains only this file. |
| 6. Merge and build | PASS | Clean pinned merged result passes full Bazel build and nogo. |
| 7. Single feature theme | PASS | Coupled hook fingerprint and managed-hook deduplication fix, 19 owning source/test files. Fresh ancestry scope check accepts only confirmed same-theme lineage. |

## Source and build

```text
bead: ga-2i2x4j1e
build_bead: ga-3uyz68f
review_bead: ga-63szdoup
reviewed_commit: 5c2b78479a533b687b745dfdf607cfa9831e22cf
deploy_commit: 170da052312f9e6d2f9e52b16bcda3b1a11968cf
review_carryover_verified: 5c2b78479a533b687b745dfdf607cfa9831e22cf -> 170da052312f9e6d2f9e52b16bcda3b1a11968cf no-content-merge patch-id a12054a83dca216944d83927836a19354291fb1d
deploy_mode: remote
base_ref: origin/main
gate_base: 148a54b9905da12cfa94c897d7ce4c9a8deb067b
gate_head: 170da052312f9e6d2f9e52b16bcda3b1a11968cf
validated_merge: dff297868248b25c7cef378beed3d426d37a11b9
validated_tree: ba53dc3a8a71dbb2ceed0f42bea7bef1185fc9ed
merge_state: clean (origin/main@148a54b9905da12cfa94c897d7ce4c9a8deb067b)
gate_base_kind: current-tip
merge_validation: merged result built, vetted and fully gated here; MPR merge queue validates its final merge tree
scope_accepted_beads: ga-2i2x4j1e, ga-3uyz68f, ga-d9y4nr, ga-j5vst2
heavy_mode: none
build_cmd: bazel build --config=remote-exec --noremote_local_fallback //...
build_result: exit0; /var/tmp/gc-gate-ga-2i2x4j1e-bridge.xgb06z1x/c6
policy_lane: make lint plus check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks; exit0
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; exit0
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback"; git diff --exit-code; exit0
```

Each fast lane ran in its own fresh merged-tree view behind the recorded wrappers. Completed build evidence was adopted when the pre-suite controller was restarted to correct evidence placement; no suite had launched and no failed test was retried. Exact lane receipts, load summaries and original controller logs remain in /var/tmp/gc-gate-ga-2i2x4j1e-bridge.xgb06z1x.

## Test evidence

```text
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"PASS": 168016, "FAIL": 0, "SKIP": 630}
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-2i2x4j1e.c3/evidence-2/remote/logs
split_strict_log_dir: /var/tmp/gc-heavy-gate/runs/ga-2i2x4j1e.c3/evidence-2/remote/split-strict/logs
native_floor_log_dir: /var/tmp/gc-heavy-gate/runs/ga-2i2x4j1e.c3/evidence-2/remote/floor-logs
farm_test_seconds: 15244.671
criterion3_valid: true
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
failure_attribution: none
waiver_ref: none
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2i2x4j1e.c3/evidence-2/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2i2x4j1e.c3/evidence-2/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2i2x4j1e.c3/evidence-2/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2i2x4j1e.c3/evidence-2/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2i2x4j1e.c3/evidence-2/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

Remote phase predicates and native/latency accounting:

```json
{
  "test_exec_bep": {
    "unit": {
      "results": 452,
      "remote_executed": 452,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    },
    "acceptance": {
      "results": 26,
      "remote_executed": 26,
      "cached_remotely": 0,
      "cached_locally": 0,
      "other_strategy": 0,
      "retried": 0,
      "window_ok": true
    },
    "integration-packages": {
      "results": 98,
      "remote_executed": 98,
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
    "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021",
    "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"
  },
  "fallback_reason": null,
  "admission": {
    "class": "remote",
    "floor_gib": 25.0,
    "free_gib": 49.426979064941406,
    "waited_seconds": 0.001,
    "cap": 2
  },
  "owned_topup": [],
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
        "farm_test_seconds": 95.12,
        "evidence_errors": [],
        "probe": [
          "GATE_FARM_PROBE waiting waited=0s load1=68.49 load5=75.59 load15=42.86 cpus=32 threshold=50 max_wait=600s",
          "GATE_FARM_PROBE verdict=clear waited=30s load1=43.68 load5=68.92 load15=41.68 cpus=32 threshold=50 max_wait=600s",
          "GATE_FARM_PROBE window readings=8 max_load1=43.68 over_threshold=0 threshold=50"
        ],
        "test": [
          "stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.01 63.89 40.74 17/1072 40387"
        ],
        "window": {
          "readings": 8,
          "max_load1": "43.68",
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
  },
  "split_strict": {
    "decision": "required",
    "reason": "the change touches cmd/gc/BUILD.bazel",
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
    "farm_test_seconds": 1405.601
  },
  "delta_gate": {
    "mode": "shadow",
    "decision": "full",
    "reason": "not-gate-pr",
    "detail": "no PR record (pr.json)",
    "applied": false,
    "base": "148a54b9905da12cfa94c897d7ce4c9a8deb067b",
    "head": "170da052312f9e6d2f9e52b16bcda3b1a11968cf",
    "merge": "dff297868248b25c7cef378beed3d426d37a11b9",
    "prior": null,
    "delta": {},
    "changed_labels": [],
    "changed_label_count": 0,
    "tests": {},
    "phases": {},
    "plan_sha256": "1a8119793b6327de10d57aa6dc16b20670b537dbcc0d76e3c3c09cc8a3602f29"
  },
  "skip_inventory": {
    "counts_by_reason_class": {
      "other": 511,
      "environment-absence": 103
    },
    "top_level_counts_by_reason_class": {
      "other": 252,
      "environment-absence": 56
    }
  },
  "skip_inventory_record": "/var/tmp/gc-heavy-gate/runs/ga-2i2x4j1e.c3/evidence-2/execution.json",
  "floor_topup": {
    "complete": true,
    "step_count": 14,
    "remote_slot": {
      "released": true,
      "outcome": "released"
    },
    "record": "/var/tmp/gc-heavy-gate/runs/ga-2i2x4j1e.c3/evidence-2/execution.json"
  }
}
```

Native-floor load (main suite ran remotely):

```text
load_threshold: 15
load_waited_seconds: 540
load_wait_timed_out: 0
run_start_load: 14.79
run_max_load: 17.99
run_mean_load: 16.59
run_readings: 7
```

```text
diff_tests_executed:
  TestBazelGCTestSrcsIncludeEveryUntaggedTestFile PASS (integration-packages-75af79934639abaae69c.log, unit-27b23e708b477fce4dad.log)
  TestControllerPathFingerprintsUnchanged PASS (integration-packages-75f7330b9b673df65e4f.log, unit-637c74c578a2b17fc654.log)
  TestHookInstallToggleStillMovesTheFingerprint PASS (integration-packages-bc482d2ae768251ad47f.log, unit-f93a0ca96ccc61d0cae9.log)
  TestInstallerOwnedHookFileContentIsNotInTheFingerprint PASS (integration-packages-cb110414c557c0928e82.log, unit-fd5e3580c03ca31d577c.log)
  TestInstallerOwnedHookPathsResolvesProviderFamily PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-088cc38d26d094729229.log)
  TestReconcilerFutureVersionRebaselinesAllSix PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-3d6d3036a2f5902472b5.log)
  TestReconcilerSilentRebaselineOnFingerprintVersionBump PASS (integration-packages-509ef0a6cd81866833cc.log, unit-cd6930bb0d0da8646500.log)
  TestRuntimeSettingsContentChangeDoesNotCascadeStaleSession PASS (integration-packages-12697e2ea0d32c278115.log, unit-3d6d3036a2f5902472b5.log)
  TestSessionStartStagingKeepsProbedHookFingerprint PASS (integration-packages-568812e4d525bdd1f974.log, unit-7b779dc61ead4a4b202b.log)
  TestSessionStartTickCollapsesOldAndNewShapeToOne PASS (integration-packages-75f7330b9b673df65e4f.log, unit-88978a3e14c9f0ace1ab.log)
  TestStageHookFilesDoesNotStageClaudeSkillsDir PASS (integration-packages-9326181a736eb30b71ca.log, unit-27b23e708b477fce4dad.log)
  TestStageHookFilesFallsBackToLegacyClaudeHook PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestStageHookFilesIncludesAntigravityHooks PASS (integration-packages-e4245ddf6a37030111bc.log, unit-423c6a0da1986b90e9a7.log)
  TestStageHookFilesIncludesCanonicalClaudeHook PASS (integration-packages-e5330b8c981927473156.log, unit-493754ea2d5b4d8858c8.log)
  TestStageHookFilesIncludesKimiHooks PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-d9e667428f972d067bd3.log)
  TestStageHookFilesIncludesMimoCodeHooks PASS (integration-packages-821a75e4a503601af052.log, unit-1ab526405ace21879f85.log)
  TestStageHookFilesPathOnlyExactlyWhereTheInstallerOwnsTheFile PASS (integration-packages-18745ddf7d62465654f5.log, unit-912ab643330b35bd0b6b.log)
  TestStageHookFilesSkipsUnrequestedWorkDirHooks PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-637c74c578a2b17fc654.log)
  TestFingerprintVersionPin PASS (unit-12382fa48a81def0b895.log)
  TestIsLegacyOrMismatchedVersion PASS (unit-12382fa48a81def0b895.log)
GATE_TEST_EVIDENCE_RESULT ok: 20 diff-owned tests verified by name
```

Additional unchanged acceptance guards verified from this same suite: TestConfigDrift_SessionStartHookStagingIsNotDrift, TestConfigDrift_RealHookContentChangeStillDrifts, TestSessionTimelineDifferential, TestTimelineGoldenNeedsARuling, TestTimelineLegacyGoldenIgnoresV2.

```text
cmd/gc/testdata/session_differential/timeline.golden: normalize v7 -> v8 reproduces candidate byte for byte = True; base v7 tokens=16
cmd/gc/testdata/session_differential/timeline_explained.golden: normalize v7 -> v8 reproduces candidate byte for byte = True; base v7 tokens=2
installer ownership shared: present
stage content probe exact predicate: present
resolver passes owned map: present
fingerprint v8: present
dedup applied by event: present
current managed shape preferred: present
stale literal v7 hash hits: 0 (full tracked tree; deliberate legacy test constructs suffixes at runtime)
```

## Skip proof

skip_justification: 886 skip instances including subtests resolve to 320 unchanged source sites; none is in a diff hunk. All 503 cmd/gc skip instances reproduce with identical reasons at the pinned gate base by phase/target, with no cross-phase passing-log override. Shared/helper hunks are confined to cmd/gc; every other skipped-test package import closure excludes it. Each reason and unchanged-site proof is retained in /var/tmp/gc-gate-ga-2i2x4j1e-bridge.xgb06z1x/skip-site-rows.json and skip-site-proof.txt, with closure proof in skip-import-closures.json. Native head/base floors both complete with all steps exit0. No unexplained/new/reason-changed/diff-owned skip.

```text
unit: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-sim-exec: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages: COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
split-strict: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
native-floor: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

## Required CI jobs

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-2i2x4j1e.40zmgry1 148a54b9905da12cfa94c897d7ce4c9a8deb067b 170da052312f9e6d2f9e52b16bcda3b1a11968cf fork; exit0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

ci_required_accounting:

| Job | Status | Evidence |
| --- | --- | --- |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-2i2x4j1e-bridge.xgb06z1x/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit0; /var/tmp/gc-gate-ga-2i2x4j1e-bridge.xgb06z1x/ci-runner-policy.receipt.json |
| changes | LOCAL-PASS | ci_required_triggers.py; exit0; /var/tmp/gc-gate-ga-2i2x4j1e-bridge.xgb06z1x/ci-closure.stdout |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | All four workflow run commands unchanged, sequential fresh merged-tree view, load gated and isolated; exit0; /var/tmp/gc-gate-ga-2i2x4j1e-bridge.xgb06z1x/ci-windows-lane.sh and ci-windows-complete.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; own native job Windows import closure /var/tmp/gc-gate-ga-2i2x4j1e-bridge.xgb06z1x/windows-native-reach.json |

```text
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
windows_reach: credential-provider-windows=none (exit0); windows-lane-test=internal/runtime/fingerprint.go, internal/runtime/fingerprint_golden_test.go, internal/runtime/fingerprint_test.go, internal/runtime/testdata/fingerprint_golden.json
```

The Linux cross-compile job ran every workflow run command unchanged, including Windows/Darwin whole-module build and test linking, plus Windows nogo analyzers. Native Windows execution remains for PR CI. This gate PASS permits PR publication; merge requires CI / required and every deferred job green on the exact head. No host gap or uncovered job.

## Non-blocking review follow-ups

- ga-3omtwska tracks the architecture document’s stale current-version statement and missing v8 changelog row; no content is added outside the reviewed source.
- Managed-hook deduplication removes an entire non-winning managed matcher group. A user command sharing that group is removed too; this preserves the existing managed-group model and the reviewer did not judge it a regression. That mixed-group case is untested.

## Publication

Mayor-written binding publishes only onto existing PR #9098 / deploy/ga-3uyz68f-gate. The no-content bridge contains the live placeholder head, enabling guarded fast-forward publication. No force-push, rebase, reset, second PR or source-history rewrite. The record-only tip must be verified against the live PR head before publishing deploy clearance and routing the merge request.

Supplementary raw evidence and native/base logs are retained with hashes and original-to-retained paths in /var/tmp/gc-gate-ga-2i2x4j1e-bridge.xgb06z1x/retained-evidence-map.json. Main and split-strict per-test logs remain at the recorded log directories after cleanup.

Recorded 2026-12-21T08:50:53.892145+00:00.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-2i2x4j1e.c3/evidence-2
