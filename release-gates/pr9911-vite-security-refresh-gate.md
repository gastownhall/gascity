# PR9911 dependency-security refresh release gate

**Verdict:** **PASS**

- Evaluated: 2026-12-22T03:59:29.550906+00:00; deploy ga-1a6do1nk, build ga-728hiakj, review ga-ddafjhwf.
- Reviewed source: f4dfdf7ac77e52bcf417f3f1f9e36c22ddbb3858; independently resolved in this repository.
- Deploy mode: remote; same-PR9911 refresh, fork quad341/gascity; stamped original bead ga-br5efeow and branch deploy/ga-br5efeow-gate.
- Prior PR head: b4296fd9d8d8cda32758f910eac8cd2ff8453e2f; ancestor of reviewed source. Fast-forward only, no rebase/force-push.
- Gate base: 42e1c33bdd0595b5700827787f97ae66623b4c6d; materialized tested merge: 9eb930ac7878c47df15381b88c1f83fa855d5e7b.
- merge_state: clean (origin/main@42e1c33bdd0595b5700827787f97ae66623b4c6d); gate_base_kind: current-tip.
- merge_validation: clean merge tree built and tested; merge authority must enforce exact-head CI and docs/merge-time-guarantee.md if main advances.
- PASS authorizes publication only. Any MPR hold/publication guard must clear independently before pushing; this gate does not lift one.

| Criterion | Verdict | Evidence |
|---|---|---|
| 1 Review PASS | PASS | ga-ddafjhwf closed with verdict pass/deploy_commit f4dfdf7ac77e52bcf417f3f1f9e36c22ddbb3858, source resolved; single-pass policy, no carryover substituted. |
| 2 Scoped acceptance | PASS | Independent lock audit, five Python owner tests RED/GREEN, generated-proof nonvoid control, dashboard checks and manual serve. Zero-row scanner item3 is owner-descoped, NOT delivered; explicit remaining findings below. |
| 3 Tests and required-CI accounting | PASS | Full-scope remote suite, acceptance, integration, latency, required strict lane and native floor all pass; six leaf jobs fully accounted below. |
| 4 Review findings | PASS | No unresolved HIGH review finding in ga-ddafjhwf. Five known scan rows are explicitly retained and owner-descoped, not claimed fixed. |
| 5 Clean final branch | PASS | Reviewed source and validation tree clean before gate record; publication requires only this record committed with active hooks and git status clean. |
| 6 Merge state/build | PASS | Clean merge 9eb930ac7878c47df15381b88c1f83fa855d5e7b; bazel build --config=remote-exec --noremote_local_fallback //... exit0,1532 targets,102.696s; nogo included. |
| 7 One feature theme | PASS | Dependency-security floors and regenerated dashboard distribution for existing PR9911. Historical commits verified against the bound PR; no independent feature bundled. |

Scoped acceptance and security residuals:

- Done-when1: five Python tests pass by name at tested merge; actual RED9265cc49f94831bc53959167aa3819a61f41750c runs5, two expected vite7.3.7<7.3.8 failures,0 errors/skips, Bazel exit3. Corrected standard unittest module runner under supplemental bazel test gives named evidence without changing source. Full-suite target //tools/bazel/rules:lockfile_security_floors_test also passes. Proof: /var/tmp/gc-heavy-gate/runs/ga-1a6do1nk.c3/proof/python-floors/.
- Owner names: test_below_floor_flags_only_low_copies; test_every_listed_lockfile_exists; test_package_lock_floors; test_pnpm_lock_floors; test_version_key_orders_semver. No Go-owned tests.
- Done-when2: compared with prior PR head, only manifest change is Vite lower bound ^7.3.8; npm lock only version move vite7.3.7->7.3.8; pnpm Vite keys/peer suffixes/integrity match. No libc fields removed; contrib trees unchanged. Proof: proof/context/lock-audit.json and pnpm-refresh.diff.
- Done-when3: NOT MET, owner-descoped by mayor messages gcg-39198721 and gcg-39213057, both independently peek-verified. Follow-up ga-5vmpnfpi builds after9911 merges. No waiver_ref and no zero-findings claim.
- Fresh exact CI osv-scanner2.7.0 binary SHA256160c6253e2922e9e0a6a9771c5c4c40a4b3c6090b34a3cdd5e80c96cc2e4218b verified; JSON/SARIF scans plus security_scan_gate.py exit1 with exactly5 blocking rows, no Vite row, no new row. Package versions present at gate base. Proof: proof/security-scan/residual-verification.json and retained compressed reports.
- Remaining: parse5@8.0.1 GHSA-wp8c-jm64-5g84 HIGH in both dashboard locks; docutils@0.22.4 GHSA-c3cf-rq9c-2hg9 HIGH; orjson@3.11.8 PYSEC-2026-4403 HIGH and PYSEC-2026-4406 CRITICAL in .github/requirements/mcp-agent-mail.txt. These are not delivered fixes.
- Done-when4/5: clean merge; actual nonempty MPR generated-artifacts policy returns NOT void, positive control adding a CI path returns VOID. No verify_vacuous_if_changed input changed; policy and outputs at proof/context/generated-*. Proof is tied to exact merge/source, not a blank policy.
- Done-when6: make dashboard-check exits0; generated dist unchanged after rebuild. Fresh Node24.22.3/npm11.19.1/Vite7.3.8 npm preview served HTML and rebuilt JS bytes at127.0.0.1:54851; captured process group stopped and service inactive/MainPID0. Proof: proof/preview/verification.json.
- Done-when7/8: fast full policy and all required Bazel phases below pass. Existing PR9911/bound branch/original bead recorded consistently; same-PR binding read live. No second PR.
- Scope IDs: ga-1a6do1nk, ga-728hiakj, ga-br5efeow, ga-6nevvwte, ga-atzol8c8, ga-2nfw6gz1, ga-arxleyvs. Historical work commits resolved and proved ancestors of verified prior head. Final ancestry check PASS; cascade/id-free claims none. proof/context/lineage-acceptance.json.

Fast lanes and full suite:

- Proof root: /var/tmp/gc-heavy-gate/runs/ga-1a6do1nk.c3; suite execution packet evidence/execution.json; SHA256 f9334b3317552f1a44d0eb7611e572213646238978b6ca0805542dccdd49d11b.
- Criterion6 and fast lanes: proof/fast/build-result.log, fast-result.log. Format/git diff checks, four make-check shell guards, full make-lint nogo recipe, make bazel-sync with zero drift, make dashboard-check/dist drift all exit0 in separate fresh views before suite launch.
- heavy_mode: none. ICU74 OK with loader hashes retained. known-red precheck proceeds reason=nothing-known-red, check-routed-test-rows green; no failure attributed or tracker closed.
- test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-1a6do1nk.yyr4Xh --base 42e1c33bdd0595b5700827787f97ae66623b4c6d --bead-json /var/tmp/gc-heavy-gate/runs/ga-1a6do1nk.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-1a6do1nk.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-1a6do1nk.c3/evidence.
- test_cmd_scope: full-suite
- test_exec_mode: remote-exec
- Environment GC_GATE_REMOTE_ENABLED=1, GC_GATE_DELTA=shadow; detached service survives recycling. No local fallback.
- test_counts: PASS=168146 FAIL=0 SKIP=630 (Go result events across609 retained top-level job logs, not unique test names; Python owner count separately5PASS). Strict-lane30 shards also pass separately.
- diff_tests_executed: all five Python owners PASS; full-suite target PASS plus independent named GREEN/RED evidence above. Go list empty because no Go source/test changes.
- test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1a6do1nk.c3/evidence/remote/logs; raw BEP artifacts and all14 floor logs retained. Independent reader proof/final/by-name-go.txt; Python proof separately named above.

