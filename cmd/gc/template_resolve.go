// template_resolve.go extracts a value-producing function for resolving
// agent config into session parameters. Most of the work is pure (provider
// resolution, dir expansion, env merging, prompt rendering).
//
// One side effect lives here by necessity: managed Claude settings are
// projected to .gc/settings.json via ensureClaudeSettingsArgs so that the
// --settings path is on disk before runtime fingerprints are captured. A
// readOnly resolution (agentBuildParams.readOnly) skips it, along with the
// work-dir mkdir and skill snapshot writes.
// This is the single chokepoint for Claude projection — installAgentSideEffects
// skips the "claude" entry in its hook list to avoid duplicate work.
//
// Other side effects (ACP route registration, non-Claude hook installation)
// are handled by the caller (buildOneAgent → installAgentSideEffects).
//
// resolveTemplate returns TemplateParams — a value type suitable for
// session.Manager.CreateFromParams or for constructing runtime.Config.
package main

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/convergence"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/materialize"
	"github.com/gastownhall/gascity/internal/processenv"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/shellquote"
)

const (
	startupPromptDeliveredEnv = "GC_STARTUP_PROMPT_DELIVERED"
	managedSessionHookEnv     = "GC_MANAGED_SESSION_HOOK"
)

// resolvedProviderName returns the resolved harness/provider name, nil-safe (for
// diagnostics on the upstream-binding render path).
func resolvedProviderName(r *config.ResolvedProvider) string {
	if r == nil {
		return ""
	}
	return r.Name
}

// TemplateParams holds all resolved values needed to start a session.
// This is a pure data type — no side effects, no provider references.
type TemplateParams struct {
	// Command is the resolved provider command string.
	Command string
	// Prompt is the fully rendered prompt (with beacon).
	Prompt string
	// Env is the merged environment (passthrough + provider + agent + passthrough vars).
	Env map[string]string
	// OperatorEnv carries only the operator-authored environment layers —
	// workspace.Env, the resolved provider's Env, and agent.Env — a subset
	// of Env that excludes passthrough and generated agentEnv plumbing.
	// Carried to runtime.Config.OperatorEnv (launch-tier fingerprint) so a
	// resolved config env change drives a warm-box relaunch instead of a
	// no-op.
	OperatorEnv map[string]string
	// Upstream is the selected model-serving endpoint name (a key in [upstreams],
	// Phase C). Carried to runtime.Config.Upstream (launch-half fingerprint) so a
	// switch relaunches the warm box; the resolved serving env is already merged
	// into Env (and is not fingerprinted).
	Upstream string
	// Hints contains startup behavior (pre_start, session_setup, etc.).
	Hints agent.StartupHints
	// WorkDir is the resolved absolute working directory.
	WorkDir string
	// SessionName is the computed tmux session name.
	SessionName string
	// Alias is the human-readable session identifier used for commands and mail.
	Alias string
	// ConfiguredNamedIdentity marks a canonical named session bead reserved in config.
	ConfiguredNamedIdentity string
	// ConfiguredNamedMode records the controller mode for canonical named sessions.
	ConfiguredNamedMode string
	// FPExtra carries additional fingerprint data (pool config, etc.).
	FPExtra map[string]string
	// ResolvedProvider is the resolved provider spec (for ACP routing, etc.).
	ResolvedProvider *config.ResolvedProvider
	// TemplateName is the config template name (pool base name or qualified name).
	// For pool instances this is the base template (e.g., "dog"), not the instance.
	TemplateName string
	// InstanceName is the qualified instance name used for display and events.
	// For non-expanding templates it equals TemplateName; for pool instances it's "dog-1".
	InstanceName string
	// RigName is the resolved rig association (empty if none).
	RigName string
	// RigRoot is the absolute path to the associated rig root (empty if none).
	RigRoot string
	// WakeMode controls whether the next wake resumes or starts fresh conversation state.
	WakeMode string
	// IsACP is true when the resolved session transport is SessionTransportACP.
	IsACP bool
	// HookEnabled reports whether provider hooks are installed for this agent.
	// Hooks complement startup delivery but do not replace the initial
	// user-turn prompt. SessionStart hooks can add context, persist session
	// metadata, and start background helpers, but they do not initiate the
	// first model turn on their own.
	HookEnabled bool
	// SessionOverride is the per-agent session provider override (e.g., "acp",
	// "tmux", "exec:..."). Empty means use the city-level default.
	SessionOverride string
	// EffectiveSessionProvider is the actual session provider after applying
	// city-level defaults.
	EffectiveSessionProvider string
	// CityRuntimes is the city's pack-declared runtime registry
	// (config.City.Runtimes), keyed by selection name. Consulted by
	// promptDelivery's oversized-prompt guard so a pack-declared runtime
	// (EffectiveSessionProvider naming one not in the builtin switch) can opt
	// into nudge-fallback delivery. Nil when no city is bound (p.city == nil).
	CityRuntimes map[string]config.DiscoveredRuntime
	// DependencyOnly marks a realized cold slot kept only so dependency wake
	// has something concrete to wake even when pool check wants zero.
	DependencyOnly bool
	// NamedCanonicalOnly marks an on_demand configured named session that is
	// desired only because the tick's session snapshot held its canonical
	// bead (no assigned work wants it). syncSessionBeads creates no row for
	// it when its fresh read finds that bead gone: an operator close won
	// the race (mc-58gr9).
	NamedCanonicalOnly bool
	// ManualSession marks a discovered root created outside pool scale logic
	// (for example via `gc session new`). These sessions stay desired without
	// inflating poolDesired for config-managed slots.
	ManualSession bool
	// PoolSlot is the 1-based slot number within the pool. Set during
	// buildDesiredState for pool instances so syncSessionBeads can stamp
	// pool_slot metadata without reverse-engineering the slot from the name
	// (which fails for namepool-themed instances like "fenrir").
	PoolSlot int
	// BoundStepID is the work-step bead ID bound to this named/direct
	// session, resolved during buildDesiredState from the assigned-work-bead
	// match (namedWorkBeadID). Empty when a named session has no concrete
	// bound step (e.g. always-mode sessions awake on default demand alone).
	// syncSessionBeads uses this to seed gc.bound_step_id and the startup
	// kickoff progress-binding metadata.
	BoundStepID string
	// EnvIdentityStamped reports whether setTemplateEnvIdentity has written
	// an authoritative GC_ALIAS/GC_AGENT identity into Env. resolveTemplate
	// always seeds GC_ALIAS=qualifiedName, so "Env has GC_ALIAS" is not a
	// sufficient signal on its own — callers use this flag to distinguish
	// identity-stamped templates (pool workers, dependency floors) from the
	// resolver's default stamping on ordinary sessions.
	EnvIdentityStamped bool
	// MCPServers is the effective ACP session/new MCP server set for this
	// concrete session context.
	MCPServers []runtime.MCPServerConfig
	// ACPLaunch is the provider's ACP launch for a template that resolves
	// the CLI transport on a provider that supports ACP. A session whose
	// recorded transport is ACP keeps starting with it
	// (templateParamsForSession). Nil for ACP templates and providers
	// without ACP support.
	ACPLaunch *TemplateACPLaunch
	// ProgramStatusArm is the OSC 7501 capture arm for the template's
	// resolved transport (config.ProgramStatusLaunchFor): the provider's
	// declaration, armed by the leaf only under its live switch. It stays out of Hints:
	// templateParamsToConfig applies it, with ProgramStatusEnv, only to a
	// launch whose transport is not ACP, so a session kept on its ACP launch
	// (templateParamsForSession) starts disarmed.
	ProgramStatusArm runtime.ProgramStatusArm
	// ProgramStatusEnv is the declared provider's forced session env that goes
	// with ProgramStatusArm, already expanded. It stays out of Env, so an ACP
	// launch keeps the value Env resolved for any key it names.
	ProgramStatusEnv map[string]string
}

