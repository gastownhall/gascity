---
title: Beads proxied-local default
description: How a Gas City scope becomes a bd-owned proxied-server store, who owns the Dolt process, and what gc start/stop guarantee.
---

# Beads proxied-local default

> **Status:** Accepted — implemented against beads `v1.3.0-rc.2`.
> **Companion to:** `engdocs/design/beads-dolt-contract-redesign.md` (the bd+Dolt
> contract this specialises), `docs/reference/exec-beads-provider.md` (the exec
> lifecycle protocol the adapter speaks).

A fresh `gc init` produces a **bd-owned proxied-server** store: bd runs a
detached `bd db-proxy-child`, which runs `dolt sql-server` rooted at
`<scope>/.beads/dolt`. Gas City never spawns Dolt for such a scope. Existing
direct/server, embedded, DoltLite and external scopes are untouched.

The escape hatch is explicit: `gc init --beads-transport direct --beads-target
local` (or `GC_BEADS_TRANSPORT`/`GC_BEADS_TARGET`) yields a **bd-owned
server-mode** store — `bd init --server`, with bd's own
`.beads/dolt-server.pid`/`.port`, started and stopped by `bd dolt start`/`bd
dolt stop`. It is not the legacy gc-managed server. The gc-managed server is
reached only by a scope that already has one: an existing city whose metadata
says `dolt_mode: server`, or the legacy `--dolt-host` alias used without a
selector. `gc rig add` has no selectors — a rig inherits the city's topology,
and only from a city that is itself provider-owned (see below).

### bd version floor

Every **fresh** provider-owned init needs bd ≥ 1.4.0 — the default one as much
as a selector-driven one. Since the beads 1.4 link every init that uses bd,
the legacy `--dolt-host` alias included, is held to one supported range,
now bd ≥ 1.4.0 and < 1.6.0 (`bdMinVersion`, `bdFreshProviderMinVersion` and
`bdSupportedMaxExclusive`, `cmd/gc/bd_version_range.go`), judged on the bd the
city pins. On a bd outside it, `gc init` refuses typed before touching the
store: `missing required dependencies: bd (found v1.3.4; this gc supports bd
>= 1.4.0 and < 1.6.0)`. There is no silent fallback to the legacy path.
`beads.bd_compatibility` in `city.toml` is a different knob: it selects which
bd CLI *semantics* gc relies on at runtime and does not lower or raise this
init floor.

### External targets

`--beads-target external` requires `--dolt-host`, `--dolt-port` and
`--dolt-database` (or `GC_DOLT_HOST`/`GC_DOLT_PORT`/`GC_DOLT_DATABASE`). The
database is required because it names *which* database on a server somebody
else operates; letting bd derive one from the issue prefix would attach to, or
create, the wrong database there.

`--dolt-project-id` is **not** required with a selector, and is not honoured on
that path: gc journals host/port/database only and hands bd just `--database`,
and bd resolves `project_id` itself (adopting the hosted database's
`_project_id` or minting one). It stays required for the legacy `--dolt-host`
alias, which is the one path that writes the identity
(`contract.WriteProjectIdentity`).

## Topology authority is bd

`dolt_mode` in `<scope>/.beads/metadata.json` is the persisted truth. bd writes
it there and nowhere else (`config.yaml` carries no `dolt.mode`), and it
git-commits the file, so the mode propagates to clones. `city.toml` has no
`[dolt].mode`; adding one back would create a second topology store that can
disagree with bd.

## The ownership journal is intent, not topology

`.gc/scope-ownership.json` is a crash-safe record of an initialization Gas City
started, not a description of a running system. Its states:

- `provider_initializing` — carries the requested `intent` (transport/target)
  and, for an external target, the `endpoint` (host/port/database) the scope
  must initialize against. That endpoint is journaled because it used to live
  only in the initializing process: a `gc init` that died after writing the
  record left every retry unable to reach its upstream.
- `ready` — intent and endpoint are cleared. bd's own binding is authoritative
  from that point; a retained copy would outrank it on a later repair.

The journal keys are `city`, `rig:<name>`, and `path:<abs>` — the last being a
rig detached from `city.toml` by removal, rename, or an interrupted add.

## Provider-owned classification

A scope's beads lifecycle belongs to the provider when **either**:

1. the ownership journal has a record for it, **or**
2. its committed `.beads/ownership-handoff.json` projects a completed handoff,
   **or**
3. bd's own metadata says `backend: dolt` and `dolt_mode: proxied-server`.

Arm 2 is a reader, and on rc.2 nothing writes what it reads: no bd release
performs the handoff yet, and gc will never write that journal — it is bd's
record of bd's own transfer. It is here because the answer it gives gates
whether gc may raise a second `sql-server` over a scope bd owns, so gc
authenticates the record in full rather than trusting its phase field.

Arm 3 is what makes an *un-journaled* proxied scope work. A workspace migrated
in place with `bd migrate from-server-to-proxied-server`, or cloned from a
proxied city, has no journal record, and classifying it as legacy meant
`gc stop` and `gc doctor` skipped it entirely while bd happily ran its
processes. A scope classified this way is `ready` by construction, and its
transport/target come from the binding (metadata plus the
`proxied_server_client_info.json` sidecar), never from the journal.

Malformed metadata is an error, not a legacy classification. Guessing who owns
a live Dolt process is how a scope ends up with two.

The same classification is the fence on gc's own managed-Dolt verbs: `gc
dolt-state start-managed`/`stop-managed`/`probe-managed` refuse a scope it
answers yes for, so an un-journaled proxied city cannot get a second,
gc-managed `sql-server` raised over bd's proxy root.

**Inheritance is downward only.** A fresh rig becomes provider-owned only when
the *city* already is. A rig added to a grandfathered GC-managed direct city
stays on the legacy inherited-city path — a database on the city's one managed
server — because journaling it would run a bare `bd init --server` in the rig
and give the city a second Dolt lifecycle owner that the dolt pack's orders and
backups do not cover. Converting an existing city is `bd migrate`'s job, not a
side effect of `gc rig add` or a re-run of `gc init`.

**Refusal.** bd commits `metadata.json` and gitignores the store itself, so a
clone of a proxied workspace carries `dolt_mode: proxied-server` without any
data. Serving it would silently create an empty store that reads as an empty
tracker. `gc start`, `gc rig add`, health and recover refuse such a scope with a
typed error before invoking bd at all; `gc stop` still reaches it, because a
refusal to clean up is not a safety property.

## Stop semantics

`bd dolt stop` for provider-owned scopes runs **last** on every stop path:

```
controller (agents drain with it) -> sessions -> orphan sessions ->
runtime server teardown -> bd dolt stop per provider-owned scope
```

The order is load-bearing. `BEADS_DOLT_AUTO_START=0` is **inert** on bd's
proxied path — every ordinary command short-circuits into the proxied UOW
provider (beads `cmd/bd/main.go:1758`) before auto-start policy is read — so
**any bd read restarts the proxy and its Dolt child**, measured at ~0.6s. A
dashboard sample, a `gc doctor` under a running controller, or one straggler
agent surviving the stop brings a pair back up; with a finite idle timeout it
retires again after T to 1.5T instead of staying for good. `applyProxiedDoltEnv`
therefore drops the variable for proxied scopes rather than projecting a
promise bd does not keep. On a scope whose proxy already retired, `bd dolt stop`
is a no-op that exits 0; during an idle exit's shutdown GC it kills the pair
promptly and skips the GC.

Stop is re-runnable. `bd dolt stop` is idempotent on the proxied path (exit 0,
`stopped`/`verified` true, with or without a live proxy); on the direct path bd
exits 1 with "dolt server is not running", which the adapter maps to success so
a second `gc stop` is a clean no-op.

The fan-out covers the city, every configured rig (each workspace gets its own
proxy root, so each needs its own stop), and — for retiring operations only —
every record in the journal, whatever its key. Start deliberately does *not*
reach detached records: reviving a rig the operator removed is worse than
leaving it alone. A `city.toml` that no longer parses does not block the stop
fan-out either; stranding bd's processes behind a config error is the same leak
by another route, and that is precisely the case where the journal's
`rig:<name>` records are the only remaining list of what this city owns.

A retiring op attempts **every** scope before it reports anything. One rig whose
`bd dolt stop` refuses — bd declines an unverifiable proxy record without
`--force` — must not leave the rest resident, so failures are collected and
returned together. gc does not escalate to `--force`: rc.2 exposes the
force-eligible condition only as message text, and signalling a PID bd could not
identify is irreversible. Health reports the same way, so one bad scope cannot
hide the state of the others.

## Suspension is quiescence

A suspended rig, and every scope of a suspended city, gets no bd call from gc:
any bd read restarts a bd-owned proxied scope's proxy and Dolt child, so a
periodic read would keep a suspended scope warm for good.

- **Not touched:**
  - the controller's rig caches: a suspended rig's cache pauses its periodic
    reconcile from the next tick on, with no reload, and a rig suspended at
    startup is not primed;
  - the autoclose sweep: a close due in a suspended rig waits for it to resume;
  - demand, both order-tracking watchdogs and `gc order sweep-tracking`, the
    completions sweep, convergence, and the closed-bead worktree reaper;
  - `beads-health`, `gc start`'s readiness pass and its one-shot
    `bd recompute-blocked`, which runs on the first tick after the scope
    resumes instead;
  - `/status` work counts, which report the rigs they left out in
    `work.suspended_rigs_excluded`, and the dashboard rig probe;
  - every order and pack script that enumerates rigs. They read
    `gc rig list --json`'s `suspended` and skip the rig, or skip a bead whose
    prefix belongs to it: reaper, jsonl-export, orphan-sweep, renudge,
    cascade-nudge, notify-on-human-gate-creation, cross-rig-deps and
    mol-dog-backup. The list is read once, when the script starts, so a run in
    flight when the rig is suspended can still visit it once. The controller's
    next retire undoes that, and the suspended-rig acceptance row waits for
    those runs before it asserts.
- **An order pass starts nothing for a suspended scope.** It reads the
  suspension again immediately before each tracking bead, and an order is
  skipped when either its own rig or its pool's rig is suspended. The webhook
  receiver does not check suspension: a delivery for a suspended scope still
  starts its run.
- **A suspended city with no running session is quiescent.**
  - Its tick runs no bead-store phase, and only workspace services are still
    supervised.
  - The order lane and the completions, autoclose, route-recovery and orphan
    backstops stand down.
  - Every cache pauses its reconcile (`beads.WithReconcileGate`).
  - A config change made while it is quiescent is applied on the first tick
    after resume.
  - The per-session `gc nudge poll` sidecars (the legacy nudge_dispatcher)
    exit before their next store read once the suspension has stopped their
    session, because each read would restart the pair the controller retired.
    Their queued nudges wait for the resume.
- **Retire on suspend, converging on live state.** Once a suspended scope's
  sessions have been drained, and none of the controller's off-tick store work
  (autoclose runs, completion facts, order passes, order runs, order gate
  reads, the async session starts and drain-ack stops it dispatched) has been
  in flight for a whole tick, the controller
  stops its pair with the lifecycle `stop` op (`bd dolt stop`), the same op gc
  stop runs last. A drain-ack stop empties the provider's session list before
  it releases its runtime lease in the session store, so the empty list alone
  does not mean the last write has landed.
  - The caches' own background reads count as that work: a reconcile cycle
    (from before it asks its gate, so the gate is asked once and the cycle's
    later reads are still seen), `PrimeActive` and `Prime` (`beads.WithStoreWork`).
  - So do order runs, tick-fired and webhook-fired, from before each run's
    goroutine starts until its tracking bead is closed; an order pass in
    progress; and each open-work gate read until it returns, which can be after
    the pass stopped waiting for it. A slow gate or a long run therefore holds a
    suspended city's pairs until it returns.
  - So does the bead event watcher's backlog. It applies events off the tick,
    and applying one reads the stores (the session list's confirmation read of
    a closed session's bead), so the retire waits until the watcher has applied
    every event the log holds. An unreadable log head counts as pending.
  - These waits gate city quiescence (`enterBeadsQuiescenceIfDue`) only. A
    rig suspended on its own is retired once its sessions are gone, and a late
    read that restarts its pair is undone on a later tick. The waits also leave
    out three gaps, each bounded by the same convergence: a prime that starts
    before the controller state exists, a backlog that builds while the watcher
    is between retries, and an event check whose backing read outlives its
    deadline.
  - A rig is stopped when its own sessions are gone; the city and every rig
    when nothing runs at all.
  - The check reads the proxy record and the process table, never a store.
    The controller stops a proxied pair *whenever it finds it running*, so a
    late touch that restarted it is undone on the next tick instead of
    leaking a never-idle pair.
  - With no controller running, `gc rig suspend` and `gc suspend` stop it
    directly.
  - A rig that shares the city's proxy root is not stopped on its own, because
    its pair also serves the city.
  - Resuming lets the next read restart the pair.
- **Deliberate touches still reach a suspended rig.** An operator's
  `gc bd --rig` or `gc order run --rig` is not a poll. The pair it starts is
  stopped again on the next tick.

## Idle policy

bd's proxy retires itself and its Dolt child after an idle timeout, and the
next bd command restarts them (about +0.5s). gc passes that timeout explicitly
to every proxied scope it creates, from `gc init`, `gc rig add` (the Go
initializer and both provider-script arms, which die without it) and
`gc beads city migrate-proxied`. Both proxied targets get it: local and
external alike own a *local* proxy plus its Dolt child, only the data upstream
differs. Passing it is also what makes bd write the client-info sidecar the
lifecycle reads.

| knob | where | notes |
| --- | --- | --- |
| `[beads] proxied_idle_timeout` | city.toml | Go duration; `"0"` = never; unset = default `30m`. A finite value must be at least `1m`. A `[beads]` fragment that omits it keeps the root's value. |
| `beads_proxied_idle_timeout` | `[[rigs]]` | Per-rig override (`RigPatch` too). Ignored, with a warning at init and in doctor, for a rig that shares the city's proxy root. |
| `GC_BEADS_PROXIED_IDLE_TIMEOUT` | environment | Overrides both, for tests and diagnosis; may go below `1m`. gc projects the resolved value into the provider script's init env under this name. |

Precedence is env > rig > city > default (`config.ProxiedIdleTimeoutFor`).

**Encoding toward bd.** `0` is passed as `--proxied-server-idle-timeout 0` /
`--idle-timeout 0`, which bd persists as `"idle_timeout": -1` (`IdleTimeoutNever`);
a finite value is passed as a Go duration (`30m0s`) and persisted in
nanoseconds.

**Shared roots.** Whichever scope's bd spawns a proxy decides its timeout from
its *own* sidecar (beads `uow_factory.go`). On a migrated city one proxy serves
hq and every rig, so every scope on that root carries the city's value.

**Existing scopes.** bd has no verb that changes an initialized scope's idle
timeout (`bd init` refuses or no-ops, `bd migrate` reports "already proxied",
`bd dolt set` has no such key), and gc never edits bd's sidecar. So the value
applies at creation only; a scope keeps what it was created with (`-1` for
every scope gc made before 1.5.1), and `gc doctor`'s `proxied-idle-timeout`
check reports the drift as an advisory. gastownhall/beads#7239 asks for
`bd dolt set idle-timeout`; with it, `gc start` can apply the configured value
to existing scopes.

**Why 30m.** bd 1.3.2's idle watcher samples open connections every `T/4`
instead of tracking the last close, so a scope polled with short connections
still retires every T to 1.5T. Each retirement costs a `DOLT_GC` that can stall
the next opener for 8-12s on a loaded host (bounded only by bd's 15s open
deadline), plus ~0.7 CPU-s for the respawn. At 30m that is ~1.6 cycles an hour
on a busy scope; 5m measured 6-9 and 30s 46-81. In exchange every pair gc used
to leak forever — a stray read after `gc stop`, `gc init --no-start`, `gc rig
add` on an unstarted city — retires within 45 minutes. Revisit toward 10m once
bd measures idle from the last close (gastownhall/beads#7240) and stops
stalling opens behind the exit GC (gastownhall/beads#7241).

**Invariant.** gc's periodic backstops must touch a quiet scope less often
than that scope's idle timeout; anything that must react faster reacts to an
event, not a poll. Otherwise gc decides the scope's liveness and the timeout is
dead config. Today a running city still touches every non-suspended scope
every ≤31s, so on a running city a finite timeout mostly bounds leaks rather
than saving memory; suspended scopes are left untouched (see "Suspension is
quiescence"), and activity-gated backstops for quiet scopes are follow-up work
(`engdocs/design/idle-controller-call-rate.md`, Pillar 3).

The opt-in proxied-native lane admits a long-lived native open only on a
never-idle proxy (a pool held across an idle exit is pinned to a dead
generation), so with a finite timeout a `GC_BEADS_PROXIED_NATIVE=1`
controller's long-lived handles read through bd, with verdict
`idle_policy_finite`. Short-lived opens (a CLI command, doctor) are still
served natively. A proxy whose `proxy.pid` carries bd 1.4's `control_proto`
marker serves its data port to bd's BDPROXY1 handshake alone, so the lane
declines every open on it, short- or long-lived, from the record and before
any dial, with the terminal verdict `data_auth_required`; reads take the bd
front door. The linked beads library's own proxied arm (`OpenBestAvailable` on
a proxied-server workspace) speaks that handshake, but the lane does not take
it. That open replays bd's dolt-ignored schema lane
(`ignored_schema_migrations`) without consulting it, and gc's cursor gate
cannot read across the handshake to run first. The arm also starts a missing
proxy from the first `bd` on gc's `PATH`, not the city's pinned bd. Serving
these proxies natively needs a cursor read that runs before the open and
migrates nothing.

Readiness is a single `bd ping`, with no outer retry loop: bd's provider open
already waits up to 15s for the proxy endpoint and then up to 30s for the Dolt
child. Gas City widens the operation budget to 60s for owned proxied
start/ensure-ready/health/recover instead of stacking a second wait on top of
bd's.

Never call `bd dolt start` or `bd dolt status` on a proxied scope: neither is
proxied-aware in rc.2, and `start` would launch a second unmanaged `sql-server`
over the same data directory.

## Topology matrix

Proving the default works says nothing about the shapes it did not change, and
those are where this feature broke things. `TestBeadsInitTopologyMatrix`
(`test/acceptance/beads_topology_matrix_test.go`) walks every supported way to
initialise a beads scope through the same command list — init, doctor, `gc bd`
create/list/show, `gc rig add`, `gc start` with the default pack composition,
`gc status`, `gc stop`, `gc start`, `gc stop` — against a real bd and a real
dolt, and measures each against the shape it is supposed to produce. The shapes
themselves live in `test/acceptance/helpers/beads_topology.go`, so adding one is
a table entry.

| shape | selector | topology | ownership journal |
| --- | --- | --- | --- |
| M1 proxied-local | none (the default) | `bd db-proxy-child` + its own `dolt sql-server` under `<scope>/.beads/dolt` | city and rig, ready |
| M2 direct-local | `--beads-transport direct --beads-target local` | one bd-owned `dolt sql-server` per scope, recorded in `.beads/dolt-server.pid`/`.port` | city and rig, ready |
| M3a direct-external (alias) | `--dolt-host/--dolt-port/--dolt-database/--dolt-project-id` | none local; a database somebody else operates | none — canonical city endpoint |
| M3b direct-external (selector) | `--beads-transport direct --beads-target external` plus the endpoint | none local; bd persists the upstream in `metadata.json` | city and rig, ready |
| M4 proxied-external | `--beads-transport proxied --beads-target external` plus the endpoint | a local `bd db-proxy-child` fronting the external server, no local Dolt child | city and rig, ready |
| M5 legacy GC-managed | a gc built before the journal | gc's own `sql-server` under `.gc/runtime/packs/dolt`, rigs inherit it | none, and none may appear |
| M6 doltlite | `GC_BEADS_BACKEND=doltlite` | none at all | none |
| M7 deferred | `GC_DOLT=skip` | nothing at init; `gc start` finishes it into M1 | `provider_initializing` at init, ready after start |

Where a shape legitimately cannot do a step, the matrix pins the typed outcome
rather than skipping: M6 records the refusal `gc bd create` returns, because
`gc init` never runs the adapter's doltlite init op and no embedded store is
created — a limitation that predates this work and is equally true on main.
M3a and M5 are allowed one doctor failure before their first `gc start`
(`custom-types:city`), because a store gc did not create carries whoever's bead
vocabulary made it until gc's lifecycle has run over it once. After start there
are no allowances.

M3a and M3b both need a hosted database; the fixture provisions M3a's with
`bd init --server` out of band, because the `--dolt-host` alias binds a city to
a database somebody else operates rather than creating one.

Running it locally:

```bash
GC_ACCEPTANCE_BD_BIN=/data/tmp/bd-rc2/bd \
GC_ACCEPTANCE_LEGACY_GC_BIN=/data/tmp/gc-dolt-takeover/gc-main \
TMPDIR=/data/tmp make test-beads-topology-matrix
```

One shape at a time while iterating:

```bash
GC_ACCEPTANCE_BD_BIN=/data/tmp/bd-rc2/bd TMPDIR=/data/tmp make test-acceptance \
  ACCEPTANCE_TIMEOUT=20m \
  ACCEPTANCE_GO_TEST_FLAGS='-count=1 -v -run TestBeadsInitTopologyMatrix/M4'
