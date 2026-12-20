# Kubernetes example initialization release gate

**Verdict:** **PASS**

Date: 2026-12-16 UTC. Deploy bead: ga-dtbxxvor; build: ga-4ccf48v7; review: ga-c7fz7c4s.
Reviewed deploy source: `dfc190882c7ebf8c209f7148d739968d2f2fd636`. Provenance branch `builder/ga-1mbc9945` is not a publication target.
Publish branch: `deploy/ga-dtbxxvor-gate`; source plus one gate-record commit. No rebase or merge by deployer.
Gate base: `70e9d041ee2bba32ba45bc6bba958c96b829d21a`; tested merge commit: `ea13753fcae8e7547668fb63e8a657ee612de1ea`.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — review ga-c7fz7c4s records verdict pass on 431a433ea1ec6a37911016758564942d14399849; the mechanical carryover to the pinned deploy source was recomputed and accepted. |
| 2 | Acceptance criteria met | PASS — all five acceptance criteria and complexity zero growth are accounted below. |
| 3 | Tests pass | PASS — fresh canonical full-suite result, both owned tests PASS by name, all required CI leaves accounted below. |
| 4 | No high-severity review findings open | PASS — unresolved HIGH/blocker/major findings: 0. |
| 5 | Final branch clean | PASS — publication contains reviewed changes and this record; clean status verified after the gate commit. |
| 6 | Merge state and build | PASS — clean merge at the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... exited 0 on the merged tree. |
| 7 | Single feature theme | PASS — five source files repair the Kubernetes example's copied-layout initialization and add its regression coverage. |

review_carryover_verified: `431a433ea1ec6a37911016758564942d14399849` -> `dfc190882c7ebf8c209f7148d739968d2f2fd636` mechanical-conflict patch-id 46b55bbad799a9d2b82743eb2bbb0373d9325f2d files=internal/runtime/k8s/BUILD.bazel.
merge_state: clean (origin/main@70e9d041ee2bba32ba45bc6bba958c96b829d21a)
gate_base_kind: current-tip
merge_validation: the merge authority verifies the actual merge-time tree and required CI; this PR-open gate records the pinned merged tree and never authorizes a merge.

## Acceptance evidence

- AC1: remove unsupported workspace.isolation; both shipped agent files use install_agent_hooks. The named unsupported-key regression test passes.
- AC2: current merged-tree CLI built with Bazel; copied example initialized with --no-start --skip-provider-readiness in a new private HOME. Real config show reports coder, mayor and implicit claude (3 total, 2 intended shipped agents), workspace provider claude resolved to builtin:claude.
- AC3: copied city.toml, pack.toml and agents resolve without a hidden agent patch. Named composition test validates provider references and prompt paths. CLI stdout/stderr retained at /var/tmp/gc-gate-ga-dtbxxvor-20261216.3PJrHD/acceptance-2/.
- AC4: audited owned baseline-harness artifact removed only the example-city workaround and preserved unrelated workarounds; historical full-cluster smoke ci-5sb closed after 16s, exit 0, at the original reviewed source. Its TOML semantics equal the current source. Fresh current-tree initialization was exercised separately. This is not a claim of a fresh full-cluster smoke. Harness audit and hashes: /var/tmp/gc-gate-ga-dtbxxvor-20261216.3PJrHD/harness-audit.json.
- AC5: both owned validation tests and //test/docsync:docsync_test PASS in the current suite. Existing example security settings are preserved; no contributor stack, live city, loader API or complexity baseline was changed.
- Complexity form (ii): actual base and merge complexity-check each exit 2 with byte-identical diagnostics (SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90); pinned complexity-diff exits 0, prints the exact base and no threshold changes. Logs: /var/tmp/gc-gate-ga-dtbxxvor-20261216.3PJrHD/acceptance-2/complexity-{base,merge,diff}.log. No attribution or waiver needed under the zero-growth rule.

## Criterion 3 evidence

