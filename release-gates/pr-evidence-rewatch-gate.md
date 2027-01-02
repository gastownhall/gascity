# Release gate: PR evidence rewatch

**Verdict:** **PASS**

Bead: ga-7vzqz9b2; review ga-30u03zpc; build ga-j1jd7k.
Reviewed source: `1b76a60490e677f3eab7856ce1725dddc64290c6`; canonical validation commit: `fc34066ffd9ffad63d996adebaf5f24f4e831674`.
Pinned gate base: `a0bed95d03da007d331f3f7922113817cd5c200b`; source merge base: `fddac02db445954ba307b13e1ed1b73ff58a2f07`.
deploy_mode: remote; gate_base_kind: current-tip.
merge_state: clean (origin/main@a0bed95d03da007d331f3f7922113817cd5c200b; files: none).
merge_validation: canonical clean merge was built and tested. Merge authority must validate any later main integration; no deployer rebase or merge.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Final reviewer verdict binds the exact reviewed source; reviewer-added tests: none. `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/review-live.json` (sha256 20e9b5e0c0725bae8328cafa7b4a504e8db9d636789cca2cf628a70a37923003) |
| 2 | PASS | C1–C12 and N1–N3 inspected against code and named tests; historical DRY_RUN evidence resolved and copied accurately. D1 concrete PR body checked; exact published body/head readback is required before clearance. `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/acceptance-inspection.json` (sha256 61d3999ae5d74a2e0c3434bbc25554c5fae2ffe25786737806197e80570ea6ac); `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/d1-body-proof.json` (sha256 37e3b3d14260d5602ab9c19f4a2aa98ff578602a6157e3149b88b0cb9d4fa4ba) |
| 3 | PASS | Full fresh canonical gate: 595 ordinary remote test reports, no cache credit/retry, 167652 PASS / 0 FAIL / 630 SKIP (top-level per job). All61 owned tests PASS by name in their own package logs. Detailed lanes, skip attribution and CI closure below. |
| 4 | PASS | No unresolved HIGH findings. Review carries nonblocking lows only. `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/review-live.json` (sha256 20e9b5e0c0725bae8328cafa7b4a504e8db9d636789cca2cf628a70a37923003) |
| 5 | PASS | Canonical tracked tree clean after checks; publication must contain exactly the reviewed source plus this gate record, with active pre-commit hook and clean status verified before push. |
| 6 | PASS | Detached Bazel build/nogo on canonical clean merge completed0. `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/c6-output.txt` (sha256 94219df3055b1b062259ca6ca12034d5144723678eebe84de38b23461ef56da2) |
| 7 | PASS | One feature: heal stale PR evidence watchdog results after tracked CI completes. Source ancestry citations scoped to the build and its reviewed refresh; no unrelated theme or internal-doc contamination. `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ancestry-scope-receipt.json` (sha256 9d158a8bcf7318f01b65913b21a7b1443a557acc291b9c43e06cde9bf87ec480) |

## First real workflow run and post-merge evidence

**DEFERRED TO POST-MERGE OBSERVATION. Not waived and not met.** The new default-branch-only workflow cannot execute before landing. Mayor ruling gcg-35025921 / decision ga-9948umsd settles criterion3c acquisition only, not security policy. `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/mayor-ci3c-ruling.txt` (sha256 c2aeb1801e8811de6bcf242aeeaa34632932d8a01b4b6e865c18fa3cc2324a0a).
Pre-PASS substitution required by that ruling is the rewatch command and imported code’s own named PASS in this exact canonical suite plus lint/AST. These are present; they do not assert platform trigger/token/attempt behavior.
Before closing or routing the merge request, mint both observations against the actual PR: (1)24h first qualifying rewatch job execution concludes success; no-op0 counts, event-guard skips do not; proven replacement of a pending run by its own concurrency group is neither pass nor fail; other cancellations or no qualifying run are inconclusive and escalate; failure is main-red P1. No synthetic dispatch/rerun/PR. (2)168h fork-PR bot watchdog rerun canary from the formal reviewed criterion. Both remain unmeasured. The24h observation also owns notifying mayor, after proving actual landing, that ga-53xcshp can start. The wider rerun-path program is separate and not a merge blocker.
Security-policy holds raised by MPR on the workflow_run trust boundary belong to the operator; this gate and the mayor ruling do not resolve them. MPR must use the public PR title/body for a squash message and omit private ledger trailers from commit subjects. No squash was performed or certified here.

