---
title: Troubleshooting
description: Common installation and setup issues and how to fix them.
---

| What happened | Start here |
|---|---|
| `gc init` says `no configured coding agents found` | [Install and sign in to a coding agent](/getting-started/installation#prerequisites) and put its command on `PATH`. |
| `gc` opens Git | [Remove the shell alias](#oh-my-zsh-git-plugin-hides-gc). |
| `gc start` reports a schema mismatch or `store needs bd >= 1.4` | [Check the upgrade steps](/getting-started/upgrading) before running another Beads command. |
| The city is starting but looks empty | [Check startup progress](#a-new-city-is-still-setting-up). |
| The Quickstart writers keep reporting `CLAIM_REJECTED` and `Issue ... not found` | [Check the roles pack](#the-writers-keep-reporting-issue-not-found). |
| `mol-do-work` stops with an error about `--notes` | [Check the workflow step](#a-workflow-step-refuses-notes). |
| The agents finished but the run is still open | [Check the final step](#finalize-workflow-is-stuck). |
| `gc start` ends with `FATAL:` | [Match the failure to its cause](/troubleshooting/gc-start-walkthrough). |

## The writers keep reporting Issue not found

In a split city, Gas City 1.5.2 can show both Quickstart writers as
`RUNNING` even though neither writes a file. The bundled Gas City pack
0.1.6 asks them to read their steps with `bd show`. That looks in Dolt,
but the steps live in SQLite.

From the sample city, check where the steps live and which pack you use.

```bash
cd ~/my-city && gc storage status
grep 3b3b89f2 city.toml pack.toml
```

Use the steps below **only for the disposable Quickstart city** if
`graph` points to `infra` and the old version appears in both files. The default
single-store setup on 1.5.2 can skip this fix.

Stop the city and update the Gas City pack and its roles together to
[0.1.7](https://github.com/gastownhall/gascity-packs/tree/5bf643ca55bd20f080994cc31414ee4596015a0c/gascity).
This downloads the new pack from GitHub. The command keeps a copy of
each original file with the suffix `.before-017`.

```bash
old=3b3b89f2011e06d84459aa7bea1552382f13930a
new=5bf643ca55bd20f080994cc31414ee4596015a0c
cd ~/my-city && gc stop ~/my-city &&
  sed -i.before-017 "s/$old/$new/g" city.toml pack.toml &&
  gc import upgrade && gc import check &&
  gc start ~/my-city
```

`gc import upgrade` updates `packs.lock`. Restarting alone leaves the old
instructions in place. Look for `Import state OK`. If you already launched
the team, reopen the original dashboard link. Otherwise,
[run the team](/getting-started/quickstart#4-run-the-team).

## A workflow step refuses notes

Gas City 1.5.2 can reject `--notes` with “has no representation in the
class store contract” when a city keeps workflow steps in SQLite and work
in Dolt. The sample script may already be committed while the
`mol-do-work` agent is still trying to close its work or drain step.

If the agent reports this error, ask it to retry its failed **step**
update without `--notes` and its value, keeping the outcome and status.
Leave notes on the original work bead. Let the agent finish the rest of
the formula, including `gc runtime drain-ack` after the drain step closes.
Don't mark the run successful by hand. [The fix on main](https://github.com/gastownhall/gascity/pull/8136)
removes the unsupported flag from both step updates.

## Finalize workflow is stuck

On Gas City 1.5.2, a [known issue with proxied Dolt stores](https://github.com/gastownhall/gascity/issues/7358)
can leave **Finalize workflow** waiting after all the agents finish.
Use the workflow ID from your dashboard link in place of `gcg-1025`.

```bash
cd ~/my-city
gc ready --json --metadata-field gc.root_bead_id=gcg-1025 \
  --metadata-field gc.kind=workflow-finalize | jq -r '.[].id'
```

If this prints exactly one ID, ask the orchestrator to process that step.
Replace `gcg-1029` with the **step ID** you just found.

```bash
gc convoy control gcg-1029
gc bd show gcg-1025 --json | jq -er '.[0].status'
```

On success you'll see `action=workflow-pass` and `closed`. If the query
returns no ID, check the dashboard for unfinished work or a run that
already closed. Don't close the workflow by hand.

## Startup is blocked by Dolt author identity

`gc init` and `gc start` stop with "startup is blocked by Dolt author identity"
when Dolt's author name or email is missing or empty. The fix copies your git
identity, so git needs one first: if `git config --global user.name` or
`git config --global user.email` prints nothing, set it with
`git config --global user.name "Your Name"` or
`git config --global user.email "you@example.com"`, using your own name and
email.

Then copy your git identity into Dolt wherever Dolt's name or email is missing
or empty, and run `gc start` in the city:

```bash
[ -n "$(dolt config --global --get user.name)" ]  || dolt config --global --add user.name  "$(git config --global user.name)"
[ -n "$(dolt config --global --get user.email)" ] || dolt config --global --add user.email "$(git config --global user.email)"
gc start
```

## A new city is still setting up

A new city takes a few minutes to finish setting up after `gc init`. Until it
does, these signals are normal and need no action:

- `gc init`'s output can end at `Adopting sessions...`.
- `gc status` can list agents as `unknown (partial status)` and print
  `bead cache unavailable` or `session snapshot timed out`.
- `gc doctor` can report the store as not running.
- A dashboard run page can say "run projection is warming"; refresh it after a
  minute.

If any of these persist after ten minutes, run `gc doctor`.

## Run the Built-in Doctor

`gc doctor` checks your city for structural, config, dependency, and runtime
issues. It is always the best first step:

```bash
gc doctor
gc doctor --verbose   # extra detail
gc doctor --fix       # attempt automatic repairs
```

## Add City-Local Doctor Checks

Use `[[doctor.check]]` in `city.toml` for a workspace-specific health check
that does not need to be packaged as a reusable pack doctor. Provide the bare
check name; `gc doctor` adds the `local:` prefix in output.

```toml
[doctor]

[[doctor.check]]
name = "gopath-symlink"
description = "Verify the GOPATH symlink used by local build scripts"
script = "scripts/check-gopath.sh"
fix = "scripts/fix-gopath.sh"
```

The `script` and optional `fix` paths are relative to the city root. Absolute
paths and paths that escape the city directory are rejected and reported as
named `StatusError` check results.

Local checks reuse the same script protocol as pack doctor checks:

| Exit code | Result |
|-----------|--------|
| 0 | OK |
| 1 | Warning |
| 2 or higher | Error |

The first stdout line becomes the check message. Additional stdout lines are
shown by `gc doctor --verbose`.

## "does not import required builtin pack(s)" Warning

Builtin packs compose only through explicit pinned `[imports]` in
`pack.toml` — nothing splices them into config composition implicitly.
`gc init` writes the imports (plus a matching `packs.lock`) for new cities:

```toml
[imports.core]
source = "https://github.com/gastownhall/gascity.git//internal/bootstrap/packs/core"
version = "sha:<pinned commit>"

[imports.bd]
source = "https://github.com/gastownhall/gascity.git//examples/bd"
version = "sha:<pinned commit>"
```

(The `bd` entry is written only for bd-provider cities, the default;
non-bd providers get only `core`.)

If a required import is missing — typically in a city created before the
imports became explicit — config load still self-heals the user-global pack
cache and prints a once-per-city warning:

```
warning: this city does not import required builtin pack(s) core; run "gc doctor --fix" to add the missing import(s)
```

Run the suggested fix:

```bash
gc doctor --fix
```

The `builtin-pack-imports` doctor check migrates the city to the imports
model: it strips legacy `workspace.includes` entries pointing at the retired
per-city `.gc/system/packs` tree, adds the missing pinned import(s) to
`pack.toml`, and refreshes `packs.lock` and the cache. Leftover
`.gc/system/packs` directories on disk are pruned automatically.

## `gascity-pack-binding` Doctor Warning

Cities created by gc v1.4.x import the public Gas City pack under the key
`gascity`:

```toml
[imports.gascity]
source = "https://github.com/gastownhall/gascity-packs/tree/main/gascity"
```

The import key namespaces the pack's commands and skills, and the pack
ecosystem is written against `gc`: the pack documents skill `gc.mayor`, and
role prompts in Gas City pack releases after 0.1.6 run `gc gc claim`. Under
`[imports.gascity]` that command is `gc gascity claim`, so role workers fail
their first claim once the pack is bumped past 0.1.6. Current `gc init` writes
`[imports.gc]`.

`gc doctor` reports this as a warning; the city keeps working at the pinned
0.1.6 pack. Run:

```bash
gc doctor --fix
```

The `gascity-pack-binding` check renames the key to `[imports.gc]` in
`pack.toml` (or in a city.toml root `[imports]` override), keeping the source,
version, and every other field. `packs.lock` is keyed by source, so no
reinstall is needed. The check identifies the pack by its source (any https,
http, or SSH spelling of `gastownhall/gascity-packs` with the `gascity` pack
directory), not by the key name, so a fork or a different pack bound as
`gascity` is left alone, and it never
touches rig imports or `[defaults.rig.imports]`.

The fix changes nothing and explains why when:

- `[imports.gc]` already imports a different pack. Rename one of the imports
  by hand.
- `[imports.gc]` already imports the Gas City pack with a different version or
  settings. Remove one of the two imports by hand. An exact duplicate (same
  source and version) is removed automatically.
- A string value in `pack.toml` or `city.toml` is shaped like a
  `gascity.`-qualified name, for example a patch targeting `gascity.<agent>`.
  The message names the file and key. Update the value to `gc.` and rerun, or
  rename the import by hand if the value is unrelated. Comments are ignored.

## "command not found" After Install

If `gc` is installed but your shell cannot find it, the binary is not on your
`PATH`.

**Homebrew** puts binaries in a directory that is usually already on your PATH.
Run `brew --prefix` to confirm, then check that `$(brew --prefix)/bin` appears
in your `PATH`.

**Direct download** requires you to move or symlink the binary into a
directory on your PATH:

```bash
install -m 755 gc ~/.local/bin/gc   # or /usr/local/bin/gc
```

Then verify:

```bash
which gc
gc version
```

If you use a non-standard shell (fish, nushell), check that shell's PATH
configuration rather than `~/.bashrc` or `~/.zshrc`.

## Oh My Zsh Git Plugin Hides `gc`

Oh My Zsh's `git` plugin defines `gc` as an alias for
`git commit --verbose`. When that alias is active, commands like `gc version`,
`gc init`, or `gc start` run git instead of the Gas City binary.

Temporary workaround:

```bash
command gc version
command gc init ~/my-city
```

`command` bypasses shell aliases for that invocation.

Persistent fix in `~/.zshrc`:

```bash
source "$ZSH/oh-my-zsh.sh"
unalias gc 2>/dev/null
```

The `unalias` line must come **after** Oh My Zsh loads. If it appears before
`source "$ZSH/oh-my-zsh.sh"`, the `git` plugin recreates the alias later.

Oh My Zsh also loads files in `$ZSH_CUSTOM` after built-in plugins, so this is
a good alternative:

```bash
mkdir -p ~/.oh-my-zsh/custom
printf '%s\n' 'unalias gc 2>/dev/null' > ~/.oh-my-zsh/custom/gascity.zsh
```

If you do not use Oh My Zsh git aliases, you can also remove `git` from the
`plugins=(...)` list.

## Missing Prerequisites

`gc init` and `gc start` check for required tools and report any that are
missing. You can also run `gc doctor` inside an existing city for a fuller
check.

### Always required

| Tool | macOS | Debian / Ubuntu |
|------|-------|-----------------|
| tmux | `brew install tmux` | `apt install tmux` |
| git | `brew install git` | `apt install git` |
| jq | `brew install jq` | `apt install jq` |
| pgrep | included | `apt install procps` |
| lsof | included | `apt install lsof` |

### Required for the default beads provider (`bd`)

Use the [version table](/getting-started/installation#prerequisites) to
match `bd` and Dolt to your Gas City build. The provider also needs `flock`
(`brew install flock` on macOS or `apt install util-linux` on Linux).

### Optional for GitHub gates

| Tool | macOS | Linux |
|------|-------|-------|
| gh | `brew install gh` | [cli.github.com](https://cli.github.com/) |

Gas City can run without `gh`. The core pack's maintenance orders skip
GitHub gate checks when the GitHub CLI is not installed.

If you do not want to install dolt, bd, and flock, switch to the file-based
store:

```bash
export GC_BEADS=file
```

Or add this to your `city.toml`:

```toml
[beads]
provider = "file"
```

The file provider is fine for trying Gas City locally. The `bd` provider adds
durable versioned storage and is recommended for real work.

## Dolt Version Too Old

Run `dolt version`. Beads 1.4 needs a final Dolt 2.6.0 or newer on both
the client and the server. Gas City 1.5.2 with Beads 1.3 still accepts
Dolt 2.1.0 or newer. [Stop and back up](/getting-started/upgrading#stop-the-city-and-back-it-up)
before upgrading Dolt. Restart any external server on the new version too.

## `bd` Version Too Old

Run `gc version` and `bd version`. Gas City 1.5.2 accepts Beads 1.3.x and
1.4.x. A build from `main` requires 1.4.x and can report this error:

```text
bd (found v1.3.4; this gc supports bd >= 1.4.0 and < 1.5.0)
```

- **Unexpected version?** Check `which -a bd`, `BD_BIN` and any `BD_BIN` or
  `PATH` in `[workspace.env]`. Run `gc doctor` in the city and look for
  `bd-version-range`. Prereleases count as their release, so `1.5.0-rc.1`
  is outside both ranges.
- **Upgrading from 1.3?** [Back up before installing 1.4](/getting-started/upgrading).
  Beads 1.4 refuses even `bd export` and `bd backup` on an unmigrated store.
- **Already migrated?** Install a supported `bd` 1.4.x everywhere that
  uses the store. An old client can damage a migrated database.

`GC_BD_VERSION_GUARD=warn` turns a version refusal into a warning. It
doesn't fix a schema mismatch or make an unsupported combination safe.

## `gc init` Created a Single-Store City

Gas City 1.5.2 defaults to a single store. Run `gc storage status` to
check your layout. On `main`, `gc init` defaults to split storage and
prints the reason on stderr if it creates a single store instead. The HTTP
city create follows the same rules on `main`.

| Notice names | Why | To get the split |
|---|---|---|
| Unrecognized bd command tree | A split city's `gc bd` runs only a bd whose command tree gc pins | Upgrade bd, put the real binary (not a shim or wrapper script) on `PATH`, then split with `gc storage migrate` |
| a session runtime that runs sessions on remote hosts | A split city's remote sessions refuse mail, nudges, sessions, orders and workflows until worker-site transport exists | Keep the city single-store for now |
| a bead prefix, derived from the city name, in the reserved namespace (`gas-city-ops` derives `gco`) | A split city's infrastructure store mints its ids under `gcg`, `gcm`, `gcs`, `gco`, `gcn` and `gcnq`, so the city's own beads cannot use one | Init the city under another name, or with a non-reserved prefix: `gc init --prefix gops ~/gas-city-ops` |

`gc init --from` applies the bd and session-runtime rules to a source that
carries the split, as the shipped examples do: the copy leaves the source's
`[storage]` out and prints the same notice. A copy can leave out only the
`[storage]` of the source's `city.toml`, so where those rules apply to a source
that declares part of it in an include fragment, as `examples/storage` does,
`gc init --from` refuses the copy instead and copies nothing. Run it where a
split city is served, or copy the source, remove `[storage]` and every
`[storage.*]` table from its `city.toml` and include fragments, and run
`gc init --from` on that copy. A reserved name is not judged here:
`gc init --from` refuses a copy that keeps the split under such a name (next
section).

`gc init --storage=single` creates a single-store city on purpose and prints
nothing. `--storage` is refused with `gc init --from`. To keep a copied city
single-store on purpose, make the copy without starting it, take the whole
`[storage]` section out of its `city.toml` and of any include fragment that
declares part of it (`[storage]` and every `[storage.*]` table under it), then
start it:

```bash
gc init --from examples/gastown --no-start ~/my-city
# delete [storage] and every [storage.*] table from ~/my-city/city.toml
cd ~/my-city && gc start
```

Without `--no-start`, `gc init --from` starts the city split. Once it has
served its infrastructure classes from `.gc/store`, a city with the section
taken out refuses to start until you remove `.gc/storage-served-binding.json`,
which abandons everything that store holds; read
[Rolling back](/runbooks/split-storage-classes#rolling-back) first. To split a
single-store city later, see
[Move a City's Infrastructure Classes onto Their Own Store](/runbooks/split-storage-classes).

## `gc init` or `gc rig add` Refuses a Reserved Bead Prefix

A split city reserves the bead prefixes `gcg`, `gcm`, `gcs`, `gco`, `gcn` and
`gcnq` for its infrastructure store, so a split city whose work beads would
use one is refused before anything is written. A prefix derives from a name's
initials: the city name `gas-city-ops` derives `gco`, and a rig directory
named `graphql-code-generator` derives `gcg`.

A plain `gc init` whose city name derives a reserved prefix starts the city
single-store instead (previous section). These are refused:

| Command | Fix |
|---|---|
| `gc init --prefix gcm ~/bright-lights`, a reserved prefix you pass | Pass a non-reserved prefix: `gc init --prefix bl ~/bright-lights` |
| `gc init --storage=split ~/gas-city-ops` | Pass a non-reserved prefix: `gc init --storage=split --prefix gops ~/gas-city-ops` |
| `gc init --file` of a split config, or `gc init --from` of a split source whose copy keeps the split, into a name that derives a reserved prefix | `--prefix` is refused with both; give the city another name: `gc init --from examples/gastown --name city-ops ~/gas-city-ops` |
| `gc rig add` on a split city, for a rig whose prefix is reserved | Give the rig a prefix of its own: `gc rig add --prefix gqlgen ~/src/graphql-code-generator`, or the `prefix` field of an HTTP rig create |

## `gc bd` Refuses a Command on a Split City

On a split city, `gc bd` forwards only the commands and flags it has vetted,
and only to a bd whose command tree matches a pinned inventory. A refusal
names the command and the `gc` alternative; nothing is written. `gc bd ready`
is refused on purpose: use `gc ready`, which also reads the infrastructure
store. `gc doctor`'s `bd-command-inventory` check shows why a bd binary does
not match. The full list is in
[gc bd on split cities](/runbooks/split-storage-classes#gc-bd-on-split-cities).

## Native Store Falls Back Because Hooks Are Installed

Native `bd` store selection intentionally falls back to the subprocess-backed
store when executable `.beads/hooks/on_create`, `.beads/hooks/on_update`, or
`.beads/hooks/on_close` scripts are present. Those hooks historically emitted
bead events for external `bd` writes; the native in-process store does not run
shell hooks.

For orchestrator-managed Gas City deployments, confirm that the orchestrator is
wrapping stores with `CachingStore` and emitting `bead.created`,
`bead.updated`, `bead.closed`, and `bead.deleted` events to the event bus. After
that migration is verified, remove the executable hook scripts from the city or
rig `.beads/hooks/` directory to allow native store adoption. Keep
`GC_BEADS_FORCE_FALLBACK=1` set when a deployment still depends on those hook
scripts directly.

## Native Store Falls Back Because Dolt Is in Embedded Mode

**Symptom:** `gc status` or `gc session list` is slower than expected, or
`gc doctor` reports `native_store_unavailable gate=dolt_mode_safe`.

Gas City's native in-process beads store requires that `bd context` reports
`dolt_mode=server`. When `bd` is configured with an embedded Dolt instance (the
default for a freshly installed `bd`), the `dolt_mode_safe` gate fails and Gas
City falls back to invoking the `bd` CLI as a subprocess for every store
operation. Each subprocess call adds tens to hundreds of milliseconds of
overhead, which accumulates noticeably during `gc status` and `gc session list`.

**Remedy:** Run `bd` against a Dolt SQL server so that `bd context` reports
`dolt_mode=server`:

```bash
# Start a local Dolt SQL server (one-time setup)
dolt sql-server --port 28231

# Confirm bd resolves server mode
bd context --json | grep dolt_mode
# expected: "dolt_mode": "server"
```

Once `bd context` reports `dolt_mode=server`, `gc doctor` will clear the
`dolt_mode_safe` gate and Gas City will use the native store automatically
on the next start.

<Note>
The `gascity_native_beads` build tag visible in some source files is a
test-only mechanism — it requires `GC_NATIVE_DOLTLITE_BEADS=true` and is
not a supported operator path. Use Dolt server mode instead.
</Note>

## `dolt_mode_safe` Preflight Gate Fails

The native in-process store is unavailable after `gc start`, and the supervisor
log shows:

```
native_store_unavailable gate=dolt_mode_safe reason="dolt_mode=embedded; native store requires Dolt server mode (bd context must report dolt_mode=server) — falling back to per-call bd. See troubleshooting."
```

`gc status --json | jq .beads` reports `"preflight_gate":"dolt_mode_safe"` with
`"native_store_eligible":false`.

The `dolt_mode_safe` gate keys off the `dolt_mode` value that `bd context`
reports; a value of `embedded` fails the gate. The gate reads this from
`bd context`, not from `.beads/config.yaml`, so hand-editing the config file is
not the supported repair. Confirm what `bd` currently reports:

```bash
bd context --json | jq .dolt_mode   # should print "server"
```

**Remedy:** This is the same native-store fallback covered under
[Native Store Falls Back Because Dolt Is in Embedded Mode](#native-store-falls-back-because-dolt-is-in-embedded-mode).
Follow that section to run `bd` against a Dolt SQL server so `bd context`
reports `dolt_mode=server`, then apply and re-check:

```bash
gc restart
```

Do not bypass or disable the `dolt_mode_safe` check — it guards the store-mode
contract that keeps `bd` and gc in agreement.

## flock Not Found (macOS)

macOS does not ship `flock`. Install it via Homebrew:

```bash
brew install flock
```

Alternatively, switch to the file-based beads provider (see above) to skip
the flock requirement entirely.

## Cursor MCP Tools Still Prompt or Appear Unavailable

The built-in `cursor` provider starts `cursor-agent` with `-f --trust` so an
unattended worker does not stop at Cursor's workspace-trust dialog. Use it only
for workspaces whose contents you trust. The flag does not approve MCP servers;
Cursor's MCP approval prompt remains enabled by default.

For unattended Cursor pool workers, opt in only after confirming that every
workspace and user/global MCP server visible to Cursor is trusted. The
`--approve-mcps` flag approves every visible server, including servers projected
from Gas City's catalog into `.cursor/mcp.json` and servers from
`~/.cursor/mcp.json`.

```toml
[providers.cursor.option_defaults]
mcp_approval = "approve"
```

If you override Cursor `args` directly, the override replaces the built-in
args. Include `-f --trust` yourself and add `--approve-mcps` only for the same
explicit MCP trust decision. Agent-level `args` overrides behave the same way.

Existing Cursor sessions keep the command fingerprint they were created with.
The supervisor reconciler restarts sessions automatically after the fingerprint
changes. Drain the pool first when you need a controlled handoff rather than
waiting for the next automatic restart.

## `gc version` Prints Unexpected Output

If `gc version` prints git progress lines (`Enumerating objects...`) instead
of a clean version string, upgrade to Gas City v0.13.4 or later. This was a
bug where remote pack fetches wrote git sideband output to the terminal,
fixed in [PR #141](https://github.com/gastownhall/gascity/pull/141).

## Provider Credentials Dropped When the Supervisor Starts

Symptom: agents authenticate fine when you launch a city from your normal
interactive shell, but fail to authenticate (or silently fall back to a
different provider) when the city is started by the supervisor at login or
after a reboot.

Cause: the supervisor service file (launchd plist / systemd unit) captures
provider credentials by snapshotting the environment of the shell that ran
`gc start` (or `gc supervisor install`). A credential that is only present
in an interactive shell — for example sourced from an rc file that the login
service manager never reads — is not in that snapshot, so it never reaches
the supervised process.

Fix: put the durable credentials in a machine-local secrets file at
`${GC_HOME}/secrets.env` (defaults to `~/.gc/secrets.env`). On every service
file regeneration, `gc` merges this file into the supervisor environment, so
the value survives a reboot regardless of which shell ran `gc start`.

```bash
# ~/.gc/secrets.env  (chmod 600)
ANTHROPIC_API_KEY=sk-ant-...
OPENAI_API_KEY=sk-...
```

The file uses dotenv syntax: `KEY=VALUE` per line, `#` comments, blank lines,
an optional `export ` prefix, and optional surrounding quotes. Only keys that
are already eligible for the supervisor environment are merged — provider
credentials (recognized by their standard prefixes such as `ANTHROPIC_`,
`OPENAI_`, `GEMINI_`) plus any keys you opt in via `GC_SUPERVISOR_ENV`; any
other key in the file is ignored. A value exported in the calling shell still
takes precedence over the file, and `GC_SUPERVISOR_OMIT_PROVIDER_CREDS=1`
suppresses provider credentials from both sources.

Apply the change by regenerating the service file:

```bash
gc service restart     # restarts the launchd/systemd service
```

## A Custom Environment Variable Doesn't Reach Agent Sessions

Symptom: a non-`GC_`-prefixed variable you've exported and confirmed is set
(e.g. in your shell, `~/.bash_env`, or a systemd/launchd unit) never shows up
inside a spawned agent session's environment, even though `gc supervisor
run` itself can see it.

Cause: `passthroughEnv` only forwards a variable into a session if it is
either `GC_`-prefixed, part of the small fixed provider/locale/XDG set, or
named in `GC_SUPERVISOR_ENV` — the same opt-in `gc supervisor install` uses to
widen the persisted service-file env (see above). Everything else is dropped
silently, by design: an unbounded sweep of the calling environment would leak
whatever secrets happen to be sitting in the supervisor's process, into every
agent session.

Fix: name the variable in `GC_SUPERVISOR_ENV` in the environment the
supervisor daemon itself runs with, then restart it so the daemon process
picks up both the opt-in list and the variable's value:

```bash
export GC_SUPERVISOR_ENV=GC_SUPERVISOR_ENV,MY_CUSTOM_VAR   # the list names itself so it survives restarts; comma or space separated
export MY_CUSTOM_VAR=/path/to/thing
gc supervisor install   # regenerates the service file with both persisted
gc supervisor stop && gc supervisor start   # restart the supervisor so it inherits them
```

Sessions that are already running keep their old environment; restart them to
receive a newly forwarded variable.

`GC_SUPERVISOR_ENV` itself needs to be present in the supervisor daemon's own
environment for this to survive a later restart — it is not automatically
persisted into the generated service file the way `PATH`/`GC_HOME` are. If
you rely on a managed service file, either list `GC_SUPERVISOR_ENV` among its
own opted-in names (`GC_SUPERVISOR_ENV=GC_SUPERVISOR_ENV,MY_CUSTOM_VAR`) or
set it directly in the unit's `Environment=` lines.

For a value that's the same on every city, `[workspace.env]` in `city.toml` is
usually simpler than an opt-in — it doesn't depend on the supervisor's own
process environment at all:

```toml
[workspace.env]
MY_CUSTOM_VAR = "/path/to/thing"
# To use the supervisor's value instead, replace the line above with
# MY_CUSTOM_VAR = "$MY_CUSTOM_VAR"
```

## Store Initialization Fails on an Init Lock or a Migration That Never Settles

Symptom: initializing a store with the built-in `bd` provider stops with one
of these errors:

```text
could not open init lock for database '<db>' (<lock file>): <error>; set GC_DOLT_INIT_LOCK_DIR to a directory this user can write to.
```

```text
could not acquire init lock for database '<db>' (<lock file>) within <N>s; a concurrent initializer may be stuck. inspect the store with 'bd dolt status' before retrying, or raise GC_DOLT_INIT_LOCK_TIMEOUT_MS.
```

```text
database '<db>' has a schema_migrations cursor in progress but it never settled; refusing to force-reinitialize (data-safety).
```

Cause: initializers of one database coordinate through a per-database lock
file. A schema migration holds it shared, so migrations can overlap. A
destructive step (resetting an interrupted bootstrap or forcing a reinit) holds
it exclusive, so a reset never lands on another initializer's migration in
flight. Three settings govern that, and each error points at one:

| Variable | Default | What it controls |
|---|---|---|
| `GC_DOLT_INIT_LOCK_DIR` | `/tmp/gc-beads-bd-init-locks-<uid>` | The directory holding the lock files. The default is one directory per OS user. It does not depend on the city path or on `TMPDIR`, so every initializer of a database finds the same file. |
| `GC_DOLT_INIT_LOCK_TIMEOUT_MS` | `60000` | How long init waits for a lock another initializer holds before it gives up with an error. |
| `GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS` | `120000` | The longest init waits between observed advances of a mid-migration database's `schema_migrations` cursor. |

- The first error means this OS user cannot create the lock directory or file,
  for example because another user or a `sudo` run created it.
- The second means another initializer has held the lock past the wait budget.
- The third means the database was left partway through a migration. The wait
  is progress-based: every observed advance of the cursor resets the cap, so a
  migration that keeps advancing is waited out in full. A migration that stops
  advancing is given up on sooner, after 8 consecutive reads that show no
  advance. A read that fails counts as one of those. With the default backoff
  that takes a few seconds. The cap bounds the wait only when the reads
  themselves are slow enough to reach it first.

Fix: inspect the store before changing anything. From the affected city or rig
directory:

```bash
bd dolt status
```

If a concurrent initializer is still working, let it finish and rerun the
command. Then, by error:

- **Could not open the lock:** make the directory named in the error writable by
  the user running init, or set `GC_DOLT_INIT_LOCK_DIR` to a directory that user
  can write to. Initializers of one database that run as different OS users
  share a lock only when every one of them names the same directory they can
  all write to. Initializers that see different `/tmp` directories, such as a
  service with a private `/tmp`, share no lock at all.
- **Could not acquire the lock:** raise `GC_DOLT_INIT_LOCK_TIMEOUT_MS` only when
  `bd dolt status` shows the other initializer is making progress.
- **Cursor never settled:** raising `GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS` does not
  help a migration that has stopped advancing. Inspect the stalled migration
  with `bd dolt status`.

Do not delete lock files, and do not point initializers of one database at
different lock directories: either one removes the exclusion the lock provides.

These settings apply to the built-in `bd` provider's init only. Set them in the
environment of the process that runs init:

```bash
export GC_DOLT_INIT_LOCK_TIMEOUT_MS=120000
```

then rerun the command that failed. When the supervisor runs init, the variable
has to be in the supervisor's own environment: see
[A Custom Environment Variable Doesn't Reach Agent Sessions](#a-custom-environment-variable-doesn’t-reach-agent-sessions)
for setting it there and keeping it across a restart with `GC_SUPERVISOR_ENV`
and `gc supervisor install`.

## Supervisor Log Written Twice (journald + supervisor.log)

`gc supervisor run` tees its output into `${GC_HOME}/supervisor.log`
(defaults to `~/.gc/supervisor.log`) so `gc supervisor logs` works no matter
how the supervisor was started. Under a hand-managed systemd unit with
`StandardOutput=journal`, that tee becomes a second copy of every line:
journald keeps one, and `supervisor.log` grows without rotation.

Set `GC_SUPERVISOR_LOG_TEE=0` in the supervisor's environment to disable the
tee so the service manager's log is the single sink. Only the literal value
`0` disables it; any other value (or unset) keeps the default tee.

```ini
# hand-managed ~/.config/systemd/user/gascity-supervisor.service
[Service]
StandardOutput=journal
StandardError=journal
Environment=GC_SUPERVISOR_LOG_TEE=0
```

Scope and caveats:

- **The variable matters in two places.** The supervisor process's
  environment controls the tee. The shell running `gc supervisor logs`
  controls only what that command reports: when the variable is set there
  and `supervisor.log` exists, the file is tailed with a staleness warning;
  when the file is absent, the command points at the service manager's log
  (`journalctl --user -u gascity-supervisor.service` on Linux) instead. A
  unit's `Environment=` lines are invisible to your interactive shell, so
  export the variable in both for coherent behavior.
- **Service files generated by `gc supervisor install` or `gc start` do not
  need — and do not honor — the opt-out.** Generated units redirect
  supervisor output straight into `supervisor.log` (systemd
  `StandardOutput=append:`, launchd `StandardOutPath`), and the tee already
  suppresses itself when its output is that same file, so `supervisor.log`
  is the single sink in those shapes. The variable is not captured into
  generated service files automatically; it exists for units you manage by
  hand.
- **To persist the variable into a generated service file anyway** — for
  example as a starting point you then hand-edit to
  `StandardOutput=journal` — opt it in explicitly and regenerate:

  ```bash
  export GC_SUPERVISOR_LOG_TEE=0
  GC_SUPERVISOR_ENV=GC_SUPERVISOR_LOG_TEE gc supervisor install
  ```

  Note that `gc start` regenerates the service file with the file-redirect
  defaults, so a hand-edited unit at gc's service path stays journal-only
  only on hosts where gc never manages the unit.

## Delegating the Supervisor Lifecycle to an Operator-Managed systemd Unit

By default `gc` owns the supervisor lifecycle: `gc start` installs and
starts a per-user service (`gascity-supervisor`), and binary-drift
detection restarts that service directly. Hosts that run the supervisor
under an operator-managed systemd unit instead — for example a hardened
system service with its own restart policy — can delegate the lifecycle:

```bash
GC_SUPERVISOR_SYSTEMD_UNIT=gascity-prod.service  # unit that owns the supervisor
GC_SUPERVISOR_SYSTEMD_SCOPE=system               # "system" (default) or "user"
```

With the unit configured:

- `gc supervisor start` and the `gc start` ensure path run
  `systemctl [--user] start <unit>` (bounded, so a wedged unit cannot
  hold the CLI indefinitely) and wait for the control socket to answer.
  When the socket stays unreachable — the usual situation for a
  system-scope unit running under a different user — start falls back
  to the same liveness evidence `gc supervisor status` trusts: an
  active unit, then the supervisor HTTP API. Only when all three are
  silent does start fail. gc never writes, loads, or daemon-reloads its
  own service files in delegated mode; `gc supervisor install` refuses
  to run, and `gc supervisor uninstall` only removes gc's own legacy
  service.
- `gc supervisor stop` runs `systemctl [--user] stop <unit>`
  synchronously, bounded by `--wait-timeout` (default 30s) whether or
  not `--wait` is set, then verifies a previously-running supervisor
  actually exited. A live supervisor the unit does not manage (common
  mid-migration) fails the stop with its PID instead of reporting a
  false "Supervisor stopped.", and stop with nothing running keeps the
  legacy exit-1 "supervisor is not running" contract.
- The `gc start` drift auto-restart runs `systemctl try-restart <unit>`
  (a unit the operator stopped stays stopped) and fails unless the
  restart verifiably resolved the drift: a supervisor that was not
  replaced, a replacement still serving the drifted build (the unit's
  `ExecStart` launches a stale binary), or an unverifiable post-restart
  probe each fail instead of declaring "ready" while a stale supervisor
  keeps serving.
- `gc supervisor status` probes the delegated unit
  (`systemctl [--user] is-active <unit>`) when the control socket is
  unreachable — the usual situation for a system-scope unit running
  under a different user — and reports a broken delegation config (a
  warning in text mode, a `config_error` field in `--json`) instead of
  a bare "not running".

An invalid `GC_SUPERVISOR_SYSTEMD_SCOPE` value is a hard error on every
lifecycle path; gc never silently falls back to the default unit.
Setting `GC_SUPERVISOR_SYSTEMD_UNIT` on a non-Linux platform is the
same kind of hard error — delegation is a systemd contract.

## JSONL Archive Push Failures

The core pack runs `jsonl-export` every 15 minutes to export each bead
store (the city and every rig) with `bd export` into a text-diffable JSONL
snapshot inside a local git repository (the "JSONL archive"): one issue per
line, with its labels, dependencies and comments. The archive serves as a
disaster-recovery backup: a snapshot from any commit restores with
`gc bd import <file>`.

`jsonl-export` (every 15 minutes) and `reaper` (every 30 minutes) ship in
the core pack, so they are active in every city by default — including
cities that previously ran them only via the opt-in gastown maintenance
pack. Both reach every bead store through `gc bd`, so they work the same on
bd-owned proxied, gc-managed and mixed cities. On cities whose beads
provider is not bd (for example `[beads] provider = "file"`), both orders
skip with a one-line message and an `order.skipped` event instead of
running. To turn them off entirely, skip them by name in `city.toml`:

```toml
[orders]
skip = ["jsonl-export", "reaper"]
```

Cities that had skipped the old formula orders (`mol-dog-jsonl`,
`mol-dog-reaper`) stay opted out; the renamed orders honor the legacy
skip entries.

### Local-only vs push mode

The archive operates in one of two modes, detected from the state of its
git remotes on every run:

- **Local-only (default).** No `origin` remote is configured. Commits are
  created and retained on the host but never leave the machine. This mode
  is safe to run indefinitely; its only limitation is that the archive is
  not backed up off-box, so a disk failure on this host loses the archive
  alongside the live Dolt data.
- **Push.** An `origin` remote is configured. Each run rebases onto
  `origin/main` and pushes new commits so the archive survives a host
  loss.

On each run `jsonl-export` logs the active mode to stderr on transitions
(e.g. after you add or remove `origin`) and re-logs it at least weekly so
that an operator reading the log file can always find the current mode.

### Enabling off-box backup

Pick a repository that only this host will push to (the archive contains
bead content and should not be shared across cities). Then:

```bash
# Create a private repo on your git host (example: GitHub via gh)
gh repo create my-city-jsonl-archive --private

# Point the archive at it (run from anywhere inside your city)
ARCHIVE="$(gc status --json | jq -r '.city_path')/.gc/runtime/packs/core/jsonl-archive"
git -C "$ARCHIVE" remote add origin git@github.com:<you>/my-city-jsonl-archive.git

# Seed the remote with the existing local history
git -C "$ARCHIVE" push -u origin main
```

On the next 15-minute tick, `jsonl-export` detects the new `origin`,
logs `archive running in push mode`, and resumes pushing every run.

On cities migrated from the gastown maintenance pack, the archive stays
at its legacy location — `.gc/runtime/packs/maintenance/jsonl-archive`
(or `.gc/jsonl-archive` for pre-pack cities) — and the
`packs/core/jsonl-archive` path above does not exist. Point `ARCHIVE` at
the legacy path instead; `gc doctor` reports the resolved archive path
for the city.

### Switching back to local-only

Remove the remote:

```bash
git -C "$ARCHIVE" remote remove origin
```

Re-detection is automatic on the next run — no state-file edits are
required. The next log line will read `archive running in local-only
mode`. If push mode had accumulated failures before the remote was
removed, local-only detection clears that stale failure counter while
retaining `pending_archive_push` so deferred commits are still pushed if
`origin` returns.

### Reading a `JSONL push failed [HIGH]` escalation

When push mode is active and `git push` fails `GC_JSONL_MAX_PUSH_FAILURES`
times in a row (default: 3), the default human escalation mailbox receives an
`ESCALATION: JSONL push failed [HIGH]` message with a body shaped like:

```
Order: jsonl-export
Archive: /path/to/archive
Consecutive failures: 3 (threshold: 3)

Last git push stderr:
<last ~20 lines of captured stderr from fetch / rebase / push>

Remediation:
- Check remote: git -C <archive> remote -v
- Verify remote is reachable and credentials are valid
- Temporarily suppress: export GC_JSONL_MAX_PUSH_FAILURES=99
- See docs/getting-started/troubleshooting.md#jsonl-archive-push-failures
```

Transient ref-update races are retried before the escalation counter is
incremented. By default, each retry sleeps for a random delay from 1 to 5
seconds. Set `GC_JSONL_PUSH_RETRY_DELAY_MIN` to change the lower bound and
`GC_JSONL_PUSH_RETRY_DELAY_SPAN` to change the random span added above that
minimum.

The exporter sends one HIGH escalation for a still-unresolved push
failure. It continues recording `consecutive_push_failures` and
`pending_archive_push` in state, but does not mail the same failure on
every tick. A successful push or a switch back to local-only mode clears
the escalation marker.

### Maintenance escalation and completion routing

Core maintenance scripts route alerts through a generic escalation hook
instead of mailing a hardcoded role. Orders inherit the orchestrator's
environment, so set these at orchestrator start to customize routing:

- `GC_ESCALATION_RECIPIENT` — mail recipient for escalations (default:
  `human`, the reserved human mailbox). An agent recipient is woken with
  `--notify`; the `human` default is a mailbox with no session behind it,
  so nothing is woken and the escalation waits until somebody reads that
  inbox. Point this at the agent that surfaces alerts (the manager, on a
  Slack-connected city) if you want maintenance advisories acted on rather
  than filed.
- `GC_ESCALATE_SCRIPT` — absolute path to an escalation script to run
  instead of searching packs.
- `GC_ESCALATE_SEARCH_PACKS` — space-separated pack names searched (in
  order) for an `assets/scripts/escalate.sh` override (default:
  `gastown maintenance bd core`). A pack earlier in the list wins.
- `GC_ESCALATE_SEND_TIMEOUT_SECS` — wall-clock bound on one escalation
  send (default: 30). The wake can outlive the send it follows, and
  escalations run inline in maintenance orders, so the bound keeps a slow
  wake from stalling the run that raised the alarm. `gc mail send` prints
  `Sent message` once the mail is written, before the wake. A bound that
  trips after that line costs at most the wake, never the message, and the
  script still exits 0. A bound that trips before it means the mail may not
  exist, for any recipient: the script exits non-zero and the next run
  sends again.
- `GC_ESCALATE_REMINDER_SECONDS` — how long an unchanged incident stays
  quiet before it is mailed again (default: 86400, one day). See
  [Why a maintenance alert did not repeat](#why-a-maintenance-alert-did-not-repeat).
- `GC_ESCALATE_INCIDENT_DIR` — where incident state is kept (default:
  `<city>/.gc/incidents`).
- `GC_ESCALATE_NOW_EPOCH` — test-only: pins the script's clock. Leave it
  unset; a fixed clock never reaches the reminder interval, so an unchanged
  incident is never mailed again.
- `GC_MAINTENANCE_DONE_TARGET` — session target to nudge with
  `MAINTENANCE_DONE:`/warn summaries when a maintenance run completes
  (default: unset, no completion nudge). Deployments that relied on the
  old hardcoded completion nudges to a health-patrol session should set
  this to restore that loop.

Common root causes, in rough order of frequency:

- **Credentials rotated or expired.** SSH key removed from the remote
  host, HTTPS token expired. The captured stderr usually reads
  `Permission denied (publickey)` or `remote: Invalid username or
  password`.
- **Remote URL typo or deleted repo.** stderr reads `does not appear to
  be a git repository` or `repository not found`.
- **Network partition.** stderr reads `Could not resolve host` or a
  connection-timeout message. If the host is also firewalled from the
  rest of the internet, this will recover once connectivity returns.
- **Diverged history.** Very unusual — the archive rebases onto
  `origin/main` automatically — but if the remote was force-pushed from
  another host, rebase may fail with a conflict. Inspecting the archive
  and resolving manually is the only option.

If the underlying problem cannot be fixed immediately (e.g., the remote
host is down for scheduled maintenance), set
`GC_JSONL_MAX_PUSH_FAILURES=99` in the orchestrator's environment and
restart the city with `gc restart`. That bumps the escalation threshold
from 3 to 99, which at the current 15-minute tick rate is ~24 hours of
silence.

### Why a maintenance alert did not repeat

A maintenance order that keeps finding the same problem would otherwise mail
it on every run: 48 times a day for the 30-minute `reaper` order. So two
orders raise their failures as **incidents**: an alert that is unchanged since
it was last mailed stays quiet for `GC_ESCALATE_REMINDER_SECONDS` (default:
one day). A change in what failed mails at once, and a clean run resolves the
incident, so the next failure mails at once too.

| Order | Incident key | Mails again sooner when |
| --- | --- | --- |
| `mol-dog-backup` | `dolt-backup:required-sync` | the failing databases or their diagnostics change |
| `reaper` | `reaper:anomalies` | the anomalies change; a stale backup that only grows older does not count |

A quiet run says so in its output:

```
escalate: incident reaper:anomalies unchanged since 2026-10-08T09:00:00Z; next reminder after 2026-10-09T09:00:00Z
```

The backup order's missing-`flock` and offsite-publication alerts are not
incidents and still mail on every run.

Deduplication is best-effort. When the incident state cannot be read or
written, the alert is mailed anyway, and a send that fails is not recorded,
so the next run sends it again. To make the next run mail an incident at
once, delete its state file. From the city directory:

```bash
# Forget one incident...
rm -f "$(grep -l '^key=reaper:anomalies$' .gc/incidents/*.state)"
# ...or all of them.
rm -f .gc/incidents/*.state
```

A pack that overrides `escalate.sh` receives `--incident-key KEY
--fingerprint F` on an alert and `--resolve-incident KEY` on a clean run. The
override must accept or ignore those flags and must send nothing for
`--resolve-incident`. An override written before incident keys, which rejects
the flags as a usage error (exit 2, or an error that names the flag), still
alerts: the order sends the alert again without the flags, so it is mailed on
every run instead of deduplicated. The order's output then names the override
as one that predates incident keys; run the order by hand to see it, for
example `gc order run reaper`.

## WSL (Windows Subsystem for Linux)

Gas City works under WSL 2 with a standard Ubuntu or Debian distribution.
Install prerequisites using the Linux column in the tables above. tmux
requires a working terminal — use Windows Terminal or another WSL-aware
terminal emulator.

## Build From Source Fails

Building from source requires `make` and Go 1.26.4 or newer:

```bash
make --version
go version
```

If `make` is missing, install it (`apt install make` on Debian/Ubuntu, or
`xcode-select --install` on macOS). If your Go version is too old, update it
from [go.dev/dl](https://go.dev/dl/) or via your package manager. Then:

```bash
make build
./bin/gc version
```

See [CONTRIBUTING.md](https://github.com/gastownhall/gascity/blob/main/CONTRIBUTING.md)
for the full contributor setup.

## Slung Beads Not Reaching Agents (managed-city mode)

If `gc sling` accepts work but agents don't process it — especially if
your supervisor log shows `rigStores=0` or `assignedWorkBeads=0`, or
your `bd dolt set port` edits keep reverting at the next `gc start` —
you're likely looking at a rig whose Dolt view has drifted from the
managed city Dolt. Do **not** edit `.beads/dolt-server.port` or
`bd dolt set port` directly; both self-revert.

See the
[Managed-city Dolt endpoints runbook](/runbooks/managed-city-endpoints)
for the mental model, the forbidden edits, the sanctioned escape
hatches (`gc rig set-endpoint --inherit`/`--self --force`/`--external`),
and an end-to-end recovery recipe.

## Still Stuck?

If a symptom only makes sense once you know how the pieces fit together, see
[The six primitives](/getting-started/how-gas-city-works) for the underlying model.

Open an issue at
[gastownhall/gascity/issues](https://github.com/gastownhall/gascity/issues)
with the output of `gc doctor --verbose` and your OS/architecture.
