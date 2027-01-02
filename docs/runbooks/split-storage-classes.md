---
title: Move a City's Infrastructure Classes onto Their Own Store
description: Config swap, one operator command, and the boot refusal that stands between them — plus what to check before, during, and after the cutover, and how to roll back while rolling back is still free.
---

Every city stores six kinds of state. One is the **work ledger** — the tasks,
epics, bugs, and convoys people and agents actually reason about. The other
five are **infrastructure**: the execution graph, session lifecycle, messaging,
orders, and the nudge queue. A city with no `[storage]` section keeps all six
in the work ledger.

They do not have to. `[storage]` in `city.toml` assigns each class to a named
binding, and this build serves one split: work stays on the work ledger, and
the five infrastructure classes move to a single SQLite bead engine. A city
created by `gc init` is born split: it carries that section from the start,
creates the binding on its first boot, and has nothing to migrate. On a
production-scale city that measured **130–250× lower latency for
infrastructure-class reads** than serving them from the work ledger, because
those reads stop competing with the work ledger's own traffic.

This runbook is the whole cutover for a city that predates the split, or
that `gc init` created single-store (`--storage=single`, a remote session
runtime, or a bd a split city does not run). It is short because the design
is: swap the config, run one command, start the city.

For what split storage is and what it changes, read
[Understanding Sessions and Split Storage](/guides/understanding-sessions) first.

## Before you start

- **Take a backup.** The migration proves equality before recording anything,
  and it backs up every work-store row before clearing it, but it is still the
  moment your city's infrastructure state moves between stores. Back up the
  city directory.
- **Know which side you are on.** `gc storage status` answers it, read-only,
  and never creates the database it reports on.
- **Rehearse the cutover.** `gc storage preflight` runs every check the
  migration runs, against a live city, without migrating. Run it before you
  schedule the window, not inside it — but after Step 1, since it resolves its
  destination from `[storage.classes]` and has nothing to check until that
  section names a binding.
- **Stop the city.** The migration refuses while a controller is live, while
  the city is registered with the supervisor, and while any of its sessions
  runs, and it asks you to attest that nothing else is writing either.
  `gc stop` handles the city; the attestation is yours.
- **Cities on an out-of-tree provider do not take this path.** A city born on
  a provider a downstream fork compiled in creates its binding at first boot
  and moves nothing. This command's one source is the work store.

## The short path: `gc storage split`

`gc storage split` runs Steps 1 to 4b below as one command, on a stopped
city that authors no `[storage]` yet:

```
gc stop
gc storage split --dry-run            # the rehearsal: gc storage preflight --split
gc storage split --fleet-stopped
gc start
```

Before you stop the city, find every `gc` an agent can run: the first one on
the PATH agent sessions get (`[workspace.env]`'s `PATH` when the city sets
one, otherwise your `PATH` with `~/.local/bin` and `~/bin` ahead of it and
`~/go/bin` after it), and any other a provider's or an agent's own `PATH`,
or a remote host, gives its sessions. Each must be 1.6.0 or later, the
version floor the split writes; replace or remove an older one. An older gc
does not read the split, so it writes infrastructure beads into the work
store, where they are stranded. The rehearsal checks only the first `gc` on
the session PATH.

Two kinds of build have no release version to compare, and are reported
rather than refused: a `dev` build, and a `go install …@<ref>` build, whose
Go pseudo-version (`v1.5.2-0.<date>-<commit>`) names a commit, not the
release its prefix suggests, though `gc version` prints only that prefix. A
`gc` the rehearsal cannot read the build of (a wrapper script around the
real binary) is reported too. Make sure each such gc is built from a commit
that has the split.

In order, under one controller lock and one maintenance window, it:

1. rehearses the split (`gc storage preflight --split`) and refuses, writing
   nothing, on any blocking check, a `gc` on the session PATH older than the
   version floor among them. A copy that will exceed `--time-budget` is
   a note, not a refusal: the run pauses (exit 75) and the same command
   continues it;
2. snapshots the work store and every rig into `.gc/snapshots/` and pins the
   snapshot;
3. runs legacy's demand-migration repairs once, when the split city will run
   the v2 reconciler, so the rows it copies are the repaired ones;
4. appends the `[storage]` block from Step 1 to `city.toml`, keeping every other
   byte, and writes `.gc/min-gc-version` (1.6.0, or a higher floor already
   there): a gc that reads that file refuses a split city when it is older;
5. migrates the city (Step 4), then imports every rig (Step 4b);
6. checks the result as `gc storage status` and `gc doctor --check
   storage-split` do, then names `gc start`, the rollback and the snapshot.

It records each step in `.gc/storage-split.journal.json`, with `city.toml`'s
bytes from before the split. Run the same command again, with the same
`--force` attestations, to continue a split that stopped: on its time
budget, on a rig whose import refused (the city is split and serves
meanwhile, and `gc doctor` warns until the split finishes), or because the
run was killed. A split that stopped before it wrote `city.toml` starts over,
because the city may have run since.

It takes the same attestations as the commands it runs:
`--force=remote-runtime` for a city whose sessions run on remote hosts (they
refuse mail, nudges and session lookups until worker-site transport exists),
and `--force=shared-store:<identity>` for a work or rig store another
registered city uses, with that city stopped by `gc supervisor stop --wait`.
A bare `--force` refuses.

**Rolling back.** Before the city's copy converges, `gc storage split
--abandon --fleet-stopped` puts `city.toml` back, puts the version floor back
as it was before the split (or removes it if there was none), deletes the rows
it copied into the binding, and unpins the snapshot. A split stopped before it
wrote `city.toml` only has its journal closed and its snapshot unpinned. After that, run
`gc storage migrate --to-work --fleet-stopped` ("Reversing the split" below).
It copies the binding's rows back and, when `city.toml` is still the file the
split wrote, restores the file's bytes from before the split. A reverse of a
split that stopped (on a rig, say) leaves the split's journal open, and
`gc doctor` warns about it: `gc storage split --abandon --fleet-stopped` then
closes the journal and unpins the split's snapshot, and changes nothing else.

The rest of this runbook is the same cutover, one command at a time.

## Step 1: author the split

Add the class map and the binding it names. Either half may live in an include
fragment — `[storage]` composes across layers and is validated for
completeness only after every layer merges. `examples/storage/` ships both
halves as a reference.

```toml
[storage.classes]
work = "work"
graph = "infra"
sessions = "infra"
messaging = "infra"
orders = "infra"
nudges = "infra"

[storage.bindings.infra]
provider = "sqlite-beads"
path = ".gc/store"
```

All six assignments are required once `[storage]` exists. This build serves
the whole split or none of it: either every class names `work`, or work names
`work` and all five infrastructure classes name one shared binding. Anything
else is refused at startup rather than routed halfway.

**The config swap comes first, and it is deliberate.** The migration resolves
its destination from `[storage.classes]`, so it cannot run until the config
says where the destination is. Between the swap and a proven copy your city is
configured to read a binding that does not hold its state — which is exactly
why the next thing that happens is a refusal, not a boot.

## Step 2: watch the boot refuse

Start the city. It will not start. The refusal counts what tripped it, by
class and type, and names up to five of the ids (never a title or a body):

```
gc start: the work store holds 412 infrastructure bead(s) (workflow/formula
steps 300 [molecule 40, task 260]; mail 52 [message 52]; sessions 48 [gate 6,
session 42]; order runs 12 [task 12]; ids gc-101, gc-102, gc-103, gc-104,
gc-105 and 407 more), and no convergence marker exists at
<path>/.gc/store/infra.migrated. [storage.classes] assign
graph/sessions/messaging/orders/nudges to binding "infra", and a city with no
marker starts only over a work store that holds no infrastructure bead; over
work beads alone it would have started. This boot also could not read that
binding: the binding root <path>/.gc/store does not exist, which reads the
same whether this city never cut over or its binding is not mounted right
now. A binding root nothing has created yet is the normal state before a
first start, but an absence read from a directory this boot could not look
inside is not evidence: if <path>/.gc/store is a volume that is not mounted,
mount it and start again, because copying the retained work store onto a
bare mountpoint leaves two divergent infrastructure stores. A city that has
never run has no infrastructure state of its own, so for a new city these
rows come from ANOTHER city, or an older single-store city, that used this
store. If this city IS that older city adding [storage] (or its successor,
and that city will never run again), run `gc storage migrate --from-work`.
It copies these rows into binding "infra" and then DELETES them from the work
store, so run it only if no other city, on this machine or any other, uses
this store: this command cannot see a city on another machine. Otherwise
start this city on a store without them (an empty or work-only project); one
store per city. Boot never migrates. See
docs/runbooks/split-storage-classes.md, "Starting a split city on a store
that already has beads". Do NOT revert [storage.classes] to "work": the
binding is not provably empty (the binding root <path>/.gc/store does not
exist, ...), so the revert would abandon every infrastructure bead that
exists only there. Resolve the reason above and start again.
```

On this path the city upgrading in place *is* the older city the message
describes, so the migration below is the remedy. The binding root does not
exist yet because nothing has created it; that is expected here.

This is the design working. **Boot never migrates.** A booting binary cannot
know whether some other process is still writing to the source, so it refuses
and names the command an operator runs deliberately, with the city stopped.

## Step 3: rehearse it before you take the window

```
gc storage preflight
```

Runs every check the migration runs against a **live** city — and copies
nothing, creates nothing, takes no migration guard or controller lock, and
publishes no event. It exists because the migration's refusals are all correct
and all arrive at the worst possible moment: with the fleet stopped and a window
running. It also reports, per rig, what `gc storage migrate --from-rigs` would
do there (see "Step 4b: import each rig").

Pass it the `--force` attestations you will pass to the migration (see "Step 4:
run the migration"). What they lift there is lifted here, and the command
preflight prints for the window carries them:

```
gc storage preflight --force=shared-store:<identity>
```

The checks that most often stop a real cutover, and what each wants from you:

| Block | What it means | What to do |
| --- | --- | --- |
| `remote stage` | This directory is a remote stage of another city (a K8S pod or an SSH host). Its infrastructure classes are served by that city's controller host. | Run the migration on the controller host's city. |
| `runtime` | The city runs its sessions on a remote runtime (`k8s`, `hybrid`, `ssh:`, `exec:`), or this host cannot list every session, so the migration cannot prove none is running. | Fix the listing, or accept that remote sessions refuse infrastructure-class commands (mail, nudges, session lookups) until worker-site transport exists, and attest it with `--force=remote-runtime`. |
| `shared store` | Another registered city uses this city's work store. Under `--force=shared-store:<identity>` it still blocks on rows that name another city's scope, and on an attestation that finds no registered city on the store. | If this city is the only writer of what it migrates, attest the identity the block prints. Move rows that name another city's scope first: no attestation covers them. Register an unregistered co-tenant again (`gc register <path>`). |
| `rig scopes` | A rig's graph rows have a shape the rig import cannot move without a cross-store edge (an open `tracks`/`parent-child` edge between a graph row and rig work, open work blocked by an open graph row), or a rig store cannot be read. | Do what the named fix says (close the workflow or convoy, finish the work, or remove the edge), or restore access to the rig. Rig history, closed or suspended, no longer blocks: each rig is a `[note]` with what its import would move. |
| `served binding` | This city already served its infrastructure classes from a different binding. | Verify or recover that binding first. Removing the note is your attestation that you have. |
| `edge payloads` | The work store cannot be asked what its dependency edges carry — `waits_for` gates store a payload there. | Rehearse on the running city: preflight opens the work store as it finds it, and a stopped managed or proxied city has no server to read. The migration itself starts the provider for its run (Step 4). A store that stays on the bd CLI lane is refused there by the reason it stayed: executable bd hooks (remove or disable them for the window, or wait for ga-qcpgy), schema skew (once every bd that shares the work store runs this build's beads series, bd's consent to migrate it: `bd migrate schema`, or the form bd asks for, such as `bd migrate schema --force` with the city stopped on a proxied-server store), or `GC_BEADS_FORCE_FALLBACK=1` (unset it). The migration probes every edge it and its clear read, cross-store edges included, before writing anything. A generic exec store (one not backed by bd: not `gc-beads-bd`, not `gc-beads-k8s`) is not refused: its protocol carries no payload, so its edges are copied carrying none and the manifest records `#gc:source-payload-blind exec`. A `gc-beads-k8s` store with an edge to read is refused: bd holds payloads the exec protocol cannot report, and no native lane serves it yet, so keep that city unsplit. |
| `destination` | The binding already holds beads this migration did not write. | Find out whose they are before letting a copy overwrite them. |

The `shared store` row judges the city as the migration will, with the city
stopped. A store on the Dolt server gc manages for the city is named by the
data directory that server serves (`<city>/.beads/dolt`), not by its port,
which can change at every boot and is gone once the city stops. The identity
preflight prints on the live city is the one the migration checks inside the
window, and another city's managed server is never the same store, whatever its
database is called.

It exits non-zero when the migration would refuse for something you have to go
and fix. **That is a different question from `gc storage status`**, which exits
non-zero whenever the city is not yet serving from its binding — the ordinary
state of every city with a cutover still ahead of it. A city that preflight
clears will still fail a `status` gate until it has actually migrated.

Before Step 1, on a city with no `[storage]` yet, `gc storage preflight
--split` rehearses the whole split as if the default block (the one
`gc init --storage split` writes) were already in `city.toml`, and writes
nothing. On top of every check above it prints the session reconciler the
split city would resolve to (and, under v2, the boot census v2 refuses over),
the lane the migration's window would open the work store on, the id floor it
would set, and **estimates**: how long the copy and the clear take, how much
disk the snapshot (of the work store and of every rig with a store of its
own), the binding and its WAL need, and how many times
`--time-budget` (default 30m) would pause the run. Each estimate is labeled
ESTIMATE and names its basis: the row and edge counts it read, and rates
measured on a loaded host (the native-Dolt clear costs about 62 ms an edge in
batches; the proxied, bd CLI and exec lanes remove an edge per call, and
their figure is a floor). It starts nothing: on a city whose bead-store
provider is down, or whose proxied server is stopped, it says so, names what
lets a later run read, and runs no check that reads a store, so rehearse on
the running city. A suspended rig or city is left stopped and named with the
command that resumes it; a proxied server that retired on its idle timeout
while the city runs is read, as `gc doctor` reads it. `gc doctor`'s
`storage-split` check reports the
binding's verdict on a split city; on an unsplit one it stays cheap (the
reconciler the split city would resolve to, and whether the provider is up)
and leaves the rehearsal to this command. A city that already carries a
convergence marker for the split binding (a migration backed out by removing
`[storage]`) is refused here: restore the block instead of migrating again.
Ready names the window's commands in order, starting with
`gc storage snapshot --work --fleet-stopped` (with `--rigs` when the city has
rigs), which the disk estimate counts and the migration does not take, and
running the migration under the `--time-budget` its pauses were estimated
against.

It reports rather than refuses what stopping the city ends: a **live
controller**, named by PID; the city's registration with the supervisor; its
running sessions; and, under `--force=shared-store:`, the other cities on the
store, whose controller locks the migration takes. None of them affects the
exit code. Stopping them is the next thing you were going to do anyway, and
blocking would mean the command for planning a window could only be run from
inside one. And `--fleet-stopped` is **never checked**, here or anywhere: it is
an operator attestation precisely because no process can verify it, and
preflight says so rather than letting a clean report read as broader than it
is.

A split can also release maintenance a large work store was starving. The core
reaper runs its steps in order under one run budget, and on a work store
holding many infrastructure rows the early steps can spend it every run. Its
later steps, such as auto-closing stale issues (step 5), then never run. Once
the split moves those rows out, the first reaper run after it reaches those
steps and acts on everything that was eligible all along: one city closed 98
stale work beads in a single run. Before the window, look at the reaper's
recent `order.skipped` events and its summary's `budget_skipped:` field, which
names each `<scope>@<step>` the budget kept from running. If later steps have
been skipped, expect that burst.

The reaper does not close a burst on its own. When step 5 finds more stale
issues in the city scope than `GC_REAPER_STALE_ISSUE_BURST_MAX` (default 25),
it closes none of them that run: it records an anomaly, which escalates as
`ESCALATION: Reaper anomalies detected` and names the count, reports
`stale_issues_held:<N>` in its summary, and records the held step in the
order's `order.skipped` outcome. It holds them every run until you release
them:

```
# Run the reaper by hand. It holds the burst again and prints the held issue
# IDs and the command that releases exactly that many.
gc order run reaper

# Once you have reviewed them, release them for this one run. <N> is the
# count the previous run held.
gc order run reaper --var GC_REAPER_STALE_ISSUE_BURST_ACK=<N>
```

The acknowledgement compares only the count. If the backlog's size changed
since the run you reviewed, the run holds it again and says that the
acknowledgement does not match. If its size stayed the same while some of its
issues changed, the run closes the ones you did not review too, so release
right after you review.

To let larger bursts close without review, raise the max in `city.toml`;
`0` turns the guard off:

```toml
[[orders.overrides]]
name = "reaper"
env = { GC_REAPER_STALE_ISSUE_BURST_MAX = "100" }
```

A value set in the order's env applies to every run until you remove it.
Never set `GC_REAPER_STALE_ISSUE_BURST_ACK` there: it would release any later
burst of that size unseen.

## Step 4: run the migration

```
gc stop
gc storage migrate --from-work --fleet-stopped
```

`--from-work` names the source explicitly. It is the only source this build
carries, and passing nothing refuses rather than defaulting, so a source added
later cannot inherit this one's behavior by silence.

