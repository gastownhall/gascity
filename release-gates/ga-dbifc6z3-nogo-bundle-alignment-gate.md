**Verdict:** **PASS**

# Release gate: align nogo analyzers with golangci-lint

Evaluated 2026-12-03T17:33:51.397428+00:00. Deploy ga-dbifc6z3; build ga-d5i91kt; review ga-b6wgblxp.

Reviewed source: `a006e64f1b78f69f6808c495c3aec55ad70465cf`. Tested merge: `52dd615ae74ad927419d56234dd0c8f8b784589d`.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS — review ga-b6wgblxp names the exact resolved source. Three team-authored commits cite ga-d5i91kt; no carryover or branch-tip substitution. |
| 2 | Acceptance criteria | PASS — three owned guard tests pass by name, including all ten drift fixtures. The six analyzer/support pins match the reviewed bump; root changes are confined to fatih/color v1.19.0 and its sums. MODULE.bazel and its lock are unchanged. The prerequisite keyable rename already exists at the pinned base. Documentation, comment-only analyzer changes and BUILD synchronization verified. Complexity has zero growth against the pinned base. Historical RED and four mutant proofs are retained from independent review; those are distinguished below from this fresh gate. |
| 3 | Full-scope tests | PASS — 162089 PASS, 0 FAIL, 618 SKIP; all five remote phases and the native floor complete. Every actual skip was checked against its source and pinned-base control. Required CI accounting follows. |
| 4 | Review findings | PASS — no unresolved HIGH finding; review has only the recorded low helper-duplication, generator trust-environment and Gazelle warning notes. |
| 5 | Clean final branch | PASS — source and tested merge are clean. Publication adds this gate record only and verifies the committed branch is clean. |
| 6 | Merge state and build/vet | PASS — clean merge onto origin/main@67a249fe722773401d1a4b179dc57d1fca739202; isolated remote bazel build --config=remote-exec --noremote_local_fallback //... passes, including updated nogo. Retained c6-evidence.txt. |
| 7 | Single feature theme | PASS — analyzer bundle alignment, its hermetic drift guard, generator, documentation and required dependency synchronization. Ten source files; no independent feature. |

merge_state: clean (origin/main@67a249fe722773401d1a4b179dc57d1fca739202)
gate_base_kind: current-tip
gate_base: 67a249fe722773401d1a4b179dc57d1fca739202
gate_head: a006e64f1b78f69f6808c495c3aec55ad70465cf
tested_merge: 52dd615ae74ad927419d56234dd0c8f8b784589d
merge_validation: clean merge result built and tested here; current merge and exact-head checks belong to MPR.

acceptance_evidence: /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/acceptance-static.json
AC1/AC3 historical evidence: reviewer independently reproduced the unbumped guard RED with four mismatches (revive, go-critic, errcheck, unparam), then GREEN; four actual mutants each made nogo_test RED (analyzer pin, Makefile pin, gofumpt pin, unlisted direct requirement). Raw review notes are retained at /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ga-b6wgblxp.json. This gate independently runs the current guard and ten fixtures within its fresh full suite; no historical result is credited as this full-suite evidence.
complexity_zero_growth: PASS (ii); pinned-base and merge checks have identical offender rows, and gate-base.sh run -- make complexity-diff prints complexity: no threshold changes. Raw stdout/stderr and exit statuses: /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/complexity/results.json. No baseline edit.
fast_lane: PASS; separate fresh views for pinned formatting, nogo/policy and generated-file drift.
policy_lane: gate-base.sh run -- make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" and four make-check shell guards; PASS.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback" then git diff --exit-code; PASS.
known_red_precheck: proceed; check-routed-test-rows passed on the tested merge.
fast_lane_evidence: /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/fast-evidence.txt

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.k3dwx7pz --base 67a249fe722773401d1a4b179dc57d1fca739202 --bead-json /var/tmp/gc-heavy-gate/runs/ga-dbifc6z3.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-dbifc6z3.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-dbifc6z3.c3/evidence; launched through gate-detached-run.sh.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"FAIL": 0, "PASS": 162089, "SKIP": 618}
test_counts_basis: canonical column-zero result lines, summed per job; structured skip inventory additionally retains nested native subtest events. Counts and inventory are preserved separately, without rewriting either.
heavy_mode: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)
diff_tests_executed:
```text
TestAnalyzerPinsMatchGolangciLintBundle PASS (unit-84628c6a8776d921f3eb.log)
  TestBundleGuardCatchesDrift PASS (unit-84628c6a8776d921f3eb.log)
  TestBundleGuardReportsEveryMismatch PASS (unit-84628c6a8776d921f3eb.log)
```
diff_owned_evidence: /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/diff-owned-explain.txt
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-dbifc6z3.c3/evidence/remote/logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-dbifc6z3.c3/evidence/execution.json
test_exec_bep: /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/remote-phase-proof.json; 558 terminal remote results; no cached test credit, retries or other strategy; starts inside their phase windows.
farm_test_seconds: 13706.663
admission: /var/tmp/gc-heavy-gate/runs/ga-dbifc6z3.c3/evidence/remote/admission.json
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none
skip_inventory: 676 events, 321 UNCHANGED source sites, no missing source site; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/skip-inventory-audit.json.
skip_justification: all 676 skips matched the pinned base under the same actual target/profile or native-floor command; zero new, reason-changed or unjudged; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/skip-comparison-proof.json.
not_owned_skip_evidence: all skips controlled, including any shared-helper/import reach. Root go.mod/go.sum changes are conservatively treated as reaching every skipping package. Individual reasons, site results and COMPARE rows retained.
owned_topup: []
floor_topup: 16 native steps exit0; ICU74 OK, rootless Podman ping passed via wrapper; no image pin found in retained source audit.
latency_leg: dedicated remote lane PASS
failure_attribution: none
waiver_ref: none

