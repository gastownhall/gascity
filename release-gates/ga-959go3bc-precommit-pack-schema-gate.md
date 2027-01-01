# Pack-schema staging release gate

**Verdict:** **PASS**

- Bead: ga-959go3bc; build: ga-35kaho; review: ga-ccdz3ucc.
- Evaluated: 2026-12-16T03:35:11.065036+00:00.
- Reviewed source: `239ed7ec8d357630e9375e04d3df46ce7650340b` (resolved against git).
- Tested merge: `cc9fdd64e3919a392966012807f66a83c5f3e67e`; tree: `a2b31576648d22e0532a04002c2e2a722c426d58`.
- gate_base: `fddac02db445954ba307b13e1ed1b73ff58a2f07`.
- gate_base_kind: current-tip.
- merge_state: clean (origin/main@fddac02db445).
- merge_validation: merge result built and vetted here.
- deploy_mode: remote; push_remote: fork.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-ccdz3ucc records PASS for the exact reviewed source above. No carryover or reviewer-added commit. |
| 2 | Acceptance criteria | PASS | The hook stages all six declared genschema outputs, including both pack-schema files. Both changed regression tests pass by name. |
| 3 | Full tests and required CI accounting | PASS | Complete fresh remote gate, all supplemental checks and Linux cross-compilation passed; six LEAF jobs accounted below. Native Windows execution is deferred to PR CI. |
| 4 | Unresolved HIGH findings | PASS | Reviewer style/security findings are explicitly none; HIGH count zero. |
| 5 | Clean candidate | PASS | Source and tested merge had empty git status. The release record is the only deploy addition; publication checks the committed branch is clean. |
| 6 | Merge state and build/vet | PASS | Clean pinned merge; bazel build --config=remote-exec --noremote_local_fallback //... succeeded, including nogo lint/vet. |
| 7 | One feature theme | PASS | Exactly .githooks/pre-commit and scripts/precommit_contract_test.go: generated-schema staging and its regression coverage (+63/-1). |

fast_lane: PASS. Format, whole-repo nogo policy, mandatory shell guards and separate generated-file drift check completed in fresh views of the pinned merge. Policy used `make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'`; all release-dist-ignore, routed-test-row, split-topology and residency guards passed. Drift used `BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync` then `git diff --exit-code`, rc=0. `make check-hooks` confirms active `.githooks`; normal pre-commit applies to the record commit.

Build/policy/format/drift logs: `/var/tmp/gc-gate-ga-959go3bc-20261216.z8nlx8g9/criterion6-stderr.log`, `fast-policy-remote.log`, `fast-format.log`, `fast-drift.log`.

## Test evidence

test_cmd: canonical `gate-criterion3.sh` full chain, no local-command override. The unit leg is `make -k check`; acceptance covers acceptance_test plus acceptance_solo_tests; integration-packages covers //test:integration_packages; integration-full covers //test/integration:integration_test with only the canonical latency names split into their own clear-probe lane. Common flags: `--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=<phase>.bep.json`. Complete actual per-phase flag lines are recorded verbatim:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-959go3bc.c3-d0w146hm/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-959go3bc.c3-d0w146hm/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-959go3bc.c3-d0w146hm/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-959go3bc.c3-d0w146hm/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-959go3bc.c3-d0w146hm/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