`--fleet-stopped` is your attestation. The command proves on its own that no
controller is live on the city; it cannot prove anything about a stray `bd`,
a rig-side script, or a second gc process, so it asks you to state it.

`--force` attests a named hazard the command otherwise refuses over. It is
repeatable, and a bare `--force` refuses:

- **`--force=remote-runtime`**: the city runs sessions on a remote runtime, or
  this host cannot list every session. After the split those sessions refuse
  infrastructure-class commands until worker-site transport exists, and you
  attest that no remote host writes infrastructure beads to the work store.
- **`--force=shared-store:<identity>`**: another registered city uses this
  city's work store, and this city is the only writer of what the migration
  moves. The refusal prints the identity. Every other city on the store must be
  stopped and **stay registered**: `gc supervisor stop --wait` stops every
  supervisor-hosted city and keeps its registration. `gc stop` unregisters a
  city, which hides it from this check, and an attestation that finds no
  registered city on the store refuses. The migration holds each co-tenant's
  `.gc/controller.lock` until it exits, so none of them restarts mid-copy, and
  rows that name another city's scope refuse even under the attestation.

The migration appends the attestations it runs under to
`.gc/storage-attestations.log`.

```
gc storage migrate --from-work --fleet-stopped --force=shared-store:<identity>
```

What the command does, in order:

1. Resolves the same plan boot resolves, so a layout boot would refuse is
   refused here first rather than migrated toward.
2. Takes the city's `.gc/controller.lock` and holds it until it exits. It
   refuses while something else holds the lock, while the city is registered
   with the supervisor, while any of its sessions runs, on a remote stage,
   and, without the matching `--force`, on a remote runtime or a shared work
   store (under `--force=shared-store`, it takes every co-tenant's lock). It
   refuses if a controller answers the city's socket, and without
   `--fleet-stopped`. None of these reads the work store, and a run they
   refuse never touches the bead-store provider.
3. Takes a migration guard over the city, so a second migrator cannot run. It
   reads no store either, and a run it refuses never touches the provider: a
   dry run or a `--purge-type` run of `gc storage recover-stranded` holds the
   guard without the lock above, and the provider is not started or stopped
   under it.
4. Opens the maintenance window, once those checks have passed:
   - `gc stop` stopped the city's bead-store provider, and a managed bd/Dolt,
     proxied or bd-contract exec city has no server to read without it. The
     window starts the provider the way `gc start` does (no agents, no nudge
     pollers), recording that it did in `.gc/storage-window.json` first, and
     stops it again before the guard and the lock are released. If that stop
     fails, the run exits non-zero, keeps the record, and does not tell you to
     start the city: stop the bead store with `gc stop` first. A provider that
     was already up is left as it was, except a bd-owned proxy: bd restarts it
     on any read, so the window always starts the city's proxied scope (and,
     for `--from-rigs`, the proxied scope of each rig it reads) and stops every
     provider-owned scope at the end, as `gc stop` does. A provider a killed
     run started is stopped by the next run, whoever has started it since: the
     city is stopped and locked.
   - Inside the window the migration's own opens of the work store take the
     native lane: the proxied-native lane is forced on and
     `beads.native_transport = "off"` is overridden, for those opens only, with
     the configuration the command loaded.
   - On a gc-managed Dolt the window started, it lists the server's client
     sessions over its published port and refuses while any other client holds
     one, naming each, or when they cannot be listed. Such a refusal stops the
     provider only if this run started it; one a killed run started stays
     running and recorded. A bd-owned proxy or an exec provider cannot be
     judged that way: the run names it, and `--fleet-stopped` covers it.

   Under `--force=shared-store`, it then refuses rows that name another city's
   scope, the one check here that reads the work store.
5. Does not census rig scopes. A rig's graph rows stay readable through its
   relic legs and move with `gc storage migrate --from-rigs` once the binding
   has converged; the success message names every rig still awaiting that.
6. Copies every infrastructure bead with its id and within-class dependency
   topology preserved, and every hold on it (see **Holds** below).
7. Closes the destination, reopens it, and proves field-level equality against
   the bytes on disk — not against the connection that wrote them.
8. Records a proven-copy manifest, and only then the convergence marker.
   Before the clear it raises the work store's bd `min_hash_length` one past
   the longest hash suffix among the carried ids of the store's own prefix
   (only suffixes bd mints count: base36, 3 to 8 characters, so a cross-store
   gate's `xsg-` id does not; neither setting goes above 8, the longest suffix
   bd mints; it raises `max_hash_length` with it when needed, and never lowers
   either, with one exception: an earlier `--from-rigs` may have set either
   above 8, which bd's minting ignores and a hosted `bd serve` only pads ids
   to, and each is brought back down to 8), so bd does not mint a carried id
   again once the clear removes it: every id it mints has a longer suffix than
   any carried one. Where a carried suffix already has 8 characters the floor
   stops at 8, and a new 8-character id only rarely could repeat one. A file
   store needs no floor and a generic exec store cannot take one; both are
   reported. A hosted bd store that refuses the write stops the run before the
   clear and names the value to set on the hosted project out of band; then
   run the same command again. `gc storage repair-sequence --id-floor` sets
   the same floor on its own, under the same lock, and is safe to repeat.
9. Clears the work store's copies of the beads it moved. Each row, with every
   dependency edge touching it and that edge's payload, is first written to
   `<binding root>/infra.retained-source.jsonl`; the file is re-read from disk
   and proven equal to the rows it records; only then is a row removed.

**Holds.** A bead parked in the work store stays parked in the binding, and
no cross-store edge is ever written. The copy plans every edge between a moved
bead and one that stays the way `--from-rigs` does (the same planner). An open
infrastructure bead with a `blocks` edge onto an unfinished work bead (a parked
`mol-dog` wisp blocked on an open work bead, say), or onto an unfinished bead a
rig store holds, waits in the binding on a cross-store gate: a `gate` bead in
the binding that names the blocker, which the controller's gate lane closes
once the blocker closes. The migrate output names each one, and the manifest
lists it (`#gc:gate`). An `external:` reference a moved bead holds is carried
as it is, and the split city enforces it: an `external:<id>` blocker holds its
bead until some store holds `<id>` and it closes, and an
`external:<rig>:<capability>` reference never blocks. `gc storage preflight`
names, under `external refs`, every open bead the copy moves that waits on an
`external:<id>` whose bead no store holds: it arrives blocked, so close or
re-point the edge first if it should not wait. Every other edge between a
moved bead and one that stays is dropped and recorded on the moved bead
(`gc.migrated_cross_edges`).

A bead `bd` parks by its status crosses parked. The binding stores only
`open`, `in_progress` and `closed`, so an undated deferral (`bd` status
`deferred` with no `defer_until`) and any other status `bd` parks a bead with
(`blocked`, `pinned`, `hooked`, `review`, `testing`, or a custom status)
cross as an open bead deferred until 9999-12-31, with the status and the
`defer_until` it had recorded on it (`gc.migrated_parked_hold`). The binding
leaves a bead deferred into the future out of every ready view and every read
of live work, and refuses to claim it, as `bd` refuses to claim a parked bead,
so a parked bead neither wakes a session nor keeps one from closing. The rig
import carries them the same way, and `gc storage preflight` lists them under
`parked holds` when its `holds` check passes. A dated deferral crosses as
its `defer_until`, which the binding honors; one already due wakes in the
binding as `bd`'s own sweep would wake it. A bead `bd` defers until exactly
9999-12-31T00:00:00Z, the date the copy parks with, crosses as it is, with its
status and that date recorded the same way.

A parked bead stays parked in the split city. `gc bd update <id> --claim`
refuses it. A status write keeps the deferral, so `gc bd update <id> --status`
gives a deferred bead no status but `open` or `closed`: `--status in_progress`
would leave it in progress but hidden from every hook. No `gc bd` verb clears
a binding bead's deferral (`defer`, `undefer` and `update --defer` are refused
for it), so release a bead in the work store before the window if it is to be
worked after it. After cutover a parked bead can only be closed, or returned
by `gc storage migrate --to-work` (`--to-rigs` for a bead a rig import
carried), which puts the recorded status and `defer_until` back on each bead
still parked.

A hold the binding cannot express makes the migration refuse, before anything
is copied, naming each bead and its fix; `gc storage preflight` reports the
same refusal under `holds`:

- **a `waits-for` or `conditional-blocks` edge onto unfinished work**: a
  cross-store gate encodes only `blocks`. Finish the work bead, close the
  infrastructure bead, or replace the edge with a `blocks` edge;
- **an open work bead blocked by an unfinished infrastructure bead** (the
  v1 `cook --attach` graft is the known producer): a work store cannot hold a
  cross-store gate. Finish or cancel the infrastructure bead's workflow, or
  remove the edge with `gc bd dep remove <work> <infra>`;
- **a `tracks` or `parent-child` edge with both ends open**, in either
  direction: a membership edge cannot cross stores. Close the workflow or
  convoy, or the other bead;
- **a blocker no readable store holds while a rig store cannot be read**:
  restore access to the rig store and run this again.

An infrastructure bead blocked on open work needs no manual deferral before the
migration.

**What the backup holds, and what it does not.** The backup records each bead
as gc models it: id, title, status, type, description, priority, assignee,
sender, parent, ref, labels, metadata, the ephemeral and no-history bits,
timestamps, defer-until, and every dependency edge touching the bead with its
payload. That is exactly the set of fields the copy carried into the binding
and the equality stage proved. Beside them it records the raw status `bd`
held the bead in (`source_status`) and whether `bd` recorded it deferred
(`indefinitely_deferred`), as the rig import's backup does, so a re-copy from
the backup carries a parked bead parked again (see **Holds**), and the restore
below puts the raw status back. It does
**not** hold the fields only `bd` models: notes, comments, close reason and
closed-at, design, acceptance criteria, and the event history. Those were
never copied into the binding either. On a native-Dolt work store each removal
is a Dolt commit, so until Dolt garbage-collects that history, `dolt` (`AS OF`
a commit before the clear) is the full-fidelity backstop for them.

**Batches, the time budget, and resuming.** The copy and the clear run in
batches: rows are created 500 to a transaction, edges 2,000 to one, the edges
and their payloads are read in batches of 1,000 rows, and the clear removes
1,000 rows per batched delete (a store without batched deletes removes them
one at a time). Before a chunk is deleted, every edge touching it is removed,
250 edges to a transaction where the work store can, so the delete rewrites no
work bead's text. On a native-Dolt work store a chunk therefore costs one
commit for its delete plus one per 250 of its edges: a chunk with no edges is
one commit, and a chunk of 1,000 pour steps of a formula (about 2,000 edges)
is nine. On an MC-sized city (40,000 rows, 18,662 edges) with a SQLite work
store the whole run takes 30 to 40 seconds, about 20 of them in the clear. A
native-Dolt work store's clear is much slower: each edge removal re-derives
the blocked state of the beads it touches, about 60 ms an edge even inside a
transaction on a loaded host, so the clear of an MC-sized city takes on the
order of 20 to 30 minutes there, and a default budget may pause it once. A
work store reached through the proxied lane or a hosted bd server removes
edges one at a time, one commit each (about 130 ms an edge): about 50 minutes
for an MC-sized city, so the default budget pauses it once and a second run
finishes it. `--time-budget` (default `30m`, `0` for none) is checked between
the copy's batches and between the clear's chunks, never inside one. A clear
chunk runs to its end once started, so a dense one (1,000 pour steps of a
formula) can overrun the budget by about 2.5 minutes on a native-Dolt work
store and 4 to 5 minutes on the proxied or hosted-bd lanes. When it is spent,
the run stops at the next boundary and exits 75 with `paused in <phase> at <n>/<N>`:

- before a first cutover's marker, the city is unconverged and boot refuses
  it, as for any copy still under way. Running the same command again keeps
  every row an earlier run copied that still equals the work store, and every
  edge between kept rows that already carries the right payload. It deletes
  and copies again any row the work store changed since, or that the binding
  holds an edge of the work store no longer has.
- after the marker, the clear is pending and boot refuses it as retained
  copies. Running the same command again finishes the clear from the rows it
  had not yet removed. The clear re-adds no edge, so nothing waits on the
  finishing run; every run checks the edges from work beads onto the rows it
  is about to remove again before it removes one (see step 9 below).
- in the re-copy of a binding whose database is gone (`--from-backup`, or
  `--from-work` on a city whose work store was never cleared), the old marker
  is still in place, so before the re-copy creates the database it writes
  `infra.recopying` beside the marker. Until the re-copy's own marker lands and
  removes that record, the binding is stale whatever its database holds: boot
  refuses it, `gc storage status` reports it unconverged, and running the same
  command again resumes the re-copy, keeping every row already copied that
  still equals its source. A re-copy that fails or is killed part way stays
  stale the same way.

In every case the proof is unchanged: the copy is proven against a re-read of
its source before the marker, and the clear deletes only rows the manifest
proves the binding holds.

Nothing in the work store changes before the marker: until step 8 the source is
exactly as you left it, and the cutover can still be abandoned by a config
edit. Past the marker the binding is the only authoritative copy, which is why
step 9 exists — a copy left behind in the work store is served to every reader
that reaches the work store first (`bd`, `gc hook`, the demand and claim
surfaces), and a workflow step closed in the binding stays open there and is
dispatched again and again.

Step 9 never writes a cross-store edge. Every dependency from a work bead into
a moved bead is removed with it, recorded, and not re-added. Before the first
row goes, the clear runs the copy's rules against the binding's copy of each
moved bead, and refuses, removing nothing, while an edge still matters: an open
work bead blocked by a moved bead the binding has not finished, or a `tracks`
or `parent-child` edge with both ends open. Finish the moved bead in the binding
or remove the edge (`gc bd dep remove <work> <infra>`), then run the same
command again. A copy by this build has refused those shapes already; the check
is what holds a city an earlier build converged with its copies retained, and
it runs again on every resumed run.

Step 8 never changes a work bead's text. `bd delete --force` (and the native
Dolt delete) rewrites every mention of a deleted id in the text of each bead
still linked to it, to `[deleted:<id>]`. The beads step 8 removes were moved,
not deleted, so every edge touching a moved row is removed from the work store
(and recorded in the backup) before the row is, and the delete finds no
neighbor to rewrite. No pre-removal of work-to-infrastructure edges is needed
before the migration.

**What the clear records of each edge it drops.** On every work store:

- `gc storage preflight` lists every such edge under `cross-store edges`
  before the window, as a note that does not block;
- the migrate output lists every one before the first row is removed;
- each is recorded on its work bead, as a `dropped` entry in
  `gc.migrated_cross_edges` (the shape `--from-rigs` uses: `dir`, `type`,
  `other`, `other_status_at_import`, `payload`, `action`), so `gc bd show <id>`
  still names the bead a bug was discovered from;
- every one stays in the backup (`dependents` on the moved bead's entry,
  marked `dropped`).

A clear by an earlier build re-added such edges and recorded the ones a bd or
native-Dolt work store refused in `.gc/storage-infra-cleared.json`; `gc storage
status` still lists those under `lost cross-store edges`, and every
`storage.binding.*` event that reads the note carries them as
`lost_cross_edges`. This build adds none to that list.

On a work store served by the city's managed Dolt server, the clear's
deletes stay in the database's Dolt history, and the migrate output ends with
a reminder to run `gc dolt compact`. Compaction reclaims that space and also
ends `AS OF` recovery from before the clear, so run it only once you no longer
need that backstop. The migration never compacts on its own.

The command is idempotent. Run it again on a converged city and it re-proves
convergence and finishes any clear that did not complete, from the session the note names
until the clear finishes; that is also how a
city migrated by gc 1.5.0, which kept the work store's copies, is repaired (see
below).

## Step 4b: import each rig

Before S4 a rig's convergence loops, `cook --attach` grafts and their control
trees were written to the rig's own store. On a split city graph beads live in
the city binding at every scope, so those rows move too, rig by rig, with the
fleet stopped:

```
gc storage migrate --from-rigs --fleet-stopped            # every rig
gc storage migrate --from-rigs --rig <rig> --fleet-stopped # one rig
```

