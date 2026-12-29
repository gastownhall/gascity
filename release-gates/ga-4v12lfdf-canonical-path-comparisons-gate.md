# Release gate: canonical path comparisons

**Verdict:** **PASS**

Gate PASS authorizes PR-open. Merge remains with MPR, after the required PR checks and native Windows jobs are green.

| Field | Evidence |
|---|---|
| Bead / build / review | ga-4v12lfdf / ga-3rkhtqsq / ga-culvcatj |
| Reviewed source | `52c76ef3bef3d92f810b0e7abf99af82125d360e` (resolved as a commit; provenance branch never used as a publish target) |
| Pinned base | `c7937c68f066cf865defb4f90865625ade26c845` (origin/main at gate time) |
| Canonical merged tree | `099d5c188ff5b9df41960f232dc1f7142776cbda` |
| Gate evaluated | 2026-12-16T22:11:08.175917+00:00 |
| Deploy mode / push remote | remote / fork (dry-run exit status receipt retained) |

merge_state: clean (conflict files: none); no rebase, force-push, or source rewrite.
gate_base_kind: current-tip
gate_base: c7937c68f066cf865defb4f90865625ade26c845
gate_head: 52c76ef3bef3d92f810b0e7abf99af82125d360e
review_carryover_verified: n/a (real re-review PASS at the exact source)
preflight: source commit-to-PR lookup returned []; target was not already merged.

## Criteria

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-culvcatj records the real round-1 re-review at the source above, not the obsolete carryover. No unresolved HIGH findings. |
| 2 | Acceptance criteria met | PASS | Six acceptance criteria independently checked against the source, the nine-site matrix below, and all five changed tests by name. |
| 3 | Full CI-equivalent tests and job accounting | PASS | Canonical recorder valid=true, exit0; all five main phases and required split-strict judge passed; native floor complete. Six CI leaf jobs accounted below. |
| 4 | No open HIGH findings | PASS | Review style/spec/security notes read in full; HIGH count0. Independent source inspection found none. |
| 5 | Final branch clean | PASS | Canonical scratch had empty porcelain after all checks. The deploy branch starts at reviewed source; only this gate record is added, then clean porcelain is required before publication. |
| 6 | Build/vet on recorded merge state | PASS | Hooks-off clean merge; isolated, detached remote Bazel build //... exit0, 1,531 targets. Nogo/policy and tagged importsvc nogo also passed. |
| 7 | One feature theme | PASS | Canonical filesystem identity and strict-resolution classification across infrastructure. BUILD registration and 97-to-98 integration action pin are required coverage for that theme. |

## Acceptance and classification

The design ga-iawy13.7 and refresh ga-9vystb are confirmed same-theme ancestors. Their IDs were accepted explicitly by the ancestry/cascade helper; no stack was detected, and the source has no internal .claude contamination. Seven source commits are authored and committed by the configured fleet identity. The deployer did not rewrite any identity.

All scoped calls were individually classified; comparison paths use the existing pathutil boundary, while the four existence checks retain their errors and adjacent canonical-path-exception explanations. In importsvc both operands of filepath.Rel are normalized, and the original repoRoot still forms the file URL. The secrets audit resolves each configured root strictly before containment; an empty city path fails closed.

| File / function | Class | Verified disposition |
|---|---|---|
| internal/beads/contract/connection.go sameScope | comparison | pathutil.SamePath; old normalizeScopePathForCompare removed |
| internal/doctor/checks.go sameDoctorScope | comparison | pathutil.SamePath |
| internal/doctor/checks_service_secrets.go withinCity | containment | pathutil.PathWithin; empty city rejects |
| internal/git/git.go canonicalWorktreePath | comparison | pathutil.NormalizePathForCompare |
| internal/importsvc/source.go canonicalizeLocalGitImportSource | relative path | NormalizePathForCompare on target and repoRoot |
| internal/doctor/checks_service_secrets.go secretsDirs | strict existence/security | EvalSymlinks error remains the fail-closed skip signal |
| internal/buildimage/context.go copyDirFiltered | existence | broken symlink skip and actual target mode retained |
| internal/runtime/k8s/staging.go walkTarSkipping | existence / TOCTOU | broken symlink skip and real target read retained |
| internal/transcriptmeta/transcriptmeta.go Write | existence / retry | missing transcript retry distinct from real fault |

