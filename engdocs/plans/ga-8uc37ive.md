# Accumulate sparse managed Dolt health failures and explain gap resets

Planning root: ga-8uc37ive. Architecture ruling: ga-4bj0oyzg.
Priority: P2. Planning date: 2026-12-30 UTC.

A listening managed Dolt server that fails SQL checks can remain hung when
failed checks arrive more than five minutes apart. The recovery change in
PR 10434 silently starts a fresh streak after a gap greater than
`max(dolt_unresponsive_restart_after, 5m)`, so these checks never accumulate
enough elapsed time to authorize recovery.

The architect approved a fixed one-hour floor for that gap, a diagnostic
when spacing resets a same-server streak, and a sentence documenting the
limit. The ruling records that this city currently checks frequently enough
to avoid the problem. The finding remains a separate follow-up; PR 10434
keeps its existing review, publication and release decisions.

## Work and base

| Bead | Scope | Intended owner |
|---|---|---|
| ga-a0og99qq | Injected-clock regressions, then the approved recovery and generated-doc changes | Validator, then the same bead to builder |

The child lives in the Gas City store with a `discovered-from` link to the
planning root. It carries Acceptance and Build notes together. There is no
blocking edge, separate implementation successor, additional architecture
task or rollup ship bead. The single-node implementation graph is acyclic;
test authoring precedes implementation through the same bead's label flow.

At planning, freshly fetched main was
`2e721f61996b6f30e00253e60bf3b8ee4a4d54da`. It lacks the prerequisite recovery
file. The approved stacking base is `origin/deploy/ga-3mxey8jo-gate`, pinned to
`5732aab85c9416506b2299219bf3dc92e5053db9`; the local ref and an independent
remote head read agreed. Validator and builder use their own branches and
preserve the predecessor's branch.

If PR 10434 lands before this work starts, verify the original ancestry or
the squash-equivalent load-bearing changes on freshly fetched actual main.
Record that main SHA and move this same child's base to main, removing
`base_ref`. The ruling authorizes stacking now; no main-landing witness or
new hold is required. An unavailable base or material prerequisite change
returns this same scope for rescoping rather than silently testing unrelated
main code.

## Acceptance

Use the existing recovery fixtures, injected time and synthetic identities.
Record assertion-level RED for T1 and the new diagnostic assertion in T4 on
the pinned prerequisite base before implementation. A compile error, skipped
test or empty filter does not establish RED.

| Case | Observation | Required result |
|---|---|---|
| T1 | Window 180s; failed SQL at t0 and t0+10m while the server listens | First check defers; second restarts exactly once, with one stop and one start |
| T2 | Window 180s; same identity; gap exactly 1h versus 1h1s | Exactly 1h continues and restarts; 1h1s resets, defers with elapsed 0 and performs no stop/start |
| T3 | Window 2h; same identity; gap 90m versus 2h1s | 90m continues and defers below the window; 2h1s resets without restarting |
| T4 | Gap resets in T2/T3 | Exactly one `action=history-diagnostic` journal entry per reset names both gap and limit, and the diagnostic reaches the existing stderr path |
| T4 negative | Continued streak or changed server identity | No gap-reset diagnostic |
| T5 | Existing identity, backwards-clock, cooldown, healthy-clear and listener cases | Existing expectations remain valid |

Replace the obsolete 390s stale-gap expectation in
`TestManagedDoltRecoveryState_InvalidHistoryNeverAuthorizesRestart` with
the new boundary. Preserve the other invalid-history protections. A healthy
check clears accumulated failures, and a replacement identified by a changed
PID, process start time or port never inherits the old streak.

## Build boundary

Implement the architect's recorded decision in
`cmd/gc/dolt_recover_unresponsive.go`: set
`managedDoltUnresponsiveStreakMinGap` to one hour and retain
`max(window, floor)`. Explain the cadence and stale-failure tradeoff in its
comment. Have `continueManagedDoltUnresponsiveStreak` return a diagnostic
containing the observed gap and limit when excessive spacing drops a streak
for the same identity. Keep its function comment consistent with that limit
and diagnostic, and use the existing reporting paths.

Update the `DoltUnresponsiveRestartAfter` comment in
`internal/config/config.go`: failed checks farther apart than the larger of
the window and one hour do not accumulate; checks that sparse never reach
the window. Regenerate `docs/reference/config.md` and
`docs/reference/schema/city-schema.{json,txt}` from the source. Follow the
owning configuration and documentation rules, including an owning
`AGENTS.md` update if this changes its documented boundary.

The scope adds no config key, named-order lookup, doctor check, alert for an
unidentified listener or other cooldown/deferral/restart behavior. City health
orders and service settings remain outside this task.

The eventual PR must state the accepted cost: if checks stop for 5–60 minutes
immediately after a failed check, the next failed check can restart on the
strength of that old failure. Healthy checks still clear the streak, and
replacement identities remain independent.

## Verification and handoff

While iterating, use `bazel test //cmd/gc:gc_test
//internal/config:config_test`. For named RED/GREEN evidence use verbose
Bazel output and confirm the named tests ran. The implementation completes
`make check`, generated-doc checks, active git hooks and any matching
acceptance/integration tier required by [TESTING.md](../../TESTING.md).

Complexity has zero growth against the pinned implementation and gate base.
If the base itself exceeds the baseline, retain base and merge measurements
and require no new or regressed threshold rows, or deleted functions that
still exist, in the measured complexity diff. This feature does not edit
`engdocs/complexity-baseline.json`.

Validator hands this same bead, with its RED evidence and complete Build/base
constraints, to builder as `ready-to-build`. Planning supplies no feature
PASS, fix, review or installation result. Normal admission and release
decisions still apply; the task authorizes no live Dolt experiment or service
change.
