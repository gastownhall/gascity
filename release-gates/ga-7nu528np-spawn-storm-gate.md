# Spawn-storm threshold and dedup release gate

**Verdict:** **PASS**

Bead ga-7nu528np; review ga-7agnj2is; build lineage ga-7k8c90 and ga-482x6ye9.
Evaluated 2026-12-21T13:38:58+00:00.
Reviewed deploy source: c628c8ab2b400d2fb9e4221516bd5648934ea81e.
DEPLOY_MODE: remote; BASE_REF: origin/main; push remote: fork (quad341/gascity).
No docs/PROJECT_MANIFEST.md exists in the evaluated tree. Criteria use the shipped release-gate protocol, TESTING.md, Makefile and merged workflows.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — review names the exact source. reviewer-added-tests.sh independently verified the single additive test commit, exit 0; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/prechecks/reviewer-tests-check.txt. |
| 2 | Acceptance criteria met | PASS — threshold changes alert once above the count floor, including waiting and repeatedly claimed beads; failed sends preserve pending state and retry keys; later storms get a distinct key; count ledger format stays compatible. All 11 owned parents and 15 existing detector controls pass. |
| 3 | Tests and required CI coverage | PASS — full five-phase suite and native floor: 168067 PASS, 0 FAIL, 630 SKIP. All owned tests pass. Six-LEAF CI account and native Windows deferral below. This PASS authorizes PR-open. |
| 4 | No unresolved HIGH findings | PASS — zero unresolved HIGH findings. P4 ga-8l0be2c0 tracks advisory suppressed repeat attempts for noncanonical numeric threshold spellings. |
| 5 | Clean branch | PASS — validation checkout has no tracked or untracked changes. The gate record is the sole publication follow-up; publication verifies the committed deploy branch is clean before pushing. |
| 6 | Merge state and build/vet | PASS — clean merged tree; bazel build --config=remote-exec --noremote_local_fallback //... exits 0 over 1531 targets; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/prechecks/build-complete.log. |
| 7 | Single feature theme | PASS — one spawn-storm detector change and its tests. Ancestry accepts only the confirmed same-feature build/rework/review lineage; no stack or cascade. |

merge_state: clean (origin/main@7d8f39810b575b316f67bd7b10701f5f049f1c00)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: 7d8f39810b575b316f67bd7b10701f5f049f1c00
gate_head: c628c8ab2b400d2fb9e4221516bd5648934ea81e
merge_head: e9997507639532d7979cb719a2015a715de5a79b
merge_tree: 316a1702389bfab7c45a885ca91872d33f208756
reviewer_tests_verified: 5d528a2eee035359e06b1e6b3562bd768736b5ba -> c628c8ab2b400d2fb9e4221516bd5648934ea81e files=examples/gastown/maintenance_scripts_test.go

Preflight: no PR was named. The commit-to-pulls API returned HTTP 422, No commit found for SHA, for the unpublished local reviewer commit. Review provenance confirms it was not pushed, so the normal first-PR gate applied.

C2 mapping: AlertsOnceWhenThresholdChangesMidStorm covers both directions; ThresholdChangeAlertsABeadWaitingInThePool and ThresholdChangeStaysQuietBelowCount cover pool/count boundaries; NoRememberedThresholdIsNotAChange covers upgrade behavior. ThresholdChangeReachesABeadClaimedAtTheChange and ThresholdChangeSurvivesAClaimThatSpansSweeps cover delayed evaluation. RetriesThresholdChangeAlertWhenUndeliverable and ThresholdChangeFailedSendKeepsAWaitingBeadsRecords cover delivery failure. ChangeAlertKeyDiffersFromTheEarlierAlert, DedupKeyNamesTheStorm and NewStormAfterCloseGetsDistinctKey cover alert identity. Existing equality-crossing, rollback, persistence, suspended-rig and comeback controls also pass.

fast_lane: PASS before the suite
format_lane: fresh-tree-run.sh → gate-base.sh run → run-pinned-lint.sh → make fmt-check; exit 0
policy_lane: same wrapper chain → make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks; exit 0
drift_lane: own fresh view → gate-base.sh run → make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code; exit 0

Each fast lane used its own fresh committed view pinned to C6. Pinned and resolved formatter/linter version was 2.14.0, mismatch=false. Repository hooks are active. An initial detached launcher exited before running any check because GC_CITY_ROOT was absent; absolute paths corrected that setup. Its failed receipt remains retained. No test result was retried.

FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-7nu528np.ZJ34gR head=e99975076395 tree=316a1702389b dir=/var/tmp/gc-fresh-tree.6T7lRD modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-7nu528np.ZJ34gR,bazel-out,bazel-testlogs

FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-7nu528np.ZJ34gR head=e99975076395 tree=316a1702389b dir=/var/tmp/gc-fresh-tree.W8iOwf modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-7nu528np.ZJ34gR,bazel-out,bazel-testlogs

FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-7nu528np.ZJ34gR head=e99975076395 tree=316a1702389b dir=/var/tmp/gc-fresh-tree.1VTn7v modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-7nu528np.ZJ34gR,bazel-out,bazel-testlogs

GATE_BASE_RECORD base=7d8f39810b575b316f67bd7b10701f5f049f1c00 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.W8iOwf

GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}

known_red_precheck: check-routed-test-rows passes; stale tracker ga-1ptv4jey did not park this gate.
heavy_mode: none
heavy_units: n/a
coverage_check: n/a (ordinary full-suite)
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
waiver_ref: none
failure_attribution: none

test_cmd: gate-criterion3.sh --repo MERGE_SCRATCH --base 7d8f39810b575b316f67bd7b10701f5f049f1c00 --bead-json /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence
test_cmd_scope: full-suite
test_counts: 168067 PASS, 0 FAIL, 630 SKIP (column-0 result lines; repeated jobs count separately)
test_exec_mode: remote-exec
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence/remote/logs
fallback_reason: none
farm_test_seconds: 14563.196
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 45.489009857177734, "waited_seconds": 0.001}
rbe_state: generated config present; kill switch absent; certificate valid; worker-env pin matches main
test_exec_bep: unit 452, acceptance 26, integration-packages 98, integration-full 17, integration-latency 1 results; all remote, zero cached locally/remotely, zero retries, valid windows, empty errors
owned_topup: none needed
floor_topup: complete, all 14 steps pass; remote slot released before floor
latency_leg: measured on attempt 1; both TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget PASS; probe waited 20s, released at load1=46.48 below threshold=50, seven window readings, none over threshold
delta_gate: shadow, full, reason=not-gate-pr; no narrowing
split_strict: not-required; none of the workflow's 17 storage path globs touched; ok=true

Actual phase flag records, in full:

test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

