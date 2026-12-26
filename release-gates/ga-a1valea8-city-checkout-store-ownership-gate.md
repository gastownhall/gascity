**Verdict:** **PASS**

Release gate for ga-a1valea8: city-checkout store ownership and recovery.

Reviewed source: `8df4681b3f0658739e1549a0cc2d2b86a165d9b9`.
gate_base: `7b8fe12c52201372714904511380f9d423a01ca2`
gate_head: `8df4681b3f0658739e1549a0cc2d2b86a165d9b9`
validation_commit: `796ae899a3d8a302ccd49a7975eb93dff5b88f49`
validation_tree: `15ce080761da2100c21d117b55c29469d6ad0e33`
DEPLOY_MODE: remote; BASE_REF: origin/main; gate_base_kind: current-tip.
merge_state: clean (origin/main@7b8fe12c52201372714904511380f9d423a01ca2)
merge_validation: clean merged result built, vetted and tested; merge authority checks the actual merge head.

No PROJECT_MANIFEST.md exists here. Commands follow TESTING.md, Makefile, the merged CI workflow and the deployer release criteria.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — refresh review ga-c3orrj1v directly reviews the exact source and closes pass. No SHA carryover or branch-tip substitution. |
| 2 | Acceptance | PASS — all eight owned tests, both independent negative proofs, prepared-shim checkout smoke and confined live-read comparison pass their contracts below. Redirect-only store limitation is carried into the prepared PR body. |
| 3 | Tests and CI accounting | PASS — full canonical remote suite, clear-probe latency, required split-strict lane and all 14 local floor steps; eight owned tests PASS by name; complete SKIP proof and CI leaf accounting below. No waiver. |
| 4 | High findings | PASS — exact-source review has no unresolved HIGH, style or security findings. Redirect-only recovery is a disclosed scope limit, not an excused failure. |
| 5 | Clean branch | PASS — validation checkout has no tracked or untracked change. Gate record is the sole publication addition; final committed-branch cleanliness is verified at publication. |
| 6 | Merge/build/vet | PASS — clean merge; bazel build --config=remote-exec --noremote_local_fallback //... completed 1531 targets in 193.011s, 122 remote actions, exit0. |
| 7 | One feature theme | PASS — five cmd/gc files fix one scope-ownership incident: a checkout cannot start managed recovery, and an unbound rig cannot alias the city scope and rewrite its prefix. |

## Acceptance evidence

- The second syncConfiguredDoltPortFiles rig loop checks raw rigs[i].Path before normalizedRigConfig. The normalized join semantics and other read-only callers are unchanged. TestSyncConfiguredDoltPortFilesUnboundRigsLeaveCityPrefixAlone passes for initialized-city and fresh-checkout fixtures.
- cityOwnsInitializedBdStore requires a regular .beads/metadata.json and absent .beads/redirect. The health/recovery condition retains allowRecovery and the existing !cityDoltReadinessBelongsToBd conjunct, and adds only this ownership predicate. The retry call site returns the original output/error before recoverManagedBDCommand when ownership is false.
- allowRecovery itself, recoverManagedBDCommand body and healthBeadsProviderContext body remain unchanged. The three managed-retry tests use an initialized-city fixture and pass, including the initialized-store controls in the new shape tests.
- TestCityOwnsInitializedBdStore, TestBdCommandRunnerWithManagedRetryRecoversOnlyForCityWithInitializedStore and TestBdRuntimeEnvAsksProviderToRecoverOnlyForCityWithInitializedStore pass by name and cover missing metadata, non-regular metadata, redirect files, dangling redirect symlinks and initialized-store controls.
- Full cmd/gc coverage is included in the canonical unit/integration-package and required strict targets, not a selected family offered as the suite.

Independent negative proofs (C2 only, intentionally altered disposable trees; the gated tree is unchanged):
- health-guard: only cmd/gc/bd_env.go changed; mutant tree 06c942feed9a8907f26ba45eaacab0a749b20e42; TestBdRuntimeEnvDoesNotRecoverManagedDoltForNeverInitializedCity fails as required (Bazel exit3, 1 failed names including subtests). BEP proves one remote attempt, zero cached tests/retries; /var/tmp/gate-ga-a1valea8.3icgqqnv/negative-proof/health-guard/verified.json.
- unbound-rig: only cmd/gc/beads_provider_lifecycle.go changed; mutant tree e0944a03fe452808995ef6feb29ca5ac67737b8b; TestSyncConfiguredDoltPortFilesUnboundRigsLeaveCityPrefixAlone fails as required (Bazel exit3, 3 failed names including subtests). BEP proves one remote attempt, zero cached tests/retries; /var/tmp/gate-ga-a1valea8.3icgqqnv/negative-proof/unbound-rig/verified.json.
The first negative-proof wrapper initially rejected the expected FAILED verdict; its already-completed retained result was verified without rerunning the test. Expected failures on these altered scratch trees are neither C3 failures nor attributed failures of the source.

