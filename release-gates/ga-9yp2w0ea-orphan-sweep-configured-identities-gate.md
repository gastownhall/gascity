**Verdict:** **PASS**

# Release gate: configured orphan-sweep identities

Evaluated 2026-12-03T14:23:33.043052+00:00. Deploy ga-9yp2w0ea; build ga-98m99i; review ga-1sl73r1b.

Reviewed source: `ae1b8e8b39e664c955c6a24bdae6991e008a6648`. Tested merge: `c05e1b4192b97c6779ca465afcf2fa32848a8a67`.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS — reviewer round 2 names the exact resolved source; three team-authored commits, no carryover or unreviewed branch-tip substitution. |
| 2 | Acceptance criteria | PASS — both changed tests passed by name, including all six identity cases. Every one of the 52 current TestOrphanSweep functions passed in the unit target, covering existing claim, wisp and city-pool protections. Code reconstructs configured names in both encodings; the foreign-identity gate runs before self-probe handling. |
| 3 | Full-scope tests | PASS — 162087 PASS, 0 FAIL, 618 SKIP (top-level results per job, not unique names); all five remote phases and every native floor step completed successfully. Required CI job accounting appears below. |
| 4 | Review findings | PASS — no unresolved HIGH finding in the exact-source style/security review. |
| 5 | Clean final branch | PASS — the reviewed source is clean; publication adds only this gate record and verifies a clean branch after committing it. |
| 6 | Merge state and build/vet | PASS — clean merge onto origin/main at `0d1d4a2d085ca4c59ba0ea7134b394cd46516bd0`; isolated remote Bazel build of //... completed exit 0 in 150.308 seconds. |
| 7 | Single theme | PASS — configured-identity shielding and ephemeral claim recovery; the tests and generated subprocess census support that same behavior. |

merge_state: clean (origin/main@0d1d4a2d085ca4c59ba0ea7134b394cd46516bd0)
gate_base_kind: current-tip
gate_base: 0d1d4a2d085ca4c59ba0ea7134b394cd46516bd0
gate_head: ae1b8e8b39e664c955c6a24bdae6991e008a6648
tested_merge: c05e1b4192b97c6779ca465afcf2fa32848a8a67
merge_validation: clean merged result tested here; MPR owns the current merge state and exact-head merge checks.

fast_lane: PASS — pinned formatter, full nogo/lint plus all four make-check shell guards, and make bazel-sync followed by git diff --exit-code. Every lane used its own fresh view; no lane altered the tested scratch.
fast_lane_evidence: /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/fast-evidence.txt
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; PASS.
drift_lane: make bazel-sync; git diff --exit-code; PASS.
GLT_RECORD: golangci-lint pin=2.14.0 resolved=2.14.0 mismatch=false.
known_red_precheck: proceed; check-routed-test-rows green on the tested merge.

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.30gfCS7C --base 0d1d4a2d085ca4c59ba0ea7134b394cd46516bd0 --bead-json /var/tmp/gc-heavy-gate/runs/ga-9yp2w0ea.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-9yp2w0ea.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-9yp2w0ea.c3/evidence; launched via gate-detached-run.sh.
test_command_record: /var/tmp/gc-heavy-gate/runs/ga-9yp2w0ea.c3/cmd.argv (exact detached argv), /var/tmp/gc-heavy-gate/runs/ga-9yp2w0ea.c3/cmd.cwd
test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only diff-owned test)
diff_tests_executed: TestOrphanSweepSelfProbeShieldsConfiguredIdentitiesNotEphemerals PASS (all six subcases); TestOrphanSweepTreatsUnresolvableDoubleDashAssigneeAsUnverifiable PASS. Both named in unit and integration-packages logs.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-9yp2w0ea.c3/evidence/remote/logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-9yp2w0ea.c3/evidence/execution.json
test_exec_bep: /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/remote-phase-proof.json; 558 terminal remote shard results, zero cached flags, zero retries, all starts inside their phase window.
farm_test_seconds: 14019.156
admission: /var/tmp/gc-heavy-gate/runs/ga-9yp2w0ea.c3/evidence/remote/admission.json
rbe_state: /var/tmp/gc-heavy-gate/runs/ga-9yp2w0ea.c3/evidence/rbe-state.json
fallback_reason: none
skip_inventory: 676 skip events (including subtests/native floor), 321 source sites UNCHANGED, no missing site; /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/skip-inventory-audit.json.
skip_justification: all observed skips compared with the pinned base under their source target/profile or native floor command; 676 matched, zero new/reason-changed/unjudged. /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/skip-comparison-proof.json.
owned_topup: none required; both owners executed remotely.
floor_topup: all 16 native steps exit 0; ICU74 provenance OK, rootless Podman answered, no test-container image pin found in the retained source audit.
latency_leg: measured; remote lane PASS.
failure_attribution: none
waiver_ref: none

