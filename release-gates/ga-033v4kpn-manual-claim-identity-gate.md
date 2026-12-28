# Manual session claim identity release gate

**Verdict:** **PASS**

Bead ga-033v4kpn; review ga-a0lm3yzz; build ga-007ri2qk.
Evaluated 2026-12-21T14:52:38+00:00.
Reviewed deploy source: 82fb73c8225329b3ed022b1b76d9584b5d9a0ecf.
DEPLOY_MODE: remote; BASE_REF: origin/main; push remote: fork.
No docs/PROJECT_MANIFEST.md exists in this tree. Criteria use the shipped release-gate protocol, TESTING.md, Makefile and merged workflows.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — review ga-a0lm3yzz explicitly names the resolved reviewed source; no reviewer-added commit or carryover. |
| 2 | Acceptance criteria met | PASS — a manual unaliased session claims under its session name, equal to its runtime actor; aliases and other origins keep their precedence. All seven affected tests pass by name. Static documentation checks and complexity-diff pass. |
| 3 | Tests and required CI coverage | PASS — canonical full five-phase suite and native floor: 168065 PASS, 0 FAIL, 630 SKIP. Required split-strict workflow verdict PASS, with its baseline account kept separately below. Six CI LEAF jobs accounted below; native Windows runtime deferred to PR CI. This PASS authorizes PR-open. |
| 4 | No unresolved HIGH findings | PASS — none. Follow-ups ga-5ahr757r and ga-8deal70o are nonblocking; no adoption scenario or worker/legacy-origin widening claimed. |
| 5 | Clean branch | PASS — validation and assigned checkouts clean before the record. The record is the sole publication follow-up; the deploy branch must be clean after committing it and before push. |
| 6 | Merge state and build/vet | PASS — clean merge on pinned base; bazel build --config=remote-exec --noremote_local_fallback //... exit 0, 1531 targets. |
| 7 | Single feature theme | PASS — manual-session claim/actor agreement, its tests and matching documentation; ancestry accepts only this build/review lineage. |

merge_state: clean (origin/main@7d8f39810b575b316f67bd7b10701f5f049f1c00)
merge_validation: merge result built and vetted here
gate_base_kind: current-tip
gate_base: 7d8f39810b575b316f67bd7b10701f5f049f1c00
gate_head: 82fb73c8225329b3ed022b1b76d9584b5d9a0ecf
merge_head: 5bfcc2933e83c2c7287bc9a319d9ef28761c5f10
merge_tree: f703957b67e5963bba09c612008ecea38c7cda8e

Preflight: no PR was named. The commit-to-pulls and team-authored source-head searches returned empty lists. This is a first-PR gate. The source branch is provenance only.

C2 code/static evidence: hookClaimAssigneeIdentity receives GC_SESSION_ORIGIN. Manual origin uses alias, session name, session ID, then agent fallbacks; all other origins retain the old chain. Four stale phrases are absent, and the design doc names neither the obsolete raw-bd guard test nor packlint. SESSION-ID-016 records the claim behavior without claiming an adoption test. The review's remaining legacy-record edge and adoption coverage are tracked separately. The builder recorded assertion-based RED with the origin accepted but ignored, then GREEN; fresh deploy evidence is the independent run below.

fast_lane: PASS before the suite
format_lane: fresh-tree-run.sh → gate-base.sh run → run-pinned-lint.sh → make fmt-check; exit 0
policy_lane: same chain → make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks; exit 0
drift_lane: own fresh view → gate-base.sh run → make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code; exit 0
acceptance_complexity_lane: own fresh view → gate-base.sh run → make complexity-diff; no threshold changes; exit 0

FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-033v4kpn.iLuSdQ head=5bfcc2933e83 tree=f703957b67e5 dir=/var/tmp/gc-fresh-tree.ljvmiK modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-033v4kpn.iLuSdQ,bazel-out,bazel-testlogs

FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-033v4kpn.iLuSdQ head=5bfcc2933e83 tree=f703957b67e5 dir=/var/tmp/gc-fresh-tree.zVeBHo modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-033v4kpn.iLuSdQ,bazel-out,bazel-testlogs

FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-033v4kpn.iLuSdQ head=5bfcc2933e83 tree=f703957b67e5 dir=/var/tmp/gc-fresh-tree.5ZWELv modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-033v4kpn.iLuSdQ,bazel-out,bazel-testlogs

FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.ga-033v4kpn.iLuSdQ head=5bfcc2933e83 tree=f703957b67e5 dir=/var/tmp/gc-fresh-tree.p30XlE modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.ga-033v4kpn.iLuSdQ,bazel-out,bazel-testlogs

Pinned formatter/linter 2.14.0 resolved to 2.14.0, mismatch=false. Hooks are active. An initial C6 launcher used unsupported --poll; the wrapper exited 2 before any build ran. Corrected --poll-interval launch produced the sole actual build result. No test was retried. Known-red precheck proceeds: stale tracker ga-1ptv4jey's check-routed-test-rows passes on this merge tree.

