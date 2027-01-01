**Verdict:** **PASS**

# tmux startup deadline test determinism

- Deploy bead: ga-aalld27q; build: ga-5oxc8d4; review: ga-848xurru.
- Reviewed source: `2a7bae82f5645f8da636bfeda4c894d6f5c1446a`. Three commits for the same build bead; the builder branch is provenance only.
- Gated merge: `6d5d994684ecfb99ce3b7ee8b9868d7647be3802` on pinned base `5e6293d593182e961ec0dbf7657748b1d19b8956`.
- Deploy mode: remote; PR base: main; push remote: fork. No self-rebase or source change.
- Evaluated 2026-12-26T17:10:44.724263+00:00.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Review ga-848xurru passed the exact reviewed source and its complete three-commit range. |
| 2 | Acceptance criteria met | PASS | Expiration occurs inside the named readiness step; both siblings use the existing manually expiring context. Fifty fresh remote runs, 200 repetitions per run, produced 10,000 passes per changed test, zero failures or skips. No production code or new test target/file; fixed-sleep allowance decreases. Reviewed TDD red reproduction and sibling audit were checked. |
| 3 | Tests and required CI accounting | PASS | Full suite: 170081 PASS, 0 FAIL, 626 inventoried SKIP. Both owners pass by name. All five remote phases and the 14-step native floor completed. Supplemental Windows integration vet is an attributed pre-existing compile failure (ga-baur2a61); exact evidence and all six CI leaf jobs are accounted below. |
| 4 | No unresolved high findings | PASS | Review reports no blocking style or security findings; no unresolved HIGH finding in the live handoff. |
| 5 | Clean source and final branch | PASS | Source and merge checkouts were clean before creating this record. This is the only added file; publication requires a clean status after its gate-only commit. |
| 6 | Merge state and build | PASS | Clean merge at the pinned base. Remote `bazel build --config=remote-exec --noremote_local_fallback //...` returned 0, including nogo: 1,533 targets, 29,031 actions, 114.792 seconds. |
| 7 | Single feature theme | PASS | Exactly two net source files: two tmux deadline test bodies/comment and removal of their obsolete fixed-sleep census row. |

## Build and merge evidence

merge_state: clean (origin/main@5e6293d593182e961ec0dbf7657748b1d19b8956)
gate_base_kind: current-tip
merge_validation: gastownhall/gascity main has a live merge_queue rule; MPR owns the merge, checks the exact cleared head and requires CI on the merge result. Live rules retained in `/var/tmp/gc-heavy-gate/runs/ga-aalld27q.vYQf7W/proof/prepublish/main-rules.json`.
Build receipt: `/var/tmp/gc-heavy-gate/runs/ga-aalld27q.vYQf7W/build-result.txt`.
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc

## Suite evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=170081 FAIL=0 SKIP=626
diff_tests_executed:
  TestDoStartSession_TreatsDeadlineAfterPostReadyAsSuccessWhenSessionAlive PASS (integration-packages-da6b7c604850eba45dd3.log, unit-ce5f199695f6832daef7.log)
  TestDoStartSession_TreatsDeadlineAfterReadyAsSuccessWhenSessionAlive PASS (integration-packages-58b73dc186dd96d0f9b8.log, unit-4bcc997199c6a7426526.log)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote/logs
waiver_ref: none
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-only owned test)
heavy_mode: none
owned_topup: none (both owners already passed on the farm)
farm_test_seconds: 13868.988 (aggregate worker time)
test_exec_bep: all five phases remote, attempt 1, valid windows, zero cached results or retries; 596 fresh test-result events. See compact record.
rbe_state: worker-env tree and origin pin match; certificate valid, kill switch absent; full values in compact record.
latency_leg: complete, measured under a clear farm probe; both budget tests PASS.
floor_topup: complete; 14 steps returned 0; native skips retained and inventoried. Remote admission was released before the host floor.

The canonical launch was `gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-aalld27q.R1nFTT --base 5e6293d593182e961ec0dbf7657748b1d19b8956 --bead-json /var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence`, detached through gate-detached-run.sh. Actual phase commands and flags:

