# Refresh-free Kubernetes credentials release gate

**Verdict:** **PASS**

- Deploy ga-cucg2ffw; build ga-61pa5gih.12; review ga-5fcqk370.
- Evaluated 2026-12-12T17:45:27.565907+00:00; mode remote; push remote fork; base main.
- Resolved reviewed source: 55f480c2998ad109de93a1a16f3eea7c386fb10d.
- Canonical merged test tree: 5db31d625720191f7fa5eb4ca4ba24bd813f5765; four team-authored commits; six implementation files, +770/-17.
- Evidence root: /home/jaword/projects/gc-management/.gc/artifacts/ga-cucg2ffw-gate.hA0a42rS. Original per-job logs, helper-input inventories, setup diagnostic and verified thin merge bundle retained.
- Release criteria: mandatory release-gate-criteria.md.tmpl; docs/PROJECT_MANIFEST.md is absent at this tree.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS present | PASS — closed review ga-5fcqk370 explicitly passes the exact resolved source; previous refresh-token and signal findings fixed. |
| 2 | Acceptance criteria met | PASS — current repair scope verified by nine owned tests, twelve real-script signal/cleanup rows, README/code review and zero-growth complexity. Live AC4 remains outside this gate. |
| 3 | Tests and required CI | PASS — 166735 PASS / 0 FAIL / 627 audited SKIP; 9/9 owned PASS, 591 fresh remote results, 14/14 native steps, all6 required CI leaves accounted below. |
| 4 | No unresolved HIGH finding | PASS — zero unresolved HIGH; only nonblocking Makefile comment wording remains. |
| 5 | Clean publication | PASS — canonical source tree clean; publisher verifies the isolated branch clean after committing this record. |
| 6 | Merge state and build/vet | PASS — clean merge built/vetted1531 targets,42 fresh remote actions plus allowed build cache. |
| 7 | Single feature theme | PASS — two credential writers, their regression tests and the credential lifecycle guide; no broker/runtime-v2 or pod-identity feature. |

merge_state: clean (origin/main@16499ebb1b265d7b15c14fc87af8e6320a718c7b)
merge_validation: canonical merge result built and vetted here; MPR validates the actual merge result at merge time.
gate_base_kind: current-tip
gate_base: 16499ebb1b265d7b15c14fc87af8e6320a718c7b
gate_head: 55f480c2998ad109de93a1a16f3eea7c386fb10d
canonical_merge: 5db31d625720191f7fa5eb4ca4ba24bd813f5765
city_regime_at_c3_start: 34bccf1aa434e4e1b106c5d01d0f80935fc7caee
C6 command: bazel build --config=remote-exec --noremote_local_fallback //...
C6 load: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc.

## Acceptance and scope

1. Both producers prepare a copy that recursively removes every refreshToken, including mcpOAuth entries, and preserves access/expiry/scope and optional config fields. Tests observe actual prepared kubectl input, argv and output; the negative control detects raw refresh material.
2. Read-only synthetic source files remain byte-identical; independent git Secret unchanged. Invalid/missing/unusable auth and failed preparation preserve the prior Secret. A matching but tainted access token is repaired; a clean matching Secret is unchanged.
3. The new nine tests exercise make, sync-creds and deploy paths with a recording kubectl and synthetic fixtures. All9 pass by name in the full suite; both k8s configurations have no FAIL/SKIP.
4. demo-fixed-result.txt: real Makefile/script against an owned blocking kubectl, three normal exits and INT/TERM/HUP across make/dash, make/Bash and sync/Bash, all12 PASS. Preparation is access-only, live temporary files are observed before interruption, and each row leaves zero residue and unchanged source bytes. No live cluster, host credentials, host token rotation or login mutation.
5. Initial manual probe timed out because the detached runner starts Python and shells with SIGINT ignored. signal-env-result.txt independently measures ignored(1) in parent, dash and Bash before product code. Only the owned probe restores normal SIGINT before child launch. Original scripts/traceback/logs remain retained; this is corrected setup, no repository-test attribution or waiver.
6. contrib/k8s/README-credentials.md describes exact-key filtering, expiry/renewal, copy-at-pod-start behaviour and the limits for previously copied tokens or missing local credentials. Current pod projection, identity and independent git handling are unchanged.
7. AC4 live authentication is descoped by the prior mayor ruling to ga-5pgzxvxm; its historical same-source smoke result is context, never claimed as re-run here. No live pod or expiry proof is manufactured.
8. Complexity form(ii): both check commands exit2 at the red base and merge; all294 check-output lines match exactly after excluding one fresh-view transport line from the295-line merge output. Pinned complexity-diff says no threshold changes; baseline file untouched. Raw base/merge outputs and complexity-comparison.json retained.
9. PR-body draft says Refs #9522 and has no closure claim. Public PR-body verification is part of publication.

