**Verdict:** **PASS**

# Mac unit and process-shard terminal result retention

Deploy bead: ga-5x4klfre. Review: ga-40bk34sh, PASS. Original build: ga-0h0f5s5s; repaired shard path: ga-8g2huu6w.
Reviewed source: `a4b10c9bdf4304f04425b385034311a1a9dd8679`. Publication branch: `deploy/ga-5x4klfre-gate`, cut at that source; the only additional commit is this gate record.
Pinned base: `origin/main@fc8d43e33b162a0c5646e7ea1f4d8150d45e1d85`. Canonical merge: `5a4f0fcc4a692b97088e3e03862928db9802e699`; tree `741a3220738ceb64ff4a9e558d2389a7c7c34b4f`.
Evidence root: `/var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV`. This is the existing gate round; the one authorized repaired-lane native dispatch was not repeated.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Reviewer independently read all six source commits and passed the resolved reviewed source; no carryover or added implementation. |
| 2 | Acceptance | PASS | Native run 51689639981 retains all four required parents and eight refusal leaves as explicit PASS, with actual checkout/run/job/shard bindings. Linux preflight retains distinct short PASS/SKIP/FAIL and propagates the expected failure exit 1. Five regression tests PASS by name. |
| 3 | Tests and required CI | PASS | Full canonical run exit 0, valid; 595 fresh remote results, 14 native floor steps exit 0; 168871 PASS, 0 FAIL, 626 SKIP. Every required leaf has an account below. |
| 4 | No unresolved HIGH finding | PASS | Zero HIGH findings. The review's 240-line failure-tail limitation is LOW and nonblocking. |
| 5 | Final branch clean | PASS | Reviewed source and canonical merge are clean. Only this evidence record is committed above the source; publication requires an empty porcelain status after that commit. Unrelated pre-existing scratch artifacts are preserved outside the checkout for that check. |
| 6 | Merge state and build | PASS | Canonical clean merge builds all 1,532 targets; remote build/nogo pass. No rebase. Current target integration remains merge-time work. |
| 7 | Single feature theme | PASS | Eight files implement CI result retention and identity, Mac shard invocation, regression tests, testing instructions and resource census. |

merge_state: clean (origin/main@fc8d43e33b162a0c5646e7ea1f4d8150d45e1d85)
gate_base_kind: current-tip (snapshot at materialization)
merge_validation: canonical clean merge built and tested; MPR validates current integration at merge time
tests_green: true
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_cmd: `env GC_CITY_ROOT=/home/jaword/projects/gc-management GC_RIG=gascity GC_RIG_ROOT=/home/jaword/projects/gascity GC_AGENT=gascity/deployer GC_TEMPLATE=gascity/deployer BEADS_ACTOR=gascity/deployer BEADS_DIR=/home/jaword/projects/gascity/.beads GC_DIR=/home/jaword/projects/gc-management/.gc/worktrees/gascity/deployer GC_BEADS_SCOPE_ROOT=/home/jaword/projects/gascity GC_GATE_REMOTE_ENABLED=1 GC_GATE_DELTA=shadow GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 GC_GATE_LOAD_DEFER_MAX=3 ISOLATED_TEST_BEAD=ga-5x4klfre LOAD_GATE_THRESHOLD=15 LOAD_GATE_MAX_WAIT=1800 LOAD_GATE_FLOOR_MAX_WAIT=600 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-5x4klfre.JjC08n3v --base fc8d43e33b162a0c5646e7ea1f4d8150d45e1d85 --bead-json /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/suite-bead.json --owned /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/owned.txt --run-dir /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/criterion3/evidence`
test_counts: 168871 PASS, 0 FAIL, 626 SKIP (top-level terminal events summed per job, not unique tests)
test_log_dir: /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/criterion3/evidence/remote/logs (609 retained per-job logs)
diff_tests_executed: TestGoTestObservableIdentityBindsToTheActualCheckout PASS, TestGoTestObservableIdentityWithoutACheckoutSaysUnknown PASS, TestGoTestObservableRetainsEveryTerminalResult PASS, TestMacCmdGCJobStepsRetainNamedResultsWithoutTiming PASS, TestMacTestStepsCarryRunIdentityIntoTheWrapper PASS
waiver_ref: none
failure_attribution: none
platform_lane_log: n/a (no Windows-tagged owned test)
heavy_mode: none (classifier verified)
owned_topup: empty; every owned test passed in the full run
floor_topup: complete; 14 steps exit 0; remote slot released before the native floor
latency_leg: complete, attempt 1, clear farm probe, measured, exit 0

