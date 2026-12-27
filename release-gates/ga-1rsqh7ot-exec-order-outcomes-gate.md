# Release gate: exec order tracking outcomes

**Verdict:** **PASS**

Bead ga-1rsqh7ot; evaluated 2026-12-15T01:37:25.037480+00:00.
Reviewed source: ceb5fb18ed680cee7841013af471fd2c3c18ed8a. Fresh isolated deploy branch is cut from this exact commit; this record is its only added commit. Gate tests use the clean merged tree identified below. No self-rebase or hand conflict resolution. MPR via mayor retains merge authority.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Reviewer ga-1sh7cz05 explicitly PASSED this exact resolved source; fresh re-publication was reviewed, not admitted by carryover from the old failed source. |
| 2 | PASS | Failure, start-error, timeout and NUL/UTF-8 reason behavior verified in code and fresh named results; success, close verification and retry controls PASS. PM publication acceptance and complexity zero-growth proved below. |
| 3 | PASS | Canonical fresh remote-exec full suite: 166935 PASS / 0 FAIL / 630 SKIP. Three diff-owned tests PASS; all eight PM-required names PASS. Native floor, measured latency, shared-helper pinned-base skip comparison and all six required CI leaves accounted. |
| 4 | PASS | No unresolved HIGH review findings. Existing accepted nonblocking follow-ups and persisted diagnostic limits remain disclosed, without adding them to this patch. |
| 5 | PASS | Tested scratch clean; publication checks permit only the gate record as the added staged file. Active .githooks verified and the actual record commit runs its hook. |
| 6 | PASS | Clean merge on frozen current-tip base; Bazel build/nogo //... passed (1531 targets/29029 actions/190.622s), explicit45GiB disk floor. |
| 7 | PASS | One order-tracking outcome theme, exactly two source files +122/-12. Live unmodified scope/cascade guards accept actual lineage IDs; no internal agent docs, independent feature or fabricated ancestry claim. |

## Behavior and acceptance

Deferred close still uses the same order store and tracking bead, at the same completion point before doneInflight. Exec error/start/timeout text now reaches the reason; success keeps the existing completion reason. NUL bytes are removed and invalid UTF-8 repaired before the reason is passed as an argv word. Existing close verification and transient-conflict retry semantics remain. No new test/RED/mutation result was authored by this deployer.

```text
Unmodified gate-test-evidence.py CLI on4top-level controls, same module scan/judge strict=True for all8exact names; separate supporting PM evidence, not a diff-ownership change. First CLI rejected the hyphenated subcase as an input-format error before reading logs; preserved pm-reader-unsupported-input.txt. No tests rerun.
TestCloseOrderTrackingBeadErrorsWhenVerificationStillOpen PASS (integration-packages-509ef0a6cd81866833cc.log, unit-5a9df316125cd0aeff2e.log)
TestCloseOrderTrackingBeadRetriesTransientCloseConflict PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-10cc7795c0ec199a5530.log)
TestOrderDispatchFailedExecClosesTrackingBeadWithFailureReason PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-f93a0ca96ccc61d0cae9.log)
TestOrderDispatchClosesTrackingBead PASS (integration-packages-e5330b8c981927473156.log, unit-fd5e3580c03ca31d577c.log)
TestOrderDispatchFailedExecClosesTrackingBeadWithFailureReason/non-zero_exit_names_the_status_and_the_output_tail PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-f93a0ca96ccc61d0cae9.log)
TestOrderDispatchFailedExecClosesTrackingBeadWithFailureReason/failure_to_start_names_the_start_error PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-f93a0ca96ccc61d0cae9.log)
TestOrderDispatchFailedExecClosesTrackingBeadWithFailureReason/output_with_a_NUL_byte_and_a_half_rune_still_closes_the_bead PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-f93a0ca96ccc61d0cae9.log)
TestOrderDispatchFailedExecClosesTrackingBeadWithFailureReason/timeout_names_the_timeout PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-f93a0ca96ccc61d0cae9.log)
```

