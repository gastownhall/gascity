# Release gate: native Windows recovery storage-stall guard

**Verdict:** **PASS**

Recorded 2026-12-02T06:58:30.195886+00:00. Deploy ga-4m2hqi6l; original build ga-979ytp0s; round-2 rework ga-chax3o0t; review ga-2ytffaol.
Reviewed source: `eaf5424d3ce7a630c7d9ce616a617cb87fefb889` (resolved). Source builder/ga-979ytp0s is provenance only. Isolated branch: deploy/ga-4m2hqi6l-gate.
DEPLOY_MODE: remote; PUSH_REMOTE: origin (dry-run exit 0); BASE_REF: origin/main. Pinned gate base `8895ed1a20d2cfd56f0f513a698cdca04e38054c`; clean merged test tree `71bd7450ebb0af8014a4e9fe4a2d1d94f3f46d19`.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Reviewer PASS | PASS | Closed review ga-2ytffaol, round 2, explicitly names the resolved source. Style, security and logic verdicts PASS; no carryover or substituted branch tip. |
| 2 | Acceptance criteria | PASS | Five portable decision/oracle tests and the new Windows exemption marker test PASS by name. Existing mirror guard PASS. Windows glue type-checked against a pinned-base control with an injected-error control; public description states the fail-open warning and runtime limits. |
| 3 | Tests and required CI | PASS | Full five-phase fresh remote gate plus complete native floor. All six owned tests PASS. All six ci-required leaf statuses accounted under the exact-source mayor draft order. |
| 4 | No unresolved HIGH | PASS | Round-2 review has no blocker, major or minor findings. Prior missing marker/exemption and newline handling findings are closed. |
| 5 | Clean final branch | PASS | Reviewed-source isolated branch was clean; this record is the only deployer addition. Publication checks require clean committed HEAD. |
| 6 | Merge state, build and vet | PASS | Clean merge onto pinned origin/main; bazel build --config=remote-exec --noremote_local_fallback //... exit 0, 1505 targets including nogo. No rebase or manual conflict resolution. |
| 7 | Single theme | PASS | Five cmd/gc files, +570/-5: one recovery guard/data-root port with oracle tests, strict mirror pins and BUILD registrations. No independent theme, CI configuration, dependency, docs or internal bookkeeping in source. |

merge_state: clean (origin/main@8895ed1a20d2cfd56f0f513a698cdca04e38054c)
gate_base_kind: current-tip
merge_validation: pinned merged result passed; MPR owns merge-time conflict resolution and validation under the merge-time guarantee.
preflight: exact reviewed-source PR lookup returned no target before the authorized draft. No already-shipped target was re-gated.
ancestry_scope: accepted verified deploy/original-build/rework IDs ga-4m2hqi6l, ga-979ytp0s and ga-chax3o0t. Four source commits are Jim Wordelman/quad341 work. No stack and no denylisted .claude paths. The builder branch was never pushed by deployer.

