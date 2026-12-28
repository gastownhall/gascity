# Deferred drain continuation gate

**Verdict:** **PASS**

Bead: ga-5domanuc; build ga-v4vyto; review ga-4l694a6c. Fresh round after the previously blocking fix landed. Earlier held-run results supply no test evidence for this verdict.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — closed review ga-4l694a6c says pass; mechanical carryover independently recomputed, with only allowlisted `test/integration/BUILD.bazel` differences. |
| 2 | Acceptance criteria met | PASS — four real-store integration cases cover workflow isolation, a directly claimed drain, missing continuation and ambiguous continuations; two unit tests relax text-only checks and pin the absence of a retry configuration. All six passed by name below. |
| 3 | Tests pass | PASS — fresh five-phase full suite and local floor completed; 168436 PASS, 0 FAIL, 630 SKIP top-level result events. Source-site/reach proofs and all 14 required same-reason base comparisons complete. Every required-CI leaf is accounted below. |
| 4 | No unresolved HIGH review finding | PASS — no security finding; the ambiguity-case ack assertion is a non-blocking coverage nit. |
| 5 | Final branch clean | PASS — publication requires this gate record committed and a clean isolated deploy branch. The reviewed source was clean before adding the record; clean status is checked again after committing it. |
| 6 | Merge state and build | PASS — clean pinned merge; full build and nogo passed remotely, no local fallback. |
| 7 | Single feature theme | PASS — three paths, all test coverage for the deferred drain continuation; no independent feature or documentation contamination. |

review_carryover_verified: e72a932db7cb60f54599e4144b7ee678679ac3b3 -> df69a2b10edf6b384f17be6b18d3d3eed0c56cac mechanical-conflict files=test/integration/BUILD.bazel; patch-id 1285478d66d8b06a2e82ec85fb385b0b37d4e0f0.
gate_head: df69a2b10edf6b384f17be6b18d3d3eed0c56cac
gate_base: 532d06be8b357a53da55a5e7811ca5205a11e435
gate_merge: 3895eadc4683c503688107776ebf0bd45bf31781
gate_tree: 91c1981cefb3439a11c82d6c8d60f43a00e3a29e
merge_state: clean (origin/main@532d06be8b357a53da55a5e7811ca5205a11e435)
gate_base_kind: current-tip
merge_validation: fresh merged tree built and tested; subsequent base movement/conflict resolution belongs to merge authority, with current-head CI required before merging.
deploy_mode: remote; base main; push remote fork.
preflight: no PR associated with the exact source commit; authenticated publishing account quad341.