### Known limitation: a re-run keeps the original label snapshot

Re-running the watchdog replays its original `pull_request_target` event, so `NEEDS_MAC_LABEL` and `NEEDS_REVIEW_FORMULAS_LABEL` in `.github/workflows/pr-evidence-watchdog.yml` keep the values from when that event fired. The rewatch helper instead evaluates the PR's current labels (`scripts/prwatchdog/rewatch.go`). Removing `needs-mac` or `needs-review-formulas` after the event can therefore make the helper's evaluation pass and trigger a re-run that still requires the removed label's evidence and fails again. A "re-run" decision does not guarantee recovery in that case. A new watchdog event on the PR (a push, or closing and reopening it) takes a fresh label snapshot. This follows from the two label sources; it has not been observed on a real re-run.

## Fast lanes and runtime preparation

- format: PASS. `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/fast-format.log` (sha256 96320793f5eea99085a78362b6501498e6ddecb3d3accb2a540eb50bdea5028a)
- policy: PASS. `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/fast-policy.log` (sha256 3b7a794ef44b70f30799ec42c86a2dfb21fef85e2594bd06cfa3eaa3db4d1245)
- drift: PASS. `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/fast-drift.log` (sha256 fd60a297005e69a284ae1fb74f3db5e8d6f02b48ff4f4a269ad49e4c5e251c2c)
- complexity: PASS. `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/fast-complexity.log` (sha256 c81f5bf2f8402a803bcd6468dafc5cf28a3c5e8d2aed2f96ba8df58870fc757f)
- runtime: PASS. `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/fast-runtime.log` (sha256 ca8a6dfdff9866768e091570a5c771c294e2c83825b4ff851055ec131bd2fe15)

complexity_zero_growth: `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/complexity-results.json` (sha256 e4f89fa68eb5473e0e0f122e2a95fca7e05eb909ffc00f0669f25b96e4df5c25). Pinned base and merge compared; complexity-diff judged by printed rows, not exit alone.
known_red_precheck: `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/known-red-precheck.json` (sha256 bd80582f4ab329d33600a6e0bb8156da0ef7f1fdf196f828eddbf0a633d764f3).
heavy_mode: none; `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/heavy-classify.txt` (sha256 63e4b5b931f4148fd9fae82ac652db05ecaf72baeb0b019a88deabed6225ef75).
Container runtime was configured before suite launch; ICU74 check OK; test runtime and pinned bd are recorded in the lane logs. Fresh-tree views and pinned gate-base wrapper protect canonical inputs.

## Criterion3 full-suite evidence

