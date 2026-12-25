# Release gate: event-list sequence lower bound (ga-8qqy1cy4)

**Verdict:** **PASS**

Evaluated 2026-12-16T18:04:50Z. This PASS authorizes PR-open. MPR owns the merge. CI / required, bazel / unit and the deferred native Windows job must succeed on the exact published head before the merge-request is advertised as ready.

- Deploy bead: ga-8qqy1cy4; build: ga-fy45rp; review: ga-adp5lz8r; rebuilt lineage ga-bgcv0j and ga-cksybr0n.
- Reviewed source before reviewer tests: f8882e92218709bf8698fe72a292404a7691f74f; reviewer-tested successor: 2db6ff572ab7520bc440ae5100a879466a794ed4; mechanically rebased source to publish: acf1ce53059d6d24ce08e7fe92b94bf71441748b.
- Deploy mode: remote; gastownhall/gascity main; push remote fork. Builder branch is provenance only.
- Pinned gate base: 288739ac767d09658012a574ac68cda321f4597c; clean validation merge: 57ac833ee5c42ae8f678bbc89b3dba157236731a; scratch: /var/tmp/gc-merge-validate.yu9qw0lf.
- Evidence packet: /var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu; canonical execution: /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/execution.json. Pack-evidence commit recorded before launch: 12cca21514f6f38438a9978535281d7d3dd18c93.

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — original review passed; official reviewer-added-tests and mechanical carryover checks independently verify the exact reviewed lineage and source, below. |
| 2 | Acceptance criteria met | PASS — strict uint64 sequence lower bound, typed 422 rejection, bound preserved on cursor pages, excluded archives unopened, zero/omitted behavior and existing index validation verified by eight owned tests in the full run. |
| 3 | Tests and required lanes pass | PASS — canonical full chain, split-strict, all 14 native floor steps, fast-lane format/policy/drift/dashboard/zero-growth checks, skip proofs and all six CI-required accounts complete. Native Windows runtime execution is deferred as documented below. |
| 4 | No high-severity findings open | PASS — reviewed source has no unresolved HIGH/security/style blocker. The historical old-PR publication hold is handled by the verified replacement ruling, not cleared here. |
| 5 | Final branch clean | PASS — validation scratch is clean after checks. Publication requires an isolated branch at the reviewed source plus only this gate-record commit, with clean status before push. The role worktree's unrelated scratch reports are separately preserved. |
| 6 | Merge state and build/vet | PASS — clean merge onto pinned main; all 1,531 Bazel build/nogo targets passed remotely, 213.847 seconds, no local fallback. |
| 7 | Single feature theme | PASS — optional after_seq on the city events list, direct tests and generated API/client/dashboard artifacts implement one contract. No unrelated behavior is bundled. |

## Source integrity, review and publication authority

Every incoming SHA was resolved as a commit. The official reviewer-added-tests helper verified f8882e92218709bf8698fe72a292404a7691f74f -> 2db6ff572ab7520bc440ae5100a879466a794ed4, test-only files=internal/api/handler_events_test.go. The official carryover helper independently verified 2db6ff572ab7520bc440ae5100a879466a794ed4 -> acf1ce53059d6d24ce08e7fe92b94bf71441748b, mechanical-conflict patch-id 6d3bbf1d8ae3896dd2506435894fe67075fcb397; its complete printed mechanical-path list was compared exactly with the recorded carryover and matched. Full output is in reviewer-added-tests-check.txt and carryover-check.txt. No branch-tip substitution was made. Canonical gc.deploy_commit/branch metadata was completed from this verified pre-existing record before the independent chooser accepted it.

The replacement path is authorized by mayor mail gcg-34438145, read and verified from the actual mayor sender. The new PR must say Supersedes #4731. Existing PR #4731 stays held and untouched; mayor closes it after the new merge-request. The existing published head was not rebased, pushed, commented on or given clearance. This gate is a fresh replacement, not a second use of its clearance.

