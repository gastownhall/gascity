# Guarded orphan-molecule reaper and root lifecycle events

**Verdict:** **PASS**

bead: ga-99ut3vba
review: ga-4sasu0qk (closed PASS on this exact source; no carryover or reviewer-added-test escape)
source: 56520d3a77d8751ce8bb47e71d4bdc22a436bf92
canonical_merge: 87f58c91c42f95abb991beffee267c1850e88dd9
base: origin/main@a0bed95d03da007d331f3f7922113817cd5c200b
deploy_mode: remote
merge_state: clean (origin/main@a0bed95d03da007d331f3f7922113817cd5c200b; files: none)
gate_base_kind: current-tip
merge_validation: exact canonical merge built and tested; any later base/head change is settled and verified by MPR at merge time.
publication: fresh deploy/ga-99ut3vba-gate from the reviewed source, plus this record only; no rebase or force push.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — exact source resolves in Git and the fresh reviewer verdict names it. Original team investigator authorship is preserved; all committers match the configured fleet identity. |
| 2 | Acceptance | PASS — the guarded manual reaper publishes the existing root BeadClosed/MoleculeResolved pair through the shared autoclose helper, including session attribution. Dry-run/non-orphan paths emit nothing; all 12 owned tests and five existing controls have package-bound named PASS. D1 follows the replacement disposition below. |
| 3 | Tests and required CI accounting | PASS — complete fresh canonical chain, native floor, clear-probe latency lane, required split-strict workflow verdict, named test accounting and unchanged-skip comparisons. Every required CI leaf is accounted below; PASS authorizes PR-open only. |
| 4 | Open HIGH review findings | PASS — zero. The architect-required event emission is present. Accepted residuals and the unchanged new-command approval obligation are explicit below. |
| 5 | Clean publication branch | PASS — canonical tree is clean; publication guards require a clean isolated source branch and a single record-only commit. Unrelated role drafts are hash-preserved outside publication. |
| 6 | Merge/build | PASS — clean merge at the pinned base, all 1531 Bazel build/nogo targets passed. Remote executor configuration was independently verified before detached launch. |
| 7 | One feature theme | PASS — one guarded orphan-molecule maintenance command and its lifecycle events. Census, BUILD entries, regression tests and the preserved historical gate record belong to this feature. No unrelated ancestry or .claude path is accepted. |

## Publication disposition and accepted limits

Mayor decision ga-1839lm7o, verified mail gcg-35028993, replaces the earlier same-PR D1 instruction: publish a replacement for PR #6254 from this exact reviewed source after the full gate. The new PR body must say it replaces #6254 and includes the BeadClosed/MoleculeResolved events its architecture review required. The old branch/PR is untouched: no push, rebase, force push, comment or clear-hold. Mayor owns closing #6254 with the replacement link after receiving the new merge-request. The M3 new-command approval question transfers unchanged to the replacement and normal MPR/operator review. This gate grants no approval or waiver of that question. Actual PR/head/body, clearance and mail outcomes are recorded on the bead only after primary verification.

The command is hidden and manual, acts by default, and supports --dry-run. The existing parked-molecule autoclose guard remains. Architect ga-120iel and review ga-4sasu0qk accepted the unfenced predicate/close TOCTOU (a step touched after the predicate may still be closed, and a concurrent root close may produce an extra event pair), zero UpdatedAt treating a step as untouched, recorder-open discard fallback, and command-wiring/test-quality nits. No HIGH finding remains. This deploy gate performs no live fleet reap and claims no new live-cleanup evidence. The original source gate file is preserved as reviewed historical evidence; this record supersedes its stale counts. There is no post-merge acceptance criterion.

## Test command, scope and results

