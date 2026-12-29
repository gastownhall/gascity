# Final create graph payload release gate

**Verdict:** **PASS**

Deploy ga-986m3oba; build ga-ln0grpv; review ga-dbgz5l1v.
Reviewed source: `ad7ea1b79cd90f27d6fbeac55b958110d3c65e19`.
Frozen base: `1c10ef12a5d6c6002b695c876a7747c476a2c691` (`origin/main` at evaluation).
Tested merge: `51cf74e255657455cb7d3b24c8946f32570e772e`; tree `7d1b38808661f3bc2193a8b156ec2e0e323db2ae`.
Deploy mode: remote; push remote: fork; branch: `deploy/ga-986m3oba-gate`.

| # | Criterion | Result | Evidence |
| --- | --- | --- | --- |
| 1 | Review PASS | PASS | Reviewer ga-dbgz5l1v PASS on the exact reviewed source; no carryover or reviewer-added commit. |
| 2 | Acceptance met | PASS | Final repeated graph payload, empty-final fallback, disallowed-node refusal, manifest-aware spellings and private-copy lifetime verified in code and four independently passing regressions. |
| 3 | Tests and CI accounting | PASS | Full source chain, all 14 native floor commands and required 30-shard split-strict PASS. Every required CI leaf accounted below; same-package SKIPs independently compared at the frozen base. |
| 4 | No unresolved HIGH findings | PASS | Reviewer PASS; no HIGH blocker. The carried mixed bulk/graph advisory is explicitly non-blocking and tracked separately in ga-4i9dxfts. |
| 5 | Clean publication tree | PASS | Validated source and merge are clean. Publication adds this record only to an isolated branch at the reviewed source; final clean/content checks precede push. |
| 6 | Merge/build/vet | PASS | Clean canonical merge independently equals git merge-tree. Whole-tree remote build and nogo/vet exit 0; one frozen base used throughout. |
| 7 | One feature theme | PASS | Two source commits and two files implement final create-file selection and its regressions. Ancestry guard passes with the deploy id and its authoritative build id; no stack or denylisted path. |

merge_state: clean (origin/main@1c10ef12a5d6c6002b695c876a7747c476a2c691)
gate_base_kind: current-tip
merge_validation: canonical merge built, vetted and tested; MPR requires current-head CI and mergeability at merge time.
heavy_mode: none
waiver_ref: none
failure_attribution: canonical suite none; pre-push API failure attributed below

## Source tests and fast lane

test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: none
test_counts: 163793 PASS / 0 FAIL / 624 SKIP (top-level result lines; skips remain skips).
criterion3_valid: true
test_log_dir: `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-986m3oba/gate-20261207.zc6d6jcg/c3/evidence/remote/logs`

diff_tests_executed:

- `TestBdCreateFileSelectionUsesTheFinalOccurrence` PASS in the unit and integration-package logs.
- `TestGcBdSplitCreateEmptyFinalGraphUsesTheArgvShape` PASS in the unit and integration-package logs.
- `TestGcBdSplitCreateGraphRefusesTheFinalSessionNode` PASS in the unit and integration-package logs.
- `TestGcBdSplitCreateGraphUsesTheFinalWorkPayload` PASS in the unit and integration-package logs.

| Phase | Results | Evidence |
| --- | --- | --- |
| unit | 434 | fresh remote, attempt 1, valid window |
| acceptance | 25 | fresh remote, attempt 1, valid window |
| integration-packages | 87 | fresh remote, attempt 1, valid window |
| integration-full | 17 | fresh remote, attempt 1, valid window |
| integration-latency | 1 | fresh remote, attempt 1, valid window |

All five farm phases force no cached results and no local fallback; the BEP requires remote strategy, first attempt and a valid phase window. Actual entry argv and complete per-phase flags are retained in suite-commands.json and execution.json.
farm_test_seconds: 14235.482
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 48.790958404541016, "waited_seconds": 0.001}
latency_leg: both budget tests PASS, first attempt, probe clear; maximum 44.25/threshold 50 over 9 readings, zero over-threshold readings.
split_strict: required, 30/30 shards PASS under the workflow verdict; zero new failing tests, failed ratchets, failed combined caps or missing reports. Its 382 raw known-failure lines are judged by that workflow, separately from ordinary-suite counts.
floor_topup: all 14 commands exit 0; remote admission released before the native floor.
load: {"read_errors": 0, "run_max_load": 28.47, "run_mean_load": 25.4, "run_readings": 7, "run_start_load": 30.01, "threshold": 15, "wait_first_load": 56.62, "wait_max_load": 74.22, "wait_mean_load": 50.83, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 600}
owned_topup: none required; all 4 owned tests present and passing.

