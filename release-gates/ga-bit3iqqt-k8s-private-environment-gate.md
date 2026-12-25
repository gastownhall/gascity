# Kubernetes private environment release gate

**Verdict:** **PASS**

Bead: ga-bit3iqqt; build: ga-6uc2cnsb; review: ga-55w50wuq.
Recorded UTC: 2026-12-14T05:48:32.721986+00:00
Reviewed source: `d38557328c2e62b5f957fc720df84e02239890f6` (resolved commit; no rebase/carryover).
gate_base: 796fdf1c36c0a84f299ef50b06d942b5e7997902
gate_head: d38557328c2e62b5f957fc720df84e02239890f6
canonical_merge: fa1fcda2f9b52d6edbf5fd62036f86535d36e831
merge_tree: 08ef141f09a1a76c52a5a6b5a1064cfe0e1e960b
merge_state: clean (origin/main@796fdf1c36c0a84f299ef50b06d942b5e7997902)
gate_base_kind: current-tip
merge_validation: gastownhall/gascity merge queue and required CI at merge time; main may advance after this pinned gate.
deploy_mode: remote; base_branch: main; source branch in the bead is provenance only.
Evidence root: `/home/jaword/projects/gc-management/.gc/artifacts/ga-bit3iqqt-gate.9bpovk0a`. Relative evidence paths below are under this retained directory.

| # | Criterion | Verdict | Evidence |
|---|---|---|---|
| 1 | Reviewer PASS | PASS | Closed ga-55w50wuq records pass at the exact reviewed source; no reviewer-added commit or review carryover. |
| 2 | Acceptance | PASS | AC1–AC9 matrix below; independent full execution and accepted exact-source kind packet. |
| 3 | Tests and required lanes | PASS | Fresh complete remote chain, all32 package-bound owned rowsPASS; strict skip proof and required-job accounting below. |
| 4 | No unresolved HIGH | PASS | Review PASS; no unresolved HIGH. The documented optional decode-failure test-strength nit remains non-blocking. |
| 5 | Clean isolated publication | PASS | Canonical tree and isolated source checkout clean before receipt; the guarded publication checks final clean status and reviewed-source plus receipt-only ancestry before push. |
| 6 | Merge state/build | PASS | Clean pinned merge; fresh C6 build exit0,1531 targets,29029 actions,62.451s. Build cache permitted; tests below are uncached. |
| 7 | One theme | PASS | K8s private environment delivery and the required token-read contract;16 source paths, no independent feature or internal-document contamination. |

## Acceptance evidence

- AC1: Pod/env partition excludes argv-private credentials and token; buildPodEnvWithSecretEnv/podEnvIsPrivate, both package-bound token tests PASS
- AC2: prepareLaunchExecs runs hosted verifier then one-time stdin delivery before either launch gate; cleanup and error on failure; TestStartDeliversPrivateEnvOverStdinNeverArgv/TestStartFailsClosedWhenPrivateEnvCannotBeDelivered PASS
- AC3: Import after launch gates and before pre_start, staged file removed; permissions0700/0600; reserved loop-variable names refused; TestPrivateEnvLauncherSemantics/TestPrivateEnvIsReadBeforePreStartAndAfterTheGate PASS
- AC4: Conservative adapter keep table preserves startup paths/identity/Secret projections; explicitly defined incl empty shell entries win; TestPrivateEnvKeepsComputedPathsAndSecretReferences/TestBuildPodEnvRemapsVars PASS
- AC5: Token retained in tmux global across respawn; spec/session/global precedence and unknown-vs-failure D1 contract; all six identity tests and private global-token/respawn PASS; adoption residual ga-aqdbrcle remains separate
- AC6: RED/GREEN and mutation proof in review; independent fresh 32 package-bound owned rowsPASS, no owned SKIP
- AC7: ga-aj6ca6wc exact-source owned kind smoke PROVEN9/9 accepted mayor gcg-31580161; packet hashes independently reread. Raw tmux readbacks, no direct Go GetMeta drive, no GC_DOLT_PASSWORD sentinel, delivery-failure CLI acknowledgment0 backed supervisor error/Pod removal/no-agent ledger;0.5s polling backed ledger. Scope boundaries retained, no new run or waiver claimed.
- AC8: Fresh complexity zero-growth(ii) against frozen base, checks2/2,diff0,no threshold change,baseline untouched
- AC9: Closed reviewer ga-55w50wuq PASS at exactsource.

