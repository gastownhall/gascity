# Release gate: Claude Code dialog footer recognition

**Verdict:** **PASS**

- Deploy bead: ga-bbw9v3bh; review: ga-0etc5rkm (PASS, exact reviewed source).
- Reviewed source: `dec94aa95b5d943ca5e4d34af3798aa837b144f5`; all 12 reviewed commits, one tmux dialog theme.
- Validation base: `origin/main@855bfe3943f192a978ced80163142fbc3f5c0012`.
- Tested merge commit: `3eb6bd949ecff12033a779176eca6211a2230265`; tree: `20b74a9dbf9d4b2f8a7ef1f509834951aac8f386`.
- Independent evidence checked: 2026-12-29T14:29:48.063965+00:00.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-0etc5rkm names the exact resolved reviewed source; no carryover or reviewer-added commit. |
| 2 | Acceptance criteria | PASS | All 13 changed tests pass, covering reordered/lower-case/wrapped/clipped footers, plan approval, question focus, and refusal to type. Issue closure, co-author and exact 18-column limit occur once in the prepared PR body; published-body verification follows PR creation. |
| 3 | Tests and required CI accounting | PASS | Full canonical suite: 176285 PASS, 0 FAIL, 629 SKIP; every owned test passes by name. All six CI leaves accounted below; baseline checks establish unchanged non-owned skips. |
| 4 | No unresolved high findings | PASS | Latest review: no blocker or major; narrow-pane minors are explicit known limits. |
| 5 | Clean feature source | PASS | Assigned checkout and pinned merge validation checkout clean before this gate record. Publication adds only this record. |
| 6 | Merge state and build/vet | PASS | Clean merge onto the pinned base; `bazel build --config=remote-exec --noremote_local_fallback //...` returned 0, including nogo/vet. |
| 7 | Single theme | PASS | 38 paths: tmux dialog parsing/input guards, capture fixtures, tests and their test manifest. Same-theme lineage: ga-7ggsiu0r, ga-31sfnlph, ga-23n0hisk, ga-767twfru. |

merge_state: clean (origin/main@855bfe3943f192a978ced80163142fbc3f5c0012)
gate_base_kind: current-tip
merge_validation: GitHub merge queue tests the merged result; MPR owns merge authority and exact-head clearance.

## Test evidence

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-bbw9v3bh.b6K0eBoN --base 855bfe3943f192a978ced80163142fbc3f5c0012 --bead-json /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence (exit 0).
test_cmd_scope: full-suite
test_counts: PASS=176285 FAIL=0 SKIP=629 (top-level results summed per job; subtests excluded).
test_exec_mode: remote-exec
test_exec_bep: five phases, 594 results, all remote; zero cached-local/cached-remote/other-strategy/retried results; all start windows valid.
rbe_state: enabled, certificate valid to 2027-01-09; worker-env tree matches origin/main; exact receipt in compact execution record.
fallback_reason: none
admission: remote, floor25GiB, cap2, waited0.001s; remote slot released before native floor.
farm_test_seconds: 13773.86
latency_leg: both listed tests PASS under a clear farm probe; integration main leg excludes them.
owned_topup: none
floor_topup: all14 steps exit0, including beadstest, native environment top-ups, Darwin compile and runner self-tests.
heavy_mode: none (classifier verified); split-strict: not-required by actual workflow path plan.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence/remote/logs
waiver_ref: none
failure_attribution: none (no failed head test).
policy_lane: make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback' — exit0.
drift_lane: make bazel-sync then git diff --exit-code — exit0, isolated fresh committed view.
format_lane: pinned changed-file formatter — exit0, version2.14.0, mismatch=false.
ci_lane_run: n/a (no CI-config change).
platform_lane_log: n/a (no Windows-tagged owned test).

test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