Independent manual smoke:

- Fresh shared clone/worktree of the city repo, scrubbed environment and private PID/network namespaces, host filesystem read-only with only the scratch writable. gc config show first creates the runtime shim. The gated gc bd show then leaves no .beads directory and starts no Dolt or watchdog; bd returns its own no-database error because the clone has no main-checkout store. The literal unprepared fixture would not discriminate the fix.
- Confined live-read comparison uses a private HOME, read-only host, private PID/IPC/UTS namespaces, a private city-filesystem overlay and the live network. Deployed and gated CLIs both exit0 and return identical stdout on the same live bead; stdout SHA256 be869ed4190edbf05c6495d4cc17e245ac7fc9637f0f3a784ec2044743489d51. The ten-path host snapshot is unchanged, the city overlay probe never reached the host, and captured namespace process IDs exited.
- An initial HOME-wide overlay was rejected EINVAL before either live CLI ran. A city-only overlay self-probe succeeded; private HOME plus city overlay then completed the comparison. The rejected setup logs are retained. No source/test failure was annotated away.
- Manual evidence: /var/tmp/gate-ga-a1valea8.3icgqqnv/manual-smoke/verified-results.json; actual binary hash/build and detached logs are retained. The binary was built from validation tree 15ce080761da2100c21d117b55c29469d6ad0e33, never installed or put on the fleet PATH.
- GC_REAPER_SESSION_PURGE_AGE was independently confirmed as 876000h before the build and again before the cross-platform CI build. Repeat the live smoke after actual production deployment, as the deploy bead asks.

Disclosed limit: a city whose store exists only behind .beads/redirect receives no gc-started health/recovery through gc bd; a transport error is returned unchanged. Loading configuration may still create an inert runtime shim. These exact limitations appear in the prepared PR body.

## Fast lane and canonical test evidence

fast_lane: PASS 2026-12-15T18:59:55Z before suite setup.
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" -> PASS through gate-base.sh.
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test -> PASS.
shell_guards: check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary -> PASS.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code -> PASS in a fresh view.
known_red_precheck: exit0 proceed nothing-known-red; check-routed-test-rows green. ga-1ptv4jey is a stale tracker, not an attribution. Precheck executed once for this validation head.
test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.R6hILn --base 7b8fe12c52201372714904511380f9d423a01ca2 --bead-json /var/tmp/gate-ga-a1valea8.3icgqqnv/deploy-bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-a1valea8.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-a1valea8.c3/evidence
test_cmd_scope: full-suite
test_counts: {"FAIL": 0, "PASS": 167268, "SKIP": 630}; top-level result lines summed across jobs, not unique test names.
heavy_mode: none (classifier exit0).
test_exec_mode: "remote-exec"
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 97, "results": 97, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 46.54286193847656, "waited_seconds": 0.001}
farm_test_seconds: 14043.172
delta_gate: {"applied": false, "base": "7b8fe12c52201372714904511380f9d423a01ca2", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "8df4681b3f0658739e1549a0cc2d2b86a165d9b9", "merge": "796ae899a3d8a302ccd49a7975eb93dff5b88f49", "mode": "shadow", "phases": {}, "plan_sha256": "7404a8ab5df5ac7e1f9f252abd5f51c37574966420e6b10e7f8c1865365aa5bd", "prior": null, "reason": "not-gate-pr", "tests": {}}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 38.091, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=25.59 load5=23.57 load15=13.34 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=5 max_load1=25.59 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 17.86 21.92 13.06 7/940 40432"], "window": {"max_load1": "25.59", "over_threshold": 0, "readings": 5, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1473.148, "ok": true, "owed": true, "reason": "the change touches cmd/gc/BUILD.bazel", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
phase_test_commands: ["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a1valea8.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a1valea8.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a1valea8.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a1valea8.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec", "test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-a1valea8.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"]
test_bd: GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.R6hILn/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-a1valea8.c3/evidence/remote/logs
diff_owned_evidence: /var/tmp/gate-ga-a1valea8.3icgqqnv/diff-owned-explain.txt
failure_attribution: none — no test of the unmodified gate tree failed.
waiver_ref: none
ci_lane_run: n/a (no CI-config diff).
platform_lane_log: n/a (no Windows-only owned test).
external_lane: n/a (none named).
runtime_setup: actual SDK Go import audit finds no testcontainers import; go.sum checksum entries alone are not runtime use. Existing rootless Docker API probe exit0; no daemon installed, endpoint changed or image pulled. Canonical runner provisions pinned BD/Dolt definitions.

