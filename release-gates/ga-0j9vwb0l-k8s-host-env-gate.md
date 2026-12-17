# Kubernetes container environment release gate

**Verdict:** **PASS**

- Bead: ga-0j9vwb0l; build: ga-dwj6o3el; review: ga-4xt0x9cr; reviewed API test fix: ga-464bcux7.
- Evaluated: 2026-11-29T07:38:34.724980+00:00
- Reviewed source: `f486dfeb2d136ec10d267c0d93eec1f184f0aee4`.
- Pinned base: `origin/main@aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`.
- Validated merge: `96476de581c9a0279336ad482a7caae631388e55`; tree: `5aba29d4521c92a5b5d277fd0ad2d03e2f1a017e`.
- `merge_state: clean (origin/main@aa76ef5838d3)`; `gate_base_kind: current-tip`.
- `merge_validation: clean merge tested; MPR rechecks merge-time state and exact-head CI`.
- Preflight: reviewed source had no associated PR; no rebase or source substitution.
- Durable evidence: `/var/tmp/gc-gate-ga-0j9vwb0l-7fwlhb1r` and `/var/tmp/gc-heavy-gate/runs/ga-0j9vwb0l.c3/evidence`; logs retained.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | ga-4xt0x9cr closed pass at the exact reviewed source; round-1 API-test finding fixed and mutation-verified. |
| 2 | Acceptance | PASS | Contract-by-contract inspection and 19 owned package/test pairs below; live smoke was explicitly descoped to ga-cz964pc1 and is not claimed here. |
| 3 | Full suite, policy, drift and CI closure | PASS | Five fresh remote phases plus native floor; 159917 PASS, 0 FAIL, 618 SKIP events; owned tests all PASS, none SKIP; all six CI leaves accounted below. |
| 4 | No open high review findings | PASS | Review round 2 records no blocker/major security or style finding; advisory cleanup ga-dx3nmocv is separate. |
| 5 | Clean final branch | PASS | Merge scratch clean; final isolated deploy branch contains the unchanged reviewed source plus this record and is checked clean after committing it. |
| 6 | Build and recorded merge state | PASS | Pinned clean merge built with bazel build --config=remote-exec --noremote_local_fallback --keep_going //..., exit 0; nogo/lint passed; c6-result.txt. Scratch merge hooks disabled. |
| 7 | One feature theme | PASS | Three source commits implement/test Kubernetes host-context provenance and credential directory agreement; resource and generated-doc changes support that same theme. |

## Acceptance evidence

| Contract | Evidence |
|---|---|
| Drop inherited host process context by key | hostenv.go filters HOME/PATH/USER/LOGNAME/GC_HOME/GC_BIN, XDG_* and four credential-file pointers; sentinel and Windows-shaped-value tests PASS. |
| Explicit configuration wins | OperatorEnv values restored verbatim, including empty values and literal PATH; GC_SUPERVISOR_ENV alone conveys no configured origin. |
| Adapter pins and credentials | CLAUDE_CONFIG_DIR and GC_TMUX_SESSION stay pinned; copy destination and config pin use one helper for default user, LINUX_USERNAME, explicit HOME and missing HOME. |
| Worker/API provenance without churn | Existing OperatorEnv populated only on launch paths and cloned at worker boundary; fingerprint functions, controller producers and legacy hashing sites untouched; P0-P3 and all three additional API-start tests PASS. |
| Positive forwarding and Pod-spec configuration | Identity/fences, remapped city paths, managed services, telemetry, locale and secret projections retained; configured host context remains a Pod env entry. |
| Documentation and scope | K8s comment in config.go is the source for three regenerated reference artifacts; no new provider/config API; live smoke/Pod JSON scan remain outside this gate. Refs #9522 only. |
| Complexity | Base and merge complexity-check output identical (277 lines, both exit 2); pinned complexity-diff prints no threshold changes. Zero-growth rule (ii), no waiver; baseline untouched. |

## Test execution and policy

