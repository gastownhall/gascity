# Kubernetes runtime channel P2 release gate

**Verdict:** **PASS**

source: a8d281562c68545dad0363f3542085f395aee32f
gate_base: 7432008e6e3708ccafe4ea59c100e04eec5db343
validation_merge: 3dc9eea37c0a16f8cb8606029cfcf4d58079b25c
validation_tree: 091d1e9a71a894e555a22a07d81a5c63148b2b60
merge_state: clean (origin/main@7432008e6e3708ccafe4ea59c100e04eec5db343)
gate_base_kind: current-tip
merge_validation: canonical merge built/vetted; MPR owns merge-time validation.
deploy_mode: remote; base_branch: main; push_remote: fork

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Code review ga-83ve6s4a plus text reviews ga-12865ght/ga-aik65r0g cover the frozen source; authority gcg-62972929. |
| 2 | PASS | AC1-AC14 accounted in full record, retaining exact-source D5/H/AF4 rulings, measured limits and complexity zero growth. |
| 3 | PASS | Fresh full-suite remote run, native floor, split-strict and 261 named owned tests; CI account below. |
| 4 | PASS | Zero unresolved HIGH review findings; historical scan findings and later-list observations remain disclosed. |
| 5 | PASS | Validation tree clean; publication and this summary update change only this record. |
| 6 | PASS | Pinned canonical merge: 1,551-target Bazel build including nogo completed, rc0. |
| 7 | PASS | One runtime-channel feature, default off; no F1/F2, image repair or enablement changes. |

test_cmd: gate-criterion3.sh (exact invocation and five phase commands retained in full record).
test_cmd_scope: full-suite
test_counts: PASS=180019 FAIL=0 SKIP=641
diff_tests_executed: 261/261 PASS by name, including two exact-source external PID1 lane tests; no owned SKIP/FAIL/MISSING.
criterion3_run: /var/tmp/gc-heavy-gate/runs/ga-757k8k3h.c3-evidence-2
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-757k8k3h.c3-evidence-2/evidence/remote/logs
test_exec_mode: remote-exec
test_exec_bep: five phases; 599 remote first-attempt results, zero cache hits/other strategies/retries; all phase windows valid.
rbe_state: enabled, valid certificate, matching worker-env; fallback_reason: none; heavy_mode: none
admission: remote25GiB/cap2; farm_test_seconds: 15513.799 (summed actions)
owned_topup: no missing names; floor_topup: 14/14 rc0; latency_leg: clear probe, two budget tests PASS; split_strict: PASS,30 shards.
test_bd: v1.5.1, cdca88866; exact binary/pin receipt retained in full record.
skip_justification: all 641 non-owned skips accounted, including native environment follow-up and fresh pinned-base comparisons; reasons/site proofs retained in full record.
failure_attribution: none; waiver_ref: none
policy_lane: PASS; drift_lane: BUILD/schema/census checks rc0; complexity: zero growth, clause(ii), no baseline edit.
ci_lane_run: n/a (no CI-config change); platform_lane_log: n/a (no Windows-tagged owned tests)
ci_required_closure: workflow_blob=3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs.
ci_required_accounting: changes,runner-policy,windows-lane,pack-gate=LOCAL-PASS; credential-provider-windows,windows-lane-test=DEFERRED-TO-PR-CI (non-linux-runner).
deferred_to_pr_ci: credential-provider-windows,windows-lane-test (non-linux-runner)
not_covered: none
windows_reach: credential-provider-windows=none; windows-lane-test=100 changed inputs; full closure/vet receipts retained.
load_threshold:15; load_waited_seconds:601; load_wait_timed_out:1; run_start_load:57.46; run_max_load:54.66; run_mean_load:46.11; run_readings:39.
isolation: PASS-THROUGH/NOT ISOLATED; no quiet-host or clean-environment claim.
prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-757k8k3h.c3-evidence-2/evidence

Full record (all test names, skip proofs, per-leaf commands/results and acceptance limitations):
/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-757k8k3h/gate-pass-publication-20270101-ny5t7nbn/committed-gate.md
SHA256: 6d5344ba130fe64ffefa5851ec00da5ae92fde26faf58f954110f6933a886fa2

Record-only refresh authorized by mayor gcg-64776193: one commit above 63a1a2b875feb8a943ef030fc9683a8026a7377a; product files unchanged, existing gate evidence retained, no tests rerun. Required PR CI and both deferred native jobs must pass on the current head before merge.
