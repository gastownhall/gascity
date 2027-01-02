---
title: "CLI Reference"
description: "Every gc command, flag, and example, generated from the CLI definitions."
---

> **Auto-generated** — do not edit. Run `go run ./cmd/genschema` to regenerate.

## Global Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--city` | string |  | path to the city directory (default: walk up from cwd) |
| `--city-name` | string |  | remote city name for --city-url (does not overload --city) |
| `--city-url` | string |  | operate a REMOTE city at this base URL (https, or http on a loopback host; requires --city-name). A remote target is served by the API, so --json prints the API rendering where a command has two |
| `--context` | string |  | operate the REMOTE city named by this context (~/.gc/contexts.toml) |
| `--json-schema` | string |  | emit JSON Schema for this command; optional value: result or failure |
| `--rig` | string |  | rig name or path (default: discover from cwd) |

## gc

Gas City CLI — orchestration-builder for multi-agent workflows

```
gc [flags]
```

| Subcommand | Description |
|------------|-------------|
| [gc agent](#gc-agent) | Manage agent configuration |
| [gc agent-script](#gc-agent-script) | Run a deterministic YAML agent script |
| [gc analyze](#gc-analyze) | Read-only analysis over events and beads |
| [gc bd](#gc-bd) | Run a bd command in the correct rig directory |
| [gc beads](#gc-beads) | Manage the beads provider |
| [gc build-image](#gc-build-image) | Build a prebaked agent container image |
| [gc cities](#gc-cities) | List registered cities |
| [gc completion](#gc-completion) | Generate the autocompletion script for the specified shell |
| [gc config](#gc-config) | Inspect and validate city configuration |
| [gc context](#gc-context) | Manage named remote cities (~/.gc/contexts.toml) |
| [gc converge](#gc-converge) | Manage convergence loops (bounded iterative refinement) |
| [gc convoy](#gc-convoy) | Manage convoys — graphs of related work |
| [gc costs](#gc-costs) | Show per-run usage and estimated cost for this city |
| [gc dashboard](#gc-dashboard) | Open the web dashboard in your browser |
| [gc doctor](#gc-doctor) | Check workspace health |
| [gc dolt-cleanup](#gc-dolt-cleanup) | Find and remove orphaned Dolt databases (Go-side core) |
| [gc event](#gc-event) | Event operations |
| [gc events](#gc-events) | Show events from the GC API |
| [gc extmsg](#gc-extmsg) | Manage external-conversation bindings |
| [gc formula](#gc-formula) | Manage and inspect formulas |
| [gc github](#gc-github) | GitHub integration commands |
| [gc graph](#gc-graph) | Show dependency graph for beads |
| [gc handoff](#gc-handoff) | Send handoff mail and restart controller-managed sessions |
| [gc help](#gc-help) | Help about any command |
| [gc hook](#gc-hook) | Find routed work for an agent |
| [gc import](#gc-import) | Manage pack imports |
| [gc init](#gc-init) | Initialize a new city |
| [gc lint](#gc-lint) | Validate a pack before merge |
| [gc login](#gc-login) | Log in to a hosted Gas City service |
| [gc logout](#gc-logout) | Log out of a hosted Gas City service (revoke the session and forget the token) |
| [gc mail](#gc-mail) | Send and receive messages between agents and humans |
| [gc maintenance](#gc-maintenance) | Dolt store maintenance (observe-only: no gc or snapshot yet) |
| [gc mcp](#gc-mcp) | Inspect projected MCP config |
| [gc metrics](#gc-metrics) | Inspect or control Gas City command usage metrics |
| [gc nudge](#gc-nudge) | Inspect and deliver deferred nudges |
| [gc order](#gc-order) | Manage orders (scheduled and event-driven dispatch) |
| [gc pack](#gc-pack) | Manage remote pack sources |
| [gc prime](#gc-prime) | Output the behavioral prompt for an agent |
| [gc prompt](#gc-prompt) | Author and inspect agent prompt templates |
| [gc provider](#gc-provider) | Provider management utilities |
| [gc ready](#gc-ready) | List ready (claimable) work across every store in the city |
| [gc register](#gc-register) | Register a city with the machine-wide supervisor |
| [gc reload](#gc-reload) | Reload the current city's config without restarting the city/controller |
| [gc restart](#gc-restart) | Restart all agent sessions in the city |
| [gc resume](#gc-resume) | Resume a suspended city |
| [gc rig](#gc-rig) | Manage rigs (projects) |
| [gc runtime](#gc-runtime) | Process-intrinsic runtime operations |
| [gc service](#gc-service) | Inspect workspace services |
| [gc session](#gc-session) | Manage interactive chat sessions |
| [gc shell](#gc-shell) | Manage the Gas City shell integration hook |
| [gc skill](#gc-skill) | List visible skills |
| [gc sling](#gc-sling) | Route work to a session config or agent |
| [gc start](#gc-start) | Start the city under the machine-wide supervisor |
| [gc status](#gc-status) | Show city-wide status overview |
| [gc stop](#gc-stop) | Stop all agent sessions in the city |
| [gc storage](#gc-storage) | Inspect and migrate this city's storage-class layout |
| [gc supervisor](#gc-supervisor) | Manage the machine-wide supervisor |
| [gc suspend](#gc-suspend) | Suspend the city (all agents effectively suspended) |
| [gc trace](#gc-trace) | Inspect and control session reconciler tracing |
| [gc unregister](#gc-unregister) | Remove a city from the machine-wide supervisor |
| [gc version](#gc-version) | Print gc version |
| [gc wait](#gc-wait) | Inspect and manage durable session waits |
| [gc whoami](#gc-whoami) | Show the authenticated hosted Gas City account |
| [gc worktree](#gc-worktree) | Ensure or verify agent workspace worktrees |

## gc agent

Manage agent configuration in city.toml.

Runtime operations (attach, list, peek, nudge, kill, start, stop, destroy)
have moved to "gc session" and "gc runtime".

```
gc agent
```

| Subcommand | Description |
|------------|-------------|
| [gc agent add](#gc-agent-add) | Add an agent scaffold |
| [gc agent is-foreign](#gc-agent-is-foreign) | Report whether this city can vouch for a claim's assignee |
| [gc agent list](#gc-agent-list) | List configured agents |
| [gc agent resume](#gc-agent-resume) | Resume a suspended agent |
| [gc agent suspend](#gc-agent-suspend) | Suspend an agent (reconciler will skip it) |

## gc agent add

Add a new agent scaffold under agents/&lt;name&gt;/.

Creates agents/&lt;name&gt;/prompt.template.md and, when needed,
agents/&lt;name&gt;/agent.toml. These files live in the city directory and do
not append [[agent]] blocks to city.toml.

Use --prompt-template to copy prompt content from an existing file into
the canonical prompt.template.md location. Schema-2 convention agents are
city-scoped; define rig-scoped agents in pack config or [[patches.agent]].
Use --suspended to scaffold the agent in a suspended state.

```
gc agent add --name <name> [flags]
```

**Example:**

```
gc agent add --name mayor
gc agent add --name polecat
gc agent add --name worker --prompt-template ./worker.md --suspended
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--dir` | string |  | Legacy working directory for schema-1 agents; schema-2 convention agents are city-scoped |
| `--json` | bool |  | Output in JSONL format |
| `--name` | string |  | Name of the agent |
| `--prompt-template` | string |  | Path to prompt template file (relative to city root) |
| `--suspended` | bool |  | Register the agent in suspended state |

## gc agent is-foreign

Report whether this city can vouch for a claim's assignee identity.

An identity is local when it resolves against this city's roster (configured
agents, named sessions, pool and namepool instances), or when one of this
city's own session records, open or closed, answers to it under its bead ID,
session name, alias, configured named identity or sole alias-history entry.
Anything else is foreign: on a shared rig store, another city's claims look
exactly like this. Every identity shape is checked, qualified or bare.

Exit codes:
  0  local    this city can vouch for the identity
  1  foreign  this city cannot vouch for it; protect the claim
  2  unknown  this city cannot answer (no roster, a failed lookup, bad usage);
              protect the claim

"local" is not a liveness claim: a dead local claimant is still local, and the
caller has to establish liveness itself.

Callers that reap claims on this verdict must fail closed: treat a missing
verb, exit 2, or unparseable output as "protect", never as "local". Pass the
identity after "--" when it is untrusted text.

```
gc agent is-foreign <identity> [flags]
```

**Example:**

```
gc agent is-foreign repo/worker-3
gc agent is-foreign --json -- "$assignee"
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSON format |

## gc agent list

List configured agents from the resolved city configuration.

Use --json to inspect agent routing fields, including effective work_query
and sling_query values.

```
gc agent list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSON format |

## gc agent resume

Resume a suspended agent by clearing suspended in its durable config.

The reconciler will start the agent on its next tick. Supports bare
names (resolved via rig context) and qualified names (e.g. "myrig/worker").

```
gc agent resume <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSONL format |

## gc agent suspend

Suspend an agent by setting suspended=true in its durable config.

Suspended agents are skipped by the reconciler — their sessions are not
started or restarted. The reconciler drains a live session unless it
still holds open assigned work, and while suspended "gc hook --claim"
claims nothing: it answers with a drain instead. Use "gc agent resume"
to restore.

```
gc agent suspend <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSONL format |

## gc agent-script

Run a deterministic YAML agent script for examples and demos.

The runner probes gc hook once, selects the matching turn, and executes the
configured actions. It is intentionally small and generic: role behavior stays
in the YAML script.

Status: experimental. Gas City owns this runner so repository examples can be
tested without external helper binaries; the YAML action surface may change
until a stable SDK boundary exists.

For k8s-backed agent-script agents, set lifecycle = "one_shot" in the agent
config so the runtime treats a clean script exit as expected work completion
instead of startup death.

```
gc agent-script --script <path> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--script` | string |  | agent script YAML file |

## gc analyze

Analyze produces correlated reports over the events log and
bead state. All subcommands are read-only and safe to run alongside a
live controller.

```
gc analyze
```

| Subcommand | Description |
|------------|-------------|
| [gc analyze reliability](#gc-analyze-reliability) | Correlate session-lifecycle events with model/version/rig |
| [gc analyze work-record](#gc-analyze-work-record) | Report work-record close-gate coverage across closed beads |

## gc analyze reliability

Reliability reports per-(model, prompt_version, rig) counts of
the tracked session-lifecycle events:

  session.crashed
  session.quarantined (reserved; current production paths do not emit it)
  session.idle_killed
  session.draining

Worker.operation events from #1252 supply the (model, prompt_version,
agent_name) tuple per session. Lifecycle events get attributed via the
session id or producer aliases from worker.operation payloads. Sessions
with worker.operation events but no lifecycle events count toward the
per-group total — they're the denominator side of crash-rate
calculations. Model and prompt_version are best-effort dimensions; the
report warns when the source event stream is missing them.

Read-only: this command never writes events or beads.

```
gc analyze reliability [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--city` | string |  | city directory (default: discover from cwd) |
| `--events` | string |  | explicit events.jsonl path (overrides city discovery) |
| `--json` | bool |  | emit JSON instead of a table |
| `--model` | string |  | filter to a specific model |
| `--rig` | string |  | filter to a specific rig |
| `--since` | string | `7d` | start of the analysis window — duration (1h, 7d) or RFC3339 timestamp |
| `--until` | string |  | end of the analysis window — duration (0s = now, 30m = 30 minutes ago) or RFC3339 timestamp |

## gc analyze work-record

Work-record scans closed, worker-claimable beads and reports how
many carry a valid gc.work_outcome (shipped, no-op, blocked, abandoned)
versus how many are missing one, per the work-record close gate
(ADR-0009, cmd/gc/work_record_gate.go). Control/structural beads (gc.kind
workflow roots, scope/run/check/drain steps, etc.) and non-task beads are
excluded — they are not subject to the gate.

Scope: scans the city (HQ) bead store only; rig stores are not included.
"Covered" means the bead carries a valid gc.work_outcome value; it does not
re-check the rest of the close contract (e.g. commits for "shipped").

--limit caps the newest closed rows read before eligibility filtering, so a
bounded report covers only the gated beads among them; use --limit 0 for an
exact report.

Read-only: this command never writes beads.

```
gc analyze work-record [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--city` | string |  | city directory (default: discover from cwd) |
| `--json` | bool |  | emit JSON instead of a table |
| `--limit` | int | `500` | maximum number of closed beads to read before eligibility filtering (0 = scan every closed bead; use 0 for an exact report) |

## gc bd

Run a bd command routed to the correct rig directory.

When beads belong to a rig (not the city root), bd must run from the
rig directory to find the correct .beads database. This command resolves
the rig automatically from the --rig flag or by detecting the bead prefix
in the arguments.

Use --rig &lt;name&gt; to pin a specific rig store, or --city &lt;path&gt; to pin the
city (HQ) store. An explicit --city is a true scope override: it forces the
city store and disables rig auto-detection (GC_RIG, cwd, bead prefix), so a
deliberate city-scoped query is never silently downgraded to a rig store.

On a city that serves a coordination class from its own [storage] binding,
a by-id read or write of a bead that binding owns is answered in process
from the binding, not by bd against a work store that does not hold it.
--rig is refused for those beads rather than ignored or honored: it names a
work scope, and a relocated class is not partitioned by rig, so there is
nothing to narrow within. Drop --rig for a class-owned id. Auto-detected
scope (GC_RIG, -C, cwd) is unaffected, and --city still selects which city's
binding answers.

"gc bd ready" is refused outright on such a city, whatever arguments it is
given, and so is "gc bd list --ready", which bd documents as the same
semantics: both compute a frontier over one ledger and take no selector that
could reach another, so the answer is the work-class subset of the city's
ready set with no way to tell. Use "gc ready", which federates every store
the city spreads work across. It is flag-compatible with the "bd ready"
invocation the generated work query builds, not with all of "bd ready" —
"gc ready --help" lists what it takes. A city that relocates no class is
unaffected.

All arguments after "gc bd" are forwarded to bd unchanged, with two
exceptions. A "list" that filters on the wisps (ephemeral) tier —
"--type=molecule", "--type=wisp", "--mol-type", "--wisp-type" — also gets
"--include-infra". bd skips that tier on any list without the flag, so those
filters would otherwise return [] and exit 0 on a ledger full of live
molecules. Every other list is forwarded as written. A ready frontier —
"ready", or "list --ready" — also gets "--exclude-type=session" and
"--exclude-label=order-tracking". gc's per-agent session beads and per-run
order-tracking beads are open, unassigned and unblocked for their whole
lifetime, so bd would list them as claimable work; claiming or closing one
edits the reconciler's own state. Each exclusion is dropped when the argv
already names what it would hide ("--type session", "--label
order-tracking") or already excludes it. The label exclusion is also
dropped when "--skip-labels" is set, which bd will not combine with
"--exclude-label". "heartbeat
&lt;issue-id&gt;" forwards to bd's native heartbeat, which refreshes the claim's
lease and fails loudly when the caller no longer owns it. "show &lt;id&gt;
--watch" (or "show --current --watch", or the "view" alias) is served by gc
on two kinds of scope: one that uses bd's proxied-server transport (the
default for a new city), where bd refuses watch mode, and one whose store bd
reaches over http, where enterprise bd refuses it and OSS bd would poll the
shared server every 2 seconds. gc re-runs "bd show" every 2 seconds on a
proxied scope and every 10 to 12 seconds on an http scope, and redraws when
the bead's status or update time changes, until Ctrl+C. A failing read is
reported once, with bd's error; the last view stays up and the wait between
reads doubles, up to 5 minutes, until a read succeeds, which is reported
too. Like bd's own watch, it renders the plain form and ignores show's
display flags (--json, --short, --long, --refs, --children). gc adds one
subcommand of its own: "release-if-current &lt;issue-id&gt; &lt;assignee&gt;", which
conditionally resets an in-progress assignment only when the bead still has
that assignee. It is routed by the issue id, as "show" and "update" are; the
assignee never selects the store. It prints "released" when it cleared the
assignment and "skipped" when that store holds the bead under another
assignee or status, and exits 1 when that store does not hold the bead.

gc bd forces BD_EXPORT_AUTO=false to prevent bd's git auto-export hook
from wedging the wrapper after printing command output. To write a JSONL
snapshot, run "gc bd export".

```
gc bd [bd-args...]
```

**Example:**

```
gc bd --rig my-project list
gc bd --rig my-project create "New task"
gc bd show my-project-abc          # auto-detects rig from bead prefix
gc bd list --rig my-project -s open
gc bd --city /path/to/city list    # pins the city (HQ) store, no rig auto-detect
gc bd heartbeat my-project-abc     # refresh the claim lease you hold
gc bd release-if-current my-project-abc worker-1
```

## gc beads

Manage the beads provider (backing store for issue tracking).

Subcommands for topology operations, health checking, diagnostics, exact-store
metadata compare-and-set, and read-only list/show routed through the supervisor
API with transparent fallback to direct bd reads.

```
gc beads
```

| Subcommand | Description |
|------------|-------------|
| [gc beads city](#gc-beads-city) | Manage canonical city endpoint topology |
| [gc beads health](#gc-beads-health) | Check beads provider health |
| [gc beads list](#gc-beads-list) | List beads (API-routed with bd fallback) |
| [gc beads metadata-cas](#gc-beads-metadata-cas) | Atomically compare and set one metadata key in an exact local store |
| [gc beads show](#gc-beads-show) | Show a single bead (API-routed with bd fallback) |

## gc beads city

Manage the canonical city endpoint topology for bd-backed beads stores.

Use use-managed to make the city GC-managed again. Use use-external to pin the
city to an external Dolt endpoint and rewrite inherited rig mirrors. Use
migrate-proxied to move a legacy GC-managed city onto bd's proxied-server
topology.

use-managed and use-external manage gc-owned endpoint topology only. They refuse
a city whose store the beads provider owns — one journaled in
.gc/scope-ownership.json, one transferred by the ownership handoff, or one bd's
metadata binds to the proxied-server path — because that endpoint lives in bd's
own files and is bd's to change.

```
gc beads city
```

| Subcommand | Description |
|------------|-------------|
| [gc beads city migrate-proxied](#gc-beads-city-migrate-proxied) | Migrate a legacy GC-managed city to bd's proxied-server topology |
| [gc beads city use-external](#gc-beads-city-use-external) | Set the city endpoint to an external Dolt server |
| [gc beads city use-managed](#gc-beads-city-use-managed) | Set the city endpoint to GC-managed |

## gc beads city migrate-proxied

Migrate a legacy GC-managed city, and the rigs that share its Dolt data
directory, onto bd's proxied-server topology.

The city's gc-managed `dolt sql-server` must already be stopped: run gc stop
first. bd cannot see a server gc started (it looks only for its own pid file),
so migrating against a live one commits the mode flip and leaves the scope
unusable until the server dies.

Each scope is migrated with bd's own `bd migrate from-server-to-proxied-server`,
city first. The command is idempotent — an already-proxied scope reports
"already migrated" — so a partially failed run can simply be rerun. It also
retires gc's own runtime publication for the city it just handed over.

On bd v1.3.0 this is the only supported migration for a legacy GC-managed city.
Procedure, refusals and recovery: engdocs/runbooks/beads-migrate-proxied.md.

```
gc beads city migrate-proxied [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--dry-run` | bool |  | report the plan without migrating anything |
| `--json` | bool |  | emit the per-scope report as JSON |
| `--rig` | stringArray |  | migrate only this rig (repeatable; default is every rig in city.toml) |

## gc beads city use-external

Set the city endpoint to an external Dolt server

```
gc beads city use-external [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--adopt-unverified` | bool |  | record the endpoint without live validation |
| `--dry-run` | bool |  | show the canonical changes without writing files |
| `--host` | string |  | external Dolt host |
| `--port` | string |  | external Dolt port |
| `--user` | string |  | external Dolt user |

## gc beads city use-managed

Set the city endpoint to GC-managed

```
gc beads city use-managed [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--dry-run` | bool |  | show the canonical changes without writing files |

## gc beads health

Check beads provider health and attempt recovery on failure.

Delegates to the provider's lifecycle health operation. For exec
providers (including bd/dolt), the script handles multi-tier checking
and recovery internally. For the file provider, always succeeds (no-op).

For bd (dolt), a server that answers SQL is not enough: the city's
database must be in the server catalog (and, for a gc-managed server,
on disk), its default branch head must resolve, and a sample write and
read against it must succeed. Any failure reports unhealthy.

Also used by the beads-health system order for periodic monitoring.

```
gc beads health [flags]
```

**Example:**

```
gc beads health
gc beads health --quiet
gc beads health --json
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON result |
| `--quiet` | bool |  | silent on success, stderr on failure |

## gc beads list

List beads across all rigs, routed through the supervisor API when
the controller is alive and falling back to a direct multi-store read
otherwise.

Supports --label, --status, --assignee, --all, and --format.
--format=json prints a JSON array of beads, the same on every route
for a local city. For a remote city (--context, --city-url/--city-name, GC_CITY_URL,
GC_CITY_CONTEXT, or the context selected by gc context use) it prints
&#123;"beads": [...], "_cache_age_s": N&#125;, where _cache_age_s is the age in
seconds of the remote supervisor's bead cache.

For a local city the array carries no cache age: when the supervisor
API answers, the beads come from the supervisor's bead cache, which can
lag the stores, so a bare array is not evidence of an uncached read. Set
GC_NO_API=1 to read the stores directly, or name the city with
--city-url and --city-name to get the envelope with its _cache_age_s.

A city or rig bead store that cannot be opened or read fails the command
(exit 1, naming the store) rather than being left out of the list. For
a local city whose relocated class binding cannot be read, the command
warns on stderr, lists the remaining stores and exits 0.

The bare --json flag is reserved by the CLI's JSON-contract layer and is
not wired for this command; use --format=json.

--assignee is the cross-ledger form of "bd list --assignee". Bare bd
reads a single ledger, so a bead that lives on a RIG ledger but is
assigned to a city-scoped agent is invisible to it; this command sweeps
every rig store plus the city store, so it answers "what is assigned to
this agent anywhere in town" in one call. Use it when an agent's own
startup work check comes back empty but work is genuinely assigned to
it. The match is an exact comparison against the bead's stored assignee
— no identity resolution happens, so pass the identity form the work is
actually assigned under.

```
gc beads list [flags]
```

**Example:**

```
gc beads list
gc beads list --label ready-to-build
gc beads list --status open --format=json
gc beads list --assignee city.agent-a --status in_progress
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--all` | bool |  | include closed beads (default: all nonclosed statuses) |
| `--assignee` | string |  | filter to beads whose stored assignee matches this string exactly (across every rig and the city) |
| `--format` | string | `text` | output format: text or json |
| `--label` | string |  | filter to beads carrying this label |
| `--status` | string |  | filter to beads in this status |

## gc beads metadata-cas

Atomically compare and set one metadata key in one exact local bead store.

The store must be selected explicitly with --store-ref=city:&lt;name&gt; or
--store-ref=rig:&lt;name&gt;. This command never scans other stores, follows a
cross-store fallback, or operates on a remote city. A conflict is an ordinary
zero-exit outcome; capability, transport, readback, and validation failures are
non-zero.

Legacy file-provider cities created before scope-local file stores may map city
and rig references to the same shared city file. That provider-layout alias is
preserved for compatibility; it is not a search or cross-store fallback.

Use --json for the canonical machine-output contract. --format=json remains
accepted for compatibility. Combining --json with an explicit --format=text is
a usage error.

```
gc beads metadata-cas <bead-id> [flags]
```

**Example:**

```
gc beads metadata-cas tr-123 \
  --store-ref=rig:tributary \
  --key=semantic_review_sha \
  --expected=old-sha \
  --next=new-sha \
  --json
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--expected` | string |  | expected current value (explicit empty is allowed) |
| `--format` | string | `text` | output format: text or json |
| `--json` | bool |  | emit the canonical JSON result |
| `--key` | string |  | metadata key to compare and set |
| `--next` | string |  | replacement value (explicit empty is allowed) |
| `--store-ref` | string |  | exact local store: city:&lt;name&gt; or rig:&lt;name&gt; |

## gc beads show

Show one bead by ID, routed through the supervisor API when the
controller is alive and falling back to a direct multi-store lookup
otherwise.

Supports --format. --format=json prints the bead as a JSON object, the
same on every route for a local city. For a remote city (--context,
--city-url/--city-name, GC_CITY_URL, GC_CITY_CONTEXT, or the context
selected by gc context use) it prints &#123;"bead": &#123;...&#125;, "_cache_age_s": N&#125;,
where _cache_age_s is the age in seconds of the remote supervisor's bead
cache.

For a local city the object carries no cache age: when the supervisor
API answers, the bead comes from the supervisor's bead cache, which can
lag the stores, so a bare object is not evidence of an uncached read.
Set GC_NO_API=1 to read the stores directly, or name the city with
--city-url and --city-name to get the envelope with its _cache_age_s.

The bare --json flag is reserved by the CLI's JSON-contract layer and is
not wired for this command; use --format=json.

```
gc beads show <bead-id> [flags]
```

**Example:**

```
gc beads show ga-abc
gc beads show ga-abc --format=json
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--format` | string | `text` | output format: text or json |

## gc build-image

Assemble a Docker build context from city config, prompts, formulas,
and rig content, then build a container image with everything pre-staged.

Pods using the prebaked image skip init containers and file staging,
reducing startup from 30-60s to seconds. Configure with prebaked = true
in [session.k8s].

Secrets (Claude credentials) are never baked — they stay as K8s Secret
volume mounts at runtime.

```
gc build-image [city-path] [flags]
```

**Example:**

```
# Build context only (no docker build)
gc build-image ~/bright-lights --context-only

# Build and tag image
gc build-image ~/bright-lights --tag my-city:latest

# Build with rig content baked in
gc build-image ~/bright-lights --tag my-city:latest --rig-path demo:/path/to/demo

# Build and push to registry
gc build-image ~/bright-lights --tag registry.io/my-city:latest --push
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--base-image` | string | `gc-agent:latest` | base Docker image |
| `--context-only` | bool |  | write build context without running docker build |
| `--json` | bool |  | emit JSON summary |
| `--push` | bool |  | push image after building |
| `--rig-path` | stringSlice |  | rig name:path pairs (repeatable) |
| `--tag` | string |  | image tag (required unless --context-only) |

## gc cities

List all cities registered with the machine-wide supervisor.

```
gc cities [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output one JSONL result record |

| Subcommand | Description |
|------------|-------------|
| [gc cities list](#gc-cities-list) | List registered cities |

## gc cities list

List registered cities

```
gc cities list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output one JSONL result record |

## gc completion

Generate the autocompletion script for gc for the specified shell.
See each sub-command's help for details on how to use the generated script.

```
gc completion
```

| Subcommand | Description |
|------------|-------------|
| [gc completion bash](#gc-completion-bash) | Generate the autocompletion script for bash |
| [gc completion fish](#gc-completion-fish) | Generate the autocompletion script for fish |
| [gc completion powershell](#gc-completion-powershell) | Generate the autocompletion script for powershell |
| [gc completion zsh](#gc-completion-zsh) | Generate the autocompletion script for zsh |

## gc completion bash

Generate the autocompletion script for the bash shell.

This script depends on the 'bash-completion' package.
If it is not installed already, you can install it via your OS's package manager.

To load completions in your current shell session:

```
source <(gc completion bash)
```

To load completions for every new session, execute once:

#### Linux:

```
gc completion bash > /etc/bash_completion.d/gc
```

#### macOS:

```
gc completion bash > $(brew --prefix)/etc/bash_completion.d/gc
```

You will need to start a new shell for this setup to take effect.

```
gc completion bash
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--no-descriptions` | bool |  | disable completion descriptions |

## gc completion fish

Generate the autocompletion script for the fish shell.

To load completions in your current shell session:

```
gc completion fish | source
```

To load completions for every new session, execute once:

```
gc completion fish > ~/.config/fish/completions/gc.fish
```

You will need to start a new shell for this setup to take effect.

```
gc completion fish [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--no-descriptions` | bool |  | disable completion descriptions |

## gc completion powershell

Generate the autocompletion script for powershell.

To load completions in your current shell session:

```
gc completion powershell | Out-String | Invoke-Expression
```

To load completions for every new session, add the output of the above command
to your powershell profile.

```
gc completion powershell [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--no-descriptions` | bool |  | disable completion descriptions |

## gc completion zsh

Generate the autocompletion script for the zsh shell.

If shell completion is not already enabled in your environment you will need
to enable it.  You can execute the following once:

```
echo "autoload -U compinit; compinit" >> ~/.zshrc
```

To load completions in your current shell session:

```
source <(gc completion zsh)
```

To load completions for every new session, execute once:

#### Linux:

```
gc completion zsh > "${fpath[1]}/_gc"
```

#### macOS:

```
gc completion zsh > $(brew --prefix)/share/zsh/site-functions/_gc
```

You will need to start a new shell for this setup to take effect.

```
gc completion zsh [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--no-descriptions` | bool |  | disable completion descriptions |

## gc config

Inspect, validate, and debug the resolved city configuration.

The config system supports multi-file composition with includes,
packs, patches, and overrides. Use "show" to dump the resolved
config and "explain" to see where each value originated.

```
gc config
```

| Subcommand | Description |
|------------|-------------|
| [gc config explain](#gc-config-explain) | Show resolved config with provenance annotations |
| [gc config show](#gc-config-show) | Dump the resolved city configuration as TOML |

## gc config explain

Show the resolved configuration with provenance.

For agents (default): displays every resolved field with an annotation
showing which config file provided the value. Use --rig and --agent to
filter.

For providers (--provider): displays the resolved ProviderSpec along
with per-field and per-map-key attribution — which chain layer
(builtin:X or providers.Y) contributed each value. Useful for
debugging base-chain inheritance.

Use --json to emit machine-readable output (providers only).

```
gc config explain [flags]
```

**Example:**

```
gc config explain
gc config explain --agent mayor
gc config explain --rig my-project
gc config explain --provider codex-max
gc config explain --provider codex-max --json
gc config explain -f overlay.toml --agent polecat
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--agent` | string |  | filter to a specific agent name |
| `-f`, `--file` | stringArray |  | additional config files to layer (can be repeated) |
| `--json` | bool |  | emit JSON (requires --provider) |
| `--provider` | string |  | explain a provider's resolved chain instead of agents |
| `--rig` | string |  | filter to agents in this rig |

## gc config show

Dump the fully resolved city configuration as TOML.

Loads city.toml with all includes, packs, patches, and overrides,
then outputs the merged result. Use --validate to check for errors
without printing. Use --provenance to see which file contributed each
config element. Use -f to layer additional config files.

```
gc config show [flags]
```

**Example:**

```
gc config show
gc config show --validate
gc config show --provenance
gc config show --json
gc config show -f overlay.toml
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `-f`, `--file` | stringArray |  | additional config files to layer (can be repeated) |
| `--json` | bool |  | emit JSON |
| `--provenance` | bool |  | show where each config element originated |
| `--validate` | bool |  | validate config and exit (0 = valid, 1 = errors) |

## gc context

Manage the client-side registry of named remote cities.

A context names a remote city the gc CLI can operate over the HTTP+SSE control
plane: its URL, the remote city name, and an optional credential command. Select
a context per-invocation with --context &lt;name&gt;, or set a sticky default with
'gc context use &lt;name&gt;' (a discoverable local city always wins over the default).

```
gc context
```

| Subcommand | Description |
|------------|-------------|
| [gc context add](#gc-context-add) | Add a named remote city |
| [gc context current](#gc-context-current) | Show which city the current flags/env/cwd would target |
| [gc context list](#gc-context-list) | List named remote cities |
| [gc context remove](#gc-context-remove) | Remove a named remote city |
| [gc context show](#gc-context-show) | Show a named remote city |
| [gc context use](#gc-context-use) | Set the sticky default context |

## gc context add

Add a named remote city to ~/.gc/contexts.toml.

--url is required and must be https for a non-loopback host. --city sets the
remote city name (defaults to &lt;name&gt;). At most one credential technique applies:
--grant-command mints an X-GC-City-Write grant for a direct hardened self-host;
--credential-command mints a transport bearer consumed by an edge/proxy.

```
gc context add <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--ca-file` | string |  | PEM CA bundle to verify the server certificate |
| `--city` | string |  | remote city name (default: &lt;name&gt;) |
| `--credential-audience` | string |  | credential provider audience (provider mode) |
| `--credential-command` | string |  | command that mints a transport bearer (edge/proxy fronted) |
| `--credential-org` | string |  | optional credential provider organization (provider mode) |
| `--credential-required-scopes` | string |  | JSON array of required credential scopes (provider mode) |
| `--grant-command` | string |  | command that mints an X-GC-City-Write grant (direct hardened self-host) |
| `--insecure-skip-verify` | bool |  | skip TLS verification (dev only) |
| `--timeout` | string |  | REST request timeout, e.g. 120s (never applied to SSE streams) |
| `--tls-server-name` | string |  | override the TLS SNI / certificate name |
| `--url` | string |  | remote city base URL (https required for non-loopback) |

## gc context current

Dry-run the target resolver and report the winning tier.

Applies the same precedence as every command — explicit flag &gt; explicit env &gt;
local city discovery &gt; sticky default — and prints the target it would use,
noting what was shadowed. Makes no network call.

```
gc context current
```

## gc context list

List named remote cities

```
gc context list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit one JSONL record per context |

## gc context remove

Remove a named remote city

```
gc context remove <name>
```

## gc context show

Show a named remote city

```
gc context show <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit a JSONL record |

## gc context use

Set the sticky default remote city.

The default is used only when no local city is discoverable from the current
directory — a local city always wins (git-like). Clear it with 'gc context use'
with no arguments is not supported; remove the default by removing the context.

```
gc context use <name>
```

## gc converge

Convergence loops are bounded multi-step refinement cycles.

A root bead + formula + gate = repeat until the gate passes or max
iterations are reached. The controller processes wisp_closed events
and drives the loop automatically.

```
gc converge
```

| Subcommand | Description |
|------------|-------------|
| [gc converge approve](#gc-converge-approve) | Approve and close a convergence loop (manual gate) |
| [gc converge create](#gc-converge-create) | Create a convergence loop |
| [gc converge iterate](#gc-converge-iterate) | Force next iteration (manual gate) |
| [gc converge list](#gc-converge-list) | List convergence loops |
| [gc converge retry](#gc-converge-retry) | Retry a terminated convergence loop |
| [gc converge status](#gc-converge-status) | Show convergence loop status |
| [gc converge stop](#gc-converge-stop) | Stop a convergence loop |
| [gc converge test-gate](#gc-converge-test-gate) | Dry-run the gate condition (no state changes) |
| [gc converge test-trigger](#gc-converge-test-trigger) | Dry-run the trigger condition (no state changes) |

## gc converge approve

Approve and close a convergence loop (manual gate)

```
gc converge approve <bead-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output JSONL summary |

## gc converge create

Create a convergence loop

```
gc converge create [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--evaluate-prompt` | string |  | Custom evaluate prompt (overrides formula default) |
| `--formula` | string |  | Formula to use (required) |
| `--gate` | string | `manual` | Gate mode: manual, condition, hybrid |
| `--gate-condition` | string |  | Path to gate condition script |
| `--gate-timeout` | string | `5m0s` | Gate execution timeout |
| `--gate-timeout-action` | string | `iterate` | Action on gate timeout: iterate, retry, manual, terminate |
| `--json` | bool |  | Output JSONL summary |
| `--max-iterations` | int | `5` | Maximum iterations |
| `--target` | string |  | Target agent (required) |
| `--title` | string |  | Convergence loop title |
| `--trigger` | string |  | Iteration trigger mode: event (gate each iteration on --trigger-condition). Empty disables. |
| `--trigger-condition` | string |  | Path to trigger condition script (required when --trigger=event) |
| `--var` | stringArray |  | Template variable (key=value, repeatable) |

## gc converge iterate

Force next iteration (manual gate)

```
gc converge iterate <bead-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output JSONL summary |

## gc converge list

List convergence loops

```
gc converge list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--all` | bool |  | Include closed/terminated loops |
| `--all-rigs` | bool |  | List loops from city/HQ and every bound rig |
| `--json` | bool |  | Output as JSON |
| `--state` | string |  | Filter by state (active, waiting_manual, terminated) |

## gc converge retry

Retry a terminated convergence loop

```
gc converge retry <bead-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output JSONL summary |
| `--max-iterations` | int |  | Override max iterations (default: inherit from source) |

## gc converge status

Show convergence loop status

```
gc converge status <bead-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output as JSON |

## gc converge stop

Stop a convergence loop

```
gc converge stop <bead-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output JSONL summary |

## gc converge test-gate

Dry-run the gate condition (no state changes)

```
gc converge test-gate <bead-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output JSONL summary |

## gc converge test-trigger

Dry-run the trigger condition (no state changes)

```
gc converge test-trigger <bead-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output JSONL summary |

## gc convoy

Manage convoys — graphs of related work beads.

A convoy is a named graph of beads with dependencies. Convoys
group related issues via tracks dependencies.

Convoys are distinct from workflows — the DAGs compiled from
v2 formulas and managed by the dispatch
subsystem. The convoy lifecycle subcommands (create, list, status,
target, add, close, check, stranded, land) do not operate on
workflow roots; the dispatch subcommands (control, delete,
delete-source, reopen-source) manage workflow trees and their
control beads.

```
gc convoy
```

| Subcommand | Description |
|------------|-------------|
| [gc convoy add](#gc-convoy-add) | Add one or more issues to a convoy |
| [gc convoy check](#gc-convoy-check) | Auto-close convoys where all issues are closed |
| [gc convoy close](#gc-convoy-close) | Close a convoy |
| [gc convoy control](#gc-convoy-control) | Execute control beads or run the control-dispatcher loop |
| [gc convoy create](#gc-convoy-create) | Create a convoy and optionally track issues |
| [gc convoy delete](#gc-convoy-delete) | Close or delete a convoy and all its beads |
| [gc convoy delete-source](#gc-convoy-delete-source) | Close workflows sourced from a bead |
| [gc convoy land](#gc-convoy-land) | Land an owned convoy (terminate + cleanup) |
| [gc convoy list](#gc-convoy-list) | List open convoys with progress |
| [gc convoy reopen-source](#gc-convoy-reopen-source) | Reopen a source bead after workflow cleanup |
| [gc convoy status](#gc-convoy-status) | Show detailed convoy status |
| [gc convoy stranded](#gc-convoy-stranded) | Find convoys with ready work but no workers |
| [gc convoy target](#gc-convoy-target) | Set the target branch on a convoy |

## gc convoy add

Link one or more existing issue beads to a convoy.

Adds a tracks dependency from the convoy to each issue, making it appear
in the convoy's progress tracking without changing the issue parent.

```
gc convoy add <convoy-id> <bead-ids...> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc convoy check

Scan open convoys and auto-close any where all child issues are resolved.

Evaluates each open convoy's children. If all children have status
"closed", the convoy is automatically closed and an event is recorded.

A drain's unit convoy is closed once its drain control has closed,
whatever the status of the item it tracks, with that item's verdict as
gc.outcome: a drain never closes the items its unit convoys track.

The check skips a suspended rig's store, naming the rig on stderr, and
checks its convoys once the rig resumes. A store it cannot open or list,
or a convoy it cannot read or close, is named on stderr and the check
goes on with the rest, then exits 1. The exception is a city whose
convoys moved to a class binding: if the binding cannot be read, the
check closes nothing and exits 1. A convoy that changed or disappeared
after the check listed it is left for the next run and does not fail
the check.

```
gc convoy check [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc convoy close

Close a convoy bead manually.

Marks the convoy as closed regardless of child issue status. Use
"gc convoy check" to auto-close convoys where all issues are resolved.

```
gc convoy close <id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc convoy control

Process a single control bead, or run the control-dispatcher loop
with --serve to continuously process ready control beads.
Use --follow &lt;agent&gt; to filter the serve loop to a specific agent template.

```
gc convoy control [bead-id] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--follow` | string |  | Run serve loop filtered to a specific agent template |
| `--serve` | bool |  | Run the control-dispatcher loop (continuous) |

## gc convoy create

Create a convoy and optionally link existing issues to it.

Creates a convoy bead and tracks any provided issue IDs. Issues can
also be added later with "gc convoy add", which finds them in the
convoy's own store.

The convoy lands in the store of the rig named by --rig (a rig name).
Every issue's ID prefix must route to that same store. Without --rig it
lands in the first issue's store, or in the city store when no issues
are given; GC_RIG and the working directory do not choose the store.

```
gc convoy create <name> [issue-ids...] [flags]
```

**Example:**

```
gc convoy create sprint-42
gc convoy create sprint-42 issue-1 issue-2 issue-3
gc --rig frontend convoy create frontend-batch
gc convoy create deploy --owner mayor --notify mayor --merge mr
gc convoy create auth-rewrite --owned --target integration/auth-rewrite
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |
| `--merge` | string |  | merge strategy: direct, mr, local |
| `--notify` | string |  | notification target on completion |
| `--owned` | bool |  | mark convoy as owned (manual lifecycle, no auto-close) |
| `--owner` | string |  | convoy owner (who manages it) |
| `--target` | string |  | target branch inherited by child work beads |

## gc convoy delete

Close all open beads in a convoy, or delete them.

Searches all stores (city + rigs) for the convoy root and all beads
with matching gc.root_bead_id. Without --force, shows a preview.

By default, beads are closed with gc.outcome=skipped. Use --delete to
remove them from the store via bd delete --cascade --force.

```
gc convoy delete <convoy-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--delete` | bool |  | Delete beads from the store instead of closing |
| `-f`, `--force` | bool |  | Actually close/delete (without this, shows preview) |

## gc convoy delete-source

Find every live workflow root sourced from the given bead and close
its subtree. By default this is a preview. Use --apply to mutate.
Use --delete with --apply to also delete closed beads.

```
gc convoy delete-source <source-bead-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--apply` | bool |  | Actually close/delete matched workflows |
| `--delete` | bool |  | Also delete beads from the store after closing |
| `--rig` | string |  | Select the rig store for the source bead |
| `--store-ref` | string |  | Select the source bead store (city:&lt;name&gt; or rig:&lt;name&gt;) |

## gc convoy land

Land an owned convoy, verifying all children are closed.

Landing is the natural lifecycle termination for owned convoys created
via "gc sling --owned". It verifies all children are closed (or uses
--force), closes the convoy bead, and records a ConvoyClosed event.

```
gc convoy land <convoy-id> [flags]
```

**Example:**

```
gc convoy land gc-42
gc convoy land gc-42 --force
gc convoy land gc-42 --dry-run
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--dry-run` | bool |  | preview what would happen |
| `--force` | bool |  | land even with open children |
| `--json` | bool |  | emit JSONL result |

## gc convoy list

List all open convoys with completion progress.

Shows each convoy's ID, title, and the number of closed vs total
child issues.

Synthetic convoys (metadata gc.synthetic=true) are hidden by default:
the system mints one per formula launch on a single bead and per
drained work unit, so a busy city holds thousands of them. The output
says how many were hidden; --include-synthetic lists them too.

```
gc convoy list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--include-synthetic` | bool |  | also list synthetic convoys (gc.synthetic=true), minted for formula launches and drained work units |
| `--json` | bool |  | emit JSONL result |

## gc convoy reopen-source

Reopen a source bead after workflow cleanup

```
gc convoy reopen-source <source-bead-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--rig` | string |  | Select the rig store for the source bead |
| `--store-ref` | string |  | Select the source bead store (city:&lt;name&gt; or rig:&lt;name&gt;) |

## gc convoy status

Show detailed status of a convoy and all its child issues.

Displays the convoy's ID, title, status, completion progress, and a
table of all child issues with their status and assignee.

```
gc convoy status <id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc convoy stranded

Find open issues in convoys that have no assignee.

Lists issues that are ready for work but not claimed by any agent.
Useful for identifying bottlenecks in convoy processing.

```
gc convoy stranded [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc convoy target

Set the target branch metadata on a convoy.

Child work beads can inherit this target branch when slung with
feature-branch formulas such as mol-polecat-work.

```
gc convoy target <convoy-id> <branch> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc costs

Aggregate recorded usage facts (model tokens and compute wall-seconds)
by run for local cost insight.

Reads .gc/usage.jsonl (the local usage sink) and groups facts by run id. This
reflects facts only under the default "local" usage provider; with an "exec:"
or "discard" provider the facts are forwarded out of process or dropped, so
gc costs shows nothing local.

Cost is a list-price estimate for decision support, not an authoritative
charge; invocations with no pricing are flagged "unpriced" and excluded from
the cost total.

With --by-formula, model usage is grouped by the formula the acting bead's run
was compiled from instead of by run; usage with no formula appears as "-".
Compute wall-seconds are not attributed to a formula, so that table has no
WALL_S column.

```
gc costs [flags]
```

**Example:**

```
gc costs
gc costs --by-formula
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--by-formula` | bool |  | group model usage by the formula each fact is attributed to instead of by run |

## gc dashboard

Open the GC dashboard in your browser.

The dashboard SPA is embedded in the gc binary and served same-origin by the
supervisor; it is no longer a separate static server. This command resolves the
supervisor URL, opens it in your default browser, and prints it too (or tells
you how to start the supervisor). Use --no-open to print the URL without
launching a browser.

```
gc dashboard [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--api` | string |  | GC API server URL override (auto-discovered by default) |
| `--no-open` | bool |  | print the dashboard URL instead of opening a browser |

| Subcommand | Description |
|------------|-------------|
| [gc dashboard serve](#gc-dashboard-serve) | Print where the web dashboard is served |

## gc dashboard serve

Report the URL where the GC dashboard is served.

The dashboard SPA is embedded in the gc binary and served same-origin by the
supervisor; "gc dashboard serve" no longer starts a static server. It resolves
and prints the supervisor URL (or tells you how to start the supervisor).

```
gc dashboard serve [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--api` | string |  | GC API server URL override (auto-discovered by default) |
| `--no-open` | bool |  | print the dashboard URL instead of opening a browser |

## gc doctor

Run diagnostic health checks on the city workspace.

Checks city structure, config validity, binary dependencies (tmux, git,
bd, dolt), controller status, agent sessions, zombie/orphan sessions,
bead stores, Dolt server health, event log integrity, formula compiler
requirements (deprecated contract = "graph.v2" opt-ins, missing
[requires] formula_compiler = "&gt;=2.0.0" declarations, and requirements
the host's [daemon] formula_v2 setting cannot satisfy), v2 config
deprecations such as legacy [formulas].dir, and per-rig health. Use
--fix for the canonical remediation path, including any safe mechanical
legacy-to-current pack rewrites that are available on this branch.

--check runs only the checks you name, so a caller after one verdict does
not pay for the whole sweep. It is repeatable and also accepts a comma
list, results keep their normal run order rather than the order you asked
for, and the exit code reflects the selected checks alone. A name that no
registered check matches fails the run: an empty result set would read as
a clean bill of health to a caller filtering by name. Which names exist
depends on the workspace, because doctor registers checks conditionally —
run without --check to see them, or name a nonexistent check to have them
listed.

--check with --fix runs only the fixes you name, so a check whose fix
depends on another check's fix running first (packv2-import-state needs
builtin-pack-imports) is refused until you name that check too. A refused
run applies no fix.

```
gc doctor [flags]
```

**Example:**

```
gc doctor
gc doctor --fix
gc doctor --verbose
gc doctor --json
gc doctor --check controller
gc doctor --check controller --check events-log
gc doctor --check controller,events-log --json
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--check` | stringArray |  | run only the named check(s); repeatable and comma-separated. A name matching no registered check fails the run rather than reporting an empty result |
| `--check-timeout` | duration | `1m0s` | per-check time budget; a check or its --fix remediation exceeding it is abandoned and reported as timed out (0 disables) |
| `--fix` | bool |  | attempt automatic repairs and safe mechanical migrations |
| `--json` | bool |  | emit structured JSON instead of human-readable output |
| `-v`, `--verbose` | bool |  | show extra diagnostic details |

## gc dolt-cleanup

gc dolt-cleanup is the Go-side implementation of the operational Dolt
cleanup tool. It resolves the Dolt server port via the AD-04 chain
(--port &gt; city dolt.port &gt; live managed dolt [runtime handle, then
process table] &gt; 3307); .beads/dolt-server.port is a bd compatibility
status file and is never consulted for endpoint selection (it is read
protect-only, to fence a recorded port, when live resolution is
unavailable). It drops stale test/agent
databases, calls DOLT_PURGE_DROPPED_DATABASES to reclaim disk, and
reaps orphaned dolt sql-server processes left over from leaked test
harnesses. Invalid explicit ports, invalid city port settings, and
live-resolution errors (ambiguous listeners, discovery failures) fail
closed before cleanup stages run; only a clean live-resolution miss can
reach the legacy default. Nothing proves the city's server listens on
the legacy default, so a run that reaches it opens no SQL connection,
drops and purges nothing, and records a legacy-fallback-port force
blocker (--force then exits nonzero). Start the city's managed dolt;
for an external server, pass --port or pin it with
"gc beads city use-external". The legacy default does not protect port
3307 from orphan-process reaping.

Dry-run by default. Pass --force to actually drop, purge, and kill.
Pass --max-orphan-dbs with --force to refuse all destructive cleanup
stages if the live apply-time stale database count exceeds the
scan-time threshold. The default 0 disables this guard; negative values
are rejected before any city lookup or cleanup stage runs.
Protection is conservative and checked first: active rig dolt servers (matched
by listening port), registered rig databases, and active test temp roots are
always protected, and any process whose state cannot be determined degrades to
protected. A dolt sql-server is reaped only when its scope is provably gone —
its working directory is an unlinked inode (the kernel "(deleted)" cwd marker),
or its --config path is on the test-config-path allowlist (/tmp/Test*,
os.TempDir()/Test*, known Gas City test prefixes, ~/.gotmp/Test*,
/var/tmp/gotmp/Test*, &#36;GOTMPDIR/Test*). A server
whose --config has merely vanished while its working directory is still live is
protected, not reaped, until an operator confirms; a lone missing-config
observation is not proof of scope deletion. See the PROTECTED section of the
report. Destructive drops are limited to known stale test database name
shapes and conservative SQL identifier characters; skipped stale matches
are reported in dropped.skipped. Rig dolt_database names used for purge
must use the same identifier shape: ASCII letters, digits, underscores,
and non-leading hyphens. Missing or silent rig metadata disables forced
drop/purge because the live database name cannot be proven safe.

JSON envelope schema is stable: gc.dolt.cleanup.v1. Automation that
uses --json must inspect summary.errors_total and errors, and must also
refuse to invoke --force when dry-run force_blockers is non-empty.
force_blockers reports conditions that would block forced cleanup without
incrementing errors_total. The rig-protection blocker is intentionally
global: missing or silent rig metadata prevents forced drop/purge because
the command cannot prove all registered rig databases are protected.
Cleanup stage errors are reported in the envelope even when the command
can still return successfully after emitting the report.

```
gc dolt-cleanup [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--force` | bool |  | actually drop, purge, and kill orphaned resources (default: dry-run) |
| `--json` | bool |  | emit JSON envelope (gc.dolt.cleanup.v1) |
| `--max-orphan-dbs` | int |  | with --force, refuse cleanup when live stale database count exceeds this limit |
| `--port` | string |  | override the resolved Dolt port |
| `--probe` | bool |  | TCP-probe the resolved port; fail if unreachable |

## gc event

Event operations

```
gc event
```

| Subcommand | Description |
|------------|-------------|
| [gc event emit](#gc-event-emit) | Emit an event to the city event log |

## gc event emit

Record a custom event to the city event log.

Recording is best-effort: once an event is accepted, a provider or payload
error is reported on stderr and the command still exits 0, so bead hooks never
fail on it. JSON summaries report whether submission to the configured provider
was attempted; the event bus does not acknowledge durable persistence.

Five requests are refused with exit 1 and nothing is recorded. In --json mode
the failure object carries the code.

- reserved_actor: --actor starts with "cache-", or the default actor is one
  of the controller cache's own actors (cache-local, cache-reconcile).
- bead_payload_refused: --payload on bead.created, bead.updated, bead.closed
  or bead.deleted. Their payload is the bead row; use --bead-payload &lt;id&gt; so
  gc reads it from the store.
- journal_derived_refused: op.changed or fact.recorded, which the
  controller derives from operation-journal rows; no command records one.
- session_list_derived_refused: session.created or session.closed, which
  the controller derives from session beads' bead events; no command
  records one.
- bead_payload_not_found: --bead-payload names a bead the store it resolves
  to does not hold (bead.deleted excepted: the event is recorded with its
  subject alone). Any other failure to read it is reported on stderr and the
  event is still recorded, without the payload.

--payload attaches arbitrary JSON to any other event type.

```
gc event emit <type> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--actor` | string |  | Actor name (default: &#36;GC_ALIAS, else &#36;GC_AGENT, else &#36;GC_SESSION_ID, else "human") |
| `--bead-payload` | string |  | Bead ID whose stored row becomes the payload (the only payload source for bead.created/updated/closed/deleted) |
| `--json` | bool |  | emit JSON summary |
| `--message` | string |  | Event message |
| `--payload` | string |  | JSON payload to attach to the event |
| `--subject` | string |  | Event subject (e.g. bead ID) |

## gc events

Show events from the GC API with optional filtering.

The API is the source of truth for both city-scoped and supervisor-scoped
events. In a city directory (or with --city), this command reflects the
city's /v0/city/&#123;cityName&#125;/events and /stream endpoints. Without a city in
scope, it reflects the supervisor's /v0/events and /stream endpoints.

List, watch, and follow output are always JSON Lines. Each line is one API
DTO or SSE envelope.

```
gc events [flags]
```

**Example:**

```
gc events
gc events --type bead.created --since 1h
gc events --watch --type convoy.closed --timeout 5m
gc events --follow
gc events --seq
gc events --follow --after-cursor city-a:12,city-b:9
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--after` | uint64 |  | Resume from this city event sequence number (city scope only) |
| `--after-cursor` | string |  | Resume from this supervisor event cursor (supervisor scope only) |
| `--api` | string |  | GC API server URL override (auto-discovered by default) |
| `--follow` | bool |  | Continuously stream events as they arrive |
| `--payload-match` | stringArray |  | Filter by payload field (key=value or key.subkey=value, repeatable) |
| `--seq` | bool |  | Print the current head cursor and exit |
| `--since` | string |  | Show events since duration ago (e.g. 1h, 30m) |
| `--timeout` | string | `30s` | Max wait duration for --watch (e.g. 30s, 5m) |
| `--type` | string |  | Filter by event type (e.g. bead.created) |
| `--watch` | bool |  | Block until matching events arrive (exits after first match or buffered replay) |

| Subcommand | Description |
|------------|-------------|
| [gc events reemit-execution](#gc-events-reemit-execution) | Project one graph execution run into event facts |
| [gc events rotate](#gc-events-rotate) | Force rotate the city event log |

## gc events reemit-execution

Project exactly one stopped local graph.v2 execution run into execution facts.

The default is a dry run. Pass --apply to append the projected snapshot to the
default city event log.

```
gc events reemit-execution --city <city> --run <run> [--apply] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--apply` | bool |  | append projected facts to the default file event log |
| `--run` | string |  | graph.v2 workflow root ID to project |

## gc events rotate

Force rotate the city event log through the running supervisor.

Output is one JSON line. Empty active logs are successful no-ops.

```
gc events rotate [flags]
```

**Example:**

```
gc events rotate
gc events rotate --wait
gc --city /path/to/city events rotate --api http://127.0.0.1:8080
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--api` | string |  | GC API server URL override (auto-discovered by default) |
| `--wait` | bool |  | Wait for archive compression to complete before returning |

## gc extmsg

Manage bindings between external conversations (telegram, discord, ...)
and gc sessions or configured agents.

A conversation bound to an agent name survives session restarts: inbound
messages resolve a live session for the agent at delivery time, cold-waking
one when none is live. "handoff" rebinds a conversation to another agent —
the front-desk pattern: a default-routed agent inspects the conversation
and hands it to the right specialist.

These commands require the city API server; they have no local fallback.

```
gc extmsg
```

| Subcommand | Description |
|------------|-------------|
| [gc extmsg bind](#gc-extmsg-bind) | Bind a conversation to a session or configured agent |
| [gc extmsg handoff](#gc-extmsg-handoff) | Rebind a conversation to another configured agent |
| [gc extmsg unbind](#gc-extmsg-unbind) | Remove active conversation bindings |

## gc extmsg bind

Bind an external conversation to a concrete session (--session) or to a
configured agent (--agent). Agent bindings survive session restarts:
delivery resolves a live session for the agent each time, cold-waking one
when none is live. Binding an actively-bound conversation conflicts; use
"gc extmsg handoff" to rebind.

```
gc extmsg bind [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--account-id` | string | `default` | Adapter account ID |
| `--agent` | string |  | Configured agent identity to bind (mutually exclusive with --session) |
| `--conversation-id` | string |  | Provider conversation ID (required) |
| `--json` | bool |  | Output the binding record as JSON |
| `--kind` | string | `dm` | Conversation kind: dm, room, or thread |
| `--parent-conversation-id` | string |  | Parent conversation ID for thread conversations |
| `--provider` | string |  | External messaging provider (required) |
| `--scope-id` | string |  | Conversation scope (default: the city name) |
| `--session` | string |  | Session ID to bind (mutually exclusive with --agent) |

## gc extmsg handoff

Rebind an external conversation to another configured agent, replacing
the active binding. Run from inside an agent session to hand a
conversation to the right specialist — the routing judgment lives in the
agent's prompt, this verb is pure transport.

```
gc extmsg handoff [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--account-id` | string | `default` | Adapter account ID |
| `--conversation-id` | string |  | Provider conversation ID (required) |
| `--json` | bool |  | Output the binding record as JSON |
| `--kind` | string | `dm` | Conversation kind: dm, room, or thread |
| `--parent-conversation-id` | string |  | Parent conversation ID for thread conversations |
| `--provider` | string |  | External messaging provider (required) |
| `--scope-id` | string |  | Conversation scope (default: the city name) |
| `--to` | string |  | Configured agent identity to hand the conversation to (required) |

## gc extmsg unbind

Remove active external-conversation bindings. Filter by conversation
(--provider/--conversation-id), by --agent, by --session, or a
combination. At least one filter is required.

```
gc extmsg unbind [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--account-id` | string | `default` | Adapter account ID |
| `--agent` | string |  | Unbind conversations bound to this configured agent |
| `--conversation-id` | string |  | Provider conversation ID (required) |
| `--json` | bool |  | Output the removed binding records as JSON |
| `--kind` | string | `dm` | Conversation kind: dm, room, or thread |
| `--parent-conversation-id` | string |  | Parent conversation ID for thread conversations |
| `--provider` | string |  | External messaging provider (required) |
| `--scope-id` | string |  | Conversation scope (default: the city name) |
| `--session` | string |  | Unbind conversations bound to this session ID |

## gc formula

Manage and inspect formulas.

A formula is a reusable TOML method for how multi-step work should be done
(a bead is the work itself). See docs/reference/specs/formula-spec-v2.md for
the file format, the formulas v2 contract, and the [requires]
formula_compiler opt-in.

```
gc formula
```

| Subcommand | Description |
|------------|-------------|
| [gc formula cook](#gc-formula-cook) | Instantiate a formula into the current bead store |
| [gc formula list](#gc-formula-list) | List available formulas |
| [gc formula show](#gc-formula-show) | Show a compiled formula recipe |
| [gc formula version-check](#gc-formula-version-check) | Check if a bead's formula matches the current on-disk version |

## gc formula cook

Compile and instantiate a formula as real beads in the current store.

This is a low-level workflow construction tool. It creates the formula root
and all compiled step beads without routing any work.

With --attach=&lt;bead-id&gt;, the given bead gains a blocking dependency on the
sub-DAG root, so it won't close until the sub-DAG completes. This is a
"blocks" dependency only, not a parent-child relationship — the sub-DAG
root does not become a child of the attached bead (gc bd list --parent
will not find it), and convoy auto-close, which watches parent-child
children and "tracks" members rather than blocks dependents, is not
triggered by the sub-DAG completing. This is the core primitive for
late-bound DAG expansion — any agent, script, or workflow step can call it
to expand a bead into a sub-workflow at runtime.

With --attach on a v2 formula — one declaring
[requires] formula_compiler = "&gt;=2.0.0" — the invocation runs under a
per-source workflow lock and is idempotent: a repeat cook for the same
source bead reuses the live workflow instead of duplicating it, and a
conflicting live workflow from the same source is an error. A repeat
cook still writes its --meta pairs to the workflow root it reuses, under
the same lock, so the pairs of the last cook to take the lock are the
ones that stay.

On a city that serves the graph class from its own [storage] binding, most
of --attach is NOT SUPPORTED YET, in city and rig scope alike, and refuses
rather than serving. A graft is graph class whatever the formula's version —
every bead it creates carries gc.root_bead_id — so the sub-DAG belongs in
the binding while the blocking dependency belongs beside the attach bead,
and a split city cannot have both:

  * attach bead in the city's WORK ledger — refused. Writing the sub-DAG
    beside it strands graph-class beads in the work store, which gc storage
    status reports and exits non-zero on; writing it into the binding leaves
    the work store holding a blocks row naming an id it cannot resolve,
    which never clears. Representing that block across the store boundary
    needs a cross-class membership edge: ga-2orlf.
  * attach bead in the BINDING, v2 (graph.v2) formula — refused. It
    normalizes its target into a synthetic input convoy, which is a work
    bead that can live in neither store; its membership edge to the target
    would be cross-class. Same remedy: ga-2orlf.
  * attach bead in the BINDING, v1 formula — served. The sub-DAG and its
    blocking dependency are both written to the binding.
  * attach bead in a RIG's own store (RIG scope: --rig, GC_RIG, or a cwd
    inside a rig) — refused for a work bead, for the city work ledger's
    reason: every graph bead of every rig lives in the binding, so a rig's
    own store holds only work. Launch the formula against the bead with
    gc sling &lt;target&gt; &lt;bead&gt; --on &lt;formula&gt; instead. The one graft served
    there is a v1 formula onto a graph bead of a tree created before the
    rig's graph beads moved to the binding, which extends that tree where
    it lives; a v2 formula is refused, because it starts a new workflow
    root in the binding and its attach edge would cross stores.

Single-store cities are unaffected: --attach behaves exactly as it always
has, in every scope. If an earlier cook already stranded beads in a split
city's work store, copy them into the binding with
gc storage recover-stranded --from-work --fleet-stopped.

```
gc formula cook <formula-name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--attach` | string |  | attach sub-DAG to existing bead (bead gains blocking dep on sub-DAG root) |
| `--json` | bool |  | output JSONL summary |
| `--meta` | stringArray |  | set root bead metadata after cook (key=value, repeatable) |
| `-t`, `--title` | string |  | override root bead title |
| `--var` | stringArray |  | variable substitution for formula (key=value, repeatable) |

## gc formula list

List all formulas available in the city's formula search paths.

Formulas are discovered from the well-known formulas/ directories of
city and rig pack layers, the city's own formulas/ directory, and the
rig-local formulas_dir directory. Later layers win for same-named
formulas.

With --rig, only that rig's scope is listed: the city layers beneath the
rig's own, the same search paths "gc formula show --rig" compiles against
and the supervisor's formulas route serves for scope_kind=rig. Without
--rig, every city and rig layer is listed.

Examples:
  gc formula list
  gc formula list --rig mo --json

```
gc formula list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON |

## gc formula show

Compile and display a formula recipe.

By default, shows the recipe with &#123;&#123;variable&#125;&#125; placeholders intact.
Use --var to substitute variables and preview the resolved output.

When --rig is set (or cwd is inside a rig), rig-scoped formula_vars from
city.toml are shown as "(rig default=...)" alongside each applicable var.
An explicit --city pins city scope, which has no rig-scoped formula_vars.

Examples:
  gc formula show mol-feature
  gc formula show mol-feature --var title="Auth system" --var branch=main
  gc formula show mol-polecat-work --rig mo

```
gc formula show <formula-name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON |
| `--var` | stringArray |  | variable substitution for preview (key=value) |

## gc formula version-check

Compare the formula content hash stored on a molecule/workflow bead
against the current on-disk formula file. Exits 0 if they match, 1 if
they diverge.

The bead must have gc.formula_hash metadata (set during instantiation).
The formula is located via the bead's Ref field and the current formula
search paths.

Use this to detect whether a running session's formula has been updated
since it was spawned.

```
gc formula version-check <bead-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | output result as JSON |

## gc github

GitHub integration commands

```
gc github
```

| Subcommand | Description |
|------------|-------------|
| [gc github pr](#gc-github-pr) | GitHub pull-request monitor commands |

## gc github pr

GitHub pull-request monitor commands

```
gc github pr
```

| Subcommand | Description |
|------------|-------------|
| [gc github pr backfill](#gc-github-pr-backfill) | Query configured GitHub PR readiness monitors |

## gc github pr backfill

Query configured GitHub PR readiness monitors.

The command reads [[github.pr_monitor]] entries from the resolved city
configuration, queries open pull requests from GitHub, and reports PRs that
need repair: failed checks, merge conflicts, blocked mergeability, or branches
behind their base. By default clean and pending-only PRs are omitted; pass
--all to include every observed PR.

```
gc github pr backfill [monitor-name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--all` | bool |  | include clean and pending-only PRs |
| `--author` | stringArray |  | restrict to PRs by this GitHub author login (repeatable); fail-closed and unions with each monitor's configured authors |
| `--create-repair-beads` | bool |  | create deduped repair beads for actionable PRs |
| `--json` | bool |  | emit JSON |
| `--timeout` | duration | `45s` | GitHub query timeout |

## gc graph

Show the dependency graph for a set of beads or a convoy.

Resolves dependencies via the bead store and prints each bead with its
status and what blocks it. Convoys are expanded to their children
automatically. Readiness is computed within the displayed set.

By default prints a table. Use --tree for a Unicode tree view or
--mermaid for a Mermaid.js flowchart you can paste into Markdown.

```
gc graph <bead-ids|convoy-id...> [flags]
```

**Example:**

```
gc graph gc-42               # expand convoy children
gc graph gc-1 gc-2 gc-3     # arbitrary beads
gc graph gc-42 --tree        # dependency tree
gc graph gc-42 --mermaid     # Mermaid.js diagram
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | output JSONL summary |
| `--mermaid` | bool |  | output Mermaid.js flowchart |
| `--tree` | bool |  | output Unicode dependency tree |

## gc handoff

Convenience command for context handoff.

Self-handoff (default): sends mail to self. If the current session is
controller-restartable, requests a restart, pokes the controller for an
immediate reconcile tick, and returns without waiting for the controller to
act. For on-demand configured named sessions, sends mail and returns without
requesting restart: handoff intentionally leaves the user-attended session
running instead of restarting it out from under the user. The controller can
restart such a session via gc runtime request-restart; handoff deliberately
does not.

For controller-restartable sessions, equivalent to:

  gc mail send &#36;GC_ALIAS &lt;subject&gt; [message]
  gc runtime request-restart

The restart request is recorded on this session's row, bound to this
session's incarnation: it is recorded only while the session row, or the
live runtime under the session's name, still carries the GC_INSTANCE_TOKEN
this process runs under. A check before the mail refuses the restart, and
sends no mail, when this process has no GC_INSTANCE_TOKEN (an agent CLI that
scrubs *TOKEN* variables from the shells it spawns removes it), when the
session row and the live runtime name another incarnation, or when the
session store cannot compare-and-swap where the request needs it (below).
The write after the mail decides again: a row that moved after the check can
still refuse it there, with the mail already sent. Outside a worker site the
runtime's GC_RESTART_REQUESTED hint follows, then the controller poke.
gc handoff exits 0 once the request is recorded, even when the controller
could not be signaled: a warning says so, and the controller acts at its next
pass. It exits 1 with no restart requested and no runtime hint set when the
request cannot be recorded: no GC_INSTANCE_TOKEN, an unreachable session
store, a session whose row and live runtime name another incarnation, or a
session store that cannot compare-and-swap where the request needs it: a v2
city records the request only by compare-and-swap, and
[beads] conditional_writes = "require" refuses any write the store cannot
fence.

Auto handoff (--auto): sends mail to self and returns without requesting a
restart. This is for PreCompact hooks, where the provider is already managing
the context compaction lifecycle.

Remote handoff (--target): sends mail to a target session. If the target is
controller-restartable, kills it so the reconciler restarts it with the handoff
mail waiting. For on-demand configured named targets, sends mail and returns
without killing the session.

For controller-restartable targets, equivalent to:

  gc mail send &lt;target&gt; &lt;subject&gt; [message]
  gc session kill &lt;target&gt;

While the op journal records ops, a restartable self-handoff is recorded as a
restart&#123;fresh&#125; op and a notice op to self; a rerun with the same --key reports
the first run's outcome without sending the mail again. The key covers neither
the subject nor the message: a rerun under it sends no mail whatever they say,
and its --json result leaves the subject out. The key is the handoff's own: gc
runtime request-restart or gc session reset under the same --key records
another op. The restart stops this session, and so can stop the run before it
closes its restart op: a rerun with the same --key is then refused as in
progress until the op's deadline passes, and after that replays the first
run's success when its notice op succeeded and the session row shows that the
restart is still pending or has run, else reports the op's failure. The
notice op rides the restart op: when the restart op is not recorded
(ops.lifecycle off), no notice op is recorded either, even under ops.content =
"require". --auto and --target record no ops and refuse --key. A self handoff
of a session the controller does not restart records no ops and warns that
--key is not recorded.

Self-handoff requires session context (GC_ALIAS or GC_SESSION_ID, plus
GC_SESSION_NAME and city context env). Remote handoff accepts a session alias
or ID. Subject is required unless --auto is set.

```
gc handoff [subject] [message] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--auto` | bool |  | Send handoff mail without requesting restart (for PreCompact hooks) |
| `--force` | bool |  | destroy a target even when it has live background subagents |
| `--hook-format` | string |  | format hook output for a provider |
| `--json` | bool |  | emit JSON summary |
| `--key` | string |  | idempotency key: while the op journal records this command (its [ops] gate is auto or require), rerunning with the same key reports the first run's outcome instead of acting again, also from the restarted session if the first run closed its op before the restart stopped it; the key covers neither the subject nor the message, so a rerun under it sends no mail whatever they say; ignored when the gate is off (default: a new key each run) |
| `--target` | string |  | Remote session alias or ID to handoff (kills only controller-restartable sessions) |

## gc help

Help provides help for any command in the application.
Simply type gc help [path to command] for full details.

```
gc help [command]
```

## gc hook

Finds routed work using the agent's work_query config.

Without --inject: prints normalized ready-only output, exits 0 if work exists,
1 if the queue is empty, and 2 if the work query itself failed (for example bd
missing from PATH, a store bd could not read, or a store environment that could
not be built); the failure is named on stderr. A suspended city, rig or agent,
and an error before the work query is built (no agent named, a city or config
that cannot be loaded, an unknown agent), also exit 1.
With --inject: silent legacy Stop-hook compatibility; skips the work query and always exits 0.
With --claim: runs the standard startup claim protocol for one work item. A
failed work query is an error (nothing on stdout), never a drain result. A
pool session does not claim unassigned routed work whose managed worktree
(gc.work_dir with complete gc worktree ownership metadata) is a directory
other than its own: the controller starts a session inside that worktree for
it. A pool session running inside a managed worktree also leaves unassigned
routed work that names no managed worktree, unless it runs in the pool's own
directory for that work: the controller starts a session there for it. When
that leaves the session nothing to claim, each such bead is named on stderr
with where its session runs. Without --claim, that session's output leaves
the same work out. A claim whose write fails is settled by reading the bead
back, because a write whose answer was lost (a hosted gateway's 502
outcome_unknown, a timeout) may still have landed: a claim that landed is
handed out as claimed, and when the bead cannot be read back either, --claim
exits 1 without claiming other work or writing a drain result; the next run
adopts the bead if the claim did land.

With --claim --root &lt;root-bead-id&gt;: continue only that workflow, using the
canonical ready frontier with the root predicate applied before selection.
Pass root_bead_id from the prior claim result explicitly. With --json, this
returns schema_version "2": action "work" names an owned same-root step;
"wait" means the root is live with no eligible work; "complete" means the
root is terminal. Every result echoes root_bead_id. Wait reasons are
workflow_blocked, workflow_no_ready, or different_workflow_assignment when
this session already owns work in another workflow. Wait never acquires other
work or acknowledges a drain. A missing root or failed store read exits
nonzero. --root requires --claim and refuses --drain-ack and --worktree
(--worktree provisions a separate checkout per claimed bead). Without --root,
generic acquisition retains schema_version "1". After continuation completes
or is released, the caller may explicitly invoke generic acquisition.

A work query that gets no answer from the bead store (a connection error, a
timeout, a killed query, a locked database, or bd's circuit breaker failing
fast) exits 2 and prints GC_HOOK_STORE_UNAVAILABLE on stderr: the answer is
unknown, not empty. This applies with and without --claim. The answers that
count as "no answer" are shared with the storage gate's transient faults and
include a hosted bd serve answering 502, 503 or 504, "cannot reach bd serve",
a killed bd ("signal: killed"), "too many open files", network timeouts and
unreachable hosts (EHOSTUNREACH), and EMFILE/EAGAIN; each of these exits 2
with the token (stdout keeps any partial output). Any other
work-query failure exits 2 without --claim and 1 with --claim. Neither writes a
drain result. When another store the hook searches serves work, a store that
failed is named on stderr and the work is served; when no store has work, a
failed read of any of them is a failed query, not an empty queue, so a rig
store that cannot be read keeps every city-scoped agent that searches it from
draining until it answers again. Two kinds of rig are exceptions: a suspended
rig is not searched at all (gc ready does not read it either), and a rig whose
managed Dolt server is not running is named on stderr but does not hold the
answer up. A failed query is also recorded as a session.work_query_failed event,
one per store that failed, naming it.

Before the work query, a session keyed by &#36;GC_SESSION_ID is checked for a
pending drain (the drain fence), with and without --claim. A draining session
gets the drain result instead of work. If the session row cannot be read, the
fence depends on why. A store fault that may clear on its own (a timeout, a
locked database, a work store the storage gate could not read) fails open:
the hook proceeds, names the fault on stderr, and records a
session.drain_fence_unavailable event. A standing storage refusal (the city's
storage gate refuses to serve its relocated classes, for example a retained
work store holding infrastructure beads the binding cannot read) fails closed:
nothing is claimed or served, GC_HOOK_STORE_UNAVAILABLE is printed on stderr
with the refusal, the hook exits 2, and the event says the fence failed
closed.

A bead whose gc.exclude_claimants metadata names this session is never
claimed, adopted or pre-assigned by it, even when the bead is routed to its
pool. The value is a comma-separated list of fully qualified identities,
matched exactly against &#36;GC_ALIAS, &#36;GC_AGENT and the session's own
identities, so an eligible session in the same pool claims the bead instead.
--claim enforces this on every claim tier and again on the store's canonical
readback, so a custom work_query cannot bypass it. The default work query
also drops excluded beads before it picks one to serve, so an excluded bead
at the head of the queue never hides the work behind it. An exclusion does
not take back a claim the session already started: with --drain-ack it is
still the started claim the session must finish.

A bead whose blocking dependency (blocks, waits-for or conditional-blocks)
closed with gc.work_outcome=blocked is not ready to gc, unless that
dependency is a formula step whose gc.outcome is pass. bd's ready does not
know the key, so where bd serves the work query (the default query on a city
that relocates no class reads bd ready), --claim checks each candidate just
before claiming it, as gc's own ready read does. On a store bd serves from
its own Dolt engine the default query's rows carry their dependencies, so a
candidate costs one read of its blockers when it has a blocking one;
elsewhere, and for a custom work_query, its dependencies are read first.
Once a candidate is passed over, the rest of the store's rows are checked
together, so a claim makes at most two reads of each kind per store, and a
read that fails is retried as the work query is. A candidate whose check
cannot be read is not claimed, and only it; when nothing is then claimed,
--claim exits as a failed work query (2 with GC_HOOK_STORE_UNAVAILABLE when
the store did not answer, else 1) and writes no drain result. Work the
session already holds in progress is resumed without the check.

The default query cuts each tier to a window before the check runs, so
withheld beads can fill a window and hide the work behind it. A store whose
read claimed nothing because of them is read again past them, with every
window grown by the withheld beads and one page, up to three times; then
--claim drains no_work and says why. A read past them that found nothing is
not repeated for one patrol interval while the store's answer is unchanged.
A custom work_query is not read again. The check applies to gc hook claims
and to gc's dispatch; explicit sling and raw bd claims are operator-directed
and not checked.

The agent is determined from &#36;GC_AGENT or a positional argument.

```
gc hook [agent] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--claim` | bool |  | atomically claim one routed work item for the current session |
| `--drain-ack` | bool |  | with --claim, acknowledge runtime drain when no work is available |
| `--inject` | bool |  | silent legacy Stop-hook compatibility; skip work query and exit 0 |
| `--json` | bool |  | emit a JSON protocol result (always with --claim; on the discovery door only for a drain refusal) |
| `--root` | string |  | with --claim, continue only this workflow root; emit v2 work/wait/complete results |
| `--worktree` | bool |  | with --claim, create or verify a gc-owned git worktree for the claimed work (Git LFS content is not smudged) |

| Subcommand | Description |
|------------|-------------|
| [gc hook current](#gc-hook-current) | Print the work bead this session most recently claimed |
| [gc hook run](#gc-hook-run) | Run a managed hook command with a hard timeout |

## gc hook current

Prints the work bead this session most recently claimed with gc hook --claim.

The claim protocol stamps the claimed bead id onto the calling session's own
bead, because the environment cannot name it: &#36;GC_BEAD_ID exists only in the
controller's dispatch condition environment, never in a session shell, and no
session shell carries the id of the bead that triggered its spawn. A
demand-spawned session sees only &#36;GC_SPAWN_ORIGIN=demand, a presence marker
that names no bead; the pool is pull. A formula step that must close the bead
it is running reads the stamp back here:

```
BEAD_ID="${GC_BEAD_ID:-$(gc hook current --id-only)}"
```

The calling session is taken from &#36;GC_SESSION_ID. Exits 1 when there is no
session identity and when the session has claimed nothing, so a caller that
cannot name its bead fails loudly instead of skipping its own work.

```
gc hook current [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--id-only` | bool |  | print only the bead id, with no surrounding context |

## gc hook run

Runs a managed gc hook command in a child process with a hard timeout.

This protects provider hook callbacks from wedged data-plane commands. The
child process is the current gc executable, and &lt;gc args...&gt; are passed to it
verbatim.

```
gc hook run -- <gc args...> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--timeout` | duration | `15s` | hard timeout for the managed hook command |
| `--timeout-exit-code` | int | `124` | exit code to return when the managed hook command times out |

## gc import

Manage pack imports

```
gc import
```

| Subcommand | Description |
|------------|-------------|
| [gc import add](#gc-import-add) | Add a pack import |
| [gc import check](#gc-import-check) | Validate installed pack import state |
| [gc import credential](#gc-import-credential) | Manage pack-source git credentials |
| [gc import install](#gc-import-install) | Install imports from pack.toml and packs.lock |
| [gc import list](#gc-import-list) | List imported packs |
| [gc import prune](#gc-import-prune) | Remove unreferenced clones from the global pack cache |
| [gc import remove](#gc-import-remove) | Remove a pack import |
| [gc import status](#gc-import-status) | Report declared imports and packs.lock pins |
| [gc import upgrade](#gc-import-upgrade) | Upgrade imported packs within their constraints |
| [gc import why](#gc-import-why) | Explain why an import is present |

## gc import add

Add a pack import.

The source argument is resolved once and written as a durable [imports.&lt;name&gt;]
entry using source plus optional version. Supported sources are:

- local paths outside git worktrees: stored as plain paths, with no lock entry
- local paths inside git worktrees at HEAD: promoted to a file:// repo source
  with the pack subpath and locked to the current commit
- remote git repositories: cloned and locked; --version accepts a semver
  constraint or sha:&lt;commit&gt;. Without --version, a source the city already
  imports or locks keeps the constraint the city holds for it, so its
  packs.lock entry does not move (a local path inside a git worktree is
  still locked to its current commit)
- packs published in a configured pack registry: a semver --version (or no
  --version) resolves against the registry's release entries, not git tags;
  the constraint is kept, the lock records the release version and commit,
  and the fetched content must match the release's content hash
- remote GitHub repository subpaths: use dereferenceable tree URLs such as
  https://github.com/org/repo/tree/main/packs/foo

Registry catalog handles are lookup shortcuts in this wave, not durable
[imports.*] field values. After lookup, authored TOML stores the resolved
source and optional version.

The [imports.&lt;name&gt;] table key is the local binding name. Imported package
names are display/advisory metadata and never become registry identity.

```
gc import add <source> [flags]
```

**Example:**

```
gc import add ./packs/review
gc import add https://github.com/org/repo/tree/main/packs/review --version '^1.2.0'

# For uncommitted packs inside a git worktree, edit TOML directly:
# [imports.review]
# source = "/Users/you/shared-packs/packs/review"
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--name` | string |  | Local binding name override |
| `--version` | string |  | Version constraint for git-backed imports |

## gc import check

Validate installed pack import state

```
gc import check
```

## gc import credential

Manage pack-source git credentials

```
gc import credential
```

| Subcommand | Description |
|------------|-------------|
| [gc import credential add](#gc-import-credential-add) | Register a pack-source credential |
| [gc import credential list](#gc-import-credential-list) | List registered pack-source credentials |
| [gc import credential remove](#gc-import-credential-remove) | Remove a registered pack-source credential |

## gc import credential add

Register a pack-source credential

```
gc import credential add <match> (--helper CMD | --token-file PATH | --token-env NAME | --ssh-key-file PATH) [--username NAME] [--global] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--global` | bool |  | Write &#36;GC_HOME/credentials.toml instead of the city file |
| `--helper` | string |  | Command whose stdout is the token (executed per fetch) |
| `--ssh-key-file` | string |  | Path to an SSH private key for git@/ssh:// sources |
| `--token-env` | string |  | Name of an environment variable holding the token |
| `--token-file` | string |  | Path to a file containing the token |
| `--username` | string |  | Username sent to the remote (default x-access-token) |

## gc import credential list

List registered pack-source credentials

```
gc import credential list
```

## gc import credential remove

Remove a registered pack-source credential

```
gc import credential remove <match> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--global` | bool |  | Remove from &#36;GC_HOME/credentials.toml instead of the city file |

## gc import install

Install imports from pack.toml and packs.lock

```
gc import install
```

## gc import list

List imported packs

```
gc import list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--tree` | bool |  | Show the import dependency tree |

## gc import prune

Remove unreferenced clones from the machine-wide pack cache.

The pack cache (~/.gc/cache/repos) is shared by every city on the machine and
is keyed by (source, commit), so commit churn accumulates stale clones over
time. A clone is "referenced" when some city's packs.lock still pins it; prune
keeps every referenced clone and removes only the rest.

By default prune considers every city in the supervisor registry plus the city
resolved from the current directory; pass --all-cities to reference the full
registry set and ignore the current directory. Prune is a dry run unless
--apply is given. The --keep-days guard never removes an unreferenced clone
whose directory was modified more recently than N days ago, protecting
in-flight installs from a race.

```
gc import prune [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--all-cities` | bool |  | Reference every city in the supervisor registry, ignoring the current directory |
| `--apply` | bool |  | Delete unreferenced clones (default: dry run) |
| `--keep-days` | int | `7` | Never prune unreferenced clones modified within this many days |

## gc import remove

Remove a pack import

```
gc import remove <name>
```

## gc import status

Report declared imports and packs.lock pins.

Covers every import scope (root pack [imports.*], [defaults.rig.imports.*],
and rig-scoped [rigs.imports.*]) plus the full packs.lock closure and the
lockfile content hash. With --json the output is a stable machine-readable
document for drift checkers.

```
gc import status [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON result |

## gc import upgrade

Upgrade imported packs within their constraints

```
gc import upgrade [name]
```

## gc import why

Explain why an import is present

```
gc import why <name-or-source>
```

## gc init

Create a new Gas City workspace in the given directory. With no path, the
current directory is used only when stdin is an interactive terminal;
otherwise pass an explicit path ("." for the current directory).

Runs an interactive wizard to choose a config template and coding agent
provider. Creates the .gc/ runtime directory plus pack.toml, city.toml,
the standard top-level directories, and .template.md prompt templates, and
pins the builtin pack imports (resolved from the user-global pack cache).
Use --template with --default-provider and an explicit path to create a city
non-interactively, or --file to initialize from an existing TOML config file.

Pass --preserve-existing to keep any pre-authored pack.toml, city.toml, or
agent prompt files in the target directory (useful when bootstrapping a
committed workspace — e.g. from a bootstrap.sh shipped in the repo).

```
gc init [path] [flags]
```

**Example:**

```
gc init
gc init ~/my-city
gc init --default-provider codex ~/my-city
gc init --template gastown --default-provider codex ~/my-city
gc init --providers claude,codex --default-provider codex ~/my-city
gc init --default-provider codex --bootstrap-profile k8s-cell /city
gc init --name my-city
gc init --from ~/elan --name elan /city
gc init --file ./my-city.toml ~/bright-lights
gc init --file city.toml --preserve-existing .
gc init --template gascity --default-provider claude \
  --dolt-host db.example.com --dolt-port 4406 \
  --dolt-database bd_prj_x --dolt-project-id prj_x --no-start /city
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--adopt-store` | bool |  | initialize even though the directory already holds a .gc/store binding (a previous city's infrastructure state); without it gc init refuses |
| `--allow-supervisor-mismatch` | bool |  | register the city even when the running supervisor is a different gc installation than this binary |
| `--beads-target` | string |  | beads target selector: local or external (or GC_BEADS_TARGET); give with --beads-transport. Default local. external requires --dolt-host, --dolt-port and --dolt-database (or GC_DOLT_HOST/GC_DOLT_PORT/GC_DOLT_DATABASE); bd resolves the project_id itself, so --dolt-project-id is not needed with a selector |
| `--beads-transport` | string |  | beads transport selector: direct or proxied (or GC_BEADS_TRANSPORT); give with --beads-target. Default proxied: bd owns the Dolt process, any bd read restarts it, and gc stop stops it. direct is the escape hatch and is also bd-owned (bd init --server), not the legacy gc-managed server. Every init that uses bd requires bd &gt;= 1.4.0 and &lt; 1.6.0, selector or not, including the legacy --dolt-host alias |
| `--bootstrap-profile` | string |  | bootstrap profile to apply for hosted/container defaults |
| `--default-provider` | string |  | default readiness-aware provider to select from --providers |
| `--dolt-database` | string |  | hosted beads project database, e.g. bd_prj_… (or GC_DOLT_DATABASE); required with --dolt-host |
| `--dolt-host` | string |  | external/hosted Dolt host for the city beads ledger (or GC_DOLT_HOST); pins the city to an external endpoint instead of bootstrapping a managed-local Dolt |
| `--dolt-port` | string |  | external/hosted Dolt port (or GC_DOLT_PORT); required with --dolt-host |
| `--dolt-project-id` | string |  | authoritative beads project_id for the identity handshake (or GC_BEADS_PROJECT_ID); derived from a bd_&lt;id&gt; --dolt-database when omitted |
| `--dolt-user` | string |  | external/hosted Dolt user (or GC_DOLT_USER); optional |
| `--file` | string |  | path to a TOML file to use as city.toml |
| `--from` | string |  | path to an example city directory to copy |
| `--json` | bool |  | emit JSON summary |
| `--name` | string |  | workspace name (default: target directory basename) |
| `--no-start` | bool |  | initialize files and imports without registering or starting the city |
| `--prefix` | string |  | bead ID prefix for the new city (default: derived from the city name) |
| `--preserve-existing` | bool |  | keep any pre-authored pack.toml, city.toml, or agent prompt files instead of overwriting them |
| `--providers` | stringArray |  | readiness-aware providers to write to city.toml (repeatable or comma-separated) |
| `--remote-stage` | string |  | with --from and --no-start: record this directory as a remote stage (a K8S pod or SSH host) of the controller city at this path; its infrastructure-class commands then refuse instead of creating a local binding |
| `--skip-provider-readiness` | bool |  | skip provider login/readiness checks during init and continue startup |
| `--storage` | string |  | storage layout for the new city: split (the default: infrastructure classes in a local SQLite store under .gc/store; on a bd work store it needs a bd a split city's gc bd runs, bd &gt;= 1.3.2 or the pinned Enterprise build, else the city starts single-store with a notice; a remote session runtime, or a city name that derives a reserved bead prefix, starts single-store too, and an explicit split is refused there) or single (every class on the work ledger) |
| `--template` | string |  | non-interactive template to write: minimal, gastown, gascity, custom, or empty |
| `--yes` | bool |  | bypass the cross-city supervisor cycle confirmation prompt (warning is still printed for the audit trail) |

## gc lint

Validate a pack before merge.

gc lint &lt;pack&gt; validates the pack.toml file, reports non-fatal loader
warnings, and parses prompt templates with the same missing-key behavior used
by runtime prompt rendering. Use gc lint . to recursively find every pack.toml
below the current directory.

```
gc lint <pack> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit structured JSON report |

## gc login

Log in to a hosted Gas City service and store a local API token.

By default this targets https://gascity.com; pass --at &lt;url&gt; to log in to
any server that implements the Gas City Service Protocol v0. It opens a browser
to sign in; use --device for headless shells, or --token to store an existing
token. The token is stored per service under ~/.gc/credentials.json.

```
gc login [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--at` | string |  | service base URL; defaults to GC_SERVICE_URL, the stored default, then https://gascity.com |
| `--device` | bool |  | use device-code login instead of browser callback login |
| `--label` | string |  | label for the minted token; defaults to &lt;user&gt;@&lt;host&gt; |
| `--no-browser` | bool |  | print the browser login URL instead of opening it |
| `--timeout` | duration | `15m0s` | maximum time to wait for interactive login |
| `--token` | string |  | existing API token to store; defaults to GC_SERVICE_TOKEN |

## gc logout

Log out of a hosted Gas City service: revoke the session server-side, then
remove the stored token. Because the session is the only long-lived credential,
this is the kill switch for a leaked ~/.gc/credentials.json — the local token is
always removed even if the server-side revoke fails or is not yet supported.

```
gc logout [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--all` | bool |  | log out of every stored service |
| `--at` | string |  | service base URL; defaults to GC_SERVICE_URL, the stored default, then https://gascity.com |

## gc mail

Send and receive messages between agents and humans.

Mail is implemented as beads with type="message". Messages have a
sender, recipient, subject, and body. Use "gc mail check --inject" in agent
hooks to deliver mail notifications into agent prompts.

```
gc mail
```

| Subcommand | Description |
|------------|-------------|
| [gc mail archive](#gc-mail-archive) | Archive one or more messages without reading them |
| [gc mail check](#gc-mail-check) | Check for unread mail (use --inject for hook output) |
| [gc mail count](#gc-mail-count) | Show total/unread message count |
| [gc mail delete](#gc-mail-delete) | Delete one or more messages (closes the beads) |
| [gc mail inbox](#gc-mail-inbox) | List unread messages (defaults to your inbox) |
| [gc mail mark-read](#gc-mail-mark-read) | Mark one or more messages as read |
| [gc mail mark-unread](#gc-mail-mark-unread) | Mark one or more messages as unread |
| [gc mail peek](#gc-mail-peek) | Show a message without marking it as read |
| [gc mail read](#gc-mail-read) | Read a message and mark it as read |
| [gc mail reply](#gc-mail-reply) | Reply to a message |
| [gc mail send](#gc-mail-send) | Send a message to a session alias or human |
| [gc mail thread](#gc-mail-thread) | List all messages in a thread |

## gc mail archive

Remove one or more message beads without displaying their contents.

Use this to dismiss messages without reading them. Each message is removed
and will no longer appear in mail check or inbox results. When multiple IDs
are passed, they are archived in input order.

For large advisory backlogs, use --to or --all-recipients with
--subject-prefix, --subject-contains, or --from to archive a bounded matching
slice without enumerating IDs by hand.

```
gc mail archive <id>... [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--all-recipients` | bool |  | archive matching messages across all recipients |
| `--dry-run` | bool |  | list matching messages without archiving them |
| `--empty-body` | bool |  | only archive matching messages whose body is empty |
| `--from` | string |  | archive matching unread messages from this exact sender |
| `--include-read` | bool |  | include read-but-open messages when selecting by filter |
| `--json` | bool |  | emit JSONL result |
| `--limit` | int | `100` | maximum matching messages to archive in this run |
| `--subject-contains` | string |  | archive matching unread messages whose subject contains this text |
| `--subject-prefix` | string |  | archive matching unread messages whose subject starts with this text |
| `--to` | string |  | archive matching unread messages addressed to this recipient |

## gc mail check

Check for unread mail addressed to a session alias or mailbox.

Without --inject: prints the count and exits 0 if mail exists, 1 if
empty. With --inject: outputs a &lt;system-reminder&gt; block suitable for
hook injection (always exits 0). The recipient defaults to &#36;GC_SESSION_ID,
&#36;GC_ALIAS, &#36;GC_AGENT, or "human".

```
gc mail check [session] [flags]
```

**Example:**

```
gc mail check
gc mail check --inject
gc mail check mayor
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--hook-format` | string |  | format hook output for a provider |
| `--inject` | bool |  | output &lt;system-reminder&gt; block for hook injection |

## gc mail count

Show total and unread message counts for a session alias or human.
The recipient defaults to &#36;GC_SESSION_ID, &#36;GC_ALIAS, &#36;GC_AGENT, or "human".

```
gc mail count [session] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON result |

## gc mail delete

Delete one or more messages by closing the beads. Same effect as archive
but with different user intent. When multiple IDs are passed, they are
deleted in a single batch round-trip.

```
gc mail delete <id>... [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc mail inbox

List all unread messages for a session alias or human.

Shows message ID, sender, subject, and body in a table. The recipient defaults
to &#36;GC_SESSION_ID, &#36;GC_ALIAS, &#36;GC_AGENT, or "human". Pass a session alias to view another inbox.

```
gc mail inbox [session] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON result |

## gc mail mark-read

Mark one or more messages as read without displaying them. They will no
longer appear in inbox results. When multiple IDs are passed (as separate
arguments, or as one whitespace-separated argument such as an unsplit "&#36;IDS"),
each is marked in input order; a failure on one is reported and the rest are
still marked.

```
gc mail mark-read <id>... [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc mail mark-unread

Mark one or more messages as unread, taking IDs like mark-read. They will appear again in inbox results.

```
gc mail mark-unread <id>... [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc mail peek

Display a message without marking it as read.

Same output as "gc mail read" but does not change the message's read status.
The message will continue to appear in inbox results.

```
gc mail peek <id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON result |

## gc mail read

Display a message and mark it as read.

Shows the full message details (ID, sender, recipient, subject, date, body).
The message stays in the store — use "gc mail archive" to remove it.

```
gc mail read <id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON result |

## gc mail reply

Reply to a message. The reply is addressed to the original sender.

Inherits the thread ID from the original message for conversation tracking.
Use --notify to request a recipient turn after replying. In a managed city,
it can request a wake for a non-running recipient.
Unread mail alone does not request a wake.
Use -s/--subject for the reply subject and -m/--message for the reply body.

```
gc mail reply <id> [-s subject] [-m body] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |
| `-m`, `--message` | string |  | reply body text |
| `--notify` | bool |  | request a recipient turn (including a managed wake if not running), even with earlier unread mail |
| `-s`, `--subject` | string |  | reply subject line |

## gc mail send

Send a message to a session alias or human.

Creates a message bead addressed to the recipient. The sender defaults
to &#36;GC_SESSION_ID, &#36;GC_ALIAS, &#36;GC_AGENT, or "human". Use --notify to request
a recipient turn after sending. In a managed city, it can request a wake for
a non-running recipient. Unread mail alone does not request a wake.
Use --from to override the sender identity.
Use --to as an alternative to the positional &lt;to&gt; argument.
Use -s/--subject for the summary line and -m/--message for the body text.
Use --all to broadcast to all live sessions (excluding sender and "human").

Use --dedup &lt;key&gt; for repeating notifications (patrol and cooldown orders
that re-detect the same condition every run): the send is suppressed while
a previous message with the same key is still live (un-archived) in the same
mailbox, and an alias and the session behind it count as one mailbox.
Suppression exits 0. Once the recipient archives the message the stream may
alert again; senders that want a longer re-alert cadence keep their own
last-sent state. Dedup needs a provider that can query its own message
history. The built-in provider can; one that cannot sends normally and says
so on stderr, because a duplicate notification beats a dropped one.

```
gc mail send [<to>] [<body>] [flags]
```

**Example:**

```
gc mail send mayor "Build is green"
gc mail send mayor -s "Build is green"
gc mail send myrig/reviewer -s "Need investigation" -m "Attach logs from the last failed run"
gc mail send --to mayor "Build is green"
gc mail send human "Review needed for PR #42"
gc mail send worker "Priority task" --notify
gc mail send --all "Status update: tests passing"
gc mail send worker -s "disk warning" --dedup "disk-warn:hq"
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--all` | bool |  | broadcast to all live sessions (excludes sender and human) |
| `--dedup` | string |  | suppress the send while a live message with this dedup key is in the same mailbox (provider permitting) |
| `--from` | string |  | sender identity (default: &#36;GC_SESSION_ID, &#36;GC_ALIAS, &#36;GC_AGENT, or "human") |
| `--json` | bool |  | emit JSONL result |
| `-m`, `--message` | string |  | message body text |
| `--notify` | bool |  | request a recipient turn (including a managed wake if not running), even with earlier unread mail |
| `-s`, `--subject` | string |  | message subject line |
| `--to` | string |  | recipient address (alternative to positional argument) |

## gc mail thread

Show all messages sharing a thread ID or message ID, ordered by time.

```
gc mail thread <id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON result |

## gc maintenance

Manage periodic Dolt store maintenance (see engdocs/contributors/dolt-maintenance.md).

The weekly loop runs inside the supervisor process when [maintenance.dolt] enabled=true
in city.toml. 'status' shows loop state and recent runs; 'dolt-gc' triggers a manual run.

The loop is observe-only for now: a run checks free disk space and records run history
and events, but takes no backup snapshot and runs no CALL DOLT_GC, so a completed run
does not mean the store was compacted.

```
gc maintenance
```

| Subcommand | Description |
|------------|-------------|
| [gc maintenance dolt-gc](#gc-maintenance-dolt-gc) | Trigger a Dolt store maintenance run |
| [gc maintenance status](#gc-maintenance-status) | Show Dolt store maintenance status |

## gc maintenance dolt-gc

Trigger a Dolt store maintenance run

```
gc maintenance dolt-gc [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit machine-readable JSON |
| `--wait` | bool |  | block until the run completes (exit 1 on failure) |

## gc maintenance status

Show Dolt store maintenance status

```
gc maintenance status [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit machine-readable JSON |

## gc mcp

Inspect the projected MCP catalog for a concrete target.

Projected MCP is target-specific. Use "gc mcp list --agent &lt;name&gt;" when
the agent has a single deterministic projection target from config, or
"gc mcp list --session &lt;id&gt;" for a live session target.

```
gc mcp
```

| Subcommand | Description |
|------------|-------------|
| [gc mcp list](#gc-mcp-list) | Show projected MCP servers |

## gc mcp list

Show the precedence-resolved MCP servers that Gas City would project into the
provider-native config for one agent or session target.

Servers from a shared layer (the city or rig pack, or an import) that the
target's provider cannot receive are listed separately under "Not projected",
with the reason: the agent starts without them.

```
gc mcp list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--agent` | string |  | show the projected MCP config for this agent |
| `--json` | bool |  | Output one JSONL result record |
| `--session` | string |  | show the projected MCP config for this session |

## gc metrics

Inspect or control Gas City command usage metrics

```
gc metrics
```

| Subcommand | Description |
|------------|-------------|
| [gc metrics example](#gc-metrics-example) | Print the fixed state-independent command-usage request example |
| [gc metrics off](#gc-metrics-off) | Disable command usage metrics and delete local queued data |
| [gc metrics on](#gc-metrics-on) | Read and accept the command-usage disclosure on a verified TTY |
| [gc metrics status](#gc-metrics-status) | Show redacted local command-usage metrics status |

## gc metrics example

Print the fixed state-independent command-usage request example

```
gc metrics example [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | write only the exact example JSON |

## gc metrics off

Disable command usage metrics and delete local queued data

```
gc metrics off
```

## gc metrics on

Read and accept the command-usage disclosure on a verified TTY

```
gc metrics on
```

## gc metrics status

Show redacted local command-usage metrics status

```
gc metrics status [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | write the redacted status as JSON |
| `--show-installation-id` | bool |  | print the stable linkable installation pseudonym with a warning |

## gc nudge

Inspect and deliver deferred nudges.

Deferred nudges are reminders that were queued because the target agent
was asleep or was not at a safe interactive boundary yet.

```
gc nudge
```

| Subcommand | Description |
|------------|-------------|
| [gc nudge drop](#gc-nudge-drop) | Dead-letter one or more pending or in-flight nudges |
| [gc nudge status](#gc-nudge-status) | Show queued and dead-letter nudges for a session |

## gc nudge drop

Dead-letter one or more pending or in-flight nudges by ID.

Each dropped nudge is terminalized through the same dead-letter path a
failed delivery attempt uses, so it lands in "gc nudge status" as dead
rather than disappearing silently. Find IDs with "gc nudge status".

Dropping an in-flight nudge dead-letters it even if it was already
injected into the session but not yet acked.

A conversation-lane message's op ID cancels the message as the operator:
one the lane has not taken is dropped, and one being delivered reports
cancel_requested, the lane's outcome saying whether the cancel won. A lane
ID that cannot be canceled fails on its own: the other IDs are still
dropped.

This only accepts explicit nudge IDs; it does not do bulk or age-based
selection.

```
gc nudge drop <id>... [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output as JSON |

## gc nudge status

Show queued and dead-letter nudges for a session.

Lists the legacy nudge queue's items and the session's conversation-lane
operations (messages and notices the controller's lane host delivers) in one
view: a lane operation's ID is its op ID, pending until the lane takes it, in
flight while it is delivered, and dead for an hour after it closes failed or
skipped. Dead operations are looked up among the session's 50 most recently
created closed lane messages: an older message is not listed as dead even
when it closed last.

When the session's lane operations cannot all be read (the op store does not
open or answer, or an op row does not decode), it names what it could not
read on stderr and exits 1: the text view still lists the rest, and --json
prints the failure record instead of a partial result.

Defaults to &#36;GC_ALIAS or &#36;GC_SESSION_ID when run inside a session.

```
gc nudge status [session] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output as JSON |

## gc order

Manage orders — scheduled or event-driven dispatch of formulas and scripts.

Orders live in flat orders/&lt;name&gt;.toml files. Each order pairs a trigger
condition (cooldown, cron, condition, event, or manual) with an action
(a formula or an exec script). The controller evaluates triggers on each
tick and dispatches work when a trigger opens.

```
gc order
```

| Subcommand | Description |
|------------|-------------|
| [gc order check](#gc-order-check) | Check which orders are due to run |
| [gc order history](#gc-order-history) | Show order execution history |
| [gc order list](#gc-order-list) | List available orders |
| [gc order run](#gc-order-run) | Execute an order manually |
| [gc order show](#gc-order-show) | Show details of an order |
| [gc order sweep-nudge-mail](#gc-order-sweep-nudge-mail) | Close stale delivered nudge beads and read mail beads |
| [gc order sweep-tracking](#gc-order-sweep-tracking) | Close stale and prune closed order-tracking beads |

## gc order check

Evaluate trigger conditions for all orders and show which are due.

Prints a table with each order's trigger, due status, and reason. Returns
exit code 0 if any order is due, 1 if none are due.

```
gc order check [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | JSON output |

## gc order history

Show execution history for orders.

Queries bead history for past order runs. Optionally filter by order
name. Use --rig to filter by rig.

The read is bounded by default: only the most recent runs are fetched.
Widen it with --limit (0 fetches every retained run) or bound it by time
with --since. On a city with a long order-run history an unbounded read
costs tens of seconds, so prefer keeping a bound when triaging.

```
gc order history [name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | output JSONL summary |
| `--limit` | int | `50` | maximum runs to show (0 = every retained run) |
| `--rig` | string |  | rig name to filter order history |
| `--since` | string |  | only show runs from within this duration ago (e.g. 1h, 24h) |

## gc order list

List all available orders with their trigger type, schedule, and target.

Scans orders/ directories for flat .toml files defining trigger conditions,
scheduling parameters, and target pools.

```
gc order list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON |

## gc order run

Execute an order manually, bypassing its trigger conditions.

Formula orders instantiate a wisp from the order's formula and route it
to the configured target (if any). Exec orders run their script directly
— no wisp is created, and --json is rejected because the exec body may
write arbitrary stdout. Useful for testing orders or triggering them
outside their normal schedule.
Use --rig to disambiguate same-name orders in different rigs.
Use --var key=value (repeatable) to pass args to the order: formula orders
receive them as formula vars, exec orders as environment variables. A param
declared required in [order.params] must be supplied or the run fails.
An order whose requires_backend does not name its scope's backend is
refused; --force runs it anyway.

```
gc order run <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--force` | bool |  | run an order even when its requires_backend rules out its scope's backend |
| `--json` | bool |  | JSON output (formula orders only; rejected for exec orders) |
| `--rig` | string |  | rig name to disambiguate same-name orders |
| `--var` | stringArray |  | order arg as key=value (repeatable): formula var / exec env |

## gc order show

Display detailed information about a named order.

Shows the order name, description, formula reference, trigger type,
scheduling parameters, check command, target, and source file.
Use --rig to disambiguate same-name orders in different rigs.

```
gc order show <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON |
| `--rig` | string |  | rig name to disambiguate same-name orders |

## gc order sweep-nudge-mail

Close stale delivered nudge beads and read mail beads.

Nudge beads that are past --nudge-ttl and not in the live nudge queue are
closed. Read mail beads past --mail-ttl are closed. Closing unread mail is
opt-in: when --unread-mail-ttl (or [mail] unread_retention_ttl) is set, unread
mail beads past it are also closed, so mail nobody ever reads stops showing as
open. Closing is not deleting: a swept bead stays in the store, addressable by
ID, until a purge reclaims it (the reaper order's closed-wisp purge on bd 1.3.1
or newer; the opt-in wisp GC mail arm also reclaims read mail). A budget cap of 50 closes
per invocation prevents runaway sweeps under load.

Use --dry-run to log what would be closed without making any changes.
The controller watchdog also runs this sweep automatically every 5 minutes.

```
gc order sweep-nudge-mail [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--dry-run` | bool |  | log what would be closed; make no changes |
| `--mail-ttl` | duration | `1h0m0s` | min age before a read mail bead is closed; 0 disables the mail-close phase (default: cfg.Mail.RetentionTTL when set, else 1h0m0s) |
| `--nudge-ttl` | duration | `10m0s` | min age before a delivered nudge bead is GC'd |
| `--quiet` | bool |  | suppress success output |
| `--unread-mail-ttl` | duration | `0s` | min age before an unread mail bead is closed; 0 disables (default: cfg.Mail.UnreadRetentionTTL when set, else disabled) |

## gc order sweep-tracking

Close stale open order-tracking beads and prune expired closed history.

This is intended for maintenance exec orders. It only closes tracking beads
older than --stale-after so a fresh in-flight order is not interrupted.
Closed order-tracking history is deleted after
[beads.policies.order_tracking].delete_after_close, defaulting to 7d, while
always retaining at least the latest 10 closed tracking beads per order.
Expired history is deleted a chunk at a time as it clears its checks, so a
run cut off part way keeps what it already deleted. Without --check-budget
the command runs to completion; controller startup and watchdog sweeps use
bounded cleanup to avoid spending an unbounded tick on stale work.

--check-budget bounds how long the retention checks run, for a run that has
to end inside a timeout; the packaged order-tracking-sweep order sets it.
Once the budget is spent the command stops checking, deletes what already
cleared, names on stderr each store it did not finish, and exits 0. Run as
an exec order, it also declares the run partial (GC_ORDER_OUTCOME_FILE), so
the run is recorded as order.skipped with outcome partial rather than as a
plain success. The rest of the backlog waits for the next run.

--max-delete caps how many closed tracking beads one run deletes; the run
then exits 0 and the next run continues with what is left. The cap counts
deletions only; it does not bound how long a run takes.

Use --include-wisps for operator recovery of abandoned order-run wisp
subtrees whose open descendants are also older than --stale-after. Pass one
or more scoped order names when --include-wisps is set; wisp recovery is
order-scoped to avoid scanning unrelated beads.

When the number of eligible closed-bead deletions exceeds
GC_BULK_DELETE_CONFIRM_THRESHOLD (default 20), --confirm is required to
proceed. This guard prevents accidental mass-deletes without an explicit
operator acknowledgement.

```
gc order sweep-tracking [order ...] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--check-budget` | duration | `0s` | stop the retention checks after this long and report the run as partial (0 = no limit) |
| `--confirm` | bool |  | confirm bulk deletion when eligible count &gt; GC_BULK_DELETE_CONFIRM_THRESHOLD (default 20) |
| `--dry-run` | bool |  | report stale order-tracking and order wisp beads without closing them |
| `--include-wisps` | bool |  | also close stale order-run wisp subtrees with open descendants |
| `--max-delete` | int |  | delete at most this many closed order-tracking beads in this run (0 = no limit) |
| `--quiet` | bool |  | suppress success output |
| `--stale-after` | duration | `10m0s` | minimum age for an open tracking bead to be closed |

## gc pack

Manage remote pack sources that provide agent configurations.

Packs are git repositories containing pack.toml files that
define agent configurations for rigs. They are cached locally and
can be pinned to specific git refs.

```
gc pack
```

| Subcommand | Description |
|------------|-------------|
| [gc pack fetch](#gc-pack-fetch) | Clone missing and update existing remote packs |
| [gc pack list](#gc-pack-list) | Show remote pack sources and cache status |
| [gc pack registry](#gc-pack-registry) | Manage pack registries |
| [gc pack release](#gc-pack-release) | Author pack registry release metadata |

## gc pack fetch

Clone missing and update existing remote pack caches.

Fetches all configured pack sources from their git repositories,
updates the local cache, and writes a lockfile with commit hashes
for reproducibility. Automatically called during "gc start".

```
gc pack fetch
```

## gc pack list

Show configured pack sources with their cache status.

Displays each pack's name, source URL, git ref, cache status,
and locked commit hash (if available).

```
gc pack list
```

## gc pack registry

Manage configured Gas City pack registries, inspect cached catalog entries,
authenticate to the hosted Registry, and publish packs.

Native Registry login stores a per-registry API token. When no explicit,
environment, stored native, development, or GitHub Actions credential applies,
the canonical hosted Registry uses the existing Gasworks login through
"gasworks credential-provider". Set GC_CREDENTIAL_PROVIDER to a JSON argv array
to configure that command without invoking a shell. Gasworks credentials are
never persisted by gc and are never sent to custom Registry origins.

```
gc pack registry
```

| Subcommand | Description |
|------------|-------------|
| [gc pack registry add](#gc-pack-registry-add) | Add a pack registry |
| [gc pack registry list](#gc-pack-registry-list) | List configured pack registries |
| [gc pack registry login](#gc-pack-registry-login) | Log in to Gas City Registry |
| [gc pack registry publish](#gc-pack-registry-publish) | Submit a pack publish request |
| [gc pack registry refresh](#gc-pack-registry-refresh) | Refresh cached pack registry catalogs |
| [gc pack registry remove](#gc-pack-registry-remove) | Remove a pack registry |
| [gc pack registry requests](#gc-pack-registry-requests) | Show your Registry publish request status |
| [gc pack registry search](#gc-pack-registry-search) | Search cached pack registry catalogs |
| [gc pack registry show](#gc-pack-registry-show) | Show one pack registry entry |
| [gc pack registry whoami](#gc-pack-registry-whoami) | Show the authenticated registry account |

## gc pack registry add

Add a pack registry

```
gc pack registry add <registry-name> <source> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |
| `--no-validate` | bool |  | record the registry without fetching its catalog now |

## gc pack registry list

List configured pack registries

```
gc pack registry list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc pack registry login

Log in to Gas City Registry and store a local API token.

By default this opens a browser for GitHub or Google Workspace sign-in. Use
--device for headless shells, or --token to store an existing registry token.

```
gc pack registry login [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--device` | bool |  | use device-code login instead of browser callback login |
| `--label` | string | `GC CLI login` | label for the registry API token |
| `--no-browser` | bool |  | print the browser login URL instead of opening it |
| `--registry-url` | string |  | registry app base URL; defaults to GC_REGISTRY_URL, the stored login default, then https://registry.gascity.com |
| `--timeout` | duration | `15m0s` | maximum time to wait for interactive login |
| `--token` | string |  | registry API token; defaults to GC_REGISTRY_TOKEN |

## gc pack registry publish

Submit a pack publish request to Gas City Registry.

The command requires a clean Git checkout whose current HEAD matches its
configured upstream branch, then submits the GitHub repository, commit, pack
path, pack name, and version to the registry API.

Registry pack names are scoped as &lt;github-owner&gt;/&lt;pack&gt;, where &lt;github-owner&gt;
is the lowercased GitHub owner of the source repository. [pack].name must
already carry that scoped name: the registry compares it byte-for-byte with the
requested name, and reserves unscoped names for packs it already holds a claim
for. --allow-unscoped-name submits such a legacy unscoped name anyway.

--dev-auth (localhost only) replaces all other credentials. Otherwise,
authentication precedence is --token, GC_REGISTRY_TOKEN, a complete session
cookie and CSRF-token pair from flags or the environment, a stored native
Registry token, GitHub Actions OIDC, then the existing Gasworks login for the
canonical hosted Registry. Run "gasworks login" once before using the provider,
or use "gc pack registry login" to create a separate native Registry token.

```
gc pack registry publish <path-to-pack-root> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--allow-unscoped-name` | bool |  | submit an unscoped (bare) pack name; the registry accepts these only for names it already holds a claim for |
| `--csrf-token` | string |  | registry CSRF token; defaults to GC_REGISTRY_CSRF_TOKEN |
| `--description` | string |  | release description; defaults to [pack].description |
| `--dev-auth` | bool |  | create a local dev-auth session before submitting; localhost only |
| `--dev-auth-handle` | string | `local-cli` | dev-auth handle when --dev-auth is used |
| `--dry-run` | bool |  | print the publish request without submitting |
| `--name` | string |  | registry pack name; must equal [pack].name (the registry rejects a mismatch) |
| `--ref` | string |  | release ref label; defaults to the upstream branch name |
| `--registry-url` | string |  | registry app base URL; defaults to GC_REGISTRY_URL, the stored login default, then https://registry.gascity.com |
| `--session-cookie` | string |  | registry_session cookie value or Cookie header; defaults to GC_REGISTRY_SESSION |
| `--token` | string |  | registry API token; defaults to GC_REGISTRY_TOKEN |
| `--validate` | bool | `true` | ask the registry to validate the request immediately; a rejected validation exits non-zero |
| `--version` | string |  | release version; defaults to [pack].version |

## gc pack registry refresh

Refresh cached pack registry catalogs

```
gc pack registry refresh [registry-name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc pack registry remove

Remove a pack registry

```
gc pack registry remove <registry-name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |

## gc pack registry requests

Show recent publish requests you submitted to Registry, or one request with its feedback comments.

This command is read-only. Use a personal Registry token; run "gc pack registry login" if you have not logged in yet.

```
gc pack registry requests [request-id] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit one JSON response object |
| `--registry-url` | string |  | registry app base URL; defaults to GC_REGISTRY_URL, the stored login default, then https://registry.gascity.com |
| `--token` | string |  | personal registry API token; defaults to GC_REGISTRY_TOKEN or stored login |

## gc pack registry search

Search cached pack registry catalogs

```
gc pack registry search [query] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--all` | bool |  | show all results |
| `--json` | bool |  | emit JSONL result |
| `--limit` | int | `50` | maximum number of results |
| `--refresh` | bool |  | refresh catalogs before searching |
| `--registry` | string |  | search only one registry |

## gc pack registry show

Show one pack registry entry

```
gc pack registry show <pack-name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |
| `--refresh` | bool |  | refresh catalogs before showing |

## gc pack registry whoami

Show the Registry account for the active credential.

Explicit, environment, and stored native Registry tokens take precedence. For
the canonical hosted Registry, gc otherwise uses the existing Gasworks login
through the configured credential provider without storing its credential.

```
gc pack registry whoami [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--registry-url` | string |  | registry app base URL; defaults to GC_REGISTRY_URL, the stored login default, then https://registry.gascity.com |
| `--token` | string |  | registry API token; defaults to GC_REGISTRY_TOKEN or stored login |

## gc pack release

Author pack registry release metadata, including canonical pack content hashes.

```
gc pack release
```

| Subcommand | Description |
|------------|-------------|
| [gc pack release hash](#gc-pack-release-hash) | Compute a pack release content hash |
| [gc pack release stamp](#gc-pack-release-stamp) | Stamp a registry release entry with a computed content hash |
| [gc pack release validate](#gc-pack-release-validate) | Validate registry release content hashes |
| [gc pack release verify](#gc-pack-release-verify) | Verify a pack release content hash |

## gc pack release hash

Compute a pack release content hash

```
gc pack release hash <source> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--commit` | string |  | git commit or ref to hash |
| `--path` | string |  | pack path inside the source repository |

## gc pack release stamp

Stamp a registry release entry with a computed content hash

```
gc pack release stamp <registry.toml> <pack-name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--commit` | string |  | git commit or ref to hash and record |
| `--description` | string |  | release description |
| `--pack-description` | string |  | pack description; required when creating a new [[pack]] |
| `--path` | string |  | pack path inside the source repository |
| `--ref` | string |  | release ref to record |
| `--replace` | bool |  | replace an existing release with the same version |
| `--source` | string |  | pack source; required when creating a new [[pack]] |
| `--version` | string |  | release version to stamp |

## gc pack release validate

Validate registry release content hashes

```
gc pack release validate <registry.toml> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--include-withdrawn` | bool |  | also validate withdrawn releases |
| `--pack` | string |  | validate only one registry pack |

## gc pack release verify

Verify a pack release content hash

```
gc pack release verify <source> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--commit` | string |  | git commit or ref to verify |
| `--hash` | string |  | expected sha256:&lt;64hex&gt; content hash |
| `--path` | string |  | pack path inside the source repository |

## gc prime

Outputs the behavioral prompt for an agent.

Use it to prime any CLI coding agent with city-aware instructions:
  claude "&#36;(gc prime mayor)"
  codex --prompt "&#36;(gc prime worker)"

Runtime hook profiles may call `gc prime --hook`.
When agent-name is omitted, `GC_ALIAS` is used (falling back to `GC_AGENT`).

If agent-name matches a configured agent with a prompt_template,
that template is output. Otherwise outputs a default worker prompt.

Pass --strict to fail on debugging mistakes instead of falling back to
the default prompt. Strict errors on:

  - no city config found
  - city config fails to load
  - no agent name given (from args, GC_ALIAS, or GC_AGENT)
  - agent name not in city config (typo detection — the main use case)
  - agent's prompt_template points at a file that cannot be read
  - agent's prompt_template fails to parse or execute

Without --strict, a prompt_template that cannot be read is reported on
stderr and the default prompt is output; one that fails to parse or
execute is reported on stderr and its raw unrendered text is output.

Strict does NOT error on agents whose config intentionally lacks a
prompt_template (a supported minimal config), on templates that render
to empty output from valid conditional logic, or on suspended states
(city or agent) — those are legitimate quiet states, not mistakes.

Fragments appended to the prompt (global_fragments, inject_fragments,
append_fragments) do not fail --strict: one that is missing or fails to
render is reported on stderr and left out of the prompt. gc lint
reports a pack's missing or failing inject_fragments and
append_fragments.

```
gc prime [agent-name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--hook` | bool |  | compatibility mode for runtime hook invocations |
| `--hook-format` | string |  | format hook output for a provider |
| `--json` | bool |  | emit JSON summary |
| `--strict` | bool |  | fail on missing city, missing or unknown agent, or a prompt_template that cannot be read or rendered instead of falling back |

## gc prompt

Subcommands for authoring agent prompt templates.

Currently the only subcommand is 'synth', which invokes the configured
provider in one-shot mode to generate a prompt template for a given role.

```
gc prompt
```

| Subcommand | Description |
|------------|-------------|
| [gc prompt synth](#gc-prompt-synth) | Generate an agent prompt template by invoking the LLM |

## gc prompt synth

Renders a meta-prompt with the given parameters, invokes the configured
provider in one-shot mode, and emits the generated prompt template.

The default behavior prints the generated prompt to stdout. Pass --write
to save it directly to &lt;city&gt;/agents/&lt;role&gt;/prompt.template.md (use --force
to overwrite an existing file).

Context type is determined by --rig:

  (no --rig)     City context. The agent is HQ-only and operates at
                 the city level (e.g. mayor, deacon). The meta-prompt
                 emphasizes coordination, dispatch, monitoring.
  --rig &lt;name&gt;   Rig context. The agent is attached to the named rig
                 (looked up in city.toml). The meta-prompt includes
                 the rig path, default branch, and project-aware
                 guidance (git operations, branch management, etc.).

Auto-detection:
  --provider     defaults to workspace.provider in city.toml

Baseline:
  The synth pulls in an existing prompt template as a refinement
  baseline so the LLM iterates on a known-good shape rather than
  designing from scratch. Resolution priority:
    1. &lt;city&gt;/agents/&lt;role&gt;/prompt.template.md     (user customization)
    2. &lt;composed pack dirs&gt;/agents/&lt;role&gt;/         (pack default)
    3. embedded prompts/&lt;role&gt;.md                  (built-in fallback)
    4. embedded prompts/mayor.md                   (structural reference,
                                                     used only when no
                                                     role-specific source
                                                     exists)

Two execution modes:

  --writer-agent ""        Direct mode (default). Spawns a one-shot
                           subprocess of the configured provider; no
                           Gas City agent is involved. Useful for
                           bootstrap and offline-friendly invocations.

  --writer-agent &lt;name&gt;    Slingued mode. Creates a bead and slings the
                           synth as work to the named agent via the
                           mol-prompt-synth formula; the agent's
                           session reads the meta-prompt, generates the
                           prompt, and writes it to the destination.

                           Async by default — the CLI prints the bead
                           ID + destination and returns immediately;
                           use 'gc bd show &lt;id&gt;' to track progress.
                           Pass --wait to block until the agent closes
                           the bead (or --wait-timeout fires).

The output is LLM-generated. Review it carefully before relying on it.
When --write is used, a comment header records the inputs and generation
date for traceability.

```
gc prompt synth [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--city` | string |  | city path (default: auto-resolve) |
| `--force` | bool |  | with --write, overwrite the destination if it exists |
| `--meta-prompt` | string |  | override the embedded meta-prompt with a file path |
| `--provider` | string |  | target AI provider key (default: city.toml workspace.provider) |
| `--rig` | string |  | rig name from city.toml (default: empty = city/HQ context, no rig) |
| `--role` | string |  | agent role to design (required, e.g. mayor, polecat, witness) |
| `--wait` | bool |  | in slingued mode, block until the agent closes the bead |
| `--wait-timeout` | duration | `10m0s` | in slingued mode with --wait, abort after this duration |
| `--write` | bool |  | write to &lt;city&gt;/agents/&lt;role&gt;/prompt.template.md instead of stdout (direct mode only; slingued mode always writes) |
| `--writer-agent` | string |  | Gas City agent to delegate the synth to via mol-prompt-synth (default: empty = direct mode, no agent) |

## gc provider

Provider management utilities for the configured [providers.&lt;name&gt;] blocks in city.toml.

```
gc provider
```

| Subcommand | Description |
|------------|-------------|
| [gc provider credentials](#gc-provider-credentials) | Show which environment variable holds a provider's credentials |

## gc provider credentials

Report which environment variable holds each of a provider's credentials, and
what stands between changing it and the fleet using it.

Which variable that is, is not obvious. A provider declares its credential
env-var names through its upstream_env binding (api_key and auth_token; never
base_url), those names resolve through the provider's inheritance chain, and
each one's value may interpolate a different variable again. This command
performs that resolution and reports, naming the reason, wherever no single
variable holds the credential.

It also reports what would stop a change from taking effect: a variable the
supervisor does not forward into its service environment, a later config layer
that overrides the credential for particular agents, and whether this city's
supervisor reads the machine-local secrets file at all.

Changing a credential does not apply itself. The supervisor resolves session
environment from its own environment, fixed when it exec'd, so nothing changes
until it re-execs. After that, a credential declared in provider env moves the
agents' fingerprint and they relaunch; one injected by a selected [upstreams]
entry does not, so cycle those agents yourself.
Applying a new value means: write it where the supervisor reads it, regenerate
the service file so the supervisor re-execs with it, then cycle the agents.
Until the supervisor re-execs, every running session keeps the old credential.

```
gc provider credentials <provider>
```

## gc ready

List ready, claimable work as a JSON array, federating the city store, the
rig stores, and — on a split city — the relocated graph store where molecule
roots, step beads and control beads live.

It is the in-process, city-wide drop-in for the single-store "bd ready" work
query, so workers and the control plane see graph-class work instead of an
authoritative-looking short answer. On a city that relocates no coordination
class there is no graph store to add: it reads the city store and the rig
stores.

The flags mirror the "bd ready" contract the default work_query builds:
  gc ready --metadata-field "gc.routed_to=&#36;target" --unassigned \
           --exclude-type=epic --exclude-label "hold:mayor" \
           --exclude-label "hold:external" --exclude-label "human" \
           --json --limit=20

Rows are emitted in canonical ready order (priority, created_at, id) unless
--sort selects a created_at order, and --limit is applied last, so a bounded
read is the true top-N of the merged set rather than the top-N of whichever
store answered first.

The rows of --status in_progress carry their blockers (blocked_by), and a row
whose blockers cannot be resolved fails the read. --until-unblocked ends that
answer at its first unblocked row, the one a crash-recovery read resumes, and
resolves no row past it, so a later row's unresolvable blocker does not fail
the read.

Every leg is read across both storage tiers, so the wisp/ephemeral rows an
orchestration step runs as are claimable work here whether or not
--include-ephemeral is passed.

Suspended rigs are not read: rigs suspended with "gc rig suspend", or declared
suspended_on_start and not resumed. Their agents claim nothing and the
controller counts no demand in them, so this reads the same rigs the controller
does; their work comes back when the rig is resumed. The city store and a
relocated graph store are always read.

When the city's controller is running, it answers the query from the stores it
already holds open (GET /v0/city/&#123;cityName&#125;/work/ready), with the reader this
command runs, reading every store live, never from a cache. It reads the rigs
of the config the controller has loaded: a rig added, removed or rebound in the
city's config takes effect in its answer at the controller's next config
reload. It refuses while a config reload or an API config write is in
progress, and after a failed reload until one succeeds; a [storage] change
fails every reload until it is reverted or the city restarts. If the
controller is not running, refuses, or does not answer within 10s, this command
loads the config and reads the stores itself. GC_NO_API=1 forces the local
read.

```
gc ready [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--assignee` | string |  | only work assigned to exactly this identity |
| `--exclude-label` | stringArray |  | drop beads carrying this label (repeatable) |
| `--exclude-type` | stringArray |  | drop beads of this issue type (repeatable) |
| `--include-ephemeral` | bool |  | accept --include-ephemeral for bd-ready parity (every leg already spans the wisp tier) |
| `--json` | bool | `true` | accept --json for bd-ready parity (output is always a JSON array) |
| `--limit` | int |  | max beads to return (0 = unlimited) |
| `--metadata-field` | stringArray |  | require metadata "key=value", or bare "key" for any non-empty value (repeatable) |
| `--sort` | string |  | sort order: oldest\|newest (default: canonical ready order) |
| `--status` | string |  | list beads in this status instead of ready work: open\|in_progress\|blocked\|closed |
| `--unassigned` | bool |  | only unassigned work |
| `--until-unblocked` | bool |  | with --status in_progress, end the answer at its first unblocked row, resolving no row past it |

## gc register

Register a city directory with the machine-wide supervisor.

If no path is given, registers the current city (discovered from cwd).
Use --name to set the machine-local registration alias. The alias is stored
in the machine-local supervisor registry and never written back to city.toml.
When --name is omitted, the current effective city identity is used
(site-bound workspace name if present, otherwise legacy workspace.name,
otherwise the directory basename) — in every case city.toml is not modified.
Registration is idempotent — registering the same city twice is a no-op.
The supervisor is started if needed and immediately reconciles the city.

```
gc register [path] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL summary |
| `--name` | string |  | machine-local alias for this city registration |
| `--yes` | bool |  | bypass the cross-city supervisor cycle confirmation prompt (warning is still printed for the audit trail) |

## gc reload

Force the current city controller to re-read effective config and
process one reload tick without restarting the city/controller.

Reload may fetch configured remote packs before recomputing effective
config. By default, per-session restarts may still happen if normal
config drift rules require them.

With --soft, the controller accepts any detected per-session config
drift instead of draining the drifted sessions: each open session's
recorded config hash is updated to the hash the freshly reloaded
config produces for it, the matching hash breakdown is refreshed, and
any already queued config-drift drain for that session is canceled. The
immediately-following reconcile tick sees no drift and no config-drift
drains fire. Useful when editing a running city's .claude/settings.json
without disrupting in-flight work. The .gc/settings.json file is generated
from the selected settings source. Sessions whose template no longer
maps to a configured agent are NOT updated; normal orphan/suspended
drain handles them on the next tick.

```
gc reload [path|name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--async` | bool |  | Return after the controller accepts the reload request |
| `--json` | bool |  | emit JSONL summary |
| `--soft` | bool |  | Accept config drift on open sessions instead of draining them |
| `--timeout` | string | `5m` | How long to wait for reload completion |

## gc restart

Restart the city by stopping it then starting it again.

Equivalent to running "gc stop" followed by "gc start". Under supervisor
mode this unregisters the city, then re-registers it and triggers an
immediate reconcile.

```
gc restart [path|name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL summary |

## gc resume

Resume a suspended city by recording an explicit "resumed" preference
in .gc/runtime/suspension-state.json. The override sticks across city
restarts even when [workspace] declares suspended_on_start = true.

Restores normal operation: the reconciler will spawn agents again and
gc hook/prime will return work. Use "gc agent resume" to resume
individual agents, or "gc rig resume" for rigs.

```
gc resume [path|name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL summary |

## gc rig

Manage rigs (external project directories) registered with the city.

Rigs are project directories that the city orchestrates. Each rig gets
its own beads database, agent hooks, and cross-rig routing. Agents
are scoped to rigs via their "dir" field.

```
gc rig
```

| Subcommand | Description |
|------------|-------------|
| [gc rig add](#gc-rig-add) | Register a project as a rig |
| [gc rig list](#gc-rig-list) | List registered rigs |
| [gc rig remove](#gc-rig-remove) | Remove a rig from the city |
| [gc rig restart](#gc-rig-restart) | Restart all agents in a rig |
| [gc rig resume](#gc-rig-resume) | Resume a suspended rig |
| [gc rig set-endpoint](#gc-rig-set-endpoint) | Set the canonical endpoint ownership for a rig |
| [gc rig status](#gc-rig-status) | Show rig status and agent running state |
| [gc rig suspend](#gc-rig-suspend) | Suspend a rig (reconciler will skip its agents) |

## gc rig add

Register an external project directory as a rig.

Initializes beads database, installs agent hooks if configured,
generates cross-rig routes, and appends the rig to city.toml.
If the target directory doesn't exist, it is created.

Use --include to import a pack into the rig; repeat the flag to compose
multiple packs for one rig. Each --include becomes a [rigs.imports.&lt;binding&gt;]
entry in city.toml, resolved the way "gc import add --rig &lt;rig&gt;" resolves an
import: a bundled pack is pinned to the version shipped with gc; any other
remote source gets the version constraint gc import add would write (the
constraint the city already holds for that source, else the newest registry
release, else the newest semver tag, else the remote HEAD commit) plus a
packs.lock entry; a remote source with an embedded "#ref" and a local path
are imported as given, with no packs.lock entry. If a version cannot be
resolved, nothing is written. Imports do not honor a "#ref": the city fails
to load until gc import install locks such a source, at a commit chosen
without the ref; use gc import add --rig &lt;rig&gt; --version to pin a version.

--include takes a pack source (local path or remote URL) or a pack name: a
bundled pack ("gastown"), or a registry pack resolved from the cached
registry catalogs, including a scoped community name ("owner/pack"). A "./"
prefix or a "packs/&lt;name&gt;" token is never read as a registry name (a
bundled pack still canonicalizes, so "./gastown" resolves to the bundled
source), and an existing directory always wins over a registry pack of the
same name.

The binding defaults to the pack's name (its [packs] key or the source's last
path segment). Write --include &lt;binding&gt;=&lt;source&gt; to choose it, for example
--include gt=gastown. A binding is letters, digits, "-" and "_", starting with
a letter or digit, and an explicit binding may not name a different pack than
another --include. Prefix a path with "./" if its name itself contains "=".

Use --name to set the rig name explicitly (default: directory basename).
Use --prefix to set the bead ID prefix explicitly (default: derived from name).
Use --default-branch to set the rig's mainline branch explicitly. By default,
gc rig add probes the repo's remote HEADs — origin first, then any other
configured remote — and falls back to the currently checked-out branch, then
stores the result in city.toml so polecats and the refinery target the right
branch without manual metadata patching. The banner reports which remote
answered, or says the branch was inferred when no remote HEAD is set.
Use --start-suspended to add the rig in a suspended state (dormant-by-default).
The rig's agents won't spawn until explicitly resumed with "gc rig resume".

Use --adopt to register a directory that already has a fully initialized
.beads/ directory (must include metadata.json). The rig takes the store's own
issue prefix, from .beads/config.yaml or, when that records none (as bd init
leaves it), from the store; --prefix, if given, must match.
For managed-Dolt rigs, runs an idempotent config sync (registers types.custom
and other config into the DB, never destructively reinitializes). The git repo
check remains informational.

```
gc rig add <path> [flags]
```

**Example:**

```
gc rig add /path/to/project
gc rig add /path/to/project --name myrig
gc rig add /path/to/project --prefix r1
gc rig add /path/to/master-repo --default-branch master
gc rig add ./my-project --include gastown
gc rig add ./my-project --include packs/planner --include packs/architect
gc rig add ./my-project --include acme/planner
gc rig add ./my-project --include gc=https://github.com/gastownhall/gascity-packs/tree/main/gascity
gc rig add ./my-project --include gastown --start-suspended
gc rig add /path/to/existing --adopt
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--adopt` | bool |  | adopt existing .beads/ directory (skip init) |
| `--allow-ephemeral` | bool |  | register the rig even though its path is on a filesystem that does not survive a restart |
| `--default-branch` | string |  | mainline branch (default: auto-detect from a remote HEAD — origin preferred — or the current branch) |
| `--git-url` | string |  | git URL to clone into a new rig on a REMOTE city (server-side provisioning) |
| `--include` | stringArray |  | pack to import into the rig: a source, a pack name, or &lt;binding&gt;=&lt;source&gt; (repeatable) |
| `--json` | bool |  | Output in JSONL format |
| `--name` | string |  | rig name (default: directory basename, or git URL basename for --git-url) |
| `--prefix` | string |  | bead ID prefix (default: derived from name; with --adopt, the store's) |
| `--request-id` | string |  | idempotency key for a remote --git-url add; reuse it to resume/retry a provision |
| `--start-suspended` | bool |  | add rig in suspended state (dormant-by-default) |

## gc rig list

List all registered rigs with their paths, prefixes, default branches, and beads status.

Shows the HQ rig (the city itself) and all configured rigs. Each rig
displays its bead ID prefix, recorded default branch when set, and whether
its beads database is initialized.

```
gc rig list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSON format |

## gc rig remove

Remove a rig from the current city's configuration.

Removes the rig entry from city.toml and removes its machine-local path
binding from .gc/site.toml.

```
gc rig remove <name> [flags]
```

**Example:**

```
gc rig remove myrig
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSONL format |

## gc rig restart

Kill all agent sessions belonging to a rig.

The reconciler will restart the agents on its next tick. This is a
quick way to force-refresh all agents working on a particular project.

```
gc rig restart [name]
```

## gc rig resume

Resume a suspended rig by recording an explicit "resumed" preference
in .gc/runtime/suspension-state.json. The override sticks across city restarts
even when the rig declares suspended_on_start = true.

The reconciler will start the rig's agents on its next tick.

```
gc rig resume [name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSONL format |

## gc rig set-endpoint

Set the canonical endpoint ownership for a rig.

Use --inherit to make a rig derive its endpoint from the current city
topology. Use --external to pin the rig to its own external Dolt endpoint.
Use --self to mark the rig as running its own local Dolt server on
127.0.0.1 at the given --port; while the city is in managed_city mode the
command requires --force because the rig's .beads/dolt-server.port mirror
will no longer track the managed city Dolt.

This command owns the rig's canonical .beads/config.yaml topology state. It
refuses a rig whose store the beads provider owns: that rig's endpoint lives in
bd's own files and is bd's to change. It also refuses a rig whose
.beads/metadata.json records embedded Dolt storage: that rig serves its own
store and has no server endpoint.

```
gc rig set-endpoint <rig> [flags]
```

**Example:**

```
gc rig set-endpoint frontend --inherit
gc rig set-endpoint frontend --external --host db.example.com --port 3307
gc rig set-endpoint frontend --external --host db.example.com --port 3307 --user agent --adopt-unverified
gc rig set-endpoint frontend --self --port 28232 --force
gc rig set-endpoint frontend --inherit --dry-run
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--adopt-unverified` | bool |  | record the endpoint without live validation |
| `--dry-run` | bool |  | show the canonical changes without writing files |
| `--external` | bool |  | set an explicit external endpoint for the rig |
| `--force` | bool |  | acknowledge conflicting managed-city state when using --self |
| `--host` | string |  | external Dolt host |
| `--inherit` | bool |  | inherit the city endpoint |
| `--json` | bool |  | Output in JSONL format |
| `--port` | string |  | external Dolt port (required with --external or --self) |
| `--self` | bool |  | mark the rig as running its own local Dolt on 127.0.0.1 |
| `--user` | string |  | external Dolt user |

## gc rig status

Show rig status and agent running state

```
gc rig status [name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSON format |

## gc rig suspend

Suspend a rig by recording the suspension in the runtime state file
(.gc/runtime/suspension-state.json).

All agents scoped to the suspended rig are effectively suspended —
the reconciler skips them and gc hook returns empty. The rig's beads
database remains accessible. Use "gc rig resume" to restore.

Suspension state is stored in the runtime directory, not city.toml,
so it is local to this machine and does not need to be committed.

```
gc rig suspend [name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSONL format |

## gc runtime

Process-intrinsic runtime operations called by agent code from within sessions.

These commands read and write session metadata to coordinate lifecycle
events (drain, restart) between agents and the controller. They are
designed to be called from within running agent sessions, not by humans.

The exceptions are "gc runtime check" and "gc runtime conformance", which
validate a Runtime Provider Protocol executable — run by humans and
runtime-pack CIs — and "gc runtime workdir-export", which runtime packs call
to list the work-dir entries they may copy off the orchestrator host.

```
gc runtime
```

| Subcommand | Description |
|------------|-------------|
| [gc runtime check](#gc-runtime-check) | Validate a runtime executable against the Runtime Provider Protocol |
| [gc runtime conformance](#gc-runtime-conformance) | Run the golden RPP conformance suite against a runtime executable |
| [gc runtime drain](#gc-runtime-drain) | Signal a session to drain (wind down gracefully) |
| [gc runtime drain-ack](#gc-runtime-drain-ack) | Acknowledge drain — signal the controller to stop this session |
| [gc runtime drain-check](#gc-runtime-drain-check) | Check if a session is draining (exit 0 = draining) |
| [gc runtime heartbeat](#gc-runtime-heartbeat) | Extend idle-timeout window during a long operation |
| [gc runtime request-restart](#gc-runtime-request-restart) | Request controller restart this session (returns immediately) |
| [gc runtime undrain](#gc-runtime-undrain) | Cancel drain on a session |
| [gc runtime workdir-export](#gc-runtime-workdir-export) | List the work-dir entries a runtime may copy off the orchestrator host |

## gc runtime check

Validate a runtime executable against the Runtime Provider Protocol (RPP v0).

Runs the protocol handshake, the required lifecycle round-trip
(start, is-running, stop, idempotent stop), exercises every capability
the handshake declares, and probes optional operations. Optional
operations that are absent (exit 2) are reported but never fail the
run; everything else that misbehaves does. Exits non-zero if any check
fails, so a runtime pack's CI can gate on it directly.

One exception: when the argument resolves to a pack-declared runtime whose
[runtimes.&lt;name&gt;] entry declares prompt_delivery = "nudge-fallback", the
nudge probe is reported as "required: nudge" and an absent or broken nudge
op fails the run — the declaration is smoke-tested, not trusted.

A runtime whose handshake declares carrier.ops is driven only through its
nudge, peek, send-keys, interrupt and clear-scrollback operations, so each
is reported as "capability carrier.ops: &lt;op&gt;" and an absent or broken one
fails the run; this naming takes precedence over "required: nudge". With
idle-boundary declared as well, "capability carrier.ops: ready-prompt
metadata" requires set-meta and get-meta to round-trip a non-default ready
prompt byte for byte, because gc keeps each session's prompt there.

Every operation runs in a city, as gc's own operations do. With
GC_EXEC_CITY_PATH set, the check runs in the city GC_EXEC_CITY_NAME and
GC_EXEC_CITY_PATH name, and never sends that city server-stop. With it
unset or empty, as in a shell outside any city, the check runs in a
private city: GC_EXEC_CITY_NAME and GC_EXEC_CITY_PATH name a fresh
temporary directory, removed when the check ends or is interrupted.

A runtime whose handshake declares server-lifecycle is sent server-stop,
which ends every session of the city it runs in, twice. The check runs
it, and the session it checks it against, in a private city of their
own, never the city the rest of the check runs in. Before it removes a
private city, the check, an interrupted one too, sends that city a final
server-stop; one that does not exit 0 is reported as a warning, as the
server it was to end may still be running. A runtime that does not scope
its server by GC_EXEC_CITY_PATH ends every session the server holds, so
check it only against a backend that no live city uses.

A runtime whose handshake un-welds start (proc.provision with
proc.launch, or with proc.exec and without carrier.ops) is sent
provision, which must leave is-running false, and with proc.launch a
launch into that box, which must leave is-running true, and a fresh_only
launch over the running agent, which must exit 73. They run in a private
city of their own, as server-stop does. Such a runtime must also keep
metadata, since gc publishes each launch's identity with set-meta: a
set-meta that exits 2 fails the metadata round-trip instead of skipping it.

The argument is an executable (path or PATH name) or a pack-declared
runtime name: when it names a [runtimes.&lt;name&gt;] entry from the current
city's packs, the check runs against that pack's declared command.
Arguments containing a path separator, or matching an existing file,
are always treated as the executable itself.

The protocol contract is docs/reference/exec-session-provider.md.

```
gc runtime check <name|executable> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--command` | string |  | session command sent in the start config (default "sleep 300") |
| `--session-name` | string |  | session name for the conformance round-trip (default: generated unique name) |

## gc runtime conformance

Run the golden Runtime Provider Protocol conformance suite against an
executable. Every requirement is requirement-coded (RPP-&lt;GROUP&gt;-NNN) and
mirrors the in-tree provider contract (RunProviderTests); a run that passes
every required requirement is guaranteed to behave like a gascity runtime.

Unlike "gc runtime check" (a lighter smoke test), each requirement is
proven to gate: the suite is kept honest by negative tests in which a
broken reference fails exactly its requirement's check.

Every operation runs in a city, as gc's own operations do. With
GC_EXEC_CITY_PATH set, the suite and the --env suite run in the city
GC_EXEC_CITY_NAME and GC_EXEC_CITY_PATH name, and never send that city
server-stop. With it unset or empty, as in a shell outside any city, each
runs in a private city: GC_EXEC_CITY_NAME and GC_EXEC_CITY_PATH name a
fresh temporary directory, removed when the run ends or is interrupted.

A runtime whose handshake declares server-lifecycle is sent server-stop,
which ends every session of the city it runs in (the server group). The
suite runs it, and the sessions it checks it against, in private cities
of their own, never the city the rest of the suite runs in; the
city-scope probes use private cities too. Before it removes a private
city, the run, an interrupted one too, sends that city a final
server-stop; one that does not exit 0 is reported as a warning, as the
server it was to end may still be running. A runtime that does not scope
its server by GC_EXEC_CITY_PATH ends every session the server holds, so
check it only against a backend that no live city uses.

The argument is an executable (path or PATH name) or a pack-declared
runtime name from the current city's packs. Path-like or existing-file
arguments are always the executable itself.

Use --json for a machine-readable report (CI artifacts): one JSON document
with ok:true, or ok:false and an error object when a requirement fails; the
report fields are present either way, and --env adds the capability report
under "environment". Exits non-zero if any required requirement fails.

```
gc runtime conformance <name|executable> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--env` | bool |  | also run the environment-plane capability suite (env.* guarantees) |
| `--json` | bool |  | emit a machine-readable JSON report |

## gc runtime drain

Signal a session to drain — wind down its current work gracefully.

Sets a GC_DRAIN metadata flag on the session. The agent should check
for drain status periodically (via "gc runtime drain-check") and finish
its current task before exiting. Pass a session alias or ID. Use
"gc runtime undrain" to cancel. Under the v2 session reconciler it also
marks the session row, so the agent's drain-ack stops the session even on a
min_active_sessions floor.

```
gc runtime drain <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output as JSON |

## gc runtime drain-ack

Acknowledge a drain signal — tell the controller to stop this session.

Sets GC_DRAIN_ACK metadata on the session, then pokes the controller
socket so the reconciler stops the session immediately rather than on
its next patrol tick. Call this after the session has finished its
current work in response to a drain signal.

Under the v2 session reconciler the ack is first written to the session
row, bound to its current incarnation. A session acking itself must
carry a GC_INSTANCE_TOKEN that matches the row; an operator acking a
session from outside it passes --operator and a target, and the ack binds
to the incarnation the command read. A missing or stale token, or a store
that is unreachable or keeps changing, exits 1 with nothing acknowledged.
Under the legacy reconciler the runtime flag is the ack, and it is read
back after the write. A write that finds no session, or a flag that did
not persist, exits 1 with nothing acknowledged. A read-back that fails
exits 1 too, but the ack may still take effect; re-running is safe.

```
gc runtime drain-ack [name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output as JSON |
| `--operator` | bool |  | ack another session as an operator, bound to the incarnation read (requires a target) |

## gc runtime drain-check

Check if a session is currently draining.

Consults two sources: the runtime's GC_DRAIN metadata flag, which
"gc runtime drain" sets, and the session row's state, which reads
draining once the controller has begun stopping the session. Controller
drain intents recorded before that point are not consulted yet. Designed
for use in conditionals: "if gc runtime drain-check; then finish-up; fi".
Without arguments, uses the current session context.

Exit codes:
  0  draining: a source that answered says draining
  1  not draining: both sources answered and neither says draining;
     or there is no current session context; or the named session
     does not exist in a session store that opened; or the --json
     result could not be written
  3  unknown: a source could not be read, or the named session could
     not be resolved, and no source says draining; one stderr line
     names the source that failed

A runtime that reports the session absent, or keeps no metadata, counts
as an answer of "no GC_DRAIN"; any other runtime error, including a
runtime that is not running, is a failure to answer. With --json, the
result carries a "source" field naming the deciding source; an unknown
result is the JSON error envelope with code "drain_state_unknown" and
exit code 3.

```
gc runtime drain-check [name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output as JSON |

## gc runtime heartbeat

Extend the idle-timeout and max-session-age windows during a long operation.

Sets held_until on the current session's bead, suppressing the idle-timeout
and max-session-age timers until the hold expires. Call this at the start of
slow operations that produce no terminal output and would otherwise trigger
a false-alarm watchdog kill.

The hold is automatically cleared by the reconciler once held_until passes.
This is the agent-facing API for the held_until bead-metadata mechanism; it
does not put the session into a suspended state or change its sleep_intent.

The default duration (45m0s) covers long-running operations.
Pass --duration to override.

```
gc runtime heartbeat [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--duration` | string |  | hold duration (e.g. 30m, 1h); default 45m0s |
| `--json` | bool |  | Output as JSON |

## gc runtime request-restart

Ask the controller to stop this session and start it again fresh.

Records the restart request on this session's row (the request the
controller acts on). Outside a worker site it then sets the runtime's
GC_RESTART_REQUESTED hint. Then it pokes the controller for an immediate
reconcile. It returns without waiting for the restart.

The request is bound to this session's incarnation. It is recorded only while
the session row, or the live runtime under the session's name, still carries
the GC_INSTANCE_TOKEN this process runs under, so a process left over from an
earlier incarnation cannot restart its successor. An agent CLI that scrubs
*TOKEN* variables from the shells it spawns (for example Claude Code with
CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1) removes GC_INSTANCE_TOKEN, and the
request is refused; keep that variable in the agent's subprocess environment.

Exits 0 once the request is recorded, even when the controller could not be
signaled: a warning says so, and the controller acts at its next pass. Exits 1
with no restart requested and no runtime hint set when the request cannot be
recorded: no session context or GC_INSTANCE_TOKEN, an unreachable session
store, a session whose row and live runtime name another incarnation, or a
session store that cannot compare-and-swap where the request needs it: a v2
city records the request only by compare-and-swap, and
[beads] conditional_writes = "require" refuses any write the store cannot
fence.

While the op journal records lifecycle ops, the request is recorded as a
restart&#123;fresh&#125; op, which closes with the request's outcome, a refusal
included; a rerun with the same --key reports the first run's outcome instead
of requesting again. The key is request-restart's own: gc handoff or gc
session reset under the same --key records another op. The restart stops this
session, and so can stop the run before it closes its op: a rerun with the
same --key is then refused as in progress until the op's deadline passes, and
after that replays the first run's success while the session row still
records the restart as pending, else reports the op's failure, also once the
restart has run, since the op records no context to tell it by.

This command is designed to be called from within a session context.
It emits a session.draining event once the request is recorded.

```
gc runtime request-restart [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--key` | string |  | idempotency key: while the op journal records this command (its [ops] gate is auto or require), rerunning with the same key reports the first run's outcome instead of acting again, also from the restarted session if the first run closed its op before the restart stopped it; ignored when the gate is off (default: a new key each run) |

## gc runtime undrain

Cancel a pending drain signal on a session.

Clears the GC_DRAIN and GC_DRAIN_ACK metadata flags, allowing the
session to continue normal operation. Pass a session alias or ID. Under
the v2 session reconciler it also clears the session row's drain-ack and
its operator drain mark.

```
gc runtime undrain <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output as JSON |

## gc runtime workdir-export

List the entries of a session work dir that a runtime may copy into another
filesystem (a remote sandbox, a container image).

Orchestrator-local state named by the work_dir_exclude start-config field
(secrets, the event log, the nudge queue, ledger stores, sockets, other
sessions' worktrees) is left out; an excluded directory is pruned with
everything below it. Paths are relative to &lt;work_dir&gt; and slash-separated,
in depth-first walk order with each directory's entries sorted by name.

Every surviving file and symlink is listed, plus every surviving directory
that is empty on disk. A non-empty directory is never listed, so a consumer
that recurses into listed entries still copies nothing excluded. Symlinks
are listed, never followed; copy them as links.

Scripts must use --null, which terminates entries with NUL. The default
newline-terminated output is for humans only: no byte filter makes it safe
for a consumer that splits on blanks or quotes, such as xargs. As a backstop
it fails, printing nothing, when an entry contains a newline, a carriage
return, or a backslash (GNU tar -T reads "\057" as "/"), or starts with "-".
Run the gc that produced the start config (its env.GC_BIN) and check its
exit status, for example:

  set -o pipefail
  "&#36;GC_BIN" runtime workdir-export --null "&#36;WORK_DIR" |
    tar -C "&#36;WORK_DIR" --null --no-recursion -T - -czf -

GNU tar reads a --null list verbatim only from 1.30; bsdtar always does.
Older GNU tar unquotes backslash escapes even with --null, so a crafted
file name can make it archive .gc/controller.token or a file above the
work dir. Where GNU tar may predate 1.30, use the form below: 1.29 reads
the list verbatim with it, and older releases reject its options, which
fails the pipeline. bsdtar rejects those options, so keep the form above
there.

  set -o pipefail
  "&#36;GC_BIN" runtime workdir-export --null "&#36;WORK_DIR" |
    tar -C "&#36;WORK_DIR" --null --verbatim-files-from --no-unquote \
      --no-recursion -T - -czf -

The protocol contract is docs/reference/exec-session-provider.md.

```
gc runtime workdir-export <work_dir> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `-0`, `--null` | bool |  | terminate entries with NUL instead of newline (required for scripts) |

## gc service

Inspect workspace services

```
gc service
```

| Subcommand | Description |
|------------|-------------|
| [gc service doctor](#gc-service-doctor) | Show detailed workspace service status |
| [gc service list](#gc-service-list) | List workspace services |
| [gc service restart](#gc-service-restart) | Restart a workspace service |

## gc service doctor

Show detailed workspace service status

```
gc service doctor <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON |

## gc service list

List workspace services

```
gc service list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON |

## gc service restart

Stop and restart a workspace service by name.

The controller closes the current service process and starts a fresh one.
Useful after updating pack scripts without a full city restart.

```
gc service restart <name> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSONL format |

## gc session

Create, resume, suspend, and close persistent conversations with agents.

Sessions are conversations backed by agent templates. They can be
suspended to free resources and resumed later with full conversation
continuity.

```
gc session
```

| Subcommand | Description |
|------------|-------------|
| [gc session attach](#gc-session-attach) | Attach to (or resume) a chat session |
| [gc session close](#gc-session-close) | Close a session permanently |
| [gc session kill](#gc-session-kill) | Force-kill session runtime |
| [gc session list](#gc-session-list) | List chat sessions |
| [gc session logs](#gc-session-logs) | Show session logs for a session |
| [gc session new](#gc-session-new) | Create a new chat session from an agent template |
| [gc session nudge](#gc-session-nudge) | Send a text message to a running session |
| [gc session peek](#gc-session-peek) | View session output without attaching |
| [gc session pin](#gc-session-pin) | Keep a session awake |
| [gc session prune](#gc-session-prune) | Close old dormant sessions |
| [gc session rename](#gc-session-rename) | Rename a session |
| [gc session reset](#gc-session-reset) | Restart a session fresh while preserving the bead |
| [gc session submit](#gc-session-submit) | Submit a message with semantic delivery intent |
| [gc session suspend](#gc-session-suspend) | Suspend a session (save state, free resources) |
| [gc session unpin](#gc-session-unpin) | Remove a session awake pin |
| [gc session wait](#gc-session-wait) | Register a dependency wait for a session |
| [gc session wake](#gc-session-wake) | Wake a session (request start and clear holds) |

## gc session attach

Attach to a running session or resume a suspended one.

If the session is active with a live runtime session, reattaches: in
tmux that is the tmux session; on the herdr provider it focuses the
session's tab and opens herdr's full UI on this terminal, so mouse
select, copy and link clicks work.
If the session is not running while the city's controller runs,
asks the controller to start it (as "gc session wake" does), waits
up to --wait-timeout for it to run, then attaches; the runtime is
never started from this process. When the controller will not
start it (its agent, rig or city is suspended, for one), attach
exits non-zero with the reason. A session no configured agent runs
(a provider session) is one the controller never starts, so it is
resumed here. With no controller running, a suspended session or
one whose runtime session died is resumed here using the provider's
resume mechanism (if supported) or restarted.

With --no-start, attach only to a running session: a session that
is not running is neither woken nor started, a configured named
session with no open session is not created, and attach exits
non-zero.

A session still waiting for the reconciler to start it, in a city
registered with the supervisor while neither the supervisor nor the
city's controller runs, is not started here: start the supervisor,
then attach once the session runs.

Accepts a session ID (e.g., gc-42) or session alias (e.g., mayor).

```
gc session attach <session-id-or-alias> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--no-start` | bool |  | attach only if the session is running; never create, start or wake it |
| `--wait-timeout` | duration | `2m0s` | max time to wait for the controller to start a stopped session before attaching |

## gc session close

End a conversation. Stops the runtime if active and closes the bead.

Open and in-progress work assigned to the closed session (its ID or session
name) is released: it reopens unassigned on the route it carries, and work
with no route of its own takes the session's template as its route. Work whose
route no agent serves stays assigned to the closed session and is reported as
stranded (session.stranded_claims).

A still-configured named session keeps the work assigned to its configured
named identity and its runtime name: that work stays assigned, and the
controller creates the session again to serve it. Once the named session is
removed from config, a close releases that work too. To restart a named
session and keep the same session bead and its assignments, use gc session
kill.

Accepts a session ID (e.g., gc-42) or session alias (e.g., mayor). A rerun
with the same --key replays the close only when it names the session by its
ID: a closed session's alias no longer resolves to it, and once another
session holds the alias (a configured named session is created again under
its name), a rerun by the alias closes that session.

```
gc session close <session-id-or-alias> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL |
| `--key` | string |  | idempotency key: while the op journal records this command (its [ops] gate is auto or require), rerunning with the same key reports the first run's outcome instead of acting again (without the first run's wait_nudges_withdrawn in --json); ignored when the gate is off (default: a new key each run) |

## gc session kill

Force-kill the runtime process for a session without discarding its work.

The kill syncs the session's lifecycle state to asleep and pokes the controller,
so the reconciler observes the dead process promptly and restarts the session
according to its lifecycle rules. This keeps Gas City bead continuity: hooks,
assignments, and work still point at the same session bead. If the provider has
resume metadata, Gas City may attempt provider resume, but
provider conversation continuity is not guaranteed; confirm it with the agent or
provider after restart.

An idle pool seat (no started work and no ready work) is replaced: the
reconciler releases the routed work it had not started so another seat can
pick it up, closes it, and the pool starts a fresh seat in its slot. A pool seat holding started or ready work
restarts in place on its bead; while its started work is blocked, it holds its
slot asleep. A task assigned directly to the seat with no route is kept, not
released, and the seat holds its slot until that task is ready.

With --key, a rerun after the controller restarted the session under the same
ID reports the first kill, noting the restart, instead of killing the new run.
A pool seat replaced as above is a new session with a new ID, though it may
keep the killed seat's alias: a rerun must name the killed session by its ID,
since by the alias it would kill the replacement.

While the ops.lifecycle gate is require, a kill whose session row cannot be
read, or names no session generation, is refused (op_journal_unavailable,
naming unreadable_target and the read error, or no_generation) and nothing is
killed. At auto, or with GC_OPS_LIFECYCLE=auto set to break glass, it runs the
best-effort kill unrecorded.

A recorded kill (the gate at auto or require) names the session generation it
read before taking the session's runtime lease. If a start runs while it waits
for that lease, the kill stops nothing and exits 1, its op closed
failed&#123;refused:target_moved&#125;: rerun it without --key to kill the new run. A
rerun with the same --key replays that failure, noting the restart.

Accepts a session ID (e.g., gc-42) or session alias (e.g., mayor).

```
gc session kill <session-id-or-alias> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--force` | bool |  | destroy a session even when it has live background subagents, or past a hung holder of its runtime lease whose record expired |
| `--json` | bool |  | emit JSONL |
| `--key` | string |  | idempotency key: while the op journal records this command (its [ops] gate is auto or require), rerunning with the same key reports the first run's outcome instead of acting again, even after the session restarted under the same ID; ignored when the gate is off (default: a new key each run) |

## gc session list

List all chat sessions. By default lists every open session; --state
closed or --state all also lists closed ones.

With --json the output is one JSON document that validates against
"gc session list --json-schema=result" and has the same shape on every
route: schema_version "1", ok true, filters, sessions ([] when empty) and
summary. Each row carries id, template, state, created_at, last_active,
attached and closed. A closed session has state "closed" and closed true.
last_active is "" for a session that has not been active. Timestamps are
RFC 3339 in UTC.

When the city's API serves the read (a supervisor-hosted city, a standalone
controller's [api] port, or a remote target such as --city-url), the
document also carries _cache_age_s, and each row carries running (the
server's own observation) plus reason and program_status when the server
reports them. A local read omits those fields; the CLI never computes
running itself. The API does not report command, session_key or the
resume_* fields, so only a local read carries them.

For a local target the read is local when GC_NO_API is set, when no API is
reachable, when the supervisor requires grants, when the API gives an
answer the CLI falls back from (its cache is not live, a server error), or
when the supervisor still runs a gc that predates agent_name on session
rows (restart it after upgrading). A local target also reads locally when
the state filter lists closed sessions (--state closed, --state all): the
API reads the city's whole session history again for every page it
serves, where the local read reads it once. A remote target never reads
locally: an older server's rows print without agent_name, transport,
worker_dir and wake reasons, with a note on stderr. A partial API answer
fails as a failed local read does: exit 1 and, with --json, the
session_list_failed error document.

The REASON column shows a session's lifecycle reason (a hold, sleep,
quarantine or open circuit), else the reasons it is kept awake (session,
config, create, attached, pin, ...), else "-", on every route.

```
gc session list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | JSON output |
| `--state` | string |  | filter by state: "active", "suspended", "closed", "all" |
| `--template` | string |  | filter by template name |

## gc session logs

Show structured session log messages from a session's JSONL file.

Reads the session log, resolves the conversation DAG, and prints
messages in chronological order. Searches default paths (~/.claude/projects/)
and any extra paths from [daemon] observe_paths in city.toml.

Use --tail to print only the last N transcript entries (0 = all).
Semantics match Unix 'tail -n': '--tail 5' prints the final 5 entries,
not the first 5. A single assistant turn with multiple tool-use blocks
still counts as one entry. Compact-boundary dividers count as entries
when they fall inside the final window.

Compatibility note: before 1.0, --tail mapped to compaction segments.
As of 1.0, --tail trims the displayed transcript entry window instead.
The HTTP API's tail query parameter still uses compaction-segment
semantics.
Use -f to follow new messages as they arrive.

```
gc session logs <session> [flags]
```

**Example:**

```
gc session logs mayor
gc session logs mayor --tail 2
gc session logs gc-123 --tail 20
gc session logs gc-123 --tail 0
gc session logs s-gc-123 -f
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `-f`, `--follow` | bool |  | Follow new messages as they arrive |
| `--json` | bool |  | emit JSONL result for the bounded snapshot |
| `--tail` | int | `10` | Number of most recent transcript entries to show (0 = all; compact dividers count as entries) |

## gc session new

Create a new persistent conversation from an agent template defined
in the loaded city configuration. By default, attaches the terminal
after creation.

When --title-hint is provided without --title, the session title is
auto-generated from the hint text: a short version is set immediately
and refined by the title model in the background.

If the template config sets tmux_alias, it controls the runtime tmux
session_name. --alias still sets the public command and mail alias.

In a worker site, a city whose controller is running, or a city
registered with the supervisor, the reconciler starts the session. That
holds while the supervisor is stopped: the session starts once the
supervisor runs again, provided that is within 10 minutes. The
reconciler rolls back a session no controller has started 10 minutes
after its creation; run gc session new again then. Only a city that is
none of these starts the session directly in this process.

```
gc session new <template> [flags]
```

**Example:**

```
gc session new helper
gc session new helper --alias sky
gc session new helper --title "debugging auth"
gc session new helper --title-hint "fix the login redirect loop"
gc session new helper --no-attach
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--alias` | string |  | human-friendly session identifier for commands and mail |
| `--json` | bool |  | JSON output |
| `--no-attach` | bool |  | create session without attaching |
| `--title` | string |  | human-readable session title |
| `--title-hint` | string |  | text to auto-generate a session title from |
| `--wait-timeout` | duration | `2m0s` | max time to wait for the reconciler to start the session before attaching |

## gc session nudge

Send text input to a running session via the runtime provider.

The message is delivered as text content to the session's input. This is
equivalent to typing the message into the session's terminal.

Accepts a session ID or session alias. Multi-word messages are
joined automatically.

When [ops] authoritative lists message, a nudge to a session a conversation
lane can type into is recorded as a lane op instead. wait-idle delivers it
as a prompt at an idle boundary only, never into a running turn. immediate
delivers it as a prompt at an idle boundary or, when the session's runtime
can steer, into its running turn; a busy session whose runtime cannot steer
gets it at the next boundary. queue delivers it as a notice at the next
boundary and never wakes the session. When this process can type into the
session, wait-idle and immediate deliver at once what their mode allows
now, with or without a running controller; otherwise the nudge is reported
queued, and the lane host serving the session delivers it as its mode
says. The [ops] content gate does not govern such a nudge, and one whose op
cannot be written is refused.

```
gc session nudge <id-or-alias> <message...> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--delivery` | string | `wait-idle` | delivery mode: immediate, wait-idle, or queue |
| `--json` | bool |  | JSON output |
| `--key` | string |  | idempotency key: while the op journal records this command (its [ops] content gate is auto or require, or [ops] authoritative lists message), rerunning with the same key reports the first run's outcome instead of acting again, except across a change to whether [ops] authoritative lists message, which refuses the rerun as a different request; ignored otherwise (default: a new key each run) |

## gc session peek

View session output without attaching

```
gc session peek <session-id-or-alias> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL result |
| `--lines` | int | `50` | number of lines to capture |

## gc session pin

Keep a session awake by setting its durable pin override.

Pinning does not clear suspend holds or other hard blockers. If the target is
a configured named session that has not been materialized yet, pin creates its
canonical bead so the reconciler can start it when unblocked.

```
gc session pin <session-id-or-alias> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL |

## gc session prune

Close dormant sessions older than a given age. By default only
suspended sessions are affected — active sessions are never pruned. Pass
--state to opt asleep or drained sessions into the same cleanup pass; multiple
states may be comma-separated.

```
gc session prune [flags]
```

**Example:**

```
gc session prune --before 7d
gc session prune --before 24h
gc session prune --state asleep,suspended,drained --before 1h
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--before` | string | `7d` | prune sessions older than this duration (e.g., 7d, 24h) |
| `--json` | bool |  | emit JSONL |
| `--state` | string | `suspended` | comma-separated states to prune (suspended, asleep, drained) |

## gc session rename

Rename a session

```
gc session rename <session-id-or-alias> <title> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL |

## gc session reset

Request a fresh restart for an existing session without closing its bead.

The controller stops the current runtime and starts the same session again with
fresh provider conversation state. Session identity, alias, mail, and queued
work remain attached to the existing session bead. For named sessions, reset
also clears any tripped named-session respawn circuit breaker before requesting
the fresh restart.

One case is not an in-place restart. A session whose create never completed,
is past its start lease, and has no running runtime cannot be restarted in
place, because its unfinished create is what blocks it. Reset rolls that
session back instead: it closes the bead as a failed create and releases the
alias so the controller can create a replacement. A create that is still
starting, or whose runtime is running, is never rolled back.

Accepts a session ID (e.g., gc-42) or session alias (e.g., mayor). A rerun
with the same --key of a reset that rolled back replays it only when it names
the session by its ID: the rollback released the alias, and once the
replacement the controller creates holds it, a rerun by the alias resets that
session.

A --key may not start with handoff: or request-restart:, where gc handoff and
gc runtime request-restart keep the keys of the restart ops they record. Such
a key is invalid: under ops.lifecycle = "require" the reset is refused, and
under "auto" it runs unrecorded with a warning.

```
gc session reset <session-id-or-alias> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL |
| `--key` | string |  | idempotency key: while the op journal records this command (its [ops] gate is auto or require), rerunning with the same key reports the first run's outcome instead of acting again; ignored when the gate is off (default: a new key each run) |

## gc session submit

Submit a user message to a session without choosing provider transport details.

The runtime decides whether to wake, inject immediately, or queue the message
according to the selected semantic intent.

When the conversation lane delivers messages (message listed in [ops]
authoritative), default already waits for the session's boundary, after the
running turn, which is what follow_up asks for, so the lane records follow_up
as the default request. interrupt_now interrupts the running turn and then
delivers the message.

```
gc session submit <id-or-alias> <message...> [flags]
```

**Example:**

```
gc session submit mayor "status update"
gc session submit mayor "after this run, handle docs" --intent follow_up
gc session submit mayor "stop and do this instead" --intent interrupt_now
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--intent` | string | `default` | submit intent: default, follow_up, or interrupt_now |
| `--json` | bool |  | JSON output |
| `--key` | string |  | idempotency key: while the op journal records this command (its [ops] content gate is auto or require, or [ops] authoritative lists message), rerunning with the same key reports the first run's outcome instead of sending again; ignored otherwise (default: a new key each run) |

## gc session suspend

Suspend an active session. The session bead persists and can be resumed later.

When a controller manages the city, suspend records an operator hold and
returns without waiting: the controller stops the runtime process when it
drains the hold, so the runtime can still be running when the command exits.
A "gc session wake" before that stop cancels the suspend, and the runtime keeps
running when the wake is allowed to start the session. If a gate stops the
session from starting (a suspended city, rig or agent, for example), the
controller can still stop the runtime. Without a controller, suspend stops the
runtime process itself.

Accepts a session ID (e.g., gc-42) or session alias (e.g., mayor).

```
gc session suspend <session-id-or-alias> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL |
| `--key` | string |  | idempotency key: while the op journal records this command (its [ops] gate is auto or require), rerunning with the same key reports the first run's outcome instead of acting again (without the first run's mode in --json); ignored when the gate is off (default: a new key each run) |

## gc session unpin

Remove only the durable pin override from a session.

Unpinning does not force an immediate stop. The reconciler will apply the
normal wake/sleep rules on its next pass.

```
gc session unpin <session-id-or-alias> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL |

## gc session wait

Register a dependency wait for a session

```
gc session wait [session-id-or-alias] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--any` | bool |  | wake when any watched bead closes (default: all) |
| `--note` | string |  | reminder text delivered when the wait is satisfied |
| `--on-beads` | stringSlice |  | bead IDs to watch |
| `--sleep` | bool |  | set wait hold so the session can drain to sleep |

## gc session wake

Request wake for a session and release user hold or crash-loop quarantine metadata.

After waking, the reconciler will start the session on its next tick
if it has wake reasons (e.g., a matching config agent). If the session
has no wake reasons, it remains asleep.

When a configured named session has no session to wake or reopen, the wake
creates one as it resolves the target, before the wake is recorded. While the
ops.lifecycle gate is require, a wake whose op the journal then cannot record
is refused (op_journal_unavailable): the wake did not run, but the session it
created stays and may start.

Accepts a session ID (e.g., gc-42) or session alias (e.g., mayor).

```
gc session wake <session-id-or-alias> [flags]
```

**Example:**

```
gc session wake gc-42
gc session wake mayor
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL |
| `--key` | string |  | idempotency key: while the op journal records this command (its [ops] gate is auto or require), rerunning with the same key reports the first run's outcome instead of acting again (without the first run's wait_nudges_withdrawn in --json); ignored when the gate is off (default: a new key each run) |

## gc shell

The shell integration adds a completion hook to your shell RC file that
provides tab-completion for gc commands and flags.

Subcommands: install, remove, status.

```
gc shell
```

| Subcommand | Description |
|------------|-------------|
| [gc shell install](#gc-shell-install) | Install or update shell integration |
| [gc shell remove](#gc-shell-remove) | Remove shell integration |
| [gc shell status](#gc-shell-status) | Show shell integration status |

## gc shell install

Install or update the gc shell completion hook.

If no shell is specified, the shell is detected from &#36;SHELL.
The completion script is written to ~/.gc/completions/ and a source line
is added to your shell RC file.

```
gc shell install [bash|zsh|fish]
```

## gc shell remove

Remove the gc shell completion hook from your shell RC file and delete the completion script.

```
gc shell remove
```

## gc shell status

Show shell integration status

```
gc shell status [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output one JSONL result record |

## gc skill

List skills visible to the current city.

Output includes:
  - City pack skills (skills/&lt;name&gt;/SKILL.md under the city root)
  - Imported pack shared skills (binding-qualified, e.g. ops.code-review)
  - Compatibility bootstrap skills, when legacy implicit imports still exist
  - With --agent/--session: that agent's agents/&lt;name&gt;/skills/ catalog

The listing is a diagnostic view of what's *available*. It does not
collapse precedence, filter to agents whose provider has a vendor
sink, or predict exactly which entries the materializer will pick on
name collision. For the materialized set, inspect the
&lt;scope-root&gt;/.&lt;vendor&gt;/skills/ sink after "gc start" or run
"gc doctor" to surface collisions.

```
gc skill
```

| Subcommand | Description |
|------------|-------------|
| [gc skill list](#gc-skill-list) | List visible skills |

## gc skill list

List the current shared and agent-local visible skills, optionally scoped to an agent or session.

```
gc skill list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--agent` | string |  | show the effective skill view for this agent |
| `--json` | bool |  | emit JSON summary |
| `--session` | string |  | show the effective skill view for this session |

## gc sling

Route a bead to a session config or agent using the target's sling_query.

The target is an agent qualified name (e.g. "mayor" or "hello-world/polecat").
The second argument is a bead ID, a formula name when --formula is set, or
arbitrary text (which auto-creates a task bead).

When target is omitted, the bead's rig prefix is used to look up the rig's
default_sling_targets (or default_sling_target) from config and one is chosen
at random. Requires --formula to have an explicit target.
Inline text also requires an explicit target.

With --formula, the formula is instantiated and its root bead is routed to
the target. v2 formulas — those declaring [requires]
formula_compiler = "&gt;=2.0.0" — start a workflow; v1 formulas
instantiate a wisp (ephemeral molecule). A v2 formula that references
&#123;&#123;convoy_id&#125;&#125; or contains a drain step requires a target convoy: route it
with gc sling &lt;target&gt; &lt;bead&gt; --on &lt;formula&gt;, or attach it with gc formula
cook --attach. Formula slings to a pool (multi-session) target are rejected
unless the compiled root is Ready-visible — a v2 workflow root or a
root-only wisp. See docs/reference/specs/formula-spec-v2.md for the formula
format and contract details.

Examples:
  gc sling my-rig/claude BL-42              # route existing bead
  gc sling my-rig/claude "write a README"   # create bead from text, then route
  gc sling mayor code-review --formula      # instantiate formula, route its root
  echo "fix login" | gc sling mayor --stdin # read bead text from stdin

```
gc sling [target] <bead-or-formula-or-text> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `-n`, `--dry-run` | bool |  | show what would be done without executing |
| `--force` | bool |  | suppress warnings, allow cross-rig routing, allow formulas v2 workflow replacement, re-route a bead whose gc.routed_to names another agent, and for direct bead routes dispatch even if the bead does not resolve in the local store |
| `-f`, `--formula` | bool |  | treat argument as formula name |
| `--json` | bool |  | Output dispatch result in JSON format |
| `--merge` | string |  | merge strategy: direct, mr, or local |
| `--no-convoy` | bool |  | skip auto-convoy creation |
| `--no-formula` | bool |  | suppress default formula (route raw bead) |
| `--nudge` | bool |  | nudge target after routing |
| `--on` | string |  | attach wisp from formula to bead before routing |
| `--owned` | bool |  | mark auto-convoy as owned (skip auto-close) |
| `--reassign` | bool |  | clear any existing human assignee before routing (for human→pool handoff) |
| `--scope-kind` | string |  | logical workflow scope kind for formulas v2 launches |
| `--scope-ref` | string |  | logical workflow scope ref for formulas v2 launches |
| `--stdin` | bool |  | read bead text from stdin (first line = title, rest = description) |
| `-t`, `--title` | string |  | wisp root bead title (with --formula or --on) |
| `--var` | stringArray |  | variable substitution for formula (key=value, repeatable) |

## gc start

Start the city under the machine-wide supervisor.

Requires an existing city bootstrapped by "gc init". Fetches remote
packs as needed, registers the city with the machine-wide supervisor,
ensures the supervisor is running, and triggers immediate reconciliation.
Use "gc supervisor run" for foreground operation.

```
gc start [path|name] [flags]
```

**Example:**

```
gc start
gc start ~/my-city
gc start --dry-run
gc supervisor run
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--allow-supervisor-mismatch` | bool |  | start even when the running supervisor is a different gc installation than this binary |
| `-n`, `--dry-run` | bool |  | preview the agents that would start and the MCP config, skill links, and .gitignore entries gc would write, without starting or writing them |
| `--json` | bool |  | emit JSONL summary |
| `--no-auto-restart` | bool |  | detect supervisor binary drift but do not auto-restart; exits non-zero on drift |
| `--verbose` | bool |  | disable warning deduplication and print every supervisor warning |

## gc status

Shows a city-wide overview: controller state, suspension,
all agents with running status, rigs, and a summary count.

```
gc status [path|name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--format` | string |  | Output format: text or json |
| `--json` | bool |  | Output in JSON format |

## gc stop

Stop all agent sessions in the city with graceful shutdown.

Sends interrupt signals to running agents, waits for the configured
shutdown timeout, then force-kills any remaining sessions. Also stops
the Dolt server and cleans up orphan sessions. If a controller is
running, delegates shutdown to it.

If the city is registered with the machine-wide supervisor, stop also
unregisters it (equivalent to a following "gc unregister") — the city
will not be found by name or auto-started again until it is re-registered
with "gc register". Use "gc unregister" directly to remove a registration
without stopping sessions.

gc stop reports "City stopped." only when it could confirm that every
session stopped. If it could not list the runtime's sessions completely,
or could not check whether a session is still running, it names what it
could not verify, still stops every session it did see, and exits
non-zero; a supervisor registration is restored. When a controller
handled the stop, or gc stop itself stopped a registered city that no
controller served, gc stop lists the runtime afterwards: a session still
running, or a runtime that does not answer the listing in time (a wedged
server), is reported the same way. Resolve the reported error and run gc
stop again.

Use --timeout=DURATION to cap the wall-clock time gc stop will spend
before giving up; the default budgets configured session interrupt and
stop waves, the configured shutdown grace wait, and a second orphan
cleanup pass. If the cap fires while gc stop is itself stopping a
registered city that no controller served, the city is left unregistered
rather than restored, so the supervisor does not relaunch it under that
stop, and gc stop prints the command that finishes the stop: it names
the city by its path, since its name no longer resolves. Use --force to
skip the interrupt grace period and go straight to kill.

```
gc stop [path|name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--force` | bool |  | skip the interrupt grace period and force-kill all sessions immediately |
| `--json` | bool |  | emit JSONL summary |
| `--timeout` | duration | `0s` | wall-clock cap for the stop sequence (0 = derive from city config) |

## gc storage

Move this city's storage-class layout, and report on it.

These are operator commands. Nothing here runs on boot: a city whose
[storage.classes] name a binding it has not converged on refuses to start and
names the migrate command, because the source's writer set is something an
operator arranges rather than something a program can observe.

```
gc storage
```

| Subcommand | Description |
|------------|-------------|
| [gc storage migrate](#gc-storage-migrate) | Migrate this city's infrastructure classes onto their configured binding |
| [gc storage preflight](#gc-storage-preflight) | Report what the migration would refuse, without migrating (read-only) |
| [gc storage recover-stranded](#gc-storage-recover-stranded) | Copy stranded infrastructure beads from the work store into the converged binding |
| [gc storage remote-stage](#gc-storage-remote-stage) | Mark or unmark this directory as a remote stage of a controller's city |
| [gc storage repair-sequence](#gc-storage-repair-sequence) | Inspect or raise a SQLite bead store's id-sequence floor |
| [gc storage snapshot](#gc-storage-snapshot) | Snapshot this city's stores: the binding, the work store, the rigs |
| [gc storage split](#gc-storage-split) | Split an unsplit city: its infrastructure classes into a binding, its rigs' graph rows with them |
| [gc storage status](#gc-storage-status) | Report this city's storage-class layout (read-only) |
| [gc storage vouch-bd](#gc-storage-vouch-bd) | Walk a scope's bd and, if it matches a pinned gc bd inventory, vouch for it |

## gc storage migrate

Copy this city's infrastructure-class beads out of the work store and into
the binding [storage.classes] assigns them to, then clear the work store's
copies.

Every bead is copied with its id and its within-class dependency topology
preserved, proven field-equal against a closed and reopened destination, and
then recorded in a proven-copy manifest and a convergence marker. Nothing in
the work store changes before the marker, so a rollback before cutover is a
config edit with no data recovery step.

Past the marker the binding is the only authoritative copy, so the work
store's now-stale copies are cleared: each is written to a backup beside the
manifest (infra.retained-source.jsonl), the backup is re-read and proven equal
to the rows it records, and only then are the rows removed. A work bead whose
blocking dependency the binding has already satisfied is released; every other
cross-store edge is kept.

Run it again on a converged city to repair one that still holds its copies —
a city migrated by an earlier build, or a clear that was interrupted. Boot
refuses such a city and names this command.

--from-backup re-copies a binding whose database is gone from that backup
instead of from the work store, which no longer holds the slice.

--from-rigs moves each rig's graph and infrastructure beads (closed history,
wisps and steps included) out of the rig's own store and into the city
binding, keeping their ids and stamping each with gc.root_store_ref=rig:&lt;name&gt;;
a rig store then holds only work. It runs per rig (--rig narrows it), is
resumable at every step, and refuses, by bead and with the fix, the edge shapes
it cannot carry without a cross-store edge. It needs a converged city binding.

Last, on the converged binding, each open deliver-now unit the copy carried in
is re-lowered under the binding's id prefix: its derived interrupt is re-created
at the id a lowering there gives it, with its state, and the old row is closed
as a pointer to it, one all-or-nothing write per unit. A unit in flight or that
may have run, one with more than one open derived interrupt, and one whose id
there another row already holds are left as they are and named; their lanes run
each one as a unit by identity. A message not yet lowered, or whose unit is
over, is not a unit to move, and is not named. A city whose binding holds no
lowered deliver-now message skips the step and prints nothing for it. A step
that did not finish exits non-zero, and running this command again finishes it.

The move refuses while a writer can reach the source. This binary can prove the
absence of a controller and cannot prove the absence of anything else, so that
half is an explicit operator attestation.

--time-budget bounds the copy and the clear of --from-work and --from-backup;
the rig import does not check it, so it is refused there. The run checks it
between batches, never inside one, and when it is spent stops at the next
boundary and exits 75, naming the phase and how far it got. Running the same
command again continues: the copy keeps every row an earlier run copied that
still equals its source (the work store, or the backup), and the clear resumes
from the rows it had not yet removed. That holds for the re-copy of a binding
whose database is gone too: before it creates the database it writes a record
beside the marker (infra.recopying), and until its own marker lands the binding
stays unconverged, so boot refuses it and the same command resumes it, whether
the run paused, failed or was killed.

--to-work reverses the split. It takes a snapshot of the binding, the work
store and the rigs, pinned, then copies the binding's current rows back
(keeping their ids and edge payloads, and restoring each cross-store edge a
migration recorded) and proves each copy: a rig's imported rows into its
store, everything else into the work store. Then it removes [storage] from
city.toml (or restores the bytes from before the split), renames the split's
notes and records *.reverted-&lt;run&gt;, and archives the binding root the same
way. It refuses, naming each bead and the fix, an open cross-store gate, an
open row the binding minted for a rig's scope, an edge that would join two
open rows in different stores or hold an open row behind a blocker in another
store that has not released it (open, or closed with gc.work_outcome=blocked),
and an edge payload its destination cannot write. An explicit
session_reconciler = "v2" refuses too, unless --reconciler=legacy rewrites it
in the same edit. --dry-run prints the plan and every refusal and writes
nothing; it takes no lock and needs no --fleet-stopped, so it rehearses on a
live city.

--to-rigs --rig X returns rig X's imported rows to its store and keeps the
city split: the binding's copies go once the rig's are proven, and the rig
reads as awaiting import again.

Every row a reverse writes carries gc.infra_reversed_from, and until the
binding is changed (its archive, or a to-rigs clear) --abort-reverse removes
exactly those rows and puts back what the reverse changed. A reverse pauses on
--time-budget and continues on the next run, as the copy does; while one is
open, boot and the other storage commands refuse the city.

```
gc storage migrate [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--abandon-rig-store` | bool |  | with --from-rigs --rig X, record X's clear complete without its store, once the binding is proven to hold every row X's import recorded (for a rig store that is permanently gone) |
| `--abort-reverse` | bool |  | abandon an unfinished --to-work or --to-rigs: remove exactly the rows it wrote and put back what it changed |
| `--dry-run` | bool |  | with --to-work or --to-rigs, print what would move and every refusal, and write nothing (no lock, no --fleet-stopped: a live rehearsal) |
| `--fleet-stopped` | bool |  | attest that every writer that can reach this city's work store is stopped — not just its controller, which this command proves on its own |
| `--force` | stringArray |  | attest a named hazard (repeatable): remote-runtime (remote sessions refuse infrastructure-class commands until worker-site transport exists, and no remote host writes them to the work store) or shared-store:&lt;identity&gt; (this city is the single writer of a work store other registered cities also use). A bare --force refuses |
| `--from-backup` | bool |  | re-copy a binding whose database is gone from the retained-source backup |
| `--from-rigs` | bool |  | import each rig's graph and infrastructure beads into the city binding |
| `--from-work` | bool |  | migrate the infrastructure classes out of this city's work store |
| `--reconciler` | string |  | with --to-work, rewrite [daemon] session_reconciler to this value (legacy) in the same city.toml edit |
| `--rig` | stringSlice |  | with --from-rigs, import only this rig; with --to-rigs, return this rig (repeatable) |
| `--time-budget` | duration | `30m0s` | stop the copy or the clear at the next batch boundary once this much time has passed, exit 75, and continue on the next run (0: no budget) |
| `--to-rigs` | bool |  | with --rig X, return rig X's imported rows from the binding to its store and keep the city split |
| `--to-work` | bool |  | reverse the split: copy the binding's current rows back into the work and rig stores, prove them, and retire [storage] and the binding |

## gc storage preflight

Run every check gc storage migrate --from-work runs and report what it
finds — without copying anything, creating anything, taking the migration guard
or any controller lock, or publishing any event.

This is for deciding whether the window you are about to take will be spent
migrating or spent reading a refusal. It runs against a LIVE city, so what
stopping the city ends is reported rather than refused, because stopping it is
the next thing you were going to do anyway: a controller serving this city (by
PID), the city's registration with the supervisor, its running sessions, and,
under a shared-store attestation, the other cities on the store, whose
controller locks the migration takes.

Pass the --force attestations you will pass to the migration. What they
lift there is lifted here, and the command this prints for the window carries
them.

It resolves its destination from [storage.classes], so it has nothing to check
until that section names a binding. On a city with no infrastructure split it
reports exactly that and exits non-zero — author the split first.

It starts no bead-store provider: on a city whose provider is down, or with
a proxied server stopped, it says so and what lets a later run read, runs every
check that reads no store, skips each that reads one, and exits non-zero.

It names every check that would refuse, not only the first: a check that
blocks does not stop the report, and a check that depends on one that blocked
is printed as [SKIP] with the check it needs.

It exits non-zero when the migration would refuse for a reason you have to go
and fix first. That is a different question from gc storage status,
which exits non-zero whenever the city is not yet serving from its binding — the
ordinary state of every city with a cutover still ahead of it.

One condition is never checked here, because no process can check it:
--fleet-stopped attests that every writer that can reach this city's work store is stopped — not just its controller, which this command proves on its own.

--split rehearses the split itself on a city with no [storage]: it
evaluates the city as if the default split block were written (work on the
work store; graph, sessions, messaging, orders and nudges on one sqlite-beads
binding at .gc/store), writing nothing. It adds the session reconciler the
city would resolve to, the source lane the migration's window would open,
the id floor, and ESTIMATES of the time the copy and the clear take, the disk
they need, and how many times --time-budget would pause the run. The
estimates come from the row and edge counts read here and from rates measured
on a loaded host, both printed with them. It starts no bead-store provider: on
a city whose provider is down, or with a proxied server stopped, it reports
that and what lets a later run read, runs every check that reads no store,
and skips each that reads one. A
suspended rig or city is left stopped; a proxied server that retired on its
idle timeout while the city's controller runs is read, as gc doctor reads it,
which restarts it as any bd read would. Reading a binding already there (a
city with a convergence marker, which it refuses) opens it read-only, which
may leave the -wal and -shm sidecars SQLite needs for the read beside a
quiescent binding; nothing else is written.

```
gc storage preflight [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--force` | stringArray |  | attest a named hazard (repeatable): remote-runtime (remote sessions refuse infrastructure-class commands until worker-site transport exists, and no remote host writes them to the work store) or shared-store:&lt;identity&gt; (this city is the single writer of a work store other registered cities also use). A bare --force refuses |
| `--split` | bool |  | rehearse the split of a city with no [storage], as if the default split block were written (writes nothing) |
| `--time-budget` | duration | `30m0s` | with --split: the migration's --time-budget, to estimate how many times it would pause |

## gc storage recover-stranded

Copy the infrastructure beads a converged city's proven copy never carried
out of the retained work store and into the binding that is already serving.

This is the recovery the stranded-write refusal names. Unless you name a row
with --replace-binding-row or --drop-work-row (below), it is additive: it
moves only ids the binding does not hold and the proven-copy manifest does not
record, it deletes nothing from either store, and it extends the manifest only
after every moved bead has been proven equal against a closed and reopened
destination. A bead whose class it cannot state is named and left where it is.

It refuses on a city that has NOT converged — the whole copy is still owed
there, and `gc storage migrate --from-work` is what owes it. It is not that
command run twice: the migration is one-shot on purpose, and forcing it to
re-copy would re-import a serving binding from a source that no longer holds
what the binding does.

The recovered beads stay in the work store until the migration is run again,
which clears them exactly as it clears the cutover's own copies.

A stranded row that only its metadata makes infrastructure (typically
gc.root_bead_id on a task or bug: a work-shaped row) is NOT moved by
default, --dry-run included: carrying ordinary work into the binding hands
it to a workflow's ownership, out of every work reader's sight. Such rows
are listed apart, each with its in-place repair, for example
`gc bd update &lt;id&gt; --unset-metadata gc.root_bead_id`. If the row is
ordinary work that names its workflow as a reference, run that on the running
city; if it really is a workflow step an unfenced writer created, run this
again with --move &lt;id&gt; (repeatable) to copy it into the binding. A run that
leaves one behind exits 1: the city is still stranded. --move naming a
stranded row that is not work-shaped (it moves anyway) or an id that is not
stranded is refused, and nothing is written. This applies only to rows the
proven-copy manifest does not list: a row it lists by id alone (below) is
handled as that paragraph says, whatever its metadata.

A manifest written by an older build may list a work-store row by id alone,
with nothing that says whether it is the bead the copy carried: no time
bounds the entry, the row carries no created_at, or the row is younger than
the manifest, which an older recover-stranded extended with the id of every
row it carried. When the binding no longer holds such a row, a closed one is
moved. One that is not closed is refused and shown (status, type,
timestamps, title): nothing here can tell whether the binding collected the
bead the copy carried or never received it. Decide per id with --move &lt;id&gt;
(copy it in as it is) or --record-carried &lt;id&gt; (record it as carried; the
clear then deletes its work-store row, and the clear's backup keeps it).
Both also accept closed rows. --dry-run and --dump show these rows without
writing, and naming an already-resolved id again is a no-op.

A work-store row can also reuse an id the binding still holds for a
different bead: the work store minted the id again after the copy carried
the original. No copy can carry it under that id, so it is named and left
unrecorded until you decide per id: --replace-binding-row &lt;id&gt; (the
work-store row replaces the binding's) or --drop-work-row &lt;id&gt; (the
work-store row is removed and the binding's stays). These are the only
choices that remove a row, and each first backs up the row it removes, with
every edge touching it, to infra.recover-choices.jsonl at the binding root.
--dry-run shows both rows of each such id.

--purge-type message is the other answer for stranded mail nobody will read:
instead of copying, it backs up and then deletes every row the containment
check calls stranded whose type is message and that classifies as messaging.
It selects by that check, never by manifest id, because bd reuses short wisp
ids. --dry-run lists the count, id range, dates and titles and writes
nothing; the delete needs --fleet-stopped and --confirm-purge. Every row, with
its metadata, labels and edges, is first written to a timestamped
infra.purged-stranded-&lt;time&gt;.jsonl at the binding root and proven from disk;
the run is recorded in infra.purged-stranded.jsonl, and a run interrupted
after the backup resumes from it (--abandon-purge closes one whose rows and
edges were put back by hand). The delete must also name what the dry run
showed: --expect-count &lt;n&gt;, and --expect-digest &lt;digest&gt;. A row the binding
holds as the same bead is never deleted, and stranded rows of other types or
classes are left where they are: recover them once the mail is purged, or the
copy carries the mail too. --restore-purge &lt;backup&gt; puts a purge's rows and
edges back into the work store, where they are stranded again; an edge whose
far end is gone, or is a different bead now, is left out and named. A restore
that stops partway leaves its run interrupted. While a run is interrupted,
--restore-purge restores only that run's backup, and the copy and the per-id
answers above refuse until the run is finished, restored or closed.

```
gc storage recover-stranded [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--abandon-purge` | bool |  | with --purge-type: close an interrupted purge whose rows and edges were all put back by hand (refused while any is missing) |
| `--confirm-purge` | bool |  | with --purge-type: confirm the delete (without it the run lists the rows and deletes nothing) |
| `--drop-work-row` | stringSlice |  | for a work-store row whose id the binding holds for a different bead: back up and remove the work-store row, keeping the binding's (repeatable, comma-separated) |
| `--dry-run` | bool |  | report the gap and write the dump without touching the binding or the manifest |
| `--dump` | string |  | write every stranded bead and its source dep edges to this JSON file before any write |
| `--expect-count` | int | `-1` | with --confirm-purge: the number of rows the dry run listed; the delete refuses when the count differs (required) |
| `--expect-digest` | string |  | with --confirm-purge: the selection digest the dry run printed; the delete refuses when the selection differs (required) |
| `--fleet-stopped` | bool |  | attest that every writer that can reach this city's work store is stopped — not just its controller, which this command proves on its own |
| `--force` | stringArray |  | attest a named hazard (repeatable): remote-runtime (remote sessions refuse infrastructure-class commands until worker-site transport exists, and no remote host writes them to the work store) or shared-store:&lt;identity&gt; (this city is the single writer of a work store other registered cities also use). A bare --force refuses |
| `--from-work` | bool |  | recover the stranded infrastructure beads out of this city's work store |
| `--move` | stringSlice |  | copy this stranded row into the binding: a work-shaped row (only its metadata makes it infrastructure; not moved by default), or a work-store row the manifest lists by id alone and the binding no longer holds (required for one that is not closed; a closed one is moved by default) (repeatable, comma-separated) |
| `--purge-type` | string |  | instead of copying, back up and then DELETE every stranded work-store row of this type (only "message"): the rows the containment check calls stranded that are also message-class; --dry-run lists them |
| `--record-carried` | stringSlice |  | for a work-store row the manifest lists by id alone and the binding no longer holds: record it as the bead the copy carried, so the clear deletes its work-store row (the backup keeps it); accepted for closed rows too (repeatable, comma-separated) |
| `--replace-binding-row` | stringSlice |  | for a work-store row whose id the binding holds for a different bead: back up and remove the binding's row, then copy the work-store row in under the id (repeatable, comma-separated) |
| `--restore-purge` | string |  | put the rows of this purge backup (infra.purged-stranded-&lt;time&gt;.jsonl) back into the work store with their edges; they are stranded again afterwards |

## gc storage remote-stage

A remote stage is a copy of a city on a host that runs sessions for a
controller elsewhere (a K8S pod, an SSH host). On a remote stage of a split
city every infrastructure class refuses, naming the controller's city, and no
local binding is ever created. K8S pods are marked automatically; mark an SSH
host's city directory with this command.

```
gc storage remote-stage
```

| Subcommand | Description |
|------------|-------------|
| [gc storage remote-stage mark](#gc-storage-remote-stage-mark) | Record this directory as a remote stage of the controller's city |
| [gc storage remote-stage unmark](#gc-storage-remote-stage-unmark) | Remove this directory's remote-stage record |

## gc storage remote-stage mark

Record this directory as a remote stage of the controller's city

```
gc storage remote-stage mark [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--controller` | string |  | the controller's city path |
| `--name` | string |  | the controller's city name (default: this city's workspace name) |

## gc storage remote-stage unmark

Remove this directory's remote-stage record

```
gc storage remote-stage unmark
```

## gc storage repair-sequence

Inspect or raise the persisted id-sequence floor of a SQLite bead store.

Without --floor this is read-only: it reports the persisted floor and the
highest auto-minted id the store still holds, and whether minting is refused
because a negative "&lt;prefix&gt;--&lt;n&gt;" id ranks above the floor.

A negative id above the floor usually means an older build wrapped the
sequence past 9223372036854775807. It can also come from a copy or import that
pinned "&lt;prefix&gt;--&lt;n&gt;" ids into a store that never wrapped. If those rows are
stray duplicates, do not raise the floor: delete every "&lt;prefix&gt;--&lt;n&gt;" row
above the floor, not only the one the report names, and reopen the store
(restart the processes serving it), and minting resumes in the positive range.
Deleting destroys those beads, so if any of them is a real bead, raise the
floor instead.

With --floor=N it persists N as the floor, so the next auto id is N+1. Pick N
at or above the highest id EVER issued under the prefix — deleted beads are no
longer in the store, so derive it from the event log and dispatcher traces. The
command refuses to lower the persisted floor and refuses N below the highest
auto id present.

Ids are ordered 1 &lt; ... &lt; 9223372036854775807 &lt; -9223372036854775808 &lt; ... &lt; -1.
On a store an older build wrapped, the positive range is spent: pass a NEGATIVE
floor above every "&lt;prefix&gt;--&lt;n&gt;" id ever issued, and allocation continues
upward toward -1 without re-entering the positive range. That cannot be
undone. Builds without this fix refuse to open a store whose floor is negative.

Before repairing a wrapped store, stop every process serving it that runs a
build without this fix, so none keeps minting wrapped ids past the floor you
pick. After a floor raise, processes on this build need no restart: one that
refuses to mint resumes at its next mint once the floor covers the store.

The store defaults to this city's SQLite infrastructure binding; --dir names
any other store directory (the directory holding beads.sqlite).

With --id-floor it raises the city WORK store's bd id floor instead: it sets
min_hash_length one past the longest hash suffix among the ids the city's
copy manifest records as carried into the binding (those of the work store's
own prefix whose suffix bd could have minted: base36, 3 to 8 characters), and
max_hash_length with it when needed, so bd does not mint a carried id again
after the clear removed it: every id it mints has a longer suffix than any
carried one. Neither is set above 8, the longest suffix bd mints, so where a
carried suffix already has 8 characters a new 8-character id only rarely
could repeat one. It never lowers either setting, with one exception: one
above 8 (an earlier import may have set both higher) is brought down to 8,
since bd mints nothing longer and a hosted bd serve only pads ids to it. A
second run changes nothing. It holds the controller lock and refuses while
the city runs, like every writing storage verb. A file store needs no floor
and a generic exec store cannot take one; both are reported and skipped. On a
hosted bd store that refuses the write it names the value to set out of
band. --id-floor takes no --floor, --dir or --prefix.

```
gc storage repair-sequence [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--dir` | string |  | store directory holding beads.sqlite (default: this city's SQLite infrastructure binding) |
| `--floor` | string |  | new floor (int64, may be negative); omit to only report |
| `--id-floor` | bool |  | raise the city work store's bd min_hash_length past every id the copy carried into the binding (not with --floor, --dir or --prefix) |
| `--prefix` | string | `gcg` | auto-id prefix whose sequence to inspect or repair |

## gc storage snapshot

Write a snapshot of this city's stores into a new directory &lt;to&gt;/&lt;id&gt;/.

Each store gets an exact copy where its kind has one and, always, a JSONL of
every row with its edges and their payloads:

  binding (SQLite)   VACUUM INTO, then PRAGMA integrity_check on the copy
  managed Dolt       the server's data directory, copied with the server
                     stopped, when this run started the server; else a Dolt
                     tag of HEAD (wisps, in dolt_ignore'd tables, are not in
                     a tag; the JSONL holds them)
  other native Dolt  a Dolt tag of HEAD
  bd CLI, hosted bd  bd export --all
  file               a copy of the file
  generic exec       the JSONL alone

The JSONL is a record, not yet a restore source: no tool imports it.

A managed Dolt's data directory is copied whole, empty directories
included. The copy is refused before the server stops when it would leave
less than the managed Dolt's critical floor (GC_DOLT_MIN_FREE_BYTES) free
where it lands.

--work also records city.toml and the city's storage records (the id-floor
file, the served-binding and cleared notes), so a snapshot taken before the
split is a way back to the whole city: gc storage snapshot restore &lt;id&gt;
--city puts it back.

The copy of a managed Dolt's data directory holds every database the server
serves. --work refuses, before it starts or stops anything, when a rig keeps
its store there and --rigs is not passed: the snapshot would record no store
for that database, and --city would refuse it. A database no store of the city keeps
(gc's probe database, a removed rig's) is named in a note: --city puts it back
as the copy holds it, unproven.

manifest.json records the stores, their row and edge counts, each file's
sha256, the gc version, the work store's identity, and the binding root's
records. It is written last, after every file is re-read and proven, so a
directory without one is an interrupted snapshot, never a complete one.

--binding alone runs against a live city: it only reads. --work and --rigs
need the city stopped and --fleet-stopped, and run in the maintenance window.
Every snapshot refuses while a migration, a re-copy, a rig import or a restore
holds the city.

--keep N keeps the newest N of this city's snapshots in &lt;to&gt; (this one always
among them, and a pinned one never counted or removed) and removes the rest of
this city's. Snapshots of another city or work store sharing &lt;to&gt; are left
alone. --verify ID re-reads a snapshot and proves it against its manifest.

```
gc storage snapshot [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--binding` | bool |  | snapshot the infrastructure binding (live; read-only) |
| `--fleet-stopped` | bool |  | attest that every writer that can reach this city's work store is stopped — not just its controller, which this command proves on its own |
| `--force` | stringArray |  | attest a named hazard (repeatable): remote-runtime (remote sessions refuse infrastructure-class commands until worker-site transport exists, and no remote host writes them to the work store) or shared-store:&lt;identity&gt; (this city is the single writer of a work store other registered cities also use). A bare --force refuses |
| `--if-bound` | bool |  | with --binding alone: on a city with no binding, do nothing and exit 0 (the binding-snapshot order) |
| `--keep` | int | `2` | keep the newest N of this city's snapshots in --to, this one included, and remove the rest of this city's (at least 1); other cities' snapshots there are left alone |
| `--rigs` | bool |  | snapshot every rig's store (needs --fleet-stopped) |
| `--to` | string |  | directory to write snapshots into (default &lt;city&gt;/.gc/snapshots) |
| `--verify` | string |  | re-read snapshot ID in --to and prove it against its manifest, writing nothing |
| `--work` | bool |  | snapshot the city's work store (needs --fleet-stopped) |

| Subcommand | Description |
|------------|-------------|
| [gc storage snapshot restore](#gc-storage-snapshot-restore) | Restore the binding, or the whole city, from a snapshot (city stopped) |

## gc storage snapshot restore

Put snapshot &lt;id&gt;'s binding database back in place of the live one.

It refuses a snapshot of another work store, and one taken before the
binding's records changed (a migration, a recovery or a rig import since; a
rig marked clean since, or a marker that only gained its identity line, is
compatible): the database is only half of a binding, and the records beside
it are not restored. It refuses, too, while the live binding holds rows a rig
import carried in since the snapshot that neither the snapshot nor that rig's
own store holds. It reads the rig's store for them, starting the city's
bead-store provider for the read when it is stopped. A live binding too
damaged to read is restored over, with a warning that its rig imports went
unchecked.

The snapshot is proven against its manifest first, then installed under the
controller lock with the city stopped, in WAL mode, with the id floor raised
past every id the replaced database held. The database it replaces, with its
-wal, -shm and -journal, is kept beside it as *.pre-restore-&lt;ts&gt;. The
installed database is a whole binding, so it also replaces a re-copy that
never finished, and removes that re-copy's record (infra.recopying).

From the moment it starts copying until it finishes, the binding counts as
stale (infra.restoring beside it): every gc that boots refuses it and names
this command. A refusal before the live database moves changes nothing. A
restore interrupted after that holds the city stale until you run it again.

--city puts the whole city back as a snapshot taken with --work found it:
every store the snapshot holds from its exact copy (a file store's file, or
the managed Dolt's data directory, copied with the server stopped), then the
city's storage records (.gc/min-gc-version, the served-binding and cleared
notes), then city.toml; and, when the snapshot holds no binding, it moves the
binding root aside, so the city serves from its work store alone again. Take
that snapshot before the split: gc storage snapshot --work --rigs
--fleet-stopped, before [storage] is added (gc storage preflight --split names
it). It refuses before it moves anything: a snapshot of another work store,
one that records no city, a store whose copy restores nothing exactly (a Dolt
tag, a bd export, no copy), a snapshot that holds a binding (restore that
with --binding), a snapshot of a split city (one that records a
served-binding or cleared note), a city.toml that, with the city's include
fragments as they are now, still routes a class off the work store, a copy of
the managed Dolt's data directory holding a database a rig of this city keeps
its store in that the snapshot records no store for, a rig imported since the
snapshot whose store the snapshot does not hold, a store it replaces that
another registered city also uses (the work store, a rig's, or any other
database of the managed Dolt's data directory; it replaces a store whole, so
no --force=shared-store:&lt;identity&gt; lifts this, and it refuses that
attestation), a live controller, a running managed Dolt, too little disk for
the data directory's copy, or a reverse migration in progress. Any other
database the copy holds (gc's probe database, a removed rig's) is put back as
the copy holds it and named unproven. Every file it replaces is kept beside it
as *.pre-restore-&lt;ts&gt;; city.toml is copied aside, so it is never missing. Its
journal, .gc/storage-city-restore.json, holds gc start and every other writing
storage command until the restore ends, and keeps the snapshot pinned until
then; run again, it finishes an interrupted restore.

Last, it reads each restored store back and proves its rows equal to the
snapshot's JSONL. A row the JSONL dates after the store's copy and before
the JSONL read (each to the second) was written during the snapshot: it is
reported, with where its later content is kept, and passes. Any other
difference fails the proof, and the city stays held: resolve it and run the
restore again, or pass --accept-unproven to end the restore anyway, which
records what the proof failed on in the journal and, entry by entry, in
.gc/storage-attestations.log, keeps every file the restore replaced, and
releases the city.

```
gc storage snapshot restore <id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--accept-unproven` | bool |  | with --city: end an unfinished city restore whose every file is back and whose proof fails, recording what the proof failed on |
| `--binding` | bool |  | restore the infrastructure binding |
| `--city` | bool |  | restore the whole city from a snapshot taken with --work: its stores, storage records and city.toml |
| `--fleet-stopped` | bool |  | attest that every writer that can reach this city's work store is stopped — not just its controller, which this command proves on its own |
| `--force` | stringArray |  | attest a named hazard (repeatable): remote-runtime (remote sessions refuse infrastructure-class commands until worker-site transport exists, and no remote host writes them to the work store) or shared-store:&lt;identity&gt; (this city is the single writer of a work store other registered cities also use). A bare --force refuses |
| `--to` | string |  | directory the snapshot is in (default &lt;city&gt;/.gc/snapshots) |

## gc storage split

Split this city, in one command, the way the runbook does it by hand.

With the city stopped (gc stop) it takes the controller lock and the
maintenance window, rehearses the split (gc storage preflight --split) and
refuses on any block, a gc on the session PATH older than the version floor
the split leaves among them, then: snapshots the work store and the rigs
(pinned), runs legacy's demand-migration repairs when the split city runs the
v2 reconciler, appends the [storage] block to city.toml and writes
.gc/min-gc-version, migrates the city's infrastructure classes into the
binding (gc storage migrate --from-work), imports every rig (--from-rigs), and
checks the result (gc storage status, the storage-split doctor check).

It records each step in .gc/storage-split.journal.json, with city.toml's
bytes from before the split, which gc storage migrate --to-work restores.
Run it again, with the --force attestations it was started with, to continue
a split that stopped: on its time budget (exit 75), on a rig the import
refused, or killed. A split stopped before it wrote city.toml starts over.

--abandon backs out a split stopped before the city's copy converged: city.toml
gets its bytes from before the split back (or [storage] removed, if it changed
since), the half-copied binding rows are deleted, and the version floor is put
back as it was before the split (removed if there was none). A split stopped
before it wrote city.toml only has its journal closed and its snapshot
unpinned. Past the convergence marker the way back is gc storage migrate
--to-work, which keeps every bead written to the binding since; once it has
reversed a split that stopped, --abandon only closes the split's journal and
unpins its snapshot.

--dry-run is gc storage preflight --split.

```
gc storage split [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--abandon` | bool |  | back out a split stopped before the city's copy converged, or close one a reverse undid |
| `--dry-run` | bool |  | rehearse the split (gc storage preflight --split): no lock, nothing written |
| `--fleet-stopped` | bool |  | attest that every writer that can reach this city's work store is stopped — not just its controller, which this command proves on its own |
| `--force` | stringArray |  | attest a named hazard (repeatable): remote-runtime (remote sessions refuse infrastructure-class commands until worker-site transport exists, and no remote host writes them to the work store) or shared-store:&lt;identity&gt; (this city is the single writer of a work store other registered cities also use). A bare --force refuses |
| `--time-budget` | duration | `30m0s` | stop the city's copy or clear at the next batch boundary once this much time has passed, exit 75, and continue on the next run (0: no budget) |

## gc storage status

Report which binding serves each storage class, whether this city has
converged onto it, and what the retained source and the binding each hold.

This path is read-only against a LIVE city: it creates no directory, database,
write-ahead log, shared-memory index, schema, marker or manifest. It does not
open the binding's engine unless that database already exists, because opening
it would create the very database the report is being asked about.

It exits non-zero when the city is configured for a binding it has not
converged on, so a deployment script can gate on it. That is the ordinary state
of every city with a cutover still ahead of it, and it is NOT a fault report: a
non-zero status here says the migration has not run, not that it would fail. To
find out whether it would fail, run `gc storage preflight`, which rehearses
every check the migration makes without migrating.

```
gc storage status
```

## gc storage vouch-bd

On a split city, gc bd judges commands only for a bd binary whose command
tree matches a pinned gc bd inventory. It walks each new binary's --help tree
once and caches the verdict. This command walks the city's bd (or a rig's, with
--rig) for real and, only if the tree matches, records a vouch for that binary
by path and bytes (sha256) in .gc/bd-inventory-vouch.json, so gc bd admits it without
walking it again. A binary whose tree matches no inventory is refused and
nothing is written. city.toml is never edited.

The vouch is a convenience, not a security boundary: gc doctor re-walks
binaries and reports a mismatch, and the first admission by a vouch in each
gc process records a gc_bd.vouch_used event. A gc whose pinned inventories
differ from the ones the vouch was written under ignores it and walks the
binary again.

With --override, it records an operator override instead, in
.gc/bd-inventory-override.json, for a bd build that gc cannot admit but that
is a later OSS build of a supported pinned series (at or above that series'
pin), built with gc's own cobra and pflag. --sha256 must be the full digest of
the binary gc runs for the scope. gc bd then admits that exact build against
the series' pin and also refuses every command and flag it changed (the
quarantine, recomputed at every admission). --dry-run prints that quarantine
and the reasons and writes no record and no event. An override is written only from a
terminal, never from an agent session. gc doctor warns about every override.
Removing the entry revokes it; a bd with other bytes at that path is not
covered.

```
gc storage vouch-bd [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--dry-run` | bool |  | with --override: print what gc bd would refuse on the build, and write no record and no event |
| `--note` | string |  | with --override: a note recorded with the override, which gc doctor shows |
| `--override` | bool |  | record an operator override for a later build of a pinned series gc cannot admit (needs --sha256; from a terminal only) |
| `--rig` | string |  | vouch for this rig's bd instead of the city's |
| `--sha256` | string |  | with --override: the full sha256 of the bd binary gc runs for the scope |

## gc supervisor

Manage the machine-wide supervisor.

The supervisor manages all registered cities from a single process,
hosting a unified API server. Use "gc init", "gc start", or "gc register"
to add cities.

```
gc supervisor
```

| Subcommand | Description |
|------------|-------------|
| [gc supervisor install](#gc-supervisor-install) | Install the supervisor as a platform service |
| [gc supervisor logs](#gc-supervisor-logs) | Tail the supervisor log file |
| [gc supervisor reload](#gc-supervisor-reload) | Trigger immediate reconciliation of all cities |
| [gc supervisor run](#gc-supervisor-run) | Run the machine-wide supervisor in the foreground |
| [gc supervisor start](#gc-supervisor-start) | Start the machine-wide supervisor in the background |
| [gc supervisor status](#gc-supervisor-status) | Check if the supervisor is running |
| [gc supervisor stop](#gc-supervisor-stop) | Stop the machine-wide supervisor |
| [gc supervisor uninstall](#gc-supervisor-uninstall) | Remove the platform service |

## gc supervisor install

Install the machine-wide supervisor as a platform service that
starts on login.

```
gc supervisor install [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--force` | bool |  | overwrite an existing service unit even if it references a different gc binary |

## gc supervisor logs

Tail the machine-wide supervisor log file.

Shows recent log output from background and service-managed supervisor runs.

When GC_SUPERVISOR_LOG_TEE=0 is set in this shell, the supervisor may be
writing only to the service manager's log: an existing log file is still
tailed (with a staleness warning), and when the file is absent the command
points at the service manager's log instead.

```
gc supervisor logs [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `-f`, `--follow` | bool |  | follow log output |
| `-n`, `--lines` | int | `50` | number of lines to show |

## gc supervisor reload

Send a reload signal to the running supervisor, causing it to
immediately re-read the registry and reconcile all cities. Use this
after killing a child process to force the supervisor to detect the
change and restart it without waiting for the next patrol tick.

The reload also re-reads write_auth_verify_key from supervisor.toml and
swaps the write-auth verifying keys in place, so a key can be enrolled,
rotated, or revoked without a restart. The command prints the key ids
the reload added, removed, or replaced, and exits 1 when the supervisor
refused the new key list and kept the current keys. Other
supervisor.toml settings, read_auth_verify_key included, take effect
only when the supervisor restarts.

```
gc supervisor reload [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL summary |

## gc supervisor run

Run the machine-wide supervisor in the foreground.

This is the canonical long-running control loop. It reads ~/.gc/cities.toml
for registered cities, manages them from one process, and hosts the shared
API server.

Output is teed into ~/.gc/supervisor.log so 'gc supervisor logs' works
regardless of how the supervisor was invoked. Set GC_SUPERVISOR_LOG_TEE=0
in the supervisor's environment to disable the tee when the service manager
already captures output (e.g. a hand-managed systemd unit with
StandardOutput=journal).

```
gc supervisor run
```

## gc supervisor start

Start the machine-wide supervisor in the background.

This forks "gc supervisor run", verifies it became ready, and returns.

```
gc supervisor start [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL summary |

## gc supervisor status

Check if the supervisor is running

```
gc supervisor status [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON |

## gc supervisor stop

Stop the running machine-wide supervisor and all its cities.

By default, returns as soon as the supervisor acknowledges the stop
request — shutdown continues asynchronously. Pass --wait to block
until the supervisor process has exited and released its
single-instance lock, which is what most callers that need
deterministic cleanup want (e.g., integration tests that then expect
to remove temp directories without racing against lingering
supervisor / controller subprocesses, or a 'gc supervisor start'
right after the stop). --wait waits for the control socket to stop
answering and then for the process to exit, within --wait-timeout,
except that the process always gets at least 10s after its socket
closes to finish shutting down. A supervisor process this host
cannot see (one in another PID namespace) is waited for only until
its socket stops answering.

Stopping the supervisor also stops the platform service that manages
it, and stop exits non-zero when that fails; with --wait, gc further
verifies on macOS that the launchd job is really gone before
returning, sharing the same --wait-timeout deadline, and fails when
it cannot confirm that. An operator stop also
disables the launchd job, so it will not come back at the next login
until 'gc supervisor install' — or 'gc start', which routes through
install — re-enables it.

When GC_SUPERVISOR_SYSTEMD_UNIT is set, stop is delegated to
'systemctl [--user] stop &lt;unit&gt;' instead of the control-socket stop.
The systemctl invocation is synchronous and bounded by --wait-timeout
whether or not --wait is set, gc then verifies a previously-running
supervisor actually exited (failing with its PID when the unit does
not manage it), and stop with nothing running still exits 1.

```
gc supervisor stop [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL summary |
| `--wait` | bool |  | Wait for the supervisor to finish stopping all managed cities and for its process to exit before returning |
| `--wait-timeout` | duration | `30s` | Maximum time to wait when --wait is set, except that the supervisor process gets at least 10s to exit after its socket closes (in delegated mode, bounds the synchronous systemctl stop regardless of --wait) |

## gc supervisor uninstall

Remove the platform service and stop the machine-wide supervisor.

On systemd, uninstall refuses to remove an active unit when the supervisor
control socket is unavailable. Start the supervisor first so it can re-adopt
preserved sessions, then retry uninstall.

```
gc supervisor uninstall
```

## gc suspend

Suspends the city by recording an explicit "suspended" preference
in .gc/runtime/suspension-state.json (per-clone runtime state, not
committed).

This inherits downward — when the city is suspended, all agents are
effectively suspended regardless of their individual suspended fields.
The reconciler won't spawn agents, gc hook/prime return empty.

Use "gc resume" to restore.

```
gc suspend [path|name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL summary |

## gc trace

Inspect and control the session reconciler trace stream.

Trace state is persisted locally under .gc/runtime/session-reconciler-trace
and can be managed even when the controller is offline.

```
gc trace
```

| Subcommand | Description |
|------------|-------------|
| [gc trace cycle](#gc-trace-cycle) | Show a cycle by tick id |
| [gc trace reasons](#gc-trace-reasons) | Show reason codes observed in trace records |
| [gc trace show](#gc-trace-show) | Show trace records |
| [gc trace start](#gc-trace-start) | Start or extend tracing for a template |
| [gc trace status](#gc-trace-status) | Show trace arms and stream state |
| [gc trace stop](#gc-trace-stop) | Stop tracing for a template |
| [gc trace tail](#gc-trace-tail) | Follow trace records |

## gc trace cycle

Show a cycle by tick id

```
gc trace cycle [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--tick` | string |  | tick id to display |

## gc trace reasons

Show reason codes observed in trace records

```
gc trace reasons [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--since` | string |  | show reasons since duration ago |
| `--template` | string |  | exact normalized template selector |

## gc trace show

Show trace records

```
gc trace show [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON result |
| `--reason` | string |  | filter by reason code |
| `--since` | string |  | show records since duration ago |
| `--template` | string |  | exact normalized template selector |
| `--tick` | string |  | filter by tick id |
| `--trace-id` | string |  | filter by trace id |
| `--type` | string |  | filter by record type |

## gc trace start

Start or extend tracing for a template

```
gc trace start [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--auto` | bool |  | mark the arm as auto-triggered |
| `--for` | string | `15m` | trace arm duration (e.g. 15m) |
| `--level` | string | `detail` | trace level: baseline or detail |
| `--template` | string |  | exact normalized template selector |

## gc trace status

Show trace arms and stream state

```
gc trace status [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON result |

## gc trace stop

Stop tracing for a template

```
gc trace stop [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--all` | bool |  | remove both manual and auto arms |
| `--template` | string |  | exact normalized template selector |

## gc trace tail

Follow trace records

```
gc trace tail [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--since` | string |  | follow from duration ago |
| `--template` | string |  | exact normalized template selector |

## gc unregister

Remove a city from the machine-wide supervisor registry.

The argument may be a path to a city directory or a registered city name (as
shown by 'gc cities'); a name is resolved against the supervisor registry. An
existing local city directory of the same name takes precedence over a
registration; if a local city directory and a different registration both
exist, the name is reported as ambiguous.
If no argument is given, unregisters the current city (discovered from cwd).
If the supervisor is running, it immediately stops managing the city. Unlike
'gc register' (which is idempotent), this errors when the resolved path is not
a registered city, so it is not a silent no-op on an unknown target.

```
gc unregister [path|name] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSONL summary |

## gc version

Print the gc version string.

Use --long to include git commit and build date metadata.

```
gc version [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON summary |
| `-l`, `--long` | bool |  | Include git commit and build date metadata |

## gc wait

Inspect and manage durable session waits

```
gc wait
```

| Subcommand | Description |
|------------|-------------|
| [gc wait cancel](#gc-wait-cancel) | Cancel a wait |
| [gc wait inspect](#gc-wait-inspect) | Show details for a wait |
| [gc wait list](#gc-wait-list) | List durable waits |
| [gc wait ready](#gc-wait-ready) | Manually mark a wait ready |

## gc wait cancel

Cancel a wait

```
gc wait cancel <wait-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSONL format |

## gc wait inspect

Show details for a wait

```
gc wait inspect <wait-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON |

## gc wait list

List durable waits

```
gc wait list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | emit JSON |
| `--session` | string |  | filter by session ID |
| `--state` | string |  | filter by wait state |

## gc wait ready

Manually mark a wait ready

```
gc wait ready <wait-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool |  | Output in JSONL format |

## gc whoami

Show the authenticated hosted Gas City account

```
gc whoami [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--at` | string |  | service base URL; defaults to GC_SERVICE_URL, the stored default, then https://gascity.com |
| `--token` | string |  | API token to check; defaults to GC_SERVICE_TOKEN or the stored login |

## gc worktree

Ensure or verify agent workspace worktrees.

gc worktree is the single transactional owner for workspace provisioning.
Postconditions: the path is a direct child of the configured per-rig root and
the root of a worktree of the given repository, with the bead's uniquely named
branch checked out on an attached HEAD (never detached). Durable provenance is
stored in the worktree's private git directory and returned as JSON so callers
can atomically publish the same evidence on the bead. A new branch is created
from --base, resolved verbatim against the local repository. Failed creation
rolls back everything it created; --dry-run plans without mutating anything.

```
gc worktree
```

| Subcommand | Description |
|------------|-------------|
| [gc worktree cleanup](#gc-worktree-cleanup) | Remove an owned worktree after all safety gates pass |
| [gc worktree ensure](#gc-worktree-ensure) | Ensure the worktree exists and satisfies all postconditions |
| [gc worktree verify](#gc-worktree-verify) | Verify the worktree satisfies all postconditions without mutating |

## gc worktree cleanup

Remove an owned worktree after all safety gates pass.

Cleanup verifies the canonical repository, path, branch, and durable ownership
provenance before acting. It refuses dirty worktrees, commits reachable from no
branch, tag, or remote-tracking ref, and commits not merged into --base.
--attempt-id binds the removal to one exact provisioning attempt, so a stale
request cannot remove a workspace re-created at the same path. There is no
force mode and no recursive-filesystem fallback. An already-absent,
unregistered path is an idempotent success. With --json, safety refusals return
a structured cleanup_pending result for formula automation.

```
gc worktree cleanup [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--attempt-id` | string |  | attempt id returned by the ensure that created this worktree (required) |
| `--base` | string |  | exact base ref used for this worktree (required) |
| `--base-sha` | string |  | recorded base SHA to verify when reusing a worktree |
| `--bead` | string |  | work bead bound to this worktree (required) |
| `--branch` | string |  | branch that must be checked out (required) |
| `--creator` | string |  | mechanism creating the worktree (required) |
| `--generation` | string |  | provisioning generation fence (required) |
| `--json` | bool |  | emit the report as JSON |
| `--lifecycle` | string | `active` | worktree lifecycle state |
| `--owner` | string |  | single selected provisioning owner (required) |
| `--path` | string |  | worktree path (required) |
| `--repo` | string |  | repository directory the worktree belongs to (required) |
| `--root` | string |  | configured per-rig worktree root; path must be its direct child (required) |
| `--store-ref` | string |  | work bead store reference (required) |

## gc worktree ensure

Ensure the worktree exists and satisfies all postconditions

```
gc worktree ensure [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--agent` | string |  | qualified agent identity to best-effort materialize skills for after creation |
| `--base` | string |  | exact base ref used for this worktree (required) |
| `--base-sha` | string |  | recorded base SHA to verify when reusing a worktree |
| `--bead` | string |  | work bead bound to this worktree (required) |
| `--branch` | string |  | branch that must be checked out (required) |
| `--creator` | string |  | mechanism creating the worktree (required) |
| `-n`, `--dry-run` | bool |  | plan without mutating anything |
| `--generation` | string |  | provisioning generation fence (required) |
| `--json` | bool |  | emit the report as JSON |
| `--lifecycle` | string | `active` | worktree lifecycle state |
| `--owner` | string |  | single selected provisioning owner (required) |
| `--path` | string |  | worktree path (required) |
| `--repo` | string |  | repository directory the worktree belongs to (required) |
| `--root` | string |  | configured per-rig worktree root; path must be its direct child (required) |
| `--store-ref` | string |  | work bead store reference (required) |

## gc worktree verify

Verify the worktree satisfies all postconditions without mutating

```
gc worktree verify [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--base` | string |  | exact base ref used for this worktree (required) |
| `--base-sha` | string |  | recorded base SHA to verify when reusing a worktree |
| `--bead` | string |  | work bead bound to this worktree (required) |
| `--branch` | string |  | branch that must be checked out (required) |
| `--creator` | string |  | mechanism creating the worktree (required) |
| `--generation` | string |  | provisioning generation fence (required) |
| `--json` | bool |  | emit the report as JSON |
| `--lifecycle` | string | `active` | worktree lifecycle state |
| `--owner` | string |  | single selected provisioning owner (required) |
| `--path` | string |  | worktree path (required) |
| `--repo` | string |  | repository directory the worktree belongs to (required) |
| `--root` | string |  | configured per-rig worktree root; path must be its direct child (required) |
| `--store-ref` | string |  | work bead store reference (required) |