test_cmd: env DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-7vzqz9b2 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.al26sqsg --base a0bed95d03da007d331f3f7922113817cd5c200b --bead-json /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/bead-c3.json --owned /var/tmp/gc-heavy-gate/runs/ga-7vzqz9b2.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-7vzqz9b2.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 453, "results": 453, "retried": 0, "window_ok": true}}
rbe_state: {'rc_marker_present': True, 'kill_switch_absent': True, 'cert_notAfter': 'notAfter=Jan  9 20:13:22 2027 GMT', 'worker_env_tree': 'sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021', 'worker_env_origin_main': 'sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021'}
fallback_reason: None
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 48.44017791748047, "waited_seconds": 0.001}
farm_test_seconds: 13849.566
split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
latency_leg: `/var/tmp/gc-heavy-gate/runs/ga-7vzqz9b2.c3/evidence/execution.json` (sha256 88b88322ac8d46df615e772108467cbdac3a30c9314561404ff4137306261795); measured=True; verdict=measured
owned_topup: []
floor_topup: complete=True; steps=14; remote_slot={"outcome": "released", "released": true}
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-7vzqz9b2.c3/evidence/remote/logs (raw per-job logs retained; not deleted).
diff_tests_executed: all61 owned tests PASS; `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/test-evidence-canonical-receipt.json` (sha256 c7095b6efc33074cb87b7c11fc44bc5454b79280d9ce25cee4c485ac69fbd4e9); package binding `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/package-case-binding.json` (sha256 62f86f52141db43968dc256cdf265717f21fd617b918d38b0364ef5d29b7ec91).
test_counts: 167652 PASS / 0 FAIL / 630 SKIP; `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/lane-case-counts.json` (sha256 48c2aaa0ccf25a960a189728d79de4ee6c33b3afcb57a154b9869e3d4062b003).
skip_inventory and skip_justification: `/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/skip-audit-summary.json` (sha256 a9c8a2e6c4eb4b59a259063bd5634e7f6428bf7032cb084174589202a7d545f2). Every remaining non-owned skip has an unchanged printed site and package-import reach assessment; all owed same-command BASE comparisons match. No diff-owned SKIP or FAIL excused.
ci_lane_run: DEFERRED TO POST-MERGE OBSERVATION; not waived, not met; explicit mayor ruling above.
platform_lane_log: n/a (no Windows-tagged diff-owned test).
waiver_ref: none. failure_attribution: none.

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 10.23
run_max_load: 12.75
run_mean_load: 12.05
run_readings: 7

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.al26sqsg a0bed95d03da007d331f3f7922113817cd5c200b 1b76a60490e677f3eab7856ce1725dddc64290c6 fork; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.
`/var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-accounting-retained.json` (sha256 449b0c3f4d133155f9f4b914e5d82b7a1a1369826b8d9bb4085ff5b618c58b72)

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.al26sqsg a0bed95d03da007d331f3f7922113817cd5c200b 1b76a60490e677f3eab7856ce1725dddc64290c6 fork; exit0; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-closure-output.txt |
| runner-policy | LOCAL-PASS | python3 .github/workflows/scripts/runner_policy.py [cwd=.]; all exit0; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-runner-policy-result.json |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./... [cwd=.]; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/... [cwd=tools/nogo]; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; all exit0; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-windows-lane-result.json |
| pack-gate | LOCAL-PASS | for attempt in 1 2 3; do   if scripts/update-bundled-gastown-pack --check; then     exit 0   fi   if [ "$attempt" = "3" ]; then     exit 1   fi   sleep $((attempt * 10)) done [cwd=.]; for attempt in 1 2 3; do   if make test-pack-registry-live; then     exit 0   fi   if [ "$attempt" = "3" ]; then     exit 1   fi   sleep $((attempt * 10)) done [cwd=.]; all exit0; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-pack-gate-result.json |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'; resolved blacksmith-4vcpu-windows-2025; reach none; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-credential-windows-reach.json |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; reach none; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-windows-native-reach.json |

windows_reach: credential-provider-windows=none; windows-lane-test=none
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
This PASS authorizes PR-open only. Merge-ready requires CI / required green on the current PR head and each deferred job success or a legitimate false path filter. MPR watches CI; a new head requires fresh clearance.

Evidence pack commit: 02398fed29acf7be96c33a37a6f2bc75826d0b3d; pre-launch UTC 2026-12-17T12:06:48.516370+00:00.
Record generated: 2026-12-17T12:47:21.540558+00:00.

## Retained proof

