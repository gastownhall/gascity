# Release gate: deterministic Bash QUIT fixture (ga-2i63l1hi)

**Verdict:** **PASS**

Evaluated 2026-12-16T19:54:58Z. PR-open is cleared; MPR owns the merge. The PR's required aggregate and deferred native Windows job must be green on its exact head before merge.

- Reviewed source: 76c7c7628779d327e2e67af98ffce473f65b5971; build ga-drbed15d; review ga-9scxk2kd (explicit PASS at that exact source).
- Mode remote; repo gastownhall/gascity; target main; push remote fork.
- Pinned base 288739ac767d09658012a574ac68cda321f4597c; canonical clean scratch merge 23c2d6e9fa3e54f1619f801c35726b68ad1a05e3; scratch /var/tmp/gc-merge-validate.z5x8nynd.
- Packet /var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w; canonical execution /var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/execution.json; city evidence commit recorded before launch 1885fef129fffec19daadd9afb2c05c3efe9875c.

| # | Criterion | Evidence |
|---|---|---|
| 1 | Review PASS | PASS — reviewer ga-9scxk2kd explicitly binds to the Git-resolved reviewed source; no carryover or reviewer-added-test exception. |
| 2 | Acceptance criteria | PASS — one test-file change; prescribed body, constant and corrected comments; all assertions and production scripts unchanged; independent fixed-count Bash RED/GREEN and both trap mutations reproduced below. |
| 3 | Tests and required lanes | PASS — canonical full five-phase remote chain, native floor, owned by-name verification, skip-site proof, all fast lanes and complete CI-required accounting; native Windows runtime deferred below. |
| 4 | High-severity findings | PASS — reviewer has no unresolved HIGH/security/style blocker. |
| 5 | Clean tree | PASS — canonical validation tree clean after all checks; publication requires exact reviewed source plus only this report commit and clean status. Other scratch reports are preserved separately. |
| 6 | Merge and build/vet | PASS — clean merge against pinned origin/main; all 1,531 Bazel build/nogo targets passed remotely, 61.537 s, no fallback. |
| 7 | One theme | PASS — Bash QUIT teardown fixture reliability and its direct proof; one scripts test file, no independent feature. |

## Source, acceptance and merge state

merge_state: clean (origin/main@288739ac767d09658012a574ac68cda321f4597c)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: 288739ac767d09658012a574ac68cda321f4597c
gate_head: 76c7c7628779d327e2e67af98ffce473f65b5971
merge_head: 23c2d6e9fa3e54f1619f801c35726b68ad1a05e3

All incoming hex SHAs were resolved as commit objects. Preflight authenticated commit-to-PR lookup returned no PR. Official materialize_merge_tree created the scratch with commit hooks disabled; no source rebase, reset or conflict resolution. Source ancestry contains only the RED/GREEN commits citing ga-drbed15d; scope/cascade precheck passed with no stack or cascade. Publication repeats these guards. Origin push dry-run exited1, selecting the configured fork by the prescribed exit-status rule; it did not push.

```text
 scripts/harness_reap_test.go | 45 ++++++++++++++++++++++++++++++++------------
 1 file changed, 33 insertions(+), 12 deletions(-)
```

The fixture traps QUIT, starts the 300 s sleeper before publishing its PID, then starts a bounded 10 s hold and uses interruptible wait. The hold ends on trapped QUIT. quitHoldSeconds is referenced only in this owned test; the shared hunk is its declaration/comment, with no other user. Existing SigCgt/SigIgn, 20 s wait, job-group death-report/processGone and runner 131 assertions remain intact. Both subcases still share one body. Production harness-reap.sh and test-go-test-shard are byte-identical between reviewed source and canonical merge. RLIMIT_CORE's corrected comment distinguishes pipe core_pattern from a plain-file core.

C6 command, detached in the scratch: `gate-step-run.py --threshold 15 --max-wait 1800 --poll-interval 20 -- isolated-test-run.sh --bead ga-2i63l1hi -- bazel build --config=remote-exec --noremote_local_fallback //...`. It completed 29,029 build actions: 26,169 remote-cache, 2,850 internal, 10 remote. These are build actions, not suite test counts. Full log /var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w/c6-output.txt.

## Fast lane

Before any runtime suite: separate fresh views for pinned format, make lint (nogo remote-exec/no local fallback), shell policy guards plus check-hooks, make bazel-sync followed by git diff --exit-code, and pinned-base complexity zero growth. All returned 0. Fresh-tree/load/isolation/pinned-base receipts remain in fast-*.log. Full stdout/trailer /var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w/fast-output.txt.

