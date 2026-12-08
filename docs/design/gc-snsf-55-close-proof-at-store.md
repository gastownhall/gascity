# gc-snsf.55 — Enforce worker bead close proof at the owning store

Status: design, awaiting lane:ask review. Not deployed. No behaviour changed yet.

## Problem

Overnight 2026-12-07 22:18Z to 2026-12-08 03:42Z, six beads (gc-snsf.2, .3, .4,
.8, .12, .71) were closed while their linked PRs were still open/unmerged. The
front-end Pi worker guard
(`overlays/role-worker/.pi/extensions/worker-live-guard.js`, `checkBeadClose`)
only checks that a `pr_url` or `evidence_path` is *present*. It never checks that
the PR *merged*. The close verifier at the store accepted a present-but-unmerged
`pr_url`, so the guard is early feedback, not a permission boundary.

Mayor's directive (gc-snsf.55 notes, 09:52Z): close proof must be enforced at the
store — refuse the close while the linked PR is not merged.

## Where the rule lands

ADR-0009's work-record close gate already spans the two per-bead close doors and
delegates the contract to one package:

- CLI door: `cmd/gc/work_record_gate.go` → `evaluateWorkRecordCloseGate`
  (covers `bd close` and `bd update --status=closed`).
- HTTP door: `internal/api/work_record_close_gate.go` → `gateWorkRecordClose`
  (covers `POST /v0/bead/{id}/close` and a closed-status update).
- Shared contract: `internal/workrecord.ValidateOnClose` — owns which beads are
  covered (`Gated`), what a valid record is, whether enforcement is on
  (`EnforceEnabled`, `GC_WORK_RECORD_ENFORCE`).

`ValidateOnClose` currently checks only the typed `gc.work_outcome` plus, for
`shipped`, that `gc.work_commit` is reachable on `gc.work_branch`. It never looks
at `pr_url`. Both doors already inject the reachability predicate, so the PR-merged
clause belongs in the same package, injected the same way, so both doors ask one
question of one bead.

Bulk/native teardown (`beads.Store.CloseAll`) is deliberately NOT a door in
ADR-0009's sense — see the package comment in `internal/workrecord/gate.go` and
`humaHandleBeadDelete` for the rationale. This design keeps that boundary: the
PR-merged clause rides the same per-bead doors, it does not gate `CloseAll`.

## Proposed rule

Extend the gated close contract with a PR-merged clause:

- If a gated bead carries a `pr_url` metadata value and its outcome is `shipped`,
  the close requires that PR to be in a merged state.
- The check is injected (`prMerged func(prURL string) mergedState`) so it is
  unit-testable without network, mirroring how `commitReachable` is injected.
- Absent `pr_url` on a `shipped` bead is already caught by the existing
  commit-reachability clause; this clause only adds the "PR present but not
  merged" case, which is the overnight failure.

Enforcement continues to be governed by `GC_WORK_RECORD_ENFORCE`, so this ships
warn-only first and is turned on deliberately — matching how ADR-0009 itself
migrated.

## OPEN DECISION — must be settled by Storm before implementation

**What happens when the merged-state probe cannot be answered (GitHub
unreachable, `gh` unauthenticated, rate-limited, timeout)?**

ADR-0009's reachability clause fails closed: an unanswered git probe reads as
"not reachable", so under enforcement a close that could not be judged is refused.
Applying the same fail-closed direction to the PR probe means a GitHub outage or
an expired `gh` token blocks every gated `shipped` close city-wide until GitHub
answers. That is the fail-closed ideal, but it turns a provider outage into a
city-wide close freeze.

The options:

1. **Fail closed (mirror reachability).** Unanswered PR probe ⇒ refuse the
   close. Strongest guarantee, matches ADR-0009's existing direction, but freezes
   closes during a GitHub outage.
2. **Fail open on probe error, fail closed on a definitive "not merged".**
   Distinguish "GitHub said the PR is open" (refuse) from "GitHub could not be
   reached" (warn + allow). Never freezes on an outage, but a worker could close
   during an outage with an unmerged PR.
3. **Cache the last known merge state.** Refuse on a definitive "not merged";
   on probe error fall back to a cached answer with a bounded TTL; refuse if no
   cache. Most robust, most moving parts, needs a cache store.

Recommendation: option 1 for correctness, matching ADR-0009, but ONLY because
enforcement ships warn-only first — so the freeze risk is not live until someone
sets `GC_WORK_RECORD_ENFORCE`. When enforcement is switched on city-wide, revisit
whether option 2's outage carve-out is wanted. This is Storm's call, not an
implementation detail.

## Secondary decisions to confirm

- Does the clause apply to all four outcomes, or only `shipped`? (Proposed:
  only `shipped`; `no-op`/`blocked`/`abandoned` carry no ship artifact by design.)
- Does an `evidence_path` close (non-PR proof) need an equivalent strengthened
  check, or is a readable non-empty file still sufficient? (Overnight gc-snsf.12
  was closed with NO proof at all, which the presence check should already
  refuse — confirm the presence check itself is enforced at the store, not only
  in the front-end guard.)
- Authenticated worker identity: the store must judge the close against the
  caller's identity, so an operator service close keeps its intended semantics
  while a worker close is held to the proof rule. Confirm the actor the close is
  recorded under is the authenticated caller on both doors.

## Test matrix to satisfy the bead

- Worker close lacking proof leaves state unchanged (no merge, refused).
- Qualifying close (PR merged, or valid evidence) closes work.
- Store/probe failure fails closed under enforcement.
- Authorised operator service operations retain their intended semantics
  (operator close not frozen by the worker rule).
- Warn-only mode (default) logs but does not block — migration safety.

## Build/test status

Worktree `/home/storm/work/gascity-city/.gc/agents/dogs/gastown.dog-2/gc-snsf.55`
(branch `gc-snsf.55` from `origin/main` at `135ff964f`). `go build
./internal/workrecord/ ./cmd/gc/` passes. No source changed yet.