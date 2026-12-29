# Release gate: Windows order snapshots and snapshot-directory locking

**Verdict:** **PASS**

Evaluated: 2026-11-30T01:47:58.813496+00:00. Bead: ga-82j7m6q3.
deploy_mode: remote; push_remote: fork; base_branch: main
gate_head: 5ed47669666a3501343b1ad702dc346d17bef1b6
gate_base: 8b1c5045e04840631575ac0d9d7f3634ba530e74
merge_head: 2c8e05556ed53de3e06ec6b071b47ec151f4eac0
merge_tree: d6e72c698fbf8aed0826b0110b1b1c4b6fa11874
merge_state: clean (origin/main@8b1c5045e04840631575ac0d9d7f3634ba530e74)
gate_base_kind: current-tip
merge_validation: clean merged result built and tested at the pinned base; MPR validates the eventual exact head/base before merge.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-5oopx4vq is closed PASS at the resolved reviewed source; build bead ga-d4vh6kkq. No carryover or reviewer-added-test substitution. |
| 2 | Acceptance criteria met | PASS | Both Unix-only sites present in the pinned control and replaced through the existing helpers. Same snapshot lock file, open flags, 0600 mode, nonblocking exclusive lock and refusal text; explicit release then close. All five new tests pass by name. Controlled Windows diagnostics and zero complexity growth are recorded below. Windows ownership facts are source-derived. |
| 3 | Tests pass | PASS | Canonical full suite: 160042 PASS / 0 FAIL / 618 SKIP; all five owned tests PASS. 555 uncached remote actions, attempt one, valid phase windows; native floor 16/16 commands rc0; dedicated latency lane PASS under clear probe. Every skip site and all six CI leaves accounted. |
| 4 | No unresolved HIGH review findings | PASS | Source reviewer records no style, security or spec blocker. No existing PR or contributor engagement at source preflight. |
| 5 | Final branch clean | PASS | Reviewed/merged source trees clean; only this record is added for publication. The isolated deploy branch is checked clean after its record commit, before push. Prior untracked records were hash-verified into retained storage outside this checkout. |
| 6 | Merge state, build and vet | PASS | Clean merge at the pinned base. C6 fresh-tree Bazel build --config=remote-exec --noremote_local_fallback --keep_going //... rc0; default nogo also passes in the policy lane. |
| 7 | Single feature theme | PASS | Exactly six cmd/gc paths, two commits citing the same build bead: Windows portability of order snapshots and snapshot-directory locking. Ancestry scope check passes; no stack or internal-doc contamination. |

