# Plan: preserve Go test ownership during KEEP-BOTH resolution

Root: `ga-4tkatazp` · Priority: P3 · Goal class: bug

Public issue: [#10194](https://github.com/gastownhall/gascity/issues/10194)

## User outcome

An automatic rebase must preserve the enclosing declaration of an added test.
When the resolver cannot establish that an additive Go union is safe, it must
leave the original conflict available for the existing caller to route for
resolution. Parsing successfully does not establish ownership.

## Evidence and scope

The source baseline is `72ea1ccb9349d1be71a5c1b73c8f8bc6f5f5ecf1`.
The report describes PR #10151 (`90eb29400603`) rebased onto #10150
(`9441a5423865`). Upstream closes `TestBdBasicCRUD` and opens
`assertBdPingOK(t, dir, args...)`. Keeping upstream followed by the feature's
addition moves `ReadyNativeTypeExclusion` into the helper. The report says
the union has no markers, parses, and passes vet despite the changed test path.
PM inspected the current resolver and reference fix; PM has not rerun that
reproduction or established that a wrong merge landed.

The separate orchestration repository's commit
`797b3642015dc67f90e2451710a0da22f098f129` contains a candidate guard and
fixtures in `packs/actual/deployer/scripts/rebase-resolve-lib.sh` and
`packs/actual/deployer/tests/test-rebase-resolve.sh`. It checks unbalanced
top-level declaration structure on either side, including a close without
an open and an open without a close. It preserves complete declarations
and indented additions. This is reference evidence; the builder owns adapting
the repository-local implementation. No cross-pack synchronization or blind
cherry-pick is required.

## Work package

| Bead | User story | Initial route | Build scope |
| --- | --- | --- | --- |
| `ga-5g6gne8w` | As a maintainer, unsafe Go KEEP-BOTH conflicts preserve test ownership by routing for resolution | `needs-tests` → validator | Correct the Go-specific safety decision in `scripts/rebase-resolve-lib.sh`; regression fixtures and the implementation remain on this same bead. |

One cohesive correction needs one child. The native formula permits one to
ten children. Splitting tests and implementation would create duplicate work
and bypass the validator's same-bead handoff.

## Acceptance criteria

1. Refuse the reported close-then-open shape and relevant one-sided unmatched
   declaration shapes on either conflict orientation as a real conflict
   (`rc=1`). The original conflicted file remains byte-for-byte unchanged,
   with markers for the existing caller's abort and route behavior.
2. The regression establishes that the old upstream-first union is valid Go
   yet moves the feature subtest from its intended test into the helper.
   Observe a genuine pre-fix RED; removing the guard must fail the safety
   assertion. A real temporary Git rebase also stops with markers intact.
3. Safe controls continue resolving: two whole independent test functions,
   two indented additions in the same function, identical sides and one
   empty side. Preserve diff3-base, shared-edge, duplicate-declaration,
   Go-parse and allowlist decisions, including their error behavior.
4. Preserve Bash 3 compatibility, hermetic temporary Git repositories and
   non-Go behavior. Generate marker fixtures at runtime: tracked column-one
   conflict markers trip repository-wide safety checks. No fixture changes
   the real contributor PR or uses a live network service.
5. The validator relabels and slings **this same child** to the builder after
   test authoring. There is no successor implementation bead or artificial
   tests-before-build dependency.
6. Named regression and compatibility checks execute and pass through Bazel;
   the full existing shell self-test stays green. Run normal repository
   checks and hooks. Update the owning `scripts/AGENTS.md` in the same
   implementation PR when changing a stated boundary or invariant.
7. Complexity has **zero growth against the pinned target/gate base**.
   Never edit `engdocs/complexity-baseline.json`. A green base requires a
   green merge check. With a red base, compare base/merge rows and require
   no new/regressed row and no deleted function that still exists elsewhere
   in `COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff` output.

## Dependencies and handoff

The child has `discovered-from:ga-4tkatazp` provenance. It has no unresolved
blocking prerequisite or cross-store edge. The plan graph is acyclic; there
is no inter-child dependency because there is one scope. Candidate city
work is reference material, not a dependency on another store's closure.

PM commits and publishes this plan, verifies the exact document path is
tracked and clean, and closes the root for completed planning. PM then
slings `ga-5g6gne8w` to `gascity/validator --nudge`, verifies its route and
target-own ready visibility, and mails the target. The receipt states actual
claimability separately from admission. One child needs no rollup-ship bead.

The implementation PR should close #10194. This planning PR references it
and does not claim implementation, test authoring or shipment.

## Validation

For the implementation, the existing Go wrapper invokes the shell suite:

```sh
bazel test //scripts:scripts_test \
  --test_filter='^TestRebaseResolveLib' \
  --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all \
  --test_sharding_strategy=disabled
```

Check actual PASS evidence for `TestRebaseResolveLib`, its Bash syntax check
and its marker check. Run `make bazel-sync` when files or imports change,
then `make check` and normal hooks. These are downstream implementation
requirements; this plan is not evidence they have already been performed.

## Exclusions and risks

Markdown ledger corruption (`ga-x4r18a`), shared-trailing-line coverage
(`ga-9onrwf90`) and executable-mode loss (`ga-2cqhvk9i`) remain separate
work. This correction does not attempt semantic merge inference, add a new
primitive or expand the allowlist. Conservative refusal can require manual
resolution; safe controls bound unnecessary refusal of existing common cases.
