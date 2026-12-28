# Release gate: Sling Windows bead-ID refusal tests

**Verdict:** **PASS**

bead: ga-5kulur11; build: ga-8493vzq8; review: ga-5b1cvkrn (PASS).
DEPLOY_MODE: remote; PUSH_REMOTE: origin; PR: https://github.com/gastownhall/gascity/pull/9726.
reviewed_commit: f1517d61313146620175c487185cfed23d7c6af6
gate_base: bc42587ab1ec4e00bef0381d8b89f2b376feb0e9
gate_head: f1517d61313146620175c487185cfed23d7c6af6
gate_merge: 1622ceab1b8d8e2f78b9e169307f4605f9761a40
gate_tree: be3f453c1f577762324b1d3bad4b2a8e54476846
merge_state: clean (origin/main@bc42587ab1ec4e00bef0381d8b89f2b376feb0e9)
gate_base_kind: current-tip
merge_validation: C6 built the clean merge tree with Bazel/nogo; PR CI and MPR's exact-head merge procedure validate later base movement. No rebase or conflict resolution was performed.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-5b1cvkrn reviewed exactly f1517d61313146620175c487185cfed23d7c6af6; no carryover or reviewer-added tests. |
| 2 | Acceptance criteria | PASS | Credited fixture repair equals its recorded source; three ordered lists include Sling once; test.txt remains untouched. Real PR native log has both required names PASS, package ok, CGO0, no FAIL/SKIP, and job 226 seconds <900. |
| 3 | Full tests and CI coverage | PASS | Canonical full suite: 161233 PASS / 0 FAIL / 618 SKIP; five fresh remote phases; all 16 native floor steps exit0. One diff-owned Windows test verified by name; Query is an additional required control. All six required CI leaf jobs accounted below. |
| 4 | Open high-severity findings | PASS | Live PR review/threads read immediately before recording: no reviews or threads; author quad341; no contributor engagement. |
| 5 | Final feature branch clean | PASS | Source HEAD matched the reviewed commit and git status --porcelain was empty before creating this sole gate record. Publication must leave only this record commit and a clean worktree. |
| 6 | Merge state and build | PASS | Evaluated first: clean merge onto pinned origin/main, 1511 Bazel build/nogo targets succeeded, exit0; scratch commit created with hooks off. |
| 7 | Single feature theme | PASS | Four source files form one change: compile the Windows fixture and select its two refusal tests in the native Windows lane. No production behavior or independent theme. |

## Acceptance and scope

The architect's CONTRACT NOW supersedes the older whole-package proposal: add ./internal/sling to build.txt, test-build.txt, and test-windows-only.txt; test.txt is unchanged. The native selector exercises the two Windows-only tests only. This gate makes no whole-package Windows claim. The separate SQLite Windows issue and later whole-package admission remain separate work.

The fixture file is byte-identical to resolved credited commit 712e30c06941fdd2dd7c6913bcb7f123e506d4d7 and the source commit gives credit. Upload-artifact, the job-level CGO_ENABLED=0 pin and the selector were verified in the pinned base. All three lists are sorted and unique. The reviewed commit resolved through Git; its provenance branch was never a push target. The ancestry scope guard exited0 for ga-5kulur11, ga-8493vzq8 and ga-5b1cvkrn; stack_info is empty; no .claude paths. No project manifest exists at docs/PROJECT_MANIFEST.md in this tree; the supplied release criteria and repository release-gate conventions govern this record.

