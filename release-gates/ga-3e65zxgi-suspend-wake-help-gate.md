# Release gate: qualify suspend/wake help

**Verdict:** **PASS**

Bead: ga-3e65zxgi. Evaluated 2026-12-12T21:52:07.048965+00:00.
DEPLOY_MODE: remote. BASE_REF: origin/main. PUSH_REMOTE: fork (origin dry-run exit1; fork exists).
Reviewed source: 8def3fa16e5a8e87f3a88942776f5e936b1a8b1b. Review ga-9naxv905 PASS on this exact source; build ga-bcsbl4wk. Builder branch is provenance only.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-9naxv905 style/security/spec findings and final verdict pass, exact reviewed source 8def3fa16e5a8e87f3a88942776f5e936b1a8b1b; no carryover substitution. |
| 2 | Acceptance met | PASS | AC1/2/3/6 independently verified below. AC4/5 are PR-publication obligations preserved for verification after the PR exists; this record does not claim they already happened. Later mayor ruling authorizes normal clearance/MPR handoff. |
| 3 | Tests and required lanes pass | PASS | Complete full-suite evidence: 166733 PASS, 0 FAIL, 627 SKIP; 591 fresh remote main results; 30 strict shards satisfy the workflow verdict; native floor14/14. Required CI leaves accounted below. |
| 4 | No open HIGH review findings | PASS | Zero HIGH findings; reviewer records no style/security/spec blockers. |
| 5 | Final source clean | PASS | Canonical merged checkout status empty after all tests/lanes. Writing lanes use fresh views. Only this gate receipt is added for publication; post-commit clean status is enforced before push. |
| 6 | Merge state and build | PASS | Clean canonical merge onto pinned origin/main; bazel build/vet of1531 targets succeeds, using remote execution; exact refs below. |
| 7 | Single feature theme | PASS | One reviewed commit, two coupled source/generated files, +10/-4; one suspend-help clarification. No runtime statement, test, build, policy or baseline change. |

merge_state: clean (origin/main@c73383fca1cfa103c65c23fa4189129e4eaa81a7; files: none).
gate_base_kind: current-tip.
gate_base: c73383fca1cfa103c65c23fa4189129e4eaa81a7.
gate_head: 8def3fa16e5a8e87f3a88942776f5e936b1a8b1b.
canonical_merge_commit: 29fd88916e56368826f448ad83586cacf4f8f73d.
merge_validation: clean merged tree built and tested; merge authority checks the current head and CI at merge time. No deployer rebase.
criterion6_command: gate-step-run.py -- isolated-test-run.sh --bead ga-3e65zxgi -- bazel build --config=remote-exec --noremote_local_fallback //...; exit0,1531 targets. /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/c6/units/gate.w1.stderr.log.

Acceptance verification:

- AC1: current merged cmd_session_wake.go:231-242 prints a runtime-keeps-running promise only when the wake is allowed. api_state_wake_refusal.go:90-111 refuses suspended city/rig/agent scopes. session_reconciler.go:1599-1610 and2886-2917 bypass undesired-wake grace for those operator holds. New help and generated reference state that qualification. Exact current-code trace: /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/ac1-current-code-trace.txt.
- AC2/6: byte comparison against pinned base proves the only changed Go bytes are one newSessionSuspendCmd Cobra Long raw string. The generated cli.md contains that exact string. Source and generated output share one commit; no executable statement or test changes. /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/prose-only-proof.json. gascity-docs skill applied; no regeneration edits made by the deployer.
- AC3: fast format, four shell policy guards, nogo, BUILD drift, genschema_in_sync_test and docsync_test all PASS before runtime/suite. Full suite independently prints generated files are fresh and TestCLIDocsFreshness PASS. /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/docs-full-suite-proof.txt. make check-hooks confirms .githooks active; the receipt commit runs that hook normally.
- AC3 complexity: shared rule(ii), zero growth vs pinned base. Base make complexity-check exit2 and merge exit2 are measured existing-baseline results, with the same293 offender rows byte-for-byte. No row worsens. COMPLEXITY_BASE_REF=c73383fca1cfa103c65c23fa4189129e4eaa81a7 make complexity-diff exits0 and prints exactly complexity: diff against c73383fca1cfa103c65c23fa4189129e4eaa81a7, then complexity: no threshold changes. Raw commands/stdout/stderr: /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/complexity-base.txt, complexity-merge.txt, complexity-diff.txt; structured proof complexity-verified.json. engdocs/complexity-baseline.json untouched; no resource or policy growth.
- Prose-only TDD exception is the mayor's recorded ruling(a): no new test or deliberately stale-docs commit. Existing-test red-before-regeneration and green-after-regeneration are review history, not reused as this gate's test evidence.
- AC4: PR body must thank and cc @rjgeng, linking https://github.com/gastownhall/gascity/pull/8599#issuecomment-7258548285. No source-thread read/reply by deployer. Later mayor decision2026-11-30 on build and mayor-created parent explicitly extends normal clearance/MPR landing to this C1 fix after PASS; original OPEN-PR-ONLY prose is superseded for that handoff. No deployer merge, auto-merge or review verdict.
- AC5: after real PR URL/head readback, append them to ga-bcsbl4wk, notify gascity/pm with root ga-9m0xtcnk, and return that same parent to PM intake only if released. Never clear an active PM claim or reopen a closed parent. PM owns the contributor reply. These side effects are recorded only after verification in bead notes.

