**Verdict:** **PASS**

# Release gate: coarse-clock nudge ordering

Bead: ga-cr76fs92; build: ga-0bv0le84; review: ga-8g87abin.
Reviewed source: `8c809088670b5b2758208227671eebf2ac98028f` (Git-resolved, exact reviewer PASS; provenance branch is not a push target).
Gate base: `6ef35bae4953b4247561154f6198bc00d23d54f3`; canonical merged head: `a342c1ad7c03612656ffa1094b607316cc0bdeec`; tree: `56976b83fbc2d0879c5a0c82e3b7ed0d5e8fbf16`.
merge_state: clean (origin/main@6ef35bae4953b4247561154f6198bc00d23d54f3; files: none)
gate_base_kind: current-tip
merge_validation: MPR owns the merge-time guarantee; this gate authorizes PR-open only.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer ga-8g87abin explicitly passed the exact reviewed source; no carryover or reviewer-added patch. Full record: /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/review-initial.json. |
| 2 | PASS | Frozen-clock regression GREEN in the fresh full suite and RED against pinned-main production; no lost baseline PASS names; unchanged startup-turn assertions and both subcases PASS; same-ID golden PASS. /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/acceptance-verified.json. |
| 3 | PASS | Full-suite 166734 PASS / 0 FAIL / 627 SKIP; 591 fresh primary remote results; owned test PASS by name; required split-strict PASS; all native-floor commands zero exit; clear-probe latency PASS; all six CI leaves accounted below. |
| 4 | PASS | Zero unresolved HIGH findings. Review's quadratic collision-scan note is a minor advisory, not a requested change. |
| 5 | PASS | Exact reviewed-source branch was clean before adding this receipt; only this gate file is committed as the publication receipt. Prior scratch receipts were backed up separately. |
| 6 | PASS | Canonical merge builds/vets: bazel build --config=remote-exec --noremote_local_fallback //..., 1531 targets/29029 actions, elapsed200.642s. /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c6/units/gate.w1.stderr.log. |
| 7 | PASS | One queue-ordering fix: three reviewed commits, two files under internal/nudgequeue; no session fixture, CI, dependency, baseline, or unrelated feature edit. |

## Acceptance evidence

- nudgequeue: pinned-base 52 PASS names → merged 53; lost=[]; added=['TestStateFileQueueEnqueueDeferredKeepsEnqueueOrderOnAFrozenClock']; identical SKIP-name sets. Raw and normalized comparison logs: /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/base-nudgequeue-bazel.txt / /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/nudgequeue-base-normalized.log / /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/logs/unit-3759721211e1305ba822.log.
- session: pinned-base 3320 PASS names → merged 3320; lost=[]; added=[]; identical SKIP-name sets. Raw and normalized comparison logs: /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/base-session-bazel.txt / /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/session-base-normalized.log / /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/logs/unit-723353f4f1923fba5e16.log.
- The final frozen-clock regression is byte-identical to the committed RED test; Git object resolution and equality are recorded in tdd-integrity.json.
- The expected negative control uses the final test and the pinned-base production file in a disposable fresh view; Bazel exit3 and the ordering assertion are required, and the control service exits0 only after verifying that expected failure. It is separate focused acceptance evidence, never the criterion-3 suite.
- TestRestartSendAndWaitIdleNudgeWaitBehindTheStartupTurn, /restart_and_send and /wait-idle_nudge PASS in both unit and integration-package logs. The exact two-file source diff excludes all session assertions and fixtures.
- TestNudgeFileQueueCharacterizationWithdrawAndDeferred PASS preserves the same-ID duplicate golden. Another session's timestamp is asserted unchanged in the frozen-clock test.
- Production scope is StateFileQueue.EnqueueDeferred. The beads-backed queue is unchanged; no native Windows runtime result is inferred from Linux tests or cross-compilation.

## Fast lane

