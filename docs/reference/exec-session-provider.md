---
title: "Exec Session Provider"
---

Gas City's exec session provider delegates each `runtime.Provider` operation
to a user-supplied script. This allows any terminal multiplexer or process
manager to be used as a session backend without writing Go code.

## Usage

Set the `GC_SESSION` environment variable to `exec:<script>`:

```bash
# Absolute path
export GC_SESSION=exec:/path/to/gc-session-screen

# PATH lookup
export GC_SESSION=exec:gc-session-screen
```

Prefer an absolute path. A PATH lookup resolves in each gc process's own
environment, so the supervisor, `gc start` and a cron job can run different
files under one name, and reconciler v2's admission (see
[observe.v1](#observev1-reconciler-v2)) reads the handshake of the file the
deciding process resolves.

## Pack-Declared Runtimes

A pack can ship (or install) a runtime executable and bind it to a
selection name in `pack.toml`:

```toml
[runtimes.cloudflare]
command = "scripts/gc-runtime-cloudflare"   # pack-relative, or PATH name
protocol = 0
```

City composition registers the name into the runtime selection
registry, so `city.toml` selects it like a builtin:

```toml
[session]
provider = "cloudflare"
```

Rules:

- A `command` containing a path separator resolves relative to the pack
  directory; a bare name resolves on PATH at session start.
- `protocol` declares the RPP version the executable speaks (version 0
  is the only version today); any other value fails composition.
- Name collisions with builtin runtimes or other packs are composition
  errors — no silent shadowing. Identical re-declarations of the same
  pack reached through a diamond import graph dedupe.
- The `pack-runtimes` doctor check verifies each declared executable is
  installed and that its RPP handshake works. An executable with no
  `protocol` op is the version-0 floor and passes; a present-but-broken
  handshake fails.
- Config reload enforces the same registration rules, and rebuilds the
  session provider when the declaration behind the selected name changes
  (the executable binding is fixed at provider construction).
- `gc runtime check <name>` and `gc runtime conformance <name>` both
  resolve the declared name and run against the pack's executable:
  `check` is the smoke test, `conformance` the full requirement-coded
  suite.

## Calling Convention

The script receives the operation name as its first argument:

```
<script> <operation> <session-name> [args...]
```

No shell invocation — the script is exec'd directly.

## Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Success |
| 1 | Failure (stderr contains error message) |
| 2 | Unknown operation (treated as success — forward compatible). From `start`, and from an operation the script declares, it is not success; see below. |
| 66 | `program-status`: the pack holds no session under the name, whether or not the script is v2-ready. A held box whose program exited instead answers exit 0 with `"exited": true`. `peek` from a v2-ready script, one that declares `observe.v1` and `report-attachment`: no screen. Nothing holds a screen for the name, either no box or a dead box whose screen is gone. See [`peek` under observe.v1](#peek-name-lines-under-observev1). From a script that is not v2-ready, 66 from `peek` is an ordinary failure. On every other operation, whether or not the script is v2-ready, 66 is an ordinary failure. |
| 75 | `start` only: temporary failure (`EX_TEMPFAIL`). The endpoint the agent launches against is at capacity or unavailable, so the start is retryable and not specific to this session. Gas City still tears the box down. On any other operation 75 is an ordinary failure. |
| 80 | `nudge`, `send-keys`, `interrupt` and `clear-scrollback` only, from a script that declares `input-outcome`: the input was not delivered, and stdout carries exactly one outcome line naming why. See [Typed input outcomes](#typed-input-outcomes-input-outcome). To a Gas City that does not read the token, and on any other operation, 80 is an ordinary failure. |

Exit code 2 is the forward-compatibility mechanism. When Gas City adds new
operations in the future, old scripts return exit 2 and the provider treats
it as a no-op success. Scripts only need to implement the operations they
care about. An operation a script declares in its
[handshake](#protocol-handshake-protocol) cannot be unknown, so declared
operations do not read exit 2 as success: under `proc.exec`, `exec` returns it
as the command's own exit code, and under `proc.provision`, `proc.launch`,
`report-attachment` and `server-lifecycle`, `provision`, `launch`,
`is-attached` and `server-stop` report it as a failure, and under
`input-outcome` so do the four driving operations.
A declared `program-status` also treats exit 2 as failure.
`start` cannot be unknown either, so its exit 2 (for example a helper's
`grep` or `jq` exit status escaping a `set -e` script) is a failed start.
Under `carrier.ops`, the five driving operations (`nudge`, `peek`,
`send-keys`, `interrupt` and `clear-scrollback`) cannot be unknown either:
gc has no other way to drive the script's sessions, so their exit 2 is a
failure.

## Cancellation

Each invocation runs in its own process group. When an operation is canceled
(its timeout expires, or Gas City abandons the call), the script is stopped in
two steps:

| Step | Signal | Sent to | What the script should do |
|------|--------|---------|---------------------------|
| 1 | `SIGTERM` | the whole process group (the script and any foreground child) | Roll back anything this invocation created, then exit |
| 2 | `SIGKILL` | the script, after a 2-second grace period | Nothing; it cannot be caught |

A canceled call is reported as canceled whatever the script's exit code, so a
`TERM` handler may exit with any status, including 2.

Trap `TERM` (or `EXIT`, which bash also runs when `TERM` ends the script) to
clean up. `SIGINT` is not sent: a script that traps only `INT` gets no chance
to roll back. Keep the rollback inside the grace period; prefer one bounded
step (for example `docker rm -f <id>`) over a graceful stop that waits out its
own timeout.

```bash
created=$(my-backend create "$name")
trap 'my-backend remove "$created"' EXIT   # runs on failure, on exit, and on SIGTERM
trap 'exit 143' TERM                       # turn SIGTERM into an ordinary exit
my-backend wait-ready "$created"
trap - EXIT TERM                           # startup succeeded; keep the session
```

Each call has a deadline. `start`, `provision` and `launch` get 120 seconds, `attach`
none (it holds your terminal), and `watch-startup` runs only while gc clears
startup dialogs. Every other operation gets 30 seconds, and a caller can
cancel a call sooner. Two operations are stopped differently from the steps
above: a canceled `exec` or `watch-startup` call is killed outright, with
`SIGKILL` to the script process and no `SIGTERM` first.

## Operations

| Operation | Invocation | Stdin | Stdout |
|-----------|-----------|-------|--------|
| `start` | `script start <name>` | JSON config | — |
| `stop` | `script stop <name>` | — | — |
| `interrupt` | `script interrupt <name>` | — | — |
| `send-keys` | `script send-keys <name> <keys...>` | — | — |
| `clear-scrollback` | `script clear-scrollback <name>` | — | — |
| `is-running` | `script is-running <name>` | — | `true` or `false` |
| `attach` | `script attach <name>` | tty passthrough | tty passthrough |
| `process-alive` | `script process-alive <name>` | process names (1/line) | `true` or `false` |
| `nudge` | `script nudge <name>` | message text | — |
| `set-meta` | `script set-meta <name> <key>` | value on stdin | — |
| `get-meta` | `script get-meta <name> <key>` | — | value (empty = not set) |
| `remove-meta` | `script remove-meta <name> <key>` | — | — |
| `peek` | `script peek <name> <lines>` | — | captured text |
| `list-running` | `script list-running <prefix>` | — | one name per line |
| `get-last-activity` | `script get-last-activity <name>` | — | RFC3339 or empty |
| `protocol` | `script protocol` | — | handshake JSON (see below) |
| `is-attached` | `script is-attached <name>` | — | `true` or `false` |
| `exec` | `script exec <name>` | command | combined output (op exit == command exit) |
| `provision` | `script provision <name>` | JSON config | — |
| `launch` | `script launch <name>` | JSON config | — (under `fresh_only`: starts the agent in a box with none, exit 73 when an agent runs) |
| `observe` | `script observe <name>` | process names (1/line) | one JSON object (see [observe.v1](#observev1-reconciler-v2)) |
| `inventory` | `script inventory` | — | one JSON object (see [observe.v1](#observev1-reconciler-v2)) |
| `kill-object` | `script kill-object <name>` | JSON request | `killed`, `gone`, `renamed`, `live` or `changed` |
| `program-status` | `script program-status <name>` | none | one JSON object, see [Program status](#program-status-program-status) |
| `server-stop` | `script server-stop` | — | — (see [Server teardown](#server-teardown-server-lifecycle)) |

**Box without agent (the un-weld).** `provision` is `start` MINUS the agent
launch: it creates/prepares the box (PreStart, SessionSetup, SessionSetupScript,
SessionLive — every box step `start` runs EXCEPT spawning the agent in tmux) and
returns. The orchestrator then launches the agent itself, so a launch-only
config change relaunches the agent in the warm box instead of reprovisioning
(B2.3). A pack opts in by declaring `proc.provision` and a way to launch:

- `proc.launch`: the orchestrator runs the `launch` operation, with the start
  config `provision` received on stdin. `launch` starts the config's `command`
  in the prepared box, with its `env` and `work_dir`, and exits 0 once the
  agent process runs. Without `fresh_only`, it replaces an agent already
  running in the box; with `fresh_only`, it starts the agent in a box with
  none (the box `provision` just prepared, which is how every fresh start
  launches) and a running agent is exit 73. It types nothing: no `nudge` and
  no dialog keys. A pack without tmux in its box should also declare
  `carrier.ops`: under the default carrier gc still answers startup dialogs
  and types the first turn with tmux over `exec` (the agent must run in tmux
  `main`), and falls back to the dedicated ops only when `exec` is
  unimplemented (exit 2).
- `proc.exec`, with the default tmux carrier: the orchestrator exec-s `tmux
  new-session` / `respawn-pane -k` over the `exec` op.

Without either, or with `carrier.ops` and only `proc.exec`, the welded `start`
op provisions and launches, and the orchestrator issues no `provision` or
separate launch. The ops are gated by the `RPP-PROVISION-001` to `005`
conformance requirements (`002` to `004` only for `proc.launch`, `005` only
for a pack that un-welds start). `gc runtime check` smoke-tests the un-welded
start in a private city of its own: `provision` exits 0 and leaves
`is-running` false, and under `proc.launch` a `launch` into that box exits 0
with `is-running` true and a `fresh_only` launch over the running agent exits
73.

**The first turn on the un-welded path.** `provision` runs before any agent
exists and `launch` types nothing, so the orchestrator delivers the start
config's `nudge` itself, and leaves it out of the config it sends to
`provision` and `launch`. The start never types it. After the launch the
orchestrator publishes the ready prompt, answers startup dialogs and, under
`fs.host`, runs `session_setup` on the host. The start then ends, and the
first turn waits in the session's nudge queue as the user's submit. The
queue delivers it through the path every later nudge takes (see [Startup
Hints](#startup-hints)), once the session takes input:

- With `idle-boundary` declared, the queue's own readiness gate decides when
  the session takes input.
- Without it, the queue sends the turn no earlier than `ready_delay_ms` after
  the start's dialog pass ends. On a pack with neither an idle boundary nor
  an activity clock (`report-activity`), the queue cannot see the session go
  quiet, so the turn can wait for its starvation bypass, up to 2 minutes
  past that floor.

The turn is bound to the launch that produced it, and the queue keeps it
first:

| Rule | What the queue does |
|---|---|
| Identity | Right after the launch, the orchestrator writes the launch's `GC_RUNTIME_EPOCH`, `GC_CONTINUATION_EPOCH` and then `GC_INSTANCE_TOKEN` with `set-meta`, all within one operation timeout. A key the start config does not carry keeps the box's value. A failed write is read back with `get-meta`. If the box already holds the value, as it does for a key `provision` seeded, the writes go on. Otherwise the launch fails, and the start or relaunch with it, so no first turn is queued for a launch the queue could not tell apart: a failed start is torn down like any failed launch, and a failed relaunch falls back to a restart. A `set-meta` that exits 2 (no metadata store) is not read back and fails the launch the same way. Nothing is removed. The queue reads the keys back with `get-meta` to tell which launch runs now. |
| Delivery | The turn goes only to the launch that produced it, alone, and before every other queued item of the session. The send is fenced to that launch when the pack declares `input-fence`. |
| Replacement | When another launch replaces the session first, the old turn is dropped (`stale-launch`) and the new launch's own turn goes instead. |
| Ordering | Reminders queued earlier, and messages sent to the session while its turn is still queued, wait behind the turn. |
| Unreadable identity | While `get-meta` cannot answer the token, the queue neither sends nor drops the turn, and the session's other queued items wait behind it, until the read answers or the turn expires (24 hours). `gc nudge drop` removes it. |

A script that un-welds start must therefore implement `set-meta`, `get-meta`
and `remove-meta` for every box. For such a script, exit 2 from one of them
is a missing store, not an unknown op: conformance fails the metadata
requirements on it, as it does under `observe.v1`, `gc runtime check` fails
its metadata round-trip rather than skipping it, and `RPP-PROVISION-005`
checks that `get-meta` answers the identity keys `set-meta` stored after the
launch. The orchestrator reports such an exit 2 as a missing store too, and
from `set-meta` it fails the launch, as the Identity rule says. A script
without a metadata store therefore cannot start an agent on this path: its
first turn could be bound to no launch, so messages sent to the session
would reach the agent ahead of it.

The queue reads the answer as the [typed input
outcomes](#typed-input-outcomes-input-outcome) say: delivered and
`delivered_unobserved` are final, a refusal (`busy`, `pending_interaction`,
`rejected`, `not_sent`, `unavailable`) typed nothing and is retried, and the
turn is acked once. `unconfirmed` (the submit may or may not have taken) is
retried too, so delivery is at least once: a turn answered `unconfirmed` can
be typed twice.

Because the turn is queued, no start deadline can cut it off or lose it, for
example to a slow host `session_setup`. The cost is latency: the turn lands
after the start returns, on the queue's next delivery pass, not inside the
start as the tmux provider's startup nudge does. Under the supervisor's
nudge dispatcher, a turn not yet due when it is queued waits for the
dispatcher's next tick. An agent that dies during startup is found by the
orchestrator's liveness checks like any other dead session; the next start's
launch then drops its turn. Until the start returns, the turn is held only
in the orchestrator's memory, so an orchestrator restart in that window
loses it, as it would lose a turn typed inside the start.

A pack that cannot fence input (`carrier.ops`, or no `input-fence`) has its
turn checked against the live launch just before the send, not at the
keystroke. A replacement launch that starts in that window can still receive
the old launch's turn.

Known limits of the first turn on the un-welded path:

- On a warm relaunch, from the moment the new agent starts until the
  orchestrator writes its identity, `get-meta` still answers the replaced
  launch. On a pack that cannot fence, a first turn of the replaced launch
  that is still queued can be typed into the new agent in that window.
  A `fresh_only` start has no such window: `provision` seeds the new
  launch's identity before the box is visible (rule 5 of
  [observe.v1](#observev1-reconciler-v2)).
- A failed identity write fails a warm relaunch after its new agent has
  started. Until the restart that follows replaces that agent, `get-meta`
  can still answer the replaced launch's token, possibly with the new
  launch's counters, so the window above lasts until then.
- A send that may only reach a live session (the conversation lane's
  message op, a mail or sling notice) is reported undelivered until the
  first turn is delivered, and the answer does not say that a first turn
  is waiting.
- If the queue or the session's record cannot be read, such a send is
  reported undelivered as if a first turn were waiting.
- When the conversation lane does not deliver messages
  (`[ops] authoritative` does not list `message`), and for a session no
  lane serves, the orchestrator's reminders are typed with the provider's
  `nudge` directly and do not wait behind a queued first turn: the claim,
  continuation and execution backstops, the warm-bind claim nudge, the
  drain reminder and the work ladder's direct delivery. A backstop's first
  reminder comes 90 seconds after it first sees the seat's claim, so a
  claim reminder can reach the agent before a first turn that is still
  waiting out `ready_delay_ms` and the starvation bypass.
- A script whose `get-meta` exits 2 although its `set-meta` stored the
  launch's identity, against the metadata requirement above, gets no
  binding: its first turn is queued as a plain submit, the rules in the
  table do not apply to it, and a message sent to the session can reach
  the agent ahead of it.

**The connection primitive (slim RPP).** `exec` is the connection op
(`RPP-CONN-001`). It is optional; conformance checks output and command exit
codes when implemented. Runtimes declaring `env.*` capabilities need it.

Without a carrier declaration, gc tries tmux over `exec` first, even without
`proc.exec`. Dedicated-op fallback happens only when `exec` exits 2 and
`proc.exec` is undeclared. Declared `proc.exec` makes exit 2 the command's own
exit code, never a fallback signal.

Declare `carrier.ops` to select the existing `nudge`, `peek`, `send-keys`,
`interrupt` and `clear-scrollback` ops directly, without tmux. All five are
required for this carrier, so an exit 2 from one fails like any other
non-zero exit: a nudge the script never delivered is not reported delivered,
and a missing `peek` is not read as an empty screen. `gc runtime check`
exercises all five and fails unsupported or broken ops. `gc runtime
conformance` checks only the `peek` read under `idle-boundary`, not the other
four driving ops. With `idle-boundary`, both checkers also require the
[ready-prompt store](#idle-sleep). `watch-startup` stays a dedicated streaming
op for either carrier.

### Protocol Handshake (`protocol`)

The `protocol` operation declares which Runtime Provider Protocol version
the script speaks and which optional capabilities it implements:

```json
{"version": 0, "capabilities": ["report-attachment", "report-activity"], "locality": "local"}
```

`locality` is optional: `"local"` says the script's boxes run on gc's own
host. Absent, or any other value, reads as remote. A container on gc's host
is local too; that its boxes also share gc's filesystem and user is what
`fs.host` adds (see [Host filesystem (`fs.host`)](#host-filesystem-fshost)).
A script that declares `"local"` receives the controller's Beads Cloud
credential settings unchanged, a raw `BEADS_HTTP_TOKEN` included (see
[Session environment](#session-environment)).

Scripts that do not implement `protocol` (exit 2) are treated as version 0
with no optional capabilities — every pre-handshake script remains valid.
Unknown capability strings are ignored, so scripts may declare
capabilities for newer Gas City versions without breaking older ones.
Malformed handshake JSON is an error: capability probes fall back to the
no-capability behavior and the failure is reported by conformance and
doctor checks.

Capabilities:

| Capability | Effect |
|------------|--------|
| `report-attachment` | `is-attached <name>` is called and trusted; without it, sessions always read as detached and `is-attached` is never invoked. Because the op is declared, its exit 2 is a failure like any other non-zero exit, not the "unknown op" sentinel. Also required for full idle sleep (see [Idle sleep](#idle-sleep)). |
| `report-activity` | `get-last-activity <name>` results are treated as meaningful for idle/health decisions. Report the time of the agent's last output. For a tmux-in-box runtime that is the newest `#{window_activity}` of the session's windows: `#{session_activity}` does not advance while no client is attached. Also required for full idle sleep. |
| `proc.exec` | The `exec` op's process exit code carries the in-box command's exit code, so an exec-op exit of 2 is read as the command's own exit 2 rather than the "unknown op" sentinel (`ErrExecUnsupported`). Does not select the carrier. Without `carrier.ops`, gc always tries tmux over `exec` first. Required for the default tmux carrier's full idle sleep. |
| `carrier.ops` | Selects the five required dedicated driving ops, with no tmux commands; an exit 2 from one is a failure. Start stays welded with `proc.provision` unless the script also declares `proc.launch`. Fenced input is refused, even with `input-fence`. With `idle-boundary`, the script also keeps each session's ready prompt with `set-meta` and `get-meta` (see [Idle sleep](#idle-sleep)). No token means the tmux-first default; unknown tokens are ignored. |
| `idle-boundary` | Declares that the selected carrier can answer `Peek`. Full idle sleep also needs `report-activity`, `report-attachment` and either `carrier.ops` or the default carrier's `proc.exec`. `RPP-CONN-002` checks tmux main and capture over `exec` for the default carrier; for `carrier.ops`, it checks `is-running`, `peek <name> 120` showing the started agent's command line or output, and that `set-meta` and `get-meta` round-trip a non-default ready prompt byte for byte, which `gc runtime check` requires too. Neither probe classifies the ready prompt. |
| `input-fence` | With `proc.exec` and without `carrier.ops`, declares that the box's tmux can hold an input fence, so gc sends nudges, keys and interrupts only to the agent incarnation they are meant for (see [Fenced input over `exec`](#fenced-input-over-exec)). Without it, gc touches no fence in the box, and a fenced request to the runtime is refused (`ErrInputFenceUnsupported`); unfenced input is unaffected. |
| `proc.provision` | The script implements the box-without-agent `provision` op (see Operations), so the orchestrator provisions the box, then launches the agent and queues its first turn itself. Also requires a way to launch: `proc.launch`, or `proc.exec` with the default tmux carrier. Without one, `start` provisions and launches in one op. |
| `proc.launch` | The script implements the `launch` op (see Operations), which starts the agent in the box `provision` prepared, replacing a running one unless `fresh_only`, and types nothing. With `proc.provision`, the orchestrator launches through it instead of sending tmux launch argv over `exec`. A pack without tmux in its box declares `carrier.ops` too, since the default carrier still answers dialogs and types the first turn with tmux over `exec`. Without `proc.provision` it has no effect. |
| `proc.stream` | Reserved (connection-plane family, parallel to `env.*`): declares the persistent bidirectional `stream` connection op (ACP over a stream, tmux pipe-pane). Sets `CanStream`. The `stream` op and its capability-gated conformance entry land with the connection rewrite. |
| `tty.attach` | Reserved: declares an interactive PTY `attach` connection op. Sets `CanAttachTTY`. |
| `observe.v1` | The script keeps the observe.v1 profile reconciler v2 reads: the `observe`, `inventory` and `kill-object` ops, `fresh_only` starts and strict exits (see [observe.v1](#observev1-reconciler-v2)). With `report-attachment`, the script is v2-ready. |
| `program-status` | The script answers the session's own agent-program root record through `program-status <name>`. It forwards the terminal's state word unchanged and never supplies a root it cannot attribute to that program. Gives no idle boundary by itself. |
| `server-lifecycle` | The script owns a server its boxes run under and implements `server-stop`, which gc runs after it stops the city's sessions, at `gc stop` and at the orchestrator's shutdown (see [Server teardown](#server-teardown-server-lifecycle) for when). Without it, gc sends no `server-stop`. |
| `fs.host` | With `"locality": "local"` only: the script's boxes run on gc's host as gc's user, with gc's view of the filesystem, so `work_dir`, `HOME` and transcript paths name the same files inside the box. gc then stages the work dir, runs `pre_start` before `start` and `session_setup` after it on the host itself, leaves that work out of the start config, reads the agent's transcripts for turns, on a v2-ready script reaps a session's leftover processes from its process table, and admits skills and MCP for the runtime (see [Host filesystem (`fs.host`)](#host-filesystem-fshost)). Without `"locality": "local"` it is ignored. |
| `input-outcome` | The four driving operations (`nudge`, `send-keys`, `interrupt`, `clear-scrollback`) answer with a typed outcome: exit 0 when the input was delivered, exit 80 with one outcome line otherwise (see [Typed input outcomes](#typed-input-outcomes-input-outcome)). Their exit 2 is then a failure. It changes what gc reads from the dedicated operations, so it has no effect on input the default tmux carrier delivers over `exec`. |
| `conformance-faults` | Conformance only: under `GC_RPP_FAULT=unavailable` the script's backend calls fail, so `observe`, `inventory` and `is-attached` take their real failure path and `gc runtime conformance` can check a fault reads unknown. Inject at the backend call (for example, shadow the backend's CLI with a shell function that fails), not with an early exit: an early exit hides an op that swallows a failed backend read. A script that declares `input-outcome` also honors `GC_RPP_FAULT=blocked`, `lose_reply`, `hold_send` and `dead` (see [Typed input outcomes](#typed-input-outcomes-input-outcome)). |
| `city-scoped` | Conformance only: the script scopes its boxes by `GC_EXEC_CITY_PATH`, which `gc runtime conformance` then checks. |

A successful handshake is cached for the provider's life. A failed one is
cached for 30 seconds, then retried, so a transient failure does not leave
the script on the no-capability floor until gc restarts. Before the first
successful handshake, gc retains tmux-first behavior. A non-tmux pack with a
broken handshake can therefore receive tmux text through a generic `exec`
until a retry selects `carrier.ops`. Both checkers report the broken
handshake. A first driving call can read `protocol` before `exec`, even
if the provider has not started a session.

### Idle sleep

An idle sandbox still costs money and capacity. With a `[session_sleep]`
policy (or an agent's `sleep_after_idle`), the orchestrator stops a session
that has been idle long enough and starts it again when work, a nudge, or an
attach arrives. Which sessions a script-backed runtime can put to sleep
depends on its handshake:

| Handshake declares | `sleep_capability` | What sleeps |
|---|---|---|
| `report-activity`, `report-attachment`, `proc.exec` **and** `idle-boundary` | `full` | Every session class, interactive ones included. |
| `report-activity`, `report-attachment`, `carrier.ops` and `idle-boundary` | `full` | Every session class, through `peek` rather than tmux. The script must also keep each session's ready prompt with `set-meta` and `get-meta` (see below). |
| anything less (or no handshake) | `timed_only` | Non-interactive sessions only. An interactive policy resolves to `off` with `sleep_policy_adjustment_reason = interactive_capability_insufficient`. |

`full` needs a safe idle boundary, so an interactive session is never stopped
in the middle of a turn. A runtime with a full idle boundary must:

- **Show the agent's screen.** The default carrier reads tmux session `main`
  over `exec` with `tmux capture-pane -t main -p -S -120`. `carrier.ops`
  reads `peek <name> 120` under the wait's context. It treats the
  session as idle after two consecutive captures, 200 ms apart, that show the
  agent's ready prompt (`ready_prompt_prefix`, default `❯ `) and no busy
  indicator such as `esc to interrupt`. This is the same check a local tmux
  session gets.
- **Answer `is-attached` honestly.** Print `false` and exit 0 for a session
  that does not exist. Exit non-zero only when you cannot tell; any non-zero
  exit, 2 included, keeps the session awake.
- **Treat `stop` as the sleep.** Sleeping a session calls `stop`, and waking it
  calls `start`. Anything the runtime keeps only inside the box, such as the
  agent's conversation, is lost across a sleep unless `stop` preserves it.

Each capture is a full round trip to the box, so the orchestrator gives one
idle check 5 s, not the 1 s a local tmux session gets. Two captures and the
pause between them fit in 5 s when each capture finishes in under 2.4 s. A
check in a process that has not yet remembered the session's ready prompt
(see below) first reads it from the box within the same 5 s, so that check
needs three round trips, each under 1.6 s. Every check needs the read while
`GC_READY_PROMPT_PREFIX` is absent from the session. Treat 2.4 s and 1.6 s as
limits, not targets: a capture that ends exactly at the 5 s mark does not
count. A slower check fails closed: the session stays awake, and the check
runs again on the next orchestrator tick.

With `program-status` declared and the switch on, each idle observation first
reads status fresh, outside the inventory pass and cache, under a 1-second
sub-bound. Only a deciding reading uses the shared idle-verdict rules. An
input boundary counts idle; a live working or blocked root counts busy.
The hold uses `Since` alone, with no extra activity op. An indeterminate
reading falls back to the screen for that observation. A failed or timed-out
status read falls back to the screen for the rest of the wait. Shadow and
off send no status op during the wait.

Two consecutive idles must come from the same reader. Changing readers
restarts the count; repeated flapping can time out even with an idle screen.
The ready-prompt read still runs first within the same hard deadline.
`program-status` alone changes neither the idle-boundary gate nor
`sleep_capability`.

For the 5-second budget, R is the prompt read, S a status read, P a screen
read and each pause is 0.2 seconds. Figures are break-even ceilings for
uniform successful round trips x; each status read also has its own 1-second
sub-bound. An observation ending at the deadline never counts.

| Sequence | Cost | x with R | x without R |
| --- | --- | --- | --- |
| Pane only | R + 2P + 0.2 | `<1.6s` | `<2.4s` |
| Status idle twice | R + 2S + 0.2 | `<1.6s` | `<2.4s` |
| Status idle, fast failure, two pane idles | R + 2S + 2P + 0.4 | `<0.92s` | `<1.15s` |
| Status idle, 1s failure, two pane idles | R + S + 1 + 2P + 0.4 | `<0.9s` | `<1.2s` |
| Status idle, then two indeterminate reads with pane idle | R + 3S + 2P + 0.4 | `<0.767s` | `<0.92s` |
| Two indeterminate reads with pane idle | R + 2S + 2P + 0.2 | `<0.96s` | `<1.2s` |
| First status hangs 1s, then pane only | R + 1 + 2P + 0.2 | `<1.27s` | `<1.9s` |

For `carrier.ops`, after `start` the orchestrator publishes the effective
prompt using `set-meta <name> GC_READY_PROMPT_PREFIX` with the prefix on
stdin. Another provider instance recovers it with `get-meta` under the wait's
deadline. A missing key or failed read uses the default without caching, so
the next wait retries. Publication is best effort and retried only on the
next start; a failed `set-meta` is reported on the orchestrator's stderr.
Pack metadata may outlive `stop`. If a new start's `set-meta`
fails, another provider instance can recover the previous incarnation's
prompt. Packs should drop session metadata on `stop` to prevent stale prompt
recovery. Trailing newlines and a trailing carriage return are trimmed from
metadata, so prefixes ending in either cannot be recovered.

A `carrier.ops` script that declares `idle-boundary` must therefore implement
`set-meta` and `get-meta`, and `get-meta` must answer the stored prompt byte
for byte, non-ASCII characters and a trailing space included (gc trims only
the trailing newlines and carriage returns above). Without them,
every gc process that did not start the session, such as a restarted
orchestrator or a `gc` command, looks for the default prompt, so a session
whose agent shows another prompt never reads as idle there, although the
runtime reports `full`. `gc runtime check` (`capability carrier.ops:
ready-prompt metadata`) and `gc runtime conformance` (`RPP-CONN-002`) store a
non-default prompt and fail a script whose store does not return it. An
unimplemented `set-meta` (exit 2) on a script that is not v2-ready reads as
success at the orchestrator, like any unknown operation, so only the checkers
catch it.

For the default carrier, once the agent's tmux session exists, the orchestrator stores the session's
`ready_prompt_prefix` in that session's environment as
`GC_READY_PROMPT_PREFIX` (`tmux -u set-environment -t main`; a blank prefix
stores the default prompt, `❯ `), as local tmux sessions do. A process that
did not start the session, such as a restarted orchestrator or a `gc` command
that cannot reach the API, reads it back with `tmux -u show-environment -t
main` and then remembers it. Like local tmux, gc passes `-u` to these
commands, so the prompt survives an exec environment without a UTF-8 locale.
Do not clear the `main` session's environment. While the read fails or the
variable is absent, that process looks for the default prompt and reads again
on its next wait. The variable is absent when storing it failed (gc does not
retry; the next start stores it again) and for a session started by an older
gc. A session whose agent shows another prompt then never reads as idle. It
stays awake, and every wait for its idle boundary runs to its timeout:
interrupting it (`interrupt_now`) can restart the session, and stopping a turn
reports an error.

A script written before `idle-boundary` existed, which declares only the
first three, gets `timed_only` until it adds `idle-boundary`: its interactive
sessions stop sleeping, and gc stops waiting for its idle boundary. A
wait-idle nudge is queued instead of delivered at the boundary, and
`interrupt_now` and stopping a turn get no idle wait. Non-interactive sleep,
attachment and `exec` are unchanged. gc no longer reads the first three as
proof that the box runs tmux, because a runtime without tmux declares them
too. `gc runtime check` warns about a script in this state.

The `is-attached` rule above applies to every runtime that declares
`report-attachment`, even without the other capabilities. gc runs the op
directly and treats any non-zero exit, including 2, as "attached": the session
stays awake and destructive actions on it are held.

```toml
[session_sleep]
interactive_resume = "10m"   # interactive sessions: needs sleep_capability = full
noninteractive = "60s"
```

### Fenced input over `exec`

A `carrier.ops` runtime takes no fenced input, even if it declares
`proc.exec` and `input-fence`. Fenced nudges, keys, interrupts and dialog
dismissal refuse before sending any op. Unfenced input is unaffected.

A runtime using the default carrier that declares both `proc.exec` and `input-fence` takes fenced
input: gc sends a nudge, keys or an interrupt only to the agent incarnation it
is meant for. The fence is the pane option `@gc_fence` on the agent pane of
the in-box tmux session `main`, and gc manages it over `exec`. Declare
`input-fence` only for a runtime that:

- **Runs tmux 3.0 or later in the box.** gc sets and clears the fence with
  `set-option -p` (pane options), which older tmux rejects. With older tmux
  every `start` fails and the box is torn down, and a separable launch fails
  as a whole, because gc appends the fence command to the launch's own tmux
  command list.
- **Has the `main` session when `start` returns.** gc publishes the fence
  right after `start`. A publish that fails fails the start and tears the box
  down, unless the box was running before the attempt.
- **Provides `sh` in the box.** gc reads the fence, sends guarded input and
  loads nudge text into a tmux buffer through short `sh -c` scripts.

A runtime that declares `proc.exec` without `input-fence` starts and takes
unfenced input as usual: gc touches no fence in its box, and refuses only a
fenced request to it.

Before a `start` of a box that may already be running, gc reads and clears
the pane's fence, so a start that reuses the pane never leaves the previous
incarnation's fence on it. When `start`, or the fence publish after it, then
fails and the box stays up (it reports that the session already exists, or
`is-running` said it was running before the attempt), gc puts the fence back
on the same pane, as long as the pane's root process is unchanged and no
other fence has been set since. A `launch` (`proc.launch`) clears the fence
the same way, and when the `launch` op, or the fence publish after it,
fails, gc puts the fence back under the same conditions, so an agent that a
refused `launch` left running keeps taking fenced input.

Fenced input sends nothing until tmux in the box answers the fence read. A
live tmux server without the `main` session or its agent pane answers that
the session is absent. A command the box does not answer, because the `exec`
op fails (its own non-zero exit) or tmux in the box fails (no server, a
missing tmux, a socket it cannot reach), is an outage
(`ErrRuntimeUnavailable`), unless `is-running` then answers `false`, which
makes it an absent session. Either way, a failure after part of the input
went in (nudge text without its Enter) reports the input as partly
delivered. An `exec` op that is [canceled](#cancellation) or cannot be run at
all is an outage too, without asking `is-running`, and it does not say
whether part of the input went in before it stopped. A pane started before gc
published fences takes no fenced input until its agent is relaunched.

### Program status (`program-status`)

A terminal that already tracks OSC 7501 can supply the reading without a gc
capture tap. Declare `program-status` and implement `program-status <name>`.
The smallest answer is `{"state":"working"}`. Report only the root of the
session's own agent program. Forward the terminal's state word unchanged,
including words gc does not recognize. gc applies no app filter.

The op takes no stdin. Stdout is one JSON object followed only by JSON
whitespace, at most 64 KiB. Unknown keys are ignored. Missing `state`, `null`,
a second JSON value, trailing bytes or an invalid field type fails the read.
No answer field carries program title or message text; gc's errors do not
repeat the answer bytes.

| Field | Type and accepted values | Missing or null | Invalid or unknown value |
| --- | --- | --- | --- |
| `state` | Required string, `idle`, `working`, `done`, `blocked`, `error` or `""` | Fails the read | Non-string fails. An unknown word reads silent and changes no derived record. Ignored when `exited` is true. |
| `kind` | String, `permission`, `question` or `auth`, only with blocked | Unspecified | Wrong type fails; unknown word is unspecified. |
| `app` | String, 1-32 ASCII letters, digits or `_.+-` | Empty | Wrong type fails; invalid string becomes empty. |
| `progress` | Number, integer 0-100, only with working or blocked | -1 | Wrong type fails; fractional or out-of-range number becomes -1. |
| `children` | Number, integer from 0 through 2147483647, excluding the root | 0 | Wrong type, fraction or out-of-range value fails. |
| `working_children` | Number, integer from 0 through `children` | 0 | Wrong type, fraction or out-of-range value fails. |
| `exited` | Boolean, the held session's reporting program exited | false | Wrong type fails. |
| `incarnation` | Opaque string, 1-128 bytes, each ASCII 0x21-0x7E; stable for one run and never reused | No incarnation | Wrong type fails; an empty string means no incarnation; a non-empty invalid string fails. |

| Result | gc reading |
| --- | --- |
| Exit 0, known non-empty root | valid, with state and attributes |
| Exit 0, empty root never reported this incarnation | silent, no state |
| Exit 0, empty root after an observed report | cleared, no state |
| Exit 0, unknown root word | silent, no state, never cleared |
| Exit 0, `exited: true` | exited, no state, keeping an error gc observed this incarnation |
| Exit 66 | `ErrSessionNotFound`, the pack holds no session |
| Any other non-zero exit, including 2; timeout; malformed or oversized output | `ErrRuntimeUnavailable` |
| Switch off or unknown | Unread stamped off, no handshake or op |
| Token undeclared or handshake failed | Unread stamped with the current mode, no status op |

A held box with a dead program is **not** a missing session. Return exit 0
with `"exited": true`; unlike `peek`, do not return 66 merely because the
program died. `not_armed` and `reader_lost` are never produced here. gc arms
no tap and reports no reader verification, probe or capture declaration.

The [city switch](/reference/config#sessionconfig) controls reads. Under
shadow the reading is visible but records no shadow comparisons. Under on,
worker phase and API projections can reflect it, and exec's idle wait can
use it. The [provider binding](/reference/config#programstatusbinding), its
capture flag and its app filter are not consulted. Binding environment
variables still reach the agent.

Ordinary readers share one bounded read per session per 45-second cache
age. The cache holds the outcome of every read that ran the op, failures
included. After the capability check, a cold status read takes at most
2 seconds; N cold rows read sequentially can cost N times 2 seconds.
The first handshake has its own 30-second op budget; a failed handshake
returns Unread and is retried after 30 seconds. A newer failure replaces an
older success, including an idle read that started its op and expired at
its 1-second sub-bound. A read that cannot get one of the eight slots within
its bound fails for that caller and is not cached. Under slot saturation,
an uncached reader can therefore wait up to the read bound and get an error.
Each read takes a ticket when it gets a slot, before its op runs. Tickets
order admission to execution, not when the subprocess starts or when the
pack samples its state. A read is overtaken only when a read with a higher
ticket has already applied; it then returns that cached outcome. A reset
made by a read's own apply does not discard a higher-ticket read still in
flight. That read applies its own answer. If the answer predates the reset
and names a different incarnation, it resets history again and changes the
nonce, to empty without an incarnation, and its counters, `Reported` and
`LastError` start again from zero, so a baseline taken earlier gets no
credit until it is taken again. A same-incarnation `exited` answer arriving
after a live one keeps the nonce, credits no baseline and supplies no idle
evidence; the next live answer resets again. The idle wait can still fall
back to the screen.
A read finishing after the switch goes off returns Unread with no error;
every other mode change invalidates in-flight results. Every mode change
drops the cache, and an off interval also resets derived history. Starts,
stops and relaunches drop state before and after their op. Complete listings
that omit a name drop its state; partial or failed listings do not.

The inventory pass polls running, readable sessions only when the pack also
declares `observe.v1` and `report-attachment`. It uses eight workers, at most
2 seconds per op and 3 seconds total. Unreached sessions get priority on the
next pass. An attempt cut short by the total poll bound keeps its priority,
so the same final wave cannot repeatedly miss its reading. A failed status
read leaves that entry Unread without failing or
changing the listing's attestation. `ListRunning` and the process scan do
not poll status. The listing's 30-second inventory op plus 3-second poll is
33 seconds **per leaf**, below the shared 35-second lane bound for one leaf
with a cached handshake. Composite leaves list sequentially; each declaring
exec leaf adds up to 3 seconds, so polling can turn a composite listing into
a lane timeout. An uncached handshake can already consume up to 30 seconds.

Limits:

- Polling supplies no events. Counters are lower bounds; a whole turn between
  reads is missed. `Since` and `QuietSince` are when gc first observed the
  transition, on gc's clock. Unchanged readings do not refresh them.
- An incarnation identifies a program run, not a box or a process ID that
  can be reused. With one, the nonce includes the provider instance and a
  local generation; after replacement or reset an old baseline gets no
  credit. Without one, the nonce is empty and no baseline gets credit.
- Exit is recognized only by a successful `exited` answer; absence only by
  exit 66. A root-only pack can keep returning a dead program's last state.
  Cache expiry and fresh reads alone cannot detect that exit.
- gc implements no capture healing, hold, startup ladder or interrupt-settle
  extension for this reading. Only exec's idle wait gains an acting consumer.

`gc runtime check` runs `program-status` once against the session it starts
when the token is declared. Exit 2, any other failure, or an answer gc cannot
parse fails the check. An undeclared script is sent no `program-status` op.
`gc runtime conformance` checks the token as the `pstatus` group,
`RPP-PSTATUS-001` to `RPP-PSTATUS-003`.

### Server teardown (`server-lifecycle`)

A script whose boxes run under a server of its own (a terminal multiplexer, a
daemon its `start` brings up) declares `server-lifecycle` so that server does
not outlive the city. gc then runs `script server-stop` after it stops the
city's sessions:

| Stop | When gc runs `server-stop` |
|------|----------------------------|
| `gc stop` of a city no orchestrator runs | After its own stops, even when the stop is not confirmed. |
| The orchestrator's shutdown, `gc stop` of a city it runs included | After it stopped every session it listed. It runs none when it could not list them all, or when it leaves the sessions running for the next orchestrator to adopt. |

`server-stop` is a backstop as well as a teardown: a session gc's own stops
could not see ends with the server.

| Exit | Meaning |
|------|---------|
| 0 | The server for this city is gone and no session the script started for the city remains. With no server running, `server-stop` has nothing to do and exits 0, so a second call exits 0. |
| 1 | A session the script started for the city may still be running. Name it on stderr: `gc stop` prints the message as a teardown warning. |

Stderr on exit 0 is never shown, so do not exit 0 with a warning there. Exit 2
is a failure, because the script declared the op. gc reads the token from the
handshake: if the handshake fails at teardown, gc runs it once more, and if
that fails too it runs no `server-stop` and prints a teardown warning, since
the server may survive. gc does not configure the server at startup: the
script brings it up when an op first needs it. If other cities or users share
the server, end only the sessions the script started for this city
(`GC_EXEC_CITY_PATH`) and leave the server running while anything else uses
it.

`gc runtime conformance` checks the op as the `server` group
(`RPP-SERVER-001` to `RPP-SERVER-004`; `RPP-SERVER-004`, that `server-stop`
in one city leaves another city's sessions running, only for a script that
also declares `city-scoped`). `gc runtime check` runs it twice, the second
time to check that it is idempotent. Both commands run the op, and the
sessions they check it against, in a private city of their own:
`GC_EXEC_CITY_NAME` and `GC_EXEC_CITY_PATH` name a fresh temporary
directory, never the city the rest of the run uses. The `city-scoped` probes
use private cities too. Before either command removes a private city, an
interrupted run included, it sends that city a final `server-stop`, and
reports one that does not exit 0 as a warning, since the server it was to
end may still be running. A script that does not scope its server by
`GC_EXEC_CITY_PATH` ends every session the server holds, so check it only
against a backend that no live city uses.

### Typed input outcomes (`input-outcome`)

A script that declares `input-outcome` tells gc what happened to each input
its `nudge`, `send-keys`, `interrupt` and `clear-scrollback` deliver. The
arguments and stdin of the four operations are unchanged; the answer is the
exit code, refined by at most one line of stdout:

| Exit | Stdout | Meaning |
|------|--------|---------|
| 0 | empty, or exactly `{"outcome":"delivered"}` | Delivered. |
| 0 | exactly one line `{"outcome":"delivered_unobserved","detail":"..."}` | `nudge` only: delivered, but the turn start was not observed. |
| 80 | exactly one line `{"outcome":"<word>","detail":"..."}` | The non-success outcome `<word>` (below). |
| 1 | — (stderr as usual) | The outcome is unknown. |
| 2 | — | A failure: a declared operation cannot be unknown. |

Each word is the projection of one outcome gc already acts on; the wire adds
no meaning of its own:

| Word | Exit | Allowed on | gc reads it as | The nudge queue |
|------|------|------------|----------------|-----------------|
| `delivered` | 0 | all four | delivered | acks it |
| `delivered_unobserved` | 0 | `nudge` | delivered, turn start unobserved (`ErrNudgeDeliveredUnobserved`) | acks it, never redelivers |
| `unconfirmed` | 80 | `nudge` | the submit may or may not have taken (`ErrNudgeDeliveryUnconfirmed`) | charges an attempt and redelivers |
| `not_sent` | 80 | all four | nothing reached the session; a retry may get past it (`ErrNudgeNotSent`) | charges an attempt |
| `rejected` | 80 | all four | the runtime will never accept the input as given (`ErrNudgeRejected`) | charges an attempt |
| `busy` | 80 | `nudge` | deferred: the session runs a turn the submit would interrupt (`ErrSessionBusy`) | retries later, no attempt |
| `pending_interaction` | 80 | `nudge` | refused: the session waits on an interaction the text would answer (`ErrNudgeRefusedPendingInteraction`) | retries later, no attempt |
| `unavailable` | 80 | all four | the runtime could not reach its backend (`ErrRuntimeUnavailable`) | retries later, no attempt |
| `gone` | 80 | all four | no running box holds the name: none holds it, or the box that does is dead (`observe` would report `dead`) (`ErrSessionNotFound`) | releases it, no attempt |

`detail` is optional, at most 1 KiB, and must hold no secrets: gc puts it in
the error it reports, with control characters replaced by spaces and cut at
1 KiB on a character boundary, and conformance fails a longer one
(`RPP-INPUT-010`). Unknown fields are ignored. Trailing newlines
after the line are ignored on both exit codes, as everywhere gc reads stdout.

The exit code is the class and the line is detail inside it. Exit 0 always
means delivered: gc ignores anything on exit 0 but the two delivered lines,
and conformance fails anything else a driving operation prints when it
delivers to a running box (`RPP-INPUT-001` for `nudge`, `RPP-INPUT-012` for
the other three). An exit 80 gc cannot read as one valid line (no line,
two lines, more than 64 KiB of stdout counting trailing newlines, a
delivered word, an unknown word, or a word the operation may not answer) is
an untyped failure, which the queue charges like exit 1; `gc runtime
conformance` and `gc runtime check` read exit 80 with the same rules, cap
included. A `nudge` that gc cancels at its deadline reads as `unconfirmed`,
because the text may already have been typed.

The script's obligations:

- A non-success outcome never exits 0, so a refusal never reads as delivered.
- `unconfirmed` means the submit may or may not have taken. The queue
  redelivers it, so the script must not type a redelivered text twice: a
  re-send of the same text while an earlier one is unresolved answers
  `unconfirmed` again, or delivered, without typing it.
- A `nudge` whose text was written to the runtime but whose result the
  script cannot confirm (the reply was lost, or the runtime still holds the
  text) is never `not_sent`, whether gc gets its answer at once or while
  the runtime still holds it. The script answers it under one of two
  delivery policies, and conformance accepts either:
  - **At least once:** exit 80 `unconfirmed`. The queue redelivers the
    nudge, so the script must keep a record of what it sent and
    de-duplicate the redelivery (above). Nothing is lost if the runtime
    dies holding the text, but a script that does not de-duplicate types
    it twice.
  - **At most once:** a written send is delivered: exit 0, empty or
    `delivered`, or `delivered_unobserved`. The queue acks it and never
    redelivers it, so the script needs no send record, as with tmux's
    `send-keys`. The cost is that a nudge is lost if the runtime dies
    while it still holds the text. A delivered answer is final, so the
    text must be typed exactly once. And a `nudge` gc cancels at its
    deadline still reads as `unconfirmed` and is redelivered, which types
    it a second time since the script keeps no send record, so answer well
    within gc's op timeout.
- A timeout or lost connection after `send-keys`, `interrupt` or
  `clear-scrollback` reached the runtime is exit 1 (unknown), never
  `not_sent` or `unavailable`: a retried Esc or Ctrl-C can exit the program.
- `rejected` is for input the runtime will never accept as given, such as a
  key it has no spelling for; `not_sent` is for a refusal a retry may get
  past.

Nothing is negotiated per call. A Gas City that does not read the token
(older, or within the 30 seconds a failed handshake is cached) sees exit 0
for both delivered words and an ordinary failure for exit 80, which its queue
charges and retries, so the script answers the same way for every Gas City.
gc reads the outcomes from the dedicated operations: with `carrier.ops`, or
once the script's `exec` has answered exit 2 without `proc.exec`. It then
skips its own presence check before a driving call, because the script
answers `gone` itself, so `gone` must cover a dead box as well as an absent
name: a driving operation to a box with nothing running in it answers `gone`,
never exit 0. Input the default tmux carrier delivers over `exec`
is unaffected. Fenced input is not on this wire: `carrier.ops` refuses it
before any operation runs.

`gc runtime conformance` checks the token as the `input` group
(`RPP-INPUT-001` to `RPP-INPUT-012`). With `conformance-faults` it also
injects `GC_RPP_FAULT=blocked` (the box's agent waits on a pending
interaction: `nudge` answers `pending_interaction` and types nothing),
`lose_reply` (the input is typed, then the reply is lost: `nudge` answers
`unconfirmed` or, at most once, delivered, never `not_sent`; the other
three exit 1) and `hold_send` (a `nudge` stays unresolved until the fault
is gone, and the text is typed once: when the held `nudge` answered
`unconfirmed`, a second identical `nudge` answers `unconfirmed` or
delivered without typing it again; when it answered delivered, at most
once, no second `nudge` is sent, because gc does not redeliver it) and
`dead` (the box holds the
name but nothing runs in it: `observe`, when declared, reports it `dead`,
and every driving operation answers `gone` and types nothing). It reads what was typed from
`peek`, as a terminal shows typed input. When it drives one running box in
turn it sends `interrupt` last, so a pack whose interrupt ends the box's
command, and with it a box that lives only while its command runs, is not
asked about the box after it. `gc runtime check` sends a `nudge`
to a name no box holds and requires exit 80 `gone`.

### Start Config (JSON on stdin)

The `start`, `provision` and `launch` operations receive a JSON object on stdin:

```json
{
  "work_dir": "/path/to/working/directory",
  "command": "claude --dangerously-skip-permissions",
  "env": {"GC_AGENT": "mayor", "GC_CITY": "/home/user/bright-lights"},
  "lifecycle": "one_shot",
  "process_names": ["claude", "node"],
  "nudge": "initial prompt text",
  "pre_start": ["mkdir -p /workspace", "git clone repo /workspace"]
}
```

Every field is optional and omitted when empty. The complete set:

| Field | Contents |
|-------|----------|
| `work_dir` | The session's working directory, as a path on the orchestrator host |
| `command` | The agent launch command |
| `lifecycle` | `"one_shot"` for a command expected to exit after one turn |
| `env` | The session's environment (see [Session environment](#session-environment)) |
| `process_names` | The process names the agent runs as |
| `nudge` | Text to type into the agent once it is ready (`start` only: gc delivers it itself after `provision` and `launch`) |
| `ready_prompt_prefix` | The prompt prefix that shows the agent is ready |
| `ready_delay_ms` | A fixed delay to wait instead, when there is no prompt to watch for |
| `pre_start` | Commands to run on the target before the session is created |
| `session_setup` | Commands to run in the session after it is created |
| `session_setup_script` | A script on the orchestrator host, run after `session_setup` |
| `session_live` | Idempotent commands to run after `session_setup` |
| `pack_overlay_dirs` | Pack overlay directories on the orchestrator host, copied into the work dir first |
| `overlay_dir` | The agent's overlay directory on the orchestrator host, copied into the work dir last |
| `copy_files` | `{"src", "rel_dst"}` entries: a file or directory on the orchestrator host to stage at `rel_dst` under the work dir (the work dir itself when `rel_dst` is absent) |
| `work_dir_exclude` | Patterns for state that must stay on the orchestrator host (see [Work-dir export exclusions](#work-dir-export-exclusions)) |

On a fresh start the agent's startup prompt is not in the start config: gc
renders it as a command-line argument (`prompt_mode = "arg"`, the default) or
flag (`"flag"`), and the exec provider passes neither to the script, so the
agent starts without it. gc puts the prompt at the front of `nudge` instead in
three cases: with `prompt_mode = "none"`, on a start that resumes an existing
conversation (any prompt mode), and for a prompt too large for a command line
on a runtime whose `[runtimes.<name>]` entry sets
`prompt_delivery = "nudge-fallback"`. A script should handle any non-empty
`nudge`.

### Session environment

`env` is what gc wants set in the session, to apply over the box's own
environment. For a configured agent's session it holds:

- `PATH`, `HOME`, `USER`, `LOGNAME`, `TZ`, the locale and XDG directory
  variables, and a few Claude Code and telemetry settings, from gc's own
  environment.
- Every non-empty `GC_*` variable in gc's environment except
  `GC_CONTROLLER_TOKEN`, and any variable named in `GC_SUPERVISOR_ENV`.
- Provider credentials from gc's environment: every variable whose name starts
  with a provider prefix such as `ANTHROPIC_`, `OPENAI_`, `GEMINI_`, `GOOGLE_`,
  `AZURE_` or `XAI_`, and a fixed list of AWS variables (`AWS_ACCESS_KEY_ID`,
  `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, `AWS_REGION`, `AWS_PROFILE`
  and others), not every `AWS_*` variable.
- The city's `[workspace]` env, then the provider's, then the agent's, then
  the session's own variables (`GC_AGENT`, `GC_ALIAS`, `GC_CITY`, `GC_DIR`,
  `GC_SESSION_ID` and more), and last the agent's selected upstream's
  variables and a few gc-owned settings, the empty `GC_CONTROLLER_TOKEN`
  among them.

An empty value means the variable must be unset. gc sends some keys empty on
purpose, `GC_CONTROLLER_TOKEN` among them, so that a value inherited from its
own environment does not reach the agent. The script itself runs with gc's
environment, so a script that starts the agent as its own child must apply
those empty values too. A script whose boxes run elsewhere must not forward
its own environment to them: it is gc's, credentials included.

Provider credentials in the supervisor's environment therefore reach every
session. `GC_SUPERVISOR_OMIT_PROVIDER_CREDS=1` does not change that: it only
keeps them out of the launchd plist or systemd unit that `gc` generates, and
out of a `gc supervisor run` that `gc` forks. The bundled
`contrib/session-scripts/gc-session-k8s` copies `env` into the pod spec as
literal `env` values (it drops or rewrites a few `GC_*` keys, and drops
`BEADS_HTTP_TOKEN`), and Kubernetes gives a literal `env` entry precedence
over the same key from `envFrom`, so a credential in the supervisor's
environment overrides one you supply through `envFrom`.

In a city with a Beads Cloud (`bd connect`) store, `env` also carries the
controller's credential inputs for that store: `BEADS_CREDENTIALS_FILE`,
`BEADS_HTTP_TOKEN_COMMAND`, `BEADS_HTTP_CA_FILE`, `BEADS_HTTP_ALLOW_INSECURE`,
the `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` keys (either case), and
`BEADS_HTTP_TOKEN` when gc's own environment holds one. They name files,
helpers and a network on the controller's host, so gc sends them as they are
only to a script whose `protocol` handshake declares `"locality": "local"`.
Any other script, one that declares another locality, declares none or whose
handshake fails, gets those keys only as the city's `[workspace]`, provider or
agent env sets them, and never gets `BEADS_HTTP_TOKEN`, even one set there; gc
warns once when it holds a token back. The same filter applies, in every city,
to any of those keys that reaches `env` from gc's own environment, whether
through `GC_SUPERVISOR_ENV` or as the `BEADS_CREDENTIALS_FILE` gc copies into
a Dolt city's sessions; the `GC_DOLT_PASSWORD` gc resolves from that file
still reaches the box. To authenticate `bd` in such a box, put a Beads
credentials file on the box and set `BEADS_CREDENTIALS_FILE` to its path in
the agent env.

A script that declares `"locality": "local"` gets these keys as a tmux session
does, the raw token included, so it must keep `env` off command lines and out
of files that other users can read, a container's stored configuration
included. A local script without a `protocol` op reads as remote: implement
`protocol` and declare `"locality": "local"` (for example
`{"version":0,"locality":"local"}`) to keep receiving these keys.

### Startup Hints

The JSON config contains fields that the tmux provider uses for multi-step
startup orchestration. The exec provider does not fire `start` and forget it.
gc first runs `is-running` to learn whether a box already holds the name, then
runs `start` and waits for it to exit. After a successful `start` it can run
more operations before it counts the session started: it publishes the
[input fence](#fenced-input-over-exec) and the [ready prompt](#idle-sleep) for
a runtime that declares the capabilities they need, and when the start config
lists `process_names` or the provider declares a bypass-permissions dialog (a
provider's `accept_startup_dialogs` setting overrides both) it dismisses known
startup dialogs, such as workspace trust, through `watch-startup`, `peek` and
`send-keys`. These use the selected carrier. Without `carrier.ops`, gc tries
tmux over `exec`, with dedicated-op fallback only on `ErrExecUnsupported`.

If `start` fails or times out, or a step after it fails, gc runs
`stop <name>` to tear down whatever the attempt created, then reports the
start as failed. It skips that `stop` when the box belongs to a live session:
when `is-running` printed `true` before the attempt, or when `start` exited
non-zero on its own with stderr saying the name is taken (it contains
`already exists` or `already running`). The stderr check does not apply to a
`start` that gc canceled at its deadline. A runtime that un-welds start
(`proc.provision` with `proc.launch`, or with `proc.exec` and without
`carrier.ops`) gets `provision` in place of that `start`: no `stop` follows a failed `provision`, and one always
follows a failed agent launch after it. It gets that `is-running` (`observe`
on a v2-ready script) only when it also declares `fs.host`, because gc needs
the answer before it does any [host work](#host-filesystem-fshost). A
`provision` that exits non-zero with stderr saying the name is taken is read
the way such a `start` is: as the session already existing, not as a failed
start.

Scripts may handle these hints or ignore them:

- **`process_names`** — the tmux adapter polls for these process names to
  appear in the session's process tree (30s timeout) before considering the
  agent "started." A script can implement this by polling its backend's
  process tree after session creation, or ignore it for fire-and-forget
  behavior (like the subprocess provider does).

- **`lifecycle`** — `"one_shot"` marks a short-lived command that is
  expected to exit after handling its prompt. Providers should not require
  a persistent post-start process for one-shot starts.

- **`nudge`** — text that the tmux adapter types into the session after
  the agent is ready. gc does not send it through the `nudge` operation
  when `start` returns, so a script that wants the agent to receive it
  types it in itself, in `start`, once the agent is ready. On the un-welded
  path gc queues it after `launch` and its queue delivers it (see [the first
  turn on the un-welded path](#operations)); gc never sends it to
  `provision` or `launch`. Later nudges,
  such as `gc session nudge`, use the selected carrier. Under `carrier.ops`
  that is the `nudge` operation. Otherwise gc types them through tmux over
  `exec`, and uses the `nudge` operation when the runtime does not implement
  `exec`.

- **`pre_start`** — array of shell commands to run on the target
  filesystem **before** the session is created. Used for directory
  preparation, worktree creation, or other setup that must exist before
  the agent starts. Scripts should execute each command in the target
  environment before creating the tmux session. Fatal: if a command
  fails, fail `start` (exit 1) without creating the session. An agent
  must never launch into an unprepared work dir, and gc delivers
  skills and MCP for worktree agents as a `pre_start` command.

- **`session_setup`** — array of shell commands to run on the target
  filesystem after the session is created and ready, before returning.
  Scripts should execute each command inside the session environment
  (e.g. `kubectl exec -- sh -c '<cmd>'` for K8s, `docker exec -- sh -c
  '<cmd>'` for Docker, or plain `sh -c '<cmd>'` for local providers).
  Non-fatal: warn on stderr if a command fails, but don't abort start.

- **`session_setup_script`** — path to a script on the orchestrator
  filesystem, run after `session_setup` commands. For remote providers
  (K8s, Docker), read the file locally and pipe its contents into the
  session (e.g. `kubectl exec -i -- sh < script`). For local providers,
  run directly via `sh -c`. Non-fatal like `session_setup`.

Fields that are **not** included in the JSON (gc-internal, not part of
the exec protocol):

- `emits_permission_warning` — bypass-permissions dialog handling
- `fingerprint_extra` — config change detection metadata

`ready_prompt_prefix` and `ready_delay_ms` are sent, but gc does not wait
for the agent to show the prompt, or wait out the delay, before it counts
the start done. A script that must reach a ready agent before it returns
(to type `nudge`, say) waits itself; otherwise it may ignore them. Session setup
commands are the *script's* responsibility — they run on the target
filesystem, not the orchestrator — unless the script declares `fs.host`, in
which case gc runs them on the host and leaves them out of the start config
of a start into a vacant name (see
[Host filesystem (`fs.host`)](#host-filesystem-fshost)).

### Host filesystem (`fs.host`)

A script whose handshake declares `fs.host` together with
`"locality": "local"` promises that its boxes run on gc's host, as gc's user,
with gc's view of the filesystem. `locality` alone does not promise that: a
container on gc's host is local but sees its own filesystem and may run as
another user, and it must not declare `fs.host`. gc reads the two together;
`fs.host` without `"locality": "local"` is ignored.

For such a script gc does the session's host work itself, around `start` (or
`provision`):

1. It stages the work dir: `pack_overlay_dirs` (including the
   `per-provider/<provider>/` subdirectories that match the session's
   provider), `overlay_dir` and `copy_files`.
2. It runs `pre_start` on the host, each command under the `[session]`
   `setup_timeout` (and `setup_max_timeout`, when set). A failing command
   fails the start before `start` runs; the error carries the command's
   output tail with secrets redacted.
3. It runs `start` (or `provision`) with a config that leaves out what it
   did: `pack_overlay_dirs`, `overlay_dir`, `copy_files`, `pre_start`,
   `session_setup` and `session_setup_script` are absent.
4. Once the agent is up, it runs `session_setup` and then
   `session_setup_script` on the host with `GC_SESSION` set. A failure is a
   warning; the session keeps running.

gc does this host work only into a name that holds no live box:
`is-running` prints `false` or, on a v2-ready script, `observe` reads the
name absent or its box dead (a start recycles a dead box, so the work is
done again, as after a death under tmux). Into a name a running box holds,
or one whose read fails, it does none of it and sends the full config.

When gc relaunches the agent in a warm box (a script that un-welds start:
`proc.provision` with `proc.launch`, or with `proc.exec` and without
`carrier.ops`), it runs `session_setup` and `session_setup_script` on the
host again after the launch, as the tmux runtime does. It does not stage the
work dir or run `pre_start` again: the box is warm. Any other script is relaunched by a
`stop` and a `start`, which do all of the host work again.

gc runs no `session_live` for an exec runtime; the field stays in the start
config. Commands there are typically tmux theming and keybindings, written
as `tmux ${GC_TMUX_SOCKET:+-L "$GC_TMUX_SOCKET"} ...` so that they reach the
city's tmux server. Only gc's tmux runtime sets `GC_TMUX_SOCKET`; on gc's
host without it, those commands reach the user's own default tmux server.
So a script declaring `fs.host` runs `session_live` only against a tmux
server of its own (for example, with `GC_TMUX_SOCKET` set to that server's
socket name), and otherwise must not run it. The same applies to the
`session_setup` commands gc runs on the host for such a script: gc runs them
without `GC_TMUX_SOCKET`, so keep commands that drive tmux out of an agent's
`session_setup` when its runtime declares `fs.host`.

There is no flag in the start config that says gc did the work. A script
does exactly what its start config carries: a gc that did the host work
left those fields out, and an older gc (or one whose cached handshake
predates the script declaring `fs.host`) sends them, and the script does
them, as before.

The reverse also holds. gc keeps a successful handshake for the provider's
life, so a script edited in place to drop `fs.host` still gets start
configs without those fields until gc restarts, and nothing does that work.
Restart gc after removing `fs.host` from a script it is running.

With `fs.host`, gc also reads the agent's transcript on its own host for
turn tracking, and the runtime passes the skill and MCP materialization
gates, so an agent with MCP configured resolves at its scope root and in a
worktree.

The skill and MCP gates read the handshake through gc's admission probe,
which gc remembers for each version of the script file. The first gate check
for a version (or the first after a failed probe's 30-second retry window)
runs `protocol`, bounded at 10 seconds, and concurrent checks wait for that
one probe. A script that is slow to start or hangs in `protocol` delays that
check by up to 10 seconds. A failed or timed-out probe reads as no `fs.host`
until a later probe succeeds.

On a v2-ready script with `fs.host`, gc also scans its host's process table
for a session's leftover processes, as it does for tmux and subprocess
sessions: a process that left the agent's process group and outlived its
terminal, carrying the session's `GC_SESSION_ID` and `GC_CITY_PATH`. The
orphan sweep ends such a process once its session is closed, or stopped with
no live box under its name, and a session's start ends its own stopped
incarnation's leftovers first. Neither ends a leftover that runs in a systemd
user service unit of its own, one whose environment carries the session's
identity (inherited after `systemctl --user import-environment` from an agent
shell, or set with `systemd-run --user --setenv`): gc logs it with its unit
and leaves it running. A leftover in the unit of gc's own supervisor is still ended. A
leftover counts as live while a box the
script's [`inventory`](#inventory) lists carries its `GC_SESSION_ID`; for a
listed box whose `GC_SESSION_ID` reads empty, the leftover's
`GC_SESSION_NAME` decides. gc does not scan for the sessions of a script
that is not v2-ready: its `list-running` cannot prove a box gone (an exit 2,
or an empty answer from a backend it could not read, lists nothing), so a
live box's process would read as a leftover. Without `fs.host` gc does not
scan either.

The inventory runs only when the scan found such a process. For the orphan
sweep it is bounded at 5 seconds, because the sweep scans on every
orchestrator tick; for a session's start it may take as long as a listing
call. An inventory that fails, is partial or runs past its bound leaves
tracking unknown: the sweep then reaps only the leftovers of closed
sessions, and a session's start refuses rather than end a leftover the
inventory could have shown. gc signals a process only while it still
carries the session's `GC_SESSION_ID` and the start time the scan read.

How gc reads a tmux server in a box's picture depends on where the box's
agent runs:

| The script declares | The agent runs | The scan |
|---|---|---|
| `proc.exec` without `carrier.ops` | In the box's tmux session `main`; with `proc.provision`, gc starts it there | Counts every pane of that tmux server as one of the box's processes, as for the tmux runtime |
| `carrier.ops`, or no `proc.exec` | Outside tmux | Skips every process that a tmux server or client carrying a `GC_SESSION_ID` hosts |

A script whose agent runs under a tmux server in its box declares
`proc.exec`. Without it, gc reads the agent as running outside tmux, and
the scan skips the agent. When the agent runs in session `main`, a session's
start ends a stale incarnation's agent that its box's tmux server kept
running, and the drain-ack escalation can end a wedged session's agent, as
for the tmux runtime. A tmux session an agent starts on that server is the
session's too, and is ended with its leftovers.

When the agent runs outside tmux, a tmux server carrying a `GC_SESSION_ID`
is one an agent or a user started inside a box (`tmux new -d`, or the
user's default tmux server when none was running): tmux copies the
environment of the process that starts its server, so the server and every
process in its panes carry the session's `GC_SESSION_ID`. The scan skips
the server, its clients and every process in its panes, and when the city
also runs ACP agents, gc reports only what that scan reports for them too.
A session's start and the drain-ack escalation therefore never end a tmux
session running inside such a box, nor any process in its panes. A tmux
server that carries no `GC_SESSION_ID`, such as a multiplexer a script
starts for its boxes from the operation's own environment, changes nothing.
gc cannot read the environment of another user's tmux server, so it skips
a process under one and reports a scan error.

gc recognizes tmux by its process name: `tmux`, or a title tmux takes from
the name it runs under, so a renamed tmux binary is recognized too, except
on macOS, where only `tmux` is. On Linux that title is `<name>: server` or
`<name>: client` for a name of up to six characters, and `<name>:` for a
name of 7 to 14 characters, because the kernel keeps 15 bytes of a process
name and tmux cuts the rest at its last space; a longer name is not
recognized. Any other process whose name takes one of these forms is
treated as tmux too.

Skipping these processes has costs:

- A process that leaves such a pane and is adopted by init (or the user's
  subreaper) is no longer under tmux, and counts as a leftover like any
  other. Once a box has founded the user's default tmux server, anything
  the user later starts there carries the session's identity, and can be
  ended as the session's leftover once it leaves its pane and is adopted.
- A tmux session an agent starts with `tmux new -d` inside a box is never
  cleaned up by gc. It runs until it exits or someone ends it.
- In a city that also runs ACP agents, the same rule covers the ACP
  agents' processes, since gc cannot tell a tmux server an ACP agent
  started from one inside a box. A tmux session an ACP agent starts
  (`tmux new -d`) is no longer ended when that session restarts, as it is
  in a city without such a script, and any ACP agent process under it is
  skipped.
- The drain-ack escalation ends a wedged session's processes only when
  their parent is a tmux server, so it finds nothing to end for such a
  box's session: the slot stays occupied until the box exits.

Start a process that serves several boxes, such as a multiplexer or a daemon
the boxes run under, from the operation's own environment, never after
applying a start config's `env`. A process that carries a session's
`GC_SESSION_ID` and outlives that session's box is that session's leftover:
unless it runs in a systemd user service unit of its own, gc ends it with its
process group, and every box it serves goes down with it.

`gc runtime conformance` checks the promise in its `fshost` group: a box's
command copies a file the runner wrote and records its `id -u`, which the
runner reads back on its own host; a `start` config's `overlay_dir` and
`pre_start` are carried out, a failing `pre_start` fails `start` with no
box, and a config that carries neither stages and runs nothing; with
`observe.v1`, `observe`'s `agent_pid` is a live host process of the
caller's user; and a box's command reads a file the runner wrote under its
`HOME`, so a box that shares only the work dir (a container bind-mounting
`/tmp`, say) fails. `gc runtime check` warns when a handshake declares
`fs.host` without `"locality": "local"`.

### Work-dir export exclusions

- **`work_dir_exclude`** — array of patterns, relative to `work_dir`,
  naming orchestrator-local state that must not leave the orchestrator
  host. gc sends it with every start config that has a `work_dir`, whatever
  the directory holds: a work dir with no top-level `.gc/` or `.beads/` can
  still hold rig scopes below it. A script that copies, archives, or syncs
  `work_dir` into another filesystem (a remote sandbox, a container image)
  must skip every matching path. A script that runs the agent in place on
  the orchestrator's filesystem ignores it.

The list is a floor, not the complete set. A script must skip every
matching path and may skip more. A script that carries its own built-in
denylist applies the union of that list and `work_dir_exclude`; it never
replaces its list with gc's, so a gap on either side cannot widen what
leaves the host.

Rather than implement the grammar below, a script can ask gc for the
entries that survive it:

```sh
set -o pipefail
"$GC_BIN" runtime workdir-export --null "$WORK_DIR" |
  tar -C "$WORK_DIR" --null --no-recursion -T - -czf -
```

- Call the gc named by the start config's `env.GC_BIN`, the binary that
  produced the list. An older `gc` on `PATH` may lack the subcommand.
- Check its exit status (`set -o pipefail` in a pipeline). On failure it
  prints nothing to stdout, and an unchecked pipeline archives an empty work
  dir.
- Use `--null`. The default newline-terminated output is for humans only:
  no byte filter makes it safe for a consumer that splits on blanks or
  quotes, such as `xargs`. As a backstop it refuses, printing nothing, any
  entry that contains a newline, a carriage return, or a backslash (GNU
  `tar -T` reads `\057` as `/`), or that starts with `-`.
- GNU tar reads a `--null` list verbatim only from 1.30; bsdtar always
  does. Older GNU tar unquotes backslash escapes even with `--null`, so a
  crafted file name can make it archive `.gc/controller.token` or a file
  above the work dir. Where GNU tar may predate 1.30, use the form below:
  1.29 reads the list verbatim with it, and older releases reject its
  options, which fails the pipeline. bsdtar rejects those options, so keep
  the form above there.

  ```sh
  set -o pipefail
  "$GC_BIN" runtime workdir-export --null "$WORK_DIR" |
    tar -C "$WORK_DIR" --null --verbatim-files-from --no-unquote \
      --no-recursion -T - -czf -
  ```
- The output lists every surviving file and symlink, plus every surviving
  directory that is empty on disk. A non-empty directory is never listed, so
  a consumer that recurses into listed entries still copies nothing
  excluded; a consumer that does not recurse recreates parent directories
  from the paths below them. A directory whose every entry is excluded is
  absent.
- Entries come in depth-first walk order, each directory's entries sorted by
  name. This is not `sort` order: `a/b` comes before `a-c`.

A script that applies `work_dir_exclude` itself copies symlinks as links and
never dereferences them: an in-tree link such as `x -> .gc/controller.token`
would otherwise ship its target.

Pattern grammar:

- Patterns and paths are `/`-separated and relative to `work_dir`.
- A segment of exactly `**` matches zero or more whole path segments.
- Every other segment is a single-segment glob (Go `path.Match` syntax):
  `*` matches any run of characters except `/`, leading dots included.
- A path is excluded when it, or any directory above it, matches. A
  trailing `/**` spells out that a whole subtree stays behind.
- This is not gitignore, rsync, or tar `--exclude` syntax. A pattern with
  no `/` matches only at the work-dir root, and `.gc/**/*.sock` matches
  `.gc/controller.sock` because `**` may match zero segments. Translating
  patterns into another tool's syntax is error-prone; prefer
  `gc runtime workdir-export`.

The list covers secrets and credentials (`.gc/services/**`,
`.gc/secrets/**`, `.gc/controller.token`, `.gc/credentials.toml`,
`.gc/credentials.json`, `.gc/mcp-adopted/**`, `.beads/.env`, `.beads/.beads-credential-key`,
`.beads/proxy.secret`), the event and usage logs, the nudge queue,
per-session diagnostics under `.gc/sessions/` and ACP transcripts under
`.gc/transcripts/`, sockets, locks and pid files, the stores under
`.gc/store/` (the default SQLite binding root), `.gc/storage/`,
`.gc/infra/` and `.gc/dolt-data/`, bd's stores and their backups in any
scope (`.beads/dolt/`, `.beads/doltlite/`, `.beads/embeddeddolt/`, its
SQLite files, bd backups and corrupt-store backups), the file provider's
`.gc/beads.json` and its `.bak` in any scope, the legacy JSONL archive,
every file named `beads.sqlite*` wherever it sits, bd server, proxy and
sync state, the provider-lifecycle journal `.gc/scope-ownership.json`,
orchestrator runtime state, and other agents' work dirs under
`.gc/worktrees/` and `.gc/agents/`. Copying any of it gives the session a
stale, private fork of state the orchestrator owns, or hands it secrets it
must not hold. Files the session needs are never listed:
`.gc/settings.json`, `.gc/site.toml`, `.gc/cache/` and `.gc/system/` (pid
and socket files aside), `.gc/scripts/`, the prompt and skill snapshots
under `.gc/tmp/`, the staged prompts under `.gc/synth/`, the MCP
projections under `.gc/mcp-managed/`, the step and iteration artifacts
agents read and write under `.gc/molecules/` and `.gc/artifacts/`, the
`.gc/file-beads-layout` marker, `.beads/metadata.json`,
`.beads/config.yaml`, `.beads/http_target.json`, and `.beads/redirect`.

The list is fixed and matches paths by name. It does not read the city's
configuration: when a SQLite storage binding's `path` moves its root to a
path inside the work dir that the list does not name, only that root's
`beads.sqlite*` files match, and a script for such a city adds the root to
its own denylist. Matching names also cannot stop a process on the
orchestrator host from copying or hard-linking excluded content to a path
the list keeps.

`.gc/site.toml` ships because session-side `gc` commands load it with
`city.toml`: it carries the workspace name and bead prefix as well as rig
path bindings. Its rig paths are orchestrator-host paths, so a script that
relocates the work dir remaps them as it remaps the `GC_*` path variables.

The field is additive. A script that predates it ignores the unknown key
and keeps copying the whole work dir.

### Conventions

- **stdin for values**: `set-meta`, `nudge`, and `start` pass data on stdin
  to avoid shell quoting and argument length limits.
- **stdout for results**: `is-running`, `process-alive` return `true`/`false`.
  `get-meta` returns the value or empty for unset. `list-running` returns one
  name per line.
- **Idempotent stop**: `stop` must succeed (exit 0) even if the session
  doesn't exist.
- **Best-effort interrupt/nudge**: Without `input-outcome`, return 0 even if
  the session doesn't exist. With it, answer exit 80 `gone` (see
  [Typed input outcomes](#typed-input-outcomes-input-outcome)).
- **Empty = unsupported**: `get-last-activity` returning empty stdout means
  the backend doesn't support activity tracking (zero time in Go).

### Session identity

The `env` object in the start config carries the session's identity:
`GC_SESSION_ID`, `GC_INSTANCE_TOKEN` and `GC_RUNTIME_EPOCH`. When `get-meta`
returns these keys from the moment `is-running` reports the session, the
orchestrator can tell which session a running box belongs to. After an
orchestrator restart it then adopts a session whose start was cut short,
instead of failing it.

A script whose `get-meta` answers them empty still works. If a session
created with `gc session new` (or the API) fails to start, or its start is cut
short, the orchestrator stops any box running under its name before it marks
the session failed. A box that reports another session's `GC_SESSION_ID` is
left alone.

That teardown reads the identity keys first, so `get-meta` must print nothing
and exit 0 both for an unset key and for a session that does not exist. A
non-zero exit reads as "cannot tell": a failed `gc session new` or API session
then stays open in `creating` until `get-meta` answers, or until an operator
runs `gc session close`. A script that runs its backend's CLI under
`set -e` should catch the "no such session" case and print nothing.

## observe.v1 (reconciler v2)

Reconciler v2 starts, stops and recycles sessions only on fresh, exact
answers: "this box is absent", "this is the box, and this is whose", "kill
exactly that box". A script opts into giving them by declaring `observe.v1`
in its handshake. A script that declares `observe.v1` **and**
`report-attachment` is v2-ready: gc reads it through observe.v1 on the
handshake alone. `gc runtime conformance` reports `v2-ready: yes` only for a
script that also passes every requirement; otherwise it names the
capabilities the script lacks and the requirements it failed. A script that
declares neither keeps today's behavior exactly.

Reconciler v2 runs on a v2-ready script, and refuses any other exec
runtime, naming what its handshake lacks. Admission asks the script's
`protocol` once per version of the file (its path, size, modification time
and inode), within 10 seconds, and remembers the answer; at boot the
controller checks that the provider it built reads the same. With
`session_reconciler` unset, a v2-ready script switches the city to v2
unless the city falls back to legacy for another reason, and the boot log
and `gc doctor` say which. `input-fence` is not required, but
without it (with `proc.exec`) input gc fences to one incarnation is refused
on the box, and `gc doctor` warns. The handshake's `locality` decides
whether gc's storage verbs treat the runtime as remote (absent: remote).

Declaring `observe.v1` obliges the script to:

1. Implement `observe`, `inventory` and `kill-object` (below).
2. Honor `fresh_only` on `start` (and `provision`, if declared).
3. Treat exit 2 from every op it implements as a failure: `stop` exit 2 is
   a stop that stopped nothing, a metadata op's exit 2 is a missing store,
   and the observe.v1 ops' exit 2 is an unknown answer.
4. Keep one identity: `get-meta <name> GC_SESSION_ID | GC_RUNTIME_EPOCH |
   GC_INSTANCE_TOKEN | GT_PROCESS_NAMES` answers what the session started
   with, or what `set-meta` set since, and `observe` and `inventory` report
   the same values. For boxes started before the script declared
   `observe.v1`, derive them from the box's own configuration.
5. Seed identity before the box is visible: persist it before creating the
   box (or create the box with it, atomically). Until it is readable, answer
   `"identity": null`.
6. Read the backend on every `observe`; never answer from a cache older than
   the call.
7. Answer `absent` (or omit a name from a complete `inventory`) only when the
   backend proves nothing holds the name, live, dead, starting or stopping.
   If the backend's view is partial or stale, answer `unknown` (or set
   `complete: false`).
8. Answer `is-attached` `true` when any interactive client is attached by any
   means, not only through gc (screen's multiuser `Multi, attached`
   included); exit non-zero when it cannot tell, including when the backend
   cannot be read. Only `true` or `false` is an answer.
9. Serialize ops per name (for example with `flock`): `start`, `stop`,
   `observe` and `kill-object` for one name may race. A `fresh_only` start
   checks and creates under the lock.
10. Never print `GC_INSTANCE_TOKEN` on stderr. gc never echoes `observe` or
    `inventory` stdout into an error or a log.
11. Answer `observe` and `is-attached` within 4 seconds: gc stops the call
    there (`SIGTERM`, then `SIGKILL` 2 seconds later) and reads it unknown.
12. With more than one city on one backend, scope boxes by
    `GC_EXEC_CITY_PATH` / `GC_EXEC_CITY_NAME`, which gc sets on every op.
13. Implement `peek` for every box the name holds, live or dead (below).

### `peek <name> <lines>` under observe.v1

Before v2 recycles a box that died, it reads the box's screen to tell why:
a provider's terminal error parks the session, and a rate-limit screen
quarantines it, instead of relaunching it into the same failure. For a
v2-ready script, gc runs `peek` whatever `is-running` says. A running box
is read as before (over `exec` when the runtime implements it); for a dead
box gc runs `peek` itself. The script must:

- print the box's last `<lines>` lines of screen and exit 0, dead box
  included, when it can read them (a blank screen prints its empty lines;
  a capture that wrote nothing is a failure, not a blank screen);
- exit **66** (no screen) when nothing holds a screen for the name: no box,
  or a dead box whose screen is gone. gc reads it as a known-empty screen
  wherever it reads one: v2 recycles the box, and a start whose agent
  exited while its startup dialogs were read goes on as over a blank
  screen;
- exit non-zero otherwise (the backend cannot be read, the screen cannot be
  captured). gc never reads a failed `peek` as an empty screen: v2 refuses
  the recycle (`peek-error`) and retries it on the row's backoff (10s,
  doubling, at most every 5 minutes) until `peek` answers, the box goes
  away, or the session is stopped, which removes a dead box by its object
  without reading its screen. The hold has no deadline of its own; once
  its refusals reach the backoff's cap with the latest a peek failure, gc
  raises a `peek-held` alert naming the session, the error and that
  remedy, and repeats it about every 30 minutes while it lasts.

Its exit 2 is a failure, not the unknown-op no-op.

### `observe <name>`

Stdin carries zero or more agent process names, one per line. Stdout is
exactly one JSON object:

```json
{"state":"running",
 "object":{"id":"c0ffee12","created":"2026-10-30T01:02:03Z"},
 "agent":"alive",
 "agent_pid":"4242",
 "identity":{"GC_SESSION_ID":"mc-abc","GC_RUNTIME_EPOCH":"7","GC_INSTANCE_TOKEN":"…","GT_PROCESS_NAMES":"claude,node"}}
```

| Field | Values | Rules |
|---|---|---|
| `state` | `running`, `dead`, `absent`, `unknown` | `dead`: the name is held but nothing runs in the box (an exited container, a kept pane). `absent`: rule 7. |
| `object` | `{id, created}`, non-empty strings | Required for `running` and `dead`. Byte-identical across calls for one box; a new `id` for every new box under the name. |
| `agent` | `alive`, `dead`, `unknown` | For `running` with process names on stdin; see [Agent liveness](#agent-liveness). Omitted or `unknown` reads alive. A `dead` box with an `alive` agent is a contradiction, read as unknown. |
| `agent_pid` | string, optional | The agent's pid, when the backend knows it. |
| `identity` | object of the identity keys, or `null` | `{}` is a box with no gc identity (one an operator made); `null` is identity not yet readable (rule 5). |

#### Agent liveness

`agent: dead` is a verdict gc acts on: a running box whose agent is dead is a
zombie, and v2 recycles it with `kill-object`. Answer `dead` only when sure:

- Look at every descendant of the box's root process, not only its direct
  children: the agent often runs under a shell wrapper.
- Match a process the way gc's own process table does: its command name's
  base name, or argv[0]'s base name, is one of the names; or argv[0] is an
  interpreter (`node`, `bun`, `npx`, `deno`) and the first argument that is
  not a flag or a runner subcommand (`run`, `exec`, `x`) has one of the
  names as its base name, with or without its extension. The command name
  alone is not enough: the kernel truncates it to 15 characters, and Node 25
  names its main thread `node-MainThread`.
- Apply gc's name aliases: `kimi` also matches `kimi-code` (the kimi entry
  point's command and argv[0]), and `gc` also matches the base name of the
  gc binary the session runs (its `GC_BIN`, which differs when gc is
  renamed or wrapped, for example `.gc-wrapped`).
- Read one process snapshot (for example `ps -ww -eo pid=,ppid=,args=` and
  `ps -eo pid=,comm=`) for every box, not one probe per box. Without `-ww`,
  procps cuts each line to `COLUMNS` even into a pipe, and an agent with a
  long command line reads dead.
- When the snapshot cannot be read, or the box has no process names, omit
  `agent` (unknown): gc then does not recycle the box, and `kill-object`'s
  zombie mode re-checks the agent before it kills.

A non-zero exit, a timeout, malformed or oversized output (over 1 MiB),
`unknown`, or a present state without its object all read as unknown, never
as absent.

### `inventory`

No name and no stdin. Stdout is one JSON object of at most 8 MiB, listing
every name the backend holds for this city, live or dead:

```json
{"complete":true,
 "sessions":[{"name":"mc-mayor","state":"running",
              "object":{"id":"…","created":"…"},
              "agent":"alive","attached":false,
              "last_activity":"2026-10-30T01:05:00Z",
              "restart_requested":false,
              "identity":{"GC_SESSION_ID":"…"}}]}
```

- `complete: false` lists names that are present and proves nothing else
  absent. Any failure is a non-zero exit.
- `attached`, `last_activity`, `restart_requested` and `identity` may be
  `null` (not read). `attached` is not `null` for a script declaring
  `report-attachment` unless it genuinely could not tell, and
  `last_activity` is not `null` for a running session of a script declaring
  `report-activity`.
- An entry whose `name` cannot be read fails the whole answer; an entry with
  a readable name and malformed attributes is listed with them unknown.
- A name listed twice fails the whole answer: gc cannot tell which box is
  the name's, so it cannot prove the listing complete.
- **Keep `inventory` cheap.** On a v2-ready script every listing call runs
  `inventory`: gc's inventory pass (every patrol interval, 15-30 seconds on
  a typical city, and on every wake), `gc stop`, status and the API; gc does
  not call `list-running` there. The inventory pass gives it at most 10
  seconds, a listing call 30. Answer from one backend query and one process
  snapshot for the whole city, with no per-box round trip. `list-running`
  stays for older gc.

### `kill-object <name>`

Stdin: `{"object":{"id":"…","created":"…"},"mode":"corpse"|"zombie","agent_pid":"…"}`.
Re-check, then kill the exact object, as one backend operation where the
backend allows it (`docker rm -f <id>`, a Kubernetes delete with a UID
precondition, `screen -S <pid>.<name> -X quit`). Never kill by name.

| `mode` | Kill only while | Otherwise answer |
|---|---|---|
| `corpse` | the object still holds the name, no client is attached, and nothing runs in it | `gone` (the id names no box, or one created at another time), or `live` (something runs, or a client is attached) |
| `zombie` | the object still holds the name, no client is attached, the box runs, and its agent is still dead (and `agent_pid` is unchanged when given) | `changed` (the agent lives again, its pid changed, or a client is attached), or `gone` |

Stdout is exactly one of `killed`, `gone`, `renamed`, `live` or `changed`.

### `fresh_only` starts

gc sends `"fresh_only": true` in the start config to a v2-ready script. If any
box, live or dead, holds the name, exit **73** (or exit 1 with `already
exists` / `already running` on stderr) and touch nothing; otherwise create a
new box, never recycling, killing, reusing or respawning one. gc sets
`GT_PROCESS_NAMES` and `GC_INSTANCE_TOKEN` in `env`, and after a failed start
stops a box only when a fresh `observe` shows it carrying that start's token.

### Conformance

`gc runtime conformance <script>` gates every promise above as the `observe`
group (`RPP-OBSERVE-001` to `RPP-OBSERVE-016`), except `peek` of a dead box:
the kit has no way to leave one, so `RPP-OBSERVE-016` reads only a running
box (exit 0) and a name no box holds (exit 66). `gc runtime check` runs a
smoke check of the three ops. `contrib/session-scripts/gc-session-screen` is
the reference implementation.

The same command checks the bookkeeping ops every script may implement, each
skipped when its op answers exit 2 and failed when it answers wrongly:

| Group | Codes | Checks |
|---|---|---|
| `meta` | `RPP-META-001` to `006` | `get-meta` answers what `set-meta` stored; an unset or removed key reads empty; an empty value overwrites; keys are independent. Under `observe.v1` a metadata op's exit 2 fails. |
| `discovery` | `RPP-DISCOVERY-001` to `005` | `list-running` lists running sessions under the prefix and omits stopped ones. With `conformance-faults`, a listing the backend cannot read must fail (non-zero, not 2), never answer an empty list. |
| `process` | `RPP-PROCESS-001` to `002` | `process-alive` with no names answers `true`; after `stop` it never answers `true` or empty. |
| `concurrency` | `RPP-CONCURRENCY-001` to `005` | Under `observe.v1`: `start`, `stop`, `is-running`, `process-alive` and `list-running` on distinct names all work at once. |
| `pstatus` | `RPP-PSTATUS-001` to `003` | With `program-status`: a running session answers a parseable object; separate commands requesting working and idle read those states by each session's own name, and the first still reads working after the second starts; a name no box holds answers exit 66. Declared exit 2 fails. |
| `observe` | `RPP-OBSERVE-017` to `018` | With `report-attachment`: `is-attached` answers `false`, exit 0, for a running box with no client and for a name no box holds. |
| `observation` | `RPP-OBSERVATION-001` to `004` | On a running box: `peek` exits 0; `get-last-activity` exits 0 with an RFC3339 time or nothing; `clear-scrollback` exits 0; `copy-to` of a missing source exits 0. An exit 2 fails `peek` under `carrier.ops` or the v2 profile (`observe.v1` with `report-attachment`), `clear-scrollback` under `carrier.ops` or `input-outcome`, and `get-last-activity` under `report-activity`. Advisory for now: a failure is reported but affects neither `v2_ready` nor the exit code. |

The status wire probe proves the op and the pack's plumbing. A pack echoing
its start config passes it; it does not prove a terminal processes emitted
OSC bytes. The exec provider's emitter-backed contract test supplies that
separate proof, reading after every emitted step. Production polling can
miss short-lived reports.

### Switching an existing exec city to v2

Upgrading gc alone changes nothing for a script that does not declare the
profile: the city stays legacy. Declaring `observe.v1` and
`report-attachment` makes an unset `session_reconciler` resolve to v2 at the
next controller start, unless the city falls back to legacy for another
reason (pin `session_reconciler = "legacy"` to stay). It
also changes what the script's legacy city sees: a failed `observe` reads
unknown rather than not running, listings are attested (so `gc stop` skips
its per-name sweep), and a declared op's exit 2 is a failure. Before
switching a city with running sessions:

1. Run `gc runtime conformance <script>`.
2. Run `gc doctor`: `exec-runtime-identity` judges each running box under
   an open session row as v2 does, on its batched identity or, when that is
   null, its observed one, and names the boxes v2 would hold instead of
   adopting them: Ownerless (no `GC_SESSION_ID` and no `GC_INSTANCE_TOKEN`)
   or Unknown (no token that matches the row, and no proof the box is the
   row's own). Make the script report the identity of boxes it started
   before the upgrade (observe.v1 item 4).
3. Otherwise stop those sessions first.

## Writing Your Own Script

1. Start with `contrib/session-scripts/gc-session-screen` as a template.
2. Implement the operations your backend supports.
3. Return exit 2 for operations you don't support.
4. Validate with `gc runtime check ./your-script` — it runs the protocol
   handshake, the required lifecycle round-trip (start, is-running, stop,
   idempotent stop), exercises every capability the handshake declares,
   and probes optional operations (absent ones are reported, not failed).
   It exits non-zero if any check fails, so CI can gate on it.
5. Test with `GC_SESSION=exec:./your-script gc start <city>`.

### Minimal script (start/stop/is-running only)

```bash
#!/bin/sh
op="$1"
name="$2"
case "$op" in
  start)     cat > /dev/null; my-mux new "$name" ;;
  stop)      my-mux kill "$name" 2>/dev/null; exit 0 ;;
  is-running) my-mux list | grep -q "^${name}$" && echo true || echo false ;;
  *)         exit 2 ;;
esac
```

## Environment Variables

Scripts can use `GC_EXEC_STATE_DIR` (if set) as a directory for sidecar
state files (metadata, wrappers). gc does not set it. A script's default
must not depend on the caller's session environment: the supervisor, a
cron job and a sudo shell differ in `XDG_RUNTIME_DIR`, `TMPDIR` and even
`HOME`, and a box one of them cannot find reads absent, so a v2 start
creates a twin. Derive the default from something fixed per user (the home
directory in the password database, for example). An operator who sets
`GC_EXEC_STATE_DIR` must set the same value for every gc process of the
city. A home can be shared between hosts (NFS), so a script whose boxes
live on one host keys that state by host as well, or one host reads the
other's boxes as dead and removes them.

gc sets `GC_EXEC_CITY_NAME` and `GC_EXEC_CITY_PATH` on every operation to
the city the provider serves, the admission probe's `protocol` (see
[observe.v1](#observev1-reconciler-v2)) included. A script shared by
several cities on one backend scopes its boxes and listings by them. A
handshake should still read no state and answer the same for every city:
`gc start`, the orchestrator and `gc doctor` each probe it in their own
process and remember the answer per version of the file.

`gc runtime check` and `gc runtime conformance` (its `--env` suite included)
set them on every operation too: to the caller's city when
`GC_EXEC_CITY_PATH` is set, otherwise, as in a shell outside any city, to a
private city. That city is a fresh temporary directory, removed when the run
ends or is interrupted, after a final `server-stop` there for a script
declaring `server-lifecycle`. So a script that serves only cities may refuse any
operation but `protocol` that names no city, and still pass both commands.

gc sets `GC_EXEC_DEADLINE_MS` on every operation it runs under a deadline
— all of them but `attach`, and `watch-startup` when its start has none —
whether or not the provider serves a city. It is the whole milliseconds left,
rounded down and never negative, until the operation is killed: the earlier
of the operation's own timeout and any deadline gc's caller already set. A
script can budget its own inner calls by it. gc counts it from just before
the spawn, so it is an upper bound; an operation whose deadline has passed
before it is spawned is not run at all. It is informational: no handshake
capability declares or gates it.

A session a script starts may live in a cgroup of its own that the script
kills whole when it stops the session. The city's store is not caught in
it when a gc command in the session starts it: gc starts its managed Dolt
server in a transient user scope under `GC_INFRA_SLICE` (default
`gascity-infra.slice`) when the session runs under the user's systemd
manager, or in the user's login session and the user lingers. From any
other cgroup, such as a system-level scope or a container, gc moves the
server only when `GC_INFRA_SLICE` names a slice, and `GC_INFRA_SLICE=off`
turns the move off. A supervisor a session forks is not moved. See
[City infrastructure](/reference/tmux-agent-slice#city-infrastructure-gc_infra_slice).

A script runs with gc's own environment, without the session identity a gc
command run from an agent's shell carries (`GC_SESSION_ID`,
`GC_SESSION_NAME`, `GC_RUNTIME_EPOCH`, `GC_INSTANCE_TOKEN`, `GC_AGENT`,
`GC_ALIAS`, `BEADS_ACTOR` and the rest of the list gc's managed Dolt server
is started without): an operation belongs to no session. A server an
operation starts therefore never reads as that session's leftover process,
and never carries its instance token.
The session's environment arrives in the start config's `env` (see
[Session environment](#session-environment)).

## Shipped Scripts

See `contrib/session-scripts/` for maintained implementations:

- **gc-session-screen** — GNU screen backend, v2-ready (`observe.v1`,
  `report-attachment`, `city-scoped`, locality `local`). Each city gets a
  private screen socket directory under the script's state directory.
  Dependencies: `bash`, `screen`, `jq`, `flock`, procps `ps` and `kill`,
  `awk`, `cksum`, `uname`.
