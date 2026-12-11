# Release gate: native Windows session tests

**Verdict:** **PASS**

bead: ga-0ha6zgl7; build: ga-7o91vd09; review: ga-8rrnf9s0 (fresh PASS).
DEPLOY_MODE: remote. Isolated branch deploy/ga-0ha6zgl7-gate; builder branch is provenance only.
reviewed_commit: 16e529165369023e31db67bb27cde33da67f508f
gate_base: 4a2600064acc0f9c7a5293b2913364d1589cd861
gate_head: 16e529165369023e31db67bb27cde33da67f508f
gate_merge: a8fe321dd2f5a1f59060bee6dabca7d9b62f2e85
gate_tree: 8000a80752a5fe614c3b629606273804e523d080
merge_state: clean (origin/main@4a2600064acc0f9c7a5293b2913364d1589cd861)
gate_base_kind: current-tip
merge_validation: clean merge result built/vetted and fully tested here; later base movement belongs to PR CI and MPR. No deployer rebase.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Fresh ga-8rrnf9s0 PASS binds this exact source. No review carryover or reviewer-added test substitution. |
| 2 | Acceptance | PASS | Fresh source on main4a; identical reviewed Windows test blob and zero-context diff; three lists preserve the C-sorted Session/Sling/MailExec union. This PR's source artifact has all23 required names PASS, CGO0, no FAIL/SKIP/panic; both Windows jobs green, native168s; selector replay accepts all3 package turns. |
| 3 | Full suite/CI | PASS | 161401 PASS / 0 FAIL / 618 SKIP; all5 fresh farm phases, all16 native floor commands exit0; three Windows owners and all23 controls accounted by name. 6 required CI leaves accounted. |
| 4 | High findings | PASS | Fresh review has zero unresolved HIGH findings. Own PR author/head and contributor checks refreshed before record publication. |
| 5 | Clean branch | PASS | Assigned branch and merge scratch clean before this sole record. Publication requires only one record child, reviewed ancestry and clean final worktree. |
| 6 | Merge/build | PASS | Evaluated first: clean pinned merge,1511 build/nogo targets succeeded on farm with no local fallback; scratch hooks off. |
| 7 | One theme | PASS | Four paths admit native Windows session tests and repair their three typed-store fixtures; no unrelated feature. |

## Acceptance and native account

Fresh parent equals pinned main 4a2600064acc0f9c7a5293b2913364d1589cd861. Prior reviewed source 9137e86b0e4711d4bd6ed170cbf593d6d2af391f supplies no test credit: its test-file blob equals d436ddf47290bd6f632ca8e2cda29537d895769b, zero-context patch-id 63cb4ac00a29e6f21d155ad08d8587c36ad22f04 matches, and each refreshed lane list equals the previous reviewed list plus Sling. Native list exactly ./internal/mail/exec, ./internal/session, ./internal/sling, C-sorted, unique, newline-terminated. No other path changed. Three call sites wrap the same in-memory store in beadstest.Sessions; production code is unchanged.

https://github.com/gastownhall/gascity/pull/9730 was opened as an authorized3c draft after source guards and normal pre-push hooks passed. First real source run: https://github.com/gastownhall/gascity/actions/runs/47009683356 PASS. Both Windows jobs succeeded: native 168.0s, cross-compile 48.0s; limit900s. All20 Session LEDGER names (17 elevation plus3 submit-poller identity),2 Sling and1 MailExec names have top-level PASS in their own package sections and package ok lines. Entire raw log has no FAIL/SKIP/panic. Header: head=16e529165369023e31db67bb27cde33da67f508f merge=13ab5f5109068195349340bf0e7c806783745c0d go=go version go1.27.4 windows/amd64 GOFLAGS= cgo=0
platform_lane_log: run=47009683356 attempt=1 job=Windows_lane___native_tests#143924149689 conclusion=success head_sha=16e529165369023e31db67bb27cde33da67f508f base_sha=4a2600064acc0f9c7a5293b2913364d1589cd861 artifact=windows-lane-test-16e529165369023e31db67bb27cde33da67f508f-1#15673419258 file=Windows_lane___native_tests__windows-native.log sha256=176db4ff2466e6384ef6d9755cbbadeb0de8e0a808a7340ae5d711eaf603f8fc

