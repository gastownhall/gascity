---
name: gc-rigs
description: Managing rigs — add, list, status, suspend, resume
---

# Rig Management

A rig is a project directory registered with the city. Agents can be
scoped to rigs via the `dir` field.

## Beads

Each rig has its own `.beads/` database with a unique prefix (e.g.
`hw-` for hello-world). To create or query beads for a rig, route through
Gas City with the rig's configured name:

```
gc bd create "title" --rig <rig-name>   # Create in rig's database
gc bd list --rig <rig-name>             # List rig's beads
```

Running `gc bd` from the city root without `--rig` targets the city-level
store only when no stronger scope signal applies. Gas City also auto-detects
scope from a bead ID prefix, `GC_RIG`, or an enclosing rig/worktree. Use
`gc bd --city <city-path> ...` when HQ is required and `gc bd --rig
<rig-name> ...` when a rig is required. Use `gc rig list` to find configured
rig names and paths.

## Rig-Local Custom Workers

Custom workers that combine `start_command`, `work_query`, and `work_dir`
must read the bead store that holds their routed work. A common failure looks
like "No routed work found" even though a bead has `gc.routed_to=<worker>`:
the query reads a single store through raw bd, and the bead lives in a
different store (the city store instead of the rig store, or the reverse).

Raw `bd` reads exactly one store: the one `BEADS_DIR` names, otherwise the one
it discovers from the working directory. For an agent with `dir = "<rig>"`,
Gas City sets `GC_RIG`, `GC_RIG_ROOT`, and `BEADS_DIR=<rig-root>/.beads` in
the session environment, and `gc hook` runs `work_query` from the rig root
with the rig store's environment, whatever `work_dir` is. The query reads the
wrong store when the agent has no rig `dir`, when its `env` overrides
`BEADS_DIR`, when `start_command` runs `bd` outside that environment, or when
the work was created in another store (for example, slung from the city).

Read routed work by route with `gc ready`, which reads the city store and
every rig store, so the answer does not depend on where the bead was created:

```toml
[[agent]]
name = "custom-worker"
dir = "frontend"
work_dir = ".gc/worktrees/{{.Rig}}/{{.AgentBase}}"
start_command = "scripts/custom-worker.sh"
work_query = "gc ready --metadata-field gc.routed_to={{.Rig}}/{{.AgentBase}} --unassigned --json --limit=1"
```

If a script started by `start_command` reads or updates beads itself, route
it through `gc bd --rig <rig-name> ...` rather than relying on raw `bd` and its
working directory.

When debugging a custom worker lane:

- run `gc rig list` to confirm the rig name, path, and prefix
- run `gc bd show <bead-id>` to check the bead's `gc.routed_to`; the bead ID
  prefix tells you which store it lives in
- run `gc hook <agent>` to execute the agent's `work_query` the way the
  worker will
- run `gc config show --validate` to lint `work_query` shapes
- keep a custom `sling_query` stamping the same `gc.routed_to` value that
  `work_query` selects on

## Convention

The canonical location for rigs is `<city-root>/rigs/<rig-name>`. Always
use this path unless the user explicitly provides an alternative. Do not
create rigs at the city root or as siblings of the city directory.

If the user asks to create a rig but does not specify where, **ask them**
before proceeding: confirm the `rigs/` convention and offer the choice of
a custom path. Do not silently pick a location.

## Adding and listing

```
gc rig add <path>                      # Register a directory as a rig
gc rig list                            # List all registered rigs
```

## Status and inspection

```
gc rig status <name>                   # Show rig status, agents, health
gc status                              # City-wide overview (includes rigs)
```

## Suspending and resuming

```
gc rig suspend <name>                  # Suspend rig (all its agents stop)
gc rig resume <name>                   # Resume a suspended rig
```

## Restarting

```
gc rig restart <name>                  # Restart all agents in a rig
gc restart                             # Restart entire city
```