format_lane: PASS, pinned golangci-lint fmt plus //:go_format_test; /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/format-result.txt
policy_lane: PASS, four make shell guards and full nogo build; /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/policy-result.txt
drift_lane: PASS, make bazel-sync followed by git diff --exit-code; /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/drift-result.txt
complexity_zero_growth: PASS rule (ii), measured base exit2, merge exit2, diff exit0; no threshold changes and no baseline edit; /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/complexity-verified.json
Every fast lane used its own fresh tree and gate-base.sh run with the pinned base. All passed before runtime setup or suite launch.
known_red_precheck: known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)

## Full-scope test evidence

test_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.OCT9VG --base 6ef35bae4953b4247561154f6198bc00d23d54f3 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/bead.json --owned /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/owned-platforms.tsv --run-dir /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence
test_cmd_scope: full-suite
test_counts: 166734 PASS / 0 FAIL / 627 SKIP
diff_tests_executed: internal/nudgequeue / TestStateFileQueueEnqueueDeferredKeepsEnqueueOrderOnAFrozenClock — PASS by name in retained full-suite output.
waiver_ref: none
failure_attribution: none (no primary-suite failure attributed)
heavy_mode: none
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/logs
execution_record: /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/execution.json
platform_lane_log: n/a (no Windows-only diff-owned test)
ci_lane_run: n/a (no CI-config change)