`test_cmd_scope: full-suite`; `test_exec_mode: remote-exec`; `heavy_mode: none`; `waiver_ref: none`; `failure_attribution: none`.

`test_cmd`: gate-detached-run.sh runs gate-criterion3.sh --repo <pinned-merge> --base aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 --bead-json bead.json --owned owned.tsv --run-dir /var/tmp/gc-heavy-gate/runs/ga-0j9vwb0l.c3/evidence; exact NUL-separated launch argv retained in the C3 run cmd.argv.

Every remote phase sets --nocache_test_results, --noremote_local_fallback and verbose Go test output. The BEP predicates below require remote strategy, first attempt and execution within the phase window; no cache-credited test is accepted.

| Phase | Fresh remote results | Cache/retry/other | Window |
|---|---:|---|---|
| unit | 427 | 0/0/0 | PASS |
| acceptance | 25 | 0/0/0 | PASS |
| integration-packages | 87 | 0/0/0 | PASS |
| integration-full | 15 | 0/0/0 | PASS |
| integration-latency | 1 | 0/0/0 | PASS |

- `test_counts: 159917 PASS, 0 FAIL, 618 SKIP` (canonical terminal-event aggregate; repeated phases are not distinct-test counts).
- `test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-0j9vwb0l.c3/evidence/remote/logs`; read using gate-test-evidence.py. Native floor logs: evidence/remote/floor-logs/.
- `farm_test_seconds: 15915.362`; `admission: {"cap": 2, "class": "remote", "floor_gib": 25.0, "free_gib": 40.91872787475586, "waited_seconds": 0.001}`.
- `rbe_state: {"cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT", "kill_switch_absent": true, "rc_marker_present": true, "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72", "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}`; `fallback_reason: none`.
- `owned_topup: none needed`; `floor_topup: 16/16 steps complete, exit 0`; local beadstest, Darwin compile, runner self-tests and environment-absence top-ups completed.
- `latency_leg`: complete, clear-probe attempt 1, both named latency tests PASS; no budget test verdict taken from a loaded whole-suite run.
- `delta_gate: shadow, decision=full, reason=not-gate-pr, applied=false`.
- `load_threshold: 15`; `load_waited_seconds: 601`; `load_wait_timed_out: 1`.
- `run_start_load: 17.88`; `run_max_load: 19.72`; `run_mean_load: 18.36`; `run_readings: 7` (native floor; bounded wait timeout is recorded, not a waiver).
- `wait_first_load: 17.37`; `wait_max_load: 23.09`; `wait_mean_load: 18.73`; `wait_readings: 21`.
- `policy_lane`: fresh-tree-run.sh -> gate-base.sh run -> run-pinned-lint.sh -> make lint, exit 0; format lane make fmt-check exit 0. All 14 changed Go files independently gofmt-clean.
- make check shell guards: check-release-dist-ignore, check-routed-test-rows, check-split-topology-rows and check-residency-boundary (including its self-test), exit 0 in a separate pinned fresh view; check-guards.log. The test leg is the fresh full unit phase above.
- `drift_lane`: make bazel-sync then git diff --exit-code, exit 0 in a separate fresh view; generated-doc/schema freshness targets passed in the unit phase.
- Pinned complexity-diff prints complexity: no threshold changes; full base/merge outputs retained in complexity-base.txt and complexity-merge.txt.
- API/dashboard: make dashboard-check, make dashboard-build-npm and drift checks exit 0; npm run preview served HTTP 200 with app root and module script; dashboard-result.txt and dashboard-preview.log.
- `ci_lane_run: n/a (no CI configuration change)`; hook configuration verified by make check-hooks; ordinary pre-commit hook runs for the gate-record commit.

## Diff-owned tests

`diff_tests_executed`: 19 directory/name pairs, 17 distinct names. Every parent and child result inspected in retained package-specific logs; 0 owned SKIP/FAIL. Full log mapping: owned-by-package-final.json.

