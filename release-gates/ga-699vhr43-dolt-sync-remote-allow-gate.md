**Verdict:** **PASS**

# Dolt sync network-remote authorization — ga-699vhr43

- Reviewed source: `22757159faee9e6f7917f71f4b6f8c2d33ca1518`; review `ga-1rehjpqz`, build/decision `ga-3ble90`.
- Gate date: 2026-12-20T05:21:55.955477+00:00; mode remote; base `origin/main`.
- gate_base: `ceb401fc4e48e9f43960a6d7722cd67f6361fde2`; gate_base_kind: current-tip.
- Canonical merge: `002dacd5e32f883e1ab0c0bca8d045780a93ae08`; tree `409bb653eef350a3aad5129a89b6a4aa6a7dd476`.
- merge_state: clean (`origin/main@ceb401fc4e48e9f43960a6d7722cd67f6361fde2`; files: none).
- merge_validation: canonical merge result built with nogo and tested here; no rebase or force push.
- Evidence retained: `/var/tmp/gc-gate-ga-699vhr43.v3c08mx_`; canonical discovery `/var/tmp/gc-heavy-gate/runs/ga-699vhr43.c3`.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer round-2 PASS explicitly names the resolved reviewed source. No carryover substitution. |
| 2 | PASS | Code and ten named tests satisfy all four exit-contract items: non-local overrides require exact allow flag, refusals never push, file remotes/default selection retain their contract, and help/header/outcome/changelog text describes the change. Prepared PR body explicitly calls out reversal of #6010 for maintainer decision and the upgrade flag. |
| 3 | PASS | Full uncached five-phase gate plus 14/14 native steps; evidence below. Required-CI accounting is complete; native Windows execution is deferred to PR CI. |
| 4 | PASS | Zero unresolved HIGH review findings; reviewer security/style/spec verdicts PASS. |
| 5 | PASS | Canonical source tree clean after testing; isolated publish branch contains reviewed source plus this gate record. Final porcelain must be empty after its commit and before push. |
| 6 | PASS | Strict farm `bazel build --config=remote-exec --noremote_local_fallback //...` including nogo, exit 0; 1531 targets. `c6-result.stdout/.stderr`. |
| 7 | PASS | One theme: sync's remote-authorization contract. Five source files, +179/-23; changelog, one shell script, three private test files. Accepted lineage: ga-699vhr43, ga-3ble90, ga-nlkp7gu, ga-7hb701qh. No stack/cascade was found at preflight; guards rerun before publish. |

## Runtime evidence

- test_cmd: exact launch in `c3-launch.receipt.json`; `gate-criterion3.sh --repo /var/tmp/gc-merge-validate.2o2wbpjk --base ceb401fc4e48e9f43960a6d7722cd67f6361fde2 --bead-json /var/tmp/gc-gate-ga-699vhr43.v3c08mx_/c3-bead-snapshot.stdout --owned /var/tmp/gc-gate-ga-699vhr43.v3c08mx_/owned-tagged.stdout --run-dir /var/tmp/gc-gate-ga-699vhr43.v3c08mx_/c3/evidence`, with operator-provided remote=1/delta=shadow. Unit executes `make -k check`; acceptance, integration-packages, integration-full, and integration-latency follow. Every phase uses `--nocache_test_results --noremote_local_fallback --test_env=GO_TEST_WRAP_TESTV=1`; full commands are in `c3/evidence/execution.json`.
- test_cmd_scope: full-suite; test_exec_mode: remote-exec; delta_gate: not applied (shadow, no prior gate PR).
- test_counts: 167880 PASS, 0 FAIL, 630 SKIP (top-level Go result lines across 608 kept job logs, including the native floor; repeated jobs are counted separately).
- test_exec_bep: `/var/tmp/gc-gate-ga-699vhr43.v3c08mx_/c3/evidence/remote/{phase}.bep.json`. Every phase has remote strategy, attempt 1, uncached local/remote, valid execution window and terminal verdict. All 1188 retained remote log/XML hashes were independently rechecked.

