package config

import (
	"errors"
	"fmt"
)

// ErrPatchTargetNotFound reports a [patches] entry whose target is absent from
// the merged config. Callers match it with errors.Is to tell a patch that names
// a missing target (a client error) from other load failures.
var ErrPatchTargetNotFound = errors.New("not found in merged config")

// Patches holds all patch blocks from composition. Patches target existing
// resources by identity key and modify specific fields. They are applied
// after fragment merge, before validation.
type Patches struct {
	// Agents targets agents by rig scope + name.
	Agents []AgentPatch `toml:"agent,omitempty"`
	// NamedSessions targets configured named sessions by (dir, template).
	NamedSessions []NamedSessionPatch `toml:"named_session,omitempty"`
	// Rigs targets rigs by name.
	Rigs []RigPatch `toml:"rigs,omitempty"`
	// Providers targets providers by name.
	Providers []ProviderPatch `toml:"providers,omitempty"`
	// GitHubPRMonitors targets GitHub PR readiness monitors by name.
	GitHubPRMonitors []GitHubPRMonitorPatch `toml:"github_pr_monitor,omitempty"`
}

// AgentPatch modifies existing agents identified by rig scope and Name.
// Pointer fields distinguish "not set" from "set to zero value."
type AgentPatch struct {
	// Dir is the legacy targeting key for rig identity. Empty means
	// city-scoped. New configs should set Rig instead; Dir remains the
	// canonical resolved identity that both keys feed into.
	Dir string `toml:"dir,omitempty"`
	// Rig is new targeting key for rig identity (replaces Dir).
	// "*" matches all rigs + city. Empty means city-scoped unless Dir is set.
	Rig string `toml:"rig,omitempty"`
	// Name is the targeting key (required). Must match an existing agent's name.
	Name string `toml:"name" jsonschema:"required"`
	// WorkDir overrides the agent's session working directory.
	WorkDir *string `toml:"work_dir,omitempty"`
	// TmuxAlias overrides the tmux session name template
	// (see Agent.TmuxAlias for semantics).
	TmuxAlias *string `toml:"tmux_alias,omitempty"`
	// Scope overrides the agent's scope ("city" or "rig").
	Scope *string `toml:"scope,omitempty"`
	// Suspended overrides the agent's suspended state.
	Suspended *bool `toml:"suspended,omitempty"`
	// Pool overrides legacy [pool] fields that map to session scaling.
	Pool *PoolOverride `toml:"pool,omitempty" json:"Pool,omitempty"`
	// Env adds or overrides environment variables.
	Env map[string]string `toml:"env,omitempty" json:"Env,omitempty"`
	// EnvRemove lists env var keys to remove after merging.
	EnvRemove []string `toml:"env_remove,omitempty"`
	// PreStart overrides the agent's pre_start commands.
	PreStart []string `toml:"pre_start,omitempty"`
	// PromptTemplate overrides the prompt template path.
	// Relative paths resolve against the declaring config file's directory
	// (pack-safe). Paths prefixed with "//" resolve against the city root.
	PromptTemplate *string `toml:"prompt_template,omitempty"`
	// Session overrides the session transport ("acp" or "tmux").
	Session *string `toml:"session,omitempty"`
	// Provider overrides the provider name.
	Provider *string `toml:"provider,omitempty"`
	// ContextAdvisory overrides context-pressure guidance for this agent.
	ContextAdvisory *ContextAdvisory `toml:"context_advisory,omitempty" json:"ContextAdvisory,omitempty"`
	// Upstream overrides the model-serving endpoint selection (Phase C).
	Upstream *string `toml:"upstream,omitempty"`
	// Args overrides the provider's default arguments. Leave unset to keep
	// the pack-defined args; set to an empty list to clear them; set to a
	// populated list to replace them entirely (full replace, not append).
	Args *[]string `toml:"args,omitempty"`
	// StartCommand overrides the start command.
	StartCommand *string `toml:"start_command,omitempty"`
	// Lifecycle overrides the runtime lifecycle ("one_shot" or empty).
	Lifecycle *string `toml:"lifecycle,omitempty" jsonschema:"enum=one_shot"`
	// Nudge overrides the nudge text.
	Nudge *string `toml:"nudge,omitempty"`
	// IdleTimeout overrides the idle timeout. Duration string (e.g., "30s", "5m", "1h").
	IdleTimeout *string `toml:"idle_timeout,omitempty"`
	// MaxSessionAge overrides the max session age. Duration string (e.g., "5h").
	MaxSessionAge *string `toml:"max_session_age,omitempty"`
	// MaxSessionAgeJitter overrides the max session age jitter. Duration string (e.g., "15m").
	MaxSessionAgeJitter *string `toml:"max_session_age_jitter,omitempty"`
	// AssignedWorkDeferLimit overrides Agent.AssignedWorkDeferLimit (see that
	// field for semantics).
	AssignedWorkDeferLimit *int `toml:"assigned_work_defer_limit,omitempty"`
	// SleepAfterIdle overrides idle sleep policy for this agent. Accepts a
	// duration string or "off".
	SleepAfterIdle *string `toml:"sleep_after_idle,omitempty"`
	// AutoReclaimStaleClaims overrides Agent.AutoReclaimStaleClaims (see that
	// field for semantics).
	AutoReclaimStaleClaims *bool `toml:"auto_reclaim_stale_claims,omitempty"`
	// InstallAgentHooks overrides the agent's install_agent_hooks list.
	InstallAgentHooks []string `toml:"install_agent_hooks,omitempty"`
	// Skills is a tombstone field retained for v0.15.1 backwards compatibility.
	//
	// Deprecated: removed in v0.16. Tombstone — accepted but ignored. See
	// engdocs/proposals/skill-materialization.md
	Skills []string `toml:"skills,omitempty"`
	// MCP is a tombstone field retained for v0.15.1 backwards compatibility.
	//
	// Deprecated: removed in v0.16. Tombstone — accepted but ignored. See
	// engdocs/proposals/skill-materialization.md
	MCP []string `toml:"mcp,omitempty"`
	// SkillsAppend is a tombstone field retained for v0.15.1 backwards
	// compatibility.
	//
	// Deprecated: removed in v0.16. Tombstone — accepted but ignored. See
	// engdocs/proposals/skill-materialization.md
	SkillsAppend []string `toml:"skills_append,omitempty"`
	// MCPAppend is a tombstone field retained for v0.15.1 backwards
	// compatibility.
	//
	// Deprecated: removed in v0.16. Tombstone — accepted but ignored. See
	// engdocs/proposals/skill-materialization.md
	MCPAppend []string `toml:"mcp_append,omitempty"`
	// HooksInstalled overrides automatic hook detection.
	HooksInstalled *bool `toml:"hooks_installed,omitempty"`
	// InjectAssignedSkills overrides per-agent appendix injection
	// (see Agent.InjectAssignedSkills).
	InjectAssignedSkills *bool `toml:"inject_assigned_skills,omitempty"`
	// SessionSetup overrides the agent's session_setup commands.
	SessionSetup []string `toml:"session_setup,omitempty"`
	// SessionSetupScript overrides the agent's session_setup_script path.
	// Relative paths resolve against the declaring config file's directory
	// (pack-safe). Paths prefixed with "//" resolve against the city root.
	SessionSetupScript *string `toml:"session_setup_script,omitempty"`
	// SessionLive overrides the agent's session_live commands.
	SessionLive []string `toml:"session_live,omitempty"`
	// OverlayDir overrides the agent's overlay_dir path. Copies contents
	// additively into the agent's working directory at startup.
	// Relative paths resolve against the declaring config file's directory
	// (pack-safe). Paths prefixed with "//" resolve against the city root.
	OverlayDir *string `toml:"overlay_dir,omitempty"`
	// DefaultSlingFormula overrides the default sling formula.
	DefaultSlingFormula *string `toml:"default_sling_formula,omitempty"`
	// InjectFragments overrides the agent's inject_fragments list. Leave this
	// field unset to keep inherited fragments; JSON callers may send null for
	// the same no-op. Set an empty list to clear fragments; set a populated
	// list to replace fragments.
	InjectFragments *[]string `toml:"inject_fragments,omitempty"`
	// AppendFragments overrides the agent's append_fragments list.
	AppendFragments []string `toml:"append_fragments,omitempty"`
	// Attach overrides the agent's attach setting.
	Attach *bool `toml:"attach,omitempty"`
	// DependsOn overrides the agent's dependency list.
	DependsOn []string `toml:"depends_on,omitempty"`
	// ResumeCommand overrides the agent's resume_command template.
	ResumeCommand *string `toml:"resume_command,omitempty"`
	// WakeMode overrides the agent's wake mode ("resume" or "fresh").
	WakeMode *string `toml:"wake_mode,omitempty" jsonschema:"enum=resume,enum=fresh"`
	// MouseMode overrides whether tmux mouse mode is preserved ("on" or "off").
	MouseMode *string `toml:"mouse_mode,omitempty" jsonschema:"enum=on,enum=off"`
	// PreStartAppend appends commands to the agent's pre_start list
	// (instead of replacing). Applied after PreStart if both are set.
	PreStartAppend []string `toml:"pre_start_append,omitempty"`
	// SessionSetupAppend appends commands to the agent's session_setup list.
	SessionSetupAppend []string `toml:"session_setup_append,omitempty"`
	// SessionLiveAppend appends commands to the agent's session_live list.
	SessionLiveAppend []string `toml:"session_live_append,omitempty"`
	// InstallAgentHooksAppend appends to the agent's install_agent_hooks list.
	InstallAgentHooksAppend []string `toml:"install_agent_hooks_append,omitempty"`
	// InjectFragmentsAppend appends to the agent's inject_fragments list.
	InjectFragmentsAppend []string `toml:"inject_fragments_append,omitempty"`
	// MaxActiveSessions overrides the agent-level cap on concurrent sessions.
	MaxActiveSessions *int `toml:"max_active_sessions,omitempty"`
	// MinActiveSessions overrides the minimum number of sessions to keep alive.
	MinActiveSessions *int `toml:"min_active_sessions,omitempty"`
	// ScaleCheck overrides the command template whose output reports new
	// unassigned session demand for bead-backed reconciliation. Supports the
	// same Go template placeholders as Agent.scale_check.
	ScaleCheck *string `toml:"scale_check,omitempty"`
	// ScaleCheckAuthoritative overrides whether this pool's ScaleCheck is the
	// last word on new demand, its zeros included. See Agent.
	ScaleCheckAuthoritative *bool `toml:"scale_check_authoritative,omitempty"`
	// OptionDefaults adds or overrides provider option defaults for this agent.
	// Keys are option keys, values are choice values. Merges additively
	// (patch keys win over existing agent keys).
	// Example: option_defaults = { model = "sonnet" }
	OptionDefaults map[string]string `toml:"option_defaults,omitempty" json:"OptionDefaults,omitempty"`
}

