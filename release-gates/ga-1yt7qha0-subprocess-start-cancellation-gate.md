# Subprocess startup cancellation release gate

**Verdict:** **PASS**

Evaluated 2026-12-11T08:49:14.015504+00:00. Deploy ga-1yt7qha0; build ga-q8m0x6; review ga-9nu33bcb.
Reviewed source: bef5c8a2747986887dcf01f8875ca510504a5de7 (resolved by git). Isolated branch: deploy/ga-1yt7qha0-gate.
Tested merge: bf9cb437a36899a12623224d74d73355ebab5681; tree e82f5967f3d4fd0e9faf6e1cdb25e5764acf9919; gate_base f96e0118057220dde080ae993b618faaa2df35b9.
Publication main observed later: f96e0118057220dde080ae993b618faaa2df35b9. No rebase or source change.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-9nu33bcb approves the exact source. Reviewer-added test verified below. |
| 2 | Acceptance met | PASS | Short map guard/per-name reservation, cancellation cleanup, bounded reap, one winner, Stop wait and caller audit checked against code and 14 owned tests. Independent whole-package race check passes. |
| 3 | Tests and required lanes | PASS | Canonical five-phase full suite plus native floor, fast lane, skip proof and six CI leaf accounts. No failed or skipped owned test; no waiver. |
| 4 | No unresolved HIGH findings | PASS | Review verdict pass; security findings none. Minor timers/weak probes remain nonblocking follow-up ga-a0xnvi41. |
| 5 | Branch clean | PASS | Empty assigned-tree and merge-scratch git status verified at 2026-12-11T08:46:24.769660+00:00, before this record. Publication requires a clean post-commit check. |
| 6 | Merge state and build/vet | PASS | merge_state: clean (origin/main@f96e01180572). Materialized merge passed remote Bazel build/nogo,1531 targets,rc0. |
| 7 | Single feature theme | PASS | Four source files, +899/-49, all subprocess startup lifecycle; REQUIREMENTS and BUILD updates accompany implementation/tests. |

gate_base_kind: current-tip
merge_validation: tested clean merge here; live main rules verified merge_queue SQUASH/ALLGREEN, up to4 entries built, with required checks on the merge group. MPR owns merge-time conflicts and exact-head clearance; the gate authorizes PR opening only.
reviewer_tests_verified: 109daf6a39d890f3900fcb1cdf7ef4e8083b49f3 -> bef5c8a2747986887dcf01f8875ca510504a5de7 files=internal/runtime/subprocess/start_ctx_unix_test.go. reviewer-added-tests.sh check --bead ga-q8m0x6 returned the exact list.
Ancestry scope: accepted deploy and confirmed build IDs ga-1yt7qha0/ga-q8m0x6; no cascade or stack. An initial deploy-ID-only call correctly refused build citations; the linked build ID was added under the guard contract.
Criterion6 command: bazel build --config=remote-exec --noremote_local_fallback //... -> rc0,287.819s; detached, gate-step-run.py and isolated-test-run.sh. Farm no-wait path, no invented host-load sample.
format_lane: run-pinned-lint.sh -- make fmt-check -> rc0; golangci-lint pin=resolved=2.14.0.
policy_lane: make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix' -> rc0; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary -> rc0.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code -> rc0.
Each fast/CI lane ran through fresh-tree-run.sh and gate-base.sh run; none wrote the suite tree.
known_red_precheck: proceed nothing-known-red, check-routed-test-rows green; stale tracker ga-1ptv4jey noted, not closed here.
heavy_mode: none. Evidence tooling regime commit: 78262de08f5789f09fe61bd14f213466853dc0b0.

## Acceptance and race

