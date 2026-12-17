# SELinux ACL test harness release gate

**Verdict:** **PASS**

- Deploy bead: ga-9wdhr08i; build: ga-1qtyp24s; review: ga-0muxxqhj.
- Reviewed commit: `287c4e81670b1df505bc8025b3a19866188d9455`.
- gate_base: `796fdf1c36c0a84f299ef50b06d942b5e7997902`
- merge_head: `5af2e6c0f5e1cb4a123e53e45ea94afe19ded498`; merge_tree: `b6e2c36d016630388d9ae155a7bfe8fffbd2e2a9`.
- merge_state: clean (origin/main@796fdf1c36c0a84f299ef50b06d942b5e7997902).
- gate_base_kind: current-tip
- merge_validation: merge result built and vetted here.
- Gate completed: 2026-12-13T22:53:56.112936+00:00.
- Evidence kit: `/home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8`.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — closed review ga-0muxxqhj names the exact reviewed commit; style/security/spec PASS, no reviewer-added commit or carryover. |
| 2 | Acceptance met | PASS — local SELinux execution: 23 PASS, 0 FAIL, 0 SKIP; both owned tests and both POSIXACL leaves pass. Both owned tests and POSIXACL also pass on the farm in this C3. GNU ls marker cases include plain, SELinux and existing ACL output. Each writer leaf clears stale output. Only cmd/gc/dolt_secure_file_priv_shell_test.go changes; production shell writer and Go twin are unchanged. |
| 3 | Tests and required lanes | PASS — full-suite: 166749 PASS, 0 FAIL, 627 SKIP; both owned tests verified by name. Five main phases, split-strict and the local floor passed. Six CI leaves accounted below; native Windows tests deferred to their own platform CI. |
| 4 | No unresolved HIGH finding | PASS — zero unresolved HIGH findings; review security findings none. |
| 5 | Clean branch | PASS — tracked and untracked status clean before adding this record. Fifteen pre-existing untracked receipts were moved intact to the evidence kit for preservation and are restored to the scratch role worktree after publication. Only this record is added by the gate commit. |
| 6 | Merge state and build/vet | PASS — canonical merge built with bazel build --config=remote-exec --noremote_local_fallback //...: 1531 targets, nogo/vet included, exit 0. |
| 7 | Single feature theme | PASS — one test file corrects the GNU ls fake and isolates its writer runs. Ancestry accepted only deploy ga-9wdhr08i and its verified build ga-1qtyp24s; no stack, cascade, unrelated feature or internal prompt path. |

fast_lane: PASS (all checks preceded C3; merge_head=5af2e6c0f5e1cb4a123e53e45ea94afe19ded498)
known_red_precheck: proceed reason=fix-carrying (ga-1qtyp24s stamped gc.fixes_tracker=ga-23t0hnwm).
policy_lane: make lint check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary — PASS (exit 0).
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test — PASS (content-addressed cached format result).
drift_lane: BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync; git diff --exit-code — PASS (exit 0).
All fast lanes ran in separate fresh views; the suite scratch was preserved.

### c6 execution record

```text
GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
```

### policy execution record

```text
FRESH_TREE_RECORD from=/home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/merge head=5af2e6c0f5e1 tree=b6e2c36d0166 dir=/var/tmp/gc-fresh-tree.De0MUN modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-merge,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=796fdf1c36c0a84f299ef50b06d942b5e7997902 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.De0MUN
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.63 run_max_load=65.51 run_mean_load=48.69 run_readings=45 wait_first_load=13.63 wait_max_load=13.63 wait_mean_load=13.63 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/policy/telemetry/gate.w1-3197292 sweeps=688 gaps=0 source_errors=0 unsupported=6 bytes=10540437 overhead_cpu_ms=9108
```

### format execution record

