**Verdict:** **PASS**

# Pool instance work-directory isolation — ga-5mn8bmmg

Evaluated 2026-12-19T03:43:09.386975+00:00. Review ga-1x3uztgf; build ga-7sb29zyn; issue #10100.

- reviewed source: `45b75c3e68d7eb3af1a4b30ae5c9ea7d8a826886` (Git-resolved; provenance `builder/ga-7sb29zyn`, never a push target).
- deploy_mode: remote; base `origin/main`; pinned gate base `658bb494bea7dcbd9ba5af5e59ae5b1014f9c59b`.
- merge_state: clean (origin/main@658bb494bea7dcbd9ba5af5e59ae5b1014f9c59b; files: none).
- gate_base_kind: current-tip; canonical merge `14dee2497c4cdcac34681fbc3f93f1a998876455`; tree `fa1f55d507e69060d3773dec722f70bae024f288`.
- merge_validation: clean merged tree built and tested here; MPR owns merge-time validation if main moves. No rebase.
- evidence_root: `/var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8`. Raw logs/XML/BEP and all audit receipts retained; detailed same-store bead notes carry this record.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-1x3uztgf explicitly approves the exact reviewed source; no carryover or reviewer-added test commit. `criterion1-proof.json`. |
| 2 | Acceptance | PASS — AC1–5 covered by the snapshot/live regressions, eight ownership subcases and 11 unchanged guards; AC6 fresh full integration and native floor passed; AC7 zero growth; AC8 exact PR text prepared below, with primary upload verification required before clearance. |
| 3 | Full CI-equivalent tests | PASS — five fresh farm phases, required split-strict workflow ratchet, 14 native steps, package-bound named proof, complete skip audit and six-leaf accounting. No gate waiver or test-failure attribution. |
| 4 | High findings | PASS — zero unresolved HIGH findings; reviewer security/spec observations are explicitly non-blocking. |
| 5 | Clean branch | PASS — canonical tree is clean; publication must verify the isolated branch contains only reviewed source plus this record and has a clean worktree. `source-clean-proof.json`. |
| 6 | Merge/build | PASS — clean canonical merge; remote `bazel build --config=remote-exec --noremote_local_fallback //...` build/nogo passed. `c6-output.txt`. |
| 7 | Single theme | PASS — three source files in cmd/gc implement and test one concrete-instance ownership repair; no independent feature or internal-doc ancestry. Mandatory ancestry guard passed. |

## Acceptance and publication evidence

- Snapshot and live-store regressions prepare and launch via existing fakes, asserting both prepared and provider-facing concrete directories. Named held task status, assignee and both directory metadata values remain unchanged.
- Ownership control covers snapshot/live × named/session_id/runtime_name/alias, distinct directories, precedence and zero extra snapshot list calls. The guard, concrete-directory repair including symlink handling, trigger precedence, session ID and observability-only controls are unchanged and PASS. Worker boundary guard PASS; no new config, role, interface or live runtime change.
- Required integration-package tier: 41/41 targets; full integration 17/17 fresh remote actions. Original assertion RED/GREEN at `c51cccfae5ecf9939a40c1298d0e3c061530814b` is review input; the fresh gate independently reverified GREEN on this canonical merge.
- Complexity: base and merge checks each exit2 with 294 matching/no-worse offender rows; pinned complexity-diff prints no threshold changes. Baseline file untouched. Scored under zero-growth clause(ii), not waived or newly attributed.
- AC8 prepared body `/var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/pr-body.md` SHA256 `e9b4b1c79b7d78eb2caa017b070322e5689ed9cc9e2a275d568bb1dfb1b32dd2` includes Closes #10100, reported 471/11 incident impact, original pinned baseline, actual gate evidence and explicit fake-backed/no-live-validation distinction. The created PR body must be read back byte-for-byte before reporting PASS/clearance/MERGE-REQUEST; verification is appended to bead notes.

## Criterion 3 evidence

