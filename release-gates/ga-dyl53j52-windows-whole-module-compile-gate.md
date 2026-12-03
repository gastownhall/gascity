**Verdict:** **PASS**

# Whole-module Windows compilation — ga-dyl53j52

Evaluated 2026-12-03T10:21:49.375660+00:00.
Reviewed source: `7ccc36fc96d48a5069fd69651b2a3a8dfa42e3bd`; build ga-1dmd5a90, original scope ga-c6388sbg; real review ga-dxxiw2dc PASS.
Deploy mode: remote; base main; push remote origin. Criteria: deployed release-gate protocol plus repository AGENTS.md/TESTING.md; docs/PROJECT_MANIFEST.md is absent.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — real review pins the resolved source above; no review carryover or reviewer-added commit. |
| 2 | Acceptance W1–W4/W6 | PASS — four named regression owners, whole-module Windows/macOS/analyzer coverage, actual GREEN first Actions run, actual missing-symbol RED and blocked merge. Complexity has zero growth under form (ii). Nine prerequisite artifacts independently proved landed. |
| 3 | Full tests and CI accounting | PASS — fresh five-phase chain, native floor, by-name ownership, same-run skip controls, six CI-PASS leaf jobs; no waiver. |
| 4 | Open HIGH findings | PASS — zero; review security/style/spec findings have no blocker. |
| 5 | Clean source and publication | PASS — validation git status clean; isolated deploy branch contains the reviewed source, with only this record added for publication. |
| 6 | Merge state/build/vet | PASS — clean merge on pinned main; bazel build --config=remote-exec --noremote_local_fallback //... succeeds (1511 targets), nogo policy lane passes. |
| 7 | One feature theme | PASS — 13 source files implement full-module Windows compile/fan-in and their policy fixtures, retired manifests and resource accounting. |

merge_state: clean (origin/main@2a9c5dec3141)
gate_base_kind: current-tip
gate_base: 2a9c5dec31411d91bb743303729340b67de4a59e
gate_head: 7ccc36fc96d48a5069fd69651b2a3a8dfa42e3bd
tested_merge: 210c7b5046af770183ce287015303d2215cd4d36
merge_validation: merged tree built and tested; merge queue owns the eventual merge result.

## Acceptance and real Actions proofs

The cross-compile job runs GOOS=windows go build ./... and compiles/links tests for ./... with -count=1 -vet=off -run '^$' -exec /bin/true. New packages need no manifest edit; build.txt and test-build.txt are retired. Both summaries reject a missing Windows job. Trigger, permissions, runner policy, native test selections and nogo/macOS steps are preserved (acceptance-code-proof.json).