// TemplateACPLaunch is the ACP launch command and session/new MCP server set
// a template would use if it resolved the ACP transport.
type TemplateACPLaunch struct {
	Command    string
	MCPServers []runtime.MCPServerConfig
}

// DisplayName returns the name to use for log messages and event subjects.
// For pool instances this is the instance name (e.g., "dog-1"); for
// non-expanding templates it equals TemplateName.
func (tp TemplateParams) DisplayName() string {
	if tp.InstanceName != "" {
		return tp.InstanceName
	}
	return tp.TemplateName
}

// resolveTemplate computes all session parameters from a config.Agent.
// It also reconciles managed Claude settings before wiring the active
// --settings path so runtime fingerprinting sees the current projected file.
//
// qualifiedName is the agent's canonical identity. fpExtra carries additional
// fingerprint data (e.g., pool bounds); pass nil for pool instances.
func resolveTemplate(p *agentBuildParams, cfgAgent *config.Agent, qualifiedName string, fpExtra map[string]string) (TemplateParams, error) {
	// Step 1: Resolve provider preset.
	resolved, err := config.ResolveProvider(cfgAgent, p.workspace, p.providers, p.lookPath)
	if err != nil {
		return TemplateParams{}, fmt.Errorf("agent %q: %w", qualifiedName, err)
	}
	sessionTransport := config.ResolveSessionCreateTransport(cfgAgent.Session, resolved)
	// Step 2: Validate session vs provider compatibility.
	switch sessionTransport {
	case config.SessionTransportACP:
		if !resolved.SupportsACP {
			return TemplateParams{}, fmt.Errorf("agent %q: session = \"acp\" but provider %q does not support ACP (set supports_acp = true on the provider)", qualifiedName, resolved.Name)
		}
	case "", config.SessionTransportTmux:
	default:
		return TemplateParams{}, fmt.Errorf("agent %q: unknown session transport %q", qualifiedName, sessionTransport)
	}

	// Step 3: Expand dir template.
	dirCtx := sessionSetupContextForAgent(p.cityPath, p.cityName, qualifiedName, cfgAgent, p.rigs)
	resolveWorkDir := resolveConfiguredWorkDir
	if p.readOnly {
		resolveWorkDir = resolveConfiguredWorkDirPath
	}
	workDir, err := resolveWorkDir(p.cityPath, p.cityName, qualifiedName, cfgAgent, p.rigs)
	if err != nil {
		return TemplateParams{}, fmt.Errorf("agent %q: %w", qualifiedName, err)
	}
	rigName := dirCtx.Rig
	rigRoot := dirCtx.RigRoot
	agentBase := dirCtx.AgentBase

	// Step 4: Resolve overlay directory.
	overlayDir := resolveOverlayDir(cfgAgent.OverlayDir, p.cityPath)

	// Step 5: Build copy_files and command with settings args + schema defaults.
	var copyFiles []runtime.CopyEntry
	providerFamily := resolvedProviderLaunchFamily(resolved)
	installHooks := config.ResolveInstallHooks(cfgAgent, p.workspace)
	// The API persists the same composition as a deferred create's baseline
	// (config.BuildProviderTemplateLaunchCommand), so keep it shared.
	command, err := config.ProviderTemplateCommand(resolved, sessionTransport, installHooks, p.providers)
	if err != nil {
		return TemplateParams{}, fmt.Errorf("agent %q: %w", qualifiedName, err)
	}
	var acpCommand string
	if sessionTransport != config.SessionTransportACP && resolved.SupportsACP {
		acpCommand, err = config.ProviderTemplateCommand(resolved, config.SessionTransportACP, installHooks, p.providers)
		if err != nil {
			return TemplateParams{}, fmt.Errorf("agent %q: building ACP launch: %w", qualifiedName, err)
		}
	}
	if p.stderr != nil {
		for _, pin := range resolved.UnhonoredOptionPins() {
			fmt.Fprintln(p.stderr, config.FormatUnhonoredOptionPin(qualifiedName, resolved.Name, pin)) //nolint:errcheck
		}
		if sessionTransport == config.SessionTransportACP {
			if dropped := resolved.ACPDroppedArgs(cfgAgent); len(dropped) > 0 {
				fmt.Fprintln(p.stderr, config.FormatACPOmittedArgs(qualifiedName, resolved.Name, command, dropped)) //nolint:errcheck
			}
		}
	}
	var sa string
	if p.readOnly {
		sa, err = claudeSettingsArgsReadOnly(p.fs, p.cityPath, providerFamily)
	} else {
		sa, err = ensureClaudeSettingsArgs(p.fs, p.cityPath, providerFamily, p.stderr)
	}
	if err != nil {
		return TemplateParams{}, fmt.Errorf("agent %q: %w", qualifiedName, err)
	}
	if sa != "" {
		command = command + " " + sa
		if acpCommand != "" {
			acpCommand = acpCommand + " " + sa
		}
		settingsFile, relDst := claudeSettingsSource(p.cityPath)
		if settingsFile != "" {
			// .gc/settings.json is managed by gc (regenerated on binary upgrade).
			// Using path-only fingerprinting prevents content changes from
			// cascading stale-session drains to unrelated productive sessions.
			// The legacy hooks/claude.json path is user-authored, so it uses
			// content hashing to detect intentional changes. (ga-zfm)
			probed := relDst != path.Join(".gc", "settings.json")
			var contentHash string
			if probed {
				contentHash = runtime.HashPathContent(settingsFile)
			}
			copyFiles = append(copyFiles, runtime.CopyEntry{
				Src: settingsFile, RelDst: relDst,
				Probed: probed, ContentHash: contentHash,
			})
		}
	}
	scriptsDir := citylayout.ScriptsPath(p.cityPath)
	if info, sErr := os.Stat(scriptsDir); sErr == nil && info.IsDir() {
		// Operational/host-tooling scripts (city-*.sh, update-*.sh) are not part
		// of any agent's runtime behavior, so they are excluded from the content
		// hash: editing one must not flip every agent's ContentHash and cascade a
		// fleet-wide config-drift restart (#3840). This mirrors the path-only
		// treatment .gc/settings.json already gets above. Agent-relevant scripts
		// (pack-served helpers, etc.) stay content-hashed so their edits still
		// propagate.
		copyFiles = append(copyFiles, runtime.CopyEntry{
			Src: scriptsDir, RelDst: path.Join(".gc", "scripts"),
			Probed:      true,
			ContentHash: runtime.HashPathContentExcluding(scriptsDir, isOperationalScript),
		})
	}
	copyFiles = stageHookFiles(copyFiles, p.cityPath, workDir, hookFileProvidersForResolved(resolved, installHooks, p.providers), installerOwnedHookPaths(installHooks, p.providers))

	// Step 6: Compute session name.
	// Uses bead-derived naming ("s-{beadID}") when a bead store is available,
	// falling back to the legacy SessionNameFor for backward compatibility.
	tmplName := templateNameFor(cfgAgent, qualifiedName)
	sessName := p.resolveSessionName(qualifiedName, tmplName)

	// Step 7: Resolve session bead ID for traceability.
	// Look up the session bead by session_name to get the bead ID (e.g., mc-cnf).
	// This is what real-world apps use to link beads to session logs.
	sessionBeadID := ""
	if p.sessionBeads != nil {
		for _, b := range p.sessionBeads.OpenInfos() {
			if b.SessionNameMetadata == sessName {
				sessionBeadID = b.ID
				break
			}
		}
	}
	if sessionBeadID == "" && p.beadStore != nil {
		if all, err := session.ExactMetadataSessionCandidates(beads.SessionStore{Store: p.beadStore}, false, map[string]string{"session_name": sessName}); err == nil {
			for _, b := range all {
				if !session.IsSessionBeadOrRepairable(b) || b.Status == "closed" {
					continue
				}
				if b.Metadata["session_name"] == sessName {
					sessionBeadID = b.ID
					break
				}
			}
		}
	}
	if sessionBeadID == "" {
		sessionBeadID = qualifiedName
	}

	// Step 8: Build agent environment.
	agentEnv := map[string]string{
		"GC_SESSION_NAME":     sessName,
		"GC_SESSION_ID":       sessionBeadID,
		"GC_TEMPLATE":         templateNameFor(cfgAgent, qualifiedName),
		"GC_SESSION_ORIGIN":   "ephemeral",
		"GC_AGENT":            sessName,
		"GC_ALIAS":            qualifiedName,
		"GC_DIR":              workDir,
		"GC_BEADS_SCOPE_ROOT": p.cityPath,
		// Explicit empty values matter here. tmux session creation uses `env -u`
		// only for keys present with empty strings, which prevents stale rig
		// scope from leaking out of the tmux server's inherited environment.
		"GC_RIG":      "",
		"GC_RIG_ROOT": "",
		"BEADS_DIR":   "",
		// GT_ROOT stays city-scoped by default. bd formula discovery falls back
		// to $GT_ROOT/.beads/formulas when agents run outside the city/rig repo
		// roots (for example under .gc/agents/... or .gc/worktrees/...).
		// Rig-scoped agents override the rig-specific keys below.
		"GT_ROOT": p.cityPath,
	}
	for key, value := range cityRuntimeEnvMapForCity(p.cityPath) {
		agentEnv[key] = value
	}
	// Override the city-uniform GC_CONTROL_DISPATCHER_TRACE_DEFAULT with a
	// per-dispatcher path so each control-dispatcher writes to its own
	// trace file (closes #1650). Goes in agentEnv (last in mergeEnv) so it
	// wins over both passthroughEnv and the uniform city default seeded by
	// cityRuntimeEnvMapForCity above.
	if cfgAgent.Name == config.ControlDispatcherAgentName {
		agentEnv["GC_CONTROL_DISPATCHER_TRACE_DEFAULT"] = citylayout.ControlDispatcherTraceDefaultPathForRuntimeDirAndName(
			p.cityPath,
			agentEnv["GC_CITY_RUNTIME_DIR"],
			qualifiedName,
		)
	}
	agentEnv["GC_BEADS"] = rawBeadsProviderForScope(rigRoot, p.cityPath)
	if exe, err := os.Executable(); err == nil && exe != "" {
		agentEnv["GC_BIN"] = exe
	}
	storeScopeRoot := agentScopeRoot(cfgAgent, p.cityPath, p.rigs)
	sessionRigRoot := rigRoot
	// Any session that can land in a pod needs the store identity pods verify.
	podSession := sessionProviderUsesK8sPods(effectiveSessionProvider(cfgAgent.Session, p.sessionProvider)) ||
		(strings.TrimSpace(cfgAgent.Session) == "" && sessionProviderUsesK8sPods(strings.TrimSpace(os.Getenv("GC_SESSION"))))
	if podSession {
		if samePath(storeScopeRoot, p.cityPath) {
			sessionRigRoot = ""
		} else {
			sessionRigRoot = storeScopeRoot
		}
	}
	sessionBackendEnv, err := sessionBackendEnvWithError(p.cityPath, sessionRigRoot, p.rigs)
	if err != nil {
		return TemplateParams{}, fmt.Errorf("agent %q: building session backend env: %w", qualifiedName, err)
	}
	// An operator's own [workspace.env], provider or agent value for an http
	// client input wins over the controller's (agentEnv merges last), except
	// BEADS_CREDENTIALS_FILE, which must match the in-process client's.
	var operatorWorkspaceEnv map[string]string
	if p.workspace != nil {
		operatorWorkspaceEnv = p.workspace.Env
	}
	operatorLayers := []map[string]string{expandEnvMap(operatorWorkspaceEnv), expandEnvMap(resolved.Env), expandEnvMap(cfgAgent.Env)}
	withholdOperatorSetLibraryBackendEnv(sessionBackendEnv, operatorLayers...)
	warnPerCityLibraryBackendCredentialsFile(p.stderr, p.cityPath, p.rigs, operatorLayers...)
	for key, value := range sessionBackendEnv {
		agentEnv[key] = value
	}
	if podSession {
		storeIdentityEnv, err := k8sSessionStoreIdentityEnv(p.cityPath, storeScopeRoot, p.city, sessionBackendEnv)
		if err != nil {
			return TemplateParams{}, fmt.Errorf("agent %q: resolving Kubernetes store identity: %w", qualifiedName, err)
		}
		for key, value := range storeIdentityEnv {
			agentEnv[key] = value
		}

		cityBackendEnv := sessionBackendEnv
		if !samePath(storeScopeRoot, p.cityPath) {
			cityBackendEnv, err = sessionBackendEnvWithError(p.cityPath, "", p.rigs)
			if err != nil {
				return TemplateParams{}, fmt.Errorf("agent %q: building City session backend env: %w", qualifiedName, err)
			}
		}
		cityIdentityEnv, err := k8sSessionStoreIdentityEnv(p.cityPath, p.cityPath, p.city, cityBackendEnv)
		if err != nil {
			return TemplateParams{}, fmt.Errorf("agent %q: resolving Kubernetes City store identity: %w", qualifiedName, err)
		}
		for _, key := range []string{"GC_BEADS_PROJECT_ID", "GC_BEADS_PREFIX", "GC_DOLT_DATABASE", "GC_STORE_ROOT", "GC_STORE_SCOPE"} {
			agentEnv["GC_K8S_CITY_"+strings.TrimPrefix(key, "GC_")] = cityIdentityEnv[key]
		}
		cityHost := strings.TrimSpace(cityBackendEnv["GC_DOLT_HOST"])
		cityPort := strings.TrimSpace(cityBackendEnv["GC_DOLT_PORT"])
		if cityHost == "" {
			cityHost = strings.TrimSpace(cityBackendEnv["BEADS_DOLT_SERVER_HOST"])
		}
		if cityPort == "" {
			cityPort = strings.TrimSpace(cityBackendEnv["BEADS_DOLT_SERVER_PORT"])
		}
		agentEnv["GC_K8S_CITY_DOLT_HOST"] = cityHost
		agentEnv["GC_K8S_CITY_DOLT_PORT"] = cityPort
		agentEnv["GC_K8S_CITY_DOLT_MANAGED_LOCAL"] = strings.TrimSpace(cityBackendEnv["GC_DOLT_MANAGED_LOCAL"])
	}
	if rigName != "" {
		agentEnv["GC_RIG"] = rigName
		agentEnv["GC_RIG_ROOT"] = rigRoot
		agentEnv["BEADS_DIR"] = filepath.Join(rigRoot, ".beads")
		agentEnv["GC_BEADS_SCOPE_ROOT"] = rigRoot
	}
	if podSession {
		agentEnv["GC_BEADS_SCOPE_ROOT"] = storeScopeRoot
		agentEnv["GC_STORE_ROOT"] = storeScopeRoot
		agentEnv["BEADS_DIR"] = filepath.Join(storeScopeRoot, ".beads")
	}
	// An agent's own env BEADS_DIR replaces the generated value. Every bd gc
	// routes to a store (gc bd, the stores gc opens) pins BEADS_DIR to that
	// store; any other bd in the session inherits this value, including raw
	// bd that gc runs or renders there unrouted (agent-script bd actions
	// outside cross-store routing, prompt work-query placeholders rendered as
	// raw bd). From bd 1.3.1 on, a BEADS_DIR that names no store leaves raw bd
	// with no store; older bd falls back to the store it finds from its
	// working directory.
	if beadsDir, ok := cfgAgent.Env["BEADS_DIR"]; ok {
		agentEnv["BEADS_DIR"] = processenv.ExpandSessionEnvValue(beadsDir)
	}

	// configDir is the directory agent config-relative paths (pre-start
	// scripts, session setup templates, and {{.ConfigDir}} in prompts)
	// resolve against. Computed once, ahead of Step 9's prompt render, so
	// the PromptContext and Step 11's SessionSetupContext agree (#5315).
	configDir := resolveConfigDir(p.cityPath, cfgAgent.SourceDir)

	// Step 9: Render prompt with beacon.
	var prompt string
	// Merge fragment sources: V1 global_fragments + inject_fragments,
	// per-agent append_fragments, imported-pack [agent_defaults].append_fragments,
	// then city-level [agent_defaults].append_fragments.
	fragments := effectivePromptFragments(
		p.globalFragments,
		cfgAgent.InjectFragments,
		cfgAgent.AppendFragments,
		cfgAgent.InheritedAppendFragments,
		p.appendFragments,
	)
	providerKey, providerDisplayName := providerInfoForAgent(cfgAgent, p.workspace, p.providers)
	packDirs := p.packDirs
	if p.city != nil {
		packDirs = p.city.PackDirsForRig(rigName)
	}
	// renderPrompt returns "" for an empty template path before it reads the
	// context, so the default-branch probe — up to three git subprocesses when
	// the rig records no default_branch — is only worth running when there is a
	// prompt template to render.
	promptTemplate := startupPromptTemplate(p.city, cfgAgent)
	defaultBranch := ""
	if promptTemplate != "" {
		defaultBranch = p.defaultBranch(rigName, workDir)
	}
	topo := config.QueryTopology{}
	if p.city != nil {
		topo.Beads = p.city.Beads
	}
	// Controller-owned: config.QueryTopology{Beads: ...} and NOT
	// cityQueryTopology. Resolving the federation fact means asking the
	// storage routes, and the one-shot funnel that answers for a CLI command
	// (cliStorageRoutes) is explicitly for the half of the program that
	// "never builds a CityRuntime" — a controller reaching it would open the
	// city's binding a second time in a process that already holds it open.
	// The controller's own routes are the right source; threading them into
	// this plumbing is a change to controller wiring, not part of swapping
	// the reader, so it stays with the claim-routing slice (ga-601v2).
	//
	// The four discovery placeholders are a separate question from that
	// storage-route fact. They run verbatim in the agent's own shell, with no
	// hook-style store fan-out around them, so they render against
	// promptQueryTopology, which federates them for a cross-store-eligible agent
	// on a city with configured rigs and asks no storage route. SlingQuery is
	// not a discovery reader and keeps the raw topology.
	promptTopo := promptQueryTopology(topo, cfgAgent, p.rigs)
	promptRes := renderPromptWithMeta(p.fs, p.cityPath, p.cityName, promptTemplate, PromptContext{
		CityRoot:                p.cityPath,
		AgentName:               qualifiedName,
		TemplateName:            cfgAgent.Name,
		BindingName:             cfgAgent.BindingName,
		BindingPrefix:           cfgAgent.BindingPrefix(),
		RigName:                 rigName,
		RigRoot:                 rigRoot,
		WorkDir:                 workDir,
		IssuePrefix:             findRigPrefix(rigName, p.rigs),
		DefaultBranch:           defaultBranch,
		AssignedInProgressQuery: expandAgentCommandTemplate(p.cityPath, p.cityName, cfgAgent, p.rigs, "assigned_in_progress_query", cfgAgent.EffectiveAssignedInProgressQueryFor(promptTopo), p.stderr),
		AssignedReadyQuery:      expandAgentCommandTemplate(p.cityPath, p.cityName, cfgAgent, p.rigs, "assigned_ready_query", cfgAgent.EffectiveAssignedReadyQueryFor(promptTopo), p.stderr),
		RoutedPoolQuery:         expandAgentCommandTemplate(p.cityPath, p.cityName, cfgAgent, p.rigs, "routed_pool_query", cfgAgent.EffectiveRoutedPoolQueryFor(promptTopo), p.stderr),
		WorkQuery:               expandAgentCommandTemplate(p.cityPath, p.cityName, cfgAgent, p.rigs, "work_query", cfgAgent.EffectiveWorkQueryFor(promptTopo), p.stderr),
		SlingQuery:              expandAgentCommandTemplate(p.cityPath, p.cityName, cfgAgent, p.rigs, "sling_query", cfgAgent.EffectiveSlingQuery(), p.stderr),
		ProviderKey:             providerKey,
		ProviderDisplayName:     providerDisplayName,
		InstructionsFile:        instructionsFileForAgent(cfgAgent, p.workspace, p.providers),
		ConfigDir:               configDir,
		Env:                     cfgAgent.Env,
	}, p.sessionTemplate, p.stderr, packDirs, fragments, p.beadStore)
	// A template that was read but failed to parse or execute comes back as
	// its raw {{...}} text; shipping that as a live startup prompt is worse
	// than not starting the agent. A template that cannot be read keeps the
	// beacon-only fallback (the warning is already on stderr).
	var readErr *promptTemplateReadError
	if promptRes.Err != nil && !errors.As(promptRes.Err, &readErr) {
		return TemplateParams{}, fmt.Errorf("rendering prompt_template %q: %w", promptTemplate, promptRes.Err)
	}
	prompt = promptRes.Text
	hasHooks := config.AgentHasHooks(cfgAgent, p.workspace, resolved.Name, p.providers)
	suppressStartupPrompt := suppressStartupPromptForAgent(cfgAgent)
	// The prime instruction tells a non-hook agent to go fetch its context.
	// That is only meaningful when the beacon ships alone (the default branch
	// below): when the rendered prompt is inlined under the beacon, the agent
	// already holds the exact bytes `gc prime` would hand back, so the
	// instruction costs a turn and duplicates the context it just received.
	includePrimeInstruction := !hasHooks && prompt == ""
	beacon := runtime.FormatBeaconAt(p.cityName, qualifiedName, includePrimeInstruction, p.beaconTime)
	prompt = composeStartupPrompt(beacon, prompt, suppressStartupPrompt)

	// The session runtime as the skill/MCP materialization gates read it
	// (steps 9b, 11b, 11c).
	materializationRT := materializationRuntimeFor(p.city, p.cityName, p.cityPath, p.sessionProvider)

	// Step 9b: Append the assigned-skills appendix when the agent
	// has a vendor sink, hasn't opted out, AND the runtime actually
	// delivers the skills to the session workdir. The appendix claims
	// "these skills are materialized in your provider's skill
	// directory and load automatically" — that claim has to match
	// reality, so we gate on the same availability conditions as
	// materialization itself:
	//
	//   - Stage-1-eligible runtime + workdir == scope root: stage 1
	//     wrote the sink into the scope root the agent sees.
	//   - Stage-2-eligible runtime (regardless of workdir): the
	//     session PreStart invokes `gc internal materialize-skills`
	//     into the session workdir before the agent starts.
	//
	// Agents for which neither path delivers (ACP, k8s, hybrid,
	// subprocess with WorkDir ≠ scope root — because subprocess
	// doesn't execute PreStart) get no appendix; we'd be lying to
	// them. Discovered via the pass-1 Codex review.
	if !suppressStartupPrompt && effectiveInjectAssignedSkills(cfgAgent) {
		wsProvider := ""
		if p.workspace != nil {
			wsProvider = p.workspace.Provider
		}
		provider := effectiveAgentProvider(cfgAgent, wsProvider)
		if sinks, err := materialize.ProviderSinks(provider, p.providers); err == nil && len(sinks) > 0 {
			scopeRoot := agentScopeRoot(cfgAgent, p.cityPath, p.rigs)
			canonWorkDir := canonicaliseFilePath(workDir, p.cityPath)
			stage1Delivers := canStage1Materialize(materializationRT, cfgAgent) && canonWorkDir == scopeRoot
			stage2Delivers := isStage2EligibleSession(materializationRT, cfgAgent)
			if stage1Delivers || stage2Delivers {
				var agentCat materialize.AgentCatalog
				if cfgAgent.SkillsDir != "" {
					// Best-effort: a transient I/O failure loading the
					// agent catalog shouldn't break the prompt render.
					// The error is already surfaced via
					// effectiveSkillsForAgent's stderr path earlier in
					// the call graph.
					if c, err := materialize.LoadAgentCatalog(cfgAgent.SkillsDir); err == nil {
						agentCat = c
					}
				}
				if frag := buildAssignedSkillsPromptFragment(cfgAgent, p.sharedSkillCatalogForAgent(cfgAgent), agentCat); frag != "" {
					prompt = prompt + "\n\n" + frag
				}
			}
		}
	}

	// Step 10: Merge environment layers. Workspace.Env sits between
	// passthrough and provider so a per-provider/agent/patch entry can
	// still override a workspace-wide default.
	var workspaceEnv map[string]string
	if p.workspace != nil {
		workspaceEnv = p.workspace.Env
	}
	env := mergeEnv(passthroughEnv(), expandEnvMap(workspaceEnv), expandEnvMap(resolved.Env), expandEnvMap(cfgAgent.Env), agentEnv)
	processenv.PrependGCBinDirToPATH(env, env["GC_BIN"])
	env = convergence.ScrubTokenEnv(env)

	// OperatorEnv carries only the operator-authored layers (workspace,
	// resolved provider, agent) — excluding passthrough and the generated
	// agentEnv plumbing — so a resolved config env change fingerprints as
	// Launch-tier identity instead of a no-op.
	operatorEnv := mergeEnv(expandEnvMap(workspaceEnv), expandEnvMap(resolved.Env), expandEnvMap(cfgAgent.Env))
	operatorEnv = convergence.ScrubTokenEnv(operatorEnv)

	// Step 10b: Upstream axis (Phase C). Inject the selected upstream's serving
	// env LAST so it is authoritative for the model-serving keys, and after
	// ScrubTokenEnv so its credential refs survive — which is exactly why the
	// controller-only re-pin below has to come after this block. The env-ref
	// values ($VAR)
	// resolve from the controller environment via expandEnvMap; the resolved
	// credentials are NOT fingerprinted (the Config.Env allow-list excludes
	// them), only the selected NAME — carried to runtime.Config.Upstream
	// (launch-half) so switching upstream relaunches the agent in the warm box.
	if upstreamName := cfgAgent.Upstream; upstreamName != "" {
		var upstreams map[string]config.UpstreamSpec
		if p.city != nil {
			upstreams = p.city.Upstreams
		}
		spec, ok := upstreams[upstreamName]
		if !ok {
			return TemplateParams{}, fmt.Errorf("agent %q selects upstream %q which is not declared in [upstreams]", qualifiedName, upstreamName)
		}
		// Render the abstract serving fields onto the agent's HARNESS env-var
		// names (the resolved provider's upstream_env binding), so one upstream is
		// portable across harnesses. An abstract field with no matching binding is
		// a hard error — never a silent no-op (config-surface §4). $VAR refs in the
		// values resolve from the controller environment.
		if spec.HasAbstractServing() {
			var binding config.UpstreamEnvBinding
			if resolved != nil {
				binding = resolved.UpstreamEnv
			}
			// Per field, the target env-var name is the upstream's override if set
			// (for gateway harnesses), else the harness binding, else a hard error.
			for _, r := range []struct{ value, override, bound, field string }{
				{spec.BaseURL, spec.BaseURLEnv, binding.BaseURL, "base_url"},
				{spec.APIKey, spec.APIKeyEnv, binding.APIKey, "api_key"},
				{spec.AuthToken, spec.AuthTokenEnv, binding.AuthToken, "auth_token"},
			} {
				if r.value == "" {
					continue
				}
				envName := r.override
				if envName == "" {
					envName = r.bound
				}
				if envName == "" {
					return TemplateParams{}, fmt.Errorf("agent %q upstream %q sets %s, but its harness %q declares no upstream_env.%s binding (set %s_env on the upstream, or upstream_env.%s on the harness)", qualifiedName, upstreamName, r.field, resolvedProviderName(resolved), r.field, r.field, r.field)
				}
				env[envName] = processenv.ExpandSessionEnvValue(r.value)
			}
		}
		// Raw env is the harness-specific escape hatch, merged LAST (wins over the
		// abstract render and ambient/agent env for the keys it sets).
		for k, v := range expandEnvMap(spec.Env) {
			env[k] = v
		}
	}
	// Step 10c: program status (OSC 7501). The arm is the provider's
	// switch-independent declaration (empty for ACP or an undeclared
	// provider), which the leaf arms only under its live switch, so a cached
	// resolution follows a flip either way; the forced env is empty unless the
	// switch is shadow or on. The arm and the forced env stay out of hints and env:
	// templateParamsToConfig applies them to a launch whose transport is not
	// ACP, so a session kept on its ACP launch starts disarmed with this env.
	programStatusArm, programStatusEnv := config.ProgramStatusLaunchFor(p.city, resolved, sessionTransport)
	// Managed agents are Gas City-owned recursive execution environments. Set
	// the GC-only opt-out after configurable layers so child gc commands cannot
	// re-enable product metrics; Beads telemetry remains independent.
	env[execenv.UsageMetricsDisableEnv] = execenv.UsageMetricsDisableValue

	// Same placement, same reason, for the controller-only keys: every layer
	// above is config-authored, so a literal [workspace.env] GC_CONTROLLER_TOKEN
	// — or an upstream whose api_key_env names it — would otherwise overwrite the
	// empty value passthroughEnv() pinned, and the upstream block writes after
	// the ScrubTokenEnv call. Re-pinning after the last writer makes the merge
	// order irrelevant. Empty, not deleted: the session inherits an environment
	// that already carries the controller's value, so only an explicit empty
	// assignment overrides it.
	for key, val := range processenv.ControllerOnlyEnvOverlay() {
		env[key] = val
	}

	// Step 11: Expand session setup templates. configDir was resolved ahead
	// of Step 9 so the prompt's {{.ConfigDir}} and this SessionSetupContext
	// agree (#5315).
	setupCtx := SessionSetupContext{
		Session:       sessName,
		Agent:         qualifiedName,
		AgentBase:     agentBase,
		Rig:           rigName,
		RigRoot:       rigRoot,
		CityRoot:      p.cityPath,
		CityName:      p.cityName,
		WorkDir:       workDir,
		ConfigDir:     configDir,
		DefaultBranch: dirCtx.DefaultBranch,
	}
	if strings.Contains(command, "{{") {
		expanded := expandSessionSetup([]string{command}, setupCtx)
		command = expanded[0]
	}
	if strings.Contains(acpCommand, "{{") {
		expanded := expandSessionSetup([]string{acpCommand}, setupCtx)
		acpCommand = expanded[0]
	}
	expandedSetup := expandSessionSetup(cfgAgent.SessionSetup, setupCtx)
	resolvedScript := config.ResolveSessionSetupScriptPath(p.cityPath, cfgAgent.SourceDir, cfgAgent.SessionSetupScript)
	expandedPreStart := expandSessionSetup(cfgAgent.PreStart, setupCtx)
	expandedLive := expandSessionSetup(cfgAgent.SessionLive, setupCtx)

	// Step 11b: Skill materialization integration (per engdocs
	// skill-materialization.md § "When FingerprintExtra[\"skills:*\"]
	// is populated" and § "Stage 2 runtime gate"). Stage-2 eligible
	// runtimes (tmux for v0.15.1) get a PreStart entry for per-session
	// materialization into non-scope-root workdirs, and every eligible
	// agent gets per-skill FingerprintExtra entries. Those are NextStart
	// (runtime.FingerprintExtraChangePolicy): a skill edit, or a skill
	// added or removed while another remains, reaches the next start's
	// materialization without draining a running session. The PreStart
	// entry is a Restart input present only while the agent has a skill,
	// so a non-scope-root agent drains once when its first skill is added
	// or its last removed, a shared catalog that loads empty included.
	// Stage-2 ineligible runtimes (subprocess/acp/k8s/hybrid/...) get
	// neither — the materializer cannot reach them, so spurious
	// fingerprint drift would cause pointless drain-restart cycles.
	if isStage2EligibleSession(materializationRT, cfgAgent) {
		scopeRoot := agentScopeRoot(cfgAgent, p.cityPath, p.rigs)
		canonWorkDir := canonicaliseFilePath(workDir, p.cityPath)
		wsProvider := ""
		if p.workspace != nil {
			wsProvider = p.workspace.Provider
		}
		sharedCatalog := p.sharedSkillCatalogSnapshotForAgent(cfgAgent)
		desired := effectiveSkillsForAgent(sharedCatalog, cfgAgent, wsProvider, p.providers, p.stderr)
		if len(desired) > 0 {
			fpExtra = mergeSkillFingerprintEntries(fpExtra, desired)
			if canonWorkDir != scopeRoot {
				// Pool instances inherit their skill catalog from the
				// template, not the instance — namepool members (e.g.
				// repo/furiosa from polecat) are not resolvable as
				// standalone agents by `gc internal materialize-skills`.
				// templateNameFor returns cfgAgent.PoolName for pool
				// instances and qualifiedName for singletons.
				materializeAgent := templateNameFor(cfgAgent, qualifiedName)
				switch {
				case p.readOnly:
					// No snapshot write: the start's resolution writes it.
				case sharedCatalog != nil:
					if snapshot, err := encodeSharedCatalogSnapshot(*sharedCatalog); err == nil {
						if writeSkillSnapshotFile(workDir, materializeAgent, snapshot) == "" {
							removeSkillSnapshotFile(workDir, materializeAgent)
						}
					} else {
						removeSkillSnapshotFile(workDir, materializeAgent)
					}
				default:
					removeSkillSnapshotFile(workDir, materializeAgent)
				}
				expandedPreStart = appendMaterializeSkillsPreStart(expandedPreStart, materializeAgent, workDir)
			}
		}
	}

	// Step 11c: MCP projection integration. Provider-native MCP config is
	// session/runtime state rather than passive content, so every deliverable
	// target contributes a projection hash to the runtime fingerprint. When the
	// session workdir differs from the scope root, tmux sessions reconcile the
	// workdir-local target via a hidden PreStart command before launch.
	scopeRoot := agentScopeRoot(cfgAgent, p.cityPath, p.rigs)
	canonWorkDir := canonicaliseFilePath(workDir, p.cityPath)
	mcpCity := p.city
	mcpCityIsSynthetic := false
	if mcpCity == nil {
		// Tests sometimes construct agentBuildParams directly without setting
		// city. Build a minimal synthetic config.City so non-MCP resolution still
		// works, but hard-error if that synthetic city resolves any effective MCP.
		mcpCityIsSynthetic = true
		mcpCity = &config.City{
			Providers:         p.providers,
			Rigs:              p.rigs,
			PackGraphOnlyDirs: append([]string(nil), p.packDirs...),
		}
		if p.workspace != nil {
			mcpCity.Workspace = *p.workspace
		}
		cityMCPDir := filepath.Join(p.cityPath, "mcp")
		if info, err := os.Stat(cityMCPDir); err == nil && info.IsDir() {
			mcpCity.PackMCPDir = cityMCPDir
		}
	}
	// Shared-layer servers the provider cannot receive are left out of
	// mcpCatalog and mcpProjection (the agent starts without them; stage 1
	// warns), while agent-local ones fail this agent's start. An ACP session
	// receives every server in-band (session/new), whatever its harness's
	// file projection can carry.
	mcpInBand := sessionTransport == config.SessionTransportACP
	mcp, err := resolveAgentMCPProjection(
		p.cityPath,
		mcpCity,
		cfgAgent,
		qualifiedName,
		workDir,
		resolvedProviderLaunchFamily(resolved),
		mcpInBand,
	)
	if err != nil {
		return TemplateParams{}, fmt.Errorf("agent %q: %w", qualifiedName, err)
	}
	mcpCatalog, mcpProjection := mcp.Catalog, mcp.Projection
	if resolvedServers := len(mcpCatalog.Servers) + len(mcp.Skipped); mcpCityIsSynthetic && resolvedServers > 0 {
		return TemplateParams{}, fmt.Errorf(
			"agent %q: resolveTemplate invoked without config.City but resolved %d MCP server(s) - "+
				"tests exercising MCP must construct a real config.City (the synthetic fallback "+
				"cannot see import/implicit/bootstrap layers and would diverge from production)",
			qualifiedName, resolvedServers,
		)
	}
	if mcpProjection.Provider != "" && len(mcpProjection.Servers) > 0 {
		stage1Delivers := canStage1Materialize(materializationRT, cfgAgent) && canonWorkDir == scopeRoot
		stage2Delivers := isStage2EligibleSession(materializationRT, cfgAgent) && canonWorkDir != scopeRoot
		switch {
		case stage1Delivers || stage2Delivers:
			fpExtra = mergeMCPFingerprintEntry(fpExtra, mcpProjection)
			if stage2Delivers {
				projectAgent := templateNameFor(cfgAgent, qualifiedName)
				expandedPreStart = appendProjectMCPPreStart(expandedPreStart, projectAgent, qualifiedName, workDir)
				warnStage2MCPAdoptionRefusal(p.cityPath, qualifiedName, mcpProjection, p.fs, p.stderr)
			}
		case mcpInBand:
			// No file reaches this session; session/new carries the servers.
		default:
			return TemplateParams{}, fmt.Errorf(
				"agent %q: effective MCP cannot be delivered to workdir %q with session provider %q",
				qualifiedName, workDir, p.sessionProvider,
			)
		}
	} else if mcpProjection.Provider != "" && p.fs != nil &&
		isStage2EligibleSession(materializationRT, cfgAgent) && canonWorkDir != scopeRoot &&
		mcpProjection.IsManaged(p.fs) {
		// The effective catalog is empty, but this stage-2 workdir still holds
		// the target gc projected from an earlier one. The same PreStart
		// removes gc's servers from the target, and its marker, before the
		// session starts. Like any project-mcp PreStart, it stops the start
		// when it fails.
		projectAgent := templateNameFor(cfgAgent, qualifiedName)
		expandedPreStart = appendProjectMCPPreStart(expandedPreStart, projectAgent, qualifiedName, workDir)
	}
	var mcpServers []runtime.MCPServerConfig
	if mcpInBand {
		mcpServers = materialize.RuntimeMCPServers(mcpCatalog.Servers)
	}
	var acpLaunch *TemplateACPLaunch
	if acpCommand != "" {
		acpLaunch = &TemplateACPLaunch{
			Command:    acpCommand,
			MCPServers: materialize.RuntimeMCPServers(mcpCatalog.Servers),
		}
	}

	// Step 12: Build startup hints.
	nudge := cfgAgent.Nudge
	acceptStartupDialogs := resolved.AcceptStartupDialogs
	if suppressStartupPrompt {
		// Deterministic control-dispatcher workers are subprocesses, not
		// interactive model providers. Keep ProcessNames for liveness without
		// routing startup through prompt, nudge, or trust-dialog handling.
		nudge = ""
		accept := false
		acceptStartupDialogs = &accept
	}
	hints := agent.StartupHints{
		Lifecycle:              runtime.Lifecycle(resolved.Lifecycle),
		ReadyPromptPrefix:      resolved.ReadyPromptPrefix,
		ReadyDelayMs:           resolved.ReadyDelayMs,
		NotReadyMarkers:        resolved.NotReadyMarkers,
		ProcessNames:           resolved.ProcessNames,
		EmitsPermissionWarning: resolved.EmitsPermissionWarning,
		AcceptStartupDialogs:   acceptStartupDialogs,
		MouseOn:                cfgAgent.MouseModeOn(),
		Nudge:                  nudge,
		PreStart:               expandedPreStart,
		SessionSetup:           expandedSetup,
		SessionSetupScript:     resolvedScript,
		SessionLive:            expandedLive,
		ProviderName:           resolvedProviderLaunchFamily(resolved),
		ProviderOverlayName:    strings.TrimSpace(resolved.Name),
		InstallAgentHooks:      installHooks,
		PackOverlayDirs:        effectiveOverlayDirs(p.packOverlayDirs, p.rigOverlayDirs, rigName),
		OverlayDir:             overlayDir,
		CopyFiles:              copyFiles,
	}

	params := TemplateParams{
		Command:          command,
		Prompt:           prompt,
		Env:              env,
		OperatorEnv:      operatorEnv,
		Upstream:         cfgAgent.Upstream,
		Hints:            hints,
		WorkDir:          workDir,
		SessionName:      sessName,
		Alias:            qualifiedName,
		FPExtra:          fpExtra,
		ResolvedProvider: resolved,
		TemplateName:     templateNameFor(cfgAgent, qualifiedName),
		InstanceName:     qualifiedName,
		RigName:          rigName,
		RigRoot:          rigRoot,
		WakeMode:         cfgAgent.WakeMode,
		IsACP:            sessionTransport == config.SessionTransportACP,
		HookEnabled:      hasHooks,
		MCPServers:       mcpServers,
		ACPLaunch:        acpLaunch,
		ProgramStatusArm: programStatusArm,
		ProgramStatusEnv: expandEnvMap(programStatusEnv),
	}
	params.SessionOverride = cfgAgent.Session
	params.EffectiveSessionProvider = effectiveSessionProvider(cfgAgent.Session, p.sessionProvider)
	if p.city != nil {
		params.CityRuntimes = p.city.Runtimes
	}
	return params, nil
}