- format_lane: PASS — run-pinned-lint.sh -- make fmt-check; `fast-format.txt`.
- policy_lane: PASS — make lint with remote nogo flags, then make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks; `fast-policy.txt` and exact commands in `fast-policy.sh`.
- drift_lane: PASS — BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync followed by git diff --exit-code; `fast-drift.txt`.
- All fast lanes ran before runtime setup/suite, in separate fresh views through gate-base.sh run pinned to `658bb494bea7dcbd9ba5af5e59ae5b1014f9c59b`. Mandatory ancestry scope/citation check PASS; accepted ids are this deploy, its build, review and root. `pipeline-run/units/gate.w1.stdout.log`.
- ci_lane_run: n/a (no CI-config change among the three source files).
- platform_lane_log: n/a (no Windows-only diff-owned test).
- test_cmd: `/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.w7ng2_kf --base 658bb494bea7dcbd9ba5af5e59ae5b1014f9c59b --bead-json /var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/bead-c3.json --owned /var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/owned.tsv --run-dir /var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/c3/evidence`; the official chain ran full unit `make -k check`, acceptance, integration-packages, integration-full minus latency, then the separate latency lane.
- test_cmd_scope: full-suite; test_exec_mode: remote-exec; criterion3_valid: true; raw exit_code: 0.
- test_counts: 167785 PASS / 0 FAIL / 630 SKIP (ordinary top-level result lines, including the 14 floor logs copied exactly once).
- test_exec_bep: unit=452 remote / cache0 / retry0 / in-window; acceptance=26 remote / cache0 / retry0 / in-window; integration-packages=98 remote / cache0 / retry0 / in-window; integration-full=17 remote / cache0 / retry0 / in-window; integration-latency=1 remote / cache0 / retry0 / in-window; independent `/var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/terminal-audit.json` verifies cache flags false, strategy remote, attempt1 and all phase start windows.
- retained_artifact_integrity: 1188 ordinary raw log/XML SHA256 checks plus 60 strict checks; no mismatches. Readable logs checked against original Go-wrapper bytes; floor copies identical.
- test_log_dir: `/var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/c3/evidence/remote/logs`; kept-log reader `gate-test-evidence-lane.py` and independent per-package manifest binding both passed. External lane: none.
- rbe_state: `{"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}`.
- fallback_reason: none; admission: `{"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 47.714622497558594, "waited_seconds": 0.001}`; farm_test_seconds: 15596.823 (engine record).
- skip_inventory: `/var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/c3/evidence/remote/skip-inventory.json` plus strict/floor inventories and `skip-audit-summary.json`.
- owned_topup: none needed; all three owners found by name and package in ordinary and strict evidence.
- floor_topup: complete, 14/14 exit0; log dir `/var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/c3/evidence/remote/floor-logs`; exact environment-absence top-ups, beadstest, Darwin compile and both runner self-tests.
- latency_leg: measured; attempt 1, clear probe, both budget tests PASS, peak load1 4.95 / threshold 50, over-threshold 0; `latency-leg.json`.
- heavy_mode: none (official classify); no hand-picked narrowing of the gate. Delta shadow decision was full (no PR provenance).
- load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 12.16; run_max_load: 15.21; run_mean_load: 14.08; run_readings: 8 (native floor; remote phases use farm admission).
- failure_attribution: none; waiver_ref: none.

Diff-owned tests executed (package-bound PASS; no owned/subtest FAIL or SKIP):

- `TestPrepareStartCandidate_ConcretePoolIgnoresNamedClaimLiveStore`: PASS, package `cmd/gc`.
- `TestPrepareStartCandidate_ConcretePoolIgnoresNamedClaimSnapshot`: PASS, package `cmd/gc`.
- `TestPrepareStartCandidate_OwnedTaskWorkDirPrecedence`: PASS, package `cmd/gc`.

All 11 acceptance guards are package-bound PASS: `/var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/acceptance-package-proof.json`.

Split-strict is separate from ordinary counts: workflow verdict PASS30/30; raw 21093 PASS / 385 FAIL / 155 SKIP. Every raw failure belongs to its owning package's unchanged known-failure baseline. All three new cmd tests PASS in strict mode. `strict-baseline-accounting.json` contains unchanged baseline blobs and complete per-package membership proof; this is the workflow's ratchet, not failure attribution or a waiver.

