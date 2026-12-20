**Verdict:** **PASS**

# bd ping CLI contract coverage

Evaluated: 2026-12-20T14:42:52.128122+00:00
Deploy bead: ga-0ju3l7c3. Build: ga-ipqezg. Review: ga-2mf7z4s3.
Reviewed source: 443fcb33433832e9d81ef86d2abe11d230c1e000
Pinned gate base: ceb401fc4e48e9f43960a6d7722cd67f6361fde2
Merge test commit: b540e79704d04c67c01283fbcd5620806298cf08
DEPLOY_MODE: remote. PUSH_REMOTE: fork. Base branch: main.
The checkout has no docs/PROJECT_MANIFEST.md. This gate uses the seven deployer criteria, TESTING.md, AGENTS.md, and the merged CI workflow.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-2mf7z4s3 approves the resolved source, round1; no carryover or reviewer-added commit. |
| 2 | Acceptance criteria | PASS | Both configured bd CLI contract cells pass all three new Ping subtests. They assert healthy exit0, JSON on stdout with case-insensitive status ok, both production command forms, and non-zero exit without a store. Existing contract manifest still selects TestBdBasicCRUD. |
| 3 | Tests and required jobs | PASS | Fresh full-suite chain valid: 167875 PASS,0 FAIL,630 SKIP result lines; the owned test passes by name. All594 farm results are fresh remote attempt1 results; all14 native groups pass. Required-job accounting is complete below. |
| 4 | No unresolved HIGH findings | PASS | Review has no HIGH findings. Two MINOR coverage/diagnostic observations are recorded as non-blocking follow-up ga-1cjt8mre. |
| 5 | Clean deploy source | PASS | The tested merge has an empty git status. Only this gate record is added for publication. Inherited role reports are preserved outside the deploy checkout; final clean status is required before push. |
| 6 | Merge state and build/vet | PASS | Clean merge at the pin; full bazel build --config=remote-exec --noremote_local_fallback //... passed all1531 targets. |
| 7 | One feature theme | PASS | One reviewed commit, one test file +68/-2: bd ping contract assertions and their command helper. Ancestry/cascade checks passed with ga-0ju3l7c3 and ga-ipqezg; no stack or unrelated theme. |

merge_state: clean (origin/main@ceb401fc4e48)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
merge_scratch: /var/tmp/gc-merge-validate.ga-0ju3l7c3.7SHZq2
fast_lane: PASS on merge b540e79704d04c67c01283fbcd5620806298cf08
known_red_precheck: proceed reason=nothing-known-red; routed-test-rows green
heavy_mode: none
failure_attribution: none (no failed test)
waiver_ref: none