## Test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: none
test_counts: PASS=161233 FAIL=0 SKIP=618
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/remote/logs
waiver_ref: none
failure_attribution: none (no suite test failures)
heavy_mode: none (classifier exit0)
delta_gate: shadow; full; no-prior-record; bead_has_no_gc.regate_of; no narrowing applied.
test_bd: v1.3.4; resolved/pinned binary /home/jaword/.local/bd-versions/v1.3.4/bd; ref check matched 7ef2fd05e; fleet PATH unchanged.
runtime_setup: isolation wrapper Podman ping OK; DOCKER_HOST=unix:///run/user/1000/podman/podman.sock, TESTCONTAINERS_RYUK_DISABLED=true and BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 were passed together. Fresh-tree wrappers used; pass-through mode was reported on the disposable trees. Canonical test-environment construction and hermetic remote execution supply the test environment.
image_pin_scan: canonical Go-source matches inspected; no runtime image constructor or container import pin to pre-pull (the one match is a static manifest assertion).
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.2MbemkSm --base bc42587ab1ec4e00bef0381d8b89f2b376feb0e9 --bead-json /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/bead.json --pr-json /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/pr.json --owned /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/diff-owned.txt --platform-logs windows=/var/tmp/gc-deploy-ga-5kulur11.K6Kfy7Jf/platform-source --run-dir /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence; detached via gate-detached-run.sh, exit0.
Five phase flags as executed (all exit0):

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

Phase commands: unit = make -k check (bazel test //... and shell guards); acceptance = bazel test $BAZEL_FLAGS --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests; integration-packages = bazel test $BAZEL_FLAGS --config=integration //test:integration_packages; integration-full = bazel test $BAZEL_FLAGS --config=integration --test_arg=-test.v --test_arg=-test.skip='^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$' //test/integration:integration_test; integration-latency = bazel test $BAZEL_FLAGS --config=integration --test_arg=-test.v --test_filter='^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$' --test_sharding_strategy=disabled --run_under='<gate-farm-probe.sh body> 50 600 10' //test/integration:integration_test. The latency split is the prescribed complementary full coverage; both budget tests PASS under a clear probe, attempt1, 11 load readings, max48.88, zero readings over50.

test_exec_bep: unit429/429, acceptance25/25, integration-packages87/87, integration-full16/16, integration-latency1/1 remote-executed; every result PASSED; all windows valid; cache-local=0/cache-remote=0/other=0/retry=0; transport_failure=false.
rbe_state: rc marker present; kill switch absent; certificate notAfter Jan9 2027 20:13:22 GMT; gated-tree and origin/main worker-env hashes both 54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72.
native_floor: all16 commands exit0, complete=true; remote slot released before native floor; retained floor-topup.json records exact commands and per-job logs.
floor_load: threshold15 waited600s timed_out=1 start41.91 max40.2 mean36.3 readings10; wait-first90.69 max90.69 mean68.99 readings21; read_errors0. Ordinary bounded soft wait; not a heavy-path exemption.

diff_tests_executed: TestSlingBatchRefusesAChildIDCmdExeWouldRead VERIFIED (windows), native log line574; Query control TestSlingQueryRefusesABeadIDCmdExeWouldRead PASS line572; ok github.com/gastownhall/gascity/internal/sling line576. The batch test is the sole owner; changed import is a SHARED-HUNKS entry. Linux excludes the Windows file under all tag sets; compile-only evidence was not substituted for execution.
acceptance_by_name: gate-test-evidence.py exact-name readers exit0 for the one owner and the two-name acceptance set.
platform_lane_log: run=46960290458 attempt=1 job=Windows_lane___native_tests#143746449001 conclusion=success head_sha=f1517d61313146620175c487185cfed23d7c6af6 base_sha=5a116077c50686361ff62b0102d9ed746a95f45a artifact=windows-lane-test-f1517d61313146620175c487185cfed23d7c6af6-1#15649546835 file=Windows_lane___native_tests__windows-native.log sha256=76063810595fe5195871796146b4ac39dc3ba9c8b030337677dc00aaec6af95f
native_header: head=f1517d61313146620175c487185cfed23d7c6af6 merge=3c07aa6e7d9d31243e5af5580d5508bb55bb6675 go=go version go1.27.4 windows/amd64 GOFLAGS= cgo=0
native_job_duration: 226s (limit900); cross_compile_job_duration: 51s; both success; native log FAIL=0 SKIP=0.
publication_check: after this record-only commit is pushed, fetch this PR's own new-head artifact and verify both names, header CGO0, zero FAIL/SKIP, package ok and <=900s before making it ready or posting clearance. Keep that final-head proof in retained evidence and bead notes; do not change source code or create an endless record-SHA cycle.

## Skips and fast lanes

skip_justification: 676 retained SKIP events across321 unique sites were checked with --site; missing sites0. Test-binary import closures computed for85 package/tag combinations over42 skipping packages, missing closures0. Changed import/shared-hunk reach is conservatively handled for cmd/gc and internal/api. Same-profile pinned-base controls find all cmd/gc unit189/integration68/simulation4/native36 and API unit3 pre-existing with the same reasons; API integration has no skips. New0/reason-changed0/diff-owned0/no-reason0/unjudged0. Every remaining site is unchanged and outside all changed-input and shared-hunk reach. The inventories, raw logs, SHA256 manifests, compare output and all closure commands are retained, rather than pasted here.

COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a04, head rbe-a08)

