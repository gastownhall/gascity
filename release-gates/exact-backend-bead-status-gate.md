# Exact backend bead status release gate

**Verdict:** **PASS**

Bead: ga-2ra8yu8m. Evaluated 2026-12-09T19:07:00+00:00. Deployment mode: remote; base branch: main; push remote: fork.
Reviewed source: `9db5fbff83b4d89131b08336cf2eed85e56ecf61`. Source tree: `b2873492144cedf0a57839f67b10e5b552556246`. The publish branch is mechanically derived as `deploy/ga-2ra8yu8m-gate`; `carry/pr-4904` is provenance only.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | MPR run 20261207T170021Z for our PR9868 records fix-merge, held_for_deploy_gate, fix_pending=false, exact fix_commit equal to the reviewed source. Fresh live carry proof below accepts the six uncited commits by proof. |
| 2 | Acceptance criteria met | PASS | Exact backend status is preserved as optional status_detail in store reads, ready/HTTP projections and generated clients; explicit transitions clear it and infrastructure migration strips it. Compatibility scheduling Status is unchanged. All ten diff-owned tests passed by name, including the two migration cases. |
| 3 | Tests pass | PASS | Full canonical local Bazel chain, native floor, split-strict and measured latency completed. Raw runner exit80 is retained; exactly one unchanged failure is attributed under all four clauses below. Required skip comparisons and all Linux CI-required jobs passed; native Windows jobs are explicitly deferred. No waiver. |
| 4 | No unresolved HIGH findings | PASS | Zero unresolved HIGH findings at the reviewed fix head. The status-detail-only cache notification follow-up remains separate as ga-d2jqlvdd. |
| 5 | Final branch clean | PASS | Source checkout was clean. This gate record is the only addition; publication requires the normal pre-commit hook and a clean status after committing the record, before any push. |
| 6 | Merge/build state | PASS | Generated dashboard assets conflict against origin/main at 5964b09f18ec0b9237048099ade0fc967b4d5940. The unchanged source builds and vets on its own base a25d8c98632870ab0b1e64f5ce109b98ff2c9e39; Bazel build //... rc0, 1527 targets, 145.461s, including nogo. Conflict resolution and merged-result validation belong to the merge authority. |
| 7 | Single feature theme | PASS | One additive bead-status projection across store adapters, CLI/HTTP wire and generated artifacts; no independent behavior or internal-doc contamination. |

## Source and merge proof

```text
assert_deploy_ancestry_scope: ACCEPTED BY PROOF — PR #9868 of gastownhall/gascity head 9db5fbff83b4: 6 commit(s) accepted by proof, not by citation (bead ga-2ra8yu8m names (mpr-verdict:pr-9868); MPR run 20261207T170021Z approved this head; GitHub: PR open, by quad341, at this head, all 7 commits listed)
gate_base_sha: a25d8c98632870ab0b1e64f5ce109b98ff2c9e39
gate_base_kind: own-base
gate_base: a25d8c98632870ab0b1e64f5ce109b98ff2c9e39
gate_head: 9db5fbff83b4d89131b08336cf2eed85e56ecf61
merge_state: conflicts
merge_against: origin/main@5964b09f18ec0b9237048099ade0fc967b4d5940
merge_scratch_head: 5af600a6f2128be3ef806bb96152286e5d49094f
merge_validation: own-base build/nogo PASS; merged-result validation deferred to merge time
```

Pre-flight: PR9868 was OPEN, authored by quad341, at the exact reviewed source; no merge or real external contributor engagement was observed. The fresh proof is retained in `/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/publish-ancestry.stderr`. `docs/PROJECT_MANIFEST.md` is absent; TESTING.md and Makefile supply the canonical commands. The previous ancestry-only FAIL is preserved in the bead's archive and contributes no test evidence to this run.

## Test execution

```text
test_exec_mode: local
test_cmd_scope: full-suite
test_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-local-bazel-run.py --leg-dir /var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/criterion3/evidence/local --owned /var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/criterion3/diff-owned.txt --split-strict-plan /var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/criterion3/evidence/split-strict-plan.json
selection_reason: not-own-author:pr-commit-author-not-ours
runner_exit: 80
criterion3_valid: false (raw receipt unchanged)
criterion3_valid_if_attributed: true
waiver_ref: none
test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.3.4 bin=/home/jaword/.local/bd-versions/v1.3.4/bd reports='bd version 1.3.4 (7ef2fd05e: HEAD@7ef2fd05eb0c)' ref_check=match:7ef2fd05e origin=preexisting pin_source=/var/tmp/gc-merge-validate.xDTnBg/deps.env displaces='bd version 1.3.2 (9b65b9e19)'
platform_lane_log: n/a (no Windows-tagged diff-owned test)
external_lane: n/a (no external-lane keys)
delta_gate: none
heavy_mode: none
```

