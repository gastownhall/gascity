---
title: Harness Recipes
description: Copy-paste upstream + model setup for each built-in harness — the fast path to swapping your CLI onto Gas City.
---

Already using a coding-agent CLI? This is the per-harness quick reference for
pointing it at Gas City. Each section gives the `provider` name, the env vars the
harness reads (its **serving-env contract**), and the two permutations you'll
actually use: **direct** (your existing login / API key) and a **custom
endpoint** (a proxy, Bedrock/Vertex, or an OpenAI-compatible gateway), plus how
to pick the **model**.

These are recipes. For *how* the pieces work — the abstract-vs-raw upstream
model, harness-portable rendering, secrets, the fingerprint behavior, and every
other agent knob — see **[Configuring an Agent](/guides/configuring-an-agent)**.
The authoritative field list is the [Config Reference](/reference/config).

Two things hold for every recipe:

- **Direct usually needs no upstream block at all.** If the harness already finds
  its credentials in the environment (your normal login or `*_API_KEY`), just set
  `provider` and go — Gas City passes the ambient environment through.
- **Secrets are `$VAR` refs**, expanded from the controller's environment at
  launch — never inlined into `city.toml`.

## At a glance

| Harness | `provider` | Reads (base URL · key/token) | `model` option |
|---------|-----------|------------------------------|----------------|
| Claude Code | `claude` | `ANTHROPIC_BASE_URL` · `ANTHROPIC_API_KEY` / `ANTHROPIC_AUTH_TOKEN` | yes |
| Codex CLI | `codex` | `OPENAI_BASE_URL` · `OPENAI_API_KEY` | yes |
| Gemini CLI | `gemini` | `GOOGLE_GEMINI_BASE_URL` · `GEMINI_API_KEY` | yes |
| Grok | `grok` | — · `XAI_API_KEY` | yes |
| Kimi Code | `kimi` | `KIMI_BASE_URL` · `KIMI_API_KEY` | yes |
| Kiro | `kiro` | — · `KIRO_API_KEY` | — |
| Cursor Agent | `cursor` | — · `CURSOR_API_KEY` | yes |
| GitHub Copilot | `copilot` | `COPILOT_PROVIDER_BASE_URL` · `COPILOT_PROVIDER_API_KEY` / `COPILOT_GITHUB_TOKEN` | — |
| Sourcegraph AMP | `amp` | `AMP_URL` · `AMP_API_KEY` | — |
| OpenCode | `opencode` | gateway (per-upstream) | yes |
| Groq (OpenCode) | `groq` | gateway → `GROQ_API_KEY` | yes |
| Cerebras (OpenCode) | `cerebras` | gateway → `CEREBRAS_API_KEY` | yes |
| Pi | `pi` | login | yes |
| Auggie | `auggie` | login | — |
| Oh My Pi | `omp` | login | — |
| Antigravity | `antigravity` | login | yes |

"—" under base URL means the harness has no standard base-URL env var: for a
custom endpoint, supply it through the upstream's raw [`env`](/guides/configuring-an-agent#axis-3-upstream-who-serves-the-model)
block. Model lists below are the built-in choices; override or extend a harness's
`options_schema` to add your own.

---

## Native harnesses

These ship a serving-env binding, so an **abstract** upstream (`base_url` /
`api_key` / `auth_token`) renders onto the harness's env vars automatically — the
same upstream works across harnesses.

### Claude Code — `provider = "claude"`

Reads `ANTHROPIC_BASE_URL` and `ANTHROPIC_API_KEY` (or `ANTHROPIC_AUTH_TOKEN` for
bearer-token gateways).

```toml
# Direct: your existing Claude login or ambient ANTHROPIC_API_KEY
# agents/dev/agent.toml
provider        = "claude"
option_defaults = { model = "sonnet", effort = "high" }
# model:  opus · sonnet · haiku · opus-4-7 · fable-5
# effort: low · medium · high · xhigh · max (no builtin default; runs on your own Claude Code settings)
```

```toml
# Custom endpoint (Bedrock, a proxy, an Anthropic-compatible gateway)
# city.toml
[upstreams.bedrock]
base_url = "https://bedrock.example.com/anthropic"
api_key  = "$AWS_BEDROCK_KEY"
# a token gateway instead of a key:  auth_token = "$MY_BEARER"

# agents/dev/agent.toml
provider = "claude"
upstream = "bedrock"
```