diff_tests_executed:
  TestApprovalOptionKey_ChoosesByLabel PASS (integration-packages-15c091b746137e5c2921.log, unit-ce5f199695f6832daef7.log)
  TestNudgeNowRefusesClaudeDialogsWithReworkedFooters PASS (integration-packages-5a078b24388ef3c79748.log, unit-1b40e3715df64fabc53e.log)
  TestParseApprovalPrompt_ClaudeCodeFixtures PASS (integration-packages-15c091b746137e5c2921.log, unit-ce5f199695f6832daef7.log)
  TestParseApprovalPrompt_ClippedRequestIsDenyOnly PASS (integration-packages-5a078b24388ef3c79748.log, unit-1b40e3715df64fabc53e.log)
  TestParseApprovalPrompt_RequestIDStableAcrossPaneWidths PASS (integration-packages-58b73dc186dd96d0f9b8.log, unit-e1cabf64a76b7ee10cda.log)
  TestParseApprovalPrompt_WrappedFooter PASS (integration-packages-f1416b63f1c12109ea7e.log, unit-4bcc997199c6a7426526.log)
  TestParseQuestionDialog_Fixtures PASS (integration-packages-15c091b746137e5c2921.log, unit-ce5f199695f6832daef7.log)
  TestParseUnrecognizedDialog_LeavesConfirmDialogUnderAQuotedClippedRow PASS (integration-packages-f1416b63f1c12109ea7e.log, unit-4bcc997199c6a7426526.log)
  TestParseUnrecognizedDialog_LeavesConfirmDialogUnderATaskList PASS (integration-packages-da6b7c604850eba45dd3.log, unit-17bc9a08b1b88a1c7bbf.log)
  TestParseUnrecognizedDialog_LeavesWrappedConfirmFooter PASS (integration-packages-58b73dc186dd96d0f9b8.log, unit-e1cabf64a76b7ee10cda.log)
  TestParseUnrecognizedDialog_ReportsClippedConfirmDialog PASS (integration-packages-05b31262d3f28102a4a3.log, unit-ef2749222a71266756ae.log)
  TestPendingRejectsNonDialogPanes PASS (integration-packages-f1416b63f1c12109ea7e.log, unit-4bcc997199c6a7426526.log)
  TestRespondRefusesQuestionPagesAKeyDoesNotAnswer PASS (integration-packages-5a078b24388ef3c79748.log, unit-1b40e3715df64fabc53e.log)
GATE_TEST_EVIDENCE_RESULT ok: 13 diff-owned tests verified by name

## Non-owned skips

skip_justification: platform/opt-in/live-provider/fixture gates only; no owned skip or failure. All skip sites are unchanged. Shared-hunk reach was computed from41 package test-binary import closures: remote476 and native61 skip records in reach were measured at the pinned base, under each original phase/environment, and all matched. Other packages have no shared/helper-hunk reach; their unchanged skip guards are retained in the audits.

comparison-integration-packages.txt: COMPARE-SUMMARY head_skips=107 judged=107 pre-existing=107 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
comparison-native-0.txt: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
comparison-native-1.txt: COMPARE-SUMMARY head_skips=21 judged=21 pre-existing=21 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
comparison-native-2.txt: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
comparison-unit.txt: COMPARE-SUMMARY head_skips=369 judged=369 pre-existing=369 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a14)

Baseline setup refusal (0755 evidence directory) executed no tests and is retained under proof/base-skips. The completed measurement used new proof/base-skips-3 and0700 evidence directories; no suite retry or waiver.

## Required CI leaves

ci_required_closure: ci_required_triggers.py on pinned merged workflow; blob 3e3d862bca69271ddf02df0848da25899b5a3293; six LEAF jobs.

ci_required_accounting: runner-policy | LOCAL-PASS | /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.ci-required-2/runner-policy.log
ci_required_accounting: changes | LOCAL-PASS | /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.ci-required-2/closure.txt
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
ci_required_accounting: pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
ci_required_accounting: windows-lane | LOCAL-PASS | /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.ci-required-2/proof/windows-lane/output.txt
ci_required_accounting: windows-lane-test | DEFERRED-TO-PR-CI | non-linux-runner
windows_reach: windows-lane-test own import closure includes the changed tmux package; default and integration Windows vet commands both exit0. Credential-provider job is NOT-TRIGGERED.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.
Merge only after CI / required and the deferred native Windows job pass on the current PR head.

