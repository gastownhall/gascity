**Verdict:** **PASS**

# Orphan restore provenance release gate

Bead: ga-94up1ilz; build: ga-go3c392; review: ga-4rlgowpe. Evaluated 2026-12-04T09:15:53+00:00.
Reviewed source: `5fa0c3696672f468d1d65a0127f00b6667c5b668`. Deployment branch: `deploy/ga-94up1ilz-gate`. Source branch is provenance only.

| Criterion | Verdict | Evidence |
|---|---|---|
| 1. Review PASS | PASS | Exact reviewed source has the reviewer PASS; no carryover or reviewer-added commit. |
| 2. Acceptance criteria | PASS | Both restore-log tests passed by name; code and documentation mapping below. |
| 3. Tests and required lanes | PASS | Complete fresh five-phase farm suite and native floor; all triggered local CI jobs passed; native Windows job deferred to PR CI. |
| 4. HIGH review findings | PASS | Zero unresolved HIGH findings. Nonblocking documentation follow-up remains ga-cd8sjcxu. |
| 5. Branch cleanliness | PASS | Input checkout was clean; release record is the sole deployment artifact. |
| 6. Merge validation | PASS | Clean merge result built and vetted against the pinned base. |
| 7. Feature theme | PASS | One theme: per-restore orphan-sweep audit logging and its provenance/park documentation. |

merge_state: clean (origin/main@a34ec576179a)
gate_base_kind: current-tip
gate_base: a34ec576179ab4ee6f6a394c11244254cb34f28a
gate_head: 5fa0c3696672f468d1d65a0127f00b6667c5b668
merge_head: 96ad478eb303168c068bf166a167302b241dc41c
merge_tree: 922b6a60d91cb9e7b8cec9cab5e3418eb459b546
merge_validation: the clean merge result built/vetted here; merge authority verifies the eventual merge tree.

## Acceptance evidence

- Delta restores collect bead, route, session ID and name and log each restore with lane=delta. The added delta test covers a quiet tick, a restore, and another quiet tick.
- Backstop restore logs include the same provenance fields and lane=backstop. The added backstop test asserts exactly one restore line and all fields.
- The lane, sweep and predicate comments and contributor guide describe claim residue, canonical holds, status parks, note-only parks and the single-candidate Live.Get status limitation.
- The existing dispatch-hold checks in the predicate and carriedPoolRoute are present; the reviewed range adds no duplicate hold implementation.
- The predicate body and the zero-ledger-read steady tick remain unchanged. There are no new keys, labels, event types, configuration fields, exported surfaces, dependencies or test targets.

The earlier hold-check commit is present in the pinned base, and both existing HasDispatchHold checks are present. The source range adds no duplicate implementation.
The reviewer explicitly recorded nonblocking wording findings in ga-cd8sjcxu: writer attribution, the residue wording, and removal of the known-gap text after the separate status-read fix lands. This deploy carries the reviewed text without additional changes.

## Build and fast lane

criterion-6-merge-validated: PASS
build_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-94up1ilz -- bazel build --config=remote-exec //...
build_result: rc=0, 1511 targets; build and nogo/vet completed. The initial remote-only CAS lost-object rc34 produced no test verdict; its single permitted load-gated fallback build passed.
fast_lane: PASS; merge_head=96ad478eb303
format: run-pinned-lint.sh -- make fmt-check; rc=0
policy_lane: pinned-base shell guards and bazel build --config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix //...; rc=0
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code; rc=0
known_red_precheck: proceed reason=nothing-known-red; stale tracker ga-1ptv4jey passes check-routed-test-rows here.
heavy_mode: none
canonical_test_command: docs/PROJECT_MANIFEST.md is absent. TESTING.md and the Makefile define Bazel unit, acceptance and integration tiers; the standard gate-criterion3.sh runner executes them.

