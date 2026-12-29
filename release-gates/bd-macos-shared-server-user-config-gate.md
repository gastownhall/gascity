# Cross-platform bd shared-server user configuration fixture

**Verdict:** **PASS**

verdict_scope: standard publication gate only. Deploy-stage D1 is pending native Mac acceptance at the exact published PR head. No final deploy result,deploy clearance,merge-request or close is authorized until that proof is primary-verified and bound to this head in the bead notes.

bead: ga-1parydil
review: ga-8gzeog7b (closed PASS on this exact source; no carryover or reviewer-added-test escape)
source: a20363eba4d23029f18123335b9b4681141717f2
canonical_merge: b26048cdc52bb99c7ff9dece3a3d3f233216009d
base: origin/main@a0bed95d03da007d331f3f7922113817cd5c200b
deploy_mode: remote
merge_state: clean (origin/main@a0bed95d03da007d331f3f7922113817cd5c200b; files: none)
gate_base_kind: current-tip
merge_validation: exact canonical merge built and tested; any later base/head change is settled and verified by MPR at merge time.
publication: fresh deploy/ga-1parydil-gate from the reviewed source, plus this record only; no rebase or force push.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — exact source resolves in Git and the fresh reviewer verdict names it. The single test-only source commit author and committer match the configured fleet identity. |
| 2 | Acceptance | PASS — the fixture uses the isolated HOME documented bd configuration path; refuses to overwrite an existing file; registers removal before creation; keeps the explicit-endpoint maintenance refusal control. The one owned acceptance test and unchanged sibling control have package-bound fresh named Linux PASS. Native Mac D1 remains pending under the publication disposition below; Linux results do not meet it. |
| 3 | Tests and required CI accounting | PASS — complete fresh canonical chain, Linux native floor, clear-probe latency lane, computed split-strict account, named test accounting and unchanged-skip-site proof. One unchanged integration failure is attributed under3a,with raw FAIL1 retained. Every required CI leaf is accounted below; PASS authorizes PR-open only. |
| 4 | Open HIGH review findings | PASS — zero. The reviewer accepted the existing-file guard and empty-directory cleanup residuals. No product-code change or open HIGH finding is present. |
| 5 | Clean publication branch | PASS — canonical tree is clean; publication guards require a clean isolated source branch and a single record-only commit. Unrelated role drafts are hash-preserved outside publication. |
| 6 | Merge/build | PASS — clean merge at the pinned base, all 1531 Bazel build/nogo targets passed. Remote executor configuration was independently verified before detached launch. |
| 7 | One feature theme | PASS — one acceptance fixture portability fix. No product code,Go imports,BUILD,CI job or census change. No unrelated ancestry or .claude path is accepted. |

## Publication disposition and accepted limits

D1 is a deploy-stage requirement,not a post-merge observation and not waived: the PR must carry needs-mac; the Mac Regression job Mac / acceptance (Tier A) must pass for the exact current published head. The native job must pass with the changed test not among its failures,as D1 specifies; inspect the native command,tags,tooling and retained log. A verbose named PASS is stronger evidence when available; never invent one from a quiet package summary. On a fork PR the pull_request summary selects no tier,so a green summary is insufficient. A dispatched run API head_sha names the base; native tier checkout repository/ref logs must independently bind the result to this PR head. Publish this core gate to obtain that evidence; withhold final deploy result,clearance,merge-request and close until D1 is proven. Keep the immutable record honest about its pre-publication timing and append the later exact-head native proof to the bead.

Post-merge criterion: deferred to post-merge observation; not run,met or waived at this gate. Mint a 36-hour observation once the PR exists. Its window starts at actual mergedAt and measures scheduled main Mac acceptance: success>=1 and failure=0,with no scheduled run inconclusive. Tracker ga-88pzfx2i remains open until its condition has landed proof; neither review nor PR acceptance closes it.

