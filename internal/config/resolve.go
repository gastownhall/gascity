package config

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/gastownhall/gascity/internal/shellquote"
	workerbuiltin "github.com/gastownhall/gascity/internal/worker/builtin"
)

// Sentinel errors for provider resolution.
var (
	// ErrProviderNotFound indicates the provider name is not known.
	ErrProviderNotFound = errors.New("unknown provider")
	// ErrProviderNotInPATH indicates the provider binary is not in PATH.
	ErrProviderNotInPATH = errors.New("provider not found in PATH")
	// ErrUnknownOption indicates an option key not in the schema.
	ErrUnknownOption = errors.New("unknown option")
	// ErrContradictoryPermissions indicates written permission settings that
	// cannot both hold, such as the unrestricted mode beside a sandbox.
	ErrContradictoryPermissions = errors.New("contradictory permission settings")
)

// ProviderNotInPATHError is the structured form of an ErrProviderNotInPATH
// failure: it names the provider reference and the command that did not
// resolve, so callers can act on the two identifiers instead of scraping them
// back out of a formatted string.
//
// The doctor check and the reconciler's report need both as data.
//
// Error() reproduces the previous fmt.Errorf layout byte for byte and Unwrap
// returns ErrProviderNotInPATH, so every existing errors.Is check and every
// message assertion keeps working.
type ProviderNotInPATHError struct {
	// Provider is the provider reference as configured (the [providers.X]
	// key or a built-in preset name), not the resolved binary.
	Provider string
	// Command is the binary that lookPath failed on — pathCheckBinary(),
	// which is the first word of a multi-word command.
	Command string
}

// Error renders the same text the sentinel-wrapping fmt.Errorf produced.
func (e *ProviderNotInPATHError) Error() string {
	return fmt.Sprintf("%s: provider %q command %q", ErrProviderNotInPATH.Error(), e.Provider, e.Command)
}

// Unwrap keeps errors.Is(err, ErrProviderNotInPATH) true for every caller
// that predates the typed form.
func (e *ProviderNotInPATHError) Unwrap() error { return ErrProviderNotInPATH }

// LookPathFunc is the signature for exec.LookPath (or a test fake).
type LookPathFunc func(string) (string, error)

// ResolveProvider determines the fully-resolved provider for an agent.
//
// Resolution chain:
//  1. agent.StartCommand set? Escape hatch → ResolvedProvider{Command: startCommand}
//  2. Determine provider name: agent.Provider > workspace.Provider
//     (workspace.StartCommand is escape hatch if no provider name found)
//  3. Look up ProviderSpec from the explicit city provider catalog
//     (verify binary exists in PATH via lookPath)
//  4. Merge agent-level overrides: non-zero agent fields replace base spec fields
//     (env merges additively — agent env adds to/overrides base env), then
//     decide which permission settings a launch passes: a written one replaces
//     the built-in default, and one that has no effect or contradicts another
//     is an error
//     4b. workspace.StartCommand overrides command (preserves provider settings,
//     clears Args/OptionsSchema/EffectiveDefaults)
//  5. Default prompt_mode to "arg" if still empty
func ResolveProvider(agent *Agent, ws *Workspace, cityProviders map[string]ProviderSpec, lookPath LookPathFunc) (*ResolvedProvider, error) {
	return resolveProvider(agent, ws, cityProviders, lookPath, nil)
}

