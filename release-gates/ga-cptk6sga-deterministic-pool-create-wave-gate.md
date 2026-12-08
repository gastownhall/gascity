**Verdict:** **PASS**

# Release gate: deterministic pool create-wave test

Evaluated 2026-12-03T20:45:58.791912+00:00; deploy ga-cptk6sga, build ga-bxbzim85, review ga-7n2fcjfa.
Reviewed source: `7e32d54084ac9135e1ab05bec1387deb988afd0e`. Tested merge: `fcca02f67f899273e4225f61d476545e962c0485`.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS — exact-source reviewer PASS; no carryover, branch-tip substitution or added unreviewed implementation. |
| 2 | Acceptance | PASS — both owned tests passed in the full suite and 50 repetitions each. A temporary serial-worker mutation failed the unchanged >=8 concurrency assertion with observed width 1 and the rendezvous error. The final PR body credits brandonmartin and links #8776. |
| 3 | Full-scope tests | PASS — 162291 PASS / 0 FAIL / 612 SKIP top-level result lines per job/profile; all five uncached remote phases and 14 native floor steps complete. CI leaves and skip accounts below. |
| 4 | Review findings | PASS — zero unresolved HIGH findings. Two reviewer advisories remain nonblocking: the spec-prescribed two-second failsafe and an inaccurate fixture comment. |
| 5 | Clean branch | PASS — source worktree is clean; publication adds only this record and refuses a dirty final branch. |
| 6 | Merge state and build/vet | PASS — clean merge onto origin/main at `0e51437ecc1ce2f8c2e3487b86bf546a2cdef2e7`; isolated remote bazel build --config=remote-exec --noremote_local_fallback //... exit0. |
| 7 | Single theme | PASS — one test file replaces the overlap measurement with a rendezvous and adds a serial negative control; no production input changes. |

merge_state: clean (origin/main@0e51437ecc1ce2f8c2e3487b86bf546a2cdef2e7)
gate_base_kind: current-tip
gate_base: 0e51437ecc1ce2f8c2e3487b86bf546a2cdef2e7
gate_head: 7e32d54084ac9135e1ab05bec1387deb988afd0e
tested_merge: fcca02f67f899273e4225f61d476545e962c0485
merge_validation: merged result built and tested here; MPR checks the current merge state and exact PR head.

fast_lane: PASS; format, policy and generated-file drift each ran in a fresh view. Evidence: /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/fast-evidence.txt.
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback", then all four make-check shell guards; PASS.
drift_lane: make bazel-sync, then git diff --exit-code; PASS.
GLT_RECORD: golangci-lint pin=2.14.0 resolved=2.14.0 mismatch=false.
known_red_precheck: known-red-precheck: proceed reason=fix-carrying (its build bead ga-bxbzim85 is stamped gc.fixes_tracker=ga-a4spwove)

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.XFL8Qbto --base 0e51437ecc1ce2f8c2e3487b86bf546a2cdef2e7 --bead-json /var/tmp/gc-heavy-gate/runs/ga-cptk6sga.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-cptk6sga.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-cptk6sga.c3/evidence; detached exact argv: /var/tmp/gc-heavy-gate/runs/ga-cptk6sga.c3/cmd.argv.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
phase_scope: make -k check; whole acceptance; whole integration-packages; whole integration minus the dedicated latency tests; dedicated integration-latency.
phase_flags: --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1, plus each phase profile and BEP.
test_exec_bep: 558 terminal remote actions, zero cached flags, other strategies or retries; every start inside its phase window. /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/remote-phase-proof.json.
diff_tests_executed: TestRealizePools_TenRigOneCreatePoolsShareOneCreateWave PASS; TestRendezvousPoolCreateStore_FailsWhenCreatesRunSerially PASS; full-suite retained by-name evidence, no owned SKIP.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-cptk6sga.c3/evidence/remote/logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-cptk6sga.c3/evidence/execution.json
farm_test_seconds: 15045.267
admission: /var/tmp/gc-heavy-gate/runs/ga-cptk6sga.c3/evidence/remote/admission.json
rbe_state: /var/tmp/gc-heavy-gate/runs/ga-cptk6sga.c3/evidence/rbe-state.json
fallback_reason: none
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-only owner)
skip_inventory: 670 skip events, 315 unchanged source sites, no missing site. /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/skip-inventory-audit.json.
skip_justification: all cmd/gc target/profile and native-floor SKIPs compare with the pinned base, 297 matching, zero new/reason-changed/unjudged. Other packages cannot execute this main program test-only helper; unchanged environment/platform/profile reasons remain inventoried. /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/skip-comparison-proof.json and skip-reach-basis.txt.
owned_topup: none required; both owners executed in the uncached full suite.
floor_topup: 14/14 complete, all exit0; ICU74 provenance OK; rootless Podman probe OK. Detailed floor-topup.json retained.
latency_leg: dedicated remote lane measured and passed; no whole-suite timing result substitutes for it.
failure_attribution: none
waiver_ref: none

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 8.54
run_max_load: 12.52
run_mean_load: 11.63
run_readings: 7
wait_first_load: 8.54
wait_max_load: 8.54
wait_mean_load: 8.54
wait_readings: 1
read_errors: 0

acceptance_controls: /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/acceptance/repeat/proof.json (100 PASS); /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/acceptance/serial-mutant/proof.json (expected FAIL at width1, not criterion3 evidence).
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.XFL8Qbto 0e51437ecc1ce2f8c2e3487b86bf546a2cdef2e7 7e32d54084ac9135e1ab05bec1387deb988afd0e fork
workflow_blob: fbfaf408ae3231abc3cf786065b880f3e49fed47
6 LEAF jobs need a status; the rest are rolled up through their needs.

| Required leaf | Account | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/ci-required/runner-policy-execution.json; /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/ci-required/runner-policy-evidence.txt |
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.XFL8Qbto 0e51437ecc1ce2f8c2e3487b86bf546a2cdef2e7 7e32d54084ac9135e1ab05bec1387deb988afd0e fork; exit0; /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/ci-required/windows-lane-execution.json; /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/ci-required/windows-lane-evidence.txt |
| windows-lane-test | DEFERRED-TO-PR-CI (non-linux-runner) | runner_windows from runner-policy; Windows/amd64 CGO0 native test/selector closure checked; reach=[]; default/integration vet at windows-vet.json when reached; /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/ci-required/windows-reach.json |

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
windows_reach: /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6/ci-required/windows-reach.json; test-only diff, computed actual native-job closure. Required vet results, if reached, retained as windows-vet.json.

This PASS permits PR publication. Merge requires CI / required green on the exact head and each deferred job successful or legitimately path-filtered. MPR owns the merge via mayor.
All detailed evidence is retained under /var/tmp/gc-deploy-ga-cptk6sga.zua9n9d6 and /var/tmp/gc-heavy-gate/runs/ga-cptk6sga.c3; the reviewer run is not substituted for this gate.
base-native-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.54 run_max_load=11.88 run_mean_load=11.43 run_readings=2 wait_first_load=10.54 wait_max_load=10.54 wait_mean_load=10.54 wait_readings=1 read_errors=0
ci-required/runner-policy-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.69 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=11.69 wait_max_load=11.69 wait_mean_load=11.69 wait_readings=1 read_errors=0
ci-required/windows-lane-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.36 run_max_load=16.47 run_mean_load=14.51 run_readings=7 wait_first_load=11.36 wait_max_load=11.36 wait_mean_load=11.36 wait_readings=1 read_errors=0
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a10, head rbe-a13)

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-cptk6sga.c3/evidence
