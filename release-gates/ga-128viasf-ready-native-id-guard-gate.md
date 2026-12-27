**Verdict:** **PASS**

# Ready-exclusion guard acceptance plan

Deploy bead: `ga-128viasf`. Source: `5406be152c8f309bc21761bfdc46e8a1f048a088`. Evaluation: 2026-12-21T19:23:26.674547+00:00.

This deploy publishes the planning document for the empty-ID guard. Its implementation is tracked separately by `ga-95tz9pj4`; that bead and its reviewed commit are unchanged.

| Criterion | Result | Evidence |
|---|---|---|
| 1. Review PASS | PASS | MPR exact-head auto-merge review, [comment 7897703085](https://github.com/gastownhall/gascity/pull/10156#issuecomment-7897703085), marker head=5406be152c8f309bc21761bfdc46e8a1f048a088 verdict=auto-merge. Independently verified against the OPEN team-authored PR head. Mayor ruling gcg-39026689 names this as the review of record for this plan. |
| 2. Acceptance criteria | PASS | The single plan defines the missing-ID assertion before map insertion, controlled native-type empty-ID RED, restored GREEN, retained 7 native/6 gc-only types, store-local configuration, both current bd v1.4.0 cells, Ping controls and validator/builder ownership. These claims were checked against the stated PM base. Prerequisite PR #10155 merge is an ancestor of that base. No implementation completion is asserted by the plan deploy. |
| 3. Tests | PASS | Fresh full suite, 168039 PASS / 0 FAIL / 630 SKIP; all five farm phases audited for remote execution without cached results or retries. Local floor complete; independent retained-log read agrees. No diff-owned tests. CI accounting below includes the native Windows deferral required before merge. |
| 4. High-severity findings | PASS | Zero unresolved HIGH findings in the exact-head MPR review; its body approves the plan. |
| 5. Clean branch | PASS | The reviewed source and merged test tree have no working changes. Publication checks require the record commit to leave a clean checkout. |
| 6. Merge/build/vet | PASS | Clean scratch merge `69f3c466b60eed3f22ec2bb51595c44289a28d57` on `7d8f39810b575b316f67bd7b10701f5f049f1c00`; bazel build --config=remote-exec --noremote_local_fallback //... succeeded with nogo, detached rc=0. |
| 7. Single theme | PASS | One source commit adds one ready-exclusion acceptance plan; no unrelated implementation or configuration. |

merge_state: clean (origin/main@7d8f39810b575b316f67bd7b10701f5f049f1c00)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: 7d8f39810b575b316f67bd7b10701f5f049f1c00
gate_head: 5406be152c8f309bc21761bfdc46e8a1f048a088
merge_head: 69f3c466b60eed3f22ec2bb51595c44289a28d57
heavy_mode: none
waiver_ref: none
failure_attribution: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
diff_tests_executed: none (diff-owned-tests.py rc=0; independent retained-log reader rc=0)

## Fast lane

All three lanes ran in their own fresh-tree-run views of the same committed merge, before the suite. The lint target runs Bazel nogo.
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test -> PASS
policy_lane: gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" -> PASS
drift_lane: make bazel-sync; git diff --exit-code -> PASS
known_red_precheck: proceed reason=nothing-known-red; check-routed-test-rows passed on the merge tree (tracker ga-1ptv4jey).
format: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-128viasf.vhKG4E head=69f3c466b60e tree=c7a8ea217f22 dir=/var/tmp/gc-fresh-tree.CmT2G6 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-128viasf.vhKG4E,bazel-out,bazel-testlogs
format: GATE_BASE_RECORD base=7d8f39810b575b316f67bd7b10701f5f049f1c00 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.CmT2G6
policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-128viasf.vhKG4E head=69f3c466b60e tree=c7a8ea217f22 dir=/var/tmp/gc-fresh-tree.GdPV9P modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-128viasf.vhKG4E,bazel-out,bazel-testlogs
policy: GATE_BASE_RECORD base=7d8f39810b575b316f67bd7b10701f5f049f1c00 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.GdPV9P
drift: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-128viasf.vhKG4E head=69f3c466b60e tree=c7a8ea217f22 dir=/var/tmp/gc-fresh-tree.Vp46z6 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-128viasf.vhKG4E,bazel-out
drift: GATE_BASE_RECORD base=7d8f39810b575b316f67bd7b10701f5f049f1c00 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Vp46z6

## Full-suite evidence

test_cmd_scope: full-suite
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

test_counts: PASS=168039 FAIL=0 SKIP=630
Skip justification: the source diff changes one planning document and no Go tests, shared helpers, production code or resource budgets. The runner retained every skip reason and ran the environment-absence top-ups. Its complete floor and by-name checks passed. Raw counts include repeated result lines across lanes; they are not unique-test counts.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/evidence/remote","gate_base":"7d8f39810b575b316f67bd7b10701f5f049f1c00","gate_head":"5406be152c8f309bc21761bfdc46e8a1f048a088","admission":{"class":"remote","floor_gib":25.0,"free_gib":949.175853729248,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"branch 'docs/ga-8nzv5ezu-ready-native-id-guard' is not deploy/*-gate","applied":false,"base":"7d8f39810b575b316f67bd7b10701f5f049f1c00","head":"5406be152c8f309bc21761bfdc46e8a1f048a088","merge":"69f3c466b60eed3f22ec2bb51595c44289a28d57","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"654c6ba83fc26b11163d4d33cd22299f0225dde64cfbeae623727eb753e36d0c"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":12524.866,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":129.516,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=16.84 load5=9.66 load15=7.07 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=14 max_load1=43.92 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 36.74 16.14 9.43 59/2076 38763"],"window":{"readings":14,"max_load1":"43.92","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43739}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":60,"wait_timed_out":0,"run_start_load":14.69,"run_max_load":18.26,"run_mean_load":17.48,"run_readings":7,"wait_first_load":15.5,"wait_max_load":15.5,"wait_mean_load":15.21,"wait_readings":3,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":220093}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":168039,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed: none (no diff-owned tests)\nGATE_TEST_EVIDENCE_RESULT ok: the diff owns no test\n"}
```

## CI job accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-128viasf.vhKG4E 7d8f39810b575b316f67bd7b10701f5f049f1c00 5406be152c8f309bc21761bfdc46e8a1f048a088 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

| LEAF job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | ci_required_triggers.py rc=0; /var/tmp/gc-gate-ga-128viasf-round2.dZp32P/ci-required.txt |
| runner-policy | LOCAL-PASS | Workflow Python command with EVENT_NAME=pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH empty; detached rc=0; /var/tmp/gc-gate-ga-128viasf-round2.dZp32P/runner-policy/units/gate.w1.stdout.log and gate.w1.stderr.log; output /var/tmp/gc-gate-ga-128viasf-round2.dZp32P/runner-policy.output |
| credential-provider-windows | NOT-TRIGGERED | Tool row: NON-LINUX, NOT-TRIGGERED, credential_provider filter no match. |
| pack-gate | NOT-TRIGGERED | Tool row: linux, NOT-TRIGGERED, packs filter no match. |
| windows-lane | LOCAL-PASS | Workflow commands reproduced verbatim: GOOS=windows go build ./...; GOOS=windows go test -count=1 -vet=off -run ^$ -exec /bin/true ./...; tools/nogo Windows analyzer build/test-link; GOOS=darwin build and all test-link. Detached rc=0; /var/tmp/gc-gate-ga-128viasf-round2.dZp32P/windows-cross/units/gate.w1.stdout.log and gate.w1.stderr.log. These are compile/link checks. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Windows native runner required. Windows import closure computed for both workflow lists plus herdr: 97 module directories, no changed input reached; proof retained. |

windows_reach: none (Windows native job closure; only changed path is engdocs/plans/ga-8nzv5ezu-ready-native-id-guard.md).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
PR-open clearance permits publication. Merge additionally requires CI / required and every deferred job to pass on the PR head.

## Load and retained records

C6 load: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc.
floor_threshold: 15
floor_waited_seconds: 60
floor_wait_timed_out: 0
floor_run_start_load: 14.69
floor_run_max_load: 18.26
floor_run_mean_load: 17.48
floor_run_readings: 7
floor_wait_first_load: 15.5
floor_wait_max_load: 15.5
floor_wait_mean_load: 15.21
floor_wait_readings: 3
floor_read_errors: 0
runner-policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-128viasf.vhKG4E head=69f3c466b60e tree=c7a8ea217f22 dir=/var/tmp/gc-fresh-tree.JTw8rc modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-128viasf.vhKG4E,bazel-out
runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.89 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.89 wait_max_load=14.89 wait_mean_load=14.89 wait_readings=1 read_errors=0
windows-cross: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-128viasf.vhKG4E head=69f3c466b60e tree=c7a8ea217f22 dir=/var/tmp/gc-fresh-tree.steE21 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-128viasf.vhKG4E,bazel-out
windows-cross: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.06 run_max_load=24.50 run_mean_load=21.16 run_readings=8 wait_first_load=14.06 wait_max_load=14.06 wait_mean_load=14.06 wait_readings=1 read_errors=0
Full full execution retained: 6244 lines; /var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/evidence/execution.json; SHA256 7343949d29bc1a79eb5d484b869cab1c2990873674d99ceecb280dc1aea526d2.
Full retained-log independent review retained: 6 lines; /var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/proof/retained-log-review.txt; SHA256 6980fc84f4a856c25949ae963206bc98e260903c882d8fe5465f2a1456eb4d76.
Full full skip inventory retained: 4924 lines; /var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/proof/skip-inventory.json; SHA256 980e34e0dde8707f48a4bd84bfbe4898ec3f57e8241462f42bea3f1bbbf19cef.
Full native floor retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/evidence/remote/floor-topup.json; SHA256 fd03c9fb55f9865a702ee1dce92b5b4db24966f5feb73c1f53ea5a160b95c97e.
Full Windows native reach retained: 41 lines; /var/tmp/gc-gate-ga-128viasf-round2.dZp32P/windows-native-reach.json; SHA256 bca9c4cf46a3dac4360a8d08b186bd7f19e1bd6ff9b0e3a3ee771d67dc1100be.

test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/evidence/remote/logs
Other receipts: /var/tmp/gc-gate-ga-128viasf-round2.dZp32P.

ancestry_scope: PASS; accepted bead IDs ga-128viasf and ga-8nzv5ezu; cascade/id-free claims checked; no stack.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-128viasf.c3/evidence
