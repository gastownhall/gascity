# Windows containment file-stat release gate

**Verdict:** **PASS**

Deploy bead: ga-3ail4o4w. Build: ga-6xle9o59. Review: ga-3toia6jt.
Recorded: 2026-12-01T16:42:03.053163+00:00
Reviewed source: ea2e8a14bb52029e0b01a183c2171fb4b4b4d5c7
gate_base: c157b0e61e49062f8b6eceebae5720d9af2aed1b
merge_head: 2ef8eb266eb7a5cf2b7d40b78516767a26b1daa2
merge_state: clean (origin/main@c157b0e61e49062f8b6eceebae5720d9af2aed1b)
gate_base_kind: current-tip
merge_validation: merged result built and vetted here; no rebase performed
DEPLOY_MODE: remote; BASE_BRANCH: main; PUSH_REMOTE: fork

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — closed review ga-3toia6jt binds style, security and specification PASS to the exact resolved reviewed source above. No repin applies. |
| 2 | Acceptance criteria met | PASS — source contract checked independently; four new tests and four retained regression tests PASS by name. Windows SOURCE type-check has no new diagnostic (both amd64 and 386); Unix bytes and error behavior preserved. Complexity shows zero growth. Required PR proof limits are in the prepared body. |
| 3 | Tests and required-job accounting | PASS — complete canonical suite plus required native floor and measured latency leg; all required leaf jobs accounted. Native Windows execution is deferred to PR CI. |
| 4 | No unresolved HIGH finding | PASS — reviewer records none. Long-path and mtime/ctime characterization follow-ups remain separate, nonblocking work. |
| 5 | Final branch clean | PASS — worktree clean before this sole gate-record addition; publication verifies the committed branch is clean before pushing. |
| 6 | Merge state and build/vet | PASS — clean merge on the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... completed including nogo (1505 targets, 209.199s). |
| 7 | Single feature theme | PASS — two source commits, six cmd/gc files, one per-platform containment-stat change. |

