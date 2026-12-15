---
title: Quickstart
description: Create a city, add a rig, and route work in a few minutes.
---

You'll ask a coding agent to create and commit `hello.sh` in a new Git
repository, then check the commit. Start with [Gas City installed](/getting-started/installation)
and a coding agent CLI signed in. The example uses Claude Code. Codex and
Gemini work too. The agent uses your account and may incur charges.

<Tip>
Oh My Zsh's `git` plugin defines a `gc` alias for `git commit --verbose`. If
`gc version` or `gc init` opens git commit instead of Gas City, use
`command gc ...` temporarily and remove the alias after Oh My Zsh loads.
See [Troubleshooting](/getting-started/troubleshooting#oh-my-zsh-git-plugin-hides-gc).
</Tip>

## 1. Create a City

```bash
gc init ~/bright-lights
cd ~/bright-lights
```

`gc init` bootstraps the city directory, registers it with the supervisor, and
starts the orchestrator. The city is running as soon as init completes.

Continue while the city starts. If `gc status` shows partial results or the
dashboard says "run projection is warming", give it a minute. For persistent
warnings see [A new city is still setting up](/getting-started/troubleshooting#a-new-city-is-still-setting-up).

## 3. Add a Rig

Start with a new directory. This formula edits the repository directly.

```bash
mkdir ~/hello-world && cd ~/hello-world &&
  git init && git commit --allow-empty -m "initial commit" &&
  cd ~/my-city && gc rig add ~/hello-world
```

A rig is an external project directory registered with the city. It gets its
own beads database, hook installation, and routing context.

## 3. Sling Work

```bash
cd ~/hello-world
gc sling claude "Create a script that prints hello world"
```

`gc sling` creates a work item (a bead) and routes it to an agent. Gas City
starts a session, delivers the task, and the agent executes it.

This is the smallest possible job: one bead, one agent. Gas City's real power
is orchestration -- you write a **formula** (the method for getting a job done)
and the **orchestrator** runs it as a graph: decomposing the work into beads,
fanning the ready ones out to many agents at once, gating each step on its
dependencies, retrying failures, and driving the whole thing to completion
outside your session. See [Formulas](/tutorials/05-formulas) and
[Orders](/tutorials/07-orders).

```text
Dashboard: http://127.0.0.1:8372/city/my-city/runs/gcg-1025
```

If `gc sling` can't reach the dashboard, look for `Attached workflow <ID>`.
With the default settings, the run is at
`http://127.0.0.1:8372/city/my-city/runs/<ID>`. An agent doing setup for you
should return the run link as the last line of its reply.

## 5. Watch It Finish

Open the link or check the run in the terminal. Use the workflow ID from
your output in place of `gcg-1025`. The ID on the `Created` line identifies
the task.

```bash
gc bd show gcg-1025 --json | jq -er '.[0].status'
```

When the run is `closed`, check the result. You should see the contents of a
script that prints `hello world`. If the file is missing, inspect the run's
steps in the dashboard before sending the task again.

```bash
git -C ~/hello-world show HEAD:hello.sh
```

Continue with [Tutorial 01](/tutorials/01-cities-and-rigs#looking-inside)
using this city. To see how the orchestrator runs independent steps in
parallel, jump to [Formulas](/tutorials/05-formulas).

To pause here, run `gc stop ~/my-city`. Resume with `gc start ~/my-city`.