// isOperationalScript reports whether rel (a slash-separated path relative to
// the .gc/scripts directory) names an operational/host-tooling script that is
// not part of any agent's runtime behavior — city lifecycle (city-*.sh) and
// updaters (update-*.sh). Such scripts are excluded from the .gc/scripts content
// hash so editing one does not cascade a fleet-wide config-drift restart (#3840).
// Conservative by design: only these unambiguous host-tooling name patterns are
// excluded; any other script stays content-hashed (keep-probing is the safe
// default so legit pack-served / agent-relevant script edits still propagate).
func isOperationalScript(rel string) bool {
	base := path.Base(rel)
	for _, pat := range []string{"city-*.sh", "update-*.sh"} {
		if ok, _ := path.Match(pat, base); ok {
			return true
		}
	}
	return false
}

// composeStartupPrompt combines the session beacon with the rendered prompt
// into the startup prompt a launch delivers: empty when the agent's startup
// prompt is suppressed, the beacon alone when nothing rendered, and otherwise
// the beacon, a blank line, and the rendered prompt.
func composeStartupPrompt(beacon, prompt string, suppress bool) string {
	switch {
	case suppress:
		return ""
	case prompt != "":
		return beacon + "\n\n" + prompt
	default:
		return beacon
	}
}

func suppressStartupPromptForAgent(cfgAgent *config.Agent) bool {
	return config.IsDeterministicControlDispatcher(cfgAgent)
}

