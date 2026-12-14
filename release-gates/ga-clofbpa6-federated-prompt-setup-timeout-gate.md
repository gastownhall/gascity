# Release gate: federated prompt-query setup deadlines

**Verdict:** **PASS**

Bead: ga-clofbpa6. Evaluated 2026-12-12T20:49:09.921064+00:00.
DEPLOY_MODE: remote. BASE_REF: origin/main. PUSH_REMOTE: fork (origin dry-run exit1/non-fast-forward on scratch role branch; fork exists).
Reviewed source: dfb4e8dad6cc1e0d3f6cf65430c548edb608b8ff. Review: ga-9fdgj4du PASS on this exact source. Build: ga-266zdvio. Source branch builder/ga-266zdvio is provenance only.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-9fdgj4du verdict pass, exact source dfb4e8dad6cc1e0d3f6cf65430c548edb608b8ff; no carryover or reviewer-added-test substitution. |
| 2 | Acceptance met | PASS | Test-only change; both lifecycle setup commands use bounded product-derived7m deadline; guard and real federated driver PASS; designated fix stamp and open tracker verified live. |
| 3 | Tests and required lanes pass | PASS | Valid complete full-suite remote evidence,166692 PASS/0 FAIL/627 SKIP;1 owned guard PASS, driving setup test PASS; native floor14/14; all required CI leaves accounted below. |
| 4 | No open HIGH review findings | PASS | Zero HIGH findings. Reviewer records no blockers. Integration-lint visibility observation ga-dluj8u23 is outside this diff. |
| 5 | Final source clean | PASS | Canonical merged source status empty after suite/lanes. Each writing fast/CI lane uses its own fresh view; receipt is the only new tracked content to be committed. |
| 6 | Merge state and build | PASS | Clean canonical merge on pinned origin/main,1531 targets built/vetted successfully with remote Bazel; exact merge/base/source below. |
| 7 | Single feature theme | PASS | Exactly two integration test files,29 additions/2 deletions; one lifecycle-timeout fix. Three source commits all cite ga-266zdvio. No independent feature, production code, CI configuration or internal prompt path. |

merge_state: clean (origin/main@16499ebb1b265d7b15c14fc87af8e6320a718c7b; files: none).
gate_base_kind: current-tip.
gate_base: 16499ebb1b265d7b15c14fc87af8e6320a718c7b.
gate_head: dfb4e8dad6cc1e0d3f6cf65430c548edb608b8ff.
canonical_merge_commit: ac2e01b27be0726981b39e0732df039381a8f57f.
merge_validation: clean merged tree built and tested; the merge authority validates current PR head and CI at merge time. Main advanced to the independently gated #9987 squash while this gate ran; these lanes retain their original pinned base, not the moving remote-tracking ref.
criterion6_command: gate-step-run.py -- isolated-test-run.sh --bead ga-clofbpa6 -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0,1531 targets; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/c6-result.txt.
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc

Acceptance verification:

- No product code, production timeout or start/reload behavior changes: only test/integration/prompt_query_federation_test.go and workflow_event_wait_test.go differ.
- promptQuerySetupTimeout is config.DefaultStartReadyTimeout +2*time.Minute, currently7m against the product's5m wait. Both gc init and gc rig add call it. Other command deadlines stay as they were.
- runCommand uses context.WithTimeout and exec.CommandContext; buildCommand keeps WaitDelay=2s; a deadline returns the test's own timed-out error. The bound remains finite. New guard requires more than the product budget and at most2x that budget (10m).
- TestPromptQuerySetupTimeoutCoversProductWaits PASS (owned); TestCityScopedAgentPromptQueriesFindRigWork PASS (not owned, but executes the changed shared helper). The normal full integration lane runs both; no synthetic host load was generated.
- Deploy-stage obligation verified live after testing: ga-266zdvio retains gc.fixes_tracker=ga-dqu2v4kt; ga-dqu2v4kt remains OPEN with gate-tracker. Neither a build close nor this gate closes that tracker; only actual fix landing permits resolution. This stamp is preserved through handoff.
- Review's observations remain explicit: the guard pins the value, while source tracing proves the two call sites; all-hang sequential subtests can reach the shard timeout, which still fails the build. This gate adds no unreviewed test/source change or waiver.

