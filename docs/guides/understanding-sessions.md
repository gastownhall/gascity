---
title: "Understanding Sessions and Split Storage"
description: How Gas City decides which agent sessions run, delivers messages to them, and knows what they are doing, and what split storage changes.
---

A **session** is one running agent. Gas City starts and stops sessions, sends
them messages, and keeps records about them. This page explains how, in plain
terms. To move an existing city onto split storage, use the
[runbook](/runbooks/split-storage-classes).

## Split storage

A city keeps two kinds of records:

- **Your work:** tasks, bugs, and the other beads that people and agents plan
  around.
- **The city's own records:** sessions, mail, workflow steps, order runs, and
  queued nudges.

A **split** city stores them separately. Your work stays in Beads, and the
city's own records go in a SQLite store on the same machine, under `.gc/store`.
A **single-store** city keeps both in Beads.

| | Split city | Single-store city |
|---|---|---|
| Who has it | New cities, by default, from `gc` 1.6.0 | Cities created before the split, or with `gc init --storage=single` |
| What plain `bd` shows | Your work only | Your work and the city's records |
| Session reconciler | v2, where the city can run it | Legacy |
| Message delivery | Conversation lane | Legacy delivery |

Upgrading `gc` never splits an existing city. `gc storage status` reports which
store holds each kind of record.

On a split city, back up `.gc/store` as well as your Beads databases. A backup
of the Beads databases alone does not include the city's own records.

## The session reconciler

The **reconciler** is the part of the city's orchestrator that decides which
sessions should be running. It compares two things:

- **What should be running:** worked out from the work that is ready, each
  pool's minimum and maximum size, and your named sessions.
- **What is running now.**

It then starts, wakes, drains, or stops sessions until the two match.

There are two versions. A city runs **v2** when its session and workflow records
are in SQLite, as on a split city, and it uses no feature that v2 lacks. Those
features are an agent's `depends_on` or `max_session_age`, an `idle_timeout`
under `[chat_sessions]`, and a session provider other than `tmux`, `acp`, or
`subprocess`. Setting `conditional_writes = "off"` under `[beads]` also rules v2
out. Any other city runs the older **legacy** reconciler, and the orchestrator
logs why.

To see which one your city runs:

```bash
gc doctor --check daemon-session-reconciler
```

To choose the legacy one, set `session_reconciler = "legacy"` under
[`[daemon]`](/reference/config#daemonconfig) and restart the city.

## The conversation lane

On a split city, messages, interrupts, and responses to a session go through its
**conversation lane**. Gas City records each request first, then delivers it from
that record. A request runs once, even if the orchestrator restarts partway.

Two limits to know:

- A message over 16 KiB is refused. Send longer text as [mail](/tutorials/04-communication).
- The orchestrator does the delivering, so while it is down, messages wait
  until it returns.

`gc doctor --check legacy-delivery` says which kind of delivery a city uses. The
settings are under [`[ops]`](/reference/config#opsconfig).

## Program status

Gas City normally works out what an agent is doing by reading its terminal
screen. With **program status**, a supported agent reports its own state
instead, through a terminal escape code (OSC 7501). The built-in Claude Code,
Codex CLI, Grok Build, Pi, and Oh My Pi providers declare support for it.

It is off by default. Set `program_status` under
[`[session]`](/reference/config#sessionconfig):

| Value | What it does |
|---|---|
| `off` | The default. Gas City reads the screen. |
| `shadow` | Records what agents report and compares it with the screen. Changes no decision. |
| `on` | Uses a valid report to decide. |

Start with `shadow` to see how the two compare in your city.

## Where to go next

- [How Gas City Works](/getting-started/how-gas-city-works): the primitives
  behind all of this.
- [Sessions tutorial](/tutorials/03-sessions): start, watch, and talk to a
  session.
- [Split storage runbook](/runbooks/split-storage-classes): move an existing
  city, check it, and roll back.
