# Release gate: review quorum finalization

**Verdict:** **PASS**

Bead: ga-0z9qjb40. Evaluated 2026-12-14T20:23:14.777895+00:00.
Reviewed source: `066b55f996e1b4f5900c0f3c559eb405af46637d`. Own carry PR #9866 is provenance only. A new isolated deploy branch adds this record; original contributor authorship remains in history. The new PR supersedes #9866.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | MPR fix-merge approval, fix_pending=false, fix_commit equals reviewed source; post-fix verifier combined=clean. Fresh carry proof checks the live own PR and complete commit membership. |
| 2 | PASS | All four behavior contracts checked against code and five named passing tests below. |
| 3 | PASS | Full canonical local Bazel chain, native floor and measured latency completed. Raw counts166780PASS/1FAIL/621SKIP; the sole failure meets all four attribution clauses. All5 owned tests PASS. Six CI leaf jobs accounted below. |
| 4 | PASS | MPR post-fix verification has no concerns; actual mutation and token-accounting findings are fixed at the admitted head. Unresolved HIGH findings=0. |
| 5 | PASS | Reviewed/source and role worktrees were clean before the required record; publication verifies a clean checkout after committing only this record. |
| 6 | PASS | Clean merge result at the pinned base built/vetted via Bazel/nogo; no conflict or hand resolution. |
| 7 | PASS | One subsystem and feature: internal/reviewquorum finalization. Net diff contains only finalize.go and finalize_test.go; no internal agent documentation paths. |

## Source, review, and merge validation

merge_state: clean (origin/main@1e4529e632880b070a7f188b98e37e6f753982a4)
gate_base_kind: current-tip
gate_base: 1e4529e632880b070a7f188b98e37e6f753982a4
gate_head: 066b55f996e1b4f5900c0f3c559eb405af46637d
merge_head: 9122aafbdc27ea97bc6fdaf35f01f2faa5df4b4b
merge_tree: b8190765a6568f1e098880c1100327e1e5b68faa
merge_validation: merged tree built and vetted here; required CI and MPR retain the merge-time guarantee. The gate base remains this immutable SHA when origin/main advances.
criterion-6-merge-validated: bazel build --config=remote-exec --noremote_local_fallback //... -> exit0,1531targets,29029actions; GATE_STEP_RUN verdict=no-wait class=farm reason=executor-rc.
Full criterion-6 output retained: 141 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/c6-output.txt; SHA256 fd630fa69fd38db6f0231e61bc9b5e1606fb666a4bbb0aeca900f1d4330a83c3.
MPR run: /home/jaword/projects/gc-management/.gc/maintainer-pr-review/gastownhall-gascity/pr-9866/runs/20261207T143017Z. publish-result.json status=held_for_deploy_gate, category=fix-merge, fix_pending=false; fix_commit resolves to the admitted source. verification/verification-summary.json combined=clean; codex-verify.md concerns=none. Its older test runs and gate exceptions are not this gate’s evidence.
Full MPR publication record retained: 62 lines; /home/jaword/projects/gc-management/.gc/maintainer-pr-review/gastownhall-gascity/pr-9866/runs/20261207T143017Z/publish-result.json; SHA256 69300c3c2d664e59262a0bdd9b09d143c279ec540b3edb223397affc10cbe777.
Full MPR post-fix verification retained: 9 lines; /home/jaword/projects/gc-management/.gc/maintainer-pr-review/gastownhall-gascity/pr-9866/runs/20261207T143017Z/verification/verification-summary.json; SHA256 ef93ba7e8a82c3f9c0d6df8c7afd5e6cefb8434b09f0b69c8daa02e87bbe67ee.

## Acceptance criteria

| Behavior | Code and executed evidence |
|---|---|
| Transient/blocked lanes without read-only proof remain retryable. | Failed-lane classification precedes full proof validation; TestFinalizeSoftFailsTransientLaneWithoutReadOnlyProof PASS. |
| Affirmative mutation evidence stays a hard failure, including with a clean peer. | accountFailedLane checks changed paths and observed enabled failed enforcement; TestFinalizeTransientLaneWithObservedMutationHardFails and TestFinalizeTransientLaneWithFailedReadOnlyProofHardFailsWithCleanPeer PASS. |
| Failed/blocked lane token usage remains counted. | accountFailedLane adds usage before continuing; TestFinalizeTransientLaneUsageStillCounted PASS. |
| Unknown verdicts contribute no findings, evidence or usage. | Verdict validation precedes summary accumulation; TestFinalizeUnknownVerdictContributesNoFindingsEvidenceOrUsage PASS. |
The package currently has no importers in the tree. This changes its existing internal contract, introduces no primitive or configuration surface, and retains existing exported documentation. No acceptance criterion names complexity-check.