The selector was replayed exactly as CI calls it, before the next package appends: each input is the byte-identical raw artifact prefix ending at that package's ok line. Full raw artifact is retained unchanged. Source-derived selection equals the23-name contract; verify accepted1/20/2. This is a source-head account. The record-only child must get its own final-head native23-name/selector/CI verification before readiness or clearance; that later artifact is recorded in bead notes, avoiding a self-referential commit hash.

The builder RED/GREEN process ruling is not a deploy-test waiver. Old PR9727 and its branch remain untouched. Fresh review and all deploy tests bind this new source. docs/PROJECT_MANIFEST.md absent; supplied release criteria and repository gate conventions govern.

## Test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 161401 PASS / 0 FAIL / 618 SKIP
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/remote/logs
waiver_ref: none
failure_attribution: none (no suite failures)
heavy_mode: none (classifier exit0)
ci_lane_run: https://github.com/gastownhall/gascity/actions/runs/47009683356 PASS DRAFT-PR-triggered pre-PASS at 16e529165369023e31db67bb27cde33da67f508f
platform_lane_log: run=47009683356 attempt=1 job=Windows_lane___native_tests#143924149689 conclusion=success head_sha=16e529165369023e31db67bb27cde33da67f508f base_sha=4a2600064acc0f9c7a5293b2913364d1589cd861 artifact=windows-lane-test-16e529165369023e31db67bb27cde33da67f508f-1#15673419258 file=Windows_lane___native_tests__windows-native.log sha256=176db4ff2466e6384ef6d9755cbbadeb0de8e0a808a7340ae5d711eaf603f8fc
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"

runtime_setup: rootless Podman ping OK through isolated-test-run.sh; DOCKER_HOST=unix:///run/user/1000/podman/podman.sock, TESTCONTAINERS_RYUK_DISABLED=true and BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 passed together. No runtime test-container image pin in tracked Go sources. Wrapper reported PASS-THROUGH/NOT ISOLATED for this rig, not a clean-environment proof; farm test actions remain governed by Bazel. Pinned bd v1.3.4 ref7ef2fd05e, fleet PATH unchanged.

test_cmd: detached gate-criterion3.sh --repo /var/tmp/gc-merge-validate.Wr9FfAqG --base 4a2600064acc0f9c7a5293b2913364d1589cd861 --bead-json /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/bead.json --pr-json /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/pr.json --owned /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/diff-owned.txt --platform-logs windows=/var/tmp/gc-deploy-ga-0ha6zgl7.q7ci053x/platform-source --run-dir /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence; exit0.
Actual full phase commands:
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

test_exec_bep: unit: 429/429 fresh remote PASSED; acceptance: 25/25 fresh remote PASSED; integration-packages: 87/87 fresh remote PASSED; integration-full: 16/16 fresh remote PASSED; integration-latency: 1/1 fresh remote PASSED; every result remote, uncached, attempt1 and inside its phase window, no transport/errors. Exact rbe_state, admission, farm_test_seconds, fallback_reason, skip_inventory, owned_topup, floor_topup, latency_leg and delta_gate are retained in compact canonical evidence below. Shadow delta chose full, no narrowing.

