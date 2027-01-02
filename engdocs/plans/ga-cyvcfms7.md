# Complete the sling probe follow-up after PR #4665 lands

Planning bead: ga-cyvcfms7. Implementation bead: ga-5ufq8m84. Priority: P2.
Architecture: ga-cyvcfms7 and ga-9idai2yp. Landing condition: ga-b98vqois.

A routed bead with a padded or mixed-case dispatch-hold label can be reported
as stranded by the sling probe even though the normal hold predicate treats
it as held. The architect also requests a comment explaining why raw query
classification cannot falsely reject work the hook would serve, and a
regression pin for skipping suspended rig legs.

These three items belong with the existing `GC_WORK_QUERY_PROBE` work in
ga-5ufq8m84. They share its probe and retained-control coverage. There is one
implementation bead, with tests and implementation passing through the same
bead. No additional builder scope or duplicate test-to-build dependency is
created.

## Source decision and current state

The architect cleared PR [#4665](https://github.com/gastownhall/gascity/pull/4665)
to land instead of the port on `builder/ga-bru9shoq`. This replaces the staging
section of the [original plan at its committed version](https://github.com/gastownhall/gascity/blob/6c77a41e054017b9c187368cc08a8f7bd415eaf5/engdocs/plans/ga-498y1twp.md).
The original marker acceptance remains in force. The architect's later
rollout correction in ga-9idai2yp and mail gcg-63316993 supersedes its earlier
"no deploy hold needed" statement; the required installation guard is below.

At intake, #4665 is OPEN at `763ff4011075858f9e7f813f23432973f3b77ed3`.
The probe is absent from `origin/main` at
`943a99238fd3691b34ffb7b7868d56fa2c027fc4`. At the PR head,
`beadAwaitsWorkQuery` still compares exact hold labels, and the requested
classification explanation is absent. These are source observations; PM ran
no product test or live routing experiment.

The retired port `a0b1ea468861a5f909c4fe7913f53f8316f40e8d` already contains
the three follow-ups. Its validator checkpoint
`97e275d9b8b1b9d1710446977371e61b8870cdfb` preserves the original marker tests
and their historical RED evidence. Preserve those commits and artifacts for
reference. Neither the retired base nor its RED establishes results on the
future merged source. Do not reconstruct or bring the entire port into main.

## Work package and dependencies

| Record | Purpose | State until actual landing |
|---|---|---|
| ga-cyvcfms7 | Consolidate the architecture follow-up and record this plan | Close after committed-plan verification |
| ga-b98vqois | Record actual #4665 merge and main reachability | OPEN, unassigned, unrouted condition |
| ga-5ufq8m84 | Original marker scope plus the three follow-ups | OPEN, unassigned, unrouted `parent-record` |

The same-store graph is `ga-b98vqois blocks ga-5ufq8m84`. The implementation
retains `discovered-from:ga-498y1twp`; this follow-up is related provenance.
The condition has `discovered-from:ga-cyvcfms7`. It does not block #4665's
merge or the independent pack sibling ga-79crc1hg. The installation constraint
on probe-carrying binaries is separate from this work's source-landing edge.

The old builder intake and route are removed while this source decision
waits. The old base fields remain historical provenance, not permission to
build. No builder or validator workflow is cooked before actual landing.
Existing budget deferral and round records are preserved. This work carries
no B-program authority or admission exemption.

## Acceptance for the combined scope

1. A marker-aware custom query lists intentionally held work to the probe.
   Sling retains its normal human/JSON result, empty stderr and requested
   nudge. A routing filter that excludes the bead still causes exit 1, no
   success result or nudge, and a persisted route.
2. Every invoked store leg receives exactly `GC_WORK_QUERY_PROBE=1`, for
   both city and rig targets. Preserve recorded, nonfatal failed-leg behavior
   when no work is visible. Do not run an extra unmarked query.
3. `mergeRuntimeEnv` strips an inherited marker. Ordinary hook, claim,
   dispatcher and orchestrator paths do not inherit probe context. Preserve
   unrelated environment values and deliberate explicit overrides.
4. The existing `WorkQueryInvisibleError` condition and severity remain.
   Append exactly:

   > ; a query that holds work back on purpose (time window, capacity, approval) must still list it when GC_WORK_QUERY_PROBE=1

5. `beadAwaitsWorkQuery` uses the architect-specified canonical
   `beadmeta.HasDispatchHold` predicate. Add the `" Hold:External "` row to
   `TestDoSlingToleratesWorkQueryMissForBeadThatIsNotUnclaimedReadyWork`.
   Record its intended assertion RED before the correction and named GREEN
   afterward. Preserve visible, empty, other-work, error, built-in, assigned,
   not-ready and ordinary held-work controls. If the row already passes on
   the landed base, disclose that result and its cause and retain the pin;
   do not fabricate RED. The marker regression still requires fresh RED.
6. The `classifyWorkQueryOutput` doc comment explains that classification
   reads raw output before normalization and hook filters, those operations
   only reshape or remove entries, and an omitted bead cannot be introduced
   by them. This documents the architect's decision; it adds no hook-filter
   coupling or new classification policy.
7. Restore/adapt `TestDoSlingProbeSkipsSuspendedRigLeg` from the retired port
   to the landed helpers. A suspended rig leg does not execute or rescue an
   empty city answer. This behavior should already pass; identify it as a
   regression pin and record a meaningful reverted mutation that fails its
   named assertion. Do not invent baseline RED for already-correct behavior.
8. State the marker contract in the `WorkQuery` Go field comment, regenerate
   checked outputs with `make generate`, and update the owning AGENTS rule
   for the changed invariant. Keep role names and hold policy out of Go.
   Edit generated documentation at its source.
9. Preserve/adapt the existing validator tests transparently on the actual
   merged base and record fresh marker-regression RED there. Record exact
   base, test commit and branch. Compilation failure, SKIP, empty filter or
   historical old-base RED proves neither the new RED nor GREEN.
10. Run authoritative Bazel targets `//cmd/gc:gc_test` and
    `//internal/sling:sling_test`, retaining named `--- PASS:` lines for the
    selected regressions, then `make check`, active hooks, generated/docs
    checks and applicable integration checks under TESTING.md. No baseline
    or gate result is inherited from the retired port.
11. Complexity has zero growth against the actual pinned base and later
    pinned gate base. A green base requires a green canonical merge check.
    Otherwise quote base/merge complexity rows with none worse and the
    measured `COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff` header,
    with no new/regressed rows or deletion of a still-live function. Exit 0
    alone is insufficient. Never edit `engdocs/complexity-baseline.json`.

The Build scope remains ga-9idai2yp's runner wrapper, inherited-environment
strip, diagnostic and generated contract, plus the three explicit
ga-cyvcfms7 items above. Builder chooses routine implementation details within
those rulings. Pack/host changes stay in ga-79crc1hg.

## Release and handoff

Mayor/deployer/architect sends PM `--notify` with the actual merge commit.
PM verifies #4665 is MERGED, fetches main, proves merge-commit ancestry, and
reads the actual landed probe seam and remaining follow-ups. A review or
deploy closure, gate PASS, open PR or admission receipt cannot release the
condition. Do not re-poll or retry refused admission while waiting.

After that proof, PM records an immutable main base, removes the temporary
`parent-record`, and routes this same implementation bead `needs-tests` to
validator for revalidation and the added hold regression/suspended-leg pin.
Validator then hands the same bead to builder with its exact new test commit
and Build notes. Use normal admission and verify target claimability. There
is no separate builder successor. Read this plan at its recorded commit if
the documentation PR has not merged; its docs branch is never the code base.

If review has already landed one of the three changes, retain its appropriate
controls and avoid duplicate implementation. If #4665 closes unmerged, do
not release the condition: the three additions can be dropped as unnecessary
on the retired port, but the original marker scope needs owner disposition.
Do not choose a fallback source or rebuild the missing predecessor.

No implementation, new RED/GREEN, review pass, deployment, live policy change
or installation is claimed by this plan.

## Required installation guard

Architect correction gcg-63316993 withdraws "no deploy hold needed" from
ga-9idai2yp. Sunday's migration gm-uid7k lifts the old bd 1.5 installation bar,
so that bar can no longer keep a later probe-only main build off the fleet.
Do not deploy/install a `gc` containing #4665's probe unless the target also
contains ga-5ufq8m84's marker fix. This applies to any later source candidate,
not just the present PR head.

The architect specifies this check in the Gas City repository, against the
exact proposed target commit:

```sh
git grep -q verifyRoutedBeadVisible <target> -- internal/sling
git grep -q GC_WORK_QUERY_PROBE <target> -- cmd internal ':!*_test.go'
```

First succeeds and second fails: do not deploy. Record the target and both
results with the migration/deployment evidence; retain the normal reviewed
implementation and test requirements. A successful source grep does not
replace them. The architect recorded the guard on gm-uid7k and asked mayor to
carry it into the CLAUDE.md hazard that its AFTER step rewrites, so it survives
the migration bead closing. PM preserves that owner handoff and grants no
installation or migration release.

This still permits #4665 to merge before the marker fix, allowing the required
main-based implementation. It does not permit installing the intermediate
probe-only source. Pack/host work stays with ga-79crc1hg.
