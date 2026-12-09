# Bound read-message wisp purge attempts per tick

**Verdict:** **PASS**

Repository docs/PROJECT_MANIFEST.md is absent; applicable criteria come from release-gate-criteria.md.tmpl and engdocs/contributors/release-gate-criteria-conventions.md.

2026-12-07. Deploy ga-1gi3wl5r, build ga-as7d5o1, review ga-8ldsorzm. This authorizes PR opening; merge requires current-head CI / required and every deferred lane green. MPR exclusively merges.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Review PASS present | PASS | Round2 exact-source reviewer PASS; no carryover or source substitution. |
| 2 | Acceptance criteria met | PASS | Default 500 attempted deletes per tick, oldest first, failures consume budget and skips do not; candidates remain log, cross-tick drain and exact-cap quiet behavior independently verified in source and fresh raw test logs. |
| 3 | Tests pass | PASS | {"FAIL": 0, "PASS": 163866, "SKIP": 624}; five full phases, computed split-strict obligation, native floor, fast lanes, skip controls and required CI accounted below. |
| 4 | No open HIGH findings | PASS | Round2 review has no unresolved HIGH. Persistent oldest failures can starve later rows; a cursor is an explicitly accepted nonblocking followup outside this cap change. |
| 5 | Final branch clean | PASS | Exact source and tested merge clean; publication adds only this record. |
| 6 | Merge state and build/vet | PASS | Hook-less clean raw merge equals independent merge-tree; whole-tree remote build and nogo/vet exit0. |
| 7 | One feature theme | PASS | Five paths implement one read-message purge cap, including same-feature test rework; no independent theme or CI modification. |

## Source and acceptance

