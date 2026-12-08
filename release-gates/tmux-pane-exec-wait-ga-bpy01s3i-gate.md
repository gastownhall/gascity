# Real-tmux pane-exec teardown release gate

**Verdict:** **PASS**

- Deploy bead: ga-bpy01s3i; build: ga-y9uqmv8; review: ga-db5o17uw.
- Reviewed deploy source: `acf290edf47ebd0082ae10177cbbab3845c654b0`.
- Tested merge: `cefbc39c04ceea42b26e07da6de28a310106cfc7`.
- DEPLOY_MODE: remote; BASE_REF: origin/main; push remote: fork.
- gate_base: af3e5ba10cbbb9d1ffce8299bc5ad7c15b664b8c
- gate_base_kind: current-tip
- merge_state: clean (origin/main@af3e5ba10cbb)
- merge_validation: the recorded merge result built, vetted and tested; MPR checks the actual landing tree.
- Evidence root: /var/tmp/deploy-ga-bpy01s3i.TEoPY9
- Evaluated: 2026-12-05T10:06:16.417991+00:00

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-db5o17uw records PASS on the exact resolved source; no review carryover or reviewer-added-test exception. |
| 2 | Acceptance criteria | PASS | Both waits and bounded helpers match the fix spec; all three real-tmux cases PASS by name and all nine delayed-bus cases PASS. The prepared PR body carries the required reviewed RED/GREEN measurements and four binary hashes; publication verifies its read-back before reporting this result. |
| 3 | Tests and required lanes | PASS | Five fresh remote phases, required split-strict and fourteen native steps pass their documented verdicts. Skip comparisons and all six CI leaf accounts are detailed below. |
| 4 | High-severity findings | PASS | No unresolved HIGH findings in the matching style, security or specification review. |
| 5 | Clean final branch | PASS | The tested merge has no tracked or untracked changes; publication commits only this record and checks the final branch is clean. |
| 6 | Merge validation | PASS | Clean merge onto the recorded base; full remote Bazel build and make vet/nogo exit0. |
| 7 | Single feature theme | PASS | One test-fixture ordering fix: wait for the pane to exec before dead-server teardown, across both tests of that condition. |

## Acceptance evidence

The two integration test files add 64 lines and remove none. Both helpers wait for the pane executable to differ from the tmux server executable, or for the pane to exit. The session helper runs before socket removal; the tmux helper runs before kill-server and returns immediately off Linux. The waits are bounded at ten seconds. No production file, time.Sleep call, subprocess launch, D-Bus environment override, dependency, build file or CI configuration changed. Resource census passed in the fresh unit phase.

The source and tested merge have the same stable patch-id: ccff3ecb305e8d237e659aa86251fe40eb8b62d1. Review and build records pin the source; ancestry scope passed for the deploy and build ids. Preflight found no existing PR. No rebase or waiver was used. No docs/PROJECT_MANIFEST.md exists in this tree; the supplied release criteria, TESTING.md and Makefile govern.

All three named real-tmux acceptance cases PASS in integration-packages. The ownership tool identifies only TestServerConfirmedDeadRealTmuxKilledServer as diff-owned; the two suspend cases reach the changed session helper and were checked separately.

The independently recorded review RED run is nine failures before the fix; its GREEN run is nine passes. The original evidence manifest verifies all20 retained files. Those measured before/after lines and four review binary SHA-256 values are carried in the PR body. The release gate independently repeated the delayed-bus harness on binaries built from the tested merge: nine PASS, zero FAIL/SKIP, with a three-second injected bus delay. Session cases take 3.07–3.09s; the tmux case takes 3.05s. This is focused acceptance evidence, additional to the full suite.

- Gate acceptance binary SHA256: 8ce62fe841e16ab9811cc8d2c27a5b4a65ccd44c3c26643cea584a10c5c27049; 6 PASS; log /var/tmp/deploy-ga-bpy01s3i.TEoPY9/slowbus-green-session.log.
- Gate acceptance binary SHA256: de09d2906bd4d3c6bc453d043a0b1f25f3772503ff6e36caf4104d0bdf565c74; 3 PASS; log /var/tmp/deploy-ga-bpy01s3i.TEoPY9/slowbus-green-tmux.log.

