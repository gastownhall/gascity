**Verdict:** **PASS**

# Session-log captured-size tail reads — ga-2qn925v5

Evaluated 2026-12-19T09:08:42.828908+00:00; review ga-ah5pj1ku; build ga-54z45y.

- reviewed source: `d143454db61555acab5bdc4d0747009a2531c643`, Git-resolved; original reviewed parent `a8b4ccc2addaa276a5979ea52cd2b0433cab2efe`.
- reviewer_tests_verified: a8b4ccc2addaa276a5979ea52cd2b0433cab2efe -> d143454db61555acab5bdc4d0747009a2531c643 files=internal/sessionlog/tail_test.go; shipped verifier returned `reviewer-tests files=internal/sessionlog/tail_test.go`.
- source branch: `builder/ga-54z45y` (provenance only).
- deploy_mode: remote; base `origin/main`; pinned gate base `12c515e49aa50da92785500bfa73f5731ebe4099`.
- merge_state: clean (origin/main@12c515e49aa50da92785500bfa73f5731ebe4099; files: none).
- gate_base_kind: current-tip; canonical merge `87494132ca88d9662f2ddb7165883e54022f899c`; tree `1335a1b071b190846fdef8fcfc79f62364c49ea0`.
- merge_validation: clean merged tree built and tested; MPR owns current-base merge validation if main moves. No rebase.
- preflight: reviewed reviewer-added child not on upstream GitHub (422 retained); original reviewed parent associated PR list empty; own source-head PR list empty; verified test-only single child; aging check clean.
- evidence_root: `/var/tmp/gc-gate-ga-2qn925v5.th7pz3sl`; original raw logs/XML/BEP retained.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS — closed review approves source, with reviewer-added test child independently verified; `review-intake.json`, `reviewer-added-tests.stdout`. |
| 2 | Acceptance | PASS — read bound, append-after-snapshot, shrinkage and flags verified in source and eight named/package-bound parent/child PASS observations; `acceptance-source-proof.json`, `snapshot-cases-proof.json`. |
| 3 | Full CI-equivalent tests | PASS — official complete chosen leg, native floor, clear-probe latency, owned-name/package verification, full skip audit and six-leaf required-job accounting below. |
| 4 | High findings | PASS — zero unresolved HIGH findings; reviewer reports no style/security/spec blocker. |
| 5 | Clean branch | PASS — canonical tree clean; publication guards enforce exact source plus one record-only child, clean worktree and remote-head verification. `source-clean-proof.json`. |
| 6 | Merge/build | PASS — clean canonical merge; detached remote build/nogo //... completed with exit 0; `c6-output.txt`. |
| 7 | Single theme | PASS — only tail.go and tail_test.go in internal/sessionlog; one captured-size correctness change. Ancestry/citation/cascade guard passed; no stack or unrelated internal-doc path. |

## Behavior and acceptance

`readTailWindowAt` now reads through `io.LimitReader(r, size-offset)` rather than continuing through a moving EOF. The append regression takes a snapshot, appends through another handle, and checks the exact window for narrow, line-boundary and wider windows. The reviewer-added shrink regression covers data removed inside the window, to its start and before its start. All six cases assert data, errors, startsMidLine and truncated. Existing production logic for the flags remains unchanged. Five adjacent metadata/tail guards also PASS by name and package. The independent full gate below supplies this run's evidence; historical reviewer runs are inputs only.

- internal/sessionlog / TestReadTailWindowAtStopsAtSizeSnapshot — PASS.
- internal/sessionlog / TestReadTailWindowAtStopsAtSizeSnapshot/window_narrower_than_the_snapshot — PASS.
- internal/sessionlog / TestReadTailWindowAtStopsAtSizeSnapshot/window_on_a_line_boundary — PASS.
- internal/sessionlog / TestReadTailWindowAtStopsAtSizeSnapshot/window_wider_than_the_snapshot — PASS.
- internal/sessionlog / TestReadTailWindowAtShrunkBelowSnapshot — PASS.
- internal/sessionlog / TestReadTailWindowAtShrunkBelowSnapshot/shrunk_inside_the_window — PASS.
- internal/sessionlog / TestReadTailWindowAtShrunkBelowSnapshot/shrunk_to_the_window_start — PASS.
- internal/sessionlog / TestReadTailWindowAtShrunkBelowSnapshot/shrunk_below_the_window_start — PASS.

