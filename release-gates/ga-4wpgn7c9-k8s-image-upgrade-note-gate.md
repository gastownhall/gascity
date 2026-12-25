# Kubernetes agent image upgrade note release gate

**Verdict:** **PASS**

Evaluated 2026-12-14T23:03:14.631293+00:00 for `ga-4wpgn7c9`. PASS authorizes PR publication. MPR must require CI / required and each deferred job to be green on the final head before merging.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Review ga-brnxoo46 PASS pins the exact source below; commit object independently resolved. No carried or reviewer-added patch. |
| 2 | Acceptance criteria met | PASS | One +14-line bullet in CHANGELOG.md, under Unreleased / Upgrading Notes. Names symptom/cause, numeric-image rebuild and explicit run_as_user remedies, environment overrides and legacy LINUX_USERNAME restriction; code/config/default images independently checked on merged main. Existing credit form and whitespace verified; docs sync passed in the fresh suite. |
| 3 | Tests pass | PASS | Fresh full-suite remote-exec: 166926 PASS / 0 FAIL / 630 SKIP; all five phases, measured latency and native floor complete. No diff-owned tests. All six required leaf jobs accounted below. |
| 4 | No unresolved HIGH findings | PASS | Review has zero unresolved HIGH, style or security findings. |
| 5 | Final branch clean | PASS | Isolated branch at exact reviewed source plus one record-only child; active hooks and clean post-commit status enforced by publication guards. |
| 6 | Merge state recorded; builds | PASS | Clean merged tree below; Bazel build/nogo //... passed 1531 targets, 29029 actions, 62.110s. No rebase or conflict resolution. |
| 7 | Single feature theme | PASS | Exactly one source commit / one file /14 added lines, solely the Kubernetes image upgrade note. Scope guard accepted ga-4wpgn7c9 and ga-6igk5ra8; no stack/cascade/internal-doc contamination. |

```text
deploy_mode: remote
base_branch: main
base_ref: origin/main
push_remote: fork
reviewed_source: 044b4e4d65b32a84f5f57d4484ec30a619274e83
merge_state: clean (origin/main@7f676b7640b057faa05638707dca3a64309833cd)
gate_base_kind: current-tip
gate_base: 7f676b7640b057faa05638707dca3a64309833cd
gate_head: 044b4e4d65b32a84f5f57d4484ec30a619274e83
merge_validation_head: af34c78a2b2cfafa657e451bed78db1a29697eff
gate_tree: 191d862dc499b7516b603b5d6fd0efcf53b71921
merge_validation: actual clean merge built and gated; docs/merge-time-guarantee.md governs later base movement
policy_lane: make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix'; four make-check shell guards; PASS in own fresh view
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback' then git diff --exit-code; PASS in own fresh view
format_lane: run-pinned-lint.sh -- make fmt-check; PASS, pin/resolved2.14.0, mismatch=false
fast_lane: PASS 2026-12-14T22:29:25.049567+00:00 before runtime/setup/suite
known_red_precheck: explicit --rig gascity, exit0 (retained output)
heavy_mode: none
test_cmd_scope: full-suite
test_exec_mode: remote-exec
wrapper_mode: PASS-THROUGH, not a clean-environment isolation claim; remote actions independently verified by BEP
test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.2ZD5BFN4/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'
criterion3_valid: true
test_counts: PASS=166926 FAIL=0 SKIP=630
diff_tests_executed: none (CHANGELOG.md only; no diff-owned tests)
waiver_ref: none
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3/evidence/remote/logs
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no windows-tagged owned test)
skip_justification: all inventoried and native-floor skipped names map to unchanged sites; no Go/test/shared-helper/module-input/CI/test-target/census change. Full site proofs and original inventory retained by pointer.
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.2ZD5BFN4 7f676b7640b057faa05638707dca3a64309833cd 044b4e4d65b32a84f5f57d4484ec30a619274e83 fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs need a status
ci_required_accounting:
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.2ZD5BFN4 7f676b7640b057faa05638707dca3a64309833cd 044b4e4d65b32a84f5f57d4484ec30a619274e83 fork; exit0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/ci-required-triggers.txt
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/ci-required/runner-policy.outputs python3 .github/workflows/scripts/runner_policy.py; exit0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/ci-required/runner-policy.log; nonempty GITHUB_OUTPUT /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/ci-required/runner-policy.outputs
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | cwd=.: GOOS=windows go build ./...; cwd=.: GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; cwd=tools/nogo: GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...; cwd=.: GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; exit0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/ci-required/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; own Windows test-binary closure from both workflow package lists and explicit herdr prompt-suffix step, exit0: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/ci-required/windows-native-closure.txt; reached paths=none; vet results=[]; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/ci-required/windows-native-reach.json
windows_reach.credential-provider-windows: none (official helper exit0, extra metadata for NOT-TRIGGERED job)
windows_reach.windows-lane-test: none (own Windows test-list plus explicit herdr package closure, exit0)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
```

The named-image-user refusal and its `CreateContainerConfigError` symptom are source-derived inference from Kubernetes' [non-root verification](https://raw.githubusercontent.com/kubernetes/kubernetes/master/pkg/kubelet/kuberuntime/security_context_others.go) and [container config error propagation](https://raw.githubusercontent.com/kubernetes/kubernetes/master/pkg/kubelet/kuberuntime/kuberuntime_container.go), independently read during this gate. This is not a live-cluster test. The original contributor PR was not opened or read by this deployer.