Observed native-floor load (start admitted below 15; subsequent load recorded without rewriting it):
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 11.73
run_max_load: 35.67
run_mean_load: 20.37
run_readings: 9
wait_first_load: 11.73
wait_max_load: 11.73
wait_mean_load: 11.73
wait_readings: 1
read_errors: 0

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.30gfCS7C 0d1d4a2d085ca4c59ba0ea7134b394cd46516bd0 ae1b8e8b39e664c955c6a24bdae6991e008a6648 fork
workflow_blob: fbfaf408ae3231abc3cf786065b880f3e49fed47
6 LEAF jobs need a status; the rest are rolled up through their needs.

| Required leaf job | Account | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/ci-required/runner-policy-execution.json; /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/ci-required/runner-policy-evidence.txt |
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.30gfCS7C 0d1d4a2d085ca4c59ba0ea7134b394cd46516bd0 ae1b8e8b39e664c955c6a24bdae6991e008a6648 fork; exit0; /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/ci-required/pack-gate-execution.json; /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/ci-required/pack-gate-evidence.txt |
| windows-lane | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/ci-required/windows-lane-execution.json; /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/ci-required/windows-lane-evidence.txt |
| windows-lane-test | DEFERRED-TO-PR-CI (non-linux-runner) | runner_windows from runner-policy; Windows/amd64 CGO0 native test/selector closure checked; reach=["internal/bootstrap/packs/core/assets/scripts/orphan-sweep.sh"]; default/integration vet at windows-vet.json when reached; /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/ci-required/windows-reach.json |

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
windows_reach: /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX/ci-required/windows-reach.json; native Windows test job reaches internal/bootstrap/packs/core/assets/scripts/orphan-sweep.sh; Windows/amd64 CGO0 vet passed for its actual roots under default and integration tags (windows-vet.json). Credential-provider-only closure has no changed input.

This PASS authorizes PR publication. Merge requires CI / required green on the exact PR head and each deferred job successful or legitimately path-filtered. Merge authority is MPR via mayor.

All detailed evidence is retained under /var/tmp/gc-deploy-ga-9yp2w0ea.Ec2XteTX and /var/tmp/gc-heavy-gate/runs/ga-9yp2w0ea.c3. No reviewer result substitutes for this fresh gate.
Publication follows the current gate-publish policy (gm-3wg97x; mayor mail gcg-16799745, 2026-11-25), superseding the older carried instruction to repeat the pre-push suite. Eligibility is mechanically checked; identity, ownership and beads guards remain mandatory.

Additional lane load evidence:
base-native-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=601 wait_timed_out=1 run_start_load=55.46 run_max_load=53.68 run_mean_load=50.45 run_readings=4 wait_first_load=49.43 wait_max_load=75.95 wait_mean_load=67.52 wait_readings=21 read_errors=0
ci-required/runner-policy-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1651 wait_timed_out=0 run_start_load=14.48 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=46.35 wait_max_load=59.33 wait_mean_load=38.20 wait_readings=56 read_errors=0
ci-required/windows-lane-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.23 run_max_load=21.32 run_mean_load=17.77 run_readings=8 wait_first_load=14.23 wait_max_load=14.23 wait_mean_load=14.23 wait_readings=1 read_errors=0
ci-required/pack-gate-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=960 wait_timed_out=0 run_start_load=14.91 run_max_load=20.75 run_mean_load=19.45 run_readings=5 wait_first_load=21.74 wait_max_load=33.43 wait_mean_load=25.33 wait_readings=33 read_errors=0
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a07, head rbe-a10)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestIsGoTestExecutableRecognizesThisBinaryWhateverItIsCalled (base 9df26b48-ceac-4543-aa68-89350cf89f27 and 2308993589, head ed71dd70-e7f3-48ed-8c69-cd75429ea19c and 2420594690)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestProxyProcessReapRegistryMatchesAnEquivalentSpelling (base 1344327098, head 2117930634)

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-9yp2w0ea.c3/evidence
