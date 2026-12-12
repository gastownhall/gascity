# Windows runtime package build gate

**Verdict:** **PASS**

bead: ga-18mram2n
review_bead: ga-83b8hegz
reviewed_source: 539b99f2bfa782ae01aff6e628d9bfc3395688e5
gate_base: aa76ef5838d3edbe77dbfd2bc88f378b56f119e4
gate_merge: d1388a2f1bde13abe672d5c13463e45e3c279656
gate_tree: c29b8da4b4be27c54219b4ac9240df3fe2b36bcb
merge_state: clean (origin/main@aa76ef5838d3edbe77dbfd2bc88f378b56f119e4)
gate_base_kind: current-tip
merge_validation: MPR validates the current merge result at merge time; this PASS authorizes PR-open only.
ancestry_scope_ids: ga-18mram2n, ga-52lxm5zi, ga-abwbawxz

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Closed exact-source review ga-83b8hegz records pass on the resolved reviewed_source. No carryover or reviewer-added tests. |
| 2 | Acceptance criteria met | PASS | Four runtime packages build and vet for Windows; exact cross-compile CI job rc0; Unix statements moved verbatim; compile allowlists expanded. Owner's scope ruling below. |
| 3 | Tests and required CI accounted | PASS | Fresh full suite: 159861 PASS, 0 FAIL, 618 justified SKIP. Owned regression PASS by name. All six required leaf jobs accounted below. |
| 4 | No unresolved HIGH findings | PASS | Exact-source review: zero HIGH/blocker/major findings. Two non-blocking diagnostic follow-ups in ga-0ctg95w2. |
| 5 | Final branch clean | PASS | Only this release-gate record is added to the reviewed source; clean post-commit status is required before push. |
| 6 | Merge state and build/vet | PASS | Clean pinned merge; detached full remote build/nogo rc0, /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/c6-result.txt. |
| 7 | Single feature theme | PASS | Windows runtime compilation repair and its compile guards: 13 source/build-list files, +156/-16. |

Acceptance uses the criteria owner's ruling on ga-52lxm5zi (2026-11-20 06:1xZ, clarified 06:5xZ): Windows build and NON-TEST-file vet for runtime exec/proctable/runtimecontract/runtimetest; all four in build.txt and proctable in test-build.txt; preserve Unix behavior and explain the allowlist gap. The whole cmd/gc Windows port was explicitly DESCOPED, NOT DELIVERED. The owner's contributor-overlap check is recorded there; no contributor PR was read by this gate.

