# Short-command configuration composition release gate

**Verdict:** **PASS**

Deploy bead: ga-11fqo5vc; build: ga-ddkgya6o; review: ga-ddmancl1.
The reviewer passed the exact source below. This gate independently executed the merged tree.
Gate PASS authorizes opening the PR; MPR must still check current-head CI and both deferred Windows jobs before merging.

```text
deploy_mode: remote
source_sha: 30ca247d2f0a14b439c8cd9b8d6390352a96ab3c
gate_base: f085dde4f1566882939c1f4c39781dfa275302c4
gate_head: 30ca247d2f0a14b439c8cd9b8d6390352a96ab3c
gate_merge: b41df0b97a7ad24532088c6daabc12c87c5cc78e
merge_state: clean (origin/main@f085dde4f1566882939c1f4c39781dfa275302c4)
gate_base_kind: current-tip
merge_validation: gated canonical merge; merge authority rechecks the landing tree (deployer never merges)
deploy_branch: deploy/ga-11fqo5vc-gate
source_branch_provenance_only: builder/ga-ddkgya6o
```

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Closed review ga-ddmancl1 names the exact source and full two-commit range. No carryover or reviewer-added commit. |
| 2 | Acceptance criteria met | PASS | AC1–AC6 evidence below; AC7 prepared body validated before PR-open and public readback required before clearance. |
| 3 | Tests and required lanes | PASS | Fresh full farm suite, required split-strict lane, native floor, fast lane, six CI leaf accounts below; twelve owned tests PASS. |
| 4 | No open HIGH findings | PASS | Review reports no security/style findings; two minor coverage observations are non-blocking, with reviewer scratch checks recorded. |
| 5 | Final branch clean | PASS | Source and canonical merge tracked trees clean; publication adds only this gate record and requires clean post-commit status. |
| 6 | Merge state/build | PASS | Clean canonical merge; bazel build --config=remote-exec --noremote_local_fallback //... rc=0, 1,532 targets, nogo included. /var/tmp/gc-gate-ga-11fqo5vc.vtfsodb8/proof/c6-result.txt |
| 7 | One feature theme | PASS | Eight reviewed files, two commits: reuse the existing invocation memo for four short commands, session discovery skip, file-prefix loader and real-entry counter/regressions. |

## Acceptance evidence

- AC1: serial real-entry counter tests include root construction and direct storage routing. Controls → optimized compositions: mail count 10→2, read 10→2, inbox 9→2, local session list 7→2. Fresh negative control empties only the allowlist in a throwaway tree: all four optimized arms fail the intended ceiling and all four controls pass. Full negative control retained: 1 lines; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.negative-control/verdict.txt; SHA256 b6783eb44b211b8f451a899f14a0ecf92214ce73191b2a3373c66895b58eb39b.
- AC2: owned tests compare normalized output, diagnostics, status and city/rig identity across city/rig/worktree/explicit/env/site/pack/include contexts and --rig. File, bd factory double, fake/exec mail providers, session API transport and local fallback are covered. The bd arm is a factory double; reviewer scratch real-factory evidence remains contextual input, not an independent native-Dolt timing claim. Mail reads use sacrificial fixtures.
- AC3: one-shot allowlist, deferred scope close, edit/repair and two-city regressions pass; supervisor/API/poll loops remain excluded. Existing memo option/FS keys, shallow copies and direct isolated storage-route composition remain intact. Failed loads are not cached.
- AC4: equality canary covers every opted-in verb and Provenance after first proving two fresh compositions equal. The memo header owns the allowlist/no-write-through invariant.
- AC5: all owned regressions, package targets within the full suite, format, guards, full nogo policy and BUILD generation drift pass. Complexity zero-growth clause (ii): raw base/merge checks rc=2 with identical 307 rows; actual pinned complexity-diff rc=0 prints no threshold changes. No baseline edit, new/regressed/deleted row. Normal hooks required on publication.
- AC6: deterministic counts are separate from builder timing: 5 rigs, 30 agents, 15 interleaved runs/arm, host load 49–55. Median wall/CPU ms before→after: count 76→70 / 93→85; read 102→83 / 103→91; inbox 92→81 / 103→91; session 68→70 / 91→82. Session wall is noise; fewer compositions alone do not establish hook-timeout recovery.
- AC7: same build bead carries validator RED and builder implementation. Prepared PR body retains the exact PR-DESCRIPTION block, Refs #7166, related #7832/#9469, no Closes/Fixes or @-mentions. No comments on those PRs. Final public body is verified before clearance/reporting.

## Test execution