M3: with LINUX_USERNAME, pre_start runs inside the login shell as the dynamic user.
M4: already-defined values, including empty values from Pod/Secret/entrypoint, retain precedence.
D1: spec then session then global for capability token; session empty/removal shadows global; both confirmed absent returns empty,nil. Other failures stay unavailable. Adoption residual ga-aqdbrcle is not claimed fixed.
Refs #9522; this does not close it. History is not rewritten; the PR title uses a conventional fix(k8s) title.

## Criterion3 execution and integrity

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.tjhe0_bg --base 796fdf1c36c0a84f299ef50b06d942b5e7997902 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/ga-bit3iqqt-gate.9bpovk0a/c3-bead.json --owned /home/jaword/projects/gc-management/.gc/artifacts/ga-bit3iqqt-gate.9bpovk0a/c3-owned.txt --run-dir /home/jaword/projects/gc-management/.gc/artifacts/ga-bit3iqqt-gate.9bpovk0a/c3/evidence (official detached driver; GC_GATE_REMOTE_ENABLED=1,GC_GATE_DELTA=shadow)
test_exec_mode: remote-exec
test_cmd_scope: full-suite
test_counts: PASS=167491 FAIL=0 SKIP=627 (raw totals unchanged by the named BASE proof)
diff_tests_executed: all32 package-bound rows (31 distinct names) PASS; duplicate token test checked in both cmd/gc and k8s packages. by-name-reread.txt and audit-suite.py retain the independent checks.
test_log_dir: c3/evidence/remote/logs; native floor: c3/evidence/remote/floor-logs; never deleted.
test_exec_bep: c3/evidence/remote/{unit,acceptance,integration-packages,integration-full,integration-latency}.bep.json plus split-strict. 1244 raw per-job log/XML files rehashed in c3-preserved-manifest.json; floor logs retained separately.
BEP: unit451,acceptance25,integration-packages98,integration-full17,latency1,split-strict30 results; all remote,uncached,attempt1,inside their phase window. No retries/cache credit/local fallback.
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
heavy_mode: none (classify.txt). delta_gate: shadow,full,not-gate-pr; applied=false. No synthetic PR JSON.
split_strict: required by cmd/gc/BUILD.bazel; cmd/gc24 +api6 shards; workflow verdict pass,ok=true.
native_floor: all14 mandatory steps exit0,complete=true; actual native execution, separate from crosscompile evidence.
latency_leg: TestGcBdLatencyBudget and TestGcSeatHookLatencyBudget PASS. Farm probe clear:wait0,load1=10.89,load5=24.63,load15=19.37,cpus32,threshold50; window10readings,maxload1=31.45,over_threshold0.
K8s tagged allocation: authorized97-to98 action delta; uncached integration action19.252s (21.922s total), below30s; k8s-integration-action.json.
fast_lane: format,whole-tree make lint/nogo/policy,generated drift,complexity ran first in four separate fresh pinned-base views. AllPASS. make bazel-sync then git diff --exit-code:0 drift.
complexity_zero_growth: rule(ii); base checkexit2,merge checkexit2,no merge row worse; diff prints no threshold changes. Baseline untouched. complexity-{base,merge,diff}.txt and complexity-verified.json.
policy_commit_at_launch: 62efc2177267d81f10c94f309e14e10801baf6a8

