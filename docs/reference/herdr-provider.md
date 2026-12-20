---
title: "herdr Session Provider"
---

[herdr](https://herdr.dev) is a terminal workspace manager built for AI coding
agents. Gas City ships a native **herdr** session-provider backend as an
**opt-in** alternative to tmux: one shared herdr session-server per city, one
workspace per rig (and one for the town), and one tab per agent. tmux stays the
default backend and the fallback — herdr is additive, selected through the same
runtime-selection setting that picks tmux, k8s, ssh, or exec.

## Prerequisites

Install the `herdr` binary and make sure it is on `PATH`:

```bash
herdr --version   # 0.9.5 is the recorded live validation; read the version note below
```

The backend is registered as a builtin runtime name (`herdr`) — no pack or
`[runtimes.*]` declaration is needed. If the binary is missing, sessions
selected onto herdr fail to start; install it before flipping the selector.

**Pin a herdr version in any shared environment**, and check herdr's own release
list rather than trusting a version named here. The adapter talks to herdr's CLI,
and minor herdr releases have changed that surface twice: 0.7.4 and 0.7.5 altered
commands the original adapter depended on, and 0.8.0 renamed the code herdr
returns for a pane with no named agent. That second one cost a fallback:
when the agent-prompt call fails on a pane with no registered agent, the adapter
pastes the text instead, and under the renamed code it stopped recognising that
case, so the original failure was returned to the caller and the paste never
happened. Nudge delivery surfaced an error rather than going quiet, but nothing
in the build or the default test suite went red, so the regression had to be
noticed in the field.

The adapter reads 0.8's spelling now. One gap is known and tracked: 0.8.0 made
herdr's agent registry detection-based, so the live journey that drives herdr's
session-event stream waives itself when the installed herdr reports 0.8 or later
rather than asserting against a registry it no longer matches
([#5808](https://github.com/gastownhall/gascity/issues/5808)). That waiver reads
the version, not the registry: a herdr whose version cannot be read or parsed
runs the journey, and on 0.8 its registry assertions then fail. The other
real-herdr journeys (provider lifecycle, pane binding, activity, and the runtime
conformance suite) do run on 0.8; the kind-launch journey needs an installed
`claude` binary as well and skips without one.

The recorded live validation is herdr 0.9.5 against `main` at `0bd038188e`
(2026-11-06): `make test-herdr-live` passes apart from the #5808 waiver. gc
v1.5.1 fails the kind-launch journey on 0.9.5: herdr reports a freshly launched
Claude as blocked on a startup dialog, and v1.5.1 returns `agent_not_ready`
instead of answering it. Run 0.9.x with a gc that includes
[#8478](https://github.com/gastownhall/gascity/pull/8478). A live city on that
build still crosses session identities when two sessions start in the same rig
workspace at once
([#8934](https://github.com/gastownhall/gascity/issues/8934)), so treat rig
dispatch on herdr as unvalidated.

That is the reason to pin. The tests that drive a real herdr binary are opt-in
(`make test-herdr-live`); the default suite runs against a fake, so a change on
herdr's side cannot fail the build. After a herdr upgrade, run
`make test-herdr-live` and then put a session through a full work cycle before
trusting it.

## Enabling herdr

`herdr` is selected with the same runtime selector used for every other
backend. That selector is city-wide (`[session] provider`) or, for a one-off
run, process-wide (`GC_SESSION`); herdr cannot be selected for individual
agents.

### City default

Set the session provider in `city.toml`:

```toml
[session]
provider = "herdr"
```

Every agent the city starts runs under herdr, except agents on the ACP transport
(whether pinned `session = "acp"` or because their provider defaults to ACP),
which route to the separate ACP backend instead (see below).

### Per-agent / per-rig

herdr cannot be selected for individual agents. The runtime backend is chosen
city-wide by `[session] provider` (above) or process-wide by `GC_SESSION`
(below); no patch puts an agent onto herdr when the city default is something
else.

The per-agent patch field is `session`, but it selects a **transport**, not a
backend. It accepts only `acp`, `tmux`, or omission (`IsValidSessionTransport`
in `internal/config/provider.go`), so `session = "herdr"` never selects the
herdr runtime. Config validation flags it as a warning:

```text
agent "dog-1": session "herdr" is not a valid session transport (use "acp", "tmux", or omit)
```

Under a herdr city, the transport router (`internal/runtime/auto`) sends only
ACP-registered sessions to the separate ACP backend and routes everything else
to the city's base provider, which is herdr. Two consequences follow:

- `session = "acp"` (or a provider that defaults to ACP) moves that agent off
  herdr, onto the ACP backend. It is the one per-agent lever that changes which
  backend an agent runs on.
- `session = "tmux"` does not keep an agent on tmux. The herdr provider does not
  implement the transport-capability check, so the pin is neither honored nor
  rejected; the agent falls back to the base provider and runs on herdr. To put
  an agent on tmux, the whole city (or process) must default to tmux.

### Environment (one-off)

For a quick local trial without editing config, export the selector:

```bash
export GC_SESSION=herdr
gc start <city>
```

`GC_SESSION` overrides the effective provider name for that process, the same
way it selects `exec:<script>` or any other backend.

## Piloting safely

herdr is opt-in, and the backend is a whole-city choice, so you pilot it by
scoping which city runs on herdr, not by pinning individual agents. Recommended
path:

1. **Try it per-process on a scratch city.** Select herdr with the environment
   variable on a throwaway city, so nothing is committed and your real city is
   untouched:

   ```bash
   GC_SESSION=herdr gc start <scratch-city>
   ```

   Every agent in that process runs under herdr, except agents on the ACP
   transport (whether pinned `session = "acp"` or because their provider
   defaults to ACP), which still route to the separate ACP backend. Watch it
   through a normal work cycle.

2. **Promote to the scratch city's default.** Once the per-process trial looks
   good, set the default in that city's `city.toml` and run it end to end:

   ```toml
   [session]
   provider = "herdr"
   ```

3. **Widen** to your real city by flipping its `[session] provider` to
   `"herdr"`, once the scratch city has been stable across several work cycles.
   The switch is city-wide with no way to move agents over one at a time, so
   keep any city you are not ready to migrate on the tmux default.

## Applying and verifying

- Reload or restart the city to apply a selector change (`gc reload`, or restart
  the city). Agents launched after the switch run under herdr; already-running
  sessions keep their current backend until they next restart.
- Confirm the effective selector with `gc config show` (the `[session]`
  `provider` value, plus any agent `session` overrides).
- Once agents are on herdr, their workspaces and tabs are visible through
  herdr's own UI (`herdr` lists the per-rig/town workspaces and per-agent tabs).

## Server restarts

When herdr's server restarts, it restores each session's panes as new
interactive shells: layout and working directories come back, running commands
do not, and public pane numbers may change.

When gc binds a shell-mode pane (a raw command or a bare shell), it records
which process owns the pane's root. gc counts the pane as the session only
while that process is still the root, so a restored shell reads as not running
and the next start replaces it. A binding made before this behavior shipped has
no recorded owner and keeps being treated as running until its session
restarts, so restart sessions after upgrading to get the protection.

When gc cannot read the owner, it leaves the pane alone and defers the start
rather than guess. gc also reaps the herdr server process it starts, so a
restarted server leaves no defunct process behind.

## What is not wired yet

**The controller does not consume herdr's session-event stream.** herdr pushes
session events and the provider implements the stream
(`runtime.SessionEventProvider`), but the only consumer today is the provider's
own activity reporting. The reconciler discovers session state on its periodic
pass, so a session that goes away is noticed on the next pass rather than when the
event arrives. That costs latency rather than correctness, because each pass reads
live state rather than trusting an event. The delay is bounded by the reconcile
interval only while the controller keeps up: ticks run one at a time, so a busy
controller stretches it. That is the thing to watch during a pilot.

## Shell environment

An operator's login shell can load rc files and share its command history with every agent a pane starts. gc starts its own herdr server with `SHELL=/bin/sh` and `ENV` removed, and keeps `SHELL` and `ENV` out of the per-pane environment, so each pane boots a bare `/bin/sh` that reads no startup files and writes no history.

Before an agent launches, gc types one restoration line into its pane:

```sh
unset HISTFILE; export SHELL='/usr/bin/zsh'; export ENV='/home/me/.shrc'
```

The values come from the agent's configured environment, else from the environment gc itself runs in. A session whose pane shell is the session also runs `exec` on that shell. The line is visible in the pane's scrollback, so it carries `SHELL` and `ENV` only, never a secret. A value containing a line break or NUL stops the start.

- **Running servers keep their old environment.** A server started before this change still loads the operator's shell until it is replaced, which stops every agent in its session.
- **herdr's `terminal.default_shell` setting overrides `SHELL`.** If you set it, panes use that shell regardless.
- **Panes you create by hand** in a gc-owned server also start `/bin/sh`.

## Layout

Within the single per-city herdr session-server, gc places agents so the
workspace/tab structure mirrors the town:

- **One workspace per rig**, plus one for the town (mayor and town-level
  agents), named for the city. This holds under the default
  `session_template` (`{{.Agent}}`) too, where a town-level runtime name
  carries no city prefix.
- **One tab per agent.** Rig polecats land in their rig's workspace as
  `polecat-<themed-name>` tabs; the placement is display-only and does not
  change agent identity.

See `internal/runtime/herdr-provider-design.md` in the source tree for the
provider's design notes, capabilities, and pilot rationale.
