# Release gate: managed Dolt port-owner uncertainty

**Verdict:** **PASS**

Evaluated 2026-12-27T14:07:29.930566+00:00 for ga-7evi74vr; build ga-1r7b2tx0, review ga-cvv1exhw. This gate authorizes publication onto the existing draft PR [#9938](https://github.com/gastownhall/gascity/pull/9938). Merge authority remains MPR, and the deferred Windows job must succeed before merge.

- reviewed_source: `46d9c49260382ba6e3bad901f21c2a8f7073cb64` (resolved commit; branch names are provenance only)
- deploy_mode: remote; push_remote: fork; target: `deploy/ga-143gpzd2-gate`
- gate_base_sha: `d485bc27a20ed275c700351265be46db8b164af7`; gate_base_kind: current-tip
- gate_merge_head: `d0ac135ea4f42c12494ecff16e8f1dca5ec8064f`
- merge_state: clean (`origin/main@d485bc27a20ed275c700351265be46db8b164af7`); conflicts: none
- merge_validation: clean canonical merge built and tested; the merge authority must verify current merge/CI state and match the exact published head.
- waiver_ref: none; failure_attribution: none

| # | Criterion | Result | Evidence |
|---|-----------|--------|----------|
| 1 | Review PASS present | PASS | ga-cvv1exhw reviewed all seven commits through the exact source above; zero blocking security/style/spec findings. No carryover or branch-tip substitution. |
| 2 | Acceptance criteria met | PASS | Independent code inspection plus all ten owned tests verify the named-own/named-other/nobody/unknown matrix, native-identity fallback, immediate refusal, timeout diagnosis and incomplete lsof runs. Reporter credit remains in the reviewed source. The separate stage-delivery checks (same PR, fast-forward publication and mayor notification) are verified in this bead after publication and before the final handoff. |
| 3 | Tests and required CI accounting | PASS | Fresh complete remote suite, passing strict-store workflow, complete native floor, all owned tests PASS by name, unchanged SKIPs measured below, and all six CI leaves accounted for. Windows runtime remains deferred to PR CI. |
| 4 | No unresolved HIGH review findings | PASS | Review has zero HIGH findings; its two low observations do not block acceptance. |
| 5 | Final branch clean | PASS | Source and canonical test tree were clean; the only deployment addition is this record. Final status is read back clean after committing it and before publication. |
| 6 | Merge state recorded; builds and vets | PASS | Evaluated first: clean merge onto the pinned base, `bazel build --config=remote-exec --noremote_local_fallback //...`, terminal rc=0. Raw receipt `/var/tmp/gc-gate-ga-7evi74vr-20261227.L1yUcDEl/criterion6-output.stdout` and `.stderr`. |
| 7 | Single feature theme | PASS | Net change is managed-Dolt listener/process ownership and readiness, its tests/BUILD entry, and the preceding gate record. No independent feature or internal-doc contamination. |

## Fast lane and scope

The manifest `docs/PROJECT_MANIFEST.md` is absent. Repository Makefile/TESTING.md, current workflows and the pack release criteria supplied the commands. The actual build contract does not name `make complexity-check`; no new requirement is inferred.

Format, policy/lint and generated drift passed before suite launch, each in an independent fresh view of the canonical merge at the pinned base. Commands were `run-pinned-lint.sh -- make fmt-check` (golangci-lint pin/resolved 2.14.0, mismatch=false), remote `make lint`, all four `make check` shell guards, `make check-hooks` (`.githooks` active), and `BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync` followed by `git diff --exit-code`. All returned 0. Retained receipts and hash manifest: `/var/tmp/gc-gate-ga-7evi74vr-20261227.L1yUcDEl/proof/completed-fast-lanes/`. Generated BUILD files have no drift. CI-config diff: none; ci_lane_run: n/a. Ancestry scope receipt: `/var/tmp/gc-gate-ga-7evi74vr-20261227.L1yUcDEl/ancestry-scope.stdout` and `.stderr`.

Ordinary bounded load waits expired without changing scope or claiming a waiver:

| Lane | load_threshold | load_waited_seconds | load_wait_timed_out | run_start_load | run_max_load | run_mean_load | run_readings |
|------|---------------:|--------------------:|--------------------:|---------------:|-------------:|--------------:|-------------:|
| format | 15 | 1801 | 1 | 32.06 | 34.31 | 32.62 | 10 |
| policy | 15 | 1801 | 1 | 30.95 | 35.31 | 35.23 | 2 |
| generated drift | 15 | 1801 | 1 | 39.62 | NA | NA | 0 |
| native floor | 15 | 600 | 1 | 50.27 | 80.26 | 68.06 | 19 |
| native base comparison | 15 | 601 | 1 | 43.66 | 60.93 | 54.46 | 7 |
| CI cross-compilation | 15 | 1801 | 1 | 43.04 | 74.70 | 61.81 | 20 |

C6 used the farm classifier's `verdict=no-wait class=farm reason=executor-rc`; the suite's remote admission is separate from the native floor. Full wait/run readings remain in raw receipts. Heavy classification: mode=none. Known-red precheck proceeded: all merge-tree shell guards passed.

## Criterion 3: complete fresh run

test_cmd_scope: full-suite
test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.c3-evidence-2/evidence/remote/logs`
test_exec_mode: remote-exec
test_exec_bep: `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.c3-evidence-2/evidence/remote/{unit,acceptance,integration-packages,integration-full,integration-latency}.bep.json`

The canonical `gate-criterion3.sh` chain ran in the isolation wrapper as a detached service. Each phase used `BAZEL_FLAGS="--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=<phase>.bep.json"` and `NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec"`:

1. `env -u MAKEFLAGS -u GNUMAKEFLAGS -u MFLAGS -u MAKELEVEL -u MAKEOVERRIDES -u MAKEFILES LANGUAGE=C make -k check` (the Makefile runs full `bazel test //...`).
2. `bazel test $BAZEL_FLAGS --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests`.
3. `bazel test $BAZEL_FLAGS --config=integration //test:integration_packages`.
4. `bazel test $BAZEL_FLAGS --config=integration --test_arg=-test.v --test_arg=-test.skip=<latency-regex> //test/integration:integration_test`.
5. `bazel test $BAZEL_FLAGS --config=integration --test_arg=-test.v --test_filter=<latency-regex> --test_sharding_strategy=disabled --run_under=<gate-farm-probe> //test/integration:integration_test`.

The regex and exact worker probe came from `gate-latency-tests.txt` and `gate-rbe-phase.sh`; their expanded argv and probe hash are retained in the phase stdout. No hand-picked subset replaced a suite. BEP predicates verify every result remote, uncached, attempt 1, in its phase window, with a terminal verdict: unit319 targets/453 result shards, acceptance8/26, integration-packages41/96, integration-full1/17, latency1/1.

Mandated `gate-test-evidence-lane.py` reader rc=0, reading 607 retained logs. Counts below are top-level column-0 result lines summed over jobs; repeated tests count per job and subtests are not counted:

```text
test_counts: PASS=170951 FAIL=0 SKIP=626
diff_tests_executed:
  TestCheckManagedDoltPortOwner PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-637c74c578a2b17fc654.log)
  TestCheckManagedDoltPortOwnerAnswers PASS (integration-packages-e5330b8c981927473156.log, unit-423c6a0da1986b90e9a7.log)
  TestConfirmManagedDoltStillReadyFailsWhenPortHolderChanged PASS (integration-packages-b72a67a2f9444af705e3.log, unit-27b23e708b477fce4dad.log)
  TestFindPortHolderPIDFromLsofRuns PASS (integration-packages-821a75e4a503601af052.log, unit-abd97d2cb9b450225d57.log)
  TestFindPortHolderPIDFromLsofWithoutLsofIsUnknown PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-752a0bf25b15b465517a.log)
  TestLsofRunError PASS (integration-packages-9326181a736eb30b71ca.log, unit-fd986cf5bab8709b8d45.log)
  TestProcPortOwnerUnknown PASS (integration-packages-e4245ddf6a37030111bc.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestWaitForManagedDoltReadyRefusesPortHeldByAnotherProcess PASS (integration-packages-830685c60d0c2dd88567.log, unit-3d6d3036a2f5902472b5.log)
  TestWaitForManagedDoltReadyRefusesUnownedProcessAtOnce PASS (integration-packages-12697e2ea0d32c278115.log, unit-d9e667428f972d067bd3.log)
  TestWaitForManagedDoltReadyTimeoutNamesOwnerCheckReason PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-1ab526405ace21879f85.log)
GATE_TEST_EVIDENCE_RESULT ok: 10 diff-owned tests verified by name
```

No external lane was claimed. No owned test skipped or failed. platform_lane_log: n/a (no Windows-tagged owned parent); platform-neutral injected cases cover unsupported native identity.

The separate strict-store lane was required by `cmd/gc/BUILD.bazel`: both queue workflow targets ran, 30 shards. The workflow's ratchet/verdict passed with zero new failures, zero missing reports and zero ratchet failures. Its raw reader reports PASS=21415 FAIL=385 SKIP=155: those are baseline-known failures judged by that workflow, not hidden or folded into the standard-suite counts. All ten owned tests also PASS in this lane. Retained strict workflow evidence: `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.c3-evidence-2/evidence/remote/split-strict/`; owned read: `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.c3-evidence-2/proof/split-owned-read/`.

The native floor completed all 14 steps with rc=0: environment-absence package probes, beadstest, real user-systemd StartDrift, Darwin compile and runner/lock self-tests. StartDrift restarted in 700ms against its 15s budget; no step was deferred. Full step commands, SKIPs, logs and load are in `floor-topup.json`; raw logs are retained in `floor-logs/`. owned_topup: [] (not needed).

Compact execution record (large inventories are pointers, never pasted as substitutes for the evidence):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.c3-evidence-2/evidence/remote","gate_base":"d485bc27a20ed275c700351265be46db8b164af7","gate_head":"46d9c49260382ba6e3bad901f21c2a8f7073cb64","admission":{"class":"remote","floor_gib":25.0,"free_gib":126.63397979736328,"waited_seconds":0.002,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"d485bc27a20ed275c700351265be46db8b164af7","head":"46d9c49260382ba6e3bad901f21c2a8f7073cb64","merge":"d0ac135ea4f42c12494ecff16e8f1dca5ec8064f","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"a3066788e5214cddc44106b720bc4950011105a80217887622b9cb09da18ba2a"},"test_exec_bep":{"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1692.668},"farm_test_seconds":15517.931,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":69.154,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=12.68 load5=13.72 load15=25.04 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=12.68 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 11.03 13.25 24.53 8/1048 41293"],"window":{"readings":8,"max_load1":"12.68","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":45027}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.c3-evidence-2/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":50.27,"run_max_load":80.26,"run_mean_load":68.06,"run_readings":19,"wait_first_load":55.84,"wait_max_load":67.52,"wait_mean_load":58.39,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":507,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":610,"bytes":223400}}}}
```

Full record: `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.c3-evidence-2/evidence/execution.json`, sha256 `c248e4649509b146fa8766ca79b3a5fa5b3d2adb04fd93caa21edf70524ddc7e`. Raw suite receipt: `/var/tmp/gc-gate-ga-7evi74vr-20261227.L1yUcDEl/fresh-c3-receipt.stdout` and `.stderr`; full per-phase commands: execution.json `test_cmd` plus each phase stdout. skip_inventory: `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.c3-evidence-2/evidence/remote/skip-inventory.json` (610 full-name entries:507 other,103 environment-absence; native-floor additions stay separately recorded).

### SKIP justification

All SKIPs are not owned. Retained audit `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.c3-evidence-2/proof/skip-audit/skips.json` maps full name, exact printed reason, phase/target, raw log and skip site, including subtests (882 records across suite, floor and strict lane). `file-explain-unchanged.txt` and `site-explain-merge.stdout` show no test-body hunk and `line_in_hunk=no` for every actual site. These inspect the canonical merge used by the gate: `shellbootstrap_live_test.go` already exists identically at the pinned base but is absent from the older reviewed-source snapshot; its identical blobs are recorded in `base-only-skip-site.json`.

Shared hunks: `cmd/gc/dolt_wait_ready_test.go:1` only; no HELPER-HUNKS in production. Named helpers are `requireProcTCPTables`, `startLiveBystander`, `listenerPort`, `portOwnerStub.install`, `lsofStubExit.Error` and `ExitCode`, plus imports and stub vars/types. There is no new TestMain/init or parallel test. `shared-helper-call-sites.txt` proves their only references are in the added test file; installed globals and PATH are restored by test cleanup. These helpers cannot make an unchanged test skip. The changed port-owner/readiness production code does not decide the observed skip guards: they are checked lane/env/platform/tool/fixture prerequisites before managed readiness, or pure in-memory topology/capability and explicit-placeholder guards. Reviewed source excerpts: `site-source-excerpts.txt`; exact reasons remain unmodified in raw logs.

Because those shared hunks are in cmd/gc, every unchanged cmd/gc SKIP was measured at the pinned base, by its full name and the original target/environment. Auxiliary named-base runs use the same tags/isolation/load wrapper; these are not another full suite and do not contribute to test_counts. Each original job is compared separately; all comparisons exit 0:

```text
unit__gc_sim_exec_test: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit__gc_test: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages__gc_test: COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
split-strict__gc_split_strict_test: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
floor-0__native-floor: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a04, head rbe-a15)
```

The account names above are actual farm-generated accounts. Only the helper's permitted comparison applies; raw logs were never normalized. Scope correction: the first comparison accidentally mixed gc_test and gc_sim_exec_test; that report is invalid, retained under `unit/INVALID-COMPARISON.txt`. Simulation's fixed target args also ignored its first filter; its passing but unscoped auxiliary output is retained, and only the corrected four-name base probe is credited. No failed test was retried to turn it green. Each corrected per-target base/head/compare record is under the corresponding `groups-v2.json` directory.

For other packages, unit and integration `go list -mod=readonly -test -deps` closures (163/165 module packages) contain no cmd/gc. Thus no changed shared/helper or production package is imported there. Their observed skips precede any CLI subprocess (tool/platform/opt-in guards, unavailable fixtures, helper-only and explicit characterization skips). All exact reasons and sites remain in the audit; no further baseline measurement is required where neither touched site nor shared/helper hunk is reachable.

### Retired first attempt

`/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.c3-evidence` stopped during unit with three workladder timeout shards, 318/319 targets passed. No named FAIL; unfinished tests were not owned and their import closure contains only workladder/testenv. The landed nine-shard fix from closed tracker ga-9yad1bw0 was already present, so follow-up condition tracker ga-b9j2vsaf was created and read-verified. Raw logs/digests and screening remain at the retired run's `proof/stopped-unit/`. Under the formula's one-fresh-complete-run rule that entire attempt was abandoned; this current complete run replaced it with no stitched phase/test evidence, timeout change, count change or failure attribution.

## Required CI closure

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-7evi74vr.REptBuhU d485bc27a20ed275c700351265be46db8b164af7 46d9c49260382ba6e3bad901f21c2a8f7073cb64 fork` (exit0); workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; `6 LEAF jobs need a status; the rest are rolled up through their needs.` Raw closure: `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.ci-required/closure.txt`.

