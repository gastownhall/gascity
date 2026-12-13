**Verdict:** **PASS**

# Release gate: fresh-cycle live work guards

Evaluated 2026-12-04T03:06:06.109151+00:00; deploy ga-cloplxln, build ga-o8410kh, review ga-ayyi6qh3.
Reviewed source: `5eac57735c59c730b704a40dab788c55bbe317f8`; tested merge: `f0c651cb8895d2b2b355ef392138f775323cdfcb`.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS — reviewer PASS covers the pinned successor containing only reviewer-added test lines. The deployer independently re-ran the reviewer-added-tests integrity check. |
| 2 | Acceptance | PASS — A1–F2 mapped to current full-suite logs below; both simulator corpora cover all 1024 seeds. Historical RED fails the intended tests and 18 behavioral guard mutants are killed by named tests. All G1–G4 checks accounted below. |
| 3 | Full-scope tests | PASS — 162639 PASS / 1 FAIL / 612 SKIP top-level result lines per job/profile; five fresh remote phases and 14 native floor steps complete. The unchanged step-reminder timeout is attributed under 3a(b); skip controls and CI required leaves are accounted below. |
| 4 | Review findings | PASS — no unresolved HIGH findings. Two nonblocking fixture/comment issues remain: one dead before assignment and a simulator comment claiming F2. The reviewer-added live-race and separate F2 simulator tests cover the actual missing assertions. |
| 5 | Clean branch | PASS — reviewed source and tested worktrees clean; publication adds only this gate record and verifies the resulting branch is clean. |
| 6 | Merge/build | PASS — clean merge on origin/main@88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983; isolated bazel build --config=remote-exec --noremote_local_fallback //... exit0. |
| 7 | Single theme | PASS — five cmd/gc paths implement and test one fresh-cycle safety predicate. Arm executable code, legacy reconciler, configuration and public API remain unchanged; ancestry scope guard checks the reviewed build lineage before branch creation. |

