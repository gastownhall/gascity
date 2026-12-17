# Release gate: Dolt test leak guard namespace visibility

**Verdict:** **PASS**

bead: ga-4fzsspex
build_bead: ga-q50404
review_bead: ga-c2bqrcga
reviewed_commit: ae18a082e57683cacafa81be9d318829c55d4ab9
deploy_source: ae18a082e57683cacafa81be9d318829c55d4ab9
deploy_mode: remote
push_remote: fork
base_ref: origin/main
gate_base: 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc
gate_base_kind: current-tip
merge_state: clean (origin/main@7d17f8fcd8608370ce60c53e417b0e1dd7450dbc)
merge_tree: 553d333e0a8c7618fc0012f879cf7c2aaac0203a
merge_validation: merged tree built and tested at the pin; live main rules include the SQUASH/ALLGREEN merge queue. MPR owns merge; current-head CI and deferred Windows execution must succeed.
evidence_root: /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-4fzsspex.c3/evidence/remote/logs
evaluated_utc: 2026-12-04T21:56:06.948420+00:00

Policy source: the supplied release-gate-criteria protocol, TESTING.md, Makefile and the merged CI workflows. docs/PROJECT_MANIFEST.md is absent in this checkout. Gate execution used the immutable base above. No source rebase, rewrite, carryover or waiver.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-c2bqrcga: verdict pass names the exact reviewed commit. No reviewer-added-test/carryover substitution. |
| 2 | Acceptance criteria | PASS | All 14 owned roots and six owned subtests verified by name. Six real namespace cases PASS, zero native owned SKIPs. Pre-fix behavioral control fails the four required predicates and the two missing path guards. Plain fake-server launcher and repository census pass; no ledger/baseline changes. |
| 3 | Full CI-equivalent tests and required lanes | PASS | Five forced remote phases, required split-strict 30 shards, all 14 native floor jobs, by-name coverage, skip proofs and all six ci-required leaf accounts below. Additional trusted-base storeclass policy passes. |
| 4 | Unresolved HIGH review findings | PASS | 0; reviewer style/security/spec findings checked against this source. |
| 5 | Clean final branch | PASS | Validation trees have no tracked/untracked changes. The gate file is the only publication artifact; commit/publish guards require a clean index/worktree and reviewed source present before push. |
| 6 | Merge state and build/vet | PASS | Clean merged tree; bazel build --config=remote-exec --noremote_local_fallback //... succeeds for all 1511 targets including nogo/vet. Hooks disabled only for scratch merge creation. |
| 7 | Single feature theme | PASS | Two source commits cite ga-q50404; four cmd/gc test/BUILD paths implement namespace-aware Dolt test leak classification and its regressions. |

## Build, policy and drift

criterion_6_build: bazel build --config=remote-exec --noremote_local_fallback //...; exit 0; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/c6/units/gate.w1.stderr.log
policy_lane: PASS: fresh-tree-run.sh -> gate-base.sh run -> isolated-test-run.sh -> /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/policy.sh; make lint with remote nogo, //:go_format_test, check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary. Exit 0; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/fastlane/units/
drift_lane: PASS: separate fresh view; make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback" then git diff --exit-code. Exit 0; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/drift.sh and fastlane/units/. Found from bazel.yml BUILD-drift step.
fast_lane_order: The policy/lint/format/guard and generated-file drift lanes passed before C3. The additional live-required storeclass baseline/growth policy was discovered during final required-check verification and completed afterward on the same immutable merged tree, with no source changes.
additional_storeclass_policy: PASS: /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/ci-required/storeclass-policy.sh; trusted generator built from 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc; strict no-raise baseline census plus -growth-since 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc -base-tip 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc -gate-only. Exact unapproved branch of storeclass-baseline.yml; no PR API response or label invented. Exit 0; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/ci-required/storeclass-policy-raw.txt
known_red_precheck: proceed nothing-known-red; check-routed-test-rows green on merge; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/known-red-precheck.txt
ci_lane_run: n/a (no CI job/matrix/timeout/required-list change)
platform_lane_log: n/a (no Windows-tagged owned test)

