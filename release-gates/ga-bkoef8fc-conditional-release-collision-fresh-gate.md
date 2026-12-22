**Verdict:** **PASS**

# Conditional-release collision fixture — ga-bkoef8fc

Evaluated 2026-12-19T06:00:21.747574+00:00. Review ga-58diemfe; build/investigation ga-0kh3gvgy; designated fix for tracker ga-5wi30ie.

- reviewed source: `6da58d7b4f9e6dbcad16804bb7ed65d630ad7523` (Git-resolved; provenance `fix/conditional-release-collision-isolated-scope`, never a push target).
- deploy_mode: remote; base `origin/main`; pinned gate base `1055bee28683450e3108105c04cba1de299ea66c`.
- merge_state: clean (origin/main@1055bee28683450e3108105c04cba1de299ea66c; files: none).
- gate_base_kind: current-tip; canonical merge `ec923512aead609e6f6d09b9e1961c11062d7916`; tree `4cc070d7fec05562bde05bcd770acf40322e0030`.
- merge_validation: clean merged tree built and tested here; MPR owns merge-time validation if main moves. No rebase.
- evidence_root: `/var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije`; original raw logs/XML/BEP and audit receipts retained.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-58diemfe approves this exact source; no carryover or reviewer-added commit. `criterion1-proof.json`. |
| 2 | Acceptance | PASS — collision leg uses a fresh store with a single held bead; assertions and strict unprovable path are byte-identical after receiver normalization. Owned parent and all six subtests PASS; adjacent deferred-row contract PASS. `acceptance-source-proof.json`, `collision-subtest-proof.json`. |
| 3 | Full CI-equivalent tests | PASS — five fresh remote phases, all owed split-strict work, native floor, named/package-bound proof, skip audit and six-leaf CI accounting below. No waiver or ordinary test-failure attribution. |
| 4 | High findings | PASS — zero unresolved HIGH findings; review reports no style/security/spec blockers. |
| 5 | Clean branch | PASS — canonical tree verified clean; publication enforces exact source plus one gate-record commit on the mechanically derived branch, followed by clean-worktree and remote-head verification. `source-clean-proof.json`. |
| 6 | Merge/build | PASS — clean canonical merge; remote `bazel build --config=remote-exec --noremote_local_fallback //...` build/nogo completed0. `c6-output.txt`. |
| 7 | Single theme | PASS — only `internal/beads/bdstore_conditional_release_integration_test.go` changes, one contract fixture repair. Ancestry scope/citation guard passed for this deploy, its build, review and tracker; no internal-doc or unrelated commit. |

## Acceptance and source

The shared fixture could make a shortened held-bead ID ambiguous with a prior task or wisp, preventing the strict collision leg from exercising its intended adapter refusal. The leg now calls the existing `newConditionalIntegrationBdStore(t)` and uses that isolated receiver for every operation. The helper, assertions, strict failure path, neighboring legs and production code are unchanged. The canonical full gate independently reverified GREEN; the investigator's deterministic forced-ID RED/GREEN and review's stress runs remain input evidence, not this gate's test counts.

- `acceptance-source-proof.json`: one changed path; isolated-store initialization; all existing leg assertions/strict exit byte-identical after receiver normalization; fixture helper unchanged.
- Ownership explain: every hunk lies inside `TestBdStoreReleaseIfCurrentAgainstRealBd`; no shared/helper hunks. All six contract subtests have actual PASS without FAIL/SKIP. Adjacent `TestBdStoreLiveScopedListAndConditionalReleaseSkipDeferredRows` is an existing package-bound guard.
- Complexity: pinned base and merge checks exit2/2, no-worse offender rows (294 at base); pinned complexity-diff prints no threshold changes. Baseline file untouched. Zero-growth clause(ii), no waiver or new attribution.
- PR instruction carried: Refs tracker ga-5wi30ie and actual nightly run 50216536020; no GitHub issue and no invented Closes line. Prepared body SHA256 `84593dbf1a921ba7d60d9b5a17c88052ee9090a038836b167b29ce78c96bd6cd`; full primary body readback is mandatory before clearance/handoff. No PR ping is required unless fresh metadata supplies one.

