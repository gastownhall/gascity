# Release gate: security dependency floors (ga-53s9gtcy)

**Verdict:** **PASS**

Evaluated 2026-12-22T14:04:19.363984+00:00. Publication clearance only; merge requires green required CI and native Windows results on the published head.

deploy_mode: remote
reviewed_commit: d5bdec44600846314f2df969403acba102b39e4e
review_bead: ga-1hza7cjp; build_bead: ga-5vmpnfpi
gate_base: a6386d0d0784ef27f07cfb0619267df1de743bc3
gate_head: d5bdec44600846314f2df969403acba102b39e4e
merge_validation_head: f238ffb6478cce576cababd03c751e5d70d9d281
gate_tree: b39b01ee7f13ef705abe8b787dafe812d31e99ea
merge_state: clean (origin/main@a6386d0d0784ef27f07cfb0619267df1de743bc3)
gate_base_kind: current-tip
merge_validation: merge result built and vetted; merge-time checks remain required

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS. Closed review ga-1hza7cjp explicitly passes the git-resolved reviewed commit. No carryover or reviewer-added tests. |
| 2 | Acceptance criteria met | PASS. parse5 8.1.1 in both dashboard locks; entities 9.0.0 is its required released dependency. docutils floor >=0.23.1 and hash lock 0.23.2; both PyPI hashes match. Exact workflow scanner and policy: 5 -> 2 unaccepted rows; all remaining rows named below with reason and decider, satisfying the revised exit contract. Dashboard checks and local preview pass. |
| 3 | Tests pass | PASS. Canonical full-suite runner exits 0, criterion3_valid=true; all five main phases and the required split-strict lane have fresh remote verdicts. Changed Go test PASS within full-suite logs; all five Python floor tests PASS by name under supplementary Bazel verbose runner with original test file unchanged. Required-CI accounting below. |
| 4 | No HIGH review findings open | PASS. Review reports no security blocker/major/minor in this diff and no unresolved HIGH review finding. The two known pre-existing dependency risks remain explicitly disclosed; no waiver is claimed. |
| 5 | Final branch is clean | PASS. Isolated branch at reviewed source has empty git status. This record is the sole publication addition; post-commit cleanliness verified before push. |
| 6 | Merge state and build/vet | PASS. Clean scratch merge on the recorded base; bazel build --config=remote-exec --noremote_local_fallback //... passes all 1,532 targets including nogo, 55.606 s. |
| 7 | Single feature theme | PASS. One dependency-scan remediation with lockfile floors and regression assertions. Two source commits cite the accepted build bead; complete ancestry guard passes; no independent feature or internal-doc contamination. |