The raw generated-artifact diff is approximately 1.19 MB. The mayor's ruling applies MPR's generated-artifact exclusion only after bazel / unit succeeds on the exact new PR head. Four handwritten files account for 27,040 diff bytes; the mayor ruling records 29 generated files out of 33 before the report commit. The PR's merge-base diff has additional generated renames from its older base. No size override, source rewrite or manual exclusion from test coverage was granted. Any second-own-PR refusal or non-successful bazel / unit conclusion is a STOP/mail condition.

Stack-aware ancestry scope passed for the confirmed deploy/build/review/rebuild lineage only, no stack or cascade; all four carried commits cite that lineage. Origin push dry-run exit 1 selected the configured fork under the prescribed exit-status rule; this is not a diagnosis of origin permissions. The probe did not push.

merge_state: clean (origin/main@288739ac767d09658012a574ac68cda321f4597c)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: 288739ac767d09658012a574ac68cda321f4597c
gate_head: acf1ce53059d6d24ce08e7fe92b94bf71441748b
merge_head: 57ac833ee5c42ae8f678bbc89b3dba157236731a

C6 ran detached using gate-step-run.py -> isolated-test-run.sh --bead ga-8qqy1cy4 -> bazel build --config=remote-exec --noremote_local_fallback //.... Actual selector classified it farm/executor-rc. Build actions: 29,029 total, 26,007 remote-cache hits, 2,850 internal and 172 remote. These are build actions, not test counts. Scratch materialization used commit hooks disabled. No source rebase or conflict resolution was performed here.

## Acceptance and API behavior

GET /v0/city/{cityName}/events accepts optional after_seq, a decimal uint64. Returned events satisfy Seq > after_seq on every cursor page. Zero or omitted keeps prior behavior. EventListInput.Resolve explicitly delegates BlockingParam.Resolve so malformed index/wait validation remains active. Malformed bounds return 422 application/problem+json, validation-failed type/code and errors location query.after_seq. The whole uint64 range is accepted; 2^64, negative, plus-signed, fractional, hex and nonnumeric values are rejected.

The handler passes the validated bound through events.Filter before constructing the scan filter. Existing archive-overlap checks avoid reading archives fully excluded by that bound; the corrupt-archive regression demonstrates that excluded data is never opened, with an unfiltered 500 control. Omitted-bound data still includes archived events and correct totals. Cursor/limit remain the pagination mechanism. Generated OpenAPI/client/Zod outputs and the rebuilt dashboard reflect this optional field.

Two shared-hunk files are internal/api/handler_events_test.go (os import) and internal/api/pagination_dialect_guard_test.go (the architect-approved dialect allowlist entry); their actual reachable non-owned SKIPs are compared with BASE below. No arbitrary waiver of the pagination guard is claimed.

## Fast lane and preview

All checks ran before the suite, serially in independent fresh-tree views through load-gate-run.sh and isolated-test-run.sh, with the pinned immutable base supplied to gate-base.sh. Commands and full outputs remain in fast-*.sh/log:

- Format: run-pinned-lint.sh -- make fmt-check, exit 0.
- Policy: make lint with remote nogo flags, then make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks, all exit 0; active repository hooks verified.
- Generated drift: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync, then git diff --exit-code and clean-status check, exit 0.
- Complexity zero-growth (ii): raw BASE and merge checks both exit 2, complete output identical SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90; baseline unchanged. complexity-diff exits 0 and prints no threshold changes. No criterion-failure attribution or waiver was used.
- Dashboard: make dashboard-check with remote flags, all ten targets successful; generated drift and status clean.

fast_lane: PASS
policy_lane: PASS
drift_lane: PASS
policy_attribution: none — zero-growth rule (ii) directly satisfied
heavy_mode: none (official classifier)
known_red_precheck: proceed, nothing-known-red; check-routed-test-rows green; stale ga-1ptv4jey not altered

Fast-lane load records:

- format: 
```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.87 run_max_load=15.21 run_mean_load=13.86 run_readings=7 wait_first_load=14.87 wait_max_load=14.87 wait_mean_load=14.87 wait_readings=1 read_errors=0
```

