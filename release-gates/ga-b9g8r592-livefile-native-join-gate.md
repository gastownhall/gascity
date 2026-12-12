# Release gate: Run livefile in the native Windows lane

**Verdict:** **PASS**

Deploy: ga-b9g8r592; build: ga-a8lm75a2; review: ga-cus3p6wo.
Reviewed source: 56d332355a8d27e994e0b17ca88beaa1beaafa50.
Pinned base: origin/main@141b2f8bf5b201298a3bfd6bd04029880a8bbb8f; validated merge: be277d954ee9e35117cff4886bbeb77b21372287.
DEPLOY_MODE: remote; PUSH_REMOTE: origin.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS. Closed review ga-cus3p6wo records PASS at the resolved reviewed source; no unreviewed source change. |
| 2 | Acceptance met | PASS. Exactly one livefile package line is added to each of the sorted, unique, nested build/test-build/test lists. Its real PR first native artifact reports all 11 selected names PASS, no selected SKIP/FAIL, package ok 0.035s, job duration 130s. Raw hash was independently recomputed. PM receipt gcg-20352001 accepted the real-head account. No source, test-body, workflow-command, BUILD, policy-hash or baseline change. |
| 3 | Tests pass | PASS. Complete fresh five-phase remote suite and native floor; 160138 PASS, 0 FAIL, 618 SKIP top-level per-job result lines. Owned tests verified by name; non-owned skips audited below. |
| 4 | No unresolved HIGH findings | PASS. Review records no blocking or high severity finding. |
| 5 | Clean final branch | PASS. Source and validated scratch clean before adding only this gate record; publication verifies clean committed state. |
| 6 | Merge state; build/vet | PASS. Clean materialized merge built/vetted all 1505 targets through strict remote Bazel with nogo active. |
| 7 | Single theme | PASS. Three package-list additions implement one native Windows lane join. |

merge_state: clean (origin/main@141b2f8bf5b201298a3bfd6bd04029880a8bbb8f)
gate_base_kind: current-tip
merge_validation: clean merged tree validated; merge authority must check current-head CI and merge state.

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-b9g8r592 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-gate-ga-b9g8r592.t0ElvX/merge --base 141b2f8bf5b201298a3bfd6bd04029880a8bbb8f --bead-json /var/tmp/gc-heavy-gate/runs/ga-b9g8r592.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-b9g8r592.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-b9g8r592.c3/evidence --pr-json /var/tmp/gc-heavy-gate/runs/ga-b9g8r592.c3/pr.json; detached through gate-detached-run.sh, then the isolation wrapper. Registered phases: make -k check, acceptance, integration-packages, integration-full, integration-latency; each forced --nocache_test_results --noremote_local_fallback. Native floor uses the runner's registered commands.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=160138 FAIL=0 SKIP=618 (column-zero per-job results, repeats count separately).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-b9g8r592.c3/evidence/remote/logs
diff_tests_executed: none (no diff-owned tests)
GATE_TEST_EVIDENCE_RESULT ok: the diff owns no test
platform_lane_log: n/a (no Windows-tagged diff-owned test); the real native lane receipt is criterion 2/3c evidence.
ci_lane_run: draft-PR first run https://github.com/gastownhall/gascity/actions/runs/46490937831; Windows native and cross-compile jobs SUCCESS.
waiver_ref: none
failure_attribution: none (no failed tests).
heavy_mode: none
policy_lane: PASS; format target and make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; gate-base.sh pins the base; separate fresh view.
drift_lane: PASS; make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec then git diff --exit-code in its own fresh view.
skip_justification: No test or shared helper hunk exists in this list-only diff. All inspected skip sites are unchanged. The native floor revisits environment-absence cases; residual non-owned skips retain their literal reasons in the inventory. Native livefile selection has no skipped or failed test. Other skips are pre-existing platform restrictions, optional tool/credential cases, subprocess helpers, disabled live journeys, explicit provider capability cases and placeholders. Detailed literal reasons and source-site proofs are retained below. No skipped owned test is accepted.

ci_required_closure: ci_required_triggers.py /var/tmp/gc-gate-ga-b9g8r592.t0ElvX/merge 141b2f8bf5b201298a3bfd6bd04029880a8bbb8f 56d332355a8d27e994e0b17ca88beaa1beaafa50 origin; workflow blob 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1; 6 LEAF jobs need a status. check is an aggregator and takes no independent status.

| Leaf job | Account |
|---|---|
| runner-policy | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46490937831; own reviewed-head run, SUCCESS. |
| changes | LOCAL-PASS; closure tool exit 0; packs, credential_provider and shared filters do not match. |
| credential-provider-windows | NOT-TRIGGERED; if: needs.changes.outputs.credential_provider == 'true'; filter did not match. |
| pack-gate | NOT-TRIGGERED; if: needs.changes.outputs.packs == 'true'; filter did not match. |
| windows-lane | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46490937831; cross-compile SUCCESS. |
| windows-lane-test | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46490937831; native tests SUCCESS. |

windows_reach: none; computed from the native job's own package list with GOOS=windows GOARCH=amd64 go list -mod=readonly -test -deps; 11 module directories. Native lane executed successfully on Windows; credential-provider job NOT-TRIGGERED.
deferred_to_pr_ci: none
not_covered: none
host_gaps: none