Each row keeps its id and is stamped `gc.root_store_ref = rig:<rig>` (wisps and
steps included). Edges inside the moved set are copied; an open `blocks` edge
onto rig work becomes a cross-store gate in the binding; every other boundary
edge is dropped and recorded on the row (`gc.migrated_cross_edges`) and in the
rig's backup. A gate minted before the import onto one of the rig's graph beads
(by the city copy in Step 4, or by another rig's import) keeps working once the
import moves that bead: the gate lane reads the binding too, and closes the gate
once the bead closes there. Shapes that would need a cross-store edge are
refused by bead, with the fix. Per rig it writes
`infra.rig.<rig>.migrated.beads` (the manifest) and `infra.rig.<rig>.migrated`
beside `infra.migrated`, backs the rows up to
`infra.rig.<rig>.retained-source.jsonl`, raises the rig's `min_hash_length` so a
later short id cannot re-mint an imported one, then clears the rig's copies and
marks `.gc/storage-infra-cleared.rig.<rig>.json` complete. A rig with no graph
row is recorded `infra.rig.<rig>.clean`. Suspended rigs are imported without
being resumed; a rig that cannot be read blocks only itself. Every step resumes:
run the command again after any failure. A pending clear makes boot refuse until
the re-run finishes it.

`gc storage status` exits non-zero while any rig awaits import, holds a pending
clear, or holds rows written after its import.

A rig whose store holds no infrastructure bead never needs this step: `gc rig
add` (a new rig, `--adopt`, or a re-add) and the rig census the city runs at
each boot record it `infra.rig.<rig>.clean` once the city binding has
converged, so a rig added before a born-split city's first start, or an adopted
store holding only work, does not wait for an import. A rig suspended at boot
is not opened then: the controller censuses it when it resumes. Neither records
a store the import refuses as shared (see below): that rig stays awaiting
import, and `gc rig add` and the census's `storage.rig_residue` event say why.

The import refuses, before writing anything, a rig store another registered
city also uses or that it cannot rule out as one (a shared or company store
imports under `--force=shared-store:<identity>`, with every other city on it
stopped and registered as in Step 4; a Dolt rig whose endpoint does not resolve
and that pins no database name cannot be compared), rows scoped to another rig
or city, open rows another city's agent claims, rows its manifest says it
carried that the binding no longer holds, and a rig whose store cannot read the
payload of an edge the import copies or backs up. A bd CLI rig with an edge on
a row it moves is such a rig, and so is a generic exec rig with one: the city
migration copies a generic exec store's edges carrying no payload, as its
protocol declares, but the rig import does not take that declaration yet. The
import runs in the same maintenance window as the city migration (Step 4), so
a managed rig is read natively. A proxied-server rig is read on the
proxied-native lane, which the window forces on. When the window starts the
city's provider it also starts the proxied scope of every rig the import
reads, and a rig scope that will not start refuses the run; at the end it
stops every provider-owned scope, as `gc stop` does. A rig whose proxy is
down anyway (the window found the provider up and started nothing) is read
through the bd CLI instead, silently: a rig with no edge on the rows the
import moves imports as before, and one with such an edge is refused by the
payload-read refusal above. Bring that rig's proxy up (any `bd` read in the
rig does) and run the import again. While an
import is in flight (`infra.rig.<rig>.importing` beside the binding) boot and
every gc command refuse; re-run the import to finish it. If a rig store is
gone for good after its import wrote its marker, `gc storage migrate
--from-rigs --rig <rig> --abandon-rig-store --fleet-stopped` proves the binding
holds every row the manifest records and then records the clear complete. It
refuses while the rig store is still reachable, while an import is in flight,
and while the binding holds rows of that rig its manifest does not record. Rig
records name the store they speak for: a new store under a reused rig name is
not taken for the old one.

## Step 5: start, and verify

```
gc start
gc storage status
```

`status` reports the class map, the binding, the marker and manifest paths,
how many infrastructure beads the work store still holds, the retained-source
backup and how many beads it records, how many the binding itself holds right
now, and — once converged — the proven-copy size, the stranded count, and the
number of retained copies still in the work store. It exits non-zero while the
city is unconverged, while it holds a stranded write, and while the work store
still holds copies of beads the binding owns, so a deployment script can gate
on it.

On a converged city `source:` reads 0 and `binding:` carries the count. On an
unconverged city `binding:` reads zero without the database being created to
learn it.

A work row that blocks on a malformed `<type>:<id>` literal (such as
`discovered-from:<id>`, a typed edge written as a `blocks` target) reads as
ready on a single-store city, because bd reads the literal as no blocker. On a
split city `gc ready` holds the row, because no store resolves the literal,
whether or not the split moved `<id>`. `gc storage preflight` lists every such
row of the city's work store under `malformed edges` before the window, with
where its `<id>` ends up. It does not read the rigs' stores:
`gc doctor --check dangling-blocking-edges` names their rows after the split.
After the split, `gc doctor --check dangling-blocking-edges --fix` repairs each
literal:

- one whose `<id>` is still in the row's store is rewritten as that typed edge;
- one whose `<id>` only the binding holds (the split moved it there, or the
  binding minted it) is removed, and the edge it meant is recorded on the row
  with the literal's payload (`gc.migrated_cross_edges`, `action: "dropped"`).
  It writes no edge, because no edge crosses stores. `--fix` keeps the literal
  and says why when the row's store cannot report the payload, or when the row
  already records that edge without it. For the first, bring the scope's proxy
  up (any `bd` read in the scope does) and run `--fix` again. Either way you
  can remove the literal yourself with `gc bd dep remove <row> <literal>`,
  which drops its payload;