Requirement1's other-name progress is covered by TestStartBlockedInProcessCreationDoesNotBlockOtherCalls and TestStartOfAnotherNameIsNotQueuedBehindBlockedStart. Requirement2's boundary cleanup is covered by the six boundary tests, including the reviewer-added staged-file assertion. Production uses ShellSessionCommand, with no exec.CommandContext call. Requirement4's bounded failure reap and typed not-confirmed-dead error are covered by the two reap tests; requirements5/6 by the one-winner, commit-check and Stop tests. Provider/Start comments and RUNTIME-CONTRACT-025 describe the new invariant. The callers' error paths were re-read on the merge tree; the PR carries the required audit table and Refs #7170. No post-merge criterion.

Independent acceptance-only command: bazel test --config=remote-exec --config=ci --noremote_local_fallback --nocache_test_results --@rules_go//go/config:race --norun_validations --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all //internal/runtime/subprocess:subprocess_test -> rc0,52.027s;121 PASS/0 FAIL/2 fixture SKIPs; all 14 owned names PASS. No DATA RACE marker. This is extra affected-package evidence, never the criterion3 suite. Validations are disabled only for race-mode analyzer compatibility; normal build/policy/full-suite keep nogo.
The first race launcher was stopped during load wait before the command or any test ran; its fresh view lacked explicit farm provisioning. Corrected launcher provisions the fresh view first. The reader initially refused rules_go's SYN0x16 prefixes; the same raw log was decoded exactly as gate-rbe-evidence.py does. Raw and decoded hashes retained; no source test rerun.

## Test evidence

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 ISOLATED_TEST_BEAD=ga-1yt7qha0 gate-criterion3.sh --repo /var/tmp/gc-merge-ga-1yt7qha0.uWwUcmVV --base f96e0118057220dde080ae993b618faaa2df35b9 --bead-json /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/evidence

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

test_cmd_scope: full-suite
test_exec_mode: remote-exec; fallback_reason: none.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/evidence/remote/logs
ci_lane_run: n/a (no CI-configuration diff).
platform_lane_log: n/a (no Windows-tagged owned test).
waiver_ref: none; failure_attribution: none.

Independent lane-aware reread of all 605 kept main logs:

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/evidence/remote/logs logs=605 logs_with_results=534
test_counts: PASS=166690 FAIL=0 SKIP=627
  (top-level result lines, column 0, summed over the 605 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+59 more)
diff_tests_executed:
  TestConcurrentStartsOfOneNameHaveOneWinner PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStartBlockedInProcessCreationDoesNotBlockOtherCalls PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStartCanceledAfterProcessCreationKillsProcess PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStartCanceledBeforeProcessCreationClosesDevNull PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStartCanceledBeforeStagingLeaksNothing PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStartCanceledBeforeStagingStagesNothing PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStartCanceledBetweenMetadataAndSocketClearsSidecar PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStartCanceledBetweenSocketAndCommitLeavesNoSession PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStartCanceledWithUnreapableProcessReportsNotConfirmedDead PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStartCommitRechecksNameUnderMapGuard PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStartFailureBranchWaitIsBounded PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStartOfAnotherNameIsNotQueuedBehindBlockedStart PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStopAfterInFlightStartFailsIsNoOp PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
  TestStopWaitsForInFlightStartOfSameName PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
