**Verdict:** **PASS**

# Release gate: execute MCP and journal checks under Bazel

Evaluated 2026-12-03T19:11:51.378809+00:00. Deploy ga-2t5bz4va; build ga-r2jctm5; review ga-a4ay1ujs.
Reviewed source: 7036b301709b6dc501ba2396fbdd8e17bfee55fe. Tested merge: ef4c2338e8c778f4a68c859d6994b8f3b8c65ea6.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-a4ay1ujs names the exact resolved source. Both linear team-authored commits cite ga-r2jctm5. No branch-tip substitution or review carryover. |
| 2 | Acceptance criteria | PASS — all five MCP tests and the pinned-beads journal-name test execute and PASS by name in the fresh full Bazel suite; all 39 MCP conformance subtests PASS. exec_test declares the contrib script; contract_test declares the pinned beads source and its runfile environment. Missing data now fails under Bazel. Both run under Bazel, so no non-Bazel twin is owed. |
| 3 | Tests and required lanes | PASS — 162290 PASS, 0 FAIL, 612 SKIP in the canonical full suite; five forced remote phases and every native floor step complete. Skip-source and pinned-base controls pass. Additional manual split-strict targets, CI ratchet/test verdicts and combined caps pass. CI leaf accounting follows. |
| 4 | Open review findings | PASS — reviewer reports no style or security finding at any severity. Existing jq/bash and live-server opt-ins remain; all six owned tests executed here. |
| 5 | Clean final branch | PASS — source and tested merge clean. Publication adds only this administrative record and rechecks the committed branch. |
| 6 | Merge state and build/vet | PASS — clean merge onto origin/main@c3e9e85bf3ea9b1319b06c46680045aaa3914f3b; isolated bazel build --config=remote-exec --noremote_local_fallback //... completed, including nogo. Evidence c6-evidence.txt. |
| 7 | Single feature theme | PASS — close silent Bazel runfile coverage gaps in existing conformance/contract checks. Five source files; no production-Go change or separate feature. |

merge_state: clean (origin/main@c3e9e85bf3ea9b1319b06c46680045aaa3914f3b)
gate_base_kind: current-tip
gate_base: c3e9e85bf3ea9b1319b06c46680045aaa3914f3b
gate_head: 7036b301709b6dc501ba2396fbdd8e17bfee55fe
tested_merge: ef4c2338e8c778f4a68c859d6994b8f3b8c65ea6
merge_validation: clean merge result built and tested here; current merge state, exact-head CI and the merge belong to MPR.

criteria_source: standing seven-criterion deploy protocol and TESTING.md; docs/PROJECT_MANIFEST.md is absent in the reviewed and tested trees.
acceptance_evidence: /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/acceptance-static.json
historical_RED: independent reviewer recorded all six SKIP at the builder base, all six FAIL at the test-only RED commit, and all six PASS at the reviewed head. This is historical evidence, retained in /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/ga-a4ay1ujs.json; this gate independently executes the six on its pinned merge.
fast_lane: PASS; independent fresh views for format, policy/nogo and generated-file drift.
policy_lane: gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; all four make-check shell guards PASS.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback" then git diff --exit-code; PASS.
fast_lane_evidence: /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/fast-evidence.txt
known_red_precheck: initial detached launcher omitted the rig and returned rig-unknown; explicit --rig gascity recheck on the same tree then passed check-routed-test-rows. Recheck ran after suite launch; current suite retained, never duplicated. /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/known-red-precheck-explicit-rig.txt

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.mU46zxmI --base c3e9e85bf3ea9b1319b06c46680045aaa3914f3b --bead-json /var/tmp/gc-heavy-gate/runs/ga-2t5bz4va.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-2t5bz4va.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-2t5bz4va.c3/evidence; detached by gate-detached-run.sh.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"FAIL": 0, "PASS": 162290, "SKIP": 612}
test_counts_basis: canonical column-zero results, counted per job. Structured inventory additionally includes nested native SKIP events; neither count is rewritten.
heavy_mode: none
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-only owned test)
diff_tests_executed:
```text
TestMigrateJournalFileMatchesPinnedBeads PASS (unit-8544388e16a0d6b0cdb0.log)
  TestMCPMailBridgeSourceable PASS (unit-6c42f61796d33a7f0757.log)
  TestMCPMailConformance PASS (unit-6c42f61796d33a7f0757.log)
  TestMCPMailCrossPodNameResolution PASS (unit-6c42f61796d33a7f0757.log)
  TestMCPMailProjectKeyIsolation PASS (unit-6c42f61796d33a7f0757.log)
  TestMCPMailReplyMissingOriginalIsNotFound PASS (unit-6c42f61796d33a7f0757.log)
```
diff_owned_evidence: /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/diff-owned-explain.txt
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-2t5bz4va.c3/evidence/remote/logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-2t5bz4va.c3/evidence/execution.json
test_exec_bep: /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/remote-phase-proof.json; 558 terminal remote results, no test-cache credit, retry or other strategy, all starts inside their phase windows.
farm_test_seconds: 14299.692
admission: /var/tmp/gc-heavy-gate/runs/ga-2t5bz4va.c3/evidence/remote/admission.json
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none
skip_inventory: 670 events, 315 UNCHANGED source sites, no missing site; /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/skip-inventory-audit.json.
skip_justification: all 670 retained skips matched the pinned base under their same actual target/profile or native command. Zero new, reason-changed or unjudged. /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/skip-comparison-proof.json.
not_owned_skip_evidence: every skip controlled, conservatively including all packages. The mail test import/helper and contract declaration shared hunks are covered by those comparisons. The Live MCP opt-in does not call the changed helper. No non-test Go input changed.
owned_topup: []
floor_topup: 14 native steps exit0; ICU74 OK; Podman ping passed through isolation wrapper; image/source audit retained.
latency_leg: dedicated remote lane PASS
failure_attribution: none
waiver_ref: none

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 11.45
run_max_load: 15.59
run_mean_load: 13.93
run_readings: 7
wait_first_load: 11.45
wait_max_load: 11.45
wait_mean_load: 11.45
wait_readings: 1
read_errors: 0

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.mU46zxmI c3e9e85bf3ea9b1319b06c46680045aaa3914f3b 7036b301709b6dc501ba2396fbdd8e17bfee55fe fork
workflow_blob: fbfaf408ae3231abc3cf786065b880f3e49fed47
6 LEAF jobs need a status; the rest are rolled up through their needs.