base_control_load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=56.11 run_max_load=69.30 run_mean_load=62.84 run_readings=5 wait_first_load=30.39 wait_max_load=56.11 wait_mean_load=35.33 wait_readings=21 read_errors=0
base_control_setup: API attempt1 refused before any tests because evidence directory permissions were0755; attempt2 lacked explicit GC_CITY_ROOT in the detached environment and also ran no tests. Corrected attempt3 (0700, explicit environment) passed all6 remote shards, then all3 skip comparisons. These are setup corrections; no failed test was attributed or rerun to get green.

policy_lane: /home/jaword/projects/gc-management/packs/actual/deployer/scripts/gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary; exit0. Lint ran through gate-base.sh run at the pinned base; all four shell guards ran in a fresh merge view.
format_lane: fresh-tree-run.sh -- gate-base.sh run -- run-pinned-lint.sh -- make fmt-check; exit0.
drift_lane: fresh-tree-run.sh -- bash drift.sh (make bazel-sync; git diff --exit-code); exit0, no generated/BUILD drift.
complexity_zero_growth: clause(ii), make complexity-check exit2 at base and merge, byte-identical 282-row outputs SHA256 6273c17423539be59abf1c80d7a080642f2dd7ff36dba5b599ab0cc839d43b6d; no baseline file edits. Pinned make complexity-diff: no threshold changes, exit0. This is the documented zero-growth PASS, not a waived failure.
build_cmd: gate-step-run.py -- isolated-test-run.sh --bead ga-5kulur11 -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0 (1511 targets,53.615s).

## Required CI coverage

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.2MbemkSm bc42587ab1ec4e00bef0381d8b89f2b376feb0e9 f1517d61313146620175c487185cfed23d7c6af6 origin; exit0; workflow_blob=21ed97d172fdb7a3a18e353cb548fe3cd7976cf5; 6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting: runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46960290458/job/143746065468
ci_required_accounting: changes | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46960290458/job/143746448860
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
ci_required_accounting: pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
ci_required_accounting: windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46960290458/job/143746448839
ci_required_accounting: windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46960290458/job/143746449001
ci_lane_run: https://github.com/gastownhall/gascity/actions/runs/46960290458 PASS DRAFT-PR-triggered pre-PASS at f1517d61313146620175c487185cfed23d7c6af6; CI-config inputs are the three changed lists read by these two jobs. This is the actual PR run, not the reviewer's scratch run.
windows_reach: credential-provider-windows none (exit0); Windows lane / native tests reaches internal/sling/beadid_windows_test.go and reads the changed test-windows-only.txt, measured via its own actual Windows job. The linux/non-linux runner expressions were followed to runner-policy's outputs.
deferred_to_pr_ci: none
not_covered: none
host_gaps: none

## Retained evidence

