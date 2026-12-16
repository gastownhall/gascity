# Mail-image Git download release gate

**Verdict:** **PASS**

Date: 2026-12-16 UTC. Deploy ga-3l45b4tu; build ga-2yh9jgo9; review ga-a23w3g7w.
Remote repository gastownhall/gascity, target main, push remote fork.
Reviewed source: `9af7c2b42bff16951e126f0b1c5d21181b8371f3`. Pinned base: `70e9d041ee2bba32ba45bc6bba958c96b829d21a`. Tested clean merge: `f5ec10be7b7aff9442b1368c612af1052ba2b8ae`.
Publication is the exact reviewed source plus this record-only commit on deploy/ga-3l45b4tu-gate.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — independent review accepts the exact source; no carryover, reviewer-added change or branch-tip substitution. |
| 2 | Build acceptance | PASS — scoped fix1–4: only the host and its existing assertion changed; version/hash/verification retained; independent download matches the pin; independent uncached mail-image build and network-disabled git-version check pass. |
| 3 | Full tests | PASS with one attributed failure — all five fresh phases and native floor complete, owned test PASS by name, all four attribution clauses/repeat exception satisfied, skips audited, every required CI leaf accounted below. Raw exit80/FAIL1 remain unchanged. |
| 4 | No unresolved HIGH findings | PASS — review records no blocker, major or minor; only unchanged single-host availability/signature-validation observations. |
| 5 | Final branch clean | PASS — validated source is clean; publication checks require only the committed report and an empty git status. |
| 6 | Merge state/build | PASS — clean merge on the pinned base; default Bazel build/nogo over1531 targets, remote/no local fallback, rc0,59.134s. |
| 7 | Single feature theme | PASS — two existing lines fix the mail image download and its test; ancestry scope helper rc0, no stack/cascade. |

merge_state: clean (origin/main@70e9d041ee2bba32ba45bc6bba958c96b829d21a)
gate_base_kind: current-tip
gate_base: 70e9d041ee2bba32ba45bc6bba958c96b829d21a
gate_head: 9af7c2b42bff16951e126f0b1c5d21181b8371f3
merge_validation: PR-open evidence covers the pinned merged tree; MPR owns merge-time checks and the merge. No deployer rebase/force-push/merge.

## Build acceptance and remaining deployment check

- Git version remains2.56.1 and SHA256 remainsfd0c0495427dc9ac445fdced8e36bb5eb6f233a14da5db3c6dfd8dcfa7f85761; source Dockerfile differs from the base only in the hostname. Its curl flags and checksum-before-extraction chain are unchanged.
- Independently fetched 12772913 bytes from the CDN; SHA256 equals the pin. Old mirror HEAD rc22 with HTTP404. git-input-verification.json and response headers retained. No old mirror reference remains under contrib/k8s; the existing test now expects the same new URL.
- Independently built the exact merged Dockerfile.mail with podman --layers=false, all build steps rc0; raw log contains git.tar.gz: OK and git version2.56.1. Network-disabled git --version in the built image returns2.56.1. Unique owned image a2b3d743d82b1d8cf6cf2bf0f31adbd1588faafd66f72ef9b36bd396c8939ffd was removed and absence verified; no cluster was created. mail-image-result.json and raw build/version logs retained.
- Existing TestMCPMailImageBuildsPatchedGit PASS by name in the full fresh run. No new test, target, harness, fallback host, version, checksum, package pin or resource-census change.

D1 is an additional post-open deployment exit check: this fix's own PR at its current head must show Image vulnerabilities (including Build local images), kind smoke (probe) and kind smoke summary green before final clearance, merge-request and close. The PR and deployment notes hold the exact run/job/head receipts. This record authorizes PR opening; it does not claim those not-yet-created PR runs already passed. A later unrelated scan finding is reported distinctly from an image-build failure. Tracker ga-4b4vlvyi and waiting deploys ga-876mj383/ga-8uhlwfqy stay unresolved until actual main landing; no premature close/refresh.

## Complete runtime evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 167240 PASS / 1 FAIL / 630 SKIP (top-level result lines over607 logs; repeated jobs count separately).
diff_tests_executed: TestMCPMailImageBuildsPatchedGit PASS, unit-b0c13e82fd961ff4f637.log; lane-aware c3-by-name.txt independently verifies the one owned test. No owned FAIL/SKIP.
criterion3_valid: false (raw engine record, unchanged)
criterion3_valid_if_attributed: true
raw_exit_code:80
gate_runtime_judgement: PASS after attributing every pending row under criterion3a; not a retry or waiver.
waiver_ref: none (gascity has no waiver path)
ci_lane_run: n/a (no CI-config diff; additional deployment check D1 is above)
platform_lane_log: n/a (no Windows-only owned test)
heavy_mode: none
delta_gate: shadow/full/not-gate-pr; no narrowing.
split_strict: not required; computed change touches none of17 storage globs.