diff_tests_executed:
```text
diff_tests_executed:
  TestBDCommandRunnerManagedRetry_RetryDelayApplied PASS (integration-packages-830685c60d0c2dd88567.log, unit-64014bc0bb3833bc198c.log)
  TestBdCommandRunnerWithManagedRetryRecoversFromAutoImportFallback PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-5a9df316125cd0aeff2e.log)
  TestBdCommandRunnerWithManagedRetryRecoversOnlyForCityWithInitializedStore PASS (integration-packages-e5330b8c981927473156.log, unit-7b779dc61ead4a4b202b.log)
  TestBdRuntimeEnvAsksProviderToRecoverOnlyForCityWithInitializedStore PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-88978a3e14c9f0ace1ab.log)
  TestBdRuntimeEnvDoesNotRecoverManagedDoltForNeverInitializedCity PASS (integration-packages-b72a67a2f9444af705e3.log, unit-2f2647bcbea0849ea83d.log)
  TestBdStoreGetWithManagedRetryReopensAfterConnectionGenerationChanges PASS (integration-packages-568812e4d525bdd1f974.log, unit-10cc7795c0ec199a5530.log)
  TestCityOwnsInitializedBdStore PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-263adabefbd9bcdb5787.log)
  TestSyncConfiguredDoltPortFilesUnboundRigsLeaveCityPrefixAlone PASS (integration-packages-830685c60d0c2dd88567.log, unit-baf91b347b5e19e9c902.log)
GATE_TEST_EVIDENCE_RESULT ok: 8 diff-owned tests verified by name

```
floor_topup: complete=True; all 14 steps exit0; load={"read_errors": 0, "run_max_load": 14.27, "run_mean_load": 12.37, "run_readings": 7, "run_start_load": 8.52, "threshold": 15, "wait_first_load": 8.52, "wait_max_load": 8.52, "wait_mean_load": 8.52, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}; remote_slot={"outcome": "released", "released": true}; per-step commands/logs in execution.json.

## Skip evidence

skip_inventory: /var/tmp/gate-ga-a1valea8.3icgqqnv/skip-inventory-all-lanes.json; 886 non-owned observations including the 198 strict-lane observations; owned SKIP observations=0.
skip_justification: all 320 distinct source sites say line_in_hunk=no and UNCHANGED. Six tag-set test-binary closures find changed shared fixtures reachable only in cmd/gc. 6 fresh pinned-base groups (five remote and one native) compare ALL PRE-EXISTING; no new/reason-changed/diff-owned/not-judged rows. No owned SKIP is excused.
not_owned_skip_evidence: every source/reason/log at /var/tmp/gate-ga-a1valea8.3icgqqnv/skip-source-map.json; site proof /var/tmp/gate-ga-a1valea8.3icgqqnv/skip-site-proof.txt; six closure commands/results /var/tmp/gate-ga-a1valea8.3icgqqnv/shared-helper-reach.json; per-group exact commands/BEP/hash/comparisons /var/tmp/gate-ga-a1valea8.3icgqqnv/skip-base-proof.json.
Reach entries: SHARED-HUNKS cmd/gc/bd_env_test.go (initializedManagedBdCity fixture) and city_checkout_scope_test.go (cityBdStoreShapes/installUnhealthyBdProvider fixtures). These fixtures serve the owned recovery/ownership tests. Other guards concern platform/tool/backend/opt-in availability; all cmd/gc skip cases are nevertheless measured at the pinned base, including native and strict variants. Other skipping packages cannot import package main cmd/gc.

