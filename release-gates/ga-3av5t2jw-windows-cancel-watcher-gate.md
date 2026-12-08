# Release gate: Windows processgroup cancellation watcher test

**Verdict:** **PASS**

Deploy: ga-3av5t2jw; build: ga-9otpcscm; review: ga-cfez40hm.
Reviewed source: 011e5ffb78aa05274333a086f1b976bfa3d636ac.
Pinned base: origin/main@141b2f8bf5b201298a3bfd6bd04029880a8bbb8f; validated merge: 8aecfb28b24e060a9d00f25f917b6cb290e60fbb.
DEPLOY_MODE: remote; PUSH_REMOTE: origin.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS. Closed review ga-cfez40hm records PASS at the resolved reviewed source; no unreviewed source change. |
| 2 | Acceptance met | PASS. The hook waits for Cancel entry before returning its injected post-Start error; existing process reap and watcher completion assertions remain. The sole owned Windows regression test passed by name in this PR native run. The source review retains the stress and mutation measurements as supporting context. |
| 3 | Tests pass | PASS. Complete fresh five-phase remote suite and native floor; 160137 PASS, 0 FAIL, 618 SKIP top-level per-job result lines. Owned tests verified by name; non-owned skips audited below. |
| 4 | No unresolved HIGH findings | PASS. Review records no blocking or high severity finding. |
| 5 | Clean final branch | PASS. Source and validated scratch clean before adding only this gate record; publication verifies clean committed state. |
| 6 | Merge state; build/vet | PASS. Clean materialized merge built/vetted all 1505 targets through strict remote Bazel with nogo active. |
| 7 | Single theme | PASS. One Windows-only test file, 22 added lines; no production code or unrelated theme. |

merge_state: clean (origin/main@141b2f8bf5b201298a3bfd6bd04029880a8bbb8f)
gate_base_kind: current-tip
merge_validation: clean merged tree validated; merge authority must check current-head CI and merge state.

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-gate-ga-3av5t2jw-freshref.IJCFlS/merge --base 141b2f8bf5b201298a3bfd6bd04029880a8bbb8f --bead-json /var/tmp/gc-heavy-gate/runs/ga-3av5t2jw.freshref.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-3av5t2jw.freshref.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-3av5t2jw.freshref.c3/evidence; detached through isolated-test-run.sh. Registered phases: make -k check, acceptance, integration-packages, integration-full, integration-latency; each forced --nocache_test_results --noremote_local_fallback. Native floor uses the runner's registered commands.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=160137 FAIL=0 SKIP=618 (column-zero per-job results, repeats count separately).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-3av5t2jw.freshref.c3/evidence/remote/logs
diff_tests_executed:
  TestStartCommandFailureAfterStartWaitsForCommand VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/processgroup)
  platform_logs: windows dir=/var/tmp/gc-heavy-gate/runs/ga-3av5t2jw.freshref.c3/platform-windows logs=1 logs_with_results=1
  platform_log: windows Windows_lane___native_tests__windows-native.log sha256=b56a760e0e0ab9121fd9348c306a6e138c2534b474a5b9d445c0be9a812875cc
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
platform_lane_log: run=46490063372 attempt=1 job=Windows_lane___native_tests#142100202891 conclusion=success head_sha=011e5ffb78aa05274333a086f1b976bfa3d636ac base_sha=141b2f8bf5b201298a3bfd6bd04029880a8bbb8f artifact=windows-lane-test-011e5ffb78aa05274333a086f1b976bfa3d636ac-1#15412275757 file=Windows_lane___native_tests__windows-native.log sha256=b56a760e0e0ab9121fd9348c306a6e138c2534b474a5b9d445c0be9a812875cc
ci_lane_run: n/a (test-only source change); mayor-authorized exact-source draft native run is the platform account.
waiver_ref: none
failure_attribution: none (no failed tests).
heavy_mode: none
policy_lane: PASS; format target and make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; gate-base.sh pins the base; separate fresh view.
drift_lane: PASS; make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec then git diff --exit-code in its own fresh view.
skip_justification: The only shared hunk is the explanatory comment above the owned Windows test. This file is excluded from Linux builds; other packages cannot import its test body or comment. Two Linux processgroup unit skips were independently reproduced on the pinned base with identical reasons (2/2 pre-existing); both tests execute in the integration phase. The owned Windows test has no SKIP or FAIL. Other skips are pre-existing platform restrictions, optional tool/credential cases, subprocess helpers, disabled live journeys, explicit provider capability cases and placeholders. Detailed literal reasons and source-site proofs are retained below. No skipped owned test is accepted.

ci_required_closure: ci_required_triggers.py /var/tmp/gc-gate-ga-3av5t2jw-freshref.IJCFlS/merge 141b2f8bf5b201298a3bfd6bd04029880a8bbb8f 011e5ffb78aa05274333a086f1b976bfa3d636ac origin; workflow blob 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1; 6 LEAF jobs need a status. check is an aggregator and takes no independent status.

| Leaf job | Account |
|---|---|
| runner-policy | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46490063372; own reviewed-head run, SUCCESS. |
| changes | LOCAL-PASS; closure tool exit 0; packs, credential_provider and shared filters do not match. |
| credential-provider-windows | NOT-TRIGGERED; if: needs.changes.outputs.credential_provider == 'true'; filter did not match. |
| pack-gate | NOT-TRIGGERED; if: needs.changes.outputs.packs == 'true'; filter did not match. |
| windows-lane | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46490063372; cross-compile SUCCESS. |
| windows-lane-test | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46490063372; native tests SUCCESS. |