```text
test_cmd: gate-criterion3.sh full five-phase chain (unit //..., acceptance, integration-packages, integration-full excluding latency list, integration-latency), required split-strict and computed native floor
test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
criterion3_valid: true
waiver_ref: none
failure_attribution: none (no failed suite test)
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only diff-owned test)
external_lane: n/a (no external-lane metadata)
test_cmd_launch: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-11fqo5vc GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-11fqo5vc.2LZUbTAs --base f085dde4f1566882939c1f4c39781dfa275302c4 --bead-json /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote/logs
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.ga-11fqo5vc.2LZUbTAs/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote/logs logs=609 logs_with_results=536
test_counts: PASS=169832 FAIL=0 SKIP=626
  (top-level result lines, column 0, summed over the 609 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+61 more)
diff_tests_executed:
  TestInvocationConfigMemoCommandEligibility PASS (integration-packages-830685c60d0c2dd88567.log, unit-f93a0ca96ccc61d0cae9.log)
  TestRootCommandOptionsSkipPackDiscoveryForBuiltinCommands PASS (integration-packages-b72a67a2f9444af705e3.log, unit-fd986cf5bab8709b8d45.log)
  TestShortCommandFilePrefixesReuseComposition PASS (integration-packages-e5330b8c981927473156.log, unit-cd6930bb0d0da8646500.log)
  TestShortCommandMemoDoesNotExtendToPollers PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-2ef13e1b6898c5544764.log)
  TestShortCommandsBoundRealCompositions PASS (integration-packages-b72a67a2f9444af705e3.log, unit-912ab643330b35bd0b6b.log)
  TestShortCommandsCloseScopeOnStoreErrors PASS (integration-packages-12697e2ea0d32c278115.log, unit-10cc7795c0ec199a5530.log)
  TestShortCommandsDoNotMutateSharedConfig PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-5a9df316125cd0aeff2e.log)
  TestShortCommandsDoNotShareSnapshotsBetweenCities PASS (integration-packages-821a75e4a503601af052.log, unit-4d20b3d28497f844aa39.log)
  TestShortCommandsObserveEditsAndRepairsBetweenInvocations PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-23e7d9fc763496dd8095.log)
  TestShortCommandsPreserveAlternateProviders PASS (integration-packages-e4245ddf6a37030111bc.log, unit-2bde55fab377f50b4739.log)
  TestShortCommandsPreserveContextAndAnswers PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-088cc38d26d094729229.log)
  TestShortSessionAPIStillBoundsComposition PASS (integration-packages-9326181a736eb30b71ca.log, unit-f679cd2551fcc64525aa.log)
GATE_TEST_EVIDENCE_RESULT ok: 12 diff-owned tests verified by name

test_exec_bep: {"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"class":"remote","floor_gib":25.0,"free_gib":328.4077835083008,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 15756.591
owned_topup: []
split_strict: {"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1481.154}
delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"f085dde4f1566882939c1f4c39781dfa275302c4","head":"30ca247d2f0a14b439c8cd9b8d6390352a96ab3c","merge":"b41df0b97a7ad24532088c6daabc12c87c5cc78e","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"9ced453a70154020638549ceb3f85bfa72237cbce288b7393e4459997a594024"}
floor_topup: complete=true, steps=14/14 exit=0, remote admission released before native work
floor_topup_load: {"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":63.22,"run_max_load":84.97,"run_mean_load":76.68,"run_readings":15,"wait_first_load":41.14,"wait_max_load":63.22,"wait_mean_load":42.74,"wait_readings":21,"read_errors":0}
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 63.22
run_max_load: 84.97
run_mean_load: 76.68
run_readings: 15
skip_inventory: {"file":"/var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote/skip-inventory.json","entries":610,"counts_by_reason_class":{"other":507,"environment-absence":103}}
test_exec_bep_files: /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote/{unit,acceptance,integration-packages,integration-full,integration-latency}.bep.json; split-strict/split-strict.bep.json
latency_leg: {"complete":true,"phase":"integration-latency","verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"rc":0}
```

All five farm phases have remote strategy, no cached flags, attempt 1, phase-window starts and terminal results. Both latency budgets passed under a clear farm probe. Counts are top-level result lines summed across retained jobs, including native floor; a test repeated by jobs counts per job. The native floor's 600-second wait timed out and proceeded under the documented ordinary-run policy; load is recorded above.

