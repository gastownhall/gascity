# Release gate: stalled-bead episode ownership and persistence

**Verdict:** **PASS**

This gate authorizes opening the PR. The required PM delivery callback remains pending actual main landing; its owner and proof are recorded below.

| Criterion | Result | Evidence |
| --- | --- | --- |
| 1. Review PASS | PASS | Review ga-8isevz1h binds its PASS directly to the reviewed source. No carryover or reviewer-added commit. |
| 2. Acceptance | PASS | Eight affected tests pass by name: every formula surface refuses both type spellings; the constant matches the alarm; generic API refusals name the alarm without writes; Save rejects invalid dispositions before writes and round-trips all valid values. Post-main PM notification remains an owed action. |
| 3. Tests and CI | PASS | Full canonical suite: 167974 PASS, 0 FAIL, 630 top-level SKIP. Five phases, required split-strict (30 shards), and 14 native checks pass. Skip proof and all six CI leaf accounts follow. Native Windows execution is deferred to PR CI. |
| 4. High findings | PASS | Zero unresolved HIGH findings. The review has one non-blocking comment nit, disclosed below. |
| 5. Clean branch | PASS | Reviewed checkout is clean before adding this record, the only publication addition. |
| 6. Merge/build | PASS | Clean merge at the pinned main; full build and nogo pass on that merged tree, whose tree equals the reviewed source. |
| 7. One feature theme | PASS | All seven files complete the ownership and persistence contract for stalled-bead episodes. Both source commits cite the same build bead; no unrelated ancestry or internal documentation. |

## Source and fast checks

```text
bead: ga-84vt11lu
build_bead: ga-3a6w74xl
review_bead: ga-8isevz1h
reviewed_commit: 634e3d992adf4621d157dda5cf63bbfdd87ddaa9
deploy_mode: remote
base_ref: origin/main
gate_base: b235ec33b293a38b8d822d1a7c2459e5f2e68101
gate_head: 634e3d992adf4621d157dda5cf63bbfdd87ddaa9
validated_merge: f92b7445778a8ff54f65f50b51754d1dd994fdad
validated_tree: 7cf8d918c6044a6cae2ec9b559cf111b75ac19ea
merge_state: clean (origin/main@b235ec33b293a38b8d822d1a7c2459e5f2e68101)
gate_base_kind: current-tip
merge_validation: pinned clean merge gated; MPR owns merge and the GitHub merge queue tests the merge group; later head changes require a fresh gate
scope_accepted_beads: ga-84vt11lu, ga-3a6w74xl
heavy_mode: none
build_cmd: bazel build --config=remote-exec --noremote_local_fallback //...
build_result: exit 0; /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/c6-output.stderr
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks; exit 0
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; exit 0
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback"; git diff --exit-code; exit 0
```

Each fast lane ran in a separate fresh view through gate-base.sh run, isolation, and its load gate. No lane modified the suite scratch. No project manifest exists at docs/PROJECT_MANIFEST.md or .actual/manifest.md; the deployed criteria protocol and repository CI/conventions supplied the criteria.

## Full test evidence

