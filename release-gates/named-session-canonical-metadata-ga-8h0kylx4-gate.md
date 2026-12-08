**Verdict:** **PASS**

# Canonical named-session metadata release gate

Bead: ga-8h0kylx4; build ga-ge7uip; review ga-5lxal6xp; original rule ga-m42o8w.
Evaluated: 2026-12-08T18:57:53.270630+00:00.
Reviewed source: `dc57d09ea34357f9944a5ae769e7048fff3c8bc0` (git-resolved and matched to the review and deploy description).
Frozen gate base: `54fdd2a2c7a024e1594a911c7a7bb8eb130b973b`.
Validated merge: `74fd57bb27a2b7870dc9a17c1638881e38adb001`; tree `f2e8218d36b072d68744d1ef72f7d22f0c1a9a56`.
deploy_mode: remote; push_remote: fork; base_ref: origin/main.
gate_base: 54fdd2a2c7a024e1594a911c7a7bb8eb130b973b
gate_head: dc57d09ea34357f9944a5ae769e7048fff3c8bc0
criterion-6-merge-validated: PASS
merge_state: clean (origin/main@54fdd2a2c7a024e1594a911c7a7bb8eb130b973b)
gate_base_kind: current-tip
merge_validation: merged result built and vetted here; the merge authority checks the current merge result.
Evidence root: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8
Canonical C3 lookup: /var/tmp/gc-heavy-gate/runs/ga-8h0kylx4.c3 (links to this retained run).
Pack observed at launch: `b3b289a33e09033c9622b80ac370e4d44924dae4`.
No docs/PROJECT_MANIFEST.md exists in this tree; the pack release criteria, TESTING.md, repository instructions and bead acceptance criteria were used.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-5lxal6xp records PASS on this exact resolved source; no carryover or branch-tip substitution. |
| 2 | Acceptance | PASS | Central derivation on started and bead-only creation, canonical-alias guard, override/drop of caller claims, four production construction paths, field writer registry and SESSION-ID-015 checked; all nine owned tests passed. |
| 3 | Tests and CI accounting | PASS | Full prescribed chain: 163927 PASS, 0 FAIL, 624 SKIP; all owned names verified; split-strict and all native steps passed; complete SKIP proofs and required-job account below. |
| 4 | No unresolved HIGH review finding | PASS | Review has no blocker/major finding; its minor comment-numbering observation is non-blocking. |
| 5 | Clean tree | PASS | Validated merge and publication worktree had empty git status; publication adds only this gate record and verifies cleanliness after its commit. |
| 6 | Merge state and build/vet | PASS | Clean merge on the frozen base; remote-only bazel build //... (nogo/vet included), rc0, 1527 targets. |
| 7 | One feature theme | PASS | Four source commits, 14 net files: canonical named-session ownership and its constructor wiring/tests. Stack-aware ancestry scope accepted only the confirmed same-theme lineage. |

## Acceptance and fast checks

Source checks: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/criteria-source-check.json.
policy_lane: make lint with remote-exec/nogo_fix, pinned format check, shell guards and active hooks — PASS.
drift_lane: make bazel-sync then git diff --exit-code; make check-schema — PASS.
Format, pinned lint/nogo, shell guards and active hooks passed; generated BUILD and schema drift checks passed in separate fresh views. The pinned formatter reports version 2.14.0 with no mismatch. Complexity passed zero-growth clause (ii): base and merge have 290 offender rows, none worse on the merge, no new/regressed/deleted threshold line, no baseline edit. The historical stale-baseline tracker ga-q7p6is is closed because zero-growth replaced the bare exit-status criterion; this run uses that rule directly.

Dashboard checks passed. A locally built preview served HTML and both referenced assets with HTTP200; its captured process group was stopped. Installer/generator lanes never wrote the validated merge scratch.

## Test evidence

