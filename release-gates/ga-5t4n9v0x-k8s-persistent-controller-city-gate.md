# Kubernetes staged city and persistent state release gate

**Verdict:** **PASS**

Bead ga-5t4n9v0x; build ga-5c2it7wv; review ga-dd4wv4el; same-theme portability repair ga-95dkiqii.
Reviewed source: 4f8da3238c77857173ccfacf6d13984357e2bf81
Gate base: aa76ef5838d3edbe77dbfd2bc88f378b56f119e4
Scratch merge: b7d9cf831dec5e489bcbaf2daf4354ade4dd73d6; tree 3e5a5cfdbfd077780e9f343a6c339284276787b6 (equals reviewed source tree).
DEPLOY_MODE=remote; BASE_REF=origin/main; PUSH_REMOTE=fork.

| # | Criterion | Evidence |
|---|---|---|
| 1 | Review PASS | PASS — closed round-2 review names the exact resolved source SHA. No carryover or test repin. |
| 2 | Acceptance | PASS — contracts 1–8 match source; all 22 owned tests PASS by name; four local actual-entrypoint stub cases PASS; four unchanged security/positive checks PASS. Zero complexity growth. |
| 3 | Tests | PASS — canonical complete five-phase remote suite, 16/16 native-floor steps exit 0, independent counts/by-name audit and skip proofs below; CI-required accounting complete. |
| 4 | HIGH findings | PASS — zero unresolved HIGH findings; minor old-tar and legacy image-builder caveats disclosed. |
| 5 | Branch clean | PASS — reviewed tree is unchanged; isolated deploy branch carries only the committed gate record beyond source. Clean-tree and exact-source guards required before publication. |
| 6 | Merge validation | PASS — make vet/nogo over 1505 targets and Bazel link builds for gc, gc_test and gc-osc7501 exit 0 on the own-base tree. |
| 7 | One theme | PASS — four source commits/six files implement staging, explicit identity and retained PVC state, including the portability repair. |

merge_state: conflicts (origin/main@20dfdcfb68ef307b35eebd161492edb78b453975; files: internal/runtime/k8s/BUILD.bazel)
gate_base_kind: own-base
merge_validation: deferred to merge time — MPR resolves the conflict and re-gates any new head; Gas City merge queue tests the merge group. Conflicting PRs may be skipped by MPR's queue (merge-time-guarantee.md Gap 1).
fast_lane: PASS (separate fresh views before suite)
format_lane: make fmt-check PASS
policy_lane: pinned make lint and make vet/nogo PASS; make check shell guards PASS
drift_lane: make bazel-sync then git diff --exit-code PASS
complexity_diff: pinned base diff printed no threshold changes; make complexity-check exits 2 on both base and head with byte-identical 275-line output (zero-growth form ii).
heavy_mode: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
waiver_ref: none
failure_attribution: none (no test failure)

## Test evidence

