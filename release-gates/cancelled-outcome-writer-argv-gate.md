# Cancelled outcome writer argv release gate

**Verdict:** **PASS**

Bead: ga-70cqr8zh; review: ga-b8jj0wg5; build: ga-5jd3b00e.
Reviewed source: `acac6728a42255d168bc7305f6e9479990264c89`. Isolated publication branch: `deploy/ga-70cqr8zh-gate`.
Gate merge: `ea06df55541c1428cdcc0245f55e311e1c3d51ea`; base: `67a0c21ba0ca19de2e1cfdff4febe2906351aa60`. The tested merge tree equals the reviewed source tree.
Evaluated: 2026-12-29T05:21:23.996907+00:00

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — closed review ga-b8jj0wg5 records PASS for the resolved reviewed source. No carryover. |
| 2 | Acceptance criteria | PASS — real store-generated flags-first arguments match the Bash barrier predicate; failure/success/order/city controls pass. Original deadlines, writer identity, survivor and proxy-write assertions remain. |
| 3 | Tests and required jobs | PASS — full five-phase gate plus native floor, fresh remote BEP evidence, two changed tests verified by name, separate smoke, measured skip provenance and CI accounting below. |
| 4 | High-severity findings | PASS — zero unresolved HIGH findings; review notes one nonblocking observation about default-tier coverage. |
| 5 | Clean branch | PASS — checkout clean before recording this gate. Publication verifies the committed branch is clean. |
| 6 | Merge/build | PASS — clean merge against the pinned base; bazel build //... including nogo/vet exited 0 (1543 targets). |
| 7 | Single theme | PASS — cancelled order teardown fixture/store argv contract, two paths under test/integration. |

merge_state: clean (origin/main@67a0c21ba0ca19de2e1cfdff4febe2906351aa60; files: none)
gate_base_kind: current-tip
gate_base_sha: 67a0c21ba0ca19de2e1cfdff4febe2906351aa60
merge_validation: gastownhall/gascity merge queue and required checks at merge time; no self-rebase.
deploy_mode: remote; push_remote: fork
heavy_mode: none (HEAVY_MODE mode=none shard_required=- watch=-)
waiver_ref: none
failure_attribution: none
policy_attribution: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no diff-owned Windows test)