| Phase | Result actions | Remote executed | Cached | Other strategy | Retried |
|---|---:|---:|---:|---:|---:|
| unit | 452 | 452 | 0 | 0 | 0 |
| acceptance | 26 | 26 | 0 | 0 | 0 |
| integration-packages | 98 | 98 | 0 | 0 | 0 |
| integration-full | 17 | 17 | 0 | 0 | 0 |
| integration-latency | 1 | 1 | 0 | 0 | 0 |

- rbe_state: matching worker environment pins, rc marker present, kill switch absent, valid client certificate; exact metadata in `execution.json`. fallback_reason: none.
- admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 47.8051643371582, "waited_seconds": 0.001}.
- farm_test_seconds: 12045.161; heavy_mode: none (`heavy-classify.txt`).
- owned_topup: none; all ten owners passed in the full gate.
- floor_topup: 14/14 steps exit 0; 24 PASS / 0 FAIL / 16 top-level SKIP, already included in totals above; command/log identities in `execution.json` and `remote/floor-logs`.
- load_threshold / load_waited_seconds / load_wait_timed_out / run_start_load / run_max_load / run_mean_load / run_readings: {"read_errors": 0, "run_max_load": 24.47, "run_mean_load": 20.87, "run_readings": 8, "run_start_load": 14.92, "threshold": 15, "wait_first_load": 15.42, "wait_max_load": 15.42, "wait_mean_load": 15.2, "wait_readings": 4, "wait_timed_out": 0, "waited_seconds": 90}. Remote admission was returned before this local floor.
- latency_leg: measured, complete, rc 0; both listed tests PASS. `GATE_FARM_PROBE verdict=clear waited=0s load1=47.22 load5=39.93 load15=18.97 cpus=32 threshold=50 max_wait=600s`; `GATE_FARM_PROBE window readings=8 max_load1=47.22 over_threshold=0 threshold=50`.
- split_strict: not-required — the change touches none of the 17 storage path globs.
- skip_inventory / skip_justification: 614 farm plus 74 native skip rows (including subtests) resolve to 319 unchanged source sites, no touched skip function/site or shared hunk in a skipped file. No skipped test belongs to examples/bd/dolt. The two shared comment hunks are in that package's private test files and cannot enter other packages' test binaries; no Go helper or skip guard changed. The embedded shell change gates remote push after setup, not profile/tool/fixture/namespace skips. Required environment-absence top-ups ran; remaining reasons and all site proofs are retained in `skip-site-map.json`, `skip-sites.stdout`, and both inventories. The three sync/remote keyword overlaps concern session overlay, pack import and the existing #2090 shutdown skip, not sync authorization.
- diff_tests_executed (each PASS, no owner FAIL/SKIP/MISSING): TestSyncCLIRemoteOverrideNonLocalRequiresAllowFlag, TestSyncCLIRemoteOverridePinsNonLocal, TestSyncDeclaresPartialOutcomeWhenSomeDatabasesSkip, TestSyncDeclaresSkippedOutcomeWhenNoDatabaseHasUsableRemote, TestSyncProxiedHonorsRemoteSelectionPolicy, TestSyncRemoteEnvOverrideAllowFlagMustBeOne, TestSyncRemoteEnvOverrideLocalNeedsNoAllowFlag, TestSyncRemoteEnvOverrideNonLocalRequiresAllowFlag, TestSyncRemoteEnvOverridePinsNonLocalRemote, TestSyncSQLDeclaresSkippedOutcomeForUnusableRemote. Exact per-job lines: `independent-test-evidence.stdout`.
- waiver_ref: none; failure_attribution: none; ci_lane_run: n/a (no CI-config diff); platform_lane_log: n/a (no platform-only owned test).
- Smoke: `sh -n examples/bd/dolt/commands/sync/run.sh` and its `--help`, both exit 0; new allow flag present in help.

## Fast lane and required CI

Format: pinned `make fmt-check` PASS. Policy: full `make lint` (nogo), four `make check` shell guards and `make check-hooks` PASS. Drift: `BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback' make bazel-sync` then `git diff --exit-code`, PASS. Separate fresh views, same canonical commit and pinned base:

`FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.2o2wbpjk head=002dacd5e32f tree=409bb653eef3 dir=/var/tmp/gc-fresh-tree.P97iK4 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.2o2wbpjk,bazel-out`
`FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.2o2wbpjk head=002dacd5e32f tree=409bb653eef3 dir=/var/tmp/gc-fresh-tree.HRYCYS modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.2o2wbpjk,bazel-out`
`FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.2o2wbpjk head=002dacd5e32f tree=409bb653eef3 dir=/var/tmp/gc-fresh-tree.jfcAoh modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.2o2wbpjk,bazel-out`

- ci_required_closure: `python3 ci_required_triggers.py /var/tmp/gc-merge-validate.2o2wbpjk ceb401fc4e48e9f43960a6d7722cd67f6361fde2 22757159faee9e6f7917f71f4b6f8c2d33ca1518 origin`; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; 6 LEAF jobs (raw closure: `ci-closure.stdout`).

| Job | Accounting | Command/result evidence |
|---|---|---|
| changes | LOCAL-PASS | Closure tool completed at the pinned merge tree; packs/credential-provider/shared filters do not match. |
| runner-policy | LOCAL-PASS | Workflow's `runner_policy.py`, pull_request/quad341/empty FORCE_BLACKSMITH; exit 0, `ci-runner-policy` receipt/stdout/stderr. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: credential_provider filter false. Its own reach helper exited 0 with no changed input. |
| pack-gate | NOT-TRIGGERED | Tool row: packs filter false. |
| windows-lane | LOCAL-PASS | Exact workflow Windows build, test compilation, separate nogo-module build/test compilation, and Darwin build/test compilation; exit 0, `ci-windows-cross` receipt/stdout/stderr. Additional plain/integration vet covers all reached native-Windows package selections. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows job's own expanded closure includes embedded `examples/bd/dolt/commands/sync/run.sh`; private Unix test files are excluded. Source lists plus separate herdr step and closure: `windows-native-reach.json`. Cross-compilation/vet proves builds, not native execution. |

- windows_reach: credential-provider-windows=none; windows-lane-test=examples/bd/dolt/commands/sync/run.sh (computed for this job, not inferred from the credential-provider helper).
- deferred_to_pr_ci: windows-lane-test (non-linux-runner); not_covered: none.
- CI local jobs are sequential, each in a fresh view through gate-base, load wait and isolation wrapper, detached under `ci-local`; receipts retain exact argv and load records. The PASS authorizes PR-open only. MPR watches CI / required and the deferred native Windows job before merging this exact head.

`runner-policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.2o2wbpjk head=002dacd5e32f tree=409bb653eef3 dir=/var/tmp/gc-fresh-tree.SpwmLt modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.2o2wbpjk,bazel-out`
`runner-policy: GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.SpwmLt`
`runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=360 wait_timed_out=0 run_start_load=14.75 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=23.49 wait_max_load=23.49 wait_mean_load=18.57 wait_readings=13 read_errors=0`
`runner-policy: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-699vhr43.v3c08mx_/ci-local/telemetry/gate.w1-3356483 sweeps=1 gaps=0 source_errors=0 unsupported=6 bytes=5183 overhead_cpu_ms=36`
`windows-cross: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.2o2wbpjk head=002dacd5e32f tree=409bb653eef3 dir=/var/tmp/gc-fresh-tree.OV6lZI modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.2o2wbpjk,bazel-out`
`windows-cross: GATE_BASE_RECORD base=ceb401fc4e48e9f43960a6d7722cd67f6361fde2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.OV6lZI`
`windows-cross: LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.68 run_max_load=19.35 run_mean_load=17.78 run_readings=8 wait_first_load=15.37 wait_max_load=15.37 wait_mean_load=15.02 wait_readings=2 read_errors=0`
`windows-cross: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-699vhr43.v3c08mx_/ci-local/telemetry/gate.w1-3687949 sweeps=241 gaps=0 source_errors=0 unsupported=6 bytes=786540 overhead_cpu_ms=2246`

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-699vhr43.c3/evidence
