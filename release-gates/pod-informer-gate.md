# Release gate: controller pod informer

**Verdict:** **PASS**

- Bead: ga-0ulmh8c8; build ga-32wgpy6x; review ga-bu1brzxg.
- Reviewed source: 38813763d33786f82afc39f817e034b1d233fbbd. Five feature commits; source branch is provenance only.
- gate_base: edaf4e5f93fd68b927b0e257c4776cee25b42e8f; gate_base_kind: current-tip; evaluated_merge: 67447558d1f964b03677cba04c8dfbfa8a5daa09.
- merge_state: clean (origin/main@edaf4e5f93fd).
- merge_validation: clean merge materialized with hooks disabled; build/nogo passed all 1526 targets (C6). MPR validates the merge-time head/base; this gate authorizes PR-open.
- Evidence root: /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws; logs retained beyond scratch teardown.
- DEPLOY_MODE: remote; base branch main; push target fork (isolated deploy branch prepared in the next step).

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-bu1brzxg freshly approves the exact reviewed source. Earlier reviewer-added-tests replay independently checks as test-only from 90e0640c91d4b06cea196e01d9ce19c7dbf94fb2 to the reviewed source, with the two named test files. No unverified carryover. |
| 2 | Acceptance | PASS — AC1/T1–T11 covered by 14 owned tests; independent native audit/timing and accessor/RBAC evidence below; AC10 zero growth. Required PR content is prepared in pr-body.md: eight-site table, Refs #9522, baseline/design IDs, no-new-SDK-surface statement, measured AC3–AC5 evidence. Publication carries this content. |
| 3 | Tests | PASS — complete uncached remote five-phase suite, clear-probe latency, required split-strict verdict and native floor. All 14 owned tests pass by name. Every required-CI leaf is accounted below. |
| 4 | High-severity findings | PASS — zero unresolved HIGH/blocker/major findings in the approved review. |
| 5 | Clean branch | PASS — source and evaluated merge had no tracked/untracked changes; only this generated gate record is carried to the isolated deploy branch and committed before push. make check-hooks confirms .githooks active. |
| 6 | Merge/build | PASS — clean materialized merge at the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... exits 0, all 1526 targets; c6-result.txt. |
| 7 | Single theme | PASS — ten files, +1366/-12, one controller pod-observation feature and its lifecycle/tests/invariants. Ancestry guard exits 0 with accepted IDs ga-0ulmh8c8 and ga-32wgpy6x; no unrelated or internal agent configuration commits. |

## Acceptance and measurement evidence

The ten-file diff implements one feature: a controller-owned pod informer. The registry is process-local and keyed by Kubernetes context and namespace. Unsupported selectors, an unsynced/stopped informer, and cached negatives fall back to direct reads. Failed negative confirmations remain uncertainty, including ErrRuntimeUnavailable at the liveness and metadata boundaries. Source review found no config key, new Provider interface, module/RBAC/QPS/Burst change or complexity-baseline edit.

The measured native binary reports build_id ace0c9e3e0d170ccffe1fad23b7bc07e8a80281f in results-ac6.txt. Comparing it to the reviewed source 38813763d33786f82afc39f817e034b1d233fbbd changes only the two test files (+132 lines); production code, AGENTS.md and BUILD files match. Native artifact: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-32wgpy6x/builder-lane. Agent image `localhost:5001/gc-agent:rl2476416-2827917634`, config digest `sha256:7584d7d3fbc132e5a7b73003f2ab600ad690c281ef23a8b1415064bd20a3f9e1` (retained build/push logs). Kind node image: kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5 (lane2/versions.tsv).

Independent audit/timing recount: recount-lane.py and lane-recount.json. The gzip audit hash is recorded there. Watches count only ResponseStarted; other requests count ResponseComplete. Per-session LISTs (B3) and other pod LISTs (B4) are absent in the three idle blocks and the 214-second timing block. Each idle block has exactly two app=gc-agent/status.phase=Running LISTs (B2); the timing block has seven. These are unattributed ListRunning traffic, not an invented caller attribution. No non-controller gc process appears in those blocks' census records, sampled at 100 ms with observed maximum gaps 129.1–157.5 ms. Processes shorter than a sampling gap are invisible. The CLI positive control is DIRTY as intended: gc doctor appears, with six B3 and three B2 requests.

