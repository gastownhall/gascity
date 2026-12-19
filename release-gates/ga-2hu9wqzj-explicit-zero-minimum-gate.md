# Release gate: normalize explicit zero session minimums

**Verdict:** **PASS**

- Deploy: ga-2hu9wqzj; build: ga-yq48qr.1.3; reviewed fixture correction: ga-3qgh92vf; review: ga-59rm4os7.
- Evaluated: 2026-12-11T19:45:32.786278+00:00.
- Deploy mode: remote; base: main; push target: fork (origin dry-run exit 1).
- Reviewed source: `4438a4e985311242e92925a31f2d441cbf919edd` (resolved from the recorded SHA, never a provenance branch tip).
- Pinned base: `f96e0118057220dde080ae993b618faaa2df35b9`; scratch merge: `449a7ff8ef82c5ab37ea191059688a66cdbb33ed`; tested tree: `1f4c3d5dd59d8897d57ddf31677e3a1d6eb15ea1`.
- Gate machinery: gc-management `c2466dea19bda626dd15272748de743f9fb2f7ca`.
- Evidence root: `/var/tmp/ga-2hu9wqzj-gate.5imzuljx`; runtime packet and all retained job logs: `/var/tmp/gc-heavy-gate/runs/ga-2hu9wqzj.c3/evidence`.
- docs/PROJECT_MANIFEST.md is absent. Criteria follow the supplied release protocol, repository AGENTS.md/TESTING.md, Makefile, merged workflows and build/rework exit contracts.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Reviewer PASS present | PASS | ga-59rm4os7 explicitly passes the exact source SHA. No review carryover or reviewer-added commit. |
| 2 | Acceptance criteria met | PASS | Effective minimum replaces pointer-nilness; three owned tests pass by name; explicit zero/negative, positive, maximum and scale-check cases covered. Prior role literal corrected to neutral idle fixture. |
| 3 | Tests pass | PASS | Five fresh remote phases, computed split-strict lane, native floor and required-job closure below. No waiver or failure attribution. |
| 4 | No unresolved HIGH review findings | PASS | Review records no style/security/spec blocker or HIGH finding. Separate repository scanner hold retained. |
| 5 | Final branch clean | PASS | Gated scratch clean after all lanes. Publication guards require the reviewed source plus only this record, normal pre-commit and clean branch before push. |
| 6 | Merge state and build/vet | PASS | Clean merged tree; full remote build/nogo, 1531 targets, exit 0. |
| 7 | Single feature theme | PASS | One pool-signal normalization and its MCP regression, 3 files +37/-7. |

## Acceptance and review integrity

`RequiresPoolWorkDirIsolationCheck` now uses `a.EffectiveMinActiveSessions() > 0`. Unset, zero and negative minimums are not explicit pool signals; a positive minimum, nonempty scale check, namepool and explicit maximum preserve their existing behavior. The workdir table pins six cases and the MCP consumer pins both the positive and explicit-zero cases. Validator startup wiring, SupportsInstanceExpansion and e2e fixtures remain outside this change.

The prior source's newly added role-name fixture was corrected to `idle`; the added-line role-name scan is empty. The correction is one line relative to the previously reviewed predicate fix. The coverage-only ruling is scoped to that behavior-preserving rename: the builder records the old-predicate mutation failing and the restored test passing; the reviewer independently traced the distinction. Those historical results are context, never substituted for this fresh gate. Full acceptance mapping: acceptance-map.txt and source-diff.patch.

Preflight: the exact reviewed source is local-only and GitHub commit/PR lookup returns HTTP422 No commit found; no target PR is recorded. Remote deployment still applies because this rig has GitHub remotes. Ancestry scope accepts this deploy ID and the verified build/rework IDs. No cascade or live stack was found. No source branch is pushed or rewritten.

## Criterion 6 and fast lane

merge_state: clean (origin/main@f96e0118057220dde080ae993b618faaa2df35b9)
gate_base_kind: current-tip
gate_base: f96e0118057220dde080ae993b618faaa2df35b9
merge_validation: merge result built and vetted here; merge authority validates the eventual merged result

C6: `bazel build --config=remote-exec --noremote_local_fallback //...`, exit 0, 1531 targets, 214.451 seconds. Scratch materialization disabled commit hooks; build/nogo ran detached through the prescribed gate-step and isolation wrapper. c6-result.log retains the full command and result.