All16 source native floor steps complete with exit0; per-command logs retained. Latency results judged only in their separate clear-probe lane.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 13.98
run_max_load: 14.87
run_mean_load: 14.09
run_readings: 7
wait_first_load: 13.98
wait_max_load: 13.98
wait_mean_load: 13.98
wait_readings: 1
read_errors: 0
diff_tests_executed:
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/remote/logs logs=574 logs_with_results=505
test_counts: PASS=161401 FAIL=0 SKIP=618
  (top-level result lines, column 0, summed over the 574 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-13.log floor-14.log floor-15.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestCreateFromAnElevatedGCRecordsTheStart VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestCreateRefusesBeforeScanningWhileAnElevatedSessionCouldSurvive VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestTheElevationFenceCoversAProviderThatCannotScan VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  platform_logs: windows dir=/var/tmp/gc-deploy-ga-0ha6zgl7.q7ci053x/platform-source logs=1 logs_with_results=1
  platform_log: windows Windows_lane___native_tests__windows-native.log sha256=176db4ff2466e6384ef6d9755cbbadeb0de8e0a808a7340ae5d711eaf603f8fc
GATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name
Required23-name native account:
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/remote/logs logs=574 logs_with_results=505
test_counts: PASS=161401 FAIL=0 SKIP=618
  (top-level result lines, column 0, summed over the 574 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-13.log floor-14.log floor-15.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestBatchFileScriptNeverReceivesCallerTextCmdExeReads VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/mail/exec)
  TestAGCRecordsAgainOnceItsRecordIsGone VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestAGCRecordsOncePerCity VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestARecordFromAnEarlierBootIsRetired VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestARecorderThatCannotBeCheckedRefusesTheStart VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestARecordsPathThatIsNotADirectoryRefuses VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestARunningRecorderRefusesALowerStart VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestAnElevatedSessionThatCouldSurviveRefusesALowerStart VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestAnElevatedStartIsRecorded VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestAnEquallyElevatedStartNeedsNoCheck VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestAnInvalidRecordRefusesTheStart VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestAnUnelevatedStartRecordsNothing VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestCreateFromAnElevatedGCRecordsTheStart VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestCreateRefusesBeforeScanningWhileAnElevatedSessionCouldSurvive VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestEachElevatedGCKeepsItsOwnRecord VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestEnsureSessionSubmitPollerRefusesWhenRecordedPIDIsUnidentifiable VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestExistingSessionSubmitPollerPIDOnDeadPIDIsACleanNegative VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestExistingSessionSubmitPollerPIDReportsUnidentifiableLivePID VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestRecordersAreConfirmedExitedBeforeTheSnapshot VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestTheElevationFenceCoversAProviderThatCannotScan VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestTheRecordIsRetiredOnceNothingElevatedSurvives VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)
  TestSlingBatchRefusesAChildIDCmdExeWouldRead VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/sling)
  TestSlingQueryRefusesABeadIDCmdExeWouldRead VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/sling)
  platform_logs: windows dir=/var/tmp/gc-deploy-ga-0ha6zgl7.q7ci053x/platform-source logs=1 logs_with_results=1
  platform_log: windows Windows_lane___native_tests__windows-native.log sha256=176db4ff2466e6384ef6d9755cbbadeb0de8e0a808a7340ae5d711eaf603f8fc
GATE_TEST_EVIDENCE_RESULT ok: 23 diff-owned tests verified by name

skip_justification: 676 retained SKIP events, 321 sites, missing0, all site probes UNCHANGED. 91 complete package/tag closures across 42 skipping packages, missing0. All shared/helper hunk reach answered; conservative reached packages cmd/gc,examples/gastown,internal/api,internal/beads/splittest,internal/connect/tokenrender,internal/dispatch,internal/formula,internal/runtime/tmux,internal/session,internal/worker/workertest,test/acceptance,test/conversationlane. Same-target/profile BASE controls: cmd/gc unit //cmd/gc:gc_test: 189 pre-existing; cmd/gc integration-packages //cmd/gc:gc_test: 68 pre-existing; cmd/gc unit //cmd/gc:gc_sim_exec_test: 4 pre-existing; examples/gastown integration-packages //examples/gastown:gastown_test: 3 pre-existing; examples/gastown unit //examples/gastown:gastown_test: 3 pre-existing; internal/api unit //internal/api:api_test: 3 pre-existing; internal/beads/splittest unit //internal/beads/splittest:splittest_test: 2 pre-existing; internal/connect/tokenrender unit //internal/connect/tokenrender:tokenrender_test: 2 pre-existing; internal/dispatch unit //internal/dispatch:dispatch_test: 1 pre-existing; internal/formula unit //internal/formula:formula_test: 1 pre-existing; internal/runtime/tmux integration-packages //internal/runtime/tmux:tmux_test: 13 pre-existing; internal/runtime/tmux unit //internal/runtime/tmux:tmux_test: 2 pre-existing; internal/session integration-packages //internal/session:session_test: 3 pre-existing; internal/session unit //internal/session:session_test: 3 pre-existing; internal/worker/workertest unit //internal/worker/workertest:workertest_test: 108 pre-existing; test/acceptance acceptance //test/acceptance:beads_topology_matrix_doctor_test: 1 pre-existing; test/acceptance acceptance //test/acceptance:beads_topology_matrix_native_lane_test: 1 pre-existing; test/acceptance acceptance //test/acceptance:beads_topology_matrix_test: 1 pre-existing; test/acceptance acceptance //test/acceptance:acceptance_test: 11 pre-existing; test/conversationlane integration-packages //test/conversationlane:conversationlane_test: 1 pre-existing; cmd/gc native-floor: 36 pre-existing; internal/runtime/tmux native-floor: 4 pre-existing. Compared skips460, all pre-existing/same reasons; new0,reason-changed0,diff-owned0,no-reason0,unjudged0. Other unchanged sites lie outside changed-input/shared-hunk reach. Raw manifests, reasons, explain blocks and import commands retained.
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a15, head rbe-a00)
base_control_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.37 run_max_load=19.43 run_mean_load=16.97 run_readings=3 wait_first_load=20.03 wait_max_load=20.03 wait_mean_load=17.14 wait_readings=8 read_errors=0