Host load (remote execution uses its engine admission; host telemetry is not a claim of a clear host):
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=50.84 run_max_load=48.99 run_mean_load=17.15 run_readings=56 wait_first_load=50.84 wait_max_load=50.84 wait_mean_load=50.84 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/ga-bit3iqqt-gate.9bpovk0a/c3/telemetry/gate.w1-396120 sweeps=1696 gaps=0 source_errors=0 unsupported=6 bytes=5769847 overhead_cpu_ms=12087

Owned-test readback from this run:
```text
diff_tests_executed:
  TestControllerLeaseTokensNeverReachPod PASS (integration-packages-41c7b016473cba9da0bd.log, integration-packages-9326181a736eb30b71ca.log +2 more)
  TestPrivateEnvProducerMirrorsEveryDoltCredentialName PASS (integration-packages-56f04454dd9158a9ee8a.log, unit-1cc8c8ab55e59a9e03a9.log)
  TestMetaCapabilityEnvKey PASS (unit-12382fa48a81def0b895.log)
  TestBuildPodEnvRemapsVars PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestBuildPodKeepsArgvUnsafeEnvOutOfPodSpec PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestEmptyLinuxUsernamePreservesImageUserLaunch PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestExecdCommandsSeePrivateEnvOnlyWhereTheyNeedIt PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestGetMetaIdentityEmptyOnlyWhenBothEnvironmentsUnset PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestGetMetaIdentityFallsBackToTmuxGlobalEnvironment PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestGetMetaIdentitySessionRemovalMarkerIsNotLookedPast PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestGetMetaIdentitySessionValueShadowsGlobal PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestGetMetaIdentityTmuxFailuresStayUnavailable PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestGetMetaNonCapabilityKeysHaveNoGlobalFallback PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestHostedVerifierPrivateDeliveryFailsClosed PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestHostedVerifierReadsPrivateStdin PASS (integration-packages-41c7b016473cba9da0bd.log)
  TestLinuxUsernameAppearsOnlyAtDocumentedPodSites PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestLinuxUsernameStaysInPodSpecAndOutOfPrivatePayloads PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestPrivateEnvEmptySetPreservesStartup PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestPrivateEnvExecConsumersRoundTripAndLeaveNoFile PASS (integration-packages-41c7b016473cba9da0bd.log)
  TestPrivateEnvGlobalTokenAndRespawn PASS (integration-packages-41c7b016473cba9da0bd.log)
  TestPrivateEnvHostedVerifierAbsentWithoutIdentity PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestPrivateEnvIsReadBeforePreStartAndAfterTheGate PASS (integration-packages-41c7b016473cba9da0bd.log)
  TestPrivateEnvKeepsComputedPathsAndSecretReferences PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestPrivateEnvLauncherSemantics PASS (integration-packages-41c7b016473cba9da0bd.log)
  TestPrivateEnvPreservesCurrentRigGateOrder PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestPrivateEnvRejectsImportLoopVariableNames PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestPrivateEnvUnreadableSetupScriptRemainsBestEffort PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestPrivateExecInventoryRejectsUnclassifiedConsumers PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestPrivateTmuxDoubleSeparatesGlobalAndSession PASS (integration-packages-41c7b016473cba9da0bd.log)
  TestStartDeliversPrivateEnvOverStdinNeverArgv PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
  TestStartFailsClosedWhenPrivateEnvCannotBeDelivered PASS (integration-packages-41c7b016473cba9da0bd.log, unit-2251cceadd8aa1870022.log)
GATE_TEST_EVIDENCE_RESULT ok: 31 diff-owned tests verified by name

```
The repeated TestControllerLeaseTokensNeverReachPod name was independently checked against both cmd/gc and k8s package labels; audit-suite.py and by-name-reread.txt retain that package-bound check.
Fast-lane host load:
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=12.16 run_max_load=76.26 run_mean_load=42.13 run_readings=33 wait_first_load=12.16 wait_max_load=12.16 wait_mean_load=12.16 wait_readings=1 read_errors=0
Named BASE proof host load:
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=40.50 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=69.93 wait_max_load=120.82 wait_mean_load=62.01 wait_readings=62 read_errors=0 prewait_s=1801
LOAD_GATE_SUMMARY threshold=15 waited_seconds=1020 wait_timed_out=0 run_start_load=14.70 run_max_load=15.91 run_mean_load=15.91 run_readings=1 wait_first_load=59.35 wait_max_load=67.11 wait_mean_load=42.50 wait_readings=36 read_errors=0 prewait_s=1020
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.72 run_max_load=13.26 run_mean_load=12.50 run_readings=4 wait_first_load=11.72 wait_max_load=11.72 wait_mean_load=11.72 wait_readings=2 read_errors=0 prewait_s=0

