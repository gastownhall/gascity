# Kubernetes private-stdin delivery release gate

**Verdict:** **PASS**

- Deploy: ga-4bu6kjuw; build: ga-cb5qmy9t; review: ga-azx7oa6d (round 2 PASS).
- Evaluated: 2026-11-29T09:06:21.434106+00:00
- Reviewed source: `a3675d2c60beb97a945cfe1f404988d99fa0997b`; pinned base: `origin/main@13d0b1e1e50cd281235358ff9c5b88a8b311e063`.
- Validated merge: `08212bbdffb79038f7371dd9ca164a0ace454129`; tree: `e046b1a4efd321497d654eb3393a8534ab9499f6`.
- `merge_state: clean (origin/main@13d0b1e1e50c)`; `gate_base_kind: current-tip`.
- `merge_validation: clean merge tested; MPR checks merge-time state and exact-head CI`.
- Preflight: no PR associated with reviewed source; source unchanged, no rebase.
- Evidence: `/var/tmp/gc-gate-ga-4bu6kjuw-9rikwf5_`; suite: `/var/tmp/gc-heavy-gate/runs/ga-4bu6kjuw.c3/evidence`; retained logs are not deleted.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-azx7oa6d round 2 passes the exact reviewed source; no carryover or reviewer-added commit. |
| 2 | Acceptance | PASS | Code inspection and all 15 owned package/test pairs below; live builder proof and architect-amended GetMeta contract are distinguished below. |
| 3 | Tests, policy, drift and CI accounting | PASS | Five fresh remote phases, native floor, by-name verification and pinned-base skip comparisons; all six CI leaves accounted below. |
| 4 | No open high findings | PASS | Review records no blocker or major. Advisory importer hardening is tracked in ga-9psba9er; contract/test-double correction in ga-0mlx4gtu and ga-7taf853r. |
| 5 | Clean final branch | PASS | Merge scratch clean. Final isolated deploy branch contains unchanged reviewed source plus this record; checked clean after its commit. |
| 6 | Build and merge state | PASS | Clean pinned merge built by Bazel with remote execution and no local fallback; nogo passed. c6-result.txt and fast-result.txt. Scratch commit made with hooks off. |
| 7 | Single feature theme | PASS | Five source commits implement and prove Kubernetes private-stdin delivery. Requirements, census and one integration action support that feature. |

## Acceptance evidence

| Contract | Independent code/test check |
|---|---|
| Private values absent from Pod and exec argv | podEnvIsPrivate and buildPodEnvWithSecretEnv split forwarded values; whole-Pod serialization, whole-Start argv inventory and minted/controller-token chain tests PASS. |
| Delivery, permissions and startup failure | Fixed delivery argv reads stdin under umask 077, mkdir refuses pre-existing paths; openLaunchGate delivers before releasing staged/prebaked launch; Start removes the pod on delivery error. Named tests PASS. |
| Ordering, precedence and byte preservation | entrypointStages imports after the gate and before workdir/pre_start; su reads as the dynamic user. Existing names, including empty values, win; LF-only base64 payload round-trips shell metacharacters and newlines. Emitted-shell tests PASS. |
| In-pod exec consumers | bd init and session setup receive private values through their own exec stdin; other exec calls receive none. Whole-call inventory and shell round-trip tests PASS. |
| Kept Pod inputs | Exact-name ledger/host-context/account table and adapter remaps remain Pod entries; LINUX_USERNAME look-alikes remain private. Remapping and four username-boundary tests PASS. |
| Interface and scope | No new runtime method, RBAC, Secret object, config field or dependency. RUNTIME-CONTRACT-025 names the tests; docs sync passed. |
| Integration action budget | 88 fresh TestRunner results across 39 targets; k8s_test unsharded, 3.9 seconds, below the ruling's 30-second reopen trigger. Pin 87 to 88 authorized by ga-4m1rvhog. TestIntegrationPackagesFitsTheJobsBudget, TestIntegrationPackagesJobsBudgetException and TestBazelLaneEffectiveJobs all PASS by name (budget-tests-by-name.json). Jobs/shards unchanged. |
| Complexity | Base and merge complexity-check both exit 2; the only changed offender rows improve: Start 30 to 29, buildPod 23 to 22. Pinned complexity-diff lists only those improvements. Zero-growth rule (ii); baseline untouched. Full outputs: complexity-base.txt and complexity-merge.txt; comparison: complexity-verified.json. |