fast_lane: format, policy and drift PASS in separate fresh views; pinned gate-base, load gate and isolation wrapper. The suite scratch was not mutated.
format_lane: `bazel test --config=remote-exec --noremote_local_fallback //:go_format_test`, exit 0.
policy_lane: `make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'` plus `make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary`, exit 0.
drift_lane: `make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec` then `git diff --exit-code`, exit 0, no drift.
known_red_precheck: known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)
make check-hooks confirms .githooks active; normal pre-commit is required for the gate commit.

## Runtime evidence

test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-2hu9wqzj GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.9ckjgemk --base f96e0118057220dde080ae993b618faaa2df35b9 --bead-json /var/tmp/ga-2hu9wqzj-gate.5imzuljx/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-2hu9wqzj.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-2hu9wqzj.c3/evidence`
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.9ckjgemk/deps.env displaces='bd version 1.3.2 (9b65b9e19)'
test_isolation: prescribed wrapper reports PASS-THROUGH / NOT ISOLATED for this rig; clean detached source checkout, with five gate-control variables inherited. No claim of a scrubbed host environment.
heavy_mode: none (heavy-classify.txt)
waiver_ref: none (Gas City has no waiver path)
failure_attribution: none
fallback_reason: null
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-only owned test)
test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-2hu9wqzj.c3/evidence/remote/logs`
test_counts: {"FAIL": 0, "PASS": 166669, "SKIP": 627}; top-level result lines summed over main/floor logs, repeated jobs counted separately. Strict-lane raw counts are recorded separately below.
diff_tests_executed:
  TestAgentMayHaveSessionSpecificMCPTargets PASS (integration-packages-e5330b8c981927473156.log, unit-5f5a383363926044dfbf.log)
  TestRequiresPoolWorkDirIsolationCheckMinActiveSessions PASS (unit-8d2fd154d503aee2fa60.log)
  TestValidatePoolWorkDirIsolationRejectsUnlimitedMaxActiveSessionsWithSharedWorkDir PASS (unit-8d2fd154d503aee2fa60.log)
GATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name

| Phase | Targets | Fresh remote results | Result |
|---|---:|---:|---|
| unit | 316 | 451 | PASS |
| acceptance | 8 | 25 | PASS |
| integration-packages | 40 | 97 | PASS |
| integration-full | 1 | 17 | PASS |
| integration-latency | 1 | 1 | PASS |
| split-strict | 2 | 30 | PASS |

test_exec_bep: all 621 results remote, attempt1, neither cached flag, valid phase windows and terminal passing wrapper verdicts; no transport failures. Independent official-predicate re-read and 1242 raw log/XML SHA256 checks pass. All normalized reader copies byte-match raw logs after only the runner's framing-byte removal (0x16). Digests/windows and reports: runtime-evidence-audit.json.
farm_test_seconds: 14011.414
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 52.594276428222656, "waited_seconds": 0.001}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
delta_gate: {"applied": false, "base": "f96e0118057220dde080ae993b618faaa2df35b9", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "4438a4e985311242e92925a31f2d441cbf919edd", "merge": "449a7ff8ef82c5ab37ea191059688a66cdbb33ed", "mode": "shadow", "phases": {}, "plan_sha256": "5e7e3b864fc3c77575a8bb443eada88dd0ea6351a7637a9232ed49efd7cf22c8", "prior": null, "reason": "not-gate-pr", "tests": {}}
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1780.36, "ok": true, "owed": true, "reason": "the change touches cmd/gc/mcp_integration_test.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
strict_test_counts: PASS=21048 FAIL=385 SKIP=155; top-level raw result lines, counted separately from the workflow verdict.

The computed split-strict lane ran the workflow's own targets and verdict step. Its raw failures are all entries in unchanged pinned-base known-failure lists: [{"list": "cmd/gc/testdata/split_strict_known_failures.list", "list_blob": "b67e281670f87c3f759c0e257f53a6dea0875c90", "list_unchanged": true, "package": "cmd/gc", "raw_fail_rows": 280, "shards": 24, "target": "//cmd/gc:gc_split_strict_test", "unique_raw_failed_tests": 280, "unknown_failures": []}, {"list": "internal/api/testdata/split_strict_known_failures.list", "list_blob": "569c1ba963514aef039301fda66b007062d85e77", "list_unchanged": true, "package": "internal/api", "raw_fail_rows": 105, "shards": 6, "target": "//internal/api:api_split_strict_test", "unique_raw_failed_tests": 105, "unknown_failures": []}]. The workflow judge reports zero new failures and a passing ratchet; this is the prescribed lane result, not attribution or a waiver. The owned MCP test also passes in this lane; strict-test-evidence.txt reads that result by name. The workdir tests are not compiled into either strict target and pass in the full unit output.

