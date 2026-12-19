---
title: Upgrading an Existing City
description: Gas City 1.5.4 lets you keep Beads 1.3.x or migrate to 1.4.x when you’re ready.
---

<Warning>
Beads 1.4 changes the store format from schema v66 to v74. **The only way
back is a backup taken before Beads 1.4 or the new Dolt opens the store.**
Even `gc status` can open a store and change files without migrating it.
If 1.4 has already opened a store, switching the binary back to 1.3
alone may fail. Keep the original backup.
Restoring it loses later writes. Never use `bd` 1.3 or Gas City 1.5.1 or
earlier on a migrated store. An old `bd` can still write to it.
</Warning>

For a new city, use [Installation](/getting-started/installation).
For an existing city, **upgrade Gas City first**. With Homebrew, stop and
back up even before upgrading Gas City because dependencies can move too.

## Check what you are upgrading from

Unset `BD_ALLOW_MIGRATE` and `BD_ALLOW_REMOTE_MIGRATE` wherever Beads runs,
including services and agents. They can authorize a migration on first use.
Leave `BD_IGNORE_SCHEMA_SKEW` unset too.

Run these outside your stores if you already installed 1.4. Check any
`BD_BIN` or `PATH` override in `[workspace.env]` too. The city may use a
different `bd` from your shell.

```bash
gc version
bd version
dolt version
which -a bd
```