Test evidence:

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-clofbpa6 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.EZ7bvh --base 16499ebb1b265d7b15c14fc87af8e6320a718c7b --bead-json /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/bead.json --owned /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/owned-platforms.tsv --run-dir /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/c3/evidence; detached; exit0.
test_cmd_scope: full-suite.
test_exec_mode: remote-exec; --config=ci, --nocache_test_results, --noremote_local_fallback on all five main phases.
test_counts: PASS=166692 FAIL=0 SKIP=627 (top-level rows over605 retained main/floor logs; subtests not counted).
diff_tests_executed: TestPromptQuerySetupTimeoutCoversProductWaits PASS (integration-full-23490fe556f84649266a.log).
shared_helper_driver: TestCityScopedAgentPromptQueriesFindRigWork PASS (integration-full-32d834be5a6949c28fca.log).
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/c3/evidence/remote/logs; logs retained, read with gate-test-evidence.py.
platform_lane_log: n/a (no Windows-tagged owned test; files are integration && unix).
waiver_ref: none (no gascity waiver path).
failure_attribution: none; no failed test attributed.
policy_attribution: none.
heavy_mode: none (classifier exit0). Delta shadow decision full, reason not-gate-pr; nothing narrowed.
ci_lane_run: n/a (no CI-config job/matrix/timeout/required-check change; this changes a test harness timeout).

Remote proof:451 unit +25 acceptance +97 integration-packages +17 integration-full +1 latency =591 fresh remote attempt1 results. All phase windows verified;0 remotely/locally cached test results,0 retries,0 other/local strategies. Build/nogo cache is separate and permitted. split_strict: not required, ok=true, computed reason: none of the17 storage path globs changed. Main BEPs, execution record, rbe_state, admission, farm_test_seconds, owned_topup, skip_inventory, floor_topup and latency_leg are preserved in original execution.json; compact below.

floor_topup: complete,14/14 commands exit0; farm admission released before native floor. Its integration user-systemd restart test PASS. load_threshold15, load_waited_seconds0, load_wait_timed_out0, run_start_load10.4, run_max_load11.03, run_mean_load10.49, run_readings6, read_errors0. wait first/max/mean10.4, readings1.
criterion3_wrapper_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.99 run_max_load=16.59 run_mean_load=11.44 run_readings=38 wait_first_load=12.99 wait_max_load=12.99 wait_mean_load=12.99 wait_readings=1 read_errors=0
latency_leg: both TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget PASS, one attempt under clear farm probe; no over-threshold sample. Complete,rc0.
Environment: existing rootless Podman socket reachable, Ryuk disabled paired with BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1; pinned deps.env bd1.4.0, local Dolt2.6.0 runfiles; ICU74 check OK; remote disk floor25GiB checked. Fresh views isolate lane writes; wrapper explicitly reports PASS-THROUGH (not an ambient environment scrub). Actual remote test execution is proven by BEP, not that wrapper label.

Fast lanes (before runtime/suite): each fresh-tree-run.sh outermost, then gate-base.sh run pins base 16499ebb1b265d7b15c14fc87af8e6320a718c7b:

- Format: run-pinned-lint.sh -- make fmt-check (golangci2.14.0), bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; exit0.
- Policy/lint: make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; exit0.
- Generated drift: make bazel-sync, git diff --exit-code; exit0, no changes. Literal commands and logs retained in /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU.
known_red_precheck: proceed reason=fix-carrying, build ga-266zdvio stamped gc.fixes_tracker=ga-dqu2v4kt; no waiver or test exclusion.