test_cmd: canonical gate-criterion3.sh --repo /var/tmp/gc-merge-validate.GZVYrkrc --base 70e9d041ee2bba32ba45bc6bba958c96b829d21a --bead-json /var/tmp/gc-gate-ga-dtbxxvor-20261216.3PJrHD/bead-c3.json --owned /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.c3/evidence
test_cmd_scope: full-suite
The unit phase ran make -k check (bazel test //... plus shell guards); acceptance ran both acceptance targets; integration-packages ran //test:integration_packages; full integration excluded only the separate latency leg, which passed under its clear farm probe. Exact phase commands and flags are retained in execution.json and phase stdout logs.
test_counts: 167242 PASS, 0 FAIL, 630 SKIP (top-level result lines summed over 607 logs; repeated runs in different jobs count separately).
diff_tests_executed: TestExampleCityHasNoUnsupportedKeys PASS; TestExampleCityResolvesRunnableAgentsAndProvider PASS. Named results are from unit-2251cceadd8aa1870022.log in //internal/runtime/k8s:k8s_test.
Historical deferral gcg-18576385 was peek-verified; this gate discharges it with fresh execution. The six specifically deferred targets all PASSED: k8s_test, cmd/gc:gc_test, internal/beads/exec:exec_test, internal/runtime/runtimecontract:runtimecontract_test, scripts:scripts_test and test/docsync:docsync_test.
test_exec_mode: remote-exec
criterion3_valid: true
fallback_reason: none
heavy_mode: none
waiver_ref: none (gascity has no waiver path)
failure_attribution: none
ci_accounting_setup: an earlier reproduction omitted the analyzer working directory and is uncredited; the accepted workflow-derived run records each of four step exits separately.
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged diff-owned tests)

| Phase | Fresh remote result actions | Farm test seconds | Result |
|---|---:|---:|---|
| unit | 452 | 5042.009 | PASS |
| acceptance | 26 | 1532.935 | PASS |
| integration-packages | 97 | 4270.69 | PASS |
| integration-full | 17 | 2271.567 | PASS |
| integration-latency | 1 | 40.094 | PASS |

test_exec_bep: 593/593 result actions executed remotely; cached-remotely=0, cached-locally=0, other-strategy=0, retried=0; every phase start window and terminal verdict validated. Files: /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.c3/evidence/remote/<phase>.bep.json and <phase>.evidence.json.
rbe_state: worker-env tree and origin/main sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021; RC marker present, kill switch absent, certificate valid to 2027-01-09.
admission: remote; disk floor 25 GiB, free 54.565 GiB, cap 2, waited 0.001s. Slot released before the local floor.
farm_test_seconds: 13157.295
delta_gate: shadow, full decision, not-gate-pr; no narrowing applied.
split_strict: not required, no storage-path glob touched; ok=true.
owned_topup: none needed.
floor_topup: complete, 14/14 steps exit 0; all remote environment-absence skips retried by package, beadstest, Darwin compile and both runner self-tests included. Raw /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.c3/evidence/remote/floor-topup.json and floor-logs/ retained.
latency_leg: complete, probe clear, both configured budget tests PASS by name; no latency test ran in the main integration leg. Raw /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.c3/evidence/remote/latency-leg.json.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 10.19
run_max_load: 16.09
run_mean_load: 15.45
run_readings: 8
These load fields describe the native floor; remote admission has no local load wait. Each fast/CI/base lane retains its own LOAD_GATE_SUMMARY.

skip_inventory: /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.c3/evidence/remote/skip-inventory.json; full classifications in execution.json. Retained skips are non-owned lane guards, unsupported contracts/platform fixtures, opt-in/live-tool fixtures, and placeholders; native absence top-ups are inventoried separately. No owned test skipped.
skip_justification: all 319 printed skip sites are UNCHANGED with no unresolved mapping. SHARED-HUNKS is confined to the new example_city_test.go helpers, called by the two new tests. The conservative import-closure audit selects cmd/gc and internal/runtime for same-name base measurements; all their affected jobs and the native cmd/gc top-up match the pinned base. Other skip packages cannot import those new test-only helpers; no production Go changed. Audit: /var/tmp/gc-gate-ga-dtbxxvor-20261216.3PJrHD/skip-sites-merged.txt, skip-reach.json and base-skips/.
Base compare summaries (same commands/tags/environments, narrowed only by test name):

```text
COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a01, head rbe-a05)
```

policy_lane: PASS — make lint with remote nogo, check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary, check-hooks. Formatting PASS via pinned make fmt-check. Logs: /var/tmp/gc-gate-ga-dtbxxvor-20261216.3PJrHD/fast-{format,policy}.log.
drift_lane: PASS — BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code. Ran in a separate fresh view; /var/tmp/gc-gate-ga-dtbxxvor-20261216.3PJrHD/fast-drift.log.

Fast lane and base measurement execution (each in its own fresh view):

