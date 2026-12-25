# Release gate: hybrid fresh-liveness reader references

**Verdict:** **PASS**

- Deploy bead: ga-7xpbci5d; build: ga-uwjxwms; review: ga-c3d2jp0m.
- Evaluated: 2026-12-11T18:22:47.609565+00:00.
- Deploy mode: remote; PR base: main; push target: fork (origin dry-run exit 1).
- Reviewed source: `0484a477df4b26d83b9305e14c8ec3c1c728d298`; no carryover, rebase or reviewer-added commit.
- Pinned base: `f96e0118057220dde080ae993b618faaa2df35b9`; scratch merge: `106c42e1c213fcaf00606232d3c5006377457c85`; tested tree: `74f3f98b0be649917f7fd4aef3aacb35ecf2184d`.
- Gate machinery: gc-management `c2466dea19bda626dd15272748de743f9fb2f7ca`; pack-reflog.txt confirms it preceded C3.
- Evidence: `/var/tmp/ga-7xpbci5d-gate.aeffe3ke`; full runtime packet: `/var/tmp/gc-heavy-gate/runs/ga-7xpbci5d.c3/evidence`.
- docs/PROJECT_MANIFEST.md is absent; criteria follow the supplied release protocol, repository AGENTS.md/TESTING.md, Makefile, merged workflows and amended build exit contract.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-c3d2jp0m explicitly passes the exact reviewed source; source SHA resolved through git. |
| 2 | Acceptance criteria met | PASS | Deliberate hybrid entry retains both reader references; owned regression and existing table test pass. Production paths remain untouched. Required PR wording prepared and checked before publication. |
| 3 | Tests pass | PASS | All five fresh remote phases, fourteen native-floor steps and required-job accounting below pass. Skips audited by source site and test-binary reach. |
| 4 | No unresolved HIGH review findings | PASS | Reviewer records no blocker, major, HIGH or minor findings. |
| 5 | Final branch clean | PASS | Gated scratch clean after checks; publication guards require the reviewed source plus only this record and a clean tree before push. |
| 6 | Merge state and build/vet | PASS | Clean merged tree; full remote Bazel build/nogo passed all 1531 targets, exit 0. |
| 7 | Single feature theme | PASS | One source test file, +26/-1: clarify and pin the hybrid capability-table explanation. |

## Review and acceptance

The original build's sequencing amendment names Manager.freshLiveness as the actual helper, superseding freshReader. The source keeps the FreshLivenessObserver entry and deliberate class, retains cmd/gc/reconcile_effect_runtime.go unlistedElsewhere, and adds the internal/session Manager.freshLiveness reference. The merged tree defines freshLiveness at internal/session/chat.go:1173, resolving the routed leaf through runtime.ResolveBackend; unlistedElsewhere remains at cmd/gc/reconcile_effect_runtime.go:127.

No production file, capability, fresh-read order, helper location, dependency, resource census, BUILD target or workflow changes. The test pins table prose/class/presence; it does not verify that named production definitions exist. Those definitions were inspected independently. The amended PR requirement is preserved in pr-body.draft.md and checked again at PR creation: Refs #7170, a nonblocking reason-text-only follow-up, hybrid stays unforwarded under ruling ga-f6y5q8n. Historical supersession/deleted-test tasks were already satisfied on the landed feature path; no historical PR is changed here.

Preflight found no PR associated with the exact source. Both source commits cite the verified build bead ga-uwjxwms; ancestry scope accepts that ID and this deploy ID. No live stack or cascade was detected. The publication path rechecks scope before creating its isolated branch.

## Criterion 6 and fast lane

merge_state: clean (origin/main@f96e0118057220dde080ae993b618faaa2df35b9)
gate_base_kind: current-tip
gate_base: f96e0118057220dde080ae993b618faaa2df35b9
merge_validation: merge result built and vetted here; the merge authority checks the eventual merged result

C6: `bazel build --config=remote-exec --noremote_local_fallback //...`, exit 0; all 1531 targets, 63.678 seconds. Scratch materialization disabled commit hooks. Logs: c6-result.log and c6/units/.