- one whose `<id>` no store holds is removed;
- one whose `<id>` another work store holds (a rig's, or the city's for a
  rig's row) is left for you.

## Starting a split city on a store that already has beads

A city's first start, with no convergence marker in `.gc/store`, creates
`.gc/store` only when the work store holds no infrastructure bead: no
session, mail, workflow or formula step, order run, or queued nudge. Work
beads do not count, and neither do the presence records gc 1.6 cities write.
What happens depends on what the store holds:

- **Work beads only** (a project only split cities have used, or one you
  filled with `bd`): the city starts. Its first start creates an empty
  `.gc/store`, records an empty proven copy and a marker, and serves. Nothing
  is migrated.
- **Infrastructure beads** (left by a 1.5.x city, a city made with
  `--storage=single`, or stray writes): the first start refuses. The refusal
  counts the rows by class and type and names up to five ids; `gc storage
  status` also counts them (`source: N infrastructure bead(s) retained in the
  work store`). A city that has never run has no infrastructure state of its
  own, so on a new city these rows belong to another city. You have two
  choices:
  - **This city is that older city adding `[storage]`, or replaces it and it
    will never run again, on this machine or any other:** run
    `gc storage migrate --from-work --fleet-stopped` (Steps 3 and 4). The
    migration adopts that state: it copies the rows into this city's
    `.gc/store`, proves the copy, backs them up to
    `.gc/store/infra.retained-source.jsonl`, and **deletes them from the
    store**. It cannot see a city on another machine; a city still running
    there loses its sessions, mail, workflows, order history and nudges.
  - **Otherwise:** start this city on a store that holds none, such as a new,
    empty project or one that holds only work beads. This release has no
    "start fresh" option that ignores another city's infrastructure beads.
- **Another live city's store:** do not. One live city per store is the
  supported shape (see "One live city per store" in
  [Sharing a rig store](/guides/sharing-a-rig-store#one-live-city-per-store)), and `gc start`
  refuses while the other city's presence record is live. Give each city its
  own store.

### Rebuilding a split city after losing `.gc/store`

A split city keeps no infrastructure bead in its work store, so a city
rebuilt against the same project (`bd connect`, `gc init`, `gc start`)
starts, with an empty `.gc/store`:

- Its work beads are all there.
- Its sessions, mail, workflows in flight, order history and queued nudges
  are gone. Orders may run again on their next schedule.
- On a new host or directory, the first start waits until the lost city's
  presence record expires, up to 10 minutes.

The only way to keep that state across the loss of a machine is an
off-machine backup of the whole `.gc/store` directory, restored **before the
rebuilt city first starts**:

1. While the city is stopped (`gc stop`), copy the whole directory off the
   machine, for example
   `tar -C <city> -czf /backup/city-store.tgz .gc/store`. It must include
   `infra.migrated` and `infra.migrated.beads` along with the database.
2. Rebuild the city without starting it. A plain `gc init` registers the
   city with the supervisor and starts it, so pass `--no-start`:
   `bd connect <url>`, then `gc init --no-start`.
3. Remove any `.gc/store` in the city directory and unpack the backup in its
   place: `tar -C <city> -xzf /backup/city-store.tgz`.
4. Run `gc start`. The marker records the work store by its project id, so it
   matches the same project.

Do the swap only while the city is stopped. If `gc init` already started the
city, run `gc stop` before step 3: swapping `.gc/store` under a running
controller leaves it writing to the old database while new gc processes open
the restored one, and loses what it wrote in between. Anything the rebuilt
city wrote to its own new `.gc/store` before the swap is replaced by the
backup. The binding snapshots that the `binding-snapshot` order takes are
written inside the city directory, so they are lost with the machine, and in
this release `gc storage snapshot restore --binding` cannot restore one onto
a rebuilt city.

If the rebuilt city refuses and names `gc storage migrate --from-work`, the
work store holds infrastructure beads a split city should not have written
there: stray writes from an older `gc` or a raw `bd`. Check them first with
`gc storage status` and the ids the refusal names, because the migration
moves them into `.gc/store` and deletes them from the store, including work
beads that only a `gc.root_bead_id` marks as a workflow step.

## gc bd on split cities

On a split city, `gc bd` is an allowlist. bd writes whatever it is told into
the work store. A bead that lands there with an infrastructure class (a
`gc:session` label, a `gc.root_bead_id`, a `message` type, and so on) is
stranded: no reader of its class sees it until it is repaired. The city
serves degraded around it and says so (see "Stranded writes: degraded
serving" below).

Plain `bd`, run in the city directory, is NOT judged by any of this. It
writes the work store directly, so on a split city create every bead with
`gc bd create`, and never put a class key on a bead you create
(`gc.root_bead_id`, `gc.kind`, `gc.formula_contract`, `gc.synthetic*`, a
`gc:*` label, or an infrastructure type). On 2026-11-09 an agent's plain
`bd create` carrying `gc.root_bead_id` (copied from its claimed formula step
as provenance) stranded three ordinary work beads on substrate.

How a command gets through:

- **The bd binary's command tree must match a pinned inventory.** gc does
  not trust the version string: every Enterprise build reports 1.3.0, and an
  OSS build from main reports 1.3.2 with a tree that differs from the 1.3.2
  tag's. Instead gc walks the binary's `--help` for every visible command and
  compares the commands, aliases and flags (shorthand, type, default,
  no-value default, usage) with the visible projection of each pinned
  inventory: bd 1.3.2, bd 1.3.4 (bd 1.3.3 has the same tree), bd 1.4.0, bd 1.4.2
  (bd 1.4.1 has the same tree), bd 1.5.1 (pinned as bd-1.5.1), and
  the bd 1.3.0 Enterprise build at commit `77612097cec0`. A binary that
  matches one is judged against that inventory. Any other is refused, with a
  `gc_bd.refused` event and a `gc doctor` error (check
  `bd-command-inventory`, which `gc start` also warns about), unless it is a
  later build of a pinned series that the next rule admits. The inventory is bd's own command tree, hidden flags
  included, dumped from source by `internal/bdflags/inventorygen/generate.sh`
  with its provenance (commit, build tags, Go, cobra and pflag versions).
  Hidden commands and flags are not in `--help`, so for those gc relies on
  the pinned inventory of the build whose visible tree matched.
- **A later build of a pinned series can be admitted against its pin.** A
  bd whose tree is not identical to a pin, but that reports a version in a
  series gc supports (1.5 and 1.4, the series of the builds its remedies
  name) at or above that series' newest pin (for example 1.5.2 against
  1.5.1, or 1.4.3 against 1.4.2), is judged against that pin by the pinned-subset rule. It is admitted when everything
  `gc bd` forwards, and every word and flag bd's command lookup uses on the
  way there, is unchanged:
  - every forwarded command and every command on the way to one (the root
    included) answers its own `--help` as below, and so does every pinned
    alias on the way and every pinned child of a command whose subcommands
    `gc bd` forwards (`comments`, `graph`, `human`, `mol wisp`, `state`);
  - each of those commands keeps every pinned visible flag in the same block
    (its own flags or the inherited global flags), with the same shorthand,
    value name, no-value default and default (read by the flag's type, so
    rewording a usage or re-padding a block changes nothing). A flag that is
    removed, deprecated, or shadowed by a new local flag fails;
  - a command `gc bd` forwards lists no subcommand its pin lacks, under any
    listing section (gc forwards `gc bd show <word>` with `<word>` as an
    argument of `show`, so a subcommand there must be a pinned one), and
    the pinned subcommands of one list exactly their pinned aliases;
  - on a command on the way to a forwarded one, no flag uses a name or
    shorthand that a forwarded command below it uses, unless it is that same
    pinned flag, unchanged (bd's lookup skips a flag's value only for a flag
    it knows there that takes none, so gc requires those flags to be the
    ones it resolved the argv with);
  - a flag on a forwarded command is new only when neither its name nor its
    shorthand belongs to any pinned flag of that command, hidden ones
    included; a pinned hidden flag shown now must render as gc renders it;
  - no new flag, command or alias anywhere has a store- or remote-shaped
    name (words such as `remote`, `server`, `url`, `host`, `db`, `repo`,
    `path`, `dir`, `profile`, `connect`, `login`, `token`, `store`, `proxy`,
    `bdp`, matched as words of the name split at `-`, `_`, `.` and
    camelCase, in the plural too, and for most of them at the start or end
    of a longer word, as in `hostname` or `baseurl`);
  - the binary is built with gc's own cobra (v1.10.2) and pflag (v1.0.10),
    the released modules themselves: not replaced by another module, and
    with their go.sum checksums (a vendored or modified copy is refused).
  New commands elsewhere, new flags no forwarded argv can carry, and any
  change to a command `gc bd` neither forwards nor routes through are
  allowed: `gc bd` still resolves every argv against the pinned inventory,
  so it refuses them as it refuses them on the pinned build. On such a
  binary `gc bd <command> --help` is forwarded only for a command the walk
  proved, and only with no word after the command (gc vouches only for the
  pinned commands, and the build may list others), and bare `gc bd` only
  when the root still runs as the pinned root's does. `gc doctor` reports every such binary as a warning, never OK,
  with what differs from the pin (20 lines; `--verbose` shows more). A
  binary whose Go build info carries the `enterprise` build tag, and any
  bd 1.3.x, is admitted on an exact match only; a later 1.3.x is told to
  upgrade. The rule cannot see hidden elements, invisible routing
  settings or new semantics behind unchanged help, and some changes render
  exactly like their pin:
  - a default-true bool whose default becomes false while its usage is
    reworded to end in "(default true)";
  - a default change on an int, duration or string flag, in either
    direction (zero to non-zero or non-zero to zero), where the usage
    already ends in that same default text, since only the last default
    suffix counts;
  - a flag that stops or starts taking a value with its rendering kept
    (any type can render without a value name through an empty backticked
    value name);
  - a flag whose name holds a space (a bool named `reason string` renders
    as the string flag `--reason`);
  - help text that copies cobra's own output where gc reads it, such as a
    command whose real flags are hidden while its description prints their
    pinned rendering (gc refuses such text in the places it can tell apart:
    a section before Usage, an Examples section, a repeated section, a
    command-group title it cannot read).
  bd's 1.5.x release contract rules these out: flag names are lower-case
  letters, digits and `-`; no section headers or flag-entry-shaped lines in
  a command's Long or Example text; cobra's default help flag is never
  hidden or redefined; and no visible allowlisted flag becomes hidden.
- **An operator override admits one exact build the rule refuses.** For a
  build in a supported pinned series, at or above that series' pin, that
  the pinned-subset rule refused, the refusal prints the command to run
  from a terminal:

  ```
  gc storage vouch-bd --override --sha256 <full digest> [--rig <rig>] --dry-run
  gc storage vouch-bd --override --sha256 <full digest> [--rig <rig>] [--note <text>]
  ```

  - **Who can be overridden.** Only a Go build of bd's `cmd/bd`, not an
    Enterprise build, with exactly gc's cobra (v1.10.2) and pflag (v1.0.10) as released modules,
    reporting a version in a supported pinned OSS series at or above that
    series' pin (bd 1.5.1 or later, or 1.4.2 or later). There is no
    override for a cobra or pflag difference, another series, a version
    below the pin or one gc cannot read, an Enterprise build, or any bd
    1.3.x. An exact or subset match needs none, and the command says so.
    `--sha256` must be the full digest of the binary gc runs for that scope.
  - **Who can write one.** Only a terminal: the command refuses when
    `GC_AGENT`, `GC_SESSION_ID` or `GC_ALIAS` is set, or when stdin is not
    a terminal. `--dry-run` writes no record and no event, so it runs anywhere.
  - **What it records.** `.gc/bd-inventory-override.json` (never the vouch
    file, which holds exact matches only, and in a shape no older gc reads
    as a vouch) gets the binary's path and sha256, the version it reports,
    the pinned build of its series, your note, the time, who wrote it (from
    the environment, so advisory), and the reasons the rule refused it
    (for display only). A `gc_bd.override_written` event records it.
    `--dry-run` prints the quarantine the override would apply now and the
    reasons, and writes no record and no event.
  - **Admission.** `gc bd` admits the build only while a record names
    exactly that path and digest, checked at every admission, and only on a
    fresh verdict under this gc's trust policy from a walk that read every
    pinned path (a binary a record names is always walked in full). argv
    still resolves against the series' pinned build. An override verdict is
    cached for its own path and never reused for the same bytes elsewhere.
  - **The quarantine.** On top of the pinned allowlist, `gc bd` refuses what
    the build changed, recomputed at every admission from the current
    verdict (never read from the record), so a gc that forwards more
    commands quarantines a changed command it has just started forwarding:
    - a forwarded or routing command that no longer answers as itself, with
      every command below it, and the whole parent when it is a child of a
      command whose subcommands `gc bd` forwards; for a word listed twice,
      the pinned command it names (and that whole parent);
    - the whole forwarding parent when it lists a new subcommand or a child
      gains or loses an alias;
    - each pinned flag whose shorthand, value name, no-value default or
      type changed, that was removed or newly deprecated, or whose name or
      shorthand a new flag reuses, on that command; every pinned flag of a
      flag block gc cannot read;
    - the whole command when a pinned flag's default changed (or gc cannot
      read it), since every argv that omits the flag gets the new default;
      when that flag is persistent there or inherited, every command below
      it too;
    - each flag name a command on the way changed so bd's lookup reads it
      differently, wherever an argv carries it.

    A quarantined flag is refused in every spelling (`--name`,
    `--name=value`, `-x`, inside a run such as `-fx`, `-xVALUE`, `-x=value`);
    after `--` everything is a positional. A judged verb whose own check
    reads something quarantined (`mol burn` reads `list --parent ... --json`
    and `dep list --direction=up --json`; `mol wisp gc` reads its own
    `--dry-run --json`) is refused. `--help` is forwarded only for a
    command the walk proved that the quarantine leaves alone. The refusal is
    one line, for example:
    ``gc bd: `close -m` is quarantined for this bd build (flag changed from
    the pinned 1.5.1); run `gc doctor` for the list.``
  - **Revoking it.** Remove the binary's entry from
    `.gc/bd-inventory-override.json` (or the file). The next `gc bd` call
    refuses the build. A bd with other bytes at that path has another
    digest, so the override no longer applies, and the refusal says so.
  - **Doctor.** `bd-command-inventory` reports every override as a warning,
    never OK and never an error: when and by whom it was written, the note,
    the current quarantine (20 lines; `--verbose` shows every one) and the
    reasons. A record whose binary has since changed, or that no scope
    runs, is a warning with the remedy.
- **Every command must answer as itself.** gc credits a `--help` output to
  a command only when it has cobra's shape for the pinned command: one
  Usage section, every line of it starting `bd `, holding a use line naming
  the command (`bd <path>`) when it is runnable and `bd <path> [command]`
  when it has visible subcommands, and nothing else; no structural section
  (Usage, Aliases, Flags, Global Flags, Available Commands, Additional
  Commands) twice or before Usage (so text in a command's description is
  never read as its flags or aliases); after Usage, no Examples section,
  no "Additional help topics" before the flag blocks, and no line outside
  cobra's sections other than cobra's footer naming the command's own path
  (a command group's title gc cannot read as a header is refused, and the
  commands under it are still read); every line of a command listing,
  grouped or not, a command line (a help topic, which cobra lists by its
  full path under "Additional help topics", counts as a child like any
  other); and, when it lists aliases, one
  `Aliases:` line that starts with that command's name. The help answering
  an alias must also list that alias.
  This covers every walked command, every child of a
  command whose subcommands gc forwards, and every pinned alias of a command
  on the way to one `gc bd` forwards. bd 1.5.1 has eight such aliases
  (`backup add`, `dep rm`, `done`, `hb`, `new`, `protomolecule`, `stats`,
  `view`), each run once more as `bd <alias> --help`. No listing may name a
  word twice. The root's usage must also show the pinned root's runnable
  state (`bd [flags]`), since `gc bd` alone runs bd's root. A command whose
  alias another command captured, or that stopped parsing its flags, fails
  this even when every flag block still matches, and the binary is refused
  (on a later build judged by the rule above, a command `gc bd` neither
  forwards nor routes through may fail it without a refusal).
- **A failed run means different things for a probe and for the walk.** A
  probe (an alias, or a command the listing does not show) names a path the
  binary may no longer have, so when bd runs it to completion and exits
  non-zero (`unknown command "done" for "bd"`), that is bd's answer: the
  check fails, the refusal says so in one line
  (`identity: "done" did not answer --help (bd exited 1: unknown command
  "done" for "bd")`), and it is cached like any refusal. A walked command
  is one the binary's own listing shows, so a run of it that exits
  non-zero is a failed walk. Either kind of run that does not complete
  (killed at its timeout or by a signal, or unable to start) is a failed
  walk: reported, remembered for a minute, never a cached refusal. cobra
  answers `--help` before running any of bd's own code, so a completed
  exit is the same on every run.
- **The walk is isolated and must be conclusive.** gc runs each
  `bd <path> --help` in a scratch directory under `.gc/cache/tmp` that is
  also bd's `HOME` and `TMPDIR`, with a fixed `PATH`, a `BEADS_DIR` naming
  an empty directory, and bd's metrics opt-outs (`BD_DISABLE_METRICS`,
  `DO_NOT_TRACK`, `BD_DISABLE_EVENT_FLUSH`) and nothing else, so a caller's
  environment (`CLICOLOR_FORCE`, `BD_NAME`, `BEADS_DIR`, `TMPDIR`) cannot
  change what it reads. The walk goes on, level by level, while some
  inventory still matches the tree exactly, or the pin the binary's
  reported version selects still passes every check the levels read so far
  decide (so a new root command no longer ends it at the root). It only
  ever runs `--help` for a path or alias that a pinned inventory has and
  parses flags for, and `bd version` once when no inventory matches
  exactly; a `bd version` that does not run to completion is a failed walk.
  A build that stopped parsing flags for such a command runs that command
  with `--help` as its argument. That fails closed: either the identity
  check refuses the build or, when a walked command's run exits non-zero,
  the walk fails and is retried after a minute. A `bd version` that
  completes with output gc cannot read is an unreadable version, a refusal
  like any other. On a
  city whose `.gc` is read-only the cache is read but not written. Each run
  is killed with its process group after 20 seconds, and the whole walk
  after two minutes; stale scratch dirs are removed on the next walk. The
  binary must also be a Go build of bd's `cmd/bd` with the cobra and pflag
  versions the matched inventory records, which rejects a mise or asdf shim
  or a wrapper script: point `PATH` at the real binary.
- **Only conclusive verdicts are cached.** gc keys a verdict by the binary's
  resolved path, device, inode, size, modification time and change time, and
  by the set of inventories this gc embeds, in `.gc/cache/bd-inventory.json`
  (locked across processes, so a cold cache costs one walk), and records the
  trust policy it was judged under: a hash of the rule version, the commands
  `gc bd` forwards and their routes, the reads gc's own judges run, and the
  cobra and pflag versions gc parses with, and the tripwire's word list. A
  refusal judged against a pin records that pin's policy, so an allowlist
  change re-judges refusals too. Any replacement (`cp`, `cp -p`,
  `install -p`, `rsync -t`, `tar`, a rename into place) and any gc upgrade
  that changes the inventories or the policy re-judges the binary. A walk
  that fails, times out or reads a root with no commands is reported as an
  error and remembered for a minute; it is never cached as a refusal.
- **The vouch is a convenience.** `gc storage vouch-bd` (with `--rig <rig>`
  for a rig's bd) walks the binary for real, never trusting a cached verdict
  or an existing vouch, and, only if its tree matches, records the binary's
  path, its bytes (sha256), the inventory and this gc's inventory set in
  `.gc/bd-inventory-vouch.json`. That binary is then admitted without a walk.
  A later build admitted by the pinned-subset rule, or by an operator
  override, is never vouched for (`gc bd` admits it from its cached
  verdict, and an override from its own file).
  The first admission by a vouch in each gc process (from the vouch or from
  the cached verdict it produced) records a `gc_bd.vouch_used` event. A
  binary that matches nothing is refused and nothing is written. A gc whose
  pinned inventories or trust policy differ (an upgrade) ignores the vouch
  and walks the binary again. The vouch only ever records an exact match.
  The vouch never goes in `city.toml`, so every gc version still loads the
  city, and you never edit a file to vouch.
- **The vouch and the cache are conveniences.** Anyone who can write `.gc`
  can edit either. `gc doctor` therefore walks each distinct bd
  binary for real once per run and reports a binary whose cached or vouched
  verdict the walk contradicts (the walk also corrects the cache). An
  unreadable vouch file is ignored with a doctor warning. `gc start`'s
  warm-up reports from the cache only: a binary gc has not judged yet is
  "pending", not a failure.
- **gc resolves the command exactly as bd does,** with a mirror of that tree
  under the same cobra and pflag versions. Like bd, it adds the help flag only
  to the command the lookup found, so a leading `-h` or `--help` takes the
  next word during the lookup, as it does in bd. It refuses any argv where cobra's
  command lookup and pflag's flag parse disagree about which arguments name
  the command. It also refuses any short-flag run that ends in a flag taking
  the next argument (`-qC x`); spell such a flag on its own.
- **Only the commands and flags below are forwarded.** Anything else is
  refused, and nothing is written. The refusal names the command and the `gc`
  alternative. `gc bd <command> --help` on an allowlisted command is
  allowed, because bd prints that command's help and runs nothing; on a
  later build admitted by the pinned-subset rule it is allowed only for a
  command the walk proved ("help for a bd command gc has not vetted for
  this build"), and only with no word after the command.

Single-store cities are unaffected, with one exception: there `gc bd`
forwards everything unchanged, except that a later bd build admitted by
the pinned-subset rule also gets the conservative `//NAME/ID` and
store-flag refusals a bd no pin matches gets, since the rule proves its
tree only for what a split city forwards.

**Reads:** `show`, `list`, `ready`, `search`, `query`, `count`, `children`,
`blocked`, `stale`, `status`, `statuses`, `types`, `where`, `info`, `context`,
`version`, `help`, `human`, `prime`, `history`, `graph`, `export`, `state`,
`state list`, `comments`, `comments list`, `label list`, `label list-all`,
`dep list`, `dep tree`, `dep cycles`, `mol current`, `mol show`,
`mol progress`, `formula list`, `formula show`, `gate list`, `config get`,
`config list`, `config show`, `backup status`, `dolt status`, `dolt show`.
`help` takes command names only: any flag on it other than a bare `-h` or
`--help` is refused. gc serves its own `release-if-current` itself.

**Writes that change no field the class depends on:** `close`, `reopen`,
`assign`, `priority`, `note`, `comment`, `comments add`,
`heartbeat`, `unclaim`, `reclaim`, `defer`, `undefer`, `dep remove`,
`dep unrelate`, `promote`, `gate resolve`, `gate check`,
`backup sync`, `backup init`, `dolt start`,
`dolt stop`, `dolt push`, `dolt commit`, and `init` (only `--prefix`,
`--non-interactive`, `--skip-hooks`, `--skip-agents`, `--init-if-missing` and
`--recreate-missing`).

**Writes gc judges:**

- `create` and `q`: the new bead's type, labels and metadata are classified,
  including a `--metadata @file`, which gc reads, and the labels bd copies
  from a `--parent` (unless `--no-inherit-labels`). bd copies the labels of
  the parent its own store holds, so a parent that store's read does not find
  exactly is refused. An `--id` inside a class binding's reserved namespace
  is refused, and so is an `--id` the class binding holds: `gc storage
  migrate` keeps a moved bead's id and clears the work store's copy, so bd
  would mint that id again while every by-id `gc` command answers from the
  binding's bead. `create --graph`: gc reads the
  plan (relative to the directory bd runs in) and judges it node by node, a
  dry run exactly like the live call. Each node's type, labels and metadata
  are classified as bd writes them (bd never copies a parent's labels onto a
  graph node, and writes over each `metadata_refs` key the id of the node it
  names: that node's `id`, or the id bd mints for it); a node `id` refused for
  `--id` above, a field outside bd's graph-plan schema, and a plan gc cannot
  read are refused.
- `delete` (positionals and `--from-file`): every id must name exactly one
  bead of the work store (bd would delete whatever bead a short id
  prefixes). Refused when a class-binding bead depends on one of the beads,
  or an open cross-store drain gate waits on it (`gc.cross_store_blocker`),
  because that edge or gate would dangle; `--gc-allow-dangling-edges` (gc's
  own flag; bd never sees it) overrides that check, not the id check.
  `--cascade` is refused.
- `init`: a `--prefix` inside a class binding's reserved namespace is
  refused.
- `update`, `label add`, `label remove`, `tag` and `set-state`: the write is
  judged against the bead its id resolves to. If the id resolves to no bead,
  to a different bead (a short or partial id), or cannot be read, a write that
  touches type, labels or metadata is refused.
- Metadata (`create` and `update --metadata`, `update --set-metadata`, the
  nodes of a `create --graph` plan, the rows of an `import`) is classified as
  each of the city's stores reads it back once bd has stored it. They agree on
  a string value, but a JSON null reads as empty to the bd CLI and as the text
  `null` to a native Dolt store, and `gc.root_bead_id` set to `null` is a
  graph marker. A write is refused when either reading moves the bead out of
  the classes its store holds. An import row is kept when its store holds the
  row's class under both readings, and is handled like any row of a class the
  store does not hold (refused, or left out with `--skip-infra`) when it holds
  neither; a row its store holds under one reading only is refused, even with
  `--skip-infra`. Write such a key as a string, leave it out, or clear it with
  `update --unset-metadata`.
- `label propagate`: a class-marker label is refused.
- `import`: rows of a class the store does not hold are refused, or left out
  with `--skip-infra`. gc reads the file the way bd's import does: a line
  with a `_schema` key is the export header, a line whose `_type` key is
  exactly `"memory"` is a memory record, and a row whose status is
  `tombstone` is skipped. bd imports every other line as an issue, whatever
  else its `_type` says, so gc classifies every other line. A row the store
  keeps is refused when a class binding holds a bead with its id, as
  `create --id` is: `gc storage migrate` keeps a moved bead's id, so every
  by-id gc command would answer from the binding's bead. A dry run writes
  nothing and is not checked.
- `mol burn` (the gastown patrols): every id must name exactly one bead of
  the work store, as for `delete`. The burn is refused when a class-binding
  bead depends on, or an open cross-store drain gate waits on, the molecule
  or any bead bd lists below it (`bd list --parent`, recursively), because
  bd deletes all of them at once. For a persistent (non-wisp) molecule it is
  also refused when one waits on a bead that depends on any of those,
  through any edge (`bd dep list --direction=up`, transitively): on a
  proxied-server store bd's burn deletes those beads too. `--dry-run`
  deletes nothing.
- `mol wisp gc` (the deacon prompt): gc first asks bd which wisps the same
  command would delete (it runs it with `--dry-run --json`). It refuses when
  a class-binding bead depends on, or an open cross-store drain gate waits
  on, any of them. Otherwise gc has bd delete exactly the wisps it checked
  (`bd delete --force`, which prints delete's report) instead of running the
  gc, which would select again: a wisp that becomes a candidate after the
  check is left for the next gc, and a checked wisp that a second dry run no
  longer selects is left out. `--closed --force`, which deletes every closed
  wisp whatever its age, is refused. So is an `--age` under an hour (bd's
  default): a shorter age reaches wisps closed so recently that the gate
  sweep may not yet have released the class-binding gates waiting on them,
  and gc would refuse the whole gc while one of those gates is open.
- `purge` and `prune` (the core reaper's purge and session prune): bd
  deletes the closed beads it selects all at once, and its dry run counts
  them without naming them, so gc cannot check each one against the class
  binding as it does for `delete`. gc holds a run that deletes (`--force`
  without `--dry-run`) to age instead: it must give `--older-than`, which gc
  reads as bd does (`7`, `7d`, `1w`, `168h`), and an age under a week (168h)
  is refused, as is `prune --ignore-references`. The gate sweep, which runs
  every 30 seconds, releases a class-binding gate once its work blocker
  closes, so a bead closed a week ago is clear of the open cross-store drain
  gates unless the sweep has not run since then. The reaper's default ages
  (`GC_REAPER_PURGE_AGE` 168h, `GC_REAPER_SESSION_PURGE_AGE` 720h) meet that
  floor. Set either one under 168h and that reaper step's `gc bd` call is
  refused each time the step runs: the reaper records an anomaly, and gc
  records a `gc_bd.refused` event. Age does not cover a dependency edge that a
  class-binding bead itself holds on a closed work bead (a migration can carry
  such edges into the binding): `purge` and `prune` can delete that work bead
  and leave the edge dangling.
- `batch`: every `create` line is classified.
- A file gc judges (`batch --file`, `delete --from-file`, a `--metadata @file`,
  a `create --graph` plan, the `import` source) is copied, under its own file
  name, into a private directory under `TMPDIR` (or `/tmp`) once judged, and bd
  is pointed at the copy, which is removed when `gc bd` returns. bd writes
  exactly what gc judged: a file rewritten after gc read it changes nothing.
  A pipe (`<(...)`, `/dev/stdin`) given to `batch --file`,
  `delete --from-file`, `create --graph` or `import` is drained by gc's read,
  and bd gets the drained bytes. bd prints the copy's path; where it records
  only a file name (an `import`'s history entry), that is your file's name. A
  write gc cannot copy (`TMPDIR` missing, unwritable or full) is refused.
  Every spelling of the `import` source bd accepts (a short-flag run such as
  `-qia.jsonl`, a name after `--`) is pointed at the copy. On every city,
  single-store or split, a `--metadata @file` of `create`, `new` or `update`
  is read once, before any check, so every check and bd read the same bytes
  and a pipe works there too.
- `sql`: only a single plain read is allowed: no comments, no Dolt procedures,
  no backtick-quoted Dolt names.
- `config set` and `config unset`: only `types.custom`, `types.infra`,
  `types.retained`, and keys under `custom.` (bd's namespace for
  user-defined integration keys, which no class route and no create reads).
- `mol wisp` and `mol wisp create`: only with `--root-only` (the gastown
  patrols' shape). That creates a single bead, and gc judges every bead bd
  could clone for it before bd runs.
- `cook`: only without `--persist`.
- **No edge ever crosses stores.** `dep add` (positionals, `--blocked-by`,
  `--depends-on`), `dep relate`, `link`, `duplicate` (`--of`), `supersede`
  (`--with`), `gate create` (`--blocks`), `create`/`q`/`update --parent`, `create --deps` and
  `--waits-for`, the id-named endpoints of a `create --graph` plan (a node's
  `parent_id` when it names no parent key, a `deps` target that is not a plan
  key, and an edge's `from_id`, `to_id`, `spawner_id` and `thread_id`; an id
  that is a node's own `id` names that node of the plan, and bd writes the
  others exactly as spelled, so one with leading or trailing whitespace is
  refused), the `dep add` lines of a `batch`, and the dependencies of an
  `import` must each name beads of the city's work stores that no class
  binding holds. Each endpoint is read in the work store its id prefix names,
  so a dependency between a rig's bead and the city's (or another rig's) is
  allowed. An `external:` reference is not a bead and is allowed. Through the
  by-id door, `update --parent` of a binding resident must name a parent the
  same binding holds. `dep add --file` is refused.

**Aliases forwarded:** `new` (create), `done` (close), `view` (show), `hb`
(heartbeat), `stats` (status), `dep rm` (dep remove). Every other alias is
refused, `mol fart` and `protomolecule` included.

**Notable refusals and what to use instead:**

| Refused | Use instead |
|---|---|
| `mol pour`, `mol bond`, `mol wisp` without `--root-only`, `cook --persist`, `swarm` | `gc sling <target> <formula>` or `gc formula cook <formula>`, which put every bead in the store that holds its class |
| `backup restore` | the split-city path in `examples/bd/dolt/docs/journal-corruption-recovery.md` |
| `dolt pull`, `vc`, `federation`, `sync`, `branch`, `conflicts`, `migrate`, `admin`, `init --db` | not available through `gc bd` on a split city: these maintain the store itself, and gc cannot judge what they write. Stop the city (`gc stop`) and have the store's operator carry out the maintenance under that operation's own runbook; then `gc start`, whose boot check refuses to serve if the work store holds an infrastructure row, and `gc doctor` |
| `serve` | the gc API, which routes writes by class |
| `create-form`, `edit` | `gc bd create` / `gc bd update` with flags |
| flags that point bd at another store: `-C`/`--directory`, `--db`, `--database`, `--profile`, `--server-url`, `--global`, `-R`/`--remote` (bd 1.5's named-service selector, and `dolt push --remote`), `create`/`gate create --repo`, `cook --search-path`, and init's backend, server and remote flags | `gc bd --rig <rig>` to pick a scope; for anything else, none |
| a qualified `//NAME/ID` operand of `show`, `update`, `close` or `delete` (or their aliases) or of a `bdp` verb, which bd 1.5 sends to its named remote NAME (refused on every city, not only split ones), and any operand starting with `//` where an allowlisted command reads a bead id; the root `-R`/`--remote` is refused on every city too | the bead's own id, with `gc bd --rig <rig>` to pick a scope |

There is no override flag for these. gc cannot verify a backup's age or a
merged revision's contents against the split, so these commands stay refused.
No refusal sends you around gc: going around it would skip every check above.

Every refusal also writes a `gc_bd.refused` event to the city's event log,
with the command path, the verb, the scope, the caller (`GC_AGENT`) and the
session, so a script's `|| true` cannot hide one.

**Requesting an addition.** The allowlist lives in
`cmd/gc/bd_split_allowlist.go`. To add a command, open an issue or a PR that
names the workflow that needs it and says why the command cannot change a
bead's class or write a cross-store edge, or how a judge would decide it. Add
a row and its tests, and add it to this section;
`TestGcBdSplitAllowlistIsDocumented` checks that this section lists every
allowlisted command. Until then the command is not available through `gc bd`
on a split city.

## Upgrading a city migrated by gc 1.5.0

gc 1.5.0's migration kept the work store's copies of every bead it moved. A
city in that state refuses to start under this build:

```
gc start: this city converged on binding "infra", and its work store still
holds N retained pre-migration cop(ies) of beads the binding now owns (...).
Every reader that reaches the work store first is served those frozen copies,
so finished workflow steps are dispatched again and again (#5987). Stop the
city and clear them — each is backed up and proven before it is removed — with:
gc storage migrate --from-work --fleet-stopped
```

That is the whole repair:

```
gc stop
gc storage migrate --from-work --fleet-stopped
gc start
gc storage status
```

The command re-proves convergence, then runs step 9 above. Copies the binding's
own garbage collection has since removed from the binding are cleared too:
they are the frozen rows the demand surface would otherwise serve forever.

If the city also holds a stranded write, the command names it and clears
nothing; run `gc storage recover-stranded --from-work --fleet-stopped` first,
then the migration again.

## Stranded writes: degraded serving

A converged city whose work store holds infrastructure beads the binding does
not serve is stranded. Before this build, one stranded row refused every
infrastructure class in every `gc` process: workers could not claim, close,
drain-ack or send mail, while the controller (which checks only at boot) kept
dispatching, and the writer that stranded the row, which never consults the
gate, kept writing.

Now the city serves degraded, as long as no stranded id is held in the binding
by a different bead and the work store holds no retained copy of a bead the
binding owns (and no clear is left unfinished):

- the stranded rows stay invisible to their class readers until repaired; a
  by-id read of one misses the binding and the work store answers with the
  only copy;
- every `gc` process prints one `WARNING: serving degraded` line naming the
  ids;
- `gc storage status` exits 1 and prints `serving: degraded`, with the repair;
- `gc doctor` reports the city as an error;
- the controller publishes `storage.binding.stranded` (see "Watching a cutover
  from outside").

A stranded id the binding holds for a different bead still refuses the whole
city, with the ids in the refusal; resolve it with `recover-stranded`'s
per-id choices (below). So do retained copies beside a strand, because a
reader that reaches the work store first is served the frozen copy and
re-dispatches finished steps (#5987): the refusal and `gc storage status`
name the clear, `gc storage migrate --from-work --fleet-stopped`, and
`recover-stranded` prints it even when it exits 1.

### Repair in place: a work bead that carries a class key

The common strand is ordinary work that a plain `bd create` stamped with
`gc.root_bead_id`, naming the workflow the writer was running. When that is
the row's only class key (no `gc.kind`, `gc.formula_contract` or other class
key, no class-deciding type or label, and no `gc.step_id`, which marks a real
formula step), `gc storage status` names it as infrastructure class "only
because of metadata", with the exact repair. Run it on the running city; no
stop is needed:

```
gc bd update <id> --unset-metadata gc.root_bead_id
gc storage status   # exits 0 once nothing is left
```

`gc bd` judges that write and allows it, because it returns the bead to the
work class its store holds. Do NOT copy such a row into the binding: it would
become a member of that workflow, the workflow's cleanup would close it, it
could take no comments, and work readers would stop seeing it.

`gc storage recover-stranded` therefore leaves these work-shaped rows in the
work store by default, lists them apart with the same repair, and exits 1
while any is left. If one really is a workflow step a writer gc could not
fence created, name it with `--move <id>` to copy it into the binding.

## Upgrading a city whose storage check refuses

Before `gc hook` claims work for a session, it reads that session's drain
state from the binding. On a city whose storage check refuses (`gc storage
status` exits non-zero), that read fails and the hook fails closed: it claims
nothing, prints `GC_HOOK_STORE_UNAVAILABLE` on stderr, and exits 2. Builds
before this behavior kept claiming from the work store, so a city can have
been refused for a long time while its sessions kept working. Deploying onto
it stops every session's claims at its next hook.

So stop such a city before the new `gc` is installed, and repair it with the
new `gc` before you start it. The `gc` you are replacing cannot finish the
repair: its `migrate` refuses a converged city over infrastructure beads that
rig scopes still hold, its `recover-stranded` has no per-id choices, and its
clear matches the copy manifest by bare id, so it can delete a bead the copy
never carried. A stopped city runs no `gc hook`, so installing the new `gc`
while it is stopped stops no claims.

```
# before you install it, in each split city's directory, with the new build
# (read-only, so safe on a running city):
/path/to/new/gc storage status   # exits 0: nothing to do for this city
# in each city where it does not exit 0:
gc stop
# install the new gc; then, with it, in each stopped city:
gc storage recover-stranded --from-work --dry-run --dump /tmp/stranded.json
# close what must not be delivered (below)
gc storage recover-stranded --from-work --fleet-stopped
gc storage migrate --from-work --fleet-stopped
gc storage status        # must exit 0
gc start
```

Recovery copies every stranded bead into the binding as it is, so an open
message there is delivered and an open wait or session comes back to life.
Read the dump first, and close in the work store, with `bd close <id>` from
the city directory, any bead that must not: stale handoff mail, for example.
A store that only timed out does not stop claims; the hook goes on and names
the fault.

On a city that already converged, the `migrate` step copies nothing: it
clears the retained copies, and infrastructure beads that rig scopes still
hold from before the split do not stop it.

### Stranded mail nobody will read: purge it instead

When the stranded beads are mail that must never be delivered, such as
weeks of unread auto-handoff mail, purge them instead of recovering them.
`--purge-type message` backs up, then deletes, every row the storage check
calls stranded whose type is `message`. It selects rows by that check, never
by manifest id, because bd reuses short wisp ids.

The purge never deletes:

- a row the binding holds as the same bead (the same id and creation time);
- a stranded row of another type, which you must still recover;
- a stranded `message` row that the classifier puts in another class, which
  is not mail and which you must still recover too.

The run names the stranded rows it leaves. Recover them with
`gc storage recover-stranded --from-work` once the mail is purged: run before
the purge, that copy would carry the stranded mail into the binding too.

It also refuses, dry run included, a work store that cannot list relations,
such as bd's Postgres backend: the restore reads every edge back through that
listing, so a purge there could not be undone.

#### 1. Rehearse

The dry run is read-only and safe on a running city:

```
gc storage recover-stranded --from-work --purge-type message --dry-run
```

It prints the count, a digest of the selection, the id range, the creation
dates, the title histogram, the number of edges, and one line per row. Its
last line is the confirmation the delete needs, for example
`--fleet-stopped --confirm-purge --expect-count 791 --expect-digest 3f2a...`.
The delete needs both the count and the digest, and refuses when the
selection it computes is not the one you reviewed. The count alone does not
pin the selection: one stranded row leaving and another arriving keeps it.

#### 2. Take a full export of the work store first

The purge writes its own backup, but take an independent one with the bd the
city pins, from the city directory, with the city stopped:

```
bd export --all -o /var/backups/<city>-work-$(date -u +%Y%m%dT%H%M%SZ).jsonl
```

`--all` includes the wisp tier and the infrastructure rows. Check the line
count before you go on.

#### 3. Purge, with the city stopped

```
gc storage recover-stranded --from-work --fleet-stopped --purge-type message \
  --confirm-purge --expect-count <n> --expect-digest <digest>
gc storage status        # converged, and it names the purge and its backup
```

Every row is first written to `infra.purged-stranded-<time>.jsonl` at the
binding root, with its metadata, labels and every edge touching it. For an
edge to a row outside the purge, the backup also records which bead that row
is (its id and creation time). The dry run and the run name every edge whose
other end the work store does not hold, such as an `external:` reference: no
restore could put it back. The file is synced and read back before anything
is deleted. The edges are removed before the rows, because
`bd delete --force` rewrites every mention of a deleted id in the text of
rows still linked to it. The run is recorded in
`infra.purged-stranded.jsonl`.

If a run stops partway, `gc storage status` reports `purge: INTERRUPTED`,
names only the purge's remedies, and exits non-zero. Until the run is
finished, restored or closed, `gc storage recover-stranded` refuses to copy,
and refuses its per-id answers too: the run may have removed the edges of
rows a copy would carry, and its backup is their only copy. Rehearse the
purge again with `--dry-run`, which refuses
wherever the run would and prints what is left and the flags that finish it,
then run the same purge again. It finishes the interrupted run over that
run's own rows:

- if rows of the run are left, it resumes from the same backup;
- if every row of the run is already gone, it records them and exits 0;
- a row stranded since the backup, or a new bead under an id the run deleted
  (bd minted it again), is not part of the run: it is named and left in
  place, and the next purge selects it;
- it refuses when a row of the run changed since the backup, or is still in
  the work store but no longer selected, for example because it was carried
  into the binding. Restore the run, or close it (below), and start again.

#### Restoring purged mail

```
gc storage recover-stranded --from-work --fleet-stopped --restore-purge <backup>
```

This puts every row of the backup back into the work store as it was, with
its id, creation time, tier, labels and metadata, and adds back the edges in
both directions. It refuses, before writing anything:

- an id the work store now holds for a different row (bd minted it again).
  The refusal names the id. While the run is interrupted, finish it by
  running the purge again, which leaves the new row in place; otherwise move
  the new row out of the work store first;
- a row the binding now holds as the same bead. It was carried into the
  binding after the purge, by an older build's `recover-stranded` or by hand,
  so the binding serves it, and this command writes only the work store.

An edge comes back only when its other end is a row of the backup or the bead
the backup recorded there. An edge whose other end no longer exists, or is a
different bead under the same id now (bd minted it again), is left out and
named, and the rest of the backup is restored. The backup keeps that edge.
When the edge left out is a row's parent-child edge, the row comes back
without that parent, and the line naming the edge says so.

While a purge run is interrupted, it restores only that run's backup. The rows
are stranded again afterwards, and `gc storage status` names them. `--dry-run`
shows what it would do, and refuses wherever the restore would. Running it
again skips what is already back.

If a restore stops partway, `gc storage status` reports `purge: INTERRUPTED`,
and `recover-stranded` refuses until the run is settled: the restored rows may
lack edges the restore had not added yet. Run the same restore again to finish
it.

If the work store cannot import rows verbatim, or cannot list relations, the
command says so, in the dry run too. Restore with the city's own bd instead,
from the city directory:

```
jq -c '.entry.bead | del(.dependencies)' <backup> > /tmp/restore.jsonl
bd import /tmp/restore.jsonl
jq -r '(.entry.deps // [])[], (.entry.dependents // [])[] | [.issue_id, .depends_on_id, .type] | @tsv' <backup> \
  | sort -u | while IFS=$'\t' read -r from to type; do bd dep add "$from" "$to" --type "$type"; done
```

First check that no id in the backup is now held by a different row:
`bd import` overwrites an existing id. When the restore refused a row the
binding holds as the same bead, leave that row out of the import (start the
first `jq` with `select(.entry.bead.id != "<id>") |`), and add the backup's
edges of that row to the binding's copy where it lacks them. Also leave out
an edge whose other end is outside the backup and is gone, or is now a bead
with a creation time other than the one its record lists under
`.entry.endpoints`: `bd dep add` would attach it to whatever holds the id now.
If the run is interrupted, close it after a raw restore with
`gc storage recover-stranded --from-work --fleet-stopped --purge-type message --abandon-purge`.
That command refuses while any row of the run, or any edge the restore would
put back, is still missing, or is back without the payload it carried.

#### Example: maintainer-city

Read-only rehearsal, with the fleet running and the new `gc` at a path no
agent runs:

```
/opt/gascity/releases/<sha>/gc storage status
#   expect: converged: yes, stranded: 791, exit 1
/opt/gascity/releases/<sha>/gc storage recover-stranded --from-work --purge-type message --dry-run
#   expect: selected: 791, one title "context cycle",
#   created 2026-08-12T17:54Z .. 2026-08-30T04:42Z.
#   Note the digest, and note any rows flagged as a reused id.
```

The window. Stop the city with the deployed `gc`, then check that nothing
can write the work store:

```
gc stop
gc unregister                     # the supervisor no longer holds the city
gc status                         # the controller is stopped
gc session list                   # no session of this city
tmux ls                           # no tmux session of this city
# no gc or bd process of this city is left (read-only check, e.g. ps)
# no old gc on any agent's PATH (for example ~/go/bin/gc): replace or remove it
```

Export the work store with MC's pinned bd, and check the message rows:

```
BD=/opt/beads/releases/mc-enterprise-d4c35678ec5e/bd
EXPORT=/var/backups/mc-work-$(date -u +%Y%m%dT%H%M%SZ).jsonl
$BD export --all -o "$EXPORT"
jq -r 'select(.issue_type == "message") | .id' "$EXPORT" | wc -l     # expect 791
```

Install the new `gc`. With it:

```
gc storage recover-stranded --from-work --purge-type message --dry-run
#   the same 791 rows, and the same digest as the rehearsal; stop if not
gc storage recover-stranded --from-work --fleet-stopped --purge-type message \
  --confirm-purge --expect-count 791 --expect-digest <digest>
#   note the backup path it prints
gc storage status
#   expect: converged: yes, stranded: 0, purged stranded: 791, exit 0
gc storage recover-stranded --from-work --restore-purge <backup> --dry-run
#   the rollback is ready: 791 to restore, no collision; nothing is written.
#   If it says the work store cannot import verbatim, the rollback is the
#   raw bd fallback.
```

Copy the backup and the ledger off the host before you start the city:

```
scp <backup> .gc/store/infra.purged-stranded.jsonl <backup-host>:<dir>/
```

If `gc storage status` still reports retained or unrecorded rows, resolve
them as described in the following sections before `gc start`.

Rollback, with the city stopped:

```
gc storage recover-stranded --from-work --fleet-stopped --restore-purge <backup>
```

If the restore cannot run, use the raw bd fallback above with MC's pinned bd.
First check that no id in the backup is now held by another row. This must
print nothing:

```
jq -r '.entry.bead.id' <backup> | sort -u > /tmp/purged-ids
$BD export --all | jq -r '.id' | sort -u > /tmp/work-ids
comm -12 /tmp/purged-ids /tmp/work-ids
```

### A reused id the binding still holds

The work store can mint a short id again once its own bead under that id is
gone. If an infrastructure bead lands under such an id while the binding still
holds the bead the migration carried under it, no copy can carry the new one:
the id is taken. Boot and `gc storage status` name these ids, and
`recover-stranded` lists them under `NOT RECORDED` with both beads side by
side. Two beads are told apart by when they were created: a bead the binding
holds under the id with the same creation time is the same bead, changed since
it was carried, and `recover-stranded` records it instead of asking. A
work-store bead with no creation time is the same bead when the binding's row
under its id was copied from the work store, which the copy marks on the row.
Decide per id which bead keeps it:

| Flag | Keeps the id | Removes |
|---|---|---|
| `--replace-binding-row <id>` | the work store's bead, copied into the binding | the binding's bead |
| `--drop-work-row <id>` | the binding's bead | the work store's bead |

Each choice first writes the bead it removes, with every dependency edge
touching it, to `infra.recover-choices.jsonl` at the binding root, re-reads
the file, and only then removes anything. Those edges go with the bead: kept,
they would point at the other bead under the same id. `--dry-run` shows both
beads of each id without writing, and repeating a choice that already took
effect is a no-op.

### A bead the copy manifest lists by id alone

A manifest written by an earlier `gc` lists some beads by id alone. When the
binding no longer holds such a bead, the manifest may not say whether the
work-store row is the bead the copy carried: it records no time to judge it
by, the row has no creation time, or the row is younger than the manifest. An
earlier `recover-stranded` added the id of every bead it copied, so the
binding may since have delivered, closed and collected that very bead.
`recover-stranded` moves such a row when it is closed. An open one it refuses
and lists with its status, type, times and title, because moving a bead the
binding already delivered would deliver it again. Decide per id:

| Flag | What it does with the work-store row |
|---|---|
| `--move <id>` | copies it into the binding as it is |
| `--record-carried <id>` | records it as the bead the copy carried; `migrate` then clears it, and the clear's backup keeps it |

`--dry-run` and `--dump` list these rows without writing.

### A bead prefix in a reserved namespace

The binding mints ids under the reserved prefixes `gcg`, `gcm`, `gcs`, `gco`,
`gcn` and `gcnq`. A split city whose bead prefix, or a rig's, is one of them,
or starts with one before its first hyphen (`gcg-alpha`), shares the binding's
id namespace, so their ids collide. Ordinary names derive such a prefix: a
city named `gas-city-ops` derives `gco`. Earlier builds only warned. This
build refuses `gc start`, boot, a config reload and `gc storage migrate`, and
`gc storage status` exits 1 and names the prefix:

```
boot plan: REFUSED — a city boot would not serve this configuration: this city
splits its coordination classes into a binding that mints ids under the
reserved prefixes (...), and the city's bead prefix "gco" (derived from
"gas-city-ops" unless set) is in the reserved "gco" namespace; ...
```

The refusal is standing, so from deploy on every `gc hook` in the city fails
closed and claims nothing, and the repair steps above do not clear it. Fix it
before you install the new `gc`, with a prefix whose first segment is outside
the reserved set:

| Prefix | Set it with |
|---|---|
| The city's | `workspace_prefix = "<prefix>"` in `.gc/site.toml` |
| A rig's | `prefix = "<prefix>"` on its `[[rigs]]` entry |

The new prefix applies to beads minted from then on. Work beads already minted
under the reserved prefix keep their ids, which the split city looks up in the
binding: the new prefix does not move them.

## Watching a cutover from outside

A boot that reaches a verdict about the binding publishes one
`storage.binding.*` event carrying that verdict and, on a serving outcome, the
size of the proven copy it rests on:

| Event                            | Meaning                                                 |
| -------------------------------- | ------------------------------------------------------- |
| `storage.binding.converged`      | Serving. Either a proven copy populated the binding, or the city was born split and the work store holds no infrastructure bead. |
| `storage.binding.genesis`        | Serving a binding created for a city with nothing to move. |
| `storage.binding.unconverged`    | Refused: config and data disagree. `invariant` says how. |
| `storage.binding.uncheckable`    | Refused: the check that would decide could not run.      |
| `storage.binding.stranded`       | The work store holds infrastructure beads the binding does not serve. `serving` says whether the city serves degraded (true) or refuses because a stranded id is held in the binding by a different bead (false). |
| `storage.binding.not_configured` | This city has no infrastructure split.                   |

The last one is a verdict, not the absence of one, and it is why a subscriber
can gate on these events at all: silence would otherwise be indistinguishable
from a gate that crashed before deciding.

`outcome` is finer than the event type. The refusals `unconverged`,
`born-split-blocked`, `genesis-blocked`, `retained-copies`,
`identity-mismatch` and `binding-corrupt` all arrive as
`storage.binding.unconverged`, because a
subscriber branches on "is this city serving" and all of them answer no. The
`outcome` field says which no it was and `invariant` says why, so a consumer
that switches on `outcome` must handle every value, not only the type names.
`stranded` has its own type because it answers both ways. `serving` is set
only by a boot gate (a controller boot, or a `gc` process resolving its
routes) and says what that gate did; it is absent on operator-command and
recheck events and on events older builds recorded, and absent means "not
stated", never false. A stranded event also carries `stranded`,
`held_different`, `presumed_reused` and `retained` (each up to 50 ids) with
`stranded_count`, `held_different_count`, `presumed_reused_count` and
`retained_count`.

**Alert on `storage.binding.stranded`.** A stranded city no longer announces
itself by refusing to start. The controller publishes the event at boot and
from a read-only recheck it runs every 10 minutes (events marked
`recheck: true`), whenever the definitive verdict changes, and publishes
`storage.binding.converged` once the set is empty again. A recheck whose read
fails transiently publishes nothing; one that cannot run for a standing
reason publishes `storage.binding.uncheckable` once. Neither stops anything:
the running controller keeps serving.

`proven_beads` is zero on every refusal, where it means the size was not
established rather than that the copy is empty. On `genesis` the zero is real.
It is also real on a born-split `converged`, where it means something else
again: no copy ever ran, and the discipline being reported is that the work
store holds nothing the binding would need. Those two are told apart by
`database`, which a born-split event leaves empty.

**Some refusals publish nothing, on purpose or otherwise.** A `[storage.classes]`
arrangement this build cannot serve at all, a plan that does not resolve, and a
binding whose provider opens no bead engine are all refused before any verdict
about the binding exists — the last deliberately, so a permanently unservable
binding does not publish `converged` on every boot. Gate on the events for the
cutover states above; read the exit code and stderr for the config states, which
no event describes.

### `gc bd ready` stops answering, on purpose

After the split, `gc bd ready` is refused with exit 1 on this city no matter
what arguments it is given, and the refusal names the relocated class and the
binding. `gc bd list --ready` is refused the same way, because bd documents that
flag as "same semantics as bd ready" and runs the same query. It is not a bug
and it is not scoped to the arguments: `bd ready` computes a frontier over the
one ledger `bd` resolves from the working directory, and takes no selector that
could reach the binding, so its answer is the work-class subset of the city's
ready set and nothing distinguishes that from the whole of it.

Use `gc ready` instead. It federates the city store, the binding and the store
of every rig that is not suspended, and exits non-zero naming the leg it could
not read rather than returning a short array. A rig suspended with
`gc rig suspend`, or declared `suspended_on_start` and not resumed, is skipped
just as the controller skips it: what its own store holds comes back on
`gc rig resume`, and routed graph work in the binding stays visible throughout
(see [`gc ready`](/reference/cli#gc-ready)). Every worker's generated work query
is already swapped onto it, so this affects operators and ad-hoc scripts, not
the work loop. The core orphan-sweep order also reads in-progress claims
through it.

`gc ready` is flag-compatible with the `bd ready` invocation that generated work
query builds — **not** with all of `bd ready`. It takes `--assignee`,
`--unassigned`, `--metadata-field`, `--exclude-type`, `--exclude-label`,
`--sort`, `--limit`, `--include-ephemeral`, `--status` and `--json`, and rejects
the rest of bd's ready surface (`--label`, `--label-any`, `--parent`, `--type`,
`--priority`, `--offset`, `--has-metadata-key`, `--mol`, `--include-deferred`,
`--gated`, `--claim`, and every single-letter shorthand such as `-u` or `-n`).
Its `--sort` takes `oldest|newest`, not bd's `priority|hybrid|oldest`. If your
query needs a flag only bd has, narrow with `--metadata-field` or read the
relocated class directly from the binding —
`GC_BD_ALLOW_RELOCATED_CLASS_READ=1` runs the one-ledger read anyway when the
work-class subset is genuinely the answer you want.

Make sure the `gc` on every agent's `PATH` is the build that has `gc ready`:
the generated work query shells out to it by name, and an older `gc` on `PATH`
fails every hook with `running work query: exit status 1`.

## Custom work queries on a split city

An agent's `work_query` and `scale_check` are shell text that `gc` runs for you.
A custom one written before the split may read only the work ledger, or may
lose a reader failure, and nothing in the split boot check notices. After the
split, `gc bd ready` and `gc bd list --ready` are refused on a split city. A
query that hides that refusal (`2>/dev/null`, `|| printf '[]'`, a trailing
pipeline stage) or sets `GC_BD_ALLOW_RELOCATED_CLASS_READ=1` gets a short or
empty list instead of an error, so work in the relocated classes is never
picked up.

`gc config show --validate` reads each agent's resolved `work_query` and
`scale_check` as text (imported packs, patches and overlays included) and prints
an advisory for each unsafe shape. It never runs a query, never rewrites one,
and never changes the exit status: an invalid config still exits 1, and a valid
one with advisories still exits 0. The advisories are on stderr as
`gc config show: warning: ...` and under `validation.warnings` with `--json`.
Prompts and `start_command` are not scanned.

```sh
gc config show --validate
gc config show --validate --json | jq -r '.validation.warnings[]'
```

Each advisory names the agent, the field and the shape:

| Shape | Applies | Why it is unsafe |
| --- | --- | --- |
| `gc bd ... ready` or `gc bd list --ready` | Split cities only | bd reads the work ledger only. The relocated classes are not in the answer. |
| A comma list in `--exclude-type` or `--exclude-label` | Every city | Each flag takes one value. A comma list is one literal and excludes nothing. |
| `--rig` on `gc ready` | Split cities | `gc ready` selects by route and ignores `--rig`. |
| `gc ready` with no `--limit` | Split cities | A converted reader states its bound. |
| A `gc ready` reader whose exit status is lost | Split cities | A failed read looks like an empty queue. |

The lint is advisory text matching, not a shell parser. A reader inside a
double-quoted `$(...)` or one assembled at run time is not seen, so a clean
`--validate` is not proof that a query is safe. Raw `bd ready` is not flagged:
it is the deliberate city-ledger reader of the investigator and pack-author
roles (S5), and it keeps its reopen triggers.

### The route-keyed reader

Replace a label reader with `gc ready` keyed on the agent's route. Copy the
route from live routing evidence (`gc.routed_to` on the beads that agent
claims), do not compose it by hand, and audit first: list the routes and labels
in use, then compare what the old query returned with what the new one returns.
Record each difference by bead ID. Expect deltas, such as work that is now
eligible because the route is read across every store, label-only work the
route no longer reaches, and ordering and limit changes. An empty queue is
"not exercised", not a pass.

```sh
gc_out=$(gc ready --metadata-field "gc.routed_to=forge/worker" --unassigned \
  --exclude-type step --exclude-type molecule --exclude-type convoy \
  --exclude-label hold:mayor --exclude-label hold:external \
  --exclude-label human --exclude-label parent-record \
  --limit 100 --json) || {
  gc_rc=$?
  printf 'gc ready failed (exit %s)\n' "$gc_rc" >&2
  exit "$gc_rc"
}
printf '%s\n' "$gc_out" | jq -c '[.[]|select((.metadata."gc.budget_deferred_until"//"")=="" and (.metadata."gc.rebuild_deferred_until"//"")=="")]' \
  | if command -v quiet-window >/dev/null 2>&1; then quiet-window claim-filter; else cat; fi
```

What each part is for:

- **Existing flags only.** `--metadata-field`, `--unassigned`, `--exclude-type`,
  `--exclude-label`, `--limit` and `--json` are `gc ready` flags. Do not
  reach for `--label`, `--label-any` or `--rig`: `gc ready` rejects the first
  two and ignores the third.
- **Repeated exclusions.** Give each excluded type and label its own flag.
- **An explicit limit.** Name the bound. `--limit 0` is the explicit "no cap" for a
  reader whose cap is applied later by a global filter.
- **The capture exits at the top level.** `gc ready` exits non-zero naming the
  leg it could not read. The guard turns that into the script's own exit
  status. Do not put the reader at the end of a pipeline, behind `|| printf '[]'`,
  inside `{ ...; } | cat`, or in an unguarded `$(...)`: each one reports a failed
  read as an empty queue.
- **Downstream stages stay after the reader.** Filters such as the `jq` deferral
  filter and `quiet-window claim-filter` run on the captured text, in the same
  order as before.

A triager that keeps a global cap (S6) keeps its structure: the city-scope
guard, a guarded `gc ready --limit 0 --json` capture, and the `jq` filter that
applies the cap and the claim test.

### Scans that are not dispatch

`GC_BD_ALLOW_RELOCATED_CLASS_READ=1` makes `gc bd ready` run its one-ledger
read on a split city anyway. It is a gate-blind work-class read: the answer is
the work ledger's subset only, with the refusal that would have said so turned
off. Use it for a one-off, non-dispatch scan whose answer is genuinely the
work ledger. Never use it as a dispatch reader, in a `work_query` or a
`scale_check`. The lint flags that form on purpose, because it is the same
split-blind reader with its guard removed.

Inventory the scans that are not hook queries (S7), and the ones in prompts or
`start_command` (S8, which the lint does not scan). Convert each to a route
reader or mark it split-exempt with the reason.

### Evidence, in order

Do the checks below in this order, and keep the output with the change:

1. **E1.** The deployed binary identity at the controller and on the fresh
   `PATH` of each agent class. The Graphviz `/usr/bin/gc` is not Gas City's.
2. **E2.** A route probe in each E1 environment: exit 0, a JSON array, the
   expected route and the exclusions.
3. **E3.** Unsplit parity per converted role that has work, plus or minus the
   recorded delta IDs.
4. **E4.** The API route observed, and identical default-versus-local read IDs
   from an environment the controller can reach.
5. **P1.** The reviewed pack change has landed.
6. **P2.** A hook tick selects a bead and a claim lands in the right ledger, per
   converted rig and role that has work. Empty queues are not exercised.
7. **T-A5.** The disposable split-fixture rehearsal succeeds. Only then is the
   split itself an operator decision.

The pack-side tests that run a converted query and fail loudly (the T-A6 cases:
a failing `gc ready`, a comma list, an unguarded capture, a swallowed exit) are
executable pack tests and belong to the pack suite, tracked at HQ bead
`gm-0qegy3`. The lint's fixtures cover the same shapes as text. This runbook
changes no selector, API, pack or runtime.

## Snapshots and restoring the binding

`gc storage snapshot` writes a snapshot of the city's stores into a new
directory, `.gc/snapshots/<id>/` by default (`--to DIR` to put it elsewhere):

```
# live, read-only: the binding alone
gc storage snapshot --binding
# with the city stopped: the binding, the work store and every rig
gc storage snapshot --binding --work --rigs --fleet-stopped
# re-read one and prove it against its manifest
gc storage snapshot --verify <id>
```

Each store gets an exact copy where its kind has one, and a JSONL of every
row with its edges and their payloads:

| Store | Exact copy |
|---|---|
| SQLite binding | `VACUUM INTO`, proven with `PRAGMA integrity_check`. The copy is one self-contained file in rollback-journal mode |
| The city's managed Dolt | its data directory, copied with the server stopped, when the snapshot's maintenance window started the server (otherwise a Dolt tag, as below) |
| Other native Dolt | a Dolt tag, `gc-storage-snapshot-<id>-<dir hash>`, of HEAD |
| bd CLI, hosted bd | `bd export --all` |
| File | a copy of the file |
| Generic exec | none |

Know what each one can bring back:

- **The JSONL is a record, not a restore source.** No tool imports it yet
  (the manifest says `"jsonl_restorable": false`). For a generic exec store,
  which has no exact copy, a snapshot is therefore not a way back to the
  store.
- **A Dolt tag holds the committed tables only.** bd keeps wisps in
  `dolt_ignore`'d tables, so they are not in the tag; the JSONL holds them. A
  working set with uncommitted changes is noted in the manifest.
- **The binding is restorable** (below).
- **The whole city is restorable** from a snapshot taken before the split,
  when each of its stores has a file copy or a managed Dolt data directory.
  Take it with `gc storage snapshot --work --rigs --fleet-stopped` before you
  add `[storage]` and run `gc storage migrate --from-work`, as `gc storage
  preflight --split` lists it. `gc storage snapshot restore <id> --city
  --fleet-stopped` puts back the stores, city.toml and the city's storage
  records (`.gc/min-gc-version`, the served-binding and cleared notes), moves
  the binding root aside, and proves each restored store against the
  snapshot's JSONL. Only `gc storage snapshot --work` copies the data
  directory: the mandatory snapshot `gc storage migrate --to-work` takes
  holds the binding, which `--city` never restores, so it takes a Dolt tag.
  The data directory copied is the one the managed Dolt serves,
  `<city>/.beads/dolt`. A `GC_DOLT_DATA_DIR` in the environment that names
  another directory refuses the snapshot and the restore. The copy holds
  every database the server serves. Without `--rigs`, the snapshot of a city
  whose rigs keep their stores there is refused before it starts or stops
  anything, because it would record no store for those databases. A database no store
  of the city keeps (gc's probe database `__gc_probe`, the one `gc rig
  remove` leaves behind) is named in a note on the work store: the restore
  puts it back as the copy holds it and names it unproven.

  The restore refuses before anything moves:
  - a snapshot that holds a binding;
  - a snapshot of a split city (one that records a served-binding or cleared
    note);
  - a city.toml that, with the city's include fragments as they are now,
    still declares a split;
  - a store whose copy is a Dolt tag or a bd export;
  - a data directory copy holding a rig's database the snapshot records no
    store for, which the restore would roll back unproven;
  - a rig imported since the snapshot whose store the snapshot does not
    hold;
  - a store it replaces that another registered city also uses: the work
    store, a rig's, or any other database of the managed Dolt's data
    directory. The restore replaces each store whole, so it cannot leave the
    other city's rows as they are. `--force=shared-store:<identity>` does not
    lift this, and the restore refuses it. `gc storage migrate --to-work` is
    the way back for a city whose store another city shares;
  - a live controller;
  - a running managed Dolt;
  - too little disk for the data directory copy.

  Every file it replaces is kept as `*.pre-restore-<ts>`. city.toml is
  copied aside, so it is never missing. The work-dir export leaves these
  files out. The journal, `.gc/storage-city-restore.json`, holds `gc start`
  and every other writing storage command until the restore ends, and keeps
  the snapshot pinned against retention until then. Run again, the same
  command finishes an interrupted restore.

  The snapshot records when it took each copy and when it read the store's
  rows for the JSONL. A row the JSONL dates in between, each moment taken to
  the second, was written during the snapshot. The restore reports it, with
  where its later content is kept, and the proof passes. Any other
  difference fails the proof, and the city stays held. Resolve it and run the
  restore again. When that cannot be done, add `--accept-unproven` to end the
  restore anyway. It records the rows the proof failed on in the journal and
  in `.gc/storage-attestations.log`, a `#gc:unproven` line each after the
  acceptance, so the record outlives the journal the next restore replaces.
  It lists every file the restore kept aside, and releases the city.

  The copy of a managed Dolt's data directory is refused, before the server
  stops, when it would leave less than the managed Dolt's critical floor
  (`GC_DOLT_MIN_FREE_BYTES`) free, and `gc storage preflight --split` counts
  the data directory in its disk estimate. `gc storage migrate --to-work` is
  the other way back; on native Dolt it refuses an edge that carries a
  payload, and `gc storage preflight --split` says under `way back` whether
  the city has any.

A snapshot directory holds `manifest.json` only once every file in it has
been re-read and proven, so a directory without one is an interrupted
snapshot: `--verify` refuses it, and the next snapshot into the same
directory removes it. `--keep N` (default 2) keeps the newest N of this
city's snapshots; snapshots of another city or work store in a shared `--to`
are left alone. A snapshot with a `pinned` file in its directory is never
counted or removed.

On a split city the core `binding-snapshot` order snapshots the binding every
6 hours into the core pack's state directory,
`<city>/.gc/runtime/packs/core/binding-archive/`, and keeps the newest 4
(`--keep 4`). On a city with no binding it does nothing. Its snapshots are
not in the default directory, so pass that directory as `--to` to verify or
restore one:

```
gc storage snapshot --verify <id> --to <city>/.gc/runtime/packs/core/binding-archive
```

### Restoring the binding

With the city stopped, and `--to` naming the directory the snapshot is in
(`.gc/snapshots` when it is left out):

```
gc storage snapshot restore <id> --binding --fleet-stopped --to <dir>
```

The whole sequence for a binding a boot refused as `binding-corrupt`, or one
`gc doctor` reports damaged, with `--to` left out for the default directory
and set to `<city>/.gc/runtime/packs/core/binding-archive` for a snapshot the
`binding-snapshot` order wrote:

```
gc stop
gc storage snapshot --verify <id> --to <dir>            # optional
gc storage snapshot restore <id> --binding --fleet-stopped --to <dir>
gc start
```

An id that is not in that directory is reported as missing, with the
snapshots that are there.

It installs the snapshot's database in WAL mode, raises the id floor past
every id the replaced database held (a wrapped range included), and keeps the
replaced database, with its `-wal`, `-shm` and `-journal`, beside it as
`*.pre-restore-<ts>`. A live database too damaged to open is restored over
too: the restore warns that it could not check that database for rig imports
(below), and keeps it aside like any other.

> **Do not copy a snapshot's `beads.sqlite` into place by hand.** It is in
> rollback-journal mode, so a binding served from it makes every reader stall
> the controller's writers, and a copy put down next to the live database's
> `-wal` can have that WAL replayed into it. The restore command switches it
> to WAL and moves the old files aside first.

From the moment the restore starts copying until it finishes, the binding
counts as stale (`infra.restoring` beside it): every `gc` that boots refuses
it and names the restore. A refusal before the live database moves changes
nothing. A restore interrupted after that holds the city stale until you run
the same command again. If one was interrupted before it moved anything, the
stale message says the database is still in place; remove `infra.restoring`
to keep it. A re-run that fails before it moves anything puts back the
record the earlier run left, so the stale message still names the files that
run moved aside.

A binding whose re-copy (`gc storage migrate --from-backup`) never finished
can be restored instead. The installed snapshot is a whole binding, so the
restore removes the re-copy's `infra.recopying` along with its own record.

The restore refuses a snapshot of another work store (compared as boot
compares a marker: the project id, else the database; never the path), and
one taken before the binding's records changed: a migration, a recovery or a
rig import since. A rig marked clean since, and a marker that only gained its
`work-store` identity line, are compatible.

**Rolling back past a rig import.** A snapshot from before `gc storage migrate
--from-rigs` imported a rig refuses, naming the rig's records
(`infra.rig.<rig>.migrated` and its cleared note). The binding's database is
only half of the rollback: the rig's rows left the rig's store. To go back:

> **Step 1 must come first.** Moving the rig's records aside without first
> restoring the rig's store would make the binding restore drop the rows the
> import carried (they are in the binding and no longer in the rig), so they
> would end up in neither store. The restore refuses that case: it checks the
> live binding for rows stamped as imported from a rig that the snapshot lacks
> (not the cross-store gates the import minted in the binding, which the rig
> never held), reads the rig's own store for them (starting the city's
> bead-store provider for the read when it is stopped), and refuses the rows
> the rig does not hold under the same id and created_at, naming the rig and
> the rows, and which of them are ephemeral or no-history rows.

1. With the city stopped, put every row the import carried back into the
   rig's own store, under its id and `created_at`. The import moved rows of
   both tiers: the rig's committed rows, and the ephemeral and no-history rows
   bd keeps out of Dolt history, in its `dolt_ignore`'d tables. By default gc
   stores sessions, waits, nudges, order tracking and mail that way, and,
   under `[beads] bd_compatibility = "bd-1.0.5"`, its wisp and workflow rows
   too. Two sources hold both tiers:

   - **The import's own backup**, `infra.rig.<rig>.retained-source.jsonl`
     beside the binding: every row it cleared from the rig, with its edges.
     Import it with plain `bd`: `gc bd import` cannot do it on a split city,
     because the binding holds these rows' class and their ids, so it refuses
     them. Run every bd command of this step in the rig's directory, in a
     shell with no `BEADS_*`, `BD_*` or `GC_*` variable set. bd takes its
     store from `BEADS_DIR`, its Dolt server from the `BEADS_DOLT_*` variables
     and its settings from `BD_*` before it looks at the directory it runs in,
     and a gc agent session sets them for its own store: a bd run from one
     writes the rig's rows into that store instead, and every re-run writes
     them again. gc, in turn, takes its city from `GC_CITY`, `GC_CITY_PATH`
     or `GC_RIG` before the directory it runs in, and a gc agent session sets
     them for its own city: `gc rig list` run from one lists that city's rigs,
     and a rig of the same name there passes the check below. bd reads no
     `GC_*` variable. So open a shell of its own for this step, clear them
     there, name the city, and check where bd points before anything is
     imported:

     ```bash
     for v in $(env | cut -d= -f1 | grep -E '^(BEADS|BD|GC)_'); do unset "$v"; done
     gc --city <city path> rig list   # it must say "Rigs in <city path>:"
     cd <rig path>                    # the rig's Path in that list
     bd where                         # its first line must be <rig path>/.beads; stop if it is not
     ```

     Then, in that shell, run step 4 of [Restoring the work store from the
     backup](#restoring-the-work-store-from-the-backup) with `B` set to this
     file's full path, `bd` in place of `gc bd`, and from the rig's
     directory, not the city's. Run `bd where` again in the same block, just
     before its `bd import`, and stop if its first line is not
     `<rig path>/.beads`. bd's import keeps each row's `created_at`, which
     the restore matches on, and the transform's `wisp_plane` marker puts
     each ephemeral and no-history row back in bd's `dolt_ignore`'d tables;
     without it, bd imports a no-history row among the committed rows. bd
     1.3.2 to 1.3.4 leave out of the import each edge between a row they put
     in those tables and one they do not, a parent link included, and print
     `Skipped dependency: <row> -> <row>: cross-bucket dependency …` for it;
     the 1.3.0 Enterprise build keeps them. Add them back, still in that
     shell (an edge bd kept is left as it is):

     ```bash
     # Each edge between a restored ephemeral or no-history row and a
     # restored committed one.
     jq -rs '(map({key: .id, value: (.wisp_plane == true)}) | from_entries) as $plane
       | .[] | (.wisp_plane == true) as $p | .dependencies[]
       | select($plane[.depends_on_id] != null and $plane[.depends_on_id] != $p)
       | "\(.issue_id) \(.depends_on_id) \(.type)"' /tmp/gc-restore.jsonl |
       while read -r issue on kind; do bd dep add "$issue" "$on" --type "$kind"; done
     ```

   - **A Dolt backup of the rig synced before the import and not since**
     (`dolt backup restore`).

   A Dolt tag holds the committed tables only: `CALL DOLT_RESET('--hard',
   '<tag>')` to the tag a `--rigs` snapshot took brings back the committed
   rows and none of the others, and the restore in step 3 refuses while those
   are missing, naming the import's backup. A Dolt backup synced since the
   import holds neither. A reset or a backup restore also undoes every write
   to the rig since then, its work included; the import's backup adds back
   only the rows the import cleared.
2. Move the rig's records aside, its backup included once step 1 has used
   it: `infra.rig.<rig>.*` beside the binding, and
   `.gc/storage-infra-cleared.rig.<rig>.json`.
3. Restore the binding: `gc storage snapshot restore <id> --binding --fleet-stopped --to <dir>`.
4. Check with `gc storage status`: the rig shows as awaiting import again.

## Reversing the split

`gc storage migrate --to-work` is the automated rollback after cutover. It
copies the binding's **current** rows back, so nothing written since the
cutover is lost, and then retires the split:

```
gc storage migrate --to-work --dry-run   # the plan and every refusal; live, no lock, writes nothing
gc stop
gc storage migrate --to-work --fleet-stopped
gc start
```

In order (each phase is recorded in `.gc/storage-reverse.json`, and a run
killed or paused at any point is continued by the same command):

| Phase | What it does |
|---|---|
| R0 | snapshots the binding, the work store and every rig into `.gc/snapshots/<id>/` and pins it; writes the journal and `infra.reverting` beside the binding |
| R1 | each rig's imported rows back into the rig's own store, the `gc.root_store_ref` its import added taken off; proven against the reopened store |
| R2 | every other row into the work store, ids kept, edge payloads kept, and each cross-store edge a migration recorded (`gc.migrated_cross_edges`) restored where both ends now share a store; proven; the work store's id floor raised past the ids it got back |
| R3 | the reverse manifest, `infra.reversed.beads`, written and re-read |
| R4 | `city.toml` without `[storage]`: its bytes from before the split when the guided split's journal holds them and the file is byte for byte what the split wrote, otherwise the section removed in place, every other line and comment kept. The edit is composed and loaded in memory before the copy starts, so a `[storage]` a fragment declares is refused up front. The served-binding note and the city's and each rig's cleared notes are renamed `*.reverted-<run>`, and `.gc/min-gc-version` is removed |
| R5 | the binding root renamed `<root>.reverted-<run>`, the rigs' import records with it |

Before R3, and before the binding is archived, the binding is read again and
compared with the one the copies were planned from; a binding that changed
(a writer still reaches it) puts the reverse back to R0, and the next run
copies again. Before R4 and before the archive, each store it wrote is listed
again under its stamp against its manifest: a row gone puts it back to R0 the
same way. Once a `--to-rigs` has begun clearing the binding, it never goes
back: a row a rig lost that the binding still holds is copied back from the
binding, with the stamp and its edges: before its first delete, the clear
records in the journal every edge that touches a row it removes, in the
binding and in the rig, so an edge from a row the clear already removed is
restored too. A recorded edge whose other end neither store holds any longer
is reported as not restored, and one whose other end the binding keeps is
recorded on the row as dropped (`gc.migrated_cross_edges`), as the reverse
records any edge it cannot carry. A row an interrupted re-copy wrote that
differs from the binding's is written again. A row gone from both refuses, nothing changed: put
it back into its rig by hand carrying `gc.infra_reversed_from=<stamp>` (the
refusal prints the stamp; the snapshot taken before the reverse holds the
row as it was), then run the reverse again. A re-copy never deletes a
stamped row the binding no longer holds; it refuses, since that row may be
the only copy. Inspect it in that store (`bd show <id>`), then delete it with
`bd delete <id>` if it is not wanted and run the reverse again, or abandon
the reverse with `--abort-reverse`.

Every row it writes carries `gc.infra_reversed_from=<binding>/<run>`, the run
being its start to the nanosecond and a random suffix. Before it writes
anything it records, in the journal, the stores it writes and every edge
those stores already held onto a row it is about to write (an older clear
re-added `W -> D` edges with `D` only in the binding). From the first phase
until the last, boot, `gc doctor` and every other storage command refuse the
city and name both ways out:

- `gc storage migrate --to-work --fleet-stopped` finishes the reverse;
- `gc storage migrate --abort-reverse --fleet-stopped` abandons it: it deletes
  exactly the rows carrying that stamp from the stores the journal names, puts
  back the edges those stores held onto them, puts back `city.toml`, the
  renamed records and the version floor, removes the reverse's records, and
  unpins the snapshot (which it keeps). The binding was not written, so the
  city is split again as it was. A store that would refuse one of those edges
  back (native Dolt, for an edge onto its own prefix, or for any edge payload)
  refuses the abort before anything is deleted; finish the reverse instead.
  If you changed `city.toml` after R4 edited it, the abort keeps your change:
  it refuses, before it deletes anything, until the file declares the split's
  `[storage]` again. Put `[storage]` back as the split had it (the journal
  `.gc/storage-reverse.json` holds the earlier file as `city_toml_before`)
  and run the abort again. Once the abort has begun deleting, the reverse
  cannot be resumed: run the abort again to finish it. Once R5 has renamed
  the binding root the reverse can only be finished.

Like the forward migration, the reverse and its abort refuse a work or rig
store another registered city also uses, until `--force=shared-store:<token>`
attests it, and refuse while that city holds its controller lock.

`--time-budget` bounds a reverse as it bounds the copy: it stops at a batch
boundary, exits 75, and the next run continues.

It refuses, writing nothing, and names each bead and the fix:

- an **open cross-store gate**: a single store has no release lane, so it would
  hold its owner forever. Close the work it waits on, or cancel the owner's
  workflow (`gc workflow delete <root>`);
- a **cross-store gate an operator closed**, where the edge it stood for would
  hold an open row again: the close released the rows that waited on the gate
  whatever its blocker does, and a single store has no gate to keep that. The
  refusal names each row, the gate's unfinished blocker it would land with,
  and the gate. Finish or close the blocker, or close the row. To let a
  drain's item run while its blocker stays open, remove each named row's edge
  onto the gate and the drain's convoy member's edge onto the blocker, which
  a drain on one store projects onto its item on every pass;
- an **open row the binding minted for a rig's scope** (D8): no reader reaches
  it on a single-store city. Finish or cancel its workflow; closed ones move to
  the city store;
- an **edge whose rows would land in different stores** while it still joins
  them, since no cross-store edge is ever written. A blocking edge (`blocks`,
  `waits-for`, `conditional-blocks`) holds its open row until the blocker is
  finished: a blocker that is open, or closed with `gc.work_outcome=blocked`,
  still holds it, so dropping the edge would release the row. Finish the
  blocker, or close the dependent. Any other edge joins two open rows: close
  one side;
- an **edge payload** (a `waits_for` gate's) going into a store that cannot
  write one: native Dolt has no edge-payload writer yet. That includes an
  edge such a store already holds onto a row the reverse writes, which a
  resume or an abort would have to put back;
- a generic exec work store whose provider has no `import` op (listed by its
  `capabilities` op): it cannot take a bead under its own id. Roll back by
  restoring the snapshot instead;
- an explicit `session_reconciler = "v2"`, which would refuse the reverted
  city's boot. `--reconciler=legacy` rewrites the key in R4's edit;
- a binding whose root is or holds the city's `.gc` or a rig (a `path` of
  `.gc` or `.`, or any directory above the city), or is, holds or lies inside
  a directory a store keeps its files in: the city's `.beads` (bd's files, and
  the managed Dolt server's data in `.beads/dolt`) and each rig's `.beads` and
  `.gc`. R5 renames the binding root with everything under it, so it would
  take the city's own state, a rig, or a store the reverse just copied rows
  into. Keep the city split, or roll back by restoring the snapshot instead. A
  root inside the city's `.gc`, such as the default `.gc/store`, is not
  refused;
- an id the work store already holds as another bead, a rig import that has
  not finished, and a rig the city no longer configures.

Before those, `--to-work` checks the work store with the containment check
boot runs (see "Stranded writes: degraded serving"). Once the split is
retired the work store serves every class, so no row it holds stays hidden
from its readers. The rows the reverse wrote carry its stamp and are left
out, so a resumed run is not refused for them. While one of these is left,
the plan lists no other refusal:

- an **open stranded row**, an infrastructure row the work store holds that
  the binding does not serve: an open message would be delivered, and an
  open session or wait would run again. Close each one that must not come
  back with `bd close <id>`, run from the city directory. Purge stranded mail
  nobody will read instead (see "Stranded mail nobody will read: purge it
  instead"). Or carry them on: `gc storage recover-stranded --from-work
  --fleet-stopped` copies every stranded row into the binding as it is,
  `gc storage migrate --from-work --fleet-stopped` clears their work-store
  copies, and the reverse then brings them back;
- a **stranded id the binding holds for a different bead**, open or closed:
  the id would name two beads. Decide each with `recover-stranded`'s
  `--replace-binding-row` or `--drop-work-row`;
- **retained pre-migration copies** (see "Upgrading a city migrated by gc
  1.5.0"): one refusal names the clear, `gc storage migrate --from-work
  --fleet-stopped`, as boot does. The clear refuses while a stranded row is
  left, so settle those first.

A closed stranded row, and a row that is infrastructure class only because
of metadata (see "Repair in place: a work bead that carries a class key"),
stay in the work store as they are, which is where a single-store city keeps
them: the plan names them and the reverse goes on. A binding that converged
before its copy manifest was recorded cannot be checked; the plan says so.

Both reverses check each rig they return the same way, and these come first
too: `--to-work` every rig with a store of its own, `--to-rigs` the rigs it
names. A rig that was imported, or recorded clean, is relic-free: readers of
its graph, orders and sessions rows skip its store, so an infrastructure row
a raw writer put there afterwards is hidden from them, and `gc storage
status` calls the rig stranded. The reverse gives the rig's store every class
back (`--to-work`) or gives the rig its relic legs back (`--to-rigs`), so it
classifies the rig's rows as `gc storage status` does, leaves out the rows it
wrote, and refuses:

- an **open stranded row** in the rig of the graph, orders or sessions class:
  an open session or wait would run again, and an open workflow or order row
  would run again. Close each one that must not come back with `bd close
  <id>`, run from the rig's directory. Or carry them on:
  `gc storage migrate --from-rigs --rig <rig> --fleet-stopped` copies them
  into the binding, and the reverse brings them back with the rig's other
  rows;
- a **row under an id the rig's import moved** for a different bead, of any
  class, open or closed: the reverse returns that bead under its id.
  Re-create the rig's row under a new id.

A closed stranded row, a row that is infrastructure class only because of
metadata, and open stranded mail or nudges stay in the rig as they are, and
the plan names them. Mail, external messaging and the nudge queue read only
the city's store, split or not, so nothing delivers a message or a nudge
from a rig's store. A rig
still awaiting import hides nothing, because its relic legs serve it, so the
reverse does not check it.

A reverse resumed before R3 plans and checks again, and a row a raw writer
put in a store since is refused the same way. While the reverse is open,
every `gc storage` command these fixes run refuses, `recover-stranded`
included, so on a resume the refusal names `--abort-reverse` first: abandon
the reverse, settle the rows, then start it again. `bd close` works either
way.

Closed cross-store gates are not carried. Each row that waited on one gets
back the edge the gate stood for, row -> blocker, from the gate's own
metadata, where the row and the blocker land in one store; where they do
not, the row records the edge as one the reverse drops. For a gate a
migration minted, that row is the gate's owner. For a drain gate the runtime
minted, it is each of the drain's items: the drain's control bead owns the
gate but waits only on its items, so it gets no edge. A gate gc closed
itself (released or retired by the gate lane, or closed by a workflow
teardown) can open again: a live drain reopens it when its blocker holds
again, so its edge comes back. An operator's close is final, so where the
gate's edge would hold an open row on an unfinished blocker in one store,
the reverse refuses instead (see above). `--to-rigs` takes out of the
binding the closed gates of the rows it returns, those the rig's import
minted and those the runtime minted for them since, which carry no import
stamp, and refuses an open one. A gate that a row the binding keeps still
waits on stays there with that row, and a gate whose owner stays in the
binding stays there as it is. Records the clear wrote on work beads stay on
them. An edge the reverse drops (one that would cross stores once it no
longer joins its rows, or one onto a row no store holds) is recorded as
`gc.migrated_cross_edges` on the row it moves, so a later import can restore
it.

Fields the destination store does not hold are not carried: a native Dolt
work store keeps no step `ref` (the reverse copies it into `gc.step_ref` when
that is absent, and prints how many), stamps its own `updated_at`, holds a
parent as a parent-child edge (the reverse writes that edge for a row whose
parent lands with it), and puts bd's infrastructure types (`message`,
`agent`, `role` unless `types.infra` says otherwise) in its wisp tables,
exactly as for a row created there. A proxied work store whose write leaf
cannot keep a bead's id, status and timestamps is refused.

### Returning one rig: `--to-rigs`

`gc storage migrate --to-rigs --rig <rig> --fleet-stopped` undoes one rig's
import (`--from-rigs`) and keeps the city split. Each `--rig` must name a rig
this city configures with a store of its own, whose import marker and
manifest are beside the binding. It snapshots the binding and
the rigs, copies the rig's imported rows back into its store and proves them,
then removes them from the binding (with their closed gates, those the import
minted and those the runtime minted for them since, but not a gate a row the
binding keeps still waits on) and renames the rig's
import records, so the rig reads as awaiting import
again and its relic legs serve it. `--from-rigs` imports it again. The same
refusals apply, and `--abort-reverse` abandons it until the binding clear has
begun; a rig whose clear has begun is finished by running `--to-rigs` again. A snapshot taken before a `--to-rigs` no longer restores: its records
name the rig's import.

## Rolling back

**Before cutover, rollback is free** — nothing moved, so nothing is lost. How
you spell it still matters.

> **Danger: deleting the `[storage]` section is not a rollback.**
> A city with no `[storage]` short-circuits at the top of the startup gate: no
> plan is resolved, no binding is named, no marker is read, and no convergence
> check runs at all. On a city that never cut over, that is harmless. On one
> that did, the city starts cleanly against a work store that no longer holds
> its infrastructure beads, while everything the city has is in the binding,
> unread. Nothing says so.

Spell the rollback as a class map instead (on a city whose work store was
cleared, restore the work store first; see below):

```toml
[storage.classes]
work = "work"
graph = "work"
sessions = "work"
messaging = "work"
orders = "work"
nudges = "work"
```

Drop the `[storage.bindings.infra]` block in the same edit — a binding no class
selects is refused at startup rather than quietly ignored.

Because `[storage]` stays in the file, the section is still resolved and
validated on every boot: a half-finished revert that leaves one class pointing
at the binding is refused as an arrangement this build cannot serve rather than
routed halfway, and `gc storage status` still prints the class map you are
reading. Pointing the map back at `infra` then puts the convergence checks
— marker, manifest, and the stranded-write re-check — back in play in one edit.

**After cutover it is not**, short of `gc storage migrate --to-work` (above),
which copies the binding back first. The binding is the live infrastructure
store, and everything written since the marker exists only there. The gc refusal messages
make that decision for you rather than leaving it to judgment: the sentence
telling you to revert appears **only** when the binding has been read and
proven to hold nothing. If gc cannot see the binding — an unmounted volume, a
permission fault, a root it could not list — it says so and withholds the
instruction, because an absence nobody could look at is not evidence of
emptiness.

The check to run by hand is the marker: if
`<binding path>/infra.migrated` exists, the city has cut over, and a config
revert abandons whatever the binding holds. Once the work store has been
cleared, a revert also starts the city with no infrastructure state at all: the
pre-cutover rows are in `infra.retained-source.jsonl`, not in the work store.

The clear also leaves `.gc/storage-infra-cleared.json` in the city directory.
It holds two edits that would otherwise start a city with no infrastructure
state:

- a binding whose volume is not mounted: with the note present, a missing
  marker refuses the boot instead of creating an empty binding;
- a revert — `[storage.classes]` pointed back at `work`, or `[storage]`
  deleted: boot refuses. It names `gc storage migrate --to-work` first (put
  `[storage]` back, then reverse; see "Reversing the split"), which keeps
  every bead written since the cutover, and the restore below as the
  fallback.

Removing the note is your attestation that the work store holds the state you
want served, or that the binding's contents are deliberately abandoned.

### Restoring the work store from the backup

This puts the pre-cutover infrastructure rows back into a `bd` work store, for
a rollback after the clear. It restores the state **as of the cutover**: beads
written to the binding since then are not in the backup and are lost by the
rollback, and the fields the backup does not hold (see "What the backup holds,
and what it does not") are not restored.
That includes progress: a workflow step that was open at the cutover and
finished in the binding afterwards comes back open, and the restored city
dispatches it again. Check the binding (`gc bd show <id>` before the revert)
for any step whose work must not run twice.
Each row that was not closed comes back with the raw status `bd` held it in,
a parked one included: the transform takes it from the entry's
`source_status`, or `deferred` from its `indefinitely_deferred`. A backup an
earlier gc wrote records neither, and its rows come back with gc's folded
status, a parked one as `open`.
Edge payloads (a `waits_for` gate's `{"gate":"any-children"}`) are not carried
by `bd import`; a restored gate reads as the default, `all-children`. Verified
with `bd` 1.3.2-rc.1. The transform marks every ephemeral and no-history row
`"wisp_plane": true`, which puts it back in bd's `dolt_ignore`'d tables: bd
1.3.2, 1.3.4 and the 1.3.0 Enterprise build import a no-history row without the
marker into the committed `issues` table. Verified with the Enterprise build
`77612097cec0`.

The order matters, because `gc` refuses to serve a reverted city while the
notes stand — that refusal is what sent you here:

1. `gc stop`.
2. Point `[storage.classes]` back at `work` and drop the binding block.
3. Remove `.gc/storage-infra-cleared.json` and `.gc/storage-served-binding.json`.
   This is the attestation, and from here until step 5 the city must not be
   started: it would run with no infrastructure state.
4. Restore, from the city directory, with `B` set to the backup the boot
   refusal named:

```bash
B=<binding root>/infra.retained-source.jsonl

# The rows, with their outbound edges and parent links, each ephemeral and
# no-history row marked for bd's dolt_ignore'd tables, and each row that was
# not closed in the raw status bd held it in.
cat > /tmp/gc-restore.jq <<'JQ'
select(.bead)
| .bead as $b
| (.source_status // (if .indefinitely_deferred then "deferred" else null end)) as $raw
| ([(.deps // [])[] | {issue_id, depends_on_id, type}]
   + (if $b.parent then [{issue_id: $b.id, depends_on_id: $b.parent, type: "parent-child"}] else [] end)
   | unique_by([.depends_on_id, .type])) as $deps
| $b
| del(.parent, .from)
| .dependencies = $deps
| if $b.from then .metadata = (($b.metadata // {}) + {from: $b.from}) else . end
| if $b.ephemeral or $b.no_history then .wisp_plane = true else . end
| if $raw and $b.status != "closed" then .status = $raw else . end
JQ
jq -c -f /tmp/gc-restore.jq "$B" > /tmp/gc-restore.jsonl
gc bd import /tmp/gc-restore.jsonl

# The edges from work beads into the restored beads.
jq -r 'select(.bead) | .dependents[]? | "\(.issue_id) \(.depends_on_id) \(.type)"' "$B" |
  while read -r issue on kind; do gc bd dep add "$issue" "$on" --type "$kind"; done
```

5. `gc start`.

`gc bd import` needs the city's custom bead types, which a gc city's work store
already has (`gc bd config get types.custom`).

## If this city cut over before edge payloads were carried

A city that converged under an earlier build has a binding whose within-infra
dependency edges arrived **without their payloads**. The copy re-added every
edge with its endpoints and type intact and dropped the JSON sidecar. The fix
is in the copy; it does nothing for a city that already ran it.

The payload-carrying edges are the `waits_for` fanout gates between formula
step beads, and the payload records which gate the formula asked for —
`{"gate":"any-children"}`. A gate whose payload is gone reads as the default,
`all-children`. The consequence is one-directional: such a gate waits for
*every* child where the formula asked it to release on the first. It never
releases a gate early, and an `all-children` gate — the default, and the common
case — lands on the value it started with. Both endpoints are infrastructure
beads, so no cross-class edge is involved.

Nothing detects this state. The convergence re-check compares the beads the
proven-copy manifest names, and the manifest records ids, not edges.
`gc storage recover-stranded` writes only the edges the binding is *missing*;
a present-but-payloadless edge counts as one the binding already holds, so the
repair skips exactly the edges that are wrong. `gc storage preflight` returns
at the convergence step on a converged city and never reaches the edge-payload
check. Detection and a non-destructive repair are tracked as `ga-67pm3`.

**What is not lost.** The original payload of every pre-cutover edge is still
readable in the work store until it is cleared, and in
`infra.retained-source.jsonl` after that — the clear records every edge with
its payload. Every edge written to the binding after cutover went through the
normal writer and carries its payload. The damage is bounded to the edge set
the old copy carried.

### Re-converging, and what it costs

The only remedy this build offers is running the copy again, and the marker is
in the way: a marker whose database is present is a converged city, and the
migration re-proves convergence instead of re-copying. Removing the component
directory the database lives in — and leaving the marker where it is — is the
state the code calls stale. The marker's claim about the past still holds and
its claim about the present does not, so the migration reports `<marker>
claims convergence but <database> is gone; re-running the copy` and falls
through to the copy. The manifest is replaced by the same atomic rename that
writes it, so it needs no deletion.

```
gc storage status   # read the `database:` line; its parent directory is what
                    # the next step removes
gc stop
rm -rf <binding root>/graph
gc storage migrate --from-backup --fleet-stopped
gc start
gc storage status
```

`--from-backup` re-copies from `infra.retained-source.jsonl`. On a city whose
work store was never cleared (one migrated by gc 1.5.0 and not yet repaired),
use `--from-work` instead; the backup does not exist yet, and the re-copy ends
by clearing the work store. With the backup present, `--from-work` refuses:
the work store no longer holds the slice, and re-copying from it would rebuild
an empty binding.

> **Danger: this destroys every binding write made since cutover.**
> The re-copy reads the state as of the original cutover. Every infrastructure bead created since — and every edge
> among them — exists only in the directory being removed. Take a filesystem
> copy of the binding root first, and treat this as worth doing only where the
> gate kinds matter more than that history.

Leave the marker alone. The procedure does not need it gone — a marker with no
database is precisely the state that re-runs the copy — and it is the binding's
own record that this city has been in service, which the post-cutover refusals
key on.

If the re-copy stops part way (it exits 75 when `--time-budget` is spent, or
it fails, or it is killed), run the same command again, and leave
`infra.recopying` alone too: until the re-copy finishes, that record is what
keeps boot from serving the partly re-copied database, and a rerun of
`--from-backup` from refusing it as a binding that is not stale.

## What a later boot keeps checking

Convergence is not asserted once. Every boot re-checks that the work store
holds no infrastructure bead, and classifies any it finds against the recorded
proven-copy manifest.

- A bead the copy **never carried** is a write that landed in the work store
  after the equality proof. The city serves degraded: the boot names the ids
  in a `storage.binding.stranded` event and a warning, and the beads are
  intact in the work store. It never becomes silence. If the binding holds
  one of those ids for a DIFFERENT bead, the boot is refused instead, because
  the id would name two beads.
- A bead the copy delivered that the work store still holds — a city migrated
  by gc 1.5.0, or a clear that was interrupted — is a second row under an id
  the binding owns. It becomes a blocked boot that names the repair command.
- A check that could not run is reported as a failed check, not as a city that
  never converged, and the boot refuses rather than serving from a binding it
  could not verify.
- A controller boot also reads every page of the binding database with
  `PRAGMA quick_check` before it serves. The check is read-only and takes time
  in proportion to the database's size; the boot logs one line with the size,
  the verdict and how long it took. A database with damaged pages is refused
  as `binding-corrupt` (a `storage.binding.unconverged` event): the refusal
  names the database and what SQLite found, and lists the newest complete
  snapshots in `.gc/snapshots` and in the `binding-snapshot` order's
  `binding-archive`, each as the restore command that takes it, `--to`
  included (see "Restoring the binding"). `gc start` fails at once instead
  of waiting out `[daemon].start_ready_timeout`. `gc` commands and the
  periodic recheck do not run this probe.

`gc doctor`'s `storage-binding-integrity` check runs the same probe without
starting anything: it reads only the binding's files, the database read-only,
so it works on a stopped city and never starts the work store's proxy. Like
the boot, it probes only a converged binding. It passes naming the database,
size and duration, and reports damage as a blocking error with the same
snapshot list. A stale binding, whose marker is present but whose database is
gone or whose re-copy or restore has not finished, is a blocking error too,
naming the command that repairs it, because the boot refuses it.

The manifest also records which rules decided what counts as infrastructure
when the copy ran, and every later check classifies the work store by those
rules. A newer `gc` that counts more kinds of bead as infrastructure, such as
startup-health episodes, does not report the ones an earlier copy left in the
work store as stranded. They stay where that copy left them, and no check
names them.
