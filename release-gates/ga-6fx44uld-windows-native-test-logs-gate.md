**Verdict:** **PASS**

# Native Windows retained test logs

Bead: ga-6fx44uld. Build: ga-a9fk0bph. Review: ga-227gk7km (PASS).
Reviewed source: `50f477756aa55a21e2cd664263c81f32d00fb385`. PR: https://github.com/gastownhall/gascity/pull/9640.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — reviewer verdict verified on the exact source above. |
| 2 | Acceptance | PASS — all seven logging contracts checked; both real native receipts below verified. |
| 3 | Tests | PASS — full canonical suite, all owned tests by name, and the changed CI jobs completed successfully. |
| 4 | No open HIGH findings | PASS — zero; review F1 is a nit and F5 was an observation settled by native execution. |
| 5 | Clean branch | PASS — clean source checkout; publication adds only this gate record, with clean status checked before push. |
| 6 | Merge state and build/vet | PASS — clean merge result built with Bazel; full nogo passed. |
| 7 | One feature theme | PASS — native Windows verbosity and retained evidence, with matching tests and policy hash. |

## Canonical suite evidence

```text
merge_state: clean (origin/main@7f092064ee5a38196556aaa925948c84d3f46067)
gate_base_kind: current-tip
gate_base: 7f092064ee5a38196556aaa925948c84d3f46067
merge_validation: the clean merge result was built, vetted and tested; its tree also matches the real PR CI merge tree 18bb6b7848f473be6f2c0cd67c6e89efc5a42222.
test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.sfW6XL --base 7f092064ee5a38196556aaa925948c84d3f46067 --bead-json /var/tmp/gc-deploy-ga-6fx44uld.1kn5mh/bead.json --owned /var/tmp/gc-deploy-ga-6fx44uld.1kn5mh/diff-owned.txt --run-dir /var/tmp/gc-deploy-ga-6fx44uld.1kn5mh/criterion3/evidence-2
test_cmd_scope: full-suite
test_counts: PASS=160120 FAIL=0 SKIP=618
diff_tests_executed:
  TestWindowsNativeEvidencePolicyControls PASS (unit-271bc77ad6715453dfe1.log)
  TestWindowsNativeJobsPrintPerTestResults PASS (unit-ee115c844954da53d34d.log)
  TestWindowsNativeJobsRetainTheRawLogByHeadSHA PASS (unit-db0feb4ad70da6248282.log)
test_log_dir: /var/tmp/gc-deploy-ga-6fx44uld.1kn5mh/criterion3/evidence-2/remote/logs
test_exec_mode: remote-exec
fallback_reason: none
waiver_ref: none
farm_test_seconds: 13669.668
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 15, "results": 15, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 427, "results": 427, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 76.95468139648438, "waited_seconds": 0.001}
delta_gate: shadow; full gate; no narrowing applied.
owned_topup: []
floor_topup: complete; all 16 steps exit 0; load={"read_errors": 0, "run_max_load": 87.28, "run_mean_load": 75.34, "run_readings": 9, "run_start_load": 74.65, "threshold": 15, "wait_first_load": 73.49, "wait_max_load": 83.09, "wait_mean_load": 78.91, "wait_readings": 21, "wait_timed_out": 1, "waited_seconds": 601}
latency_leg: measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS
skip_inventory: /var/tmp/gc-deploy-ga-6fx44uld.1kn5mh/criterion3/evidence-2/execution.json; classified entries {"environment-absence": 90, "other": 514}
skip_justification: existing fixture, provider-scope and platform/configuration skips; environment-absence cases received the required local top-up. No skipped test is in either changed Go package.
failure_attribution: none (zero failures).
```

Fast lane: isolated fresh views passed full nogo, format, all four make-check shell guards, zero complexity growth, and `make bazel-sync` plus an empty `git diff --exit-code`. Full FRESH_TREE_RECORD/GATE_BASE_RECORD lines are retained in /var/tmp/gc-deploy-ga-6fx44uld.1kn5mh/fast-lane/units/gate.w1.stderr.log. Build/vet: /var/tmp/gc-deploy-ga-6fx44uld.1kn5mh/criterion6-explicit-rbe (exit 0). `make check-hooks` confirmed active .githooks.