windows_acceptance: all four packages' non-test vet rc0; file counts exec=16, proctable=28, runtimecontract=12, runtimetest=9. Receipt /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/windows-production-vet-verified.json. Unix pid-liveness body and process-group kill statement compare byte-identically to the pinned base; Linux/Darwin scan files unchanged. Prior CI built an allowlist containing none of these four packages; this change adds them and the runnable proctable test-compile guard.

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-18mram2n.regate.yle6hmvu --base aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 --bead-json /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/bead.json --owned /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/owned.tsv --run-dir /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/c3-run/evidence; launched detached. Its five Bazel phases are unit (make -k check / //...), acceptance, integration-packages, integration-full excluding the separate latency lane, and integration-latency; each forces no test-cache credit and no remote/local fallback. Native floor follows after remote admission is released.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 159861 PASS, 0 FAIL, 618 SKIP (column-zero events across all retained jobs)
test_log_dir: /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/c3-run/evidence/remote/logs
diff_tests_executed: TestScanEntryPointsDefinedExactlyOncePerGOOS PASS by name; all 8 GOOS/entrypoint subtests PASS.
heavy_mode: none
waiver_ref: none
failure_attribution: none (zero failures)
policy_lane: fresh view, gate-base.sh run -- run-pinned-lint.sh -- make lint, remote nogo, PASS rc0
format_lane: fresh view, gate-base.sh run -- run-pinned-lint.sh -- make fmt-check, PASS rc0; all eight changed Go files independently gofmt-clean
drift_lane: fresh view, make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec then git diff --exit-code, PASS rc0
make_check: full make -k check in unit phase, including shell guards, PASS rc0
precommit_hooks: make check-hooks PASS (.githooks); commit hook runs on this staged record
ci_lane_run: n/a (no job, matrix, timeout or required-check-list modification; existing allowlist data is exercised by the exact job)

skip_justification: 676 raw events including subtests, 618 column-zero SKIPs, 319 distinct source sites. All reasons resolved, every site UNCHANGED, no skip in a changed test. No HELPER-HUNKS. Only SHARED-HUNKS are proctableDir/funcDeclCount in the added _test.go; default and integration GoFiles closures of all 42 skipped packages prove neither helper is compiled into any skipped binary. Unix production statements moved verbatim; Windows twins are excluded on Linux. Existing fixture/provider-capability/platform/tier gates explain the skips; all environment-absence cases received the native floor. No changed skip or reachable shared/helper hunk requires a base rerun. Full rows, reasons and sites: /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/skip-audit-raw.json and skip-sites-verified.txt; verified summary /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/skip-acceptance-verification.json, SHA256 ee13347325c3d2be452b2b2354c3813c75782fde8f0fa8b93afd82c9c528a80b.

load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 18.99
run_max_load: 21.74
run_mean_load: 20.92
run_readings: 8
floor_topup: complete, 16/16 commands rc0; beadstest, Darwin compile, runner self-tests, environment-absence reruns. Remote admission released first; /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/c3-run/evidence/remote/floor-topup.json.
latency_leg: separate clear-probe lane, both tests PASS attempt1; max load1=9.82 < 50, 9 readings, 0 above threshold; absent from integration-full by design.

ci_required_closure: python3 packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-18mram2n.regate.yle6hmvu aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 539b99f2bfa782ae01aff6e628d9bfc3395688e5 fork; merged workflow blob fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612; 6 LEAF jobs need a status; /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/ci-required-triggers.txt.
ci_required_accounting:
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=runner-policy.out python3 .github/workflows/scripts/runner_policy.py; rc0 in merge scratch; /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/runner-policy.log, runner-policy.out.
- changes | LOCAL-PASS | closure tool above rc0; /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/ci-required-triggers.txt.
- credential-provider-windows | NOT-TRIGGERED | needs.changes.outputs.credential_provider == 'true', filter credential_provider no match.
- pack-gate | NOT-TRIGGERED | needs.changes.outputs.packs == 'true', filter packs no match.
- windows-lane | LOCAL-PASS | exact four run commands in /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/windows-lane.sh, sequential fresh-tree/load-gate/isolation/detached chain; rc0 and all four CI_STEP_PASS lines; /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/ci-result.txt.
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner-policy resolves to blacksmith-4vcpu-windows-2025; OWN test.txt windows/amd64 -test -deps closure rc0, 10 module packages, zero changed inputs reached; /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/windows-native-reach.json.
windows_reach: none (windows-lane-test own allowlist, not credential-provider's)
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_load: threshold=15 waited_seconds=1501 wait_timed_out=0 run_start_load=14.26 run_max_load=18.60 run_mean_load=16.89 run_readings=4.

The windows-lane commands were GOOS=windows go build over build.txt; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true over test-build.txt; Windows build/test-compile of tools/nogo/analyzers/...; and GOOS=darwin build/test-compile of ./.... These are compile proofs, never claims that Windows tests executed. Job output /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/ci-result.txt ends GATE_RUN_EXIT rc=0 state=complete. PR CI must still succeed on the exact published head, including the deferred native job.

criterion3_valid: true
test_exec_bep: {"unit":{"results":427,"remote_executed":427,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":15,"remote_executed":15,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"class":"remote","floor_gib":25.0,"free_gib":41.537322998046875,"waited_seconds":0.001,"cap":2}
farm_test_seconds: 13418.763
owned_topup: []
skip_inventory: {"other":514,"environment-absence":90}; full per-test inventory retained in execution.json and remote/skip-inventory.json
execution_receipt: /var/tmp/gc-gate-ga-18mram2n-regate-4yacx2y7/c3-run/evidence/execution.json SHA256 7cedf89a4e05bf10e393e9e934429b87a64394325eecf062ccc8655820b20843
city_evidence_commit: e389c6af11660e3e975cf5610b4c1f093aea4466
test_bd: GASCITY_TEST_BD version=v1.3.4 bin=/home/jaword/.local/bd-versions/v1.3.4/bd reports='bd version 1.3.4 (7ef2fd05e: HEAD@7ef2fd05eb0c)' ref_check=match:7ef2fd05e origin=preexisting pin_source=/var/tmp/gc-merge-validate.ga-18mram2n.regate.yle6hmvu/deps.env displaces='bd version 1.3.2 (9b65b9e19)'
