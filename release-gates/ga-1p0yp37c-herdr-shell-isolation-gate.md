# Release gate: herdr shell bootstrap isolation

**Verdict:** **PASS**

Bead: ga-1p0yp37c. Source/build: ga-8kuuvn2o. Review: ga-aua27h90. Evaluated 2026-12-14T18:46:03.521119+00:00.
Reviewed source: `f7f4cc809b99125b1786d77bd301f1124170dfcc`. The builder branch is provenance only. Publication adds this record to an isolated deploy branch.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer PASS names the admitted source; no carryover or reviewer-added tests. |
| 2 | PASS | AC1–AC6 below; complexity zero growth against the pinned base. |
| 3 | PASS | Canonical full suite and native top-ups completed; zero failures; all ten owned tests verified; CI job accounting below. |
| 4 | PASS | Review has no blocking HIGH finding. Fixed-delay helper and operator-configured control-byte advisories remain follow-ups. |
| 5 | PASS | Source tree clean before adding the required record; publication must verify a clean checkout after committing it. |
| 6 | PASS | Clean merge result built with Bazel and nogo; base and merge tree pinned below. |
| 7 | PASS | One feature: herdr shell bootstrap isolation and shell restoration, with tests, provider documentation, and generated resource counts. Ancestry guard accepted the two source commits. |

## Source and build

merge_state: clean (origin/main@1e4529e632880b070a7f188b98e37e6f753982a4)
merge_validation: merge result built and vetted here (Bazel/nogo); merge-time checks remain the merger’s responsibility.
gate_base_kind: current-tip
gate_base: 1e4529e632880b070a7f188b98e37e6f753982a4
gate_head: f7f4cc809b99125b1786d77bd301f1124170dfcc
merge_head: a5d19105f632b28aa7ef491173d491d532dc7658
merge_tree: 4ab1ae10a8dbe51884e6baface48cc9528b73cbb
criterion-6-merge-validated: bazel build --config=remote-exec --noremote_local_fallback //... -> exit 0; 1531 targets; 29029 actions; GATE_STEP_RUN no-wait/farm/executor-rc.
Full criterion-6 output retained: 150 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/c6-output.txt; SHA256 ce0491797959d50a65c1e98f10fa8ee1392dd09e34aaea7c58a3a319c1429189.

## Acceptance

| AC | Verified behavior | Evidence |
|---|---|---|
| 1 | Unwrapped launches avoid fixture rc canaries and PATH injection. | TestServerPaneShellIsolation, TestAgentLaunchRestoresShell; native positive control and neutral launch. |
| 2 | Fixture history stays unchanged, including the zsh SHARE_HISTORY control. | Shell isolation history assertions and native history_untouched. |
| 3 | Configured shell reaches the agent/tool child; quoted raw chains and registered launches retain their paths. | TestAgentLaunchRestoresShell, TestRestoreShellLine, TestBareShellLine; installed-kind native smoke. Windows retains its non-POSIX path; cross-compile/vet below. |
| 4 | Server bootstrap and agent environment are distinct; ENV is withheld for bootstrap and restored for execution. | TestNeutralBootstrapEnv, TestPaneCreateEnv, TestServerPaneShellIsolation, TestAgentLaunchRestoresShell; code inspection of server/pane/launch boundaries. |
| 5 | Synthetic alpha/beta session identities remain distinct. | Unit and native two-session assertions. #8934 remains hypothesis-only and is not resolved or closed by this PR. |
| 6 | Existing servers retain their old environment; replacement stops their agents. | Provider reference and PR review notes disclose coordinated replacement. No main-city restart was performed by this gate. |
complexity: branch (ii); base make complexity-check exit 2 and merged check exit 2; identical 293 finding rows. Pinned complexity-diff prints no threshold changes. No baseline edit.
Full complexity base check retained: 295 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/complexity-base.log; SHA256 f4fdf564092f84d7058da3c99c3a0480fc1af67c7c8343b3ea4fd19f495c3158.
Full complexity merged check retained: 295 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/complexity-merge.log; SHA256 f4fdf564092f84d7058da3c99c3a0480fc1af67c7c8343b3ea4fd19f495c3158.
Full complexity diff retained: 2 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/complexity-diff.log; SHA256 0e13bae11270b533ee6beeff9c2d6fe391b0e0e5a25287cec3b15b21826314c6.

