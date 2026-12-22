# Release gate: preserve Copilot and Cursor hook messages (ga-0wek854y)

**Verdict:** **PASS**

Evaluated 2026-12-22T12:42:43.544844+00:00. This PASS authorizes PR publication. Merge requires green CI on the published head, including the native Windows lane.

deploy_mode: remote
reviewed_commit: 9837ca1207e8ab2f25e1d779c011ba2911a45a2f
review_bead: ga-6h41jp5i; build_bead: ga-m4xy49
gate_base: 477e496bc039dd58d3c8af04e36edfcc8f18b1da
gate_head: 3636c0c759dd6af0d00f9e45c790217c880608b8
gate_tree: 9213adc7fbeb2fd72afcda02d6aca1af00df6cee
merge_state: clean (origin/main@477e496bc039dd58d3c8af04e36edfcc8f18b1da)
gate_base_kind: current-tip
merge_validation: merge result built and vetted here; merge-time checks remain required

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS. Closed review ga-6h41jp5i records verdict pass bound to the exact git-resolved reviewed commit. No carryover or reviewer-added tests. |
| 2 | Acceptance criteria met | PASS. Copilot/Cursor submit hooks no longer drain nudges or mail into discarded output. Session-start prime and compaction handoff remain. Seven recognized released documents upgrade with backups; edited/custom documents remain untouched. All eight changed tests pass independently. |
| 3 | Tests pass | PASS. Canonical full-suite runner exit 0; criterion3_valid=true. Unit 317/317, acceptance 8/8, integration-packages 41/41, full integration 17/17 shards, both latency tests PASS under clear probe, all 14 floor steps exit 0. Required-CI accounting is below. |
| 4 | No unresolved HIGH findings | PASS. The final review reports no security finding or blocking finding. |
| 5 | Clean branch | PASS. The isolated deploy branch at the reviewed commit has empty git status. This record is the only publication change; final post-commit cleanliness is checked before push. |
| 6 | Merge state and build/vet | PASS. Clean scratch merge against the recorded base. bazel build --config=remote-exec --noremote_local_fallback //... succeeds across 1,532 targets, including nogo; 169.377 s. |
| 7 | Single feature theme | PASS. Six source commits cite the accepted build bead and address one hook-message-loss behavior and its safe rollout. The ancestry guard accepts the complete source range. |

