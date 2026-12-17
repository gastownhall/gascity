**Verdict:** **PASS**

## SQL sync dry-run exit status

Bead: ga-4hswfsy3. Evaluated 2026-12-01T09:08:04+00:00.
DEPLOY_MODE: remote; PUSH_REMOTE: fork; base branch: main.
Reviewed source: `2de284543b57b47be93f11ab6ac281b690cfd8bd`; original review: `e1a551958dcba4ded83bae97915a60d0b1e3a653`.
Gate base: `d9f36615124d486b024a4f3d268c2cafa8c80e64`; tested merge: `cd4c644852c030a0a915f89bf006e2fc7a488db1`; tree: `6d408c3bbabfbc84f359c858c6b0691c6f14d846`.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-tmond4i PASS; rebase-only carryover independently recomputed with review-carryover.sh. Patch-id 14dcbe208903798b393f9cde6908570acf606190. |
| 2 | Acceptance | PASS | SQL dry-run and real-run exit parity: diverged=1, classify-failed=1, up-to-date=0, behind=0. All four tests verify no dry-run push. Production skip arm returns ff_rc; would-push/force-push arms return 0. CLI fallback is outside this change. |
| 3 | Tests and CI accounting | PASS | Full five-phase suite plus all 16 local-floor groups; 160516 PASS, 0 FAIL, 618 SKIP top-level result lines. Six required-CI leaf jobs accounted below. |
| 4 | Unresolved high findings | PASS | Zero high-severity findings in ga-tmond4i; no uncovered or deferred acceptance criteria. |
| 5 | Clean tree | PASS | Reviewed source and merged checkout clean before the record; publication restricted to this added record, with post-commit cleanliness checked before push. |
| 6 | Merge state and build/vet | PASS | Clean merge into pinned base. Detached bazel build //... with nogo/vet exits 0; actual compiler execution was local. Logs retained in /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4hswfsy3-3dhojzay/c6-output.txt. |
| 7 | One feature theme | PASS | Three source commits, two paths under examples/bd/dolt, all for SQL dry-run refusal exit parity and its tests; citations ga-9mbkj4 and ga-ne2gov belong to this same work. |

merge_state: clean (origin/main@d9f36615124d486b024a4f3d268c2cafa8c80e64; files: none)
gate_base_kind: current-tip
merge_validation: MPR owns merge-time conflicts and exact-head verification; live main rules read in main-rules.json include an ALLGREEN squash merge queue. Required PR and merge-group CI still gates landing.
review_carryover_verified: e1a551958dcba4ded83bae97915a60d0b1e3a653 -> 2de284543b57b47be93f11ab6ac281b690cfd8bd exact patch-id 14dcbe208903798b393f9cde6908570acf606190
preflight: reviewed source associated PR list empty; this run opens a new PR only after PASS.

## Test evidence

- test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-4hswfsy3.x69s3oak --base d9f36615124d486b024a4f3d268c2cafa8c80e64 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4hswfsy3-3dhojzay/bead-before-c3.json --owned /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4hswfsy3-3dhojzay/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-4hswfsy3.c3/evidence
- test_cmd_scope: full-suite; delta_gate: shadow, full, not-gate-pr; no narrowing applied.
- test_exec_mode: remote-exec; fallback_reason: none; farm_test_seconds: 15118.903.
- test_counts: PASS=160516 FAIL=0 SKIP=618. Top-level lines summed per job; repeated executions count per job, subtests are excluded from this tally.
- test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-4hswfsy3.c3/evidence/remote/logs (573 retained logs); execution record: /var/tmp/gc-heavy-gate/runs/ga-4hswfsy3.c3/evidence/execution.json, SHA256 8017fc455f50fd0289aeb49e54924d72be0083c4ddcc3e86b23c7ac355364abc.
- test_exec_bep: 557/557 remote, uncached, attempt 1, terminal and inside the phase window; independent predicate re-read in /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4hswfsy3-3dhojzay/evidence-independent-verification.json.

| Phase | Remote results | Cache/retry/window errors |
|---|---:|---:|
| unit | 428 | 0 |
| acceptance | 25 | 0 |
| integration-packages | 87 | 0 |
| integration-full | 16 | 0 |
| integration-latency | 1 | 0 |

diff_tests_executed:
  TestSyncDryRunExitCodeMatchesRealRunForBehind PASS (integration-packages-17007f3ad20cb33b8d6a.log, unit-89d44f035a0dc6a9b6c9.log)
  TestSyncDryRunExitCodeMatchesRealRunForClassifyFailed PASS (integration-packages-0708b0d0c2f548d0a722.log, unit-ff6413fa61a58d5e02ec.log)
  TestSyncDryRunExitCodeMatchesRealRunForDiverged PASS (integration-packages-130aa78402132a9cb052.log, unit-98fce3c243b1e6971368.log)
  TestSyncDryRunExitCodeMatchesRealRunForUpToDate PASS (integration-packages-2c974992a3e988636c94.log, unit-9d67ff2f074bc8f49779.log)
GATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name


