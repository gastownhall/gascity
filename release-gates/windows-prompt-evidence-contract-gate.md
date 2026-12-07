# Release gate: Windows prompt-evidence CI contract

**Verdict:** **PASS**

Deploy bead: ga-abdfoczp. Build: ga-c18b9njf. Review: ga-cna2ibuw.
Reviewed source: `62df0b6ee07e7c67db0761be95d0f53d8d1f452e`.
Gated base: `5fbb9d20a0de6368a97511a5cab37ea10db7d931`. Tested merge: `1795ab05f6eb7b9c41b443464a6da6bc49cea315`.
Tested tree: `5577c716a5676396f391f18df09746e785a01903`.

| # | Verdict | Evidence |
|---|---|---|
| 1 | PASS | Reviewer PASS names this exact source. No carryover or reviewer-added commit. |
| 2 | PASS | Pre-merge contract exercised: both owned roots and all 73 controls PASS. Old negative-control table is byte-identical to the base. Source is one existing test file, +327/-2 = 329 changed lines, below the approved 350 ceiling; zero production changes. No workflow, policy.go, dependency, BUILD or complexity-baseline edit. Landing-only obligation remains pending below. |
| 3 | PASS | Full canonical execution is valid, exit 0: 163465 PASS, 0 FAIL, 624 SKIP. Five fresh farm phases, all 14 native steps, skip audit and six-leaf CI account completed. |
| 4 | PASS | No HIGH/blocker/major finding remains. Reviewer minor findings describe static-parser limits and an unpinned glob; current code includes .yaml workflows. |
| 5 | PASS | Source checkout was clean; publication checks require a clean checkout after the record-only commit. |
| 6 | PASS | Clean merge against the pinned base builds and vets; all 1,526 Bazel targets built successfully with nogo. |
| 7 | PASS | One theme: enforce the Windows prompt-step CI contract. Ancestry scope check accepted the deploy and build IDs; no stack or unrelated commit. |

merge_state: clean (origin/main@5fbb9d20a0de6368a97511a5cab37ea10db7d931)
gate_base_kind: current-tip
merge_validation: merge result built and vetted here; current merge result is checked again by PR CI and merge authority
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc

## Test evidence