Acceptance limits: the two pre-v1.3.0 Cursor documents remain un-upgraded as the README documents and the tests pin. The OpenCode/MimoCode half is separately tracked by ga-bfvxmcvb, predating this review; it is outside this reviewed diff. All seven frozen managed-hook constants independently byte-match the cited local release-tag blobs.

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-0wek854y.az5gj4hu --base 477e496bc039dd58d3c8af04e36edfcc8f18b1da --bead-json /var/tmp/ga-0wek854y-gate._6gvxwk1/c3-bead.json --owned /var/tmp/ga-0wek854y-gate._6gvxwk1/owned.txt --run-dir /var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence (detached; original run path remains an alias)
phase_targets: unit=make -k check (bazel test //... plus shell guards); acceptance=bazel test --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests; integration-packages=bazel test --config=integration //test:integration_packages; integration-full=bazel test --config=integration --test_arg=-test.v --test_arg=-test.skip=<canonical latency regex> //test/integration:integration_test; integration-latency=bazel test --config=integration --test_arg=-test.v --test_filter=<same latency regex> --test_sharding_strategy=disabled --run_under=<farm probe> //test/integration:integration_test (all recorded BAZEL_FLAGS below apply)
pack_evidence_commit: a6766498e4e6f451e6d647c3a5f5eb02fd323a3f
test_cmd_scope: full-suite
test_counts: PASS=168217 FAIL=0 SKIP=630; top-level result lines summed per job over all kept logs, including floor logs
floor_counts: PASS=24 FAIL=0 SKIP=16 (subset of the combined count)
test_exec_mode: remote-exec
test_exec_bep: {"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: none
admission: {"class":"remote","floor_gib":25.0,"free_gib":937.2898330688477,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 14047.277
owned_topup: []
latency_leg: measured under probe clear on first attempt; TestGcBdLatencyBudget PASS; TestGcSeatHookLatencyBudget PASS
heavy_mode: none
split_strict: {"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null}
delta_gate: shadow; full suite; no PR record, no narrowing
waiver_ref: none (no waiver path on gascity)
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-only owned test)
test_log_dir: /var/tmp/ga-0wek854y-gate._6gvxwk1/runs/ga-0wek854y.c3/evidence/remote/logs
floor_test_log_dir: /var/tmp/ga-0wek854y-gate._6gvxwk1/runs/ga-0wek854y.c3/evidence/remote/floor-logs
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 8.03
run_max_load: 11.11
run_mean_load: 7.01
run_readings: 43
floor_load: {"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":5.73,"run_max_load":8.72,"run_mean_load":7.95,"run_readings":6,"wait_first_load":5.73,"wait_max_load":5.73,"wait_mean_load":5.73,"wait_readings":1,"read_errors":0}
floor_remote_slot: {"released":true,"outcome":"released"}

diff_tests_executed:
  TestDiscardedOutputOverlaysRunNoConsumptiveHooks PASS (unit-18ff77d2ebe2a811ec81.log)
  TestInstallCopilotHookPreservesUserAuthoredFile PASS (unit-18ff77d2ebe2a811ec81.log)
  TestInstallLeavesUnadoptedReleasedHooks PASS (unit-18ff77d2ebe2a811ec81.log)
  TestInstallOverlayManagedProviders PASS (unit-18ff77d2ebe2a811ec81.log)
  TestInstallPreservesEditedReleasedHooks PASS (unit-18ff77d2ebe2a811ec81.log)
  TestInstallUpgradesReleasedDiscardedOutputHooks PASS (unit-18ff77d2ebe2a811ec81.log)
  TestManagedOverlayHookPathsCoverEveryVersionedFile PASS (unit-18ff77d2ebe2a811ec81.log)
  TestOverlayProviderHookCommandsAppendPathAndUseGCBinVar PASS (unit-18ff77d2ebe2a811ec81.log)
GATE_TEST_EVIDENCE_RESULT ok: 8 diff-owned tests verified by name

Per-phase commands use the following exact recorded flags. The canonical phase program runs make -k check; both acceptance targets; the integration_packages suite; full integration excluding only the two latency tests; and those two tests alone with sharding disabled and the farm probe.
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

policy_lane: PASS; make lint with remote nogo flags, plus make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary
format_lane: PASS; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test
drift_lane: PASS; make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code
fast_lane: PASS; each lane ran in its own fresh view of the recorded merge head
known_red_precheck: proceed nothing-known-red; tracker ga-1ptv4jey is stale because check-routed-test-rows passes
failure_attribution: none (0 failed tests or lanes)
skip_justification: all skips are outside the changed hook tests. The retained inventory records platform-only cases, unsupported provider capabilities, unsupported storage topologies, helper-process branches, explicit opt-in/service requirements and separately tracked pending coverage. Every environment-absence package was attempted in the native floor; all 14 floor steps exited 0. No internal/hooks test skipped. The only changed test helpers belong to that package, whose complete owned set passed.
skip_inventory: {"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56}}

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-0wek854y.az5gj4hu 477e496bc039dd58d3c8af04e36edfcc8f18b1da 9837ca1207e8ab2f25e1d779c011ba2911a45a2f fork; exit0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status
ci_required_accounting:
```text
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<artifact> python3 .github/workflows/scripts/runner_policy.py; exit0; runner-policy.log and runner-policy.output
changes | LOCAL-PASS | ci_required_triggers.py merged-tree path-filter evaluation; exit0; ../ci-closure.txt
credential-provider-windows | NOT-TRIGGERED | needs.changes.outputs.credential_provider == 'true'; no matching path
pack-gate | NOT-TRIGGERED | needs.changes.outputs.packs == 'true'; no matching path
windows-lane | LOCAL-PASS | Exact four workflow run steps, including tools/nogo working directory; fresh-tree-run -> load-gate-run -> isolated-test-run -> windows-lane.sh; exit0; proof/windows-lane/output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to blacksmith-4vcpu-windows-2025 or windows-latest; reach computed from both native-test lists at GOOS=windows CGO_ENABLED=0; windows-native-reach.json
```
ci_accounting_log_root: /var/tmp/ga-0wek854y-gate._6gvxwk1/ci-required
windows_reach (native Windows test lane): two changed core overlay JSON inputs, computed from the test-binary import closure under windows/amd64 with cgo=0 and both native allowlists. All module/test cross-compiles passed, including the tools/nogo analyzers. Native Windows execution is deferred, not claimed locally.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

Retained evidence:
Full execution record retained: 6245 lines; /var/tmp/ga-0wek854y-gate._6gvxwk1/runs/ga-0wek854y.c3/evidence/execution.json; SHA256 a9673ccb67675617fa918edacb3f70e9dee3b0b13db32085a3501c87af56f3f9.
Full skip inventory retained: 4914 lines; /var/tmp/ga-0wek854y-gate._6gvxwk1/runs/ga-0wek854y.c3/evidence/remote/skip-inventory.json; SHA256 d7c3c5b9576a02ac6a6d1b521ee03ed85118e73f71ddfb19761631886ff38c3c.
Full floor plan and results retained: 1140 lines; /var/tmp/ga-0wek854y-gate._6gvxwk1/runs/ga-0wek854y.c3/evidence/remote/floor-topup.json; SHA256 f0908063989db95b41364ae22d8551d8ea9e8c7a568deac47a2c62d7f46a94de.
Full by-name re-read retained: 14 lines; /var/tmp/ga-0wek854y-gate._6gvxwk1/by-name-reviewed.txt; SHA256 6e517b7b3f855353ddd0f264f9a7bb3e3cc1e7581e60748a5206df90e742c82e.
Full CI closure retained: 17 lines; /var/tmp/ga-0wek854y-gate._6gvxwk1/ci-closure.txt; SHA256 dd2e4412324e55ad3943d9a41addbeddabe0baccb83dc39549687f47a8894950.
Full Windows CI job output retained: 531 lines; /var/tmp/ga-0wek854y-gate._6gvxwk1/ci-required/proof/windows-lane/output.txt; SHA256 bd58a1b7981407b51350ac6f418a7dc0e9301c7c9340fc4108a782efdfbb7fd4.
Full Windows native reach retained: 17 lines; /var/tmp/ga-0wek854y-gate._6gvxwk1/ci-required/windows-native-reach.json; SHA256 5c9ec0d56107b789e2538a924ae6793d43120c1eb75e2bb1cc365cfe419cecd1.
Full released-shape proof retained: 44 lines; /var/tmp/ga-0wek854y-gate._6gvxwk1/released-shape-proof.json; SHA256 edf929a8a39868d9498f1a5bcea4b98c8f1f7f2ce2137438a8d54de5c80c34ca.

Compact execution record:
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote","gate_base":"477e496bc039dd58d3c8af04e36edfcc8f18b1da","gate_head":"9837ca1207e8ab2f25e1d779c011ba2911a45a2f","admission":{"class":"remote","floor_gib":25.0,"free_gib":937.2898330688477,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"477e496bc039dd58d3c8af04e36edfcc8f18b1da","head":"9837ca1207e8ab2f25e1d779c011ba2911a45a2f","merge":"3636c0c759dd6af0d00f9e45c790217c880608b8","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"03da5e188be06e3316711a16cb99e2a99d832892fe15740e5605b54b3420130e"},"test_exec_bep":{"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":14047.277,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":59.092,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=62.03 load5=72.50 load15=40.65 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=44.42 load5=67.80 load15=39.78 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=44.42 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.29 62.80 38.87 7/976 41131"],"window":{"readings":5,"max_load1":"44.42","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43155}},"log_dir":"/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":5.73,"run_max_load":8.72,"run_mean_load":7.95,"run_readings":6,"wait_first_load":5.73,"wait_max_load":5.73,"wait_mean_load":5.73,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":217024}}},"test_cmd":["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-0wek854y-gate._6gvxwk1/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"],"test_counts":{"PASS":168217,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestDiscardedOutputOverlaysRunNoConsumptiveHooks PASS (unit-18ff77d2ebe2a811ec81.log)\n  TestInstallCopilotHookPreservesUserAuthoredFile PASS (unit-18ff77d2ebe2a811ec81.log)\n  TestInstallLeavesUnadoptedReleasedHooks PASS (unit-18ff77d2ebe2a811ec81.log)\n  TestInstallOverlayManagedProviders PASS (unit-18ff77d2ebe2a811ec81.log)\n  TestInstallPreservesEditedReleasedHooks PASS (unit-18ff77d2ebe2a811ec81.log)\n  TestInstallUpgradesReleasedDiscardedOutputHooks PASS (unit-18ff77d2ebe2a811ec81.log)\n  TestManagedOverlayHookPathsCoverEveryVersionedFile PASS (unit-18ff77d2ebe2a811ec81.log)\n  TestOverlayProviderHookCommandsAppendPathAndUseGCBinVar PASS (unit-18ff77d2ebe2a811ec81.log)\nGATE_TEST_EVIDENCE_RESULT ok: 8 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/ga-0wek854y-gate._6gvxwk1/runs/ga-0wek854y.c3/evidence
