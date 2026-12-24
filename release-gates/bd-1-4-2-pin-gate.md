**Verdict:** **PASS**

# bd / beads 1.4.2 pin release gate

Evaluated 2026-12-24T13:54:27.559725+00:00; deploy bead ga-3cxb0s3z; build ga-4vzxkhbi; review ga-2vz7tvth.

- Original reviewed source: `1f153298fd29f3d37b198e78fc73334de1ee3a22`.
- Authorized deploy source: `f933cfa036b4a4d0ce2def598a92cfe1c0f4d528` on `deploy/ga-3cxb0s3z-gate`.
- Gate base: `71e328a3dabba0b27967b7492680f7a581e6ce22`; canonical merge: `8250e63cf1d6a00a43524c4e61cbfdc1ae3bd2e0`.
- Original merge: `9c527611d5a633d2e437d440e74ca4e1b2345318`. All three source/merge trees are `9930510d667fdb3a98ca6309391c45c278014ce3`.
- `review_carryover_verified`: mayor mail gcg-42560513 permits this exact equal-tree recut to include main's Mac test fixes before raw-head workflow dispatch. Original/re-cut commit pairs have independently equal stable patch IDs: red `0e837deeb102a41d354d9220206a21e1bcf0f0d5`, green `6cb106645036622a75ef179fbee27633083d48e3`. No additional implementation changes.
- `deploy_mode: remote`; `base_ref: origin/main`; `merge_state: clean (origin/main@71e328a3dabba0b27967b7492680f7a581e6ce22)`; `gate_base_kind: current-tip`.
- `merge_validation`: the pinned clean merge was built and tested; PR CI and MPR must validate the merge against the base current at merge time. This clearance authorizes PR-open only.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — closed review ga-2vz7tvth records PASS on the original reviewed source; mayor's explicit equal-tree authorization and recomputed tree/patch proofs carry it to the deploy source. |
| 2 | Acceptance | PASS — bd/library/CI/image pins are 1.4.2; the unchanged 1.4.0 inventory remains beside the added 1.4.2 inventory; current inventory, previous/current CLI contracts and conditional-release contract pass. Eleven new indirect UI dependencies are expected. All 172 schema SQL files match between releases; schema remains v74/31. Prepared PR body explains all three points. |
| 3 | Tests and required CI | PASS — complete fresh canonical suite, native floor, required split-strict lane, clear-probe latency lane, named changed tests and six required-CI leaf jobs pass; dispatch failures are separately attributed below. |
| 4 | Review findings | PASS — zero unresolved HIGH findings. Two upstream/documentation LOW observations remain as recorded by the reviewer; neither changes the reviewed acceptance contract. |
| 5 | Clean branch | PASS — no tracked or untracked changes before adding this gate record; final publication adds only this record and requires a clean checkout after its commit. A provider-materialized, untracked skill symlink was preserved outside the checkout; backing skill files were untouched. |
| 6 | Merge and build | PASS — clean merge at the pinned base; detached remote `bazel build --config=remote-exec --noremote_local_fallback //...` ended rc=0, 1,532 targets. The authorized recut has exactly its tree. |
| 7 | One theme | PASS — one dependency pin and the compatibility inventory required to use it; no independent feature is bundled. |

## Canonical test evidence

`fast_lane: PASS` before the suite. Each lane used its own fresh tree.

- `format_lane`: `bazel test --config=remote-exec --noremote_local_fallback //:go_format_test`, rc=0.
- `drift_lane`: `BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync` then `git diff --exit-code`, rc=0, no drift.
- `policy_lane`: load-gated, isolated `make lint` through `gate-base.sh run`, rc=0; Bazel build/nogo passed. Initial policy wait was stopped under mayor's protected-window instruction, with no test verdict; the later post-window lane passed.
- `guard_lane`: `make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary`, rc=0. Canonical phase 1 independently ran `make -k check`.
- `known_red_precheck: proceed reason=fix-carrying`; build ga-4vzxkhbi fixes tracker ga-6inm7n0x.
- `ancestry_scope: PASS` with accepted deploy ga-3cxb0s3z and its verified build ga-4vzxkhbi; no cascade, ID-free or stacked claim. `heavy_mode: none`; `waiver_ref: none`; no gascity waiver was used.

`test_cmd`: detached `gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-3cxb0s3z.recut.6daavmhj --base 71e328a3dabba0b27967b7492680f7a581e6ce22 --bead-json /var/tmp/gc-heavy-gate/runs/ga-3cxb0s3z.c3-evidence/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-3cxb0s3z.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-3cxb0s3z.c3-evidence/evidence`, rc=0; driver terminal `status=complete units=1/1 failed=0`.

