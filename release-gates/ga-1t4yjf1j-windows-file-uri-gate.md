# Release gate: Windows file URI round trips

**Verdict:** **PASS**

This PASS authorizes PR-open. Merge remains with MPR after CI / required and both deferred native Windows jobs pass on the exact published head.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review | PASS | ga-bj9wy61j reviewed exact 5643083f2e29edb3e465b806b8e978d7595b3f29; no carryover, repin, reviewer-added commit or branch-tip substitution. |
| 2 | Acceptance | PASS | Neutral bidirectional file-URI codec; DSN/locator consumers, host-aware decoding, guard invariants and 23 owned tests verified. Independently downloaded native Windows RED/GREEN artifacts confirm the measure-first contract; details below. |
| 3 | Full suite and required jobs | PASS | Canonical full remote chain, 30 required strict shards, native floor14/14, 57 BASE skip comparisons, and all six CI leaves accounted. Native Windows runtime remains deferred to the new PR. |
| 4 | Review findings | PASS | Reviewed scope has no unresolved HIGH or blocking findings. |
| 5 | Clean final branch | PASS | Canonical scratch clean; publication guards require exact reviewed source plus one committed gate record and clean porcelain before push. |
| 6 | Merge state and build/vet | PASS | Clean hooks-off merge at pinned main; remote Bazel build //... and nogo exit0,1531 targets/29029 actions. No source rebase or conflict resolution. |
| 7 | One feature theme | PASS | Windows drive-letter file URI construction/parsing and its fixtures; 16 internal files,+625/-252. No independent behavior or public SDK surface. |

## Identity and merge state

deploy_bead: ga-1t4yjf1j
build_bead: ga-7njwd84s
review_bead: ga-bj9wy61j
reviewed_commit: 5643083f2e29edb3e465b806b8e978d7595b3f29
merge_state: clean (origin/main@aed1bf85d2fa8fa37d17b2402404dc56495ee710); conflict files: none
gate_base_kind: current-tip
gate_base: aed1bf85d2fa8fa37d17b2402404dc56495ee710
gate_head: 5643083f2e29edb3e465b806b8e978d7595b3f29
canonical_merge: c1d84d635e28b4e910a50d5d432c8e2608abfc3a
deploy_mode: remote; push_remote: fork
recorded_utc: 2026-12-17T02:40:55.490590+00:00
preflight: source-to-PR primary lookup []; no existing target PR.
manifest: docs/PROJECT_MANIFEST.md absent in validated tree; shipped release criteria and repository gate conventions applied.
merge_validation: current-tip clean merge builds; merge-time guarantee remains the merge authority’s responsibility.

## Acceptance and evidence integrity

FileURI constructs empty-authority Windows drive paths lexically on every OS, preserving independent path/query encoding. FileURIPath removes a URI drive prefix only when the host recognizes an absolute path and volume; POSIX decoding is identity. graphReadOnlyDSN, graphPrivateSnapshotDSN, graphLocator, graphTargetPath, legacyCombinedTargetPath, workspaceLocator and beads sqliteFileURI use the common codec.

Scheme, empty host, query, absolute-path, layout and canonical-target checks remain. The generic secret guard is unchanged. Five POSIX fixtures have explicit Unix ownership; Linux fencing skips remain capability checks, and Windows-compatible fixtures do not weaken production validation. No new Windows-only owned test or stub.

TDD ancestry verified: 78664828618519b13fc77120ed940fd0e22daf36 -> ebb633a7f9fb34aedfaf013e573263ac64838e6a (RED) -> 5643083f2e29edb3e465b806b8e978d7595b3f29 (GREEN). Historical RED is a controlled pre-fix observation, not a candidate failure.

The fresh non-test Scheme:file census has exactly three sites: internal/pathutil/file_uri.go:22, internal/importsvc/source.go:197, internal/storebinding/sqlite/legacy_sessions_snapshot_unix.go:266. The contract’s importsvc line196 is197 on this base, same site. Doltlite concatenations at internal/beads/doltlite_read_store.go:156 and186 were reexamined and left as scoped (D3).

Historical Windows measurement was independently re-downloaded and SHA256-verified this run: RED run47554348764/job145781143998/head18be980dcc44d621bba71f0c1ce03e8df20fa8ad failed in116s. GREEN run47562465737/job145806737051/headeb9b7399212dff98dbce84e6479d364ffe8fe977 passed in128s,cgo=0,648PASS/0FAIL/26SKIP; all required DSN-open, locator/guard round-trip and spelling names are literal PASS. Scratch HEAD differs from reviewed source only in the selector addition; this does not claim the entire historical CI merge tree equals today’s canonical merge. Scratch PRs9823/9825 remain closed/unmerged and both remote branches are absent. Darwin evidence is compilation only.

