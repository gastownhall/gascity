# Claude per-model limit notices and Stop selection

Root: ga-8mrux5zw. Public bug: [#10438](https://github.com/gastownhall/gascity/issues/10438).
Priority: P3. Planning date: 2026-12-30 UTC.

Claude Code can show an exhausted Opus, Sonnet or Fable limit above a chooser
whose first, selected option is “Stop and wait for limit to reset.” Gas City's
startup and post-crash predicates miss these notices. The reviewed weekly-limit
fix also assumes an ASCII space after the menu pointer; substituting U+00A0
makes it select the following option instead.

The reviewer observed the three per-model notices in Claude Code 2.1.357 against
a local mock API. The NBSP case is synthetic hardening: no reviewed live weekly
capture uses it. Both findings are non-blocking follow-ups to review ga-56s08j0p.

## Work and ordering

| Bead | Work | Execution |
| --- | --- | --- |
| ga-0cix8xui | Existing weekly-limit fix, build ga-d2zwi30n and review ga-56s08j0p | Existing deploy owner; this plan adds no work to it |
| ga-2d34vb5p | Verify the predecessor actually landed on main | PM verification task after the existing deploy closes |
| ga-blttw7o3 | Recognize the three notices and tolerate NBSP in Stop selection | One `needs-tests` bead: validator records RED, then hands this same bead to builder |

The implementation bead depends on ga-2d34vb5p, which depends on ga-0cix8xui.
These are same-store native `blocks` edges. Each new bead also has a
`discovered-from` reference to the planning root. The predecessor has no reverse
dependency. Readback with the double-ID dependency reader verified both edges
and an acyclic three-node blocking chain.

The reviewed predecessor is `aa7c09dbbf503561916e7b8119636c7ead6a2731` on
`builder/ga-d2zwi30n`. A fresh fetch and explicit `work-record-check` returned
`NOT-LANDED`, exit 1. Main lacks its `containsUsageLimitNotice` and
`rateLimitDialogKeys` helpers at this checkpoint. The follow-up starts from
landed main; it does not amend or stack on the reviewed branch.

Automatic intake routed ga-2d34vb5p to PM and ga-blttw7o3 to validator while
the native prerequisites remained open. PM's later raw-route request was an
idempotent no-op. A planning formula is attached to the verification task;
complete its lifecycle against this existing plan and child, without creating
another implementation scope. Both content beads remain open, unassigned and
absent from their target's ready query at the 2026-12-30T01:19:09Z check.
Routes and attached formulas do not establish target claimability.

At the verification checkpoint, fetch main and check the reviewed commit or
independently prove its squash-equivalent change. Record the actual landed
commit and the two helpers. A closed deploy, successful review, PR or source
branch alone cannot clear this guard. If main lacks the change, retain the
same verification task open and unassigned with a recorded native defer to
its next actionable check. If the predecessor is dropped, return for rescoping.

After positive landing evidence, complete ga-2d34vb5p and read ga-blttw7o3's
existing validator route and lifecycle. Record a fresh `ready-visibility`
result; preserve that route and lifecycle and avoid a second sling. The current
readiness misses authorize diagnosis only, not re-slinging or changing a
prerequisite. Any later route repair follows normal admission without force.
The same scope, Build notes and ordering guard survive the validator-to-builder
handoff.

## Acceptance

1. Both `ContainsRateLimitDialog` and `ContainsProviderRateLimitScreen`
   recognize the exact observed Opus, Sonnet and Fable notices. List these
   names explicitly. Isolated fast-mode, unknown-name and unrelated notices
   remain negative; existing provider behavior retains coverage.
2. Both peek and stream startup paths send exactly Enter when the Stop row is
   already highlighted, with either ASCII space or U+00A0 after the pointer.
   Cover the three model notices and the weekly and older Stop/Upgrade
   fixtures. Keep `/rate-limit-options` in the older fixture to isolate
   pointer spacing. Other recognized menu layouts retain their safe
   Down, Enter sequence.
3. Validator records named assertion failures for both gaps before the fix,
   then hands this same bead to builder. Builder records named passing tests
   without skips using Bazel's filter and verbose wrapper, the full
   `//internal/runtime:runtime_test` result, and required repository checks
   from [TESTING.md](../../TESTING.md), including applicable integration
   checks. A full-suite pass alone is not evidence those regressions ran.
4. Reuse the reviewer's captures and fixtures. Unit proof needs no personal
   tmux server, live provider account or quota action. Distinguish observed
   per-model screens from synthetic NBSP fixtures in the evidence.
5. The implementation PR closes #10438 and records the landed predecessor
   and test evidence. This plan's completion establishes the work package;
   it does not claim a fix, review, deployment or implementation-test pass.

The scope is limited to the existing runtime dialogue matching and key
selection, with regression tests. It excludes arbitrary model-name matching,
the fast limit, independent support for the session-limit heading, wrapped
notices, resumed-idle-composer behavior, quota policy and restart heuristics.
There is one implementation scope and no rollup ship bead.

## Evidence

The source review is ga-56s08j0p. Its retained evidence is under
`$GC_CITY_ROOT/.gc/artifacts/gascity/reviewer-ga-56s08j0p-20261229/`:

- `captures/cap-seven_day_opus-2.1.357-w80.txt`
- `captures/cap-seven_day_sonnet-2.1.357-w80.txt`
- `captures/cap-seven_day_overage_included-2.1.357-w80.txt`
- `fixtures/weekly-real.txt` and `fixtures/weekly-nbsp.txt`
- `fixtures/upgrade-space.txt` and `fixtures/upgrade-nbsp.txt`

PM receipts, step identities and child IDs are retained under
`$GC_CITY_ROOT/.gc/artifacts/gascity/ga-8mrux5zw/pm-20261230/`.
The tracker-import step was a skip-safe no-op because neither supported
importer path exists. The root closes after this plan is committed and its
path is verified clean; follow-up progress lives in the two new beads.