```text
test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: None
test_counts: PASS=167974 FAIL=0 SKIP=630
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/evidence/remote/logs
split_strict_log_dir: /var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/evidence/remote/split-strict/logs
native_floor_log_index: /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/retained-evidence-map.json
farm_test_seconds: 15912.212
criterion3_valid: true
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged affected test)
failure_attribution: none
waiver_ref: none
launch_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3 --key 7cf8d918c6044a6cae2ec9b559cf111b75ac19ea -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-84vt11lu GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-84vt11lu.u7pj5nv6 --base b235ec33b293a38b8d822d1a7c2459e5f2e68101 --bead-json /var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/bead-at-launch.json --owned /var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/evidence
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

Counts are Go top-level result lines over the main retained logs, summed per job; subtests and the separate split-strict/native logs are accounted separately. Bazel also verifies the non-Go targets. Each phase has fresh remote test actions, no cache-credited result, no action retry, and a valid phase window.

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
  "admission": {
    "class": "remote",
    "floor_gib": 25.0,
    "free_gib": 49.42804718017578,
    "waited_seconds": 0.001,
    "cap": 2
  },
  "owned_topup": [],
  "split_strict": {
    "decision": "required",
    "reason": "the change touches internal/api/handler_beads_owned_test.go",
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
    "farm_test_seconds": 1456.076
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
        "farm_test_seconds": 169.529,
        "evidence_errors": [],
        "probe": [
          "GATE_FARM_PROBE waiting waited=0s load1=72.19 load5=104.17 load15=57.55 cpus=32 threshold=50 max_wait=600s",
          "GATE_FARM_PROBE verdict=clear waited=30s load1=43.75 load5=94.21 load15=55.72 cpus=32 threshold=50 max_wait=600s",
          "GATE_FARM_PROBE window readings=16 max_load1=67.25 over_threshold=11 threshold=50"
        ],
        "test": [
          "stores: city proxied-server, rig proxied-server; cpus 32; loadavg 58.85 89.42 57.15 57/1690 39343"
        ],
        "window": {
          "readings": 16,
          "max_load1": "67.25",
          "over_threshold": 11,
          "threshold": 50
        }
      },
      {
        "attempt": 2,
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
        "farm_test_seconds": 64.232,
        "evidence_errors": [],
        "probe": [
          "GATE_FARM_PROBE verdict=clear waited=0s load1=49.89 load5=80.65 load15=56.29 cpus=32 threshold=50 max_wait=600s",
          "GATE_FARM_PROBE window readings=8 max_load1=49.89 over_threshold=0 threshold=50"
        ],
        "test": [
          "stores: city proxied-server, rig proxied-server; cpus 32; loadavg 33.61 71.54 54.47 9/1260 40602"
        ],
        "window": {
          "readings": 8,
          "max_load1": "49.89",
          "over_threshold": 0,
          "threshold": 50
        }
      }
    ],
    "retired_farm_test_seconds": 169.529,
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

The latency runner retired the first measurement when its load window crossed the limit, despite both tests passing. Its policy-defined second attempt measured both budgets PASS with probe clear and zero readings over threshold. Only that accepted attempt counts. The remote slot was released before the native floor.

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/evidence/remote/logs logs=608 logs_with_results=536
test_counts: PASS=167974 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed:
  TestGenericAPINeverMakesAControllerOwnedRow PASS (integration-packages-b55001953ac8d6a84f61.log, unit-9a8186a7345a9beac37a.log)
  TestGenericAPINeverWritesAControllerOwnedRow PASS (integration-packages-63c7d97723fb0dfb0c24.log, unit-db3541b73ee5ae9379c2.log)
  TestEpisodeStoreAcceptsEveryKnownDisposition PASS (unit-bd4653bd01539bd871b0.log)
  TestEpisodeStoreRejectsInvalidDispositionBeforeWriting PASS (unit-bd4653bd01539bd871b0.log)
  TestCompileRefusesStalledBeadEpisodeSteps PASS (unit-8754fd06808e5b38215b.log)
  TestStalledBeadEpisodeStepMarkMatchesTheAlarm PASS (unit-8754fd06808e5b38215b.log)
  TestValidateRefusesWhatControllerOwnedNames PASS (unit-8754fd06808e5b38215b.log)
  TestValidateRejectsStalledBeadEpisodesOnEveryStepSurface PASS (unit-8754fd06808e5b38215b.log)
GATE_TEST_EVIDENCE_RESULT ok: 8 diff-owned tests verified by name
```

Native-floor load (main suite execution was remote):

```text
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 12.58
run_max_load: 14.97
run_mean_load: 14.45
run_readings: 7
```

## Skip integrity

skip_justification: 886 skip instances including subtests, at 320 source sites. Every site is outside the diff hunks. 334 instances have no changed shared/helper package in their test import closure. Every remaining instance reproduces by name, for its own target and phase, at the pinned base with the same reason. There are no unexplained, new, reason-changed, or diff-owned skips.

The shared entries are internal/api/handler_beads_owned_test.go (assertStalledEpisodeRefusal), internal/beadstall/stalled_bead_api_test.go (observer methods/imports), and internal/formula/compile_test.go (import). The API helper has only the two affected tests as callers. The observer is confined to the external test package. The new formula test import adds no beadstall init function. The EpisodeStore constructor has no production callers in this source; the changed validation cannot run in unrelated skipped tests. The formula type arm only changes the reserved episode type. The per-row evidence names the unchanged platform, lane, process, fixture, capability, and opt-in guards; reachable packages are measured at the base rather than excused by analogy. Environment-absence skips also received the required native checks.