## Fast lane and runtime

fast_lane: PASS 2026-12-14T17:21:47.406407+00:00 merge_head=a5d19105f632b28aa7ef491173d491d532dc7658
policy_lane: make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix"; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary -> exit 0.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback"; git diff --exit-code -> exit 0.
format_lane: run-pinned-lint.sh -- make fmt-check -> exit 0; pinned/resolved golangci-lint 2.14.0, mismatch=false.
Each lane ran detached, isolated-test-run.sh wrapped, in its own fresh view pinned through gate-base.sh. Runtime probes confirmed rootless Podman and recorded ICU74. The known-red precheck proceeded; check-routed-test-rows was green (stale tracker ga-1ptv4jey).

fast-format: GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
fast-format: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.iY1rxmrr head=a5d19105f632 tree=4ab1ae10a8db dir=/var/tmp/gc-fresh-tree.GMkpa5 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.iY1rxmrr,bazel-out
fast-format: GATE_BASE_RECORD base=1e4529e632880b070a7f188b98e37e6f753982a4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.GMkpa5
fast-format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=8.61 run_max_load=9.15 run_mean_load=8.69 run_readings=7 wait_first_load=8.61 wait_max_load=8.61 wait_mean_load=8.61 wait_readings=1 read_errors=0
Full fast-format output retained: 14 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/fast-format-output.txt; SHA256 57c84ee752c98d9c8a075c60ccf083c7ac83d8bd50ec0418ce7c62fc3555e045.
fast-policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.iY1rxmrr head=a5d19105f632 tree=4ab1ae10a8db dir=/var/tmp/gc-fresh-tree.uu1NUn modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.iY1rxmrr,bazel-out
fast-policy: GATE_BASE_RECORD base=1e4529e632880b070a7f188b98e37e6f753982a4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.uu1NUn
fast-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=9.92 run_max_load=14.06 run_mean_load=14.06 run_readings=1 wait_first_load=9.92 wait_max_load=9.92 wait_mean_load=9.92 wait_readings=1 read_errors=0
Full fast-policy output retained: 119 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/fast-policy-output.txt; SHA256 2bbbdaf956ec25a0b0d2bce622a5b507a171f102e09b5b38415881899085fa57.
fast-drift: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.iY1rxmrr head=a5d19105f632 tree=4ab1ae10a8db dir=/var/tmp/gc-fresh-tree.xE1mPX modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.iY1rxmrr,bazel-out
fast-drift: GATE_BASE_RECORD base=1e4529e632880b070a7f188b98e37e6f753982a4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.xE1mPX
fast-drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=420 wait_timed_out=0 run_start_load=14.33 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=16.24 wait_max_load=20.94 wait_mean_load=17.39 wait_readings=15 read_errors=0
Full fast-drift output retained: 65 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/fast-drift-output.txt; SHA256 e7f9f052365826d05583128f501f7a226cadf6de4e4e36550e9d9b5d69c49f55.
complexity: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.iY1rxmrr head=a5d19105f632 tree=4ab1ae10a8db dir=/var/tmp/gc-fresh-tree.VDBJpf modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.iY1rxmrr,bazel-out
complexity: GATE_BASE_RECORD base=1e4529e632880b070a7f188b98e37e6f753982a4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.VDBJpf
complexity: LOAD_GATE_SUMMARY threshold=15 waited_seconds=150 wait_timed_out=0 run_start_load=14.64 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=18.25 wait_max_load=18.25 wait_mean_load=16.32 wait_readings=6 read_errors=0
Full complexity output retained: 17 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/complexity-output.txt; SHA256 3457eab36db24a221e5cdb60bb456d7ce5c2af4756f8dd959039e67ca43caade.
runtime: GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
runtime: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.iY1rxmrr head=a5d19105f632 tree=4ab1ae10a8db dir=/var/tmp/gc-fresh-tree.BsCMFM modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.iY1rxmrr,bazel-out
runtime: GATE_BASE_RECORD base=1e4529e632880b070a7f188b98e37e6f753982a4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.BsCMFM
runtime: LOAD_GATE_SUMMARY threshold=15 waited_seconds=121 wait_timed_out=0 run_start_load=14.55 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.02 wait_max_load=17.40 wait_mean_load=15.75 wait_readings=5 read_errors=0
Full runtime output retained: 20 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/runtime-output.txt; SHA256 77c1cdda305c6cae5f4be9d16cb53338bdd71a87c2c0340269906c3b01293bbe.