Full execution including skip inventory, commands, floor steps and BEP predicates retained: 6213 lines; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/execution.json; SHA256 49564bc60108848c94e0121488dc6058cccf3f3c1b894e2b24ee76a5957444d1.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote","gate_base":"f085dde4f1566882939c1f4c39781dfa275302c4","gate_head":"30ca247d2f0a14b439c8cd9b8d6390352a96ab3c","admission":{"class":"remote","floor_gib":25.0,"free_gib":328.4077835083008,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"f085dde4f1566882939c1f4c39781dfa275302c4","head":"30ca247d2f0a14b439c8cd9b8d6390352a96ab3c","merge":"b41df0b97a7ad24532088c6daabc12c87c5cc78e","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"9ced453a70154020638549ceb3f85bfa72237cbce288b7393e4459997a594024"},"test_exec_bep":{"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1481.154},"farm_test_seconds":15756.591,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":96.16,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=62.04 load5=81.22 load15=43.75 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=45.54 load5=76.19 load15=42.90 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=9 max_load1=45.54 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 34.07 70.38 42.02 10/1006 39963"],"window":{"readings":9,"max_load1":"45.54","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44793}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":63.22,"run_max_load":84.97,"run_mean_load":76.68,"run_readings":15,"wait_first_load":41.14,"wait_max_load":63.22,"wait_mean_load":42.74,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":507,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":610,"bytes":222180}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":169832,"FAIL":0,"SKIP":626},"diff_tests_executed":"diff_tests_executed:\n  TestInvocationConfigMemoCommandEligibility PASS (integration-packages-830685c60d0c2dd88567.log, unit-f93a0ca96ccc61d0cae9.log)\n  TestRootCommandOptionsSkipPackDiscoveryForBuiltinCommands PASS (integration-packages-b72a67a2f9444af705e3.log, unit-fd986cf5bab8709b8d45.log)\n  TestShortCommandFilePrefixesReuseComposition PASS (integration-packages-e5330b8c981927473156.log, unit-cd6930bb0d0da8646500.log)\n  TestShortCommandMemoDoesNotExtendToPollers PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-2ef13e1b6898c5544764.log)\n  TestShortCommandsBoundRealCompositions PASS (integration-packages-b72a67a2f9444af705e3.log, unit-912ab643330b35bd0b6b.log)\n  TestShortCommandsCloseScopeOnStoreErrors PASS (integration-packages-12697e2ea0d32c278115.log, unit-10cc7795c0ec199a5530.log)\n  TestShortCommandsDoNotMutateSharedConfig PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-5a9df316125cd0aeff2e.log)\n  TestShortCommandsDoNotShareSnapshotsBetweenCities PASS (integration-packages-821a75e4a503601af052.log, unit-4d20b3d28497f844aa39.log)\n  TestShortCommandsObserveEditsAndRepairsBetweenInvocations PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-23e7d9fc763496dd8095.log)\n  TestShortCommandsPreserveAlternateProviders PASS (integration-packages-e4245ddf6a37030111bc.log, unit-2bde55fab377f50b4739.log)\n  TestShortCommandsPreserveContextAndAnswers PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-088cc38d26d094729229.log)\n  TestShortSessionAPIStillBoundsComposition PASS (integration-packages-9326181a736eb30b71ca.log, unit-f679cd2551fcc64525aa.log)\nGATE_TEST_EVIDENCE_RESULT ok: 12 diff-owned tests verified by name\n"}
```

Full farm skip inventory retained: 4882 lines; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence/remote/skip-inventory.json; SHA256 5a41e73aceac22109300b0611117091b04730e49e701c3e102f8ca79961bfaaa.

Full floor steps retained: 1118 lines; /var/tmp/gc-gate-ga-11fqo5vc.vtfsodb8/proof/floor-steps.json; SHA256 93cee18724f40a523a84329bdb4ba94ea25e2832c4d600847682d120ce6ee36c.

Full skip-site ownership proofs retained: 789 lines; /var/tmp/gc-gate-ga-11fqo5vc.vtfsodb8/proof/skip-sites-provisional.json; SHA256 41cb2763a48e47513d2614e37c8737c6c132dc099525246ba4c02db08ea72590.

Full skip import reach proofs retained: 222 lines; /var/tmp/gc-gate-ga-11fqo5vc.vtfsodb8/proof/skip-import-reach-provisional.json; SHA256 d63b221d6c8c09178a624ee949d3fc46a13ea63ee58e9f4adb03122c7c00f6c0.

Full pinned skip comparison retained: 74 lines; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.skip-proof-v2/comparison.txt; SHA256 9a7c3760243c4e8e233fba1cdddd0afedc2432f70a7bb694dbb508ee412411d9.

skip_justification: no owned SKIP or FAIL. Native floor reruns environmental-absence cases; retained skips are pre-existing platform, helper, optional-provider or opt-in manual cases. Official ownership/site evidence covers 196 skip sites with no missing reason. SHARED-HUNKS are imports/test helpers in two cmd/gc test files; no HELPER-HUNKS. Identical pinned-base/merge comparison resolves the 71 affected-package skips: 71 pre-existing, zero new/reason-changed/diff-owned/no-reason. Other packages have unchanged skip sites and no shared/test-helper hunk in reach; full import-closure and site proofs are retained.

diff_owned_evidence: /var/tmp/gc-gate-ga-11fqo5vc.vtfsodb8/proof/diff-owned-explain.txt
not_owned_skip_evidence: /var/tmp/gc-gate-ga-11fqo5vc.vtfsodb8/proof/skip-sites-provisional.json; /var/tmp/gc-gate-ga-11fqo5vc.vtfsodb8/proof/skip-import-reach-provisional.json; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.skip-proof-v2/comparison.txt

## Fast lane and required CI

```text
policy_lane: make lint (full nogo) plus four make-check shell guards, rc=0
format_lane: bazel test //:go_format_test, actual execution 1/1, rc=0
drift_lane: make bazel-sync then git diff --exit-code, rc=0
complexity: clause(ii) identical307 baseline/merge rows and no threshold changes; baseline untouched
known_red_precheck: proceed reason=nothing-known-red
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=85.67 run_max_load=87.07 run_mean_load=87.07 run_readings=1 wait_first_load=82.12 wait_max_load=135.68 wait_mean_load=101.69 wait_readings=61 read_errors=0
ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-11fqo5vc.2LZUbTAs f085dde4f1566882939c1f4c39781dfa275302c4 30ca247d2f0a14b439c8cd9b8d6390352a96ab3c fork; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status
ci_required_accounting:
  changes | LOCAL-PASS | ci_required_triggers.py on the canonical merged workflow, rc=0; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.ci-required/closure.txt
  runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained file> python3 .github/workflows/scripts/runner_policy.py, rc=0; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.ci-required/runner-policy.log
  credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; official windows_reach.sh stdout empty, rc=0; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.ci-required/windows-reach.txt
  windows-lane | LOCAL-PASS | job run steps, rc=0; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.ci-required/windows-lane.sh; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.ci-required/proof/windows-lane/output.txt
  windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; separate Windows import closure rc=0 reaches internal/config/compose.go; cross-compilation job passed; native tests remain owed; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.ci-required/windows-native-reach.json
  pack-gate | LOCAL-PASS | job run steps, rc=0; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.ci-required/pack-gate.sh; /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.ci-required/proof/pack-gate/output.txt
