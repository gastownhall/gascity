# Release gate: nightly coverage on an 8-vCPU client

**Verdict:** **PASS**

PR-open clearance. The changed main-only coverage job is DEFERRED TO POST-MERGE OBSERVATION: not waived and not met. MPR owns merge after required PR CI and every deferred native job pass on the exact published head. The official post-merge observation is minted after the PR exists, before close; its real ID and readback are recorded on the deploy bead and in the verified merge request.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review | PASS | ga-asf4qgp8 PASS at exact 462a368cb4b43cd12d9a68827f96d1d69f122c11; no carryover, source repin or branch-tip substitution. |
| 2 | Pre-merge acceptance | PASS | Exactly two files: coverage runner 2 vCPU to8 vCPU plus a regression test. Source and canonical AST comparisons prove all other workflow semantics unchanged. The named test and lint/AST lane passed. The main-only outcome is a post-merge criterion, not marked met or waived. |
| 3 | Suite and required jobs | PASS | 594 fresh remote actions; complete canonical chain valid=true/exit0; native floor and by-name owned test pass; skip audit complete; all six CI-required leaves accounted below. Main-only3c disposition follows the verified Mayor ruling. |
| 4 | Review findings | PASS | No unresolved HIGH/blocker finding. The recorded verification gap is explicitly owned after merge under the ruling. |
| 5 | Clean branch | PASS | Canonical scratch clean; publication guards require exact reviewed source plus one gate-record commit, clean porcelain and preserved unrelated role drafts. |
| 6 | Merge and build/vet | PASS | Clean hooks-off merge at pinned main; completed recovery build/nogo //... exit0,1531targets,29029actions,59.337s (26169remote-cache build actions,2850internal,10remote). Original local build interrupted under disk guard; no interrupted result or build-cache hit used as runtime credit. |
| 7 | One theme | PASS | One CI resource correction and its regression test. Source ancestry/cascade guard exit0. |

## Identity

deploy_bead: ga-a89lg33n
build_bead: ga-8pswprou
review_bead: ga-asf4qgp8
reviewed_commit: 462a368cb4b43cd12d9a68827f96d1d69f122c11
gate_head: 462a368cb4b43cd12d9a68827f96d1d69f122c11
gate_base: aed1bf85d2fa8fa37d17b2402404dc56495ee710
canonical_merge: f16ff0d053d24767e856818c987feb36f043c1ad
merge_state: clean (origin/main@aed1bf85d2fa8fa37d17b2402404dc56495ee710); conflicts:none
gate_base_kind: current-tip
deploy_mode: remote; push_remote: fork
recorded_utc: 2026-12-17T05:05:12.786843+00:00
preflight: primary source-to-PR lookup empty; no existing target.
manifest: docs/PROJECT_MANIFEST.md absent; shipped release criteria and engdocs conventions applied.
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
No rebase, reset, force push or merge; provenance branch is never the push target.

## Acceptance and first real coverage run

Independent workflow AST proof at reviewed source and pinned canonical merge: coverage runs-on changes blacksmith-2vcpu-ubuntu-2404 -> blacksmith-8vcpu-ubuntu-2404. Every other workflow value is identical, including condition,90 minute timeout,permissions,secrets,steps and all other jobs. Ownership tool resolves exactly scripts/TestBazelMultiLaneCoverageRunsOnEightVCPU; canonical reader verifies named PASS.

Mayor gcg-32763905 was independently peek-read FROM mayor TO gascity/deployer. It rules that the coverage job’s first real run is DEFERRED TO POST-MERGE OBSERVATION (not waived,not met): condition requires schedule or workflow_dispatch,refs/heads/main and remote RBE mode. A branch or draft PR cannot run this changed job. No dispatch was made for this gate.

Post-merge item1: the FIRST coverage job on main after the merge must run on 8 vCPU and finish SUCCESS within 90 minutes, observed within 30 hours of mergedAt. The scheduled03:17UTC nightly supplies it; an independently initiated dispatch also counts. No run,skip,cancel or unreadability is inconclusive and escalates; a failure is a main-red P1. Compare the actual coverage profile’s semaphore waits with the recorded10290second baseline.