GATE_TEST_EVIDENCE_RESULT ok: 14 diff-owned tests verified by name
```

All five BEP predicates: remote-only, uncached,attempt1,window_ok=true,errors=[] (451/25/97/17/1 results). Latency measured under clear probe,attempt1,both registered tests PASS; waited10s,window8 readings,max_load1=49.98,threshold50,over_threshold0. Split-strict not-required by the plan: none of 17 storage globs touched.
floor_topup: complete,all 14 steps rc0,including environment-absence top-ups,beadstest,Darwin compile and runner self-tests. Source uses native pinned Dolt infrastructure; no testcontainers module found. Wrapper verified test bd1.4.0; fleet PATH bd unchanged. Gascity is the wrapper's documented pass-through case; suite ran on the pristine materialized merge, with session identity removed by detachment.
load_threshold:15; load_waited_seconds:0; load_wait_timed_out:0; run_start_load:12.45; run_max_load:17.37; run_mean_load:15.31; run_readings:7 (native floor scope). Full formatter wait0,start10.30/max12.77/mean11.44/readings7. CI cross wait0,start13.99/max18.81/mean16.35/readings7. Runner-policy wait31,start14.42,short-command readings0/max+mean NA. Race wait240,start14.79/max14.03/mean13.86/readings4. Recorded telemetry gaps0; remote phases have their own BEP/probe windows.

skip_justification: All 14 owned tests PASS without owned SKIP. All 318 mapped reason/caller sites are UNCHANGED on the actual tested merge against the unchanged pinned base. The full raw audit includes685 SKIP rows (including indented subtests); canonical column0 count remains627. No reasonless skip. The only changed test-helper file is the new private subprocess test file, which is not compiled into other packages' production imports. The two not-owned subprocess fixture guards were independently reproduced with identical reasons on the untouched base in unit,integration and race modes (each 2/2). Other skips are unchanged lane/OS/explicit opt-in guards or recorded environment prerequisites, evaluated before the changed Start behavior; native environment-absence top-ups ran. The FencedInput guard, for example, skips before calling Start when the fixed fixture cannot fence input. Full inventory/sites and baseline receipts are retained, not pasted here.
The first site audit used the reviewed source head and could not read6 sites in a test file main added after that source's base. It was a reader-input gap, not a test failure. The audit was repeated on the actual tested merge with the same pinned base, all 318 sites UNCHANGED; the14 owned names are identical on both diffs. Original reader output retained. One earlier gate-base pin invocation was a setup-only usage error before any build/test; corrected to gate-base sha. No test failure was retried or attributed.

## CI-required closure

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-ga-1yt7qha0.uWwUcmVV f96e0118057220dde080ae993b618faaa2df35b9 bef5c8a2747986887dcf01f8875ca510504a5de7 fork -> rc0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293;6 LEAF jobs plus Check aggregator. Runner expressions traced to runner-policy output.
ci_required_accounting:

```text
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py; rc0 | /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/ci-policy-output.txt
changes | LOCAL-PASS | ci_required_triggers.py; rc0, all three path filters no match | /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/ci-required-closure.txt
credential-provider-windows | NOT-TRIGGERED | needs.changes.outputs.credential_provider == 'true' is false (tool row) | /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/ci-required-closure.txt
pack-gate | NOT-TRIGGERED | needs.changes.outputs.packs == 'true' is false (tool row) | /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/ci-required-closure.txt
windows-lane | LOCAL-PASS | Exact Windows build/test-link, nogo analyzer build/test-link and Darwin build/test-link commands; Go1.27.4; rc0 | /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/ci-cross-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; own native test-binary compile closure reach none | /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/native-windows-reach.json
```

windows_reach: credential-provider-windows none (official helper rc0); windows-lane-test none (GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go list -mod=readonly -test -deps -json over both native allowlists plus herdr;762 objects,actual default-tag test-binary compile closure). Cross-compile rc0 is not native Windows/macOS test execution.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.
Merge requires CI / required green on the PR head and the deferred native Windows job success (or its own false path filter); merge authority owns CI monitoring and merge.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/evidence/remote","gate_base":"f96e0118057220dde080ae993b618faaa2df35b9","gate_head":"bef5c8a2747986887dcf01f8875ca510504a5de7","admission":{"class":"remote","floor_gib":25.0,"free_gib":54.31742477416992,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"f96e0118057220dde080ae993b618faaa2df35b9","head":"bef5c8a2747986887dcf01f8875ca510504a5de7","merge":"bf9cb437a36899a12623224d74d73355ebab5681","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"735ba06f0e74842bfd670c4e3f97f664a0e5d8b8e5586385acc710e3712a51e1"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":12626.765,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":76.107,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=59.06 load5=50.56 load15=26.08 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=49.98 load5=48.89 load15=25.80 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=49.98 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 37.36 46.08 25.37 8/946 40648"],"window":{"readings":8,"max_load1":"49.98","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44131}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":12.45,"run_max_load":17.37,"run_mean_load":15.31,"run_readings":7,"wait_first_load":12.45,"wait_max_load":12.45,"wait_mean_load":12.45,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":101},"top_level_counts_by_reason_class":{"other":252,"environment-absence":54},"tests":{"elided_array":{"items":612,"bytes":225014}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":166690,"FAIL":0,"SKIP":627},"diff_tests_executed":"diff_tests_executed:\n  TestConcurrentStartsOfOneNameHaveOneWinner PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStartBlockedInProcessCreationDoesNotBlockOtherCalls PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStartCanceledAfterProcessCreationKillsProcess PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStartCanceledBeforeProcessCreationClosesDevNull PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStartCanceledBeforeStagingLeaksNothing PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStartCanceledBeforeStagingStagesNothing PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStartCanceledBetweenMetadataAndSocketClearsSidecar PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStartCanceledBetweenSocketAndCommitLeavesNoSession PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStartCanceledWithUnreapableProcessReportsNotConfirmedDead PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStartCommitRechecksNameUnderMapGuard PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStartFailureBranchWaitIsBounded PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStartOfAnotherNameIsNotQueuedBehindBlockedStart PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStopAfterInFlightStartFailsIsNoOp PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\n  TestStopWaitsForInFlightStartOfSameName PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)\nGATE_TEST_EVIDENCE_RESULT ok: 14 diff-owned tests verified by name\n"}
```