Test evidence:

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-3e65zxgi GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.vnwVRF --base c73383fca1cfa103c65c23fa4189129e4eaa81a7 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/bead.json --owned /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/owned-platforms.tsv --run-dir /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/c3/evidence; detached; exit0.
test_cmd_scope: full-suite.
test_exec_mode: remote-exec; --config=ci, --nocache_test_results and --noremote_local_fallback on all five main phases.
test_counts: PASS=166733 FAIL=0 SKIP=627 over605 retained main/floor logs; top-level result rows, counted once per job, excluding nested subtests.
diff_tests_executed: none (no diff-owned tests); official gate-test-evidence.py returns ok: the diff owns no test. No test file has a diff hunk; no SHARED-HUNKS or HELPER-HUNKS. /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/owned-explain.txt and kept-test-evidence.txt.
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/c3/evidence/remote/logs; raw logs retained unchanged and read with gate-test-evidence.py. Strict logs separately retained at remote/split-strict/logs.
test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.vnwVRF/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'
gate_regime: 26ba0894bf2e5c2afa2ded0ebd967a78888c1902 (gc-management).
known_red_precheck: proceed reason=nothing-known-red; check-routed-test-rows green on this canonical tree. /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/known-red-precheck.txt.
heavy_mode: none; /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/heavy-classify.txt.
icu74: OK, loader sonames and recorded hashes verified; /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/icu74.txt.
runtime: existing rootless Podman API verified; DOCKER_HOST=unix:///run/user/1000/podman/podman.sock, TESTCONTAINERS_RYUK_DISABLED=true paired with BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1. No host provisioning or endpoint replacement.
admission: {"class":"remote","floor_gib":25.0,"free_gib":59.22499465942383,"waited_seconds":0.001,"cap":2}; disk preflight free59.2GiB >=25GiB.
native_floor: complete=true,14 steps, all exit0; load: {"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":9.03,"run_max_load":10.31,"run_mean_load":9.73,"run_readings":6,"wait_first_load":9.03,"wait_max_load":9.03,"wait_mean_load":9.03,"wait_readings":1,"read_errors":0}. Original floor-topup.json retained.
latency_leg: complete=true rc=0, TestGcBdLatencyBudget=PASS and TestGcSeatHookLatencyBudget=PASS, measured under a clear farm probe; original latency evidence retained.
split_strict: required=true result=pass,30 fresh remote shards,2 targets; workflow Split-strict verdicts step exit0 and both combined line-cap checks PASS (0 problems). Raw strict counts are separately PASS=21053 FAIL=385 SKIP=155; these expected baseline-failure lines are judged by the unchanged CI ratchet, not claimed as zero-failure test output. /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/c3/evidence/remote/split-strict/result.json and split-strict-verdicts.log; /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/strict-raw-evidence.txt.
delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"c73383fca1cfa103c65c23fa4189129e4eaa81a7","head":"8def3fa16e5a8e87f3a88942776f5e936b1a8b1b","merge":"29fd88916e56368826f448ad83586cacf4f8f73d","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"2ceab8e128ca9697e597aadf4ff003c2f0c7b6225de8056961edf0809902cbbd"}; full run, no affected-set narrowing.
failure_attribution: n/a; main suite/native steps have no failures, strict job's prescribed CI verdict passes. No waiver_ref or WAIVED criterion.

