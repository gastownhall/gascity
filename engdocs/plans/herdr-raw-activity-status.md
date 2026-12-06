# F7: Raw herdr activity and event contract decisions

Work `ga-8yic28h4`, P2 bug, programme `gm-cq7md9`. Decision condition
`ga-35hcjnjp`. This plan records the mayor's two decisions and the concrete
architecture revision now required. It authorizes no test, implementation
or live experiment.

## User outcome and current disposition

Raw-launched agents detected by herdr appear without a registry name.
Gas City's activity poll and both event-list sites skip them. Their sessions
therefore lack the activity signal needed by the idle ladder and progress
checks. F7 should restore that signal while preserving session ownership.

Mayor ruling `gcg-25458689`, D-F7-3=A, retains the original no-transfer
acceptance: stale, cleared, recycled or ambiguous bindings must never transfer
activity or events to another session. Even a finite wrong-session window
needs a new explicit decision. Earlier condition `ga-dpzn57px` is closed on
that ruling and is not reopened for the new proposal.

The architect returned this same bead at 05:14Z on December 6, 2026. Its
durable NOTES 1-6 contain the evidence, both-site walk, case table K1-K13,
terminal-frame correction and bounded test/mutation map. NOTE 6's revision
supersedes NOTE 5's verdict split and separate breaker. These are proposal
inputs. Mayor `gcg-25596929` approves the narrow terminal-frame amendment
and rejects the status-replay exception. The authoring stop `gcg-25416705`
remains until a compliant design and the actual start conditions hold.

## Evidence and its limits

PM inspected the following at freshly fetched main
`cef6ca2d74710a1017b5210ef664b8f859ac20c5`:

- `internal/runtime/herdr/panebinding.go` describes shell-mode panes as
  dying with their command. The architect reasons that a subsequent proof
  cannot distinguish the owner's legitimate terminal frame from a replacement
  occupant's terminal frame when both current panes are gone. Exact live
  removal and event ordering remain unobserved.
- `internal/runtime/herdr/events.go` documents backlog replay of closed and
  detected frames, with no frame id, sequence or timestamp for filtering.
  Replay of a status frame and pane-id reuse within one server lifetime
  remain unproven. Their conjunction is a possible wrong-session status case.
- `cmd/gc/session_event_pump.go` immediately pokes attributed exit/closed
  events and drops unattributed deaths. Polling or a later resync supplies
  recovery. The architect's inventory reports no consumer of the session
  field on status events; this reduces present impact, not the contract gap.
- `internal/runtime/session_events.go` describes level-triggered hints and
  advises broad reconciliation for unattributed lifecycle events. The pump's
  deliberate drop is an existing behavior difference outside F7's envelope.

The checkpoint and subsequent notes are source evidence, not lab, native,
RED/GREEN, mutation or timing results. The investigator's earlier prototype
and Go-native repro packet remain references; validator Bazel evidence must
be produced independently after authorization.

## Verified mayor decisions

PM read mayor `gcg-25596929` in full and matched it to request
`gcg-25592833`, condition `ga-35hcjnjp` and plan commit `1db5f9a97ea`.
The mayor explicitly identifies this narrow amendment as mayor-owned,
quoting the operator's standing authority: "you approve things that manage
the city. escalate if you're really not sure". The operator-reserved D7
cutover remains separate.

| Item | Concrete consequence | Disposition |
| --- | --- | --- |
| D-F7-4: Raw terminal frames | Raw exit/closed frames stay unattributed. R3/R4 retain owned status positives and change exit legs to empty session. An unplanned Raw death receives no immediate attributed poke; existing resync/patrol supplies recovery. Ownership stays fail-closed. | APPROVED option A as a narrow amendment. The D7 cutover brief must plainly state that Raw exits are not attributed. No plan, documentation or cutover brief may describe the default 30-second patrol as an end-to-end latency bound. |
| D-F7-5: status replay | The proposed fresh proof can still accept an earlier occupant's status frame if a pane id is reused within one server lifetime and the frame is replayed or delivered late after the current root starts. The conjunction is unproven; current ownership alone cannot date a frame. | REJECTED. Original no-transfer acceptance remains unchanged for status frames. Neither an absent present consumer nor an inherited named-pane exposure authorizes extending that exposure to F7. |

PM accepts the additional frame-proof effort conditionally within the existing
three-file envelope after an approved event contract. This is an effort
disposition, not a third mayor approval. It adds one uncached
`pane process-info` per status frame of an attributed Raw candidate, bounded
by the existing event-operation timeout. Failure retires the fill and arms
one debounced relist. Require call-count, duration, timeout, unknown and
starvation observations in authorized validation. No throughput, CPU, fleet
cap, timing PASS, new resource allowance or lab authority is implied.

Option B's lab observation is not authorized and one observation cannot
establish a universal ordering guarantee. Option C's last-proof exit
attribution remains rejected because it reopens wrong-session transfer.

## One concrete architecture revision

Return the same `ga-8yic28h4` to the architect for one written proposal,
not a new survey. The mayor offers two forms of evidence as guidance, not
approval of an algorithm:

1. Prove from pinned herdr source that pane ids cannot be reused within one
   server lifetime, or that status frames cannot be replayed or delivered
   after a later occupant starts. Name the source revision, the invariant
   and how the plan preserves it when the herdr version changes.
2. Give a contract that holds or drops a status frame whose placement in
   the current occupant's lifetime cannot be established.

The deliverable updates the bounded file/test/mutation map and names the
evidence that closes the reuse-plus-replay counterexample. Keep meaningful
owned-status positives, seed/idle behavior, both listing sites, name
precedence and the original controls. Raw terminal legs use the approved
empty-session result. If neither form fits the envelope, return one concrete
scope/contract proposal with its counterexample and tradeoff. Any remaining
wrong-session status allowance needs a new explicit decision with proof.
PM selects no mechanism and authorizes no lab, source edit or test authoring.

## Work envelope awaiting the revised map

NOTE 6's status gate is not approved as a complete design because D-F7-5
rejects its residual. The table below records its boundaries for the
architect's revision; it is not permission to implement that rejected gate.

Keep one implementation scope on `ga-8yic28h4`. No parallel test/build bead
or duplicate F6 identity implementation is created.

| Boundary | Architect proposal from NOTE 6 |
| --- | --- |
| `panebinding.go` | Pure candidate/name-precedence checks plus F6's read-only owned-incarnation proof, shared by activity, both listings and the status-frame gate. |
| `activity.go` | Fresh sidecar snapshot and ownership proof for seed and polls; no frame gate or proof cache. |
| `events.go` | Candidate fills and an injected bounded proof. Status attribution requires the post-frame proof. Other Raw frame kinds remain unattributed under proposed option A. A failed status proof retires the fill and requests one relist. Named behavior stays as it is. |
| Tests and guidance | One new herdr test file, generated BUILD synchronization, and the existing herdr design note. NOTE 6 provides the detailed map. |

The proposed map preserves R1/R2, G1-G5, named/unbound controls, ownership,
listing-race, stale-sole-claimant and hang checks. D-F7-4 authorizes the
R3/R4 exit-leg amendment. New frame cases cover reuse without lifecycle
hints, rebound/cleared sidecars, replayed terminal frames preserving a live
fill, status proof per frame, recovery and stalls. NOTE 6 names 25 compiling
post-GREEN mutants: 14 preserved and 11 new. These are proposed future
experiments, not completed kills. The architect must account for retained,
superseded and newly needed cases in a revised map around the retained
status no-transfer criterion before validator handoff.

An extra production file, exported surface, provider interface, event kind,
configuration, memo/cache, consumer change or side effect needs a concrete
scope proposal. PM chooses no replacement algorithm and creates no speculative
pump or upstream-transport work.

## Dependencies, release and validation

`ga-35hcjnjp` records both explicit rulings. The mayor authorizes PM to
close it on the verified read; the plan must first be committed and verified
clean. This releases decision coordination only. The source returns open,
unassigned and labeled `needs-architecture` to `gascity/architect` for the
single revision above, with route and claimability read back independently.
The condition stays unrouted and is never slung. Earlier `ga-dpzn57px`
remains closed on D-F7-3; neither closure authorizes test/build work.

F6 actual-main landing remains a separate prerequisite for any F7 RED/build.
Tracker `ga-chydi5kl` already records that landing condition. F6
`ga-bfxv8q21` read closed with `gc.work_outcome=blocked` during the decision
packet's preparation; neither that closure nor its candidate commit proves
landing. At the surveyed main
the required F6 symbols are absent. PM rechecks W1-W3 on the eventual exact
base: actual landing ancestry, the required non-test ownership symbols, and
literal named Bazel PASS evidence for F6's binding/unknown/restored-shell
guards. Reuse the same-store landing record before eventual validator
handoff; do not block architectural clarification on a build-only edge.

Only after the explicit contract, corrected map and actual start conditions
hold may the same F7 become `needs-tests` for validator RED, then
`ready-to-build` for builder GREEN. Normal admission, budget, rounds and
priority remain in force. Claimability requires the target's own
`ready-visibility` check; a sling or route alone proves none of it.

Eventual code validation uses Bazel: the focused named cases, whole herdr
target, default-config nogo build, required applicable integration, BUILD
synchronization and `make check`. A filtered zero-match or skipped test is
not evidence. Preserve zero complexity growth against the pinned base:
if the base check is green, the canonical-merge check must pass; otherwise
record base/merge rows with none worse and inspect
`COMPLEXITY_BASE_REF=<base> make complexity-diff` for no new/regressed or
deleted still-live function. Measurement failure proves nothing. Never edit
`engdocs/complexity-baseline.json` in this feature.

P10 still requires actual merge, deployment and authorized lab Phase C,
including idle-timeout behavior and the programme's progress observation.
The D7 cutover brief must state plainly that Raw exits are not attributed.
Capture actual sidecar/list tab-id correspondence there. Lab operations need
their separate fresh mayor execution window, ownership checks and existing
backstop/teardown authority. No native Windows, live herdr, main-city action,
cutover, new lab window or F6 gate change is authorized by this decision plan.