heavy_mode: none
HEAVY_MODE mode=none shard_required=- watch=-

test_cmd_scope: full-suite
test_exec_mode: remote-exec
waiver_ref: none
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-tagged owned test)
failure_attribution: none in the standard suite

test_cmd:

test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

The canonical unit leg is make -k check, followed by acceptance, integration packages, full integration excluding the two latency tests, and the separate clear-probe latency leg. Results are forced fresh and remote, with no local fallback. Every phase's BEP has no cached, retried or other-strategy results and an empty error list.

test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/evidence/remote/logs
test_counts: {"FAIL": 0, "PASS": 168065, "SKIP": 630}
diff_tests_executed:
  TestClaimIdentityByOriginKeepsPoolAndAliasShapes PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-088cc38d26d094729229.log)
  TestCmdHookClaimUnaliasedManualSessionClaimsUnderItsSessionName PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-cd6930bb0d0da8646500.log)
  TestHookClaimAssigneeIdentityManualOriginFallbacks PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-5a9df316125cd0aeff2e.log)
  TestHookClaimAssigneeIdentityPrecedence PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-263adabefbd9bcdb5787.log)
  TestManualUnaliasedSessionClaimAndCloseIdentity PASS (integration-packages-75af79934639abaae69c.log, unit-912ab643330b35bd0b6b.log)
  TestPoolWorkerClaimAndCloseIdentity PASS (integration-packages-074fc6c34a1fb2577127.log, unit-f93a0ca96ccc61d0cae9.log)
  TestPoolWorkerClaimIdentityDistinguishesOccupantsOfOneSlot PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-fd5e3580c03ca31d577c.log)

split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1496.636, "ok": true, "owed": true, "reason": "the change touches cmd/gc/cmd_hook.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
The workflow's own verdict step passed: 0/30 ratchet-failing shards, 0/30 shards with new failing tests, no missing reports. Its raw account is separate: 21117 PASS, 385 existing-baseline FAIL, 155 top-level SKIP. All seven owned tests also PASS in this lane. The existing known-failures baseline and verdict script are unchanged by this diff; the workflow judge, not a deployer waiver, accepts that baseline.

skip_inventory: 688 events including subtests, 491 distinct package/test pairs and 319 source sites. Every site is UNCHANGED with line_in_hunk=no and func_touched=no; zero unresolved. The aggregate suite count contains 630 column-0 SKIP lines. Added hookClaimIdentityFromRuntimeEnv is called only by four owned tests (the pool identity/close, manual identity/close and origin-shape tests); it cannot reach an untouched test.

skip_justification: no owned test skipped. Target-matched pinned-base proofs reproduce the same cmd/gc reasons: 195 main-unit, 73 integration, 4 exec-backend and 195 strict-target SKIP events, with no new/reason-changed/diff-owned/no-reason/unjudged result. The initial aggregate comparison mistakenly compared the exec-backend variant with the main target; that mismatch is retained and resolved by its own target's base run, with no gated-tree retry. Native top-up skips are inventoried: unchanged store-fixture shapes that cannot hold a row, opt-in replay/live journeys, coverage-input guards and platform/capability constraints. Other packages cannot import the changed CLI main package; the only internal/session Go change is a comment. Full source-site and shared-hunk evidence is retained.

