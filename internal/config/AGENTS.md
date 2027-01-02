# internal/config — change guide

`internal/config` loads and composes `pack.toml` / `city.toml`: pack
imports, patches, rig overrides, provider resolution, and validation. It is
the machinery beneath the **Pack** primitive and the universal activation
mechanism (capabilities activate from section presence — no capability
flags). Architecture: `engdocs/architecture/config.md`.

## Workflow topology is not fresh worker demand

Pool demand counts, controller demand, and hook claims must all exclude
expanded workflow roots, scopes, and specs even when they retain a route.
Keep never-expanded root-only workflows executable for compatibility, and
keep already-owned workflow anchors available for continuation. Update the
shell count and Go predicates together; otherwise an unclaimable latch can
continually wake replacement workers.

## Runtime-channel configuration

`K8sConfig.ResolveChannel(cityPath, getenv)` is the sole owner of the strict
`channel_*` defaults, ranges and `GC_K8S_CHANNEL_*` overrides. It is pure:
use the injected getter, never I/O, `os.Getenv`, logging or a clock. Trim env
values; preserve TOML strings. Empty strings are unset, while explicit zero
counts and durations are errors. Errors name `[session.k8s]` and the key,
also the env var when applicable, and never echo a value.

Load and reload validate the TOML alone at the existing Secret-projection
validation hook. City startup resolves again with the city's path and env.
An absent effective endpoint returns a zero, disabled result after validating
each present key; cross-field requirements apply only when enabled. Do not
add per-key fragment merging: a fragment's `[session]` still replaces the
whole table. A valid reload is inert for the running hub; channel changes
take effect at the next city start and then each pod's next launch.

`k8s_channel.go` holds the resolver; `ValidateK8sChannel` is the load-time
entry. The authoritative A4 config ruling is on ga-38jje5k2, stamped
2026-12-11T08:50Z.

## Adding agent config fields

When adding a field to `config.Agent`, also add it to `AgentPatch` and
`AgentOverride`, wire it into the shared merge body `applyAgentMutation` (in
`internal/config/patch.go`) — and, for the rig-override path, copy it in
`AgentOverride.toAgentPatch` — and, if the field is a slice/map/pointer,
deep-copy it in `Agent.Clone` (`internal/config/config.go`). All four are
test-guarded, so a missed field fails the build: `TestAgentFieldSync` (struct
field sets), `TestApplyAgentPatchCoversAllFields` /
`TestApplyAgentOverrideCoversAllFields` (merge + `toAgentPatch`
completeness), and `TestAgentCloneIsDeep` (clone deepness). Both patch and
rig override share `applyAgentMutation`, and the pack-load cache
(`deepCopyAgents`) shares `Agent.Clone`.

Pool expansion does **not** share `Agent.Clone`: `deepCopyAgent` in
`cmd/gc/pool.go` hand-copies each field into a fresh `config.Agent`. Add the
new field there too; `TestDeepCopyAgentCoversAllFields` (`cmd/gc/pool_test.go`)
fails if you miss it.

## Adding rig config fields

When adding a field to `config.Rig`, also add the corresponding optional
field to `RigPatch` and wire the merge into `applyRigPatch` so layered
configs (fragments, patches) can override it. No field-sync test exists for
Rig today; the patch path must be checked manually.

Exception: `federation` and `namespace` (`internal/config/rig_federation.go`)
are deliberately absent from `RigPatch`. They decide which rows of a shared
bead store the city may act on, so only the rig's own `[[rigs]]` entry may set
them; a pack-level patch must not be able to drop the guard. Their checks run
in `ValidateRigFederation` on every load and in `ValidateRigFederationLayout`
beside each `ValidateRigs` call. Unlike `ValidateRigs`, a layout failure on
reload is a refusal (`tryReloadConfig`), not a warning: a running city must
not adopt a config that start would refuse.

## Adding `.gc/site.toml` fields

`.gc/site.toml` holds machine-local bindings and may carry tables this binary
does not model, so writers never re-encode `SiteBinding` wholesale. Each
writer passes `persistSiteBinding` a patch that touches only the keys it owns
(`setSiteWorkspaceIdentity`, `setSiteRigBindings`); everything else
round-trips. When adding a field to `SiteBinding` or `RigSiteBinding`, register
its TOML key in `siteBindingKeyOwners` / `rigSiteBindingKeyOwners` and patch it
only in that owning writer. `TestSiteBindingFieldsHaveWriterOwner` fails on an
unregistered field.

## Permission settings

A built-in default never launches the unrestricted mode beside a permission
setting that restricts a session: `decideOptions` (`permission_settings.go`) is
the one place that decides, and `engdocs/design/provider-inheritance.md` ("Permission
settings") has the rules. Compose a provider command through the builders in
`launch_command.go` or `ApplyOptions`; a path that joins `Args` and option
values itself brings the default back. The flags a CLI takes for its permission
settings are data in its built-in profile (`PermissionFlags`): a new spelling
goes there, never into resolver code.

A command line is shell text. Never split one and join it again: that quotes its
`&&` and `$HOME`. `command_line.go` reads a closed list of forms and calls the rest
opaque. Do not teach it more shell: an opaque line is safe, because it runs as written
and is refused beside a restriction, and each form that is read has to be read right.

## Implicit agents carry no prompt_template

`InjectImplicitAgents` leaves `PromptTemplate` empty. The startup prompt of an
implicit agent's session is chosen in `cmd/gc` by `startupPromptTemplate`
through `primeBuiltinPromptFile`; do not stamp a core-pack asset path in config.

## Default lifecycle recovery

The generated `on_death` reopens assigned in-progress work, durable and
ephemeral. Existing `gc.run_target` and `gc.routed_to` values survive unchanged,
and routed work is unassigned for reclaim. When both are absent,
`Agent.PoolName` decides. If it is set, backfill `gc.run_target` with it and
unassign the work. If it is empty, keep the assignee and add no route: the
agent's own qualified name is not a pool route.

The controller builds this command only for expanded pool instances, which
always have a `PoolName`. That includes `max_active_sessions = 1` pools, where
it equals the agent's own qualified name. The empty case is a guard.

## Generated reads re-check what they push

A generated single-store `bd ready` or `bd list` read that pushes
`--metadata-field`, `--unassigned` or `--no-assignee` re-applies the same
predicates to its answer before anything uses the rows. A bead store may
ignore them and return unfiltered rows, as Beads Cloud cells did. Build such a
read from a `pushedReadFilter`: the flags and the jq re-check
(`clientFilterScript`, or `jqSelect` inside an existing jq filter) both render
from it, so they cannot diverge. Leave `--exclude-type` and `--exclude-label`
on the server. Do not add the re-check to the federated `gc ready` programs:
that reader re-applies its predicates in Go, and its programs stay
byte-identical.