## Full suite

heavy_mode: none (HEAVY_MODE mode=none shard_required=- watch=-).
test_cmd_scope: full-suite
test_exec_mode: remote-exec
waiver_ref: none (gascity has no waiver path).
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/logs
ci_lane_run: n/a (no CI configuration change).
platform_lane_log: n/a (no Windows-tagged owned test).
Canonical launch:
```sh
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3 --key 4ab1ae10a8dbe51884e6baface48cc9528b73cbb -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-1p0yp37c GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.iY1rxmrr --base 1e4529e632880b070a7f188b98e37e6f753982a4 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/bead-before-c3.json --owned /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence
```

Recorded phase commands/flags:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

The retained result counts include repeated top-level executions across jobs; they are not unique-test counts.

```text
test_counts: PASS=166925 FAIL=0 SKIP=630
diff_tests_executed:
  TestAgentLaunchRestoresShell PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestBareShellLine PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestNeutralBootstrapEnv PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestPaneCreateEnv PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestRestoreShellLine PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestServerPaneShellIsolation PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestShellIsolationLiveHerdr VERIFIED (external lane) (default lane: never passed, skipped in floor-6.log, integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log; the external lane passed it and its 6 sub-tests (primary-test.log sha256=0d3267bbbc4c9e915b1438cfef600b35396f6b29c88d5f311af3ff04402eace1))
  skip_reason: TestShellIsolationLiveHerdr (floor-6.log): shellbootstrap_live_test.go:22: skipping live herdr journey in unit lane; set GC_FAST_UNIT=0 or GC_HERDR_LIVE_TESTS=1, or run `make test-herdr-live`
  skip_reason: TestShellIsolationLiveHerdr (integration-packages-0ba2c1cd80ef2ec12177.log): shellbootstrap_live_test.go:22: herdr not installed
  skip_reason: TestShellIsolationLiveHerdr (unit-d920ddbd08781200929a.log): shellbootstrap_live_test.go:22: herdr not installed
  TestStartBlockedLaunchWithoutRegisteredAgentFails PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestStartFailsWhenAStartupDialogAnswerEndsTheAgent PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestStartupDeliveryQuotedStallDoesNotAuthorizeEnter PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  external_lane: dir=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-1p0yp37c-f5-native-20261214T154844Z head=f7f4cc809b99125b1786d77bd301f1124170dfcc label=//internal/runtime/herdr:herdr_test package=github.com/gastownhall/gascity/internal/runtime/herdr
  external_lane: summary_sha256=8528bfecc833b45c67acd453bd3dea0140ecd15e56d839dfc763f6f4f46f7090 manifest_sha256=73ca5e769eb4c8f21a6eaf11e6b826c0cfe2c65e5b15b9f610a666e692d23ffc
  external_lane_file: primary-console.log sha256=a8180784a1ab9b3d7b4f53e2ebd95df0889a3d99733b8ca26913e8f75486474a
  external_lane_file: primary-test.log sha256=0d3267bbbc4c9e915b1438cfef600b35396f6b29c88d5f311af3ff04402eace1
  external_lane_file: primary-test.xml sha256=7a36aac9c898c78ef9b1588e9137410c6509f3709620078ad51ed24af2f2c712
  external_lane_accounted: internal/runtime/herdr TestShellIsolationLiveHerdr: the default lane SKIPped it (skipping live herdr journey in unit lane; set GC_FAST_UNIT=0 or GC_HERDR_LIVE_TESTS=1, or run `make test-herdr-live`; herdr not installed); the lane passed it and 6 sub-tests (primary-test.log sha256=0d3267bbbc4c9e915b1438cfef600b35396f6b29c88d5f311af3ff04402eace1)
GATE_TEST_EVIDENCE_RESULT ok: 10 diff-owned tests verified by name (1 by the external lane)
```