// NamedSessionPatch modifies an existing named session identified by canonical
// name or, for compatibility, by an unambiguous template.
type NamedSessionPatch struct {
	// Dir is the targeting key. Empty targets a city-scoped named session.
	Dir string `toml:"dir,omitempty"`
	// Name is the canonical named-session identity. Use this to disambiguate
	// sessions that share the same template.
	Name string `toml:"name,omitempty"`
	// Template is a compatibility targeting key when Name is omitted.
	Template string `toml:"template,omitempty"`
	// Mode overrides the named-session controller mode ("on_demand" or "always").
	Mode *string `toml:"mode,omitempty" jsonschema:"enum=on_demand,enum=always"`
}

// PoolOverride modifies legacy [pool] fields that map to session scaling. Nil fields are not changed.
type PoolOverride struct {
	// Min overrides the minimum number of sessions.
	Min *int `toml:"min,omitempty" jsonschema:"minimum=0"`
	// Max overrides the maximum number of sessions. 0 means no sessions can claim routed work.
	Max *int `toml:"max,omitempty" jsonschema:"minimum=0"`
	// Check overrides the session scale check command template. Supports the
	// same Go template placeholders as Agent.scale_check.
	Check *string `toml:"check,omitempty"`
	// DrainTimeout overrides the drain timeout. Duration string (e.g., "5m", "30m", "1h").
	DrainTimeout *string `toml:"drain_timeout,omitempty"`
	// OnDeath overrides the on_death command template. Supports the same Go
	// template placeholders as Agent.on_death.
	OnDeath *string `toml:"on_death,omitempty"`
	// OnBoot overrides the on_boot command template. Supports the same Go
	// template placeholders as Agent.on_boot.
	OnBoot *string `toml:"on_boot,omitempty"`
}

