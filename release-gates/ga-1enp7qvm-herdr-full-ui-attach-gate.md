**Verdict:** **PASS**

**Herdr full UI attachment — release gate**

- Evaluated: 2026-12-05T16:41:33Z
- Deploy bead: ga-1enp7qvm; build bead: ga-60ewgvuv; review bead: ga-6cwxdijc.
- Reviewed deploy source: `57dec6fe1da16d7d7880090ec5d653e9f1c16a06` (resolved as a commit).
- Provenance: builder/ga-60ewgvuv; isolated publication branch: deploy/ga-1enp7qvm-gate.
- DEPLOY_MODE: remote; PUSH_REMOTE: fork; base branch: main.
- gate_base_kind: current-tip; gate_base_sha: 7045de6a94154f415479342c3e1f7c11346e8b08
- merge_state: clean (origin/main@7045de6a9415)
- merge_head: 6e50a69faf73b4aa78d163c141cd1bae35516de5
- merge_validation: the clean merge result was built and vetted; the merge authority must recheck the PR head and required CI at merge time.
- Preflight: reviewed commit had no associated PR; not already merged.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | **PASS** — closed review ga-6cwxdijc records pass on the exact reviewed source; style, specification, and security review have no blocking finding. |
| 2 | Acceptance | **PASS** — shared attach code resolves pane, resolves and focuses its tab, then runs herdr --session with inherited terminal streams. Missing pane/tab returns an error before focusing. All five changed tests pass by name; help and generated reference synchronization pass. |
| 3 | Tests and required CI accounting | **PASS** — complete independent full-suite execution, no failed tests, 5/5 changed tests verified by name, valid BEP audits, measured latency lane, split-strict pass, native floor complete. CI job accounting below is complete; native Windows execution remains deferred to PR CI. |
| 4 | High-severity findings | **PASS** — zero unresolved blocking/high/major review findings. |
| 5 | Clean publication | **PASS** — source checkout is clean before adding this gate record; publication checks require a clean checkout after committing the record. |
| 6 | Merge state and build | **PASS** — scratch merge at the pinned base built with bazel build --config=remote-exec --noremote_local_fallback //...; full nogo lane also passed. |
| 7 | One feature theme | **PASS** — herdr attachment behavior, its test fixtures, command help, generated CLI reference and provider design wording form one change. |

The full UI is the operator-chosen attach experience. Mouse drag-selection, clipboard integration, and link clicks in a real terminal emulator were not manually verified by this gate. Builder/reviewer PTY checks used herdr 0.8.0; the reported environment uses 0.9.5. This limit is carried into the PR.

**Criterion 3 evidence**