deploy_mode: remote
base_ref: origin/main
reviewed_commit: 7353678a32a16f41636136de3922caf927d11914
gate_head: 7353678a32a16f41636136de3922caf927d11914
gate_base: 3092f07e674aac477a2a8f17614f81bf8a6060cc
gate_base_kind: current-tip
merge_state: clean (origin/main@3092f07e674aac477a2a8f17614f81bf8a6060cc)
merge_commit_tested: 10ab39acb118c4c0d1920fc31fb0b7839fbe7e96
merge_tree_tested: 4806518a7cbc2a09b0c41653bc3b06e7cc808e52
merge_validation: MPR pins the cleared head and verifies the actual merge result if the base advances. No self-rebase, source edit or hand-resolved scratch.
preflight: origin fetched, gh auth0, exact source resolved, associated-PR API empty. Role freshened; aging18d clean; round-cap1; interlock0 before gate work. RBE config installed before C6. Exact C6 argv/logs in c6-commands.sh/c6-final-output.txt.
Acceptance source and completed test proof: {"accepted_ids": ["ga-1gi3wl5r", "ga-as7d5o1", "ga-5cyvo4nc"], "advisories": ["persistent oldest failures can starve later rows; cursor explicitly out of scope", "city retention enablement, bd upgrade, reaper override and binary deployment remain outside this PR", "PR must include raw seeded-backlog test PASS output and explicitly labelled asserted cap log message, related design ga-vujfwq,500 attempts/tick and about33 ticks per16.4k eligible successful backlog; no unsupported Closes line"], "criterion1": "PASS: round2 reviewer PASS on exact source; no carryover or reviewer-added commit", "criterion2_source": "Source independently inspected and fresh test proof complete: default500 attempted deletes; failures consume cap; skips excluded; unbounded SortCreatedAsc query; live recheck/error join preserved; seeded5/cap2 drains2,2,1 with cap message only first2 ticks.", "criterion7": "PASS: one mail purge cap theme with same-feature test rework", "deploy_hazard": {"exit_code": 0, "proof_file": "deploy-hazard-check.json", "resolved_matching_lines": ["GC_REAPER_SESSION_PURGE_AGE = \"876000h\""]}, "owned": ["cmd/gc\tTestWispGCMailPurgeBatchCapDefault", "cmd/gc\tTestWispGC_MailPurgeCapBoundsOneTickAndDrains", "cmd/gc\tTestWispGC_MailPurgeCapCountsFailedDeleteAttempts", "cmd/gc\tTestWispGC_MailPurgeCapExactlyMetStaysQuiet", "internal/mail/beadmail\tTestArchiveInjectedAutoHandoffReclaimedByReadGatedTTLSweep", "internal/mail/beadmail\tTestPurgeReadMessageWisps_CapDrainsAcrossTicks", "internal/mail/beadmail\tTestPurgeReadMessageWisps_CapExactlyMetIsNotCapped", "internal/mail/beadmail\tTestPurgeReadMessageWisps_CapStopsAfterLimitOldestFirst", "internal/mail/beadmail\tTestPurgeReadMessageWisps_DeleteErrorSurfacedAndContinues", "internal/mail/beadmail\tTestPurgeReadMessageWisps_DeleteFailuresCountAgainstCap", "internal/mail/beadmail\tTestPurgeReadMessageWisps_DeletesAgedReadWisps", "internal/mail/beadmail\tTestPurgeReadMessageWisps_ListErrorSurfaced", "internal/mail/beadmail\tTestPurgeReadMessageWisps_LiveRecheckFailuresCountAgainstCap", "internal/mail/beadmail\tTestPurgeReadMessageWisps_NonPositiveLimitIsUncapped", "internal/mail/beadmail\tTestPurgeReadMessageWisps_QueriesOldestFirst", "internal/mail/beadmail\tTestPurgeReadMessageWisps_SkipsDoNotConsumeCap", "internal/mail/beadmail\tTestPurgeReadMessageWisps_SkipsMessageGoneAfterSnapshot", "internal/mail/beadmail\tTestPurgeReadMessageWisps_SkipsMessageUnreadAfterSnapshot", "internal/mail/beadmail\tTestPurgeReadMessageWisps_SurfacesLiveRecheckError"], "paths": ["cmd/gc/wisp_gc.go", "cmd/gc/wisp_gc_test.go", "internal/mail/beadmail/beadmail.go", "internal/mail/beadmail/beadmail_retention_test.go", "internal/mail/beadmail/handoff_archive_test.go"]}
Same-feature reviewed rework ga-5cyvo4nc repairs stale runGC test call sites and is linked to build ga-as7d5o1; its source735 commit is covered by the round2 review. All accepted ancestry IDs are recorded in source proof. No source edit or self-rebase.
City deploy-point hazard: before build, city.toml and resolved gc config show0 both verified GC_REAPER_SESSION_PURGE_AGE=876000h. Retained deploy-hazard-check.json proves the check. Read-only deploy-freshness report1 says installed gc is behind frozen main; no binary deployed, retention knobs enabled, bd upgrade or reaper override change performed. Related architecture ga-vujfwq adr_decisions/AF03/NFR/Risks/Rule read; this cap is W2, enablement W3 remains an operator decision.
Seeded-backlog end-to-end proof: The successful test captures the cap-hit log in memory; it does not print that log or per-tick counts. Raw RUN/PASS output is quoted separately. Source assertions prove seed5/cap2, drain2,2,1, oldest first, one cap line on the first tick, cap line absent on final tick.
unit raw output (SHA256 f53d8b41822ca18c642a403432402de1f5e20b511ec6386c3b97b8219c1789d5):
```text
=== RUN   TestWispGC_MailPurgeCapBoundsOneTickAndDrains
--- PASS: TestWispGC_MailPurgeCapBoundsOneTickAndDrains (0.00s)
```
integration-packages raw output (SHA256 87f01473360277d8beb9f23bfd1a4405d8b9b8c6c4027ae9a1bd3b549c4f530b):
```text
=== RUN   TestWispGC_MailPurgeCapBoundsOneTickAndDrains
--- PASS: TestWispGC_MailPurgeCapBoundsOneTickAndDrains (0.00s)
```
split-strict raw output (SHA256 ed0cb5a3ae7c4be5c681fbe030718d136377f0c00004b8dbbb4c8f5d31c32c22):
```text
=== RUN   TestWispGC_MailPurgeCapBoundsOneTickAndDrains
--- PASS: TestWispGC_MailPurgeCapBoundsOneTickAndDrains (0.00s)
```
Source-asserted cap message, captured in memory by the test and not printed in successful raw output:
```text
wisp gc: read message wisp purge stopped after 2 delete attempts (cap); remaining candidates drain on later ticks
```
Production cap 500 means 16,400 eligible read-message wisps drain in about 33 ticks of wisp_gc_interval when attempts succeed; errors also consume cap and can extend the drain. Existing retention selection/CreatedAt clock/opt-in gating are preserved, unread mail is not newly eligible, and no new retention knob is added.

## Related architecture: ga-vujfwq

