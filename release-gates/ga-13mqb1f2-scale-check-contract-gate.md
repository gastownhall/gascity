# Scale-check contract release gate — ga-13mqb1f2

**Verdict:** **PASS**

Gate PASS authorizes this record-only update to existing PR #10146. The merger must require `CI / required` and both deferred native Windows jobs to be green on the published head. The record commit changes no tested source file.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Review ga-d77kuuev CLOSED/PASS on 9b63c9addd0c18b8ea8fe94689639113b1da113c. Mayor-authorized author-only rewrite to the source below; exact stable patch-id recomputed independently. |
| 2 | Acceptance criteria met | PASS | All three owned regressions ran and PASSed by name. Code/docs inspection confirms one execution per evaluation, whole-count output, cold routed-work wake, authoritative suppression, suspended-rig exclusion and named-session no-environment behavior. Both mayor same-PR grants are present; publication is restricted to PR #10146. |
| 3 | Tests pass | PASS | Fresh full five-phase farm chain exit 0, valid uncached remote first-attempt results; 30 split-strict shards PASS; 14 native-floor steps exit 0; both named latency tests PASS under clear probe. Complete SKIP account and six-leaf required-CI account below. |
| 4 | No open HIGH review findings | PASS | Reviewer has no unresolved HIGH findings. The own-directory wording note is LOW/nonblocking. Own PR remains OPEN with no new outside engagement since mayor's disposition. |
| 5 | Final branch clean | PASS | Publication is exactly the resolved reviewed source plus this single gate-record commit. Pre-commit hooks run normally; clean index/worktree and record-only diff are checked before push. |
| 6 | Merge state and build | PASS | Clean validation merge onto pinned origin/main below; fresh `bazel build --config=remote-exec --noremote_local_fallback //...` (including nogo) exit 0, before all fast/suite lanes. Scratch merge created with hooks disabled; no source rebase. |
| 7 | Single feature theme | PASS | Ten net files in the custom scale_check contract: three regressions, config comments and their generated reference/schema, and architecture explanation. No production non-comment change. Full historical commit bodies and same-theme bead lineage checked by ancestry guard. |

bead: ga-13mqb1f2
DEPLOY_MODE: remote
BASE_REF: origin/main
PUSH_REMOTE: fork
publish_only: https://github.com/gastownhall/gascity/pull/10146; quad341/gascity:deploy/ga-diecfsxa-gate
gate_head: 1e732455cadbbf86f2052ba4fe11f25e7ea7d304
gate_base: 920375bbb5a26afd35d380bd41b63fc9c32e16e2
gate_merge: 51b495729341d377b56d8de27576ed59ec8ac2b2
gate_tree: abc4c9ec4db146ec860025b0ae4788f6553d02cb
merge_state: clean (origin/main@920375bbb5a26afd35d380bd41b63fc9c32e16e2; files: none)
gate_base_kind: current-tip
merge_validation: exact-head CI and MPR merge-time checks; a head change needs a new gate/clearance
review_carryover_verified: 9b63c9addd0c18b8ea8fe94689639113b1da113c -> 1e732455cadbbf86f2052ba4fe11f25e7ea7d304; exact stable patch-id 1b2777efb4da3fbfe0b6c790af6256f8321672c9
heavy_mode: none
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: PASS=177700 FAIL=0 SKIP=629 (canonical by-name reader)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/evidence/remote/logs
farm_test_seconds: 15780.236
fallback_reason: none
waiver_ref: none
ci_lane_run: n/a — no net CI configuration change
not_covered: none
host_gaps: none
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)

The canonical count above and the raw SKIP audit have different scopes: the raw inventory includes subtests, split-strict and copied floor logs. Every one of its 960 raw events is justified: 419 unchanged/unreached, 541 pinned-base matches. The latter represent 505 unique observations plus 36 aliases from one byte-identical native log copy. No owned, new, changed-reason or unjudged SKIP remains. Unchanged source guards and non-reach proofs are retained per row.

skip_justification: complete per-event account in /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/proof/skip-audit/inventory-qualified.json; shared cmd/gc helper hunks are covered by fresh same-command BASE comparison, never presumed harmless.

| Paired BASE context | Matching unique SKIPs | Result |
|---|---:|---|
| //cmd/gc:gc_test unit | 196 | ALL PRE-EXISTING, comparator exit 0 |
| //cmd/gc:gc_sim_exec_test unit | 4 | ALL PRE-EXISTING, comparator exit 0 |
| //cmd/gc:gc_test integration | 73 | ALL PRE-EXISTING, comparator exit 0 |
| //cmd/gc:gc_split_strict_test | 196 | ALL PRE-EXISTING, comparator exit 0 |
| Native cmd/gc floor, exact source command/environment | 36 | ALL PRE-EXISTING, comparator exit 0 |