reviewer_tests_verified: 0baa3b5b6ba08a1e904677cf863ff6f1085d13c7 -> 5eac57735c59c730b704a40dab788c55bbe317f8 files=cmd/gc/reconcile_arms_fresh_cycle_test.go,cmd/gc/reconcile_effect_fresh_cycle_test.go
release_criteria_source: injected release-gate-criteria protocol and repository release-gate conventions; docs/PROJECT_MANIFEST.md is absent.
merge_state: clean (origin/main@88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983)
gate_base_kind: current-tip
gate_base: 88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983
gate_head: 5eac57735c59c730b704a40dab788c55bbe317f8
tested_merge: f0c651cb8895d2b2b355ef392138f775323cdfcb
merge_validation: merged result built and tested here; MPR checks the current merge state and exact cleared head at merge time.
scope: Q1 live in_progress claim scan over RefuseScope, Q2 live non-terminal anchor, Q3 live trimmed previous-bead owner; reads previous -> scan -> anchor, stopping once a refusal is known.
contract: A13 fresh-cycle row follows ga-pvjbx3 Q1-Q3. Parent ga-7fkreih Nov17/Nov20 addenda govern: SDK v2 default already changed Oct23; the live city remains explicitly pinned legacy. Separate narrow ReleaseScope live-anchor permit polarity belongs to follow-up ga-6685siv2, not this prerequisite. No default/config change or live reconciler switch is made.
fast_lane: PASS; format, policy and generated drift each in a fresh view; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/fast-evidence.txt
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback", then four make-check shell guards; PASS
drift_lane: make bazel-sync; git diff --exit-code; PASS
GLT_RECORD: golangci-lint pin=2.14.0 resolved=2.14.0 mismatch=false
known_red_precheck: explicit --rig gascity exit0; known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)
test_cmd: gate-criterion3.sh; exact detached argv /var/tmp/gc-heavy-gate/runs/ga-cloplxln.c3/cmd.argv; exact phase commands /var/tmp/gc-heavy-gate/runs/ga-cloplxln.c3/evidence/execution.json
test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
phase_scope: make -k check; whole acceptance; whole integration-packages; whole integration minus dedicated latency tests; dedicated integration-latency
test_counts: 162639 PASS / 1 FAIL / 612 SKIP
test_exec_bep: 558 terminal remote actions, zero cached flags, other strategies or retries; every start inside its phase window; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/remote-phase-proof.json
diff_tests_executed: all18 diff-owned top-level names PASS within canonical full-suite output; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/test-evidence-final.txt. Matrix proof below also verifies 19 roots and 64 root/subtest results in all24 gc_test shard logs.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-cloplxln.c3/evidence/remote/logs
native_test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-cloplxln.c3/evidence/remote/floor-logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-cloplxln.c3/evidence/execution.json
farm_test_seconds: 15423.233
admission: /var/tmp/gc-heavy-gate/runs/ga-cloplxln.c3/evidence/remote/admission.json
rbe_state: /var/tmp/gc-heavy-gate/runs/ga-cloplxln.c3/evidence/rbe-state.json
fallback_reason: none
skip_inventory: 670 runtime skip events / 315 unchanged source sites, no missing site; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/skip-inventory-audit.json
skip_justification: every skipped target/profile and native command conservatively compared against pinned base, 670 matching, zero new/reason-changed/unjudged; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/skip-comparison-proof.json
owned_topup: /var/tmp/gc-heavy-gate/runs/ga-cloplxln.c3/evidence/execution.json
floor_topup: 14/14 complete, all exit0; ICU74 and rootless Podman probe OK
latency_leg: dedicated remote integration-latency phase passed with clear probe
failure_attribution: TestGcStepReminderOnBornSplitCity -> ga-3sh5znk0 | clause3:b CROSS-PR; identical original gate failure on our PR9494, original hash and disjoint net changed paths verified. Fixture and step-reminder API/inject blobs identical. Clauses1/2/4 pass, first hit on this deploy. No failed test retry or current-base reproduction claimed; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/failure-attribution-proof.json
raw_runner_state: exit80, criterion3_valid=false, criterion3_valid_if_attributed=true. These original fields and raw failed counts remain unchanged; overall PASS is the deployer verdict after all four attribution clauses and the remaining checks.
waiver_ref: none
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-only owner)

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 11.33
run_max_load: 15.69
run_mean_load: 14.82
run_readings: 7
wait_first_load: 11.33
wait_max_load: 11.33
wait_mean_load: 11.33
wait_readings: 1
read_errors: 0

acceptance_matrix: /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/acceptance-matrix-proof.json
| Clauses | PASS in fresh unit logs |
|---|---|
| A1-A5 | TestFreshCycleRefusesAnyClaim |
| A6 | TestFreshCycleClaimScanFailsClosed, TestFreshCycleDecisionFailsClosedOnEachTerm |
| A7 | TestFreshCycleGoesOnWhenClean |
| A8 | TestFreshCycleClaimTakenAfterThePass |
| A9-A10 | TestFreshCycleClaimScanScope |
| B1-B6 | TestFreshCycleAnchor |
| C1-C5,C7 | TestFreshCycleOwnedPreviousBead |
| C6 | TestFreshCycleDefers |
| D1,D3 | TestFreshCycleReadOrder |
| D2 | TestFreshCycleProbeReadsOnlyForTheCycle, TestFreshCycleProbeReadsNothingElse |
| E1 | TestFreshCycleRefusalSettles, TestFreshCycleBackoffHoldsOnlyTheCycle, TestSimFreshCycleClaimRefusalHoldsOnlyTheCycle |
| E2 | TestFreshCycleClaimTakenAfterThePass, TestSimFreshCycleClaimRefusalHoldsOnlyTheCycle |
| F1 | TestSimFreshCycleHoldsWhileASessionClaimIsHeld, TestSimFreshCycleDefersWhenWokenAfterPreviousClose, TestSimSuspendDuringADeferredFreshCycle, TestSimFreshCycleClaimRefusalHoldsOnlyTheCycle |
| F2 | TestSimFreshCycleGoesOnOverAnotherIdentitysPreviousBead |