/var/tmp/deploy-ga-bpy01s3i.TEoPY9/acceptance-inspection.json; sha256=475b26967a5a550b69fd32466f6cb7515c60acf6efe95f7104c12c8755fc4186

/var/tmp/deploy-ga-bpy01s3i.TEoPY9/slowbus-green.json; sha256=eb6c46cf3618777013ecbc515fab50742cd8992683827a4fa9ca276e6c500426

## Test evidence

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-bpy01s3i.4RYmSD --base af3e5ba10cbbb9d1ffce8299bc5ad7c15b664b8c --bead-json /var/tmp/deploy-ga-bpy01s3i.TEoPY9/bead.json --owned /var/tmp/deploy-ga-bpy01s3i.TEoPY9/owned.tsv --run-dir /var/tmp/deploy-ga-bpy01s3i.TEoPY9/runs/ga-bpy01s3i.c3/evidence

test_cmd_scope: full-suite
test_counts: PASS=162851 FAIL=0 SKIP=624
test_log_dir: /var/tmp/deploy-ga-bpy01s3i.TEoPY9/runs/ga-bpy01s3i.c3/evidence/remote/logs
waiver_ref: none
failure_attribution: none
heavy_mode: none
test_exec_mode: remote-exec
fallback_reason: none
farm_test_seconds: 16541.558
admission: {"class":"remote","floor_gib":25.0,"free_gib":51.82709884643555,"waited_seconds":0.001,"cap":2}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
owned_topup: []
floor_topup: complete; all14 steps exit0; remote slot released before native floor
floor_topup.load: {"threshold":15,"waited_seconds":150,"wait_timed_out":0,"run_start_load":14.99,"run_max_load":17.0,"run_mean_load":15.91,"run_readings":7,"wait_first_load":18.27,"wait_max_load":18.42,"wait_mean_load":16.84,"wait_readings":6,"read_errors":0}
latency_leg: {"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":159.182,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=82.80 load5=109.60 load15=60.59 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE waiting waited=60s load1=51.71 load5=95.43 load15=58.76 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=80s load1=49.71 load5=92.12 load15=58.45 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=9 max_load1=49.71 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 38.85 82.23 57.02 19/1840 58681"],"window":{"readings":9,"max_load1":"49.71","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0}
split_strict: {"decision":"required","reason":"the change touches internal/session/manager_tmux_integration_test.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1764.166}
delta_gate: shadow; full scope; not-gate-pr; no narrowing
ci_lane_run: n/a (no CI job, matrix, timeout or required-list diff)
platform_lane_log: n/a (no Windows-tagged owned test)

Counts above are top-level Go result events across572 retained job logs; repeated executions contribute repeated events. Shell, frontend and compile-only actions are additionally accounted by terminal Bazel results.

| Phase | Fresh remote actions | Cached / retried | Result |
|---|---:|---|---|
| acceptance | 25 | 0 / 0 | PASS |
| integration-full | 16 | 0 / 0 | PASS |
| integration-latency | 1 | 0 / 0 | PASS |
| integration-packages | 87 | 0 / 0 | PASS |
| unit | 429 | 0 / 0 | PASS |
| split-strict | 30 | 0 / 0 | Workflow verdict PASS |

Independent audits verify 1116 standard and 60 split-strict raw log/XML digests. All actions executed remotely on attempt1 inside their phase windows. Raw logs are preserved; parser copies remove only Go's test-output control prefixes.

Split-strict is judged by the workflow’s own Split-strict verdicts step. Its internal counts are {"PASS":20828,"FAIL":382,"SKIP":155}. Its checked-in strict-mode baseline admits the existing failing tests; the verdict reports zero new failing tests, ratchet PASS, and no missing shard report. These counts are separate from the standard-suite counts above. No hand-written exception or criterion3a attribution was applied.

Actual phase commands:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-bpy01s3i.TEoPY9/runs/ga-bpy01s3i.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-bpy01s3i.TEoPY9/runs/ga-bpy01s3i.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-bpy01s3i.TEoPY9/runs/ga-bpy01s3i.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-bpy01s3i.TEoPY9/runs/ga-bpy01s3i.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/deploy-ga-bpy01s3i.TEoPY9/runs/ga-bpy01s3i.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

diff_tests_executed:
  TestServerConfirmedDeadRealTmuxKilledServer PASS (integration-packages-15c091b746137e5c2921.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name

## Skip evidence

skip_inventory: 610 farm rows and 72 native rows, including subtests; all 319 source sites are UNCHANGED on the actual tested merge. No unresolved site, unfinished native log, or diff-owned SKIP/FAIL/MISSING remains.

SHARED-HUNKS occur in internal/session/manager_tmux_integration_test.go and internal/runtime/tmux/session_object_integration_test.go. The unit/integration/acceptance test dependency graphs were computed. Every skip in their conservative package reach was measured at the exact pinned base, with the source phase's flags, same environment, and skipped parent names. All 548 judged rows are pre-existing with the same reasons; zero new, reason-changed, diff-owned or reasonless rows. Other skip packages do not import the changed packages in these test dependency graphs and have unchanged tests and sites. The canonical native floor also exercised every environment-absence selection.

- unit-reached: 378 rows pre-existing; 193 selected parent names; proof /var/tmp/deploy-ga-bpy01s3i.TEoPY9/base-skip-evidence/unit-reached.attempt-1/compare-skips-merged.txt.
- integration-packages-reached: 109 rows pre-existing; 66 selected parent names; proof /var/tmp/deploy-ga-bpy01s3i.TEoPY9/base-skip-evidence/integration-packages-reached.attempt-1/compare-skips-merged.txt.
- native-0: 36 rows pre-existing; 6 selected parent names; proof /var/tmp/deploy-ga-bpy01s3i.TEoPY9/native-base-skips-evidence/native-0/compare-skips-merged.txt.
- native-7: 21 rows pre-existing; 1 selected parent names; proof /var/tmp/deploy-ga-bpy01s3i.TEoPY9/native-base-skips-evidence/native-7/compare-skips-merged.txt.
- native-8: 4 rows pre-existing; 4 selected parent names; proof /var/tmp/deploy-ga-bpy01s3i.TEoPY9/native-base-skips-evidence/native-8/compare-skips-merged.txt.

Control evidence: 91 fresh remote actions; 182 raw artifact digests independently verified. Each control ran once.

Permitted comparison normalization notes, verbatim:

```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a03, head rbe-a00)
```

## Fast lanes, load and CI accounting

Policy: make vet with remote no-local-fallback nogo flags, plus release-dist ignore, routed rows, split topology and residency-boundary guards. Format/generated: all eight targets PASS. Drift: make bazel-sync with remote build flags and git diff --exit-code PASS. Complexity diff: no threshold change. Every lane ran in its own fresh view.

Load records from fast lanes:

```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=31.38 run_max_load=32.54 run_mean_load=32.54 run_readings=1 wait_first_load=47.94 wait_max_load=69.37 wait_mean_load=36.41 wait_readings=61 read_errors=0
GATE_STEP_RUN v1 verdict=wait class=local-heavy reason=bazel-target
LOAD_GATE_SUMMARY threshold=15 waited_seconds=690 wait_timed_out=0 run_start_load=14.71 run_max_load=15.75 run_mean_load=15.70 run_readings=2 wait_first_load=30.79 wait_max_load=30.79 wait_mean_load=20.98 wait_readings=24 read_errors=0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.52 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.04 wait_max_load=15.04 wait_mean_load=14.78 wait_readings=2 read_errors=0
```

The detached setup initially lost GC_RIG and the first known-red precheck reported rig-unknown. It was immediately corrected with explicit --rig gascity: proceed reason=fix-carrying, build ga-y9uqmv8 stamped gc.fixes_tracker=ga-qzxpqo. Both outputs are retained. The suite was neither restarted nor stitched.

ci_required_closure: ["python3","/home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py","/var/tmp/gc-merge-validate.ga-bpy01s3i.4RYmSD","af3e5ba10cbbb9d1ffce8299bc5ad7c15b664b8c","acf290edf47ebd0082ae10177cbbab3845c654b0","fork"]; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47; six LEAF jobs.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact runner_policy.py command; PR_AUTHOR=quad341; exit0; /var/tmp/deploy-ga-bpy01s3i.TEoPY9/runner-policy-local.log |
| changes | LOCAL-PASS | Closure/path-filter tool exit0; /var/tmp/deploy-ga-bpy01s3i.TEoPY9/ci-closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | Six exact whole-module Windows, nogo-analyzer Windows and macOS build/test-link commands, all exit0; /var/tmp/deploy-ga-bpy01s3i.TEoPY9/windows-lane-local.log |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows/amd64 cgo0 lane; own93-package test dependency closure conservatively reaches both changed package paths. Default and integration-tag Windows vet of all eight job package inputs exit0; /var/tmp/deploy-ga-bpy01s3i.TEoPY9/windows-native-reach.json; /var/tmp/deploy-ga-bpy01s3i.TEoPY9/windows-native-vet-local.log |

windows_reach: internal/runtime/tmux/session_object_integration_test.go, internal/session/manager_tmux_integration_test.go; default and integration-tag vet exit0 for the native lane’s own package list. Native Windows execution stays deferred.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

A gate PASS authorizes PR opening. Merge readiness also requires CI / required and the deferred native Windows job to be green on the exact PR head. Merge authority is MPR.

- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/farm-audit.json; sha256=7919caaddf90324880c70dc7ec8923d4bef8649529ee23e869c4d492babec570
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/split-strict-audit.json; sha256=1301df93df201108f75bdd10a7f654469a5f462de2af59b5800a3d0fd4c1226a
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/comparisons.json; sha256=ffcb79970ac861b1c4fb3e7980627bb0086143ccef8c9816e7f603b471cfa942
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/skip-sites-audit.json; sha256=79f3fd216b2bdc20f894c28ed160dbb22091297b161ff8c4c10e679bac9cb694
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/skip-sites-evidence-merged.txt; sha256=debbe7587d56724787b18f96aca9fc4653b3e697a72f02b4f772a7d38aa3e54a
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/skip-reach.json; sha256=36ef04c5dac1c012597ae9856a01764ee0fdb1f2bd06f92f0bee1f50735d46ba
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/final-by-name.txt; sha256=05545f20f0b151ffa5c0b0f84a319ba4fa0c1782d8d3cd6dde52e4f6aa964648
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/ci-accounting.json; sha256=ae79cb1c8a9fa0fc3b4480ed68bf8848d2058ae4bf72700592e060013b482b88
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/fast-output.txt; sha256=9346bb1095873378e811860ff4042009f247c7250a71ce8e5820f83046b13e31
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/criterion6-output.txt; sha256=54163ff4dedc79dfdc90f277a8727ed065d0d41a7ffc4c68e2a83930e963e499
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/post-suite-output.txt; sha256=8e8559e87a7f7adcee1f4f5c563aea18b90ac49ece34b7cfda087a1ac70bba11
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/base-controls-output.txt; sha256=23a311d3e9547437c3f919835b39d7addb465b29245d25d32aac98b75413b950
- /var/tmp/deploy-ga-bpy01s3i.TEoPY9/runs/ga-bpy01s3i.c3/evidence/execution.json; sha256=fd0062bc3ffe31b5c4c4d1e6260f3e2e2c2dd50ab1b3cf44afc1895359f205a0

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/deploy-ga-bpy01s3i.TEoPY9/runs/ga-bpy01s3i.c3/evidence
