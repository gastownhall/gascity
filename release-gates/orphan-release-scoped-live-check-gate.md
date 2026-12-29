# Orphan-assignment release gate

**Verdict:** **PASS**

Evaluated 2026-12-17T19:12:48.435722+00:00 for ga-b38bl4qc (build ga-y0ft4d, review ga-0dstpc54, architecture ga-w45zp1).
Source checkout `deploy/ga-b38bl4qc-gate` was clean at the exact reviewed/carryover commit before adding this report. The ten pre-existing untracked role drafts were hash-verified against backups and preserved in `/var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/role-drafts`.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Live ga-0dstpc54 is closed with verdict pass at the original SHA; mechanical-conflict carryover independently recomputed twice, only cmd/gc/BUILD.bazel differs. |
| 2 | Acceptance criteria met | PASS | AC1–AC12 below; all 13 changed tests verified by name, including the real-bd conditional-release test's three cells. |
| 3 | Tests pass and required CI jobs accounted | PASS | Valid full-suite remote engine, 167675 PASS / 0 FAIL / 630 SKIP; native floor complete; all required local jobs passed; two native Windows jobs explicitly deferred to PR CI per 3e. |
| 4 | No unresolved high-severity review findings | PASS | HIGH=0. One non-blocking stale NativeDoltStore explanatory comment is recorded by review; runtime behavior remains correct and the PR body does not repeat that claim. |
| 5 | Feature checkout clean | PASS | Git status empty at the reviewed source; canonical merge status empty. This report is the only publication addition to the previously clean source checkout. |
| 6 | Merge state recorded; builds on its merge base | PASS | clean (origin/main@c51cccfae5ecf9939a40c1298d0e3c061530814b). Canonical merge 3954f4b0f34af4519407ab7bc1255dcb861264aa passed full bazel build --config=remote-exec --noremote_local_fallback //... (build/nogo), exit 0; retained C6 run re-read rather than repeated. |
| 7 | Single feature theme | PASS | Two team-authored red/green commits, one orphan-assignment release optimization and its regression guards; no internal documentation or unrelated ancestor changes. Stack-aware ancestry guard passed again immediately before branch creation. |

## Acceptance evidence

| Criterion | Result | Independent check |
|---|---|---|
| AC1 | PASS | work_assignment.go: ListQuery now includes strings.TrimSpace(expectedAssignee); one List, Status, Live, TierBoth preserved. Unit spy checks exact query. |
| AC2 | PASS | ResultSemantics and EmptyAssigneeMeansNoFilter guard absent/nil/id/status/error and trimming behavior. |
| AC3 | PASS | fakeScopedBdCLI under real NewBdStore filters raw status and assignee, supports show only as a regression detector; DropsRawNonOpenRows includes positive controls. |
| AC4 | PASS | sweep skip before read/probe; SkipsDeferredOpenWorkWithoutAnyRead covers timed and indefinite deferral and zero I/O/counters. |
| AC5 | PASS | ReleasesInProgressDespiteStaleDeferUntil keeps in_progress release behavior. |
| AC6 | PASS | LapsedDeferralIsNotSkipped passes real sweepStart, not a zero instant. |
| AC7 | PASS | DetachedProbeNotRunForSkippedOrRefusedWork pairs both skipped shapes and refused verification with positive controls. |
| AC8 | PASS | ReadsTheWispTier checks raw status/open and assignee on the query leg. |
| AC9 | PASS | Confirmed orphan-close path keeps the scoped live check; DeferredOpenWorkStillGoesThroughTheLiveCheck verifies it. Reviewer minor: NativeDoltStore rationale in its comment is stale; runtime remains correct. |
| AC10 | PASS | Real-bd integration test has three ordered cells: open visible, deferred omitted while Get folds to open, fenced release refused without changing assignee/deferral. All three real-bd cells independently found PASS in integration-packages-1f1f1fd03d13de1a8e5a.log. |
| AC11 | PASS | Independent make -k check/unit, acceptance, integration-packages/full, latency, split-strict, policy/format/generated drift and hook ownership checks PASS. API/events/OpenAPI untouched. |
| AC12 | PASS | Independent original-base inspection at 0629c3fce24f471873a5945869afed1f0074fc93 shows store.List with Live/TierBoth and no Live.Get inside the helper. Proof: /var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/ac12-collision.txt. |

