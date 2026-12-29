**Verdict:** **PASS**

# Release gate: k8s waiver backstop

Recorded: 2026-12-24T21:35:19.098237+00:00
Deploy bead: ga-1lad85si; build: ga-85on4x3a; review: ga-2z48zsj7.
Reviewed source: `e885dc0ca4c238b6a0af92292ed79d648b63d197`.
Gated merge: `f612335cf2a36a21fbaff516e51754b4fefc6b70`.
Gated base: `origin/main@011548c7b8cf3769d5b903ee11460f92e7f98afe`.
Gated/source tree: `cbaf826b094de99dd5ecc2025e23f3222c4096e2`; equal by git, retained in proof/session/tree-identity.json.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-2z48zsj7 explicitly passes the resolved reviewed source; single reviewer lane. |
| 2 | Acceptance criteria met | PASS | Only the k8s date and prescribed appended sentence change in ledger.go; only its generated TESTING.md row changes. Owner and other waivers unchanged. Fresh provider-ledger checks: 161 PASS, 0 FAIL, 0 SKIP, including both stagger checks and documentation synchronization. Grace expiry audit passes and no longer names k8s. Mayor decision (a), ga-a9my3dm9, supplies backstop authority. |
| 3 | Tests and required-job accounting | PASS | Canonical full suite and all 14 native floor groups passed. All six CI-required LEAF jobs accounted below; cross-compiles, both Windows vet commands and runner policy exit 0. Native Windows tests are explicit PR-CI deferrals. |
| 4 | No HIGH review finding open | PASS | Zero HIGH findings. The review's sole LOW PR-text finding is corrected in the preserved PR-DESCRIPTION block. |
| 5 | Final branch clean | PASS | Gated source and publication worktree/index verified clean before adding this record. The publish step commits only this record on the isolated branch and verifies a clean checkout before push. |
| 6 | Merge state recorded; build/vet pass | PASS | Clean canonical merge against the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... succeeds, 1532 targets. Reviewed and merged source trees are identical. |
| 7 | Single feature theme | PASS | One reviewed commit, two source files, one k8s waiver backstop. |

merge_state: clean (origin/main@011548c7b8cf3769d5b903ee11460f92e7f98afe)
gate_base_kind: current-tip
heavy_mode: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only diff-owned test)
waiver_ref: none
failure_attribution: none

policy_lane: pinned-base make lint, PASS; full nogo build completed rc0/state=complete.
drift_lane: make bazel-sync then git diff --exit-code, PASS, separate fresh view.
format_lane: //:go_format_test, PASS, separate fresh view.
shell_guards: release-dist-ignore, routed-test-rows, split-topology-rows, residency-boundary, PASS.
complexity: zero growth, rule(ii); base/head complexity-check rc2 outputs identical, pinned-base complexity-diff rc0 says no threshold changes. No baseline edit.
Fast lane receipts: `/var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/proof/fast/`; complexity proof: `/var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/proof/complexity/result.json`.

