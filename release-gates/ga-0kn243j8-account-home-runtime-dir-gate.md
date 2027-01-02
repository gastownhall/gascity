# Account-home runtime directory release gate

**Verdict:** **PASS**

bead: ga-0kn243j8
review: ga-atjlcsol (PASS at the exact source; no carryover)
deploy_mode: remote
reviewed_commit: 6d42d3c7c4070dbfb97c10febd6c1ba1d6995773
base_ref: origin/main
base_sha: 5568fd28150e99af826a714e4784adc8532ba537
merge_state: clean
merge_commit: d35db6abed8932344b3e13a6d8e23f575b398a27
merge_tree: 1764f7c10e985897a20ccc1119200c5c489d0d72
merge_validation: C6 built the canonical merged tree with hooks disabled for its scratch commit; the deploy source remains the reviewed SHA. Merge-time integration remains governed by the documented merge-time guarantee and the merge authority.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Review ga-atjlcsol records PASS at the resolved reviewed commit above; source and review metadata agree. |
| 2 | Acceptance criteria met | PASS | Account-default GC_HOME keeps the XDG runtime directory across launcher HOME changes; custom GC_HOME remains isolated. Error/blank account lookup preserves the released fallback. Relative/symlink defaults, service names, fixture restoration and provider delegation checked. All 23 owned tests PASS. Four existing files, 309 changed lines within the 400-line envelope; production confined to internal/supervisor/config.go. Complexity zero growth independently measured below. |
| 3 | Tests pass | PASS | Full canonical gate-criterion3.sh completed exit 0, full-suite, fresh remote execution, all native floor steps and required split-strict lane PASS. Format/policy/generated drift passed first. All six ci-required leaves accounted below; native Windows execution deferred to PR CI. No waiver or failure attribution. |
| 4 | No open high-severity review findings | PASS | Exact-source review and active scope/architect rulings have no open HIGH findings. Accepted fallback residual is recorded below. |
| 5 | Feature branch clean | PASS | Reviewed source validation tree has no tracked or untracked changes. Publication adds only this gate record, commits it, and requires a clean status before push. Post-commit status evidence is retained with the publication notes. |
| 6 | Merge/build state | PASS | Clean merge onto the pinned current base above; full bazel build //... with remote execution and no local fallback completed exit 0: 1,531 targets, 29,029 actions, 367.504 seconds. Bazel's nogo policy lane also passed on that tree. No rebase or source mutation. |
| 7 | Single feature theme and scope | PASS | One behavior: classify account-default GC_HOME independently of launcher HOME, plus the required supervisor/cmd-gc test fixtures. All four source commits cite the accepted build bead. Ancestry/cascade preflight passed; no internal documentation contamination. |

## Acceptance details

Account lookup uses os/user.LookupId for the real uid. A blank/error result falls back to builtinDefaultHome. The one approved exported test seam returns a restore closure; callers use t.Cleanup without parallel mutation. All fixtures stay in temporary homes and mock units. cmd/gc providerStateDir remains a delegate to supervisor.RuntimeDir. No dependency, wire format, config field, baseline edit or live fleet cutover is included.

Accepted compatibility residual: an unresolvable account still uses the HOME-derived fallback; asymmetric account lookup availability between launcher and supervisor can still split the runtime directory. With GC_HOME unset, DefaultHome remains HOME-derived. These are unchanged boundaries, not claims of a broader fix.

## Criterion 3 evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: none
criterion3_valid: true
waiver_ref: none
failure_attribution: none (zero failing tests)
heavy_mode: none (official classifier)
coverage_check: n/a (no heavy-package/reached composite required)
delta_gate: shadow, decision=full, reason=not-gate-pr, applied=false
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/evidence/remote/logs (plus retained native floor and strict logs)
test_counts: PASS=166756, FAIL=0, SKIP=627; top-level result lines summed over 605 kept logs, not unique tests
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
ci_config_diff: none; criterion 3c pre-PASS CI edit path not applicable
platform_logs: n/a (no diff-owned Windows-only test or changed CI-config lane)

Canonical detached invocation, exit 0 (no hand-selected suite):