## Native first-run and acceptance evidence

ci_lane_run: https://github.com/gastownhall/gascity/actions/runs/51689639981 — workflow_dispatch, suite=smoke, go_test_count=1, attempt 1, success.
Mayor grant gcg-43723777 authorized that one dispatch and guarded pre-PASS branch push. Workflow ref and actual checkout both carry the reviewed repair. All 12 process shards completed successfully. Eighteen raw-log hashes and 14 invocation identities were independently verified. Unit job 159784924341 contains the three non-CLI parents; process-shard 11 job 159784924510 contains the refusal parent and all eight leaves:

- `TestParseWorktreeList`: PASS.
- `TestIdleSeparatedPromptsStaySeparate`: PASS.
- `TestInterruptMidTurnContinuesTheLoop`: PASS.
- `TestGcBeadsBdRefusesManagedStartInRefusedScopes`: PASS.
- `TestGcBeadsBdRefusesManagedStartInRefusedScopes/redirecting/start`: PASS.
- `TestGcBeadsBdRefusesManagedStartInRefusedScopes/redirecting/restart`: PASS.
- `TestGcBeadsBdRefusesManagedStartInRefusedScopes/redirecting/start-managed-refusal-alone`: PASS.
- `TestGcBeadsBdRefusesManagedStartInRefusedScopes/redirecting/recover`: PASS.
- `TestGcBeadsBdRefusesManagedStartInRefusedScopes/stray/start`: PASS.
- `TestGcBeadsBdRefusesManagedStartInRefusedScopes/stray/restart`: PASS.
- `TestGcBeadsBdRefusesManagedStartInRefusedScopes/stray/start-managed-refusal-alone`: PASS.
- `TestGcBeadsBdRefusesManagedStartInRefusedScopes/stray/recover`: PASS.

SKIPs stay separate from PASS. The observer probe's deliberate failure is expected probe evidence, not a product failure. Five owned regression tests passed in the native unit log as well as the fresh remote unit phase. This gate made no change to PR #10186's head or publication state; the reviewer recorded that it had already merged before this repaired source. No repeat native dispatch or workaround was used.

## Full suite, policy, drift and SKIPs

All 595 farm results satisfy the uncached remote predicate, attempt 1, start inside their phase window; all 1,190 raw artifacts and 595 reader copies were independently hash/byte checked. Phase counts: unit 453, acceptance 26, integration-packages 98, integration-full 17, integration-latency 1. The separate latency leg passed on a clear probe. No latency test ran in integration-full. Split-strict is not required: no storage input glob changed. Delta shadow mode selected the complete suite.

policy_lane: PASS — pinned-base `make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'`; all 1,532 targets built. The interrupted original policy build is not credited; its remote-guarded replacement passed.
drift_lane: PASS — `make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback'` then `git diff --exit-code`, empty diff.
format_lane: PASS — `bazel test --config=remote-exec --noremote_local_fallback --config=ci //:go_format_test`.
shell_guards: PASS — pinned-base `make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary`.
Every fast lane ran in its own fresh view before the full suite. These lanes and the full suite cover `make check`; no API/dashboard change requires a preview.

skip_justification: Remote 610 SKIP events at 318 unchanged sites, each line_in_hunk=no; no changed input or shared test-helper hunk in their tagged test-binary import closures. Environment-absence cases were selected for the native floor. Floor inventory: 74 SKIP events including children, 47 unchanged sites, no changed-input/helper reach; top-level floor counts 24 PASS/16 SKIP. Remaining reasons are explicit platform/capability/opt-in, store-topology fixtures, optional providers and attached-tmux-client requirements. No owned SKIP, no changed reason needing a base measurement, and no SKIP counted as PASS. Printed reasons and site/closure proofs remain in the retained inventories.

