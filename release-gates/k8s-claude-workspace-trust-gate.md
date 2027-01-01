**Verdict:** **PASS**

# Claude pod workspace trust — ga-4346wety

Evaluated 2026-11-28T21:33:26+00:00.
Reviewed source: `5d866b0a30c58c42b4672504e2d390e675784a0f`. Gate base: `aa76ef5838d3edbe77dbfd2bc88f378b56f119e4` (`origin/main`).
Gate merge: `e65385cb9caaa789d197a7dafc754b579d72dbd7`; tree `94545a0337b0de6375728520b07ff5146f05c9bb`.
DEPLOY_MODE: remote; publication remote: fork.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Review ga-6318675s records `verdict: pass` for the exact reviewed source. No carryover or reviewer-added commit. |
| 2 | PASS | AC1–5 checked below against source, fresh tests and retained exact-source live evidence. |
| 3 | PASS | Full five-phase Bazel chain, local floor and required-job accounting below; zero failed tests. |
| 4 | PASS | Zero unresolved HIGH review findings. The review's minor hardening/comment notes remain non-blocking; credential bootstrap follow-ups are separately tracked. |
| 5 | PASS | Source/merge checkouts have no tracked edits. Publication adds only this gate record; final clean status checked after its commit. |
| 6 | PASS | Clean pinned merge; `bazel build --config=remote-exec --noremote_local_fallback --keep_going //...` including nogo passed. Evidence: `/var/tmp/gc-gate-ga-4346wety-g0mw3s41/c6-run`. |
| 7 | PASS | One feature: pod workspace trust. The test, build and resource-policy/census changes support that feature. Ancestry permits the confirmed build ga-61pa5gih.6 and original review ga-1yy7dlq5; no unrelated commits. |

merge_state: clean (origin/main@aa76ef5838d3edbe77dbfd2bc88f378b56f119e4)
gate_base_kind: current-tip
merge_validation: clean merge result tested above; merge authority verifies the current PR head and merge result before merging.

## Acceptance

- AC1: six city/rig/per-bead and staged/prebaked cases passed using the generated shell and projected manifest environment.
- AC2: custom config, state/credential preservation, opt-out and non-Claude controls passed. The dynamic-user case verifies the HOME state file after a cleared login environment. Only the assigned directory gains trust.
- AC3: all ten `TestPodClaudeTrustBeforeLaunch` subtests passed, including two launches per path case, the unprepared-directory negative control and the dynamic-user case. Named results: `/var/tmp/gc-heavy-gate/runs/ga-4346wety.c3/evidence/remote/logs/unit-2251cceadd8aa1870022.log`.
- AC4: independently inspected the investigator's exact-source artifacts; six retained files match their SHA256 inventory. A default-identity rig worker at `/workspace/rigs/demo2` closed dt-6pk in 60 seconds without a trust pre_start; its actual state target was `/home/gcagent/.claude/.claude.json`. The dynamic-user live control verifies `/home/gcdyn/.claude.json` and an untrusted control directory. Its separate onboarding/session-environment defects remain tracked; this gate makes no dynamic-user end-to-end completion claim. Workarounds and cleanup are listed in `/var/tmp/gc-gate-ga-4346wety-g0mw3s41/ac4-independent-evidence.md`.
- AC5: non-Claude/opt-out and staged/prebaked controls passed. Complexity zero growth passed rule (ii): base and merge have the same 273 baseline-violation rows, no worse row, and the pinned `complexity-diff` prints no threshold changes. Baseline unchanged. `/var/tmp/gc-gate-ga-4346wety-g0mw3s41/complexity-verified.json`.

## Test evidence

Evidence root: `/var/tmp/gc-heavy-gate/runs/ga-4346wety.c3/evidence`. Run root: `/var/tmp/gc-gate-ga-4346wety-g0mw3s41`.

test_cmd: `gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-4346wety.uhd_u9yi --base aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 --bead-json /var/tmp/gc-gate-ga-4346wety-g0mw3s41/bead.json --owned /var/tmp/gc-gate-ga-4346wety-g0mw3s41/owned.tsv --run-dir /var/tmp/gc-heavy-gate/runs/ga-4346wety.c3/evidence` (detached).
The unit phase runs `make -k check`, including `bazel test //...`; acceptance, integration-packages, full integration excluding the latency list, and the separate latency leg follow. All use `--config=remote-exec --nocache_test_results --noremote_local_fallback`; exact phase commands remain in execution.json and each phase's stdout.