The five migration tests cover symlinked parents with missing leaves and real-Git relative target imports. The existing strict-site package tests remain in the full suite. Pinned-tree grep found exactly four scoped raw calls, all adjacent to their justification. The classification matrix supplies acceptance criterion5. The complete build, nogo, full suite and integration tier cover criterion6. There is no new dependency, SDK primitive, or role name.

## Commands and fresh execution

test_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.7zztxpcl --base c7937c68f066cf865defb4f90865625ade26c845 --bead-json /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/bead-c3.json --owned /var/tmp/gc-heavy-gate/runs/ga-4v12lfdf.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-4v12lfdf.c3/evidence (detached service, official complete chain)
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: main plus native floor = 167323 PASS / 0 FAIL / 630 SKIP; split-strict separately = 21062 PASS / 385 expected-baseline FAIL / 155 SKIP.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-4v12lfdf.c3/evidence/remote/logs
split_strict_log_dir: /var/tmp/gc-heavy-gate/runs/ga-4v12lfdf.c3/evidence/remote/split-strict/logs
criterion3_valid: true
failure_attribution: none (no ordinary suite failure attributed)
waiver_ref: none (gascity has no waiver path)
heavy_mode: none (official classify); coverage_check: n/a; delta_gate: shadow/full, reason=not-gate-pr, no narrowing.
ci_lane_run: n/a (no workflow job, matrix, timeout, or required-check-list change)
platform_lane_log: n/a (no Windows-only diff-owned test)
criterion3_evidence_commit: 8b3510607c09fbae7368b150c6f1ec520ae5bed5 (recorded before launch at 2026-12-16T21:05:17.595662+00:00)

Runtime choice was remote-exec through the official isolation wrapper: gascity PASS-THROUGH, pinned bd1.4; no container/scrubbed-environment claim. Remote disk admission floor25GiB/free49.877GiB, cap2, no wait, no local fallback. Worker pins both match sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021. Certificate expires 2027-01-09.

C6: gate-step-run.py --threshold15 --max-wait1800 --poll-interval20 -- isolated-test-run.sh --bead ga-4v12lfdf -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0, 218.484s elapsed/165.13s critical, 29029 actions (25807 remote-cache, 2850 internal, 372 remote). The farm classification required no host wait.

Fast lane completed before runtime/suite launch, each in its own fresh tree, load threshold15/maxwait1800, isolation wrapper and gate-base.sh run:

### format

```text
#!/usr/bin/env bash
set -euo pipefail
/home/jaword/projects/gc-management/packs/actual/all/scripts/run-pinned-lint.sh -- make fmt-check
```

exit_status: 0; log: /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/fast-format.log

### policy

```text
#!/usr/bin/env bash
set -euo pipefail
timeout -k 1 10 /home/jaword/projects/gc-management/packs/gastown/scripts/rbe-local-rc.sh "$PWD"
make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'
make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks
```

exit_status: 0; log: /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/fast-policy.log

### drift

```text
#!/usr/bin/env bash
set -euo pipefail
timeout -k 1 10 /home/jaword/projects/gc-management/packs/gastown/scripts/rbe-local-rc.sh "$PWD"
BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync || exit 70
git diff --exit-code || { git status --short >&2; exit 1; }
```

exit_status: 0; log: /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/fast-drift.log

### complexity

```text
#!/usr/bin/env bash
set -euo pipefail
python3 /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/complexity-check.py
```

exit_status: 0; log: /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/fast-complexity.log

Complexity zero-growth(ii): base and merge make complexity-check both exit2 with identical SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90. COMPLEXITY_BASE_REF diff exit0: complexity: no threshold changes. Deleted over-limit functions: none. This is the documented zero-growth score; ga-q7p6is is already closed/no-op, not an open tracker or waiver.

Supplemental fast check for the added integration-tagged test: bazel build --config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix --define=gotags=integration //internal/importsvc:all; exit0, 5 targets, 20.952s. Integration tier disables validations, so this was run separately before the suite.