test_cmd_scope: full-suite
test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-5domanuc GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-5domanuc.N3Bx53 --base 532d06be8b357a53da55a5e7811ca5205a11e435 --bead-json /var/tmp/gc-gate-ga-5domanuc-fresh.WVWYmm/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/evidence`; terminal exit 0.
test_counts: PASS=168436 FAIL=0 SKIP=630 (top-level events summed across 609 retained job logs).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/evidence/remote/logs
test_exec_mode: remote-exec
heavy_mode: none
waiver_ref: none (no waiver path on gascity)
failure_attribution: none (0 failing tests)
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
policy_lane: fresh-tree-run -> load-gate-run -> isolated-test-run -> gate-base.sh run -> `make lint check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback`; exit 0.
drift_lane: fresh view, `make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec` then `git diff --exit-code`; exit 0.
format_lane: fresh view, `bazel test --config=remote-exec --noremote_local_fallback //:go_format_test`; exit 0.
criterion6_build: `bazel build --config=remote-exec --noremote_local_fallback //...`; exit 0, 1532 targets.
policy_attribution: none
skip_justification: all 319 printed source sites are unchanged. Full test-binary closures under six Linux tag sets place changed shared helpers in reach only for test/integration. Those helpers are referenced only by the four added tests and introduce no init or mutable package initializer; no production source or skip condition changes. The 14 inherited integration SKIPs reproduce at the pinned base with the same reasons; all other SKIPs require no base measurement. Printed reasons and per-test proof are retained below. There are 688 raw SKIP events including subtests; the 630 above count top-level events only. The host floor accounted for every environment-absence skip, with every floor command exiting 0; residual non-owned platform/tool/fixture guard skips remain inventoried.
not_owned_skip_evidence: Full per-skip source and reach proof retained: 11756 lines; /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/proof/release-evaluation/skip-proof/site-proof.json; SHA256 4c2fbb203a097cea01ce103a5d7ef53d527623ad9a45c635db9f9500c28879bd.
diff_owned_evidence: Full merged-tree ownership proof retained: 42 lines; /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/proof/release-evaluation/skip-proof/diff-explain-merged.txt; SHA256 a56908ea7349d7bbbc716d5f75ae06e42653d9d0ae4030862c4d5b1ec5f99ac4.
Full test-binary module closures retained: 1788 lines; /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/proof/release-evaluation/skip-proof/closure-summary.json; SHA256 47e24eadef038a245b011325cd4f1e2f806bf171b971fe81f7028a55805ebd72.
Full source and tested-tree ownership equivalence retained: 22 lines; /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/proof/release-evaluation/ownership-frame-proof.txt; SHA256 d306c8349e31433cc2819baa23200ba5cfa070be2d96089257bc024fac725860.
Full shared-helper reference proof retained: 79 lines; /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/proof/release-evaluation/skip-proof/helper-reference-proof.txt; SHA256 88ab3b56de51043e71b55639fc31d5cb348a35046c0504576b90875e9d6b98cd.
Full pinned-base skip comparison retained: 16 lines; /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/proof/release-evaluation/skip-proof/base-skip-comparison.txt; SHA256 210c3c1cf44a242a98a74ffbc752040155c5d8d3389a6f183645cf948f85c726.

```text
diff_tests_executed:
  TestMolDoWorkDrainClaimsCurrentContinuation PASS (unit-731da2e3326e685ba0eb.log)
  TestMolDoWorkDrainStepHasNoRetry PASS (unit-731da2e3326e685ba0eb.log)
  TestMolDoWorkDrainClosesAClaimedDrainBeadDirectly PASS (integration-full-5bb45aeaf433c2072f8e.log)
  TestMolDoWorkDrainClosesTheContinuationOfItsOwnWorkflow PASS (integration-full-82ff0c4322b44203e167.log)
  TestMolDoWorkDrainRefusesTwoReadyContinuations PASS (integration-full-32d834be5a6949c28fca.log)
  TestMolDoWorkDrainWithoutAContinuationExitsBeforeTheAck PASS (integration-full-65412ec6e874f54aa912.log)
GATE_TEST_EVIDENCE_RESULT ok: 6 diff-owned tests verified by name
```

load_threshold: 15; load_waited_seconds: 600; load_wait_timed_out: 1; run_start_load: 36.82; run_max_load: 48.51; run_mean_load: 41.14; run_readings: 9 (local floor). Remote admission had no host-load wait, floor 25 GiB, cap 2; its slot was released before the local floor.

format_receipt:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-5domanuc.N3Bx53 head=3895eadc4683 tree=91c1981cefb3 dir=/var/tmp/gc-fresh-tree.sfMXiu modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-5domanuc.N3Bx53,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1140 wait_timed_out=0 run_start_load=14.88 run_max_load=16.07 run_mean_load=16.07 run_readings=1 wait_first_load=18.12 wait_max_load=19.04 wait_mean_load=17.49 wait_readings=39 read_errors=0
```

policy_receipt:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-5domanuc.N3Bx53 head=3895eadc4683 tree=91c1981cefb3 dir=/var/tmp/gc-fresh-tree.idQnlX modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-5domanuc.N3Bx53,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1800 wait_timed_out=1 run_start_load=40.99 run_max_load=53.37 run_mean_load=52.33 run_readings=2 wait_first_load=16.18 wait_max_load=40.99 wait_mean_load=22.71 wait_readings=61 read_errors=0
```

