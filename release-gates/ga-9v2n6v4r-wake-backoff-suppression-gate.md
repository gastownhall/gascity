# Release gate: work-bead wake-backoff suppression

**Verdict:** **PASS**

Bead: ga-9v2n6v4r; build: ga-rd2oc3.1; review: ga-1u30u5w. Recorded 2026-12-04T18:32:50.840090+00:00.
Reviewed carryover source: `60bb2082794f5c52c215610ce20448d15f8d643f`.
Original review binding: `9a9f421aa8ac87aa2cd17d5f479e6436835da8f9`.
Validated merge tree: `7c7db301ce3d2c73ae853fc12547f197837f65b2`.
Deploy mode: remote; isolated branch: `deploy/ga-9v2n6v4r-gate`; push remote: `fork`.
The PASS authorizes PR-open. MPR owns the merge; PR CI still owes the native Windows job.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Review ga-1u30u5w explicitly binds the reviewed tip; mechanical carryover independently recomputed, with only cmd/gc/BUILD.bazel differing in the allowlisted comparison. |
| 2 | Acceptance criteria met | PASS | All ten owned tests pass by name; six existing readiness/blocking/anchor tests also pass. Future deadlines suppress the bead only; expiry, another ready bead, missing anchors, grace-window writes, and external updates are covered. Indexed lookups, blocked-state gating, and clock threading remain integrated. |
| 3 | Tests pass | PASS | 162,764 PASS / 0 FAIL / 612 top-level SKIP; full five-phase chain, required split-strict lane, 14-step native floor, and six CI leaves accounted below. |
| 4 | No unresolved high-severity findings | PASS | No blocker/major/HIGH finding remains. The review's advisory follow-up ga-0b7kt0p stays outside this change. |
| 5 | Final branch clean | PASS | Exact reviewed source checked out on the isolated branch with clean status; merged validation and pinned-base worktrees were also clean. This record is the sole publication addition; commit/push checks recheck the final tree. |
| 6 | Merge state recorded; merged tree builds/vets | PASS | Clean materialization on the pinned main tip; isolated remote Bazel build of all 1,511 targets passed, including nogo. The suite ran on that same merge tree. |
| 7 | Single feature theme | PASS | Three reviewed code commits, seven source files, all under cmd/gc: per-work-bead wake-backoff demand and scale-slot handling. Full ancestry denylist/citation checks passed with accepted IDs ga-9v2n6v4r and ga-rd2oc3.1. |

merge_state: clean (origin/main@7d17f8fcd8608370ce60c53e417b0e1dd7450dbc)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc
gate_head: 60bb2082794f5c52c215610ce20448d15f8d643f
merge_tree: 7c7db301ce3d2c73ae853fc12547f197837f65b2

## Review and acceptance evidence

review_carryover_verified: 9a9f421aa8ac87aa2cd17d5f479e6436835da8f9 -> 60bb2082794f5c52c215610ce20448d15f8d643f mechanical-conflict files=cmd/gc/BUILD.bazel
carryover proof: /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/carryover-check.json; patch-id b7e404d89091a3f3379189aca0f5b1694514b296.
Source commits:
```text
60bb2082794f5c52c215610ce20448d15f8d643f style(reconciler): rewrap workBeadHasAwakeDemand doc comment (refs ga-rd2oc3.1)
7a8697839765d6350fa32c22fa2aa51666619d0d feat(reconciler): green — wake-backoff suppression for externally-blocked work beads (refs ga-rd2oc3.1)
03803517af1da72fcfdbe98cfe1101ec50891c06 test(reconciler): red — wake-backoff suppression for externally-blocked work beads (refs ga-rd2oc3.1)
```

Acceptance walk and preserved-behavior results: `/var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/manual-criteria.json` and `/var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/existing-behavior-pass-evidence.json`.
The eight backoff regressions and two existing signature-update tests are enumerated in the primary by-name results below. No old gate record is carried in the seven-file source diff.
Deploy-stage follow-through: open a NEW PR from this isolated branch, carry the reviewer-derived integration notes in its body, and ask mayor/MPR to supersede old PR #3982. That old PR was not read or modified during this gate.

## Build and fast lane