## Non-owned skips

Every321 printed site is UNCHANGED, line_in_hunk=no,func_touched=no across144 files; direct per-file base...source diff is empty. skip-sites-proof.json,skip-file-hunks.json and complete diff-owned-explain.txt retain sites,ranges,hunks and raw reason references.
One interleaved dispatch reason omitted by the summary parser is read verbatim from raw log at call_budget_test.go:537: ga-vnycm2.27: interrupted abort-scope converges with different skip metadata. No raw output/inventory was edited.
Shared hunks: cmd/gc/private_env_chain_test.go; k8s/provider_test.go,secretenv_test.go,secretenv_integration_test.go; scripts/bazel_integration_packages_budget_test.go. No production HELPER-HUNKS. skip-scope-explanation.txt names every helper and why it cannot control the skip; fixtures have no init/TestMain/global mutation; budget bookkeeping is outside all SKIP binary imports.
Module go list -mod=readonly -test -deps graphs under unit,integration,native-beads tags cover all41 SKIP packages with no list error. Only cmd/gc and runtime reach shared-helper directories. skip-reach.json and raw skip-import-*.txt retained.
Required BASE measurement: exact 796fdf1c36c0a84f299ef50b06d942b5e7997902,owner method gcg-31766529,normal local-heavy cold admission/load15/floor45,fresh linux-sandbox. Unit cmd/gc195 fullnames,integration73,split195,native-floor36,runtime2. Original sharding/tags/env/0022umask retained; named filters only; no pin/ref/cap/timeout/strategy overlay,waiver or full-suite rerun.
Farm/local differences are judged under mayor gcg-31807489 and its generalized rule gcg-31822849 by a LOCAL HEAD run of exactly those names on the original canonical merge, with the identical local profile. Both pairings remain recorded: namespace PASS/PASS, setgid SKIP/same-local-reason, and systemd user-manager/linger preconditions where applicable. Official by-name readers prove each auxiliary PASS; official --compare-skips proves the local SKIPs. Originals remain unchanged; ONE leading SYN only is removed from comparison copies per gcg-31804417, with original/copy SHA256+argv manifests.
skip_base_proof: skip-paired-results/proof.json plus skip-base-results/proof.json; all per-profile raw logs/XML,BEP,official COMPARE rows and local/local pairing.json retained. These are named counterfactuals, not substituted full-suite evidence.
Per-profile resolution:
- unit: farm/local judged=195,same-reason=186,same-environment paired=9; resolved=true. Pair details retained under skip-paired-results/unit/.
- integration-packages: farm/local judged=73,same-reason=63,same-environment paired=10; resolved=true. Pair details retained under skip-paired-results/integration-packages/.
- split-strict: farm/local judged=195,same-reason=186,same-environment paired=9; resolved=true. Pair details retained under skip-paired-results/split-strict/.
- native-floor-cmd-gc: farm/local judged=36,same-reason=36,same-environment paired=0; resolved=true. Pair details retained under skip-paired-results/native-floor-cmd-gc/.
- unit-runtime: farm/local judged=2,same-reason=2,same-environment paired=0; resolved=true. Pair details retained under skip-paired-results/unit-runtime/.
COMPARE notes (machine-generated differences only, no manual message normalization):
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestEventsMirrorInheritsSetgidGroup (base gct36 and 174858002 and 2277479646, head gct37 and 1275715922 and 3444544803)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestEventsMirrorInheritsSetgidGroup (base gct36 and 1509242109 and 3594133362, head gct39 and 2811236626 and 1937107869)
COMPARE-NOTE a generated path name differs between the runs in 1 SKIP(s), read as the same reason because it is the only difference and the same file and line were printed (a generated name is the digits Go appends to a temp directory's name, the process id in the name of gascity's temp root gct<pid>-<digits>, a UUID right after a /work/ directory, which is how a Bazel remote worker names its work directory, or a Dolt commit id, which is 32 characters of 0-9 and a-v, one of them a letter from g to v, standing alone; the logs are not changed): TestEventsMirrorInheritsSetgidGroup (base gct35 and 1873473084 and 3370243546, head gct34 and 3185117916 and 3505300625)

