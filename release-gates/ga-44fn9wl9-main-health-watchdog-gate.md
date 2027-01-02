# Main-health build watchdog release gate

**Verdict:** **PASS**

Evaluated 2026-12-14T22:00:45.476117+00:00 for `ga-44fn9wl9`. Gate PASS authorizes publication and MPR handoff. Merge requires CI / required to be green on the final PR head.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Reviewer ga-79ssvu1t PASS; independently recomputed whole-diff review carryover and reviewer-added-test proof below. |
| 2 | Acceptance criteria met | PASS | Push-main build, workflow-only draft self-test, off-push side-effect suppression, priority/p0 issue reuse, concurrency and least privilege verified against source and all 43 owned Python tests. First real workflow run also passed. |
| 3 | Tests pass | PASS | Fresh full-suite remote-exec: 166927 PASS / 0 FAIL / 630 SKIP; all five farm phases, measured latency leg and 14 native floor steps passed. Additional whole Python test file: 43 PASS / 0 FAIL / 0 SKIP. All six ci-required leaves CI-PASS at the reviewed source. |
| 4 | No unresolved HIGH findings | PASS | Reviewer PASS has zero unresolved HIGH findings. LOW follow-ups, including default Bazel wiring of the Python tests, remain disclosed in the PR. |
| 5 | Final branch clean | PASS | Isolated deploy branch contains exact reviewed source plus this record-only child. Active pre-commit checks and a clean post-commit status are publication guards. |
| 6 | Merge state recorded; builds | PASS | Clean merge onto the pinned origin/main below; Bazel build/nogo //... passed, 1531 targets. No rebase or conflict resolution performed. |
| 7 | Single feature theme | PASS | Twelve source commits, four files: watchdog YAML, escalation script, its tests, and one Makefile test-ci-policy line. Accepted lineage ga-57w356, ga-d1ye5k, ga-m1ry0y.1. No internal-doc contamination or stack. |

```text
deploy_mode: remote
base_branch: main
base_ref: origin/main
push_remote: fork
reviewed_source: 3c961f3ca8b280eeac0997dd5de896253b94db86
review_carryover_verified: b2df6792485d44fa3181df79d1f4c9dfa9f43ecc -> 3c961f3ca8b280eeac0997dd5de896253b94db86 patch-id 4e7c79f2af8ad8b8b37d43911a7ac5b98ba5f0bf
reviewer_tests_verified: a51903dea3c4547c94ada961eafb9b84e8157d39 -> b2df6792485d44fa3181df79d1f4c9dfa9f43ecc files=.github/workflows/scripts/test_main_health_escalate.py
merge_state: clean (origin/main@7f676b7640b057faa05638707dca3a64309833cd)
gate_base_kind: current-tip
gate_base: 7f676b7640b057faa05638707dca3a64309833cd
gate_head: 3c961f3ca8b280eeac0997dd5de896253b94db86
merge_validation_head: 42c61458bc454a5a57f93475739f278d8e72199d
gate_tree: 78df7ae3ac25760eb5f8388b9f6fff1a33028207
merge_validation: actual clean merged tree built and gated; docs/merge-time-guarantee.md governs subsequent base changes at merge time
source_scope: PASS, accepted IDs ga-44fn9wl9 ga-57w356 ga-d1ye5k ga-m1ry0y.1; no stack or cascade at admission; checked again before publication
test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: none
criterion3_valid: true
waiver_ref: none
test_counts: PASS=166927 FAIL=0 SKIP=630
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-44fn9wl9.c3/evidence/remote/logs
diff_tests_executed: 43 new Python tests each PASS by name; canonical Go diff-owned set empty
python_test_counts: PASS=43 FAIL=0 SKIP=0 ERROR=0
python_method: additive bazel test of complete test file in an injected temporary repository; three source/workflow/test files byte-identical before and after; gated source and BUILD files unchanged
skip_justification: 306 ordinary and 16 common/helper sites UNCHANGED; native-floor skips matched; no Go/test/helper/shared-declaration or module-input diff. One missing parser reason recovered from retained interleaved raw log at cmd/gc/order_exec_escaped_groups_test.go:213, backed by unchanged helper bytes. Original inventory retained.
fast_lane: format PASS; policy/lint PASS; four make-check shell guards PASS; actionlint PASS; workflow-policy Bazel targets2/2 PASS; BUILD regeneration/drift PASS, all before C3
runtime: rootless Podman/socket/ping PASS; ICU74 hashes PASS; explicit45GiB admission
known_red_precheck: corrected explicit --rig gascity; check-routed-test-rows green, proceed nothing-known-red. Initial rig-unknown call ran no gascity check and is not credited.
heavy_classification: mode=none
delta_gate: shadow decision full, not-gate-pr/no-pr-record; no narrowed run
ci_lane_run: PASS https://github.com/gastownhall/gascity/actions/runs/49401612787 head=3c961f3ca8b280eeac0997dd5de896253b94db86 event=pull_request; Build check success; Escalate broken main skipped
ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.0LFwIwRp 7f676b7640b057faa05638707dca3a64309833cd 3c961f3ca8b280eeac0997dd5de896253b94db86 fork
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
6 LEAF jobs need a status
ci_required_accounting:
runner-policy | CI-PASS https://github.com/gastownhall/gascity/actions/runs/49401613376 | job=https://github.com/gastownhall/gascity/actions/runs/49401613376/job/152052666083 conclusion=success; exact_source=3c961f3ca8b280eeac0997dd5de896253b94db86
changes | CI-PASS https://github.com/gastownhall/gascity/actions/runs/49401613376 | job=https://github.com/gastownhall/gascity/actions/runs/49401613376/job/152052941476 conclusion=success; exact_source=3c961f3ca8b280eeac0997dd5de896253b94db86
credential-provider-windows | CI-PASS https://github.com/gastownhall/gascity/actions/runs/49401613376 | job=https://github.com/gastownhall/gascity/actions/runs/49401613376/job/152053161585 conclusion=success; exact_source=3c961f3ca8b280eeac0997dd5de896253b94db86
pack-gate | CI-PASS https://github.com/gastownhall/gascity/actions/runs/49401613376 | job=https://github.com/gastownhall/gascity/actions/runs/49401613376/job/152053161395 conclusion=success; exact_source=3c961f3ca8b280eeac0997dd5de896253b94db86
windows-lane | CI-PASS https://github.com/gastownhall/gascity/actions/runs/49401613376 | job=https://github.com/gastownhall/gascity/actions/runs/49401613376/job/152052941565 conclusion=success; exact_source=3c961f3ca8b280eeac0997dd5de896253b94db86
windows-lane-test | CI-PASS https://github.com/gastownhall/gascity/actions/runs/49401613376 | job=https://github.com/gastownhall/gascity/actions/runs/49401613376/job/152052941624 conclusion=success; exact_source=3c961f3ca8b280eeac0997dd5de896253b94db86
windows_reach.credential-provider-windows: none; official helper exit0
windows_reach.windows-lane-test: none; own Windows test-list plus explicit herdr package closure, exit0
windows_execution: both native Windows jobs actually passed in the source PR CI; go list queries are metadata only and claim no local Windows execution
deferred_to_pr_ci: none
not_covered: none
host_gaps: none
```

