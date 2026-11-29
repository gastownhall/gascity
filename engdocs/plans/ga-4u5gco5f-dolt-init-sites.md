# Use non-root Dolt accounts without changing gateway authentication

Scope C: ga-4u5gco5f, from design ga-1s0osmz7. Related issue: #9522.
Source baseline: `20dfdcfb68ef307b35eebd161492edb78b453975`.
Pinned bd: v1.3.4, source `7ef2fd05eb0`.

An authenticated Dolt deployment needs initialization to use its ledger
account. The prerequisite report confirmed that bd ignores an environment-only
user at init. It also found that an unconditional user flag would disable a
configured gateway credential command and perform an ordinary schema init in
the gateway's shared database. The architecture ruling resolves that conflict
with two required predicates and limits changes to the reached init sites.

## Product disposition

PM accepts ruling ga-4hkyblob and its defaults: an exact `root` gets no flag;
selector topologies remain unsupported for the proposed authenticated
deployment. The legacy runner remains excluded under decision 3. Username
visibility on bd's eligible child argv/telemetry remains accepted; passwords,
tokens and command values stay out of argv and diagnostics. The controller's
in-pod command contains variable names rather than credential values.

The amended condition is: emit the user flag exactly once only when the bd
child's `BEADS_DOLT_CREDENTIAL_COMMAND` is absent or empty, and its
`GC_DOLT_USER`, trimmed, is nonempty and not exactly `root`. A command is tested
without trimming. Neither condition authorizes clearing a command, selecting
another identity, retrying as root or probing a server.

## Work and dependencies

| Record | Scope | State and prerequisite |
|---|---|---|
| ga-44hg5mv4 | Image-pinned bd probe and current-source census | Completed report; source/runtime qualifications retained |
| ga-4hkyblob | Gateway coexistence ruling and test contract | Closed, ruling recorded; its existing blocks edge is satisfied |
| ga-5fo9szpf | Site e: in-pod init string and its tests | One test-first bead through validator then builder; may start now |
| ga-4u5gco5f | Remaining site c: both direct provider-script init functions | Existing record retained; actual-main .11 file prerequisite still fails |

All three scoped follow-ups carry same-store provenance back to C. The pod
scope has a nonblocking related link to the ruling. There is no blocking edge
from the pod scope to C or .11, and no second implementation bead behind its
test bead. This split follows the architect's distinct per-hunk prerequisites;
it does not duplicate the combined scope.

Site c stays on the existing C record. Its actual-main witness is
`cmd/gc/init_hosted_dolt_first_start_integration_test.go`; the exact cat-file
check exits 128 at the pinned source. Do not start its tests or implementation
on a provenance branch, route the script hunk now, treat a closed build as a
landing, or change a prerequisite outcome. After that file lands, re-read the
merged script and ruling before preparing C's remaining test-first package.

Site e overlaps .3 and private-env 4b. The .3 test symbol is absent at the pin,
but this is an overlap/rebase guard rather than an e start gate. Whichever
lands second rebases and verifies the actual imported environment names.
Sites a, b and d receive no hunk or new test. This plan adds no dependency to
S1-S4, other Dolt scopes, privacy 4b, P1 or Windows.

## Rollout and evidence limits

Before applying A's account convergence, the existing readiness requirements
remain: deployed C script and pod hunks; D's controller credential reference;
pod credentials with runtime names proven by F item 12; no credential command
in the direct deployment; every explicit or prefix-derived database created
and granted; schema rights; S2 without legacy-runner or selector routing; and
F items 1/12 passing on the owned cluster. These restate the ruling's seven
items and add no task or gate. Record the c/e split when assessing C's rollout
readiness; completing the pod child alone does not finish C.

Non-root DDL and the prefix-derived database are operator preconditions.
Rig roots on the unmerged .3 path remain UNPROVEN; the rebased census and F
retain ownership of their evidence. Runtime environment names remain F item
12. This plan neither proves those cases nor requests another probe.

## PM completion and return

Publish and verify this internal plan before recording the manual handoff.
Route the same pod bead to validator with its complete Build/criteria, then
check route and target claimability independently and send verified context.
Release C's PM claim to open/unassigned in the same final update, retaining
`needs-pm` and its PM route for the still-unfinished script prerequisite.
This is pending script intake, not a claim held merely to track the child.
Do not close C or label its repair shipped when only this planning slice ends.