G1: PASS — floored and shifted targets each show all1024 distinct seed PASS results (1..1024); exec and coverage gates PASS. 32 generated base/floored-pending census reports retained; generated actions are not counted as fresh testResult events. /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/corpus-and-scope-proof.json
G2: PASS — RED source a9b77455e1b181ab1a4e204163e441996af09f44 merged with the pinned base as b6c7a637446542376b4aecb8bede7ee8423abc9d fails TestFreshCycleRefusesAnyClaim and TestFreshCycleAnchor. /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/acceptance/red-before-fix/proof.json. On the tested merge, all18 declared guard mutants produce actual FAILED testResult verdicts and intended named FAIL results, not compiler failures; no SKIP. /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/acceptance/guard-mutants-proof.json
G2 harness correction: the initial anchor-terminal mutant would leave anchor unused. The owned service was stopped at that leaf, with zero testResult events and no completed negative-control result; archived logs and proof at /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/control-correction-proof.json. The corrected variant keeps a blank reference. Completed guard proofs were hash-verified and adopted without another run; RED, canonical suite and base comparisons were not repeated.
G2 methodology: equivalent redundant fail-closed branches are challenged by making the underlying answer optimistically clear, or by direct decision-term mutations. Each exact patch and raw log is retained; expected negative-control failures are excluded from criterion3 counts.
publication_suite: the raw attributed exit80 does not qualify for gate-publish.sh's audited remote-pass skip. The normal pre-push hook must pass before the push is accepted.
publication_admission_deferral: the initial publication service waited1800s for a local-heavy slot, then deferred before any publication command ran. No branch/push/PR was created and no test failed. /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/publication-deferral-proof.json. A follow-up waits for live free capacity before entering the unchanged admission/load/isolation/hooks path; no canonical test or acceptance evidence is repeated.
G3: PASS — full cmd/gc target includes the scoped Arm/DecideRow/Sim/Effect/Stop/Restart/Heal/Census/Pass/Coverage/Drain/Field/Start/Fresh/Cycle/Lint/Pure/Registry/CurrentBead sweep. Full make check and nogo (vet/v2purity included) pass; ordinary go test is not used.
G4: PASS — BUILD sync and clean drift test passed; make check-hooks and the active pre-commit hook run at publication.
F1: reviewer simulator verifies a live claimed row is never stopped, rewritten or re-proposed within the cycle backoff, then restarts exactly once onto the new bead in a new incarnation after the claim closes. F2 verifies first proposed cycle lands over another identity's open/in_progress previous bead.

| Guard mutant | Intended named failing tests |
|---|---|
| scan-bypassed | TestFreshCycleClaimScanFailsClosed, TestFreshCycleClaimScanReadsLive, TestFreshCycleClaimScanScope, TestFreshCycleClaimTakenAfterThePass, TestFreshCycleReadOrder, TestFreshCycleRefusalSettles, TestFreshCycleRefusesAnyClaim, TestSimFreshCycleClaimRefusalHoldsOnlyTheCycle, TestSimFreshCycleHoldsWhileASessionClaimIsHeld |
| scan-open-only | TestFreshCycleAnchor, TestFreshCycleClaimScanScope, TestFreshCycleClaimTakenAfterThePass, TestFreshCycleDefers, TestFreshCycleGoesOnWhenClean, TestFreshCycleOwnedPreviousBead, TestFreshCycleReadOrder, TestFreshCycleRefusesAnyClaim, TestSimFreshCycleClaimRefusalHoldsOnlyTheCycle, TestSimFreshCycleGoesOnOverAnotherIdentitysPreviousBead, TestSimFreshCycleHoldsWhileASessionClaimIsHeld, TestSimFreshCycleOnReassign |
| scope-narrow | TestFreshCycleClaimScanScope, TestFreshCycleOwnedPreviousBead |
| previous-always-owned | TestFreshCycleDecisionFailsClosedOnEachTerm, TestFreshCycleOwnedPreviousBead, TestSimFreshCycleGoesOnOverAnotherIdentitysPreviousBead |
| previous-never-owned | TestFreshCycleDecisionFailsClosedOnEachTerm, TestFreshCycleDefers, TestFreshCycleOwnedPreviousBead, TestFreshCycleReadOrder |
| previous-assignee-untrimmed | TestFreshCycleOwnedPreviousBead |
| closed-previous-requires-owner | TestFreshCycleOwnedPreviousBead |
| anchor-read-bypassed | TestFreshCycleAnchor, TestFreshCycleReadOrder, TestSimFreshCycleClaimRefusalHoldsOnlyTheCycle, TestSimFreshCycleHoldsWhileASessionClaimIsHeld |
| anchor-terminal-ignored | TestFreshCycleAnchor, TestSimFreshCycleClaimRefusalHoldsOnlyTheCycle, TestSimFreshCycleHoldsWhileASessionClaimIsHeld |
| anchor-missing-is-clear | TestFreshCycleAnchor |
| anchor-error-is-clear | TestFreshCycleAnchor |
| scan-error-ignored | TestFreshCycleClaimScanFailsClosed |
| unusable-legs-is-clear | TestFreshCycleClaimScanFailsClosed |
| missing-world-is-clear | TestFreshCycleClaimScanFailsClosed, TestFreshCycleProbeReadsOnlyForTheCycle |
| decision-error-ignored | TestFreshCycleDecisionFailsClosedOnEachTerm |
| decision-claim-ignored | TestFreshCycleDecisionFailsClosedOnEachTerm |
| previous-error-ignored | TestFreshCycleDefers, TestFreshCycleReadOrder |
| anchor-id-untrimmed | TestFreshCycleAnchor |

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.30MqjiLI 88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983 5eac57735c59c730b704a40dab788c55bbe317f8 fork
workflow_blob: fbfaf408ae3231abc3cf786065b880f3e49fed47
6 LEAF jobs need a status; the rest are rolled up through their needs.

