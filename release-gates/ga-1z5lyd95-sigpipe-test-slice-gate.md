# Test-slice unit detection SIGPIPE release gate

**Verdict:** **PASS**

Deploy bead: ga-1z5lyd95. Build: ga-7lu4fo. Review: ga-6q5kbrv2.
Recorded: 2026-12-01T19:51:51.590711+00:00
Reviewed source: dfe6fad004d2c62096e057383783c5136cdf072d
gate_base: a114ee889d798bfa3da855adea1acfdda9c9d8e8
merge_head: 57c1edd296e1349338eef3f53d467bdb9f4c5872
merge_state: clean (origin/main@a114ee889d798bfa3da855adea1acfdda9c9d8e8)
gate_base_kind: current-tip
merge_validation: merged result built and vetted on the pinned base; no rebase performed
gate_merge_ref: refs/gate/ga-1z5lyd95/merge (retained immutable audit ref)
DEPLOY_MODE: remote; BASE_BRANCH: main; PUSH_REMOTE: fork

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — closed first-party review ga-6q5kbrv2 explicitly PASSes the identical resolved reviewed source. No carryover or source repin. |
| 2 | Acceptance criteria met | PASS — identical quoted fixed-string unit match consumes a here-string, eliminating the separate printf writer and its SIGPIPE/pipefail race. The deterministic 200000-digit trailing-list scenario requires two systemd-run calls; its executing owner PASSes by name. All existing fallback matrix cases run in that same unconditional shell script. |
| 3 | Tests and required-job accounting | PASS — complete canonical suite, measured latency leg, native floor and every required leaf job accounted. Native Windows runtime jobs remain deferred to PR CI. |
| 4 | No unresolved HIGH finding | PASS — reviewer records no high-severity finding. Other pipe/grep sites are outside this narrow change. |
| 5 | Final branch clean | PASS — clean before the sole gate-record addition; publication verifies the committed isolated branch is clean. |
| 6 | Merge state and build/vet | PASS — clean merge onto the pinned base; bazel build --config=remote-exec --noremote_local_fallback //... passed including nogo (1505 targets,54.847s). |
| 7 | Single feature theme | PASS — two reviewed source commits, two scripts files,+30/-1; one test-slice enrollment bug and its regression. |