## Test evidence

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-70cqr8zh.dmOAO2 --base 67a0c21ba0ca19de2e1cfdff4febe2906351aa60 --bead-json /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/evidence
test_cmd_scope: full-suite
test_counts: PASS=174104 FAIL=0 SKIP=629 (top-level result lines; repeated jobs counted separately)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/evidence/remote/logs
diff_tests_executed:
  TestGcBdFixtureStopsCancelledOrderWriters PASS (integration-full-35aa679f85944e59e6b9.log)
  TestGcBdTeardownWriterMatchesStoreOutcome PASS (integration-full-d0691e3dec42dbb78fd3.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
test_exec_mode: remote-exec
test_exec_bep: {"unit":{"results":454,"remote_executed":454,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: none
admission: {"class":"remote","floor_gib":25.0,"free_gib":124.8856201171875,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 13522.125
owned_topup: none (both owned tests executed in full integration)
floor_topup: complete, 14/14 commands exit 0; beadstest, Darwin compile, runner self-tests and all environment-absence skip parents.
floor_topup.remote_slot: released before native floor; no slot retained.
skip_inventory: farm reason classes {"other": 510, "environment-absence": 103}; native results included in total counts.
skip_justification: unrelated tier, platform, capability and opt-in skips; environment-absence parents received native top-ups. All resolved skip sites are unchanged. Default/integration import closures of 40 other skip packages cannot reach the changed integration-test helper. The shared integration package has 14 identical pinned-base SKIPs; its systemd case additionally PASSed in the native floor. Native top-ups retain 16 unrelated top-level SKIPs (opt-in replay/live-provider journeys, br absent, native-Dolt endpoint absent, and bind-key tests outside tmux), inventoried by name. No diff-owned skip or failure.
latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS; probe clear, attempt 1, no main-leg latency result credited.
delta_gate: shadow, full gate (not-gate-pr); no narrowing applied.
split_strict: not required; no storage path globs touched.

Each farm phase forced --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 and its own --build_event_json_file. All 594 results ran remotely, inside their phase windows, attempt 1, with terminal verdicts; zero cached results or retries.
Separate smoke: bazel test --config=remote-exec --noremote_local_fallback --config=integration //test/integration:integration_test --test_filter=^(TestGcBdFixtureStopsCancelledOrderWriters|TestGcBdTeardownWriterMatchesStoreOutcome)$ --test_sharding_strategy=disabled --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all --nocache_test_results; exit 0; both PASS (four contract subtests PASS).

## Fast lanes and load

policy_lane: make lint NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback; exit 0.
drift_lane: make bazel-sync then git diff --exit-code; exit 0; no generated drift.
format_lane: pinned changed-file formatter; exit 0, GLT_RECORD mismatch=false.
All fast lanes used separate fresh committed views and gate-base.sh with the pinned base, before C3. Rootless container runtime not required by this Gas City test tree; canonical runner supplied the pinned bd/native floor.
load_threshold: 15
load_waited_seconds: 601
load_wait_timed_out: 1
run_start_load: 95.85
run_max_load: 111.58
run_mean_load: 100.0
run_readings: 25
Bounded ordinary load waits timed out and proceeded under the documented policy; all outcomes below are from completed commands, not wait receipts.

c6: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
format: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-70cqr8zh.dmOAO2 head=ea06df55541c tree=7d6ac1c4d7de dir=/var/tmp/gc-fresh-tree.LGydDe modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-70cqr8zh.dmOAO2,bazel-out
format: GATE_BASE_RECORD base=67a0c21ba0ca19de2e1cfdff4febe2906351aa60 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE,LINT_CHANGED_REF dir=/var/tmp/gc-fresh-tree.LGydDe
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1804 wait_timed_out=1 run_start_load=84.42 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=91.10 wait_max_load=125.37 wait_mean_load=107.68 wait_readings=61 read_errors=0
policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-70cqr8zh.dmOAO2 head=ea06df55541c tree=7d6ac1c4d7de dir=/var/tmp/gc-fresh-tree.CotEYV modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-70cqr8zh.dmOAO2,bazel-out
policy: GATE_BASE_RECORD base=67a0c21ba0ca19de2e1cfdff4febe2906351aa60 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.CotEYV
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1803 wait_timed_out=1 run_start_load=122.35 run_max_load=120.17 run_mean_load=119.22 run_readings=4 wait_first_load=83.24 wait_max_load=164.51 wait_mean_load=127.80 wait_readings=61 read_errors=0
drift: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-70cqr8zh.dmOAO2 head=ea06df55541c tree=7d6ac1c4d7de dir=/var/tmp/gc-fresh-tree.H37Thz modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-70cqr8zh.dmOAO2,bazel-out
drift: GATE_BASE_RECORD base=67a0c21ba0ca19de2e1cfdff4febe2906351aa60 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.H37Thz
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1806 wait_timed_out=1 run_start_load=109.55 run_max_load=116.48 run_mean_load=113.72 run_readings=2 wait_first_load=111.75 wait_max_load=112.37 wait_mean_load=89.63 wait_readings=61 read_errors=0
separate-smoke: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-70cqr8zh.dmOAO2 head=ea06df55541c tree=7d6ac1c4d7de dir=/var/tmp/gc-fresh-tree.dvIOFk modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-70cqr8zh.dmOAO2,bazel-out
separate-smoke: GATE_STEP_RUN v1 verdict=wait class=local-heavy reason=bazel-config
separate-smoke: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=40.52 run_max_load=45.88 run_mean_load=45.88 run_readings=1 wait_first_load=88.40 wait_max_load=88.40 wait_mean_load=64.50 wait_readings=61 read_errors=0
windows-lane: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-70cqr8zh.dmOAO2 head=ea06df55541c tree=7d6ac1c4d7de dir=/var/tmp/gc-fresh-tree.kbI4o0 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-70cqr8zh.dmOAO2,bazel-out
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1806 wait_timed_out=1 run_start_load=110.44 run_max_load=146.98 run_mean_load=130.01 run_readings=21 wait_first_load=46.42 wait_max_load=119.42 wait_mean_load=92.65 wait_readings=61 read_errors=0
base-skips: FRESH_TREE_RECORD from=/home/jaword/projects/gc-management/.gc/worktrees/gascity/deployer head=67a0c21ba0ca tree=3be548555715 dir=/var/tmp/gc-fresh-tree.AT0zLP modified=0 untracked=0 ignored=29 ignored_names=.bazelrc.local,.beads/,.claude/hooks/,.claude/settings.json,.claude/skills/.gc-skill-ownership.json
base-skips: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1806 wait_timed_out=1 run_start_load=105.31 run_max_load=134.03 run_mean_load=124.31 run_readings=3 wait_first_load=109.99 wait_max_load=109.99 wait_mean_load=89.74 wait_readings=61 read_errors=0

## Required CI jobs

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.ga-70cqr8zh.dmOAO2 67a0c21ba0ca19de2e1cfdff4febe2906351aa60 acac6728a42255d168bc7305f6e9479990264c89 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.
ci_required_accounting:
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.ci-required/runner-policy.log
- changes | LOCAL-PASS | ci_required_triggers.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.ci-required/closure.txt
- credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
- pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
- windows-lane | LOCAL-PASS | workflow commands: Windows whole-module build and test compile; Windows tools/nogo analyzer build and test compile; Darwin whole-module build and test compile; exit 0; /var/tmp/gc-gate-ga-70cqr8zh.hWn5grTC/windows-lane-result.txt
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | native Windows runner; exact package/test import closures computed under default and integration tags; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.ci-required/windows-native-reach.json
windows_reach: none (exit 0, both Windows tag-set closures; no changed path in the native lane closure)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
Merge requires CI / required green on the published head and success for the deferred native Windows lane. Gate PASS authorizes PR-open.

## Retained proof

Full full execution retained: 6237 lines; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/evidence/execution.json; SHA256 be7b56623ef90a011703284f8e5a3eb1c9da42107a53c916b6c920c7a67b91db.
Full farm skip inventory retained: 4906 lines; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/evidence/remote/skip-inventory.json; SHA256 310a272293cfa2a4140caac6089b06197d8bd1d7512f5a832f058d1b6e0d4668.
Full native floor retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/evidence/remote/floor-topup.json; SHA256 09bf922b88ea50de0614772aa7687f37275e4820f4a19746926ce31d9a2d3233.
Full native skips retained: 826 lines; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/proof/native-skip-inventory.json; SHA256 76da3b3c686995f9b8e5cad003bb6d6a0dd0c9e6f70e32dd027c03c21dffa6d1.
Full skip sites retained: 1956 lines; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/proof/skip-site-checks.json; SHA256 00020130cc44c601642afed1f593969d33f8221893a48d224322de81cb926d23.
Full skip helper sites retained: 121 lines; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/proof/skip-proof-supplement.json; SHA256 6bbe4223f29f7ff210ab395b3d2c0515ca61ed8c5b76ba883675d93c1e60c73f.
Full skip helper import reach retained: 117 lines; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/proof/skip-helper-import-closure.json; SHA256 7974f1a401d8fe51dcbb7e9ef0b3526e4a11e442a64ac8cf3e1fe0019252c727.
Full base skip comparison retained: 16 lines; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/proof/base-skip-comparison.txt; SHA256 c99803c7ae66b4222a01c5a313f50c072f6c7a7fe442e3f4b04d241316721dbc.
Full named smoke retained: 100 lines; /var/tmp/gc-gate-ga-70cqr8zh.hWn5grTC/named-teardown-result.txt; SHA256 7e3ac22d1b57747a292163596b54cff4dd39b7121e6c0e2923f72fa8eda69210.
Full required CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.ci-required/closure.txt; SHA256 b87c951c08239e888d10cd199f485aa0eda31cd8981388dead7a19f498ef824b.
Full Windows reach retained: 156 lines; /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.ci-required/windows-native-reach.json; SHA256 c47a64d9f94005ba1a0a5b5e84db5204d295690eb341d1a0e22d052c24a0f5b9.

Compact execution record:
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/evidence/remote","gate_base":"67a0c21ba0ca19de2e1cfdff4febe2906351aa60","gate_head":"acac6728a42255d168bc7305f6e9479990264c89","admission":{"class":"remote","floor_gib":25.0,"free_gib":124.8856201171875,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"67a0c21ba0ca19de2e1cfdff4febe2906351aa60","head":"acac6728a42255d168bc7305f6e9479990264c89","merge":"ea06df55541c1428cdcc0245f55e311e1c3d51ea","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"e03671de61adbad96716dc7626ef49eb1d85c38cea51c9ee2cdc2bcafe4f6daf"},"test_exec_bep":{"unit":{"results":454,"remote_executed":454,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13522.125,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":54.099,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=51.76 load5=74.06 load15=40.99 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=43.80 load5=71.62 load15=40.55 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=43.80 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.82 66.54 39.69 8/884 42574"],"window":{"readings":6,"max_load1":"43.80","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44791}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":601,"wait_timed_out":1,"run_start_load":95.85,"run_max_load":111.58,"run_mean_load":100.0,"run_readings":25,"wait_first_load":154.18,"wait_max_load":154.18,"wait_mean_load":120.43,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":510,"environment-absence":103},"top_level_counts_by_reason_class":{"other":253,"environment-absence":56},"tests":{"elided_array":{"items":613,"bytes":223730}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":174104,"FAIL":0,"SKIP":629},"diff_tests_executed":"diff_tests_executed:\n  TestGcBdFixtureStopsCancelledOrderWriters PASS (integration-full-35aa679f85944e59e6b9.log)\n  TestGcBdTeardownWriterMatchesStoreOutcome PASS (integration-full-d0691e3dec42dbb78fd3.log)\nGATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-70cqr8zh.c3-evidence/evidence