The strictCloseReasonStore.CloseAll helper and unicode/utf8 import are the two shared hunks. The helper is instantiated only in the passing success control and new failure-reason test; it is not a TestMain/init change. Actual source locations and fresh base measurement are retained below. Importing a Go main package is not possible; the changed test-only helper is absent from subprocess gc binaries. No other package shares these test-only hunks.
Durable diagnostic limit: the close reason now persists a copy of existing env-value-redacted exec failure text and output tail. Tail cap is2048bytes BEFORE sanitation; truncation marker, prefixes and error text are extra, and UTF-8 repair can expand the text. This is not a2048byte total-reason bound. Environment-value redaction does not catch unrelated script-printed secrets absent from that environment. Separate argv words and a fixed failure prefix introduce no shell/SQL sink.
Accepted follow-ups remain OPEN: ga-0bgy6tcq for unpinned required-param/event-cursor-read/cursor-label/outcome-label branches; ga-57ygaut2 for formula/wisp failure reasons. dispatchWisp is unchanged, while the shared pre-dispatch required-parameter refusal uses the failed-reason path. No claim that all formula behavior is unchanged.
PM acceptance: preserved original2f63/9b41/9cc history and original refs; newceb source is independently proved equal to clean merge(original reviewed9cc, original fresh base103913). This run uses its own current base d8c, fresh review, full gate and live publication guards. Old FAIL and old source records stay unchanged; no fabricated IDs, stack/guard override or counter reset.

```json
{
  "fresh_original_base": "1039137828181e62ab15eb165894aab4a69e7d31",
  "original_reviewed_source": "9ccaa851c79a913fdfcb1f4061a23228db38ad72",
  "new_reviewed_source": "ceb5fb18ed680cee7841013af471fd2c3c18ed8a",
  "reference_clean_merge_tree": "60008663f41a57d69326b651247a4ac84aa60823",
  "new_source_tree": "60008663f41a57d69326b651247a4ac84aa60823",
  "equal": true,
  "accepted_lineage": [
    "ga-1rsqh7ot",
    "ga-6kpc7w3r",
    "ga-01xzdf8",
    "ga-nzrnsc"
  ]
}
```

complexity_rule: zero growth, clause(ii). Actual base and merge make complexity-check exit2 on identical293-row measured reports; every merge row no worse. Pinned make complexity-diff exits0 with exact prefix and no threshold changes. Baseline JSON is not edited; the rule itself scores PASS, no waiver or failure attribution.

```json
{
  "base": "d8c92e4f0b5046d4bf47200cb1693a43eb95b191",
  "merge_head": "942d22af3b4a4eb61209db95ef895b28eb88437c",
  "clause": "ii",
  "base_exit": 2,
  "merge_exit": 2,
  "diff_exit": 0,
  "base_offender_rows": 293,
  "merge_offender_rows": 293,
  "all_merge_rows_no_worse": true,
  "rows_identical": true,
  "diff_stdout": "complexity: diff against d8c92e4f0b5046d4bf47200cb1693a43eb95b191\ncomplexity: no threshold changes\n",
  "base_stderr_sha256": "f4fdf564092f84d7058da3c99c3a0480fc1af67c7c8343b3ea4fd19f495c3158",
  "merge_stderr_sha256": "f4fdf564092f84d7058da3c99c3a0480fc1af67c7c8343b3ea4fd19f495c3158"
}
```

## Source, build and fast lanes

deploy_mode: remote
base_branch: main
base_ref: origin/main
push_remote: fork
reviewed_source: ceb5fb18ed680cee7841013af471fd2c3c18ed8a
merge_state: clean (origin/main@d8c92e4f0b5046d4bf47200cb1693a43eb95b191)
gate_base_kind: current-tip
gate_base: d8c92e4f0b5046d4bf47200cb1693a43eb95b191
gate_head: ceb5fb18ed680cee7841013af471fd2c3c18ed8a
merge_validation_head: 942d22af3b4a4eb61209db95ef895b28eb88437c
gate_tree: 5187874add0cb9bcb17b6f3928a9bf7a7012d74c
criterion-6-merge-validated: actual clean merge built via bazel build --config=remote-exec --noremote_local_fallback //... -> exit0,1531targets,29029actions,190.622s.
format_lane: run-pinned-lint.sh -- make fmt-check -> PASS; pinned/resolvedgolangci-lint2.14.0.
policy_lane: make lint NOGO_BUILD_FLAGS="--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix"; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary -> PASS.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback"; git diff --exit-code -> PASS.
fast_lane: PASS 2026-12-15T00:47:48.360648+00:00 before runtime/suite, serial fresh committed views, frozen gate-base knobs, normal load gate, isolation wrapper, detached services.
wrapper_mode: PASS-THROUGH (no claim of stripped/isolated ambient environment).
runtime: rootless Podman socket/_ping/rootless=true; ICU74 recorded loader/library hashes OK. Native runtime provisioning is the canonical runner, no endpoint replacement.
known_red_precheck: explicit --rig gascity, proceed reason=nothing-known-red. heavy_mode:none.
disk_floor: explicit45GiB before C6/C3; admission observed57.0GiB.
hooks: make check-hooks passes; active .githooks; actual gate-only commit runs pre-commit. Final record-only publication uses official gate_publish_qualify/push with exact reviewed source preserved.
scope guards: accepted actual ga-1rsqh7ot, ga-6kpc7w3r, ga-01xzdf8, ga-nzrnsc; cascade/stdout empty; no stack. Guards repeated before publication.
## Fresh test evidence

