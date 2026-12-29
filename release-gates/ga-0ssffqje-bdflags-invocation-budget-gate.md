**Verdict:** **PASS**

# bd flag invocation boundaries — ga-0ssffqje

Evaluated 2026-12-12T02:43:34.128289+00:00

| # | Criterion | Evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-1swssw5y approves the exact pinned commit. |
| 2 | Acceptance | PASS — both prose repros and full bdflags/CLI suites pass. Build ga-w7ky4w.2 retains the before/after lint comparison: city 17→7 findings (10 false positives removed), rig 2→2, typo recall 382/576 unchanged. |
| 3 | Tests and required lanes | PASS — full five-phase uncached remote suite, 14 native floor steps, policy/drift lanes, and six CI leaf jobs accounted. Native Windows tests are deferred to PR CI under 3e. |
| 4 | High-severity findings | PASS — zero unresolved high-severity review findings. |
| 5 | Clean branch | PASS — reviewed source changes are committed; this gate record is the only publication addition. |
| 6 | Merge state and build/vet | PASS — clean merge onto the pinned base; merged tree builds and vets successfully. |
| 7 | Single feature theme | PASS — three internal/bdflags files implement one invocation-boundary fix. Build/review ancestry references are confirmed to belong to this fix. |

```text
deploy_mode: remote
base_ref: origin/main
reviewed_sha: 23aa751d16736d29abe6199534a04d19ccd0f75b
merge_head: e54b3acba6ac5d352c53070a14fa844905fde2e6
merge_tree: 9b173e981c0ef84b2d22319f3c2f9eac88b7dae2
merge_state: clean (origin/main@77bf378d155a)
gate_base_kind: current-tip
gate_base: 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562
merge_validation: merge result built and vetted here; final merge remains MPR’s responsibility
criterion6_command: isolated-test-run.sh --bead ga-0ssffqje -- bazel build --config=remote-exec --noremote_local_fallback //...; rc=0; 195.458s
criterion6_step: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
criterion6_log: /var/tmp/gate-ga-0ssffqje-c6.E2A4uI/units/gate.w1.stderr.log
fast_lane: PASS before suite launch
policy_lane: make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; make -k check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; all rc=0
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback'; git diff --exit-code; rc=0, no tracked drift
known_red_precheck: proceed nothing-known-red; check-routed-test-rows green (tracker ga-1ptv4jey appears stale)
heavy_mode: none
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/evidence/remote/logs
test_counts: PASS=166689 FAIL=0 SKIP=627
count_semantics: top-level result lines summed across 605 logs; a test several jobs run counts once per job
waiver_ref: none (gascity has no waiver path)
failure_attribution: none; zero failed tests
skip_justification: all 627 skipped results are outside the changed test file. They are unchanged platform/provider contracts, live opt-ins, fixture or environment guards retained by name/reason. The bdflags package has zero skips. Its shared test hunk is a strings import in bdflags_test.go, which cannot enter other packages’ test binaries. Environment-absence package top-ups and all 14 owned tests passed.
skip_inventory: {"other":511,"environment-absence":101} (inventory entries; full reasons retained)
floor_topup: complete=true; 14/14 steps rc=0; remote admission released before native floor
latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS; first attempt; clear-probe window max load1=44.27, threshold=50
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)
ancestry_scope: accepted same-feature IDs ga-0ssffqje, ga-w7ky4w.2, ga-23s9c46f, ga-b1bw0h4h; no .claude paths, stack or cascade
criteria_source: deployer release-gate-criteria.md.tmpl plus TESTING.md, Makefile and CI workflows; docs/PROJECT_MANIFEST.md is absent
ci_required_closure: ci_required_triggers.py <merged tree> 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 23aa751d16736d29abe6199534a04d19ccd0f75b fork; rc=0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status
windows_reach: none for credential-provider-windows (helper rc=0); none for windows-lane-test (separate windows/amd64 CGO=0 closure, 98 module packages; rc=0)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_merge_condition: CI / required and windows-lane-test must succeed on the PR head; MPR watches PR CI
test_cmd_scope: "full-suite"
test_exec_mode: "remote-exec"
criterion3_valid: true
farm_test_seconds: 13388.251
test_exec_bep: {"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"class":"remote","floor_gib":25.0,"free_gib":55.07469177246094,"waited_seconds":0.001,"cap":2}
owned_topup: []
split_strict: {"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null}
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 8.38
run_max_load: 11.47
run_mean_load: 10.34
run_readings: 6
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
diff_tests_executed:
  TestParseHelpFlagsToSetsPflagPluralTypesAreValues PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestPositionalCountTableHasEveryManifestSubcommand PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsCommandSubstitutionIsNotAPositional PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsDepListTakesTwoIDs PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsKeepsScanningAfterInvocationEnds PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsPositionalBudgetEndsInvocation PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsPositionalBudgetPerSubcommand PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsProseAfterPositionalDoesNotBleedIntoOtherCommands PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsQuotedCommandStringIsStillScanned PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsQuotedTitleIsOneArgument PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsStillReportsTyposWithinPositionalBudget PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsStringsTypedValueFlagsKeepScanning PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsWarningProseAboutFlagsIsNotAnInvocation PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestTokenizeJoinLookaheadIsBounded PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
```