The builder's default-user kind proof is live-evidence-round2.md in the city artifact directory for ga-cb5qmy9t. It records zero token/credential occurrences in Pod JSON, equal minted/tmux-global/agent token hashes, in-pod claim/close, and delivery-failure pod deletion. The final source differs only by comments/contract prose. This gate read and checked that evidence against source; it did not rerun kind. Dynamic-user behavior is proven with shell doubles only. Forced-failure leg 4b could not inspect a removed pane; its no-launch conclusion rests on provider_error, gate ordering and pod lifetime.

Architect ruling ga-0mlx4gtu amends I4 and the live acceptance to tmux global-environment readback. GetMeta reads only the session environment and returns empty for delivered values at base and head; respawn inherits them. The inaccurate sentence in RUNTIME-CONTRACT-025 is disclosed in the PR for MPR's optional fix-merge; F1 ga-7taf853r carries the test double and sentence if needed, F2 ga-aqdbrcle owns fence enforcement. None blocks this slice. No source edit or new enforcement claim is made here.

## Test execution

`test_cmd_scope: full-suite`; `test_exec_mode: remote-exec`; `heavy_mode: none`; `waiver_ref: none`; `failure_attribution: none`.

`test_cmd`: gate-detached-run.sh -> gate-criterion3.sh --repo <pinned-merge> --base 13d0b1e1e50cd281235358ff9c5b88a8b311e063 --bead-json bead.json --owned owned.tsv --run-dir /var/tmp/gc-heavy-gate/runs/ga-4bu6kjuw.c3/evidence. Exact launch argv retained in cmd.argv; execution.json is the canonical record.

All remote phases require --nocache_test_results, --noremote_local_fallback, remote strategy, first attempt, execution inside the phase window and terminal verdicts. No cache-credited test result is accepted.

| Phase | Fresh remote results | Cached/retry/other | Window |
|---|---:|---|---|
| unit | 427 | 0/0/0 | PASS |
| acceptance | 25 | 0/0/0 | PASS |
| integration-packages | 88 | 0/0/0 | PASS |
| integration-full | 15 | 0/0/0 | PASS |
| integration-latency | 1 | 0/0/0 | PASS |

- `test_counts: {"FAIL": 0, "PASS": 160240, "SKIP": 618}` (terminal-event aggregate; repeated phases are not distinct-test counts).
- `test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-4bu6kjuw.c3/evidence/remote/logs`; gate-test-evidence.py reads it. Native floor logs: remote/floor-logs/.
- `farm_test_seconds: 16088.794`; `admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 43.05646514892578, "waited_seconds": 0.001}`.
- `rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}`; `fallback_reason: none`.
- `owned_topup`: [].
- `floor_topup`: complete, exit 0; local beadstest, Darwin compile, runner self-tests and environment-absence top-ups retained in execution.json.
- `latency_leg`: own clear-probe lane; both named latency tests PASS. Loaded whole-suite verdicts are excluded.
- `delta_gate`: shadow, full decision, not-gate-pr; no narrowed evidence used.
- `load_threshold: 15` (native floor).
- `load_waited_seconds: 300` (native floor).
- `load_wait_timed_out: 0` (native floor).
- `run_start_load: 14.62` (native floor).
- `run_max_load: 17.71` (native floor).
- `run_mean_load: 15.78` (native floor).
- `run_readings: 7` (native floor).
- `wait_first_load: 19.65` (native floor).
- `wait_max_load: 19.65` (native floor).
- `wait_mean_load: 16.98` (native floor).
- `wait_readings: 11` (native floor).
- ICU74 check: verdict OK, all three recorded sonames verified (icu74.txt).
- `policy_lane`: separate fresh views, gate-base.sh run -> run-pinned-lint.sh -> make lint and make fmt-check, exit 0; all eight changed Go files independently gofmt-clean.
- `drift_lane`: make bazel-sync then git diff --exit-code, exit 0 in its own fresh view.
- `make check`: exit 0 in a separate pinned fresh view (quality-make-check.txt); C3 above supplies independently fresh suite evidence.
- `ci_lane_run: n/a (no workflow/job/matrix/timeout change)`; the existing integration lane ran the added k8s action and budget tests.
- make check-hooks verifies .githooks; pre-commit runs for the gate-record commit. API/dashboard-specific manual preview n/a: source changes no API, OpenAPI or dashboard production path.

## Diff-owned tests

`diff_tests_executed`: 15 package/name pairs; all parents and children PASS, zero owned FAIL/SKIP. Package-specific log mapping retained in owned-by-package-final.json.