test_cmd_scope: full-suite
test_counts: 159863 PASS / 0 FAIL / 618 SKIP (top-level results, counted once per job; includes repeated tests).
diff_tests_executed: TestPodClaudeTrustBeforeLaunch PASS (all ten subtests); TestPodTrustProbe PASS (subprocess double; no-op without its parent marker).
test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-4346wety.c3/evidence/remote/logs` (571 retained logs).
heavy_mode: none
waiver_ref: none
ci_lane_run: n/a (no CI configuration change)
policy_lane: pinned `make lint` (nogo) PASS; unit `make -k check` shell guards PASS.
drift_lane: `make bazel-sync` followed by `git diff --exit-code` PASS in a fresh view.
format_lane: pinned `make fmt-check` PASS in a separate fresh view.

skip_justification: every reason is inventoried in execution.json. Farm skips comprise 514 intentional/platform/opt-in rows and 90 environment-absence rows (includes subtests). Every environment-absence root was selected for the required native floor; remaining native skips retain their reasons. None is diff-owned. The changed runtime tests executed with no skips; unchanged capability, platform and absent-service skip branches do not establish acceptance for this change.

floor_topup: 16/16 complete; beadstest, environment-absence roots, Darwin compile and runner self-tests all completed. owned_topup: empty (both owned tests ran on the farm).
latency_leg: measured, probe clear; both configured latency budgets PASS.
load_threshold: 15; load_waited_seconds: 240; load_wait_timed_out: 0; run_start_load: 14.49; run_max_load: 15.45; run_mean_load: 14.89; run_readings: 8 (local floor).
Remote outer load summary: threshold15, waited0, timeout0, start65.54, max115.63, mean58.71, readings67; the remote class does not wait for host load. Remote admission was released before the local floor.

Compact execution record (large arrays retained at the full path):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-4346wety.c3/evidence/remote","gate_base":"aa76ef5838d3edbe77dbfd2bc88f378b56f119e4","gate_head":"5d866b0a30c58c42b4672504e2d390e675784a0f","admission":{"class":"remote","floor_gib":25.0,"free_gib":53.3661003112793,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"aa76ef5838d3edbe77dbfd2bc88f378b56f119e4","head":"5d866b0a30c58c42b4672504e2d390e675784a0f","merge":"e65385cb9caaa789d197a7dafc754b579d72dbd7","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"36987918b3a43c11346c710b13921eb033ca848a692c1423175d84319559238c"},"test_exec_bep":{"unit":{"results":427,"remote_executed":427,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":15,"remote_executed":15,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":14037.316,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":{"elided_array":{"items":1,"bytes":983}},"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-4346wety.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":240,"wait_timed_out":0,"run_start_load":14.49,"run_max_load":15.45,"run_mean_load":14.89,"run_readings":8,"wait_first_load":21.66,"wait_max_load":21.66,"wait_mean_load":17.48,"wait_readings":9,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216208}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":159863,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestPodClaudeTrustBeforeLaunch PASS (unit-2251cceadd8aa1870022.log)\n  TestPodTrustProbe PASS (unit-2251cceadd8aa1870022.log)\nGATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name\n"}
```

Full execution.json retained: `/var/tmp/gc-heavy-gate/runs/ga-4346wety.c3/evidence/execution.json`; SHA256 `c27401741adfcb62bc7ea3c825ec13dd79e92ce14bfe1d3a3f6f924183872d99`.
AC4 artifact inventory retained: `/var/tmp/gc-gate-ga-4346wety-g0mw3s41/ac4-artifact-manifest.json`; SHA256 `97c2eb9488d9d452a331d02d34fc07931b32b0fac5cb46652ac41ccd873a5188`.

## Required CI job accounting

ci_required_closure: `python3 ci_required_triggers.py /var/tmp/gc-merge-validate.ga-4346wety.uhd_u9yi aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 5d866b0a30c58c42b4672504e2d390e675784a0f fork`; workflow blob `fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612`; 6 LEAF jobs.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Actual PR author quad341; EVENT_NAME=pull_request, FORCE_BLACKSMITH empty; script exit0. `/var/tmp/gc-heavy-gate/runs/ga-4346wety.ci-required/runner-policy.log` and runner-policy.out. |
| changes | LOCAL-PASS | Closure tool exit0; `/var/tmp/gc-heavy-gate/runs/ga-4346wety.ci-required/closure.txt`. |
| credential-provider-windows | NOT-TRIGGERED | Tool: `needs.changes.outputs.credential_provider == 'true'`; filter no match. |
| pack-gate | NOT-TRIGGERED | Tool: `needs.changes.outputs.packs == 'true'`; filter no match. |
| windows-lane | LOCAL-PASS | Exact workflow run commands, including tools/nogo working directory and whole-module Darwin builds/test compilation, exit0. Fresh view of the pinned merge; `/var/tmp/gc-heavy-gate/runs/ga-4346wety.ci-required/windows-lane-result.txt`; script windows-lane.sh. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Resolves to blacksmith-4vcpu-windows-2025. Its own Windows test allowlist/import closure computed successfully: 10 module packages, no changed non-test input reached. `/var/tmp/gc-gate-ga-4346wety-g0mw3s41/windows-native-reach.json`. |

windows_reach: none (windows-lane-test's own allowlist, not credential-provider-windows's helper).
windows-lane load: threshold15 waited90 timeout0 start14.25 max14.41 mean14.03 readings3.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

This PASS authorizes PR opening. Merge requires CI / required and the deferred Windows job to succeed on the PR head (or a job skipped by its own false path filter).

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-4346wety.c3/evidence
