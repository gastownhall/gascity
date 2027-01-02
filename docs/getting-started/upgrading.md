---
title: Upgrading an Existing City
description: Back up a city, upgrade Gas City and Beads, and run the one-time Beads schema migration when your city needs it.
---

A new `gc` binary is the easy part of an upgrade. The work ledger is the part
that matters: every bead your city and its rigs have recorded lives in Dolt
databases that the new `bd` may need to migrate. This page walks through an
upgrade of a running city, using a city at `~/my-city` with one rig,
`my-project`, at `~/my-project`.

The Homebrew `gascity` formula depends on `beads` but names no version, so
Homebrew does not keep the two in step for you. Upgrade `gc` first, then `bd`.

## Check what you are upgrading from

```bash
gc version
bd version
```

What you need to do to the Beads databases depends on the `bd` your city has
been running:

| `bd` it ran | Beads schema step |
|---|---|
| 1.5.0 or newer, or a 1.5.0 release candidate | None. |
| 1.3.0 to 1.4.x | `bd` 1.5 needs a one-time, one-way consented migration of each database: the city's and each rig's. Back up first. `gc start` and `gc doctor` print a `bd schema:` line with the command for each database. On a proxied-server scope, Gas City's default, stop the city first (`gc stop`); if the database has a Dolt remote, run `bd list` first and follow any stop it prints instead of forcing; then run `bd migrate schema --force`, and start the city. Coming from 1.3.x, `gc start` fails with `schema version mismatch` and names only the city's database: migrate every rig the same way before you start the city again. See the Beads [upgrade guide](https://github.com/gastownhall/beads/blob/main/docs/getting-started/upgrading.md#upgrading-to-15). |
| 1.2.2 or older | Run `migrate schema` once for the city and once for each rig (see [Migrate the Beads schema](#migrate-the-beads-schema)). With `bd` 1.5, that one run covers every step up to its schema. |

If you are not sure, carry on with the upgrade. When you start the city on the
new `gc` and `bd`, `gc start` prints a `bd schema:` line for each database that
still needs `bd migrate schema`, and the `bd-schema` check of `gc doctor`
repeats it. Coming from `bd` 1.3.x or older, `gc start` fails until you migrate.
A `gc` older than 1.6.0 has no `bd-schema` check.

## Stop the city and back it up

Note each rig's path, then stop the city:

```bash
gc rig list                 # rigs and their paths; their .beads go in the backup too
gc stop ~/my-city
ps -A -o pid=,args= | grep '[d]olt sql-server'   # wait until none names ~/my-city or a rig's path
```

`gc stop` stops the agents and then the city's Dolt servers. A city born on bd's
proxied server, a new city's default, runs one Dolt server per scope, from the
city's and each rig's `.beads/dolt`; a city created by an older release runs one
shared server. A copy of the Dolt data is only consistent once those servers
have exited, so wait until that listing shows none for the city or its rigs.
`gc stop` also unregisters the city from the supervisor, so name the city by its
directory, not its name, until `gc start ~/my-city` registers it again.

Back up the city directory and each rig's `.beads` directory:

```bash
tar -czf ~/my-city-backup.tgz -C ~ my-city
tar -czf ~/my-project-beads-backup.tgz -C ~/my-project .beads   # repeat for each rig
```

| What | Why it matters |
|---|---|
| `~/my-city/.beads/dolt` | The city's Dolt data. On a city created by an older release, which runs one shared Dolt server, it holds every rig's database too. On a city born on bd's proxied server, each rig keeps its own in `<rig>/.beads/dolt`, which the rig's `.beads` backup covers. |
| `~/my-city/.beads` | The city's Beads identity and connection settings. |
| `~/my-city/.gc/site.toml` | Where each rig lives on this machine. |
| `~/my-city/city.toml`, `pack.toml`, packs and lock files | Your city's configuration. |
| `~/my-project/.beads` | Each rig's Beads identity and connection settings. |

A rig that uses its own Dolt server or an external one keeps its data
elsewhere; back that up too. A large `.beads/backup/` directory holds bd's own
automatic backups and can be left out with `tar --exclude`.

To roll back, stop the city, put these directories back, and reinstall the
previous `gc` and `bd`.

## Upgrade Gas City and Beads

```bash
brew update
brew upgrade gascity
gc version                  # the latest release
brew unpin beads            # only if you pinned it
brew upgrade beads
bd version
```

With a direct download, install the latest `bd` from the
[Beads releases](https://github.com/gastownhall/beads/releases)
as well as the new `gc`. Upgrade every `bd` that reaches these databases,
including copies elsewhere on your `PATH` (`which -a bd`). An older `bd` cannot
open a migrated database.

Install `bd` 1.5.1 or newer, not 1.5.0. It fixes a race that can lock `bd` out
of a workspace that it opens under more than one `HOME`. `gc` 1.6.0 still builds
in beads 1.5.0, so see
[Root password on proxied-server workspaces](https://github.com/gastownhall/beads/blob/main/docs/getting-started/upgrading.md#root-password-on-proxied-server-workspaces)
for who is affected and the workaround.

If your city uses the `gastown` or `gascity` pack, re-pin it before you start
the city:

```bash
cd ~/my-city
gc doctor --fix             # exits 1 the first time, after re-pinning the packs
gc doctor --fix             # the pack checks now pass
```

Each `gc` release serves only the pack releases it pins. Until you re-pin,
`gc start` fails with `pinned at superseded canonical`.

Upgrade `gc` and `bd` before you migrate anything. Then start the city (see
[Start the city and check it](#start-the-city-and-check-it)): `gc start` prints a
`bd schema:` line naming the command for each database that still needs
`bd migrate schema`. Run each one the way the table under
[Check what you are upgrading from](#check-what-you-are-upgrading-from) says,
then start the city again.

Check for older copies of `gc` too. The orders the supervisor runs call the
first `gc` on the supervisor's `PATH`, which need not be the binary the
supervisor itself runs. When `gc start` installs the supervisor as a service,
it puts `~/.local/bin` and `~/bin` at the front of that `PATH`, ahead of your
shell's, so look in those two directories as well as at `which -a gc`. An
older `gc` found first, such as a `~/.local/bin/gc` symlink left by an earlier
install, runs this release's orders, and they fail with errors such as
`unknown flag: --check-budget` or, on a city that splits its storage, a
`gc bd` refusal. Point the symlink at the new `gc`, or remove it. The same goes
for `bd`: an older `bd` found first there makes `gc start` fail with
`bd (found v1.3.4; this gc supports bd >= 1.4.0 and < 1.6.0)`. `gc start`,
`gc restart` and `gc supervisor install` rewrite the service unit each time, so
editing its `PATH` does not last: a stale `gc` or `bd` in `~/.local/bin` or
`~/bin` keeps winning until you remove or upgrade it.

<Note>
A city on Beads Cloud can replace its token command with an API key in the
credentials file once it runs `gc` 1.6.0 or newer and every `bd` it runs is
1.5.0 or newer. See
[Authenticate a City to Beads Cloud](/guides/beads-cloud-credentials).
</Note>

## Migrate the Beads schema

This section is for a city that ran `bd` 1.2.2 or older. A city that ran `bd`
1.3.0 to 1.4.x skips it and follows its own row in the table under
[Check what you are upgrading from](#check-what-you-are-upgrading-from).

Beads 1.5 moves a v53 database straight to v75. Migrating is one-way: a
`bd` built for the older schema refuses a migrated database. A city's
databases live on the Dolt server Gas City manages, where any agent, order or
`bd` on the machine may still run an older `bd`, so `bd` migrates one only when
you ask by name. Until you do, `bd` refuses the database, reads included, with
`schema version mismatch: database is at v53, binary expects v75`.

Gas City does not run this migration for you; see
[Databases Gas City leaves to you](#databases-gas-city-leaves-to-you).

The city and each rig have their own database, so migrate each one. Start the
city's Dolt server without its agents, migrate, then start the city. On a city
that splits its storage, `gc bd` refuses `migrate`: run the command the
`bd schema:` line gives for each database instead.

```bash
cd ~/my-city
gc dolt restart                                # Dolt only; no agents yet
gc dolt status                                 # Dolt server: running (managed, …)
gc bd --city ~/my-city dolt commit             # the city's own database
gc bd --city ~/my-city migrate schema
gc bd --rig my-project dolt commit             # repeat both for each rig
gc bd --rig my-project migrate schema
```

`dolt commit` saves changes the older `bd` left uncommitted. Without it, the
migration can stop with
`pending schema migrations alter pre-existing dirty tables`. It also warns that
migrations are pending, which is expected here.

Use `gc dolt restart` here: `gc stop` removes the Dolt runtime state that
`gc dolt start` needs, so `gc dolt start` fails on a stopped city.

Each `migrate schema` prints a warning that it is applying the pending schema
migrations to a shared server database and that older `bd` clients will refuse
the database, then `✓ Schema already at v75`. The last line says "already" even on
the run that migrates, because `bd` applies the migrations as it opens the
database. Once every `bd` is upgraded, the warning needs no action.

<Note>
If `bd` refuses the migration because the database has a Dolt remote, the
remote's other clones must not migrate on their own. Run
`gc bd --rig my-project migrate schema --force` from one machine only, then
push the result with `gc bd --rig my-project dolt push` so the other clones
can pull it.

If you start the city before migrating, `gc start` fails with `bd`'s schema
version mismatch, but it leaves Dolt running and the city registered. Run the
`dolt commit` and `migrate schema` commands above, then `gc stop ~/my-city` and
`gc start ~/my-city`. Without the `gc stop`, `gc start` repeats the old error
until the supervisor's first retry after the migration: it retries a city
that waits for a migration about once a minute.
</Note>

## Databases Gas City leaves to you

Gas City runs `bd migrate schema` only on a database it is creating. Every
other database keeps its schema until you migrate it, whichever `bd` the city
pins: migrating changes the schema for every client of the database at once,
and a `bd` built for the older schema refuses it afterwards, so it is your
call when every client is ready. The one exception is a city that sets
`beads.allow_schema_behind_migrate = true`, which lets Gas City's own store
migrate a database that is behind when it opens it, but only within the beads
series `gc` links: it never migrates a database across a series, such as one
still at a Beads 1.4 schema (v74) under a `gc` that links Beads 1.5, and it
does nothing while the pinned `bd` is of an older series than that library.

You do not have to track which databases are left. `gc start`, `gc reload`
(without `--async`) and the `bd-schema` check of `gc doctor` name each database
whose schema differs from the one built into `gc`, with the command that
migrates it:

```text
gc start: warning: bd schema: rig "my-project" database "mp" on 127.0.0.1:3307 is at schema v53/11 (main/ignored migration lanes), behind v66/26, the schema of the beads library linked into gc (the pinned bd reports "bd version 1.3.4"). … an operator migrates it with a bd at that schema: run `cd /home/me/my-project && BEADS_DIR=/home/me/my-project/.beads bd migrate schema` (from a shell with no BEADS_DOLT_* variable set other than BEADS_DOLT_PASSWORD, and no BD_DOLT_SHARED_SERVER), once, from one workspace. …
```

The command is the pinned `bd` itself, run in the scope's directory with
`BEADS_DIR` set to it. Run it from a shell with no `BEADS_DOLT_*`
variable set other than `BEADS_DOLT_PASSWORD`, and no `BD_DOLT_SHARED_SERVER`,
or `bd` may reach another database. If the Dolt server needs a
password, export it as `BEADS_DOLT_PASSWORD` first: plain `bd` in a rig's
directory does not read the city's `.beads/.env`.

The steps depend on how the database is served, and follow the Beads upgrade
guide:

- **Server mode, no Dolt remote:** run `bd migrate schema` once, from one
  workspace. Leave the city running: `gc stop` would stop the Dolt server the
  command needs. If `gc start` failed before you migrated, the supervisor
  retries the city about once a minute and starts it at the first retry after
  the migration; until then, `gc start` repeats the old error. After the
  migration, to start the city at once, run `gc stop`, then `gc start`.
- **Server mode with a Dolt remote:** migrate from exactly one machine. Run
  `bd migrate schema` there first; a read such as `bd list` does not show
  the remote-migrate stops in server mode. If it prints an adopt, pull-first
  or forked-schema stop, follow that stop instead of forcing (an adopt stop
  means another clone already migrated the remote). If it refuses and names
  `--force` for the designated migrator, run `bd migrate schema --force`.
  Then publish with `bd dolt push`. Every other clone of that remote does not
  migrate: after the push, it takes the migrated database with
  `bd dolt pull`. A clone still on its older `bd` pulls with that `bd`, then
  upgrades; on the new `bd` the pull adopts the migrated database where the
  clone can fast-forward, and otherwise stops and says why.
- **Behind `bd`'s own proxy** (the default for a new city), where `bd`
  refuses a plain `bd migrate schema` because migrating changes the schema
  under every program connected to the proxy, Gas City's own included:
  1. Stop every client of the workspace (`gc stop`).
  2. If the database has a Dolt remote, run `bd list` first. If it prints a
     stop (adopt, pull first, or forked schema), follow it instead of forcing.
  3. In the workspace (with a Dolt remote, on one clone of that remote only),
     run `bd migrate schema --force`.
  4. Restart the clients (`gc start`).
  5. If the database has a Dolt remote, publish with `bd dolt push` from a
     workspace with direct access to the database: the proxied workspace
     refuses it. Every other clone of that remote does not migrate; it pulls
     the migrated database on the server host, which adopts it.
- **Owned by a team server:** the server's operator upgrades the database;
  the line names no client step.

A proxy from `bd` 1.4 or later serves only `bd`'s own handshake, so Gas City
cannot read a database behind it. `gc start`, `gc reload` and `gc doctor`
name such a database from what `bd` printed when Gas City's own readiness
check last opened it, even while the city is stopped: the warning of a read
through the pending migration, or `bd`'s refusal to open the database. A
migration does not change that record; the next readiness check does, so it
clears when `gc start` restarts the city after the migration. Gas City never
starts a proxy to check. Only when no readiness check by the current `bd` has
been recorded does `gc doctor` warn that the database was not checked, naming
the `bd list` command that shows the warning. The record belongs to the `bd`
binary that wrote it, so pin one `bd` for the city (for example with
`BD_BIN`) so the supervisor and your shell resolve the same one.

A database `bd` serves in server mode for its own scope
(`gc init --beads-transport direct`) is read at that server, with the
credentials `bd` itself would use for it. Gas City does not read
`BEADS_DOLT_PASSWORD` or `BEADS_DOLT_SERVER_USER` from your shell: put the
password in the scope's `.beads/.env`, or in the credentials file's
`[host:port]` section. `gc doctor` may start the server
while it checks the city; if the server still cannot be reached, or refuses
the read, `gc doctor` warns that the database was not checked and says why. A
server-mode `bd list` does not report a pending migration.

When `bd` refuses to open a database instead, the failure Gas City reports
keeps `bd`'s message and adds the same `bd schema:` line with the steps. When
`bd`'s message is a pull-first or forked-schema stop, follow that stop. When
it is an adopt stop (another clone already migrated and pushed the remote),
take that migration with `bd dolt pull`, which adopts it; `bd`'s suggested
`bd bootstrap` re-clone fails on a shared server.

### Migrate both lanes

Beads records a database's schema in two migration lanes, shown as
`main/ignored` (`v53/11` above). A migration is finished only when both lanes
reach the schema the line names. A `bd` whose migration moves only the main
lane can leave the example database at `v66/11`, which `gc` still reports as
behind and which a `bd` may refuse to open. Migrate with a `bd` you know moves
both lanes, then confirm it. The check reads both lanes and reports the
database as current only when both match:

```bash
gc doctor --check bd-schema
```

### Name the migrator you trust

The command a `bd schema:` line gives runs the city's pinned `bd`. If that is
not the binary you migrate with, set `migrate_command` under `[beads]`. Every
line and the `bd-schema` check then give your command, filled in for each
database. Gas City never runs it.

Pick a migrator whose schema is the one the city's pinned `bd` runs at, never
a newer one. A database migrated past the pinned `bd`'s schema is one that
`bd` refuses, so change the migrator only together with the pinned `bd`.

```toml
[beads]
# One shell line, rendered per database as a Go template.
migrate_command = "cd {{shq .ScopeDir}} && BEADS_DIR={{shq .BeadsDir}} BEADS_DOLT_SERVER_HOST={{shq .Host}} BEADS_DOLT_SERVER_PORT={{shq .Port}} BEADS_DOLT_SERVER_DATABASE={{shq .Database}} /opt/beads/migrator/bd migrate schema {{.Force}}"
```

| Field | Value |
|---|---|
| `{{.City}}` | the city directory |
| `{{.Rig}}` | the rig's name; empty for the city's own database |
| `{{.ScopeDir}}` | the directory of the city or rig the database belongs to |
| `{{.BeadsDir}}` | that directory's `.beads` |
| `{{.Database}}` | the database's name on its Dolt server |
| `{{.Host}}`, `{{.Port}}` | the Dolt server's TCP address; empty on a Unix socket |
| `{{.Socket}}` | the Dolt server's Unix socket; empty over TCP |
| `{{.Bd}}` | the `bd` the city pins for that scope, or `bd` if `gc` cannot resolve it |
| `{{.Force}}` | `--force` where `bd` takes only the forced `bd migrate schema --force` (behind `bd`'s proxy, or a database with a Dolt remote that `bd` refused without it); empty otherwise |

Values are raw; `shq` quotes one for a POSIX shell. On a server reached over
TCP, setting the address and database in the command keeps `bd` on the
database the line names; for a Unix socket, set `BEADS_DOLT_SERVER_SOCKET` from
`{{.Socket}}` instead. Run it from a shell with no other `BEADS_DOLT_*`
variable set except `BEADS_DOLT_PASSWORD`, as the line says; `bd` then reads a server password from its
credentials file. `gc`
refuses to load a config whose template does not parse or does not render a
single line for a sample city and rig database, and names
`beads.migrate_command`. If the template fails for a real database, the line
gives the default command and the reason. Remove the setting to go back to the
default command.

### When gc and bd disagree

`gc` compares each database with the Beads library it is built with, and the
`bd` you run can differ from that library. A `bd` newer than the library can
still refuse a database `gc` reports as current, and its own message names the
schema it needs. A `bd` older than the schema a line names has nothing to
apply: upgrade `bd` before you migrate.

A rig whose database the city's `bd` cannot open because of such a schema
difference does not stop the city: `gc start` and `gc reload` leave that rig
unserved, the city's log says so, and the other rigs are served until you
migrate it. The city's own database has no such fallback, so the city does
not start until it is migrated.

## Start the city and check it

```bash
gc start ~/my-city
gc doctor
```

`gc start` registers the city with the supervisor again. If the supervisor is
still running the old binary from the same path, `gc start` restarts it on the
new one. If the new `gc` is at a different path, `gc start` refuses with
"refusing to hand the city to a supervisor running a different gc
installation": run `gc supervisor install --force` with the new `gc`, then
`gc start` again. The supervisor keeps running across `gc stop`. On Linux, a
service written by a `gc` before 1.6.2 runs the binary's resolved path, so the
first Homebrew upgrade from such a `gc`, whose path names the version, needs
this step. From 1.6.2 the service runs Homebrew's `opt/gascity/bin/gc` link,
which each upgrade points at the new `gc`. The supervisor serves every city
registered on the machine, so the restart moves all of them to the new `gc`. If you
upgraded without stopping the city, sessions that kept running keep the
`GC_BIN` and `BD_BIN` they started with until they respawn. `gc doctor`
reports anything left to repair; `gc doctor --fix` applies the fixes it can
make safely, such as renaming an `[imports.gascity]` pack import to
`[imports.gc]`. A `✗ beads-store` or `✗ rig:<name>:beads` failure that
mentions a schema version mismatch means that scope still needs `migrate schema`.

<Note>
From `gc` 1.6.0, `gc dolt sync`, which the `dolt-remotes-patrol` order runs,
also syncs the scopes whose Dolt store `bd` owns. Earlier releases skipped
them, printing "nothing to do" and reporting success while their remotes went
stale. A database whose remote had already diverged now fails the order with
`diverged (N ahead / M behind) — manual reconcile`, on each run until it is
reconciled. The divergence predates the upgrade; only the report is new.
Decide which side to keep and reconcile it by hand: `gc dolt sync` never
pushes a diverged database without `--force`.
</Note>

On `bd` 1.5, the migration also repairs blocked flags, so skip this step. If you
stay on `bd` 1.4.x, repair them by hand. A Beads 1.3 schema migration can mark
beads as blocked when they are not, which hides them from `bd ready` and stops
Gas City dispatching them ([beads#7037](https://github.com/gastownhall/beads/issues/7037)).
Any database that has migrated to Beads 1.3, whether during this upgrade or
when it first ran `bd` 1.3.0, can carry the bad flags. The repair recomputes
them from the dependency graph and is safe to run on any database:

```bash
gc bd --city ~/my-city recompute-blocked
gc bd --rig my-project recompute-blocked       # repeat for each rig
```

Each run reports how many rows it corrected, or
`is_blocked already consistent — nothing to recompute.`

## Your city's storage stays as it was

New cities are created split: `gc init` writes a `[storage]` section that keeps
work in the work ledger and puts sessions, mail, workflow steps, order runs and
queued nudges in a local store under `.gc/store`. An upgrade never adds that
section to an existing city, so a city created before it keeps every bead in
its work ledger and runs as it did.

To move an existing city's infrastructure beads onto their own store, follow
[Move a City's Infrastructure Classes onto Their Own Store](/runbooks/split-storage-classes):
finish any schema migration above, rehearse with `gc storage split --dry-run`,
stop the city, run `gc storage split --fleet-stopped`, then start it again. For
what the split changes, see
[Understanding Sessions and Split Storage](/guides/understanding-sessions).

## Optional: hand the city's Dolt process to Beads

New cities run a Dolt store that `bd` owns. An
upgraded city keeps its Gas City–managed Dolt server and keeps working on it.
Moving it to the `bd`-owned topology is optional, is a separate step, and
**cannot be reversed**, so take a fresh backup first and finish the schema
migration above before you start. `gc beads city migrate-proxied` performs
the move; the
[migration runbook](https://github.com/gastownhall/gascity/blob/main/engdocs/runbooks/beads-migrate-proxied.md)
covers the procedure, what it refuses, and how to verify it.
