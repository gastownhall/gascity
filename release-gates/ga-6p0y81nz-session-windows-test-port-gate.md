# Release gate: session Windows test portability

**Verdict:** **PASS**

Bead: ga-6p0y81nz. Build: ga-2qjbms9z. Review: ga-6t0c8qeu. Evaluated UTC: 2026-12-13T01:05:51.725469+00:00.
DEPLOY_MODE: remote. BASE_REF: origin/main. PUSH_REMOTE: fork.
gate_head: a3973dcc78ccd57efdd2cf086cda6d12e22eaf1a. gate_base: 6ef35bae4953b4247561154f6198bc00d23d54f3.
canonical_merge: 104cadefa481d62e1db6b6967d1a7f7e46bbee2e. canonical_tree: 1db0da943e7d52b403ac76260918524551b70a8b.
merge_state: clean (origin/main@6ef35bae4953b4247561154f6198bc00d23d54f3); conflict_files: none.
gate_base_kind: current-tip. merge_validation: clean merged tree built with full Bazel/nogo and tested independently; MPR owns exact-head CI verification and merging.
Publication: isolated deploy/ga-6p0y81nz-gate cut mechanically at the exact reviewed source; one receipt-only commit follows. Builder branch is provenance only. No rebase or force-push.
Preflight: no associated own PR at the reviewed SHA; normal new-PR flow. Evaluation order: preflight,6,1,2,3(fast lane first),4,5,7.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-6t0c8qeu records PASS at exact resolved a3973dcc78ccd57efdd2cf086cda6d12e22eaf1a; no carryover or reviewer-added commit needed. |
| 2 | Acceptance criteria met | PASS | Ruled test-side port, historical native RED and final pair independently verified; all37 architect-listed names accounted; fresh Linux parity and38 owned names pass. Complete PR constraint/ported-site ledger prepared and audited. Details below. |
| 3 | Tests and required lanes pass | PASS | Full-suite valid remote execution: 166733 PASS/0 FAIL/627 SKIP;591 fresh primary results,30 strict shards,14 native-floor commands; all6 CI leaves accounted. |
| 4 | No unresolved HIGH findings | PASS | No blocker/major/HIGH finding in the full review. Minor ACP comment/PowerShell quote hygiene follow-up ga-8mp2xru4 remains outside this port. |
| 5 | Final source tree clean | PASS | Canonical validation tree clean after all lanes; isolated publish branch at exact source checked clean. Eleven earlier role receipts hash-preserved outside checkout; only this gate record may be committed. Publish guards re-check the final receipt commit and clean tree. |
| 6 | Merge state and build recorded | PASS | Clean canonical merge against pinned base; isolated bazel build --config=remote-exec --noremote_local_fallback //... exit0,1531 targets,29029 actions,58.783s. Scratch hooks disabled. |
| 7 | Single feature theme | PASS | Three reviewed commits,23 changed session test/BUILD paths,541 insertions/253 deletions. All cite confirmed build ga-2qjbms9z; no production,dependency,CI,owner-edit or independent-feature change. |

Acceptance and deferred PR ledger:

- Field census: all six package-path sites use plain path import (disk reads retain filepath), shadowing variable renamed importPath, missing function reports Fatalf instead of panicking. Source inspection and fresh TestSessionFieldScannerWriteShapes PASS.
- Fixtures: native temporary work directories, matching Codex cwd strings, independent UTF-16 Claude slug spelling and escaped JSON. The three negative no-fallback subtests PASS by name in both native historical runs and the fresh Linux suite; fixtures remain reachable.
- ACP: the test wrapper hides only process scanning; Windows agent uses the test executable, Unix retains the Python conversation. The production live process-table scan guard is unchanged. Orphan events/terminatingFake model platform rescans; Windows refusing branch retains a bounded-log assertion.
- Lease cleanup: releases registered after their TempDir and on the correct subtest t; no assertion weakened. TestCommitResults uses a distinct counter value rather than a coarse clock.
- Fresh Linux control at pinned base and canonical merge: identical3320 PASS-name sets, no name lost/added, three unchanged platform SKIPs. The original3272-name review baseline predates tests added to main; the independent current-base comparison preserves the same invariant. Static top-level inventory also equal on Linux1395/1395 and Darwin1387/1387.
- Eight Unix-only tests remain named with individual reasons in the prepared PR text: legacy descriptor-pinned snapshot; two chmod failure injections; three ACP permission/queue cases requiring POSIX fixtures and unavailable live scan; two executable shell-pack cases. Paired orphan behavior, all ported site groups and native production/graduation gaps are also named. No new t.Skip is introduced by the port.
- PR body: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/pr-body.md; SHA256 ad87d4a79a8bf68b32e6b4b54aa49e5790a2a1a561259e89f7aef969b3b464c7. The deferred description is prepared and audited before publication; PR creation must verify its stored body matches this exact file before closing or routing the gate.

