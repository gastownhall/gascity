# JSONL export temporary-file isolation release gate

**Verdict:** **PASS**

- Bead: ga-9veb9tck; build ga-7n6zv0bx; review ga-0yok97y6.
- Evaluated: 2026-12-12T16:04:57.538241+00:00; deploy mode remote; push remote fork; base branch main.
- Reviewed source: `3028a856b0d39de24fa1ba0441ce70cdb6480ae7` (resolved as a commit; provenance branch is never a push target).
- Canonical merged test tree: `3243bc6541f8cd62678e0889ac3df3c03f04576f`. Implementation diff: four files, +745/-6.
- Evidence root: `/home/jaword/projects/gc-management/.gc/artifacts/ga-9veb9tck-gate.k8IoFHO0`. Immutable context and verified thin merge bundle retained there.
- Gate record is the only additional publication commit; merge remains MPR's responsibility.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — closed review ga-0yok97y6 says pass on the exact reviewed source. Its earlier Bash3.2 blocker and live-run deletion finding are explicitly fixed. |
| 2 | Acceptance criteria met | PASS — all10 owned tests execute; kill/recovery demo, real Bash3.2 parse, core positive tests and docs sync pass. Contract detail below. |
| 3 | Tests and required CI lanes | PASS —166730 PASS/0 FAIL/627 audited SKIP,10/10 owned PASS; all6 CI leaf jobs accounted below. Native Windows runtime is deferred to PR CI. |
| 4 | No unresolved HIGH review finding | PASS —0 unresolved HIGH findings; only a non-blocking diagnostic-message nit remains. |
| 5 | Clean publication | PASS — canonical source tree clean after validation; isolated publication contains reviewed source plus this record. Publish checks the committed branch is clean. |
| 6 | Merge state and build/vet | PASS — clean canonical merge built/vetted with `bazel build --config=remote-exec --noremote_local_fallback //...`;1531 targets,147 remote actions, build cache allowed. |
| 7 | Single feature theme | PASS — isolate/export/sweep temporary files, corresponding tests and troubleshooting text. No retention or row-cap feature is bundled. |

merge_state: clean (origin/main@16499ebb1b265d7b15c14fc87af8e6320a718c7b)
merge_validation: canonical merge result built and vetted here; MPR validates the actual merge at merge time.
gate_base_kind: current-tip
gate_base: 16499ebb1b265d7b15c14fc87af8e6320a718c7b
gate_head: 3028a856b0d39de24fa1ba0441ce70cdb6480ae7
canonical_merge: 3243bc6541f8cd62678e0889ac3df3c03f04576f
C6 load decision: `GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc` (no local load measurement owed).

## Acceptance evidence

1. Raw/filtered exports and bd atomic siblings live in an archive-root run directory outside staged scope paths. Same-filesystem rename remains. New temporary-file tests prove the locations and unchanged normal snapshot content.
2. Normal/failing exit, allocation/cleanup failure and TERM/INT/HUP are tested, including exit143/130/129, cleanup and a valid single outcome write. SIGKILL leaves recoverable residue.
3. Sweep tests cover61-minute vs59-minute directories, tracked/staged paths retained whole, failed probes, ignored legacy files, depth/name bounds, symlinks/targets, FIFO, near misses and the young run directory's contents. No existing helper or TestMain/init was edited.
4. `demo-result.txt`: real exporter against an owned synthetic archive, killed mid-scope through its captured process group. Root/scope listings show raw/atomic siblings only in the run directory. Recovery retains young residue, then removes61-minute residue and an untracked legacy file. Complete Git history contains only final snapshot paths. The city's live archive and timers were untouched.
5. `bash32-result.txt`: real GNU Bash3.2.57, rootless no-network container, plain/POSIXLY_CORRECT/--posix parse all PASS. Image identity and pull log retained. Load threshold15, wait180s, no timeout, start14.71; short run has0 telemetry samples and max/mean NA.
6. Troubleshooting explains run directories, stale cleanup and manual removal of a committed leftover. Changed block adds no links, TOML, H1 or generated docs. Full unit `//test/docsync:docsync_test` passes22 top-level tests with0 failures/skips; `positive-tests.json` retains XML proof. `TestCoreMaintenanceExecAssets` and `TestJSONLExportMaintainsArchiveObjectDatabase` PASS.
7. Complexity zero-growth form(ii): both canonical `make complexity-check` outputs have the same294 check-output lines; raw merge output additionally carries one `FRESH_TREE_RECORD` wrapper line. `merge_complexity_rc=2 base_complexity_rc=2`. `COMPLEXITY_BASE_REF=16499ebb1b265d7b15c14fc87af8e6320a718c7b make complexity-diff` through `gate-base.sh run` prints `complexity: no threshold changes`. Full raw outputs and metadata-only comparison retained; no baseline edit, no worse/new/deleted-live row, no rerun or waiver.
8. The PR carries the accepted old/new-version overlap residual verbatim and says `Refs #8931`, never `Closes #8931`.

