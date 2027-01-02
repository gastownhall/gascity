---
title: "Gas City Configuration"
description: "Schema for city.toml — the deployment file for a Gas City instance."
---

Schema for city.toml — the deployment file for a Gas City instance. Pack definitions live in pack.toml and conventional pack directories such as agents/, formulas/, orders/, and commands/. Use [imports.*] for pack composition; legacy includes and [[agent]] fields remain visible for migration compatibility. Legacy [packs.*] entries are still accepted by the runtime for migration/fetch compatibility but are intentionally omitted from this public schema.

> **Pack format source of truth:** Public pack format and loader semantics are specified in [Gas City Pack Specification](/reference/specs/pack-spec).

> **Auto-generated** — do not edit. Run `go run ./cmd/genschema` to regenerate.

## City

City is the top-level configuration for a Gas City instance.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `include` | []string |  |  | Include lists config fragment files to merge into this config. Processed by LoadWithIncludes; not recursive (fragments cannot include). |
| `workspace` | Workspace | **yes** |  | Workspace holds city-level metadata (name, default provider). |
| `providers` | map[string]ProviderSpec |  |  | Providers defines named provider presets for agent startup. |
| `upstreams` | map[string]UpstreamSpec |  |  | Upstreams defines named model-serving endpoint presets selectable per agent via the Upstream axis (Phase C). Each maps a name → serving env (base URL + credential refs); see UpstreamSpec. |
| `imports` | map[string]Import |  |  | Imports defines named pack imports. Each key is a local binding name; the authored public contract stores a durable source plus optional version. Processed during ExpandCityPacks. |
| `defaults` | PackDefaults |  |  | Defaults holds city-level defaults that seed generated config. The canonical default-rig import table is [defaults.rig.imports]. |
| `agent` | []Agent |  |  | Agents lists all configured agents in this city. Pack-composed cities can compose agents through [imports.*] and ship without any [[agent]] block. |
| `named_session` | []NamedSession |  |  | NamedSessions lists canonical alias-backed sessions built from reusable agent templates. |
| `rigs` | []Rig |  |  | Rigs lists external projects registered in the city. |
| `patches` | Patches |  |  | Patches holds targeted modifications applied after fragment merge. |
| `storage` | StorageConfig |  |  | Storage assigns the six semantic storage classes to immutable named bindings. Nil preserves the existing all-Work storage topology. |
| `beads` | BeadsConfig |  |  | Beads configures the bead store backend. |
| `ops` | OpsConfig |  |  | Ops holds the operation-journal rollout gates (ops.content, ops.control, ops.lifecycle) and the conversation lane's switch (ops.authoritative). |
| `session` | SessionConfig |  |  | Session configures the session provider backend. |
| `mail` | MailConfig |  |  | Mail configures the mail provider backend. |
| `events` | EventsConfig |  |  | Events configures the events provider backend. |
| `usage` | UsageConfig |  |  | Usage configures the usage-fact sink backend. |
| `dolt` | DoltConfig |  |  | Dolt configures optional dolt server connection overrides. |
| `formulas` | FormulasConfig |  |  | Formulas is the legacy [formulas] table; authored [formulas].dir is rejected at config load. Formulas live in the well-known formulas/ directory. |
| `daemon` | DaemonConfig |  |  | Daemon configures controller daemon settings. |
| `orders` | OrdersConfig |  |  | Orders configures order settings: skip list, max_timeout cap, and per-order overrides. |
| `api` | APIConfig |  |  | API configures the optional HTTP API server. |
| `chat_sessions` | ChatSessionsConfig |  |  | ChatSessions configures chat session behavior (auto-suspend). |
| `session_sleep` | SessionSleepConfig |  |  | SessionSleep configures idle sleep policy defaults for managed sessions. |
| `convergence` | ConvergenceConfig |  |  | Convergence configures convergence loop limits. |
| `doctor` | DoctorConfig |  |  | Doctor configures gc doctor thresholds and policy toggles (worktree size warnings, nested-worktree auto-prune). |
| `maintenance` | MaintenanceConfig |  |  | Maintenance configures periodic store-maintenance loops. |
| `stalled_beads` | StalledBeadsConfig |  |  | StalledBeads configures the stalled in_progress bead alarm. |
| `service` | []Service |  |  | Services declares workspace-owned HTTP services mounted on the controller edge under /svc/&#123;name&#125;. |
| `webhook` | []Webhook |  |  | Webhooks declares inbound HTTP receivers mounted on the supervisor edge under /hook/&#123;name&#125;. Composed like Services (pack concatenation + SourceDir provenance + the default-closed public pack-guard). |
| `webhooks` | WebhookPolicyConfig |  |  | WebhookPolicy holds city-level webhook governance (the [webhooks] table, notably allow_public grants). Authored only in the root city.toml; never merged from packs or fragments so a pack cannot grant itself exposure. |
| `github` | GitHubConfig |  |  | GitHub configures GitHub-facing repository monitors. |
| `extmsg` | ExtMsgConfig |  |  | ExtMsg configures the external-messaging fabric (default routes for inbound conversations with no binding). |
| `agent_defaults` | AgentDefaults |  |  | AgentDefaults provides root city defaults for agents that don't override them (canonical TOML key: agent_defaults). Pack-local defaults use the same table shape in pack.toml. The runtime currently applies provider, default_sling_formula, and append_fragments; the attachment-list fields remain tombstones, and the other fields are parsed/composed but not yet inherited automatically. |
| `pricing` | []ModelPricing |  |  | Pricing holds per-model cost rate overrides keyed by (provider, model). City-level entries override pack-level entries which override the defaults shipped with the pricing package. See internal/pricing for the estimation seam introduced by issue #1255 (1d). |

## ACPSessionConfig

ACPSessionConfig holds settings for the ACP session provider.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `handshake_timeout` | string |  | `30s` | HandshakeTimeout is how long to wait for the ACP handshake to complete. Duration string (e.g., "30s", "1m"). Defaults to "30s". |
| `nudge_busy_timeout` | string |  | `60s` | NudgeBusyTimeout is how long to wait for an agent to become idle before sending a new prompt. Duration string. Defaults to "60s". |
| `output_buffer_lines` | integer |  | `1000` | OutputBufferLines is the number of output lines to keep in the circular buffer for Peek. Defaults to 1000. |
| `stop_grace` | string |  | `5s` | StopGrace is how long stopping an ACP session waits after SIGTERM before escalating to SIGKILL. Raise it for agents that need longer to drain in-flight tool calls on shutdown. Duration string (e.g., "5s", "20s"). Defaults to "5s"; non-positive or unparseable values fall back to the default. gc stop bounds each session at 30s, so keep stop_grace comfortably below that. |
| `cancel_timeout` | string |  | `10s` | CancelTimeout is how long interrupting an ACP session waits for the agent to end its turn after session/cancel before falling back to SIGINT. The interrupt never kills the agent. Duration string (e.g., "10s", "30s"). Defaults to "10s"; non-positive or unparseable values fall back to the default. |

## APIConfig

APIConfig configures the HTTP API server.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `port` | integer |  |  | Port is the TCP port to listen on. Defaults to 9443; 0 = disabled. |
| `bind` | string |  |  | Bind is the address to bind the listener to. Defaults to "127.0.0.1". |
| `allow_mutations` | boolean |  |  | AllowMutations overrides the default read-only behavior when bind is non-localhost. Set to true in containerized environments where the API must bind to 0.0.0.0 for health probes but mutations are still safe. |
| `write_auth_verify_key` | string |  |  | WriteAuthVerifyKey, when set, requires every mutating request to an already-registered city — the per-city routes under /v0/city/&#123;cityName&#125; — to carry a signed write grant from a configured trusted authority. It gates all per-city writes (beads, mail, sessions, agents, and config), not only config edits. City registry creation (POST /v0/city) is not covered: a grant binds a path-resident city name, which a not-yet-created city lacks, so creation stays governed by the supervisor-registry guards. The in-city gc client and the dashboard SPA mint no grant and send only the CSRF header, so enabling this gate turns their direct city mutations away with a clear 401; a remote gc context with a grant_command does mint one per mutation. The value is one or more "kid:base64-ed25519-pubkey" entries, comma separated, read once at startup. The GC_CITY_WRITE_PUBKEY env var overrides this. Grant revocation via an epoch floor is an ops-plane control set only through the GC_CITY_WRITE_EPOCH_FLOOR env var; it has no config field. On hosted multi-tenant deployments the GC_CITY_WRITE_CID env var (ops-plane only, no config field) additionally binds the gate to the controller's own city id: every grant must then carry that exact cid claim, failing closed on a mismatching or missing cid. |
| `write_auth_required` | boolean |  |  | WriteAuthRequired makes a missing or empty WriteAuthVerifyKey a startup error instead of silently disabling the gate, so a config that intends to gate writes fails closed if the key is ever dropped. The GC_CITY_WRITE_REQUIRED=1 env var has the same effect. |
| `write_auth_allow_unverified` | boolean |  |  | WriteAuthAllowUnverified acknowledges running a non-loopback bind with allow_mutations and NO write-auth verify key — an unauthenticated write plane fronted only by the network. Without it, that combination is a fail-closed startup error (gate G10) so a hardened deployment cannot boot wide open by omission. Set it (or GC_CITY_WRITE_ALLOW_UNVERIFIED=1) only for a network-fronted deployment that intentionally trusts its perimeter. |
| `read_auth_verify_key` | string |  |  | ReadAuthVerifyKey, when set, requires every read (GET/HEAD) of an already-registered city on the typed per-city API — the routes under /v0/city/&#123;cityName&#125; — to carry a signed read grant from a configured trusted authority. It is the read-side twin of WriteAuthVerifyKey, adding in-process, grant-based admission control to the typed city read surface (beads, mail, sessions, agent transcripts) instead of trusting network position.  Scope boundary: this gate covers ONLY the typed /v0/city/&#123;cityName&#125; read routes. It does NOT cover other surfaces on the same listener that can also expose per-city data: the supervisor-scope aggregate event feed (/v0/events and /v0/events/stream, which multiplex every running city's events), the default-on dashboard host plane (/api/*, including its /api/city/&#123;cityName&#125;/* samplers, run detail, run diff, and config reads), and the supervisor-scope routes /v0/cities, /health, /v0/readiness, /v0/provider-readiness, the OpenAPI document, and the dashboard SPA shell. On a non-localhost bind, the only complete mitigation is to front the whole listener with the grant-minting authority/edge (the intended deployment), which protects every surface above. Disabling the dashboard host plane with GC_SUPERVISOR_DASHBOARD=0 is additive, not a substitute: it closes /api/* only, while the supervisor-scope event feed /v0/events and /v0/events/stream stays readable by network position until the follow-up supervisor-scope grant lands. Gating those feeds is tracked as that follow-up work.  Built-in callers (the bundled gc API client and dashboard SPA) mint no grant, so enabling this gate turns their direct /v0/city reads away with a clear 401; such deployments front reads through the authority that mints grants. The value is one or more "kid:base64-ed25519-pubkey" entries, comma separated. The GC_CITY_READ_PUBKEY env var overrides this. Grant revocation via an epoch floor is an ops-plane control set only through the GC_CITY_READ_EPOCH_FLOOR env var; it has no config field. |
| `read_auth_required` | boolean |  |  | ReadAuthRequired makes a missing or empty ReadAuthVerifyKey a startup error instead of silently disabling the gate, so a config that intends to gate reads fails closed if the key is ever dropped. The GC_CITY_READ_REQUIRED=1 env var has the same effect. |

## Agent

