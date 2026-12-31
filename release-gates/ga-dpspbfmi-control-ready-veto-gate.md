# Release gate: control-ready work-outcome veto (ga-dpspbfmi)

**Verdict:** **PASS**

Evaluated 2026-12-16T15:44:27Z. This PASS authorizes opening the PR. MPR owns merge authority; `CI / required` and the deferred native Windows job must be green on the eventual PR head before merge.

- Deploy bead: ga-dpspbfmi; original build: ga-3hryc1; historical refresh: ga-08fz5lxd; fresh independent review: ga-cgguw3sx.
- Reviewed source: `848fccfcb5fe5f46077bc6798abe3c028c46c046`; its parent is `d8db41b51032b9131b05b7f552131a396682d371`. `builder/ga-08fz5lxd` is provenance only.
- Deploy mode: remote; target: gastownhall/gascity main; publication remote selected: fork.
- Pinned gate base: `6b52530130478c4f34ed08644bc6cae3a4b40209`; scratch merge: `fecbb06b0101a7b7a5f72358e650a2d086d00c91`; scratch: `/var/tmp/gc-merge-validate.kwdrvaob`.
- Retained packet: `/var/tmp/gc-gate-ga-dpspbfmi-rubg1p_2`; canonical execution: `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/execution.json`.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — fresh review ga-cgguw3sx explicitly binds to the exact reviewed source after the non-identical historical refresh. No carryover or reviewer-added-test exception used. |
| 2 | Acceptance criteria met | PASS — architect rev.3 plus its 07:10Z correction checked against all 1,282 diff lines and the merged tree. All 17 actual diff-owned tests and 31 supplemental acceptance obligations verified by name within this same full run. |
| 3 | Tests and required lanes pass | PASS — full canonical remote chain, required split-strict, native floor, zero-growth fast lane, skip proof and all six required-CI leaf accounts complete. Native Windows execution is deferred below under the documented non-Linux rule. |
| 4 | No unresolved high-severity review findings | PASS — fresh review has no blocker/major/HIGH security or style finding. Three low comment nits and two optional wording/message nits remain nonblocking; no security finding is open. |
| 5 | Clean validation and publication guard | PASS — merge scratch has no tracked or untracked changes after all checks. Publication requires the isolated reviewed-source branch, a report-only commit and clean Git status before push. Existing role-worktree scratch reports are preserved separately. |
| 6 | Merge state and build/vet | PASS — clean merge onto pinned main; all 1,531 Bazel build/nogo targets passed remotely with no local fallback, 212.057s. |
| 7 | Single feature theme | PASS — ten cmd/gc files implement removal of the veto-blind control-ready shell reader and update its direct callers/fixtures. Net change +256/-580; no unrelated feature is carried. |

## Criterion 6 and source integrity

merge_state: clean (origin/main@6b52530130478c4f34ed08644bc6cae3a4b40209)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: 6b52530130478c4f34ed08644bc6cae3a4b40209
gate_head: 848fccfcb5fe5f46077bc6798abe3c028c46c046
merge_head: fecbb06b0101a7b7a5f72358e650a2d086d00c91

The reviewed hex SHA was resolved to a commit locally. Authenticated commit-to-PR lookup succeeded with an empty result before criterion 6; this source had no target PR. The official merge-tree helper made the scratch with commit hooks disabled; no source rebase, reset or conflict resolution was performed.

C6 ran detached from the scratch: `gate-step-run.py --threshold 15 --max-wait 1800 --poll-interval 20 -- isolated-test-run.sh --bead ga-dpspbfmi -- bazel build --config=remote-exec --noremote_local_fallback //...`. Actual selector: `GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc`; 29,029 build actions (26,122 remote-cache hits, 2,850 internal, 57 remote), successful. These are build actions, not test counts. Full log: `/var/tmp/gc-gate-ga-dpspbfmi-rubg1p_2/c6-complete.log`.

Stack-aware ancestry scope guard passed for the confirmed deploy/build/refresh/review lineage only (ga-dpspbfmi, ga-3hryc1, ga-08fz5lxd, ga-cgguw3sx), with no stack or cascade. The same guard is required again before publication. Origin dry-run exited 1 because its role ref was non-fast-forward; that is not a claim about origin permissions. The prescribed exit-status rule selected the configured fork; no actual push occurred in that probe.

