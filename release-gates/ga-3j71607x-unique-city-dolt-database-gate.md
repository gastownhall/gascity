**Verdict:** **PASS**

# Release gate: unique fresh-city Dolt databases

Evaluated 2026-12-03T15:38:10.266101+00:00. Deploy ga-3j71607x; build ga-x1eeds; review ga-5axdhw61.

Reviewed source: `63a76151695aad8893fb657d97db894c72364049`. Tested merge: `c752809dd59c1704e59be7bb9ccee08a8a819999`.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS — round-two review names the exact resolved source. All five source commits are team-authored and cite the build bead; no carryover or branch-tip substitution. |
| 2 | Acceptance criteria | PASS — all 15 owned tests passed by name. Fresh init mints one stable city_<8hex> default; concurrent calls converge. Existing metadata stamps, including hq, win; existing cities receive no id or migration. The default is sanitized and rig defaults stay unchanged. Rollback refuses legacy hq in every city, case-insensitively, while rig-owned databases remain droppable. The id is excluded from work-dir export. |
| 3 | Full-scope tests | PASS — 162140 PASS, 0 FAIL, 618 SKIP (top-level result lines per job). All five remote phases and the native floor completed. Skips matched the pinned-base controls; required CI accounting follows below. |
| 4 | Review findings | PASS — exact-source style/security review has no unresolved HIGH finding. The previous legacy-hq guard blocker is fixed and its regression test passes. |
| 5 | Clean final branch | PASS — product checkout is clean; publication adds only this record and checks the committed branch before pushing. |
| 6 | Merge state and build/vet | PASS — clean merge onto origin/main at `67a249fe722773401d1a4b179dc57d1fca739202`. Isolated remote bazel build --config=remote-exec --noremote_local_fallback //... passed in 178.121s. |
| 7 | Single feature theme | PASS — fresh-city database identity and the necessary legacy-database rollback/export protections; ten source files, no independent feature. |

merge_state: clean (origin/main@67a249fe722773401d1a4b179dc57d1fca739202)
gate_base_kind: current-tip
gate_base: 67a249fe722773401d1a4b179dc57d1fca739202
gate_head: 63a76151695aad8893fb657d97db894c72364049
tested_merge: c752809dd59c1704e59be7bb9ccee08a8a819999
merge_validation: clean merged result tested here; MPR settles current merge state and exact-head merge checks.

fast_lane: PASS — separate fresh views for pinned formatting, nogo/policy and generated-file drift.
fast_lane_evidence: /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/fast-evidence.txt
policy_lane: gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; four make-check shell guards; PASS.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback"; git diff --exit-code; PASS.
GLT_RECORD: golangci-lint pin=2.14.0 resolved=2.14.0 mismatch=false.
known_red_precheck: proceed; check-routed-test-rows passes on this merge (tracker ga-1ptv4jey may be stale).

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.10vZ3qAw --base 67a249fe722773401d1a4b179dc57d1fca739202 --bead-json /var/tmp/gc-heavy-gate/runs/ga-3j71607x.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-3j71607x.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-3j71607x.c3/evidence; detached through gate-detached-run.sh.
test_command_record: /var/tmp/gc-heavy-gate/runs/ga-3j71607x.c3/cmd.argv; /var/tmp/gc-heavy-gate/runs/ga-3j71607x.c3/cmd.cwd
test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-only owned test)
diff_tests_executed:
```text
TestDefaultScopeDoltDatabaseIgnoresMalformedMintedID PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-cd6930bb0d0da8646500.log)
  TestDefaultScopeDoltDatabaseReadsWellFormedMintedID PASS (integration-packages-568812e4d525bdd1f974.log, unit-5a9df316125cd0aeff2e.log)
  TestDefaultScopeDoltDatabaseWithoutMintedIDStaysHQ PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-abd97d2cb9b450225d57.log)
  TestFinalizeInitDoesNotMintForCityWithBeadsIdentity PASS (integration-packages-bc482d2ae768251ad47f.log, unit-23e7d9fc763496dd8095.log)
  TestFinalizeInitMintsCityDoltDatabaseIDForFreshCity PASS (integration-packages-cb110414c557c0928e82.log, unit-f679cd2551fcc64525aa.log)
  TestMintCityDoltDatabaseIDConcurrentMintsConverge PASS (integration-packages-18745ddf7d62465654f5.log, unit-2bde55fab377f50b4739.log)
  TestMintCityDoltDatabaseIDDiffersAcrossCities PASS (integration-packages-75af79934639abaae69c.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestMintCityDoltDatabaseIDGivesFreshCityStableNonHQDefault PASS (integration-packages-074fc6c34a1fb2577127.log, unit-752a0bf25b15b465517a.log)
  TestMintCityDoltDatabaseIDSkipsCityWithPersistedBeadsIdentity PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-f93a0ca96ccc61d0cae9.log)
  TestMintedCityIDLeavesRigDefaultsUnchanged PASS (integration-packages-509ef0a6cd81866833cc.log, unit-088cc38d26d094729229.log)
  TestNormalizeCanonicalBdScopeFilesForInitStampsMintedCityDatabase PASS (integration-packages-75f7330b9b673df65e4f.log, unit-10cc7795c0ec199a5530.log)
  TestReadCityDoltDatabaseIDWarnsOnMalformedFile PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-4d20b3d28497f844aa39.log)
  TestStampedDoltDatabaseOutranksMintedCityDefault PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-912ab643330b35bd0b6b.log)
  TestTeardownPartialRigGuardsLegacyHQForEveryCity PASS (integration-packages-bc482d2ae768251ad47f.log, unit-637c74c578a2b17fc654.log)
  TestDefaultWorkDirExportExcludesDenyControllerState PASS (unit-6166f294572d84cac606.log)
```
diff_owned_evidence: /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/diff-owned-explain.txt
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-3j71607x.c3/evidence/remote/logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-3j71607x.c3/evidence/execution.json
test_exec_bep: /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/remote-phase-proof.json; 558 terminal remote results; zero cached flags or retries, all starts inside their phase windows.
farm_test_seconds: 14064.839
admission: /var/tmp/gc-heavy-gate/runs/ga-3j71607x.c3/evidence/remote/admission.json
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none
skip_inventory: 676 events, 321 source sites UNCHANGED, no missing site; /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/skip-inventory-audit.json.
skip_justification: 676 matched the pinned base under their actual target/profile or native-floor command; zero new, reason-changed or unjudged. /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/skip-comparison-proof.json.
not_owned_skip_evidence: individual reasons, source sites and base COMPARE rows at /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/skip-sites.txt and /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/skip-comparison-proof.json; all actual skips controlled, including both packages with shared test hunks.
owned_topup: []; none required, all15 owned tests passed in the unit phase.
floor_topup: all 16 native steps exit0; ICU74 provenance OK; rootless Podman ping passed; no container image pin found in retained source audit.
latency_leg: remote lane measured and PASS.
failure_attribution: none
waiver_ref: none

