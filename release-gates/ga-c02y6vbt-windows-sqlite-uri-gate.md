# Release gate: Windows SQLite file URI authority

**Verdict:** **PASS**

Recorded 2026-12-02T05:49:03.699933+00:00. Deploy ga-c02y6vbt; build ga-a7evfzqd; review ga-0vfu5bdj.
Reviewed source: `39bd9f835195c08dbb9d97b5a389fc279fe8f5c0` (resolved commit). Source builder/ga-a7evfzqd is provenance only. Isolated publication target: deploy/ga-c02y6vbt-gate.
DEPLOY_MODE: remote; PUSH_REMOTE: origin (dry-run exit 0); BASE_REF: origin/main. Pinned gate base `8895ed1a20d2cfd56f0f513a698cdca04e38054c`; merged build/test tree `52953a0754f4a6db13de7d43501a277209e9493b`.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Closed review ga-0vfu5bdj names this exact resolved source. Two source commits implement the reviewed RED/GREEN pair. No carryover or reviewer-added source substitution. |
| 2 | Acceptance criteria | PASS | One lexical helper serves all three URI constructions; both added DSN tests PASS by name; native Windows controlled run passes every required real split-store test with identical internal/beads inputs; complexity-diff reports no threshold changes. |
| 3 | Tests and required CI | PASS | Full fresh five-phase remote gate and complete native floor pass. Every owned test PASS; six CI-required leaves accounted at the exact reviewed source under the mayor’s per-bead draft order. |
| 4 | No unresolved HIGH | PASS | Review has no blocker, major or HIGH finding. Non-blocking comment wording and independent subtest ordering observations do not change behavior. Adjacent storebinding URI work is separately tracked as ga-7njwd84s. |
| 5 | Clean branch | PASS | Source-only isolated branch clean before this record. The record is the sole deployer change; publication guards require the committed branch clean. |
| 6 | Merge state and build/vet | PASS | Clean merge onto origin/main@8895ed1a20d2cfd56f0f513a698cdca04e38054c; bazel build --config=remote-exec --noremote_local_fallback //... exit 0, 1505 targets, includes nogo. No rebase or manual conflict resolution. |
| 7 | Single feature theme | PASS | Three internal/beads files implement one SQLite file-URI fix and its tests, +95/-2 across the reviewed range. No CI configuration, dependency, internal-document or independent feature changes. |

merge_state: clean (origin/main@8895ed1a20d2cfd56f0f513a698cdca04e38054c)
gate_base_kind: current-tip
merge_validation: the pinned merged tree built and passed; MPR owns final merge-time validation under the merge-time guarantee.
preflight: source-to-PR lookup before this draft returned no target PR. Scratch #9700 is an intentionally closed native acceptance experiment on a different head, not this deploy target.
ancestry_scope: both verified linked IDs ga-c02y6vbt and ga-a7evfzqd accepted; source authors Jim Wordelman/quad341. No live stack or denylisted .claude path. Source branch was never a deployer push target.

Acceptance evidence:

- sqliteFileURI recognizes an ASCII drive letter, colon and slash/backslash lexically, prepends a slash and normalizes separators. url.URL encodes path and query independently. POSIX rendering, query modes, transaction lock and pragmas are preserved. UNC and extended-length paths remain outside the helper’s scope.
- sqliteStoreDSNWithOptions, sqliteSnapshotSourceDSN and withImmutableSQLite all use the one helper. Store, writer, read-only, private-recovery and snapshot-source builders are covered by the added table tests. Existing DSN tests remain in the full suite.
- TestSQLiteDSNRendersWindowsDrivePathsWithAnEmptyAuthority and TestSQLiteDSNKeepsPOSIXPathsUnchanged both have literal PASS in the canonical unit phase. Backslash and forward-slash drive paths, empty authority, decoded path, modes, busy_timeout and encoded POSIX punctuation are checked.
- TDD history independently checked: test-only RED 5bb15c4aacd6a8fc7dca16de340d8b0c5f26f1c4 precedes GREEN 39bd9f835195c08dbb9d97b5a389fc279fe8f5c0; production sqlite_store.go/sqlite_snapshot.go at RED equals the source merge base. Reviewer independently reproduced the RED failures. This gate’s GREEN evidence is its own fresh full suite, not a copied review result.
- doltlite_read_store.go constructions inspected: they concatenate file: with the path and do not introduce the authority involved here. The contract leaves that distinct form outside this change; no broader UNC, relative-path or doltlite claim.
- Native Windows proof below: all ten split-store sling tests PASS, no FAIL line, cgo=0 header, package summary, job 152s below the 900s reopen bound. Source internal/beads tree equivalence checked mechanically.
- Zero complexity growth: fresh view, gate-base.sh run -- make complexity-diff against the pinned gate base; no new/regressed threshold, output “complexity: no threshold changes”. Baseline JSON untouched.