Historical native measurement (acceptance evidence, not a fresh native graduation PASS or a waiver):

- RED: own scratch PR9689, run46724090837, job142917414851, headb2c3a16df1241f17032071eaf326382c671c7686, artifactwindows-lane-test-b2c3a16df1241f17032071eaf326382c671c7686-1, log SHA256 18629e6fa392943f4e89823dbd58fee8b72e0b8637598d93e1bb2be3aaadbe43; cgo=0,148s; session165 PASS/21 FAIL then nil dereference at fields_universe_test.go:820,186 top-level tests reached. Artifact independently downloaded and hash/job-verified in this run.
- Final pair attempt1: own scratch PR9707, run46801645167, job143189442980, head1fe968143e82940283a7309474912cb5116d9e69, artifactwindows-lane-test-1fe968143e82940283a7309474912cb5116d9e69-1, log SHA256 2427e3d73474ee2de205a02c0bab62361b190b16b15e1946ae3affb582cd9939; cgo=0,no panic,198s; 1452 PASS/5 FAIL/7 SKIP.
- Final pair attempt2: own scratch PR9707, run46801645167, job143197631361, head1fe968143e82940283a7309474912cb5116d9e69, artifactwindows-lane-test-1fe968143e82940283a7309474912cb5116d9e69-2, log SHA256 3f9746a4e6fabc4a377655d265a866d23a5df0e9dd14ca8334fdf9b5ed1272cb; cgo=0,no panic,148s; 1453 PASS/4 FAIL/7 SKIP.

All23 reviewed path blobs equal the final scratch's. Each run accounts all37 architect-listed names:30 PASS,four documented Windows runtime-lease production FAILs (ga-7ymq56qk),three Unix constraints. Attempt1 also exposes the nudge-ordering defect ga-0bv0le84; unchanged test passes in attempt2. The P4 process-group test passes twice, so its contingent timeout edit is not made. These production gaps block graduation ga-3rddqbj8; the native measurement is not represented as green. Among38 DOT-owned names, each native run has28 PASS,two documented lease FAILs,eight explicit Unix absences,no owned or descendant SKIP. Their fresh Linux unit AND integration-package results are all PASS.

Criterion 3 evidence:

