# Release gate: bounded Claude nudge input sweep

**Verdict:** **PASS**

Deploy ga-3xhn77ec; build/parent ga-bxqzimxh; review ga-e07xal61. Evaluated 2026-12-15T04:20:08+00:00.
Reviewed commit: f8bc2e8ce97b7f9e0dfa473bfa469293ac9ca597
Gate base: 4138e38e14dd6fe3ce76e1653ef178902e8be627; merged scratch: 6e0fcb3ea2068e471af08bba59c6b742d0f06f4a.
deploy_mode: remote; base_branch: main; push_remote: fork
merge_state: clean (origin/main@4138e38e14dd6fe3ce76e1653ef178902e8be627)
gate_base_kind: current-tip
merge_validation: merge result built, vetted, and tested; Gas City merge queue revalidates its merge group at landing.
waiver_ref: none

| # | Criterion | Verdict and evidence |
|---|---|---|
| 1 | Review PASS | PASS: ga-e07xal61 explicitly passes the exact resolved reviewed SHA. No carryover or reviewer-added changes. |
| 2 | Acceptance criteria | PASS: T1–T9, row boundary, tokenizer cliff, targeting and refusals verified by tests/code. Zero complexity growth. Approved mitigation claim and all three tradeoffs are present in the prepared PR body; PR-open verifies the uploaded body before handoff. Parent remains open until actual merge. No live herdr operation or cutover. |
| 3 | Tests and CI accounting | PASS: five fresh remote phases; 14 local floor steps; all ten owned tests pass by name; required job accounts below. 167083 PASS, 0 FAIL, 630 SKIP, summed top-level results per job. Native Windows job deferred to PR CI. This PASS authorizes PR-open only. |
| 4 | No unresolved HIGH findings | PASS: reviewer style/security/spec notes contain no HIGH finding. Accepted mitigation limitations remain explicit. |
| 5 | Clean branch | PASS: source tree clean before the gate record; this record is the sole publication-commit change, with a clean-status check required after commit. |
| 6 | Merge/build/vet | PASS: merged tree built with bazel build --config=remote-exec --noremote_local_fallback //... (nogo/vet included), 1531 targets, rc=0. Scratch merge hooks off. |
| 7 | One feature theme | PASS: two reviewed commits; five source files, all under internal/runtime/herdr; one bounded nudge mitigation. |

## Acceptance and fast lane

AC1–AC3: readable Claude marker only; fixed 16-pair sweep after blocked/read-error gate and before unchanged delivery. Failed sweeps send no nudge. T1–T9 and boundary/tokenizer/refusal tests pass in both unit and integration-packages. Reviewer independently replayed all eight required mutants with named kills; this gate reran the full suite.
AC4: pinned-base and merged make complexity-check both exit2 with identical 294 offender rows. Pinned make complexity-diff exits0 and prints complexity: no threshold changes. Baseline unchanged; zero-growth form ii.
AC5: PR draft copies the source amended claim verbatim and explicitly discloses residue past about eight rows, discarded human drafts/no attach probe, and model-only proof. Exactly16 pairs/32 control bytes; 2*pairs<64. AC6: no live herdr action; real key/atomicity check remains an operator-owned cutover precondition. AC7: source ga-bxqzimxh stays open, unassigned, unrouted parent-record until actual merge.

fast_lane: PASS before any suite launch.
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test -> PASS.
policy_lane: make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback" -> PASS.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback"; git diff --exit-code -> PASS.
Each lane ran in its own fresh view through gate-base.sh run. make check-hooks: active .githooks, PASS.
known_red_precheck: proceed, check-routed-test-rows green; no hold.
format: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.18d3UV head=6e0fcb3ea206 tree=adff0f66cb26 dir=/var/tmp/gc-fresh-tree.HrPZiK modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.18d3UV,bazel-out
format: GATE_BASE_RECORD base=4138e38e14dd6fe3ce76e1653ef178902e8be627 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.HrPZiK
lint: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.18d3UV head=6e0fcb3ea206 tree=adff0f66cb26 dir=/var/tmp/gc-fresh-tree.lsXvDe modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.18d3UV,bazel-out
lint: GATE_BASE_RECORD base=4138e38e14dd6fe3ce76e1653ef178902e8be627 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.lsXvDe
drift: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.18d3UV head=6e0fcb3ea206 tree=adff0f66cb26 dir=/var/tmp/gc-fresh-tree.uBKNpT modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.18d3UV,bazel-out
drift: GATE_BASE_RECORD base=4138e38e14dd6fe3ce76e1653ef178902e8be627 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.uBKNpT

## Test evidence

test_cmd_scope: full-suite
heavy_mode: none (computed classifier)
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
failure_attribution: none; no failed test waived or retried into PASS.
test_log_dir: /var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/criterion3/evidence/remote/logs
execution_record: /var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/criterion3/evidence/execution.json

test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/criterion3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/criterion3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/criterion3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/criterion3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/criterion3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