criterion3_evidence_commit: 561d264694ed0a3f7262704653ca14acdda29978
criterion3_start_utc: 2026-12-17T14:52:16.505771+00:00
test_cmd: official gate-criterion3.sh --repo /var/tmp/gc-merge-validate.qowj38n7 --base a0bed95d03da007d331f3f7922113817cd5c200b --bead-json /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/bead-c3.json --owned /var/tmp/gc-heavy-gate/runs/ga-99ut3vba.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-99ut3vba.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 167564 PASS, 0 FAIL, 630 SKIP (top-level per job, not unique tests)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-99ut3vba.c3/evidence/remote/logs
waiver_ref: none (no gascity waiver path)
failure_attribution: none
heavy_mode: none (computed before suite)
fresh_remote_reports: 594
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: None
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 47.78722381591797, "waited_seconds": 0.001}
farm_test_seconds: 15024.069
skip_inventory: 614 original ordinary-remote records; reason classes {"environment-absence": 103, "other": 511}; full inventory retained in the hashed canonical execution receipt and all-remote-skip-inventory.json; site/reach/BASE accounting is below.
owned_topup: []
floor_topup: complete=True; steps=14; all raw native logs retained byte-identically in remote/logs (floor-log-retention-map.json).
latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS; owned intersection empty; exact lane/probe evidence retained in execution.json.
ci_lane_run: n/a (no CI job, matrix, timeout or required-check-list change)
platform_lane_log: n/a (no Windows-tagged owned test)
delta_gate: {"applied": false, "base": "a0bed95d03da007d331f3f7922113817cd5c200b", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "56520d3a77d8751ce8bb47e71d4bdc22a436bf92", "merge": "87f58c91c42f95abb991beffee267c1850e88dd9", "mode": "shadow", "phases": {}, "plan_sha256": "8d530a9967576acd427f0fdc11676aaf995493100b545ccf5dee0b32512831ab", "prior": null, "reason": "not-gate-pr", "tests": {}}

The official five-phase chain enforces fresh remote results with --nocache_test_results and --noremote_local_fallback. Its independent BEP checks require remote strategy, no cached flags, attempt 1, timestamps inside the phase window and terminal results. Public target coverage is bazel test //..., acceptance, integration-packages and full integration with latency separated into its own measured phase. Build and policy cache hits are disclosed separately and are not credited as fresh criterion-3 results.

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-99ut3vba.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-99ut3vba.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-99ut3vba.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-99ut3vba.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-99ut3vba.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-99ut3vba.c3/evidence/remote/logs logs=608 logs_with_results=536
test_counts: PASS=167564 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed:
  TestCrnVbsr0_A_TargetCloseWithOpenStepsOrphans PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-912ab643330b35bd0b6b.log)
  TestCrnVbsr0_B_LastStepCloseSelfHealsRoot PASS (integration-packages-568812e4d525bdd1f974.log, unit-088cc38d26d094729229.log)
  TestCrnVbsr0_C_StepWithoutParentNeverReaps PASS (integration-packages-75f7330b9b673df65e4f.log, unit-cd6930bb0d0da8646500.log)
  TestReapOrphans_DryRunClosesNothing PASS (integration-packages-509ef0a6cd81866833cc.log, unit-f679cd2551fcc64525aa.log)
  TestReapOrphans_DryRunPublishesNoEvents PASS (integration-packages-bc482d2ae768251ad47f.log, unit-64014bc0bb3833bc198c.log)
  TestReapOrphans_NoTargetBeadIsNotReaped PASS (integration-packages-568812e4d525bdd1f974.log, unit-2bde55fab377f50b4739.log)
  TestReapOrphans_NonOrphanPublishesNoEvents PASS (integration-packages-18745ddf7d62465654f5.log, unit-493754ea2d5b4d8858c8.log)
  TestReapOrphans_OpenTargetIsNotReaped PASS (integration-packages-75f7330b9b673df65e4f.log, unit-4d20b3d28497f844aa39.log)
  TestReapOrphans_PublishesClosedAndResolvedEvents PASS (integration-packages-cb110414c557c0928e82.log, unit-2ef13e1b6898c5544764.log)
  TestReapOrphans_SplitStoresReadTargetsFromWorkStore PASS (integration-packages-9c8cd94da10f0dd04b00.log, unit-0e1499ad8e8a0a6b9d81.log)
  TestReapOrphans_TouchedOpenStepIsNotReaped PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-23e7d9fc763496dd8095.log)
  TestReapOrphans_ZeroProgressOrphanIsClosed PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-10cc7795c0ec199a5530.log)