- test_cmd: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/launch-c3.sh, official gate-criterion3.sh from canonical merge, detached service; whole command exit0. Documented Bazel unit/policy,acceptance,integration-packages,full integration and separate latency phases; no guessed or narrowed suite.
- test_cmd_scope: full-suite. test_exec_mode: remote-exec. test_counts: PASS=166733 FAIL=0 SKIP=627 (top-level events over605 kept main/floor logs; repeated jobs count separately).
- diff_tests_executed:38/38 PASS by name in both unit and integration-packages; no owned SKIP/FAIL/MISSING. Official gate-test-evidence.py re-read the retained logs. Named results below.
- test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/c3/evidence/remote/logs. Raw logs,XML,BEP,artifact digests and execution records retained. test_exec_bep:451 unit+25 acceptance+97 integration-packages+17 integration-full+1 latency=591; all remote,attempt1,window_ok=true; every phase cached_remotely=0,cached_locally=0,other_strategy=0,retried=0. Build cache separately permitted. farm_test_seconds: 14928.656.
- split_strict: required,30 fresh remote shards,two targets; workflow's own verdict exit0,ratchet PASS,new-failure check PASS,zero missing reports. Separate raw lane counts: {"PASS":21054,"FAIL":385,"SKIP":155}. Those385 existing baseline failures are judged by the documented ratchet, not attributed away and not added to the primary suite count. No waiver.
- heavy_mode: none. Delta shadow selected full,reason=not-gate-pr; no narrowing. failure_attribution: none. waiver_ref: none.
- skip_inventory: official classes {"other":511,"environment-absence":101}; full data execution.json#skip_inventory. owned_topup: [] (all owned names already executed). floor_topup: complete,true14/14 exit0; remote admission released before host floor.
- latency_leg: complete,true; one attempt,probe clear; TestGcBdLatencyBudget PASS and TestGcSeatHookLatencyBudget PASS. Neither was measured in the main full-integration leg. Raw probe,command and verdict retained.
- admission: {"class":"remote","floor_gib":25.0,"free_gib":57.02421951293945,"waited_seconds":0.001,"cap":2}. rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}. fallback_reason: none. ICU74 check OK; existing rootless Podman API healthy; no testcontainer image pin occurs in this tree's test sources; local Dolt/test bd1.4.0 pinned by deps.env. Isolation wrapper reports PASS-THROUGH for gascity; fresh views provide tree isolation and BEP proves remote execution.
- policy_lane: fast lane FIRST, all exit0: four shell guards (release-dist-ignore,routed-test-rows,split-topology-rows,residency-boundary), make lint with remote nogo flags; pinned golangci2.14 make fmt-check and Bazel go_format_test; make bazel-sync then git diff --exit-code. Each writes its own fresh view; gate-base.sh pins the diff knobs.
- drift_lane: make bazel-sync and git diff --exit-code PASS before suite launch. complexity: zero-growth rule(ii),base and merge raw checks both red against the pre-existing baseline; no worse row,complexity-diff against pinned base has no threshold changes. Baseline file untouched. Raw snapshots and computed proof retained.
- ci_lane_run: n/a (no CI-config diff). platform_lane_log: n/a (no Windows-only-tagged owned test). Historical native logs above are acceptance measurements, not substitutes for a current tagged test's result.

Native-floor load (remote phases owe no host-load wait):

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 8.85
run_max_load: 17.95
run_mean_load: 12.54
run_readings: 7

Skip account:883 result events including subtests and the strict lane;319 source sites all UNCHANGED,line_in_hunk=no;0 unresolved,reasonless or owned SKIPs. All191 distinct printed reasons were read: platform/capability limits,explicit process/simulation/manual lanes,environment prerequisites and existing characterization/refusal cases. Environment-absence top-ups ran in all14 planned commands; remaining unrelated SKIPs are inventoried rather than silently called covered. Six compiler/import-closure contexts cover all41 skip-bearing package roots. The17 changed shared/helper files compile only into internal/session's test binary, never any other skipped test binary. The three session platform SKIPs independently match pinned-base reasons under BOTH default and integration settings; shared hunks are thereby measured, not dismissed by file suffix. No other shared/helper hunk reaches a skipped test. Full reasons,sites and compiler inputs are retained.

SHARED-HUNKS files explicitly checked: internal/session/acp_permission_unix_test.go, internal/session/decided_test.go, internal/session/fields_universe_test.go, internal/session/held_transcript_test.go, internal/session/manager_test.go, internal/session/orphan_auto_test.go, internal/session/submit_pi_restore_unix_test.go, internal/session/submit_test.go, internal/session/submit_turn_fence_test.go, internal/session/transcript_acp_compose_test.go, internal/session/transcript_acp_compose_unix_test.go, internal/session/transcript_acp_compose_windows_test.go, internal/session/transcript_acp_test.go, internal/session/transcript_claude_layout_test.go, internal/session/transcript_lookup_test.go, internal/session/transcript_meta_legacy_test.go, internal/session/transcript_meta_legacy_unix_test.go.

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.BHaA43 6ef35bae4953b4247561154f6198bc00d23d54f3 a3973dcc78ccd57efdd2cf086cda6d12e22eaf1a fork; exit0; merged ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293;6 LEAF jobs need a status. Derived only after the whole criterion-3 command completed.

ci_required_accounting:

| Job | Status | Command / evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Literal runner_policy.py, EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/runner-policy.outputs; exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/ci-runner-output.txt |
| changes | LOCAL-PASS | ci_required_triggers.py from canonical merge; exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/ci-required-closure.txt |
| windows-lane | LOCAL-PASS | All four literal Windows/nogo/macOS build and test-compilation steps; exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/ci-windows-lane.sh; /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/ci-windows-output.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; actual native-job closure97 directories,17 changed Windows test inputs plus BUILD reached; Windows session go vet default/integration both exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/windows-native-reach.json; /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/ci-native-vet-output.txt |
| pack-gate | NOT-TRIGGERED | tool row: NOT-TRIGGERED if: needs.changes.outputs.packs == 'true'; packs filter no match |
| credential-provider-windows | NOT-TRIGGERED | tool row: NOT-TRIGGERED if: needs.changes.outputs.credential_provider == 'true'; credential_provider filter no match |

windows_reach: native-job closure97 directories;17 changed Windows-compiled test inputs plus internal/session/BUILD.bazel reached;five changed Unix files excluded. Supplementary GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/session and -tags=integration both exit0. The job remains native Windows execution,not a Linux runtime PASS.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none. HOST GAPS: none.
Merge only when CI / required is green on the exact PR head and the deferred native Windows job succeeds (or its own path filter is false). Gate PASS authorizes PR creation only. Mayor routes to MPR; deployer never merges and does not watch PR CI after handoff.

CI Linux jobs ran serially,with fresh-tree-run.sh outermost,load-gate-run.sh,isolated-test-run.sh and literal script,all detached as systemd services. The additional Windows vet ran after the cross-compile job. Load and terminal command records are retained for each.

Owned test results (both unit and integration-packages):

- TestACPCaptureComposesWithTranscriptDiscovery: PASS; no skipped or failed descendant.
- TestACPLiveOnlyNudgeRefusedWhilePermissionPending: PASS; no skipped or failed descendant.
- TestACPPermissionRoundTripThroughManager: PASS; no skipped or failed descendant.
- TestACPSubmitWaitingForIdleRefusedWhenPermissionArrives: PASS; no skipped or failed descendant.
- TestCommitResults: PASS; no skipped or failed descendant.
- TestExitedAfterStartOnAnExecPackWithNoScreen: PASS; no skipped or failed descendant.
- TestKillExistingOrphansSummarizesScanError: PASS; no skipped or failed descendant.
- TestKillExistingOrphansThroughAutoTerminatesOnlyUntrackedSameCityRoots: PASS; no skipped or failed descendant.
- TestKillFallsBackToTheFlock: PASS; no skipped or failed descendant.
- TestLeasedClosesRefuseALostLease: PASS; no skipped or failed descendant.
- TestLeasedWritesRefuseALostLease: PASS; no skipped or failed descendant.
- TestPersistedTranscriptMetaSnapshotReadsLegacySessionsDB: PASS; no skipped or failed descendant.
- TestPiRestoreKeepsHeartbeatHold: PASS; no skipped or failed descendant.
- TestResolveHeldTranscriptPath: PASS; no skipped or failed descendant.
- TestResolveHeldTranscriptPathUsesTheProvidersKeyedLookup: PASS; no skipped or failed descendant.
- TestResolveKeyedTranscriptPathCodexUsesExactSessionKey: PASS; no skipped or failed descendant.
- TestResolveKeyedTranscriptPathDoesNotFallBack: PASS; no skipped or failed descendant.
- TestResolveKeyedTranscriptPathUsesGenericKeyedDiscovery: PASS; no skipped or failed descendant.
- TestResolveKeyedTranscriptPathsResolvesCodexPageByExactSessionKey: PASS; no skipped or failed descendant.
- TestResolveKeyedTranscriptPathsUsesFallbackProvider: PASS; no skipped or failed descendant.
- TestResumeInjectsSSHKeepalive: PASS; no skipped or failed descendant.
- TestRuntimeLeaseAbandon: PASS; no skipped or failed descendant.
- TestRuntimeLeaseExcludesSharersAndKeepsTheEpoch: PASS; no skipped or failed descendant.
- TestRuntimeLeaseReadsPastTheCache: PASS; no skipped or failed descendant.
- TestSessionFieldScannerWriteShapes: PASS; no skipped or failed descendant.
- TestStaleKeyResumeOnAnExecPackWithNoScreenStartsFresh: PASS; no skipped or failed descendant.
- TestStartRuntimeOnlyTerminatesRootsTheProviderDoesNotClaim: PASS; no skipped or failed descendant.
- TestSubmitInterruptNowRestoresPiSessionWhenTranscriptResetFails: PASS; no skipped or failed descendant.
- TestTranscriptPathAllowsClosedSession: PASS; no skipped or failed descendant.
- TestTranscriptPathClassifiedDistinguishesAbsentFromAmbiguous: PASS; no skipped or failed descendant.
- TestTranscriptPathClaudeLayoutNeverReadsCodexTree: PASS; no skipped or failed descendant.
- TestTranscriptPathClosedSessionSkipsAmbiguousHistoricalWorkDirFallback: PASS; no skipped or failed descendant.
- TestTranscriptPathCodexSessionKeyBeatsAmbiguousWorkDirFallback: PASS; no skipped or failed descendant.
- TestTranscriptPathPrefersSessionKey: PASS; no skipped or failed descendant.
- TestTranscriptPathSameWorkDirDifferentProvidersUsesProviderSpecificFallback: PASS; no skipped or failed descendant.
- TestTranscriptPathSkipsAmbiguousWorkDirFallback: PASS; no skipped or failed descendant.
- TestTranscriptPathWaitsForKnownClaudeKey: PASS; no skipped or failed descendant.
- TestTranscriptPathWithholdsWorkDirFallbackWhileStartHasNoKey: PASS; no skipped or failed descendant.