// RigPatch modifies an existing rig identified by Name.
type RigPatch struct {
	// Name is the targeting key (required). Must match an existing rig's name.
	Name string `toml:"name" jsonschema:"required"`
	// Path overrides the rig's filesystem path.
	Path *string `toml:"path,omitempty"`
	// Prefix overrides the bead ID prefix.
	Prefix *string `toml:"prefix,omitempty"`
	// DefaultBranch overrides the rig's recorded mainline branch.
	DefaultBranch *string `toml:"default_branch,omitempty"`
	// DefaultMergeStrategy overrides the merge strategy `gc sling` stamps on
	// beads routed into this rig. Set to "" to clear the rig's default and go
	// back to leaving merge_strategy unstamped.
	DefaultMergeStrategy *string `toml:"default_merge_strategy,omitempty"`
	// Suspended is the deprecated, pre-runtime-state suspension override.
	// Parsed for backwards compatibility; `gc doctor` surfaces it as a
	// warning and recommends the rename to SuspendedOnStart. No behavioral
	// code path reads it.
	Suspended *bool `toml:"suspended,omitempty"`
	// SuspendedOnStart overrides the rig's desired suspension state at
	// city start. Mirrors Rig.SuspendedOnStart.
	SuspendedOnStart *bool `toml:"suspended_on_start,omitempty"`
	// FormulaVars adds or overrides rig-scoped formula var defaults.
	// Additive merge: patch keys win over existing rig keys, unspecified
	// keys are preserved.
	FormulaVars map[string]string `toml:"formula_vars,omitempty" json:"FormulaVars,omitempty"`
	// BeadsProxiedIdleTimeout overrides the rig's beads_proxied_idle_timeout.
	BeadsProxiedIdleTimeout *string `toml:"beads_proxied_idle_timeout,omitempty"`
	// Doctor overrides keys of the rig's [rigs.doctor] table. A key left
	// unset keeps the rig's value.
	Doctor *RigDoctorConfig `toml:"doctor,omitempty" json:"Doctor,omitempty"`
}

// ProviderPatch modifies an existing provider identified by Name.
type ProviderPatch struct {
	// Name is the targeting key (required). Must match an existing provider's name.
	Name string `toml:"name" jsonschema:"required"`
	// Base overrides the provider's inheritance parent (presence-aware).
	// Pointer to a pointer so the patch can distinguish "no change"
	// (double-nil) from "clear to inherit default" (single-nil value in
	// outer pointer) from "set to explicit empty opt-out" (value "" in
	// inner pointer) from "set to <name>". Callers use:
	//   nil          = patch does not touch Base
	//   &(*string)(nil) = patch clears Base to absent
	//   &(&"")       = patch sets Base = "" (explicit opt-out)
	//   &(&"builtin:codex") = patch sets Base to that value
	Base **string `toml:"base,omitempty"`
	// Command overrides the provider command.
	Command *string `toml:"command,omitempty"`
	// ACPCommand overrides the provider command for ACP transport sessions.
	ACPCommand *string `toml:"acp_command,omitempty"`
	// Args overrides the provider args.
	Args []string `toml:"args,omitempty"`
	// ACPArgs overrides the provider args for ACP transport sessions.
	ACPArgs []string `toml:"acp_args,omitempty"`
	// ArgsAppend overrides the provider args_append list.
	ArgsAppend []string `toml:"args_append,omitempty"`
	// OptionsSchemaMerge overrides the options_schema merge mode.
	OptionsSchemaMerge *string `toml:"options_schema_merge,omitempty"`
	// PromptMode overrides prompt delivery mode.
	PromptMode *string `toml:"prompt_mode,omitempty" jsonschema:"enum=arg,enum=flag,enum=none"`
	// PromptFlag overrides the prompt flag.
	PromptFlag *string `toml:"prompt_flag,omitempty"`
	// ReadyDelayMs overrides the ready delay in milliseconds.
	ReadyDelayMs *int `toml:"ready_delay_ms,omitempty" jsonschema:"minimum=0"`
	// AcceptStartupDialogs overrides startup dialog acceptance behavior.
	AcceptStartupDialogs *bool `toml:"accept_startup_dialogs,omitempty"`
	// Env adds or overrides environment variables.
	Env map[string]string `toml:"env,omitempty" json:"Env,omitempty"`
	// EnvRemove lists env var keys to remove.
	EnvRemove []string `toml:"env_remove,omitempty"`
	// Replace replaces the entire provider block instead of deep-merging.
	Replace bool `toml:"_replace,omitempty"`
}