diff_tests_executed:
  TestClaudeNudgeGateAndClearFailures PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClaudeNudgeGateStatuses PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClaudeNudgeMarkerAndAgentlessSelection PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClaudeNudgePreservesPostSweepRefusals PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClaudeNudgeSweepBurstBound PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClaudeNudgeSweepReachBoundary PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClaudeNudgeSweepsBeforeMultilinePointer PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestClaudeNudgeSweepsDraftAndHistory PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestComposerFakeRowRelativeKeys PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
  TestComposerFakeTokenizerCliff PASS (integration-packages-0ba2c1cd80ef2ec12177.log, unit-d920ddbd08781200929a.log)
GATE_TEST_EVIDENCE_RESULT ok: 10 diff-owned tests verified by name


skip_justification: no owned test skipped. Complete inventory retains every remaining reason. Environment-absence cases were topped up locally by package; all 14 steps passed. Other skips are unchanged platform/profile/precondition gates outside this bounded delivery change. Seven live-herdr skips in the changed package are specifically unchanged by --site and independently reproduced at the pinned base for the same reason: head_skips=7, pre-existing=7, new=0, reason-changed=0, diff-owned=0. The changed test helpers are confined to new fake tests, whose conditional init immediately returns in the normal test image. Live tests return at unchanged requireLiveHerdr before changed delivery code. No live compatibility is claimed.
Skip proof: /var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/skip-compare.txt, skip-sites.txt, owned-merged-explain.txt, skip-base.normalized.log.

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 13.47
run_max_load: 37.08
run_mean_load: 21.02
run_readings: 57
The outer chain tracks host load across the remote run. The separate local floor waited600s and timed out; its load and passing results are below. A timed-out wait is not a waiver or a failure.

Compact execution account; full inventories and per-job records remain at execution_record:

```json
{"test_exec_mode":"remote-exec","test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"fallback_reason":null,"admission":{"class":"remote","floor_gib":25.0,"free_gib":56.56626510620117,"waited_seconds":0.001,"cap":2},"farm_test_seconds":12299.474,"test_cmd_scope":"full-suite","test_counts":{"PASS":167083,"FAIL":0,"SKIP":630},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56}},"owned_topup":[],"floor_topup":{"complete":true,"steps":14,"all_exit_zero":true,"load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":36.06,"run_max_load":34.43,"run_mean_load":29.14,"run_readings":7,"wait_first_load":15.95,"wait_max_load":36.94,"wait_mean_load":30.26,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"latency_leg":{"verdict":"measured","results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=36.14 load5=36.24 load15=19.83 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=9 max_load1=36.14 over_threshold=0 threshold=50"]},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","applied":false,"base":"4138e38e14dd6fe3ce76e1653ef178902e8be627","head":"f8bc2e8ce97b7f9e0dfa473bfa469293ac9ca597","merge":"6e0fcb3ea2068e471af08bba59c6b742d0f06f4a"}}
```

## Required CI jobs

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.18d3UV 4138e38e14dd6fe3ce76e1653ef178902e8be627 f8bc2e8ce97b7f9e0dfa473bfa469293ac9ca597 fork; ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs. check is an aggregator and has no separate status.

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=... python3 .github/workflows/scripts/runner_policy.py; rc0; /var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/ci-accounting/runner-policy.log and runner-policy.out. |
| changes | LOCAL-PASS | Closure tool above; packs, credential_provider and shared filters false; /var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/ci-accounting/closure.txt. |
| credential-provider-windows | NOT-TRIGGERED | Tool: needs.changes.outputs.credential_provider is false. |
| pack-gate | NOT-TRIGGERED | Tool: needs.changes.outputs.packs is false. |
| windows-lane | LOCAL-PASS | Exact six Windows/Darwin build/test-compile commands below, fresh/isolated/load-gated; rc0; /var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/ci-accounting/windows-lane.output.log. Compile only, no native Windows/macOS test PASS claimed. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Runner resolves to blacksmith-4vcpu-windows-2025. Its own Windows test closure (allowlist plus explicit herdr prompt-suffix step) reaches the five changed herdr paths; /var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/ci-accounting/native-windows-reach.txt. |

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
windows_reach: internal/runtime/herdr/BUILD.bazel, internal/runtime/herdr/claude_clear.go, internal/runtime/herdr/claude_clear_test.go, internal/runtime/herdr/composer_fake_test.go, internal/runtime/herdr/provider.go
The new composer tests have Linux execution and Windows/Darwin compile proof; the native job selects its existing herdr prompt-suffix test. Merge requires CI / required green on the exact head and the deferred native job successful.

Windows/Darwin job commands:

```sh
set -euo pipefail
GOOS=windows go build ./...
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
(
  cd tools/nogo
  GOOS=windows go build ./analyzers/...
  GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
)
GOOS=darwin go build ./...
GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.18d3UV head=6e0fcb3ea206 tree=adff0f66cb26 dir=/var/tmp/gc-fresh-tree.oVSvKM modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.18d3UV,bazel-out,bazel-testlogs
LOAD_GATE_SUMMARY threshold=15 waited_seconds=150 wait_timed_out=0 run_start_load=14.89 run_max_load=19.02 run_mean_load=17.45 run_readings=7 wait_first_load=20.15 wait_max_load=20.15 wait_mean_load=17.42 wait_readings=6 read_errors=0

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-deploy-ga-3xhn77ec.VHlLSH/runs/ga-3xhn77ec.c3/evidence