Exact original full-suite phase commands:

~~~json
["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"]
~~~

CI closure (verbatim):

~~~text
diff 6ef35bae4953b4247561154f6198bc00d23d54f3...a3973dcc78ccd57efdd2cf086cda6d12e22eaf1a: 25 changed files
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
~~~

Full execution: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/c3/evidence/execution.json; SHA256 f33f5659e2f8b5e8a32d76adabb83ca88739cf062236eefc02c11ff238af5e47.

Named results: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/kept-test-evidence.txt; SHA256 5a2da961ebd675fb8fadfa1f6927037d6f311c5d2523146ad73bcdbc6c87f6fe.

Skip site/reason inventory: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/skip-audit.json; SHA256 e65d0eca05a74df68bd3f7bfd87dd508c5b7c33ba3082b7f6beaed8d10952fe3.

Skip-site ownership: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/skip-all-sites.txt; SHA256 1f1a71a2f7dd7c0a0724fd7703799e574d4c55dc93bc7d0484ec347078379db2.

Shared-helper compiler closure: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/skip-helper-inputs.json; SHA256 82066aea3bcd3cbd75f48ff84a201e7543dc5b524d9a66666833a0b09baff44f.

Fresh unit base/parity: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/session-pass-parity.json; SHA256 0b992db3f046512e9b71a375e61c8804b399f759b7807f4296a6338d338ed4c2.

Fresh integration base reasons: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/session-integration-base-proof.json; SHA256 39a25c2c67bded141ced7b3a1837f97ec9dd2eab3e639c3f7805fe8a0ab77b51.

Native RED: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/native-history/red-verified.json; SHA256 19d437c86ae20f4ad758c7300e091fc856b39541c8544fe46ffba311ed361a5f.

Native pair/blob proof: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/native-history/verified.json; SHA256 894c606cf78534be7e690320fa8c724e8ce05dd245fc5324b847eebb9ff14ad2.

Native37-name contract: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/native-history/acceptance-by-name.json; SHA256 58c9de6efd305303f476ccffc9efc70c2a1c24292fd34a317eddd1268bc4f25a.

Native negative cases: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/native-history/negative-by-name.json; SHA256 79914681678783447f9ff5e69efd76680e7063efcd0de17e1293fb5ad2a952e1.

CI accounting: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/ci-accounting.json; SHA256 d9c87dd1ca2d70553344739c11a0a99a6f718d6df147b8ff347b018f16a46844.

Windows input reach: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/windows-native-reach.json; SHA256 e40dbc93a6885abc456ff9bf0ba5b8916b378e255a1dd351bc5b2d76bda598a2.

Prepared PR body: /home/jaword/projects/gc-management/.gc/artifacts/ga-6p0y81nz-gate.gkx45361/pr-body.md; SHA256 ad87d4a79a8bf68b32e6b4b54aa49e5790a2a1a561259e89f7aef969b3b464c7.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-6p0y81nz.c3/evidence
