# Three-token bd subcommands in gc lint — release gate

**Verdict:** **PASS**

Recorded: 2026-12-12T00:16:54.347108+00:00

- Deploy: ga-1k1408cv; build: ga-w7ky4w.1; review: ga-93fubp44, round 2.
- Reviewed source: `e6da204e96d977e48ef023fc9724085352910b93` (git-resolved).
- Tested merge: `3330b4666c631bc69d979059e80de825fad34e35`.
- gate_base: `77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562`
- gate_base_kind: current-tip
- merge_state: clean (origin/main@77bf378d155a)
- merge_validation: merge result built and vetted here
- DEPLOY_MODE: remote; PUSH_REMOTE: fork (quad341/gascity).

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Round 2 binds to exact reviewed source; no carryover or reviewer-added test exception. |
| 2 | Acceptance criteria | PASS | Longest known three-token key wins; child flag sets stay independent of parent/sibling flags; valid invocations pass lint and typos remain findings. All nine canonical owned names PASS; live-bd manifest checks for mol_wisp_gc and mol_wisp_list PASS. Prefix matching is deliberately descoped into open ga-8768lnlt because bd rejects abbreviations. |
| 3 | Tests and required lanes | PASS | Full fresh remote suite, clear-probe latency, 30-shard split-strict lane, 14 native floor steps, by-name ownership and skip proofs complete. Six required CI leaf jobs accounted below. |
| 4 | No unresolved HIGH findings | PASS | Final review has zero blockers and no style/security findings. |
| 5 | Source/branch cleanliness | PASS | Exact reviewed source plus this record only; publication requires an empty working tree after its record-only commit. No application code changed by deployer. |
| 6 | Merge state/build/vet | PASS | Full Bazel build/nogo: 1531 targets, 325.065s, 29029 actions; remote execution without fallback. |
| 7 | Single feature theme | PASS | Four files implement bd subcommand recognition for gc lint. Ancestry guard accepted deploy/build IDs only; no stack/cascade. |

## Fast lane

fast_lane: PASS before environment setup and suite launch.
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test — PASS.
policy_lane: make lint (nogo) plus make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary and make check-hooks — PASS.
drift_lane: make bazel-sync followed by git diff --exit-code — PASS.
Each lane ran through fresh-tree-run.sh and gate-base.sh run in its own fresh view. Their FRESH_TREE_RECORD and GATE_BASE_RECORD lines remain in format.log, policy.log and drift.log. Gazelle printed a merge-expression warning for internal/git/BUILD.bazel, but the generator exited zero and produced no drift.
known_red_precheck: proceed nothing-known-red; check-routed-test-rows passed; tracker ga-1ptv4jey was stale.
Two launcher-only setup attempts were stopped before any affected command ran (initial zsh ancestry call and unnecessary fast-lane load wait). Their records remain; no test result was discarded or retried.

## Runtime evidence

heavy_mode: none
test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: none
test_counts: {"PASS": 166692, "FAIL": 0, "SKIP": 627}
farm_test_seconds: 14521.298
waiver_ref: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-tagged owned test)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-1k1408cv.c3/evidence/remote/logs
execution_json: /var/tmp/gc-heavy-gate/runs/ga-1k1408cv.c3/evidence/execution.json
owned_topup: none (all original nine names passed in full phases)
floor_topup: complete,14 steps; remote slot released before native floor.
latency_leg: measured on attempt1 under clear farm probe; TestGcBdLatencyBudget PASS and TestGcSeatHookLatencyBudget PASS.
split_strict: required,2 targets,30 shards; workflow verdict exit0,PASS.
skip_justification: All 685 skip events including subtests were audited. 317 direct sites are unchanged;31 ambiguous helper references resolve to4 unchanged runtime helper sites with identical base/merge blobs and applicable import closures. There are no changed shared/helper test hunks. Native floor ran every environment-absence selection; remaining skips cover pre-existing fast-lane/opt-in fixtures, platform or permission restrictions, subprocess helpers and unsupported provider contract capabilities. No owned test skipped. Source proofs and printed reasons remain in the retained inventory.
The source ownership query has nine names; the merged query drops only the unchanged neighbouring TestLintCleanBdInvocationsProduceNoFindings due to diff overlap. The stricter original nine-name list was retained and passed.

