# Managed server-mode bd init shared-server opt-out

**Verdict:** **PASS**

Bead: ga-71kfvn68; build: ga-wr5ltv; review: ga-79dussbh.
gate_head: 90f0d4e44fc6f7864f678941a159f6bd57bf6ed7
gate_base: 6c734d6308ee5967427798e887cd6a272db0d613
gate_merge: 43b88aebad18eef955b91df0179d51276889bd94
gate_tree: 51930aac27c233f7ded5b7e1e618ba83fbae4e69
merge_state: clean (origin/main@6c734d6308ee5967427798e887cd6a272db0d613)
gate_base_kind: current-tip
DEPLOY_MODE: remote
merge_validation: merged tree built, vetted and tested; MPR and the merge queue validate the final combined tree.
This PASS authorizes PR-open; current-head CI and the merge interlock below remain merge-time requirements.

| Criterion | Result | Evidence |
|---|---|---|
| 1. Review PASS | PASS | Review ga-79dussbh is closed PASS at this exact reviewed source. Single-pass policy applies; no review carryover or reviewer-added test commit. |
| 2. Acceptance | PASS | Canonical S4 init overrides both shared-server keys before environment overlay; legacy S1 applies the helper before the proxied/direct split. All four changed tests passed. AC1-7 and the deliberately excluded arms are accounted below; the merge-time prerequisite must be checked again by the merge authority. |
| 3. Tests and required CI | PASS | Fresh full canonical five-phase remote suite plus mandatory local floor: 161989 PASS / 0 FAIL / 618 SKIP; all four owned tests PASS by name. No cache-credited verdict, retry, waiver or failure attribution. Every required CI leaf is accounted below. |
| 4. Open HIGH findings | PASS | Zero unresolved HIGH findings. Reviewer coverage observations are informational: an ambient-pollution custom probe conflicts with the steady-state absence assertion, whereas the standard hermetic Bazel tests pass; actual DoltLite/external/native-open semantics remain outside this fix. |
| 5. Clean final branch | PASS | Reviewed source and canonical validation tree are clean. The only administrative addition will be this gate record on the mechanically derived deploy branch; the hooked commit and publication verify a clean final head. |
| 6. Merge state and build | PASS | Clean merge with pinned main. Full bazel build --config=remote-exec --noremote_local_fallback //... exited 0; nogo and policy also passed on this merge tree. No rebase or conflict resolution was performed. |
| 7. Single feature theme | PASS | Two reviewed commits (RED tests then GREEN production) touch three cmd/gc files, solely managed server-mode init shared-server opt-out. No unrelated theme or internal-doc contamination. |

## Acceptance evidence

AC1: source-contract-proof.json and reviewed-diff.patch establish the canonical server arm sets BD_DOLT_SHARED_SERVER=false and BEADS_DOLT_SHARED_SERVER=0 before overlayEnvEntries; that helper removes inherited duplicates before appending replacements. The owned recording-executor test passed both subtests.
AC2: the existing helper call is hoisted above the legacy proxied/direct branch. Both owned fake-bd child-environment tests passed and read false/0 from the spawned init command.
AC3: no steady-state production code changed; the owned ready-server environment guard passed. This does not assert absent keys in an arbitrary polluted ambient process.
AC4: no new test files, imports, process/environment/cwd/sleep call sites, resource-census inputs or ledger entries. Only the two fixture scripts and assertions changed; resource/policy checks ran in the full unit phase.
AC5: proven RED f6f291337515fb05ab34bc89291578736c9063fc (two test files only) precedes GREEN 90f0d4e44fc6f7864f678941a159f6bd57bf6ed7 (production file only). Fresh format, nogo, shell policy and complexity-zero-growth checks passed; hooks are active. Historical reviewer/build results are inputs, not reused test evidence.
AC6: gcOwnsScope is present on pinned base 6c734d6308ee5967427798e887cd6a272db0d613. Before MERGE, fetch and require git grep -q 'func gcOwnsScope' origin/main -- cmd/gc to succeed. A prerequisite present now is not a claim about future main; this exact command is carried into the PR and merge-request.
AC7: the prepared PR body cites measured A/B/C/D and names the exclusions. DoltLite policy is tracked by ga-wghyst; journaled provider-owned direct:local policy follow-up ga-4att7f5g was created, read back, routed to gascity/architect, and its notice gcg-22336513 was peek-verified. The PR body is verified against the created PR before clearance.