Full acceptance-inspection.json retained: 33 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/acceptance-inspection.json; SHA256 61d3999ae5d74a2e0c3434bbc25554c5fae2ffe25786737806197e80570ea6ac.
Full all-retained-raw-log-manifest.json retained: 3047 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/all-retained-raw-log-manifest.json; SHA256 50b7ba1683a04a234934b55ed9522e69ecf7bdd25720070e204d2ae85e44388e.
Full ancestry-scope-receipt.json retained: 12 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ancestry-scope-receipt.json; SHA256 9d158a8bcf7318f01b65913b21a7b1443a557acc291b9c43e06cde9bf87ec480.
Full base-skip-plan-final.json retained: 1 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/base-skip-plan-final.json; SHA256 37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570.
Full base-skip-results.json retained: 1 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/base-skip-results.json; SHA256 37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570.
Full bead-after-claim.json retained: 69 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/bead-after-claim.json; SHA256 e8e63da60d284d9327c5c0565bb401afbdd5e3bcffa41bf214ecfd8c714a3eb5.
Full bound-guards-scripts-prwatchdog-receipt.json retained: 23 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/bound-guards-scripts-prwatchdog-receipt.json; SHA256 cbee78c65499c16fc007c54d0abcd8fa8ce2e842843ef740892e54143168bf7a.
Full bound-owned-scripts-prwatchdog-cmd-rewatch-receipt.json retained: 23 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/bound-owned-scripts-prwatchdog-cmd-rewatch-receipt.json; SHA256 b523702f3d29a7c5360733cfe44e2ed106bb770036469c39d484523039f16c25.
Full bound-owned-scripts-prwatchdog-cmd-watchdog-receipt.json retained: 23 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/bound-owned-scripts-prwatchdog-cmd-watchdog-receipt.json; SHA256 e05b6d48a1913ea071d58506bfce9f893f7546f8aa5db9842e1c0e59643673b0.
Full bound-owned-scripts-prwatchdog-receipt.json retained: 23 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/bound-owned-scripts-prwatchdog-receipt.json; SHA256 8997a25ba85c39982cf23ade8892bd3ffcffca4a7fcd5f10785db65d3fa2e4ae.
Full bound-owned-scripts-receipt.json retained: 68 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/bound-owned-scripts-receipt.json; SHA256 151ce567853ca1bc9d30615d7a3ac4e4a088849f5cf2b1393b993bdfab0bfec7.
Full c6-command.json retained: 28 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/c6-command.json; SHA256 6495ab97dc5db77ecdb64e1d8f9953926efb783dc752742c66772b114ae84ade.
Full c6-output.txt retained: 117 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/c6-output.txt; SHA256 94219df3055b1b062259ca6ca12034d5144723678eebe84de38b23461ef56da2.
Full c6-prelaunch-classification.json retained: 22 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/c6-prelaunch-classification.json; SHA256 4689425d9f4c064f700825ecffbb32638bc5f06fcde5d0dbf2573490a3168030.
Full canonical-command-ledger.json retained: 27 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/canonical-command-ledger.json; SHA256 71980c57f75342a0fba178255b0cb211a9290f6903f5133cb01879f838bdbd7a.
Full ci-required-accounting-retained.json retained: 161 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-accounting-retained.json; SHA256 449b0c3f4d133155f9f4b914e5d82b7a1a1369826b8d9bb4085ff5b618c58b72.
Full ci-required-accounting.json retained: 159 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-accounting.json; SHA256 2b17a8f7a5735675de788445beaf25ceba21ed91427f5c4f805b3003deab0f04.
Full ci-required-closure-output.txt retained: 17 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-closure-output.txt; SHA256 dbf8e8880079a9af8e85adb76b8ad49993ac44c33b2a310badab5d78d3379d07.
Full ci-required-closure.json retained: 14 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-closure.json; SHA256 160af83027c0468495384e9ab17cc363e4d6484e74295db4707f1637887d7acf.
Full ci-required-credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-credential-windows-reach.json; SHA256 b56d5e2fe1b30e81d3219195d053f8c1e81fa2a06a8c46a9afcdf96630827488.
Full ci-required-launch-pack-gate.json retained: 33 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-launch-pack-gate.json; SHA256 73ddbac822b9f87f26f1f8ede0759e340da785c3c1e7351ee68c4776ee650dfe.
Full ci-required-launch-runner-policy.json retained: 33 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-launch-runner-policy.json; SHA256 670ccb0c3d71363d917b6bb8587e2bdc19a198d088d001a92faf958d7a35a137.
Full ci-required-launch-windows-lane.json retained: 33 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-launch-windows-lane.json; SHA256 19f273234a95ed4891f1d1e0047c56e8d7f0221a95e6158aa901c2f688206c4f.
Full ci-required-pack-gate-precondition-probe.json retained: 11 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-pack-gate-precondition-probe.json; SHA256 698f6f8f43e4390f36e0bfd6b0ccdaab5554ca321ee807514d534147995ca82e.
Full ci-required-pack-gate-result.json retained: 38 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-pack-gate-result.json; SHA256 90424e5621aed93a2ade5ccc2aaa8ed896593c8fe670200eb0ca681c21d2605b.
Full ci-required-pack-gate-step-3.log retained: 1 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-pack-gate-step-3.log; SHA256 a066f2865eb332b13136bd19019c78d87f64175da6b683114c4e67686bd0fc50.
Full ci-required-pack-gate-step-3.sh retained: 12 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-pack-gate-step-3.sh; SHA256 e748eb3c71a45bb9f792f98c9735955448b38057273dd3f90fe338f7574afc41.
Full ci-required-pack-gate-step-4.log retained: 4 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-pack-gate-step-4.log; SHA256 598bafc57ebf77d6e6448c711d3a30788a1504d1b19efcb1025a2d0e3e198ccf.
Full ci-required-pack-gate-step-4.sh retained: 12 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-pack-gate-step-4.sh; SHA256 267a84df2db8494ab9464a8d002ce45afce27d0af160c92b3312099c31ee07fd.
Full ci-required-retained-manifest.json retained: 194 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-retained-manifest.json; SHA256 a8e70a73dc1c85a50aecc160953988764859b0183dcf3b59245dbd12aab0435c.
Full ci-required-runner-policy-github-output.txt retained: 8 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-runner-policy-github-output.txt; SHA256 60d73c852e5268195bfb4bf508a33a627d3b4bfd377863aa6c17826116efbbf9.
Full ci-required-runner-policy-github-summary.md retained: 6 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-runner-policy-github-summary.md; SHA256 07158dc0bb2410342ed81d8b6446d106410aaf09450c46013529b515d6b4ff89.
Full ci-required-runner-policy-result.json retained: 27 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-runner-policy-result.json; SHA256 3bcebddb7700dcb7b6f7aaa0115219a4812ee4395c31fd1378939d3747380234.
Full ci-required-runner-policy-step-1.sh retained: 4 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-runner-policy-step-1.sh; SHA256 22c8ba7e6dddca916e212e452d86218d9dfb1808115ac2c7dcd55b60370e794a.
Full ci-required-windows-lane-result.json retained: 62 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-windows-lane-result.json; SHA256 382f575a38d35b26d7cb8b3c10175e81aa717fd5bed4b04d9dbbcd7d1531244a.
Full ci-required-windows-lane-step-3.sh retained: 3 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-windows-lane-step-3.sh; SHA256 71d021fd234a539c94ebbb52d53781b63779c047dc50a9f6fb227013a710c588.
Full ci-required-windows-lane-step-4.log retained: 253 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-windows-lane-step-4.log; SHA256 9dd16d4532355fa02c384c101dc99183baff8e3ef088ee44523500cc918cd9c3.
Full ci-required-windows-lane-step-4.sh retained: 3 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-windows-lane-step-4.sh; SHA256 9f6a9fb3997bdf9d76ba7ef273dfbe82404151967ced420f28f14ece33079d6f.
Full ci-required-windows-lane-step-5.log retained: 16 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-windows-lane-step-5.log; SHA256 ba3a4d6cbac8ce097d0c4ff1f0c5008f66fb27f5c7c82290c25cc80f22950127.
Full ci-required-windows-lane-step-5.sh retained: 3 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-windows-lane-step-5.sh; SHA256 b277ce6ab9a1317c1a3e4f2a1ecd0c5d2b867a68237c41699f1aa84a37daabf4.
Full ci-required-windows-lane-step-6.log retained: 253 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-windows-lane-step-6.log; SHA256 2c4c2aa8aa75091eb82e0e134372c8e58680dccc5f7a4bf6da435e93f1a5dd49.
Full ci-required-windows-lane-step-6.sh retained: 3 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-windows-lane-step-6.sh; SHA256 e9ce57c7d50d7338b4990c67cf1cbe8f322e1c2efaff8dd3ba1478943aaf459e.
Full ci-required-windows-native-reach.json retained: 253 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/ci-required-windows-native-reach.json; SHA256 aaebfb4c7facf42c8e5e308a5c2fb740fd1fa655d75b39cf2515e13d5ce9a57d.
Full complexity-base.log retained: 296 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/complexity-base.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-diff.log retained: 2 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/complexity-diff.log; SHA256 dc6834eb93a63dc1c7e4c5f0aa72fd8984ab23b4400bb96d56a86598161c2afc.
Full complexity-merge.log retained: 296 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/complexity-merge.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-results.json retained: 19 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/complexity-results.json; SHA256 e4f89fa68eb5473e0e0f122e2a95fca7e05eb909ffc00f0669f25b96e4df5c25.
Full d1-body-proof.json retained: 22 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/d1-body-proof.json; SHA256 37e3b3d14260d5602ab9c19f4a2aa98ff578602a6157e3149b88b0cb9d4fa4ba.
Full deploy-test-mode.txt retained: 1 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/deploy-test-mode.txt; SHA256 d390373c289bd56b396da563cbd849c64e8551b0c31d9d7740eec5ff403f4464.
Full fast-complexity.log retained: 15 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/fast-complexity.log; SHA256 c81f5bf2f8402a803bcd6468dafc5cf28a3c5e8d2aed2f96ba8df58870fc757f.
Full fast-drift.log retained: 58 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/fast-drift.log; SHA256 fd60a297005e69a284ae1fb74f3db5e8d6f02b48ff4f4a269ad49e4c5e251c2c.
Full fast-format.log retained: 13 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/fast-format.log; SHA256 96320793f5eea99085a78362b6501498e6ddecb3d3accb2a540eb50bdea5028a.
Full fast-policy.log retained: 114 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/fast-policy.log; SHA256 3b7a794ef44b70f30799ec42c86a2dfb21fef85e2594bd06cfa3eaa3db4d1245.
Full fast-results.tsv retained: 5 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/fast-results.tsv; SHA256 a0ecd4c2d869e7fd86f9a4e8d555bb3a71ef13685d6485ddd31e12c3e4d7a641.
Full fast-runtime.log retained: 21 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/fast-runtime.log; SHA256 ca8a6dfdff9866768e091570a5c771c294e2c83825b4ff851055ec131bd2fe15.
Full floor-retained-raw-log-manifest.json retained: 86 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/floor-retained-raw-log-manifest.json; SHA256 4b40d80d701f84048d7fd69da86f267ab426fcc249b18b3e7146cacf89c8d39e.
Full floor-skip-sites-merged.txt retained: 47 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full gate-context-snapshot.json retained: 69 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gate-context-snapshot.json; SHA256 7fdbbb9005c78efe3a54f9af2ed9f65adad68bec4a4dca6985064644932ab8d2.
Full gc-build-reaper-precondition-before-ci-pack-gate.json retained: 17 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gc-build-reaper-precondition-before-ci-pack-gate.json; SHA256 3ed1a1501a42f789e109cbf4ed3328ee3b24cac10a4502f1048a2f25b11358a6.
Full gc-build-reaper-precondition-before-ci-runner-policy.json retained: 17 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gc-build-reaper-precondition-before-ci-runner-policy.json; SHA256 398240bf875b6638bd01ce0c8cc7a5fcfb17531eec2d98c5ae133e2798ff9767.
Full gc-build-reaper-precondition-before-ci-windows-lane.json retained: 17 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gc-build-reaper-precondition-before-ci-windows-lane.json; SHA256 481945cb271e19e8ceee1402c80b1a092dfca525f3ca9a7a6bc302ce251b1951.
Full gc-build-reaper-precondition-before-complexity-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gc-build-reaper-precondition-before-complexity-lane.json; SHA256 baa04ce5d7341a4530c4db8a6cd8ec882f1a15c59a15e1228d0f1bb87361c6e0.
Full gc-build-reaper-precondition-before-criterion-six.json retained: 18 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gc-build-reaper-precondition-before-criterion-six.json; SHA256 ccc28d289f7c3b101a8ca7a0a5bfdf3c76fcf749401b8b7deaabe9eeadc13a74.
Full gc-build-reaper-precondition-before-criterion-three.json retained: 18 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gc-build-reaper-precondition-before-criterion-three.json; SHA256 2a973e0f78868a2f7d627a0e7eb66a83d69d25e3546fb3b21198ed5ec7a09220.
Full gc-build-reaper-precondition-before-drift-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gc-build-reaper-precondition-before-drift-lane.json; SHA256 c86ffa117745738c22da678975c00900bce8187f64de25c73f235f9c74dc8bb6.
Full gc-build-reaper-precondition-before-format-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gc-build-reaper-precondition-before-format-lane.json; SHA256 bdaf52fe2d47fac1a6171721d598e66186488d1706f7b7652656ebca09cec168.
Full gc-build-reaper-precondition-before-policy-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gc-build-reaper-precondition-before-policy-lane.json; SHA256 d1dffb442f63a731d295b401adc45805b26fc90e73a299f4ec2b1aa0e3ec6201.
Full gc-build-reaper-precondition-before-publish.json retained: 18 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gc-build-reaper-precondition-before-publish.json; SHA256 c3d37b1d68d21969aa2fe0bb8eeea55d6c81ab960ab9c308d0efbd77bb75d3f8.
Full gc-build-reaper-precondition-before-runtime-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/gc-build-reaper-precondition-before-runtime-lane.json; SHA256 f919ade1fc55919288094548b2e2d290e19aff316f3c139d4e7222f5196b6464.
Full guard-tests.txt retained: 8 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/guard-tests.txt; SHA256 693cb825f93aafbc26a161108caf55ea9bfd1a73e4f9df676495eca06ebc50c6.
Full heavy-classify.txt retained: 2 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/heavy-classify.txt; SHA256 63e4b5b931f4148fd9fae82ac652db05ecaf72baeb0b019a88deabed6225ef75.
Full known-red-precheck.json retained: 21 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/known-red-precheck.json; SHA256 bd80582f4ab329d33600a6e0bb8156da0ef7f1fdf196f828eddbf0a633d764f3.
Full lane-case-counts.json retained: 20 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/lane-case-counts.json; SHA256 48c2aaa0ccf25a960a189728d79de4ee6c33b3afcb57a154b9869e3d4062b003.
Full manifest-resolution.json retained: 36 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/manifest-resolution.json; SHA256 fce08bae561dff26ce18982c5f1631a800b60d68bbf1cea3efe4d90185f6261c.
Full mayor-ci3c-ruling.txt retained: 24 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/mayor-ci3c-ruling.txt; SHA256 c2aeb1801e8811de6bcf242aeeaa34632932d8a01b4b6e865c18fa3cc2324a0a.
Full observation24-check.txt retained: 21 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/observation24-check.txt; SHA256 af135d46d07efa132ea40a277edd62e9f4fb39deb7e6be984ff3485f2e336b53.
Full owned-explain.txt retained: 186 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/owned-explain.txt; SHA256 57f5e1d7c74cb18bcb22aa8426390e39ec3a379a4d99205fd1c645009f24b912.
Full owned-platforms.txt retained: 61 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/owned-platforms.txt; SHA256 d7aea18a80705ef6633739a81af99071605ebe3ec1bcce9faf513e169ad1767e.
Full owned.txt retained: 61 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/owned.txt; SHA256 d7aea18a80705ef6633739a81af99071605ebe3ec1bcce9faf513e169ad1767e.
Full package-case-binding.json retained: 112 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/package-case-binding.json; SHA256 62f86f52141db43968dc256cdf265717f21fd617b918d38b0364ef5d29b7ec91.
Full pr-body.md retained: 140 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/pr-body.md; SHA256 9e156fa731c224e7ba5d2bfc547ce064887c9e9206c06d269f41916464e693a6.
Full public-refusal-sources.json retained: 51 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/public-refusal-sources.json; SHA256 48d0a83cf7e980c85fe493e24729a881b0ff668a5a70acf452a44b9b1edc964a.
Full recorded-dry-run-decision-delta.patch retained: 19 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/recorded-dry-run-decision-delta.patch; SHA256 6e270d00aec232825a25b449bc81df7acf7c8606bf09c7f03e355f0ea10753b4.
Full recorded-dry-run.txt retained: 105 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/recorded-dry-run.txt; SHA256 ada186fe131d7f38f735193d864d1827900c5ad7db48fe87600aa114060e8ef2.
Full review-live.json retained: 94 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/review-live.json; SHA256 20e9b5e0c0725bae8328cafa7b4a504e8db9d636789cca2cf628a70a37923003.
Full skip-audit-summary.json retained: 104 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/skip-audit-summary.json; SHA256 a9c8a2e6c4eb4b59a259063bd5634e7f6428bf7032cb084174589202a7d545f2.
Full skip-reach.json retained: 91 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/skip-reach.json; SHA256 3328e1111c0632bde31f280eaa75a381f19877618eddbb1cbe1dca3938f3ae62.
Full skip-sites-merged.txt retained: 319 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/skip-sites-merged.txt; SHA256 09dacd3e5af35e089a55deb3fee47d4afa60db21104411b3696d29688e866e85.
Full test-evidence-canonical-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/test-evidence-canonical-receipt.json; SHA256 c7095b6efc33074cb87b7c11fc44bc5454b79280d9ce25cee4c485ac69fbd4e9.
Full test-evidence-canonical.txt retained: 67 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/test-evidence-canonical.txt; SHA256 28e311187778469ac08bc108f02412835076fbbdc94d1fa9993f370579b0e211.
Full test-evidence-guards-receipt.json retained: 15 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/test-evidence-guards-receipt.json; SHA256 a3850a1679fcf8a0ef10cc5edd903d395aa5eb85db8235dfc527ac1120cdc147.
Full test-evidence-guards.txt retained: 14 lines; /var/tmp/gc-gate-ga-7vzqz9b2-rerule-avsn5kv5/test-evidence-guards.txt; SHA256 3f7023282ebb50f5c711c09dd4832a702cea67ac60bc4af766631f7c43aec405.
Full execution.json retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-7vzqz9b2.c3/evidence/execution.json; SHA256 88b88322ac8d46df615e772108467cbdac3a30c9314561404ff4137306261795.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-7vzqz9b2.c3/evidence