load_threshold: 15
load_waited_seconds: 420
load_wait_timed_out: 0
run_start_load: 14.03
run_max_load: 14.59
run_mean_load: 13.44
run_readings: 6
wait_first_load: 38.94
wait_max_load: 38.94
wait_mean_load: 24.19
wait_readings: 15
load_read_errors: 0

Counts are top-level result lines summed over jobs; repeated execution by different jobs counts separately.

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

```text
diff_tests_executed:
  TestLintAcceptsThreeTokenBdSubcommandFlags PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-493754ea2d5b4d8858c8.log)
  TestLintCleanBdInvocationsProduceNoFindings PASS (integration-packages-b72a67a2f9444af705e3.log, unit-64014bc0bb3833bc198c.log)
  TestMatchSubcommandPrefersThreeTokenKey PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsAcceptsThreeTokenSubcommandFlags PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsDetectsTypoInThreeTokenSubcommand PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsDoesNotAcceptFlagPrefixes PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestScanUnknownFlagsParentWispFormStillValidated PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestSubcommandsListsAllKnownKeys PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
  TestThreeTokenSubcommandFlagSets PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)
GATE_TEST_EVIDENCE_RESULT ok: 9 diff-owned tests verified by name
```

## Required CI accounting

ci_required_closure: /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.2KOZEadk 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 e6da204e96d977e48ef023fc9724085352910b93 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293;6 LEAF jobs.
ci_required_accounting: runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<temp> python3 .github/workflows/scripts/runner_policy.py exit=0 log=/var/tmp/ga-1k1408cv-gate.BGBd6p78/ci-runner-result.log
ci_required_accounting: changes | LOCAL-PASS | ci_required_triggers.py over frozen gate base, reviewed head and fork PR filters exit=0 log=/var/tmp/ga-1k1408cv-gate.BGBd6p78/ci-final.txt
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
ci_required_accounting: pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
ci_required_accounting: windows-lane | LOCAL-PASS | Exact four workflow Windows/module/nogo and macOS build/test-compile steps; ci-windows-inner.sh exit=0 log=/var/tmp/ga-1k1408cv-gate.BGBd6p78/ci-windows-result.log
ci_required_accounting: windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows runner required; no changed production input in its 97-directory closure
windows_reach: none (native Windows allowlists/herdr import closure,97 module directories,query exit0).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
The windows-lane command was the workflow’s four exact steps: Windows module build/test compile, Windows nogo-analyzer build/test compile, Darwin module build/test compile. Source commands and full outputs are retained. This PASS authorizes PR opening; merge requires CI / required green on the exact PR head and native Windows success.

Exact windows-lane run commands (each step exit 0 in its declared working directory):

