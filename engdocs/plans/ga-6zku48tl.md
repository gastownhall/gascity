# Channel queue delivery and unreachable-session reporting

Decision record: `ga-6zku48tl` · Default-enablement gate: `ga-11ak0mzk`
Architect disposition: mail `gcg-61376513` and the decision record's D1-D3/V1-V4
Planning date: 2026-12-31 · Priority: P2

The architect identified a source-derived gap in queued nudge delivery when
the runtime channel is enabled with the default dispatcher. Sidecars lack
the hub, the controller dispatcher runs only in supervisor mode, and an
in-pod drain reads its own queue copy. This delivery hypothesis has not been
measured. Its required RED-first check can refute it and stop implementation.

The same disposition addresses sidecar request traffic during failed
observations and read-time reporting of an unreachable active session as
asleep. It is one combined implementation scope, as the architect requested.
It gates enabling the channel by default; it adds no blocker to current P2
ordinary review or merge, where the channel remains opt-in.

## Evidence and uncertainty

- The retained 65.1-second window contains 900 per-session LISTs from gc and
  35 additional diagnostic-probe requests, rather than 935 workload requests.
  The five sidecars' attribution follows selectors, cadence and process
  census; the audit log does not identify the requesting process itself.
- The 90-second channel-on idle block had no sidecars. It is not the required
  same-window channel-off/SPDY control, which remains part of V3.
- The architect traces asleep to read-time enrichment, with no observed
  reconciler transition to asleep. The stored row was not captured during
  that window; queued-item fate, hybrid behavior, and channel dispatcher
  delivery remain unmeasured.
- The interim configuration recommendation is to set
  `[daemon] nudge_dispatcher="supervisor"` when opting into the channel.
  This is expected to work from source, not a measured lane result. It is
  review/operator context, not authorization to modify the frozen P2 head.

## One work package

| Bead | Scope | Route | Source |
|---|---|---|---|
| `ga-6i8k0juq` | Author the RED-first proof, then implement and verify D1-D3 on this same bead | `needs-tests` to gascity/validator, then the same bead to builder | Corrected P2 H, `13927f47be19470da9e04e4d7a985f99509f0998` |

No separate F4, F5, tests-successor or duplicate implementation bead is
created. The validator-to-builder handoff changes the stage of this one
scope. The child has `discovered-from:ga-6zku48tl`, a reference to the existing
enablement gate, and an exact `base_ref`/`base_commit` pin.

Local verification found H at
`feat/ga-98y5hcwj-runtime-channel-p2-acceptance`; it is not an ancestor of the
last-fetched `origin/main` (`fcd6c055e8f`). The child forks a separate work
branch from H. It must not edit the accepting branch, select a moving tip,
flatten to main after an admission refusal, or transfer af4/H evidence to
its new fix head. A later P2 landing requires explicit verification of the
new base under the existing publication limits.

## Acceptance

1. **V1, before implementation:** on exact P2 H, channel on, dispatcher
   unset, queue follow_up for an idle holder. Retain non-delivery after two
   configured patrol intervals and the sidecar's runtime-unavailable
   evidence. If delivery occurs, stop and return the same scope to the
   architect; do not force the source-derived hypothesis to fit.
2. **D1/V2:** a non-empty resolved endpoint selects the existing supervisor
   dispatcher, with the environment overriding TOML. Both sidecar launch
   paths stop launching pollers. Explicit legacy plus enabled channel
   refuses city start and names both keys. No-channel behavior stays as-is.
   GREEN delivers exactly once within one patrol interval, with no poller
   in the census and no controller pods/exec. Unit proofs cover both start
   paths and both activation mechanisms.
3. **D2/V3:** consecutive observation errors double the existing poll
   interval, cap at 30 seconds, and reset on success. With five channel pods
   remaining after channel shutdown and items queued, at most six rounds
   per sidecar occur over 65 seconds. Record the same-window channel-off
   SPDY control in the same run, separating diagnostic and workload traffic.
4. **D3/V4:** unreachable plus stored active reports active with
   running=false; a definitive stopped answer reports asleep. Confirm false
   IsRunning through the architect's specified liveness observation path.
   Neither read writes state or adds a wire field. The real hub-off API
   reading must retain active. Existing boolean/best-effort contracts remain.
5. Retain exact source/image/configuration and raw proof for all required
   lane and unit results. State remaining uncertainty explicitly. Required
   Bazel, integration/acceptance, owning-boundary and API/dashboard checks
   accompany the implementation. Complexity has zero growth against the
   pinned gate base under the full rule; this work never edits
   `engdocs/complexity-baseline.json`.

The child contains the full architect-defined Build scope and verification
matrix. The PM selects neither a new delivery API nor a different state
machine. The architect explicitly rejects sidecar hubs, SPDY fallback for
channel pods, a new delivery API, a new wire field, and store-state writes.

## Gate, handoff and limits

The existing same-store graph is retained and extended only under enablement:

```text
ga-11ak0mzk  default enablement
   +-- waits on ga-60g35nad  image-group decision and correction
   +-- waits on ga-6zku48tl  this decision/landing record
                    +-- waits on ga-6i8k0juq  combined D1-D3 scope
```

Keep `ga-6zku48tl` open, unassigned, unrouted and labelled `parent-record`
after handoff. Its named exit is actual correction landing plus V1-V4
evidence, not test authoring, build closure, or a route/readiness receipt.
No new edge is added to `ga-38jje5k2`, `ga-98y5hcwj` or the current review.
The separate image correction still waits for P2 landing as already ruled.

New proof uses a restricted disposable lane and product pod builder. The
architect's correction in `gcg-61447169` supersedes the older cwd-only
workaround: inherited GC_CITY selectors can still select another city and
repoint its bd wrapper into private GC_HOME. Clear the environment with
`env -i`, allowlist PATH plus private HOME/GC_HOME, and name the disposable
city with `--city` on every gc command using that private home. Start with
`gc start --foreground --city <disposable-city>`; a positional city is not
the operating workaround. Keep binary/cwd outside every city and retain
no-open/no-mapped-production-file and no-foreign-log-scope evidence for each
relied-on reading. Follow TESTING.md resource/admission rules and clean up
only owned lane processes. No production store experiment or accepting-head
change is commissioned. This recipe correction supplies no V1 result.

The wallet/publication pause remains: local commits and internal handoffs
only; no GitHub, fetch, push, PR or deploy. A refused admission stays refused.
In particular, a stacked build's budget deferral needs a later authorized
PM re-dispatch; it must never be flattened to main or retried as an exception.
The plan branch used the normal freshen with network budget zero.
