# ZCode PTY lifecycle waits release gate

**Verdict:** **PASS**

- Deploy bead: ga-6hmzohos; build: ga-abppfoc0; review: ga-cx5s3l0l.
- Reviewed source: `6769965d5ca7494dfa4559bfd7db64467efa3e2a` (resolved as a commit). Provenance branch: builder/ga-abppfoc0; publication branch: deploy/ga-6hmzohos-gate.
- Canonical merge: `85d936ab2959cf1329a14522ebee07a4d41547a9`; tree: `ca92290cf7f26e895d9e689e1b8ed315c0ee67e9`.
- gate_base: 8f4af9dc86b319d964be8feb84bc133206fb212d; gate_base_kind: current-tip.
- merge_state: clean (origin/main@8f4af9dc86b319d964be8feb84bc133206fb212d; files: none).
- merge_validation: merge result built and vetted here.
- DEPLOY_MODE: remote; PUSH_REMOTE: fork. The required origin HEAD dry-run refused the shared scratch remote as non-fast-forward; no actual push to it.
- Evaluated: 2026-12-19T14:50:18.567465+00:00. Evidence root: /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-cx5s3l0l verdict pass names the exact source; no carryover or reviewer-added commit. |
| 2 | Acceptance criteria met | PASS | Cause is recorded on ga-abppfoc0 and ga-5rhk2q3w. The two private tests wait for turn completion/in-flight/failure events. Their own process groups are frozen briefly to reproduce starvation; assertions and the 20s wait budget remain. STUB_SLEEP=60 is a ceiling. Both tests PASS in the full fresh gate and independently in the local Linux sandbox. The resource ledger shrinks fixed_sleep 14 to 13. |
| 3 | Full tests and required jobs | PASS | Five fresh remote phases, all 14 native floor steps, by-name owners, source-site skip proof, six CI leaf accounts, and local acceptance below. |
| 3a | Failure attribution | PASS | No failed test or lane; no attribution or waiver used. |
| 3b | Fast format/policy/drift | PASS | Each ran in a separate pinned fresh view before suite setup; all rc0. Pinned golangci-lint 2.14.0; make lint/nogo and shell guards/check-hooks; make bazel-sync plus git diff --exit-code. |
| 3c | CI-config change | PASS | n/a: neither source file changes CI configuration. |
| 3d | Heavy classifier | PASS | HEAVY_MODE mode=none shard_required=- watch=-. |
| 3e | CI-required accounting | PASS | Six leaves accounted below; native Windows deferred to the PR with reach none. |
| 3f | Delta gate | PASS | Shadow decision full, reason not-gate-pr; no narrowing applied. |
| 4 | No open HIGH findings | PASS | Reviewer style/security/spec notes contain none. |
| 5 | Clean final branch | PASS | Canonical source tree was clean at the independent post-run check. Publication adds only this gate record to the reviewed source; an empty final git status is required after its commit, before push. Inherited reports are preserved separately and restored afterward. |
| 6 | Merge-state/build | PASS | Strict Bazel remote build/nogo terminal rc0; build BEP overallSuccess=true, SUCCESS; scratch commit created with hooks off. |
| 7 | Single feature theme | PASS | ZCode PTY test reliability: one private test file and its matching shrinking resource-count row. Ancestry and cascade guards accept ga-6hmzohos and ga-abppfoc0; no stack or cascade. |

## Commands and results

test_cmd_scope: full-suite

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-6hmzohos GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.3vkf5x4l --base 8f4af9dc86b319d964be8feb84bc133206fb212d --bead-json /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/bead.json --owned /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/diff-owned.txt --run-dir /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence

The unit leg ran make -k check; acceptance ran both acceptance_test and acceptance_solo_tests; package integration ran //test:integration_packages; full integration ran //test/integration:integration_test minus the latency list, followed by that list alone with sharding disabled under the farm load probe. The list is read from gate-latency-tests.txt. Per-phase flags actually recorded:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

test_counts: PASS=167871 FAIL=0 SKIP=630 (top-level result lines summed across retained per-job logs).

```text
diff_tests_executed:
  TestIdleSeparatedPromptsStaySeparate PASS (unit-88afabc17a014d82f49d.log)
  TestInterruptMidTurnContinuesTheLoop PASS (unit-88afabc17a014d82f49d.log)
GATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name
```

