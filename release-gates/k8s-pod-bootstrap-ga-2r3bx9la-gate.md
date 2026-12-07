# Kubernetes pod ledger bootstrap release gate

**Verdict:** **PASS**

Deploy bead: `ga-2r3bx9la`; implementation lineage: `ga-61pa5gih.3`, `ga-43w9deew`, `ga-7cavhu1b`. Reviewed source and pinned merge inputs are listed below. The deploy branch carries the reviewed source plus this record; the disposable merged tree is the test subject.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | `ga-95qvmocj` reviewed the recorded source with verdict pass, zero blockers/majors. Earlier lineage review `ga-dx1mmx6b` covers the underlying bootstrap changes. No review carryover or reviewer-added-test exception. |
| 2 | PASS | Effective managed-local/external bootstrap and canonical identity tests pass; required init failures reject startup and clean the partial pod; prebaked regressions pass. Owned real-kind AC4 closes the same city-ledger bead from `workers/probe` without the database workaround. Complexity has zero growth against the pin. Details below. |
| 3 | PASS | Canonical full-scope five-phase remote suite, complete native floor and required-job accounting below; all 16 owned tests pass by name. Native Windows execution remains deferred to PR CI. |
| 4 | PASS | No unresolved HIGH findings. The external-rig scope-root robustness follow-up `ga-2awgarin` is explicitly minor and nonblocking in the review. |
| 5 | PASS | Reviewed input and merge scratch are clean; only this gate record is added to the reviewed source for publication. |
| 6 | PASS | Clean raw merge onto the pinned main tip; detached complete Bazel build/nogo returned rc=0. No rebase, resolution, or source mutation. |
| 7 | PASS | Eight source commits, six files, all under `internal/runtime/k8s`: one pod city/ledger bootstrap repair with its tests and BUILD registration. Ancestry citation guard accepts the confirmed implementation lineage; no internal-document contamination. |

## Acceptance evidence

AC1–3: managed-local endpoint remapping and explicit external targets are exercised through effective init commands and pod environment. City metadata supplies canonical database/project identity; a rig store cannot replace the city identity. Invalid ports, absent identity/prefix and required init failures reject startup. Canonical source metadata and remote-stage guards are preserved. Named tests appear in the independent suite evidence below.

AC4 and the round-3 exit contract: the owned kind harness removed only `pod-init-no-database`, uses a deterministic worker in `/workspace/workers/probe`, and requires a successful ledger read after claiming before it closes work. Smoke bead `ci-nvu` was claimed and closed in 31 seconds within the 300-second limit. Host and in-pod receipts match id, title, status, creation/close times and close reason; the pod receipt includes the linked gated commit. No original missing-prefix/metadata error occurs. Saved pod launch command, conditional probe source and receipts are the proof; container stdout is empty because the script runs in tmux. Owned cluster, registry, processes and ports were removed and verified.

Unrelated harness workarounds remain: `pullalways`, `br-in-context`, `docker-only-make`, `apply-order`, `mcp-mail-nonnumeric-user`, `split-brain`, `env-leak`, `example-city`, `split-remote-stage`, and `identity-mismatch`, documented in `owned-harness.patch`. The matching database/project env workaround is absent from the actual agent config. This verifies the supported host-orchestrated single-store path; in-cluster orchestration, split storage, external-rig scope hardening and credential/trust repairs retain their separate scopes.

AC5: prebaked staging remains bypassed and metadata repair can proceed without a prefix. The full package has no skipped test. Existing stage-record guards remain covered.

Complexity: rule (ii); both pinned base and merge have 273 baseline violations, no row worsens, and the pinned diff prints only `improved: 29 k8s (*Provider).Start ... (base 30)`. No new/regressed/deleted row and no baseline edit. Raw base/merge/diff output and `complexity-verified.json` are retained in the run root.

policy_lane: PASS format via pinned lint tool; PASS policy/nogo via `gate-base.sh run -- run-pinned-lint.sh -- make lint`; drift_lane: PASS generated BUILD drift via `make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec` then `git diff --exit-code`. Each ran in its own fresh view and exited 0 before the suite. `policy_attribution: none`; `ci_lane_run: n/a (no CI-config change)`.

