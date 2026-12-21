# Diagnose exhausted stalled-alert delivery

Planning task: `ga-02uu94ki`. Implementation scope: `ga-bt1fk8d5`.
Source: reviewer `gcg-38850561`, review `ga-5sej4kgj` F3, and the
architecture decision on `ga-dk4vussd`, section 14.
Planning base: `7d8f39810b575b316f67bd7b10701f5f049f1c00`.

Operators need to distinguish an ordinary stalled bead from an alert whose
delivery attempts have reached the shared cap. That diagnostic needs the F7
episode fields and the corrected multi-scope doctor check. Neither shared
surface is available on the planning base.

## Ownership and order

Give the diagnostic its own test-first successor, `ga-bt1fk8d5`. Keep the
current doctor review `ga-5sej4kgj` focused on F1 (city and active-rig
coverage) and F2 (configured-threshold proof). Keep `.7` focused on activation,
documentation and installed-pack verification. This avoids adding an
unlanded dependency to the last doctor review or putting a new doctor
feature into pack wiring.

| Stage | Owner and condition |
|---|---|
| `.5` F1–F7 | Existing rework `ga-dk4vussd`; validator RED, builder GREEN, final review |
| `.6` F1/F2 | Existing review `ga-5sej4kgj`; normal rework and final review |
| Both land on main | PM independently verifies actual-main callbacks and closes existing guard `ga-1vc4ewm` |
| Exhausted-alert diagnostic | `ga-bt1fk8d5`, one `needs-tests` scope handed from validator to builder |
| Diagnostic lands on main | PM verifies its callback and closes new guard `ga-0wkbhuhn` |
| `.7` activates the order | Existing scope retains its prior dependencies and additionally waits on `ga-0wkbhuhn` |

The successor depends on `ga-1vc4ewm`. The new diagnostic landing guard is
an unassigned, unrouted condition record; it is never slung or claimed.
There is no edge from the earlier landing guard back to the successor, so
the sequence has no dependency cycle. Build or review closure does not
substitute for either actual-main condition.

## Successor acceptance

1. Extend the existing read-only `stalled-beads` check with actionable,
   deterministic scope, bead ID, attempt-count and cap diagnostics for
   current pending episodes at or above the shared cap. Cover pending below
   cap, sent episodes, legacy absent counters and historical/stale episodes
   as negative cases.
2. Reuse the actual landed shared exhaustion/freshness model and corrected
   multi-scope doctor behavior. Preserve configured thresholds, suspended-rig
   diagnostics and healthy-scope results when another scope fails. Report
   unreadable or malformed episode state as unknown with context.
3. Read trackers through their logical home's typed work handle. The target
   may be listed from a class binding while its tracker belongs in the city
   work ledger. Do not assume the target and tracker share a physical store.
4. Preserve zero mail, runtime action and target/tracker writes. A recording
   collaborator must observe zero attempted writes, alongside unchanged
   snapshots. Keep one registered check and preserve the existing `.6` tests.
5. Validator RED precedes builder GREEN on this same bead, after independently
   witnessing the prerequisites on fetched main. Use the smallest owning
   tests, named verbose Bazel results and a meaningful mutation or negative
   control. Complete the required repository checks with no diff-owned SKIP.
6. Production complexity has zero growth against the pinned base. Leave
   `engdocs/complexity-baseline.json` unchanged; all four storeclass data files
   add and raise nothing. Introduce no new bead type, config key, generic
   interface or copied delivery policy.

The complete Acceptance and Build contract is in the successor's notes.
At intake, inspect the actual landed counter, cap, classification and read
surface. A missing concrete shared capability returns to PM/architect with
evidence before implementation proceeds; this plan selects no new signature,
storage mechanism or duplicate policy.

## Delivery and activation

The successor's delivery owner sends PM the actual final main SHA, fresh
ancestry and named diagnostics, read-only and logical-home proofs after
merge. PM inspects that result before closing `ga-0wkbhuhn`. Preserve the
original `.7` dependencies and the existing callback contract for `.5/.6`.
Neither a source push nor a green gate releases automatic activation.

This is future work: its test/build gate is still open at packaging time.
Routing it to the validator records ownership; readiness must be checked
independently and reported with the still-open prerequisite. Plan publication
does not gate implementation because the full requirements live in bead notes.