Internal design record ga-vujfwq has no public GitHub issue URL. This is a summary for reviewers, not a public issue link: mail sweeps close and retain messages; purge remains separate, read-arm selection/clock/opt-in remain fixed; every delete arm caps attempted work including failures. This cap implements W2. City enablement, bd upgrades and reaper prune-override changes are W3/operator scope and are not performed by this PR. Full adr_decisions/AF03/NFR/risks/rule evidence is retained in related.json and related-architecture.txt in the gate archive.

## Full criterion 3

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-1gi3wl5r GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-gate-ga-1gi3wl5r-20261207.f7augjip/merge --base 3092f07e674aac477a2a8f17614f81bf8a6060cc --bead-json /var/tmp/gc-gate-ga-1gi3wl5r-20261207.f7augjip/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-1gi3wl5r.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-1gi3wl5r.c3/evidence
test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"FAIL": 0, "PASS": 163866, "SKIP": 624}
test_exec_bep: {"acceptance": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 25, "results": 25, "retried": 0, "window_ok": true}, "integration-full": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 17, "results": 17, "retried": 0, "window_ok": true}, "integration-latency": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 1, "results": 1, "retried": 0, "window_ok": true}, "integration-packages": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 87, "results": 87, "retried": 0, "window_ok": true}, "unit": {"cached_locally": 0, "cached_remotely": 0, "other_strategy": 0, "remote_executed": 434, "results": 434, "retried": 0, "window_ok": true}}
rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: null
admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 50.48385238647461, "waited_seconds": 0.001}
farm_test_seconds: 14762.985
delta_gate: {"applied": false, "base": "3092f07e674aac477a2a8f17614f81bf8a6060cc", "changed_label_count": 0, "changed_labels": [], "decision": "full", "delta": {}, "detail": "no PR record (pr.json)", "head": "7353678a32a16f41636136de3922caf927d11914", "merge": "10ab39acb118c4c0d1920fc31fb0b7839fbe7e96", "mode": "shadow", "phases": {}, "plan_sha256": "46aeeb693f40be4331244f35aef06ced353d4235bfe6b8ef9d7829f0325b6bb6", "prior": null, "reason": "not-gate-pr", "tests": {}}
split_strict: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1380.813, "ok": true, "owed": true, "reason": "the change touches cmd/gc/wisp_gc.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
owned_topup: []
latency_leg: {"attempts": [{"attempt": 1, "evidence_errors": [], "farm_test_seconds": 111.284, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=12.99 load5=25.55 load15=19.41 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=13 max_load1=31.01 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 19.95 25.47 19.71 35/1391 58497"], "window": {"max_load1": "31.01", "over_threshold": 0, "readings": 13, "threshold": 50}}], "attempts_allowed": 2, "complete": true, "main_leg": ["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"], "main_leg_verdicts": {"TestGcBdLatencyBudget": {}, "TestGcSeatHookLatencyBudget": {}}, "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS", "phase": "integration-latency", "rc": 0, "retired_farm_test_seconds": 0.0, "tests": ["TestGcBdLatencyBudget", "TestGcSeatHookLatencyBudget"], "verdict": "measured", "verdicts": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}}
Split-strict decision: {"decision": "required", "evidence_errors": [], "farm_test_seconds": 1380.813, "ok": true, "owed": true, "reason": "the change touches cmd/gc/wisp_gc.go", "result": "pass", "result_reason": "the workflow's Split-strict verdicts step exited 0", "shards": 30, "targets": ["//cmd/gc:gc_split_strict_test", "//internal/api:api_split_strict_test"]}
Strict projection raw target outcomes (separate from ordinary suite counts): {"cmd/gc": {"FAIL": 277, "PASS": 18352, "SKIP": 152}, "internal/api": {"FAIL": 105, "PASS": 2546, "SKIP": 3}}; new failing names=0. All raw FAIL names match the four unchanged known-failure/flaky baseline lists. The exact workflow verdict step reports ratchet PASS, tests PASS (0/30 shards with new failing tests), reports missing0. Raw list membership/blobs and complete names retained in strict-workflow-outcomes.json. The four diff-owned GC tests are PASS under strict projection; no owned FAIL is admitted.
Split-strict: computed plan and verdict above are authoritative; no unrequired lane execution is claimed.
Latency attempt 1: qualified measurement; {"attempt": 1, "evidence_errors": [], "farm_test_seconds": 111.284, "phase": ["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$", "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"], "probe": ["GATE_FARM_PROBE verdict=clear waited=0s load1=12.99 load5=25.55 load15=19.41 cpus=32 threshold=50 max_wait=600s", "GATE_FARM_PROBE window readings=13 max_load1=31.01 over_threshold=0 threshold=50"], "probe_verdict": "clear", "rc": 0, "results": {"TestGcBdLatencyBudget": {"PASS": 1}, "TestGcSeatHookLatencyBudget": {"PASS": 1}}, "test": ["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 19.95 25.47 19.71 35/1391 58497"], "window": {"max_load1": "31.01", "over_threshold": 0, "readings": 13, "threshold": 50}}
Raw artifact verification: {"verified_artifacts": 1188, "verified_bytes": 98446422}; all active and retired artifact SHA256 and URI sizes checked.
Process coverage: TestTutorial01 has literal PASS in the full integration-packages gc_test artifact; its unit-tier SKIP is distinct and covered by the source/base skip audit. Raw result lines and artifact hashes retained in tutorial-process-proof.json, satisfying the release-gate-conventions process coverage example.
heavy_mode: none (classifier verified before launch)
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-1gi3wl5r/gate-20261207.3tdis8ni/c3/evidence/remote/logs
canonical_run_retained: /var/tmp/gc-heavy-gate/runs/ga-1gi3wl5r.c3
evidence_archive: /home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-1gi3wl5r/gate-20261207.3tdis8ni
floor_topup: complete, 14 commands all0; exact commands/skips/raw logs in c3/evidence/remote/floor-topup.json and floor-logs. Remote admission disposition: {"outcome": "released", "released": true}
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 14.43
run_max_load: 15.4
run_mean_load: 14.97
run_readings: 7
floor_load: {"read_errors": 0, "run_max_load": 15.4, "run_mean_load": 14.97, "run_readings": 7, "run_start_load": 14.43, "threshold": 15, "wait_first_load": 14.43, "wait_max_load": 14.43, "wait_mean_load": 14.43, "wait_readings": 1, "wait_timed_out": 0, "waited_seconds": 0}
All five credited phases require fresh remote strategy, attempt1, no cached test result, valid start window and terminal verdict. Retired latency attempts, if any, are retained separately and receive no credit. No farm/local suite stitching. Native floor supplements the full suite after remote admission release. Raw manifests, log/XML hashes, BEP and every attempt remain archived.
Environment: Podman socket ping200 before C3, paired Ryuk-disabled/allow-unreaped opt-outs; runtime/image references are retained separately from ordinary suite evidence. PASS-THROUGH isolation disclosures and bd1.3.4 provenance retained; fresh views are not claimed scrubbed. Native TMPDIR is disk-backed and shared GOCACHE untouched.
Runtime evidence boundary: containerhost is the repository emulation for container session-provider tests on unprivileged RBE executors. Its process groups/image PATH/private-root model and fail-closed unsupported-command behavior are retained in runtime-harness-proof.txt. Ordinary suite PASS is not asserted as a real container-image smoke test; pinned image references/source evidence and the local Podman ping are recorded separately.

- `cmd/gc TestWispGCMailPurgeBatchCapDefault`: PASS, phases unit, integration-packages.
- `cmd/gc TestWispGC_MailPurgeCapBoundsOneTickAndDrains`: PASS, phases unit, integration-packages.
- `cmd/gc TestWispGC_MailPurgeCapCountsFailedDeleteAttempts`: PASS, phases unit, integration-packages.
- `cmd/gc TestWispGC_MailPurgeCapExactlyMetStaysQuiet`: PASS, phases unit, integration-packages.
- `internal/mail/beadmail TestArchiveInjectedAutoHandoffReclaimedByReadGatedTTLSweep`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_CapDrainsAcrossTicks`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_CapExactlyMetIsNotCapped`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_CapStopsAfterLimitOldestFirst`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_DeleteErrorSurfacedAndContinues`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_DeleteFailuresCountAgainstCap`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_DeletesAgedReadWisps`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_ListErrorSurfaced`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_LiveRecheckFailuresCountAgainstCap`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_NonPositiveLimitIsUncapped`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_QueriesOldestFirst`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_SkipsDoNotConsumeCap`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_SkipsMessageGoneAfterSnapshot`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_SkipsMessageUnreadAfterSnapshot`: PASS, phases unit.
- `internal/mail/beadmail TestPurgeReadMessageWisps_SurfacesLiveRecheckError`: PASS, phases unit.
diff_tests_executed: 19 owned tests PASS: all 19 unit plus 4 cmd/gc integration-packages; beadmail is not in integration_packages. Ordinary phase proofs=23; strict proofs=4. Strict membership is derived from actual computed target list; no absent package is falsely counted as skipped. Official reader confirms all 19 owned by name and ordinary full-suite counts. No Windows-only owned test.

- `cmd/gc TestWispGCMailPurgeBatchCapDefault`: split-strict PASS, raw hashed logs retained in owned-strict-proof.json.
- `cmd/gc TestWispGC_MailPurgeCapBoundsOneTickAndDrains`: split-strict PASS, raw hashed logs retained in owned-strict-proof.json.
- `cmd/gc TestWispGC_MailPurgeCapCountsFailedDeleteAttempts`: split-strict PASS, raw hashed logs retained in owned-strict-proof.json.
- `cmd/gc TestWispGC_MailPurgeCapExactlyMetStaysQuiet`: split-strict PASS, raw hashed logs retained in owned-strict-proof.json.

## Fast lanes and skips

policy_lane: PASS; pinned format, whole-tree remote nogo and actual shell guards through frozen gate-base.sh, separate fresh views. Exact argv/exits/timestamps in fast-results.json and policy.sh.
drift_lane: PASS; make bazel-sync then git diff --exit-code, zero drift. All three fast lanes completed before runtime setup and suite launch. No API/dashboard source change.
skip_inventory: c3/evidence/remote/skip-inventory.json and execution.json, with printed reasons and source-site ownership. skip_justification: 880 raw events/492 unique names/425 conservative sites, all unchanged, zero unresolved; 1188 raw artifact hashes/URI sizes verified.
Aggregate test counts follow the official reader: top-level result lines per job. The skip-site audit also includes nested and native-floor skip events, so its raw event count is a different metric. Split-strict is accounted by its computed obligation and verdict, separately from ordinary suite counts.
SHARED-HUNKS/HELPER-HUNKS: ["cmd/gc", "internal/mail/beadmail"]. One shared hunk in cmd/gc/wisp_gc_test.go and one in internal/mail/beadmail/beadmail_retention_test.go add cap/backlog helpers and fake List behavior. Conservative default/integration/acceptance import closures determine every required frozen-base comparison, including cmd/gc and any mail package importers. All 52 closure contexts succeeded; none unchecked. Full explain/site/import evidence retained.

- integration-packages //cmd/gc:gc_test: runtime0, compare0, 0-integration-packages-gc_test.base.log
  COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a03, head rbe-a10)
  COMPARE-SUMMARY head_skips=74 judged=74 pre-existing=74 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- integration-packages //internal/session:session_test: runtime0, compare0, 1-integration-packages-session_test.base.log
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- integration-packages //test/conversationlane:conversationlane_test: runtime0, compare0, 2-integration-packages-conversationlane_test.base.log
  COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- split-strict //cmd/gc:gc_split_strict_test: runtime0, compare0, 3-split-strict-gc_split_strict_test.base.log
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- split-strict //internal/api:api_split_strict_test: runtime0, compare0, 4-split-strict-api_split_strict_test.base.log
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //cmd/gc:gc_sim_exec_test: runtime0, compare0, 5-unit-gc_sim_exec_test.base.log
  COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //cmd/gc:gc_test: runtime0, compare0, 6-unit-gc_test.base.log
  COMPARE-SUMMARY head_skips=195 judged=195 pre-existing=195 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/api:api_test: runtime0, compare0, 7-unit-api_test.base.log
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/beads/splittest:splittest_test: runtime0, compare0, 8-unit-splittest_test.base.log
  COMPARE-SUMMARY head_skips=2 judged=2 pre-existing=2 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- unit //internal/session:session_test: runtime0, compare0, 9-unit-session_test.base.log
  COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- native-floor cmd/gc: runtime0, compare0, native-0.base.log
  COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
Frozen-base controls: 11 pairs, 519 examined skips all pre-existing; runtime/compare exit0 for every required pair. Raw and normalized logs/hashes and load receipts retained.
failure_attribution: none; no failed test was rerun or attributed
waiver_ref: none; Gas City has no waiver path

## Required CI accounting

ci_required_closure: actual ci_required_triggers.py /var/tmp/gc-gate-ga-1gi3wl5r-20261207.f7augjip/merge 3092f07e674aac477a2a8f17614f81bf8a6060cc 7353678a32a16f41636136de3922caf927d11914 fork; exit0 after suite; merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs. Full output ci-required-closure.txt; aggregators take no status.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Actual workflow Python command with pull_request/quad341 inputs, exit0, retained output. |
| changes | LOCAL-PASS | Actual closure/path-filter tool, exit0. |
| credential-provider-windows | NOT-TRIGGERED | Tool false path-filter row; dedicated reach helper0/no output. |
| pack-gate | NOT-TRIGGERED | Tool false path-filter row. |
| windows-lane | LOCAL-PASS | All four exact Windows/Darwin compile command groups, unchanged job/step env, exit0; script/steps/output retained. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Actual runner policy selects Windows; compile/vet are not native tests. |
windows_reach: [["internal/mail/beadmail/beadmail.go", "internal/mail/beadmail/beadmail_retention_test.go", "internal/mail/beadmail/handoff_archive_test.go"], ["internal/mail/beadmail/beadmail.go", "internal/mail/beadmail/beadmail_retention_test.go", "internal/mail/beadmail/handoff_archive_test.go"]]. Actual native allowlists plus explicit herdr package expanded under Windows amd64 CGO0, default/integration; closures0. Required Windows vet supplements: both PASS; exact commands/output retained.
Windows vet supplement exits: default tags = 0; integration tags = 0, proven by ordered set -e commands in windows-native-vet.sh and ci-windows-native-vet RESULT complete/failed0. GOOS=windows GOARCH=amd64 CGO_ENABLED=0; exact expanded package lists, commands and retained job output are archived. These are compile/vet results; native test execution remains deferred.
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
ci_lane_run: n/a (no CI-config change)
platform_lane_log: n/a (no Windows-only owned test)
ci-runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.74 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.74 wait_max_load=12.74 wait_mean_load=12.74 wait_readings=1 read_errors=0
ci-windows-compile: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.75 run_max_load=18.10 run_mean_load=16.61 run_readings=7 wait_first_load=12.75 wait_max_load=12.75 wait_mean_load=12.75 wait_readings=1 read_errors=0
ci-windows-native-vet: LOAD_GATE_SUMMARY threshold=15 waited_seconds=120 wait_timed_out=0 run_start_load=14.76 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=17.08 wait_max_load=17.08 wait_mean_load=16.03 wait_readings=5 read_errors=0
integration-packages //cmd/gc:gc_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=30 wait_timed_out=0 run_start_load=14.85 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=15.84 wait_max_load=15.84 wait_mean_load=15.34 wait_readings=2 read_errors=0
integration-packages //internal/session:session_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=34.29 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=16.32 wait_max_load=36.95 wait_mean_load=23.46 wait_readings=21 read_errors=0
integration-packages //test/conversationlane:conversationlane_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=601 wait_timed_out=1 run_start_load=15.70 run_max_load=14.89 run_mean_load=14.31 run_readings=3 wait_first_load=34.02 wait_max_load=38.31 wait_mean_load=28.84 wait_readings=21 read_errors=0
split-strict //cmd/gc:gc_split_strict_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=14.30 run_max_load=13.82 run_mean_load=13.13 run_readings=3 wait_first_load=14.30 wait_max_load=14.30 wait_mean_load=14.30 wait_readings=1 read_errors=0
split-strict //internal/api:api_split_strict_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.91 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=11.91 wait_max_load=11.91 wait_mean_load=11.91 wait_readings=1 read_errors=0
unit //cmd/gc:gc_sim_exec_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.55 run_max_load=11.15 run_mean_load=11.01 run_readings=2 wait_first_load=11.55 wait_max_load=11.55 wait_mean_load=11.55 wait_readings=1 read_errors=0
unit //cmd/gc:gc_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.76 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.76 wait_max_load=10.76 wait_mean_load=10.76 wait_readings=1 read_errors=0
unit //internal/api:api_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.60 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.60 wait_max_load=10.60 wait_mean_load=10.60 wait_readings=1 read_errors=0
unit //internal/beads/splittest:splittest_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.63 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.63 wait_max_load=10.63 wait_mean_load=10.63 wait_readings=1 read_errors=0
unit //internal/session:session_test: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.63 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.63 wait_max_load=10.63 wait_mean_load=10.63 wait_readings=1 read_errors=0
native-floor cmd/gc: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.55 run_max_load=12.37 run_mean_load=11.72 run_readings=2 wait_first_load=10.55 wait_max_load=10.55 wait_mean_load=10.55 wait_readings=1 read_errors=0

Publication: isolated deploy/ga-1gi3wl5r-gate at the exact reviewed source; add only this record with active hooks. Guard ancestry, reviewed SHA, record fit and safe push through gate-publish.sh. Verify own PR head before base-repo success clearance, then SHA-pinned peek-verified merge-request to mayor for MPR. Never push provenance branch, rebase, force-push or merge.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-1gi3wl5r.c3/evidence