func sessionBackendEnvWithError(cityPath, rigRoot string, rigs []config.Rig) (map[string]string, error) {
	env, err := sessionScopeBackendEnvWithError(cityPath, rigRoot, rigs)
	if err != nil {
		return env, err
	}
	// The in-process http lane authenticates from the controller's own
	// credential ladder; carry its inputs so the session's raw bd and gc bd
	// reach the same store on the same credential.
	if err := applyLibraryBackendCredentialEnv(env, cityPath, rigs, projectLibraryBackendSessionEnv); err != nil {
		return env, err
	}
	return env, nil
}

// sessionScopeBackendEnvWithError builds the backend env for the session's own
// bead scope (the city when rigRoot is empty).
func sessionScopeBackendEnvWithError(cityPath, rigRoot string, rigs []config.Rig) (map[string]string, error) {
	env := map[string]string{
		// Suppress bd's built-in Dolt auto-start. The gc controller manages
		// the server; bd's CLI auto-start launches rogue servers from the
		// agent's cwd with the wrong data_dir.
		"BEADS_DOLT_AUTO_START": "0",
	}
	applyBdCLIRemoteSyncOptOut(env)
	applyBdAutoBackupOptOut(env)
	applyBdContributorRoutingOptOut(env)
	// Explicit empty values let tmux unset stale Dolt vars inherited from
	// the server environment when the current city/rig does not use them.
	setProjectedDoltEnvEmpty(env)
	// Only withholdMirroredManagedDoltPort marks a target managed-local. The
	// explicit empty value also outranks a marker that passthroughEnv copies
	// from the controller's own environment.
	env["GC_DOLT_MANAGED_LOCAL"] = ""
	applySessionSharedServerOptOut(env, cityPath, rigRoot)

	// Session env projection must not trigger provider recovery. Session setup
	// only publishes the currently resolved target; store operations use the
	// bd runtime env when recovery is allowed.
	if rigRoot == "" {
		if cityUsesBdStoreContract(cityPath) {
			if err := applyHostedBeadsCredentialEnv(env, cityPath); err != nil {
				return env, err
			}
			if bound, err := applyCityStorageBindingEnv(env, cityPath); err != nil {
				// On projection errors, keep explicit empty keys so tmux
				// clears stale inherited backend variables for the session.
				clearProjectedDoltEnv(env)
				mirrorBeadsDoltEnv(env)
				ensureProjectedDoltEnvExplicit(env)
				return env, err
			} else if bound {
				ensureProjectedDoltEnvExplicit(env)
				return env, nil
			}
		}
		if err := applyResolvedCityDoltEnv(env, cityPath, false); err != nil {
			mirrorBeadsDoltEnv(env)
			if !isRecoverableManagedDoltEnvError(err) {
				return env, err
			}
		} else {
			// The projection carries the live port; withhold it when the
			// scope's own port mirror already carries the same fact, so the
			// session's raw bd follows the mirror across a managed Dolt
			// restart onto a new port (gastownhall/gascity#1656).
			withholdMirroredManagedDoltPort(env, cityPath, cityPath)
		}
		return env, nil
	}

	if cityUsesBdStoreContract(cityPath) {
		if err := applyHostedBeadsCredentialEnv(env, cityPath); err != nil {
			return env, err
		}
	}
	if err := applyResolvedRigDoltEnv(env, cityPath, rigRoot, rigConfigForScopeRoot(cityPath, rigRoot, rigs), false); err != nil {
		mirrorBeadsDoltEnv(env)
		if !isRecoverableManagedDoltEnvError(err) {
			return env, err
		}
	} else {
		// Same withhold as the city branch, judged against the rig's own
		// .beads/dolt-server.port mirror: an inherited-city rig session's
		// raw bd should follow the mirror gc reconciles, not the port dolt
		// ran on when the session was spawned (gastownhall/gascity#1656).
		withholdMirroredManagedDoltPort(env, cityPath, rigRoot)
	}
	return env, nil
}

