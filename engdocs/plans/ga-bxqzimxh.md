# M1: bounded pending-input sweep for Claude nudges

Source and the ONE implementation scope: `ga-bxqzimxh` (bug).
Authority: mayor `gcg-26577921`, CLOSED decision `ga-amiwzt3t`, option A.
Technical spec: complete ARCHITECT RULING M1, sections 1–4, on the source bead.
Planning base: `b0b7519e97b6b1822ee1e06c8958d82cf757e7c7`. The validator/builder pins its own fresh main.
This approved plan supersedes the proposal at `578d37133c7d`.

## Approved claim

> Before typing a nudge into a Claude pane, herdr delivery sends a fixed kill-key
> sweep that clears up to about eight wrapped rows of pending input. It does not
> check that the input is empty: a longer draft can stay and be submitted with
> the nudge.

Call this a mitigation. The amended claim and all three accepted tradeoffs
below are mandatory in the source notes, fresh review and PR description:

1. A draft deeper than the sweep's reach can retain residue while the nudge
   returns success. About eight wrapped rows from its end is derived, unmeasured
   reach; the boundary test must expose residue beyond it.
2. A human's half-typed draft in a Claude pane is discarded. There is no attach
   probe or skip-when-attached rule.
3. A fake model proves the model, not live key spelling, pacing or an empty
   composer. No live proof is claimed.

The lab observed history recall, not a concatenated submission. F5 addresses
that wheel/environment path; ordinary pending drafts motivate this mitigation.
No current main-city exposure is inferred from that old lab report.

## Build: architect M1 unchanged

Implement the single unexported Provider wrapper that the architect specified,
with `Provider.Nudge` changing only its final delivery call. `NudgeNow` remains
its delegate; Claude-safe payload conversion remains unchanged.

- A successfully read `GC_HERDR_AGENT_KIND=claude` marker selects the sweep.
  Other families, missing markers and marker-read errors retain current delivery
  with zero added herdr calls; the marker-error diagnostic follows the ruling.
- For a selected pane, one `getAgent` read precedes input. Blocked means zero
  keys and an error wrapping `ErrAgentBlocked`. Read error means zero keys and
  an error wrapping `ErrNudgeNotSent`. The ruling's other-status and not-found
  cases proceed; do not add a different idle-only gate or family seam.
- Send exactly **16** `ctrl+u`, `ctrl+k` pairs (32 tokens) in ONE existing
  `pane send-keys` call to the same pane ID, before delivery. A named constant
  carries 16; it is not an independently adjustable tuning scope.
- Pin the architect UV2 tokenizer bound: the one-byte control burst must satisfy
  `2 * pairs < 64` (at 16 pairs, 32 bytes). At 64 or more control bytes the
  Claude 2.1.334 tokenizer treats the chunk as one text run rather than kill keys.
  Add a constant pin and model the cliff; this does not authorize raising 16.
- A clear failure wraps `ErrNudgeNotSent` and sends no nudge/paste/Enter.
  Then reuse one `c.settleDelay` and call byte-identical `client.deliverNudge`.
  Its native/refusal/registry-based fallback and unrelated error behavior remain.
- The selected agentless arm is swept before the eligible paste+Enter fallback.
  Unselected panes retain today's path. The existing `ErrAgentBlocked` consumer
  gap in `cmd/gc` is outside this work.

No new exported API, sentinel, config field, wire/event field, input capability
or atomic-fencing guarantee. No startup delivery, other providers, global input
policy, `internal/session`, `cmd/gc`, settings or F1/F5/F6/F7 change.
Files remain under `internal/runtime/herdr/` plus generated BUILD changes only.
If required test support cannot fit the bound, return the concrete gap before
widening; D4 and unrelated helpers do not become implementation here.

## Acceptance and validator handoff

Use the ruling's subprocess-based fake composer: per-pane rows/cursor, paste at
cursor, modeled kill-key effects, submission log, and one ordered event log.
Assert submitted messages and final buffer state as well as call order/count;
calling an arbitrary key verb alone is insufficient. No in-process-only seam.