```text
# unit
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
bazel test --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote/unit.bep.json --keep_going //...
# acceptance
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
# integration-packages
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
# integration-full
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
# integration-latency
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

The canonical evidence reader was independently re-run with the launch's bead JSON and owned list; its complete output is `/var/tmp/gc-heavy-gate/runs/ga-aalld27q.vYQf7W/final-evidence-read.txt`. Focused repetition and base-skip probes below are additional evidence and do not replace this full-suite run.

## Acceptance and skip evidence

acceptance_repeat: 50/50 fresh remote runs PASS; -test.count=200 in every run; {"TestDoStartSession_TreatsDeadlineAfterPostReadyAsSuccessWhenSessionAlive": 10000, "TestDoStartSession_TreatsDeadlineAfterReadyAsSuccessWhenSessionAlive": 10000}; FAIL=0 SKIP=0. Raw stdout/stderr and BEP retained in /var/tmp/gc-heavy-gate/runs/ga-aalld27q.vYQf7W/proof/repeat

The original 1 ms race has a committed TDD reproduction and independent reviewer red/green evidence. The reviewed code now holds an untimed context until the ready hook or second post-ready dialog hook explicitly expires it. The remaining deadline-based retry-budget test uses a fake clock and is not this pattern. The fixed-sleep census row is removed because the file has no remaining sleep call.

skip_justification: unrelated opt-in/live journeys, platform guards, fixture limitations and missing host tools/services. Every remote environment-absence skip was selected for the required native floor; remaining non-owned native skips are inventoried. Neither owned test skipped. All 13 same-package skip sites read UNCHANGED. The only shared hunk is a four-line explanatory comment outside the changed test bodies; no shared helper changed. The pinned-base unit and integration probes reproduced all 15 same-package skip observations with identical reasons: pre-existing=15, new=0, reason-changed=0, diff-owned=0. AST sites and explanation are retained under `/var/tmp/gc-heavy-gate/runs/ga-aalld27q.vYQf7W/proof/prepublish`.

## Required CI jobs and supplemental attribution

ci_required_closure: ci_required_triggers.py on the pinned merged tree, base 5e6293d593182e961ec0dbf7657748b1d19b8956, source 2a7bae82f5645f8da636bfeda4c894d6f5c1446a, push remote fork; merged ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

| Job | Status | Command/result and retained evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit 0; runner-policy.out and runner-policy.log |
| changes | LOCAL-PASS | ci_required_triggers.py against the pinned merged workflow and merge-base diff; exit 0; closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential_provider filter: no match (closure.txt) |
| pack-gate | NOT-TRIGGERED | packs filter: no match (closure.txt) |
| windows-lane | LOCAL-FAIL | Exact CI Windows and Darwin build/test-compilation commands completed, followed by successful default-tag Windows tmux vet. The containing unit returned 1 only at the added Windows integration-tag vet, whose identical pinned-base failure is attributed to ga-baur2a61 under 3a, proof (d). Raw head and base outputs retained in proof/windows-lane and proof/base-windows-integration-vet. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner-policy.out selects blacksmith-4vcpu-windows-2025. Its separate Windows test-binary closure conservatively reaches internal/runtime/tmux/startup_test.go; common test source compiled in the Windows compile job. windows-native-closure.txt and windows-native-reach.txt. |

ci_required_accounting: the six rows above; the LOCAL-FAIL is attributed as specified below.
windows_reach: internal/runtime/tmux/startup_test.go (the separately computed native-Windows test-binary closure).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

failure_attribution: supplemental Windows integration tmux compile -> ga-baur2a61; clause 1: caller and helper UNCHANGED; clause 2: first-sighting tracker under gm-sf3238 after independent BASE-REF proof landed; clause 3(d): identical vet error at pinned base without this diff; clause 4: same package, proof=d, added_test_load=no, no new test target or test file; fixed-sleep count decreases. No waiver.

The CI job's own Windows and Darwin build/test-compilation commands completed, followed by successful default-tag Windows tmux vet. The containing unit then returned 1 at an additional `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet -tags=integration ./internal/runtime/tmux`. It is recorded as LOCAL-FAIL, not retried or presented as a zero exit. The exact same command returned 1 at the pinned base without this diff:

```text
vet: internal/runtime/tmux/contracts_integration_test.go:20:9: undefined: tmuxConformanceConfig
```

The caller is tagged integration and the unchanged helper definition is tagged integration && unix. Both AST sites are UNCHANGED. This supplemental profile is not a command of the CI Windows/Darwin compile job. Tracker ga-baur2a61 is an unassigned condition record; it was created only after the independent BASE-REF proof landed, satisfying the documented first-sighting rule (gm-sf3238). Same-package attribution uses measured proof (d); there is no production change, new test file, new test target or census increase. This is ordinary four-clause attribution, not a waiver. Mayor was notified before PASS (msg gcg-48197633, recipient and subject peek-verified).

Native Windows execution still belongs to PR CI. This PASS permits opening the PR; MPR must require CI / required and the deferred native Windows job to be green on the PR head before merging.

## Policy, drift and load evidence

policy_lane: PASS — make lint with NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback.
drift_lane: PASS — make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec --noremote_local_fallback, then git diff --exit-code returned 0.
format_lane: PASS — pinned golangci-lint 2.14.0, resolved 2.14.0, no mismatch.
known_red_precheck: proceed, nothing known-red; check-routed-test-rows passed. Stale tracker ga-1ptv4jey was reported by the precheck, not treated as a blocker.

```text
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=58.94 run_max_load=99.27 run_mean_load=74.02 run_readings=24 wait_first_load=77.82 wait_max_load=90.24 wait_mean_load=65.93 wait_readings=61 read_errors=0
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=46.90 run_max_load=47.95 run_mean_load=47.67 run_readings=2 wait_first_load=102.66 wait_max_load=102.66 wait_mean_load=71.29 wait_readings=61 read_errors=0
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=39.50 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=47.15 wait_max_load=57.47 wait_mean_load=45.37 wait_readings=61 read_errors=0
suite: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=41.31 run_max_load=92.05 run_mean_load=67.46 run_readings=66 wait_first_load=41.31 wait_max_load=41.31 wait_mean_load=41.31 wait_readings=1 read_errors=0
repeat: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=66.62 run_max_load=65.89 run_mean_load=58.25 run_readings=13 wait_first_load=48.76 wait_max_load=80.07 wait_mean_load=66.64 wait_readings=61 read_errors=0
base-skips: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=74.36 run_max_load=74.67 run_mean_load=74.67 run_readings=1 wait_first_load=54.82 wait_max_load=101.94 wait_mean_load=80.79 wait_readings=61 read_errors=0
cross-compile: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=55.21 run_max_load=95.60 run_mean_load=77.03 run_readings=17 wait_first_load=70.30 wait_max_load=92.25 wait_mean_load=67.23 wait_readings=61 read_errors=0
base-windows-integration: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=87.29 run_max_load=92.45 run_mean_load=92.45 run_readings=1 wait_first_load=109.23 wait_max_load=109.23 wait_mean_load=94.89 wait_readings=61 read_errors=0
```

Floor load: `{"read_errors": 0, "run_max_load": 64.24, "run_mean_load": 56.94, "run_readings": 10, "run_start_load": 62.29, "threshold": 15, "wait_first_load": 76.74, "wait_max_load": 79.64, "wait_mean_load": 72.37, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 601}`.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote","gate_base":"5e6293d593182e961ec0dbf7657748b1d19b8956","gate_head":"2a7bae82f5645f8da636bfeda4c894d6f5c1446a","admission":{"class":"remote","floor_gib":25.0,"free_gib":263.39608001708984,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"5e6293d593182e961ec0dbf7657748b1d19b8956","head":"2a7bae82f5645f8da636bfeda4c894d6f5c1446a","merge":"6d5d994684ecfb99ce3b7ee8b9868d7647be3802","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"19808e762a121abefd75f7bc96f77f47337ac3420d7aebd398911420ee3b38c7"},"test_exec_bep":{"unit":{"results":454,"remote_executed":454,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13868.988,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":69.094,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=75.19 load5=81.12 load15=39.22 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=30s load1=45.56 load5=73.36 load15=37.97 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=45.56 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.86 67.91 37.10 10/1019 40802"],"window":{"readings":5,"max_load1":"45.56","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44792}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":601,"wait_timed_out":1,"run_start_load":62.29,"run_max_load":64.24,"run_mean_load":56.94,"run_readings":10,"wait_first_load":76.74,"wait_max_load":79.64,"wait_mean_load":72.37,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":507,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":610,"bytes":222078}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":170081,"FAIL":0,"SKIP":626},"diff_tests_executed":"diff_tests_executed:\n  TestDoStartSession_TreatsDeadlineAfterPostReadyAsSuccessWhenSessionAlive PASS (integration-packages-da6b7c604850eba45dd3.log, unit-ce5f199695f6832daef7.log)\n  TestDoStartSession_TreatsDeadlineAfterReadyAsSuccessWhenSessionAlive PASS (integration-packages-58b73dc186dd96d0f9b8.log, unit-4bcc997199c6a7426526.log)\nGATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name\n"}
```

