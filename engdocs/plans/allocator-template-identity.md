# Configured-named allocator identity: test-first follow-up

Work unit: `ga-9m2zz0dj`, P3. PM disposition: 2026-12-06. Architecture source:
the **ARCHITECT RULING**, sections 1–8, on this bead. This replaces the earlier
coordination-only plan at `84f9da167abf6d193d70d6953987fe2192651496`.

## Outcome and evidence boundary

A configured-named seat with a legacy persisted template should recognize
work assigned to its configured identity and retain its named-seat behavior,
just as its canonical-template twin does. Preserve current-binding behavior,
pool/scale keys and the refusal sets that protect a live runtime.

The architect traced the impact from source; it is not yet an allocator
behavior result. After the prerequisite lands, the validator's first T1/T2
RED run confirms or refutes the proposed loss. If BOTH are already GREEN,
make no production change, do not hand to the builder, and return the exact
evidence to PM. Keep P3 and normal admission/budget/rounds; no pilot.

Use this SAME bead for validator then builder. There is no second build bead
or duplicate test scope. The existing prerequisite ga-6685siv2 remains
independent and must not wait for this repair.

## Architect's accepted boundary

The awake bridge converges to the existing assignment-identifier relation
for configured-named rows only. This is the architect's chosen direction;
PM introduces no alternate resolver, persisted-data healing or new surface.

| Row shape | Required template result |
|---|---|
| Not configured-named | The existing normalizer's result, unchanged. |
| Configured-named; existing normalizer resolves | That exact existing key, unchanged. |
| Configured-named; existing result unresolved; normalizedSessionTemplateInfo resolves | The resolved configured template from that existing relation. |
| Neither relation resolves | Existing normalized/raw passthrough, including the existing empty value. No invented template evidence. |

One new small unexported function in compute_awake_bridge.go is permitted by
the detailed ruling. The existing assignment-identifier helper is unchanged.
No new branch enters newAwakeInputFromSnapshot or computeAwakeSetKeyed.

Do not change sessionAssignmentIdentifiersForConfigInfo, its callers,
normalizedSessionTemplateInfo, the existing normalizer or template resolver,
the three template comparisons, AwakeSessionBead fields, persisted metadata,
the fresh-cycle guard, drainAckAssigneeIdentities/releaseScope, or pool/scale
logic. The intentional normalizer use in build_desired_state.go stays.

Residual: an empty-template named row with no resolving agent_name, label or
alias still has no template evidence. Do not make its comparison vacuous to
force agreement. Characterize or refute that residual as specified below.
The separate pool-row observation creates no new work in this scope.

## Five-file scope and ownership

All files are existing under cmd/gc/ once the prerequisite lands.

| File | Owner and change |
|---|---|
| compute_awake_bridge.go | Builder: architect's small unexported resolver, call-site replacement and accurate relation comment. |
| reconcile_effect_fresh_cycle.go | Builder: freshCycleProbe comment only; describe current residual and cite its final characterization name. No executable line changes. |
| compute_awake_bridge_test.go | Validator: T1 differential, T2 recognition, T3 boundaries beside the existing bridge cases. |
| allocator_decide_test.go | Validator: T4 allocator fixture comparison, or the explicit fixture limitation required by the ruling. |
| reconcile_effect_fresh_cycle_owner_test.go | Validator: promote characterized supported shapes into equality rows and account for the evidence-free residual. |

No new file, BUILD, AGENTS, complexity-baseline, interface, exported function,
wire/config field, helper-package or other scope change. If the landed layout
or a repository requirement forces a different file/boundary, return to
PM/architect before widening it. Keep the existing fresh-cycle owner sets.

## Validator deliverable after actual-main release

T1 builds legacy and canonical twins through the REAL awake bridge, using
the prerequisite's metadata shape and runtime-name construction. Compare
ShouldWake, Reason, HasAssignedWork and AssignedWorkBeadID through BOTH
ComputeAwakeSet and computeAwakeSetKeyed with awakeKeyBeadID. Anchor the
canonical twin's absolute result so equal-but-wrong rows cannot pass.

| Scenario | Required account |
|---|---|
| On-demand seat with work assigned to current.overseer | Assigned-work demand for the legacy twin. |
| On-demand seat already running | Same on-demand:running result. |
| Always seat idle past SleepAfterIdle | Named seat remains awake. |
| Suspended agent holding assigned work | Same canonical suspended/assigned-work result. |
| Pinned seat | Same pin result. |
| Explicit wake | Same explicit-wake result. |

Keep all six scenarios. The architect expects RED in 1, 2, 5 and 6; 3 and 4
may already agree. Record the observed RED set. If a predicted canonical
reason differs, report the observed reason and anchor it; do not drop a case.

T2 proves recognition: resolveNamedSessionBead finds the row, matching-mode
isOnDemandSession/isAlwaysNamedSession are true, and the on-demand
NamedSessionWorkQ entry is set when WorkSet has the canonical template.

