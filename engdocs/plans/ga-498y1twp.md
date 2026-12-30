# Inspect sling routing without opening work gates

Planning root: ga-498y1twp. Architect ruling: ga-9idai2yp, sections 1–3, 5 and 6.
Priority: P2. Planning date: 2026-12-30 UTC.

A correctly routed bead can disappear from a custom work query while a time,
capacity or approval gate is closed. The accepted sling probe currently treats
an empty answer as a routing failure when the bead is otherwise ready,
unassigned and unheld. It writes the route, then returns exit 1 before printing
the result or sending the requested nudge. Running an ordinary query can also
record held work and gate offers during this inspection.

The architect chose a probe-only context marker. Cooperating hold stages return
their input unchanged and record nothing under that marker; routing filters
retain their normal meaning. The existing hard failure for a genuine mismatch
stays intact. The separate pack/host implementation is ga-79crc1hg.

## Work package

| Bead | Scope | Handoff |
|---|---|---|
| ga-5ufq8m84 | Regression tests and the approved Gas City marker, environment isolation, diagnostic and generated contract | Validator, then the same bead to builder |

This is one test-first scope. Its notes contain both Acceptance and Build
sections. There is no second builder bead, rollup ship bead or dependency
between tests and implementation. The child has a `discovered-from` edge to
the planning root; there are no blocking edges to the open ruling record or
the independent pack/host sibling.

### Exact implementation base

The child records `base_ref=origin/builder/ga-bru9shoq` and
`base_commit=a0b1ea468861a5f909c4fe7913f53f8316f40e8d`. PM verified that ref resolves
to that commit. The probe is absent from main, so both tests and implementation
start on an owned branch from this accepted source. If the ref moves or cannot
be used in the configured worktree, return to PM rather than substituting main
or rebuilding the missing predecessor.

Preserve the accepted source, its passed review ga-7dt6wm77 and deploy bead
ga-65mnl7st. Test commits belong to the new scope. The validator records the
exact RED commit and branch; the builder preserves or replays those tests on
the same base before GREEN. The standard handoff retains the child's base and
Build notes and remains subject to normal build admission. A refused build
does not authorize a manual build or an admission override.

The plan itself is on a fresh documentation branch from main. That does not
change the implementation base above.

## Acceptance

1. A custom query that lists the routed bead only when
   `GC_WORK_QUERY_PROBE=1` makes sling succeed with the normal result/JSON,
   empty stderr and requested nudge. The same gate behind a routing filter
   that excludes the bead still produces exit 1, no result and no nudge;
   the written route remains.
2. Every invoked store leg receives exactly that marker. Cover city-scoped
   targets with city and rig legs, and rig-scoped targets with rig and city
   legs. A failed leg with no visible work retains its recorded, nonfatal
   error behavior.
3. `mergeRuntimeEnv` removes inherited `GC_WORK_QUERY_PROBE`, including value
   `1`. Ordinary hook, claim, dispatcher and orchestrator queries do not
   acquire probe context. Only the postcondition probe adds it to each final
   runner environment. Probe output is classified, never claimed or handed
   to a session.
4. The hard-failure predicate and severity stay unchanged. Append exactly
   this text to `WorkQueryInvisibleError`:

   > ; a query that holds work back on purpose (time window, capacity, approval) must still list it when GC_WORK_QUERY_PROBE=1

5. Preserve the architect's existing visible, empty, other-work, query-error,
   built-in-query, suspended-leg, held, assigned and not-ready regression
   cases. Do not run a second unmarked query to report a current hold.
6. Document the contract in the `WorkQuery` Go field comment and run
   `make generate`. Review every affected generated output. Update the
   owning [AGENTS boundary rule](../../AGENTS.md) for the new invariant in
   the implementation PR. Keep role names and hold policy out of Go.
7. Record an assertion-level RED for the marker-aware routed-bead regression
   on the pinned source, then named PASS evidence without skips after the
   fix. A compile error, skip or empty test filter proves neither outcome.
8. Complexity has zero growth against the pinned base and the actual pinned
   gate base on re-gate. Follow the complexity protocol; this feature does
   not edit `engdocs/complexity-baseline.json`.

## Build scope and verification

The architect specifies four changes:

- Wrap the runner passed to `probeWorkQueryStores` in `cmd/gc/cmd_sling.go`
  so each final leg environment receives the marker. Setting only the
  original overrides misses legs rebuilt from `hookIdentityEnvKeys`.
- Add the name to the inherited-environment strip list in `cmd/gc/bd_env.go`.
- Append the diagnostic sentence in `internal/sling/sling.go`.
- Change the `WorkQuery` source comment in `internal/config/config.go` and
  regenerate its checked outputs.

The new regressions cover the marker-aware query, an excluded routed row,
every-leg propagation in both target scopes, inherited-environment stripping
and the diagnostic sentence. Retain all tests named in the architect's
section 5, including the existing real CLI and federated-leg cases.

Run `bazel test //cmd/gc:gc_test //internal/sling:sling_test`. For the selected
regressions, use the filter and verbose wrapper flags from
[TESTING.md](../../TESTING.md) and retain their actual `--- PASS:` lines.
Complete `make check`, applicable integration checks, generated-artifact
checks and docs sync before implementation handoff. Read
[internal/config/AGENTS.md](../../internal/config/AGENTS.md) and the relevant
CLI projection rules before changing their code. Edit generated docs at
their Go source.

PM has prepared the work package; this plan claims no implementation, RED or
GREEN result, review pass, deployment or installation.

## Rollout boundary

The existing sibling ga-79crc1hg owns the quiet-window, local-floor,
pack-author filter and inline deferral stages, including their state-write
regressions. It also owns the installed quiet-window copy after merge.

Either half can land first: a marker without aware gates retains today's
reviewed behavior, and aware gates without a marker retain ordinary policy.
The architect imposes no new hold on ga-65mnl7st or the planned upgrade.
Land both halves before that move when possible. If the probe is cherry-picked
onto the running line earlier, take the marker change with it.

Actual quiet-window, disk-floor, approval, budget and claim checks remain in
force. This work package authorizes no installation, live policy change,
service restart or budget override.