Skip justification: all 320 remote and 47 floor sites are unchanged; shared/helper-hunk reach is computed from full own test-binary import closures for unit, integration and acceptance. All 5 mandatory same-command pinned-BASE jobs exit0 and compare0, matching 503 pre-existing observations. Complete printed reasons, site ownership and COMPARE-NOTE normalizations are retained in `skip-audit-summary.json`, skip-site outputs and BASE comparison logs. Auxiliary filtered BASE measurements do not replace or narrow the full gate.

Auxiliary BASE load observations (documented soft bounded waits; these are separate from the full gate):

- job0: LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.82 run_max_load=17.54 run_mean_load=17.00 run_readings=5 wait_first_load=16.20 wait_max_load=16.28 wait_mean_load=15.71 wait_readings=8 read_errors=0
- job1: LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.92 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=16.63 wait_max_load=19.65 wait_mean_load=17.17 wait_readings=8 read_errors=0
- job2: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.88 run_max_load=15.82 run_mean_load=15.71 run_readings=2 wait_first_load=14.88 wait_max_load=14.88 wait_mean_load=14.88 wait_readings=1 read_errors=0
- job3: LOAD_GATE_SUMMARY threshold=15 waited_seconds=150 wait_timed_out=0 run_start_load=14.87 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.66 wait_max_load=16.62 wait_mean_load=15.80 wait_readings=6 read_errors=0
- job4: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=25.08 run_max_load=26.38 run_mean_load=25.74 run_readings=3 wait_first_load=15.73 wait_max_load=29.73 wait_mean_load=21.14 wait_readings=21 read_errors=0

## CI-required accounting

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.w7ng2_kf 658bb494bea7dcbd9ba5af5e59ae5b1014f9c59b 45b75c3e68d7eb3af1a4b30ae5c9ea7d8a826886 fork`; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; 6 LEAF jobs.

- changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.w7ng2_kf 658bb494bea7dcbd9ba5af5e59ae5b1014f9c59b 45b75c3e68d7eb3af1a4b30ae5c9ea7d8a826886 fork; exit0; /var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/ci-required/closure.json
- runner-policy | LOCAL-PASS | {"canonical_merge": "14dee2497c4cdcac34681fbc3f93f1a998876455", "detached_run": "/var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/ci-runner-policy", "exit_code": 0, "head": "45b75c3e68d7eb3af1a4b30ae5c9ea7d8a826886", "log": "/var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/ci-runner-policy-output.txt", "result": "LOCAL-PASS"}
- windows-lane | LOCAL-PASS | All four own workflow run steps, default job env, including tools/nogo working directory; script /var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/ci-windows-cross.sh; exit0; /var/tmp/gc-gate-ga-5mn8bmmg.usrjy4e8/ci-windows-cross-output.txt
- pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
- credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; own Windows test-binary closure retained; native runtime remains deferred.

- windows_reach: credential-provider-windows=none; windows-lane-test=none.
- deferred_to_pr_ci: windows-lane-test (non-linux-runner); not_covered: none; host_gaps: none.
- The Windows/Darwin LOCAL-PASS is compilation only; native Windows runtime remains deferred. Gate PASS authorizes PR-open. MPR must require CI / required green on the PR head and deferred jobs success (or legitimate path-filter skip).

## Operational integrity

Mayor disk guard froze the original four units 02:56:12Z–03:00:12Z and auto-thawed them at the required disk condition. Original PIDs and evidence were preserved; full integration and later phases completed without transport errors or retries. `disk-freeze-primary-receipt.json` and `disk-thaw-primary-receipt.json` retain primary unit/guard-log proof. No source, gate condition or failure verdict was changed to cross that pause.

Required pre-build reaper setting/fix was verified before any gc build; `gc-build-reaper-precondition.json`. No gc install, live city experiment, controller replacement or merge was performed. Publication must use mechanically derived deploy/ga-5mn8bmmg-gate at the exact reviewed source; only this record is added before guarded push. Clear only the exact primary-verified PR head, then route the peek-verified MERGE-REQUEST to mayor for MPR.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-5mn8bmmg.c3/evidence