## Required CI closure

```text
ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.sfW6XL 7f092064ee5a38196556aaa925948c84d3f46067 50f477756aa55a21e2cd664263c81f32d00fb385 fork; workflow_blob=75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1; 6 LEAF jobs.
ci_required_accounting:
  runner-policy | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46454729261 | Runner policy, completed success at the reviewed head.
  changes | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46454729261 | Detect changes, completed success at the reviewed head.
  credential-provider-windows | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46454729261 | Credential provider / Windows process tree, completed success at the reviewed head.
  pack-gate | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46454729261 | Pack compatibility gate, completed success at the reviewed head.
  windows-lane | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46454729261 | Windows lane / cross-compile, completed success at the reviewed head.
  windows-lane-test | CI-PASS https://github.com/gastownhall/gascity/actions/runs/46454729261 | Windows lane / native tests, completed success at the reviewed head.
windows_reach: none — credential-provider helper and a separate GOOS=windows native-allowlist import closure found no changed non-test input. Both native jobs actually ran.
deferred_to_pr_ci: none
not_covered: none
```

## Native receipts

Positive: [CI run](https://github.com/gastownhall/gascity/actions/runs/46454729261) at the reviewed head. All three retained files have matching head/merge/Go/GOFLAGS headers. Named PASS results verified in credentialprovider, genshell, genshelltest and processgroup, and in both credential-provider steps; both uploads succeeded with contents: read unchanged. CI merge 298f109a1122e77b404369a1a19fa6094caba6e6 has the pinned base and reviewed head as parents; its tree equals the canonical merge scratch.

```text
platform_lane_log: run=46454729261 attempt=1 job=Windows_lane___native_tests#141974700298 conclusion=success head_sha=50f477756aa55a21e2cd664263c81f32d00fb385 base_sha=none artifact=windows-lane-test-50f477756aa55a21e2cd664263c81f32d00fb385-1#15397145379 file=Windows_lane___native_tests__windows-native.log sha256=76f627aba2dfc1961f2b479340fedb76b6f7cc76a9db70e03620c2621fb59f35
platform_lane_log: run=46454729261 attempt=1 job=Credential_provider___Windows_process_tree#141974942765 conclusion=success head_sha=50f477756aa55a21e2cd664263c81f32d00fb385 base_sha=none artifact=credential-provider-windows-50f477756aa55a21e2cd664263c81f32d00fb385-1#15396187046 file=Credential_provider___Windows_process_tree__credential-integration.log sha256=3fa73ec0d10c33a72785b3f7606c1ad5c84b183d63a97188cb0e39d3731faac1
platform_lane_log: run=46454729261 attempt=1 job=Credential_provider___Windows_process_tree#141974942765 conclusion=success head_sha=50f477756aa55a21e2cd664263c81f32d00fb385 base_sha=none artifact=credential-provider-windows-50f477756aa55a21e2cd664263c81f32d00fb385-1#15396187046 file=Credential_provider___Windows_process_tree__credential-unit.log sha256=94b45faec6e42be122f3e4f77099996c97d43a4dc5ee571f9d587b46654dcd04
```

Negative: [scratch PR #9641](https://github.com/gastownhall/gascity/pull/9641) is verified CLOSED, mergedAt=null. [Native run](https://github.com/gastownhall/gascity/actions/runs/46455147040) job 141976317476 failed on the sole intentional test; its upload succeeded. Raw log: `--- FAIL: TestNativeWindowsRetainedLogFailureProof (0.00s)`. Proof branch removed from fork and local refs. Fork scratch #10 also closed unmerged after producing no run in 600 seconds. Neither scratch receipt is part of the deploy source.

```text
platform_lane_log: run=46455147040 attempt=1 job=Windows_lane___native_tests#141976317476 conclusion=failure head_sha=034d2704b9e3e3540fddb0b844e7000a975e4afe base_sha=none artifact=windows-lane-test-034d2704b9e3e3540fddb0b844e7000a975e4afe-1#15395197350 file=Windows_lane___native_tests__windows-native.log sha256=01552d3ef7db1af7f36c323fcbd655e36d0511e92d4d93c65427e4a9f4d93917
```

Publication requires CI / required green on the current PR head. Merge authority remains with MPR; this record grants no merge.