tests_green: true
test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-82j7m6q3 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-82j7m6q3.BJy6mLHG --base 8b1c5045e04840631575ac0d9d7f3634ba530e74 --bead-json /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/bead.json --owned /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/owned.tsv --run-dir /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/c3-run/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=160042 FAIL=0 SKIP=618
test_log_dir: /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/c3-run/evidence/remote/logs
test_exec_bep: {"unit":{"results":427,"remote_executed":427,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":15,"remote_executed":15,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
farm_test_seconds: 12834.701
admission: {"class":"remote","floor_gib":25.0,"free_gib":54.04825973510742,"waited_seconds":0.001,"cap":2}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none
heavy_mode: none
owned_topup: none; all five owned tests passed in unit and integration-packages
floor_topup: complete; 16/16 commands rc0; remote slot released before floor
latency_leg: attempt1 PASS under clear probe; both budget tests PASS; max_load1=43.47 threshold50 over_threshold0
skip_inventory: 604 farm rows + 72 native rows; 319 unique unchanged source sites
skip_justification: every skip site/function is unchanged. The one SHARED-HUNKS entry only adds os and os/exec imports to order_exec_escaped_groups_test.go, with no initializer/state; no HELPER-HUNKS. All changed production paths are in package main cmd/gc. Computed test-binary import closures delimit its reach; reachable cmd/gc skips reproduce at the pinned base in their own phase/native configurations. Other skips are existing platform, provider capability, opt-in, fixture or external-tool gates; native floor attempted every environment-absence selection.
failure_attribution: none; no failed test or lane
policy_attribution: none
waiver_ref: none
platform_lane_log: n/a (no Windows-tagged diff-owned test)
policy_lane: separate fresh tree -> gate-base.sh run -> run-pinned-lint.sh -- make lint; rc0
format_lane: separate fresh tree -> gate-base.sh run -> run-pinned-lint.sh -- make fmt-check; rc0
drift_lane: separate fresh tree -> make bazel-sync; git diff --exit-code and full untracked status empty; rc0
ci_lane_run: n/a (no CI-config diff)
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-82j7m6q3.BJy6mLHG 8b1c5045e04840631575ac0d9d7f3634ba530e74 5ed47669666a3501343b1ad702dc346d17bef1b6 fork; rc0; workflow_blob=fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612; 6 LEAF jobs
windows_reach: none for windows-lane-test; computed from its own Windows allowlist, 10 module packages
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
delta_gate: shadow; decision full; reason not-gate-pr; applied false

test_runner_city_commit_at_launch: 1aac2c1b1eace575f7c62664a79cd96e849f00f5
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 14.1
run_max_load: 16.71
run_mean_load: 15.6
run_readings: 8
wait_first_load: 14.1
wait_max_load: 14.1
wait_mean_load: 14.1
wait_readings: 1
read_errors: 0

The load fields above describe the native floor; remote phases have no host-load wait. Additional CI/acceptance/control load telemetry remains in the retained command logs. A bounded wait timeout is recorded, never treated as a waiver.

Canonical phase commands (all rc0):
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/c3-run/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/c3-run/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/c3-run/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/c3-run/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/c3-run/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/c3-run/evidence/remote/logs logs=571 logs_with_results=503
test_counts: PASS=160042 FAIL=0 SKIP=618
  (top-level result lines, column 0, summed over the 571 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-13.log floor-14.log floor-15.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+56 more)
diff_tests_executed:
  TestEscapedOrderGroupsWithWindowsProcessRecords PASS (integration-packages-830685c60d0c2dd88567.log, unit-d9e667428f972d067bd3.log)
  TestLockSnapshotDirIsReleasedByClose PASS (integration-packages-75af79934639abaae69c.log, unit-3d6d3036a2f5902472b5.log)
  TestLockSnapshotDirPreservesOpenError PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-637c74c578a2b17fc654.log)
  TestLockSnapshotDirUsesSnapshotLockFile PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-27b23e708b477fce4dad.log)
  TestSnapshotEscapedOrderGroupsWithWindowsProcessRecords PASS (integration-packages-b72a67a2f9444af705e3.log, unit-fd986cf5bab8709b8d45.log)