windows_lane_steps: GOOS=windows go build ./... (0); GOOS=windows go test -count=1 -vet=off -run ^$ -exec /bin/true ./... (0); tools/nogo: GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run ^$ -exec /bin/true ./analyzers/... (0); GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run ^$ -exec /bin/true ./... (0)
pack_gate_steps: scripts/update-bundled-gastown-pack --check (0); GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live (0); exact retry loops retained in pack-gate.sh
windows_reach: credential-provider-windows=none (official stdout empty, rc=0); windows-lane-test=internal/config/compose.go (own Windows test import closure, rc=0; cross-compile passed, native execution deferred)
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
windows-lane_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=60.89 run_max_load=57.47 run_mean_load=51.41 run_readings=9 wait_first_load=84.28 wait_max_load=108.52 wait_mean_load=94.10 wait_readings=61 read_errors=0
windows-lane_command: /home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh --from /var/tmp/gc-merge-validate.ga-11fqo5vc.2LZUbTAs -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-11fqo5vc -- bash /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.ci-required/windows-lane.sh
pack-gate_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1800 wait_timed_out=1 run_start_load=29.24 run_max_load=31.21 run_mean_load=30.25 run_readings=6 wait_first_load=45.39 wait_max_load=50.42 wait_mean_load=38.79 wait_readings=61 read_errors=0
pack-gate_command: /home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh --from /var/tmp/gc-merge-validate.ga-11fqo5vc.2LZUbTAs -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-11fqo5vc -- bash /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.ci-required/pack-gate.sh
```

Each fast lane and CI job used a separate fresh view; applicable checks used the pinned-base wrapper. Required command jobs ran sequentially, detached, load-gated and through the isolation wrapper. Pack network probe passed; no host-precondition deferral. Complete command/exit/load receipts: /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.ci-required/proof/.

Full fast lane judgment retained: 3 lines; /var/tmp/gc-gate-ga-11fqo5vc.vtfsodb8/proof/fast-lane-judgment.txt; SHA256 10c27fdcd6d262ee48949167b380f3d87a6af5ba87b292a744dfd939a802a2d4.

Full complexity comparison retained: 19 lines; /var/tmp/gc-gate-ga-11fqo5vc.vtfsodb8/proof/complexity-comparison.json; SHA256 123c9a6eaccf6f949e234661d853edd9065a78aa38490e58575a8d7943dd2388.

GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"

Publication is restricted to the isolated deploy branch from the reviewed SHA plus one gate-record commit. The public PR wording is re-read before exact-head success clearance; a verified merge-request goes to mayor for MPR. No merge is performed by this gate.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-11fqo5vc.c3-evidence/evidence