split_strict_raw_counts (separate workflow-known-baseline results): {"PASS": 21054, "FAIL": 385, "SKIP": 155}; workflow verdict PASS; /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/strict-raw-counts.json
test_exec_mode:
```json
"remote-exec"
```
test_exec_bep:
```json
{
  "unit": {
    "results": 451,
    "remote_executed": 451,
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
    "results": 97,
    "remote_executed": 97,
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
}
```
rbe_state:
```json
{
  "rc_marker_present": true,
  "kill_switch_absent": true,
  "cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT",
  "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72",
  "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"
}
```
fallback_reason:
```json
null
```
admission:
```json
{
  "class": "remote",
  "floor_gib": 25.0,
  "free_gib": 55.036354064941406,
  "waited_seconds": 0.001,
  "cap": 2
}
```
farm_test_seconds:
```json
14212.254
```
skip_inventory:
```json
{
  "counts_by_reason_class": {
    "other": 511,
    "environment-absence": 101
  },
  "top_level_counts_by_reason_class": {
    "other": 252,
    "environment-absence": 54
  },
  "tests_count": 612,
  "tests_ref": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/execution.json#/skip_inventory/tests"
}
```
owned_topup:
```json
[]
```
floor_topup:
```json
{
  "complete": true,
  "log_dir": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs",
  "load": {
    "threshold": 15,
    "waited_seconds": 510,
    "wait_timed_out": 0,
    "run_start_load": 14.33,
    "run_max_load": 17.16,
    "run_mean_load": 16.46,
    "run_readings": 7,
    "wait_first_load": 30.28,
    "wait_max_load": 30.28,
    "wait_mean_load": 21.01,
    "wait_readings": 18,
    "read_errors": 0
  },
  "remote_slot": {
    "released": true,
    "outcome": "released"
  },
  "steps": [
    {
      "package": "cmd/gc",
      "command": [
        "go",
        "test",
        "-tags",
        "integration",
        "-count=1",
        "-v",
        "-run",
        "^(TestCollectInputConvoyRootsAgreesWithTheFrozenReference|TestConvoyAutocloseAgreesWithTheFrozenReference|TestIsStaleCmdGCTestConfigPathKeepsLiveTempDirConfigSeenOnlyInItsOwnMountNamespace|TestIsStaleCmdGCTestConfigPathKeepsOwnerRootWhoseSentinelIsHeldInAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathKeepsSentinellessOwnerRootFromAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathReapsOwnerRootWhoseSentinelIsFree|TestIsStaleCmdGCTestConfigPathReapsSentinellessOwnerRootInThisPIDNamespaceOnlyWhenOwnerIsDead|TestIsStaleCmdGCTestConfigPathReapsTempDirConfigGoneInItsOwnMountNamespace|TestMoleculeAutocloseAgreesWithTheFrozenReference|TestReplay|TestSessionEventPumpLiveHerdr|TestSimCoverageGate|TestSweepStaleTmuxServers_KeepsServerWhoseRootExistsInItsOwnMountNamespace|TestSweepStaleTmuxServers_ReapsServerWhoseRootIsGoneInItsOwnMountNamespace)$",
        "./cmd/gc"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-0.log",
      "exit_code": 0,
      "tests_count": 14,
      "skip_reason_count": 41
    },
    {
      "package": "examples/gastown",
      "command": [
        "go",
        "test",
        "-tags",
        "integration",
        "-count=1",
        "-v",
        "-run",
        "^(TestAttachedRigScopeShellToken|TestJsonlExportPushRetryDelayIsLocaleIndependent)$",
        "./examples/gastown"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-1.log",
      "exit_code": 0,
      "tests_count": 2,
      "skip_reason_count": 4
    },
    {
      "package": "internal/beads",
      "command": [
        "go",
        "test",
        "-tags",
        "integration",
        "-count=1",
        "-v",
        "-run",
        "^(TestMetadataEmptyStringClearContract|TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors|TestProbeVersionsAgainstHostBinaries)$",
        "./internal/beads"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-2.log",
      "exit_code": 0,
      "tests_count": 3,
      "skip_reason_count": 11
    },
    {
      "package": "internal/beads/beadstest",
      "command": [
        "go",
        "test",
        "-tags",
        "integration",
        "-count=1",
        "-v",
        "-run",
        "^(TestPinnedBeadsModuleDirResolvesThisBuildsOwnCache)$",
        "./internal/beads/beadstest"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-3.log",
      "exit_code": 0,
      "tests_count": 1,
      "skip_reason_count": 0
    },
    {
      "package": "internal/beads/exec",
      "command": [
        "go",
        "test",
        "-tags",
        "integration",
        "-count=1",
        "-v",
        "-run",
        "^(TestBrProviderConformance)$",
        "./internal/beads/exec"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-4.log",
      "exit_code": 0,
      "tests_count": 1,
      "skip_reason_count": 1
    },
    {
      "package": "internal/doctor",
      "command": [
        "go",
        "test",
        "-tags",
        "integration",
        "-count=1",
        "-v",
        "-run",
        "^(TestCustomTypesCheck_ServerBackedStoreIgnoresAmbientEndpoint|TestCustomTypesCheck_TableDrift|TestCustomTypesCheck_TableDriftUsesTestOwnedDoltContext)$",
        "./internal/doctor"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-5.log",
      "exit_code": 0,
      "tests_count": 3,
      "skip_reason_count": 6
    },
    {
      "package": "internal/runtime/herdr",
      "command": [
        "go",
        "test",
        "-tags",
        "integration",
        "-count=1",
        "-v",
        "-run",
        "^(TestActivityLive|TestHerdrConformance|TestProviderLive|TestProviderLiveClaudeKindPath|TestProviderLiveOccupantSwapKeepsLiveness|TestSessionEventsLive)$",
        "./internal/runtime/herdr"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-6.log",
      "exit_code": 0,
      "tests_count": 6,
      "skip_reason_count": 12
    },
    {
      "package": "internal/runtime/runtimetest",
      "command": [
        "go",
        "test",
        "-tags",
        "integration",
        "-count=1",
        "-v",
        "-run",
        "^(TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors)$",
        "./internal/runtime/runtimetest"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-7.log",
      "exit_code": 0,
      "tests_count": 1,
      "skip_reason_count": 18
    },
    {
      "package": "internal/runtime/tmux",
      "command": [
        "go",
        "test",
        "-tags",
        "integration",
        "-count=1",
        "-v",
        "-run",
        "^(TestGetKeyBinding_CapturesUserBinding|TestGetKeyBinding_SkipsGasTownBindings|TestIsGTBinding_DetectsGasTownBindings|TestSetBindings_PreserveFallbackOnRepeatedCalls)$",
        "./internal/runtime/tmux"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-8.log",
      "exit_code": 0,
      "tests_count": 4,
      "skip_reason_count": 4
    },
    {
      "package": "test/acceptance/helpers",
      "command": [
        "go",
        "test",
        "-tags",
        "integration",
        "-count=1",
        "-v",
        "-run",
        "^(TestBdLatestSchemaVersionIsolatesHOMEFromSharedServerConfig|TestBdLatestSchemaVersionLeavesNothingInItsTempRoot|TestRealBdProvisionLeavesTheHostHomeAlone)$",
        "./test/acceptance/helpers"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-9.log",
      "exit_code": 0,
      "tests_count": 3,
      "skip_reason_count": 3
    },
    {
      "package": "test/integration",
      "command": [
        "go",
        "test",
        "-tags",
        "integration",
        "-count=1",
        "-v",
        "-run",
        "^(TestStartDrift_SystemdManaged_RestartsToNewBuildID)$",
        "./test/integration"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-10.log",
      "exit_code": 0,
      "tests_count": 1,
      "skip_reason_count": 1
    },
    {
      "check": "fsys-darwin-compile",
      "command": [
        "make",
        "test-fsys-darwin-compile"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-11.log",
      "exit_code": 0,
      "tests_count": 0,
      "skip_reason_count": 0
    },
    {
      "check": "push-gate-lock-selftest",
      "command": [
        "bash",
        "scripts/test-push-gate-lock.sh"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-12.log",
      "exit_code": 0,
      "tests_count": 0,
      "skip_reason_count": 0
    },
    {
      "check": "local-concurrency-selftest",
      "command": [
        "bash",
        "scripts/test-local-concurrency.sh"
      ],
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/remote/floor-logs/floor-13.log",
      "exit_code": 0,
      "tests_count": 0,
      "skip_reason_count": 0
    }
  ],
  "full_steps_ref": "/home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/c3/evidence/execution.json#/floor_topup/steps"
}
```
latency_leg:
```json
{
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
      "farm_test_seconds": 39.089,
      "evidence_errors": [],
      "probe": [
        "GATE_FARM_PROBE verdict=clear waited=0s load1=44.52 load5=45.56 load15=25.17 cpus=32 threshold=50 max_wait=600s",
        "GATE_FARM_PROBE window readings=5 max_load1=44.52 over_threshold=0 threshold=50"
      ],
      "test": [
        "stores: city proxied-server, rig proxied-server; cpus 32; loadavg 35.54 43.42 24.90 7/917 40942"
      ],
      "window": {
        "readings": 5,
        "max_load1": "44.52",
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
```
split_strict:
```json
{
  "decision": "required",
  "reason": "the change touches internal/nudgequeue/state_file_queue.go",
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
  "farm_test_seconds": 1457.865
}
```
delta_gate:
```json
{
  "mode": "shadow",
  "decision": "full",
  "reason": "not-gate-pr",
  "detail": "no PR record (pr.json)",
  "applied": false,
  "base": "6ef35bae4953b4247561154f6198bc00d23d54f3",
  "head": "8c809088670b5b2758208227671eebf2ac98028f",
  "merge": "a342c1ad7c03612656ffa1094b607316cc0bdeec",
  "prior": null,
  "delta": {},
  "changed_labels": [],
  "changed_label_count": 0,
  "tests": {},
  "phases": {},
  "plan_sha256": "58cdfcd4c5e4b06225d5d81aa8f7fe60ffcc2f0f8f4b300ac8ca8f95909a0b3c"
}
```

