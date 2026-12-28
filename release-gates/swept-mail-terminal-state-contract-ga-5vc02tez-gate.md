**Verdict:** **PASS**

# Swept-mail terminal-state contract release gate

- Deploy bead: ga-5vc02tez; build: ga-84xgy3y; review: ga-d71dl5io; architecture: ga-vujfwq.
- Reviewed source: `d12d416e12a4423a153350831aac1630901f531a`; isolated deploy branch: `deploy/ga-5vc02tez-gate`.
- Gate base: `origin/main@edaf4e5f93fd68b927b0e257c4776cee25b42e8f`; tested merge: `a24c8a17ca774bc6482056f977055ed8585224ce`.
- deploy_mode: remote; push_remote: fork; base_branch: main.
- Criteria source: the deployed release-gate-criteria protocol and the repository TESTING.md/Makefile; docs/PROJECT_MANIFEST.md is absent in this repository.
- merge_state: clean (origin/main@edaf4e5f93fd; files: none).
- gate_base_kind: current-tip.
- merge_validation: the clean merge tree passed build/nogo and the full gate; MPR validates current mergeability and CI at merge time. This PASS authorizes PR-open only.
- Evidence root: `/var/tmp/gc-gate-ga-5vc02tez-20261206.epAQYS9R`. Prior failed attempts are retained separately and contribute no results here.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS — ga-d71dl5io records verdict pass for the exact reviewed source; no carryover or reviewer-added commit. |
| 2 | Acceptance criteria | PASS — AC1–AC5 verified below. |
| 3 | Tests and required jobs | PASS — full-suite, 163487 PASS / 0 FAIL / 624 SKIP; owned integration test PASS; six CI leaf accounts below. |
| 4 | No open HIGH findings | PASS — zero HIGH; two MINOR and two nits tracked separately in ga-9iltpcss. |
| 5 | Clean final branch | PASS — source and tested scratch clean; publication adds only this committed gate record and verifies a clean worktree before push. |
| 6 | Merge/build | PASS — clean pinned merge; Bazel build/nogo all 1526 targets, exit 0; c6-result.txt. |
| 7 | Single theme | PASS — two source commits, 11 files, +190/-58: swept-mail contract and one real-bd integration pin. No unrelated ancestry or internal agent configuration. |

## Acceptance evidence

- AC1: beadmail comments, config docs, CLI help and both engdocs describe swept mail as closed, retained and addressable. Reaper Step 3 on bd >=1.3.1 reclaims both classes; the opt-in read arm selects mail.read=true. Reading a swept-unread bead can make it eligible for that read arm.
- AC2: generated CLI/config/schema outputs match their source. make check-schema and git diff --exit-code docs/reference/ passed in a fresh view; generated-artifact and docsync targets passed in the full unit lane.
- AC3: life-of-a-bead.md states interval <= 0 || (ttl <= 0 && mailRetentionTTL <= 0); BdStore.Purge has no production caller.
- AC4: TestReaperStep3ReclaimsRetentionSweptMessageWisps creates old unread/read swept message wisps plus a recent unread wisp, invokes the real reaper, checks old messages gone and recent message retained. Its bd feature guard skips only where purge lacks --wisps-plane/--limit. It passed with the pinned real bd v1.3.4 and Dolt 2.6.0.
- AC5: no runtime behavior change: production Go edits are comments and CLI help. No new purge arm, mail knob, orphan-message handling or BdStore.Purge caller. make check coverage is the full unit make -k check phase plus the four shell guards in the fast lane.
- Reviewed nonblocking wording follow-ups: retired wisp-compact reference; orphan plain-task exception/dry-run detail; nudge flag GC wording; unread metadata false/absent wording. ga-9iltpcss owns these.

## Test evidence