test_cmd_scope: full-suite.
test_exec_mode: remote-exec.
test_counts: PASS=167240 FAIL=0 SKIP=630 (top-level result lines summed over 607 logs, one result per job; repeated tests across jobs count again).
test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-959go3bc.c3/evidence/remote/logs`.

| Phase | Terminal result actions | Fresh remote actions |
|---|---:|---:|
| unit | 452 | 452 |
| acceptance | 26 | 26 |
| integration-packages | 97 | 97 |
| integration-full | 17 | 17 |
| integration-latency | 1 | 1 |

All phase BEP predicates have window_ok=true, zero cached-remotely/cached-locally/other-strategy results and zero retries. Total fresh remote actions: 593. farm_test_seconds: 13176.754.

diff_tests_executed:

```text
diff_tests_executed:
  TestPreCommitFailsClosedWhenGoBlockStagesSpecAsSideEffectAndNpmAbsent PASS (unit-ee115c844954da53d34d.log)
  TestPreCommitStagesEveryFileGenschemaWrites PASS (unit-81d8a9af827e251f6b12.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
```

skip_inventory: package-associated events include 103 environment-absence and 511 other entries (top-level subset 56 and 252); these have a different scope from the reader's 630 top-level result lines. The canonical floor re-executed the environment-absence parents by package. All 14 supplemental steps exited zero, including beadstest, Darwin compilation and runner self-tests. Remaining non-owned skips cover optional providers/services, live/opt-in scenarios, platform paths and subprocess helper entry points; none changes either owned test's PASS. The only changed Go hunks belong to the two passing test bodies; no shared/helper hunk changed. Full names, reasons and top-up results remain in execution.json and floor logs.

owned_topup: none needed (both owned tests passed in the unit phase).
floor_topup: complete=true; all 14 steps rc=0; remote slot released before host checks.
latency_leg: complete=true, result=measured; both TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget PASS on attempt 1 with GATE_FARM_PROBE verdict=clear (max load1=25.53, threshold=50, six readings, zero over-threshold).
heavy_mode: none.
split_strict: not-required; none of the 17 workflow storage globs matched; ok=true.
delta_gate: shadow, decision=full, applied=false, reason=not-gate-pr.
failure_attribution: none (zero failures).
waiver_ref: none.
platform_lane_log: n/a (no Windows-only diff-owned test).
ci_lane_run: n/a (no CI job/matrix/timeout/required-list change).

admission: `{"class":"remote","floor_gib":25.0,"free_gib":52.63663864135742,"waited_seconds":0.001,"cap":2}`.
rbe_state: `{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}`.
fallback_reason: none.

The complete execution record is `/var/tmp/gc-heavy-gate/runs/ga-959go3bc.c3/evidence/execution.json`; its compact summary is `/var/tmp/gc-gate-ga-959go3bc-20261216.z8nlx8g9/execution-compact.json`. After the producer and notification watcher stopped, the completed C3 directory was moved to its canonical path with 1,895 regular files SHA256-verified unchanged. Absolute old paths inside raw records map through `/var/tmp/gc-gate-ga-959go3bc-20261216.z8nlx8g9/c3-relocation.json`; no result was rewritten or stitched into this run.

## Required CI jobs

ci_required_closure: `python3 ci_required_triggers.py /var/tmp/gc-merge-validate.wtoYF4Dv fddac02db445954ba307b13e1ed1b73ff58a2f07 239ed7ec8d357630e9375e04d3df46ce7650340b fork`; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; "6 LEAF jobs need a status". The full tool output is `/var/tmp/gc-gate-ga-959go3bc-20261216.z8nlx8g9/ci-closure.txt`; check is an AGGREGATOR over these LEAF jobs.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Own read-only runner_policy.py command; EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH=; rc=0; /var/tmp/gc-gate-ga-959go3bc-20261216.z8nlx8g9/ci-runner-policy.log |
| changes | LOCAL-PASS | ci_required_triggers.py at the merged workflow; rc=0; /var/tmp/gc-gate-ga-959go3bc-20261216.z8nlx8g9/ci-closure.txt |
| credential-provider-windows | NOT-TRIGGERED | needs.changes.outputs.credential_provider == 'true': no match (tool row) |
| pack-gate | NOT-TRIGGERED | needs.changes.outputs.packs == 'true': no match (tool row) |
| windows-lane | LOCAL-PASS | Exact Windows, nogo-analyzer and Darwin build/test-compilation commands; rc=0; /var/tmp/gc-gate-ga-959go3bc-20261216.z8nlx8g9/ci-windows-stdout.log and ci-windows-stderr.log |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual runner_windows=blacksmith-4vcpu-windows-2025; independently computed reach: none; /var/tmp/gc-gate-ga-959go3bc-20261216.z8nlx8g9/native-windows-reach.json |

The Linux cross-compile job ran the workflow's commands exactly:

```bash
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
(cd tools/nogo
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
)
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

These are compilation contracts; native Windows test execution remains deferred. Each build lane ran detached through fresh-tree-run, load-gate-run and isolated-test-run on the pinned merge. Credential-provider Windows reach was empty (rc=0); the native Windows lane's independent GOOS=windows/GOARCH=amd64/CGO_ENABLED=0 closure covered 98 module package directories from its two package lists, explicit herdr test and Windows selection helper, and reached neither changed path. Commands and closure are retained in `/var/tmp/gc-gate-ga-959go3bc-20261216.z8nlx8g9/native-windows-reach-command.json` and native-windows-reach.json.

windows_reach: credential-provider-windows=none; windows-lane-test=none.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.

Gate PASS authorizes opening the PR. Merge requires CI / required green on the exact PR head and success for its native Windows job.

## Load evidence

```text
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.69 run_max_load=14.79 run_mean_load=13.84 run_readings=8 wait_first_load=20.00 wait_max_load=20.00 wait_mean_load=16.89 wait_readings=8 read_errors=0
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=32.62 run_max_load=40.90 run_mean_load=39.79 run_readings=3 wait_first_load=30.94 wait_max_load=32.97 wait_mean_load=22.58 wait_readings=61 read_errors=0
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=83.43 run_max_load=86.43 run_mean_load=86.43 run_readings=1 wait_first_load=40.26 wait_max_load=83.43 wait_mean_load=44.61 wait_readings=61 read_errors=0
C3 outer: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=67.66 run_max_load=104.42 run_mean_load=75.11 run_readings=60 wait_first_load=67.66 wait_max_load=67.66 wait_mean_load=67.66 wait_readings=1 read_errors=0
CI crosscompile: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1651 wait_timed_out=0 run_start_load=14.91 run_max_load=22.91 run_mean_load=18.53 run_readings=9 wait_first_load=70.96 wait_max_load=70.96 wait_mean_load=30.08 wait_readings=56 read_errors=0
C3 native floor: {"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":85.71,"run_max_load":86.22,"run_mean_load":79.67,"run_readings":11,"wait_first_load":79.33,"wait_max_load":104.47,"wait_mean_load":89.52,"wait_readings":21,"read_errors":0}
```

The format and native/CI waits used their recorded bounds. A bounded timeout is recorded as such and is not itself a failing test. All commands above returned their own passing verdicts.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-959go3bc.c3/evidence
