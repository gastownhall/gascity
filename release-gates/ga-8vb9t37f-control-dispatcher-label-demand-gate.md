**Verdict:** **PASS**

# Control-dispatcher label demand — ga-8vb9t37f

Evaluated 2026-12-03T08:54:09.201936+00:00.
Reviewed source: `243d57a6494f3e538402446fc9a24a36647c8c66`; build ga-gw831h; review ga-b2xu0qwc.
Deploy mode: remote; base branch: main; push remote: fork.
Release criteria source: the deployed release-gate protocol and repository AGENTS.md/TESTING.md; docs/PROJECT_MANIFEST.md is absent.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-b2xu0qwc records PASS on the resolved source above; no carryover or reviewer-added commit. |
| 2 | Acceptance | PASS — the three owned tests below pass in unit and integration profiles: excluded human/hold rows produce zero demand, clean/mixed rows one; both qualified/legacy routes; case/trim rules; nonlabel selection and cold allocation preserved. |
| 3 | Tests and required CI accounting | PASS — fresh full-suite chain, no failures, all owned tests executed; existing skips independently verified; six required leaf jobs accounted below. |
| 4 | Open HIGH findings | PASS — zero; review findings are passing or explicitly non-blocking. |
| 5 | Clean final source | PASS — validation tree has clean git status; publication adds only this gate record to the isolated branch at the reviewed source. |
| 6 | Merge state and build/vet | PASS — clean merge onto the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... passed (1511 targets, nogo lint/vet included). |
| 7 | Single feature theme | PASS — one demand-label guard, its regression tests and their BUILD registration; three source files, 143 insertions. |

merge_state: clean (origin/main@5928338fe9b8)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: 5928338fe9b8ba668719d774508a3abbc014d626
gate_head: 243d57a6494f3e538402446fc9a24a36647c8c66
tested_merge: 6c33543beaec5e639fdfb8faddaeadac44d1c084

## Fast lane and full suite

Evaluation order: merge validation, review/acceptance audit, fast lane, known-red precheck, environment setup, full suite, required-CI accounting. Fast lane passed before suite launch.
policy_lane: pinned make lint (nogo, remote), plus make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary — PASS.
format_lane: make fmt-check via run-pinned-lint.sh (2.14.0 resolved, no mismatch) — PASS.
drift_lane: make bazel-sync then git diff --exit-code — PASS; fresh view of the same merge.
policy_attribution: none
known_red_precheck: proceed; check-routed-test-rows green.
heavy_mode: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
waiver_ref: none
failure_attribution: none

Fresh-view/pin records:
```text
GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8nYyMXCv head=6c33543beaec tree=7cc7f660573c dir=/var/tmp/gc-fresh-tree.2OXqFn modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.8nYyMXCv,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=5928338fe9b8ba668719d774508a3abbc014d626 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.2OXqFn
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8nYyMXCv head=6c33543beaec tree=7cc7f660573c dir=/var/tmp/gc-fresh-tree.6MDQkr modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.8nYyMXCv,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=5928338fe9b8ba668719d774508a3abbc014d626 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.6MDQkr
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.8nYyMXCv head=6c33543beaec tree=7cc7f660573c dir=/var/tmp/gc-fresh-tree.apPjf3 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.8nYyMXCv,bazel-out,bazel-testlogs
```

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: 162118 PASS, 0 FAIL, 618 SKIP
farm_test_seconds: 15027.449
admission: {"class":"remote","floor_gib":25.0,"free_gib":72.33454513549805,"waited_seconds":0.001,"cap":2}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none
owned_topup: none
floor_topup: complete; all 16 native steps exit 0; logs retained under /var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.c3/evidence/remote/floor-logs.
latency_leg: measured on first attempt, both budgets PASS; clear probe waited 10s, max load1=47.40, 9 readings, zero over threshold 50.
delta_gate: shadow, full run, reason not-gate-pr (no PR record).
test_exec_bep: 558/558 remote, zero cached/local/retried; every result attempt 1 and in its phase window. Raw BEPs: /var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.c3/evidence/remote/<phase>.bep.json.

| Phase | Fresh shard results | Verdict |
|---|---:|---|
| unit | 429 | PASS |
| acceptance | 25 | PASS |
| integration-packages | 87 | PASS |
| integration-full | 16 | PASS |
| integration-latency | 1 | PASS |