```text
FRESH_TREE_RECORD from=/home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/merge head=5af2e6c0f5e1 tree=b6e2c36d0166 dir=/var/tmp/gc-fresh-tree.hY6yUf modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-merge,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=511 wait_timed_out=0 run_start_load=14.64 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=49.87 wait_max_load=49.87 wait_mean_load=27.91 wait_readings=35 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/format/telemetry/gate.w1-319866 sweeps=7 gaps=0 source_errors=0 unsupported=6 bytes=26152 overhead_cpu_ms=74
```

### drift execution record

```text
FRESH_TREE_RECORD from=/home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/merge head=5af2e6c0f5e1 tree=b6e2c36d0166 dir=/var/tmp/gc-fresh-tree.AQeU72 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-merge,bazel-out,bazel-testlogs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=15 wait_timed_out=0 run_start_load=14.62 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.17 wait_max_load=15.17 wait_mean_load=14.89 wait_readings=2 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/drift/telemetry/gate.w1-1290919 sweeps=12 gaps=0 source_errors=0 unsupported=6 bytes=44729 overhead_cpu_ms=131
```

## Full-suite evidence

- test_cmd: gate-criterion3.sh, default full suite, no explicit narrowed command.
- test_cmd_scope: full-suite (recorder output; delta shadow selected full, no PR/prior gate).
- test_log_dir: `/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/logs` (605 retained logs).
- execution_json: `/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/execution.json` (full record retained; compact extract below).
- Common Bazel flags: `--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1`; every phase has its own BEP. Build/cache reuse does not count as a test result.
- waiver_ref: none; failure_attribution: none (zero failed candidate tests).
- ci_lane_run: n/a (no CI configuration change).
- platform_lane_log: n/a (no Windows-tagged owned test; changed file is !windows).

| Phase | Command scope | Actual remote result actions | Cached / retried |
|---|---|---:|---|
| unit | make -k check / bazel test //... | 451 | 0 / 0 |
| acceptance | acceptance_test and acceptance_solo_tests, acceptance config | 25 | 0 / 0 |
| integration-packages | //test:integration_packages, integration config | 97 | 0 / 0 |
| integration-full | //test/integration:integration_test, excluding latency list | 17 | 0 / 0 |
| integration-latency | same target, only canonical latency list | 1 | 0 / 0 |
| split-strict | workflow targets and verdict step | 30 | 0 / 0 |

```text
diff_tests_executed:
  TestGcBeadsBdShellConfigWriterUserPrivateGroupAncestor PASS (integration-packages-bc482d2ae768251ad47f.log, unit-2f2647bcbea0849ea83d.log)
  TestShellOwnedOnlySetupACLMarksLikeLs PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-abd97d2cb9b450225d57.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
```

Local acceptance: remote compilation plus --config=integration --strategy=TestRunner=local --nocache_test_results --test_sharding_strategy=disabled --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all //cmd/gc:gc_test, filter TestGcBeadsBdShellConfigWriterUserPrivateGroupAncestor|TestShellOwnedOnlySetupACLMarksLikeLs. Focused acceptance evidence only. Raw and SYN-marker-normalized logs retained in /home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8; 23 PASS / 0 FAIL / 0 SKIP, including POSIXACL. The first compile-only attempt was intentionally stopped before any test verdict; it provides no evidence.

skip_justification: 627 SKIP result lines are retained. The inventory classifies 511 other and 101 environment-absence reason rows; environment-absence packages received the required native floor. Non-owned skips outside cmd/gc cannot reach changed test-only helpers in package main. In cmd/gc, all 40 head-job comparisons against the pinned base say ALL PRE-EXISTING; 39 skip sites read UNCHANGED. Baseline unit/integration runs and the host-native floor herdr guard are retained. Aggregate comparison initially over-counted repeated head-job occurrences; per-job comparisons preserve every occurrence and clear all of them. No new/reason-changed/diff-owned skip remains in the judged jobs. Reports: /home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/skip-comparison-by-job.json, skip-sites.txt and base-skip-logs/.

SHARED-HUNKS: three entries in dolt_secure_file_priv_shell_test.go. The new output-removal helper is called only by the owned ancestor test. The changed shellACLMarkAdded branch is called only by that test and the owned marker-table test; other callers use unchanged AsLs/Hidden branches. The third entry is a comment. Neither runtime code nor another test's body/skip condition changes; base measurements independently confirm the non-owned skips.