The earlier prerequisite plan remains historical on its own branch. This
artifact and the ruling supersede its pre-trace scope. No implementation or
test file is written by PM. Plan checks and publication receipts are recorded
on C separately from future RED/GREEN and rollout evidence.

## Pod Build and acceptance criteria

The complete issued scope for ga-5fo9szpf follows, so this artifact can be read
without access to the bead store.

SITE E ONLY, split from scope C ga-4u5gco5f/design ga-1s0osmz7 after ruling ga-4hkyblob and report ga-44hg5mv4. This same bead is ONE test-first scope: validator authors tests then hands this SAME bead to builder. No second build bead. Root C retains the provider-script c hunk, still gated on actual-main .11; this pod hunk does not inherit that blanket gate.

PM approves architect defaults Q1(no flag for exact root) and Q2(selector topologies unsupported on authenticated Dolt). Build/criteria below implement the architect's ruling, not the original broader C census. Read C addenda1-3, ruling notes1-4 and the final report before work. Pin current main on entry. Basis today:20dfdcfb68ef307b35eebd161492edb78b453975; bd v1.3.4 at7ef2fd05eb0. A bd pin change reopens precedence; no fresh live probe is authorized by this scope.

Build:
Only site e: initBeadsInPod's controller-built init string in internal/runtime/k8s/provider.go (1120 on pinned main). Existing flow/metadata patch branch and all no-user/root/blank strings remain unchanged. The controller emits a variable-name-only guarded expansion only if cfg.Env GC_DOLT_USER, trimmed, is nonempty and not exactly root. In the actual pod shell, emit --server-user <that pod's GC_DOLT_USER> exactly once iff BOTH:
P1 BEADS_DOLT_CREDENTIAL_COMMAND is absent/empty, using bd's nonempty/untrimmed test; a whitespace-only command counts as configured.
P2 the pod's own GC_DOLT_USER, trimmed, is nonempty and not exactly root(case sensitive).
Eligibility is rechecked in the pod, not inferred solely from cfg.Env; the controller and imported private environment can differ. The controller text contains no user/password/command/token value. Preserve the site's own flag value; padded nonblank names are not a working-flow compatibility claim.

Never clear/rewrite/log a credential command to qualify, test raw GC_DOLT_CRED_CMD instead of the inherited BEADS name, retry as root, select another identity or probe a server. Preserve the child's environment and today's argv/metadata whenever a predicate fails. Password remains BEADS_DOLT_PASSWORD; no new mapping unless rebased source proves it absent from the init shell, then only the existing architect-authorized child-only mapping. Do not widen envArgvSafe or add any fallback, SDK export, config, flag, provider method, test seam, redaction framework, TLS or credential-file route.

No hunk or new test for a(initDefaultRigBdStore), b(BdStore.Init), c(provider script), d(provider-owned init), or f(legacy runner). Do not add --database at e or change endpoint/database selection. Existing ownership and split refusal stay. Apart from mechanical BUILD and the explicitly allowed test ledger/table edits, product changes are confined to this in-pod string.

