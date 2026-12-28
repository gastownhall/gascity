---
title: "Share a Rig's Bead Store Between Cities"
description: Mark a rig whose bead store another city also attaches, so each city acts only on its own rig's work.
---

Two cities can attach the same bead store as a rig: each declares its own rig,
and both rigs point at one database. Every city decides which rows are its own
by comparing identity strings, and those strings are unique only inside one
city. When both cities import the same pack, a city-scoped pool such as
`crew.worker` exists in each of them, so each city serves, claims, wakes on and
releases the other city's rows.

A rig's **federation** setting is the opt-in that keeps a city to its own rig's
work in a shared store.

<Warning>
This build validates `federation` and `namespace` but does **not enforce them
yet**. A rig with `federation = "rig"` is not protected: the city still acts
on every row of the rig's store. `gc start`, every `gc reload`,
`gc config show --validate`, `gc doctor` and the config validation API warn
about each guarded rig, and `gc rig list` marks it "not enforced by this
build". Do not attach a bead store that another city also uses until you run
a build that enforces the setting.
</Warning>

## One live city per store

The rule is one live city per bead store: per Beads Cloud project, per Dolt
database, whichever backs it. Run a second city, on this machine or another,
against a store of its own. Two live cities on one store take each other's
work: each adopts the other's sessions and claims the other's tasks as its own.

gc keeps a presence record of each running city in every bead store it uses,
and checks those records wherever a city attaches to a store:

| Where | Another live city uses the store as the same rig, or either city uses it as its city store | Another live city uses the store as a rig with another name |
|---|---|---|
| `gc start`, and the supervisor starting a city | refuses to start the city | warns |
| `gc rig add`, and a rig created through the API | refuses to add the rig, before `city.toml` changes | warns |
| `gc init` | warns; the start that follows refuses | warns |
| `gc doctor` | `shared-bead-store` error | `shared-bead-store` warning |
| A running city | logs a warning when such a city appears | logs a warning |

The city store counts on either side because a city's city-scoped agents and
its sessions live there: two cities that share one collide even when their rig
names differ. Under different rig names, rig-scoped work stays apart, but both
cities' city-scoped agents read the shared store, so work routed to a
city-scoped agent can be taken by either city.

A refusal names the other city, where it runs, and when its record expires:

```text
gc start: another live city uses a bead store of city "north", and two cities on one store adopt each other's sessions and claim each other's work:
  rig alpha: city "south" (build-2, /srv/south) uses this store as rig alpha, last seen 40s ago, live until 2026-12-26T10:10:00Z
    fix: rename rig alpha in one of the two cities, or attach it to a bead store no other city uses
Or stop the other city (gc stop in its directory); a city that is no longer running stops counting when its record expires, at the time shown. A supervised city is retried, so it starts once the other city stops or its record expires. To start anyway, set GC_SHARED_STORE_GUARD=warn (in the supervisor's environment for a supervised city): both cities then take each other's work.
```

- A running city rewrites its records every two minutes, and a record not
  rewritten for ten minutes stops counting, so a city that crashed holds a
  store for at most that long. `gc stop` retires the records at once. A
  supervised city that is refused is retried automatically, so it starts once
  the other city stops. A suspended city keeps its stores cold and writes no
  records; it writes them again when it resumes, and warns if another city
  took a store meanwhile.
- A restart never finds the city itself: the records carry an identity gc keeps
  in `.gc/city-id`, and a record left by an earlier run on the same host and
  directory also counts as the city's own, even when `.gc/` did not survive (a
  container whose city directory is recreated on every start). A copy of the
  city directory that brings `.gc/` along has the same identity, and gc warns
  when both copies run; remove `.gc/city-id` in the copy to give it its own.
- A check that cannot read a store warns and lets the command go on.
- Both cities need a gc with this check: an older gc writes no record.
- `GC_SHARED_STORE_GUARD=warn` turns the refusals into warnings. For a
  supervised city it belongs in the supervisor's environment; `gc start` and
  `gc supervisor install` copy it from the calling shell into the launchd or
  systemd service file.