## Fast lanes and CI accounting

format_lane: fresh view, gate-base.sh run -- run-pinned-lint.sh -- make fmt-check; exit0,pin2.14.0.
policy_lane: fresh view, gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; check-release-dist-ignore,check-routed-test-rows,check-split-topology-rows,check-residency-boundary; all exit0.
drift_lane: separate fresh view, make bazel-sync then git diff --exit-code; exit0,no drift. Every fast lane passed before runtime setup and suite launch.
complexity_zero_growth: clauseii,base exit2,merge exit2,identical rows SHA2566273c17423539be59abf1c80d7a080642f2dd7ff36dba5b599ab0cc839d43b6d; pinned diff reports no threshold changes, no new/regressed/deleted rows; baseline untouched.
build_cmd: gate-step-run.py -- isolated-test-run.sh --bead ga-0ha6zgl7 -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0,1511targets.
check_hooks: make check-hooks exit0,.githooks active; staged record hook and publish guards must also pass.
known_red_precheck: proceed nothing-known-red; check-routed-test-rows green, tracker ga-1ptv4jey reported stale; no park.

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.Wr9FfAqG 4a2600064acc0f9c7a5293b2913364d1589cd861 16e529165369023e31db67bb27cde33da67f508f origin;exit0;workflow_blob=21ed97d172fdb7a3a18e353cb548fe3cd7976cf5;6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting: runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47009683356/job/143923990247
ci_required_accounting: changes | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47009683356/job/143924149720
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
ci_required_accounting: pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
ci_required_accounting: windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47009683356/job/143924149773
ci_required_accounting: windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/47009683356/job/143924149689
windows_reach: {"credential-provider-windows":{"command":["/home/jaword/projects/gc-management/packs/actual/deployer/scripts/windows_reach.sh","/var/tmp/gc-merge-validate.Wr9FfAqG","4a2600064acc0f9c7a5293b2913364d1589cd861","16e529165369023e31db67bb27cde33da67f508f"],"exit_code":0,"files":[]},"windows-lane-test":{"changed_job_config_inputs":[".github/windows-lane/test-windows-only.txt"],"closure_packages":93,"command":["go","list","-mod=readonly","-test","-deps","-f","{{if .Module}}{{if .Module.Main}}{{.Dir}}{{end}}{{end}}","./internal/credentialprovider","./internal/genshell/...","./internal/platform/livefile","./internal/processgroup","./internal/mail/exec","./internal/session","./internal/sling","./scripts/windows-only-tests"],"exit_code":0,"files":["internal/session/elevation_windows_test.go"],"proof":"Actual native CI-PASS at the reviewed head, not a deferral; source raw log retains by-name PASS."}}
deferred_to_pr_ci: none
not_covered: none
host_gaps: none
CI / required and native Windows must be success on the final published head before merge. PASS grants publication only; MPR owns merge.

## Retained evidence

