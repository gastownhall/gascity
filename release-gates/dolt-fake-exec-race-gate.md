# Dolt executable-fixture race release gate

**Verdict:** **PASS**

- Evaluated: 2026-12-22T01:30:24Z; deploy bead `ga-09ynm96z`; build `ga-4xd4ctpb`; review `ga-7z6vgifc`.
- Reviewed source: `be161595bec80192df5c1f21239b9caf21142981`; resolved against the repository object store.
- Deploy mode: remote; push remote: fork; PR base: main.
- Gate base: `ec2eaeb403b3dd818f5f517e9e2257c8d594cbbc`.
- Materialized and tested merge: `e5b7dca44b9cf8c9c0ff8500b65c09838c8fd75a`.
- `merge_state: clean (origin/main@ec2eaeb403b3dd818f5f517e9e2257c8d594cbbc)`.
- `gate_base_kind: current-tip`.
- `merge_validation: merge result built and vetted here`.
- Source scope: ten test files in `examples/bd/dolt`, +47/-23.
- Canonical criteria: pack release-gate-criteria fragment and repository TESTING.md;
  this repository has no `docs/PROJECT_MANIFEST.md`.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS: reviewer ga-7z6vgifc approved exactly the resolved source above; style/security/spec findings have no blocker. No carryover or reviewer-added commit. |
| 2 | Acceptance criteria | PASS: A1–A6 independently checked below; recorded CI failure verified and required race loops completed. |
| 3 | Tests | PASS: full-scope criterion-3 validator true, exit 0; kept logs independently read; 168118 PASS, 0 FAIL, 630 SKIP. Both diff-owned tests passed. All six required-CI leaf jobs accounted below. |
| 4 | High review findings | PASS: zero unresolved high findings in the exact-head review. |
| 5 | Clean final branch | PASS: source index/worktree clean before this record; publication includes only the reviewed source and this gate record, with a clean-checkout push guard. |
| 6 | Merge state and build | PASS: clean merge above built with `bazel build --config=remote-exec --noremote_local_fallback //...`, exit 0; nogo/vet included. |
| 7 | Single feature theme | PASS: executable test-fixture publication in one package; ancestry scope accepts only deploy/build lineage. No stack, cascade, or ID-free binding. |

## Acceptance evidence

- A1: audited all 128 direct `os.WriteFile` sites: 106 mode 0644,
  21 mode 0600, one protected helper accepting the caller's mode. All 23
  executable-publication callers use the protected helper, including integration
  fixtures and the shared fake gc/bd/dolt/mktemp/script writers. No other
  Create/OpenFile/Link writer or executable Chmod exists. The sole Rename moves
  an already-closed protected fake; io.Copy drains stdout into bytes.Buffer.
- A2/A4: actual pinned Go is go1.27.5. Its syscall acquireForkLock holds the
  write side across fork; the helper's read lock covers open/write/close and
  releases by defer. Its critical section starts no process, callback, or nested
  ForkLock acquisition. A child forked before the interval cannot inherit a
  descriptor opened within it.
- A3/A6: inspected complete source diff: fixture calls, one helper, stdlib import.
  Existing assertions, names, tags, fake bodies, and parallelism preserved.
  No production, dependency, runner, process/sleep/server/listener, environment,
  CWD, resource-ledger, or complexity-baseline growth.
- A4: independently retrieved CI run 50818636272/job 156835268413 at the
  recorded original head. The log contains the named
  TestPullSQLSoleNonLocalRemoteWithAllowFlagProceeds FAIL and Text file busy.
  Earlier run 47494902417/job 145595760756 remains recorded provenance.
  No fresh pre-fix reproduction is claimed.
- A5: focused race pair exactly 50 PASS each; whole package race count=3,
  parallel=8, followed by the integration-configured package with the same
  race/count/parallel flags. Aggregate: 5287 PASS, 0 FAIL, 0 SKIP; zero ETXTBSY,
  Text file busy, DATA RACE. Integration-owned Compact test: 3 PASS.