## Criterion 3 evidence

- format_lane: PASS — pinned formatter; `fast-format.txt`.
- policy_lane: PASS — remote nogo lint, shell guards, residency/topology rows, hook ownership; `fast-policy.txt`.
- drift_lane: PASS — make bazel-sync and git diff --exit-code; `fast-drift.txt`.
- Fast lanes use separate fresh views, pinned through gate-base.sh run; no lane mutates the canonical suite tree.
- complexity: pinned base/merge exits 2/2; 294/294 offender rows, none worse; pinned complexity-diff has no new/regressed/deleted threshold line. Zero-growth contract, baseline untouched.
- ci_lane_run: n/a (no CI-config change).
- platform_lane_log: n/a (no platform-tagged owner).
- heavy_mode: none; official classifier retained.
- test_cmd: `/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.hapcvggu --base 12c515e49aa50da92785500bfa73f5731ebe4099 --bead-json /var/tmp/gc-gate-ga-2qn925v5.th7pz3sl/bead-c3.json --owned /var/tmp/gc-gate-ga-2qn925v5.th7pz3sl/owned.tsv --run-dir /var/tmp/gc-gate-ga-2qn925v5.th7pz3sl/c3/evidence`; official full unit make -k check, acceptance, integration packages, full integration minus separately measured latency, plus native floor and owned top-ups.
- test_cmd_scope: full-suite; test_exec_mode: remote-exec; criterion3_valid: true; raw exit_code: 0.
- test_counts: 167819 PASS / 0 FAIL / 630 SKIP result observations, subtests included; floor copies counted once.
- test_exec_bep: `{"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}`. Independent audit checks strategy, zero cached results, attempt1, phase time windows and terminal results.
- retained_artifact_integrity: 1188 ordinary raw log/XML SHA256 checks; no mismatch. Strict accounting `{"owed": false, "pass": true}`. Official readable logs are verified against original bytes.
- test_log_dir: `/var/tmp/gc-gate-ga-2qn925v5.th7pz3sl/c3/evidence/remote/logs`; official lane-aware reader and independent package-bound manifest accounts both PASS.
- diff_tests_executed: both parents and all six table children above PASS; five adjacent guards PASS; no owned FAIL/SKIP attributed.
- skip_inventory: original ordinary/strict/floor observations, literal reasons, file explain, ownership site and import-closure reach outputs retained.
- skip_justification: 319 ordinary and 47 floor sites unchanged; every SHARED/HELPER hunk and transitive test-binary reach answered. Same-command pinned-BASE comparison jobs 1/1 complete0; 7 observations match pre-existing skips. `skip-audit-summary.json` names each job/proof. This is not a waiver.
- rbe_state: `{"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}`; fallback_reason: none.
- admission: `{"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 57.49925231933594, "waited_seconds": 0.001}`; farm_test_seconds: 13358.544.
- owned_topup: `[]`.
- floor_topup: complete 14/14 exit0; logs `/var/tmp/gc-gate-ga-2qn925v5.th7pz3sl/c3/evidence/remote/floor-logs`; native beadstest, Darwin compile, runner self-tests and environment-absence top-ups.
- latency_leg: `{"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 49.093, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=51.92 load5=73.67 load15=45.99 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=10s load1=43.94 load5=71.24 load15=45.50 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=5 max_load1=43.94 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.59 65.89 44.41 13/968 40873"], "window": {"max_load1": "43.94", "over_threshold": 0, "readings": 5, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}`; measured with clear probe, separate from whole-suite load.
- load_threshold: 15; load_waited_seconds: 541; load_wait_timed_out: 0; run_start_load: 14.76; run_max_load: 20.48; run_mean_load: 17.64; run_readings: 8 (native floor; remote tests use farm admission and separate clear-probe latency).
- failure_attribution: none; waiver_ref: none.

