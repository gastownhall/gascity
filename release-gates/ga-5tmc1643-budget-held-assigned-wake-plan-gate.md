**Verdict:** **PASS**

# Budget-held assigned-session wake plan: release gate

Evaluated 2026-12-20T03:09:53.617488+00:00 for ga-5tmc1643; source ga-922trvy7.
Reviewed commit: `f953dc3a330072b6712af5ede7e4b3b0df10cd37`.
Provenance PR: https://github.com/gastownhall/gascity/pull/10128; its documentation branch is never a publication target.
Scope: the 198-line contributor plan in `engdocs/plans/budget-held-assigned-wake.md`. Runtime implementation and its future tests remain downstream work.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS. MPR approval in source PR comment 7873387574 explicitly names the reviewed head and verdict auto-merge; independent source-PR read confirms it. |
| 2 | Acceptance | PASS. Design and packaging acceptance mapped below; no runtime-fix claim. |
| 3 | Tests | PASS. Five fresh remote phases, native floor, skip-site audit and all six CI leaf accounts below. |
| 4 | Review findings | PASS. No unresolved HIGH findings; source PR has exact-head approval and only own-account/recognized-bot comments. |
| 5 | Clean branch | PASS. Reviewed merge tree is clean. Publication adds only this gate record; final deploy-head cleanliness is checked before push. Inherited scratch records are preserved separately. |
| 6 | Merge and build | PASS. Clean merge onto the pinned base; full Bazel build including nogo completed, all 1531 targets. |
| 7 | Single theme | PASS. One plan for existing assigned-session wake, keep-awake and continuation; ancestry checked with ga-5tmc1643 and ga-922trvy7. |

## Acceptance mapping

| Source AC | Verified planning evidence |
|---|---|
| 1 | Named proposed source, W1/W2/W3 producers and consumers, plus design sections 1–12 on source bead. Static trace and bounded live samples are distinguished from runtime evidence. |
| 2 | Build scope preserves strict-future trimmed RFC3339/fail-open semantics, ownership snapshots, siblings, IN_PROGRESS, holds/dependencies and store-qualified identities. |
| 3 | One clock per collector pass, legacy cache/molecule plumbing, caller-injected probe clocks, zero-clock fallback and the bounded extra Ready read are explicit. |
| 4 | T1–T16 matrix covers actual legacy/v2/probe seams and controls; fixed past clocks and NC-P/W/C/L/M/K/Z mutations distinguish each gate. Those future tests were not authored or claimed executed by this plan gate. |
| 5 | Producer, probe, clocks and invariant documentation form one downstream scope/PR; verification tiers, zero-growth complexity and RT1–RT8 are explicit. |
| 6 | Exclusions and independent PR #10085 shipping are explicit. Downstream work waits for an actual-main landing witness; this plan adds no prerequisite to #10085. |

## Merge/build and fast lanes

merge_state: clean (origin/main@77fde84e822c3c59d5b1741d57413aae5d684f85)
gate_base: 77fde84e822c3c59d5b1741d57413aae5d684f85
gate_head: f953dc3a330072b6712af5ede7e4b3b0df10cd37
gate_base_kind: current-tip (pinned at intake; later fetches do not replace it)
merge_head: adc56bd2e94583c2f14388c4f021d73a800ae318
merge_tree: 84efb5edbf92bcc97c2e28a9f09833926716d72f
merge_validation: merge result independently built and tested; MPR and the main merge queue validate the final merged result.
build_cmd: isolated-test-run.sh --bead ga-5tmc1643 -- bazel build --config=remote-exec --noremote_local_fallback //...; exit 0; all 1531 targets, nogo included.
build_log: /var/tmp/gc-gate-ga-5tmc1643.OJ9BQqdP/c6/units/gate.w1.stderr.log
format_lane: run-pinned-lint.sh -- make fmt-check; exit 0.
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks; exit 0.
drift_lane: BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback" make bazel-sync; git diff --exit-code; exit 0.
fast_lane_evidence: /var/tmp/gc-gate-ga-5tmc1643.OJ9BQqdP/fast-{format,policy,drift}.receipt.json and corresponding raw logs. Each lane used its own fresh-tree view, gate-base pin and isolation wrapper, before the suite.
known_red_precheck: check-routed-test-rows green on this merge tree; nothing attributed.

## Full-suite evidence