// templateParamsToConfig converts TemplateParams to the runtime.Config
// needed by Provider.Start. When it materializes the rendered prompt into the
// launch or nudge path, it marks the runtime env so SessionStart hooks can add
// context without repeating the full startup prompt.
func templateParamsToConfig(tp TemplateParams) runtime.Config {
	cfg, _, _ := templateParamsToConfigWithDelivery(tp)
	return cfg
}

// templateParamsToConfigWithDelivery is templateParamsToConfig plus the pure
// promptDelivery result it computed. The launch path (buildPreparedStart) needs
// the Delivered decision to stamp the S19 priming markers, but it must NOT infer
// delivery from cfg.Env[GC_STARTUP_PROMPT_DELIVERED]: the resume override in
// buildPreparedStartWithWorkDirResolver re-sets that env marker to "1" for hook
// consumption even when nothing is delivered that incarnation. Threading the
// result avoids that trap. templateParamsToConfig is the wrapper that discards
// the second and third values; all other call sites are unchanged.
//
// The error return is non-nil only when the rendered prompt is oversized (see
// maxPromptSuffixRawBytes / maxPromptSuffixQuotedBytes in prompt_delivery.go)
// and its effective runtime has no confirmed post-start delivery path — the
// caller must not construct a runtime.Config or call Provider.Start in that
// case (gastownhall/gascity ga-q8wgom.1.1).
func templateParamsToConfigWithDelivery(tp TemplateParams) (runtime.Config, promptDeliveryResult, error) {
	// SessionStart hooks can enrich context, but the startup prompt still needs
	// a first-turn delivery mechanism. Without argv/flag/nudge delivery, freshly
	// spawned workers sit idle at the provider prompt. The routing policy lives
	// in the shared startup prompt plan.
	plan, err := planStartupPrompt(tp.startupPromptSource(), startupPromptFreshLaunch)
	if err != nil {
		return runtime.Config{}, promptDeliveryResult{}, err
	}
	// Startup-hint fields project through the single StartupHints →
	// runtime.Config mapping (agent.StartupHints.ToRuntimeConfig) so a hint
	// added to StartupHints reaches this path automatically instead of being
	// threaded by hand here — the gc-wuofg / gc-0tna7 field-omission class.
	// The reflective guard is agent.TestStartupHintsToRuntimeConfigPropagatesEveryField.
	// Caller-owned, non-hint fields and the path-specific Nudge/MouseOn
	// overrides below are layered on top.
	cfg := tp.Hints.ToRuntimeConfig()
	cfg.Command = tp.Command
	cfg.Upstream = tp.Upstream
	cfg.Env = maps.Clone(tp.Env)
	cfg.OperatorEnv = maps.Clone(tp.OperatorEnv)
	if tp.IsACP {
		cfg.MCPServers = tp.MCPServers
	} else {
		applyTemplateProgramStatus(&cfg, tp)
	}
	cfg.WorkDir = tp.WorkDir
	cfg.FingerprintExtra = tp.FPExtra
	// The plan owns the startup prompt payload (it may prepend the prompt to the
	// configured nudge) and the delivered marker.
	plan.applyTo(&cfg)
	// ga-c4w: interactive `gc session new` sessions (session_origin=manual)
	// resolve mouse-on so the tmux wheel drives copy-mode scrollback, even
	// when the agent config sets no mouse_mode. This is the managed,
	// reconciler-deferred start seam the original API-only fix missed. Scoped
	// to manual on purpose: MouseOn is a core-fingerprint field (locked by
	// runtime.TestConfigFingerprintIncludesMouseOn), so auto-flipping it for
	// long-lived config-declared/named sessions would force a one-time drift
	// restart — they follow their resolved Hints.MouseOn (mouse_mode) instead.
	// Ephemeral pool agents are likewise mouse-off (controller-poll safety).
	cfg.MouseOn = tp.Hints.MouseOn || templateParamsSessionOrigin(tp) == "manual"
	applyT3BridgeRuntimeConfig(tp, cfg.Env)
	return cfg, plan.Delivery, nil
}