// GitHubPRMonitorPatch modifies an existing GitHub PR readiness monitor by
// name. Pointer fields distinguish "not set" from "set to zero value."
type GitHubPRMonitorPatch struct {
	// Name is the monitor identity to patch.
	Name string `toml:"name" jsonschema:"required"`
	// Owner overrides the GitHub repository owner or organization.
	Owner *string `toml:"owner,omitempty"`
	// Repo overrides the GitHub repository name.
	Repo *string `toml:"repo,omitempty"`
	// BaseBranches replaces the monitored base branch list. An empty list
	// clears the field and will fail validation unless another patch fills it.
	BaseBranches *[]string `toml:"base_branches,omitempty"`
	// Rig overrides the owning rig.
	Rig *string `toml:"rig,omitempty"`
	// Notify replaces notification recipients. An empty list clears recipients.
	Notify *[]string `toml:"notify,omitempty"`
	// NotifyAppend appends notification recipients after Notify replacement.
	NotifyAppend []string `toml:"notify_append,omitempty"`
	// RepairRoute overrides the repair route target.
	RepairRoute *string `toml:"repair_route,omitempty"`
	// RepairWorkflow overrides the formula attached to repair beads.
	RepairWorkflow *string `toml:"repair_workflow,omitempty"`
	// WebhookSecretEnv overrides the env var containing the webhook secret.
	WebhookSecretEnv *string `toml:"webhook_secret_env,omitempty"`
	// WebhookSecretKey overrides the stable webhook secret key.
	WebhookSecretKey *string `toml:"webhook_secret_key,omitempty"`
	// PollInterval overrides the optional polling cadence.
	PollInterval *string `toml:"poll_interval,omitempty"`
	// MergeQueuePolicy overrides merge-queue signal handling.
	MergeQueuePolicy *string `toml:"merge_queue,omitempty" jsonschema:"enum=ignore,enum=observe,enum=repair"`
}

// IsEmpty reports whether p has no patch operations.
func (p *Patches) IsEmpty() bool {
	return len(p.Agents) == 0 &&
		len(p.NamedSessions) == 0 &&
		len(p.Rigs) == 0 &&
		len(p.Providers) == 0 &&
		len(p.GitHubPRMonitors) == 0
}

// Fragments returns a pointer to the given inject_fragments list for use
// in AgentPatch and AgentOverride literals. Mirrors the three
// presence-aware states of InjectFragments:
//
//	Fragments()                 // empty list: clear
//	Fragments("frag-a")         // single item: replace with one fragment
//	Fragments("frag-a", "...")  // populated list: replace with all fragments
//	nil                         // leave unchanged; do not call Fragments
//
// Calling Fragments() with no arguments is the canonical clear; it
// makes the intent visible at the call site without ad-hoc
// `&[]string{}` literals.
func Fragments(items ...string) *[]string {
	if items == nil {
		items = []string{}
	}
	out := append([]string(nil), items...)
	if out == nil {
		// `append(nil, ...empty...)` returns nil; force a non-nil empty
		// slice so the pointer dereferences to the clear signal.
		out = []string{}
	}
	return &out
}

// ApplyPatches applies all patches to the config. Patches target existing
// resources by identity key. If a patch targets a nonexistent resource,
// an error is returned. Patches are intentional — they never generate
// collision warnings.
func ApplyPatches(cfg *City, patches Patches) error {
	for i, p := range patches.Agents {
		if err := applyAgentPatch(cfg, &p); err != nil {
			return fmt.Errorf("patches.agent[%d]: %w", i, err)
		}
	}
	for i, p := range patches.NamedSessions {
		if err := applyNamedSessionPatch(cfg, &p); err != nil {
			return fmt.Errorf("patches.named_session[%d]: %w", i, err)
		}
	}
	for i, p := range patches.Rigs {
		if err := applyRigPatch(cfg, &p); err != nil {
			return fmt.Errorf("patches.rigs[%d]: %w", i, err)
		}
	}
	for i, p := range patches.Providers {
		if err := applyProviderPatch(cfg, &p); err != nil {
			return fmt.Errorf("patches.providers[%d]: %w", i, err)
		}
	}
	for i, p := range patches.GitHubPRMonitors {
		if err := applyGitHubPRMonitorPatch(cfg, &p); err != nil {
			return fmt.Errorf("patches.github_pr_monitor[%d]: %w", i, err)
		}
	}
	return nil
}

func applyNamedSessionPatch(cfg *City, patch *NamedSessionPatch) error {
	target, matches, err := namedSessionPatchMatches(cfg, patch)
	if err != nil {
		return err
	}
	if len(matches) == 0 {
		return fmt.Errorf("named_session %q %w", target, ErrPatchTargetNotFound)
	}
	if len(matches) > 1 {
		return fmt.Errorf("named_session patch target %q is ambiguous; set name to the named_session identity", target)
	}
	applyNamedSessionPatchFields(&cfg.NamedSessions[matches[0]], patch)
	return nil
}

