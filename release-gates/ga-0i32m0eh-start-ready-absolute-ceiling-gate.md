# Absolute start/register readiness ceiling — ga-0i32m0eh

**Verdict:** **PASS**

Source: `947782537f9bee1726f162283c4b1309715bf42d`. Content review ga-duifpzml PASS on `4c00e62bd1a9b29a6c387e7346c3e00f6fcf574f` stands; identity confirmation ga-danx2elc PASS binds the identical tree/diff/sole-parent snapshot, independently confirmed in reviewer mail gcg-56727553. Identity confirmation is not another content-review round. Snapshot parent: `774b4b759b68df4d83f26e50edb2453dac549704`; source tree: `74099179349c3fbb70ad98ce430936c0566d5fea`.

Validation merge: `ab395794a71c5f48e2edefb9148a095e739e9e9c`; validation tree: `50bfad532b01a5d3d7c7f9f63071bb7c0a2689ec`.

```text
merge_state: clean (origin/main@b2939fa6fd32b951f69ae25b9d442f4b1ccee918; files: none)
gate_base_kind: current-tip
gate_base: b2939fa6fd32b951f69ae25b9d442f4b1ccee918
gate_head: 947782537f9bee1726f162283c4b1309715bf42d
merge_validation: gastownhall/gascity merge queue tests the merged result; MPR requires exact-head green CI and squash-only merge. A moved head requires re-gating.
```

| Criterion | Result | Evidence |
|---|---|---|
| 1. Review | PASS | Closed content and identity PASS records and independent identity proof verified; original history preserved. |
| 2. Acceptance | PASS | Adds daemon.start_ready_absolute_ceiling, default 20m. A single absolute deadline is created and enforced only for wantRunning=true. Explicit daemon duration wins; session startup_timeout never extends it. Errors retain the last nonempty startup status or distinguish no status, and direct the operator to gc trace. Stop/unregister wait unchanged. All 15 owned tests PASS by name. The early startup diagnostic remains anchored to start_ready_timeout/2 by an explicit comment. Existing progress handling is preserved; this change adds no renewal behavior. |
| 3. Required checks | PASS | Full canonical suite, fresh build/format/lint/drift, strict skip audits and every locally executable CI leaf PASS; two native Windows jobs deferred to PR CI under criterion 3e. |
| 4. Review findings | PASS | No unresolved HIGH findings; advisory F1/N1–N5 retained in ga-duifpzml, follow-up ga-6uyqyfwg. |
| 5. Clean branch | PASS | Source and validation checkout clean. Publish the approved source plus one record-only commit on the mechanically derived isolated deploy branch; verify clean status after that commit. |
| 6. Merge/build | PASS | Clean merge at the pinned base. bazel build --config=remote-exec --noremote_local_fallback //... exited 0, includes nogo/vet; c6.output retained. |
| 7. Single theme | PASS | Ten source paths, +503/-7: one start/register ceiling, config, tests and generated reference. One item-citing snapshot commit above required parent; unchanged ancestry publication guard passed before the isolated branch was cut, as recorded below. |

## Checks and retained receipts

- Receipt root: `/var/tmp/gc-gate-ga-0i32m0eh.3ESCHx`; full-suite run: `/var/tmp/gc-heavy-gate/runs/ga-0i32m0eh.c3-snapshot`.
- Receipt reuse: none from the old failed gate. Source trees are identical but the new pinned merge tree differs, so build/nogo/vet, format, policy and drift ran fresh on this merge. This new gate's completed receipts were adopted across restarts only with matching immutable pins. The old interrupted suite supplies no full-suite or by-name evidence.
- Old FAIL record/logs remain at `/var/tmp/gc-gate-ga-0i32m0eh.zINy2V2h`; record SHA256 `3a7314b26960b4feeba45c41571d6e03e56144bb3c2ec5b45cefb39ff01fb235`. It remains FAIL, never resumed or relabeled.
- format_lane: `bazel test --config=remote-exec --noremote_local_fallback --test_output=errors //:go_format_test`, PASS in its own fresh view.
- policy_lane: `make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix'`, PASS, pinned through gate-base.sh.
- drift_lane: `make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback'` then `git diff --exit-code`, PASS in a separate fresh view; actual CI drift command read from the pinned workflow. Generated-doc/schema freshness also covered by unit policy targets.
- test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=40 GC_REMOTE_GATE_CAP=2 GC_GATE_DELTA=off GC_GATE_LOAD_DEFER_MAX=3 ISOLATED_TEST_BEAD=ga-0i32m0eh DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-0i32m0eh.mH2MYy --base b2939fa6fd32b951f69ae25b9d442f4b1ccee918 --bead-json /var/tmp/gc-gate-ga-0i32m0eh.3ESCHx/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-0i32m0eh.c3-snapshot/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-0i32m0eh.c3-snapshot/evidence`. Unit phase runs make check (shell guards plus bazel test //...); acceptance, integration packages, full integration and the separate latency phase follow.
- test_cmd_scope: full-suite; test_exec_mode: remote-exec; fallback_reason: none; heavy_mode: none; delta_gate: off; waiver_ref: none; failure_attribution: none.
- test_counts: 176444 PASS, 0 FAIL, 629 SKIP (top-level result lines across 608 retained logs; repeated invocations counted per job).
- test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-0i32m0eh.c3-snapshot/evidence/remote/logs`; native floor: `/var/tmp/gc-heavy-gate/runs/ga-0i32m0eh.c3-snapshot/evidence/remote/floor-logs`. gate-test-evidence-lane.py returned 0; diff_tests_executed: all 15 owned tests PASS, complete name/log mapping in `/var/tmp/gc-gate-ga-0i32m0eh.3ESCHx/by-name-independent.txt`.
- test_exec_bep: `/var/tmp/gc-heavy-gate/runs/ga-0i32m0eh.c3-snapshot/evidence/remote/<phase>.bep.json`; all 594 results fresh remote, zero cached/local/retried/out-of-window results.