Fast lane completed before runtime setup/suite: pinned golangci-lint2.14.0 fmt-check, whole-tree remote make lint/nogo, all release-dist-ignore/routed-test-rows/split-topology-rows/residency/gomod/core/eventexport/hook guards, then make bazel-sync plus git diff --exit-code. Each ran in its own fresh view and exited 0. GATE_BASE_RECORD, FRESH_TREE_RECORD and GLT_RECORD remain in the per-lane logs. The initial C6 launcher argument error ran no build and is retained separately; the corrected C6 build/vet both exited 0. No failed test was retried.

skip_inventory: 880 raw events, 425 conservative sites, all unchanged; no unresolved site. All1188 raw farm log/XML artifacts independently verified for hash and URI size. Non-CLI skip-package import closures exclude the changed package; acceptance/integration guards name missing binaries, live prerequisites or explicit placeholders. SHARED-HUNKS is the new finalGraphFlagCity helper, called only by owned tests; all CLI skips nevertheless measured at the frozen base in four matching remote contexts and the native context, compare-skips exit 0 in all 5, no new/changed/unjudged skip. Commands, reasons, sites, import closures and comparisons remain in the archive.

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-gate-ga-986m3oba-20261207.sfk5jsj0/merge 1c10ef12a5d6c6002b695c876a7747c476a2c691 ad7ea1b79cd90f27d6fbeac55b958110d3c65e19 fork; exit 0, workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; six LEAF jobs, Check is the aggregator.

| Leaf | Account |
| --- | --- |
| runner-policy | LOCAL-PASS: exact EVENT_NAME/PR_AUTHOR/FORCE_BLACKSMITH/GITHUB_OUTPUT command; ci-runner-policy retained logs. |
| changes | LOCAL-PASS: merged-tree closure tool, ci-required-closure.txt. |
| credential-provider-windows | NOT-TRIGGERED: credential_provider filter false, as the tool reports. |
| pack-gate | NOT-TRIGGERED: packs filter false, as the tool reports. |
| windows-lane | LOCAL-PASS: all four exact bundled Windows/macOS compile commands in a fresh/load-gated/isolated view; ci-windows-compile retained logs. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner. Both real allowlists plus the explicit herdr step have no changed Windows build input under default/integration closures. |

windows_reach: none; both native Windows contexts contain 97 module directories and no changed input; credential helper exit 0/empty stdout.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)

Complete source, phase predicates, native results, by-name proof, skip controls and CI command/load logs: `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-986m3oba/gate-20261207.zc6d6jcg`. Publication is record-only above the reviewed source. MPR must require CI / required and the deferred native Windows job green on the actual PR head before merge.

## Command and load receipts