## Acceptance and review scope

The in-process scan now returns store-open/read errors instead of querying another ledger through the shell. A marker-prefixed malformed query stays handled and errors. Non-control work queries retain their existing shell path. No retry/fallback was added to the serve loop.

The redundant shell readers and the unused includeEphemeral parameter/parsed field are removed; leg reads remain TierBoth. The generator changes only six doc-comment lines: emit_ready script text is unchanged. Scan-limit truncation warnings, scope routing, binding-copy precedence, complete-leg requirements, scoped-handle cleanup and fresh reads are covered by the named cases below.

Test census from the actual pinned base to the merge: 19104 to 19100 test functions, reconciled as seven renames, seven deleted tests of removed shell/parsed-field behavior, and three new tests. ControlReady names: 68 to 64. The deleted Windows-only shell-reader test has no remaining caller. Windows module/test compilation independently passed.

Supplemental `required-cases-read.txt` verifies 31 obligations: the 17 owned tests, four explicitly preserved guards, and the hold-label tests (one overlap). The reader's generic output calls its input owned; ownership remains the official tool's 17, not 31. This is a read of the same canonical logs, not a focused test rerun. Source/fixture details: `ac-code-check.json`, `ac-structure.json`, and `diff-owned-explain.txt` in the packet.

The historical builder/reviewer evidence identifies two genuine pre-fix RED assertions; the veto case was already green as a regression pin and was independently mutation-tested by review. No claim is made that all three new cases were RED. Current deploy evidence is the independent full run below.

Limits from the accepted ruling: BdStore's work-outcome filter is capability-gated on bd's complete inline-dependency projection; exec.Store parity remains tracked separately as ga-0502sff8. No claim is made that every external bd reader now enforces the veto. The ignored loadCityConfig error and configured hook-reader sibling are outside this reviewed scope.

## Fast lane (before the suite)

All four checks ran serially in independent `fresh-tree-run.sh` views of the merge, through the load/isolation wrappers and `gate-base.sh run`. The latter supplied the immutable base as policy/complexity knobs. No lane wrote to the suite scratch.

- Format PASS: `run-pinned-lint.sh -- make fmt-check`; golangci-lint pin/resolved 2.14.0 match.
- Policy PASS: `make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'`; then `make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks`. Active `.githooks` verified.
- Drift PASS: `BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync`, then `git diff --exit-code`; no drift.
- Complexity PASS via zero-growth (ii): raw base and merge checks both exited 2 with identical complete output SHA256 `f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90`. The baseline was not changed. Raw outputs are `complexity-base.log` and `complexity-merge.log`; `COMPLEXITY_BASE_REF=6b52530130478c4f34ed08644bc6cae3a4b40209 make complexity-diff` actually printed:

```text
complexity: diff against 6b52530130478c4f34ed08644bc6cae3a4b40209
complexity: no threshold changes
```

fast_lane: PASS
policy_lane: PASS (commands above)
drift_lane: PASS (command above)
policy_attribution: none — zero-growth rule (ii) satisfied directly
known_red_precheck: proceed reason=nothing-known-red; check-routed-test-rows green; tracker ga-1ptv4jey printed stale, not changed or closed here
heavy_mode: none (official classify exit 0)

Fast-lane load records:

- format: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.28 run_max_load=13.21 run_mean_load=12.48 run_readings=7 wait_first_load=13.28 wait_max_load=13.28 wait_mean_load=13.28 wait_readings=1 read_errors=0`
- policy: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.03 run_max_load=13.54 run_mean_load=13.54 run_readings=1 wait_first_load=13.03 wait_max_load=13.03 wait_mean_load=13.03 wait_readings=1 read_errors=0`
- drift: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.29 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.29 wait_max_load=13.29 wait_mean_load=13.29 wait_readings=1 read_errors=0`
- complexity: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.45 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.45 wait_max_load=13.45 wait_mean_load=13.45 wait_readings=1 read_errors=0`

## Canonical criterion 3

The full chain was detached as a systemd service. Launch: `gate-criterion3.sh --repo /var/tmp/gc-merge-validate.kwdrvaob --base 6b52530130478c4f34ed08644bc6cae3a4b40209 --bead-json /var/tmp/gc-gate-ga-dpspbfmi-rubg1p_2/bead.json --owned /var/tmp/gc-gate-ga-dpspbfmi-rubg1p_2/diff-owned-platforms.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence`, with remote rollout=1, floor=25GiB, cap=2, delta=shadow and local-load defer max=3. Actual argv is retained under `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/cmd.argv`. Selection was own-source remote-exec; no PR or contributor provenance was substituted.