Complexity: both full checks exit2 with byte-identical baseline output; zero-growth diff exit0, no new or increased function, no living deleted function, no baseline edit. This is documented form(ii), no waiver or ga-q7p6is reopening.

The prior failure and its unpublished receipt remain historical FAIL. Tracker ga-820kb367 was cleared only after independently proving cache-clock fix ga-bf4adfoo/PR10074 landed at aed1bf85d2fa8fa37d17b2402404dc56495ee710. This is a fresh complete gate, no old-leg retry or stitched suite. The formerly blocking TestCachedStatusOfASuspendedCityReportsNoCacheAge/time_bucket/suspended=true passes in the fresh required strict run.

## Criterion 3 execution

criterion3_start_utc: 2026-12-17T01:15:20.422948+00:00
evidence_pack_commit_before_command: 6a20c8daf712cf0dcc58cfabc6acb2d0af405aa5
test_exec_mode: remote-exec
test_cmd_scope: full-suite
test_counts: PASS=167376 FAIL=0 SKIP=630 (top-level per job; repeats count once per job, subtests excluded)
diff_tests_executed: all23 owned Linux names literal PASS; none owns a Windows-only tag
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1t4yjf1j.c3-20261217/evidence/remote/logs
waiver_ref: none
failure_attribution: none; no new candidate failures
heavy_mode: none; classifier verified
test_cmd: official gate-criterion3.sh complete remote chain; actual launch/phase commands in execution receipt and c3-launch.txt

Fast lanes ran format, literal make lint/policy, literal make bazel-sync drift, and complexity before runtime setup or suite; each exit0. Runtime setup used the isolation wrapper, rootless Podman ping and ICU74 checks. C6 ran before all other criteria. All auxiliary jobs used fresh views, load threshold15 and the isolation wrapper, one at a time, as detached services. For these fresh temporary paths the wrapper reports PASS-THROUGH and records inherited GC_GATE_DELTA/GC_GATE_REMOTE_ENABLED; no separate ambient-environment isolation guarantee is claimed. No deliberate host load, endpoint repointing or installation.

Canonical main phases: unit452, acceptance26, integration-packages98, integration-full17, integration-latency1 =594 fresh remote actions; required strict30 adds30 =624. Every action attempt1,0cache/other-strategy/retry/evidence errors; no fallback or mixed execution. Delta shadow decision full/not-gate-pr/appliedfalse. Farm test time14799.228s.

Latency: first attempt exit0, probe CLEAR, both file-listed budget tests PASS; start load1=5.35,max10.79,9readings,threshold50,0over. Native floor14/14 exit0,24PASS/0FAIL/16SKIP; load threshold15,start8.9,max12.58,mean10.45,7readings,wait0,timeout0. Remote slot released before floor.

TestTutorial01 is literal PASS0.50s in fresh integration-packages-cb110414c557c0928e82.log:8251; a unit SKIP is not used as runtime evidence.

Required strict job: workflow verdict and phase both exit0,30 shards,0missing/cap regressions. Raw top-level counts21062PASS/385FAIL/155SKIP: all385 failures are named unchanged known-baseline failures (cmd/gc280,api105),unknown0,known-flaky0;60 raw log/XML hashes verified. These are the strict workflow’s expected baseline account, not 3a attribution or waived candidate failures.

skip_justification: all320 remote and47 native-floor sites UNCHANGED; unresolved0. Seven shared-hunk files across three packages were answered using conservative whole-test-binary default/integration/acceptance import closures. All57 focused unchanged BASE executions (51remote+6floor) reproduce and compare exactly; each rc0/compare0. Owned23 names PASS within the canonical full output. Import-closure projections and every actual BASE command/result are retained.

## CI-required accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.yrvi99cu aed1bf85d2fa8fa37d17b2402404dc56495ee710 5643083f2e29edb3e465b806b8e978d7595b3f29 fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs need a status; check is an AGGREGATOR.