windows_reach: internal/processgroup/processgroup_windows_test.go; computed from the native job's own package list with GOOS=windows GOARCH=amd64 go list -mod=readonly -test -deps; 10 module directories. Native lane executed successfully on Windows; credential-provider job NOT-TRIGGERED.
deferred_to_pr_ci: none
not_covered: none
host_gaps: none

The gate authorizes publication and handoff only. Merge requires current-head CI / required SUCCESS; nothing is shipped until merged.

load_threshold: 15
load_waited_seconds: 601
load_wait_timed_out: 1
run_start_load: 53.52
run_max_load: 50.19
run_mean_load: 42.72
run_readings: 9

Load values describe the native floor. Farm phases have no host-load admission; their BEP and clear latency probe are recorded separately.

Retained execution-compact.json: 123 lines; /var/tmp/gc-gate-ga-3av5t2jw-freshref.IJCFlS/execution-compact.json; SHA256 8cadb2ca5e3b035ec418eea72ae6b15b754d06dc729ef36bcc6643644bf8020f.

Retained execution.json: 6090 lines; /var/tmp/gc-heavy-gate/runs/ga-3av5t2jw.freshref.c3/evidence/execution.json; SHA256 4d10f24b74563de0aa830ee6254a86765c1fd22025d4328208975d84119ad1f0.

Retained skip-inventory.json: 4834 lines; /var/tmp/gc-heavy-gate/runs/ga-3av5t2jw.freshref.c3/evidence/remote/skip-inventory.json; SHA256 92bb6c943d9c1ec200cd0105359cee6d5c6f99f683d894ce342cc38f8111b0f5.

Retained floor-topup.json: 1074 lines; /var/tmp/gc-heavy-gate/runs/ga-3av5t2jw.freshref.c3/evidence/remote/floor-topup.json; SHA256 5040a43bba07abc8f3530223ddc6b066a2b679c099ee368544f0737c52cf0b59.

Retained skip-site-proofs.txt: 319 lines; /var/tmp/gc-gate-ga-3av5t2jw-freshref.IJCFlS/skip-site-proofs.txt; SHA256 08655ff3f18d673ec966a86066e013d765ebd6e7ba2239482098efb3d0148a8f.

Retained skip-site-inventory.json: 5411 lines; /var/tmp/gc-gate-ga-3av5t2jw-freshref.IJCFlS/skip-site-inventory.json; SHA256 971f5deb55a032761f6968bd1acf15dad4dce08b9bb69157fd8a8f9d05b216b9.

Retained ci-required-closure-resumed.txt: 17 lines; /var/tmp/gc-gate-ga-3av5t2jw-freshref.IJCFlS/ci-required-closure-resumed.txt; SHA256 3066aaf06e1a80e0c943dc8918219a96f10ef1d93b0ccca8259fab089ab318be.

Retained ci-required-jobs-resumed.json: 619 lines; /var/tmp/gc-gate-ga-3av5t2jw-freshref.IJCFlS/ci-required-jobs-resumed.json; SHA256 a32a52f27f15676f04c3fb31f0c4a1b6d148a010a1f23658f7ea55f50cd67c6d.

Retained native-windows-reach.json: 32 lines; /var/tmp/gc-gate-ga-3av5t2jw-freshref.IJCFlS/native-windows-reach.json; SHA256 15c73bbfae2a70aefe65948680f7bbc0ebe56f8d3b1d370c975ac137448b0a4b.

Retained base-processgroup.log: 118 lines; /var/tmp/gc-gate-ga-3av5t2jw-freshref.IJCFlS/base-processgroup.log; SHA256 fbbdaa402ab8f00f931ee5709451d5ae0ace68bececef37df4f2c70316526f6d.

Retained base-processgroup-skip-comparison.txt: 3 lines; /var/tmp/gc-gate-ga-3av5t2jw-freshref.IJCFlS/base-processgroup-skip-comparison.txt; SHA256 ad660deb9220f919af1a9776a8cf03c8334192ccde4efeac72f12ae0fa0d10e8.

Retained platform-lane-log.txt: 1 lines; /var/tmp/gc-gate-ga-3av5t2jw-freshref.IJCFlS/platform-lane-log.txt; SHA256 a17794ee9afe2abc5f31d33039d96f39b32665774e94045a81c0ee34202cce6a.

test_exec_bep: {"unit":{"results":427,"remote_executed":427,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":15,"remote_executed":15,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}

rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}

fallback_reason: null

admission: {"class":"remote","floor_gib":25.0,"free_gib":89.98590469360352,"waited_seconds":0.001,"cap":2}

farm_test_seconds: 14892.2

skip_inventory: {"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43}}

owned_topup: []

floor_topup: {"complete":true,"steps":16,"load":{"threshold":15,"waited_seconds":601,"wait_timed_out":1,"run_start_load":53.52,"run_max_load":50.19,"run_mean_load":42.72,"run_readings":9,"wait_first_load":72.79,"wait_max_load":79.2,"wait_mean_load":72.66,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}}

latency_leg: {"complete":true,"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}}}

delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","applied":false}