test_exec_mode: remote-exec
fallback_reason: None
test_cmd_scope: full-suite
criterion3_valid: true
test_counts: 166935 PASS / 0 FAIL / 630 SKIP
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/logs
waiver_ref: none (gascity has no waiver path)
ci_lane_run: n/a (no CI config change)
platform_lane_log: n/a (no Windows-tagged owned test)
Canonical launcher:
```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3 --key 5187874add0cb9bcb17b6f3928a9bf7a7012d74c -- env GC_GATE_REMOTE_ENABLED=1 ISOLATED_TEST_MIN_FREE_GB=45 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-1rsqh7ot GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.5ArBjU8U --base d8c92e4f0b5046d4bf47200cb1693a43eb95b191 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/bead-before-c3.json --owned /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence
```

Actual canonical command metadata:
```json
[
  "test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
  "test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
  "test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
  "test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec",
  "test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"
]
```

Counts are top-level result executions across retained jobs/floor, not unique test names. Fresh BEPs audit remote/no-cache flags and actual results, all suite legs, native floor and measured latency. Supporting base reproductions never replace any head suite phase.

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/logs logs=605 logs_with_results=534
test_counts: PASS=166935 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 605 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+59 more)
diff_tests_executed:
  TestCloseOrderTrackingBeadErrorsWhenVerificationStillOpen PASS (integration-packages-509ef0a6cd81866833cc.log, unit-5a9df316125cd0aeff2e.log)
  TestCloseOrderTrackingBeadRetriesTransientCloseConflict PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-10cc7795c0ec199a5530.log)
  TestOrderDispatchFailedExecClosesTrackingBeadWithFailureReason PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-f93a0ca96ccc61d0cae9.log)
GATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name
```

skip_justification: unchanged skip lines plus the official function/shared-hunk evidence; affected cmd/gc names (parents included) reproduced at immutable d8c92e4f0b5046d4bf47200cb1693a43eb95b191 using matching head lane flags and exact native-floor command. Official --compare-skips output accepts all judged rows pre-existing; generated/account differences, if any, are explicitly recorded, never rewritten.

```json
{
  "inventory_rows": 812,
  "canonical_rows": 614,
  "split_strict_rows": 198,
  "unchanged_site_counts": {
    "skip-sites-proof.txt": 308,
    "skip-common-sites-proof.txt": 15
  },
  "native_skips_covered": [
    {
      "test": "TestReplay",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestSimCoverageGate",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestSessionEventPumpLiveHerdr",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestMoleculeAutocloseAgreesWithTheFrozenReference/refused/graph_root,_step_in_graph",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestMoleculeAutocloseAgreesWithTheFrozenReference/refused/graph_root,_step_on_the_work_ledger",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestMoleculeAutocloseAgreesWithTheFrozenReference/refused/root_in_both_(co-resident_id)",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestMoleculeAutocloseAgreesWithTheFrozenReference/refused/legacy_parent_in_graph_only",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestMoleculeAutocloseAgreesWithTheFrozenReference/refused/legacy_parent_in_both",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestMoleculeAutocloseAgreesWithTheFrozenReference/gate_on/graph_root,_step_on_the_work_ledger",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestMoleculeAutocloseAgreesWithTheFrozenReference/gate_on/root_in_both_(co-resident_id)",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestMoleculeAutocloseAgreesWithTheFrozenReference/gate_on/legacy_parent_in_graph_only",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestMoleculeAutocloseAgreesWithTheFrozenReference/gate_on/legacy_parent_in_both",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/unsplit/class_row_under_a_rig_convoy",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/whole_split/class_row_under_a_rig_convoy",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/refused/class_row_under_a_city_convoy",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/refused/class_row_under_a_rig_convoy",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/refused/class_row,_reserved_parent_id",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/refused/class_row_under_a_convoy_with_an_open_binding_child",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/refused/class_row,_the_home_cannot_be_read",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/gate_on/class_row_under_a_city_convoy",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/gate_on/class_row_under_a_rig_convoy",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/gate_on/class_row,_reserved_parent_id",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/gate_on/class_row_under_a_convoy_with_an_open_binding_child",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestConvoyAutocloseAgreesWithTheFrozenReference/gate_on/class_row,_the_home_cannot_be_read",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/unsplit/graph_fails",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/unsplit/both,_graph_fails",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/unsplit_with_a_rig/graph_fails",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/unsplit_with_a_rig/both,_graph_fails",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/refused/graph",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/refused/both",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/refused/graph_fails",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/refused/both,_graph_fails",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/gate_on/graph",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/gate_on/both",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/gate_on/graph_fails",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestCollectInputConvoyRootsAgreesWithTheFrozenReference/gate_on/both,_graph_fails",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-0.log"
    },
    {
      "test": "TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-2.log"
    },
    {
      "test": "TestMetadataEmptyStringClearContract/Postgres/SetMetadata",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-2.log"
    },
    {
      "test": "TestMetadataEmptyStringClearContract/Postgres/SetMetadataBatch",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-2.log"
    },
    {
      "test": "TestMetadataEmptyStringClearContract/Postgres/Update",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-2.log"
    },
    {
      "test": "TestMetadataEmptyStringClearContract/Postgres/BatchClearsOneKeyKeepsAnother",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-2.log"
    },
    {
      "test": "TestBrProviderConformance",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-4.log"
    },
    {
      "test": "TestActivityLive",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-6.log"
    },
    {
      "test": "TestHerdrConformance",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-6.log"
    },
    {
      "test": "TestSessionEventsLive",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-6.log"
    },
    {
      "test": "TestProviderLiveClaudeKindPath",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-6.log"
    },
    {
      "test": "TestProviderLiveOccupantSwapKeepsLiveness",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-6.log"
    },
    {
      "test": "TestProviderLive",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-6.log"
    },
    {
      "test": "TestShellIsolationLiveHerdr",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-6.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/Start_CreatesRunningSession",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/Start_DuplicateReturnsError",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/Start_ConcurrentDistinctSessions",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/Stop_MakesSessionNotRunning",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/Stop_Idempotent_NotRunning",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/Stop_Idempotent_AlreadyStopped",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/Stop_ConcurrentDistinctSessions",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/Interrupt_ConcurrentDistinctSessions",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/IsRunning_ConcurrentDistinctSessions",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/ListRunning_FindsSessions",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/ListRunning_PrefixFiltering",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/ListRunning_ExcludesStopped",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/ListRunning_EmptyPrefix",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/ListRunning_ConcurrentDistinctPrefixes",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/ProcessAlive_EmptyNamesReturnsTrue",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/ProcessAlive_FalseAfterStop",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/ProcessAlive_ConcurrentDistinctSessions",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/FencedInput_MatchingFenceDelivers",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/FencedInput_MismatchedFenceRefusesEveryInput",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/FencedInput_AbsentSessionRefuses",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors/SharedSession",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-7.log"
    },
    {
      "test": "TestGetKeyBinding_SkipsGasTownBindings",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-8.log"
    },
    {
      "test": "TestGetKeyBinding_CapturesUserBinding",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-8.log"
    },
    {
      "test": "TestIsGTBinding_DetectsGasTownBindings",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-8.log"
    },
    {
      "test": "TestSetBindings_PreserveFallbackOnRepeatedCalls",
      "log": "/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs/floor-8.log"
    }
  ],
  "scope": "Two shared test-only hunks in cmd/gc/order_dispatch_test.go. Full test-binary dependency closures default/integration exclude cmd/gc for all other inventoried Go packages. Exact unchanged skip sites; all affected cmd/gc names including parents reproduced at frozen base in normal unit, integration-packages, split-strict and native floor as needed.",
  "base_comparison_summaries": [
    "phase=unit COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING",
    "phase=integration-packages COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING",
    "phase=split-strict COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING",
    "phase=native-floor COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING"
  ],
  "COMPARE_NOTES": [
    "phase=integration-packages COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a03)"
  ],
  "supporting_base": "d8c92e4f0b5046d4bf47200cb1693a43eb95b191",
  "common_source_map": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/skip-common-source-map.json",
  "shared_helper_reach": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/shared-helper-reach.json"
}
```

Additional split-strict lane: workflow-selected cli/api variants,30fresh remote results,0cached; workflow verdict pass. Separate by-name/count account:
```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/split-strict/logs logs=30 logs_with_results=30
test_counts: PASS=21056 FAIL=385 SKIP=155
  (top-level result lines, column 0, summed over the 30 logs; a test that several jobs run counts once per job; sub-tests are not counted)