test_cmd: ["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"]
test_cmd_scope: full-suite
test_counts: 163927 PASS, 0 FAIL, 624 SKIP
test_exec_mode: remote-exec
farm_test_seconds: 16392.554
diff_tests_executed: 9/9 PASS by name; 17 applicable phase proofs
heavy_mode: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
known_red_precheck: proceed reason=rig-unknown (allowed unknown read; actual policy guards were run and passed)
load_measurement: native-floor
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 20.08
run_max_load: 27.68
run_mean_load: 25.09
run_readings: 8
waiver_ref: none
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/evidence/remote/logs
The five farm phases all passed their first-attempt, uncached remote-execution predicates. Unit 315/315, acceptance 8/8, integration packages 38/38, full integration 17 shards, separate latency lane: all PASS. The required split-strict lane passed 30 shards. All 14 native floor steps exited0. The native load wait was bounded at600s and timed out as prescribed; threshold15, start20.08, max27.68, mean25.09, 8 run readings; full wait/run telemetry is retained. The latency probe cleared after20s (max load1 44.59, threshold50); both named budgets passed on attempt1.

Every owned test below has a literal PASS, with no owned child SKIP or FAIL. The retained phase proof has 17 entries across the applicable unit/integration-package targets.

- TestWorkerFactoryWithAttributionStampsConfiguredNamedSession — PASS
- TestSessionManagerStampsConfiguredNamedSession — PASS
- TestWorkerFactoryStampsConfiguredNamedSession — PASS
- TestCreateBeadOnly_DerivesConfiguredNamedSessionFromCityConfig — PASS
- TestCreateStarted_CityConfigOverridesFalseExtraMetaClaim — PASS
- TestCreateStarted_DerivesConfiguredNamedSessionFromCityConfig — PASS
- TestCreate_BoundCityStampsOnlyCanonicalAlias — PASS
- TestCreate_UnboundCityStampsBareCanonicalAlias — PASS
- TestFactoryCityConfigStampsConfiguredNamedSession — PASS

## Admission recovery

The last native base control was initially refused by the isolation disk floor (exit98, no test command started). Its empty stdout, complete refusal stderr and original checkpoint remain under /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/disk-refusal-20261208. The detached continuation waited for ordinary disk admission and resumed only that unstarted control; the 23 completed controls and source suite were reused. Completed own Bazel outputs were released only after retaining and hash-verifying their logs. This was an admission refusal, not a test verdict or an attributed failure.

## SKIP accounting

The reader reports 624 top-level SKIP results. The raw audit accounts for 880 SKIP events at 425 unique source sites; every site is unchanged and all sites are resolved. Merged-frame ownership/SHARED-HUNKS evidence and every required Go import closure are retained. All 24 frozen-base controls exited0 and compared as same-reason pre-existing SKIPs; no new, changed-reason or diff-owned SKIP was accepted. Remaining reasons are platform gates, explicit opt-ins/known debt, helper-process entries, and absent optional test infrastructure; the changed canonical-stamping paths do not alter those preconditions. Non-owned native-top-up SKIPs are also inventoried.

Full SKIP source/import audit retained: 12090 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/skip-source-audit.json; SHA256 a75b838f1d165f143c37ca5ef42f56c542ccc55bd058b2d52cae8ed7fe76ba87.
Full frozen-base SKIP comparisons retained: 1478 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/base-skip-results.json; SHA256 f29201836d98dea3f513c8ff781c665a8f24bbb3b0cb8955d4cb236423bb6111.
Full raw by-name evidence retained: 15 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/final-by-name.txt; SHA256 0f427518533353d85f399a8e305b826bb6acb25f6c6ed0fee39608533677f5aa.
Full native floor and load evidence retained: 1082 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/evidence/remote/floor-topup.json; SHA256 605a45f69414d6d03297a5e2d19e5c7075c138e9b34d0fa23592d1db4ed003cb.

## Required CI jobs

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-ga-8h0kylx4.v2d99coa 54fdd2a2c7a024e1594a911c7a7bb8eb130b973b dc57d09ea34357f9944a5ae769e7048fff3c8bc0 fork; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.
windows_reach: credential-provider-windows=none; windows-lane-test=internal/session/REQUIREMENTS.md,internal/session/fields.go,internal/session/manager.go,internal/session/manager_test.go

