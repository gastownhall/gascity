# F7: Raw herdr activity and event contract decisions

Work `ga-8yic28h4`, P2 bug, programme `gm-cq7md9`. Decision condition
`ga-35hcjnjp`. This plan records the architect's proposal and the approvals
still required. It authorizes no test, implementation or live experiment.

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
inputs; PM has not adopted the weaker contract or lifted the authoring stop
`gcg-25416705`.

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

## Explicit decision request

The mayor is the recorded decision owner. An operator-reserved amendment
requires the operator's direct authority, relayed with its source quoted.
No reply or silence is interpreted as approval.

| Item | Concrete choice and consequence | PM recommendation |
| --- | --- | --- |
| D-F7-4: Raw terminal frames | Architect option A keeps Raw exit/closed frames unattributed. Original R3/R4 retain owned status positives but change exit legs to empty session. A Raw unplanned death receives no immediate attributed poke; the existing resync/patrol discovers it. This changes the promised exit-attribution positive. | Approve the narrow A amendment explicitly while retaining fail-closed ownership. Do not describe a 30-second default patrol as an end-to-end latency bound. |
| D-F7-5: status replay | The proposed fresh proof still accepts an earlier occupant's status frame if a pane id is reused within one server lifetime and that frame is replayed or delivered late after the current root starts. Both conditions together are unproven; current ownership alone cannot date a frame. Accepting it is a new wrong-session exception under D-F7-3. | Keep the existing no-transfer criterion until the mayor explicitly decides otherwise. Request an explicit accept/reject; PM grants no exception. A rejection returns the same bead for a revised architectural proposal. |

PM accepts the additional frame-proof effort conditionally within the existing
three-file envelope after an approved event contract. This is an effort
disposition, not a third mayor approval. It adds one uncached
`pane process-info` per status frame of an attributed Raw candidate, bounded
by the existing event-operation timeout. Failure retires the fill and arms
one debounced relist. Require call-count, duration, timeout, unknown and
starvation observations in authorized validation. No throughput, CPU, fleet
cap, timing PASS, new resource allowance or lab authority is implied.

Architect option B requests a future owned-lab observation of reuse, event
order, exited-pane process info and replay. It carries no execution grant;
one observation cannot establish a universal ordering guarantee. Option C
uses the last successful proof for exit attribution and reopens the
wrong-session window already rejected by D-F7-3; PM does not recommend it.

## Proposed work envelope, conditional on the ruling

Keep one implementation scope on `ga-8yic28h4`. No parallel test/build bead
or duplicate F6 identity implementation is created.

| Boundary | Architect proposal from NOTE 6 |
| --- | --- |
| `panebinding.go` | Pure candidate/name-precedence checks plus F6's read-only owned-incarnation proof, shared by activity, both listings and the status-frame gate. |
| `activity.go` | Fresh sidecar snapshot and ownership proof for seed and polls; no frame gate or proof cache. |
| `events.go` | Candidate fills and an injected bounded proof. Status attribution requires the post-frame proof. Other Raw frame kinds remain unattributed under proposed option A. A failed status proof retires the fill and requests one relist. Named behavior stays as it is. |
| Tests and guidance | One new herdr test file, generated BUILD synchronization, and the existing herdr design note. NOTE 6 provides the detailed map. |

The proposed map preserves R1/R2, G1-G5, named/unbound controls, ownership,
listing-race, stale-sole-claimant and hang checks. It amends R3/R4 exit legs
only if D-F7-4 is approved. New frame cases cover reuse without lifecycle
hints, rebound/cleared sidecars, replayed terminal frames preserving a live
fill, status proof per frame, recovery and stalls. NOTE 6 names 25 compiling
post-GREEN mutants: 14 preserved and 11 new. These are required future
experiments, not completed kills. Any different decision requires the
architect to revise this map before validator handoff.

An extra production file, exported surface, provider interface, event kind,
configuration, memo/cache, consumer change or side effect needs a concrete
scope proposal. PM chooses no replacement algorithm and creates no speculative
pump or upstream-transport work.

## Dependencies, release and validation

`ga-35hcjnjp` is an open, unassigned, unrouted same-store decision record;
the F7 source has a real blocking edge to it. It is never slung. The mayor
returns explicit dispositions by mail to `gascity/pm --notify`. PM reads the
ruling, records its exact authority, updates this plan, and closes the
condition only when both acceptance dispositions are explicit. PM releases
the source claim while waiting, preserving its `needs-pm` label and route.

F6 actual-main landing remains a separate prerequisite for any F7 RED/build.
Tracker `ga-chydi5kl` already records that landing condition. F6
`ga-bfxv8q21` currently reads closed with `gc.work_outcome=blocked`; neither
that closure nor its candidate commit proves landing. At the surveyed main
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
Capture actual sidecar/list tab-id correspondence there. Lab operations need
their separate fresh mayor execution window, ownership checks and existing
backstop/teardown authority. No native Windows, live herdr, main-city action,
cutover, new lab window or F6 gate change is authorized by this decision plan.