`test_cmd_scope: full-suite`; `test_exec_mode: remote-exec`; all five farm phases disabled test-result cache credit and local fallback. Shared flags: `--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=<phase>.bep.json`.

| Phase | Command after shared flags | Fresh remote results | Result |
|---|---|---:|---|
| Unit/policy | `make -k check` | 453 | PASS |
| Acceptance | `bazel test --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests` | 26 | PASS |
| Integration packages | `bazel test --config=integration //test:integration_packages` | 98 | PASS |
| Full integration | `bazel test --config=integration --test_arg=-test.v --test_arg=-test.skip='^(TestGcBdLatencyBudget\|TestGcSeatHookLatencyBudget)$' //test/integration:integration_test` | 17 | PASS |
| Latency | same integration target, only the two tests from `gate-latency-tests.txt`, unsharded under the farm load probe | 1 | PASS |

`test_exec_bep`: 595/595 phase results executed remotely, attempt 1, inside their phase window; zero local/remote cache credits and zero other strategies. Required split-strict additionally passed 30 shards across both planned targets, with its workflow verdict step rc=0. `farm_test_seconds: 14374.348`. `owned_topup: []` (all four changed tests already passed on the farm). `floor_topup: complete`, all 14 native steps rc=0, including beadstest, Darwin compile and both runner self-tests; remote slot released before the floor.

test_counts: PASS=168500 FAIL=0 SKIP=630

Counts are column-zero result lines summed across 609 retained logs, not distinct tests; subtests are not counted.

```text
diff_tests_executed:
  TestInitJudgeSplitBDMatchesGcBdVerdictOnRealBinaries PASS (integration-packages-509ef0a6cd81866833cc.log)
  TestInventoriesAreWellFormed PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestBazelToolPATHPrependsEachToolDirectory PASS (unit-1b179f45ef5775330c52.log)
  TestAgentImageRebuildsBDAndGCWithPatchedGRPC PASS (unit-271bc77ad6715453dfe1.log)
GATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name
```

`test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-3cxb0s3z.c3-evidence/evidence/remote/logs`. Independent read used `gate-test-evidence-lane.py` with the exact launch bead JSON; no external-lane account and no Windows-tagged changed test. `platform_lane_log: n/a`.

`skip_justification`: no changed test SKIPs or FAILs. Farm inventory has 614 skip events, including 103 environment-absence events that selected the native floor. All 319 unique farm skip sites and every native skip site are UNCHANGED. The only shared hunks are integration TestMain's runfile pin and the version constant; a focused same-tag, uncached remote BASE run reproduced all 14 integration skips, and `--compare-skips` reported 14 pre-existing, zero new/reason-changed (rc=0). Remaining skips are unchanged platform, provider-capability, opt-in, helper-process or tracked-placeholder guards. Native skip reasons and source-site proofs are retained. One farm inventory entry lacked a parsed reason because parallel output changed test context: raw log line 725 prints the unchanged `call_budget_test.go:537` reason for `TestCrashInjectionCallBudgetMolecule/fail` (ga-vnycm2.27); it is recorded in the audit. Historical migration coverage is supplied by the actual native Nightly job, not its Bazel SKIP.

`load_threshold: 15`; `load_waited_seconds: 601`; `load_wait_timed_out: 1`; `run_start_load: 56.36`; `run_max_load: 57.23`; `run_mean_load: 50.6`; `run_readings: 8` (native floor). The ordinary bounded wait timed out and proceeded as specified. The policy lane separately waited 1,801s, timed out, then ran at load 74.53 / max82.72 / mean78.90 / 3 readings and passed. `rbe_state`, admission, phase BEP predicates, latency probe and floor accounting are in the compact record below.

## Acceptance and dispatched lanes