### Codex CLI — `provider = "codex"`

Reads `OPENAI_BASE_URL` and `OPENAI_API_KEY`.

```toml
# Direct
provider        = "codex"
option_defaults = { model = "gpt-5.5" }    # any Codex model id; omit to use ~/.codex/config.toml
```

With no `model` or `effort` set, `codex` runs on the model and reasoning
effort from your own Codex configuration; Gas City passes no `--model` or
`model_reasoning_effort` flag. Which models are available depends on how Codex
is logged in (a ChatGPT-account login serves a different set than an API key),
so pin a model only when you know the account can use it.

```toml
# Custom endpoint (an OpenAI-compatible proxy / Azure OpenAI / vLLM)
[upstreams.openai-proxy]
base_url = "https://oai.example.com/v1"
api_key  = "$OPENAI_PROXY_KEY"

# agent.toml
provider = "codex"
upstream = "openai-proxy"
```

### Gemini CLI — `provider = "gemini"`

Reads `GOOGLE_GEMINI_BASE_URL` and `GEMINI_API_KEY`.

```toml
provider        = "gemini"
option_defaults = { model = "gemini-2.5-pro" }   # gemini-2.5-pro · gemini-2.5-flash

# custom endpoint
[upstreams.gemini-proxy]
base_url = "https://gemini.example.com"
api_key  = "$GEMINI_PROXY_KEY"
```

### Kimi Code — `provider = "kimi"`

Reads `KIMI_BASE_URL` and `KIMI_API_KEY`.

```toml
provider        = "kimi"
option_defaults = { model = "kimi-k2.6" }   # kimi-k2.6 · kimi-k2-thinking-turbo

[upstreams.kimi]
base_url = "https://api.moonshot.example/v1"
api_key  = "$KIMI_KEY"
```

### Grok — `provider = "grok"`

Reads `XAI_API_KEY` (key only — no standard base-URL var).

```toml
provider        = "grok"
option_defaults = { model = "grok-4.6" }  # grok-4.7 · grok-4.6 · grok-build · grok-composer-2.5 · grok-composer-2.5-fast
# `model` and `effort` are open: an id not listed above is passed through to the
# CLI rather than dropped, so a newly released model works without a gc upgrade.

# direct: just set XAI_API_KEY in the controller environment
[upstreams.xai]
api_key = "$XAI_API_KEY"
# need a custom base URL? add it raw — there is no abstract base_url binding:
#   [upstreams.xai.env]
#   XAI_BASE_URL = "https://xai.example.com/v1"
```

### Cursor Agent — `provider = "cursor"`

Reads `CURSOR_API_KEY` (`cursor-agent`).

```toml
provider        = "cursor"
option_defaults = { model = "auto" }  # auto · composer-2.5 · gpt-5.3-codex · cursor-grok-4.6-high · claude-opus-5-thinking-high · claude-sonnet-5-thinking-high
# `model` is open: an id not listed above is passed through to the CLI rather
# than dropped. Cursor's catalog is account-scoped — run `cursor-agent
# --list-models` to see yours — and accepts parameterized ids such as
# `claude-opus-4-8[context=1m,effort=high]`.

[upstreams.cursor]
api_key = "$CURSOR_API_KEY"
```

### Kiro — `provider = "kiro"`

Reads `KIRO_API_KEY` (`kiro-cli`; no `model` option).

```toml
provider = "kiro"
[upstreams.kiro]
api_key = "$KIRO_API_KEY"
```

### GitHub Copilot — `provider = "copilot"`

Default path uses your GitHub account bearer (`COPILOT_GITHUB_TOKEN`). For a
custom model provider, set `COPILOT_PROVIDER_BASE_URL` + `COPILOT_PROVIDER_API_KEY`.

```toml
# Direct: GitHub-hosted models via your account token
[upstreams.copilot-github]
auth_token = "$COPILOT_GITHUB_TOKEN"

# Custom provider behind Copilot
[upstreams.copilot-custom]
base_url = "https://models.example.com/v1"
api_key  = "$COPILOT_PROVIDER_KEY"
# some setups also need COPILOT_PROVIDER_TYPE / COPILOT_MODEL — add them raw:
[upstreams.copilot-custom.env]
COPILOT_PROVIDER_TYPE = "openai"

