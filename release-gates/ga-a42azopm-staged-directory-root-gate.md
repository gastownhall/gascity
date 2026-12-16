# Staged-directory containment release gate

**Verdict:** **PASS**

Deploy ga-a42azopm; original build ga-cc5ut2kr; independent review ga-57rgq428. Gate round 2, 2026-12-16 UTC.
Repository gastownhall/gascity; target main; publication remote fork.

- Reviewed source: `c81df530bfa518114c464f3e225b86ee6aef36a0`.
- Reviewed implementation: `fa2151ff4a6546beafda25c26cee68046f9925bf`.
- Pinned base: `70e9d041ee2bba32ba45bc6bba958c96b829d21a`.
- Tested clean merge: `b6adb97d05f06948020205358b724ce64ec95f35`.
- Evidence root: `/var/tmp/gc-gate-ga-a42azopm-round2-jhi9xdo8`.
- Canonical execution record: `/var/tmp/gc-heavy-gate/runs/ga-a42azopm.c3/evidence/execution.json`.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — independent review binds to the exact source above. reviewer-added-tests.sh independently accepts the implementation-to-source additions-only pair, files=internal/runtime/k8s/staging_test.go. Corresponding old/new final trees independently compare equal. Historical review logs were not credited. |
| 2 | Acceptance criteria | PASS — all AC1–8 checked below; 39 named GREEN cases; 12 designated pre-fix assertion REDs; seven mutation checks killed by their named assertions. No live cluster was used. |
| 3 | Tests pass | PASS — canonical fresh full-suite run: 167289 PASS, 0 FAIL, 630 SKIP. All 28 owned names PASS; skips audited below; six required CI leaf jobs accounted. Native Windows execution is explicitly deferred to PR CI. |
| 4 | No unresolved HIGH findings | PASS — review reports no blocker/major finding. Accepted seed-copy check-then-use residual is explicit below; no broad security-completion claim. |
| 5 | Final branch clean | PASS — gated scratch has empty tracked/untracked status. Publication adds this gate report alone above the reviewed source; final commit and clean status are checked before push. Pre-existing scratch reports are preserved separately. |
| 6 | Merge state and build | PASS — clean merge result built with Bazel remote execution, local fallback disabled, all 1,531 default targets/nogo; rc0,157.112s. Scratch merge hooks were disabled; reviewed source history was unchanged. |
| 7 | Single feature theme | PASS — five files in internal/runtime/k8s, one directory-staging containment change. Real stack-aware ancestry guard rc0 with accepted deploy/build IDs; no stack, cascade, denylist exception or uncited commit. |

reviewer_tests_verified: fa2151ff4a6546beafda25c26cee68046f9925bf -> c81df530bfa518114c464f3e225b86ee6aef36a0 files=internal/runtime/k8s/staging_test.go
merge_state: clean (origin/main@70e9d041ee2bba32ba45bc6bba958c96b829d21a)
gate_base_kind: current-tip
gate_base: 70e9d041ee2bba32ba45bc6bba958c96b829d21a
gate_head: c81df530bfa518114c464f3e225b86ee6aef36a0
merge_validation: clean merge result built and vetted here; MPR retains merge authority and evaluates the current PR head/CI at merge time.

## Acceptance evidence

| AC | Verification |
|---|---|
| 1 | Canonical-root final-target classification, confined reads and open-before-header checked in source; T1–T15/T5b and both T20 variants named PASS. In-tree representation, ordinary content, ownership, special-file ordering and exact skipRel preserved. |
| 2 | Seed classification, warning plumbing and owning AGENTS.md invariant present. T16 unit and overlay-enabled pipeline PASS. Final seed copy remains path based/check-then-use; provider overlay sources and build-image traversal remain outside this bounded change. |
| 3 | All required T1–T23/T5b cases PASS by name, including quoting, provider cleanup and both race/seed evidence classes. Twelve designated pre-fix assertions independently RED; M1–M6/M2b all killed by named tests, not compiler failures. |
| 4 | Existing validator RED artifact resolves and precedes implementation. Independent RED verification uses its unchanged tests on the pinned base's current environment; no production plumbing was authored by this deploy. |
| 5 | Full owning tests, nogo, resource census and make -k check passed in the fresh canonical run; format/policy/drift and active hooks independently checked. No new source/test target, resource baseline or policy growth. |
| 6 | Zero-growth form(ii): base and merge complexity-check outputs byte-identical, SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90. Pinned complexity-diff rc0 prints no threshold changes; no baseline edit or Start growth. |
| 7 | Parent ga-0iw2cqij independently read OPEN. No overlay-source, A1/CH or seed-copy race completion is claimed; no parent/other work item was closed. |
| 8 | PR wording covers containment behavior, compatibility and measured evidence, with no sensitive host path, payload or reproduction recipe. Normal P2 admission and gate round cap honored. |

