# Reject missing bead IDs in the ready-exclusion contract

Work bead: `ga-8nzv5ezu`. Goal class: bug in test coverage.
PM source base: `0771c5fe6356adaa278a3796cce69950b939ced8`.

`TestBdBasicCRUD/ReadyNativeTypeExclusion` can silently omit a native type
from its exclusion check when a successful create yields no parsed ID. Every
created infrastructure type must have a nonempty ID before the test records
it. The existing contract subtest owns this risk.

## Source and prerequisite

PR [#10155](https://github.com/gastownhall/gascity/pull/10155) merged as
`d378c6344356ae14a935aac2cec29f771c9b3d08`, reachable from the fetched PM
base. Its deploy record `ga-3e73b19e` is closed with outcome `shipped`.
Keep that existing same-store prerequisite and the review lineage
`ga-9pksau9i`.

At the PM base, the owning loop still records `extractBeadID` without an
empty-ID check. The lists contain seven natively excluded types and six
gc-only types, including `stalled-bead-episode`. Both existing Bazel contract
cells use bd v1.4.0. These are the current controls; the original description's
five gc-only types and older binary versions are historical evidence.

## Acceptance

1. Every iteration of the existing create loop rejects an empty parsed ID
   before inserting anything into the ID-to-type map. The assertion reports
   the affected type and create output. A missing ID cannot be skipped,
   substituted, or recorded under the empty key.
2. Preserve the real-bd controls: the complete current native/gc-only lists,
   store-local `types.custom` setup, and equality against the complete gc-only
   returned set. Both existing pinned cells remain owners. Preserve the
   neighboring Ping subtests and the top-level `assertBdPingOK` helper.
3. Prove the coverage gap with a controlled empty-ID case for one named
   native type at the extraction/recording boundary. Establish that the
   unguarded subtest misses that case, then that the strengthened subtest
   fails at its explicit missing-ID assertion under the same injection.
   Record the mutant, exact command, source SHA/diff, exit status and named
   failure. Compile, JSON-decode, command-launch, database or setup failures
   do not satisfy this RED. Dropping a map insertion after the guard does
   not exercise this requirement. The validator chooses the test-side
   injection mechanism within the existing fixture conventions.
4. Restore the unmutated source and show the exact
   `TestBdBasicCRUD/ReadyNativeTypeExclusion` PASS on both contract cells,
   with no SKIP. Also run their full `TestBdBasicCRUD` owner and verify the
   Ping subtests still execute. Keep temporary mutants out of the committed
   source; retain raw evidence under the city artifact directory for this
   bead. Ordinary real-bd runs may remain green throughout: they currently
   return valid IDs. This is explicitly a coverage-only RED/GREEN contract.
5. Change only the existing acceptance-test owner. Preserve binary pins,
   platform coverage, routing, CI membership and resource budgets. No new
   whole-journey suite, production seam, public API or extra test target is
   needed. A need to widen that boundary returns to PM before work expands.
6. Production complexity has zero growth against the pinned base. Keep
   executable production source and `engdocs/complexity-baseline.json`
   unchanged. Any gate criterion that invokes complexity tooling must use
   the repository's pinned-base zero-growth rule.

## Build and ownership

The validator owns the existing test's guard/assertions and the controlled
mutation proof. Commit the clean strengthened test and hand this same bead
to the builder as `ready-to-build`, with the RED/GREEN evidence and commit.
The builder verifies the test-only change and completes the normal review
handoff. A no-op production GREEN is valid; manufacturing a production fix
or a second implementation bead would duplicate this scope. PM authors
neither tests nor implementation code.

Use Bazel for downstream execution. The owning targets are
`//test/acceptance:bd_cli_contract_prev_test` and
`//test/acceptance:bd_cli_contract_current_test`. For focused evidence use
`--test_filter='^TestBdBasicCRUD$/^ReadyNativeTypeExclusion$'` with
`--test_env=GO_TEST_WRAP_TESTV=1 --test_output=all`, then verify the actual
named result in each log. Run the full owner with
`--test_filter='^TestBdBasicCRUD$'` and the same verbose flags. Both cells
currently select the same bd version; report that accurately. Complete
the repository's normal required checks before the downstream PR.

The conditional production-comment edit is a no-op in this scope.
`ga-drlztz` remains open, and the current comment already describes bd as
pinned in lockstep with gc's linked beads. No policy change or pin bump is
authorized here. Reassess separately if that tracker closes or an explicit
pairing ruling changes before implementation.

## Handoff

Append these acceptance criteria and Build scope to the existing bead,
replace `needs-pm` with `needs-tests`, and route it to `gascity/validator`.
Keep the content bead open for the validator-to-builder chain. Verify the
route and target claimability independently; the PM plan's publication does
not gate the code scope, whose complete requirements live in bead notes.
