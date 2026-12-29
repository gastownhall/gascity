# Release gate: removed-cwd GC_HOME test

**Verdict:** **PASS**

Deploy bead: `ga-da66vq5g`; build: `ga-5jolqfmz`; review: `ga-8vx1hr3g`. Recorded 2026-12-02T03:43:46.705706+00:00.
Reviewed source: `5edff96461fe1b3362c203c63b5d5df6efe94550`; source branch `fix/ga-5jolqfmz` is provenance only. Isolated publication branch: `deploy/ga-da66vq5g-gate`.
Deploy mode: remote; push remote: origin; base ref: origin/main. Gate base: `c5ab6c98db892a52f50f27456e2cc4e788a705bd`; clean merged test tree: `2b760a0afb76d5a4d2981feaffd6d3ce8d856e20`.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Review ga-8vx1hr3g is closed with PASS on the exact resolved source. No carryover, reviewer-added source, or branch-tip substitution. |
| 2 | Acceptance criteria | PASS | The same relative GC_HOME is probed after removing the cwd; Windows guard retained; production unchanged. Linux named test PASS and package 366 PASS / 0 FAIL / 2 unchanged Darwin-only SKIPs. Native Mac observed SKIP; reason inferred from the unique skip path, accepted by mayor gcg-21597185 (evidence below). |
| 3 | Tests and required CI accounting | PASS | Full uncached remote five-phase gate plus all 16 local floor steps completed, criterion3_valid=true, exit 0. Named owned test PASS; six CI-required leaf jobs accounted. Windows native runtime deferred to PR CI. |
| 4 | No unresolved HIGH finding | PASS | Review findings contain no blocking or HIGH finding. The review-stage Mac evidence gap is resolved by the observed native result and recorded evidence decision. |
| 5 | Clean branch | PASS | Reviewed source checkout was clean before adding this record; this record is the sole deployer change. Publication checks require the resulting committed branch to be clean. |
| 6 | Merge state and build/vet | PASS | Clean merge onto pinned origin/main c5ab6c98db892a52f50f27456e2cc4e788a705bd. bazel build --config=remote-exec --noremote_local_fallback //...: exit 0, 1505 targets; nogo is included. No rebase. |
| 7 | Single feature theme | PASS | One test function in internal/convergence/condition_test.go (+8/-1): match the removed-cwd premise to the filesystem. No independent feature, production, CI configuration, dependency or internal-doc change. |

merge_state: clean (origin/main@c5ab6c98db892a52f50f27456e2cc4e788a705bd)
gate_base_kind: current-tip
merge_validation: pinned clean merged tree built and tested; MPR owns merge-time conflict resolution and its final merged-tree checks (deployer docs/merge-time-guarantee.md).
reviewed_sha_resolved: 5edff96461fe1b3362c203c63b5d5df6efe94550
scope: one test-only source commit plus this release record. Ancestry guards use both verified linked IDs ga-da66vq5g and ga-5jolqfmz, authorized by mayor gcg-21578753; no bypass.

Acceptance checks:
- The probe uses the identical gcHome value installed in GC_HOME and runs after os.Remove. The existing assertion still checks GateError and GC_HOME resolution context on Linux.
- Linux target //internal/convergence:convergence_test: 366 PASS, 0 FAIL, 2 SKIP including subtests. Required test has literal --- PASS in unit-0fb1903ec0635aebe9eb.log:128.
- Native Mac make-test job succeeded and logged the required test as SKIP by name. Tracker ga-4r15w4j8 remains open until this fix lands and post-landing Mac evidence confirms the condition is gone.

Fast lane (all before the suite; separate fresh-tree-run.sh views):
- Build/vet: gate-step-run.py -- isolated-test-run.sh --bead ga-da66vq5g -- bazel build --config=remote-exec --noremote_local_fallback //...; exit 0.
- format_lane: gate-base.sh run -- run-pinned-lint.sh -- make fmt-check; golangci-lint pin/resolved 2.14.0; exit 0.
- policy_lane: gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; then make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; all exit 0.
- drift_lane: make bazel-sync, then git diff --exit-code; exit 0. CI source: .github/workflows/bazel.yml generated BUILD drift check.
- policy_attribution: none. make check-hooks: core.hooksPath .githooks active.

