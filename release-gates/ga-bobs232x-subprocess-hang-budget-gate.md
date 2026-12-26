# Subprocess hang-budget release gate

**Verdict:** **PASS**

Evaluated 2026-12-12T01:14:23.442262+00:00; bead ga-bobs232x; build ga-42mt5x.8; review ga-dom1u7ht.
Reviewed source: `0836b07c79a3c00bd0f80385ab998498785932c7`. Tested merge: `117b61dac55a6cb51c5f01898d7c49001310094a`.
gate_base: 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562; gate_base_kind: current-tip; DEPLOY_MODE: remote.
merge_state: clean (origin/main@77bf378d155a); merge_validation: merge result built and vetted here.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer PASS carried over after author-only correction; independently recomputed exact patch-id 47d271e0f8ffb981549accfc73f81b3e2379c184. |
| 2 | PASS | One documented 6×ExecRaceTimeout hang budget; three pure hang-detector waits converted. Production timeout input in requirePrivateFallbackRejected retained. All three changed tests pass. |
| 3 | PASS | Five complete fresh remote phases plus 14 native floor steps, all exit 0; required-CI accounting below. No waiver. |
| 4 | PASS | No unresolved HIGH findings. Author correction verified; stale filename clause in hangbudget_test.go remains a reviewed minor, next-touch issue. |
| 5 | PASS | Tested scratch has clean tracked/untracked status; publication adds only this gate record and is checked clean before push. |
| 6 | PASS | bazel build --config=remote-exec --noremote_local_fallback //... at the tested merge, exit 0; nogo includes lint and vet. |
| 7 | PASS | Exactly five source files, all subprocess test/BUILD support; one hang-budget theme. Sole source commit cites verified parent ga-42mt5x; no stack/cascade. |

review_carryover_verified: 2325b15571225a7e0e08835aecf233ac93417b5c -> 0836b07c79a3c00bd0f80385ab998498785932c7; exact patch-id as criterion 1.
fast_lane: PASS before suite launch; format, policy/nogo, four shell guards, complexity-diff, hook check, and generated BUILD drift each passed in fresh-tree views.
policy_lane: bazel build --config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix //...; PASS. GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}.
drift_lane: BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback" make bazel-sync; git diff --exit-code; PASS.
known_red_precheck: proceed nothing-known-red; check-routed-test-rows green; tracker ga-1ptv4jey stale.
complexity: diff against 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562; no threshold changes. core.hooksPath=.githooks verified.
heavy_mode: none; ci_lane_run: n/a (no CI configuration change); platform_lane_log: n/a (no Windows-tagged owned test).

test_cmd: gate-criterion3.sh --repo /var/tmp/ga-bobs232x-gate.zwUVlELW/merge --base 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 --bead-json /var/tmp/ga-bobs232x-gate.zwUVlELW/bead-c3.json --owned /var/tmp/gc-heavy-gate/runs/ga-bobs232x.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-bobs232x.c3/evidence (detached).
test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: none
waiver_ref: none
test_counts: PASS=166661 FAIL=0 SKIP=627
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-bobs232x.c3/evidence/remote/logs (605 retained logs, including native floor).
diff_tests_executed:
- TestInterruptPreservesBestEffortForNormalSocketProtocolError PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
- TestLegacySocketRemainsVisibleWhenPrivateFallbackIsMissing PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
- TestSeamsInterrupt PASS (integration-packages-74db6ddfc6b7303645d2.log, unit-101fea1c9a18bf0def46.log)
test_exec_bep: /var/tmp/gc-heavy-gate/runs/ga-bobs232x.c3/evidence/remote/{phase}.bep.json; phase result counts unit=451, acceptance=25, integration-packages=97, integration-full=17, integration-latency=1; all remote, cache=0, retry=0, other_strategy=0, window_ok=true.
farm_test_seconds: 13476.194; admission: remote, floor25GiB, cap2, free55.21GiB; wait0.001s.
rbe_state: certificate valid through 2027-01-09; kill switch absent; worker pin matches base (full state in execution.json).
delta_gate: shadow; decision full; reason not-gate-pr; no narrowing.
latency_leg: measured on attempt 1 under clear probe; both listed budget tests PASS; split_strict: not-required (no storage path glob touched).
floor_topup: 14/14 steps exit0; {"read_errors": 0, "run_max_load": 10.14, "run_mean_load": 8.95, "run_readings": 7, "run_start_load": 6.86, "threshold": 15, "wait_first_load": 6.86, "wait_max_load": 6.86, "wait_mean_load": 6.86, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}; remote_slot released before floor.
owned_topup: none; skip_inventory: remote511 other +101 environment-absence; full remote+floor audit685 skip events at318 UNCHANGED sites, no unresolved/changed site.
skip_justification: configuration, platform and tracked fixture skips outside this private test-only change; environment-absence cases ran through native floor. Six applicable tag sets resolve imported helper sites. Both subprocess fixture skips independently SKIP with identical reasons at frozen base (skip-compare.txt); shared hunks cannot import into other packages.
failure_attribution: none; no failed test or policy check.
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.23 run_max_load=11.74 run_mean_load=8.95 run_readings=38 wait_first_load=11.23 wait_max_load=11.23 wait_mean_load=11.23 wait_readings=1 read_errors=0

ci_required_closure: ci_required_triggers.py /var/tmp/ga-bobs232x-gate.zwUVlELW/merge 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 0836b07c79a3c00bd0f80385ab998498785932c7 fork; ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.
ci_required_accounting:
- changes | LOCAL-PASS | /var/tmp/ga-bobs232x-gate.zwUVlELW/ci-closure.txt
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=runner-policy.out python3 .github/workflows/scripts/runner_policy.py exit0 log=/var/tmp/gc-heavy-gate/runs/ga-bobs232x.ci-required/runner-policy.log
- credential-provider-windows | NOT-TRIGGERED | credential_provider filter no match
- pack-gate | NOT-TRIGGERED | packs filter no match
- windows-lane | LOCAL-PASS | 4 exact run steps from frozen ci.yml,ci-windows-commands.json exit0 log=/var/tmp/ga-bobs232x-gate.zwUVlELW/ci-windows-result.log
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | /var/tmp/ga-bobs232x-gate.zwUVlELW/windows-native-reach.json
windows_reach: none (native job own97-package Windows test import closure; windows-native-reach.json).
deferred_to_pr_ci: windows-lane-test (non-linux-runner); not_covered: none; host_gaps: none.
This PASS authorizes PR opening. Merge requires CI / required and the native Windows job green on the exact PR head.

Evidence root: /var/tmp/ga-bobs232x-gate.zwUVlELW. execution.json SHA256 0b3dfb653dafa8219eccaa1ccfdaa752784c600c4808c392591d5056d69193ee. Per-lane FRESH_TREE_RECORD and pinned-base lines are retained in fast-*.log; by-name-verified.txt, skip-sites.txt, skip-audit.json, skip-closures.json and skip-compare.txt retain the source proofs.

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 11.23
run_max_load: 11.74
run_mean_load: 8.95
run_readings: 38

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-bobs232x.c3/evidence
