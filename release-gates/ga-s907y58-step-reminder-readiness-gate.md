# Step reminder readiness release gate

**Verdict:** **PASS**

Evaluated 2026-12-22T08:08:52.886127+00:00 for `ga-d6ofvseo`.

- Reviewed source: `1c7f6a6aecf5b75590fb904949eea9ee81c80e4a` (review `ga-dkf9b618`, build `ga-6l1t6tlt`).
- Tested base: `0b4d19740274488f035294fe0affb1daa17b72cf`; canonical merged commit: `8cc8c817efbfb6644f9e17f0ab6212894accbbdf`; tree: `72296b28a6e34c4233928763ffe4a667bc63a27d`.
- Deploy mode: remote; publication branch: `deploy/ga-d6ofvseo-gate`; source branch is provenance only.
- Gate-source integrity: the scratch parents, tree, full reviewed SHA and successful C6 BEP were independently verified. Every lane used this canonical merge; named BASE-REF skip comparisons were kept separately.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Closed review `ga-dkf9b618` records verdict pass on the exact reviewed source, with no style or security findings. |
| 2 | Acceptance criteria met | PASS | Claimed work wins; routed sources must be claimable; the reminder selects the first unblocked step; unreadable/dangling blockers withhold it; raw batch edges survive live handles. All 15 owned tests pass by name. |
| 3 | CI-equivalent tests and required checks | PASS | Fresh complete uncached remote chain: unit 317/317, acceptance 8/8, integration-packages 41/41, full integration 17/17 shards, clear-probe latency, split-strict 30/30 shards, native floor. Counts: 168277 PASS, 0 FAIL, 630 SKIP. All skips have site/reach and required pinned-base proofs. Six required CI leaf jobs accounted below. |
| 4 | No open HIGH review findings | PASS | Reviewer findings are empty; no unresolved HIGH finding was recorded for this source. |
| 5 | Clean final branch | PASS | Source checkout was clean. The deploy adds only this gate record; publication requires a clean status after its record-only commit. |
| 6 | Merge state recorded; build and vet succeed | PASS | Canonical clean merge at the pinned base; full remote build/nogo succeeded (1532 targets, 29026 actions). Refreshed publication-base merge is also clean. |
| 7 | One feature theme | PASS | Step-reminder readiness and the batch dependency-read forwarding it needs form one feature. The reviewed net diff has seven files; ancestry scope checks passed. |

merge_state: clean (origin/main@0b4d19740274)
gate_base_kind: current-tip
gate_base_sha: 0b4d19740274488f035294fe0affb1daa17b72cf
gate_base: 0b4d19740274488f035294fe0affb1daa17b72cf
gate_head: 1c7f6a6aecf5b75590fb904949eea9ee81c80e4a
publication_merge_state: clean (origin/main@b3a3efc8134b91f89ba2ab67525ba316f73fc002)
merge_validation: the clean merged tree above was built and gated; final mergeability and PR CI remain the merge authority's checks.

## Criterion 3 evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
failure_attribution: none
waiver_ref: none
platform_lane_log: n/a (no Windows-only diff-owned test)
external_lane: n/a (the launch bead has no external-lane packet)
ci_lane_run: n/a (no CI workflow/job/matrix/timeout/required-check change)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.c3/evidence/remote/logs
test_counts: PASS=168277 FAIL=0 SKIP=630 (column-0 result lines, not distinct test names)
skip_justification: all 688 farm/native skip events, including subtests, are accounted; 541 required measurements match the pinned base and 147 have unchanged sites with no changed package/shared hunk in their test import closure. All owned tests executed without SKIP or FAIL.
diff_owned_evidence: /var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.c3/proof/skip-evidence/diff-owned-explain.txt
not_owned_skip_evidence: /var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.c3/proof/skip-evidence/not-owned-skip-evidence.json

The by-name read was repeated through gate-test-evidence-lane.py using the launch's bead JSON. Its result is:

```text
TestStepReminderEntryStepIsTheFirstUnblockedStep PASS (integration-packages-e4245ddf6a37030111bc.log, unit-baf91b347b5e19e9c902.log)
  TestStepReminderEntryStepOfAWorkResidentMoleculeIsTheFirstUnblockedStep PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-912ab643330b35bd0b6b.log)
  TestStepReminderNamesNoStepWhenItCannotListClaimedWork PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-f93a0ca96ccc61d0cae9.log)
  TestStepReminderNamesNoStepWhenItsDependenciesCannotBeRead PASS (integration-packages-074fc6c34a1fb2577127.log, unit-7b779dc61ead4a4b202b.log)
  TestStepReminderNamesNoStepWhenTheBridgeCannotListClaimedWork PASS (integration-packages-509ef0a6cd81866833cc.log, unit-088cc38d26d094729229.log)
  TestStepReminderNamesNoStepWhileEveryOpenStepIsBlocked PASS (integration-packages-821a75e4a503601af052.log, unit-2f2647bcbea0849ea83d.log)
  TestStepReminderPrefersClaimedWorkOverARoutedMolecule PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-5f5a383363926044dfbf.log)
  TestStepReminderReadsEntryStepEdgesInOneBatch PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-263adabefbd9bcdb5787.log)
  TestStepReminderRereadsEdgesTheBatchDoesNotAnswer PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-fd5e3580c03ca31d577c.log)
  TestStepReminderRoutedBridgeOffersOnlyWhatAClaimCouldTake PASS (integration-packages-9326181a736eb30b71ca.log, unit-3c81fb4cd7a9082c6489.log)
  TestStepReminderSingleCandidateUsesRawEdges PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-cd6930bb0d0da8646500.log)
  TestStepReminderSingleCandidateUsesRawEdgesThroughLiveHandles PASS (integration-packages-568812e4d525bdd1f974.log, unit-5a9df316125cd0aeff2e.log)
  TestStepReminderSkipsARoutedBeadStillBlocked PASS (integration-packages-12697e2ea0d32c278115.log, unit-abd97d2cb9b450225d57.log)
  TestStepReminderTreatsABlockerItCannotReadAsUnsatisfied PASS (integration-packages-75af79934639abaae69c.log, unit-88978a3e14c9f0ace1ab.log)
  TestLiveHandlesForwardDepListBatch PASS (integration-packages-20cfdbabba8f52b16e0b.log, unit-364160de6f2f808aa619.log)
GATE_TEST_EVIDENCE_RESULT ok: 15 diff-owned tests verified by name
```

Actual detached C3 command:

```text
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 ISOLATED_TEST_BEAD=ga-d6ofvseo /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-d6ofvseo.Yun4tP --base 0b4d19740274488f035294fe0affb1daa17b72cf --bead-json /var/tmp/gc-gate-ga-d6ofvseo-fresh.CDXToR/bead-c3.json --prior-bead-json /var/tmp/gc-gate-ga-d6ofvseo-fresh.CDXToR/prior.json --owned /var/tmp/gc-gate-ga-d6ofvseo-fresh.CDXToR/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.c3/evidence
```

C6 command:

```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-step-run.py -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-d6ofvseo -- bazel build --config=remote-exec --noremote_local_fallback --build_event_json_file=/var/tmp/gc-gate-ga-d6ofvseo-fresh.CDXToR/c6.bep.json //...
```

policy_lane: PASS; fresh-tree-run.sh → gate-base.sh run → load-gate-run.sh → isolated-test-run.sh → make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks. Log: /var/tmp/gc-gate-ga-d6ofvseo-fresh.CDXToR/fast-policy.txt
format_lane: PASS; run-pinned-lint.sh -- make fmt-check. Log: /var/tmp/gc-gate-ga-d6ofvseo-fresh.CDXToR/fast-format.txt
drift_lane: PASS; BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code. Separate fresh view, log: /var/tmp/gc-gate-ga-d6ofvseo-fresh.CDXToR/fast-drift.txt

C3 native-floor load (the farm admission has no host load wait):

```text
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 4.1
run_max_load: 7.61
run_mean_load: 6.58
run_readings: 6
```

Other wrapped-lane load readings:

```text
C6: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=5.40 run_max_load=8.21 run_mean_load=7.78 run_readings=9 wait_first_load=5.40 wait_max_load=5.40 wait_mean_load=5.40 wait_readings=1 read_errors=0
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=8.21 run_max_load=8.40 run_mean_load=8.21 run_readings=6 wait_first_load=8.21 wait_max_load=8.21 wait_mean_load=8.21 wait_readings=1 read_errors=0
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=7.77 run_max_load=9.36 run_mean_load=9.36 run_readings=1 wait_first_load=7.77 wait_max_load=7.77 wait_mean_load=7.77 wait_readings=1 read_errors=0
BUILD drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=36.53 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=22.64 wait_max_load=70.53 wait_mean_load=49.27 wait_readings=61 read_errors=0
runtime prerequisite: LOAD_GATE_SUMMARY threshold=15 waited_seconds=961 wait_timed_out=0 run_start_load=14.47 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=42.69 wait_max_load=56.65 wait_mean_load=37.69 wait_readings=33 read_errors=0
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=7.07 run_max_load=12.21 run_mean_load=9.88 run_readings=6 wait_first_load=7.07 wait_max_load=7.07 wait_mean_load=7.07 wait_readings=1 read_errors=0
pack-gate: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=9.73 run_max_load=10.88 run_mean_load=10.59 run_readings=4 wait_first_load=9.73 wait_max_load=9.73 wait_mean_load=9.73 wait_readings=1 read_errors=0
```

## Required CI job accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-d6ofvseo.Yun4tP 0b4d19740274488f035294fe0affb1daa17b72cf 1c7f6a6aecf5b75590fb904949eea9ee81c80e4a fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.
ci_required_accounting:

```text
runner-policy | LOCAL-PASS | command=python3 .github/workflows/scripts/runner_policy.py; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.ci-required/runner-policy.log
changes | LOCAL-PASS | command=python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-d6ofvseo.Yun4tP 0b4d19740274488f035294fe0affb1daa17b72cf 1c7f6a6aecf5b75590fb904949eea9ee81c80e4a fork; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.ci-required/closure.txt
credential-provider-windows | DEFERRED-TO-PR-CI | reason=non-linux-runner; reach=none; proof=/var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.ci-required/windows-reach.json
pack-gate | LOCAL-PASS | command=bash /var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.ci-required/pack-gate.sh; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.ci-required/proof/pack-gate/output.txt
windows-lane | LOCAL-PASS | command=bash /var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.ci-required/windows-lane.sh; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.ci-required/proof/windows-lane/output.txt
windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; reach=['internal/beads/caching_store_handles.go']; proof=/var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.ci-required/windows-native-reach.json
```

The `runner_windows` expression resolves to Blacksmith Windows; the 16/32-vCPU expressions resolve to Ubuntu. The native Windows job has its own import-closure proof, separate from credential-provider-windows; its reachable changed production input is internal/beads/caching_store_handles.go. Every package and test binary compiled for Windows in windows-lane, and macOS cross-compilation passed. Native Windows execution is left to the two named PR jobs.

deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none (the live registry network probe passed and the job ran)

## Retained detail

Full criterion-3 execution JSON retained: 6244 lines; /var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.c3/evidence/execution.json; SHA256 d1ca7403f51d2f45f2217c471ee31a0be9f7e5949031ccb99b159ff6acd84fbc.
Full per-skip site, reach and base comparisons retained: 14966 lines; /var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.c3/proof/skip-evidence/not-owned-skip-evidence.json; SHA256 913936ddaa766a2864281063f424bd5f403f11706e560c20e3087ba918a0c210.
Full diff ownership retained: 70 lines; /var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.c3/proof/skip-evidence/diff-owned-explain.txt; SHA256 e88d3b1a505924dbb9e63241f8ab2749eb0ef50990725f2966c3d2ffc7cac2f6.
Full C6 build BEP retained: 5979 lines; /var/tmp/gc-gate-ga-d6ofvseo-fresh.CDXToR/c6.bep.json; SHA256 08f2b256cada1555798851a52404450281164ed1e95652ae0591dbb9810342a7.
Full required CI accounting retained: 86 lines; /var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.ci-required/accounting.json; SHA256 b1dda4947a466c4cd613ba8c9d8203d1933df5dcc853c7996e33287e7825589a.