test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-986m3oba GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-gate-ga-986m3oba-20261207.sfk5jsj0/merge --base 1c10ef12a5d6c6002b695c876a7747c476a2c691 --bead-json /var/tmp/gc-gate-ga-986m3oba-20261207.sfk5jsj0/bead.json --owned /var/tmp/gc-gate-ga-986m3oba-20261207.sfk5jsj0/diff-owned.txt --run-dir /var/tmp/gc-gate-ga-986m3oba-20261207.sfk5jsj0/c3/evidence`
test_exec_bep: all five phase predicates passed; complete per-phase JSON in `c3/evidence/execution.json`.
policy_lane: `bash policy.sh` in a fresh view, exit 0; `policy.stdout` and `policy.stderr`.
drift_lane: `make bazel-sync` then `git diff --exit-code` in a fresh view, exit 0; `drift.stdout` and `drift.stderr`.
skip_justification: unchanged sites/import closures in `skip-source-audit.json`; matching frozen-base reason comparisons in `base-skip-results.json`.

ci_required_accounting:

- runner-policy | LOCAL-PASS | `/home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh --from /var/tmp/gc-gate-ga-986m3oba-20261207.sfk5jsj0/merge -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-986m3oba -- env EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-986m3oba-20261207.sfk5jsj0/ci-runner-output python3 .github/workflows/scripts/runner_policy.py` | exit 0 | `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-986m3oba/gate-20261207.zc6d6jcg/ci-runner-policy/units`
  LOAD_GATE_SUMMARY threshold=15 waited_seconds=1800 wait_timed_out=1 run_start_load=48.93 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=18.75 wait_max_load=58.53 wait_mean_load=28.09 wait_readings=61 read_errors=0
- windows-lane | LOCAL-PASS | `/home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh --from /var/tmp/gc-gate-ga-986m3oba-20261207.sfk5jsj0/merge -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-986m3oba -- bash /var/tmp/gc-gate-ga-986m3oba-20261207.sfk5jsj0/windows-exact.sh` | exit 0 | `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-986m3oba/gate-20261207.zc6d6jcg/ci-windows-compile/units`
  LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.05 run_max_load=18.87 run_mean_load=17.62 run_readings=7 wait_first_load=14.05 wait_max_load=14.05 wait_mean_load=14.05 wait_readings=1 read_errors=0
- changes | LOCAL-PASS | merged-tree closure command in `ci-required-closure.txt`, exit 0.
- credential-provider-windows | NOT-TRIGGERED | tool: credential_provider filter false.
- pack-gate | NOT-TRIGGERED | tool: packs filter false.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | `windows-native-reach.json` proves no changed Windows build input.

Pinned-base controls (runtime and comparison exit 0 for every row):

- integration-packages //cmd/gc:gc_test | exact command: `base-skip-results.json` row 0 | `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-986m3oba/gate-20261207.zc6d6jcg/0-integration-packages-gc_test.base.log`; raw SHA256 61ab6653c5f81c8a359ec48fb6309802c0a6ddb47ae9ab4a94d9769593ba4a82.
  LOAD_GATE_SUMMARY threshold=15 waited_seconds=870 wait_timed_out=0 run_start_load=14.76 run_max_load=16.13 run_mean_load=16.13 run_readings=1 wait_first_load=27.46 wait_max_load=31.88 wait_mean_load=23.90 wait_readings=30 read_errors=0
  COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a10, head rbe-a14)
  COMPARE-SUMMARY head_skips=74 judged=74 pre-existing=74 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- split-strict //cmd/gc:gc_split_strict_test | exact command: `base-skip-results.json` row 1 | `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-986m3oba/gate-20261207.zc6d6jcg/1-split-strict-gc_split_strict_test.base.log`; raw SHA256 017ee30addf6b9f36ac6294f186f851fbb5030558e2a28d4d5a3a17cfdc53acf.
  LOAD_GATE_SUMMARY threshold=15 waited_seconds=601 wait_timed_out=0 run_start_load=14.58 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=53.55 wait_max_load=53.55 wait_mean_load=31.21 wait_readings=21 read_errors=0
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //cmd/gc:gc_sim_exec_test | exact command: `base-skip-results.json` row 2 | `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-986m3oba/gate-20261207.zc6d6jcg/2-unit-gc_sim_exec_test.base.log`; raw SHA256 c7e70e5e3aa000ab038b3e8867bfe4e9b7b9b6956de523b9c00a4f70b4bc9ed9.
  LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=0 run_start_load=14.70 run_max_load=14.23 run_mean_load=14.23 run_readings=1 wait_first_load=16.08 wait_max_load=16.08 wait_mean_load=15.33 wait_readings=3 read_errors=0
  COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //cmd/gc:gc_test | exact command: `base-skip-results.json` row 3 | `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-986m3oba/gate-20261207.zc6d6jcg/3-unit-gc_test.base.log`; raw SHA256 4e68ea243f4846114f5198ed4e077e3b2740cbb5d46d28792efd2b22538c58ab.
  LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.16 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.16 wait_max_load=14.16 wait_mean_load=14.16 wait_readings=1 read_errors=0
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- native-floor cmd/gc | exact command: `base-skip-results.json` row 4 | `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-986m3oba/gate-20261207.zc6d6jcg/native-0.base.log`; raw SHA256 fc1c31825b0595e124d6ff41a375014a1d3d4739abeeb76d4bc25cae537684cd.
  LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.99 run_max_load=14.66 run_mean_load=14.12 run_readings=2 wait_first_load=13.99 wait_max_load=13.99 wait_mean_load=13.99 wait_readings=1 read_errors=0
  COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

The comparison reader initially rejected raw Bazel output prefixed with byte 0x16. The passing runtime result was retained; comparison used a derived copy with that byte removed, the official evidence-reader convention. Raw bytes, both hashes, the initial diagnostic and the normalized comparison remain archived. No runtime test was rerun for this correction.

Wrapper receipts: fresh-tree jobs passed through isolated-test-run.sh, which reported PASS-THROUGH for temporary paths and retained two gate-control environment names. The source farm/floor runners establish their own test environments; no claim of a fully stripped host environment is made for the CI helper commands.

## Pre-push attribution

Pre-push hook at 715f8a1aef867f6ffc7d84d6fec6a578a4fdf1e4: ordinary full Bazel //... failed only //internal/api:api_test shard3, TestSessionStreamStructuredHistoryStallEmitsPending/legacy, missing initial history snapshot at handler_sessions_test.go:7860. Source canonical merge gate remains PASS. failure_attribution: this test -> ga-0d41gbi4. Clause1 not diff-owned (neither API source nor tests touched). Clause2 no existing tracker after open162/closed144 searches; newly created verified tracker used under gm-sf3238 only because proof(a) landed. Clause3 MECHANISM measured 123-directory API test import closure excludes changed cmd/gc; this test uses API stream handler, not CLI subprocesses. Clause4 no package/path overlap. No claimed pre-existence from the new tracker; no claimed load causation. Attribution authorizes no-verify push for the recorded, record-only publication head under non-diff-owned-gate-failure. Restore identity, beads chain, ownership, source ancestry and record guards manually; do not rerun the failed suite. Raw log/XML plus import closure, searches and complete push output retained at /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-986m3oba/gate-20261207.zc6d6jcg/publication.

prepush_hook_result: FAIL (attributed); canonical criterion-3 suite PASS. The subsequent publication changes only this record.
