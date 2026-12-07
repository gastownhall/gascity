# Native Windows provider initialization release gate

**Verdict:** **PASS**

Deploy bead: ga-dj8569x1. Build: ga-bu9gyjjq. Review: ga-d6t9e152.
Recorded: 2026-12-01T22:06:45.028802+00:00
Reviewed source: 50bd81fdf606a7e1f26bc190d8de805f5944d97c
gate_base: 3d1b92f9f555517b83f50d2613fdd8b8fdbc4142
merge_head: 70f626fc1414e42d9183db4aead9a8921b321167
merge_state: clean (origin/main@3d1b92f9f555517b83f50d2613fdd8b8fdbc4142)
gate_base_kind: current-tip
merge_validation: merged result built and vetted on the pinned base; no rebase performed
gate_merge_ref: refs/gate/ga-dj8569x1/merge (retained immutable audit ref)
DEPLOY_MODE: remote; BASE_BRANCH: main; PUSH_REMOTE: fork

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — closed review ga-d6t9e152 explicitly passes the resolved source above; no carryover or source repin. |
| 2 | Acceptance criteria met | PASS — four new Linux owners and all76 subtests pass in BOTH canonical unit and integration-package output; guard and three unchanged controls also pass. Independent pinned-base/head Windows source type-check has no new error and none in a changed file; limitations recorded below and carried into the PR body. |
| 3 | Tests and required-job accounting | PASS — canonical full suite, measured latency, all16 native floor steps, complete skip proof and all six required leaf jobs accounted. Native Windows runtime job remains deferred to PR CI. |
| 4 | No unresolved HIGH finding | PASS — reviewer records zero HIGH/major findings; minor diagnostic/comment observations do not block. |
| 5 | Final branch clean | PASS — clean before the sole gate-record addition; publication verifies the isolated committed branch is clean. |
| 6 | Merge state and build/vet | PASS — clean merge onto the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... passed with nogo (1505 targets,157.675s). |
| 7 | Single feature theme | PASS — two reviewed commits, six cmd/gc files,+890/-53; one native provider initialization/dispatch parity change. |