```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3 --key 1764f7c10e985897a20ccc1119200c5c489d0d72 -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-0kn243j8 ISOLATED_TEST_MIN_FREE_GB=45 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.0laaxpwa --base 5568fd28150e99af826a714e4784adc8532ba537 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/deployer-ordered-intake-ihnajty7/c3-bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/evidence
```

Exact phase command flag records, each exit 0:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

| Remote phase | Fresh test actions | Cached/retried | Result |
|---|---:|---|---|
| unit | 451 | 0/0 | PASS |
| acceptance | 25 | 0/0 | PASS |
| integration-packages | 97 | 0/0 | PASS |
| integration-full | 17 | 0/0 | PASS |
| integration-latency | 1 | 0/0 | PASS |
| Required split-strict | 30 | 0/0 | PASS (workflow verdict) |

The full unit scope is the canonical Bazel //... lane. Acceptance and integration are the canonical configured tiers. The required strict targets were //cmd/gc:gc_split_strict_test and //internal/api:api_split_strict_test. All 14 native floor steps exited 0, including the real systemd start-drift test. Both latency budgets passed under a clear farm probe: 10-second wait, eight window readings, max load1 45.93 under 50, zero over-threshold readings.

```text
diff_tests_executed:
  TestBuildSupervisorServiceDataExpandsUserManagedPath PASS (integration-packages-e5330b8c981927473156.log, unit-d9e667428f972d067bd3.log)
  TestEnsureSupervisorRunningLegsWithAnUnreachableUserManager PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-64014bc0bb3833bc198c.log)
  TestInstallSupervisorServiceIdleUnitStrandsAnsweringTmuxServers PASS (integration-packages-e4245ddf6a37030111bc.log, unit-088cc38d26d094729229.log)
  TestInstallSupervisorServiceLeavesAnUnreachableUserManagerToTheInstall PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-5a9df316125cd0aeff2e.log)
  TestInstallSupervisorServiceLetsAnUnchangedUnitThrough PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-912ab643330b35bd0b6b.log)
  TestInstallSupervisorServiceWarmRefreshKeepingTmuxSockets PASS (integration-packages-12697e2ea0d32c278115.log, unit-fd5e3580c03ca31d577c.log)
  TestInstallSupervisorSystemdRefreshesStaleTmpExecStart PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-1ab526405ace21879f85.log)
  TestInstallSupervisorSystemdStartsInactiveService PASS (integration-packages-e5330b8c981927473156.log, unit-64014bc0bb3833bc198c.log)
  TestInstallSupervisorSystemdWarmRefreshGracefullySignalsMainPIDWhenUnitChangesAndServiceActive PASS (integration-packages-509ef0a6cd81866833cc.log, unit-f93a0ca96ccc61d0cae9.log)
  TestInstallSupervisorSystemdWarmRefreshRefusesActivePrePreserveSupervisor PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-912ab643330b35bd0b6b.log)
  TestSupervisorServiceNamesUseAccountDefaultAcrossLauncherHOME PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-fd986cf5bab8709b8d45.log)
  TestTmuxSocketGuardsPlaceARelativeTmuxTmpdirInTheSupervisorsDirectory PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-23e7d9fc763496dd8095.log)
  TestAccountHomeForTestRestoresPreviousAccount PASS (unit-55002856e0cdcc042d6d.log)
  TestAccountHomeLookupMatchesProcessAccount PASS (unit-55002856e0cdcc042d6d.log)
  TestRuntimeDirStableAcrossLauncherHOMEOverride PASS (unit-55002856e0cdcc042d6d.log)
  TestRuntimeDirUsesIsolatedGCHomeWhenOverrideDiffersFromDefault PASS (unit-55002856e0cdcc042d6d.log)
  TestRuntimeDirUsesXDGWhenGCHomeMatchesDefaultHome PASS (unit-55002856e0cdcc042d6d.log)
  TestUsesIsolatedGCHomeOverrideFalseForDefaultHome PASS (unit-55002856e0cdcc042d6d.log)
  TestUsesIsolatedGCHomeOverrideFalseForEmptyOverride PASS (unit-55002856e0cdcc042d6d.log)
  TestUsesIsolatedGCHomeOverrideFalseForRelativeDefaultHome PASS (unit-55002856e0cdcc042d6d.log)
  TestUsesIsolatedGCHomeOverrideFalseForSymlinkedDefaultHome PASS (unit-55002856e0cdcc042d6d.log)
  TestUsesIsolatedGCHomeOverrideTrueForThrowawayHomeDefault PASS (unit-55002856e0cdcc042d6d.log)
  TestUsesIsolatedGCHomeOverrideWhenAccountLookupUnavailable PASS (unit-55002856e0cdcc042d6d.log)
GATE_TEST_EVIDENCE_RESULT ok: 23 diff-owned tests verified by name
```