## Pinned inputs

bead: ga-2r3bx9la

deploy_sha: 939051b0278c259189e2cb2cd39f22c7513d38b5

gate_base_sha: aa76ef5838d3edbe77dbfd2bc88f378b56f119e4

gate_base_kind: current-tip

merge_head: 6a6dc4fe36e82794e25908c55701962029477349

merge_tree: 58f9a47d1df7e1ed6d6a4e5cc540e57ce1c2bbd6

deploy_mode: remote

merge_state: clean (origin/main@aa76ef5838d3edbe77dbfd2bc88f378b56f119e4)

merge_validation: clean raw merge tested; merge authority rechecks current mergeability and required checks at merge time.

run_root: /var/tmp/gc-gate-ga-2r3bx9la-89t1mwdz

heavy_mode: none; no listed heavy package is owned or reached.

## Independent test evidence

test_cmd: gate-criterion3.sh --repo <merge_scratch> --base aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 --bead-json <run_root>/c3-bead.json --owned <run_root>/owned.tsv --run-dir /var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence (rc=0). The unit phase ran make check, including its shell guards; the remaining phases ran the canonical acceptance, integration-packages, integration-full and isolated latency targets. All phase command flags follow.

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

test_cmd_scope: full-suite

test_exec_mode: remote-exec (555 fresh remote results, no cached/retried result or local fallback)

test_counts: 159879 PASS, 0 FAIL, 618 SKIP (top-level result events summed per job; subtests excluded).

test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence/remote/logs (571 retained logs; non-Go policy targets and compile/self-test legs may have no Go test result lines).

diff_owned_evidence: /var/tmp/gc-gate-ga-2r3bx9la-89t1mwdz/owned.explain.txt

```text
diff_tests_executed:
  TestInitCityInPodKeepsUnstagedWorkDirInTemplate PASS (unit-2251cceadd8aa1870022.log)
  TestInitCityInPodRemovesPartialCopyAfterUploadFailure PASS (unit-2251cceadd8aa1870022.log)
  TestInitCityInPodSkipsDolt PASS (unit-2251cceadd8aa1870022.log)
  TestInitCityInPodSkipsSuccessfullyStagedNestedWorkDir PASS (unit-2251cceadd8aa1870022.log)
  TestPrebakedBeadsPatchNeedsNoPrefix PASS (unit-2251cceadd8aa1870022.log)
  TestProjectedPodStoreRootFollowsTheSessionsBeadsScope PASS (unit-2251cceadd8aa1870022.log)
  TestStagedBootstrapHasUsableLedgerInput PASS (unit-2251cceadd8aa1870022.log)
  TestStagedCityInitCarriesTheCitysIdentity PASS (unit-2251cceadd8aa1870022.log)
  TestStagedCityInitClearsTheTargetWithoutCanonicalIdentity PASS (unit-2251cceadd8aa1870022.log)
  TestStagedStartChecksProjectIDBeforeThePod PASS (unit-2251cceadd8aa1870022.log)
  TestStagedStartFailsOnCityBootstrapError PASS (unit-2251cceadd8aa1870022.log)
  TestStagedStartRejectsCanonicalMetadataWithoutDatabase PASS (unit-2251cceadd8aa1870022.log)
  TestStagedStartRejectsUnusableLedgerInput PASS (unit-2251cceadd8aa1870022.log)
  TestStagedStartRepairsTheCitysLedgerForABelowCityWorker PASS (unit-2251cceadd8aa1870022.log)
  TestStartFailsWhenPodBeadsInitFails PASS (unit-2251cceadd8aa1870022.log)
  TestStartSkipsStagingWhenPrebaked PASS (unit-2251cceadd8aa1870022.log)
GATE_TEST_EVIDENCE_RESULT ok: 16 diff-owned tests verified by name
```

skip_justification: no k8s test skips; the untouched tests elsewhere contain explicit capability/fixture/opt-in/platform exclusions. Every farm environment-absence skip package received its native floor top-up; non-owned residual skips remain inventoried. All skip sites are unchanged with no changed shared test helper in reach; no diff-owned SKIP or FAIL is excused.