Exact canonical phase commands:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3l45b4tu.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3l45b4tu.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3l45b4tu.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3l45b4tu.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3l45b4tu.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

| Phase | Fresh remote result actions | Farm test seconds | Raw result |
|---|---:|---:|---|
| unit | 452 | 4295.829 | PASS |
| acceptance | 26 | 1405.572 | PASS |
| integration-packages | 97 | 4597.853 | PASS |
| integration-full | 17 | 2060.795 | FAIL, one named test attributed below |
| integration-latency | 1 | 76.11 | PASS |

test_exec_bep: 593/593 remote attempt1 results, zero remote/local cached flags, other strategy0, retries0, valid phase windows/terminal verdicts. integration-full's named failure is kept; its classification verifies one failed result/one named test and no other phase defect. remote-failure-verify.json rc0.
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 50.312904357910156, "waited_seconds": 0.001}
farm_test_seconds: 12436.159
floor_topup: complete14/14 exit0; mandatory bd/Darwin/runner checks and environment-absence packages. Its integration top-up selects only TestStartDrift_SystemdManaged_RestartsToNewBuildID, not the failed adopt-PR test. Remote slot released before native work.
owned_topup: []
latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS; measured under clear probe, complete/rc0. No latency name ran in the main integration leg.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 9.99
run_max_load: 21.69
run_mean_load: 16.91
run_readings: 8
Native-floor load fields above; remote admission has no local-load wait. Other load observations:

```text
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.46 run_max_load=14.54 run_mean_load=13.79 run_readings=8 wait_first_load=15.12 wait_max_load=15.12 wait_mean_load=14.79 wait_readings=2 read_errors=0
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.65 run_max_load=14.48 run_mean_load=14.48 run_readings=1 wait_first_load=13.65 wait_max_load=13.65 wait_mean_load=13.65 wait_readings=1 read_errors=0
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.04 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.04 wait_max_load=14.04 wait_mean_load=14.04 wait_readings=1 read_errors=0
complexity: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.50 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=14.50 wait_max_load=14.50 wait_mean_load=14.50 wait_readings=1 read_errors=0
ci-runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.83 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.83 wait_max_load=13.83 wait_mean_load=13.83 wait_readings=1 read_errors=0
ci-windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.22 run_max_load=20.57 run_mean_load=17.13 run_readings=7 wait_first_load=13.22 wait_max_load=13.22 wait_mean_load=13.22 wait_readings=1 read_errors=0
mail-image-run: LOAD_GATE_SUMMARY threshold=15 waited_seconds=180 wait_timed_out=0 run_start_load=14.77 run_max_load=15.48 run_mean_load=15.32 run_readings=2 wait_first_load=20.06 wait_max_load=20.06 wait_mean_load=17.55 wait_readings=7 read_errors=0
```

## Failure attribution and skips

failure_attribution: TestAdoptPRFormulaCompileAndRun -> ga-dam21ir0 | clause3(a) MECHANISM. The exact Error1213/40001 bd create --graph serialization conflict occurs before the workflow exists. All four clauses verified:
1. Site test/integration/review_formula_test.go:141 UNCHANGED, line_in_hunk=no, func_touched=no, shared_hunks_in_file=0; the single owned test is elsewhere and PASS.
2. Existing OPEN tracker created2026-12-11T12:38:46Z predates this run and describes this exact signature; opened and read. Sighting abe25e88-998d-5d75-b100-3f04c673797d was read back with its exact body before recording success.
3. Integration-tagged Go test-binary module closure computed at the merge: no changed production input is reachable. Dockerfile's nearest Go owner is root, absent from the closure; the scripts change is test-only. The failed fixture is a test-local graph workflow, not an image build. Independent historical base reproductions are also on the tracker; no source/base/test rerun was needed or performed here.
4. Failing package test/integration has no path overlap with contrib/k8s or scripts. No new file, target, resource site, census or test load.
Repeat exception: own build ga-2yh9jgo9 is independently stamped gc.fixes_tracker=ga-4b4vlvyi, and blocking fix ga-356hxr16 independently stamps ga-dam21ir0. The latter is unbuilt/ready-to-build, budget-deferred with no shipped outcome/work artifact; all-status stamped-fix query retained. Canonical hold-retest treats this non-shipped record as NOT-LANDED; no fabricated commit/work-record claim or self-stamp. Thus both fix-carrying conditions hold. Full protocol read before attribution; no new tracker, scope expansion or budget override.