| Package | Test | Result |
|---|---|---|
| cmd/gc | TestControllerLeaseTokensNeverReachPod | PASS |
| internal/runtime/k8s | TestBuildPodEnvRemapsVars | PASS |
| internal/runtime/k8s | TestBuildPodKeepsArgvUnsafeEnvOutOfPodSpec | PASS |
| internal/runtime/k8s | TestControllerLeaseTokensNeverReachPod | PASS |
| internal/runtime/k8s | TestEmptyLinuxUsernamePreservesImageUserLaunch | PASS |
| internal/runtime/k8s | TestExecdCommandsSeePrivateEnvOnlyWhereTheyNeedIt | PASS |
| internal/runtime/k8s | TestLinuxUsernameAppearsOnlyAtDocumentedPodSites | PASS |
| internal/runtime/k8s | TestLinuxUsernameStaysInPodSpecAndOutOfPrivatePayloads | PASS |
| internal/runtime/k8s | TestPrivateEnvEmptySetPreservesStartup | PASS |
| internal/runtime/k8s | TestPrivateEnvExecConsumersRoundTripAndLeaveNoFile | PASS |
| internal/runtime/k8s | TestPrivateEnvIsReadBeforePreStartAndAfterTheGate | PASS |
| internal/runtime/k8s | TestPrivateEnvLauncherSemantics | PASS |
| internal/runtime/k8s | TestPrivateEnvTokenReadbackAndRespawn | PASS |
| internal/runtime/k8s | TestStartDeliversPrivateEnvOverStdinNeverArgv | PASS |
| internal/runtime/k8s | TestStartFailsClosedWhenPrivateEnvCannotBeDelivered | PASS |

## Skip justification

Complete inventories, reasons and source-site proofs are retained in execution.json, skip-proof/sites.txt, skip-proof/compare-*.txt, native-skip-proof/sites.txt and native-skip-proof/compare.txt. Every touched-package skip site is UNCHANGED, line_in_hunk=no; same-command pinned-base runs reproduce the skip multisets with no new or changed reason. Unrelated deliberate opt-ins, platform/provider capabilities and unavailable runner facilities are inventoried; environment-absence coverage is supplied by the canonical native floor where possible. None of these skips is owned by this diff.

SHARED-HUNKS: controllerLeaseSentinels4b in cmd/gc/private_env_chain_test.go serves only the newly owned chain test; helpers/types in the two new k8s test files serve their owned tests; scripts budget constants/table add the one authorized action and change no skip predicate. No init or TestMain is changed. Pinned-base comparisons additionally verify any skips in these touched packages. Production k8s transport code does not change the external environment/platform conditions used by unrelated skipped tests.

## Required CI accounting

`ci_required_closure`: ci_required_triggers.py <merge> 13d0b1e1e50cd281235358ff9c5b88a8b311e063 a3675d2c60beb97a945cfe1f404988d99fa0997b fork; workflow blob `fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612`; **6 LEAF jobs need a status**. Full filter/job rows: `/var/tmp/gc-heavy-gate/runs/ga-4bu6kjuw.ci-required/closure.txt`.

`ci_required_accounting` (logs under `/var/tmp/gc-heavy-gate/runs/ga-4bu6kjuw.ci-required`):

- changes | LOCAL-PASS | closure tool exit 0, closure.txt.
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained-file> python3 .github/workflows/scripts/runner_policy.py, exit 0; runner-policy.log/.out.
- windows-lane | LOCAL-PASS | exact four CI run steps, exit 0; windows-lane-result.txt. Windows/Darwin compilation only, no OS test execution claimed.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | separate GOOS=windows test-import closure of .github/windows-lane/test.txt computed successfully; native-windows-reach.json lists zero changed inputs.
- credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'.
- pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'.

`windows_reach: none` for the separate windows-lane-test package closure (exit 0). Credential-provider-windows is NOT-TRIGGERED, so its deferral/reach rule does not apply.

`deferred_to_pr_ci: windows-lane-test (non-linux-runner)`; `not_covered: none`; `host_gaps: none`.

PASS authorizes PR-open. Merge requires CI / required and the deferred native Windows job green on the exact PR head. MPR owns the merge and PR-CI watch. A changed head needs review and a new gate; clearance is never carried to it.

## Comparison normalization

COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a08)

Native pinned-base skip comparison: all 36 skip events pre-existing, no new or changed reason. Its bounded wait and run measurements (separate from the canonical floor above):

`LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=18.83 run_max_load=20.50 run_mean_load=20.09 run_readings=3 wait_first_load=18.22 wait_max_load=19.25 wait_mean_load=17.75 wait_readings=21 read_errors=0`

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-4bu6kjuw.c3/evidence
