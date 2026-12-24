**Verdict:** **PASS**

# Cached readiness parity release gate

Bead: ga-5d73h1f6; build: ga-4nw6yqyv; review: ga-8lnlnbfg.
Evaluated at 2026-12-23T09:38:32.283514+00:00. Deploy mode: remote; push remote: fork.
Reviewed source: `cad8ab8c12afbc069c5fc87526da8fde617c426b`. Gated base: `71e328a3dabba0b27967b7492680f7a581e6ce22`.
Canonical merge: `82b25523cf91ab2bd703968998da7cc4724eeff1`; tree: `30a40e5daf82065e80895028dc4943306b07b4b2`.

Landing deadline: **2026-12-30T00:00:00Z UTC**; target 2026-12-28. Notify mayor by 2026-12-27 if unmerged. PM checks daily on ga-0zfou6ae. This PASS authorizes one PR; actual landing remains MPR’s work and is not claimed here.

## Seven criteria

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer PASS on the exact two-commit source; full range and RED/negative-control evidence in ga-8lnlnbfg. Recorded source resolves to a commit. |
| 2 | PASS | A1–A7 independently checked against source and fresh GREEN runs; A8 publication/landing duty and deadline recorded below. |
| 3 | PASS | Full remote suite and native floor complete; all ten owned tests PASS by name; required strict workflow verdict PASS; all skips accounted; six required CI leaf jobs have one status each. |
| 4 | PASS | Zero unresolved HIGH review findings. Recorded minor observations are non-blocking. |
| 5 | PASS | Canonical source and role checkout clean before adding this record. Publication must verify a clean isolated branch after its record-only commit. |
| 6 | PASS | Evaluated first: clean merge onto origin/main@71e328a3dabba0b27967b7492680f7a581e6ce22; 1,532 Bazel build targets pass, including nogo. |
| 7 | PASS | One feature: memory/file-store Ready ordering and cached dependency projection, with its unwaived conformance coverage. Thirteen source files, two reviewed commits. |

## Acceptance evidence

- A1: Both parity suites and each fixture/randomized seed have named PASS, zero SKIP/FAIL. The explicit A7 run disables sharding, enables verbose output, and selects both existing suite names; 14 named results pass.
- A2: Eligible Ready rows are ordered by priority (nil = 2), created_at, then ID before Limit; bounded-prefix tests discriminate insertion order across tiers and assignees. List ordering is preserved.
- A3: Existing DependencySatisfied and ReadinessWorkOutcome rules are reused; missing/foreign/live/closed-blocked prerequisites remain unclaimable. Fresh parity and step-verdict tests pass.
- A4: FileStore’s private projection capability explicitly refreshes under fmu before delegating. Cross-instance freshness and refresh-error tests pass. MemStore cancellation, locking, dependency completeness and defensive copies are retained; no public interface or wire field is added.
- A5: The reviewer independently reproduced functional RED at the test-only commit and the three required negative controls (projection removed, insertion order restored, Limit moved early), then restored the reviewed source. This gate independently reran GREEN on that source; it does not claim a third mutation run.
- A6: Only the ga-gmf8r cached-parity waiver entry and stale binding comments are removed; the skip ledger is empty. No grace/date/mode policy or other owner is edited.
- A7: Named parity, beads, beadstest, normal waiverexpiry and full make check coverage pass. Generated BUILD sync produces no drift. Complexity uses city rule (ii): base and merge checks both exit 2 with byte-identical 298-line diagnostics; pinned-base diff prints no threshold changes. The complexity baseline is unchanged.
- A8: One scope and one deterministic isolated deploy branch, deploy/ga-5d73h1f6-gate. One PR is opened after PASS and verified at the published head. The deploy record closes with outcome blocked while MPR lands it; completion is actual landing before the deadline, not this gate.

Acceptance proof: `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/proof/named-parity/`, `/var/tmp/gc-gate-ga-5d73h1f6-nke0zd51/acceptance-source-anchors.json`, `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/proof/complexity/`.

