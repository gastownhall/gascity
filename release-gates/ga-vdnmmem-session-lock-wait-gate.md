# Session mutation lock wait release gate

**Verdict:** **PASS**

- Gate bead: ga-5wntgx4j; review: ga-9qwst470 (closed PASS).
- Evaluated: 2026-12-29T17:14:44.644203+00:00.
- Reviewed source: `e7f7efc0a8e451f03e249ea89bf639b031dd69f1`. Source branch is provenance only.
- Publication: existing gastownhall/gascity PR #8506 only, `deploy/ga-vdnmmem-gate`, ordinary fast-forward; mayor binding verified on this gate bead.
- gate_base: `855bfe3943f192a978ced80163142fbc3f5c0012`
- gate_head: `e7f7efc0a8e451f03e249ea89bf639b031dd69f1`
- gate_base_kind: current-tip
- merge_head: `4e6e68cd8cf94dcb45cab1ab42d29a076ba53fea`
- merge_tree: `ef7622baead05c83557865efd8ebef51c95e2c9a`
- merge_state: clean (origin/main@855bfe3943f192a978ced80163142fbc3f5c0012)
- merge_validation: clean merge built and tested; MPR verifies current PR-head CI and settles any later base movement at merge time.
- reviewer_tests_verified: 73da19a47b6bf8e19d1cbe516db28b0f50f0132d -> e7f7efc0a8e451f03e249ea89bf639b031dd69f1 files=cmd/gc/session_start_lock_wait_test.go,cmd/gc/start_gate_classification_test.go.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-9qwst470; reviewer-added-tests.sh independently verified the direct test-only commit and exact two-file list. |
| 2 | Acceptance criteria met | PASS | All 27 diff-owned tests PASS by name; the two new non-recording driver subcases also PASS in unit and integration. Bounded acquisition, healthy-candidate progress, resource release and pending-create residue folding are covered. Same-PR binding pins publication to #8506. |
| 3 | Tests pass | PASS | Fresh complete five-phase farm chain, native floor, required split-strict verdict and all six CI-required leaf accounts below. No waiver. |
| 4 | No open HIGH findings | PASS | Closed review PASS; no unresolved HIGH finding in that review. Current PR engagement is our account and recognized automation. |
| 5 | Final branch clean | PASS | Gate scratch and publication worktree checked clean before the record is written. Publication adds only this record; clean committed status is checked before push. |
| 6 | Merge state recorded and build/vet pass | PASS | Clean merge at 4e6e68cd8cf94dcb45cab1ab42d29a076ba53fea; bazel build --config=remote-exec --noremote_local_fallback //... exited 0 in 235.928s, including nogo/vet. |
| 7 | Single feature theme | PASS | Tick-side session-mutation lock waits, their resource accounting and recovery residue. Net source changes are cmd/gc plus this gate record. Ancestry scope check passed for the reviewed build lineage and live PR #8506. |

## Acceptance and scope

The three bounded acquisitions are start preparation, pending-create rollback and running-pending-create recovery. Busy acquisition leaves work for a later tick; healthy candidates progress in the same pass. The start gate precedes slot/probe/breaker accounting. A lock taken after the gate releases the acquired slot and probe and preserves the in-flight marker. Recovery folds preparation-persisted residue into the snapshot when commit is busy.

The bound concerns these acquisitions. Existing commit completion, asynchronous/CLI rollback and other lifecycle paths retain their established behavior. The reviewer-added driver verifies both skipped-session-busy sites record no failed wake or deferral. Its exact subcases `held_at_the_gate` and `taken_between_the_gate_and_prepare` PASS in unit and integration logs.

## Criterion 3 evidence