## Full-suite execution

test_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-4fzsspex.c3 --key 8408a5461097b9facad15b36321d917f5640fbbc -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-4fzsspex GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.8z__3wv_ --base 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc --bead-json /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-4fzsspex.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-4fzsspex.c3/evidence
test_cmd_scope: full-suite
test_counts: 162763 PASS, 0 FAIL, 624 SKIP (raw top-level result lines over 572 retained logs; repeated jobs counted, subtests excluded)
diff_tests_executed: all 14 roots PASS; all six owned subtests PASS; /var/tmp/gc-heavy-gate/runs/ga-4fzsspex.c3/evidence/remote/by-name.txt and /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/owned-subtest-verdicts.json
test_exec_mode: remote-exec
test_exec_bep: /var/tmp/gc-heavy-gate/runs/ga-4fzsspex.c3/evidence/remote/*.evidence.json
fallback_reason: none
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 54.137840270996094, "waited_seconds": 0.001}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
farm_test_seconds: 14958.42
heavy_mode: none
delta_gate: shadow; decision full; reason not-gate-pr; no phases narrowed
owned_topup: []; equipped repairs are in the mandatory floor
floor_topup: complete; 14/14 steps exit 0; remote slot released before floor; /var/tmp/gc-heavy-gate/runs/ga-4fzsspex.c3/evidence/remote/floor-topup.json
latency_leg: measured: both budget tests PASS; first attempt, probe clear, waited 0s; 8 readings, max load1 24.49 below threshold50
coverage_check: full canonical five-phase scope, by-name ownership and required split-strict verified; no manual test list stands in for suite
waiver_ref: none
failure_attribution: none; no failed source test or policy check

| Phase | Remote results | Cached/local/retried | Window |
|---|---:|---|---|
| unit | 429 | 0 / 0 / 0 | PASS |
| acceptance | 25 | 0 / 0 / 0 | PASS |
| integration-packages | 87 | 0 / 0 / 0 | PASS |
| integration-full | 16 | 0 / 0 / 0 | PASS |
| integration-latency | 1 | 0 / 0 / 0 | PASS |
| split-strict | 30 shards / 2 targets | 0 / 0 / 0 | PASS |

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 10.85
run_max_load: 14.45
run_mean_load: 13.8
run_readings: 7
wait_first_load: 10.85
wait_max_load: 10.85
wait_mean_load: 10.85
wait_readings: 1

## Scoped cmd/gc execution and acceptance

One-time containment approval: ga-44eop8dj, mayor mail gcg-23992321, retained at /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/approval-bead.json. Only native ./cmd/gc floor/owned commands use the adapter. All other package commands, phase selection, load gates, skip rules, env scrubbing and pinned bd remain canonical. Supplementary group mapping to 65534 is accepted only for cmd/gc.

method_manifest: /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/containment-method-manifest.json
method_checks: /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/adapter-checks.json
compile_and_run_argv: /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/cmd-gc-contained.mzfk1nxq/execution.json
native_log: /var/tmp/gc-heavy-gate/runs/ga-4fzsspex.c3/evidence/remote/floor-logs/floor-0.log
selected_native_verdicts: /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/contained-selected-verdicts.json
namespace_proof: {"TMPDIR": "/var/tmp/gc-floor-tmp.55ztx4o_", "gid": 1000, "groups": [65534, 65534, 65534, 1000], "loadavg": [21.50244140625, 14.39599609375, 17.14697265625], "pid": 2, "pid_namespace": "pid:[4026534582]", "tmp_filesystems": ["tmpfs", "tmpfs"], "uid": 1000, "user_namespace": "user:[4026534578]", "valid": true, "visible_processes": 2}
native_environment: canonical scrubbed floor env; pinned bd v1.3.4; the floor private /var/tmp/gc-floor-tmp.* TMPDIR preserved; binary retained under evidence root outside private /tmp

The adapter performs go test -c with the canonical integration tags/count/verbosity/run selector, then executes the compiled binary with matching test flags inside bwrap --dev-bind / / --tmpfs /tmp --unshare-pid --proc /proc --die-with-parent, preserving private floor TMPDIR and unsetting GOTMPDIR. Namespace proof precedes exec with the exact wrapper argv. It emits a clearly identified package-association summary from the real binary exit for the canonical native-log reader. No cmd/gc TestMain starts on the host.

Owned roots (all PASS):

- `TestIsStaleCmdGCTestConfigPathKeepsLiveTempDirConfigSeenOnlyInItsOwnMountNamespace` — PASS (equipped contained floor; remote no-bwrap SKIPs retained)
- `TestIsStaleCmdGCTestConfigPathKeepsOwnerRootWhoseSentinelIsHeldInAnotherPIDNamespace` — PASS (equipped contained floor; remote no-bwrap SKIPs retained)
- `TestIsStaleCmdGCTestConfigPathKeepsSentinellessOwnerRootFromAnotherPIDNamespace` — PASS (equipped contained floor; remote no-bwrap SKIPs retained)
- `TestIsStaleCmdGCTestConfigPathReapsAbandonedGoTempDirRoot` — PASS (forced remote suite)
- `TestIsStaleCmdGCTestConfigPathReapsOwnerRootWhoseSentinelIsFree` — PASS (equipped contained floor; remote no-bwrap SKIPs retained)
- `TestIsStaleCmdGCTestConfigPathReapsSentinellessOwnerRootInThisPIDNamespaceOnlyWhenOwnerIsDead` — PASS (equipped contained floor; remote no-bwrap SKIPs retained)
- `TestIsStaleCmdGCTestConfigPathReapsTempDirConfigGoneInItsOwnMountNamespace` — PASS (equipped contained floor; remote no-bwrap SKIPs retained)
- `TestIsStaleCmdGCTestConfigPathSkipsActiveRoot` — PASS (forced remote suite)
- `TestIsStaleCmdGCTestConfigPathSkipsActiveSiblingRoot` — PASS (forced remote suite)
- `TestIsStaleCmdGCTestConfigPathSkipsLegacyUnownedRoot` — PASS (forced remote suite)
- `TestIsStaleCmdGCTestConfigPathSkipsLivePeerOwnerPIDRoot` — PASS (forced remote suite)
- `TestIsStaleCmdGCTestConfigPathUsesCurrentGCTOwnerPID` — PASS (forced remote suite)
- `TestIsStaleCmdGCTestConfigPathUsesShardOwnerPID` — PASS (forced remote suite)
- `TestPathGoneInOwnMountNamespace` — PASS (forced remote suite)

owned_subtests: 4 PathGone cases and 2 owner-alive/dead cases PASS; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/owned-subtest-verdicts.json
negative_control: Expected-negative acceptance check only, separate from C3: ad6983af3025cb6cd9a527ab8a31da006ae1c6ea; all 14 roots selected contained; expected exit1 observed, 9 roots PASS/5 roots FAIL, 0 SKIPs. Four required namespace predicates fail on pre-fix logic; PathGone root fails on relative/exited guards. This is not failure attribution or a substitute for the fresh full suite. /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/red-control-result.json and red-control.log
plain_launcher: TestRegisterRealBDServerStopStopsServerBeforeTempDirCleanup PASS in integration-packages at GC_FAST_UNIT=0; /var/tmp/gc-heavy-gate/runs/ga-4fzsspex.c3/evidence/remote/logs/
resource_census: TestRepositoryLedgerMatchesCensusAndDocumentation PASS; no census/policy/baseline edits; one generalized fake-server exec.Command site retained
implementation_checks: Classifier receives server PID; paths resolved through observable server root view; held sentinel protects, free sentinel permits stale; absent sentinel uses owner PID only in same PID namespace; bounded/unobservable/relative/exited cases protect; Darwin direct-view fallback remains; reap sequence unchanged.

## Skip evidence

Raw inventory: 682 SKIP events including subtests. Twelve events are six new owned cases skipped on two remote lanes lacking bwrap; all six have actual equipped native PASS and no native owned SKIP. They are never called pre-existing. The remaining 670 events have 313 UNCHANGED sites, no hunk overlap and zero unparsed reasons; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/not-owned-skip-evidence.json binds every event to its ownership/line/shared-hunk proof.

All shared/helper hunks are in cmd/gc test inputs. Exact test-binary import closures under default, integration, acceptance_a, acceptance_bd_contract, gascity_native_beads and productmetrics_testhook place these inputs only in cmd/gc binaries among the 41 skipped packages. Those binaries require measured base comparisons: unit gc_test189, integration gc_test68, sim target4 and native36 events all reproduce the identical reason at the pinned base. Other packages cannot reach the changed test helpers.

shared_hunks: SHARED-HUNKS cmd/gc/dolt_leak_guard_mntns_test.go: 1  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that); SHARED-HUNKS cmd/gc/path_helpers_test.go: 16  (a helper, TestMain/init or file-level code changed; a not-owned SKIP in this package is pre-existing ONLY if none of these can reach it: --compare-skips measures that)
import_closures: /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/shared-test-import-closures.json
base_remote_provenance: Independent BASE measurements by this deployer earlier in the same live session at the identical commit/phase/target/selected tests, with fresh current-head comparisons. Only BASE logs reused and hashed; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/base-comparison-reuse.json
native_base_provenance: Fresh BASE compile and contained run, exact same command and env recipe; 36/36 same-reason SKIPs; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/native-skip-comparison.json
wrapper_skip_equivalence: At the same exact base, contained and earlier uncontained measurements executed the identical eight existing root names and yield the same36 SKIPs. No wrapper-induced skip; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/base-wrapper-skip-equivalence.json
comparator_accounting: Remote comparator exit1 is retained because ownership is judged before its --test scope: the six worker-only owned SKIPs per lane are reported too. All 189/68 not-owned rows are pre-existing. The 12 owned rows are resolved by actual floor PASS, as canonical by-name.txt verifies; no raw verdict or log is edited.
raw_reason_corrections: 0; canonical runner record and raw logs unchanged
unresolved_diff_owned_skips: 0

COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a06, head rbe-a13)

## ci-required accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.8z__3wv_ 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc ae18a082e57683cacafa81be9d318829c55d4ab9 fork
ci_workflow_blob: fbfaf408ae3231abc3cf786065b880f3e49fed47
ci_leaf_count: 6 LEAF jobs need a status; the rest are rolled up through their needs.
suite_mode: suite_mode: filtered  (shared filter did not match)

| LEAF job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | own command exit0; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/ci-required/runner-policy-raw-streams.json (EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH=) |
| changes | LOCAL-PASS | tool exit0; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | own command exit0; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/ci-required/windows-lane-raw-streams.json (all four literal workflow run blocks) |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner=blacksmith-4vcpu-windows-2025; windows_reach none under default/integration tag sets for both native root lists; /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/ci-required/windows-native-reach.json; windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR |

windows_reach: none; both Windows native root lists, 7 roots, default/integration closures; credential-provider closure also none (not triggered); /var/tmp/gc-deploy-ga-4fzsspex-approved.vp3i2a4_/ci-required/windows-native-reach.json
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

PASS authorizes PR-open. MPR must require CI / required green on the current PR head and windows-lane-test success, plus every live GitHub required check, before merging. Live main rules and the merge queue were read back in main-rules-live.json. No deployer merge is authorized.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-4fzsspex.c3/evidence