func namedSessionPatchMatches(cfg *City, patch *NamedSessionPatch) (string, []int, error) {
	if patch.Name == "" && patch.Template == "" {
		return "", nil, fmt.Errorf("named_session patch: name or template is required")
	}
	if patch.Name != "" {
		target := qualifiedNameFromPatch(patch.Dir, patch.Name)
		matches := make([]int, 0, 1)
		for i := range cfg.NamedSessions {
			if cfg.NamedSessions[i].QualifiedName() == target {
				matches = append(matches, i)
			}
		}
		return target, matches, nil
	}

	target := qualifiedNameFromPatch(patch.Dir, patch.Template)
	matches := make([]int, 0, 1)
	for i := range cfg.NamedSessions {
		s := &cfg.NamedSessions[i]
		if s.QualifiedName() == target || s.TemplateQualifiedName() == target {
			matches = append(matches, i)
		}
	}
	return target, matches, nil
}

func applyNamedSessionPatchFields(s *NamedSession, p *NamedSessionPatch) {
	if p.Mode != nil {
		s.Mode = *p.Mode
	}
}

func agentPatchTargetDir(patch *AgentPatch) (string, error) {
	if patch.Dir != "" && patch.Rig != "" && patch.Rig != "*" {
		return "", fmt.Errorf("use only one of dir or rig")
	}
	if patch.Rig != "" && patch.Rig != "*" {
		return patch.Rig, nil
	}
	return patch.Dir, nil
}

// TargetQualifiedName returns the canonical qualified identity this patch
// targets, folding the legacy Dir key and the newer Rig key into a single
// string so a patch authored with either key resolves to the same identity
// ("rigA/name" whether written as dir="rigA" or rig="rigA"). The "*" wildcard
// is preserved as its own scope ("*/name") so a wildcard patch has a stable
// identity distinct from a city-scoped one ("name"). The HTTP patch API and
// the config editor key on this — rather than on Dir alone — so rig- and
// wildcard-targeted patches can be created, retrieved, and deleted by identity.
func (p *AgentPatch) TargetQualifiedName() string {
	dir := p.Dir
	if p.Rig != "" {
		dir = p.Rig
	}
	return qualifiedNameFromPatch(dir, p.Name)
}

// Validate reports whether the patch is a well-formed, resolvable target.
// It enforces the AgentPatch identity contract every write boundary relies on:
// Name is required, and the legacy Dir key and the newer Rig key (including the
// "*" wildcard) are mutually exclusive. The HTTP patch API and the config editor
// call this before persisting so a patch that would hard-fail the next config
// load — an unresolvable dir+rig combination — can never be written to city.toml
// and brick config loading. Apply-time resolution (agentPatchTargetDir and
// applyAgentPatch) enforces the same rule for patches that arrive from other
// sources, so this is a fail-fast guard at the edge, not the only guard.
func (p *AgentPatch) Validate() error {
	if p.Name == "" {
		return fmt.Errorf("agent patch: name is required")
	}
	if p.Dir != "" && p.Rig != "" {
		return fmt.Errorf("agent patch %q: use only one of dir or rig", p.Name)
	}
	return nil
}

// applyAgentPatch finds agent target(s) and applies patch.
func applyAgentPatch(cfg *City, patch *AgentPatch) error {
	if patch.Name == "" {
		return fmt.Errorf("agent patch: name is required")
	}
	if patch.Rig == "*" {
		if patch.Dir != "" {
			return fmt.Errorf("use only one of dir or rig")
		}
		matched := false
		for i := range cfg.Agents {
			a := &cfg.Agents[i]
			if a.Name == patch.Name || a.BindingQualifiedName() == patch.Name {
				applyAgentPatchFields(a, patch)
				matched = true
			}
		}
		if !matched {
			return fmt.Errorf("agent %q %w", qualifiedNameFromPatch("*", patch.Name), ErrPatchTargetNotFound)
		}
		return nil
	}
	targetDir, err := agentPatchTargetDir(patch)
	if err != nil {
		return err
	}
	target := qualifiedNameFromPatch(targetDir, patch.Name)
	for i := range cfg.Agents {
		a := &cfg.Agents[i]
		// V2: match by qualified name so patches targeting "gastown.mayor"
		// find agents with BindingName="gastown" and Name="mayor".
		if AgentMatchesIdentity(a, target) {
			applyAgentPatchFields(a, patch)
			return nil
		}
		// V1 fallback: direct Dir+Name match.
		if a.Dir == targetDir && a.Name == patch.Name {
			applyAgentPatchFields(a, patch)
			return nil
		}
	}
	return fmt.Errorf("agent %q %w", target, ErrPatchTargetNotFound)
}

func applyAgentPatchFields(a *Agent, p *AgentPatch) {
	applyAgentMutation(a, p, SessionSleepSourceAgentPatch)
}