## Test evidence

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-94up1ilz GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.upxuSQ --base a34ec576179ab4ee6f6a394c11244254cb34f28a --bead-json /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-94up1ilz-20261204.e4KHqvWa/bead-c3.json --owned /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-94up1ilz-20261204.e4KHqvWa/diff-owned.txt --run-dir /var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_log_dir: /var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/logs

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/logs logs=572 logs_with_results=503
test_counts: PASS=162687 FAIL=0 SKIP=612
  (top-level result lines, column 0, summed over the 572 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestDetachedOrphanBackstopLogsEveryRestoreWithItsProvenance PASS (integration-packages-cb110414c557c0928e82.log, unit-5a9df316125cd0aeff2e.log)
  TestDetachedOrphanDeltaLogsEveryRestoreWithItsProvenance PASS (integration-packages-75f7330b9b673df65e4f.log, unit-cd6930bb0d0da8646500.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
```

Each phase used the flags recorded verbatim below; unit is make -k check, followed by acceptance, integration-packages, full integration minus the computed latency list, and that latency list in its own clear-probe lane.
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

test_exec_bep: {"unit":{"results":429,"remote_executed":429,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"class":"remote","floor_gib":25.0,"free_gib":62.196311950683594,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 14229.698
owned_topup: []
delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"a34ec576179ab4ee6f6a394c11244254cb34f28a","head":"5fa0c3696672f468d1d65a0127f00b6667c5b668","merge":"96ad478eb303168c068bf166a167302b241dc41c","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"ed89c2aab93b5bc0615b7ffb46568565d8e9da2381b8d46c80070f85fd29ada4"}
floor_topup: complete=true; all 14 steps rc=0; required absence top-ups, beadstest, Darwin compile and both runner self-tests ran.
latency_leg: {"complete":true,"verdict":"measured","rc":0,"message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS"}
skip_inventory: farm 598 event records (84 environment-absence, 514 other); native floor 72 event records.
skip_justification: all skips are not diff-owned. Phase/platform/configuration gates and optional provider/tool absences were inventoried; all environment-absence packages were attempted by the native floor. All 261 farm and 36 native cmd/gc skips match a pinned-base measurement under the corresponding phase or floor command. Other skipped test binaries exclude the only shared test hunk (the cmd/gc log import) from every gate-tag import closure; every skip site is unchanged.
not_owned_skip_evidence: 670 per-skip records retain the printed reason, unchanged site, matching COMPARE row where required, and every shared/helper hunk in reach; full pointer below.
diff_owned_evidence: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-94up1ilz-20261204.e4KHqvWa/diff-owned-explain.txt
platform_lane_log: n/a (no Windows-only diff-owned test)
ci_lane_run: n/a (no CI-configuration diff)
waiver_ref: none

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.upxuSQ a34ec576179ab4ee6f6a394c11244254cb34f28a 5fa0c3696672f468d1d65a0127f00b6667c5b668 fork; rc=0; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs need a status.
ci_required_accounting:

- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/deploy-ga-94up1ilz.jmWOub/accounting/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; rc=0; log=/var/tmp/deploy-ga-94up1ilz.jmWOub/accounting/runner-policy.log
- changes | LOCAL-PASS | ci_required_triggers.py closure command; rc=0; /var/tmp/deploy-ga-94up1ilz.jmWOub/accounting/closure.txt
- credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
- pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
- windows-lane | LOCAL-PASS | bash /var/tmp/deploy-ga-94up1ilz.jmWOub/accounting/windows-cross.sh; rc=0; /var/tmp/deploy-ga-94up1ilz.jmWOub/accounting/windows-result.txt; fresh view of merge head, admission + load gate + isolated-test-run
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Runner policy resolves runner_windows=blacksmith-4vcpu-windows-2025. Native allowlists and their Windows test dependency closure exclude every changed file; /var/tmp/deploy-ga-94up1ilz.jmWOub/accounting/native-windows-reach.json

windows_reach: none for both Windows jobs; credential-provider windows_reach.sh rc=0 and native allowlist GOOS=windows/GOARCH=amd64/CGO_ENABLED=0 go list -test -deps rc=0.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
The cross-compile job used each command from the gated workflow unchanged (including Windows analyzer compilation and the full macOS build/test-binary compilation). A gate PASS authorizes this PR to open; CI / required and the deferred native Windows job must be green on its head before merge.

## Abandoned run and corrected environment

The first criterion-3 run under the city .gc/artifacts failed its native push-gate-lock self-test (65 PASS, 2 FAIL: slots_dir.falls_back_to_repo_relative and slots_dir.linked_worktree_uses_common_git_dir); floor complete=false and criterion3_valid=false. It remains failed and retained at /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-94up1ilz-20261204.e4KHqvWa/c3/evidence. Its five passing farm phases are not used to complete this gate.
Closed tracker ga-8arookd was read in full: mayor disposition identifies the exact deterministic city-ancestor condition and authorizes a complete fresh run outside any city. The pinned-base shell library independently reports the real city from the old location and no city from the corrected /var/tmp location (run-location-proof.json). Neither shell assertion nor library changed; their pure-shell path-discovery execution cannot reach the logging diff. The one complete corrected run above is judged alone; no source edit, waiver, or stitched tail.

## Retained evidence

Full complete execution record retained: 5975 lines; /var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/execution.json; SHA256 b7e541d4a64ba992b3cc87597f9078978281fb3e9ab913aa7fb61485838b1803.
Full not-owned skip proofs retained: 10130 lines; /var/tmp/deploy-ga-94up1ilz.jmWOub/not-owned-skip-evidence.json; SHA256 dbd5371803b3bdcf407df791b4edd44a75d61e28a6932a54012bd828e6f13af9.
Full farm skip inventory retained: 4786 lines; /var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/skip-inventory.json; SHA256 0360b81f19e4eafc19199d5e9384eb97e008604905986847e265f64a8e288cee.
Full native skip inventory retained: 578 lines; /var/tmp/deploy-ga-94up1ilz.jmWOub/native-skip-inventory.json; SHA256 e86bd4da58eb51775b09e3bdb2ba31f000ae3d54cc86735a6c481e070be21ba6.
Full skip import closures retained: 1320 lines; /var/tmp/deploy-ga-94up1ilz.jmWOub/skip-import-closures.json; SHA256 25a7107e9963354d5427e5fcf5259c45470e6b5e6a70c54200ce3bab8699109e.
Full base skip results retained: 354 lines; /var/tmp/deploy-ga-94up1ilz.jmWOub/raw-base-skip-results.json; SHA256 0e01f489f90879f851631292c2f0dfa4a74a926691208a441e3a0aa647bcfad3.
Full native base comparison retained: 37 lines; /var/tmp/deploy-ga-94up1ilz.jmWOub/base-native-skips/comparison.txt; SHA256 20718ca174b4326e6dd20863f0f9837d3b040471accf063729bc34d9f9935a52.
Full Windows CI job commands retained: 15 lines; /var/tmp/deploy-ga-94up1ilz.jmWOub/accounting/windows-cross.sh; SHA256 d106b9c8e6cc20783268adc37757db9a930b37ec217d3458811c21b45e7ce6e4.
Full Windows CI job output retained: 517 lines; /var/tmp/deploy-ga-94up1ilz.jmWOub/accounting/windows-result.txt; SHA256 1ce3a7ba7d3b9e2a40ba2e45a29d901045a970188bb1ff25de76ab69eaca0192.
Full failed-run location proof retained: 14 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-94up1ilz-20261204.e4KHqvWa/run-location-proof.json; SHA256 b72067284ae6832cb198a9ec88ab339d8f8a98e419aee579c312ba7d78de7492.

Required worker-account comparison note (logs unmodified):
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a04, head rbe-a01)

Compact execution record:
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote","gate_base":"a34ec576179ab4ee6f6a394c11244254cb34f28a","gate_head":"5fa0c3696672f468d1d65a0127f00b6667c5b668","admission":{"class":"remote","floor_gib":25.0,"free_gib":62.196311950683594,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"a34ec576179ab4ee6f6a394c11244254cb34f28a","head":"5fa0c3696672f468d1d65a0127f00b6667c5b668","merge":"96ad478eb303168c068bf166a167302b241dc41c","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"ed89c2aab93b5bc0615b7ffb46568565d8e9da2381b8d46c80070f85fd29ada4"},"test_exec_bep":{"unit":{"results":429,"remote_executed":429,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":14229.698,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":117.325,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=69.18 load5=87.34 load15=54.99 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=49.69 load5=81.71 load15=53.82 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=11 max_load1=70.36 over_threshold=9 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 63.36 80.38 55.14 54/1625 55826"],"window":{"readings":11,"max_load1":"70.36","over_threshold":9,"threshold":50}},{"attempt":2,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":108.223,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=54.29 load5=75.64 load15=54.73 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=48.42 load5=73.68 load15=54.31 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=11 max_load1=48.42 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.20 65.92 52.53 6/972 56374"],"window":{"readings":11,"max_load1":"48.42","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":117.325,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":35240}},"log_dir":"/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":11.81,"run_max_load":11.73,"run_mean_load":11.53,"run_readings":2,"wait_first_load":11.81,"wait_max_load":11.81,"wait_mean_load":11.81,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":84},"top_level_counts_by_reason_class":{"other":256,"environment-absence":37},"tests":{"elided_array":{"items":598,"bytes":212383}}},"test_cmd":["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-94up1ilz.jmWOub/c3/evidence-2/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"],"test_counts":{"PASS":162687,"FAIL":0,"SKIP":612},"diff_tests_executed":"diff_tests_executed:\n  TestDetachedOrphanBackstopLogsEveryRestoreWithItsProvenance PASS (integration-packages-cb110414c557c0928e82.log, unit-5a9df316125cd0aeff2e.log)\n  TestDetachedOrphanDeltaLogsEveryRestoreWithItsProvenance PASS (integration-packages-75f7330b9b673df65e4f.log, unit-cd6930bb0d0da8646500.log)\nGATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-94up1ilz.c3/evidence-2