test_bd: GASCITY_TEST_BD version=v1.4.0 bin=/home/jaword/.local/bd-versions/v1.4.0/bd reports='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)' ref_check=match:98652e20e origin=preexisting pin_source=/var/tmp/gc-merge-validate.3vkf5x4l/deps.env displaces='bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)'

icu74:

```text
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```

test_exec_mode: remote-exec

test_exec_bep: each result action was remote, fresh, attempt1 and inside its phase window:

| Phase | Results | Remote | Cached remote/local | Other strategy | Retried | Window OK |
|---|---:|---:|---|---:|---:|---|
| unit | 452 | 452 | 0/0 | 0 | 0 | True |
| acceptance | 26 | 26 | 0/0 | 0 | 0 | True |
| integration-packages | 98 | 98 | 0/0 | 0 | 0 | True |
| integration-full | 17 | 17 | 0/0 | 0 | 0 | True |
| integration-latency | 1 | 1 | 0/0 | 0 | 0 | True |

594 result actions; all 1188 retained log/XML files independently rehashed against the artifact manifests. Full raw logs: /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/logs.

test_log_dir: /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/logs

farm_test_seconds: 13527.371

rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021", "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}

fallback_reason: None

admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 47.58855056762695, "waited_seconds": 0.001}

owned_topup: none needed; both owners already PASS in the canonical run.

floor_topup: complete=true; 14/14 steps rc0; local reader counts 24 PASS, 0 FAIL, 16 SKIP; /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/floor-logs. Remote slot released before the floor: {"outcome": "released", "released": true}.

latency_leg: complete=true, attempt1 rc0, clear probe; both named budgets PASS; no latency test ran in the main leg. Probe waited10s, maximum measured load1=48.35 below threshold50, zero over-threshold readings.

split_strict: {"decision": "not-required", "evidence_errors": null, "farm_test_seconds": null, "ok": true, "owed": false, "reason": "the change touches none of the 17 storage path globs", "result": null, "result_reason": null, "shards": null, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}

heavy_mode: none; ci_lane_run: n/a (no CI-config change); platform_lane_log: n/a (no Windows-tagged owner); waiver_ref: none.

Additional local acceptance (focused, independent of the full-scope criterion3 result):

```sh
#!/bin/bash
set -euo pipefail
trap "bazel clean --expunge >/dev/null 2>&1" EXIT
GC_BAZEL_LOCAL=1 bazel test --config=fork-cache --config=ci --nocache_test_results --modify_execution_info=GoTestRun=+no-cache --test_filter='^(TestIdleSeparatedPromptsStaySeparate|TestInterruptMidTurnContinuesTheLoop)$' --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all //internal/worker/adapters/zcode:zcode_test
```

Local terminal rc0; one linux-sandbox test action (400 remote build-cache hits are compilation inputs, not cached test results). TestIdleSeparatedPromptsStaySeparate PASS4.77s; TestInterruptMidTurnContinuesTheLoop PASS5.47s; 2 PASS, 0 FAIL, 0 SKIP. Raw console keeps the Bazel wrapper control byte; the separate normalized copy removes only leading 0x16 and preserves every result. Raw and normalized copies retained.

## Skip proof

skip_inventory: 614 farm rows plus 74 native-floor rows, 688 rows at 319 source sites. Every site is UNCHANGED, line_in_hunk=no, func_touched=no, shared_hunks_in_file=0. No skip site is in the ZCode package.

skip_justification: unchanged optional/environment/subprocess-helper/configuration skips are fully printed and mapped in the retained inventories. The only Go helpers changed are private to the two passing ZCode tests; no skipped test compiles them. The resource ledger changes one expected fixed_sleep count and no skip decision, production/helper input, dependency, test target or load ceiling.

failure_attribution: none.

## CI-required closure

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.3vkf5x4l 8f4af9dc86b319d964be8feb84bc133206fb212d 6769965d5ca7494dfa4559bfd7db64467efa3e2a fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.

ci_required_accounting:

```text
changes | LOCAL-PASS | /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/ci-required-final-plan.stdout
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py; rc0; /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/ci-runner-policy-output.stdout
credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | Exact four run steps in ci-windows-cross-source.json (including tools/nogo working directory); rc0; /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/ci-windows-cross-output.stdout
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/ci-windows-native-reach.json
```

windows_reach: none; both official list files and the explicit herdr step were expanded; the Windows test import closure was queried. Neither changed input enters a selected test binary.