Observed native-floor load:
load_threshold: 15
load_waited_seconds: 240
load_wait_timed_out: 0
run_start_load: 14.47
run_max_load: 14.47
run_mean_load: 13.67
run_readings: 7
wait_first_load: 24.39
wait_max_load: 24.39
wait_mean_load: 18.91
wait_readings: 9
read_errors: 0

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.10vZ3qAw 67a249fe722773401d1a4b179dc57d1fca739202 63a76151695aad8893fb657d97db894c72364049 fork
workflow_blob: fbfaf408ae3231abc3cf786065b880f3e49fed47
6 LEAF jobs need a status; the rest are rolled up through their needs.

| Required leaf job | Account | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/ci-required/runner-policy-execution.json; /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/ci-required/runner-policy-evidence.txt |
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.10vZ3qAw 67a249fe722773401d1a4b179dc57d1fca739202 63a76151695aad8893fb657d97db894c72364049 fork; exit0; /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/ci-required/windows-lane-execution.json; /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/ci-required/windows-lane-evidence.txt |
| windows-lane-test | DEFERRED-TO-PR-CI (non-linux-runner) | runner_windows from runner-policy; Windows/amd64 CGO0 native test/selector closure checked; reach=["internal/citylayout/export.go"]; default/integration vet at windows-vet.json when reached; /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/ci-required/windows-reach.json |

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
windows_reach: /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW/ci-required/windows-reach.json; actual Windows test roots checked; Windows vet evidence at windows-vet.json when reached.

This PASS authorizes opening the PR. Merge requires CI / required green on the exact PR head and every deferred job successful or legitimately path-filtered. MPR owns the merge, via mayor.
All detailed evidence is retained under /var/tmp/gc-deploy-ga-3j71607x.oZt1aDJW and /var/tmp/gc-heavy-gate/runs/ga-3j71607x.c3; no reviewer result substituted for this gate.
Publication eligibility is checked by gate-publish.sh; identity, ownership and beads guards remain mandatory.

Lane isolation evidence:
GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.10vZ3qAw head=c752809dd59c tree=ba07e29219ac dir=/var/tmp/gc-fresh-tree.ePVKJh modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.10vZ3qAw,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=67a249fe722773401d1a4b179dc57d1fca739202 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.ePVKJh
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.10vZ3qAw head=c752809dd59c tree=ba07e29219ac dir=/var/tmp/gc-fresh-tree.jFKIVs modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.10vZ3qAw,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=67a249fe722773401d1a4b179dc57d1fca739202 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.jFKIVs
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.10vZ3qAw head=c752809dd59c tree=ba07e29219ac dir=/var/tmp/gc-fresh-tree.6yAePk modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.10vZ3qAw,bazel-out,bazel-testlogs

ICU74 provenance:
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a02, head rbe-a07)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestIsGoTestExecutableRecognizesThisBinaryWhateverItIsCalled (base 1c85ffad-4906-4036-86ec-b673b0c8edd9 and 441976405, head 98514a28-1c56-4a03-9505-d16aa4b9cf5d and 2208054028)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestProxyProcessReapRegistryMatchesAnEquivalentSpelling (base 3306305771, head 3578176701)
test_bd: GASCITY_TEST_BD version=v1.3.4 bin=/home/jaword/.local/bd-versions/v1.3.4/bd reports='bd version 1.3.4 (7ef2fd05e: HEAD@7ef2fd05eb0c)' ref_check=match:7ef2fd05e origin=preexisting pin_source=/var/tmp/gc-merge-validate.10vZ3qAw/deps.env displaces='bd version 1.3.2 (9b65b9e19)'
red_regression_evidence: reviewer ga-5axdhw61 independently reproduced four of eight legacy-hq guard subcases failing with the guard removed; all eight pass in this gate. Historical RED evidence is not credited as this run full-suite evidence.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-3j71607x.c3/evidence