skip_justification: all685 observed skip events (including subtests) resolve to318 unchanged sites;0 unresolved/reasonless/owned skips. Reasons cover unchanged platform/capability gates, separate process lanes, opt-in integration features and explicit characterization/refusal. Compiler-input closure over all skip-bearing package roots under default,integration,acceptance_a,acceptance_bd_contract,gascity_native_beads,productmetrics_testhook shows only test/integration under integration tags compiles the changed shared helper/import/constant files. Its14 skipped tests reproduce at pinned base with identical reasons: official compare14 judged,14 pre-existing,0 new/reason-changed/owned/not-judged. The user-systemd test also actually PASSes in native floor. This is skip proof, not narrowed suite evidence.
base_skip_command: focused bazel test --config=remote-exec --config=ci --config=integration --noremote_local_fallback --nocache_test_results --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all --test_sharding_strategy=disabled --test_filter=<14 exact names, base-skip.names> //test/integration:integration_test through load-gate-run and isolated-test-run --bead ga-clofbpa6; exit0. Raw0 PASS/0 FAIL/14 SKIP; fresh remote attempt1, cache flagsfalse, timestamp inside its BEP window. Original base log/XML/BEP retained. Comparison copies only strip one leading SYN byte per line; method and raw/normalized SHA256 hashes retained. Base temporary worktree/output base removed after capture.
base_skip_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.95 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.95 wait_max_load=10.95 wait_mean_load=10.95 wait_readings=1 read_errors=0

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.EZ7bvh 16499ebb1b265d7b15c14fc87af8e6320a718c7b dfb4e8dad6cc1e0d3f6cf65430c548edb608b8ff fork; exit0. Merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293;6 LEAF jobs need a status. packs,credential_provider,shared filters no match; suite_mode filtered. check is an aggregator and gets no own status. Runner-policy resolves runner_windows to blacksmith-4vcpu-windows-2025 and runner_16vcpu to blacksmith-16vcpu-ubuntu-2404.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/runner-policy.outputs python3 .github/workflows/scripts/runner_policy.py; exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/ci-runner-result.txt |
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.EZ7bvh 16499ebb1b265d7b15c14fc87af8e6320a718c7b dfb4e8dad6cc1e0d3f6cf65430c548edb608b8ff fork; exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/ci-required-closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | bash /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/ci-windows-lane.sh (all four literal workflow run blocks; empty job env); exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/ci-windows-result.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Own Windows closure98 dirs; no changed file reached; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/windows-native-reach.json |

Literal workflow job/step env and run blocks retained in ci-job-metadata.json; runner and compile jobs each run once, serially, with fresh-tree-run outermost, load-gate-run, isolated-test-run --bead ga-clofbpa6, detached service. Compile job runs GOOS=windows build all, test-compile all with -count=1 -vet=off -run '^$' -exec /bin/true, same for tools/nogo analyzers, then GOOS=darwin build/test-compile all. These are the job's own commands, not suite substitutes. Job load:

runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=9.96 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=9.96 wait_max_load=9.96 wait_mean_load=9.96 wait_readings=1 read_errors=0
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.20 run_max_load=19.25 run_mean_load=15.35 run_readings=7 wait_first_load=10.20 wait_max_load=10.20 wait_mean_load=10.20 wait_readings=1 read_errors=0

windows_reach: windows-lane-test own actual allowlists, selector and herdr import closure, GOOS=windows GOARCH=amd64 CGO_ENABLED=0/default tags:98 module dirs, no changed file reached; exit0. No reachable changed Windows input requires extra vet. credential-provider-windows is NOT-TRIGGERED by its own path filter.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.
HOST GAPS: none.
Merge condition: CI / required must be green on the published head and the deferred native Windows job success (or skipped only because its own path filter is false). MPR watches CI after handoff. A red deferred job keeps the PR unmerged and needs a reviewed fix/re-gate on its new SHA.