Fast lane, before runtime setup/full suite:

- Format: run-pinned-lint.sh -- make fmt-check, exit 0; pin/resolved 2.14.0.
- Policy: make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix', exit 0; release-dist-ignore, routed-test-rows, split-topology-rows and residency-boundary make guards all exit 0.
- Generated files: CI-discovered make bazel-sync with remote flags, then git diff --exit-code, both exit 0 in a fresh merged-tree view.
- Explicit complexity acceptance: gocyclo v0.6.0; pinned-base and merge make complexity-check both exit 2 with the SAME 293 new/regressed rows and CCNs; COMPLEXITY_BASE_REF=5568fd28150e99af826a714e4784adc8532ba537 make complexity-diff via gate-base.sh exits 0, no threshold changes. Zero growth PASS; no baseline file changed.
- Runtime preflight: rootless Podman socket ping PASS; pinned ICU74 check OK. make check-hooks PASS, .githooks active.

Host admission used the isolation wrapper and a 45-GiB floor for owned host phases; remote C3 admission used its official 25-GiB floor/cap 2, observed free 64.278 GiB, wait 0.001 seconds. Native C3 floor load threshold 15: waited 0 seconds, start 7.73, max 11.18, mean 10.07, seven readings. Format/policy/drift/complexity/runtime waits were all 0 seconds; their starts were 9.73/10.48/11.71/11.39/10.57. C6 was classified farm/no-wait by gate-step-run. The final Windows cross-compilation job waited 0 seconds, start 7.95, max 16.04, mean 13.28, eight readings. Full wrapper telemetry is retained. Each detached phase stopped before the next; exact owned Bazel output bases were released and their absence verified. Logs were retained independently of output bases.

## Skip accounting

skip_justification: all 23 diff-owned tests PASS, including the account-lookup smoke. Every non-owned skip has a retained printed reason and source/mechanism proof. The independent untouched witnesses use the CURRENT C6 pin above, not the older review base. Official same-lane comparisons: unit 195/195, strict 195/195, integration 73/73, native 36/36 and exec simulator variant 4/4 pre-existing; zero new, reason-changed, owned or no-reason entries in the completed comparisons.

The changed shared fixtures in supervisor_tmux_sockets_test.go and supervisor/config_test.go were explicitly answered with package/variant base witnesses; no production helper hunk changed. All 319 unique printed skip sites are unchanged. Other package guards are independent lane/platform/capability/tool/mock/fixture preconditions; the ledger records each reason and reach argument. Inventories retain 883 named events including subtests/strict duplicates, a different count basis from the canonical result-line count above.

One unit log interleaves an unterminated noise line with an existing Go logger record. The comparison copy inserts exactly one LF before the existing file:line/reason, preserving all other bytes; input/output hashes and insertion offset are retained. The original parser failure, original inventories and raw canonical logs are untouched. Two empty inventory reasons were recovered verbatim from raw output, with unchanged source sites. No failure waiver or test rerun substitutes for the full suite.

## Required CI job accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.0laaxpwa 5568fd28150e99af826a714e4784adc8532ba537 6d42d3c7c4070dbfb97c10febd6c1ba1d6995773 fork; exit 0; ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; LEAF count 6, aggregate ci-required; diff suite mode filtered
ci_required_accounting:

| Job | Status | Command/result/evidence under accounting directory |
|---|---|---|
| changes | LOCAL-PASS | ci_required_triggers.py closure + ci_suite_coverage.py classify; exits 0; closure.txt and changes-coverage.log |
| runner-policy | LOCAL-PASS | actual workflow selector, EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH=; exit 0; runner-policy.log/out |
| credential-provider-windows | NOT-TRIGGERED | tool path-filter row in closure.txt: false |
| pack-gate | NOT-TRIGGERED | tool path-filter row in closure.txt: false |
| windows-lane | LOCAL-PASS | all 4 merged-workflow commands exit 0; Windows build, all tests compile, nogo analyzers/tests compile; macOS build and all tests compile; step logs retained |
| windows-lane-test | DEFERRED-TO-PR-CI | non-linux-runner |

accounting_dir: /var/tmp/gc-heavy-gate/runs/ga-0kn243j8.ci-required
windows_reach: none; native Windows job's own allowlists, herdr and selector/verification tool test import closure computed at the merged tree with GOOS=windows GOARCH=amd64 CGO_ENABLED=0, exit 0, 98 module-package directories, none of the four changed files reached. Raw query/stdout/stderr retained in windows-native-reach.json.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_precondition_gaps: none

The actual windows-lane Linux job was run as written: Windows all-package build and test compilation, Windows nogo analyzers/tests, macOS all-package build and test compilation; all four commands exit 0. Cross-compilation does not execute native Windows tests. This PASS authorizes PR opening. Merge requires CI / required green on the exact PR head and windows-lane-test success there (a skip is allowed only if its own path filter is false). MPR watches that CI and owns the merge.

## Retained evidence

Evidence root: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ordered-intake-ihnajty7
Canonical run: /var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3
City evidence commit: d43d635ada756e7bcfe90560475a48a248cea4d4

Full full execution record retained: 6212 lines; /var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/evidence/execution.json; SHA256 d97df008164148cadec76a5870a67a014e97420dfb9035018e4159b7d8a1fbae.

Full skip ledger retained: 12364 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ordered-intake-ihnajty7/skip-accounting/skip-ledger.json; SHA256 2aeb15ed2b2c92dba40013cb330c234a0c757de719f4b8224ed6a39ba7af875d.

Full skip site proof retained: 319 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ordered-intake-ihnajty7/skip-accounting/skip-sites-all.txt; SHA256 390415e3b5b4068772a14d42375fd07041ad426ec7e7df5010458a74d608d4bf.

Full unit line-framing proof retained: 25 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ordered-intake-ihnajty7/skip-accounting/unit-framing-proof.json; SHA256 c990167184af680e74e234624ad8e0cb0aedc3796d5bd9a77c3d53a94e140e6d.

Full skip summary retained: 11 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ordered-intake-ihnajty7/skip-accounting/SUMMARY.md; SHA256 eabe5a08d212f77e5fa9d192ddeaf3b66138fc095e6effba10e6999cca326511.

Full CI accounting retained: 71 lines; /var/tmp/gc-heavy-gate/runs/ga-0kn243j8.ci-required/accounting.json; SHA256 758bda5e21d23eca0a8b362413efa6de1e08df4fe1e0598cc2425a524f421125.

Full complexity comparison retained: 11 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ordered-intake-ihnajty7/complexity-result.json; SHA256 2594e65678aa8602ac1746e0fad24b830c12c0325593f606ea9bb21cc96c1a2d.

Full remote artifact manifests proof retained: 56 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ordered-intake-ihnajty7/five-remote-phases-proof.json; SHA256 75a8f7b26ccf4bb9e8f6e3781890709e9b155988c2e6ba628fbb7b1f9fb891f4.

