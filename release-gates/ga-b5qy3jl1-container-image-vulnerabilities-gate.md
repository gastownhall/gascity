**Verdict:** **PASS**

# Container image security gate — ga-b5qy3jl1
Date: 2026-12-18T13:08:36.001109+00:00
Reviewed source: `e4e040a9bf5074a4924688f81ff29c01d6310ccf`; reviewer PASS: ga-3iyfz8iz; build: ga-5lwiy3eh.
gate_base: f7d3eeb6033b996eb5e732b4825dea17c234f17f
gate_merge: 8db36d2d7a4edb4efdaac4d392f320217fcc221b; tree: 8a9c2137c2948324a270712000d2363b0ee6612c
merge_state: clean (origin/main@f7d3eeb6033b996eb5e732b4825dea17c234f17f)
gate_base_kind: current-tip
merge_validation: canonical merged result built and tested; no rebase.
Evidence root: `/var/tmp/gc-gate-ga-b5qy3jl1.WEGzx7ZM`; C3: `/var/tmp/gc-heavy-gate/runs/ga-b5qy3jl1.c3/evidence`.

| # | Verdict | Evidence |
|---|---|---|
| 1 | PASS | Reviewer PASS binds to the resolved source above; no carryover or reviewer-added test. |
| 2 | PASS | Patched shadow packages in base/mail images; released kubectl v1.38.0; two kubectl-only proposals expire 2027-01-18; three expired entries removed. All six acceptance test names PASS; four rebuilt images scan green. Proposals remain subject to owner review. |
| 3 | PASS | Complete fresh remote gate, all three diff-owned tests PASS. Raw one unrelated cleanup failure attributed under 3a below; counts and runner exit remain unchanged. |
| 4 | PASS | Reviewer security findings: zero blocker/major/HIGH findings; minor wording findings retained in handoff. |
| 5 | PASS | Prepared deploy checkout clean; ten inherited untracked gate drafts hash-verified and preserved outside checkout. Only this record is committed for publication. |
| 6 | PASS | bazel build --config=remote-exec --noremote_local_fallback //... on canonical merge: 1531 targets, 29029 actions, rc0, 68.697s; nogo included. |
| 7 | PASS | One feature: container image vulnerability remediation; five source files, no unrelated theme or internal-doc contamination. |

## Full-scope test evidence
test_cmd: gate-criterion3.sh via gate-detached-run.sh; unit make check, acceptance, integration-packages, integration-full, separate integration-latency, then native floor. Exact phase commands:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-b5qy3jl1.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-b5qy3jl1.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-b5qy3jl1.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-b5qy3jl1.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-b5qy3jl1.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-b5qy3jl1.c3/evidence/remote/logs
test_counts: {"FAIL": 1, "PASS": 167593, "SKIP": 630}
Counts are top-level per-job results over 608 retained logs; repeated tests count once per job.
waiver_ref: none
heavy_mode: none
ci_lane_run: n/a (no CI-config change); mayor-ordered draft supplies the real image scan and CI accounts.
platform_lane_log: n/a (no Windows-only diff-owned test)
fallback_reason: none
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 48.457252502441406, "waited_seconds": 0.001}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
farm_test_seconds: 13923.101
test_exec_bep: all 594 results remote, zero cached/local/retried, attempt 1 and phase-window checks pass; phase results unit452, acceptance26, integration-packages98, integration-full17, latency1.
split_strict: not owed; no storage-path glob touched; plan ok=true.
delta_gate: shadow, full scope, not applied.
owned_topup: []
floor_topup: complete; 14/14 steps rc0; remote slot returned before floor.
latency_leg: measured; both budget tests PASS on attempt1, probe clear; farm hold40s, max window load1=44.60 at threshold50.
skip_inventory: 614 remote rows (511 other,103 environment-absence); native top-ups retained. No scripts-package SKIP and no diff-owned SKIP. Remaining skips are unchanged platform/tier/fixture opt-ins outside the changed package; complete inventory and reasons retained, never counted as PASS.
```text
diff_tests_executed:
  TestAgentBaseImageUpgradesPatchedOSPackages PASS (unit-9f907e0fea7ca680f21c.log)
  TestMCPMailImageUpgradesPatchedOSPackages PASS (unit-81d8a9af827e251f6b12.log)
  TestTrivyIgnoreDropsStdlibWaiversForRebuiltTools PASS (unit-81d8a9af827e251f6b12.log)
GATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name
```
load_threshold: 15
load_waited_seconds: 270
load_wait_timed_out: 0
run_start_load: 14.91
run_max_load: 16.06
run_mean_load: 15.44
run_readings: 7