- Current `TestBdCommandInventoryCurrent` and the real-binary split judge PASS with the 1.4.2 tool. Both inventory files parse; gzip payloads match JSON; the old inventory is byte-identical to base and both are embedded.
- `bd_cli_contract_prev_test` uses bd1.4.0; `bd_cli_contract_current_test` and `bd_conditional_release_contract_test` use bd1.4.2: all PASS, 97 contract result lines, zero FAIL/SKIP. Raw Bazel framing and the canonical byte0x16-only normalized reader views are both retained.
- Nightly's real `check-embedded-pins --skip-bundled` passed, reporting bd1.4.2/latest1.4.2. Native `TestSplitStorageMigratedFormulaCompletes/MigratedByV150RC1` and `TestBeadsProxiedDefaultNativeLane` PASS by name (12 supplementary top-level PASS, zero FAIL/SKIP).
- 11 indirect modules arise from beads `internal/managedroot` importing `internal/ui`, including lipgloss v2 and its terminal/color stack. Previous/current migration SQL files are identical, v74/31; Go code in the schema package changed.
- `ci_lane_run` is the first real DISPATCHED run at `f933cfa036b4a4d0ce2def598a92cfe1c0f4d528` for each edited workflow: [Fork Verify](https://github.com/quad341/gascity/actions/runs/51504688017) SUCCESS; [Ollama Acceptance C](https://github.com/gastownhall/gascity/actions/runs/51504727138) SUCCESS; [Nightly](https://github.com/gastownhall/gascity/actions/runs/51504707227) complete, required runtime/pin jobs SUCCESS, audit/summary FAILURE attributed below; [RC Gate](https://github.com/gastownhall/gascity/actions/runs/51504747540) complete, its required-CI child jobs SUCCESS and three failures attributed below. RC covers `mac-regression.yml`: child-result verified 30 SUCCESS, zero skipped. Overall Nightly/RC are recorded as failure, not represented as green.
- The mayor-approved extra fork branch was deleted only after retaining and hashing its successful run; origin's deploy branch was preserved. No workflow was rerun to manufacture a pass.

`failure_attribution` (all three opened trackers predate this run; unchanged failing tests/checks, no failing-package production overlap, no census/policy growth or new runnable test target/file; proof 3(d) measured at the pinned base in this gate):

| Failure | Tracker | Independent BASE proof |
|---|---|---|
| Nightly strict `TestDatedWaiversAgainstToday` and dependent summary | ga-aohoshzt | Uncached remote base run reproduced the same five findings; base and source condition match. Sighting 55063a50-c951-5bd4-8a94-b9759079207b read back. |
| RC bundled-pack release guard | ga-51x2tp39 | Exact `scripts/check-embedded-pins --bd-advisory` exits1 at base/source for the same e38ce9cc55d1 /137-file stale bundle, while the changed bd pin itself is current. Sighting bdd7598f-fed7-5e56-b2e5-32f9ad6152fd read back. |
| RC `TestTutorial01Cities/PrimaryWizardFlow` | ga-4a8a1tyb | Same native tutorial shard5/6 at base reproduces wrapper/no-Go-build-info refusal and missing hello.py. Sites274/299 unchanged. Sighting ab1320fb-df2c-5e80-9d69-5f9ea877fff5 read back. |

Two initial base-SKIP setup probes executed no test: first lacked fresh-view remote config; second was refused because the evidence directory was0755. The third used0700 and configured its own fresh base view; its terminal rc0 and 14/14 comparison supply the proof. They are not suite failures or retries of failed tests.

## Required CI accounting

`ci_required_closure`: `python3 ci_required_triggers.py /var/tmp/gc-merge-validate.ga-3cxb0s3z.recut.6daavmhj 71e328a3dabba0b27967b7492680f7a581e6ce22 f933cfa036b4a4d0ce2def598a92cfe1c0f4d528 origin`, run after canonical suite and 3c. Merged workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; **6 LEAF jobs need a status**. `check` and `ci-required` only aggregate; they were also verified success.

`ci_required_accounting`:

| Leaf job | Status | Exact-source first-run evidence |
|---|---|---|
| runner-policy | CI-PASS | [159171631096](https://github.com/gastownhall/gascity/actions/runs/51504747540/job/159171631096) |
| windows-lane | CI-PASS | [159171736712](https://github.com/gastownhall/gascity/actions/runs/51504747540/job/159171736712) |
| windows-lane-test | CI-PASS | [159171736752](https://github.com/gastownhall/gascity/actions/runs/51504747540/job/159171736752) |
| changes | CI-PASS | [159171736771](https://github.com/gastownhall/gascity/actions/runs/51504747540/job/159171736771) |
| credential-provider-windows | CI-PASS | [159171858169](https://github.com/gastownhall/gascity/actions/runs/51504747540/job/159171858169) |
| pack-gate | CI-PASS | [159171858191](https://github.com/gastownhall/gascity/actions/runs/51504747540/job/159171858191) |

`windows_reach`: go.mod, go.sum, internal/testenv/bazel_tools.go, internal/testenv/bazel_tools_internal_test.go (tool rc0). Actual Windows child jobs passed at this exact source, so no deferral/vet substitute is used. `deferred_to_pr_ci: none`; `not_covered: none`. All CI-PASS accounts name the real RC run, permitted because this diff edits CI configuration. CI / required must still be green on the final PR head before merge.

## Retained proof

Full execution.json retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-3cxb0s3z.c3-evidence/proof/execution/execution.json; SHA256 95559acecbc69628ef6c914cf0ee6861c596d5024d927feb71eeb87b204d035c.
Full BEP and execution checksums retained: 16 lines; /var/tmp/gc-heavy-gate/runs/ga-3cxb0s3z.c3-evidence/proof/execution/SHA256SUMS.txt; SHA256 c416df5ee45ab7eddb0e3879f056a99267fdee1de3a4f3c0ec66b0d016e5b202.
Full farm skip inventory retained: 4914 lines; /var/tmp/gc-heavy-gate/runs/ga-3cxb0s3z.c3-evidence/proof/execution/skip-inventory.json; SHA256 898f39af395434c0e1f71e48ca964a19d2a292109d86821e5edefbac632bd4e2.
Full farm skip source sites retained: 319 lines; /var/tmp/gc-gate-ga-3cxb0s3z-run.j0_61jeq/proof/skip-audit/sites.txt; SHA256 6e1edf588a9aeaad3f180455bc69d6a74094888d07e4cd477651696bf027c49b.
Full native skip source sites retained: 47 lines; /var/tmp/gc-gate-ga-3cxb0s3z-run.j0_61jeq/proof/skip-audit/native-sites.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full base skip comparison retained: 16 lines; /var/tmp/gc-gate-ga-3cxb0s3z-run.j0_61jeq/proof/base-integration-skips-v3/compare-skips.txt; SHA256 5baa9c10a947db6d037c8507db0969ec89a24d7dba0c7a6662fb7785d4729e5f.
Full retained CI packet manifest retained: 396 lines; /var/tmp/gc-gate-ga-3cxb0s3z-run.j0_61jeq/proof/ci-evidence/retention-manifest.json; SHA256 348fe11345a4b6a769b5b73344ecce7e65a48d5f88a8b412fae4fe562f01118d.
Full policy terminal proof retained: 157 lines; /var/tmp/gc-gate-ga-3cxb0s3z-run.j0_61jeq/proof/policy-postwindow/retained-output.log; SHA256 295eb426c80eb6dbd8e691011279190ddde128de1d47dc649d02a9ccbe832a7e.
Full tutorial attribution proof retained: 30 lines; /var/tmp/gc-gate-ga-3cxb0s3z-run.j0_61jeq/proof/base-tutorial/attribution-proof.json; SHA256 b1d7830cdafef99ac279d410050140961c53d09f74353505566f0a4253e9dcf4.
Full required-CI closure retained: 17 lines; /var/tmp/gc-gate-ga-3cxb0s3z-run.j0_61jeq/proof/ci-final-account/closure.txt; SHA256 9b9e03a5a606699362b50e9430246fc3f86171b1a83ffcfa2abf56b4348484e5.
Full required-CI jobs retained: 50 lines; /var/tmp/gc-gate-ga-3cxb0s3z-run.j0_61jeq/proof/ci-final-account/leaf-jobs.json; SHA256 845690dfa188744992cea590a2f2df31ffb2d04cf727914daea8e98eceb265ec.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-3cxb0s3z.c3-evidence/evidence/remote","gate_base":"71e328a3dabba0b27967b7492680f7a581e6ce22","gate_head":"f933cfa036b4a4d0ce2def598a92cfe1c0f4d528","admission":{"class":"remote","floor_gib":25.0,"free_gib":773.3790245056152,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"71e328a3dabba0b27967b7492680f7a581e6ce22","head":"f933cfa036b4a4d0ce2def598a92cfe1c0f4d528","merge":"8250e63cf1d6a00a43524c4e61cbfdc1ae3bd2e0","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"4bdc9f40a038580fedf4f570a30b2faf9f0f7a5b256b3fcf5bf7254adf1cc92d"},"test_exec_bep":{"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1412.832},"farm_test_seconds":14374.348,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":75.107,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=53.88 load5=56.83 load15=29.30 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=45.59 load5=54.96 load15=28.98 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=45.59 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 35.48 52.06 28.58 7/932 42404"],"window":{"readings":8,"max_load1":"45.59","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44793}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-3cxb0s3z.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":601,"wait_timed_out":1,"run_start_load":56.36,"run_max_load":57.23,"run_mean_load":50.6,"run_readings":8,"wait_first_load":59.67,"wait_max_load":61.23,"wait_mean_load":56.26,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":225519}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":168500,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestInitJudgeSplitBDMatchesGcBdVerdictOnRealBinaries PASS (integration-packages-509ef0a6cd81866833cc.log)\n  TestInventoriesAreWellFormed PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestBazelToolPATHPrependsEachToolDirectory PASS (unit-1b179f45ef5775330c52.log)\n  TestAgentImageRebuildsBDAndGCWithPatchedGRPC PASS (unit-271bc77ad6715453dfe1.log)\nGATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-3cxb0s3z.c3-evidence/evidence