Five start blocks have six B3 before create each and post-create B3 counts 3,0,0,0,0. Stop blocks have one B3 before delete each and post-delete counts 0,7. Those are whole lifecycle-window counts, not a claimed one-LIST bound on Start/Stop callers; source and the destructive-read unit test establish that each destructive site remains direct. Startup/teardown can make genuine negative confirmations. Across the entire audit, three informer LISTs and four watch starts include separate starts/restarts and a watch reconnect, outside the timed blocks; this does not assert one watch for the whole artifact.

Timing uses the same subprocess wall-clock method as P0, nearest rank, five live LLM-free probe sessions, 20 samples per operation. No latency target is claimed met. P0 condition A is the shipped provider; P0 B is only a raised-QPS/Burst reference, never this implementation.

| Operation | P0 A p50/p95 ms | P1 p50/p95 ms | P1 HTTP |
|---|---:|---:|---|
| Peek | 11218.3 / 18009.0 | 1066.2 / 1177.9 | 200 x20 |
| Nudge acknowledgement | 10412.9 / 13594.3 | 895.1 / 1019.9 | 202 x20 |
| GET /sessions | 26197.4 / 37764.5 | 2349.7 / 2537.6 | 200 x20 |
| GET /session control | 6409.5 / 9474.3 | 486.3 / 542.7 | 200 x20 |

Measured deltas against P0 A: peek: p50 90.5% lower, p95 93.5% lower; nudge: p50 91.4% lower, p95 92.5% lower; sessions: p50 91.0% lower, p95 93.3% lower.

P0 source 7045de6a94154f415479342c3e1f7c11346e8b08, recorded image sha256:2165090779c4fd8429b8275b8dc12386d2d00544a30206f85f4bac837ad0c235; /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-5oxa062j/m0/A-stats.tsv. P0 nudge HTTP results were 202 x9 and 503 x11. P1 controller VmRSS 155324 -> 153276 kB (informational); observed load averages before/after are retained in lane-recount.json (AC4 load1 13.21 -> 23.20). Current independent deployment tests are separate from these historical performance measurements.

AC5: results-ac5.txt demonstrates the accessor returning ImagePullBackOff with a message for a bad image, and PodScheduled=False/Unschedulable for a scheduling failure; corresponding owned unit test also checks annotations and deletion timestamp. AC6: results-ac6.txt records service-account TokenRequest identity system:serviceaccount:gc:gc-controller, list/watch/exec permission and probe ci-208 closed after 10449 ms using unchanged RBAC. No deployment-time live cluster was started to repeat the retained lane.

AC7: EnablePodInformer is the only new exported package-level identifier, with a doc comment in an internal package. There is no new SDK surface; the Primitive Test is not triggered. AC8: owning k8s/AGENTS.md has the lifecycle, direct-read and uncertainty invariants. AC9: the new seam test covers direct CLI construction/one-shot start and informer opt-in for standalone/supervisor controllers. AC10 passed independently: pinned base and merge complexity-check both rc2 with identical SHA256 a75ca269661bea86def35f33565e367a000e75039843e9aa8585a6ba48439616; complexity-diff reports no threshold changes. AC1 passed in this gate's full unit phase: all 14 owned tests verified by name (unit-by-name.txt); historical RED text is on ga-32wgpy6x.

The eventual PR must say Refs #9522, never Closes; name baseline ga-5oxa062j and design ga-4t78imm4; carry the table below, timing deltas and AC3–AC5 evidence. No deviation from architect resolution (a): five cache-positive sites and three direct sites.

| provider.go site | Mode | Reason |
|---|---|---|
| Start | Direct | Stale-pod deletion needs current facts. |
| Stop | Direct | Destructive deletion needs current facts. |
| ObserveLivenessWithError | Cache positive, confirm negatives directly | An absent/stale cache cannot assert a stopped session; failed confirmation remains uncertainty. |
| ProcessAlive | Cache positive, confirm negatives directly | A live cached pod avoids a LIST; absence is confirmed. |
| getPodIdentityMeta | Cache positive, confirm negatives directly | Pod identity/env comes from cached facts; failed confirmation becomes ErrRuntimeUnavailable. |
| ListRunning | Direct | Enumeration retains completeness attestation. |
| findRunningPodObject | Cache positive, confirm negatives directly | Running-pod lookup filters cached facts and confirms absence. |
| findPod | Cache positive, confirm negatives directly | A non-running cached pod receives direct confirmation before exec. |

