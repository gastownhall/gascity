**Verdict:** **PASS**

# Release gate: bounded SIGTERM starvation diagnostics

Evaluated 2026-12-04T00:27:57.519540+00:00; deploy ga-6nmi64we, build ga-vxs0jh, review ga-k1o84ut, provenance repair ga-4o455oo.
Reviewed source: `66a5cd0a8ce83eb14bcd6f5afa16e6a7ff752133`; tested merge: `c55f957f7ba4783b951915102db68f51210e0524`.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS — reviewer PASS at the old source; independently verified identical whole-diff patch-id at the message-only successor. Author identity changed by mayor ruling gcg-6706177; tree and parent unchanged. |
| 2 | Acceptance | PASS — only the one test file changes; full package and nogo pass. The unmutated SIGTERM test passed five repetitions. A separate SIGSTOP child mutant failed after all three attempts with the host-load diagnostic; the pre-fix subprocess.run mutant failed on attempt one with the regression diagnostic. The one-second bound, two-second grace, other tests and production scripts remain unchanged. Census target passed with no new resource call site. |
| 3 | Full-scope tests | PASS — 162512 PASS / 0 FAIL / 612 SKIP top-level result lines per job/profile; five uncached remote phases and 14 native floor steps complete. Skip controls and required leaves accounted below. |
| 4 | Review findings | PASS — no unresolved HIGH findings. One nonblocking diagnostic-wording minor remains: the final message can overstate readiness across mixed attempts; it does not change failure outcomes. The retry-then-pass path was inspected, not separately exercised. |
| 5 | Clean branch | PASS — source and tested worktrees clean. Publication adds only this record and checks the final branch is clean. |
| 6 | Merge/build | PASS — clean merge on origin/main@88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983; isolated bazel build --config=remote-exec --noremote_local_fallback //... exit0. |
| 7 | Single theme | PASS — one SIGTERM regression-test diagnostic fix; ancestry scope guard passed for the verified build/review/provenance lineage. |

review_carryover_verified: 61829c5be58def16c011c8cb71893b39f0fa8f8f -> 66a5cd0a8ce83eb14bcd6f5afa16e6a7ff752133 patch-id aaaa2926fd2b40d5556b4f00ab2cec6a995eeb58
merge_state: clean (origin/main@88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983)
gate_base_kind: current-tip
gate_base: 88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983
gate_head: 66a5cd0a8ce83eb14bcd6f5afa16e6a7ff752133
tested_merge: c55f957f7ba4783b951915102db68f51210e0524
merge_validation: merged result built and tested here; MPR checks current merge state and exact head at merge time.
fast_lane: PASS; format, policy and generated drift each ran in a fresh view; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/fast-evidence.txt
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback", then four make-check shell guards; PASS
drift_lane: make bazel-sync; git diff --exit-code; PASS
GLT_RECORD: golangci-lint pin=2.14.0 resolved=2.14.0 mismatch=false
known_red_precheck: initial rig-unknown (detached env); corrected explicit --rig gascity exit0 after launch: known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)
test_cmd: gate-criterion3.sh; exact detached argv /var/tmp/gc-heavy-gate/runs/ga-6nmi64we.c3/cmd.argv; exact phase commands in /var/tmp/gc-heavy-gate/runs/ga-6nmi64we.c3/evidence/execution.json
test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
phase_scope: make -k check; whole acceptance; whole integration-packages; whole integration minus dedicated latency tests; dedicated integration-latency
test_counts: 162512 PASS / 0 FAIL / 612 SKIP
test_exec_bep: 558 terminal remote actions, zero cached flags, other strategies or retries; each start within its phase window; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/remote-phase-proof.json
diff_tests_executed: TestRunBoundedPython3FallbackSendsSigtermBeforeKill PASS, by name within full-suite output
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-6nmi64we.c3/evidence/remote/logs
native_test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-6nmi64we.c3/evidence/remote/floor-logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-6nmi64we.c3/evidence/execution.json
farm_test_seconds: 15790.18
admission: /var/tmp/gc-heavy-gate/runs/ga-6nmi64we.c3/evidence/remote/admission.json
rbe_state: /var/tmp/gc-heavy-gate/runs/ga-6nmi64we.c3/evidence/rbe-state.json
fallback_reason: none
skip_inventory: 670 runtime skip events / 315 unchanged source sites, no missing site; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/skip-inventory-audit.json
skip_justification: every skipped target/profile and native command compared against pinned base, 670 matching, zero new/reason-changed/unjudged; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/skip-comparison-proof.json
owned_topup: /var/tmp/gc-heavy-gate/runs/ga-6nmi64we.c3/evidence/execution.json
floor_topup: 14/14 complete, all exit0; ICU74 and rootless Podman probe OK
latency_leg: dedicated remote integration-latency phase passed with clear probe
setup_refusal: first repeat-control launcher refused a non-0700 evidence directory before any test ran; retained /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/acceptance-repeat-run and acceptance/repeat-setup-refused. Permissions corrected, remaining controls launched fresh; canonical suite/base comparisons unchanged.
failure_attribution: none
waiver_ref: none
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-only owner)