Historical real-bd A/B/C/D (bd 1.1.0; not rerun in this gate): A polluted HOME/no opt-out took an exclusive host shared-server gate then workspace gate and attempted shared Dolt startup; B polluted HOME/both keys off took only the workspace gate, matching clean-HOME baseline C and reaching the explicit unreachable endpoint. D polluted HOME/BEADS_BACKEND=doltlite/BEADS_DOLT_AUTO_START=0 took both gates, started real Dolt on 3308 and was still running at the 90-second cap. A subsequent cross-check found bd ignored the backend selector; D is measured behavior, not proof of functional DoltLite semantics. Persisted config semantics, external endpoint behavior and native open before scope pin were not measured by these experiments.

## Test execution

test_driver: env DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-71kfvn68 GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.5Moeji6K --base 6c734d6308ee5967427798e887cd6a272db0d613 --bead-json /var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/evidence
test_cmd_scope: full-suite
test_counts: 161989 PASS / 0 FAIL / 618 SKIP
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/evidence/remote/logs
heavy_mode: none
waiver_ref: none (no gascity waiver path)
failure_attribution: none
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-tagged owned tests)

```text
GATE_TEST_EVIDENCE logs_dir=/var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/evidence/remote/logs logs=574 logs_with_results=505
test_counts: PASS=161989 FAIL=0 SKIP=618
  (top-level result lines, column 0, summed over the 574 logs; a test that several jobs run counts once per job; sub-tests are not counted)
logs_without_results: floor-13.log floor-14.log floor-15.log unit-02e0324f1ef05430d7e4.log unit-04c4f9e4335a6f1c2dfa.log unit-0787047af2c4dad6aebc.log unit-0eb92a6bd00590d91db6.log unit-0eded8e058b22af3c47d.log unit-0f39cb7e4c03399a72c4.log unit-1a34395a607c0208a005.log unit-1e67f201b300dc5f9e78.log unit-21372f682c4033d14a80.log (+57 more)
diff_tests_executed:
  TestDefaultRigBdStoreInitPassesDefaultIdleTimeoutOnProxiedScopes PASS (integration-packages-cb110414c557c0928e82.log, unit-23e7d9fc763496dd8095.log)
  TestDefaultRigBdStoreKeepsDirectServerForNonBdContractCity PASS (integration-packages-18745ddf7d62465654f5.log, unit-4d20b3d28497f844aa39.log)
  TestInitBeadsForDirBuildsCanonicalBdInitProviderOp PASS (integration-packages-830685c60d0c2dd88567.log, unit-64014bc0bb3833bc198c.log)
  TestProviderLifecycleProcessEnvProjectsCanonicalDoltPaths PASS (integration-packages-cb110414c557c0928e82.log, unit-23e7d9fc763496dd8095.log)
GATE_TEST_EVIDENCE_RESULT ok: 4 diff-owned tests verified by name
```

skip_justification: 676 observed skip events at 321 source sites, all unchanged and outside the four owned tests; complete printed reasons are retained. Shared test-helper hunks are in cmd/gc/beads_proxied_idle_timeout_test.go; production hunks are in cmd/gc/beads_provider_lifecycle.go. All 91 default/integration/acceptance/BUILD-tag test-binary import closures are checked. Only cmd/gc is reached; its actual unit, integration, simulation and native-floor commands have separate pinned-base controls: 4 comparisons, 297 pre-existing skips, zero new, reason-changed or unjudged. Other skip packages cannot reach the changed inputs.

test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
skip_inventory: {"counts_by_reason_class": {"environment-absence": 90, "other": 514}, "tests": 604, "top_level_counts_by_reason_class": {"environment-absence": 43, "other": 256}}
COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a01, head rbe-a02)

## Required CI accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.5Moeji6K 6c734d6308ee5967427798e887cd6a272db0d613 90f0d4e44fc6f7864f678941a159f6bd57bf6ed7 fork
workflow_blob: 21ed97d172fdb7a3a18e353cb548fe3cd7976cf5
6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting:

runner-policy | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/ci-required/runner-policy-execution.json; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/ci-required/runner-policy-evidence.txt

changes | LOCAL-PASS | python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.5Moeji6K 6c734d6308ee5967427798e887cd6a272db0d613 90f0d4e44fc6f7864f678941a159f6bd57bf6ed7 fork; exit0; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/ci-required/closure.txt

credential-provider-windows | NOT-TRIGGERED |   credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'

pack-gate | NOT-TRIGGERED |   pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'

windows-lane | LOCAL-PASS | job own run commands and env at merged tree, exit0; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/ci-required/windows-lane-execution.json; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/ci-required/windows-lane-evidence.txt

windows-lane-test | DEFERRED-TO-PR-CI | runner_windows from runner-policy; Windows/amd64 CGO0 native test and selector import closure checked, no changed input reached; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/ci-required/windows-reach.json

