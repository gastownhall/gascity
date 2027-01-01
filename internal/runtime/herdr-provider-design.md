# herdr as a gascity runtime provider — feasibility & interface mapping

**Status:** IMPLEMENTED & conformance-passing. **Rewritten 2026-07-26 for herdr ≥0.7.5
— read the section below first; everything under "Implemented (2026-06-29)" describes
the 0.7.1–0.7.3 CLI, which no longer exists.**

## Rewrite for herdr ≥0.7.5 (2026-07-26) — REQUIRED READING

herdr 0.7.4/0.7.5 (brew auto-update) broke the original adapter FOUR ways and produced
the unbounded pane/shell spawn storm of 2026-07-23/25 (496 stray shells, proc-table
exhaustion; bead az-405 has the full evidence trail). The adapter was rewritten on
`feat/mysql-first-class-backend`; this section is the authoritative design.

### What herdr changed

1. **0.7.4 clears agent names on occupant change.** "Names are cleared when the occupant
   exits, is released, or is replaced." claude's shell→TUI boot handoff replaces the
   occupant, so every name-keyed lookup (`agent get/list`) went dark on a LIVE agent:
   `IsRunning` false → reconciler re-Starts every tick → each wrongful Start leaked
   placement panes. This was the 0.7.4 storm mechanism.
2. **0.7.5 redesigned `agent start` entirely.** It now launches a supported agent
   *kind*'s canonical executable into an EXISTING shell pane and blocks until the TUI is
   detected (`agent start <name> --kind <K> --pane <ID> [--timeout ms] [-- args…]`).
   `--no-focus/--tab/--cwd/--env` and arbitrary-argv exec are GONE — every old-style
   Start failed AFTER placement had created a tab + shell pane, which then leaked per
   tick (the 0.7.5 storm mechanism). cwd/env are now pane properties, set at
   `workspace/tab create --cwd --env`.
3. **0.7.5 enforces agent-name rules**: `^[a-z][a-z0-9_-]{0,31}$`. gc session names
   carry rig names verbatim (`Indigo--anthony`) and can exceed 32 chars → every such
   start rejected with `invalid_agent_name` on every tick.
4. **Assorted surface changes:** `agent read`/`pane read` print raw text (no JSON
   envelope); error codes are now `agent_not_found`/`pane_not_found`/`agent_pane_busy`
   (`agent_name_taken` survives); `agent wait` takes `--until` (was `--status`); new
   `agent prompt <target> <text>` types+submits through herdr's own prompt machinery;
   agent verbs accept a pane id as target; herdr **persists the session layout on disk**
   and restores every tab/pane on server start.

### The design

- **Pane binding is the stable handle** (`panebinding.go`). Start persists pane/tab/
  workspace ids, launch mode, exact session name, and a timestamp in the meta sidecar
  (`GC_HERDR_*` keys). All name→pane resolution funnels through `resolveBinding`:
  registry name first (mapped via `herdrAgentName`), then the sidecar binding verified
  by a live `pane process-info` probe. Confirmed-gone panes clear the binding (pane ids
  recycle); transport errors clear nothing.
- **Launch modes** (`launchspec.go`): a clean invocation of a supported kind (claude,
  codex, …; no shell metachars) goes through `agent start --kind` after waiting for the
  pane's shell prompt (rc-init spawns foreground children; `agent_pane_busy` retries
  back off 1s/2s/4s because herdr's own prompt detection lags the process table).
  Everything else is typed into the pane as `exec /bin/sh -c <cmd>` so the pane dies
  with the command (tmux parity), waiting until the wrapper (or an exec'd root) is
  observed running. Empty command = the pane's shell IS the session.
- **Mode-aware liveness**: a busy pane (foreground child, or root that is no longer a
  shell) always reads running. A `bindModeAgent` pane at a bare prompt past a 3-minute
  launch grace means the agent EXITED — it is **reaped** (pane closed, binding cleared):
  nothing else ever removes an ephemeral wisp's pane (unique tab label ⇒ no future
  Start recycles it; not-running ⇒ no Stop is issued), which leaked one zsh per
  completed wisp. A `bindModeShell` pane runs while it exists.
