# Release gate: native Windows provider config parity

**Verdict:** **PASS**

bead: ga-al8yoeq3; build: ga-dio5jg1p; review: ga-53x4jbpt (PASS).
DEPLOY_MODE: remote. Publication uses deploy/ga-al8yoeq3-gate; source branch is provenance only.
reviewed_commit: d9c95c527a4bcab78f1d6b116839f454dea0f6b9
gate_base: 4a2600064acc0f9c7a5293b2913364d1589cd861
gate_head: d9c95c527a4bcab78f1d6b116839f454dea0f6b9
gate_merge: 054a0b457768e1ca85f88ce8f333edc9ff72dfe2
gate_tree: ff6685967a74873f5e731d7bb36c0189ee02012d
merge_state: clean (origin/main@4a2600064acc0f9c7a5293b2913364d1589cd861)
gate_base_kind: current-tip
merge_validation: clean merge result built and vetted here; later base movement belongs to PR CI and the merge authority. No deployer rebase/conflict resolution.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Fresh review ga-53x4jbpt binds exactly this source; no carryover or reviewer-added tests. |
| 2 | Acceptance | PASS | Original behavior and rework P1-P6 checked: actual INIT landing, exact ordered-pair pin blob, single declarations/marker/row, authorized validator adaptation only, unchanged text-helper moves, three Linux script oracles plus mirror guard PASS by name, independent Windows source type-check with positive control. |
| 3 | Full suite and CI coverage | PASS | 161989 PASS / 0 FAIL / 618 SKIP; five fresh remote phases, all 16 native floor steps exit0; four owned tests verified. All 6 required leaf jobs accounted below. |
| 4 | High findings | PASS | Fresh review has no open HIGH findings. Reviewer records an inherited minor script-parity limitation. No PR exists at evaluation. |
| 5 | Clean branch | PASS | Merge scratch and assigned worktree clean before this sole record. Publication verifies reviewed ancestry, only the record commit, and clean final worktree. |
| 6 | Merge/build | PASS | Evaluated first; clean merge onto pinned base; 1511 farm build/nogo targets succeeded, no local fallback. Scratch commit hooks off. |
| 7 | Single theme | PASS | Six paths under cmd/gc implement native provider config classification and child shared-server pin parity with the shell script. |

## Acceptance and limits

INIT PR9699 landing 5a116077c50686361ff62b0102d9ed746a95f45a is ancestor of base and source. Pin helper is unchanged blob663738a56430365bf318f42503d8e51d65842608 at base/source/merge: ordered BEADS_DOLT_SHARED_SERVER=0 then BD_DOLT_SHARED_SERVER=false. One declaration, marker and pinned row; one isRegularFile in config.go and isDirectory in init.go, neither in windows.go. Dead helpers absent; normalizeDoltModeText, trimPOSIXSpace and yamlCommentTail moved unchanged. Script, contract reader, pin helper, complexity baseline and guard checker unchanged.

Validator reference 7c6a97d77199e3f7185368e83fea7fa1a82c95bd differs only by authorized pair iteration. Linux oracles execute the real script for config precedence, nested direct-external classification, pin parsing and child environment, including ambient-proxy negative. Windows caller uses the child environment setter. Linux/macOS production behavior unchanged. BUILD regenerated and independently drift-checked.

P6: go/packages Windows/amd64 CGO0 Tests:true source type-check at pinned base and merge: all three roots0 errors and dependency packages with errors0. Deliberate type error and duplicate declaration were detected in a throwaway control. Nothing ran on Windows; no clean Windows build or runtime proof.
windows_typecheck_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=93.63 run_max_load=105.13 run_mean_load=99.96 run_readings=4 wait_first_load=33.65 wait_max_load=93.63 wait_mean_load=65.10 wait_readings=21 read_errors=0

Old ga-8ragic0x source/review/stopped run supplies no credit. Fresh complete gate binds the new reviewed source on an INIT-containing base. docs/PROJECT_MANIFEST.md absent; supplied criteria and repository release-gate conventions govern.