Criterion-3 execution:
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_cmd: gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3 --key f0d33ab17070ce50bfa2f358c2471487cf7dde43 -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-da66vq5g GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 gate-criterion3.sh --repo /var/tmp/gc-merge-validate.E3vC3a --base c5ab6c98db892a52f50f27456e2cc4e788a705bd --bead-json /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/evidence; command exit 0.
Phase commands: unit make -k check; acceptance bazel test --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests; integration-packages bazel test --config=integration //test:integration_packages; integration-full bazel test --config=integration --test_arg=-test.v --test_arg=-test.skip=<gate-latency-tests.txt regex> //test/integration:integration_test; integration-latency bazel test --config=integration --test_arg=-test.v --test_filter=<same regex> --test_sharding_strategy=disabled --run_under=<farm probe> //test/integration:integration_test. All phase flags actually used:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
test_counts: PASS=160634 FAIL=0 SKIP=618 (top-level result events across 573 retained job logs; repeated jobs count repeatedly, subtests excluded).
diff_tests_executed:
  TestConditionEnvEnvironReportsRelativeGCHomeResolutionError PASS (unit-0fb1903ec0635aebe9eb.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/evidence/remote/logs
test_exec_bep: {"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none
admission: {"class":"remote","floor_gib":25.0,"free_gib":68.97150039672852,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 12560.628
owned_topup: none (the one owned test passed in the full unit phase).
floor_topup: 16/16 steps exit 0; beadstest, Darwin compile, runner self-tests and all environment-absence selections accounted. Remote admission released before floor.
load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 10.51; run_max_load: 12.7; run_mean_load: 12.0; run_readings: 7. Wait load: first/max/mean 10.51, one reading, no read error.
latency_leg: measured; attempt 1, clear farm probe; TestGcBdLatencyBudget PASS and TestGcSeatHookLatencyBudget PASS. Threshold 50; bounded hold 600 seconds; exact measurements in compact execution.
skip_justification: farm and floor inventory has 676 skip events including subtests; 321 distinct source sites all UNCHANGED, zero unresolved sites. Only the required test body changed; no shared/helper or production hunks can reach the unrelated skips. Platform, capability and environment reasons remain in the retained inventory. All environment-absence selections received the required native floor; remaining skips are non-owned. The owned Linux test did not skip.
failure_attribution: none (zero failing test events). waiver_ref: none; no WAIVED criterion.
uncovered_criteria: none. descoped_criteria: none.
test_bd: GASCITY_TEST_BD v1.3.4, ref_check=match:7ef2fd05e; pinned by isolated-test-run.sh, as retained in build/fast/suite logs.
heavy_mode: none (heavy-composite-gate.sh classify verified no owned/reached heavy package).
delta_gate: shadow, full, reason=not-gate-pr; no narrowing applied.
ci_lane_run: n/a (no CI-config change); additional native acceptance dispatch is recorded separately below.
platform_lane_log: n/a (no windows-tagged owned test).

Compact execution record:
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/evidence/remote","gate_base":"c5ab6c98db892a52f50f27456e2cc4e788a705bd","gate_head":"5edff96461fe1b3362c203c63b5d5df6efe94550","admission":{"class":"remote","floor_gib":25.0,"free_gib":68.97150039672852,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"c5ab6c98db892a52f50f27456e2cc4e788a705bd","head":"5edff96461fe1b3362c203c63b5d5df6efe94550","merge":"2b760a0afb76d5a4d2981feaffd6d3ce8d856e20","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"d9771fb4958999de1e05aee7f877e9d1c9a1ce2a753567d7b62baa53d8446e21"},"test_exec_bep":{"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":12560.628,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":82.196,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=46.96 load5=50.96 load15=30.36 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=10 max_load1=46.96 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.93 46.96 29.89 8/1101 56098"],"window":{"readings":10,"max_load1":"46.96","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":10.51,"run_max_load":12.7,"run_mean_load":12.0,"run_readings":7,"wait_first_load":10.51,"wait_max_load":10.51,"wait_mean_load":10.51,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216104}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":160634,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestConditionEnvEnvironReportsRelativeGCHomeResolutionError PASS (unit-0fb1903ec0635aebe9eb.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```
Full execution.json retained: 6083 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/evidence/execution.json; SHA256 eda540f475c15ebde59214addff51207d671319570e6e26f6fce5f0a6270f1a4.
Full skip inventory and source audit retained: 5475 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/audit/skip-inventory-audit.json; SHA256 6a58ea4adaf3f127deac8e0a284d17e085478a68e6fec7105cc9d77224aee942.
Full skip source-site proofs retained: 321 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/audit/skip-sites.txt; SHA256 b544f379dbd2030a4ebce4b19117d67275da1e52c45573fa45492745d2060c83.
Full owned-test ownership proof retained: 30 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/audit/diff-owned-explain.txt; SHA256 5cc0b5d7f8de9d8619a379a22187d8c964df3650d5f7ec5fb88a06691ae13587.
Full test evidence retained: 7 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/audit/test-evidence-final.txt; SHA256 1e17289b0e4f98a5420360750622d14138c4d523568d0675e2b1a0f220c97978.
Full build evidence retained: 111 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/audit/build-evidence.txt; SHA256 9a686b1dec16c6c2ee3375dec336e830cf65b47ba892d1e3aa0ba6572efeb6c8.
Full fast-lane evidence retained: 151 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/audit/fast-evidence.txt; SHA256 4e54d3b9f5ebe4757c4ca00945ea1d18e0ba3ce6c028764e71b259136df3956e.

Additional native Mac acceptance:
- Run https://github.com/gastownhall/gascity/actions/runs/46801520554; job Mac / make test, id 143189148253, SUCCESS. Exact reviewed head 5edff96461fe1b3362c203c63b5d5df6efe94550; dispatch event and branch verified. No second dispatch.
- Observed SKIP; reason inferred from the unique skip path. Log line18230 records skip TestConditionEnvEnvironReportsRelativeGCHomeResolutionError, event time 03:24:19.378124Z; line226 records go1.27.4 darwin/arm64, line19745 package pass. No failed test lines.
- Inference: the unique top-level test has only the Windows guard and the filepath.Abs probe as skip calls, and no helper receiving t. Darwin excludes the Windows path. The console renderer omits JSON Output on success; the literal reason is not observed. Mayor evidence decision gcg-21597185 accepts this exact proof; it is not a waiver.
- Native log SHA256 34084d4fab31b67de1e84e6ffffebf5f4e8447ef568efdadab8fa4608104b00c.
Full native Mac accepted proof retained: 19 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/mac-evidence/accepted-proof.json; SHA256 35d995282b38871d11189dee0cb6157e74bceb98f31f55ca49c4337cd57691fe.
Full native Mac log retained: 52178 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/mac-evidence/make-test.log; SHA256 34084d4fab31b67de1e84e6ffffebf5f4e8447ef568efdadab8fa4608104b00c.
Full native Mac evidence decision retained: 6 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.c3/mac-evidence/mayor-evidence-decision.txt; SHA256 155781e4b736ed272004c72ed19903b9b670060e4a5a8f7e66c5a378ce16d3a4.

CI-required closure:
ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.E3vC3a c5ab6c98db892a52f50f27456e2cc4e788a705bd 5edff96461fe1b3362c203c63b5d5df6efe94550 origin; exit 0. Workflow blob 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1; 6 LEAF jobs need a status (7-job transitive closure includes the check aggregate).
ci_required_accounting:
| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-da66vq5g.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; rc=0; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.ci-required/runner-policy.log |
| changes | LOCAL-PASS | ci_required_triggers.py rc=0; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | Exact four run steps in /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.ci-required/windows-lane.sh; fresh-tree/load-gate/isolation; GATE_RUN_EXIT rc=0; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.ci-required/windows-lane-evidence.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows runner; own test package closure reaches none of this diff; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.ci-required/windows-lane-test-reach.json |
windows_reach: windows-lane-test: none; credential-provider-windows: NOT-TRIGGERED
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none.
Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.ci-required/closure.txt; SHA256 4bc8531d7215ca053e67beb830760b4136d94440a97c4ef5888cb0596e57586c.
Full CI-required accounting retained: 41 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.ci-required/accounting.json; SHA256 08730b38cb05e1a3c96adb424721fc52e221cef074492bf42eec3f9a8f6b3ca6.
Full CI exact cross-compile job evidence retained: 355 lines; /var/tmp/gc-heavy-gate/runs/ga-da66vq5g.ci-required/windows-lane-evidence.txt; SHA256 12c7805b816b9e61d2bfec0d0d618260613265d5e6ed472fce0353159c3afc42.

PR-open PASS only. Merge readiness also requires CI / required green on the current PR head and each deferred job success (or its own false path filter). The PR Mac run is a second look: any observed red is reported to mayor, with no self-regate. Merge authority is MPR.
