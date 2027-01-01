---
title: Budget-held assignments and existing-session wake
description: Test-first packaging for the E3b-W follow-up after PR 10085 lands.
---

## Outcome and priority

An existing session whose only OPEN assigned work has a strictly-future
`gc.budget_deferred_until` should receive no assignment-derived wake,
keep-awake exemption, or continuation nudge. The assignment remains visible
for ownership and recovery. Eligible siblings, IN_PROGRESS ownership, and
independent wake reasons retain their existing behavior.

Priority is **P3**. The architect's read-only samples on 2026-12-19 at
02:45–02:49 UTC found no exposed assigned row in the inspected data. Future
deferrals were mirrored into `defer_until`; no wake/drain cadence was measured.
The samples covered five rig stores, with one additional failed read and HQ
uninspected. This is evidence of a latent contract gap in that sample, not a
claim about every store or future operation.

Raise priority through PM if an assigned OPEN row has a future budget stamp
without a future `defer_until`, and an actual wake-then-drain flap is observed
(architect RT2). This plan adds no recurring census or deployment-gate check.

## Authority and work packages

The technical authority is the `ARCHITECT DESIGN 2026-12-19T03:29:19Z` note on
`ga-922trvy7`, sections 1–12. Its source references are to proposed commit
`97294d2762b88c7fc741af38fc3404b223d69305`, not a landed implementation.
The downstream bead contains the complete Build scope, T1–T16 matrix,
negative controls, guardrails, and reopen triggers copied from that design.

| Record | Purpose | Route and priority |
|---|---|---|
| `ga-922trvy7` | Architecture and PM packaging record; authors this plan | PM; P3 |
| `ga-2scgkqan` | One test-first scope: existing-session wake, keep-awake, continuation, clocks, and owning documentation | `needs-tests` → validator → same bead to builder; P3 |
| `ga-1fr71a0p` | Passive actual-main landing witness for PR #10085 | Unassigned, unrouted `gate-tracker`; P3 |

There is one implementation scope and one eventual implementation PR. The
producer and probe gates must ship together, so separate implementation
children would introduce unsafe intermediate states. The validator hands the
same `ga-2scgkqan` to the builder; there is no parallel implementation copy.

The dependency is `ga-2scgkqan` **blocked by** `ga-1fr71a0p`, within the same
bead store. Both records retain `discovered-from:ga-922trvy7` provenance.
This dependency adds no prerequisite to PR #10085, its correction build
`ga-4dxton6r`, re-gate `ga-by7b45cp`, or existing post-merge observations.

## Landing gate