Skipped observations retain their literal reasons: unit-versus-process lane guards, platform-only cases, absent optional runtimes, unsupported provider/store shapes and existing tracked pending contracts. The floor exercised the required environment top-ups; residual top-up skips remain inventoried, not counted as PASS. This diff changes only one bounded read and adds isolated file-I/O regressions; it changes no platform, lane, environment, provider-capability or storage-topology guard. The test-only io-import hunk is bound through full test-binary dependency closure to the exact compiler variant that contains tail_test.go, rather than to production importers that never compile that file. Every reached skip has a same-command pinned-BASE comparison; source sites/reasons and each comparison are retained. Existing skip text, including tracked contract-expiry notes, is preserved verbatim in the inventories and supplies no new gate waiver.

BASE measurement setup history: the first temporary evidence directory was 0755 and the RBE launcher refused it before invoking tests; no BEP or test verdict existed. The refusal and its raw receipt remain preserved in `base-setup-refusal-proof.json` and the original result file. The required comparison then used a fresh 0700 directory, with unchanged source-derived test flags and pinned base; its actual result/retained logs supply the comparison proof. This corrected deployer setup neither reran the candidate full suite nor attributed or waived a test failure.

## CI-required accounting

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.hapcvggu 12c515e49aa50da92785500bfa73f5731ebe4099 d143454db61555acab5bdc4d0747009a2531c643 fork`; merged workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; 6 LEAF jobs.

ci_required_accounting:

- changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.hapcvggu 12c515e49aa50da92785500bfa73f5731ebe4099 d143454db61555acab5bdc4d0747009a2531c643 fork; exit0; /var/tmp/gc-gate-ga-2qn925v5.th7pz3sl/ci-required/closure.json
- runner-policy | LOCAL-PASS | {"canonical_merge": "87494132ca88d9662f2ddb7165883e54022f899c", "detached_run": "/var/tmp/gc-gate-ga-2qn925v5.th7pz3sl/ci-runner-policy", "exit_code": 0, "head": "d143454db61555acab5bdc4d0747009a2531c643", "log": "/var/tmp/gc-gate-ga-2qn925v5.th7pz3sl/ci-runner-policy-output.txt", "result": "LOCAL-PASS"}
- windows-lane | LOCAL-PASS | All four own workflow run steps, default job env, including tools/nogo working directory; script /var/tmp/gc-gate-ga-2qn925v5.th7pz3sl/ci-windows-cross.sh; exit0; /var/tmp/gc-gate-ga-2qn925v5.th7pz3sl/ci-windows-cross-output.txt
- pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
- credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; own Windows test-binary closure retained; native runtime remains deferred.

- windows_reach: credential-provider-windows=none; windows-lane-test=internal/sessionlog/tail.go, internal/sessionlog/tail_test.go.
- deferred_to_pr_ci: windows-lane-test (non-linux-runner); not_covered: none; host_gaps: none.
- Windows/macOS compilation proves builds, not native runtime. PASS authorizes PR-open. Merge requires CI / required green on the exact head and each deferred job success or a legitimate skip from its own path filter.

## Publication integrity

Required reaper setting/fix was checked before gc build. All long work used official detached services. Only the complete selected leg supplies counts and named PASS; abandoned evidence remains separate. The publish helper alone may push a mechanically derived deploy branch at exact source plus this gate record. A remote gate's pre-push suite skip must be qualified by the shipped helper; a local gate retains the full hook. Primary-verify the PR's exact head and full body, then post success-only clearance on that exact head in the BASE repo before sending a recipient/subject/full-body peek-verified MERGE-REQUEST to mayor for MPR. No live city experiment, gc install, controller replacement or merge is part of this deploy.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-2qn925v5.c3/evidence