- policy: 
```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.42 run_max_load=13.05 run_mean_load=13.05 run_readings=1 wait_first_load=12.42 wait_max_load=12.42 wait_mean_load=12.42 wait_readings=1 read_errors=0
```

- drift: 
```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.53 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.53 wait_max_load=12.53 wait_mean_load=12.53 wait_readings=1 read_errors=0
```

- complexity: 
```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.46 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.46 wait_max_load=12.46 wait_mean_load=12.46 wait_readings=1 read_errors=0
```

- dashboard: 
```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.28 run_max_load=12.06 run_mean_load=12.06 run_readings=1 wait_first_load=12.28 wait_max_load=12.28 wait_mean_load=12.28 wait_readings=1 read_errors=0
```

Manual preview ran make dashboard-build-npm in another fresh view, then npm run preview on localhost:53089. HTML, JS and CSS returned HTTP 200 with bytes identical to that fresh dist. HTML 1,140 bytes; JS 613,792 bytes; CSS 34,974 bytes. Only the captured preview process group was stopped, server exit143, post-stop curl exit7. preview-evidence.json records hashes and the validated merge tree. No drift remained.

## Canonical criterion 3

test_cmd: detached canonical command (exact argv retained in cmd.argv):
```sh
env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-8qqy1cy4 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.yu9qw0lf --base 288739ac767d09658012a574ac68cda321f4597c --bead-json /var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence
```

test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: none
test_counts: PASS=167257 FAIL=0 SKIP=630
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/logs
farm_test_seconds: 14839.047
waiver_ref: none (gascity has no waiver path)
failure_attribution: none (no failing test)
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-tagged diff-owned test)

Counts are column-zero top-level Go result lines summed across 607 kept logs, 535 with Go results. They are not distinct test counts and exclude nested subtests. The native floor counts are already included; split-strict has separate retained evidence. No failed or skipped owned case is excused.

test_exec_bep:

| Phase | Results | Remote | Cached | Retried | Other | Window |
|---|---:|---:|---:|---:|---:|---|
| unit | 452 | 452 | 0 | 0 | 0 | True |
| acceptance | 26 | 26 | 0 | 0 | 0 | True |
| integration-packages | 97 | 97 | 0 | 0 | 0 | True |
| integration-full | 17 | 17 | 0 | 0 | 0 | True |
| integration-latency | 1 | 1 | 0 | 0 | 0 | True |

All 593 core records passed the complete predicate, terminal verdict and attempt 1. Split-strict was required and passed: two workflow-selected targets //cmd/gc:gc_split_strict_test and //internal/api:api_split_strict_test, 30 fresh remote shards, workflow verdict step exit0, no evidence error. Core plus strict: 623 fresh remote result records, zero cache credit/retries/fallback. Strict farm seconds1472.031 are included in the total.

admission: 
```json
{
  "class": "remote",
  "floor_gib": 25.0,
  "free_gib": 49.6516227722168,
  "waited_seconds": 0.001,
  "cap": 2
}
```

rbe_state: 
```json
{
  "rc_marker_present": true,
  "kill_switch_absent": true,
  "cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT",
  "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021",
  "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"
}
```

delta_gate: 
```json
{
  "mode": "shadow",
  "decision": "full",
  "reason": "not-gate-pr",
  "detail": "no PR record (pr.json)",
  "applied": false,
  "base": "288739ac767d09658012a574ac68cda321f4597c",
  "head": "acf1ce53059d6d24ce08e7fe92b94bf71441748b",
  "merge": "57ac833ee5c42ae8f678bbc89b3dba157236731a",
  "prior": null,
  "delta": {},
  "changed_labels": [],
  "changed_label_count": 0,
  "tests": {},
  "phases": {},
  "plan_sha256": "707b2cd60470e50ca1f157983c153a98add56052df6674aba3eddba59a34f6d4"
}
```