The old fixture wrote XDG_CONFIG_HOME/bd/config.yaml. Darwin os.UserConfigDir ignores that variable. Pinned bd source 98652e20e06d6e1f5d20c54533dd5640119f6bc2 prefers an existing HOME/.config/bd/config.yaml on every OS. The fix writes that path under the existing isolated test HOME after fixture setup/shutdown. An existing file is a loud failure rather than a clobber. Cleanup is registered before mkdir/write and removes the file; it can leave empty parent directories,an accepted residual. The existing sibling test remains outside scope and its Linux PASS is not macOS proof. Historical reviewer A/B/mutant outcomes are context only; this gate claims its own fresh suite and no new historical RED reproduction.

## Test command, scope and results

criterion3_evidence_commit: cafe8ec089de861aaae19db875a6e7d29c0d21b0
criterion3_start_utc: 2026-12-17T15:55:04.671399+00:00
test_cmd: official gate-criterion3.sh --repo /var/tmp/gc-merge-validate.zxkzz08x --base a0bed95d03da007d331f3f7922113817cd5c200b --bead-json /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/bead-c3.json --owned /var/tmp/gc-heavy-gate/runs/ga-1parydil.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-1parydil.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 167538 PASS, 1 FAIL, 630 SKIP (top-level per job, not unique tests)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1parydil.c3/evidence/remote/logs
waiver_ref: none (no gascity waiver path)
failure_attribution: TestAdoptPRFormulaCompileAndRun -> ga-dam21ir0; clause1 SITE UNCHANGED/no shared hunks; clause2 tracker predates run/exact signature; clause3(a)68-directory own integration test-binary closure excludes changed acceptance package,no production/CLI inputs changed; clause4 no test/integration overlap. Repeat exemption: own build ga-1n3oiqd7 stamps ga-88pzfx2i; blocking fix ga-356hxr16 is independently stamped,open/unbuilt with no landing artifact. No failed-test or base rerun,no waiver.
raw_execution_disposition: complete exit80/remote_exit80; criterion3_valid=false and criterion3_valid_if_attributed=true kept unchanged. Official gate-remote-failures verify passes; the deployer verdict follows the formula A REMOTE RUN THAT WENT ON OVER FAILED TESTS / A RESTART THAT ENDED80 COUNTS. One raw FAIL is retained,not changed into a PASS.
heavy_mode: none (computed before suite)
fresh_remote_reports: 594
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 26, "results": 26, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 98, "results": 98, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 452, "results": 452, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: None
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 47.66055679321289, "waited_seconds": 0.001}
farm_test_seconds: 12935.676
skip_inventory: 614 original ordinary-remote records; reason classes {"environment-absence": 103, "other": 511}; full inventory retained in the hashed canonical execution receipt and all-remote-skip-inventory.json; site/reach/BASE accounting is below.
owned_topup: []
floor_topup: complete=True; steps=14; all raw native logs retained byte-identically in remote/logs (floor-log-retention-map.json).
latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS; owned intersection empty; exact lane/probe evidence retained in execution.json.
ci_lane_run: n/a (no CI job, matrix, timeout or required-check-list change)
platform_lane_log: n/a (no Windows-tagged owned test)
delta_gate: {"applied": false, "base": "a0bed95d03da007d331f3f7922113817cd5c200b", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "a20363eba4d23029f18123335b9b4681141717f2", "merge": "b26048cdc52bb99c7ff9dece3a3d3f233216009d", "mode": "shadow", "phases": {}, "plan_sha256": "a35cff69fda604b7cb273308c5c13c9e30c20ae556a4c115879ec458da13fb0d", "prior": null, "reason": "not-gate-pr", "tests": {}}