## Required CI closure

ci_required_closure: ci_required_triggers.py /home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/merge 796fdf1c36c0a84f299ef50b06d942b5e7997902 287c4e81670b1df505bc8025b3a19866188d9455 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs. Full output: /home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/ci-required-closure.txt.

| Job | Accounting | Evidence |
|---|---|---|
| changes | LOCAL-PASS | Repository path matcher: no packs/credential/shared match; closure tool exit 0. |
| runner-policy | LOCAL-PASS | Exact workflow Python command with EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= and private GITHUB_OUTPUT; detached fresh/load/isolated run exit 0, /home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/ci-runner-policy. Runner variables resolve to Blacksmith Linux/Windows as specified. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: credential_provider == false. |
| pack-gate | NOT-TRIGGERED | Tool row: packs == false. |
| windows-lane | LOCAL-PASS | Exact job's four run steps: Windows go build; Windows go test -count=1 -vet=off -run '^$' -exec /bin/true; same build/compile for tools/nogo/analyzers; Darwin go build and compile. Detached fresh/load/isolated run exit 0; script and logs: /home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/ci-windows-inner.sh, ci-windows/. These compile checks do not execute native Windows/macOS tests. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Its runs-on resolves to Blacksmith Windows Server 2025. Native runtime evidence belongs to PR CI. |

windows_reach: credential-provider-windows none (official helper exit 0); windows-lane-test none (GOOS=windows CGO_ENABLED=0 go list -test -deps over the job allowlist plus its herdr step, 36 module packages; no changed compiled/embed input; Windows-only list empty). The sole changed file is excluded on Windows, with no module/production change. Evidence: /home/jaword/projects/gc-management/.gc/artifacts/ga-9wdhr08i-gate.3ou7k8p8/windows-credential-reach.txt and windows-native-reach.json.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.
Gate PASS authorizes PR-open. Merge requires CI / required and the deferred native Windows job green on the exact PR head; merge authority is MPR.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","gate_base":"796fdf1c36c0a84f299ef50b06d942b5e7997902","gate_head":"287c4e81670b1df505bc8025b3a19866188d9455","admission":{"class":"remote","floor_gib":25.0,"free_gib":64.75299453735352,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/dolt_secure_file_priv_shell_test.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1466.304},"farm_test_seconds":15115.418,"criterion3_valid":true,"owned_topup":[],"test_counts":{"PASS":166749,"FAIL":0,"SKIP":627},"floor_topup":{"complete":true,"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":6.78,"run_max_load":12.87,"run_mean_load":10.47,"run_readings":7,"wait_first_load":6.78,"wait_max_load":6.78,"wait_mean_load":6.78,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"},"steps":[{"job":"cmd/gc","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-0.log"},{"job":"examples/gastown","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-1.log"},{"job":"internal/beads","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-2.log"},{"job":"internal/beads/beadstest","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-3.log"},{"job":"internal/beads/exec","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-4.log"},{"job":"internal/doctor","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-5.log"},{"job":"internal/runtime/herdr","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-6.log"},{"job":"internal/runtime/runtimetest","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-7.log"},{"job":"internal/runtime/tmux","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-8.log"},{"job":"test/acceptance/helpers","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-9.log"},{"job":"test/integration","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-10.log"},{"job":"fsys-darwin-compile","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-11.log"},{"job":"push-gate-lock-selftest","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-12.log"},{"job":"local-concurrency-selftest","exit_code":0,"log":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/remote/floor-logs/floor-13.log"}]},"latency_leg":{"complete":true,"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0,"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=47.82 load5=48.65 load15=23.54 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=47.82 over_threshold=0 threshold=50"]},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":101},"top_level_counts_by_reason_class":{"other":252,"environment-absence":54},"full_record":"/var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence/execution.json"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","applied":false}}
```

## Host ICU check

```text
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-9wdhr08i.c3/evidence