| Job | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.yrvi99cu aed1bf85d2fa8fa37d17b2402404dc56495ee710 5643083f2e29edb3e465b806b8e978d7595b3f29 fork; exit0; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-closure-output.txt |
| runner-policy | LOCAL-PASS | python3 .github/workflows/scripts/runner_policy.py [cwd=.]; all exit0; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-runner-policy-result.json |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./... [cwd=.]; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/... [cwd=tools/nogo]; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; all exit0; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-windows-lane-result.json |
| pack-gate | LOCAL-PASS | for attempt in 1 2 3; do   if scripts/update-bundled-gastown-pack --check; then     exit 0   fi   if [ "$attempt" = "3" ]; then     exit 1   fi   sleep $((attempt * 10)) done [cwd=.]; for attempt in 1 2 3; do   if make test-pack-registry-live; then     exit 0   fi   if [ "$attempt" = "3" ]; then     exit 1   fi   sleep $((attempt * 10)) done [cwd=.]; all exit0; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-pack-gate-result.json |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'; resolved blacksmith-4vcpu-windows-2025; reach internal/pathutil/BUILD.bazel, internal/pathutil/file_uri.go, internal/pathutil/pathutil_test.go; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-credential-windows-reach.json; Windows default/integration vet both exit0; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-credential-windows-vet-result.json |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; reach internal/beads/sqlite_store.go, internal/pathutil/BUILD.bazel, internal/pathutil/file_uri.go, internal/pathutil/pathutil_test.go, internal/storebinding/sqlite/BUILD.bazel, internal/storebinding/sqlite/graph_inspection.go, internal/storebinding/sqlite/graph_inspection_test.go, internal/storebinding/sqlite/graph_posix_unix_test.go, internal/storebinding/sqlite/legacy_combined.go, internal/storebinding/sqlite/legacy_combined_test.go, internal/storebinding/sqlite/sqlite_sequence_floor_test.go, internal/storebinding/sqlite/sqlite_snapshot_file_test.go, internal/storebinding/sqlite/sqlite_wal_headers_test.go; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-windows-native-reach.json |

windows_reach: credential-provider-windows=internal/pathutil/BUILD.bazel, internal/pathutil/file_uri.go, internal/pathutil/pathutil_test.go; windows-lane-test=internal/beads/sqlite_store.go, internal/pathutil/BUILD.bazel, internal/pathutil/file_uri.go, internal/pathutil/pathutil_test.go, internal/storebinding/sqlite/BUILD.bazel, internal/storebinding/sqlite/graph_inspection.go, internal/storebinding/sqlite/graph_inspection_test.go, internal/storebinding/sqlite/graph_posix_unix_test.go, internal/storebinding/sqlite/legacy_combined.go, internal/storebinding/sqlite/legacy_combined_test.go, internal/storebinding/sqlite/sqlite_sequence_floor_test.go, internal/storebinding/sqlite/sqlite_snapshot_file_test.go, internal/storebinding/sqlite/sqlite_wal_headers_test.go
Both credential-provider Windows default/integration go vet commands exit0; that proves build/vet only, not native runtime. The native-lane reach has its own Windows default/integration test-binary closure.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

## Retained evidence

