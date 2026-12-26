---
title: FAQ
description: Quick answers to the questions newcomers ask most — what Gas City adds over a single coding agent, what it runs on, and where to start.
---

## Why do I need Gas City when I already have a coding agent?

For a small change you can review in one sitting, one coding agent may be
enough. Gas City helps when work spans sessions or needs several agents.
For example, a [formula](/guides/understanding-formulas) can split a
feature into independent tasks and wait for both the code and tests before
asking a reviewer to check the result. You can follow the work in the
[dashboard](/getting-started/dashboard).

## Couldn't I get the same thing from a bash loop or CI?

You can script the steps. Gas City keeps track of which steps are ready,
which agent claimed each one, and which results a later step needs.
Your existing CI can still verify the change. See
[How Gas City Works](/getting-started/how-gas-city-works).

## How does Gas City relate to Gas Town?

Gas City is the platform Gas Town's machinery was extracted into. The
platform hardcodes zero roles — every role Gas Town wired into code (mayor,
crew, and the rest) is now configuration expressed as a
[pack](/guides/understanding-packs), so the same engine runs Gas Town, Ralph,
or whatever you configure. If you know Gas Town, [Coming from Gas
Town](/getting-started/coming-from-gastown) maps its roles, commands, and
layout onto Gas City one table at a time.

## Which coding agents does it work with?

Sixteen built-in harnesses, including Claude Code, Codex CLI, Gemini CLI,
Cursor Agent, GitHub Copilot, Sourcegraph AMP, OpenCode, Grok, Kimi Code, and
Pi — [Harness Recipes](/guides/harness-recipes) has the copy-paste setup for
each. Agents run under the logins or API keys you already have, and each
agent picks its own harness, so a mixed fleet is just configuration.

## Do I have to write Go, or any code at all?

No. Everything user-facing is configuration: TOML files
(`city.toml`, `pack.toml`) declare your agents, formulas, and orders, and
markdown prompt templates define what each role does. A "reviewer" or
"planner" is a prompt you wrote, not a plugin you compiled. Start with
[Configuring an Agent](/guides/configuring-an-agent).

## Do I need tmux? What else does it depend on?

Yes. Gas City uses tmux as the default session backend and as a fallback.
See [Installation](/getting-started/installation#prerequisites) for the
runtime tools and supported versions. To try a file-backed ledger without
Beads or Dolt, set `GC_BEADS=file`.

## What happens when an agent crashes mid-job?

The [bead](/getting-started/how-gas-city-works#bead) still records the task
and its status. A replacement agent can pick up that work. Check the
repository for uncommitted edits before retrying. A bead records work
state, but it doesn't back up the files in your working directory.

## Can I use it with my existing repos?

Yes. Register any project as a **rig** with `gc rig add <path>` — its
directory can live anywhere on disk, and each rig gets its own bead namespace
and agent scope, so work in one project stays isolated from the others.
[Tutorial 01](/tutorials/01-cities-and-rigs) walks through it.

## Is it open source? What does it cost?

Gas City is MIT-licensed and free —
[github.com/gastownhall/gascity](https://github.com/gastownhall/gascity). The
only spend is the model usage of the agents you run, billed through the
harness credentials you already use.

## Where do I start?

[Installation](/getting-started/installation), then the
[Quickstart](/getting-started/quickstart) — it boots your first city in a few
minutes. When you want the guided path, the [Tutorials](/tutorials/index)
build a complete city up, command by command.