The runner executed make -k check/Bazel unit (main and tokenrender legs), acceptance, integration-packages and integration-full using fork-cache transport, config=ci, uncached local actions and verbose retained results. Core execution audit: 563 declared/started results, 562 successful, one named failure, zero holes. Integration-packages:87/87 PASS; integration-full:17/17 PASS; acceptance:24/25 PASS with the one attributed failure. Every phase's BEP and raw output is retained. This local execution does not qualify for skipping the normal pre-push suite.

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/criterion3/evidence/local/logs logs=578 logs_with_results=507
test_counts: PASS=163792 FAIL=1 SKIP=610
  (top-level result lines, column 0, summed over the 578 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-00d2def21899eb67d1d3.log unit-019ea2cdfa4024c85adf.log unit-0465dba8ce6f19c6e688.log unit-0a67932b49e7cad35c13.log unit-16c78079980932d6579c.log unit-16e996640e6e211216f1.log unit-199778b4a207dcd391d2.log unit-19de977cb928681df265.log unit-232a8989dedebad0f9bd.log (+59 more)
failed: TestProxiedSuspensionIsQuiescenceSuspendedRig (acceptance-2dea4351b666e6d9eabe.log)
diff_tests_executed:
  TestInfraMigrationRowStripsStatusDetail PASS (integration-packages-8ec596431641bce8d7cb.log, unit-de5f1255d7b06e883785.log)
  TestReadyRowMarshalsUnderBdWireTags PASS (integration-packages-bc1698f16d00f21f8975.log, unit-2661cd8c23e10130f626.log)
  TestReadyWireFieldSetIsPinnedToTheHTTPBeadShape PASS (integration-packages-90594b804e14d46fac95.log, unit-4fdc3932de24fa67d7be.log)
  TestBeadFromGenRoundTripsEveryBeadJSONField PASS (integration-packages-6b1b44be6472158c6503.log, unit-5aa4195c8c3f823721e5.log)
  TestBeadsFromGenList_Valid PASS (integration-packages-f661eb789f2cd7dea1b0.log, unit-f969eefd08bd0ca15826.log)
  TestBdStoreStatusMapping PASS (integration-packages-6f3aa0dda0dc94a1d973.log, unit-a8370ad49836590ee98a.log)
  TestDoltliteReadStorePreservesExactStatusDetail PASS (unit-28a9f43a8629130454bb.log)
  TestMergeCacheEventPatchStatusDetail PASS (integration-packages-e08400aacccc1207f710.log, unit-9ad70be3bebc0e3d2b67.log)
  TestNativeDoltStoreMapsUpstreamStatusesToGasCityContract PASS (integration-packages-d7801e72f71a1b743531.log, unit-66f4b99cada8b0d076f0.log)
  TestSetBeadStatusClearsSourceStatus PASS (integration-packages-87d512276f4a18fb3ce6.log, unit-fa8a4a1fb9aed4b2f054.log)
GATE_TEST_EVIDENCE_RESULT ok: 10 diff-owned tests verified by name
```

Policy/lint fast lane ran before runtime setup and the suite: whole-tree Bazel build/nogo, make fmt-check with pinned golangci-lint2.14.0, and make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary all rc0. An independent fresh view ran BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync then git diff --exit-code, rc0. Logs: `/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/fast-policy-output.txt`, `/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/drift-output.txt`. An unnecessary initial drift load wait was stopped before any command ran; it is not evidence. Fresh-tree records exclude ignored build outputs. The gascity isolation wrapper reports pass-through; Bazel actions are sandboxed and Go-native floor commands use the runner's scrubbed environment.

ICU74 check: OK, all three SONAME/hash records retained in `/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/icu74.txt`. Test bd: v1.3.4, reports `bd version 1.3.4 (7ef2fd05e: HEAD@7ef2fd05eb0c)`, ref_check=match:7ef2fd05e; the fleet binary was not changed. Complete literal wrapper lines remain in criterion3/units/gate.w1.stderr.log.

split_strict: PASS, required=true, 30 shards across two targets; judge from frozen base, hashes in criterion3/evidence/local/split-strict/result.json. Native floor:14/14 steps rc0, complete=true. Owned top-ups:none needed. Dedicated latency:both registry tests PASS on attempt1 under clear probe, threshold50, eight readings, max_load1=8.37, over_threshold=0; no whole-suite latency verdict was credited.

```text
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1592 wait_timed_out=0 run_start_load=14.18 run_max_load=141.10 run_mean_load=64.19 run_readings=111 wait_first_load=30.27 wait_max_load=108.49 wait_mean_load=53.27 wait_readings=55 read_errors=0 prewait_s=1592
LOAD_GATE_SUMMARY threshold=15 waited_seconds=420 wait_timed_out=0 run_start_load=14.99 run_max_load=16.41 run_mean_load=15.31 run_readings=12 wait_first_load=17.52 wait_max_load=23.99 wait_mean_load=19.56 wait_readings=15 read_errors=0
LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=0 run_start_load=14.73 run_max_load=15.78 run_mean_load=15.34 run_readings=2 wait_first_load=16.67 wait_max_load=16.67 wait_mean_load=15.68 wait_readings=3 read_errors=0
```

Admission required 40GiB and cleared at51.758747GiB after the recorded1592s prewait. Native floor additionally waited601s at threshold15 and timed out under the documented soft bound, then all fourteen steps completed. Its start load17.10/max16.97/mean16.06 is retained in floor-topup.stdout. The failure attribution below relies on cross-PR evidence, not an inference from load.

## Failure attribution and skips

failure_attribution: TestProxiedSuspensionIsQuiescenceSuspendedRig -> ga-6j1sjvpm | clause3: b CROSS-PR. The current failure is unchanged test/acceptance/beads_proxied_suspension_quiescence_test.go:277, no touched function or shared hunk. The OPEN tracker predates this run (2026-11-17). Independently fetched attempt1 job147271926321 on our unrelated PR9898 fails at the same site with the same post-drain provider dolt-stop chain. Comparison head1a89de3ba3320708dae992f59dc4b6be2eef0d0b resolves; its six changed paths agree between GitHub and git and have zero overlap with this source's76 paths. No acceptance package, census, BUILD or added test file changed. First occurrence on this deploy; no failed test rerun. Tracker sighting is read back at `/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/quiescence-tracker-sighting.json`; all four clauses, log hashes and primary CI URL are in `/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/quiescence-final-attribution.json`. The missing historical artifact and a later green rerun are not credited. This is attribution, not a waiver.

Primary comparison: https://github.com/gastownhall/gascity/actions/runs/48005868429/job/147271926321 . Current failed log SHA256:fa8ebca8746733bd4e82381fa841fbcb48795b44b804ce0c0cd64a4845816648. Comparison raw log SHA256:61075508103d017a601d5a4024245ef4ad65945059f460dcd0800aad162d6380.

skip_justification: all668 skip observations (594 suite inventory plus74 native floor) are retained with printed reasons, sites, reach and disposition. All309 distinct sites are unchanged. Non-owned skips are environment/platform opt-ins, synthetic capability/profile cases, subprocess helpers and explicit existing fixture exclusions; they are not claimed as exercised behavior. The changed test helpers only feed projection/equality assertions. Their reach required four Bazel base comparisons plus the exact native-floor command at the frozen base; all five compare-skips reads exited0 with matching full-name skips/reasons. No HELPER-HUNKS were present. An ambiguous helper basename was corrected before the final audit, collapsing310 provisional sites to309. A parallel-output parser omitted one reason; its raw call_budget_test.go:537 message is recorded separately without altering the original inventory.

not_owned_skip_evidence: `/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/not-owned-skip-evidence.json` contains one entry per observation, literal SITE evidence (line_in_hunk=no), reason, every SHARED-HUNKS path in reach, clause3 comparison/reference and why the changed code cannot select the guard. `diff_owned_evidence`: `/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/diff-owned-explain.txt`. Base commands, raw consoles, decoded logs and comparisons are retained under criterion3/base-skips/. The console's SYN framing was decoded exactly as gate-local-bazel-run.py retain() does; raw logs and both SHA256 values are preserved in transport-receipts.json, and no reason text was edited.

```text
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestEventsMirrorInheritsSetgidGroup (base gct35 and 612782034 and 2067677497, head gct39 and 1182122780 and 2041994550)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestEventsMirrorInheritsSetgidGroup (base gct34 and 99722203 and 4107431321, head gct39 and 1035823390 and 3625725470)
```

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.xDTnBg a25d8c98632870ab0b1e64f5ce109b98ff2c9e39 9db5fbff83b4d89131b08336cf2eed85e56ecf61 fork; rc=0; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status. Complete output: /var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/ci-required-closure.txt
ci_required_accounting:
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/ci-accounting/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; rc=0; runner-policy.log/out retained. Runner outputs resolve all Linux jobs to Blacksmith Ubuntu and both native Windows jobs to Windows2025.
- changes | LOCAL-PASS | closure tool rc=0: shared filter matched, suite_mode=full; packs and credential filters have no direct match, but shared activates both jobs.
- windows-lane | LOCAL-PASS | exact workflow Windows and macOS package/test cross-compilation commands, plus Windows nogo analyzers; rc=0; script /var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/ci-windows-cross.sh; retained /var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/ci-accounting/windows-lane-output.txt. Fresh view, load gate and isolation wrapper used. Test binaries compiled, native Windows tests not executed by this job.
- pack-gate | LOCAL-PASS | exact workflow bundled pin check and make test-pack-registry-live with GC_TEST_GASCITY_PACKS_REGISTRY=main and the workflow's own three-attempt loops (each step passed its first attempt); rc=0; /var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/ci-accounting/pack-gate.sh; output /var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/ci-accounting/pack-gate-output.txt. Precondition git ls-remote https://github.com/gastownhall/gascity-packs.git HEAD rc=0; stderr empty. Registry0.1.13 pins match; catalog and import-all smoke tests passed.
- credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | Windows runner; shipped windows_reach.sh at frozen base/head rc=0, stdout empty; no reached changes. stderr records credentialprovider, loopbackport, pathutil, testenv and testutil closure.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Windows runner; this job's OWN GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go list -test -deps closure computed from both native package lists, internal/runtime/herdr and scripts/windows-only-tests; rc=0. Twelve internal/beads and internal/beads/exec source/test paths reached; full list /var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/ci-accounting/windows-native-reach.txt and closure-relative.txt. Credential-provider reach was not reused. Linux cross job compiled Windows tests successfully, but the native test job is deferred.
windows_reach: credential-provider-windows=none; windows-lane-test=12 reached paths retained in windows-native-reach.txt (own computation above).
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
ci_lane_run: n/a (no CI-config diff; no draft PR authorized or opened). No old PR CI result substitutes for local job commands.
Merge readiness requires CI / required green on the eventual exact PR head and both deferred jobs success (or skipped only by their own false path filter); MPR watches. This accounting authorizes no merge or clearance by itself.

## Dashboard and retained evidence

make dashboard-check: rc0, ten Bazel targets green (cached results); npm build and manual npm run preview served HTTP successfully at127.0.0.1:51059. Preview PID/PGID3092107 was stopped and absence verified. `/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/dashboard-check-preview-output.txt` and dashboard-preview-response.html retain the result.

test_log_dir: `/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf/criterion3/evidence/local/logs` (kept). Evidence root: `/var/tmp/gc-gate-ga-2ra8yu8m-20261209.lIlchf`. All1126 saved Bazel test.log/test.xml artifacts across five manifests were independently hash-verified, zero errors; receipt artifact-retention-verified.json. Scratch Bazel outputs may be cleaned after retention; per-job logs and evidence are not deleted. Two unrelated pre-existing untracked gate records were hash-archived at .gc/artifacts/gascity/deployer-scratch-records-20261209.f6g7az4s, outside this PR.

## Conflicting generated paths

```text
internal/api/dashboardspa/dist/assets/Activity-BSuS_yRz.js
internal/api/dashboardspa/dist/assets/Activity-C8hs39xD.js
internal/api/dashboardspa/dist/assets/Activity-ZPFeDgZT.js
internal/api/dashboardspa/dist/assets/AgentDetail-2_FCOd_J.js
internal/api/dashboardspa/dist/assets/AgentDetail-7aJqpi89.js
internal/api/dashboardspa/dist/assets/AgentDetail-CkG12Qcy.js
internal/api/dashboardspa/dist/assets/Agents-0I4I-mBh.js
internal/api/dashboardspa/dist/assets/Agents-D49vrWlX.js
internal/api/dashboardspa/dist/assets/Agents-agwTempw.js
internal/api/dashboardspa/dist/assets/BeadDetailModal-DA1-dw2H.js
internal/api/dashboardspa/dist/assets/BeadDetailModal-DGrNbffG.js
internal/api/dashboardspa/dist/assets/BeadDetailModal-WgIB11O5.js
internal/api/dashboardspa/dist/assets/Beads-3fxySxgT.js
internal/api/dashboardspa/dist/assets/Beads-BSFNJC85.js
internal/api/dashboardspa/dist/assets/Beads-BmDTBVaf.js
internal/api/dashboardspa/dist/assets/CockpitHome-Bd1iEQZU.js
internal/api/dashboardspa/dist/assets/CockpitHome-BibXm7v8.js
internal/api/dashboardspa/dist/assets/CockpitHome-D-8BL57E.js
internal/api/dashboardspa/dist/assets/Field-Ck1ViJhh.js
internal/api/dashboardspa/dist/assets/Field-D4x_S-6S.js
internal/api/dashboardspa/dist/assets/Field-XAARzObW.js
internal/api/dashboardspa/dist/assets/FormulaRunDetail-B2MtTkTa.js
internal/api/dashboardspa/dist/assets/FormulaRunDetail-CpjauDK_.js
internal/api/dashboardspa/dist/assets/FormulaRunDetail-D6DO1Ln7.js
internal/api/dashboardspa/dist/assets/Health-Be0fwhWl.js
internal/api/dashboardspa/dist/assets/Health-C52oGu0R.js
internal/api/dashboardspa/dist/assets/Health-DSAayce3.js
internal/api/dashboardspa/dist/assets/LiveSessionPeek-BTCWuAcQ.js
internal/api/dashboardspa/dist/assets/LiveSessionPeek-ByUjQZUf.js
internal/api/dashboardspa/dist/assets/LiveSessionPeek-COAz_61E.js
internal/api/dashboardspa/dist/assets/Mail-9nFo9PuB.js
internal/api/dashboardspa/dist/assets/Mail-Ci2NAGp2.js
internal/api/dashboardspa/dist/assets/Mail-DTwgzTfq.js
internal/api/dashboardspa/dist/assets/PageHeader-BJxDP7Xt.js
internal/api/dashboardspa/dist/assets/PageHeader-DH_v-RQP.js
internal/api/dashboardspa/dist/assets/PageHeader-DP7zGJCX.js
internal/api/dashboardspa/dist/assets/Runs-DSWPO-u-.js
internal/api/dashboardspa/dist/assets/Runs-P3fOSuxL.js
internal/api/dashboardspa/dist/assets/Runs-ytKggvuX.js
internal/api/dashboardspa/dist/assets/SseIndicator-CpUSaJ3h.js
internal/api/dashboardspa/dist/assets/SseIndicator-GSENEOS4.js
internal/api/dashboardspa/dist/assets/SseIndicator-ZUNwpam_.js
internal/api/dashboardspa/dist/assets/StageLadder-BlPfcyoh.js
internal/api/dashboardspa/dist/assets/StageLadder-Cte1rD4s.js
internal/api/dashboardspa/dist/assets/StageLadder-j5I3tU4S.js
internal/api/dashboardspa/dist/assets/Table-BLHlUDh0.js
internal/api/dashboardspa/dist/assets/Table-COLFgjDl.js
internal/api/dashboardspa/dist/assets/Table-ezmCCzxh.js
internal/api/dashboardspa/dist/assets/agentReads-CJ4Z0zh3.js
internal/api/dashboardspa/dist/assets/agentReads-DHeepJ1D.js
internal/api/dashboardspa/dist/assets/agentReads-EMaXlTSy.js
internal/api/dashboardspa/dist/assets/constants-DGQprqSM.js
internal/api/dashboardspa/dist/assets/constants-Dn1bmOSa.js
internal/api/dashboardspa/dist/assets/constants-XInkIZLy.js
internal/api/dashboardspa/dist/assets/index-CkThTb79.js
internal/api/dashboardspa/dist/assets/index-Dt-Cw4Hl.js
internal/api/dashboardspa/dist/assets/index-G4V3kHnz.js
internal/api/dashboardspa/dist/assets/projectOf-CVa1rPIg.js
internal/api/dashboardspa/dist/assets/projectOf-Cwjabys1.js
internal/api/dashboardspa/dist/assets/projectOf-wW1CvOcV.js
internal/api/dashboardspa/dist/assets/useListFilters-CF_hmps2.js
internal/api/dashboardspa/dist/assets/useListFilters-mswpAkbU.js
internal/api/dashboardspa/dist/assets/useListFilters-rbJjAsZk.js
internal/api/dashboardspa/dist/assets/useVisibleRefresh-BAHXq7H0.js
internal/api/dashboardspa/dist/assets/useVisibleRefresh-DPjUWOl6.js
internal/api/dashboardspa/dist/assets/useVisibleRefresh-DXA1pSZw.js
internal/api/dashboardspa/dist/index.html
```