// applyAgentMutation applies the overridable fields of an AgentPatch to an
// agent. Agent patches and rig-scoped agent overrides share this single merge
// body: applyAgentOverride adapts an AgentOverride into an AgentPatch (via
// toAgentPatch) and delegates here, so the two override paths can never
// silently diverge field-by-field. sleepSource records which config layer
// supplied SleepAfterIdle (SessionSleepSourceAgentPatch for patches,
// SessionSleepSourceRigOverride for rig overrides).
//
// TestApplyAgentPatchCoversAllFields and TestApplyAgentOverrideCoversAllFields
// enforce that every overridable field is wired in here (and, for the override
// path, copied by toAgentPatch); a missed field fails the build.
func applyAgentMutation(a *Agent, p *AgentPatch, sleepSource string) {
	if p.WorkDir != nil {
		a.WorkDir = *p.WorkDir
	}
	if p.TmuxAlias != nil {
		a.TmuxAlias = *p.TmuxAlias
	}
	if p.Scope != nil {
		a.Scope = *p.Scope
	}
	if p.Suspended != nil {
		a.Suspended = *p.Suspended
	}
	if len(p.PreStart) > 0 {
		a.PreStart = append([]string(nil), p.PreStart...)
	}
	if len(p.PreStartAppend) > 0 {
		a.PreStart = append(a.PreStart, p.PreStartAppend...)
	}
	if p.PromptTemplate != nil {
		a.PromptTemplate = *p.PromptTemplate
	}
	if p.Session != nil {
		a.Session = *p.Session
	}
	if p.Provider != nil {
		a.Provider = *p.Provider
	}
	if p.ContextAdvisory != nil {
		a.ContextAdvisory = cloneContextAdvisory(p.ContextAdvisory)
	}
	if p.Upstream != nil {
		a.Upstream = *p.Upstream
	}
	if p.Args != nil {
		a.Args = append([]string(nil), (*p.Args)...)
	}
	if p.StartCommand != nil {
		a.StartCommand = *p.StartCommand
	}
	if p.Lifecycle != nil {
		a.Lifecycle = *p.Lifecycle
	}
	if p.Nudge != nil {
		a.Nudge = *p.Nudge
	}
	if p.IdleTimeout != nil {
		a.IdleTimeout = *p.IdleTimeout
	}
	if p.MaxSessionAge != nil {
		a.MaxSessionAge = *p.MaxSessionAge
	}
	if p.MaxSessionAgeJitter != nil {
		a.MaxSessionAgeJitter = *p.MaxSessionAgeJitter
	}
	if p.AssignedWorkDeferLimit != nil {
		a.AssignedWorkDeferLimit = p.AssignedWorkDeferLimit
	}
	if p.SleepAfterIdle != nil {
		a.SleepAfterIdle = NormalizeSleepAfterIdle(*p.SleepAfterIdle)
		a.SleepAfterIdleSource = sleepSource
	}
	if p.AutoReclaimStaleClaims != nil {
		a.AutoReclaimStaleClaims = *p.AutoReclaimStaleClaims
	}
	if len(p.InstallAgentHooks) > 0 {
		a.InstallAgentHooks = append([]string(nil), p.InstallAgentHooks...)
	}
	if len(p.InstallAgentHooksAppend) > 0 {
		a.InstallAgentHooks = append(a.InstallAgentHooks, p.InstallAgentHooksAppend...)
	}
	if p.HooksInstalled != nil {
		a.HooksInstalled = p.HooksInstalled
	}
	if p.InjectAssignedSkills != nil {
		a.InjectAssignedSkills = p.InjectAssignedSkills
	}
	if len(p.SessionSetup) > 0 {
		a.SessionSetup = append([]string(nil), p.SessionSetup...)
	}
	if len(p.SessionSetupAppend) > 0 {
		a.SessionSetup = append(a.SessionSetup, p.SessionSetupAppend...)
	}
	if p.SessionSetupScript != nil {
		a.SessionSetupScript = *p.SessionSetupScript
	}
	if len(p.SessionLive) > 0 {
		a.SessionLive = append([]string(nil), p.SessionLive...)
	}
	if len(p.SessionLiveAppend) > 0 {
		a.SessionLive = append(a.SessionLive, p.SessionLiveAppend...)
	}
	if p.OverlayDir != nil {
		a.OverlayDir = *p.OverlayDir
	}
	if p.DefaultSlingFormula != nil {
		a.DefaultSlingFormula = p.DefaultSlingFormula
	}
	if p.Attach != nil {
		a.Attach = p.Attach
	}
	// TODO: depends_on = [] cannot clear inherited deps (len check skips
	// empty lists). This matches the existing pattern for all list fields
	// (PreStart, SessionSetup, etc.) but limits composability. A broader
	// fix would use *[]string or a presence flag across all list fields.
	if len(p.DependsOn) > 0 {
		a.DependsOn = append([]string(nil), p.DependsOn...)
	}
	if p.ResumeCommand != nil {
		a.ResumeCommand = *p.ResumeCommand
	}
	if p.WakeMode != nil {
		a.WakeMode = *p.WakeMode
	}
	if p.MouseMode != nil {
		a.MouseMode = *p.MouseMode
	}
	// InjectFragments uses presence-aware semantics via *[]string: a nil
	// pointer means "leave unchanged"; a non-nil pointer (even to an
	// empty slice) means "replace the agent's list with exactly this
	// value". The pointer travels through TOML write/read intact —
	// `inject_fragments = []` in a [[patches.agent]] block survives
	// round-trip and clears an inherited list. Without this, downstream
	// editors that want to clear a pack-baseline inject_fragments
	// silently no-op because TOML's omitempty drops `[]string{}` on
	// encode. The existing `len > 0` pattern remains for `depends_on`,
	// `pre_start`, `session_setup`, and other list fields whose UX
	// hasn't asked for clearing yet (see TODO above) — the same
	// presence-aware pattern can be adopted field by field as the need
	// arises.
	if p.InjectFragments != nil {
		a.InjectFragments = append([]string(nil), (*p.InjectFragments)...)
	}
	if len(p.AppendFragments) > 0 {
		a.AppendFragments = append([]string(nil), p.AppendFragments...)
	}
	if len(p.InjectFragmentsAppend) > 0 {
		a.InjectFragments = append(a.InjectFragments, p.InjectFragmentsAppend...)
	}
	// Env: additive merge.
	if len(p.Env) > 0 {
		if a.Env == nil {
			a.Env = make(map[string]string, len(p.Env))
		}
		for k, v := range p.Env {
			a.Env[k] = v
		}
	}
	// EnvRemove: remove keys after merge.
	for _, k := range p.EnvRemove {
		delete(a.Env, k)
	}
	if p.MaxActiveSessions != nil {
		a.MaxActiveSessions = p.MaxActiveSessions
	}
	if p.MinActiveSessions != nil {
		a.MinActiveSessions = p.MinActiveSessions
	}
	if p.ScaleCheck != nil {
		a.ScaleCheck = *p.ScaleCheck
	}
	if p.ScaleCheckAuthoritative != nil {
		a.ScaleCheckAuthoritative = *p.ScaleCheckAuthoritative
	}
	// OptionDefaults: additive merge (patch keys win).
	if len(p.OptionDefaults) > 0 {
		if a.OptionDefaults == nil {
			a.OptionDefaults = make(map[string]string, len(p.OptionDefaults))
		}
		for k, v := range p.OptionDefaults {
			a.OptionDefaults[k] = v
		}
	}
	// Pool: sub-field patching.
	if p.Pool != nil {
		applyPoolOverride(a, p.Pool)
	}
}