failed: TestOrderTrackingSweepWatchdogFallsBackToConfiguredRigStore (split-strict-08937d0ca352ccf10f89.log)
failed: TestOpenControlStoreAtForCityPreservesFileAndExecProviderStores (split-strict-08937d0ca352ccf10f89.log)
failed: TestWorkflowDeleteSourceSweepsTheRelocatedRoots (split-strict-08937d0ca352ccf10f89.log)
failed: TestFormulaCookAttachStampsMetaOnTheSubDAGRoot (split-strict-08937d0ca352ccf10f89.log)
failed: TestControllerReloadsNamedSessionModeAndAppliesIdleTimeout (split-strict-08937d0ca352ccf10f89.log)
failed: TestNudgeDrainInjectTokenlessHook (split-strict-08937d0ca352ccf10f89.log)
failed: TestAttachGitHubPRRepairWorkflowStaysOnTheOneStoreOnSingleStoreCity (split-strict-08937d0ca352ccf10f89.log)
failed: TestOrderDispatchOpenWispWithOpenStepsBlocksRedispatch (split-strict-08937d0ca352ccf10f89.log)
failed: TestConvergeCLIReadsTheScopeTheControllerWrites (split-strict-08937d0ca352ccf10f89.log)
failed: TestRouteRecoveryDeltaReadCountDoesNotScaleWithCandidates (split-strict-08937d0ca352ccf10f89.log)
failed: TestEmitDueComputeFactsBoundsClosedIntervalScan (split-strict-08937d0ca352ccf10f89.log)
failed: TestBeadStoresForIDClassArmBeatsRigRouteCapture (split-strict-0b08937c125a252a4cec.log)
failed: TestProjectWorkflowEventFallsBackToSubjectWhenPayloadMissing (split-strict-0b08937c125a252a4cec.log)
failed: TestBeadListAllTrueBoundsCounterStore (split-strict-0b08937c125a252a4cec.log)
failed: TestBeadUpdateRefusalMaterializesNothing (split-strict-0b08937c125a252a4cec.log)
failed: TestBeadGraphReturnsErrorWhenGraphListFails (split-strict-0b08937c125a252a4cec.log)
failed: TestBeadListSplitCityKeepsWorkLegsBounded (split-strict-0b08937c125a252a4cec.log)
failed: TestBeadReadyReturns503OnEmptyPartialTotalOutage (split-strict-0b08937c125a252a4cec.log)
failed: TestBeadStoresForIDUsesLongestConfiguredHyphenatedPrefix (split-strict-0b08937c125a252a4cec.log)
failed: TestHandleOrdersFeedReturnsWorkflowAndScheduledOrderRuns (split-strict-0b08937c125a252a4cec.log)
failed: TestHandleOrdersFeedIncludesRigStoreTrackingBeads (split-strict-0b08937c125a252a4cec.log)
failed: TestHandleOrderHistoryIncludesStoreRefForCollidingIDs (split-strict-0b08937c125a252a4cec.log)
failed: TestHandleOrderHistoryDetailUsesStoreRefForCollidingIDs (split-strict-0b08937c125a252a4cec.log)
failed: TestSlingGraphV2RejectsLegacySourceWorkflowConflict (split-strict-0b08937c125a252a4cec.log)
failed: TestHandleStatusWorkCountsUseCounterStores (split-strict-0b08937c125a252a4cec.log)
failed: TestWaitInspect_NoStoreIsServiceUnavailable (split-strict-0b08937c125a252a4cec.log)
failed: TestRunCancelStoreFailureReports503 (split-strict-0b08937c125a252a4cec.log)
failed: TestRunCancelPartialFailureStopsClaimsAndRetryCompletes (split-strict-0b08937c125a252a4cec.log)
failed: TestOrderStoreInfosStayOnTheOneStoreOnSingleStoreCity (split-strict-0b08937c125a252a4cec.log)
failed: TestOrderHistoryStoreRefUnchangedOnSingleStoreCity (split-strict-0b08937c125a252a4cec.log)
failed: TestAPIKeepsTheProbeWhenTheStateReportsRelics (split-strict-0b08937c125a252a4cec.log)
failed: TestWorkflowEventRootProbesTheBindingBeforeTheScopeItNames (split-strict-0b08937c125a252a4cec.log)
failed: TestAPIBeadCloseResolvesTheOwningScopeAsTheCommitRepo (split-strict-0b08937c125a252a4cec.log)
failed: TestBeadStoresForIDClassArmBeatsShadowingRigPrefix (split-strict-1239370aafc897022a9e.log)
failed: TestGraphResidentSingleStoreByteIdentical (split-strict-1239370aafc897022a9e.log)
failed: TestBeadListReturns503OnTotalOutage (split-strict-1239370aafc897022a9e.log)
failed: TestResolveStoreByPrefixDoesNotCaptureForeignRoute (split-strict-1239370aafc897022a9e.log)
failed: TestWorkflowGetSelectsScopedRootMatch (split-strict-1239370aafc897022a9e.log)
failed: TestSourceWorkflowStoresOmitsGraphLegOnSingleStoreCity (split-strict-1239370aafc897022a9e.log)
failed: TestHandleStatusServesRecentResponseDespiteIndexAdvance (split-strict-1239370aafc897022a9e.log)
failed: TestBuildWorkflowRunProjectionsKeepsInProgressChildrenOnHistoryFailure (split-strict-1239370aafc897022a9e.log)
failed: TestWholeSplitBindingIsAuthorityForEveryReservedPrefix (split-strict-1239370aafc897022a9e.log)
failed: TestBeadCreateOnAnUnsplitCityIsUnchanged (split-strict-1239370aafc897022a9e.log)
failed: TestAPIResidencyTopologyIsSingleStoreOnADefaultCity (split-strict-1239370aafc897022a9e.log)
failed: TestIsGraphConvoyIDSkipsARelicFreeRig (split-strict-1239370aafc897022a9e.log)
failed: TestRunViewsAgreeWithBeadAfterOutOfProcessClaim (split-strict-1239370aafc897022a9e.log)
failed: TestFormulaCookAttachFailedMetaStampReportsTheLiveGraft (split-strict-155c29a3c6c9d15ef511.log)
failed: TestCmdMailSendNoBodyStillWorks (split-strict-155c29a3c6c9d15ef511.log)
failed: TestOrderSweepTrackingRunsToCompletionWithoutACheckBudget (split-strict-155c29a3c6c9d15ef511.log)
failed: TestClosedHookSessionIsNotServed (split-strict-155c29a3c6c9d15ef511.log)
failed: (+335 more)
diff_tests_executed:
  TestCloseOrderTrackingBeadErrorsWhenVerificationStillOpen PASS (split-strict-eb53670f3f5db3569806.log)
  TestCloseOrderTrackingBeadRetriesTransientCloseConflict PASS (split-strict-ba8b5ceeff5b3dfc2149.log)
  TestOrderDispatchFailedExecClosesTrackingBeadWithFailureReason PASS (split-strict-554aa9178ef6d31b2446.log)
GATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name
```

Evidence preparation corrections: supporting PM CLI input rejected a hyphenated subcase before reading logs; four root names use the supported CLI and eight exact names use the unmodified reader scanner/judge(strict=True). Two supporting baseline setup attempts were stopped/readback inactive after local compile strategies were observed, each with zero testResult events; both raw records are rejected and retained. Final base preparation generates the standard ignored transport config INSIDE its fresh view, verifies actual executor expansion before tests, and uses the canonical remote client in a fresh evidence directory. The complete head gate was not rerun, narrowed, attributed or waived.
## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.5ArBjU8U d8c92e4f0b5046d4bf47200cb1693a43eb95b191 ceb5fb18ed680cee7841013af471fd2c3c18ed8a fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293

```text
diff d8c92e4f0b5046d4bf47200cb1693a43eb95b191...ceb5fb18ed680cee7841013af471fd2c3c18ed8a: 2 changed files
  filter packs                no match
  filter credential_provider  no match
  filter shared               no match
suite_mode: filtered  (shared filter did not match)

ci-required needs 7 jobs; transitive closure 7 jobs
job key                                  kind       runs-on                    trigger
runner-policy                            LEAF       linux                      EVERY-PR
changes                                  LEAF       linux                      EVERY-PR
check                                    AGGREGATOR linux                      EVERY-PR
  credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
  pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
  windows-lane                           LEAF       linux                      EVERY-PR
  windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR

6 LEAF jobs need a status; the rest are rolled up through their needs.
```

ci_required_accounting:
```text
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.5ArBjU8U d8c92e4f0b5046d4bf47200cb1693a43eb95b191 ceb5fb18ed680cee7841013af471fd2c3c18ed8a fork; exit0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/ci-required-triggers.txt
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/ci-required/runner-policy.outputs python3 .github/workflows/scripts/runner_policy.py; exit0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/ci-required/runner-policy.log; nonempty GITHUB_OUTPUT /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/ci-required/runner-policy.outputs
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | cwd=.: GOOS=windows go build ./...; cwd=.: GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; cwd=tools/nogo: GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...; cwd=.: GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; exit0; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/ci-required/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; own Windows test-binary closure from both workflow package lists and explicit herdr prompt-suffix step, exit0: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/ci-required/windows-native-closure.txt; reached paths=none; vet results=[]; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/ci-required/windows-native-reach.json
```

windows_reach.windows-lane-test: none
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
PR-open clearance does not authorize merge. MPR must require CI / required green on the CURRENT published head and all deferred jobs success (or their own false path filter). Cross-build/vet is not native Windows test execution.
## Load and retained evidence

c6-output.txt: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
fast-format-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.39 run_max_load=11.08 run_mean_load=10.62 run_readings=7 wait_first_load=11.39 wait_max_load=11.39 wait_mean_load=11.39 wait_readings=1 read_errors=0
fast-policy-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.09 run_max_load=11.72 run_mean_load=11.72 run_readings=1 wait_first_load=11.09 wait_max_load=11.09 wait_mean_load=11.09 wait_readings=1 read_errors=0
fast-drift-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.22 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.22 wait_max_load=12.22 wait_mean_load=12.22 wait_readings=1 read_errors=0
complexity-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.13 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.13 wait_max_load=12.13 wait_mean_load=12.13 wait_readings=1 read_errors=0
runtime-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.43 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.43 wait_max_load=12.43 wait_mean_load=12.43 wait_readings=1 read_errors=0
c3-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=9.47 run_max_load=13.99 run_mean_load=9.50 run_readings=43 wait_first_load=9.47 wait_max_load=9.47 wait_mean_load=9.47 wait_readings=1 read_errors=0
skip-base-output.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.91 run_max_load=15.19 run_mean_load=14.80 run_readings=4 wait_first_load=21.68 wait_max_load=21.68 wait_mean_load=17.96 wait_readings=8 read_errors=0
native_floor_load:
```json
{
  "threshold": 15,
  "waited_seconds": 0,
  "wait_timed_out": 0,
  "run_start_load": 6.37,
  "run_max_load": 8.71,
  "run_mean_load": 8.09,
  "run_readings": 7,
  "wait_first_load": 6.37,
  "wait_max_load": 6.37,
  "wait_mean_load": 6.37,
  "wait_readings": 1,
  "read_errors": 0
}
```

ci_job_load:
```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.5ArBjU8U head=942d22af3b4a tree=5187874add0c dir=/var/tmp/gc-fresh-tree.CdeWWN modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.5ArBjU8U,bazel-out
GATE_BASE_RECORD base=d8c92e4f0b5046d4bf47200cb1693a43eb95b191 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.CdeWWN
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.71 run_max_load=15.44 run_mean_load=14.47 run_readings=7 wait_first_load=12.71 wait_max_load=12.71 wait_mean_load=12.71 wait_readings=1 read_errors=0
```

machine_record:
```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote","gate_base":"d8c92e4f0b5046d4bf47200cb1693a43eb95b191","gate_head":"ceb5fb18ed680cee7841013af471fd2c3c18ed8a","admission":{"class":"remote","floor_gib":25.0,"free_gib":57.0589714050293,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"d8c92e4f0b5046d4bf47200cb1693a43eb95b191","head":"ceb5fb18ed680cee7841013af471fd2c3c18ed8a","merge":"942d22af3b4a4eb61209db95ef895b28eb88437c","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"7c576f68cafdd75e4d5504e452ae09402065a789d80cd49199e8f26148c62bc4"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/order_dispatch.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1456.252},"farm_test_seconds":14150.845,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":86.109,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=59.49 load5=61.68 load15=33.82 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=42.60 load5=57.68 load15=33.10 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=42.60 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.31 53.56 32.39 13/1023 41368"],"window":{"readings":8,"max_load1":"42.60","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43740}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":6.37,"run_max_load":8.71,"run_mean_load":8.09,"run_readings":7,"wait_first_load":6.37,"wait_max_load":6.37,"wait_mean_load":6.37,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":219993}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":166935,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestCloseOrderTrackingBeadErrorsWhenVerificationStillOpen PASS (integration-packages-509ef0a6cd81866833cc.log, unit-5a9df316125cd0aeff2e.log)\n  TestCloseOrderTrackingBeadRetriesTransientCloseConflict PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-10cc7795c0ec199a5530.log)\n  TestOrderDispatchFailedExecClosesTrackingBeadWithFailureReason PASS (integration-packages-aa6cf5c138f0b61b866a.log, unit-f93a0ca96ccc61d0cae9.log)\nGATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name\n"}
```

Full full raw execution retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence/execution.json; SHA256 775c60207daf4fbd0256a5c91361e805202050279c5ec4b5d65f62fe9cf7d6b4.
Full complete by-name reader retained: 9 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/reader-whole.txt; SHA256 e16db86506475162e9b1d32b5acc28bdeef46f6ffe72ee76b8f3d926e8996295.
Full PM named controls and subcases retained: 9 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/pm-required-reader.txt; SHA256 f7671b5656679189e6b43ba0a03153412b8e3a55bdec0b330ae7971e54882e5c.
Full retained raw artifact manifest retained: 12588 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/retained-artifacts-manifest.json; SHA256 3d041bd8b2c2d7428843be08dc7459ab532ef44d4754f7aa439c5760f8dd56d4.
Full ordinary skip sites retained: 308 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/skip-sites-proof.txt; SHA256 c1aaf5822d4412ca32a3a729d50cd81d86e5cc20ce097dcbbb63311b0ca29932.
Full common skip sites retained: 15 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/skip-common-sites-proof.txt; SHA256 bf8b5cdaf59cdf1a025703ea1af140dbf065b61760fc1ce4a30995f35a139bde.
Full supporting base execution plan retained: 1208 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/skip-base/plan.json; SHA256 52c03edd73384cbeb2790bec82493f67f5a67f4c67b206528f2aa79425554af7.
Full supporting base actual executions retained: 1215 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/skip-base/baseline-executions.json; SHA256 a20e92c5a07733530accd06d77c4aed82a3c18a8aadc5ef1901ff163634c2e1c.
Full skip comparisons retained: 511 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/skip-base-comparisons.txt; SHA256 826848c0dede90c362042854e1b49ec6dce44ab92a93af88182de0457be97622.
Full shared-helper reach retained: 753 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/shared-helper-reach.json; SHA256 f71c2972b2d0818426e1522dabbea94ec0f5df293bcff08510f53bf35be7b0b2.
Full source acceptance retained: 37 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/acceptance-evidence.json; SHA256 01208d8501b97ebb29ee664c9de4d3bdc5ce4154caba40278a62a8fa6c3ecac4.
Full preserved original lineage retained: 26 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/original-lineage-preservation.json; SHA256 5543e930579a879bdb4671317578e71765095303e99f1e60a51d8f31b3d7b868.
Full fresh complexity comparison retained: 15 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/complexity-zero-growth-proof.json; SHA256 333c60bd968ec206743d52904247553e8db5f5560506a8b41b55154ba2611286.
Full CI accounting retained: 6 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/ci-required/accounting.txt; SHA256 0836f32926212e815f5653fcdc96871c71f0e7e30e354e6086e6d5df27ca7b57.
Full native Windows own closure retained: 40 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-1rsqh7ot-zh0oh7ef/ci-required/windows-native-reach.json; SHA256 537328b638af42c9b8f1556ebee8962b9e089000d111ec52e16c20310a1de08f.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-1rsqh7ot.c3/evidence