Windows/macOS job: GOOS=windows go build ./...; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; the same build/test commands for tools/nogo/analyzers; GOOS=darwin go build ./... plus compile-only tests — exit0.
Reached Windows vet: CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet, default and integration tags, over the native job's package allowlist plus herdr — both exit0.

## Load measurements

format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1805 wait_timed_out=1 run_start_load=60.37 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=71.81 wait_max_load=73.93 wait_mean_load=59.47 wait_readings=61 read_errors=0
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1804 wait_timed_out=1 run_start_load=60.71 run_max_load=60.98 run_mean_load=59.17 run_readings=2 wait_first_load=80.63 wait_max_load=80.75 wait_mean_load=60.51 wait_readings=62 read_errors=0 prewait_s=1804
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1804 wait_timed_out=1 run_start_load=55.57 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=80.63 wait_max_load=80.75 wait_mean_load=60.47 wait_readings=62 read_errors=0 prewait_s=1804
load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load=52.45 run_max_load=113.48 run_mean_load=93.60 run_readings=83 (canonical outer measurement; native floor separately below).
floor_topup.load: {"read_errors": 0, "run_max_load": 113.48, "run_mean_load": 104.22, "run_readings": 26, "run_start_load": 91.57, "threshold": 15, "wait_first_load": 88.43, "wait_max_load": 108.08, "wait_mean_load": 97.89, "wait_readings": 19, "wait_timed_out": 1, "waited_seconds": 626}
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1803 wait_timed_out=1 run_start_load=109.49 run_max_load=119.12 run_mean_load=108.18 run_readings=25 wait_first_load=70.13 wait_max_load=109.49 wait_mean_load=92.72 wait_readings=62 read_errors=0 prewait_s=1803
windows-reach-vet: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1803 wait_timed_out=1 run_start_load=107.20 run_max_load=102.59 run_mean_load=97.55 run_readings=4 wait_first_load=69.95 wait_max_load=108.42 wait_mean_load=92.70 wait_readings=62 read_errors=0 prewait_s=1803
baseline: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1804 wait_timed_out=1 run_start_load=82.18 run_max_load=93.40 run_mean_load=89.10 run_readings=15 wait_first_load=69.95 wait_max_load=108.42 wait_mean_load=92.30 wait_readings=62 read_errors=0 prewait_s=1804

## Retained evidence

Full execution.json retained: 6236 lines; /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence/execution.json; SHA256 cb8df802aa45438e7a1de5ba00a1066e6af35338a700d75b096aa8f023c3a052.

Full raw per-test evidence retained: 19 lines; /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/proof/independent/suite-final-independent-by-name.txt; SHA256 6437b06bc473810da30588698710d5612332b7b66cce140fb3b89934caf7db83.

Full source and fast-lane audits retained: 49 lines; /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/proof/independent/independent-fast-audit.json; SHA256 e05ffaf457dec8dc146548eb5cc7a822ec2da20776423bc45242aa24971941a7.

Full remote skip inventory retained: 4906 lines; /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence/remote/skip-inventory.json; SHA256 d2a551495732b8bbfdd95c176712022271de23589d1fb9cf156153a47ae68e87.

Full native skip inventory retained: 594 lines; /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/proof/independent/native-skip-inventory.json; SHA256 9514849c95399d6204b0252d79846a932f918a8ddda07eb9cc236868d621b605.

Full skip-site proof retained: 953 lines; /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/proof/independent/skip-sites-audit.txt; SHA256 15e8665198fe79b4d265e258538b5f6ab59618be4062edab9fa4d6929747555f.

Full native skip-site proof retained: 47 lines; /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/proof/independent/native-skip-sites-audit.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.

Full import closure proof retained: 2524 lines; /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/proof/independent/skip-import-closures.json; SHA256 fbc7e04bc2f2025477c782bba7b531cc250500bfb62ce888362e397b53b7874c.

Full baseline receipt retained: 207 lines; /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/proof/base-skips-3/receipt.json; SHA256 f3e0b4e388889b4bb23e11d6714897ef92da4496e0f0bf65576911040ff03899.

Full CI accounting retained: 53 lines; /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/proof/independent/ci-accounting-independent.json; SHA256 f6c14da6cac71a465fd8835ea5534ddfef2a19ac6e8077152bbb619502ae2055.


## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence/remote","gate_base":"855bfe3943f192a978ced80163142fbc3f5c0012","gate_head":"dec94aa95b5d943ca5e4d34af3798aa837b144f5","admission":{"class":"remote","floor_gib":25.0,"free_gib":64.04894638061523,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"855bfe3943f192a978ced80163142fbc3f5c0012","head":"dec94aa95b5d943ca5e4d34af3798aa837b144f5","merge":"3eb6bd949ecff12033a779176eca6211a2230265","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"7f90574fbd6b5194eeeaae06118e047a3bde9adc334d090c5659ff96afcd96e7"},"test_exec_bep":{"unit":{"results":454,"remote_executed":454,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13773.86,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":78.113,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=47.52 load5=52.10 load15=28.84 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=9 max_load1=47.52 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 34.38 48.63 28.31 8/966 43508"],"window":{"readings":9,"max_load1":"47.52","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":45025}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":626,"wait_timed_out":1,"run_start_load":91.57,"run_max_load":113.48,"run_mean_load":104.22,"run_readings":26,"wait_first_load":88.43,"wait_max_load":108.08,"wait_mean_load":97.89,"wait_readings":19,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":510,"environment-absence":103},"top_level_counts_by_reason_class":{"other":253,"environment-absence":56},"tests":{"elided_array":{"items":613,"bytes":224995}}},"test_cmd":{"elided_array":{"items":5,"bytes":2109}},"test_counts":{"PASS":176285,"FAIL":0,"SKIP":629},"diff_tests_executed":"diff_tests_executed:\n  TestApprovalOptionKey_ChoosesByLabel PASS (integration-packages-15c091b746137e5c2921.log, unit-ce5f199695f6832daef7.log)\n  TestNudgeNowRefusesClaudeDialogsWithReworkedFooters PASS (integration-packages-5a078b24388ef3c79748.log, unit-1b40e3715df64fabc53e.log)\n  TestParseApprovalPrompt_ClaudeCodeFixtures PASS (integration-packages-15c091b746137e5c2921.log, unit-ce5f199695f6832daef7.log)\n  TestParseApprovalPrompt_ClippedRequestIsDenyOnly PASS (integration-packages-5a078b24388ef3c79748.log, unit-1b40e3715df64fabc53e.log)\n  TestParseApprovalPrompt_RequestIDStableAcrossPaneWidths PASS (integration-packages-58b73dc186dd96d0f9b8.log, unit-e1cabf64a76b7ee10cda.log)\n  TestParseApprovalPrompt_WrappedFooter PASS (integration-packages-f1416b63f1c12109ea7e.log, unit-4bcc997199c6a7426526.log)\n  TestParseQuestionDialog_Fixtures PASS (integration-packages-15c091b746137e5c2921.log, unit-ce5f199695f6832daef7.log)\n  TestParseUnrecognizedDialog_LeavesConfirmDialogUnderAQuotedClippedRow PASS (integration-packages-f1416b63f1c12109ea7e.log, unit-4bcc997199c6a7426526.log)\n  TestParseUnrecognizedDialog_LeavesConfirmDialogUnderATaskList PASS (integration-packages-da6b7c604850eba45dd3.log, unit-17bc9a08b1b88a1c7bbf.log)\n  TestParseUnrecognizedDialog_LeavesWrappedConfirmFooter PASS (integration-packages-58b73dc186dd96d0f9b8.log, unit-e1cabf64a76b7ee10cda.log)\n  TestParseUnrecognizedDialog_ReportsClippedConfirmDialog PASS (integration-packages-05b31262d3f28102a4a3.log, unit-ef2749222a71266756ae.log)\n  TestPendingRejectsNonDialogPanes PASS (integration-packages-f1416b63f1c12109ea7e.log, unit-4bcc997199c6a7426526.log)\n  TestRespondRefusesQuestionPagesAKeyDoesNotAnswer PASS (integration-packages-5a078b24388ef3c79748.log, unit-1b40e3715df64fabc53e.log)\nGATE_TEST_EVIDENCE_RESULT ok: 13 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-bbw9v3bh.c3-evidence-2/evidence
