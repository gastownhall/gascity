# Release gate: renew resource-census dates through 2027-02-28

**Verdict:** **PASS**

PR-open clearance only. MPR owns merge after CI / required and every deferred native job pass on the exact published head, within the landing window below. The publish-stage PR-body and merge-request requirements are represented in the concrete draft and will be verified against actual side effects before the final result report.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review | PASS | ga-0ma6rbxd verdict PASS at exact 275114831aac331cb525053c76fb3d184f783534; no carryover, reviewer-added test, source repin or branch-tip substitution. |
| 2 | Acceptance | PASS | 63 rows,53+10 split, only date cells changed in exactly3 files; per-commit and canonical byte/line proof; six owner states closed and upstream owner local lookup missing; dated clock controls verified. Required PR draft includes approval citations, owner rows, rule tension and landing window; actual PR and merge-request delivery/readback remain publish-stage postconditions and will be recorded only after verification. |
| 3 | Full suite and required jobs | PASS | 594 fresh remote test actions; canonical valid=true/exit0; native floor complete; all six required-CI leaves accounted; by-name reader FAIL0 and no owned test. No gate waiver or failure attribution. |
| 4 | Review findings | PASS | No unresolved HIGH, blocker or major finding. The review’s strict-mode wording nit is corrected to the measured two fatal entries. |
| 5 | Clean branch | PASS | Canonical scratch clean; publication guards require exact reviewed source plus one gate-record commit and clean porcelain before push. Unrelated role drafts are preserved separately. |
| 6 | Merge and build/vet | PASS | Hooks-off clean merge at pinned main; full Bazel build //... plus nogo exit0,1531 targets/29029 actions,62.122s; build cache reuse is not runtime credit. |
| 7 | One feature theme | PASS | One expiry renewal mirrored in Go policy,TOML ledger and generated documentation;189 insertions/189 deletions only. Counts, owners, ordering and all other bytes unchanged. |

## Identity and merge state

deploy_bead: ga-785bne27
build_bead: ga-5y97jltl
review_bead: ga-0ma6rbxd
reviewed_commit: 275114831aac331cb525053c76fb3d184f783534
gate_base: aed1bf85d2fa8fa37d17b2402404dc56495ee710
gate_head: 275114831aac331cb525053c76fb3d184f783534
canonical_merge: e031e337ba05e656efe1ea1eecbaca50cc4141a1
merge_state: clean (origin/main@aed1bf85d2fa8fa37d17b2402404dc56495ee710); conflicts:none
gate_base_kind: current-tip
deploy_mode: remote; push_remote: fork
recorded_utc: 2026-12-17T03:51:36.946323+00:00
preflight: source-to-PR primary API lookup []; no existing target PR.
manifest: docs/PROJECT_MANIFEST.md absent; shipped release criteria and engdocs release-gate conventions applied.
No rebase, reset, source rewrite, force push or merge. The builder branch is provenance only.
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc

## Acceptance and authorizations

Mayor gcg-34019329 decision(b) commissions the53 ga-cp3hwi renewal rows; gcg-34050049 point3 widens it to63, point1 accepts the date proposal in ga-a9my3dm9’s schedule, and point4 retains the cite/rule-tension requirement. Both current messages were independently peek-read as FROM mayor. Legacy gm-wisp-9rqem17 returns not-found from current mail peek; its October9 decision4 and §9 renewal rule were read on open governance bead ga-cp3hwi. This is an explicit current commission, not an invented legacy-mail verification.

ga-0zfou6ae’s non-owner reading requires a standalone cited re-date only when a lapse is about to be fleet-fatal; TESTING.md says once fleet-fatal. The explicit Mayor widening renews ten other-owner rows early (at the December28 target, about18 days before January15). That tension is stated in the PR draft and merge request. Six owners are independently CLOSED; ga-p9iuv.30 fails local lookup and is recorded as upstream-open by the approval, never asserted closed. All three cmd/gc rows are individually named in the draft.

New expiry2027-02-28 continues the October31/December31/February28 month-end cadence,59 days beyond the prior expiry and62 days after the December28 target. No horizon is supplied for census rows; parser/clock policy is unchanged.

