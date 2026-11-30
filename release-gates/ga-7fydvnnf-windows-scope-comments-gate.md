**Verdict:** **PASS**

# Release gate: Windows scope comments

Deploy bead: ga-7fydvnnf; build: ga-01qk5q9p; review: ga-18oewhbc.
Reviewed commit: `37a85c5e331c4b17b570190021f6136bf2f9f10b`. Gate base: `c982113c3b1b4d6ab127131cd0f2db966a3338b5`.
Merge scratch commit: `42504dba5c772a7f480ebfde13546b4bffc33a47`; tree: `e60abc40c4f7e7a28a8364854c1a6bad9fb46997`.
Evaluated UTC: 2026-11-30T17:04:46.279829+00:00.
DEPLOY_MODE: remote; BASE_REF: origin/main; PUSH_REMOTE: fork.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | ga-18oewhbc explicitly passes the resolved reviewed commit; no carryover or reviewer-added tests. |
| 2 | Acceptance criteria met | PASS | AC1–3 independently checked below. AC4–5 are the required PR-open delivery steps below. AC6: no implementation, test, platform or release-scope change. |
| 3 | Tests pass | PASS | Full-suite fresh remote chain: 160069 PASS, 0 FAIL, 618 inventoried SKIP; all16 local supplements exit0; all6 CI leaves accounted below. |
| 4 | No unresolved HIGH findings | PASS | Review has no blocker/major/HIGH; one non-blocking wording nit remains explicitly recorded by review. |
| 5 | Final branch clean | PASS | Reviewed source checkout was clean; publication stages only this record, then verifies the committed branch is clean before push. |
| 6 | Merge state and build/vet | PASS | Clean merged tree; bazel build //cmd/gc //cmd/gc-osc7501 and full make lint/nogo/vet exit0. |
| 7 | Single feature theme | PASS | One reviewed commit corrects Windows scope documentation in two ordinary comments; no independent behavior added. |

merge_state: clean (origin/main@c982113c3b1b4d6ab127131cd0f2db966a3338b5)
gate_base_kind: current-tip
merge_validation: merge result built and vetted here
gate_base: c982113c3b1b4d6ab127131cd0f2db966a3338b5
gate_head: 37a85c5e331c4b17b570190021f6136bf2f9f10b

AC1: the six cmd/gc files selected by windowsGapPackages go through both checks in windowsGapProblems. The comment now says so; the inventory, syscall names and all executable tokens are unchanged. AC2: the gc-osc7501 build constraint and .goreleaser.yml both select Linux/Darwin; no platform directive, generated BUILD select or release list changed. Every added/removed line is an ordinary comment or blank, with no directive. The review's minor note about the relay package's portable bridge files is retained; its first sentence accurately documents the command's platforms.

AC3 named evidence: TestWindowsBuildHasNoUnixOnlyGaps and all12 package subtests PASS in unit-b0c13e82fd961ff4f637.log, including cmd/gc and cmd/gc-osc7501. No new tests, resource rows or policy baselines. Complexity shared rule(ii): base and merge make complexity-check both exit2 with byte-identical279-line output; pinned complexity-diff says no threshold changes. Baseline untouched. make check-hooks confirms .githooks active; normal commit hooks apply to this record.

Publication obligations (AC4/5): OPEN-PR-ONLY; no merge, auto-merge, maintainer review verdict or merge-request. PR body must thank and cc @rjgeng and link https://github.com/gastownhall/gascity/pull/9600#issuecomment-7258548570. No deployer reply on that thread. After PR creation, verify URL/head, notify mayor and gascity/pm with root ga-9m0xtcnk and the exact URL/head, and return that same released parent to PM intake without clearing an active claim. These post-open receipts belong on the bead; none is claimed before verification.

policy_lane: explicit remote-exec make lint/nogo and check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows, check-residency-boundary PASS in independent fresh views via gate-base.sh run.
format_lane: bazel test --config=remote-exec --noremote_local_fallback //:go_format_test PASS.
drift_lane: make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback'; git diff --exit-code PASS in its own fresh view. CI drift command discovered in merged .github/workflows/bazel.yml.
fast_lane: PASS before any suite setup or launch; full FRESH_TREE_RECORD and GATE_BASE_RECORD lines retained in /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/fast-lane-output.txt.
complexity_scoring: zero-growth(ii), not a bare baseline-snapshot exit status; outputs /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/complexity-base.txt and /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/complexity-merge.txt.
known_red_precheck: proceed; check-routed-test-rows green; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/known-red-precheck.txt.
heavy_mode: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no windows-tagged diff-owned test)

