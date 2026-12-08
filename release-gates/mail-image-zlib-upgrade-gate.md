# Mail image zlib upgrade release gate

**Verdict:** **PASS**

Deploy ga-4pz01hnb; build ga-4a0vb4nk; review ga-64ru8wa8.
Reviewed source: `9ce551c665da8ab474c0b7b5e86391761b94cf3a`.
Frozen base: `0d8474215a9e36b4f28113f3374f5b1a1ee75b8b` (`origin/main` at evaluation).
Canonical tested merge: `86dbb03d6ff0a917cb4b7f511e4480e65999723d`.
Validated tree: `1c922a9b7585c664a289d93e06eda6aaa8a558d5`.
Deploy mode: remote; push remote: fork; branch: `deploy/ga-4pz01hnb-gate`.
PR: https://github.com/gastownhall/gascity/pull/9862.

| # | Criterion | Result | Evidence |
| --- | --- | --- | --- |
| 1 | Review PASS | PASS | Reviewer PASS at the exact source above, independently re-read. No carryover or reviewer-added commit. |
| 2 | Acceptance criteria | PASS | Explicit `zlib1g` OS upgrade and regression pin verified. Actual PR Container Scan [47810801589](https://github.com/gastownhall/gascity/actions/runs/47810801589), image job146600579226: four image policy PASS markers; all four SARIF reports contain zero findings under CI's HIGH/CRITICAL, ignore-unfixed and repository exemption flags. Mail's Debian section reports zero findings, including no zlib finding. Mail DB/filelock DELETE and WAL integrity checks pass. |
| 3 | Tests pass | PASS | Independent full five-phase source suite, native floor, named diff-owned test and skip accounting below; required CI closure fully accounted. Actual source CI [47810801610](https://github.com/gastownhall/gascity/actions/runs/47810801610), including native Windows and `CI / required`, completed success. |
| 4 | No unresolved HIGH review findings | PASS | Review reports no HIGH findings; actual four-image scan has zero findings under its policy. |
| 5 | Clean publication tree | PASS | Source and validation views were clean; isolated branch contains the reviewed source plus this record only. Final commit/push checks require no other changes. |
| 6 | Merge/build/vet | PASS | Clean canonical merge independently equals `git merge-tree`; remote `bazel build //...` and whole-tree nogo/vet exit0. Container Scan's synthetic merge has the identical validated tree. |
| 7 | One feature theme and scope | PASS | Two source commits, two files, seven added lines: explicit mail-image zlib upgrade and its regression requirement. Ancestry citation/denylist check exit0; no stack or internal-doc contamination. |

merge_state: clean (origin/main@0d8474215a9e36b4f28113f3374f5b1a1ee75b8b)
gate_base_kind: current-tip
merge_validation: clean canonical merge built, vetted and tested; merge authority checks current-head CI and mergeability before merging.
heavy_mode: none
waiver_ref: none
failure_attribution: none

## Independent suite and fast lane

Fast lanes completed before runtime setup/suite, each in a fresh view: pinned golangci-lint2.14.0 `make fmt-check`; `make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix'`; all release-dist-ignore, routed-test-rows, split-topology-rows, residency-boundary, gomod-replace, core-boundary, eventexport-isolation and hook guards; `make bazel-sync` then `git diff --exit-code`. All exit0, hooks active. Known-red precheck permitted proceed; ga-1ptv4jey reported stale, not closed here.

test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: none
criterion3_valid: true
test_counts: 163749 PASS / 0 FAIL / 624 SKIP (top-level lines; skips remain skips).
diff_tests_executed: `TestMCPMailImageUpgradesPatchedOSPackages` PASS in `unit-9f907e0fea7ca680f21c.log`; canonical by-name reader independently confirmed the one owned test.
test_log_dir: `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4pz01hnb/evaluation-20261207.6hkaz8vx/c3/evidence/remote/logs`
owned_topup: none required; full-suite owner present and passing.
farm_test_seconds: 13124.092

| Remote phase | Results | Fresh remote, attempt1 | Cached/retried/other strategy | Valid window |
| --- | --- | --- | --- | --- |
| unit | 434 | 434 | 0/0/0 | yes |
| acceptance | 25 | 25 | 0/0/0 | yes |
| integration-packages | 87 | 87 | 0/0/0 | yes |
| integration-full | 17 | 17 | 0/0/0 | yes |
| integration-latency | 1 | 1 | 0/0/0 | yes |

All1128 raw log/XML artifacts independently verified for SHA256 and URI size, also rechecked after durable archive copy. `test_exec_bep` and all phase verdicts retained in execution.json and verified-summary.json.

rbe_state: RC marker present, kill switch absent, certificate valid through 2027-01-09; tested and frozen-main worker-env pin both `sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72`.
admission: remote cap2, provisional25GiB, free49.20GiB; no local-heavy slot; remote slot released before native floor.
latency_leg: measured PASS for both budget tests, first attempt; farm probe clear after20s, threshold50, maximum48.84 in six window readings; zero over-threshold readings.
floor_topup: all14 commands exit0, environment-absence package top-ups, beadstest, Darwin compilation and runner self-tests retained. Host load threshold15; wait0s, timeout0; start10.70/max12.98/mean12.07, seven readings.
skip_inventory: all682 parsed raw skip events,491 unique tests and424 conservative source sites accounted at the canonical merge against the frozen base; every site unchanged, no shared/helper hunk. Reasons and package/input/source resolution retained in skip-source-audit.json. The Docker recipe is not code loaded by these skipped Go branches. No baseline rerun, skip-to-pass conversion or waiver.

The durable `gate-criterion3.sh` launch argv is retained in `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4pz01hnb/evaluation-20261207.6hkaz8vx/c3/cmd.argv`; the exact per-phase Bazel flags are retained in `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4pz01hnb/evaluation-20261207.6hkaz8vx/publication-987si5ha/suite-commands.json`. Every phase forced `--nocache_test_results`, `--noremote_local_fallback`, remote execution and verbose test evidence. No hand-picked subset substituted for the full suite. Full machine evidence: `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4pz01hnb/evaluation-20261207.6hkaz8vx/c3/evidence/execution.json`.

## Required CI accounting

ci_required_closure: `ci_required_triggers.py <canonical-merge-view> 0d8474215a9e36b4f28113f3374f5b1a1ee75b8b 9ce551c665da8ab474c0b7b5e86391761b94cf3a fork`, exit0; retained ci-required-closure.txt. Merged workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; six LEAF jobs; Check is the aggregator.

The mayor's explicit per-bead draft order (2026-12-07, answering gcg-26832897) permits actual source PR CI as row3e evidence. All CI-PASS rows below refer to [run47810801610](https://github.com/gastownhall/gascity/actions/runs/47810801610) at exactly the reviewed source.

| Leaf | Account |
| --- | --- |
| runner-policy | CI-PASS: job146600371841. |
| changes | CI-PASS: job146600569933; agrees with independently derived closure. |
| credential-provider-windows | NOT-TRIGGERED: tool row `credential-provider-windows LEAF NON-LINUX NOT-TRIGGERED if: needs.changes.outputs.credential_provider == 'true'`. |
| pack-gate | NOT-TRIGGERED: tool row `pack-gate LEAF linux NOT-TRIGGERED if: needs.changes.outputs.packs == 'true'`. |
| windows-lane | CI-PASS: cross-compile job146600569833. Also exact four bundled Windows/Darwin compile commands independently LOCAL-PASS in fresh isolated/load-gated view; ci-windows-compile logs retained. |
| windows-lane-test | CI-PASS: native Windows job146600569922. Earlier non-Linux deferral discharged by this real run. |

deferred_to_pr_ci: none
not_covered: none
windows_reach: prescribed script exit0, empty result; both default/integration native Windows build closures (97 module directories each) contain no changed build input; explicit herdr step checked. No Windows-only owned test.
ci_lane_run: draft-PR Container Scan47810801589 and CI47810801610, both complete success, exact reviewed source.

## Image evidence and publication boundary

CI image tag/synthetic merge `2a7bbb055f086b4ecc9b07550a2604041da16446` resolves locally; parents are the frozen base and reviewed source above. Its tree is exactly `1c922a9b7585c664a289d93e06eda6aaa8a558d5`, the independently tested tree. The gc-agent-base, gc-agent, gc-controller and gc-mcp-mail policy markers and four zero-result SARIF files are retained in image-acceptance-verified.json and trivy-image-results. The mail image already obtained zlib's update indirectly through Git's development dependency; this change pins it explicitly. Frozen main uses dnspython2.9.2, and the old2.9.0 finding is absent.

The gate authorizes publication. MPR must require `CI / required` and every applicable current-head job green before merge; source-head CI is not a substitute for that merge-time check. No merge is performed by the deployer.

Full source archive: `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4pz01hnb/evaluation-20261207.6hkaz8vx` (sealed original interim record remains unchanged).
Image/CI/publication evidence: `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-4pz01hnb/evaluation-20261207.6hkaz8vx/publication-987si5ha`; artifact-receipt.json records copied-file SHA256/size verification.
All source gate services completed; scratch Bazel base released and scratch view removed. Exact tested merge retained in validated-merge.bundle, SHA256 `4bd491c668be114535612e2076c774f46d47dfccb8917fc66ff5c382a8ff8ec8`. Launcher/setup corrections and corrected canonical-tree skip audit are retained in the archive; no failed test was retried. Final publication adds this record only and reuses the ordered draft.
