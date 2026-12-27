# Dolt executable-fixture planning record release gate

**Verdict:** **PASS**

Evaluated 2026-12-22T05:26:17.065012+00:00; deploy ga-0ohdfk24; source work ga-4xd4ctpb.

- reviewed_source: 453805966f9816853bc28d0ff2224a14f9d42163
- gate_base: 380949c49fe0ac6f06994ebb9230a21abd89873a
- tested_merge: 562fad21eec3260b248036ebb0a287817cf7f110
- merge_state: clean (origin/main@380949c49fe0ac6f06994ebb9230a21abd89873a)
- gate_base_kind: current-tip
- merge_validation: clean merged tree built and tested; exact-head CI and docs/merge-time-guarantee.md govern merge if main advances.
- deploy_mode: remote; push target fork; PR base main. Source docs/ga-4xd4ctpb-dolt-fixture-race is provenance only. Publish from isolated deploy/ga-0ohdfk24-gate.

| Criterion | Verdict | Evidence |
|---|---|---|
| 1 Review PASS | PASS | Source PR10164 is authored by quad341. Exact-head MPR auto-merge review is tagged at 453805966f9816853bc28d0ff2224a14f9d42163, issuecomment7918239254; captured source-pr.json. The implementation review on a different code commit is not substituted for this document review. |
| 2 Acceptance | PASS | Read all76 added lines: one executable-writer inventory, open/write/close fork exclusion, preserved parallelism and assertions, pinned-toolchain mechanism proof and exact race/integration requirements. This is the plan; its implementation separately landed through PR10175. No new implementation or stress-test execution is claimed by this documentation diff. |
| 3 Tests and CI accounting | PASS | Full five-phase uncached remote suite,14 native floor jobs and complete six-LEAF accounting below. Native Windows execution explicitly deferred. |
| 4 Review findings | PASS | Exact-head MPR review approves as-is; no unresolved HIGH finding or external engagement. |
| 5 Clean branch | PASS | Source/validation trees clean; only this gate record is carried and committed during publication, with final clean status required before push. |
| 6 Merge state and build | PASS | Clean merge 562fad21eec3260b248036ebb0a287817cf7f110; bazel build --config=remote-exec --noremote_local_fallback //... exit0,1531 targets,81.154s, nogo included. |
| 7 Single theme | PASS | Sole source change is engdocs/plans/dolt-fake-exec-race.md;76 added planning lines, no code/config/test changes. |

Evidence and full suite:

- proof_root: /var/tmp/gc-heavy-gate/runs/ga-0ohdfk24.c3
- source PR metadata/review, exact diff and owned-test explanation: proof/context/.
- Ancestry scope guard PASS once for immutable source/base, accepted ids ga-0ohdfk24 and ga-4xd4ctpb; no stack. Cascade/id-free claims none. No source branch push or rebase authorized.
- Criterion6: proof/fast/build-result.log. Farm executor proven by GATE_STEP_RUN class=farm/no-wait; hooks disabled only for scratch merge creation.
- policy_lane: changed-Go format (no Go changes), git diff --check, make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary and the full make lint nogo recipe; PASS in separate fresh views. proof/fast/fast-result.log.
- drift_lane: make bazel-sync then git diff --exit-code; PASS in its own fresh view, before suite launch.
- API/spec/dashboard untouched; manual dashboard preview is not required by this diff. Normal dashboard Bazel targets remain in the whole unit lane.
- heavy_mode: none; ICU74 verdict OK with exact loader hashes in icu74.txt. known-red precheck proceeds reason=nothing-known-red; no tracker closed or failure attributed.
- test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-0ohdfk24 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-0ohdfk24.9wZLAl --base 380949c49fe0ac6f06994ebb9230a21abd89873a --bead-json /var/tmp/gc-heavy-gate/runs/ga-0ohdfk24.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-0ohdfk24.c3/diff-owned.txt --pr-json /var/tmp/gc-heavy-gate/runs/ga-0ohdfk24.c3/proof/context/source-pr.json --run-dir /var/tmp/gc-heavy-gate/runs/ga-0ohdfk24.c3/evidence
- test_cmd_scope: full-suite
- test_exec_mode: remote-exec
- test_counts: PASS=168164 FAIL=0 SKIP=630
- Counts are top-level Go result events summed across608 retained job logs, not unique test names;536 logs contain Go results. No diff-owned tests in any language.
- diff_tests_executed: none (documentation-only diff; no Go/test/helper input changed)
- test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0ohdfk24.c3/evidence/remote/logs
- test_exec_bep: phase receipts under evidence/remote; every result remote/uncached/attempt1/in-window, no local fallback.