test_cmd: `/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.5FCp5M --base 7045de6a94154f415479342c3e1f7c11346e8b08 --bead-json /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence`
test_cmd_scope: full-suite
test_counts: PASS=163016 FAIL=0 SKIP=624 (top-level result lines summed across jobs, not unique test names)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence/remote/logs
test_exec_mode: remote-exec
test_exec_bep: {"unit":{"results":429,"remote_executed":429,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none
admission: {"class":"remote","floor_gib":25.0,"free_gib":64.83151245117188,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 15130.834
heavy_mode: none
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-tagged changed test)
waiver_ref: none
failure_attribution: n/a (zero failures)
owned_topup: none needed; every changed test passed in both unit and integration-packages.
latency_leg: measured, clear farm probe, both budget tests PASS; split_strict: required, pass, 30 shards / 2 targets.

```text
diff_tests_executed:
  TestSessionAttachHelpNamesHerdrAttach PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-2bde55fab377f50b4739.log)
  TestAttachCommandFocusesTheSessionsTab PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestAttachFocusesTheTabThenRunsTheClient PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestAttachRefusesAPaneWithoutATab PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestAttachRefusesASessionWithoutAPane PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
GATE_TEST_EVIDENCE_RESULT ok: 5 diff-owned tests verified by name
```

Actual per-phase command flags:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

policy_lane: PASS — make lint with --config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix; full-tree nogo. gate-base.sh injected the recorded base.
drift_lane: PASS — go_format_test, genschema_in_sync_test, docsync_test; check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary; make bazel-sync followed by git diff --exit-code. Each ran in a fresh view of the merge tree.
policy_attribution: none
known-red-precheck: proceed reason=nothing-known-red; check-routed-test-rows passes on this merge tree.
load_threshold: 15; load_waited_seconds: 1801; load_wait_timed_out: 1; run_start_load: 15.35; run_max_load: 17.94; run_mean_load: 17.71; run_readings: 2 (fast lane; ordinary bounded wait).
floor_topup: complete, 14 steps exit 0; {"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":19.05,"run_max_load":18.84,"run_mean_load":17.55,"run_readings":7,"wait_first_load":38.55,"wait_max_load":39.21,"wait_mean_load":28.09,"wait_readings":21,"read_errors":0}
The full suite used remote admission rather than a local load wait. The native floor returned the remote slot before running.

skip_justification: no changed test skipped. Remaining non-owned skips are process-unit, platform/capability, and opt-in/environment gates recorded in the retained inventory. The changed CLI production code only changes help text; the other production change is herdr attachment. The six herdr live-test skips are unchanged by test/site and match at the pinned base under the identical Bazel command. Native-floor herdr runs retain the existing live-journey opt-in gate; they are not claimed as live passes.
not_owned_skip_evidence: all six herdr sites are UNCHANGED, line_in_hunk=no, func_touched=no; shared helper hunks in fakeherdr_behavior_windows_test.go and panebinding_provider_test.go are covered by the measured base/head comparison. Each test skips at tool discovery before the changed attach code runs. Raw comparison logs retained; only Bazel Ctrl-V print prefixes were removed before parsing.
```text
COMPARE pre-existing   TestActivityLive  head=activity_live_test.go:21  the base run SKIPs it for the same reason  reason="herdr not installed"
COMPARE pre-existing   TestHerdrConformance  head=conformance_test.go:18  the base run SKIPs it for the same reason  reason="herdr not installed"
COMPARE pre-existing   TestSessionEventsLive  head=events_live_test.go:40  the base run SKIPs it for the same reason  reason="herdr not installed"
COMPARE pre-existing   TestProviderLiveClaudeKindPath  head=kindpath_live_test.go:105  the base run SKIPs it for the same reason  reason="herdr not installed"
COMPARE pre-existing   TestProviderLiveOccupantSwapKeepsLiveness  head=panebinding_live_test.go:21  the base run SKIPs it for the same reason  reason="herdr not installed"
COMPARE pre-existing   TestProviderLive  head=provider_live_test.go:15  the base run SKIPs it for the same reason  reason="herdr not installed"
COMPARE-SUMMARY head_skips=6 judged=6 pre-existing=6 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

**Required CI job accounting**

ci_required_closure: ci_required_triggers.py at /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.ci-required/closure.txt; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs need a status.
| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.ci-required/runner-policy.log |
| changes | LOCAL-PASS | ci_required_triggers.py /var/tmp/gc-merge-validate.5FCp5M 7045de6a94154f415479342c3e1f7c11346e8b08 57dec6fe1da16d7d7880090ec5d653e9f1c16a06 fork; exit 0; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | CI own Windows/macOS full-module builds and test-compilation plus Windows analyzer build/test-compilation; bash /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.ci-required/windows-lane.sh; exit 0; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.ci-required/windows-lane.result.txt |
| windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; runs-on resolves to blacksmith-4vcpu-windows-2025; own Windows test import closure over both workflow package lists has no changed build/test inputs; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.ci-required/native-windows-reach.json |
windows_reach: credential-provider closure has no changed paths; the native Windows job was computed separately from both workflow package lists and its Windows test import closure (92 module packages), with no changed build/test input.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
Merge only when CI / required is green on the PR head and the deferred Windows job succeeds. This gate authorizes PR opening, not merging.

ci_windows_compile: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.5FCp5M head=6e50a69faf73 tree=22bd4d980c51 dir=/var/tmp/gc-fresh-tree.85zC4R modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.5FCp5M,bazel-out
ci_windows_compile: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=61.48 run_max_load=98.43 run_mean_load=78.77 run_readings=14 wait_first_load=40.80 wait_max_load=85.87 wait_mean_load=59.32 wait_readings=61 read_errors=0

**Cross-compile job commands**

```sh
#!/usr/bin/env bash
set -euo pipefail
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
(
  cd tools/nogo
  GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
)
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

**Retained evidence**

Full execution record retained: 6155 lines; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence/execution.json; SHA256 1504414a96611b0206b2fd3b52ea59f9a946f4f63daee72f14d3408827b93bdf.
Full skip inventory retained: 4882 lines; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence/remote/skip-inventory.json; SHA256 af9a0932fd6f77557933531696f49bc9ed67e365b37edfded751aa90ec3aeda0.
Full native floor record retained: 1082 lines; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence/remote/floor-topup.json; SHA256 2e848b79d6e2288d6f5ee3c3a36eadb552fb5b664967d83632595d0ea65980bf.
Full kept-log result retained: 11 lines; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/kept-log-evidence.txt; SHA256 07b60644bb3d9df5d8317fc7e419b66d9393e381db22fc8fa15bbc4a8ec773de.
Full herdr skip site proofs retained: 6 lines; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.skip-proof/sites.txt; SHA256 45b4f34d8aea7a5a7b55181e7ed4af937526976e9ba3bc670e0af084b3aa380b.
Full herdr skip comparison retained: 7 lines; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.skip-proof/comparison.txt; SHA256 65c93f9a913b9a37bf9a400a1248e5a47ccc7e2c35f3df4c5600074871982b30.
Full test ownership explanation retained: 135 lines; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/diff-owned-explain.txt; SHA256 03c6c218ad37fc6f0ebf6b0ed3889683dd95c79a2dca7ccaec8fb11f9f278c35.
Full required CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.ci-required/closure.txt; SHA256 2ed6ba7e5d968df9443a0fabb34f7ec5dee27d295a62d8c1171236e97b416fd1.
Full native Windows reach retained: 15 lines; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.ci-required/native-windows-reach.json; SHA256 8998a1e8d9f94fc0441091fba5ff3bb52c10fcb6fe5852cb31e8244d21c6679a.
Full Windows/macOS compile job retained: 523 lines; /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.ci-required/windows-lane.result.txt; SHA256 09290b58f40f27849c7b6f7d8e866f7a869f0114785be2e04539d7a85ae26e6b.

**Compact execution record**

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence/remote","gate_base":"7045de6a94154f415479342c3e1f7c11346e8b08","gate_head":"57dec6fe1da16d7d7880090ec5d653e9f1c16a06","admission":{"class":"remote","floor_gib":25.0,"free_gib":64.83151245117188,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"7045de6a94154f415479342c3e1f7c11346e8b08","head":"57dec6fe1da16d7d7880090ec5d653e9f1c16a06","merge":"6e50a69faf73b4aa78d163c141cd1bae35516de5","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"f4bc9d68637d288c4471c2e56403e6a5769f1da89c16e9f2b672f5a9c3fefa73"},"test_exec_bep":{"unit":{"results":429,"remote_executed":429,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/cmd_session.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1455.384},"farm_test_seconds":15130.834,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":64.128,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=55.24 load5=63.17 load15=35.09 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=49.82 load5=61.76 load15=34.93 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=7 max_load1=49.82 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 33.71 56.37 34.12 6/967 55314"],"window":{"readings":7,"max_load1":"49.82","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":41130}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":19.05,"run_max_load":18.84,"run_mean_load":17.55,"run_readings":7,"wait_first_load":38.55,"wait_max_load":39.21,"wait_mean_load":28.09,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":96},"top_level_counts_by_reason_class":{"other":256,"environment-absence":49},"tests":{"elided_array":{"items":610,"bytes":218799}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":163016,"FAIL":0,"SKIP":624},"diff_tests_executed":"diff_tests_executed:\n  TestSessionAttachHelpNamesHerdrAttach PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-2bde55fab377f50b4739.log)\n  TestAttachCommandFocusesTheSessionsTab PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  TestAttachFocusesTheTabThenRunsTheClient PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  TestAttachRefusesAPaneWithoutATab PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  TestAttachRefusesASessionWithoutAPane PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\nGATE_TEST_EVIDENCE_RESULT ok: 5 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-1enp7qvm.c3/evidence