not_owned_skip_evidence: /var/tmp/gc-gate-ga-2r3bx9la-89t1mwdz/skip-proof.json (676 farm/native rows, 331 unique unchanged sites, reasons and shared-helper reach recorded per row; no base comparison required).

waiver_ref: none; failure_attribution: none; owned_topup: none.

floor_topup: complete, 16/16 steps rc=0, including beadstest, environment-absence packages, Darwin compile and both runner self-tests. Load: {"read_errors": 0, "run_max_load": 30.11, "run_mean_load": 27.52, "run_readings": 8, "run_start_load": 31.42, "threshold": 15, "wait_first_load": 30.97, "wait_max_load": 50.84, "wait_mean_load": 41.15, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 600}. Remote slot released before the floor.

AC4 LOAD_GATE_SUMMARY threshold=15 waited_seconds=1111 wait_timed_out=0 run_start_load=14.59 run_max_load=28.09 run_mean_load=20.90 run_readings=7 wait_first_load=57.49 wait_max_load=59.17 wait_mean_load=32.23 wait_readings=38 read_errors=0

test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.3.4 bin=/home/jaword/.local/bd-versions/v1.3.4/bd reports='bd version 1.3.4 (7ef2fd05e: HEAD@7ef2fd05eb0c)' ref_check=match:7ef2fd05e origin=preexisting pin_source=/var/tmp/gc-merge-validate.ga-2r3bx9la.8jz4tfvl/deps.env displaces='bd version 1.3.2 (9b65b9e19)'

```text
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```

## Required CI job accounting

ci_required_closure: python3 packs/actual/deployer/scripts/ci_required_triggers.py <merge_scratch> aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 939051b0278c259189e2cb2cd39f22c7513d38b5 fork; workflow blob fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612; 6 LEAF jobs need a status. `check` is an aggregator and has no separate status. Runner-policy resolves runner_windows to blacksmith-4vcpu-windows-2025.

ci_required_accounting:

| Job | Status | Command/result/evidence |
|---|---|---|
| changes | LOCAL-PASS | Closure command above rc=0; /var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.ci-required/closure.stdout |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<account>/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; rc=0; /var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.ci-required/runner-policy.out |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | Exact four job run steps: Windows allowlist build, test compile, nogo analyzers/test compile, entire Darwin build/test compile; rc=0. All job commands retained at /var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.ci-required/windows-lane.sh; fresh-tree/load-gate/isolation receipts at /var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.ci-required/windows-lane-result.stdout |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows job; own test.txt package/test-binary closure computed under GOOS=windows GOARCH=amd64; no changed non-test input reaches it. /var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.ci-required/native-windows-reach.json |

windows_reach: none (Windows native job own closure; credential-provider job is NOT-TRIGGERED).

deferred_to_pr_ci: windows-lane-test (non-linux-runner)

not_covered: none

host_gaps: none

CI LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=64.95 run_max_load=86.38 run_mean_load=79.07 run_readings=9 wait_first_load=23.33 wait_max_load=64.95 wait_mean_load=25.46 wait_readings=61 read_errors=0