Complexity is scored by rule(ii), not the raw baseline status: base and candidate raw reports both exit 2 and are byte-identical SHA256f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90; no row worsened. The pinned diff prints complexity: no threshold changes, with no deleted functions. Historical tracker ga-q7p6is is closed/no-op at the named exit of the landed zero-growth rule, explicitly retiring raw-status gating. Open condition searches found no active covering baseline tracker. No duplicate retired-condition tracker or waiver was minted.

known_red_precheck: proceed reason=fix-carrying (build ga-drbed15d is stamped gc.fixes_tracker=ga-2g2c6xnl).

- format: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.49 run_max_load=13.18 run_mean_load=12.20 run_readings=8 wait_first_load=13.49 wait_max_load=13.49 wait_mean_load=13.49 wait_readings=1 read_errors=0`
- policy: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.61 run_max_load=12.82 run_mean_load=12.82 run_readings=1 wait_first_load=11.61 wait_max_load=11.61 wait_mean_load=11.61 wait_readings=1 read_errors=0`
- drift: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.38 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.38 wait_max_load=12.38 wait_mean_load=12.38 wait_readings=1 read_errors=0`
- complexity: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.71 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.71 wait_max_load=12.71 wait_mean_load=12.71 wait_readings=1 read_errors=0`

## Independent local Bash acceptance proof

Scope focused, supplemental to the full canonical suite. Actual host /bin/sh resolves /usr/bin/bash, BASH_VERSION=5.3.9(1)-release. Farm /bin/sh is dash and the old fixture passes there, so the farm's green alone is not this behavioral proof. The four cases/counts were fixed in bead notes before launch: GREEN 20, RED 3, each production-trap mutation 1. All ran uncached local linux-sandbox Bazel actions via gascity-bazel-legs.sh, local-heavy admission, threshold 15 load gate, isolated-test-run.sh, each in its own disposable fresh view.

Common target/options: //scripts:scripts_test --config=fork-cache --test_filter='^TestGoTestShardTrapsQuitInsteadOfCoreDumping$' --test_sharding_strategy=disabled --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all --test_arg=-test.count=N --cache_test_results=no, plus a retained BEP file.

green: exit 0; actual by-name counts `{"PASS": 20, "FAIL": 0, "SKIP": 0, "PASS/job-group": 20, "FAIL/job-group": 0, "SKIP/job-group": 0, "PASS/runner": 20, "FAIL/runner": 0, "SKIP/runner": 0}`; artifacts `/var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w/bash-proof/green`; raw log SHA256 fa4063c855208a53ce72cca896046b73c1db594887941004de035b95e0f861d4.

red: exit 3; actual by-name counts `{"PASS": 0, "FAIL": 3, "SKIP": 0, "PASS/job-group": 0, "FAIL/job-group": 3, "SKIP/job-group": 0, "PASS/runner": 3, "FAIL/runner": 0, "SKIP/runner": 0}`; artifacts `/var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w/bash-proof/red`; raw log SHA256 514b1d98ae207e189cb3000e4b9cae014618d342ddbf33a513a331871bc00584.

job-trap-mutation: exit 3; actual by-name counts `{"PASS": 0, "FAIL": 1, "SKIP": 0, "PASS/job-group": 0, "FAIL/job-group": 1, "SKIP/job-group": 0, "PASS/runner": 1, "FAIL/runner": 0, "SKIP/runner": 0}`; artifacts `/var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w/bash-proof/job-trap-mutation`; raw log SHA256 26ddde6c84ba0ba912c4f03b66d6b6845cb5ac87d77ab52cc76381e62a0ae8b2.

runner-trap-mutation: exit 3; actual by-name counts `{"PASS": 0, "FAIL": 1, "SKIP": 0, "PASS/job-group": 1, "FAIL/job-group": 0, "SKIP/job-group": 0, "PASS/runner": 0, "FAIL/runner": 1, "SKIP/runner": 0}`; artifacts `/var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w/bash-proof/runner-trap-mutation`; raw log SHA256 861c2348f0a6fbd0564acb33500c3c5ee052a475c6cfab7f36a36ce1760abc4d.

- green: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.20 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.20 wait_max_load=12.20 wait_mean_load=12.20 wait_readings=2 read_errors=0 prewait_s=0`
- red: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.60 run_max_load=14.39 run_mean_load=14.16 run_readings=2 wait_first_load=13.60 wait_max_load=13.60 wait_mean_load=13.60 wait_readings=2 read_errors=0 prewait_s=0`
- job-trap-mutation: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.42 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.52 wait_max_load=13.52 wait_mean_load=13.47 wait_readings=2 read_errors=0 prewait_s=0`
- runner-trap-mutation: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.98 run_max_load=14.19 run_mean_load=14.19 run_readings=1 wait_first_load=13.98 wait_max_load=13.98 wait_mean_load=13.98 wait_readings=2 read_errors=0 prewait_s=0`

