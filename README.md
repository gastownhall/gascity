<h1 align="center">Gas City</h1>

<p align="center">
  <strong>Composable orchestration infrastructure for multi-agent coding workflows.</strong>
</p>

<p align="center">
  <a href="https://github.com/gastownhall/gascity/actions/workflows/ci.yml?query=branch%3Amain"><img src="https://img.shields.io/github/actions/workflow/status/gastownhall/gascity/ci.yml?branch=main&label=Build&style=for-the-badge" alt="Build status"></a>
  <a href="https://docs.gascity.com"><img src="https://img.shields.io/badge/Docs-latest-c9a84c.svg?style=for-the-badge" alt="Documentation"></a>
  <a href="https://github.com/gastownhall/gascity/releases"><img src="https://img.shields.io/github/v/release/gastownhall/gascity?style=for-the-badge" alt="GitHub release"></a>
  <a href="https://discord.gg/xHpUGUzZp2"><img src="https://img.shields.io/discord/1462817445562814505?label=Discord&logo=discord&logoColor=white&color=5865F2&style=for-the-badge" alt="Discord"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg?style=for-the-badge" alt="MIT License"></a>
</p>

Gas City runs teams of coding agents on your repositories. For example,
the `build-basic` **formula** turns a feature request into a plan, runs
independent tasks in parallel, reviews the changes, and can open a pull request.
The orchestrator tracks each step so you can close your terminal and
follow the run in the dashboard.