## Test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
The counts are the kept reader's result-line tally across jobs, not unique tests. Both configured contract cells currently pin bd v1.4.0 in the merged BUILD; this gate does not claim a fresh v1.3.x result.

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-0ju3l7c3.c3/evidence/remote/logs logs=608 logs_with_results=536
test_counts: PASS=167875 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed:
  TestBdBasicCRUD PASS (unit-09466829de2c66713eb9.log, unit-b72e51c7b1126c945386.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
```

Both cells independently PASS TestBdBasicCRUD/PingJSON, TestBdBasicCRUD/PingDBFlagJSON and TestBdBasicCRUD/PingWithoutStoreFails. Their retained log labels, hashes and six exact PASS lines are in ping-contract-proof.json. The --db call form is exercised; exclusive store-selector precedence and stderr diagnostics remain the review's non-blocking follow-up, not claims this gate makes.

### Skips

All14 acceptance-package skip observations reproduce at pinned base ceb401fc4e48e9f43960a6d7722cd67f6361fde2; final compare: pre-existing14,new0,reason-changed0,diff-owned0. All12 skip sites read UNCHANGED with no function hunk. Shared helpers runBD, runBDStdout, bdCommand and assertBdPingOK are named in diff-owned-explain.txt: runBD retains CombinedOutput and command environment; the stdout/assert helpers serve the owned ping test. The placeholder, legacy-binary and registry-opt-in skips have the same guards and reasons without these changes. Base reproduction ran four configured targets with a named filter solely to establish skip provenance; it is not suite evidence.

The first base comparison invocation omitted required revisions and the initial assembled input repeated a log. The reader was corrected against13 unique retained input logs, with no test rerun or raw-log change; the original input and failed reader receipt remain available. Base tests passed4/4. Its load wait was0s, timeout0, start10.26,max10.48,mean10.15,4 run readings. Skips elsewhere are in packages that cannot import this acceptance test file; the native floor re-runs all environment-absence groups. Remaining optional/helper/platform skips are inventoried in the recorder, with reasons.

### Recorded phase commands

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ju3l7c3.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ju3l7c3.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ju3l7c3.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ju3l7c3.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ju3l7c3.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

### Compact recorder

The full recorder retains test_exec_bep, rbe_state, admission, fallback_reason, farm_test_seconds, skip_inventory, owned_topup, floor_topup and latency_leg. All five phase predicates pass. Both budget tests pass under a clear probe. Split-strict is computed not-required: none of17 storage globs changed. The remote slot was released before the native floor.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-0ju3l7c3.c3/evidence/remote","gate_base":"ceb401fc4e48e9f43960a6d7722cd67f6361fde2","gate_head":"443fcb33433832e9d81ef86d2abe11d230c1e000","admission":{"class":"remote","floor_gib":25.0,"free_gib":58.15287399291992,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"ceb401fc4e48e9f43960a6d7722cd67f6361fde2","head":"443fcb33433832e9d81ef86d2abe11d230c1e000","merge":"b540e79704d04c67c01283fbcd5620806298cf08","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"29fbcbb1eeff2e5ab883dcaceaa9482aa3e50dccc1dea6bf082f8300d1057af8"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13011.912,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":38.089,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=43.73 load5=47.02 load15=23.99 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=43.73 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.33 43.60 23.47 10/971 40492"],"window":{"readings":5,"max_load1":"43.73","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43740}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-0ju3l7c3.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":9.99,"run_max_load":11.81,"run_mean_load":10.94,"run_readings":7,"wait_first_load":9.99,"wait_max_load":9.99,"wait_mean_load":9.99,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":219993}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":167875,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestBdBasicCRUD PASS (unit-09466829de2c66713eb9.log, unit-b72e51c7b1126c945386.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

## Fast checks and load

Policy: make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback'; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary — PASS. Generated drift: make bazel-sync; git diff --exit-code — PASS, no tracked drift. Each uses its own fresh view, pinned gate-base. Active .githooks verified by make check-hooks; the record commit runs pre-commit.

Isolation wrapper reports PASS-THROUGH on gascity; the gate's own farm/floor machinery runs the suites. Rootless podman socket probe OK with paired Ryuk/unreaped settings. Runtime wait: threshold15,361s,timeout0,start14.93, wait first/max27.24,mean19.82,19 readings. ICU74 loader check OK with recorded hashes; disk floor25GiB PASS with58.2GiB free.

Native floor load:
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 9.99
run_max_load: 11.81
run_mean_load: 10.94
run_readings: 7

## Required CI jobs

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-0ju3l7c3.7SHZq2 ceb401fc4e48e9f43960a6d7722cd67f6361fde2 443fcb33433832e9d81ef86d2abe11d230c1e000 fork; exit0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293;6 LEAF jobs.

ci_required_accounting:
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-0ju3l7c3-gate.7BJI1D/runner-policy.outputs python3 .github/workflows/scripts/runner_policy.py; exit0; /var/tmp/gc-gate-ga-0ju3l7c3-gate.7BJI1D/runner-policy-output.txt
changes | LOCAL-PASS | ci_required_triggers.py at the pinned base/current source, fork mode; exit0; /var/tmp/gc-gate-ga-0ju3l7c3-gate.7BJI1D/ci-required-closure.txt
credential-provider-windows | NOT-TRIGGERED | credential_provider filter no match; tool row retained
pack-gate | NOT-TRIGGERED | packs filter no match; tool row retained
windows-lane | LOCAL-PASS | all exact workflow commands in /var/tmp/gc-gate-ga-0ju3l7c3-gate.7BJI1D/windows-lane.sh (Windows build, Windows test compile, analyzer Windows build/test compile, Darwin build/test compile); exit0; /var/tmp/gc-gate-ga-0ju3l7c3-gate.7BJI1D/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner-policy resolves a native Windows runner; own97-package GOOS=windows GOARCH=amd64 CGO_ENABLED=0 test closure has no changed inputs; /var/tmp/gc-gate-ga-0ju3l7c3-gate.7BJI1D/windows-native-reach.json
windows_reach: none (credential helper exit0/empty; native test lane computed separately, no changed inputs)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none


ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)

A gate PASS authorizes this PR to open. Required CI checks and the deferred native Windows lane remain the merge authority's responsibility on the PR head.

## Retained receipts

Evidence root: /var/tmp/gc-gate-ga-0ju3l7c3-gate.7BJI1D. The canonical full-suite run is /var/tmp/gc-heavy-gate/runs/ga-0ju3l7c3.c3. Policy, drift, runtime, platform compilation and runner receipts are retained there. Full logs are kept; no failure attribution or waiver was used.

Full C3 execution retained: 6244 lines; /var/tmp/gc-heavy-gate/runs/ga-0ju3l7c3.c3/evidence/execution.json; SHA256 76106126a8497b58604ace259ad5015f6184ccc841b62ef6a50bec8c1195da56.
Full By-name test reader retained: 7 lines; /var/tmp/gc-gate-ga-0ju3l7c3-gate.7BJI1D/test-evidence.txt; SHA256 ca2b7e7a38f42dd837c8a32e8b5517cd50ea582986b6853157da57423fce0dc8.
Full Ping subtests in both cells retained: 24 lines; /var/tmp/gc-gate-ga-0ju3l7c3-gate.7BJI1D/ping-contract-proof.json; SHA256 710e5dc12c24aee3a48b626ed17fba332ac52bc80c3bd77f8c5d2b5576987d2f.
Full Acceptance skip sites retained: 12 lines; /var/tmp/gc-gate-ga-0ju3l7c3-gate.7BJI1D/acceptance-skip-sites.txt; SHA256 c227b1741b7de23abf84f41920dc19394161aa897fa0971007903551aa279a46.
Full Acceptance skip comparison retained: 15 lines; /var/tmp/gc-gate-ga-0ju3l7c3-gate.7BJI1D/acceptance-skip-compare.txt; SHA256 707f16faa94504b70afe13fd8882058e776f1df2a70e2025e777d9ae79ee8fc8.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0ju3l7c3.c3/evidence