## Fast lane and test integrity

- fast_lane: PASS, before any runtime setup or suite launch, on canonical merge `3243bc6541f8cd62678e0889ac3df3c03f04576f`. Each lane used its own `fresh-tree-run.sh` view; canonical tree unchanged.
- format_lane: pinned golangci-lint2.14.0 `make fmt-check`, then Bazel `//:go_format_test`, PASS; GLT record in format-result.txt.
- policy_lane: `make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary`; full nogo `make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"`, PASS, through pinned gate-base environment.
- drift_lane: `make bazel-sync; git diff --exit-code`, PASS. This is the regeneration/drift check found in the merged CI workflow.
- Known-red precheck: proceed/nothing-known-red; routed-row guard actually green despite stale tracker ga-1ptv4jey. No failure attributed.
- heavy_mode: none (computed classify); split_strict: not-required/ok, none of17 storage path globs touched.
- test_cmd_scope: full-suite; test_exec_mode: remote-exec; fallback_reason: none; waiver_ref: none; failure_attribution: none.
- Canonical launch (`c3/cmd.argv`), unmodified:

```text
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-9veb9tck GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.mMAkuI3D --base 16499ebb1b265d7b15c14fc87af8e6320a718c7b --bead-json /home/jaword/projects/gc-management/.gc/artifacts/ga-9veb9tck-gate.k8IoFHO0/bead.json --owned /home/jaword/projects/gc-management/.gc/artifacts/ga-9veb9tck-gate.k8IoFHO0/owned.tsv --run-dir /home/jaword/projects/gc-management/.gc/artifacts/ga-9veb9tck-gate.k8IoFHO0/c3/evidence
```

