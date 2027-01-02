# Release gate: caller-selected test log retention

**Verdict:** **PASS**

This gate authorizes opening the PR. Merge remains subject to the PR head's required CI and merge authority.

- Deploy bead: `ga-a2t92pnj`; review: `ga-b2ui2r91`; build lineage: `ga-8i637e`, `ga-0jink1j0`.
- Reviewed source: `978df2794bf65a4aed17ce16a3d1d0c52453dec1`.
- Gated base: `origin/main@cee4ff2c2a5a9fc2e9bf7347d0c957c623be3926`.
- Gated merge: `b68d7cc2ba6b953d7a1f7ca918a1fc1ab2919cf0`; tree `71d558106356b0e46d49401b8c1e18df06d63179`.
- Evaluated: 2026-12-28T13:23:34.692481+00:00.
- Deploy mode: `remote`; destination: `deploy/ga-a2t92pnj-gate` on `fork`.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Live review bead records `verdict: pass` on the exact reviewed source; no open HIGH findings. |
| 2 | Acceptance criteria met | PASS | C1–C6 mapped below; all three diff-owned tests passed by name in the full suite. |
| 3 | Tests and required jobs accounted | PASS | Five fresh farm phases, native floor and six-leaf CI accounting below. No failure attribution or waiver. |
| 4 | No HIGH review findings open | PASS | Reviewer reports no blocking style/security/spec finding; one non-blocking nested-make hardening suggestion. |
| 5 | Final branch clean | PASS | Source and merge scratch clean before publication; only this gate record is added by the publish commit. Post-commit cleanliness is verified before push. |
| 6 | Merge state recorded and builds | PASS | Clean merge at the pinned base; full `bazel build --config=remote-exec --noremote_local_fallback //...` returned 0; policy nogo/lint/vet also passed. |
| 7 | Single feature theme | PASS | Four files implement/test caller-selected per-shard log retention and its resource census; no unrelated feature or internal agent configuration. |

merge_state: clean (origin/main@cee4ff2c2a5a9fc2e9bf7347d0c957c623be3926)
gate_base_kind: current-tip
merge_validation: merge result was built and tested; subsequent base movement and conflicts belong to merge time.

## Acceptance evidence

- C1 caller directory survives `env -i`: `TestTestFastParallelForwardsCallerLogDir/caller_dir_survives_env_-i` PASS.
- C2 successful runs retain caller logs: `TestLocalParallelKeepsACallerSuppliedLogDir` PASS; the caller branch disables directory cleanup.
- C3 empty/unset preserves temporary cleanup: forwarding test unset subtest PASS; retention test pins the `mktemp` branch and guarded cleanup.
- C4 sibling targets inspected: cmd-gc-process-parallel, integration and full invoke the runner without `TEST_ENV` and inherit the directory directly.
- C5 unrelated ambient variables remain excluded: `TestTestFastParallelUsesSanitizedEnvironmentAndMachineAwareConcurrency` PASS, including sentinel exclusions.
- C6 stale `*.failed` marker cleanup is distinguished from directory removal; the retention test still enforces one guarded directory removal.

## Full-suite evidence