Named acceptance cases (actual unit-phase results; full list/digest in required-cases-unit-results.json):

```text
archive | TestTarDirContainment/T1_relative_in_tree_file PASS
archive | TestTarDirContainment/T2_absolute_in_tree_file PASS
archive | TestTarDirContainment/T3_absolute_escape PASS
archive | TestTarDirContainment/T4_relative_escape PASS
archive | TestTarDirContainment/T5_escaping_chain PASS
archive | TestTarDirContainment/T5b_leaves_then_returns_inside PASS
archive | TestTarDirContainment/T6_repository_shaped_escape PASS
archive | TestTarDirContainment/T7_in_tree_directory_link PASS
archive | TestTarDirContainment/T8_outside_directory_link PASS
archive | TestTarDirContainment/T9_broken_links PASS
archive | TestTarDirContainment/T10_looping_links PASS
archive | TestTarDirContainment/T11_ordinary_files PASS
archive | TestTarDirContainment/T12_shared_prefix_sibling PASS
archive | TestTarDirContainment/T13_leading_dot_names PASS
archive | TestTarDirContainment/T14_symlinked_configured_root PASS
archive | TestTarDirContainment/T15_link_at_skipRel PASS
archive | TestTarDirContainment/T15_link_into_skipped_subtree PASS
seed-unit | TestSeedExistingInstructionsContainment/T16_outside PASS
seed-unit | TestSeedExistingInstructionsContainment/T16_in_tree PASS
seed-unit | TestSeedExistingInstructionsContainment/empty_and_missing PASS
pipeline | TestStageFilesContainmentWarnings/T3_absolute_escape PASS
pipeline | TestStageFilesContainmentWarnings/T4_relative_escape PASS
pipeline | TestStageFilesContainmentWarnings/T14_configured_root PASS
pipeline | TestStageFilesContainmentWarnings/T21_quoted_entries PASS
pipeline | TestStageFilesContainmentWarnings/T9_T10_broken_and_looping PASS
pipeline | TestStageFilesContainmentDiagnosticsByCase/T5_escaping_chain PASS
pipeline | TestStageFilesContainmentDiagnosticsByCase/T6_repository_shaped_escape PASS
pipeline | TestStageFilesContainmentDiagnosticsByCase/T8_outside_directory_link PASS
pipeline | TestStageFilesContainmentDiagnosticsByCase/T12_shared_prefix_sibling PASS
pipeline | TestStageFilesConfinesInstructionSeed PASS
pipeline | TestStageFilesConfinesCopyFilesDirectory PASS
pipeline | TestStageFilesAllowsExplicitSingleFileLink PASS
pipeline | TestCityTemplateConfinesPackEntries PASS
pipeline | TestCopyToConfinesDirectoryAndReportsWarning PASS
pipeline | TestStageFilesRejectsAncestorSwap PASS
pipeline | TestStageFilesCompletesAfterContainmentSkip/T22_warning_writer PASS
pipeline | TestStageFilesCompletesAfterContainmentSkip/T22_nil_writer PASS
archive | TestTarDirRejectsAncestorSwap PASS
provider | TestStartCleansUpAfterStagingFailure PASS
```

Pre-fix proof: original RED source `6afaffae170092cc199e25f412dc63e1bdc4e8c9` merged cleanly onto pinned base `70e9d041ee2bba32ba45bc6bba958c96b829d21a`, producing `4fb4ecabbd551be339f882f17dd039b8ceecf57e`. Staging.go and provider.go are byte-identical at the original pre-fix base and this pinned base. All 12 designated assertions fail after successful build/nogo; red-results.json and red-check.log retain the focused proof. This is separate from full-suite evidence.

