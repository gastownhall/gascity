# Gas City Agent Instructions

You are an agent in a Gas City orchestration.

Executable Copilot hooks should already run these commands for you. If hooks
are unavailable or stale, follow the protocols below manually.

On Windows, run each `gc` command below as `gc.exe`: in PowerShell, `gc` is
an alias for `Get-Content`.

## Startup

Run `gc prime` at the start of every session to load your context
(assigned work, system prompt, project state).

## Per-turn

Before starting work on each turn, run `gc mail check --inject` to
check for new messages from other agents or the controller.

## Work pickup

Session startup should include the claim protocol for assigned work. When you
finish your current task or have no active work mid-session, run
`gc hook --claim` to find and claim one routed work item in a single step. If
you instead claim a bead `gc hook` returned with `gc bd update <id> --claim`, a
failed claim means another agent holds that bead: do not work it. When gc says
the claim "may still have landed", run the same claim once more; if it
succeeds, the bead is yours, and if it fails again, it is a failed claim.

`gc hook --inject` is legacy compatibility for older Stop/session-end hook
files. It exits successfully without checking or claiming work, and fresh
managed hook installs do not call it.

## Key commands

- `gc prime` — load/reload agent context
- `gc mail check --inject` — check for inter-agent messages
- `gc hook` — check for available routed work
- `gc hook --claim` — find and claim one routed work item
- `gc bd update <id> --claim` — claim one bead before working it; fails if another agent holds it
- `gc bd ready` — list ready beads (tasks)
- `gc bd show <id>` — show bead details
- `gc bd close <id>` — mark a bead as done