- A5 commands use `--@rules_go//go/config:race=true`,
  `--test_env=GO_TEST_WRAP_TESTV=1 --test_output=all`; pair uses an anchored
  two-name filter and disabled sharding; whole-package runs preserve six shards.
  These are acceptance checks in addition to the full-scope suite.
- Hook configuration: `make check-hooks` passed; pre-commit remains active.
- Acceptance proof: `/var/tmp/gc-heavy-gate/runs/ga-09ynm96z.c3/proof/acceptance/`
  (raw original CI log, race output, exact named counts).

## Fast lane

- Format: changed-Go gofmt and `git diff --check` PASS.
- Policy: full `make lint` recipe (Bazel nogo_fix, remote-exec, no local fallback)
  plus check-release-dist-ignore, check-routed-test-rows,
  check-split-topology-rows, and check-residency-boundary PASS.
- Drift: `BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync`,
  then `git diff --exit-code`, PASS.
- Independent fresh view for each lane; suite scratch unchanged. Logs:
  `/var/tmp/gc-gate.ga-09ynm96z.alXPqA/fast/units/`.
- Known-red precheck: proceed; check-routed-test-rows green, tracker ga-1ptv4jey
  stale. No policy/failure attribution used.

```
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-09ynm96z.T3NJeT head=e5b7dca44b9c tree=715b04b34a45 dir=/var/tmp/gc-fresh-tree.fjbUh6 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-09ynm96z.T3NJeT,bazel-out
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-09ynm96z.T3NJeT head=e5b7dca44b9c tree=715b04b34a45 dir=/var/tmp/gc-fresh-tree.ztmThQ modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-09ynm96z.T3NJeT,bazel-out
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-09ynm96z.T3NJeT head=e5b7dca44b9c tree=715b04b34a45 dir=/var/tmp/gc-fresh-tree.nosXxs modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-09ynm96z.T3NJeT,bazel-out
```

## Full-suite evidence

`test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-09ynm96z.T3NJeT --base ec2eaeb403b3dd818f5f517e9e2257c8d594cbbc --bead-json /var/tmp/gc-heavy-gate/runs/ga-09ynm96z.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-09ynm96z.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-09ynm96z.c3/evidence`

- `test_cmd_scope: full-suite`; `test_exec_mode: remote-exec`;
  `criterion3_valid: true`; `exit_code: 0`.
- Farm enabled for verified internal provenance. Every phase forces uncached
  tests and no local fallback. Unit runs make -k check; acceptance,
  integration-packages, full integration, and isolated latency follow.
- `test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-09ynm96z.c3/evidence/remote/logs`: 608 retained logs;
  independently re-read with gate-test-evidence-lane.py.
- `test_counts: PASS=168118 FAIL=0 SKIP=630`.
  These are top-level result events summed across jobs, including local top-ups.
- `test_exec_bep: /var/tmp/gc-heavy-gate/runs/ga-09ynm96z.c3/evidence/remote/*.evidence.json`.

| Phase | Results | Remote | Cached | Retries | Window valid |
|---|---:|---:|---:|---:|---|
| unit | 452 | 452 | 0 | 0 | True |
| acceptance | 26 | 26 | 0 | 0 | True |
| integration-packages | 98 | 98 | 0 | 0 | True |
| integration-full | 17 | 17 | 0 | 0 | True |
| integration-latency | 1 | 1 | 0 | 0 | True |

- `farm_test_seconds: 11505.462`.
- `rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}`.
- `admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 947.2714614868164, "waited_seconds": 0.001}`.
- `fallback_reason: none`; `heavy_mode: none`.
- `diff_tests_executed: TestHealthOrphansFromCleanupAuthority PASS;
  TestCompactScriptRunnerDoesNotBlockOnPipeHeldByLeakedChild PASS`.