```text
acceptance_map: shared metadata representation and exact legacy formatter; unchanged containmentBasisStamp signature/callers; ErrNotExist -> absent/nil and other errors -> empty/error; !windows unix.Stat fields unchanged; Windows same-handle identity/size/times with attribute-only shared open, 40-byte FILE_BASIC_INFO, LastWriteTime/ChangeTime and no CreationTime; doc comment and generated BUILD entries match contract.
windows_source_proof: fresh go/packages source checks with tests on amd64 and 386: base library/test errors 2/2 -> head 0/0, test main 0 -> 0, dependency packages with errors 0 -> 0. Only unix.Stat_t and unix.Stat disappear. The original review still had supervisor/Getpgrp/Flock and four dependency blockers; main fixed those separately before this gate. Source diagnostics are not a whole-program Windows build or runtime result.
proof_limits: Linux tests plus Windows SOURCE type-check only; storage_containment_stamp_windows.go is type-checked only; nothing executed on Windows or Darwin; no clean whole-program Windows build or Windows gc release claimed. ReFS/network-share file identity, FAT-family ChangeTime and NTFS timestamps from unflushed/still-open writers remain undecided. Prepared PR body states these limits.
complexity_zero_growth: branch (ii); make complexity-check base/head exit 2 with identical 278 finding rows; pinned make complexity-diff prints no threshold changes. No baseline edit, attribution, or waiver.
build_vet: bazel build --config=remote-exec --noremote_local_fallback //...; exit 0; /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/c6/units/gate.w1.stderr.log
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; PASS
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" and check-release-dist-ignore/check-routed-test-rows/check-split-topology-rows/check-residency-boundary; PASS
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback", then git diff --exit-code; PASS
fast_lane: PASS 2026-12-01T16:04:40Z merge_head=2ef8eb266eb7a5cf2b7d40b78516767a26b1daa2; completed before suite launch.
known_red_precheck: proceed reason=p0 (P0 is never parked behind a tracker); no waiver and no gate criterion relaxed.
heavy_mode: none (heavy-composite-gate.sh classify)
prior_hold: cleared by landed productmetrics fix before this run; old evidence never reused. This entire fresh run is judged alone.
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_runner: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.SpxMfs --base c157b0e61e49062f8b6eceebae5720d9af2aed1b --bead-json /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/bead-fresh.json --owned /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/diff-owned-fresh.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2; exit 0
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote/logs
test_counts: PASS=160605 FAIL=0 SKIP=618 (top-level result lines summed per job, not unique tests)
diff_tests_executed:
  TestContainmentBasisStampMatchesLegacyUnixStat PASS (integration-packages-821a75e4a503601af052.log, unit-d9e667428f972d067bd3.log)
  TestContainmentBasisStampMissingPath PASS (integration-packages-e4245ddf6a37030111bc.log, unit-1ab526405ace21879f85.log)
  TestContainmentBasisStampPreservesStatError PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-fd986cf5bab8709b8d45.log)
  TestFormatContainmentStamp PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-423c6a0da1986b90e9a7.log)
GATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name
acceptance_tests_executed (four new tests plus four retained owners):
  TestContainmentBasisStampMatchesLegacyUnixStat PASS (integration-packages-821a75e4a503601af052.log, unit-d9e667428f972d067bd3.log)
  TestContainmentBasisStampMissingPath PASS (integration-packages-e4245ddf6a37030111bc.log, unit-1ab526405ace21879f85.log)
  TestContainmentBasisStampPreservesStatError PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-fd986cf5bab8709b8d45.log)
  TestFormatContainmentStamp PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-423c6a0da1986b90e9a7.log)
  TestConfirmInfraContainmentCapturesTheBasisBeforeTheRead PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-4d20b3d28497f844aa39.log)
  TestContainmentBasisStampDatabaseIgnoresOrdinaryWrites PASS (integration-packages-830685c60d0c2dd88567.log, unit-2ef13e1b6898c5544764.log)
  TestContainmentBasisStampClearedNoteCatchesASameInodeRewrite PASS (integration-packages-b72a67a2f9444af705e3.log, unit-64014bc0bb3833bc198c.log)
  TestStrandRecheckWithdrawsStaleLeaseWhenTheBasisCaptureFails PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-4d20b3d28497f844aa39.log)
skip_justification: no diff-owned SKIP. 676 recorded skip events across remote and native floor; 331 unique source sites, all line_in_hunk=no, func_touched=no, UNCHANGED. No SHARED-HUNKS or HELPER-HUNKS in this diff; no base rerun is required by clause (3). Ambiguous basenames were checked conservatively at every repository candidate, never guessed. Full reasons and source mappings retained in complete-skip-inventory.json, skip-site-resolution.json and skip-sites.txt.
native_floor: all 16 steps exited 0; every environment-absence selection retried. Remaining 72 native skip events retain the unchanged opt-in, fixture, platform or optional-tool predicates recorded with each reason; no changed skip predicate or helper. The containment metadata split does not change those precondition checks.
native_floor_top_level_skips: 14 = 4 attached-tmux binding checks, 7 opt-in live-herdr checks, 2 replay/simulation-data checks, 1 optional-br conformance check. The larger event count includes subtests; suite test_counts count column-0 lines only.
failure_attribution: none
waiver_ref: none (gascity has no waiver path)
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.SpxMfs c157b0e61e49062f8b6eceebae5720d9af2aed1b ea2e8a14bb52029e0b01a183c2171fb4b4b4d5c7 fork; exit0; 6 LEAF jobs.
ci_required_workflow_blob: 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1
ci_required_accounting:
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained output> python3 .github/workflows/scripts/runner_policy.py; exit0; /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.ci-required/runner-policy.out
changes | LOCAL-PASS | ci_required_triggers.py; exit0; /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.ci-required/closure.txt
credential-provider-windows | NOT-TRIGGERED | credential_provider filter no match; closure tool row retained.
pack-gate | NOT-TRIGGERED | packs filter no match; closure tool row retained.
windows-lane | LOCAL-PASS | Exact merged workflow run commands (Windows allowlist build/test compile, nogo Windows compile, all-package Darwin build/test compile); fresh-tree/load-gate/isolation wrappers, detached; exit0; /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.ci-required/windows-lane.output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Resolved runner blacksmith-4vcpu-windows-2025. Own native allowlist import-closure reach computation finds no changed input; /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.ci-required/windows-native-reach.txt
windows_native_reach: none; native allowlist test-binary import closure has no changed file. /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.ci-required/windows-native-reach.txt
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
docs/PROJECT_MANIFEST.md is absent from checkout/history; supplied release criteria plus TESTING.md and the actual merged workflow govern this gate.
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.SpxMfs head=2ef8eb266eb7 tree=60a1cf1316c6 dir=/var/tmp/gc-fresh-tree.aWOdSD modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.SpxMfs,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=c157b0e61e49062f8b6eceebae5720d9af2aed1b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.aWOdSD
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.SpxMfs head=2ef8eb266eb7 tree=60a1cf1316c6 dir=/var/tmp/gc-fresh-tree.X3Scuo modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.SpxMfs,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=c157b0e61e49062f8b6eceebae5720d9af2aed1b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.X3Scuo
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.SpxMfs head=2ef8eb266eb7 tree=60a1cf1316c6 dir=/var/tmp/gc-fresh-tree.B5lsZz modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.SpxMfs,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=c157b0e61e49062f8b6eceebae5720d9af2aed1b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.B5lsZz
FRESH_TREE_RECORD from=/var/tmp/gc-source-base.MPBJ4u head=c157b0e61e49 tree=2c1ba5210c02 dir=/var/tmp/gc-fresh-tree.o8hxmk modified=0 untracked=0 ignored=0 ignored_names=-
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.SpxMfs head=2ef8eb266eb7 tree=60a1cf1316c6 dir=/var/tmp/gc-fresh-tree.ZjJkHE modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.SpxMfs,bazel-out,bazel-testlogs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=480 wait_timed_out=0 run_start_load=14.32 run_max_load=14.46 run_mean_load=14.46 run_readings=1 wait_first_load=25.11 wait_max_load=25.11 wait_mean_load=18.96 wait_readings=17 read_errors=0
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.SpxMfs head=2ef8eb266eb7 tree=60a1cf1316c6 dir=/var/tmp/gc-fresh-tree.YDQ2XF modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.SpxMfs,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=180 wait_timed_out=0 run_start_load=14.98 run_max_load=18.81 run_mean_load=16.83 run_readings=4 wait_first_load=17.87 wait_max_load=17.87 wait_mean_load=16.52 wait_readings=7 read_errors=0
floor_load_threshold: 15
floor_load_waited_seconds: 0
floor_load_wait_timed_out: 0
floor_load_run_start_load: 13.37
floor_load_run_max_load: 16.43
floor_load_run_mean_load: 15.82
floor_load_run_readings: 8
```

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote","gate_base":"c157b0e61e49062f8b6eceebae5720d9af2aed1b","gate_head":"ea2e8a14bb52029e0b01a183c2171fb4b4b4d5c7","admission":{"class":"remote","floor_gib":25.0,"free_gib":66.91007232666016,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"c157b0e61e49062f8b6eceebae5720d9af2aed1b","head":"ea2e8a14bb52029e0b01a183c2171fb4b4b4d5c7","merge":"2ef8eb266eb7a5cf2b7d40b78516767a26b1daa2","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"1dcae61ccf0ebbaed494a952f2700be10cdaad6273c7864d1273188c405f7e59"},"test_exec_bep":{"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":16208.389,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":61.165,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=51.69 load5=85.20 load15=67.22 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=43.74 load5=82.39 load15=66.50 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=7 max_load1=43.74 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 29.05 75.10 64.58 9/997 57689"],"window":{"readings":7,"max_load1":"43.74","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38723}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":13.37,"run_max_load":16.43,"run_mean_load":15.82,"run_readings":8,"wait_first_load":13.37,"wait_max_load":13.37,"wait_mean_load":13.37,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":217416}}},"test_cmd":{"elided_array":{"items":5,"bytes":2064}},"test_counts":{"PASS":160605,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestContainmentBasisStampMatchesLegacyUnixStat PASS (integration-packages-821a75e4a503601af052.log, unit-d9e667428f972d067bd3.log)\n  TestContainmentBasisStampMissingPath PASS (integration-packages-e4245ddf6a37030111bc.log, unit-1ab526405ace21879f85.log)\n  TestContainmentBasisStampPreservesStatError PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-fd986cf5bab8709b8d45.log)\n  TestFormatContainmentStamp PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-423c6a0da1986b90e9a7.log)\nGATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name\n"}
```

Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/execution.json; 6084 lines; SHA256 85f9e7521de67ea87bf1426c8c3772d3b663bfb3b04eff310d512037839be447.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote/skip-inventory.json; 4834 lines; SHA256 aeb6b5d2771200bbfc3b9b127a013c40810fcaa123f484f1ee7207370ca95ecd.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote/floor-topup.json; 1074 lines; SHA256 3dfa89aef9c9b3be4bf2052632efef53fae126f55cf8789eb61a2d4454cf1f32.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote/latency-leg.json; 63 lines; SHA256 b4343bbb945a3278076f09edb738d0005291bcafce7581b015825b8c062eb2b6.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2/remote/by-name.txt; 10 lines; SHA256 3056d7be8032028dcaec9abc089c2fe204349507ab0e5a204fbec2d3fa0e76dc.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/acceptance-by-name.txt; 14 lines; SHA256 091e4ae5c8c07d6c4e2c48a162ffd0cf2b24485545161ef7068f13ac2bde4654.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/source-contract.md; 13 lines; SHA256 2962de9a4d4c6d38e0b1ade7df882b7b02524173c7ca52710064cf75a3a5dd15.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/source-acceptance-summary.json; 42 lines; SHA256 37c1fc382018d1ca9a6644a4e772218bc50187e3180fe8b2b7fadf9c8b09a869.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/complexity-base.log; 280 lines; SHA256 e65d1acd1cdcaeb454729f5abaaa3495a2dccc2a5a3b8e7cd0648fa626de302a.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/complexity-head.log; 280 lines; SHA256 e65d1acd1cdcaeb454729f5abaaa3495a2dccc2a5a3b8e7cd0648fa626de302a.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/complexity-diff.log; 2 lines; SHA256 baf0cd1e3ad2f3c186a5bd86460d13676d0c868e83169be34e96bf1fc9f2d5ec.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/skip-sites.txt; 345 lines; SHA256 c739dbf6f54b2494c357b0b622a4fd6befc84a1c6f53886f1ab0bf31dac8b320.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/skip-site-resolution.json; 515 lines; SHA256 c2d649cca8b194c19dea750e371973317578a751ae1e73c3a4482010c2ce07ad.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.ci-required/closure.txt; 17 lines; SHA256 91408276e994f4277fdd856d71ec999e4b1c454a3f6399faa612450b4c02ff28.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.ci-required/windows-lane.output.txt; 358 lines; SHA256 6a59da5d7fcf7283b311a4d655bc1f382b10c24e6ccd17d3338713aa4979e357.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.ci-required/windows-lane.sh; 14 lines; SHA256 80491ffb28198f6f23a70b87bc018bb1c2f2c97ae0a1aa4b10994bac82691be9.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.ci-required/windows-native-reach.sh; 15 lines; SHA256 b83ca4c3ba2dad5281e798a7d67d01a3b98213a23b950cf9b2539e420a33f0b2.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/windows-base-amd64.log; 8 lines; SHA256 4e9cfd2e363f1efd601ed45611d8a4cfed79d64c721103c5bcbf8c9ad0e4c662.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/windows-base-386.log; 8 lines; SHA256 4e9cfd2e363f1efd601ed45611d8a4cfed79d64c721103c5bcbf8c9ad0e4c662.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/windows-head-amd64.log; 4 lines; SHA256 858a79c6e95b7b3c2759eed573b85d31092e73be3a887d8fd4828c22d16cf8f3.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.fresh-20261201/windows-head-386.log; 4 lines; SHA256 858a79c6e95b7b3c2759eed573b85d31092e73be3a887d8fd4828c22d16cf8f3.

ancestry_scope: PASS with accepted IDs ga-3ail4o4w, ga-6xle9o59 and ga-7pzy2dam. The initial two-ID check returned21 because the implementation commit cites architecture ga-7pzy2dam; its opened ruling explicitly assigns containment-stamp site2 to ga-6xle9o59. The source range remains exactly the same two commits and six cmd/gc files. No denylisted path or unrelated theme.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-3ail4o4w.c3/evidence-2