## Criterion 3 evidence

- format_lane: PASS — run-pinned-lint.sh -- make fmt-check; `fast-format.txt`.
- policy_lane: PASS — make lint with remote nogo flags; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks; `fast-policy.txt` and exact script.
- drift_lane: PASS — BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code; `fast-drift.txt`.
- Fast lanes precede runtime/suite and run in separate fresh views via gate-base.sh run pinned to `1055bee28683450e3108105c04cba1de299ea66c`. Mandatory ancestry guard PASS; `ancestry-scope.txt`.
- ci_lane_run: n/a (no CI-config change).
- platform_lane_log: n/a (no Windows-only diff-owned test).
- test_cmd: `/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.jcw7wq37 --base 1055bee28683450e3108105c04cba1de299ea66c --bead-json /var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/bead-c3.json --owned /var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/owned.tsv --run-dir /var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/c3/evidence`. Official chain: full unit make -k check, acceptance, integration-packages, full integration minus separately judged latency, then clear-probe latency.
- test_cmd_scope: full-suite; test_exec_mode: remote-exec; criterion3_valid: true; raw exit_code: 0.
- test_counts: 167788 PASS / 0 FAIL / 630 SKIP (ordinary top-level result observations, with native floor logs copied identically and counted once).
- test_exec_bep: unit=452 remote / cache0 / retry0 / in-window; acceptance=26 remote / cache0 / retry0 / in-window; integration-packages=98 remote / cache0 / retry0 / in-window; integration-full=17 remote / cache0 / retry0 / in-window; integration-latency=1 remote / cache0 / retry0 / in-window. Independent `terminal-audit.json` checks the declared execution strategy, no cached test results, attempt1 and all phase start windows. Local evidence credits no abandoned farm result.
- retained_artifact_integrity: 1188 ordinary raw log/XML SHA256 checks plus 60 strict checks; no mismatch. Official readable Go-wrapper logs match original bytes; floor copies match and count once.
- test_log_dir: `/var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/c3/evidence/remote/logs`. Official lane-aware reader and independent package-bound manifest checks PASS; external lane none.
- rbe_state: `{"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}`.
- fallback_reason: none; admission: `{"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 47.27486801147461, "waited_seconds": 0.001}`; farm_test_seconds: 15425.25.
- skip_inventory: ordinary remote inventory plus strict/floor inventories, literal printed reasons and ownership-site outputs retained under evidence_root.
- owned_topup: `[]`.
- floor_topup: complete, 14/14 exit0; log dir `/var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/c3/evidence/remote/floor-logs`; official beadstest, Darwin compile, runner self-tests and environment-absence top-ups.
- latency_leg: measured; attempt1, probe clear; peak load1 43.82 / threshold 50, over-threshold 0; both latency-budget tests PASS.
- heavy_mode: none (official classifier); no hand-picked gate narrowing. Delta decision and complete plan retained in execution.json.
- load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 12.72; run_max_load: 15.15; run_mean_load: 14.06; run_readings: 8 (native floor).
- failure_attribution: none; waiver_ref: none.

Diff-owned test executed:

- `TestBdStoreReleaseIfCurrentAgainstRealBd`: PASS, package `internal/beads`.

6 contract subtests executed:

- `TestBdStoreReleaseIfCurrentAgainstRealBd/a_wrong_assignee_writes_nothing_and_is_not_an_error`: PASS.
- `TestBdStoreReleaseIfCurrentAgainstRealBd/the_matching_assignee_releases`: PASS.
- `TestBdStoreReleaseIfCurrentAgainstRealBd/a_second_release_is_a_no-op,_not_an_error`: PASS.
- `TestBdStoreReleaseIfCurrentAgainstRealBd/an_ephemeral_bead_releases_too`: PASS.
- `TestBdStoreReleaseIfCurrentAgainstRealBd/an_unresolvable_id_is_not_held`: PASS.
- `TestBdStoreReleaseIfCurrentAgainstRealBd/a_non-exact_id_refuses_instead_of_releasing_a_different_bead`: PASS.