test_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.c3 --key 84efb5edbf92bcc97c2e28a9f09833926716d72f -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 ISOLATED_TEST_BEAD=ga-5tmc1643 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.PyVHXVRm --base 77fde84e822c3c59d5b1741d57413aae5d684f85 --bead-json /var/tmp/gc-gate-ga-5tmc1643.OJ9BQqdP/c3-bead-snapshot.stdout --pr-json /var/tmp/gc-gate-ga-5tmc1643.OJ9BQqdP/pr-provenance.stdout --owned /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=167871 FAIL=0 SKIP=630 (column-0 top-level results summed across 608 retained job logs; repeated jobs are counted separately)
diff_tests_executed: none (no diff-owned tests)
waiver_ref: none; gascity has no waiver path
failure_attribution: none
heavy_mode: none (classifier exit 0)
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.c3/evidence/remote/logs
test_exec_bep: {"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
Each phase used --nocache_test_results and --noremote_local_fallback; every result was first-attempt remote execution, within its phase window, with no local/cache credit.
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: none
admission: {"class":"remote","floor_gib":25.0,"free_gib":51.43527603149414,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 13408.277
owned_topup: none
floor_topup: complete; 14 steps including beadstest, Darwin compile, runner self-tests and every environment-absence skip package; remote admission released.
test_bd_pin: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.PyVHXVRm/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'
latency_leg: complete; separate integration-latency phase, clear farm probe, both configured budget tests PASS; no latency result credited from the full integration phase.
delta_gate: shadow; full run, reason not-gate-pr, applied=false
split_strict: not-required; no storage path touched; ok=true
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
skip_justification: Remaining skips are unchanged platform, tier, optional-runtime or fixture limitations unrelated to the sole engdocs input. All remote environment-absence cases received the mandatory local floor top-up. The combined 688 inventory rows map to 319 unchanged source sites with no shared/helper/production hunks; unresolved sites=0.
skip_inventory: 614 remote plus 74 native-floor rows, including subtests; execution.json plus floor-skip-inventory.json and skip-site-map.json, retained separately below.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 14.19
run_max_load: 18.27
run_mean_load: 16.74
run_readings: 8

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.PyVHXVRm 77fde84e822c3c59d5b1741d57413aae5d684f85 f953dc3a330072b6712af5ede7e4b3b0df10cd37 fork; exit 0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=(temp file) python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.ci-required/runner-policy.log and receipt. |
| changes | LOCAL-PASS | Trigger tool command above; exit 0; /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.ci-required/closure.txt. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: `  credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'` |
| pack-gate | NOT-TRIGGERED | Tool row: `  pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'` |
| windows-lane | LOCAL-PASS | Actual job commands in /var/tmp/gc-gate-ga-5tmc1643.OJ9BQqdP/ci-windows-cross.sh; exit 0; /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.ci-required/windows-lane/units/gate.w1.stdout.log and stderr.log. Fresh-tree outermost, bounded load wait, isolation wrapper, detached service. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual Windows runner required. Job-specific reach proof includes both native allowlists, explicit herdr prompt-suffix test and windows-only-tests tool; GOOS=windows/amd64, CGO_ENABLED=0; 775 test-import packages, 98 repo directories, no changed input reaches them. |

windows_cross_commands: GOOS=windows go build ./...; GOOS=windows go test -count=1 -vet=off -run ^$ -exec /bin/true ./...; the same build/test-link for tools/nogo/analyzers; GOOS=darwin go build ./... and go test -count=1 -vet=off -run ^$ -exec /bin/true ./.... These are compilation/link checks, not native test execution.
windows_reach: none; job-specific go list -test -deps receipt and windows-native-reach.json (not the credential-provider-only helper).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_host_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=41.87 run_max_load=88.58 run_mean_load=75.61 run_readings=15 wait_first_load=16.08 wait_max_load=112.89 wait_mean_load=66.31 wait_readings=61 read_errors=0
Merge only after CI / required and the deferred native Windows job pass on the current PR head; a gate PASS authorizes PR-open only.

## Retained evidence

Full canonical execution record retained: 6244 lines; /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.c3/evidence/execution.json; SHA256 5e3f2eab486cd2108e780d663583fc882f174964d75fcaf4c9e6f824a4fd989d.
Full independent audit (1188 artifact hashes verified) retained: 66 lines; /var/tmp/gc-gate-ga-5tmc1643.OJ9BQqdP/c3-independent-compact.json; SHA256 c021aa1f27db244b4968137f0e386b573826ce0e7c225e305e205f0c1782aa4c.
Full skip-site proof retained: 4768 lines; /var/tmp/gc-gate-ga-5tmc1643.OJ9BQqdP/skip-site-map.json; SHA256 335815c083d7b0d098b3852e162caccf12d1ecc92292b80dbc23f2c38423ae04.
Full floor skip inventory retained: 594 lines; /var/tmp/gc-gate-ga-5tmc1643.OJ9BQqdP/floor-skip-inventory.json; SHA256 93d08bb057463011ae99391f283a4399c542b054b6282c546cda4f7dc0a0daa0.
Full native Windows reach proof retained: 22 lines; /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.ci-required/windows-native-reach.json; SHA256 7fb67c0a2af05dbb79b4793fdce0b3b0a48ed14cab2f503368c1bafd269c9f86.
Full CI trigger closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.ci-required/closure.txt; SHA256 9f3f2dbf2560545fc26eeff157d2c54bf97b45c34d15513cdaff55f482b329c2.
Full cross-compile stderr/load record retained: 10 lines; /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.ci-required/windows-lane/units/gate.w1.stderr.log; SHA256 33c620b49ef73eebf877aa9e081705a27347c8f97e47190b00491fe41c38cd76.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-5tmc1643.c3/evidence