# agent.toml
provider = "copilot"
upstream = "copilot-custom"
```

Copilot sessions launch with `--yolo --no-ask-user`. Copilot's `ask_user` tool
opens a question prompt in the pane, and an unattended worker would wait at it
indefinitely. To restore the tool for an agent you attach to and talk with,
such as the `mayor`, opt in:

```toml
# agent.toml
provider = "copilot"
option_defaults = { ask_user = "on" }   # off (default) · on
```

### Sourcegraph AMP — `provider = "amp"`

Reads `AMP_URL` and `AMP_API_KEY`.

```toml
provider = "amp"
[upstreams.amp]
base_url = "https://amp.example.com"
api_key  = "$AMP_API_KEY"
```

---

## OpenCode and gateways

[OpenCode](https://opencode.ai) is a multi-provider harness — one CLI fronting
many model providers, where the credential env var is *provider-specific*. It has
no single serving-env binding, so the **upstream names its own target** with the
per-field `*_env` override (see the
[gateway section](/guides/configuring-an-agent#gateway-harnesses-the-per-field-override)
of the main guide). Gas City ships ready-made `groq` and `cerebras` presets on
top of it.

### Groq — `provider = "groq"`

```toml
# Simplest: GROQ_API_KEY ambient in the controller environment
provider        = "groq"
option_defaults = { model = "groq/llama-3.3-70b-versatile" }
# also: groq/openai/gpt-oss-120b · groq/qwen/qwen3-32b · groq/llama-3.1-8b-instant

# Managed: have Gas City inject the key, naming Groq's env var explicitly
[upstreams.groq]
api_key     = "$GROQ_KEY"
api_key_env = "GROQ_API_KEY"

# agent.toml → provider = "groq", upstream = "groq"
```

### Cerebras — `provider = "cerebras"`

```toml
provider        = "cerebras"
option_defaults = { model = "cerebras/zai-glm-4.7" }
# also: cerebras/gpt-oss-120b · cerebras/qwen-3-235b-a22b-instruct-2507

[upstreams.cerebras]
api_key     = "$CEREBRAS_KEY"
api_key_env = "CEREBRAS_API_KEY"
```

### OpenCode (any provider) — `provider = "opencode"`

```toml
provider        = "opencode"
option_defaults = { model = "opencode/big-pickle" }
# also: opencode/deepseek-v4-flash-free · opencode/nemotron-3-super-free

# Point at any provider OpenCode supports by naming that provider's key var:
[upstreams.my-provider]
api_key     = "$MY_PROVIDER_KEY"
api_key_env = "OPENROUTER_API_KEY"   # whatever env var the chosen provider reads
```

### DeepSeek V4 through OpenCode

OpenCode selects DeepSeek's V4 models as `deepseek/deepseek-v4-pro` and
`deepseek/deepseek-v4-flash`; run `opencode models deepseek --refresh` to confirm
the ids your install exposes. The built-in `model` option is open, so a pin
needs no new provider:

```toml
# agents/worker/agent.toml
provider        = "opencode"
upstream        = "deepseek"
option_defaults = { model = "deepseek/deepseek-v4-pro" }

# city.toml
[upstreams.deepseek]
api_key     = "$DEEPSEEK_KEY"
api_key_env = "DEEPSEEK_API_KEY"
```

To offer Pro and Flash as picker choices, and title sessions with the cheaper
model, declare a preset on top of `builtin:opencode`. `by_key` replaces only
the inherited `model` option; `flag_template` keeps it open, so an id missing
from `choices` still reaches the CLI:

```toml
# city.toml
[providers.opencode-deepseek]
base                 = "builtin:opencode"
display_name         = "OpenCode DeepSeek V4"
options_schema_merge = "by_key"
title_model          = "deepseek/deepseek-v4-flash"

[[providers.opencode-deepseek.options_schema]]
key           = "model"
label         = "Model"
type          = "select"
default       = "deepseek/deepseek-v4-pro"
flag_template = ["--model", "{value}"]

  [[providers.opencode-deepseek.options_schema.choices]]
  value     = "deepseek/deepseek-v4-pro"
  label     = "DeepSeek V4 Pro"
  flag_args = ["--model", "deepseek/deepseek-v4-pro"]

  [[providers.opencode-deepseek.options_schema.choices]]
  value     = "deepseek/deepseek-v4-flash"
  label     = "DeepSeek V4 Flash"
  flag_args = ["--model", "deepseek/deepseek-v4-flash"]