- `skip_inventory: /var/tmp/gc-heavy-gate/runs/ga-09ynm96z.c3/evidence/execution.json`.
  No skip belongs to examples/bd/dolt. All changes are test-only helpers in that
  package; other test binaries cannot import them. Existing platform, opt-in,
  and environment skips are retained by name/reason; every environment-absence
  group received a local top-up. Additional non-owned top-up skips are inventoried.
  Neither changed test skipped.
- `floor_topup: complete, all 14 steps exit 0`; logs
  `/var/tmp/gc-heavy-gate/runs/ga-09ynm96z.c3/evidence/remote/floor-logs`.
- `owned_topup: none needed`; `platform_lane_log: n/a (no Windows-only owner)`.
- Local floor load: `{"read_errors": 0, "run_max_load": 18.13, "run_mean_load": 14.99, "run_readings": 7, "run_start_load": 12.42, "threshold": 15, "wait_first_load": 12.42, "wait_max_load": 12.42, "wait_mean_load": 12.42, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}`.
- Race-check load: threshold=15 waited_seconds=270 wait_timed_out=0
  run_start_load=14.77 run_max_load=18.00 run_mean_load=14.24 run_readings=11.
- Latency: both named budgets PASS, clear farm probe, threshold=50,
  waited=0s, start load1=16.63, observed max_load1=23.22. Full integration
  excludes these names; the dedicated lane accounts for them.
- `split_strict: not-required; no storage-path glob touched; ok=true`.
- `delta_gate: shadow/full, reason=not-gate-pr, applied=false`.
- `ci_lane_run: n/a (no CI-config change)`.
- `failure_attribution: none`; `waiver_ref: none`.
- Full execution packet SHA256: `02de831e37ae22c97bbf40d895280bc40277e130aff2e0c1ecedb4560d6338e4`;
  file `/var/tmp/gc-heavy-gate/runs/ga-09ynm96z.c3/evidence/execution.json`.

## Required-CI job accounting

`ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-09ynm96z.T3NJeT ec2eaeb403b3dd818f5f517e9e2257c8d594cbbc be161595bec80192df5c1f21239b9caf21142981 fork`

Workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; six LEAF jobs. Closure retained at
`/var/tmp/gc-heavy-gate/runs/ga-09ynm96z.ci-required/closure.txt`; aggregator jobs take no status.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact runner_policy.py command, EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH empty; exit 0; runner-policy.log/out under account directory. Linux and Windows runner output names inspected. |
| changes | LOCAL-PASS | Closure command above, exit 0, same merged workflow and source diff. |
| credential-provider-windows | NOT-TRIGGERED | Closure row: credential_provider filter false. |
| pack-gate | NOT-TRIGGERED | Closure row: packs filter false. |
| windows-lane | LOCAL-PASS | Exact Windows build/test compilation, tools/nogo analyzer build/test compilation, and Darwin build/test compilation commands; exit 0; retained proof/windows-lane/output.txt. Compilation only; native Windows tests remain deferred. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to Windows 2025. Own GOOS=windows file selection excludes all ten changed unix tests; no changed non-test input. |

- Cross-compile job used its own fresh view, load gate, isolation wrapper, and
  detached service; load threshold=15 waited_seconds=30 wait_timed_out=0
  run_start_load=14.74 run_max_load=19.38 run_mean_load=16.34 run_readings=6.
- `windows_reach: none` for credential-provider and native Windows test code.
  Credential closure probe exited 0 with no changed input; independent native
  package selection retained at `/var/tmp/gc-heavy-gate/runs/ga-09ynm96z.ci-required/native-windows-files.json`.
- `deferred_to_pr_ci: windows-lane-test (non-linux-runner)`.
- `not_covered: none`.
- This PASS authorizes PR publication. Merge requires CI / required and the
  deferred native Windows job green on the PR head.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-09ynm96z.c3/evidence