Fast lane (all completed before the suite, separate fresh-tree-run.sh views):
- build/vet: gate-step-run.py -- isolated-test-run.sh --bead ga-c02y6vbt -- bazel build --config=remote-exec --noremote_local_fallback //...; exit 0.
- format_lane: gate-base.sh run -- run-pinned-lint.sh -- make fmt-check; golangci-lint pin/resolved 2.14.0, mismatch=false; exit 0.
- policy_lane: gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; then make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; all exit 0.
- drift_lane: make bazel-sync then git diff --exit-code, exit 0. Source of this lane: .github/workflows/bazel.yml. Gazelle diagnostics are retained; the required generation/drift verdict is clean.
- policy_attribution: none. make check-hooks confirms .githooks. ICU74 check OK; rootless Podman socket present.

Criterion-3 execution:
test_cmd_scope: full-suite
test_exec_mode: remote-exec
Launcher: gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3 --key ga-c02y6vbt-c3-full -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-c02y6vbt GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 gate-criterion3.sh --repo /var/tmp/gc-merge-validate.BacqMf --base 8895ed1a20d2cfd56f0f513a698cdca04e38054c --bead-json /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/bead.json --pr-json /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/pr.json --owned /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence; exit 0.
Canonical phase flags actually recorded:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
Phase scope: unit make -k check; both acceptance and solo acceptance targets; all integration_packages; full integration with only the separately measured latency names split off; complete latency lane. All five farm phases force fresh test results and disable local fallback.
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence/remote/logs logs=573 logs_with_results=504
test_counts: PASS=160672 FAIL=0 SKIP=618
  (top-level result lines, column 0, summed over the 573 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-13.log floor-14.log floor-15.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestSQLiteDSNKeepsPOSIXPathsUnchanged PASS (integration-packages-a9e2a6fbbc2774327994.log, unit-364160de6f2f808aa619.log)
  TestSQLiteDSNRendersWindowsDrivePathsWithAnEmptyAuthority PASS (integration-packages-20cfdbabba8f52b16e0b.log, unit-7f2c404ca64cd2da0395.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
Top-level result events are summed across retained job logs; repeated jobs count repeatedly; subtests excluded. By-name rows above verify both owned tests.
phase_results: {"unit":{"test_exec_mode":"remote-exec","test_exec_bep":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"farm_test_seconds":4332.777,"verdicts":428,"transport_failure":false,"errors":[]},"acceptance":{"test_exec_mode":"remote-exec","test_exec_bep":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"farm_test_seconds":1628.844,"verdicts":25,"transport_failure":false,"errors":[]},"integration-packages":{"test_exec_mode":"remote-exec","test_exec_bep":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"farm_test_seconds":4341.302,"verdicts":87,"transport_failure":false,"errors":[]},"integration-full":{"test_exec_mode":"remote-exec","test_exec_bep":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"farm_test_seconds":3353.516,"verdicts":16,"transport_failure":false,"errors":[]},"integration-latency":{"test_exec_mode":"remote-exec","test_exec_bep":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"farm_test_seconds":46.1,"verdicts":1,"transport_failure":false,"errors":[]}}
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence/remote/logs
test_exec_bep: {"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none
admission: {"class":"remote","floor_gib":25.0,"free_gib":58.35940170288086,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 13702.539
owned_topup: both owned tests passed in the full unit phase, none missing. platform_lane_log: n/a (no windows-tagged owned test).
floor_topup: 16 steps complete, every exit 0; beadstest, Darwin compile, runner self-tests and all environment-absence selections. Remote admission released before native floor.
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 42.76
run_max_load: 40.05
run_mean_load: 35.04
run_readings: 7
floor_load: {"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":42.76,"run_max_load":40.05,"run_mean_load":35.04,"run_readings":7,"wait_first_load":83.67,"wait_max_load":83.67,"wait_mean_load":70.22,"wait_readings":21,"read_errors":0}
latency_leg: measured; clear-probe lane evidence and all attempts retained in compact/full execution.
skip_inventory: 676 farm/floor skip events including subtests; 321 distinct source sites all UNCHANGED, zero unresolved sites. All environment-absence selections received native floor checks.
skip_justification: no owned SKIP. Source sites audited against the actual merged test tree and pinned base, so incoming main changes cannot shift source-line evidence. Source-vs-base and merged-vs-base ownership sets are identical; neither explain report contains SHARED-HUNKS or HELPER-HUNKS. Unchanged platform/capability/environment guards remain in the retained reason inventory; the SQLite conformance tests exercise store opening rather than skipping it.
failure_attribution: none (zero failed events). waiver_ref: none; no waived criterion.
heavy_mode: none (classifier verified no selected heavy package).
delta_gate: shadow/full, reason not-gate-pr (provenance metadata names builder/ga-a7evfzqd); no narrowing.
ci_lane_run: n/a (no CI-config change). ci_required_ci_run: 46815460528, own draft PR #9711 under the per-bead mayor order; see 3e accounting below.

Compact execution record:
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence/remote","gate_base":"8895ed1a20d2cfd56f0f513a698cdca04e38054c","gate_head":"39bd9f835195c08dbb9d97b5a389fc279fe8f5c0","admission":{"class":"remote","floor_gib":25.0,"free_gib":58.35940170288086,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"branch 'builder/ga-a7evfzqd' is not deploy/*-gate","applied":false,"base":"8895ed1a20d2cfd56f0f513a698cdca04e38054c","head":"39bd9f835195c08dbb9d97b5a389fc279fe8f5c0","merge":"52953a0754f4a6db13de7d43501a277209e9493b","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"cc904664c7e0429dfc33cd967f6a787a3320e78d0afa679a9c56a5f56c4a9838"},"test_exec_bep":{"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":13702.539,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":46.1,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=42.76 load5=78.73 load15=44.42 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=42.76 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 27.70 71.61 43.14 8/1006 56761"],"window":{"readings":6,"max_load1":"42.76","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":42.76,"run_max_load":40.05,"run_mean_load":35.04,"run_readings":7,"wait_first_load":83.67,"wait_max_load":83.67,"wait_mean_load":70.22,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216107}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":160672,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestSQLiteDSNKeepsPOSIXPathsUnchanged PASS (integration-packages-a9e2a6fbbc2774327994.log, unit-364160de6f2f808aa619.log)\n  TestSQLiteDSNRendersWindowsDrivePathsWithAnEmptyAuthority PASS (integration-packages-20cfdbabba8f52b16e0b.log, unit-7f2c404ca64cd2da0395.log)\nGATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name\n"}
```
Full execution.json retained: 6083 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence/execution.json; SHA256 7cc9840c700989c951d094dcf18af916d7553e2c81abd55b81dbdd5fca341683.
Full full test results retained: 8 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/audit/test-evidence-final.txt; SHA256 5e2090261025a4ca2f23a44b1d6243596da16192c02eda5faf07ab3fd0fafd74.
Full reviewed-source test ownership retained: 13 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/audit/diff-owned-explain.txt; SHA256 e311c8b7c2e72ccd53f0b0a626e74a76b472deb8ef587d5d00c12177cb01a656.
Full tested-merge test ownership retained: 13 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/audit/diff-owned-merged-explain.txt; SHA256 e7a74618382b0c903009d6a8a13a6c59f9fe711c9558d68811bd5d3a61cdd667.
Full skip inventory and source audit retained: 5475 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/audit/skip-inventory-audit.json; SHA256 b4d0a9e4dc5a393ccbf3713dc3c38aedc743dd04a22a9e6da146df1cb21af64d.
Full skip source-site proofs retained: 321 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/audit/skip-sites.txt; SHA256 b544f379dbd2030a4ebce4b19117d67275da1e52c45573fa45492745d2060c83.
Full build evidence retained: 229 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/audit/build-evidence.txt; SHA256 8b615ea5accb0228bf373ca50d164d927da52495c1748ad0c12069cfc4ec18ac.
Full fast-lane evidence retained: 179 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/audit/fast-evidence.txt; SHA256 09d30e1098b58042e0b8b33521d78f3c1562742b981a40b7626973bbe8a2950e.
Full TDD history retained: 2 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/audit/tdd-history.txt; SHA256 75fd57f3297b15a7522414f32f25097172a8a7f1799e73b626269de5430e79d4.

Native Windows acceptance (separate from the exact-source CI-required account):
- Own scratch PR #9700 verified CLOSED/unmerged/draft; its remote branch is gone. Run 46759699595, job 143044993209 SUCCESS, 152.0 seconds. Native head 284fc1cc37f07b06142254a05b339ef1151868a2 resolves; internal/beads tree is identical to reviewed source 39bd9f835195c08dbb9d97b5a389fc279fe8f5c0.
- Artifact 15547686808: windows-lane-test-284fc1cc37f07b06142254a05b339ef1151868a2-1; log SHA256 17914a5c09e56432535ed0e5e08d5e98338e75c9f435c21481ce385c58eef9ab. cgo=0 header,458 PASS/0 FAIL/0 SKIP; sling package summary present. All ten required test names have a literal PASS, with observed line numbers in the proof.
Full native accepted proof retained: 97 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.native-evidence/accepted-proof.json; SHA256 5ec7ef0d6eb9baf8f4a9d978a4ab3bfe769f56d912498483bae823e41ee3a958.
Full native raw log retained: 1671 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.native-evidence/windows-native.log; SHA256 17914a5c09e56432535ed0e5e08d5e98338e75c9f435c21481ce385c58eef9ab.

CI-required accounting:
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.BacqMf 8895ed1a20d2cfd56f0f513a698cdca04e38054c 39bd9f835195c08dbb9d97b5a389fc279fe8f5c0 origin; exit 0. Merged workflow blob 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1;6 LEAF jobs need a status (7-job transitive closure includes check aggregate).
ci_required_accounting:
| Job | Status | Evidence |
|---|---|---|
| runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46815460528; Runner policy job 143235846694 success at 39bd9f835195c08dbb9d97b5a389fc279fe8f5c0 |
| changes | LOCAL-PASS | ci_required_triggers.py closure command, exit 0; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.ci-required/closure.txt |
| credential-provider-windows | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46815460528; Credential provider / Windows process tree job 143236099334 success at 39bd9f835195c08dbb9d97b5a389fc279fe8f5c0 |
| pack-gate | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46815460528; Pack compatibility gate job 143236099363 success at 39bd9f835195c08dbb9d97b5a389fc279fe8f5c0 |
| windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46815460528; Windows lane / cross-compile job 143235984751 success at 39bd9f835195c08dbb9d97b5a389fc279fe8f5c0 |
| windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46815460528; Windows lane / native tests job 143235984758 success at 39bd9f835195c08dbb9d97b5a389fc279fe8f5c0 |
CI-PASS authorization: mayor mail gcg-21653505 and matching MAYOR ORDER on this bead, scoped to reviewed source 39bd9f835195c08dbb9d97b5a389fc279fe8f5c0. Draft stayed draft until full PASS. No CI-config exception or waiver claimed.
Full mayor per-bead draft order retained: 15 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/audit/draft-order-mayor.txt; SHA256 93afb9d40fb924d54412b6df3a9c17a5e3aeb41cbf17aa6ba8b872262b88442a.
windows_reach: {"credential-provider-windows":{"files":[],"workflow_changed":false,"closure_packages":["internal/credentialprovider","internal/loopbackport","internal/pathutil","internal/testenv","internal/testutil"],"result":"CI-PASS native execution observed; reach informational, no deferral"},"windows-lane-test":{"files":[],"workflow_changed":false,"closure_packages":["internal/bazeltest","internal/credentialprovider","internal/genshell","internal/genshell/genshelltest","internal/loopbackport","internal/pathutil","internal/processgroup","internal/shellquote","internal/testenv","internal/testutil"],"result":"CI-PASS native execution observed; reach informational, no deferral"}}
deferred_to_pr_ci: none
not_covered: none
host_gaps: none
Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.ci-required/closure.txt; SHA256 2ee4a3dddc95af60d7717969d894952e7778432a3f7c23372d1baf607448e2a6.
Full CI accounting retained: 72 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.ci-required/accounting.json; SHA256 5f6966d88c24ac3d8f77490adb8faf301fa094011cbee9b480be990745cdc3e8.
Full native Windows runner and executed-step proof retained: 63 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/audit/ci-job-execution-proof.json; SHA256 05c1ae3525be11a2b639b00e89d56772522947bfb744939952b80ca06ece3da8.
Full native real SQLite fixture retained: 64 lines; /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/audit/native-sqlite-fixture.txt; SHA256 681c496b9e697288db6143c45f8abfe0708aba19c805022618dcc47d7235dc1c.

Gate PASS authorizes PR publication only. CI / required must be green on the current PR head before merge. The final record-only commit triggers new CI; source-head CI above is not a claim about that later run. Merge authority is MPR, pinned to the exact cleared head.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-c02y6vbt.c3/evidence