Full execution.json retained: 6083 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/execution.json; SHA256 8a2df78ac1d14b6b4bb1ab8cbd2d209d498214f9cccfb8d1538d792140975528.
Full floor top-ups retained: 1074 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/remote/floor-topup.json; SHA256 6d503d2a373c02013d2fc323649d0b47083921e96ce3c9d22da65a3eeef318e3.
Full skip inventory and site proofs retained: 5473 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/skip-inventory-audit.json; SHA256 ff1c68ddb362c9106e1fe170c4a70cbdfda43cc1137242c1f48968da13bd3862.
Full skip sites retained: 321 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/skip-sites.txt; SHA256 b544f379dbd2030a4ebce4b19117d67275da1e52c45573fa45492745d2060c83.
Full import reach and shared-hunk proof retained: 5600 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/skip-reach-audit.json; SHA256 9a3c10313b2541c1689d051c123ebcda11bd29f00376f3409fabe3f1fae8ca93.
Full skip accounting retained: 27 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/skip-accounting-proof.json; SHA256 7eed2ee81ecd9949af1a4144bcdc03dabd8e69103b4d79617eed17ec25be0117.
Full base and head log manifests and comparisons retained: 1552 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/skip-comparison-proof.json; SHA256 78503da6157f18cf6cf1f3fa711eff9983f04d2d1e7bd17877df602f564661b7.
Full API base comparison retained: 36 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/skip-comparison-api-proof.json; SHA256 39c9b8665f2e1965404a2f9a2d6702ddecbd27e0e1ad7dab82d767e1f20c67d4.
Full by-name reader output retained: 9 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/test-evidence-final.txt; SHA256 3bae02b5e261422886e9d72b5470b7c25f5205713fde66b6cc336a42c44b39b7.
Full native Windows proof retained: 257 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/native-source-proof.json; SHA256 b071fcc1a065c4523c0a9e9e6d952b25fec8af33509b10825509bf03bc019bdd.
Full CI required accounting retained: 108 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/ci-required/accounting.json; SHA256 4e671744411ef1dd63d4fc644e5e86f3da56a7e5c19f1c9567e91abb9c6fe0df.
Full complexity zero-growth proof retained: 9 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/complexity-proof.json; SHA256 faea9f1ec0c900b2cf0acd836905246d1e3ce09d0c099175b17f772db4408499.
Full build output retained: 113 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/build-evidence.txt; SHA256 38d1157bcf358ee8776a0822a98c8fde5e59157a168ba07a6f27a55e1f6c628f.
Full fast-lane output retained: 157 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/fast-evidence.txt; SHA256 08250f6c9537585af88bff296c489681e81e2f4a1cbfdf8ca245e1ab69112509.
Full native base output and host-load evidence retained: 13 lines; /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/deploy-audit/native-base-evidence.txt; SHA256 acdd28d81b78364b77afb93ac564456d9e97a169498318a3337153651ab39d64.

## Compact canonical execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/remote","gate_base":"bc42587ab1ec4e00bef0381d8b89f2b376feb0e9","gate_head":"f1517d61313146620175c487185cfed23d7c6af6","admission":{"class":"remote","floor_gib":25.0,"free_gib":57.822208404541016,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"no-prior-record","detail":"the bead has no gc.regate_of","applied":false,"base":"bc42587ab1ec4e00bef0381d8b89f2b376feb0e9","head":"f1517d61313146620175c487185cfed23d7c6af6","merge":"1622ceab1b8d8e2f78b9e169307f4605f9761a40","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"d5971b52e99c423e90ae1f2274d545a13d383bb7c3b584156c4ef16de9db87ff"},"test_exec_bep":{"unit":{"results":429,"remote_executed":429,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":13059.769,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":98.256,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=45.54 load5=65.95 load15=39.00 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=11 max_load1=48.88 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 48.13 62.41 39.72 55/1758 59554"],"window":{"readings":11,"max_load1":"48.88","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":41.91,"run_max_load":40.2,"run_mean_load":36.3,"run_readings":10,"wait_first_load":90.69,"wait_max_load":90.69,"wait_mean_load":68.99,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216206}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":161233,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestSlingBatchRefusesAChildIDCmdExeWouldRead VERIFIED (windows) (Windows_lane___native_tests__windows-native.log; package github.com/gastownhall/gascity/internal/sling)\n  platform_logs: windows dir=/var/tmp/gc-deploy-ga-5kulur11.K6Kfy7Jf/platform-source logs=1 logs_with_results=1\n  platform_log: windows Windows_lane___native_tests__windows-native.log sha256=76063810595fe5195871796146b4ac39dc3ba9c8b030337677dc00aaec6af95f\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-5kulur11.c3/evidence