This gate authorizes PR opening. Merge requires green CI / required on the exact PR head and successful deferred Windows execution. MPR checks those results and current mergeability.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence/remote","gate_base":"aa76ef5838d3edbe77dbfd2bc88f378b56f119e4","gate_head":"939051b0278c259189e2cb2cd39f22c7513d38b5","admission":{"class":"remote","floor_gib":25.0,"free_gib":47.786094665527344,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"aa76ef5838d3edbe77dbfd2bc88f378b56f119e4","head":"939051b0278c259189e2cb2cd39f22c7513d38b5","merge":"6a6dc4fe36e82794e25908c55701962029477349","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"ae2080c8c3cf144b32ba3ea9d07a839a51922c3a3ddc2761a047bf2827d48d61"},"test_exec_bep":{"unit":{"results":427,"remote_executed":427,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":15,"remote_executed":15,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":14008.678,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":136.223,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=89.29 load5=100.65 load15=59.07 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=40s load1=45.84 load5=88.05 load15=56.58 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=11 max_load1=45.84 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.25 79.88 55.00 24/1090 55825"],"window":{"readings":11,"max_load1":"45.84","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":31.42,"run_max_load":30.11,"run_mean_load":27.52,"run_readings":8,"wait_first_load":30.97,"wait_max_load":50.84,"wait_mean_load":41.15,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216203}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":159879,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestInitCityInPodKeepsUnstagedWorkDirInTemplate PASS (unit-2251cceadd8aa1870022.log)\n  TestInitCityInPodRemovesPartialCopyAfterUploadFailure PASS (unit-2251cceadd8aa1870022.log)\n  TestInitCityInPodSkipsDolt PASS (unit-2251cceadd8aa1870022.log)\n  TestInitCityInPodSkipsSuccessfullyStagedNestedWorkDir PASS (unit-2251cceadd8aa1870022.log)\n  TestPrebakedBeadsPatchNeedsNoPrefix PASS (unit-2251cceadd8aa1870022.log)\n  TestProjectedPodStoreRootFollowsTheSessionsBeadsScope PASS (unit-2251cceadd8aa1870022.log)\n  TestStagedBootstrapHasUsableLedgerInput PASS (unit-2251cceadd8aa1870022.log)\n  TestStagedCityInitCarriesTheCitysIdentity PASS (unit-2251cceadd8aa1870022.log)\n  TestStagedCityInitClearsTheTargetWithoutCanonicalIdentity PASS (unit-2251cceadd8aa1870022.log)\n  TestStagedStartChecksProjectIDBeforeThePod PASS (unit-2251cceadd8aa1870022.log)\n  TestStagedStartFailsOnCityBootstrapError PASS (unit-2251cceadd8aa1870022.log)\n  TestStagedStartRejectsCanonicalMetadataWithoutDatabase PASS (unit-2251cceadd8aa1870022.log)\n  TestStagedStartRejectsUnusableLedgerInput PASS (unit-2251cceadd8aa1870022.log)\n  TestStagedStartRepairsTheCitysLedgerForABelowCityWorker PASS (unit-2251cceadd8aa1870022.log)\n  TestStartFailsWhenPodBeadsInitFails PASS (unit-2251cceadd8aa1870022.log)\n  TestStartSkipsStagingWhenPrebaked PASS (unit-2251cceadd8aa1870022.log)\nGATE_TEST_EVIDENCE_RESULT ok: 16 diff-owned tests verified by name\n"}
```

Full execution retained: 6084 lines; /var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence/execution.json; SHA256 24462a10a16d26d94a89a8ae83c77d99b44a9a45e8212d3847efb628235759e5.

Full farm skip inventory retained: 4834 lines; /var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence/remote/skip-inventory.json; SHA256 ba97601aabd3d426cfd276f194e527368a8d7960d6064be7cd8e2a7363c84f60.

Full skip-site proofs retained: 11740 lines; /var/tmp/gc-gate-ga-2r3bx9la-89t1mwdz/skip-proof.json; SHA256 e01f52cbedf1679c437c6317fcf577f59998c21bbcf00fcf3c8b914f38ed44e4.

Full native floor retained: 1074 lines; /var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence/remote/floor-topup.json; SHA256 b57ea80f310b58db1c0c2a87d0a6f22a860e50094f42826b37713a17a00ab176.

Full AC4 evidence retained: 13 lines; /var/tmp/gc-gate-ga-2r3bx9la-89t1mwdz/ac4-verified.json; SHA256 c57edba10f174f1967eeccbdc826dce657c1dd17bd11c529bb681aa5ef4ed6e4.

Full harness adaptations retained: 187 lines; /var/tmp/gc-gate-ga-2r3bx9la-89t1mwdz/owned-harness.patch; SHA256 5d969cef945ccb1e7f0465fab14c552970a98b9aa4bd0450822e2591eb9f0ae0.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-2r3bx9la.c3/evidence