```text
GATE_BASE_RECORD base=71e328a3dabba0b27967b7492680f7a581e6ce22 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.WzMlBp
complexity: diff against 71e328a3dabba0b27967b7492680f7a581e6ce22
complexity: no threshold changes
```

merge_state: clean (origin/main@71e328a3dabba0b27967b7492680f7a581e6ce22)
gate_base_kind: current-tip
gate_base: 71e328a3dabba0b27967b7492680f7a581e6ce22
gate_head: cad8ab8c12afbc069c5fc87526da8fde617c426b
merge_validation: synthetic merge 82b25523cf91ab2bd703968998da7cc4724eeff1, hooks disabled only for scratch commit; Bazel build passed. MPR checks the actual PR merge state and CI at merge time.
criterion6_evidence: /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/proof/service-c6/output.txt

## Test environment

```text
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```

{
  "podman_socket": "/run/user/1000/podman/podman.sock",
  "ping": "OK",
  "sweep_enabled": true,
  "native_test_bd": "source deps.env pins v1.4.0; wrapper verifies it"
}

The rootless runtime socket was ping-verified before criterion 3; the stale-testcontainer sweep was enabled. The isolation wrapper verified source deps.env’s bd v1.4.0 pin. These are setup receipts; they are not test results.

## Criterion 3 execution

```text
test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-5d73h1f6 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-5d73h1f6.FF1Q5x --base 71e328a3dabba0b27967b7492680f7a581e6ce22 --bead-json /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none
waiver_ref: none
failure_attribution: none (main suite has zero failures; strict lane uses its documented workflow baseline contract)
policy_lane: make lint / nogo — PASS in a fresh view at the pinned base
format_lane: //:go_format_test — PASS in a fresh view
drift_lane: make bazel-sync && git diff --exit-code — PASS in a fresh view
guards: four Makefile shell guards — PASS
ci_config_diff: none
fallback_reason: none
owned_topup: []
floor_topup: complete, all 14 steps exit 0; remote admission released before floor
delta_gate: shadow, full, reason=not-gate-pr; no narrowing applied
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/evidence/remote/logs
test_exec_bep: /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/evidence/remote/*.bep.json; byte-identical gzip archive /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/proof/bep-archive/
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 737.6317939758301, "waited_seconds": 0.001}
farm_test_seconds: 14994.328
skip_inventory: /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/evidence/remote/skip-inventory.json; supplementary authoritative strict/native read at /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/proof/skip-account/
```

The whole command is gate-criterion3.sh, with five un-narrowed remote phases (make -k check, acceptance, integration-packages, full integration except the separately measured latency names, then latency), the required strict lane, native floor and owned-name verification. Every remote test result is fresh, strategy remote, attempt 1 and inside its phase window.

| Phase | Fresh remote results | Cached/retried/other | Window |
|---|---:|---|---|
| unit | 453 | 0 / 0 / 0 | PASS |
| acceptance | 26 | 0 / 0 / 0 | PASS |
| integration-packages | 98 | 0 / 0 / 0 | PASS |
| integration-full | 17 | 0 / 0 / 0 | PASS |
| integration-latency | 1 | 0 / 0 / 0 | PASS |
| split-strict | 30 | 0 / 0 / 0 | PASS |

Verbatim main-suite reader (includes native floor; strict totals are separate):

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/evidence/remote/logs logs=609 logs_with_results=536
test_counts: PASS=168601 FAIL=0 SKIP=626
  (top-level result lines, column 0, summed over the 609 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+61 more)