T3 stays GREEN before and after: non-named unresolved rows keep the old raw
key; already-resolvable named keys are unchanged; unresolved fallbacks keep
their old raw/empty value. Preserve the existing canonicalizes-legacy and
keeps-unresolvable bridge cases.

T4 uses newAllocFixture to compare the seat trace Key/Reason and Plans for
both twins, with no fresh named-create plan for the existing legacy seat.
If the fixture cannot represent the work/seat, record the concrete limitation;
the architect permits T1–T3 to stand as evidence in that case. Do not claim
T4 ran or passed when it could not express the case.

In the landed pin file, move the old legacy characterization fixture verbatim
into TestFreshCycleOwnerScopeMatchesAllocatorRelation; add empty-template
plus agent_name, and alias-only if expressible. Remove the expired legacy
characterization. Try the evidence-free empty-template residual as a table
candidate first: if relations disagree, keep a small current-behavior
characterization naming this ruling; if they agree, retain it in the equality
table and report the residual refuted. Update its comments consistently.
TestFreshCycleAnchorOwnerScope expected sets stay unchanged.

The builder receives this same test-first bead only after genuine assertion
RED and the impact disposition; it implements only the two production-file
changes above. A compile failure is not the requested RED.

## Actual-main landing guard

`ga-bab0kzj6` blocks this bead. It is an open, unassigned, unrouted
gate-tracker/source:actual-pm record with release_owner gascity/pm, never
slung or claimed. PM owns independent release and the consumer callback.

The prerequisite's reviewed source is
`25a4ceef7bddebbae172ade0c4b4da8437d681ed`, deploy ga-4qqbpt47. Its build
ga-6685siv2 is CLOSED with outcome blocked; that is not actual landing.
Preserve its outcome. Add no blocking edge to that closed build; the existing
discovered-from edge remains provenance, and this real guard holds the work.
No reverse edge or repair edits the prerequisite branch/review/deploy.

Before closing the guard, fetch main, pin its SHA, identify the actual merged
PR/final reviewed head, and prove ancestry or squash-aware landed content.
Re-run all five exact gates on that pin:

1. g1: cmd/gc/reconcile_effect_fresh_cycle_owner_test.go exists.
2. g2: that file contains TestFreshCycleOwnerScopeCharacterizesLegacyBinding.
3. g3: it contains TestFreshCycleOwnerScopeMatchesAllocatorRelation.
4. g4: it contains the source literal `"configured named legacy binding"`,
   including its spaces and double quotes.
5. g5: reconcile_effect_fresh_cycle.go contains
   `and ga-9m2zz0dj tracks the allocator side.`

Use git cat-file for g1 and git grep -q -F -e for the four literals. Every
gate must exit 0. Unsupported git grep -x or another command error is not a
no-match. Record merged sites and the characterization/equality tests'
literal named Bazel PASS evidence on that exact base. Renamed or changed
sites return for an architect map; a build/review/deploy close or source
branch does not release the guard.

Landing owner notifies PM with actual-main SHA, final head, merged PR,
content/ancestry proof, named test evidence and callback. A failed gate at
validator or builder means STOP before writing tests/code, release the claim,
preserve the route and report its invocation/output. No unlanded stack.

Snapshot: on fetched main `d09e65d22d846e05c072bef38846c8f8eb686807`, g1
exits 128 and g2–g5 each exit 1. All five commands exit 0 on the unlanded
reviewed source as positive controls. These are source checks, not empirical
allocator impact or a feature/test/native PASS. The guard remains open.

## Validation and handoff

Tests use Bazel. For each new/changed name, use a narrow gc_test filter with
sharding disabled, GO_TEST_WRAP_TESTV=1 and test_output=all; retain literal
RED FAIL and GREEN PASS lines via grep -a. An empty filter or SKIP is not a
named PASS. List applicable cmd/gc targets with Bazel query, and run
gc_split_strict_test, every gc_sim_* target and make check. make bazel-sync
must leave no unexpected BUILD diff.

Complexity is ZERO GROWTH against the pinned base: a green base requires
canonical-merge check PASS; otherwise quote base/merge rows with none worse,
and require COMPLEXITY_BASE_REF=<base> make complexity-diff to print no new,
regressed or deleted-still-live function. Judge its lines, not exit 0.
Never edit engdocs/complexity-baseline.json. The two hot functions stay at
their base CCNs (architect pin: 22 and 149); the small new helper stays at or
below CCN 20. No baseline refresh hides growth.

After committing and independently verifying this plan, label the SAME bead
needs-tests, remove needs-pm, and use a normal validator sling with --nudge.
Release the PM claim and read back route and target-own claimability. An
admitted route behind the open guard is not queued claimable work. Record
admission refusals without force, retries or hand-stamped route overrides.
Keep the content open for its eventual validator/builder continuation.

PM writes no implementation or tests and claims no allocator impact result.
The architect's exact mechanism, consumer survey and conditional evidence
requirements remain on the bead for downstream agents.