## Required CI accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.tjhe0_bg 796fdf1c36c0a84f299ef50b06d942b5e7997902 d38557328c2e62b5f957fc720df84e02239890f6 fork; workflow blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status; the rest are rolled up through their needs.
ci_required_accounting:
- runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<runner-policy.out> python3 .github/workflows/scripts/runner_policy.py; exit=0; log=/home/jaword/projects/gc-management/.gc/artifacts/ga-bit3iqqt-gate.9bpovk0a/ci-required/runner-policy.log
- changes | LOCAL-PASS | ci_required_triggers.py (read-only path filter and dependency closure); exit=0; log=/home/jaword/projects/gc-management/.gc/artifacts/ga-bit3iqqt-gate.9bpovk0a/ci-required/closure.txt
- credential-provider-windows | NOT-TRIGGERED | credential-provider-windows | NON-LINUX | NOT-TRIGGERED if: needs.changes.outputs.credential_provider == 'true'
- pack-gate | NOT-TRIGGERED | pack-gate | linux | NOT-TRIGGERED if: needs.changes.outputs.packs == 'true'
- windows-lane | LOCAL-PASS | /home/jaword/projects/gc-management/.gc/artifacts/ga-bit3iqqt-gate.9bpovk0a/ci-windows-lane.sh; exit=0; log=/home/jaword/projects/gc-management/.gc/artifacts/ga-bit3iqqt-gate.9bpovk0a/ci-required/windows-lane-output.txt
- windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | /home/jaword/projects/gc-management/.gc/artifacts/ga-bit3iqqt-gate.9bpovk0a/ci-plan.json; exit=n/a; log=/home/jaword/projects/gc-management/.gc/artifacts/ga-bit3iqqt-gate.9bpovk0a/ci-plan.json
windows_reach: windows-lane-test own import closure: internal/runtime/envsecret.go,internal/runtime/REQUIREMENTS.md (ci-plan.json; credential-provider helper not reused).
deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
windows-lane LOCAL-PASS is compile-only: four exact job blocks,job-local Go1.27.4 matching setup-go. Fresh view; isolation wrapper reported PASS-THROUGH and retained GC_GATE_DELTA/GC_GATE_REMOTE_ENABLED; no native test execution is claimed.
No CI job/matrix/timeout/required-check list was changed; no 3c pre-PASS publication.
PASS authorizes PR-open only. Merge requires CI / required green at the PR head and native windows-lane-test success. MPR watches PR CI and holds on red; this receipt does not replace it.

## Publication

Own-team source only. Isolated deploy branch is mechanically derived from the bead and exact reviewed SHA; never the provenance builder branch. MPR exclusively merges. No waiver.
The source C3 output base was later confirmed absent by bazel-release --verbose after two timeout137 expunge attempts; no earlier timeout is called a successful release. Raw logs remain retained.
Publisher qualification and all remaining hook guards run before push; exact PR head is verified before clearance is posted to the base repo and before a peek-verified merge-request.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-bit3iqqt.c3/evidence