Label history was independently checked with git log -S'"gc-session"' on pod.go: present at the current path since the 0bea5715ed3ec66ee054024fa6922a226e3754f9 rename; following renames traces it to the native provider introduction 2507e404e2f04cb6fb3f6a24cb55ba0c320853c8; the only removal/restoration is the bc292711f774cb4df7bd665e378b3c9c6a98b4ba / ee0506ff0444bd00f4d2db1dd2d43213d47c0d8c revert pair. buildPod sets the label unconditionally.

## Test evidence

- test_cmd_scope: full-suite; test_exec_mode: remote-exec; fallback_reason: none; waiver_ref: none; failure_attribution: none.
- tests_green: true.
- heavy_mode: none; coverage_check: n/a. Delta mode shadow selected full (no prior cleared PR).
- ci_lane_run: n/a (no CI-config diff); platform_lane_log: n/a (no Windows-tagged owned test).
- test_log_dir: /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence/remote/logs; retained logs independently re-read with gate-test-evidence.py.
- Each primary BEP result is remote, uncached, attempt1, within its phase window, with terminal verdict. Build/nogo cache reuse is separate from test results.

```text
test_counts: PASS=163537 FAIL=0 SKIP=624
diff_tests_executed:
  TestK8sPodInformerControllerOptInAndCLIDirect PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-27b23e708b477fce4dad.log)
  TestLeaseK8sPodInformerAdoptHandsLifetimeToTheOwner PASS (integration-packages-568812e4d525bdd1f974.log, unit-637c74c578a2b17fc654.log)
  TestPodInformerAccessorPreservesFailureFacts PASS (unit-2251cceadd8aa1870022.log)
  TestPodInformerCancellationStopsAndFallsBack PASS (unit-2251cceadd8aa1870022.log)
  TestPodInformerConfirmsNegativesDirectly PASS (unit-2251cceadd8aa1870022.log)
  TestPodInformerDestructiveAndCompleteListingsStayDirect PASS (unit-2251cceadd8aa1870022.log)
  TestPodInformerNegativeReadFailureIsUncertain PASS (unit-2251cceadd8aa1870022.log)
  TestPodInformerOptInReachesProductionConstructors PASS (unit-2251cceadd8aa1870022.log)
  TestPodInformerOptInsShareOneRegistryUntilTheLastEnds PASS (unit-2251cceadd8aa1870022.log)
  TestPodInformerSharesContextAndNamespace PASS (unit-2251cceadd8aa1870022.log)
  TestPodInformerSortsAndFiltersPods PASS (unit-2251cceadd8aa1870022.log)
  TestPodInformerSteadyStateSessionOperations PASS (unit-2251cceadd8aa1870022.log)
  TestPodInformerUnsupportedSelectorsFallBack PASS (unit-2251cceadd8aa1870022.log)
  TestPodInformerUnusableFallsBackAndCounts PASS (unit-2251cceadd8aa1870022.log)
GATE_TEST_EVIDENCE_RESULT ok: 14 diff-owned tests verified by name
```

Commands/flags emitted by the actual run:

```text
test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-0ulmh8c8 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 LOAD_GATE_MAX_WAIT=600 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.SqAgiz9D --base edaf4e5f93fd68b927b0e257c4776cee25b42e8f --bead-json /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/bead.json --owned /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/diff-owned.txt --run-dir /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

- rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
- admission: {"class":"remote","floor_gib":25.0,"free_gib":47.38792037963867,"waited_seconds":0.001,"cap":2}
- farm_test_seconds: 14088.014
- test_exec_bep: {"unit":{"results":433,"remote_executed":433,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
- latency_leg: measured on first attempt after clear probe; both budget tests PASS; peak load1=43.24 under threshold50, zero over-threshold samples. Neither test ran in integration-full.
- split_strict: required, PASS, two workflow-selected targets/30 shards; workflow ratchet and combined line caps pass. Compatibility baseline outcomes remain in its retained logs and verdicts.
- owned_topup: []
- floor_topup: complete; per-step commands, exit statuses and logs remain in floor-topup.json. Remote slot released before the floor.
- skip_inventory: farm reasons and native accounts retained below; no diff-owned SKIP. New private helper references are confined to the added informer_test.go; the k8s binary has no SKIP. Dependent packages compile production GoFiles, not this test file (shared-helper-reach.json).
- skip_sites: 319 unique source sites across 610 farm SKIP events read UNCHANGED with line_in_hunk=no; no unresolved site. Full ownership explanation and site proofs retained below.
- native_skip_sites: 45 source sites across 72 native SKIP events also read UNCHANGED; no unresolved site. Remaining native reasons include absent live herdr/provider services, PostgreSQL DSN/tmux and explicit store-shape limits; none is owned.
- Source-site resolution uses the actual beadstest/runtimetest/acceptance helper paths. One empty inventory reason was recovered from the interleaved retained dispatch log: TestCrashInjectionCallBudgetMolecule/fail explicitly skips the ga-vnycm2.27 condition at call_budget_test.go:537. Raw logs and inventory were preserved; only the analysis resolved it.
- skip_justification: existing platform, explicit fixture/mode and infrastructure guards outside the owned tests retain their printed reasons. Environment-absence parents were rerun by the native floor. No existing test body or skip guard changed.

## Fast lane and load

- policy_lane: make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix"; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary — PASS, rc0.
- drift_lane: make bazel-sync; git diff --exit-code — PASS, rc0. make check-schema; git diff --exit-code docs/reference/ — PASS, rc0.
- complexity_lane: pinned base and merge complexity-check each rc2 with byte-identical output (a75ca269661bea86def35f33565e367a000e75039843e9aa8585a6ba48439616). Pinned-base complexity-diff rc0, no threshold changes. Zero-growth criterion PASS; no baseline edit or waiver.
- policy_attribution: none (the required complexity criterion is zero growth, not raw baseline rc0).
- known_red_precheck: proceed nothing-known-red; stale tracker ga-1ptv4jey check-routed-test-rows passes. Fast lane passed before suite setup/launch.
- The isolation wrapper was invoked on disposable scratch views; it reported PASS-THROUGH for these paths. Fresh-tree records below establish separate clean source views; no fast lane wrote the suite scratch.
- policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.SqAgiz9D head=67447558d1f9 tree=d238fda6f141 dir=/var/tmp/gc-fresh-tree.Dho3U1 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.SqAgiz9D,bazel-out,bazel-testlogs
- policy: GATE_BASE_RECORD base=edaf4e5f93fd68b927b0e257c4776cee25b42e8f knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Dho3U1
- drift: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.SqAgiz9D head=67447558d1f9 tree=d238fda6f141 dir=/var/tmp/gc-fresh-tree.Qm9chZ modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.SqAgiz9D,bazel-out,bazel-testlogs
- drift: GATE_BASE_RECORD base=edaf4e5f93fd68b927b0e257c4776cee25b42e8f knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Qm9chZ
- schema: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.SqAgiz9D head=67447558d1f9 tree=d238fda6f141 dir=/var/tmp/gc-fresh-tree.Wx3N93 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.SqAgiz9D,bazel-out,bazel-testlogs
- schema: GATE_BASE_RECORD base=edaf4e5f93fd68b927b0e257c4776cee25b42e8f knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Wx3N93
- complexity: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.SqAgiz9D head=67447558d1f9 tree=d238fda6f141 dir=/var/tmp/gc-fresh-tree.PpHYc0 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.SqAgiz9D,bazel-out,bazel-testlogs
- complexity: GATE_BASE_RECORD base=edaf4e5f93fd68b927b0e257c4776cee25b42e8f knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.PpHYc0
- fast: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=51.86 run_max_load=49.77 run_mean_load=45.21 run_readings=4 wait_first_load=24.55 wait_max_load=65.60 wait_mean_load=49.19 wait_readings=21 read_errors=0
- suite: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=29.35 run_max_load=40.64 run_mean_load=24.21 run_readings=54 wait_first_load=29.35 wait_max_load=29.35 wait_mean_load=29.35 wait_readings=1 read_errors=0
- windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=601 wait_timed_out=1 run_start_load=60.75 run_max_load=57.40 run_mean_load=49.31 run_readings=7 wait_first_load=42.91 wait_max_load=78.91 wait_mean_load=66.80 wait_readings=21 read_errors=0
- floor_topup.load: {"threshold":15,"waited_seconds":330,"wait_timed_out":0,"run_start_load":14.59,"run_max_load":16.41,"run_mean_load":15.46,"run_readings":7,"wait_first_load":16.57,"wait_max_load":16.57,"wait_mean_load":15.88,"wait_readings":12,"read_errors":0}

## Required CI job accounting

- ci_required_closure: python3 $GC_CITY_ROOT/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.SqAgiz9D edaf4e5f93fd68b927b0e257c4776cee25b42e8f 38813763d33786f82afc39f817e034b1d233fbbd fork; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs need a status; the rest are rolled up through their needs.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<accounting/runner-policy.out> python3 .github/workflows/scripts/runner_policy.py; rc0; Linux/Windows runner outputs retained in runner-policy.out/log. |
| changes | LOCAL-PASS | ci_required_triggers.py invocation above, rc0; ci-required-closure.txt. suite_mode=filtered; packs/credential/shared filters do not match. The release suite still ran full scope. |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | Exact CI GOOS=windows go build ./...; Windows test compile/link; tools/nogo analyzer build/test compile; GOOS=darwin build/test compile, all rc0 in one fresh view. accounting/windows-lane.sh and windows-lane-result.txt retain the full commands, output and LOAD_GATE_SUMMARY. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Blacksmith Windows2025 runner. Independent GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go list -mod=readonly -test -deps closure of both native lists (seven roots, 92 module packages) reaches none of the ten changed files; windows-native-reach.json. Native execution remains PR CI. |

- Native floor load fields: load_threshold=15; load_waited_seconds=330; load_wait_timed_out=0; run_start_load=14.59; run_max_load=16.41; run_mean_load=15.46; run_readings=7

Exact windows-lane CI commands (all exit0):

```bash
#!/usr/bin/env bash
set -euo pipefail
JOB_ROOT=$PWD
printf '%s\n' 'CI_STEP: Build every package for Windows'
(
GOOS=windows go build ./...
)
printf '%s\n' 'CI_STEP: Compile every package'"'"'s tests for Windows'
(
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
)
printf '%s\n' 'CI_STEP: Build the nogo analyzers and their tests for Windows'
(
cd tools/nogo
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
)
printf '%s\n' 'CI_STEP: Build every package and its tests for macOS'
(
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
)
```

- windows_reach: credential-provider-windows=none (windows_reach.sh rc0, untriggered); windows-lane-test=none (independent native-list closure rc0; no supplemental vet required)
- deferred_to_pr_ci: windows-lane-test (non-linux-runner)
- not_covered: none

A merge requires CI / required green on the current head and success of each deferred native job. Gate PASS authorizes opening the PR.

## Retained records

- Full full execution retained: 6155 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence/execution.json; SHA256 45f268e03977c8c9998275274568d5c8ba6368248705a183a10d03390e323893.
- Full farm skip inventory retained: 4882 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence/remote/skip-inventory.json; SHA256 2aeb90fb6b075247df20680aea5698e5f7e91a27d02b3945ab0efb3115b1e86f.
- Full native skip inventory retained: 578 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/native-skip-inventory.json; SHA256 84c168addc581e61b2cc7ad03e46ce4015019304ef18ecdd6e29a7ac2355c4c0.
- Full floor accounts retained: 1082 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence/remote/floor-topup.json; SHA256 6fc80ae6a6eb54bcaf2bf8298012f54eda83165ee991827df6acc35cefc5678d.
- Full skip sites retained: 957 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/skip-sites.txt; SHA256 89880265d9c70837b94d706eed147fcec183ee158ac057b81b734bd6ecd6793c.
- Full native skip sites retained: 921 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/native-skip-sites.txt; SHA256 bad94acd77bc862cd20e538a65efbd39165c19c249c8684dd6d7e223ab97d04e.
- Full source-site resolutions retained: 363 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/skip-source-resolutions.json; SHA256 9ed354d0916b602d74a702d9bd8e8640f3a3da4c5bcdc50a12b81cc24f38a03c.
- Full ownership explanation retained: 49 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/ownership-explain.txt; SHA256 e363cd903fec720f9aec8d5a431ae2a4820e221f47ce898d06d62a2cfd0ea35e.
- Full native recount retained: 321 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/lane-recount.json; SHA256 428fc61c78c780f4af64a188bd84e91cf7599ac94d78e5a06af67b174311b5ce.
- Full native image binding retained: 12 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/native-image-binding.json; SHA256 f1c6ff126e437a0c09551716b48c543454c549ab762879afe2483c0b995df88b.
- Full CI closure retained: 17 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/ci-required-closure.txt; SHA256 68ba82f36c0b876d1d2875ba551447178b54df32f32c3fa9c29dddb0729c842d.

- Full Windows native reach retained: 148 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/windows-native-reach.json; SHA256 34a7fee776dae35f4898a6f21d992c3df21b18273335a5073c73874f286b721c.
- Full clean source states retained: 2 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/clean-state.txt; SHA256 2aeb139bdcecaf9604eac456c193f4b5d98406a2ec48bfcb8c7614da5255c3b0.
- Full label history with renames retained: 3 lines; /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/label-history-follow.txt; SHA256 2ac338dc77430f9904a36a7253e117fd57b6f0af8bc43bd85996a69226b61906.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence/remote","gate_base":"edaf4e5f93fd68b927b0e257c4776cee25b42e8f","gate_head":"38813763d33786f82afc39f817e034b1d233fbbd","admission":{"class":"remote","floor_gib":25.0,"free_gib":47.38792037963867,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"edaf4e5f93fd68b927b0e257c4776cee25b42e8f","head":"38813763d33786f82afc39f817e034b1d233fbbd","merge":"67447558d1f964b03677cba04c8dfbfa8a5daa09","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"339b17b407d2b588988e9a6091777368da6ded3d7b66e57187ff72622e55092e"},"test_exec_bep":{"unit":{"results":433,"remote_executed":433,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1435.516},"farm_test_seconds":14088.014,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":57.146,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=51.09 load5=55.73 load15=31.63 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=43.24 load5=53.89 load15=31.29 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=43.24 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.81 49.81 30.65 10/1081 56196"],"window":{"readings":6,"max_load1":"43.24","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43770}},"log_dir":"/var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":330,"wait_timed_out":0,"run_start_load":14.59,"run_max_load":16.41,"run_mean_load":15.46,"run_readings":7,"wait_first_load":16.57,"wait_max_load":16.57,"wait_mean_load":15.88,"wait_readings":12,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":96},"top_level_counts_by_reason_class":{"other":256,"environment-absence":49},"tests":{"elided_array":{"items":610,"bytes":233338}}},"test_cmd":{"elided_array":{"items":5,"bytes":2174}},"test_counts":{"PASS":163537,"FAIL":0,"SKIP":624},"diff_tests_executed":"diff_tests_executed:\n  TestK8sPodInformerControllerOptInAndCLIDirect PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-27b23e708b477fce4dad.log)\n  TestLeaseK8sPodInformerAdoptHandsLifetimeToTheOwner PASS (integration-packages-568812e4d525bdd1f974.log, unit-637c74c578a2b17fc654.log)\n  TestPodInformerAccessorPreservesFailureFacts PASS (unit-2251cceadd8aa1870022.log)\n  TestPodInformerCancellationStopsAndFallsBack PASS (unit-2251cceadd8aa1870022.log)\n  TestPodInformerConfirmsNegativesDirectly PASS (unit-2251cceadd8aa1870022.log)\n  TestPodInformerDestructiveAndCompleteListingsStayDirect PASS (unit-2251cceadd8aa1870022.log)\n  TestPodInformerNegativeReadFailureIsUncertain PASS (unit-2251cceadd8aa1870022.log)\n  TestPodInformerOptInReachesProductionConstructors PASS (unit-2251cceadd8aa1870022.log)\n  TestPodInformerOptInsShareOneRegistryUntilTheLastEnds PASS (unit-2251cceadd8aa1870022.log)\n  TestPodInformerSharesContextAndNamespace PASS (unit-2251cceadd8aa1870022.log)\n  TestPodInformerSortsAndFiltersPods PASS (unit-2251cceadd8aa1870022.log)\n  TestPodInformerSteadyStateSessionOperations PASS (unit-2251cceadd8aa1870022.log)\n  TestPodInformerUnsupportedSelectorsFallBack PASS (unit-2251cceadd8aa1870022.log)\n  TestPodInformerUnusableFallsBackAndCounts PASS (unit-2251cceadd8aa1870022.log)\nGATE_TEST_EVIDENCE_RESULT ok: 14 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-gate-ga-0ulmh8c8-20261206.wXmBy1Ws/runs/ga-0ulmh8c8.c3/evidence