## Fast lane and runtime

fast_lane: PASS 2026-12-14T19:17:48.214012+00:00; all three lanes precede runtime/full suite.
format_lane: run-pinned-lint.sh -- make fmt-check -> exit0; golangci-lint pin/resolved2.14.0, mismatch=false.
policy_lane: make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix"; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary -> exit0.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback"; git diff --exit-code -> exit0.
Lanes used fresh-tree-run.sh outermost, gate-base.sh, load-gate-run.sh and isolated-test-run.sh, each detached and serial. For gascity the isolation wrapper explicitly passes through; the fresh committed view prevents prior-lane tree contamination. No claim of a stripped ambient environment is made.
Runtime probes: rootless Podman socket/ping/rootless=true and recorded ICU74 hashes OK. No server replacement or live-test opt-in was performed. Known-red precheck ran once, green; check-routed-test-rows passed with stale tracker ga-1ptv4jey.

fast-format: GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
fast-format: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.xRtLMNDW head=9122aafbdc27 tree=b8190765a656 dir=/var/tmp/gc-fresh-tree.05m3u0 modified=0 untracked=0 ignored=1 ignored_names=.bazelrc.local
fast-format: GATE_BASE_RECORD base=1e4529e632880b070a7f188b98e37e6f753982a4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.05m3u0
fast-format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=420 wait_timed_out=0 run_start_load=14.83 run_max_load=16.46 run_mean_load=14.59 run_readings=8 wait_first_load=17.38 wait_max_load=17.70 wait_mean_load=16.42 wait_readings=15 read_errors=0
Full fast-format output retained: 14 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/fast-format-output.txt; SHA256 2149ebb3ca6461a282214f30f7edf893811c627b85ce07297307a53e2398692a.
fast-policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.xRtLMNDW head=9122aafbdc27 tree=b8190765a656 dir=/var/tmp/gc-fresh-tree.QT3ZjR modified=0 untracked=0 ignored=1 ignored_names=.bazelrc.local
fast-policy: GATE_BASE_RECORD base=1e4529e632880b070a7f188b98e37e6f753982a4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.QT3ZjR
fast-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=90 wait_timed_out=0 run_start_load=14.17 run_max_load=15.53 run_mean_load=15.53 run_readings=1 wait_first_load=16.67 wait_max_load=16.67 wait_mean_load=15.48 wait_readings=4 read_errors=0
Full fast-policy output retained: 116 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/fast-policy-output.txt; SHA256 5fd49a500f6949a514e236d7e4ded1b45560db15d4954e477dea5f5df6a9bf0e.
fast-drift: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.xRtLMNDW head=9122aafbdc27 tree=b8190765a656 dir=/var/tmp/gc-fresh-tree.rN4HZK modified=0 untracked=0 ignored=1 ignored_names=.bazelrc.local
fast-drift: GATE_BASE_RECORD base=1e4529e632880b070a7f188b98e37e6f753982a4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.rN4HZK
fast-drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.78 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.78 wait_max_load=14.78 wait_mean_load=14.78 wait_readings=1 read_errors=0
Full fast-drift output retained: 59 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/fast-drift-output.txt; SHA256 3fa1ee8c0d4da299c040e7f80aeb437e2a06e8b46263ac5d1cec50789c8663e4.
runtime: GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
runtime: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.xRtLMNDW head=9122aafbdc27 tree=b8190765a656 dir=/var/tmp/gc-fresh-tree.vO3nEj modified=0 untracked=0 ignored=1 ignored_names=.bazelrc.local
runtime: GATE_BASE_RECORD base=1e4529e632880b070a7f188b98e37e6f753982a4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.vO3nEj
runtime: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.27 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.27 wait_max_load=14.27 wait_mean_load=14.27 wait_readings=1 read_errors=0
Full runtime output retained: 20 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/runtime-output.txt; SHA256 995d5991dbfa38ddb271c9ad98106390f55cf371ef0e2eb208f79063c5dd6bf4.