ci_required_accounting:

| Job | Status | Evidence |
|-----|--------|----------|
| runner-policy | LOCAL-PASS | Exact workflow script with EVENT_NAME=pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH empty and GITHUB_OUTPUT set; exit0, `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.ci-required/runner-policy.log` and `.out`. |
| changes | LOCAL-PASS | Closure tool computed the exact diff filters; shared, packs and credential_provider have no matching path; exit0. |
| credential-provider-windows | NOT-TRIGGERED | Closure's credential_provider filter is false. |
| pack-gate | NOT-TRIGGERED | Closure's packs filter is false. |
| windows-lane | LOCAL-PASS | Exact Linux cross-compilation workflow commands: Windows full-module build + compile-only tests, tools/nogo analyzer build + compile-only tests, Darwin full-module build + compile-only tests; detached load-gated fresh canonical view; rc0. Script `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.ci-required/windows-lane.sh`, raw receipt `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.ci-required/proof/windows-lane/`. Compile-only is not Windows runtime test execution. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Workflow resolves a Windows runner. Exact job allowlists (including herdr extra tests) have a Windows test import closure of104 module packages; no changed file/go.mod/go.sum is in it. `/var/tmp/gc-heavy-gate/runs/ga-7evi74vr.ci-required/proof/windows-lane-test/reach.json` and raw go-list proof. No Windows runtime result is claimed. |

windows_reach: none (job-specific Windows allowlist reach computation, not the credential-provider helper).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

PR publication is fast-forward onto #9938 only, preserving its title/draft and existing description. The mayor owns the promised contributor reply and retest; the deployer sends a verified notice after publishing. Clearance is for the exact published head only. MPR must require `CI / required` green on that head and `windows-lane-test` success (or its own path-filter skip), as well as the current merge guarantee; this prepublication PASS does not satisfy those future checks.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-7evi74vr.c3-evidence-2/evidence
