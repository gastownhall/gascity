---
title: "Session Reconciler v2"
---


> Last verified against code: 2026-12-05

## Summary

The v2 session reconciler replaces the legacy tick reconciler, the one
function that reads every store and decides every session on each
controller tick. v2 is a planner: one goroutine runs passes that gather the
city's inputs once, decide every session row and the city-wide allocation
from them, admit the intents within caps and backoffs, and hand each
admitted intent to an effect that writes or acts on its own, fenced
([Model: the planner](#model-the-planner)).

This page describes what is on main:

- **v2's effects are real.** The cutover (C9) made the planner submit what
  admission lets through (`v2EffectsReal`), and its effects registry covers
  start through stop, drain, close and rollback.
- **v2 is the default.** An unset `session_reconciler` resolves to v2,
  falling back to legacy from config alone when a legacy hold applies
  ([Admission](#admission)).
- **The O6 boot fallback.** A default v2 whose boot store checks would
  refuse the city boots legacy instead, once, and says so
  (`cmd/gc/reconcile_boot_fallback.go`).
- **Legacy remains only for holds and pins.** A city runs legacy because
  config holds it there, or because it pins `legacy`. Each hold has an ID,
  doctor and the boot log report it, and a pin that no hold, and no store
  state v2 would refuse, needs warns that legacy is deprecated
  ([Legacy retirement](#legacy-retirement)).

This page also imports the A1-A17 guarantees into the repository
([Guarantees](#guarantees-a1-a17)).

## The switch

`[daemon] session_reconciler` selects the reconciler. It accepts:

- unset (the default): `v2` when the city can run it, else `legacy`
  (mc-dpo2b; see [Admission](#admission)).
- `legacy`: the tick reconciler.
- `v2`: the planner ([Model: the planner](#model-the-planner)).
- `off`, `auto` and `require`: the gc-enterprise spellings. They are
  deprecated aliases for `legacy`, and each one loads with a non-fatal
  warning.

The controller resolves the mode once, at boot (`latchReconcilerMode`,
`cmd/gc/reconcile_mode.go`), in `newControllerWiring`
(`cmd/gc/reconcile_wiring.go`). Both entry points (`gc start` and the
supervisor) call it before the controller socket starts. The latched mode
never changes for the life of the process. When a reload finds a different
value on disk, it warns once per transition ("pending restart") and keeps
running the latched mode. An unknown value refuses to start the city.
`runsV2()` is the single predicate every v2 branch reads. The controller's
`identify` socket reply names the latched mode, and `gc runtime drain`,
`drain-ack` (`gc hook`'s drain-ack among them) and `undrain` follow it
(`cityRunsV2`), so a config edit cannot split them from the running
reconciler before restart. A controller whose `identify` reply parses
without the field predates it and the v2 default, so it is read as legacy
unless the config sets `session_reconciler = "v2"`. When no `identify` reply
parses (no controller runs, or only the `ping` fallback answers, as it does
for a current controller that missed the identify deadline), they fall back
to the config's resolution. `gc hook` asks only when it prints
the drain-pending hint, so a claim makes no socket call.

### Admission

Since the cutover (C9), a city that selects `v2` latches it from config,
and its passes act. The latch still refuses v2 when the composed config
enables a feature v2 defers (`v2LatchRefusals`: `depends_on`,
`max_session_age`, chat auto-suspend, an unadmitted runtime), and a city
whose class stores fail C0.7 does not boot. An explicit `v2` that is
refused never falls back to legacy: set `session_reconciler = "legacy"`.

v2 runs on tmux, acp and subprocess (the allowlist,
`v2SessionRuntimesAdmitted`), and on an exec session runtime
(`exec:<script>`, or a pack's `[runtimes.<name>]`) whose live handshake is
v2-ready: it declares `observe.v1` and `report-attachment`, and
`observe.v1` obliges `observe`, `inventory` and `kill-object`
(`cmd/gc/exec_runtime_readiness.go`; PAR-EXEC). Any other exec runtime is
refused, the refusal's fix naming the capabilities its handshake lacks, or
the error that kept it from being read. `input-fence` is not required:
doctor warns when v2 runs without it.

The handshake is the one thing the admission decision reads that is not
config. `execReadiness` runs `<script> protocol` (10s bound, the city's
name and path in its env, as the provider runs it) once per version of the
script file (its resolved path, size, modification time and inode) and
city, and remembers the answer: a handshake until the file changes, an
error for the handshake's 30s retry window. Concurrent latches that miss
wait for one probe. Within one process the latch, a provider swap
(`v2ProviderSwapRefusal`), the default resolution and doctor share that
answer, so they agree; each process (`gc start`, the controller it starts,
`gc doctor`) probes once for itself, and C0.8 catches a script that answers
the built provider otherwise. The same handshake's
`locality` decides whether an `exec:` or pack runtime counts as remote for
the storage verbs (`execRuntimeDeclaresLocal`; absent or unknown is remote).

At boot, C0.8 asks the provider the city built, not the probe: every leaf
that reports v2 readiness (`runtime.V2ReadinessReporter`) must have no
gaps in its own handshake. A gap refuses the boot (alert `boot-refused`:
the script answers the provider otherwise than it answered the probe) and
forgets the remembered handshakes, so the next latch probes again (an unset
key then falls back to legacy); a handshake that cannot be read is retried
with the boot backoff, no sooner than the provider's 30s handshake retry.
A v2 provider swap runs the same check on the provider it would swap to,
and refuses on a gap or an unread handshake.

An unset key on a v2-ready exec runtime resolves to v2 like any other
admitted runtime (owner decision D6): the handshake opted the city in, so
the controller logs it at boot, a reload that makes it the pending mode says
so, and the `daemon-session-reconciler` check warns until
`session_reconciler` is set. An `exec:` or pack runtime is remote for the
storage verbs unless its handshake declares `locality: "local"`.

v2 accepts and ignores the identity circuit breaker and the two stall
timeouts (`v2IgnoredSettings`, mc-ymynp): the work ladder replaces them,
or, with `[daemon] work_ladder = "off"`, the backstops it replaced. The
controller logs each one as deprecated at boot, and doctor warns. Legacy
still honours them, and only a legacy controller refuses a wake for an open
respawn circuit (`wakeWillNotStart`).

An unset key resolves from config too, with the same exec probe (`resolveReconcilerMode`,
`cmd/gc/reconcile_mode.go`, with `v2DefaultFallbacks` in
`cmd/gc/reconcile_default.go`), so the latch, `gc start` and doctor agree.
It is v2 unless `v2DefaultFallbacks` names a reason, and then legacy, with
a boot warning and a doctor warning naming each reason:
- a latch refusal, as above;
- conditional writes resolved off (`[beads] conditional_writes = "off"`,
  or `GC_BEADS_CONDITIONAL_WRITES=off`; unset means `auto`);
- the sessions or graph class on a store that config does not show to be
  one C0.7 admits. Only a `sqlite-beads` binding is. The `work` binding's
  store is decided when it opens, so a class there falls back, and the
  warning names the storage migration that moves it.

Under the `conditional_writes` builtin default (`auto`, origin `builtin`),
a store that cannot fence runs as off (`conditionalWritesDefaultAuto`): the
open logs at debug, no `beads.conditional_writes.degraded` event is recorded,
and the status block lists no incapable store. No released bd has
`--if-revision`, so a loud default would warn on every command of every bd
or exec city. An explicit `auto` or `require` stays loud.

The boot census (unknown-state or duplicate named-claim rows) is store
state, not config: it stays a hard boot refusal for an unset key resolved
to v2, and `v2-session-migration` warns about it ahead of time.

A custom `scale_check` is admitted (PAR-SC). The external-reads lane runs
every custom check off the pass (`allocator_scalecheck_lane.go`), and the
decide reads its latest result. Each time the lane reads its sources, it
first judges whether the city is suspended. When it is, the lane runs no
check, drops the result it holds and voids every run started before that
pass, so after resume no result read before that suspension is served. A
suspend and resume that both fall between two of these judgments are not
seen: a result read before them is then served like any other, while it is
under three patrols old. Across a config reload the lane serves the last
result it published, less the templates whose check changed, until a run
of the new config ends.

A custom template is held (its rows are kept and nothing is created) when:
- its own check failed, timed out or printed no non-negative integer
  (trace cause `pool-scale-check-partial`);
- the lane has no fresh result for it: no run yet, a failed or timed-out
  run, a result three patrols old, or a carried result that lacks it
  (`scale-check-source-unread`).

A run may still count as unassigned a bead that a session claimed after
the run started. So the decide subtracts, from each custom template's
count, the template's work assignments first seen no earlier than that
start (never below zero; trace cause `scale-check-stale-vs-claim`). An
assignment belongs to the template its work routes to, or, for unrouted
work, to the claimant's template. The assignment is stamped after the work
read, so a run that starts during the read is not missed. This can only
under-create, and a real backlog still scales up. A claim the check never
counted, or every assignment on the first pass after a controller restart,
is cut too, so while the cut lasts the template keeps its rows: creates
follow the cut count, but no row is put to sleep or drained for it. A new
claim wakes the lane, and a newer run's publish wakes the planner, so a cut
lasts about one run.

`gc doctor` has a `daemon-session-reconciler` check:

| Value | Result |
|---|---|
| `legacy`, with a legacy hold | OK, listing each hold |
| `legacy`, no hold, store state v2 refuses (C0.7, or an O6 record) | OK, naming the refusal |
| `legacy`, no hold and no such store state | WARN: legacy is deprecated and nothing in this config needs it; the fix removes the key |
| unset, resolving to v2 | OK |
| unset, falling back to legacy | WARN, naming each reason |
| an alias | WARN; with no hold and no such store state, the fix removes the key |
| unset, v2 refused at boot (O6) | WARN, naming the refusal |
| `v2`, admissible | OK |
| v2 (set or default) with a setting v2 ignores | WARN |
| `v2`, refused by the latch or by C0.7 | ERROR |
| an unknown value | ERROR |

Its message names the resolved mode and why: set explicitly, the v2
default, or the legacy fallback. Whenever the city resolves legacy (a pin,
an alias, the unset-key fallback or a refused value), its details carry one
`legacy hold <ID>: <reason>` line per hold, and a pin or alias no hold needs
carries a `legacy needed by store state: <refusal>` line when C0.7 or the
O6 record shows v2 would refuse its stores
([Legacy retirement](#legacy-retirement)).

## Model: the planner

### The pass (`cmd/gc/reconcile_planner.go`, `reconcile_pass.go`)

The planner runs passes on one goroutine. Only that goroutine touches its
in-flight map, backoffs and memos; every other goroutine reaches it through
`markDirty`, the settlement queue, the start pause and stop, and reads what
a pass publishes. One pass:

1. **Gather** (`reconcile_gather.go`). Read the city once into an immutable
   `World`: the sessions census on every leg that holds session rows, the
   demand (assigned and routed work, read through the backstop lane), the
   inventory pass's observation of the runtimes, the endpoint breakers and
   the boot gate.
2. **Allocate** (`allocator_*.go`). Decide the city-wide allocation from the
   World: which rows are desired, which pool members are reused, grown or
   held, and which creates are owed. A custom `scale_check` is read from the
   external-reads lane, never run in the pass.
3. **Decide each row** (`reconcile_session_decide.go`,
   `reconcile_arms_*.go`). `decideRow` runs a row's arms (`rowArms`) in a fixed
   order, A1 to A17: fences and identity, stop, heals, metadata, adopt and
   rollback, zombie, restart, config drift, idle and stall, and the first
   arm that proposes an intent decides the row. Plain row writes later arms propose
   fold into the first item's patch, so they land in one compare-and-set.
4. **Admit** (`reconcile_admit.go`). Admission applies the boot gate, the
   per-row backoff, the per-class caps and the start pause, and defers the
   rest with a cause the trace records. An intent whose kind has no
   registered effect, or whose fresh facts do not match the kind's reads,
   rests before admission and takes no cap.
5. **Submit** (`planner.submit`). Each admitted intent's effect goes to the
   executor under a new in-flight entry, recorded first so the next pass
   counts it.

A pass is owed after a dirty mark, the patrol interval after the last pass
ended (bounding a lost wake), or the last pass's earliest row deadline.
Passes are paced: at least 250ms apart, and running at most a quarter of
the time. A panicking pass is skipped and logged, and a follow-up is owed.

### Effects (`cmd/gc/reconcile_effects_registry.go`, `reconcile_effect_*.go`)

`effectSpecs` maps each intent kind to its effect: start, adopt, create,
drift repair, restart and relaunch, live apply, rekey, zombie, drain begin,
cancel and void, signal and its ack, stop, close, rollback, row metadata,
runtime alias, marker clear, baseline and row heals. An effect gets the pass's
`effectPass`: a fenced writer per census leg, the composite provider and the
inputs the pass decided from. A row write re-decides against what it reads
fresh and lands as a compare-and-set on the row's revision; a fresh kind
re-reads the runtime facts its arm rested on before it acts. Each kind has
a deadline: a start's `startup_timeout` plus 30s, a row write 30s, any other
effect 60s.

An effect reports its end as a settlement, which the next pass applies to
the in-flight map before it decides, so a row with work in flight is not
proposed again.

### Wakes, reloads and boot (`cmd/gc/reconcile_wake.go`, `reconcile_planner_runtime.go`, `city_runtime_v2.go`)

- **Wakes.** There is one wake sink (`controllerWake`). Every enqueue in the
  process goes through it: the API, the socket, the config watcher, the
  lanes, the provider event pump and the bead event watcher. Under legacy
  the wake folds keys onto the tick's channels. Under v2 an enqueue, a
  relevant bead event (`reconcile_dirty.go`) or a bead event gap marks the
  planner dirty.
- **Reloads.** A config reload runs on the maintenance tick with the
  unchanged `reloadConfigTraced`, then publishes the planner's next env
  (`publishEnv`) and marks it dirty. Nothing pauses: a pass reads one env
  however long it runs. A provider swap pauses starts around the swap.
- **Environment.** A pass reads an immutable, per-generation `reconcileEnv`
  (config, provider, config revision) through `plannerHost`, never the
  `CityRuntime` fields a reload writes (F2).
- **Boot.** Boot reads the sessions and graph class stores (C0.7), the exec
  runtimes' handshakes (C0.8) and the boot census (C11). A store or
  handshake that refuses refuses the boot; one that could not be read is
  retried with backoff, because a failed read is no verdict. Then the lane
  and the planner start, and the runtime is ready once a pass completes with
  the boot gate open. Boot is idempotent (MAINT-005). A city with no bead
  store latches `no-store` and never boots (MAINT-003).
- **Shutdown.** Stop closes admission, waits for the executor until the
  shutdown deadline, then joins the lane (GUAR-013).

## Exclusivity

Under v2 no legacy session path runs. Each one is unreachable by
construction, and guarded besides.

| Legacy path | Under v2 |
|---|---|
| Startup step: corpse cleanup, stale-creating reap, desired state and sync, boot `beadReconcileTick` | Not run. The startup step runs the closed-bead reaper, the process-table orphan sweep and the boot maintenance sub-steps, then boots v2 |
| Tick session phases: corpse cleanup, stale reap, drain-ack finalize, demand and sync, desired-state refresh, soft-reload acceptance, `beadReconcileTick`, chat auto-suspend | Not run. `v2TickPhases` is `maintenancePhases(legacyTickPhases)` |
| Control dispatcher (`controlDispatcherTick`) | Its select arm reads a nil channel. The control-dispatch key is allocator work |
| In-memory drain tracker and provider-health gate | Not constructed |
| Poke-triggered full tick | Keys never reach `pokeCh`. Under v2 it carries maintenance wakes (reload) only |
| `tick_debounce` | Ignored, with one warning at boot (MAINT-017) |

The guard is `legacySessionEntry` (`cmd/gc/reconcile_maintenance.go`).
Under v2 it refuses every way into the legacy session reconciler, counts
the refusal in `legacySessionEntries` and logs each site once. The count
must stay 0, and the queue record reports it.

These run unchanged in both modes:

- the adoption barrier;
- the orders, inventory, route-recovery, completions and detached-orphan
  lanes;
- on_death;
- the maintenance reapers;
- convergence;
- the nudge dispatcher;
- operator commands;
- the shutdown stop.

### The maintenance tick

Under v2 the tick runs at patrol cadence and on maintenance wakes only.
It traces as `maintenance_tick`. Its phases are the legacy tick's
non-session phases, plus the maintenance sub-steps of `beadReconcileTick`:

| Sub-step | Row |
|---|---|
| `emit_due_compute_facts` | MAINT-045 |
| `start_historical_transcript_meta_reconcile` | MAINT-046 |
| `sweep_detached_handoff_orphans` | MAINT-048 |
| `nudge_dispatch_tick` | part of MAINT-055 |

Two of those sub-steps still trace under their `bead_reconcile.*` names,
so a trace query written for legacy finds them in both modes.

## Observability

### The `reconcile_pass` and `v2_pass` records

Every pass records a `v2_pass` operation (site `reconcile.pass`) with the
rows whose decision changed, admission's intents and the deferred with
their causes. Every v2 maintenance tick records one `reconcile_pass`
summary in its trace:

| Fields | What |
|---|---|
| `boot` | What boot still waits on, `ready`, or `no-store` (MAINT-003) |
| `passes`, `wakes` | Passes run, and the wakes that asked for them, by reason |
| `admitted`, `deferred` | Intents admitted by kind, and deferred by kind and cause |
| `legacy_session_entries` | Refused legacy session entries. Must be 0 |

`TestV2MaintenanceTraceRecordsReconcilePass` pins the record.

### Alerts and banners

- **Startup watchdog.** Under v2 the readiness watchdog (MAINT-004) prints
  `session reconciler v2: boot=<state>` before its goroutine dump.
- **Boot banner.** The controller logs its resolution once at boot:
  - v2: `session reconciler: v2 (default: session_reconciler is unset)`, or
    `session reconciler: v2 (set by [daemon] session_reconciler)`.
  - the unset-key fallback: `warning: session reconciler: legacy (default
    fallback: session_reconciler is unset and v2 is not available: <each
    reason>); <fix>`.
  - a legacy pin or alias no hold needs: `warning: session reconciler:
    legacy (set by [daemon] session_reconciler) is deprecated and will be
    removed: nothing in this config needs it; remove session_reconciler (v2
    is the default; a city whose stores v2 refuses falls back to legacy at
    boot and says why)`. A held pin logs nothing, and neither does a pin in
    a city that holds the O6 record, or one on an exec session runtime:
    deciding that needs the handshake probe, which a pin's boot never runs,
    so doctor reports it.
  - the O6 fallback: `WARNING: session reconciler: the default v2 would
    refuse to boot this city (<refusal>); FALLING BACK TO LEGACY for this
    boot. ...`.

### Bead event feed

The bead event watcher (`startBeadEventWatcher`) feeds the bead caches.
When the tail breaks, the watcher re-watches from the last seq it read.
`events.Provider.Watch` replays every retained event after that seq, so a
resumed tail loses nothing and reports no gap. It reports an event gap,
which marks the planner dirty (`OnEventGap`): the pass it runs reads every
store. It reports one in these cases:

- a re-watch that fails;
- a watcher that breaks before reading past its cursor;
- a sequence that goes backwards, from a provider that delivers one;
- a city with no feed at all.

After the first two it waits 1s before watching again.

A log reset is not a gap the watcher can see. FileRecorder's watcher drops
every event at or below the highest seq it has delivered, so after a reset
it delivers nothing until the new log passes the old head, and a re-watch
from the cursor does the same. Until P3-7 adds provider-level reset
detection, v2 relies on the planner's patrol pass, which reads every store,
to bound what it misses after one.

The legacy reconciler ignores gaps: it reads every store each tick.

## BEHAVIORS rows touched by P2

This table is P2's historical record: what the P2 skeleton built and
tested, on the keyed queue the planner replaced. The tests it names that
belonged to the queue and router are gone; the statuses are not maintained.

The status values mean:

- **P2-n**: built and tested in that PR.
- **inherited**: an unchanged code path, now asserted under v2.
- **off until Px**: not run under v2 until that owner lands.
- **n.a.**: no P2 effect.

| Row | Status | v2 test |
|---|---|---|
| MAINT-001 boot owns city, watcher before lanes | inherited | `TestV2Boot_OwnsCityAndArmsWatcherBeforeLanes` |
| MAINT-002 order-tracking sweep before lock | n.a. | - |
| MAINT-003 no store, no session reconcile | P2-8, P2-9 | `TestCityRuntimeV2NoStoreDisablesWorkers`, `TestCityRuntimeV2NoStoreQueueRecordSaysNoStore` |
| MAINT-004 readiness watchdog | inherited; P2-9 adds the v2 boot line and boot patrol records | `TestV2BootPatrolRecordsWhatBootWaitsOn` |
| MAINT-005 startup retry only on panic | inherited (`v2.boot` is idempotent) | `TestV2Boot_FirstPassRetriesOnPanicBoundedByMaxRestarts` |
| MAINT-006/007 adoption barrier and startup reload first | P2-8 | `TestCityRuntimeV2AdoptionAndStartupReloadPrecedeBootEnqueue` |
| MAINT-008/009 orders and route lanes before first pass | inherited | - |
| MAINT-010/012 boot enqueue-all; ready after the first full pass | P2-6, P2-8 | `TestV2BootReadyOnlyAfterEveryKeyProcessedOnceAndAllocatorPrimed` |
| MAINT-011 convergence startup before ready | inherited | - |
| MAINT-013 dirty at boot applies immediately | inherited (barrier) | - |
| MAINT-014 nudge wake socket | inherited | - |
| MAINT-015 provider events, session key | P2-5, P2-8 | `TestCityRuntimeV2ProviderEventEnqueuesSessionKey` |
| MAINT-016 reload accept never blocks | inherited | - |
| MAINT-017 dedupe replaces debounce | P2-2, P2-8 | `TestQueueAddDedupesAndMergesReasons`, `TestCityRuntimeV2TickDebounceIgnoredWithOneWarning` |
| MAINT-018 maintenance at patrol cadence, off workers | P2-4, P2-8 | `TestCityRuntimeTickV2RunsMaintenancePhasesOnly` |
| MAINT-019 convergence requests | inherited | - |
| MAINT-020 panic recovery everywhere | P2-6 | `TestV2WorkerPanicIsRecoveredAndKeyRequeuedWithBackoff` |
| MAINT-021 per-reconcile trace ids | P3 (P2-9 records a per-tick queue summary) | `TestV2MaintenanceTraceRecordsReconcileQueue` |
| MAINT-022 on_death edges | done (P1.4) | - |
| MAINT-023 barrier replies before resume | P2-7, P2-8 | `TestCityRuntimeV2ReloadReplyBeforeResume` |
| MAINT-024 provider swap needs a complete listing | inherited inside the barrier; effect wait in P4 | - |
| MAINT-025 soft drift rewrite | off until P4.4 | `TestCityRuntimeV2SoftReloadRepliesUnavailable` |
| MAINT-026 FS gate pauses workers | P2-7 | `TestWorkerFSGateHoldsAndForcesAWindowAfterFivePatrols` |
| MAINT-027 Dolt preflight | inherited | - |
| MAINT-028/029 orders lane, route delta | done / inherited | - |
| MAINT-030 snapshots feed decisions | off until P3 (the v2 tick reads a cached snapshot for maintenance only) | - |
| MAINT-031 corpse close | off until P4.4 | - |
| MAINT-032/033/035/037 closed-bead reaper, process orphans, worktree reaper, extmsg reapers | inherited | `TestCityRuntimeTickV2RunsMaintenancePhasesOnly` |
| MAINT-034 stale creating | off until P4.1 | - |
| MAINT-036 drain-ack finalize | off until P4.2 | - |
| MAINT-038 `beadReconcileTick` gating | P2-4, P2-8, P2-9 | `TestCityRuntimeV2StartupSkipsLegacyBootReconcile`, `TestLegacySessionEntryGuardBlocksAndCountsUnderV2`, `TestV2LegacySessionEntriesReportedInTrace` |
| MAINT-039/040/041/043 completions, wisp GC, services, convergence | inherited | `TestCityRuntimeTickV2RunsMaintenancePhasesOnly` |
| MAINT-042 chat auto-suspend | off until P4.4 | - |
| MAINT-044/050 partial census, pool desired | P3 | - |
| MAINT-045/046/048 usage facts, transcript meta, detached delta | P2-4 (sub-steps in the v2 list) | `TestCityRuntimeTickV2RunsMaintenancePhasesOnly`, `TestCityRuntimeStartupV2RunsMaintenancePhasesOnly` |
| MAINT-047 orphan release | off until P3 | - |
| MAINT-049 squatter probe | off until P3 | - |
| MAINT-051/052/053 pool sweep, wait deps, reconcile | P3/P4 | - |
| MAINT-054 follow-up pokes | P2-3 (through the wake; legacy-only callers) | `TestEveryEnqueueSourceKeepsItsLegacyWake` |
| MAINT-055 nudges | patrol fallback inherited; wait and stalled nudges off until P4.3 | - |
| MAINT-056 control dispatcher | P2-5, P2-8 | `TestRouterControlDispatchKeyMapsToAllocator`, `TestCityRuntimeV2ControlDispatcherSignalNeverRunsLegacyPath` |
| MAINT-057 one-shot start | n.a. | - |
| API-001/011 key-less and sling, allocator only | P2-5 | `TestRouterKeylessAndAllocatorKeysWakeAllocatorOnly` |
| API-002 replays enqueue, never write | P2-5 | `TestRouterReplayRoutesEnqueueOnlyAndNeverWrites` |
| API-003/013/017 config mutation, socket reload, watcher: barrier | P2-3, P2-8 | `TestCityRuntimeV2ConfigMutationRunsBarrierThenWakesAllocator` |
| API-004 supervisor reload | P2-3, P2-5 | `TestRouterSupervisorReloadWakesAllocatorAndResync` |
| API-005/016 service poke, trace arm | P2-3 | `TestEveryEnqueueSourceKeepsItsLegacyWake` |
| API-006..010 session keys | P2-5, P2-8 | `TestRouterSessionIDKeyNeedsNoIndex`, `TestCityRuntimeV2KeyedEnqueueReachesQueueNotTick` |
| API-012 socket optional key | done (P1.2); routed by P2-3 | `TestControllerSocketPokeAcceptsOptionalKey` |
| API-014 control-dispatcher socket | P2-5, P2-8 | as MAINT-056 |
| API-015 circuit-reset socket | unchanged operator path; session key in P4.1 | - |
| API-018 provider events | P2-3, P2-8 | as MAINT-015 |
| API-019 doctor lock probe | inherited | - |
| GUAR-012 trace status | P5 | - |
| GUAR-013 shutdown | P2-2, P2-6 | `TestV2StopClosesAdmissionJoinsWorkersWithoutStartingQueued` |
| GUAR-014 superseded reload | P2-7 | `TestReloadBarrierSupersededReloadPublishesNothing` |
| GUAR-015 provider swap | the barrier wraps it (P2-7); effects in P4 | - |
| INC-001 panic | P2-6 | as MAINT-020 |
| INC-006 replay loop | P2-5 | as API-002 |
| INC-022 stale cache on poke | P4 (P2 carries `Item.Reasons`) | - |
| INC-026 stop outside the lock | P2-6 | as GUAR-013 |
| INC-031 per-store CAS | P4.1 | - |
| INC-033/034 reload atomicity, swap drains starts | P2-7 / P4 | - |

## Guarantees (A1-A17)

A1-A17 are the user-visible guarantees that the gc-enterprise keyed-lane
tests encode. Until now their only definition was a distill-analysis
report outside git (BEHAVIORS OQ-8). Decision 58 imports them here, with
the P2 PR. Each one is mapped to its BEHAVIORS row (GUAR-001..016) and
given a verdict for main.

The "Main today" column names the main tests that come closest to each
guarantee, where any exist. A guarantee is a v2 acceptance requirement
from the phase its owner lands in. Before then, legacy keeps providing
whatever main already has.

The "Main today" and "Verdict" columns are the P2 PR's record, as the
BEHAVIORS table above is, and they are not maintained: the router, the
reload barrier and the P2 tests they cite went with the keyed queue the
planner replaced. The guarantees themselves still define what v2 must
keep.

| ID | Guarantee | Row | Main today | Verdict |
|---|---|---|---|---|
| A1 | A keyed reconcile of one session reads only that session's row. It never lists the session fleet | GUAR-001 | Legacy lists the fleet every tick, by design. No analog | **Adopt**: the core v2 property. The session controller (P4.1) must pass a list-rejecting store test. In P2 the router lists only in the resync pass, from cached census reads |
| A2 | Exactly one provider Start per admission: no double start, no duplicate runtime, no restart of a live runtime | GUAR-002 | `session_lifecycle_parallel_test.go` (parallel start waves) | **Adopt** at P4.1. Assert on provider call counts |
| A3 | Named and pinned sessions keep one canonical identity (bead ID, `session_name`, configured identity, `pin_awake`) across wake, unpin and public kill | GUAR-003 | `TestCanonicalDuplicateSessionBead`, `TestAdoptionBarrier_StampsCanonicalIdentity` | **Adopt**. Wake at P4.1; duplicate verdicts at P4.4, where only the loser's own session key retires it (N5) |
| A4 | Stopping a durably suspended user-hold session keeps the row open and suspended, keeps `sleep_intent` and `held_until`, adds no drain-ack stamps, and makes exactly one token-bound unattended stop | GUAR-004 | No analog (BEHAVIORS marks it enterprise-only) | **Adopt with the stop path** (P4.2). There is no main behavior to preserve; the enterprise behavior becomes the v2 requirement |
| A5 | A drain-ack stop finalizes only on proven, complete runtime absence. Every re-kill re-certifies first. The close is atomic and comes before the stop | GUAR-005 | The drain-ack tests in `session_reconciler_test.go` | **Adopt** at P4.2. A partial or uncertain observation never finalizes |
| A6 | Never terminate an attached user's pane, and kill only the exact certified pane | GUAR-006 | `TestAutoSuspendSkipsAttachedSessions` | **Adopt** at P4.2 (drain and stop) and P4.4 (chat auto-suspend) |
| A7 | Nudges never inject unguarded keystrokes: every tmux send-keys is wrapped in an if-shell token guard | GUAR-007 | None. **Unmet on main under both reconcilers**: tmux nudges call send-keys with no guard (`SendKeysDebounced` for the text and the Enter, and `sendLiteralText`, in `internal/runtime/tmux/tmux.go`) | **Adopt; owner P4 (nudge delivery)**. The gap is in the effect path, so v2 does not widen it, but P4.3's nudge effects must add the guard, and A7 is unmet until they do |
| A8 | Each due nudge is claimed by one deliverer at a time and delivered at least once, to the right session, across a controller restart. A nudge is delivered again only after an attempt whose outcome is unknown: a crash, timeout or lost acknowledgement between the delivery and its ack, such as an API crash at X12's K3, or a failed close at K5, followed by a same-key retry. A conversation-lane repeat (a re-take after a lapsed lease, or the take of an op released after an attempt whose outcome is unknown) reuses the op's delivery key (`gc:<key>`), unless the runtime refused that key, which a runtime does only for a key that never landed. Every other lane take mints a new key, one after a definite non-delivery included. A nudge-queue repeat reuses the key its batch was pinned to at claim (`DeliveryBatch`), except in two cases: when the bookkeeping for a withheld member of the batch fails (dead-lettering it on a fence mismatch, or withdrawing it), the rest of the batch goes out under a new key (`rekeyQueuedNudgesAfterFailedBookkeeping`), and the hook drain (`claimDueQueuedNudgesForTarget`) delivers into the agent's hook output with no key. A runtime that deduplicates by key (`Caps.Dedup`) drops a repeat under the same key, so the effect lands at most once per key. An adopted legacy API op runs again under its one key, `gc:<op id>:1` (`legacyop.Admission.DeliveryKey`), and such a runtime drops that repeat only when the first run sent the message live. A message the first run queued is delivered by the queue under the queue's own key (`worker.MessageRequest.DeliveryKey`): the retry's lookup misses it, and the message is delivered again (open bug ga-udhujn). The two nudge-queue exceptions and the legacy op's queued message can land twice even on such a runtime. On every runtime, the conversation lane records on the op the last attempt whose outcome is unknown (`maybe_delivered`). The lane's repeat to a `Caps.Dedup` runtime looks its key up first, and a delivery the runtime already holds is replayed, not sent again. On a runtime that cannot deduplicate, the lane's redelivered text carries the plain line "(this message may repeat an earlier one)", with no id: as the text's last line or, in a batch of only notices rendered as a system-reminder block (tmux and the hook), as the last line inside the block (`RenderDelivery`). No nudge-queue or legacy-op repeat carries that line. A lane op declared `at_most_once` is never delivered again: its ambiguous attempt closes `failed{ambiguous_delivery}`. | GUAR-008 | The store-backed nudge queue: `TestClaimDueQueuedNudgesClaimsOnceUntilAck`, `TestBeadsNudgeQueueClaimHasExactlyOneWinner`, `TestDispatchAllQueuedNudgesDeliversAndAcks`. The two claim tests prove a claim has one winner until its ack, and the dispatch test proves one injection on a fault-free dispatch. None injects a fault between the delivery and its ack, and none crosses a restart. The file queue (in production) and the beads queue (no production caller yet) are both at least once (DES-NQ §9): a delivery whose ack is lost stays in flight until its lease expires, then is redelivered (`cmd/gc/nudge_queue_lock_policy.go`). X12 (`test/conversationlane/x12_matrix_test.go`) accepts more than one execution only in the window between an effect and its ack (API K3 or K5 with a retry) | **Adopt, amended**, at P4.3. Exactly-once delivery is not a goal: no path can close the gap between an effect and its ack, and a keystroke runtime has no key to deduplicate on. A restart-crossing test of the at-least-once bound is still owed. Until P4.3 the nudge patrol fallback runs as maintenance in both modes |
| A9 | Routed work gets a pool member: reuse the oldest idle member, else grow, else fall back at the cap. Manual and dependency-only sole members are refused | GUAR-009 | `build_desired_state_test.go` | **Adopt** at P3 (allocator). Caps count the cache plus the intent ledger |
| A10/A11 | A session waiting on a dependency starts once when the dependency closes. A canceled or revoked wait starts nothing | GUAR-010 | None | **Adopt** at P4.3, through a router dependency-to-waiter index. The cancellation is re-read before the start |
| A12 | On ambiguous input, refuse with zero effects: no writes, no runtime calls | GUAR-011 | Scattered fail-closed checks; no zero-effect counters | **Adopt as house style** for every P3/P4 decide. Each refusal test asserts a zero-effect counter. The P2 skeleton meets it vacuously (`TestV2TraceOnlyControllersWriteNothing`) |
| A13 | `gc trace status` gives a live, read-only, race-safe view of keyed state, with human and JSON output in parity | GUAR-012 | `gc trace status` exists, but it reports the tracer (schema, head seq, active arms), not reconciler state | **Defer to P5**. Until then there is no live keyed view. The per-tick `reconcile_pass` record is the nearest substitute: a pass summary in the trace, written once per patrol, with no per-key state |
| A14 | Controller shutdown drains in-flight keyed work before teardown. Stop closes admission, joins workers and cannot deadlock | GUAR-013 | Legacy has no keyed admission | **Met for the skeleton** (P2-2, P2-6): `TestQueueShutDownStopsAdmissionAndNeverStartsQueued`, `TestV2StopClosesAdmissionJoinsWorkersWithoutStartingQueued`. The in-flight effect drain arrives with P4's effect executor |
| A15 | A config reload never publishes a superseded snapshot and never blesses an incoherent store. A pack mutation rolls back fully | GUAR-014 | `TestCityRuntimeReloadRejectsRevisionSupersededDuringPreparation`, `TestCityRuntimeProviderReloadSupersededDuringCensusDoesNotPublishSwap` | **Inherited**. v2 runs the unchanged `reloadConfigTraced` inside the barrier, and a superseded reload publishes no env (`TestReloadBarrierSupersededReloadPublishesNothing`) |
| A16 | A provider swap neither loses nor duplicates keyed sessions. It drains starts before listing the old provider and restores it on a list failure | GUAR-015 | `TestCityRuntimeReloadProviderSwapFailsOnPartialSessionListing` | **Partly inherited**. The barrier holds every reconcile across the swap (P2-7). The wait for in-flight effects is P4's `beforeProviderSwap` |
| A17 | An agent-start latency benchmark (30 clean samples) guards the performance goal | GUAR-016 | None | **Adopt; the harness is kept** (owner decision). The 30-sample agent-start latency harness, `TestAgentStartLatencyPerf_V2`, is a P5 acceptance obligation, on top of the soak targets |

## Legacy retirement

Legacy is kept only while a city needs it. `legacyHolds`
(`cmd/gc/reconcile_retirement.go`) lists every reason a config does, each
a row of `legacyHoldCatalog`. Doctor lists the holds of a city that resolves
legacy by ID, the unset-key fallback names them, and a `legacy` pin or alias
with none, and no store state v2 would refuse, warns that legacy is
deprecated. Holds are computed live from config, never recorded, and never
carried in the mode resolution, so a CLI mode read on a pinned city
(`cityRunsV2`) runs no exec handshake probe. Nor does a pinned city's boot:
its deprecation line skips an exec session runtime, which doctor reports.

| Hold | Held when | Lifted by |
|---|---|---|
| `PAR-DEP` | an agent sets `depends_on` | the PAR-DEP parity slice: dependency-gated wakes and floors under v2 |
| `PAR-AGE` | an agent sets `max_session_age` | the PAR-AGE parity slice: max-age restarts under v2 |
| `PAR-CHAT` | `[chat_sessions] idle_timeout` is set | the PAR-CHAT parity slice: chat auto-suspend under v2 |
| `PAR-K8S` | the session runtime is `k8s`, or `hybrid` with its k8s leg | the PAR-K8S parity slice: the k8s runtime reads liveness fresh |
| `PAR-HERDR` | the session runtime is `herdr` | the PAR-HERDR parity slice |
| `PAR-T3` | the session runtime is `t3bridge`, or the legacy t3bridge `exec:` script | the PAR-T3 parity slice |
| `PAR-SSH` | the session runtime is `ssh:` | the PAR-SSH parity slice |
| `RUNTIME-UNSUPPORTED` | a registered runtime outside `v2SessionRuntimesAdmitted` that no slice covers | a parity slice that admits the runtime |
| `EXEC-READY` | an exec runtime whose handshake does not declare `observe.v1` and `report-attachment`, or cannot be read, or whose name has surrounding whitespace | the operator: fix the script (`gc runtime conformance`), or the name |
| `CW-OFF` | conditional writes resolve off (`[beads] conditional_writes` or `GC_BEADS_CONDITIONAL_WRITES`) | the operator: `auto` or `require` |
| `STORE-SPLIT` | the sessions or graph class is on a binding that is not `sqlite-beads`, the `work` binding included | the operator: `gc storage migrate --from-work` (one hold per such binding) |

A parity slice that lifts a hold deletes its catalog row and its row here
in the same change: `TestReconcilerV2DocPinsLegacyRetirement` fails while
the two differ.

Store state that refuses a boot (C0.7, C11) is not a hold, since
`legacyHolds` reads no store, but it can need a pin all the same. For an
unset key the O6 fallback catches it at boot, falls back, and records the
refusal (`.gc/reconciler-v2-fallback.json`). That record stays while the
key pins `legacy`, since only a default-v2 boot probes again. So before a
hold-free pin or alias is called deprecated, doctor reads C0.7's
capabilities and the record, and the boot reads the record
(`legacyStoreRefusal`); either refusal keeps the pin. C11's census alone,
with no record, is seen only by doctor's `v2-session-migration` check. The
deprecation's fix therefore removes the key, whose boot the O6 fallback
guards, and never names `v2`, which store state can refuse outright.

### Stages

`[daemon] session_reconciler` is the only flag. The mode is latched at
boot, so a city moves at its next controller restart.

- **S0 (shipped).** Unset means v2 unless a hold applies. The O6 fallback
  catches store-state refusals. `gc storage split` and `gc storage migrate`
  move single-store cities. `legacy` is the rollback
  (`TestCutoverRoundTripV2LegacyV2`).
- **S1 (shipped).** Holds are reported by ID, and a hold-free pin warns.
- **S2 (one slice per hold).** As each parity slice lands, unset-key cities
  it held move to v2 on their next restart.
- **S3 (last release with legacy).** Only operator holds remain, and every
  legacy resolution warns.
- **S4 (deletion).** `legacy` and the aliases parse and resolve to v2 with a
  warning. A remaining operator hold refuses start with its fix, and so
  does store state C0.7 or C11 refuses: no O6 fallback remains, so a city
  that store state keeps on legacy must repair it first. The CLI keeps its
  `cityRunsV2` legacy branches for one release of skew.
- **S5.** The skew branches go, and `legacy` and the aliases become unknown
  values.

### The deletion rule

The legacy mode is one per-process, whole-city latch, so removing it is
atomic. It is deleted once both hold:

- `legacyHoldCatalog` has no code-lifted (`PAR-*` or
  `RUNTIME-UNSUPPORTED`) row left;
- a deprecation release (S3) has warned every remaining pin, those that
  store state needs included, naming the refusal they must repair.

What goes incrementally before the cut: holds, one slice at a time, as
PAR-EXEC and PAR-SC already were; and shared code v2 still uses, which
moves out of legacy files ahead of the cut (`buildDesiredState`, the
`canonicalizeLegacyBound*` helpers the backstop lane calls), so the cut
only deletes. The evidence that dates S4 is a catalog with only operator
rows and a maintainer-city soak of v2.

### Triage of open session issues

Each open P0/P1 session issue is triaged on its own issue by reproducing it
under `session_reconciler = "v2"`:

- **L (legacy-only).** Reachable only through a `legacySessionEntry`-guarded
  path. It closes at S4.
- **V (reproduces under v2).** Fix it. If it affects a held population, it
  gates that hold's lift.
- **B (mode-independent).** A separate track, untouched by the deletion.

A V-class issue whose population still holds legacy joins the blocking
list ahead of that hold's slice.

## Code map

| File | Role |
|---|---|
| `cmd/gc/reconcile_mode.go` | Boot latch, resolution, the drift warning, the doctor check |
| `cmd/gc/reconcile_latch.go` | `v2LatchRefusals`: the features and runtimes v2 refuses |
| `cmd/gc/reconcile_default.go` | `v2DefaultFallbacks`: why an unset key falls back to legacy |
| `cmd/gc/reconcile_retirement.go` | `legacyHolds` and `legacyHoldCatalog` |
| `cmd/gc/reconcile_boot_fallback.go` | The O6 boot fallback and its record |
| `cmd/gc/reconcile_wiring.go` | `newControllerWiring`: channels, the mode, the wake, the planner runtime, the boot log |
| `cmd/gc/reconcile_wake.go` | The one wake sink |
| `cmd/gc/reconcile_planner.go` | The planner loop: pacing, dirty marks, settlements |
| `cmd/gc/reconcile_planner_runtime.go` | The planner runtime: host, boot checks, env publication, shutdown, the `reconcile_pass` record |
| `cmd/gc/reconcile_gather.go` | Gather: the pass's `World` |
| `cmd/gc/allocator_*.go` | The allocation |
| `cmd/gc/reconcile_session_decide.go`, `reconcile_arms_*.go` | `decideRow` and its arms |
| `cmd/gc/reconcile_admit.go`, `reconcile_pass.go` | Admission, submit and the pass trace |
| `cmd/gc/reconcile_effects_registry.go`, `reconcile_effect_*.go` | The effects |
| `cmd/gc/reconcile_maintenance.go` | `maintenancePhases` and the `legacySessionEntry` guard |
| `cmd/gc/city_runtime_v2.go` | The city runtime's side: `plannerHost` (F2), boot, reload, the pass record call |

## See Also

- [Controller](controller.md) -- the controller loop that hosts both
  reconcilers
- [Health Patrol](health-patrol.md) -- the legacy reconciliation state
  machine that v2 replaces
- [Reconciler debugging](../contributors/reconciler-debugging.md) -- `gc
  trace` workflows. The `reconcile_pass` record is an operation record in
  its tick's cycle, so `gc trace cycle --tick <tick_id>` shows it