The unit leg runs make -k check (bazel test //... plus shell guards). Acceptance runs --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests. Integration packages run --config=integration //test:integration_packages. Full integration runs --config=integration --test_arg=-test.v --test_arg=-test.skip='^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$' //test/integration:integration_test. The latency leg runs that target with the corresponding anchored --test_filter, disabled sharding and canonical gate-farm-probe.sh --run_under (threshold=50, hold_max=600, poll=10).

diff_tests_executed:

TestSpawnStormDetectAlertsOnceWhenThresholdChangesMidStorm PASS (integration-packages-ff9cb121652191f033f5.log, unit-a8efc2750d58b465ffbf.log)
  TestSpawnStormDetectChangeAlertKeyDiffersFromTheEarlierAlert PASS (integration-packages-c2440ecc93e2da4ed97f.log, unit-3634f1b18e9c3836a1c1.log)
  TestSpawnStormDetectDedupKeyNamesTheStorm PASS (integration-packages-be91eec86b4dbf7e66f1.log, unit-ef24b9dbe59f5d04fac1.log)
  TestSpawnStormDetectNewStormAfterCloseGetsDistinctKey PASS (integration-packages-ff9cb121652191f033f5.log, unit-a8efc2750d58b465ffbf.log)
  TestSpawnStormDetectNoRememberedThresholdIsNotAChange PASS (integration-packages-c2440ecc93e2da4ed97f.log, unit-3634f1b18e9c3836a1c1.log)
  TestSpawnStormDetectRetriesThresholdChangeAlertWhenUndeliverable PASS (integration-packages-be91eec86b4dbf7e66f1.log, unit-ef24b9dbe59f5d04fac1.log)
  TestSpawnStormDetectThresholdChangeAlertsABeadWaitingInThePool PASS (integration-packages-a0f68450216c5e4d04af.log, unit-29937721dc700c4b8d8b.log)
  TestSpawnStormDetectThresholdChangeFailedSendKeepsAWaitingBeadsRecords PASS (integration-packages-ff9cb121652191f033f5.log, unit-a8efc2750d58b465ffbf.log)
  TestSpawnStormDetectThresholdChangeReachesABeadClaimedAtTheChange PASS (integration-packages-a0f68450216c5e4d04af.log, unit-29937721dc700c4b8d8b.log)
  TestSpawnStormDetectThresholdChangeStaysQuietBelowCount PASS (integration-packages-b51d44b27e6601511c78.log, unit-df0dcd5ff9a717b4f2a3.log)
  TestSpawnStormDetectThresholdChangeSurvivesAClaimThatSpansSweeps PASS (integration-packages-b51d44b27e6601511c78.log, unit-df0dcd5ff9a717b4f2a3.log)

skip_inventory: 614 farm and 74 native-floor events including subtests; the aggregate count above contains 630 column-0 SKIP lines. All 319 distinct source sites are UNCHANGED with line_in_hunk=no and func_touched=no, zero unresolved. Added shared helpers are confined to the gastown test fixture and used only by the new tests. The three unchanged gastown SKIPs reproduce at the pinned base with identical reasons: embedded pack lacks alternate_on, farm worker lacks zsh, farm awk lacks a comma-decimal locale. The floor resolves the latter two on this host. Other skips are unchanged platform/capability guards, opt-in external services/live journeys, deliberate fixture-shape exclusions and existing TODO behavior.
skip_justification: no owned test skipped; no skip guard, existing test body or production Go helper changed. The detector behavior is covered by every owned parent and all existing detector controls. Runtime conformance helper references and the dispatch CONT-context reason were checked against raw logs.

Observed host load:
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=16.56 run_max_load=20.71 run_mean_load=14.28 run_readings=42 wait_first_load=16.56 wait_max_load=16.56 wait_mean_load=16.56 wait_readings=1 read_errors=0
native_floor_load: {"read_errors": 0, "run_max_load": 16.6, "run_mean_load": 15.34, "run_readings": 7, "run_start_load": 14.67, "threshold": 15, "wait_first_load": 14.67, "wait_max_load": 14.67, "wait_mean_load": 14.67, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}

ci_required_closure: python3 ci_required_triggers.py MERGE_SCRATCH 7d8f39810b575b316f67bd7b10701f5f049f1c00 c628c8ab2b400d2fb9e4221516bd5648934ea81e fork; exit 0; merged ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status
ci_required_accounting:

runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=(temporary file) python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/ci-accounting/runner-policy.log
changes | LOCAL-PASS | ci_required_triggers.py on merged workflow; exit 0; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/ci-accounting/closure.txt
credential-provider-windows | NOT-TRIGGERED | NON-LINUX; needs.changes.outputs.credential_provider == 'true' is false; credential_provider and shared filters did not match; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/ci-accounting/closure.txt
pack-gate | LOCAL-PASS | scripts/update-bundled-gastown-pack --check; GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live, with workflow retry loops; exit 0; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/ci-accounting/pack-gate.log
windows-lane | LOCAL-PASS | whole-module Windows build/test compile, tools/nogo Windows analyzer build/test compile, macOS whole-module build/test compile; exit 0; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/ci-accounting/windows-lane.log
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to blacksmith-4vcpu-windows-2025; independent test-binary reach proof /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/ci-accounting/native-windows-reach.txt

windows_reach: credential-provider-windows none (job not triggered); windows-lane-test independently reaches internal/bootstrap/packs/core/assets/scripts/spawn-storm-detect.sh through its own Windows test-binary closure
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

The windows-lane workflow commands all exited 0:

    GOOS=windows go build ./...
    GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
    (cd tools/nogo; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...)
    GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...

Merge requires CI / required green on the exact PR head and deferred windows-lane-test successful (or skipped only by its own path filter). Cross-compilation is not a native Windows runtime result.

Full execution.json retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence/execution.json; SHA256 f28b623de1d1269852e4a2a704c0632560ea4fef891bc3f02b981335359bd72a.

Full skip inventory and mapping retained: 5508 lines; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/skip-audit/inventory.json; SHA256 f850dbac623802c538dc8574b373d2e32dc16f8a1f1f366f33ad26e7cf853f4a.

Full skip-site proof retained: 319 lines; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/skip-audit/site-audit.txt; SHA256 16a22ab5c5ba8a650cde9f92940ca20706a3f57f6305fbce16bb4a5a21970934.

Full base skip comparison retained: 5 lines; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/skip-base/compare.txt; SHA256 d647fb6b4ed0f559d1575e7376766b705622235916ea27125f9626615b766f88.

Full native floor steps retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence/remote/floor-topup.json; SHA256 52d7d2bcfe81df9e357fb559c64d5536970bba78022a7bb07521d32ad54e58bc.

Full detector controls retained: 32 lines; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/acceptance-controls-by-name.txt; SHA256 46cc89a9e545e3de155ce2f2bb7928b504c6b840f315bc77a3434d5d7a32088a.

Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/ci-accounting/closure.txt; SHA256 c81c4cd054b4a434a7baf91c2d130e7a300dbcccfacd50709d4c556b35c6ec23.

Full Windows native reach retained: 12 lines; /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/proof/ci-accounting/native-windows/reach.json; SHA256 692a22a0bc49c9b50342e8ea122e36f1c2f71313b60f46f2825f1cff3cf7d059.

Compact execution record:

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence/remote","gate_base":"7d8f39810b575b316f67bd7b10701f5f049f1c00","gate_head":"c628c8ab2b400d2fb9e4221516bd5648934ea81e","admission":{"class":"remote","floor_gib":25.0,"free_gib":45.489009857177734,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"7d8f39810b575b316f67bd7b10701f5f049f1c00","head":"c628c8ab2b400d2fb9e4221516bd5648934ea81e","merge":"e9997507639532d7979cb719a2015a715de5a79b","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"b41d9ee4e161521a01021ff1390d4ae8a311e66d2f7d6133ffd1b73a9993ddec"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":14563.196,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":78.136,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=64.81 load5=82.35 load15=44.89 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=46.48 load5=77.03 load15=43.94 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=7 max_load1=46.48 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 35.91 70.82 43.07 19/1627 40044"],"window":{"readings":7,"max_load1":"46.48","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43739}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":14.67,"run_max_load":16.6,"run_mean_load":15.34,"run_readings":7,"wait_first_load":14.67,"wait_max_load":14.67,"wait_mean_load":14.67,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":219992}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":168067,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestSpawnStormDetectAlertsOnceWhenThresholdChangesMidStorm PASS (integration-packages-ff9cb121652191f033f5.log, unit-a8efc2750d58b465ffbf.log)\n  TestSpawnStormDetectChangeAlertKeyDiffersFromTheEarlierAlert PASS (integration-packages-c2440ecc93e2da4ed97f.log, unit-3634f1b18e9c3836a1c1.log)\n  TestSpawnStormDetectDedupKeyNamesTheStorm PASS (integration-packages-be91eec86b4dbf7e66f1.log, unit-ef24b9dbe59f5d04fac1.log)\n  TestSpawnStormDetectNewStormAfterCloseGetsDistinctKey PASS (integration-packages-ff9cb121652191f033f5.log, unit-a8efc2750d58b465ffbf.log)\n  TestSpawnStormDetectNoRememberedThresholdIsNotAChange PASS (integration-packages-c2440ecc93e2da4ed97f.log, unit-3634f1b18e9c3836a1c1.log)\n  TestSpawnStormDetectRetriesThresholdChangeAlertWhenUndeliverable PASS (integration-packages-be91eec86b4dbf7e66f1.log, unit-ef24b9dbe59f5d04fac1.log)\n  TestSpawnStormDetectThresholdChangeAlertsABeadWaitingInThePool PASS (integration-packages-a0f68450216c5e4d04af.log, unit-29937721dc700c4b8d8b.log)\n  TestSpawnStormDetectThresholdChangeFailedSendKeepsAWaitingBeadsRecords PASS (integration-packages-ff9cb121652191f033f5.log, unit-a8efc2750d58b465ffbf.log)\n  TestSpawnStormDetectThresholdChangeReachesABeadClaimedAtTheChange PASS (integration-packages-a0f68450216c5e4d04af.log, unit-29937721dc700c4b8d8b.log)\n  TestSpawnStormDetectThresholdChangeStaysQuietBelowCount PASS (integration-packages-b51d44b27e6601511c78.log, unit-df0dcd5ff9a717b4f2a3.log)\n  TestSpawnStormDetectThresholdChangeSurvivesAClaimThatSpansSweeps PASS (integration-packages-b51d44b27e6601511c78.log, unit-df0dcd5ff9a717b4f2a3.log)\nGATE_TEST_EVIDENCE_RESULT ok: 11 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-7nu528np.c3/evidence