Post-merge item2: the first cold coverage run after the next actual Go SDK or worker-env pin-value bump must finish within 90 minutes. This is a separate NO-FIXED-WINDOW item on the same observation bead. A warm pass never proves or closes that unmeasured item. The additional ownership procedure and valid check command are retained; mint and exact-ID readback are publish-stage postconditions.

Historical context, never substituted for this gate:27 investigator artifacts independently hash-check; primary job152238801496 on run49455284814 attempt1 confirms2 vCPU/cancelled. Existing cold2659action A/B arms:2processors140.923s,8processors78.519s,2processors with throttle lifted79.600s. No new synthetic load experiment or workflow rerun was launched.

## Criterion 6 interrupted build history

The initial C6 command selected local-heavy reason=no-executor because the fresh scratch lacked its generated remote rc. A process-tree observation showed only a load wait; my first setup note overstated the installation timing. Independent process-start/file-mtime readback proves Bazel started04:01:21.340UTC,while the rc was written04:01:38.446UTC,17seconds later. That build ran locally. Original note,setup receipt and corrective timing proof are retained.

The disk-pressure guard froze that own C6 unit04:11:03UTC at37.7GiB below40GiB. Normal stop returned1 because the unit was frozen. After verifying the captured own MainPID3986015 and exact cgroup, only that own unit was terminated without thawing or disabling the guard. Official own-tree bazel-release reclaimed10104MiB and restored50993721344free bytes. Original partial output/status/telemetry was preserved,including lossless gzip with verified roundtrip for telemetry larger than1MiB. The interrupted run is not PASS and supplies no accepted runtime evidence.

The recovery retained the same source,base and canonical tree. Before launch,the approved rc already existed and the gate-step classifier independently returned no-wait/executor-rc. The completed remote build is the criterion6 evidence. The incident and recovery were reported to mayor by peek-verified mail gcg-34860033.

## Criterion 3

criterion3_start_utc: 2026-12-17T04:29:45.038277+00:00
evidence_pack_commit_before_command: f611e07bcea7030d8af4170cbc8f5ad330d16d62
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_cmd: official gate-criterion3.sh complete five-phase chain; exact argv/cwd and phase commands retained
test_counts: PASS=167323 FAIL=0 SKIP=630 (top-level per job,subtests excluded)
diff_tests_executed: scripts/TestBazelMultiLaneCoverageRunsOnEightVCPU PASS (canonical by-name reader exit0)
platform_lane_log: n/a (no Windows-tagged owned test)
ci_lane_run: DEFERRED TO POST-MERGE OBSERVATION — main-only coverage; Mayor gcg-32763905; not waived and not met
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-a89lg33n.c3/evidence/remote/logs
waiver_ref: none
failure_attribution: none
heavy_mode: none
farm_test_seconds: 14105.872
Fast lane passed before suite/runtime: ancestry/cascade,format,literal make lint/policy guards,generated drift via literal make bazel-sync and empty diff,then runtime setup. Each uses its own fresh view,load wait,isolation wrapper and pinned gate-base runner. Wrapper PASS-THROUGH/inherited GC names are recorded; no separate ambient-isolation guarantee is claimed. Runtime verifies Podman rootless ping and ICU74.