Proof files: /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/skip-site-rows.json, /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/skip-site-proof.txt, /var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/retained-e6491db1436fc4b5-root-skip-import-closures.json, base-skip-plan.json, and skip-compare-*.json/.txt. Retained baseline/native log locations and hashes are indexed in retained-evidence-map.json.

```text
acceptance //test/acceptance:beads_topology_matrix_native_lane_test: COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
acceptance //test/acceptance:beads_topology_matrix_test: COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
acceptance //test/acceptance:acceptance_test: COMPARE-SUMMARY head_skips=11 judged=11 pre-existing=11 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
acceptance //test/acceptance:beads_topology_matrix_doctor_test: COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-full //test/integration:integration_test: COMPARE-SUMMARY head_skips=14 judged=14 pre-existing=14 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages //cmd/gc:gc_test: COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a05); COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages //internal/doctor:doctor_test: COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages //examples/gastown:gastown_test: COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit //internal/api:api_test: COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit //cmd/gc:gc_test: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit //examples/gastown:gastown_test: COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit //internal/molecule:molecule_test: COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit //cmd/gc:gc_sim_exec_test: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit //internal/doctor:doctor_test: COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit //internal/formula:formula_test: COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit //internal/dispatch:dispatch_test: COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
split-strict //cmd/gc:gc_split_strict_test: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
split-strict //internal/api:api_split_strict_test: COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
native-floor cmd/gc: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

## Supplemental checks and CI closure

dashboard_check: make dashboard-check with remote-exec/no local fallback, exit 0; /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/dashboard-output.stdout
dashboard_preview: make dashboard-build-npm; npm run preview -- --host 127.0.0.1 --strictPort --port <allocated port>; HTML and JS asset HTTP 200; owned process group stopped; /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/dashboard-preview.receipt.json

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-84vt11lu.u7pj5nv6 b235ec33b293a38b8d822d1a7c2459e5f2e68101 634e3d992adf4621d157dda5cf63bbfdd87ddaa9 fork; exit 0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

ci_required_accounting:

| Job | Status | Evidence |
| --- | --- | --- |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/runner-policy-output.txt python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/runner-policy.receipt.json |
| changes | LOCAL-PASS | ci_required_triggers.py on merged tree and pinned diff; exit 0; /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/ci-required-closure.stdout |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | Exact four workflow run steps, same job/step env (none), fresh merged-tree view; exit 0; /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/ci-windows-complete.stdout; commands /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/ci-windows-commands.sh |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; independent job import closure /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/windows-native-reach.json |

```text
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
windows_reach: credential-provider-windows=none (exit 0); windows-lane-test=internal/coordclass/owned.go, internal/formula/BUILD.bazel, internal/formula/compile_test.go, internal/formula/types.go
```

The Windows native job has its own Windows/amd64 CGO-disabled import closure over both native lists, the herdr launch-shell test, and selector helper. The Linux cross-compile job ran its exact four run commands: Windows builds/test links, Windows nogo analyzer builds/test links, and Darwin builds/test links. Those commands compile tests; they do not execute native Windows tests. Merge requires CI / required green on the exact PR head and the deferred native Windows job success.

## Review note and post-main delivery

The non-blocking review nit is that two existing formula helper comments omit several owned types, including the episode. The required constant-block comment is updated. No implementation change was added by deployer.

Post-merge PM callback owner: gascity/deployer. After actual main landing, resolve the real main SHA and prove all three fixes on that commit. Run the eight affected names plus TestOwnerOfNamesTheStalledBeadAlarm from the three owning Bazel targets, inspect the refusal/constant and persistence boundaries, then mail gascity/pm with --notify and peek-verify delivery. Gate PASS, source push, PR creation, and deploy closure do not satisfy this action. The actual verified wake service and merge-request ids are recorded on the bead at publication.

Guard ga-15hgdm9w was independently read as OPEN, unassigned and unrouted; deployer must never edit, claim, sling or close it. PM alone independently checks main ancestry and releases ga-fh5571.1.5/.6. Concrete retained procedure: /var/tmp/gc-gate-ga-84vt11lu-eval.1at2suoq/post-merge-callback-plan.md.

Recorded 2026-12-21T06:43:31.006280+00:00.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-84vt11lu.c3/evidence