| Case | Required modeled evidence |
| --- | --- |
| T1 prefilled | Within reach, expected transformed nudge submitted; draft absent, box empty. |
| T2 history/cursor | End/start/middle matrix and three-row draft satisfy the modeled result. |
| T3 empty | Delivery retained; exactly one 32-token alternating-pair call before prompt. |
| T4 statuses | Blocked sends zero keys/prompt/run/Enter and preserves box with `ErrAgentBlocked`; idle/done/working/unknown/empty follow the approved gate. |
| T5 clear error | `ErrNudgeNotSent`, not `ErrAgentBlocked`; no prompt/run/Enter or submission. |
| T6 read error | `ErrNudgeNotSent`, zero keys. |
| T7 eligible agentless | Marked pane: sweep then run/Enter; unmarked: current behavior, no added sweep. |
| T8 entry points | Prefilled case through both `Nudge` and `NudgeNow`. |
| T9 multiline | Existing Claude-safe pointer payload submitted and file holds original text. |
| Boundary | Constant-linked documented reach clears; one row deeper retains residue with success. |
| Tokenizer | Pin `2 * pairs < 64`; a modeled burst of 64 or more control bytes is a text token, not kill keys. |

Validator records expected base-RED rows separately from already-green guards
and publishes tests on this SAME bead. The builder then makes them GREEN and
records actual named kills for all eight mutation classes, restoring each:
drop sweep; sweep before gate; ctrl+c replacement; sweep after paste; swallow
clear error; sweep without marker; reject nonblocked status; wrong key spelling.

Preserve existing blocked/verdict-forgery, registry-fallback and Claude-safe
payload guard bodies named in ruling U9. Use the fake's Windows twin or a
justified `!windows` tag as specified. Compile/type-check evidence is explicitly
compile-only, never a native PASS. Agent test runs remain Bazel-only.

Required evidence: named Bazel test PASS from the herdr target with verbose
logs, normal package/full checks, active hooks, and BUILD sync after new files.
Complexity is **zero growth against the exact pinned base** under the standing
rule, including its base-red comparison; never edit the complexity baseline.
`Provider.Nudge` and byte-identical `deliverNudge` retain the architecture's
budgets. New code follows the measured sketch's existing bound. No live or
mutation evidence exists at planning time.

## Explicitly unauthorized

D3–D6 are NOT authorized. No live herdr action, key check, ANSI capture, caller
fix activation or upstream ask. No lab reopening, working-agent/main-herdr
interaction, shared-home/settings change, runtime switch or D7 cutover.
A desired live check must return to mayor FIRST with exact commands, scoped to
herdr-lab and one throwaway pane; no current authority to run even that check.
Mayor's 01:07Z addendum makes D3's live key/atomicity check a PRECONDITION of
main-city herdr cutover, not of this build or review. Execution still needs
mayor's GO with exact commands, herdr-lab and one throwaway pane; this plan
grants none. UV1 atomicity and UV3 real key spelling remain unverified here.
This supersedes the earlier first-live-exercise-at-cutover wording; the
operator still owns the cutover.

## Dependency, routing and source lifecycle

The same-store scope decision `ga-amiwzt3t` is CLOSED; preserve the historical
edge. F5 is context, not a new implementation prerequisite. No unlanded stack or
separate validator/build successor is introduced.

This is one existing `needs-tests` scope. Validator relabels and hands the SAME
`ga-bxqzimxh` to builder. No implementation child, duplicate build or consolidated
ship scope is created. Normal review and deploy stage records retain the source
ID, amended claim and all three tradeoffs.

Mayor explicitly directs the SOURCE to remain OPEN until M1 MERGES. This
supersedes generic plan/build close-content instructions; close owned workflow
steps normally. After GREEN and verified review handoff, preserve the source as
an open, unassigned, unrouted `parent-record`, remove active intake labels and
clear route/claim stamps using the canonical parent-record recipe. Preserve the
review's actual commit/provenance; do not keep a worker claim to track landing.
The landing owner closes the source only after actual merge with the amended
claim. No built/pushed/reviewed record is a merge or live-proof claim.

Lifecycle correction: attached `ga-8jb2o814` is PM's `mol-plan-breakdown`, not an
architecture workflow as the earlier proposal misidentified it. Complete these
PM steps with captured step identity; do not replay architecture or close the
content source during handoff. The previous proposal remains historical.