- test_cmd_scope: full-suite
- test_exec_mode: remote-exec
- test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence/remote/logs
- test_counts: {"PASS": 176157, "FAIL": 0, "SKIP": 629} (result lines summed across jobs, not distinct tests)
- split_strict_test_counts: PASS=21761 FAIL=386 SKIP=156
- split_strict: PASS under the workflow's own ratchet/known-failure verdict. The strict raw FAIL lines are known baseline failures: 0 new failing tests, 0 failed shard ratchets and 0 package line-cap failures. Its baseline and known-failure files are unmodified. The main five-phase chain has 0 FAIL.
- heavy_mode: none (classifier verified before launch).
- waiver_ref: none
- failure_attribution: none; the strict lane is judged by its explicit workflow contract.
- farm_test_seconds: 15250.269; split-strict farm seconds: 1574.93.
- owned_topup: [] (all 27 owned tests already have PASS results).
- floor_topup: complete, 14/14 steps exited 0; remote slot released before the native floor.
- latency_leg: measured, clear probe, both budget tests PASS; max_load1=47.66, threshold=50, readings=6, over_threshold=0.
- delta_gate: shadow, full run, no narrowing.

Canonical launch: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-5wntgx4j.Jh9Efh --base 855bfe3943f192a978ced80163142fbc3f5c0012 --bead-json /var/tmp/gc-gate-ga-5wntgx4j.AxElot/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence, through gate-detached-run.sh, remote admission and isolated-test-run.sh --rbe. GATE_RUN_EXIT rc=0 state=complete; execution.json criterion3_valid=true. Source selection used the unmodified internal reviewed-builder record; PR #8506 was the publication destination.

The pinned bd is v1.5.0-rc.2 (441f485f2). Rootless podman socket preflight returned OK. The farm's five phases forced no cached test results and no local fallback; all 594 phase results and 30 split-strict results executed remotely, with 0 cache-credited results and 0 retries. The native floor is recorded separately.

Exact phase flags retained from the runner:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

Fresh fast lanes, before suite launch:

- Format: bazel test --config=remote-exec --noremote_local_fallback --test_output=errors //:go_format_test, rc=0; executed 1/1, PASS in 16.6s. This is the repository's pinned gofumpt/goimports gate.
- Policy: make lint with NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix', rc=0, 264.328s.
- Generated drift: make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback', followed by git diff --exit-code, both rc=0.
- Each lane ran in its own fresh view. An earlier native format attempt ended before a verdict; it supplies no PASS/FAIL evidence.
- Fast-lane proofs: /var/tmp/gc-gate-ga-5wntgx4j.AxElot/proof/format, /var/tmp/gc-gate-ga-5wntgx4j.AxElot/proof/policy, /var/tmp/gc-gate-ga-5wntgx4j.AxElot/proof/drift.
- Build proof: /var/tmp/gc-gate-ga-5wntgx4j.AxElot/proof/c6-build/result.json.

Native-floor load: load_threshold=15, load_waited_seconds=601, load_wait_timed_out=1, run_start_load=97.95, run_max_load=123.41, run_mean_load=114.19, run_readings=16. The bounded wait timed out under the documented ordinary-gate policy.