Compact execution record (large arrays elided; complete record retained above):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/evidence/remote","gate_base":"5568fd28150e99af826a714e4784adc8532ba537","gate_head":"6d42d3c7c4070dbfb97c10febd6c1ba1d6995773","admission":{"class":"remote","floor_gib":25.0,"free_gib":64.27884292602539,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"5568fd28150e99af826a714e4784adc8532ba537","head":"6d42d3c7c4070dbfb97c10febd6c1ba1d6995773","merge":"d35db6abed8932344b3e13a6d8e23f575b398a27","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"3b64415c1f677b969471cb7c5273db794c53687f2ccdfb3c69f4b62393d44ddc"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/cmd_supervisor_test.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1458.756},"farm_test_seconds":14758.383,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":70.106,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=54.28 load5=56.65 load15=31.12 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=45.93 load5=54.78 load15=30.79 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=45.93 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.70 50.93 30.15 8/922 41674"],"window":{"readings":8,"max_load1":"45.93","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43095}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":7.73,"run_max_load":11.18,"run_mean_load":10.07,"run_readings":7,"wait_first_load":7.73,"wait_max_load":7.73,"wait_mean_load":7.73,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":101},"top_level_counts_by_reason_class":{"other":252,"environment-absence":54},"tests":{"elided_array":{"items":612,"bytes":219267}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":166756,"FAIL":0,"SKIP":627},"diff_tests_executed":"diff_tests_executed:\n  TestBuildSupervisorServiceDataExpandsUserManagedPath PASS (integration-packages-e5330b8c981927473156.log, unit-d9e667428f972d067bd3.log)\n  TestEnsureSupervisorRunningLegsWithAnUnreachableUserManager PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-64014bc0bb3833bc198c.log)\n  TestInstallSupervisorServiceIdleUnitStrandsAnsweringTmuxServers PASS (integration-packages-e4245ddf6a37030111bc.log, unit-088cc38d26d094729229.log)\n  TestInstallSupervisorServiceLeavesAnUnreachableUserManagerToTheInstall PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-5a9df316125cd0aeff2e.log)\n  TestInstallSupervisorServiceLetsAnUnchangedUnitThrough PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-912ab643330b35bd0b6b.log)\n  TestInstallSupervisorServiceWarmRefreshKeepingTmuxSockets PASS (integration-packages-12697e2ea0d32c278115.log, unit-fd5e3580c03ca31d577c.log)\n  TestInstallSupervisorSystemdRefreshesStaleTmpExecStart PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-1ab526405ace21879f85.log)\n  TestInstallSupervisorSystemdStartsInactiveService PASS (integration-packages-e5330b8c981927473156.log, unit-64014bc0bb3833bc198c.log)\n  TestInstallSupervisorSystemdWarmRefreshGracefullySignalsMainPIDWhenUnitChangesAndServiceActive PASS (integration-packages-509ef0a6cd81866833cc.log, unit-f93a0ca96ccc61d0cae9.log)\n  TestInstallSupervisorSystemdWarmRefreshRefusesActivePrePreserveSupervisor PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-912ab643330b35bd0b6b.log)\n  TestSupervisorServiceNamesUseAccountDefaultAcrossLauncherHOME PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-fd986cf5bab8709b8d45.log)\n  TestTmuxSocketGuardsPlaceARelativeTmuxTmpdirInTheSupervisorsDirectory PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-23e7d9fc763496dd8095.log)\n  TestAccountHomeForTestRestoresPreviousAccount PASS (unit-55002856e0cdcc042d6d.log)\n  TestAccountHomeLookupMatchesProcessAccount PASS (unit-55002856e0cdcc042d6d.log)\n  TestRuntimeDirStableAcrossLauncherHOMEOverride PASS (unit-55002856e0cdcc042d6d.log)\n  TestRuntimeDirUsesIsolatedGCHomeWhenOverrideDiffersFromDefault PASS (unit-55002856e0cdcc042d6d.log)\n  TestRuntimeDirUsesXDGWhenGCHomeMatchesDefaultHome PASS (unit-55002856e0cdcc042d6d.log)\n  TestUsesIsolatedGCHomeOverrideFalseForDefaultHome PASS (unit-55002856e0cdcc042d6d.log)\n  TestUsesIsolatedGCHomeOverrideFalseForEmptyOverride PASS (unit-55002856e0cdcc042d6d.log)\n  TestUsesIsolatedGCHomeOverrideFalseForRelativeDefaultHome PASS (unit-55002856e0cdcc042d6d.log)\n  TestUsesIsolatedGCHomeOverrideFalseForSymlinkedDefaultHome PASS (unit-55002856e0cdcc042d6d.log)\n  TestUsesIsolatedGCHomeOverrideTrueForThrowawayHomeDefault PASS (unit-55002856e0cdcc042d6d.log)\n  TestUsesIsolatedGCHomeOverrideWhenAccountLookupUnavailable PASS (unit-55002856e0cdcc042d6d.log)\nGATE_TEST_EVIDENCE_RESULT ok: 23 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0kn243j8.c3/evidence
