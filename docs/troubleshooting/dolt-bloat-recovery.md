---
title: Recover from Dolt Bloat
description: Recover a Gas City beads store whose Dolt noms directory has grown out of proportion.
---

## Overview

Gas City stores beads in a managed Dolt server. Dolt records every write as
immutable chunks under `.beads/dolt/<database>/.dolt/noms/`. Chunks are
only reclaimed by garbage collection. Dolt's auto-GC fires when ~125 MB of
new chunks have accumulated since the last GC, which means a database that
bloated once during an agent storm and then went quiet will not auto-GC on
its own — it sits at its peak size indefinitely.

In production cities, the `mol-dog-compactor` order handles compaction
automatically — see [Dolt Storage Maintenance](/runbooks/dolt-compact).

This runbook walks an operator through recovering such a database: stopping
writers, taking a safety backup, running a full GC that writes classic table
files, and verifying the result.

## Symptoms

1. `gc doctor` reports `dolt-noms-size` as **Warning** or **Error**.
2. `du -sh <cityPath>/.beads/dolt/<database>/.dolt/` returns more than
   20 GB.
3. `bd` writes feel slower than usual, or `bd ready` takes noticeable time.
4. Agents fail with Dolt connection or timeout errors, especially shortly
   after start.

## Preconditions

- **Stop all agents.** Run `gc stop` in the affected city so no session is
  writing to Dolt.
- **Ensure no external writers are connected.** If you have opened a
  `dolt sql` shell against the managed port, quit it.
- **Free disk space.** Dolt GC rewrites chunks into a new store before
  swapping; budget at least **2× the current `.dolt/` size** in free space
  on the same filesystem.
- **Final Dolt 2.6.0 or newer.** This matches the floor enforced by Gas
  City's managed Dolt tooling. Check with `dolt version`.
- **Always pass `--archive-level=0` to `dolt gc`.** Dolt 2.3.3 through 2.5.1
  default to a SimpleArchive that duplicates its zstd dictionaries once an
  archive holds more than 256 of them, and each duplicate pins about 137 KB of
  C memory for the whole GC, so a large store runs out of memory mid-GC. Level
  `0` writes classic table files. To check a store, run `dolt admin storage`
  in its directory: it prints a "Dictionary Count" per archive, and a count
  past 256 is the bad state.

## Recovery Procedure

```bash
# 1. Stop the supervisor (and with it, all agents and the managed Dolt server).
gc stop <cityPath>

# 2. Capture a safety backup before touching the store.
cd <cityPath>/.beads/dolt/<database>
cp -a .dolt .dolt.bak-$(date +%Y%m%d-%H%M%S)

# 3. Run a full GC with archives disabled. This is the step that actually
#    reclaims space. On a 120 GB store expect this to take tens of minutes.
dolt gc --full --archive-level=0

# 4. Restart the city and verify.
cd <cityPath>
gc start
gc doctor          # dolt-noms-size should now be OK
du -sh .beads/dolt/<database>/.dolt
```

If `gc doctor` reports a clean `dolt-noms-size` and agents come back up
cleanly, the recovery is complete. You may delete the `.dolt.bak-*`
directory at your leisure once you are confident in the new store.

## Reclaiming a database stranded below the compaction threshold

`gc dolt compact` skips any database with fewer commits than the threshold
(default 2000, `GC_DOLT_COMPACT_THRESHOLD_COMMITS`). A database can fall *below*
that threshold yet still carry orphaned chunks — most commonly after a prior
flatten squashed its history but the post-flatten full GC was deferred (a
concurrent writer raced the flatten), quarantined and later cleared, or
otherwise never completed. Scheduled compaction then skips the database forever
and the space is never reclaimed. The skip is visible in the compactor log as:

```
compact: db=<database> commits=<n> below_threshold=<t> oldgen_archives=present pending_gc=absent — skip ...
```

Use the operator-invoked reclaim path to recover such a database without waiting
for its commit count to climb back over the threshold:

```bash
# Reclaim one stranded database. Runs CALL DOLT_GC('--full', '--archive-level=0')
# with no flatten, bypassing the commit-count threshold.
gc dolt compact --gc-only --only-db <database>

# Preview first, mutating nothing.
gc dolt compact --gc-only --only-db <database> --dry-run
```

`--gc-only` refuses any database under an integrity-quarantine marker; resolve
the underlying reason (see **Compact Quarantine Reasons** below) before
reclaiming. Like the offline `dolt gc --archive-level=0` procedure above,
it writes classic table files. Unlike that procedure,
`--gc-only` runs against the live managed server and does not require stopping
the city, but it skips any database with a connected session (see the live-session
gate in `gc dolt compact --help`), so quiesce writers first; `--force` overrides
the skip.

### A full GC canceled at the read timeout

Running against the live managed server has one ceiling of its own. The
listener's `read_timeout_millis` bounds any statement that produces no rows for
that long, and `CALL DOLT_GC('--full', '--archive-level=0')` produces none until
it finishes, so a
reclaim that outruns the ceiling is killed by the server and reported as:

```
compact: db=<database> ... DOLT_GC failed rc=1 duration=21s
compact: db=<database> error on line 1 for query CALL DOLT_GC('--full', '--archive-level=0'): Error 1105 (HY000): Error in SaveHashes call: SaveHashes, error calling getManyCompressed: context canceled
compact: db=<database> the managed sql-server ended DOLT_GC after 15s at its listener.read_timeout_millis=15000 ceiling in <runtime>/packs/dolt/dolt-config.yaml — ...
```

The same kill can also read `connection was closed` or `row read wait bigger
than connection timeout`. Nothing is wrong with the store. The compactor blames
the ceiling only when the GC itself ran that long. A GC canceled sooner gets a
line saying the timeout did not end it; look in the server log for a stop or
restart instead. Without a readable server config the compactor cannot compare
the two, so it names the ceiling as the most likely cause. Only the full GC gets
this line; a failed bare `CALL DOLT_GC('--archive-level=0')` prints the server
error without it.

A failed post-flatten GC leaves a pending-GC marker that retries
`DOLT_GC('--full', '--archive-level=0')` on every later run. When the compactor
blamed the ceiling,
every retry hits the same ceiling until the ceiling moves; when it said the
timeout did not end the GC, the marker still retries, but moving
`read_timeout_millis` is not the remedy. `--gc-only` writes no marker, so rerun
it after raising the ceiling. Raise the value in `city.toml` past the longest GC
you have seen; the GC's run time in the compactor's line is the floor. The
default is `120000`; a city created by an older release can still carry
`15000`, the value in the example above, so `120000` is the right first value
for such a city. A city already at `120000` needs a larger number.

```toml
[dolt]
read_timeout_millis = 120000
```

then `gc dolt restart` and retry. Every connection shares this ceiling, and it
is also the server's only idle-connection reaper, so keep it under half of
`write_timeout_millis` (default `300000`). To go past `150000`, raise
`write_timeout_millis` with it, or raise it only for the reclaim and put it
back afterward. The compactor also caps each call at
`GC_DOLT_COMPACT_CALL_TIMEOUT_SECS` (default `1800`); a GC that outruns that
fails with `rc=124` and no server error. A reclaim that needs longer than the
live server can give it belongs offline: follow the **Recovery Procedure** above
with `dolt gc --full --archive-level=0` as step 3, which no listener timeout
bounds and which also rewrites `oldgen`.

The tell that you are looking at this and not a real disconnect is the server
log: the `client connection went away` line that precedes the failure carries
`i/o timeout`, not `EOF`, and lands exactly `read_timeout_millis` after the
connection opened.

## Compacting a city whose Dolt remote is uncredentialed

Before flattening (and again before pushing) the compactor runs
`CALL DOLT_FETCH('<remote>')` to reconcile against the remote. Against an
**uncredentialed git+https remote**, that call does not merely return an error —
it **crashes the managed Dolt sql-server process**. The shell tolerates a
non-zero return code ("proceeding from local source of truth") but cannot catch
a server-process death across the process boundary: the supervisor restarts the
server seconds later, but by then every remaining database's probe hits
`connection refused`, so one misconfigured remote takes down compaction for the
whole city.

