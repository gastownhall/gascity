# Refusal fixture Homebrew flock release gate

**Verdict:** **PASS**

Local release gate PASS authorizes PR-open. The bead explicitly requires a dispatched native Mac proof after PR-open; deployment clearance, the final report, merge-request and bead close remain withheld until that proof verifies the current PR head. No native Mac result is claimed by this committed record. Retain the later native proof in bead notes, keeping the gated PR head unchanged.

Bead ga-0nthg9xu; review ga-bt8cm2ik; build ga-deqry6jv; fixes tracker ga-7ja8mn1u.
Evaluated 2026-12-21T15:48:06+00:00.
Reviewed deploy source: 6b600fe9585953def06a1dd1816ec39aea6d179c.
DEPLOY_MODE: remote; BASE_REF: origin/main; push remote: fork.
No docs/PROJECT_MANIFEST.md exists; criteria come from the shipped release-gate protocol, TESTING.md, Makefile and merged workflows.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — closed review ga-bt8cm2ik explicitly names the resolved source. No carryover or reviewer-added commit. |
| 2 | Acceptance criteria met locally | PASS — host flock is linked into the script fixture PATH, preserving the real lock-before-refusal ordering. The owned parent, all eight cases and its unchanged shared-helper neighbor pass by name on Linux. The required native Mac post-PR check is pending as declared above. |
| 3 | Tests and required CI accounting | PASS — fresh canonical full five-phase remote suite: 168038 PASS, 0 FAIL, 630 SKIP; required split-strict workflow verdict and native floor pass. Six CI LEAF jobs accounted below; native Windows runtime remains deferred. |
| 4 | No unresolved HIGH findings | PASS — reviewer records no blocking findings. |
| 5 | Clean branch | PASS — validation and assigned checkouts clean before this record. This record is the only publication follow-up; commit it and verify clean before push. |
| 6 | Merge state and build/vet | PASS — clean merge on the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... exits 0, 1531 targets. |
| 7 | Single feature theme | PASS — one test fixture and its regression guard; ancestry scope accepted this build/review lineage with no stack or cascade claim. |

merge_state: clean (origin/main@7d8f39810b575b316f67bd7b10701f5f049f1c00)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: 7d8f39810b575b316f67bd7b10701f5f049f1c00
gate_head: 6b600fe9585953def06a1dd1816ec39aea6d179c
merge_head: 96e66ec693ee35bd7c0058c4f41c970d506cca54
merge_tree: f5d38591df3d55eef4f29510c447ef3cb112b360

Preflight: commit-to-pulls and team source-head searches returned no PR. The source branch is provenance only. The branch is cut at the reviewed source, never a shared tip. The known-red precheck proceeds because this build is stamped as fixing ga-7ja8mn1u.

C2: newRefusedScopeEnv has four call sites in the owned refusal parent and one in TestDoltStateStartAndRecoverRefusalHasItsOwnExitCode. Both parents and every required refusal subtest pass in the fresh primary and strict logs. The added no-flock skip guard did not fire. The Linux result cannot distinguish the original macOS PATH failure; the builder recorded a macOS-layout reproduction and mutant check, but those are inputs, not native Mac deploy proof.

supplemental_native_mac: pending after PR-open; label needs-mac on the non-draft PR, require workflow_dispatch checkout of the exact current head and parent plus all eight refusal subtests PASS, with no SKIP/FAIL. Record the run/job URLs and retained raw log hashes in bead notes before clearance or final gate report. Ordinary fork-PR Mac summary green does not count. The merged dispatch workflow blob matches the reviewed source.

fast_lane: PASS before the suite
format_lane: fresh-tree-run.sh -> gate-base.sh run -> run-pinned-lint.sh -> make fmt-check; exit 0
policy_lane: own fresh view -> gate-base.sh run -> pinned lint 2.14.0 -> make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks; exit 0
drift_lane: own fresh view -> gate-base.sh run -> make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code; exit 0

FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-0nthg9xu.unmdoy head=96e66ec693ee tree=f5d38591df3d dir=/var/tmp/gc-fresh-tree.hnGd3D modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-0nthg9xu.unmdoy,bazel-out,bazel-testlogs

FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-0nthg9xu.unmdoy head=96e66ec693ee tree=f5d38591df3d dir=/var/tmp/gc-fresh-tree.NT6Khv modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-0nthg9xu.unmdoy,bazel-out,bazel-testlogs

FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-0nthg9xu.unmdoy head=96e66ec693ee tree=f5d38591df3d dir=/var/tmp/gc-fresh-tree.hkoAym modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-0nthg9xu.unmdoy,bazel-out,bazel-testlogs

heavy_mode: none
HEAVY_MODE mode=none shard_required=- watch=-

test_cmd_scope: full-suite
test_exec_mode: remote-exec
waiver_ref: none
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-tagged owned row)
failure_attribution: none in the standard suite

test_cmd:

test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

Isolation account: isolated-test-run.sh reports PASS-THROUGH for the disposable scratch, with only the explicit gate configuration knobs inherited by the detached service. Farm test execution is independently proven remote by BEP and uses Bazel test sandboxes; the record does not claim that the host wrapper itself created a container. The wrapper pins the test bd and enforces its disk and noninteractive-credential controls.

The canonical unit phase is make -k check, followed by acceptance, integration packages, full integration excluding the named latency tests, and their separate clear-probe latency leg. All farm results are fresh, remote and first-attempt with no fallback. The full run also executes the workflow-required split-strict lane and native environment floor. Supplemental focused base controls never substitute for the suite.

test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/logs
test_counts: {"FAIL": 0, "PASS": 168038, "SKIP": 630}
diff_tests_executed:
  TestGcBeadsBdRefusesManagedStartInRefusedScopes PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-1cc8c8ab55e59a9e03a9.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name

GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/logs logs=608 logs_with_results=536
test_counts: PASS=168038 FAIL=0 SKIP=630
  (top-level result lines, column 0, summed over the 608 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-11.log floor-12.log floor-13.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+60 more)
