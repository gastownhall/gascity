# F7: Raw herdr activity and status ownership

Work `ga-8yic28h4`, P2 bug, programme `gm-cq7md9`. This revision records
PM's acceptance of architect NOTE 7, written at 07:49Z on December 6, 2026,
under the existing mayor rulings. It grants no test, implementation or live
execution start. Actual F6 landing remains the next prerequisite.

## User outcome and acceptance

Raw-launched agents appear in herdr without a registry name. Gas City's
activity poll and both event-list sites skip them. F7 restores the activity
and status signals needed by the idle ladder and progress checks while
preserving session ownership.

Mayor `gcg-25458689`, D-F7-3=A, retains the original no-transfer criterion:
stale, cleared, recycled or ambiguous bindings must never transfer activity
or events to another session. Even a bounded wrong-session window needs a
new explicit decision. Mayor `gcg-25596929` subsequently decided:

| Decision | Required result |
| --- | --- |
| D-F7-4=A, approved narrow amendment | Raw `pane_exited` and `pane_closed` frames carry an empty session. Owned status positives remain. Raw deaths receive no immediate attributed poke; existing resync and patrol supply recovery. No end-to-end latency bound is promised. |
| D-F7-5, rejected residual | There is no allowance for another occupant's replayed or late status frame to acquire the current session. An absent present consumer or inherited named-pane exposure supplies no exception. |

Decision records `ga-dpzn57px` and `ga-35hcjnjp` are closed on those actual
rulings. Their closures release decision coordination, not code-start gates.
The mayor owns these amendments; the operator retains the D7 cutover.

## Architecture disposition

Architect NOTE 7 / REVISED STATUS-LIFETIME CONTRACT answers the requested
single revision. PM accepts its section 3 contract and section 6 map as
meeting the mayor's permitted proof form (a), with the version obligations
below. This accepts the architect's proposal against the requirements; it
introduces no replacement mechanism or wrong-session exception.

The proof is pinned to herdr 0.9.5, commit
`2ecf19a92fc3a7fff75b6ce3655ef04f4625ec01`. The architect records:

- At subscription acceptance, the event cursor excludes earlier history;
  the initial listing proof precedes that subscription. Source anchors are
  `src/api/server.rs:914-985`, `src/api/subscriptions.rs:108-121`, and the
  same tag's `socket-api.mdx:793-794` and `812-813`.
- Public pane numbers are not reissued within a server lifetime, with
  anchors in `src/layout.rs`, `src/workspace.rs` and `src/persist/restore.rs`.
  A pane can nevertheless acquire a successor root. The separate first-root
  argument is conditional on first-root binding; it is not an unconditional
  guarantee for adopted or respawned panes.
- A fresh proof after each candidate status frame must still find the
  recorded root as the pane's current root. Failure leaves the session
  empty and retires the candidate. The listing proof alone never attributes
  a frame. NOTE 7 explains why the subscription fence closes the late-frame
  case on the pinned version.

These are the architect's source findings, not independent PM live results.
The old 0.7.3 replay comment, an owned fake, and a skipped live canary are
not proof of the pinned transport invariant. A future version that breaks
the required invariants returns through PM before validation or cutover;
it receives no residual allowance from this plan.

## One scope, one bead

The same `ga-8yic28h4` remains the eventual test-first implementation scope.
Do not create a second build bead or duplicate F6's identity implementation.
NOTE 7 supersedes earlier notes only where it explicitly says so; its full
case and mutation map remains on this bead for validator and reviewer use.

| Boundary | Accepted architect scope |
| --- | --- |
| `panebinding.go` | Pure V1-V4 candidate checks and name precedence; consume F6's read-only owned-incarnation verdict as V5. No binding clear, reap or other ownership-proof side effect. |
| `activity.go` | Fresh sidecar snapshot and ownership proof for seed and polls, preserving idle behavior. No frame gate or proof cache. |
| `events.go` | Only the initial listing opens candidate fills, before subscribe. Relist decides whether a fresh cycle is needed and never opens fills in place. Named entries retain precedence. Each candidate status frame requires one fresh bounded proof. Failure retires the fill, clears its subscribed entry and requests the existing debounced relist. Other Raw frame kinds remain unattributed. |
| Tests and guidance | One new herdr test file, generated BUILD synchronization, and the existing `internal/runtime/herdr-provider-design.md`. No public docs change in this implementation slice. |

The proposed best-effort stderr retire diagnostic is **excluded**. Its
absence changes no attribution or test criterion. Authorized observations
use the existing request/exec logs, wrapper results and resync/reconnect
behavior identified in NOTE 7; this plan adds no logging surface.

An additional production file, exported surface, provider interface, event
kind, configuration, memo/cache, consumer change or side effect requires a
concrete scope proposal. The optional production version gate and a
doorbell-based event redesign are not approved.

## Acceptance and evidence map for eventual handoff