```text
# Build every package for Windows (exit 0)
GOOS=windows go build ./...
# Compile every package's tests for Windows (exit 0)
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
# Build the nogo analyzers and their tests for Windows (exit 0)
cd tools/nogo
GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
# Build every package and its tests for macOS (exit 0)
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...
```

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote","gate_base":"77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562","gate_head":"e6da204e96d977e48ef023fc9724085352910b93","admission":{"class":"remote","floor_gib":25.0,"free_gib":54.20003128051758,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562","head":"e6da204e96d977e48ef023fc9724085352910b93","merge":"3330b4666c631bc69d979059e80de825fad34e35","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"b91a638cb3879f40340168d9f07e615c5f24d372317898735a2db5e088a893f6"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/cmd_lint_test.go","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1405.921},"farm_test_seconds":14521.298,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":77.109,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=55.40 load5=62.82 load15=32.02 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=46.88 load5=60.75 load15=31.67 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=46.88 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.36 56.21 30.94 17/993 41513"],"window":{"readings":8,"max_load1":"46.88","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":42521}},"log_dir":"/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":420,"wait_timed_out":0,"run_start_load":14.03,"run_max_load":14.59,"run_mean_load":13.44,"run_readings":6,"wait_first_load":38.94,"wait_max_load":38.94,"wait_mean_load":24.19,"wait_readings":15,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":101},"top_level_counts_by_reason_class":{"other":252,"environment-absence":54},"tests":{"elided_array":{"items":612,"bytes":216448}}},"test_cmd":["test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec","test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/ga-1k1408cv-gate.BGBd6p78/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec"],"test_counts":{"PASS":166692,"FAIL":0,"SKIP":627},"diff_tests_executed":"diff_tests_executed:\n  TestLintAcceptsThreeTokenBdSubcommandFlags PASS (integration-packages-f7fba3a97bc02cffff0b.log, unit-493754ea2d5b4d8858c8.log)\n  TestLintCleanBdInvocationsProduceNoFindings PASS (integration-packages-b72a67a2f9444af705e3.log, unit-64014bc0bb3833bc198c.log)\n  TestMatchSubcommandPrefersThreeTokenKey PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsAcceptsThreeTokenSubcommandFlags PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsDetectsTypoInThreeTokenSubcommand PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsDoesNotAcceptFlagPrefixes PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestScanUnknownFlagsParentWispFormStillValidated PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestSubcommandsListsAllKnownKeys PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\n  TestThreeTokenSubcommandFlagSets PASS (integration-packages-af4ec4f326013bb3dad2.log, unit-26af391cfb5b04384bf4.log)\nGATE_TEST_EVIDENCE_RESULT ok: 9 diff-owned tests verified by name\n"}
```

## Retained proof files

Full all-skip-inventory.json retained: 5482 lines; /var/tmp/ga-1k1408cv-gate.BGBd6p78/all-skip-inventory.json; SHA256 0fc4757bb04ca5a2fddb35815e9a3674d24bf3bd9b0b75131ef675697327a670.
Full skip-site-checks.json retained: 5391 lines; /var/tmp/ga-1k1408cv-gate.BGBd6p78/skip-site-checks.json; SHA256 4b2a54298d0fb779091d66214fad62ccf481bbd9c0715b81f3b7e4f85d46840b.
Full skip-helper-site-supplement.json retained: 668 lines; /var/tmp/ga-1k1408cv-gate.BGBd6p78/skip-helper-site-supplement.json; SHA256 e6cfeaa9c2e44e63b66162f0307a2cc0775db58ef653c949ddb28ffce61c422f.
Full source-audit.json retained: 51 lines; /var/tmp/ga-1k1408cv-gate.BGBd6p78/source-audit.json; SHA256 708e39ade9f218e3440ef59e6b287c0d0abb60c25211ed40d0e7f37ad7477360.
Full manifest-freshness-results.json retained: 10 lines; /var/tmp/ga-1k1408cv-gate.BGBd6p78/manifest-freshness-results.json; SHA256 f51c708cca7b182a2e14f022a795a689caeb59a48767f6ca856900b26a41232b.
Full ci-accounting.json retained: 52 lines; /var/tmp/ga-1k1408cv-gate.BGBd6p78/ci-accounting.json; SHA256 956d96ff56f51dd1df03220c2e37199d93469d7ab560b2d3caa0d2dd67df67f7.
Full native-windows-reach.json retained: 136 lines; /var/tmp/ga-1k1408cv-gate.BGBd6p78/native-windows-reach.json; SHA256 e39b199a8302cf0c02d079061f7983a911291e5aef5eb10e4953b5899e59e4ca.

The original C3 path remains a compatibility link to the canonical directory. docs/PROJECT_MANIFEST.md is absent; the deployment pack supplies these criteria.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-1k1408cv.c3/evidence