| Remote phase | Results | Cached | Retried | Execution |
|---|---:|---:|---:|---|
| unit | 454 | 0 | 0 | in window |
| acceptance | 26 | 0 | 0 | in window |
| integration-packages | 96 | 0 | 0 | in window |
| integration-full | 17 | 0 | 0 | in window |
| integration-latency | 1 | 0 | 0 | in window |

- rbe_state: certificate valid until Jan 9 2027; kill switch absent; worker environment hashes match; exact checks retained in execution.json.
- admission: remote cap2/floor40GiB, free88.718GiB, wait0.001s; farm_test_seconds: 15950.463.
- split_strict: PASS, required by cmd/gc/city_runtime.go, both gc_split_strict_test and api_split_strict_test, 30 fresh remote shards, zero retries/evidence errors.
- latency_leg: measured under clear farm probe, both designated latency tests PASS; waited 190s,9 window readings, max load1=49.74, zero readings over50.
- floor_topup: complete, 14/14 commands exited 0, including beadstest, Darwin compile and runner self-tests; remote slot released; owned_topup: none required.
- skip_inventory / skip_justification: original remote 613 rows/319 sites; native 74 rows/47 sites. Every site UNCHANGED, zero unresolved/owned SKIP sites, zero shared/helper hunks. Original environment-absence skips selected for native top-up by package. Remaining reasons cover unchanged tier/platform, fixture shape, optional replay/simulation, known quarantine and unavailable runtime/credentials branches; all reasons/sites retained in remote-skip-sites-audit.json, native-skip-sites-audit.json and execution.json. Raw SKIP counts preserved; no owned SKIP excused.
- ci_lane_run: n/a (no CI-config change); platform_lane_log: n/a (no Windows-tagged owned tests).
- make check-hooks: active .githooks; pre-commit must run on the staged record.

## Load evidence

Ordinary bounded waits used threshold 15; timeout is recorded and never presented as proof of an unloaded run. C6 used the farm classifier and no local wait.

- format: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1806 wait_timed_out=1 run_start_load=86.25 run_max_load=92.21 run_mean_load=92.21 run_readings=1 wait_first_load=58.55 wait_max_load=86.25 wait_mean_load=65.09 wait_readings=62 read_errors=0 prewait_s=1806`
- policy: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1804 wait_timed_out=1 run_start_load=114.03 run_max_load=116.87 run_mean_load=106.69 run_readings=17 wait_first_load=93.82 wait_max_load=177.93 wait_mean_load=127.03 wait_readings=62 read_errors=0 prewait_s=1804`
- drift: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1800 wait_timed_out=1 run_start_load=20.72 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=42.96 wait_max_load=44.18 wait_mean_load=31.02 wait_readings=62 read_errors=0 prewait_s=1800`
- Native floor: `{"read_errors": 0, "run_max_load": 112.56, "run_mean_load": 92.96, "run_readings": 19, "run_start_load": 98.93, "threshold": 15, "wait_first_load": 28.18, "wait_max_load": 98.93, "wait_mean_load": 61.59, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 605}`. The reservation appearing during this wait is preserved in native-boundary-reservation-observation.json and reported in peek-verified mayor mail gcg-59343873. Later CI commands recheck priority/disk/source/blockers after their load wait.

## CI-required accounting

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-0i32m0eh.mH2MYy b2939fa6fd32b951f69ae25b9d442f4b1ccee918 947782537f9bee1726f162283c4b1309715bf42d fork`; merged workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; `6 LEAF jobs need a status; the rest are rolled up through their needs.` The `shared` filter selects full mode. docs/PROJECT_MANIFEST.md is absent; criteria follow the deployed release-gate-criteria protocol and repository TESTING.md/Makefile/CI commands.

