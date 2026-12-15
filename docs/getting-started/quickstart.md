---
title: Quickstart
description: Create a city, add a rig, and send work through a formula in a few minutes.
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

## 1. Give Dolt your identity

Gas City stores work as beads in Dolt, and Dolt needs an author. `gc init`
stops with "startup is blocked by Dolt author identity" without one.

Git needs an identity first: the commands below copy it, and step 3 commits
with it. If `git config --global user.name` or `git config --global user.email`
prints nothing, set it with `git config --global user.name "Your Name"` or
`git config --global user.email "you@example.com"`, using your own name and
email.

Then copy your git identity into Dolt wherever Dolt's name or email is missing
or empty:

```bash
[ -n "$(dolt config --global --get user.name)" ]  || dolt config --global --add user.name  "$(git config --global user.name)"
[ -n "$(dolt config --global --get user.email)" ] || dolt config --global --add user.email "$(git config --global user.email)"
```

## 2. Create a City

```bash
gc init ~/my-city --template gascity --default-provider claude
```

`gc init` bootstraps the city directory, registers it with the supervisor, and
starts the orchestrator in the background. The defaults are the recommended
setup; use `--default-provider codex` (or `gemini`) for a different agent CLI.
The dashboard is at `http://127.0.0.1:8372/`.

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

A rig is a project directory registered with the city. It gets its own beads
database, hook installation, and routing context.

## 4. Send Work Through a Formula

```bash
gc sling hello-world/claude "Create hello.sh that prints hello world and commit it" --on mol-do-work
```

The target is the rig, then the provider: if you chose `codex` or `gemini` in
step 2, sling to `hello-world/codex` or `hello-world/gemini`.

`gc sling` creates a bead for the task and runs the `mol-do-work` formula on
it: one agent reads the task, does it, and closes it. It prints a `Dashboard:`
link to the run:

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