Acceptance uses the mayor disposition a9204b9c (2026-10-05) and builder exit contract (2026-11-08). The older disposable-ref acceptance exception is not a release-gate waiver. No deliberate main failure, public issue, or notification was generated by this gate. Python FakeRun issue URLs are test fixtures.

Load observations, including busy intervals, are retained honestly:

```json
{"whole":"LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.30 run_max_load=40.40 run_mean_load=23.43 run_readings=62 wait_first_load=10.30 wait_max_load=10.30 wait_mean_load=10.30 wait_readings=1 read_errors=0","native_floor":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":39.91,"run_max_load":39.33,"run_mean_load":34.24,"run_readings":7,"wait_first_load":16.0,"wait_max_load":40.4,"wait_mean_load":32.3,"wait_readings":21,"read_errors":0}}
```

Whole command summary: threshold15, wait0s, start10.30, run max40.40/mean23.43. Native floor: threshold15, bounded wait600s timed_out1, start39.91, run max39.33/mean34.24; ordinary bounded-wait policy, not a claim of a clear host throughout. Latency had its separate clear farm probe. No attributed failure, waiver, test-result stitching, cache-credited remote test action, or retry was used.

The normal pre-PASS push retained its complete pre-push suite: 314/314 targets passed (22 executed, remainder cached). That cache-permitted hook result is additional publication evidence, not the fresh full-scope C3 result. Its start load12.20, run max58.51/mean35.40, waited0s. Operational publishing uses the fleet bd; test wrappers pin bd only in test lanes.

