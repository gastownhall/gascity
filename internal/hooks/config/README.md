# Hook Event Vocabulary

Gas City wires per-provider hook configs into a small set of coordination
commands (`gc prime --hook`, `gc handoff --auto`, and prompt-submit
`gc hook run --timeout 15s --timeout-exit-code 0 -- ...` wrappers around
`gc nudge drain --inject` / `gc mail check --inject`). Each provider names its hook events differently;
this document maps Gas City's canonical events to the provider's native
name for each, plus where the wiring lives on disk.

The mapping exists primarily so future contributors can audit coverage
gaps at a glance — see [`gastownhall/gascity#672`](https://github.com/gastownhall/gascity/issues/672)
("non-Claude provider parity") for the audit that motivated it.

## File layout

Provider hook configs live in two places:

- `internal/hooks/config/claude.json` — Claude-specific settings (this directory).
- `internal/bootstrap/packs/core/overlay/per-provider/<provider>/…` — every other
  provider, scoped under that provider's expected dotfile path
  (e.g. `codex/.codex/hooks.json`, `cursor/.cursor/hooks.json`).

Installation walks the pack overlay during `gc start` / `gc rig boot`,
materializing the per-provider files into each agent's working directory.

## Event mapping

✓ = wired today. — = not wired (either the provider does not expose
the event, or it does but Gas City has not opted in yet).

| Canonical event | claude | codex | cursor | copilot | gemini | antigravity | opencode | omp | pi | kimi |
|---|---|---|---|---|---|---|---|---|---|---|
| session start    | `SessionStart` ✓ | `SessionStart` ✓ | `sessionStart` ✓ | `sessionStart` ✓ | `SessionStart` ✓ | `PreInvocation` ✓ | `session.created` ✓ | `session_start` ✓ | `session_start` ✓ | `SessionStart` ✓ |
| pre-compaction   | `PreCompact` ✓   | `PreCompact` ✓   | `preCompact` ✓   | `preCompact` ✓   | `PreCompress` ✓  | — | `session.compacted` ✓ | `session_compact` ✓ | `session_compact` ✓ | — |
| user prompt submit | `UserPromptSubmit` ✓ | `UserPromptSubmit` ✓ | — | — | — | — | — | — | — | — |
| before agent run | —                | —                | —                | —                | `BeforeAgent` ✓  | `PreInvocation` ✓ | —                | `before_agent_start` ✓ | `before_agent_start` ✓ | — |

### Gas City command bindings

For each provider where a row above is ✓, the wired command is one of:

- **session start** → `gc prime --hook` (loads context, drains hooks).
- **pre-compaction** → `gc handoff --auto "context cycle"` (capture state
  before the provider compacts the conversation).
- **user prompt submit** / **before agent run** → bounded `gc hook run`
  wrappers around `gc nudge drain --inject` and/or `gc mail check --inject`
  (inject pending agent-to-agent messages into the upcoming prompt without
  letting a wedged data-plane command block the provider hook).

Some providers fold both injection commands into a single hook entry;
others split them. The exact wiring lives in the per-provider config —
this README only documents the event vocabulary, not the command shape.

Antigravity currently exposes `PreInvocation` for before-model-call
injection. Gas City wires prime, nudge-drain, and mail-check through
separate named `PreInvocation` hooks in `.agents/hooks.json`; no
pre-compaction hook is installed because Antigravity does not expose one.

## Adding a new provider hook

1. Find the provider's native event name in its documentation. Do not
   guess — wiring a non-existent event silently no-ops and looks fine in
   review.
2. Add an entry to the provider's hook config file under the right path
   (see "File layout" above). For new providers, create the directory
   under `internal/bootstrap/packs/core/overlay/per-provider/<provider>/`.
3. Update the event table above with the new row or column.
4. If the provider supports `BuiltinProviderSpec.SupportsHooks` in
   `internal/worker/builtin/profiles.go`, flip it to `true` for that
   provider.

## Known gaps

- **cursor and copilot user prompt submit** — Cursor's `beforeSubmitPrompt`
  and Copilot CLI's `userPromptSubmitted` exist but are deliberately not
  wired. Copilot ignores command-hook output for these events, and Cursor's
  `beforeSubmitPrompt` can only return `continue`/`user_message` (its hook
  output must be JSON). `gc nudge drain` and `gc mail check` treat a
  successful stdout write as delivery: they terminalize the drained nudges
  and archive auto-handoff mail. With the output discarded, every item they
  print is lost. The plain (non-`--inject`) `nudge drain` acks what it prints
  too, so there is no safe form of either command to run from these hooks.
  Queued nudges still reach these sessions through the supervisor's nudge
  dispatcher (or the per-session poller), which types them in. These
  providers lose prompt-time mail injection; the old hooks printed and
  archived mail the provider then discarded, so unread mail now stays unread
  until the agent checks it.
  `TestDiscardedOutputOverlaysRunNoConsumptiveHooks` pins it. Overlay staging
  never removes a hook, so `Install` replaces every released Copilot copy and
  every released Cursor copy from v1.3.0 on that still runs them (backing the
  old bytes up to `.bak`). The two Cursor documents released before v1.3.0 are
  left alone, and `TestInstallLeavesUnadoptedReleasedHooks` pins that. The
  frozen shapes live in `released_hook_shapes.go` and
  `TestInstallUpgradesReleasedDiscardedOutputHooks` pins them.

- **kiro pre-compaction** — Kiro's hook config (under
  `.kiro/agents/gascity.json`) wires `agentSpawn` and `userPromptSubmit`
  but has no pre-compaction event. Kiro does not currently document a
  hook fired before context compaction; add a row here and wire
  `gc handoff --auto` if/when Kiro exposes one. Tracked under the parent
  audit (#672 gap 3).