GREEN: [47080871869](https://github.com/gastownhall/gascity/actions/runs/47080871869), pull_request attempt 1 at the reviewed head. Cross-compile, native Windows, Check and CI / required all success. Actual compiler results exactly match a clean-checkout Go inventory: Windows 228 packages with tests + 20 without; macOS the same 248; Windows analyzer module 13 + 3 = 16. Full command/step/package proof: ci-green-job-proof.json and ci-green-package-counts.json.

W4 RED: [47082826688](https://github.com/gastownhall/gascity/actions/runs/47082826688), pull_request attempt 1 at `0c319144e2ef3820087c5519ea27bab6e2c9e823` (reviewed source plus one Windows-only function-name mutation). Actual GOOS=windows go build ./... exits 1 with undefined: processNameKey in descendants.go, processname.go and proctable_windows.go. Cross-compile, Check and CI / required all fail; live required Check uses GitHub Actions app 15368; PR mergeStateStatus is BLOCKED. [Scratch PR #9742](https://github.com/gastownhall/gascity/pull/9742) is verified CLOSED UNMERGED, its fork/local branch deleted, temporary checkout/Bazel base released. No workflow or repository setting changed. Raw diagnostics/check URLs and live rule snapshots are retained. This controlled negative proof is separate from the candidate's test counts.

Prerequisites: all nine named hold artifacts proved landed against the pinned main, including original build commits that landed through squash/refresh; hold-landing-proof.json. Obsolete draft #9735 closed unmerged and ga-57yl9okm abandoned as superseded by this reviewed refresh; old evidence is retained and not reused.

## Fast lane and independent full suite

Evaluation: preflight (no PR for source), C6 merge/build, review/acceptance, fast lane, known-red precheck/environment, full suite, CI accounting and skip controls. Fast lanes use separate fresh views and the gate-base pin.
format_lane: make fmt-check via run-pinned-lint.sh, resolved 2.14.0, mismatch false — PASS.
policy_lane: make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary — PASS.
drift_lane: make bazel-sync then git diff --exit-code — PASS.
complexity_zero_growth: form (ii); base and merge make complexity-check both exit 2 with identical offender rows; pinned COMPLEXITY_BASE_REF make complexity-diff reports no threshold changes; baseline untouched. Raw complexity-base/head/diff.txt retained.
policy_attribution: none (required policy lane passed; complexity acceptance scored as zero growth).
known_red_precheck: proceed.
heavy_mode: none.
waiver_ref: none.
failure_attribution: none.
platform_lane_log: n/a (no Windows-tagged owned test).

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 162072 PASS, 0 FAIL, 618 SKIP (remote full-suite top-level results summed per log/job).
test_counts_native_floor: 24 PASS, 0 FAIL, 14 SKIP; nested SKIPs included in the full supporting audit below.
farm_test_seconds: 14759.712
admission: {"class":"remote","floor_gib":25.0,"free_gib":71.4785041809082,"waited_seconds":0.001,"cap":2}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none.
owned_topup: none.
floor_topup: complete, all 16 native commands exit 0; raw logs /var/tmp/gc-heavy-gate/runs/ga-dyl53j52.c3/evidence/remote/floor-logs.
latency_leg: first attempt, both official budgets PASS; clear probe waited 20s, window maximum load1=47.00, 6 readings, zero over threshold 50.
delta_gate: shadow; full run, not-gate-pr (no prior cleared gate/PR record).
test_exec_bep: 558/558 fresh remote actions, attempt 1 within phase windows; zero cached, local or retried results. Raw BEPs: /var/tmp/gc-heavy-gate/runs/ga-dyl53j52.c3/evidence/remote/<phase>.bep.json.

| Phase | Fresh results | Verdict |
|---|---:|---|
| unit | 429 | PASS |
| acceptance | 25 | PASS |
| integration-packages | 87 | PASS |
| integration-full | 16 | PASS |
| integration-latency | 1 | PASS |

The recorded phase commands are below. Acceptance includes both aggregate and solo targets. Full integration excludes only the official latency list; the separate unsharded latency phase runs that list, probe threshold 50, hold 600, poll 10.
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dyl53j52.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dyl53j52.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dyl53j52.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dyl53j52.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dyl53j52.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

diff_tests_executed:
- TestWindowsCompileFlagsMatchGoFlagParsing — PASS in fresh unit output.
- TestWindowsCompileJobDiscoversAllPackagesAndPropagatesFailures — PASS in fresh unit output.
- TestWindowsCompileJobPreservesRequiredPlatformContract — PASS in fresh unit output.
- TestWindowsRequiredAggregatesRejectNonSuccess — PASS in fresh unit output.

test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-dyl53j52.c3/evidence/remote/logs
skip_inventory: runner classes {"other": 514, "environment-absence": 90}; audit covers 676 raw remote/native events at 321 unchanged source sites, no missing site or owned SKIP.
skip_justification: 91 module test-binary/tag closures computed; cmd/gc reaches changed inputs. Three actual target/profile controls plus the matching native command at the pinned base reproduce all 297 relevant head SKIPs with the same reasons; zero new, changed or unjudged. Other sites are unchanged and their closures contain no changed input. Complete reasons and SHARED/HELPER evidence remain in the audit and control pointers below.
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a07, head rbe-a02)

load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 13.16; run_max_load: 14.98; run_mean_load: 13.97; run_readings: 7.
ICU74: OK; rootless Podman _ping succeeds through isolation; source audit finds no test-container image pin; bd v1.3.4 ref_check matches 7ef2fd05e. Native/base runs retain the same socket/Ryuk flags and load-wait receipts.

## Required CI closure

ci_lane_run: https://github.com/gastownhall/gascity/actions/runs/47080871869 PASS, draft-PR-triggered pre-PASS; first attempt at reviewed source, all changed-lane and aggregate jobs success.
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.91q9gdmk 2a9c5dec31411d91bb743303729340b67de4a59e 7ccc36fc96d48a5069fd69651b2a3a8dfa42e3bd origin; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs, Check is an aggregator. Shared filter matched ci.yml; Windows runners resolve through the unchanged runner policy. Full output: ci-required-triggers.txt.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | CI-PASS | [job](https://github.com/gastownhall/gascity/actions/runs/47080871869/job/144164143160) |
| changes | CI-PASS | [job](https://github.com/gastownhall/gascity/actions/runs/47080871869/job/144164338005) |
| credential-provider-windows | CI-PASS | [job](https://github.com/gastownhall/gascity/actions/runs/47080871869/job/144164548284) |
| pack-gate | CI-PASS | [job](https://github.com/gastownhall/gascity/actions/runs/47080871869/job/144164548255) |
| windows-lane | CI-PASS | [job](https://github.com/gastownhall/gascity/actions/runs/47080871869/job/144164338047) |
| windows-lane-test | CI-PASS | [job](https://github.com/gastownhall/gascity/actions/runs/47080871869/job/144164338317) |

windows_reach: credential-provider-windows none (helper exit0, empty stdout); combined native list closures none; both actual Windows jobs passed, no platform proxy or deferral used.
deferred_to_pr_ci: none.
not_covered: none.

This PASS permits publication. The final PR head must satisfy CI / required and every required check before MPR merges.

## Retained evidence

Full execution retained: 6084 lines; /var/tmp/gc-heavy-gate/runs/ga-dyl53j52.c3/evidence/execution.json; SHA256 74f3a5a5d3cc09b75ddbd91c25fbdbdeabfa2b4cf31a79ec47dfdc57ea6debdd.
Full skip-audit retained: 5475 lines; /var/tmp/gc-deploy-ga-dyl53j52.h95u4s1f/skip-inventory-audit.json; SHA256 86bb67f864e0d579dad7f723cfb1ac72b09dac0390e3d9b551f61abbcc111074.
Full skip-reach retained: 6547 lines; /var/tmp/gc-deploy-ga-dyl53j52.h95u4s1f/skip-reach-audit.json; SHA256 6e00527a371252b6cd47ebed304dda8e19c2fa098daf83481b530ba1ce69755c.
Full skip-controls retained: 146 lines; /var/tmp/gc-deploy-ga-dyl53j52.h95u4s1f/skip-comparison-proof.json; SHA256 b9af5d5b3cab6371deef0a4319fa0006b4b3aef58373fe1621631f1873dca79f.
Full W4-proof retained: 54 lines; /var/tmp/gc-deploy-ga-dyl53j52.h95u4s1f/w4-proof.json; SHA256 45864f217a32716e6d774a60528683164316126fff26a2c895d56e4de1a7d069.
Full GREEN-log retained: 3938 lines; /var/tmp/gc-deploy-ga-dyl53j52.h95u4s1f/ci-green.log; SHA256 d4207bcc9f60f476d62cadf925e8019f5b903e497b2d1c3885b0efc3cbe21a96.
Full RED-log retained: 3317 lines; /var/tmp/gc-deploy-ga-dyl53j52.h95u4s1f/ci-red.log; SHA256 550961de99103c7e123b3a48a788e4b5de295047cc05f3cb082cdf112e8ec109.

Private receipts, command lines, fresh-tree records, all CI proof and control files: /var/tmp/gc-deploy-ga-dyl53j52.h95u4s1f. Canonical suite and per-job logs: /var/tmp/gc-heavy-gate/runs/ga-dyl53j52.c3. No raw logs are deleted.
