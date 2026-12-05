# Turn-bound claims — operator notes

`gc hook --claim` refuses to mint a claim that no agent turn will consume. This
page covers the two knobs and the two failure shapes an operator sees as a
result. Background and rationale: ga-fylee.

## The fences, in one paragraph

A claim is refused outright when the invocation looks like a provider callback
rather than a turn (F-A), or when the invocation has outlived its claim window
(F-B). A claim that is won but cannot be delivered — the provider closed the
tool pipe, or the compare-and-swap landed after the window closed — is released
again and reported as `bead.claim_released` (F-C). A session that acknowledges
drain gives back any `in_progress` claim it is still holding (F-D).

## `GC_HOOK_CLAIM_WINDOW` — the one tuning knob

Default **45s**. It bounds the time from `gc hook --claim` starting to a claim
mutation being allowed to run. Past it the command exits 1, emits
`execution.claim_window_expired`, and deliberately writes **no drain record** —
a spent window is a dead invocation, not an idle store.

Raise it when honest claim latency approaches the window. The alarm that tells
you to is `execution.claim_window_expired` volume: a steady stream of them with
`parent_alive=true` means real claims are being refused (raise the window, or
fix the store), while `parent_alive=false` means the claimer was orphaned by a
dead provider tool call, which is the fence working as intended.

Keep it **strictly below 90s** (`idleClaimNudgeGrace`, `cmd/gc/idle_nudge.go`).
At or above that, the idle-claim backstop can re-nudge a seat whose claim is
still running, and two live claim attempts for one seat is the state the window
exists to prevent. 90s itself is not a legal value — the bound is exclusive.

### Deploy-lane override (interim)

Cities whose observed claim latency runs 15–70s need more than the 45s default
or the fence becomes fresh-claim starvation: honest claims are refused, seats
exit 1, and the demand is re-served without ever being worked.

**75s** is the value to use. It clears the top of the observed latency band with
headroom and still leaves 15s below the backstop grace, so neither end of the
range races.

```toml
[[patches.agent]]
name = "gc.run-operator"
env = { GC_HOOK_CLAIM_WINDOW = "75s" }
```

Repeat the stanza for each role agent of the same class — the override is
per-agent, and an unpatched sibling silently keeps the 45s default.

This is **interim**. It exists because claim latency is currently dominated by
read convergence, not by real work; it retires when the binding-first read lands
(ga-4qdfn) and latency drops back under the default. Before removing it, check
that `execution.claim_window_expired` with `parent_alive=true` is at zero for
the class.

## Failure shape: a leaked marker fences the whole fleet

F-A keys on environment markers gc sets on its own callback lanes:
`GC_HOOK_CALLBACK_LANE`, `GC_MANAGED_SESSION_HOOK`, `GC_HOOK_EVENT_NAME`. They
are per-command prefixes on those lanes and are never part of a turn's
environment.

If an operator exports any of them **fleet-wide** — a shell profile, a systemd
unit, a container env — every claim in every session is refused. The symptom is
distinctive and easy to misread: workers exit **0**, report a clean drain with
`reason=non_turn_context`, and simply never pick up work. It looks like an idle
city, not a broken one.

The refusal names the offending variable on stderr:

```
gc hook --claim: refusing to claim from a non-turn context (GC_HOOK_EVENT_NAME
is set); a provider callback's result reaches no agent turn, so a claim minted
here would be parked the instant it is won
```

So the diagnosis is `env | grep -E 'GC_HOOK_CALLBACK_LANE|GC_MANAGED_SESSION_HOOK|GC_HOOK_EVENT_NAME'`
inside a stuck worker's session. Unset it there; do not add exceptions to the
fence.

## Failure shape: a released claim after a started step

`bead.claim_released` on a bead that already has `execution.step_started` is a
**compensation pair**, not a step that ran. The claim path stamps the step at
claim time and only then discovers it cannot deliver the result. Read the pair
as "no attempt happened". Anything consuming the execution event stream must
not leave such a step in flight waiting for a `execution.step_completed` that
is never coming.

