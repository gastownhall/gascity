---
title: Installation
description: Install Gas City from Homebrew, a release tarball, or source.
---

## Which method should I use?

| Method | Best for | Installs deps? | Auto-upgrades? |
|--------|----------|----------------|----------------|
| [Homebrew](#homebrew-recommended) | macOS / Linux daily use | Yes (runtime deps) | `brew upgrade` |
| [Direct download](#direct-download) | CI, containers, air-gapped hosts | No | Manual |
| [Source build](#build-from-source) | Contributors, bleeding-edge | No | Manual |

**Most users should use Homebrew.** It installs all runtime dependencies
automatically and keeps `gc` on your PATH. Choose direct download when you
cannot use Homebrew (CI images, Docker layers, machines without package
managers). Choose source when you need unreleased changes or plan to contribute.

## Prerequisites

Gas City requires a small set of runtime tools. Homebrew installs all of them
for you except the tested `bd` prerelease, which comes from the release assets
in the table below; the other methods require manual installation.

| Tool | Required | Min version | macOS | Linux | Notes |
|------|----------|-------------|-------|-------|-------|
| tmux | Yes | — | `brew install tmux` | `apt install tmux` | Session management |
| jq | Yes | — | `brew install jq` | `apt install jq` | JSON processing |
| git | Yes | — | (built-in) | (built-in) | Version control |
| dolt | Yes | 2.1.0 or newer; 2.6.0 or newer with bd 1.4 | `brew install dolt` | [releases](https://github.com/dolthub/dolt/releases) | Beads data plane |
| bd (Beads CLI) | Yes | 1.3.0 minimum, below 1.5.0; 1.3.2 tested; 1.4.x supported | `brew install beads` | [releases](https://github.com/gastownhall/beads/releases) | Issue tracking |
| flock | Yes | — | `brew install flock` | (built-in via util-linux) | File locking |
| gh | Optional | — | `brew install gh` | [cli.github.com](https://cli.github.com/) | GitHub gate checks |
| Go 1.26+ | Source only | 1.26 | `brew install go` | [golang.org](https://go.dev/dl/) | Compiler |
| make | Source only | — | (built-in) | `apt install make` (or `build-essential`) | Drives `make install` |

Use a final Dolt 2.1.0 or newer. Gas City's managed Dolt checks reject older
and pre-release builds because they are below the managed bd/Dolt compatibility
floor; releases before 1.86.2 can also miss the upstream GC/writer deadlock
fix in dolthub/dolt commit `ccf7bde206`, which can hang `dolt_backup sync`
under heavy write load.

The exact versions CI pins are in [`deps.env`](https://github.com/gastownhall/gascity/blob/main/deps.env).

The tested bd is v1.3.2. `brew install beads` (or `brew upgrade beads`)
installs the current beads release, which is bd 1.4 once beads ships it. To
stay on the tested 1.3.x, download `bd` for your platform from the
[v1.3.2 release assets](https://github.com/gastownhall/beads/releases/tag/v1.3.2),
or run `brew pin beads` once Gas City is on 1.5.2 and Homebrew's bd is still
1.3.x (while the pinned beads is older than Homebrew's,
`brew upgrade gascity` fails until you run `brew unpin beads`); read
[Beads 1.4](#beads-14) before you move to bd 1.4. Run `bd version` to see
which bd you have. A proxied city or rig (the default
for new cities) always uses the bd CLI, and `gc doctor` does not flag bd
v1.3.1 there. A city or rig that connects to its Dolt server directly falls
back from its native store to the bd CLI with bd v1.3.1, because it fails the
`version_compat` preflight gate against this build's beads library;
`gc doctor` reports this as a `beads-store` warning. With bd v1.3.0, proxied
`bd backup` and closed-wisp purge are also skipped.

Gas City 1.4.2 pairs the native store with Beads 1.3.0, and this build pairs it
with Beads 1.3.2, which keeps the same schema. When upgrading
an existing shared database from Beads 1.2.2, coordinate the upgrade of all
clients using that database, then run `bd migrate schema` from the workspace.
The tested upgrade moves schema 53 to 66 and preserves existing beads. Older
clients cannot use the migrated schema. Fresh workspaces initialize directly
at the new schema.

To install the exact release archive pinned by CI:

```bash
set -a && . ./deps.env && set +a && .github/scripts/install-bd-archive.sh "$BD_VERSION"
```

### Beads 1.4

Gas City 1.5.2 runs with bd 1.3.x or bd 1.4.x and refuses any other bd
(`GC_BD_VERSION_GUARD=warn` turns that refusal into a warning; untested and
unsupported). bd 1.4 needs Dolt 2.6.0 or newer and moves every beads store
from schema v66 to v74 with `bd migrate schema`. The migration is one-way:
never use bd 1.3.x, or a Gas City release before 1.5.2, on a migrated store;
going back means restoring a backup. Gas City never runs the migration. With
bd 1.4 installed, `gc start` refuses a city whose stores are not migrated and
prints the steps for each store. Upgrade in this order, in one sitting:

1. Upgrade Gas City to 1.5.2. Keep bd 1.3.x and your Dolt until step 4.
   On Homebrew, `brew upgrade gascity` can also upgrade beads (to bd 1.4,
   once Homebrew has it) and dolt: do steps 2 and 3 with the `gc` you have
   before you run it, then continue at step 4.
2. `gc stop <city>`. For a supervisor-managed city, also run
   `gc supervisor stop` (it stops every city it manages). `gc stop` can leave
   running the Dolt server bd runs for a `--beads-transport direct` store:
   run `cd <store> && BEADS_DIR=<store>/.beads bd dolt stop` for each
   (bd's "dolt server is not running" means it is already stopped), then
   check that no `dolt sql-server` still runs for the city's stores.
3. Back up every store while the city is stopped: a cold copy, outside
   `.beads/`, of each store's Dolt data directory. That is `.beads/dolt`
   unless the store's `metadata.json` sets `dolt_data_dir` or bd runs with
   `BEADS_DOLT_DATA_DIR` or in shared-server mode; a rig on the legacy
   gc-managed Dolt server lives in the city's copy. Check that every
   database is in the copy: it is your only way back to bd 1.3.x and
   Dolt 2.2. Do not run `gc start`, even with `--dry-run`, until the copy is
   done: it starts the city's stores.
4. Install bd 1.4 and Dolt 2.6.0 or newer.
5. `gc start <city>` refuses and prints the steps for each store. Follow
   them, including the command for each store:
   `BEADS_DIR=<store>/.beads bd migrate schema` in the store's directory, or
   `gc bd --city <city> migrate schema` (for a rig,
   `gc bd --city <city> --rig <name> migrate schema`) from the city for a
   direct or gc-managed Dolt store. Each command names its store, so it
   migrates the store listed even from an agent's shell, whose environment
   names the agent's own store. Add `--force` only for a database that
   syncs with a Dolt remote, on one clone of that remote. Do not set
   `BD_IGNORE_SCHEMA_SKEW` or `BD_ALLOW_MIGRATE`. The printed steps stop the
   city again and take a second backup. That one comes after the check ran
   bd 1.4 in every store, so it can only undo a failed migration: keep your
   step-3 copy as the way back to bd 1.3.x and Dolt 2.2.
6. `gc start <city>`.

If bd 1.4 is already installed, still follow every step, the Gas City upgrade
in step 1 included; your backup then postdates bd 1.4 and cannot take the
stores back to bd 1.3.x.

With bd 1.3.x installed, `gc start` refuses a city whose stores were already
migrated (`store needs bd >= 1.4`). To stay on bd 1.3.x, do not run bd 1.4,
or `gc start` with bd 1.4 installed, against the city at all. Homebrew cannot
hold bd back for you: the `gascity` formula's `depends_on "beads"` has no
version, so `brew upgrade` moves bd to 1.4 as soon as Homebrew has it, and
`brew upgrade gascity` can upgrade beads and dolt along with Gas City (see
step 1). To stay on bd 1.3.x, run `brew pin beads` once Gas City is on 1.5.2;
while the pinned beads is older than Homebrew's, `brew upgrade gascity` fails
until you run `brew unpin beads`. See the 1.5.2 entry in `CHANGELOG.md` for
the full notes.

## Homebrew (recommended)

```bash
brew install gascity
```

This taps the `gastownhall/gascity` formula, downloads the matching `gc`
release asset, and installs all six runtime dependencies (tmux, jq, git, dolt,
flock, beads).

Once Gas City is accepted into homebrew-core, the normal install path will be
`brew install gascity`; the `gastownhall/gascity` tap remains available for
emergency updates.

Verify the installation:

```bash
gc version
```

<Warning>
If you use Oh My Zsh with the `git` plugin, `gc` may already be an alias for
`git commit --verbose`. Run `command gc version` once to bypass the alias. For
a persistent fix, add `unalias gc 2>/dev/null` or
`zstyle ':omz:plugins:git' aliases no 'gc'` after Oh My Zsh loads in
`~/.zshrc`, or put that line in a file such as
`~/.oh-my-zsh/custom/gascity.zsh`.
</Warning>

### Upgrading via Homebrew

`brew upgrade gascity` can also upgrade beads (to bd 1.4, once Homebrew has
it) and dolt. While your city is on bd 1.3.x, stop it and back up its stores
before you run it, as [Beads 1.4](#beads-14) describes.

```bash
brew update
brew upgrade gascity
```

After upgrading, restart any running city so the supervisor picks up the new
binary:

```bash
gc service restart     # restarts the launchd/systemd service
```

`gc start` auto-regenerates the service file on each invocation, so a
`brew upgrade` followed by `gc start` always picks up template changes
(see [v0.13.3 release notes](https://github.com/gastownhall/gascity/releases/tag/v0.13.3)).

### Uninstalling via Homebrew

```bash
gc stop <city-path>                        # stop running city first
brew uninstall gascity
brew untap gastownhall/gascity             # remove the tap
```

## Direct download

Release tarballs are published for every tagged version. Supported platforms:

| OS | Architecture | Archive name |
|----|-------------|--------------|
| macOS (darwin) | Apple Silicon (arm64) | `gascity_VERSION_darwin_arm64.tar.gz` |
| macOS (darwin) | Intel (amd64) | `gascity_VERSION_darwin_amd64.tar.gz` |
| Linux | x86_64 (amd64) | `gascity_VERSION_linux_amd64.tar.gz` |
| Linux | ARM (arm64) | `gascity_VERSION_linux_arm64.tar.gz` |

### Download and install

```bash
# Set the version you want (check https://github.com/gastownhall/gascity/releases)
VERSION=1.4.0

# Detect platform
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m)
case "$ARCH" in
  x86_64)         ARCH=amd64 ;;
  aarch64|arm64)  ARCH=arm64 ;;
esac

# Download and extract
curl -fsSLO "https://github.com/gastownhall/gascity/releases/download/v${VERSION}/gascity_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "gascity_${VERSION}_${OS}_${ARCH}.tar.gz"

# Move to a directory on your PATH
sudo install -m 755 gc /usr/local/bin/gc

# Verify
gc version
```

### Verify release artifacts

Homebrew verifies release checksums from the formula automatically. For direct
downloads, verify the archive before installing it:

```bash
ARCHIVE="gascity_${VERSION}_${OS}_${ARCH}.tar.gz"
CHECKSUMS="gascity_${VERSION}_checksums.txt"

curl -fsSLO "https://github.com/gastownhall/gascity/releases/download/v${VERSION}/${CHECKSUMS}"
grep "  ${ARCHIVE}$" "${CHECKSUMS}" > "${ARCHIVE}.sha256"

if command -v sha256sum >/dev/null 2>&1; then
  sha256sum -c "${ARCHIVE}.sha256"
else
  shasum -a 256 -c "${ARCHIVE}.sha256"
fi
```

Release archives are also published with GitHub artifact attestations. If you
have the GitHub CLI installed, verify the downloaded archive against the
`gastownhall/gascity` repository:

```bash
gh attestation verify "${ARCHIVE}" --repo gastownhall/gascity
```

Each release also includes an SPDX SBOM asset:

```bash
curl -fsSLO "https://github.com/gastownhall/gascity/releases/download/v${VERSION}/gascity-v${VERSION}.spdx.json"
```

### Upgrading a direct-download install

Repeat the download steps above with the new version number. The `gc` binary is
a single static file — overwriting it is safe.

<Tip>
You still need to install the [prerequisites](#prerequisites) separately when
using direct download. Homebrew handles this automatically.
</Tip>

## Build from source

Requires `make` and Go 1.26+ (pinned in `go.mod` as 1.26.4).

```bash
git clone https://github.com/gastownhall/gascity.git
cd gascity
make install        # builds and installs to $(GOPATH)/bin/gc
gc version
```

To build without installing globally:

```bash
make build          # outputs bin/gc in the repo root
./bin/gc version
```

On macOS, `make build` signs the binary with a stable local codesigning
identity when one is available, which helps macOS remember local permission
grants across rebuilds. Without a stable identity, the build leaves Go's
linker-produced signature unchanged. Set `GC_SIGN_IDENTITY=<certificate name>`
to choose a specific certificate, `GC_SIGN_IDENTIFIER=<identifier>` to use a
separate local TCC identity, or `GC_ADHOC_SIGN=1` to opt into ad-hoc signing
for a local experiment. Successful local signing also removes stale
`com.apple.provenance` metadata when present.

### Contributor setup

After building, install the dev toolchain and pre-commit hooks:

```bash
make setup
make check          # runs fmt, lint, vet, and unit tests
```

See [CONTRIBUTING.md](https://github.com/gastownhall/gascity/blob/main/CONTRIBUTING.md)
for the full contributor workflow.

## Verify your installation

Regardless of install method, confirm everything is working:

```bash
gc version          # should print the installed version and commit
```

If that runs `git commit` instead of Gas City, your shell has a `gc` alias.
Use `command gc version` for this check and see
[Troubleshooting](/getting-started/troubleshooting#oh-my-zsh-git-plugin-hides-gc)
for the permanent fix.

Then create your first city:

```bash
gc init ~/my-city
cd ~/my-city
```

`gc init` registers the city with the supervisor, which then starts it. By the
time the command returns, the city is running.
See the [Quickstart](/getting-started/quickstart) for a complete walkthrough.

Gas City ships a JSONL archive that snapshots every bead database for
disaster recovery. By default it runs in local-only mode and keeps commits
on this host. To enable off-box backup, see
[JSONL archive push failures](/getting-started/troubleshooting#jsonl-archive-push-failures).

## Docs preview

The docs site uses [Mintlify](https://mintlify.com). Preview locally from the
repo root:

```bash
./mint.sh dev
```

Or run a link check without starting the server:

```bash
make check-docs
```
