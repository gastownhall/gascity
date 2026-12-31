**Verdict:** **PASS**

# Release gate: container image security

Bead: ga-4k324mbp; build: ga-1wqwjc26; review: ga-bwq90js6.
Reviewed source: `5fae13e18a6e990f63f1f4bdea4fac91cbfebc86` (Git-resolved exact review PASS; provenance branch is not a push target).
Gate base: `6ef35bae4953b4247561154f6198bc00d23d54f3`; canonical merged head: `da624d540bb3f59b0af4cd961ddd15d3b0ca3eeb`; tree: `5fce2ad6bd304ae6f19f17d798e660ad00e16d40`.
merge_state: clean (origin/main@6ef35bae4953b4247561154f6198bc00d23d54f3; files: none)
gate_base_kind: current-tip
merge_validation: MPR owns the merge-time guarantee; this gate authorizes PR publication and handoff only.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer ga-bwq90js6 passed the exact source; no carryover or reviewer-added patch. Live review re-read: /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/review-final-local-check.json. |
| 2 | PASS | Actual Container Scan built and scanned all four images; four literal zero-unwaived-HIGH/CRITICAL PASS lines, unchanged ignore policy, patched glibc/yamlutils SBOM versions, MCP mail filelock-exit regression and Dockerfile policy all verified. https://github.com/gastownhall/gascity/actions/runs/49060582276; /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/acceptance-verified.json. |
| 3 | PASS | Full-suite 166732 PASS / 0 FAIL / 627 SKIP; 591 fresh remote results; both owned tests PASS by name; native floor14/14 zero exit and clear-probe latency PASS; all six required CI leaves accounted. |
| 4 | PASS | Zero unresolved HIGH findings. Dockerfile rationale and yamlutils ARG-floor comments are explicitly non-blocking nits; no deployer implementation edit. |
| 5 | PASS | Exact source deploy branch clean before this receipt; only this gate record is added for publication. Thirteen earlier scratch receipts were separately backed up with SHA-256 verification. |
| 6 | PASS | Canonical clean merge builds/vets: bazel build --config=remote-exec --noremote_local_fallback //..., 1531 targets / 29029 actions, 58.422s. /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c6/units/gate.w1.stderr.log. |
| 7 | PASS | One container-security fix, one reviewed commit, two files, +18/-2. Adds libc6/libc-bin upgrades and the gh YAML dependency pin/assertion; no new waiver or independent feature. |

## Acceptance evidence

Actual PR: https://github.com/gastownhall/gascity/pull/10015; draft order gcg-30957569; run https://github.com/gastownhall/gascity/actions/runs/49060582276; Image vulnerabilities job https://github.com/gastownhall/gascity/actions/runs/49060582276/job/150911041616.
CI image tag is synthetic merge `40230cb2112289233683f2c30ed0d349b6cc4ad0`, verified Git tree `5fce2ad6bd304ae6f19f17d798e660ad00e16d40` equals the canonical gate tree, with the reviewed source and pinned base as parents. It is distinct from the PR head.
Unchanged .trivyignore.yaml blob: `3fbd3bcbcd28ad596eb64d33a957d760d4468105` at pinned base, reviewed source and actual CI merge.
```text
Image vulnerabilities	Enforce image vulnerability policy	2026-12-13T03:22:06.5838721Z PASS: gc-agent-base:40230cb2112289233683f2c30ed0d349b6cc4ad0 has no unwaived HIGH/CRITICAL findings
Image vulnerabilities	Enforce image vulnerability policy	2026-12-13T03:22:06.6439484Z PASS: gc-agent:40230cb2112289233683f2c30ed0d349b6cc4ad0 has no unwaived HIGH/CRITICAL findings
Image vulnerabilities	Enforce image vulnerability policy	2026-12-13T03:22:06.7056957Z PASS: gc-controller:40230cb2112289233683f2c30ed0d349b6cc4ad0 has no unwaived HIGH/CRITICAL findings
Image vulnerabilities	Enforce image vulnerability policy	2026-12-13T03:22:06.7802632Z PASS: gc-mcp-mail:40230cb2112289233683f2c30ed0d349b6cc4ad0 has no unwaived HIGH/CRITICAL findings
```
Required build, SARIF/SBOM, enforcement, mail database and artifact steps: {"Build local images": "success", "Check MCP mail image database survives filelock exit": "success", "Enforce image vulnerability policy": "success", "Generate image SARIF and SBOMs": "success", "Upload image scan artifacts": "success"}.
Dockerfile config: success; https://github.com/gastownhall/gascity/actions/runs/49060582276/job/150911041619.
Patched component versions from each built-image SBOM:
```json
[
  {
    "image": "gc-agent-base",
    "libc": [
      {
        "name": "libc-bin",
        "version": "2.39-0ubuntu8.13"
      },
      {
        "name": "libc6",
        "version": "2.39-0ubuntu8.13"
      }
    ],
    "yamlutils": [
      {
        "name": "github.com/go-openapi/swag/yamlutils",
        "version": "v0.27.1"
      }
    ]
  },
  {
    "image": "gc-agent",
    "libc": [
      {
        "name": "libc-bin",
        "version": "2.39-0ubuntu8.13"
      },
      {
        "name": "libc6",
        "version": "2.39-0ubuntu8.13"
      }
    ],
    "yamlutils": [
      {
        "name": "github.com/go-openapi/swag/yamlutils",
        "version": "v0.27.1"
      },
      {
        "name": "github.com/go-openapi/swag/yamlutils",
        "version": "v0.28.0"
      }
    ]
  },
  {
    "image": "gc-controller",
    "libc": [
      {
        "name": "libc-bin",
        "version": "2.39-0ubuntu8.13"
      },
      {
        "name": "libc6",
        "version": "2.39-0ubuntu8.13"
      }
    ],
    "yamlutils": [
      {
        "name": "github.com/go-openapi/swag/yamlutils",
        "version": "v0.27.1"
      },
      {
        "name": "github.com/go-openapi/swag/yamlutils",
        "version": "v0.27.1"
      },
      {
        "name": "github.com/go-openapi/swag/yamlutils",
        "version": "v0.28.0"
      }
    ]
  },
  {
    "image": "gc-mcp-mail",
    "libc": [
      {
        "name": "libc-bin",
        "version": "2.41-12+deb13u6"
      },
      {
        "name": "libc6",
        "version": "2.41-12+deb13u6"
      }
    ],
    "yamlutils": []
  }
]
```
All four SARIF reports contain zero unwaived results; retained with four SBOMs and SHA-256 manifest in /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/acceptance-verified.json.
Full build/Trivy output: /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/container-image-job.log; policy log: /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/container-config-job.log.
Both owned tests fail their new libc6/libc-bin/yamlutils assertions in the independent control that reverts only Dockerfile.base. Expected Bazel exit3 is verified by the control's exit0; it is separate focused negative evidence, never a failed canonical run or a substitute for the actual scan. /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/owned-green-red-verified.json.