# agents/triage/agent.toml — routine, high-volume work on the faster model
# provider        = "opencode-deepseek"
# upstream        = "deepseek"
# option_defaults = { model = "deepseek/deepseek-v4-flash" }
```

### Permissions

An unattended session that stops at a permission prompt stalls until someone
answers it. To prevent that, the `opencode`, `groq`, and `cerebras` presets
launch OpenCode with `OPENCODE_PERMISSION={"*":"allow"}`.

OpenCode merges `OPENCODE_PERMISSION` over every config file and applies the
last matching rule. The preset's catch-all therefore overrides the permission
rules in the project's `opencode.json`, including one an overlay stages into
the work directory (for example
`agents/<name>/overlay/per-provider/opencode/opencode.json`). Pick one place
for the policy.

**Recipe A — the policy lives in `opencode.json`.** Withhold the preset
default with an empty value:

```toml
# agents/worker/agent.toml
provider = "opencode"
env      = { OPENCODE_PERMISSION = "" }

# or, for every agent on the harness, in city.toml:
# [providers.opencode]   (or [providers.groq], [providers.cerebras])
# env = { OPENCODE_PERMISSION = "" }
```

Then the `opencode.json` that reaches the work directory carries the rules:

```json
{
  "permission": {
    "*": "allow",
    "bash": { "git push*": "deny" },
    "edit": "deny"
  }
}
```

**Recipe B — the policy lives in the env.** Replace the preset default with
the full rule set, and leave the `permission` block out of `opencode.json`:

```toml
# agents/worker/agent.toml
provider = "opencode"
env      = { OPENCODE_PERMISSION = '{"*":"allow","bash":{"git push*":"deny"},"edit":"deny"}' }
```

If both the env and the file carry rules, OpenCode merges the env over the
file and its catch-all wins again.

In both recipes, start the policy with `"*": "allow"`. Without it, OpenCode's
own defaults ask before reading `.env` files or touching paths outside the work
directory, and an unattended session waits at that prompt; any rule that
resolves to `ask` stops the session the same way. Rules match command text, so
treat them as guardrails rather than a security boundary. See OpenCode's
[permissions documentation](https://opencode.ai/docs/permissions/) for the
rule syntax.

---

## Login-based harnesses

These authenticate through their own login/device flow and read no Gas City
upstream env. Set `provider` and run their normal `login` once on the box; no
`[upstreams]` block is needed.

```toml
provider = "pi"          # Pi Coding Agent     — has a model option (ollama-cloud-gpt-oss-20b)
# provider = "auggie"    # Augment Auggie CLI
# provider = "omp"       # Oh My Pi
# provider = "antigravity"   # Antigravity (agy) — effort + plan/accept-edits modes
```

Antigravity also takes `model` and `effort` options (`low` · `medium` ·
`high`) and `plan` / `accept-edits` permission modes, mapped to agy's
`--model`, `--effort`, and `--mode` flags. Model values are agy's stable
slugs (`agy models` lists them):

```toml
provider        = "antigravity"
option_defaults = { model = "gemini-3.1-pro-high" }
# also: gemini-3.6-flash-high/-medium/-low · gemini-3.5-flash-high/-medium/-low
#       gemini-3.1-pro-low · claude-sonnet-4-6 · claude-opus-4-6-thinking
#       gpt-oss-120b-medium
```

<Note>
`model` and `effort` need agy **1.1.10 or newer** — older versions silently
ignore both flags at launch and run on the persisted default model.
</Note>

If one of these later needs a custom endpoint, give it a raw upstream `env` block
with whatever vars its CLI documents — the same escape hatch shown for Grok
above.

---

## Next steps

- **Other agent knobs** (prompt, model permission modes, transport, runtime,
  pools, lifecycle): [Configuring an Agent](/guides/configuring-an-agent).
- **Ship a harness as a reusable preset** — a provider and its `upstream_env`
  binding (a pack may also declare named `[upstreams]` endpoint presets as a
  base the importing city inherits; a city's or fragment's own `[upstreams]`
  override the pack-provided ones):
  [Understanding Packs](/guides/understanding-packs) ·
  [Shareable Packs](/guides/shareable-packs).
- **Exact fields and types:** [Config Reference](/reference/config).