At packaging, [PR #10085](https://github.com/gastownhall/gascity/pull/10085)
is OPEN at the proposed source above. Its build, review, or deploy-gate
closure is insufficient evidence of landing.

Before tests or implementation are authored, the mayor/merge owner must
record these facts on `ga-1fr71a0p` and close it only when they hold:

1. The actual final PR is MERGED, with its URL, merge time, and merge commit.
2. The merge commit is reachable from freshly fetched `origin/main`; record
   the fetched main SHA.
3. The final landed clock and predicate source has been read. Re-resolve the
   architect's references by symbol. Changes to the reviewed clock plumbing
   require architect reconciliation under RT1 before downstream release.

The validator independently verifies the landing receipt before editing.
Work starts from the landed main tree. Neither the deployment branch nor a
provenance-only checkout is an implementation base. A readiness miss permits
diagnosis and an accurate receipt; it does not permit bypassing the landing
gate, clearing another work outcome, or retrying a refused admission.

## Build scope and acceptance

The architect selected two gate sites: the shared assigned-work readiness
producer (`markReadyAssigned`) for W1 wake and W3 continuation, and the live
probe (`sessionHasReadyAssignedWorkForTier`) for W2 keep-awake and its
diagnostics. The full mechanism and caller clocks are specified in design
sections 4–6; this plan adds no mechanism.

The production scope is five existing files under `cmd/gc/`:
`assigned_work_scope.go`, `build_desired_state.go`,
`session_reconciler.go`, `api_state_wake_refusal.go`, and
`reconcile_effect_fence.go`, plus the owning invariant text in
`internal/config/AGENTS.md`. Test edits and mechanical signature updates
follow design section 8.2. The design estimates 50–90 production and 300–450
test lines; these are estimates, not a new size cap.

Acceptance preserves A1–A9 and GW1–GW6 of the design:

- A future-stamped OPEN assignment remains in the snapshot, with work,
  store, and reference indexes aligned, while its store-qualified ready flag
  is absent. No assignment is released, deleted, or rewritten.
- Reuse `hookCandidateBudgetDeferred`: trimmed RFC3339, strictly after the
  supplied clock, fail-open for malformed/blank values. Equality and expiry
  retain readiness-based behavior. Preserve dispatch holds, dependencies,
  identity, IN_PROGRESS ownership, siblings, and independent wake reasons.
- W1 suppresses assignment-derived wake for an existing stopped session;
  W2 suppresses keeping a running session awake solely for held work. The
  drain-ack, idle-timeout, wake-refusal, and effect-fence callers agree with
  those verdicts at their injected clocks.
- W3 emits no candidate or nudge for held-only work and does not make the
  continuation snapshot partial.
- Hoist one instant per assigned collector pass across appenders, stores,
  and legs. Pin the legacy assigned cache to the pass clock; use that same
  instant in the molecule appender. The probe uses its caller's clock, with
  the specified zero-clock wall-clock fallback.
- W1 and W2 agree for every timestamp-corpus row. W2 read errors retain the
  existing fail-closed behavior. The claimed-work refresh preserves the
  producer's OPEN-row verdict.
- Ship producer, probe, clock plumbing, and owning-doc changes together in
  one PR. Preserve the existing E3b-N stamp term in
  `namedOpenWorkWakeReady`; the producer must not mask its direct-feed test.

One additional live Ready read per `(leg, assignee)` holding only
stamp-held molecule roots is the design's explicit bounded exception to
its no-new-read constraint. No public API or wire signature changes.

## Test and evidence matrix

Stamp-only fixtures with no future `defer_until` distinguish the new gate
from ordinary store readiness. Keep mirrored and past-deferral window
controls. Use fixed PAST clocks for clock-plumbing tests so a mistaken wall
clock fails indefinitely without a future skip guard. Reuse the existing
18-row `budgetStampCases()` corpus for table coverage.

| Design test | Required proof |
|---|---|
| T1 | Direct producer and clocked sibling agree with the claim predicate across the corpus; IN_PROGRESS and dispatch-hold controls |
| T2 | Real legacy collector and v2 gather preserve snapshots and store-qualified readiness, including same-ID cross-store rows and all appenders |
| T3 | Legacy pass drives the actual awake-set verdict at an injected past clock; held-only sleeps and eligible sibling wakes |
| T4 | v2 gather-to-decide chain and arm derivation when existing fixtures compose; otherwise use the design's explicit gather-boundary fallback and identify the existing arm-only control |
| T5 | Molecule appender uses the pass clock for ordinary deferral and budget readiness |
| T6 | Independent W2 probe, both issue/wisp tiers, complete corpus, sibling/hold/read-error controls |
| T7 | Actual reconciler callers c1/c2 drain-ack cancellation and c3 idle-timeout exemption use the injected clock |
| T8 | `wakeWillNotStart` or CLI dependency seam uses an injected clock; held-only idle latch, sibling, ownership, and error controls |
| T9 | Effect-pass `readWork` reaches the controller-signal live read; held-only yields Free, sibling/ownership does not |
| T10 | Continuation candidate and nudge decisions consume the real collector output; held-only is absent and not partial |
| T11 | Advancing clock is read exactly once; two leg-local copies agree and leave continuation complete |
| T12 | Real producer-to-awake verdict equals independent probe verdict and the expected corpus result |
| T13 | Far-past and far-future zero-clock pair distinguishes wall-clock fallback from epoch/never-held behavior |
| T14 | Existing dispatch-hold, E3/E3a/E3b-N, awake-set controls, plus a liveParkedWork early-return pin |
| T15 | Mirrored future-deferral consistency and absent/past-deferral exposure shapes |
| T16 | Claimed-work refresh preserves an OPEN row's absent ready flag beside a refreshed IN_PROGRESS claim |

Use the design's bounded direct-feed mutations: NC-P producer, NC-W probe,
NC-C clock hoist, NC-L legacy pin, NC-M molecule clock, NC-K individually
for callers c1–c5, and NC-Z zero-clock fallback. Record the failing named
assertions and output, restore the changes, and verify the tree unchanged.
Do not commit mutations or substitute an end-to-end check masked by the
other gate. The exact fixtures, existing test names, and mutation-to-test
mapping are in the downstream bead and design section 7.

Filtered Bazel runs require named PASS lines and no SKIP. A successful empty
filter is insufficient. Then run the complete `//cmd/gc:gc_test`,
`make check` (`bazel test //...` plus shell guards), and
`bazel test --config=integration //test:integration_packages`.
The repository's lifecycle verification requirement adds that integration
tier to the architect's narrower section 7.4 recommendation; the technical
scope is unchanged. Run `make bazel-sync` for added files or imports.

Complexity is zero growth against the pinned base, following the full
`complexity-zero-growth` rule. A red baseline does not justify feature
baseline edits: retain base/merge measurements and inspect diff lines for
new/regressed thresholds or still-living deleted functions.
`engdocs/complexity-baseline.json` is outside this feature's scope.

## Boundaries and reopen triggers

GW2's unchanged consumers remain unchanged: `ComputeAwakeSet`,
`parkableItem`, `liveParkedWork`, claimed-work refresh production code,
the drain-ack open arm, E3b-N's predicate, suspended-city retention, and the
work-ladder trigger lane. Update the producer/probe and their clocks;
preserve those consumers' existing flag-driven behavior.

Also excluded: control-dispatcher demand, nil-store shell filtering,
`gc.rebuild_deferred_until`, pack/deacon expiry cleanup, new roles,
CLI/wire/events, parked-source mutation, budget bypass, and runtime
deployment. Preserve the mayor-owned `be-r6jcc` stopgap and unmeasured
`ga-5uhb88zy` / `ga-63w0m5bt`; do not re-mint observations or count them as
met. Existing documentation boundaries change only as the architect's
section 5.5 specifies after implementation.

Return to the architect for RT1–RT8: changed landed clock plumbing; actual
exposure with an observed flap; a control-dispatcher exposure; new readiness
or stamp-blind-predicate callers; a Ready implementation dropping metadata;
tests depending on stamp-blind behavior; requested suspended-retention or
ladder-trigger behavior; or a refresh carry-over implicated in a stale
verdict/flap. The design records the current one-pass IN_PROGRESS-to-OPEN
refresh corner as an observation, not a contract to cement in a new test.

## PM publication and handoff

This plan is the PM artifact for `ga-922trvy7`. Commit it on its dedicated
documentation branch, verify the exact path is tracked and clean, publish
the branch, and verify its PR before closing the authoring bead. Route
`ga-2scgkqan` to the validator and report target visibility with the check's
time. While `ga-1fr71a0p` remains open, report it as routed and blocked,
without claiming active validation. The mayor/merge owner receives the
landing witness and its exact close conditions.