The gate authorizes publication and handoff only. Merge requires current-head CI / required SUCCESS; nothing is shipped until merged.

load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 54.32
run_max_load: 50.94
run_mean_load: 43.1
run_readings: 9

Load values describe the native floor. Farm phases have no host-load admission; their BEP and clear latency probe are recorded separately.

native_receipt: PR 9646; run 46490937831; job 142103270759; source 56d332355a8d27e994e0b17ca88beaa1beaafa50; raw SHA256 6eb904068d6c9907b2bbf3c217ee6c7149b4077550f6b56ad35dc40c2d2b1593; native duration 130.0s; selected 11 PASS, 0 SKIP, 0 FAIL.

post_merge_observation: ga-1o2d2cq7 remains deferred/awaiting-merge; W4 actual-main membership is measured one hour after merge, not met or waived at this gate. This native result is not the account for ga-6xradhwf's later test edit.

Retained execution-compact.json: 123 lines; /var/tmp/gc-gate-ga-b9g8r592.t0ElvX/execution-compact.json; SHA256 3796a44c28ab0be2f4542a26aa2b84e79a24b3f89eac88852236fc47f11c35a3.

Retained execution.json: 6083 lines; /var/tmp/gc-heavy-gate/runs/ga-b9g8r592.c3/evidence/execution.json; SHA256 283e93b9ed30ae48e395ff6a2d249474820a3caa1e5ee871465cdac655a43bef.

Retained skip-inventory.json: 4834 lines; /var/tmp/gc-heavy-gate/runs/ga-b9g8r592.c3/evidence/remote/skip-inventory.json; SHA256 446d826fe7cae59719fb509655f9b8fb2e0df452b7fb8c7c053f4fbf7f4cf2e3.

Retained floor-topup.json: 1074 lines; /var/tmp/gc-heavy-gate/runs/ga-b9g8r592.c3/evidence/remote/floor-topup.json; SHA256 e0ab554d72bf5a4ef1c95c6d3ff06fe42f50702d871b915033db93ccf03017a0.

Retained skip-site-proofs.txt: 319 lines; /var/tmp/gc-gate-ga-b9g8r592.t0ElvX/skip-site-proofs.txt; SHA256 08655ff3f18d673ec966a86066e013d765ebd6e7ba2239482098efb3d0148a8f.

Retained skip-site-inventory.json: 5411 lines; /var/tmp/gc-gate-ga-b9g8r592.t0ElvX/skip-site-inventory.json; SHA256 97581f6b534f5cf18e8e7e96d830e486a089a90159016e1e29142cad6e65fcff.

Retained ci-required-closure-resumed.txt: 17 lines; /var/tmp/gc-gate-ga-b9g8r592.t0ElvX/ci-required-closure-resumed.txt; SHA256 45d76a4d3e43be74af60b9269bb42d59da34247fb8fa382dacb45ecb19243cdb.

Retained ci-required-jobs-resumed.json: 619 lines; /var/tmp/gc-gate-ga-b9g8r592.t0ElvX/ci-required-jobs-resumed.json; SHA256 16d573fb3afea528b5a9acbc75ce8a492aa5c0d9f68d4a6b3117e54d1de08e8b.

Retained native-windows-reach.json: 32 lines; /var/tmp/gc-gate-ga-b9g8r592.t0ElvX/native-windows-reach.json; SHA256 83ae66f824cb0870f1179faa85118929f2f3978eed1a3fdf5f90c6f55523ec48.

Retained native-acceptance-summary.json: 14 lines; /var/tmp/gc-gate-ga-b9g8r592.t0ElvX/native-acceptance-summary.json; SHA256 4eb059745582ec2f6ff0badeec50409ed81c99fa07d400a84faf6284115b3aae.

Retained native-acceptance-by-name.txt: 11 lines; /var/tmp/gc-gate-ga-b9g8r592.t0ElvX/native-acceptance-by-name.txt; SHA256 b3f3c42852d6765bef8261f2dac2fdf6947ee723062fe074f19aca10845fada0.

Retained platform-lane-log.txt: 1 lines; /var/tmp/gc-gate-ga-b9g8r592.t0ElvX/platform-lane-log.txt; SHA256 39062fa31eb6084f617c57a13c304dc8a5de7f42dd3825efca7ec2ca5749fe96.

test_exec_bep: {"unit":{"results":427,"remote_executed":427,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":15,"remote_executed":15,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}

rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}

fallback_reason: null

admission: {"class":"remote","floor_gib":25.0,"free_gib":84.2574462890625,"waited_seconds":0.001,"cap":2}

farm_test_seconds: 15261.449

skip_inventory: {"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43}}

owned_topup: []

floor_topup: {"complete":true,"steps":16,"load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":54.32,"run_max_load":50.94,"run_mean_load":43.1,"run_readings":9,"wait_first_load":72.52,"wait_max_load":78.91,"wait_mean_load":72.89,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}}

latency_leg: {"complete":true,"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}}}

delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","applied":false}

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-b9g8r592.c3/evidence