windows_reach: {"credential-provider-windows": {"command": ["/home/jaword/projects/gc-management/packs/actual/deployer/scripts/windows_reach.sh", "/var/tmp/gc-merge-validate.5Moeji6K", "6c734d6308ee5967427798e887cd6a272db0d613", "90f0d4e44fc6f7864f678941a159f6bd57bf6ed7"], "exit_code": 0, "files": []}, "windows-lane-test": {"closure_packages": 80, "command": ["go", "list", "-mod=readonly", "-test", "-deps", "-f", "{{if .Module}}{{if .Module.Main}}{{.Dir}}{{end}}{{end}}", "./internal/credentialprovider", "./internal/genshell/...", "./internal/mail/exec", "./internal/platform/livefile", "./internal/processgroup", "./internal/sling", "./scripts/windows-only-tests"], "definition": "Windows/amd64 CGO0 default test binaries of both actual lists plus selector command", "exit_code": 0, "files": [], "root_packages": ["./internal/credentialprovider", "./internal/genshell/...", "./internal/mail/exec", "./internal/platform/livefile", "./internal/processgroup", "./internal/sling", "./scripts/windows-only-tests"]}}
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none
Native Windows runtime is not claimed. Merge requires current-head CI / required and every deferred job success (or its own path filter false).

## Execution predicates and load

test_exec_mode: "remote-exec"

test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 16, "results": 16, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 429, "results": 429, "retried": 0, "window_ok": true}}

rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}

fallback_reason: null

admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 70.98281860351562, "waited_seconds": 0.001}

farm_test_seconds: 13731.49

delta_gate: {"applied": false, "base": "6c734d6308ee5967427798e887cd6a272db0d613", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "90f0d4e44fc6f7864f678941a159f6bd57bf6ed7", "merge": "43b88aebad18eef955b91df0179d51276889bd94", "mode": "shadow", "phases": {}, "plan_sha256": "179676eef1c4a85fbd93e85916c35adc270fedd8719ef928d9568e2aeefd376f", "prior": null, "reason": "not-gate-pr", "tests": {}}

owned_topup: []

latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 258.315, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE waiting waited=0s load1=83.14 load5=53.70 load15=40.77 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE waiting waited=60s load1=93.62 load5=62.16 load15=44.50 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE waiting waited=120s load1=90.62 load5=67.14 load15=47.33 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE waiting waited=180s load1=53.82 load5=62.32 load15=47.00 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE verdict=clear waited=190s load1=45.55 load5=60.27 load15=46.50 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=8 max_load1=45.55 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 32.78 56.07 45.47 7/864 56069"], "window": {"max_load1": "45.55", "over_threshold": 0, "readings": 8, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}

floor_topup: {"complete": true, "load": {"read_errors": 0, "run_max_load": 12.37, "run_mean_load": 11.53, "run_readings": 7, "run_start_load": 9.75, "threshold": 15, "wait_first_load": 9.75, "wait_max_load": 9.75, "wait_mean_load": 9.75, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}, "remote_slot": {"outcome": "released", "released": true}}

load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 9.75
run_max_load: 12.37
run_mean_load: 11.53
run_readings: 7
wait_first_load: 9.75
wait_max_load: 9.75
wait_mean_load: 9.75
wait_readings: 1
read_errors: 0
base-native-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=8.54 run_max_load=10.08 run_mean_load=9.87 run_readings=2 wait_first_load=8.54 wait_max_load=8.54 wait_mean_load=8.54 wait_readings=1 read_errors=0
ci-required/windows-lane-evidence.txt: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.72 run_max_load=15.71 run_mean_load=13.36 run_readings=3 wait_first_load=10.72 wait_max_load=10.72 wait_mean_load=10.72 wait_readings=1 read_errors=0

GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"

The rootless podman socket answered OK through the isolation wrapper before the suite. Source audit found no test-container image pin requiring a pull. The suite carried the documented socket/Ryuk/unreaped-container settings. The wrapper reports PASS-THROUGH / NOT ISOLATED; this record makes no clean-environment claim. Bazel test action evidence is independently checked.

known-red-precheck: target=check-routed-test-rows verdict=green merge=0 base=- (it passes on the merge tree)
known-red-precheck: stale: tracker=ga-1ptv4jey `make check-routed-test-rows` passes on this merge tree; the tracker may be ready to close
known-red-precheck: proceed reason=nothing-known-red (check-routed-test-rows=green)

Fast lane: separate fresh views, pinned formatter 2.14.0, nogo/policy, make bazel-sync plus git diff --exit-code all PASS. Gazelle warnings are retained; the command exited 0 and no tracked file drifted. Complexity clause(ii): base and merge checks have identical red rows, and the pinned-base diff prints no threshold changes. The baseline was not edited.

## Retained evidence

