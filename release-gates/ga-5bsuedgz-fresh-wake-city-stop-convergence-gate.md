# Release gate: fresh-wake recovery after city stop

**Verdict:** **PASS**

Evaluated 2026-12-21T02:28:03.293407+00:00. Deploy bead ga-5bsuedgz; build ga-qdfjaw; review ga-6lyivt1i.
Reviewed commit: 0d5aceafc64d5ddedc5d19faa74d5b4b82afccf9. Source branch builder/ga-qdfjaw is provenance only.
gate_base: 0771c5fe6356adaa278a3796cce69950b939ced8
gate_head: 0d5aceafc64d5ddedc5d19faa74d5b4b82afccf9
validation_merge_head: 85199d70475ff1c3b050a9313b18876cd1ad0b37
validation_tree: d850c0af2eb7e0b8a94be1fe9d5dccbed3a2f700
DEPLOY_MODE: remote; BASE_REF: origin/main; PUSH_REMOTE: fork
merge_state: clean (origin/main@0771c5fe6356adaa278a3796cce69950b939ced8)
gate_base_kind: current-tip
merge_validation: the clean merge result was built, vetted through nogo, and tested. MPR owns the eventual merge.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — ga-6lyivt1i records PASS on exactly 0d5aceafc64d5ddedc5d19faa74d5b4b82afccf9; no carryover or reviewer-added commit. |
| 2 | Acceptance criteria met | PASS — the named test proves distinct replacement creation, work retention inside the grace period, release and stale-session closure past it, then stable ownership by the replacement. Fake time avoids a real two-minute wait. |
| 3 | Tests pass | PASS — full fresh canonical chain, split-strict and 14/14 local checks; 167930 PASS, 0 FAIL, 630 SKIP. The one owned test passed by name. All skips are justified below; required-job accounting is complete. |
| 4 | No high-severity findings open | PASS — the review records no blocking style or security finding and no HIGH finding. Its informational observations remain informational. |
| 5 | Clean branch | PASS — validation tree and source checkout are clean; the only publication addition is this gate record, committed before the final clean-status check. |
| 6 | Merge state and build/vet | PASS — strict remote `bazel build --config=remote-exec --noremote_local_fallback //...` built 1,531 targets in 191.031 s, including nogo/vet, on the pinned clean merge. |
| 7 | Single feature theme | PASS — one convergence test and its BUILD entry, one commit and two files, +207/-0. No unrelated feature or internal-prompt content. |

Acceptance evidence: `cmd/gc/pool_fresh_wake_city_stop_convergence_test.go` lines 115–143 checks replacement identity and retained work; 145–171 checks the grace window and repair; 173–187 checks the final fixed point. The unit result is PASS in 0.00 s. The same test also passed in integration-packages.
The reviewed and merged trees contain no docs/PROJECT_MANIFEST.md. Criteria come from the bead exit contract, supplied release-gate protocol, AGENTS.md, TESTING.md, Makefile and the pinned CI workflows.

## Test evidence