Changed-line proof: renewal commit1 changes53 lines in each of policy.go,test/test-resources.toml,TESTING.md; commit2 changes10 in each; reviewed net and canonical net change63 in each,189 insertions/189 deletions. Every replacement is byte-identical except2026-12-31 ->2027-02-28. No count/owner/reason/invariant/order change; test/test-resource-counts.toml untouched. There are two renewal commits plus an added/removed temporary TDD probe; no test-file change remains in the reviewed net diff. All TDD and source SHAs were resolved and ancestry-checked.

Independent supplementary acceptance controls (affected-package scope, never used as criterion3): BASE default three targets exit0,68 warnings/63 census; merge default three targets exit0,5 warnings/0 census. Strict waiver-clock controls both exit3, exactly2 fatal non-census entries: runtime.builtin.k8s (expired2026-12-16) and CachedReadyParity (expired2026-12-15). BASE warnings66,merge warnings3; the other runtime entries only warn on2026-12-17UTC. Runtime waivers and conformance skips are untouched.

Collector disclosure: the first BASE-default test command passed all3 targets. A local collector incorrectly searched a guessed warning-label prefix and asserted after that completed command. Original source,JSON,raw log and failed collector output are retained. A corrected reader uses literal collectExpiries labels and the unchanged t.Logf/t.Errorf source lines; it adopts the same hash-verified observation and runs only the other three cases. No test was rerun, raw log changed, candidate failure attributed or criterion3 result stitched.

Complexity is not a bead criterion; no branch/import/control-flow or complexity-baseline change exists. The policy/lint lane passes without attribution; no unrelated complexity tracker was reopened.

## Landing conditions

Merge by2026-12-28. Never land inside[2026-12-29T00:00Z,2026-12-31T00:00Z). If unmerged on2026-12-27, same-day handoff mail to mayor and gascity/pm. These statements and all required body material must be carried in the PR and exact-head merge request; the draft is retained and actual deliveries are reported only after verification. The merge authority remains MPR; no rig agent merges.

## Criterion 3 execution

criterion3_start_utc: 2026-12-17T03:15:59.277176+00:00
evidence_pack_commit_before_command: 6a20c8daf712cf0dcc58cfabc6acb2d0af405aa5
test_exec_mode: remote-exec
test_cmd_scope: full-suite
test_cmd: official gate-criterion3.sh complete five-phase chain; exact argv/cwd and phase commands retained by pointer
test_counts: PASS=167323 FAIL=0 SKIP=630 (top-level per job,subtests excluded)
diff_tests_executed: none (no diff-owned tests; tool exits0, no test-file hunk)
platform_lane_log: n/a (no Windows-tagged owned test)
ci_lane_run: n/a (no CI-job,matrix,timeout or required-check-list change; date-only proof covers all changed bytes)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-785bne27.c3/evidence/remote/logs
waiver_ref: none
failure_attribution: none
heavy_mode: none
farm_test_seconds: 13172.395
Fast lane passed scope,format,literal make lint and shell guards,literal make bazel-sync plus empty diff, before runtime or suite. Each used a fresh view,load threshold15,isolation wrapper and pinned gate-base runner. Runtime verified rootless Podman ping/rootless mode and ICU74. Wrapper PASS-THROUGH and inherited GC names are retained; no separate ambient isolation guarantee is claimed.

