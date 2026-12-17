# SELinux ACL fixture: PR10020 refresh gate

**Verdict:** **PASS**

bead: ga-2nzy91ki
review: ga-d2xubz13 (fresh PASS at the exact source)
reviewed_commit: 4326ed9b17d0bab69d8f3c108b6bd077ff5848f7
deploy_mode: remote
base_ref: origin/main
gate_base_sha: e660e7e8ef47970635d6e1530fe4a19c7b7d6d97
gate_base_kind: current-tip
merge_state: clean (origin/main@e660e7e8ef47970635d6e1530fe4a19c7b7d6d97)
merge_commit: f510644af604c4da86e7f49de7d7b2c61a3a504c
merge_tree: 8373ff819086a22af26b3246908f37347584bb41
merge_validation: canonical clean merge built and tested; hooks disabled only for its scratch merge commit. The reviewed source is preserved; merge-time validation belongs to MPR.
same_pr: mayor-stamped PR10020, deploy/ga-9wdhr08i-gate; no second PR. Existing earlier receipt is context, not this clearance.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Fresh review ga-d2xubz13 names the exact resolved source above, with no findings. No branch-tip substitution or review carryover. |
| 2 | Acceptance met | PASS | Both owned tests pass by name on the farm and on this SELinux Enforcing host. Local supplement: 23 PASS / 0 FAIL / 0 SKIP including seven ls-marker rows and both POSIX ACL leaves. The fixture replaces the final SELinux/ACL marker and resets output before each shared-fixture writer leaf. Production writer and Go twin unchanged. |
| 3 | Tests and required lanes | PASS | One complete full-scope canonical run, exit80, accepted under gm-sa498 after attributing its sole non-owned graph-create failure under all four clauses below. Raw 166769 PASS / 1 FAIL / 627 SKIP retained. Required strict30, latency and all14 native-floor commands pass. Skip audit and six required CI leaves accounted below. No waiver or candidate retry. |
| 4 | No high-severity findings open | PASS | Exact-source review reports no style or security findings; no unresolved HIGH findings. |
| 5 | Feature branch clean | PASS | Source validation tree is clean. Publication adds only this record atop the reviewed source and requires post-commit clean status before pushing. |
| 6 | Merge state and build | PASS | Clean merge over the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... exit0, 1531 targets, 29029 actions, 59.671s. Nogo/lint passed independently. |
| 7 | Single feature theme | PASS | One ACL test-harness fix plus its receipts and reviewed merge-only refresh. Ancestry/cascade scope passed with the verified build/original deploy lineage. No internal-doc contamination or independent feature. |

## Source and acceptance

The reviewed refresh descends from PR10020's verified old head 661fa4bcf83b37fa386dcac84ec96f9d95a76905. Its net diff against the gate base contains only cmd/gc/dolt_secure_file_priv_shell_test.go and the existing ga-9wdhr08i receipt. The test blob equals the original reviewed ACL fix; production shell writer and Go twin have no diff. The new removal helper has only per-test temporary config inputs. The changed fake-ls branch replaces a trailing dot/plus before adding plus; the seven-case table exercises plain, SELinux and existing ACL markers. Complexity acceptance: n/a (test-only diff; no such clause).

Focused acceptance is supplementary evidence, not the full-suite claim. Command:

```text
bazel test --config=integration --strategy=TestRunner=local --nocache_test_results --test_sharding_strategy=disabled --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/deployer-intake-vzobjeav/selinux-acceptance-evidence/selinux.bep.json '--test_filter=TestGcBeadsBdShellConfigWriterUserPrivateGroupAncestor|TestShellOwnedOnlySetupACLMarksLikeLs' //cmd/gc:gc_test
```

BEP verifies one fresh attempt1 local test action, inside the recorded window, no cached flags. GNU ls9.10; SELinux Enforcing. Canonical remote by-name evidence:

```text
diff_tests_executed:
  TestGcBeadsBdShellConfigWriterUserPrivateGroupAncestor PASS (integration-packages-18745ddf7d62465654f5.log, unit-263adabefbd9bcdb5787.log)
  TestShellOwnedOnlySetupACLMarksLikeLs PASS (integration-packages-568812e4d525bdd1f974.log, unit-3c81fb4cd7a9082c6489.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
```

## Criterion3

test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none (official classifier)
coverage_check: n/a (no listed heavy package owned/reached)
fallback_reason: none
raw_exit_code: 80
criterion3_valid: false (raw execution.json; intentionally unchanged)
criterion3_valid_if_attributed: true
gate_judgment: PASS under the complete-exit80 rule, after every pending row passes clauses1-4
waiver_ref: none
ci_lane_run: n/a (no CI configuration change)
platform_lane_log: n/a (no Windows-tagged diff-owned test)
test_counts: 166769 PASS / 1 FAIL / 627 SKIP; result lines summed over605 retained main/floor logs, not unique tests
owned_topup: none needed; both owned tests pass in unit and integration-package logs
floor_topup: all14 own commands exit0; no coverage stitch with another canonical run
latency_leg: both budgets PASS in the clear-probe lane; waited20s, five readings, maximum load1 44.76 below50
split_strict: required, workflow verdict PASS,30 shards; raw strict output retained separately
skip_justification:883 named farm/strict/native events,319 unchanged source sites, zero unresolved/owned skips; shared-hunk comparisons below
known_red_precheck: proceed; check-routed-test-rows green on merge tree (tracker ga-1ptv4jey stale)
delta_gate: shadow; full, reason not-gate-pr; not applied
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-2nzy91ki.c3/evidence/remote/logs; strict logs in remote/split-strict/logs; native originals in remote/floor-logs

Canonical detached invocation:

```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-2nzy91ki.c3 --key 8373ff819086a22af26b3246908f37347584bb41 -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-2nzy91ki ISOLATED_TEST_MIN_FREE_GB=45 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.eqx92lxr --base e660e7e8ef47970635d6e1530fe4a19c7b7d6d97 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/deployer-intake-vzobjeav/c3-bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-2nzy91ki.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-2nzy91ki.c3/evidence
```

| Phase | Fresh remote test actions | Result |
|---|---:|---|
| unit | 451 | PASS |
| acceptance | 25 | PASS |
| integration-packages | 97 | PASS |
| integration-full | 17 | one attributable named failure |
| integration-latency | 1 | PASS |
| required split-strict | 30 | workflow verdict PASS |

Fast lane passed before runtime/suite: pinned format, nogo whole-tree lint and release-dist/routed-row/split-topology/residency shell guards, make bazel-sync plus git diff --exit-code. Every fast lane used a separate fresh merged-tree view. Rootless Podman socket ping and ICU74 recorded-library checks passed. make check-hooks confirmed .githooks active; publication keeps the pre-commit hook.

### Failure attribution (one row, no retry)

failure_attribution: TestAdoptPRFormulaCompileAndRun -> ga-dam21ir0 | clause3(a), MECHANISM

- Clause1: not owned; test/integration/review_formula_test.go:141 UNCHANGED (function and file shared hunks untouched). The changed config-removal helper, fake-ls branch and comment are confined to cmd/gc tests.
- Clause2: matching OPEN tracker created2026-12-11T12:38:46Z, before this run; record opened, exact Error1213/40001 graph-create signature confirmed. Sighting comment verified; its initially mistyped shard number was corrected from the retained manifest. Authoritative action shard=10, attempt=1; raw log SHA256 2824a7cf5e19dad6918d2b8272b8dbeeeb3d4ca5cb5367c197b514bb10455bae.
- Clause3(a): integration-tagged test import closure has70 module-package directories and excludes cmd/gc. The changed file is a cmd/gc TestGoFile, excluded from the production CLI. This fixture's graph-create path, production/embedded inputs and formulas are unchanged. No base rerun needed for this decisive mechanism proof.
- Clause4: no changed test/integration path. This is the first occurrence in this refreshed gate; the earlier PR receipt records zero failures. No candidate retry or fresh canonical restart was made.

