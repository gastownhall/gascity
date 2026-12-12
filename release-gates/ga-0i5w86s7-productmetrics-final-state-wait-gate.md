# Productmetrics final state-lock timeout gate

**Verdict:** **PASS**

bead: ga-0i5w86s7; build: ga-1bxl29d4; review: ga-1yo9w748
reviewed_commit: ddca69bf0bcca9aac1be60123dd83fdf43fcb5f0
merge_state: clean (origin/main@7f092064ee5a38196556aaa925948c84d3f46067)
gate_base_kind: current-tip
gate_base_sha: 7f092064ee5a38196556aaa925948c84d3f46067
merge_head: e645dbd7146d5fd5717cde19c60843631a232ed1
merge_tree: 3cdbba0c39436b51d009950b92a47fbd030063b8
Evidence root: `/var/tmp/gc-gate-ga-0i5w86s7-recovery.nc157e59`; original C6/fast evidence: `/var/tmp/gc-gate-ga-0i5w86s7.pds_45d0`.
Evaluated 2026-11-30T14:29:34.226859+00:00. The reboot-interrupted original C3 is retained but contributes no suite credit.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Live review ga-1yo9w748 records PASS at the exact reviewed commit; no carryover or reviewer additions. |
| 2 | PASS | Split initial/final bounds match the fix spec; independent RED, GREEN and mutation controls below. No new or regressed complexity row. |
| 3 | PASS | Complete canonical five-phase remote run plus native floor, zero failures, owned test and all subtests PASS; required-job accounting below. |
| 4 | PASS | Review has no open HIGH, security or other blocking findings. |
| 5 | PASS | Source checkout clean; only this gate record is committed for publication. Final clean-index/worktree check precedes push. |
| 6 | PASS | Pinned merged tree builds with nogo: bazel build --config=remote-exec --noremote_local_fallback --keep_going //..., exit 0; original c6-run checkpoint records rc=0. Recomputed merged/source patch IDs match. |
| 7 | PASS | Four source files, one productmetrics timeout-test theme; the resource ledger banks the one prescribed sleep. Ancestry accepts only this build/review/deploy lineage. |