Every remote test result has strategy remote,attempt1,window valid,0 remote/local cached result,0 retry/other strategy/error. Delta decision is recorded by the runner; no manual narrowing or mixed fallback.
storage_split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 51.155, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=29.54 load5=17.95 load15=8.33 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=7 max_load1=29.54 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 23.80 17.79 8.63 14/1267 39170"], "window": {"max_load1": "29.54", "over_threshold": 0, "readings": 7, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
native_floor_load: {"read_errors": 0, "run_max_load": 13.28, "run_mean_load": 12.55, "run_readings": 7, "run_start_load": 12.6, "threshold": 15, "wait_first_load": 12.6, "wait_max_load": 12.6, "wait_mean_load": 12.6, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
native_floor_complete: True
skip_justification: {"base_comparisons_owed": 0, "floor_sites_unchanged": 47, "pass": true, "reason": "No changed test function/file/helper or shared test-data hunk; all skip sites UNCHANGED. Only63 expiry literals change in policy/ledger/docs. Expiry consumers return clock warnings/fatals, not skip decisions; the affected policy/ledger/clock acceptance tests execute and pass in default mode.", "remote_sites_unchanged": 319, "shared_or_helper_hunks": 0, "unresolved": 0}

## CI-required accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ioixwn_b aed1bf85d2fa8fa37d17b2402404dc56495ee710 275114831aac331cb525053c76fb3d184f783534 fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs; aggregator check takes no independent status.

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ioixwn_b aed1bf85d2fa8fa37d17b2402404dc56495ee710 275114831aac331cb525053c76fb3d184f783534 fork; exit0; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/ci-required-closure-output.txt |
| runner-policy | LOCAL-PASS | python3 .github/workflows/scripts/runner_policy.py [cwd=.]; all exit0; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/ci-required-runner-policy-result.json |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./... [cwd=.]; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/... [cwd=tools/nogo]; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; all exit0; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/ci-required-windows-lane-result.json |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; reach none; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/ci-required-windows-native-reach.json |

windows_reach: credential-provider-windows=none; windows-lane-test=none
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

## Retained evidence

Full gate-context-snapshot.json retained: 51 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/gate-context-snapshot.json; SHA256 3cf378b80b0166233db3260407f13c1388702215d26a3d930474f14e1fe26a4b.
Full acceptance-date-proof.json retained: 355 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/acceptance-date-proof.json; SHA256 f125482becc0546c71ccad7d269bd374d399f33268661a79f6afc5e75cf44de4.
Full acceptance-clock-controls.json retained: 116 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/acceptance-clock-controls.json; SHA256 53a5743c5fbc85f0089420155832c4c500df56f4d27b0aeef44a0d0eddc8099f.
Full acceptance-clock-controls-verified.json retained: 868 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/acceptance-clock-controls-verified.json; SHA256 107d993aa43d8e1a1a86a35382741f5ceb105b2101357c782b175a718193b640.
Full acceptance-base-default.log retained: 2087 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/acceptance-base-default.log; SHA256 15a14e2cbcd96722de9ba3600d0747c89e4db47bdcbabb5ba9dffe94e4b00a57.
Full acceptance-merge-default.log retained: 2023 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/acceptance-merge-default.log; SHA256 07e99876324adedeec0175786bfad7b09dde4aa00fe476cd9e567bfe9d85a636.
Full acceptance-base-strict.log retained: 128 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/acceptance-base-strict.log; SHA256 107d5459083c84a3e733bd2281ec378a4c32ab381d3f1fb2f48a68b78f3d7ede.
Full acceptance-merge-strict.log retained: 64 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/acceptance-merge-strict.log; SHA256 81516f7f5316fc6b7d7ece34fcc6b472e7472c7683cf9da8449fee341f9b987e.
Full acceptance-controls-initial-output.txt retained: 7 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/acceptance-controls-initial-output.txt; SHA256 97b3ad783487e9957e07857052e096a953266202c4a60445a410d9c551581de0.
Full acceptance-controls-continuation-output.txt retained: 6 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/acceptance-controls-continuation-output.txt; SHA256 cc50f291d08c06cf78a52d6d63f3627ae344dcd772d78c521d0e2c9698d980e4.
Full approval-mail-gcg-34019329.txt retained: 15 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/approval-mail-gcg-34019329.txt; SHA256 fb746eb84666ca88cc8e80b494538711edfb11a8113b27f3c81d4f223a05dddf.
Full approval-mail-gcg-34050049.txt retained: 15 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/approval-mail-gcg-34050049.txt; SHA256 034524cfa5712033603599f3157678e98149e9d5c58253ae7ce6610d321ab426.
Full approval-mail-gm-wisp-9rqem17.txt retained: 2 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/approval-mail-gm-wisp-9rqem17.txt; SHA256 4deb5d5e3e55daafb320ddd15bae97864e86eabe29f3b587f8c7749ee6b6275f.
Full pr-main-draft.md retained: 59 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/pr-main-draft.md; SHA256 284dcf384edd824d80fffb93ce34625814e729fb7262d50beda3108101adb219.
Full canonical-acceptance-witnesses.txt retained: 4 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/canonical-acceptance-witnesses.txt; SHA256 eb1e5163f96892db22ff173eb800776ed4a1d83db72f649efaf0f86893388998.
Full tutorial01-fresh-runtime-witness.json retained: 7 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/tutorial01-fresh-runtime-witness.json; SHA256 a66d3a6c78722380eec6420d8e19080e86f7967760c683911bfb0068963cf693.
Full execution-compact.json retained: 1 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/execution-compact.json; SHA256 8944bdcc246710a6e282d4deddd9153b6c3c0c25d8b57ba2a4215f7196d8dff6.
Full canonical-command-ledger.json retained: 33 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/canonical-command-ledger.json; SHA256 99c5465ba505f37d39db45270b88ff64edfc4a99bf5139eef3ea56378c1a6380.
Full test-evidence-canonical.txt retained: 6 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/test-evidence-canonical.txt; SHA256 51b313d0e1b25ef686326f9a8710eb41e6291322ab907509374f25172114d2c6.
Full skip-audit-summary.json retained: 9 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/skip-audit-summary.json; SHA256 8d1adafb992fc3e6aadb0994eeda36d2749dce01cc925aa5145eddaa7737b2cc.
Full skip-sites-merged.txt retained: 319 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/skip-sites-merged.txt; SHA256 09dacd3e5af35e089a55deb3fee47d4afa60db21104411b3696d29688e866e85.
Full floor-skip-sites-merged.txt retained: 47 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full skip-reach.json retained: 23 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/skip-reach.json; SHA256 fde2907344fcefd344e5d35e97aaf30e8dc55b9d0d16d5372f796442ef4713ab.
Full owned-explain.txt retained: 3 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/owned-explain.txt; SHA256 83c753066fa2dc0c0dd261982385f79dc456d6984e09eaa10271da713b8544b6.
Full c6-output.txt retained: 123 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/c6-output.txt; SHA256 6f768ee31a27f41665fafdbb61acd85a3cf1be36ba0f13cf79ac39af616da14d.
Full c6-command.json retained: 31 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/c6-command.json; SHA256 28c4a6fd58b9c850ecd5b0436a5ef93feb2ec08a1ed734ed45c6b6ded968a240.
Full fast-results.tsv retained: 4 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/fast-results.tsv; SHA256 444f46566f8a9d93ddea5c1c2cf5566b9bc3f1df31f2bd74c3f8b85523fb9ed7.
Full fast-format.log retained: 13 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/fast-format.log; SHA256 4b702ca64cbe1049ccf8873d15ab971273b053fed4cdd07b13eea9b9ebda57f3.
Full fast-policy.log retained: 116 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/fast-policy.log; SHA256 2857fd54464b09d6a205565ca3745df2f52ebfbe54fa48fa40d6bcdb2253b163.
Full fast-drift.log retained: 59 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/fast-drift.log; SHA256 99c9e227b69217c4b8bf231d38191da0b0406b12ea2c579ab6651c6f779779ae.
Full fast-runtime.log retained: 19 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/fast-runtime.log; SHA256 138f25332cd7ec241eefcfc0c532532c03b98649a288793cfa2350c24f1c5d56.
Full ancestry-scope-receipt.json retained: 12 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/ancestry-scope-receipt.json; SHA256 cdfad022206fb7f3909bcaeaf1296a2387e0c8b35c5be6996e55ab63fa310e8a.
Full ci-required-accounting-retained.json retained: 127 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/ci-required-accounting-retained.json; SHA256 4754e8394882f5c6c3ad7c47c98e1c9b207fa9bf4b6dd1e081ac05b01b00f917.
Full ci-required-closure.json retained: 14 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/ci-required-closure.json; SHA256 f2bf32ce30c13637f74226f82493caa8ba3a4bd0530a575443a6d8ba88a21e0c.
Full ci-required-credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/ci-required-credential-windows-reach.json; SHA256 dc8fe9a3fde951f4ecd3961176738eaed36803977672e81bd61e5aacf7d2f302.
Full ci-required-windows-native-reach.json retained: 178 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/ci-required-windows-native-reach.json; SHA256 f2461bbbee6295c4cb73c619c776f4de5e5924d1d92addefd560f87e9117710b.
Full ci-required-retained-manifest.json retained: 140 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/ci-required-retained-manifest.json; SHA256 23092ae1a48b7ba4c1d28b67fe7240998254120cc900c0236f45161725c1d1b6.
Full push-target-probe.json retained: 13 lines; /var/tmp/gc-gate-ga-785bne27-4qfnox0p/push-target-probe.json; SHA256 03079194b1fedc67c27daa98e74aca3eca61b10bc6be74a7bf413ff0ba459e31.
Full Full canonical execution receipt retained: 6244 lines; /var/tmp/gc-heavy-gate/runs/ga-785bne27.c3/evidence/execution.json; SHA256 1a7fccd9fa0802dd775d6ad4313c5f68132ec3235880f73dc0c23e352b056ee3.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-785bne27.c3/evidence
