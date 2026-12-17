# Release gate: deterministic response-cache time

**Verdict:** **PASS**

PR-open clearance. Merge remains with MPR after required CI and deferred native jobs pass on the exact published head.

| Field | Evidence |
|---|---|
| Deploy / build / review | ga-86o8jpdb / ga-bf4adfoo / ga-bccvrpyn |
| Reviewed source | eb8c9747f0cf6e7d385963d17e2cfc5745d13e5b |
| Pinned base | 398752eede83b25208aba217f87c767ca1774e40 |
| Canonical clean merge | 6d8f74731ad7cc64786480dd271109fc7d4d3ce6 |
| Mode / push remote | remote / fork (actual dry-run exit-status receipt) |
| Recorded | 2026-12-17T00:30:52.152951+00:00 |

merge_state: clean (origin/main@398752eede83b25208aba217f87c767ca1774e40); conflict files: none
gate_base_kind: current-tip
gate_base: 398752eede83b25208aba217f87c767ca1774e40
gate_head: eb8c9747f0cf6e7d385963d17e2cfc5745d13e5b
preflight: commit-to-PR lookup returned []; no existing target PR.
review_carryover_verified: n/a (review PASS explicitly names this source)
No rebase, source rewrite or force-push. The builder branch is provenance only.

## Criteria

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Reviewed source | PASS | ga-bccvrpyn style/security/spec verdict PASS at the exact source above; no reviewer-added commit or carryover. |
| 2 | Acceptance | PASS | The reference patch matches modulo index lines; all six cases pass 50 ordinary and 20 strict iterations; both required mutations are detected; full API, dashboard checks and local preview pass. |
| 3 | Full CI-equivalent scope | PASS | Canonical valid=true/exit0; 594 main and 30 required strict fresh remote actions, native floor14/14; all required CI leaves accounted. Skip proofs below. |
| 4 | Review findings | PASS | No open HIGH, blocker or major findings. Prior reviewer environment contamination was not reused as gate evidence; this run used clean scratch views. |
| 5 | Final branch clean | PASS | Canonical scratch is clean. Publication guards require exact source plus only this committed gate record and empty tracked/untracked porcelain before push. |
| 6 | Merge recorded and build/vet | PASS | Hooks-off clean scratch merge at pinned base; full remote Bazel build //... and nogo exit0 (1531 targets). Fast policy/nogo also passes. |
| 7 | One theme | PASS | Per-server cache-clock injection, every cache time read, and one liveness regression test; eight API files, +45/-15. No independent feature, dependency or public SDK surface. |

## Acceptance and scope

The response-cache clock is per Server and unexported. Its only writer is the changed test; nil selects the wall clock. The test starts at the first instant of an hour bucket and advances 1 ms between reads, keeping the bucket hit distinct from the 1 ns bucket used by the floor case. Original assertions and expected values remain intact.

Every production responseCacheTimeBucket(time.Now()) call is gone; response_cache.go has one time.Now(), inside responseCacheNow, and no time.Since. Agent-list Started/BuildTime stays on the real clock. Cache keys, TTL values, rebuilding/freshness rules, retries, livenessClock, the frozen federation reference test and the other hour-bucket test bodies are unchanged. The sibling test conversions remain follow-up ga-9f8spf0u.

TDD disclosure: RED was observed as the expected missing-field compilation failure, but the normal nogo pre-commit hook refused a standalone noncompiling RED commit. No hook bypass was used. RED has no invented SHA; test and implementation are together in GREEN eb8c9747f0cf6e7d385963d17e2cfc5745d13e5b (parent e660e7e8ef47970635d6e1530fe4a19c7b7d6d97). This gate independently executed the complete suite and the acceptance checks.

| Acceptance check | Observed result |
|---|---|
| Source and reference | Eight-file delivered patch equals investigator fix-v2.patch modulo index lines; code audit retained. |
| Ordinary repetition | Parent50 PASS; each of six subtests50 PASS; zero FAIL/SKIP. |
| Strict repetition | Parent20 PASS; each of six subtests20 PASS (120 child results); SPLIT-STRICT TESTS: PASS. |
| Bucket path disabled (M1) | Only time_bucket/suspended=true FAIL; five other children PASS. Expected negative-check result. |
| TTL floor disabled (M2) | Only ttl_floor/suspended=true FAIL; five other children PASS. Expected negative-check result. |
| Full API / make check | Complete canonical unit and integration targets passed; make -k check is the unit phase. |
| Dashboard | make dashboard-check and dashboard-build-npm exit0; local npm preview HTTP200 with HTML and script; preview shutdown independently verified by refused connection. |