Full execution.json retained: 6087 lines; /var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/evidence/execution.json; SHA256 6f43d2c061bac7bf3a6df9bf2970b9987f7bcc110fb67f7d72811fdef9de998f.
Full remote-phase-proof.json retained: 107 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/remote-phase-proof.json; SHA256 9a9464b2ced7ed2b21cbd670711310cd464c9af494f3c2339631cbf9f7aceaab.
Full source-contract-proof.json retained: 21 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/source-contract-proof.json; SHA256 0cb3bdf2a37dc625855b5336bb1b742e63f0495155c606c5bc38637e8de6d401.
Full reviewed-diff.patch retained: 128 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/reviewed-diff.patch; SHA256 3579379e4522e930623eb37161035a43c1984b5d003f1a072a18f37434b8c7fc.
Full test-evidence-final.txt retained: 10 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/test-evidence-final.txt; SHA256 f40e48dfcb3113454e902ee8cbd0c73bfd7c665a719ab06b5d99258bbb3d6eea.
Full diff-owned-explain.txt retained: 276 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/diff-owned-explain.txt; SHA256 028d0f264c74d9c9b475d849391cc5f65ae2ca4fcdd6873bbb4c3e5b88721b7e.
Full skip-inventory-audit.json retained: 5473 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/skip-inventory-audit.json; SHA256 3fed4f1747f6ff1847a77241087f1ca75d2d41d36e55958be5f5ffedb04d75e2.
Full skip-sites.txt retained: 321 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/skip-sites.txt; SHA256 30a7dbad56bc7c17391015df8feacab143d187f4d0662b0ea6f1a711388118cf.
Full skip-reach-audit.json retained: 5521 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/skip-reach-audit.json; SHA256 279c0830ddc69037e8a8063dec1de694aa7f872b1d51d7cf48a48d0a729ca3ef.
Full tag-reach-supplement.json retained: 769 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/tag-reach-supplement.json; SHA256 53f01a797e9d7ccd0b61e2d9be486ed2f4b3816c7944ea589054ccfc1e5eb4f8.
Full skip-comparison-proof.json retained: 146 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/skip-comparison-proof.json; SHA256 c310065887ae7b3c55d028f218f59175f60edb431366d73276a484161392ec34.
Full base-control-plan.json retained: 1625 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/base-control-plan.json; SHA256 fedf8b7c0fdf66a3544b20d4f14199e93cda9a33aaad545a2a0fe8ef0d23883c.
Full c6-evidence.txt retained: 149 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/c6-evidence.txt; SHA256 11f70d9f347c91548b799159aa83ef2e8d738dab0d73019415b9656717813700.
Full fast-evidence.txt retained: 162 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/fast-evidence.txt; SHA256 0e4b09234ad24c7e5de6b745e7831a9f9244c3c2f1a64d7387e321450ca0d045.
Full complexity-proof.json retained: 9 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/complexity-proof.json; SHA256 faea9f1ec0c900b2cf0acd836905246d1e3ce09d0c099175b17f772db4408499.
Full complexity-base.log retained: 282 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/complexity-base.log; SHA256 6273c17423539be59abf1c80d7a080642f2dd7ff36dba5b599ab0cc839d43b6d.
Full complexity-merge.log retained: 282 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/complexity-merge.log; SHA256 6273c17423539be59abf1c80d7a080642f2dd7ff36dba5b599ab0cc839d43b6d.
Full complexity-diff.txt retained: 4 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/complexity-diff.txt; SHA256 9d58557f5eda091267f3d5f9ac91949c6b8436392cc13b739cde78fd0c042557.
Full runtime-probe.txt retained: 7 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/runtime-probe.txt; SHA256 55f691e5d1ac0743c93422b61e358d9109155577dc3e74bd79991fa3ebf3f58d.
Full container-image-source-audit-full.txt retained: 42 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/container-image-source-audit-full.txt; SHA256 9bf8a82288927bbdfe3f29cb373c5abb3d0ca8b5ba9532b055b27189c87f0baa.
Full accounting.json retained: 92 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/ci-required/accounting.json; SHA256 6f7d0212bda6e0d8360af2e79a1f13013bbbb4cde686434ff7ddd8dccacc0630.
Full windows-reach.json retained: 43 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/ci-required/windows-reach.json; SHA256 445e3117aec11fdccd619849455875407d258da864b4029865a4a5431bd4d21a.
Full pr-body.md retained: 30 lines; /var/tmp/gc-deploy-ga-71kfvn68.ChpaiC5P/pr-body.md; SHA256 4de98dfd75c12deb1c09029f06c6418d23a1b05a025a866dfb69756bcabf5051.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-71kfvn68.c3/evidence