// resolveProvider is ResolveProvider for an agent whose own command lines, if it has
// any, run in place of what the provider composes: see checkAgentOptions.
func resolveProvider(agent *Agent, ws *Workspace, cityProviders map[string]ProviderSpec, lookPath LookPathFunc, lines []string) (*ResolvedProvider, error) {
	// Step 1: agent.StartCommand is the escape hatch.
	if agent.StartCommand != "" {
		mode := strings.TrimSpace(agent.PromptMode)
		if mode == "" {
			mode = "none"
		}
		resolved := &ResolvedProvider{
			Command:    agent.StartCommand,
			Lifecycle:  agent.Lifecycle,
			PromptMode: mode,
			PromptFlag: agent.PromptFlag,
		}
		if agent.ReadyDelayMs != nil {
			resolved.ReadyDelayMs = *agent.ReadyDelayMs
		}
		if agent.ReadyPromptPrefix != "" {
			resolved.ReadyPromptPrefix = agent.ReadyPromptPrefix
		}
		if len(agent.ProcessNames) > 0 {
			resolved.ProcessNames = cloneStrings(agent.ProcessNames)
		}
		if agent.EmitsPermissionWarning != nil {
			resolved.EmitsPermissionWarning = *agent.EmitsPermissionWarning
		}
		if agent.ResumeCommand != "" {
			resolved.ResumeCommand = agent.ResumeCommand
		}
		resolved.startRestriction = startRestriction(agent, ws, cityProviders, agent.StartCommand)
		return resolved, nil
	}

	// Step 2: determine provider name.
	name := agent.Provider
	if name == "" && ws != nil {
		name = ws.Provider
	}
	if name == "" {
		// No provider name — check workspace start_command escape hatch.
		if ws != nil && ws.StartCommand != "" {
			return &ResolvedProvider{Command: ws.StartCommand, PromptMode: "none", startRestriction: startRestriction(agent, ws, cityProviders, ws.StartCommand)}, nil
		}
		return nil, fmt.Errorf("%w: provider is required; set agent.provider or workspace.provider to a key in [providers]", ErrProviderNotFound)
	}
	if _, ok := cityProviders[name]; !ok {
		return nil, fmt.Errorf("%w: provider %q is not in the explicit provider catalog", ErrProviderNotFound, name)
	}

	// Step 3: look up the ProviderSpec.
	spec, layers, err := lookupProviderLayers(name, cityProviders, lookPath)
	if err != nil {
		return nil, err
	}

	// Step 4: merge agent-level overrides.
	resolved := specToResolved(name, spec)
	resolved.Kind = resolveProviderKind(name, cityProviders)
	// BuiltinAncestor is the chain-derived family name (e.g. "claude"
	// for a custom provider with base = "builtin:claude"). Runtime sites
	// that branch on provider family should consume this field instead
	// of the raw Name. See engdocs/design/provider-inheritance.md
	// §Kind / provider-family propagation.
	resolved.BuiltinAncestor = layers.family
	resolved.Provenance = layers.provenance
	resolved.ACPOmittedArgs = layers.acpOmittedArgs
	mergeAgentOverrides(resolved, agent)
	if len(lines) > 0 {
		resolved.Command, resolved.Args, resolved.ResumeCommand = "", nil, ""
		resolved.ACPCommand, resolved.ACPArgs = "", nil
	}
	err = resolved.checkAgentOptions(agent.OptionDefaults, lines)
	if err == nil && ws != nil {
		err = resolved.checkOwnCommand("start_command", workspaceLayer, ws.StartCommand, false)
		resolved.followStartCommand(ws.StartCommand, startCommandLayer)
	}
	if err == nil {
		err = resolved.settleOptions()
	}
	if err != nil {
		return nil, fmt.Errorf("provider %q: %w", name, err)
	}
	if agent.ResumeCommand == "" {
		err = completeResolvedProviderResumeCommand(resolved)
	} else {
		// The agent's own resume command stays as written, so it has to say itself
		// what restricts the agent.
		resolved.writtenResumeCommand = resolved.ResumeCommand
		if err = resolved.CheckPermissions(nil); err == nil {
			err = resolved.checkOwnCommand(resumeCommandField, agentLayer(agent), agent.ResumeCommand, false)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("provider %q: %w", name, err)
	}

	// Step 4b: workspace.start_command overrides the resolved command when
	// the agent doesn't set its own. Unlike the escape hatch at step 2
	// (which returns a bare provider for the no-provider case), this path
	// preserves all provider settings (PromptMode, ProcessNames, etc.)
	// while replacing the command. Args, OptionsSchema, and
	// EffectiveDefaults are cleared because start_command is the complete
	// command line — appending schema-derived flags would conflict with
	// the user's explicit command.
	if agent.StartCommand == "" && ws != nil && ws.StartCommand != "" {
		// Dropping the schema and the defaults must not lift what somebody wrote.
		byDefault := agent.Provider == "" || agent.Provider == agent.InheritedProvider
		resolved.startRestriction = resolved.restrictionBeside(agent, byDefault && programFamily(ws.StartCommand) != resolved.BuiltinAncestor)
		resolved.Command = ws.StartCommand
		resolved.Args = nil
		resolved.ACPOmittedArgs = nil
		resolved.OptionsSchema = nil
		resolved.EffectiveDefaults = nil
		resolved.OptionFlags = nil
		resolved.DefaultsNotApplied = nil
		// The provider's program-status declaration describes the provider's
		// program, not the operator's replacement command line.
		resolved.ProgramStatus = ProgramStatusBinding{}
	}

	// Step 5: default prompt_mode.
	if resolved.PromptMode == "" {
		resolved.PromptMode = "arg"
	}

	return resolved, nil
}

// AgentProcessNames resolves the process-name hints used to observe an agent's
// runtime liveness, following the same provider resolution path as launch.
func AgentProcessNames(cfg *City, agent Agent, lookPath LookPathFunc) []string {
	if len(agent.ProcessNames) > 0 {
		return append([]string(nil), agent.ProcessNames...)
	}
	if cfg == nil || lookPath == nil {
		return nil
	}
	resolved, err := ResolveProvider(&agent, &cfg.Workspace, cfg.Providers, lookPath)
	if err != nil || len(resolved.ProcessNames) == 0 {
		return nil
	}
	return append([]string(nil), resolved.ProcessNames...)
}

// ResolveInstallHooks returns the hook providers to install for an agent.
// Agent-level overrides workspace-level (replace, not additive).
// Returns nil if neither specifies hooks.
func ResolveInstallHooks(agent *Agent, ws *Workspace) []string {
	if IsDeterministicControlDispatcher(agent) {
		return nil
	}
	if len(agent.InstallAgentHooks) > 0 {
		return agent.InstallAgentHooks
	}
	if ws != nil {
		return ws.InstallAgentHooks
	}
	return nil
}

// lookupProvider finds a ProviderSpec by name, checking city-level providers
// first, then built-in presets. Verifies the binary exists in PATH.
//
// When a city-level provider's Command matches a built-in provider name,
// the built-in is used as a base and city-level fields override it. This
// lets custom provider tiers (e.g. [providers.fast] command = "copilot")
// inherit PromptMode, PromptFlag, ReadyPromptPrefix, etc.
func lookupProvider(name string, cityProviders map[string]ProviderSpec, lookPath LookPathFunc) (*ProviderSpec, error) {
	spec, _, err := lookupProviderLayers(name, cityProviders, lookPath)
	return spec, err
}

// providerLayers is what the layers a provider is merged from say beside the
// merged spec.
type providerLayers struct {
	family         string // the built-in they descend from, or ""
	provenance     ProviderProvenance
	acpOmittedArgs []string // ResolvedProvider.ACPOmittedArgs
}

// lookupProviderLayers is lookupProvider that also reports on the
// schema-normalized layers the merge composes.
func lookupProviderLayers(name string, cityProviders map[string]ProviderSpec, lookPath LookPathFunc) (*ProviderSpec, providerLayers, error) {
	// City-level providers take precedence.
	if cityProviders != nil {
		if spec, ok := cityProviders[name]; ok {
			if spec.Command != "" {
				if _, err := lookPath(spec.pathCheckBinary()); err != nil {
					return nil, providerLayers{}, &ProviderNotInPATHError{Provider: name, Command: spec.pathCheckBinary()}
				}
			}
			// Phase 2+: if the spec has explicit Base declared,
			// resolve via the chain walker so inherited fields propagate.
			// Wrapper providers (aimux-wrapped codex) rely on this path to
			// pick up PermissionModes / OptionsSchema / ReadyDelayMs from
			// the built-in ancestor. base = "" is an explicit standalone
			// opt-out and must not fall through to legacy auto-inheritance.
			if spec.Base != nil {
				if strings.TrimSpace(*spec.Base) == "" {
					standalone, layers := standaloneProviderLayers(name, spec)
					return &standalone, layers, nil
				}
				resolved, err := resolveProviderChain(name, spec, cityProviders, false)
				if err != nil {
					return nil, providerLayers{}, err
				}
				merged := resolvedChainToSpec(resolved, spec)
				if merged.Command != "" {
					if _, err := lookPath(merged.pathCheckBinary()); err != nil {
						return nil, providerLayers{}, &ProviderNotInPATHError{Provider: name, Command: merged.pathCheckBinary()}
					}
				}
				return &merged, providerLayers{
					family:         resolved.BuiltinAncestor,
					provenance:     resolved.Provenance,
					acpOmittedArgs: resolved.ACPOmittedArgs,
				}, nil
			}
			// Phase A legacy: layer city overrides on top of the built-in
			// if the provider name or command matches a known builtin.
			if merged, layers, ok := legacyProviderLayers(name, spec); ok {
				return &merged, layers, nil
			}
			standalone, layers := standaloneProviderLayers(name, spec)
			return &standalone, layers, nil
		}
	}

	// Fall back to built-in presets.
	builtins := BuiltinProviders()
	if spec, ok := builtins[name]; ok {
		if _, err := lookPath(spec.pathCheckBinary()); err != nil {
			return nil, providerLayers{}, &ProviderNotInPATHError{Provider: name, Command: spec.pathCheckBinary()}
		}
		return &spec, providerLayers{}, nil
	}

	return nil, providerLayers{}, fmt.Errorf("%w: %q", ErrProviderNotFound, name)
}

// standaloneProviderLayers is a provider that inherits from nothing: its own
// spec is the one layer.
func standaloneProviderLayers(name string, spec ProviderSpec) (ProviderSpec, providerLayers) {
	spec = normalizeProviderLayerArgsForSchema(spec, spec.OptionsSchema)
	return spec, providerLayers{
		provenance: buildProviderProvenance([]HopIdentity{{Kind: "custom", Name: name}}, []ProviderSpec{spec}),
	}
}

// legacyProviderLayers merges a provider that declares no base over the
// built-in its name or command matches. ok is false when it matches none.
func legacyProviderLayers(name string, spec ProviderSpec) (merged ProviderSpec, layers providerLayers, ok bool) {
	builtins := BuiltinProviders()
	family := name
	base, ok := builtins[family]
	if !ok {
		family = spec.Command
		if base, ok = builtins[family]; !ok {
			return ProviderSpec{}, providerLayers{}, false
		}
	}
	base = normalizeProviderLayerArgsForSchema(base, base.OptionsSchema)
	child := normalizeProviderLayer(spec, base, family)
	chain := []HopIdentity{{Kind: "custom", Name: name}, {Kind: "builtin", Name: family}}
	specs := []ProviderSpec{child, base}
	return MergeProviderOverBuiltin(base, child), providerLayers{
		family:         family,
		provenance:     buildProviderProvenance(chain, specs),
		acpOmittedArgs: acpOmittedArgs(specs),
	}, true
}

// MergeProviderOverBuiltin layers city-level provider fields over a built-in
// base. Non-zero city fields override; zero-value fields inherit the built-in
// defaults. Slice fields (Args, ProcessNames, OptionsSchema) replace entirely
// when non-nil. Map fields (Env, PermissionModes) merge additively (city keys
// override base keys).
//
// Capability bools (EmitsPermissionWarning, SupportsACP, SupportsHooks)
// are tri-state *bool: nil = inherit base, &true = enable, &false =
// explicit disable. A child that sets `supports_hooks = false` now
// suppresses the feature even when inherited from a built-in with &true.
func MergeProviderOverBuiltin(base, city ProviderSpec) ProviderSpec {
	result := base

	// Inheritance control fields: presence-aware for Base.
	if city.Base != nil {
		// City explicitly declared base (may be "" for opt-out, or a
		// named value). Copy the pointer so the presence is preserved
		// through the merge; we do not deep-copy the underlying string.
		b := *city.Base
		result.Base = &b
	}
	if city.OptionsSchemaMerge != "" {
		result.OptionsSchemaMerge = city.OptionsSchemaMerge
	}

	// Scalar fields: override if city defines them.
	if city.DisplayName != "" {
		result.DisplayName = city.DisplayName
	}
	if city.Command != "" {
		result.Command = city.Command
	}
	if city.PromptMode != "" {
		result.PromptMode = city.PromptMode
	}
	if city.PromptFlag != "" {
		result.PromptFlag = city.PromptFlag
	}
	if city.ReadyDelayMs != 0 {
		result.ReadyDelayMs = city.ReadyDelayMs
	}
	if city.ReadyPromptPrefix != "" {
		result.ReadyPromptPrefix = city.ReadyPromptPrefix
	}
	// Tri-state capability bools: city pointer wins when non-nil,
	// otherwise base is preserved (including base's own &false).
	if city.EmitsPermissionWarning != nil {
		result.EmitsPermissionWarning = city.EmitsPermissionWarning
	}
	if city.AcceptStartupDialogs != nil {
		result.AcceptStartupDialogs = cloneBoolPtr(city.AcceptStartupDialogs)
	}
	if city.PathCheck != "" {
		result.PathCheck = city.PathCheck
	}
	if city.SupportsACP != nil {
		result.SupportsACP = city.SupportsACP
	}
	if city.SupportsHooks != nil {
		result.SupportsHooks = city.SupportsHooks
	}
	if city.InstructionsFile != "" {
		result.InstructionsFile = city.InstructionsFile
	}
	if city.ResumeFlag != "" {
		result.ResumeFlag = city.ResumeFlag
	}
	if city.ResumeStyle != "" {
		result.ResumeStyle = city.ResumeStyle
	}
	if city.ResumeCommand != "" {
		result.ResumeCommand = city.ResumeCommand
	}
	if city.SessionIDFlag != "" {
		result.SessionIDFlag = city.SessionIDFlag
	}
	if city.ForkFlag != "" {
		result.ForkFlag = city.ForkFlag
	}
	// Upstream serving-env binding inherits per-field: a child harness keeps the
	// base's env-var names unless it overrides a specific one.
	if city.UpstreamEnv.BaseURL != "" {
		result.UpstreamEnv.BaseURL = city.UpstreamEnv.BaseURL
	}
	if city.UpstreamEnv.APIKey != "" {
		result.UpstreamEnv.APIKey = city.UpstreamEnv.APIKey
	}
	if city.UpstreamEnv.AuthToken != "" {
		result.UpstreamEnv.AuthToken = city.UpstreamEnv.AuthToken
	}
	// Program-status binding merges per sub-field (mergeProgramStatusBinding).
	result.ProgramStatus = mergeProgramStatusBinding(base.ProgramStatus, city.ProgramStatus)

	if city.TitleModel != "" {
		result.TitleModel = city.TitleModel
	}
	if city.ACPCommand != "" {
		result.ACPCommand = city.ACPCommand
	}

	// Slice fields: replace entirely when non-nil.
	if city.Args != nil {
		result.Args = city.Args
		// A more specific args masks every inherited args_append (see
		// acpOmittedArgs); the retained list must agree with Args.
		result.ArgsAppend = nil
	}
	if city.ArgsAppend != nil {
		result.ArgsAppend = append(append([]string(nil), result.ArgsAppend...), city.ArgsAppend...)
		result.Args = append(append([]string(nil), result.Args...), city.ArgsAppend...)
	}
	if city.ProcessNames != nil {
		result.ProcessNames = city.ProcessNames
	}
	if city.NotReadyMarkers != nil {
		result.NotReadyMarkers = cloneStrings(city.NotReadyMarkers)
	}
	pruneOptionDefaults := map[string]bool{}
	if city.OptionsSchema != nil {
		if city.OptionsSchemaMerge == "by_key" {
			result.OptionsSchema, pruneOptionDefaults = mergeOptionsSchemaByKey(base.OptionsSchema, city.OptionsSchema)
		} else {
			result.OptionsSchema = city.OptionsSchema
			pruneOptionDefaults = optionKeysRemovedByReplacement(base.OptionsSchema, city.OptionsSchema)
		}
	}
	if city.PrintArgs != nil {
		result.PrintArgs = city.PrintArgs
	}
	if city.ACPArgs != nil {
		result.ACPArgs = city.ACPArgs
	}

	// Map fields: merge additively (city keys win).
	if city.PermissionModes != nil {
		merged := make(map[string]string, len(base.PermissionModes)+len(city.PermissionModes))
		for k, v := range base.PermissionModes {
			merged[k] = v
		}
		for k, v := range city.PermissionModes {
			merged[k] = v
		}
		result.PermissionModes = merged
	}
	if city.Env != nil {
		merged := make(map[string]string, len(base.Env)+len(city.Env))
		for k, v := range base.Env {
			merged[k] = v
		}
		for k, v := range city.Env {
			merged[k] = v
		}
		result.Env = merged
	}

	// OptionDefaults: merge additively (city keys win), same as Env and PermissionModes.
	if city.OptionDefaults != nil {
		merged := make(map[string]string, len(base.OptionDefaults)+len(city.OptionDefaults))
		for k, v := range base.OptionDefaults {
			merged[k] = v
		}
		for k, v := range city.OptionDefaults {
			merged[k] = v
		}
		result.OptionDefaults = merged
	}
	// So do the permission flags kept from args. Which of a value and kept
	// flags for the same option holds is up to decideOptions.
	if city.optionFlags != nil {
		result.optionFlags = maps.Clone(base.optionFlags)
		if result.optionFlags == nil {
			result.optionFlags = make(map[string][]string, len(city.optionFlags))
		}
		maps.Copy(result.optionFlags, city.optionFlags)
	}
	result.readFlags = mergeReadFlags(base.readFlags, city.readFlags, city.OptionDefaults)
	if len(pruneOptionDefaults) > 0 && result.OptionDefaults != nil {
		merged := make(map[string]string, len(result.OptionDefaults))
		for k, v := range result.OptionDefaults {
			if !pruneOptionDefaults[k] {
				merged[k] = v
			}
		}
		result.OptionDefaults = merged
	}

	return result
}

func mergeOptionsSchemaByKey(base, city []ProviderOption) ([]ProviderOption, map[string]bool) {
	out := make([]ProviderOption, 0, len(base)+len(city))
	index := make(map[string]int, len(base)+len(city))
	pruned := make(map[string]bool)
	for _, opt := range base {
		if opt.Key == "" {
			out = append(out, opt)
			continue
		}
		index[opt.Key] = len(out)
		out = append(out, opt)
	}
	for _, opt := range city {
		if opt.Omit {
			if idx, ok := index[opt.Key]; ok {
				out = append(out[:idx], out[idx+1:]...)
				delete(index, opt.Key)
				for k, v := range index {
					if v > idx {
						index[k] = v - 1
					}
				}
			}
			if opt.Key != "" {
				pruned[opt.Key] = true
			}
			continue
		}
		if idx, ok := index[opt.Key]; ok && opt.Key != "" {
			out[idx] = mergeProviderOptionByKey(out[idx], opt)
			continue
		}
		if opt.Key != "" {
			index[opt.Key] = len(out)
		}
		out = append(out, opt)
	}
	return out, pruned
}

func mergeProviderOptionByKey(base, overlay ProviderOption) ProviderOption {
	out := overlay
	if out.Label == "" {
		out.Label = base.Label
	}
	if out.Type == "" {
		out.Type = base.Type
	}
	if out.Default == "" {
		out.Default = base.Default
	}
	out.Choices = mergeOptionChoicesByValue(base.Choices, overlay.Choices)
	return out
}

func mergeOptionChoicesByValue(base, overlay []OptionChoice) []OptionChoice {
	out := make([]OptionChoice, 0, len(base)+len(overlay))
	index := make(map[string]int, len(base)+len(overlay))
	for _, choice := range base {
		if choice.Value != "" {
			index[choice.Value] = len(out)
		}
		out = append(out, choice)
	}
	for _, choice := range overlay {
		if idx, ok := index[choice.Value]; ok && choice.Value != "" {
			out[idx] = choice
			continue
		}
		if choice.Value != "" {
			index[choice.Value] = len(out)
		}
		out = append(out, choice)
	}
	return out
}

func optionKeysRemovedByReplacement(base, replacement []ProviderOption) map[string]bool {
	if len(base) == 0 {
		return nil
	}
	kept := make(map[string]bool, len(replacement))
	for _, opt := range replacement {
		if opt.Key != "" {
			kept[opt.Key] = true
		}
	}
	removed := make(map[string]bool)
	for _, opt := range base {
		if opt.Key != "" && !kept[opt.Key] {
			removed[opt.Key] = true
		}
	}
	return removed
}

func providerSchemaForLayerArgs(parent, child ProviderSpec) []ProviderOption {
	if child.OptionsSchema == nil {
		return parent.OptionsSchema
	}
	if child.OptionsSchemaMerge == "by_key" {
		schema, _ := mergeOptionsSchemaByKey(parent.OptionsSchema, child.OptionsSchema)
		return schema
	}
	return child.OptionsSchema
}

// normalizeProviderLayer reads the option flags in a layer's launch fields into
// what a merge over parent keeps: those of declared choices into
// option_defaults, other permission flags into optionFlags. family is the
// built-in the layer descends from.
func normalizeProviderLayer(spec, parent ProviderSpec, family string) ProviderSpec {
	schema := providerSchemaForLayerArgs(parent, spec)
	spec = permissionProfileFor(family).recordFlags(spec, parent, schema)
	return normalizeProviderLayerArgsForSchema(spec, schema)
}

func normalizeProviderLayerArgsForSchema(spec ProviderSpec, schema []ProviderOption) ProviderSpec {
	if len(schema) == 0 {
		return spec
	}
	allFlags := CollectAllSchemaFlags(schema)
	if len(allFlags) == 0 {
		return spec
	}
	defaults := cloneStringMap(spec.OptionDefaults)
	if defaults == nil {
		defaults = make(map[string]string)
	}
	if spec.Args != nil {
		spec.Args = stripArgsSlice(spec.Args, allFlags, schema, defaults)
	}
	if spec.ArgsAppend != nil {
		spec.ArgsAppend = stripArgsSlice(spec.ArgsAppend, allFlags, schema, defaults)
	}
	if len(defaults) > 0 || spec.OptionDefaults != nil {
		spec.OptionDefaults = defaults
	}
	return spec
}

// resolveProviderKind determines the canonical builtin provider name for a
// given provider name. If the name is a builtin, it returns itself. If
// it's a custom alias whose Command matches a builtin, it returns the
// builtin name. Otherwise returns the name as-is (no known builtin base).
//
// Limitation: wrapper aliases that use an intermediary launcher
// (e.g., command = "aimux", args = ["run", "gemini"]) are not resolved
// to the underlying builtin provider. The kind will be "aimux" rather
// than "gemini". Fixing this requires a deeper design decision about
// how to parse args for wrapped providers and is deferred.
func resolveProviderKind(name string, cityProviders map[string]ProviderSpec) string {
	builtins := BuiltinProviders()
	if _, ok := builtins[name]; ok {
		return name
	}
	if cityProviders != nil {
		if spec, ok := cityProviders[name]; ok && spec.Command != "" {
			if _, ok := builtins[spec.Command]; ok {
				return spec.Command
			}
		}
	}
	return name
}

// BuiltinFamily returns the built-in ancestor for a provider name,
// resolving the chain if the name refers to a custom provider with
// `base` set. Returns the name itself when it's a built-in, or "" when
// the name is fully custom with no built-in ancestor (including when
// chain resolution fails — callers should treat "" as "family
// undetermined" rather than silently widening the match).
//
// Runtime sites that branch on provider family (soft-escape interrupt,
// default submit, hook handler, skill-sink vendor) MUST consume this
// helper (or ResolvedProvider.BuiltinAncestor when available) instead
// of comparing the raw provider name. This lets a wrapped custom
// provider (e.g. [providers.my-fast-claude] base = "builtin:claude")
// be recognized as claude-family.
func BuiltinFamily(name string, cityProviders map[string]ProviderSpec) string {
	builtins := BuiltinProviders()
	if cityProviders != nil {
		if spec, ok := cityProviders[name]; ok {
			// A city provider with an explicit base declaration owns its
			// family identity, even when it shadows a built-in name.
			if spec.Base != nil {
				if strings.TrimSpace(*spec.Base) == "" {
					return ""
				}
				resolved, err := resolveProviderChain(name, spec, cityProviders, false)
				if err != nil {
					return ""
				}
				return resolved.BuiltinAncestor
			}
			// Phase A legacy auto-inheritance: no `base` declared. Same-name
			// shadowing and command-match both retain the legacy built-in family.
			if _, ok := builtins[name]; ok {
				return name
			}
			if spec.Command != "" {
				if _, ok := builtins[spec.Command]; ok {
					return spec.Command
				}
			}
			return ""
		}
	}
	// Direct built-in match when there is no city-level shadowing provider.
	if _, ok := builtins[name]; ok {
		return name
	}
	return ""
}

// detectProviderName scans PATH for known built-in provider binaries.
// Returns the first found in priority order (see BuiltinProviderOrder).
func detectProviderName(lookPath LookPathFunc) (string, error) {
	builtins := BuiltinProviders()
	order := BuiltinProviderOrder()
	for _, name := range order {
		spec := builtins[name]
		if _, err := lookPath(spec.pathCheckBinary()); err == nil {
			return name, nil
		}
	}
	return "", fmt.Errorf("no supported agent CLI found in PATH (looked for: %s)", strings.Join(order, ", "))
}

// specToResolved converts a ProviderSpec to a ResolvedProvider.
func specToResolved(name string, spec *ProviderSpec) *ResolvedProvider {
	rp := &ResolvedProvider{
		Name:                   name,
		Command:                spec.Command,
		PromptMode:             spec.PromptMode,
		PromptFlag:             spec.PromptFlag,
		ReadyDelayMs:           spec.ReadyDelayMs,
		ReadyPromptPrefix:      spec.ReadyPromptPrefix,
		EmitsPermissionWarning: derefBool(spec.EmitsPermissionWarning),
		AcceptStartupDialogs:   cloneBoolPtr(spec.AcceptStartupDialogs),
		SupportsACP:            derefBool(spec.SupportsACP),
		SupportsHooks:          derefBool(spec.SupportsHooks),
		InstructionsFile:       spec.InstructionsFile,
		ResumeFlag:             spec.ResumeFlag,
		ResumeStyle:            spec.ResumeStyle,
		ResumeCommand:          spec.ResumeCommand,
		SessionIDFlag:          spec.SessionIDFlag,
		ForkFlag:               spec.ForkFlag,
		TitleModel:             spec.TitleModel,
		ACPCommand:             spec.ACPCommand,
		UpstreamEnv:            spec.UpstreamEnv,
		ProgramStatus:          spec.ProgramStatus.clone(),
	}
	// Deep-copy OptionsSchema to avoid aliasing the spec's slice.
	if len(spec.OptionsSchema) > 0 {
		rp.OptionsSchema = make([]ProviderOption, len(spec.OptionsSchema))
		for i, opt := range spec.OptionsSchema {
			rp.OptionsSchema[i] = opt
			if len(opt.Choices) > 0 {
				rp.OptionsSchema[i].Choices = make([]OptionChoice, len(opt.Choices))
				for j, c := range opt.Choices {
					rp.OptionsSchema[i].Choices[j] = c
					if len(c.FlagArgs) > 0 {
						rp.OptionsSchema[i].Choices[j].FlagArgs = make([]string, len(c.FlagArgs))
						copy(rp.OptionsSchema[i].Choices[j].FlagArgs, c.FlagArgs)
					}
					if len(c.FlagAliases) > 0 {
						rp.OptionsSchema[i].Choices[j].FlagAliases = cloneStringSlices(c.FlagAliases)
					}
				}
			}
		}
	}
	// Default InstructionsFile to "AGENTS.md" if unset.
	if rp.InstructionsFile == "" {
		rp.InstructionsFile = "AGENTS.md"
	}
	// Copy slices to avoid aliasing.
	if spec.Args != nil {
		rp.Args = make([]string, len(spec.Args))
		copy(rp.Args, spec.Args)
	}

	if spec.ArgsAppend != nil {
		rp.ArgsAppend = make([]string, len(spec.ArgsAppend))
		copy(rp.ArgsAppend, spec.ArgsAppend)
	}

	// Strip schema-managed flags from Args and ArgsAppend. This handles
	// backward compatibility: if a city.toml still has schema-managed flags in
	// args (e.g., --dangerously-skip-permissions), they get removed because
	// the option is covered by OptionsSchema. Inferred defaults preserve user
	// intent. Both slices share one inferred-defaults map, so a flag stripped
	// from ArgsAppend lands in EffectiveDefaults once and never reappears in
	// Args when mergeAgentOverrides re-folds ArgsAppend.
	if len(rp.OptionsSchema) > 0 && (rp.Args != nil || rp.ArgsAppend != nil) {
		allFlags := CollectAllSchemaFlags(rp.OptionsSchema)
		inferredDefaults := make(map[string]string)
		// Seed with existing OptionDefaults; same-layer Args override them
		// when stripArgsSlice infers a schema-managed choice.
		for k, v := range spec.OptionDefaults {
			inferredDefaults[k] = v
		}
		if rp.Args != nil {
			rp.Args = stripArgsSlice(rp.Args, allFlags, rp.OptionsSchema, inferredDefaults)
		}
		if rp.ArgsAppend != nil {
			rp.ArgsAppend = stripArgsSlice(rp.ArgsAppend, allFlags, rp.OptionsSchema, inferredDefaults)
		}
		// Compute EffectiveDefaults using inferred defaults (which include
		// both the spec's OptionDefaults and any values inferred from stripped Args).
		rp.EffectiveDefaults = ComputeEffectiveDefaults(rp.OptionsSchema, inferredDefaults, nil)
	} else {
		rp.EffectiveDefaults = ComputeEffectiveDefaults(rp.OptionsSchema, spec.OptionDefaults, nil)
	}
	if len(spec.ProcessNames) > 0 {
		rp.ProcessNames = make([]string, len(spec.ProcessNames))
		copy(rp.ProcessNames, spec.ProcessNames)
	}
	rp.NotReadyMarkers = cloneStrings(spec.NotReadyMarkers)
	if len(spec.Env) > 0 {
		rp.Env = make(map[string]string, len(spec.Env))
		for k, v := range spec.Env {
			rp.Env[k] = v
		}
	}
	rp.OptionFlags = maps.Clone(spec.optionFlags)
	rp.readFlags = maps.Clone(spec.readFlags)
	if len(spec.PermissionModes) > 0 {
		rp.PermissionModes = make(map[string]string, len(spec.PermissionModes))
		for k, v := range spec.PermissionModes {
			rp.PermissionModes[k] = v
		}
	}
	if len(spec.PrintArgs) > 0 {
		rp.PrintArgs = make([]string, len(spec.PrintArgs))
		copy(rp.PrintArgs, spec.PrintArgs)
	}
	if spec.ACPArgs != nil {
		rp.ACPArgs = make([]string, len(spec.ACPArgs))
		copy(rp.ACPArgs, spec.ACPArgs)
	}
	return rp
}

// completeResolvedProviderResumeCommand adds the args of the options in force
// that the written resume command lacks.
func completeResolvedProviderResumeCommand(rp *ResolvedProvider) error {
	d, err := rp.decideOptions(nil)
	if err != nil {
		return err
	}
	command, err := rp.composeResume(&d, false)
	if err != nil {
		return err
	}
	rp.writtenResumeCommand, rp.ResumeCommand = rp.ResumeCommand, command
	return nil
}

// AgentHasHooks reports whether an agent has provider hooks installed
// (either auto-installed or manually). The determination considers:
//
//  1. Explicit override: agent.HooksInstalled is set → use that value.
//  2. Claude-family always has hooks (via --settings override).
//  3. The builtin family's bundled overlay hook is staged for every launch
//     and primes the session on its own (workerbuiltin ManagedOverlayHooks:
//     opencode, mimocode) → hooks. The runtime stages the launch family's
//     per-provider overlay unconditionally; install_agent_hooks only adds
//     extra slots, so requiring it here would report "no hooks" for a
//     session that demonstrably has the plugin loaded.
//  4. Provider name appears in the resolved install_agent_hooks list.
//  5. Otherwise: no hooks.
//
// cityProviders is consulted via BuiltinFamily so a wrapped custom
// provider (e.g. [providers.claude-max] base = "builtin:claude") is
// recognized as claude-family and gets the same default behavior as
// literal "claude". Passing nil falls back to raw name comparison and
// is only correct when the caller is certain no wrapped alias is in
// play.
func AgentHasHooks(agent *Agent, ws *Workspace, providerName string, cityProviders map[string]ProviderSpec) bool {
	// 1. Explicit override wins.
	if agent.HooksInstalled != nil {
		return *agent.HooksInstalled
	}
	// 2. Claude-family always has hooks via --settings. Use BuiltinFamily
	//    so wrapped custom providers (e.g. claude-max with
	//    base = "builtin:claude") are correctly recognized.
	family := BuiltinFamily(providerName, cityProviders)
	if family == "claude" {
		return true
	}
	// 3. Builtins whose bundled overlay hook is always staged and
	//    self-priming are hook-enabled by default. BuiltinFamily is empty for
	//    an explicit standalone provider (base = ""), so a provider that only
	//    carries the builtin name does not inherit this.
	if workerbuiltin.ManagedOverlayHooks(family) {
		return true
	}
	// 4. Check install_agent_hooks (agent-level overrides workspace-level).
	installHooks := ResolveInstallHooks(agent, ws)
	for _, h := range installHooks {
		if h == providerName {
			return true
		}
	}
	return false
}

// mergeAgentOverrides applies non-zero agent-level fields on top of the
// resolved provider. Env merges additively (agent keys add to / override
// base keys). All other fields replace when set. Agent args are the leaf
// layer: normalizeAgentArgs keeps the options their schema-managed flags
// select, which override the agent's own option_defaults for those keys.
func mergeAgentOverrides(rp *ResolvedProvider, agent *Agent) {
	agentDefaults := cloneStringMap(agent.OptionDefaults)
	var readFlags map[string][]string
	if len(agent.Args) > 0 {
		args, permissionFlags, read := recordAgentFlags(rp, agent)
		readFlags = read
		rp.Args, agentDefaults = normalizeAgentArgs(rp.OptionsSchema, args, agentDefaults)
		rp.Args = append(rp.Args, permissionFlags...)
		// Agent args replace the provider's Args, which already carry the
		// provider's args_append; re-fold it so the replace does not drop it.
		// rp.ArgsAppend holds only non-schema entries, so no flag duplicates
		// what EffectiveDefaults already emits.
		rp.Args = append(rp.Args, rp.ArgsAppend...)
	}
	if agent.PromptMode != "" {
		rp.PromptMode = agent.PromptMode
	}
	if agent.PromptFlag != "" {
		rp.PromptFlag = agent.PromptFlag
	}
	if agent.Lifecycle != "" {
		rp.Lifecycle = agent.Lifecycle
	}
	if agent.ReadyDelayMs != nil {
		rp.ReadyDelayMs = *agent.ReadyDelayMs
	}
	if agent.ReadyPromptPrefix != "" {
		rp.ReadyPromptPrefix = agent.ReadyPromptPrefix
	}
	if len(agent.ProcessNames) > 0 {
		rp.ProcessNames = make([]string, len(agent.ProcessNames))
		copy(rp.ProcessNames, agent.ProcessNames)
	}
	if agent.EmitsPermissionWarning != nil {
		rp.EmitsPermissionWarning = *agent.EmitsPermissionWarning
	}
	if agent.ResumeCommand != "" {
		rp.ResumeCommand = agent.ResumeCommand
		rp.Provenance.setFieldLayer(resumeCommandField, agentLayer(agent))
	}
	// Env merges additively.
	if len(agent.Env) > 0 {
		if rp.Env == nil {
			rp.Env = make(map[string]string, len(agent.Env))
		}
		for k, v := range agent.Env {
			rp.Env[k] = v
		}
	}

	// OptionDefaults: agent overrides merge on top of effective defaults.
	rp.readFlags = mergeReadFlags(rp.readFlags, readFlags, agentDefaults)
	if len(agentDefaults) > 0 {
		if rp.EffectiveDefaults == nil {
			rp.EffectiveDefaults = make(map[string]string)
		}
		for k, v := range agentDefaults {
			rp.EffectiveDefaults[k] = v
			rp.Provenance.setMapKeyLayer(optionDefaultsField, k, agentLayer(agent))
		}
	}
}

// recordAgentFlags is permissionProfile.recordFlags for an agent's args, which go
// over the resolved provider. It returns the args to normalize and, apart from
// them, the permission flags normalization must not read. read are those it
// reads as option values (permissionProfile.schemaReads).
func recordAgentFlags(rp *ResolvedProvider, agent *Agent) (args, permissionFlags []string, read map[string][]string) {
	profile := permissionProfileFor(rp.BuiltinAncestor)
	args = agent.Args
	if profile == nil || len(rp.OptionsSchema) == 0 {
		return args, nil, nil
	}
	_, command, _ := lastCommand(rp.Command)
	var kept []permissionArg
	if line := profile.readLine(rp.Command, args...); line.kind == fixedLine {
		kept = line.flags
	}
	flags, _ := profile.split(command, args)
	read, ok := profile.schemaReads(rp.OptionsSchema, agent.OptionDefaults, flags, args)
	if !ok {
		var declared []permissionArg
		declared, args = profile.take(command, args, declaredFlag(rp.OptionsSchema))
		kept, permissionFlags = append(kept, flags...), shellquote.Split(flagText(declared))
	}
	for option, written := range profile.byOption(rp.OptionsSchema, kept) {
		if rp.OptionFlags == nil {
			rp.OptionFlags = make(map[string][]string)
		}
		rp.OptionFlags[option] = written
		rp.Provenance.setMapKeyLayer(optionFlagsField, option, agentLayer(agent))
	}
	return args, permissionFlags, read
}

// normalizeAgentArgs returns a copy of an agent's args with the
// schema-managed flags stripped, plus defaults (the agent's own
// option_defaults) with the options those flags select merged over them.
// Unlike a provider layer, the args are kept as written, and defaults
// returned unchanged, when any schema flag in them belongs to no option they
// select, such as one group of a grouped choice: stripping it would silently
// drop the flag and leave its option at the default, which can grant more
// than the args asked for.
func normalizeAgentArgs(schema []ProviderOption, args []string, defaults map[string]string) ([]string, map[string]string) {
	kept := cloneStrings(args)
	if len(schema) == 0 {
		return kept, defaults
	}
	selected := make(map[string]string)
	stripped := stripArgsSlice(kept, CollectAllSchemaFlags(schema), schema, selected)
	if !schemaFlagsBelongToSelected(schema, kept, selected) {
		return kept, defaults
	}
	if defaults == nil {
		defaults = make(map[string]string, len(selected))
	}
	for key, value := range selected {
		defaults[key] = value
	}
	return stripped, defaults
}

// schemaFlagsBelongToSelected reports whether every schema flag group that
// appears in args belongs to a choice of an option whose key is in selected.
func schemaFlagsBelongToSelected(schema []ProviderOption, args []string, selected map[string]string) bool {
	var selectedSchema []ProviderOption
	for _, opt := range schema {
		if _, ok := selected[opt.Key]; ok {
			selectedSchema = append(selectedSchema, opt)
		}
	}
	owned := make(map[string]bool)
	for _, group := range CollectAllSchemaFlags(selectedSchema) {
		owned[strings.Join(group, "\x00")] = true
	}
	for _, group := range CollectAllSchemaFlags(schema) {
		if _, found := findTokenSequenceInArgs(args, group, nil); found && !owned[strings.Join(group, "\x00")] {
			return false
		}
	}
	return true
}

// resolvedChainToSpec folds a chain-resolved ResolvedProvider back into
// a ProviderSpec. Used by lookupProvider so downstream callers (agent
// merge, specToResolved) see the inherited fields from the chain walk.
// Preserves the original leaf spec's fields that ResolvedProvider
// doesn't carry (DisplayName, PathCheck).
func resolvedChainToSpec(r ResolvedProvider, leaf ProviderSpec) ProviderSpec {
	out := leaf
	out.Command = r.Command
	if r.Args != nil {
		out.Args = append([]string(nil), r.Args...)
	}
	// The leaf's raw ArgsAppend would drop what ancestors contributed and
	// still carry schema-managed flags; the resolved chain has both right.
	out.ArgsAppend = append([]string(nil), r.ArgsAppend...)
	out.optionFlags = maps.Clone(r.OptionFlags)
	out.readFlags = maps.Clone(r.readFlags)
	if r.PromptMode != "" {
		out.PromptMode = r.PromptMode
	}
	if r.PromptFlag != "" {
		out.PromptFlag = r.PromptFlag
	}
	if r.ReadyDelayMs != 0 {
		out.ReadyDelayMs = r.ReadyDelayMs
	}
	if r.ReadyPromptPrefix != "" {
		out.ReadyPromptPrefix = r.ReadyPromptPrefix
	}
	if r.ProcessNames != nil {
		out.ProcessNames = append([]string(nil), r.ProcessNames...)
	}
	if r.NotReadyMarkers != nil {
		out.NotReadyMarkers = append([]string(nil), r.NotReadyMarkers...)
	}
	// Tri-state *bool: preserve from leaf if set; else fold from the
	// resolved value only when some chain layer explicitly contributed it.
	if leaf.EmitsPermissionWarning == nil && providerBoolFieldSet(r, "emits_permission_warning") {
		v := r.EmitsPermissionWarning
		out.EmitsPermissionWarning = &v
	}
	if leaf.AcceptStartupDialogs == nil && providerBoolFieldSet(r, "accept_startup_dialogs") {
		out.AcceptStartupDialogs = cloneBoolPtr(r.AcceptStartupDialogs)
	}
	if leaf.SupportsACP == nil && providerBoolFieldSet(r, "supports_acp") {
		v := r.SupportsACP
		out.SupportsACP = &v
	}
	if leaf.SupportsHooks == nil && providerBoolFieldSet(r, "supports_hooks") {
		v := r.SupportsHooks
		out.SupportsHooks = &v
	}
	if r.InstructionsFile != "" {
		out.InstructionsFile = r.InstructionsFile
	}
	if r.ResumeFlag != "" {
		out.ResumeFlag = r.ResumeFlag
	}
	if r.ResumeStyle != "" {
		out.ResumeStyle = r.ResumeStyle
	}
	if r.ResumeCommand != "" {
		out.ResumeCommand = r.ResumeCommand
	}
	if r.SessionIDFlag != "" {
		out.SessionIDFlag = r.SessionIDFlag
	}
	if r.ForkFlag != "" {
		out.ForkFlag = r.ForkFlag
	}
	if r.TitleModel != "" {
		out.TitleModel = r.TitleModel
	}
	if r.ACPCommand != "" {
		out.ACPCommand = r.ACPCommand
	}
	if r.ACPArgs != nil {
		out.ACPArgs = make([]string, len(r.ACPArgs))
		copy(out.ACPArgs, r.ACPArgs)
	}
	if r.PrintArgs != nil {
		out.PrintArgs = append([]string(nil), r.PrintArgs...)
	}
	if r.Env != nil {
		out.Env = make(map[string]string, len(r.Env))
		for k, v := range r.Env {
			out.Env[k] = v
		}
	}
	// upstream_env is the harness's serving-env contract, and it is merged
	// through the chain by MergeProviderOverBuiltin. Folding the resolved
	// chain back onto the leaf has to carry it, or a provider written as
	// `base = "builtin:claude"` loses the binding its base declares: the
	// upstream axis then hard-errors with "declares no upstream_env.api_key
	// binding" for a harness that does declare one. Per field, leaf wins.
	if out.UpstreamEnv.BaseURL == "" {
		out.UpstreamEnv.BaseURL = r.UpstreamEnv.BaseURL
	}
	if out.UpstreamEnv.APIKey == "" {
		out.UpstreamEnv.APIKey = r.UpstreamEnv.APIKey
	}
	if out.UpstreamEnv.AuthToken == "" {
		out.UpstreamEnv.AuthToken = r.UpstreamEnv.AuthToken
	}
	if r.PermissionModes != nil {
		out.PermissionModes = make(map[string]string, len(r.PermissionModes))
		for k, v := range r.PermissionModes {
			out.PermissionModes[k] = v
		}
	}
	if r.OptionsSchema != nil {
		out.OptionsSchema = deepCopyProviderOptions(r.OptionsSchema)
	}
	// The chain walk already merged every layer's binding, the leaf's included.
	out.ProgramStatus = r.ProgramStatus.clone()
	// EffectiveDefaults on ResolvedProvider is the normalized merged defaults;
	// replace OptionDefaults on the folded spec so same-layer schema-managed
	// args cannot be shadowed again by the original stale leaf map.
	if r.EffectiveDefaults != nil {
		out.OptionDefaults = cloneStringMap(r.EffectiveDefaults)
	}
	return out
}

func providerBoolFieldSet(r ResolvedProvider, field string) bool {
	if r.Provenance.FieldLayer == nil {
		return false
	}
	_, ok := r.Provenance.FieldLayer[field]
	return ok
}