```text
format: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.GZVYrkrc head=ea13753fcae8 tree=abbbfcade44d dir=/var/tmp/gc-fresh-tree.zT6teW modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.GZVYrkrc,bazel-out,bazel-testlogs
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=631 wait_timed_out=0 run_start_load=14.07 run_max_load=14.60 run_mean_load=13.82 run_readings=7 wait_first_load=25.56 wait_max_load=26.65 wait_mean_load=20.22 wait_readings=22 read_errors=0
policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.GZVYrkrc head=ea13753fcae8 tree=abbbfcade44d dir=/var/tmp/gc-fresh-tree.F9EewD modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.GZVYrkrc,bazel-out,bazel-testlogs
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.00 run_max_load=13.89 run_mean_load=13.89 run_readings=1 wait_first_load=13.00 wait_max_load=13.00 wait_mean_load=13.00 wait_readings=1 read_errors=0
drift: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.GZVYrkrc head=ea13753fcae8 tree=abbbfcade44d dir=/var/tmp/gc-fresh-tree.IepXnh modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.GZVYrkrc,bazel-out,bazel-testlogs
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.47 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.47 wait_max_load=13.47 wait_mean_load=13.47 wait_readings=1 read_errors=0
job-0: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.36 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.36 wait_max_load=12.36 wait_mean_load=12.36 wait_readings=1 read_errors=0
job-1: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.20 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.20 wait_max_load=13.20 wait_mean_load=13.20 wait_readings=1 read_errors=0
job-2: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.08 run_max_load=17.63 run_mean_load=17.52 run_readings=2 wait_first_load=14.08 wait_max_load=14.08 wait_mean_load=14.08 wait_readings=1 read_errors=0
job-3: LOAD_GATE_SUMMARY threshold=15 waited_seconds=120 wait_timed_out=0 run_start_load=14.45 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=17.00 wait_max_load=17.00 wait_mean_load=15.85 wait_readings=5 read_errors=0
job-4: LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.45 run_max_load=15.28 run_mean_load=14.55 run_readings=2 wait_first_load=15.40 wait_max_load=15.40 wait_mean_load=14.93 wait_readings=2 read_errors=0
```

## Required CI leaves

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.GZVYrkrc 70e9d041ee2bba32ba45bc6bba958c96b829d21a dfc190882c7ebf8c209f7148d739968d2f2fd636 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status. Raw /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.ci-required/closure.txt. Runner expressions resolved through runner-policy.out to Blacksmith Linux and Windows hosts; check/ci-required are aggregators.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= python3 .github/workflows/scripts/runner_policy.py; rc 0; /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.ci-required/runner-policy.log and .out |
| changes | LOCAL-PASS | Closure tool exits 0; all packs/credential_provider/shared filters no match; suite_mode filtered. |
| credential-provider-windows | NOT-TRIGGERED | Closure: NON-LINUX; needs.changes.outputs.credential_provider == 'true'; no match. |
| pack-gate | NOT-TRIGGERED | Closure: needs.changes.outputs.packs == 'true'; no match. |
| windows-lane | LOCAL-PASS | Exact four workflow commands: Windows build, test compile, analyzer build/test compile, macOS build/test compile. Fresh view/load/isolation/detached; rc 0; step evidence /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.ci-required/windows-lane-2-steps.json. Script /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.ci-required/windows-lane-2.py (workflow-derived commands and working directories, four recorded step exits); raw logs /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.ci-required/windows-lane-2/units/gate.w1.{stdout,stderr}.log. These commands compile tests; they do not execute native Windows/macOS tests. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Requires Blacksmith Windows 2025. Job-specific Windows/CGO=0 closure of its allowlist plus explicit herdr/selector steps computed at the merge; /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.ci-required/windows-native-reach.json. |

windows_lane_execution:

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.GZVYrkrc head=ea13753fcae8 tree=abbbfcade44d dir=/var/tmp/gc-fresh-tree.cXpcnD modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.GZVYrkrc,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=90 wait_timed_out=0 run_start_load=14.85 run_max_load=21.50 run_mean_load=18.11 run_readings=7 wait_first_load=17.47 wait_max_load=17.47 wait_mean_load=16.16 wait_readings=4 read_errors=0
```

windows_reach: credential-provider helper rc0/none; windows-lane-test's own closure conservatively reaches internal/runtime/k8s/BUILD.bazel and example_city_test.go. Whole-tree Windows test compilation above covers these inputs; no owned test is tagged Windows-only.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
This PASS authorizes opening the PR. Merge only when CI / required is green on the exact PR head and the deferred native Windows job succeeds.

Evidence root: /var/tmp/gc-gate-ga-dtbxxvor-20261216.3PJrHD. Raw per-job logs are retained.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.c3/evidence/remote/logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.c3/evidence/execution.json; SHA256 6eaa5a8d0f27c10f93b5247b18e3ac0ffd8137df0972c163d75185eac2f9c8a9
No raw evidence is deleted.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-dtbxxvor.c3/evidence