// applyTemplateProgramStatus applies a template's OSC 7501 program status to a
// launch whose transport is not ACP: the capture arm, and the forced env
// written over the template env. resolveTemplate's managed pins (the
// usage-metrics opt-out and the controller-only keys) stay the last writers.
// The forced env never reaches OperatorEnv, so it stays off the launch
// fingerprint.
func applyTemplateProgramStatus(cfg *runtime.Config, tp TemplateParams) {
	cfg.ProgramStatus = tp.ProgramStatusArm
	if len(tp.ProgramStatusEnv) == 0 {
		return
	}
	if cfg.Env == nil {
		cfg.Env = make(map[string]string, len(tp.ProgramStatusEnv))
	}
	maps.Copy(cfg.Env, tp.ProgramStatusEnv)
	cfg.Env[execenv.UsageMetricsDisableEnv] = execenv.UsageMetricsDisableValue
	maps.Copy(cfg.Env, processenv.ControllerOnlyEnvOverlay())
}

// logOversizedPromptDelivery emits the one structured launch-log record
// required for every automatic oversized-prompt fallback or hard failure
// (gastownhall/gascity ga-q8wgom.1.1 exit criterion 5): agent/session
// identity, configured and effective delivery mode, effective runtime, raw
// and argv-encoded byte counts, and the threshold values — never prompt
// content. log is *slog.Logger's Warn or Error method, passed as a value so
// the fallback (Warn) and hard-fail (Error) call sites can share one record
// shape.
func logOversizedPromptDelivery(log func(msg string, args ...any), msg string, src startupPromptSource, effectiveMode string) {
	log(msg,
		slog.String("session", src.SessionName),
		slog.String("agent", src.InstanceName),
		slog.String("configured_mode", src.configuredMode()),
		slog.String("effective_mode", effectiveMode),
		slog.String("runtime", src.RuntimeName),
		slog.Int("raw_bytes", len(src.Prompt)),
		slog.Int("argv_bytes", len(shellquote.Quote(src.Prompt))),
		slog.Int("raw_threshold", maxPromptSuffixRawBytes),
		slog.Int("argv_threshold", maxPromptSuffixQuotedBytes),
	)
}

func prependStartupPromptToNudge(prompt, nudge string) string {
	if nudge != "" {
		return prompt + startupPromptNudgeSeparator + nudge
	}
	return prompt
}

const startupPromptNudgeSeparator = "\n\n---\n\n"

// sessionProviderUsesK8sPods reports whether a session provider can run sessions
// in generated Kubernetes pods.
func sessionProviderUsesK8sPods(provider string) bool {
	return provider == "k8s" || provider == "hybrid"
}
