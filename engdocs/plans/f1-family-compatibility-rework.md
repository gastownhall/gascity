# F1 rework: resume after verified prerequisite landings

Current work: `ga-ddrr0428`, P1, programme `gm-cq7md9`. Original build:
`ga-4mql0tcd`. PM disposition: 2026-12-06. This replaces the waiting-state
plan at `2b61e9d56547145b10eda6150a3d5f50b7f7e5c2`; the architect's full
revision-2/revision-5 rulings and split-first amendment remain on the SAME bead.

## Both actual-main conditions are satisfied

| Prerequisite | Actual landing | PM verification |
|---|---|---|
| S1 family stamps, ga-0682wsbs | PR #9848, d09e65d22d846e05c072bef38846c8f8eb686807 | Reviewed/landed/main blobs identical; three named roots and all seven S1 table rows PASS on that main. Tracker CLOSED. |
| CI contract, ga-12r5saqd | PR #9850, edaf4e5f93fd68b927b0e257c4776cee25b42e8f | Gated/landed/main blobs identical; test identical to reviewed62df0b6ee07; full scripts and cipolicy targets PASS on actual main, exact73 controls PASS, old negative-control body unchanged, independent review47 named kills/three required plants read. Tracker CLOSED. |

The CI squash's parent is the S1 squash. Its only paths are the test and the
normal release record; it changes neither .github nor policy.go. C5c remains
uncredited and qualified to real-file logs, with the directory `.`
counterexample retained. No new PM mutation run or native Windows runtime
result is claimed by these landing checks.

Resume pin: `edaf4e5f93fd68b927b0e257c4776cee25b42e8f`, the freshly fetched
main used for verification. If main advances before authoring, record the
new pin and recheck the landed surfaces. Existing closed tracker edges stay
as verified history. Preserve prerequisite build outcomes and their branches.

This releases the source-landing wait for validator preparation. It grants
no new build round, pilot, scope increase or native-evidence waiver.

## Preserve the actual F1 work and re-pin its own delta

The published reviewed source remains
`builder/ga-4mql0tcd` at `69027c70c9da63c84c3998c0db5e4b6e4577ebca`,
with original RED `a2d6df201a1d0438306d22ccc0bfe74349a60a2e`.
Its historical delta is three files, +83/-16 = **99** lines.

Current local validator branch `fix/ga-ddrr0428-family-rework-tests` points
to `a0e199d61a584773eab538f2b5ce5caa665892b8`, on base
`7f7f3f5d98f16b224f9ee557112cb8e9d99a7530`. Historical RED
`bc6dffb57bedf81ecd0f53b2f660c433b6022801` used base
`78664828618519b13fc77120ed940fd0e22daf36`. PM compared all nine
F1-owned file blobs: identical. Both owned patches have stable patch-id
`d50ede6a0d7725106a9ed5a86d01881cb01d47d7`.

The nine-file historical test delta is +400/-22 = **422**, already including
the original 99. It is not a measurement against the new resume pin. The
large whole-tree difference between those RED commits is already-landed
baseline work; it is not extra F1 scope or a reason to discard the test head.

Validator must start from fresh main, recover/replay ONLY the F1-owned delta
including the original 99 and existing test/stub work, and merge it with the
landed prerequisites. Preserve their new code and tests; do not overwrite
main with whole old file snapshots. Preserve every published/RED ref and
record the resulting new branch/head/base. Stack no unlanded prerequisite,
reopen no original closed build and create no duplicate implementation bead.

Re-run RED on that fresh-base F1 branch before builder handoff. Record old/new
pins, per-file added/deleted counts and the complete own delta. Add the 99
once, not twice. A former 422-line measurement or old PASS is not fresh RED
or completed F1 acceptance.

## User outcomes and architect-owned mechanism

All four outcomes remain mandatory:

1. Empty-family plain Claude startup, resume and prime retain their original
   safe input behavior. Keep the original-input rows beside explicit-family
   twins; fixture-only family insertion cannot conceal a real caller gap.
2. Actual configured API named create, handle/provider create and Attach
   resume deliver the resolved family for wrappers and builtin-ancestor
   aliases. Preserve all eight create equality rows after S1, independent
   ProviderName/Command assertions and the real manager GC_PROVIDER value.
3. Explicit known non-Claude families beat a Claude executable. Known Claude
   wrappers/compound chains, simple versus compound prompt-file behavior,
   custom-root cases, Codex behavior and stale-marker clearing remain covered.
4. Valid Windows prompt-file paths with spaces, ASCII and typographic
   apostrophes survive the actual PowerShell launch context losslessly.

