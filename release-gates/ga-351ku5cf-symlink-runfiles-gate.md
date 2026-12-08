# Release gate: symlinked Go source in local Bazel runfiles

**Verdict:** **PASS**

bead: ga-351ku5cf; build: ga-c6pomges; review: ga-cxv94rua PASS.
DEPLOY_MODE: remote; source branch is provenance only; publication deploy/ga-351ku5cf-gate.
reviewed_commit: 2bb8b2ab668edce98a59e4068cdff5aa8090a6b0
gate_base: 4a2600064acc0f9c7a5293b2913364d1589cd861
gate_head: 2bb8b2ab668edce98a59e4068cdff5aa8090a6b0
gate_merge: 79d84e0ac1f464a8c8be68e688592672cb49114c
gate_tree: 8dbb212fb4564f982841cd16c4a8128e39c0d424
merge_state: clean (origin/main@4a2600064acc0f9c7a5293b2913364d1589cd861)
gate_base_kind: current-tip
merge_validation: clean scratch merge built and vetted with hooks off; later base changes belong to PR CI and MPR. No rebase or conflict resolution.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Fresh ga-cxv94rua verdict binds this exact commit; no carryover or reviewer-added commit. |
| 2 | Acceptance met | PASS | Local linux-sandbox GREEN package passes 58 tests, zero FAIL/SKIP. Test-only RED fails the new regression and the existing list-liveness witness. Directory/nonregular skip retained; no list changes. |
| 3 | Full suite and CI accounting | PASS | 161403 PASS; 0 FAIL; 618 SKIP; five independently fresh remote phases, all 16 local floor commands exit0; new owner verified by name. Required jobs accounted below. |
| 4 | No HIGH finding open | PASS | Reviewer reports no blocker/major; minor informational symlink and diagnostic coverage observations do not request changes. |
| 5 | Clean branch | PASS | Reviewed and merge trees clean before record. Publication checks sole gate-only child, reviewed ancestry, and clean index/worktree. |
| 6 | Merge/build recorded | PASS | Checked first; full bazel build --config=remote-exec --noremote_local_fallback //... and nogo success, 1511 targets, on clean pinned merge. |
| 7 | One feature theme | PASS | Two files in scripts/windows-only-tests repair Go-source classification through runfiles symlinks and add its regression. |

## Independent acceptance

Test-only RED c080a17f31c9aab921221fc9c2dc6d7272d2ce02 has parent 4a2600064acc0f9c7a5293b2913364d1589cd861 and changes only selection_test.go. GREEN is its direct child and changes only main.go. Regression source is identical in both. The first RED proof recorder missed ASCII control prefixes in the raw log; the retained raw log and BEP were re-read with a corrected parser, without repeating RED. Both control runs were detached, load-gated, wrapped, fresh checkouts, forced uncached and linux-sandbox strategy; BEP attempt1 and actual execution window verified. RED package exits3 with 56 PASS,2 FAIL,0 SKIP; TestWindowsOnlySelectionFollowsSymlinkedGoFiles and TestWindowsListsAreDisjointAndLive FAIL. GREEN exits0 with 58 PASS,0 FAIL,0 SKIP and both names PASS. This affected-package evidence is supplemental and never stands in for criterion3 full-suite.

local_command: isolated-test-run.sh --rbe --bead ga-351ku5cf -- env GC_BAZEL_LOCAL=1 bazel test --config=fork-cache --config=ci --nocache_test_results --modify_execution_info=GoTestRun=+no-cache //scripts/windows-only-tests:windows-only-tests_test --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all --build_event_json_file=<retained control BEP>.

Code inspection: only ReadDir/Type classification site in this CLI changed. os.Stat follows regular-file links; info.Mode().IsRegular guards directories and other nonregular entries before parse. A dangling/looping .go symlink now returns a stat error, disclosed in review. No workflow, job, matrix, timeout, required-check list or Windows allowlist changed. No source implementation edits by deployer.

LOAD_GATE_SUMMARY threshold=15 waited_seconds=150 wait_timed_out=0 run_start_load=14.86 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=21.54 wait_max_load=21.54 wait_mean_load=18.07 wait_readings=6 read_errors=0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.60 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.60 wait_max_load=12.60 wait_mean_load=12.60 wait_readings=1 read_errors=0

## Full-scope test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 161403 PASS; 0 FAIL; 618 SKIP
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/remote/logs
platform_lane_log: n/a (no Windows-tagged owner)
ci_lane_run: n/a (no CI job, matrix, timeout or required-check definition changed)
heavy_mode: none (classifier returned none, not none-unverified)
waiver_ref: none; gascity has no waiver path.

GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/remote/logs logs=574 logs_with_results=505
test_counts: PASS=161403 FAIL=0 SKIP=618
  (top-level result lines, column 0, summed over the 574 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-13.log floor-14.log floor-15.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestWindowsOnlySelectionFollowsSymlinkedGoFiles PASS (unit-2d0c5604a9e910f8385e.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name

unit: 429 fresh remote results, all PASSED, no cache/retry/fallback/window error
acceptance: 25 fresh remote results, all PASSED, no cache/retry/fallback/window error
integration-packages: 87 fresh remote results, all PASSED, no cache/retry/fallback/window error
integration-full: 16 fresh remote results, all PASSED, no cache/retry/fallback/window error
integration-latency: 1 fresh remote results, all PASSED, no cache/retry/fallback/window error

floor_topup: 16 commands, all exit0. Retained command/log JSON /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/remote/floor-topup.json.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 6.04
run_max_load: 10.18
run_mean_load: 8.15
run_readings: 7
wait_first_load: 6.04
wait_max_load: 6.04
wait_mean_load: 6.04
wait_readings: 1
read_errors: 0

skip_inventory: 676 events, 321 sites; all source sites mechanically UNCHANGED, no owned SKIP. 91 import-closure probes across 42 packages (including 6 BUILD-tag probes); zero observed skip test binaries reach the changed selector package, so no base controls required. New, reason-changed or unjudged relevant skips0. Full inventory and closure evidence retained below.

latency_leg: only its own clear-probe lane is evidence; retained execution records its verdicts, bounds and load. Ordinary whole-target latency outcomes were not substituted.
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/remote","gate_base":"4a2600064acc0f9c7a5293b2913364d1589cd861","gate_head":"2bb8b2ab668edce98a59e4068cdff5aa8090a6b0","admission":{"class":"remote","floor_gib":25.0,"free_gib":61.803123474121094,"waited_seconds":0.0,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"4a2600064acc0f9c7a5293b2913364d1589cd861","head":"2bb8b2ab668edce98a59e4068cdff5aa8090a6b0","merge":"79d84e0ac1f464a8c8be68e688592672cb49114c","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"bb9a1a2e66b163cc64d56133928dd78d1699e0167abac41c16cea04f1e924c38"},"test_exec_bep":{"unit":{"results":429,"remote_executed":429,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":13674.944,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":89.111,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=59.72 load5=77.00 load15=43.79 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=42.77 load5=72.01 load15=42.86 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=42.77 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.44 67.01 41.98 9/1033 55900"],"window":{"readings":8,"max_load1":"42.77","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":6.04,"run_max_load":10.18,"run_mean_load":8.15,"run_readings":7,"wait_first_load":6.04,"wait_max_load":6.04,"wait_mean_load":6.04,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216208}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":161403,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestWindowsOnlySelectionFollowsSymlinkedGoFiles PASS (unit-2d0c5604a9e910f8385e.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

## Fast lane and setup

policy_lane: fresh-tree-run.sh -- gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; exit0. make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; exit0. Fresh views.
format_lane: fresh-tree-run.sh -- gate-base.sh run -- run-pinned-lint.sh -- make fmt-check (golangci-lint2.14.0 fmt --diff ./...); exit0, fresh view.
drift_lane: make bazel-sync then git diff --exit-code PASS, fresh view.
complexity_zero_growth: clause(ii), base/merge exits2, rows byte-identical SHA256 6273c17423539be59abf1c80d7a080642f2dd7ff36dba5b599ab0cc839d43b6d; pinned COMPLEXITY_BASE_REF diff no growth. Scored as zero growth by the shared protocol; historical tracker ga-q7p6is was read, closed because this criterion superseded the raw command. No failure waiver or tracker hold is used. Complexity scan excludes scripts; baseline unchanged.
known_red_precheck: known-red-precheck: proceed reason=rig-unknown (no --rig and no GC_RIG)
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
container_setup: rootless Podman socket ping OK inside wrapper with DOCKER_HOST, TESTCONTAINERS_RYUK_DISABLED=true and BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1. No runtime container-image pin in tracked Go tests; image audit retained. Wrapper reports PASS-THROUGH / NOT ISOLATED; ambient environment was not scrubbed, no clean-environment claim. Bazel controls action sandbox/executor environments. Pinned test bd1.3.4 verified by wrapper.

## Required CI jobs

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.4zo4SqyU 4a2600064acc0f9c7a5293b2913364d1589cd861 2bb8b2ab668edce98a59e4068cdff5aa8090a6b0 fork; workflow blob 21ed97d172fdb7a3a18e353cb548fe3cd7976cf5; 6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting: runner-policy | LOCAL-PASS | Exact job run commands/env, exit0; /var/tmp/gc-deploy-ga-351ku5cf.2owca6p3/ci-required/runner-policy-execution.json; /var/tmp/gc-deploy-ga-351ku5cf.2owca6p3/ci-required/runner-policy-evidence.txt
ci_required_accounting: changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.4zo4SqyU 4a2600064acc0f9c7a5293b2913364d1589cd861 2bb8b2ab668edce98a59e4068cdff5aa8090a6b0 fork; exit0; /var/tmp/gc-deploy-ga-351ku5cf.2owca6p3/ci-required/closure.txt
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
ci_required_accounting: pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
ci_required_accounting: windows-lane | LOCAL-PASS | Exact job run commands/env, exit0; /var/tmp/gc-deploy-ga-351ku5cf.2owca6p3/ci-required/windows-lane-execution.json; /var/tmp/gc-deploy-ga-351ku5cf.2owca6p3/ci-required/windows-lane-evidence.txt
ci_required_accounting: windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Own Windows/amd64 CGO0 native lists plus selector import closure reaches the two selector files; selector go vet plain/integration both0, Windows cross job0. Native test execution deferred. /var/tmp/gc-deploy-ga-351ku5cf.2owca6p3/ci-required/windows-reach.json
windows_reach: credential-provider-windows none/not-triggered. Native windows-lane-test uses its OWN Windows/amd64 CGO0 import closure of both actual native lists plus selector command, 80 packages: scripts/windows-only-tests/main.go and selection_test.go reached. Exact windows-lane cross-job commands PASS; GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./scripts/windows-only-tests and with -tags=integration both exit0. These show build/vet, never Windows test execution. Required native runtime verification remains in PR CI.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
A PASS authorizes PR-open; require CI / required and the deferred native job green on the exact final head before merge. MPR owns merging. No deployer merge.

## Retained evidence

Full execution retained: 6084 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/execution.json; SHA256 4879ddb3d0558ca688b070011facfdc8e3dd4aecb39039ea66091bbf5d1dc951.
Full fresh BEP phase proofs retained: 107 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/remote-phase-proof.json; SHA256 6be845fe67dce956e257afbe72c29a2fe1962be9b561314761e8a91fbb4e8034.
Full by-name results retained: 7 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/test-evidence-final.txt; SHA256 12ddf9b583f927544ce61af7ff0c78be0e5f54728907012b8cef6a824921070b.
Full local RED control retained: 131 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/local-acceptance/red/proof.json; SHA256 d5e8ae9e286d2f9a39bc996bb122707769d6252eff23018ff9fb8a7ef832eb04.
Full local GREEN acceptance retained: 148 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/local-acceptance/green/proof.json; SHA256 c7fa2429c60e110b43162d39345df234230841f0a08a57ca99a41648075ef739.
Full skip inventory retained: 5473 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/skip-inventory-audit.json; SHA256 10e370c9126af422eb45a651f420dba61e75a048039ded5471edadd4c78cfae7.
Full unchanged skip sites retained: 321 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/skip-sites.txt; SHA256 b544f379dbd2030a4ebce4b19117d67275da1e52c45573fa45492745d2060c83.
Full test-binary import closures retained: 5583 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/skip-reach-audit.json; SHA256 295e49ede78106186bef7af139484c8e0178e2bded04ef5bbc71128de6f764f6.
Full BUILD tag closures retained: 753 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/tag-reach-supplement.json; SHA256 f51d09eba3f092d64ce9608ea87d5dfe7eb575721da065e415dfa54017d34563.
Full base-control decision retained: 13 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/skip-comparison-proof.json; SHA256 b16e74f220938635f6be01f9403bd896dd60544a07c92ad1b47f0186b15f88f2.
Full CI accounting retained: 95 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/ci-required/accounting.json; SHA256 c955b6ad2defe42c9f5a4521b871a4bcda1496543cfddf480ae490c960841cc4.
Full complexity retained: 9 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/complexity-proof.json; SHA256 faea9f1ec0c900b2cf0acd836905246d1e3ce09d0c099175b17f772db4408499.
Full fast lanes retained: 151 lines; /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence/deploy-audit/fast-evidence.txt; SHA256 04b2f9a2515f4a008bc09040f0893adf9e6268adaacce07c27929f6bd8bb3bb1.

Full criterion6 full build stdout retained: 2 lines; /var/tmp/gc-deploy-ga-351ku5cf.2owca6p3/c6/units/gate.w1.stdout.log; SHA256 28ebf45f3e12f5bab4e4406a7cea1c6b263543b2813fc672d1671ceae195d959.

Full criterion6 full build stderr retained: 105 lines; /var/tmp/gc-deploy-ga-351ku5cf.2owca6p3/c6/units/gate.w1.stderr.log; SHA256 99e973c526ea774fd04a92217f02f2faac9ffe14c1d9bcede614f71305401b7d.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-351ku5cf.c3/evidence
