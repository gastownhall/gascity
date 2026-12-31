**Verdict:** **PASS**

# macOS orphan PID handoff release gate

Deploy bead: ga-9wlgtlaq. Build: ga-9zunklq1. Review: ga-bam00yvp. Tracker: ga-5iuqvw2h.
DEPLOY_MODE: remote; PUSH_REMOTE: fork; BASE_REF: origin/main.
Reviewed source: `34c8d0cdfa423bf508e531b639f3ad710ef55ec0`. Validated merge: `c5c216c3a1e1d5a2e233a7e72756b8b1be38db99`.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-bam00yvp records PASS on the resolved reviewed source; three nonblocking style nits, no HIGH finding. |
| 2 | Acceptance criteria met | PASS | One test file replaces the FIFO/goroutine with rename publication, positive-PID parsing, a 10ms ticker bounded to 30s, and cleanup. Assertions/bounds, production code, resource ledger and BUILD files are unchanged. Naming/timeout-message nits accepted by review. Both changed tests and symbolic-ref/show-ref PASS by name; resource census passed in the full unit phase. Prepared PR body states signal-first FIFO wake, discarded data, restarted open and ga-5iuqvw2h; published body must be verified before handoff. |
| 3 | Tests pass | PASS | Supported full five-phase chain plus all 14 native floor steps; fresh remote predicate and by-name reread both pass. CI-required accounting below complete. |
| 4 | No HIGH review findings open | PASS | Zero unresolved HIGH findings in the live review record. |
| 5 | Final branch clean | PASS | Clean isolated source checkout verified before adding this sole gate-record commit; clean status is required again before push. Hooks active, pre-commit runs for the record commit. |
| 6 | Merge state and build | PASS | Clean merge onto the pinned base; `bazel build --config=remote-exec --noremote_local_fallback //...` rc0, including nogo/vet. CLI `bazel run --config=remote-exec --noremote_local_fallback //cmd/gc:gc -- version` rc0, output `dev`. |
| 7 | Single feature theme | PASS | Only internal/git/runctx_orphan_unix_test.go (+64/-47); ancestry/denylist guard rc0 accepting ga-9wlgtlaq/ga-9zunklq1/ga-bam00yvp; no stack or cascade. |

merge_state: clean (origin/main@cc0a2a5e3f4ea32007e1cd10bc0fc7de00c88499)
gate_base_kind: current-tip
gate_base: cc0a2a5e3f4ea32007e1cd10bc0fc7de00c88499
gate_head: 34c8d0cdfa423bf508e531b639f3ad710ef55ec0
merge_validation: MPR owns merge-time conflict handling; Gas City's merge queue tests the merged result. This gate authorizes PR-open, not merge.
preflight: commit-to-PR lookup returned []; no pre-existing PR to reconcile.
heavy_mode: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no windows-tagged owned test)
external_lane: n/a (no gc.external_lane_* keys; absent in both original/reread)
waiver_ref: none
failure_attribution: none (zero failed tests)
policy_attribution: none
policy_lane: fresh-tree gate-base.sh run; make fmt-check with pinned golangci-lint 2.14.0, remote //... nogo_fix build, and all four make check shell guards; each rc0.
drift_lane: separate fresh tree; make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec followed by git diff --exit-code; rc0.
test_cmd: unchanged gate-criterion3.sh with GC_GATE_REMOTE_ENABLED=1 and GC_GATE_DELTA=shadow, persisted bead JSON and owned list, on the recorded merge tree.
test_cmd_scope: full-suite
tests_green: true
test_exec_mode: remote-exec
test_exec_bep: 591/591 fresh remote results, attempt 1, phase windows valid, zero cached/local/other-strategy/retried results.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote/logs (605 retained per-job logs)
test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.IwlUnX/deps.env displaces='bd version 1.3.2 (9b65b9e19)'