| Phase | Results | Remote | Cached | Retried | Window valid |
|---|---:|---:|---:|---:|---|
| unit | 452 | 452 | 0 | 0 | True |
| acceptance | 26 | 26 | 0 | 0 | True |
| integration-packages | 98 | 98 | 0 | 0 | True |
| integration-full | 17 | 17 | 0 | 0 | True |
| integration-latency | 1 | 1 | 0 | 0 | True |

- split_strict: computed not-required; change touches none of17 storage globs, owed=false, ok=true.
- floor_topup: all14 jobs exit0, including beadstest, environment-absence groups, Darwin compilation and runner self-tests.
- native_floor_load: {"read_errors": 0, "run_max_load": 15.37, "run_mean_load": 14.2, "run_readings": 7, "run_start_load": 12.42, "threshold": 15, "wait_first_load": 12.42, "wait_max_load": 12.42, "wait_mean_load": 12.42, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
- load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 12.42; run_max_load: 15.37; run_mean_load: 14.2; run_readings: 7.
- latency_leg: both named latency-budget tests PASS in their own clear-probe lane; result measured/rc0.
- skip_inventory: 688 records including subtests, 331 unique sites; all UNCHANGED/line_in_hunk=no,unknown0,608 logs read. No shared/test/helper hunks and no changed production input reach. Platform, capability and environment reasons retained in proof/skips/all-skip-rows.json; mandatory environment topups passed. No baseline replay required.
- skip_justification: platform, capability, environment and subprocess-helper guards are unchanged; this planning document changes no executable input that can reach them. Environment-absence topups ran and passed; each retained skip reason and its unchanged site is in proof/skips/.
- owned_topup: none needed; no diff-owned tests.
- delta_gate: shadow/full, reason=not-gate-pr, applied=false. Source branch is not deploy/*-gate; no earlier clearance reused.
- farm_test_seconds: 13315.937
- rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
- admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 939.3392486572266, "waited_seconds": 0.001}
- fallback_reason: none
- ci_lane_run: n/a (no CI-config change)
- platform_lane_log: n/a (no Windows-tagged owned test)
- failure_attribution: none
- waiver_ref: none
- execution_packet_sha256: e89d9a508d127e716fa4c44790593a771dfd3537bbf27d188604224d0c042075

Required-CI accounting:

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.ga-0ohdfk24.9wZLAl 380949c49fe0ac6f06994ebb9230a21abd89873a 453805966f9816853bc28d0ff2224a14f9d42163 fork
Workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; tool reports6 LEAF jobs. Closure and job commands retained under /var/tmp/gc-heavy-gate/runs/ga-0ohdfk24.ci-required/proof/accounting/; aggregators receive no status.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH empty GITHUB_OUTPUT=runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit0; proof/accounting/runner-policy.log and .out. |
| changes | LOCAL-PASS | Own ci_required_triggers.py command below, exit0; packs/credential_provider/shared filters do not match; suite_mode filtered. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: needs.changes.outputs.credential_provider == true is false. |
| pack-gate | NOT-TRIGGERED | Tool row: needs.changes.outputs.packs == true is false. |
| windows-lane | LOCAL-PASS | Exact job commands: Windows build and all-test compilation; tools/nogo analyzer Windows build/test compilation; Darwin build/all-test compilation. Exit0; proof/accounting/windows-lane.sh and proof/windows-lane/output.txt. Compilation only. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual runner Windows2025. Own Windows closure computed with BOTH checked-in test package lists plus ./internal/runtime/herdr; changed-file reach none. proof/accounting/native-windows-reach.json and compressed go-list output. Native test execution still required in PR CI. |

windows_reach: native windows-lane-test none (both test.txt and test-windows-only.txt plus herdr); credential-provider-windows NOT-TRIGGERED.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

Windows/Darwin job load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=48.60 run_max_load=50.98 run_mean_load=49.65 run_readings=9 wait_first_load=40.30 wait_max_load=70.63 wait_mean_load=49.71 wait_readings=61 read_errors=0.
Linux job executed after suite, one job at a time, in a fresh merged-tree view through load-gate-run.sh and isolated-test-run.sh, detached by gate-detached-run.sh.

PASS authorizes PR publication. Merge requires CI / required and the deferred native Windows job green on the exact published head. MPR owns merge authority.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0ohdfk24.c3/evidence
