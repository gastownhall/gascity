**Verdict:** **PASS**

# Native ready type exclusion contract

Deploy bead: ga-csx0sphv. Build lineage: ga-tzh9bl / ga-blnilbey; review ga-5gxlnnyh.
Reviewed commit: bfdcf4c56da8bcfa5b6ca35246d5805096012b91
gate_base: 9441a5423865dde5ae58aea8a8e8747e8a48265e
gate_tree: a69b7fbfb3164b2cdc7d2dce2deb4a87d696e1a9
merge_scratch_commit: e70a4247ac356cd7a4b96b398ba5c00c588c4a5f
merge_state: clean (origin/main@9441a5423865dde5ae58aea8a8e8747e8a48265e)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
deploy_mode: remote
heavy_mode: none
waiver_ref: none
post_merge_criteria: none

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-5gxlnnyh records PASS on the exact reviewed commit above; no carryover or source substitution. |
| 2 | Acceptance criteria met | PASS | The comment describes all 13 exclusions (7 native bd + 6 gc-only); the new contract subtest exercises all 13 in both pinned bd cells. BdStore.Ready re-filters through IsReadyCandidateForTier. go.mod, go.sum and deps.env are unchanged; bd remains v1.4.0. |
| 3 | Full CI-equivalent tests pass | PASS | Five uncached remote phases, required split-strict lane, 14 host floor checks, by-name verification and all six CI leaf accounts below. |
| 4 | No high-severity findings open | PASS | Review has no blocker, major or security finding; the unchanged P4 empty-ID guard suggestion is nonblocking. |
| 5 | Final source branch is clean | PASS | Both assigned checkout and merge scratch had empty git status before this record was generated. Prior untracked gate records were preserved in a verified archive outside the checkout. |
| 6 | Merge state recorded; build/vet pass | PASS | bazel build --config=remote-exec --noremote_local_fallback //... exited 0: 1531 targets built, including nogo. First parent matches the recorded base. |
| 7 | Single feature theme | PASS | Only the ready exclusion comment and its bd acceptance contract change. Ancestry scope guard exited 0 for the confirmed build lineage, with no stack/cascade or internal-doc contamination. |

The old own-authored PR #10151 remains open on its pre-refresh head; this release uses the newly reviewed source and a fresh isolated branch. No external contributor engagement was present at preflight.
docs/PROJECT_MANIFEST.md and a work-package file are absent from this tree; the supplied release-gate-criteria protocol and original build/review beads define this checklist.

## Test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence/remote/logs
tests_green: true
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
failure_attribution: none

```text
test_counts: PASS=167879 FAIL=0 SKIP=630
diff_tests_executed:
  TestBdBasicCRUD PASS (unit-09466829de2c66713eb9.log, unit-b72e51c7b1126c945386.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
unit-09466829de2c66713eb9.log: --- PASS: TestBdBasicCRUD/ReadyNativeTypeExclusion (3.23s)
unit-b72e51c7b1126c945386.log: --- PASS: TestBdBasicCRUD/ReadyNativeTypeExclusion (3.27s)
```

skip_justification: Every one of the 886 skipped result rows (including subtests and the separate split-strict/floor logs) resolves to one of 320 unchanged source sites, all line_in_hunk=no, with zero unresolved sites. No shared/helper test hunk changed. These are existing lane exclusions, platform limits and absent provider/service prerequisites; all environment-absence packages were re-exercised by the required native floor. The only executable edit is inside TestBdBasicCRUD, which has no skip and passed in both bd cells. The production edit is a comment. No diff-owned skip is excused.

Farm admission ran without a host-load wait; the native floor retained its bounded load wait and measured:
```text
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 7.62
run_max_load: 11.22
run_mean_load: 9.19
run_readings: 6
```

The split-strict lane passed its workflow verdict step across 30 shards. The latency lane measured both budget tests PASS under a clear farm probe. Delta mode shadow chose the full gate, reason not-gate-pr; nothing was narrowed.

## Commands and fast checks