Agent defines a configured agent in the city.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the unique identifier for this agent. |
| `description` | string |  |  | Description is a human-readable description shown in MC's session creation UI. |
| `dir` | string |  |  | Dir is the identity prefix for rig-scoped agents and the default working directory when WorkDir is not set. |
| `work_dir` | string |  |  | WorkDir overrides the session working directory without changing the agent's qualified identity. Relative paths resolve against city root and may use the same template placeholders as session_setup. |
| `tmux_alias` | string |  |  | TmuxAlias overrides the tmux session_name for pool and factory-created manual sessions of this agent. When unset, sessions fall back to the universal derivation ("s-&lt;beadID&gt;" for ad-hoc sessions, "&lt;basename&gt;-&lt;beadID&gt;" for pool sessions). When set, it is expanded as a Go text/template using the same PathContext fields as work_dir / session_setup (Agent, AgentBase, Rig, RigRoot, CityRoot, CityName, DefaultBranch), sanitized for tmux, and validated as an explicit session name. For pool sessions, a live-name collision appends the bead ID as a deterministic suffix. For manual `gc session new` sessions, tmux_alias becomes the explicit session_name and takes precedence over --alias, which remains the command/mail alias; duplicate explicit names fail closed. Configured named sessions keep their named-session runtime name instead of using tmux_alias. When no --alias is supplied, work_dir templates that use &#123;&#123;.Agent&#125;&#125; see the resolved tmux_alias as the concrete session identity. |
| `scope` | string |  |  | Scope defines where this agent is instantiated: "city" (one per city) or "rig" (one per rig). Omit the field for an unscoped agent instantiated in both city and rig expansion contexts. Only meaningful for pack-defined agents; inline agents in city.toml use Dir directly. Enum: `city`, `rig` |
| `suspended` | boolean |  |  | Suspended prevents the reconciler from spawning this agent. Toggle with gc agent suspend/resume. |
| `pre_start` | []string |  |  | PreStart is a list of shell commands run before session creation. Commands run on the target filesystem: locally for tmux, inside the pod/container for exec providers, and on gc's host for an exec runtime whose handshake declares fs.host with locality local. Template variables same as session_setup. On failure, the last 4 KiB of the command's stdout/stderr is included in the error and may appear in controller and reconciler logs; avoid set -x or echoing secrets in setup commands. |
| `prompt_template` | string |  |  | PromptTemplate is the path to this agent's prompt template file. Relative paths resolve against the directory of the file that declares the agent: the city directory for city.toml, the fragment's directory for an included fragment, and the pack directory for an agent a pack declares — in pack.toml or in agents/&lt;name&gt;/agent.toml alike. Paths prefixed with "//" resolve against the city root. |
| `nudge` | string |  |  | Nudge is text typed into the agent's session after startup. Used for CLI agents that don't accept command-line prompts. Claim recovery never re-sends it: when a pool session's work stays unclaimed or unstarted past the 90-second recovery grace period, the controller sends its own built-in "gc hook --claim" instruction instead, whatever Nudge says. The legacy continuation-claim backstop still nudges only agents whose Nudge is non-empty, and so does the legacy unstarted-claim backstop for a one_shot agent; an empty or whitespace-only Nudge leaves those silent. |
| `session` | string |  |  | Session overrides the session transport for this agent. "" (default) uses the city-level session provider (typically tmux). "acp" uses the Agent Client Protocol (JSON-RPC over stdio). The agent's resolved provider must have supports_acp = true. Enum: `acp` |
| `provider` | string |  |  | Provider names the provider preset to use for this agent. |
| `context_advisory` | ContextAdvisory |  |  | ContextAdvisory overrides context-pressure guidance for this agent. |
| `upstream` | string |  |  | Upstream selects the model-serving endpoint (a key in [upstreams]) for this agent — WHO serves the model. "" (default) falls back to agent_defaults.upstream; if still empty, no upstream env is injected (ambient behavior). Switching it relaunches the agent in the warm box. |
| `start_command` | string |  |  | StartCommand overrides the provider's command for this agent. |
| `lifecycle` | string |  |  | Lifecycle controls runtime lifetime semantics. Empty uses the default long-lived session lifecycle; "one_shot" means the command is expected to do bounded work and exit cleanly. Enum: `one_shot` |
| `args` | []string |  |  | Args overrides the provider's default arguments. |
| `prompt_mode` | string |  | `arg` | PromptMode controls how prompts are delivered: "arg", "flag", or "none". Enum: `arg`, `flag`, `none` |
| `prompt_flag` | string |  |  | PromptFlag is the CLI flag used to pass prompts when prompt_mode is "flag". |
| `ready_delay_ms` | integer |  |  | ReadyDelayMs is milliseconds to wait after launch before considering the agent ready. |
| `ready_prompt_prefix` | string |  |  | ReadyPromptPrefix is the string prefix that indicates the agent is ready for input. |
| `process_names` | []string |  |  | ProcessNames lists process names to look for when checking if the agent is running. |
| `emits_permission_warning` | boolean |  |  | EmitsPermissionWarning indicates whether the agent emits permission prompts that should be suppressed. |
| `env` | map[string]string |  |  | Env sets additional environment variables for the agent process. |
| `option_defaults` | map[string]string |  |  | OptionDefaults overrides the provider's effective schema defaults for this agent. Keys are option keys, values are choice values. Applied on top of the provider's OptionDefaults (agent keys win). Example: option_defaults = &#123; permission_mode = "plan", model = "sonnet" &#125; |
| `max_active_sessions` | integer |  |  | MaxActiveSessions is the agent-level cap on concurrent sessions. Nil means inherit from rig, then workspace, then unlimited. Replaces pool.max. |
| `min_active_sessions` | integer |  |  | MinActiveSessions is the minimum number of sessions to keep alive. Agent-level only. Counts against rig/workspace caps. Replaces pool.min. This controls pool sessions independently of [[named_session]] mode="always"; both produce sessions, and gc doctor reports accidental combinations. |
| `scale_check` | string |  |  | ScaleCheck is a shell command template whose output reports new unassigned session demand. In bead-backed reconciliation this is additive: assigned work is resumed separately, and ScaleCheck reports only how many new generic sessions to start, still bounded by all cap levels. Legacy no-store evaluation continues to treat the output as the desired session count. If it contains Go template placeholders, gc expands them using the same PathContext fields as work_dir and session_setup (Agent, AgentBase, Rig, RigRoot, CityRoot, CityName, DefaultBranch) before running the command.  gc runs the command once per evaluation, in the agent's own directory, and reads the integer it prints as the whole count of new demand: it does not run it again for other stores or add runs together. The run gets the agent's scope environment, except on a pool that backs a named session, which gets none. For an agent with scope = "city", the check must itself cover every store or external source whose work should raise demand. "gc ready" reads the city store and every non-suspended rig store in one run; it has no --label flag, so filter its JSON for label predicates. A check that reads only the city store still lets routed rig work wake a cold pool (one session, unless scale_check_authoritative is set), but that work never raises a warm pool's count. |
| `scale_check_authoritative` | boolean |  |  | ScaleCheckAuthoritative makes this pool's ScaleCheck the last word on new demand, its zeros included.  By default a cold pool with a custom ScaleCheck is ALSO probed by gc's own Ready()/gc.routed_to count, merged with max(). That default exists for a real case: a rig-scoped check cannot see work routed to it that lives in the city store, so without the probe such a pool would never wake (TestBuildDesiredState_ScaleFromZero_CrossRig). But max() means a custom check can never answer "no demand" while cold — max(0,1) is 1 — so a pool whose check deliberately withholds demand is re-woken every tick, finds the work its own check already judged unactionable, and drains. Measured in production: 43 spawn/drain cycles in 40 minutes, one Claude cold start every ~30s, for as long as a review was outstanding.  Set this only when the check reads the same store the routed work lives in — then the probe can discover nothing the check has not already weighed, and its disagreement is pure churn. A check that FAILS is still not a zero: it stays partial and falls through to the probe exactly as without this flag, so it adds no new way to strand routed work. |
| `drain_timeout` | string |  | `5m` | DrainTimeout is the maximum time to wait for a session to finish its current work before force-killing it during scale-down. Duration string (e.g., "5m", "30m", "1h"). Defaults to "5m". |
| `on_boot` | string |  |  | OnBoot is a shell command template run once at controller startup for this agent. If it contains Go template placeholders, gc expands them using the same PathContext fields as work_dir and session_setup (Agent, AgentBase, Rig, RigRoot, CityRoot, CityName, DefaultBranch) before running the command. |
| `on_death` | string |  |  | OnDeath is a shell command template run when a session dies unexpectedly. If it contains Go template placeholders, gc expands them using the same PathContext fields as work_dir and session_setup (Agent, AgentBase, Rig, RigRoot, CityRoot, CityName, DefaultBranch) before running the command. |
| `namepool` | string |  |  | Namepool is the path to a plain text file with one name per line. When set, sessions use names from the file as display aliases. |
| `work_query` | string |  |  | WorkQuery is the shell command template to find available work for this agent. If it contains Go template placeholders, gc expands them using the same PathContext fields as work_dir and session_setup (Agent, AgentBase, Rig, RigRoot, CityRoot, CityName, DefaultBranch) before probe, hook, and prompt-context execution. Used by gc hook and available in prompt templates as &#123;&#123;.WorkQuery&#125;&#125;. If unset, Gas City uses a three-tier default query:   1. in_progress work assigned to this session/alias (crash recovery)   2. ready work assigned to this session/alias (pre-assigned work)   3. ready unassigned work with gc.routed_to=&lt;qualified-name&gt; When the controller probes for demand without session context, only the routed_to tier applies. Override to integrate with external task systems. A custom query that looks up assigned work should read &#36;GC_ALIAS: under gc hook --claim, a single-slot pool session the supervisor collapsed onto the agent's canonical [[named_session]] identity runs the query with &#36;GC_ALIAS set to that identity, while &#36;GC_AGENT keeps the session's runtime value. |
| `sling_query` | string |  |  | SlingQuery is the command template to route a bead to this session config. If it contains Go template placeholders, gc expands them using the same PathContext fields as work_dir and session_setup (Agent, AgentBase, Rig, RigRoot, CityRoot, CityName, DefaultBranch) before replacing &#123;&#125; with the bead ID. Used by gc sling to make a bead visible to the target's work_query. The placeholder &#123;&#125; is replaced with the bead ID at runtime. Default for all agents: "bd update &#123;&#125; --set-metadata gc.routed_to=&lt;qualified-name&gt;". Routing is metadata-based; sling stamps the target template and the reconciler/scale_check paths decide when sessions are created. Custom sling_query and work_query can be overridden independently. |
| `idle_timeout` | string |  |  | IdleTimeout is the maximum time an agent session can be inactive before the controller kills and restarts it. Duration string (e.g., "15m", "1h"). Empty (default) disables idle checking. Not applied to a [[named_session]] with mode = "always": the controller keeps that session running. |
| `max_session_age` | string |  |  | MaxSessionAge is the maximum wall-clock lifetime of a single runtime session before the controller preemptively restarts it. Duration string (e.g., "5h"). Empty (default) disables preemptive restarts. The restart is idle-gated: sessions with a pending interaction or an in-progress assigned work bead are left alone until they settle. Not applied to a [[named_session]] with mode = "always".  Motivation: provider SDKs that cache credentials at session start (e.g., Claude Code via Bedrock) can wedge when the underlying token expires if the SDK doesn't re-chain providers. Cycling long-running sessions before the token-expiry window prevents that failure mode without requiring upstream provider fixes. |
| `max_session_age_jitter` | string |  |  | MaxSessionAgeJitter bounds random jitter added to MaxSessionAge on a per-session basis so a fleet of identically-configured agents doesn't synchronize restarts. Duration string (e.g., "15m"). Empty or 0 disables jitter (every session restarts at exactly MaxSessionAge). Ignored when MaxSessionAge is unset. |
| `assigned_work_defer_limit` | integer |  |  | AssignedWorkDeferLimit bounds how many consecutive reconciler ticks the idle-timeout ladder may defer on the same assigned-work bead (DecideIdleTimeout's AssignedWorkHas rung) before the reconciler overrides the defer and forces a stop via DecideAssignedWorkExhausted. Nil means use the built-in default. Without this backstop a session anchored to a bead that never clears assigned-work (e.g. a bead stuck open due to an upstream status-mapping bug) would defer indefinitely, reproducing the unbounded wake/idle-kill treadmill ga-3ox7rk fixed at the single-tick level. The counter resets whenever the anchor bead changes or the session is not idle-kill-eligible; see sessionHasAwakeAssignedWorkForReachableStore's caller in session_reconciler.go. |
| `sleep_after_idle` | string |  |  | SleepAfterIdle overrides idle sleep policy for this agent. Accepts a duration string (e.g., "30s") or "off". |
| `auto_reclaim_stale_claims` | boolean |  |  | AutoReclaimStaleClaims opts this agent into gc hook --claim attempting a scoped stale-lease reclaim (via `bd reclaim --id`) when a route-matched candidate's only claim blocker is an existing assignee. Off by default; staleness is decided entirely by bd's own lease TTL. |
| `install_agent_hooks` | []string |  |  | InstallAgentHooks overrides workspace-level install_agent_hooks for this agent. When set, replaces (not adds to) the workspace default. |
| `skills` | []string |  |  | Skills is a tombstone field retained for v0.15.1 backwards compatibility. Accepted during parse for migration visibility, but attachment-list fields are accepted but ignored by the active materializer. |
| `mcp` | []string |  |  | MCP is a tombstone field retained for v0.15.1 backwards compatibility. Accepted during parse for migration visibility, but attachment-list fields are accepted but ignored by the active materializer. |
| `hooks_installed` | boolean |  |  | HooksInstalled overrides automatic hook detection. Set to true when hooks are manually installed (e.g., merged into the project's own hook config) and auto-installation via install_agent_hooks is not desired. When true, the agent is treated as hook-enabled for startup behavior: no prime instruction in the beacon, and on providers whose hook supplies the role prompt to every generation, a resume delivers at most the beacon and configured nudge. Interacts with install_agent_hooks — set this instead when hooks are pre-installed. Agents on builtin opencode or mimocode (or a provider wrapped over them) are hook-enabled by default because gc stages their overlay plugin for every launch; set this to false for such a provider whose overridden command does not load the staged plugin directory, otherwise a session without the plugin would resume unprimed. |
| `session_setup` | []string |  |  | SessionSetup is a list of shell commands run after session creation. Each command is a template string supporting placeholders: &#123;&#123;.Session&#125;&#125;, &#123;&#123;.Agent&#125;&#125;, &#123;&#123;.AgentBase&#125;&#125;, &#123;&#123;.Rig&#125;&#125;, &#123;&#123;.RigRoot&#125;&#125;, &#123;&#123;.CityRoot&#125;&#125;, &#123;&#123;.CityName&#125;&#125;, &#123;&#123;.WorkDir&#125;&#125;, &#123;&#123;.DefaultBranch&#125;&#125;, &#123;&#123;.GCBin&#125;&#125;. &#123;&#123;.DefaultBranch&#125;&#125; is the rig's configured default_branch (empty for city-scoped agents and rigs that record none); it is never probed from git, so scripts should keep their own origin/HEAD fallback. &#123;&#123;.GCBin&#125;&#125; starts a command that runs the gc binary GC_BIN names, in the platform's shell language; the words after it are gc's arguments. Commands run in gc's process (not inside the agent session) via sh -c. On failure, the last 4 KiB of the command's stdout/stderr is included in the error and may appear in controller and reconciler logs; avoid set -x or echoing secrets in setup commands. |
| `session_setup_script` | string |  |  | SessionSetupScript is the path to a script run after session_setup commands. Relative paths resolve against the declaring config file's directory (pack-safe). Paths prefixed with "//" resolve against the city root. The script receives context via environment variables (GC_SESSION plus existing GC_* vars). On failure, the last 4 KiB of the script's stdout/stderr is included in the error and may appear in controller and reconciler logs; avoid set -x or echoing secrets in setup scripts. |
| `session_live` | []string |  |  | SessionLive is a list of shell commands that are safe to re-apply without restarting the agent. Run at startup (after session_setup) and re-applied on config change without triggering a restart. Must be idempotent. Typical use: tmux theming, keybindings, status bars. Same template placeholders as session_setup. On failure, the last 4 KiB of the command's stdout/stderr is included in the error and may appear in controller and reconciler logs; avoid set -x or echoing secrets in setup commands. |
| `overlay_dir` | string |  |  | OverlayDir is a directory whose contents are recursively copied (additive) into the agent's working directory at startup. Existing files are not overwritten. Relative paths resolve against the declaring config file's directory (pack-safe). |
| `default_sling_formula` | string |  |  | DefaultSlingFormula is the formula name automatically applied via --on when beads are slung to this agent, unless --no-formula is set. Example: "mol-polecat-work" |
| `inject_fragments` | []string |  |  | InjectFragments lists named template fragments to append to this agent's rendered prompt. Fragments come from shared template directories across all loaded packs. Each name must match a &#123;&#123; define "name" &#125;&#125; block. |
| `append_fragments` | []string |  |  | AppendFragments is the V2 per-agent alias for prompt fragment injection. It layers after InjectFragments and before inherited/default fragments. |
| `inject_assigned_skills` | boolean |  |  | InjectAssignedSkills controls whether gc appends an "assigned skills" appendix to the agent's rendered prompt. The appendix lists every skill visible to this agent, partitioned into (assigned-to-you, shared-with-every-agent), so agents sharing a scope-root sink can tell which skills are their specialization vs which are the city-wide set.  Pointer tri-state:   nil   -&gt; inherit: inject when the agent has a vendor sink   *true -&gt; explicitly inject (equivalent to the default)   *false -&gt; disable; the template is responsible for rendering             any skill guidance itself |
| `attach` | boolean |  |  | Attach controls whether the agent's session supports interactive attachment (e.g., tmux attach). When false, the agent can use a lighter runtime (subprocess instead of tmux). Defaults to true. |
| `depends_on` | []string |  |  | DependsOn lists agent names that must be awake before this agent wakes. Used for dependency-ordered startup and shutdown. Validated for cycles at config load time. |
| `resume_command` | string |  |  | ResumeCommand is the full shell command to run when resuming this agent. Supports &#123;&#123;.SessionKey&#125;&#125; template variable. When set, takes precedence over the provider's ResumeFlag/ResumeStyle. Example:   "claude --resume &#123;&#123;.SessionKey&#125;&#125; --dangerously-skip-permissions" |
| `wake_mode` | string |  |  | WakeMode controls context freshness across sleep/wake cycles. "resume" (default): reuse provider session key for conversation continuity. "fresh": start a new provider session on every wake (polecat pattern). Enum: `resume`, `fresh` |
| `mouse_mode` | string |  |  | MouseMode controls whether tmux mouse mode is preserved for this agent. "on" leaves the session's mouse setting alone for human-attached sessions; "off" or empty preserves the SDK's default mouse-off startup behavior for headless sessions. Enum: `on`, `off` |

## AgentDefaults

AgentDefaults provides agent defaults declared via [agent_defaults] in city.toml or pack.toml.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `context_advisory` | ContextAdvisory |  |  | ContextAdvisory is the city-wide default context-pressure guidance. |
| `provider` | string |  |  | Provider is the default provider name for agents that do not set their own provider. It also counts as a configured provider for implicit agent injection. |
| `model` | string |  |  | Model is the parsed/composed default model name for agents (e.g., "claude-sonnet-4-6"), but it is not yet auto-applied at runtime. Agents with their own model override would take precedence. |
| `upstream` | string |  |  | Upstream is the default model-serving endpoint (a key in [upstreams]) for agents that do not set their own upstream (Phase C — the Upstream axis). Applied to agents with an empty Upstream by ApplyAgentDefaults. |
| `wake_mode` | string |  |  | WakeMode is the parsed/composed default wake mode ("resume" or "fresh"), but it is not yet auto-applied at runtime. Enum: `resume`, `fresh` |
| `default_sling_formula` | string |  |  | DefaultSlingFormula is the default formula used for agents that inherit [agent_defaults]. Explicit agents only receive this value when agent_defaults.default_sling_formula is set; implicit multi-session configs are seeded with "mol-do-work" elsewhere when no explicit default is set. |
| `allow_overlay` | []string |  |  | AllowOverlay is parsed and composed as a config-level allowlist for session overlays, but it is not yet inherited onto agents automatically at runtime. |
| `allow_env_override` | []string |  |  | AllowEnvOverride is parsed and composed as a config-level allowlist for session env overrides, but it is not yet inherited onto agents automatically at runtime. Names must match ^[A-Z][A-Z0-9_]&#123;0,127&#125;&#36;. |
| `append_fragments` | []string |  |  | AppendFragments lists named template fragments to auto-append to .template.md prompts after rendering. Legacy .md.tmpl prompts are still supported during the transition; plain .md remains inert. V2 migration convenience — replaces global_fragments/inject_fragments for config-wide defaults. |
| `skills` | []string |  |  | Skills is a tombstone field retained for v0.15.1 backwards compatibility. Parsed and composed for migration visibility, but attachment-list fields are accepted but ignored by the active materializer. |
| `mcp` | []string |  |  | MCP is a tombstone field retained for v0.15.1 backwards compatibility. Parsed and composed for migration visibility, but attachment-list fields are accepted but ignored by the active materializer. |

## AgentOverride

AgentOverride modifies a pack-stamped agent for a specific rig.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `agent` | string | **yes** |  | Agent is the name of the pack agent to override (required). |
| `dir` | string |  |  | Dir overrides the stamped dir (default: rig name). |
| `work_dir` | string |  |  | WorkDir overrides the agent's working directory without changing its qualified identity or rig association. |
| `tmux_alias` | string |  |  | TmuxAlias overrides the tmux session name template (see Agent.TmuxAlias for semantics). |
| `scope` | string |  |  | Scope overrides the agent's scope ("city" or "rig"). |
| `suspended` | boolean |  |  | Suspended sets the agent's suspended state. |
| `pool` | PoolOverride |  |  | Pool overrides legacy [pool] fields that map to session scaling. |
| `env` | map[string]string |  |  | Env adds or overrides environment variables. |
| `env_remove` | []string |  |  | EnvRemove lists env var keys to remove. |
| `pre_start` | []string |  |  | PreStart overrides the agent's pre_start commands. |
| `prompt_template` | string |  |  | PromptTemplate overrides the prompt template path. Relative paths resolve against the declaring config file's directory (pack-safe). Paths prefixed with "//" resolve against the city root. |
| `session` | string |  |  | Session overrides the session transport ("acp"). |
| `provider` | string |  |  | Provider overrides the provider name. |
| `context_advisory` | ContextAdvisory |  |  | ContextAdvisory overrides context-pressure guidance for this agent. |
| `upstream` | string |  |  | Upstream overrides the model-serving endpoint selection (Phase C). |
| `args` | []string |  |  | Args overrides the provider's default arguments. Leave unset to keep the pack-defined args; set to an empty list to clear them; set to a populated list to replace them entirely (full replace, not append). |
| `start_command` | string |  |  | StartCommand overrides the start command. |
| `lifecycle` | string |  |  | Lifecycle overrides the runtime lifecycle ("one_shot" or empty). Enum: `one_shot` |
| `nudge` | string |  |  | Nudge overrides the nudge text. |
| `idle_timeout` | string |  |  | IdleTimeout overrides the idle timeout duration string (e.g., "30s", "5m", "1h"). |
| `max_session_age` | string |  |  | MaxSessionAge overrides the max session age. Duration string (e.g., "5h"). Empty disables preemptive restart. |
| `max_session_age_jitter` | string |  |  | MaxSessionAgeJitter overrides the jitter added on top of MaxSessionAge. Duration string (e.g., "15m"). Empty disables jitter. |
| `assigned_work_defer_limit` | integer |  |  | AssignedWorkDeferLimit overrides Agent.AssignedWorkDeferLimit (see that field for semantics). |
| `sleep_after_idle` | string |  |  | SleepAfterIdle overrides idle sleep policy for this agent. Accepts a duration string (e.g., "30s") or "off". |
| `auto_reclaim_stale_claims` | boolean |  |  | AutoReclaimStaleClaims overrides Agent.AutoReclaimStaleClaims (see that field for semantics). |
| `install_agent_hooks` | []string |  |  | InstallAgentHooks overrides the agent's install_agent_hooks list. |
| `skills` | []string |  |  | Skills is a tombstone field retained for v0.15.1 backwards compatibility. Parsed for migration visibility, but attachment-list fields are accepted but ignored by the active materializer. |
| `mcp` | []string |  |  | MCP is a tombstone field retained for v0.15.1 backwards compatibility. Parsed for migration visibility, but attachment-list fields are accepted but ignored by the active materializer. |
| `hooks_installed` | boolean |  |  | HooksInstalled overrides automatic hook detection. |
| `inject_assigned_skills` | boolean |  |  | InjectAssignedSkills overrides Agent.InjectAssignedSkills (see that field for semantics). |
| `session_setup` | []string |  |  | SessionSetup overrides the agent's session_setup commands. |
| `session_setup_script` | string |  |  | SessionSetupScript overrides the agent's session_setup_script path. Relative paths resolve against the declaring config file's directory (pack-safe). Paths prefixed with "//" resolve against the city root. |
| `session_live` | []string |  |  | SessionLive overrides the agent's session_live commands. |
| `overlay_dir` | string |  |  | OverlayDir overrides the agent's overlay_dir path. Copies contents additively into the agent's working directory at startup. Relative paths resolve against the declaring config file's directory (pack-safe). Paths prefixed with "//" resolve against the city root. |
| `default_sling_formula` | string |  |  | DefaultSlingFormula overrides the default sling formula. |
| `inject_fragments` | []string |  |  | InjectFragments overrides the agent's inject_fragments list. Leave this field unset to keep inherited fragments; JSON callers may send null for the same no-op. Set an empty list to clear fragments; set a populated list to replace fragments. |
| `append_fragments` | []string |  |  | AppendFragments appends named template fragments to this agent's rendered prompt. It is the V2 spelling for per-agent fragment selection. |
| `pre_start_append` | []string |  |  | PreStartAppend appends commands to the agent's pre_start list (instead of replacing). Applied after PreStart if both are set. |
| `session_setup_append` | []string |  |  | SessionSetupAppend appends commands to the agent's session_setup list. |
| `session_live_append` | []string |  |  | SessionLiveAppend appends commands to the agent's session_live list. |
| `install_agent_hooks_append` | []string |  |  | InstallAgentHooksAppend appends to the agent's install_agent_hooks list. |
| `skills_append` | []string |  |  | SkillsAppend is a tombstone field retained for v0.15.1 backwards compatibility. Parsed for migration visibility, but attachment-list fields are accepted but ignored by the active materializer. |
| `mcp_append` | []string |  |  | MCPAppend is a tombstone field retained for v0.15.1 backwards compatibility. Parsed for migration visibility, but attachment-list fields are accepted but ignored by the active materializer. |
| `attach` | boolean |  |  | Attach overrides the agent's attach setting. |
| `depends_on` | []string |  |  | DependsOn overrides the agent's dependency list. |
| `resume_command` | string |  |  | ResumeCommand overrides the agent's resume_command template. |
| `wake_mode` | string |  |  | WakeMode overrides the agent's wake mode ("resume" or "fresh"). Enum: `resume`, `fresh` |
| `mouse_mode` | string |  |  | MouseMode overrides whether tmux mouse mode is preserved ("on" or "off"). Enum: `on`, `off` |
| `inject_fragments_append` | []string |  |  | InjectFragmentsAppend appends to the agent's inject_fragments list. |
| `max_active_sessions` | integer |  |  | MaxActiveSessions overrides the agent-level cap on concurrent sessions. |
| `min_active_sessions` | integer |  |  | MinActiveSessions overrides the minimum number of sessions to keep alive. |
| `scale_check` | string |  |  | ScaleCheck overrides the shell command whose output reports new unassigned session demand for bead-backed reconciliation. It follows the agent-level scale_check contract: one run per evaluation, whose printed integer is the whole count. |
| `scale_check_authoritative` | boolean |  |  | ScaleCheckAuthoritative overrides whether this pool's ScaleCheck is the last word on new demand, its zeros included. See Agent. |
| `option_defaults` | map[string]string |  |  | OptionDefaults adds or overrides provider option defaults for this agent. Keys are option keys, values are choice values. Merges additively (override keys win over existing agent keys). Example: option_defaults = &#123; model = "sonnet" &#125; |

## AgentPatch

AgentPatch modifies existing agents identified by rig scope and Name.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `dir` | string |  |  | Dir is the legacy targeting key for rig identity. Empty means city-scoped. New configs should set Rig instead; Dir remains the canonical resolved identity that both keys feed into. |
| `rig` | string |  |  | Rig is new targeting key for rig identity (replaces Dir). "*" matches all rigs + city. Empty means city-scoped unless Dir is set. |
| `name` | string | **yes** |  | Name is the targeting key (required). Must match an existing agent's name. |
| `work_dir` | string |  |  | WorkDir overrides the agent's session working directory. |
| `tmux_alias` | string |  |  | TmuxAlias overrides the tmux session name template (see Agent.TmuxAlias for semantics). |
| `scope` | string |  |  | Scope overrides the agent's scope ("city" or "rig"). |
| `suspended` | boolean |  |  | Suspended overrides the agent's suspended state. |
| `pool` | PoolOverride |  |  | Pool overrides legacy [pool] fields that map to session scaling. |
| `env` | map[string]string |  |  | Env adds or overrides environment variables. |
| `env_remove` | []string |  |  | EnvRemove lists env var keys to remove after merging. |
| `pre_start` | []string |  |  | PreStart overrides the agent's pre_start commands. |
| `prompt_template` | string |  |  | PromptTemplate overrides the prompt template path. Relative paths resolve against the declaring config file's directory (pack-safe). Paths prefixed with "//" resolve against the city root. |
| `session` | string |  |  | Session overrides the session transport ("acp" or "tmux"). |
| `provider` | string |  |  | Provider overrides the provider name. |
| `context_advisory` | ContextAdvisory |  |  | ContextAdvisory overrides context-pressure guidance for this agent. |
| `upstream` | string |  |  | Upstream overrides the model-serving endpoint selection (Phase C). |
| `args` | []string |  |  | Args overrides the provider's default arguments. Leave unset to keep the pack-defined args; set to an empty list to clear them; set to a populated list to replace them entirely (full replace, not append). |
| `start_command` | string |  |  | StartCommand overrides the start command. |
| `lifecycle` | string |  |  | Lifecycle overrides the runtime lifecycle ("one_shot" or empty). Enum: `one_shot` |
| `nudge` | string |  |  | Nudge overrides the nudge text. |
| `idle_timeout` | string |  |  | IdleTimeout overrides the idle timeout. Duration string (e.g., "30s", "5m", "1h"). |
| `max_session_age` | string |  |  | MaxSessionAge overrides the max session age. Duration string (e.g., "5h"). |
| `max_session_age_jitter` | string |  |  | MaxSessionAgeJitter overrides the max session age jitter. Duration string (e.g., "15m"). |
| `assigned_work_defer_limit` | integer |  |  | AssignedWorkDeferLimit overrides Agent.AssignedWorkDeferLimit (see that field for semantics). |
| `sleep_after_idle` | string |  |  | SleepAfterIdle overrides idle sleep policy for this agent. Accepts a duration string or "off". |
| `auto_reclaim_stale_claims` | boolean |  |  | AutoReclaimStaleClaims overrides Agent.AutoReclaimStaleClaims (see that field for semantics). |
| `install_agent_hooks` | []string |  |  | InstallAgentHooks overrides the agent's install_agent_hooks list. |
| `skills` | []string |  |  | Skills is a tombstone field retained for v0.15.1 backwards compatibility.  Deprecated: removed in v0.16. Tombstone — accepted but ignored. See engdocs/proposals/skill-materialization.md |
| `mcp` | []string |  |  | MCP is a tombstone field retained for v0.15.1 backwards compatibility.  Deprecated: removed in v0.16. Tombstone — accepted but ignored. See engdocs/proposals/skill-materialization.md |
| `skills_append` | []string |  |  | SkillsAppend is a tombstone field retained for v0.15.1 backwards compatibility.  Deprecated: removed in v0.16. Tombstone — accepted but ignored. See engdocs/proposals/skill-materialization.md |
| `mcp_append` | []string |  |  | MCPAppend is a tombstone field retained for v0.15.1 backwards compatibility.  Deprecated: removed in v0.16. Tombstone — accepted but ignored. See engdocs/proposals/skill-materialization.md |
| `hooks_installed` | boolean |  |  | HooksInstalled overrides automatic hook detection. |
| `inject_assigned_skills` | boolean |  |  | InjectAssignedSkills overrides per-agent appendix injection (see Agent.InjectAssignedSkills). |
| `session_setup` | []string |  |  | SessionSetup overrides the agent's session_setup commands. |
| `session_setup_script` | string |  |  | SessionSetupScript overrides the agent's session_setup_script path. Relative paths resolve against the declaring config file's directory (pack-safe). Paths prefixed with "//" resolve against the city root. |
| `session_live` | []string |  |  | SessionLive overrides the agent's session_live commands. |
| `overlay_dir` | string |  |  | OverlayDir overrides the agent's overlay_dir path. Copies contents additively into the agent's working directory at startup. Relative paths resolve against the declaring config file's directory (pack-safe). Paths prefixed with "//" resolve against the city root. |
| `default_sling_formula` | string |  |  | DefaultSlingFormula overrides the default sling formula. |
| `inject_fragments` | []string |  |  | InjectFragments overrides the agent's inject_fragments list. Leave this field unset to keep inherited fragments; JSON callers may send null for the same no-op. Set an empty list to clear fragments; set a populated list to replace fragments. |
| `append_fragments` | []string |  |  | AppendFragments overrides the agent's append_fragments list. |
| `attach` | boolean |  |  | Attach overrides the agent's attach setting. |
| `depends_on` | []string |  |  | DependsOn overrides the agent's dependency list. |
| `resume_command` | string |  |  | ResumeCommand overrides the agent's resume_command template. |
| `wake_mode` | string |  |  | WakeMode overrides the agent's wake mode ("resume" or "fresh"). Enum: `resume`, `fresh` |
| `mouse_mode` | string |  |  | MouseMode overrides whether tmux mouse mode is preserved ("on" or "off"). Enum: `on`, `off` |
| `pre_start_append` | []string |  |  | PreStartAppend appends commands to the agent's pre_start list (instead of replacing). Applied after PreStart if both are set. |
| `session_setup_append` | []string |  |  | SessionSetupAppend appends commands to the agent's session_setup list. |
| `session_live_append` | []string |  |  | SessionLiveAppend appends commands to the agent's session_live list. |
| `install_agent_hooks_append` | []string |  |  | InstallAgentHooksAppend appends to the agent's install_agent_hooks list. |
| `inject_fragments_append` | []string |  |  | InjectFragmentsAppend appends to the agent's inject_fragments list. |
| `max_active_sessions` | integer |  |  | MaxActiveSessions overrides the agent-level cap on concurrent sessions. |
| `min_active_sessions` | integer |  |  | MinActiveSessions overrides the minimum number of sessions to keep alive. |
| `scale_check` | string |  |  | ScaleCheck overrides the command template whose output reports new unassigned session demand for bead-backed reconciliation. Supports the same Go template placeholders as Agent.scale_check. |
| `scale_check_authoritative` | boolean |  |  | ScaleCheckAuthoritative overrides whether this pool's ScaleCheck is the last word on new demand, its zeros included. See Agent. |
| `option_defaults` | map[string]string |  |  | OptionDefaults adds or overrides provider option defaults for this agent. Keys are option keys, values are choice values. Merges additively (patch keys win over existing agent keys). Example: option_defaults = &#123; model = "sonnet" &#125; |

## BeadPolicyConfig

BeadPolicyConfig holds storage and retention defaults for a named bead use.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `storage` | string |  |  | Storage selects the intended persistence tier: "history", "no_history", or "ephemeral". Creation paths apply this incrementally as they opt in. Enum: `history`, `no_history`, `ephemeral` |
| `delete_after_close` | string |  |  | DeleteAfterClose deletes matching GC-owned beads after they have been closed for this duration. Accepts Go duration syntax plus whole-day "d" units, e.g. "7d" or "1d12h". ApplyBeadPolicyDefaults fills in a non-empty default for recognized policy types (order_tracking: "7d"), so this field is populated after config load even when the city.toml omits it. |

## BeadsConfig

BeadsConfig holds bead store settings.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `provider` | string |  | `bd` | Provider selects the bead store backend: "bd" (default, Dolt-backed), "file", or "exec:&lt;script&gt;" for a user-supplied script. The "sqlite", "sqlite-cgo", and "coordstore" coordination-store providers were removed and now hard-error; migrate to "doltlite" or remove the setting. |
| `backend` | string |  |  | Backend selects the bd storage engine when Provider is "bd". Empty defaults to "dolt"; T3Code uses "doltlite" for local dev stores. |
| `event_hooks` | boolean |  | `true` | EventHooks controls installation of the bead event-forwarding hooks (.beads/hooks/on_create,on_update,on_close) that shell out to `gc event emit` on every bead write. Defaults to true. Set to false once the controller's native cache-events already observe bead changes (the bd_hooks doctor gate): the lifecycle then removes the event hooks (leaving git hooks untouched) and stops reinstalling them, clearing the per-write churn and the native-store gate. |
| `bd_compatibility` | string |  |  | BDCompatibility selects the bd CLI semantics Gas City may rely on. Empty defaults to "bd-1.0.4", which keeps claimable work history-backed and avoids bd ready/list flags that are unavailable or incomplete in bd 1.0.4. Enum: `bd-1.0.4`, `bd-1.0.5` |
| `conditional_writes` | string |  | `auto` | ConditionalWrites selects the bead-write discipline: "off" (legacy, byte-identical), "auto" (compare-and-swap where the store is capable, loud degrade otherwise), or "require" (CAS or a typed refusal). Empty defaults to "auto", except that a store that cannot fence (an exec store, or a bd without --if-revision) runs as "off" without a warning. GC_BEADS_CONDITIONAL_WRITES overrides it. Any other value fails config load. Enum: `off`, `auto`, `require` |
| `guarded_release` | string |  |  | GuardedRelease selects the ownership-release discipline for work beads: "off" (legacy, owner-blind bd update/unclaim), "auto" (fence-guarded release verbs where the bd binary is capable, loud degrade otherwise), or "require" (guarded release or a typed refusal). Empty defaults to "off". Any other value fails config load. Enum: `off`, `auto`, `require` |
| `allow_schema_behind_migrate` | boolean |  | `false` | AllowSchemaBehindMigrate opts this city in to letting the linked beads library migrate its database forward when the database's own schema cursor trails the library's ceiling. Without it, the native-store preflight schema check FAILs a behind schema (stays on BdStore) instead of risking a native open that would migrate a possibly-shared database; the direct native-open path withholds BD_ALLOW_REMOTE_MIGRATE from the linked library the same way. Default: false (nil). A break-glass GC_BEADS_ALLOW_SCHEMA_BEHIND_MIGRATE env override is registered in internal/rollout (beads.allow_schema_behind_migrate); read the effective value through internal/rollout.Flags.AllowSchemaBehindMigrate, never this field directly. |
| `migrate_command` | string |  |  | MigrateCommand is the migrate step gc's notices name for an existing bd database whose schema is behind the beads library linked into gc (gc start, gc reload and gc doctor's bd-schema check). gc never runs it: migrating an existing database is the operator's consent. It is a one-line Go text/template rendered per database with the fields &#123;&#123;.City&#125;&#125;, &#123;&#123;.Rig&#125;&#125;, &#123;&#123;.ScopeDir&#125;&#125;, &#123;&#123;.BeadsDir&#125;&#125;, &#123;&#123;.Database&#125;&#125;, &#123;&#123;.Host&#125;&#125;, &#123;&#123;.Port&#125;&#125;, &#123;&#123;.Socket&#125;&#125;, &#123;&#123;.Bd&#125;&#125; and &#123;&#123;.Force&#125;&#125; ("--force" where bd takes only the forced verb, else empty; a template without it names the bare verb there, which bd refuses), and a shq function that quotes a value for a POSIX shell. Set it when the city's pinned bd is not the binary to migrate with. Its bd must migrate to the schema of the bd the city pins and no further. Empty uses gc's default: the pinned bd's own `bd migrate schema` (with --force where bd requires it), run from the scope directory with BEADS_DIR pinned to it. Either way the notice keeps bd's other steps around it (stopping and restarting a proxied city, publishing a remote-backed database). A template that does not parse, or that does not render a single line for sample databases, fails config load. |
| `proxied_idle_timeout` | string |  | `30m` | ProxiedIdleTimeout is how long a bd-owned proxied scope's proxy and Dolt child stay up with no connections before bd retires them; the next bd command restarts them. Go duration; "0" means never. A finite value must be at least 1m. Empty uses the default, 30m. It applies to scopes gc initializes (gc init, gc rig add, gc beads city migrate-proxied); bd cannot change an existing scope's value, and gc doctor reports drift. Overridden per rig by beads_proxied_idle_timeout and by the GC_BEADS_PROXIED_IDLE_TIMEOUT environment variable. |
| `native_transport` | string |  | `auto` | NativeTransport selects whether this city's bead stores may open the native Dolt store at all: "off" (this city's stores never open natively; always BdStore, the bd CLI subprocess — logged once at boot) or "auto" (default: native when preflight-eligible, today's behavior). Empty defaults to "auto". Any other value (including "require", which belongs to conditional_writes/guarded_release, not this switch) fails config load. A running city keeps the stores it holds open on the value it read at boot until it restarts; every other open, by a gc command or for a single tick, reads the current value. Under "auto", a native store whose served backend does not advertise an optional operation (batch apply, metadata compare-and-set, delete) degrades that operation alone, with one warning, and keeps every other operation in-process. GC_BEADS_FORCE_FALLBACK remains a deprecated process-wide alias for "off" that overrides every city's value for one release. Enum: `auto`, `off` |
| `ledger_feed` | string |  | `off` | LedgerFeed selects whether the controller tails each bead scope's durable mutation journal to bring writes made outside gc (agents running bd, humans) into its caches within about a second instead of at the next re-scan: "off" (default) or "auto" (tail the scopes whose native or proxied store has the journal active; gc never turns the journal on). Any other value fails config load. Scopes that cannot be tailed stay on the re-scan, and gc doctor reports which. The stores of a non-work [storage] binding, and rigs that share the city's legacy file store, are never tailed: they stay on the re-scan, and gc doctor does not list them. A reload that changes ledger_feed rebuilds the controller's stores. Enum: `off`, `auto` |
| `policies` | map[string]BeadPolicyConfig |  |  | Policies defines per-bead-use storage and garbage-collection defaults. Policy names are interpreted by higher-level systems; unknown names are preserved so packs can stage future policy classes without breaking load. |
| `resilience` | BeadsResilienceConfig |  |  | Resilience configures the transport circuit breaker that guards bd subprocess and store operations ([beads.resilience]). |

## BeadsResilienceConfig

BeadsResilienceConfig holds circuit breaker settings for transport-class bead store failures.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | boolean |  | `true` | Enabled toggles the breaker. Defaults to true. |
| `consecutive_failures` | integer |  | `3` | ConsecutiveFailures is how many consecutive transport-class failures trip the breaker. Defaults to 3. |
| `open_base` | string |  | `1s` | OpenBase is the initial open-state backoff cap as a duration string. Defaults to "1s". |
| `open_max` | string |  | `60s` | OpenMax caps the open-state backoff as a duration string. Defaults to "60s". |
| `half_open_interval` | string |  | `15s` | HalfOpenInterval is the minimum spacing between recovery probes while half-open, as a duration string. Defaults to "15s". |
| `max_inflight_per_scope` | integer |  | `4` | MaxInflightPerScope bounds concurrent bd subprocesses per scope. The admission semaphore blocks the (n+1)th bd call for a scope until one in flight returns, capping the subprocess amplifier (plan item 1.9). Defaults to 4. Non-positive disables the per-scope cap. |
| `max_inflight_global` | integer |  | `16` | MaxInflightGlobal bounds concurrent bd subprocesses across all scopes in the city. Defaults to 16. Non-positive disables the global cap. |
| `max_admission_wait` | string |  | `30s` | MaxAdmissionWait bounds how long the admission semaphore waits for a free slot before failing fast, as a duration string. When the caps are saturated by bd subprocesses wedged on a backend transport timeout, a bounded wait prevents reconcile fan-out from blocking the controller tick indefinitely: an admission that cannot be granted within this window fails like an open breaker (typed ErrStoreUnavailable, zero subprocesses). Defaults to "30s". A non-positive value (e.g. "0s") restores the pre-bound behavior of blocking forever. |

## ChatSessionsConfig

ChatSessionsConfig configures chat session behavior.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `idle_timeout` | string |  |  | IdleTimeout is the duration after which a detached chat session is auto-suspended. Duration string (e.g., "30m", "1h"). 0 = disabled. |
| `grace_period` | string |  |  | GracePeriod is the duration after creation during which a manual session is protected from idle-sleep scale-to-zero. Duration string (e.g., "10m"). Empty = use default (10m). "0" = disabled. |

## ContextAdvisory

ContextAdvisory configures context-pressure guidance.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | boolean |  |  |  |
| `window_tokens` | integer |  |  |  |
| `tiers` | []ContextAdvisoryTier |  |  |  |

## ContextAdvisoryTier

ContextAdvisoryTier is one threshold and message in a context-pressure advisory.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `threshold` | integer |  |  |  |
| `message` | string |  |  |  |
| `enabled` | boolean |  |  |  |

## ConvergenceConfig

ConvergenceConfig holds convergence loop limits.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `max_per_agent` | integer |  | `2` | MaxPerAgent is the maximum number of active convergence loops per agent in each bead store scope. City/HQ and each bound rig enforce the limit independently. 0 means use default (2). |
| `max_total` | integer |  | `10` | MaxTotal is the maximum total number of active convergence loops. 0 means use default (10). |

## DaemonConfig

DaemonConfig holds controller daemon settings.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `formula_v2` | boolean |  | `true` | FormulaV2 enables formula compiler v2 workflow infrastructure: compiler-v2 workflow compilation, batch graph-apply bead creation, and routing to the core pack's control-dispatcher worker. Requires bd with --graph support. Default: ENABLED. A nil pointer means the default-on behavior and is OMITTED from generated configs (so auto-generated city.toml files never pin the default and never accidentally write formula_v2=false); an explicit formula_v2=false (or the deprecated graph_workflows=false alias) is preserved as a non-nil false. Read the effective value via FormulaV2Enabled(), never the field. |
| `graph_workflows` | boolean |  |  | GraphWorkflows is the deprecated predecessor of FormulaV2. Retained for backwards compatibility as an alias. Explicit formula_v2 wins. |
| `patrol_interval` | string |  | `30s` | PatrolInterval is the health patrol interval. Duration string (e.g., "30s", "5m", "1h"). Defaults to "30s". |
| `max_restarts` | integer |  | `5` | MaxRestarts is the maximum number of agent restarts within RestartWindow before the agent is quarantined. 0 means unlimited (no crash loop detection). Defaults to 5. |
| `restart_window` | string |  | `1h` | RestartWindow is the sliding time window for counting restarts. Duration string (e.g., "30s", "5m", "1h"). Defaults to "1h". |
| `session_circuit_breaker` | boolean |  |  | SessionCircuitBreaker enables the named-session respawn circuit breaker. When enabled, the controller suppresses no-progress named-session respawns after the configured restart threshold is exceeded. Legacy only: deprecated and ignored under the v2 reconciler, whose work ladder replaces it. |
| `session_circuit_breaker_max_restarts` | integer |  | `5` | SessionCircuitBreakerMaxRestarts overrides MaxRestarts for the named-session respawn circuit breaker. Nil reuses MaxRestartsOrDefault. 0 disables the circuit breaker even when SessionCircuitBreaker is true. |
| `session_circuit_breaker_window` | string |  | `1h` | SessionCircuitBreakerWindow overrides RestartWindow for the named-session respawn circuit breaker. Empty reuses RestartWindowDuration. |
| `session_circuit_breaker_reset_after` | string |  |  | SessionCircuitBreakerResetAfter is the cooldown before an open named-session breaker resets automatically. Empty defaults to 2 * SessionCircuitBreakerWindowDuration. |
| `shutdown_timeout` | string |  | `5s` | ShutdownTimeout is the time to wait after sending Ctrl-C before force-killing agents during shutdown. Duration string (e.g., "5s", "30s"). Set to "0s" for immediate kill. Defaults to "5s". |
| `dolt_stop_timeout` | string |  | `30s` | DoltStopTimeout is the SIGTERM→SIGKILL grace period for the managed dolt subprocess during stop, unregister, restart, and startup/recovery cleanup. Independent of ShutdownTimeout (which gates agent drain) so a slow session drain cannot steal dolt's flush window. Duration string (e.g., "30s", "1m"). A too-short value risks SIGKILL during a journal index update or manifest rotation, which corrupts dolt's chunk journal (see gastownhall/gascity#2090). Defaults to "30s", which absorbs the longest observed flush window on commodity SSDs without unduly delaying unregister. Set to "0s" for immediate SIGKILL with no grace. Negative values are rejected at config load. Note: when a city is stopped via the controller (`gc stop` while a controller is running), the standalone controller-stop wait budget is `shutdown_timeout` + 15s (20s at the default `shutdown_timeout` of "5s"); a `dolt_stop_timeout` larger than that budget can be cut short on that path even though the direct stop/unregister path always honors the full grace. |
| `dolt_unresponsive_restart_after` | string |  | `180s` | DoltUnresponsiveRestartAfter is how long recovery observes an owned, live, listening managed dolt server that keeps failing SQL probes before it stops and restarts that server. A probe that times out under load says nothing about whether the server answers a moment later, so a single failure no longer restarts it. The window is measured in wall time for one server instance (PID, process start time, and port). Duration string (e.g., "180s", "5m"). Defaults to "180s". Set to "0s" to restart on the first failed probe. Negative values are rejected at config load; malformed values warn and fall back to the default. If a fragment listed in `include` defines `[daemon]`, its table replaces the root's, so set this key in that fragment. |
| `dolt_start_address_in_use_retry_window` | string |  | `30s` | DoltStartAddressInUseRetryWindow is how long the managed dolt start path waits on the originally requested port when dolt reports it in use ("address already in use", or "Port N already in use." from dolt 2.3.3) before falling back to a higher port. The common cause is a TIME_WAIT socket left by an abrupt stop of a sibling dolt subprocess (external SIGTERM, supervisor restart, OOM kill); on Linux the listening-socket slot typically frees within ~30s. Falling back immediately publishes the rebound port to provider state, after which `recoverManagedDoltShouldReuseExisting` keeps accepting the rebound instance as canonical and consumers hardcoded to the original port stay broken until the orphan is killed. Duration string (e.g., "30s", "1m"). Set to "0s" to disable the retry (legacy fall-back- immediately behavior). Defaults to "30s". Each port is waited on at most once per startManagedDoltProcessWithOptions invocation, so the worst-case wall time per startup is bounded by (DoltStartAddressInUseRetryWindow + per-attempt-startup) × min(5, distinct-ports-tried) rather than DoltStartAddressInUseRetryWindow × 5. Negative values are rejected at config load. |
| `wisp_gc_interval` | string |  |  | WispGCInterval is how often the garbage collector for wisps runs. A wisp is an ephemeral bead produced by a v1 formula run; this knob controls how often the closed ones are swept. Duration string (e.g., "5m", "1h"). Wisp GC is disabled unless both WispGCInterval and WispTTL are set. |
| `wisp_ttl` | string |  |  | WispTTL is how long a closed wisp (an ephemeral v1 formula-run bead) survives before being purged. Go duration string (e.g., "24h", or "168h" for seven days). Day units are not accepted: a value such as "7d" does not parse, so `gc start --foreground` refuses it and otherwise wisp GC stays disabled. Wisp GC is disabled unless both WispGCInterval and WispTTL are set. |
| `drift_drain_timeout` | string |  | `2m` | DriftDrainTimeout is the maximum time to wait for an agent to acknowledge a drain signal during a config-drift restart. If the agent doesn't ack within this window, the controller force-kills and restarts it. Duration string (e.g., "2m", "5m"). Defaults to "2m". |
| `drift_deferral_escalate_after` | string |  | `1h` | DriftDeferralEscalateAfter is how long a config-drift restart may stay deferred behind a seat's held work before the controller emits one escalated session.config_drift_deferred event for the episode. The escalation is a signal only: it never drains, restarts or kills the session. Positive Go duration string (e.g., "30m", "4h"). Defaults to "1h". |
| `observe_paths` | []string |  |  | ObservePaths lists extra directories to search for Claude JSONL session files (e.g., aimux session paths). The default search path (~/.claude/projects/) is always included. |
| `probe_concurrency` | integer |  | `8` | ProbeConcurrency bounds the number of concurrent bd subprocess probes issued by the pool scale_check and work_query paths. bd serializes on a shared dolt sql-server, so unbounded parallelism causes contention. Nil (unset) defaults to 8. Set higher for workspaces with a fast dedicated dolt server, or lower to reduce contention on slow storage. |
| `max_wakes_per_tick` | integer |  | `5` | MaxWakesPerTick caps how many sessions the reconciler may start in a single tick. Fresh generic pool session-bead creation uses the same budget so the controller does not materialize more ordinary pool sessions than it can wake. Bounded dependency-floor prerequisites are exempt. Nil (unset) defaults to 5. Values &lt;= 0 are treated as the default — set a positive integer to override. |
| `nudge_dispatcher` | string |  | `legacy` | NudgeDispatcher selects how queued nudges get delivered to running sessions. "legacy" (default) auto-spawns a per-session `gc nudge poll` process that polls the file-backed queue every 2s. "supervisor" runs the delivery loop inside the city runtime instead, with a unix-socket wake fast path triggered by enqueue, eliminating the per-session bd shellout storm. Enum: `legacy`, `supervisor` |
| `session_reconciler` | string |  |  | SessionReconciler selects the controller's session reconciler. Unset (default) runs the keyed "v2" reconciler when the city can run it, and falls back to "legacy", the tick reconciler, with a warning naming why when it cannot: a feature v2 does not support yet (agent depends_on or max_session_age, [chat_sessions] idle_timeout, a session provider other than tmux, acp or subprocess), conditional writes turned off, or a sessions or graph class store that is not on a sqlite-beads binding. "v2" runs v2 or refuses to start: a controller configured with it and such a feature does not start. "legacy" always runs the tick reconciler. The gc-enterprise values "off", "auto" and "require" are deprecated aliases for "legacy". Boot-latched: a change applies at the next controller restart. Enum: `legacy`, `v2`, `off`, `auto`, `require` |
| `work_ladder` | string |  | `on` | WorkLadder selects how the v2 reconciler paces outstanding work on pool seats. "on" (default) runs the work-progress ladder: nudges back off from 3 to 60 minutes and never stop, a started claim is recycled at most once and then escalated, and an unstarted claim is released after its third unanswered nudge (a nudge the seat could not take, such as one held at a permission prompt, does not count). A claim whose metadata gc.awaiting_human names its seat (the seat asked a person and waits on their decision) is never recycled or released. While the seat's turns show its newest turn completed, it is nudged only daily, which takes up an answer that started no turn; any other reading (a turn open, a failed, canceled or status-less newest turn, no turn, turns that cannot be read) keeps it nudged hourly, so an answer whose turn died is redriven. A seat whose provider refuses its turns with a rate limit (two in a row, as its own transcript records them, the newest after a nudge it took) is paced as on a degraded provider, and once a nudge it took since is refused too, 10 minutes or more after the first refusal, it is restarted on a fresh conversation once, keeping its claims, at most one seat per provider per 30 minutes and once per seat per hour. While a person is attached or its work awaits a person, the restart waits and one alert says so. If the fresh conversation is refused too (or the refusal is a spent usage quota), one alert names the provider and the seat stays paced until its provider serves it. Every move is a work.rate_limited event, on which a pack may hold the provider through provider-health.json. Seats whose turns cannot be read are judged on their activity alone. "off" runs the three backstops it replaced (idle-claim, continuation, execution) instead: the rollback. Read on every pass, so a config reload applies. Legacy ignores it. Enum: `on`, `off` |
| `auto_restart_on_drift` | boolean |  | `true` | AutoRestartOnDrift controls whether `gc start` automatically restarts the supervisor when it detects the running supervisor's binary or pack snapshot has drifted from on-disk state. Nil (unset) defaults to true — operators get the correct-by-default behavior. Set to false as a global kill switch (e.g., for production cities where a rebuild on the host should not auto-restart the supervisor). |
| `auto_reap_closed_bead_worktrees` | boolean |  | `false` | AutoReapClosedBeadWorktrees controls whether the reconciler patrol automatically removes per-bead git worktrees once their associated work bead reaches closed status. Only worktrees with a clean working tree and no commits that removal would orphan — commits reachable from no branch, tag, or remote-tracking ref — are removed; push state is deliberately not the test, since `git worktree remove` deletes the checkout and not refs/heads. Unsafe worktrees are logged as warnings and left in place for operator review. Session home directories (agent template directories) are never touched. Defaults to false. Set to true to enable automated worktree cleanup. |
| `auto_reap_closed_bead_worktrees_dry_run` | boolean |  | `false` | AutoReapClosedBeadWorktreesDryRun makes the reconciler patrol run the full worktree-reap classification each tick — discovery, closed-bead match, liveness gate, and git-safety probes — but emit bead.worktree.reap_skipped events describing what it WOULD reap and what it protected, without removing anything. This is the safe staged-rollout surface: an operator enables dry-run first, confirms via `gc events` that no live worktree appears in the would-reap set, then enables AutoReapClosedBeadWorktrees for real removal. Those events are edge-triggered: each worktree is reported when the patrol first classifies it and again whenever its verdict changes, not once per tick, so the would-reap set is complete right after dry-run is enabled rather than reprinted every sweep. Dry-run has no effect when AutoReapClosedBeadWorktrees is already true (real removal supersedes it). Defaults to false. |
| `auto_reap_closed_bead_worktrees_min_age_minutes` | integer |  | `10` | AutoReapClosedBeadWorktreesMinAgeMinutes is the minimum worktree age, in minutes, before a closed-bead worktree becomes eligible for reap classification at all (borrow-veto scan and beyond). This quarantines a worktree against the race between its creation and its owning bead's gc.work_dir/work_dir metadata being stamped by the next reconcile pass — without it, a just-created worktree could look unclaimed to the borrow-veto scan before the metadata that would protect it has been written. Nil (unset) defaults to DefaultAutoReapClosedBeadWorktreesMinAgeMinutes. Zero disables the quarantine entirely (every closed-bead worktree is immediately eligible for the rest of the gate chain, regardless of age). |
| `start_ready_timeout` | string |  | `5m` | StartReadyTimeout is how long `gc start` and `gc register` wait for the supervisor to report the city as Running. Cities with many registered or adopted sessions take longer to start because the per-tick wake budget (max_wakes_per_tick) throttles startup: wall time to wake N sessions is roughly ceil(N / max_wakes_per_tick) * patrol_interval. At the defaults (5 wakes / 30s), ~40 sessions need ~4 minutes. Duration string (e.g., "5m", "10m"). Defaults to DefaultStartReadyTimeout (5m). When set, this value replaces the default start/register budget; [session].startup_timeout may still extend the effective wait for a slow single session. |
| `tick_debounce` | string |  |  | TickDebounce coalesces bursty event-driven ticks (pokeCh, controlDispatcherCh) within this window. A first event in a quiet period arms a timer; subsequent events arriving before the timer fires are dropped (the single delayed tick re-reads authoritative state covering all collapsed events). Zero (the default) disables debouncing — each event fires its own tick, matching pre-existing behavior. Duration string (e.g., "250ms", "500ms"). Trade-off: adds tick latency up to this value when set. |
| `auto_prune_worker_dir` | boolean |  | `true` | AutoPruneWorkerDir controls whether the reconciler removes a pool-managed session's worker_dir (agent worktree) after the session bead is closed. Removal is gated on: path lives under the city's .gc/worktrees/ tree, not a managed worktree (one gc worktree ensure provisioned, which only its owner removes), clean working tree, no unpushed commits. Nil (unset) defaults to true so pool worktrees do not accumulate without bound across pool recycles. Set to false to retain worktrees for post-session diagnostics. |

## DoctorConfig

DoctorConfig holds settings for the gc doctor surface.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `worktree_rig_warn_size` | string |  | `10GB` | WorktreeRigWarnSize is the per-rig warning threshold for a worktree population's total disk footprint. Reported by the worktree-disk-size check for .gc/worktrees/&lt;rig&gt;/, and by the rig:&lt;rig&gt;:worktrees check for the per-bead worktrees at &lt;rig&gt;/worktrees/. Go-style human size string ("10GB", "500MB"). Empty or unparseable falls back to the default (10 GB). |
| `worktree_rig_error_size` | string |  | `50GB` | WorktreeRigErrorSize is the per-rig error threshold. When a rig worktree population exceeds this, the reporting check errors rather than warns. Empty or unparseable falls back to the default (50 GB). |
| `nested_worktree_prune` | boolean |  | `false` | NestedWorktreePrune escalates the nested-worktree-prune check from warning to error severity when safely-prunable nested worktrees are present, so CI / scripted doctor runs fail until the operator runs `gc doctor --fix`. Actual removal still requires --fix; this flag does not auto-prune. Safety is enforced by mechanical checks (no uncommitted changes, no unpushed commits) — never by role identity. |
| `check` | []LocalDoctorCheck |  |  | Checks holds city-local inline doctor checks declared via [[doctor.check]] in city.toml. |

## DoltConfig

DoltConfig holds optional dolt server overrides.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `port` | integer |  | `0` | Port is the dolt server port. 0 means use ephemeral port allocation (hashed from city path). Set explicitly to override. |
| `host` | string |  | `localhost` | Host is the dolt server hostname. Defaults to localhost. |
| `archive_level` | integer |  | `0` | ArchiveLevel controls Dolt's auto_gc archive aggressiveness. 0 disables archive compaction (lower CPU on startup). 1 enables archive compaction (higher CPU on startup). nil (omitted) defaults to 0. |
| `auto_gc_enabled` | boolean |  | `true` | AutoGCEnabled toggles Dolt's incremental auto-GC on the managed sql-server. Auto-GC bounds the noms journal so it never reaches GB scale, which shrinks both the unclean-stop corruption window and the recovery blast radius. nil (omitted) defaults to true. |
| `max_connections` | integer |  | `256` | MaxConnections overrides the managed Dolt listener max_connections. 0 means use the managed default. |
| `read_timeout_millis` | integer |  | `120000` | ReadTimeoutMillis overrides the managed Dolt listener read_timeout_millis. 0 means use the managed default. |
| `write_timeout_millis` | integer |  | `300000` | WriteTimeoutMillis overrides the managed Dolt listener write_timeout_millis. 0 means use the managed default. |
| `wait_timeout_seconds` | integer |  | `30` | WaitTimeoutSeconds overrides the managed server's wait_timeout system variable. Despite the name, wait_timeout does not currently reap idle connections -- measured inert on dolt 2.2.3 for #5383 (see DefaultDoltWaitTimeoutSeconds); read_timeout is the only reaper. The knob is kept and still emitted regardless: it is harmless, and becomes correct the moment dolt implements it. Before this field existed the only way to set it was GC_DOLT_WAIT_TIMEOUT in the supervisor's process environment, which no city.toml could express and no shell-invoked restart inherited — so a restart from an operator shell silently rewrote the value. 0 (omitted) means use the managed default. |
| `dolt_lock_release_timeout` | string |  | `1m` | DoltLockReleaseTimeout is how long managed-dolt lifecycle operations wait for dolt's on-disk exclusive store locks (the root-level `&lt;data_dir&gt;/.dolt/noms/LOCK` and per-database `&lt;data_dir&gt;/&lt;db&gt;/.dolt/noms/LOCK` forms) to be released by a prior server process before failing closed. The start path refuses to launch a second `dolt sql-server` against a data_dir whose lock is still held — a prior instance that is shutting down holds the lock until its chunk journal is flushed, and binding before release corrupts the journal (see gastownhall/gascity#3174). The stop path uses the same window to wait for lock release after process exit before reporting success. Duration string (e.g., "1m", "90s"). Defaults to "1m", which covers the flush window of multi-GB journals on commodity SSDs. Set to "0s" to probe once with no wait (still fail-closed when held). Negative values are rejected at config load. The managed lifecycle also projects this value into the gc-beads-bd.sh shell fallback as GC_DOLT_LOCK_RELEASE_TIMEOUT_MS (milliseconds), so both paths honor the configured window. |

## DoltMaintenance

DoltMaintenance configures the periodic Dolt store maintenance loop, which is observe-only: each cycle runs the disk-space pre-flight and records run history and events — it takes no backup snapshot and runs no CALL DOLT_GC, so a completed run does not mean the store was compacted.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | boolean |  |  | Enabled toggles the maintenance loop. Defaults to false (opt-in). |
| `interval` | string |  | `168h` | Interval is the cadence between maintenance runs as a duration string (e.g., "168h"). Defaults to 168h (weekly). |
| `alert_to` | string |  |  | AlertTo is the agent identity to mail on failure (e.g., "gascity/mayor"). Empty disables alert mail. It has no effect while the loop is observe-only: an observe-only cycle cannot fail, so no alert mail is sent. |
| `gc_timeout` | string |  | `10m` | GCTimeout is the intended ceiling for CALL DOLT_GC() as a duration string. Defaults to 10m. It has no effect while the loop is observe-only. |

## EventsConfig

EventsConfig holds events provider settings.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `provider` | string |  |  | Provider selects the events backend: "fake", "fail", "exec:&lt;script&gt;", or "" (default: file-backed JSONL). |
| `rotation` | EventsRotationConfig |  |  | Rotation configures file-backed JSONL rotation. Defaults are applied by EventsRotationConfig helper methods when this table is absent. |
| `mirror` | EventsMirrorConfig |  |  | Mirror configures an optional second copy of the city's event log, written outside .gc so a log shipper can read it. Absent or with an empty path, nothing is mirrored. |

## EventsMirrorConfig

EventsMirrorConfig configures the events mirror: a JSONL file outside the city's .gc directory that receives a copy of every line of .gc/events.jsonl, for a log shipper that may not enter .gc (which gc keeps at 0700).

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `path` | string |  |  | Path is the absolute path of the mirror file, outside the city's .gc directory. Its directory must already exist and be writable only by the city's user: gc creates only the file and never creates or changes the directory. gc writes only a regular file there: it does not follow a symbolic link at the path. Empty disables the mirror. Read when the controller opens the city's event log: a change takes effect at the next controller start. |
| `mode` | string |  | `0640` | Mode is the octal permission of the mirror file as a quoted string, for example "0640"; an unquoted TOML integer (0o640) is a type error that stops the config from loading. gc creates the file with it and sets it on every open. Defaults to "0640". The file's group follows the directory's: give the directory the shipper's group with the setgid bit (mode 2750) so the file inherits it. |
| `max_size_bytes` | integer |  | `104857600` | MaxSizeBytes is the size at which the mirror is renamed to &lt;path&gt;.1 (replacing the previous one) and a new file is started, so it stays under about twice this on disk. 0 turns gc's mirror rotation off for an external logrotate, which may rename the file away or copytruncate it. Defaults to 104857600 (100 MiB). |

## EventsRotationConfig

EventsRotationConfig holds file-backed events rotation settings.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | boolean |  | `true` | Enabled controls automatic size-triggered rotation. Defaults to true. |
| `max_size_bytes` | integer |  | `268435456` | MaxSizeBytes is the active events.jsonl size threshold. Defaults to DefaultEventsRotationMaxSizeBytes. |
| `check_interval_records` | integer |  | `1024` | CheckIntervalRecords is the number of records between size checks. Defaults to DefaultEventsRotationCheckIntervalRecords. |
| `check_interval_seconds` | integer |  | `60` | CheckIntervalSeconds is the time backstop between size checks. Defaults to DefaultEventsRotationCheckIntervalSeconds. |
| `archive_retain_age` | string |  |  | ArchiveRetainAge is an optional Go duration. Empty keeps all archives. |

## ExtMsgConfig

ExtMsgConfig configures the external-messaging fabric.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `default_route` | []ExtMsgDefaultRoute |  |  | DefaultRoutes map inbound conversations that have no binding and no group route to a configured agent, keyed by provider and optionally narrowed to one adapter account. The first matching inbound message binds the conversation to the agent (an agent-name binding), so the route is sticky until rebound or unbound. |

## ExtMsgDefaultRoute

ExtMsgDefaultRoute routes unbound inbound conversations from one external messaging provider (and optionally a single adapter account) to a configured agent.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `provider` | string | **yes** |  | Provider is the external messaging provider name as registered by the adapter (e.g. "telegram"). Required. |
| `account_id` | string |  |  | AccountID narrows the route to one adapter account. Empty matches every account of the provider that has no account-specific route. |
| `agent` | string | **yes** |  | Agent is the configured agent identity to route to. It must resolve to a configured named session so the delivery layer can cold-wake a session for it. |

## FormulasConfig

FormulasConfig is the legacy [formulas] table with no supported fields: authored [formulas].dir is rejected at config load (use the well-known formulas/ directory instead), and gc doctor flags any declaration as a fixable v2-formulas-dir error.

## GitHubConfig

GitHubConfig groups GitHub-facing repository monitor declarations.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `pr_monitor` | []GitHubPRMonitor |  |  | PRMonitors declares GitHub pull-request readiness monitors. |

## GitHubPRMonitor

GitHubPRMonitor declares how one repository/base-branch set is monitored and where durable repair work should be routed when readiness fails.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the stable monitor identity used by patches and diagnostics. |
| `owner` | string | **yes** |  | Owner is the GitHub repository owner or organization. |
| `repo` | string | **yes** |  | Repo is the GitHub repository name. |
| `base_branches` | []string | **yes** |  | BaseBranches lists the base branches this monitor owns. |
| `rig` | string | **yes** |  | Rig is the Gas City rig that owns repair work for this repository. |
| `authors` | []string |  |  | Authors is an optional fail-closed allow-list of GitHub author logins. When empty, the monitor acts on every open PR against the monitored repo/base branches (the historical behavior). When non-empty, the monitor acts ONLY on PRs whose author login exactly (case-sensitively) matches an allowed value; a PR with an unresolved or empty author is skipped. This lets an operator scope the native monitor to their own PRs so it cannot mint repair beads for other contributors' pull requests. |
| `notify` | []string |  |  | Notify lists session or mail recipients for readiness notifications. |
| `repair_route` | string | **yes** |  | RepairRoute is the operator-supplied route target for repair work. |
| `repair_workflow` | string |  |  | RepairWorkflow is the formula attached to repair beads created for this monitor. Empty defaults to the standard polecat repair workflow so routed repair work carries the branch/test/push/refinery steps instead of sitting as a raw routed task. |
| `webhook_secret_env` | string |  |  | WebhookSecretEnv is the environment variable containing the webhook HMAC secret. The secret value itself must not be stored in city.toml. |
| `webhook_secret_key` | string |  |  | WebhookSecretKey is an optional stable key for identifying the webhook secret during rotation. When omitted, WebhookSecretEnv is the key. |
| `poll_interval` | string |  |  | PollInterval optionally enables bounded polling/backfill cadence. |
| `merge_queue` | string |  |  | MergeQueuePolicy controls merge-queue signal handling. Empty defaults to "observe"; valid values are "ignore", "observe", and "repair". Enum: `ignore`, `observe`, `repair` |

## GitHubPRMonitorPatch

GitHubPRMonitorPatch modifies an existing GitHub PR readiness monitor by name.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the monitor identity to patch. |
| `owner` | string |  |  | Owner overrides the GitHub repository owner or organization. |
| `repo` | string |  |  | Repo overrides the GitHub repository name. |
| `base_branches` | []string |  |  | BaseBranches replaces the monitored base branch list. An empty list clears the field and will fail validation unless another patch fills it. |
| `rig` | string |  |  | Rig overrides the owning rig. |
| `notify` | []string |  |  | Notify replaces notification recipients. An empty list clears recipients. |
| `notify_append` | []string |  |  | NotifyAppend appends notification recipients after Notify replacement. |
| `repair_route` | string |  |  | RepairRoute overrides the repair route target. |
| `repair_workflow` | string |  |  | RepairWorkflow overrides the formula attached to repair beads. |
| `webhook_secret_env` | string |  |  | WebhookSecretEnv overrides the env var containing the webhook secret. |
| `webhook_secret_key` | string |  |  | WebhookSecretKey overrides the stable webhook secret key. |
| `poll_interval` | string |  |  | PollInterval overrides the optional polling cadence. |
| `merge_queue` | string |  |  | MergeQueuePolicy overrides merge-queue signal handling. Enum: `ignore`, `observe`, `repair` |

## Import

Import defines a named import of another pack.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `source` | string | **yes** |  | Source is the durable authored pack location: a local path, a remote git URL, or a dereferenceable GitHub tree URL for a pack below a repository root, such as "https://github.com/org/repo/tree/main/packs/foo". Registry handles are lookup-only in this release wave; authored [imports.*] entries store the resolved source plus optional version. |
| `version` | string |  |  | Version is an optional semver constraint for git-backed imports (e.g., "^1.2"). Empty for local paths. "sha:&lt;hex&gt;" pins a specific commit. |
| `agents_exclude` | []string |  |  | AgentsExclude removes named agent templates from this import edge. Selectors are matched against each agent's local name before the import binding is applied; other imported resources remain visible. |

## K8sConfig

K8sConfig holds native K8s session provider settings; identity fields run_as_user, run_as_group, and fs_group cannot be combined with LINUX_USERNAME, including through GC_K8S_* environment overrides.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `namespace` | string |  | `gc` | Namespace is the K8s namespace for agent pods. Default: "gc". |
| `image` | string |  |  | Image is the container image for agents. |
| `context` | string |  |  | Context is the kubectl/kubeconfig context. Default: current. |
| `run_as_user` | integer |  |  | RunAsUser is an optional numeric UID for generated agent pods. When unset, Kubernetes admission may assign a UID; otherwise the image's numeric non-root fallback is used. Gas City does not allocate UIDs. |
| `run_as_group` | integer |  |  | RunAsGroup is an optional primary GID for generated agent pods. When unset, the image or cluster policy supplies the group identity. For a nonzero value, generated pods also join supplementary group 0 so image-layer HOME and prebaked workspace paths remain writable without changing the primary GID. |
| `fs_group` | integer |  |  | FSGroup is an optional supplemental filesystem GID. It lets kubelet make mounted workspace volumes writable by the pod's non-root identity. |
| `cpu_request` | string |  | `500m` | CPURequest is the pod CPU request. Default: "500m". |
| `mem_request` | string |  | `1Gi` | MemRequest is the pod memory request. Default: "1Gi". |
| `cpu_limit` | string |  | `2` | CPULimit is the pod CPU limit. Default: "2". |
| `mem_limit` | string |  | `4Gi` | MemLimit is the pod memory limit. Default: "4Gi". |
| `prebaked` | boolean |  |  | Prebaked skips init container staging and EmptyDir volumes when true. Use with images built by `gc build-image` that have city content baked in. |
| `secret_env` | []K8sSecretEnv |  |  | SecretEnv projects Kubernetes Secret keys into named container env vars. A non-empty list replaces the default GITHUB_TOKEN projection. |
| `secret_mounts` | []K8sSecretMount |  |  | SecretMounts mounts Kubernetes Secrets read-only into the agent container. A non-empty list replaces the default claude-credentials mount. |
| `channel_endpoint` | string |  |  | ChannelEndpoint enables the runtime channel. Default: empty (off). Pods dial this wss URL verbatim and need egress to it. A host is required; explicit ports range from 1 to 65535. Userinfo, queries, fragments and unspecified IP addresses are refused. Env: GC_K8S_CHANNEL_ENDPOINT. CLI commands that build their own provider cannot reach pods that use the channel until those commands use the API. Do not enable it in a production city before P3. Changes take effect at the next city start and reach a pod at its next launch. An in-cluster orchestrator needs an operator-supplied Service, pod egress rule and master-key Secret mount. Gas City supplies no orchestrator Deployment; a default-deny egress policy must allow this endpoint. |
| `channel_listen` | string |  |  | ChannelListen overrides the hub bind address with an IP literal and port (1-65535), without an IPv6 zone. Default: the endpoint's literal IP and explicit port; a hostname endpoint requires an explicit listen address. An explicit wildcard exposes the port on every interface. Env: GC_K8S_CHANNEL_LISTEN. |
| `channel_trust` | string |  | `pinned` | ChannelTrust selects pinned or system TLS trust. Default: pinned. Env: GC_K8S_CHANNEL_TRUST. Enum: `pinned`, `system` |
| `channel_tls_cert_file` | string |  |  | ChannelTLSCertFile is an absolute certificate-chain path for system trust only. Default: unset; required with system trust. Env: GC_K8S_CHANNEL_TLS_CERT_FILE. |
| `channel_tls_key_file` | string |  |  | ChannelTLSKeyFile is an absolute private-key path for system trust only. Default: unset; required with system trust. Env: GC_K8S_CHANNEL_TLS_KEY_FILE. |
| `channel_master_key_file` | string |  |  | ChannelMasterKeyFile is the absolute master-key path. Default: the city's .gc/secrets/channel/master.key. Per-launch keys derive from it; replacing or losing it prevents running channel pods from authenticating until they are relaunched. Env: GC_K8S_CHANNEL_MASTER_KEY_FILE. |
| `channel_ping_interval` | string |  | `5s` | ChannelPingInterval is a duration greater than zero and at most 1m. Default: 5s. Env: GC_K8S_CHANNEL_PING_INTERVAL. |
| `channel_missed_pings` | integer |  | `3` | ChannelMissedPings is the missed-ping count, from 1 to 10. Default: 3. Env: GC_K8S_CHANNEL_MISSED_PINGS. |
| `channel_exec_deadline` | string |  | `30s` | ChannelExecDeadline is a duration greater than zero and at most 1h. Default: 30s. Env: GC_K8S_CHANNEL_EXEC_DEADLINE. |
| `channel_cancel_grace` | string |  | `2s` | ChannelCancelGrace is a duration greater than zero and at most 1m. Default: 2s. Env: GC_K8S_CHANNEL_CANCEL_GRACE. |
| `channel_reconnect_min` | string |  | `1s` | ChannelReconnectMin is a duration greater than zero and at most 10m. Default: 1s. Env: GC_K8S_CHANNEL_RECONNECT_MIN. |
| `channel_reconnect_max` | string |  | `30s` | ChannelReconnectMax is a duration greater than zero, at most 10m and at least ChannelReconnectMin. Default: 30s. Env: GC_K8S_CHANNEL_RECONNECT_MAX. |
| `channel_max_inflight` | integer |  | `4` | ChannelMaxInflight is the concurrent exec count, from 1 to 64. Default: 4. Env: GC_K8S_CHANNEL_MAX_INFLIGHT. |
| `channel_output_cap_bytes` | integer |  | `524288` | ChannelOutputCapBytes bounds raw exec output from 1 to 1048576 bytes. Default: 524288. Env: GC_K8S_CHANNEL_OUTPUT_CAP_BYTES. |
| `channel_handshake_deadline` | string |  | `10s` | ChannelHandshakeDeadline is a duration greater than zero and at most 1m. Default: 10s. Env: GC_K8S_CHANNEL_HANDSHAKE_DEADLINE. |
| `channel_hello_cap_bytes` | integer |  | `4096` | ChannelHelloCapBytes bounds hello from 1 to 1048576 bytes. Values below the real hello size make the hub refuse every box. Default: 4096. Env: GC_K8S_CHANNEL_HELLO_CAP_BYTES. |
| `channel_max_pre_auth` | integer |  | `64` | ChannelMaxPreAuth bounds unauthenticated connections from 1 to 1024. Default: 64. Env: GC_K8S_CHANNEL_MAX_PRE_AUTH. |
| `channel_first_connection_timeout` | string |  | `30s` | ChannelFirstConnectionTimeout bounds the first box connection wait after pod setup, as a duration greater than zero and at most 10m. Default: 30s. Set session.startup_timeout above pod startup, setup and this window, or the outer deadline's generic error wins. This value stays outside the mounted box settings. Env: GC_K8S_CHANNEL_FIRST_CONNECTION_TIMEOUT. |

## K8sSecretEnv

K8sSecretEnv describes a Secret key projected into a container environment variable.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  |  |
| `secret` | string | **yes** |  |  |
| `key` | string | **yes** |  |  |

## K8sSecretMount

K8sSecretMount describes a Secret mounted read-only into an agent container.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `secret` | string | **yes** |  |  |
| `mount_path` | string | **yes** |  |  |

## LocalDoctorCheck

LocalDoctorCheck is a city-local doctor check declared inline in city.toml via [[doctor.check]].

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the bare check name. The SDK injects the "local:" prefix; do not include it here. |
| `script` | string | **yes** |  | Script is the path to the check script, relative to the city root. Execution registration enforces containment within the city directory. |
| `description` | string |  |  | Description is optional human-readable text shown in verbose output. |
| `fix` | string |  |  | Fix is the optional path to a remediation script, relative to the city root. |

## MailConfig

MailConfig holds mail provider settings.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `provider` | string |  |  | Provider selects the mail backend: "fake", "fail", "exec:&lt;script&gt;", or "" (default: beadmail). |
| `retention_ttl` | string |  |  | RetentionTTL has two consumers: it is how long read messages are retained before purge, and how long a read mail bead stays open before the nudge-mail sweep closes it. Empty or "0" disables read-message purge. The sweep distinguishes the two: empty leaves it at its own 60-minute default, while "0" disables its mail-close phase. |
| `unread_retention_ttl` | string |  |  | UnreadRetentionTTL is how long a never-read mail bead stays open before the nudge-mail sweep closes it. Empty or "0" disables the unread-mail phase; it is opt-in so unread mail is never closed by default. Closing is not reclaiming: a closed unread mail bead stays in the store, addressable by ID, and is reclaimed only by the reaper's closed-wisp purge on bd 1.3.1 or newer; on an older bd it is retained indefinitely. |

## MaintenanceConfig

MaintenanceConfig groups periodic store-maintenance subsections.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `dolt` | DoltMaintenance |  |  | Dolt configures the periodic Dolt store maintenance loop. The loop is observe-only for now: it takes no backup snapshot and runs no CALL DOLT_GC. |

## ModelPricing

ModelPricing is a complete pricing entry for a (Provider, Model) pair.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `provider` | string | **yes** |  | Provider is the LLM provider label (e.g. "claude", "codex", "gemini"). |
| `model` | string | **yes** |  | Model is the provider-specific model identifier (e.g. "claude-opus-4-8"). |
| `tier` | Tier | **yes** |  | Tier holds the per-token-type rates. |
| `last_verified` | string | **yes** |  | LastVerified is the date these rates were confirmed (YYYY-MM-DD). |

## NamedSession

NamedSession defines a canonical persistent session backed by an agent template.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string |  |  | Name is the configured public session identity. When omitted, Template remains the compatibility identity. |
| `template` | string | **yes** |  | Template is the referenced agent template name. Root declarations may target imported agents via "binding.agent". |
| `scope` | string |  |  | Scope defines where this named session is instantiated in pack expansion: "city" (one per city) or "rig" (one per rig). Omit the field for an unscoped session instantiated in both city and rig expansion contexts. Enum: `city`, `rig` |
| `dir` | string |  |  | Dir is the identity prefix for rig-scoped named sessions after pack expansion. Empty means city-scoped. |
| `mode` | string |  |  | Mode controls when the controller ensures this named session is live. "on_demand" (default): reserve identity and materialize when work or an explicit reference requires it. "always": keep the canonical session controller-managed. Note: mode="always" is independent of min_active_sessions; both produce sessions, and gc doctor reports accidental duplicate-pool combinations. Enum: `on_demand`, `always` |

## NamedSessionPatch

NamedSessionPatch modifies an existing named session identified by canonical name or, for compatibility, by an unambiguous template.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `dir` | string |  |  | Dir is the targeting key. Empty targets a city-scoped named session. |
| `name` | string |  |  | Name is the canonical named-session identity. Use this to disambiguate sessions that share the same template. |
| `template` | string |  |  | Template is a compatibility targeting key when Name is omitted. |
| `mode` | string |  |  | Mode overrides the named-session controller mode ("on_demand" or "always"). Enum: `on_demand`, `always` |

## OpsConfig

OpsConfig holds the operation-journal rollout gates, which record the requests a session receives as ops beside their unchanged legacy execution, and Authoritative, the conversation lane's switch, which is not a gate.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `content` | string |  | `auto` | Records message deliveries (session submit and messages, nudge, mail notify) as message ops. "auto" is the default for all three gates. Left unset, it records only over a SQLite sessions store and runs unrecorded, quietly, over any other (a Dolt-served one included). Set to "auto", it records where the store can and warns where it cannot; a store served through bd can record once that bd supports --if-revision, which no released bd does yet. "off" records nothing. "require" (opt-in) refuses a request it cannot record before any effect. A change takes effect at the next process start. With message listed in authoritative, a surface that proposes lane message ops (the API's submit and messages, a provider session create's initial message, extmsg member notices, gc session nudge, gc session submit, planner notices) is not governed by this gate. Enum: `off`, `auto`, `require` |
| `control` | string |  | `auto` | Records interrupt (stop) and respond requests as ops. "auto" is the default. Left unset, it records only over a SQLite sessions store and runs unrecorded, quietly, over any other (a Dolt-served one included). Set to "auto", it records where the store can and warns where it cannot; a store served through bd can record once that bd supports --if-revision, which no released bd does yet. "off" records nothing. "require" (opt-in) refuses a request it cannot record before any effect. A change takes effect at the next process start. A kind [ops] authoritative lists is a lane op instead, which this gate does not govern. Enum: `off`, `auto`, `require` |
| `lifecycle` | string |  | `auto` | Records wake, suspend, reset (restart), kill and close requests as ops. "auto" is the default. Left unset, it records only over a SQLite sessions store and runs unrecorded, quietly, over any other (a Dolt-served one included). Set to "auto", it records where the store can and warns where it cannot; a store served through bd can record once that bd supports --if-revision, which no released bd does yet. "off" records nothing. "require" (opt-in) refuses a request it cannot record before any effect. A change takes effect at the next process start. Enum: `off`, `auto`, `require` |
| `authoritative` | []string |  |  | Authoritative lists the op kinds the conversation lane executes instead of their legacy path. This build accepts message, interrupt and respond. Left unset, a city whose sessions store is SQLite and applies guarded batches (a SQLite storage split) runs all three on the lane; any other city keeps their legacy delivery until it splits its storage (gc storage migrate). An explicit list, the empty list included, always wins: authoritative = [] on such a city keeps legacy delivery, and is warned, since legacy delivery (the nudge queue, its pollers and the supervisor's dispatcher) is removed in a future release. Listing message switches on the producers that write lane ops, whose messages the lane host then delivers: the API's POST /v0/city/&#123;cityName&#125;/session/&#123;id&#125;/ops (a T3 Code environment or an operator proposing a message) and, for sessions a lane host can type into (a keystroke-mode runtime, a protocol-mode one whose runtime records its turn starts, such as t3bridge, or one a box host serves), the controller's planner notices (the work ladder's nudges, drain reminders, the nudge backstop) and gc session nudge. gc session nudge delivers inline what its delivery mode allows now, where it can type into the session: wait-idle only at an idle boundary; immediate there too, or into a running turn when the runtime can steer it, else at the next boundary. It leaves the rest to the controller's lane host, and the content gate no longer governs it. The API's POST .../session/&#123;id&#125;/submit and .../messages propose lane message ops too (interrupt_now as a deliver-now unit, which never restarts the session), answer 202 once the op is committed, and emit the request's result after a 5 s settle window (queued while the op still waits); their resume: true, once the message's op is proposed, consumes an operator's hold on the session and records its wake. A provider session create (POST /v0/city/&#123;cityName&#125;/sessions, kind provider) proposes its initial message as a lane op as well; an agent create's initial message rides its first start's prompt and is no lane op. A message over 16 KiB, the op journal's inline payload limit, is refused 422 payload_too_large, a provider create's before the session is created. extmsg member notices are lane notices, their inbound text cut to fit that limit. mail --notify, sling --nudge and the hook-claim continuation propose one lane notice per event (a mail, a sling, a claim), each under a minted key, to a session a lane host can type into; the session's row is read in the city's sessions store, and a row that cannot be read refuses the notice, which is then neither delivered nor queued. A session with no row, or one no lane serves, keeps their legacy delivery. A mail notice is withdrawn, best effort, when gc mail or the API reads, marks read, archives or deletes its message, or SessionStart archives a handoff; a message consumed any other way can leave its notice open. A ready wait's nudge is a lane notice from gc:wait to a session a lane host can type into, and its outcome finalizes the wait; for a session no lane serves, or a note the op store refuses, it keeps its legacy delivery. gc session submit sends the API its key whatever the content gate says; when the API call fails, it accepts the message as the API does, for every session the API accepts. It delivers inline only at an idle boundary of a keystroke-mode runtime, and never an interrupt_now, so a submit to a protocol-mode session waits for the controller. Listing interrupt switches the API's POST /v0/city/&#123;cityName&#125;/session/&#123;id&#125;/stop and run cancel onto the lane: each proposes interrupt ops the controller's lane host runs, and answers from their outcomes. A stop still running after 45 s answers 409 in_flight, naming the op; run cancel lists a holder whose interrupt is still running then, or failed, in its interrupt_failures. The ops route proposes interrupt ops too, and the control gate no longer governs them. gc stop's graceful interrupt wave is lifecycle and keeps its path. gc session nudge's inline pass never runs an interrupt, a respond or a deliver-now unit: it leaves them, and content queued behind them, to the controller's lane host. Listing respond switches the API's POST /v0/city/&#123;cityName&#125;/session/&#123;id&#125;/respond onto the lane: it proposes a respond op keyed by the interaction occurrence it answers, which the lane host runs at most once, and answers from its outcome (202 with the op still open after 20 s). The city's controller, standalone or supervisor-hosted, runs the lane host that delivers lane ops, and gc doctor reports a listed kind as an error when no lane host serves the city. A keystroke-mode runtime (tmux) takes a boundary delivery at an idle boundary, a protocol-mode runtime (t3bridge) at its turn boundary. A message the ops route proposes with when now, or the legacy interrupt, runs as one deliver-now unit: the lane host interrupts the session's running turn, then delivers the message at the boundary the interrupt leaves. A listed kind needs a sessions store with guarded batches. A change takes effect at the controller's next start; gc session nudge and gc session submit read it at once. |

## OptionChoice

OptionChoice is one allowed value for a "select" option.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `value` | string | **yes** |  | Value is the choice identifier matched against ProviderOption.Default and the user's selection (e.g. "opus-4.8"). |
| `label` | string | **yes** |  | Label is the human-readable choice name shown in tooling. |
| `flag_args` | []string | **yes** |  | FlagArgs are the CLI arguments injected when this choice is selected. json:"-" is intentional: FlagArgs must never appear in the public API DTO (security boundary — prevents clients from seeing internal CLI flags). |
| `flag_aliases` | []array |  |  | FlagAliases are equivalent CLI argument sequences stripped from legacy provider args. Like FlagArgs, they stay server-side only. |

## OrderOverride

OrderOverride modifies a scanned order's scheduling fields and exec env.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the order name to target (required). |
| `rig` | string |  |  | Rig scopes the override to a specific rig's order. Empty matches city-level orders. |
| `enabled` | boolean |  |  | Enabled overrides whether the order is active. |
| `trigger` | string |  |  | Trigger overrides the trigger type. |
| `gate` | string |  |  | Gate is a deprecated alias for Trigger accepted during the gate-&gt;trigger migration. Parsed inputs are normalized to Trigger. |
| `interval` | string |  |  | Interval overrides the cooldown interval. Go duration string. |
| `schedule` | string |  |  | Schedule overrides the cron expression. |
| `check` | string |  |  | Check overrides the condition trigger check command. |
| `on` | string |  |  | On overrides the event trigger event type. |
| `pool` | string |  |  | Pool overrides the target session config. |
| `timeout` | string |  |  | Timeout overrides the per-order timeout. Go duration string. |
| `check_timeout` | string |  |  | CheckTimeout overrides the condition trigger's check-command deadline. Go duration string. Lets a deployment tune check_timeout for a scanned shared-pack order (e.g. a slow-store queue check) without editing the pack source. |
| `idempotent` | boolean |  |  | Idempotent overrides whether the order's dispatch is safe to repeat. Idempotent orders fail open when the open-work gate times out (#2893). |
| `env` | map[string]string |  |  | Env adds or overrides environment variables exported into an exec order's child process. |

## OrdersConfig

OrdersConfig holds order settings for orders discovered from flat TOML files (one file per order) in the orders/ directory beside each formula layer (packs, the city directory, and rig-local layers).

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `skip` | []string |  |  | Skip lists order names to exclude from scanning. |
| `max_timeout` | string |  |  | MaxTimeout is an operator hard cap on the per-order dispatch timeout: no order's dispatched exec/formula runs longer than this. Go duration string (e.g., "60s"). Empty means uncapped (no override). This bounds the dispatch timeout only; a condition trigger's check_timeout is a separate probe deadline and is not capped here. |
| `max_dispatches_per_tick` | integer |  |  | MaxDispatchesPerTick caps how many clock-driven orders (cooldown, cron and event triggers) the supervisor dispatches per orders-lane pass, in a rotation that resumes where the previous pass stopped. The key keeps its historical name from when order dispatch ran once per controller tick. Unset keeps the built-in default of 4; set to 1 to drain overdue cooldown orders one per pass at cold start instead of firing several concurrent goroutines at once. Condition-triggered orders are outside this budget: a passing check means work is pending right now, so they dispatch on the pass that observes it. The open-tracking and open-work gates still run for them (unless the order sets no_work_gate), but those gates are keyed per order and only hold back a redispatch of an order whose previous run is still moving, so they do not bound the pass as a whole: a pass launches at most this budget, plus up to three reserved_dispatch orders (their own lane, which this budget does not size and which gains nothing when the budget goes unspent), plus one dispatch per condition order whose check passed on that pass. That last term grows with how many condition orders a city defines, not with this setting, and at cold start, before any tracking bead exists, neither gate holds a simultaneously-due set back. |
| `strict_pool_route_visibility` | boolean |  |  | StrictPoolRouteVisibility makes the controller fail a pool order whose formula root is a molecule container (not Ready-visible work) when the target pool scales from zero (min_active_sessions = 0). Such a pool never wakes for the wisp, so instead of logging a warning and leaving the work stranded, the dispatch records order.failed and marks the tracking bead wisp-failed. Pools with a session floor keep the warning only. Default false: the warning is logged and dispatch continues. |
| `overrides` | []OrderOverride |  |  | Overrides apply per-order field overrides after scanning. Each override targets an order by name and optionally by rig. |

## PackDefaults

PackDefaults holds [defaults] entries used to seed generated rig configuration.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `rig` | PackRigDefaults |  |  |  |

## PackRigDefaults

PackRigDefaults holds the [defaults.rig] block — defaults applied to rigs created from this pack.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `imports` | map[string]Import |  |  |  |

## Patches

Patches holds all patch blocks from composition.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `agent` | []AgentPatch |  |  | Agents targets agents by rig scope + name. |
| `named_session` | []NamedSessionPatch |  |  | NamedSessions targets configured named sessions by (dir, template). |
| `rigs` | []RigPatch |  |  | Rigs targets rigs by name. |
| `providers` | []ProviderPatch |  |  | Providers targets providers by name. |
| `github_pr_monitor` | []GitHubPRMonitorPatch |  |  | GitHubPRMonitors targets GitHub PR readiness monitors by name. |

## PoolOverride

PoolOverride modifies legacy [pool] fields that map to session scaling.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `min` | integer |  |  | Min overrides the minimum number of sessions. |
| `max` | integer |  |  | Max overrides the maximum number of sessions. 0 means no sessions can claim routed work. |
| `check` | string |  |  | Check overrides the session scale check command template. Supports the same Go template placeholders as Agent.scale_check. |
| `drain_timeout` | string |  |  | DrainTimeout overrides the drain timeout. Duration string (e.g., "5m", "30m", "1h"). |
| `on_death` | string |  |  | OnDeath overrides the on_death command template. Supports the same Go template placeholders as Agent.on_death. |
| `on_boot` | string |  |  | OnBoot overrides the on_boot command template. Supports the same Go template placeholders as Agent.on_boot. |

## ProgramStatusBinding

ProgramStatusBinding is a provider's program-status declaration: whether its program reports state over OSC 7501 and how gc captures those reports.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `protocol` | string |  |  | Protocol declares the status protocol: "osc7501" declares, "none" explicitly undeclares an inherited declaration, and "" inherits. Enum: `osc7501`, `none` |
| `app` | string |  |  | App is the program name the capture reader accepts reports from; reports naming another program are dropped. Empty accepts any program name. |
| `relay` | boolean |  |  | Relay wraps the agent in the probe-answering relay, for programs that only report after their support probe is answered. Unset inherits. |
| `hold_mid_turn` | boolean |  |  | HoldMidTurn declares that the program aborts its running turn when input is typed into it mid-turn. It governs the conversation lane's keystroke boundary and the bypass of the quiescence gate that a delivery starved on a never-quiet session takes. Under the [session] program_status switch on, the lane's quiescence boundary stays closed, and a delivery at it is held right before it is typed, while a fresh read of the program's own record shows a live working record; the lane takes the starved bypass only on such a read that decides and shows no live working record. Under off and shadow the lane never takes the starved bypass. Legacy delivery takes the starved bypass under on only on such a read that decides and shows no live working record, and under off and shadow never takes it either. Every other delivery is unchanged. It reaches a pane when its capture is armed (create, respawn, heal), and heal keeps it current. Unset inherits. |
| `decide_startup` | boolean |  |  | DecideStartup opts the startup ladder into deciding with the program's own record under the [session] program_status switch on: a turn start past the record read before the first send confirms the startup nudge, and a live blocked record holds the send (nothing is typed into the dialog) and, once the ladder runs out, hands the nudge back to be queued for the session. Without it the ladder decides from the screen alone, exactly as under off. Declare it only for a program whose records were shown to agree with the ladder's outcomes. Unset inherits. |
| `decide_settle` | boolean |  |  | DecideSettle opts the interrupt settle into deciding with the program's own record under the [session] program_status switch on: the idle wait that follows an interrupt gc sent returns at the first root boundary past the pre-interrupt record, and a dialog the program reports since ends it as a pending interaction, so no further keys are sent. Without it the wait decides from the screen alone, exactly as under off. It reaches a pane when its capture is armed (create, respawn, heal), and heal keeps it current. Declare it only for a program whose records were shown to agree with the settle's outcomes. Unset inherits. |
| `env` | map[string]string |  |  | Env is forced into the session environment when capture is armed (for example PI_PROGRAM_STATUS = "1"). It is not part of the launch fingerprint, so changing it does not relaunch running agents: keys gc sets itself (GC_*, BEADS_*, BD_*, GT_ROOT) are rejected. Keys merge per layer; an empty value withholds the variable. |

## ProviderOption

ProviderOption declares a single configurable option for a provider.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `key` | string | **yes** |  | Key is the option identifier (e.g. "model"); also the merge key for options_schema_merge = "by_key". |
| `label` | string | **yes** |  | Label is the human-readable option name shown in tooling. |
| `type` | string | **yes** |  | "select" only (v1) |
| `default` | string | **yes** |  | Default is the Value of the choice selected when the user makes none. |
| `choices` | []OptionChoice | **yes** |  | Choices are the allowed values; selecting one injects its FlagArgs into the agent command line (how the Model axis renders to a harness CLI flag). |
| `flag_template` | []string |  |  | FlagTemplate makes this option OPEN: a value that is not one of Choices is still honored by substituting it for OptionValuePlaceholder in this template. Options with no template are CLOSED — an undeclared value cannot be turned into flags at all.  Model ids are an open, fast-moving set: every provider ships new ones between gc releases. Modeling them as a closed enum meant a pin the catalog had not caught up to produced no FlagArgs and the launch path silently omitted the flag, unpinning the agent onto whatever the CLI defaulted to (ra-jbbv0 for claude-opus-5, ga-fyh for grok-4.6). Choices stay as the curated suggestion list for pickers; the template is what guarantees an explicit pin is never discarded.  json:"-" for the same reason as OptionChoice.FlagArgs: CLI flag shapes are server-side only and must not reach the public API DTO. |
| `omit` | boolean |  |  | Omit is the removal sentinel for options_schema_merge = "by_key". When set on a child layer's entry, the matching Key inherited from a parent layer is pruned from the resolved schema. |

## ProviderPatch

ProviderPatch modifies an existing provider identified by Name.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the targeting key (required). Must match an existing provider's name. |
| `base` | string |  |  | Base overrides the provider's inheritance parent (presence-aware). Pointer to a pointer so the patch can distinguish "no change" (double-nil) from "clear to inherit default" (single-nil value in outer pointer) from "set to explicit empty opt-out" (value "" in inner pointer) from "set to &lt;name&gt;". Callers use:   nil          = patch does not touch Base   &(*string)(nil) = patch clears Base to absent   &(&"")       = patch sets Base = "" (explicit opt-out)   &(&"builtin:codex") = patch sets Base to that value |
| `command` | string |  |  | Command overrides the provider command. |
| `acp_command` | string |  |  | ACPCommand overrides the provider command for ACP transport sessions. |
| `args` | []string |  |  | Args overrides the provider args. |
| `acp_args` | []string |  |  | ACPArgs overrides the provider args for ACP transport sessions. |
| `args_append` | []string |  |  | ArgsAppend overrides the provider args_append list. |
| `options_schema_merge` | string |  |  | OptionsSchemaMerge overrides the options_schema merge mode. |
| `prompt_mode` | string |  |  | PromptMode overrides prompt delivery mode. Enum: `arg`, `flag`, `none` |
| `prompt_flag` | string |  |  | PromptFlag overrides the prompt flag. |
| `ready_delay_ms` | integer |  |  | ReadyDelayMs overrides the ready delay in milliseconds. |
| `accept_startup_dialogs` | boolean |  |  | AcceptStartupDialogs overrides startup dialog acceptance behavior. |
| `env` | map[string]string |  |  | Env adds or overrides environment variables. |
| `env_remove` | []string |  |  | EnvRemove lists env var keys to remove. |
| `_replace` | boolean |  |  | Replace replaces the entire provider block instead of deep-merging. |

## ProviderSpec

ProviderSpec defines a named provider's startup parameters.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `base` | string |  |  | Base names the parent provider this spec inherits from. Supported forms:   "&lt;name&gt;"          - custom first (self-excluded), then built-in   "builtin:&lt;name&gt;"  - force built-in lookup   "provider:&lt;name&gt;" - force custom lookup   ""                - explicit standalone opt-out   nil               - field absent; no explicit declaration |
| `args_append` | []string |  |  | ArgsAppend accumulates extra args after each layer's Args replacement. |
| `options_schema_merge` | string |  |  | OptionsSchemaMerge controls OptionsSchema merge mode across the chain: "replace" (default) or "by_key". Enum: `replace`, `by_key` |
| `display_name` | string |  |  | DisplayName is the human-readable name shown in UI and logs. |
| `command` | string |  |  | Command is the executable to run for this provider. |
| `args` | []string |  |  | Args are default command-line arguments passed to the provider. The built-in Kiro provider defaults to ["chat", "--no-interactive", "--agent", "gascity", "--trust-all-tools"]; remove or replace "--trust-all-tools" by defining [providers.kiro].args explicitly in city.toml. |
| `prompt_mode` | string |  | `arg` | PromptMode controls how prompts are delivered: "arg", "flag", or "none". Enum: `arg`, `flag`, `none` |
| `prompt_flag` | string |  |  | PromptFlag is the CLI flag used when prompt_mode is "flag" (e.g. "--prompt"). |
| `ready_delay_ms` | integer |  |  | ReadyDelayMs is milliseconds to wait after launch before the provider is considered ready. |
| `ready_prompt_prefix` | string |  |  | ReadyPromptPrefix is the string prefix that indicates the provider is ready for input. |
| `not_ready_markers` | []string |  |  | NotReadyMarkers lists text the provider prints when it discards a submitted prompt because it is not ready for input yet, although its input prompt is already showing (Copilot prints "Managed account policy is still loading" until its policy loads). A runtime that sees one appear after delivering the startup prompt delivers the prompt again. |
| `process_names` | []string |  |  | ProcessNames lists process names to look for when checking if the provider is running. |
| `emits_permission_warning` | boolean |  |  | EmitsPermissionWarning is tri-state: nil = inherit, &true = enable, &false = explicit disable. |
| `accept_startup_dialogs` | boolean |  |  | AcceptStartupDialogs is tri-state: nil = default startup dialog handling, &true = force dialog acceptance, &false = suppress it for providers that handle permissions entirely through launch flags. |
| `env` | map[string]string |  |  | Env sets additional environment variables for the provider process. |
| `path_check` | string |  |  | PathCheck overrides the binary name used for PATH detection. When set, lookupProvider and detectProviderName use this instead of Command for exec.LookPath checks. Useful when Command is a shell wrapper (e.g. sh -c '...') but we need to verify the real binary is installed. |
| `supports_acp` | boolean |  |  | SupportsACP indicates the binary speaks the Agent Client Protocol (JSON-RPC 2.0 over stdio). When an agent sets session = "acp", its resolved provider must have SupportsACP = true. |
| `supports_hooks` | boolean |  |  | SupportsHooks indicates the provider has an executable hook mechanism (settings.json, plugins, etc.) for lifecycle events. |
| `instructions_file` | string |  |  | InstructionsFile is the filename the provider reads for project instructions (e.g., "CLAUDE.md", "AGENTS.md"). Empty defaults to "AGENTS.md". |
| `resume_flag` | string |  |  | ResumeFlag is the CLI flag for resuming a session by ID. Empty means the provider does not support resume. Examples: "--resume" (claude), "resume" (codex) |
| `resume_style` | string |  |  | ResumeStyle controls how ResumeFlag is applied:   "flag"       → command --resume &lt;key&gt;              (default)   "subcommand" → command resume &lt;key&gt; |
| `resume_command` | string |  |  | ResumeCommand is the full shell command to run when resuming a session. Supports only the &#123;&#123;.SessionKey&#125;&#125; template variable. When set, takes precedence over ResumeFlag/ResumeStyle. When schema-managed defaults are inserted, the resolver tokenizes and re-emits the command; for subcommand-style resume it inserts after the ResumeFlag token that precedes &#123;&#123;.SessionKey&#125;&#125;. Example:   "claude --resume &#123;&#123;.SessionKey&#125;&#125; --dangerously-skip-permissions" Schema-managed defaults missing from a subcommand-style resume command are inserted before &#123;&#123;.SessionKey&#125;&#125; during provider resolution. |
| `session_id_flag` | string |  |  | SessionIDFlag is the CLI flag for providers that support creating a fresh session with a caller-supplied ID. Empty means fresh starts cannot receive a preselected provider session ID; resume metadata must come from the provider after startup. |
| `fork_flag` | string |  |  | ForkFlag is the CLI flag that forks a resumed conversation into a new branch (claude's "--fork-session"). With ResumeFlag + SessionIDFlag it forms the fork-launch command (resume a parent brain session, fork off it, bind gc's own session id). Empty means the provider has no fork verb, in which case a launch carrying a parent sid fails loud rather than silently degrading to a fresh session. |
| `permission_modes` | map[string]string |  |  | PermissionModes maps permission mode names to CLI flags. Example: &#123;"unrestricted": "--dangerously-skip-permissions", "plan": "--permission-mode plan"&#125; This is a config-only lookup table consumed by external clients (e.g., real-world app) to populate permission mode dropdowns. Launch-time flag substitution is planned for a follow-up PR — currently no runtime code reads this field. |
| `option_defaults` | map[string]string |  |  | OptionDefaults overrides the Default value in OptionsSchema entries without redefining the schema itself. Keys are option keys (e.g., "permission_mode"), values are choice values (e.g., "unrestricted"). city.toml users set this to customize provider behavior without touching Args or OptionsSchema. |
| `options_schema` | []ProviderOption |  |  | OptionsSchema declares the configurable options this provider supports. Each option maps to CLI args via its Choices[].FlagArgs field. Serialized via a dedicated DTO (not directly to JSON) so FlagArgs stays server-side. |
| `upstream_env` | UpstreamEnvBinding |  |  | UpstreamEnv is this harness's serving-env contract (Phase C — the Upstream axis): the env-var NAMES this CLI reads for the model-serving base URL and credential. It lets the resolver render an abstract [upstreams.&lt;name&gt;] onto the right names for this harness, so an upstream preset is portable across harnesses (claude → ANTHROPIC_*, codex → OPENAI_*). |
| `program_status` | ProgramStatusBinding |  |  | ProgramStatus declares whether this harness's program reports its own state over the OSC 7501 Program Status Protocol and how gc captures the reports. Inert unless [session] program_status is "shadow" or "on". |
| `print_args` | []string |  |  | PrintArgs are CLI arguments that enable one-shot non-interactive mode. The provider prints its response to stdout and exits. When empty, the provider does not support one-shot invocation. Examples: ["-p"] (claude, gemini), ["exec"] (codex), ["--quiet", "--prompt"] (kimi) |
| `title_model` | string |  |  | TitleModel is the OptionsSchema model key used for title generation. Resolved via the "model" option in OptionsSchema to get FlagArgs. Defaults to the cheapest/fastest model for each provider. Examples: "haiku" (claude), "o4-mini" (codex), "gemini-2.5-flash" (gemini) |
| `acp_command` | string |  |  | ACPCommand overrides Command when the session transport is ACP. When empty, Command is used for both tmux and ACP transports. |
| `acp_args` | []string |  |  | ACPArgs overrides Args when the session transport is ACP. When nil, Args is used for both tmux and ACP transports. When any layer sets acp_args, args and args_append reach only the CLI launch, except schema-managed flags such as a curated model, which become option defaults that both launches carry: when a layer more specific than the acp_args layer declares args that reach the CLI launch, the CLI transport is the default, and an explicit ACP session that still drops args prints a warning. |

## Rig

Rig defines an external project registered in the city.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the unique identifier for this rig. |
| `path` | string |  |  | Path is the absolute filesystem path to the rig's repository. |
| `prefix` | string |  |  | Prefix overrides the auto-derived bead ID prefix for this rig. |
| `default_branch` | string |  |  | DefaultBranch is the rig repository's mainline branch (e.g. "main", "master", "develop"). When set, routing formulas use this as the default merge target instead of probing origin/HEAD at sling time. Captured by `gc rig add` from the rig's git config; set manually for rigs whose mainline isn't reachable via origin/HEAD. |
| `default_merge_strategy` | string |  |  | DefaultMergeStrategy is the merge strategy `gc sling` stamps on a bead routed into this rig when the caller passes no --merge flag. One of "direct", "mr", or "local"; empty leaves the bead unstamped, which consumers read as their own implicit default. Set it to "mr" on rigs that deliver work through a pull request instead of a push to the target branch, so a bare `gc sling` records the shape the rig actually uses rather than one every caller has to remember to pass. |
| `suspended` | boolean |  |  | Suspended is the deprecated pre-runtime-state suspension flag. Parsed for backwards compatibility and treated as an alias for SuspendedOnStart by [Rig.EffectiveSuspendedOnStart], so existing cities with `suspended = true` continue to start their rigs suspended after upgrade. Live suspend/resume commands no longer write this field. `gc doctor` flags it and offers `--fix` to rename to suspended_on_start. |
| `suspended_on_start` | boolean |  |  | SuspendedOnStart is the rig's desired suspension state at city start. When true and no explicit entry exists for this rig in .gc/runtime/suspension-state.json, the rig is treated as suspended. Once the user has explicitly suspended or resumed the rig via `gc rig suspend/resume`, the runtime state wins. |
| `formulas_dir` | string |  |  | FormulasDir is a rig-local formula directory — the highest-priority formula layer, above city pack formulas, the city formulas/ directory, and rig pack formulas. Overrides pack formulas for this rig by filename. Relative paths resolve against the city directory. |
| `includes` | []string |  |  | Includes lists pack directories or URLs for this rig (V1 mechanism). Each entry is a local path, a git source//sub#ref URL, or a GitHub tree URL. |
| `imports` | map[string]Import |  |  | Imports defines named pack imports for this rig (V2 mechanism). Each key is a binding name; agents from these imports get qualified names like "rigName/bindingName.agentName". |
| `max_active_sessions` | integer |  |  | MaxActiveSessions is the rig-level cap on total concurrent sessions across all agents in this rig. Nil means inherit from workspace (or unlimited). |
| `overrides` | []AgentOverride |  |  | Overrides are per-agent patches applied after pack expansion. V2 renames this to "patches" for consistency with [[patches.agent]]. Both TOML keys are accepted during migration. |
| `patches` | []AgentOverride |  |  | Patches is the V2 name for rig-level agent overrides. Takes precedence over Overrides if both are set. |
| `default_sling_target` | string |  |  | DefaultSlingTarget is the agent qualified name used when gc sling is invoked with only a bead ID (no explicit target). Resolved via resolveAgentIdentity. Example: "rig/polecat" |
| `default_sling_targets` | []string |  |  | DefaultSlingTargets is the plural form of DefaultSlingTarget. When set, targetless gc sling picks one entry at random each dispatch. Takes precedence over DefaultSlingTarget when non-empty. Each entry is resolved the same way as DefaultSlingTarget. Example:   default_sling_targets = ["rig/polecat-a", "rig/polecat-b"] |
| `federation` | string |  |  | Federation selects which of this city's agents may act on the rig's bead store. "city" (the default) keeps today's behavior: city-scoped agents read every rig, and any agent whose identity matches a row may serve, claim or release it. "rig" restricts this city to identities inside the rig's namespace ("&lt;name&gt;/...", compared under the bead store's actor fold) and to this city's own pool sessions of the rig's agents; rows owned by anything else are left alone. Set it on a rig whose bead store another city also attaches. It is deliberately not patchable. NOT YET ENFORCED: this build validates the setting and warns at start and reload, but still acts on every row of the rig's store, so a rig with federation = "rig" is not protected yet. Enum: `city`, `rig` |
| `namespace` | string |  |  | Namespace declares whether another city may serve this rig's namespace on the same bead store: "shared" (the default) or "exclusive". "exclusive" requires federation = "rig". It is a declaration that cross-city checks read; it changes nothing in this city on its own. Enum: `shared`, `exclusive` |
| `session_sleep` | SessionSleepConfig |  |  | SessionSleep overrides workspace-level idle sleep defaults for agents in this rig. |
| `dolt_host` | string |  |  | DoltHost overrides the city-level Dolt host for this rig's beads. Use when the rig's database lives on a different Dolt server (e.g., shared from another city). |
| `dolt_port` | string |  |  | DoltPort overrides the city-level Dolt port for this rig's beads. When set, controller commands (scale_check, work_query) prefix their shell invocations with BEADS_DOLT_SERVER_PORT=&lt;port&gt; so bd connects to the correct server instead of the city-level default. |
| `formula_vars` | map[string]string |  |  | FormulaVars provides rig-scoped defaults for formula vars. Keys match var names declared in formula `[vars.&lt;name&gt;]` blocks. Values are used when a formula runs in this rig and the caller did not pass an explicit --var override. Takes precedence over formula-level defaults but loses to --var flags. |
| `beads_proxied_idle_timeout` | string |  |  | BeadsProxiedIdleTimeout overrides [beads] proxied_idle_timeout for this rig's bd-owned proxied scope. Go duration; "0" means never. Ignored, with a warning, for a rig that shares the city's proxy root: one proxy serves every scope on that root and carries the city's value. |

## RigPatch

RigPatch modifies an existing rig identified by Name.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the targeting key (required). Must match an existing rig's name. |
| `path` | string |  |  | Path overrides the rig's filesystem path. |
| `prefix` | string |  |  | Prefix overrides the bead ID prefix. |
| `default_branch` | string |  |  | DefaultBranch overrides the rig's recorded mainline branch. |
| `default_merge_strategy` | string |  |  | DefaultMergeStrategy overrides the merge strategy `gc sling` stamps on beads routed into this rig. Set to "" to clear the rig's default and go back to leaving merge_strategy unstamped. |
| `suspended` | boolean |  |  | Suspended is the deprecated, pre-runtime-state suspension override. Parsed for backwards compatibility; `gc doctor` surfaces it as a warning and recommends the rename to SuspendedOnStart. No behavioral code path reads it. |
| `suspended_on_start` | boolean |  |  | SuspendedOnStart overrides the rig's desired suspension state at city start. Mirrors Rig.SuspendedOnStart. |
| `formula_vars` | map[string]string |  |  | FormulaVars adds or overrides rig-scoped formula var defaults. Additive merge: patch keys win over existing rig keys, unspecified keys are preserved. |
| `beads_proxied_idle_timeout` | string |  |  | BeadsProxiedIdleTimeout overrides the rig's beads_proxied_idle_timeout. |

## Service

Service declares a workspace-owned HTTP service mounted under /svc/{name}.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the unique service identifier within a workspace. |
| `kind` | string |  |  | Kind selects how the service is implemented. Enum: `workflow`, `proxy_process` |
| `publish_mode` | string |  |  | PublishMode declares how the service is intended to be published. v0 supports private services and direct reuse of the API listener. Enum: `private`, `direct` |
| `state_root` | string |  |  | StateRoot overrides the managed service state root. Defaults to .gc/services/&#123;name&#125;. The path must stay within .gc/services/. |
| `publication` | ServicePublicationConfig |  |  | Publication declares generic publication intent. The platform decides whether and how that intent becomes a public route. |
| `workflow` | ServiceWorkflowConfig |  |  | Workflow configures controller-owned workflow services. |
| `process` | ServiceProcessConfig |  |  | Process configures controller-supervised proxy services. |

## ServiceProcessConfig

ServiceProcessConfig configures a controller-supervised local process that is reverse-proxied under /svc/{name}.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `command` | []string |  |  | Command is the argv used to start the local service process. |
| `health_path` | string |  |  | HealthPath, when set, is probed on the local listener before the service is marked ready. |

## ServicePublicationConfig

ServicePublicationConfig declares platform-neutral publication intent.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `visibility` | string |  |  | Visibility selects whether the service is private to the workspace, available publicly, or gated by tenant auth at the platform edge. Enum: `private`, `public`, `tenant` |
| `hostname` | string |  |  | Hostname overrides the default hostname label derived from service.name. |
| `allow_websockets` | boolean |  |  | AllowWebSockets permits websocket upgrades on the published route. |

## ServiceWorkflowConfig

ServiceWorkflowConfig configures controller-owned workflow services.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `contract` | string |  |  | Contract selects the built-in workflow handler. |

## SessionConfig

SessionConfig holds session provider settings.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `provider` | string |  |  | Provider selects the session backend: "fake", "fail", "subprocess", "acp", "exec:&lt;script&gt;", "k8s", or "" (default: tmux). |
| `k8s` | K8sConfig |  |  | K8s holds Kubernetes-specific settings for the native K8s provider. Pods never inherit the controller's own HOME, PATH, USER, LOGNAME, XDG_*, GC_HOME or GC_BIN; set one for pods in [workspace.env] or [agent.env]. |
| `acp` | ACPSessionConfig |  |  | ACP holds settings for the ACP (Agent Client Protocol) session provider. |
| `setup_timeout` | string |  | `10s` | SetupTimeout is the per-command/script timeout for session setup and pre_start commands. Duration string (e.g., "10s", "30s"). Defaults to "10s". |
| `setup_max_timeout` | string |  |  | SetupMaxTimeout enables an activity-aware budget for session setup and pre_start commands. When set (e.g. "10m"), a setup command is no longer killed after setup_timeout of wall clock; instead setup_timeout bounds how long it may run without producing output (idle budget) and setup_max_timeout bounds its total runtime regardless of output (the runaway ceiling). A slow but healthy command — a large worktree checkout streaming progress — survives, while a hung one still dies after setup_timeout of silence. Duration string. Empty (the default) keeps the fixed setup_timeout deadline. |
| `nudge_ready_timeout` | string |  | `10s` | NudgeReadyTimeout is how long to wait for the agent to be ready before sending nudge text. Duration string. Defaults to "10s". |
| `nudge_retry_interval` | string |  | `500ms` | NudgeRetryInterval is the retry interval between nudge readiness polls. Duration string. Defaults to "500ms". |
| `nudge_poll_interval` | string |  | `2s` | NudgePollInterval is the cycle interval for the per-session nudge poller sidecar (`gc nudge poll`). Each cycle observes the session and checks the queued-nudge state, so on hosts running many sessions a longer interval trades nudge-delivery latency for less standing load. Duration string. Unset means the poller's built-in default (2s). |
| `nudge_lock_timeout` | string |  | `30s` | NudgeLockTimeout is how long to wait to acquire the per-session nudge lock. Duration string. Defaults to "30s". |
| `debounce_ms` | integer |  | `500` | DebounceMs is the default debounce interval in milliseconds for send-keys. Defaults to 500. |
| `display_ms` | integer |  | `5000` | DisplayMs is the default display duration in milliseconds for status messages. Defaults to 5000. |
| `startup_timeout` | string |  | `60s` | StartupTimeout is how long to wait for each agent's Start() call before treating it as failed. Duration string (e.g., "60s", "2m"). Defaults to "60s". |
| `progress_stall_timeout` | string |  |  | ProgressStallTimeout, when set, enables progress-aware session recycling: a desired, alive, claim-less session on a healthy provider whose last provider-reported activity is older than this duration is restarted fresh. Such a session has likely parked (e.g. its turn ended on a provider auth error) and will not self-recover. A stalled session parked on a blocking dialog its runtime recognizes, such as the provider session-limit chooser, has the dialog dismissed instead, up to three times per stall. Set this above the longest legitimate alive-idle period for the city; values below 5m are clamped to 5m. Duration string (e.g. "30m"). Unset/zero disables it. Legacy only: deprecated and ignored under the v2 reconciler, whose work ladder replaces it. |
| `claim_holder_stall_timeout` | string |  |  | ClaimHolderStallTimeout, when set, enables progress-aware recycling of a desired, alive session that holds in-progress work but has stopped making progress. Because recycling a claim-holder interrupts work, set this above the longest legitimate quiet period. Values below 5m are clamped to 5m. Duration string (e.g. "20m"). Unset/zero disables it. Legacy only: deprecated and ignored under the v2 reconciler, whose work ladder replaces it. |
| `escalation_to` | string |  |  | EscalationTo is the mail address that receives one escalation per continuous stall episode (the stalled in_progress bead alarm). Optional: when empty the alarm is log-only and nothing is sent. It is never defaulted to a role. |
| `socket` | string |  |  | Socket specifies the tmux socket name for per-city isolation. When set, tmux commands connect to a dedicated server: "tmux -L &lt;socket&gt;" normally, or "tmux -S &lt;path&gt;" with the path pinned from &#36;TMUX when gc runs in a pane of that same server, so a pane whose TMUX_TMPDIR differs from the controller's still reaches the server hosting it. When empty, defaults to the city name (workspace.name) — giving every city its own tmux server automatically. Set explicitly to override. |
| `remote_match` | string |  |  | RemoteMatch is a substring pattern for the hybrid provider to route sessions to the remote (K8s) backend. Sessions whose names contain this pattern go to K8s; all others stay local (tmux). Overridden by the GC_HYBRID_REMOTE_MATCH env var if set. |
| `program_status` | string |  | `off` | ProgramStatus is the city switch for OSC 7501 program status. "off" (the default) changes nothing. "shadow" arms capture on declared providers ([providers.&lt;p&gt;.program_status]) and compares readings without changing any decision. "on" lets valid readings decide. Enum: `off`, `shadow`, `on` |

## SessionSleepConfig

SessionSleepConfig configures default idle sleep policies by session class.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `interactive_resume` | string |  |  | InteractiveResume applies to attachable sessions using wake_mode=resume. Accepts a duration string or "off". |
| `interactive_fresh` | string |  |  | InteractiveFresh applies to attachable sessions using wake_mode=fresh. Accepts a duration string or "off". |
| `noninteractive` | string |  |  | NonInteractive applies to sessions with attach=false. Accepts a duration string or "off". |

## StalledBeadsConfig

StalledBeadsConfig configures the stalled in_progress bead alarm: how long an in_progress bead may sit without its updated_at advancing before it is stalled.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `thresholds` | map[string]string |  |  | Thresholds maps a priority label ("P0", "P1", ...) to the stall threshold for in_progress beads of that priority. Duration strings (e.g., "90m"). Entries override the built-in defaults of P0=2h, P1=6h, P2=24h and P3=72h. Labels run P0 through P4, and one priority may be named once: "P1" together with "p1", or "P7", is rejected. |
| `fallback_threshold` | string |  | `24h` | FallbackThreshold is the stall threshold for a bead whose priority has no entry (unset, or P4 and below). Duration string. Defaults to "24h". |

## StorageBindingConfig

StorageBindingConfig selects one compiled storage provider and its typed, secret-free configuration; the SQLite provider accepts `path` (default `.gc/store`), while every other provider accepts an opaque `config_ref` that provider resolves.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `provider` | string | **yes** |  | Provider is the exact ID of a provider compiled into this gc binary. |
| `path` | string |  | `.gc/store` | Path is the SQLite binding root, relative to the city unless absolute. Empty defaults to ".gc/store". |
| `config_ref` | string |  |  | ConfigRef is an opaque, secret-free reference resolved by the provider that owns the binding, within the city that declares it. |
| `url` | string |  |  | URL is the http or https endpoint a remote beads workspace is served from, for a binding whose workspace backend does not live on this disk. It carries no credentials, query, or fragment; a path prefix is allowed because an edge may mount the service below the root. Empty means the workspace named by config_ref is local, which is the default. |
| `auth` | string |  |  | Auth is a reference to the credential for URL, never the credential itself: "gasworks" mints one through the configured credential-provider command, and "env:NAME" reads one from an environment variable. |

## StorageClasses

StorageClasses is the closed set of semantic storage assignments; when `[storage]` is authored, all six fields are required after fragment layering, while omission assigns every class to `work`.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `work` | string | **yes** |  | Work selects the binding for the shareable work ledger. |
| `graph` | string | **yes** |  | Graph selects the binding for formula graph state. |
| `sessions` | string | **yes** |  | Sessions selects the binding for session lifecycle and durable waits. |
| `messaging` | string | **yes** |  | Messaging selects the binding for mail and external-message state. |
| `orders` | string | **yes** |  | Orders selects the binding for order-run state. |
| `nudges` | string | **yes** |  | Nudges selects the binding for the durable nudge queue. |

## StorageConfig

StorageConfig assigns each semantic storage class to a named binding and defines every nonreserved binding used by those assignments; omitting `[storage]` keeps every class on the reserved `work` binding.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `classes` | StorageClasses | **yes** |  | Classes contains the complete class-to-binding assignment. |
| `bindings` | map[string]StorageBindingConfig |  |  | Bindings defines named provider-backed bindings. The reserved work binding is synthesized and must not appear here. |

## Tier

Tier defines per-token-type rates in USD per 1 million tokens.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `prompt_usd_per_1m` | number | **yes** |  |  |
| `completion_usd_per_1m` | number | **yes** |  |  |
| `cache_read_usd_per_1m` | number | **yes** |  |  |
| `cache_creation_usd_per_1m` | number | **yes** |  |  |

## UpstreamEnvBinding

UpstreamEnvBinding is a harness's serving-env contract: the env-var NAMES this CLI reads for the model-serving endpoint and credential.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `base_url` | string |  |  | BaseURL is the env var name the harness reads for the serving base URL. |
| `api_key` | string |  |  | APIKey is the env var name the harness reads for the API key. |
| `auth_token` | string |  |  | AuthToken is the env var name the harness reads for a bearer auth token. |

## UpstreamSpec

UpstreamSpec is a named model-serving endpoint preset (Phase C — the Upstream axis: WHO serves+resolves the model).

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `description` | string |  |  | Description is a human-readable summary shown in tooling. |
| `base_url` | string |  |  | BaseURL is the abstract serving endpoint, rendered onto the harness's base_url env var name (UpstreamEnvBinding.BaseURL). |
| `api_key` | string |  |  | APIKey is the abstract credential, rendered onto the harness's api_key env var name. May be a &#36;VAR ref so the secret stays out of config. |
| `auth_token` | string |  |  | AuthToken is an abstract bearer-token credential (an alternative to APIKey for harnesses/upstreams that use a token), rendered onto the harness's auth_token env var name. |
| `base_url_env` | string |  |  | BaseURLEnv/APIKeyEnv/AuthTokenEnv override the HARNESS binding's env-var name for the corresponding abstract field. Needed for GATEWAY harnesses — one CLI (e.g. opencode) fronting many upstreams where the credential env var is upstream-dependent (GROQ_API_KEY, CEREBRAS_API_KEY, …), so the HARNESS has no single binding and the UPSTREAM names its own target. Precedence per field: this override &gt; the harness binding &gt; error. |
| `api_key_env` | string |  |  | APIKeyEnv overrides the harness binding's api_key env-var name for this upstream (see BaseURLEnv for when this is needed). |
| `auth_token_env` | string |  |  | AuthTokenEnv overrides the harness binding's auth_token env-var name for this upstream (see BaseURLEnv). |
| `env` | map[string]string |  |  | Env is a harness-specific escape hatch: raw env keys merged AFTER the abstract fields render. Values may use &#36;VAR refs. |

## UsageConfig

UsageConfig holds usage-fact sink settings.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `provider` | string |  |  | Provider selects the usage sink backend:   - "discard" / "fake" → drop all facts   - "exec:&lt;script&gt;" → user-supplied script (JSON fact per line on stdin)   - "" / "local" → durable file-backed JSONL at .gc/usage.jsonl (default) |

## Webhook

Webhook declares a city- or rig-scoped inbound HTTP receiver mounted under /v0/city/{city}/hook/{name}.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the unique webhook identifier and mount segment. |
| `scope` | string |  |  | Scope selects city- or rig-scoped dispatch semantics, mirroring Order.Scope. Empty defaults to city. Enum: `city`, `rig` |
| `rig` | string |  |  | Rig is the authoritative rig binding for a rig-scoped webhook (Scope=="rig"). It is REQUIRED when scope="rig" and forbidden otherwise: the receiver copies it into the dispatch scope so the sink constrains delivery to this rig (R4), and a rule that names any other rig is refused. Without it a rig-scoped webhook fails closed (it can target no rig). Leave unset for city scope. |
| `publication` | ServicePublicationConfig |  |  | Publication declares generic publication intent, reusing the service publication contract. Pack/fragment-contributed public webhooks are capped to tenant unless the city grants them via [webhooks].allow_public. |
| `verify` | WebhookVerify |  |  | Verify declares the signature verification scheme and its inputs. |
| `rule` | []WebhookRule |  |  | Rules maps verified provider events to dispatch targets. |
| `max_per_minute` | integer |  |  | MaxPerMinute is an optional per-webhook self-imposed sustained request ceiling for the E8 rate limiter. SECURITY: a [[webhook]] block may be pack-contributed, and a pack must never be able to weaken the operator's flood defense, so this value may only LOWER a webhook's effective limit — it is min-clamped to the operator-owned ceiling and can never raise it (see WebhookPolicyConfig.EffectiveRateLimit). Leave unset to inherit the operator default/override. |

## WebhookAllowPublic

WebhookAllowPublic is one operator-authored public-exposure grant.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the webhook name being granted public exposure. |
| `source` | string | **yes** |  | Source is the pack/fragment provenance the grant is scoped to. Matched against the webhook's stamped SourceDir. |
| `digest` | string |  |  | Digest pins the content digest of the granted webhook's security-relevant fields (see WebhookContentDigest). It is REQUIRED for the grant to honor public exposure: applyWebhookPackGuard recomputes the digest at load and caps the webhook to tenant when the grant has no digest or the digest no longer matches (R3 content-scoped consent), so a content-swap upgrade of a public hook auto-downgrades until the operator re-consents to the new digest. The downgrade warning names the digest to pin. |

## WebhookJWTPolicy

WebhookJWTPolicy is one operator-owned jwt-jwks trust anchor.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  | Name is the webhook this policy applies to (matched against Webhook.Name). |
| `issuer` | string | **yes** |  | Issuer is the required "iss" claim, pinned exactly. |
| `audience` | string | **yes** |  | Audience is the required "aud" claim. |
| `jwks_url` | string | **yes** |  | JWKSURL is the https endpoint publishing the signing keys. |

## WebhookPolicyConfig

WebhookPolicyConfig holds city-level webhook governance authored in the root city.toml under [webhooks].

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `allow_public` | []WebhookAllowPublic |  |  | AllowPublic lists &#123;name, source&#125; grants that permit a pack/fragment webhook to keep publication.visibility="public". Default-closed: a pack/fragment public webhook with no matching grant is capped to tenant. |
| `jwt_policy` | []WebhookJWTPolicy |  |  | JWTPolicies pins the operator-owned trust anchor for each jwt-jwks webhook, keyed by webhook name. Per security review R1, a jwt-jwks webhook's issuer, audience, and JWKS URL are operator-owned and must come from here (the root city.toml [webhooks] block), never from a pack-authored [webhook.verify] table — otherwise a pack could point the trust root at an attacker-controlled issuer/JWKS. The receiver (E3) reads this, not WebhookVerify.Issuer/etc., when constructing the jwt-jwks verifier. |
| `rate_limit` | WebhookRateLimitConfig |  |  | RateLimit holds the operator-owned E8 per-webhook rate-limit governance: the fleet default plus optional per-webhook overrides. Because the whole [webhooks] table is never merged from packs or fragments, a pack cannot touch these values — it can only LOWER its own limit via Webhook.MaxPerMinute (clamped in EffectiveRateLimit). This is the trust boundary for the flood defense: the operator sets the ceiling; packs may only self-restrict below it.  A pointer so an absent [webhooks].rate_limit round-trips cleanly (a zero-value nested table is not suppressed by BurntSushi's omitempty); nil means "use the built-in defaults". |

## WebhookRateLimitConfig

WebhookRateLimitConfig is the operator-owned rate-limit policy authored under the root city.toml [webhooks].rate_limit table.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `per_minute` | integer |  |  | PerMinute is the default sustained request ceiling applied to every webhook that declares no lower self-limit. 0 uses defaultWebhookRateLimitPerMinute. |
| `burst` | integer |  |  | Burst is the token-bucket burst allowance. 0 uses defaultWebhookRateLimitBurst. |
| `override` | []WebhookRateLimitOverride |  |  | Overrides pins an operator-chosen limit for a specific webhook by name. Operator authority: an override may raise OR lower that webhook's limit — it is the operator, not a pack, declaring it. A pack's own MaxPerMinute can then only clamp further downward, never above the override. |

## WebhookRateLimitOverride

WebhookRateLimitOverride is one operator-authored per-webhook rate-limit pin.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **yes** |  |  |
| `per_minute` | integer |  |  |  |
| `burst` | integer |  |  |  |

## WebhookRule

WebhookRule maps one verified provider event to a dispatch target.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `event` | string | **yes** |  | Event is the provider event type this rule matches (e.g. pull_request). |
| `match` | map[string]string |  |  | Match is an exact-equality dotted-path predicate over the payload. |
| `order` | string |  |  | Order is the target order name for target="order" rules. |
| `rig` | string |  |  | Rig optionally scopes the dispatched order to a rig. |
| `target` | string |  |  | Target selects the dispatch sink: "order" (default) or "conversation". Enum: `order`, `conversation` |
| `args` | map[string]string |  |  | Args maps declared order params to &#123;&#123;payload.path&#125;&#125; projections. |

## WebhookVerify

WebhookVerify declares how an inbound delivery is authenticated.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `scheme` | string |  |  | Scheme selects the built-in verifier (see knownWebhookSchemes). |
| `secret_env` | string |  |  | SecretEnv names the environment variable holding the HMAC/shared secret. |
| `secret_key` | string |  |  | SecretKey is an optional stable rotation-slot identifier. Empty defaults to SecretEnv. |
| `signature_header` | string |  |  | SignatureHeader overrides the request header carrying the signature for generic HMAC schemes (e.g. X-Plane-Signature). |
| `event_header` | string |  |  | EventHeader names the request header carrying the provider event type. |
| `dedup_header` | string |  |  | DedupHeader names the request header whose value is surfaced as the delivery id on webhook.received events for observability. It does NOT key at-least-once dedup for the signature-only schemes (github-hmac-sha256, hmac-sha256, slack-v0, discord-ed25519): those dedup on a hash of the signed body, because an unsigned or coarse header cannot safely key dedup — a captured valid delivery could be replayed under a fresh header id to re-fire the order. Only jwt-jwks keys dedup directly, on its signed per-delivery-unique "jti". As a consequence two deliveries with byte-identical signed bodies inside the dedup window collapse to one dispatch, so a source that must resend an identical payload has to carry a unique value inside the signed body. |
| `timestamp_header` | string |  |  | TimestampHeader optionally names a request header carrying a signed timestamp for replay defense. |
| `replay_window` | string |  |  | ReplayWindow bounds the accepted signed-timestamp skew (Go duration). |
| `issuer` | string |  |  | Issuer, JWKSURL, and Audience pin the jwt-jwks trust anchor. Per the security review (R1) these are operator-owned and must be declared in city.toml, never in pack TOML. |
| `jwks_url` | string |  |  |  |
| `audience` | string |  |  |  |
| `bearer_env` | string |  |  | BearerEnv optionally names an env var holding an additional per-source bearer token checked alongside the signature. |
| `allowed_cidrs` | []string |  |  | AllowedCIDRs optionally restricts accepted source addresses (e.g. the GitHub webhook CIDR allowlist). |

## Workspace

Workspace holds city-level metadata and optional defaults that apply to all agents unless overridden per-agent.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string |  |  | Name is the legacy checked-in city name. Runtime identity now resolves from site binding (.gc/site.toml workspace_name), declared config, and basename precedence instead; gc init writes the machine-local name to site.toml and omits it from city.toml. |
| `prefix` | string |  |  | Prefix overrides the auto-derived HQ bead ID prefix. When empty, the prefix is derived from the city Name via DeriveBeadsPrefix. |
| `provider` | string |  |  | Provider is the default provider name used by agents that don't specify one. |
| `timezone` | string |  |  | Timezone is the city-default IANA time zone (e.g. "America/New_York") in which cron order schedules are evaluated when an order does not set its own tz. Empty means the controller's process-local zone. Invalid names fail order discovery loudly rather than falling back silently. |
| `start_command` | string |  |  | StartCommand overrides the provider's command for all agents. |
| `suspended` | boolean |  |  | Suspended is the deprecated pre-runtime-state city suspension flag. Parsed for backwards compatibility and treated as an alias for SuspendedOnStart by [Workspace.EffectiveSuspendedOnStart], so existing cities with `suspended = true` continue to start suspended after upgrade. Live suspend/resume commands no longer write this field. `gc doctor` flags it and offers `--fix` to rename to suspended_on_start. |
| `suspended_on_start` | boolean |  |  | SuspendedOnStart is the city's desired suspension state at start. When true and no explicit entry exists in .gc/runtime/suspension-state.json, the city is treated as suspended. Once the user has explicitly suspended or resumed via `gc suspend/resume`, the runtime state wins. |
| `max_active_sessions` | integer |  |  | MaxActiveSessions is the workspace-level cap on total concurrent sessions. Nil means unlimited. Agents and rigs inherit this if they don't set their own. |
| `session_template` | string |  |  | SessionTemplate is a template string supporting placeholders: &#123;&#123;.City&#125;&#125;, &#123;&#123;.Agent&#125;&#125; (sanitized), &#123;&#123;.Dir&#125;&#125;, &#123;&#123;.Name&#125;&#125;. Controls tmux session naming. Default (empty): "&#123;&#123;.Agent&#125;&#125;" — just the sanitized agent name. Per-city tmux socket isolation makes a city prefix unnecessary. |
| `install_agent_hooks` | []string |  |  | InstallAgentHooks lists provider names whose hooks should be installed into agent working directories. Agent-level overrides workspace-level (replace, not additive). Supported: "claude", "codex", "gemini", "antigravity", "kiro", "opencode", "mimocode", "groq", "cerebras", "copilot", "cursor", "pi", "omp", "kimi". |
| `global_fragments` | []string |  |  | GlobalFragments lists named template fragments injected into every agent's rendered prompt. Applied before per-agent InjectFragments. Each name must match a &#123;&#123; define "name" &#125;&#125; block from a pack's prompts/shared/ directory. |
| `includes` | []string |  |  | Includes is the legacy city.toml pack-composition list.  Deprecated: use root pack.toml [imports.*] instead. Run gc doctor to inspect; gc doctor --fix handles the safe mechanical rewrites available in this release wave. Each entry is a local path, a git source//sub#ref URL, or a GitHub tree URL. |
| `default_rig_includes` | []string |  |  | DefaultRigIncludes is the legacy city.toml default-rig pack list.  Deprecated: use city.toml [defaults.rig.imports.&lt;binding&gt;] instead. Run gc doctor to inspect; gc doctor --fix handles the safe mechanical rewrites available in this release wave. |
| `env` | map[string]string |  |  | Env defines workspace-wide environment variables applied to every managed session. Lowest config-precedence — overridden by provider, agent, and patch env. Use for cross-cutting variables like GC_TARGET_BRANCH that every agent should inherit. |