Acceptance:
1. Characterize unchanged behavior first. Keep all existing T0 assertions untouched: TestBuildPodEnvRemapsVars, TestStartUsesPodBeadsRepairScript, TestStartWarnsWhenInitBeadsInPodFails, TestInitBeadsInPodBdInitSetsBEADSDIR. Exact controller text for absent, empty, whitespace-only or exact-root cfg.Env user equals today's byte for byte. Read ruling T0 for c/a/proxied/d controls; no assertion from that list may be loosened. A changed T0 assertion is a REOPEN.
2. Text-level named tests obtain the real controller-built command through existing package entry points/fakes. With a custom non-root user the text names the BEADS_DOLT_CREDENTIAL_COMMAND and user variables and contains no user/password/command/token sentinel. No production stub/seam/signature choice by validator. Existing substring checks alone are insufficient; pin the full unchanged text for unchanged rows.
3. ONE execution-level table-driven test executes that actual emitted text in /bin/sh -c, in t.TempDir with no metadata, explicit cmd.Env, a stub bd first on PATH and file readback, per T4 and existing pod_prompt_test.go/hostenv_credentials_test.go precedents. Assert argv(A) and environment equality flags(E) separately, never echo credentials. Cover custom-user/no-command(flag once); custom-user/command(no flag, command unchanged); no user(today's argv); and row5b(controller emitted expansion but pod user absent,empty,whitespace-only or root -> no flag, init proceeds). Include absent/empty command equivalence and the untrimmed command boundary. A fake may not independently recreate the decision being tested: execute the real emitted command.
4. Validator records genuine assertion RED on current main, then builder makes those SAME tests GREEN without relaxing them. Record exact owner/subcase names, commands and SHAs. Existing T0 and unrelated suites stay GREEN. A filter matching nothing is not evidence: owning Bazel target with --test_filter, --test_env=GO_TEST_WRAP_TESTV=1 and --test_output=all, then inspect actual named PASS/FAIL lines (grep -a, unanchored).
5. Temporary mutations M-a through M-f from ruling T2/T4/T6 are exercised and not committed: delete P1 -> row6 argv fails, env equality still passes; never emit -> row5 argv; remove nonempty P2 -> absent/blank text or row5b; remove root P2 -> root text or row5b; strip/rewrite command and emit -> row6 argv AND env equality (also7E if unconditional); expose a private value -> hygiene assertion. Distinguish failing assertion sets for M-a to M-e; two identical sets mean a clause remains untested. A present-but-wrong guard must be caught by the execution layer. Restore all mutations and record final GREEN.
6. Hygiene scans cover argv, emitted text, captured output and test logs. Password/token/command sentinels never occur. User may appear only on the bd child argv under the eligible custom-user case, never in controller-built text. Read back private environment through equality flags only. An explicit isolated environment prevents ambient credentials from affecting rows.
7. Prefer a governed existing subprocess helper. If none fits, the architect allows at most ONE new exec.Command source site for the T4 execution test; bank that exact addition through the resource-census update path and state it in the PR. No new os.Setenv/time.Sleep, process/listener/tmux resources, test target or blanket policy ceiling. t.Setenv is free. If bootstrapPolicy/TOML/generated table changes, follow TESTING.md's required staged-diff council and retain final-tree approvals; no self-exemption. Use the documented bazel run generator, verify checkout changes and bazel test the result; never regenerate through sandboxed bazel test or hand-merge counts. Preserve other Kubernetes suites/counts.
8. Source/ordering: e may proceed before .11 and S2. It overlaps .3 and private-env4b; whichever lands second rebases, re-reads initBeadsInPod/execWithPrivateEnv and validates the actual imported names. Recheck TestStagedBootstrapHasUsableLedgerInput on main for overlap evidence; absence is NOT a blanket start gate on e. Never implement on provenance branches. Runtime env-name proof remains F item12; rig roots on .3 remain UNPROVEN and the rebased census records reached init roots.
9. Scope does not prove arbitrary-server DDL or database availability. Accounts require schema rights, and every e prefix-derived database(hyphens->underscores) must be pre-created and granted before A's account convergence. List location/content remains A decision1; live proof remains F items1/12. No new --database, root fallback or live cluster/Dolt/Secret probe. A's seven-item rollout list remains on C/ruling; no A/B/D/E/F/S1-S4/Windows admission or blocker change.
10. Run make bazel-sync after new files/imports and commit mechanical output; use //internal/runtime/k8s:k8s_test, resourcecensus target if ledger changes, default-config nogo/full package and make check, active check-hooks and actual staged/commit/prepush gates. Run matching integration tier only if its behavior changes. No go test. PR says Refs #9522(not Closes), cites C and ruling/report, lists named proof, resource banking/council decisions and runtime limitations.
11. Complexity is zero growth against the pinned base. If base is green, canonical merge passes; otherwise retain measured base/merge output with no worse row and COMPLEXITY_BASE_REF=<gate-pinned-base> make complexity-diff showing no new/regressed/deleted-still-existing function. Outside a gate use merge-base with target. Judge measured lines, not exit0; never edit engdocs/complexity-baseline.json.
12. REOPEN to architect via C for a changed bd pin/precedence, missing imported user/password names, inability to keep values out of controller argv, a required new production surface, changed T0 assertions, need for other sites/database/selector support, or mutations whose clauses cannot be independently observed. Source/harness uncertainty is not permission to widen scope.

This is test-first authority for site e only. The validator hands this same bead to builder with frozen test commit and exact Build scope. Root C's script hunk remains unclaimed behind .11's actual-main file, not this child. Do not close or relabel root C as repaired, and never rewrite a prerequisite outcome to admit it. Admission/route/claimability/held receipts stay separate.