skip_inventory:614 remote observations, classes {"environment-absence": 103, "other": 511}. Remote319 printed source sites UNCHANGED, zero unresolved. Native audit finds16 top-level skips,74 skip observations including subtests,47 unchanged sites, all already in that319-site set. No scripts-package remote skip. No shared/helper hunk or modified skip condition; only one assertion inside the owned test changed. Other skips retain their recorded environment/feature/platform reasons, with required environment-absence coverage measured in the native floor. No base comparison is required by the shared-hunk rule because there are no such hunks. Raw reasons and site proofs retained in skip-inventory.json, skip-sites-merged.txt and native-skip-audit.json.

policy_lane: PASS — pinned formatter2.14.0, remote nogo make lint, all four shell guards and active-hook check; each separate fresh view/gate-base.
drift_lane: PASS — BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync then git diff --exit-code in its own fresh view.
complexity: zero-growth form(ii). Base and merge checks each rc2, identical diagnostics SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90. Pinned diff rc0 prints no threshold changes; no baseline edit.
known_red_precheck: proceed once, fix-carrying build stamp read live.

## Required CI accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.tFmV1HCR/tree 70e9d041ee2bba32ba45bc6bba958c96b829d21a 9af7c2b42bff16951e126f0b1c5d21181b8371f3 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293;6 LEAF jobs, check/ci-required are aggregators. Full output ci-required/closure.txt.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<file> python3 .github/workflows/scripts/runner_policy.py; rc0; /var/tmp/gc-gate-ga-3l45b4tu-20261216.gqzhs5qq/ci-required/ci-runner-policy-complete.log |
| changes | LOCAL-PASS | ci_required_triggers.py /var/tmp/gc-merge-validate.tFmV1HCR/tree 70e9d041ee2bba32ba45bc6bba958c96b829d21a 9af7c2b42bff16951e126f0b1c5d21181b8371f3 fork; rc0; /var/tmp/gc-gate-ga-3l45b4tu-20261216.gqzhs5qq/ci-required/closure.txt |
| credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true' |
| pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true' |
| windows-lane | LOCAL-PASS | Four exact workflow run steps extracted by ci-required/windows-lane.py: Windows module build/test compile, Windows nogo build/test compile, Darwin module build/test compile; each rc0; /var/tmp/gc-gate-ga-3l45b4tu-20261216.gqzhs5qq/ci-required/ci-windows-lane-complete.log |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | blacksmith-4vcpu-windows-2025 required; host is Linux; own default+integration test-binary closure computes reach=[]; ci-required/windows-native-reach.json. All code/test cross-compiles passed; no native runtime result claimed. |

The cross-compile account ran the workflow commands verbatim: `GOOS=windows go build ./...`; `GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...`; the same build/test commands over `./analyzers/...` from `tools/nogo`; and `GOOS=darwin go build ./...` followed by the same test-compilation command. All four steps exited zero; this is compilation evidence, not native runtime test execution. Local CI jobs used fresh views through the wrapper's documented gascity PASS-THROUGH mode; its ambient gate-switch warnings are retained in the logs.

windows_reach: windows-lane-test's own allowlist/selectors/herdr closure, Windows/CGO0/default+integration tags: []; ci-required/windows-native-reach.json. Credential-provider helper is separate and its job did not trigger. Cross-compilation never claims native runtime success.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
MPR requires CI / required green on the exact PR head and the native Windows job successful, plus D1 before deploy clearance; deployer never merges.

test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-3l45b4tu.c3/evidence/remote/logs (kept)
execution_record: /var/tmp/gc-heavy-gate/runs/ga-3l45b4tu.c3/evidence/execution.json; SHA256 9a07bfbb1d046dfa84961c163440e92fe3cb2feb2811ab2fde52bb33f0467a17; raw80/FAIL1 remain unchanged.
Evidence root: /var/tmp/gc-gate-ga-3l45b4tu-20261216.gqzhs5qq. Full JSON, logs, receipts and site inventories stay outside this compact committed record.