load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 50.7
run_max_load: 81.95
run_mean_load: 67.64
run_readings: 12
wait_first_load: 20.09
wait_max_load: 54.23
wait_mean_load: 32.33
wait_readings: 21
read_errors: 0
resource_budget_proof: /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/resource-budget-proof.json; resource census EXECUTED PASS; mutant duration below default package budget
acceptance_control: repeat, owned results {'PASS': 5}, durations [1.02, 1.02, 1.02, 1.02, 1.02], raw exit 0; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/acceptance/repeat/proof.json (excluded from criterion3 counts)
acceptance_control: starvation-mutant, owned results {'FAIL': 1}, durations [9.05], raw exit 1; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/acceptance/starvation-mutant/proof.json (excluded from criterion3 counts)
acceptance_control: regression-mutant, owned results {'FAIL': 1}, durations [1.02], raw exit 1; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/acceptance/regression-mutant/proof.json (excluded from criterion3 counts)

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.lHPfvfSZ 88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983 66a5cd0a8ce83eb14bcd6f5afa16e6a7ff752133 fork
workflow_blob: fbfaf408ae3231abc3cf786065b880f3e49fed47
6 LEAF jobs need a status; the rest are rolled up through their needs.

ci_execution_settings: runner-policy read-only direct per formula 3e; other local jobs serial with fresh view, threshold15 and LOAD_GATE_MAX_WAIT=600 (documented formula parameter).
ci_required_accounting:
| Required leaf | Account | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/ci-required/runner-policy-execution.json; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/ci-required/runner-policy-evidence.txt |
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.lHPfvfSZ 88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983 66a5cd0a8ce83eb14bcd6f5afa16e6a7ff752133 fork; exit0; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/ci-required/windows-lane-execution.json; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/ci-required/windows-lane-evidence.txt |
| windows-lane-test | DEFERRED-TO-PR-CI (non-linux-runner) | runner_windows from runner-policy; Windows/amd64 CGO0 native test/selector closure checked; reach=[]; default/integration vet at windows-vet.json when reached; /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/ci-required/windows-reach.json |

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
windows_reach: /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t/ci-required/windows-reach.json (computed from actual native-job lists and selector closure)
This PASS permits PR publication; merge requires CI / required and deferred jobs green on the exact PR head. MPR owns the merge via mayor.
Evidence retained at /var/tmp/gc-deploy-ga-6nmi64we.ecyxrw1t and /var/tmp/gc-heavy-gate/runs/ga-6nmi64we.c3. No historical review run substitutes for this gate.
delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","applied":false,"base":"88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983","head":"66a5cd0a8ce83eb14bcd6f5afa16e6a7ff752133","merge":"c55f957f7ba4783b951915102db68f51210e0524","prior":null}
base-native-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=39.82 run_max_load=47.38 run_mean_load=45.63 run_readings=6 wait_first_load=76.36 wait_max_load=76.36 wait_mean_load=55.29 wait_readings=21 read_errors=0
ci-required/windows-lane-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=26.66 run_max_load=27.11 run_mean_load=26.39 run_readings=7 wait_first_load=69.37 wait_max_load=70.45 wait_mean_load=48.18 wait_readings=21 read_errors=0
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a09, head rbe-a08)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestIsGoTestExecutableRecognizesThisBinaryWhateverItIsCalled (base 83ed132f-cacd-4791-9c5a-a57f8d23b8be and 39934252, head d2d6b3c4-9078-4f2f-a04c-7e8fdfdd81fd and 1681516311)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestProxyProcessReapRegistryMatchesAnEquivalentSpelling (base 2718094070, head 245108076)

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-6nmi64we.c3/evidence