BASE commands/results/BEP predicates and comparator reports are under `/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/proof/base-skip-comparison-2`. The four Bazel receipts are uncached, remote, attempt 1, phase-window-valid, all verdicts PASS (32/4/24/24 results respectively). Native floor command exactly matches source floor step 0; exit 0. An initial setup refusal (0755 evidence directory, no test ran) and a package-level comparison missing the separate execution target remain labeled unqualified diagnostic history. Neither is candidate negative evidence, reused credit or a retry into PASS.

policy_lane: PASS; fresh-view `make lint NOGO_BUILD_FLAGS='--config=remote-exec --noremote_local_fallback --keep_going --output_groups=nogo_fix'`, exit 0; /var/tmp/gc-gate-ga-13mqb1f2-farm2.mpn6441v/policy.output
format_lane: PASS; fresh-view `bazel test --config=remote-exec --noremote_local_fallback --test_output=errors //:go_format_test`, exit 0; /var/tmp/gc-gate-ga-13mqb1f2-farm2.mpn6441v/format.output
drift_lane: PASS; fresh-view `make bazel-sync BAZEL_SYNC_FLAGS='--config=remote-exec --noremote_local_fallback'`, then `git diff --exit-code` and no untracked files, all exit 0; /var/tmp/gc-gate-ga-13mqb1f2-farm2.mpn6441v/drift.output
criterion6: PASS; /var/tmp/gc-gate-ga-13mqb1f2-farm2.mpn6441v/c6.output

All fast lanes ran before the suite, in separate fresh views. The suite and supplemental lanes use normal isolation/private test stores and detached services. Rootless podman and the pinned runtime were checked before launch. The remote suite needs no host-heavy load slot. The native floor released remote admission and used its normal bounded wait:
load_threshold: 15
load_waited_seconds: 601
load_wait_timed_out: 1
run_start_load: 95.16
run_max_load: 107.21
run_mean_load: 100.84
run_readings: 16
wait_first_load: 128.18
wait_max_load: 140.97
wait_mean_load: 119.88
wait_readings: 21

Native-floor bounded timeout proceeded under the documented ordinary-floor rule; no failure was excused. Latency was measured separately: TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget both PASS on first attempt, probe clear, maximum worker load 35.93 under threshold 50.

test_cmd: `env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-13mqb1f2 GC_GATE_DELTA=off GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-13mqb1f2.farm2.kelslqjj --base 920375bbb5a26afd35d380bd41b63fc9c32e16e2 --bead-json /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/bead.json --pr-json /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/pr.json --owned /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/evidence`

All five full-scope phase flags (including CI, no cache and no local fallback) are recorded verbatim below. The canonical driver, not a hand-picked package list, selected their targets.

test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

diff_tests_executed:
  TestAppendRigHookStoresExcludesSuspendedRig PASS (integration-packages-bc482d2ae768251ad47f.log, unit-5a9df316125cd0aeff2e.log)
  TestCityScopedCustomScaleCheckColdPoolWakesForRigRoutedWork PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-baf91b347b5e19e9c902.log)
  TestCityScopedCustomScaleCheckRunsOncePerEvaluation PASS (integration-packages-509ef0a6cd81866833cc.log, unit-5f5a383363926044dfbf.log)
GATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name

ci_required_closure: `python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-13mqb1f2.farm2.kelslqjj 920375bbb5a26afd35d380bd41b63fc9c32e16e2 1e732455cadbbf86f2052ba4fe11f25e7ea7d304 fork`; merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status; `/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.farm2-ci-required/closure.txt`.

| ci_required_accounting | Status | Own-command evidence |
|---|---|---|
| changes | LOCAL-PASS | Closure tool command above, exit 0. |
| runner-policy | LOCAL-PASS | `EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.farm2-ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py`, exit 0; `/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.farm2-ci-required/proof/runner-policy/output.txt`. Actual Windows runner resolves to blacksmith-4vcpu-windows-2025. |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | `windows_reach.sh` over its own normal/integration closure exit 0, no changed files; `/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.farm2-ci-required/credential-windows-reach.json`. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Separate allowlist-based normal/integration Windows import closures reach internal/config/config.go. `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet` over the job's full allowlist, normal and integration, both exit 0; `/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.farm2-ci-required/windows-native-reach.json` and `/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.farm2-ci-required/proof/windows-native-vet/output.txt`. Vet is compilation evidence, native tests remain deferred. |
| pack-gate | LOCAL-PASS | Exact bundled-pack pin check and `GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live`, including workflow retry loops; exit 0; `/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.farm2-ci-required/proof/pack-gate/output.txt`. Public raw-registry curl and Git probes passed first. |
| windows-lane | LOCAL-PASS | All four own workflow steps: Windows whole-module build/test-compile, tools/nogo Windows build/test-compile from its directory, Darwin whole-module build/test-compile; exact script text retained at `/var/tmp/gc-gate-ga-13mqb1f2-farm2.mpn6441v/ci-windows-lane-step-{3,4,5,6}.sh`; exit 0; `/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.farm2-ci-required/proof/windows-lane/output.txt`. |