Full gate-context-snapshot.json retained: 76 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/gate-context-snapshot.json; SHA256 83174d9423116b6ec4693dd99819be2bee94738878b9cfc4aade6877ba635724.
Full acceptance-code-audit.json retained: 17 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/acceptance-code-audit.json; SHA256 2183bbfe58943f34288c54667a2dd2cfbe96df4e3044385d517d738ee122dc48.
Full native-verification.json retained: 46 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/native-verification.json; SHA256 65fd2c02eb390a4905d096898bd9213088894dfad6479c024180f34246dba906.
Full native-reviewed-two-tree-diff.txt retained: 1 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/native-reviewed-two-tree-diff.txt; SHA256 f61bce14a4e9830fd8a4ec6d744e6658c9cb1bc2695a029e684f01c0573dd3d4.
Full native-scratch-cleanup-verified.json retained: 14 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/native-scratch-cleanup-verified.json; SHA256 e72699a72845a2b9a17dffcb7575b519cf51f5163e2238b27d210dc591ee9371.
Full uri-scheme-census.txt retained: 3 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/uri-scheme-census.txt; SHA256 ba49ade11a8e345add280bad6cd4622c5799858d7363bb0729a8ed906ed4888a.
Full doltlite-concatenations-reviewed.txt retained: 2 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/doltlite-concatenations-reviewed.txt; SHA256 464e1e4a13786dc4823c6a369d48bde654e1cf5b180212a408d5931f1141f60d.
Full native-47562465737.log retained: 1401 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/native-47562465737.log; SHA256 d5304f1c8b1b9e143e021cd1649d399dce238a20f5e4317d925cf0d3699a4455.
Full floor-log-retention-map.json retained: 72 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/floor-log-retention-map.json; SHA256 175f69db10c7b1369e41aba1f812d5afa20b606affd217d2e4d072e08992a77a.
Full execution-compact.json retained: 1 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/execution-compact.json; SHA256 d18d44633dad92206475feac33f2c1d180e31affada8d436eb658559a680d0e6.
Full c3-launch.txt retained: 1 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/c3-launch.txt; SHA256 a0f73df0bda90ecc6478838f6ad01569ac5be9fce4004ba64ccbd2f70bc0c53c.
Full canonical-command-ledger.json retained: 34 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/canonical-command-ledger.json; SHA256 35341aaaeb30aa18d652e2ccd5af5766cc7226484fe7709897651b500b285e63.
Full c3-output.txt retained: 21 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/c3-output.txt; SHA256 0e1f62907b832f930ae339af09c95ac7643276d070d6b1064a3e350742aba999.
Full test-evidence-canonical.txt retained: 29 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/test-evidence-canonical.txt; SHA256 4be6b4da3e2f84c6201a93f9041c13f90056ecace76338a4427e571fb8d1e706.
Full test-evidence-split-strict.txt retained: 56 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/test-evidence-split-strict.txt; SHA256 728105d01375cbd26dcda8f1c5cdc8c214463a6e33eb4bbbafe9c6a29f4edf90.
Full strict-baseline-audit.json retained: 2997 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/strict-baseline-audit.json; SHA256 dffaede74cbc66c8469384040ebefaca43c046d1831a3eccfccd732981aa3dd7.
Full released-signature-fresh-strict.json retained: 37 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/released-signature-fresh-strict.json; SHA256 9d6ecd78f9fb045e32d58565c3ea4559bcb1b3cea06a288d5060cc117e023c12.
Full tutorial01-fresh-runtime-witness.json retained: 24 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/tutorial01-fresh-runtime-witness.json; SHA256 8f8c24676d386d2535b7c1e935f8f691312a1519bff0a1a23be1c311a09ddb1c.
Full c6-output.txt retained: 211 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/c6-output.txt; SHA256 b7b826413bcd27144f41ee0064811ed1a3bcf6618daf3c01748fd66d04d5d764.
Full fast-results.tsv retained: 5 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/fast-results.tsv; SHA256 57fb895e92fb831113b3d838c0a9d4c579e23aa4dd122ae485099b5394b83105.
Full fast-format.log retained: 13 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/fast-format.log; SHA256 6f4f652361731a18f18489db18427daf8fbf6ab59383f7ef45218b97d0be0aee.
Full fast-policy.log retained: 120 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/fast-policy.log; SHA256 6f95bdf5e956664648443aefb5fa1df8791346456bc6dbf5e940ea21b9b217bb.
Full fast-drift.log retained: 59 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/fast-drift.log; SHA256 092ec092fad4f04796a44c87bf75b3fc46428b28e04ddf5271d9d906ce4a6148.
Full fast-runtime.log retained: 19 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/fast-runtime.log; SHA256 674e125cf8ffbd2acc6b8ea32045b8c82df8240699d2bee959beda883dd4a9bd.
Full source-scope-verification.json retained: 14 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/source-scope-verification.json; SHA256 a44074ed820475bc8cea2dba4dce07f5a707d57ec34c8fc7ce06f60096485062.
Full known-red-precheck.json retained: 6 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/known-red-precheck.json; SHA256 89e380292d6a4c5b16addcbe3d5dc150a2ca83d238f37cdbaf531f9ee2520212.
Full disk-preflight.txt retained: 2 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/disk-preflight.txt; SHA256 382b1000596c11a78a317e084ee6f04db97077749b4c247ceac4e734ffa92345.
Full ci-runner-policy-output.txt retained: 14 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-runner-policy-output.txt; SHA256 bfa6978a8a00603fdbd6df6aa2bd465c25d5f79f393f091d705be31d7ee03b55.
Full ci-windows-lane-output.txt retained: 20 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-windows-lane-output.txt; SHA256 96e98275de8430ad8a49efaad0ae6f46991ccebbac16a4cc95f50eb271ab6849.
Full ci-pack-gate-output.txt retained: 17 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-pack-gate-output.txt; SHA256 9fc867aca4f991b35b70855f791f6f01935cf1764cc2ac6e454a2c82e428decd.
Full ci-credential-windows-vet-output.txt retained: 16 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-credential-windows-vet-output.txt; SHA256 6e3511f67cb756ecbfe96d4fcc33d510dea30909f3c00fe284bb744b95090920.
Full complexity-results.json retained: 19 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/complexity-results.json; SHA256 1e6a73b71dabecd3ea35a753c7f81e2f11e58de6c163c7975e39d9bb5f4a33fa.
Full complexity-diff.log retained: 2 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/complexity-diff.log; SHA256 acba10c5712c903e05aabeeb61ad351bf565611c6b700cd62878b0484095844b.
Full base-skip-plan-final.json retained: 1318 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/base-skip-plan-final.json; SHA256 5c8ab6eaaa296cc10fef99cafc7d5f1ad340674a6789ea725d886619612bd68e.
Full base-skip-results.json retained: 1598 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/base-skip-results.json; SHA256 5a51e9efae8303679ff8f8c8b51c2d5bb5613c0ae6db339d17ac03cda3c8f0b0.
Full base-skip-command-ledger.json retained: 1484 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/base-skip-command-ledger.json; SHA256 74eadf500a0c612c7bc17eb6d2b21b307b062ac56ea5e6960c4a4a2c8b834764.
Full skip-sites-merged.txt retained: 320 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/skip-sites-merged.txt; SHA256 11b76ee4a93e4f977bb1aac0577c1c0e5acbd1aeaedf42e08b6d06a27f031fc9.
Full floor-skip-sites-merged.txt retained: 47 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full skip-reach.json retained: 457 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/skip-reach.json; SHA256 52a2b2dd8a88add3f62f9cafca80b3e0201a35cc6af258dd3b63b8064a1b40f4.
Full skip-import-unit.tsv retained: 2635 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/skip-import-unit.tsv; SHA256 ccd37bba7d4634be97a73416b70cc20fe5b6083eb8e9fd0d8d43cd5ef315d3d8.
Full skip-import-integration.tsv retained: 2642 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/skip-import-integration.tsv; SHA256 c645730945f89b5c0b8b5ca3bde2763023da4330f94b370dbfbee50da7dc9952.
Full skip-import-acceptance.tsv retained: 2635 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/skip-import-acceptance.tsv; SHA256 ccbaa8f5f1019a5b80ef8f17ca0165d8537678ee18be69e980e806ba67dc6ef2.
Full push-target-probe.json retained: 15 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/push-target-probe.json; SHA256 762b65557ba8c749d590ffcb435be90114ea51bbadda1d02fad34978395c8e13.
Full ci-required-accounting-retained.json retained: 179 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-accounting-retained.json; SHA256 2b5064e90f29fbeea52e8ee4670dd45a2f62c6171522d1a93145ddcc696b1a81.
Full ci-required-closure.json retained: 14 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-closure.json; SHA256 cd09bb700bcb30fc7beaf69fd8b7079686470764c84203024379df7b2779c3b6.
Full ci-required-credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-credential-windows-reach.json; SHA256 aa0ea4c8c191842e9e1d19389ddc2a4378fb06b4daae59ee2a5b8ecca5d71e85.
Full ci-required-windows-native-reach.json retained: 257 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-windows-native-reach.json; SHA256 fb1ff7da33ba6cfdeb65ea4a71d38a2111b63be7254984f84fe1f7b8de50df61.
Full ci-required-credential-windows-vet-result.json retained: 37 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-credential-windows-vet-result.json; SHA256 cb45dea4ecef54af76dadaecb24b103e74cf026e79f7b5d4ac990cbf9815aeec.
Full ci-required-retained-manifest.json retained: 218 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/ci-required-retained-manifest.json; SHA256 42f0b5f25156ec3936d63a1e0bf446e092034de5dea1c064d60f9bb9631481bf.
Full publication-evidence-index.json retained: 13 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/publication-evidence-index.json; SHA256 c45ea99012d46eb6676ebbb963270f9320c4bac68f33fb6b82c75976a25ad0fd.
Full publication-old-branch-archive.json retained: 36 lines; /var/tmp/gc-gate-ga-1t4yjf1j-z8d_qz80/publication-old-branch-archive.json; SHA256 0aea1c72fc790fe3b61de11b19f7c2ff185263432c3c535f28bfe49ff4050451.
Full Full canonical execution receipt retained: 6244 lines; /var/tmp/gc-heavy-gate/runs/ga-1t4yjf1j.c3-20261217/evidence/execution.json; SHA256 110954e121bb9aec43d7fceaac9660b16f459331a8db869bea516253e573d408.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-1t4yjf1j.c3/evidence-1