| Required leaf job | Account | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/ci-required/runner-policy-execution.json; /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/ci-required/runner-policy-evidence.txt |
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.mU46zxmI c3e9e85bf3ea9b1319b06c46680045aaa3914f3b 7036b301709b6dc501ba2396fbdd8e17bfee55fe fork; exit0; /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/ci-required/closure.txt |
| credential-provider-windows | DEFERRED-TO-PR-CI (non-linux-runner) | runner_windows; reach=[]; /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/ci-required/credential-provider-windows-reach.txt; no reached input, Windows vet not required |
| pack-gate | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/ci-required/pack-gate-execution.json; /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/ci-required/pack-gate-evidence.txt |
| windows-lane | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/ci-required/windows-lane-execution.json; /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/ci-required/windows-lane-evidence.txt |
| windows-lane-test | DEFERRED-TO-PR-CI (non-linux-runner) | runner_windows from runner-policy; Windows/amd64 CGO0 native test/selector closure checked; reach=["internal/beads/contract/BUILD.bazel", "internal/mail/exec/BUILD.bazel"]; default/integration vet at windows-vet.json when reached; /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/ci-required/windows-reach.json |

deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
windows_reach: /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/ci-required/windows-reach.json; separate actual Windows native-test and credential-provider closures; vet evidence where reached.

additional_required_lane: split-strict manual targets, forced remote, all 30 results; /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/split-strict/result.json
split_strict_bep: /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t/split-strict/evidence/owned-split-strict.evidence.json
split_strict_summary: ### split-strict; - ratchet: PASS (0 of 30 shard(s) failed; combined line caps failed in 0 package(s)); - tests: PASS (0 of 30 shard(s) with new failing tests); - shards without a report: 0; 
split_strict_basis: exact workflow Split-strict verdicts command, including both combined-cap checks. Known failures remain governed by the existing manifest; PASS means zero new failing tests, not zero raw known-failure lines.
Publication: gate PASS authorizes PR-open. CI / required and each deferred job must succeed on the exact PR head before merge; MPR owns merge authority via mayor.
All raw evidence retained at /var/tmp/gc-deploy-ga-2t5bz4va.pa3xjx5t and /var/tmp/gc-heavy-gate/runs/ga-2t5bz4va.c3.

Lane isolation evidence:
GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.mU46zxmI head=ef4c2338e8c7 tree=984ee466c582 dir=/var/tmp/gc-fresh-tree.mejrYe modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.mU46zxmI,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=c3e9e85bf3ea9b1319b06c46680045aaa3914f3b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.mejrYe
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.mU46zxmI head=ef4c2338e8c7 tree=984ee466c582 dir=/var/tmp/gc-fresh-tree.9xtWs4 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.mU46zxmI,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=c3e9e85bf3ea9b1319b06c46680045aaa3914f3b knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.9xtWs4
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.mU46zxmI head=ef4c2338e8c7 tree=984ee466c582 dir=/var/tmp/gc-fresh-tree.tP0Rdt modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.mU46zxmI,bazel-out,bazel-testlogs

ICU74 provenance:
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a12, head rbe-a04)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestIsGoTestExecutableRecognizesThisBinaryWhateverItIsCalled (base 0566b5ba-32ec-4202-9dbb-8f9c2d9e611e and 20052440, head 512edcde-e0d1-47b2-99f0-2eba3df96389 and 3381908240)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestProxyProcessReapRegistryMatchesAnEquivalentSpelling (base 449747063, head 9886007)

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-2t5bz4va.c3/evidence