Full suite launch (exit 0):
```text
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 ISOLATED_TEST_BEAD=ga-csx0sphv /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-csx0sphv.fpyqemd7 --base 9441a5423865dde5ae58aea8a8e8747e8a48265e --bead-json /var/tmp/gc-gate-ga-csx0sphv.ybiaxghf/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence
probe_text=$(cat /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.ci-required/gate-farm-probe.sh)
probe="/bin/bash -c '$probe_text' gate-farm-probe 50 600 10"
env -u MAKEFLAGS -u GNUMAKEFLAGS -u MFLAGS -u MAKELEVEL -u MAKEOVERRIDES -u MAKEFILES LANGUAGE=C make -k check -> exit 0
GATE_PHASE phase=unit test_rc=0 predicate_rc=0 start_ms=1797808290627 end_ms=1797808454994
bazel test $BAZEL_FLAGS --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests -> exit 0
GATE_PHASE phase=acceptance test_rc=0 predicate_rc=0 start_ms=1797808455753 end_ms=1797808588069
bazel test $BAZEL_FLAGS --config=integration //test:integration_packages -> exit 0
GATE_PHASE phase=integration-packages test_rc=0 predicate_rc=0 start_ms=1797808588493 end_ms=1797808860164
bazel test $BAZEL_FLAGS --config=integration --test_arg=-test.v '--test_arg=-test.skip=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$' //test/integration:integration_test -> exit 0
GATE_PHASE phase=integration-full test_rc=0 predicate_rc=0 start_ms=1797808860891 end_ms=1797809173769
bazel test $BAZEL_FLAGS --config=integration --test_arg=-test.v '--test_filter=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$' --test_sharding_strategy=disabled --run_under="$probe" //test/integration:integration_test -> exit 0
GATE_PHASE phase=integration-latency test_rc=0 predicate_rc=0 start_ms=1797809174466 end_ms=1797809215136
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

policy_lane: fresh-tree-run.sh -- gate-base.sh run -- make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback' -> exit 0
format_lane: fresh-tree-run.sh -- isolated-test-run.sh --bead ga-csx0sphv -- bazel test --config=remote-exec --noremote_local_fallback //:go_format_test -> exit 0
drift_lane: fresh-tree-run.sh -- bash fast-lane.sh drift (make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code) -> exit 0
make check-hooks: exit 0, .githooks active. The unit phase's make -k check passed its shell guards and full Bazel test target.
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-csx0sphv.fpyqemd7 head=e70a4247ac35 tree=a69b7fbfb316 dir=/var/tmp/gc-fresh-tree.dfPHl9 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-csx0sphv.fpyqemd7,bazel-out,bazel-testlogs
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-csx0sphv.fpyqemd7 head=e70a4247ac35 tree=a69b7fbfb316 dir=/var/tmp/gc-fresh-tree.61wQMz modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-csx0sphv.fpyqemd7,bazel-out,bazel-testlogs
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-csx0sphv.fpyqemd7 head=e70a4247ac35 tree=a69b7fbfb316 dir=/var/tmp/gc-fresh-tree.zzJAM3 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-csx0sphv.fpyqemd7,bazel-out,bazel-testlogs
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```

## Required CI job accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-csx0sphv.fpyqemd7 9441a5423865dde5ae58aea8a8e8747e8a48265e bfdcf4c56da8bcfa5b6ca35246d5805096012b91 fork -> exit 0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status; the rest are rolled up through their needs.

ci_required_accounting:

| Job | Status | Command / evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.ci-required/runner-policy.stdout.log. |
| changes | LOCAL-PASS | Closure command above; exit 0; shared filter matches internal/beads/beads.go and activates both path-gated leaves; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.ci-required/closure.stdout. |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to a Windows runner; windows_reach.sh exit 0 with no changed file in its test closure; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.ci-required/credential-windows-reach.stdout. |
| pack-gate | LOCAL-PASS | scripts/update-bundled-gastown-pack --check, then GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live, using the workflow's retry loops; exit 0; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.ci-required/pack-gate.stdout.log. |
| windows-lane | LOCAL-PASS | Exact four workflow run steps: Windows build/test compile, nogo analyzer build/test compile, and Darwin build/test compile; all exit 0; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.ci-required/windows-lane.stdout.log. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Own Windows test closure includes internal/beads/beads.go; GOOS=windows CGO_ENABLED=0 GOARCH=amd64 go vet over its test package lists, selector and herdr, with and without -tags=integration, both exit 0; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.ci-required/native-windows-reach.stdout.log. This verifies compilation/vet, not native execution. |