## CI leaf accounting

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<account>/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; rc=0; /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.ci-required/runner-policy.log |
| changes | LOCAL-PASS | Closure command rc=0; /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | Closure filter credential_provider: no match. |
| pack-gate | NOT-TRIGGERED | Closure filter packs: no match. |
| windows-lane | LOCAL-PASS | Exact CI Windows/Darwin build and test-link commands, including nogo; bash /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.ci-required/windows-lane.sh; rc=0; /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.ci-required/windows-lane-result.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; native-job reach is none. |

ci_required_accounting: six leaf rows above; Check is an aggregator.

## Isolation and retained evidence

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.O2RRFF head=e54b3acba6ac tree=9b173e981c0e dir=/var/tmp/gc-fresh-tree.qPOR5A modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.O2RRFF,bazel-out
GATE_BASE_RECORD base=77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.qPOR5A
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.45 run_max_load=13.45 run_mean_load=13.45 run_readings=1 wait_first_load=12.45 wait_max_load=12.45 wait_mean_load=12.45 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-0ssffqje-policy.yGN5jM/telemetry/gate.w1-2058414 sweeps=81 gaps=0 source_errors=0 unsupported=6 bytes=277489 overhead_cpu_ms=666
```

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.O2RRFF head=e54b3acba6ac tree=9b173e981c0e dir=/var/tmp/gc-fresh-tree.QUCI6A modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.O2RRFF,bazel-out
GATE_BASE_RECORD base=77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.QUCI6A
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.71 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.71 wait_max_load=12.71 wait_mean_load=12.71 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-0ssffqje-drift.yvj7Nf/telemetry/gate.w1-2321486 sweeps=14 gaps=0 source_errors=0 unsupported=6 bytes=51218 overhead_cpu_ms=115
```

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.O2RRFF head=e54b3acba6ac tree=9b173e981c0e dir=/var/tmp/gc-fresh-tree.tgVffX modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.O2RRFF,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=9.87 run_max_load=15.57 run_mean_load=12.97 run_readings=7 wait_first_load=9.87 wait_max_load=9.87 wait_mean_load=9.87 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-heavy-gate/runs/ga-0ssffqje.ci-required/windows-lane/telemetry/gate.w1-3801288 sweeps=221 gaps=0 source_errors=0 unsupported=6 bytes=701559 overhead_cpu_ms=1781
```

Full execution record retained: 6212 lines; /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/evidence/execution.json; SHA256 90a03ec707cbe3cc66ec1dff8a86ea408ccf1edab3eb1f91de5e89e27ee2547a.
Full skip inventory retained: 4908 lines; /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/skip-inventory.json; SHA256 105a031155e32e1aaa5e69d03efee05ba78d47f86564ba688c548ca096d0b5ce.
Full floor steps retained: 1123 lines; /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/floor-topup.json; SHA256 5a3e287fdd4150ec487551d7669974fef4c2c79a579fdeef5b8401b8d9a041ca.
Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.ci-required/closure.txt; SHA256 a0b2e6fafeeb2f5053ff325e88a1a55ec942f35ccf95fa1bcd62b4f0900e85d6.
Full Windows native reach retained: 45 lines; /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.ci-required/windows-native-reach.json; SHA256 9e54a16ede53825eedf990144530bac2e5140ad6f8073810e37631284f4c7ebf.

Full per-test logs retained: /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/evidence/remote/logs; 605 logs, 534 with Go result lines.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/evidence/remote","gate_base":"77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562","gate_head":"23aa751d16736d29abe6199534a04d19ccd0f75b","admission":{"class":"remote","floor_gib":25.0,"free_gib":55.07469177246094,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562","head":"23aa751d16736d29abe6199534a04d19ccd0f75b","merge":"e54b3acba6ac5d352c53070a14fa844905fde2e6","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"5500e7491e6cc0dc83f02d776db93026b704d66df4c85c6cfc0cc2a30b7acfe2"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13388.251,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":61.095,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=61.82 load5=65.51 load15=31.37 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=44.27 load5=61.27 load15=30.70 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=44.27 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.34 57.07 30.12 4/863 42071"],"window":{"readings":6,"max_load1":"44.27","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43095}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":8.38,"run_max_load":11.47,"run_mean_load":10.34,"run_readings":6,"wait_first_load":8.38,"wait_max_load":8.38,"wait_mean_load":8.38,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":101},"top_level_counts_by_reason_class":{"other":252,"environment-absence":54},"tests":{"elided_array":{"items":612,"bytes":219507}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":166689,"FAIL":0,"SKIP":627},"diff_tests_executed":"diff_tests_executed:\n  TestParseHelpFlagsToSetsPflagPluralTypesAreValues PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestPositionalCountTableHasEveryManifestSubcommand PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsCommandSubstitutionIsNotAPositional PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsDepListTakesTwoIDs PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsKeepsScanningAfterInvocationEnds PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsPositionalBudgetEndsInvocation PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsPositionalBudgetPerSubcommand PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsProseAfterPositionalDoesNotBleedIntoOtherCommands PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsQuotedCommandStringIsStillScanned PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsQuotedTitleIsOneArgument PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsStillReportsTyposWithinPositionalBudget PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsStringsTypedValueFlagsKeepScanning PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsWarningProseAboutFlagsIsNotAnInvocation PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestTokenizeJoinLookaheadIsBounded PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\nGATE_TEST_EVIDENCE_RESULT ok: 14 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0ssffqje.c3/evidence