## Full suite and retained evidence

heavy_mode: none (HEAVY_MODE mode=none shard_required=- watch=-).
test_exec_mode: local; automatic selector reason=not-own-author:pr-commit-author-not-ours. Contributor-authored carry commits were kept off the remote test farm.
test_cmd_scope: full-suite
waiver_ref: none (gascity has no waiver path).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/logs
ci_lane_run: n/a (no CI-configuration diff).
platform_lane_log: n/a (no Windows-owned test).
external_lane_accounted: none.
Canonical launch:
```sh
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3 --key b8190765a6568f1e098880c1100327e1e5b68faa -- env GC_GATE_REMOTE_ENABLED=1 ISOLATED_TEST_MIN_FREE_GB=45 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-0z9qjb40 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.xRtLMNDW --base 1e4529e632880b070a7f188b98e37e6f753982a4 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/bead-before-c3.json --owned /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/diff-owned.txt --pr-json /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/pr-before-c3.json --run-dir /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence
```

test_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-local-bazel-run.py --leg-dir /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local --owned /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/diff-owned.txt --split-strict-plan /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/split-strict-plan.json
The canonical runner executed make -k check plus full acceptance, integration packages and integration-full targets with fork-cache/ci, --nocache_test_results, GoTestRun=+no-cache and verbose retained logs. The prescribed two latency tests were split out and then both measured PASS under a clear probe. No custom command, package selection, cached test result, isolated retry, or reviewer test result supplies the suite evidence.

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/logs logs=605 logs_with_results=534
test_counts: PASS=166780 FAIL=1 SKIP=621
  (top-level result lines, column 0, summed over the 605 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-00d2def21899eb67d1d3.log unit-019ea2cdfa4024c85adf.log unit-0465dba8ce6f19c6e688.log unit-0a67932b49e7cad35c13.log unit-16c78079980932d6579c.log unit-16e996640e6e211216f1.log unit-199778b4a207dcd391d2.log unit-19de977cb928681df265.log unit-232a8989dedebad0f9bd.log (+59 more)
failed: TestNativeDoltStoreConditionalWriteRefusesAStaleListedRevision (integration-packages-cd2949dee3e6f8c4d6bd.log)
diff_tests_executed:
  TestFinalizeSoftFailsTransientLaneWithoutReadOnlyProof PASS (unit-6c83dd13e3153ecbe31f.log)
  TestFinalizeTransientLaneUsageStillCounted PASS (unit-6c83dd13e3153ecbe31f.log)
  TestFinalizeTransientLaneWithFailedReadOnlyProofHardFailsWithCleanPeer PASS (unit-6c83dd13e3153ecbe31f.log)
  TestFinalizeTransientLaneWithObservedMutationHardFails PASS (unit-6c83dd13e3153ecbe31f.log)
  TestFinalizeUnknownVerdictContributesNoFindingsEvidenceOrUsage PASS (unit-6c83dd13e3153ecbe31f.log)
GATE_TEST_EVIDENCE_RESULT ok: 5 diff-owned tests verified by name
```

Counts are top-level executions summed across jobs, including native floors; they are not unique-test counts. The supported reader’s exact command was python3 gate-test-evidence.py --logs /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/logs --owned /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/diff-owned.txt; exit0.
Raw launcher result remains exit80, criterion3_valid=false, criterion3_valid_if_attributed=true. All590 declared jobs started and completed:589ok/1named failure/0holes, with no skipped phase or infrastructure evidence error. This gate accepts that named failure only through criterion3a, as proved below; no raw failure was converted to a green result.
Full reader output retained: 12 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/reader-whole.txt; SHA256 3031f54cd87a661e8ad5e849bd21727df4796612a4ae167ac585c0fc8e742b8c.
Full source ownership and all test hunks retained: 43 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/diff-owned-explain.txt; SHA256 c6b8cea5b1de2b7c9dbcc9afc41776cf61264013f231f347920afdb2fcf8bd95.
Full Bazel chain audit retained: 159 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/bazel-chain.json; SHA256 860b5dfa434de0b0d57be2f0d3b291ceb5dfad7f0322f0b969a8ab1e0fb366c2.
Full restart accounting retained: 40 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/restart.json; SHA256 4cccbb488c57b2572b2432c118f01dbeba5ef9b43a4fa65ca73908d97dc10064.
Full native floor and load details retained: 975 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/floor-topup.json; SHA256 804b9c9bee9f891ae666151fe33cbcb16c7ca1ec243ab180d646ada163a122fc.
Full owned top-up details retained: 1 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/owned-topup.json; SHA256 37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570.
Full latency details retained: 62 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/latency-leg.json; SHA256 a874461b04fdd523af47d50e57172940f0a493da2225a29d646f38f4062c30c3.
disk_admission: C6 wrapper observed55.1GiB free before execution (its default floor40); explicit recorded free-byte checks exceeded the mayor’s45GiB floor. Later fast/runtime/C3 wrappers explicitly used ISOLATED_TEST_MIN_FREE_GB=45. Local-heavy admission cleared at60.4GiB before C3, classfloor40/cap3; no admission knob was changed to bypass a wait.
Full disk check retained: 6 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/disk-admission.json; SHA256 dcd3995dfcd31c53e9ac81e8ecad15ec99c59dde8f1f89b71fd895817cbe7b1c.
Load observations (ordinary bounded waits may time out; the separate latency probe must clear):
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.11 run_max_load=125.48 run_mean_load=61.40 run_readings=103 wait_first_load=14.11 wait_max_load=14.11 wait_mean_load=14.11 wait_readings=2 read_errors=0 prewait_s=0
GATE_RUN_EXIT rc=80 state=failed
LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=25.01 run_max_load=24.22 run_mean_load=22.48 run_readings=7 wait_first_load=108.61 wait_max_load=108.61 wait_mean_load=54.47 wait_readings=21 read_errors=0
Latency probe: waited0s, load1=13.80/load5=19.94, threshold50;11readings,maxload1=15.38,over_threshold=0. Both required latency tests PASS on attempt1. Whole-run telemetry degraded=governor; source_error=0. The observed host load is recorded and is not offered as causal proof for the failure.
Full full suite driver output retained: 1220 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/c3-output.txt; SHA256 8939b40e44d33f783171d12810c02936628c81bcbca79b5dad04d41cb3e956d3.

## Criterion3a: sole failure attribution

failure_attribution: TestNativeDoltStoreConditionalWriteRefusesAStaleListedRevision -> ga-vkhfnj; mechanism proof3(a) landed. No inconclusive branch, waiver, narrowed retry or base rerun.
Actual failure: internal/beads/native_dolt_store_list_revision_integration_test.go:145, initial store.Create before revision assertions; MySQL TCP read timeout followed by indeterminate commit/invalid connection. Test duration33.96s, integration-packages shard15/16, linux-sandbox, attempt1, FAILED.
Clause1: official --site UNCHANGED, line_in_hunk=no, func_touched=no, shared_hunks_in_file=0. All changed test hunks lie in the five new finalize test bodies; no shared/helper hunks exist.
Clause2: opened existing root-condition tracker ga-vkhfnj (created2026-08-29), read all318 prior comments, searched open exact-test trackers and closed fix signatures. This exact named signature has no prior hit; closed lookup NONE across152 trackers. Related prior different-test native-Dolt timeout/indeterminate-commit comment88b9075f-64b0-5fa6-95b3-aef9e33bcef6 is disclosed, without treating other tracker signatures as this signature.
Fresh sighting comment79db53d4-a04f-561f-9ab7-b533825dbe0b was independently read back and its full text matched. Root-condition tracker is not a dispatchable fix bead.
Clause3(a): go list -mod=readonly -test -deps for the failing internal/beads test binary under default and integration tags in the actual merged source.54 and57 module-package directories respectively; neither closure contains the sole changed production package internal/reviewquorum. Nearest-package ownership compared for the changed non-test input, not one-hop grep.
Clause4: no failing/changed package or path overlap. Two existing files changed, no new test file, build target, import, resource-bearing census/policy row or suite target. No new declared/undeclared resource load of the condition.
This is the first exact named signature blocking a deploy under the repeat-signature rule, not a repeated already-blocking signature. Earlier attempts on this bead were held for a different ACL condition and remain historical failures. A recurrence of this signature takes the hold/escalation rule.
Full attribution site retained: 1 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/failure-evidence/site.txt; SHA256 0745d495ee640cd1ffb78b22a22cd7ca3e3bb20c9b50feaa62192e51d3c37f68.
Full full import-closure proof retained: 150 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/failure-evidence/import-proof.json; SHA256 4905e23ff1dfec62fe96d67f4aa18d33e419754626bf44dbe3bb483df117dbef.
Full tracker history search retained: 13 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/failure-evidence/history-match.json; SHA256 6aeb9e6cf138896d40faf5da1a3fad61d06f4592f18d3475883ee1dfee4aaa62.
Full tracker comment readback retained: 7 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/failure-evidence/tracker-comment-verified.json; SHA256 2dfb532a4474b6e71a50fc3844e17c939aca3020ef7a63ea152a0029ac2ac788.
Full raw failing test log retained: 5710 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/failure-evidence/shard-15.test.log; SHA256 8e99e0917a1a36186903c1111fda4bc41bebc7d9c6a30ddb32fc8665ab0e1569.
Full raw failing XML retained: 1354 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/failure-evidence/shard-15.test.xml; SHA256 8ce1b97e1c447bc84485c5b3dc8d3c1e324be76135f07fce8acf4d9524b86eee.

## Non-owned skipped tests

skip_justification: 604 canonical inventory rows, 520 other/process-tier/capability/fixture guards and84 environment-absence rows; retained per-row reason/log/source. All resolve to300 ordinary plus15 common helper sites, all315 officially UNCHANGED, no shared/helper diff hunks, no skip in changed reviewquorum package. All17 native-floor top-level SKIP names are covered by the same inventory (621 total top-level SKIP events). No changed helper or t.Helper boundary reaches these guards; all five owned rows passed. This accounts for skips rather than claiming they executed.
Full skip inventory retained: 4834 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/skip-inventory.json; SHA256 35d7f558ac9460dd7e2eb2f94040d70f46b08f6b072eb04a28ecd7539c1227af.
Full skip proof summary retained: 18 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/skip-proof-summary.json; SHA256 d85fbf5070b52a254f0c0f13b5477d42016b068ab90c8e48bad0ccb15a8a71d1.
Full ordinary skip sites retained: 300 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/skip-sites-proof.txt; SHA256 358c3b4dd318eede0fd0edc9ee7a94ea9ed6690f29084c1f34f37bedc3e7b671.
Full common skip sites retained: 15 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/skip-common-sites-proof.txt; SHA256 bf8b5cdaf59cdf1a025703ea1af140dbf065b61760fc1ce4a30995f35a139bde.
Full common source mapping retained: 408 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/skip-common-source-map.json; SHA256 dba582e66fea4f3cf1fc780a54ee0e6ca9abf245d20a1f2244555accc0a1b6be.
Full native-floor crosscheck retained: 353 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/skip-floor-crosscheck.json; SHA256 811b63e6d4b628a3f943e829d21aa46a6c786ae8498d8304dea5610fb59f6c84.

## CI-required accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.xRtLMNDW 1e4529e632880b070a7f188b98e37e6f753982a4 066b55f996e1b4f5900c0f3c559eb405af46637d fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293

```text
diff 1e4529e632880b070a7f188b98e37e6f753982a4...066b55f996e1b4f5900c0f3c559eb405af46637d: 2 changed files
  filter packs                no match
  filter credential_provider  no match
  filter shared               no match
suite_mode: filtered  (shared filter did not match)

ci-required needs 7 jobs; transitive closure 7 jobs
job key                                  kind       runs-on                    trigger
runner-policy                            LEAF       linux                      EVERY-PR
changes                                  LEAF       linux                      EVERY-PR
check                                    AGGREGATOR linux                      EVERY-PR
  credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
  pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
  windows-lane                           LEAF       linux                      EVERY-PR
  windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR

6 LEAF jobs need a status; the rest are rolled up through their needs.
```

ci_required_accounting:
```text
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.xRtLMNDW 1e4529e632880b070a7f188b98e37e6f753982a4 066b55f996e1b4f5900c0f3c559eb405af46637d fork; exit0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/ci-required-triggers.txt
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/ci-required/runner-policy.outputs python3 .github/workflows/scripts/runner_policy.py; exit0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/ci-required/runner-policy.log; nonempty GITHUB_OUTPUT /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/ci-required/runner-policy.outputs
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | cwd=.: GOOS=windows go build ./...; cwd=.: GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; cwd=tools/nogo: GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...; cwd=.: GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; exit0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/ci-required/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; own Windows test-binary closure from both workflow package lists and explicit herdr prompt-suffix step, exit0: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/ci-required/windows-native-closure.txt; reached paths=none; vet results=[]; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/ci-required/windows-native-reach.json
```

windows_reach.windows-lane-test: none.
Computed this job’s own Windows test-binary closure from both package lists and its explicit herdr prompt-suffix step, CGO_ENABLED=0. It does not reuse the credential-provider helper. The changed reviewquorum source is outside that closure; the non-Linux deferral is complete. Runner-policy output resolves the cross-compile runner to Linux and the native runner to Windows.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.
host_gaps: none.
Gate PASS authorizes PR-open. MPR must wait for CI / required green and successful native Windows tests at the published head before merging. The deployer never merges.
Full runner-policy output retained: 8 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/ci-required/runner-policy.outputs; SHA256 60d73c852e5268195bfb4bf508a33a627d3b4bfd377863aa6c17826116efbbf9.
Full CI commands retained: 30 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/ci-required/windows-lane-steps.json; SHA256 a64ba785830edbd4c73da6647cf32ebabc4c710634e59ed2b6c54ee712dc14f2.
Full CI job output retained: 543 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/ci-required/windows-lane-output.txt; SHA256 fde76c12ed3673691b9b2c79a4ab208c83f632752856eacab02e0543b952089d.

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.xRtLMNDW head=9122aafbdc27 tree=b8190765a656 dir=/var/tmp/gc-fresh-tree.QiuPBv modified=0 untracked=0 ignored=2 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/
GATE_BASE_RECORD base=1e4529e632880b070a7f188b98e37e6f753982a4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.QiuPBv
LOAD_GATE_SUMMARY threshold=15 waited_seconds=90 wait_timed_out=0 run_start_load=14.80 run_max_load=22.97 run_mean_load=19.81 run_readings=8 wait_first_load=16.58 wait_max_load=16.58 wait_mean_load=15.74 wait_readings=4 read_errors=0
```

Full native Windows reach retained: 40 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/ci-required/windows-native-reach.json; SHA256 3703ec5a0a0e62c466a2bdbbffe88ea0dfb1d0d100f862a71c0d4294de7b1f5c.

## Machine record and retention

The following approved compaction elides only large arrays; full raw records and kept log/XML artifacts retain their hashes and paths.

```json
{"test_exec_mode":"local","fallback_reason":"not-own-author:pr-commit-author-not-ours","exit_code":80,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local","gate_base":"1e4529e632880b070a7f188b98e37e6f753982a4","gate_head":"066b55f996e1b4f5900c0f3c559eb405af46637d","admission":{"class":"local-heavy","floor_gib":40.0,"free_gib":60.48767852783203,"waited_seconds":0.001,"cap":3,"prewait_s":0.011},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"test_cmd":["/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-local-bazel-run.py","--leg-dir","/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local","--owned","/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/diff-owned.txt","--split-strict-plan","/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/split-strict-plan.json"],"criterion3_valid":false,"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"runner":"bazel","icu74":{"verdict":"OK","provenance":"recorded","lines":["GATE_ICU74 lib=libicui18n.so.74 file=\"/usr/local/lib64/icu74-compat/libicui18n.so.74.2\" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes","GATE_ICU74 lib=libicuuc.so.74 file=\"/usr/local/lib64/icu74-compat/libicuuc.so.74.2\" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes","GATE_ICU74 lib=libicudata.so.74 file=\"/usr/local/lib64/icu74-compat/libicudata.so.74.2\" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes","GATE_ICU74 verdict=OK provenance=recorded sonames=\"libicui18n.so.74 libicuuc.so.74 libicudata.so.74\""]},"latency_split":{"tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"skip_regex":"^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","package":"./test/integration","tags":"integration","threshold":50,"hold_max":600,"poll":10,"attempts":2,"probe":"/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-farm-probe.sh","probe_text_sha256":"7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27","go_timeout":"30m"},"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":0.0,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=13.80 load5=19.94 load15=42.70 cpus=20 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=11 max_load1=15.38 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 15.03 19.38 41.43 12/4918 4158019"],"window":{"readings":11,"max_load1":"15.38","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"bazel_chain":{"schema":1,"runner":"gate-local-bazel-run.py","clean":true,"errors":[],"phases":{"unit":{"argv":["make","-k","check","BAZEL_FLAGS=--config=fork-cache --config=ci --rewind_lost_inputs --remote_download_outputs=toplevel --keep_going --nocache_test_results --modify_execution_info=GoTestRun=+no-cache --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/unit.bep.json"],"rc":0,"start_ms":1797275899100,"end_ms":1797276621784,"log":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/unit.make.log","bep":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/unit.bep.json","errors":[],"results":450,"passed":450,"failed":0,"strategies":{"linux-sandbox":450}},"unit-leg2":{"argv":["make","-k","check","BAZEL_FLAGS=--config=fork-cache --config=ci --rewind_lost_inputs --remote_download_outputs=toplevel --keep_going --nocache_test_results --modify_execution_info=GoTestRun=+no-cache --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/unit.bep.json"],"rc":0,"start_ms":1797275899100,"end_ms":1797276621784,"log":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/unit.make.log","bep":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/unit.bep.leg2.json","errors":[],"results":1,"passed":1,"failed":0,"strategies":{"processwrapper-sandbox":1}},"acceptance":{"argv":["/home/jaword/projects/gc-management/packs/actual/all/scripts/gascity-bazel-legs.sh","test","--config=fork-cache","--config=ci","--rewind_lost_inputs","--remote_download_outputs=toplevel","--keep_going","--nocache_test_results","--modify_execution_info=GoTestRun=+no-cache","--test_env=GO_TEST_WRAP_TESTV=1","--build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/acceptance.bep.json","--config=acceptance","//test/acceptance:acceptance_test","//test/acceptance:acceptance_solo_tests"],"rc":0,"start_ms":1797276622202,"end_ms":1797276882732,"log":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/acceptance.stdout","bep":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/acceptance.bep.json","errors":[],"results":25,"passed":25,"failed":0,"strategies":{"linux-sandbox":25}},"integration-packages":{"argv":["/home/jaword/projects/gc-management/packs/actual/all/scripts/gascity-bazel-legs.sh","test","--config=fork-cache","--config=ci","--rewind_lost_inputs","--remote_download_outputs=toplevel","--keep_going","--nocache_test_results","--modify_execution_info=GoTestRun=+no-cache","--test_env=GO_TEST_WRAP_TESTV=1","--build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/integration-packages.bep.json","--config=integration","//test:integration_packages"],"rc":3,"start_ms":1797276882740,"end_ms":1797277457995,"log":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/integration-packages.stdout","bep":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/integration-packages.bep.json","errors":[],"results":97,"passed":96,"failed":1,"strategies":{"linux-sandbox":97}},"integration-full":{"argv":["/home/jaword/projects/gc-management/packs/actual/all/scripts/gascity-bazel-legs.sh","test","--config=fork-cache","--config=ci","--rewind_lost_inputs","--remote_download_outputs=toplevel","--keep_going","--nocache_test_results","--modify_execution_info=GoTestRun=+no-cache","--test_env=GO_TEST_WRAP_TESTV=1","--build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/integration-full.bep.json","--config=integration","--test_arg=-test.v","--test_arg=-test.skip=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","//test/integration:integration_test"],"rc":0,"start_ms":1797277458066,"end_ms":1797278084317,"log":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/integration-full.stdout","bep":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/integration-full.bep.json","errors":[],"results":17,"passed":17,"failed":0,"strategies":{"linux-sandbox":17}}},"make":{"rc":0,"kind":"clean","legs":{"verdict":"PASS","legs_run":2,"notes":[]}},"floor_rc":0,"owned_topups":[],"left_to_latency_leg":[],"jobs":590,"failed_jobs":["integration-packages-cd2949dee3e6f8c4d6bd"],"skipped_phases":[],"config":"fork-cache","skip_regex":"^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","output_base":"/home/jaword/.cache/bazel/_bazel_jaword/55d2ffd3b7021de2ce9a4296309ac619","legs":"/home/jaword/projects/gc-management/packs/actual/all/scripts/gascity-bazel-legs.sh"},"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":35133}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":25.01,"run_max_load":24.22,"run_mean_load":22.48,"run_readings":7,"wait_first_load":108.61,"wait_max_load":108.61,"wait_mean_load":54.47,"wait_readings":21,"read_errors":0}},"owned_topup":[],"skip_inventory":{"counts_by_reason_class":{"other":520,"environment-absence":84},"top_level_counts_by_reason_class":{"other":253,"environment-absence":39},"tests":{"elided_array":{"items":604,"bytes":216370}}},"restart":{"complete":true,"declared":590,"started":590,"ok":589,"failed":1,"named":1,"holes":0,"reasons":[],"exit_code":1,"for_this_exit_code":true,"restart_json":"/var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/restart.json"},"farm_test_seconds":0,"pending_test_attribution":[{"test":"TestNativeDoltStoreConditionalWriteRefusesAStaleListedRevision","job":"integration-packages-cd2949dee3e6f8c4d6bd","log":"integration-packages-cd2949dee3e6f8c4d6bd.log"}],"criterion3_valid_if_attributed":true,"restart_exit_code":1,"test_counts":{"PASS":166780,"FAIL":1,"SKIP":621},"diff_tests_executed":"diff_tests_executed:\n  TestFinalizeSoftFailsTransientLaneWithoutReadOnlyProof PASS (unit-6c83dd13e3153ecbe31f.log)\n  TestFinalizeTransientLaneUsageStillCounted PASS (unit-6c83dd13e3153ecbe31f.log)\n  TestFinalizeTransientLaneWithFailedReadOnlyProofHardFailsWithCleanPeer PASS (unit-6c83dd13e3153ecbe31f.log)\n  TestFinalizeTransientLaneWithObservedMutationHardFails PASS (unit-6c83dd13e3153ecbe31f.log)\n  TestFinalizeUnknownVerdictContributesNoFindingsEvidenceOrUsage PASS (unit-6c83dd13e3153ecbe31f.log)\nGATE_TEST_EVIDENCE_RESULT ok: 5 diff-owned tests verified by name\n"}
```

Full execution.json retained: 6146 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/execution.json; SHA256 5ae9521daf9b4a68b3ef2ae6851eb91a2ef4926c69e2c9b38ab73fa2fdfd038b.
Full retention verification retained: 7 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/retention-verification.json; SHA256 3e54aa833b2f3e5ec63f19230df1152047c0e8a6a05f476ef1926eac0932374a.
Full canonical-log SHA256 manifest retained: 3027 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-0z9qjb40-g7hc48gs/retained-logs-sha256.json; SHA256 9ead766c917f601391fbde8174b93f92cfaf4fce9b5df727611e19463e81f0a8.
Full acceptance-artifacts.json retained: 802 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/acceptance-artifacts.json; SHA256 700edac2993f40cdc982801e88be9dfc85b618a0ccccc6dda2fb8ca2df502c2f.
Full integration-full-artifacts.json retained: 546 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/integration-full-artifacts.json; SHA256 d4dc115068dbbfe0a2f40716e00b1d4f9ae42eed92eb49e0bc38ece80caf0c87.
Full integration-packages-artifacts.json retained: 3106 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/integration-packages-artifacts.json; SHA256 fa6cbe5951aef4b36053b96f297db5d1ca10764221d77f31f5450ae87190a68c.
Full unit-artifacts.json retained: 14402 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/unit-artifacts.json; SHA256 24e4be00ceb75c3dad7424de818a9f517b826b7ab6e088c7a17f4798053939c4.
Full unit-leg2-artifacts.json retained: 34 lines; /var/tmp/gc-heavy-gate/runs/ga-0z9qjb40.c3/evidence/local/unit-leg2-artifacts.json; SHA256 fb639482fde7178866578a9eb750e33cceea277f5d662c35c9fcc78261d3520d.

assert_deploy_ancestry_scope: ACCEPTED BY PROOF — PR #9866 of gastownhall/gascity head 066b55f996e1: 3 commit(s) accepted by proof, not by citation (bead ga-0z9qjb40 names (mpr-verdict:pr-9866); MPR run 20261207T143017Z approved this head; GitHub: PR open, by quad341, at this head, all 4 commits listed)


Publication ancestry proof, freshly read:
assert_deploy_ancestry_scope: ACCEPTED BY PROOF — PR #9866 of gastownhall/gascity head 066b55f996e1: 3 commit(s) accepted by proof, not by citation (bead ga-0z9qjb40 names (mpr-verdict:pr-9866); MPR run 20261207T143017Z approved this head; GitHub: PR open, by quad341, at this head, all 4 commits listed)