## What is NOT fenced, on purpose

- **Adoption** of work the session already holds. It mints no new obligation,
  and a re-woken holder must still be able to resume.
- **`gc agent script`** deterministic executors. They claim through the raw `bd`
  binary and execute in the same process, so they have no turn to outlive.
- **`gc bd update --claim`.** Worker-pull, and no shipped prompt uses it to
  acquire work; a test pins that so it cannot silently become load-bearing
  while unfenced.

## Releasing retired and orphaned assignments

The retired-session and orphaned-pool release paths honor
`[beads].conditional_writes` (not `[beads].guarded_release`). With `auto` or
`require` on a capable store, and a release snapshot that carries a revision,
assignment release and affinity cleanup use one update guarded by that
revision. Fallback routing and detached-probe cleanup, when applicable, are
part of that same write. Such a snapshot cannot release a newer claim, even if
the assignee name has been reused. A city already running `auto` adopts this
release on upgrade. Setting `off` returns these paths to the legacy release,
along with every other conditional write.

A revision conflict leaves the assignment unchanged and is reported to the
caller. It must not count as a completed release: the same session may still
hold the work. The next tick must make a new liveness decision; the old decision
is not retried with a fresh revision. Backend failures are reported without an
unconditional retry. `require` also refuses an unsupported store. `auto`
degrades to the legacy release on an unsupported store and emits
`beads.conditional_writes.degraded` once per store, and `off` keeps the legacy
release.

The legacy paths fence on the snapshot's status and assignee, not its
revision, so they cannot tell a newer claim under a reused assignee name from
the old one. Release snapshots come from a `List`. List rows from the native
store (and from a CachingStore over it) carry the row's revision, and a legacy
row carries its real revision, 0. A snapshot at 0 is re-read live: still at 0,
the release is fenced at 0 like any other revision; off 0, the snapshot's
revision is unknown, and under `auto` and `require` the release falls to the
legacy paths. A store whose list rows carry no revision (BdStore: `bd list
--json` publishes none) lists every row at 0, so there every release of a row
whose live revision is not 0 falls to the legacy paths, and the
reused-assignee guarantee does not hold yet. Reassigning a retired session's
work to its successor always uses the legacy fence.

This guards the write, not the decision that an owner is dead. A session absent
from one city's local session store may still be alive in another city. Shared
work stores need authoritative cross-city liveness before orphan release is
safe.

## A started claim parked on a gate does not hold the ack

A seat's own drain-ack is refused while it holds an `in_progress` claim it
started (`gc runtime drain-ack` refuses; `gc hook --claim --drain-ack`
answers `action=work`, `reason=started_claim_held`). The exception is a
started claim **parked** behind a gate: a plain `blocks` dependency ties it to
a blocker its own store holds and has not closed. A step that must stop for a
person parks with

```
gc bd gate create --type=human --blocks <step-id> --reason "<what is needed>"
```

and then acks. Both doors let that ack through; the claim stays `in_progress`
and assigned to the seat. When the gate closes, assigned-work demand wakes the
seat to continue it. Both refusals name this park route.

One predicate decides "parked" for both doors, the controller's wake-side
derivation and the close side's live read: `beadHasUnmetResidentBlocksDep`.
It reads a blocks edge as bd does. An `external:` target, a target the
claim's store does not hold (a cross-prefix id, a bead relocated to a class
binding, a dangling edge) and a pinned blocker never park the claim and never
fail the read. An open gate decides whatever the edge order. A blocker read
that fails, when no edge proved the claim blocked, counts as not parked: the
ack stays refused and the error is written to stderr. On the wake side such a
failure leaves the claim unblocked and marks the pass partial, as any failed
read of that pass does.

The route serves a claim in a work store only. On a split city a formula step
lives in the class binding, and `gc bd gate create --blocks` onto it is
refused there (`judgeBdEdgeVerb`: a dependency edge across stores is never
written). So such a step cannot park this way yet. The refusal text says so,
and the seat keeps the claim as before.