1. Preserve R1/R2 owned activity and idle positives, G1-G5, original named
   and unbound controls, the six existing guards, and the ownership,
   listing-race, stale-sole-claimant and hang checks. R3/R4 retain owned
   status positives; their exit legs assert an empty session and no proof
   call. Relist recovery opens the new fill through a fresh cycle.
2. Cover a changed root without a lifecycle hint, gone pane, rebound or
   cleared sidecar, late delivery, proof error and timeout. Each negative
   status frame stays unattributed and retires its fill; a later frame
   causes no further exec until a fresh cycle reopens it. Sidecar keys
   survive, and call logs show no close, kill or send-keys side effect.
3. Preserve positive recovery to the new sole owned claimant. Prove the
   initial ownership check precedes subscription, a failed relist proof
   causes no reconnect, and retirement clears subscribed state so recovery
   re-proves and opens the new fill only in the next cycle. Named frames
   incur no new proof call. Terminal/detected frames remain unattributed
   and do not retire a valid fill.
4. NOTE 7 names the future test cases X1-frame, F1-F3 and FN1-FN3, amended
   R3/R4/O7, and 28 proposed compiling post-GREEN mutants: 14 preserved,
   Q1-Q11 retained, Q12-Q14 new. N6/N7 remain superseded. The unobservable
   in-place relist mutant is not a required kill; exactly one fill-write
   site remains a reviewer structural check. None of these is a completed
   RED, GREEN or mutation result. A compile failure or stub RED is no kill;
   each required mutant needs its own literal named failing test.
5. Eventual code validation uses the named Bazel cases with literal PASS
   evidence, the whole herdr target, default-config nogo build, applicable
   integration tier, BUILD synchronization and `make check`. No counted
   resource is added in the new test file. A zero-match or skipped test
   proves nothing about its behavior.
6. Preserve **zero complexity growth against the pinned base**. If that
   base's complexity check is green, the canonical merge must pass it.
   Otherwise record base and merge rows with none worse, and inspect
   `COMPLEXITY_BASE_REF=<base> make complexity-diff` for no new/regressed
   row or deleted still-live function. A measurement failure is not
   evidence. Never edit `engdocs/complexity-baseline.json` in this feature.

## Version maintenance and D7 brief

The existing herdr design note must record the vetted version, source
anchors, subscription fence and status-proof contract. Before the recorded
validated version in `docs/reference/herdr-provider.md` changes, reread
those anchors at the proposed tag and require an actual live canary result
for that version. A canary observation supplements the source proof;
it does not establish a universal invariant alone.

`TestRawStatusLifetimeCanary` is opt-in. Normal Bazel lanes that skip it
provide no live evidence. NOTE 7's `make test-herdr-live` is currently a
Go-native recipe; it is not an instruction or exception for an agent to
run Go-native tests on this Bazel host. The separate authorized live
validation owner must record the permitted runner, exact version and
literal executed cases before claiming evidence. No live run is granted
by this plan.

The operator's D7 brief must carry all four items:

- Raw exits/closed frames are unattributed. Recovery uses resync or patrol,
  with no promised end-to-end latency bound; default intervals are not one.
- Name herdr 0.9.5 and its exact source commit. A different version requires
  the source reread and actual canary evidence before cutover.
- P10 lab Phase C captures actual sidecar/list tab-id correspondence.
- Authorized frame-proof observations record call count, duration,
  timeouts, unknown outcomes, frame-loop lag, lost-event/resync counts and
  cycle restarts after retirement. One fresh proof per candidate status
  frame is an effort disposition, not a throughput, CPU, timing PASS,
  fleet cap or new resource allowance.

## Start gate and coordination

The architecture revision is accepted, but authoring stop `gcg-25416705`
remains until actual F6 W1-W3 and an explicit PM validator handoff. Attach
the existing same-store `ga-chydi5kl` actual-main condition to this bead.
Keep F7 open, unassigned and in PM intake behind that dependency. It is
future work waiting on a prerequisite, not a completed parent record.

At preparation, current main is
`1039137828181e62ab15eb165894aab4a69e7d31`. F6 build `ga-bfxv8q21`
is closed with outcome `blocked`; review `ga-4hwn39d9` is open at candidate
`e18412e91da83b7afcafbe7c167d6b8ebdcdd0bf`. Neither state proves landing.
PM owns release of `ga-chydi5kl` only after actual landing ancestry,
required non-test ownership symbols and literal named Bazel PASS evidence
for F6 binding, unknown and restored-shell guards (W1-W3). Recheck on the
eventual exact base before routing this same F7 as `needs-tests`.

Forward NOTE 7 section 3.6's pre/post-launch root-pair question to F6's
current owner as a nonblocking coordination question. It grants no F6
candidate edit, extra round or new implementation scope. The first-root
fallback is not required to replace the accepted subscription proof.

After all start conditions hold, normal admission, budget and rounds apply:
validator RED hands this same bead to builder GREEN. No validator or
builder is queued by this plan. P10 still requires actual merge,
deployment and separately authorized lab Phase C. No native Windows,
live herdr, main-city action, lab window or cutover authority is added.