diff_tests_executed:
  TestCachingStoreApplyEventRejectsStaleProjectedIsBlockedConflict PASS (integration-packages-50e5e5740ff056c0f347.log, unit-ea4511196531bb4b8c55.log)
  TestCachingStorePartialPrimeRefusesUnknownDependencyStatus PASS (integration-packages-5a4a1a23acc13a6dd98f.log, unit-67ebac86e290642784ea.log)
  TestFileStoreReadyParityConformance PASS (integration-packages-ad823e3d7eb71467b6af.log, unit-a93729df64a652fced43.log)
  TestFileStoreReadyProjectionRefreshesAcrossOpenInstances PASS (integration-packages-a9e2a6fbbc2774327994.log, unit-364160de6f2f808aa619.log)
  TestFileStoreReadyProjectionReportsRefreshErrors PASS (integration-packages-9ba15fc4ea01a6e0b979.log, unit-9a6a09bab414814cab53.log)
  TestMemStoreReadyParityConformance PASS (integration-packages-1f1f1fd03d13de1a8e5a.log, unit-3ee1ae2eaa26dfd63a88.log)
  TestMemoryBackedCachedReadyPreservesStepVerdictsAfterRescan PASS (integration-packages-20cfdbabba8f52b16e0b.log, unit-7f2c404ca64cd2da0395.log)
  TestMemoryBackedReadyReturnsCanonicalPrefixes PASS (integration-packages-ceb32a3c147a95796597.log, unit-67ebac86e290642784ea.log)
  TestUnchangedStatusEventDoesNotReopenTheReconcileLoop PASS (integration-packages-a9e2a6fbbc2774327994.log, unit-9a6a09bab414814cab53.log)
  TestLegGateJudgesInFullARowACacheServesPastItsAbsentBlocker PASS (unit-c3ba3906f9344263399d.log)