fast_lane: PASS; separate fresh views, pinned gate-base, load gate and isolation wrapper. No fast lane modified the suite scratch.
format_lane: `bazel test --config=remote-exec --noremote_local_fallback //:go_format_test`, exit 0.
policy_lane: `make lint NOGO_BUILD_FLAGS='--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback'` plus `make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary`, exit 0.
drift_lane: `make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec` then `git diff --exit-code`, exit 0; no drift. Logs: fast-logs/.
known_red_precheck: exit 0, proceed reason=rig-unknown (detached environment had no GC_RIG). The permitted unknown-context branch was recorded, not treated as an empty tracker set, and not retried. Full unit make-check guards passed independently.
make check-hooks confirms .githooks active; normal pre-commit is required for the gate commit.

## Criterion 3 runtime evidence

test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-7xpbci5d GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.rsah9gnm --base f96e0118057220dde080ae993b618faaa2df35b9 --bead-json /var/tmp/ga-7xpbci5d-gate.aeffe3ke/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-7xpbci5d.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-7xpbci5d.c3/evidence`
test_cmd_scope: full-suite
test_exec_mode: remote-exec
heavy_mode: none (heavy-classify.txt)
fallback_reason: none
waiver_ref: none (Gas City has no waiver path)
failure_attribution: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)
test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-7xpbci5d.c3/evidence/remote/logs`
test_counts: 166662 PASS / 0 FAIL / 627 SKIP top-level result lines, summed over 605 logs; repeated jobs count separately, not as unique names.
diff_tests_executed: TestHybridFreshLivenessEntryNamesWhatReadsTheLeaf PASS (unit-12382fa48a81def0b895.log); existing acceptance test TestCompositesForwardEveryLeafCapability also PASS in the same digest-verified log.

| Phase | Targets | Fresh remote results | Cached / retried / other strategy | Result |
|---|---:|---:|---|---|
| Unit | 316 | 451 | 0 / 0 / 0 | PASS |
| Acceptance | 8 | 25 | 0 / 0 / 0 | PASS |
| Integration packages | 40 | 97 | 0 / 0 / 0 | PASS |
| Full integration | 1 | 17 | 0 / 0 / 0 | PASS |
| Dedicated latency | 1 | 1 | 0 / 0 / 0 | PASS |

test_exec_bep: all 591 results remote, attempt 1, neither cached flag, valid phase windows, terminal passed verdicts, no transport failure. Independent official-predicate re-read and hashes: runtime-evidence-audit.json verifies 1182 raw log/XML artifacts and byte-compares all 591 normalized reader copies against digest-verified raw logs with only the official framing-byte removal (0x16).
farm_test_seconds: 13878.245
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 52.958431243896484, "waited_seconds": 0.001}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
delta_gate: shadow, decision full, reason not-gate-pr; no narrowing applied.
split_strict: not-required; the computed workflow plan reports no changed path under its 17 storage globs.
owned_topup: []
floor_topup: complete, 14/14 steps exit 0; includes environment-absence top-ups, beadstest, Darwin compile and runner self-tests. Exact commands/logs: remote/floor-topup.json. Remote admission released before the floor.
latency_leg: measured; both tests from gate-latency-tests.txt PASS on attempt 1, after clear probe (wait 10s, threshold 50, six readings, max_load1 43.92, none above threshold). Neither name ran in the main integration leg; details in remote/latency-leg.json.
skip_inventory: {"counts_by_reason_class": {"environment-absence": 101, "other": 511}, "top_level_counts_by_reason_class": {"environment-absence": 54, "other": 252}}; full inventory remote/skip-inventory.json.

## Skip integrity

All 685 skip events, including subtests and the native floor, resolve to 330 possible source sites, each UNCHANGED. Thirty shortened-filename ambiguities were checked against every candidate; none was selected by guess. No unresolved, touched or owned skip. Counts by lane and site evidence: all-skip-site-summary.json, all-skip-sites.txt and all-skip-records.json.