```text
test_counts: PASS=166605 FAIL=0 SKIP=627
  (top-level result lines, column 0, summed over the 605 logs; a test that several jobs run counts once per job; sub-tests are not counted)
diff_tests_executed:
  TestDefaultBranchCtx_PipeHeldAfterExitReturnsErrorNotMain PASS (unit-38863865c30d74fbadb6.log)
  TestRunCtx_DeadlineBoundsWaitForPipeHoldingOrphanElapsed PASS (unit-38863865c30d74fbadb6.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
subtests: TestDefaultBranchCtx_PipeHeldAfterExitReturnsErrorNotMain/symbolic-ref PASS; TestDefaultBranchCtx_PipeHeldAfterExitReturnsErrorNotMain/show-ref PASS
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 8.75
run_max_load: 17.62
run_mean_load: 13.69
run_readings: 8
```

The load fields describe the native floor. Farm admission: 25 GiB floor, 58.048 GiB available, cap 2, no local load wait. Remote slot released before native work. ICU74 check: OK, recorded provenance. The separate CLI smoke ran at threshold 15, waited 0s, start load 11.60; its sampling fields are NA/0 because it finished before the first periodic reading.

```text
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```

skip_justification: All skips are outside internal/git. Environment-absence rows received native package top-ups; non-owned opt-in, platform, provider-capability and fixture guards remain inventoried. Nothing outside this package can import this changed _test.go or its helpers.
not_owned_skip_evidence: 685 remote/native skip rows, 330 distinct candidate sites, all UNCHANGED with line_in_hunk=no; no unresolved site and no internal/git SKIP. The only SHARED-HUNKS are in internal/git/runctx_orphan_unix_test.go, outside every skipped test's test-binary inputs; no base comparison required. Full reasons/site proofs retained below.
diff_owned_evidence: diff-owned-evidence.txt, retained below; two owned tests, both PASS.
owned_topup: none needed
floor_topup: all 14 steps rc0, complete=true (including Darwin fsys compile, native environment top-ups and both runner self-tests).
latency_leg: first attempt, clear farm probe after 30s; both named budgets PASS, complete=true.
delta_gate: shadow, full, reason=not-gate-pr, applied=false; no tests omitted.

Phase invocations and recorded flags (standard driver; each stdout retained):

```text
unit: bazel test --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote/unit.bep.json --keep_going //... ; rc=0
acceptance: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-rbe-phase.sh acceptance /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec ; rc=0
integration-packages: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-rbe-phase.sh integration-packages /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec ; rc=0
integration-full: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-rbe-phase.sh integration-full /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec ; rc=0
integration-latency: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-rbe-phase.sh integration-latency /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec ; rc=0
```

ci_required_closure: python3 packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.IwlUnX cc0a2a5e3f4ea32007e1cd10bc0fc7de00c88499 34c8d0cdfa423bf508e531b639f3ad710ef55ec0 fork; rc0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.

| ci_required_accounting job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained runner-policy.outputs> python3 .github/workflows/scripts/runner_policy.py; rc0; runner-policy.log/outputs under ga-9wlgtlaq.ci-required. Output resolves Windows to blacksmith-4vcpu-windows-2025 and cross-compile to Ubuntu. |
| changes | LOCAL-PASS | The closure tool's path-filter evaluation; all packs/credential_provider/shared filters no match; closure.txt, rc0. |
| credential-provider-windows | NOT-TRIGGERED | if: needs.changes.outputs.credential_provider == 'true'; closure row NOT-TRIGGERED. |
| pack-gate | NOT-TRIGGERED | if: needs.changes.outputs.packs == 'true'; closure row NOT-TRIGGERED. |
| windows-lane | LOCAL-PASS | Exact four workflow run steps, including whole-module Windows build/test linking, nogo analyzer build/test linking, and whole-module Darwin build/test linking; windows-lane.sh rc0 in its own fresh-tree/load-gated/isolated detached service; terminal log retained below. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Own job selects runner_windows; no native Windows host. Both native package lists and herdr suffix step inspected; own reach computation below. |