Acceptance and residual risk:
- CI-pinned osv-scanner v2.7.0 binary SHA-256 matches the workflow. Exact source-scan flags and unchanged security_scan_gate.py run over clean base and merged exports. Raw scanner exits 1 (findings); policy exits 1 on both trees, with 5 then 2 unaccepted rows. This is the revised acceptance contract, not a claim that Security Scan is green.
- Removed: docutils GHSA-c3cf-rq9c-2hg9 and parse5 GHSA-wp8c-jm64-5g84 in both dashboard locks. Existing six source-scoped accepted findings remain accepted, without an allowlist edit.
- Remaining: orjson 3.11.8, PYSEC-2026-4403 (HIGH 8.2) and PYSEC-2026-4406 (CRITICAL 9.8). Latest released orjson 3.13.0 remains affected; no compatible released upgrade clears them. Pinned mcp-agent-mail declares orjson>=3.10.7,<4 as a hard dependency. An unreleased source pin breaks the released/hash-locked contract and does not establish a complete fix. Removal or risk acceptance belongs to mayor, then operator; builder report gcg-39360513 was peek-verified. No new waiver.
- Workflow path filters do not trigger Security Scan automatically for this dependency-only PR; equivalent local scan evidence is retained. The unhandled PR-open instruction asking for that CI result is escalated after PR creation.
- Initial auxiliary comparison used the wrong cwd and missed six existing scoped waivers. The actual workflow-policy subprocess already reported 5 -> 2; corrected comparison reuses the saved raw JSON with the proper export cwd. Original report and correction retained; no scanner retry or policy change.

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-53s9gtcy.c6_9rqse --base a6386d0d0784ef27f07cfb0619267df1de743bc3 --bead-json /var/tmp/gc-gate-ga-53s9gtcy-deploy.gc_9qj2t/bead.json --owned /var/tmp/gc-gate-ga-53s9gtcy-deploy.gc_9qj2t/owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence (detached service)
test_cmd_scope: full-suite
test_counts: {"PASS":168353,"FAIL":0,"SKIP":630}; runner counts top-level Go result lines across retained suite/floor logs; Python five separately verified
split_strict_raw_counts: {"PASS":21147,"FAIL":385,"SKIP":155}; existing known baseline FAILs judged by workflow oracle: 0 new failing shards, 0 ratchet/cap failures, all 30 reports; baseline lists unchanged
test_exec_mode: remote-exec
test_exec_bep: {"unit":{"results":453,"remote_executed":453,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":26,"remote_executed":26,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":98,"remote_executed":98,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"}
fallback_reason: none
admission: {"class":"remote","floor_gib":25.0,"free_gib":938.2328834533691,"waited_seconds":100.012,"cap":2}
farm_test_seconds: 14857.204
owned_topup: []
floor_topup: {"complete":true,"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":68.93,"run_max_load":95.04,"run_mean_load":81.63,"run_readings":10,"wait_first_load":32.22,"wait_max_load":68.93,"wait_mean_load":36.89,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}}
latency_leg: {"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":86.111,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=60.23 load5=64.60 load15=35.87 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=43.13 load5=60.41 load15=35.10 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=8 max_load1=43.13 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.51 56.07 34.34 9/943 40879"],"window":{"readings":8,"max_load1":"43.13","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0}
heavy_mode: none
split_strict: {"decision":"required","reason":"the change touches internal/api/dashboardspa/web/package-lock.json","owed":true,"ok":true,"result":"pass","result_reason":"the workflow's Split-strict verdicts step exited 0","shards":30,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":[],"farm_test_seconds":1478.044}
split_strict_test_exec_bep: {"results":30,"remote_executed":30,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}
split_strict_test_cmd: test_cmd: phase=split-strict BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/split-strict/split-strict.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
delta_gate: {"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"a6386d0d0784ef27f07cfb0619267df1de743bc3","head":"d5bdec44600846314f2df969403acba102b39e4e","merge":"f238ffb6478cce576cababd03c751e5d70d9d281","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"e9978d450ebd66b9b1f51bac29dd15a11b480ca7e2b322d385cd72eb3bd45854"}
waiver_ref: none (gascity has no waiver path)
ci_lane_run: n/a (no CI configuration changes)
platform_lane_log: n/a (no Windows-only owned test)
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/logs
floor_test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/logs (floor-*.log retained copies)
load_measurement_source: native floor; remote admission does not require a host load wait
floor_load_threshold: 15
floor_load_waited_seconds: 600
floor_load_wait_timed_out: 1
floor_load_run_start_load: 68.93
floor_load_run_max_load: 95.04
floor_load_run_mean_load: 81.63
floor_load_run_readings: 10
floor_load_wait_first_load: 32.22
floor_load_wait_max_load: 68.93
floor_load_wait_mean_load: 36.89
floor_load_wait_readings: 21
floor_load_read_errors: 0

diff_tests_executed:
  TestMCPMailImagePinsPatchedPythonDependencies PASS (unit-81d8a9af827e251f6b12.log)
GATE_TEST_EVIDENCE_RESULT ok: 1 diff-owned tests verified by name

Python shared FLOORS row: all five methods conservatively treated as owned. The original Bazel target passes in the fresh full suite; its main discards verbosity flags, so an additional temporary Bazel runner invokes that unchanged module with unittest verbosity=2. Original module SHA-256 is retained and checked before/after. This supplement adds names; it does not replace the full suite.
```text
test_below_floor_flags_only_low_copies (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_below_floor_flags_only_low_copies) ... ok
test_every_listed_lockfile_exists (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_every_listed_lockfile_exists) ... ok
test_package_lock_floors (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_package_lock_floors) ... ok
test_pnpm_lock_floors (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_pnpm_lock_floors) ... ok
test_version_key_orders_semver (lockfile_security_floors_test.LockfileSecurityFloorsTest.test_version_key_orders_semver) ... ok
```

Canonical phase commands (exact flags):
```text
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec
```

policy_lane: PASS; make lint with remote nogo flags; make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary
format_lane: PASS; bazel test --config=remote-exec --noremote_local_fallback //:go_format_test
drift_lane: PASS; make bazel-sync BAZEL_SYNC_FLAGS=--config=remote-exec; git diff --exit-code
fast_lane: PASS; separate fresh views, before suite setup/launch
known_red_precheck: proceed nothing-known-red; check-routed-test-rows passes here, tracker ga-1ptv4jey stale
failure_attribution: none (main/floor 0 FAIL; split-strict known baseline judged by unchanged workflow oracle, 0 new failures)
skip_justification: no owned test skipped; all remaining skips outside this diff. See retained inventory for platform-specific cases, provider/storage capability differences, helper-process branches and opt-in infrastructure. Every environment-absence package is attempted in the mandatory native floor.
skip_inventory: {"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56}}

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.ga-53s9gtcy.c6_9rqse a6386d0d0784ef27f07cfb0619267df1de743bc3 d5bdec44600846314f2df969403acba102b39e4e fork; exit0; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs require a status
ci_required_accounting:
```text
runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<artifact> python3 .github/workflows/scripts/runner_policy.py; exit0; runner-policy.log and runner-policy.output
changes | LOCAL-PASS | ci_required_triggers.py merged-tree path-filter evaluation; exit0; closure.txt
credential-provider-windows | NOT-TRIGGERED | closure: credential_provider filter no match
pack-gate | NOT-TRIGGERED | closure: packs filter no match
windows-lane | LOCAL-PASS | Exact four workflow run steps, including tools/nogo working directory; fresh-tree-run -> load-gate-run -> isolated-test-run -> windows-lane.sh; exit0; proof/windows-lane/output.txt
windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | runner_windows resolves to Windows; closure of both native allowlists and direct herdr native-test step computed with windows/amd64 cgo=0: 97 packages, no changed inputs; windows-native-reach.json
```
windows_reach (native Windows job): {"packages":["./internal/credentialprovider","./internal/genshell/...","./internal/platform/livefile","./internal/processgroup","./internal/mail/exec","./internal/session","./internal/sling","./internal/runtime/herdr"],"package_closure_size":97,"changed_inputs":[],"method":"GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go list -mod=readonly -test -deps -json over both native lists AND direct native-test workflow packages; nearest enclosing module package input, excluding *_test.go"}
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none

Retained evidence:
Full execution record retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/execution.json; SHA256 8c2d3ae2d82039e6ca818b63e4abd1a4e1bc998d33d81055250e0204db97def3.
Full skip inventory retained: 4914 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/skip-inventory.json; SHA256 95310be2fb030a19b8df2bdc2156795ef1aa61d012249988bea2102bff7633e0.
Full floor plan/results retained: 1140 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/floor-topup.json; SHA256 d5296da425d988e03a2575b1e32d785a31a0b372341ada3ae2d1c22035463cbe.
Full Go by-name re-read retained: 7 lines; /var/tmp/gc-gate-ga-53s9gtcy-deploy.gc_9qj2t/by-name-reviewed.txt; SHA256 408a14d68cad00be4e2206f79b01b1ea973c2f0436b8cde1ee64ad9e71dbd613.
Full Python by-name supplement retained: 59 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/proof/python-owned/output.txt; SHA256 4640ca28ffd1b682a5980e99bbbc0c37783dfceb44c36d8a9bfd452c5d6a5cfb.
Full scanner comparison retained: 113 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/proof/security-scan/comparison.json; SHA256 43a5b3d23894fb317965097cf94603f543cbfcb828d6f4a2bba7da77345a8e49.
Full scanner base policy summary retained: 111 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/proof/security-scan/base-summary.md; SHA256 a8076f5b712dfe79d176aeead0debc675d34e90bd269fabd7e61b9647d90f3b5.
Full scanner head policy summary retained: 107 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/proof/security-scan/head-summary.md; SHA256 dfb6d3ff4d91260b986e359d86cd7f8798033d195fb3032989d3efbf1de484cc.
Full registry provenance retained: 294 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/proof/security-scan/registry-proof.json; SHA256 31dfb57a313c76c7fb0f49fa6dc407ed67c7d159d828e98e4cfdb1c8e780288d.
Full dashboard check and preview retained: 185 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/proof/dashboard/check.log; SHA256 0868c6ca7ebc3512d14cd6ad2ac436674b659916331c0a7a958f1767792e686e.
Full split-strict workflow verdict retained: 14 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/split-strict/result.json; SHA256 9b62495bb6def88cc7dab516578fd5488d39701a083eb036a907b33bdf51e0a0.
Full split-strict execution audit retained: 16 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence/remote/split-strict/split-strict.evidence.json; SHA256 0b8f534aad7ac15385b89c090da0c55ab52c19ce38111cfd87794681ab9c4778.
Full split-strict raw by-name counts retained: 56 lines; /var/tmp/gc-gate-ga-53s9gtcy-deploy.gc_9qj2t/split-strict-by-name-reviewed.txt; SHA256 3b2a5ec57889877cb2c31a1558e3880918600ed0ac5be4859ffb92e6e498b6c6.
Full split-strict unchanged baseline proof retained: 4 lines; /var/tmp/gc-gate-ga-53s9gtcy-deploy.gc_9qj2t/split-strict-baseline-proof.json; SHA256 6c67f48b80d591132f564a6093213f14dc4d5e961b21b32fafcc3601e19cc47a.
Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.ci-required/closure.txt; SHA256 4f11114464547092c483c16fef3a7a27bb2a95676fcb0b4216edbd5877fd0afb.
Full Windows cross-compile output retained: 532 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.ci-required/proof/windows-lane/output.txt; SHA256 8da74a57856c13d5da7b1423a11facb63f73a7d174b64bee6b8ec1f7d26f5fbd.
Full native Windows reach retained: 15 lines; /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.ci-required/windows-native-reach.json; SHA256 dccd2586213f593bb27c36e6225978d71bcd778768845f86f74698b0b5879f74.

python_diff_tests_executed:
  test_below_floor_flags_only_low_copies PASS
  test_every_listed_lockfile_exists PASS
  test_package_lock_floors PASS
  test_pnpm_lock_floors PASS
  test_version_key_orders_semver PASS
python_owned_topup: supplementary temporary Bazel verbose runner over the unchanged original module; five real named PASS results; canonical full-suite scope unchanged

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-53s9gtcy.c3/evidence