Evaluation order: C6 build -> fresh-view policy/format -> fresh-view generated drift -> known-red precheck -> full suite -> required-CI accounting.
criterion-6 command: `bazel build --config=remote-exec --noremote_local_fallback //...`; exit 0; log `/var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/c6/units/gate.w1.stderr.log`.
policy_lane: PASS; `make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix'`; `bazel test --config=remote-exec --noremote_local_fallback //:go_format_test`; `make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary`.
drift_lane: PASS; `make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback'; git diff --exit-code`. CI's generated-file drift check was found in .github/workflows/bazel.yml.
Each lane used fresh-tree-run.sh, gate-base.sh run and isolated-test-run.sh; lane logs: `/var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/fastlane/units`.
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.fgfiiulg head=7c7db301ce3d tree=6fd59c9e9aeb dir=/var/tmp/gc-fresh-tree.rqzK0a modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.gc-no-reap,bazel-bin,bazel-gc-merge-validate.fgfiiulg,bazel-out
GATE_BASE_RECORD base=7d17f8fcd8608370ce60c53e417b0e1dd7450dbc knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.rqzK0a
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.fgfiiulg head=7c7db301ce3d tree=6fd59c9e9aeb dir=/var/tmp/gc-fresh-tree.8KCJi4 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.gc-no-reap,bazel-bin,bazel-gc-merge-validate.fgfiiulg,bazel-out
GATE_BASE_RECORD base=7d17f8fcd8608370ce60c53e417b0e1dd7450dbc knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.8KCJi4
LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=21.88 run_max_load=22.72 run_mean_load=21.64 run_readings=3 wait_first_load=51.01 wait_max_load=58.68 wait_mean_load=39.42 wait_readings=21 read_errors=0
```

known_red_precheck: proceed; the tracked routed-test-row guard passed here, so ga-1ptv4jey was reported stale and did not park this gate. Log: `/var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/known-red-precheck.txt`.

## Full-suite evidence

test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-9v2n6v4r GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.fgfiiulg --base 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc --bead-json /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence`
test_cmd_scope: full-suite
test_counts: {"PASS":162764,"FAIL":0,"SKIP":612} (top-level result lines summed by job; subtests are inventoried separately)
test_exec_mode: remote-exec
test_bd: GASCITY_TEST_BD version=v1.3.4 bin=/home/jaword/.local/bd-versions/v1.3.4/bd reports='bd version 1.3.4 (7ef2fd05e: HEAD@7ef2fd05eb0c)' ref_check=match:7ef2fd05e origin=preexisting pin_source=/var/tmp/gc-merge-validate.fgfiiulg/deps.env displaces='bd version 1.3.2 (9b65b9e19)'
test_exec_bep: {"unit":{"results":429,"remote_executed":429,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"class":"remote","floor_gib":25.0,"free_gib":55.709320068359375,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 17108.042
heavy_mode: none (classifier exit 0; /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/heavy-classify.txt)
delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"7d17f8fcd8608370ce60c53e417b0e1dd7450dbc","head":"60bb2082794f5c52c215610ce20448d15f8d643f","merge":"7c7db301ce3d2c73ae853fc12547f197837f65b2","prior":null,"plan_sha256":"9d4c7cea3e53c0fd0ed72213793480aac95f3356edac0035d4fb6eea1bd49d4f"}
split_strict: {"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1832.361}
owned_topup: []
floor_topup: complete=true; 14/14 steps exit 0; log_dir=/var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence/remote/floor-logs; remote_slot={"released":true,"outcome":"released"}
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 14.46
run_max_load: 17.93
run_mean_load: 17.26
run_readings: 7
latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS; one attempt; clear-probe window retained at /var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence/remote/latency-leg.json.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence/remote/logs
native_log_dir: /var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence/remote/floor-logs
canonical_execution: /var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence/execution.json
compact_execution: /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/criterion3-summary.json
ci_lane_run: n/a (no CI-configuration change)
platform_lane_log: n/a (no Windows-tagged owned test)
failure_attribution: n/a (zero failed tests and checks)
waiver_ref: none (gascity has no waiver path)

Captured phase flags and commands:
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

The chain runs unit make -k check; full acceptance targets; all integration packages; full integration with only the dedicated latency names excluded; and those latency names in the clear-probe lane. Split-strict runs separately as required by the merged workflow.

```text
diff_tests_executed:
  TestAssignedWork_WakeBackoffOneOfTwoBeadsStillWakes PASS (integration-packages-509ef0a6cd81866833cc.log, unit-f93a0ca96ccc61d0cae9.log)
  TestAssignedWork_WakeBackoffPastDoesNotSuppress PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-abd97d2cb9b450225d57.log)
  TestAssignedWork_WakeBackoffSuppressesDemand PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestBuildAwakeInputFromReconciler_BackoffInvalidatedByExternalUpdate PASS (integration-packages-568812e4d525bdd1f974.log, unit-088cc38d26d094729229.log)
  TestBuildAwakeInputFromReconciler_BackoffMetadataSuppressesWake PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-912ab643330b35bd0b6b.log)
  TestBuildAwakeInputFromReconciler_BackoffNotSelfInvalidatedWithinGraceWindow PASS (integration-packages-75f7330b9b673df65e4f.log, unit-cd6930bb0d0da8646500.log)
  TestBuildAwakeInputFromReconciler_BackoffWithoutLastSetWakesFailOpen PASS (integration-packages-cb110414c557c0928e82.log, unit-5a9df316125cd0aeff2e.log)
  TestSessionHasAssignedWorkExcludesBackedOffBead PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-912ab643330b35bd0b6b.log)
  TestSessionHasAssignedWorkMatchesConfiguredNamedSessionFallback PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-752a0bf25b15b465517a.log)
  TestSessionHasAssignedWorkMatchesNamedIdentity PASS (integration-packages-75af79934639abaae69c.log, unit-fd986cf5bab8709b8d45.log)
GATE_TEST_EVIDENCE_RESULT ok: 10 diff-owned tests verified by name
```

skip_inventory: {"counts_by_reason_class":{"other":514,"environment-absence":84},"top_level_counts_by_reason_class":{"other":256,"environment-absence":37},"full_record":"/var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3/evidence/execution.json#/skip_inventory"}
skip_justification: 670 events at 313 unchanged sites; zero unparsed sites, zero owned skips, zero raw-context reason corrections. Each event retains its printed reason and site proof.
Changed shared input: cmd/gc/pool_pieces_prerefactor_test.go, four helper hunks. Test-binary import closures were computed for all 41 skipped packages under default, integration, acceptance_a, acceptance_bd_contract, gascity_native_beads and productmetrics_testhook. Only cmd/gc reaches the changed shared input.
Fresh pinned-base same-reason comparisons: {"unit-gc_test-57737f":189,"integration-packages-gc_test-57737f":68,"native-cmd-gc":36,"unit-gc_sim_exec_test-fa4310":4}; proof /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/not-owned-skip-evidence.json.
The remaining skip guards are unchanged and unreachable from the changed shared input under every checked tag set. Raw logs and the canonical execution record were kept unchanged.
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a06, head rbe-a07)
Native comparison used exactly the head floor's command/environment with pinned bd and a private /var/tmp scratch. The first metadata-only comparison requested two names without a head SKIP; its refusal is retained as native-skip-comparison-initial-filter.*. Re-reading every SKIP from those same completed logs passed; no test was rerun.

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.fgfiiulg 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc 60bb2082794f5c52c215610ce20448d15f8d643f fork; exit 0; workflow_blob=fbfaf408ae3231abc3cf786065b880f3e49fed47
6 LEAF jobs need a status; the rest are rolled up through their needs.
suite_mode: filtered  (shared filter did not match); deploy-gate scope remained full-suite.
ci_required_accounting:
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/ci-required/runner-policy-run/units/gate.w1.stdout.log
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.fgfiiulg 7d17f8fcd8608370ce60c53e417b0e1dd7450dbc 60bb2082794f5c52c215610ce20448d15f8d643f fork; exit 0; /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/ci-required/closure.txt
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | .: GOOS=windows go build ./...; .: GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; tools/nogo: GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...; .: GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; exit 0; /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/ci-required/windows-lane-run/units/gate.w1.stdout.log
windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; runs-on=blacksmith-4vcpu-windows-2025; reach none; /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/ci-required/windows-native-reach.json
Local jobs ran one at a time, through fresh-tree-run.sh, load-gate-run.sh, isolated-test-run.sh and gate-detached-run.sh. Their stderr retains load and fresh-view records.
Resolved Windows runner: blacksmith-4vcpu-windows-2025 (runner-policy output retained).
windows_reach: {"credential-provider-windows":"none (NOT-TRIGGERED; probe exit 0)","windows-lane-test":"none (7 roots from both native lists; Windows amd64, CGO=0, default/integration) 2 probes exit 0"}
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Merge requires CI / required green and native Windows tests successful on the exact PR head.

## Publication and audit

Ancestry/citation evidence: /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/ancestry-publish.txt and /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m/ancestry-publish.stderr; guard exit 0.
The branch was cut mechanically at the reviewed carryover SHA. Its only added commit is this gate record; the builder provenance branch is never a push target.
All C6/C3/fresh-view logs, native floor logs, pinned-base comparisons and metadata-only comparison refusals remain under /var/tmp/gc-deploy-ga-9v2n6v4r.p1l1hl7m and /var/tmp/gc-heavy-gate/runs/ga-9v2n6v4r.c3.