owned_topup: []
floor_topup: {"complete": true, "load": {"read_errors": 0, "run_max_load": 13.51, "run_mean_load": 11.56, "run_readings": 7, "run_start_load": 7.71, "threshold": 15, "wait_first_load": 7.71, "wait_max_load": 7.71, "wait_mean_load": 7.71, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}, "log_dir": "/var/tmp/gc-heavy-gate/runs/ga-2hu9wqzj.c3/evidence/remote/floor-logs", "remote_slot": {"outcome": "released", "released": true}}; all 14 steps exit 0. Includes beadstest, Darwin compile, runner self-tests and every environment-absence top-up. Exact commands and logs: remote/floor-topup.json.
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 92.228, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=8.41 load5=16.13 load15=11.16 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=11 max_load1=18.50 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 11.80 16.09 11.33 17/1184 39584"], "window": {"max_load1": "18.50", "over_threshold": 0, "readings": 11, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
skip_inventory: {"counts_by_reason_class": {"environment-absence": 101, "other": 511}, "top_level_counts_by_reason_class": {"environment-absence": 54, "other": 252}}; full inventory remote/skip-inventory.json.

## Skip integrity

All 883 skip events, including strict/native lanes and subtests, resolve to 331 possible source sites, each UNCHANGED. All 30 shortened-filename ambiguities were checked against every candidate. No unresolved, touched or owned skip. Per-lane counts: {"acceptance": 14, "integration-full": 14, "integration-latency": 0, "integration-packages": 141, "native-floor": 73, "split-strict": 198, "unit": 443}; evidence: all-skip-sites.txt, all-skip-records.json, all-skip-site-summary.json.

No SHARED-HUNKS or HELPER-HUNKS in the test diff. Unchanged environment, provider-capability, platform, storage-topology/fixture, pending-feature and real-process deferral guards explain the skips. Their prerequisites are independent of minimum-session normalization; none selects on min_active_sessions or the changed pool predicate. No skip site occurs in either changed test file. All source-site evidence and printed reasons are retained in all-skip-records.json. All three owned tests and their changed rows actually execute and pass; no skipped result substitutes for acceptance coverage.

## Required CI jobs

ci_required_closure: post-suite `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.9ckjgemk f96e0118057220dde080ae993b618faaa2df35b9 4438a4e985311242e92925a31f2d441cbf919edd fork`; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; six LEAF jobs. Full output: ci-required-final.txt. The shared, packs and credential_provider filters do not match. The release runtime chain still ran full-suite.
ci_required_accounting:
- changes | LOCAL-PASS | post-suite trigger/classification tool exit0; ci-required-final.txt.
- runner-policy | LOCAL-PASS | exact job command/env, EVENT_NAME=pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH empty, GITHUB_OUTPUT file; ci-runner-policy-result.log.
- credential-provider-windows | NOT-TRIGGERED | tool row: needs.changes.outputs.credential_provider == 'true' is false.
- pack-gate | NOT-TRIGGERED | tool row: needs.changes.outputs.packs == 'true' is false.
- windows-lane | LOCAL-PASS | exact whole-module Windows build/test compile, nogo analyzers build/test compile, Darwin build/test compile; ci-windows-lane-result.log.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | complete Windows test-binary closure reaches internal/workdir; GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/workdir, with and without integration tags, both exit0; ci-windows-native-reach-result.log.
windows_reach: credential helper exit0, empty. Separate Windows-native job's conservative import closure includes all allowlist/list-only packages plus the explicit herdr test and reaches pool_isolation.go and pool_isolation_test.go; windows-native-closure-command.json.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

Gate PASS authorizes PR opening. Merge requires CI / required green and the deferred native Windows job successful on this exact head. Existing scanner tracker ga-6cndd10j and its designated fix remain under the mayor/MPR security hold policy. No security waiver, retry or host toolchain change is granted here; a new head requires a fresh gate and clearance.

## Load receipts

Native floor load: {"read_errors": 0, "run_max_load": 13.51, "run_mean_load": 11.56, "run_readings": 7, "run_start_load": 7.71, "threshold": 15, "wait_first_load": 7.71, "wait_max_load": 7.71, "wait_mean_load": 7.71, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}. A bounded wait timeout, if present, is retained as observed.

- C6: `GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc`

- format: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9ckjgemk head=449a7ff8ef82 tree=1f4c3d5dd59d dir=/var/tmp/gc-fresh-tree.8NzwzC modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.9ckjgemk,bazel-out`

- format: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.8NzwzC`

