---
title: How Gas City Works
description: Follow three agents through one job and see how Gas City decides which step can start next.
---

Suppose you ask one agent to write a greeting script and another to test
it. Can they start together? Yes, if you tell both what the command
should do. In the [Quickstart](/getting-started/quickstart), both know
that `sh greet.sh Ada` should print `Hello, Ada!`.

A third agent needs both files to run the test. The **formula** for this
job, `hello-team`, puts one rule on the review step.

```toml
needs = ["build", "test"]
```

If the test writer finishes first, the reviewer waits. When the script
is ready too, Gas City's **orchestrator** can start the review. You can
close your terminal in the meantime. The orchestrator keeps running and
you can follow the job in the [dashboard](/getting-started/dashboard).

## The six primitives

These are the building blocks you'll see in any Gas City setup.

| Building block | What it tells you | In the Quickstart |
| --- | --- | --- |
| [Agent](#agent) | Who does the work | A writer, a test writer and a reviewer |
| [Bead](#bead) | What to track | The task to write `greet.sh` and its status |
| [Formula](#formula) | How the tasks fit together | `hello-team` lets two steps run in parallel |
| [Rig](#rig) | Where files change | The `hello-world` repository |
| [Pack](#pack) | Where the team is defined | The city template supplies the roles |
| [Event](#event) | What happened | A step closed |

![The six primitives and how they relate: Packs declare agents, formulas, and orders; a Formula operates over a convoy of Beads, fanning work out to Agents that execute in a Rig; Events are fired so humans and agents can observe.](/diagrams/excalidraw-rendered/primitives.svg)

### Agent

An **agent** is a role you configure. Its prompt tells it what to do,
its scope tells it where to work, and its **provider** runs the coding
tool. All three roles in the example can use one Claude Code login.

A **session** is a running instance of an agent. A **pool** lets several
sessions share a queue. Gas City can adjust the number of sessions as
demand changes, within limits you set. See [Configuring an agent](/guides/configuring-an-agent).

### Bead

A **bead** is a record with an ID, title, status and type. A task usually
moves from `open` to `in_progress` to `closed`. If a session ends, the
record survives. Check the repository for partial edits before retrying.

Gas City also uses beads for mail, sessions and **convoys** (groups of
related work). Run `gc storage status` in your city to see where they live.

- **Single store** (the 1.5.2 default). All beads live in the work ledger.
- **Split storage** (the default for new local cities on `main`). The work
  ledger holds tasks, bugs and convoys. A local SQLite store under `.gc/store`
  holds sessions, mail, workflow steps, order runs and queued nudges.
  Gas City reads both stores. Raw `bd` reads only the work ledger.

### Formula

A **formula** is a reusable recipe in a TOML file. A **run** is one
execution of that recipe. When you start `hello-team` with `gc sling`,
Gas City turns its steps into beads and routes each ready step to its
assigned agent. Editing the formula changes future runs.

An **order** starts a formula on a schedule or in response to a trigger,
such as an event. For example, you could schedule a nightly review.
See [Tutorial 07](/tutorials/07-orders).

### Rig

A **rig** is a project you register with `gc rig add <path>`. It usually
points to a Git repository. The Quickstart keeps the formula in
`~/my-city/formulas/` and the scripts and report in `~/hello-world/`.
That separation lets you use the same recipe on a different project.

### Pack

A **pack** bundles configuration you can share, including agents,
formulas, orders and prompt templates. Your **city** is the local pack.
You can define a formula there and use agents from an imported pack.
That's how you can change the team without changing Gas City itself.

### Event

An **event** records something that happened, such as a session starting
or a bead closing. Run `gc events --follow` in your city to watch events
as they happen. Press Ctrl+C to stop watching. The run continues.

## The machinery underneath

The orchestrator checks which steps are ready and starts agents to work
on them. The **bead store** keeps the current state of the work. The
**event bus** tells observers when something changes.

If the reviewer is waiting, check the status of `build` and `test` in
the dashboard. If the run has finished, read `RESULT.md` in the rig to
see whether the test passed.

## Where to go next

- [Tutorials](/tutorials/index) — the guided, end-to-end path through every
  primitive above.
- [Understanding Formulas](/guides/understanding-formulas) — the full guide to
  formulas, runs, sling, and orders.
- [Understanding Packs](/guides/understanding-packs) — how packs, cities, and
  imports compose.
- [Reference](/reference/index) — command, config, formula, and provider lookup.