RED used the exact fixture file from resolved parent 27f73f5c09cfb8c62029023faf274889421ae013; all 3 job-group failures are runner did not exit within 20 s, while runner passes. Removing only the job-leader QUIT trap produces the matching SigCgt bit 0x4-clear failure; removing only the runner trap produces only its 20 s timeout. These are expected negative controls, never included as canonical suite failures. No production mutation survived cleanup.

The first auxiliary reader missed raw Go SYN 0x16 markers and stopped after the successful GREEN action. Corrected only the derived projection/counts, retaining original raw log/XML/BEP and original reader receipt. The GREEN action was not rerun; a new detached driver ran only the remaining three planned cases. All four receipts have the actual strategy/cache/attempt and artifact SHA256s. The official raw-log projection convention strips only SYN 0x16. ICU74 loader proof before the first local call:

```text
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```

## Criterion 3 full suite

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.z5x8nynd --base 288739ac767d09658012a574ac68cda321f4597c --bead-json /var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w/bead-c3.json --owned /var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
waiver_ref: none
ci_lane_run: n/a (no CI configuration changed)
platform_lane_log: n/a (no Windows-tagged owned test)
failure_attribution: none (no canonical suite test failed)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/logs

The full unit, acceptance, integration-packages, full integration minus latency, and isolated latency phases forced fresh execution/no remote-local fallback. BEP verifies strategy remote, both cache flags false, attempt 1, start within phase window and terminal verdict per result. Native floor is a required supplement, never a stitched replacement suite. The local Bash proof is separate acceptance evidence.

| Phase | Results | Remote executed | Cache credited | Retried | Window valid |
|---|---:|---:|---:|---:|---|
| unit | 452 | 452 | 0 | 0 | True |
| acceptance | 26 | 26 | 0 | 0 | True |
| integration-packages | 97 | 97 | 0 | 0 | True |
| integration-full | 17 | 17 | 0 | 0 | True |
| integration-latency | 1 | 1 | 0 | 0 | True |

Canonical lane-aware reader independently read 607 retained logs (535 with Go result lines); the other logs are non-Go checks or compile/runner evidence. Counts are top-level result lines summed per job, not distinct test names.

Canonical reader:

```text
{
  "PASS": 167216,
  "FAIL": 0,
  "SKIP": 630
}
diff_tests_executed:
  TestGoTestShardTrapsQuitInsteadOfCoreDumping PASS (unit-b0c13e82fd961ff4f637.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
```