test_cmd_scope: full-suite
test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=40 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_MIN_FREE_GB=40 ISOLATED_TEST_BEAD=ga-a2t92pnj GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-a2t92pnj.tnygnz_7 --base cee4ff2c2a5a9fc2e9bf7347d0c957c623be3926 --bead-json /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence` (detached canonical runner, exit 0).
phase_commands: unit=`make -k check` (shell guards plus `bazel test //...`); acceptance=`bazel test $BAZEL_FLAGS --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests`; integration-packages=`bazel test $BAZEL_FLAGS --config=integration //test:integration_packages`; integration-full and integration-latency split `//test/integration:integration_test` using the canonical latency registry and worker probe. Each test command and BEP predicate exited 0; exact flags and latency selection are retained below.
test_counts: {"FAIL": 0, "PASS": 171990, "SKIP": 627}
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/remote/logs
tests_green: true
heavy_mode: none
failure_attribution: none
waiver_ref: none
ci_lane_run: n/a (no CI workflow/job/matrix/timeout/required-check change)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
policy_attribution: none
skip_justification: Unchanged platform, opt-in, subprocess-helper and provider feature/environment guards. The native floor rechecked every environment-absence selection; all 14 steps completed rc0. All reported sites are outside hunks, no shared Go helper changed, and all owned tests passed. All individual reasons/sites are retained in all-skip-reasons-with-sites.json. The diff forwards only LOCAL_TEST_LOG_DIR on the POSIX fast-parallel recipe, which does not decide these guards.

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/remote/logs logs=608 logs_with_results=534
test_counts: PASS=171990 FAIL=0 SKIP=627
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+62 more)
diff_tests_executed:
  TestLocalParallelKeepsACallerSuppliedLogDir PASS (unit-9f907e0fea7ca680f21c.log)
  TestTestFastParallelForwardsCallerLogDir PASS (unit-db0feb4ad70da6248282.log)
  TestTestFastParallelUsesSanitizedEnvironmentAndMachineAwareConcurrency PASS (unit-ee115c844954da53d34d.log)
GATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name
```

Exact phase flags (each command exited 0; BEP predicate exited 0):

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

All farm results ran remotely on attempt 1 inside their phase windows with neither cache flag. The independent retained-log reader returned 0. Counts are top-level terminal lines summed across jobs; repeated tests count once per job.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/remote","gate_base":"cee4ff2c2a5a9fc2e9bf7347d0c957c623be3926","gate_head":"978df2794bf65a4aed17ce16a3d1d0c52453dec1","admission":{"class":"remote","floor_gib":40.0,"free_gib":55.906951904296875,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"cee4ff2c2a5a9fc2e9bf7347d0c957c623be3926","head":"978df2794bf65a4aed17ce16a3d1d0c52453dec1","merge":"b68d7cc2ba6b953d7a1f7ca918a1fc1ab2919cf0","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"7f6d441dc324b115a398b56d4a0829ef1307088d7a9902a980762b2e9177b94f"},"test_exec_bep":{"unit":{"results":454,"remote_executed":454,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":11960.223,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":51.092,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=52.24 load5=31.58 load15=13.25 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=44.20 load5=30.54 load15=13.11 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=44.20 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.21 28.56 12.91 10/979 43710"],"window":{"readings":6,"max_load1":"44.20","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44792}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":13.97,"run_max_load":24.43,"run_mean_load":22.24,"run_readings":11,"wait_first_load":13.97,"wait_max_load":13.97,"wait_mean_load":13.97,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":508,"environment-absence":103},"top_level_counts_by_reason_class":{"other":253,"environment-absence":56},"tests":{"elided_array":{"items":611,"bytes":222466}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":171990,"FAIL":0,"SKIP":627},"diff_tests_executed":"diff_tests_executed:\n  TestLocalParallelKeepsACallerSuppliedLogDir PASS (unit-9f907e0fea7ca680f21c.log)\n  TestTestFastParallelForwardsCallerLogDir PASS (unit-db0feb4ad70da6248282.log)\n  TestTestFastParallelUsesSanitizedEnvironmentAndMachineAwareConcurrency PASS (unit-ee115c844954da53d34d.log)\nGATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name\n"}
```

## Fast lane, build and host load

build_cmd: `bazel build --config=remote-exec --noremote_local_fallback //...` — exit 0.
format_lane: `bazel test --config=remote-exec --noremote_local_fallback //:go_format_test` — exit 0.
policy_lane: `make lint check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks` — exit 0.
drift_lane: `BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync` followed by `git diff --exit-code` — exit 0.
The fast lane completed before the suite, each lane in its own fresh view with the pinned base. Native floor load and remote admission are in the compact execution record.