ci_required_accounting:

| Leaf job | Status | Command and evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | `EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temporary output> python3 .github/workflows/scripts/runner_policy.py`, exit 0; /var/tmp/gc-heavy-gate/runs/ga-0i32m0eh.ci-required-snapshot/runner-policy.out. Resolved native runners are Blacksmith Windows 2025/macOS 15. |
| changes | LOCAL-PASS | Closure tool above, exit 0; `/var/tmp/gc-heavy-gate/runs/ga-0i32m0eh.ci-required-snapshot/closure.txt`. |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | `windows_reach.sh` exit 0, no reached files; credential-windows-reach.txt/rc/stderr retained under the CI receipt root below. |
| windows-lane | LOCAL-PASS | All four pinned job commands: `GOOS=windows go build ./...`; compile all Windows tests with `-count=1 -vet=off -run '^$' -exec /bin/true`; same Windows analyzer build/test under tools/nogo; `GOOS=darwin go build ./...` and the same compile-only test command. Exit 0; `/var/tmp/gc-gate-ga-0i32m0eh.3ESCHx/windows-lane-result.txt`. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Separate Windows test-binary import closures for the allowlist, Windows-only list and herdr; reached config paths listed below. Both Windows vet tag sets exit 0; native execution still requires PR CI. |
| pack-gate | LOCAL-PASS | `scripts/update-bundled-gastown-pack --check` then `GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live`, exact workflow retry bounds; exit 0. Registry pin 0.1.13 matches; catalog and import-every-pack checks pass. `/var/tmp/gc-gate-ga-0i32m0eh.3ESCHx/pack-gate-result.txt`. |

- CI receipt root: `/var/tmp/gc-heavy-gate/runs/ga-0i32m0eh.ci-required-snapshot`; independent audit: `/var/tmp/gc-gate-ga-0i32m0eh.3ESCHx/ci-accounting-independent-current.json`. Cross-compilation, reach vetting and the pack job used the pinned merge in separate fresh views, serially through the recorded load/isolation/admission wrapper; their execution-boundary proofs confirm unchanged source, clean views, no other gascity holder/client waiter, disk floor40GiB and live blocker clearance. The two policy/closure tools read the pinned merge scratch.
- windows_reach (credential-provider-windows): none. windows_reach (windows-lane-test): `internal/config/config.go`, `internal/config/config_test.go`, `internal/config/validate_durations.go`, `internal/config/validate_durations_test.go`. Both `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet -tags= ...` and `-tags=integration ...` passed for the reached allowlist/herdr package roots; exact argv is retained in windows-reach-vet.sh and the terminal receipt. Vet proves cross-platform build/vet, not native test execution.
- deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner).
- not_covered: none. No failure attribution or waiver.
- Merge requires `CI / required` green on the exact PR head and each deferred native job successful, or skipped only when its own path filter is false. This PASS authorizes PR opening; MPR owns the squash merge.
- windows-lane load: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=39.88 run_max_load=53.72 run_mean_load=44.78 run_readings=17 wait_first_load=95.44 wait_max_load=95.44 wait_mean_load=61.26 wait_readings=62 read_errors=0 prewait_s=1802`.
- windows-reach-vet load: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1802 wait_timed_out=1 run_start_load=92.11 run_max_load=133.20 run_mean_load=90.34 run_readings=168 wait_first_load=51.19 wait_max_load=95.41 wait_mean_load=52.10 wait_readings=62 read_errors=0 prewait_s=1802`.
- pack-gate load: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1805 wait_timed_out=1 run_start_load=45.49 run_max_load=47.27 run_mean_load=45.23 run_readings=7 wait_first_load=96.44 wait_max_load=96.44 wait_mean_load=62.45 wait_readings=62 read_errors=0 prewait_s=1805`.

## Publication

Publish only deploy/ga-0i32m0eh-gate from the approved snapshot plus this gate record. Publication scope: actual PR title/body must describe ADDING the start/register ceiling, default 20m, wantRunning=true only; stop/unregister unchanged. Snapshot subject stays unchanged. Squash-only exact-head request goes to mayor/MPR after clearance; deployer never merges.

Publication ancestry receipt: `/var/tmp/gc-gate-ga-0i32m0eh.3ESCHx/final-ancestry-receipt.txt`; stdout/stderr retained beside it. Cascade/id-free claims are resolved by the shipped helpers. No exemption is used. Final PR wording and exact-head status are verified against GitHub after publication and recorded on ga-0i32m0eh.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0i32m0eh.c3-snapshot/evidence
