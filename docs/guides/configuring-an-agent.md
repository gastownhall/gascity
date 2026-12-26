---
title: Configuring an Agent
description: The five axes of an agent — harness, model, upstream, transport, runtime — and how to set each in city.toml / agent.toml.
---

The [Agents tutorial](/tutorials/02-agents) shows the fast path: drop an
`agent.toml` with a `provider` and a prompt, and sling work to it. This guide is
the how-to reference for everything you can tune underneath that — the
**five independent axes** of an agent — with a deep dive on the **upstream**
axis (who serves the model), which is the newest knob.

For the exact field list and types, see the generated
[Config Reference](/reference/config). This guide explains *how the pieces fit*;
the reference is the authoritative spec.

## The five axes

An agent is the composition of five orthogonal choices. You set each one
independently — change the model without touching the harness, switch who serves
the model without changing the box, and so on.

| Axis | Question | Where you set it | Example |
|------|----------|------------------|---------|
| **Harness** | which agent CLI? | agent `provider` | `provider = "claude"` |
| **Model** | which model label? | agent `option_defaults.model` | `option_defaults = { model = "sonnet", effort = "low" }` |
| **Upstream** | who serves the model? | agent `upstream` + `[upstreams.<name>]` | `upstream = "bedrock"` |
| **Transport** | how does gc drive it? | agent `session` | `session = "acp"` |
| **Runtime** | where does it run? | city `[session] provider` / `GC_SESSION` | `provider = "k8s"` |

> **A note on the word "provider."** It is overloaded by history. In an
> `[[agent]]` / `agent.toml` block, `provider` selects the **harness** (the agent
> CLI — `claude`, `codex`, …). In the city `[session]` block, `provider` selects
> the **runtime backend** (where sessions run — `tmux`, `k8s`, …). They are
> different axes; this guide always says "harness" or "runtime" to disambiguate.

The first three axes (harness, model, upstream) are per-agent. Transport is
per-agent. Runtime is city-/environment-wide (every session in a city runs on
the same backend).

## Axis 1 — Harness (`provider`)

The harness is the agent CLI gc launches and drives. Gas City ships built-in
presets for the popular ones — `claude`, `codex`, `gemini`, `grok`, `kimi`,
`cursor`, `copilot`, `amp`, `opencode`, and more — so the minimal agent is just:

```toml
# agents/reviewer/agent.toml
dir      = "my-project"
provider = "codex"
```

Each preset defines the command, default args, resume behavior, prompt
delivery, and the model + upstream contracts (below). Customize one with a
city-level `[providers.<name>]` block: a same-named block merges over the
built-in (you set only what you change), and a differently-named one can inherit
from any provider via `base`:

```toml
# city.toml — customize the built-in claude harness
[providers.claude]
args = ["--verbose"]            # everything else inherits from builtin:claude

# …or define a new harness that inherits from a built-in
[providers.claude-fast]
base            = "builtin:claude"
option_defaults = { model = "haiku" }
```

When `command` points to a launcher wrapper, also set `resume_command` to
invoke that wrapper with the harness's resume arguments and `{{.SessionKey}}`.
The inherited resume command is a separate setting; changing `command` alone
can leave resumed sessions launching the original executable.

If a wrapper redirects the harness to a private configuration directory,
prepare required startup state in that directory too. Verify a fresh interactive
launch as well as resume: a non-interactive prompt can skip first-run screens
that would block an interactive agent.

A wrapper that picks that directory at launch must also say which one it
picked. Otherwise a session can resume a conversation the new directory does not
hold. Set `transcript_probe_command` to a command that makes the same choice:

```toml
# city.toml
[providers.wrapped]
base                     = "builtin:claude"
command                  = "launch-agent"
resume_command           = "launch-agent --resume {{.SessionKey}}"
transcript_probe_command = "launch-agent --print-transcript-root"
```

Before each start that could resume, Gas City runs the command with the launch's
environment and working directory, plus the stored key in
`GC_PROBE_SESSION_KEY`. It has 5 seconds to exit 0 and print:

```json
{
  "transcript_root": "/home/me/.agent-b/projects",
  "transcript_path": "/home/me/.agent-a/projects/app/3f2c.jsonl",
  "env": {"AGENT_HOME": "/home/me/.agent-b"}
}
```

| Field | Effect |
|---|---|
| `transcript_root` | Absolute path, and the only place searched. The session resumes if its transcript is there and starts fresh if not. |
| `transcript_path` | Optional. A fresh start tells the agent this path, as read only. |
| `env` | Optional. Added to the launch, so the wrapper keeps its choice. `GC_` names are ignored, and a change here never restarts a session as config drift. |

If the command fails, times out or prints anything else, Gas City logs the cause
and starts the session fresh.

Keep wrapper diagnostics out of the interactive terminal so they cannot overwrite
startup menu options. Match `process_names` to the executable actually running
inside the wrapper, and verify that Gas City still reports the agent alive after
startup and while it claims work.

For copy-paste setup of each built-in harness — the env vars it reads and the
direct / custom-endpoint / model permutations — see
[Harness Recipes](/guides/harness-recipes). See
[Understanding Packs](/guides/understanding-packs) for shipping a harness preset
as a reusable pack.

## Axis 2 — Model (`option_defaults.model`)

A harness exposes its configurable knobs through an **options schema**. The
`model` option is the common one; selecting a value injects the right CLI flags
for that harness — you pick an abstract label, the harness renders the flag.

```toml
# agents/reviewer/agent.toml
provider        = "claude"
option_defaults = { model = "sonnet", permission_mode = "plan" }
```

`option_defaults` is a map of option key → choice value. The provider's
`options_schema` declares the allowed choices and the `flag_args` each one emits
(see `ProviderOption` / `OptionChoice` in the [reference](/reference/config)).
This is why you write `model = "sonnet"` and not a raw `--model` flag: the schema
keeps the model selection portable and the flags server-side.

`model` is not an agent field of its own: set it with `option_defaults` (a
`--model` flag in `args` works too). A top-level `model = "sonnet"` in
`agent.toml` is ignored without a warning. In a legacy city's `city.toml`
`[[agent]]` block it is an unknown field: `gc config show` warns about it and
`gc start --foreground` refuses to start.

### Reasoning effort (`option_defaults.effort`)

`effort` is an options-schema key like `model`. Its tiers are
`low · medium · high · xhigh · max`, and the harness renders the matching flag
(for `claude`, `--effort <tier>`). The builtin `claude` harness defaults to
`permission_mode = "unrestricted"` (`--dangerously-skip-permissions`) and
`effort = "max"` (`--effort max`), so set `effort` explicitly when you want
cheaper, faster turns. Three places set it:

```toml
# city.toml — every agent on the claude harness
[providers.claude]
base            = "builtin:claude"
option_defaults = { effort = "high", model = "sonnet" }
```

```toml
# agents/reviewer/agent.toml — one agent
provider        = "claude"
option_defaults = { effort = "low" }
```

```toml
# city.toml — one agent you don't own, such as one from an imported pack
[[patches.agent]]
name            = "mypack.planner"   # <import binding>.<agent>
option_defaults = { effort = "medium" }
```

Agent keys win over provider keys, so the reviewer above runs at `low` while
other claude agents run at `high`, and a patch's keys merge into the agent's
own. A patch needs `name` and targets that one agent (`rig = "*"` reaches it
in every rig); there is no wildcard for all agents, so use
`[providers.claude]` for a city-wide default. Set `effort = ""` to launch
without an `--effort` flag at all, leaving the choice to Claude Code.

An agent's `args` can select an option too: `args = ["--effort", "high"]`
launches at `high`, ahead of any `option_defaults`. An agent's `args` replace
the provider's `args`.

`gc config explain --provider claude` shows the provider-level resolved value
and which layer set it; it does not include agent-level `option_defaults`, so
an agent's own `effort` is read from its `agent.toml`.