### Diff-owned results

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence/remote/logs logs=608 logs_with_results=534
test_counts: PASS=176157 FAIL=0 SKIP=629
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+62 more)
diff_tests_executed:
  TestAsyncStartFinalCommitStaleCleanup PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-abd97d2cb9b450225d57.log)
  TestCommitAsyncStart_StaleResultStopsUnattributedBeadScopedPoolRuntime PASS (integration-packages-18745ddf7d62465654f5.log, unit-cd6930bb0d0da8646500.log)
  TestExecutePlannedStarts_BusySessionHoldsNoSlotOrProbeWhileItWaitsAtTheGate PASS (integration-packages-509ef0a6cd81866833cc.log, unit-423c6a0da1986b90e9a7.log)
  TestExecutePlannedStarts_BusySessionLockSkipsAtTheGate PASS (integration-packages-e4245ddf6a37030111bc.log, unit-4d20b3d28497f844aa39.log)
  TestExecutePlannedStarts_BusySessionStartsOnTheNextPassAfterRelease PASS (integration-packages-821a75e4a503601af052.log, unit-2ef13e1b6898c5544764.log)
  TestExecutePlannedStarts_HolderReleasingWithinTheBoundStartsTheSessionInThePass PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-3d6d3036a2f5902472b5.log)
  TestExecutePlannedStarts_LockTakenBetweenGateAndPrepareIsASkippedStart PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-64014bc0bb3833bc198c.log)
  TestExecutePlannedStarts_LockTakenBetweenGateAndPrepareReleasesTheProbeAndKeepsTheMarker PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-27b23e708b477fce4dad.log)
  TestPoolSessionCreate_TeardownFailureHoldsTheSlot PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-baf91b347b5e19e9c902.log)
  TestReconcileSessionBeads_BusySessionLockDefersPendingCreateRollback PASS (integration-packages-074fc6c34a1fb2577127.log, unit-493754ea2d5b4d8858c8.log)
  TestReconcileSessionBeads_BusySessionLockOverAtomicCloseStoreLeavesRowAndWaitsUntouched PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-637c74c578a2b17fc654.log)
  TestRecoverRunningPendingCreate_BusySessionLockIsAnUnappliedRecovery PASS (integration-packages-75af79934639abaae69c.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestRollbackPendingCreateClearingClaimIsNoopOnAlreadyClosedBead PASS (integration-packages-074fc6c34a1fb2577127.log, unit-493754ea2d5b4d8858c8.log)
  TestRollbackPendingCreateClearingClaimKeepsSessionNameWhenCloseFails PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-3d6d3036a2f5902472b5.log)
  TestRollbackPendingCreateClearingClaimReturnsNilWhenTxFails PASS (integration-packages-75af79934639abaae69c.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestRollbackPendingCreateClearingClaimRunsRetiredCleanupWhenPostCloseFails PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-27b23e708b477fce4dad.log)
  TestRollbackPendingCreateClearingClaimUsesSingleTransactionForAllWrites PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-64014bc0bb3833bc198c.log)
  TestRollbackPendingCreateFallsBackToTheTxWhenTheCloseIsRefused PASS (integration-packages-bc482d2ae768251ad47f.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestRollbackPendingCreateIsNoopOnAlreadyClosedBead PASS (integration-packages-821a75e4a503601af052.log, unit-2ef13e1b6898c5544764.log)
  TestRollbackPendingCreateLeavesAReopenedRowItsName PASS (integration-packages-568812e4d525bdd1f974.log, unit-d9e667428f972d067bd3.log)
  TestRollbackPendingCreateRefusesAStaleObservationBeforeWriting PASS (integration-packages-cb110414c557c0928e82.log, unit-752a0bf25b15b465517a.log)
  TestRollbackPendingCreateRejectsStaleSnapshot PASS (integration-packages-074fc6c34a1fb2577127.log, unit-fd986cf5bab8709b8d45.log)
  TestRollbackPendingCreateReleasesTheNameOnlyAfterTheClose PASS (integration-packages-509ef0a6cd81866833cc.log, unit-423c6a0da1986b90e9a7.log)
  TestRollbackPendingCreateUnderRealConcurrentWritersNeverRestsClosedAwake PASS (integration-packages-18745ddf7d62465654f5.log, unit-abd97d2cb9b450225d57.log)
  TestRollbackPendingCreateUsesSingleTransactionForAllWrites PASS (integration-packages-e4245ddf6a37030111bc.log, unit-4d20b3d28497f844aa39.log)
  TestSettleStartRefusal_BusySessionLockDefersTheSeatRollback PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-1ab526405ace21879f85.log)
  TestStartCompletionRejectsRolledBackSnapshot PASS (integration-packages-75af79934639abaae69c.log, unit-752a0bf25b15b465517a.log)