test_cmd_scope: full-suite
test_counts: PASS=167930 FAIL=0 SKIP=630
Counts are terminal top-level result lines, summed per job, not unique test names; subtests are not counted.
diff_tests_executed: TestFreshWakePool_CityStopAsleepSessionConvergesToLiveOwner PASS in unit and integration-packages.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/evidence-2/remote/logs
test_exec_mode: remote-exec
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 52.72573471069336, "waited_seconds": 0.001}
farm_test_seconds: 15304.211
heavy_mode: none; coverage_check: n/a (ordinary full-suite chain).
owned_topup: []
floor_topup: complete, 14/14 steps exit 0; {"read_errors": 0, "run_max_load": 10.2, "run_mean_load": 8.99, "run_readings": 6, "run_start_load": 7.59, "threshold": 15, "wait_first_load": 7.59, "wait_max_load": 7.59, "wait_mean_load": 7.59, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
latency_leg: both budget tests PASS in the first clear-probe attempt; wait 10 s, six window readings, max load1 48.95, zero over threshold 50.
split_strict: required, PASS; 30 fresh remote shards across both targets, attempt 1, no cached result or evidence error.
skip_inventory: full farm/native inventories and source-site proof retained below.
failure_attribution: n/a — zero test failures in the completed run.
waiver_ref: none
platform_lane_log: n/a — no Windows-tagged owned test.
ci_lane_run: n/a — no CI-config change.
uncovered_criteria: none; descoped_criteria: none; post_merge_criteria: none.

Canonical launch (exit 0):

```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3 --key d850c0af2eb7e0b8a94be1fe9d5dccbed3a2f700 -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-5bsuedgz GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-5bsuedgz.rrdBTx --base 0771c5fe6356adaa278a3796cce69950b939ced8 --bead-json /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/bead-attempt2.json --owned /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/evidence-2
```

Actual phase commands/flags:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/evidence-2/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/evidence-2/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/evidence-2/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/evidence-2/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/evidence-2/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

## Fast lane and environment

fast_lane: PASS before any suite or runtime setup. Each lane used its own fresh view and gate-base.sh run pinned to 0771c5fe6356adaa278a3796cce69950b939ced8.
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback", followed by the four make check guards and make check-hooks; exit 0. Lint is nogo; no golangci binary is invoked.
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test; exit 0.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback", then git diff --exit-code; exit 0.
known_red_precheck: proceed, nothing-known-red. check-routed-test-rows is green; tracker ga-1ptv4jey was reported stale, not used as a waiver.
ICU74 verdict OK; wrapped rootless-podman ping OK; remote disk floor 25 GiB passed at 52.7 GiB free.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 7.59
run_max_load: 10.2
run_mean_load: 8.99
run_readings: 6

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-5bsuedgz.rrdBTx head=85199d70475f tree=d850c0af2eb7 dir=/var/tmp/gc-fresh-tree.7yNAM9 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-5bsuedgz.rrdBTx,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=0771c5fe6356adaa278a3796cce69950b939ced8 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.7yNAM9
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.94 run_max_load=14.98 run_mean_load=14.94 run_readings=2 wait_first_load=12.94 wait_max_load=12.94 wait_mean_load=12.94 wait_readings=1 read_errors=0
```

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-5bsuedgz.rrdBTx head=85199d70475f tree=d850c0af2eb7 dir=/var/tmp/gc-fresh-tree.pg7oFM modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-5bsuedgz.rrdBTx,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=0771c5fe6356adaa278a3796cce69950b939ced8 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.pg7oFM
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.88 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.88 wait_max_load=14.88 wait_mean_load=14.88 wait_readings=1 read_errors=0
```

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-5bsuedgz.rrdBTx head=85199d70475f tree=d850c0af2eb7 dir=/var/tmp/gc-fresh-tree.Rwcogx modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-5bsuedgz.rrdBTx,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=0771c5fe6356adaa278a3796cce69950b939ced8 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.Rwcogx
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.87 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.87 wait_max_load=14.87 wait_mean_load=14.87 wait_readings=1 read_errors=0
```

## Required-job accounting

ci_required_closure: python3 packs/actual/deployer/scripts/ci_required_triggers.py <validation-tree> 0771c5fe6356adaa278a3796cce69950b939ced8 0d5aceafc64d5ddedc5d19faa74d5b4b82afccf9 fork; exit 0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.
ci_required_accounting:
| LEAF job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> runner_policy.py command; exit 0. Actual outputs identify Ubuntu 24.04 Linux runners and blacksmith-4vcpu-windows-2025. |
| changes | LOCAL-PASS | ci_required_triggers.py exit 0; its path-filter and suite-mode output follows. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: needs.changes.outputs.credential_provider == true; filter no match. |
| pack-gate | NOT-TRIGGERED | Tool row: needs.changes.outputs.packs == true; filter no match. |
| windows-lane | LOCAL-PASS | Every own run command, including Windows builds and test compilation, nogo analyzer Windows compilation, and Darwin build/test compilation; exit 0. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual runner is Windows. Its own dependency closure has no changed input; targeted Windows vets are not required or claimed. |
windows_reach: none (credential helper and independently computed native-Windows closure).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

```text
diff 0771c5fe6356adaa278a3796cce69950b939ced8...0d5aceafc64d5ddedc5d19faa74d5b4b82afccf9: 2 changed files
  filter packs                no match
  filter credential_provider  no match
  filter shared               no match
suite_mode: filtered  (shared filter did not match)

ci-required needs 7 jobs; transitive closure 7 jobs
job key                                  kind       runs-on                    trigger
runner-policy                            LEAF       linux                      EVERY-PR
changes                                  LEAF       linux                      EVERY-PR
check                                    AGGREGATOR linux                      EVERY-PR
  credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
  pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
  windows-lane                           LEAF       linux                      EVERY-PR
  windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR

6 LEAF jobs need a status; the rest are rolled up through their needs.
```

The exact windows-lane commands were:

```sh
#!/bin/bash
set -euo pipefail
printf 'CI_STEP windows-lane step=build-windows start\n'
GOOS=windows go build ./...
printf 'CI_STEP windows-lane step=build-windows PASS\n'
printf 'CI_STEP windows-lane step=compile-windows-tests start\n'
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
printf 'CI_STEP windows-lane step=compile-windows-tests PASS\n'
printf 'CI_STEP windows-lane step=nogo-windows start\n'
(
  cd tools/nogo
  GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
)
printf 'CI_STEP windows-lane step=nogo-windows PASS\n'
printf 'CI_STEP windows-lane step=darwin start\n'
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
printf 'CI_STEP windows-lane step=darwin PASS\n'
```

The private metadata-only wrapper was canceled during its load wait, before it ran any test or vet. A direct go list -test -deps metadata query exited 0 and found reach empty; it supplies the reach calculation, not a fictitious CI-job PASS. All actual Linux CI job commands retain their load-gated successful runs.

## Skip justification

886 skip occurrences including subtests map to 320 distinct source sites; zero unresolved sites and zero hunk overlaps. The 503 cmd/gc occurrences have matching-target pinned-base measurements below. The other 40 package test-binary import closures exclude cmd/gc under both default and integration tags. The only SHARED-HUNKS are the three new helpers in this test file; no unrelated package can call those unexported test helpers.
Pinned-base runs are focused skip evidence only, using matching targets/configuration/environment. They do not replace any part of the full candidate suite.

```text
unit: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit-sim-exec: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
integration-packages: COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
split-strict: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
native-floor: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 diff-owned-pass-elsewhere=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a09)
```

## Run history and retained proof

Criterion-6 launcher first stopped before Bazel on a missing session environment variable; corrected absolute paths then produced the successful build above. Criterion-3 attempt 1 stopped with Bazel error 34, UNAVAILABLE: Unable to resolve host rbe-maint.ops.gascity.com. It had zero test results and no finished BEP event, and is abandoned. DNS and TCP port 8445 recovered without an endpoint or host change. The single permitted fresh chain in evidence-2 is judged alone; all counts above come solely from it.
Full full execution record retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-126b4974bf5c72aa-execution-full.json; SHA256 1a8ca4ef1f1c388927c1063768838b3f6f7f9c5039431e9daa240b0ae19196ed.
Full canonical raw log digest manifest retained: 3042 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-ca38c402323fb4f7-canonical-log-digests.json; SHA256 dcf680ec0d03f8e2f4741ef4078b47be171527c22c7007a4f477398d09045267.
Full independent by-name test read retained: 7 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-c0d2ffb02503bced-by-name.stdout; SHA256 133c77580db242b271ea9b5650880f9a8e28a1930e13a09658ba2e4a07ab8c18.
Full floor top-up details retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-1381e6e0dd72425d-candidate-floor-topup.json; SHA256 a42cd8d67dff5f05ad8caa8bf55ba05dd0c6b0a7c8de6ec3c0f44061d9bb9190.
Full skip source occurrences retained: 8862 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-1450bc9a0b8bd97f-skip-site-rows.json; SHA256 f9e4d6bf1765ef8b19260dbea53438215c6ab13a3c0d2a64d544af9fecf54d13.
Full skip source site proof retained: 320 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-e0a7c43f62cab1c3-skip-site-proof.txt; SHA256 606ffed9a193dc9e7cd2865e27a7bffa8e8a269d459272f555715cbc332af1ec.
Full skip import closures retained: 768 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-f827d4fc0a1267e8-skip-import-closures.json; SHA256 e6bdbfb80ce37a29e8f6c928f544618fc6fcb20d5b69b79ac96774cd738026f9.
Full base skip selection retained: 375 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-4925ae1ef37cc987-base-skip-plan.json; SHA256 1a38c19531abaa8e3464b2f3d4314fb8b616836438fdc7dee6221d9e9fe53e72.
Full CI required closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-cc505d126a7bdd52-closure.stdout; SHA256 5288f256b7ce34a7ba7a64c85bde9bac9460d413e2343673f2494711d0520177.
Full cross-platform CI output retained: 529 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-989a36da5dfa9833-windows-lane-output.stdout; SHA256 5cd445c5f1922d1b1aa5c4353f8aeaa57271a31b18eea080bad67286e7d536b4.
Full native Windows reach metadata retained: 133 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-262e53cf0ecb4586-native-windows-reach-metadata.json; SHA256 a5d32d3d41409b1e9c64cebd55598c59a1516f53a260b1b8cd58238f9bf98384.
Full abandoned no-result execution retained: 95 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-2490ff3d280febee-abandoned-c3-execution.json; SHA256 9f51418ce37055b5f65fe1f52f22358420548a78b9d9a5646110199971204e9f.
Full candidate-skip-inventory.json retained: 4914 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-72808774977573b0-candidate-skip-inventory.json; SHA256 49824fb397343c5652c56504bc02e38cd3551b89cf887c82d435cff1ada97348.
Full skip comparison unit retained: 196 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-80bf64cbbfe5ab86-skip-compare-unit.txt; SHA256 2a957c3050415683a8a0d46411c1dfa19742423ea05a57f632c250214fa4cdd7.
Full skip comparison unit-sim-exec retained: 5 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-439244ed474a7729-skip-compare-unit-sim-exec.txt; SHA256 297ea0112b7898c7b9f107f996502de83bcfc94ddc81beae2375695d83e130ca.
Full skip comparison integration-packages retained: 75 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-393e523aadce3293-skip-compare-integration-packages.txt; SHA256 9009480333346a9b5584d9d93cd0b8fec32febdd1323269a7239f6aa3fc42457.
Full skip comparison split-strict retained: 196 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-511b46a33a65593a-skip-compare-split-strict.txt; SHA256 23746812c66b59b5dd32ab40275290ef0f6740ce68374d067f4a154d6dcc50cf.
Full skip comparison native-floor retained: 37 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/retained-54931e003b4aba51-skip-compare-native-floor.txt; SHA256 6d1a8fab97b168dc979da9e5f11e5b07861c49293238fd3558db328ca23b4ce9.
Full ancillary raw proof retention manifest retained: 2012 lines; /var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/ancillary-proof-retention.json; SHA256 000c21847fe62b6b3a4e89687cec7c22030c70477b5945ddee9f728725fd0840.

Compact execution record:

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/evidence-2/remote","gate_base":"0771c5fe6356adaa278a3796cce69950b939ced8","gate_head":"0d5aceafc64d5ddedc5d19faa74d5b4b82afccf9","admission":{"class":"remote","floor_gib":25.0,"free_gib":52.72573471069336,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"0771c5fe6356adaa278a3796cce69950b939ced8","head":"0d5aceafc64d5ddedc5d19faa74d5b4b82afccf9","merge":"85199d70475ff1c3b050a9313b18876cd1ad0b37","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"77b9a55207525c4f796b7eb37293ceefd5957830154d936159d1826fb7c788fb"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1437.601},"farm_test_seconds":15304.211,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":53.092,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=57.84 load5=69.25 load15=45.74 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=48.95 load5=66.97 load15=45.25 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=48.95 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 36.86 63.05 44.42 8/972 40743"],"window":{"readings":6,"max_load1":"48.95","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43973}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-5bsuedgz.c3/evidence-2/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":7.59,"run_max_load":10.2,"run_mean_load":8.99,"run_readings":6,"wait_first_load":7.59,"wait_max_load":7.59,"wait_mean_load":7.59,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":221320}}},"test_cmd":{"elided_array":{"items":5,"bytes":2064}},"test_counts":{"PASS":167930,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestFreshWakePool_CityStopAsleepSessionConvergesToLiveOwner PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-752a0bf25b15b465517a.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```
