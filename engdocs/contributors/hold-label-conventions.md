---
title: Hold and Blocked Label Conventions
description: The canonical hold/blocked label taxonomy for this project's own bd tracker — which label to use, when to use status or a dependency edge instead, and what happened to the old ad hoc labels.
---

## Why this exists

Before 2026-07-14 this repo's bd tracker had accumulated at least 8 overlapping
ad hoc "hold"-family labels with unclear, possibly inconsistent semantics
(`arch-hold`, `blocked`, `blocked-by-operator`, `blocked-on-external`,
`blocked-on-upstream`, `blocked-prereq`, `human-hold`/`human`, `on-hold`),
alongside the one label that already followed the sanctioned convention,
`hold:mayor`. `ga-tug8ry` audited and consolidated them down to two canonical
values; `ga-tug8ry.2` migrated every live bead onto the result. This page is
the durable reference so nobody reinvents another ad hoc hold label — if
you're about to pause a bead and reach for a new label name, stop and use one
of the two values below instead.

Full rationale and the live census this decision was based on:
`bd show ga-tug8ry.1` (the decision) and `bd show ga-tug8ry.2` (the
migration record, including before/after counts).

## Three orthogonal "not ready" mechanisms

A bead can be "not simply ready to work" for three structurally different
reasons. Pick the mechanism that matches *why* you're pausing it, not just
"it's blocked":

| Mechanism | How to set it | Meaning |
|---|---|---|
| Dependency edge | `bd dep add <a> <b>` | Bead A cannot start until bd-tracked bead B closes. Gates `bd ready`. Computed from real edges, not a manual claim. |
| Bead status | `bd update <id> --status blocked` | "I cannot currently proceed," with no further structure about why or who must act. |
| `hold:<value>` label | `bd set-state <id> hold=<value> --reason "..."` | "I am paused pending a specific actor or condition." Structured, audited (files an event bead), and names the *who*. |

These are orthogonal and combine freely — a bead can be `status=blocked`
**and** `hold:external` at the same time. Use a dependency edge when the
blocker is itself a bd bead; use `status=blocked` when nothing more specific
applies; use `hold:<value>` only when a specific actor or external condition
is the actual reason you're paused.

## Canonical `hold:<value>` values

Only two values are canonical. Don't introduce a third without a new
architecture decision — see `ga-tug8ry.1` for the reasoning that narrowed
the taxonomy to these two.

- **`hold:mayor`** — the required next actor is the mayor. Covers both
  mayor-initiated pauses and automation-escalated-to-mayor cases; both are
  the same operational state ("nothing proceeds until the mayor acts") and
  share one value rather than being split in two.
- **`hold:external`** — the required next actor or condition is outside this
  bd instance's control (an external repo's maintainers, an upstream PR
  merge, etc.). Established by `ga-h7hnpt`.

Set either with the sanctioned command — never with a plain `bd label add`:

```bash
bd set-state <id> hold=mayor --reason "why, and who/what unblocks it"
bd set-state <id> hold=external --reason "why, and who/what unblocks it"
```

`bd set-state` removes any existing label in the `hold:` dimension, adds the
new one, and files an audit event bead. It does **not** touch `status`,
`owner`, or `metadata` — update those separately (or add a dependency edge)
if they also need to change.

## Retired labels

These labels are legacy. If you see one on a live bead, treat it as drift
worth a bug report, not a pattern to follow.

| Legacy label | Replace with | Notes |
|---|---|---|
| `blocked-by-operator` | `hold:mayor` | "Operator" meant the human operator/mayor seat. |
| `blocked-on-upstream` | `hold:mayor` | Means "next step in our own merge pipeline," not an external repo — despite the name, this is not a `hold:external` synonym. |
| `human-hold` | `hold:mayor` | Named the "next actor is mayor" state as a bare label. Bare `human` is not a hold label — see the out-of-scope list. |
| `blocked-on-external` | `hold:external` | Direct predecessor of `hold:external`; carry forward any `blocker_scope`/`external_blocker`/`external_pr`/`pr`/`repo` metadata unchanged. |
| `blocked` | none — use native `status=blocked` | Redundant with the bead's own `Status` field; keeping both invites drift between them. |
| `arch-hold` | none — owned by the `maintainer-pr-review` pack | Not a generic bd hold; it's that pack's own gate, cleared via `gc maintainer-pr-review clear-hold`. It only looked like one of ours because it lacks the `mpr-` prefix its sibling `mpr-human-hold` carries. |
| `blocked-prereq` | none today; if it recurs, use a dependency edge (prerequisite is a bd bead) or `hold:external` with PR numbers recorded in metadata (prerequisite is bare GitHub PR numbers) | Historical: blocked on specific GitHub PRs merging first, with no corresponding bd bead. |
| `on-hold` | none — already superseded | Any bead needing this should already carry the canonical `hold:mayor`/`hold:external` in its place. |

**Explicitly out of scope — do not migrate these, they mean something
different:**

- `human` — answers "who executes this" (a human merge/PR action needed),
  not "what is this bead waiting on." It is not a hold state. Keep
  `human-hold` retired; that one named the hold.
- `mpr-human-hold` and other `mpr-*` labels — owned end-to-end by the
  `maintainer-pr-review` pack, with its own metadata namespace and its own
  clearing tool. Not a generic bd hold label.