GATE_TEST_EVIDENCE_RESULT ok: 12 diff-owned tests verified by name
```

Five existing compatibility controls also passed by name from their owning package logs; their exact names/results are retained in test-evidence-guards.txt and package-case-binding.json.

## Split-strict and unchanged skips

split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1529.006, "ok": true, "owed": true, "reason": "the change touches cmd/gc/BUILD.bazel", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
The split-strict workflow own verdict is PASS. Its raw known-baseline observations are not ordinary failures attributed away: every raw failure belongs to its package-bound shipped list, those list blobs are unchanged at base/canonical, and every owned command test has real PASS with no owned FAIL, SKIP or missing result. Raw tallies: {"FAIL": 385, "PASS": 21073, "SKIP": 155}.
skip_justification: 320 remote sites and 47 native-floor sites independently UNCHANGED. Full printed reasons, site output and test-binary transitive import closures are retained. Both shared-hunk entries (cmd/gc/crn_vbsr0_orphan_test.go: liveShape; cmd/gc/molecule_reap_orphans_test.go: orphanShape) are accounted by reach. Every skipped test in reach was compared at the pinned base with the same phase command/tags: 5 jobs, 503 matched pre-existing observations. No owned skip is attributed.

Shared-hunk mechanism: git reference search confines liveShape and orphanShape to the two new owned test files; there is no added package init or shared test state. The existing autoclose path calls the verbatim extracted event block after the same successful fenced close. Own test-binary closures prove other packages cannot reach cmd/gc. Reachable unchanged SKIPs are supported by the actual same-command BASE measurements, not an assumption that production code is unreachable. Printed per-site reasons remain in the retained inventories and comparison logs.

Comparison normalization notes, copied verbatim from the official comparator (raw logs unchanged):

```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a01)
```

## Fast checks, runtime setup and host load

policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks — PASS.
format_lane: pinned golangci-lint 2.14.0 make fmt-check — PASS.
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync then git diff --exit-code — PASS; this is the merged workflow own regeneration/drift command.
complexity_lane: zero-growth form (ii): base and canonical complexity-check both exit 2 with identical output; pinned COMPLEXITY_BASE_REF complexity-diff exits 0 and prints no threshold changes. No baseline edit, deleted live function or growth is hidden.
lane_isolation: each fast lane ran in its own fresh-tree-run view, through load-gate-run, isolated-test-run and gate-base.sh run; canonical scratch stayed clean.
runtime_setup: rootless Podman socket ping and rootless=true verified before suite; ICU74 check OK; pinned native Dolt/bd are provisioned by the official runner. Known-red precheck proceeded because check-routed-test-rows was green; no tracker closed or bypass used.
environment_scope: wrapper PASS-THROUGH warnings retained; no claim that the parent environment was scrubbed. Detached services apply their own environment allowlist.
city_reaper_build_precondition: live GC_REAPER_SESSION_PURGE_AGE=876000h independently checked before each build stage; no runtime binary/config deployment performed.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 9.15
run_max_load: 15.36
run_mean_load: 13.47
run_readings: 7
Full load summaries for every fast/BASE/CI job are retained in their raw logs; run and wait observations are distinct. The floor load above is the native suite window, not the remote farm load.

## Required CI jobs

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.qowj38n7 a0bed95d03da007d331f3f7922113817cd5c200b 56520d3a77d8751ce8bb47e71d4bdc22a436bf92 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.qowj38n7 a0bed95d03da007d331f3f7922113817cd5c200b 56520d3a77d8751ce8bb47e71d4bdc22a436bf92 fork; exit0; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ci-required-closure-output.txt
runner-policy | LOCAL-PASS | python3 .github/workflows/scripts/runner_policy.py [cwd=.]; all exit0; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ci-required-runner-policy-result.json
windows-lane | LOCAL-PASS | GOOS=windows go build ./... [cwd=.]; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/... [cwd=tools/nogo]; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; all exit0; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ci-required-windows-lane-result.json
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; reach none; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ci-required-windows-native-reach.json
windows_reach: credential-provider-windows=none; windows-lane-test=none
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

A merge requires CI / required green on the exact PR head and every triggered deferred job successful (skip only for a false own path filter). MPR owns watching and merging. Any changed head needs its own gate/clearance. This record neither merges nor clears an operator hold.

## Retained primary evidence

Full gate-context-snapshot.json retained: 69 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gate-context-snapshot.json; SHA256 a1966fd0d4380b22574213acbf7b57175cec0c57721a5082bb1ab9c0a2761d42.
Full bead-before-claim.json retained: 64 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/bead-before-claim.json; SHA256 ce21068730fc85efb4ab7246fc05d1d1cdcd7b75f3da02d43f7b7c399c4e7d39.
Full ga-4sasu0qk.json retained: 94 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ga-4sasu0qk.json; SHA256 6218c31b13b95a51597cdc61ee3f76389aaccfed494763070473ad561cdc9319.
Full ga-9r9006.json retained: 78 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ga-9r9006.json; SHA256 7e1d46390ae2e16e3655b6204716bf19b5fa241a9edcd2617c28f38fd25e524b.
Full ga-1839lm7o.json retained: 67 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ga-1839lm7o.json; SHA256 8ac1393a52348a79578468295f2380bb3d0e16a8a90f0b2b7df8a9c3a07e200c.
Full ga-120iel.json retained: 34 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ga-120iel.json; SHA256 cbdeea529a5d6f78cb89ff065cf91bdbcb92ce715a52ff86bd4cda0f25129a87.
Full ga-g5xpbl.json retained: 33 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ga-g5xpbl.json; SHA256 bb08c387429000a6b6c9a3c67f744749dd296da506ca1d1c4424b0d9414ddc0e.
Full ga-ax22jn.json retained: 38 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ga-ax22jn.json; SHA256 ee8fea24aac08073c3f2797b82c5d3f2fdc9330a72660d60b2893244eca5c4fe.
Full replacement-disposition-mail.txt retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/replacement-disposition-mail.txt; SHA256 c3eeb0d5dcc2a7a7f2c0f079f3d376aca0d1a041aafeef732ac24a02af6c31c5.
Full review-source-proof.json retained: 9 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/review-source-proof.json; SHA256 f43019a5352bd319cecc02762e0c105c868a979615ca77962e5b2a2ccb4547e4.
Full team-source-provenance.json retained: 141 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/team-source-provenance.json; SHA256 400a13140c708a6756c2c13bf65e107520009df756b648e722ef8e77ba5f0cb9.
Full acceptance-inspection.json retained: 71 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/acceptance-inspection.json; SHA256 a742d9056472f6d496410087d01f6a7601313fbf09f80f8d8eab3619e3445050.
Full pr-open-instruction-audit.json retained: 8 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/pr-open-instruction-audit.json; SHA256 563e6feab0e8b13ca80e73f3a5c4a43016b829bc0f47ac3b7eede8f154c0fb02.
Full public-scope-draft-proof.json retained: 20 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/public-scope-draft-proof.json; SHA256 168cc4e7e3ab8b18f601666ec11947b2f022ffc785cd889697aa8660ae84beb6.
Full pr-body.md retained: 22 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/pr-body.md; SHA256 0a6083f3aa9cec19698b7cb0b10c991c7f051b613a4114b31c5a635c6a4c00fc.
Full manifest-resolution.json retained: 11 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/manifest-resolution.json; SHA256 2441bedbd96d56fd41b41483ca42d9ec7788c9cb060040fe7cfb001ca8f7f013.
Full preflight-commit-pulls.json retained: 1 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/preflight-commit-pulls.json; SHA256 37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570.
Full owned.txt retained: 12 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/owned.txt; SHA256 4eff32615b9ab75cecb385135a36d4a04c3b3543d0474a9bdef82573474672b2.
Full owned-explain.txt retained: 34 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/owned-explain.txt; SHA256 e5f3468140153fcba27c87345696c8591578efebe8cb600a6abf0986a851ad9c.
Full guard-tests.txt retained: 5 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/guard-tests.txt; SHA256 ea71e4a31297eb3be06eb623934a1e4c18e14438b8580219b32afc220071ceb6.
Full package-case-binding.json retained: 1038 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/package-case-binding.json; SHA256 a6f50ef7667ac19f2fe39124cfa62417c57071528ad6b49fa161bf0174a5c11c.
Full test-evidence-canonical.txt retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/test-evidence-canonical.txt; SHA256 140676f60552626678ff5ae7d5be3fe961f38881307a613b922ba8b8c64bfba3.
Full test-evidence-guards.txt retained: 11 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/test-evidence-guards.txt; SHA256 e4f80285439d0fffcdf1c0e68c97baf5bbe46375e980f096f809ba361809a88d.
Full canonical-command-ledger.json retained: 27 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/canonical-command-ledger.json; SHA256 a9c4fdf4e6f9d03fa16e69b44ca44cbd5c3b70d6e660f1dc82042132140094b0.
Full lane-case-counts.json retained: 42 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/lane-case-counts.json; SHA256 0b799bed250cc0fa19246f24ef6531daa94607698a7dd2f930221bbb0788c356.
Full all-retained-raw-log-manifest.json retained: 3192 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/all-retained-raw-log-manifest.json; SHA256 ed5a4bf452da97968d0190fafbb372bda42b5a13832a963ef67349ab2bde538e.
Full floor-log-retention-map.json retained: 86 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/floor-log-retention-map.json; SHA256 0d6249625166d3df94be73f8ddbf99cea46d333ac7047cf97822064981cfcc96.
Full latency-owned-intersection.json retained: 11 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/latency-owned-intersection.json; SHA256 8cf4efca37ab805cf812e9df5531449a55cfbf0bba3e263044c5767661c611ac.
Full skip-audit-summary.json retained: 114 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/skip-audit-summary.json; SHA256 d9e8f19c9bcaa71e4ae3cf82638c3cdd6652eb86e4749a37a61c17280e034dcb.
Full skip-sites-merged.txt retained: 320 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/skip-sites-merged.txt; SHA256 11b76ee4a93e4f977bb1aac0577c1c0e5acbd1aeaedf42e08b6d06a27f031fc9.
Full floor-skip-sites-merged.txt retained: 47 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full base-skip-results.json retained: 142 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-results.json; SHA256 5a0929abfddd2acdc682b454ba34037e2e480691b30f24c53ca7d6802172d5c3.
Full base-skip-plan-final.json retained: 510 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-plan-final.json; SHA256 3f335fe8fd3f9a67e3a5011a0c579f61245399b2420d3cff6a8ce28dec3b4b94.
Full comparison-normalization-note.txt retained: 1 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/comparison-normalization-note.txt; SHA256 c65f965540c19d00cc3b9316c89f9e72b276236eacd688f3e51722b2bafd964c.
Full c6-output.txt retained: 169 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/c6-output.txt; SHA256 30641b4c59ebda5088baa14c4911cade4633f3ddc3071086c7b7e87b4656c300.
Full c6-prelaunch-classification.json retained: 22 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/c6-prelaunch-classification.json; SHA256 84b75d71ac63bac1ef4c7a11c093124106fe3415f96be20f0cd116e32afdd0a4.
Full fast-format.log retained: 13 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/fast-format.log; SHA256 530f46703416f3b44fb792a43b7e90e323ccb65d51612c9a468b9de01933c2e0.
Full fast-policy.log retained: 114 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/fast-policy.log; SHA256 fd653b022d146584efbdd4203772818e6b56e8e3d7a5bf869e412182bb8bb6d3.
Full fast-drift.log retained: 59 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/fast-drift.log; SHA256 ae3844a1ba1d5aa508dbe2806817be437d3d620616767950896f77f0619c9fe1.
Full fast-complexity.log retained: 15 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/fast-complexity.log; SHA256 fa4166c5674f8e0b10aaebc734d0cc6c6ed5393474337b217ce83c9015d4958b.
Full fast-runtime.log retained: 21 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/fast-runtime.log; SHA256 a7b311bf06f77e7e45681f96c0f05edaed9014b1e91bfb053673a6ff88155f48.
Full complexity-results.json retained: 19 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/complexity-results.json; SHA256 e472761f3c7c3ae115a1e0d93b399f9d9f73d4be8d9807fbed4b9b0c17472b21.
Full complexity-base.log retained: 296 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/complexity-base.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-merge.log retained: 296 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/complexity-merge.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-diff.log retained: 2 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/complexity-diff.log; SHA256 dc6834eb93a63dc1c7e4c5f0aa72fd8984ab23b4400bb96d56a86598161c2afc.
Full known-red-precheck.json retained: 21 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/known-red-precheck.json; SHA256 b60b811dc9c063e54c5075f4c5af54e0067c7ec12dbf2198ef565308b62b883a.
Full heavy-classify.txt retained: 2 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/heavy-classify.txt; SHA256 63e4b5b931f4148fd9fae82ac652db05ecaf72baeb0b019a88deabed6225ef75.
Full deploy-test-mode.txt retained: 1 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/deploy-test-mode.txt; SHA256 d390373c289bd56b396da563cbd849c64e8551b0c31d9d7740eec5ff403f4464.
Full ancestry-scope-receipt.json retained: 12 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ancestry-scope-receipt.json; SHA256 248d1ab35d8c290cafcac3b2f427bb0a8b6a42f92b4434472f8e1573a8bac480.
Full ci-required-accounting-retained.json retained: 127 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ci-required-accounting-retained.json; SHA256 37601305d79459b8b9961c202ef004d13550d15f0ec404b3385961d13d516f23.
Full ci-required-closure.json retained: 14 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ci-required-closure.json; SHA256 9f400967e35afdfc5b6560eb95536974ffa95bc69678f6b2b6a09314dbadf867.
Full ci-required-credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ci-required-credential-windows-reach.json; SHA256 82bd0641cd7d16fafc102af6d0768a1e8385aef49e324a36315622e18e15099c.
Full ci-required-windows-native-reach.json retained: 203 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ci-required-windows-native-reach.json; SHA256 17667df6ca69416261bcc3a22894e40cacc5420a104984514fd06c79d38cffa2.
Full ci-required-retained-manifest.json retained: 140 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/ci-required-retained-manifest.json; SHA256 b96ac9ca7e7a76892974f262e9f0f97dc24f62875e4878f6ee5388bc03aef065.
Full strict-baseline-accounting.json retained: 45 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/strict-baseline-accounting.json; SHA256 4b49a7e78883b488b8bbd280ee615c0cbf79ea53605000b2f5ad3396338d96c7.
Full split-strict-evidence.json retained: 16 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/split-strict-evidence.json; SHA256 31892c5d619b9ecc983208a5270bfb8f8ea3ac4737e642c327cdec884c20d818.
Full all-remote-skip-inventory.json retained: 7310 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/all-remote-skip-inventory.json; SHA256 17d8093775c15bbece0ba1cc79a8f792c0153d4f6e7684ad34b66f78175c9b6e.
Full floor-skip-reasons.json retained: 520 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/floor-skip-reasons.json; SHA256 0f7af505ca94665cd8252240b69d4560b95a42e4355ed245a5b4b0b93d50f1e7.
Full skip-reach.json retained: 70 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/skip-reach.json; SHA256 e9b16d67722626add104fbde1a99ad0f7f7e73026d4f84c27c53bb5a70497c91.
Full skip-adjacent-site-recoveries.json retained: 1 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/skip-adjacent-site-recoveries.json; SHA256 37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570.
Full shared-helper-reference-proof.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/shared-helper-reference-proof.json; SHA256 883a3ef6c6a1a317e37b851ee43639f8339a05cca02898a21fa80f74752bffd4.
Full base-skip-job-0.log retained: 959 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-job-0.log; SHA256 3cf95aff7d79763c4e1def7e6e5c4ba686e7131dd2de32325f14bbb6e0f4aa58.
Full base-skip-job-1.log retained: 1076 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-job-1.log; SHA256 27fc276934904fedb02455f39b65879689c68547b3f07636a5e41ca0a165c3b5.
Full base-skip-job-2.log retained: 2116 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-job-2.log; SHA256 680a2dc841c96cec66c69fcc33fd1ab39b76f085e39c1ff40807cb959d6c76ca.
Full base-skip-job-3.log retained: 1462 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-job-3.log; SHA256 a1024975ea0185c69ac3339e57e1fd06b1fb8ff75c163da4f91313ed278adc0a.
Full base-skip-job-4.log retained: 500 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-job-4.log; SHA256 d7f502a2f82dfb7fb6bcb6fcf124c9a9c812d55dbf28f95188bafe946000e09b.
Full base-skip-job-0-compare.txt retained: 75 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-job-0-compare.txt; SHA256 b3b4a20b74e9aee0884b94751f8cb1b349a78140a3dce3498fb9f21a80b76082.
Full base-skip-job-1-compare.txt retained: 196 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-job-1-compare.txt; SHA256 9312142ddfdc5a369f55216477bde7b41435ff65a159a52ddf7ec5b8756b1789.
Full base-skip-job-2-compare.txt retained: 5 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-job-2-compare.txt; SHA256 3d397bc7e44176c97685a79878ecce7dc48835491c501d5224a928a976b0b973.
Full base-skip-job-3-compare.txt retained: 196 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-job-3-compare.txt; SHA256 56196ce8c34069e991955c2e74af0723cacfb7099d61e000600307adfff896f8.
Full base-skip-job-4-compare.txt retained: 37 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/base-skip-job-4-compare.txt; SHA256 20718ca174b4326e6dd20863f0f9837d3b040471accf063729bc34d9f9935a52.
Full bound-guards-cmd-gc-receipt.json retained: 528 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/bound-guards-cmd-gc-receipt.json; SHA256 4d1ccf874a5bb0203e3cab28ac32bc726d3dcc767a14af9b0721826f9b838663.
Full bound-owned-cmd-gc-receipt.json retained: 528 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/bound-owned-cmd-gc-receipt.json; SHA256 4cc010cf117cbc30a8b6eaf494d6e9d56fb9e729bb03fb18f5105bd5b29b27ad.
Full gc-build-reaper-precondition-before-base-skip-job-a.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-base-skip-job-a.json; SHA256 224e91c6626ae82d212f3fc139451a960564e98c0e0ba0f067d7bedfa698c8d5.
Full gc-build-reaper-precondition-before-base-skip-job-b.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-base-skip-job-b.json; SHA256 6a64c14fa2ec845a6bc66ee0faac8555718e30105c0353e695d5ed8f6cf52529.
Full gc-build-reaper-precondition-before-base-skip-job-c.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-base-skip-job-c.json; SHA256 3f43699fb65bcb465642ae12d6ff641e6b431f9e7a302b53af5e857b02145df1.
Full gc-build-reaper-precondition-before-base-skip-job-d.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-base-skip-job-d.json; SHA256 9666636f1443a49954d7ce2450b4f281714591e2b88e0f715919b3b5488e03ca.
Full gc-build-reaper-precondition-before-base-skip-job-e.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-base-skip-job-e.json; SHA256 ba77feb4793c6b325f98e300bfd1eeb7353cbe670cb21fb1658a64d7fb03859b.
Full gc-build-reaper-precondition-before-ci-runner-policy.json retained: 17 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-ci-runner-policy.json; SHA256 01392bfa8d64b3a7532dabf59eb745a1f2718b3f0296af6366d5e2229034c6ab.
Full gc-build-reaper-precondition-before-ci-windows-lane.json retained: 17 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-ci-windows-lane.json; SHA256 62cc317194b42ccd6c50db455bc53e08ac99b6e258ab99feefa9728eed571e49.
Full gc-build-reaper-precondition-before-complexity-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-complexity-lane.json; SHA256 e285e4c4af36425ee67d0660fd17f8eeb2e0e3c1db02d3f2ad47d8be4d55b031.
Full gc-build-reaper-precondition-before-criterion-six.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-criterion-six.json; SHA256 a08deb6ea2f6e21afc0b4d7f04f5b8da4607c979e79f7002ea7ff640fe1e0f68.
Full gc-build-reaper-precondition-before-criterion-three.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-criterion-three.json; SHA256 ef7788e6d8d852c95b70278823eb5fa92ed542fa2699c9f304635c5ba61ebe9b.
Full gc-build-reaper-precondition-before-drift-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-drift-lane.json; SHA256 b7751ed3d13ca13cfb0797bf1f39118bd8bad821f0904f18982185088729dd63.
Full gc-build-reaper-precondition-before-format-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-format-lane.json; SHA256 5ac9139cc54793ade25f3d23ec724b43ebf0e9bfd663800cfa1e10639c7e28ef.
Full gc-build-reaper-precondition-before-policy-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-policy-lane.json; SHA256 2485470024467f4bb5121cc234bcff86606e2dc6c386cab4d549644826da0a01.
Full gc-build-reaper-precondition-before-publish.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-publish.json; SHA256 853dc23c24002b693f4a2628469dceb8a3f16dec4bcb5b111907358f8821479c.
Full gc-build-reaper-precondition-before-runtime-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-99ut3vba-qkmrkcx7/gc-build-reaper-precondition-before-runtime-lane.json; SHA256 a42bff7879df5415d8754cb6250aee075cc057a5ec155c8fd99272273d6a405f.
Full Canonical execution receipt retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-99ut3vba.c3/evidence/execution.json; SHA256 7791465b9da885e82c4d66bb52209b32668fd581aeebaf192bb4463704bdf594.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-99ut3vba.c3/evidence