GATE_TEST_EVIDENCE_RESULT ok: 10 diff-owned tests verified by name
```

### Strict lane baseline contract

Raw strict counts are retained: **PASS=21181 FAIL=385 SKIP=155**. The documented SPLIT-STRICT LANE rule judges this lane by the workflow’s own baseline/ratchet step. Both packages’ known-failure/flaky lists, baselines, the judge and workflow are unchanged. None of this diff’s owned tests is in those two targets. This is not a waiver or a 3a per-test attribution.

```text
### split-strict
- ratchet: PASS (0 of 30 shard(s) failed; combined line caps failed in 0 package(s))
- tests: PASS (0 of 30 shard(s) with new failing tests)
- shards without a report: 0
split-strict combined line caps for cmd/gc: PASS (0 problem(s), 1 run(s))
split-strict combined line caps for internal/api: PASS (0 problem(s), 1 run(s))
```
Raw read and unchanged-file proof: `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/proof/strict-readback/`.

### Latency and load

latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS. Probe clear, first attempt, no deferred latency test. Raw probe and budget results are retained in execution.json.
load_metrics_native_floor: {"read_errors": 0, "run_max_load": 85.95, "run_mean_load": 81.8, "run_readings": 16, "run_start_load": 75.94, "threshold": 15, "wait_first_load": 52.83, "wait_max_load": 94.71, "wait_mean_load": 73.28, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 601}
```text
load_threshold: 15
load_waited_seconds: 601
load_wait_timed_out: 1
run_start_load: 75.94
run_max_load: 85.95
run_mean_load: 81.8
run_readings: 16
```
The native wait timed out under the ordinary bounded-wait policy; every native step then passed. No load threshold or endpoint was changed.

### Skip justification

All 882 skip events (including subtests and the strict lane) have printed reasons. All 319 distinct source sites are UNCHANGED, line_in_hunk=no. The 735 shared-reach events match named BASE runs in 38 original-phase/package groups; no new/reason-changed/no-reason/diff-owned row. The remaining 147 events have saved test-binary import-closure evidence and unchanged guards. Main top-level count remains 626; strict top-level count remains 155; those counts are not replaced by the all-event inventory.
Reasons, source excerpts, each SHARED-HUNKS entry, the production-code argument, exact log hashes, BASE commands and comparison rows are retained in the three proof units below. Guards cover unavailable optional tools/backends, platform/fixture capabilities, lane opt-ins and existing characterization cases; the removed cached-ready waiver is replaced by the owned suites’ actual PASS.
- `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/proof/skip-account/` (inventory, 319 sites, rationale, import reach references)
- `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/proof/base-skips/` (689 remote events, 34 groups)
- `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/proof/base-native/` (46 native events, four groups)

Verbatim comparison normalization notes; raw logs were never edited:

```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a05, head rbe-a14)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors (base 2381060876, head 434059719)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors (base 3020289706, head 2515572827)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestProxyProcessReapRegistryMatchesAnEquivalentSpelling (base 2525064185, head 3673446938)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors (base 1373123705, head 2625998083)
```

## Required CI job accounting

ci_required_closure: ["python3", "/home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py", "/var/tmp/gc-merge-validate.ga-5d73h1f6.FF1Q5x", "71e328a3dabba0b27967b7492680f7a581e6ce22", "cad8ab8c12afbc069c5fc87526da8fde617c426b", "fork"]
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
ci_required_leaf_count: 6; check and ci-required are aggregates, with no leaf status. The shared filter activates credential and pack checks too.

| Leaf job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Own run script, EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH empty, exit 0; runner outputs verified Linux and Windows. `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/runner-policy/command.json` |
| changes | LOCAL-PASS | ci_required_triggers.py evaluated actual merged workflow and repository matcher, exit 0. `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/closure/closure.txt` |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | Official Windows reach command exit 0 with empty stdout: none. Actual runner Windows 2025. `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/windows-reach/credential-provider-command.json` |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Own Windows test-binary closure over all eight package patterns, including both allowlists and explicit launch-shell step; changed beads paths are reached. Actual native execution awaits Windows PR CI. `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/windows-reach/native-job/reach.json` |
| windows-lane | LOCAL-PASS | All four own run commands exit 0: Windows whole-tree build and test compilation, tools/nogo Windows build/test compilation, Darwin whole-tree build/test compilation. Compile-only, not native Windows execution; fresh merged-tree view, load gate and isolation wrapper. `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/windows-lane/output.txt` |
| pack-gate | LOCAL-PASS | Both own workflow steps exit 0: bundled gastown pin check and GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live. Both canaries ran (cmd/gc 0.623s, acceptance 37.885s); fresh merged-tree view, load gate and isolation wrapper. `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/pack-gate/output.txt` |

ci_required_accounting:
```text
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/runner-policy/github-output.txt python3 .github/workflows/scripts/runner_policy.py; exit 0 | log /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/runner-policy/command.json
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-5d73h1f6.FF1Q5x 71e328a3dabba0b27967b7492680f7a581e6ce22 cad8ab8c12afbc069c5fc87526da8fde617c426b fork; exit 0 | log /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/closure/closure.txt
credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | non-linux runner; windows_reach.sh canonical-tree pinned-base reviewed-source returned exit 0, empty stdout (none) | log /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/windows-reach/credential-provider-command.json
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | non-linux runner; GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go list -mod=readonly -test -deps over the job’s eight actual package patterns, exit 0 (reach recorded) | log /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/windows-reach/native-job/reach.json
windows-lane | LOCAL-PASS | bash /var/tmp/gc-gate-ga-5d73h1f6-nke0zd51/ci-windows-lane.sh; exit 0 (verbatim workflow run commands retained under /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/job-specs) | log /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/windows-lane/output.txt
pack-gate | LOCAL-PASS | bash /var/tmp/gc-gate-ga-5d73h1f6-nke0zd51/ci-pack-gate.sh; exit 0 (verbatim workflow run commands and step env retained under /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/job-specs) | log /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/pack-gate/output.txt
```

windows_reach: credential-provider-windows=none (official command exit 0, empty stdout); windows-lane-test=own eight-pattern Windows test-binary closure reaches changed beads paths, including memstore.go and filestore.go. Exact file set and commands: `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required/proof/windows-reach/`.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none; both registry network probes passed and the live pack job ran locally.

A merge requires CI / required green on the published head and both deferred Windows jobs successful (or skipped only if their actual path filter is false). MPR watches CI after handoff. A deferred failure keeps the PR unmerged and returns through review/re-gate; this PASS authorizes opening the PR only.

Evidence root: `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3`; CI accounting: `/var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.ci-required`. C6/fast/named/base service receipts are copied under proof/ before scratch reduction.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-5d73h1f6.c3/evidence