load_threshold: 15
load_waited_seconds: 30
load_wait_timed_out: 0
run_start_load: 14.71
run_max_load: 19.37
run_mean_load: 15.74
run_readings: 8
wait_first_load: 15.77
wait_max_load: 15.77
wait_mean_load: 15.24
wait_readings: 2
read_errors: 0

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.k3dwx7pz 67a249fe722773401d1a4b179dc57d1fca739202 a006e64f1b78f69f6808c495c3aec55ad70465cf fork
workflow_blob: fbfaf408ae3231abc3cf786065b880f3e49fed47
6 LEAF jobs need a status; the rest are rolled up through their needs.

| Required leaf job | Account | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ci-required/runner-policy-execution.json; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ci-required/runner-policy-evidence.txt |
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.k3dwx7pz 67a249fe722773401d1a4b179dc57d1fca739202 a006e64f1b78f69f6808c495c3aec55ad70465cf fork; exit0; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ci-required/closure.txt |
| credential-provider-windows | DEFERRED-TO-PR-CI (non-linux-runner) | runner_windows; own credential-provider closure and changed root go.mod/go.sum reach checked; Windows default/integration vet exit0; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ci-required/credential-provider-windows-reach.txt; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ci-required/credential-provider-vet.json |
| pack-gate | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ci-required/pack-gate-execution.json; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ci-required/pack-gate-evidence.txt |
| windows-lane | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ci-required/windows-lane-execution.json; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ci-required/windows-lane-evidence.txt |
| windows-lane-test | DEFERRED-TO-PR-CI (non-linux-runner) | runner_windows from runner-policy; Windows/amd64 CGO0 native test/selector closure checked; reach=["go.mod", "go.sum"]; default/integration vet at windows-vet.json when reached; /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ci-required/windows-reach.json |

deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
windows_reach: /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo/ci-required/windows-reach.json; separate actual Windows native-test closure and credential-provider closure; vet evidence when reached.

Admin approval: current CODEOWNERS assigns go.mod, go.sum, scripts/nogo-bundle-record.sh, tools/nogo/analyzers.bzl and tools/nogo/BUILD.bazel to gastownhall/gascity-admin. Merge authority arranges that approval.
Runtime surface: indirect fatih/color v1.18.0 to v1.19.0; all other changes are build-time tooling/tests/prose. No binary deployment requested.
PASS authorizes PR-open. Merge requires CI / required green on the exact PR head and every deferred job successful or legitimately path-filtered. MPR owns the merge, via mayor.
All raw evidence retained at /var/tmp/gc-deploy-ga-dbifc6z3.dvs6vpzo and /var/tmp/gc-heavy-gate/runs/ga-dbifc6z3.c3.

Lane isolation evidence:
GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.k3dwx7pz head=52dd615ae74a tree=c05e0cedc249 dir=/var/tmp/gc-fresh-tree.ZS1V1N modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.k3dwx7pz,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=67a249fe722773401d1a4b179dc57d1fca739202 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.ZS1V1N
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.k3dwx7pz head=52dd615ae74a tree=c05e0cedc249 dir=/var/tmp/gc-fresh-tree.fDzzZJ modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.k3dwx7pz,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=67a249fe722773401d1a4b179dc57d1fca739202 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.fDzzZJ
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.k3dwx7pz head=52dd615ae74a tree=c05e0cedc249 dir=/var/tmp/gc-fresh-tree.JTXtrV modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.k3dwx7pz,bazel-out,bazel-testlogs

ICU74 provenance:
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a03, head rbe-a14)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestIsGoTestExecutableRecognizesThisBinaryWhateverItIsCalled (base fb7e3c4f-3cd0-46dc-80e0-5e71a234833b and 1915629813, head 9957f8aa-0178-4b2b-9e40-f17463b2e521 and 2447760064)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, or a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory; the logs are not changed): TestProxyProcessReapRegistryMatchesAnEquivalentSpelling (base 3031306281, head 1479364632)

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-dbifc6z3.c3/evidence