windows_reach: credential-provider-windows=none (exit 0); windows-lane-test=internal/config/config.go, own closure, normal/integration vet exit 0/0.

Each leaf job ran serially with its own environment behind fresh-view/admission/load/isolation controls, or has the explicit native-runner account above. There are no unaccounted leaves, host-precondition deferrals or not-covered jobs. PASS does not assert the native jobs already ran.

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/evidence/remote","gate_base":"920375bbb5a26afd35d380bd41b63fc9c32e16e2","gate_head":"1e732455cadbbf86f2052ba4fe11f25e7ea7d304","admission":{"class":"remote","floor_gib":25.0,"free_gib":272.0275573730469,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"test_exec_bep":{"unit":{"results":454,"remote_executed":454,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":96,"remote_executed":96,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"required","reason":"the change touches cmd/gc/BUILD.bazel","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1793.581},"farm_test_seconds":15780.236,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":76.179,"evidence_errors":[],"probe":["GATE_FARM_PROBE verdict=clear waited=0s load1=35.93 load5=38.56 load15=23.80 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=9 max_load1=35.93 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 28.23 36.39 23.54 18/1138 39265"],"window":{"readings":9,"max_load1":"35.93","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":45729}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":601,"wait_timed_out":1,"run_start_load":95.16,"run_max_load":107.21,"run_mean_load":100.84,"run_readings":16,"wait_first_load":128.18,"wait_max_load":140.97,"wait_mean_load":119.88,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":510,"environment-absence":103},"top_level_counts_by_reason_class":{"other":253,"environment-absence":56},"tests":{"elided_array":{"items":613,"bytes":228774}}},"test_cmd":{"elided_array":{"items":5,"bytes":2139}},"test_counts":{"PASS":177700,"FAIL":0,"SKIP":629},"diff_tests_executed":"diff_tests_executed:\n  TestAppendRigHookStoresExcludesSuspendedRig PASS (integration-packages-bc482d2ae768251ad47f.log, unit-5a9df316125cd0aeff2e.log)\n  TestCityScopedCustomScaleCheckColdPoolWakesForRigRoutedWork PASS (integration-packages-251f1cf8cede4438b2d5.log, unit-baf91b347b5e19e9c902.log)\n  TestCityScopedCustomScaleCheckRunsOncePerEvaluation PASS (integration-packages-509ef0a6cd81866833cc.log, unit-5f5a383363926044dfbf.log)\nGATE_TEST_EVIDENCE_RESULT ok: 3 diff-owned tests verified by name\n"}
```

Full complete execution retained: 6219 lines; /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/proof/farm-evidence/execution.json; SHA256 ec25a7b79fac87638c66edb1f706bf712c75902b7aa1f118b487cca84c578279.
Full native-floor steps retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/proof/farm-evidence/floor-topup.json; SHA256 0fb83eb111b14338b5b81e5521e04d172d10674c6fb1bbead2c1638e2dfa84cb.
Full qualified skip source/reach/BASE proofs retained: 33190 lines; /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/proof/skip-audit/inventory-qualified.json; SHA256 a8aa005570885d24cf3bf7efbf874fa75f5ed488791b8cf343da07cf5c2dde20.
Full paired context plan retained: 106 lines; /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/proof/base-skip-comparison-2/plan-target-contexts.json; SHA256 e6ba15c42e9f0c87cd02078b35c5aac7ae486bf79184f0b9b9f05a045a072bbc.
Full CI leaf account retained: 36 lines; /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.farm2-ci-required/accounting-receipts.json; SHA256 fdad303a98f8ab7f7a5eeef0ba81e065f73bc83a8d7004f86e53fbad78002cd8.
Full by-name independent reader retained: 9 lines; /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/proof/by-name-independent.txt; SHA256 54cb9b5c86687ffa34a57f6fcdf40a50c65cd3f2d6c765ee4965e313e95aaf1c.

No old interrupted farm result, stopped local run or historical gate PASS contributes to this verdict. This gate makes no merge or shipped assertion.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-13mqb1f2.c3-farm2-1798740777/evidence