**[Try a three-agent formula](https://docs.gascity.com/getting-started/quickstart)**.
Two agents write a script and its test in parallel. A third runs both and
reports the result. One signed-in coding CLI is enough.

**Agents asked to “set this up”** from a GitHub link or a clone should
follow [Get it running](#get-it-running) through the sample run in step 5.
Use Homebrew and skip the source build.

**Upgrading?** [Gas City 1.5.2](https://github.com/gastownhall/gascity/releases/tag/v1.5.2)
works with Beads 1.3.x and 1.4.x. [Stop and back up every store](https://docs.gascity.com/getting-started/upgrading)
before `brew upgrade`. Homebrew can upgrade Beads and Dolt together.

## Get it running

**Setup includes the end-to-end check in step 5.** Run one local task
with your signed-in coding CLI. It uses your account and may incur charges.
Setup is complete when the run closes and Git shows the committed `hello.sh`.
Agents doing setup should leave the city running and end their reply with
the exact `Dashboard:` line from `gc sling` or the fallback link in step 5.

**Existing city?** Before `gc status` or `gc start`, check `bd version`
outside the city. Find rig paths in `.gc/site.toml`. Check the city and
each rig for `.beads/.local_version`. This records a CLI version and
cannot confirm the schema. If `bd` is 1.4 and a file says 1.3, stop and
report the affected paths and possible migration. Even status checks
can change store files. Follow the
[upgrade guide](https://docs.gascity.com/getting-started/upgrading).
Never migrate a store as part of setup.

For a new city, use macOS or Linux, [Homebrew](https://brew.sh), Git and
a signed-in CLI (Claude Code, Codex or Gemini). Use fresh directories for
`~/my-city` and `~/hello-world`. If either exists, pick unused names and
substitute them throughout, including in the sling target and run URL.

**1. Install Gas City.** Homebrew brings `bd`, `dolt`, `tmux`, `jq` and `flock`.
If Oh My Zsh aliases `gc` to `git commit`, run `unalias gc` first.

```bash
brew install gascity
gc version
bd version
dolt version
```

**2. Give Dolt your identity.** [Beads](https://github.com/gastownhall/beads)
stores work in Dolt. Both Git and Dolt need an author.

Check `git config --global user.name` and `git config --global user.email`.
If either is empty, set it with `git config --global user.name "Your Name"`
or `git config --global user.email "you@example.com"` using your own details.
Then copy any missing values into Dolt.

```bash
[ -n "$(dolt config --global --get user.name)" ]  || dolt config --global --add user.name  "$(git config --global user.name)"
[ -n "$(dolt config --global --get user.email)" ] || dolt config --global --add user.email "$(git config --global user.email)"
```

**3. Create a city.** A city is a directory that holds your Gas City
configuration. Use the provider you're signed into. Replace `claude` with
`codex` or `gemini` if needed.

```bash
gc init ~/my-city --template gascity --default-provider claude
```

`gc init` starts the city in the background under a supervisor service. The
dashboard is at `http://127.0.0.1:8372/`.

Continue to step 4 even if startup ends at `Adopting sessions...`.
For the first few minutes, `gc status` may show partial results or
`gc doctor` may report a stopped store. If that persists, see
[Startup checks](https://docs.gascity.com/getting-started/troubleshooting#a-new-city-is-still-setting-up).

**4. Add a project.** Gas City calls a registered project a **rig**.
The agent will edit it directly. Continue only if `gc rig add` succeeds.

```bash
mkdir ~/hello-world && cd ~/hello-world &&
  git init && git commit --allow-empty -m "initial commit" &&
  cd ~/my-city && gc rig add ~/hello-world
```

**5. Send work through a formula.** With `mol-do-work`, one agent reads the
task, does it, and closes it. The target is the rig and provider. For
Codex or Gemini, substitute `hello-world/codex` or `hello-world/gemini`.

```bash
cd ~/my-city && gc sling hello-world/claude "Create hello.sh that prints hello world and commit it" --on mol-do-work
```

Open the `Dashboard:` link to watch the run. If that line is missing,
substitute the ID from `Attached workflow <ID>` in this example with the
default dashboard address.

```text
Dashboard: http://127.0.0.1:8372/city/my-city/runs/gcg-1025
```

Use your workflow ID in place of `gcg-1025`. Check progress every 15 seconds.
If the run is still open after a minute, check for the final step below.
When the run is `closed`, verify the commit in Git.

```bash
cd ~/my-city && gc bd show gcg-1025 --json | jq -er '.[0].status'
git -C ~/hello-world show HEAD:hello.sh
```

On 1.5.2, **Finalize workflow** can stay open after the agent finishes.
If this query prints one ID, run `gc convoy control <that-step-ID>` and
check progress again. If it prints nothing, the agent may still be working.

```bash
gc ready --json --metadata-field gc.root_bead_id=gcg-1025 \
  --metadata-field gc.kind=workflow-finalize | jq -r '.[].id'
```

If the run fails or the script is missing, report that with the run link.

Use this same city to [run the three-agent formula](https://docs.gascity.com/getting-started/quickstart#4-run-the-team)
or continue with [Tutorial 01](https://docs.gascity.com/tutorials/01-cities-and-rigs#looking-inside).

**Stop the example** with `gc stop ~/my-city`. To resume, run `gc start ~/my-city`.
The [uninstall instructions](https://docs.gascity.com/getting-started/installation#uninstalling-via-homebrew)
also cover the shared supervisor.

**Get help:** see
[Troubleshooting](https://docs.gascity.com/getting-started/troubleshooting),
ask on [Discord](https://discord.gg/xHpUGUzZp2), or open a
[GitHub issue](https://github.com/gastownhall/gascity/issues).

## What You Get

Gas City is open source under the MIT license and stewarded by
[Gas City, Inc.](https://gascity.com).

- An orchestrator that runs formulas as graphs: it breaks a job into beads,
  fans the ready ones out to many agents at once, gates each step on its
  dependencies and reviews, retries failures, and finishes outside your session
- Work that survives crashes, tracked as beads in a versioned store
- A dashboard for watching runs, agents, and beads live
- Orders that run formulas on a schedule or in response to events
- Packs that package agents, formulas, and orders for reuse across cities
- Any mix of coding agents (Claude Code, Codex, Gemini, and more) and runtimes
  (tmux, subprocess, ACP, Kubernetes)

## Coming from Gas Town?

Read [Coming from Gas Town?](https://docs.gascity.com/getting-started/coming-from-gastown). It
maps Town roles, commands, plugins, convoys, and directory habits onto Gas
City's primitive-first model.

## Documentation

📖 **Read the docs online: [docs.gascity.com](https://docs.gascity.com)**

- [Installation](https://docs.gascity.com/getting-started/installation)
- [Quickstart](https://docs.gascity.com/getting-started/quickstart)
- [How Gas City Works](https://docs.gascity.com/getting-started/how-gas-city-works)
- [Tutorials](https://docs.gascity.com/tutorials/index): seven numbered
  lessons, from cities and rigs through formulas, beads, and orders
- [Reference](https://docs.gascity.com/reference/index)

## Sponsors

<p align="center">
  <a href="https://blacksmith.sh/">
    <img src="docs/images/blacksmith-powered.png" alt="Powered by Blacksmith" height="40">
  </a>
</p>

## Coming from Gas Town?

Start with [Coming from Gas Town?](docs/getting-started/coming-from-gastown.md).
It maps Town roles, commands, plugins, convoys, and directory habits onto Gas
City's primitive-first model so experienced Gas Town users can ramp without
trying to port the entire Town architecture literally.

## What You Get

- Declarative city configuration in `city.toml`
- Multiple runtime providers: tmux, subprocess, exec, ACP, Kubernetes, and herdr
- Beads-backed work tracking, formulas, molecules, waits, and mail
- A controller/supervisor loop that reconciles desired state to running state
- Packs, overrides, and rig-scoped orchestration for multi-project setups

## Quickstart

See the full install guide at [docs/getting-started/installation.md](docs/getting-started/installation.md).

### Prerequisites

These requirements apply to `main`. For released binaries, see
[Installation](https://docs.gascity.com/getting-started/installation#prerequisites). `gc init` and `gc start`
check for the runtime ones and report any that are missing.

| Dependency | Required | Min Version | Install (macOS) | Install (Linux) |
|------------|----------|-------------|-----------------|-----------------|
| tmux | Always | — | `brew install tmux` | `apt install tmux` |
| git | Always | — | `brew install git` | `apt install git` |
| jq | Always | — | `brew install jq` | `apt install jq` |
| pgrep | Always | — | (included in macOS) | `apt install procps` |
| lsof | Always | — | (included in macOS) | `apt install lsof` |
| dolt | Beads provider `bd` | 2.1.0 or newer; 2.6.0 or newer with bd 1.4 | `brew install dolt` | [releases](https://github.com/dolthub/dolt/releases) |
| bd | Beads provider `bd` | 1.3.0 minimum, below 1.5.0 | [releases](https://github.com/gastownhall/beads/releases) | [releases](https://github.com/gastownhall/beads/releases) |
| flock | Beads provider `bd` | — | `brew install flock` | `apt install util-linux` |
| gh | Optional GitHub gates | — | `brew install gh` | [cli.github.com](https://cli.github.com/) |
| claude / codex / gemini | Per provider | — | See provider docs | See provider docs |

tmux is the default session backend **and** the fallback, so it stays required
even if you run agents on another backend. [herdr](https://herdr.dev) is an
optional alternative backend — see
[herdr Session Provider](docs/reference/herdr-provider.md) to enable it
per-agent, per-rig, or city-wide.

The `bd` (beads) provider is the default. To use a file-based store instead
(no dolt/bd/flock needed), set `GC_BEADS=file` or add `[beads] provider = "file"`
to your `city.toml`.

Managed Dolt checks require a final Dolt 2.1.0 or newer. Older and
pre-release builds are below Gas City's managed bd/Dolt compatibility floor;
releases before 1.86.2 can also miss the upstream GC/writer deadlock fix in
dolthub/dolt commit `ccf7bde206`, which can hang `dolt_backup sync` under
heavy write load.

Install from Homebrew:

```bash
brew install gascity
gc version
```

Or build from source (requires `make`, Go 1.26.4+, and ICU for a transitive Dolt
CGO dependency — `brew install icu4c` on macOS, `apt install libicu-dev` on
Linux; on macOS the Makefile auto-detects the keg-only `icu4c` paths):

```bash
make install

gc init ~/bright-lights
cd ~/bright-lights
gc start

mkdir hello-world
cd hello-world
git init
gc rig add .

bd create "Create a script that prints hello world"
gc session attach mayor
```

### Nix/Flox machines (ICU not on the default CGO path)

On NixOS / Flox-managed Linux toolchains, system include/lib dirs are not
searched, so the build fails with `fatal error: unicode/uregex.h: No such file
or directory`. Point CGO at the Nix-store ICU dev headers + matching runtime
lib (pick the dev output whose propagated lib matches your `gc`/`dolt` link, to
avoid ICU version skew), and disable the Makefile's `/usr/lib` fallback so the
Nix and system toolchains don't get mixed:

```bash
# Re-resolve the dev header path if the store path changes:
#   find /nix/store -maxdepth 3 -path '*icu4c*-dev/include/unicode/uregex.h'
# Match the lib to what your installed binary links: ldd $(which gc) | grep icu
ICU_DEV=/nix/store/dvhx24q4icrig4q1v1lp7kzi3izd5jmb-icu4c-76.1-dev
ICU_LIB=/nix/store/i4lj3w4yd9x9jbi7a1xhjqsr7bg8jq7p-icu4c-76.1

CGO_ENABLED=1 \
CGO_CPPFLAGS="-I$ICU_DEV/include" \
CGO_LDFLAGS="-L$ICU_LIB/lib" \
SYS_USR_CGO_FALLBACK=0 \
  make build      # or: go build -o bin/gc ./cmd/gc
```

CGO-backed tests (e.g. `go test ./internal/beads`) take the same three CGO_*
vars — no `CGO_ENABLED=0` workaround needed once ICU is pointed at correctly.

For the longer walkthrough, start with
[Tutorial 01](docs/tutorials/01-cities-and-rigs.md).

## Documentation

📖 **Read the docs online: [docs.gascityhall.com](https://docs.gascityhall.com)**

The docs now use a Mintlify structure rooted in [`docs/`](docs/README.md).

- [Docs Home](docs/index.mdx)
- [Installation](docs/getting-started/installation.md)
- [Quickstart](docs/getting-started/quickstart.md)
- [How Gas City Works](docs/getting-started/how-gas-city-works.md)
- [Contributors](engdocs/contributors/index.md)
- [Reference](docs/reference/index.md)
- [Architecture](engdocs/architecture/index.md)
- [Design Docs](engdocs/design/index.md)
- [Archive](engdocs/archive/index.md)

Preview the docs locally:

```bash
make docs-dev

# or directly from the repo root
./mint.sh dev
```

## Repository Map

| Path | What it contains |
|---|---|
| `cmd/gc/` | CLI entrypoints, controller wiring, runtime assembly, and command handlers |
| `internal/runtime/` | Runtime provider abstraction plus tmux, subprocess, exec, ACP, K8s, hybrid, and herdr implementations |
| `internal/config/` | `city.toml` schema, validation, composition, packs, patches, and override resolution |
| `internal/beads/` | Store abstraction and provider implementations for beads (work, mail, convoys) and waits |
| `internal/session/` | Session bead metadata, wait lifecycle helpers, and session identity utilities |
| `internal/orders/` | Order parsing and scanning for periodic dispatch |
| `internal/convergence/` | Bounded iterative refinement loops and gate handling |
| `internal/api/` | HTTP API handlers and resource views |
| `docs/` | Mintlify docs site (tutorials, guides, reference) |
| `engdocs/` | Contributor-facing architecture, design docs, proposals, and archive |
| `examples/` | Example cities, packs, formulas, and reference topologies |
| `contrib/` | Helper scripts, Dockerfiles, and integration support assets |
| `test/` | Integration and support test packages |

### Where to start

- **CLI behavior** — `cmd/gc/`, then the command-specific helper it calls.
- **Runtime/provider work** — `internal/runtime/runtime.go` and the provider package you're changing.
- **Config and pack behavior** — `internal/config/config.go`, `compose.go`, and `pack.go`.
- **Work dispatch (sling)** — `cmd/gc/cmd_sling.go` and `internal/beads/`.
- **Supervisor, sessions, wake/sleep** — `cmd/gc/`, `internal/session/`, and `internal/runtime/`.

For the concepts these packages implement, see
[How Gas City Works](docs/getting-started/how-gas-city-works.md). For a deeper
package walkthrough, see
[`engdocs/contributors/codebase-map.md`](engdocs/contributors/codebase-map.md).

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) and
[engdocs/contributors/index.md](engdocs/contributors/index.md) before opening a
PR.

Useful commands:

- `make setup`
- `make check`
- `make check-docs`
- `make test-integration`

## License

MIT