Validation construction note: the first temporary M1 body left key/index unused, so nogo rejected it before any test ran. That attempt is retained separately. Only the temporary mutant parameter names were corrected to underscores; the valid M1/M2 observations above followed in new fresh views. The candidate, canonical suite, positive repetition observations and test expectations were unchanged. No candidate failure was attributed or waived.

Designated fix: ga-bf4adfoo remains stamped gc.fixes_tracker=ga-820kb367. The tracker and original held deploy are not released by this gate; real landing and their release rail come first. No workflow, build-budget or gate-round reset.

## Full test evidence

test_cmd: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.7_scv328 --base 398752eede83b25208aba217f87c767ca1774e40 --bead-json /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/bead-c3.json --owned /var/tmp/gc-heavy-gate/runs/ga-86o8jpdb.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-86o8jpdb.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: main plus native floor = 167325 PASS / 0 FAIL / 630 SKIP; split-strict separately = 21062 PASS / 385 expected-baseline FAIL / 155 SKIP.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-86o8jpdb.c3/evidence/remote/logs
split_strict_log_dir: /var/tmp/gc-heavy-gate/runs/ga-86o8jpdb.c3/evidence/remote/split-strict/logs
criterion3_valid: true
criterion3_evidence_commit: 8b3510607c09fbae7368b150c6f1ec520ae5bed5; PRE-launch UTC=2026-12-16T23:38:17.331215+00:00
waiver_ref: none
failure_attribution: none
heavy_mode: none; coverage_check: n/a
delta_gate: shadow/full; no manual narrowing
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only diff-owned test)

The wrapper is gascity PASS-THROUGH with pinned bd1.4.0 and inherited ambient environment; no scrubbed-container claim. Remote admission/pins/certificate, no-local-fallback audits and exact emitted commands are retained. The farm slot was released before the host floor. The 50/20 repetitions, mutations and focused BASE comparisons are supplementary evidence and do not stand in for full scope.

| Main phase | Fresh remote actions | Cache / retry / window errors |
|---|---|---|
| unit | 452 | 0 / 0 / 0 |
| acceptance | 26 | 0 / 0 / 0 |
| integration-packages | 98 | 0 / 0 / 0 |
| integration-full | 17 | 0 / 0 / 0 |
| integration-latency | 1 | 0 / 0 / 0 |

Required strict lane: 30 remote uncached first-attempt actions, workflow verdict step exit0; ratchet PASS, no new failing tests, no missing reports or combined-cap failure. The 385 raw Go failures are all in unchanged known-failures lists (cmd/gc: 280, internal/api: 105); none is a new/known-flaky failure or the changed test. They are recorded separately from the main suite and are neither a waiver nor 3a attribution.

Latency: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS.
floor_topup: complete,14 steps all exit0; native24 PASS/0 FAIL/16 SKIP included in main counts.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 7.38
run_max_load: 11.35
run_mean_load: 10.23
run_readings: 7