The settled architect mechanism remains: export/rename the existing
config.ProviderLaunchFamily resolver without changing its semantics; use it
in both API hint builders; use the pinned claudeSession decision table; and
append the Raw suffix with the existing platform-aware runtime.ShellQuote.
The portability decision is made on the pre-append wrapper. No new resolver,
metadata-driven family source, session-layer plumbing or hand-rolled quoter.

Three paths reach Start: named create, handle/provider create and Attach
resume. buildSessionResume has no production caller; retain its nested rows
as HELPER GUARD, never a fourth live caller, and perform no dead-code cleanup.

## Fixed envelope and exact file map

Mayor gcg-25031681/gcg-25231361 preserve **ten Go files maximum and 560 TOTAL
added+deleted lines**, including the original 99, every test, YAML, hash,
census and other support line. These are stop lines; no in-place increase.

| Go file | Authorized scope |
|---|---|
| internal/runtime/herdr/claude_text.go | claudeSession/withSystemPromptFile stubs to GREEN and the startup preparation edit. |
| internal/runtime/herdr/claude_text_test.go | Original-input, explicit-family, precedence and Raw matrix. |
| internal/runtime/herdr/provider.go | Preserve the original F1 call-site change; no further edit planned. |
| internal/runtime/herdr/rawlaunch_other_test.go | Real POSIX shell round trip. |
| internal/runtime/herdr/rawlaunch_windows_test.go | Real native Windows command-context round trip. |
| internal/config/launch_command.go | Existing resolver export/doc comment and its existing internal call sites. |
| internal/api/session_runtime.go | Resolved ProviderName in the two existing hint builders. |
| internal/api/worker_factory_test.go | Actual create/resume rows, helper labels and all eight create equalities; preserve S1's landed test. |
| scripts/cipolicy/policy.go | expectedCIExecutionHash and its brief approved-step comment ONLY. |
| scripts/ci_windows_native_evidence_test.go | Integrate REQUIRED exactly-one presence using the landed CI guard; preserve all existing guards/73 controls. |

Support remains the one approved .github/workflows/ci.yml named-test step
and mechanically regenerated test/test-resource-counts.toml changes. Do not
hand-edit census counts. No new Go file, package, interface, wire/config field,
module or extra production boundary; internal/session remains untouched.
Count any required support change before proceeding. Unexpected BUILD or
guidance-file needs return for a scoped decision rather than silently widening.

The independently landed S1/CI implementations are baseline. F1 does not
rebuild their guard/enumerator, re-copy their controls or edit S1 production.
Their ordinary landed support records are not F1-owned changes. Report the
actual F1 delta from its fresh pin with every owned hunk visible.

Preserve the existing report thresholds: RED above 520 reports to PM before
handoff; at 540 the owner reports the measured total and remaining edits.
Before exceeding 560, adding a file/boundary or cutting a required row, STOP
with a concrete proposal through PM to mayor. Additional scope goes through
the separately reviewed prerequisite route, not a cap increase or code golf.

## Complete validator RED before using build round 3

Resume the SAME bead as needs-tests. Preserve the architect's complete
decision table and every original/added row, with honest labels:

- TestClaudeSessionFollowsTheResolvedFamily: literal launchSpec table,
  including empty, Claude, registered other-kind and custom-root cases.
- TestClaudeSessionsNeverReceiveMultilinePastes: restore the three original
  no-family rows; keep explicit-family twins, Raw wrapper/chain, Codex and
  stale-marker cases, custom family and conflicting family/kind controls.
- TestClaudeSystemPromptFileSuffixSurvivesTheLaunchShell: all prescribed
  POSIX path rows and the Windows twin with exact argv and Start-level proof.
- Real API create and Attach-resume caller rows plus separately labelled
  buildSessionResume helper guards. All eight create rows retain equality
  and independent family/command expectations; no divergence canary or
  artificially stamped fixture after S1.

The Linux plain-path Raw expectation is RED. The space/apostrophe Raw row
is a measured Linux GUARD; the POSIX round trip is STUB-RED until its helper
is implemented. A pre-existing guard PASS is not a newly discovered RED.
Preserve row identity and report the actual RED/STUB-RED/GUARD table with
literal named FAIL/PASS lines; do not merge or drop rows.

The landed real-workflow CI assertion currently calls optional mode with
literal false. F1 must make the real-tree assertion REQUIRED/exactly-one
alongside its approved native step. Retain the complete C1–C8 enforcement,
global C2 placement, near-miss refusal, both-mode controls, unfiltered
allowlist/transitional/credential/header/artifact checks and full scripts/
cipolicy PASS. Do not rebuild or weaken the landed prerequisite to fit F1.
Its static tests are not native runtime evidence.