## Set it

```toml
[[rigs]]
name = "beta"
path = "/srv/work/beta"
federation = "rig"        # "city" (default) | "rig"
namespace  = "exclusive"  # "shared" (default) | "exclusive"; needs federation = "rig"
```

| Key | Values | Meaning |
|---|---|---|
| `federation` | `city` (default), `rig` | `city` keeps the behavior every rig has without the key. `rig` limits this city to identities inside the rig's namespace when it acts on the rig's store. |
| `namespace` | `shared` (default), `exclusive` | `exclusive` declares that no other city serves this rig's namespace on the same store. It is a declaration for cross-city checks and changes nothing in this city on its own. |

Set `federation = "rig"` on the rig in **every** city that attaches the store.
The setting only constrains the city that sets it. Neither key can be set from
a `[[patches.rigs]]` entry: the load refuses it there.

A city that sets neither key behaves as before. The one visible difference is
that `gc config show --json` lists both fields, empty, on every rig, as it
does for any rig field.

## Which identities a guarded rig admits

The rig's namespace is its name followed by `/`, compared the way the bead
store compares actors: an exact `--` reads as `/`, any other run of `.`, `_` or
`-` reads as `_`, and letter case is kept (see the
[identity separator contract](/reference/specs/identity-separator-contract-v1)).

| Identity | Rig `beta` with `federation = "rig"` |
|---|---|
| `beta/crew.worker`, `beta/crew.worker-2` | inside |
| `beta--crew__worker` (session-name spelling) | inside |
| `crew.worker` (city-scoped) | outside |
| `alpha/crew.worker` (another rig) | outside |
| `Beta/crew.worker` | outside (case differs) |

The city's own pool sessions of the rig's agents are also admitted, by their
session records.

## What the config load checks

These are load errors, so a bad value never starts or reloads a city:

- a `federation` or `namespace` value outside its list;
- `namespace = "exclusive"` without `federation = "rig"`;
- a guarded rig name that is not one segment: letters, digits, `-` and `_`,
  starting and ending with a letter or digit, with no `--`, because `--` reads
  as `/`;
- two rigs whose names are one namespace once case is also ignored, for
  example `my-rig` and `My_Rig` (the store keeps case, so this rule is
  stricter than the store's);
- `federation` or `namespace` in a `[[patches.rigs]]` entry.

Where the rig directories are known, a guarded rig also needs the following.
`gc start`, the supervisor, `gc reload`, `gc rig add` and config edits refuse a
config that breaks them, and a running city keeps its old config;
`gc config show --validate`, `gc doctor` and the config validation API report
it as an error.

- its own directory, shared with no other rig and not the city root;
- its agents attached by rig name, not by the rig's path;
- no agent, pool slot, name-pool name or named session outside the rig whose
  identity reads as one inside the namespace (a city agent named
  `beta--worker` reads as `beta/worker`);
- every qualified `default_sling_target` inside the namespace.

## See it

`gc rig list --json` shows `federation` and `namespace` on a rig when they are
not the default:

```json
{"name":"beta","path":"/srv/work/beta","prefix":"be","hq":false,"suspended":false,"running":true,"federation":"rig","namespace":"exclusive","beads":"initialized"}
```

## What it does not cover

- `bd` run directly by people or agents, and any writer other than Gas City.
- Custom `work_query`, `scale_check` and `sling_query` commands.
- Session names built at runtime from `[workspace] session_template` or an
  agent's `tmux_alias`. The load checks only configured identities.
- Other cities. Each city attaching the store must set the key itself.

<Warning>
Builds without this setting ignore the `federation` key with an unknown-field
warning and act on every row of the shared store. Never move a city that has a
guarded rig to an older build. Detach the rig first.
</Warning>