Closure derived from the frozen merged workflow (6 LEAF jobs; aggregate Check/ci-required are rollups): /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/ci-required-closure.txt.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact job command/env; ci-runner-policy retained output, rc0. |
| changes | LOCAL-PASS | The closure tool's path-filter evaluation. |
| credential-provider-windows | NOT-TRIGGERED | credential_provider filter: no match; windows_reach.sh exit0 with no changed input. |
| pack-gate | NOT-TRIGGERED | packs filter: no match. |
| windows-lane | LOCAL-PASS | All four exact run steps from ci.yml, in their declared working directories: Windows build/test compilation, nogo analyzer build/test compilation, Darwin build/test compilation; rc0. Compile-only job, not native Windows execution. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Default/integration native Windows import closures reach internal/session changes; required vet supplements both passed. Native execution still belongs to PR CI. |

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
A merge requires CI / required and the deferred native Windows job green on the PR's current head. This PASS authorizes PR publication only; the deployer does not merge.

## Computed C3 record

Arrays are compacted by the standard record helper; full execution.json and every raw artifact remain under the evidence root.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/evidence/remote","gate_base":"54fdd2a2c7a024e1594a911c7a7bb8eb130b973b","gate_head":"dc57d09ea34357f9944a5ae769e7048fff3c8bc0","admission":{"class":"remote","floor_gib":25.0,"free_gib":49.91548538208008,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"54fdd2a2c7a024e1594a911c7a7bb8eb130b973b","head":"dc57d09ea34357f9944a5ae769e7048fff3c8bc0","merge":"74fd57bb27a2b7870dc9a17c1638881e38adb001","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"aa5efa4dda90fa481d657606604359c201f1501e0adf62072762b81e8dd52a3a"},"test_exec_bep":{"unit":{"results":434,"remote_executed":434,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1664.017},"farm_test_seconds":16392.554,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":67.098,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=62.27 load5=74.06 load15=39.71 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=44.59 load5=69.26 load15=38.86 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=44.59 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.64 64.20 37.99 10/1079 56165"],"window":{"readings":6,"max_load1":"44.59","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":47620}},"log_dir":"/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":20.08,"run_max_load":27.68,"run_mean_load":25.09,"run_readings":8,"wait_first_load":36.31,"wait_max_load":36.31,"wait_mean_load":26.02,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":96},"top_level_counts_by_reason_class":{"other":256,"environment-absence":49},"tests":{"elided_array":{"items":610,"bytes":254789}}},"test_cmd":{"elided_array":{"items":5,"bytes":2349}},"test_counts":{"PASS":163927,"FAIL":0,"SKIP":624},"diff_tests_executed":"diff_tests_executed:\n  TestWorkerFactoryWithAttributionStampsConfiguredNamedSession PASS (integration-packages-75af79934639abaae69c.log, unit-3d6d3036a2f5902472b5.log)\n  TestSessionManagerStampsConfiguredNamedSession PASS (integration-packages-b55001953ac8d6a84f61.log, unit-9a8186a7345a9beac37a.log)\n  TestWorkerFactoryStampsConfiguredNamedSession PASS (integration-packages-f6049f8b20c27c0f5a7a.log, unit-753c0e3c761abb7535f5.log)\n  TestCreateBeadOnly_DerivesConfiguredNamedSessionFromCityConfig PASS (integration-packages-1a2f03374de01d151211.log, unit-723353f4f1923fba5e16.log)\n  TestCreateStarted_CityConfigOverridesFalseExtraMetaClaim PASS (integration-packages-1a2f03374de01d151211.log, unit-723353f4f1923fba5e16.log)\n  TestCreateStarted_DerivesConfiguredNamedSessionFromCityConfig PASS (integration-packages-1a2f03374de01d151211.log, unit-723353f4f1923fba5e16.log)\n  TestCreate_BoundCityStampsOnlyCanonicalAlias PASS (integration-packages-1a2f03374de01d151211.log, unit-723353f4f1923fba5e16.log)\n  TestCreate_UnboundCityStampsBareCanonicalAlias PASS (integration-packages-1a2f03374de01d151211.log, unit-723353f4f1923fba5e16.log)\n  TestFactoryCityConfigStampsConfiguredNamedSession PASS (unit-481d1d821b2235b34d5b.log)\nGATE_TEST_EVIDENCE_RESULT ok: 9 diff-owned tests verified by name\n"}
```

Full complete C3 execution record retained: 6155 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/evidence/execution.json; SHA256 332573d0e4c9f89d54cec4b692c5f2d1c26024c5c79a0711262bff65a6fe8e4f.
Full complete SKIP import closures retained: 3380 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/skip-import-closures.json; SHA256 0e9ae6344ecde2636992365d692ede0e2a2a7fd9aef048b77cedb5e3c260541f.
Full Windows native reach retained: 300 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/windows-native-reach.json; SHA256 40428fc929cd878693f35221e5514ce5b9e8542b843f333976538d217f2f41ad.
Full complexity zero-growth proof retained: 38 lines; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/complexity-proof.json; SHA256 69fe13efe1786bdb8d4552b8b93e00b9b911a66d15bc20897d6f1d24b7ca5668.

## Exact CI accounting commands

ci-runner-policy: exit0; declared job commands and wrapper argv retained below.

```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh --from /var/tmp/gc-merge-ga-8h0kylx4.v2d99coa -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-8h0kylx4 -- env EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/ci-runner-output python3 .github/workflows/scripts/runner_policy.py
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.10 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.10 wait_max_load=13.10 wait_mean_load=13.10 wait_readings=1 read_errors=0
```
stdout: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/ci-runner-policy/units/gate.w1.stdout.log; stderr: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/ci-runner-policy/units/gate.w1.stderr.log

ci-windows-compile: exit0; declared job commands and wrapper argv retained below.

```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh --from /var/tmp/gc-merge-ga-8h0kylx4.v2d99coa -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-8h0kylx4 -- bash /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/windows-exact.sh
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.01 run_max_load=26.69 run_mean_load=23.94 run_readings=8 wait_first_load=13.01 wait_max_load=13.01 wait_mean_load=13.01 wait_readings=1 read_errors=0
```
stdout: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/ci-windows-compile/units/gate.w1.stdout.log; stderr: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/ci-windows-compile/units/gate.w1.stderr.log

ci-windows-native-vet: exit0; declared job commands and wrapper argv retained below.

```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh --from /var/tmp/gc-merge-ga-8h0kylx4.v2d99coa -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-8h0kylx4 -- bash /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/windows-native-vet.sh
LOAD_GATE_SUMMARY threshold=15 waited_seconds=721 wait_timed_out=0 run_start_load=14.28 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=26.14 wait_max_load=26.14 wait_mean_load=20.62 wait_readings=25 read_errors=0
```
stdout: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/ci-windows-native-vet/units/gate.w1.stdout.log; stderr: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/ci-windows-native-vet/units/gate.w1.stderr.log

Exact windows-lane run steps:

```bash
#!/usr/bin/env bash
set -euo pipefail
(
cd .
GOOS=windows go build ./...
)
(
cd .
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
)
(
cd tools/nogo
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
)
(
cd .
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
)
```

Windows native reach vet supplements:

```bash
#!/usr/bin/env bash
set -euo pipefail
export GOOS=windows GOARCH=amd64 CGO_ENABLED=0
go vet ./internal/credentialprovider ./internal/genshell/... ./internal/mail/exec ./internal/platform/livefile ./internal/processgroup ./internal/runtime/herdr ./internal/session ./internal/sling
go vet -tags=integration ./internal/credentialprovider ./internal/genshell/... ./internal/mail/exec ./internal/platform/livefile ./internal/processgroup ./internal/runtime/herdr ./internal/session ./internal/sling
```

Admission recovery completion: the first wait expired at rc98 without starting a command; normal floor admission later passed at53.2GiB. The explicit retry of only the unstarted control completed at rc0 with same-reason SKIPs; CI accounting then completed serially. No source-suite restart was made.

## Criterion 3 launcher

```bash
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 ISOLATED_TEST_BEAD=ga-8h0kylx4 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-ga-8h0kylx4.v2d99coa --base 54fdd2a2c7a024e1594a911c7a7bb8eb130b973b --bead-json /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/bead.json --owned /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/diff-owned.txt --run-dir /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-8h0kylx4/fresh-gate-20261208.hqh2lpn8/c3/evidence
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-8h0kylx4.c3/evidence
