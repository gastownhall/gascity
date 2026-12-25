# Wisp Backpressure

Gas City can cap how many wisps are live at once. When the cap is reached,
the controller's order dispatcher defers due formula orders until a wisp
finishes.

## Why Backpressure Matters

A city with many formula orders can pour dozens of wisps in a short window,
for example at cold start when every cooldown order is overdue. Without a
bound, a burst of work can exhaust API rate limits, saturate the bead store,
or starve other workloads sharing the same rig.

Backpressure answers the question "how many wisps can run at once?" at the
city level, independently of per-agent `max_active_sessions`.

## Configuration

In `city.toml`:

```toml
[daemon]
max_concurrent_wisps = 10   # positive integer; omit or set to 0 for unlimited
```

| Value | Effect |
|---|---|
| omitted | Unlimited, no backpressure (default) |
| `0` or negative | Same as omitted: unlimited |
| `N > 0` | Defers due formula orders while `live >= N` |

## Semantics

- The cap is checked in the order dispatcher's fire loop, after an order is
  due and has cleared its own open-tracking and open-work gates, and before
  its tracking bead is written. A deferred order writes nothing, stays due
  and is considered again on a later orders pass.
- The live count is read once per pass, and only when a formula order reaches
  that point. Every formula order the pass launches is added to the count, so
  a burst of due orders in one pass cannot overshoot the cap.
- A formula dispatch from an earlier pass that has not finished pouring holds a
  slot too, because its wisp may not be in a store yet. A pour that finishes
  while the count is being read may briefly be counted twice, which delays an
  order but does not exceed the cap.
- A wisp is live while its root is open (`open` or `in_progress`) and, for a
  molecule or workflow root, while its subtree still has open work. This is
  the rule the open-work gate uses (`wispRootHasOpenWork`); a molecule root
  whose steps have all closed is orphan state that the wisp GC closes, and it
  does not hold a slot.
- Roots of every shape the wisp GC owns are counted: `type=molecule`,
  `gc.kind=wisp`, `gc.kind=workflow` and graph.v2 roots.
- On a split city the count reads the graph binding, which holds every
  graph-class wisp. On a single-store city it reads the city store and every
  unsuspended rig store. A v1 poured molecule poured into a rig work ledger on
  a split city is not counted: that would put a work-ledger read on the
  runtime plane.
- If the count cannot be read, the pass defers its formula orders rather than
  exceed a ceiling it cannot check, and logs the error. On a single-store city,
  one unreadable unsuspended rig store can therefore defer formula orders
  city-wide.
- Wisps already running when the cap is set or lowered are not killed.
- Exec orders pour no wisp and are never held back. Manual `gc order run`,
  webhook-triggered orders and `gc sling` are operator- or caller-driven and
  are not held back either.

Each pass that defers orders logs one line naming the cap, the live count and
a sample of the deferred orders.

## Relationship to Other Limits

| Setting | Scope | What it limits |
|---|---|---|
| `max_active_sessions` | Workspace / rig / agent | Any session (interactive + wisp) |
| `daemon.max_wakes_per_tick` | Controller tick | Sessions started per tick |
| `orders.max_dispatches_per_tick` | Orders pass | Clock-driven orders started per pass |
| `daemon.max_concurrent_wisps` | City | Formula orders started while wisps are live |

`orders.max_dispatches_per_tick` and `daemon.max_concurrent_wisps` compose: a
formula order fires only when both allow it. The per-pass budget spreads
clock-driven orders across passes and does not ration due condition orders;
the wisp cap applies to every formula order, condition orders included. An
order the wisp cap defers spends none of the per-pass budget, so the budget
goes to orders that can fire (exec orders, for example). The deferred order
stays due, but the rotation cursor can move past it when a later order fires.

## Implementation

| Artifact | Purpose |
|---|---|
| `internal/config/config.go` | `DaemonConfig.MaxConcurrentWisps`, `WispBackpressureEnabled`, `ShouldThrottleWisps` |
| `cmd/gc/order_dispatch_wisp_cap.go` | The per-pass cap (`orderWispCap`) and the live-wisp count |
| `cmd/gc/order_dispatch.go` | The count's store set, and the check in `fireCandidate` |
