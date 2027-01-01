# Bounded pre-upgrade connection closure

Work bead: `ga-3qrjkpnq` — the same bead carries testing and repair.

Ruling: `ga-74ucc0oi`, completed with decision/no-op outcome.

Prepared: 2027-01-01 UTC.

## Outcome and disposition

A stalled peer before the protocol upgrade must not keep its connection and
`MaxPreAuth` slot beyond the existing phase deadline while the hub waits for
another write to that peer. Physical connection closure and capacity return
must be observable; a timed-out write alone is insufficient.

PM authorizes a bounded production repair under the architect's completed
ruling. The contract, existing four scenarios and three-second outer assertion
bound stay. This supersedes the earlier test-only, passing-baseline disposition
for this pre-upgrade scope. P3 stands and ordinary admission applies.

## Exact source and evidence

| Item | Required source |
|---|---|
| Production base | `208687675ad27079f95b1b1939bc73fc8cf283e2` |
| Existing test checkpoint, directly after that base | `36e4e911ede932ffb2289ac1a3fa355a7ec85fdb` |
| Released test branch to continue | `fix/ga-3qrjkpnq-preauth-phase-tests` |
| F2 lineage | `ga-079y89se`; source remains unlanded |

The PM documentation branch starts from main. It is not the implementation
base. Do not repin or flatten the code stack or rewrite the saved checkpoint.

PM verified the checkpoint's parent, sole 199-line test-file delta and executed
source hash, then independently read its raw named results: 2 PASS, 2 FAIL,
0 SKIP. The body-stall and second-request controls pass, including raw closure
and sole-slot reuse. Both blocked-response cases fail their actual server-close
assertion at three seconds with a one-second configured deadline. Capacity
return for those failed cases remains unproven.

The architect's standard-library probe measures a separate five-second TLS
closure write after the initial write deadline, with raw close at about six
seconds when the deadline is one second. PM verified the probe source/log
hashes and read the recorded trace. That is mechanism evidence, not a project
test or project GREEN. The architect ruled the unbuffered fixture faithful;
buffered loopback TCP did not reproduce the extra wait, supporting the existing
P3 priority rather than a relaxed contract.

Project evidence is under
`.gc/artifacts/gascity/ga-3qrjkpnq/pinned-20270101T0100/`; ruling/probe evidence is
under `.gc/artifacts/gascity/ga-74ucc0oi/`, both relative to the city root.

## Sequence on the same bead

| Stage | Owner | Required output |
|---|---|---|
| Extend the existing tests | Validator | Add the silent, non-reading peer case; preserve the four existing cases; record honest baseline results and commit/release the continued test branch |
| Coordinate the pinned handoff | PM | Read the new receipt and actual lineage; arrange ordinary explicit stacked admission at the preserved source |
| Repair | Builder | Make the same cases GREEN within the ruled private boundary, then supply detecting reverted mutations and normal gates |
| Review and integration | Existing normal pipeline | Review the corrected exact head and preserve F2/publication/enablement ownership |

There is no new implementation successor. The only blocking edge is the
completed architecture decision, whose no-op outcome satisfies that prerequisite.
The origin edge to F2 is `discovered-from`, not an instruction to change its
outcome or treat its build as landed.

## Test extension before implementation

Continue checkpoint `36e4e911ede`. Add a named project integration case for a
silent peer that completes normal TLS setup, sends no HTTP request and does not
read. Require server-driven raw closure, zero occupied slots and a fresh normal
TCP/TLS peer taking the sole slot, with the existing declared bound.

Run the actual five-case baseline against unchanged pinned production. Retain
the two existing failing response-close assertions and the two passing controls.
Record the new case's observed result: the probe predicts a delay, but a faithful
project PASS is a control, not a reason to manufacture RED. Return uncertain
fixture/setup evidence to PM rather than editing production or relaxing tests.

Validator commits tests and necessary declared inputs only, then returns this
same bead to PM with `needs-pm`, a raw sling with `--no-formula --nudge`, claim
release and a notified receipt. It does not start a builder or attach a generic
main-based build molecule. PM coordinates that later admission after reading
the new exact test commit and pinned ancestry.

## Repair acceptance and limits

All five cases and existing `TestHubPreAuthTransport*` controls must pass on the
corrected project head. Preserve the unbuffered transport that actually blocks
writes, all original assertions, and the three-second outer bound. At the
one-second configured deadline, record phase/write/deadline/raw-close and slot
timestamps showing deadline-bounded termination near the configured deadline,
without the additional five-second wait. Keep the accepted body-stall control
and its existing cleanup behavior.

The slot remains occupied until the connection physically closes. Observe that
close before client cleanup, then zero slots and actual reuse. Early accounting
release and write errors alone do not satisfy the contract.

After GREEN, temporarily remove the actual guard each case depends on, capture
its intended named assertion failure, fully revert the mutation and re-run the
same final source PASS. Removing `WriteTimeout` alone need not remain the
detecting mutation if the repair gives another guard ownership of that bound.
Do not mutate authentication, trust or handshake content to obtain a failure.

Scope is pre-upgrade transport lifetime/accounting. Preserve authenticated
connections, facade exports/configuration, authentication/trust/handshake
behavior and all existing guards, including `ga-11ak0mzk`. The post-upgrade
unauthenticated-close observation is source-only and unmeasured; it remains
outside this authorization and is not claimed covered or resolved.

Use the owning `AGENTS.md`/`TESTING.md`, Bazel unit and integration boxchannel
targets, ordinary resource/isolation/admission controls, active hooks and all
applicable final gates. Record exact commits, source hashes, commands, literal
named results and durations. Compilation, setup errors, deferrals, empty filters
and SKIP do not prove RED or PASS. Earlier unrun full gates stay recorded as
NOT RUN; the standard-library probe supplies no inherited project GREEN.

Complexity has zero growth against the pinned base. A green base requires a
green canonical-merge check. Otherwise quote measured base/merge rows with none
worse and run `COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff`, requiring
its comparison header and no new/regressed row or deletion of a still-live
function. Exit status alone is insufficient. Never edit
`engdocs/complexity-baseline.json`.

Existing review `ga-9bfkjhy3` still names `208687675ad` against `13927f47be1`.
Its old-head verdict cannot establish this follow-up's GREEN, review or landing.
This disposition grants no priority, budget, round, review, signing, publication
or enablement exemption and no new standalone PR. The work bead stays open for
its normal downstream lifecycle.