Compact original execution record:

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/c3/evidence/remote","gate_base":"16499ebb1b265d7b15c14fc87af8e6320a718c7b","gate_head":"dfb4e8dad6cc1e0d3f6cf65430c548edb608b8ff","admission":{"class":"remote","floor_gib":25.0,"free_gib":59.846473693847656,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"16499ebb1b265d7b15c14fc87af8e6320a718c7b","head":"dfb4e8dad6cc1e0d3f6cf65430c548edb608b8ff","merge":"ac2e01b27be0726981b39e0732df039381a8f57f","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"095864e1517c6f944e9ed2c14ab6d761bedc13b22ba80603a78d5ef703007c38"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":12579.483,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":86.111,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=60.34 load5=75.04 load15=40.96 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=43.21 load5=70.18 load15=40.09 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=43.21 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 29.75 64.84 39.12 14/967 41014"],"window":{"readings":8,"max_load1":"43.21","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":47235}},"log_dir":"/home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":10.4,"run_max_load":11.03,"run_mean_load":10.49,"run_readings":6,"wait_first_load":10.4,"wait_max_load":10.4,"wait_mean_load":10.4,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":101},"top_level_counts_by_reason_class":{"other":252,"environment-absence":54},"tests":{"elided_array":{"items":612,"bytes":241437}}},"test_cmd":{"elided_array":{"items":5,"bytes":2234}},"test_counts":{"PASS":166692,"FAIL":0,"SKIP":627},"diff_tests_executed":"diff_tests_executed:\n  TestPromptQuerySetupTimeoutCoversProductWaits PASS (integration-full-23490fe556f84649266a.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

Full original execution retained: 6212 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/c3/evidence/execution.json; SHA256 c481b1031a362d3aa94189641d8fe19ac228583f5ba077d331092a06fa6dd9af.
Full kept-log manifest retained: 605 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/kept-logs.sha256; SHA256 9cc60393b5dd6720fdb564dd84e61c45828987a19bd3eb8599d9a78423402c83.
Full skip inventory retained: 6852 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/skip-audit.json; SHA256 2ac7054cf7104ebf30c1be0dc58300a40303c2254d703871ffe2335df8179040.
Full skip-site proofs retained: 318 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/skip-all-sites.txt; SHA256 4a1e7bf238e1c812704f72d528e67f03f486277f39e7435968121108762d92aa.
Full helper compiler-input proof retained: 287 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/skip-helper-inputs.json; SHA256 bb937cefe9b51bbbf941e45cb2eeab259069b793cff38c56d2944143617a3e1a.
Full base comparison retained: 15 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/base-skip-compare.txt; SHA256 c5e3071a1946f5b73639b4261e74366b95831c6744797083a385a054df4c71f6.
Full normalization method retained: 19 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/skip-comparison-normalization.json; SHA256 5fdd615ff3cd0044639fbd485fef2ad02ae714c490edd185eb6a1a185ff25745.
Full base execution proof retained: 14 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/base-skip-execution-verified.json; SHA256 87f7749b5e95fac9fdbec46a89723d373bd390bd3b858093ec448b044760a313.
Full CI commands/env retained: 110 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/ci-job-metadata.json; SHA256 4cc9b8ccfe5583ca67e27ee02b248843e65af4775c1e07825744454b5bc27c34.
Full CI accounting retained: 52 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/ci-accounting.json; SHA256 e483592af82630362cac296c5eabc02c088f21f4b01c4bb43e2a0a0eab211076.
Full owned-test results retained: 7 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/kept-test-evidence.txt; SHA256 1b2de4943a407c3a12e5eee7f5811cc4dce22705a41d735d5695d39d61b9eacb.
Full helper driving-test results retained: 8 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/integration-contract-results.txt; SHA256 e53df9c1c45a2c80a524d2cedb8968249516c8f70739972fa098b1f02f6e5913.
Full publication proof index retained: 6 lines; /home/jaword/projects/gc-management/.gc/artifacts/ga-clofbpa6-gate.juAotOCU/c3-evidence-index.json; SHA256 90766b5116bb91d4722187740c24ef56aba70a94b07a174926c2e7b4a6b01b47.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-clofbpa6.c3/evidence