```text
acceptance_map: no statistical retry or strace dependency added; existing opt-out, nested/already-enrolled, missing-systemd, manager/unprovisioned-unit and scope-probe-failure semantics preserved; quoted -qsF predicate and input newline preserved. New fake systemctl lists the matching row before a 200000-digit tail; big-unit-list must wrap, with one probe plus one actual fake invocation.
runtime_proof: scripts/TestSliceEnrollFallbackMatrix from canonical unit/integration output; it executes test-slice-enroll-test with controlled PATH/HOME/TMPDIR and fails on any nonzero shell result. The new scenario is unconditional and increments the shared failure counter on any assertion failure; no availability skip bypasses it. The shell fixture uses fake systemctl/systemd-run, so no host systemd provisioning was part of this test.
boundary: PR7329,deploy/ga-9qavhi-gate,ga-9qavhi,ga-2egszb,ga-twhw87 were not read, edited, pushed or re-gated; this is the independent fix only.
provenance: legacy deploy record omitted build_bead. Live closed build ga-7lu4fo pins this source and live closed review ga-6q5kbrv2 explicitly binds that build and PASS; the missing link was repaired from those verified records. Automatic selector then found own-code remote eligibility; BEP alone supplies execution evidence.
build_vet: bazel build --config=remote-exec --noremote_local_fallback //...; exit0; /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.context/c6/output.txt
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test plus bash -n and shellcheck for both changed shell files; PASS
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" and check-release-dist-ignore/check-routed-test-rows/check-split-topology-rows/check-residency-boundary; PASS
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback", then git diff --exit-code; PASS
fast_lane: PASS 2026-12-01T18:35:08Z merge_head=57c1edd296e1349338eef3f53d467bdb9f4c5872; before suite setup/launch.
known_red_precheck: proceed reason=nothing-known-red; tracked routed-test-row guard passes on the merge tree.
heavy_mode: none (heavy-composite-gate.sh classify)
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_runner: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.CAoxAB --base a114ee889d798bfa3da855adea1acfdda9c9d8e8 --bead-json /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence; exit0
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote/logs
test_counts: PASS=160570 FAIL=0 SKIP=618 (top-level result lines summed per job, not unique tests)
diff_tests_executed:
  TestSliceEnrollFallbackMatrix PASS (unit-81d8a9af827e251f6b12.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name
Go diff resolver correctly finds no changed Go test body. The shell-language diff adds unconditional big-unit-list and write_fake_systemctl_big in scripts/test-slice-enroll-test. Its sole executing Go owner is scripts/TestSliceEnrollFallbackMatrix, which invokes that script with env PATH/HOME/TMPDIR and fails on any nonzero shell result. The new scenario asserts two systemd-run calls after an early matching row plus a 200000-digit tail. Therefore the canonical by-name inventory explicitly includes that wrapper, requiring real PASS and no owned SKIP/FAIL; wrapper registration alone does not count.
Bazel input proof: //scripts:scripts_test explicitly lists test_slice_enroll_test.go and declares data=glob(["**"],exclude=["BUILD.bazel"]). Both test-slice-enroll-test and lib/test-slice.sh are in that package data glob; scripts/lib has no BUILD boundary. Their changed contents therefore participate in the test action inputs; the fresh by-name PASS covers the new shell fixture, not only the unchanged Go wrapper.
skip_justification: no diff-owned SKIP. 676 recorded skip events across remote and native floor; 331 unique source sites all line_in_hunk=no, func_touched=no, UNCHANGED. No Go HELPER-HUNKS or SHARED-HUNKS. The added shell helper is confined to the unconditional big-unit-list scenario of test-slice-enroll-test, whose executing Go owner TestSliceEnrollFallbackMatrix PASSes by name and whose package has zero SKIP. All other shell matrix cases retain their bodies; their script records failures rather than skipping cases. The production change only feeds the identical captured unit-list bytes through a here-string to the existing fixed-string predicate; it does not change tool, platform, opt-in or fixture prerequisites named in the retained skip reasons. All ambiguous basenames checked conservatively at every candidate. Full source sites/reasons retained in complete-skip-inventory.json, skip-site-resolution.json and skip-sites.txt.
native_floor: all 16 steps exit0; every environment-absence selection retried; 72 remaining native skip events retain unchanged predicates.
failure_attribution: none
waiver_ref: none (gascity has no waiver path)
ci_lane_run: n/a (no CI job/matrix/timeout/required-check configuration change)
platform_lane_log: n/a (no Windows-only diff-owned Go test)
proof_limits: Windows/Darwin compile commands compile only; no binary executed on either platform here.
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.CAoxAB a114ee889d798bfa3da855adea1acfdda9c9d8e8 dfe6fad004d2c62096e057383783c5136cdf072d fork; exit0; 6 LEAF jobs.
ci_required_workflow_blob: 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1
ci_required_accounting:
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; actual exit0; /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.ci-required/runner-policy.rc
changes | LOCAL-PASS | ci_required_triggers.py; exit0; /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.ci-required/closure.txt
credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | Exact merged workflow commands (Windows allowlist build/test compile, nogo Windows compile, all-package Darwin build/test compile); fresh-tree/load-gate/isolation wrappers, detached; actual exit0; /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.ci-required/windows-lane.output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Resolved runner blacksmith-4vcpu-windows-2025. Own native allowlist test-binary import closure finds no changed input; /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.ci-required/windows-native-reach.txt
windows_native_reach: none; own native allowlist test-binary import closure has no changed input; /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.ci-required/windows-native-reach.txt
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
docs/PROJECT_MANIFEST.md is absent; supplied release criteria, TESTING.md and actual merged workflows govern.
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.CAoxAB head=57c1edd296e1 tree=f6076632da01 dir=/var/tmp/gc-fresh-tree.1r7Wf3 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.CAoxAB,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=a114ee889d798bfa3da855adea1acfdda9c9d8e8 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.1r7Wf3
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.CAoxAB head=57c1edd296e1 tree=f6076632da01 dir=/var/tmp/gc-fresh-tree.JRaY8i modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.CAoxAB,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=a114ee889d798bfa3da855adea1acfdda9c9d8e8 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.JRaY8i
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.CAoxAB head=57c1edd296e1 tree=f6076632da01 dir=/var/tmp/gc-fresh-tree.S3zfbQ modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.CAoxAB,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=a114ee889d798bfa3da855adea1acfdda9c9d8e8 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.S3zfbQ
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.CAoxAB head=57c1edd296e1 tree=f6076632da01 dir=/var/tmp/gc-fresh-tree.T08iNY modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.CAoxAB,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=80.13 run_max_load=81.95 run_mean_load=80.07 run_readings=5 wait_first_load=91.03 wait_max_load=93.03 wait_mean_load=68.36 wait_readings=61 read_errors=0
floor_load_threshold: 15
floor_load_waited_seconds: 601
floor_load_wait_timed_out: 1
floor_load_run_start_load: 64.66
floor_load_run_max_load: 101.11
floor_load_run_mean_load: 75.48
floor_load_run_readings: 14
floor_load_wait_first_load: 20.35
floor_load_wait_max_load: 64.66
floor_load_wait_mean_load: 39.09
floor_load_wait_readings: 21
floor_load_read_errors: 0
```

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote","gate_base":"a114ee889d798bfa3da855adea1acfdda9c9d8e8","gate_head":"dfe6fad004d2c62096e057383783c5136cdf072d","admission":{"class":"remote","floor_gib":25.0,"free_gib":85.37146377563477,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"a114ee889d798bfa3da855adea1acfdda9c9d8e8","head":"dfe6fad004d2c62096e057383783c5136cdf072d","merge":"57c1edd296e1349338eef3f53d467bdb9f4c5872","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"04c246b3fd29cc8ee7244e5f95a1545ceefb2f0278f9449f63243b5398d4c380"},"test_exec_bep":{"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":12949.867,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":101.237,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=12.40 load5=6.92 load15=8.81 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=12 max_load1=22.82 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 20.57 10.33 9.88 11/1154 57442"],"window":{"readings":12,"max_load1":"22.82","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":601,"wait_timed_out":1,"run_start_load":64.66,"run_max_load":101.11,"run_mean_load":75.48,"run_readings":14,"wait_first_load":20.35,"wait_max_load":64.66,"wait_mean_load":39.09,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216208}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":160570,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestSliceEnrollFallbackMatrix PASS (unit-81d8a9af827e251f6b12.log)\nGATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name\n"}
```

Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/execution.json; 6083 lines; SHA256 2a174af3b5d47cb9f26d8ad4a7ca3dfc6c41b99c3b5141197c5299a69839351c.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote/skip-inventory.json; 4834 lines; SHA256 07a8493b2af9d2c34fcade814127ef8be105de20bcc76b6b7222b868038cda1b.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote/floor-topup.json; 1074 lines; SHA256 a650c45d0d35224c1c234a92bbdedf6ddbafd0f8db8834ca0248cafbdf5075b6.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote/latency-leg.json; 62 lines; SHA256 c9f45b9aab2333719720a40cddcf3601655330dab3ee1887292423e4208002e6.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence/remote/by-name.txt; 7 lines; SHA256 41d3408a41296ed67263fd2f0fa84a437d19811672e288875cc519123ea9546b.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.context/unit-by-name.txt; 7 lines; SHA256 90b059580629e1dc7d6bacec9729596a41499d0841b47a56e44a9eac4d0468bd.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.context/diff-owned-explain.txt; 4 lines; SHA256 faade6dfe6f94f70acc1ac199e162e586dea0c21a8c4f1180a4440b541da0043.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.context/manual-owned-map.txt; 2 lines; SHA256 deb47cd34da84b08c401370343825bf717138d5f961bac5228b9e6dad5b77810.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.context/skip-sites.txt; 334 lines; SHA256 1f3d08adadd2514e548877aa725c95a83eeeda1b87a994e746766450d4d46241.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.context/skip-site-resolution.json; 515 lines; SHA256 c97e9b020c988be628244314931941621f7719f064cf17a62d816f7513ebd875.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.context/complete-skip-inventory.json; 5410 lines; SHA256 9377f5b09d0f2a26b40e6beb5558211c2b4785302d942895074d6eb4cafb0b2c.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.context/known-red-precheck.txt; 3 lines; SHA256 48bca42e947c38bee3209d91ce78f7a1a93ddda70a2e77e66768e62fb5cd7aa2.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.context/ancestry-scope.stdout; 0 lines; SHA256 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.context/ancestry-scope.stderr; 0 lines; SHA256 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.ci-required/closure.txt; 17 lines; SHA256 5df86f7441106068197f21578ecc30021040a772cdaddd0bb5c68fe778c57309.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.ci-required/windows-lane.output.txt; 358 lines; SHA256 f44eb737ee8a68e4c7c1751f877b6252c2c161dcc21d4532b323c69cf0d3dd3b.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.ci-required/windows-lane.sh; 14 lines; SHA256 80491ffb28198f6f23a70b87bc018bb1c2f2c97ae0a1aa4b10994bac82691be9.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.ci-required/windows-native-reach.sh; 15 lines; SHA256 3e21f9dd74ac1a552f63bd0c384cff19eb0342af23a5b02dca847daf5e9dabff.
Full evidence retained: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.ci-required/accounting.json; 40 lines; SHA256 d22b1d7bd01f836e5f73147812dd691048b4abf7d87c3db3bcdf395a388423f5.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-1z5lyd95.c3/evidence