Full additive recorder fields:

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
    "free_gib": 50.25480270385742,
    "waited_seconds": 0.001,
    "cap": 2
  },
  "farm_test_seconds": 13236.51,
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
        "farm_test_seconds": 75.108,
        "evidence_errors": [],
        "probe": [
          "GATE_FARM_PROBE waiting waited=0s load1=58.16 load5=56.77 load15=26.29 cpus=32 threshold=50 max_wait=600s",
          "GATE_FARM_PROBE verdict=clear waited=10s load1=49.22 load5=54.90 load15=26.00 cpus=32 threshold=50 max_wait=600s",
          "GATE_FARM_PROBE window readings=8 max_load1=49.22 over_threshold=0 threshold=50"
        ],
        "test": [
          "stores: city proxied-server, rig proxied-server; cpus 32; loadavg 36.49 51.39 25.61 8/957 40580"
        ],
        "window": {
          "readings": 8,
          "max_load1": "49.22",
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
  },
  "delta_gate": {
    "mode": "shadow",
    "decision": "full",
    "reason": "not-gate-pr",
    "detail": "no PR record (pr.json)",
    "applied": false,
    "base": "288739ac767d09658012a574ac68cda321f4597c",
    "head": "76c7c7628779d327e2e67af98ffce473f65b5971",
    "merge": "23c2d6e9fa3e54f1619f801c35726b68ad1a05e3",
    "prior": null,
    "delta": {},
    "changed_labels": [],
    "changed_label_count": 0,
    "tests": {},
    "phases": {},
    "plan_sha256": "a1df5c8e331ede3de2e9c115a1576c3e48db13b98c2118b6bbf38837fc2e30ce"
  },
  "skip_inventory": {
    "counts_by_reason_class": {
      "other": 511,
      "environment-absence": 103
    },
    "top_level_counts_by_reason_class": {
      "other": 252,
      "environment-absence": 56
    },
    "records": 614,
    "retained": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/skip-inventory.json"
  },
  "floor_topup": {
    "complete": true,
    "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs",
    "load": {
      "threshold": 15,
      "waited_seconds": 0,
      "wait_timed_out": 0,
      "run_start_load": 10.45,
      "run_max_load": 13.29,
      "run_mean_load": 12.06,
      "run_readings": 7,
      "wait_first_load": 10.45,
      "wait_max_load": 10.45,
      "wait_mean_load": 10.45,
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
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-0.log",
        "exit_code": 0,
        "tests_count": 14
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
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-1.log",
        "exit_code": 0,
        "tests_count": 2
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
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-2.log",
        "exit_code": 0,
        "tests_count": 3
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
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-3.log",
        "exit_code": 0,
        "tests_count": 1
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
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-4.log",
        "exit_code": 0,
        "tests_count": 1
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
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-5.log",
        "exit_code": 0,
        "tests_count": 3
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
          "^(TestActivityLive|TestHerdrConformance|TestProviderLive|TestProviderLiveClaudeKindPath|TestProviderLiveOccupantSwapKeepsLiveness|TestSessionEventsLive|TestShellIsolationLiveHerdr)$",
          "./internal/runtime/herdr"
        ],
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-6.log",
        "exit_code": 0,
        "tests_count": 7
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
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-7.log",
        "exit_code": 0,
        "tests_count": 1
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
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-8.log",
        "exit_code": 0,
        "tests_count": 4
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
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-9.log",
        "exit_code": 0,
        "tests_count": 3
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
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-10.log",
        "exit_code": 0,
        "tests_count": 1
      },
      {
        "check": "fsys-darwin-compile",
        "command": [
          "make",
          "test-fsys-darwin-compile"
        ],
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-11.log",
        "exit_code": 0,
        "tests_count": 0
      },
      {
        "check": "push-gate-lock-selftest",
        "command": [
          "bash",
          "scripts/test-push-gate-lock.sh"
        ],
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-12.log",
        "exit_code": 0,
        "tests_count": 0
      },
      {
        "check": "local-concurrency-selftest",
        "command": [
          "bash",
          "scripts/test-local-concurrency.sh"
        ],
        "log": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-logs/floor-13.log",
        "exit_code": 0,
        "tests_count": 0
      }
    ],
    "retained": "/var/tmp/gc-heavy-gate/runs/ga-2i63l1hi.c3/evidence/remote/floor-topup.json"
  }
}
```

All non-owned SKIP sites/reasons are retained in skip-inventory.json and floor-skip-reasons.json. DOT site proofs at the actual canonical merge report every site UNCHANGED; unresolved sites 0. Test-binary import metadata under unit/integration/acceptance tags places the sole shared test declaration only in scripts' test binary; no other skipped package can reach it. The declaration's only use is the owned test, which PASSed. BASE comparison plan empty: no skipped neighbor/helper reached in scripts. Native floor skip sites also unchanged; no diff-owned SKIP/FAIL/MISSING is excused. Logs, raw artifacts, proofs and derived summaries are retained, not deleted.

## CI-required closure

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.z5x8nynd 288739ac767d09658012a574ac68cda321f4597c 76c7c7628779d327e2e67af98ffce473f65b5971 fork; merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

| Job | Status | Reason | Evidence |
|---|---|---|---|
| runner-policy | LOCAL-PASS |  | Actual EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= runner_policy.py command, exit0; /var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w/ci-required/runner-policy.log |
| changes | LOCAL-PASS |  | Closure/path-filter tool exit0; /var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w/ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED |  | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED |  | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS |  | All four actual workflow run steps exit0, isolated fresh canonical view; /var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w/ci-required/windows-lane.log |
| windows-lane-test | DEFERRED-TO-PR-CI | non-linux-runner | blacksmith-4vcpu-windows-2025 native runtime; conservative actual job test-binary reach empty; /var/tmp/gc-gate-ga-2i63l1hi-q3dbl_5w/ci-required/windows-native-reach.json |

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
windows_reach: credential-provider-windows not triggered; native Windows job reach []
not_covered: none
host_gaps: none

The native Windows job's runs-on expression was followed to runner-policy's actual runner_windows output before applying the non-Linux deferral. This job's own checked allowlists/selector/herdr test-binary closures were computed under Windows default/integration tags; the changed Unix-only fixture is outside them. Other required jobs not triggered retain the tool's own rows. Cross-compile is a separate Linux job and ran all four actual workflow steps serially in a detached fresh view, with zero exits:

Build every package for Windows: exit 0; actual working directory /var/tmp/gc-fresh-tree.dtV3BV.

```sh
GOOS=windows go build ./...
```

Compile every package's tests for Windows: exit 0; actual working directory /var/tmp/gc-fresh-tree.dtV3BV.

```sh
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

Build the nogo analyzers and their tests for Windows: exit 0; actual working directory /var/tmp/gc-fresh-tree.dtV3BV/tools/nogo.

```sh
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
```

Build every package and its tests for macOS: exit 0; actual working directory /var/tmp/gc-fresh-tree.dtV3BV.

```sh
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

No native macOS runtime proof is claimed; Darwin compilation is the actual cross-compile job's evidence. The PR's CI, including the deferred Windows runtime job, must finish green on the exact published head before merge. This report alone authorizes PR-open only.