test_cmd:

```json
[
  "test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
  "test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
  "test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
  "test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
  "test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"
]
```

test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: none
test_counts: PASS=167214 FAIL=0 SKIP=630
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/logs
farm_test_seconds: 14031.979
waiver_ref: none (gascity has no waiver path)
failure_attribution: none (no failing test)
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-tagged owned test)

Counts are column-zero Go result lines summed over 607 kept logs (535 contain Go results), not distinct tests or nested-subtest counts. The native floor's 24 PASS/0 FAIL/16 SKIP are already in those totals and are not added twice. Logs with no Go results include policy/build actions and runner scripts, not silently omitted owned tests.

test_exec_bep:

| Phase | Results | Remote | Cached | Retried | Other strategy | In phase window |
|---|---:|---:|---:|---:|---:|---|
| unit | 452 | 452 | 0 | 0 | 0 | True |
| acceptance | 26 | 26 | 0 | 0 | 0 | True |
| integration-packages | 97 | 97 | 0 | 0 | 0 | True |
| integration-full | 17 | 17 | 0 | 0 | 0 | True |
| integration-latency | 1 | 1 | 0 | 0 | 0 | True |

All 593 core result records passed the complete predicate, including terminal verdicts and attempt 1. Raw BEPs and per-phase evidence JSON remain in `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote`. No test result was credited from a cache.

split_strict: required; pass; two workflow-selected targets (`//cmd/gc:gc_split_strict_test`, `//internal/api:api_split_strict_test`), 30 fresh remote shards, no predicate errors; the workflow's own verdict step exited 0. Its 1464.638 farm seconds are included in the total above. Combined core plus strict: 623 fresh result records. Separate strict evidence: `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/split-strict`.

admission:

```json
{
  "class": "remote",
  "floor_gib": 25.0,
  "free_gib": 49.60688400268555,
  "waited_seconds": 0.001,
  "cap": 2
}
```

rbe_state: rc marker present, kill switch absent, worker environment tree matches current-main pin `sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021`; certificate expiry `notAfter=Jan  9 20:13:22 2027 GMT`. Full record: `evidence/rbe-state.json`. No farm downgrade or local restart.

delta_gate:

```json
{
  "mode": "shadow",
  "decision": "full",
  "reason": "not-gate-pr",
  "detail": "no PR record (pr.json)",
  "applied": false,
  "base": "6b52530130478c4f34ed08644bc6cae3a4b40209",
  "head": "848fccfcb5fe5f46077bc6798abe3c028c46c046",
  "merge": "fecbb06b0101a7b7a5f72358e650a2d086d00c91",
  "prior": null,
  "delta": {},
  "changed_labels": [],
  "changed_label_count": 0,
  "tests": {},
  "phases": {},
  "plan_sha256": "d7cc0b62abcadbc8678ee38e4a630f050f353b97ca904a8c959254ee57b449bf"
}
```

No narrowed run was applied; no prior clearance was borrowed.

latency_leg: both named budget tests PASS on attempt 1 under probe clear; initial load1=61.16, bounded wait20s, clear load1=43.80, threshold50; five run-window readings, max43.80, zero above threshold. The full integration leg excludes these names; only their dedicated phase supplies the budget evidence. Full per-attempt probe/results: `evidence/remote/latency-leg.json`.

owned_topup: [] (all owned tests actually executed; none needed a top-up)

floor_topup: all14 steps complete, each exit0; required beadstest/environment-absence/Darwin-compile/runner-self-test obligations executed. Remote admission was released before this native work. Native load record:

```json
{
  "threshold": 15,
  "waited_seconds": 0,
  "wait_timed_out": 0,
  "run_start_load": 10.84,
  "run_max_load": 13.31,
  "run_mean_load": 12.72,
  "run_readings": 7,
  "wait_first_load": 10.84,
  "wait_max_load": 10.84,
  "wait_mean_load": 10.84,
  "wait_readings": 1,
  "read_errors": 0
}
```

