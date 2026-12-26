# Security dependency floors: PR #9911 refresh

**Verdict:** **PASS**

Deploy bead: ga-6nevvwte; build: ga-atzol8c8; review: ga-3vvbvpaw.
Reviewed source: `808477861c882f9017245979a9cce4d0b3d57296`.
Gate base: `1e4529e632880b070a7f188b98e37e6f753982a4`; canonical merge: `c7f5dba35aa357b3316401d7355485ffd2ca975a`; tree: `89499df47206d8358b02da6602538a2457ad351c`.
Evidence directory: `/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4`.
This record supersedes the earlier partial/held runs of this bead. No evidence from those runs is credited here.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-3vvbvpaw approves this exact source. No carryover or reviewer-added test substitution. |
| 2 | Acceptance criteria | PASS — web BUILD is byte-identical to the gate base; the floors test uses the public bazel_repo_srcs filegroup; main was merged normally; the generated dashboard rebuild is reproducible; all five floor cases pass; the generated-artifact proof remains valid; the pinned security scanner gate exits 0. Details below. |
| 3 | Tests and required CI accounting | PASS — canonical full-suite C3, required split-strict lane, local floor, Python by-name top-up and six CI leaf accounts below. Native Windows execution is deferred to PR CI. |
| 4 | Review findings | PASS — no unresolved HIGH finding in the review. Security scan reports no unaccepted HIGH/CRITICAL or reachable finding. |
| 5 | Clean branch | PASS — source and canonical scratch were clean; the publication adds only this gate record in one commit, with an empty status required before pushing. |
| 6 | Build and merge state | PASS — clean canonical merge; 1,532 build targets, 29,026 actions, 106.967 seconds; build/nogo cache allowed. |
| 7 | Single feature theme | PASS — dependency security floors across the affected lockfiles, their regression test and the reproducible dashboard bundle. Accepted same-feature ancestry IDs: ga-6nevvwte, ga-atzol8c8, ga-br5efeow, ga-arxleyvs, ga-2nfw6gz1. |

## Source, acceptance and publication contract

`static-acceptance-proof.json` records identical web BUILD blobs `02b3fb26788906460784d370e650918865a18d64`, the filegroup data label, absence of the former direct lockfile label, both source merge parents and absence of Go or CI-configuration changes.
`mpr-proof-void-result.txt`: mpr_generated_proof_void exits 1 (NOT void); the non-generated source diff is 63,387 bytes. No generated-artifact policy exception was added.
`fast-dashboard-output.txt`: make dashboard-check passes all ten Bazel targets; make dashboard-build-npm and git diff --exit-code show no generated drift. `dashboard-preview-proof.json`: local preview returns HTTP 200 for HTML, JS and CSS; the owned preview process was stopped.
`security-acceptance-output.txt`: CI-pinned osv-scanner v2.7.0 checksum verified; the exact security_scan_gate.py invocation exits 0. No new ignore or allowlist entry.
Mayor-only binding was read live: gc.publish_onto_pr=9911 and gc.publish_onto_bead=ga-br5efeow. The guarded publication fast-forwards `quad341/gascity:deploy/ga-br5efeow-gate` from `df436833cb6d90f3b9c571509346e898c9d11e3d`. No second PR. The source builder branch is provenance only.
The pushed head still needs `bazel / unit` green for the generated-artifact proof. The deployer verifies that result after publication, before the final handoff. The next scheduled main Security Scan is 2026-12-21 06:41Z.

merge_state: clean (origin/main@1e4529e632880b070a7f188b98e37e6f753982a4)
gate_base_kind: current-tip
merge_validation: canonical merge tested; mpr checks the final PR mergeability and CI at merge time
reviewed_source: 808477861c882f9017245979a9cce4d0b3d57296
gate_base: 1e4529e632880b070a7f188b98e37e6f753982a4
gate_head: 808477861c882f9017245979a9cce4d0b3d57296
canonical_merge: c7f5dba35aa357b3316401d7355485ffd2ca975a
heavy_mode: none
waiver_ref: none
failure_attribution: none (zero failures)
ci_lane_run: n/a (no CI-config changes)
platform_lane_log: n/a (no Windows-tagged diff-owned test)