deferred_to_pr_ci: windows-lane-test (non-linux-runner)

not_covered: none

CI / required and the native Windows job must be green on the PR head before merge.

## Load and isolation receipts

C3 native-floor load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0; run_start_load: 12.22; run_max_load: 15.82; run_mean_load: 14.41; run_readings: 7.

known_red_precheck: proceed reason=rig-unknown (the detached coordinator did not carry GC_RIG); no known-red check is credited by that read. The prescribed unreadable-precheck proceed branch was taken; the suite independently ran its guards. Full primary precheck output retained.

```text
C6: GATE_STEP_RUN v1 verdict=wait class=local-heavy reason=bazel-flag
C6: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.96 run_max_load=14.92 run_mean_load=14.32 run_readings=2 wait_first_load=10.96 wait_max_load=10.96 wait_mean_load=10.96 wait_readings=1 read_errors=0
C6: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c6/telemetry/gate.w1-4125337 sweeps=66 gaps=0 source_errors=0 unsupported=6 bytes=224496 overhead_cpu_ms=614
format: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.3vkf5x4l head=85d936ab2959 tree=ca92290cf7f2 dir=/var/tmp/gc-fresh-tree.FSZi57 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.3vkf5x4l,bazel-out,bazel-testlogs
format: GATE_BASE_RECORD base=8f4af9dc86b319d964be8feb84bc133206fb212d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.FSZi57
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.61 run_max_load=14.97 run_mean_load=13.97 run_readings=7 wait_first_load=14.61 wait_max_load=14.61 wait_mean_load=14.61 wait_readings=1 read_errors=0
format: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/fast/telemetry/gate.w1-98630 sweeps=236 gaps=0 source_errors=0 unsupported=6 bytes=816569 overhead_cpu_ms=1871
format: GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.3vkf5x4l head=85d936ab2959 tree=ca92290cf7f2 dir=/var/tmp/gc-fresh-tree.sWmGnm modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.3vkf5x4l,bazel-out,bazel-testlogs
policy: GATE_BASE_RECORD base=8f4af9dc86b319d964be8feb84bc133206fb212d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.sWmGnm
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.86 run_max_load=16.80 run_mean_load=16.41 run_readings=2 wait_first_load=13.86 wait_max_load=13.86 wait_mean_load=13.86 wait_readings=1 read_errors=0
policy: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/fast/telemetry/gate.w1-655890 sweeps=67 gaps=0 source_errors=0 unsupported=6 bytes=229578 overhead_cpu_ms=636
drift: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.3vkf5x4l head=85d936ab2959 tree=ca92290cf7f2 dir=/var/tmp/gc-fresh-tree.BdcQPI modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.3vkf5x4l,bazel-out,bazel-testlogs
drift: GATE_BASE_RECORD base=8f4af9dc86b319d964be8feb84bc133206fb212d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.BdcQPI
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.15 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=16.89 wait_max_load=16.89 wait_mean_load=15.68 wait_readings=8 read_errors=0
drift: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/fast/telemetry/gate.w1-737448 sweeps=16 gaps=0 source_errors=0 unsupported=6 bytes=62109 overhead_cpu_ms=181
runner-policy: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.3vkf5x4l head=85d936ab2959 tree=ca92290cf7f2 dir=/var/tmp/gc-fresh-tree.AytptF modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.3vkf5x4l,bazel-out
runner-policy: GATE_BASE_RECORD base=8f4af9dc86b319d964be8feb84bc133206fb212d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.AytptF
runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.88 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.88 wait_max_load=12.88 wait_mean_load=12.88 wait_readings=1 read_errors=0
runner-policy: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/ci-runner-policy/telemetry/gate.w1-2760785 sweeps=1 gaps=0 source_errors=0 unsupported=6 bytes=5569 overhead_cpu_ms=31
windows-lane: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.3vkf5x4l head=85d936ab2959 tree=ca92290cf7f2 dir=/var/tmp/gc-fresh-tree.npwt4K modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.3vkf5x4l,bazel-out
windows-lane: GATE_BASE_RECORD base=8f4af9dc86b319d964be8feb84bc133206fb212d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.npwt4K
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.29 run_max_load=18.62 run_mean_load=16.18 run_readings=7 wait_first_load=12.29 wait_max_load=12.29 wait_mean_load=12.29 wait_readings=1 read_errors=0
windows-lane: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/ci-windows-cross/telemetry/gate.w1-2779133 sweeps=221 gaps=0 source_errors=0 unsupported=6 bytes=712682 overhead_cpu_ms=1968
local-ZCode: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.3vkf5x4l head=85d936ab2959 tree=ca92290cf7f2 dir=/var/tmp/gc-fresh-tree.NfffwQ modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.3vkf5x4l,bazel-out
local-ZCode: GATE_BASE_RECORD base=8f4af9dc86b319d964be8feb84bc133206fb212d knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.NfffwQ
local-ZCode: LOAD_GATE_SUMMARY threshold=15 waited_seconds=270 wait_timed_out=0 run_start_load=14.25 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=17.46 wait_max_load=17.46 wait_mean_load=16.00 wait_readings=10 read_errors=0
local-ZCode: LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/local-zcode/telemetry/gate.w1-2983933 sweeps=14 gaps=0 source_errors=0 unsupported=6 bytes=52355 overhead_cpu_ms=136
```