GATE_TEST_EVIDENCE_RESULT ok: 27 diff-owned tests verified by name
```

The split-strict retained reader also verifies the same 27 owned tests by name. Its official verdict is preserved separately from its raw known-failure counts.

### Skip justification

The complete inventories retain names, printed reasons and log paths, including subtests and native-floor skips. Every recorded skip site is outside a changed hunk. The diff owns no skipped test. Forty other packages' integration-tagged test import closures contain none of the changed cmd/gc shared-helper package; the read-only go list command exited 0 (169 module directories). Their guards are unchanged platform/tool/opt-in/provider capability or fixture-shape checks.

For cmd/gc, the required measured base is 855bfe3943f192a978ced80163142fbc3f5c0012. Separate retained comparisons show 196/196 unit, 73/73 integration, 4/4 exec simulation and 196/196 split-strict skips pre-existing with the same full name and reason. The native-floor live-herdr skip is also pre-existing in a fresh local base run: BEP strategy=local, no cached result, comparison rc=0. Its opt-in guard remains off. These auxiliary named base runs do not replace or narrow the full-suite evidence.

SHARED-HUNKS: session_rollback_pending_create_atomic_test.go (4 hunks in rollbackVariants context-bearing callbacks); session_start_lock_wait_test.go (new test-local helper definitions); start_gate_classification_test.go (2 driver-table/registration hunks). They supply the new lock/rollback and classification tests, with no change to the untouched skip guards. Every cmd/gc skip is measured independently at the pinned base. HELPER-HUNKS in non-test files: none. Earlier unusable baseline setup/remote attempts are retained and not credited as host evidence.

## CI-required accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-5wntgx4j.Jh9Efh 855bfe3943f192a978ced80163142fbc3f5c0012 e7f7efc0a8e451f03e249ea89bf639b031dd69f1 origin; rc=0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs. `check` is an AGGREGATOR and takes no status.

| Leaf | Status | Command and evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; rc=0; /var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.ci-required/runner-policy.log |
| changes | LOCAL-PASS | Closure tool above, rc=0; /var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | Tool row: credential_provider and shared filters both no match. |
| pack-gate | NOT-TRIGGERED | Tool row: packs and shared filters both no match. |
| windows-lane | LOCAL-PASS | Exact job commands below; rc=0, detached fresh view + load gate + isolation; /var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.ci-required/proof/windows-lane/output.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Runner policy resolves to blacksmith-4vcpu-windows-2025. Own Windows build/import closure: no changed path reached; /var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.ci-required/windows-native-reach.json |

Exact cross-compile job (job/workflow env and defaults are empty; working directories preserved):

```bash
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
# tools/nogo:
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
# repository root:
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

Cross-compile load: threshold=15, waited_seconds=1801, wait_timed_out=1, run_start_load=53.72, run_max_load=77.60, run_mean_load=70.39, run_readings=16. The job's Go commands are the literal CI job, permitted by ga-f4hzfz5, and preserve workspace mode.