Native steps (exact argv, environment evidence and per-step data retained in `floor-topup.json`):

- `cmd/gc`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-0.log`
- `examples/gastown`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-1.log`
- `internal/beads`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-2.log`
- `internal/beads/beadstest`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-3.log`
- `internal/beads/exec`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-4.log`
- `internal/doctor`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-5.log`
- `internal/runtime/herdr`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-6.log`
- `internal/runtime/runtimetest`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-7.log`
- `internal/runtime/tmux`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-8.log`
- `test/acceptance/helpers`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-9.log`
- `test/integration`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-10.log`
- `make test-fsys-darwin-compile`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-11.log`
- `bash scripts/test-push-gate-lock.sh`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-12.log`
- `bash scripts/test-local-concurrency.sh`: exit 0; log `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/floor-logs/floor-13.log`

By-name owned evidence from the same canonical logs:

```text
diff_tests_executed:
  TestControlReadyLegReadyLogsWhenResultHitsLimit PASS (integration-packages-12697e2ea0d32c278115.log, unit-d9e667428f972d067bd3.log)
  TestControlReadyLegReadyNoWarningBelowLimit PASS (integration-packages-9326181a736eb30b71ca.log, unit-fd986cf5bab8709b8d45.log)
  TestControlReadyLegSourcesRouteByScopeShape PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-4d20b3d28497f844aa39.log)
  TestControlReadyLegsCityScopeStillReadsOnlyTheBinding PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-fd5e3580c03ca31d577c.log)
  TestControlReadyLegsPreferTheBindingCopyOfATwin PASS (integration-packages-b72a67a2f9444af705e3.log, unit-263adabefbd9bcdb5787.log)
  TestControlReadyLegsReadyClosesOwnedSourcesOnReadFailure PASS (integration-packages-074fc6c34a1fb2577127.log, unit-912ab643330b35bd0b6b.log)
  TestControlReadyLegsReadyClosesOwnedSourcesPerScan PASS (integration-packages-821a75e4a503601af052.log, unit-fd5e3580c03ca31d577c.log)
  TestControlReadyLegsReadyNeverClosesSharedBindingLeg PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-f93a0ca96ccc61d0cae9.log)
  TestControlReadyLegsReadyRequiresEveryLeg PASS (integration-packages-568812e4d525bdd1f974.log, unit-2ef13e1b6898c5544764.log)
  TestControlReadyLegsRigScopeFederatesTheCityGraphBinding PASS (integration-packages-9326181a736eb30b71ca.log, unit-88978a3e14c9f0ace1ab.log)
  TestControlReadyLegsSingleStoreRigScopeIsUnchanged PASS (integration-packages-e4245ddf6a37030111bc.log, unit-f93a0ca96ccc61d0cae9.log)
  TestControlReadyPerScanReadsReleaseRealSQLiteHandlesAndLetWALCheckpoint PASS (integration-packages-074fc6c34a1fb2577127.log, unit-5f5a383363926044dfbf.log)
  TestControlReadyScanHonorsTheWorkOutcomeVeto PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-3c81fb4cd7a9082c6489.log)
  TestControlReadyScanMalformedMarkerQueryFailsLoud PASS (integration-packages-821a75e4a503601af052.log, unit-abd97d2cb9b450225d57.log)
  TestControlReadyScanReadsTheBindingEngine PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-5f5a383363926044dfbf.log)
  TestControlReadyScanUnopenableStoreFailsLoudWithoutShelling PASS (integration-packages-e4245ddf6a37030111bc.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestParseControlReadyQueryRecognizesGeneratedQuery PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-5a9df316125cd0aeff2e.log)