| Package | Test | Result |
|---|---|---|
| cmd/gc | TestControllerPathFingerprintsUnchanged | PASS |
| cmd/gc | TestHostContextProducerSentinelAudit | PASS |
| cmd/gc | TestOperatorEnvEditStillDrifts | PASS |
| cmd/gc | TestWorkerAndAPIStartsCarryOperatorEnvToProviderStart | PASS |
| cmd/gc | TestWorkerAndAPIStartsWriteNoStartedHash | PASS |
| internal/api | TestAPIBuildSessionResumeCarriesOperatorEnv | PASS |
| internal/api | TestAPINamedSessionMaterializeCarriesOperatorEnvToProviderStart | PASS |
| internal/api | TestAPIResolveWorkerSessionRuntimeCarriesOperatorEnv | PASS |
| internal/api | TestWorkerAndAPIStartsCarryOperatorEnvToProviderStart | PASS |
| internal/api | TestWorkerAndAPIStartsWriteNoStartedHash | PASS |
| internal/runtime/k8s | TestBuildPodEnvDropsInheritedHostContext | PASS |
| internal/runtime/k8s | TestBuildPodEnvHonorsOperatorAuthoredHostContext | PASS |
| internal/runtime/k8s | TestCredCopyAndClaudeConfigDirShareOneValue | PASS |
| internal/runtime/k8s | TestExplicitWindowsEnvironmentIsStillConfiguration | PASS |
| internal/runtime/k8s | TestForwardedPodEnvPreservesConfiguredValues | PASS |
| internal/runtime/k8s | TestHostContextAdapterPinsRemainAuthoritative | PASS |
| internal/runtime/k8s | TestHostContextCredentialProjectionsRemainReadOnly | PASS |
| internal/runtime/k8s | TestHostContextSentinelChainAtK8sEdge | PASS |
| internal/runtime/k8s | TestOperatorAuthoredHostContextStaysAPodSpecEntry | PASS |

## Skip justification

Full inventories and source-site proofs are retained rather than embedded: evidence/execution.json, skip-proof/sites.txt and compare-*.txt, native-floor-skips.json, native-skip-proof/sites.txt and compare.txt. Touched-package skip sites are UNCHANGED with line_in_hunk=no, and same-command pinned-base comparisons find no new or changed reason. New test-file helpers are confined to the new tests; production forwarding changes do not alter the skipped tests or their skip predicates.

The remote inventory includes deliberate opt-ins, fixture store shapes, missing runner facilities and provider capability refusals. The native floor supplies environment-absence coverage where possible; its remaining skips include replay/coverage opt-ins, live herdr, unavailable fixture shapes/Postgres/br and interactive tmux binding context. None is diff-owned. The 72 native SKIP events include subtests; 14 additional top-level skips appear in the canonical aggregate. Exact reasons and base comparison output are retained, not counted as PASS.

SHARED-HUNKS answered: cmd/gc/hostenv_chain_test.go, cmd/gc/worker_operator_env_test.go, internal/api/session_operator_env_test.go and internal/runtime/k8s/hostenv_test.go are new test files whose helpers serve the newly owned tests. No existing skipped test calls those helpers; no shared TestMain/init was changed. Same-command base comparisons additionally verify the observed skip reasons.

## Required CI accounting

`ci_required_closure`: ci_required_triggers.py <merge> aa76ef5838d3edbe77dbfd2bc88f378b56f119e4 f486dfeb2d136ec10d267c0d93eec1f184f0aee4 fork; workflow blob `fa2c1f1b1466278b2eed8f4288d5a4f8eb3cc612`; **6 LEAF jobs need a status**. shared filter matches internal/config/config.go, forcing pack-gate and credential-provider-windows. closure-final.txt retains the complete tool output.

`ci_required_accounting` (all paths below relative to `/var/tmp/gc-heavy-gate/runs/ga-0j9vwb0l.ci-required`):