Only complete, remeasured, meaningful RED goes to the REGULAR builder on
this same bead. An incomplete guard or old RED does not spend the one grant.

## GREEN mutation evidence

On completed GREEN, apply each scratch mutation alone, record its own named
literal FAIL and restore byte-for-byte. Compile failure, existing RED or an
unrelated failure is not a kill. Preserve the architect's complete mappings:

| Mutation | Required distinction |
|---|---|
| M1 | Known non-Claude family must win over a Claude kind. |
| M1b | Registered other kind must win over a Claude family. |
| M2 | Removing family from resume hints fails live resume/helper rows while create stays green. |
| M3 | Removing family from create hints fails both create paths while resume stays green. |
| M4 | Restored shellquote.Join fails the Linux plain-path Raw expectation; it does not kill the special-path GUARD or POSIX round trip. |
| M4b | Naive apostrophe wrapping fails the prescribed ASCII-apostrophe Start/round-trip rows; preserve the unaffected controls. |
| M5-prime | Delete the WHOLE landed S1 stamp temporarily: the current handle/ancestor equality row fails, other F1 rows pass, then restore S1 exactly. S1's file stays outside F1's committed delta. |

The old add-stamp canary M5 is retired. Single-key stamp mutations belong to
S1; a green M5-prime equality row indicates an F1 fixture defect. The Windows
twins of M4/M4b remain UNVERIFIED-ON-LINUX; optional scratch native mutant
publication remains declined. That does not waive the mandatory native test.

## Native Windows and ordinary gates

D-W(a) still authorizes ONE step in the existing windows-lane-test job:
the exact anchored TestClaudeSystemPromptFileSuffixSurvivesTheLaunchShell
selector over ./internal/runtime/herdr, native existing toolchain/environment,
CGO_ENABLED=0, verbose count-one output appended to windows-native.log,
and preserved exit status. Keep the existing head-labelled header/artifact.
No list join, new job, trigger, permission, concurrency or required-check change.

Merge requires the OWN FINAL PR head's windows-lane-test-<head>-<attempt>
artifact. Its windows-native.log header must identify that head and cgo=0;
require the literal named top-level PASS plus every prescribed Windows path
row, no SKIP, and a green job. Keep all smart-quote/space/PowerShell-significant
and realistic backslash-path cases and independent expected argv. Missing
PowerShell fails. Compile-only, no-match, missing/old artifact or an earlier
head cannot satisfy it; a later push requires a new artifact. Quote the lines,
run/job, artifact and log hash in the final review/PR evidence.

Use Bazel with named verbose evidence for affected herdr/config/API targets,
full scripts/cipolicy, normal make check, BUILD sync and active hooks. API
rules include worker/session boundaries, dashboard/schema checks and owned
preview. Regenerate measured resource changes with the proper generator.
Do not broaden API wire or OpenAPI scope to deliver a hint field.

Complexity is ZERO GROWTH against the pinned base: green-base canonical
merge PASS, otherwise base/merge rows none worse and
COMPLEXITY_BASE_REF=<base> make complexity-diff with no new/regressed or
deleted-still-live function. Judge lines, not exit 0. Never edit the baseline;
add no branch to the herdr start function.

## Round, route and publication limits

Read-only round-cap status in this PM pass: cap2; ga-ddrr0428 build1/review1
and ga-4mql0tcd build2/review1; BOTH keys grants=build:1. Existing authority
gcg-24839169 permits exactly one additional REGULAR build round3 after RED.
No check/grant/reset was run by PM and no build was consumed here. Re-read
live caps at the actual builder handoff; if round3 fails review, return to
mayor to narrow/split/drop. No further round or refresh-only bypass.

Preserve regular gascity/builder only, pilot off for this rework regardless
of arm state. Retain historical closed-build labels. Before builder routing,
check the origin-following shim; if it would select a pilot lane, coordinate
an admission-preserving route with mayor. Do not relabel history or bypass.

F1 retains Fixes #9799, reporter credit to @jisequilla in the prescribed
backticked form, reproduction reference, and reporter-PR callback to mayor
before push. Disclose API Claude-family k8s pre-trust and LINUX_USERNAME
ownership effects and the batch-wrapper re-parse/custom-root residuals.
Prerequisite PRs referenced the issue only; their landing did not complete F1.

After this plan is committed/verified, route SAME ga-ddrr0428 needs-tests to
validator with --nudge, release the PM claim, and independently read route
and target-own claimability. Preserve the now-closed landing edges. No new
implementation child, original-build reopen, counter/outcome rewrite or
immediate builder sling. PM has written no implementation or F1 test/native
evidence. Validator owns fresh-base re-RED and complete own-delta accounting.