latency_leg: both TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget PASS on attempt1 under a clear probe. Initial load1=50.35, bounded wait10s, clear load1=42.69 at threshold50; five run-window readings, maximum42.69, zero above threshold. The full integration leg intentionally excludes these names; the dedicated latency leg supplies their evidence.

owned_topup: []

floor_topup: all14 mandatory native steps complete/exit0; remote slot released before native work. Load record:
```json
{
  "threshold": 15,
  "waited_seconds": 0,
  "wait_timed_out": 0,
  "run_start_load": 10.32,
  "run_max_load": 14.74,
  "run_mean_load": 13.6,
  "run_readings": 7,
  "wait_first_load": 10.32,
  "wait_max_load": 10.32,
  "wait_mean_load": 10.32,
  "wait_readings": 1,
  "read_errors": 0
}
```

- cmd/gc | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-0.log

- examples/gastown | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-1.log

- internal/beads | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-2.log

- internal/beads/beadstest | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-3.log

- internal/beads/exec | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-4.log

- internal/doctor | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-5.log

- internal/runtime/herdr | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-6.log

- internal/runtime/runtimetest | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-7.log

- internal/runtime/tmux | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-8.log

- test/acceptance/helpers | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-9.log

- test/integration | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-10.log

- make test-fsys-darwin-compile | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-11.log

- bash scripts/test-push-gate-lock.sh | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-12.log

- bash scripts/test-local-concurrency.sh | exit 0 | /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/floor-logs/floor-13.log

By-name evidence from the same canonical logs:
```text
diff_tests_executed:
  TestEventListAfterSeqBoundsEveryPageOfAKeysetWalk PASS (integration-packages-b55001953ac8d6a84f61.log, unit-9a8186a7345a9beac37a.log)
  TestEventListAfterSeqIsStrictLowerBoundByValue PASS (integration-packages-63c7d97723fb0dfb0c24.log, unit-db3541b73ee5ae9379c2.log)
  TestEventListAfterSeqRejectionIsTypedValidationProblem PASS (integration-packages-6056d61afb686e183ed4.log, unit-00130d8c2aec306b5e94.log)
  TestEventListAfterSeqSkipsArchive PASS (integration-packages-63c7d97723fb0dfb0c24.log, unit-db3541b73ee5ae9379c2.log)
  TestEventListOmittedAfterSeqIncludesArchive PASS (integration-packages-b55001953ac8d6a84f61.log, unit-9a8186a7345a9beac37a.log)
  TestEventListRejectsInvalidAfterSeq PASS (integration-packages-7fa34e6cf2824034ac6f.log, unit-5d010ccbe1c203fcb722.log)
  TestEventListRejectsNegativeAfterSeq PASS (integration-packages-76d3f02c84ed84d2b773.log, unit-c1bdba0ccc8453285d8e.log)
  TestEventListStillRejectsInvalidIndex PASS (integration-packages-6056d61afb686e183ed4.log, unit-00130d8c2aec306b5e94.log)
GATE_TEST_EVIDENCE_RESULT ok: 8 diff-owned tests verified by name
```

## Skip integrity

skip_inventory: /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence/remote/skip-inventory.json

skip_justification: the canonical remote inventory has 614 nested entries: 511 other and103 environment-absence. These are separate from the column-zero count above. Official site checks find319 remote sites and47 native-floor sites UNCHANGED, zero unresolved. The floor has74 nested skips and24 PASS/0 FAIL/16 SKIP top-level result lines. Default, integration and acceptance module test-binary import closures were computed at the merge, not inferred from one-hop grep. API shared hunks can reach cmd/gc and internal/api; changed packages outside those closures cannot influence other skip guards.

All reachable observed skip parents were rerun at the exact pinned BASE, with matching tags and the native floor's actual environment/command, fresh-tree/load/isolation wrappers. These supplemental filtered BASE runs are skip proofs and never substitute for the full head suite. All five execution and comparison exits0; raw head logs were hardlinked read-only. Comparison summaries:

Job 0: integration-packages //cmd/gc:gc_test; command/base.log/compare.txt in /var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu/base-skips/job-0/
```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a06)
COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

Job 1: unit //cmd/gc:gc_sim_exec_test; command/base.log/compare.txt in /var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu/base-skips/job-1/
```text
COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

Job 2: unit //cmd/gc:gc_test; command/base.log/compare.txt in /var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu/base-skips/job-2/
```text
COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

Job 3: unit //internal/api:api_test; command/base.log/compare.txt in /var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu/base-skips/job-3/
```text
COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

Job 4: floor cmd/gc; command/base.log/compare.txt in /var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu/base-skips/job-4/
```text
COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

One original inventory row for internal/dispatch TestCrashInjectionCallBudgetMolecule/fail has an empty reason because a parallel CONT marker interleaved with its printed reason. The untouched raw unit-e7f4116e9a278807bf1e.log line652 explicitly prints call_budget_test.go:537: ga-vnycm2.27: interrupted abort-scope converges with different skip metadata. Raw-skip-reason-recoveries.json records its raw-log SHA256 and line, unchanged source blob 7e4c27933be11e05ee81ba3dc51e908f7f18597f on BASE and merge, and the official UNCHANGED site verdict. The derived audit row recovered the actual printed reason; neither official inventory nor raw log was edited. Dispatch is outside the changed API import reach. Live lookup of the historical ga-vnycm2.27 citation returns missing; no failure attribution, live-tracker claim, waiver or newly invented condition depends on that id. The proof is the actual skip text, identical source and disjoint reach. Original unresolved inventory gap remains retained separately for audit.

Full reasons/sites/reach and plans: skip-sites-merged.txt, floor-skip-reasons.json, floor-skip-sites-merged.txt, skip-reach.json, raw-skip-reason-recoveries.json and base-skip-plan-final.json in the retained packet.

## Required CI accounting (3e)

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.yu9qw0lf 288739ac767d09658012a574ac68cda321f4597c acf1ce53059d6d24ce08e7fe92b94bf71441748b fork`; merged workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; actual tool: 6 LEAF jobs need a status. Derived after the suite, before scratch teardown.

ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit0; /var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu/ci-required/runner-policy.log |
| changes | LOCAL-PASS | ci_required_triggers.py at merged tree, pinned base/source, fork; exit0; /var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu/ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | All four merged-workflow run commands and own job/step environment; exit0; /var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu/ci-required/windows-lane.log |
| windows-lane-test | DEFERRED-TO-PR-CI | reason=non-linux-runner; runner blacksmith-4vcpu-windows-2025, own test-binary reach=[]; /var/tmp/gc-gate-ga-8qqy1cy4-r2-_xdei2wu/ci-required/windows-native-reach.json |

Build every package for Windows — actual exit 0; working directory /var/tmp/gc-fresh-tree.YxIsH1
```sh
GOOS=windows go build ./...
```

Compile every package's tests for Windows — actual exit 0; working directory /var/tmp/gc-fresh-tree.YxIsH1
```sh
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

Build the nogo analyzers and their tests for Windows — actual exit 0; working directory /var/tmp/gc-fresh-tree.YxIsH1/tools/nogo
```sh
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
```

Build every package and its tests for macOS — actual exit 0; working directory /var/tmp/gc-fresh-tree.YxIsH1
```sh
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

These are the job’s own four run steps with the merged workflow job/step environment, serially through fresh-tree/load/isolation wrappers in a detached service. Go-native use is the documented CI-job exception, not a substitute for Bazel suite evidence.

windows_reach: credential-provider helper exit0 with empty output; windows-lane-test own allowlist/explicit-step module test-binary closures computed under Windows default and integration tags, reach=[]; runner-policy resolves its native runner to blacksmith-4vcpu-windows-2025. No native Windows runtime execution is claimed locally.

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

Before merge-request readiness, inspect CI / required, bazel / unit and the native Windows job on the exact published head. A gate PASS is PR-open authority only. Old #4731 remains mayor-held; no status or reply is posted there.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-8qqy1cy4.c3/evidence