## Fast lane

format_lane: PASS, pinned golangci-lint fmt and //:go_format_test; /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/format-result.txt
policy_lane: PASS, four make guards and full nogo; /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/policy-result.txt
drift_lane: PASS, make bazel-sync then git diff --exit-code; /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/drift-result.txt
complexity_zero_growth: PASS (ii), base exit2, merge exit2, diff exit0; no threshold or baseline edit; /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/complexity-verified.json
Each fast lane ran in its own fresh tree with the pinned gate base; all passed before runtime setup and suite launch.
known_red_precheck: known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)

## Full-scope test evidence

test_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.7XzALR --base 6ef35bae4953b4247561154f6198bc00d23d54f3 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/bead.json --owned /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/owned-platforms.tsv --run-dir /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence
test_cmd_scope: full-suite
test_counts: 166732 PASS / 0 FAIL / 627 SKIP
diff_tests_executed: scripts / TestAgentBaseImageUpgradesPatchedOSPackages
scripts / TestRebuiltToolsForcePatchedXModules — both PASS by name in fresh full-suite output.
waiver_ref: none
failure_attribution: none (no canonical failure attributed)
heavy_mode: none
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/logs
execution_record: /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/execution.json
platform_lane_log: n/a (no Windows-only owned test)
ci_lane_run: https://github.com/gastownhall/gascity/actions/runs/49060582276 (explicit mayor-ordered draft acceptance run; no CI-config diff)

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
  "free_gib": 55.82512283325195,
  "waited_seconds": 0.001,
  "cap": 2
}
```
farm_test_seconds:
```json
13412.457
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
  "tests_ref": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/execution.json#/skip_inventory/tests"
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
  "log_dir": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs",
  "load": {
    "threshold": 15,
    "waited_seconds": 0,
    "wait_timed_out": 0,
    "run_start_load": 12.23,
    "run_max_load": 16.96,
    "run_mean_load": 14.82,
    "run_readings": 7,
    "wait_first_load": 12.23,
    "wait_max_load": 12.23,
    "wait_mean_load": 12.23,
    "wait_readings": 1,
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-0.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-1.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-2.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-3.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-4.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-5.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-6.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-7.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-8.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-9.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-10.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-11.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-12.log",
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
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/remote/floor-logs/floor-13.log",
      "exit_code": 0,
      "tests_count": 0,
      "skip_reason_count": 0
    }
  ],
  "full_steps_ref": "/home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/c3/evidence/execution.json#/floor_topup/steps"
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
      "farm_test_seconds": 51.105,
      "evidence_errors": [],
      "probe": [
        "GATE_FARM_PROBE waiting waited=0s load1=57.68 load5=64.37 load15=32.51 cpus=32 threshold=50 max_wait=600s",
        "GATE_FARM_PROBE verdict=clear waited=10s load1=48.81 load5=62.25 load15=32.16 cpus=32 threshold=50 max_wait=600s",
        "GATE_FARM_PROBE window readings=6 max_load1=48.81 over_threshold=0 threshold=50"
      ],
      "test": [
        "stores: city proxied-server, rig proxied-server; cpus 32; loadavg 34.23 57.73 31.47 8/964 40971"
      ],
      "window": {
        "readings": 6,
        "max_load1": "48.81",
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
  "decision": "not-required",
  "reason": "the change touches none of the 17 storage path globs",
  "owed": false,
  "ok": true,
  "result": null,
  "result_reason": null,
  "shards": null,
  "targets": [
    "//cmd/gc:gc_split_strict_test",
    "//internal/api:api_split_strict_test"
  ],
  "evidence_errors": null,
  "farm_test_seconds": null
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
  "head": "5fae13e18a6e990f63f1f4bdea4fac91cbfebc86",
  "merge": "da624d540bb3f59b0af4cd961ddd15d3b0ca3eeb",
  "prior": null,
  "delta": {},
  "changed_labels": [],
  "changed_label_count": 0,
  "tests": {},
  "phases": {},
  "plan_sha256": "1dedf00797e0316a9a495a874384205a0c40edc85322564766bb4298439acab8"
}
```

skip_justification: 685 events including subtests; 318 UNCHANGED sites and 190 printed reasons read in full. No diff-owned SKIP, no SHARED/HELPER hunks and no scripts-package SKIP. Only the image recipe and the two owned test bodies change; existing OS/filesystem/process/provider/tool/fixture/legacy guards are untouched. The official floor reran every environment-absence package; all14 commands exited0. Full individual reasons and source proof: /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/skip-audit.json; skip-all-sites.txt; owned-explain.txt; skip-review-complete.json.
owned_detail: /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/kept-test-evidence.txt

## Required CI closure

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.7XzALR 6ef35bae4953b4247561154f6198bc00d23d54f3 5fae13e18a6e990f63f1f4bdea4fac91cbfebc86 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Literal runner_policy.py command at PR event/quad341/empty FORCE_BLACKSMITH; rc0; /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/ci-runner-output.txt |
| changes | LOCAL-PASS | ci_required_triggers.py merge-tree closure rc0; /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/ci-required-closure.txt |
| windows-lane | LOCAL-PASS | All four literal Windows/nogo/Darwin build and test-compilation run blocks; rc0; /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/ci-windows-output.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Own native job Windows/amd64 CGO0 import closure98 dirs; changed image recipe not reached, changed scripts test package not selected. /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/windows-native-reach.json |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |

windows_reach: none; actual windows-lane-test Windows/amd64 CGO0 import closure98dirs reaches no changed non-test input; changed scripts test package not selected; /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/windows-native-reach.json.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Merge only after current-head CI / required and every deferred job succeed. Earlier draft CI is evidence for the reviewed source, not merge permission for a changed head.

## Load and environment evidence

c6: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
fast: GATE_STEP_RUN v1 verdict=wait class=local-heavy reason=not-bazel
fast: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=9.85 run_max_load=13.90 run_mean_load=11.96 run_readings=11 wait_first_load=9.85 wait_max_load=9.85 wait_mean_load=9.85 wait_readings=1 read_errors=0
c3: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.88 run_max_load=17.30 run_mean_load=14.42 run_readings=37 wait_first_load=13.88 wait_max_load=13.88 wait_mean_load=13.88 wait_readings=1 read_errors=0
image-security-red: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.32 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.32 wait_max_load=14.32 wait_mean_load=14.32 wait_readings=1 read_errors=0
ci-runner: LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.34 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.08 wait_max_load=15.08 wait_mean_load=14.71 wait_readings=2 read_errors=0
ci-windows: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.27 run_max_load=16.12 run_mean_load=15.37 run_readings=7 wait_first_load=13.27 wait_max_load=13.27 wait_mean_load=13.27 wait_readings=1 read_errors=0
draft-push: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.75 run_max_load=16.26 run_mean_load=14.39 run_readings=11 wait_first_load=14.75 wait_max_load=14.75 wait_mean_load=14.75 wait_readings=1 read_errors=0
Native-floor load fields appear verbatim in floor_topup.load; wait and run measurements are distinct. All load telemetry and logs are retained.
Runtime/ICU74/provenance/disk records: /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec/runtime-version.json; icu74.txt; test-mode.tsv; disk-floor.txt; gate-regime.txt. Existing rootless Podman was probed before the suite; wrapper pins bd1.4.0 from deps.env.

## Publication contract

Accepted ancestry IDs: ga-4k324mbp, ga-1wqwjc26; cascade=none; stack=none.
Mayor order gcg-30957569 authorized ONE exact-source draft. This record becomes its one subsequent receipt-only fast-forward commit. No builder branch is pushed. Runtime and actual image evidence belong to the pinned source/canonical tree, not an independently tested receipt-file tip.
The deployer publishes exact-head clearance before routing to mayor/MPR; it never merges. Work outcome remains blocked until a verified landing.
Original BEP/XML/raw per-job logs, native outputs, controls and scan artifacts retained under /home/jaword/projects/gc-management/.gc/artifacts/ga-4k324mbp-gate.t3cz8yec.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-4k324mbp.c3/evidence
