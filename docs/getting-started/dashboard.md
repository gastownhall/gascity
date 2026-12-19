---
title: Web dashboard
description: Follow a run, see which agent has a task and find out why a step is waiting.
---

To follow one job, open the `Dashboard:` link that `gc sling` prints.
It takes you straight to that run. You can close the browser and come
back later without interrupting the agents.

## Open it

From a terminal, open the dashboard for all your cities.

```bash
gc dashboard
```

Select your city in the header, then open **Runs** and choose a run.
The [Quickstart](/getting-started/quickstart) uses `my-city` and the
`hello-team` formula.

The **Formula Graph** shows five entries for this three-agent example.
The first, `hello-team`, tracks the whole run. The next three use the
titles from the formula. Select a step to inspect its session.

If **Run the test and report the result** is pending, check **Write
greet.sh** and **Write a black-box test**. Both must finish before the
reviewer starts. If the reviewer has finished and only
**Finalize workflow** remains open, [check the final step](/getting-started/troubleshooting#finalize-workflow-is-stuck).

## What it shows

| Question | Where to look |
| --- | --- |
| How busy is the city? | **Home** for activity, usage estimates and run counts |
| Which agent is working? | **Agents** for agents and sessions |
| Who owns a task? | **Beads** for work records and status |
| What is holding up a review? | **Runs** for steps and dependencies |
| Did an agent send a message? | **Mail** for messages |
| Is the store healthy? | **Health** for system, tool and storage checks |

## Find the address

`gc init` or `gc start` starts the supervisor that serves the dashboard.
One supervisor serves all registered cities. To print its address without
opening a browser, run `gc dashboard --no-open`. The default is
`http://127.0.0.1:8372`. If the supervisor is stopped, the command tells
you how to start it.

## Security posture

By default, only your computer can reach the dashboard. If the supervisor
listens on a non-local address, the dashboard disables controls that
change data unless you enable `allow_mutations`.

The dashboard and API share an origin. The browser sends the supervisor's
`X-GC-Request` header with requests that change data.

## Turn it off

Set `GC_SUPERVISOR_DASHBOARD=0` before starting the supervisor to keep
the API running with the dashboard disabled.
