# Dolt ingress NetworkPolicy release gate

**Verdict:** **PASS**

Date: 2026-12-16 UTC. Deploy ga-65x4gm7i; build ga-02j7rgwp; review ga-1ptokq2q. Remote repository gastownhall/gascity; base branch main; push remote fork.
Reviewed source: `31b82571f0c02e70282ecf8ce83b7b7b619ba4a4`. Tested clean merge: `bfa2f486786ca5192140fedbc0a3727265f01926`. Pinned base: `70e9d041ee2bba32ba45bc6bba958c96b829d21a`.
Publication: `deploy/ga-65x4gm7i-gate`, reviewed source plus one record-only commit. No rebase, force-push or merge by deployer.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — review accepts 4d229980affe0fd3f0c92f9e58893957b0a6e485; mechanical review carryover to the source was recomputed and accepted (below). |
| 2 | Acceptance criteria | PASS — AC1–12 accounted below; policy/label shape only, live CNI behavior belongs to separate scope F. |
| 3 | Full tests | PASS — canonical fresh remote full suite, owned test PASS by name, native floor complete; strict skip proofs and all six CI leaves accounted below. |
| 4 | No unresolved HIGH findings | PASS — review security findings explicitly none at blocker, major or minor severity. |
| 5 | Final branch clean | PASS — publication guards require the reviewed source plus only this committed report and an empty git status before push. |
| 6 | Merge state/build | PASS — clean merge against pinned base; Bazel default build/nogo for all1531 targets, remote/no local fallback, exit0 (82.719s). |
| 7 | Single feature theme | PASS — three source files add Dolt ingress policy, its shape test and BUILD wiring. |

Post-review amendment: head `a45fcbb` follows the reviewed source `31b8257` and adds the beads-runner ingress peer and its subtests (`/sources/beads-runner`, `/sources/managed-by-only`). The RED/GREEN, mutation and 17-case figures below belong to `31b8257`; current-head evidence is the focused `bazel test //internal/runtime/k8s:k8s_test --test_filter='^TestDoltNetworkPolicy$'` run.

review_carryover_verified: `4d229980affe0fd3f0c92f9e58893957b0a6e485` -> `31b82571f0c02e70282ecf8ce83b7b7b619ba4a4` mechanical-conflict patch-id c9a7fafa5d0ca973020da2bf167bf9cb4faae1a4 files=internal/runtime/k8s/BUILD.bazel.
merge_state: clean (origin/main@70e9d041ee2bba32ba45bc6bba958c96b829d21a)
gate_base_kind: current-tip
gate_base: 70e9d041ee2bba32ba45bc6bba958c96b829d21a
gate_head: 31b82571f0c02e70282ecf8ce83b7b7b619ba4a4
merge_validation: PR-open evidence covers the pinned merged tree; MPR verifies actual merge-time tree/CI. The deployer never merges.

## Acceptance evidence

- AC1–4: TestDoltNetworkPolicy/object, /destination, /ingress and /peers verify one strict networking.k8s.io/v1 object in gc, exact app:dolt destination, one ingress rule, TCP3307 matching StatefulSet/Service, and precisely the three namespace-local pod-only selectors (app: gc-agent, app: gc-controller, gc/component: beads-runner). No egress restriction or guessed network exception.
- AC5: /sources uses the real buildPod entry with fake operations and checked-in controller/beads-runner (label read from `contrib/beads-scripts/gc-beads-k8s`)/mcp-mail labels. The current merged controller deploy helper still exposes no pod labels, so the prescribed script-literal fallback applies (controller-label-fallback-proof.txt). No shell harness, cluster or credential use for this policy proof.
- AC6: retained tests-only RED resolves to aa302846abf3e8327450bcee03952e1c19f60fe7 and lacks the manifest; old GREEN 4d229980affe0fd3f0c92f9e58893957b0a6e485 and accepted source share the same test blob 0dec3918da2da3d7868609e970aa30dd8bfcd546 and identical policy bytes. RED's five missing-file assertion failures and GREEN's17 PASS lines were read/hashed as process inputs (tdd-source-integrity.json, historical-tdd-proof.json). Fresh current merged-tree execution independently passes all17 cases.
- AC7: six fresh uncommitted mutations each fail the expected named subtest: empty-from and namespace-selector -> /peers; port-3308 and egress-type -> /ingress; rename-agent -> /sources/agent; target-mcp-mail -> /destination/dolt. Mutation .diff/.log files retained; exact original restored and final focused GREEN17PASS/0FAIL/0SKIP. mutation-results.json.
- AC8: Bazel source/dependency/data wiring verified, generated BUILD sync leaves no diff, default-config nogo/full build passes, make check's suite/guards passed fresh, check-hooks confirms active .githooks. Gate-record commit uses active pre-commit; publication uses only the canonical qualifier/push guard. The conditional directory-wide install-order test has not landed on current main, so that conditional remains inapplicable.
- AC9: no production Go export/interface/provider behavior, process/listener/sleep/env resource site, census/baseline, unrelated policy or manifest edit. Source diff is exactly three files; no cluster/credential action for this proof.
- AC10: actual pinned-base and merged complexity-check each exit2 with byte-identical diagnostics, SHA256 f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90. Pinned complexity-diff exits0 and reports no threshold changes; zero-growth form(ii), no waiver or baseline rewrite. complexity-{base,merge,diff}.log.
- AC11: PR text includes Refs #9522, scope B/design ga-1s0osmz7, exact focused command/named results/RED-GREEN/mutation evidence, documented-install compatibility, CNI dependence, selectable labels, additive policies, node/local exceptions, and controller create/exec limits. Live enforcement/connectivity/probes/port-forward are explicitly scope F, not claimed proved or waived.
- AC12: fresh fetch still main 70e9d041ee2bba32ba45bc6bba958c96b829d21a; no existing NetworkPolicy under contrib/k8s (git grep exit1), controller label remains gc-controller, and no new excluded shipped Dolt client or reopen trigger found. Approval is scope B only. The third peer, the beads runner (`gc/component: beads-runner`), is required: the controller's exec beads provider dials Dolt from that pod. The policy's YAML header notes this peer is temporary until Dolt has accounts.

