**Verdict:** **PASS**

# Integration supervisor pre-sweep release gate

Bead: ga-2unuloyu; build: ga-fpzoag; review: ga-39pxu3tv.
Evaluated: 2026-12-25T13:28:48.647608+00:00
deploy_mode: remote
reviewed_commit: 0cbe84fc763624fc8fe82e3a134f06ab9d0bf473
deploy_branch: deploy/ga-2unuloyu-gate
gate_base: f085dde4f1566882939c1f4c39781dfa275302c4
gate_head: 0cbe84fc763624fc8fe82e3a134f06ab9d0bf473
merge_validation_commit: 3938c910a533ff1a58ec7cab4c0078932f175d1a
gate_base_kind: current-tip
merge_state: clean (origin/main@f085dde4f1566882939c1f4c39781dfa275302c4)
merge_validation: the clean combined tree was built with nogo and tested; merge-time validation belongs to MPR.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-39pxu3tv is closed pass and binds 0cbe84fc763624fc8fe82e3a134f06ab9d0bf473; no carryover or reviewer-added tests. |
| 2 | Acceptance | PASS — the new table checks one supervisor sweep for both providers and tmux cleanup only for the tmux provider. Gating the supervisor call to subprocess would make its tmux case fail. Both leaves passed by name; the existing owner-PID kill-set regressions passed. The new body injects counters and starts or kills no processes. |
| 3 | Tests and CI accounts | PASS — full canonical suite, 169706 PASS / 0 FAIL / 626 SKIP; owned test verified, SKIPs justified below, all six CI leaves accounted. |
| 4 | Review findings | PASS — no unresolved HIGH/security findings in the passed review. |
| 5 | Clean branch | PASS — the source checkout was clean before adding this record. Final cleanliness is checked before publication. |
| 6 | Merge and build | PASS — clean canonical merge; bazel build --config=remote-exec --noremote_local_fallback //... exited 0 for 1,532 targets, nogo included. /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/c6-result.txt |
| 7 | Single theme | PASS — only test/integration/integration_test.go, +46/-8, two reviewed build commits. Stack-aware ancestry guard passed with this bead and ga-fpzoag; no stack/cascade/ID-free claim. |