test_cmd: gate-criterion3.sh; unit make -k check (Bazel //...), acceptance including solo targets, integration-packages, full integration excluding only the computed latency list, and separate latency lane. Every farm phase forces no test-result cache and no local fallback.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 159876 PASS, 0 FAIL, 618 SKIP (top-level result lines over 571 logs; repeated jobs count separately, not unique tests).
test_exec_bep: 555 remote results (unit427, acceptance25, integration-packages87, integration-full15, latency1); all attempt1, uncached, strategy remote, inside phase windows; no transport failure.
rbe_state: certificate valid; worker-env digest matches origin/main; marker present and kill switch absent.
fallback_reason: none
admission: remote cap2, floor25GiB, free41.2206GiB, waited0.001s; remote slot released before native floor.
farm_test_seconds: 14236.237
owned_topup: none required
floor_topup: complete, 16/16 steps exit0; includes every environment-absence package, beadstest, Darwin compile and runner self-tests.
latency_leg: measured, clear probe after30s; both names in gate-latency-tests.txt PASS; six load readings, max46.06 below threshold50.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-5t4n9v0x.c3/evidence/remote/logs
skip_inventory: remote604 events (other514/environment-absence90); reasons and source sites retained. Native-floor residual skips inventoried too. No owned skip. Deliberate capability/lane/helper skips and unavailable external environments are unrelated to city staging; every environment-absence package was retried in the required native floor.
skip_justification: every site UNCHANGED with line_in_hunk=no; ordinary and integration import closures computed for42 packages. Only cmd/gc and internal/runtime reach shared k8s helper hunks; their per-phase/target remote skip multisets and identical-command native floor skips match the pinned base. The k8s package itself has no skip. Shared conformance basename resolutions were proved from imports/callsites. Full inventories and proofs are retained, not pasted.

diff_tests_executed:
  TestControllerEntrypointDoesNotParseToml PASS (unit-2251cceadd8aa1870022.log)
  TestControllerEntrypointDoesNotRepairPartialExistingState PASS (unit-2251cceadd8aa1870022.log)
  TestControllerEntrypointFreshPathInitsThenStarts PASS (unit-2251cceadd8aa1870022.log)
  TestControllerEntrypointInitsFromStageOutsideCity PASS (unit-2251cceadd8aa1870022.log)
  TestControllerEntrypointSkipsInitWhenCityStateExists PASS (unit-2251cceadd8aa1870022.log)
  TestControllerEntrypointWaitsForFenceNotForCityToml PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptClaimDefaultsAndErrors PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeployBootstrapsAfterStartSignalAndLogProbe PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeployBootstrapsWhenLogsNeverMatch PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeployCreatesCityClaimOnceAndNeverDeletesIt PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeployDoesNotProjectDeprecatedK8sDoltTarget PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeployFailsWhenBootstrapFails PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeployKeepsRuntimeAndPodSecurity PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeployParsesWorkspaceSectionOnlyForBootstrapPrefix PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeployPassesResolvedWorkspaceName PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeployProjectsOnlyExplicitCanonicalDoltTarget PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeployRunsAsBakedGcagentUIDWithWritableHome PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeploySkipsStagingWhenCityStateExists PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptDeployUsesResolvedConfigPrefixesForBootstrap PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptFailedStreamNeverPublishesFence PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptStageCityUsesNoGNUOnlyTarOptions PASS (unit-2251cceadd8aa1870022.log)
  TestControllerScriptStagesOutsideCityAndExcludesRuntimeState PASS (unit-2251cceadd8aa1870022.log)

skip-proof-v2/compare-0.txt: COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a04)
COMPARE-SUMMARY head_skips=68 judged=68 pre-existing=68 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
skip-proof-v2/compare-1.txt: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
skip-proof-v2/compare-2.txt: COMPARE-SUMMARY head_skips=189 judged=189 pre-existing=189 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
skip-proof-v2/compare-3.txt: COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
native-skip-proof-v2/compare-0.txt: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

Remote client load (not farm-worker load): LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=44.78 run_max_load=48.51 run_mean_load=23.30 run_readings=57 wait_first_load=44.78 wait_max_load=44.78 wait_mean_load=44.78 wait_readings=1 read_errors=0
Native floor load: threshold15 waited330s timeout0 start14.75 max20.35 mean19.09 readings8.

## CI-required accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/merge aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 4f8da3238c77857173ccfacf6d13984357e2bf81 fork; workflow blob fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612; 6 LEAF jobs (check is an aggregator).

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | Trigger tool exit0; /var/tmp/gc-heavy-gate/runs/ga-5t4n9v0x.ci-required/closure.txt |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= python3 .github/workflows/scripts/runner_policy.py, exit0; runner-policy.out and runner-policy.log |
| credential-provider-windows | NOT-TRIGGERED | credential_provider filter no match; tool row retained |
| pack-gate | NOT-TRIGGERED | packs filter no match; tool row retained |
| windows-lane | LOCAL-PASS | Exact four job commands in windows-lane.sh: Windows build, test compile, nogo compile, Darwin whole-module/test compile; exit0; /var/tmp/gc-heavy-gate/runs/ga-5t4n9v0x.ci-required/windows-lane-result.txt. Compile only. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Resolved runner is blacksmith-4vcpu-windows-2025. Native test closure computed independently:10 module directories, no changed path. |