The comparison tool's generated-name/account notes are copied verbatim:

```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a15, head rbe-a04)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors (base 1046017194, head 534806300)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors (base 4017646410, head 2818709566)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors (base 863912661, head 2650437307)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestProxyProcessReapRegistryMatchesAnEquivalentSpelling (base 2419953150, head 2715318058)
```

Compact execution record (inventories, floor step arrays and raw logs remain at the retained paths above):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.c3/evidence/remote","gate_base":"0b4d19740274488f035294fe0affb1daa17b72cf","gate_head":"1c7f6a6aecf5b75590fb904949eea9ee81c80e4a","admission":{"class":"remote","floor_gib":25.0,"free_gib":941.0703773498535,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"0b4d19740274488f035294fe0affb1daa17b72cf","head":"1c7f6a6aecf5b75590fb904949eea9ee81c80e4a","merge":"8cc8c817efbfb6644f9e17f0ab6212894accbbdf","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"f16466e852ec40c73c277af7aa26919f25a466d1e04feb77c7571cbfeeed5db3"},"test_exec_bep":{"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1478.736},"farm_test_seconds":14864.402,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":39.088,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=33.31 load5=62.35 load15=37.03 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=33.31 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 25.80 58.75 36.39 9/954 40732"],"window":{"readings":5,"max_load1":"33.31","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43739}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":4.1,"run_max_load":7.61,"run_mean_load":6.58,"run_readings":6,"wait_first_load":4.1,"wait_max_load":4.1,"wait_mean_load":4.1,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":220093}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":168277,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestStepReminderEntryStepIsTheFirstUnblockedStep PASS (integration-packages-e4245ddf6a37030111bc.log, unit-baf91b347b5e19e9c902.log)\n  TestStepReminderEntryStepOfAWorkResidentMoleculeIsTheFirstUnblockedStep PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-912ab643330b35bd0b6b.log)\n  TestStepReminderNamesNoStepWhenItCannotListClaimedWork PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-f93a0ca96ccc61d0cae9.log)\n  TestStepReminderNamesNoStepWhenItsDependenciesCannotBeRead PASS (integration-packages-074fc6c34a1fb2577127.log, unit-7b779dc61ead4a4b202b.log)\n  TestStepReminderNamesNoStepWhenTheBridgeCannotListClaimedWork PASS (integration-packages-509ef0a6cd81866833cc.log, unit-088cc38d26d094729229.log)\n  TestStepReminderNamesNoStepWhileEveryOpenStepIsBlocked PASS (integration-packages-821a75e4a503601af052.log, unit-2f2647bcbea0849ea83d.log)\n  TestStepReminderPrefersClaimedWorkOverARoutedMolecule PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-5f5a383363926044dfbf.log)\n  TestStepReminderReadsEntryStepEdgesInOneBatch PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-263adabefbd9bcdb5787.log)\n  TestStepReminderRereadsEdgesTheBatchDoesNotAnswer PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-fd5e3580c03ca31d577c.log)\n  TestStepReminderRoutedBridgeOffersOnlyWhatAClaimCouldTake PASS (integration-packages-9326181a736eb30b71ca.log, unit-3c81fb4cd7a9082c6489.log)\n  TestStepReminderSingleCandidateUsesRawEdges PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-cd6930bb0d0da8646500.log)\n  TestStepReminderSingleCandidateUsesRawEdgesThroughLiveHandles PASS (integration-packages-568812e4d525bdd1f974.log, unit-5a9df316125cd0aeff2e.log)\n  TestStepReminderSkipsARoutedBeadStillBlocked PASS (integration-packages-12697e2ea0d32c278115.log, unit-abd97d2cb9b450225d57.log)\n  TestStepReminderTreatsABlockerItCannotReadAsUnsatisfied PASS (integration-packages-75af79934639abaae69c.log, unit-88978a3e14c9f0ace1ab.log)\n  TestLiveHandlesForwardDepListBatch PASS (integration-packages-20cfdbabba8f52b16e0b.log, unit-364160de6f2f808aa619.log)\nGATE_TEST_EVIDENCE_RESULT ok: 15 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-d6ofvseo.c3/evidence