A single step can override these for the session launched to run it: `opt_effort`
or `opt_model` metadata on the step's bead applies when that session launches (see
[per-dispatch provider options](/reference/specs/formula-spec-v2)). The options
are launch flags, so they stay with the session rather than the step: a warm
session that runs a later step, or a pool slot that claims a different ready bead
than the one it launched for, keeps the flags it launched with. Give steps that
need different options their own agent or pool, or set the same options on every
step that shares a pool or a `gc.continuation_group`.

### Permissions and sandbox (`option_defaults.permission_mode`, `option_defaults.sandbox`)

Nobody answers a permission prompt in an unattended session, so the built-in
`claude`, `codex`, `gemini`, `grok` and `antigravity` harnesses launch with
`permission_mode = "unrestricted"`. That default holds only while nobody restricts
the session: a permission setting that a provider or an agent writes replaces it,
unless it restricts nothing itself, as codex's `--ask-for-approval never` does.
For antigravity its mode counts; `sandbox` is passed beside the default, and what
the CLI makes of the two together is not known.

```toml
# agents/reviewer/agent.toml — reads, never writes, never stops to ask
provider        = "codex"
option_defaults = { sandbox = "read-only" }   # codex --ask-for-approval never --sandbox read-only
```

```toml
# agents/planner/agent.toml
provider        = "claude"
option_defaults = { permission_mode = "plan" }   # claude --permission-mode plan
```

A flag counts as much as the option, however the CLI lets you spell it:
`args = ["-s", "read-only"]` or `args_append = ["--permission-mode=plan"]`
replaces the default too, and launches as you wrote it. A provider's permission
flag also outlives an agent's `args`, which replace the provider's other args,
until the agent writes that setting itself.

A flag in the provider's `command` counts as well. gc reads a command line of plain
words: one command, or several joined by `;` or `&&` of which only the last runs the
harness, in bare words, `'...'` and `"..."`, with `$NAME` at most. A launch takes the
permission flags out there and adds those that hold. Any other line, one with a `--`
behind a launcher too, runs exactly as written, with the flags of the launch behind it,
and gc cannot tell which of them the harness gets. So beside such a line a restriction written elsewhere, as an option, in
`args` or on the agent, is a config error. Write a plain line, or write the restriction
into the line and nowhere else:

| `command` that is refused beside `sandbox = "read-only"` | Write instead |
|---|---|
| `sh -c 'cd src && codex "$@"' codex` | `cd src && codex` |
| `codex --search # with web search` | `codex --search`, and the comment in the TOML file |
| `codex 2>>codex.log` | `codex -s read-only -a never 2>>codex.log`, without the option |
| `codex; exec bash` | `codex -s read-only -a never; exec bash`, without the option |
| `aimux run codex --` | `aimux run codex -- -s read-only -a never`, without the option |

A permission flag anywhere in such a line replaces the default, and gc then adds none
of its own: `-a never` is there because codex would stop to ask without it. A
`resume_command` or `acp_command` beside the line needs the same flags.

The sandbox covers every command the agent runs, `gc` and `bd` included, so try
the agent's work under it before you rely on it. The T3 bridge
(`session = "t3bridge"`) runs every session with full access, so an agent with a
restriction does not start there.

Two settings that cannot both hold are a config error that names both, and the
whole config is refused: `unrestricted` beside a `sandbox`, or a `sandbox`
beside a mode that passes another one, as codex's `auto-edit` does. One key in
two layers is no conflict, since the agent's value wins over the provider's. To
run an agent unrestricted under a provider that writes a sandbox, lift the
sandbox on the agent:

```toml
option_defaults = { sandbox = "", permission_mode = "unrestricted" }
```

A permission option that cannot take effect is a config error as well: a value
the option does not offer, or an option the provider does not have, such as
`sandbox` on `claude`. Only `unrestricted` on a provider without modes is no more
than a warning. A session resumes with the permissions it started with, so a
provider's `resume_command` that names others than you wrote is a config error too.

A single step can ask for a permission too, with `opt_permission_mode` or
`opt_sandbox` metadata on its bead, but only where you wrote none. A step that
would change what you wrote, or whose option cannot take effect, gets no
session: its bead is labeled `human`, with the reason, and waits for a
correction (see
[per-dispatch provider options](/reference/specs/formula-spec-v2)).