Every accepted remote test result has strategy remote,attempt1,valid phase window,zero cached test result,retry or mixed strategy. Build caches are not test credit.
storage_split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 74.119, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=70.42 load5=77.64 load15=39.90 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=30s load1=43.77 load5=70.49 load15=38.72 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=6 max_load1=43.77 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.38 65.42 37.89 11/1054 41243"], "window": {"max_load1": "43.77", "over_threshold": 0, "readings": 6, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
native_floor_complete: True
native_floor_load: {"read_errors": 0, "run_max_load": 13.19, "run_mean_load": 11.7, "run_readings": 7, "run_start_load": 9.79, "threshold": 15, "wait_first_load": 9.79, "wait_max_load": 9.79, "wait_mean_load": 9.79, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
skip_justification: {"base_comparisons_completed": 0, "base_comparisons_owed": 0, "floor_nested_skip_records": 74, "floor_unchanged_sites": 47, "main_remote_skip_records": 614, "owned_test": "scripts/TestBazelMultiLaneCoverageRunsOnEightVCPU PASS", "pass": true, "reason": "Every printed non-owned skip site is unchanged; actual ownership explain has no shared/helper hunks. No BASE comparisons planned by the real audit. Owned test has named PASS, not a skip justification.", "remote_unchanged_sites": 319, "shared_reach": {"acceptance": {"command": null, "go_list_not_needed": true, "packages": [], "proof": "/var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/owned-explain.txt", "reason": "No SHARED-HUNKS or HELPER-HUNKS in the actual ownership explain output; the explain output confines changed test code to owned bodies"}, "integration": {"command": null, "go_list_not_needed": true, "packages": [], "proof": "/var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/owned-explain.txt", "reason": "No SHARED-HUNKS or HELPER-HUNKS in the actual ownership explain output; the explain output confines changed test code to owned bodies"}, "unit": {"command": null, "go_list_not_needed": true, "packages": [], "proof": "/var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/owned-explain.txt", "reason": "No SHARED-HUNKS or HELPER-HUNKS in the actual ownership explain output; the explain output confines changed test code to owned bodies"}}}

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 9.79
run_max_load: 13.19
run_mean_load: 11.7
run_readings: 7
format_lane: pinned run-pinned-lint.sh -- make fmt-check PASS
policy_lane: literal make lint NOGO_BUILD_FLAGS=remote-exec plus check-release-dist-ignore/check-routed-test-rows/check-split-topology-rows/check-residency-boundary/check-hooks PASS; pinned gate-base, own fresh view
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync then git diff --exit-code PASS; own fresh view
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 47.99844741821289, "waited_seconds": 0.001}
skip_inventory: see the retained execution-compact.json and full canonical execution receipt pointers below; full field is preserved there
owned_topup: []
floor_topup: see the retained execution-compact.json and full canonical execution receipt pointers below; full field is preserved there
delta_gate: {"applied": false, "base": "aed1bf85d2fa8fa37d17b2402404dc56495ee710", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "462a368cb4b43cd12d9a68827f96d1d69f122c11", "merge": "f16ff0d053d24767e856818c987feb36f043c1ad", "mode": "shadow", "phases": {}, "plan_sha256": "d7eb915166d5a242d42998be0b00b6de2b4ee64a5f204fe5aa26ebd10fa05df6", "prior": null, "reason": "not-gate-pr", "tests": {}}
## CI-required accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.wskp5539 aed1bf85d2fa8fa37d17b2402404dc56495ee710 462a368cb4b43cd12d9a68827f96d1d69f122c11 fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs; aggregator takes no independent status.

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.wskp5539 aed1bf85d2fa8fa37d17b2402404dc56495ee710 462a368cb4b43cd12d9a68827f96d1d69f122c11 fork; exit0; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ci-required-closure-output.txt |
| runner-policy | LOCAL-PASS | python3 .github/workflows/scripts/runner_policy.py [cwd=.]; all exit0; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ci-required-runner-policy-result.json |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./... [cwd=.]; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/... [cwd=tools/nogo]; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; all exit0; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ci-required-windows-lane-result.json |
| pack-gate | LOCAL-PASS | for attempt in 1 2 3; do   if scripts/update-bundled-gastown-pack --check; then     exit 0   fi   if [ "$attempt" = "3" ]; then     exit 1   fi   sleep $((attempt * 10)) done [cwd=.]; for attempt in 1 2 3; do   if make test-pack-registry-live; then     exit 0   fi   if [ "$attempt" = "3" ]; then     exit 1   fi   sleep $((attempt * 10)) done [cwd=.]; all exit0; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ci-required-pack-gate-result.json |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'; resolved blacksmith-4vcpu-windows-2025; reach none; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ci-required-credential-windows-reach.json |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; reach none; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ci-required-windows-native-reach.json |

windows_reach: credential-provider-windows=none; windows-lane-test=none
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

## Retained proof

