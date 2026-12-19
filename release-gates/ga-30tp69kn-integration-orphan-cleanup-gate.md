# Integration orphan cleanup release gate

**Verdict:** **PASS**

Bead: ga-30tp69kn; build lineage: ga-fld5rg / ga-ccxarc1h; review: ga-9qiky9kr.
Reviewed source: 006e1a4f09808aa46426f2499a23285fab896513
gate_base: 576a36ba703e3e24f6a8857f62d18b06765e4558
Validation merge: 4994abdc1c62eeb0d0e0c66c6a8d657bdb261cf6
DEPLOY_MODE: remote; BASE_REF: origin/main; push remote: fork.
merge_state: clean (origin/main@576a36ba703e3e24f6a8857f62d18b06765e4558)
gate_base_kind: current-tip
merge_validation: merged result built and vetted, hooks off for scratch commit; no rebase. MPR checks current merge readiness.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Style, security and spec review PASS in ga-9qiky9kr at the exact reviewed source; no carryover. |
| 2 | PASS | Four owned tests verify dispatcher spellings/negative cases, root-scoped proxy killsets, exact positive owner-tag parsing, and real dead-owner/live-owner child reaping. Explicit integration-tag vet and resource census pass. Post-integration host census below shows no readable tagged orphans. |
| 3 | PASS | Full five-phase suite, native floor, independent retained-log read, pinned-base SKIP comparison and required CI-job accounting below. |
| 4 | PASS | No unresolved HIGH review findings. Low style nits do not block. |
| 5 | PASS | Reviewed source checkout clean before adding only this record; final publication requires a clean committed branch. |
| 6 | PASS | bazel build --config=remote-exec --noremote_local_fallback //... on the validation merge: 1531 targets; build/nogo exit 0. |
| 7 | PASS | One theme: integration-harness process cleanup plus its resource ledger (subprocess count 11 to 13). Two source files, +283/-6. |

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ycsW5L --base 576a36ba703e3e24f6a8857f62d18b06765e4558 --bead-json /var/tmp/gate-ga-30tp69kn.j9qpLf/bead.json --owned /var/tmp/gate-ga-30tp69kn.j9qpLf/owned.tsv --run-dir /var/tmp/gate-ga-30tp69kn.j9qpLf/c3/evidence
All five Bazel phases force --nocache_test_results --noremote_local_fallback --config=ci --keep_going and verbose Go results. Unit runs make -k check; acceptance includes solo targets; integration packages and full integration run tagged; latency runs separately.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_exec_bep: unit=451/451, acceptance=25/25, integration-packages=97/97, integration-full=17/17, integration-latency=1/1 fresh remote results; total 591; 0 cached locally/remotely, 0 retried, 0 other strategy; all windows verified.
Unit: 316/316 targets; acceptance: 8/8; integration-packages: 40/40; full integration: 17/17 shards (slowest 355.7s).
test_counts: PASS=167225 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 607 logs; a test that several jobs run counts once per job; sub-tests are not counted)
diff_tests_executed:
  TestIntegrationBDProxyKillSetMatchesOnlyRootedProxies PASS (integration-full-018c976b648ae474d224.log)
  TestIntegrationOwnerPIDFromEnviron PASS (integration-full-40a57ff329ade1bacee5.log)
  TestIsIntegrationControlDispatcherCmd PASS (integration-full-70578ef33af95a4bb214.log)
  TestSweepOwnerTaggedTestProcessesReapsOnlyChosenOwners PASS (integration-full-0c1c194fca4897b865f3.log)
GATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name
test_log_dir: /var/tmp/gate-ga-30tp69kn.j9qpLf/c3/evidence/remote/logs
waiver_ref: none
failure_attribution: none (0 failures)
heavy_mode: none
split_strict: not-required; none of the 17 storage path globs match.
delta_gate: shadow, full, reason=not-gate-pr; no narrowing.
rbe_state: eligible; valid certificate; worker-env tree and origin/main pins match (execution.json).
fallback_reason: none
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 53.35643005371094, "waited_seconds": 0.001}
farm_test_seconds: 14585.914
owned_topup: none required.
floor_topup: complete; 16/16 steps exit 0; cmd/gc namespace proof, compile and contained run pass; suspect containment skips=0. Native systemd integration test PASS 29.06s.
latency_leg: measured, both named budgets PASS on first attempt under clear probe; waited 30s; max_load1=45.19 < 50; 0 over-threshold samples.
load_native_floor: {"read_errors": 0, "run_max_load": 11.56, "run_mean_load": 9.18, "run_readings": 7, "run_start_load": 6.26, "threshold": 15, "wait_first_load": 6.26, "wait_max_load": 6.26, "wait_mean_load": 6.26, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
platform_lane_log: n/a (no Windows-tagged owned test)
ci_lane_run: n/a (no CI-configuration diff)

skip_justification: inventory retains 630 top-level SKIPs across repeated jobs. Outside test/integration these are unchanged opt-in, platform, fixture-mode or environment skips: no modified Go source can be imported from this package's _test.go helpers into another package's test binary. The ledger TOML changes subprocess bookkeeping only, and its owning resourcecensus tests passed. Within test/integration all 14 remote SKIPs were compared by name at the exact pinned base, using the same remote Bazel integration target/configuration/17 shards with only a test-name filter added for this comparison (not criterion-3 scope). All sites are line_in_hunk=no, own bodies unchanged. Ten SHARED-HUNKS in integration_test.go cover TestMain and cleanup helpers (sweepIntegrationProcesses, owner-tag scanner/parser, Dolt/proxy cleanup and flag parsing); the matching base SKIPs show none introduced a skip. Reasons are explicit disabled bd conformance, optional bd-persistence version flag, disabled flaky async unregister, Linux /proc versus macOS fallback, secondary-uid permissions, and missing farm systemd runtime; unchanged reason lines are retained below. The native floor executes the farm-skipped systemd case and passes it. No native integration SKIP remains.
Base comparison evidence: /var/tmp/gate-ga-30tp69kn.j9qpLf/base-skips-output.txt; head inputs are unchanged symlinks to retained full-integration logs in /var/tmp/gate-ga-30tp69kn.j9qpLf/head-integration-skip-logs; owned-explain.txt, skip-sites.txt, skip-comparison.txt. No COMPARE-NOTE normalization was needed.

```text
COMPARE pre-existing   TestDoltPersistence_CloseStatusSurvivesSubsequentBdWrite  head=dolt_persistence_test.go:449  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestStartDrift_SystemdManaged_RestartsToNewBuildID  head=start_drift_test.go:123  the base run SKIPs it for the same reason  reason="XDG_RUNTIME_DIR not set; user systemd not addressable"
COMPARE pre-existing   TestDoltPersistence_HandoffRoutingMetadataSurvivesSubsequentBdWrite  head=dolt_persistence_test.go:636  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestStartDrift_PermissionDenied_DescriptiveError  head=start_drift_test.go:275  the base run SKIPs it for the same reason  reason="permission-denied scenario requires root to drop to a secondary uid"
COMPARE pre-existing   TestReadProcessSnapshotFallsBackToPSAndFindsRealProcesses  head=integration_test.go:3103  the base run SKIPs it for the same reason  reason="host has /proc; this test targets the no-/proc (macOS) fallback path"
COMPARE pre-existing   TestDoltPersistence_AssigneeAndInProgressSurviveSubsequentBdWrite  head=dolt_persistence_test.go:536  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestHumaBinary_CityUnregisterAsync  head=huma_binary_test.go:508  the base run SKIPs it for the same reason  reason="flaky on CI under load — 5s supervisor shutdown budget races with in-flight mayor-session…"
COMPARE pre-existing   TestDoltPersistence_SessionAwakeMetadataSurvivesSubsequentBdWrite  head=dolt_persistence_test.go:585  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestDoltPersistence_SequentialMetadataWritesAccumulateInDolt  head=dolt_persistence_test.go:722  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestDoltPersistence_InProgressStatusSurvivesSubsequentBdWrite  head=dolt_persistence_test.go:679  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestDoltPersistence_MetadataSurvivesSubsequentBdWrites  head=dolt_persistence_test.go:490  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestDoltPersistence_CrossBeadMetadataWritesPersistInDolt  head=dolt_persistence_test.go:766  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestBdStoreConformance  head=bdstore_test.go:44  the base run SKIPs it for the same reason  reason="BdStore fails ParentIDNamesARowThisStoreDoesNotHave: bd refuses an unresolvable --parent …"
COMPARE pre-existing   TestDoltPersistence_ConcurrentMetadataWriteBurstTimingVisibility  head=dolt_persistence_test.go:818  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE-SUMMARY head_skips=14 judged=14 pre-existing=14 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

Manual post-integration host census: 2026-12-15T14:10:37.002652+00:00; /proc scanned=1081, unreadable environ=546, readable positive owner tags=0, invalid tags=0, dead-owner rows=0, foreign-namespace rows=0. This observes readable environments only. No cleanup command or signal was issued for this census. Script: /var/tmp/gc-30tp69kn-owner-census.py; artifact: post-integration-owner-census.json.
Acceptance-specific vet: go vet -tags integration ./test/integration/ exit 0; integration-vet-output.txt.
Focused policy: TestIntegrationShardsKeepHeavyTestsApart PASS by name; resourcecensus target PASS including canonical ledger/derived counts and documentation synchronization; harness-policy-output.txt. These supplement the full suite.
policy_lane: make lint (nogo remote-exec/no fallback), bazel test //:go_format_test, make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary: PASS.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec followed by git diff --exit-code: PASS.
known_red_precheck: proceed reason=nothing-known-red; check-routed-test-rows green.

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ycsW5L 576a36ba703e3e24f6a8857f62d18b06765e4558 006e1a4f09808aa46426f2499a23285fab896513 fork; ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs (ci-required-triggers.txt).
ci_required_accounting:
- changes | LOCAL-PASS | ci_required_triggers.py exit 0; ci-required-triggers.txt.
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py; exit 0; runner-policy-output.txt.
- credential-provider-windows | NOT-TRIGGERED | credential_provider filter and shared filter: no match.
- pack-gate | NOT-TRIGGERED | packs filter and shared filter: no match.
- windows-lane | LOCAL-PASS | bash /var/tmp/gc-30tp69kn-windows-cross.sh: workflow's own Windows whole-module build/test-binary compile, nogo analyzer build/test-binary compile, and Darwin whole-module build/test-binary compile; exit 0; windows-cross-output.txt. Compile-only -run '^$' -exec /bin/true is not runtime test evidence.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Requires native Windows runner.
windows_reach: none for windows-lane-test; GOOS=windows CGO_ENABLED=0 go list -mod=readonly -test -deps across both lists, the extra herdr shell test and windows-only selector. Both changed paths fall outside this closure; windows-native-reach-complete.txt.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

Lane provenance and observed load (fresh views, pinned base; jobs sequential):

c6: /var/tmp/gate-ga-30tp69kn.j9qpLf/c6-output.txt


policy: /var/tmp/gate-ga-30tp69kn.j9qpLf/policy-output.txt
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ycsW5L head=4994abdc1c62 tree=872ebdf36f39 dir=/var/tmp/gc-fresh-tree.buoDvn modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ycsW5L,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=576a36ba703e3e24f6a8857f62d18b06765e4558 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.buoDvn

drift: /var/tmp/gate-ga-30tp69kn.j9qpLf/drift-output.txt
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ycsW5L head=4994abdc1c62 tree=872ebdf36f39 dir=/var/tmp/gc-fresh-tree.iqT86B modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ycsW5L,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=576a36ba703e3e24f6a8857f62d18b06765e4558 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.iqT86B

harness-policy: /var/tmp/gate-ga-30tp69kn.j9qpLf/harness-policy-output.txt
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ycsW5L head=4994abdc1c62 tree=872ebdf36f39 dir=/var/tmp/gc-fresh-tree.JvFDgE modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ycsW5L,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=576a36ba703e3e24f6a8857f62d18b06765e4558 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.JvFDgE

integration-vet: /var/tmp/gate-ga-30tp69kn.j9qpLf/integration-vet-output.txt
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ycsW5L head=4994abdc1c62 tree=872ebdf36f39 dir=/var/tmp/gc-fresh-tree.DeX90l modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ycsW5L,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=576a36ba703e3e24f6a8857f62d18b06765e4558 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.DeX90l
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.65 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.65 wait_max_load=12.65 wait_mean_load=12.65 wait_readings=1 read_errors=0

base-skips: /var/tmp/gate-ga-30tp69kn.j9qpLf/base-skips-output.txt
FRESH_TREE_RECORD from=/var/tmp/gc-skip-base.ZHrN6t head=576a36ba703e tree=8dec3102ae87 dir=/var/tmp/gc-fresh-tree.yiv251 modified=0 untracked=0 ignored=0 ignored_names=-
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.37 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.37 wait_max_load=10.37 wait_mean_load=10.37 wait_readings=1 read_errors=0

runner-policy: /var/tmp/gate-ga-30tp69kn.j9qpLf/runner-policy-output.txt
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ycsW5L head=4994abdc1c62 tree=872ebdf36f39 dir=/var/tmp/gc-fresh-tree.nD4KjL modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ycsW5L,bazel-out
GATE_BASE_RECORD base=576a36ba703e3e24f6a8857f62d18b06765e4558 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.nD4KjL
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.38 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.38 wait_max_load=10.38 wait_mean_load=10.38 wait_readings=1 read_errors=0

windows-cross: /var/tmp/gate-ga-30tp69kn.j9qpLf/windows-cross-output.txt
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ycsW5L head=4994abdc1c62 tree=872ebdf36f39 dir=/var/tmp/gc-fresh-tree.85gh3O modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.ycsW5L,bazel-out
GATE_BASE_RECORD base=576a36ba703e3e24f6a8857f62d18b06765e4558 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.85gh3O
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.08 run_max_load=17.43 run_mean_load=14.06 run_readings=7 wait_first_load=10.08 wait_max_load=10.08 wait_mean_load=10.08 wait_readings=1 read_errors=0

Evidence root: /var/tmp/gate-ga-30tp69kn.j9qpLf; canonical C3: /var/tmp/gate-ga-30tp69kn.j9qpLf/c3 -> /var/tmp/gc-heavy-gate/runs/ga-30tp69kn.c3. Execution JSON, BEPs, local native logs and all per-job logs are retained.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-30tp69kn.c3/evidence