diff_tests_executed:
  TestGcBeadsBdRefusesManagedStartInRefusedScopes PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestDoltStateStartAndRecoverRefusalHasItsOwnExitCode PASS (integration-packages-568812e4d525bdd1f974.log, unit-abd97d2cb9b450225d57.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name

split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1461.368, "ok": true, "owed": true, "reason": "the change touches cmd/gc/gc_beads_bd_refusal_test.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
test_counts: PASS=21115 FAIL=385 SKIP=155

The workflow judge accepts its existing baseline: zero shards with new failed tests or a ratchet breach. Raw strict failures are kept separate from the standard-suite count. The diff changes neither the baseline nor the judge; both relevant parents and all eight refusal cases also pass in strict logs.

skip_inventory: 688 events including subtests; 491 distinct package/test pairs; 319 source sites; zero unresolved. Every site is UNCHANGED with line_in_hunk=no and func_touched=no. The shared helper reaches only the two passing parents above; no other package imports this CLI main package. The full source-site proof names the helper hunk.

skip_justification: no owned test skipped. Target-matched current-head comparisons reproduce the same pinned-base reasons: 195 main-unit, 73 integration, 4 exec-backend and 195 strict-target skip events; no new, reason-changed, diff-owned, no-reason or unjudged results. Raw immutable base controls were produced for ga-033v4kpn at the identical pinned base; copied raw logs, original commands and SHA256 receipts declare that provenance. They are controls only; this bead has its own fresh full suite. A fresh pinned-base reproduction of the canonical cmd/gc native-floor command also matches every native skip; its focused-control result is separate from the full-suite result. Other skips are unchanged environment/capability guards, opt-in live or replay journeys, helper-only entry points and coverage-input guards; their site inventory and native floor account are retained.

Observed host load:
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=8.63 run_max_load=12.02 run_mean_load=7.93 run_readings=40 wait_first_load=8.63 wait_max_load=8.63 wait_mean_load=8.63 wait_readings=1 read_errors=0
native_floor_load: {"read_errors": 0, "run_max_load": 13.01, "run_mean_load": 9.71, "run_readings": 7, "run_start_load": 7.42, "threshold": 15, "wait_first_load": 7.42, "wait_max_load": 7.42, "wait_mean_load": 7.42, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
native_floor_remote_slot: {"outcome": "released", "released": true}

test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.ga-0nthg9xu.unmdoy/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'

ci_required_closure: ci_required_triggers.py on merged tree, pinned base and reviewed source, push mode fork; exit 0; merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status
ci_required_accounting:

runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=(temporary file) python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/ci-accounting/runner-policy.log
changes | LOCAL-PASS | ci_required_triggers.py on the pinned merged workflow; exit 0; /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/ci-accounting/closure.txt
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'; /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/ci-accounting/closure.txt
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'; /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/ci-accounting/closure.txt
windows-lane | LOCAL-PASS | GOOS=windows go build ./...; GOOS=windows go test -count=1 -vet=off -run ^$ -exec /bin/true ./...; matching Windows tools/nogo analyzers build/test compilation; whole-module GOOS=darwin build/test compilation; own job commands exit 0; /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/ci-accounting/windows-lane.log
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; independent native-Windows job reach: none; /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/ci-accounting/native-windows-reach.txt

windows_reach: credential-provider-windows none (not triggered); independent native windows-lane-test reach:
none

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

Cross-compilation passes the windows-lane job and does not establish native Windows runtime. Merge still requires CI / required green at the current head and each deferred job successful or skipped only by its own path filter. needs-mac additionally holds merge until the selected native Mac graph is green at this head.

execution: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/execution.json; sha256=4be9cde0c6a257670a338b222bdf9649a49c6aa40f9a4fe7817d3d093e4ae838; 6245 lines

Linux eight-case proof: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/linux-acceptance.json; sha256=f3d5d6473e29ec3d9f223b266374817a2c92e37d76b19296643dfe3a978d0b33; 112 lines

strict eight-case proof: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/strict-acceptance.json; sha256=b6dfad0a85ae27618746998b84fd794b8f98ee40ad9d2049d83c30c18e919480; 102 lines

strict verdict: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/split-strict/result.json; sha256=9b62495bb6def88cc7dab516578fd5488d39701a083eb036a907b33bdf51e0a0; 14 lines

skip inventory: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/skip-audit/inventory.json; sha256=9bde2763ce95e0eab3dc776b2c3f6140a3f3ef0a67bbe8aaae8f3eca8f3d5d4b; 5506 lines

skip site proof: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/skip-audit/site-audit.txt; sha256=13986a02f5e8f302ab91b114557964c037f3d4c263f14b577824a0cd98453a0b; 319 lines

base control provenance: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/skip-base/control-origin.json; sha256=5985f98845c1acc74d17bb22583a9c6823b69fee32a2e2d91685aea8fafe2b5c; 478 lines

native floor BASE comparison: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/skip-base/native-floor/compare.txt; sha256=20718ca174b4326e6dd20863f0f9837d3b040471accf063729bc34d9f9935a52; 37 lines

CI closure: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/ci-accounting/closure.txt; sha256=2b9602c702d61a339213b52031bdfb2259d8899f8340dea76446d584ab9021b9; 17 lines

Windows reach: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/ci-accounting/native-windows/reach.json; sha256=ff5cafcee247c3dee743f8c0555f402c9282d462008dd85c31ac06fdc6bbc21b; 7 lines

unit-main pinned-base comparison: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/skip-base/unit-main-matched-compare.txt; sha256=c283108f4224790ae318fee5da01b42f76163f4daeeadacaff3e194ba3d6371d; 196 lines

integration pinned-base comparison: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/skip-base/integration-matched-compare.txt; sha256=5850aa4cd9bb18f1999fe8b0ef1075b99706a7fd06bb4236f7d37d639ccbf14b; 75 lines

exec pinned-base comparison: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/skip-base/exec-matched-compare.txt; sha256=ef49d3c563963ca2d8c38c975f98eb4714e62f131e7bcf7063e44bf9cf2ef393; 5 lines

strict pinned-base comparison: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/proof/skip-base/strict-matched-compare.txt; sha256=f1585699b4fe074181bce725f86ba2e6cc14cd1fb6897759c7821fabb04c1479; 196 lines

Compact execution record:

```json
{"admission":{"cap":2,"class":"remote","floor_gib":25.0,"free_gib":51.13283157348633,"waited_seconds":0.001},"criterion3_valid":true,"delta_gate":{"applied":false,"base":"7d8f39810b575b316f67bd7b10701f5f049f1c00","changed_label_count":0,"changed_labels":[],"decision":"full","delta":{},"detail":"no PR record (pr.json)","head":"6b600fe9585953def06a1dd1816ec39aea6d179c","merge":"96e66ec693ee35bd7c0058c4f41c970d506cca54","mode":"shadow","phases":{},"plan_sha256":"dcd570b233bffd424818f9c7a09af197a920bfc01af96f789c72fd94654ad3de","prior":null,"reason":"not-gate-pr","tests":{}},"diff_tests_executed":"diff_tests_executed:\n  TestGcBeadsBdRefusesManagedStartInRefusedScopes PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-1cc8c8ab55e59a9e03a9.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote","exit_code":0,"fallback_reason":null,"farm_test_seconds":14571.819,"floor_topup":{"complete":true,"load":{"read_errors":0,"run_max_load":13.01,"run_mean_load":9.71,"run_readings":7,"run_start_load":7.42,"threshold":15,"wait_first_load":7.42,"wait_max_load":7.42,"wait_mean_load":7.42,"wait_readings":1,"wait_timed_out":0,"waited_seconds":0},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/floor-logs","remote_slot":{"outcome":"released","released":true},"steps":{"retained_array":{"bytes":45265,"items":14}}},"gate_base":"7d8f39810b575b316f67bd7b10701f5f049f1c00","gate_head":"6b600fe9585953def06a1dd1816ec39aea6d179c","latency_leg":{"attempts":[{"attempt":1,"evidence_errors":[],"farm_test_seconds":49.088,"phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"probe":["GATE_FARM_PROBE waiting waited=0s load1=57.62 load5=56.08 load15=30.04 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=48.77 load5=54.23 load15=29.72 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=48.77 over_threshold=0 threshold=50"],"probe_verdict":"clear","rc":0,"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 35.55 50.68 29.19 7/970 41053"],"window":{"max_load1":"48.77","over_threshold":0,"readings":5,"threshold":50}}],"attempts_allowed":2,"complete":true,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","phase":"integration-latency","rc":0,"retired_farm_test_seconds":0.0,"tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"verdict":"measured","verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}}},"owned_topup":[],"rbe_state":{"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","kill_switch_absent":true,"rc_marker_present":true,"worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"skip_inventory":{"counts_by_reason_class":{"environment-absence":103,"other":511},"tests":{"retained_array":{"bytes":227475,"items":614}},"top_level_counts_by_reason_class":{"environment-absence":56,"other":252}},"split_strict":{"decision":"required","evidence_errors":[],"farm_test_seconds":1461.368,"ok":true,"owed":true,"reason":"the change touches cmd/gc/gc_beads_bd_refusal_test.go","result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"]},"test_cmd":["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"],"test_cmd_scope":"full-suite","test_counts":{"FAIL":0,"PASS":168038,"SKIP":630},"test_exec_bep":{"acceptance":{"cached_locally":0,"cached_remotely":0,"other_strategy":0,"remote_executed":26,"results":26,"retried":0,"window_ok":true},"integration-full":{"cached_locally":0,"cached_remotely":0,"other_strategy":0,"remote_executed":17,"results":17,"retried":0,"window_ok":true},"integration-latency":{"cached_locally":0,"cached_remotely":0,"other_strategy":0,"remote_executed":1,"results":1,"retried":0,"window_ok":true},"integration-packages":{"cached_locally":0,"cached_remotely":0,"other_strategy":0,"remote_executed":98,"results":98,"retried":0,"window_ok":true},"unit":{"cached_locally":0,"cached_remotely":0,"other_strategy":0,"remote_executed":452,"results":452,"retried":0,"window_ok":true}},"test_exec_mode":"remote-exec"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0nthg9xu.c3/evidence