windows_reach: none (native windows-lane-test closure)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

## Acceptance and limits

Staging excludes top-level .gc, every .beads and non-directory *_test.go while retaining nested .gc; the fence is last and failures publish none. Fresh init uses exact --from/--no-start/--skip-provider-readiness/--name arguments into an empty city. PVC get/create is create-once, ReadWriteOnce/default1Gi, and deploy/stop never resize or delete it. Retained state starts without staging/bootstrap or start signals; partial state fails without repair. Identity resolves before cluster objects; tini/final exec, uid/gid/fsGroup1001 and pod security remain intact.

Local actual-entrypoint smoke: fresh(init,start) exit0, retained(start) exit0, init failure(init only) exit22, partial state(start only) exit23; final exec PID and retained identity verified. Initial ad-hoc harness had a generated-stub quoting error, proved by compiling the stub; fixed harness only, no source change or full-suite rerun. Initial diagnostics retained.

Not measured: live Kubernetes E1/E3/E5 (separate S4), native macOS/Windows execution, GNU tar older than1.30, legacy non-BuildKit image builds. Existing-state definition changes are intentionally ignored; PVC deletion is the documented reinitialization path. Bare Pod/restartPolicy Never remains. Public issue reference is Refs #9522, never Closes.

## Retained evidence

Full execution retained: 6084 lines; /var/tmp/gc-heavy-gate/runs/ga-5t4n9v0x.c3/evidence/execution.json; SHA256 13c414e701054b38509a5ac1a958d17764cc2824970015d459352c006bfbcd6c.

Full final test audit retained: 28 lines; /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/final-test-evidence.txt; SHA256 296c1e7e360e2e32724e31072edf079423f562b4456b45752ab188610983ff3c.

Full source acceptance retained: 12 lines; /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/acceptance-source.txt; SHA256 7d8943ed2476979505e3871ebc3b975ede1a50fa549ec0696f6f2a782d92c994.

Full smoke retained: 48 lines; /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/local-entrypoint-smoke.json; SHA256 1c305146818745a23cfa88301b20e9aeca4f1b2fe89ce99af235f88717a43382.

Full fast lane retained: 171 lines; /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/fast-result.txt; SHA256 3ca3d57110e599d3189bf46292cb70a7e365f39b7839792dba64253ad41e4927.

Full make check retained: 459 lines; /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/make-check-result.txt; SHA256 ce17b340a87835719257d4c00c9fefb4bdb26ec95024be1a7e5c8ca6c521cc33.

Full base complexity retained: 275 lines; /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/complexity-base.txt; SHA256 772b60f70c46c4aace171a6bd4b4dbd29fe0499c3394a652864b23d51e6eea5c.

Full head complexity retained: 275 lines; /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/complexity-merge.txt; SHA256 772b60f70c46c4aace171a6bd4b4dbd29fe0499c3394a652864b23d51e6eea5c.

Full remote skip sites retained: 319 lines; /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/skip-proof-v2/sites.txt; SHA256 bf5013f6a91bc493a631bae480dcb0dc3b46b2350c7abe77d1d77b36de17a22d.

Full native skip sites retained: 45 lines; /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/native-skip-proof-v2/sites.txt; SHA256 fab90da0e03590bc2fe97f49f38752c090cd25a773ded1bca53c2c4c7ca1f8d4.

Full native skip inventory retained: 434 lines; /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/native-skip-inventory.json; SHA256 86e3cc14cf75ce93182b49e42ff5e3e55c9550f334ba5678af4585b9b8fa066f.

Full live main rules retained: 6 lines; /var/tmp/gc-gate-ga-5t4n9v0x-zcs3lz4l/main-rules.json-stream; SHA256 f30584004d0f6b5c274f7ab5d700b6e4c4e42aee1b9f1e9791b20ae06e785f1c.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-5t4n9v0x.c3/evidence