| Your goal | What to do |
|---|---|
| Already on Gas City 1.5.2 or 1.5.3 | Upgrade `gc` and nothing else, then run `gc start ~/my-city` to pick up the new binary. Each store keeps the Beads schema it has. With Homebrew, read the Homebrew row first: `brew upgrade gascity` can upgrade Beads and Dolt too. |
| Keep `bd` 1.3.x | Install only the [1.5.4 binary](/getting-started/installation#direct-download). Check `gc version` and `bd version`, then run `gc start ~/my-city` to pick up the new binary. Leave the stores alone. |
| Move from `bd` 1.3.x to 1.4.x | Install `gc` 1.5.4 first. Keep the old `bd` and Dolt for the backup below. |
| Upgrade with Homebrew | **Stop and back up first**, even before `brew upgrade gascity`. Homebrew can upgrade Beads and Dolt in the same operation. |
| Already installed `bd` 1.4.x | Stop the city and supervisor. Back up now and install `gc` 1.5.4 before migrating. A copy taken after 1.4 opened a store can help retry a failed migration, but cannot guarantee a return to 1.3. |
| Coming from `bd` 1.2.x or earlier | Start with the [Beads upgrade notes](https://github.com/gastownhall/beads/blob/v1.4.0/CHANGELOG.md). Gas City 1.5.4 requires at least `bd` 1.3.0. |
| City or rig attached to Beads Cloud with `bd connect` | Use a `bd` 1.4.x release (1.4.0 or newer, below 1.5.0): `bd` 1.3.x cannot open a `bd connect` folder. The project lives on the server, so there is no local store to back up or migrate, and the schema check skips it. |

If you split your stores with Gas City 1.5.0, check the
[1.5.1 upgrade notes](https://github.com/gastownhall/gascity/releases/tag/v1.5.1#upgrading-notes)
for the `retained-copies` repair before changing Beads. That repair is
separate from a schema migration.

To stay on 1.3 with Homebrew, run `brew pin beads` while `bd version` still
shows 1.3.x and `gc version` shows 1.5.4. If Homebrew requires you to unpin
to install Gas City, use the direct download instead. Keep 1.4 away from the
stores, including via `gc start --dry-run`.

**Check every client before scheduling the move.** Include other cities
sharing a rig, CI, agent shells, and other machines. The Kubernetes agent
images for Gas City 1.5.4 ship `bd` 1.3.2. Leave their stores on 1.3 until
every agent has a compatible image. A `beads-workspace` binding also requires
1.3 on this release. For limitations and recovery steps, see the
[1.5.2 release notes](https://github.com/gastownhall/gascity/releases/tag/v1.5.2);
1.5.3 and 1.5.4 keep those rules for Dolt stores.

## Stop the city and back it up

This example uses `~/my-city` and one rig at `~/hello-world`. Record every
rig path while the old tools still work. If Beads already upgraded, use
`.gc/site.toml` to find paths and skip `gc rig list`. Stop other writers, including
`bd serve`. Coordinate downtime first because `gc supervisor stop` stops
**every city it manages**.

```bash
cd ~/my-city
gc rig list
gc stop ~/my-city
gc supervisor stop --wait    # if the supervisor is running
```

For each direct-mode store, also stop its own Dolt server. For example,
run `(cd ~/hello-world && BEADS_DIR=~/hello-world/.beads bd dolt stop)`.
Check `pgrep -fl 'dolt sql-server'` and confirm none of the listed processes
serve these stores. Leave unrelated servers alone.

Copy the stopped city and every rig's `.beads` outside the live directories.
The city copy includes configuration, local store data and, on split cities,
the SQLite infrastructure store under `.gc/store`.

```bash
BACKUP="$HOME/gc-backup-$(date +%Y%m%d-%H%M%S)"
mkdir -m 700 "$BACKUP" &&
  cp -a ~/my-city "$BACKUP/city" &&
  cp -a ~/hello-world/.beads "$BACKUP/hello-world-beads"
# Repeat the last copy with a distinct name for every other rig.
```

**Verify the copies before continuing.** Compare the backup against your rig
list. Check for each database in the locations below. For the example,
`diff -qr ~/hello-world/.beads "$BACKUP/hello-world-beads"` should report
no differences.

| Store | Where to find the data |
|---|---|
| Default since Gas City 1.5.0 | Each city and rig has its own `.beads/dolt`. Embedded stores use `.beads/embeddeddolt`. |
| Older Gas City–managed server | The city's data directory also holds the rig databases that share it. |
| Custom location | Copy the actual data directory named by `dolt_data_dir` in `.beads/metadata.json` or `BEADS_DOLT_DATA_DIR`, including targets of symlinks. |
| Shared or external server | Have the server operator back up every database on the server. Local connection settings alone cannot restore the data. |

## Upgrade Gas City and Beads

<Warning>
For a gateway-owned schema, have its administrator migrate it. For a Dolt
remote, designate one clone to migrate and push. Other clones must pull
before installing 1.4. Follow the
[Beads 1.4 release notes](https://github.com/gastownhall/beads/releases/tag/v1.4.0)
for that sequence.
</Warning>

Upgrade every client together. For direct downloads, confirm `gc version`
reports 1.5.4, then install [Beads 1.4](https://github.com/gastownhall/beads/releases/tag/v1.4.0)
and [Dolt 2.6.0 or newer](https://github.com/dolthub/dolt/releases).

With Homebrew, run `brew unpin beads` if you pinned it. After verifying
the backup, upgrade Gas City and confirm the version before proceeding.

```bash
brew update
brew upgrade gascity
gc version                 # 1.5.4
```

Then upgrade the database tools and check both versions.

```bash
brew upgrade beads dolt
bd version                 # 1.4.x
dolt version               # 2.6.0 or newer
```

With either installation method, restart external servers on the new Dolt too.

## Migrate the Beads schema

Run `gc start ~/my-city` with Gas City 1.5.4. If a store needs migration,
**exit 1 is expected**. Look for rows like these, shortened here:

```text
city             /srv/my-city      schema v66 -> v74   …
rig hello-world  /srv/hello-world  schema v66 -> v74   …
```

1. Follow the printed stop and backup steps again. The check can start
   proxies. Keep the original backup and use a new directory for this copy.
2. Review the paths and binaries in the output. **Running a migration command
   is consent.** There is no second prompt. Agents should report the rows to
   the operator and wait for approval.
3. Run the command printed for **each listed database in one sitting**.
   A proxied store uses `bd migrate schema` with `BEADS_DIR` set. A managed
   server can require `gc bd --city … --rig … migrate schema`. Keep any
   path or binary overrides exactly as printed.
4. Confirm every listed store reached v74 before restarting. If a command
   fails, keep clients stopped and resolve the error before proceeding.

## Start the city and check it

```bash
cd ~/my-city
gc start ~/my-city
gc doctor
```

On 1.5.4, check `bd-version-range`, `beads-schema-migration` and
`beads-store`. Confirm that each store was checked. A stopped store can
report `not checked`. Gas City recomputes blocked flags on first start with
1.4. A supervisor that still has the city registered retries a pending
migration every 60 seconds. After an explicit stop, start the city yourself.

| If you see | What to do |
|---|---|
| `store needs bd >= 1.4` | Keep the old client away. Check the city's pinned binary and every agent's `PATH`. |
| `beads-native-standdown` | A running city switched to the Beads CLI after a version or schema change. Stop and verify all clients and stores before restarting. |
| `beads store on the bd CLI` with an OK result | Expected on 1.5.4 with Beads 1.4. |

To return to 1.3, stop everything while 1.4 is still installed, including
direct servers. Reinstall the previous tools, restore **all** stores from the
original cold backup, then start the city. Never point the older tools at
the upgraded files.

## Your city's storage stays as it was

Upgrading keeps the existing storage layout. Run `gc storage status` to
inspect it. Split storage is optional on Gas City 1.5.4, and new cities
start single-store. [Moving the infrastructure classes](/runbooks/split-storage-classes) is a separate
operation from upgrading the Beads schema.

## Optional: hand the city's Dolt process to Beads

New cities run a Dolt store that `bd` owns. If your city uses a Gas City–managed
Dolt server, upgrading leaves that server in place.
Moving it to the `bd`-owned topology is optional, is a separate step, and
**cannot be reversed**, so take a fresh backup first and finish the schema
migration above before you start. `gc beads city migrate-proxied` performs
the move; the
[migration runbook](https://github.com/gastownhall/gascity/blob/v1.5.4/engdocs/runbooks/beads-migrate-proxied.md)
covers the procedure, what it refuses, and how to verify it.