The initial historical checkout pinned a different worker environment and produced no test verdict; its scoped run was stopped and logs retained as setup-only evidence. Initial M5 scratch generation was rejected by nogo SA4006 before tests; that was not a kill. Corrected M5 discards its now-unused Stat value while retaining the error check. Only M5/M6 were then run; normal nogo remained enabled. Gated source was untouched throughout.

| Mutation | Named assertion failures |
|---|---|
| M1 | `TestStageFilesContainmentWarnings/T3_absolute_escape`, `TestStageFilesContainmentWarnings/T4_relative_escape`, `TestStageFilesContainmentDiagnosticsByCase/T5_escaping_chain`, `TestStageFilesContainmentDiagnosticsByCase/T6_repository_shaped_escape`, `TestStageFilesContainmentDiagnosticsByCase/T8_outside_directory_link` |
| M2 | `TestStageFilesContainmentDiagnosticsByCase/T12_shared_prefix_sibling` |
| M2b | `TestTarDirContainment/T13_leading_dot_names` |
| M3 | `TestTarDirRejectsAncestorSwap`, `TestStageFilesRejectsAncestorSwap` |
| M4 | `TestTarDirContainment/T14_symlinked_configured_root` |
| M5 | `TestTarDirRejectsAncestorSwap`, `TestStageFilesRejectsAncestorSwap` |
| M6 | `TestStageFilesContainmentWarnings/T3_absolute_escape` |

All seven mutation commands returned Bazel test-failure rc3 after build/nogo; original source restored. Raw diffs, logs and commands: mutations-combined.json and mutation-*.log.

## Canonical test evidence

