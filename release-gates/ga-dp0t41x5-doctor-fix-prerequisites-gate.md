# Doctor named-fix prerequisites release gate

**Verdict:** **PASS**

deploy_bead: ga-dp0t41x5
review_bead: ga-awni1n6k
build_bead: ga-ogwrdr
deploy_mode: remote
base_branch: main
push_remote: fork
reviewed_commit: f25e31ebfb4e8d2370ed9f37f61ab8bcf75452d5
gate_base: d378c6344356ae14a935aac2cec29f771c9b3d08
gate_merge_head: 1c593ef9c6c7d3465818adfa3b330bf3d912e17a
gate_tree: f62a66a88fd2e7751a0ad173ca5fd9f939d91ee1
gate_base_kind: current-tip
merge_state: clean (origin/main@d378c6344356ae14a935aac2cec29f771c9b3d08)
merge_validation: merge result built and vetted here
run_utc: 2026-12-21T01:10:30.790505+00:00

PROJECT_MANIFEST is absent in the tested tree. Commands follow the canonical AGENTS.md, TESTING.md, Makefile, current workflow and deploy-gate protocol. Main may advance after this pinned run; the merge authority owns merge-time validation.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Review ga-awni1n6k explicitly passes the exact reviewed source; no carryover or reviewer-added-test repin. |
| 2 | Acceptance criteria | PASS | The four owned tests PASS in unit and integration: refuse incomplete fix selections before mutation; name the prerequisite in text/JSON; preserve registration order when both are named; allow inspection without --fix. |
| 3 | Tests and CI accounting | PASS | Full fresh remote suite, required split-strict and all 14 canonical floor jobs passed. Five matching-target baseline skip comparisons passed. CI jobs are accounted below; native Windows execution is deferred to PR CI. |
| 4 | No open HIGH findings | PASS | The reviewer reports no blocker/major security or style finding. The unregistered-prerequisite coverage minor is tracked separately as ga-467y8l56 and is non-blocking. |
| 5 | Clean publication | PASS | The reviewed source and canonical tested merge have no tracked or untracked changes. Publication adds only this gate record to the reviewed source. |
| 6 | Merge state and build/vet | PASS | Clean materialized merge at the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... passed for 1531 targets in 320.150 seconds. Materialization used hooks-off scratch commits; build and policy checks ran separately. |
| 7 | Single feature theme | PASS | Named doctor fix-time prerequisites, their regression tests and generated CLI help; two source commits both cite build ga-ogwrdr. |

## Test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
criterion3_valid: true
heavy_mode: none
failure_attribution: none
waiver_ref: none
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/evidence/remote/logs
platform_lane_log: n/a (no Windows-only owned tests)
farm_test_seconds: 15042.55

The detached canonical gate-criterion3.sh chain ran unit make -k check, acceptance, full integration-packages, integration-full with the latency tests split out, the dedicated latency lane, split-strict, and the native floor. Its exact launch argv and phase flags are retained. Every farm result is fresh, remote, attempt 1 and inside its phase window; no local restart or ownership top-up was needed.

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/evidence/remote/logs logs=608 logs_with_results=536
test_counts: PASS=167935 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed:
  TestDoctorCheckFixRefusalNamesPrerequisiteInTextMode PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestDoctorCheckFixRefusesWhenFixPrerequisiteNotSelected PASS (integration-packages-e5330b8c981927473156.log, unit-752a0bf25b15b465517a.log)
  TestDoctorCheckFixRunsPrerequisiteFirstWhenBothNamed PASS (integration-packages-12697e2ea0d32c278115.log, unit-abd97d2cb9b450225d57.log)
  TestDoctorCheckWithoutFixDoesNotRequireFixPrerequisites PASS (integration-packages-9326181a736eb30b71ca.log, unit-3c81fb4cd7a9082c6489.log)
GATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name
```

policy_lane: PASS — make lint with strict remote nogo flags; check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary, and check-hooks; exit 0.
format_lane: PASS — bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; exit 0.
drift_lane: PASS — make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback", then git diff --exit-code; exit 0. Each fast lane ran in its own fresh view and passed before the suite.
known_red_precheck: proceed reason=nothing-known-red; check-routed-test-rows green, tracker ga-1ptv4jey stale.
ci_lane_run: n/a (no CI configuration changed).
latency_leg: both tests PASS on attempt 1; probe clear, 8 readings, maximum load1 47.61 against threshold 50, 0 over-threshold readings.
split_strict: PASS — 2 targets, 30 fresh remote shards, no retry.
floor_topup: PASS — 14/14 jobs, each exit 0.
load_floor: {"read_errors": 0, "run_max_load": 16.44, "run_mean_load": 15.3, "run_readings": 7, "run_start_load": 8.49, "threshold": 15, "wait_first_load": 8.49, "wait_max_load": 8.49, "wait_mean_load": 8.49, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
load_fast_policy: threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.77 run_max_load=15.43 run_mean_load=15.33 run_readings=2.
load_fast_format: threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.88.
load_fast_drift: threshold=15 waited_seconds=180 wait_timed_out=0 run_start_load=14.83.

## CI-required accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-dp0t41x5.dw0OVX d378c6344356ae14a935aac2cec29f771c9b3d08 f25e31ebfb4e8d2370ed9f37f61ab8bcf75452d5 fork; exit 0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status. The runner-policy outputs resolve the Linux runners to Ubuntu 24.04 and the native Windows runner to Windows 2025.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py; exit 0. |
| changes | LOCAL-PASS | Closure tool above, exit 0; packs, credential_provider and shared filters do not match. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: credential_provider filter does not match. |
| pack-gate | NOT-TRIGGERED | Tool row: packs filter does not match. |
| windows-lane | LOCAL-PASS | Exact workflow steps, all exit 0: GOOS=windows go build ./...; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; in tools/nogo, GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./.... These are compilation checks. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Windows test package, selector and herdr import closures computed with cgo disabled; no changed non-test input is reached. Native test execution belongs to PR CI. |

windows_reach: credential-provider-windows=none; windows-lane-test=none (independently computed from that job’s own package lists).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

Gate PASS authorizes PR opening. Merge requires CI / required green on the exact PR head and successful native Windows tests.

## Skip provenance

886 skip occurrences (including nested results) resolve to 320 unchanged source sites, with zero changed-hunk overlap. The 503 cmd/gc occurrences were measured on the pinned base with matching unit, sim-exec, integration, split-strict and native-floor commands; all are pre-existing with unchanged reasons. The other 383 occurrences are in 40 packages whose default and integration test import closures exclude the changed cmd/gc package. Shared/helper hunks are confined to cmd/gc; CLI documentation changes are generated text. No owned skip or failure was excused.

The initial skip-site read used the older reviewed tree and stopped at a file added by main. The reader now uses the exact tested merge. Candidate patch IDs and owned-test lists are independently identical; original failure receipts are retained. Only the retained-log read was repeated.

```text
unit: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-sim-exec: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages: COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
split-strict: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
native-floor: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a13)
```

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/evidence/remote","gate_base":"d378c6344356ae14a935aac2cec29f771c9b3d08","gate_head":"f25e31ebfb4e8d2370ed9f37f61ab8bcf75452d5","admission":{"class":"remote","floor_gib":25.0,"free_gib":53.72658920288086,"waited_seconds":5.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"d378c6344356ae14a935aac2cec29f771c9b3d08","head":"f25e31ebfb4e8d2370ed9f37f61ab8bcf75452d5","merge":"1c593ef9c6c7d3465818adfa3b330bf3d912e17a","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"27e16efe15b03d3dad869cbb196cc0df4e9b7c6faa59b3def9c772a1f2b96d55"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/cmd_doctor.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1450.024},"farm_test_seconds":15042.55,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":62.104,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=47.61 load5=50.23 load15=28.12 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=47.61 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 34.61 46.96 27.63 14/980 41042"],"window":{"readings":8,"max_load1":"47.61","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43740}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":8.49,"run_max_load":16.44,"run_mean_load":15.3,"run_readings":7,"wait_first_load":8.49,"wait_max_load":8.49,"wait_mean_load":8.49,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":219993}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":167935,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestDoctorCheckFixRefusalNamesPrerequisiteInTextMode PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-1cc8c8ab55e59a9e03a9.log)\n  TestDoctorCheckFixRefusesWhenFixPrerequisiteNotSelected PASS (integration-packages-e5330b8c981927473156.log, unit-752a0bf25b15b465517a.log)\n  TestDoctorCheckFixRunsPrerequisiteFirstWhenBothNamed PASS (integration-packages-12697e2ea0d32c278115.log, unit-abd97d2cb9b450225d57.log)\n  TestDoctorCheckWithoutFixDoesNotRequireFixPrerequisites PASS (integration-packages-9326181a736eb30b71ca.log, unit-3c81fb4cd7a9082c6489.log)\nGATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name\n"}
```