The two SHARED-HUNKS are a file-local strings import and a package-level table literal in the external runtime_test package. Complete go-list test-binary graphs for unit and integration show that only internal/runtime.test imports that external test package; importing production runtime code does not compile its external tests. Graph hashes and exact package IDs: shared-hunk-reach-proof.json. No test helper body changed.

That runtime binary's two fixture SKIPs (no dead-server fixture; needs a nudged-start fixture) independently match an untouched control at the identical pinned base, with the same reasons. This reuses our same-session base control only for SKIP comparison, never as head-suite execution. Original raw hashes, normalized input hashes and provenance are in runtime-skip-provenance.json; runtime-skip-compare.txt reports two pre-existing and zero changed/new skips. The initial comparison refusal on raw framing is retained; the corrected read uses the runner's normalized copies, with no test rerun. All other skip sites are outside the only test binary that can consume the changed shared data.

## Required CI jobs

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.rsah9gnm f96e0118057220dde080ae993b618faaa2df35b9 0484a477df4b26d83b9305e14c8ec3c1c728d298 fork`, run after the suite; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; six LEAF jobs. Exact command context/output: ci-required-final.txt. Filter results: shared, packs and credential_provider do not match; suite_mode filtered is CI accounting only; the release runtime chain above still ran full-suite.
ci_required_accounting:
- changes | LOCAL-PASS | exact post-suite trigger/classification tool, exit 0; ci-required-final.txt.
- runner-policy | LOCAL-PASS | exact job environment/command (EVENT_NAME=pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH empty, GITHUB_OUTPUT file), exit 0; ci-runner-policy-result.log.
- credential-provider-windows | NOT-TRIGGERED | tool row: needs.changes.outputs.credential_provider == 'true' is false.
- pack-gate | NOT-TRIGGERED | tool row: needs.changes.outputs.packs == 'true' is false.
- windows-lane | LOCAL-PASS | exact Windows whole-module build/test compile, nogo analyzer build/test compile, Darwin whole-module build/test compile, exit 0; ci-windows-lane-result.log and ci-windows-cross.sh.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | own CGO_ENABLED=0 Windows build closure includes the changed runtime package. GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/runtime exit 0; ci-windows-native-reach-result.log. Native Windows execution still belongs to PR CI.
windows_reach: credential-provider helper exit 0, no changed input (windows-reach.txt); separate native job's conservative closure includes all allowlist packages, every Windows-only-list package and its explicit herdr test, reaching internal/runtime/composite_forwarding_test.go (windows-native-closure-command.json).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

The gate authorizes PR opening. Merge requires CI / required green on the exact PR head and native Windows CI success. Merge authority is MPR's. The shared scanner condition ga-6cndd10j / fix ga-8nfk5jc9 remains under the mayor/MPR security hold policy; no waiver, retry, admission override or host toolchain change is granted by this record.

## Load and lane receipts

Local-floor load is recorded exactly, including its bounded timeout:
load_threshold: 15
load_waited_seconds: 601
load_wait_timed_out: 1
run_start_load: 41.26
run_max_load: 38.4
run_mean_load: 34.41
run_readings: 7

- C6: `GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc`

- format: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.rsah9gnm head=106c42e1c213 tree=74f3f98b0be6 dir=/var/tmp/gc-fresh-tree.5xGK9k modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.rsah9gnm,bazel-out,bazel-testlogs`

- format: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.5xGK9k`

- format: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=0 run_start_load=14.70 run_max_load=14.29 run_mean_load=14.29 run_readings=1 wait_first_load=30.13 wait_max_load=90.87 wait_mean_load=50.23 wait_readings=61 read_errors=0`

- format: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-7xpbci5d-gate.aeffe3ke/fast/telemetry/gate.w1-365834 sweeps=32 gaps=0 source_errors=0 unsupported=6 bytes=110020 overhead_cpu_ms=256`

- policy: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.rsah9gnm head=106c42e1c213 tree=74f3f98b0be6 dir=/var/tmp/gc-fresh-tree.9UPoJ9 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.rsah9gnm,bazel-out`

