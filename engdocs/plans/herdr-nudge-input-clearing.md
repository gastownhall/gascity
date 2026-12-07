# Herdr nudge input clearing: scope disposition

Source: `ga-bxqzimxh`, mayor's P2 bug under `gm-cq7md9`.
Architecture: `gcg-26567681`, the complete ARCHITECT RULING (M1) on the source
bead, sections 1–8. Analysis base: `0e926b1f9203a5e223eebd73b639239b5c0d2e23`.
This is a proposal and decision record. No test, build or live action is released.

## Required outcome and evidence

A successful nudge should submit only its intended delivery payload, without a
pre-existing draft or recalled prompt. Preserve Claude-safe payload conversion,
empty-input delivery, `NudgeNow`, and existing blocked/error/fallback semantics.
The lab observed history recall; it did not observe a concatenated submission.
The supporting artifacts remain read-only. F5 addresses the wheel/environment
path; ordinary pending input is an independent case.

## Returned architecture and acceptance gap

Pinned herdr 0.9.5 has no server clear/replace verb according to the architect.
M1 uses the existing `pane send-keys` command to send a finite sequence of
Claude kill-key pairs before the unchanged `deliverNudge`. It adds a blocked
status gate, named error outcomes for read/clear failure, and one settle delay.
The full mechanism, order, test model and mutation obligations live in ruling
sections 1–4; this plan does not invent an implementation alternative.

M1 applies only when the sidecar marker is successfully read as Claude. Other
families, missing markers and marker-read failures retain current delivery.
The architect estimates roughly eight wrapped rows of clearing from a draft's
end with the recommended constant. This is derived, unmeasured reach.
A deeper draft can retain residue and the nudge can return success. Custom
bindings, burst handling, timing and the model-to-live comparison add residuals.
M1 therefore offers a bounded mitigation rather than the original full outcome.
PM has not accepted that narrowing or represented a model pass as a real fix.

## Concrete decision for mayor

Choose a disposition before authoring starts:

1. Authorize M1 explicitly as a Claude-marker-only, finite-reach mitigation,
   accepting the stated silent-residue and human-draft risks, with an amended
   product claim. Keep all original architecture error/order/guard obligations.
2. Retain the original successful-delivery outcome and authorize a separately
   bounded evidence/design step toward verified clearing (the architect's D5),
   including any explicitly granted live ANSI capture authority. Do not start
   M1 implementation under the original claim.
3. Defer implementation pending a supported server replacement operation,
   and authorize preparation/publication of the upstream request (D6) through
   a named owner. An internal draft is below; no upstream message was sent.

PM recommends retaining the successful-delivery outcome and resolving the
verification capability gap before calling this fixed. M1 can proceed as a
mitigation only after explicit acceptance of its narrower claim.

Dispositions D1–D6 are not six new work scopes:

| Ask | PM disposition pending mayor's main choice |
| --- | --- |
| D1: Claude-only | Requires explicit scope narrowing; unmarked/other-family panes remain exposed. |
| D2: possible human typing | Discarding a draft matches the bug's premise, but there is no attach probe; include this tradeoff in an M1 authorization. |
| D3: key spelling and burst check | Optional for build/review, separate explicit authority before any live check. A throwaway non-working pane check must not be described as full composer proof. No live action is authorized now. |
| D4: `ErrAgentBlocked` consumers | Separate pre-existing follow-up, outside this fix. Open-work title search found no exact match. Defer new fix filing until reproduction, priority and scope are approved; no `cmd/gc` change here. |
| D5: verified loop | Separate evidence/design scope if selected, with named owner and exact live boundary; no automatic expansion of M1. |
| D6: upstream request | Draft only until publication is authorized; no upstream implementation or external message here. |

## Conditional one-bead work package

If M1 is accepted, keep this same source as the ONE `needs-tests` scope that
passes from validator to builder. No duplicate implementation child. The
accepted narrowed outcome and its limits must be explicit in source notes,
review and PR description; the boundary test must expose residue beyond reach.

The architect's ruling sections 1–4 supply Build and tests: modeled submitted
messages and final composer state for prefilled, history/cursor, multiline,
empty, blocked, read/clear error, eligible agentless and `NudgeNow` cases;
Claude-safe pointer payload preserved; existing blocked-verdict and registry
fallback guards unchanged; all eight named mutation classes killed after GREEN.
A fake model validates that model, not live key spelling, pacing or empty input.

Files stay under `internal/runtime/herdr/`, plus generated BUILD changes when
needed. No startup rewrite, new exported API/sentinel/config/wire, shared runtime
or `internal/session`, `cmd/gc` consumer fix, settings changes or extra diagnostics.
Choose the fake's Windows twin or a justified platform tag as ruling section 3
requires. Compile/type-check evidence is labeled compile-only, never native PASS.
Agent tests use Bazel; the ruling grants no exception to repository test rules.

Pin the actual authoring base. Require named Bazel PASS, existing guards, normal
hooks and required checks, and zero complexity growth against the pinned base
under the standing rule. Never change `engdocs/complexity-baseline.json`.
The original `deliverNudge` stays byte-identical under M1. No new function budget
or analyzer result is scored by this proposal.

No live herdr command, server, working agent, account/shared-home mutation,
lab reopening, main-city runtime switch, F1/F5/F6/F7 expansion or D7 cutover
is authorized. Any later D3/D5 authority must specify its owner and boundaries.

## Upstream request draft (D6, unpublished)

Please provide a server-supported prompt replacement operation that discards
pending composer input and submits only the intended text as one operation,
preserves the blocked-agent refusal, and reports failure when replacement cannot
be established. The upstream owner chooses the API shape (`agent prompt --clear`
or `--replace` were suggested). An attached-client probe is a separate option
for detecting human interaction. Finite blind key sweeps cannot establish the
original outcome for arbitrary draft length or customized composer bindings.

## Record and next action

Same-store mayor decision `ga-amiwzt3t` blocks the source while these product choices are
unresolved. Keep it open, PM-routed and unassigned; do not route tests/build yet.
On disposition, re-read the source and exact base, update the accepted criteria,
and perform the authorized same-bead handoff through normal admission/rounds.
The returned architecture workflow is open at 0/7. Preserve its recorded
output and use the normal live-workflow handoff rules for any later phase;
PM does not execute or close another role's steps to simulate completion.
This is recorded lifecycle state, not a second product approval condition.