test_cmd: canonical gate-criterion3.sh --repo /var/tmp/gc-merge-validate.9ejjm0bp --base 70e9d041ee2bba32ba45bc6bba958c96b829d21a --bead-json /var/tmp/gc-gate-ga-a42azopm-round2-jhi9xdo8/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-a42azopm.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-a42azopm.c3/evidence; detached, GC_GATE_REMOTE_ENABLED=1, GC_REMOTE_GATE_FLOOR_GIB=25, GC_REMOTE_GATE_CAP=2, GC_GATE_DELTA=shadow, GC_GATE_LOAD_DEFER_MAX=3, ISOLATED_TEST_BEAD=ga-a42azopm.
test_cmd_scope: full-suite
test_counts: PASS=167289 FAIL=0 SKIP=630
test_exec_mode: remote-exec
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-a42azopm.c3/evidence/remote/logs (607 retained logs including 14 native-floor logs; counted per job/top-level result, not distinct names)
test_exec_bep: /var/tmp/gc-heavy-gate/runs/ga-a42azopm.c3/evidence/remote/*.bep.json
farm_test_seconds: 13500.795
heavy_mode: none (HEAVY_MODE mode=none shard_required=- watch=-)
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)
waiver_ref: none (gascity has no waiver path)
failure_attribution: none (canonical suite has zero failures)
owned_topup: none required; all 28 owned tests ran in the canonical Linux unit phase
split_strict: not-required; no changed input matches the 17 storage globs; computed plan ok=true
delta_gate: shadow, decision=full, reason=not-gate-pr, applied=false
fallback_reason: none; no local restart or mixed suite
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 50.52051544189453, "waited_seconds": 0.001}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}

Actual phase flag records, copied from execution.json:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a42azopm.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a42azopm.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a42azopm.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a42azopm.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a42azopm.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

| Phase | Fresh remote results | Cached / retried | Phase window |
|---|---:|---|---|
| unit | 452 | 0 / 0 | valid, attempt1 |
| acceptance | 26 | 0 / 0 | valid, attempt1 |
| integration-packages | 97 | 0 / 0 | valid, attempt1 |
| integration-full | 17 | 0 / 0 | valid, attempt1 |
| integration-latency | 1 | 0 / 0 | valid, attempt1 |

Native floor: complete,14/14 commands exit0; remote admission released before floor. Native floor output includes 24 PASS/0FAIL/16SKIP top-level results; skips remain non-owned and audited.
threshold: 15
waited_seconds: 0
wait_timed_out: 0
run_start_load: 8.14
run_max_load: 11.93
run_mean_load: 10.71
run_readings: 7
wait_first_load: 8.14
wait_max_load: 8.14
wait_mean_load: 8.14
wait_readings: 1
read_errors: 0

latency_leg: complete, measured under clear probe, both named budget tests PASS; no latency result came from integration-full.

```text
GATE_FARM_PROBE waiting waited=0s load1=59.66 load5=66.27 load15=32.45 cpus=32 threshold=50 max_wait=600s
GATE_FARM_PROBE verdict=clear waited=20s load1=42.72 load5=61.97 load15=31.76 cpus=32 threshold=50 max_wait=600s
GATE_FARM_PROBE window readings=6 max_load1=42.72 over_threshold=0 threshold=50
```

diff_tests_executed (independent lane-aware reread, rc0):

```text
  TestCityTemplateConfinesPackEntries PASS (unit-2251cceadd8aa1870022.log)
  TestCopyDirToPodAcceptsFirstTarTrailerBlock PASS (unit-2251cceadd8aa1870022.log)
  TestCopyDirToPodCancellationReleasesProducer PASS (unit-2251cceadd8aa1870022.log)
  TestCopyDirToPodExecFailureBeforeReadingReleasesProducer PASS (unit-2251cceadd8aa1870022.log)
  TestCopyDirToPodExecFailureMidStreamReleasesProducer PASS (unit-2251cceadd8aa1870022.log)
  TestCopyDirToPodPreservesArchiveContents PASS (unit-2251cceadd8aa1870022.log)
  TestCopyDirToPodRequiresPodAcknowledgement PASS (unit-2251cceadd8aa1870022.log)
  TestCopyDirToPodShortSuccessfulExecIsIncomplete PASS (unit-2251cceadd8aa1870022.log)
  TestCopyDirToPodStreamsArchiveToExec PASS (unit-2251cceadd8aa1870022.log)
  TestCopyToConfinesDirectoryAndReportsWarning PASS (unit-2251cceadd8aa1870022.log)
  TestInitCityInPodKeepsUnstagedWorkDirInTemplate PASS (unit-2251cceadd8aa1870022.log)
  TestInitCityInPodRemovesPartialCopyAfterUploadFailure PASS (unit-2251cceadd8aa1870022.log)
  TestInitCityInPodSkipsDolt PASS (unit-2251cceadd8aa1870022.log)
  TestInitCityInPodSkipsSuccessfullyStagedNestedWorkDir PASS (unit-2251cceadd8aa1870022.log)
  TestInitCityInPodUsesCanonicalHQHostedIdentity PASS (unit-2251cceadd8aa1870022.log)
  TestSeedExistingInstructionsContainment PASS (unit-2251cceadd8aa1870022.log)
  TestStageFilesAllowsExplicitSingleFileLink PASS (unit-2251cceadd8aa1870022.log)
  TestStageFilesCompletesAfterContainmentSkip PASS (unit-2251cceadd8aa1870022.log)
  TestStageFilesConfinesCopyFilesDirectory PASS (unit-2251cceadd8aa1870022.log)
  TestStageFilesConfinesInstructionSeed PASS (unit-2251cceadd8aa1870022.log)
  TestStageFilesContainmentDiagnosticsByCase PASS (unit-2251cceadd8aa1870022.log)
  TestStageFilesContainmentWarnings PASS (unit-2251cceadd8aa1870022.log)
  TestStageFilesRejectsAncestorSwap PASS (unit-2251cceadd8aa1870022.log)
  TestStartCleansUpAfterStagingFailure PASS (unit-2251cceadd8aa1870022.log)
  TestTarDirContainment PASS (unit-2251cceadd8aa1870022.log)
  TestTarDirContainmentEmptyAndMissingRoot PASS (unit-2251cceadd8aa1870022.log)
  TestTarDirRejectsAncestorSwap PASS (unit-2251cceadd8aa1870022.log)
  TestTarDirSkippingExactSubtree PASS (unit-2251cceadd8aa1870022.log)
```

## Skip audit

skip_inventory: remote/skip-inventory.json retains614 farm skip records (511other,103environment-absence). All319 farm sites and47 floor sites are UNCHANGED; floor has74 nested skip records,16top-level. Import-closure evidence in skip-reach.json: only cmd/gc,internal/runtime,k8s can reach changed production inputs. Their relevant skips were re-run at the pinned base; other skips concern untouched platform/live-provider/tool/fixture gates outside that closure. No owned test skipped.

job-0: COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a14)
job-0: COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
job-1: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
job-2: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
job-3: COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
job-4: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

## Fast lane and CI accounting

fast_lane: PASS 2026-12-16T12:12:52Z; each lane used its own fresh view and gate-base.sh pin.

format_lane: PASS; fast-format.log
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9ejjm0bp head=b6adb97d05f0 tree=b531da98dc19 dir=/var/tmp/gc-fresh-tree.Xw1ojP modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.9ejjm0bp,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=70e9d041ee2bba32ba45bc6bba958c96b829d21a knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Xw1ojP
GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.89 run_max_load=14.55 run_mean_load=13.86 run_readings=7 wait_first_load=15.52 wait_max_load=15.52 wait_mean_load=15.21 wait_readings=2 read_errors=0
policy_lane: PASS; fast-policy.log
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9ejjm0bp head=b6adb97d05f0 tree=b531da98dc19 dir=/var/tmp/gc-fresh-tree.w2vI12 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.9ejjm0bp,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=70e9d041ee2bba32ba45bc6bba958c96b829d21a knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.w2vI12
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.34 run_max_load=13.55 run_mean_load=13.55 run_readings=1 wait_first_load=12.34 wait_max_load=12.34 wait_mean_load=12.34 wait_readings=1 read_errors=0
drift_lane: PASS; fast-drift.log
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9ejjm0bp head=b6adb97d05f0 tree=b531da98dc19 dir=/var/tmp/gc-fresh-tree.1XFFk0 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.9ejjm0bp,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=70e9d041ee2bba32ba45bc6bba958c96b829d21a knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.1XFFk0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.01 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.01 wait_max_load=13.01 wait_mean_load=13.01 wait_readings=1 read_errors=0
complexity_lane: PASS; fast-complexity.log
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9ejjm0bp head=b6adb97d05f0 tree=b531da98dc19 dir=/var/tmp/gc-fresh-tree.3AxEUD modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.9ejjm0bp,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=70e9d041ee2bba32ba45bc6bba958c96b829d21a knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.3AxEUD
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.95 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.95 wait_max_load=13.95 wait_mean_load=13.95 wait_readings=1 read_errors=0

Policy: make lint (nogo remote, no fallback), check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary and check-hooks. Drift: CI's make bazel-sync then git diff --exit-code. known_red_precheck: proceed/nothing-known-red; tracked routed-row guard passes (stale tracker ga-1ptv4jey). No suite started before all fast lanes passed.

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.9ejjm0bp 70e9d041ee2bba32ba45bc6bba958c96b829d21a c81df530bfa518114c464f3e225b86ee6aef36a0 fork; merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status; ci-required/closure.txt.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<artifact> python3 .github/workflows/scripts/runner_policy.py; rc0; ci-required/runner-policy-complete.log |
| changes | LOCAL-PASS | ci_required_triggers.py on the gated merged workflow, exact base/source and fork mode; rc0; ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | tool row: needs.changes.outputs.credential_provider == 'true'; no match |
| pack-gate | NOT-TRIGGERED | tool row: needs.changes.outputs.packs == 'true'; no match |
| windows-lane | LOCAL-PASS | All four original run steps with original cwd/env; rc0 each; ci-required/windows-lane-steps.json and windows-complete.log |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; EVERY-PR. Own allowlist/selector/herdr step import closures (default+integration Windows tags) reach none of the changed inputs; windows-native-reach.json. No Windows-only owned test. |

Windows cross-compilation job ran its exact original commands, one step at a time, in an isolated fresh view with the load wait; rc0 for all4:

```text
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

windows_reach: credential-provider-windows=none; windows-lane-test own job closure=none (not inferred from the credential helper). Both tagged owned-list and own Windows allowlist/selector/herdr closure computations retained. No native Windows test execution is claimed.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

This PASS authorizes PR-open. Merge only when CI / required is green on the exact PR head and the deferred native Windows job succeeds. No waiver, rebase, force-push, merge, live cluster, or broader parent completion.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-a42azopm.c3/evidence