test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: None
farm_test_seconds: 12707.972
test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-1lad85si GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-1lad85si.CmntGkWk --base 011548c7b8cf3769d5b903ee11460f92e7f98afe --bead-json /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence`

Exact phase commands from the execution record:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

Independent retained-log read:
```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote/logs logs=609 logs_with_results=536
test_counts: PASS=168498 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 609 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+61 more)
diff_tests_executed: none (no diff-owned tests)
GATE_TEST_EVIDENCE_RESULT ok: the diff owns no test
```
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote/logs
diff_tests_executed: none (no diff-owned tests)
skip_justification: no test file, test body, skip condition or test fixture changed. Non-owned tier/platform/live-provider and explicit fixture guards remain inventoried. All 103 farm environment-absence selections were offered their computed native groups; all 14 local steps returned 0. Native non-owned skips remain inventoried. No failure is excused by load.
skip_inventory: full reason/site inventory at /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote/skip-inventory.json; native outcomes and commands at /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote/floor-topup.json.

floor_topup: complete; 14/14 exit 0. Remote admission released before the floor. No owned top-up required.
floor_load: {"threshold": 15, "waited_seconds": 600, "wait_timed_out": 1, "run_start_load": 31.73, "run_max_load": 30.52, "run_mean_load": 29.6, "run_readings": 7, "wait_first_load": 71.65, "wait_max_load": 71.65, "wait_mean_load": 54.6, "wait_readings": 21, "read_errors": 0}
latency_leg: measured on its isolated clear-probe lane; both named tests PASS, neither ran in integration-full. Full proof: /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote/latency-leg.json.
owned_topup: none
delta_gate: shadow/full; no narrowing (not-gate-pr).

Compact canonical execution record:
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote","gate_base":"011548c7b8cf3769d5b903ee11460f92e7f98afe","gate_head":"e885dc0ca4c238b6a0af92292ed79d648b63d197","admission":{"class":"remote","floor_gib":25.0,"free_gib":682.047492980957,"waited_seconds":0.002,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"011548c7b8cf3769d5b903ee11460f92e7f98afe","head":"e885dc0ca4c238b6a0af92292ed79d648b63d197","merge":"f612335cf2a36a21fbaff516e51754b4fefc6b70","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"f1e5178b1eb07d7861773a6f5497b01b12efd7a5bf06baa1ebfadae20828d63b"},"test_exec_bep":{"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":12707.972,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":62.104,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=45.13 load5=47.40 load15=23.39 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=45.13 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.29 44.16 22.95 13/994 41041"],"window":{"readings":8,"max_load1":"45.13","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44793}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":31.73,"run_max_load":30.52,"run_mean_load":29.6,"run_readings":7,"wait_first_load":71.65,"wait_max_load":71.65,"wait_mean_load":54.6,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":225518}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":168498,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed: none (no diff-owned tests)\nGATE_TEST_EVIDENCE_RESULT ok: the diff owns no test\n"}
```



Publication requirements: fetch origin/main and re-check the k8s entry immediately before opening the PR, and again before merge. If renewed, close as no-op citing the renewing commit. Merge by 2026-12-30, before the 2026-12-31 fleet-fatal date. MPR is the merge authority. Notify gascity/pm and mayor with the PR number on landing.

Full execution.json retained: 6244 lines; /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/proof/session/execution.json; SHA256 31bbd47c351b03af9cf0769ed50e0efac9cd5f972c0236e09ef41a2edbd7ad7a.
Full farm skip inventory retained: 4914 lines; /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/proof/session/farm-skip-inventory.json; SHA256 716bfd26e114ff097335e3b239cea8415eb6dae7ff8c59e3c255dc0f0b955c75.
Full native floor steps and outcomes retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/proof/session/floor-topup.json; SHA256 c69fa4d2b6adf2d3fa4453d1967cfb45a73ceccd043917fa5db6ca6a9870e2bb.
Full raw BEP manifest retained: 37 lines; /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/proof/raw-bep/manifest.json; SHA256 0a2a17d83645e5f8a2ef9f36a7caa7e6fbf88b1d7dead0b927f593e40b3e6eaa.