known_red_precheck: exit0 once, proceed; the routed-test-rows check was green, so stale tracker ga-1ptv4jey did not park the bead.

| Canonical main phase | Targets | Fresh remote test actions | Cache / retries / out-of-window |
|---|---|---|---|
| unit | 316 | 452 | 0 / 0 / 0 |
| acceptance | 8 | 26 | 0 / 0 / 0 |
| integration-packages | 41 | 98 | 0 / 0 / 0 |
| integration-full | 1 | 17 | 0 / 0 / 0 |
| integration-latency | 1 | 1 | 0 / 0 / 0 |

Main phase commands are the official gate-rbe chain: unit env -u MAKEFLAGS -u GNUMAKEFLAGS -u MFLAGS -u MAKELEVEL -u MAKEOVERRIDES -u MAKEFILES LANGUAGE=C make -k check, with its test target running bazel test --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 //...; acceptance uses --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests; integration packages uses --config=integration //test:integration_packages; full integration uses --config=integration //test/integration:integration_test with only the official latency-list skip; latency runs exactly the official two-name list in its dedicated measured phase. Exact command/phase receipts are retained below.

Latency: first attempt exit0, measured/clear; TestGcBdLatencyBudget PASS and TestGcSeatHookLatencyBudget PASS. Farm probe waited40s from load1=70.55 to49.90 (threshold50); test window5 readings, max49.90, over_threshold0. No timing deferral or retired attempt.

Native floor: all14 steps exit0, complete=true, no own top-up needed. Host load threshold15, wait0/timedout0, start6.45/max8.31/mean7.87 over7 readings. Remote admission slot released before native work. Native top-level counts24 PASS/0 FAIL/16 SKIP; these are already included in main counts above. The floor covers process/namespace groups, Darwin fsys compile and runner self-tests.

### Required strict lane

GATE_SPLIT_STRICT required=true result=pass shards=30 targets=2 reason="the workflow's Split-strict verdicts step exited 0"

The merged workflow Split-strict verdicts step is this lane's judge: phase_rc0/verdict_rc0, ratchet PASS, combined caps0 failures,0 new failures and0 missing reports. All30 BEP actions are PASSED, remote, uncached, first attempt and inside their phase windows. The raw Go output has385 failures: cmd/gc280 and internal/api105. Every one is in the committed known_failures.list; zero unknown or known-flaky entries. The baseline, verdict script and workflow are unchanged against the pinned base. Those raw counts are retained separately; they are not ordinary suite failures, a waiver, or 3a attribution.

### Diff-owned tests

diff_tests_executed:

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-4v12lfdf.c3/evidence/remote/logs logs=608 logs_with_results=536
test_counts: PASS=167323 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed:
  TestSameScope_ResolvesSymlinkedAncestorWithMissingLeaf PASS (unit-8544388e16a0d6b0cdb0.log)
  TestSameDoctorScope_ResolvesSymlinkedAncestorWithMissingLeaf PASS (integration-packages-1754410bc97955b8ecdf.log, unit-7bce503b7c011c7475f3.log)
  TestWithinCity_ResolvesSymlinkedAncestorWithMissingLeaf PASS (integration-packages-1754410bc97955b8ecdf.log, unit-7bce503b7c011c7475f3.log)
  TestCanonicalWorktreePath_ResolvesSymlinkedAncestorWithMissingLeaf PASS (unit-38863865c30d74fbadb6.log)
  TestCanonicalizeLocalGitImportSource_AcceptsRelativeTargetDir PASS (integration-packages-ea4cf96fd43d4fc7b8b0.log)