The official five-phase chain enforces fresh remote results with --nocache_test_results and --noremote_local_fallback. Its independent BEP checks require remote strategy, no cached flags, attempt 1, timestamps inside the phase window and terminal results. Public target coverage is bazel test //..., acceptance, integration-packages and full integration with latency separated into its own measured phase. Build and policy cache hits are disclosed separately and are not credited as fresh criterion-3 results.

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1parydil.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1parydil.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1parydil.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1parydil.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1parydil.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-1parydil.c3/evidence/remote/logs logs=608 logs_with_results=536
test_counts: PASS=167538 FAIL=1 SKIP=630
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
failed: TestAdoptPRFormulaCompileAndRun (integration-full-0c1c194fca4897b865f3.log)
diff_tests_executed:
  TestBeadsManagedServerIgnoresUserLevelSharedServerGate PASS (acceptance-a5e8b4dd0a96f0473af0.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
```

The unchanged TestBeadsProxiedIgnoresUserLevelSharedServer control also passed by name in its owning package log; exact results are retained in test-evidence-guards.txt and package-case-binding.json. This Linux result proves no native Mac behavior.

## Split-strict and unchanged skips

split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
skip_justification: 319 remote sites and 47 Linux floor sites independently UNCHANGED. All changed hunks are inside the sole owned acceptance test; no shared/helper hunk,production input,dependency manifest,build graph or new test target changed. The actual ownership explanation proves the empty shared-reach set before plans were computed. Required BASE comparisons: 0 jobs,0 observations. No owned skip is attributed; the owned test must PASS in acceptance_a.

Comparison normalization notes, copied verbatim from the official comparator (raw logs unchanged):

```text
none
```

## Fast checks, runtime setup and host load

policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks — PASS.
format_lane: pinned golangci-lint 2.14.0 make fmt-check — PASS.
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync then git diff --exit-code — PASS; this is the merged workflow own regeneration/drift command.
complexity_lane: zero-growth form (ii): base and canonical complexity-check both exit 2 with identical output; pinned COMPLEXITY_BASE_REF complexity-diff exits 0 and prints no threshold changes. No baseline edit, deleted live function or growth is hidden.
lane_isolation: each fast lane ran in its own fresh-tree-run view, through load-gate-run, isolated-test-run and gate-base.sh run; canonical scratch stayed clean.
runtime_setup: rootless Podman socket ping and rootless=true verified before suite; ICU74 check OK; pinned native Dolt/bd are provisioned by the official runner. Known-red precheck proceeded reason=fix-carrying: own build ga-1n3oiqd7 independently stamps gc.fixes_tracker=ga-88pzfx2i. Policy rows were checked in the fast lane; no tracker closed or bypass used.
environment_scope: wrapper PASS-THROUGH warnings retained; no claim that the parent environment was scrubbed. Detached services apply their own environment allowlist.
city_reaper_build_precondition: live GC_REAPER_SESSION_PURGE_AGE=876000h independently checked before each build stage; no runtime binary/config deployment performed.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 7.55
run_max_load: 10.9
run_mean_load: 10.39
run_readings: 7
Full load summaries for every fast/BASE/CI job are retained in their raw logs; run and wait observations are distinct. The floor load above is the native suite window, not the remote farm load.

## Required CI jobs

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.zxkzz08x a0bed95d03da007d331f3f7922113817cd5c200b a20363eba4d23029f18123335b9b4681141717f2 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.
changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.zxkzz08x a0bed95d03da007d331f3f7922113817cd5c200b a20363eba4d23029f18123335b9b4681141717f2 fork; exit0; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ci-required-closure-output.txt
runner-policy | LOCAL-PASS | python3 .github/workflows/scripts/runner_policy.py [cwd=.]; all exit0; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ci-required-runner-policy-result.json
windows-lane | LOCAL-PASS | GOOS=windows go build ./... [cwd=.]; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/... [cwd=tools/nogo]; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./... [cwd=.]; all exit0; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ci-required-windows-lane-result.json
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; reach none; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ci-required-windows-native-reach.json
windows_reach: credential-provider-windows=none; windows-lane-test=none
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

A merge requires CI / required green on the exact PR head and every triggered deferred job successful (skip only for a false own path filter). MPR owns watching and merging. Any changed head needs its own gate/clearance. This record neither merges nor clears an operator hold.

## Retained primary evidence

Full gate-context-snapshot.json retained: 65 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/gate-context-snapshot.json; SHA256 0504a8527c126ef292b923d99d3ecb5f6d1b189a13feeaa800e94975fcc42ca6.
Full failure-attribution.json retained: 41 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/failure-attribution.json; SHA256 02cbf2ff175e77ff9522ee90ab8b9d40b4d7e9215773af6813f0ba4474e56553.
Full failure-diff-boundary-proof.json retained: 32 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/failure-diff-boundary-proof.json; SHA256 2e16573a5a04de7c6a4127f9f592e555035e67babd20c1880e0b23a25c0a9ea0.
Full failure-site-ownership.txt retained: 1 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/failure-site-ownership.txt; SHA256 f325a33b128895f290a6b9ba2562ff1336fb2a744cb6ce5323418bdde5c77084.
Full failing-test-integration-import-closure.txt retained: 70 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/failing-test-integration-import-closure.txt; SHA256 b494ac812e9141f9c0e4ccbd02896e2d7751b6c3e82aabe11838e8b684560a86.
Full remote-named-failures-verify.txt retained: 1 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/remote-named-failures-verify.txt; SHA256 19eaf43821a7660ec323a87c8457bf74823beb296c39f5e01aa8a683aa50f061.
Full ga-dam21ir0.json retained: 105 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ga-dam21ir0.json; SHA256 d00d55c2f345a9fcf9392ed6af3b78c2504564d585f88d3e6874816f6b402998.
Full ga-dam21ir0-comments.json retained: 100 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ga-dam21ir0-comments.json; SHA256 cf83f6fb39cd78aeed742f10a708a6665d7ded05ea1efe48beb596b6ef6d8b23.
Full blocking-condition-fixes-all-status.json retained: 46 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/blocking-condition-fixes-all-status.json; SHA256 54c38b145d361893f0657718184b4d32485120969c4df83a21a8c85eb0d4a344.
Full bead-before-claim.json retained: 30 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/bead-before-claim.json; SHA256 3edc9252e1341d776ac7145ffae2c2c39b970ec410a5a8cfb28423ee1f9a7014.
Full ga-8gzeog7b.json retained: 77 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ga-8gzeog7b.json; SHA256 19a1192759d887da96abfea9cd9369cfda151b396d3b2d1772493f48f9bf95ea.
Full ga-1n3oiqd7.json retained: 39 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ga-1n3oiqd7.json; SHA256 047bc23ac30f29d748e45a3d5846ca7a09b95c03648f5c20e14e1d3099041484.
Full review-source-proof.json retained: 10 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/review-source-proof.json; SHA256 4fb1b80cd9591a78a6642db4c2e1ef55d374234e42328aa10265b41cc3916183.
Full team-source-provenance.json retained: 21 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/team-source-provenance.json; SHA256 58177abeb7de6563472945edbb0fe032e22553f72e246efd3313aeea278bf65d.
Full bd-user-config-source-proof.json retained: 8 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/bd-user-config-source-proof.json; SHA256 b2691768a6e71b800db7f89f63053e7369d350e41d7e95574e38d0a2af67c6bd.
Full bd-pinned-user-config-path.go.txt retained: 132 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/bd-pinned-user-config-path.go.txt; SHA256 48152671322793890fd7f4781333a22e75c8fef0d0afe0fbce68ed9d2c38e9d5.
Full acceptance-inspection.json retained: 51 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/acceptance-inspection.json; SHA256 23533cb0730f45bc1443c7e939859f8809543f2f01668d90c1c66ae9d0dce785.
Full pr-open-instruction-audit.json retained: 10 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/pr-open-instruction-audit.json; SHA256 dd5393a904b7787899638494d6f4a3107d8ac0409a85e15fcabbb88882d476b9.
Full public-scope-draft-proof.json retained: 15 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/public-scope-draft-proof.json; SHA256 bf3731160b434b89b17f80db1229852f33bd47176327b0eb08ff307f3aedfd44.
Full pr-body.md retained: 23 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/pr-body.md; SHA256 4dd7afa5d9f1ce899ae86edf04bcff7cbff2c413fdcd035b4b04dac855c2b05b.
Full manifest-resolution.json retained: 11 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/manifest-resolution.json; SHA256 a8a22f852874b35a12af55e3226fc0be405e0c1e28b3d0ff9259349cedeab4a8.
Full preflight-commit-pulls.json retained: 1 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/preflight-commit-pulls.json; SHA256 37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570.
Full owned.txt retained: 1 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/owned.txt; SHA256 1f3a95b2050d6c3c53af74037c89329e08d7c097702b2b605644589ea82ac436.
Full owned-explain.txt retained: 8 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/owned-explain.txt; SHA256 8562f5e7b3063eb5d8cee259f7871ce86700ad53e20f254f9169255c308847d3.
Full guard-tests.txt retained: 1 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/guard-tests.txt; SHA256 fb8917096732b283b91c6fb1a7c1c7207ea3982cf181aa0513198356c28f5b5f.
Full package-case-binding.json retained: 488 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/package-case-binding.json; SHA256 462ed87b83266e55f843dd6ab43438dee0d2f9b226d17d8bbd6979664ccac790.
Full test-evidence-canonical.txt retained: 8 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/test-evidence-canonical.txt; SHA256 e68a5ec3866845cd9fd2c240b3e620e428a5d3ad7541b86aa6b40529a6b5703e.
Full test-evidence-guards.txt retained: 8 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/test-evidence-guards.txt; SHA256 c8a90cd03c1d214ccf1d8aa0cfbf02ea681f3c95e47feb6fa981df238ebf3eab.
Full canonical-command-ledger.json retained: 27 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/canonical-command-ledger.json; SHA256 f64c334ce989c1c3744320b200b245e9aaa74e1a9cae32d96f7822ba16fe5537.
Full lane-case-counts.json retained: 20 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/lane-case-counts.json; SHA256 46298043cc5e9c9c3c4386c8aca7a7f568a99f9e803727d27bc67708f6937a3a.
Full all-retained-raw-log-manifest.json retained: 3042 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/all-retained-raw-log-manifest.json; SHA256 9433841d00e3db8565dddaacca875628623ccb7e59bf3ae8ebfabc1d5a4fb109.
Full floor-log-retention-map.json retained: 86 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/floor-log-retention-map.json; SHA256 dd2400c70d3403e43febc06c3e9ce3232d5b3c9035a62f04c447ec1b3649d1ff.
Full latency-owned-intersection.json retained: 11 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/latency-owned-intersection.json; SHA256 8cf4efca37ab805cf812e9df5531449a55cfbf0bba3e263044c5767661c611ac.
Full skip-audit-summary.json retained: 30 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/skip-audit-summary.json; SHA256 4f6cee300be35b849b9f33eea1a945fe2ce3f3d3fdc0f0122fcd90afcc7c5b3e.
Full skip-sites-merged.txt retained: 319 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/skip-sites-merged.txt; SHA256 09dacd3e5af35e089a55deb3fee47d4afa60db21104411b3696d29688e866e85.
Full floor-skip-sites-merged.txt retained: 47 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full base-skip-results.json retained: 1 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/base-skip-results.json; SHA256 37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570.
Full base-skip-plan-final.json retained: 1 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/base-skip-plan-final.json; SHA256 37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570.
Full comparison-normalization-note.txt retained: 1 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/comparison-normalization-note.txt; SHA256 fcf33dfbe13c2354bf0e1b063f9fb422747a46cee00b7420bceff2b81457b345.
Full c6-output.txt retained: 119 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/c6-output.txt; SHA256 55b5be1eacbdcd51ddedd48e41c61f815f404331290a93012ef553508d74d99b.
Full c6-prelaunch-classification.json retained: 22 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/c6-prelaunch-classification.json; SHA256 e4cacafa7ba2a434eb9541f9542046062773b4622f211dca484e24daa6c5680d.
Full fast-format.log retained: 13 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/fast-format.log; SHA256 d42609ed9cbeed8f1741ac4757bc29d2a687f9c76cc39f788e0689e4ee38d66f.
Full fast-policy.log retained: 119 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/fast-policy.log; SHA256 5171dc031359e771ce3e49a326faac3cfd4c90e46b4d6ffcaa46ac10e67be475.
Full fast-drift.log retained: 61 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/fast-drift.log; SHA256 249af0ccd546a9ba264e184e084f9158567784ebbfd266676d9a101b19f3b769.
Full fast-complexity.log retained: 15 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/fast-complexity.log; SHA256 58288099eecb591a5a53958312387950c2f792210a92d1cfef495b3ed3f7078c.
Full fast-runtime.log retained: 21 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/fast-runtime.log; SHA256 846f73febb1b7b100557364fb0f087e42b97bf6e27d0f56257622bc43e04308b.
Full complexity-results.json retained: 19 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/complexity-results.json; SHA256 d45cf268d91f9ae7f349897dd95da04b6e5104f07bf5b2d646211c3da71a1286.
Full complexity-base.log retained: 296 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/complexity-base.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-merge.log retained: 296 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/complexity-merge.log; SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90.
Full complexity-diff.log retained: 2 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/complexity-diff.log; SHA256 dc6834eb93a63dc1c7e4c5f0aa72fd8984ab23b4400bb96d56a86598161c2afc.
Full known-red-precheck.json retained: 21 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/known-red-precheck.json; SHA256 11492ae0c7f0a9a7a7b98af45b9cb956e731d1f546cab1fecfc1b353032db76e.
Full heavy-classify.txt retained: 2 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/heavy-classify.txt; SHA256 63e4b5b931f4148fd9fae82ac652db05ecaf72baeb0b019a88deabed6225ef75.
Full deploy-test-mode.txt retained: 1 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/deploy-test-mode.txt; SHA256 d390373c289bd56b396da563cbd849c64e8551b0c31d9d7740eec5ff403f4464.
Full ancestry-scope-receipt.json retained: 12 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ancestry-scope-receipt.json; SHA256 b27ab52ed26bc80c51a41a91ca436b46f397b6be3a1f4d06941f0fcab80db529.
Full ci-required-accounting-retained.json retained: 127 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ci-required-accounting-retained.json; SHA256 8d8ca548ce9ad9d92c3fb19194d96c3095eb470b2609a72604d96bb99af429db.
Full ci-required-closure.json retained: 14 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ci-required-closure.json; SHA256 7a20e6a56d24efe3f9f8f25273188cd5f969fa00b60b86dd32a4f5263d7158b4.
Full ci-required-credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ci-required-credential-windows-reach.json; SHA256 03692d1e4dbea29032df369502e201140eba18c77da61d845aa2a9e6b448e203.
Full ci-required-windows-native-reach.json retained: 168 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ci-required-windows-native-reach.json; SHA256 e0527cdde814623534b36f8bcf52430fb9fbd3c2f00b01295844e57bece179d1.
Full ci-required-retained-manifest.json retained: 140 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/ci-required-retained-manifest.json; SHA256 fd52b4b49c7a2c36c708fce5810a354888cb3213064430995d2a96ac0aa8e6ef.
Full all-remote-skip-inventory.json retained: 5528 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/all-remote-skip-inventory.json; SHA256 45953fa9f41bff37e52f07dc70834e5d85c9491da61e8dddcfb428232ef61549.
Full floor-skip-reasons.json retained: 520 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/floor-skip-reasons.json; SHA256 aded8ece86c022851652c3559d97c2d148d4700ff10ec04502b80162ea9f0a34.
Full skip-reach.json retained: 17 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/skip-reach.json; SHA256 6bbdc0a86c77222153c97ee6014a526a856618b57ff890955f96555d6e0faa4d.
Full skip-adjacent-site-recoveries.json retained: 1 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/skip-adjacent-site-recoveries.json; SHA256 37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570.
Full bound-guards-test-acceptance-receipt.json retained: 253 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/bound-guards-test-acceptance-receipt.json; SHA256 d1de053d23a94d1c753184ab35c7bfbc558ca9ffb64239b42d75085618943d5c.
Full bound-owned-test-acceptance-receipt.json retained: 253 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/bound-owned-test-acceptance-receipt.json; SHA256 50c840ee447040ee5ff4626d9a72a11ed5f8b3574097780fb617ad0efee7a218.
Full gc-build-reaper-precondition-before-ci-runner-policy.json retained: 17 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/gc-build-reaper-precondition-before-ci-runner-policy.json; SHA256 559fecf1988d65a2c2c060003b11e52506a2fe80ccec8e423868f9d2337781f3.
Full gc-build-reaper-precondition-before-ci-windows-lane.json retained: 17 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/gc-build-reaper-precondition-before-ci-windows-lane.json; SHA256 c389dfbda1f313ec8ba3cccaa1d4fdc049c090f521524be91e9153af3d21e4cc.
Full gc-build-reaper-precondition-before-complexity-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/gc-build-reaper-precondition-before-complexity-lane.json; SHA256 74e03464d33a1de49efb1c0501d5cbc18e878c5f8e63a000537a2f92d4560d52.
Full gc-build-reaper-precondition-before-criterion-six.json retained: 18 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/gc-build-reaper-precondition-before-criterion-six.json; SHA256 c74404d4d6fec6d20bf8afb30ef44adea69b35320ccbf08ff43cd0737d267265.
Full gc-build-reaper-precondition-before-criterion-three.json retained: 18 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/gc-build-reaper-precondition-before-criterion-three.json; SHA256 50a9b6649ce4c85a656a24809e7ade0e4782139743e10b0c7a5bdabb7eee1b73.
Full gc-build-reaper-precondition-before-drift-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/gc-build-reaper-precondition-before-drift-lane.json; SHA256 b7e70bd84f3bdd534badb234d68b59bddb34c2b24eb9def5a350965bb87443f9.
Full gc-build-reaper-precondition-before-format-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/gc-build-reaper-precondition-before-format-lane.json; SHA256 21dd5708cd37af78fd66a61593eaf53594390b97f5b3130b43f59c1402ea9f66.
Full gc-build-reaper-precondition-before-policy-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/gc-build-reaper-precondition-before-policy-lane.json; SHA256 88b346d29ce7b6a23dd2f3641299cf3319879561e1db84fd3e3d1a41fe810e99.
Full gc-build-reaper-precondition-before-publish.json retained: 18 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/gc-build-reaper-precondition-before-publish.json; SHA256 bef031a5c6dfb968f21c4d9ca6abf1c30e3e33c93a54742f744935fe8635bc52.
Full gc-build-reaper-precondition-before-runtime-lane.json retained: 18 lines; /var/tmp/gc-gate-ga-1parydil-7uj2cj0k/gc-build-reaper-precondition-before-runtime-lane.json; SHA256 64565458d5e53078afa760c78d278292d39ab36c15220f9819d0867c8f5dc26d.
Full Canonical execution receipt retained: 6255 lines; /var/tmp/gc-heavy-gate/runs/ga-1parydil.c3/evidence/execution.json; SHA256 6a53d0544ed569b063557d74d21dd0a923cde2bd497ffb8c572564059b674094.