skip_justification: all 676 skip events, including subtests, retain reasons in /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4hswfsy3-3dhojzay/all-skip-inventory.json. The 618 top-level skips are environment/lane/platform/provider conditions in untouched tests. All 322 source sites are UNCHANGED, line_in_hunk=no; shared-helper caller locations resolved through each owning binary's import closure. The only changed Go helper hunks are test-only helpers in examples/bd/dolt; that package has no skips, and those test-file helpers are not imported by other binaries. No changed skip body or helper needs a base comparison. Ninety remote environment-absence entries selected the local floor; all 16 groups completed with exit 0. Any remaining non-owned floor skips stay inventoried, rather than being counted as passes.

- skip_inventory: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4hswfsy3-3dhojzay/all-skip-inventory.json; source proofs: skip-site-proof.txt and skip-shared-site-proof.txt beside it.
- owned_topup: []; all four owned tests already passed in both unit and integration-package output.
- floor_topup: complete, 16/16 groups exit0; /var/tmp/gc-heavy-gate/runs/ga-4hswfsy3.c3/evidence/remote/floor-topup.json. Local load: {"read_errors":0,"run_max_load":68.23,"run_mean_load":61.46,"run_readings":12,"run_start_load":50.95,"threshold":15,"wait_first_load":22.33,"wait_max_load":50.95,"wait_mean_load":25.94,"wait_readings":21,"wait_timed_out":1,"waited_seconds":600}.
- load_threshold: 15; load_waited_seconds: 600; load_wait_timed_out: 1; run_start_load: 50.95; run_max_load: 68.23; run_mean_load: 61.46; run_readings: 12. Ordinary bounded-wait policy applied; all groups passed.
- latency_leg: measured on first attempt after a clear probe, both listed latency tests PASS; max worker load1 8.50 at threshold 50, no threshold exceedance; full record /var/tmp/gc-heavy-gate/runs/ga-4hswfsy3.c3/evidence/remote/latency-leg.json.
- admission: {"cap":2,"class":"remote","floor_gib":25.0,"free_gib":68.65126419067383,"waited_seconds":0.001}.
- rbe_state: {"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","kill_switch_absent":true,"rc_marker_present":true,"worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}.
- environment: ICU74 check verdict OK; podman socket and Docker-compatible API preflight passed; pinned test bd v1.3.4; no library overlay or worker fallback.
- policy_lane: make lint (nogo), six shell guards, nine policy/format targets, make fmt-check; PASS in independent fresh views. Commands and logs: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4hswfsy3-3dhojzay/fast-policy.sh and fast-format.sh plus their stdout/stderr.
- drift_lane: make bazel-sync plus empty git diff/status, six generated-artifact targets, named OpenAPI sync and breaking checks; PASS in a separate fresh view. Exact commands/logs: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4hswfsy3-3dhojzay/fast-drift.sh and fast-drift.stdout/stderr.
- policy_attribution: none; failure_attribution: none; waiver_ref: none.
- heavy_mode: none; ci_lane_run: n/a (no CI-config change); platform_lane_log: n/a (no Windows-only owned tests).
- evidence_integrity: all 1720 retained files rehashed; manifest /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4hswfsy3-3dhojzay/c3-evidence-manifest.json, SHA256 f344c0af10577b4205ac1a30a146b40b864dc0bedd04eb4f127535d245202526.

## Required CI accounting (3e)

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-4hswfsy3.x69s3oak d9f36615124d486b024a4f3d268c2cafa8c80e64 2de284543b57b47be93f11ab6ac281b690cfd8bd fork; rc0; workflow blob 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1; 6 LEAF jobs need a status. Full output /var/tmp/gc-heavy-gate/runs/ga-4hswfsy3.ci-required/closure.txt. Runner expressions resolved with runner-policy.out: runner_16vcpu is Ubuntu, runner_windows is Windows.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=... python3 .github/workflows/scripts/runner_policy.py; rc0; /var/tmp/gc-heavy-gate/runs/ga-4hswfsy3.ci-required/runner-policy.log and runner-policy.out. |
| changes | LOCAL-PASS | Closure tool's own path matching; all three filters no match; /var/tmp/gc-heavy-gate/runs/ga-4hswfsy3.ci-required/closure.txt. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: credential_provider filter false. |
| pack-gate | NOT-TRIGGERED | Tool row: packs filter false. |
| windows-lane | LOCAL-PASS | Exact job commands: Windows allowlist build and test compile, tools/nogo analyzers Windows build/test compile, every package Darwin build/test compile. Detached fresh view, load gate, isolation wrapper; rc0; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4hswfsy3-3dhojzay/ci-output.txt; script ci-windows-lane.sh. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual native Windows job; own allowlist's GOOS=windows test-binary import closure reaches neither changed path. Command and full graph: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4hswfsy3-3dhojzay/windows-native-reach.json, rc0. |

windows_reach: none (windows-lane-test, its own allowlist and import graph; no credential-only helper reused).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

PASS authorizes PR-open. Merge remains conditional on current-head required CI, native Windows CI success, merge-queue checks and MPR authority.

ci_windows_lane_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=45.97 run_max_load=44.31 run_mean_load=42.39 run_readings=3 wait_first_load=80.76 wait_max_load=95.21 wait_mean_load=71.77 wait_readings=61 read_errors=0

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-4hswfsy3.c3/evidence