drift_receipt:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-5domanuc.N3Bx53 head=3895eadc4683 tree=91c1981cefb3 dir=/var/tmp/gc-fresh-tree.QusUwf modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-5domanuc.N3Bx53,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=93.20 run_max_load=97.27 run_mean_load=97.27 run_readings=1 wait_first_load=54.61 wait_max_load=99.19 wait_mean_load=62.72 wait_readings=61 read_errors=0
```

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-5domanuc.N3Bx53 532d06be8b357a53da55a5e7811ca5205a11e435 df69a2b10edf6b384f17be6b18d3d3eed0c56cac fork`; exit 0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting:
- runner-policy | LOCAL-PASS | `EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained-file> python3 .github/workflows/scripts/runner_policy.py`; exit 0; /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/proof/release-evaluation/ci-required/runner-policy.out.
- changes | LOCAL-PASS | closure tool above; exit 0; /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/proof/release-evaluation/ci-required/closure.txt.
- credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
- pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
- windows-lane | LOCAL-PASS | exact merged-workflow run commands, in a fresh view behind sequential blocker/load/isolation/detached guards; exit 0; /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/proof/release-evaluation/ci-required/proof/windows-lane/output.txt; command script /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/proof/release-evaluation/ci-required/windows-lane.sh.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | actual runner resolves to blacksmith-4vcpu-windows-2025. Both native allowlists plus the explicit herdr test were included in its own Windows test-binary closure; no changed job input.
windows_reach: none; /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/proof/release-evaluation/ci-required/windows-native-reach-final.json.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
merge_ready_condition: CI / required green on the published head and windows-lane-test success (or skipped only because its own path filter is false). This PASS permits PR opening; merging belongs to MPR.

Full canonical execution record retained: 6244 lines; /var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/evidence/execution.json; SHA256 efa38eb0f3be346815c45efe4829fe782e39dfe582ca3585da03d55b0c8aeaa2.
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/evidence/remote","gate_base":"532d06be8b357a53da55a5e7811ca5205a11e435","gate_head":"df69a2b10edf6b384f17be6b18d3d3eed0c56cac","admission":{"class":"remote","floor_gib":25.0,"free_gib":901.0604515075684,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"532d06be8b357a53da55a5e7811ca5205a11e435","head":"df69a2b10edf6b384f17be6b18d3d3eed0c56cac","merge":"3895eadc4683c503688107776ebf0bd45bf31781","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"6001b01324d80f8f82caa8a19b3d259082ca40661e32277ac0b64ab596cd6b26"},"test_exec_bep":{"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":12856.88,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":62.105,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=44.40 load5=39.13 load15=18.75 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=44.40 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 33.78 37.06 18.50 17/994 40992"],"window":{"readings":8,"max_load1":"44.40","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44793}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-5domanuc.c3-20261222/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":36.82,"run_max_load":48.51,"run_mean_load":41.14,"run_readings":9,"wait_first_load":68.07,"wait_max_load":68.07,"wait_mean_load":43.41,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":225618}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":168436,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestMolDoWorkDrainClaimsCurrentContinuation PASS (unit-731da2e3326e685ba0eb.log)\n  TestMolDoWorkDrainStepHasNoRetry PASS (unit-731da2e3326e685ba0eb.log)\n  TestMolDoWorkDrainClosesAClaimedDrainBeadDirectly PASS (integration-full-5bb45aeaf433c2072f8e.log)\n  TestMolDoWorkDrainClosesTheContinuationOfItsOwnWorkflow PASS (integration-full-82ff0c4322b44203e167.log)\n  TestMolDoWorkDrainRefusesTwoReadyContinuations PASS (integration-full-32d834be5a6949c28fca.log)\n  TestMolDoWorkDrainWithoutAContinuationExitsBeforeTheAck PASS (integration-full-65412ec6e874f54aa912.log)\nGATE_TEST_EVIDENCE_RESULT ok: 6 diff-owned tests verified by name\n"}
```