## Recorded fields

```
deploy_mode: remote
base_ref: origin/main
reviewed_original: c388ed42093d64806ff8fdb73a1e7cd496d53ec1
deploy_sha: 24f15cb869906856daff5c60790a03224e5bb562
review_carryover_verified: c388ed42093d64806ff8fdb73a1e7cd496d53ec1 -> 24f15cb869906856daff5c60790a03224e5bb562 mechanical-conflict files=cmd/gc/BUILD.bazel patch-id=270b6a05cc91b820cb02df32b250f47200319189
gate_base_sha: c51cccfae5ecf9939a40c1298d0e3c061530814b
gate_base_kind: current-tip
gate_head: 24f15cb869906856daff5c60790a03224e5bb562
merge_head: 3954f4b0f34af4519407ab7bc1255dcb861264aa
merge_tree: 59a9b09dde96a4f0481d147940b872201dd1b528
merge_state: clean (origin/main@c51cccfae5ecf9939a40c1298d0e3c061530814b)
merge_validation: canonical merge built and tested; current-base conflict resolution and merged-result validation belong to MPR's merge-time path (packs/actual/deployer/docs/merge-time-guarantee.md).
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote/logs
test_counts: PASS=167675 FAIL=0 SKIP=630
waiver_ref: none (gascity has no waiver path)
failure_attribution: none (0 failed results)
ci_lane_run: n/a (no CI-config change in the 7-file diff)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
heavy_mode: none (heavy-composite-gate.sh classify exited 0)
coverage_check: n/a (no heavy package selected; the standard full-suite chain ran)
known_red_precheck: proceed reason=nothing-known-red; check-routed-test-rows green; ga-1ptv4jey may be stale
policy_lane: make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks; PASS, exit 0
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code; PASS, exit 0 (Gazelle warnings retained in the log; no tracked drift)
format_lane: run-pinned-lint.sh -- make fmt-check; PASS, exit 0
policy_attribution: none
complexity_advisory: releaseOrphanedPoolAssignments 40 -> 41 against the pinned base. No acceptance criterion names complexity-check; the repository reports this metric as advisory. No baseline edited.
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.zdFqU7 c51cccfae5ecf9939a40c1298d0e3c061530814b 24f15cb869906856daff5c60790a03224e5bb562 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status
ci_required_accounting:
  runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit 0; log /var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/ci-required/runner-policy.log
  changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.zdFqU7 c51cccfae5ecf9939a40c1298d0e3c061530814b 24f15cb869906856daff5c60790a03224e5bb562 fork; exit 0; log /var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/ci-required/closure.txt
  credential-provider-windows | DEFERRED-TO-PR-CI | reason=non-linux-runner; runner blacksmith-4vcpu-windows-2025; reach=none; proof /var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/ci-required/credential-windows-reach.json
  pack-gate | LOCAL-PASS | bash /var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/ci-required/pack-gate.sh (the two CI run steps verbatim, second env GC_TEST_GASCITY_PACKS_REGISTRY=main); exit 0; log /var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/ci-required/pack-gate-output.txt
  windows-lane | LOCAL-PASS | bash /var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/ci-required/windows-lane.sh (all four CI run steps verbatim; third runs in tools/nogo); exit 0; log /var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/ci-required/windows-lane-output.txt
  windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; runner blacksmith-4vcpu-windows-2025; reach=none; proof /var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/ci-required/native-windows-reach.json
windows_reach: credential-provider-windows=none (script stdout empty, exit 0); windows-lane-test=none (its two package lists, herdr and selection-tool Windows build closures computed independently; the changed internal/beads integration test is excluded without integration tags)
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
floor_topup.load: {"read_errors": 0, "run_max_load": 31.88, "run_mean_load": 28.06, "run_readings": 7, "run_start_load": 33.96, "threshold": 15, "wait_first_load": 18.12, "wait_max_load": 37.36, "wait_mean_load": 31.55, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 600}
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 33.96
run_max_load: 31.88
run_mean_load: 28.06
run_readings: 7
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
farm_test_seconds: 13642.595
owned_topup: [] (none needed; every owned test passed in the farm logs)
latency_leg: measured; probe clear; TestGcBdLatencyBudget PASS; TestGcSeatHookLatencyBudget PASS; no latency result from the main integration leg counted
split_strict: required=true result=pass shards=30 targets=2; workflow verdict exit 0; no cached/retried/other-strategy test result
skip_inventory: {"environment-absence": 103, "other": 511}; full inventory and native floor reasons retained separately
```