windows_reach: credential-provider-windows=none; windows-lane-test=internal/beads/beads.go (own closure computation, not the credential-provider helper).
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.89 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.89 wait_max_load=10.89 wait_mean_load=10.89 wait_readings=1 read_errors=0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.41 run_max_load=12.92 run_mean_load=12.23 run_readings=6 wait_first_load=10.41 wait_max_load=10.41 wait_mean_load=10.41 wait_readings=1 read_errors=0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.59 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.59 wait_max_load=12.59 wait_mean_load=12.59 wait_readings=1 read_errors=0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.85 run_max_load=13.86 run_mean_load=13.73 run_readings=4 wait_first_load=11.85 wait_max_load=11.85 wait_mean_load=11.85 wait_readings=1 read_errors=0
```

Gate PASS authorizes PR opening. Merge requires CI / required green on the exact PR head and both deferred Windows jobs successful (or their own path filter false).

## Compact execution receipt

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence/remote","gate_base":"9441a5423865dde5ae58aea8a8e8747e8a48265e","gate_head":"bfdcf4c56da8bcfa5b6ca35246d5805096012b91","admission":{"class":"remote","floor_gib":25.0,"free_gib":58.96175765991211,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"9441a5423865dde5ae58aea8a8e8747e8a48265e","head":"bfdcf4c56da8bcfa5b6ca35246d5805096012b91","merge":"e70a4247ac356cd7a4b96b398ba5c00c588c4a5f","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"f82105aa9c1745f260c9482a67b280dd045f012cf6390ee2e08271a9d8206c3f"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches internal/beads/beads.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1430.356},"farm_test_seconds":14298.202,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":38.086,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=46.29 load5=47.52 load15=24.18 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=46.29 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 35.29 44.91 23.81 6/943 40857"],"window":{"readings":5,"max_load1":"46.29","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43740}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":7.62,"run_max_load":11.22,"run_mean_load":9.19,"run_readings":6,"wait_first_load":7.62,"wait_max_load":7.62,"wait_mean_load":7.62,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":220094}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":167879,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestBdBasicCRUD PASS (unit-09466829de2c66713eb9.log, unit-b72e51c7b1126c945386.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

Full execution.json retained: 6244 lines; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence/execution.json; SHA256 419654715811a5b106e518c21d2dd57d09d0df0bb3db86c74e1383000e692ed2.
Full by-name evidence retained: 7 lines; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/by-name-rechecked.txt; SHA256 fc6aab2a70879a349be78b436a4374bb4c5b87100429fd507a1bb5c12bc08d13.
Full skip-site proof retained: 320 lines; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/skip-site-proof.txt; SHA256 0de9b5be2739721023e27ae2855eeff74df0b10f095f8098f04eca9464a10afd.
Full skip-site rows retained: 8862 lines; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/skip-site-rows.json; SHA256 978e0b031a226b4bd5caa485ab3c4a1b3ca895f3a578ac208da4c6ca9e2f4c15.
Full skip inventory retained: 4914 lines; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence/remote/skip-inventory.json; SHA256 40c88861cdcd32daffa06def14f614b80e6b511290be800ee90565d14d56a982.
Full floor top-up steps retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence/remote/floor-topup.json; SHA256 1466b520141c832a870b6d004543d16ff6eb1ef37e090c21d57ddc3b9a9570d1.
Full test commands retained: 5 lines; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/test-commands.txt; SHA256 6819eb4aef4be276cb129596760bddfe23f98c167f416f5dd9db39ceabbd6441.
Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.ci-required/closure.stdout; SHA256 d058c1a48253c3b7a47e9fbadd59636c93bb8f9d2c1b8f38144a0ce45850cec8.
Full native Windows reach retained: 135 lines; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.ci-required/native-windows-reach.json; SHA256 228123f84301aca1d5d9443a994d1b1f5b5c9bf01b1f7681135e8a913ca3c313.
Full farm probe source retained: 142 lines; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.ci-required/gate-farm-probe.sh; SHA256 9e9a7871b4c89c9480703bfe8d000b3a53ff946ad55f8e2627031b403d594a5e.

Generated: 2026-12-20T23:40:43.280137+00:00

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.c3/evidence

## Publication guards

deploy-ref-interlock.sh --bead ga-csx0sphv -> exit 0.
round-cap.sh check --lane gate --bead ga-csx0sphv --molecule ga-3yh76wkw -> exit 0 (same recorded round; rounds=2).
deploy-base.sh branch --bead ga-csx0sphv -> exit 0, main.
assert_deploy_ancestry_scope_stack_aware origin/main <reviewed commit above> gastownhall/gascity ga-csx0sphv ga-tzh9bl ga-blnilbey -> exit 0, no stack. Cascade resolver -> exit 0, no marker.
GIT_TERMINAL_PROMPT=0 git push --dry-run origin HEAD -> exit 0; no branch published by the dry-run. Its normal pre-push checks passed: 316 test targets pass (9 executed, remaining cached).
push_remote: origin
ci_required_closure_remote_recheck: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-csx0sphv.qEDpoC 9441a5423865dde5ae58aea8a8e8747e8a48265e bfdcf4c56da8bcfa5b6ca35246d5805096012b91 origin -> exit 0; byte-identical closure to the original fork account. The scratch was rematerialized from the recorded base, its tree verified identical, and then removed.
Full push dry-run log retained: 334 lines; /var/tmp/gc-heavy-gate/runs/ga-csx0sphv.ci-required/push-target-probe.stdout; SHA256 f23bae2ebb6137d3f8524357331cdd0b1336b75fa4e690d769d1288e43afb44e.