- **Unknown is not absent**: `ObserveLivenessWithError` (and the Start guard) sort a
  session read into running, confirmed absent, or unknown; a failed read is unknown
  (an error wrapping `ErrRuntimeUnavailable` and the cause, never a partial
  Liveness), so the worker defers instead of treating the session as gone. Absent
  needs an answered read, or a server socket that is missing or refuses a connect
  (`serverEndpointAbsent`, dial only so Windows works); an unreadable pane-root
  identity never takes that route, as the server answered, and neither does a read that
  a deadline or cancellation ended. A pane is gone only by a
  typed herdr `not_found`/`*_not_found` code (e.g. `pane_not_found`), never by error
  text. herdr reports no object identity, so there is no fresh-read trait. Residual: a transport fault that also
  refuses connects reads as absent, as the tmux provider's dead-server read does.
- **Start ordering matters**: the sidecar is seeded from cfg.Env AND provisionally
  bound BEFORE the (now seconds-long) launch — reconcile ticks that fire mid-boot read
  both stores, and an unseeded sidecar makes the ownership check roll the fresh runtime
  back ("live runtime belongs to another session"). The binding is re-persisted after
  launch (adoption may land on the holder's pane).
- **Placement** (`ensurePlacement`): find-or-create workspace; close EVERY stale tab
  carrying the session's label; create the tab with cwd+env baked into its root shell
  pane — that root pane is the agent's pane (there is no stray pane to close anymore).
- **Names** (`agentname.go`): `herdrAgentName` maps gc names deterministically
  (lowercase, charmap to `-`, 24-char head + fnv32 hash beyond 32). The sidecar's
  exact-name record is the reverse map; `ListRunning` enumerates bound sessions first
  and appends unmapped (foreign) registry agents.
- **Delivery**: `deliverNudge` targets the pane id via native `agent prompt`
  (registered agents), falling back to paste+Enter for unregistered panes.
  `WaitForIdle` uses `agent wait --until idle`. `Peek` reads via `pane read`.
- **Startup delivery** (`deliverStartupTurn`, gas-90h): the FIRST turn opts into
  submission confirmation — `agent prompt --wait --until working/done/blocked`
  — because a freshly-booted TUI can swallow the submit CR while the un-waited
  prompt reports ok (text typed-but-unsubmitted, agent stranded idle). The two
  failure verdicts are handled differently, because herdr's `--wait` only
  reports `timeout` once its 5000ms observed-state-change gate has already
  passed: `agent_prompt_stalled` (no state change at all) recovers with one
  explicit `send-keys Enter` plus a confirming wait, never a re-prompt — but
  only after `agent get` confirms the agent really is `idle`, since an agent
  already parked on a dialog is equally unchanging and would take the Enter as
  an answer; `timeout` (submitted, but no confirming
  state inside the bound) sends no keys, since the agent may be mid-turn or
  `blocked` on a dialog an Enter would answer. Either way an unconfirmed
  delivery is recorded on the sidecar
  (`GC_HERDR_STARTUP_DELIVERY_UNCONFIRMED`, cleared unconditionally by the next
  `Start`) and stderr. Every bound here is the shared boot budget
  (`startupBootBudgetMS`, 60s), not the 15s shell-prompt bounds. Mid-session
  nudges keep the fast un-waited form. The first turn's paste fallback is for
  raw and bare-shell panes only: a kind launch's pane with no named agent is
  one whose agent exited, and the shell that outlived it would run the turn as
  commands, so that turn is recorded as undelivered instead.
- **Startup dialogs** (`startup_dialogs.go`, #7027): when
  `runtime.ShouldAcceptStartupDialogs` holds, Start runs the shared
  startup-dialog matcher on the launch's own pane, mirroring tmux's
  `launchOrchestration`: one pass before the readiness wait, and one after it
  for dialogs drawn after the first prompt. herdr ≥0.8.2's `agent start` exits
  `agent_not_ready` once it reads the new agent as blocked on such a dialog;
  that counts as a launch only while herdr's registry still lists an agent on
  the pane. The readiness wait names `blocked` too (`--until idle/done/blocked`),
  so an agent parked on a dialog ends it at once instead of holding it past
  Start's deadline. A trust dialog the last pass could not confirm withholds
  the first turn, recorded on the marker, because its submit Enter would
  answer the dialog. A ctx that has ended by the end of a pass fails Start,
  except a deadline in the readiness wait or the pass after it on a session
  that is still up: like tmux's `ignoreDeadlineIfSessionAlive`, Start then
  returns nil and records the undelivered first turn. After the passes Start
  checks that the session survived them (tmux's Step 5): a dialog answer can
  end the agent (the rate-limit step selects Stop), so a kind launch whose
  agent herdr no longer lists, or a raw launch whose pane is gone, fails Start
  with `runtime.ErrSessionDiedDuringStartup`.

### Operational gotchas (learned in production, 2026-07-26)

- herdr **restores the saved layout** (`~/.config/herdr/sessions/<name>/session.json`)
  on server start — after a storm or provider era, archive/delete it or you boot into
  dozens of stale panes (the reaper cleans bound ones; foreign ones need `pane close`).
- The herdr server dies with the supervisor's process group on
  `launchctl kickstart -k` — expect a server restart + layout restore + re-adoption
  wave after supervisor restarts.
- `gc rig suspend` holds pack agents but NOT city.toml `[[named_session]]`s pointing at
  the rig; those respawn (mode=always) until their mode changes or the rig's sessions
  are closed.
- **Every herdr CLI call is bounded, and a timeout is never read as absence.** All
  invocations go through one runner (`runWithin`) with a deadline (30s by default; a verb
  that carries its own `--timeout` gets that timeout plus a 10s margin), and `cmd.WaitDelay`
  so a grandchild holding stdout cannot hold the call past its kill. An exec that ended on
  its deadline or its caller's cancel reports `context.DeadlineExceeded` / `context.Canceled`
  and never the killed process's stderr or exit status, which would otherwise read as
  "session gone". `Start`'s existence check surfaces such an error instead of treating the
  session as absent, so a stalled herdr cannot make a live session look new (a second
  pre_start, placement and agent launch); `ListRunning` has its own 25s walk deadline and,
  on expiry, returns the names it verified plus an unwrapped `*runtime.PartialListError`;
  server bring-up is single-flight (one launch, every waiter shares the result, a waiter's
  own ctx only ends its own wait). The bool-only methods (`IsRunning`, `ProcessAlive`,
  `ObserveLiveness`) still collapse a timeout to false, so a caller that acts destructively
  on false must sit behind the fence in `cmd/gc/reconcile_session_fence.go` or use a
  three-valued read; several session-bead and doctor paths do not yet (tracked separately). A test (`TestExecSitesAreAllowListed`) fails
  on any new `exec.Command` in the package outside the runner, the detached server launch
  and the interactive client `Attach` runs.
- Verification history: unit suite runs against a fake-0.7.5 shell-script herdr
  (`panebinding_provider_test.go`); live tests cover occupant swap, raw sessions, a
  real claude kind-path boot, and the full provider conformance suite. Production
  soak results live on bead az-405.

## Implemented (2026-06-29) — PRE-0.7.5, historical
`internal/runtime/herdr/`: `client.go` (herdr CLI client), `provider.go` (the full
`runtime.Provider` + `ServerLifecycleProvider`), `capabilities.go` (`IdleWaitProvider` →
native `agent wait`, `ImmediateNudgeProvider`), `provider_live_test.go` +
`conformance_test.go`. Registered as the `"herdr"` runtime in `cmd/gc/runtime_registry.go`;
the full `cmd/gc` binary builds clean (cgo/ICU). **Passes the full `runtimetest` Provider
conformance suite + a live integration test against herdr 0.7.1.** One bug surfaced & fixed
by conformance: some herdr verbs return an empty body on success, so `run()` treats
whitespace-only output as a no-payload success.

**Layout — one space per agent (2026-06-29):** `Start` places each agent in its **own tab** under a
**per-rig (or per-town) workspace** — workspace = the rig (`<rig>--…`), else the town (`<town>__…`, or a bare agent name, which takes the city name), tab =
the agent (segment after the last `__`); see `workspaceTabFor`. herdr auto-spawns a stray shell pane
on `workspace`/`tab create`, so `Start` closes it, leaving the tab holding only the agent. Find-or-
create of the shared rig workspace is mutex-serialized so concurrent same-rig Starts don't race to
duplicate it. Teardown needs no special handling: closing the agent's pane drops its tab, and the
last tab's workspace (herdr collapses empties). This replaces the earlier default that tiled every
agent as a **pane** in one shared tab.

**To select it:** set the runtime to `"herdr"` (the same selector that picks tmux/k8s/ssh) —
per-agent, per-rig, or city default. tmux stays the default + fallback. **Pilot safely:** flip
`city.toml` to herdr but pin the **mayor to tmux** first (don't run the orchestrator on an
unproven runtime — a wedge can't self-recover); bake, then drop the override. Omitted optional
capabilities (Relaunch/ProcessTableScanner/InterruptBoundaryWait/Dialog) degrade gracefully.

**Goal:** add **herdr** (<https://herdr.dev>) as an **opt-in** runtime provider alongside
tmux / ssh / k8s, selectable through the existing runtime registry. NOT a tmux replacement —
an additive backend, piloted on low-stakes agents first.

## Validated against herdr 0.7.1 (live smoke test, 2026-06-29)
Probed the installed `herdr 0.7.1` and ran a sandboxed smoke test (isolated named session →
`agent start` a throwaway process → exercise the verbs → cleaned up). Confirmed against reality —
this supersedes the doc-derived guesses in the tables below.

**Works now, over the JSON socket API (clean request/response):**
- `Provider.Start` ← `herdr agent start <name> --cwd PATH --env K=V --no-focus -- <argv>`
  (returns `pane_id`/`workspace_id`/`terminal_id`; **agents are addressable BY NAME** → 1:1 with
  gascity sessions — cleaner than the pane-id path).
- `IsRunning`/`ListRunning` ← `agent list` / `agent get <name>`.
- `ProcessAlive` + the hard-kill PID ← `pane process-info` → `shell_pid` + the full foreground
  process tree (argv/cmdline/cwd/pid). Excellent — covers both.
- `Nudge` ← `agent send <name> <text>` (literal) or `pane run` (text+Enter); `SendKeys` ← `pane send-keys`.
- `Peek` ← `agent read --source visible`. **CORRECTION:** `visible` = current rendered screen
  (what `fingerprint.go` needs); `recent`/`recent-unwrapped` are **scrollback only** (returned empty
  until lines scroll off). Full history = `recent-unwrapped` + `visible`.
- `WaitForIdle` ← `agent wait <name> --status idle --timeout MS` (native).
- `Attach` ← `pane get` (the session's tab), `tab focus`, then the full client `herdr --session <city>` (not `agent attach`, which has no mouse select or link clicks).

**New finding — startup ordering:** a named session's **server must be running before any
subcommand can reach its socket** (`herdr --session <name> <cmd>` → `NotFound` otherwise). So
`Provider.Start` must ensure the session-server is up first. Maps to `ServerLifecycleProvider.
ConfigureServer` = own one shared herdr session-server (≈ the tmux `-L gc` server), one agent/pane
per gascity session. (`herdr server` works headless but prints a "did you mean the TUI?" hint —
find the blessed headless-start invocation.)

**Confirmed gaps (real in 0.7.1):** no signal API (soft interrupt = `send-keys ctrl+c`; hard kill
via process-info PID); no per-session KV (`report-metadata` is display-only + ttl) → sidecar file;
no `ClearScrollback`; `IsAttached`/`GetLastActivity` not directly exposed (infer / best-effort).

**Bonus confirmed:** native `agent_status` + `agent wait` + `report-agent` (a bare bash loop shows
`unknown`; real agents populate via detection manifests) — the liveness-improvement upside is real,
not just docs.

---

> Doc-derived mapping below (pre-validation); the tables are still accurate except where the
> validation section above corrects them (Peek source; the first-class `agent` command).

## Why it's a clean fit
`internal/runtime` already abstracts the multiplexer: a core `Provider` interface
(`runtime.go:119`) + ~11 optional capability interfaces, with backends for **tmux, ssh, k8s,
exec, subprocess, hybrid, fake**. Backend selection is name-based via
`internal/runtime/registry` ("builtin providers register from `cmd/gc`; pack-declared runtimes
register during city load"). So adding herdr is: implement the contract → `registry.Register
("herdr", factory)` → pass the `runtimetest` conformance suite. `internal/runtime/tmux/`
(~290 LOC) is the reference impl. **The "setting" the request wants largely already exists** —
herdr just becomes another selectable runtime name.

## herdr surface (CLI + local socket API)
- Socket: unix `~/.config/herdr/sessions/<name>/herdr.sock`, newline-delimited JSON,
  request/response **plus push event subscriptions**, no auth (local). Injects `HERDR_*` env
  into managed processes (caller env otherwise passes through).
- Primitives: `workspace.create/close`, `pane.split/run/send_text/send_keys/read/close/get/
  list/process_info`, `wait agent-status`, `wait output`, `events.subscribe`
  (`agent_status_changed`, `output_matched`, `pane.exited`, …), `server.stop/reload_config`,
  `pane.report_agent` (native agent state).

## `Provider` method → herdr mapping (24 methods)
| gascity method | herdr | notes |
|---|---|---|
| `Start` | `workspace.create`/`pane.split` (`cwd`, `env`, `--no-focus`) + `pane.run` | headless via `--no-focus`/`--no-session` |
| `Stop` | `workspace.close` / `pane.close` | idempotent |
| `Interrupt` | `pane.send_keys ctrl+c` | ⚠ keystroke, not a real signal (see Gaps) |
| `IsRunning` | `workspace.get`/`pane.get`/`workspace.list` | ✅ |
| `IsAttached` | — | ⚠ no dedicated query (Gaps) |
| `Attach` | `herdr --session <name>` / `terminal attach` | ✅ |
| `ProcessAlive` | `pane.process_info` (PID, fg pgroup, argv) → match `processNames` | ✅ |
| `Nudge` | `pane.run` (text+Enter) / `pane.send_text` | ✅ |
| `SetMeta`/`GetMeta`/`RemoveMeta` | — | ⚠ no general KV (Gaps) |
| `Peek(name, lines)` | `pane.read --source recent-unwrapped --lines N` | ✅ (also `--source detection`) |
| `ListRunning(prefix)` | `workspace.list` + label/name-prefix filter | ✅ orphan detection |
| `GetLastActivity` | tracker-maintained (activity.go): polls `agent.list`, stamps observed changes | ✅ implemented (see Gaps 3 for the rules) |
| `ClearScrollback` | — | ⚠ not in docs; best-effort (Gaps) |
| `CopyTo` | host-side fs copy into pane `foreground_cwd` | ✅ provider-agnostic |
| `SendKeys` | `pane.send_keys` | ✅ exact match (`enter`/`esc`/`ctrl+h`/…) |
| `RunLive` | re-issue `pane.run` for session_live cmds | ✅ |
| `Capabilities` | provider self-reports | ✅ |

## Capability interfaces → herdr
| capability | herdr | |
|---|---|---|
| `IdleWaitProvider.WaitForIdle` | `wait agent-status --status idle` / `events.wait` | ✅✅ **native** |
| `InterruptBoundaryWaitProvider` | `wait output --match "<turn_aborted>"` / `events.wait output_matched` | ✅✅ **native** |
| `ImmediateNudgeProvider.NudgeNow` | `pane.send_input`/`pane.run` (no wait-idle) | ✅ |
| `DialogProvider.DismissKnownDialogs` | `pane.read --source detection` + `pane.send_keys` | ✅ |
| `RelaunchProvider.Relaunch` | `pane.run` new agent cmd in the warm pane | ✅ (respawn-in-place) |
| `ProcessTableScanner` | host `/proc`/`ps` scan for `GC_SESSION_ID` (+ `pane.process_info` for PID map); `TerminateRuntime` = OS kill | ✅ host-side, provider-agnostic |
| `ServerLifecycleProvider` | `server.reload_config` / `server.stop` + per-session socket | ✅ (= the tmux server / `-L gc`) |
| `InteractionProvider` | `pane.read` + `pane.send_keys`, or `agent_status=blocked` + `report_agent` | ◑ partial |
| `InterruptedTurnResetProvider` | `pane.send_keys` (Gemini-specific) | ✅ |
| `TransportCapabilityProvider` | self-report | ✅ |
| `ExecProvider.Exec` | — | ⚠ skip (optional; falls back to dedicated verbs) |

## Gaps (and bridges)
1. **Per-session metadata** (`SetMeta/GetMeta/RemoveMeta`) — herdr's `report_metadata` is
   display-only, not a KV. gascity uses meta for **drain signaling** + **config-fingerprint
   storage**. **Bridge:** a tiny host-side KV keyed by session name (a file under the city
   runtime dir). Low risk, fully owned by the provider.
2. **`IsAttached`** — no dedicated query. **Bridge:** parse `herdr status` / infer from
   `pane.get`; or return false (the contract permits "attach detection unsupported").
3. **`GetLastActivity`** — no timestamp anywhere in the API. **Bridged (implemented,
   activity.go):** a lazily started tracker polls `agent.list` and stamps per-session
   activity from what polls OBSERVE — first observation, any agent-status change, and
   (only for status `unknown`, where herdr cannot classify the pane) a moved output
   `revision` counter. `working` reads as continuously active — a status that sits at
   working emits no transitions, and stamping only transitions would hand the
   progress-stall/idle nets a live agent to kill. Events are never a stamp source
   (herdr replays a backlog to every new subscription; 0.7.3 also offers **no**
   output-changed subscription — `events.subscribe` rejects it) — the session-event
   stream only accelerates the next poll. Detected-idle revision ticks (TUI redraws) do
   not stamp, so idle detection cannot be poisoned. Live caveat: 0.7.3 moves the
   revision only while a client renders the pane — a headless server (gc's normal
   mode) holds it at 0, so the unknown-status leg contributes exactly when someone is
   attached, and detected agents carry the tracker everywhere else.
   `CanReportActivity=true`; `NeedsClaimBackstop=true` keeps the reconciler's
   stalled-claim nudge backstop active (activity restores idle visibility, not
   startup-paste redelivery).

   **Raw-launched sessions.** herdr lists a Raw-launched pane with no registry name,
   so the tracker and the event stream skip it and `idle_timeout` / the progress-stall
   recycle never fire. The sidecar binding bridges it, in `panebinding.go`
   (`rawFillCandidates`, `ownedBinding`). An unnamed listing entry is a *candidate*
   for session S only if: **V1** S's launch mode is `shell`; **V2** the entry's pane id
   is non-empty and is S's sidecar pane; **V3** exactly one binding of any mode claims
   that pane and the entry is the only listing of it; **V4** the sidecar tab and the
   listed tab do not both exist and differ. **Name wins:** a named entry holding
   `herdrAgentName(S)` drops the candidate, a named entry on the pane belongs to its
   registry owner, and two candidates that fold to one registry name are both dropped.
   **V5** a candidate is trusted only after F6's read-only owned-incarnation proof
   (`ownedBinding`: the sidecar still names the pane, herdr still has it, and its
   current root is the recorded pid plus start identity; a legacy or partial identity,
   a probe error or a gone pane is not owned). F6 owns the pair; F7 consumes its
   ownership verdict, adds no identity code, and never clears a binding or closes a pane.

   *Activity:* each poll takes a fresh sidecar snapshot and proves each candidate
   outside the tracker mutex under its own `activityPollTimeout` deadline; a proven
   Raw entry is keyed by `herdrAgentName(S)` and stamped like a named one, and an
   unproven one is simply absent (activity zero). *Events:* a **fill** (pane → S) opens
   only in the cycle's initial listing, after V1-V5 and **before** the dial and
   `events.subscribe`, so no frame can reach a fill whose proof did not precede its
   subscription. The relist only decides: it retires fills the candidate stage no
   longer produces, and restarts the cycle when a candidate proves and is not yet
   subscribed (a failed proof forces nothing). A `pane.agent_status_changed` frame on a
   fill gets one fresh proof after the frame (bounded by `sessionEventProofTimeout`):
   proved, it carries Session S; otherwise Session `""` and the fill is retired (the
   fill and the pane's `subscribed` mark are dropped so the relist re-proves it).
   `pane_exited`, `pane_closed`, `pane_agent_detected` and `pane_created` frames on a
   Raw pane stay unattributed and cost no proof; a Raw session's unplanned death is
   recovered by resync or patrol, and no latency bound is promised or implied.

   *Version obligation.* The frame contract rests on two properties of the vetted
   herdr, **0.9.5 (commit `2ecf19a92fc3a7fff75b6ce3655ef04f4625ec01`)**: a
   subscription never delivers a frame generated before the request was accepted
   (`src/api/server.rs` `stream_subscriptions`, `src/api/subscriptions.rs`; the docs'
   "do not replay events retained before that point"), and no pane id is reissued
   inside one server lifetime (`src/layout.rs` `NEXT_PANE_ID`, `src/workspace.rs`
   public pane numbers). Nothing in Go detects a herdr upgrade. Before the validated
   version line at `docs/reference/herdr-provider.md:47` moves, re-read those anchors
   against the new tag and gather actual live evidence of both properties on that
   version; no runnable test in the tree stands in for it. Tracked by `ga-cahsdknn`.
4. **`ClearScrollback`** — not in the API. **Bridge:** best-effort no-op (contract allows), or
   close+respawn the pane on restart.
5. **Signals** — only keystroke `ctrl+c` (no signal API). **Bridge:** soft `Interrupt` =
   `send_keys ctrl+c`; hard kill (`Stop` / `TerminateRuntime`) = OS kill via
   `pane.process_info` PID (gascity already OS-kills by PID — e.g. wedge recovery).
6. **`ExecProvider`** — no capture-stdout+exit one-shot. **Skip it** (optional; the carrier
   falls back to the dedicated wire verbs Peek/SendKeys/Nudge).

## Upsides over tmux (worth the pilot)
1. **Structured JSON socket API + error codes** vs scraping tmux text output (brittle).
2. **Native push events** (`events.subscribe`) — gascity **polls** today for liveness/wedge
   detection. `pane.exited` → instant dead-agent detection; `agent_status_changed` →
   real-time. **Directly relevant to this town's repeated wedged-agent incidents.**
   *Implemented:* `events.go` exposes this as `runtime.SessionEventProvider` (self-healing
   subscribe loop, resync-on-reconnect, level-triggered contract — the server replays a
   recent-event backlog to every new subscription, so events are hints to re-poll, never
   authoritative transitions).
3. **Native agent-state** (`agent_status` working/idle/done/blocked, `--source detection`,
   `wait agent-status`/`wait output`) maps *directly* onto `IdleWaitProvider` /
   `InterruptBoundaryWaitProvider` (tmux implements these by polling/scraping). The
   incident-prone `fingerprint.go` stuck-detection could be augmented by herdr's native model.

## Recommended approach
1. `internal/runtime/herdr/` — implement `Provider` (mirror `tmux/`), driving a thin
   newline-JSON client over the unix socket (+ CLI fallback).
2. `registry.Register("herdr", factory)` in the `cmd/gc` wiring.
3. Expose via the **existing** runtime-selection setting (per-agent / per-rig / city default —
   the same field that picks tmux/ssh/k8s). herdr is opt-in; tmux stays default.
4. Implement the gap bridges (sidecar meta KV; PID-based hard-kill).
5. Pass `runtimetest`/`fake_conformance_test`-style conformance + a herdr integration test.
6. **Pilot** on one low-stakes agent (a dog, or a single rig's witness) behind the setting;
   watch liveness/wedge detection specifically; promote only when it's boring.

## Effort
Comparable to the tmux provider (~300–500 LOC) + the socket client + 4 small gap bridges.
A contained PR; the conformance suite de-risks correctness. The biggest *value* lever is #2/#3
(events + native agent-state) — potentially a real improvement to wedge detection, not just
multiplexer parity.