Acceptance load (corrected valid run):
LOAD_GATE_SUMMARY threshold=15 waited_seconds=570 wait_timed_out=0 run_start_load=14.57 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=29.63 wait_max_load=29.63 wait_mean_load=20.20 wait_readings=20 read_errors=0

Initial invalid harness run load:
LOAD_GATE_SUMMARY threshold=15 waited_seconds=600 wait_timed_out=1 run_start_load=42.20 run_max_load=39.29 run_mean_load=37.80 run_readings=2 wait_first_load=84.81 wait_max_load=87.82 wait_mean_load=71.80 wait_readings=21 read_errors=0

## Fast lane and full suite

fast_lane: PASS before runtime setup or suite. Format, policy and drift each ran in its own fresh view and left the canonical tree unchanged.
format_lane: pinned golangci-lint2.14.0 resolved2.14.0/mismatch=false make fmt-check, then Bazel //:go_format_test; PASS.
policy_lane: four documented shell guards and full make lint NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback"; PASS through gate-base.sh.
drift_lane: make bazel-sync then git diff --exit-code; PASS (regeneration/drift step found in merged workflow).
known_red_precheck: proceed nothing-known-red; check-routed-test-rows actually green despite stale tracker ga-1ptv4jey.
heavy_mode: none (computed); split_strict: not-required/ok, no17 storage-path globs touched.
test_cmd_scope: full-suite
test_exec_mode: remote-exec
fallback_reason: none
failure_attribution: none
waiver_ref: none
ci_lane_run: n/a (no CI-config diff)
platform_lane_log: n/a (no Windows-only owned test)

test_cmd: env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-cucg2ffw GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.9KgBu3 --base 16499ebb1b265d7b15c14fc87af8e6320a718c7b --bead-json /home/jaword/projects/gc-management/.gc/artifacts/ga-cucg2ffw-gate.hA0a42rS/bead.json --owned /home/jaword/projects/gc-management/.gc/artifacts/ga-cucg2ffw-gate.hA0a42rS/owned.tsv --run-dir /home/jaword/projects/gc-management/.gc/artifacts/ga-cucg2ffw-gate.hA0a42rS/c3/evidence

The engine runs full unit make -k check, acceptance, integration packages, full integration minus the latency list, then the dedicated clear-probe latency phase. All phases force fresh tests and no local fallback; complete commands and predicates remain in execution.json.

| Phase | Results | Fresh remote | Cached remote/local / other strategy / retries | Window valid |
|---|---:|---:|---|---|
| unit | 451 | 451 | 0 / 0 / 0 / 0 | yes |
| acceptance | 25 | 25 | 0 / 0 / 0 / 0 | yes |
| integration-packages | 97 | 97 | 0 / 0 / 0 / 0 | yes |
| integration-full | 17 | 17 | 0 / 0 / 0 / 0 | yes |
| integration-latency | 1 | 1 | 0 / 0 / 0 / 0 | yes |

test_exec_bep: 591/591 fresh remote results, valid windows, attempt1, zero cached/mixed/other strategy.
rbe_state: worker image matches pinned base (sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72); configured executor/certificate and kill-switch checks pass.
admission: remote25GiB floor, cap2, admitted at59.80GiB after0.001s; remote slot released before native floor.
farm_test_seconds: 13746.637
latency_leg: both budget tests PASS on first clear-probe lane; no latency test ran in the main integration leg.
owned_topup: none required.
floor_topup: complete,14/14 exact native commands exit0, including environment-absence packages, beadstest, Darwin compile and runner self-tests.
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 12.8
run_max_load: 17.46
run_mean_load: 15.53
run_readings: 7
runtime: rootless Podman API5.8.9, ICU74 recorded/OK and pinned bd1.4.0 verified; isolation wrapper is configured PASS-THROUGH for gascity.
test_counts: 166735 PASS,0 FAIL,627 SKIP (top-level events summed per job, not unique tests).
test_log_dir: /home/jaword/projects/gc-management/.gc/artifacts/ga-cucg2ffw-gate.hA0a42rS/c3/evidence/remote/logs —605 retained logs; independent gate-test-evidence.py verification in kept-test-evidence.txt.
diff_tests_executed: TestK8sCredentialInspectionDetectsRefreshNegativeControl PASS, TestK8sCredentialPreparationFailurePreservesGoodSecret PASS, TestK8sCredentialProducersCreateAccessOnlySecretWhenAbsent PASS, TestK8sCredentialProducersExcludeEveryRefreshToken PASS, TestK8sCredentialProducersExcludeRefreshMaterial PASS, TestK8sCredentialProducersPreserveRefreshFreeShapes PASS, TestK8sCredentialProducersRejectInvalidInputWithoutReplacingSecret PASS, TestK8sCredentialSyncCleanMatchingTokenIsIdempotent PASS, TestK8sCredentialSyncRepairsTaintedMatchingAccessToken PASS.