Acceptance evidence:
- Both required native-provider and mirror-guard symbols exist on pinned origin/main. No reopen condition found: the scripts remain the oracle, fsyncProbeFunc and the shared bound remain in place, and the Windows probe still cannot start its result-pipe worker.
- Threshold parsing follows the actual shell command-substitution behavior, including stripping trailing newlines; invalid/zero text uses the default, leading zeroes are removed and arbitrarily long digit strings remain text. Bound validation reuses maxFsyncProbeTimeoutMS and rejects overflow before invoking the probe.
- Failure order is empty directory, invalid bound, probe error, malformed status/negative finished value. Errors warn and fail open. An unfinished probe or finished value at/above the threshold skips retirement. Decision rows compare verdict, stderr and exact probe directory/timeout with real script functions.
- Direct roots select .beads/dolt only when it is a directory, otherwise .beads. Proxied roots use the existing sidecar resolver or .beads fallback. Physical resolution preserves unresolved text. Oracle rows cover absent/regular/symlink roots, relative roots with dot segments and empty transport.
- Both recover arms call the thin native method, retaining error-before-ping behavior. Stop and shutdown continue using retireLocalDolt. The method receives lifecycle’s already-resolved transport and reads the threshold from the operation environment; no global environment mutation.
- Full recover oracles exercise direct-local and proxied-own-root scopes, both thresholds and every probe mode. They compare retirement, stderr and probe arguments; skip returns nil and a retirement error is returned unchanged.
- Seven R3 parts are pinned; lifecycle moved from pending to pinned. Strict fsync_stall_gc_bin and load_fsync_probe_from_gc exemption comments are directly below their markers. The new marker test and existing guard both PASS in retained unit logs.
- Linux-only test filename matches reused Linux fixtures. BUILD includes the new helper and test. Scripts, probe implementation and original contributor tests are untouched. Resource census passes in the canonical unit phase; no new exec, Setenv or Sleep call site or new test target is added.
- Complexity: fresh-view complexity-diff reports no threshold changes; baseline untouched. Source TDD history and review’s RED observations retained; this gate independently ran GREEN, not RED.

Windows evidence and limits:
- On Windows the guard fails open with a warning today. internal/fsyncprobe/detach_windows.go explains the unsupported extra result pipe; failed process Start returns StatusError. This change does not make that probe functional.
- Behavior is proven on Linux through untagged helpers and real shell-script oracles. The new Windows method, two call sites and physicalDirectory glue were only type-checked. No Windows runtime execution of this recovery operation and no clean Windows build are claimed.
- go/packages kit ga-9eyr54za ran in separate disposable fresh base/head views with GOFLAGS=-mod=readonly GOPROXY=off, windows/amd64 and CGO_ENABLED=0. Base: 762 library /2265 test-variant files; merged head: 763/2266; both zero root and dependency type errors. An undefined symbol injected only in the disposable Windows source was reported in both variants; source restored and views removed.
- Type-check load: threshold=15, waited_seconds=601, wait_timed_out=1, run_start_load=15.69, run_max_load=14.81, run_mean_load=14.81, run_readings=1. Ordinary bounded wait proceeded as documented.
- The other packages’ native Windows CI jobs are separate CI-required accounts; their success is not recovery runtime verification.

Fast lane (completed before suite; independent fresh views):
- format: gate-base.sh run -- run-pinned-lint.sh -- make fmt-check; pin/resolved 2.14.0; exit 0.
- policy: gate-base.sh run -- make lint with remote nogo flags; four shell guards check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary; all exit 0.
- complexity: gate-base.sh run -- make complexity-diff; no threshold changes.
- generation: make bazel-sync then git diff --exit-code; exit 0. Fresh view prevents generated outputs contaminating the suite.
- make check-hooks: .githooks active; normal pre-push suite ran for source publication. ICU74 OK and rootless Podman socket present before C3.

Criterion-3 execution:
test_cmd_scope: full-suite
test_exec_mode: remote-exec
Launcher: gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3 --key ga-4m2hqi6l-c3-full -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-4m2hqi6l GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 gate-criterion3.sh --repo /var/tmp/gc-merge-validate.h0KLIm --base 8895ed1a20d2cfd56f0f513a698cdca04e38054c --bead-json /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence; exit 0.
Actual phase commands/flags:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
Scope: make -k check (default unit+nogo+format+policy), both acceptance targets, all integration packages, full integration minus the separately measured latency names, and complete latency leg. Every farm phase forces fresh test results and disables local fallback.

GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence/remote/logs logs=573 logs_with_results=504
test_counts: PASS=161004 FAIL=0 SKIP=618
  (top-level result lines, column 0, summed over the 573 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-13.log floor-14.log floor-15.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestNativeBdFsyncStallBoundFollowsTheScript PASS (integration-packages-568812e4d525bdd1f974.log, unit-4d20b3d28497f844aa39.log)
  TestNativeBdFsyncStallDecisionFollowsTheScript PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-2bde55fab377f50b4739.log)
  TestNativeBdFsyncStallEnvFollowsTheScript PASS (integration-packages-509ef0a6cd81866833cc.log, unit-23e7d9fc763496dd8095.log)
  TestNativeBdRecoverDataRootFollowsTheScript PASS (integration-packages-75f7330b9b673df65e4f.log, unit-2ef13e1b6898c5544764.log)
  TestNativeBdRecoverMarksTheWindowsExemptParts PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-f679cd2551fcc64525aa.log)
  TestNativeBdRecoverRetireFollowsTheScript PASS (integration-packages-cb110414c557c0928e82.log, unit-64014bc0bb3833bc198c.log)
GATE_TEST_EVIDENCE_RESULT ok: 6 diff-owned tests verified by name
Counts above are top-level result events across all retained job logs, including the native floor and repeat jobs; subtests excluded. Native floor step verdicts are also documented below.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence/remote/logs
test_exec_bep: {"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
farm_test_seconds: 14134.356
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none
admission: {"class":"remote","floor_gib":25.0,"free_gib":62.86111831665039,"waited_seconds":0.001,"cap":2}
owned_topup: all six owned tests passed in the full unit phase; none missing. platform_lane_log: n/a (no Windows-tagged owned test).
floor_topup: 16 steps complete, all exit 0: beadstest, Darwin compile, runner self-tests and all environment-absence selections. Remote admission released before native floor.
latency_leg: measured
heavy_mode: none (verified classifier); delta_gate: shadow/full, no narrowing.

Skip evidence:
skip_inventory: 676 farm/floor events (including subtests), 321 distinct source sites all UNCHANGED against the tested merged tree; zero unresolved source sites; no owned SKIP.
shared_hunks: mirror-test package tables/comments (2) and new oracle helper/type declarations (1). These are in cmd/gc. An independently fresh whole-package BASE run at the pinned base, default+ci config, matched all 189 head-unit SKIPs by name and reason across all 24 shards. No new, reason-changed, diff-owned, missing-reason or unjudged skip. The base proof has 24 remote uncached actions, no retries and a successful terminal result.
skip_comparison_normalization: official gate-rbe-evidence.py retained raw logs/digests and normalized text removing only the Bazel 0x16 framing byte. Comparison uses those normalized logs after byte-for-byte verification against each raw artifact. The reader initially rejected raw 0x16-framed input; no tests were re-run to change a verdict.
skip_comparison_setup: first launch lacked explicitly forwarded GC_CITY_ROOT; second was refused before tests because evidence directory was 0755. Both setup-only attempts and errors are retained. Corrected launch uses explicit environment and private 0700 evidence; no result from a failed setup contributes to PASS.
skip_justification: shared test declarations are restricted to cmd/gc and measured by the base comparison; other-package skip sites are unchanged. Native floor covers all environment-absence selections. Production additions are only called by Windows glue; no other Go package can import the cmd/gc main package.
failure_attribution: none; no failed test or policy result. waiver_ref: none; no waived criterion.

ci_lane_run: n/a (no CI-config diff). ci_required_ci_run: 46825652930; exact-source draft #9713 under mayor order gcg-21692417.
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.h0KLIm 8895ed1a20d2cfd56f0f513a698cdca04e38054c eaf5424d3ce7a630c7d9ce616a617cb87fefb889 origin; exit 0. Merged workflow blob 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1; 6 LEAF jobs need a status (7-job transitive closure includes the aggregator).
ci_required_accounting:
| Job | Status | Evidence |
|---|---|---|
| runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46825652930; Runner policy job 143269945276 success at eaf5424d3ce7a630c7d9ce616a617cb87fefb889 |
| changes | LOCAL-PASS | ci_required_triggers.py closure command, exit 0; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'; https://github.com/gastownhall/gascity/actions/runs/46825652930 confirms skipped |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'; https://github.com/gastownhall/gascity/actions/runs/46825652930 confirms skipped |
| windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46825652930; Windows lane / cross-compile job 143270090748 success at eaf5424d3ce7a630c7d9ce616a617cb87fefb889 |
| windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46825652930; Windows lane / native tests job 143270090788 success at eaf5424d3ce7a630c7d9ce616a617cb87fefb889 |
windows_reach: {"credential-provider-windows":{"files":[],"workflow_changed":false,"closure_packages":["internal/credentialprovider","internal/loopbackport","internal/pathutil","internal/testenv","internal/testutil"],"result":"NOT-TRIGGERED; native execution observed only for CI-PASS, no deferral"},"windows-lane-test":{"files":[],"workflow_changed":false,"closure_packages":["internal/bazeltest","internal/credentialprovider","internal/genshell","internal/genshell/genshelltest","internal/loopbackport","internal/pathutil","internal/processgroup","internal/shellquote","internal/testenv","internal/testutil"],"result":"CI-PASS; native execution observed only for CI-PASS, no deferral"}}
deferred_to_pr_ci: none
not_covered: none
host_gaps: none
CI-PASS authority: mayor order gcg-21692417 on this bead, exact source eaf5424d3ce7a630c7d9ce616a617cb87fefb889. Draft remains draft until full PASS; no CI job is rerun to obtain green.

Compact execution record:
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence/remote","gate_base":"8895ed1a20d2cfd56f0f513a698cdca04e38054c","gate_head":"eaf5424d3ce7a630c7d9ce616a617cb87fefb889","admission":{"class":"remote","floor_gib":25.0,"free_gib":62.86111831665039,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"8895ed1a20d2cfd56f0f513a698cdca04e38054c","head":"eaf5424d3ce7a630c7d9ce616a617cb87fefb889","merge":"71bd7450ebb0af8014a4e9fe4a2d1d94f3f46d19","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"b39070516fabb8e4ec5eec435a9916704a0d71ed3dec613a629a7edca8a9ee3d"},"test_exec_bep":{"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":14134.356,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":67.158,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=67.16 load5=91.08 load15=51.44 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=48.10 load5=85.18 load15=50.34 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=48.10 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.48 77.34 48.84 6/912 56138"],"window":{"readings":6,"max_load1":"48.10","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":510,"wait_timed_out":0,"run_start_load":14.71,"run_max_load":17.15,"run_mean_load":14.88,"run_readings":7,"wait_first_load":36.27,"wait_max_load":36.27,"wait_mean_load":23.38,"wait_readings":18,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216208}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":161004,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestNativeBdFsyncStallBoundFollowsTheScript PASS (integration-packages-568812e4d525bdd1f974.log, unit-4d20b3d28497f844aa39.log)\n  TestNativeBdFsyncStallDecisionFollowsTheScript PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-2bde55fab377f50b4739.log)\n  TestNativeBdFsyncStallEnvFollowsTheScript PASS (integration-packages-509ef0a6cd81866833cc.log, unit-23e7d9fc763496dd8095.log)\n  TestNativeBdRecoverDataRootFollowsTheScript PASS (integration-packages-75f7330b9b673df65e4f.log, unit-2ef13e1b6898c5544764.log)\n  TestNativeBdRecoverMarksTheWindowsExemptParts PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-f679cd2551fcc64525aa.log)\n  TestNativeBdRecoverRetireFollowsTheScript PASS (integration-packages-cb110414c557c0928e82.log, unit-64014bc0bb3833bc198c.log)\nGATE_TEST_EVIDENCE_RESULT ok: 6 diff-owned tests verified by name\n"}
```
load_threshold: 15
load_waited_seconds: 510
load_wait_timed_out: 0
run_start_load: 14.71
run_max_load: 17.15
run_mean_load: 14.88
run_readings: 7
Full full execution retained: 6084 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence/execution.json; SHA256 6ac4bcec5ee035850e48bfaa25be56750a7c50b1c8a519a7ac83bdd85738644c.
Full test results retained: 12 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/test-evidence-final.txt; SHA256 053c8dd9d09b77cc6412b7588b6e676c283fa073d58450e4e8a5f498a0d59931.
Full owned-test explanation retained: 29 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/diff-owned-explain.txt; SHA256 ef09316b3dd0b906b6a6eee9ee9278183c128ddd8b65061d8d6ba907ac834b04.
Full skip inventory retained: 5473 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/skip-inventory-audit.json; SHA256 cdb67f8b107baa20661f845424edd2201f1cd6d2855a5e812136e8b33f7752f3.
Full skip sites retained: 321 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/skip-sites.txt; SHA256 b544f379dbd2030a4ebce4b19117d67275da1e52c45573fa45492745d2060c83.
Full base/head skip comparison retained: 190 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/skip-comparison.txt; SHA256 63bf2fd4c831771b944c81db0c4b7c72665bbb17f35fee0aed05230d0c1d277c.
Full base/head comparison manifests retained: 746 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/skip-comparison-proof.json; SHA256 56d24f735db62557183e8e9f6937245229cd7c88d4774e7f6da0b62bee3fef9c.
Full base comparison execution retained: 106489 lines; /var/tmp/gc-deploy-ga-4m2hqi6l.MzOSZ0/base-skip-evidence.txt; SHA256 b388b7803786e29f7e4a9bc749a4ca1389a5fc134d15d8bd111449c7dc2f09d3.
Full Windows type-check retained: 71 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/wincheck-evidence.txt; SHA256 62339ed41d66835054a931d30e775934f88364c33c4d329c83a0063b3696e2e0.
Full Windows base result retained: 23 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/windows-base.json; SHA256 85d55b355a2e36fb772249b0a123abebcb6a9027f55470d3ba8719dfa6e2093c.
Full Windows head and injected-error result retained: 27 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/windows-head.json; SHA256 7cc39a65d6e992bca78e36555b693778af9fff76a99025347872771a4f135443.
Full Windows injected-error raw log retained: 6 lines; /var/tmp/gc-deploy-ga-4m2hqi6l.MzOSZ0/windows-typecheck/head-negative.stdout; SHA256 5b4ea560e568c0affe65d05da085ecd7b7259f2a8dadbc837756afb635c821f3.
Full build evidence retained: 138 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/build-evidence.txt; SHA256 44cf4139a6ad63e9c74190db6a03c95568dbb25f75d831726136e5b18e40218a.
Full fast checks retained: 153 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/fast-evidence.txt; SHA256 74de066896a1058157593327063bc68e576609bab4704e48277e19f7cdaf68d7.
Full draft order retained: 11 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/draft-order-mayor.txt; SHA256 3f99565a3a41b8efda5d7859c4b4f1f27571f1351d381db9107aed9a383bb13e.
Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.ci-required/closure.txt; SHA256 ed57c42224b698ea3a6b0cb2a7791ce6f9f6dddc91b8f39493649f2618ee307e.
Full CI accounting retained: 72 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.ci-required/accounting.json; SHA256 6b03e3688b00761cf149cb2e396926fab44855f5bb8e08e3d0f4e130218fa1a2.
Full CI job execution proof retained: 289 lines; /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/audit/ci-job-execution-proof.json; SHA256 3bc735be2437f6978fb2d363b2955046282c63d2d0bb9a3bf9467213575ff009.

Gate PASS permits publication. Merge only when CI / required is green on the current PR head. Final record-only commit triggers new CI; the exact-source CI account above does not assert that later run has completed. MPR holds merge authority, pinned to the exact cleared head.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-4m2hqi6l.c3/evidence