| Phase | Results | Remote | Cached | Retried | Window valid |
|---|---:|---:|---:|---:|---|
| unit | 453 | 453 | 0 | 0 | True |
| acceptance | 26 | 26 | 0 | 0 | True |
| integration-packages | 98 | 98 | 0 | 0 | True |
| integration-full | 17 | 17 | 0 | 0 | True |
| integration-latency | 1 | 1 | 0 | 0 | True |

- split_strict: required by dashboard asset diff;30 remote shards across cmd/gc24 and internal/api6,0 cached,0 retry; own workflow verdict exit0. evidence/remote/split-strict/.
- floor_topup:14 steps exit0. Prescribed bounded soft load wait reached600s at threshold15 and then continued; wait first75.16 max76.28 mean66.01 across21 readings; run start48.39 max52.81 mean46.92 across9 readings, readerrors0. Not a load-clear claim or waiver.
- farm_test_seconds: 15511.65; admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 939.6274375915527, "waited_seconds": 0.001}.
- rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}.
- delta_gate: shadow/full, reason=not-gate-pr, applied=false; no earlier clearance reused.
- skip_inventory:886 records including subtests,332 unique source sites, all line_in_hunk=no/UNCHANGED,unknown0,639 logs read including strict/floor. No Go source/test/helper input changed and SHARED-HUNKS none; no baseline replay required. Mandatory environment-absence topups completed. Proof: proof/skips/all-skip-rows.json, sites.txt and summary.json.
- ci_lane_run: n/a (no CI-config diff); failure_attribution: none; waiver_ref: none.
- Initial existing-empty materialize path refusal occurred before build; original usage error preserved. Supplemental discovery runner import error retained separately and corrected to explicit module loading; neither is suite/acceptance failure evidence.

Required-CI accounting:

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.ga-1a6do1nk.yyr4Xh 42e1c33bdd0595b5700827787f97ae66623b4c6d f4dfdf7ac77e52bcf417f3f1f9e36c22ddbb3858 fork
Workflow blob: 3e3d862bca69271ddf02df0848da25899b5a3293. Tool:6 LEAF jobs, filtered mode. No status assigned to aggregators. /var/tmp/gc-heavy-gate/runs/ga-1a6do1nk.ci-required/proof/accounting/closure.txt.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact runner_policy.py command with EVENT_NAME=pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH empty and GITHUB_OUTPUT=runner-policy.out; exit0; /var/tmp/gc-heavy-gate/runs/ga-1a6do1nk.ci-required/proof/accounting/runner-policy.log and .out. |
| changes | LOCAL-PASS | ci_required_triggers.py command below; exit0, filtered suite mode, no packs/credential/shared filter match. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: needs.changes.outputs.credential_provider == true is false. |
| pack-gate | NOT-TRIGGERED | Tool row: needs.changes.outputs.packs == true is false. |
| windows-lane | LOCAL-PASS | Exact job: Windows go build ./... and test compilation, tools/nogo Windows analyzer build/test compilation, Darwin build/test compilation; exit0. /var/tmp/gc-heavy-gate/runs/ga-1a6do1nk.ci-required/proof/accounting/windows-lane.sh and proof/windows-lane/output.txt. Cross-compilation only. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows 2025 job. Own CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go list -test -deps -json closure includes BOTH .github/windows-lane/test.txt and test-windows-only.txt plus ./internal/runtime/herdr. No changed-file reach; proof/accounting/native-windows-reach.json and native-windows-main-closure.json. |

windows_reach: windows-lane-test none (both checked-in package lists plus herdr, independent full Windows closure); credential-provider-windows NOT-TRIGGERED.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

- Windows/Darwin command load accounting: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=73.27 run_max_load=90.91 run_mean_load=87.15 run_readings=11 wait_first_load=39.45 wait_max_load=82.17 wait_mean_load=64.06 wait_readings=61 read_errors=0.
- CI job ran after suite in its own fresh tree through load-gate-run.sh and isolated-test-run.sh, detached by gate-detached-run.sh. This does not execute native Windows tests.
- Merge requires CI / required green on exact published head and deferred windows-lane-test success (or its own false path filter); MPR alone handles merge and its own holds.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-1a6do1nk.c3/evidence