Adjacent deferred-row guard PASS: `acceptance-package-proof.json` (one parent and its subtests, no FAIL/SKIP).

Split-strict is separate from ordinary counts: workflow verdict PASS; 30 fresh remote actions, cache0/retry0/in-window; raw 21097 PASS / 385 FAIL / 155 SKIP. Each raw failure belongs to its owning package's unchanged known-failure baseline. This is the workflow's ratchet, not attribution or a waiver. The changed internal/beads contract is independently PASS in its ordinary strict contract target and integration target; it is not a cmd/gc split-strict test.

Skip justification: 320 ordinary and 47 floor skip sites are unchanged; printed reasons and per-file explain/site evidence are retained. Every changed hunk lies in the owned parent, whose six subtests executed successfully; no shared/helper hunk or touched non-owned skip site exists. Consequently no pinned-BASE comparison job is owed (0 completed, 0 owed), and none was invented or run. `skip-audit-summary.json`, ownership explain and site outputs provide the individual accounts.

## CI-required accounting

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.jcw7wq37 1055bee28683450e3108105c04cba1de299ea66c 6da58d7b4f9e6dbcad16804bb7ed65d630ad7523 fork`; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; 6 LEAF jobs.

ci_required_accounting:

- changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.jcw7wq37 1055bee28683450e3108105c04cba1de299ea66c 6da58d7b4f9e6dbcad16804bb7ed65d630ad7523 fork; exit0; /var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/ci-required/closure.json
- runner-policy | LOCAL-PASS | {"canonical_merge": "ec923512aead609e6f6d09b9e1961c11062d7916", "detached_run": "/var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/ci-runner-policy", "exit_code": 0, "head": "6da58d7b4f9e6dbcad16804bb7ed65d630ad7523", "log": "/var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/ci-runner-policy-output.txt", "result": "LOCAL-PASS"}
- windows-lane | LOCAL-PASS | All four own workflow run steps, default job env, including tools/nogo working directory; script /var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/ci-windows-cross.sh; exit0; /var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/ci-windows-cross-output.txt
- pack-gate | LOCAL-PASS | {"canonical_merge": "ec923512aead609e6f6d09b9e1961c11062d7916", "detached_run": "/var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/ci-pack-gate", "exit_code": 0, "log": "/var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/ci-pack-gate-output.txt", "own_steps_file": "/var/tmp/gc-gate-ga-bkoef8fc-regate.eoehpije/ci-pack-own-steps.json", "result": "LOCAL-PASS", "source": "6da58d7b4f9e6dbcad16804bb7ed65d630ad7523"}
- credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'; own Windows test-binary closure retained; native runtime remains deferred.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; own Windows test-binary closure retained; native runtime remains deferred.

- windows_reach: credential-provider-windows=none; windows-lane-test=internal/beads/bdstore_conditional_release_integration_test.go.
- deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner); not_covered: none; host_gaps: none.
- Windows/Darwin LOCAL-PASS proves compilation; native Windows runtime remains deferred. Gate PASS authorizes PR-open. Merge requires CI / required green at the exact PR head and every deferred job success or legitimate own-path-filter skip.

## Publication and operating integrity

Only the complete chosen execution leg supplies counts and named PASS. If the official runner chose a local restart, its abandoned farm results supply no credit and both sets of raw logs remain retained. A local gate keeps the normal pre-push hook; a remote gate qualifies for a suite skip only through gate-publish.sh's own guarded checks. Required pre-build reaper setting/fix was verified before any gc build. No gc install, live city experiment, controller replacement or merge was performed. Long work used detached official services and original evidence files. Publish only mechanically derived deploy/ga-bkoef8fc-gate at exact reviewed source plus this record; official guarded push verifies ancestry/source/record fit. Clear only the primary-verified exact current PR head in the BASE repo, then send a recipient/subject/full-body peek-verified MERGE-REQUEST to mayor for MPR. The fix tracker stays open until the fix actually lands.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-bkoef8fc.c3/evidence