The raw full-integration failure remains in execution.json and its counts. The canonical run finished every other phase, required strict, local floor and by-name loop before exit80; the runner explicitly says valid if attributed. This is methodology under the standing four-clause rule, not a waiver. The automated remote pre-push skip does not qualify at raw exit80; publication therefore keeps the normal pre-push suite.

### Skip accounting

Five same-pinned-base/same-lane named measurements: unit195, integration73, simulator4, strict195, native36, total503 pre-existing cmd/gc events. No new, reason-changed, diff-owned or unreasoned skip. All other packages' printed guards are unchanged and unreachable from the private test helpers. Environment-absence skips received the canonical native attempt; every remaining printed reason and its source/mechanism is in the ledger. No raw log was rewritten.

```text
COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a14)
COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

The first base-comparison setup stopped before any Bazel/BEP/test because my wrapper named the runtime-config helper in the wrong directory. Its log is retained. Corrected helper setup used a new service directory; the candidate was never retried. Source mapping of shared conformance.go filenames was resolved against the actual runtimetest imports, fencedStart caller lines and printed guard; no test execution was repeated for mapping.

## Required CI accounting

ci_required_closure: ci_required_triggers.py at the canonical merged tree, pinned base/source, fork; exit0; ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs

| Job | Status | Evidence under accounting directory |
|---|---|---|
| runner-policy | LOCAL-PASS | own workflow selector; EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH=; exit0; runner-policy-output.txt |
| changes | LOCAL-PASS | ci_required_triggers.py exit0; all three path filters false; suite_mode filtered; closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | all four own workflow run commands exit0; Windows and macOS build/test compilation; windows-lane-results.json and step logs |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows selects blacksmith-4vcpu-windows-2025; own native-test import closure computed, not substituted by the credential-provider closure |

accounting_dir: /home/jaword/projects/gc-management/.gc/artifacts/deployer-intake-vzobjeav/ci-required
windows_reach: none; own native Windows allowlists plus herdr and selector tool, GOOS=windows GOARCH=amd64 CGO_ENABLED=0, 98 module-package directories; query exit0; changed paths in closure: []
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_precondition_gaps: none

Cross-compile job's own commands (compile-only, no native Windows execution):

```sh
GOOS=windows go build ./...  # exit 0
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...  # exit 0
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...  # exit 0
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...  # exit 0
```

This PASS authorizes publishing the refreshed PR, not merging it. Merge requires CI / required green on the exact published head and windows-lane-test success there. The existing MPR vulnerability human-hold belongs to mayor/MPR to clear after refreshed-head checks turn green.

## Load and isolation evidence

C6 was farm/no-wait per gate-step-run. Native C3 floor: {"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":12.94,"run_max_load":16.67,"run_mean_load":15.74,"run_readings":7,"wait_first_load":12.94,"wait_max_load":12.94,"wait_mean_load":12.94,"wait_readings":1,"read_errors":0}. Local phases used the isolation wrapper and45GiB floor; remote admission is in the compact record. Policy's bounded wait timed out and proceeded as allowed, with its actual high start load recorded. Generated drift used the formula's fresh-view command, with no extra wait. Full fresh-view/base/load lines:

```text
fast-format: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.eqx92lxr head=f510644af604 tree=8373ff819086 dir=/var/tmp/gc-fresh-tree.gLmvrv modified=0 untracked=0 ignored=1 ignored_names=.bazelrc.local
fast-format: GATE_BASE_RECORD base=e660e7e8ef47970635d6e1530fe4a19c7b7d6d97 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.gLmvrv
fast-format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.46 run_max_load=17.37 run_mean_load=15.93 run_readings=8 wait_first_load=20.06 wait_max_load=20.61 wait_mean_load=17.69 wait_readings=8 read_errors=0
fast-policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.eqx92lxr head=f510644af604 tree=8373ff819086 dir=/var/tmp/gc-fresh-tree.1oevLQ modified=0 untracked=0 ignored=1 ignored_names=.bazelrc.local
fast-policy: GATE_BASE_RECORD base=e660e7e8ef47970635d6e1530fe4a19c7b7d6d97 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.1oevLQ
fast-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=601 wait_timed_out=1 run_start_load=39.92 run_max_load=38.14 run_mean_load=38.14 run_readings=1 wait_first_load=18.53 wait_max_load=40.06 wait_mean_load=31.37 wait_readings=21 read_errors=0
fast-drift: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.eqx92lxr head=f510644af604 tree=8373ff819086 dir=/var/tmp/gc-fresh-tree.5dtMiL modified=0 untracked=0 ignored=1 ignored_names=.bazelrc.local
fast-drift: GATE_BASE_RECORD base=e660e7e8ef47970635d6e1530fe4a19c7b7d6d97 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.5dtMiL
fast-runtime: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.eqx92lxr head=f510644af604 tree=8373ff819086 dir=/var/tmp/gc-fresh-tree.oi5zg8 modified=0 untracked=0 ignored=1 ignored_names=.bazelrc.local
fast-runtime: GATE_BASE_RECORD base=e660e7e8ef47970635d6e1530fe4a19c7b7d6d97 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.oi5zg8
fast-runtime: LOAD_GATE_SUMMARY threshold=15 waited_seconds=300 wait_timed_out=0 run_start_load=14.47 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=28.26 wait_max_load=28.26 wait_mean_load=20.61 wait_readings=11 read_errors=0
skip-baseline-2: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.71 run_max_load=14.01 run_mean_load=12.05 run_readings=6 wait_first_load=11.71 wait_max_load=11.71 wait_mean_load=11.71 wait_readings=1 read_errors=0
selinux-local: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.eqx92lxr head=f510644af604 tree=8373ff819086 dir=/var/tmp/gc-fresh-tree.MUBH7L modified=0 untracked=0 ignored=2 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/
selinux-local: GATE_BASE_RECORD base=e660e7e8ef47970635d6e1530fe4a19c7b7d6d97 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.MUBH7L
selinux-local: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.61 run_max_load=19.71 run_mean_load=17.95 run_readings=5 wait_first_load=12.61 wait_max_load=12.61 wait_mean_load=12.61 wait_readings=1 read_errors=0
ci-runner-policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.eqx92lxr head=f510644af604 tree=8373ff819086 dir=/var/tmp/gc-fresh-tree.AlfObp modified=0 untracked=0 ignored=2 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/
ci-runner-policy: GATE_BASE_RECORD base=e660e7e8ef47970635d6e1530fe4a19c7b7d6d97 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.AlfObp
ci-runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.42 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=19.72 wait_max_load=19.72 wait_mean_load=16.85 wait_readings=8 read_errors=0
ci-windows: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.eqx92lxr head=f510644af604 tree=8373ff819086 dir=/var/tmp/gc-fresh-tree.g0slYe modified=0 untracked=0 ignored=2 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/
ci-windows: GATE_BASE_RECORD base=e660e7e8ef47970635d6e1530fe4a19c7b7d6d97 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.g0slYe
ci-windows: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.98 run_max_load=22.68 run_mean_load=18.67 run_readings=7 wait_first_load=13.98 wait_max_load=13.98 wait_mean_load=13.98 wait_readings=1 read_errors=0
```

Owned Bazel output bases were released and their absence verified; throwaway views were removed after their jobs. Per-job logs are retained outside them. All source/tests and baseline witnesses use the pinned SHA, never a moving main ref.

## Retained evidence

Evidence root: /home/jaword/projects/gc-management/.gc/artifacts/deployer-intake-vzobjeav
Canonical run: /var/tmp/gc-heavy-gate/runs/ga-2nzy91ki.c3
City evidence commit: d43d635ada756e7bcfe90560475a48a248cea4d4

Full raw execution retained: 6222 lines; /var/tmp/gc-heavy-gate/runs/ga-2nzy91ki.c3/evidence/execution.json; SHA256 3d9513592266efb132977b5bdac78cbf963b7bc5755117af5b1f061e694155d2.

Full failure attribution retained: 30 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-intake-vzobjeav/failure-attribution.json; SHA256 e0f777fa761820c3feec7896a5ba3740be245ec7ada16208c8becfb57daaf8cf.

Full failure mechanism retained: 13 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-intake-vzobjeav/failure-mechanism-proof.json; SHA256 0b90dc89415bd7e01d9a1803e2c9d724adee77f1fc2cc176c6b68b7ae9eb3ca6.

Full skip ledger retained: 11481 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-intake-vzobjeav/skip-accounting/skip-ledger.json; SHA256 88eb40b599784b97a1e31a695ab1b24b0a84ffa587b8efa5cc1bbbfc270a925c.

Full skip site proof retained: 319 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-intake-vzobjeav/skip-accounting/skip-sites-all.txt; SHA256 65c1a5f193fba6cd7dfb4930f34eb0060a02a7daf8f27432911cc1965f008a90.

Full skip summary retained: 40 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-intake-vzobjeav/skip-accounting/summary.json; SHA256 d767622d81cdcfe6c656825f0d7e75d14548c532dd1482743d538c2ff1bc27cf.

Full SELinux supplement retained: 28 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-intake-vzobjeav/selinux-acceptance-evidence/result.json; SHA256 5d4966c0d203835475167cdbe6e5818c75aca43dd2fdd4f070099f86d70df668.

Full CI accounting retained: 32 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-intake-vzobjeav/ci-required/accounting.json; SHA256 0157e04d21981be0b53b6675ce733391d99d3790899f4966d89866eb50c3ffc2.

Compact raw execution (large arrays elided; complete original retained above):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":80,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-2nzy91ki.c3/evidence/remote","gate_base":"e660e7e8ef47970635d6e1530fe4a19c7b7d6d97","gate_head":"4326ed9b17d0bab69d8f3c108b6bd077ff5848f7","admission":{"class":"remote","floor_gib":25.0,"free_gib":63.307884216308594,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"e660e7e8ef47970635d6e1530fe4a19c7b7d6d97","head":"4326ed9b17d0bab69d8f3c108b6bd077ff5848f7","merge":"f510644af604c4da86e7f49de7d7b2c61a3a504c","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"c24e6c449599cb0962b1505358fca17bd88fd67ab95cf6ddd8757e8e607ef15e"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/dolt_secure_file_priv_shell_test.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1471.46},"farm_test_seconds":13960.19,"criterion3_valid":false,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":59.093,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=62.41 load5=46.54 load15=22.36 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=44.76 load5=43.54 load15=21.88 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=44.76 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 34.01 41.17 21.57 6/927 41178"],"window":{"readings":5,"max_load1":"44.76","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43095}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-2nzy91ki.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":12.94,"run_max_load":16.67,"run_mean_load":15.74,"run_readings":7,"wait_first_load":12.94,"wait_max_load":12.94,"wait_mean_load":12.94,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":101},"top_level_counts_by_reason_class":{"other":252,"environment-absence":54},"tests":{"elided_array":{"items":612,"bytes":219506}}},"remote_exit_code":80,"pending_test_attribution":[{"test":"TestAdoptPRFormulaCompileAndRun","job":"//test/integration:integration_test","phase":"integration-full","log":"integration-full-0c1c194fca4897b865f3.log"}],"criterion3_valid_if_attributed":true,"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":166769,"FAIL":1,"SKIP":627},"diff_tests_executed":"diff_tests_executed:\n  TestGcBeadsBdShellConfigWriterUserPrivateGroupAncestor PASS (integration-packages-18745ddf7d62465654f5.log, unit-263adabefbd9bcdb5787.log)\n  TestShellOwnedOnlySetupACLMarksLikeLs PASS (integration-packages-568812e4d525bdd1f974.log, unit-3c81fb4cd7a9082c6489.log)\nGATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name\n"}
```