diff_tests_executed:

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-86o8jpdb.c3/evidence/remote/logs logs=608 logs_with_results=536
test_counts: PASS=167325 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed:
  TestCachedStatusOfASuspendedCityReportsNoCacheAge PASS (integration-packages-63c7d97723fb0dfb0c24.log, unit-753c0e3c761abb7535f5.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
```

The same changed parent and all six children also PASS in the required strict lane; its raw-count reader and by-name result are retained separately.

## Fast lane and build

Criterion6: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-step-run.py --threshold15 --max-wait1800 --poll-interval20 -- isolated-test-run.sh --bead ga-86o8jpdb -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0. Farm classification required no host wait. Build/nogo,1531 targets,183.103s elapsed/155.40s critical; raw log retained.

All fast checks ran before runtime setup or suite launch, each in its own fresh view through load threshold15/maxwait1800, isolation and gate-base.sh run. TESTING.md is unchanged from the previously read base; docs/PROJECT_MANIFEST.md is absent, so the supplied protocol, canonical Makefile/TESTING and actual workflows define scope.

format_lane: PASS (exit0)
```text
#!/usr/bin/env bash
set -euo pipefail
/home/jaword/projects/gc-management/packs/actual/all/scripts/run-pinned-lint.sh -- make fmt-check
```

policy_lane: PASS (exit0)
```text
#!/usr/bin/env bash
set -euo pipefail
timeout -k 1 10 /home/jaword/projects/gc-management/packs/gastown/scripts/rbe-local-rc.sh "$PWD"
make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'
make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks
```

drift_lane: PASS (exit0)
```text
#!/usr/bin/env bash
set -euo pipefail
timeout -k 1 10 /home/jaword/projects/gc-management/packs/gastown/scripts/rbe-local-rc.sh "$PWD"
BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync || exit 70
git diff --exit-code || { git status --short >&2; exit 1; }
```

complexity_lane: PASS (exit0)
```text
#!/usr/bin/env bash
set -euo pipefail
python3 /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/complexity-check.py
```

Complexity zero-growth(ii): base and merge literal checks exit2 with byte-identical output SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90; pinned-base diff exit0, no new/regressed/deleted function. No baseline edit, attribution or waiver.

known_red_precheck: exit0/proceed fix-carrying, designated ga-bf4adfoo -> ga-820kb367; no separate known-red run.

## Skip proofs

skip_justification: All320 remote source sites and47 native sites are UNCHANGED and outside the owned test body; unresolved0. Remote inventories are614 main plus198 strict nested rows; floor74 nested rows (top-level counts above are a different denominator). The only shared hunk is the comment before the owned API test. Full test-binary .Deps reach was computed under unit/integration/acceptance tags and projected to that package; raw projections are retained. Every reached skipped parent has a same-name pinned-base comparison with the same phase/target/environment, all 7 compare-skips results exit0/pre-existing. Unreached binaries import no shared-hunk package. These unchanged gates concern optional live services/process fixtures, platform/runtime capability or explicit test modes; no skipped behavior is claimed as executed.

One parallel-output diagnostic was detached from its test by the inventory collector. The literal adjacent raw lines for internal/dispatch TestCrashInjectionCallBudgetMolecule/fail recover call_budget_test.go:537 and its explicit skip reason. Its source is unchanged and the binary cannot import the changed API package. The recovery sidecar retains log path/line numbers; canonical receipts and logs were not rewritten.

| Comparison | Phase / target | Exit / compare | Verdict |
|---|---|---|---|
| 0 | integration-packages / //cmd/gc:gc_test | 0 / 0 | COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 1 | split-strict / //cmd/gc:gc_split_strict_test | 0 / 0 | COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 2 | split-strict / //internal/api:api_split_strict_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 3 | unit / //cmd/gc:gc_sim_exec_test | 0 / 0 | COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 4 | unit / //cmd/gc:gc_test | 0 / 0 | COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 5 | unit / //internal/api:api_test | 0 / 0 | COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |
| 6 | floor / cmd/gc | 0 / 0 | COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING |

Base proof command: bazel test --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --test_sharding_strategy=disabled --test_output=all --test_filter=^(selected_parent_names)$, with the phase tag and actual target. The native comparison reproduces its floor command and test_environment. All seven jobs were serial, fresh-view/load-gated/isolated; exact commands/scripts/names remain in the ledger.

Permitted normalization (raw logs unchanged):
```text
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a12)
```

## Required CI jobs

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.7_scv328 398752eede83b25208aba217f87c767ca1774e40 eb8c9747f0cf6e7d385963d17e2cfc5745d13e5b fork; workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.

| Job | Account | Evidence |
|---|---|---|
| changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.7_scv328 398752eede83b25208aba217f87c767ca1774e40 eb8c9747f0cf6e7d385963d17e2cfc5745d13e5b fork; exit0; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-required/closure.txt |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; every step exit0; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-required/runner-policy.log |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./...; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...; GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; every step exit0; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-required/windows-lane.log; analyzer step cwd=tools/nogo; valid Windows steps1/2 retained, local-driver cwd omission corrected only for unfinished analyzer/Darwin steps; original invalid invocation retained separately |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR; resolved blacksmith-4vcpu-windows-2025; own test-binary reach none; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-required/windows-native-reach.json |

windows_reach: credential-provider-windows=none (official helper exit0); windows-lane-test=none (own conservative Windows default/integration test-binary closure)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

Each non-Linux job has its own roots/reach computation. Cross-compilation proves build compatibility. The actual deferred runtime job and CI / required must pass on the PR head before merge.

## Compact canonical receipt

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-86o8jpdb.c3/evidence/remote","gate_base":"398752eede83b25208aba217f87c767ca1774e40","gate_head":"eb8c9747f0cf6e7d385963d17e2cfc5745d13e5b","admission":{"class":"remote","floor_gib":25.0,"free_gib":50.1257209777832,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"398752eede83b25208aba217f87c767ca1774e40","head":"eb8c9747f0cf6e7d385963d17e2cfc5745d13e5b","merge":"6d8f74731ad7cc64786480dd271109fc7d4d3ce6","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"ab2ff5ce46dda3f2060457a03ba746a067f6bddcbac630f03086c06088fc2813"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches internal/api/cache_liveness_test.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1426.71},"farm_test_seconds":14739.332,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":58.09,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=60.41 load5=67.34 load15=38.38 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=43.34 load5=62.99 load15=37.57 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=43.34 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.10 59.15 36.85 5/926 41199"],"window":{"readings":5,"max_load1":"43.34","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43739}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-86o8jpdb.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":7.38,"run_max_load":11.35,"run_mean_load":10.23,"run_readings":7,"wait_first_load":7.38,"wait_max_load":7.38,"wait_mean_load":7.38,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":219990}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":167325,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestCachedStatusOfASuspendedCityReportsNoCacheAge PASS (integration-packages-63c7d97723fb0dfb0c24.log, unit-753c0e3c761abb7535f5.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

## Retained evidence

Full canonical execution retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-86o8jpdb.c3/evidence/execution.json; SHA256 520470ff788fb6c11bb6daf8603c8b22d09bd13302b764bfbb08dcde48b9fb61.
Full canonical emitted commands retained: 7 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/canonical-command-output.log; SHA256 e3ad8aa2030b0205da8268464c55ebddffc2658b6cb1068c1a9a2d7b2fa91e8d.
Full main kept-log reader retained: 7 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/test-evidence-canonical.txt; SHA256 7d3e1d236aa9ea419ecedf76ec38b2d6852a0c3987686b4b81bb372934629929.
Full strict raw counts and owned result retained: 57 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/test-evidence-split-strict.txt; SHA256 f9370e0971534b3eb9e332cb11243624264b709ed82decf8aeb323ad14296e4a.
Full strict baseline audit retained: 405 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/strict-baseline-audit.json; SHA256 342d58da26e1578bc640f93ec501d175a7f29b8a99037a001748bdc7a861b812.
Full acceptance code audit retained: 54 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-code-audit.json; SHA256 81934134104a5708d84c9b053d808a911e0517e48eb85badc06dddef7feecc4e.
Full mutation construction diagnosis retained: 11 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/mutation-construction-diagnosis.json; SHA256 348c9cacadfae83cfca37a291a3cd581207fd56bb67eababd05d3d0948c41070.
Full rejected mutation construction retained: 55 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-M1-construction-nogo.log; SHA256 d040796b0bdfeb5685107eb01015fc61c5f1bddbae11f37f300c9a117ccadc25.
Full dashboard preview shutdown retained: 5 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/dashboard-preview-cleanup-verified.json; SHA256 fb89db9374374c7c24d9243e1c6da163c22a8a3910a43cce642222531a9d0b08.
Full remote skip inventory retained: 7310 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/all-remote-skip-inventory.json; SHA256 fde00ed6436ae7c6d659f72cb658345d2746948376fb2b50d61949ceaee5d396.
Full remote source sites retained: 320 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/skip-sites-merged.txt; SHA256 11b76ee4a93e4f977bb1aac0577c1c0e5acbd1aeaedf42e08b6d06a27f031fc9.
Full adjacent raw skip diagnostic retained: 10 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/skip-adjacent-site-recoveries.json; SHA256 9d73e4052176ee33c00d3ecdb6fb1159a95c334a04b065e25b97ae0d2dedfa60.
Full native skip inventory retained: 520 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/floor-skip-reasons.json; SHA256 86fbb5d713dde87c20d021c1b9aeaaab2153a3b7a68efe4c12780c838cdc2100.
Full native source sites retained: 47 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/floor-skip-sites-merged.txt; SHA256 8e065dc03bc38bd742ed5bffe379cd24b132b666c2b803e6e2f6f7bf9453aa37.
Full shared ownership explain retained: 23 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/diff-owned-explain.txt; SHA256 29c61724778d97636e94edb911558b9094f242a2b8f7119bf16ed2b86e9a036d.
Full test-binary import reach retained: 77 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/skip-reach.json; SHA256 753a12648b2e99c350555d843f9dfa9171a597d025b74dab9979b60f787d2428.
Full unit import projection retained: 2635 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/skip-import-unit.tsv; SHA256 95373d2b6e2489709909b4ae5cc0799e0006fca12487880c45112084a94101ef.
Full integration import projection retained: 2642 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/skip-import-integration.tsv; SHA256 8e894e08f5429c2838c1b4b42b99abbd18df8514b7639a71df691fa94b01288d.
Full acceptance import projection retained: 2635 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/skip-import-acceptance.tsv; SHA256 95373d2b6e2489709909b4ae5cc0799e0006fca12487880c45112084a94101ef.
Full base comparison plan retained: 543 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/base-skip-plan-final.json; SHA256 5969ac1815a18e50c0697f292bd221622fb38a40fb6402b58d4c6d99a35de812.
Full base comparison results retained: 198 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/base-skip-results.json; SHA256 f2d2dddc6b4c0aa5dd7a11935a608c8344d4b2fc187bf6d72dab4129880d82ea.
Full base command ledger retained: 177 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/base-skip-command-ledger.json; SHA256 ef85babcc3a2482245708599e629e6d498247b63f4533c878eb5a638f220ba50.
Full complexity scores retained: 19 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/complexity-results.json; SHA256 7e70e3f417c1119a7ecca1490065aa6207c64afd3fa53e135a4dc32c562db765.
Full criterion6 build retained: 153 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/c6-output.txt; SHA256 3e0bce214d354a6731dbf40d7a882777ecd7ff8de340c637ae6b75d943b96bd3.
Full acceptance repeat50 retained: 60 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-repeat50.json; SHA256 260b271cc6e413c19bda104a2443093eb900ee87842deb665d19db09054a3bd5.
Full acceptance strict20 retained: 60 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-strict20.json; SHA256 bfa82e197cee941e4dc5ce265c1dbeafe325c7f6c299b37e8a8dbe54bde61f8e.
Full acceptance M1 retained: 61 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-M1.json; SHA256 7a1c0781a12e85983bec365239f0b239e9c641d64377d55d9b78f1e49a402fd7.
Full acceptance M2 retained: 61 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-M2.json; SHA256 3464568d8095e31526aa75aa4c887204a1863bb6a0f73db665c5b4c5cba6fb12.
Full acceptance dashboard retained: 57 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-dashboard.json; SHA256 0a761fbaf2a7fcb7923a3eca54e5779185dfaf52d5612d9ceb7ba70cd222456d.
Full acceptance log repeat50 retained: 2003 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-repeat50.log; SHA256 ebfcfb5edf1f6174c8636290be0e7d34c7e071b77249888c461048e51f758d9c.
Full acceptance log strict20 retained: 701 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-strict20.log; SHA256 a3e7be0a5986a919947873e2410eef6c28da8d1098400ecf6c45b39ed3909ea5.
Full acceptance log M1 retained: 105 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-M1.log; SHA256 b3a44db9737a2abada7e16ca6186d717c4e0bf5c4c352bcdfa870a40d587971f.
Full acceptance log M2 retained: 103 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-M2.log; SHA256 e9219221bfb000c45e8496187165bd3585e12347c52c0bfcbc7a4c3e4e3c451c.
Full acceptance log dashboard-check retained: 89 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-dashboard-check.log; SHA256 811d4ad0c0c6f79ec573b85d3a1adfdf1d055086aa42d4536339560ee1b2f339.
Full acceptance log dashboard-build-npm retained: 79 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-dashboard-build-npm.log; SHA256 6d0e4428746d470dd10ad592c609953bf9ef91669ba06f71ceeedd70578a1bb1.
Full acceptance log dashboard-preview retained: 12 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/acceptance-dashboard-preview.log; SHA256 6c7e780f710b47d2ba0ee1825c03938478f8ad784a5493099e7c1d807012710b.
Full fast format retained: 13 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/fast-format.log; SHA256 79dbefeb72dc5889b42b4da0a05e67f9bb06b63d6cfe282dcc17f1454506c70e.
Full fast policy retained: 116 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/fast-policy.log; SHA256 a6cb1b8f822c7180488f864cf9310ce51292424b0fdb7f3b05ba056d94307b20.
Full fast drift retained: 58 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/fast-drift.log; SHA256 311804ff83653aa6bb0d202e98e622d3b4df623a55bdc7db85429349fff9fcfd.
Full fast complexity retained: 15 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/fast-complexity.log; SHA256 8b6a7038da66c115bde0dad7a4b8cb6094c817b3ed830b8ccd4472c28123ca83.
Full CI working-directory invocation diagnosis retained: 27 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-working-directory-diagnosis.json; SHA256 1aea194821d23beced6a2e6f324c665f6a3c1cfb1562b20fdc150ee0b01a44a7.
Full CI original Windows steps retained: 26 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-windows-lane-original-steps.json; SHA256 36cd5b40b9a31bb81458c7555f02e5e848c8ff7e649f135c3353f76a7122ab8e.
Full CI rejected working-directory invocation retained: 270 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-windows-lane-invocation-cwd-error.log; SHA256 52bda9f41b240b5e44f7f0be7a0add907d657317992b7ff5f46501b8ffac979d.
Full CI accounting.json retained: 90 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-accounting.json; SHA256 103dc7daa3e047d341235985bdbd7737e144bdbaaf764641da040e8e4796819b.
Full CI closure.txt retained: 17 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-closure.txt; SHA256 f0a2724c483ca14b0848fe85c5520f00caaf94741007002b1c0f5cff577b4d4e.
Full CI windows-native-reach.json retained: 203 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-windows-native-reach.json; SHA256 5fb2516c99fa65aecf66e64a831fcbb7dbbc9d19d79647b79f00bd75a64b7d94.
Full CI credential-windows-reach.json retained: 11 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-credential-windows-reach.json; SHA256 64030fc7304c266fb41742573dc3481c5794c461e571980501bd215e580957d7.
Full CI runner-policy.log retained: 14 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-runner-policy.log; SHA256 3803fd0723aef1de3f040f1c92aae4d740eaf0b7c529f4ac69ab1106483df479.
Full CI windows-lane.log retained: 557 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/ci-windows-lane.log; SHA256 277f789d33233208295d6a5a8da5f6ab5aaacd81ab17a8479f7fd746d1a2df97.
Full base comparison job 0 retained: 75 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/base-skip-job-0-compare.txt; SHA256 3747ab1e1e2c48e636f26695d89a823a16aefe1f34ff5af1b1a9b26027d35744.
Full base comparison job 1 retained: 196 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/base-skip-job-1-compare.txt; SHA256 dc5d4ae2c8cf64006cce847179e6481c57f975fe3b901b4e8ece02725a0991be.
Full base comparison job 2 retained: 4 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/base-skip-job-2-compare.txt; SHA256 8825dbd490bfae1b2fc5034c93a566851245d4116ce146446ea7028a824be4e9.
Full base comparison job 3 retained: 5 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/base-skip-job-3-compare.txt; SHA256 3d397bc7e44176c97685a79878ecce7dc48835491c501d5224a928a976b0b973.
Full base comparison job 4 retained: 196 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/base-skip-job-4-compare.txt; SHA256 a30524da56df860dcf23b97a9387321aaf7499e9454a22aacb65c2ce0479b749.
Full base comparison job 5 retained: 4 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/base-skip-job-5-compare.txt; SHA256 8825dbd490bfae1b2fc5034c93a566851245d4116ce146446ea7028a824be4e9.
Full base comparison job 6 retained: 37 lines; /var/tmp/gc-gate-ga-86o8jpdb-7ip5iemk/base-skip-job-6-compare.txt; SHA256 20718ca174b4326e6dd20863f0f9837d3b040471accf063729bc34d9f9935a52.

Only this record is committed above the reviewed source. Ten old role-branch gate drafts are hash-backed-up, excluded from this deploy and restored afterward. Source-presence, safe-target, record-size and official publication guards are required before pushing.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-86o8jpdb.c3/evidence