```text
c6: GATE_RUN_EXIT rc=0 state=complete
fast-format-resumed: GATE_RUN_EXIT rc=0 state=complete
fast-format-resumed: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-a2t92pnj.tnygnz_7 head=b68d7cc2ba6b tree=71d558106356 dir=/var/tmp/gc-fresh-tree.QcliCi modified=0 untracked=0 ignored=0 ignored_names=-
fast-format-resumed: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1804 wait_timed_out=1 run_start_load=49.73 run_max_load=48.11 run_mean_load=48.11 run_readings=1 wait_first_load=59.18 wait_max_load=60.83 wait_mean_load=51.88 wait_readings=61 read_errors=0
fast-policy-resource: GATE_RUN_EXIT rc=0 state=complete
fast-policy-resource: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-a2t92pnj.tnygnz_7 head=b68d7cc2ba6b tree=71d558106356 dir=/var/tmp/gc-fresh-tree.Jx9NXk modified=0 untracked=0 ignored=0 ignored_names=-
fast-policy-resource: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=23.57 run_max_load=34.33 run_mean_load=30.74 run_readings=4 wait_first_load=24.75 wait_max_load=31.88 wait_mean_load=23.98 wait_readings=61 read_errors=0
fast-drift-resource: GATE_RUN_EXIT rc=0 state=complete
fast-drift-resource: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-a2t92pnj.tnygnz_7 head=b68d7cc2ba6b tree=71d558106356 dir=/var/tmp/gc-fresh-tree.4XMrEO modified=0 untracked=0 ignored=0 ignored_names=-
fast-drift-resource: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.36 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.36 wait_max_load=14.36 wait_mean_load=14.36 wait_readings=1 read_errors=0
```

## Required CI job accounting

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-a2t92pnj.tnygnz_7 cee4ff2c2a5a9fc2e9bf7347d0c957c623be3926 978df2794bf65a4aed17ce16a3d1d0c52453dec1 fork`; exit 0; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; 6 LEAF jobs need a status.

ci_required_accounting: each of the six LEAF jobs has exactly one status below.

| Job | Status | Command / evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | `EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=runner-policy.out python3 .github/workflows/scripts/runner_policy.py`; exit 0; `/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/runner-policy.log` |
| changes | LOCAL-PASS | `ci_required_triggers.py on pinned merged workflow, base, reviewed source and fork`; exit 0; `/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/closure.txt` |
| credential-provider-windows | DEFERRED-TO-PR-CI | reason=non-linux-runner; windows_reach=none; reach exit 0; `/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/credential-windows-closure.txt` |
| windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; windows_reach=none; reach exit 0; `/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/windows-native-reach.json` |
| windows-lane | LOCAL-PASS | `bash /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/windows-lane.sh`; exit 0; `/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/proof/windows-lane/output.txt` |
| pack-gate | LOCAL-PASS | `bash /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/pack-gate.sh`; exit 0; `/var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/proof/pack-gate/output.txt` |

windows_reach: none (credential-provider-windows and windows-lane-test each computed separately).
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
Pack network probe: `git ls-remote https://github.com/gastownhall/gascity-packs.git HEAD` exit 0, so pack-gate ran locally.
The two remaining jobs ran serially through fresh-tree, pinned-base, admission, load and isolation wrappers. Cross-compilation is a compile check, not Windows runtime test evidence. Native Windows jobs remain deferred.

Exact required job scripts:

```bash
set -euo pipefail
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
(
  cd tools/nogo
  GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
)
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

```text
GATE_RUN_EXIT rc=0 state=complete
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-a2t92pnj.tnygnz_7 head=b68d7cc2ba6b tree=71d558106356 dir=/var/tmp/gc-fresh-tree.WrfwjA modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-a2t92pnj.tnygnz_7,bazel-out
GATE_BASE_RECORD base=cee4ff2c2a5a9fc2e9bf7347d0c957c623be3926 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.WrfwjA
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=22.01 run_max_load=33.12 run_mean_load=30.10 run_readings=10 wait_first_load=28.06 wait_max_load=38.63 wait_mean_load=28.22 wait_readings=62 read_errors=0 prewait_s=1801
```

```bash
set -euo pipefail
(
for attempt in 1 2 3; do
  if scripts/update-bundled-gastown-pack --check; then
    exit 0
  fi
  if [ "$attempt" = "3" ]; then
    exit 1
  fi
  sleep $((attempt * 10))
done
)
(
export GC_TEST_GASCITY_PACKS_REGISTRY=main
for attempt in 1 2 3; do
  if make test-pack-registry-live; then
    exit 0
  fi
  if [ "$attempt" = "3" ]; then
    exit 1
  fi
  sleep $((attempt * 10))
done
)
```

```text
GATE_RUN_EXIT rc=0 state=complete
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-a2t92pnj.tnygnz_7 head=b68d7cc2ba6b tree=71d558106356 dir=/var/tmp/gc-fresh-tree.541SLK modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ga-a2t92pnj.tnygnz_7,bazel-out
GATE_BASE_RECORD base=cee4ff2c2a5a9fc2e9bf7347d0c957c623be3926 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.541SLK
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1806 wait_timed_out=1 run_start_load=88.85 run_max_load=113.69 run_mean_load=103.53 run_readings=14 wait_first_load=32.94 wait_max_load=88.85 wait_mean_load=41.68 wait_readings=62 read_errors=0 prewait_s=1805
```

Merge only when `CI / required` is green on the exact PR head and each deferred job succeeds (or is skipped solely because its path filter is false).

## Retained proof

Native floor host-load measurement:

```text
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 13.97
run_max_load: 24.43
run_mean_load: 22.24
run_readings: 11
```

Full full execution.json retained: 6221 lines; /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/execution.json; SHA256 8f4b8e0ecb4fe0f19bf8d641c08ffbfa37ae465a9651bdb3280f0806996f27d4.

Full native floor steps retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/remote/floor-topup.json; SHA256 52e41ed7d194af7dc541cf41db099907dfa66cb0e0c6e20b97f168d1991d513a.

Full all skip reasons and sites retained: 6168 lines; /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/all-skip-reasons-with-sites.json; SHA256 143a0c3f47290ba16ea925d7cb942edcb634fc47f06b22e6bdf575f40771bc0a.

Full skip-site proof retained: 319 lines; /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/all-skip-sites-proof.txt; SHA256 01e2a798f523292aa257a0c475dac612061ace0c120772a68f6d39917b3551b2.

Full diff ownership proof retained: 29 lines; /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/diff-owned-explain.txt; SHA256 f560d5dc9eaf831b1ab8e19a9afa19bff941060e49cd554b65b00a2e5f596b38.

Full retained log digests retained: 3042 lines; /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/retained-log-digests.json; SHA256 64240de42d9347a840b51bb9ca515569d85fcf4cf4a2a4547b5791fa078df132.

Full farm skip inventory retained: 4890 lines; /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence/remote/skip-inventory.json; SHA256 d7be0f24d416aca37d94bd237f99e13b39d168e1a73441e954f0b1c86aaf78bd.

Full required CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/closure.txt; SHA256 65c5d230c484f4e74113dc3cb866e0a58fa4438b19dbf4e305ec5280411f5a54.

Full required CI accounting retained: 40 lines; /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/final-accounting.json; SHA256 cf8a797c6cea4204068fc60630a90e82b4d2ab4b80a068c5d57a0c486ff5f0f0.

Full Windows cross-compile output retained: 539 lines; /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/proof/windows-lane/output.txt; SHA256 cc91837c1ef878077cc43ac48fe622e59d3a288dd1bf70e60577d05b750f4823.

Full pack gate output retained: 21 lines; /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.ci-required/proof/pack-gate/output.txt; SHA256 282e1258de52688e356fa7b6f730f82a2bd8df0355d6350825f1a46e423f0a16.

Full build output retained: 134 lines; /var/tmp/gc-gate-ga-a2t92pnj.RKfMrXHF/c6-output.log; SHA256 64b71241e1a2554be2893d09bfe0da2481afe0e87dd1fd7dca49ce33d141f328.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-a2t92pnj.c3-evidence/evidence