## CI-required closure

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-5x4klfre.JjC08n3v fc8d43e33b162a0c5646e7ea1f4d8150d45e1d85 a4b10c9bdf4304f04425b385034311a1a9dd8679 origin`; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; `6 LEAF jobs need a status`.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | exit 0; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/ci-required/closure.txt |
| runner-policy | LOCAL-PASS | exit 0; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/ci-required/runner-policy.log |
| credential-provider-windows | DEFERRED-TO-PR-CI | /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/ci-required/credential-windows-reach.txt; reason=non-linux-runner; Windows reach none |
| windows-lane-test | DEFERRED-TO-PR-CI | /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/windows-native-reach.json; reason=non-linux-runner; Windows reach none |
| windows-lane | LOCAL-PASS | exit 0; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/ci-required/proof/windows-lane/output.txt |
| pack-gate | LOCAL-PASS | exit 0; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/ci-required/proof/pack-gate/output.txt |

The two Linux lane scripts reproduce every job run step and its environment, sequentially in fresh views behind the ordinary load/isolation wrappers. Windows cross-compile commands: `GOOS=windows go build ./...`; `GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...`; from tools/nogo, `GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...`; `GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...`. Pack commands: `scripts/update-bundled-gastown-pack --check` and `GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live`, with the workflow's retry loops. Pack network precondition `git ls-remote https://github.com/gastownhall/gascity-packs.git refs/heads/main` exit 0, empty stderr. Runner policy uses EVENT_NAME=pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH empty and a retained GITHUB_OUTPUT file.

windows_reach: credential-provider-windows none (helper exit 0); windows-lane-test none (its own Windows-tagged allowlist import closure, exit 0); cross-compilation is not native Windows test execution.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
Gate PASS authorizes PR-open only. Merge requires green CI / required on the PR head and successful deferred jobs, except where their actual path filter is false.

## Load receipts

Ordinary threshold 15 and bounded waits were unchanged. Freezer pauses explain the long format/drift wall times; no test was relaunched for those pauses. Timed-out ordinary waits proceed and are not test failures.

- format: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=6274 wait_timed_out=1 run_start_load=30.82 run_max_load=71.63 run_mean_load=56.97 run_readings=11 wait_first_load=27.40 wait_max_load=47.76 wait_mean_load=30.72 wait_readings=49 read_errors=0`; exit 0; `/var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/fast-format-output.txt`.
- policy: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=92.78 run_max_load=105.07 run_mean_load=100.36 run_readings=6 wait_first_load=29.30 wait_max_load=99.62 wait_mean_load=70.53 wait_readings=61 read_errors=0`; exit 0; `/var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/fast-policy-rbe-replacement-output.txt`.
- drift: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=8362 wait_timed_out=0 run_start_load=12.32 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=97.13 wait_max_load=97.13 wait_mean_load=59.56 wait_readings=54 read_errors=0`; exit 0; `/var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/fast-drift-output.txt`.
- guards: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.88 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.88 wait_max_load=13.88 wait_mean_load=13.88 wait_readings=1 read_errors=0`; exit 0; `/var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/fast-guards-output.txt`.
- windows-lane: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=71.01 run_max_load=95.66 run_mean_load=88.72 run_readings=18 wait_first_load=23.55 wait_max_load=71.01 wait_mean_load=33.37 wait_readings=61 read_errors=0`; exit 0; `/var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/ci-required/proof/windows-lane/output.txt`.
- pack-gate: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1800 wait_timed_out=1 run_start_load=71.45 run_max_load=89.11 run_mean_load=87.30 run_readings=8 wait_first_load=79.31 wait_max_load=92.49 wait_mean_load=58.10 wait_readings=61 read_errors=0`; exit 0; `/var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/ci-required/proof/pack-gate/output.txt`.
- native floor: `{"read_errors": 0, "run_max_load": 25.08, "run_mean_load": 24.79, "run_readings": 9, "run_start_load": 24.46, "threshold": 15, "wait_first_load": 25.54, "wait_max_load": 37.35, "wait_mean_load": 29.18, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 600}`.

## Retained evidence