- `build-blocker`, `ci-blocker`, `pre-push-blocker`, `push-blocking`,
  `test-blocker` — a different semantic axis ("pipeline stage X is red
  because of me"), not "I am waiting on decision-maker Y."
- `needs-mayor` / `needs-mayor-decision` — a routing/queue-placement label
  (parallel to `needs-architecture`, `needs-design`, `needs-pm`,
  `ready-to-build`), not a pause-state label. It may legitimately co-occur
  with `hold:mayor`.

## The `needs-decision` label: a serve exclusion, not a hold

`needs-decision` (and its `needs-decision:<question>` variant) is this city's
parking convention for a bead that waits on an answer from its next actor. A
worker cannot advance it, so `gc` excludes it wherever it decides what to
**do**: the claim and every work-query tier (crash recovery, assigned-ready,
routed pool demand, and their ephemeral/wisp probes), the pool-demand serve
rules the controller counts capacity with, the hook's serve filter,
continuation-group pre-assignment, wake readiness, the drain-ack claimability
classifier and the route-restore lanes. It is deliberately **not** a dispatch
hold: it is absent from `DispatchHoldLabels`, and the release paths that hand a
held claim back (drain-ack `keepsStarted`, the execution-stalled stop) stay
hold-only, because a decision-parked bead's asker keeps the claim and resumes
when the answer lands. The assignee-scoped existence tiers stay transparent to
it, so the asker remains visible to the pool and to crash recovery.

The definition lives in `internal/beadmeta/hold_labels.go`
(`DecisionLabel`, `ServeExcludeLabels`, `HasDecisionLabel`,
`HasServeExcludeLabel`). Like the holds, it is a check for the presence of a
label value, not a branch on a role. bd's `--exclude-label` matches exactly, so
the generated queries carry the bare `needs-decision`; the hook's serve filter
is the last word and also strips the `needs-decision:<question>` prefix, as it
does for a case-folded hold.

## This is a data convention, not SDK behavior

Nothing in this page requires or implies special-casing any role name in Go.
`hold:mayor` and `hold:external` are plain label values in this project's own
bd data, and *which* value to reach for is enforced by convention — this
document, PR review, and `bd set-state`'s dimension semantics — not by SDK
code.

Gas City's "ZERO hardcoded roles" invariant is unaffected. The dispatcher does
read these values, from the single shared definition in
`internal/beadmeta/hold_labels.go` (`DispatchHoldLabels`, and
`ServeExcludeLabels` for the decision label), so that a bead
parked on a hold is not handed to a worker as actionable work. That is a check
for the *presence of a label value*, not a branch on a role: no Go code knows
or cares who "mayor" is, and renaming the seat would not change a line of it.
Do not re-spell either literal at a call site — import the constants, so the
label set stays defined exactly once.

Two questions consume that list and they answer oppositely; `DispatchHoldLabels`
documents the split in full. In short: filter on holds when deciding what an
agent should **do** (route-scoped dispatch, and any path serving a bead as
work — `ga-5736js`, `gas-kg6`), never when deciding which sessions still need
to **exist** (pool demand and crash-recovery accounting stay hold-transparent,
or a parked bead's owner goes invisible).

Restoring a lost pool route is a **do** decision too. A pack that parks
finished work on a hold usually clears its `gc.routed_to` at the same time,
because the next actor is not the pool that worked it. The controller's
route-restore lanes (the detached-orphan sweep and `gc.run_target` route
recovery) leave a held or decision-parked bead's route empty. Once the park
lifts, the bead is recoverable again. These lanes know only the two canonical
hold values and the decision label (`needs-decision`, below). A pack that parks
with a label of its own should also set a bd status (`blocked` or `deferred`)
or a canonical hold, or the controller will treat the bead as detached and
restore its route.

The detached-orphan sweep recognises a detached bead by claim residue:
`gc.work_branch`, `gc.session_id` and `gc.session_name`. That residue is
provenance, not evidence. The claim path (`hookClaimIdentityPatch`) stamps
`gc.work_branch`, `gc.session_id` and, when its env is present,
`gc.session_name`; the controller (`stampRunSessionIdentity`) additionally
stamps `gc.session_name` on in-progress assigned work. `gc.work_branch` is
where the claimer was, not proof that anything was pushed, so the residue never
argues for restoring a route. The park vocabulary
the sweep honors is exactly this: a bd status other than `open`, a
canonical hold (`hold:mayor`, `hold:external`), or the decision label
(`needs-decision`). A park recorded only in a bead
note, or only in a label of a pack's own, is not honored, and the sweep will
restore the route. The status half has one known gap: the scan and a batched
re-read filter on the raw status, but a single-candidate re-read folds it into
`open`, so a canonical hold is the park that is always seen (`ga-o4ij4km`).
Every restore, in either lane, is logged with the bead, the route, the stamped
session it came from and the lane (`lane=delta` or
`lane=backstop`), so a route restored on a bead someone meant to park can be
traced to the residue that caused it.

## See also

- `bd show ga-tug8ry.1` — the architecture decision: full live census,
  per-label disposition rationale, and a label-flow diagram.
- `bd show ga-tug8ry.2` — the migration record: before/after counts and the
  beads intentionally skipped (bare `human` used for an unrelated reason).
- [Beads architecture](../architecture/beads.md) — the generic `Label` and
  `Store` mechanism this convention is built on.
