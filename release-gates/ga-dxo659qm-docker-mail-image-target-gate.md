# Mail image build target release gate — ga-dxo659qm

**Verdict:** **PASS**

Recorded: 2026-12-12T04:08:16.062397+00:00. This gate authorizes PR publication; merge requires exact-head CI and MPR approval.

- Deploy bead: ga-dxo659qm; build: ga-2dd6hj4q; review: ga-1gp1m6hr.
- Reviewed source: `4ce7107bb540ffbfc2ba9bdf8bd3a086dee7e9a0` (resolved as a commit, never a branch tip).
- Canonical merge: `2ee0453285a8b3ecf580c5a8e5272543bbba30fe`; gate_base: `77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562`.
- DEPLOY_MODE: remote; base branch: main; push remote: fork (origin dry-run rc1).
- merge_state: clean (origin/main@77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562).
- gate_base_kind: current-tip; merge_validation: merge result built and vetted here.
- Source scope: 2 reviewed commits, 3 files, +76/-3; Makefile, deployment instructions, and one regression test for the same image target.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-1gp1m6hr explicitly passes this exact source; its deferred suite was independently run here. No carryover or reviewer-added commit. |
| 2 | Acceptance criteria | PASS — discoverability, prerequisites, build context/tag, kind-loading instructions and security preservation checked below; independent image build succeeded. |
| 3 | Tests and required CI accounting | PASS — full-suite runner valid; 166663 PASS, 0 FAIL, 627 SKIP; owned test PASS by name. All six required leaf jobs accounted below. |
| 4 | High-severity review findings | PASS — zero unresolved high findings. The review carries only one minor help-format issue and one header nit. |
| 5 | Clean final source | PASS — clean dedicated source checkout verified before this gate record; the record is the only added deploy artifact. Commit cleanliness is read back before publication. |
| 6 | Merge state and build/vet | PASS — clean merge against the pinned base; `bazel build --config=remote-exec --noremote_local_fallback //...` completed rc0, including nogo lint/vet. |
| 7 | Single feature theme | PASS — a discoverable mail-image build target, its instructions, and its contract test. |

## Acceptance evidence

- `make -n docker-mail` emits the existing Docker prerequisite checks, `docker build -f contrib/k8s/Dockerfile.mail -t gc-mcp-mail:latest .`, and conditional kind loading. The target is in `.PHONY` and has a help entry.
- Independent `make docker-mail` on a fresh view of the canonical merge exited 0. Image ID: `sha256:3eb344410becbbfe4e4458997541e03024c987c3002424b71eb8fbcd2b562c70`. Empty owned kubeconfig prevented any live-cluster action; no image was published. Log: `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/mail-image-result.txt`.
- The deployment header documents kind loading using the sibling targets’ convention. The owned regression test verifies the target, context, tag and kind command. Builder/reviewer harness evidence is input; this run claims an independent image build, not a new full-cluster smoke.
- `Dockerfile.mail` has no changes in this diff, preserving its security pins. The existing non-numeric USER/runAsNonRoot deployment defect remains separate work, ga-61pa5gih.7; no launch repair is claimed here.
- Relevant guards, nogo, formatting, docsync and generated artifacts passed through the fast lane and full unit gate.
- Complexity zero-growth form (ii): base and merge `make complexity-check` both exit 2 with byte-identical output, SHA256 `2d0e6a63962ad416f417d2f80c0dddc1da45d1af420afa9e301f1a14b74a5e45`. Pinned `make complexity-diff` prints the base and `complexity: no threshold changes`. No baseline edit or production Go change.

## Test evidence

- test_cmd_scope: full-suite; test_exec_mode: remote-exec; waiver_ref: none; failure_attribution: none.
- Launcher: `gate-criterion3.sh --repo /var/tmp/gc-merge-validate.i8eE9TcC --base 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/deploy-bead.json --owned /home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/owned.tsv --run-dir /home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/c3/evidence`, detached via `gate-detached-run.sh`.
- The runner executes unit `make -k check`, acceptance (including solo targets), integration-packages, full integration minus the canonical latency list, and the list’s separate clear-probe latency phase. All phases use these actual recorded flags:

```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

- test_counts: 166663 PASS, 0 FAIL, 627 SKIP (top-level result lines summed across retained job logs).
- diff_tests_executed: `scripts TestMakeDockerMailBuildsTheImageTheDeploymentRuns` PASS, `unit-b0c13e82fd961ff4f637.log`; one owned test verified by name, no owned SKIP/FAIL/MISSING.
- test_exec_bep: `{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}`. Total 591 remote results; zero cached flags, retries or non-remote strategies; all phase windows valid.
- farm_test_seconds: 13011.92; fallback_reason: none; delta_gate: shadow, full (no PR/prior gate); split_strict: not required, computed from this tree’s 17 storage globs, ok=true.
- latency_leg: measured, clear probe, first attempt; TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget PASS.
- floor_topup: complete; 14 steps, each rc0, including beadstest, Darwin compile, runner self-tests and environment-absence top-ups; owned_topup: empty. Remote slot released before the native floor.
- Native-floor load: `{"threshold":15,"waited_seconds":150,"wait_timed_out":0,"run_start_load":14.63,"run_max_load":17.95,"run_mean_load":16.69,"run_readings":7,"wait_first_load":21.05,"wait_max_load":21.05,"wait_mean_load":17.5,"wait_readings":6,"read_errors":0}`. Main farm execution takes no host-load wait; its outer telemetry is retained separately.
- skip_inventory: retained in execution.json. Non-owned skips cover provider capabilities, OS/live opt-ins and absent fixtures. Environment-absence cases were re-run by package in the native floor; remaining non-owned skips are inventoried. No skip condition, shared helper, or production Go path changed; the only changed test body passed.
- test_log_dir: `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/c3/evidence/remote/logs`; floor logs: `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/c3/evidence/remote/floor-logs`. ICU74 check OK, recorded provenance. Test bd was the merge tree’s pinned v1.4.0, resolved by the wrapper.
- Full execution record retained: `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/c3/evidence/execution.json`; SHA256 `d2d58db5a56222d27faf97bcab4db1a914692cdaefb48b613d61ead079820ca9`. Compact record: `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/criterion3-compact.json`. Inventories and per-test logs remain outside this gate file.

## Fast lane and required CI closure

- fast_lane: PASS before suite launch. `make fmt-check` used pinned golangci-lint 2.14.0 (resolved 2.14.0, mismatch=false); `make lint` ran nogo remotely. Shell guards passed: release-dist-ignore, routed-test-rows, split-topology-rows, residency-boundary, gomod-replace, core-boundary, eventexport-isolation.
- drift_lane: `make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback"` then `git diff --exit-code`, PASS. Every fast lane ran in its own fresh view; `gate-base.sh run` pinned base-sensitive checks.
- known_red_precheck: proceed, nothing known red. `check-routed-test-rows` passed; tracker ga-1ptv4jey reported stale.
- ci_lane_run: n/a (no CI-configuration change); platform_lane_log: n/a (no Windows-tagged owned test).
- ci_required_closure: `ci_required_triggers.py /var/tmp/gc-merge-validate.i8eE9TcC 77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 4ce7107bb540ffbfc2ba9bdf8bd3a086dee7e9a0 fork`; workflow blob `3e3d862bca69271ddf02df0848da25899b5a3293`; 6 LEAF jobs. `check` is an aggregator and takes no separate status. The Makefile matches the shared filter.

| Job | Accounting | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Workflow runner script with EVENT_NAME=pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH=; rc0; `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/ci-runner-policy-result.txt`. Output selects Linux Ubuntu runners and Windows 2025 native runners. |
| changes | LOCAL-PASS | Closure/filter tool above; shared MATCH Makefile, suite_mode full; `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/ci-required-triggers.txt`. |
| pack-gate | LOCAL-PASS | Actual workflow retry loops: `scripts/update-bundled-gastown-pack --check`, then `GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live`; rc0; `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/ci-pack-gate-result.txt`. Network probe rc0. |
| windows-lane | LOCAL-PASS | Workflow’s whole-module Windows builds/test links, Windows analyzer builds/test links, and whole-module Darwin builds/test links; rc0; `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/ci-windows-cross-result.txt`. Compilation only. |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows execution; credential closure from windows_reach.sh exits0 with no changed paths; `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/windows-credential-closure.txt`. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows execution; independently computed closure over both allowlists, herdr step and windows-only-tests tool: 98 module directories, no changed paths; `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck/windows-native-reach.json`. |

- windows_reach: none for each native job, independently computed; no Windows-owned test or Windows build-path change.
- deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner).
- not_covered: none. PR-open PASS is not merge clearance from CI: `CI / required` and both deferred native jobs must succeed on the published head.
- Evidence root: `/home/jaword/projects/gc-management/.gc/artifacts/ga-dxo659qm-gate.mm9RQUck`. Two setup-only attempts preceded successful checks (C6 polling option rc2; policy missing service environment rc1); neither ran a build/test verdict. Corrected runs above are the evidence.

## Retained lane records

```text
policy-result.txt: GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
policy-result.txt: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.i8eE9TcC head=2ee0453285a8 tree=78a6676cc2f8 dir=/var/tmp/gc-fresh-tree.JzeAkJ modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.i8eE9TcC,bazel-out
policy-result.txt: GATE_BASE_RECORD base=77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.JzeAkJ
drift-result.txt: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.i8eE9TcC head=2ee0453285a8 tree=78a6676cc2f8 dir=/var/tmp/gc-fresh-tree.QvxQZ2 modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.i8eE9TcC,bazel-out,bazel-testlogs
complexity-lane.txt: FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.i8eE9TcC head=2ee0453285a8 tree=78a6676cc2f8 dir=/var/tmp/gc-fresh-tree.KVgo5T modified=0 untracked=0 ignored=5 ignored_names=.bazelrc.local,bazel-bin,bazel-gc-merge-validate.i8eE9TcC,bazel-out,bazel-testlogs
complexity-lane.txt: GATE_BASE_RECORD base=77bf378d155a634d7ce62f8e3a6e6ba2cd8f8562 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.KVgo5T
```

- rbe_state: `{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}`.
- admission: `{"class":"remote","floor_gib":25.0,"free_gib":54.373905181884766,"waited_seconds":0.001,"cap":2}`.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-dxo659qm.c3/evidence