- policy: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.9UPoJ9`

- policy: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.11 run_max_load=14.19 run_mean_load=14.19 run_readings=1 wait_first_load=14.11 wait_max_load=14.11 wait_mean_load=14.11 wait_readings=1 read_errors=0`

- policy: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-7xpbci5d-gate.aeffe3ke/fast/telemetry/gate.w1-2810306 sweeps=58 gaps=0 source_errors=0 unsupported=6 bytes=200549 overhead_cpu_ms=463`

- drift: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.rsah9gnm head=106c42e1c213 tree=74f3f98b0be6 dir=/var/tmp/gc-fresh-tree.rfLFRh modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.rsah9gnm,bazel-out`

- drift: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.rfLFRh`

- drift: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.91 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.91 wait_max_load=13.91 wait_mean_load=13.91 wait_readings=1 read_errors=0`

- drift: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-7xpbci5d-gate.aeffe3ke/fast/telemetry/gate.w1-2834749 sweeps=14 gaps=0 source_errors=0 unsupported=6 bytes=50301 overhead_cpu_ms=124`

- runner-policy: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.rsah9gnm head=106c42e1c213 tree=74f3f98b0be6 dir=/var/tmp/gc-fresh-tree.eaKyo4 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.rsah9gnm,bazel-out`

- runner-policy: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.eaKyo4`

- runner-policy: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=420 wait_timed_out=0 run_start_load=14.12 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=28.23 wait_max_load=28.23 wait_mean_load=19.89 wait_readings=15 read_errors=0`

- runner-policy: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-7xpbci5d-gate.aeffe3ke/ci-runner-policy/telemetry/gate.w1-1204914 sweeps=1 gaps=0 source_errors=0 unsupported=6 bytes=5521 overhead_cpu_ms=25`

- windows-lane: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.rsah9gnm head=106c42e1c213 tree=74f3f98b0be6 dir=/var/tmp/gc-fresh-tree.PqNwff modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.rsah9gnm,bazel-out`

- windows-lane: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.PqNwff`

- windows-lane: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.88 run_max_load=17.97 run_mean_load=16.56 run_readings=7 wait_first_load=13.88 wait_max_load=13.88 wait_mean_load=13.88 wait_readings=1 read_errors=0`

- windows-lane: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-7xpbci5d-gate.aeffe3ke/ci-windows-lane/telemetry/gate.w1-1665052 sweeps=224 gaps=0 source_errors=0 unsupported=6 bytes=711750 overhead_cpu_ms=1796`

- windows-native-reach: `FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.rsah9gnm head=106c42e1c213 tree=74f3f98b0be6 dir=/var/tmp/gc-fresh-tree.dXL3eC modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.rsah9gnm,bazel-out`

- windows-native-reach: `GATE_BASE_RECORD base=f96e0118057220dde080ae993b618faaa2df35b9 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.dXL3eC`

- windows-native-reach: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=90 wait_timed_out=0 run_start_load=14.43 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=17.56 wait_max_load=17.56 wait_mean_load=16.07 wait_readings=4 read_errors=0`

- windows-native-reach: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/ga-7xpbci5d-gate.aeffe3ke/ci-windows-native-reach/telemetry/gate.w1-1880028 sweeps=6 gaps=0 source_errors=0 unsupported=6 bytes=22180 overhead_cpu_ms=73`

- C3 wrapper: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.60 run_max_load=112.57 run_mean_load=61.12 run_readings=59 wait_first_load=13.60 wait_max_load=13.60 wait_mean_load=13.60 wait_readings=1 read_errors=0`

- C3 wrapper: `LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-heavy-gate/runs/ga-7xpbci5d.c3/telemetry/gate.w1-2850422 sweeps=1788 gaps=1 source_errors=0 unsupported=6 bytes=6259830 overhead_cpu_ms=17481`

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-7xpbci5d.c3/evidence