- test_cmd: gate-criterion3.sh full remote plan: make -k check; acceptance; integration-packages; full integration excluding the separate latency list; latency; split-strict; native floor. Exact argv: c3/cmd.argv; phase arguments and commands: c3/evidence/execution.json and c3/evidence/remote/*.stdout.
- test_cmd_scope: full-suite; test_exec_mode: remote-exec; fallback_reason: none; waiver_ref: none; failure_attribution: none.
- test_counts: PASS=163487 FAIL=0 SKIP=624 (top-level result lines for the five primary phases plus native floor, summed per job; the split-strict compatibility lane is judged separately by its workflow ratchet).
- diff_tests_executed: TestReaperStep3ReclaimsRetentionSweptMessageWisps PASS (integration-packages-b51d44b27e6601511c78.log). No Windows-tagged owned tests.
- test_log_dir: /var/tmp/gc-gate-ga-5vc02tez-20261206.epAQYS9R/c3/evidence/remote/logs; logs retained. gate-test-evidence.py --logs <test_log_dir> --owned /var/tmp/gc-gate-ga-5vc02tez-20261206.epAQYS9R/diff-owned.txt verified the owned test by name; final-by-name.txt.
- ci_lane_run: n/a (no CI-config change); platform_lane_log: n/a (no Windows-tagged owned test).
- heavy_mode: none; coverage_check: n/a; delta_gate: shadow only, no narrowing.
- BEP: every result remote, first attempt, uncached, inside phase window, terminal; no local fallback or retries.

| Phase | Result records | Remote | Cached | Retried |
|---|---:|---:|---:|---:|
| unit | 433 | 433 | 0 | 0 |
| acceptance | 25 | 25 | 0 | 0 |
| integration-packages | 87 | 87 | 0 | 0 |
| integration-full | 17 | 17 | 0 | 0 |
| integration-latency | 1 | 1 | 0 | 0 |

- farm_test_seconds: 15281.663; admission: {"class":"remote","floor_gib":25.0,"free_gib":54.67046356201172,"waited_seconds":0.001,"cap":2}.
- rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}.
- split_strict: required, PASS, 30 shards across //cmd/gc:gc_split_strict_test and //internal/api:api_split_strict_test; ratchet and tests pass with zero new failures. Raw compatibility outcomes and baseline inventory are retained separately under c3/evidence/remote/split-strict.
- latency_leg: measured, clear probe, both budget tests PASS, one attempt; peak load1 49.41 at threshold 50; no budget test ran in the full-integration leg.
- owned_topup: none required; floor_topup: all 14 steps exit 0; beadstest, Darwin compile, runner self-tests and each environment-absence package covered. Remote admission released before native floor.
- skip_inventory: c3/evidence/remote/skip-inventory.json and execution.json retain names/reasons. Raw inventory: 514 other and 96 environment-absence events (subtests and repeated lane events included); these are not the top-level 624 count. Native floor reran environment-absence parents; remaining platform, infrastructure, mode and explicit fixture restrictions are outside the owned test and the comment/help-only production changes.
- skip_justification: shared test-file hunks only rewrite comments. The three skipped examples/gastown neighbors were independently run at the pinned base once per tag set (unit and integration), with the same reasons; mechanical comparisons below. The beadmail test-file change is a doc comment only; no behavior or skip predicate changes.
- skip_sites: maintenance_scripts_test.go:10352 and gastown_test.go:485,:4146 all read UNCHANGED, line_in_hunk=no, func_touched=no, shared_hunks_in_file=0 (skip-sites.txt). The package-level SHARED-HUNKS are maintenance_bd_integration_test.go +28,4 and +33,1 (header comments); beadmail_retention_test.go +745,6 is a doc comment in a different test binary. No helper body or skip condition changes.
- Skip reader correction: the first analysis service exited 3 because diff-owned-tests.py could not parse rules_go leading SYN bytes, although the base tests succeeded. That failed analysis and raw logs remain unchanged. Derived base views remove only one leading 0x16 per line, matching gate-test-evidence.py scan_lane_log; skip-normalization.json and skip-unit-normalization.json retain raw/derived SHA256s. Each source lane is compared separately so duplicate lane events cannot consume one base event twice. No source test was retried; no failure attribution or waiver was used.

```text
integration:
COMPARE pre-existing   TestTmuxKeybindingsAlternateScreenPassthrough  head=gastown_test.go:485  the base run SKIPs it for the same reason  reason="embedded gascity-packs does not yet include #{alternate_on} in WheelUpPane (gastownhall/g…"
COMPARE pre-existing   TestAttachedRigScopeShellToken/zsh  head=gastown_test.go:4146  the base run SKIPs it for the same reason  reason="zsh not installed"
COMPARE pre-existing   TestJsonlExportPushRetryDelayIsLocaleIndependent  head=maintenance_scripts_test.go:10352  the base run SKIPs it for the same reason  reason="awk does not emit a comma decimal under de_DE.UTF-8 (locale missing?): "1.50", <nil>"
COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

unit:
COMPARE pre-existing   TestJsonlExportPushRetryDelayIsLocaleIndependent  head=maintenance_scripts_test.go:10352  the base run SKIPs it for the same reason  reason="awk does not emit a comma decimal under de_DE.UTF-8 (locale missing?): "1.50", <nil>"
COMPARE pre-existing   TestTmuxKeybindingsAlternateScreenPassthrough  head=gastown_test.go:485  the base run SKIPs it for the same reason  reason="embedded gascity-packs does not yet include #{alternate_on} in WheelUpPane (gastownhall/g…"
COMPARE pre-existing   TestAttachedRigScopeShellToken/zsh  head=gastown_test.go:4146  the base run SKIPs it for the same reason  reason="zsh not installed"
COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
```

## Fast lane and load

- policy_lane: make lint (nogo), bazel test //:go_format_test, and make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary — PASS, exit 0; policy.log.
- drift_lane: make bazel-sync; git diff --exit-code — PASS, exit 0; drift.log. make check-schema; git diff --exit-code docs/reference/ — PASS, exit 0; schema.log.
- Each fast lane ran in a separate fresh view of the pinned merge, before the suite. FRESH_TREE_RECORD lines are retained in those logs; no lane modified the tested scratch. policy_attribution: none.
- fast lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.75 run_max_load=18.54 run_mean_load=15.34 run_readings=5 wait_first_load=12.75 wait_max_load=12.75 wait_mean_load=12.75 wait_readings=1 read_errors=0
- suite: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=21.16 run_max_load=31.48 run_mean_load=19.98 run_readings=70 wait_first_load=21.16 wait_max_load=21.16 wait_mean_load=21.16 wait_readings=1 read_errors=0
- pack-gate: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=65.44 run_max_load=122.30 run_mean_load=105.27 run_readings=9 wait_first_load=23.84 wait_max_load=65.44 wait_mean_load=34.60 wait_readings=61 read_errors=0
- windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=25.27 run_max_load=32.73 run_mean_load=29.08 run_readings=8 wait_first_load=119.33 wait_max_load=119.33 wait_mean_load=61.93 wait_readings=61 read_errors=0
- skip-base integration: LOAD_GATE_SUMMARY threshold=15 waited_seconds=900 wait_timed_out=0 run_start_load=14.73 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=32.44 wait_max_load=32.44 wait_mean_load=22.78 wait_readings=31 read_errors=0
- skip-base unit: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1 wait_timed_out=0 run_start_load=12.26 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=12.26 wait_max_load=12.26 wait_mean_load=12.26 wait_readings=1 read_errors=0
- floor_topup.load: {"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":18.7,"run_max_load":31.11,"run_mean_load":25.31,"run_readings":9,"wait_first_load":16.74,"wait_max_load":29.06,"wait_mean_load":23.08,"wait_readings":21,"read_errors":0}. Bounded ordinary wait timed out and proceeded; this is recorded telemetry, not a waiver.

## Required CI job accounting

- ci_required_closure: python3 $GC_CITY_ROOT/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ECb7BGBH edaf4e5f93fd68b927b0e257c4776cee25b42e8f d12d416e12a4423a153350831aac1630901f531a fork; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs need a status (ci-required-closure.txt).
- suite_mode: full (shared filter matches internal/config/config.go); runner expressions resolve to Linux or Windows Blacksmith as recorded by runner-policy.out.

| Job | Status | Command and evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<accounting/runner-policy.out> python3 .github/workflows/scripts/runner_policy.py; exit 0; runner-policy.out/log. |
| changes | LOCAL-PASS | ci_required_triggers.py invocation above, exit 0; ci-required-closure.txt. |
| pack-gate | LOCAL-PASS | scripts/update-bundled-gastown-pack --check; GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live; exact CI retry loops; exit 0; accounting/pack-gate-result.txt and pack-gate.sh. |
| windows-lane | LOCAL-PASS | CI GOOS=windows go build ./... and compile/link all tests; tools/nogo analyzers build/test compile; GOOS=darwin build and compile/link all tests; exact commands in accounting/windows-lane.sh; exit 0; windows-lane-result.txt. |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows job; windows_reach.sh exit 0, empty: none. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Independent Windows test-import closure reaches internal/config/config.go and internal/mail/beadmail/beadmail.go (comments only); windows-native-reach.json. Supplemental Windows unit/integration go vet of its exact package set passed in windows-lane.sh, exit 0 each; this is compile/vet evidence only. |

- windows_reach: credential-provider-windows=none; windows-lane-test=internal/config/config.go,internal/mail/beadmail/beadmail.go; both supplemental Windows vet commands exit 0.
- deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner).
- not_covered: none.
- host_gaps: none. Registry network precondition git ls-remote https://github.com/gastownhall/gascity-packs HEAD passed before the local job ran.
- Merge requires CI / required green on the PR head and both deferred jobs success (or path-filter skip). MPR owns CI monitoring and the merge.

## Evidence integrity

- Pack tooling revision: f9e5570ccc9ebd13f1e875aaa2e3fdd3273d5959.
- execution.json sha256: 7a41acbc8285fb90cfa8ad17479b6b728572f784081ace24db3092257848dc82.
- No result from the prior failed city-root attempt or held December 4 run is reused. The first fast launcher stopped before checks; corrected fast-2 ran every lane. No source test was retried in this gate.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-gate-ga-5vc02tez-20261206.epAQYS9R/publication/runs/ga-5vc02tez.c3/evidence