The engine runs unit `make -k check`, acceptance, integration packages, full integration minus latency tests, then the dedicated clear-probe latency phase. Every phase forces no cached test results and no local fallback. Full commands/BEP predicates are retained in c3/evidence/execution.json and remote/*.stdout.

| Phase | BEP results | Remote executed | Cached remote/local / other strategy / retries | Window verified |
|---|---:|---:|---|---|
| unit | 451 | 451 | 0 / 0 / 0 / 0 | yes |
| acceptance | 25 | 25 | 0 / 0 / 0 / 0 | yes |
| integration-packages | 97 | 97 | 0 / 0 / 0 / 0 | yes |
| integration-full | 17 | 17 | 0 / 0 / 0 / 0 | yes |
| integration-latency | 1 | 1 | 0 / 0 / 0 / 0 | yes |

- test_exec_bep:591/591 fresh remote results; farm_test_seconds:13638.099. Source worker-image digest equals pinned base digest; executor configured, valid certificate, kill-switch absent (execution-compact.json).
- admission: remote,25GiB floor/cap2, admitted at56.68GiB after0.001s; slot released before native floor. No owned_topup.
- latency_leg: both recorded budget tests PASS, first attempt under a clear farm probe; clear after10s, max load1=49.53 under threshold50 during its6 measured readings. No latency test ran in the main integration leg.
- floor_topup: complete,14/14 exact native commands exit0, including environment-absence packages, beadstest, Darwin compilation and runner self-tests. Retained floor-logs and command/exit records in execution.json.
- load_threshold:15; load_waited_seconds:0; load_wait_timed_out:0; run_start_load:12.1; run_max_load:16.7; run_mean_load:14.36; run_readings:7.
- Demo/complexity native load: threshold15, wait30s, no timeout, start14.39; short-run max/mean NA,0 samples. Rootless Podman5.8.9 socket/API and recorded ICU74 verified before suite; pinned bd1.4.0 injected without changing fleet PATH.
- test_counts:166730 PASS,0 FAIL,627 SKIP (top-level events summed per job, not unique tests).
- test_log_dir: `/home/jaword/projects/gc-management/.gc/artifacts/ga-9veb9tck-gate.k8IoFHO0/c3/evidence/remote/logs` —605 kept logs; gate-test-evidence.py independently verifies all10 owned tests. No owned subtest FAIL/SKIP.
- diff_tests_executed: TestJsonlExportScriptHasNoProcessSubstitution PASS, TestJsonlExportStaleTempBdAtomicSiblingIsCleaned PASS, TestJsonlExportStaleTempExitCleansRunDir PASS, TestJsonlExportStaleTempKillLeavesDirAndNextRunRecovers PASS, TestJsonlExportStaleTempNoTempReachesAnySnapshot PASS, TestJsonlExportStaleTempRunDirSweepHonorsAge PASS, TestJsonlExportStaleTempRunDirWithTrackedPathIsRetained PASS, TestJsonlExportStaleTempSignalsCleanRunDir PASS, TestJsonlExportStaleTempSweepKeepsTrackedAndLookalikes PASS, TestJsonlExportStaleTempSweepRemovesUntrackedLegacyTemps PASS.

## SKIP account

`skip-audit-summary.txt`:685 skip events including subtests,318 unique sites,318 UNCHANGED,0 unresolved/without-reason. Full names, reasons and paths retained in skip-audit.json/skip-all-sites.txt; shared-hunk explanation in owned-explain.txt. Remaining reasons are platform/provider support, opt-in/live or environment guards, and unchanged placeholders. The embedded exporter is not executed by these predicates; native floor covers the environment-absence packages.

The shared gastown package's three SKIPs were measured again at the pinned base under EACH matching unit/integration config, no cache credit. Each comparison is3/3 pre-existing,0 new/reason-changed/owned/unjudged, same reasons: embedded-pack alternate-screen gate; remote zsh absent; de_DE awk lacks comma decimals. All sites UNCHANGED. New helpers live only in the new test file, with no init/TestMain or edits to existing helpers. The locale skip precedes any exporter call; real Bash3.2 parse covers its compatibility concern independently. Logs and decoded copies retained. Base-proof threshold15, wait0/no timeout, starts13.69 and13.61. Its base checkout was removed after releasing its exact Bazel output base.

## Required CI jobs

ci_required_closure: `python3 ci_required_triggers.py <canonical-tree> 16499ebb1b265d7b15c14fc87af8e6320a718c7b 3028a856b0d39de24fa1ba0441ce70cdb6480ae7 fork`; merged workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`;6 LEAF jobs. Runner expressions resolved through actual runner-policy outputs. changes gives suite_mode filtered, packs MATCH, credential/shared no match.

| Job | Account | Command/result/evidence under evidence root |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<artifact>/runner-policy.outputs python3 .github/workflows/scripts/runner_policy.py; rc=0; ci-runner-result.txt |
| changes | LOCAL-PASS | ci_required_triggers.py: suite_mode filtered; packs MATCH; credential_provider/shared no match; rc=0; ci-required-closure.txt |
| credential-provider-windows | NOT-TRIGGERED | NON-LINUX; if needs.changes.outputs.credential_provider == 'true'; filter no match |
| windows-lane | LOCAL-PASS | all4 literal run steps: Windows package/test compile; Windows nogo analyzers/test compile in tools/nogo; Darwin package/test compile; rc=0; ci-windows-result.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | own native Windows/CGO0 default-tag job import closure98 dirs; reached embedded exporter; no Windows-only owned tests |
| pack-gate | LOCAL-PASS | scripts/update-bundled-gastown-pack --check; GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live; rc=0; ci-pack-result.txt |

windows_reach: native job's own Windows/CGO0/default-tag closure98 module dirs, computed from both workflow package lists plus herdr explicit test and windows-only selector. Reached:internal/bootstrap/packs/core/assets/scripts/jsonl-export.sh. Full-tree Windows/analyzer/test compilation passed; actual native execution remains deferred. No Windows-only diff-owned test.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none (actual Git HEAD and raw registry GET probes PASS; pack job consequently ran locally).
ci_lane_run: n/a (no CI-config diff).
platform_lane_log: n/a (no Windows-only owned test).

Per-job load records (jobs ran one at a time in separate fresh views):

```text
ci-runner: LOAD_GATE_SUMMARY threshold=15 waited_seconds=571 wait_timed_out=0 run_start_load=14.27 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=23.21 wait_max_load=25.74 wait_mean_load=20.24 wait_readings=20 read_errors=0
ci-windows: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.40 run_max_load=29.34 run_mean_load=20.90 run_readings=8 wait_first_load=14.40 wait_max_load=14.40 wait_mean_load=14.40 wait_readings=1 read_errors=0
ci-pack: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=24.39 run_max_load=23.91 run_mean_load=22.98 run_readings=4 wait_first_load=29.68 wait_max_load=55.89 wait_mean_load=34.23 wait_readings=61 read_errors=0
```

## Publication checks

Ancestry scope PASS for ga-9veb9tck/ga-7n6zv0bx and the confirmed round-1 fix lineage ga-a2t9rj57; five source commits are team-authored. No stack or cascade. Hook path `.githooks` active; `git diff --check` PASS. Seven pre-existing untracked gate records are preserved byte-for-byte outside the publication checkout. The publish step commits only this record on an isolated branch cut at the reviewed source, checks exact reviewed ancestry and record size, and uses the evidence-qualified push wrapper. PR-open PASS authorizes no merge and excuses no red GitHub check; MPR owns CI/security disposition on the exact published head.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-9veb9tck.c3/evidence