## Runtime test evidence

test_cmd_scope: full-suite
test_exec_mode: remote-exec
criterion3_valid: true
fallback_reason: none
heavy_mode: none
waiver_ref: none (gascity has no waiver path)
failure_attribution: none
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-only owned test)
test_counts: 167258 PASS / 0 FAIL / 630 SKIP, top-level result lines summed over607 logs; repeated jobs count separately, not unique test identities.
diff_tests_executed: TestDoltNetworkPolicy PASS by the canonical lane-aware reader, including17 named cases in each default/integration target; no owned SKIP/FAIL. c3-by-name.txt; actual raw test logs retained.

Exact canonical phase commands/flags:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

| Phase | Fresh remote result actions | Farm test seconds | Result |
|---|---:|---:|---|
| unit | 452 | 5260.794 | PASS |
| acceptance | 26 | 1446.782 | PASS |
| integration-packages | 97 | 4461.638 | PASS |
| integration-full | 17 | 1766.083 | PASS |
| integration-latency | 1 | 70.134 | PASS |

test_exec_bep: 593/593 result actions remote, cache flags0, other-strategy0, retry0, valid phase windows and terminal verdicts; /var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/remote/<phase>.bep.json and <phase>.evidence.json.
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 49.86119842529297, "waited_seconds": 0.001}
farm_test_seconds: 13005.431 (aggregate action time)
delta_gate: shadow/full/not-gate-pr; no narrowing.
split_strict: not required, no storage glob touched; computed plan owed=false/ok=true.
owned_topup: none needed.
floor_topup: complete14/14 exit0; mandatory beadstest, Darwin compilation, runner self-tests and every remote environment-absence package included. /var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/remote/floor-topup.json and floor-logs/ retained. Remote slot released before native work.
latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS; complete=true, rc0, measured; no latency name ran in main integration. /var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/remote/latency-leg.json.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 13.08
run_max_load: 15.68
run_mean_load: 14.73
run_readings: 7
These fields describe the native floor; remote admission does not wait on local load. Other lane load observations follow below.

## Skip, policy and drift proofs

skip_inventory: /var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/remote/skip-inventory.json,614 remote observations classified {"environment-absence": 103, "other": 511}; native top-up outcomes retained separately.
skip_justification: all319 printed source sites UNCHANGED, zero unresolved; no changed existing test body. SHARED-HUNKS are the new test-only helpers doltPolicyReadFile, decodeDoltPolicyFile, readDoltPolicy, doltPolicyAgentPod, doltPolicySelector and doltPolicyPeers; their calls are confined to the new test file. Conservative test-binary import closures nevertheless select cmd/gc/internal/runtime for same-name base measurements; all five affected jobs match the pinned base. Remaining skip packages cannot reach those new test-only functions. No production Go changed. Audits: skip-sites-merged.txt, skip-reach.json, helper-call-sites.txt and base-skips/.