## Test evidence

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-0i5w86s7.yszo3bon --base 7f092064ee5a38196556aaa925948c84d3f46067 --bead-json /var/tmp/gc-gate-ga-0i5w86s7-recovery.nc157e59/bead.json --owned /var/tmp/gc-gate-ga-0i5w86s7-recovery.nc157e59/owned.tsv --run-dir /var/tmp/gc-gate-ga-0i5w86s7-recovery.nc157e59/c3-run/evidence
The canonical runner executes make check (bazel test //... plus shell guards), acceptance, integration-packages, full integration excluding the separate latency lane, that latency lane, then the native floor. All farm phases use --nocache_test_results, --noremote_local_fallback and verbose logs.
test_cmd_scope: full-suite
heavy_mode: none; delta_gate: shadow, full (not-gate-pr), no narrowing applied.
test_exec_mode: remote-exec; fallback_reason: none; criterion3_valid: true; exit_code: 0.
test_counts: 160051 PASS / 0 FAIL / 618 SKIP (top-level events across phases and native floor; repeats count per lane).

| Phase | Uncached remote actions | PASS / FAIL / SKIP |
|---|---|---|
| unit | 427 | 94499 / 0 / 443 |
| acceptance | 25 | 425 / 0 / 14 |
| integration-packages | 87 | 64896 / 0 / 133 |
| integration-full | 15 | 205 / 0 / 14 |
| integration-latency | 1 | 2 / 0 / 0 |

test_exec_bep: remote/*.bep.json under the evidence directory; 555/555 first-attempt remote actions, zero cached or other-strategy results, all inside their phase window, terminal verdicts verified. Independent audit: resume-bep-audit.json, 1110 artifact hashes / 86159619 bytes verified.
farm_test_seconds: 12815.172
rbe_state: marker present, kill switch absent, certificate expires 2027-01-09; source/base worker-env hashes match.
admission: remote, cap=2, floor=25 GiB, free=42.61 GiB, waited=0.004s; released before native floor.
test_log_dir: /var/tmp/gc-gate-ga-0i5w86s7-recovery.nc157e59/c3-run/evidence/remote/logs; native logs: remote/floor-logs.
owned_topup: none needed; parent and all three subtests PASS in unit-a7a08c31cc3fe452cd70.log (0.56s parent; 0.10s initial, 0.10s final, 0.35s slow-initial).
diff_tests_executed: TestDisableAndPurgeBoundsInitialAndPostUploaderStateLocks PASS; /initial_state_lock PASS; /post-uploader_state_lock PASS; /post-uploader_state_lock_after_a_slow_initial_lock PASS. Zero owned SKIP/FAIL; the full ten-shard productmetrics target passes.
floor_topup: complete, all 16 units exit 0 (beadstest, environment-absence parents, Darwin compile and both runner self-tests included).
load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 8.43; run_max_load: 21.41; run_mean_load: 17.67; run_readings: 11 (native floor).
latency_leg: both named latency tests PASS under a clear farm probe; 10s wait, max load1=46.44 below threshold50 throughout 8 readings. Main integration ran neither latency test.

skip_inventory: remote/skip-inventory.json plus skip-proof/inventory.json; 676 retained inventory rows including subtests audited at 319 unchanged printed source sites (72 native instances); no productmetrics skip.
skip_justification: platform/root/filesystem guards, helper entry points, opt-in live/stress/legacy fixtures, incomplete provider fixtures and tracked unrelated gaps. Every environment-absence parent received the native floor. No SHARED-HUNKS or HELPER-HUNKS. The only two positive assignments to disableFinalStateWait are in the owned test; every other caller retains the original bound. The resource ledger cannot affect skipped runtime paths. Exact sites, printed reasons, the one raw adjacency binding and reference enumeration are retained in skip-proof; manual-skip-review.json records the reach argument.
failure_attribution: none; waiver_ref: none; ci_lane_run: n/a (no CI-config change); platform_lane_log: n/a (no windows-tagged owned tests).

## Independent acceptance and fast lanes

RED 48a396e13654d6649b1a4344e370c1a07dc896a0: Bazel exit 3 with the slow-initial subtest FAIL and the prescribed early disable-write-failed message (acceptance-red.log). GREEN is the complete canonical suite above.
Mutation: ignored the final override in a disposable merged-tree view; Bazel exit 3, both final-wait subtests FAIL with the prescribed outlived-100ms message at about 10s (acceptance-mutation.log). No mutation committed.
complexity-diff: gate-base.sh run -- make complexity-diff, exit 0, pinned-base header and no threshold changes, with no new/regressed/deleted line (complexity-diff.log).
format_lane: fresh-tree-run.sh / gate-base.sh run / run-pinned-lint.sh -- make fmt-check, exit 0.
policy_lane: independent fresh-tree-run.sh / gate-base.sh run / run-pinned-lint.sh -- make lint (remote nogo), exit 0.
drift_lane: another fresh-tree-run.sh / make bazel-sync, git diff --exit-code, empty git status --porcelain --untracked-files=all, exit 0. Fast lanes completed before C3; original fast-verified.json and fast-result.txt retained.

## Required CI jobs

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-0i5w86s7.yszo3bon 7f092064ee5a38196556aaa925948c84d3f46067 ddca69bf0bcca9aac1be60123dd83fdf43fcb5f0 fork; merged ci.yml blob fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612; 6 LEAF jobs need a status (ci-required-triggers.txt). Runner expressions resolve to Blacksmith Ubuntu or Windows as recorded in runner-policy.out.

| ci_required_accounting | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit 0; runner-policy.log and runner-policy.out. |
| changes | LOCAL-PASS | Closure tool exit 0; packs, credential_provider and shared have no match; suite_mode filtered. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: NON-LINUX, needs.changes.outputs.credential_provider == true, no match. |
| pack-gate | NOT-TRIGGERED | Tool row: needs.changes.outputs.packs == true, no match. |
| windows-lane | LOCAL-PASS | All four job run steps replayed verbatim, sequentially, behind fresh-tree/load-gate/isolation; exit 0; windows-lane-commands.json, windows-lane.sh, postchecks-run/units/gate.w1.stdout.log. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Blacksmith Windows 2025; own three-package allowlist's Windows test import closure computed successfully, no changed non-test input in reach (windows-native-reach.json). |

windows_reach: none (native Windows job's own allowlist, 10 module packages).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
Gate PASS permits PR opening. Merge requires CI / required and the native Windows job green on the PR head, plus the repository's other required checks. Merge authority remains MPR.

ICU runtime check (original run, same recorded sonames rechecked after reboot):
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-gate-ga-0i5w86s7-recovery.nc157e59/publish-root/runs/ga-0i5w86s7.c3/evidence