## Actual test commands

The standard engine ran unit, acceptance, integration-packages, integration-full and integration-latency, followed by split-strict and the native coverage floor. Phase order and no-cache/remote-only predicates were verified from BEP; the compile/action cache is allowed, cached test results are not.

```
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=split-strict BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote/split-strict/split-strict.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

```
diff_tests_executed:
  TestLiveWorkAssignmentAssigneeMatches_DropsRawNonOpenRows PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-23e7d9fc763496dd8095.log)
  TestLiveWorkAssignmentAssigneeMatches_EmptyAssigneeMeansNoFilter PASS (integration-packages-074fc6c34a1fb2577127.log, unit-10cc7795c0ec199a5530.log)
  TestLiveWorkAssignmentAssigneeMatches_ReadsTheWispTier PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-2bde55fab377f50b4739.log)
  TestLiveWorkAssignmentAssigneeMatches_ResultSemantics PASS (integration-packages-75af79934639abaae69c.log, unit-f679cd2551fcc64525aa.log)
  TestLiveWorkAssignmentAssigneeMatches_ScopesTheListToTheAssignee PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-5a9df316125cd0aeff2e.log)
  TestReleaseConfirmedOrphanSessionWork_DeferredOpenWorkStillGoesThroughTheLiveCheck PASS (integration-packages-bc482d2ae768251ad47f.log, unit-5a9df316125cd0aeff2e.log)
  TestReleaseOrphanedPoolAssignments_BdStoreKeepsStoreDeferredRow PASS (integration-packages-830685c60d0c2dd88567.log, unit-abd97d2cb9b450225d57.log)
  TestReleaseOrphanedPoolAssignments_DetachedProbeNotRunForSkippedOrRefusedWork PASS (integration-packages-cb110414c557c0928e82.log, unit-cd6930bb0d0da8646500.log)
  TestReleaseOrphanedPoolAssignments_LapsedDeferralIsNotSkipped PASS (integration-packages-75f7330b9b673df65e4f.log, unit-088cc38d26d094729229.log)
  TestReleaseOrphanedPoolAssignments_NativeStoreKeepsStoreDeferredRow PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-5f5a383363926044dfbf.log)
  TestReleaseOrphanedPoolAssignments_ReleasesInProgressDespiteStaleDeferUntil PASS (integration-packages-568812e4d525bdd1f974.log, unit-912ab643330b35bd0b6b.log)
  TestReleaseOrphanedPoolAssignments_SkipsDeferredOpenWorkWithoutAnyRead PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-f93a0ca96ccc61d0cae9.log)
  TestBdStoreLiveScopedListAndConditionalReleaseSkipDeferredRows PASS (integration-packages-1f1f1fd03d13de1a8e5a.log)