`gc config explain --provider <name>` shows a default that gave way as
`not applied`, with the setting that replaced it.

Write a restriction in the Gas City config, where these rules can see it:

| Written in | What a session does with it |
|---|---|
| The CLI's own files: `~/.codex/config.toml` or a codex profile, `defaultMode` in `.claude/settings.json` | Launches unrestricted: the built-in default overrides it |
| `start_command`, or an agent's `resume_command` | Runs the command exactly as written. Where a setting restricts the agent, the config loads only if the command is one that gc reads and carries the same flag |

## Axis 3 — Upstream (who serves the model)

**This is the newest axis.** The *model* is *what* you ask for; the *upstream* is
*who serves and resolves it* — direct Anthropic, Bedrock, Vertex, a self-run
proxy, an OpenAI-compatible gateway. Switching upstream changes the base URL and
credentials the harness talks to, **without changing the model, the harness, or
the box** — and (post-un-weld) without re-provisioning: it relaunches the agent
in the warm box.

### Declare an upstream, select it

Upstreams are named presets at the city level; an agent selects one by name.

```toml
# city.toml
[upstreams.bedrock]
description = "Anthropic models via AWS Bedrock"
base_url    = "https://bedrock.example.com/anthropic"
api_key     = "$AWS_BEDROCK_KEY"      # a $VAR ref — never inline a secret

[agent_defaults]
upstream = "bedrock"                  # city-wide default for every agent
```

```toml
# agents/reviewer/agent.toml — this agent overrides the default
upstream = "anthropic-direct"
```

Resolution order for an agent's upstream: agent `upstream` → `agent_defaults.upstream`
→ unset (no upstream env injected; the harness uses whatever is ambient).

### Abstract vs. raw — and why abstract is portable

An upstream can be written two ways, which compose:

**Abstract (portable).** `base_url`, `api_key`, and `auth_token` are
**harness-agnostic**. The resolver renders them onto *that harness's* env-var
names, declared by the harness as its `upstream_env` binding. So one upstream
works on any harness:

```toml
[upstreams.bedrock]
base_url = "https://bedrock.example.com/anthropic"
api_key  = "$AWS_BEDROCK_KEY"
```

- on a `claude` agent → `ANTHROPIC_BASE_URL` + `ANTHROPIC_API_KEY`
- on a `codex` agent → `OPENAI_BASE_URL` + `OPENAI_API_KEY`

The built-in harnesses ship their bindings out of the box (claude → `ANTHROPIC_*`,
codex → `OPENAI_*`, gemini → `GOOGLE_GEMINI_BASE_URL`/`GEMINI_API_KEY`, and so
on). A custom harness declares its own:

```toml
[providers.myharness.upstream_env]
base_url = "MYHARNESS_BASE_URL"
api_key  = "MYHARNESS_API_KEY"
```

> An abstract field with **no** matching harness binding (and no override, below)
> is a **hard error**, never a silent no-op — you find out at resolution time,
> not when the agent quietly talks to the wrong endpoint.

**Raw (escape hatch).** When the abstract trio doesn't cover what a harness
needs, set raw env keys with `env`. They merge **after** the abstract render, so
they win:

```toml
[upstreams.bedrock]
base_url = "https://bedrock.example.com/anthropic"
api_key  = "$AWS_BEDROCK_KEY"

[upstreams.bedrock.env]
AWS_REGION                = "us-east-1"
CLAUDE_CODE_USE_BEDROCK   = "1"
```

### Gateway harnesses — the per-field override

Some harnesses are **gateways**: one CLI (e.g. `opencode`) fronts many upstreams
whose credential env var is *upstream-dependent* (`GROQ_API_KEY` for Groq,
`CEREBRAS_API_KEY` for Cerebras, …). Such a harness has no single binding to
declare. The upstream names its own target with the per-field `*_env` overrides:

```toml
[upstreams.groq]
api_key     = "$GROQ_KEY"
api_key_env = "GROQ_API_KEY"     # this upstream renders api_key to GROQ_API_KEY
```