## Test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"PASS":169706,"FAIL":0,"SKIP":626}
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/remote/logs
evidence_dir: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence
execution_record: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/execution.json
compact_record: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/c3-compact.json
test_exec_bep: {"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
admission: {"class":"remote","floor_gib":25.0,"free_gib":426.2535514831543,"waited_seconds":0.001,"cap":2}
fallback_reason: none
farm_test_seconds: 13694.829
owned_topup: []
heavy_mode: none
delta_gate: shadow only; full suite executed; no narrowed result credited.
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
waiver_ref: none
failure_attribution: none (no failed tests)
attribution_evidence: n/a

The canonical runner was gate-criterion3.sh on the recorded merge and base. Its actual phase flags follow:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

The phase targets were make -k check; both acceptance targets; //test:integration_packages with integration tags; full //test/integration:integration_test with integration tags and latency tests excluded; then only those latency tests under the farm-load probe. All five phases forced fresh test results and no local fallback.

diff_tests_executed:
  TestIntegrationPreSweepRunsSupervisorSweepForBothProviders PASS (integration-full-d41f611925a4b41fb744.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name

Additional named PASS: TestIntegrationPreSweepRunsSupervisorSweepForBothProviders/tmux_provider, TestIntegrationPreSweepRunsSupervisorSweepForBothProviders/subprocess_provider, TestSubprocessTestKillSetIncludesRootsDescendantsAndLeaves, TestSubprocessTestKillSetSparesLiveForeignIntegrationRun.

latency_leg: {"complete":true,"verdict":"measured","rc":0,"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}}}
floor_topup: complete=true; all 14 steps exit 0; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/remote/floor-topup.json
floor_load: {"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":48.28,"run_max_load":70.62,"run_mean_load":61.31,"run_readings":14,"wait_first_load":18.29,"wait_max_load":48.28,"wait_mean_load":28.03,"wait_readings":21,"read_errors":0}

## SKIP justification

skip_justification: unchanged sites and unrelated package inputs; the 14 shared-package skips reproduce at the pinned base; no owned SKIP is excused.
skip_inventory: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/remote/skip-inventory.json; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/floor-skip-inventory.json
The 610 remote SKIP events resolve to 318 printed sites; the floor has 74 SKIP events including children at 47 sites. Every site is UNCHANGED, line_in_hunk=no. Ambiguous conformance.go names were bound by positive runtimetest imports and fencedStart callers; its t.Helper skip site was checked separately. These are platform/capability/opt-in, optional-provider and store-topology conditions, never owned-test passes.
The only changed input is a _test.go file: sibling test binaries do not compile it. The changed helper is test-only. Within its own integration binary, all three shared hunks are accounted: TestMain retains the same provider guard and call order; the extracted helper performs the same tmux-conditional cleanup and unconditional supervisor cleanup. Neither changes the flags, capabilities or inputs used by the 14 skipped tests. Their exact reasons were measured independently at the pinned base.

skip_site_proof: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/remote-skip-sites.txt; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/floor-skip-sites.txt; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/conformance-skip-helper-site.txt
skip_base_proof: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/base-skips/output.txt; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/base-skips/comparison.txt
```text
COMPARE pre-existing   TestStartDrift_SystemdManaged_RestartsToNewBuildID  head=start_drift_test.go:123  the base run SKIPs it for the same reason  reason="XDG_RUNTIME_DIR not set; user systemd not addressable"
COMPARE pre-existing   TestDoltPersistence_CloseStatusSurvivesSubsequentBdWrite  head=dolt_persistence_test.go:449  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestDoltPersistence_HandoffRoutingMetadataSurvivesSubsequentBdWrite  head=dolt_persistence_test.go:636  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestDoltPersistence_AssigneeAndInProgressSurviveSubsequentBdWrite  head=dolt_persistence_test.go:536  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestHumaBinary_CityUnregisterAsync  head=huma_binary_test.go:508  the base run SKIPs it for the same reason  reason="flaky on CI under load — 5s supervisor shutdown budget races with in-flight mayor-session…"
COMPARE pre-existing   TestDoltPersistence_SessionAwakeMetadataSurvivesSubsequentBdWrite  head=dolt_persistence_test.go:585  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestDoltPersistence_SequentialMetadataWritesAccumulateInDolt  head=dolt_persistence_test.go:722  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestDoltPersistence_InProgressStatusSurvivesSubsequentBdWrite  head=dolt_persistence_test.go:679  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestDoltPersistence_MetadataSurvivesSubsequentBdWrites  head=dolt_persistence_test.go:490  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestStartDrift_PermissionDenied_DescriptiveError  head=start_drift_test.go:275  the base run SKIPs it for the same reason  reason="permission-denied scenario requires root to drop to a secondary uid"
COMPARE pre-existing   TestDoltPersistence_CrossBeadMetadataWritesPersistInDolt  head=dolt_persistence_test.go:766  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE pre-existing   TestBdStoreConformance  head=bdstore_test.go:44  the base run SKIPs it for the same reason  reason="BdStore fails ParentIDNamesARowThisStoreDoesNotHave: bd refuses an unresolvable --parent …"
COMPARE pre-existing   TestReadProcessSnapshotFallsBackToPSAndFindsRealProcesses  head=integration_test.go:3025  the base run SKIPs it for the same reason  reason="host has /proc; this test targets the no-/proc (macOS) fallback path"
COMPARE pre-existing   TestDoltPersistence_ConcurrentMetadataWriteBurstTimingVisibility  head=dolt_persistence_test.go:818  the base run SKIPs it for the same reason  reason="GC_INTEGRATION_BD_PERSISTENCE!=1; requires bd >= gastownhall/beads@1cf8337"
COMPARE-SUMMARY head_skips=14 judged=14 pre-existing=14 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

## Fast lanes

format_lane: PASS; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/fast-format-result.txt
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-2unuloyu.M9ezluHq head=3938c910a533 tree=9929f456b651 dir=/var/tmp/gc-fresh-tree.r4tmSs modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-2unuloyu.M9ezluHq,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=f085dde4f1566882939c1f4c39781dfa275302c4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.r4tmSs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.51 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.51 wait_max_load=12.51 wait_mean_load=12.51 wait_readings=1 read_errors=0
```

guards_lane: PASS; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/fast-guards-result.txt
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-2unuloyu.M9ezluHq head=3938c910a533 tree=9929f456b651 dir=/var/tmp/gc-fresh-tree.kZp1gV modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-2unuloyu.M9ezluHq,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=f085dde4f1566882939c1f4c39781dfa275302c4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.kZp1gV
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.00 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.00 wait_max_load=12.00 wait_mean_load=12.00 wait_readings=1 read_errors=0
```

policy_lane: PASS; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/fast-policy-result.txt
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-2unuloyu.M9ezluHq head=3938c910a533 tree=9929f456b651 dir=/var/tmp/gc-fresh-tree.B7S2S5 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-2unuloyu.M9ezluHq,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=f085dde4f1566882939c1f4c39781dfa275302c4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.B7S2S5
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.28 run_max_load=12.14 run_mean_load=12.14 run_readings=1 wait_first_load=11.28 wait_max_load=11.28 wait_mean_load=11.28 wait_readings=1 read_errors=0
```

drift_lane: PASS; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/fast-drift-result.txt
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-2unuloyu.M9ezluHq head=3938c910a533 tree=9929f456b651 dir=/var/tmp/gc-fresh-tree.yvJkR2 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-2unuloyu.M9ezluHq,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=f085dde4f1566882939c1f4c39781dfa275302c4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.yvJkR2
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.71 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=11.71 wait_max_load=11.71 wait_mean_load=11.71 wait_readings=1 read_errors=0
```

policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; full nogo, 1,532 targets, exit 0. The lane uses Bazel nogo, not the host golangci-lint binary.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback" then git diff --exit-code; exit 0.
policy_attribution: none
known_red_precheck: proceed; check-routed-test-rows passes on this merge, stale tracker ga-1ptv4jey.

## Required CI jobs

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-2unuloyu.M9ezluHq f085dde4f1566882939c1f4c39781dfa275302c4 0cbe84fc763624fc8fe82e3a134f06ab9d0bf473 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.
closure_proof: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.ci-required-r2-20261225/closure.txt

ci_required_accounting: one status per leaf follows.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained file> python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.ci-required-r2-20261225/proof/runner-policy/output.txt |
| changes | LOCAL-PASS | Pinned closure tool/classifier exit 0; suite_mode filtered; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.ci-required-r2-20261225/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential_provider filter did not match, per tool row. |
| pack-gate | NOT-TRIGGERED | packs filter did not match, per tool row. |
| windows-lane | LOCAL-PASS | The four own compile commands below; exit 0; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.ci-required-r2-20261225/proof/windows-lane/output.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025; own Windows-tagged closure 98 dirs, no changed-input reach; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/windows-native-reach.json |

```bash
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' 'CI step: Build every package for Windows [working-directory=.]'
(
  cd .
GOOS=windows go build ./...
)
printf '%s\n' 'CI step: Compile every package'"'"'s tests for Windows [working-directory=.]'
(
  cd .
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
)
printf '%s\n' 'CI step: Build the nogo analyzers and their tests for Windows [working-directory=tools/nogo]'
(
  cd tools/nogo
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
)
printf '%s\n' 'CI step: Build every package and its tests for macOS [working-directory=.]'
(
  cd .
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
)
```

windows_reach: credential-provider-windows none (helper empty, exit 0); windows-lane-test none (separate native-job closure, exit 0).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

This PASS authorizes opening the PR. MPR must require CI / required and the deferred native Windows job to succeed on the exact PR head before merging.

The older unpublished gate commits remain preserved under deploy/ga-2unuloyu-gate-unpublished-20261212 per mayor mail gcg-44929025. This record uses entirely fresh evidence; the new branch is the standard isolated deploy branch with one qualified gate-record commit.

## Criterion-3 envelope load

LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.31 run_max_load=75.07 run_mean_load=29.31 run_readings=72 wait_first_load=10.31 wait_max_load=10.31 wait_mean_load=10.31 wait_readings=1 read_errors=0
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 10.31
run_max_load: 75.07
run_mean_load: 29.31
run_readings: 72

The envelope includes remote work. The native floor has its separate load receipt above.

criteria_source: /home/jaword/projects/gc-management/packs/actual/all/template-fragments/release-gate-criteria.md.tmpl; docs/PROJECT_MANIFEST.md is absent; repository conventions and the merged CI workflow were read.

## Retained evidence details

diff_owned_evidence: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/diff-owned-explain.txt
not_owned_skip_evidence: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/not-owned-skip-accounting.json; one entry per SKIP with printed reason, official site verdict, shared-hunk reach and clause-3 comparison.
external_lane: n/a (the deploy bead names none of the gc.external_lane_* keys)
test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.ga-2unuloyu.M9ezluHq/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'

Canonical compact execution record:
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/remote","gate_base":"f085dde4f1566882939c1f4c39781dfa275302c4","gate_head":"0cbe84fc763624fc8fe82e3a134f06ab9d0bf473","admission":{"class":"remote","floor_gib":25.0,"free_gib":426.2535514831543,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"f085dde4f1566882939c1f4c39781dfa275302c4","head":"0cbe84fc763624fc8fe82e3a134f06ab9d0bf473","merge":"3938c910a533ff1a58ec7cab4c0078932f175d1a","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"d1dc265ac549e24567ba60debfa43b2c949a7aeecf80375806dec77da8c2c7ca"},"test_exec_bep":{"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13694.829,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":69.092,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=74.68 load5=83.75 load15=43.96 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=30s load1=45.33 load5=75.76 load15=42.57 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=45.33 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 33.32 70.43 41.68 5/890 40540"],"window":{"readings":5,"max_load1":"45.33","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":45144}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":48.28,"run_max_load":70.62,"run_mean_load":61.31,"run_readings":14,"wait_first_load":18.29,"wait_max_load":48.28,"wait_mean_load":28.03,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":507,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":610,"bytes":224009}}},"test_cmd":{"elided_array":{"items":5,"bytes":2114}},"test_counts":{"PASS":169706,"FAIL":0,"SKIP":626},"diff_tests_executed":"diff_tests_executed:\n  TestIntegrationPreSweepRunsSupervisorSweepForBothProviders PASS (integration-full-d41f611925a4b41fb744.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

Full execution.json retained: 6213 lines; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence/execution.json; SHA256 decdd5f94b9037accf3318725c308dd13db337070439e0f8064414e62107ce02.
Full diff ownership retained: 39 lines; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/diff-owned-explain.txt; SHA256 9970b0b08cc8d06ca52c7fea76dff53821b69dd06e128140aedeb7339a01283e.
Full not-owned SKIP accounting retained: 7582 lines; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/not-owned-skip-accounting.json; SHA256 debd73db465a7904a3cbd596cd3cb94a0b79a32620d822f76ad7d164626a93b2.
Full SKIP base comparison retained: 15 lines; /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/proof/r2/base-skips/comparison.txt; SHA256 40c5e9b73489116e4f005046306ab1b7215b56a99c4024268c377f6a84ca3197.

ci_windows_lane_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=62.78 run_max_load=102.11 run_mean_load=89.46 run_readings=15 wait_first_load=107.94 wait_max_load=111.90 wait_mean_load=84.33 wait_readings=61 read_errors=0
runner_policy_exit_receipt: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.ci-required-r2-20261225/proof/runner-policy/execution.txt (runner_policy_exit=0); outputs: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.ci-required-r2-20261225/proof/runner-policy/outputs.txt.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-2unuloyu.c3-r2-20261225/evidence