```text
job-0 integration-packages //cmd/gc:gc_test: COMPARE-SUMMARY head_skips=73 judged=73 pre-existing=73 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a05)
job-1 unit //cmd/gc:gc_sim_exec_test: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
job-2 unit //cmd/gc:gc_test: COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
job-3 unit //internal/runtime:runtime_test: COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
job-4 floor cmd/gc: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

policy_lane: PASS — pinned format, remote nogo make lint, check-release-dist-ignore/check-routed-test-rows/check-split-topology-rows/check-residency-boundary/check-hooks, each own fresh view/pinned gate-base.
drift_lane: PASS — BAZEL_SYNC_FLAGS=--config=remote-exec make bazel-sync then git diff --exit-code in a separate fresh view.
known_red_precheck: proceeded once; check-routed-test-rows green, tracker ga-1ptv4jey stale, not a blocker.

```text
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.04 run_max_load=13.46 run_mean_load=12.82 run_readings=7 wait_first_load=12.04 wait_max_load=12.04 wait_mean_load=12.04 wait_readings=1 read_errors=0
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.52 run_max_load=13.15 run_mean_load=13.04 run_readings=2 wait_first_load=11.52 wait_max_load=11.52 wait_mean_load=11.52 wait_readings=1 read_errors=0
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.88 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.88 wait_max_load=12.88 wait_mean_load=12.88 wait_readings=1 read_errors=0
complexity: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.22 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.22 wait_max_load=13.22 wait_mean_load=13.22 wait_readings=1 read_errors=0
base-job-0: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.63 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.63 wait_max_load=13.63 wait_mean_load=13.63 wait_readings=1 read_errors=0
base-job-1: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.65 run_max_load=15.45 run_mean_load=14.71 run_readings=4 wait_first_load=13.65 wait_max_load=13.65 wait_mean_load=13.65 wait_readings=1 read_errors=0
base-job-2: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.55 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=13.55 wait_max_load=13.55 wait_mean_load=13.55 wait_readings=1 read_errors=0
base-job-3: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.95 run_max_load=13.57 run_mean_load=13.57 run_readings=1 wait_first_load=13.95 wait_max_load=13.95 wait_mean_load=13.95 wait_readings=1 read_errors=0
base-job-4: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.30 run_max_load=13.83 run_mean_load=13.28 run_readings=2 wait_first_load=13.30 wait_max_load=13.30 wait_mean_load=13.30 wait_readings=1 read_errors=0
ci-runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.70 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.70 wait_max_load=12.70 wait_mean_load=12.70 wait_readings=1 read_errors=0
ci-windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.49 run_max_load=20.58 run_mean_load=15.04 run_readings=7 wait_first_load=11.49 wait_max_load=11.49 wait_mean_load=11.49 wait_readings=1 read_errors=0
```

## Required CI leaves

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.q5dlgr8a/tree 70e9d041ee2bba32ba45bc6bba958c96b829d21a 31b82571f0c02e70282ecf8ce83b7b7b619ba4a4 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; six LEAF jobs. Raw ci-required/closure.txt. check/ci-required are aggregators with no separate status. Runner-policy resolves Linux to Blacksmith Ubuntu and Windows to blacksmith-4vcpu-windows-2025.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact workflow script, pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH empty; rc0. ci-runner-policy unit logs and ci-required/runner-policy.out. |
| changes | LOCAL-PASS | ci_required_triggers.py merged-tree closure rc0; packs, credential_provider and shared do not match, suite_mode filtered. |
| credential-provider-windows | NOT-TRIGGERED | needs.changes.outputs.credential_provider == 'true'; path filter no match. |
| pack-gate | NOT-TRIGGERED | needs.changes.outputs.packs == 'true'; path filter no match. |
| windows-lane | LOCAL-PASS | Four exact workflow run steps with separate cwd/env/exit checks, all rc0; Windows and macOS build/test compilation, nogo analyzer Windows compilation. Not native runtime results. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to blacksmith-4vcpu-windows-2025; own allowlist/selectors/herdr build closure computed at merged tree, Windows/CGO0, default+integration tags; no diff paths reached. Full cross-compilation passed separately. |

windows_reach: native windows-lane-test's own nine-root allowlist/selectors/herdr/selector-program closures, Windows/CGO0 with default+integration tags, reach none of the three diff paths; ci-required/windows-native-reach.json. Credential-provider helper also rc0/no changed input; its diagnostic closure list is in credential-windows-reach.stderr. Cross-platform compilation is not native test execution.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
This PASS authorizes opening the PR only. MPR watches its CI and merges only with CI / required green at the exact head and the deferred native Windows job successful (its EVERY-PR condition cannot be treated as a path skip).

Evidence root: /var/tmp/gc-gate-ga-65x4gm7i-20261216.n9a9t_ry; raw per-job logs kept at /var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/remote/logs.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/remote/logs
execution_record: /var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence/execution.json; SHA256 aaf0a0069e07dc72e66df132ddb2dcbb0aff6a7d9b37fb5a5bdb59ef10a910e1. Full record, raw inventories,319 site details and log digests stay outside this compact checklist.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-65x4gm7i.c3/evidence