Full gate-context-snapshot.json retained: 52 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/gate-context-snapshot.json; SHA256 4b321340a4314b8cec7dda5a9499629e07fa8fd17a9e264cc074f5def1681255.
Full workflow-diff-proof.json retained: 41 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/workflow-diff-proof.json; SHA256 3787f739f0cd1bc6efec12c2551f7852e431e90d721071957631c0b6453cdc87.
Full mayor-3c-ruling.txt retained: 24 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/mayor-3c-ruling.txt; SHA256 633435e1e63f370b4ec9af24198a9df54187f22351625420194b92dc9cb8b24d.
Full ga-asf4qgp8.json retained: 77 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ga-asf4qgp8.json; SHA256 0be4710572326b3a8c57621fc449d0f5bef4911b2ef0f3a618b8efb28e58e179.
Full ga-8pswprou.json retained: 38 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ga-8pswprou.json; SHA256 11fb922dd3b808730d7c96454a69d7745ed5522e26c14b166d503698ef75f7f7.
Full owned.txt retained: 1 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/owned.txt; SHA256 21e3c3c2e32e2a9d20de3077770126d7104fe7f9a1db0c8cca407798b66148b9.
Full owned-explain.txt retained: 29 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/owned-explain.txt; SHA256 954d8f0c7934c852d08c6dc1e9f2f0367757bd57e970a45b58c14c6c55d53a0c.
Full test-evidence-canonical.txt retained: 7 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/test-evidence-canonical.txt; SHA256 cdbbd3f054f96ea44eab890c2a38d1af8ddcfdc688722ade8dba0f573c5966d2.
Full test-evidence-canonical-receipt.json retained: 14 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/test-evidence-canonical-receipt.json; SHA256 8207fd1e1b20b7d1e43600eba5fba22a1baf01e7f68220cb4ddf666c747d17be.
Full execution-compact.json retained: 1 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/execution-compact.json; SHA256 4daad5187fbe832c54b6a95a69e160a73dad0d04dc1bbfc0c294d4fc35f67299.
Full canonical-command-ledger.json retained: 27 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/canonical-command-ledger.json; SHA256 dc8757661d90d2af7eed9bb46af397e0c670f4b94f81d6d0e861c3239dc12225.
Full skip-audit-summary.json retained: 34 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/skip-audit-summary.json; SHA256 57893b6c66f0e4c14d14ee9290a2c59f2b7a67309ab49a167b48956101772324.
Full skip-sites-merged.txt retained: 319 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/skip-sites-merged.txt; SHA256 09dacd3e5af35e089a55deb3fee47d4afa60db21104411b3696d29688e866e85.
Full floor-skip-sites-merged.txt retained: 47 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full skip-reach.json retained: 23 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/skip-reach.json; SHA256 89b95ef484847f5dd3826bf74542cf434f3c50775ee5210a6bbe901f319cec2d.
Full c6-output.txt retained: 119 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/c6-output.txt; SHA256 bcf02be783c9845f0c86df7916250b2d40b66e40a1b869997a2c99b05b9b2e37.
Full c6-recovery-command.json retained: 30 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/c6-recovery-command.json; SHA256 4c3dfba2a7062816bc416f44a6ed502451675a8e1dc74b4a7d3aa9ee983a7195.
Full c6-recovery-prelaunch-classification.json retained: 22 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/c6-recovery-prelaunch-classification.json; SHA256 b0ff720ddd5589b85f9176099e4a2e7010398bf8fdd68731b041ddddd8cbe223.
Full c6-setup-correction.json retained: 19 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/c6-setup-correction.json; SHA256 7e1c3b60c3e359c094c7d2db43c06b5514f07c61c6096a480395df8aee316b08.
Full c6-configuration-timing-readback.json retained: 7 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/c6-configuration-timing-readback.json; SHA256 e0b86894262004ca74d94469623040c44c91f69b70fa5976248d7745d9dd749b.
Full c6-disk-guard-journal.txt retained: 11 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/c6-disk-guard-journal.txt; SHA256 161399aea988a36d1777d3572b4467b418f042012689e684c4c7b0225e0cc73d.
Full c6-own-unit-termination.json retained: 256 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/c6-own-unit-termination.json; SHA256 ec8cce2c1e4782207e48a5617b8fdd95af28a4a929be7b0adff248ce3a8e5e91.
Full c6-interrupted-cache-release.txt retained: 2 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/c6-interrupted-cache-release.txt; SHA256 e31be0d710eab75be307c396a6b0b2c1cdda7ea1756cd4c71ae3dbe1c84bbe1b.
Full c6-disk-after-release.txt retained: 2 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/c6-disk-after-release.txt; SHA256 2fdeee5aad7e809e01aac85ca75d59dff21f59069e0617cae403faa53ce91b4c.
Full c6-interrupted-retained-manifest.json retained: 218 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/c6-interrupted-retained-manifest.json; SHA256 f80ea4e4fe7832c218322929f84134eeb4eac328ef9cee29c0401ac720abb84e.
Full c6-host-recovery-mayor-peek.txt retained: 6 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/c6-host-recovery-mayor-peek.txt; SHA256 ffe8f3f96d4c57cf0095f489028dafef508bd0af3e0120c366538fbc61c4259e.
Full fast-results.tsv retained: 4 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/fast-results.tsv; SHA256 81ecd95dffa4fce267fcb4bb06199f24db737bc2b47ca4603fad7f783992815a.
Full fast-format.log retained: 13 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/fast-format.log; SHA256 5a6bd2bbb3c5f6fe75402972019029291cb6a1f95b63e8eea9086ea94914e2f7.
Full fast-policy.log retained: 115 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/fast-policy.log; SHA256 0037e57e4911464c0e74afa67fc8c8e221821af6f0e7c20f5cc7452ff816c2a8.
Full fast-drift.log retained: 58 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/fast-drift.log; SHA256 1760e75e4b85ed778ffd146e9e74a6761887aced47869499bf287d0308dde64b.
Full fast-runtime.log retained: 19 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/fast-runtime.log; SHA256 0bb21bb63f8fdd6fccd5dc4fb78b4fbcf6fa8119e5b4e9821eac4406bcff7265.
Full ancestry-scope-receipt.json retained: 12 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ancestry-scope-receipt.json; SHA256 b5d8b33b4e52ead6c30dc7c3037bbd60f51bdd5328b56c5ea1b4ad26c2cda197.
Full ci-required-accounting-retained.json retained: 161 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ci-required-accounting-retained.json; SHA256 82c294d2eedb41b9004ba640a75ae768c2d72cbed56113a0c4b0c458f1f05b1b.
Full ci-required-closure.json retained: 14 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ci-required-closure.json; SHA256 b9a1df6d204b4b7f5d28251faaaf3e5691ffddf9257beec124eae3c9a2fe5c69.
Full ci-required-credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ci-required-credential-windows-reach.json; SHA256 9f73c102fdc831ef49e5cf619eb4649b00d26a2428b69684a05e9a75b88ca796.
Full ci-required-windows-native-reach.json retained: 173 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ci-required-windows-native-reach.json; SHA256 6d6e03999f5d87887abbea5d84d5f02cee9bf9385eb0b53154000e6dbff0463e.
Full ci-required-retained-manifest.json retained: 194 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/ci-required-retained-manifest.json; SHA256 f78a30a222279bb4bfaebe439221873e362938bf36d13068c0b62f5867d50f04.
Full push-target-probe.json retained: 16 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/push-target-probe.json; SHA256 4b22f613f9f5dc5e92f061ceabc55ddd77be90191c98e3e4140399f92be87d89.
Full investigation-hash-check.txt retained: 27 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/investigation-hash-check.txt; SHA256 e96e5486db56c19e89aad3ab0554fa5e9530be1b71a0044fa9c8992a029b8b5e.
Full investigation-SUMMARY.txt retained: 87 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/investigation-SUMMARY.txt; SHA256 9c9dd310d1c108468afea07a32671383d4653fb955a1f22b3547b1f970452ba7.
Full historical-coverage-job-primary.json retained: 1 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/historical-coverage-job-primary.json; SHA256 19efe043453c8e6e646b3dfad1026b07c1e950adbb8ccccc8443d276329d1ff5.
Full pr-main-draft.md retained: 13 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/pr-main-draft.md; SHA256 99d08fdeb689f310e168124f8773a3d565bd5b56f77d3df909b30630057c9f06.
Full post-merge-extra-body.txt retained: 20 lines; /var/tmp/gc-gate-ga-a89lg33n-w_8v7ps3/post-merge-extra-body.txt; SHA256 546a32df3e950d856f53d0b59227e7c95c8c12f25e801d79866475d0bbc959c7.
Full Full canonical execution receipt retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-a89lg33n.c3/evidence/execution.json; SHA256 d36af870c5ce374f26797b268e3c98846ac2e198dc4a923ab81cad6f97d4497c.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-a89lg33n.c3/evidence