GATE_TEST_EVIDENCE_RESULT ok: 5 diff-owned tests verified by name
```

ci_required_accounting: runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; rc0; log=/var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/runner-policy.log
ci_required_accounting: changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-82j7m6q3.BJy6mLHG 8b1c5045e04840631575ac0d9d7f3634ba530e74 5ed47669666a3501343b1ad702dc346d17bef1b6 fork; rc0; log=/var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/ci-required-triggers.txt
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
ci_required_accounting: pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
ci_required_accounting: windows-lane | LOCAL-PASS | bash /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/windows-lane.sh; rc0; log=/var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/ci-result.txt
ci_required_accounting: windows-lane-test | DEFERRED-TO-PR-CI | non-linux-runner

Independent Windows type-check (not a native run or a clean Windows build):
```json
{
  "result": "PASS",
  "base": "8b1c5045e04840631575ac0d9d7f3634ba530e74",
  "merge_head": "2c8e05556ed53de3e06ec6b071b47ec151f4eac0",
  "windows_typecheck": {
    "tool": "retained go/packages review kit, copied untracked into disposable fresh views",
    "control": "all four target diagnostics observed at pinned gate base",
    "roots": {
      "github.com/gastownhall/gascity/cmd/gc": {
        "base_errors": 6,
        "head_errors": 2,
        "new_errors": []
      },
      "github.com/gastownhall/gascity/cmd/gc [github.com/gastownhall/gascity/cmd/gc.test]": {
        "base_errors": 6,
        "head_errors": 2,
        "new_errors": []
      },
      "github.com/gastownhall/gascity/cmd/gc.test": {
        "base_errors": 0,
        "head_errors": 0,
        "new_errors": []
      }
    },
    "changed_file_errors": 0,
    "runtime_exercised": false,
    "clean_windows_build_claimed": false
  },
  "complexity": {
    "result": "PASS",
    "clause": "ii: base red, merged output identical; no threshold changes",
    "base_rc": 2,
    "merge_rc": 2,
    "diff_rc": 0
  }
}
```

Zero complexity growth: pinned-base and merged complexity-check outputs are byte-identical; pinned gate-base.sh complexity-diff prints no threshold changes; complexity-baseline.json unchanged.
Snapshot ID filtering, sweep and retention remove child snapshot-ID directories only; restore removes managed database paths, not the held snapshot lock. Job Object ownership and cancellation, and PGID 0, were read from Windows source; service-manager/WMI processes are outside this evidence.

Pinned-base skip comparisons:
integration-packages: COMPARE-SUMMARY head_skips=68 judged=68 pre-existing=68 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
unit: COMPARE-SUMMARY head_skips=189 judged=189 pre-existing=189 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
native-cmd/gc: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

Retained evidence:
Full execution record retained: 6084 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/c3-run/evidence/execution.json; SHA256 25103012b124b2b1827ee351089f7c0b8003895dae4556fc2677f4b1e2969325.
Full independent BEP audit retained: 102 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/resume-bep-audit/summary.json; SHA256 fe05d5ce4f2a840ba318ccc539de854ba61437bf3b436f5141d024030ee0fadf.
Full skip sites retained: 1597 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/skip-proof/sites.json; SHA256 b654f0107228f56d8a86e21580ce06f925bef783625368575fe670abfce4d15b.
Full skip import closures retained: 4651 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/skip-proof/closures.json; SHA256 e08b4940850fa6fa91a2adc1128c2af1d4f9f6b2259ee5dd49fbd924a8d35f33.
Full skip comparisons retained: 28 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/skip-comparisons-reviewed.json; SHA256 5246321f4c79828e9c450e533a5886821b7c64163a8557b97b099f58ace0f707.
Full acceptance source observations retained: 29 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/acceptance-static-resume.json; SHA256 c3f023c66b61d9082d6eafe10c6f0daaa8b06622f89ac2d493f4d1f86e7cdc46.
Full Windows/complexity acceptance retained: 36 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/independent-acceptance-verified.json; SHA256 c68cce378fbdff07a26a960155bfbf5ecc13c07581c92f551322ca2d0937f8ff.
Full complexity base output retained: 278 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/complexity-base.log; SHA256 1aa23ed8f14a9e39ec4269dde03d9f82187f47cb6618af672bd6ef7a6419b8b2.
Full complexity merged output retained: 278 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/complexity-head.log; SHA256 1aa23ed8f14a9e39ec4269dde03d9f82187f47cb6618af672bd6ef7a6419b8b2.
Full complexity diff output retained: 3 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/complexity-diff.log; SHA256 5f2b658769e1a88a11704c7905e49a09f548bf89cc90111299486c52f08c3c0f.
Full CI accounting retained: 95 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/ci-accounting.json; SHA256 e3fa053dcd67af4265cbdef0ae896220dae6be077028d43740fa307f7e9a7ed9.
Full C6 command output retained: 144 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/c6-result.txt; SHA256 3515c02a77c2a1828500bda6fc7ad3f6068e6028e810716268e51687322574cc.
Full fast lane output retained: 151 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/fast-result.txt; SHA256 c81285bf725b76abde7e5750807ae9d90c24b4a2a7f6a5ad11bfc287153712a9.
Full CI command output retained: 380 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/ci-result.txt; SHA256 c49e33c3f4f5d3fb9368fe53d928a2ea59470224bcc184eee663af62e1ad3aed.
Full retained raw-log manifest retained: 571 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/retained-logs.sha256; SHA256 b1f197e51f75c4bf7640b3cea56797b2d876a9c9bbbd3911749f0618469caaf6.
Full canonical evidence registration retained: 9 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/c3-canonical-registration.json; SHA256 f8b82a8b549d8aeff79e4c3a00959be0080bf2010d90c51a870812dbe678811b.
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a14, head rbe-a00)
Full parallel skip-message binding retained: 9 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/skip-proof/interleaved-skip-provenance.json; SHA256 63eb6895db959fde802984aefc41f696afd266ba471aca9fad8fe893ecd5df34.
Simulation control capture: the initial control PASSED, but Bazel suppressed its 1550474-byte stdout at the 1048576-byte UI cap and checkout cleanup removed the full log. The reader exit3 was a format refusal, not a test failure. One same-command supplemental baseline control retained raw log/XML and verified uncached remote execution before cleanup. Original console/refusal and all other control results remain retained; canonical C3 was not rerun or stitched.
Full initial reader refusal retained: 4 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/skip-proof/result-initial-reader-refusal.json; SHA256 f698043d3600eec45596c08fc5c3ddbb6cd1e51793ca6f6667a6998efeaa38a0.
Full simulation log recovery retained: 4 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/sim-log-recovery/result.json; SHA256 42b4444643e3fd52bc5525438f521d8bc04a38c9013527f1b1371d2ccc01918e.
Full simulation control BEP predicate retained: 16 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/sim-log-recovery/base-sim-evidence.json; SHA256 d107aab2058c30a30e6d609b339d7d54f09d2d91a1336c19bfa437ad40be65cc.
Full raw simulation log/XML hashes retained: 30 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/sim-log-recovery/retained/base-sim-artifacts.json; SHA256 13a20b4ce07aa638bdf01f74fc2915ed58603adde8ef30c31e2a50314455a0c6.
Full acceptance command output retained: 63 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/acceptance-result.txt; SHA256 6bd1300d9c1f76105d23137773e8d5c5b55e0b686a5368c0cc4078d22a819c15.
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1800 wait_timed_out=1 run_start_load=43.20 run_max_load=40.11 run_mean_load=40.11 run_readings=1 wait_first_load=28.06 wait_max_load=86.35 wait_mean_load=53.57 wait_readings=61 read_errors=0
Full skip control command output retained: 32 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/skip-proof-result.txt; SHA256 eecd77d061a7cce663155dc5c597a34f798e409c9058bc7b5f7bbfdfe12d6bff.
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.87 run_max_load=13.91 run_mean_load=13.44 run_readings=3 wait_first_load=12.87 wait_max_load=12.87 wait_mean_load=12.87 wait_readings=1 read_errors=0
Full skip control plan retained: 141 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/skip-proof/plan.json; SHA256 d89fa9ae30dcf0ea36c576ee3a61cd6a8676a31e3fe11af03eeb48a2090cdea2.
Full base-log transport decoding hashes retained: 31 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/skip-proof/transport-decoding.json; SHA256 f15e109a506f9081ab3cd34a7f4c6357352fda33e22a8bfb8d83b58d3aeca22a.
Full full skip inventory retained: 6014 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/skip-proof/inventory.json; SHA256 31991ce1417d6b68f01a5f60b52b6a8b8864ca4355249a4a8953a5192c3c6843.
Full Windows dependency diagnostics retained: 4 lines; /var/tmp/gc-gate-ga-82j7m6q3.ylaHW0cv/windows-dependency-diagnostics-verified.json; SHA256 3d17e5cfcd5c09c9b59142a0545e60c8027773ebd0e59a5a108e7dc274904caa.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-82j7m6q3.c3/evidence