Full suite launched through gate-detached-run.sh + gate-criterion3.sh, with inherited GC_GATE_REMOTE_ENABLED=1 and GC_GATE_DELTA=shadow. Five full phases: unit make -k check (bazel test //...), acceptance //test/acceptance:acceptance_test, integration-packages //test:integration_packages, full integration //test/integration:integration_test minus the separate latency list, and the latency leg. Exact phase flags:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

test_cmd_scope: full-suite
test_counts: PASS=160069 FAIL=0 SKIP=618 (top-level result events over jobs; not unique tests)
diff_tests_executed: none (no diff-owned tests; comment hunk lies outside every function)
test_log_dir: /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/logs
skip_justification: complete reason inventory retained; all604 inventory entries map to319 unchanged sites in146 files, all byte-identical between the pinned base and actual merge tree. No SKIP in scripts, the changed test package. Its sole SHARED-HUNKS entry is an ordinary comment in a _test.go file, outside functions; no helper function changed and test-only code cannot be imported into other packages. Existing platform, opt-in, missing-fixture and environment reasons remain inventoried; required environment-absence top-ups all completed exit0. Neither comment changes runtime behavior or adds test load.
failure_attribution: none
waiver_ref: none
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 13.28
run_max_load: 18.66
run_mean_load: 10.12
run_readings: 50
floor_load: {"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":7.23,"run_max_load":11.4,"run_mean_load":10.16,"run_readings":7,"wait_first_load":7.23,"wait_max_load":7.23,"wait_mean_load":7.23,"wait_readings":1,"read_errors":0}
ci_job_load: threshold15 waited0 timeout0 start9.88 max12.20 mean11.28 readings3

ci_required_closure: python3 ci_required_triggers.py /var/tmp/gc-merge-validate.Qso1sC c982113c3b1b4d6ab127131cd0f2db966a3338b5 37a85c5e331c4b17b570190021f6136bf2f9f10b fork; exit0; workflow blob fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612; 6 LEAF jobs.
ci_required_accounting:

```text
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py; exit0; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/ci-required/runner-policy.log
changes | LOCAL-PASS | ci_required_triggers.py; exit0; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/ci-required/closure.txt
credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
windows-lane | LOCAL-PASS | all four run steps of CI Windows lane / cross-compile, including tools/nogo working directory; exit0; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/ci-required/windows-lane-output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to blacksmith-4vcpu-windows-2025; separate native allowlist test-binary import closure reaches no changed production input; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/ci-required/native-windows-reach.json
```

windows_reach: credential helper exit0/empty; native allowlist independently computed under GOOS=windows GOARCH=amd64, 10 module directories, no changed non-test input reached. Exact proof retained below.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none

Compact execution record (full arrays retained by pointer):

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote","gate_base":"c982113c3b1b4d6ab127131cd0f2db966a3338b5","gate_head":"37a85c5e331c4b17b570190021f6136bf2f9f10b","admission":{"class":"remote","floor_gib":25.0,"free_gib":91.25387954711914,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"c982113c3b1b4d6ab127131cd0f2db966a3338b5","head":"37a85c5e331c4b17b570190021f6136bf2f9f10b","merge":"42504dba5c772a7f480ebfde13546b4bffc33a47","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"54cb08dda06de5a318a2b46aef302d92df840a48c02c29636091b68491621134"},"test_exec_bep":{"unit":{"results":427,"remote_executed":427,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":15,"remote_executed":15,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":15041.1,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":140.281,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=144.05 load5=151.46 load15=85.28 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE waiting waited=60s load1=60.02 load5=126.73 load15=80.97 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=80s load1=42.99 load5=118.52 load15=79.24 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=42.99 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 27.13 106.19 76.57 8/1087 56175"],"window":{"readings":8,"max_load1":"42.99","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":39147}},"log_dir":"/var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":7.23,"run_max_load":11.4,"run_mean_load":10.16,"run_readings":7,"wait_first_load":7.23,"wait_max_load":7.23,"wait_mean_load":7.23,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":219830}}},"test_cmd":{"elided_array":{"items":5,"bytes":2084}},"test_counts":{"PASS":160069,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed: none (no diff-owned tests)\nGATE_TEST_EVIDENCE_RESULT ok: the diff owns no test\n"} 
```

Full execution.json retained: 6085 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/execution.json; SHA256 2b7e517b4b55941ad93da8355751e7cf4b3cc1e86fd0475aa809e1f024054796.
Full skip inventory retained: 4834 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/skip-inventory.json; SHA256 edf1e391ff4bfd3d12378bcddd2bc35a974d3b7510ebe49d443299841535648d.
Full skip site audit retained: 319 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/skip-sites-merged.txt; SHA256 08655ff3f18d673ec966a86066e013d765ebd6e7ba2239482098efb3d0148a8f.
Full skip site audit summary retained: 25 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/skip-site-summary.json; SHA256 55903bf69044d54e5c7497a7c765a5a40607d7cd6875dac0efff70944b20ec06.
Full local floor steps retained: 1074 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/floor-topup.json; SHA256 c7f32b1e3153dee4adf87649ecd46dadbd3b6cfd3ed44754ad48ef5dfb9f8603.
Full by-name verification retained: 6 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/c3-by-name-verified.txt; SHA256 40785a730fd174c403c026b75a745e9e689181d95aa37936a20e6a74b7e405d7.
Full CI accounting and closure retained: 17 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/ci-required/closure.txt; SHA256 594c4175b8cace28fe9c3e0a2074bfe1fc3af4dc4e62d1552fc09e2672b7743c.
Full native Windows reach retained: 38 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/ci-required/native-windows-reach.json; SHA256 89db8e8effd1dcde527a53824c92a64959f15443fd27ec6d38abafb267068e68.
Full CI cross-compile commands retained: 12 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/ci-windows-crosscompile.sh; SHA256 b2e4b131af444c993037070435bfe53d2f8eaee29298909b87c1e41024694331.
Full CI cross-compile result retained: 359 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/ci-required/windows-lane-output.txt; SHA256 436015c4e5781f1b34d6487dfa979566afe1cda88771015b6e12829f31a08954.
Full unit retained log digest manifest retained: 11958 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/unit-artifacts.json; SHA256 9f4c5d88d525657e5b23ea0525c0a914fea1291a2e2e56fa0bb82d6c9fe8b112.
Full acceptance retained log digest manifest retained: 702 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/acceptance-artifacts.json; SHA256 4a4a228d748891727b3cd95bf1f1fab848aeee24d15b01146a0d02a5600850eb.
Full integration-packages retained log digest manifest retained: 2438 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/integration-packages-artifacts.json; SHA256 1943dc35513527070698b81632504cc424df0c1b2587dedda52895e409d85939.
Full integration-full retained log digest manifest retained: 422 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/integration-full-artifacts.json; SHA256 158b5a49469cdf724d87bbad892abd6c5764b4cb9656139d77fba847c5e1b22f.
Full integration-latency retained log digest manifest retained: 30 lines; /var/tmp/gc-deploy-ga-7fydvnnf.dmHNBD/criterion3/evidence/remote/integration-latency-artifacts.json; SHA256 f5bc53f413dac677ebcfc63ce6a3bc6f54a4489c536c7de9b740bd6ac2784d7a.

CI closure (verbatim):

```text
diff c982113c3b1b4d6ab127131cd0f2db966a3338b5...37a85c5e331c4b17b570190021f6136bf2f9f10b: 2 changed files
  filter packs                no match
  filter credential_provider  no match
  filter shared               no match
