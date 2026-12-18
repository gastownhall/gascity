# Keep concrete pool launches separate from named-session work

Root: `ga-ayspnywh` · Class: bug · Priority: P2

Public report: [#10100](https://github.com/gastownhall/gascity/issues/10100)

Planning base: `c51cccfae5ecf9939a40c1298d0e3c061530814b`

A named agent holding a work bead can prevent additional pool instances from
starting. Start preparation searches for task directories under the logical
template identity as well as the concrete session identities. That template is
also the named session's assignee, so a concrete instance can inherit the named
session's directory. The existing isolation guard then refuses the start.

The mayor's incident report counted 471 refused starts across 11 concrete session
beads while ready work waited. PM inspected the corresponding lookup on the
planning base; the incident counts were not independently remeasured. The open
bead workaround is operational context, not the required product behavior.

## Work package and order

| Work | Owner and route | Acceptance boundary | Prerequisites |
| --- | --- | --- | --- |
| `ga-7sb29zyn`: As an operator, I can scale a named agent while each concrete pool instance keeps its own work directory | Validator, `needs-tests`; the same bead then passes to builder as `ready-to-build` | Isolate the concrete instance from the named session's task directory, preserving legitimate claims and collision refusal | None beyond then-current main |

This is one bounded repair. Splitting its tests and implementation into separate
beads would duplicate the same scope. The child has a verified `discovered-from`
edge to the root; there is no blocking edge to the planning root, workaround or
historical workdir branches. The implementation PR closes #10100. Ordinary
admission, review and deploy gates still apply.

## Acceptance

1. Prepare and launch a concrete pool candidate while a different named session
   holds an `in_progress` work bead assigned to their shared logical template.
   Give that work bead the named session's legacy `work_dir`, give the candidate
   a distinct concrete directory, and give the candidate no concrete-owned
   claim. Through existing fakes, the real preparation/launch path succeeds and
   the provider-facing configuration uses the concrete directory. A helper-only
   identity assertion does not prove the outcome.
2. Exercise both assigned-work snapshot resolution and the live-store fallback.
   The new regression fails by its intended assertion at the pinned base before
   the repair and passes afterward. Never accept a compiler error, skipped test
   or empty test selection as RED/GREEN evidence.
3. A named session still honors its own legitimate task-directory override.
   A concrete session's own id, runtime-name and alias claims retain their
   existing eligibility and precedence. Use distinct directories in controls
   so a fallback coincidence cannot hide a regression. Preserve the snapshot's
   existing avoidance of extra live-list calls when it answers.
4. Keep `TestBuildPreparedStartRejectsConcretePoolTemplateWorkDir` passing with
   its refusal intact. Preserve existing concrete-directory repair, symlinked
   city-path handling, trigger/drain-source precedence, session-id lookup and
   the rule that a task's `gc.work_dir` observation stamp alone does not redirect
   a launch. Suppressing the error while sharing the named directory fails.
5. Leave the named session's held work bead unchanged: assignee, status and both
   work-directory metadata values. The fix requires no claim release,
   reassignment, dependency change, reduced concurrency, new configuration or
   role-specific behavior.
6. Retain the worker lifecycle boundary and existing provider/session surface.
   Implementation and review choose the smallest existing mechanism that meets
   these outcomes. An additional architecture decision returns to the architect
   with its specific question. A changed invariant updates its owning
   `AGENTS.md` in the implementation PR.

The child notes carry these criteria and the complete downstream verification
contract. PM writes neither implementation nor tests.

## Verification and release evidence

Use `bazel test //cmd/gc:gc_test` with one anchored `--test_filter`,
`--test_sharding_strategy=disabled`, `--test_env=GO_TEST_WRAP_TESTV=1` and
`--test_output=all` per named run. Record the intended RED assertion and named
GREEN passes for the regressions; existing safety controls may be green at the
base. Use existing fakes without adding sleeps, listeners, subprocesses,
unrelated test load or a production test hook. Run `make bazel-sync` when
files/imports change, `make check`, and the matching integration tier for the
lifecycle behavior before shipping.

Complexity must show zero growth against the pinned integration/gate base. If
`make complexity-check` is green at that base, it must pass on the canonical
merge. Otherwise quote its rows at both refs, with none worse on the merge,
and require `COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff` to print no
`new:` or `regressed:` line and no `deleted:` line for a function that still
exists. Judge the printed evidence, not exit zero alone. This repair never edits
`engdocs/complexity-baseline.json`.

The PR distinguishes fake-backed regression proof from any live observation,
names its pinned base and actual checks, and cites the public issue. This plan
does not authorize a live city experiment, controller replacement or merge.
PM's document checks validate only this plan, not the repaired behavior.

## Risks and coordination

- The snapshot and live fallback both reach the assignee lookup. Fixing only one
  leaves a route for the same failure; both need regression evidence.
- Ignoring every task-directory override would break legitimate named and
  concrete claims. The positive controls are part of this scope.
- Historical workdir PRs concern adjacent ownership and collision behavior.
  They are context, not approved stack bases or required dependencies. Begin
  from then-current main and preserve their already-landed invariants.
- The mayor's December 18 resume notice asks for one heavy run at a time while
  MCDClient release gates consume capacity. Respect the current resource and
  quiet-window rules; do not bypass an admission or disk-floor refusal.

The root closes after this plan is committed, pushed and verified clean, then
the child is slung normally to validator with `--nudge`. Record admission,
route and target claimability separately. A refused admission remains a
recorded refusal; it does not authorize a retry or work around the gate.