## Failure attribution — raw failure retained
failure_attribution: TestWaitForIdleBusyPaneTimesOut -> ga-5qf1nwq2; //internal/runtime/exec:exec_test, unit phase.
Symptom: Go TempDir RemoveAll cleanup says directory not empty; no body assertion failure printed. Root cause remains unknown.
Clause1: idle_test.go:266 UNCHANGED; line_in_hunk=no, func_touched=no, shared_hunks_in_file=0.
Clause2: no matching open/closed tracker; created during this discovering run under gm-sf3238, because clauses1/4 are clear and clause3(a) landed. Not claimed to predate the run.
Clause3(a): computed failing test-binary import closures for unit/integration; no changed non-test input belongs to either closure. Full proof: exec-cleanup-attribution-proof.json.
Clause4: no path overlap. No census bump, new test target or new test file. No test retry or operator waiver.
Raw runner: exit80, criterion3_valid=false, criterion3_valid_if_attributed=true. Every other phase and native step passed; exactly one pending row, attributed here. Raw execution.json was not edited.

## Fast lane — serial fresh views before the suite
format_lane: run-pinned-lint.sh -- make fmt-check; PASS; golangci-lint pin=2.14.0 resolved=2.14.0 mismatch=false.
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; required shell guards and check-hooks; PASS.
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code; PASS.
complexity_lane: pinned make complexity-diff; complexity: no threshold changes; PASS.
known_red_precheck: proceed, nothing-known-red; check-routed-test-rows green.
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.KvtP7VnM head=8db36d2d7a4e tree=8a9c2137c294 dir=/var/tmp/gc-fresh-tree.ZLJd1j modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.KvtP7VnM,bazel-out,bazel-testlogs
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.KvtP7VnM head=8db36d2d7a4e tree=8a9c2137c294 dir=/var/tmp/gc-fresh-tree.7VAdtM modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.KvtP7VnM,bazel-out
GATE_BASE_RECORD base=f7d3eeb6033b996eb5e732b4825dea17c234f17f knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.7VAdtM
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.KvtP7VnM head=8db36d2d7a4e tree=8a9c2137c294 dir=/var/tmp/gc-fresh-tree.ilZBA3 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.KvtP7VnM,bazel-out
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.KvtP7VnM head=8db36d2d7a4e tree=8a9c2137c294 dir=/var/tmp/gc-fresh-tree.6VrQCL modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.KvtP7VnM,bazel-out
```

## Acceptance and required CI
Image scan: https://github.com/gastownhall/gascity/actions/runs/50294350690/job/155132345768; Trivy0.70.0, CI HIGH/CRITICAL/ignore-unfixed flags and .trivyignore.yaml.
Explicit PASS for gc-agent-base, gc-agent, gc-controller and gc-mcp-mail. Its fetched synthetic merge object/tree matches the canonical C6 tree.
AC5 supplemental named PASS: TestKubectlPinClearsCVE202639821, TestTrivyIgnoreKubectlWaiversNameThePinnedRelease, TestTrivyIgnoreKubectlWaiversStayScopedAndTimeBoxed.
The PR body names CVE-2026-97044/CVE-2026-97047 as kubectl-only owner-review proposals, expiry2027-01-18; removes rather than extends CVE-2026-78669/CVE-2026-56851/CVE-2026-78661.
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.KvtP7VnM f7d3eeb6033b996eb5e732b4825dea17c234f17f e4e040a9bf5074a4924688f81ff29c01d6310ccf fork; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.
ci_required_accounting:
- runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/50294350926/job/155132160654
- changes | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/50294350926/job/155132348246
- windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/50294350926/job/155132348340
- windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/50294350926/job/155132348357
- credential-provider-windows | NOT-TRIGGERED | https://github.com/gastownhall/gascity/actions/runs/50294350926/job/155132532305
- pack-gate | NOT-TRIGGERED | https://github.com/gastownhall/gascity/actions/runs/50294350926/job/155132532781
Both NOT-TRIGGERED rows match the closure tool path filters and the actual skipped CI jobs.
windows_reach: credential-provider-windows=none; windows-lane-test=none (both lists, launch-shell case and selector closure independently computed).
deferred_to_pr_ci: none
not_covered: none

## Retained evidence and publication conditions
Raw execution SHA256: 2c992ef29cf6d128cece0330f1c530b3c6b447e5a02ac9f5558eb1d117472fe5; 1188 retained log/XML hashes checked, zero mismatches.
Image log SHA256: ccb1af6640766d88c73c037439250cc10856eda256f32f858f539b4df2cc7ad5; raw log and four explicit PASS lines retained.
Pointers: /var/tmp/gc-gate-ga-b5qy3jl1.WEGzx7ZM/terminal-audit.json, final-by-name.txt, acceptance-named-results.json, fast-results.json, ci-required-source-accounting.json, container-image-scan-source-proof.json.
This PASS validates the candidate and authorizes publication. The existing PR remains DRAFT until the final publication head has its own green four-image scan; then ready/clearance and head-pinned MPR handoff. New-head scan receipts are additive bead evidence, avoiding another report-only commit. No merge authority is exercised.