skip_justification: 883 retained skip events including subtests/strict; 319 resolved sites and 191 distinct reasons reviewed; source-site and exact test-binary helper-input reach proofs are retained in skip-all-sites.txt and skip-helper-inputs.json. No diff-owned SKIP. Environment-absence skips received the runner's native floor; platform and explicitly documented baseline skips retain their individual reasons in skip-audit.json.
skip_inventory_detail: /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/skip-audit.json
owned_detail: /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/kept-test-evidence.txt
Split-strict is scored by the workflow's ratchet/known-failure verdict, separately from primary-suite counts; its complete raw logs are retained.

## Required CI closure

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.OCT9VG 6ef35bae4953b4247561154f6198bc00d23d54f3 8c809088670b5b2758208227671eebf2ac98028f fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Literal runner_policy.py command and PR event/quad341/empty FORCE_BLACKSMITH env; exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/ci-runner-output.txt |
| changes | LOCAL-PASS | ci_required_triggers.py on canonical merged workflow; exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/ci-required-closure.txt |
| windows-lane | LOCAL-PASS | All four literal Windows/nogo/macOS build and test-compilation run blocks; exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/ci-windows-lane.sh; /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/ci-windows-output.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual runner blacksmith-4vcpu-windows-2025; own native-job import closure98dirs reaches state_file_queue.go; nudgequeue test package not selected. Windows nudgequeue vet default+integration both0; /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/windows-native-reach.json; /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/ci-native-vet-output.txt |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |

windows_reach: /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/windows-native-reach.json (computed from the actual windows-lane-test commands, lists, environment and import closure, not the credential-only job)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
ci_required_closure_raw: /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/ci-required-closure.txt
Merge only after CI / required is green on the exact PR head and the deferred native job succeeds.

## Load and environment evidence

c6: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
fast: GATE_STEP_RUN v1 verdict=wait class=local-heavy reason=not-bazel
fast: LOAD_GATE_SUMMARY threshold=15 waited_seconds=121 wait_timed_out=0 run_start_load=14.84 run_max_load=18.42 run_mean_load=15.62 run_readings=13 wait_first_load=18.15 wait_max_load=18.15 wait_mean_load=16.26 wait_readings=5 read_errors=0
base-parity: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1770 wait_timed_out=0 run_start_load=14.50 run_max_load=15.52 run_mean_load=15.20 run_readings=2 wait_first_load=20.81 wait_max_load=45.01 wait_mean_load=27.52 wait_readings=60 read_errors=0
frozen-clock-red: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.54 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.54 wait_max_load=13.54 wait_mean_load=13.54 wait_readings=1 read_errors=0
ci-runner: LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.34 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.31 wait_max_load=15.31 wait_mean_load=14.82 wait_readings=2 read_errors=0
ci-windows: LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.60 run_max_load=18.68 run_mean_load=16.36 run_readings=7 wait_first_load=15.48 wait_max_load=15.48 wait_mean_load=15.04 wait_readings=2 read_errors=0
ci-native-vet: LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.89 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.12 wait_max_load=15.12 wait_mean_load=15.00 wait_readings=2 read_errors=0
Floor load fields are recorded verbatim inside floor_topup.load above; wait and run measurements are distinct. A bounded ordinary wait timeout is recorded, not treated as a test result.
ICU74/runtime/provenance/disk evidence: /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua/icu74.txt; runtime-version.json; test-mode.tsv; disk-floor.txt; gate-regime.txt. Existing rootless Podman was probed before the suite. The source pins no testcontainers image; the local wrapper pins bd1.4.0 from deps.env.

## Publication contract

Accepted ancestry IDs: ga-cr76fs92, ga-0bv0le84; cascade=none; stack=none.
The isolated deploy branch is cut at the exact reviewed source. Its one subsequent commit changes only this gate record; runtime evidence belongs to the canonical merged tree named above. The publish helper revalidates the recorded source and receipt before pushing.
No shared builder branch is pushed. MPR is the merge authority; this record does not assert a merge or a shipped work outcome.
All original BEP/XML/per-job logs and controls are retained under /home/jaword/projects/gc-management/.gc/artifacts/ga-cr76fs92-gate.atej4kua.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-cr76fs92.c3/evidence