Full full execution record retained: 6212 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/execution-full.json; SHA256 96778a435a111cedba268edc147c39124a35119e05e3e145e3e7d4a51e128d75.
Full all skip rows retained: 11142 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/skip-proof-inventory-all.json; SHA256 5f8ff3eca7e6d91a573106db18da34ec5c81e06a5495a3777b845e27bedf88d1.
Full skip site proofs retained: 953 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/skip-sites.txt; SHA256 66c6d161cd218697ccf4e12a5b3d81fc8d19724cfe12414103325e8b77727bd9.
Full skip proof summary retained: 14 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/skip-proof-summary.json; SHA256 3869ba0a2ca8f44d9c1cd62f76be5e9a6d48020897fa6c8ecce8f047b4eb8bf3.
Full native floor steps retained: 1101 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/floor-topup-steps.json; SHA256 c14ccbf44cc735a1ff1bafd850c189076ab44155b3ce8f2963f449630cc33e31.
Full CI accounts retained: 46 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/ci-required-accounting.json; SHA256 c6afbd6264052da420a3b8c5cf44b37c13465f7678a67cf286d53130d5ef74ca.
Full CI cross compile retained: 533 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/ci-cross-output.txt; SHA256 5a6a0aec015a0fddba8247a1796b77d00b3b58bffdb93c33763b52709a3a4954.
Full race raw log retained: 440 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/acceptance-race-raw.log; SHA256 ee6361f5de0ca7f00ffb2c69b1bddbff10500bf63314f03255d10cd7d8ca2f37.
Full race decoding provenance retained: 9 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/race-log-decoding.json; SHA256 ba1f00a2f810e0497fac806a99034377db7748e60273d3212fb182bc0f250c14.
Full live merge rules retained: 1 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.c3.435g9sgq/merge-rules.json; SHA256 77e63e9c71331bcd5cdc826dbc012239cb60b947b6fa3050ae603bedf8ad6b83.
Full base unit skip comparison retained: 3 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.skip-base.5av8z1b9/unit-compare.txt; SHA256 d66e998932e4b855febcd1daa4724396e6ba05499179e79561a1a865993451db.
Full base integration-packages skip comparison retained: 3 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.skip-base.5av8z1b9/integration-packages-compare.txt; SHA256 d66e998932e4b855febcd1daa4724396e6ba05499179e79561a1a865993451db.
Full base race skip comparison retained: 3 lines; /var/tmp/gc-heavy-gate/runs/ga-1yt7qha0.skip-base.5av8z1b9/race-compare.txt; SHA256 d66e998932e4b855febcd1daa4724396e6ba05499179e79561a1a865993451db.