check and ci-required are AGGREGATORs, not leaf lanes.
windows_reach: credential-provider-windows helper exits 0 with empty stdout; native windows-lane-test reach=none independently: the only changed file is in GOOS=windows go list IgnoredGoFiles (!windows). Both reach accounts retained in ga-9wlgtlaq.ci-required.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
native_mac_confirmation: request needs-mac at PR-open; require successful native Mac Regression on the PR head before merge. Cross-compilation is compile proof only.
post_merge_criteria: deferred to post-merge observation, not run/met/waived here. Mint from the deploy bead after PR-open: 384h, at least 14 scheduled nights, zero orphan-PID timeout occurrences; source failures are unknown, never zero.

Compact execution account:

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote","gate_base":"cc0a2a5e3f4ea32007e1cd10bc0fc7de00c88499","gate_head":"34c8d0cdfa423bf508e531b639f3ad710ef55ec0","admission":{"class":"remote","floor_gib":25.0,"free_gib":58.048309326171875,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"cc0a2a5e3f4ea32007e1cd10bc0fc7de00c88499","head":"34c8d0cdfa423bf508e531b639f3ad710ef55ec0","merge":"c5c216c3a1e1d5a2e233a7e72756b8b1be38db99","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"6187c31ad5c2da5502122feb9b15f54f3d34ba7e99e550bd53536f86f0f3a173"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13417.861,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":69.097,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=71.74 load5=69.05 load15=35.79 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=30s load1=43.62 load5=62.49 load15=34.66 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=43.62 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 34.02 59.08 34.13 13/937 41585"],"window":{"readings":5,"max_load1":"43.62","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43096}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":8.75,"run_max_load":17.62,"run_mean_load":13.69,"run_readings":8,"wait_first_load":8.75,"wait_max_load":8.75,"wait_mean_load":8.75,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":101},"top_level_counts_by_reason_class":{"other":252,"environment-absence":54},"tests":{"elided_array":{"items":612,"bytes":219508}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":166605,"FAIL":0,"SKIP":627},"diff_tests_executed":"diff_tests_executed:\n  TestDefaultBranchCtx_PipeHeldAfterExitReturnsErrorNotMain PASS (unit-38863865c30d74fbadb6.log)\n  TestRunCtx_DeadlineBoundsWaitForPipeHoldingOrphanElapsed PASS (unit-38863865c30d74fbadb6.log)\nGATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name\n"}
```

Full execution.json retained: 6212 lines; /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/execution.json; SHA256 eeae88689b4b01f5edf98ad23ae7125db2a65e44cd9e037d13bafd23dcde2d3d.
Full diff ownership retained: 25 lines; /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/diff-owned-evidence.txt; SHA256 48a5d1a557cf14f743a31b946cf9da54bc6c77dd5fe56cf31abc77e7a9830e60.
Full skip inventory, including native floor retained: 5482 lines; /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/all-skip-inventory.json; SHA256 3e4eb93c13e15edbe35462c245d181a4de844b998924257eda6cf2f42a8a6b6b.
Full skip-site proofs retained: 355 lines; /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/all-skip-ownership.txt; SHA256 1d25f0aa29ae9ab065d2b5a2fe25bd079b6364d29e4f6882f1f27faf028176a0.
Full floor steps and load retained: 1123 lines; /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence/remote/floor-topup.json; SHA256 ce5bb81e206fe11c0d160f67415e4b27fe48f0227220b136856746362ea3fb43.
Full fast-lane results retained: 173 lines; /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.fast/terminal-output.txt; SHA256 bb96ffca383f0bef3bdf05edb56f03c23e71e6eabe860914840481d815aab861.
Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.ci-required/closure.txt; SHA256 86d13217ac8a54ecbe3354f1fb6ab771899418c3053c4c699952a862db738c1b.
Full Windows job commands retained: 15 lines; /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.ci-required/windows-lane.sh; SHA256 35874a3285fe6ce55e7eadc253d3d3687f1c413d6fc0ebdebc37d0b8e0be8971.
Full Windows job result retained: 535 lines; /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.ci-required/windows-lane/terminal-output.txt; SHA256 08abaeb05a46c639e873d2d06f08d0caa26a994d7129da613918566b371da3bf.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-9wlgtlaq.c3/evidence
