# Managed Dolt recovery: reviewed source and prepublication evidence

**Prepublication checks:** **PASS** (terminal local/farm evidence only).

**Verdict:** **PASS**

Publication gate PASS; deploy clearance remains withheld until the exact-new-head native macOS evidence below is recorded.

Authenticated publication checks passed after mayor restoration notice gcg-61687809. This record authorizes the guarded same-PR publication that starts native macOS validation; it is not deploy clearance or merge approval. The named macOS RUN/PASS and silent complete cmd/gc shard leak guard remain required at the exact published head, recorded on the deploy bead after publication so that recording proof does not move the tested head. No success status or merge-request is authorized before that proof.

- Bead: ga-6la1behc; reviewed source: `8629666d431271f8d41c259432439935a3236505`.
- Review: ga-c7q2ek5c PASS for the preceding reviewed range, followed by ga-du3mzm7h CLOSED/PASS for the single delta from `2f6c6a8fdd7157331a98516c1e3f60f456094fbb` to this exact source; the deploy bead explicitly binds both. No source rebase or branch-tip substitution.
- DEPLOY_MODE: remote; PUSH_REMOTE: origin (needs Mac); BASE_REF: origin/main.
- gate_base: `2e721f61996b6f30e00253e60bf3b8ee4a4d54da`; gate_head: `8629666d431271f8d41c259432439935a3236505`.
- merge_state: clean (origin/main@2e721f61996b6f30e00253e60bf3b8ee4a4d54da; files: none).
- gate_base_kind: current-tip; merge_validation: merge-time authority rechecks the exact PR head and merged result; deployer never merges.
- Pinned validation merge: `ff605e6ebfcd264b7ce5449a1bcd67880e49c31c`; tree: `339a074f3a8a5fb9b4d0ecbdd85be6b48445116e`.
- Scratch: `/var/tmp/gc-merge-validate.ga-6la1behc.5tDqZc`; source repository: `/home/jaword/projects/gc-management/.gc/worktrees/gascity/deployer`.
- Publication binding: existing PR https://github.com/gastownhall/gascity/pull/10434, origin branch `deploy/ga-3mxey8jo-gate`, expected prior public head `5732aab85c9416506b2299219bf3dc92e5053db9`; mayor grant gcg-59887617 extends the same-PR binding to this source. Builder branch is provenance only.
- Evidence updated: 2026-12-30T21:33:48.563569+00:00.

## Seven release criteria: completed checks and remaining publication seam

| # | Criterion | Evidence |
|---|---|---|
| 1 | PASS: review present | Exact source resolves in git; delta review ga-du3mzm7h PASS is bound to ga-6la1behc atop ga-c7q2ek5c's reviewed range. |
| 2 | PASS for prepublication code/Linux evidence; native Mac owed before clearance | Actual provider-health/private frozen Dolt, separate processes/cooldown, typed deferral/retry, slow first-health retention, inconclusive ownership inspection and controls passed by name; the native-Mac acceptance below remains an explicit post-push requirement. |
| 3 | PASS: complete canonical C3 and required-CI prepublication accounting | Full-suite rc0, 177728 PASS / 0 FAIL / 637 SKIP; all56 diff-owned tests verified; fresh remote five phases, split-strict30, native floor14, final strict SKIP account, and six CI leaf statuses below. |
| 4 | PASS: recorded review findings; live engagement check at publication | No unresolved HIGH findings in the pinned review records. New PR objections/commits cannot be assumed absent: read state/comments/reviews immediately before push; stop for another push or objection. |
| 5 | PASS: gated validation tree clean | Independently checked git status --porcelain empty in the pinned merge scratch. The eventual isolated publish branch and record commit must pass the standard safe-target, reviewed-SHA, record-fit and publish guards. |
| 6 | PASS: merge state/build/nogo/vet | Clean pinned merge; bazel build --config=remote-exec --noremote_local_fallback //... rc0, receipt `/var/tmp/gc-gate-ga-6la1behc.dt5lld17/independent-c6.output`; scratch materialized with git hooks disabled. |
| 7 | PASS: one feature theme | Net base-to-validation-merge diff:34 files. Managed Dolt unresponsive recovery, its provider/retry/ownership/locking boundary, configuration/schema/docs and private regressions/resource registration. Existing two release-gate records are bookkeeping; no unrelated feature or internal .claude path. |

## Acceptance evidence

