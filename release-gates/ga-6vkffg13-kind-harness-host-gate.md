# Kind harness host boundary release gate

**Verdict:** **PASS**

bead: ga-6vkffg13; build_bead: ga-3nqx7zos; review_bead: ga-89kr2yi3
evaluated: 2026-12-06T05:13:29.755726+00:00
reviewed_commit: ab15c12fa791a3ae38976aca0b752cb53695a159
merge_state: clean (origin/main@fbb1ef5d793b5879a849a2efda9973dd91b0e3cd)
gate_base_kind: current-tip
merge_head: 737f273f26fcac71352153cca27ec2d472461d5a
merge_validation: pinned merged tree built and tested; merge queue and required checks validate the merge-time tree. No deployer rebase or conflict resolution.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Review ga-89kr2yi3 records PASS at the resolved reviewed source. No carryover or reviewer-added tests. |
| 2 | PASS | FR-01: all 21 Linux TestKindHarness names PASS with no family SKIP/FAIL. FR-02/03: pure linux/darwin/freebsd table PASS; static diff puts the GOOS-only fixture guard immediately after t.Helper, before TempDir. FR-04: all five real Mac rest jobs success, every paired shard executed, no family FAIL; verbose native reasons and both pure/static tests verified below. |
| 3 | PASS | Complete fresh canonical suite, native floor, named owned result, independent skip audit and required-CI accounting below. |
| 4 | PASS | Review has zero HIGH findings; no unresolved security finding. |
| 5 | PASS | Source implementation tree clean; publication adds only this gate record. Final clean state checked before push. |
| 6 | PASS | Pinned clean merge builds/vets all 1526 targets. Downloaded CLI build and gc version exit 0 (dev). |
| 7 | PASS | One test-fixture platform boundary. Two source paths: k8s_kind_smoke_test.go plus the necessary integration_test shard_count 16 to 17 change. Architect amendment and PM scope receipt accept this bounded second file. |

policy_lane: PASS; make lint via gate-base.sh run with pinned base, on a fresh tree. Format/schema/docs tests, four shell guards, named shard-separation check and trusted-base storeclass census/growth PASS before suite.
drift_lane: PASS; fresh-tree make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec, git diff --exit-code.
fast_lane: five completed commands retained; original service stopped in the final tree-only policy load wait before execution. Only that remaining policy ran in its continuation, exit 0; fast-ready.json binds all results to the merge head before suite launch. No failed check was discarded.
TestIntegrationShardsKeepHeavyTestsApart: named PASS (0.01s). One additional Linux shard is admitted; smoke variant remains 14. No harness, workflow, script, dependency or safety guard change.
heavy_mode: none (heavy-composite-gate.sh classify).
container_runtime_setup: fixture runs hermetic PATH doubles, not a cluster; canonical native floor uses pinned bd v1.3.4 and the existing host loader.
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"

test_cmd: gate-detached-run.sh -> gate-criterion3.sh; exact argv in /var/tmp/gc-heavy-gate/runs/ga-6vkffg13.context/criterion3-launch-command.json. Remote phases unit //..., acceptance, integration-packages, full integration minus latency names, separate integration-latency; all use --nocache_test_results and --noremote_local_fallback. Native floor follows; no narrowed-suite substitution.
test_cmd_scope: full-suite
test_counts: 163326 PASS, 0 FAIL, 624 SKIP (canonical top-level result lines, including floor).
diff_tests_executed: TestKindHarnessHostSkipReason PASS by name, including linux/darwin/freebsd subtests. Twenty unchanged family names behind the shared helper also PASS, no Linux family SKIP/FAIL.
test_exec_mode: remote-exec
test_exec_bep: 563 results, remote-only, zero cached flags, attempt 1 and valid phase windows; per-phase counts 433/25/87/17/1.
farm_test_seconds: 14444.867
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"class":"remote","floor_gib":25.0,"free_gib":65.07179260253906,"waited_seconds":0.001,"cap":2}
fallback_reason: none; owned_topup: none; floor_topup: complete, 14/14 commands exit 0.
load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 14.23; run_max_load: 35.87; run_mean_load: 26.13; run_readings: 9 (native floor; farm suite has no host load wait).
latency_leg: measured, attempt 1, both named budgets PASS; clear farm probe load1 48.80, threshold 50, waited 20s, 12 window readings, zero over threshold.
split_strict: not-required; none of the 17 storage globs changed, ok=true.
delta_gate: shadow/full, not-gate-pr, no narrowing.
skip_inventory: 682 events including subtests, 319 unchanged source sites, zero diff-owned skips. Three SHARED-HUNKS reach only test/integration under six measured tag sets. All 14 reached skip events independently reproduce the same reason at pinned base fbb1ef5d793b5879a849a2efda9973dd91b0e3cd; every other event has unchanged site/reason and explicit no-reach proof. Native skipped binaries have no changed shared input. Full per-event commands, comparisons and raw reasons retained in not-owned-skip-evidence.json.
waiver_ref: none; failure_attribution: none (zero failures).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-6vkffg13.c3/evidence/remote/logs; native originals also retained in remote/floor-logs.
ci_lane_run: n/a (no CI-config change); Bazel partition's first real 17-shard run passed.
platform_lane_log: n/a (no Windows-tagged owned test).

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.cDYrGH fbb1ef5d793b5879a849a2efda9973dd91b0e3cd ab15c12fa791a3ae38976aca0b752cb53695a159 fork; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs. Linux runner expressions resolved; native Windows runner is non-Linux.
ci_required_accounting:

- runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47599954784/job/145925638913
- changes | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47599954784/job/145925724008
- windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47599954784/job/145925723995
- windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47599954784/job/145925724029
- credential-provider-windows | NOT-TRIGGERED | if: needs.changes.outputs.credential_provider == 'true'; closure tool reports no path match.
- pack-gate | NOT-TRIGGERED | if: needs.changes.outputs.packs == 'true'; closure tool reports no path match.

windows_reach: none; measured own-job seven-root closure; actual native Windows CI succeeded at the reviewed source.
deferred_to_pr_ci: none
not_covered: none
ci_pass_authority: mayor-ordered reviewed-head draft, gcg-25423873. CI / required success on source; normal required CI still must pass on published head.

Mac acceptance evidence: reviewed source ab15c12fa791a3ae38976aca0b752cb53695a159 checked out in all five rest jobs of https://github.com/gastownhall/gascity/actions/runs/47599957728 and verbose probe https://github.com/gastownhall/gascity/actions/runs/47603781207. Both sets all success; paired jobs show shards 1+2,3+4,5+6 and singles 7,8; no TestKindHarness FAIL. Probe shows 35 reason-bearing SKIPs across 19 fixture parents, plus TestKindHarnessHostSkipReason and BoundsItsDownloads named PASS. Every raw log SHA256 re-verified. These Mac skips are the ruled host boundary, never harness conformance. No summary-job proxy.
Probe cleanup: whole run completed success; one temporary upstream probe branch is absent by fresh ls-remote. Mayor independently closed condition ga-29ckdcmr (gcg-25520129).
Final-head route: gcg-25452545 accepts these Mac results for exactly ONE gate-record-only child of the reviewed source. After publication verify parent equals reviewed source, only this path differs, and PR head equals local HEAD. No waiver or further probe authorized; required CI still runs on the published head.

canonical_execution: /var/tmp/gc-heavy-gate/runs/ga-6vkffg13.c3/evidence/execution.json; sha256 630a96fd8f381939ea0ff59946e46a726c869d38a4fc642fab9bea989887bd56.
skip_proofs: /var/tmp/gc-heavy-gate/runs/ga-6vkffg13.context/not-owned-skip-evidence.json; sha256 9043faac2f08e22fe378257d0140ac7ee72b94621fecd8737bece29e5c811afd.
fast_plan: /var/tmp/gc-heavy-gate/runs/ga-6vkffg13.fast/plan.json; sha256 f51d9e8d6463babf60fcec78ce9a06127dfcb47a59a9eddca2c906ffae738da9.
native_floor: /var/tmp/gc-heavy-gate/runs/ga-6vkffg13.c3/evidence/remote/floor-topup.json; sha256 f8d8f7e66370093400074af0d183f5e72121a78480130d68d7efff345d9791ed.
Mac_reason_proof: /var/tmp/gc-heavy-gate/runs/ga-6vkffg13.context/mac-probe-reason-proof.json; sha256 f57b3e08c9934fa76b02f2baf92d16ef0da8877ea7d3840773162f33a5f6b49a.
Mac_log_manifest: /var/tmp/gc-heavy-gate/runs/ga-6vkffg13.context/mac-probe-log-manifest.json; sha256 ce1e62403fa4a68d3482b5e51833e8ce6fb4c5ed3825e3b2f06e2f9c81798348.
criterion6_log: /var/tmp/gc-heavy-gate/runs/ga-6vkffg13.context/c6-output.txt; smoke logs: cli-smoke-build.txt and cli-smoke-version.txt.
fast_logs: ga-6vkffg13.fast-run/units/gate.w1.stdout.log plus ga-6vkffg13.storeclass-policy/run.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-6vkffg13.c3/evidence