Observed host load:
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.17 run_max_load=13.22 run_mean_load=10.29 run_readings=44 wait_first_load=10.17 wait_max_load=10.17 wait_mean_load=10.17 wait_readings=1 read_errors=0
native_floor_load: {"read_errors": 0, "run_max_load": 12.79, "run_mean_load": 11.12, "run_readings": 7, "run_start_load": 9.98, "threshold": 15, "wait_first_load": 9.98, "wait_max_load": 9.98, "wait_mean_load": 9.98, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
native_floor_remote_slot: {"outcome": "released", "released": true}

test_bd: isolated-test-run:   pinned test bd (gm-i3csn7): GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.ga-033v4kpn.iLuSdQ/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'

ci_required_closure: ci_required_triggers.py on merged tree, pinned base and reviewed source, push mode fork; exit 0; merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status
ci_required_accounting:

runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=(temporary file) python3 .github/workflows/scripts/runner_policy.py; exit 0; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/ci-accounting/runner-policy.log
changes | LOCAL-PASS | ci_required_triggers.py on merged workflow; exit 0; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/ci-accounting/closure.txt
credential-provider-windows | NOT-TRIGGERED | credential_provider and shared filters do not match; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/ci-accounting/closure.txt
pack-gate | NOT-TRIGGERED | packs and shared filters do not match; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/ci-accounting/closure.txt
windows-lane | LOCAL-PASS | whole-module Windows build/test compilation, tools/nogo Windows analyzer build/test compilation, macOS whole-module build/test compilation; exit 0; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/ci-accounting/windows-lane.log
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows=blacksmith-4vcpu-windows-2025; independent reach /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/ci-accounting/native-windows-reach.txt

windows_reach: credential-provider-windows none (not triggered); windows-lane-test independently reaches:
internal/session/REQUIREMENTS.md
internal/session/assignee_identities.go

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

The Windows/macOS compile job's own commands pass. Cross-compilation is not a native Windows runtime result. Merge requires CI / required green on the exact PR head and the deferred windows-lane-test successful (or skipped only by its own path filter).

Full execution.json retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/evidence/execution.json; SHA256 c0b4947e406335567b176adec5f05c82d4f1acc01e1e430cc310041c9d93ea41.

Full skip inventory retained: 5506 lines; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/skip-audit/inventory.json; SHA256 82a1c4dac3276aea3bf2ca026a930caca514e86ea326ee33b42fd852816fae8e.

Full skip site proof retained: 319 lines; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/skip-audit/site-audit.txt; SHA256 13986a02f5e8f302ab91b114557964c037f3d4c263f14b577824a0cd98453a0b.

Full main unit BASE comparison retained: 196 lines; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/skip-base/unit-main-matched-compare.txt; SHA256 cf0d53bf961864e8834f97982f8cf2aa44e9da661f8a62262d1a6a34d04b57c6.

Full integration BASE comparison retained: 75 lines; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/skip-base/integration-matched-compare.txt; SHA256 389059da5e3392bc96936e291587704308ccff856c0d1044ddf539f6ddb5d859.

Full exec BASE comparison retained: 5 lines; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/skip-base/exec-matched-compare.txt; SHA256 ef49d3c563963ca2d8c38c975f98eb4714e62f131e7bcf7063e44bf9cf2ef393.

Full strict BASE comparison retained: 196 lines; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/skip-base/strict-matched-compare.txt; SHA256 623ca84512db77740e276dbe9d79de946f76af00c8be6ead378a733bb6ddb9b8.

Full strict workflow result retained: 14 lines; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/evidence/remote/split-strict/result.json; SHA256 9b62495bb6def88cc7dab516578fd5488d39701a083eb036a907b33bdf51e0a0.

Full strict by-name result retained: 63 lines; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/split-strict-by-name.txt; SHA256 08bfd8b3141f0a52aab008e8d8b782db617a9c1c2ada9c520ceb13d4b206a3cd.

Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/ci-accounting/closure.txt; SHA256 56b2ddc1982ae828bdf190f0dc32dc75a3eb90a2e73e215a53f00f0947a44c27.

Full native Windows reach retained: 32 lines; /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/proof/ci-accounting/native-windows/reach.json; SHA256 c6c35f362ff5530ed1b586a11c2e4446c2656a8ef80d53220229e79afb9280da.

Compact execution record:

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/evidence/remote","gate_base":"7d8f39810b575b316f67bd7b10701f5f049f1c00","gate_head":"82fb73c8225329b3ed022b1b76d9584b5d9a0ecf","admission":{"class":"remote","floor_gib":25.0,"free_gib":51.20750045776367,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"7d8f39810b575b316f67bd7b10701f5f049f1c00","head":"82fb73c8225329b3ed022b1b76d9584b5d9a0ecf","merge":"5bfcc2933e83c2c7287bc9a319d9ef28761c5f10","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"16bb61df2534f9f3c90305d87620ebcc867ec85a2cbcb7eba15fd1b54aae710c"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/cmd_hook.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1496.636},"farm_test_seconds":15144.791,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":59.093,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=61.99 load5=67.96 load15=35.10 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=44.39 load5=63.55 load15=34.35 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=44.39 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 33.95 59.92 33.78 15/1008 41687"],"window":{"readings":5,"max_load1":"44.39","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43739}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":9.98,"run_max_load":12.79,"run_mean_load":11.12,"run_readings":7,"wait_first_load":9.98,"wait_max_load":9.98,"wait_mean_load":9.98,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":220093}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":168065,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestClaimIdentityByOriginKeepsPoolAndAliasShapes PASS (integration-packages-514989cc035c0e9a8ff5.log, unit-088cc38d26d094729229.log)\n  TestCmdHookClaimUnaliasedManualSessionClaimsUnderItsSessionName PASS (integration-packages-2ab73b52d8fd4dc346df.log, unit-cd6930bb0d0da8646500.log)\n  TestHookClaimAssigneeIdentityManualOriginFallbacks PASS (integration-packages-c2ab4e7d4735e1bd66a7.log, unit-5a9df316125cd0aeff2e.log)\n  TestHookClaimAssigneeIdentityPrecedence PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-263adabefbd9bcdb5787.log)\n  TestManualUnaliasedSessionClaimAndCloseIdentity PASS (integration-packages-75af79934639abaae69c.log, unit-912ab643330b35bd0b6b.log)\n  TestPoolWorkerClaimAndCloseIdentity PASS (integration-packages-074fc6c34a1fb2577127.log, unit-f93a0ca96ccc61d0cae9.log)\n  TestPoolWorkerClaimIdentityDistinguishesOccupantsOfOneSlot PASS (integration-packages-bf8ed8ba46004086b3b9.log, unit-fd5e3580c03ca31d577c.log)\nGATE_TEST_EVIDENCE_RESULT ok: 7 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-033v4kpn.c3/evidence