GATE_TEST_EVIDENCE_RESULT ok: 17 diff-owned tests verified by name
```

## Skip integrity

skip_inventory: 614 inventory entries, classified by the runner as 511 other and103 environment-absence; raw record `/var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence/remote/skip-inventory.json`. This inventory is distinct from the column-zero result-line tally. There are zero owned skip-context rows, and no owned failure or skipped subtest lacks a PASS.

Official site checks: 319 core and47 native-floor sites UNCHANGED, none unresolved. Default, integration and acceptance test-binary import closures were computed at the merge; only cmd/gc is in reach of the changed main package. Every affected shared-hunk file is named here: control_rig_graph_federation_test.go (9), dispatch_control_ready_freshness_test.go (1), dispatch_control_ready_test.go (7), rig_control_dispatch_s4_test.go (1), work_query_process_windows_test.go (3); no HELPER-HUNKS. These are comment/import/deletion edits and the recording fake-bd helper. Source grep finds that helper called only by the two owned fail-loud tests, both PASS. The Windows file's shared edits are excluded on Linux and its remaining source compiled for Windows.

All non-owned skip sites have no changed guard or function body. Printed reasons are the existing process-lane, platform/opt-in, store-shape, helper-entry and missing-environment guards. Where cmd/gc's shared hunks are in reach, the required BASE comparisons below prove the same reason without this diff. Elsewhere no changed Go input is in the test binary's import closure. Complete reasons, site verdicts and command lists: `skip-sites-merged.txt`, `floor-skip-reasons.json`, `floor-skip-sites-merged.txt`, `skip-reach.json`, and `base-skip-plan-final.json`.

BASE is the exact pinned gate base, not a later origin/main. Each supplemental base job ran through fresh-tree/load/isolation wrappers with the same tags and environment as its canonical lane; selected names are only the observed skip parents. These are skip proofs and never replace the full-scope head run. All four run and comparison exits are0; raw head logs were hardlinked, not edited.

Job 0 (integration-packages, command and logs in `base-skips/job-0/`):

```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a14)
COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

Job 1 (unit, command and logs in `base-skips/job-1/`):

```text
COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

Job 2 (unit, command and logs in `base-skips/job-2/`):

```text
COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

Job 3 (floor, command and logs in `base-skips/job-3/`):

```text
COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

## Required CI accounting (3e)

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.kwdrvaob 6b52530130478c4f34ed08644bc6cae3a4b40209 848fccfcb5fe5f46077bc6798abe3c028c46c046 fork`; merged ci.yml blob `3e3d862bca69271ddf02df0848da25899b5a3293`; actual tool summary: six LEAF jobs need a status. Derived after the suite/3c and before scratch teardown.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | `env EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-dpspbfmi-rubg1p_2/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py`; exit 0; `/var/tmp/gc-gate-ga-dpspbfmi-rubg1p_2/ci-required/runner-policy.log` |
| changes | LOCAL-PASS | `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.kwdrvaob 6b52530130478c4f34ed08644bc6cae3a4b40209 848fccfcb5fe5f46077bc6798abe3c028c46c046 fork`; exit 0; `/var/tmp/gc-gate-ga-dpspbfmi-rubg1p_2/ci-required/closure.txt` |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | all four job run steps exited 0 (commands below); `/var/tmp/gc-gate-ga-dpspbfmi-rubg1p_2/ci-required/windows-lane.log` |
| windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; resolved runner blacksmith-4vcpu-windows-2025; conservative Windows test-binary reach=[]; `/var/tmp/gc-gate-ga-dpspbfmi-rubg1p_2/ci-required/windows-native-reach.json` |

The job's own Windows/macOS commands ran serially with the gated workflow's job and step env, through fresh-tree, load and isolation wrappers, detached. This is the documented exception allowing the CI job's own Go-native commands; their compilation evidence is not substituted for the canonical suite. Actual steps:

Build every package for Windows — exit 0, actual working directory `/var/tmp/gc-fresh-tree.flpI6e`:

```sh
GOOS=windows go build ./...
```

Compile every package's tests for Windows — exit 0, actual working directory `/var/tmp/gc-fresh-tree.flpI6e`:

```sh
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

Build the nogo analyzers and their tests for Windows — exit 0, actual working directory `/var/tmp/gc-fresh-tree.flpI6e/tools/nogo`:

```sh
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
```

Build every package and its tests for macOS — exit 0, actual working directory `/var/tmp/gc-fresh-tree.flpI6e`:

```sh
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

windows_reach: credential-provider helper exited0 with no output; native Windows job's own conservative allowlist/selector/herdr test-binary closures, under Windows default and integration tags, reach none of the changed paths. The non-Linux runner expression resolves through the measured runner-policy output to `blacksmith-4vcpu-windows-2025`. No native Windows execution is claimed on this Linux host.

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

The PR must still obtain `CI / required` plus a successful native Windows job on its exact published head. This gate does not authorize a merge or weaken MPR's merge-result checks.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-dpspbfmi.c3/evidence