## Retained proof

Full execution.json retained: 6213 lines; /var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/execution.json; SHA256 609aea93991300a6eb4888592371afb230b86c82a6c13df1ba4ae5b270c2c73c.
Full remote skip inventory retained: 4882 lines; /var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote/skip-inventory.json; SHA256 e998f440c7ccc661cc7ff4fd8a4ea5cfe82dac6c4406576943b1ab5fad4d7309.
Full native floor skip inventory retained: 601 lines; /var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote/native-skip-inventory.json; SHA256 e2033510615c8e4f4737f5c8c0cb7fe1a31d878196232083180b16d366ec6501.
Full floor step details retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence/remote/floor-topup.json; SHA256 736f8866f5208abe9f59e34b1d7b39591f7e1736623b977c24e0a7a6309728ad.
Full repeat raw results retained: 60155 lines; /var/tmp/gc-heavy-gate/runs/ga-aalld27q.vYQf7W/proof/repeat/stdout.log; SHA256 728cc5ce60fb0728fbd3a94f4ebdd23a3dd4f90c59ad7939e118c1b51d6348ed.
Full repeat BEP retained: 124 lines; /var/tmp/gc-heavy-gate/runs/ga-aalld27q.vYQf7W/proof/repeat/bep.json; SHA256 873ac70b7e72394580753de50d7cd67a35419ed78d82e03238b4fb43e72d7352.
Full same-package skip proof retained: 16 lines; /var/tmp/gc-heavy-gate/runs/ga-aalld27q.vYQf7W/proof/base-skips/comparison.txt; SHA256 5ad88b326b1c7282d71a5f723246ffb3e6ace9e68d71cbaeadf41fc637eb0d10.
Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-aalld27q.ci-required/closure.txt; SHA256 daaba6c2375c26b1b2dc8de27ea221beac0f97bb8080257a24cf3da0d26d8022.
Full Windows native reach retained: 117 lines; /var/tmp/gc-heavy-gate/runs/ga-aalld27q.ci-required/windows-native-closure.txt; SHA256 f61524ed6515d07273b87fa57bf45e355713893159c55ffcff4ad4914640801c.
Full supplemental head failure retained: 534 lines; /var/tmp/gc-heavy-gate/runs/ga-aalld27q.ci-required/proof/windows-lane/output.txt; SHA256 82383e19f6a3861737f0a2d47ad7588625d9132093e693c831a9fe807ac6fdd9.
Full supplemental base reproduction retained: 14 lines; /var/tmp/gc-heavy-gate/runs/ga-aalld27q.ci-required/proof/base-windows-integration-vet/output.txt; SHA256 098ad3c6b04d9149e17a1a425b4a3238cae0a243b2773b8882aafdf9899706d0.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-aalld27q.c3-evidence/evidence