suite_mode: filtered  (shared filter did not match)

ci-required needs 7 jobs; transitive closure 7 jobs
job key                                  kind       runs-on                    trigger
runner-policy                            LEAF       linux                      EVERY-PR
changes                                  LEAF       linux                      EVERY-PR
check                                    AGGREGATOR linux                      EVERY-PR
  credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
  pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
  windows-lane                           LEAF       linux                      EVERY-PR
  windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR

6 LEAF jobs need a status; the rest are rolled up through their needs.
```

Fresh-view and pinned-base records:

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Qso1sC head=42504dba5c77 tree=e60abc40c4f7 dir=/var/tmp/gc-fresh-tree.dzYcxm modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Qso1sC,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=c982113c3b1b4d6ab127131cd0f2db966a3338b5 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.dzYcxm
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Qso1sC head=42504dba5c77 tree=e60abc40c4f7 dir=/var/tmp/gc-fresh-tree.qCNxBA modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Qso1sC,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=c982113c3b1b4d6ab127131cd0f2db966a3338b5 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.qCNxBA
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Qso1sC head=42504dba5c77 tree=e60abc40c4f7 dir=/var/tmp/gc-fresh-tree.S9Ola9 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Qso1sC,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=c982113c3b1b4d6ab127131cd0f2db966a3338b5 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.S9Ola9
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Qso1sC head=42504dba5c77 tree=e60abc40c4f7 dir=/var/tmp/gc-fresh-tree.cks5RL modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Qso1sC,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=c982113c3b1b4d6ab127131cd0f2db966a3338b5 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.cks5RL
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Qso1sC head=42504dba5c77 tree=e60abc40c4f7 dir=/var/tmp/gc-fresh-tree.XLkOOu modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Qso1sC,bazel-out,bazel-testlogs
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Qso1sC head=42504dba5c77 tree=e60abc40c4f7 dir=/var/tmp/gc-fresh-tree.gYKfVx modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.Qso1sC,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=c982113c3b1b4d6ab127131cd0f2db966a3338b5 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.gYKfVx
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.Qso1sC head=42504dba5c77 tree=e60abc40c4f7 dir=/var/tmp/gc-fresh-tree.uIxtiC modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.Qso1sC,bazel-out
```