Full full supported reader output retained: 25 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/evidence-reread.txt; SHA256 8fcaf8e98af213c07ab717b4fe308fe69e1e7e06ad48a1c4c2b3f6fcefb3eac3.
Fresh live metadata supplied all four external-lane values to the supported reader; its external_lane lines equal the launcher’s. Exact reader invocation:
```sh
python3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-test-evidence-lane.py --bead-json /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/bead-evidence-reread.json --logs /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/logs --owned /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/diff-owned.txt
Expanded command executed by the supported wrapper:
/usr/bin/python3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-test-evidence.py --logs /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/logs --owned /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/diff-owned.txt --external-lane /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-1p0yp37c-f5-native-20261214T154844Z --external-lane-summary-sha256 8528bfecc833b45c67acd453bd3dea0140ecd15e56d839dfc763f6f4f46f7090 --external-lane-manifest-sha256 73ca5e769eb4c8f21a6eaf11e6b826c0cfe2c65e5b15b9f610a666e692d23ffc --external-lane-head f7f4cc809b99125b1786d77bd301f1124170dfcc
```

The admitted native replacement packet verifies TestShellIsolationLiveHerdr and all six subtests: status_quo_control, neutral_launch_zero_canaries, history_untouched, shell_restored_in_agent_env, two_session_identity_shape, no_client_side_spawn. It replaces only the recorded environment-absence SKIPs printed above. Native primary XML reports 7 tests, 0 failure/error/skip. This is executed evidence accounting, with no waiver and no live opt-in passed into this host gate.
Measurement limits: installed-kind smoke reached Claude’s logged-out first-run screen; no authenticated model turn. H2 is mitigated, not experimentally proved. H5 records zero retries in one launch, not a rate. The retired packet was not reconstructed or reused.
skip_justification: non-owned skips are retained capability/fixture, platform, process-tier, and environment guards. All 319 resolved source sites were checked: the only touched site is the admitted native test above. Common-suite source frames are resolved separately. The six unchanged herdr live guards reproduce at the pinned base; they stop before the changed test helpers. Other packages do not compile herdr’s changed _test.go helpers. No changed production helper invokes t.Helper().
Full source diff ownership retained: 101 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/diff-owned-explain.txt; SHA256 0571b7d0deb0b5e5bc0d3a67bb2f9969b31eb8f7f99e3a4d48ea64c9fb2ea52b.
Full skip sites retained: 307 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/skip-sites-proof.txt; SHA256 ef71db10467a8a144aaaba85ba35650d509973e76220685f291d1f63b1c6334e.
Full common skip sites retained: 15 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/skip-common-sites-proof.txt; SHA256 bf8b5cdaf59cdf1a025703ea1af140dbf065b61760fc1ce4a30995f35a139bde.
Full common-source mapping retained: 408 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/skip-common-source-map.json; SHA256 dba582e66fea4f3cf1fc780a54ee0e6ca9abf245d20a1f2244555accc0a1b6be.
Full pinned-base skip comparison retained: 10 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/base-skip-comparison.txt; SHA256 cb56692e127b5dbbc3469a59ff7e32c97b316c8811e209275653ac0689199fca.
base_skip_comparison: six named non-owned rows read pre-existing. Raw helper exit=1 also includes the owned default SKIP because it checks owned rows before --test filtering. That owned row is not labelled pre-existing; the supported external-aware reader exits 0 and matches the launcher, as recorded above.
Shared hunks: panebinding_provider_test.go (two fake-provider helper hunks) and shellbootstrap_other_test.go (fixture/helper definitions). The six live roots call RequireLive before these helpers. The base comparison independently reproduces their same missing-herdr reason.
Full default skip inventory retained: 4914 lines; /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/skip-inventory.json; SHA256 b1487c91e45d94966571f688aba57bf5909050c5a3709f36482783e3c662b521.
Full native floor details retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/floor-topup.json; SHA256 349fbd52ff36925d62ba6a87ac01a197e620d82bbf8a293edef843da2f93d699.
Full owned top-up details retained: 1 lines; /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/owned-topup.json; SHA256 37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570.
Compact machine record:
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote","gate_base":"1e4529e632880b070a7f188b98e37e6f753982a4","gate_head":"f7f4cc809b99125b1786d77bd301f1124170dfcc","admission":{"class":"remote","floor_gib":25.0,"free_gib":56.97991943359375,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"1e4529e632880b070a7f188b98e37e6f753982a4","head":"f7f4cc809b99125b1786d77bd301f1124170dfcc","merge":"a5d19105f632b28aa7ef491173d491d532dc7658","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"914ba8ca2686fd8e4367b1251ca4904e1bfb2c8c527c9fbf00ce96e5a7899899"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":16452.736,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":72.136,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=59.60 load5=109.90 load15=68.40 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=43.11 load5=102.88 load15=66.97 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=7 max_load1=43.11 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 27.52 92.38 64.79 8/993 40273"],"window":{"readings":7,"max_load1":"43.11","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43740}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":11.3,"run_max_load":21.56,"run_mean_load":18.42,"run_readings":9,"wait_first_load":11.3,"wait_max_load":11.3,"wait_mean_load":11.3,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":219993}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":166925,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestAgentLaunchRestoresShell PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  TestBareShellLine PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  TestNeutralBootstrapEnv PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  TestPaneCreateEnv PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  TestRestoreShellLine PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  TestServerPaneShellIsolation PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  TestShellIsolationLiveHerdr VERIFIED (external lane) (default lane: never passed, skipped in floor-6.log, integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log; the external lane passed it and its 6 sub-tests (primary-test.log sha256=0d3267bbbc4c9e915b1438cfef600b35396f6b29c88d5f311af3ff04402eace1))\n  skip_reason: TestShellIsolationLiveHerdr (floor-6.log): shellbootstrap_live_test.go:22: skipping live herdr journey in unit lane; set GC_FAST_UNIT=0 or GC_HERDR_LIVE_TESTS=1, or run `make test-herdr-live`\n  skip_reason: TestShellIsolationLiveHerdr (integration-packages-0ba2c1cd80ef2ec12177.log): shellbootstrap_live_test.go:22: herdr not installed\n  skip_reason: TestShellIsolationLiveHerdr (unit-d920ddbd08781200929a.log): shellbootstrap_live_test.go:22: herdr not installed\n  TestStartBlockedLaunchWithoutRegisteredAgentFails PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  TestStartFailsWhenAStartupDialogAnswerEndsTheAgent PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  TestStartupDeliveryQuotedStallDoesNotAuthorizeEnter PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)\n  external_lane: dir=/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-1p0yp37c-f5-native-20261214T154844Z head=f7f4cc809b99125b1786d77bd301f1124170dfcc label=//internal/runtime/herdr:herdr_test package=github.com/gastownhall/gascity/internal/runtime/herdr\n  external_lane: summary_sha256=8528bfecc833b45c67acd453bd3dea0140ecd15e56d839dfc763f6f4f46f7090 manifest_sha256=73ca5e769eb4c8f21a6eaf11e6b826c0cfe2c65e5b15b9f610a666e692d23ffc\n  external_lane_file: primary-console.log sha256=a8180784a1ab9b3d7b4f53e2ebd95df0889a3d99733b8ca26913e8f75486474a\n  external_lane_file: primary-test.log sha256=0d3267bbbc4c9e915b1438cfef600b35396f6b29c88d5f311af3ff04402eace1\n  external_lane_file: primary-test.xml sha256=7a36aac9c898c78ef9b1588e9137410c6509f3709620078ad51ed24af2f2c712\n  external_lane_accounted: internal/runtime/herdr TestShellIsolationLiveHerdr: the default lane SKIPped it (skipping live herdr journey in unit lane; set GC_FAST_UNIT=0 or GC_HERDR_LIVE_TESTS=1, or run `make test-herdr-live`; herdr not installed); the lane passed it and 6 sub-tests (primary-test.log sha256=0d3267bbbc4c9e915b1438cfef600b35396f6b29c88d5f311af3ff04402eace1)\nGATE_TEST_EVIDENCE_RESULT ok: 10 diff-owned tests verified by name (1 by the external lane)\n"}
```

Full execution.json retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/execution.json; SHA256 3ef0dc5ed6abb560b1a42d8e96b409bad739086613b6bf14363de25ecdc3c4e9.

## Required CI job accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.iY1rxmrr 1e4529e632880b070a7f188b98e37e6f753982a4 f7f4cc809b99125b1786d77bd301f1124170dfcc fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293

```text
diff 1e4529e632880b070a7f188b98e37e6f753982a4...f7f4cc809b99125b1786d77bd301f1124170dfcc: 12 changed files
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