GATE_TEST_EVIDENCE_RESULT ok: 5 diff-owned tests verified by name
```

### SKIP justification

skip_justification: Every observed Go skip site is UNCHANGED and outside the five owned test bodies. The only shared hunks are the internal/git test import and scripts integration-budget metadata/helper changes. Import closures were computed under unit, integration and acceptance tags, with conservative baseline comparisons for every reached skipped test binary. Thirty-six serial focused base jobs compare the same parent test names and skip reasons at the pinned base; every comparison is exit0/pre-existing. Unreached packages have no shared/helper hunk in their test-binary closure. None of the skipped cases is being claimed as runtime coverage. They concern unchanged process/live-service gates, platform cases, opt-in registry/replay/simulation data, or explicit topology exclusions; all owned symlink/import cases passed. The live registry is also exercised by its actual CI job below.

Base comparison command: bazel test --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --test_sharding_strategy=disabled --test_output=all --test_filter=^(selected_parent_names)$, plus --config=acceptance or --config=integration for that phase and the table target. Strict variant targets use default tags, as in their canonical lane. Floor comparisons reproduce their original native commands and floor test_environment(). Exact selected names, scripts, commands and exits are retained in the ledger; every compare invocation exited0.

Remote inventory: core614 plus strict198 nested skip rows, 320 unique source sites; floor74 nested rows/47 sites, all UNCHANGED. Raw top-level counts differ because nested rows and phases are kept separately. Full reasons, source sites, ownership/explain blocks, import reach, and per-test comparisons are retained by hash below.

| Base comparison | Phase / target | Exit / compare | Result |
|---|---|---|---|
| 0 | acceptance / //test/acceptance:acceptance_test | 0 / 0 | COMPARE-SUMMARY head_skips=11 judged=11 pre-existing=11 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 1 | acceptance / //test/acceptance:beads_topology_matrix_doctor_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 2 | acceptance / //test/acceptance:beads_topology_matrix_native_lane_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 3 | acceptance / //test/acceptance:beads_topology_matrix_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 4 | integration-full / //test/integration:integration_test | 0 / 0 | COMPARE-SUMMARY head_skips=14 judged=14 pre-existing=14 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 5 | integration-packages / //cmd/gc:gc_test | 0 / 0 | COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 6 | integration-packages / //examples/gastown:gastown_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 7 | integration-packages / //internal/beads:beads_test | 0 / 0 | COMPARE-SUMMARY head_skips=17 judged=17 pre-existing=17 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 8 | integration-packages / //internal/doctor:doctor_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 9 | integration-packages / //internal/runtime/tmux:tmux_test | 0 / 0 | COMPARE-SUMMARY head_skips=13 judged=13 pre-existing=13 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 10 | integration-packages / //internal/session:session_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 11 | integration-packages / //test/conversationlane:conversationlane_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 12 | split-strict / //cmd/gc:gc_split_strict_test | 0 / 0 | COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 13 | split-strict / //internal/api:api_split_strict_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 14 | unit / //cmd/gc:gc_sim_exec_test | 0 / 0 | COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 15 | unit / //cmd/gc:gc_test | 0 / 0 | COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 16 | unit / //examples/gastown:gastown_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 17 | unit / //internal/api:api_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 18 | unit / //internal/beads/splittest:splittest_test | 0 / 0 | COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 19 | unit / //internal/beads:beads_test | 0 / 0 | COMPARE-SUMMARY head_skips=18 judged=18 pre-existing=18 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 20 | unit / //internal/config:config_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 21 | unit / //internal/connect/tokenrender:tokenrender_test | 0 / 0 | COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 22 | unit / //internal/dispatch:dispatch_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 23 | unit / //internal/doctor:doctor_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 24 | unit / //internal/formula:formula_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 25 | unit / //internal/gitcred:gitcred_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 26 | unit / //internal/molecule:molecule_test | 0 / 0 | COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 27 | unit / //internal/runtime/tmux:tmux_test | 0 / 0 | COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 28 | unit / //internal/runtime:runtime_test | 0 / 0 | COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 29 | unit / //internal/session:session_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 30 | unit / //internal/worker/workertest:workertest_test | 0 / 0 | COMPARE-SUMMARY head_skips=108 judged=108 pre-existing=108 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 31 | unit / //internal/workspacesvc:workspacesvc_test | 0 / 0 | COMPARE-SUMMARY head_skips=8 judged=8 pre-existing=8 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 32 | unit / //test/acceptance/helpers:helpers_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 33 | floor / cmd/gc | 0 / 0 | COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 34 | floor / internal/beads | 0 / 0 | COMPARE-SUMMARY head_skips=5 judged=5 pre-existing=5 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 35 | floor / internal/runtime/tmux | 0 / 0 | COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |

Permitted reason normalization (raw logs unchanged):

```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a09)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors (base 2980794626, head 1004136594)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors (base 2970616791, head 3139668627)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestProxyProcessReapRegistryMatchesAnEquivalentSpelling (base 1844857471, head 2847534694)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors (base 528146300, head 3659990559)
```

## CI-required accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.7zztxpcl c7937c68f066cf865defb4f90865625ade26c845 52c76ef3bef3d92f810b0e7abf99af82125d360e fork; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.7zztxpcl c7937c68f066cf865defb4f90865625ade26c845 52c76ef3bef3d92f810b0e7abf99af82125d360e fork; exit0; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-required/closure.txt |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit0; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-required/runner-policy.log |
| windows-lane | LOCAL-PASS | Four exact run steps, every exit0: GOOS=windows go build ./...; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-required/windows-lane.log |
| pack-gate | LOCAL-PASS | git ls-remote https://github.com/gastownhall/gascity-packs.git HEAD probe exit0. Exact Bundled gastown pack pin check and Live registry smoke (GC_TEST_GASCITY_PACKS_REGISTRY=main) steps exit0, job retries unchanged; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-required/pack-gate.log |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'; native blacksmith-4vcpu-windows-2025; official windows_reach.sh exit0, empty; no affected credential package or dependency; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-required/credential-windows-reach.json |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; native blacksmith-4vcpu-windows-2025; own conservative allowlist/explicit-step test-binary closure under Windows default+integration tags lists six changed paths, actual cross-compile job builds all packages/tests but does not execute native tests; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-required/windows-native-reach.json |

windows_reach: credential-provider-windows=none (official windows_reach.sh exit0); windows-lane-test=internal/beads/contract/BUILD.bazel, internal/beads/contract/connection.go, internal/beads/contract/connection_test.go, internal/git/BUILD.bazel, internal/git/git.go, internal/git/git_test.go
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

The native Windows allowlist has its own default/integration test-binary reach computation; the credential-only helper was not reused for it. The Linux Windows/Darwin job builds all default packages and compiles their tests, and nogo analyzers; it does not execute native Windows tests. Both deferred Windows jobs must be successful on the PR before merge. This distinction and the reached paths are carried into the mayor handoff.

## Compact canonical receipt

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-4v12lfdf.c3/evidence/remote","gate_base":"c7937c68f066cf865defb4f90865625ade26c845","gate_head":"52c76ef3bef3d92f810b0e7abf99af82125d360e","admission":{"class":"remote","floor_gib":25.0,"free_gib":49.876766204833984,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"c7937c68f066cf865defb4f90865625ade26c845","head":"52c76ef3bef3d92f810b0e7abf99af82125d360e","merge":"099d5c188ff5b9df41960f232dc1f7142776cbda","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"c160aebed0bce96074c44e65e19fe1e1409451e09403cc0f58f84afb1de83de0"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches internal/beads/contract/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1475.042},"farm_test_seconds":15571.175,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":79.104,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=70.55 load5=93.73 load15=48.42 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=40s load1=49.90 load5=85.31 load15=47.49 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=49.90 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 34.73 78.88 46.36 6/993 41034"],"window":{"readings":5,"max_load1":"49.90","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43740}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-4v12lfdf.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":6.45,"run_max_load":8.31,"run_mean_load":7.87,"run_readings":7,"wait_first_load":6.45,"wait_max_load":6.45,"wait_mean_load":6.45,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":220094}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":167323,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestSameScope_ResolvesSymlinkedAncestorWithMissingLeaf PASS (unit-8544388e16a0d6b0cdb0.log)\n  TestSameDoctorScope_ResolvesSymlinkedAncestorWithMissingLeaf PASS (integration-packages-1754410bc97955b8ecdf.log, unit-7bce503b7c011c7475f3.log)\n  TestWithinCity_ResolvesSymlinkedAncestorWithMissingLeaf PASS (integration-packages-1754410bc97955b8ecdf.log, unit-7bce503b7c011c7475f3.log)\n  TestCanonicalWorktreePath_ResolvesSymlinkedAncestorWithMissingLeaf PASS (unit-38863865c30d74fbadb6.log)\n  TestCanonicalizeLocalGitImportSource_AcceptsRelativeTargetDir PASS (integration-packages-ea4cf96fd43d4fc7b8b0.log)\nGATE_TEST_EVIDENCE_RESULT ok: 5 diff-owned tests verified by name\n"}
```