Per-field precedence is: **upstream `*_env` override → harness binding → hard
error.** Native single-upstream harnesses stay fully abstract via their binding;
gateways supply the name themselves.

### Secrets and fingerprints

- **Secrets are never inlined.** Abstract and raw values may reference controller
  env vars with `$VAR` / `${VAR}`, expanded at resolution — so `api_key =
  "$ANTHROPIC_API_KEY"` keeps the secret out of `city.toml`.
- **Switching the upstream name** relaunches the agent in the warm box (it is a
  launch-half fingerprint change). **Rotating the key** within the same upstream
  moves no fingerprint — the resolved serving env is excluded from the hash, so a
  credential rotation never churns live sessions.

## Axis 4 — Transport (`session`)

The transport is *how* gc drives the harness. The default is **tmux** (gc sends
keystrokes and captures the pane). Set `session = "acp"` to drive the harness
over the [Agent Client Protocol](/reference/exec-session-provider) (JSON-RPC over
stdio) instead — the harness's resolved provider must declare `supports_acp = true`.

```toml
# agents/reviewer/agent.toml
provider = "claude"
session  = "acp"        # drive over ACP instead of tmux
```

## Axis 5 — Runtime (where it runs)

The runtime is *where* the session's box lives. It is selected city-wide via the
`[session]` block (or the `GC_SESSION` environment variable), not per-agent:

```toml
# city.toml
[session]
provider = "k8s"        # run every session in a Kubernetes pod
```

Built-in runtime backends: `tmux` (local, default), `subprocess` (local,
headless), `k8s` (pods), `ssh:user@host` (a remote box over SSH), and
`exec:<script>` (a pluggable [exec session pack](/reference/exec-session-provider)
— this is how sandbox / micro-VM runtime packs plug in). `GC_SESSION=ssh:user@host`
or `GC_SESSION=exec:<runtime-pack>` selects one without editing `city.toml`.

> An agent that never needs interactive attach can set `attach = false` to let gc
> pick a lighter runtime (subprocess) where the city allows it.

## Putting it together

A fully-specified agent that runs Claude on Bedrock, in a Kubernetes pod, driven
over tmux:

```toml
# city.toml
[session]
provider = "k8s"

[upstreams.bedrock]
base_url = "https://bedrock.example.com/anthropic"
api_key  = "$AWS_BEDROCK_KEY"

[upstreams.bedrock.env]
AWS_REGION = "us-east-1"
```

```toml
# agents/reviewer/agent.toml
dir             = "my-project"
provider        = "claude"                       # harness
option_defaults = { model = "opus", permission_mode = "plan" }  # model
upstream        = "bedrock"                       # who serves it
# session omitted → tmux transport; [session] above → k8s runtime
```

Inspect the result without launching anything:

```shell
$ gc prime my-project/reviewer      # the rendered prompt
$ gc doctor                          # validates your city / agent config
```

> A missing upstream binding (an abstract field with no harness `upstream_env`
> and no `*_env` override) is reported as a hard error when the agent's session is
> resolved — so a misconfiguration fails the launch loudly rather than silently
> talking to the wrong endpoint.

## Where to go next

- **Spec / reference:** the authoritative field list and types —
  [Config Reference](/reference/config). Wire contract for exec runtimes —
  [Exec Session Provider](/reference/exec-session-provider).
- **Packs:** ship harness presets — a provider and its `upstream_env`
  serving-env binding — as reusable, shareable bundles —
  [Understanding Packs](/guides/understanding-packs),
  [Shareable Packs](/guides/shareable-packs). (A pack may also declare named
  `[upstreams.<name>]` endpoint presets as a base that the importing city
  inherits — import the pack, get the upstream for free. A city's own
  `[upstreams.<name>]` in `city.toml` or a city fragment overrides a
  pack-provided one of the same name. A pack-carried `[upstreams.<name>]`
  (its `base_url`, credential env-refs, and raw `[env]` block) is TRUSTED
  configuration — the same trust level as a pack's `provider.command` — so
  only import packs you trust.)
- **Tutorial:** the guided walkthrough that introduces agents —
  [Tutorial 02 — Agents](/tutorials/02-agents).