If a city's remote is not (yet) credentialed, opt out of the fetch so
compaction runs entirely from the local source of truth. The post-compaction
remote push is deferred via a pending-push marker. Under the
`GC_DOLT_COMPACT_ALLOW_FEDERATED=1` opt-in, later runs retry it once the fetch
path is healthy (see the next section for what happens when it never does);
without the opt-in the marker is held for review (see
[Databases with remotes](#databases-with-remotes)):

```bash
# Skip the fetch for every database this run.
gc dolt compact --skip-fetch

# Equivalent environment opt-out (e.g. set in a wrapper or on the city).
GC_DOLT_COMPACT_SKIP_FETCH=1 gc dolt compact

# Skip the fetch only for specific, known-uncredentialed databases (CSV);
# credentialed databases in the same city still fetch and push normally.
GC_DOLT_COMPACT_SKIP_FETCH_DBS=<database>[,<database>...] gc dolt compact
```

Prefer the per-database `GC_DOLT_COMPACT_SKIP_FETCH_DBS` form over the global
opt-out when only some databases are uncredentialed — the global form disables
remote sync for every database, including ones whose push would otherwise
succeed. Do **not** set the global opt-out in the shared `mol-dog-compactor`
order for the same reason; set the per-database env on the affected city
instead.

## When a deferred remote push does not resume

A compaction push counts as done only after the compactor re-probes the
remote-tracking ref (`remotes/<remote>/<branch>`) and finds it on the local tip.
Dolt advances that ref only once the remote has accepted the push, so a
`DOLT_PUSH` that exits 0 without moving it — for example when the managed
sql-server's read timeout kills the proxied client mid-push — keeps the
pending-push marker, logs both hashes, and fails the run instead of reporting
`pushed`. `gc dolt sync` applies the same check to its own pushes.

Only runs with the `GC_DOLT_COMPACT_ALLOW_FEDERATED=1` opt-in retry a
pending-push marker; without it the shared-history guard holds the marker for
review (see [Databases with remotes](#databases-with-remotes)). Under the
opt-in, a pending-push marker is retried on every run until it is older than
`GC_DOLT_COMPACT_PENDING_PUSH_MAX_AGE_SECS` (default 48h). Past that age the
compactor grants exactly one more automatic retry, so a push that died once to
a transient failure still self-heals. If the marker survives that retry, every
later run fails with `manual review required` and the operator is alerted
(mail to `GC_DOLT_COMPACT_ALERT_TO`, default `mayor`, plus a
`dolt.compact.quarantine` event). The mail follows the shared marker
notification cadence: once on detection, then again only after
`GC_DOLT_COMPACT_RENOTIFY_BACKSTOP_SECS` (default 24h) elapses, recorded under
`compact-notify-state/compact-pending-push/<db>`. Whether the one
automatic retry has already been spent lives in a `<db>.retry-state` sidecar
next to the marker, because a failed retry rewrites the marker itself:

```text
<city>/.gc/runtime/packs/dolt/compact-pending-push/<db>              # the deferred push
<city>/.gc/runtime/packs/dolt/compact-pending-push/<db>.retry-state  # one-automatic-retry bookkeeping
```

To recover, first fix the remote (credentials, reachability, or the server
read timeout), then either:

- delete the `<db>.retry-state` sidecar — the next compaction run under the
  opt-in gets another automatic retry (and alerts again if that one fails
  too), or
- push by hand with `gc dolt sync --force --db <db>` (compaction rewrites
  history, so the push must be forced), verify the remote tip, and delete the
  marker together with its sidecar.

A pending-GC marker (`compact-pending-gc/<db>`) that also carries a remote push
follows the same gate and the same `.retry-state` sidecar convention.

## Compacting a database that must never reach a remote

Some databases are deliberately local — a privacy boundary, or a store whose
remote was configured by accident. Mark those `.no-sync` and compaction skips
its remote phase entirely: no fetch, no push, and no deferred push recorded.
The database still flattens and GCs, so it keeps the disk benefit:

```bash
# Exclude one database from all remote sync, compaction included.
touch <cityPath>/.beads/dolt/<database>/.no-sync
```

`gc dolt sync` and `gc dolt pull` honor the same marker, so one file covers
every remote path.

Choose `.no-sync` over `--skip-fetch` when a database must never reach a
remote. `--skip-fetch` defers the push and waits for the remote to become
usable later; `.no-sync` states that it never will.

## History protection

`gc dolt compact` protects two kinds of history: history that may be shared
with other clones through a Dolt remote, and history that existed before
compact first saw the database. Two rules enforce this.

The protection is by position in the history, not by author. Every commit
after the watermark is squashed, whoever wrote it, so a database that several
cities write to needs extra care. See
[Shared and non-local databases](#shared-and-non-local-databases).

### Databases with remotes

A database with **any** configured Dolt remote is never flattened by the
scheduled compactor. The remote can be a team remote you cloned from, bd's
`refs/dolt/data` sync remote, a federated city, or a DoltHub mirror.
Flattening rewrites history, so the result would have to be force-pushed over
every other clone. Instead, compact logs:

```
compact: db=<database> remote=<remote> remotes=<n> — history may be shared with other clones; skipping flatten and remote push ...
```

It then runs a bare `CALL DOLT_GC('--archive-level=0')`, which reclaims journal and working-set
garbage without touching history. `.no-sync`, `--skip-fetch`, and `--dry-run`
do not bypass this guard.

Markers left by runs from before this guard existed:

- **`compact-pending-gc/<database>`**: the local full GC still runs. Before
  it runs, the log records the marker's `compacted_from_head`, which is the
  HEAD from before the flatten. The deferred push is dropped, and the log
  warns that the remote still holds the full history. `gc dolt sync` then
  reports the database as diverged until you reconcile it. Either re-clone
  from the remote, or push the flattened history during an announced window
  (see below).
- **`compact-pending-push/<database>`**: when the marker's remote is still
  configured, the marker is held untouched, and
  nothing is force-pushed. (A marker whose remote was removed is reported as
  unsatisfiable instead; see below.) Compact reports it on stderr, emits a
  `dolt.compact.quarantine` event of type `compact-pending-push-held`, and
  mails the compactor alert recipient (`GC_DOLT_COMPACT_ALERT_TO`, default
  `mayor`). Reminders follow the same cadence as quarantine alerts. Reconcile
  it the same way as a pending-GC marker.

A `compact-pending-push` marker whose remote has since been removed can never
be retried, whether or not the database still has other remotes. Compact stops
treating it as a stale-marker or held alert and reports it once, as a `dolt.compact.quarantine` event of type
`compact-pending-push-unsatisfiable` plus one mail. The event repeats every
run; the mail does not. The marker is left untouched and the database stays
blocked. Restore the remote, or clear the marker after you reconcile the
database by hand.

> **Warning:** re-cloning from the remote discards every commit made to the
> local database since the flatten. Those writes exist only locally. Before
> you re-clone, take a copy of `.dolt`, and keep that copy
> outside the Dolt data directory: the managed server treats every directory
> under it as a database, so a stray damaged copy crash-loops the server.
> Then export the local changes with
> `dolt diff <flatten-commit> HEAD`, where `<flatten-commit>` is the latest
> `compaction: flatten history` commit, and re-apply them after the re-clone.
> The `compacted_from_head` commit itself is gone after the full GC.

A re-cloned database lacks bd's clone-local tables. `gc start` does not
migrate an existing database; it prints a `bd schema:` notice naming the
command to run. With the server running, run `gc bd migrate schema` (until you
do, `gc bd list` reports `table not found: leases`). bd refuses to migrate a
remote-backed database on its own; if it does, ask whoever owns the remote
which clone migrates. The
[journal corruption runbook](https://github.com/gastownhall/gascity/blob/main/examples/bd/dolt/docs/journal-corruption-recovery.md)
covers the full sequence.

To flatten a database that has a remote, first announce a compaction window to
every clone of that history. Then run:

```bash
GC_DOLT_COMPACT_ALLOW_FEDERATED=1 gc dolt compact --only-db <database>
```

With this opt-in, compact flattens the database and **force-pushes** the
rewritten branch, plus any `file://` backup remotes. Every other clone must
then re-clone or hard-reset to the remote. Do not set the opt-in on the
scheduled `mol-dog-compactor` order.

### The `gc-compact-base` watermark

The first time compact sees a database, it creates the Dolt tag
`gc-compact-base` in it. The tag lives inside the database, so it survives
runtime-state wipes and travels with `dolt backup`. Branch pushes do not carry
it. Where the tag goes:

- **Root commit**: when the commit after root is a
  `compaction: flatten history` commit, meaning compact already manages the
  database. Flattening continues to squash all history, as before.
- **Root commit**: when the operator created
  `<cityPath>/.beads/dolt/<database>/.compact-full-history` before compact
  first saw the database.
- **HEAD**: in every other case, such as `gc rig add --adopt` of an existing
  `.beads/`, a `bd bootstrap` or `dolt clone`, or a database that was never
  compacted before the upgrade. Everything up to that point is kept as it is.
  HEAD also wins over both root cases above when more than one parentless
  commit is reachable from HEAD (unrelated histories merged), because no
  single root can then be trusted.

A flatten soft-resets to the tag, not to root, so it squashes only the
commits after the tag. The threshold counts only those commits too; the log
shows them as `commits_since_base=`. An adopted database with 4,000 commits
therefore keeps all 4,000 and gains one flatten commit each time it grows past
the threshold.

Inspect the tag with:

```bash
gc dolt sql -q "USE <database>; SELECT * FROM dolt_tags"
```

If the history is rolled back or restored to a point before the tag, the tag
is no longer an ancestor of HEAD. Compact then refuses to flatten that
database and fails the run until you act:

```
compact: db=<database> REFUSING flatten: gc-compact-base=<hash> is not an ancestor of HEAD=<hash> ...
```

- Delete the tag. The next run sets it again by the first-sight rule: at HEAD
  (keeping the current history as it is), or at root if the commit after root
  is a flatten commit or `.compact-full-history` exists:

  ```bash
  gc dolt sql -q "USE <database>; CALL DOLT_TAG('-d', 'gc-compact-base')"
  ```

- To make the whole history compactable, run
  `touch <cityPath>/.beads/dolt/<database>/.compact-full-history` before
  deleting the tag. The next run then sets the tag at root. Do this only if no
  other city, clone, or client outside this city has ever written to the
  database, including before this city started using it.

A database adopted from **another** Gas City city whose compactor already
flattened it has a flatten commit right after root. Compact treats that
history as its own and squashes it on the next flatten. That history is
limited to what the source city's compactor would have squashed anyway. To
keep it, create the tag at HEAD before the first compact run:
`CALL DOLT_TAG('gc-compact-base', 'HEAD')`.

## Shared and non-local databases

What the compactor does to a database depends on how each city reaches that
database. A city's own Gas City–managed server is compacted however
`GC_DOLT_HOST` addresses it, a non-loopback name such as `host.docker.internal`
included. An external endpoint, meaning a Dolt server the city is configured
to reach but does not run, is compacted only when its host is loopback: empty,
`localhost`, `127.x.x.x`, `::1`, or `[::1]`, or the wildcard `0.0.0.0`, `::`,
or `[::]`. Compact skips an external endpoint on any other host before it
connects.

| How a city reaches the database | What its compactor does |
|---|---|
| Its own bd-owned proxied store (the default for new cities) | Nothing: `gc dolt compact` prints `dolt lifecycle is owned by bd for proxied scopes; nothing to do` |
| Its own Gas City–managed server, written only by this city | Flattens commits after the watermark, then runs a full GC |
| Its own managed server or a loopback external endpoint, and other cities write to the same database (shared host, SSH tunnel, port forward) | Flattens **every** city's commits after the watermark into one commit |
| An external endpoint on a non-loopback host (a remote or cloud-hosted Dolt server) | Nothing: no flatten, no GC, no watermark |
| Either flattening row above, when the database has any Dolt remote | Bare `CALL DOLT_GC('--archive-level=0')` only, unless `GC_DOLT_COMPACT_ALLOW_FEDERATED=1`. A `compact-pending-gc/<database>` marker left by an earlier run still gets its local full GC (see [Databases with remotes](#databases-with-remotes)) |

Both flattening rows wait for the commit-count threshold. A run flattens only
once at least `GC_DOLT_COMPACT_THRESHOLD_COMMITS` (default 2000) commits
follow the watermark; below that it logs `below_threshold` and does not
flatten (see [Reclaiming a database stranded below the compaction
threshold](#reclaiming-a-database-stranded-below-the-compaction-threshold)).

The compactor never filters by author: every commit after the watermark is
squashed, whoever wrote it. Authorship would not tell the cities apart anyway.
Gas City sets no per-city commit author on the databases the compactor
flattens, so bd commits as `beads` unless the writer's environment sets
`GIT_AUTHOR_NAME`, and the history does not reliably say which city wrote a
commit.

### A database several cities write to

If you don't want one city to squash the others' history, keep the shared
database out of the compactor in every city that would flatten it: the city
whose own managed server holds it, and every city that reaches it as a
loopback external endpoint.

The narrow fix lists the databases the compactor may touch and leaves the
shared one out. The city's other databases are still compacted:

```toml
# city.toml
[[orders.overrides]]
name = "mol-dog-compactor"
env = { GC_DOLT_COMPACT_ONLY_DBS = "<database>,<database>" }
```

The list is an allowlist. A database left off it is never compacted, so add
each new rig's database when you add the rig. `gc dolt compact --dry-run`
prints a `compact: db=<database> ...` line for every database it finds. The
override applies only to the scheduled order. A `gc dolt compact` you run by
hand does not see it, so pass `--only-db` there.

To stop compaction in a city altogether, disable the order. This stops the
flatten and the GC for every database in that city, not only the shared one:

```toml
# city.toml
[[orders.overrides]]
name = "mol-dog-compactor"
enabled = false
```

A city that reaches the database only as an external endpoint on a
non-loopback host needs no change; its compactor already skips it. This does
not cover the city whose own managed server holds the database, which compacts
it whatever host name the others use.

### A non-loopback endpoint grows without bound

For an external endpoint on a non-loopback host, `gc dolt compact` logs a
`compact: GC_DOLT_HOST=<host> is not a local ... — skip` line and exits 0
without connecting, so the order run reports success. `gc doctor`'s
`dolt-noms-size` check also skips external endpoints. Nothing warns you while
the history grows.

Every bd write is a Dolt commit, and garbage collection cannot reclaim history
that is still reachable. In a 2,002-commit replay of the `bd compact` squash,
recorded in [#7993](https://github.com/gastownhall/gascity/pull/7993), a full
GC left the database at 4,952 KB while the old history was still reachable,
and at 548 KB once that history was squashed. Turning on `[maintenance.dolt]`
does not shorten history either. Automatic compaction for shared and
cloud-hosted databases is tracked in
[#7896](https://github.com/gastownhall/gascity/issues/7896).

### Bound history on a shared or non-local database by hand

`bd compact` squashes commits older than a retention window into one commit
and keeps the recent ones. It rebuilds the branch from a snapshot of the log
and then hard-resets `main` to the result, with no protection against
concurrent writers. A write that lands while it runs is lost, so every writer
must be stopped first.

This needs bd 1.3.0 or newer; check with `gc bd version`. Older bd follows the
squash with a generational GC only, which reclaims little or no disk space.

1. Agree on a retention window (`<N>` days) with every city that writes to the
   database.
2. Run `gc stop` in every city that shares the database, and close any other
   `bd` or `dolt sql` client connected to it.
3. Work from the city whose own Dolt server holds the database, or from any of
   them if no city manages that server. Make sure the server is up before
   step 4. How depends on who runs it:

   - **That city's Gas City–managed server**: `gc stop` stopped it, and
     `gc bd` does not start it. Run `gc dolt restart` in that city;
     `gc dolt start` cannot find a stopped server's port. Do not run
     `gc start` before step 6: it also restarts the city's agents and orders.
   - **That city's bd-owned proxied store**: start nothing. bd starts the
     proxy and its Dolt server on the first `gc bd` command in step 4. Do not
     run `gc dolt start`, which only prints the proxied no-op line, or
     `bd dolt start`, which bd refuses in proxied mode.
   - **A server no city manages** (a shared host or a cloud-hosted Dolt
     server): `gc stop` did not stop it. If it is down, start it with whatever
     runs it. Do not run `gc dolt start`; it does not start that server.
4. Preview, delete the `gc-compact-base` tag if the database has one, then
   compact. Name the store explicitly so `gc bd` does not pick one from your
   working directory: `--rig <rig>` for a rig's store, or `--city <city-path>`
   for the city's own store.

   ```bash
   gc bd --rig <rig> compact --days <N> --dry-run
   gc bd --rig <rig> sql "SELECT tag_name FROM dolt_tags"
   gc bd --rig <rig> sql "CALL DOLT_TAG('-d', 'gc-compact-base')"  # only if listed
   gc bd --rig <rig> compact --days <N> --force
   ```

5. Check that the space came back. The `--force` run should print
   `Running full Dolt GC` and no `dolt gc after compact failed` warning. When
   bd measures the store, it also prints `Store: <before> → <after>`; the size
   should have dropped. If the GC failed, run it again:

   ```bash
   gc bd --rig <rig> sql "CALL DOLT_GC('--full', '--archive-level=0')"
   ```

   The server's read timeout can cancel this GC too (see
   [A full GC canceled at the read timeout](#a-full-gc-canceled-at-the-read-timeout)).
   If it does and you can reach the database's files, follow the
   [Recovery Procedure](#recovery-procedure) with
   `dolt gc --full --archive-level=0` as step 3.
6. Restart every city with `gc start`.

`bd compact` squashes everything older than the window, including history from
before the `gc-compact-base` watermark. A tag left on a squashed commit keeps
that commit and all history before it reachable, so the GC cannot reclaim it
(bd warns that a tag still anchors old history). A later `gc dolt compact` also
refuses to flatten the database, because the tag is no longer an ancestor of
`HEAD`. Once the tag is deleted, the next compactor run that sees the database
sets it again by the first-sight rule.

`bd compact` does not push. If the database has a Dolt remote, the remote keeps
the full history, the local branch has diverged from it, and each fetch brings
the old history back into the local store. Announce a compaction window to
every clone, force-push the rewritten branch, and have every other clone
re-clone or hard-reset.

## Expected Outcome

Reclaiming the orphan chunks that agent churn leaves behind typically takes a
120 GB pre-GC store down to somewhere between **5 GB and 20 GB** — depending on
how much of the pre-GC size was live data versus orphan chunks.

If GC finishes but the size barely moves, the chunks are nearly all live
(no garbage to collect). See **When to Escalate** below.

## Prevention

- **Keep Dolt at a final 2.6.0 or newer.** This matches Gas City's
  managed-Dolt floor; newer releases ship improved auto-GC heuristics.
- **Let the dolt pack's `mol-dog-compactor` order run continuously.**
  It ships embedded in the dolt pack and runs `gc dolt compact` every two
  hours. A database without remotes is flattened once the commits after its
  `gc-compact-base` watermark cross the threshold, and then gets
  `CALL DOLT_GC('--full', '--archive-level=0')`. A database with remotes gets a
  bare `CALL DOLT_GC('--archive-level=0')` and is never flattened (see **History protection** above).
  Under the `GC_DOLT_COMPACT_ALLOW_FEDERATED=1` opt-in, compaction fetches the
  remote, flattens, and force-pushes the rewritten branch. Dolt does not
  support an atomic `DOLT_PUSH('--force-with-lease', ...)`, so the script
  fetches again and compares the remote head immediately before its force
  push. That check catches known drift, but a remote write can still land in
  the short window between fetch and push. The order does nothing for a
  bd-owned proxied store or an external endpoint on a non-loopback host, and a
  database that several cities share needs care (see **Shared and non-local
  databases** above).
- **Mind `orders.max_timeout` if you set one.** The compactor order asks
  for a 24-hour timeout to accommodate serialized full-GC runs on large
  stores. A city-level `orders.max_timeout` below 24h will cap the
  compactor and may kill an in-progress GC; raise the cap or leave it
  unset if you want unattended recovery on big databases.
- **Run `gc doctor` regularly.** A daily cron or CI job is enough. The
  `dolt-noms-size` check gives early warning well before users notice.
- **Avoid long-lived `dolt sql` sessions from outside Gas City.** External
  clients hold open transactions that can block GC.

## Compact Quarantine Reasons

`gc dolt compact` writes exact reason strings into
`.gc/runtime/packs/dolt/compact-quarantine/<database>` when it detects
possible writer interference before full GC, or when a database it rewrote
stops being served. Operator dashboards and runbooks
should treat these strings as the current vocabulary:

| Reason | Meaning |
|--------|---------|
| `post-flatten HEAD probe failed` | The compactor could not read the database HEAD after flatten. |
| `post-flatten integrity check failed` | A post-flatten integrity check failed before recording a more specific reason. |
| `post-flatten row count decreased` | A table lost rows after flatten. |
| `post-flatten row count probe failed` | The post-flatten row-count query failed or returned a non-number. |
| `post-flatten table value hash probe failed` | A post-flatten table hash query failed or returned empty. |
| `post-flatten table value hash changed with row-count increase` | A table gained rows and its value hash changed. *(auto-clearable — see below)* |
| `post-flatten table value hash changed without row-count increase` | A table's value hash changed without a row-count gain. *(auto-clearable — see below)* |
| `post-flatten table list changed` | A table appeared or an invalid table name was observed after preflight. |
| `post-flatten table list probe failed` | The post-flatten `information_schema.tables` query failed. |
| `post-flatten value hash probe failed` | The database hash query failed after flatten. |
| `post-flatten value hash probe returned empty value` | The database hash query returned an empty value after flatten. |
| `post-flatten value hash changed with row-count increase` | The database hash changed after at least one stable-table row-count gain. *(auto-clearable — see below)* |
| `post-flatten value hash changed without row-count increase` | The database hash changed without a row-count gain. *(auto-clearable — see below)* |
| `live database unavailable after compaction` | After a flatten or GC, the database's data-dir entry was gone or the server no longer served it with a resolvable HEAD. *(never auto-cleared — see below)* |

Four of these reasons are known writer-race false positives and are
**auto-clearable**. On its next scheduled run, `gc dolt compact`'s flatten
path re-proves that the quarantined flatten preserved every row and every
table's schema. It checks the flatten window the marker recorded, from a base
commit P to `flatten_head`. The marker's `flatten_pre_reset_head` decides P:

| `flatten_pre_reset_head` | P |
|--------------------------|---|
| Empty, or equal to `flatten_preflight_head` | The preflight commit, read from `flatten_preflight_ref` when the marker names that branch |
| Different, and descends from `flatten_preflight_head` (a writer committed before the reset) | The pre-reset commit, read from `flatten_pre_reset_ref` when the marker names that branch |
| Different, and not proven to descend from it | None: no auto-clear |

The clear also needs all of these:

- `flatten_head` is still an ancestor of the current HEAD;
- `DOLT_DIFF_STAT(<P>, <flatten_head>)` is empty, or every table in it
  reports `rows_deleted=0` and `rows_modified=0`;
- `DOLT_SCHEMA_DIFF(<P>, <flatten_head>)` shows no table that existed at P
  dropped, renamed, or altered. A dropped index or constraint keeps every row,
  so only the schema diff shows it. A table created inside the window passes;
- when P is the pre-reset commit, `flatten_head` brings back no row and no
  table that writer deleted, proven as for a writer-race defer (below).

Commits made after `flatten_head` are later writer traffic, so updates there
no longer block the clear. On success compact removes the marker, emits the
usual alert and event, and continues through flatten and full GC in the same
cycle. Any failed check or probe keeps the marker, blocks GC, and the
`cannot auto-clear` line names the check that failed. It reports an ancestry
probe that failed, for example on a commit auto-GC collected, apart from one
that proved the commits unrelated. A marker written before compact recorded
`flatten_head` keeps the older proof:
`DOLT_DIFF_STAT(<flatten_preflight_head>, <current HEAD>)` must show only
content-preserved, verified tables. You do not need to clear these by hand —
check the compactor log first.

When flatten verify sees a concurrent writer (HEAD moved across the flatten
window), those table-hash reasons are not written. Compact defers full GC to
the next run instead. For same-count hash drift, alone or mixed with a table
that gained rows (a busy database that both updates and appends), compact
first proves the flatten window for every drifted table:
`DOLT_DIFF(<P>, <flatten_head>)` must show no removed or modified row and
`DOLT_SCHEMA_DIFF(<P>, <flatten_head>)` no schema change, with P chosen as in
the table above. A writer that committed an update before the reset is
therefore compared against its own values, not against the preflight
snapshot. When P is that pre-reset commit, compact also proves the flatten
kept every change that writer committed, for each table
`DOLT_DIFF_SUMMARY(<preflight commit>, <P>)` names, skipping a
`dolt_ignore`'d table a force-heal inlined:

- a table the writer changed gets the same row and schema proof from P,
  because one the flatten reverted to its preflight value shows no drift. The
  summary also names a table whose only change is its schema, such as an
  added index, which `DOLT_DIFF_STAT` omits;
- from P, a row the writer deleted and the flatten put back reads as a new
  row, so each table must count as many `rows_deleted` in
  `DOLT_DIFF_STAT(<preflight commit>, <flatten_head>)` as in
  `DOLT_DIFF_STAT(<preflight commit>, <P>)`;
- a table the writer dropped or renamed away must still be absent at
  `flatten_head`.

A failed proof, a failed table listing, or a pre-reset HEAD not proven to
descend from the preflight HEAD still quarantines, and the log names the
table or check that failed.
Same-count hash drift with a stable HEAD (no proven writer)
quarantines whatever the diff shows. Row-count gain with hash drift and no
same-count drift defers on the proven writer alone, without a diff, so only
the mixed case diffs its gained tables.

Quarantine markers also carry structured evidence. New markers include the
database name, the preflight/pre-reset/flatten/post-verify HEADs, the
`flatten_preflight_ref` evidence branch (`__gc_compact_preflight_<database>`),
the `flatten_pre_reset_ref` evidence branch
(`__gc_compact_prereset_<database>`) when a writer moved HEAD before the
reset, preflight and postflight database value hashes when available,
`integrity_table_drift` for table-level row/hash mismatches,
`database_value_hash_drift` for aggregate hash drift, and
`decision=preserve_marker_manual_review_required`.

Flatten rewrites history: the preflight commit is no longer on HEAD, and
managed auto-GC can collect it before anyone reviews the marker. Compact pins
that commit to `flatten_preflight_ref` **before** the reset and keeps the
branch if it quarantines. When a writer moved HEAD before the reset, the
pre-reset commit is orphaned the same way, so compact pins it to
`flatten_pre_reset_ref` right after the flatten. Each flatten first points
that branch at its own preflight commit, so a branch an earlier deferred run
left on its pre-reset commit stops holding that run's history. Use the
branches, not the raw hashes, for `DOLT_DIFF_STAT` / `DOLT_DIFF`. If the
marker names no branch for a commit and its recorded hash is not resolvable
(`target commit not found`), row preservation cannot be proven — **leave the
marker in place**. The race-class auto-clear proves preservation from the
same branches, and compact drops both branches itself once preservation is
proven (auto-clear, or the next flatten whose integrity check passes), so
full GC can reclaim the old history.

Alert-cadence bookkeeping is deliberately separate from that evidence. The
compactor stores `seen_count`, `notify_count`, and last-notified fields under
`.gc/runtime/packs/dolt/compact-notify-state/<marker-kind>/<database>`; repeated
checks must not rewrite the quarantine marker. The sidecar is operational
state, not integrity evidence. A changed reason or a replacement marker alerts
immediately, while an unchanged marker follows the bounded reminder cadence.

A `live database unavailable after compaction` marker means the rewrite may
have left the server without the database. It records `live_gate_steps` (the
rewrites that ran), `live_gate_failed_step`, `live_gate_failure`,
`live_gate_probe_failure` (the server's answer to the served-HEAD probe),
`live_gate_data_dir_entry` with its `_before` and `_after` states, and
`live_gate_pre_compaction_head`. Compact writes no new pending-GC marker for
that database (a pending-GC retry keeps the marker it retried) and ends the
run with exit 1 without touching another database; its last line lists the
selected databases it did not reach. To recover:

1. If `<data_dir>/<database>/.dolt` is gone, restore the database from the
   safety backup. If it is still on disk, restart the server
   (`gc dolt restart`) instead: a restore from backup discards every write
   since that backup.
2. Verify the HEAD resolves, with
   `gc dolt sql -q "USE <database>; SELECT HASHOF('HEAD')"`, and that bead
   data is healthy, with `gc bd list --rig <rig> --limit 1`. Compare the HEAD
   with `live_gate_pre_compaction_head` to tell whether the flatten landed.
3. Remove the quarantine marker, and any pending-GC or pending-push marker
   under `.gc/runtime/packs/dolt/` that predates the restore.
4. Preview the next run with
   `gc dolt compact --dry-run --only-db <database>` before letting scheduled
   compaction touch it again.

Safe marker-clear procedure:

1. Require a clean application worktree: `git status --short` should show no
   product/config/test changes you have not accounted for.
2. Confirm the Dolt server is reachable with `gc dolt status` and a live query
   such as `gc dolt sql --db <database> -q "SELECT COUNT(*) FROM issues"`.
3. Confirm bead queries are healthy for the affected store, for example
   `bd list --limit 1` in that rig or `gc bd list --rig <rig> --limit 1`.
4. Read the marker and retain it if the HEAD/hash/table evidence is incomplete
   or points at row loss. For table drift, diff the flatten window from P, as
   described above, to the marker's `flatten_head`. Read P from its branch,
   `flatten_pre_reset_ref` or `flatten_preflight_ref`. The raw
   `flatten_pre_reset_head` and `flatten_preflight_head` hashes stop resolving
   once auto-GC collects a commit no branch pins. List every changed row with
   `SELECT * FROM DOLT_DIFF('<P>', '<flatten_head>', '<table>') WHERE diff_type <> 'added'`
   and every schema change with
   `SELECT * FROM DOLT_SCHEMA_DIFF('<P>', '<flatten_head>')`. Only clear when
   every row and schema change they return matches a known writer's change
   and no unexpected table disappeared.
5. When the evidence proves no data loss, remove only that database's marker:
   `rm .gc/runtime/packs/dolt/compact-quarantine/<database>`.
6. Retry reclaim with `gc dolt compact --gc-only --only-db <database>`. If the
   marker returns or health checks fail, preserve the marker and escalate with
   the marker contents and command output.

`gc dolt compact --gc-only` and the bare-GC path refuse databases with
quarantine markers unconditionally. The scheduled `gc dolt compact` flatten
path also refuses, except for the four auto-clearable reasons above, which it
may clear on its own after proving content preservation. The refusal output
repeats the marker path, reason, key evidence fields, and the clear/retry
command so operators have the next action without opening this runbook first.

Separately, `gc dolt compact` skips `CALL DOLT_GC` on a database that has live
sessions connected, or whose session probe fails. The log names the database and
the next run retries; `--force` runs the GC anyway.

## When to Escalate

If a recovery GC reduces the store by less than ~10% and `gc doctor` still
flags `dolt-noms-size`:

1. All remaining chunks are probably live — the database legitimately
   contains this much history. Squashing Dolt history is not a supported
   self-service operation today; escalate instead.
2. File a `bd` issue with:
   - `dolt version` output
   - `du -sh` of the `.dolt/` directory
   - `dolt log --oneline | wc -l`
   - a sample of `dolt log --stat` from the busiest day

Attach the `gc doctor --verbose` output as well. Do not delete the
`.dolt.bak-*` directory while the issue is open.