| Required behavior | Independently exercised evidence |
|---|---|
| A slow SQL check must not stop a live owned listener | TestBeadsHealthProcessesKeepFrozenManagedDolt: starts a private real managed Dolt, verifies its config/PID identity, freezes only that owned process, runs the actual built gc beads health in separate OS processes, checks same identity, no journaled stop, truthful deferral and reason/elapsed/window/caller. PASS in current integration-packages log. |
| State survives the next health process; concurrency/reset remain bounded | The same real test verifies second-process cooldown and a third-process check after cooldown; TestHealthBeadsProviderCooldownSpansProcesses, reservation concurrency/reset and success-clears-streak controls all PASS. |
| Deferred recovery permits bounded bd retry without hiding failures | TestBdRetryAfterDeferredManagedDoltRecovery PASS with retry_succeeds, retry_failure_stays_visible and recovery_failure_is_not_retried controls. The production shell provider returns the typed deferred exit; server identity remains alive. |
| A just-started live server survives an inconclusive first probe | TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess and TestRecoverManagedDoltKeepsReplacementWhoseFirstHealthCheckIsInconclusive PASS; genuine refusal cleanup controls also PASS. |
| Unknown process-holder/lsof inspection is not evidence of disappearance | TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown PASS on Linux, including injected no-kernel-table lsof timeout; native Mac execution is required below. TestHoldRefusingDoltTestPortRefusesAndStaysTaken and owned-refusing-server recovery controls PASS. |
| Configuration/default180s/zero compatibility, identity histories, bounded locks and truthful diagnostics | All56 diff-owned tests PASS by name, including configuration parsing/resolution, lifecycle lock, history/journal failure, rebound/lock-wait measured reset, window consumption and provider-owned scope refusal. |
| Current-main APIs and generated resources remain coherent | C6 build/nogo/vet, full C3, format/policy checks and make bazel-sync followed by git diff --exit-code all PASS on the clean merge. No complexity-baseline change, no policy-threshold waiver. |
| Required review, private regression coverage and publication authority | Reviews are bound to exact source; private tests read above, split-strict30 and native floor complete. Existing-PR publication authority is mayor's binding; contributor replies stay with mayor. Native-Mac and live PR checks remain before clearance. |

## Criterion 3: command, execution and integrity

```text
env GC_GATE_LATENCY_ATTEMPTS=5 GC_GATE_REMOTE_ENABLED=1 LOAD_GATE_MAX_WAIT=60 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-6la1behc GC_GATE_DELTA=off GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-6la1behc.5tDqZc --base 2e721f61996b6f30e00253e60bf3b8ee4a4d54da --bead-json /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence
```

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"PASS": 177728, "FAIL": 0, "SKIP": 637}
tests_green: true
3a_failure_attribution: none
3b_fast_lane: format, make lint, and make bazel-sync plus git diff --exit-code all rc0 before C3; fresh independent views
3c_ci_config_diff: none in net merge diff
fallback_reason: none
heavy_mode: none (classifier receipt `/var/tmp/gc-gate-ga-6la1behc.dt5lld17/heavy-classify.txt`)
waiver_ref: none (GasCity has no waiver path)
attributed_failures: none
criterion3_valid: true
farm_test_seconds: 17441.724
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs
floor_test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs
test_exec_bep: /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/<phase>.bep.json; split lane /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/split-strict
execution_receipt: /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/execution.json
independent_phase_proof: /var/tmp/gc-gate-ga-6la1behc.dt5lld17/round3-five-phases-independent.json

The canonical runner selected the complete unit/acceptance/integration-packages/integration-full/latency chain; no hand-picked replacement suite or phase stitching. Each phase forced --nocache_test_results and --noremote_local_fallback. Every BEP result was remote, attempt1, uncached, with start inside its phase window and a terminal verdict. Native floor results are separate required top-ups, not credited as remote execution.

| Phase | Fresh remote result count | Cached local/remote | Retried/other strategy | Window |
|---|---:|---|---|---|
| unit | 454 | 0/0 | 0/0 | valid |
| acceptance | 26 | 0/0 | 0/0 | valid |
| integration-packages | 96 | 0/0 | 0/0 | valid |
| integration-full | 17 | 0/0 | 0/0 | valid |
| integration-latency | 1 | 0/0 | 0/0 | valid |

rbe_state:
```json
{
  "rc_marker_present": true,
  "kill_switch_absent": true,
  "cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT",
  "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021",
  "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"
}
```
admission:
```json
{
  "class": "remote",
  "floor_gib": 25.0,
  "free_gib": 340.4016227722168,
  "waited_seconds": 0.001,
  "cap": 2
}
```

split_strict: PASS, 30 shards across cmd/gc:gc_split_strict_test and internal/api:api_split_strict_test; owed because cmd/gc/BUILD.bazel is changed. Workflow verdict step rc0; no evidence errors.
owned_topup: [] (no missing diff-owned test).
floor_topup: PASS; all14 jobs exit0; remote admission released before the local floor.