## Retained proof

Full full execution record retained: 6244 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/evidence/execution.json; SHA256 de3e222618ffdcd0b2e156ef1f515a444d7796c5d72de93b3a24b20550a0fa02.
Full launch argv retained: 1 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/cmd.argv; SHA256 6a48e73a00b6db9a18e32036feaedd0817bc91b95982b625db395b690f70363d.
Full ancillary raw proof map retained: 1694 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/ancillary-proof-retention.json; SHA256 4a5a0a16c0e7a0c5f57df6a68cecf691938a762033c5e93c3596cd7fa9f8a74d.
Full merged ownership explanation retained: 26 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-6f9467ce7578bbbb-merged-diff-owned-explain.txt; SHA256 7d16363b1ab7d94a8855eb0b60b3a3e0acf28b2a585d7c146689c965ab69627b.
Full skip source sites retained: 8862 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-1d67fb087b8502e8-skip-site-rows.json; SHA256 3d4558b91870a151a0e41e93dc0882ad85971eb8c04f7a29eda3c8bbecf70fc5.
Full skip source-site proof retained: 320 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-5d3ddb3c468902ca-skip-site-proof.txt; SHA256 e3d13b9b4d742fe4e309c47bdaeb841730c10c2294c2ac2424b51669984ecb83.
Full skip import closure proof retained: 768 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-895f178d52860cec-skip-import-closures.json; SHA256 e6bdbfb80ce37a29e8f6c928f544618fc6fcb20d5b69b79ac96774cd738026f9.
Full tested source-frame scope proof retained: 10 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-ac75cd11799af9b8-site-scope-proof.json; SHA256 d468f6d42960c1e05dc790f6bc078ddfab865dbf360ad87204a81fd753740d4d.
Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-5c234ef046ad8d35-closure.stdout; SHA256 e1b97a7d00f328995c43ee6197f0815bb6ba9eb22760e00291623f495fb872c2.
Full CI runner policy raw output retained: 20 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-6f16bc72b0dab0cc-ci-runner-policy-output.log; SHA256 5214c39f35014eab3c8af7e75640aa4f62dfa83dc3080455cf3d60488ce3da56.
Full CI cross-platform raw output retained: 540 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-e4cc8988c7ec4b04-ci-windows-lane-output.log; SHA256 f7a2fe24b968fb474ed21a9056d9442a0722a477677454531013db2bde384601.
Full Windows native reach proof retained: 138 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-a4f4fa2ada97da8b-native-windows-reach.json; SHA256 174e5a1c9e4fce8a4e56cd68300bbfbfa2ef4ac0156214ab02b5ec175765bdd7.
Full baseline skip comparison unit retained: 196 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-043a319705b40e80-skip-compare-unit.txt; SHA256 d8fcae7cc92a75cf0cbc715d67ebc6a2c508ff8cf7984a8c00473167cf53f9ff.
Full baseline skip comparison unit-sim-exec retained: 5 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-dcd3d103c72b03da-skip-compare-unit-sim-exec.txt; SHA256 ef12492e73956dd7bcf129a15b8fa0d7245cc13495b3e3e06d14ff988ff77b04.
Full baseline skip comparison integration-packages retained: 75 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-face9f58db914e65-skip-compare-integration-packages.txt; SHA256 0016cd274b6af2816d7263d60bcc71946bc325f8ecbc31eac03990f95d8842f0.
Full baseline skip comparison split-strict retained: 196 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-8840146f1ff56fc5-skip-compare-split-strict.txt; SHA256 ce75b74e5c91196de6a2cf0e16f589cf9123f4fc954c3b8c607f70f8f5d41501.
Full baseline skip comparison native-floor retained: 37 lines; /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/retained-c48b17dd4ae65217-skip-compare-native-floor.txt; SHA256 6d1a8fab97b168dc979da9e5f11e5b07861c49293238fd3558db328ca23b4ce9.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-dp0t41x5.c3/evidence