- changes | LOCAL-PASS | ci_required_triggers.py at pinned merge, exit 0; closure-final.txt
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/var/tmp/gc-heavy-gate/runs/ga-0j9vwb0l.ci-required/runner-policy.out python3 .github/workflows/scripts/runner_policy.py, exit 0; runner-policy.log and runner-policy.out
- windows-lane | LOCAL-PASS | bash /var/tmp/gc-gate-ga-0j9vwb0l-7fwlhb1r/windows-lane.sh (the exact four CI run steps), exit 0; windows-lane-result.txt (Windows/Darwin compilation only)
- credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | windows_reach.sh exit 0, no changed input in its Windows closure; credential-windows-reach.stdout/.stderr
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | GOOS=windows GOARCH=amd64 go list -mod=readonly -test -deps -json over .github/windows-lane/test.txt, exit 0; native-windows-reach.json: no changed input in its separate test closure
- pack-gate | LOCAL-PASS | bash /var/tmp/gc-heavy-gate/runs/ga-0j9vwb0l.ci-required/pack-gate.sh (exact CI run steps), exit 0; pack-gate-result.txt

`windows_reach: none` for credential-provider-windows and for the separately computed windows-lane-test closure; both computations exit 0. Cross-compilation is not Windows test execution.

- Pack registry probe: `timeout -k 1 30 git ls-remote https://github.com/gastownhall/gascity-packs.git HEAD`; exit 0; stderr verbatim: "".
- Pack registry probe: `curl --max-time 30 -fsS -o /dev/null https://raw.githubusercontent.com/gastownhall/gascity-packs/main/registry.toml`; exit 0; stderr verbatim: "".

`deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)`; `not_covered: none`.

PASS authorizes opening the PR. Merge requires CI / required green on the exact PR head and every deferred job successful (or skipped only by its own false path filter). Merge authority belongs to MPR; this gate performs no merge.

## Retained comparison summaries

- skip-proof/compare-0.txt: COMPARE-NOTE the remote worker's account differs between the runs in 1 SKIP(s), read as the same reason because the account is the only difference (an account is rbe-, a letter and two digits, standing alone; the logs are not changed): TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd (base rbe-a00, head rbe-a11)
- skip-proof/compare-0.txt: COMPARE-SUMMARY head_skips=68 judged=68 pre-existing=68 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- skip-proof/compare-1.txt: COMPARE-SUMMARY head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- skip-proof/compare-2.txt: COMPARE-SUMMARY head_skips=189 judged=189 pre-existing=189 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- skip-proof/compare-3.txt: COMPARE-SUMMARY head_skips=3 judged=3 pre-existing=3 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- skip-proof/compare-4.txt: COMPARE-SUMMARY head_skips=1 judged=1 pre-existing=1 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING
- native-skip-proof/compare.txt: COMPARE-SUMMARY head_skips=36 judged=36 pre-existing=36 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0  => ALL PRE-EXISTING

Other bounded-wait load telemetry is retained with each local command:

- windows-lane-result.txt: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=1800 wait_timed_out=1 run_start_load=18.85 run_max_load=24.07 run_mean_load=22.08 run_readings=4 wait_first_load=17.95 wait_max_load=59.43 wait_mean_load=27.66 wait_readings=61 read_errors=0`.
- dashboard-result.txt: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=210 wait_timed_out=0 run_start_load=14.62 run_max_load=18.66 run_mean_load=18.66 run_readings=1 wait_first_load=19.10 wait_max_load=19.10 wait_mean_load=16.80 wait_readings=8 read_errors=0`.
- pack-gate-result.txt: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=690 wait_timed_out=0 run_start_load=14.44 run_max_load=19.83 run_mean_load=16.71 run_readings=4 wait_first_load=20.65 wait_max_load=29.66 wait_mean_load=22.51 wait_readings=24 read_errors=0`.

## Native runtime precondition and comparison telemetry

```text
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```

- Native base comparison: `LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=17.55 run_max_load=19.08 run_mean_load=18.15 run_readings=3 wait_first_load=20.16 wait_max_load=30.72 wait_mean_load=23.51 wait_readings=21 read_errors=0`.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-0j9vwb0l.c3/evidence