The CHANGELOG content was checked directly; docsync does not assert these prose claims. No Mintlify page, generated reference, navigation, diagram, code fence or executable source was changed. Builder/reviewer cached or focused runs are inputs only and were not credited as the fresh C3 evidence.

Exact canonical launch:

```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3 --key 191d862dc499b7516b603b5d6fd0efcf53b71921 -- env GC_GATE_REMOTE_ENABLED=1 ISOLATED_TEST_MIN_FREE_GB=45 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-4wpgn7c9 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.2ZD5BFN4 --base 7f676b7640b057faa05638707dca3a64309833cd --bead-json /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/bead-before-c3.json --owned /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3/evidence
```

Actual per-phase command records:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

Load observations (ordinary bounded waits may time out; the measured latency leg has its own clear probe):

```text
c6-output.txt: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
fast-format-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.91 run_max_load=10.95 run_mean_load=10.43 run_readings=7 wait_first_load=10.91 wait_max_load=10.91 wait_mean_load=10.91 wait_readings=1 read_errors=0
fast-policy-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=9.52 run_max_load=10.93 run_mean_load=10.93 run_readings=1 wait_first_load=9.52 wait_max_load=9.52 wait_mean_load=9.52 wait_readings=1 read_errors=0
fast-drift-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.75 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.75 wait_max_load=10.75 wait_mean_load=10.75 wait_readings=1 read_errors=0
runtime-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.51 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.51 wait_max_load=10.51 wait_mean_load=10.51 wait_readings=1 read_errors=0
c3-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=9.60 run_max_load=13.72 run_mean_load=8.65 run_readings=45 wait_first_load=9.60 wait_max_load=9.60 wait_mean_load=9.60 wait_readings=1 read_errors=0
```

Native floor load:

```json
{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":7.04,"run_max_load":9.23,"run_mean_load":8.41,"run_readings":6,"wait_first_load":7.04,"wait_max_load":7.04,"wait_mean_load":7.04,"wait_readings":1,"read_errors":0}
```

Compact canonical execution metadata:

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3/evidence/remote","gate_base":"7f676b7640b057faa05638707dca3a64309833cd","gate_head":"044b4e4d65b32a84f5f57d4484ec30a619274e83","admission":{"class":"remote","floor_gib":25.0,"free_gib":62.09601974487305,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"7f676b7640b057faa05638707dca3a64309833cd","head":"044b4e4d65b32a84f5f57d4484ec30a619274e83","merge":"af34c78a2b2cfafa657e451bed78db1a29697eff","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"53aa4038022998144e446c2780c70cbed38038a65627eda1d69260ba20f8485f"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":15284.796,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":79.148,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=64.49 load5=92.82 load15=52.56 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=46.18 load5=86.81 load15=51.44 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=7 max_load1=46.18 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.45 79.10 50.00 6/915 40763"],"window":{"readings":7,"max_load1":"46.18","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43740}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":7.04,"run_max_load":9.23,"run_mean_load":8.41,"run_readings":6,"wait_first_load":7.04,"wait_max_load":7.04,"wait_mean_load":7.04,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":219989}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":166926,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed: none (no diff-owned tests)\nGATE_TEST_EVIDENCE_RESULT ok: the diff owns no test\n"}
```

Full evidence stays outside the PR:

Full execution.json retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3/evidence/execution.json; SHA256 3ba546fa6cc0026856c9898671012c1188a6c24c905cc8c7232da725122bfa85.

Full whole log reader retained: 6 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/reader-whole.txt; SHA256 b571b414649a14fd937e5a73324abedfb5c6b429ff3348691ed8c673764248ff.

Full raw log/XML manifest retained: 10756 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/retained-artifacts-manifest.json; SHA256 69233c6bd0e9dc5636baffc239328ad7d63086e21100dcabc4acb7c74aa4980a.

Full ordinary skip-site proof retained: 307 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/skip-sites-proof.txt; SHA256 c5f0442a05d7c0edf1b1e113dc00357f1678232cab2adecce75c9802a64b97d3.

Full common skip-site proof retained: 15 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/skip-common-sites-proof.txt; SHA256 bf8b5cdaf59cdf1a025703ea1af140dbf065b61760fc1ce4a30995f35a139bde.

Full skip acceptance retained: 307 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/skip-acceptance.json; SHA256 33e7e907ef9b013f87cc43ea1425a2392ead95f43fb713f57df0c5f191aa19fc.

Full acceptance evidence retained: 31 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/acceptance-evidence.json; SHA256 27514e026e008781fb860efe217c0aa9b4f56af9acba25957e75600e8d7c97a9.

Full source scope proof retained: 7 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/ancestry-proof-result.json; SHA256 01dec15b9a803e6aa9944fd40c3fefc9415f80329d8b85cd635d6ea98077dd80.

Full CI-required closure retained: 17 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/ci-required-triggers.txt; SHA256 2d9e21a641b7ba2c22a3ce1c56a8f405541038c5547dc494c55683dbc5a6e8d3.

Full CI job commands/results retained: 6 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/ci-required/accounting.txt; SHA256 d2d6ffbbda9a89e2974d7b5329977dc068af282487a4fd382a80dd138e3e2760.

Full Windows own closure retained: 40 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-4wpgn7c9-n217rcto/ci-required/windows-native-reach.json; SHA256 9416d5b66c9dcb8177aaf1d36b09fb90747336e4aeafd99eaa1efa41d92893bc.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-4wpgn7c9.c3/evidence