## SKIP account

skip_inventory: 685 events including subtests,318 unchanged sites; full engine inventory in execution.json.
skip_justification: unchanged platform/provider, opt-in/live, environment and placeholder guards; compiled-helper reach proof below.

skip-audit-summary.txt covers685 events including subtests,318 unique sites, all318 UNCHANGED,0 unresolved/no-reason. Full names, reasons and sites are retained in skip-audit.json and skip-all-sites.txt. Reasons are unchanged platform/provider support, explicit opt-in/live guards, environment guards covered by native top-ups, and placeholders. No owned SKIP.

SHARED-HUNKS are the two added k8s test-helper files only; no init/TestMain or existing helper/body changed. The k8s test package itself has0 SKIP. Exact go list -test -deps input inventories over all41 skipped packages, under default/integration/acceptance tag sets, show no skipped test binary compiles either changed helper file. cmd/gc and internal/runtime import unchanged production k8s variants, whose GoFiles explicitly exclude the new test files. Every helper entry is therefore outside their compiled inputs; metadata/commands and variant lists remain in skip-helper-inputs*.

## Required CI accounting

ci_required_closure: ci_required_triggers.py <canonical-tree> 16499ebb1b265d7b15c14fc87af8e6320a718c7b 55f480c2998ad109de93a1a16f3eea7c386fb10d fork; merged workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293;6 LEAF jobs.
The shared filter MATCHes Makefile, suite_mode full; it forces credential_provider and packs true despite their direct filters not matching. Actual runner-policy selects Linux Blacksmith16vcpu for cross-compilation, Windows Blacksmith4vcpu/windows2025 for both native Windows jobs.

ci_required_accounting:

| Job | Account | Command/result/evidence under evidence root |
|---|---|---|
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<artifact>/runner-policy.outputs python3 .github/workflows/scripts/runner_policy.py; rc0; ci-runner-result.txt |
| changes | LOCAL-PASS | ci_required_triggers.py output: shared MATCH Makefile, suite_mode full; packs and credential-provider jobs TRIGGERED through shared filter; ci-required-closure.txt |
| credential-provider-windows | DEFERRED-TO-PR-CI reason=non-linux-runner | actual runner_windows=blacksmith-4vcpu-windows-2025; official windows_reach.sh exits0 with empty reach; credential-windows-reach.* |
| pack-gate | LOCAL-PASS | scripts/update-bundled-gastown-pack --check; GC_TEST_GASCITY_PACKS_REGISTRY=main make test-pack-registry-live, both workflow retry loops unchanged; rc0; ci-pack-result.txt |
| windows-lane | LOCAL-PASS | GOOS=windows go build ./...; GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./...; Windows analyzers build/test compile in tools/nogo; GOOS=darwin build/test compile for every package; all4 literal steps rc0; ci-windows-result.txt |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | native Windows/CGO0/default-tag job own98-directory closure, changed-input reach none; no Windows-only owned test; windows-native-reach.json |

Full literal run blocks, job/step env and tools/nogo working-directory mapping are retained in ci-job-metadata.json and the executed job scripts. Jobs ran one at a time, detached, isolated and load-gated, with a separate fresh view outermost.
windows_reach: credential-provider job empty/rc0 (official helper); native Windows job own98-directory Windows/CGO0/default-tag closure, empty reach. No Windows-only owned test.
deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)
not_covered: none
host_gaps: none (actual Git HEAD and raw registry GET probes passed; triggered pack job ran locally).
Gate PASS authorizes PR-open only. Both deferred jobs and CI / required must be green on the exact PR head; MPR watches CI and owns security/merge disposition.

Per-job load records:
ci-runner: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.77 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=11.77 wait_max_load=11.77 wait_mean_load=11.77 wait_readings=1 read_errors=0
ci-windows: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.75 run_max_load=17.20 run_mean_load=16.03 run_readings=7 wait_first_load=12.75 wait_max_load=12.75 wait_mean_load=12.75 wait_readings=1 read_errors=0
ci-pack: LOAD_GATE_SUMMARY threshold=15 waited_seconds=180 wait_timed_out=0 run_start_load=14.58 run_max_load=16.15 run_mean_load=14.80 run_readings=4 wait_first_load=18.72 wait_max_load=18.72 wait_mean_load=16.70 wait_readings=7 read_errors=0

## Publication

Isolated source target only; provenance builder branch is never pushed. Early ancestry scope passed for ga-cucg2ffw/ga-61pa5gih.12 with no stack or cascade; publisher rechecks freshness and safe target. Active hooks, reviewed ancestry, record size and clean final branch are verified at publication. The gate record is the only added source commit. No merge is performed by deployer.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-cucg2ffw.c3/evidence