Additional execution fields:
```text
admission: {"class": "remote", "floor_gib": 25.0, "free_gib": 682.047492980957, "waited_seconds": 0.002, "cap": 2}
rbe_state: {"rc_marker_present": true, "kill_switch_absent": true, "cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
test_exec_bep: {"unit": {"results": 453, "remote_executed": 453, "cached_remotely": 0, "cached_locally": 0, "other_strategy": 0, "retried": 0, "window_ok": true}, "acceptance": {"results": 26, "remote_executed": 26, "cached_remotely": 0, "cached_locally": 0, "other_strategy": 0, "retried": 0, "window_ok": true}, "integration-packages": {"results": 98, "remote_executed": 98, "cached_remotely": 0, "cached_locally": 0, "other_strategy": 0, "retried": 0, "window_ok": true}, "integration-full": {"results": 17, "remote_executed": 17, "cached_remotely": 0, "cached_locally": 0, "other_strategy": 0, "retried": 0, "window_ok": true}, "integration-latency": {"results": 1, "remote_executed": 1, "cached_remotely": 0, "cached_locally": 0, "other_strategy": 0, "retried": 0, "window_ok": true}}
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 31.73
run_max_load: 30.52
run_mean_load: 29.6
run_readings: 7
fast_lane_load:
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1800 wait_timed_out=1 run_start_load=19.69 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=82.25 wait_max_load=82.25 wait_mean_load=44.65 wait_readings=61 read_errors=0
complexity: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1800 wait_timed_out=1 run_start_load=26.64 run_max_load=36.20 run_mean_load=36.20 run_readings=1 wait_first_load=20.37 wait_max_load=46.97 wait_mean_load=28.14 wait_readings=61 read_errors=0
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=55.49 run_max_load=108.90 run_mean_load=89.31 run_readings=47 wait_first_load=37.59 wait_max_load=90.04 wait_mean_load=66.75 wait_readings=61 read_errors=0
```


ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-1lad85si.CmntGkWk 011548c7b8cf3769d5b903ee11460f92e7f98afe e885dc0ca4c238b6a0af92292ed79d648b63d197 fork`; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; 6 LEAF jobs need a status. Full closure: `/var/tmp/gc-heavy-gate/runs/ga-1lad85si.ci-required/closure.txt`.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | Computed merged-workflow path filters; `/var/tmp/gc-heavy-gate/runs/ga-1lad85si.ci-required/closure.txt`. |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= with temporary GITHUB_OUTPUT; python3 .github/workflows/scripts/runner_policy.py exits 0. `/var/tmp/gc-heavy-gate/runs/ga-1lad85si.ci-required/proof/windows-reach-vet/result.json`; runner-policy.outputs resolves runner_windows=blacksmith-4vcpu-windows-2025. |
| windows-lane | LOCAL-PASS | Job's own Windows/Darwin build and test-compile commands, including tools/nogo, completed sequentially; rc0/state=complete. `/var/tmp/gc-heavy-gate/runs/ga-1lad85si.ci-required/proof/windows-lane/output.txt`; command definitions retained under `/var/tmp/gc-heavy-gate/runs/ga-1lad85si.ci-required/proof/windows-lane*.sh`. |
| pack-gate | NOT-TRIGGERED | Tool row: pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | Windows-only runner. Reach helper exits 0 and names internal/testutil/providerledger/ledger.go. GOOS=windows GOARCH=amd64 go vet ./internal/credentialprovider and the same with -tags=integration each exit 0; `/var/tmp/gc-heavy-gate/runs/ga-1lad85si.ci-required/proof/windows-reach-vet/result.json`. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Own GOOS=windows GOARCH=amd64 CGO_ENABLED=0 test-binary closure, 97 module dirs, reaches internal/testutil/providerledger/ledger.go. `/var/tmp/gc-heavy-gate/runs/ga-1lad85si.ci-required/proof/windows-reach-vet/windows-native-reach.json`; whole-module Windows compile/link proof is the completed windows-lane job. |

windows_reach: credential-provider-windows and windows-lane-test both reach internal/testutil/providerledger/ledger.go; each has its own computed closure above. Two Windows credential vet commands exit 0. Cross-compilation does not claim native test PASS.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner).
not_covered: none.
windows_lane_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=43.27 run_max_load=66.99 run_mean_load=54.95 run_readings=15 wait_first_load=28.88 wait_max_load=43.27 wait_mean_load=29.35 wait_readings=61 read_errors=0

Merge requires CI / required green on the PR head and each deferred job successful (or skipped only because its own path filter is false). This gate authorizes PR-open; MPR owns merge.

main_renewal_recheck: 2026-12-24T22:13:21.166894+00:00 origin/main@fc8d43e33b162a0c5646e7ea1f4d8150d45e1d85; ledger.go byte-identical to pinned base, so no superseding k8s renewal. Re-check again before landing.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-1lad85si.c3-evidence/evidence