The phase commands use the following exact recorder flag lines. Unit runs make -k check / //...; acceptance includes acceptance_test and acceptance_solo_tests; integration-packages runs //test:integration_packages; full integration runs integration_test with only the official latency names excluded; latency runs those names alone with sharding disabled and the retained farm probe (threshold 50, hold 600, poll 10).
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```
Full launch/phase routing and complete probe arguments remain in /var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.c3/cmd.argv, evidence/remote/*.bep.json and execution.json; latency probe SHA256: 7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27.

diff_tests_executed:
- TestControlDispatcherDemandExcludesUnservableLabels — PASS, unit and integration-packages.
- TestControlDispatcherLabelDemandPreservesNonlabelSelection — PASS, unit and integration-packages.
- TestColdControlDispatcherPlansOnlyForEligibleWork — PASS, unit and integration-packages.

test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.c3/evidence/remote/logs
skip_inventory: runner reason classes {"other": 514, "environment-absence": 90}; the complete supporting audit covers 676 raw remote/native SKIP events at 321 unchanged source sites, no missing sites and no owned SKIP.
skip_justification: 91 module test-binary import/profile closures computed; only cmd/gc reaches changed inputs. Three remote target/profile controls and one native command at the pinned base reproduce all 297 relevant head SKIPs with the same reasons; zero new, changed or unjudged. All other SKIP sites are unchanged and unreachable from changed inputs. Detailed reasons, site evidence and closures: /var/tmp/gc-deploy-ga-8vb9t37f.0iOC5Rzq/skip-inventory-audit.json, skip-sites.txt, skip-reach-audit.json, skip-comparison-proof.json. Control scopes are supporting evidence, not a replacement suite.
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a07, head rbe-a04)

Native floor load: {"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":9.94,"run_max_load":15.3,"run_mean_load":13.53,"run_readings":7,"wait_first_load":9.94,"wait_max_load":9.94,"wait_mean_load":9.94,"wait_readings":1,"read_errors":0}
load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 9.94; run_max_load: 15.3; run_mean_load: 13.53; run_readings: 7.
ICU74: OK, recorded host libraries; rootless Podman _ping OK through the wrapper; no test-container image pin in the source audit. Test bd v1.3.4, ref_check match 7ef2fd05e.

## Required CI closure

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.8nYyMXCv 5928338fe9b8ba668719d774508a3abbc014d626 243d57a6494f3e538402446fc9a24a36647c8c66 fork; workflow blob 21ed97d172fdb7a3a18e353cb548fe3cd7976cf5; 6 LEAF jobs. Full output: /var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.ci-required/closure.txt. Runner policy resolves Windows to blacksmith-4vcpu-windows-2025.
ci_required_accounting:
| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained file> python3 .github/workflows/scripts/runner_policy.py; exit 0, /var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.ci-required/runner-policy.log. |
| changes | LOCAL-PASS | Closure tool exit 0; all three path filters no match; filtered suite mode; /var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.ci-required/closure.txt. |
| credential-provider-windows | NOT-TRIGGERED | needs.changes.outputs.credential_provider == true; tool row NOT-TRIGGERED. |
| pack-gate | NOT-TRIGGERED | needs.changes.outputs.packs == true; tool row NOT-TRIGGERED. |
| windows-lane | LOCAL-PASS | All four actual CI run steps exit 0, fresh view + load gate + isolation wrapper; /var/tmp/gc-deploy-ga-8vb9t37f.0iOC5Rzq/ci-windows-evidence.txt. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows runner; seven actual job-list packages, 92 module test-binary dependencies under GOOS=windows CGO_ENABLED=0, no changed input reached; /var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.ci-required/native-windows-reach.json. |

windows-lane commands (CI job, not a substitute for the suite):
```sh
printf 'CI_STEP Build the Windows allowlist\n'
GOOS=windows go build $(cat .github/windows-lane/build.txt)
printf 'CI_STEP Compile the Windows allowlist tests\n'
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true $(cat .github/windows-lane/test-build.txt)
printf 'CI_STEP Build the nogo analyzers and their tests for Windows\n'
(
cd tools/nogo
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
)
printf 'CI_STEP Build every package and its tests for macOS\n'
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
printf 'CI_WINDOWS_CROSS PASS\n'
```
LOAD_GATE_SUMMARY threshold=15 waited_seconds=510 wait_timed_out=0 run_start_load=14.63 run_max_load=15.87 run_mean_load=15.08 run_readings=3 wait_first_load=15.16 wait_max_load=19.35 wait_mean_load=16.85 wait_readings=18 read_errors=0
Native base-control load: LOAD_GATE_SUMMARY threshold=15 waited_seconds=90 wait_timed_out=0 run_start_load=14.59 run_max_load=15.18 run_mean_load=15.01 run_readings=2 wait_first_load=16.87 wait_max_load=16.87 wait_mean_load=15.70 wait_readings=4 read_errors=0
windows_reach: credential-provider-windows none (windows_reach.sh exit 0); windows-lane-test none (independent closure of both actual native lists). No vet top-up required.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

This PASS authorizes PR opening. Merge still requires CI / required green and Windows lane / native tests success on the PR head. Evidence is retained at /var/tmp/gc-deploy-ga-8vb9t37f.0iOC5Rzq and /var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.c3; no raw logs are deleted.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-8vb9t37f.c3/evidence