## Retained evidence

Full full canonical execution retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-4v12lfdf.c3/evidence/execution.json; SHA256 07b00999b8dd25362a096faf9e3efd4f9b02a1eb7199a39b506b9d85cf61b03e.
Full actual canonical phase commands retained: 7 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/canonical-command-output.log; SHA256 4a4038a26ad7e990417b71508cf1d8ad181f9b97b38bb7b81701271e8543a835.
Full base comparison command ledger retained: 902 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-command-ledger.json; SHA256 3968ed93cb7e421474b37b413e5c26e7fbb68c0ff4d689afb523f38445f9d7aa.
Full base comparison driver retained: 94 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/run-base-skips.py; SHA256 0662226268be87581a88396b8df13be14f70852434c3019291f5c00f85c26144.
Full main phase and owned evidence retained: 11 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/test-evidence-canonical.txt; SHA256 a165cd74fdbc0b27bf2c39cfd88727a873a72c8fa8c9984974a40971720bae35.
Full strict raw Go evidence retained: 56 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/test-evidence-split-strict.txt; SHA256 28ca6a4e0575176449256a6c39e223636d1fd516a68dd0323925eacf0793d3cc.
Full strict known-baseline audit retained: 405 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/strict-baseline-audit.json; SHA256 17d55105eb4cb9a5a5e188a3e685d082c05706e72186d6b8fa780787ba787e53.
Full all remote skip inventory retained: 7310 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/all-remote-skip-inventory.json; SHA256 9e58413a364ca968c988860d2c60f84fb777f3247b4e8f42a2bfe07e5fca0924.
Full remote skip source-site proof retained: 320 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/skip-sites-merged.txt; SHA256 11b76ee4a93e4f977bb1aac0577c1c0e5acbd1aeaedf42e08b6d06a27f031fc9.
Full floor skip reasons retained: 520 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/floor-skip-reasons.json; SHA256 2b23573c345c6abce590ca4ee8da896aaf20a8d1a3b34ecc7c3d4dcc16b4b810.
Full floor skip source-site proof retained: 47 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full shared-hunk ownership explain retained: 338 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/diff-owned-explain.txt; SHA256 f82bda55b9a4081d3468cd616c5429f1e65563640a8134b6305441a6daabd697.
Full test-binary import reach retained: 284 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/skip-reach.json; SHA256 87d390a383f260c9cd999b970160bc40ab0637e28e9214accfa636af211eb908.
Full base SKIP comparison plan retained: 1017 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-plan-final.json; SHA256 eed303cff0ac0599cfcc542ea8ded50313f9255a9e1e372d4226e0c519cdeed4.
Full base SKIP comparison result index retained: 1010 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-results.json; SHA256 8097e20193dc9bbfcd0b7fae300f67ba7acb485ed869d21ffc11efe1647c0a59.
Full complexity comparison retained: 19 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/complexity-results.json; SHA256 235ecfa1d2425764fc9ff0fe0ce35e38d0fe57c3de6aef80d9dc103ce3d9db51.
Full source raw-call classification retained: 54 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/remaining-evalsymlinks-sites.txt; SHA256 c7304f3003ae0d528189f79a8a5cd91431d342fdf15d66261f155e09102499b2.
Full CI accounting retained: 105 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-accounting.json; SHA256 531e22b061784e9f1dac16402a0105c063d0db950ad0bab682a0c8c0d06f5601.
Full CI closure retained: 17 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-closure.txt; SHA256 fe7142b566e1911690dded443e4ae99d155894c185bf935a126671d272b2248f.
Full native Windows reach retained: 260 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-windows-native-reach.json; SHA256 977dbb9a46ed74a6f69799be8ea81b778d56536db8af147a774b50905c09799a.
Full credential Windows reach retained: 11 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-credential-windows-reach.json; SHA256 7fbc9239226b197df97231c1d947b9806c936f6261799315f337fce78da912e3.
Full pack registry probe retained: 11 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-pack-registry-probe.json; SHA256 be552f3d44051c7914432b59218ec52b130cfde3cc9be74b8ffdc5b526d4a332.
Full runner policy log retained: 11 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-runner-policy.log; SHA256 35f44685205bd9b8894d375ccdbd87cce0c4d24e9c1175ae5819a0d1660fdc26.
Full Windows cross compile log retained: 540 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-windows-lane.log; SHA256 94a44bdd21f6dcc8ffb2feeac2f4968ffeb52f2c536c488b9870512efe763a24.
Full pack compatibility log retained: 21 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/ci-pack-gate.log; SHA256 f5beaa99b735362b7f0806def1461e3d1fa7ff63a836f4233e3f0da1d719dd0d.
Full base comparison job 0 retained: 12 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-0-compare.txt; SHA256 7ee0fbd9ebdcd9e01e0a8fe26e2bea4d56de3aa356fc4e9a319aa13f63486d55.
Full base comparison job 1 retained: 2 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-1-compare.txt; SHA256 2c434eb2de92311e1ad07faf07265aab199e6594f93984964eb13f2d1cb2de15.
Full base comparison job 2 retained: 2 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-2-compare.txt; SHA256 2c434eb2de92311e1ad07faf07265aab199e6594f93984964eb13f2d1cb2de15.
Full base comparison job 3 retained: 2 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-3-compare.txt; SHA256 2c434eb2de92311e1ad07faf07265aab199e6594f93984964eb13f2d1cb2de15.
Full base comparison job 4 retained: 15 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-4-compare.txt; SHA256 c5e3071a1946f5b73639b4261e74366b95831c6744797083a385a054df4c71f6.
Full base comparison job 5 retained: 75 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-5-compare.txt; SHA256 ee5c73d95cb17ef5d7a0da689fd0656de3e37dbc726cbefd9e256aafee38b848.
Full base comparison job 6 retained: 4 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-6-compare.txt; SHA256 d3a95483e466c5420c820748010ee2251f47bfe511249b763ac92617b6c9939d.
Full base comparison job 7 retained: 19 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-7-compare.txt; SHA256 e8bdd2af790bb0bed2a3074173149f2c623b7281a5df2db411a994ab24328732.
Full base comparison job 8 retained: 4 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-8-compare.txt; SHA256 e4c0fc9f85d322a15d09772154eb09caaa33e2f3e15a7b57f8648f1d79f029a5.
Full base comparison job 9 retained: 14 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-9-compare.txt; SHA256 2b62765ce18cabb0e63b737922fafa604d3a2d6e9b781910698f372a7e9076bc.
Full base comparison job 10 retained: 4 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-10-compare.txt; SHA256 a4095a86fd78f01383d4714f16a495dfd5080dc74f9f6374631732efbc90e8ca.
Full base comparison job 11 retained: 2 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-11-compare.txt; SHA256 ced7a196343add7aa9b45895d2fd937692337d757924a62995706c02edd0e5d5.
Full base comparison job 12 retained: 196 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-12-compare.txt; SHA256 dc5d4ae2c8cf64006cce847179e6481c57f975fe3b901b4e8ece02725a0991be.
Full base comparison job 13 retained: 4 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-13-compare.txt; SHA256 8825dbd490bfae1b2fc5034c93a566851245d4116ce146446ea7028a824be4e9.
Full base comparison job 14 retained: 5 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-14-compare.txt; SHA256 3d397bc7e44176c97685a79878ecce7dc48835491c501d5224a928a976b0b973.
Full base comparison job 15 retained: 196 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-15-compare.txt; SHA256 a30524da56df860dcf23b97a9387321aaf7499e9454a22aacb65c2ce0479b749.
Full base comparison job 16 retained: 4 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-16-compare.txt; SHA256 542e85ce8880d44cc02d8afd6e01f4ecaf820c4c819532800e5ee64051169431.
Full base comparison job 17 retained: 4 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-17-compare.txt; SHA256 8825dbd490bfae1b2fc5034c93a566851245d4116ce146446ea7028a824be4e9.
Full base comparison job 18 retained: 3 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-18-compare.txt; SHA256 e00c0c405d544aadf2913625e5f5cef48b0a52d5e229ead3bff28ef2b45499d0.
Full base comparison job 19 retained: 20 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-19-compare.txt; SHA256 7a7cec76c73d4f53fb87ee9fba844a52ca0a2491499c76a150929a3954701cb5.
Full base comparison job 20 retained: 2 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-20-compare.txt; SHA256 9e26e3b23bec774e83cbacb442d7919268757ba2b0a8d0ad1b0a49c0e775dbda.
Full base comparison job 21 retained: 3 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-21-compare.txt; SHA256 f4d2b63156b263a7b51b3b7408c10097f4466b1e1f521352567d53d93b9ff50c.
Full base comparison job 22 retained: 2 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-22-compare.txt; SHA256 d33006d7cad3bd8f2d1dbebcb97e78cbddcc37b74388627fe875eee979ab18f6.
Full base comparison job 23 retained: 4 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-23-compare.txt; SHA256 e4c0fc9f85d322a15d09772154eb09caaa33e2f3e15a7b57f8648f1d79f029a5.
Full base comparison job 24 retained: 2 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-24-compare.txt; SHA256 cdce5114a87372c276187cef7089902fd73864d150b1d6df41b52aa783b21f7e.
Full base comparison job 25 retained: 2 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-25-compare.txt; SHA256 33d47d43caac6639b8e737d3632fb899c79518e17526b5975effb772cf93ed90.
Full base comparison job 26 retained: 2 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-26-compare.txt; SHA256 592f7fb6695895f0d11741f60bec054b364408e5dc1cd52c4b637ca37e1a46ba.
Full base comparison job 27 retained: 3 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-27-compare.txt; SHA256 771405ff0a5240a7e90fa8d9697e001f358d0aa159f3208a3152f3fe991085d7.
Full base comparison job 28 retained: 3 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-28-compare.txt; SHA256 ae3f49bc23b1f01f4c86400156d477b7a1c6313b1f571b0790a28c239a75af9e.
Full base comparison job 29 retained: 4 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-29-compare.txt; SHA256 a4095a86fd78f01383d4714f16a495dfd5080dc74f9f6374631732efbc90e8ca.
Full base comparison job 30 retained: 109 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-30-compare.txt; SHA256 f8659b6b99aa4222e1e958f21b7c3e192769a7ec33f16a98c73fb423a1e131fd.
Full base comparison job 31 retained: 10 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-31-compare.txt; SHA256 362c126aac87e4417751cafb055e2c45e848cf37d88d2eed65993e8489eeaa77.
Full base comparison job 32 retained: 4 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-32-compare.txt; SHA256 b4b078a4daadcbf94951b6f08d8625d6ba1950a8050f97a09b293c827944ea62.
Full base comparison job 33 retained: 37 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-33-compare.txt; SHA256 20718ca174b4326e6dd20863f0f9837d3b040471accf063729bc34d9f9935a52.
Full base comparison job 34 retained: 7 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-34-compare.txt; SHA256 7c2c37d1bc04ff36c241b2d43ad1c59784787a34ef1c5a401606c7dce72aecb4.
Full base comparison job 35 retained: 5 lines; /var/tmp/gc-gate-ga-4v12lfdf-wdd60e3n/base-skip-job-35-compare.txt; SHA256 0d186793c6937fa2cdc9835bddb81650fe6edd1b2158e08cef37fb86d11c2874.

The remaining old untracked gate drafts belong to previous holds and are backed up by byte hash. They are excluded from this deploy branch and restored only on the role branch. The deploy source was never replaced by a shared builder branch tip. Publication qualification, record size, source-presence and safe-target guards run before push.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-4v12lfdf.c3/evidence