Base comparison summaries:
```text
unit-fa431076be05 COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-57737fffa073 COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages-57737fffa073 COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a02, head rbe-a13)
native-0 COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
strict-06031928479f COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
strict-83fd5cd29e58 COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

## Required CI jobs

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.R6hILn 7b8fe12c52201372714904511380f9d423a01ca2 8df4681b3f0658739e1549a0cc2d2b86a165d9b9 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs; output /var/tmp/gate-ga-a1valea8.3icgqqnv/ci-closure-fork.txt.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | Merged workflow tool evaluates packs/credential_provider/shared filters: no match; suite_mode filtered. |
| runner-policy | LOCAL-PASS | Exact job run commands/env in /var/tmp/gate-ga-a1valea8.3icgqqnv/runner-policy.sh, exit0, serialized CI jobs in detached/fresh/load-gated/isolated views; /var/tmp/gate-ga-a1valea8.3icgqqnv/ci-required/runner-policy-output.txt. |
| windows-lane | LOCAL-PASS | Exact job run commands/env in /var/tmp/gate-ga-a1valea8.3icgqqnv/windows-lane.sh, exit0, serialized CI jobs in detached/fresh/load-gated/isolated views; /var/tmp/gate-ga-a1valea8.3icgqqnv/ci-required/windows-lane-output.txt. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: NON-LINUX; needs.changes.outputs.credential_provider == true, no match. |
| pack-gate | NOT-TRIGGERED | Tool row: needs.changes.outputs.packs == true, no match. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows runtime tests; independent closure covers nine test binaries and reaches no changed input. |
windows_reach: credential-provider tool exit0 empty; native independent closure /var/tmp/gate-ga-a1valea8.3icgqqnv/native-windows-reach.json reaches no changed cmd/gc input.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
PASS authorizes PR opening. Merge requires CI / required and the deferred native Windows job to succeed on the exact PR head.

## Execution records

evidence_root: /var/tmp/gate-ga-a1valea8.3icgqqnv
canonical_execution: /var/tmp/gc-heavy-gate/runs/ga-a1valea8.c3/evidence/execution.json
retained_artifacts_manifest: /var/tmp/gate-ga-a1valea8.3icgqqnv/retained-artifacts-manifest.json
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
policy:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.R6hILn head=796ae899a3d8 tree=15ce080761da dir=/var/tmp/gc-fresh-tree.BT2ETE modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.gc-no-reap,bazel-bin,bazel-gc-merge-validate.R6hILn,bazel-out
GATE_BASE_RECORD base=7b8fe12c52201372714904511380f9d423a01ca2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.BT2ETE
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.84 run_max_load=12.48 run_mean_load=12.48 run_readings=1 wait_first_load=10.84 wait_max_load=10.84 wait_mean_load=10.84 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-a1valea8.3icgqqnv/fastlane/telemetry/gate.w1-3977642 sweeps=54 gaps=0 source_errors=0 unsupported=6 bytes=181460 overhead_cpu_ms=456
```
format-guards:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.R6hILn head=796ae899a3d8 tree=15ce080761da dir=/var/tmp/gc-fresh-tree.yH109E modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.gc-no-reap,bazel-bin,bazel-gc-merge-validate.R6hILn,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.73 run_max_load=13.38 run_mean_load=13.38 run_readings=1 wait_first_load=12.73 wait_max_load=12.73 wait_mean_load=12.73 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-a1valea8.3icgqqnv/fastlane/telemetry/gate.w1-4026987 sweeps=35 gaps=0 source_errors=0 unsupported=6 bytes=123261 overhead_cpu_ms=284
```
drift:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.R6hILn head=796ae899a3d8 tree=15ce080761da dir=/var/tmp/gc-fresh-tree.sDHWFP modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.gc-no-reap,bazel-bin,bazel-gc-merge-validate.R6hILn,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.24 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.24 wait_max_load=13.24 wait_mean_load=13.24 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-a1valea8.3icgqqnv/fastlane/telemetry/gate.w1-4054308 sweeps=13 gaps=0 source_errors=0 unsupported=6 bytes=47577 overhead_cpu_ms=131
```
runner-policy:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.R6hILn head=796ae899a3d8 tree=15ce080761da dir=/var/tmp/gc-fresh-tree.aYQpZJ modified=0 untracked=0 ignored=7 ignored_names=.bazelrc.local,.gc-no-reap,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.R6hILn
GATE_BASE_RECORD base=7b8fe12c52201372714904511380f9d423a01ca2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.aYQpZJ
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.05 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=11.05 wait_max_load=11.05 wait_mean_load=11.05 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-a1valea8.3icgqqnv/ci-required/runner-policy/telemetry/gate.w1-1089807 sweeps=1 gaps=0 source_errors=0 unsupported=6 bytes=5524 overhead_cpu_ms=29
```
windows-lane:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.R6hILn head=796ae899a3d8 tree=15ce080761da dir=/var/tmp/gc-fresh-tree.irLY2B modified=0 untracked=0 ignored=7 ignored_names=.bazelrc.local,.gc-no-reap,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.R6hILn
GATE_BASE_RECORD base=7b8fe12c52201372714904511380f9d423a01ca2 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.irLY2B
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.19 run_max_load=20.73 run_mean_load=16.99 run_readings=7 wait_first_load=11.19 wait_max_load=11.19 wait_mean_load=11.19 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gate-ga-a1valea8.3icgqqnv/ci-required/windows-lane/telemetry/gate.w1-1217416 sweeps=239 gaps=0 source_errors=0 unsupported=6 bytes=772854 overhead_cpu_ms=2162
```

Canonical full-chain load:
```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.03 run_max_load=14.30 run_mean_load=10.85 run_readings=38 wait_first_load=12.03 wait_max_load=12.03 wait_mean_load=12.03 wait_readings=1 read_errors=0
```

Ancestry/cascade checks are repeated before publication. Provenance branches are never push targets. No source rebase, force-push, installed-binary deployment or merge is performed.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-a1valea8.c3/evidence