Full execution.json retained: 6212 lines; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/criterion3/evidence/execution.json; SHA256 71fdf4a76c67fcbe1f0ff37020a8628a7ce3d6ea05217ef3c88d85da724f3f90.
Full by-name full-suite account retained: 11 lines; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/by-name-final-current-turn.txt; SHA256 5a09b12f9d225d158da3b9f2bae89c25b2ddacabc5242623bd008c6a111d4343.
Full final SKIP and native floor verification retained: 32 lines; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/final-skip-and-floor-audit.json; SHA256 123622c35b70a0c8ece95e35b0b3f36caf30a100d2975d836f5989cb353e3250.
Full native named result and identity proof retained: 186 lines; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/native-independent-reverify.json; SHA256 dc99c3f4e87f17769f5757669f1b4f5a67644927cbe3ca5ddce8ac7fc0574ade.
Full native log SHA256 manifest retained: 18 lines; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/mac-run-51689639981/SHA256SUMS; SHA256 654eb1bd892817a81c54328f937efad065f1f3117356c97217d013a7ecb881e5.
Full remote SKIP site and import-closure proof retained: 7939 lines; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/skip-review-plan.json; SHA256 f0e92c2c27104ecd7c59cd74fc312377d5fb4816cea297c43817c62d8ba682e0.
Full native floor SKIP site and import-closure proof retained: 971 lines; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/native-skip-review-plan.json; SHA256 e4c167b7c0dd93af11ccd6296000ef911567985a8f7294231a38f6ef088c41c6.
Full fast-lane commands and receipts retained: 98 lines; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/fast-receipts.json; SHA256 715f9cb5d1b6fb20c2eb1946304892c89c6894eeafd3a4dcf80ced6e412cebef.
Full CI-required commands and accounts retained: 69 lines; /var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/ci-required/account.json; SHA256 a6dcaa0b058f995e15f9f18423a174c1726775e207853f9d52c21ead1d174939.

Compact canonical execution record (large arrays remain in the files above):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/criterion3/evidence/remote","gate_base":"fc8d43e33b162a0c5646e7ea1f4d8150d45e1d85","gate_head":"a4b10c9bdf4304f04425b385034311a1a9dd8679","admission":{"class":"remote","floor_gib":25.0,"free_gib":483.1446838378906,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"fc8d43e33b162a0c5646e7ea1f4d8150d45e1d85","head":"a4b10c9bdf4304f04425b385034311a1a9dd8679","merge":"5a4f0fcc4a692b97088e3e03862928db9802e699","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"93b0ec9f7725ccae5ca9549b81f4705141d4729d0fb7e6cc868e0ab7c523df7a"},"test_exec_bep":{"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":15411.164,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":54.221,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=10.15 load5=8.43 load15=12.99 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=7 max_load1=13.52 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 12.67 9.34 13.13 28/1152 39658"],"window":{"readings":7,"max_load1":"13.52","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44910}},"log_dir":"/var/tmp/gc-gate-ga-5x4klfre-run.YbdVZXiV/criterion3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":24.46,"run_max_load":25.08,"run_mean_load":24.79,"run_readings":9,"wait_first_load":25.54,"wait_max_load":37.35,"wait_mean_load":29.18,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":507,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":610,"bytes":222790}}},"test_cmd":{"elided_array":{"items":5,"bytes":2104}},"test_counts":{"PASS":168871,"FAIL":0,"SKIP":626},"diff_tests_executed":"diff_tests_executed:\n  TestGoTestObservableIdentityBindsToTheActualCheckout PASS (unit-9f907e0fea7ca680f21c.log)\n  TestGoTestObservableIdentityWithoutACheckoutSaysUnknown PASS (unit-b0c13e82fd961ff4f637.log)\n  TestGoTestObservableRetainsEveryTerminalResult PASS (unit-81d8a9af827e251f6b12.log)\n  TestMacCmdGCJobStepsRetainNamedResultsWithoutTiming PASS (unit-271bc77ad6715453dfe1.log)\n  TestMacTestStepsCarryRunIdentityIntoTheWrapper PASS (unit-db0feb4ad70da6248282.log)\nGATE_TEST_EVIDENCE_RESULT ok: 5 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-5x4klfre.c3-mac-retention/evidence