GATE_TEST_EVIDENCE_RESULT ok: 13 diff-owned tests verified by name
```

## Skips and environment

The raw terminal-result count includes 630 SKIPs; none originates in a touched test file. Phase-specific slow-test guards are covered by the integration tier. Environment-absence cases were rerun by the required native floor (14 steps, each exit 0); residual non-owned native skips remain inventoried under the documented top-up rule. Remaining skips name platform-only paths, intentionally unavailable provider/armed-session fixtures, opt-in cases and negative/refused storage fixtures. No skipped test is used to claim coverage of this change: every owned test has an actual PASS, including timed/indefinite deferred skips, stale in-progress deferral, scoped/raw-status/wisp list checks and real-bd CAS. See the retained full reasons and logs below.

Rootless Podman socket answered OK, rootless=true; cached Dolt image matches deps.env 2.6.0; ICU74 verdict=OK with recorded library hashes. The wrapper pinned bd v1.4.0 from this tree. Fast and CI lanes used separate fresh views; the canonical merge was not contaminated by their builds.

The native floor's ordinary bounded load wait expired after 600 seconds; it ran under the recorded load and all steps exited 0. This is load telemetry, not an attributed failure or waiver.

## Isolation and load receipts

```
format: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.zdFqU7 head=3954f4b0f34a tree=59a9b09dde96 dir=/var/tmp/gc-fresh-tree.JXOJd0 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.zdFqU7,bazel-out,bazel-testlogs
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.17 run_max_load=16.95 run_mean_load=14.98 run_readings=8 wait_first_load=14.17 wait_max_load=14.17 wait_mean_load=14.17 wait_readings=1 read_errors=0
policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.zdFqU7 head=3954f4b0f34a tree=59a9b09dde96 dir=/var/tmp/gc-fresh-tree.lJPtl6 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.zdFqU7,bazel-out,bazel-testlogs
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1081 wait_timed_out=0 run_start_load=14.54 run_max_load=15.46 run_mean_load=14.90 run_readings=3 wait_first_load=15.98 wait_max_load=36.90 wait_mean_load=26.74 wait_readings=37 read_errors=0
drift: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.zdFqU7 head=3954f4b0f34a tree=59a9b09dde96 dir=/var/tmp/gc-fresh-tree.1f1DvS modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.zdFqU7,bazel-out,bazel-testlogs
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.69 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.69 wait_max_load=13.69 wait_mean_load=13.69 wait_readings=1 read_errors=0
complexity: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.zdFqU7 head=3954f4b0f34a tree=59a9b09dde96 dir=/var/tmp/gc-fresh-tree.c4QQ4A modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.zdFqU7,bazel-out,bazel-testlogs
complexity: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.42 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.42 wait_max_load=14.42 wait_mean_load=14.42 wait_readings=1 read_errors=0
pack-gate: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.zdFqU7 head=3954f4b0f34a tree=59a9b09dde96 dir=/var/tmp/gc-fresh-tree.tSUXsY modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.zdFqU7,bazel-out
pack-gate: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.10 run_max_load=14.53 run_mean_load=13.94 run_readings=4 wait_first_load=14.10 wait_max_load=14.10 wait_mean_load=14.10 wait_readings=1 read_errors=0
windows-lane: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.zdFqU7 head=3954f4b0f34a tree=59a9b09dde96 dir=/var/tmp/gc-fresh-tree.TRlLSD modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.zdFqU7,bazel-out
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.77 run_max_load=16.66 run_mean_load=14.54 run_readings=7 wait_first_load=12.77 wait_max_load=12.77 wait_mean_load=12.77 wait_readings=1 read_errors=0
```

## Retained evidence

C6 output: `/var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/c6-output.txt`; detached run `/var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/c6-run`. Review/carryover, acceptance mappings, original collision proof, fast-lane commands/results and CI step plans are retained under `/var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt`.

The initial evidence directory `/var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence` was abandoned before any Bazel test: RBE_RC_CHECK refused my symlink evidence ancestor. No BEP, result log, named failure or unfinished test existed; gate-remote-failures.py classify returned 2. The path was corrected to the real canonical directory. This one fresh complete run at `/var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2` is the sole test evidence; no result was stitched from the refused attempt.

Full execution.json retained: 6244 lines; /var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/execution.json; SHA256 34f6c0dfc688a154b5088e913c948d82e12932d357a4640fa962b50ca412c714.
Full skip inventory retained: 4914 lines; /var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote/skip-inventory.json; SHA256 109edf58a03deb6a88aae1832e7d0d7ac2ecc43f0a40ae93e4284b3fea75574b.
Full native floor steps retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote/floor-topup.json; SHA256 57d22ea9325749d48caec3857bc980adfbb82c41334f51b961fe64fd98640d87.
Full by-name evidence retained: 19 lines; /var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote/by-name.txt; SHA256 f6ff6a16e389105a7c6f10e5150c55dd1b042bb74e2ed1b574118894593be76d.
Full CI required accounting retained: 74 lines; /var/tmp/gc-gate-ga-b38bl4qc-dl0n4sqt/ci-required/accounting.json; SHA256 086ab82b13002515a7dd85700ddce94a5582d86f9073398a34275bf893cf6cbe.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote","gate_base":"c51cccfae5ecf9939a40c1298d0e3c061530814b","gate_head":"24f15cb869906856daff5c60790a03224e5bb562","admission":{"class":"remote","floor_gib":25.0,"free_gib":63.260250091552734,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"c51cccfae5ecf9939a40c1298d0e3c061530814b","head":"24f15cb869906856daff5c60790a03224e5bb562","merge":"3954f4b0f34af4519407ab7bc1255dcb861264aa","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"6080c8c021535e91d9a7d05a2fe52db2ed1e3c7fc60ffaf22df9e0a708f9e76e"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1412.547},"farm_test_seconds":13642.595,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":47.09,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=9.91 load5=13.29 load15=9.35 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=9.91 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 10.02 13.00 9.36 11/1053 41393"],"window":{"readings":6,"max_load1":"9.91","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43972}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":33.96,"run_max_load":31.88,"run_mean_load":28.06,"run_readings":7,"wait_first_load":18.12,"wait_max_load":37.36,"wait_mean_load":31.55,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":221320}}},"test_cmd":{"elided_array":{"items":5,"bytes":2064}},"test_counts":{"PASS":167675,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestLiveWorkAssignmentAssigneeMatches_DropsRawNonOpenRows PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-23e7d9fc763496dd8095.log)\n  TestLiveWorkAssignmentAssigneeMatches_EmptyAssigneeMeansNoFilter PASS (integration-packages-074fc6c34a1fb2577127.log, unit-10cc7795c0ec199a5530.log)\n  TestLiveWorkAssignmentAssigneeMatches_ReadsTheWispTier PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-2bde55fab377f50b4739.log)\n  TestLiveWorkAssignmentAssigneeMatches_ResultSemantics PASS (integration-packages-75af79934639abaae69c.log, unit-f679cd2551fcc64525aa.log)\n  TestLiveWorkAssignmentAssigneeMatches_ScopesTheListToTheAssignee PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-5a9df316125cd0aeff2e.log)\n  TestReleaseConfirmedOrphanSessionWork_DeferredOpenWorkStillGoesThroughTheLiveCheck PASS (integration-packages-bc482d2ae768251ad47f.log, unit-5a9df316125cd0aeff2e.log)\n  TestReleaseOrphanedPoolAssignments_BdStoreKeepsStoreDeferredRow PASS (integration-packages-830685c60d0c2dd88567.log, unit-abd97d2cb9b450225d57.log)\n  TestReleaseOrphanedPoolAssignments_DetachedProbeNotRunForSkippedOrRefusedWork PASS (integration-packages-cb110414c557c0928e82.log, unit-cd6930bb0d0da8646500.log)\n  TestReleaseOrphanedPoolAssignments_LapsedDeferralIsNotSkipped PASS (integration-packages-75f7330b9b673df65e4f.log, unit-088cc38d26d094729229.log)\n  TestReleaseOrphanedPoolAssignments_NativeStoreKeepsStoreDeferredRow PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-5f5a383363926044dfbf.log)\n  TestReleaseOrphanedPoolAssignments_ReleasesInProgressDespiteStaleDeferUntil PASS (integration-packages-568812e4d525bdd1f974.log, unit-912ab643330b35bd0b6b.log)\n  TestReleaseOrphanedPoolAssignments_SkipsDeferredOpenWorkWithoutAnyRead PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-f93a0ca96ccc61d0cae9.log)\n  TestBdStoreLiveScopedListAndConditionalReleaseSkipDeferredRows PASS (integration-packages-1f1f1fd03d13de1a8e5a.log)\nGATE_TEST_EVIDENCE_RESULT ok: 13 diff-owned tests verified by name\n"}
```

This PASS permits PR publication. Merge still requires CI / required on the PR head and success of both deferred native Windows jobs. Merge authority is MPR; this gate does not merge.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-b38bl4qc.c3/evidence-2