Fresh remote evidence (all results remote, attempt1, inside execution window; no local/remote test cache, retry or other strategy):

| Phase | Fresh results | Remote | Cache/other/retry | Window |
|---|---|---|---|---|
| unit | 451 | 451 | 0/0/0/0 | True |
| acceptance | 25 | 25 | 0/0/0/0 | True |
| integration-packages | 97 | 97 | 0/0/0/0 | True |
| integration-full | 17 | 17 | 0/0/0/0 | True |
| integration-latency | 1 | 1 | 0/0/0/0 | True |

skip_justification: all 883 skip events (including strict and nested events) resolve to 319 unchanged source sites, line_in_hunk=no and UNCHANGED. Zero unresolved sites or missing reasons. All191 distinct printed reasons were read: platform constraints, unit-vs-process lane selection, opt-in/live fixtures, unavailable tools/privileges/namespaces, provider capability/conditional-write shapes, storage/projection fixtures, harness helpers and tracked placeholders. None of the diff's static help-string bytes changes those predicates or inputs. No test body/shared helper changes, so no pinned-base skip rerun is owed by the shared/helper rule. Full reason/site/test mappings: /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/skip-audit.json, skip-all-sites.txt, skip-reasons.tsv; no raw log normalization or deletion.

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.vnwVRF c73383fca1cfa103c65c23fa4189129e4eaa81a7 8def3fa16e5a8e87f3a88942776f5e936b1a8b1b fork; exit0. Merged ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293. 6 LEAF jobs need a status; check is an aggregator. Original output /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/ci-required-closure.txt.
ci_required_accounting:
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/runner-policy.outputs python3 .github/workflows/scripts/runner_policy.py; exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/ci-runner/units/gate.w1.stdout.log.
- changes | LOCAL-PASS | ci_required_triggers.py classification below; exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/ci-required-closure.txt.
- windows-lane | LOCAL-PASS | Job literal Windows build/test-compilation, nogo Windows build/test-compilation, and Darwin build/test-compilation commands, serially; exit0; /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/ci-windows-lane.sh; /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/ci-windows/units/gate.w1.stdout.log.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual runner-policy output runner_windows=blacksmith-4vcpu-windows-2025; Linux gate host. Own native allowlists, selector and herdr test dependency closure=98 dirs, changed inputs=none; /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/windows-native-reach.json.
- pack-gate | NOT-TRIGGERED | tool row: NOT-TRIGGERED if: needs.changes.outputs.packs == 'true'; filter packs no match.
- credential-provider-windows | NOT-TRIGGERED | tool row: NOT-TRIGGERED if: needs.changes.outputs.credential_provider == 'true'; filter credential_provider no match.

windows_reach: windows-lane-test none, own Windows/cgo0 test dependency closure98 dirs (allowlists, Windows-only selector and herdr launch-shell leaf). It does not import cmd/gc. Credential-provider Windows job is NOT-TRIGGERED, not deferred; optional reach command exits0 with no changed input. Do not treat cross-compilation as native test execution.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.
merge_readiness: CI / required must be green on the exact current PR head, and deferred windows-lane-test must succeed (or be skipped only by its own false filter). The merge authority owns that check after handoff; this PASS permits PR publication.

Load-gated CI job evidence: runner-policy wait0 start9.49, threshold15; Windows/macOS compile job wait0 start9.67, max18.98, mean14.07,7 runtime readings, threshold15. Raw LOAD_GATE_SUMMARY and telemetry are retained in each service stderr. Both commands completed exit0.

Artifact root: /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi. Raw execution.json, all BEPs, per-job logs, native floor plan/results, skip audit, phase manifests and CI commands/results remain available. Canonical scratch is temporary; bundle its exact commit before cleanup. Publication must use the isolated mechanically derived branch, reviewed-source-presence guard, record-size guard and gate-publish helper; only this receipt is committed above the reviewed source.

prepush_evidence_index: byte-identical execution.json lookup snapshot /var/tmp/gc-heavy-gate/runs/ga-3e65zxgi.c3/evidence/execution.json; original run, logs and BEPs remain at /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/c3/evidence; no record fields rewritten. Hash manifest: /home/jaword/projects/gc-management/.gc/artifacts/ga-3e65zxgi-gate.6u0q8cbi/c3-evidence-index.json.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-3e65zxgi.c3/evidence