## Test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 161989 PASS / 0 FAIL / 618 SKIP
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/remote/logs
waiver_ref: none
failure_attribution: none (no suite failures)
heavy_mode: none (classifier exit0)
ci_lane_run: n/a (no CI-config diff; no pre-PASS PR)
platform_lane_log: n/a (no Windows-tagged owner)
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"

runtime_setup: wrapper Podman ping OK. DOCKER_HOST=unix:///run/user/1000/podman/podman.sock, TESTCONTAINERS_RYUK_DISABLED=true and BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 passed together. Tracked Go image matches inspected; no runtime container image pin. Disposable views/isolation wrapper used, pass-through reported; pinned bd v1.3.4 ref7ef2fd05e, fleet PATH unchanged.

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.jEjJJWjM --base 4a2600064acc0f9c7a5293b2913364d1589cd861 --bead-json /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence; detached, exit0. Own-code pre-PR provenance; no invented PR/platform record.
Five phase flags as executed:
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

test_exec_bep: unit: 429/429 fresh remote PASSED; acceptance: 25/25 fresh remote PASSED; integration-packages: 87/87 fresh remote PASSED; integration-full: 16/16 fresh remote PASSED; integration-latency: 1/1 fresh remote PASSED; every result remote, uncached, attempt1 and in its phase window, no transport/errors. Exact commands, rbe_state, admission, farm_test_seconds, fallback_reason, skip_inventory, owned_topup, floor_topup, latency_leg and delta_gate are in compact canonical evidence below. Delta shadow chose full, no narrowing.

All 16 native floor steps exit0, complete=true; per-job logs retained. Complementary latency split keeps full coverage; latency results judged only in clear-probe lane.
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 35.83
run_max_load: 36.95
run_mean_load: 34.8
run_readings: 10
wait_first_load: 77.88
wait_max_load: 77.88
wait_mean_load: 59.44
wait_readings: 21
read_errors: 0
diff_tests_executed:
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/remote/logs logs=574 logs_with_results=505
test_counts: PASS=161989 FAIL=0 SKIP=618
  (top-level result lines, column 0, summed over the 574 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-13.log floor-14.log floor-15.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestNativeBdConfigValueFollowsTheScript PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-2bde55fab377f50b4739.log)
  TestNativeBdProviderMirrorsTheScript PASS (integration-packages-b72a67a2f9444af705e3.log, unit-637c74c578a2b17fc654.log)
  TestNativeBdScopeClassificationFollowsTheScript PASS (integration-packages-568812e4d525bdd1f974.log, unit-4d20b3d28497f844aa39.log)
  TestNativeBdSharedServerPinFollowsTheScript PASS (integration-packages-75f7330b9b673df65e4f.log, unit-2ef13e1b6898c5544764.log)
GATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name
unit_owned_cases: TestNativeBdConfigValueFollowsTheScript: 204 subtests PASS, 0 FAIL/SKIP; TestNativeBdScopeClassificationFollowsTheScript: 55 subtests PASS, 0 FAIL/SKIP; TestNativeBdSharedServerPinFollowsTheScript: 32 subtests PASS, 0 FAIL/SKIP; TestNativeBdProviderMirrorsTheScript: 20 subtests PASS, 0 FAIL/SKIP

skip_justification: 676 retained SKIP events, 321 sites, missing0, --site all UNCHANGED. 91 complete package/tag import closures over 42 skipping packages, missing0. Shared/helper hunks answered; conservative reach cmd/gc. Same-target/profile pinned-base controls: cmd/gc unit //cmd/gc:gc_test: 189 pre-existing; cmd/gc integration-packages //cmd/gc:gc_test: 68 pre-existing; cmd/gc unit //cmd/gc:gc_sim_exec_test: 4 pre-existing; cmd/gc native-floor: 36 pre-existing. All compared rows pre-existing with same reasons; new0/reason-changed0/diff-owned0/no-reason0/unjudged0. Other unchanged sites are outside changed-input/shared-hunk reach. Raw manifests, reasons, explain blocks and import commands retained.
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a05, head rbe-a00)
base_control_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=601 wait_timed_out=1 run_start_load=23.12 run_max_load=24.00 run_mean_load=23.39 run_readings=2 wait_first_load=22.94 wait_max_load=32.95 wait_mean_load=27.48 wait_readings=21 read_errors=0