## Independent test evidence

test_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/c3-launch --key 89499df47206d8358b02da6602538a2457ad351c -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-6nevvwte ISOLATED_TEST_MIN_FREE_GB=45 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.mfyizsjp --base 1e4529e632880b070a7f188b98e37e6f753982a4 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/c3-bead.json --owned /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-6nevvwte.c3/evidence-2
test_cmd_scope: full-suite
test_counts: {"FAIL": 0, "PASS": 166771, "SKIP": 627} (top-level Go result lines, including local floor; repeated across jobs, not distinct tests)
test_exec_mode: remote-exec
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 97, "results": 97, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: none
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 54.81233596801758, "waited_seconds": 0.001}
farm_test_seconds: 13737.291
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1448.367, "ok": true, "owed": true, "reason": "the change touches internal/api/dashboardspa/dist/assets/Activity-BoVMC6pS.js", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
delta_gate: {"applied": false, "base": "1e4529e632880b070a7f188b98e37e6f753982a4", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "808477861c882f9017245979a9cce4d0b3d57296", "merge": "c7f5dba35aa357b3316401d7355485ffd2ca975a", "mode": "shadow", "phases": {}, "plan_sha256": "213b93afb55730e7136c6032f84d8c8c3ac345f151380cddda6f522c736ce471", "prior": null, "reason": "not-gate-pr", "tests": {}}
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-6nevvwte.c3/evidence-2/remote/logs
skip_inventory: /var/tmp/gc-heavy-gate/runs/ga-6nevvwte.c3/evidence-2/remote/skip-inventory.json; reason classes {"environment-absence": 101, "other": 511}
skip_justification: the diff changes no Go source or Go tests. The retained inventory names every non-owned configuration, platform, helper, optional integration and environment-absence skip. Every environment-absence case was selected again by package in the completed local floor; no skipped case is one of the five owned Python tests. Skip counts are retained, including configuration skips that have PASS in another leg.
owned_topup: [] (Go ownership list empty)
python_owned_topup: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/python-c3-by-name-output.txt; post-suite Bazel invocation plus unittest names over the same runfiles; 5 PASS, 0 FAIL, 0 SKIP
floor_topup: complete=true; /var/tmp/gc-heavy-gate/runs/ga-6nevvwte.c3/evidence-2/remote/floor-topup.json
floor_topup.load: {"read_errors": 0, "run_max_load": 11.69, "run_mean_load": 11.35, "run_readings": 6, "run_start_load": 10.34, "threshold": 15, "wait_first_load": 10.34, "wait_max_load": 10.34, "wait_mean_load": 10.34, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
floor_topup.remote_slot: {"outcome": "released", "released": true}
latency_leg: {"complete": true, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "rc": 0, "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}

diff_tests_executed:
- LockfileSecurityFloorsTest.test_below_floor_flags_only_low_copies PASS
- LockfileSecurityFloorsTest.test_every_listed_lockfile_exists PASS
- LockfileSecurityFloorsTest.test_package_lock_floors PASS
- LockfileSecurityFloorsTest.test_pnpm_lock_floors PASS
- LockfileSecurityFloorsTest.test_version_key_orders_semver PASS

The canonical suite separately executed //tools/bazel/rules:lockfile_security_floors_test freshly. Its dots-only log necessitated the supplemental name account; the supplemental run does not replace or narrow the suite.

## Fast lanes and host load

- c6: PASS; `/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/c6-output.txt`
  - GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
- fast-format: PASS; `/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/fast-format-output.txt`
  - LOAD_GATE_SUMMARY threshold=15 waited_seconds=390 wait_timed_out=0 run_start_load=14.58 run_max_load=14.84 run_mean_load=13.95 run_readings=8 wait_first_load=21.31 wait_max_load=22.09 wait_mean_load=19.38 wait_readings=14 read_errors=0
- fast-policy: PASS; `/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/fast-policy-output.txt`
  - LOAD_GATE_SUMMARY threshold=15 waited_seconds=120 wait_timed_out=0 run_start_load=14.27 run_max_load=14.82 run_mean_load=14.38 run_readings=2 wait_first_load=15.04 wait_max_load=16.70 wait_mean_load=15.37 wait_readings=5 read_errors=0
- fast-drift: PASS; `/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/fast-drift-output.txt`
- fast-dashboard: PASS; `/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/fast-dashboard-output.txt`
  - LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.42 run_max_load=15.54 run_mean_load=15.33 run_readings=3 wait_first_load=13.42 wait_max_load=13.42 wait_mean_load=13.42 wait_readings=1 read_errors=0
- security-acceptance: PASS; `/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/security-acceptance-output.txt`
  - LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.43 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.12 wait_max_load=15.12 wait_mean_load=14.77 wait_readings=2 read_errors=0
- python-owned-acceptance: PASS; `/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/python-owned-acceptance-output.txt`
  - LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.98 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.98 wait_max_load=14.98 wait_mean_load=14.98 wait_readings=1 read_errors=0
- fast-runtime: PASS; `/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/fast-runtime-output.txt`
  - LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.62 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.62 wait_max_load=14.62 wait_mean_load=14.62 wait_readings=1 read_errors=0
policy_lane: make lint plus check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows and check-residency-boundary PASS; fast-policy-output.txt
drift_lane: make bazel-sync then git diff --exit-code PASS; dashboard generator then git diff --exit-code PASS
policy_attribution: none
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.52 run_max_load=16.98 run_mean_load=12.13 run_readings=40 wait_first_load=14.52 wait_max_load=14.52 wait_mean_load=14.52 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/c3-launch/telemetry/gate.w1-2618995 sweeps=1215 gaps=0 source_errors=0 unsupported=6 bytes=4208434 overhead_cpu_ms=8718

## Required CI job accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.mfyizsjp 1e4529e632880b070a7f188b98e37e6f753982a4 808477861c882f9017245979a9cce4d0b3d57296 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status

```text
diff 1e4529e632880b070a7f188b98e37e6f753982a4...808477861c882f9017245979a9cce4d0b3d57296: 59 changed files
  filter packs                no match
  filter credential_provider  no match
  filter shared               no match
suite_mode: filtered  (shared filter did not match)

ci-required needs 7 jobs; transitive closure 7 jobs
job key                                  kind       runs-on                    trigger
runner-policy                            LEAF       linux                      EVERY-PR
changes                                  LEAF       linux                      EVERY-PR
check                                    AGGREGATOR linux                      EVERY-PR
  credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
  pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
  windows-lane                           LEAF       linux                      EVERY-PR
  windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR

6 LEAF jobs need a status; the rest are rolled up through their needs.
```

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained file> python3 .github/workflows/scripts/runner_policy.py; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/ci-required/runner-policy.log |
| changes | LOCAL-PASS | ci_required_triggers.py account; all three path filters false; suite_mode filtered; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | closure: needs.changes.outputs.credential_provider is false |
| pack-gate | NOT-TRIGGERED | closure: needs.changes.outputs.packs is false |
| windows-lane | LOCAL-PASS | All four merged ci.yml run commands, including Windows build/test compilation, nogo analyzer compilation and Darwin build/test compilation; each exit 0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/ci-required/windows-lane-results.json |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner-policy resolves runner_windows=blacksmith-4vcpu-windows-2025; independently computed native test-binary closure has no changed input; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-6nevvwte-y9558gi4/ci-required/windows-native-reach.json |

check and ci-required are aggregators and take no leaf status.
windows_reach: windows-lane-test none; windows-native-reach.json records the independent Windows test-binary import closure, selected allowlists and the prompt-suffix test. Its runner resolves through runner-policy to Windows, despite the generic expression.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

This PASS permits the same-PR publication. Merge authority is mpr. Merge requires CI / required and the deferred native Windows job green at the published head, plus bazel / unit for the generated-artifact proof. Clearance is posted only on that exact published head; no merge is performed by the deployer.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-6nevvwte.c3/evidence-2
