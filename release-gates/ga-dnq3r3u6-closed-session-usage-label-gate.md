# Closed-session usage without the session label

**Verdict:** **PASS**

Evaluated 2026-12-13T07:56:41.737174+00:00; bead ga-dnq3r3u6; build ga-0h76wuk1; review ga-3z6pde50.
Reviewed source: `54c96042a6b579b608c21404b6c48a5b638371b4`. Base: `796fdf1c36c0a84f299ef50b06d942b5e7997902`.
Canonical merge: `72a81c4266cb6b433150d9e44f061c6655015998`; tree: `f6c4306f18a0ac511a7bb7e1b7a48f51a92936cd`.
`artifact_root: /home/jaword/projects/gc-management/.gc/artifacts/ga-dnq3r3u6-gate.fx3jrf9c`; `evidence_root: /var/tmp/gc-heavy-gate/runs/ga-dnq3r3u6.c3/evidence`. Paths below are relative to these roots where stated.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — the reviewer PASS names the exact resolved source above; the independently opened build work record matches it. No carryover or reviewer-added-test substitution. |
| 2 | Acceptance | PASS — a closed type=session row without the label settles exactly once; both close markers clear; another pass adds no compute fact. The unchanged 64-row bound and backing-limit tests PASS in both ordinary tag sets. See acceptance evidence. |
| 3 | Tests and required CI accounting | PASS — complete five-phase fresh suite, all three owned tests verified by name, strict ratchet PASS, fourteen native-floor commands exit 0, clear-probe latency PASS, and all six CI leaves accounted below. |
| 4 | No open HIGH findings | PASS — none in the reviewed verdict. The defensive non-session-guard coverage follow-up ga-6lz1hqg6 is explicitly nonblocking; review's +1 gocyclo finding is advisory, with no complexity-check acceptance clause. |
| 5 | Clean branch | PASS — source and canonical merge are clean; publication enforces one committed gate-only receipt atop the reviewed source and empty final git status before pushing. Active .githooks are verified and the normal pre-commit runs on the receipt. |
| 6 | Merge state and build | PASS — clean merge on the pinned base; full Bazel remote build/nogo, 1,531 targets / 29,029 actions, exit 0 in 259.487 s. `c6-output.txt`. |
| 7 | One theme | PASS — one reviewed commit, three cmd/gc files, one bounded closed-session usage fix. Ancestry and cascade scope guards pass for the deploy/build IDs; no stack. |

merge_state: clean (origin/main@796fdf1c36c0a84f299ef50b06d942b5e7997902)
gate_base_kind: current-tip
merge_validation: the clean canonical merge was built and tested; MPR must gate the actual merge against any later base and pin the PR head.
preflight: source not already landed; no PR associated with the reviewed commit at intake.

The query retains IncludeClosed, both tiers, created-ascending order and Limit64, while dropping label/type predicates so limit pushdown survives. The caller checks session identity before the existing settlement path. This adds no second billing lane. The prepared PR body credits haddad-daniel for the analysis in #5025 without an at-mention.

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.zO3B8t --base 796fdf1c36c0a84f299ef50b06d942b5e7997902 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/ga-dnq3r3u6-gate.fx3jrf9c/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-dnq3r3u6.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-dnq3r3u6.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=166734 FAIL=0 SKIP=627 (top-level lines summed across 605 kept ordinary/floor logs; repeated jobs count separately)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-dnq3r3u6.c3/evidence/remote/logs
diff_tests_executed:
```
TestCityRuntimeTickPhasesMatchLegacyTickRecordsAndStoreOps PASS (integration-packages-830685c60d0c2dd88567.log, unit-2ef13e1b6898c5544764.log)
  TestCityRuntimeTickV2RunsMaintenancePhasesOnly PASS (integration-packages-9326181a736eb30b71ca.log, unit-637c74c578a2b17fc654.log)
  TestEmitDueComputeFactsSettlesClosedIntervalOfLabelessSession PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-27b23e708b477fce4dad.log)
```

All five full phases force --nocache_test_results and --noremote_local_fallback. No test-result cache credit, strategy substitution, retries or phase-window violations occurred. Actual commands, targets, timestamps, BEPs, XML and original per-job logs are retained under evidence_root.

| Phase | Results | Fresh remote | Cache remote / local / other / retries | Window |
|---|---:|---:|---|---|
| unit | 451 | 451 | 0 / 0 / 0 / 0 | PASS |
| acceptance | 25 | 25 | 0 / 0 / 0 / 0 | PASS |
| integration-packages | 97 | 97 | 0 / 0 / 0 / 0 | PASS |
| integration-full | 17 | 17 | 0 / 0 / 0 / 0 | PASS |
| integration-latency | 1 | 1 | 0 / 0 / 0 / 0 | PASS |

farm_test_seconds: 14277.913
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"class":"remote","floor_gib":25.0,"free_gib":47.575138092041016,"waited_seconds":0.001,"cap":2}; slot released before native floor.
fallback_reason: none
heavy_mode: none
delta_gate: shadow, full, reason=not-gate-pr; no narrowing applied.
owned_topup: [] (all three owned tests already PASS by name in unit and integration-packages).
floor_topup: complete, 14/14 commands exit 0; commands, remaining non-owned SKIPs and load recorded in execution.json and remote/floor-topup.json.
latency_leg: measured, clear probe, complete, exit 0; both named budgets PASS, one attempt.
split_strict: required, PASS; 30 fresh remote shards, workflow ratchet and tests verdicts PASS, zero new failing tests or line-cap failures. This lane is judged by the workflow's own verdict step per mol-deployer-gate § SPLIT-STRICT LANE (gm-8cyef6), not by raw result counts. Raw retained top-level counts are {"PASS":21054,"FAIL":385,"SKIP":155}; the edited TestCityRuntimeTickPhasesMatchLegacyTickRecordsAndStoreOps retains its existing strict-baseline failure (ordinary unit and integration both PASS). The known-failure lists are unchanged. This is no 3a attribution or waiver.