## Fast lanes and required CI

format_lane: fresh-tree-run.sh -- gate-base.sh run -- run-pinned-lint.sh -- make fmt-check; exit0, pin2.14.0.
policy_lane: fresh merge view; gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; shell guards check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary; all exit0.
drift_lane: separate fresh view, make bazel-sync then git diff --exit-code; exit0, no drift. All fast lanes ran before suite.
complexity_zero_growth: clauseii, base exit2, merge exit2, identical rows SHA2566273c17423539be59abf1c80d7a080642f2dd7ff36dba5b599ab0cc839d43b6d; pinned complexity-diff no threshold changes, no new/regressed/deleted rows; baseline untouched.
build_cmd: gate-step-run.py -- isolated-test-run.sh --bead ga-al8yoeq3 -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0,1511 targets.
check_hooks: make check-hooks exit0, .githooks active; normal staged record hook and publish guards still required.

ci_cross_compile_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=25.98 run_max_load=32.05 run_mean_load=30.31 run_readings=7 wait_first_load=22.73 wait_max_load=67.17 wait_mean_load=42.24 wait_readings=61 read_errors=0

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.jEjJJWjM 4a2600064acc0f9c7a5293b2913364d1589cd861 d9c95c527a4bcab78f1d6b116839f454dea0f6b9 origin; exit0; workflow_blob=21ed97d172fdb7a3a18e353cb548fe3cd7976cf5; 6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting: runner-policy | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-al8yoeq3.m66awgmo/ci-required/runner-policy-execution.json; /var/tmp/gc-deploy-ga-al8yoeq3.m66awgmo/ci-required/runner-policy-evidence.txt
ci_required_accounting: changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.jEjJJWjM 4a2600064acc0f9c7a5293b2913364d1589cd861 d9c95c527a4bcab78f1d6b116839f454dea0f6b9 origin; exit0; /var/tmp/gc-deploy-ga-al8yoeq3.m66awgmo/ci-required/closure.txt
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
ci_required_accounting: pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
ci_required_accounting: windows-lane | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-al8yoeq3.m66awgmo/ci-required/windows-lane-execution.json; /var/tmp/gc-deploy-ga-al8yoeq3.m66awgmo/ci-required/windows-lane-evidence.txt
ci_required_accounting: windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows from runner-policy; Windows/amd64 CGO0 native test and selector import closure checked, no changed input reached; /var/tmp/gc-deploy-ga-al8yoeq3.m66awgmo/ci-required/windows-reach.json
windows_reach: credential-provider-windows none, exit0. Native job's own Windows/amd64 CGO0 test-binary closure over allowlist, Windows-only list and selector reaches no changed input, exit0. Runner expressions resolve to runner_windows; this proves no execution of cmd/gc.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
PR CI / required and each deferred job must succeed on the published head before merge. PASS authorizes PR-open; merge authority is MPR.

ancestry_scope: stack-aware guard exit0 for ga-al8yoeq3, ga-dio5jg1p and ga-53x4jbpt; no stack, denylisted path or unrelated ancestor. Isolated branch created at exactly the reviewed source. Normal origin dry-run exit0, 311/311 pre-push targets pass; PUSH_REMOTE=origin.

## Retained evidence