fast_lane: PASS before suite; policy, formatting, all four make-check shell guards, BUILD sync and zero-growth complexity checks ran in separate fresh views.
policy_lane: gate-base.sh run -- make lint with remote nogo flags; PASS. //:go_format_test and check-release-dist-ignore/check-routed-test-rows/check-split-topology-rows/check-residency-boundary PASS.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback', then git diff --exit-code; PASS.
complexity: pinned-base complexity-diff printed its base and no threshold changes. No baseline edit.

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9XKGRY head=1795ab05f6eb tree=5577c716a567 dir=/var/tmp/gc-fresh-tree.WNxPNj modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.9XKGRY,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=5fbb9d20a0de6368a97511a5cab37ea10db7d931 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.WNxPNj
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9XKGRY head=1795ab05f6eb tree=5577c716a567 dir=/var/tmp/gc-fresh-tree.azUeNf modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.9XKGRY,bazel-out,bazel-testlogs
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9XKGRY head=1795ab05f6eb tree=5577c716a567 dir=/var/tmp/gc-fresh-tree.PEdc3R modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.9XKGRY,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=5fbb9d20a0de6368a97511a5cab37ea10db7d931 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.PEdc3R
```

The canonical command was gate-criterion3.sh with the pinned base, recorded bead JSON and diff-owned list, detached through gate-detached-run.sh. The unit phase ran make -k check. The phase commands below are extracted from each actual BEP; only the embedded farm-probe source text is kept by pointer:

```text
unit: ["bazel", "test", "--config=remote-exec", "--keep_going", "--config=ci", "--nocache_test_results", "--noremote_local_fallback", "--rewind_lost_inputs", "--remote_download_outputs=toplevel", "--test_env=GO_TEST_WRAP_TESTV=1", "--build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence/remote/unit.bep.json", "--keep_going", "//..."]; exit=0; BEP predicate=PASS
acceptance: ["bazel", "test", "--config=remote-exec", "--keep_going", "--config=ci", "--nocache_test_results", "--noremote_local_fallback", "--rewind_lost_inputs", "--remote_download_outputs=toplevel", "--test_env=GO_TEST_WRAP_TESTV=1", "--build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence/remote/acceptance.bep.json", "--config=acceptance", "//test/acceptance:acceptance_test", "//test/acceptance:acceptance_solo_tests"]; exit=0; BEP predicate=PASS
integration-packages: ["bazel", "test", "--config=remote-exec", "--keep_going", "--config=ci", "--nocache_test_results", "--noremote_local_fallback", "--rewind_lost_inputs", "--remote_download_outputs=toplevel", "--test_env=GO_TEST_WRAP_TESTV=1", "--build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence/remote/integration-packages.bep.json", "--config=integration", "//test:integration_packages"]; exit=0; BEP predicate=PASS
integration-full: ["bazel", "test", "--config=remote-exec", "--keep_going", "--config=ci", "--nocache_test_results", "--noremote_local_fallback", "--rewind_lost_inputs", "--remote_download_outputs=toplevel", "--test_env=GO_TEST_WRAP_TESTV=1", "--build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence/remote/integration-full.bep.json", "--config=integration", "--test_arg=-test.v", "--test_arg=-test.skip=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "//test/integration:integration_test"]; exit=0; BEP predicate=PASS
integration-latency: ["bazel", "test", "--config=remote-exec", "--keep_going", "--config=ci", "--nocache_test_results", "--noremote_local_fallback", "--rewind_lost_inputs", "--remote_download_outputs=toplevel", "--test_env=GO_TEST_WRAP_TESTV=1", "--build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence/remote/integration-latency.bep.json", "--config=integration", "--test_arg=-test.v", "--test_filter=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "--test_sharding_strategy=disabled", "--run_under=<retained farm-probe wrapper; exact argv in actual-c3-commands.json>", "//test/integration:integration_test"]; exit=0; BEP predicate=PASS
```

test_cmd_scope: full-suite
test_counts: PASS=163465 FAIL=0 SKIP=624
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence/remote/logs
heavy_mode: none
test_bd: GASCITY_TEST_BD version=v1.3.4 bin=/home/jaword/.local/bd-versions/v1.3.4/bd reports='bd version 1.3.4 (7ef2fd05e: HEAD@7ef2fd05eb0c)' ref_check=match:7ef2fd05e origin=preexisting pin_source=/var/tmp/gc-merge-validate.9XKGRY/deps.env displaces='bd version 1.3.2 (9b65b9e19)'
waiver_ref: none
failure_attribution: none
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-tagged owned test)

```text
diff_tests_executed:
  TestWindowsNativePromptStepContract PASS (unit-db0feb4ad70da6248282.log)
  TestWindowsNativePromptStepPolicyControls PASS (unit-271bc77ad6715453dfe1.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
```

All 73 policy-control rows report literal PASS in this run. The full //scripts:scripts_test and //scripts/cipolicy:cipolicy_test targets ran in the unit phase. Reviewer mutation evidence is an input, separately identified in acceptance-map.json: 47 compiling named kills and three required real-workflow plants, plus a fourth .yaml plant. This deploy does not claim another mutation run. C5c remains uncredited and qualified to real-file logs; the workspace-directory counterexample is retained.

```text
test_exec_mode: "remote-exec"
test_exec_bep: {"unit":{"results":433,"remote_executed":433,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"class":"remote","floor_gib":25.0,"free_gib":61.98965835571289,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 13285.284
owned_topup: []
split_strict: {"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null}
floor_topup: {"complete":true,"log_dir":"/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":65.09,"run_max_load":60.68,"run_mean_load":53.92,"run_readings":10,"wait_first_load":77.68,"wait_max_load":83.26,"wait_mean_load":75.61,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"},"steps_exit_codes":[0,0,0,0,0,0,0,0,0,0,0,0,0,0]}
skip_inventory: {"counts_by_reason_class":{"other":514,"environment-absence":96},"top_level_counts_by_reason_class":{"other":256,"environment-absence":49}}
latency_leg: {"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":52.117,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=45.11 load5=60.70 load15=31.73 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=7 max_load1=45.11 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.14 55.55 30.93 8/981 55192"],"window":{"readings":7,"max_load1":"45.11","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0}
```

The native floor used its documented bounded soft wait: threshold 15, waited 600 seconds, wait_timed_out=1; run_start_load=65.09, run_max_load=60.68, run_mean_load=53.92, run_readings=10.

load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 65.09
run_max_load: 60.68
run_mean_load: 53.92
run_readings: 10

## Skips and CI job accounting

skip_justification: all 682 retained skip events at 319 unchanged source sites have printed reasons. Test-binary import closures under six tag sets reach no changed production/shared-test input. No diff-owned SKIP or FAIL, no new skip site. Detailed source/site/reason/closure evidence is retained in skip-proof-summary.json and its linked artifacts; raw logs and canonical execution record are unchanged.

ci_required_closure: ["python3", "/home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py", "/var/tmp/gc-merge-validate.9XKGRY", "5fbb9d20a0de6368a97511a5cab37ea10db7d931", "62df0b6ee07e7c67db0761be95d0f53d8d1f452e", "fork"]; exit 0. Workflow blob `fbfaf408ae3231abc3cf786065b880f3e49fed47`; 6 LEAF jobs.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained output> python3 .github/workflows/scripts/runner_policy.py; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/ci-jobs/runner-policy-console.log |
| changes | LOCAL-PASS | ci_required_triggers.py; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/ci-jobs/closure-console.log |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | All four exact workflow run blocks exit 0 in a fresh view; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/ci-jobs/windows-lane-console.log |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; own Windows test-binary closure: no changed path |

```text
cwd=. env={} command=GOOS=windows go build ./...; exit=0; log=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/ci-jobs/windows-lane-windows-lane-step-3.log
cwd=. env={} command=GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; exit=0; log=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/ci-jobs/windows-lane-windows-lane-step-4.log
cwd=tools/nogo env={} command=GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...; exit=0; log=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/ci-jobs/windows-lane-windows-lane-step-5.log
cwd=. env={} command=GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; exit=0; log=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/ci-jobs/windows-lane-windows-lane-step-6.log
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1471 wait_timed_out=0 run_start_load=14.99 run_max_load=19.97 run_mean_load=18.07 run_readings=8 wait_first_load=59.37 wait_max_load=59.37 wait_mean_load=36.69 wait_readings=50 read_errors=0
```

windows_reach: none (separate credential-provider and native Windows-list import closures, default and integration tags, CGO_ENABLED=0)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

A PASS authorizes PR opening. Merge requires green CI / required and success of the deferred native Windows job on the PR head.

## Landing-only obligation

PENDING actual-main landing: the merge owner must notify gascity/pm with the final main SHA, full script targets, all controls, the reviewed 47 named kills and three required plants, and proof that the landed feature changes neither .github nor scripts/cipolicy/policy.go. PM independently verifies main before releasing ga-12r5saqd. A PR, a gate PASS or a blocked work-record close does not release it. Native Windows runtime evidence remains F1/ga-ddrr0428 scope.

## Retained evidence

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence/remote","gate_base":"5fbb9d20a0de6368a97511a5cab37ea10db7d931","gate_head":"62df0b6ee07e7c67db0761be95d0f53d8d1f452e","admission":{"class":"remote","floor_gib":25.0,"free_gib":61.98965835571289,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"5fbb9d20a0de6368a97511a5cab37ea10db7d931","head":"62df0b6ee07e7c67db0761be95d0f53d8d1f452e","merge":"1795ab05f6eb7b9c41b443464a6da6bc49cea315","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"c99789047126b4dd39120ac62c794c62604746dc3d710ad215c970df5970b903"},"test_exec_bep":{"unit":{"results":433,"remote_executed":433,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13285.284,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":52.117,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=45.11 load5=60.70 load15=31.73 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=7 max_load1=45.11 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.14 55.55 30.93 8/981 55192"],"window":{"readings":7,"max_load1":"45.11","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":48280}},"log_dir":"/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":65.09,"run_max_load":60.68,"run_mean_load":53.92,"run_readings":10,"wait_first_load":77.68,"wait_max_load":83.26,"wait_mean_load":75.61,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":96},"top_level_counts_by_reason_class":{"other":256,"environment-absence":49},"tests":{"elided_array":{"items":610,"bytes":258348}}},"test_cmd":{"elided_array":{"items":5,"bytes":2379}},"test_counts":{"PASS":163465,"FAIL":0,"SKIP":624},"diff_tests_executed":"diff_tests_executed:\n  TestWindowsNativePromptStepContract PASS (unit-db0feb4ad70da6248282.log)\n  TestWindowsNativePromptStepPolicyControls PASS (unit-271bc77ad6715453dfe1.log)\nGATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name\n"}
```

Artifact root: `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp`. Full logs remain under the canonical execution directory.
Full exact phase command argv retained: 84 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/actual-c3-commands.json; SHA256 6d1e685bbcccaeaf0a7af197a5d0a586d66a39379d044e18714486bd99dd2b07.
Full canonical execution retained: 6154 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence/execution.json; SHA256 506068fb95177266c2c3b7a95cd6d3d9a6c72142688dc88142d151c2104ad0c5.
Full native steps and load retained: 1082 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence/remote/floor-topup.json; SHA256 3f34c11b2602aca4e25e4ee37da5a05df1ea503ae48fdae77cbb6c5f71142f15.
Full skip proof retained: 63 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/skip-proof-summary.json; SHA256 ac5b4a645a658762ce1a2f0b4fbb4efd1d748bf2582a3db1ca6735ca4c0fb465.
Full farm BEP audit retained: 87 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/farm-bep-audit.json; SHA256 6fa90fc3790e88d69ed79f717432a443a1dfc45fd1499185cf549658053d67a4.
Full CI accounting retained: 48 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/ci-accounting-approved.json; SHA256 6f5dbb2fd237ae60130866f78a9a658297a6dc48adf6d8764dcb61cd800bdf1d.
Full acceptance map retained: 26 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/acceptance-map.json; SHA256 b6ce406161bda44fda976b7c667c3df438c48df588540b630a6c54274a91ee7a.

prepush_suite: skipped
prepush_suite_c3_evidence: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-abdfoczp-20261206.6fu2rylp/runs/ga-abdfoczp.c3/evidence