Full canonical execution retained: 6084 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/execution.json; SHA256 9a4efaa538785528fb4cd84fdae99aea98ac7436e4f72d7163a6f59cb2fb7afd.
Full farm phase/BEP audit retained: 107 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/remote-phase-proof.json; SHA256 a49ed86c2a7b390be93a17b0b1bfdd98ef03c015894b8682af69caa3802b0d37.
Full native floor commands/logs retained: 1074 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/remote/floor-topup.json; SHA256 0353adb11a8fa024d0d1f436b1895061b0d65a07becb8ac21aae5eb49d58e8f9.
Full three owned tests retained: 11 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/test-evidence-final.txt; SHA256 b29d57c56a0e344611f5283b0b3eb52915ba3f3b4c62d6249af0b7abe71bb8e4.
Full 23-name account retained: 31 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/acceptance-by-name-final.txt; SHA256 72be476d6ad67826adfbc77d8563b6ef60644b3b0d7cdfcb0251dcf42e81aba9.
Full source Windows artifact retained: 458 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/native-source-proof.json; SHA256 e2531585f0f13b2aeeb5732e88b7e4103f998d816c506e83b0fcf2df63a05866.
Full selector replay retained: 80 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/selector-source-evidence.txt; SHA256 1d20f54ce64ebcdd007e0791ba51845e5f84a5161564bd6f057321c3ed7f8df9.
Full static acceptance retained: 205 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/acceptance-static.json; SHA256 6356c148fe1eec524aabbac823344d3b6c43a4b575e5ae13cf7823b756912c9a.
Full skip inventory retained: 5473 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/skip-inventory-audit.json; SHA256 df1068514747f9e2e9dc075558c6d9391024156ff5dcd98a2026f7a798fa9209.
Full skip site probes retained: 321 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/skip-sites.txt; SHA256 b544f379dbd2030a4ebce4b19117d67275da1e52c45573fa45492745d2060c83.
Full binary import closures retained: 8526 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/skip-reach-audit.json; SHA256 b35716abba46f94582cd5f93d6ed6ec2f2b16bd49245f52a99656a21af7724b6.
Full BUILD tag supplements retained: 787 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/tag-reach-supplement.json; SHA256 6ed8ac75cef3722ff4a9f591320f8564c2c5352a70a07431a1dd1922b3a21e85.
Full pinned-base controls retained: 556 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/skip-comparison-proof.json; SHA256 52afb14833424be3211897bf109384f251961e08b426582f203dc702d636db66.
Full required CI accounting retained: 109 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/ci-required/accounting.json; SHA256 dd2645c99418a3efd3945a0e9d6558dd5397a018e55451e220fcfe022a708a0f.
Full complexity retained: 9 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/complexity-proof.json; SHA256 faea9f1ec0c900b2cf0acd836905246d1e3ce09d0c099175b17f772db4408499.
Full merge build retained: 187 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/build-evidence.txt; SHA256 3f276d271641e5aadce09a06edd6b12195270dfd0d5fc2fb35c409768f2969c0.
Full fast lane retained: 206 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/fast-evidence.txt; SHA256 d19893e0d9aa2a528570c89ca0a9ec78004cbfb1f9aa8ed23ebf1bed7fefe8d2.
Full BASE native command/load retained: 12 lines; /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/deploy-audit/base-native-evidence.txt; SHA256 926a7da684b6ad0cf614d1232ea26dec61712a9d97ae745ca8d996cfaacfc9bf.

## Compact canonical execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/remote","gate_base":"4a2600064acc0f9c7a5293b2913364d1589cd861","gate_head":"16e529165369023e31db67bb27cde33da67f508f","admission":{"class":"remote","floor_gib":25.0,"free_gib":60.21678161621094,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"no-prior-record","detail":"the bead has no gc.regate_of","applied":false,"base":"4a2600064acc0f9c7a5293b2913364d1589cd861","head":"16e529165369023e31db67bb27cde33da67f508f","merge":"a8fe321dd2f5a1f59060bee6dabca7d9b62f2e85","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"52338e83c4a0558742ba3c7f55a3fc81e389203b7b369bad8e515b7633ec03fe"},"test_exec_bep":{"unit":{"results":429,"remote_executed":429,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":14356.204,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":66.154,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=67.79 load5=83.91 load15=45.51 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=48.55 load5=78.47 load15=44.54 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=48.55 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 31.95 71.58 43.32 6/995 57983"],"window":{"readings":6,"max_load1":"48.55","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":13.98,"run_max_load":14.87,"run_mean_load":14.09,"run_readings":7,"wait_first_load":13.98,"wait_max_load":13.98,"wait_mean_load":13.98,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216208}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":161401,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestCreateFromAnElevatedGCRecordsTheStart VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)\n  TestCreateRefusesBeforeScanningWhileAnElevatedSessionCouldSurvive VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)\n  TestTheElevationFenceCoversAProviderThatCannotScan VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/session)\n  platform_logs: windows dir=/var/tmp/gc-deploy-ga-0ha6zgl7.q7ci053x/platform-source logs=1 logs_with_results=1\n  platform_log: windows Windows_lane___native_tests__windows-native.log sha256=176db4ff2466e6384ef6d9755cbbadeb0de8e0a808a7340ae5d711eaf603f8fc\nGATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0ha6zgl7.c3/evidence