load_threshold: 15
load_waited_seconds: 210
load_wait_timed_out: 0
run_start_load: 14.66
run_max_load: 16.87
run_mean_load: 15.42
run_readings: 7
These are the native floor's load readings. The remote wrapper does not wait on host load; its separate summary is in c3-output.txt (start26.65/max47.68/mean28.65/51 readings).

policy_lane: PASS — four make-check shell guards plus make lint (nogo over the full tree); format checks PASS. Each fast lane used its own fresh view and gate-base.sh pinned to the recorded base. `fast-output.txt`, format.sh, policy.sh.
drift_lane: PASS — make bazel-sync then git diff --exit-code, in a separate fresh view before runtime setup and the suite; drift.sh and fast-output.txt.
ci_lane_run: n/a — no CI configuration change.
skip_inventory: {"other":511,"environment-absence":101}; full per-test inventory retained in execution.json.
skip_justification: 627 ordinary top-level SKIPs; expanded audit includes 883 events across ordinary/floor/strict logs, 319 distinct source sites and 191 printed reasons. All sites are UNCHANGED, line_in_hunk=no and func_touched=no; no shared/helper test hunks exist in reach. Skips select platform/privilege, helper processes, tier/capability fixtures, opt-in manual/live fixtures or existing storage characterizations. Farm environment-absence cases receive the official native top-ups; remaining non-owned top-up skips are inventoried. The changed usage query does not change these predicates or fixtures; other packages cannot import cmd/gc. No changed test or skip site is excused. Full site/reason proof: skip-audit.json, skip-all-sites.txt, skip-verification.json. No pinned-base skip reproduction was required by the touched/helper-hunk rule.
failure_attribution: none for ordinary/floor runs; strict is judged by its documented workflow ratchet.
waiver_ref: none

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.zO3B8t 796fdf1c36c0a84f299ef50b06d942b5e7997902 54c96042a6b579b608c21404b6c48a5b638371b4 fork
ci_workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
ci_required_leaf_count: 6 LEAF jobs need a status; check and ci-required aggregate their needs.

| Job | Status | Evidence (artifact_root paths) |
|---|---|---|
| runner-policy | LOCAL-PASS | Literal runner_policy.py; EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH=; exit 0; ci-runner-output.txt |
| changes | LOCAL-PASS | ci_required_triggers.py from the canonical merge; exit 0; ci-required-closure.txt |
| windows-lane | LOCAL-PASS | All four literal Windows/nogo/macOS build and test-compilation steps; exit 0; ci-windows-cross.sh and ci-windows-output.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; native allowlist, Windows-only selector and herdr launch-shell test closure; changed cmd/gc inputs not reached; windows-native-reach.json and ci-native-vet-output.txt |
| pack-gate | NOT-TRIGGERED | Tool row: NOT-TRIGGERED if: needs.changes.outputs.packs == 'true' |
| credential-provider-windows | NOT-TRIGGERED | Tool row: NOT-TRIGGERED if: needs.changes.outputs.credential_provider == 'true' |

windows_reach: none for windows-lane-test's own complete native test-binary closure; windows-native-reach.json. The cmd/gc change is outside that closure. Credential-provider filter is false; its independent reach probe is empty/exit 0. Cross-compilation is compile evidence, not Windows runtime evidence.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
The gate authorizes PR-open. Merge still requires CI / required green on the exact current head and the deferred Windows native job successful.

Immutable full-evidence pointers (local artifacts remain available):
```
Full execution retained: 6212 lines; /var/tmp/gc-heavy-gate/runs/ga-dnq3r3u6.c3/evidence/execution.json; SHA256 db4a3fb10e3238f22f815336556aedc74011df766265f5338e2c2b37137cac09.
Full test-evidence retained: 9 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-dnq3r3u6-gate.fx3jrf9c/kept-test-evidence.txt; SHA256 f418d791a50fe0eb50020eaf235b580e2015001c1c47c2e165a3c8f1c9ac962e.
Full skip-audit retained: 8832 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-dnq3r3u6-gate.fx3jrf9c/skip-audit.json; SHA256 c72099b5e99dc428019a8dec7a92de84ff2c905d42763b9c3eecb9bd3d9e6238.
Full skip-sites retained: 319 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-dnq3r3u6-gate.fx3jrf9c/skip-all-sites.txt; SHA256 94849358434117e6cd1f19d5732ed0ecb8c00332ddfa9816535be554aebf8577.
Full acceptance retained: 52 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-dnq3r3u6-gate.fx3jrf9c/acceptance-evidence.json; SHA256 a78eb592446663d868ff9cc1f296f551ee9c4a4d949c24f4c866a2d08b83a05e.
Full CI-accounting retained: 32 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-dnq3r3u6-gate.fx3jrf9c/ci-accounting.json; SHA256 3786ec703c4e8b7d1163d23bc7093c545f3a197dada980b573f7aabae228ff19.
Full strict-results retained: 14 lines; /var/tmp/gc-heavy-gate/runs/ga-dnq3r3u6.c3/evidence/remote/split-strict/result.json; SHA256 9b62495bb6def88cc7dab516578fd5488d39701a083eb036a907b33bdf51e0a0.
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-dnq3r3u6.c3/evidence