- format: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=540 wait_timed_out=0 run_start_load=14.55 run_max_load=14.59 run_mean_load=13.67 run_readings=3 wait_first_load=25.32 wait_max_load=25.32 wait_mean_load=19.56 wait_readings=19 read_errors=0`

- format: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-2hu9wqzj-gate.5imzuljx/fast/telemetry/gate.w1-364522 sweeps=92 gaps=0 source_errors=0 unsupported=6 bytes=308720 overhead_cpu_ms=656`

- policy: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9ckjgemk head=449a7ff8ef82 tree=1f4c3d5dd59d dir=/var/tmp/gc-fresh-tree.lfxYpZ modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.9ckjgemk,bazel-out`

- policy: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.lfxYpZ`

- policy: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.89 run_max_load=15.10 run_mean_load=14.78 run_readings=2 wait_first_load=12.89 wait_max_load=12.89 wait_mean_load=12.89 wait_readings=1 read_errors=0`

- policy: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-2hu9wqzj-gate.5imzuljx/fast/telemetry/gate.w1-1177017 sweeps=61 gaps=0 source_errors=0 unsupported=6 bytes=212771 overhead_cpu_ms=521`

- drift: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9ckjgemk head=449a7ff8ef82 tree=1f4c3d5dd59d dir=/var/tmp/gc-fresh-tree.CaP1AW modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.9ckjgemk,bazel-out`

- drift: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.CaP1AW`

- drift: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.42 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.42 wait_max_load=14.42 wait_mean_load=14.42 wait_readings=1 read_errors=0`

- drift: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-2hu9wqzj-gate.5imzuljx/fast/telemetry/gate.w1-1240257 sweeps=15 gaps=0 source_errors=0 unsupported=6 bytes=51721 overhead_cpu_ms=150`

- runner-policy: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9ckjgemk head=449a7ff8ef82 tree=1f4c3d5dd59d dir=/var/tmp/gc-fresh-tree.6TtO1f modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.9ckjgemk,bazel-out`

- runner-policy: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.6TtO1f`

- runner-policy: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.16 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.16 wait_max_load=13.16 wait_mean_load=13.16 wait_readings=1 read_errors=0`

- runner-policy: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-2hu9wqzj-gate.5imzuljx/ci-runner-policy/telemetry/gate.w1-2714578 sweeps=1 gaps=0 source_errors=0 unsupported=6 bytes=5510 overhead_cpu_ms=28`

- windows-lane: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9ckjgemk head=449a7ff8ef82 tree=1f4c3d5dd59d dir=/var/tmp/gc-fresh-tree.dkz72D modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.9ckjgemk,bazel-out`

- windows-lane: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.dkz72D`

- windows-lane: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.65 run_max_load=19.90 run_mean_load=16.13 run_readings=7 wait_first_load=12.65 wait_max_load=12.65 wait_mean_load=12.65 wait_readings=1 read_errors=0`

- windows-lane: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-2hu9wqzj-gate.5imzuljx/ci-windows-lane/telemetry/gate.w1-2745790 sweeps=231 gaps=0 source_errors=0 unsupported=6 bytes=740600 overhead_cpu_ms=1933`

- windows-native-reach: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.9ckjgemk head=449a7ff8ef82 tree=1f4c3d5dd59d dir=/var/tmp/gc-fresh-tree.4zZHhe modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.9ckjgemk,bazel-out`

- windows-native-reach: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.4zZHhe`

- windows-native-reach: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=180 wait_timed_out=0 run_start_load=14.23 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=19.18 wait_max_load=19.18 wait_mean_load=16.71 wait_readings=7 read_errors=0`

- windows-native-reach: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-2hu9wqzj-gate.5imzuljx/ci-windows-native-reach/telemetry/gate.w1-3017129 sweeps=10 gaps=0 source_errors=0 unsupported=6 bytes=30156 overhead_cpu_ms=76`

- C3 wrapper: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.51 run_max_load=16.61 run_mean_load=10.08 run_readings=48 wait_first_load=14.51 wait_max_load=14.51 wait_mean_load=14.51 wait_readings=1 read_errors=0`

- C3 wrapper: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-heavy-gate/runs/ga-2hu9wqzj.c3/telemetry/gate.w1-1298740 sweeps=1453 gaps=0 source_errors=0 unsupported=6 bytes=4973233 overhead_cpu_ms=10042`

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-2hu9wqzj.c3/evidence
