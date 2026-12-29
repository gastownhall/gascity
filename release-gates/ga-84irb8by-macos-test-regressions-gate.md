**Verdict:** **PASS**

# Combined macOS test regressions release gate

- Bead: ga-84irb8by; build ga-4i9y91m7; review ga-5e9qk51l (PASS).
- Reviewed source: `3d6e0fe529f283ed89690d3d66aaf6d2c3e870b6`. Deploy branch: `deploy/ga-84irb8by-gate`; PR [#10186](https://github.com/gastownhall/gascity/pull/10186).
- Deploy mode: remote; existing PR head repository `quad341/gascity` (fork). Builder branch is provenance only.
- gate_base: `53a7596e6f13f927a8a687ea607ecd5057c5fd57` (pinned origin/main at gate intake).
- gate_merge: `d5d2e6ee81cfeada332e185d15ce60780b76df6d`; gate_tree: `0321f766b605b24607cbbce9a5f7be70885040a6`.
- merge_state: clean (origin/main@53a7596e6f13f927a8a687ea607ecd5057c5fd57); gate_base_kind: current-tip.
- merge_validation: clean merged tree built and tested; MPR must validate the current merge result and exact PR head before merging.
- Evidence roots: `/var/tmp/gc-gate-ga-84irb8by-run.pVDnHS` and `/var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3`. Kept logs are retained. No PROJECT_MANIFEST.md exists; the supplied release-gate criteria govern.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS: ga-5e9qk51l explicitly approves the reviewed source. |
| 2 | Acceptance | PASS: exactly the three approved patches, no implementation edits; all required native Mac names pass, including refusal parent and all eight subtests without SKIP. |
| 3 | Tests | PASS: complete five-phase fresh remote Bazel chain, required split-strict oracle, native floor, exact-head Mac evidence and complete SKIP accounting below. |
| 4 | No open HIGH findings | PASS: reviewer PASS; no unresolved HIGH findings or PR discussion at publication. |
| 5 | Clean branch | PASS: clean before adding this record; the publication adds this record alone, then verifies clean status. |
| 6 | Merge state and build | PASS: clean canonical merge; `bazel build --config=remote-exec --noremote_local_fallback //...`, 1532 targets, exit0, 249.611s. `/var/tmp/gc-gate-ga-84irb8by-run.pVDnHS/c6/units/gate.w1.stderr.log`. |
| 7 | Single theme | PASS: the explicitly ordered three macOS test-portability fixes (#10124/#10149/#10165); three test files plus their fixed-sleep resource census. Production code unchanged. |

The three picked commits equal their originals by independently recomputed stable patch ID (`/var/tmp/gc-gate-ga-84irb8by-run.pVDnHS/patchids-reverified.json`). The actual source originals are 5236f558ae9, d24c2c4142e and 6b600fe9585; neither earlier gate-record commit is included. No new test is introduced.

## Full Linux suite and smoke coverage

- test_cmd: `gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-84irb8by.ohjFmS --base 53a7596e6f13f927a8a687ea607ecd5057c5fd57 --bead-json /var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/evidence`; exact environment and argv in `/var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/cmd.argv`.
- Canonical phases: `bazel test //...`; acceptance `//test/acceptance:acceptance_test`; integration packages `//test:integration_packages`; full integration `//test/integration:integration_test` with latency names split into their own phase. These include the CLI smoke paths. Each phase forces remote-exec, no cached test results, no local fallback, attempt1 and verbose per-test evidence.
- test_cmd_scope: full-suite; test_exec_mode: remote-exec; heavy_mode: none; waiver_ref: none; failure_attribution: none.
- test_counts: 168392 PASS, 0 FAIL, 630 SKIP (top-level events across609 kept logs; repeated jobs counted separately).
- test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/evidence/remote/logs`; re-read using `gate-test-evidence.py --logs <dir> --owned /var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/diff-owned.txt` (all4 names verified).
- test_exec_bep: `/var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/evidence/remote/<phase>.bep.json` and `<phase>.evidence.json`; all result starts inside their phase windows. Cached flags, other strategy and retries are zero.

| Phase | Fresh remote results | Cached / other / retried |
|---|---:|---|
| unit | 453 | 0 / 0 / 0 |
| acceptance | 26 | 0 / 0 / 0 |
| integration-packages | 98 | 0 / 0 / 0 |
| integration-full | 17 | 0 / 0 / 0 |
| integration-latency | 1 | 0 / 0 / 0 |

- rbe_state: qualified, cert expiry2027-01-09; worker-env tree and pinned-main digests match. fallback_reason: none.
- admission: remote,25GiB floor,896.567GiB free,cap2,wait0.001s; released before native floor.
- farm_test_seconds: 14783.262; owned_topup: none needed.
- split_strict: required (cmd/gc changed), PASS30 shards across cmd/gc and API; no evidence errors, workflow oracle exit0. Its known-failure lines are judged by that oracle, never reclassified as green tests. `/var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/evidence/remote/split-strict/result.json`.
- delta_gate: shadow, full run, reason not-gate-pr; no narrowing applied.
- floor_topup: complete14/14 exit0, including environment-absence top-ups, beadstest, Darwin compile and runner self-tests. `/var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/evidence/remote/floor-topup.json`.
- load_threshold:15; load_waited_seconds:600; load_wait_timed_out:1; run_start_load:106.15; run_max_load:115.81; run_mean_load:106.72; run_readings:13 (native floor). Soft timeout proceeded as prescribed; no waiver.
- latency_leg: complete, probe clear on attempt1; both budget tests PASS in their own lane;8 probe readings,max load1=42.56,threshold50,zero over-threshold readings.
- policy_lane: PASS `make lint` (1532 nogo targets); pinned `//:go_format_test` PASS. drift_lane: PASS `make bazel-sync` then `git diff --exit-code`. Shell guards for release-dist ignore, routed rows, split topology and residency all PASS. Each used a fresh canonical-merge view before the suite; `/var/tmp/gc-gate-ga-84irb8by-run.pVDnHS/{policy,format,drift,guards}.log` and `fast/RESULT`.
- Hook ownership verified with `make check-hooks`; normal commit hook runs on this record. Source push used normal hooks; final publication uses only the qualified gate-publish mechanism.

## Diff-owned native Mac results

Run [51251689595](https://github.com/gastownhall/gascity/actions/runs/51251689595) completed SUCCESS. The workflow ran from a mayor-authorized throwaway verbosity-only branch; each proof job independently checked out exactly `3d6e0fe529f283ed89690d3d66aaf6d2c3e870b6`. The only verbosity patch was the approved GOFLAGS line, not a change to tested code. All12 required named outcomes are PASS, zero FAIL/SKIP:

- `TestIdleSeparatedPromptsStaySeparate`: PASS.
- `TestInterruptMidTurnContinuesTheLoop`: PASS.
- `TestParseWorktreeList`: PASS.
- `TestGcBeadsBdRefusesManagedStartInRefusedScopes`: PASS.

Refusal subtests: redirecting and stray, each of start, restart, start-managed-refusal-alone and recover, all PASS. The flock-absence skip did not fire. Full names and lines are retained in `/var/tmp/gc-gate-ga-84irb8by-run.pVDnHS/mac-verbose-probe-yv535083/run-51251689595/proof.json` and the raw logs.

| Native job | Job ID | Raw log SHA256 |
|---|---|---|
| Mac / make test | 158312639721 | `631af48d6c70ad7ac830c7211a195ac17a055b199bbb52a173cbbf153d1c23f2` |
| Mac / integration packages / core | 158312639855 | `f0e781717c5e126d51ad838bdca8331671f2b55672ae3b4ff4ded10d6553ba9a` |
| Mac / integration packages / cmd-gc | 158312639895 | `e8fa66463835170291e8ea667fc17d2748e66f851485031a82bf57ad63fd405f` |

Mayor independently downloaded the same GitHub logs, verified hashes/checkout/names and closed ga-8fjfdmro (mail gcg-40532993). The temporary upstream probe ref was deleted and independently verified absent. Order gcg-40388609 explicitly retains completed Linux evidence; no new build/review/full-suite/Mac dispatch was made to repair missing log visibility. This record is the formula-added bookkeeping commit on top of the tested source, as allowed by the publication ruling.

## SKIP accounting

- skip_inventory: `/var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/proof/all-skip-rows.json`:883 observed rows including subtests/native-floor/195 split-strict rows; a different unit from the top-level event counts above.
- Source evidence: `/var/tmp/gc-gate-ga-84irb8by-run.pVDnHS/owned-explain.txt`, `/var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/proof/skip-sites.txt` and skip-sites-summary.json:323 unchanged source/caller sites, zero unresolved. No skip site is in a diff hunk.
- SHARED-HUNKS: cmd/gc/gc_beads_bd_refusal_test.go (newRefusedScopeEnv helper) and internal/worker/adapters/zcode/adapter_test.go (imports, helper comments and sendWhileStarved). Unit and integration test-binary import closures were computed and retained in `proof/skip-shared-reach-{unit,integration}.json` and their raw jsonstreams.
- 506 rows in cmd/gc/API are conservatively in shared-hunk package reach. Each is measured by name at pinned BASE with the same lane, tags, environment and transport; supplemental focused runs support SKIP accounting only and never replace the complete suite. All expected names were positively checked in the comparison output.

| Supplemental BASE comparison | Observed rows | Measured result |
|---|---:|---|
| unit | 195 | ALL PRE-EXISTING |
| integration-packages | 73 | ALL PRE-EXISTING |
| unit-sim-exec | 4 | ALL PRE-EXISTING |
| split-strict | 195 | ALL PRE-EXISTING |
| unit-api | 3 | ALL PRE-EXISTING |
| native-floor | 36 | ALL PRE-EXISTING |

- Remaining 377 rows are outside both shared-hunk package closures. Their printed reasons are retained per row: lane/process/live-service guards, subprocess helper entry points, platform requirements, intentionally unsupported fixture shapes, legacy-binary opt-ins and existing placeholders. The unchanged bodies/sites and unreachable changed test helpers establish they are unrelated to this diff; no owned name is among them.
- Comparison commands/results: `/var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/proof/skip-base-evidence-v4/<phase>.compare.{json,txt}` and `<phase>.output`. Original native-floor command/environment were reproduced, with a separate bounded load wait. No failing test was retried into PASS.
Supplemental load evidence (recorded separately from the original floor):

- remote-chain.output: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=601 wait_timed_out=1 run_start_load=88.68 run_max_load=105.28 run_mean_load=100.55 run_readings=12 wait_first_load=120.17 wait_max_load=122.28 wait_mean_load=104.69 wait_readings=21 read_errors=0`.
- native-floor.output: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=601 wait_timed_out=1 run_start_load=77.14 run_max_load=83.51 run_mean_load=82.23 run_readings=7 wait_first_load=100.51 wait_max_load=100.51 wait_mean_load=89.60 wait_readings=21 read_errors=0`.

- COMPARE-NOTE normalization (only the tool's documented worker/generated values):
- COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a15, head rbe-a03)

## Required CI closure

ci_required_closure: `python3 ci_required_triggers.py <canonical-merge> 53a7596e6f13f927a8a687ea607ecd5057c5fd57 3d6e0fe529f283ed89690d3d66aaf6d2c3e870b6 fork`; merged workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`;6 LEAF jobs. Full tool output in `proof/ci-required/closure-final.txt`. The mayor-ordered draft permits actual exact-source CI-PASS accounting:

```text
runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/51152483139/job/157976374582
changes | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/51152483139/job/157976634456
credential-provider-windows | NOT-TRIGGERED | https://github.com/gastownhall/gascity/actions/runs/51152483139/job/157976869942
pack-gate | NOT-TRIGGERED | https://github.com/gastownhall/gascity/actions/runs/51152483139/job/157976874030
windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/51152483139/job/157976634379
windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/51152483139/job/157976634445
```

windows_reach: none (test-only changed paths outside credential-provider Windows closure). deferred_to_pr_ci: none. not_covered: none. CI / required must be green at the final PR head before MPR merges; this gate clears publication, not the merge.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-84irb8by.c3/evidence