```

Both variables are documented in `TESTING.md`. Without an rc.2 bd the whole
matrix skips, so CI is unaffected; without `GC_ACCEPTANCE_LEGACY_GC_BIN` only
the legacy shape skips.

## Migrating a legacy GC-managed city (the supported rc.2 path)

`gc beads city migrate-proxied` is the **only** supported way to move an
existing GC-managed direct city onto the proxied default on rc.2:

```
gc stop  →  gc beads city migrate-proxied [--dry-run] [--json]  →  gc start
```

It is an ordering and residue command, not a second migration: bd's own
`bd migrate from-server-to-proxied-server` does the work, city first, then each
rig. Around it gc supplies the four things bd cannot:

1. **The stopped fence.** bd's running-server precondition consults only its
   own `.beads/dolt-server.pid`, which gc never writes. Migrating onto a live
   gc-owned server commits the mode flip and then cannot start the proxy,
   because Dolt still holds the exclusive data-dir lock — the scope is unusable
   until the old server dies. gc refuses instead, and re-checks immediately
   before each `bd migrate`, not just once at entry.
2. **`dolt init` in the city's data directory**, and only there, and only when
   `.dolt/repo_state.json` is missing. gc's multi-database data dir was never a
   Dolt repository, and bd's root validator requires one.
3. **The rig's relative `dolt_data_dir`.** Every legacy rig's database lives
   inside the *city's* data dir. The value must be relative: beads strips an
   absolute one on save, and bd saves the config mid-migration.
4. **Residue retirement.** The canonical config rewrite drops gc's endpoint
   keys and `dolt.mode`, and gc's own `.gc/runtime/packs/dolt` publication and
   `.beads/dolt-server.port` mirrors are retired by the command.

Every scope it will not touch is refused by name, and the refusals are the
point: a provider-owned or handed-off scope, an external endpoint, an embedded
or non-Dolt store, and a rig that owns a store of its own. An already-proxied
scope is a no-op. Each scope is independent and idempotent, so a partly failed
run is finished by running it again; `--dry-run` prints the exact per-scope plan
and writes nothing. Procedure, refusals and recovery:
`engdocs/runbooks/beads-migrate-proxied.md`.

## Deliberately not done

- **Native SQL over the proxy.** Proxied scopes read and write through the bd
  CLI (`BdStore`). Dialing `127.0.0.1:<proxy.pid port>` on the MySQL wire is
  feasible — rc.2 has no supported library open for a proxied workspace — but
  connection-lifetime ownership, idle semantics and proxy identity are a
  separate design. The CLI front door costs a fork per operation, which is a
  real regression for controller-heavy cities.
- **The journaled legacy→bd ownership handoff.** Not available on rc.2, and no
  part of it ships here. An earlier revision of this branch carried a hidden
  `gc dolt-state handoff-inspect`/`handoff-stop` protocol for bd to drive gc as
  a subprocess. That shape is withdrawn: **bd never calls gc.** bd spawns
  nothing but `dolt`, it has no provider, hook or callback into its caller, and
  everything it needs about the caller arrives as command-line input. A
  transfer built the other way round makes bd's ownership journal depend on a
  binary it cannot verify, and makes gc's refusals reachable only through bd.

  When the handoff does land it will be **gc-orchestrated over bd verbs**: bd
  grows a phased, journal-driven `bd migrate ownership-handoff`
  (`prepare` → `legacy-gone` → `configure` → `verify` → `commit`, with
  `rollback`/`rollback-finish` and a non-mutating `status`), bd owns the
  journal, the replacement server, the fences and the rollback, and gc calls
  those verbs in order — stopping and restarting only its own legacy server in
  between. No such beads tag exists yet, so gc ships no driver for it. What gc
  keeps here is the reading half: the committed-journal projection and the
  three-arm ownership classification, so that a scope bd has taken over is
  recognised as bd's the moment such a journal exists.
- **Remote hosted proxies and Windows/macOS proxied lifecycle.** rc.2 defines
  but does not implement the latter.

## rc.2 refusal matrix

Proxied mode is `[EXPERIMENTAL]` in rc.2 and refuses a list of verbs —
`doctor`, `backup*`, `restore`, `diff`, `flatten`, `migrate*`, `branch`,
`vc*`, `sync`, `--readonly`, `--max-rows`, `--watch` and more. The authority is
beads `cmd/bd/proxy_capability.go`; packs and orders that call those verbs
against a proxied scope fail typed. The dashboard and doctor use `bd ping`
rather than `bd doctor --readonly` for exactly this reason.

`gc doctor` never starts a stopped city's servers. On the proxied path any bd
read of a stopped store starts its proxy and Dolt child (`BEADS_DOLT_AUTO_START`
does not apply there), and they then stay up until the scope's idle timeout.
So before the bead-store preflight and before any store-reading check, doctor
asks gc's own endpoint inspection (the proxy record plus the process table, no
bd call) whether each proxied scope's proxy is running, and decides per scope:

| city | scope | proxy | doctor |
| --- | --- | --- | --- |
| any | suspended rig, or any scope of a suspended city | any | "not checked: suspended", OK; never woken |
| any | any | running | reads it |
| stopped | any | not running | "not checked: store not running", OK; never started |
| running | finite idle timeout | not running | reads it: the proxy retired on its idle timeout, and the read restarts it for one more idle period |
| running | never | not running | "not checked: store not running", **warning**: a never-idle proxy that is down under a running city is a fault |

Every store-reading check, and every fix that needs the store, uses the
stand-in; checks that do not read the store run as usual. The
`proxied-endpoint` account reports a finite scope with no proxy record as idle
rather than as a gap.

`beads-health` (`gc beads health`) and the dashboard's per-rig probe follow
the same rule without the doctor stand-ins: a scope whose proxy retired on its
finite idle timeout counts as healthy and is not pinged, and a suspended rig or
city is neither pinged nor started at `gc start`. A never-idle scope with no
proxy is still pinged and recovered.

`backup*` is on that list in rc.2 and v1.3.0, and it is the one refusal with a
data consequence: there, a proxied scope has no backup, by anyone. gc cannot
register a Dolt backup against a proxy root it does not own, and
`mol-dog-backup` backs scopes up only through `bd backup`, which that bd
refuses. The store under the proxy root is the only copy; copy it out of band.

beads hotfix/1.3.1 lifts the refusal: `bd backup init/sync/status/restore/remove`
work on a managed-local proxied scope, so `mol-dog-backup` registers a
destination (`bd backup init`) when a scope has none and syncs it
(`bd backup sync`) like any other scope.

The per-scope doctor checks stay quiet on a proxy root — there is nothing for
gc to register, and `rig:<name>:dolt-backup`'s message says only bd can back it
up. The city-level `proxied-backup-coverage` check asks each proxied scope's
pinned bd with `bd backup status --json` and follows the answer, not a version
string. It asks only about a scope whose proxy gc's endpoint inspection (the
proxy record plus the process table, no dial) shows running: on bd 1.3.1
`backup status` sizes the database through the proxy, which would start a
stopped scope's proxy and Dolt, and doctor never starts servers. Other scopes
read "not checked: store not running"; suspended rigs are left out, and the
check is registered only when the bead-store preflight passed. All scopes share
one 45s deadline with at most four bd calls at a time.

- bd refuses (`proxy.backup.unsupported`, v1.3.0): an OK-status advisory that
  names the scopes and says the store is the only copy — a permanent warning
  would be a line nobody can clear.
- bd answers: the check verifies a destination is configured and its
  `last_sync` is within 24 hours, and warns (advisory severity) for any scope
  with no destination, no sync, a stale sync, or an unreadable status. That gap
  is one the operator can close, with `gc order run mol-dog-backup` or
  `bd backup init <url>` then `bd backup sync` in the scope.