ci_execution_settings: runner-policy read-only direct per formula 3e; other local jobs serial with fresh view, threshold15 and LOAD_GATE_MAX_WAIT=600 (documented formula parameter).
ci_required_accounting:
| Required leaf | Account | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/ci-required/runner-policy-execution.json; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/ci-required/runner-policy-evidence.txt |
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.30MqjiLI 88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983 5eac57735c59c730b704a40dab788c55bbe317f8 fork; exit0; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/ci-required/windows-lane-execution.json; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/ci-required/windows-lane-evidence.txt |
| windows-lane-test | DEFERRED-TO-PR-CI (non-linux-runner) | runner_windows from runner-policy; Windows/amd64 CGO0 native test/selector closure checked; reach=[]; default/integration vet at windows-vet.json when reached; /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/ci-required/windows-reach.json |

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
windows_reach: /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j/ci-required/windows-reach.json (computed from actual native-job lists and selector closure)
This PASS permits PR publication; merge requires CI / required and deferred jobs green on the exact PR head. MPR owns the merge via mayor.
Evidence retained at /var/tmp/gc-deploy-ga-cloplxln.59_q4y0j and /var/tmp/gc-heavy-gate/runs/ga-cloplxln.c3; historical review evidence never substitutes for this gate.
delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","applied":false,"base":"88f3a3ce5df7a2ce7ef3f639e7f478ab7281d983","head":"5eac57735c59c730b704a40dab788c55bbe317f8","merge":"f0c651cb8895d2b2b355ef392138f775323cdfcb","prior":null}
base-native-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=0 run_start_load=14.55 run_max_load=15.98 run_mean_load=15.42 run_readings=3 wait_first_load=15.94 wait_max_load=15.94 wait_mean_load=15.19 wait_readings=3 read_errors=0
ci-required/windows-lane-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=451 wait_timed_out=0 run_start_load=14.85 run_max_load=21.21 run_mean_load=19.00 run_readings=7 wait_first_load=17.78 wait_max_load=17.78 wait_mean_load=16.07 wait_readings=16 read_errors=0
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a09)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestIsGoTestExecutableRecognizesThisBinaryWhateverItIsCalled (base 871e9909-ded7-47b0-ba8c-b26968e9d552 and 14324335, head b88b400b-3ac9-462b-b73d-9d3630d2598f and 2259840540)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestProxyProcessReapRegistryMatchesAnEquivalentSpelling (base 1463550992, head 2251414053)