ci_required_accounting:
```text
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.iY1rxmrr 1e4529e632880b070a7f188b98e37e6f753982a4 f7f4cc809b99125b1786d77bd301f1124170dfcc fork; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/ci-required/closure.txt
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/ci-required/runner-policy-output.txt python3 .github/workflows/scripts/runner_policy.py; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/ci-required/runner-policy.log; outputs /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/ci-required/runner-policy-output.txt
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | cwd=.: GOOS=windows go build ./...; cwd=.: GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; cwd=tools/nogo: GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...; cwd=.: GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; exit 0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/ci-required/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to blacksmith-4vcpu-windows-2025; native package lists plus explicit herdr prompt-suffix step; own Windows test-binary closure /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/ci-required/windows-native-closure.txt; reached paths internal/runtime/herdr/BUILD.bazel, internal/runtime/herdr/client.go, internal/runtime/herdr/provider.go, internal/runtime/herdr/shellbootstrap_other.go, internal/runtime/herdr/shellbootstrap_windows.go; GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/runtime/herdr and go vet -tags=integration ./internal/runtime/herdr both exit 0 in the same detached job; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/ci-required/windows-lane-output.txt
```

windows_reach.windows-lane-test: internal/runtime/herdr/BUILD.bazel, internal/runtime/herdr/client.go, internal/runtime/herdr/provider.go, internal/runtime/herdr/shellbootstrap_other.go, internal/runtime/herdr/shellbootstrap_windows.go
The native Windows job includes the herdr prompt-suffix test in addition to its package lists. Its own Windows test-binary closure was computed; source-package cross-vet passed with default and integration tags. The runner-policy outputs resolve runner_16vcpu to Linux and runner_windows to Windows.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.
host_gaps: none.
This PASS authorizes opening the PR. Merge readiness additionally requires CI / required green and the deferred native Windows job successful on the published head. MPR watches CI; the deployer does not merge.
Full cross-compile commands retained: 30 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/ci-required/windows-lane-steps.json; SHA256 9dc690fa4543316534ec6e939d6ce3540f36f9236980d068274e543a6a76d6c3.
Full cross-compile output retained: 545 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/ci-required/windows-lane-output.txt; SHA256 ab7a51af1f39b1cd88f3e32440615bf6f0331f061705c08337249c53d090aa05.
Full runner-policy GITHUB_OUTPUT retained: 8 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1p0yp37c-tixhp6sd/ci-required/runner-policy-output.txt; SHA256 60d73c852e5268195bfb4bf508a33a627d3b4bfd377863aa6c17826116efbbf9.
Advisories retained for follow-up: fact-based helper readiness (ga-2gl8mz6i) and the operator-configured control-byte contract (ga-9s8zcdpu). They did not block the review or this gate.

Full acceptance-artifacts.json retained: 702 lines; /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/acceptance-artifacts.json; SHA256 a8b35f339f874414a67e2be2874d8f163cb90afbb7508e97efa6b318f15fafcd.
Full integration-full-artifacts.json retained: 478 lines; /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/integration-full-artifacts.json; SHA256 239601ec3d5f8efc5fa069365178a9381390757004b42bbc9802c483008b925e.
Full integration-latency-artifacts.json retained: 30 lines; /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/integration-latency-artifacts.json; SHA256 2c01930faff1a7e0452adfaefbea67b61f8cce77c3aa1b3aa08c37de6e01ae27.
Full integration-packages-artifacts.json retained: 2718 lines; /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/integration-packages-artifacts.json; SHA256 f8acd2cbc6f41ca41b6a9c8d24fbe659ca45e6e20f495fc955e5b6094bed4355.
Full unit-artifacts.json retained: 12630 lines; /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence/remote/unit-artifacts.json; SHA256 e506e5986de70cb5b7d2c7b27ec75b48424bf5eb85afb514534a8ffcdf345a3b.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-1p0yp37c.c3/evidence