Full execution retained: 6083 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/execution.json; SHA256 25d1cc32bfae2f97c42f1e1fe5bc3eca071b4af07a4fa733cefcbe03d4988332.
Full farm phase and BEP proof retained: 107 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/remote-phase-proof.json; SHA256 5eafc9af59d50dbb3b2b2f83d18bb8df7d1c443ea748a286a4baac2e074d5dcc.
Full floor commands and logs retained: 1074 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/remote/floor-topup.json; SHA256 61fb781bf21045bbeb3bd1fa1e9c61451cc0c20c124a2d1fa74fb058e8ce6801.
Full by-name results retained: 10 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/test-evidence-final.txt; SHA256 024dd1f90ab13563587f7cb7e330a5eb7489dafe3e93cc9687bdbd0c4ce75899.
Full owned unit cases retained: 102 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/unit-owned-detail.json; SHA256 bfab2f06193b886dccea62dbf7b8ecc9ef9e3c25ef60d4990906a1c1ee7ba53d.
Full acceptance predicates retained: 72 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/acceptance-static.json; SHA256 97b05a9fe495b2d40a5b8340d89fbf120e93b8eb90b2acd96302af3f169807f3.
Full Windows source type-check retained: 76 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/windows-typecheck-proof.json; SHA256 7db46e6638982567b7f6acc0cb701b682a7d638ad075f0217aa70d0ee5433d73.
Full skip inventory retained: 5473 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/skip-inventory-audit.json; SHA256 3fac3e2a04d1a75174a29a7d0d548e93b5fd23660a3d164880292f23d9848cc8.
Full skip sites retained: 321 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/skip-sites.txt; SHA256 b544f379dbd2030a4ebce4b19117d67275da1e52c45573fa45492745d2060c83.
Full test-binary import closures retained: 6523 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/skip-reach-audit.json; SHA256 6cdb98f25f873a37489e4f03d79e43033c785b21f6c259cff15f0a71f1046ab8.
Full additional BUILD tag closures retained: 777 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/tag-reach-supplement.json; SHA256 0549638a33261c0a7b53ae2146ef25a5e1838b3470117bc33e9b257d2599e7d6.
Full pinned-base controls retained: 146 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/skip-comparison-proof.json; SHA256 60ff20835b8029442ffdbe9ae91dce29b17de0c76bdb49c1d55a661460df9800.
Full CI accounting retained: 83 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/ci-required/accounting.json; SHA256 73e84df55aa732eccef0475e5fa70db4feac3437a7515e0d17040d8033b5ea55.
Full complexity retained: 9 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/complexity-proof.json; SHA256 faea9f1ec0c900b2cf0acd836905246d1e3ce09d0c099175b17f772db4408499.
Full build retained: 112 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/build-evidence.txt; SHA256 6903730fa789dc64f2d5350f697ce73ace34dfc0e48891d73b65c0e4167d4a43.
Full fast lane retained: 234 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/fast-evidence.txt; SHA256 d16929e3abf8438238c4376db19f8d9753e24c50ba37b110255d4f8ef9a97d70.
Full native BASE output and load retained: 12 lines; /var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/deploy-audit/base-native-evidence.txt; SHA256 e12e16ced4ec8ccc9a72adbb0121db4f20141deaec715ea9293fe304b30627fd.

## Compact canonical execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/remote","gate_base":"4a2600064acc0f9c7a5293b2913364d1589cd861","gate_head":"d9c95c527a4bcab78f1d6b116839f454dea0f6b9","admission":{"class":"remote","floor_gib":25.0,"free_gib":48.22540283203125,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"4a2600064acc0f9c7a5293b2913364d1589cd861","head":"d9c95c527a4bcab78f1d6b116839f454dea0f6b9","merge":"054a0b457768e1ca85f88ce8f333edc9ff72dfe2","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"949a0199a357a21df20801d9b41b2541e55f13b1b72c3a5105d5c221d1cba3c1"},"test_exec_bep":{"unit":{"results":429,"remote_executed":429,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":14736.085,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":60.128,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=46.80 load5=90.50 load15=52.24 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=46.80 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.55 81.55 50.65 8/884 56149"],"window":{"readings":8,"max_load1":"46.80","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-al8yoeq3.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":35.83,"run_max_load":36.95,"run_mean_load":34.8,"run_readings":10,"wait_first_load":77.88,"wait_max_load":77.88,"wait_mean_load":59.44,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216208}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":161989,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestNativeBdConfigValueFollowsTheScript PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-2bde55fab377f50b4739.log)\n  TestNativeBdProviderMirrorsTheScript PASS (integration-packages-b72a67a2f9444af705e3.log, unit-637c74c578a2b17fc654.log)\n  TestNativeBdScopeClassificationFollowsTheScript PASS (integration-packages-568812e4d525bdd1f974.log, unit-4d20b3d28497f844aa39.log)\n  TestNativeBdSharedServerPinFollowsTheScript PASS (integration-packages-75f7330b9b673df65e4f.log, unit-2ef13e1b6898c5544764.log)\nGATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name\n"}
```