// applyPoolOverride maps legacy pool override fields to the new Agent fields.
func applyPoolOverride(a *Agent, po *PoolOverride) {
	if po.Min != nil {
		a.MinActiveSessions = po.Min
	}
	if po.Max != nil {
		a.MaxActiveSessions = po.Max
	}
	if po.Check != nil {
		a.ScaleCheck = *po.Check
	}
	if po.DrainTimeout != nil {
		a.DrainTimeout = *po.DrainTimeout
	}
	if po.OnDeath != nil {
		a.OnDeath = *po.OnDeath
	}
	if po.OnBoot != nil {
		a.OnBoot = *po.OnBoot
	}
}

// applyRigPatch finds a rig by name and applies the patch.
func applyRigPatch(cfg *City, patch *RigPatch) error {
	if patch.Name == "" {
		return fmt.Errorf("rig patch: name is required")
	}
	for i := range cfg.Rigs {
		r := &cfg.Rigs[i]
		if r.Name == patch.Name {
			if patch.Path != nil {
				r.Path = *patch.Path
			}
			if patch.Prefix != nil {
				r.Prefix = *patch.Prefix
			}
			if patch.DefaultBranch != nil {
				r.DefaultBranch = *patch.DefaultBranch
			}
			if patch.DefaultMergeStrategy != nil {
				r.DefaultMergeStrategy = *patch.DefaultMergeStrategy
			}
			if patch.Suspended != nil {
				r.Suspended = *patch.Suspended
			}
			if patch.SuspendedOnStart != nil {
				r.SuspendedOnStart = *patch.SuspendedOnStart
			}
			if patch.BeadsProxiedIdleTimeout != nil {
				v := *patch.BeadsProxiedIdleTimeout
				r.BeadsProxiedIdleTimeout = &v
			}
			if len(patch.FormulaVars) > 0 {
				if r.FormulaVars == nil {
					r.FormulaVars = make(map[string]string, len(patch.FormulaVars))
				}
				for k, v := range patch.FormulaVars {
					r.FormulaVars[k] = v
				}
			}
			r.Doctor = overlayRigDoctor(r.Doctor, patch.Doctor)
			return nil
		}
	}
	return fmt.Errorf("rig %q %w", patch.Name, ErrPatchTargetNotFound)
}

// overlayRigDoctor returns base with patch's set keys applied, in a new value
// so the result shares nothing with patch.
func overlayRigDoctor(base, patch *RigDoctorConfig) *RigDoctorConfig {
	if patch == nil {
		return base
	}
	var merged RigDoctorConfig
	if base != nil {
		merged = *base
	}
	if patch.WorktreeRigWarnSize != "" {
		merged.WorktreeRigWarnSize = patch.WorktreeRigWarnSize
	}
	if patch.WorktreeRigErrorSize != "" {
		merged.WorktreeRigErrorSize = patch.WorktreeRigErrorSize
	}
	return &merged
}