| Native floor step | Exit | Retained log |
|---|---:|---|
| cmd/gc | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-0.log` |
| examples/gastown | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-1.log` |
| internal/beads | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-2.log` |
| internal/beads/beadstest | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-3.log` |
| internal/beads/exec | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-4.log` |
| internal/doctor | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-5.log` |
| internal/runtime/herdr | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-6.log` |
| internal/runtime/runtimetest | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-7.log` |
| internal/runtime/tmux | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-8.log` |
| test/acceptance/helpers | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-9.log` |
| test/integration | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-10.log` |
| Darwin compile | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-11.log` |
| push-gate lock self-test | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-12.log` |
| local concurrency self-test | 0 | `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/floor-logs/floor-13.log` |

latency_leg:
```json
{
  "complete": true,
  "phase": "integration-latency",
  "tests": [
    "TestGcBdLatencyBudget",
    "TestGcSeatHookLatencyBudget"
  ],
  "attempts_allowed": 5,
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
      "farm_test_seconds": 81.095,
      "evidence_errors": [],
      "probe": [
        "GATE_FARM_PROBE waiting waited=0s load1=94.36 load5=85.47 load15=52.10 cpus=32 threshold=50 max_wait=600s",
        "GATE_FARM_PROBE verdict=clear waited=40s load1=48.39 load5=74.76 load15=49.90 cpus=32 threshold=50 max_wait=600s",
        "GATE_FARM_PROBE window readings=6 max_load1=48.39 over_threshold=0 threshold=50"
      ],
      "test": [
        "stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.95 69.01 48.66 8/926 39620"
      ],
      "window": {
        "readings": 6,
        "max_load1": "48.39",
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

## Load and environment evidence

LOAD_GATE_MAX_WAIT=60 and CPUWeight100 (mayor gcg-59887617) held for this continuation. Rootless podman socket was probed before C3; private pinned-bd namespace used by test commands; live control helpers used the fleet bd outside that wrapper. No workload on /mnt/fast. Bounded CI load waits that expire are recorded, not silently omitted.

```text
c6: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.54 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.54 wait_max_load=13.54 wait_mean_load=13.54 wait_readings=2 read_errors=0 prewait_s=0
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.67 run_max_load=13.57 run_mean_load=13.57 run_readings=1 wait_first_load=13.67 wait_max_load=13.67 wait_mean_load=13.67 wait_readings=2 read_errors=0 prewait_s=0
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.03 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.03 wait_max_load=13.03 wait_mean_load=13.03 wait_readings=2 read_errors=0 prewait_s=0
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.87 run_max_load=36.32 run_mean_load=28.25 run_readings=12 wait_first_load=14.87 wait_max_load=14.87 wait_mean_load=14.87 wait_readings=2 read_errors=0 prewait_s=0
windows-reach-vet: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=1 run_start_load=36.09 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=36.65 wait_max_load=36.82 wait_mean_load=36.41 wait_readings=4 read_errors=0 prewait_s=60
pack-gate: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=1 run_start_load=40.23 run_max_load=44.98 run_mean_load=41.69 run_readings=6 wait_first_load=39.56 wait_max_load=43.92 wait_mean_load=41.55 wait_readings=4 read_errors=0 prewait_s=60
C3 wrapper: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=19.27 run_max_load=33.03 run_mean_load=18.55 run_readings=52 wait_first_load=19.27 wait_max_load=19.27 wait_mean_load=19.27 wait_readings=1 read_errors=0
```

floor_topup.load:
```json
{
  "threshold": 15,
  "waited_seconds": 0,
  "wait_timed_out": 0,
  "run_start_load": 13.62,
  "run_max_load": 29.79,
  "run_mean_load": 22.56,
  "run_readings": 11,
  "wait_first_load": 13.62,
  "wait_max_load": 13.62,
  "wait_mean_load": 13.62,
  "wait_readings": 1,
  "read_errors": 0
}
```

The local floor began at load13.62 without waiting; max29.79, mean22.56,11 readings. Its wrappers retain actual load separately from remote farm load. Pack-gate waited60s and timed out, then ran at start40.23/max44.98/mean41.69,6 readings, as the ordinary bounded-wait rule permits; its own commands returned0. No failure attribution is used.

## Strict SKIP accounting

skip_inventory: `/var/tmp/gc-gate-ga-6la1behc.dt5lld17/proof/skip-audit-r3/inventory-final.json` (SHA256 172de7d7a4865c8fd664840de206878498db2b620f2262d41231c3db24944129). Canonical counts above are from the canonical reader, not a sum of repeated raw diagnostics. The independent audit scans638 retained logs including split/floor and accounts for902 raw SKIP events:381 unchanged source guard/function with no changed helper in reach,505 same-name/same-reason fresh pinned-BASE comparisons,16 diff-owned lane-guard events with exact same-gate process-lane PASS. Unresolved0. Changed test helpers are confined to the unimportable cmd/gc main package; each other package's source site and guard reach are recorded, not inferred from the tally.

Fresh BASE is `2e721f61996b6f30e00253e60bf3b8ee4a4d54da`. Unit/process/split comparisons each ran their actual matching lane/environment; native BASE command exactly matches the current HEAD floor command (`/var/tmp/gc-gate-ga-6la1behc.dt5lld17/native-base-command-match.json`). Base.rc and compare.rc are0 for all four. The unit BASE actually printed the common skip words for TestStopManagedDoltRefusesSIGKILLWhileLockHeld, TestStopManagedDoltWaitsForLockReleaseAfterExit and TestTerminateManagedDoltPIDRefusesSIGKILLWhileLockHeld; receipt `/var/tmp/gc-gate-ga-6la1behc.dt5lld17/proof/base-comparisons-r3/unit/three-base-guard-proof.json`. New tests are never described as pre-existing.

| Comparison | Raw judged SKIPs | Pre-existing | Diff-owned passed elsewhere | New/reason changed/not judged |
|---|---:|---:|---:|---|
| unit |208|200|8|0/0/0|
| integration-packages |73|73|0|0/0/0|
| split-strict |204|196|8|0/0/0|
| native floor cmd/gc |36|36|0|0/0/0|

Full comparison rows/log paths/site proofs: `/var/tmp/gc-gate-ga-6la1behc.dt5lld17/proof/base-comparisons-r3/<phase>/compare.output`, `/var/tmp/gc-gate-ga-6la1behc.dt5lld17/proof/native-floor-base-r3/compare.output`, and the final per-event inventory. Required verbatim computed-exception notes, summaries and exact PASS lines follow.

```text
unit:
COMPARE-NOTE 8 diff-owned SKIP(s) read as passed elsewhere, not as pre-existing: each is the lane's own guard (the words "spawns real processes; run via make test-cmd-gc-process"; "spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for f…", which a test the diff does not own SKIPs with in the base run) and its exact name printed --- PASS in another job of the same gate run: TestRecoverManagedDoltProcess_LockWaitKeepClearsStreakAfterHolderReleases (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-9326181a736eb30b71ca.log), TestBeadsHealthProcessesKeepFrozenManagedDolt (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-cb110414c557c0928e82.log), TestBdRetryAfterDeferredManagedDoltRecovery (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-bc482d2ae768251ad47f.log), TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=true (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-12697e2ea0d32c278115.log), TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=false (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-12697e2ea0d32c278115.log), TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-75f7330b9b673df65e4f.log), TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-c2ab4e7d4735e1bd66a7.log), TestRecoverManagedDoltStillRecoversOwnedServerThatRefusesConnections (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-509ef0a6cd81866833cc.log).  This is not a waiver: copy this line and the PASS line into the gate record.  A test name carries no package, and a PASS in another job shows that the test ran and passed where its environment exists, not how it behaves under this lane's own mode
unit:
COMPARE-SUMMARY head_skips=208 judged=208 pre-existing=200 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=8 no-reason=0 not-judged=0  => ALL PRE-EXISTING OR PASSED ELSEWHERE
integration-packages:
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a04, head rbe-a01)
integration-packages:
COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
split-strict:
COMPARE-NOTE 8 diff-owned SKIP(s) read as passed elsewhere, not as pre-existing: each is the lane's own guard (the words "spawns real processes; run via make test-cmd-gc-process"; "spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for f…", which a test the diff does not own SKIPs with in the base run) and its exact name printed --- PASS in another job of the same gate run: TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-75f7330b9b673df65e4f.log), TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-c2ab4e7d4735e1bd66a7.log), TestRecoverManagedDoltStillRecoversOwnedServerThatRefusesConnections (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-509ef0a6cd81866833cc.log), TestBeadsHealthProcessesKeepFrozenManagedDolt (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-cb110414c557c0928e82.log), TestRecoverManagedDoltProcess_LockWaitKeepClearsStreakAfterHolderReleases (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-9326181a736eb30b71ca.log), TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=true (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-12697e2ea0d32c278115.log), TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=false (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-12697e2ea0d32c278115.log), TestBdRetryAfterDeferredManagedDoltRecovery (--- PASS in /var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-bc482d2ae768251ad47f.log).  This is not a waiver: copy this line and the PASS line into the gate record.  A test name carries no package, and a PASS in another job shows that the test ran and passed where its environment exists, not how it behaves under this lane's own mode
split-strict:
COMPARE-SUMMARY head_skips=204 judged=204 pre-existing=196 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=8 no-reason=0 not-judged=0  => ALL PRE-EXISTING OR PASSED ELSEWHERE
floor:
COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-9326181a736eb30b71ca.log
--- PASS: TestRecoverManagedDoltProcess_LockWaitKeepClearsStreakAfterHolderReleases (1.53s)
/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-cb110414c557c0928e82.log
--- PASS: TestBeadsHealthProcessesKeepFrozenManagedDolt (47.57s)
/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-bc482d2ae768251ad47f.log
--- PASS: TestBdRetryAfterDeferredManagedDoltRecovery (16.52s)
/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-12697e2ea0d32c278115.log
--- PASS: TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=true (1.33s)
/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-12697e2ea0d32c278115.log
--- PASS: TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=false (2.33s)
/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-75f7330b9b673df65e4f.log
--- PASS: TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess (10.84s)
/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-c2ab4e7d4735e1bd66a7.log
--- PASS: TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown (18.85s)
/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs/integration-packages-509ef0a6cd81866833cc.log
--- PASS: TestRecoverManagedDoltStillRecoversOwnedServerThatRefusesConnections (0.55s)
```

diff_tests_executed:
```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220/evidence/remote/logs logs=608 logs_with_results=534
test_counts: PASS=177728 FAIL=0 SKIP=637
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+62 more)
diff_tests_executed:
  TestAcquireManagedDoltLifecycleLockContext PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-88978a3e14c9f0ace1ab.log)
  TestBdRetryAfterDeferredManagedDoltRecovery PASS (integration-packages-bc482d2ae768251ad47f.log; also SKIP: TestBdRetryAfterDeferredManagedDoltRecovery in unit-5f5a383363926044dfbf.log (PASS in another job))
  skip_reason: TestBdRetryAfterDeferredManagedDoltRecovery (unit-5f5a383363926044dfbf.log): dolt_recover_slow_probe_test.go:634: spawns real processes; run via make test-cmd-gc-process
  TestBeadsHealthProcessesKeepFrozenManagedDolt PASS (integration-packages-cb110414c557c0928e82.log; also SKIP: TestBeadsHealthProcessesKeepFrozenManagedDolt in unit-3c81fb4cd7a9082c6489.log (PASS in another job))
  skip_reason: TestBeadsHealthProcessesKeepFrozenManagedDolt (unit-3c81fb4cd7a9082c6489.log): dolt_recover_slow_probe_test.go:502: spawns real processes; run via make test-cmd-gc-process
  TestGcBeadsBdRecoverHelperDeferralPreservesStderrWithoutShellFallback PASS (integration-packages-12697e2ea0d32c278115.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestHealthBeadsProviderAllowsRecoverAfterCooldown PASS (integration-packages-830685c60d0c2dd88567.log, unit-912ab643330b35bd0b6b.log)
  TestHealthBeadsProviderBacksOffSecondRecoverWithinCooldown PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-f93a0ca96ccc61d0cae9.log)
  TestHealthBeadsProviderCooldownHelperProcess PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-27b23e708b477fce4dad.log)
  TestHealthBeadsProviderCooldownHoldsAConcurrentReservationAheadOfNow PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-1ab526405ace21879f85.log)
  TestHealthBeadsProviderCooldownResetsAReservationAheadOfNow PASS (integration-packages-509ef0a6cd81866833cc.log, unit-423c6a0da1986b90e9a7.log)
  TestHealthBeadsProviderCooldownSpansProcesses PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-637c74c578a2b17fc654.log)
  TestHealthBeadsProviderHistoryFaultFallsBackToProcessCooldown PASS (integration-packages-75f7330b9b673df65e4f.log, unit-fd986cf5bab8709b8d45.log)
  TestHealthBeadsProviderInsideCooldownSkipsTheLifecycleLock PASS (integration-packages-cb110414c557c0928e82.log, unit-752a0bf25b15b465517a.log)
  TestHealthBeadsProviderLifecycleLockWaitHonorsContext PASS (integration-packages-bc482d2ae768251ad47f.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestHealthBeadsProviderRecoverTagsTheCaller PASS (integration-packages-509ef0a6cd81866833cc.log, unit-263adabefbd9bcdb5787.log)
  TestHealthBeadsProviderReportsABusyLifecycleLockAsInFlight PASS (integration-packages-18745ddf7d62465654f5.log, unit-abd97d2cb9b450225d57.log)
  TestHealthBeadsProviderReturnsDataReadFailureWithoutRecover PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-637c74c578a2b17fc654.log)
  TestHealthBeadsProviderSkipsRecoverWhenBreakerOpen PASS (integration-packages-18745ddf7d62465654f5.log, unit-fd5e3580c03ca31d577c.log)
  TestHealthBeadsProviderSuccessClearsUnresponsiveStreak PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-f93a0ca96ccc61d0cae9.log)
  TestHoldRefusingDoltTestPortRefusesAndStaysTaken PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-1ab526405ace21879f85.log)
  TestManagedDoltLiveListenerIdentity PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestManagedDoltRecoveryState_HealthyResetBoundsLockWaitAndKeepsStreak PASS (integration-packages-b72a67a2f9444af705e3.log, unit-7b779dc61ead4a4b202b.log)
  TestManagedDoltRecoveryState_HealthyResetReportsWriteFailure PASS (integration-packages-e5330b8c981927473156.log, unit-fd5e3580c03ca31d577c.log)
  TestManagedDoltRecoveryState_InaccessibleHistoryReturnsErrorWithoutStopping PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-2ef13e1b6898c5544764.log)
  TestManagedDoltRecoveryState_InvalidHistoryNeverAuthorizesRestart PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-4d20b3d28497f844aa39.log)
  TestManagedDoltRecoveryState_ResolvesUnresponsiveWindowFromCityConfig PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-cd6930bb0d0da8646500.log)
  TestRecoverManagedBDCommandTagsTheCaller PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-7b779dc61ead4a4b202b.log)
  TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown PASS (integration-packages-c2ab4e7d4735e1bd66a7.log; also SKIP: TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown in unit-d9e667428f972d067bd3.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown (unit-d9e667428f972d067bd3.log): dolt_recover_slow_probe_test.go:215: spawns real processes; run via make test-cmd-gc-process
  TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess PASS (integration-packages-75f7330b9b673df65e4f.log; also SKIP: TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess in unit-abd97d2cb9b450225d57.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess (unit-abd97d2cb9b450225d57.log): dolt_recover_slow_probe_test.go:391: spawns real processes; run via make test-cmd-gc-process
  TestRecoverManagedDoltKeepsReplacementWhoseFirstHealthCheckIsInconclusive PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-752a0bf25b15b465517a.log)
  TestRecoverManagedDoltProcess_LockWaitKeepClearsStreakAfterHolderReleases PASS (integration-packages-9326181a736eb30b71ca.log; also SKIP: TestRecoverManagedDoltProcess_LockWaitKeepClearsStreakAfterHolderReleases in unit-088cc38d26d094729229.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltProcess_LockWaitKeepClearsStreakAfterHolderReleases (unit-088cc38d26d094729229.log): dolt_recover_unresponsive_reset_test.go:487: spawns real processes; run via make test-cmd-gc-process
  TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured PASS (integration-packages-12697e2ea0d32c278115.log, unit-912ab643330b35bd0b6b.log; also SKIP: TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=false in unit-912ab643330b35bd0b6b.log; TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=true in unit-912ab643330b35bd0b6b.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=false (unit-912ab643330b35bd0b6b.log): dolt_recover_unresponsive_reset_test.go:408: spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for full coverage
  skip_reason: TestRecoverManagedDoltProcess_ReboundReuseClearsStreakOnlyWhenMeasured/measured=true (unit-912ab643330b35bd0b6b.log): dolt_recover_unresponsive_reset_test.go:408: spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for full coverage
  TestRecoverManagedDoltStillCleansUpReplacementThatIsNotRetainable PASS (integration-packages-568812e4d525bdd1f974.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestRecoverManagedDoltStillRecoversOwnedServerThatRefusesConnections PASS (integration-packages-509ef0a6cd81866833cc.log; also SKIP: TestRecoverManagedDoltStillRecoversOwnedServerThatRefusesConnections in unit-fd986cf5bab8709b8d45.log (PASS in another job))
  skip_reason: TestRecoverManagedDoltStillRecoversOwnedServerThatRefusesConnections (unit-fd986cf5bab8709b8d45.log): dolt_recover_slow_probe_test.go:260: spawns real processes; run via make test-cmd-gc-process
  TestRecoverManagedDolt_DefersLiveListenerBelowWindowAndPersistsIdentity PASS (integration-packages-e4245ddf6a37030111bc.log, unit-5a9df316125cd0aeff2e.log)
  TestRecoverManagedDolt_DefersStopOfLiveListeningServerOnSingleProbeTimeout PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-3d6d3036a2f5902472b5.log)
  TestRecoverManagedDolt_FailureDuringHealthyResetCannotReuseClearedStreak PASS (integration-packages-830685c60d0c2dd88567.log, unit-263adabefbd9bcdb5787.log)
  TestRecoverManagedDolt_HealthCheckErrorOnLiveListenerDefers PASS (integration-packages-821a75e4a503601af052.log, unit-10cc7795c0ec199a5530.log)
  TestRecoverManagedDolt_HealthyCheckWithoutStreakJournalsNothing PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-baf91b347b5e19e9c902.log)
  TestRecoverManagedDolt_HealthyResetWaitsForInFlightFailureWrite PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-2f2647bcbea0849ea83d.log)
  TestRecoverManagedDolt_JournalFailureIsExposedWithoutHidingTheOutcome PASS (integration-packages-75af79934639abaae69c.log, unit-3c81fb4cd7a9082c6489.log)
  TestRecoverManagedDolt_JournalRecordsConfigDiagnostic PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-2f2647bcbea0849ea83d.log)
  TestRecoverManagedDolt_JournalRecordsEachDeferralWithCaller PASS (integration-packages-821a75e4a503601af052.log, unit-752a0bf25b15b465517a.log)
  TestRecoverManagedDolt_JournalRecordsHealthyReset PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-5f5a383363926044dfbf.log)
  TestRecoverManagedDolt_JournalRecordsImmediateStops PASS (integration-packages-074fc6c34a1fb2577127.log, unit-abd97d2cb9b450225d57.log)
  TestRecoverManagedDolt_JournalRecordsStopAfterWindowWithDefaultCaller PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestRecoverManagedDolt_MeasuredHealthyReturnsClearStreakAndKeepCooldown PASS (integration-packages-18745ddf7d62465654f5.log, unit-baf91b347b5e19e9c902.log)
  TestRecoverManagedDolt_ProviderOwnedScopeRefusedBeforeUnresponsiveGate PASS (integration-packages-509ef0a6cd81866833cc.log, unit-493754ea2d5b4d8858c8.log)
  TestRecoverManagedDolt_ReplacedBeforeStopRestartsTheStreak PASS (integration-packages-75af79934639abaae69c.log, unit-2bde55fab377f50b4739.log)
  TestRecoverManagedDolt_ReplacementInstanceDoesNotInheritStreak PASS (integration-packages-074fc6c34a1fb2577127.log, unit-23e7d9fc763496dd8095.log)
  TestRecoverManagedDolt_StreakReachingWindowIsConsumedByOneRecovery PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-f679cd2551fcc64525aa.log)
  TestRecoverManagedDolt_UnresponsiveWindowPreservesExistingRecoveryPaths PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-64014bc0bb3833bc198c.log)
  TestReserveManagedDoltProviderRecoverAttemptLocked PASS (integration-packages-568812e4d525bdd1f974.log, unit-d9e667428f972d067bd3.log)
  TestDaemonDoltUnresponsiveRestartAfterParsesFromTOML PASS (unit-4bbf1267e0c4ccc54042.log)
  TestDaemonDoltUnresponsiveRestartAfterRejectsNegative PASS (unit-4bbf1267e0c4ccc54042.log)
  TestDaemonDoltUnresponsiveRestartAfterResolves PASS (unit-4bbf1267e0c4ccc54042.log)
  TestDaemonDoltUnresponsiveRestartAfterWarnsOnMalformed PASS (unit-4bbf1267e0c4ccc54042.log)
GATE_TEST_EVIDENCE_RESULT ok: 56 diff-owned tests verified by name
```

## ci-required closure and own-job accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-6la1behc.5tDqZc 2e721f61996b6f30e00253e60bf3b8ee4a4d54da 8629666d431271f8d41c259432439935a3236505 origin
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293 (git rev-parse HEAD:.github/workflows/ci.yml at the pinned validation merge)

```text
diff 2e721f61996b6f30e00253e60bf3b8ee4a4d54da...8629666d431271f8d41c259432439935a3236505: 34 changed files
  filter packs                no match
  filter credential_provider  MATCH internal/testenv/testdata/gc_env_read_baseline.golden
  filter shared               MATCH internal/config/config.go, internal/config/config_test.go, internal/config/validate_durations.go
suite_mode: full  (shared filter matched)

ci-required needs 7 jobs; transitive closure 7 jobs
job key                                  kind       runs-on                    trigger
runner-policy                            LEAF       linux                      EVERY-PR
changes                                  LEAF       linux                      EVERY-PR
check                                    AGGREGATOR linux                      EVERY-PR
  credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
  pack-gate                              LEAF       linux                      TRIGGERED  if: needs.changes.outputs.packs == 'true'
  windows-lane                           LEAF       linux                      EVERY-PR
  windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR

6 LEAF jobs need a status; the rest are rolled up through their needs.
```

The six LEAF jobs each have one status; check/ci-required are aggregators and take none. Windows runner expressions were traced through runner_policy.py to native Windows runners; they are not Linux just because a label is indirect. The Windows jobs stay deferred: cross-build/vet is not a native test pass.

ci_required_accounting:

| LEAF | Status | Own command and evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<fresh temp> python3 .github/workflows/scripts/runner_policy.py; exit0; `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.ci-required-snapshot/runner-policy.log` |
| changes | LOCAL-PASS | Closure tool above exit0; `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.ci-required-snapshot/closure.txt` |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows required; reach/vet account below; `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.ci-required-snapshot/credential-windows-reach.txt` |
| pack-gate | LOCAL-PASS | scripts/update-bundled-gastown-pack --check and make test-pack-registry-live, job's exact retry loops/env/scripts; exit0; `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.ci-required-snapshot/proof/pack-gate/output.txt` |
| windows-lane | LOCAL-PASS | All four own workflow steps: Windows whole-tree build/tests compile, Windows nogo analyzers build/test compile, Darwin whole-tree build/tests compile; exit0; `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.ci-required-snapshot/proof/windows-lane/output.txt`; exact scripts `/var/tmp/gc-gate-ga-6la1behc.dt5lld17/ci-windows-lane-step-*.sh` |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows required; reach/vet account below; `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.ci-required-snapshot/windows-native-reach.json` |

windows_reach credential-provider-windows: internal/testenv/testdata/gc_env_read_baseline.golden (tool exit0). windows-lane-test owns a separate import-closure computation; its reached files: examples/bd/assets/scripts/gc-beads-bd.sh, internal/config/config.go, internal/config/config_test.go, internal/config/validate_durations.go, internal/testenv/testdata/gc_env_read_baseline.golden. Receipt `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.ci-required-snapshot/windows-native-reach.json`.

Both native Windows jobs have their reached package closures vetted under GOOS=windows GOARCH=amd64, ordinary and -tags=integration: both invocations exit0. Auxiliary receipt `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.ci-required-snapshot/proof/windows-reach-vet/output.txt`. The job commands and working directories are retained verbatim in `/var/tmp/gc-gate-ga-6la1behc.dt5lld17/ci-job-command-plan.json`.

deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gap: none; pack network precondition probe passed and own job ran locally, so no host-precondition deferral is claimed.

Pack probe command: git -c credential.helper= ls-remote https://github.com/gastownhall/gascity-packs.git HEAD; exit0; stderr empty. Receipt `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.ci-required-snapshot/pack-gate-probe.dns-restart.json`. Pack's own registry catalog checks passed (including acceptance import smoke51.649s).

CI-config diff (3c): none in the net base-to-validation-merge tree; no draft/CI-config escape used.

PR Test plan line, derived from the completed record:
- [ ] Not run before this PR, must be green in its CI: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner); not run anywhere: none. Merge only when "CI / required" is green on this head.

## Retained incomplete C3 attempts and cause

1. `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3`: NO VERDICT. At20:33:40Z the latency phase ended Bazel34 before any test ran: "Failed to query remote execution capabilities: UNAVAILABLE: Unable to resolve host rbe-maint.ops.gascity.com"; terminal20:33:51Z. Main first4 phases passed but none is substituted into round3. Mayor directly ordered a complete restart; the single prelaunch lookup resolved in38ms. Original directory/logs remain.
2. `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.dns-restart-1798662948`: NO VERDICT/HOLD, exit75. The two latency attempts printed PASS but farm windows max69.09 and50.43 exceeded unchanged threshold50 (8/13 and1/10 readings); no valid budget measurement. Mayor report gcg-59984897 was peek-verified. Directory remains.
3. `/var/tmp/gc-heavy-gate/runs/ga-6la1behc.8629666d4312.c3.latency5-r3-1798664220`: complete rc0 and criterion3_valid=true. Mayor gcg-59986945 authorized only GC_GATE_LATENCY_ATTEMPTS=5, all thresholds/budgets/settings otherwise unchanged. First attempt measured successfully, so no fourth C3 was launched.

## Publication/native Mac/clearance boundary

**Live publication check:** PASS after authenticated state/head/comments/reviews read. Own PR10434 is OPEN/non-draft at the unchanged expected head; no new contributor request, fault, foreign commit or review. Existing external evidence is covered by the mayor disposition. Recheck immediately before push.

Historical pause evidence: anonymous read after green C3 returned curl22/HTTP403 at21:24:03Z; host quota limit60, used60, remaining0. `/var/tmp/gc-gate-ga-6la1behc.dt5lld17/anonymous-pr-final/pull.receipt.json`, pull.headers and pull.json retain the exact response. Mayor gcg-60056577 says no retry/workaround; wait for mayor's all-seat GitHub-restored mail, then read this own PR state/comments/reviews with the login directly before the guarded push. Expected source/public head/bindings must be unchanged; any objection or non-team/new commit stops publication and goes to mayor. Previous external results-only comment disposition remains the mayor's, not a new assumption by deployer.

The signal and live check are now satisfied. Publication uses the standard same-PR safe branch resolver/ancestry scope/publish qualifier/record-fit/push guards; preserve the PR title and body while prepending the required re-gate note and completed CI deferral line. No new PR, source rewrite, force-push or merge.

Native Mac required at the exact newly published head (not old-head logs, not Darwin cross-compiles):
- TestRecoverManagedDoltStillRecoversOwnedServerThatRefusesConnections must RUN and PASS.
- TestHoldRefusingDoltTestPortRefusesAndStaysTaken must RUN and PASS.
- TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown must RUN and PASS.
- TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown/this_platform's_inspection must RUN and PASS.
- TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown/lsof_times_out_on_a_host_without_kernel_socket_tables must RUN and PASS.

The complete matching cmd/gc Mac shard log must show package/job success and no Dolt leak-guard failure or diagnostic. Clearance is withheld until that evidence exists. Then post release-gate/deploy-clearance=success only on the exact gated PR head, verify it, route a peek-verified merge-request to mayor for MPR, and stamp blocked/pending-merge work metadata. Deployer does not merge.

## Restored publication snapshot

restoration_authority: gcg-61687809
live_pr: https://github.com/gastownhall/gascity/pull/10434; author quad341; OPEN; non-draft; same-repository head
live_public_head_before_push: 5732aab85c9416506b2299219bf3dc92e5053db9
publication_live_base: origin/main@fcd6c055e8f41294f39a6bb190605041227c5f0d (Git ls-remote and GitHub branch API agree)
publication_live_merge_state: clean; read-only git merge-tree output retained at /var/tmp/gc-gate-ga-6la1behc.dt5lld17/publication-live-merge-tree.txt
evidence_base_unchanged: 2e721f61996b6f30e00253e60bf3b8ee4a4d54da; validation merge ff605e6ebfcd264b7ce5449a1bcd67880e49c31c; tree 339a074f3a8a5fb9b4d0ecbdd85be6b48445116e
The live base advanced while GitHub was unavailable. No test evidence is relabelled as a run on that newer main; merge-time validation remains required. No source rebase, rewrite or force push.
retained_evidence_audit: /var/tmp/gc-gate-ga-6la1behc.dt5lld17/publish-retained-evidence-audit.json
native_mac_clearance: REQUIRED AFTER PUBLICATION; do not clear from an old-head run, cross-compile or package-only result.

ancestry_scope: PASS; standard stack-aware guard bound the existing PR10434 head, accepted same-feature records ga-3mxey8jo/ga-cbek3hx2/ga-bsryoarc, no denied paths. This is same-PR publication, not a stacked PR.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-6la1behc.c3-common-guard-r3/evidence