Compact canonical execution metadata:

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-44fn9wl9.c3/evidence/remote","gate_base":"7f676b7640b057faa05638707dca3a64309833cd","gate_head":"3c961f3ca8b280eeac0997dd5de896253b94db86","admission":{"class":"remote","floor_gib":25.0,"free_gib":60.05825424194336,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021","worker_env_origin_main":"sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"7f676b7640b057faa05638707dca3a64309833cd","head":"3c961f3ca8b280eeac0997dd5de896253b94db86","merge":"42c61458bc454a5a57f93475739f278d8e72199d","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"9ee05dbf88bab04b250fd71cf9d0a89a0f29404dd65c92565290d482536f28b7"},"test_exec_bep":{"unit":{"results":451,"remote_executed":451,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":97,"remote_executed":97,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":17,"remote_executed":17,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"split_strict":{"decision":"not-required","reason":"the change touches none of the 17 storage path globs","owed":false,"ok":true,"result":null,"result_reason":null,"shards":null,"targets":["//cmd/gc:gc_split_strict_test","//internal/api:api_split_strict_test"],"evidence_errors":null,"farm_test_seconds":null},"farm_test_seconds":15458.606,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":60.101,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=66.98 load5=82.24 load15=43.98 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=20s load1=47.97 load5=76.91 load15=43.04 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=47.97 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 36.07 71.76 42.23 9/874 41320"],"window":{"readings":6,"max_load1":"47.97","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":14,"bytes":43740}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-44fn9wl9.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":39.91,"run_max_load":39.33,"run_mean_load":34.24,"run_readings":7,"wait_first_load":16.0,"wait_max_load":40.4,"wait_mean_load":32.3,"wait_readings":21,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":511,"environment-absence":103},"top_level_counts_by_reason_class":{"other":252,"environment-absence":56},"tests":{"elided_array":{"items":614,"bytes":219854}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":166927,"FAIL":0,"SKIP":630},"diff_tests_executed":"diff_tests_executed: none (no diff-owned tests)\nGATE_TEST_EVIDENCE_RESULT ok: the diff owns no test\n"}
```

Retained evidence pointers (full arrays and logs stay outside the PR):

Full execution.json retained: 6245 lines; /var/tmp/gc-heavy-gate/runs/ga-44fn9wl9.c3/evidence/execution.json; SHA256 13623244bc47d3461b0cf3d8d5c5c1c2a4daf9405b4e3d9923c03e8664626227.

Full C3 command retained: 1 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/c3-command.txt; SHA256 b892707343eab341aa0baa2ef320e17040cc43dd6d6eac94521ccbc0f0d9f42c.

Full whole log reader retained: 6 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/reader-whole.txt; SHA256 d210881c56713bc9322c1991475649acf85b843953bb65afa32c75774b6cd475.

Full raw log/XML manifest retained: 10756 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/retained-artifacts-manifest.json; SHA256 80ecb7590d2e768ebbb3e93a5925f867d7482f08362010a46cce4007366538f5.

Full owned Python results retained: 316 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/python-owned-result.json; SHA256 e7bffe78c373c312181f873f989ac33023ed99354fc9e857987a252875d44f0f.

Full owned Python input identity retained: 69 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/python-inputs.json; SHA256 14ed3f51d3b9a82e4c853b078fdb3a878afa7a246294d6d4baddd95a07ce994c.

Full ordinary skip-site proof retained: 306 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/skip-sites-proof.txt; SHA256 844d9e836ba3fa402b1ee4a97b0401ed5f60329b619271248cefedc22aa8e8b5.

Full common skip-site proof retained: 16 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/skip-common-sites-proof.txt; SHA256 f6ac8d11974dbee00d2e1bcdeb2c566daffe989b3cd61ba48aebcc6577f6c6dc.

Full skip acceptance retained: 308 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/skip-acceptance.json; SHA256 49048b24cd632defbb9f6010dc91dc4d58f87cd02433e8cb1eb2d774949d1946.

Full acceptance evidence retained: 67 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/acceptance-evidence.json; SHA256 7395f3f90086a34bd1895ecf0da1678084b78d210ff1b3122b20f9f0efb55a99.

Full review carryover proof retained: 12 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/review-carryover-proof.json; SHA256 7075ad626e4d4fed6f382690a750a0d58a85b9256b02dcd5c25b06a76174ba44.

Full first real workflow run retained: 48 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/main-health-run-verified.json; SHA256 1db547367910eb7d674ead795cb05da7a4ab70896fffca2222f741bd1e84e17a.

Full required CI leaf receipt retained: 64 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/ci-required-run.json; SHA256 80041fe5fdd5c5fb2a2a97682fc981f78f12742faa1a3becc26db26583a4e25a.

Full native Windows reach retained: 40 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/windows-native-reach.json; SHA256 a5a1a8c299cd0fd728ddcfe0a7f7fc312a86c4cbef36dfe4267cbc852abd03db.

Full pre-push raw manifest retained: 2297 lines; /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-44fn9wl9-9pz0pz8j/prepass-bazel-artifact-manifest.json; SHA256 c1e24dd3478fc42be2a590fa636db337a8c9a64bd9aa637e2083261ac67bf6f4.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-44fn9wl9.c3/evidence