// applyGitHubPRMonitorPatch finds a GitHub PR monitor by name and applies
// the patch.
func applyGitHubPRMonitorPatch(cfg *City, patch *GitHubPRMonitorPatch) error {
	if patch.Name == "" {
		return fmt.Errorf("github pr monitor patch: name is required")
	}
	for i := range cfg.GitHub.PRMonitors {
		monitor := &cfg.GitHub.PRMonitors[i]
		if monitor.Name != patch.Name {
			continue
		}
		if patch.Owner != nil {
			monitor.Owner = *patch.Owner
		}
		if patch.Repo != nil {
			monitor.Repo = *patch.Repo
		}
		if patch.BaseBranches != nil {
			monitor.BaseBranches = append([]string(nil), (*patch.BaseBranches)...)
		}
		if patch.Rig != nil {
			monitor.Rig = *patch.Rig
		}
		if patch.Notify != nil {
			monitor.Notify = append([]string(nil), (*patch.Notify)...)
		}
		if len(patch.NotifyAppend) > 0 {
			monitor.Notify = append(monitor.Notify, patch.NotifyAppend...)
		}
		if patch.RepairRoute != nil {
			monitor.RepairRoute = *patch.RepairRoute
		}
		if patch.RepairWorkflow != nil {
			monitor.RepairWorkflow = *patch.RepairWorkflow
		}
		if patch.WebhookSecretEnv != nil {
			monitor.WebhookSecretEnv = *patch.WebhookSecretEnv
		}
		if patch.WebhookSecretKey != nil {
			monitor.WebhookSecretKey = *patch.WebhookSecretKey
		}
		if patch.PollInterval != nil {
			monitor.PollInterval = *patch.PollInterval
		}
		if patch.MergeQueuePolicy != nil {
			monitor.MergeQueuePolicy = *patch.MergeQueuePolicy
		}
		return nil
	}
	return fmt.Errorf("github pr monitor %q %w", patch.Name, ErrPatchTargetNotFound)
}

// applyProviderPatch modifies a provider. If Replace is true, replaces the
// entire block. Otherwise deep-merges per-field.
func applyProviderPatch(cfg *City, patch *ProviderPatch) error {
	if patch.Name == "" {
		return fmt.Errorf("provider patch: name is required")
	}
	if cfg.Providers == nil {
		return fmt.Errorf("provider %q %w", patch.Name, ErrPatchTargetNotFound)
	}
	spec, ok := cfg.Providers[patch.Name]
	if !ok {
		return fmt.Errorf("provider %q %w", patch.Name, ErrPatchTargetNotFound)
	}
	if patch.Replace {
		// Full replacement — build a new spec from patch fields only.
		var newSpec ProviderSpec
		if patch.Base != nil {
			newSpec.Base = *patch.Base
		}
		if patch.Command != nil {
			newSpec.Command = *patch.Command
		}
		if patch.ACPCommand != nil {
			newSpec.ACPCommand = *patch.ACPCommand
		}
		if len(patch.Args) > 0 {
			newSpec.Args = make([]string, len(patch.Args))
			copy(newSpec.Args, patch.Args)
		}
		if patch.ACPArgs != nil {
			newSpec.ACPArgs = make([]string, len(patch.ACPArgs))
			copy(newSpec.ACPArgs, patch.ACPArgs)
		}
		if len(patch.ArgsAppend) > 0 {
			newSpec.ArgsAppend = make([]string, len(patch.ArgsAppend))
			copy(newSpec.ArgsAppend, patch.ArgsAppend)
		}
		if patch.OptionsSchemaMerge != nil {
			newSpec.OptionsSchemaMerge = *patch.OptionsSchemaMerge
		}
		if patch.PromptMode != nil {
			newSpec.PromptMode = *patch.PromptMode
		}
		if patch.PromptFlag != nil {
			newSpec.PromptFlag = *patch.PromptFlag
		}
		if patch.ReadyDelayMs != nil {
			newSpec.ReadyDelayMs = *patch.ReadyDelayMs
		}
		if patch.AcceptStartupDialogs != nil {
			newSpec.AcceptStartupDialogs = cloneBoolPtr(patch.AcceptStartupDialogs)
		}
		if len(patch.Env) > 0 {
			newSpec.Env = make(map[string]string, len(patch.Env))
			for k, v := range patch.Env {
				newSpec.Env[k] = v
			}
		}
		cfg.Providers[patch.Name] = newSpec
		return nil
	}
	// Deep merge: only set fields override.
	if patch.Base != nil {
		spec.Base = *patch.Base // outer nil handled above; *patch.Base may be nil (clear) or valid
	}
	if patch.Command != nil {
		spec.Command = *patch.Command
	}
	if patch.ACPCommand != nil {
		spec.ACPCommand = *patch.ACPCommand
	}
	if len(patch.Args) > 0 {
		spec.Args = make([]string, len(patch.Args))
		copy(spec.Args, patch.Args)
	}
	if patch.ACPArgs != nil {
		spec.ACPArgs = make([]string, len(patch.ACPArgs))
		copy(spec.ACPArgs, patch.ACPArgs)
	}
	if len(patch.ArgsAppend) > 0 {
		spec.ArgsAppend = make([]string, len(patch.ArgsAppend))
		copy(spec.ArgsAppend, patch.ArgsAppend)
	}
	if patch.OptionsSchemaMerge != nil {
		spec.OptionsSchemaMerge = *patch.OptionsSchemaMerge
	}
	if patch.PromptMode != nil {
		spec.PromptMode = *patch.PromptMode
	}
	if patch.PromptFlag != nil {
		spec.PromptFlag = *patch.PromptFlag
	}
	if patch.ReadyDelayMs != nil {
		spec.ReadyDelayMs = *patch.ReadyDelayMs
	}
	if patch.AcceptStartupDialogs != nil {
		spec.AcceptStartupDialogs = cloneBoolPtr(patch.AcceptStartupDialogs)
	}
	// Env: additive merge.
	if len(patch.Env) > 0 {
		if spec.Env == nil {
			spec.Env = make(map[string]string, len(patch.Env))
		}
		for k, v := range patch.Env {
			spec.Env[k] = v
		}
	}
	for _, k := range patch.EnvRemove {
		delete(spec.Env, k)
	}
	cfg.Providers[patch.Name] = spec
	return nil
}

func qualifiedNameFromPatch(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}