windows_reach: none (computed for windows-lane-test's own allowlists, explicit herdr test package and selector tool, GOOS=windows GOARCH=amd64 CGO_ENABLED=0; go list rc=0).

deferred_to_pr_ci: windows-lane-test (non-linux-runner)

not_covered: none

host_gaps: none

Merge requires CI / required green on the published head and the deferred native Windows job successful there. Gate PASS covers publication; MPR owns merge and its existing hold/blocked-on-deploy-gate label.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence/remote","gate_base":"855bfe3943f192a978ced80163142fbc3f5c0012","gate_head":"e7f7efc0a8e451f03e249ea89bf639b031dd69f1","admission":{"class":"remote","floor_gib":25.0,"free_gib":52.91777801513672,"waited_seconds":0.002,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"855bfe3943f192a978ced80163142fbc3f5c0012","head":"e7f7efc0a8e451f03e249ea89bf639b031dd69f1","merge":"4e6e68cd8cf94dcb45cab1ab42d29a076ba53fea","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"a3462f62d4cc934128521f0e6caee04397fd69a42f8db8f66e442c427ccdf9d9"},"test_exec_bep":{"unit":{"results":454,"remote_executed":454,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1574.93},"farm_test_seconds":15250.269,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":52.091,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=56.32 load5=75.47 load15=41.04 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=47.66 load5=72.98 load15=40.60 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=47.66 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 35.71 68.16 39.86 10/908 43271"],"window":{"readings":6,"max_load1":"47.66","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":44792}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":601,"wait_timed_out":1,"run_start_load":97.95,"run_max_load":123.41,"run_mean_load":114.19,"run_readings":16,"wait_first_load":98.66,"wait_max_load":103.48,"wait_mean_load":100.64,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":510,"environment-absence":103},"top_level_counts_by_reason_class":{"other":253,"environment-absence":56},"tests":{"elided_array":{"items":613,"bytes":223768}}},"test_cmd":{"elided_array":{"items":5,"bytes":2099}},"test_counts":{"PASS":176157,"FAIL":0,"SKIP":629},"diff_tests_executed":"diff_tests_executed:\n  TestAsyncStartFinalCommitStaleCleanup PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-abd97d2cb9b450225d57.log)\n  TestCommitAsyncStart_StaleResultStopsUnattributedBeadScopedPoolRuntime PASS (integration-packages-18745ddf7d62465654f5.log, unit-cd6930bb0d0da8646500.log)\n  TestExecutePlannedStarts_BusySessionHoldsNoSlotOrProbeWhileItWaitsAtTheGate PASS (integration-packages-509ef0a6cd81866833cc.log, unit-423c6a0da1986b90e9a7.log)\n  TestExecutePlannedStarts_BusySessionLockSkipsAtTheGate PASS (integration-packages-e4245ddf6a37030111bc.log, unit-4d20b3d28497f844aa39.log)\n  TestExecutePlannedStarts_BusySessionStartsOnTheNextPassAfterRelease PASS (integration-packages-821a75e4a503601af052.log, unit-2ef13e1b6898c5544764.log)\n  TestExecutePlannedStarts_HolderReleasingWithinTheBoundStartsTheSessionInThePass PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-3d6d3036a2f5902472b5.log)\n  TestExecutePlannedStarts_LockTakenBetweenGateAndPrepareIsASkippedStart PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-64014bc0bb3833bc198c.log)\n  TestExecutePlannedStarts_LockTakenBetweenGateAndPrepareReleasesTheProbeAndKeepsTheMarker PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-27b23e708b477fce4dad.log)\n  TestPoolSessionCreate_TeardownFailureHoldsTheSlot PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-baf91b347b5e19e9c902.log)\n  TestReconcileSessionBeads_BusySessionLockDefersPendingCreateRollback PASS (integration-packages-074fc6c34a1fb2577127.log, unit-493754ea2d5b4d8858c8.log)\n  TestReconcileSessionBeads_BusySessionLockOverAtomicCloseStoreLeavesRowAndWaitsUntouched PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-637c74c578a2b17fc654.log)\n  TestRecoverRunningPendingCreate_BusySessionLockIsAnUnappliedRecovery PASS (integration-packages-75af79934639abaae69c.log, unit-0e1499ad8e8a0a6b9d81.log)\n  TestRollbackPendingCreateClearingClaimIsNoopOnAlreadyClosedBead PASS (integration-packages-074fc6c34a1fb2577127.log, unit-493754ea2d5b4d8858c8.log)\n  TestRollbackPendingCreateClearingClaimKeepsSessionNameWhenCloseFails PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-3d6d3036a2f5902472b5.log)\n  TestRollbackPendingCreateClearingClaimReturnsNilWhenTxFails PASS (integration-packages-75af79934639abaae69c.log, unit-0e1499ad8e8a0a6b9d81.log)\n  TestRollbackPendingCreateClearingClaimRunsRetiredCleanupWhenPostCloseFails PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-27b23e708b477fce4dad.log)\n  TestRollbackPendingCreateClearingClaimUsesSingleTransactionForAllWrites PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-64014bc0bb3833bc198c.log)\n  TestRollbackPendingCreateFallsBackToTheTxWhenTheCloseIsRefused PASS (integration-packages-bc482d2ae768251ad47f.log, unit-1cc8c8ab55e59a9e03a9.log)\n  TestRollbackPendingCreateIsNoopOnAlreadyClosedBead PASS (integration-packages-821a75e4a503601af052.log, unit-2ef13e1b6898c5544764.log)\n  TestRollbackPendingCreateLeavesAReopenedRowItsName PASS (integration-packages-568812e4d525bdd1f974.log, unit-d9e667428f972d067bd3.log)\n  TestRollbackPendingCreateRefusesAStaleObservationBeforeWriting PASS (integration-packages-cb110414c557c0928e82.log, unit-752a0bf25b15b465517a.log)\n  TestRollbackPendingCreateRejectsStaleSnapshot PASS (integration-packages-074fc6c34a1fb2577127.log, unit-fd986cf5bab8709b8d45.log)\n  TestRollbackPendingCreateReleasesTheNameOnlyAfterTheClose PASS (integration-packages-509ef0a6cd81866833cc.log, unit-423c6a0da1986b90e9a7.log)\n  TestRollbackPendingCreateUnderRealConcurrentWritersNeverRestsClosedAwake PASS (integration-packages-18745ddf7d62465654f5.log, unit-abd97d2cb9b450225d57.log)\n  TestRollbackPendingCreateUsesSingleTransactionForAllWrites PASS (integration-packages-e4245ddf6a37030111bc.log, unit-4d20b3d28497f844aa39.log)\n  TestSettleStartRefusal_BusySessionLockDefersTheSeatRollback PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-1ab526405ace21879f85.log)\n  TestStartCompletionRejectsRolledBackSnapshot PASS (integration-packages-75af79934639abaae69c.log, unit-752a0bf25b15b465517a.log)\nGATE_TEST_EVIDENCE_RESULT ok: 27 diff-owned tests verified by name\n"}
```

## Retained proof

Full execution.json retained: 6237 lines; /var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence/execution.json; SHA256 74bd3f09224799662f7d689c184c959beb198e048ca6d38dd6eb692b2c7fd997.

Full main and native-floor skip inventory retained: 5498 lines; /var/tmp/gc-gate-ga-5wntgx4j.AxElot/skip-inventory-final.json; SHA256 9fa6deefe8b766d3947b4c1994e965db8365ffe114e309aeb4cbe8b5fbeb2b09.

Full split-strict skip inventory retained: 1594 lines; /var/tmp/gc-gate-ga-5wntgx4j.AxElot/skip-inventory-split-strict.json; SHA256 2b4456dab25cb7c6db39793c31206217406103e3d864babcd0a069e634281cb1.

Full skip-site proof retained: 318 lines; /var/tmp/gc-gate-ga-5wntgx4j.AxElot/skip-sites.txt; SHA256 0142f10f5c5edc855380de02854ea5a6c44540822a6414ddff43d6dd12b21251.

Full shared conformance and explicit skip proof retained: 5 lines; /var/tmp/gc-gate-ga-5wntgx4j.AxElot/skip-sites-conformance.txt; SHA256 face928c078619e800ed4301f0aa2653cc502013413c322c01b4783fa054597a.

Full test ownership explanation retained: 276 lines; /var/tmp/gc-gate-ga-5wntgx4j.AxElot/owned-explain.txt; SHA256 06222744bb46d4bdeea261d103152cac2ed3826fb4b9aa7b1f739c46dfe573d4.

Full non-cmd/gc import closure retained: 96 lines; /var/tmp/gc-gate-ga-5wntgx4j.AxElot/skip-dependency-closure.json; SHA256 b9fdf40717ede718de045c946e2fd2e3417edca5c109a4cb6c574be1fe1abaf2.

Full named base skip comparisons retained: 33 lines; /var/tmp/gc-gate-ga-5wntgx4j.AxElot/proof/base-skips/summary.json; SHA256 7cb99d151ec8ec115ea926685341861295be0eafdaec8d4d5f59782724010845.

Full retained test-log hashes retained: 638 lines; /var/tmp/gc-gate-ga-5wntgx4j.AxElot/test-log-manifest.sha256; SHA256 f2373083df5ecb1d6ec394be3cde33ca04fc32df3e87ba651bb6d70229deaee5.

Full split-strict official verdict retained: 4 lines; /var/tmp/gc-gate-ga-5wntgx4j.AxElot/proof/split-strict/split-strict-summary.md; SHA256 6a1ca0db4d00354db61ada4bae05ced735ae3d729d44b07e02f3ea88258fdf74.

Full CI-required accounting retained: 49 lines; /var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.ci-required/accounting.json; SHA256 26fc5a3242a91e3c2b2fc4888a2e98b39ee1fbfc5f2e25f7c8dc4a456677d02c.

publication_base_seen: origin/main@afadc0cd46beb5ef24b5bc790f2de8501ba9fad9 (later than the pinned gate base; final merge CI remains required).

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-5wntgx4j.c3-evidence/evidence