```text
acceptance_map: source gates present on pinned main; configured proxied idle timeout/refusals, exclusive anchor and safe release, project-identity argv/environment plan and GC_BIN executable predicate match the real shell oracle. All76 subtests pass in each Linux configuration; no owner SKIP/FAIL. Init ordering, owned-process cancellation/WaitDelay2s and Windows executable predicate wiring were read in the Windows glue. Eleven strict mirror markers and pinned script hashes checked by the guard. No script, guard checker, SDK export or new dependency changed.
runtime_proof: TestNativeBd{InitArgv,FreshDirAnchor,ProjectIdentity,GCBinGuard}FollowsTheScript: 20+21+8+27 cases; Linux helpers and real shell-script oracles. Separate acceptance reader verifies these plus TestNativeBdProviderMirrorsTheScript and the three required existing controls by name in both unit and integration-package logs.
windows_source_typecheck: prescribed go/packages kit, GOFLAGS=-mod=readonly GOPROXY=off go run ./zz_wincheck ./cmd/gc, source target windows/amd64 with tests included; base/head comparison PASS. Base unique diagnostics=0; head=0; no new or changed-file diagnostic. Tool SHA256 aa99d0b68d4a295b1111a724e1e6cb66c336942b1cb18b214e026844439a6533.
proof_limits: Windows glue only source-typechecked and inspected; no clean Windows build or Windows runtime verification claimed. Windows/Darwin CI commands compile only (-exec /bin/true); no binary ran on either platform here. This change pins the shared-server off for both the proxied bd init child (nativeBdInitRunEnv) and the project-identity child; only the non-init scope_pins_shared_server_off branch remains pending in sibling ga-dio5jg1p. Contract7 limitations must appear in the PR body.
certified_source_scope: this gate certifies 50bd81fd; it predates 8c31e63 and its TestNativeBdInitRunEnvPinsProxiedInit, so the merged head is validated by PR CI.
build_vet: bazel build --config=remote-exec --noremote_local_fallback //...; exit0; /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/c6/output.txt
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; PASS
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; PASS
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback", then git diff --exit-code; PASS
complexity_zero_growth: form(ii) PASS. Pinned base and merge complexity-check have identical baseline-red rows; COMPLEXITY_BASE_REF=3d1b92f9f555517b83f50d2613fdd8b8fdbc4142 make complexity-diff prints no threshold changes. Baseline file untouched.
fast_lane: PASS 2026-12-01T20:22:32Z merge_head=70f626fc1414e42d9183db4aead9a8921b321167; before suite setup/wait/launch; each lane in its own fresh view through gate-base.sh run.
known_red_precheck: proceed reason=nothing-known-red; tracked routed-test-row guard passes on merge.
heavy_mode: none
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_runner: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.8Ee2NW --base 3d1b92f9f555517b83f50d2613fdd8b8fdbc4142 --bead-json /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence; exit0
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence/remote/logs
test_counts: PASS=160784 FAIL=0 SKIP=618 (top-level result lines summed per job, not unique tests)
diff_tests_executed:
  TestNativeBdFreshDirAnchorFollowsTheScript PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-5a9df316125cd0aeff2e.log)
  TestNativeBdGCBinGuardFollowsTheScript PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-f679cd2551fcc64525aa.log)
  TestNativeBdInitArgvFollowsTheScript PASS (integration-packages-75af79934639abaae69c.log, unit-cd6930bb0d0da8646500.log)
  TestNativeBdProjectIdentityFollowsTheScript PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-10cc7795c0ec199a5530.log)
GATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name
skip_justification: no diff-owned SKIP; 676 inventoried events, 331 unique source sites all UNCHANGED (line_in_hunk=no, func_touched=no). Both cmd/gc SHARED-HUNKS answered: new nativeInit* test helpers are confined to the four new owners; mirror pin maps are confined to their guard. Every remaining cmd/gc skip measured at the pinned base in matching remote unit/integration configurations and the exact native-floor command and environment scrubber. Production native helpers have Windows-only production callers; no other package imports the main package. Complete reasons, ambiguous-site resolutions and comparison reports retained.
unit //cmd/gc:gc_sim_exec_test: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit //cmd/gc:gc_test: COMPARE-SUMMARY head_skips=189 judged=189 pre-existing=189 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages //cmd/gc:gc_test: COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a08)
integration-packages //cmd/gc:gc_test: COMPARE-SUMMARY head_skips=68 judged=68 pre-existing=68 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
native native-cmd-floor: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
Manual reason binding: one concurrent internal/dispatch TestCrashInjectionCallBudgetMolecule/fail skip had an empty parsed reason; its printed call_budget_test.go:537 reason was recovered from the raw CONT context, matched to the identical literal t.Skip at base/head, and its whole function/site verified UNCHANGED. Original raw event/log preserved; manual-skip-reason-bindings.json records the binding.
latency_measurement: prescribed attempt2 measured PASS, clear probe throughout, max_load1=18.38<threshold50,0/7 over-threshold readings. Attempt1 also printed both PASS but became busy (max53.87,3/10 over); retained as context, never credited. Retired farm seconds108.258; no failed test repaired.
failure_attribution: none
waiver_ref: none (gascity has no waiver path)
ci_lane_run: n/a (no CI job/matrix/timeout/required-check config change)
platform_lane_log: n/a (no Windows-only diff-owned test)
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.8Ee2NW 3d1b92f9f555517b83f50d2613fdd8b8fdbc4142 50bd81fdf606a7e1f26bc190d8de805f5944d97c fork; exit0; 6 LEAF jobs.
ci_required_workflow_blob: 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1
ci_required_accounting:
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-dj8569x1.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; actual exit0 in detached sweep /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.ci-required/ci-required-sweep; /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.ci-required/runner-policy.rc
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.8Ee2NW 3d1b92f9f555517b83f50d2613fdd8b8fdbc4142 50bd81fdf606a7e1f26bc190d8de805f5944d97c fork; actual exit0; /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.ci-required/closure.txt
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | Exact merged workflow Windows allowlist build/test-compile, Windows nogo analyzers build/test-compile, all-package Darwin build/test-compile; actual exit0 in sequential detached sweep /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.ci-required/ci-required-sweep; load-gate/isolation/fresh-tree wrappers; /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.ci-required/ci-required-sweep.output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Resolved runner blacksmith-4vcpu-windows-2025. Own Windows native allowlist test-binary import closure has no changed input; /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.ci-required/windows-native-reach.txt
windows_native_reach: none
windows_reach: windows-lane-test => none (own native test-binary import closure checked)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
docs/PROJECT_MANIFEST.md is absent; supplied release criteria, TESTING.md and actual merged workflows govern.
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
floor_load_threshold: 15
floor_load_waited_seconds: 600
floor_load_wait_timed_out: 1
floor_load_run_start_load: 53.44
floor_load_run_max_load: 52.41
floor_load_run_mean_load: 46.23
floor_load_run_readings: 12
floor_load_wait_first_load: 37.24
floor_load_wait_max_load: 64.71
floor_load_wait_mean_load: 47.14
floor_load_wait_readings: 21
floor_load_read_errors: 0
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8Ee2NW head=70f626fc1414 tree=3170b80647c3 dir=/var/tmp/gc-fresh-tree.Zagdmq modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.8Ee2NW,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=3d1b92f9f555517b83f50d2613fdd8b8fdbc4142 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Zagdmq
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8Ee2NW head=70f626fc1414 tree=3170b80647c3 dir=/var/tmp/gc-fresh-tree.h3UbGD modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.8Ee2NW,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=3d1b92f9f555517b83f50d2613fdd8b8fdbc4142 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.h3UbGD
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8Ee2NW head=70f626fc1414 tree=3170b80647c3 dir=/var/tmp/gc-fresh-tree.Lwu2iq modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.8Ee2NW,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=3d1b92f9f555517b83f50d2613fdd8b8fdbc4142 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Lwu2iq
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8Ee2NW head=70f626fc1414 tree=3170b80647c3 dir=/var/tmp/gc-fresh-tree.mgfVTz modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.8Ee2NW,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=3d1b92f9f555517b83f50d2613fdd8b8fdbc4142 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.mgfVTz
CI_JOB runner-policy start=2026-12-01T22:03:31Z
CI_JOB runner-policy PASS end=2026-12-01T22:03:32Z
CI_JOB windows-lane start=2026-12-01T22:03:33Z
CI_JOB windows-lane PASS end=2026-12-01T22:06:27Z
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8Ee2NW head=70f626fc1414 tree=3170b80647c3 dir=/var/tmp/gc-fresh-tree.rjPGPC modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.8Ee2NW,bazel-out
GATE_BASE_RECORD base=3d1b92f9f555517b83f50d2613fdd8b8fdbc4142 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.rjPGPC
LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=54.08 run_max_load=62.50 run_mean_load=57.28 run_readings=5 wait_first_load=105.89 wait_max_load=105.89 wait_mean_load=87.66 wait_readings=21 read_errors=0
```

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence/remote","gate_base":"3d1b92f9f555517b83f50d2613fdd8b8fdbc4142","gate_head":"50bd81fdf606a7e1f26bc190d8de805f5944d97c","admission":{"class":"remote","floor_gib":25.0,"free_gib":79.48555755615234,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"3d1b92f9f555517b83f50d2613fdd8b8fdbc4142","head":"50bd81fdf606a7e1f26bc190d8de805f5944d97c","merge":"70f626fc1414e42d9183db4aead9a8921b321167","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"f450bb81be2536c8c892d6512760e0a2ca259f66974f7a9a76d38c15ec0fbd81"},"test_exec_bep":{"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":14397.987,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":108.258,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=69.76 load5=94.60 load15=64.76 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=49.96 load5=88.47 load15=63.38 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=10 max_load1=53.87 over_threshold=3 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 53.42 82.36 62.69 49/1702 58023"],"window":{"readings":10,"max_load1":"53.87","over_threshold":3,"threshold":50}},{"attempt":2,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":53.167,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=18.38 load5=7.34 load15=5.97 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=7 max_load1=18.38 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 15.36 7.85 6.19 11/1109 55992"],"window":{"readings":7,"max_load1":"18.38","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":108.258,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":53.44,"run_max_load":52.41,"run_mean_load":46.23,"run_readings":12,"wait_first_load":37.24,"wait_max_load":64.71,"wait_mean_load":47.14,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216103}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":160784,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestNativeBdFreshDirAnchorFollowsTheScript PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-5a9df316125cd0aeff2e.log)\n  TestNativeBdGCBinGuardFollowsTheScript PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-f679cd2551fcc64525aa.log)\n  TestNativeBdInitArgvFollowsTheScript PASS (integration-packages-75af79934639abaae69c.log, unit-cd6930bb0d0da8646500.log)\n  TestNativeBdProjectIdentityFollowsTheScript PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-10cc7795c0ec199a5530.log)\nGATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name\n"}
```

Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence/execution.json; 6116 lines; SHA256 a4259e3f808800becbc6f05a8fb149eb858aa14bc0bc39be08b433e5db5278d6.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence/remote/floor-topup.json; 1074 lines; SHA256 6f1e2503b1dbea76cd23ca757f9dad9745daf3426ff0b88e9e9ab5aa3ffa2c60.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence/remote/latency-leg.json; 95 lines; SHA256 8ead0bdb264827fa5e5c1bc7a63403b13a3da5f12e90ff7b898e7cd6cd280504.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/acceptance-by-name.txt; 14 lines; SHA256 5a97947aa789e3eaf23bd3cece4b022e161a407980acae6a88d4572b5a890834.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/owned-subtests.json; 22 lines; SHA256 36135f7bd35baaca16f92e4ef4149427b66d0540b236e51c82dbd7d2f145e1b8.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/skip-sites.txt; 360 lines; SHA256 ae2ba695717d970a0839aaad103190c78bf65ff5a106a793e03280cb1b517c2b.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/skip-site-resolution.json; 515 lines; SHA256 0c7e2610b1ace4ee931d1aa7a34c56356182d020f76e7bafc487a163fb21f3c2.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/complete-skip-inventory.json; 5416 lines; SHA256 ec617e4b2a78b67d043d77900c8cb4bfb99590958c5e9dd671c127636b01668b.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/native-helper-production-reach.json; 22 lines; SHA256 a636c1243f8be4d6098fb134fbd443e143a36dee62e91ce6615ea38dbd53b49f.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/skip-proof-summary.txt; 7 lines; SHA256 35051df810ab95c77e38410484fa0f71b02c35356004c9051f81a2681f546d96.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/base-controls-2/results.json; 64 lines; SHA256 916ccf5d0921d5e5485fa81b9d09875a760e8ed1eb0e29f2d0a7758325790822.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/windows-typecheck/base.json; 25 lines; SHA256 a6a198f4406365c4b6d9b3e1535971ea2d7d9b7468488bcebe450b780e068ffc.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/windows-typecheck/head.json; 25 lines; SHA256 b73eb8169d35f866fe781db2dcf54188087efe46dfe435ff663543cbd3d0517a.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/complexity-base.log; 280 lines; SHA256 e65d1acd1cdcaeb454729f5abaaa3495a2dccc2a5a3b8e7cd0648fa626de302a.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/complexity-head.log; 280 lines; SHA256 e65d1acd1cdcaeb454729f5abaaa3495a2dccc2a5a3b8e7cd0648fa626de302a.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/complexity-diff.log; 2 lines; SHA256 5f94821c23a32d5fb06a281b69bea7350fc5c3bd431c0f9ce369ef9daf48b231.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.ci-required/closure.txt; 17 lines; SHA256 b8aba60da8dd8248a64603211573a10b693efffdc09d8d5dae87d2c63fcb4d4e.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.ci-required/accounting.json; 40 lines; SHA256 b7a758403196828314f563a8d5afa36b5da13684bd6d3942c2c01196e9685c50.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.ci-required/ci-required-sweep.output.txt; 364 lines; SHA256 812c6bd8174d1c117e90f1d75f419e902e6a869f2774799d4d4cb5ecd1d96bca.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/skip-comparisons/integration-packages-gc_test.txt; 70 lines; SHA256 1c8f45612d2b97c8bc0a2739923a432ccab98d10fac0c698204bbd98ec5695ba.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/skip-comparisons/native-native-cmd-floor.txt; 37 lines; SHA256 20718ca174b4326e6dd20863f0f9837d3b040471accf063729bc34d9f9935a52.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/skip-comparisons/unit-gc_sim_exec_test.txt; 5 lines; SHA256 ef49d3c563963ca2d8c38c975f98eb4714e62f131e7bcf7063e44bf9cf2ef393.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/skip-comparisons/unit-gc_test.txt; 190 lines; SHA256 4058848b85e46b2974f4325fd94cb68049f26f26e91b4459f7c3751cc23e1671.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/extra-base-controls/results.json; 25 lines; SHA256 e6de689ac9e48ab7f7ae0b4baba263d4ce9e66741eb6a3bee4c245904dbc85a6.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.context/manual-skip-reason-bindings.json; 16 lines; SHA256 47298a8fc839f12c6ea8c0423fdbf762070312d933b1f31a075b0c03497cf6b2.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-dj8569x1.c3/evidence