## Retained evidence

Full full execution retained: 6245 lines; /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/execution.json; SHA256 a295d0ca9b55e11377ed7192e0003d32e0a508c2dbce290a434e7a785574b1e4.
Full independent artifact audit retained: 65 lines; /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3-independent-compact.json; SHA256 8b1ee4ded40d639052fd175100a0ee78f84cc04f30e2eb23c0e63bb95123d291.
Full skip reasons and source mapping retained: 4768 lines; /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/skip-site-map.json; SHA256 5aa0ebe590b1656a49b0e6c5627b42a2212b0e93a0c2352b3638ebb182afc171.
Full skip source-site proof retained: 387 lines; /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/skip-sites.stdout; SHA256 5bcf8ecabde05b44b6f6fc0e4bfced0199fab000b6b79099dd9c33dc60e6d9f0.
Full native floor skip inventory retained: 594 lines; /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/floor-skip-inventory.json; SHA256 df6261e294817385d4945b8982dc77fc8e751e998014a54039800ff8542804b5.
Full CI accounting retained: 70 lines; /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/ci-accounting.json; SHA256 b160ba3482d96340773b7c08bd50c1972ff9aeb570a11c6d500c60b53976f165.
Full native Windows reach retained: 141 lines; /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/ci-windows-native-reach.json; SHA256 8bb5ac9bae4a65cbf173244b4b4c260936603e622178696cf3aa30718bea9177.
Full local acceptance retained: 15 lines; /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/local-zcode-proof.json; SHA256 cfb4ee6644eaf6d896fcdf9d2ddc228be794bb7d518832710075f9d0f533576e.

Compact execution record (full inventories, step arrays, and artifact manifests remain outside this committed file):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote","gate_base":"8f4af9dc86b319d964be8feb84bc133206fb212d","gate_head":"6769965d5ca7494dfa4559bfd7db64467efa3e2a","admission":{"class":"remote","floor_gib":25.0,"free_gib":47.58855056762695,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"8f4af9dc86b319d964be8feb84bc133206fb212d","head":"6769965d5ca7494dfa4559bfd7db64467efa3e2a","merge":"85d936ab2959cf1329a14522ebee07a4d41547a9","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"c1b9b8ac72587d3edfd170eb59fa8735e162f858e285094b28c9a8b69cc0aced"},"test_exec_bep":{"unit":{"results":452,"remote_executed":452,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":13527.371,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":48.094,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=57.13 load5=60.20 load15=28.98 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=48.35 load5=58.22 load15=28.67 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=5 max_load1=48.35 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 36.34 54.83 28.19 11/1051 40307"],"window":{"readings":5,"max_load1":"48.35","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43506}},"log_dir":"/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":12.22,"run_max_load":15.82,"run_mean_load":14.41,"run_readings":7,"wait_first_load":12.22,"wait_max_load":12.22,"wait_mean_load":12.22,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":218866}}},"test_cmd":["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"],"test_counts":{"PASS":167871,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed:\n  TestIdleSeparatedPromptsStaySeparate PASS (unit-88afabc17a014d82f49d.log)\n  TestInterruptMidTurnContinuesTheLoop PASS (unit-88afabc17a014d82f49d.log)\nGATE_TEST_EVIDENCE_RESULT ok: 2 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-gate-ga-6hmzohos.IMeywWV2/runs/ga-6hmzohos.c3/evidence
