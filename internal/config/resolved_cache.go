package config

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// BuildResolvedProviderCache walks every custom provider's base chain,
// materializes a fully-merged ResolvedProvider per entry, and stores
// the result on cfg.ResolvedProviders. It replaces any previously-built
// cache atomically: on any chain-resolution error, cfg.ResolvedProviders
// is left untouched and the error is returned.
//
// The cache is built after compose + patch have populated cfg.Providers.
// Callers should invoke this once per config load (see LoadWithIncludes).
//
// Design invariants:
//   - Lookups must return deep-copied values so callers cannot poison
//     the shared cache by mutating returned slices/maps.
//   - Built-ins are NOT materialized into the cache (they are the chain
//     terminus). Lookups for built-in-only names still work via
//     BuiltinProviders() / ResolveProvider.
//   - Chain walk errors (cycles, unknown base, wrapper-resume missing)
//     are surfaced during cache build so they fail at config load, not
//     at session spawn.
func BuildResolvedProviderCache(cfg *City) error {
	if cfg == nil {
		return nil
	}
	if len(cfg.Providers) == 0 {
		cfg.ResolvedProviders = nil
		return ValidateAgentPermissions(cfg)
	}

	// Build into a local map; assign atomically at the end.
	next := make(map[string]ResolvedProvider, len(cfg.Providers))
	var errs []error
	for name, spec := range cfg.Providers {
		resolved, err := ResolveProviderChain(name, spec, cfg.Providers)
		if err != nil {
			errs = append(errs, fmt.Errorf("resolving provider %q: %w", name, err))
			continue
		}
		next[name] = resolved
	}
	if len(errs) > 0 {
		// Do not overwrite the existing cache on error.
		return errors.Join(errs...)
	}
	if err := ValidateCustomProviderOptions(cfg.Providers); err != nil {
		return err
	}
	if err := ValidateAgentPermissions(cfg); err != nil {
		return err
	}
	cfg.ResolvedProviders = next
	return nil
}

// ValidateAgentPermissions refuses agents whose permission settings have no
// effect, contradict each other or those of their provider, or are left out of a
// command line that runs as written. Agents without settings and command lines of
// their own add none to what ValidateCustomProviderOptions checked.
func ValidateAgentPermissions(cfg *City) error {
	holds := make(map[string]bool) // settings found to be in order: a city repeats its agents per rig
	var errs []error
	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		if cfg.Workspace.StartCommand == "" && agent.StartCommand == "" && len(agent.OptionDefaults) == 0 && len(agent.Args) == 0 && agent.ResumeCommand == "" {
			continue
		}
		settings := fmt.Sprintf("%q", []any{agent.Provider, agent.InheritedProvider, agent.StartCommand, agent.OptionDefaults, agent.Args, agent.ResumeCommand})
		if holds[settings] {
			continue
		}
		// A provider the city does not have is not this check's to report.
		if err := checkAgentPermissions(cfg, agent); err != nil && !errors.Is(err, ErrProviderNotFound) {
			errs = append(errs, fmt.Errorf("agent %q: %w", agent.QualifiedName(), err))
			continue
		}
		holds[settings] = true
	}
	return errors.Join(errs...)
}

// checkAgentPermissions is ValidateAgentPermissions for one agent. ResolveProvider
// does it, except where it takes a start_command before it looks at any provider.
// What the agent would launch without that line then says which restrictions the
// line has to carry.
func checkAgentPermissions(cfg *City, agent *Agent) error {
	anyBinary := func(name string) (string, error) { return name, nil }
	ws, layer, line := cfg.Workspace, agentLayer(agent), agent.StartCommand
	if line == "" && agent.Provider == "" && ws.Provider == "" {
		layer, line = workspaceLayer, ws.StartCommand
	}
	if line == "" {
		_, err := ResolveProvider(agent, &ws, cfg.Providers, anyBinary)
		return err
	}

	family := programFamily(line)
	byDefault := slices.Contains([]string{"", cfg.AgentDefaults.Provider, agent.InheritedProvider}, agent.Provider)
	composed, providers := besideStartCommand(agent, ws.Provider, cfg.Providers, family, byDefault)
	lines := []string{line}
	if agent.ResumeCommand != "" {
		lines = append(lines, agent.ResumeCommand)
	}
	rp, err := resolveProvider(&composed, nil, providers, anyBinary, lines)
	if errors.Is(err, ErrProviderNotFound) {
		return new(ResolvedProvider).checkAgentOptions(agent.OptionDefaults, lines)
	}
	if err != nil {
		return err
	}
	// An agent that has its provider by default may run any other program, which
	// owes nothing to what restricts the provider's.
	alone := byDefault && family != rp.BuiltinAncestor
	if err := rp.checkOwnCommand("start_command", layer, line, alone); err != nil || agent.StartCommand == "" {
		return err
	}
	if !alone {
		rp.followStartCommand(line, layer)
		start := rp.readWritten(writtenLine{field: "start_command", layer: layer, text: line})
		resume := rp.readWritten(writtenLine{field: resumeCommandField, layer: layer, text: agent.ResumeCommand})
		if err := rp.checkLines(new(optionDecision), []writtenLine{start, start, resume}); err != nil {
			return err
		}
	}
	return rp.checkOwnCommand(resumeCommandField, layer, agent.ResumeCommand, alone)
}

// besideStartCommand returns what says what agent's settings mean beside a
// start_command that runs the program of family: the agent without its own command
// lines, and the catalog to resolve it in. byDefault says that nobody chose the
// agent's provider for it.
func besideStartCommand(agent *Agent, wsProvider string, providers map[string]ProviderSpec, family string, byDefault bool) (Agent, map[string]ProviderSpec) {
	composed := *agent
	composed.StartCommand, composed.ResumeCommand = "", ""
	composed.Provider = cmp.Or(agent.Provider, wsProvider)
	if _, ok := providers[composed.Provider]; !ok || byDefault && family != "" && family != BuiltinFamily(composed.Provider, providers) {
		// The program says what the agent's settings mean.
		base := BasePrefixBuiltin + family
		composed.Provider, providers = family, map[string]ProviderSpec{family: {Base: &base}}
	}
	return composed, providers
}

// startRestriction is WrittenRestriction for an agent that runs line, a
// start_command, with no provider composed for it.
// Where it cannot be composed there is no provider, or the load check refuses the
// agent. An agent that has its provider from agent_defaults counts as naming it.
func startRestriction(agent *Agent, ws *Workspace, providers map[string]ProviderSpec, line string) string {
	wsProvider := ""
	if ws != nil {
		wsProvider = ws.Provider
	}
	family := programFamily(line)
	byDefault := agent.Provider == "" || agent.Provider == agent.InheritedProvider
	composed, catalog := besideStartCommand(agent, wsProvider, providers, family, byDefault)
	anyBinary := func(name string) (string, error) { return name, nil }
	rp, err := resolveProvider(&composed, nil, catalog, anyBinary, []string{line})
	if err != nil {
		return ""
	}
	return rp.restrictionBeside(agent, byDefault && family != rp.BuiltinAncestor)
}

// ValidateCustomProviderOptions validates provider options after applying the
// same structural inheritance rules the runtime uses for custom providers.
// This catches invalid schema defaults and option_defaults before they can
// silently degrade into missing launch flags, and permission settings that
// contradict each other before one of them can silently win.
func ValidateCustomProviderOptions(providers map[string]ProviderSpec) error {
	if len(providers) == 0 {
		return nil
	}

	names := make([]string, 0, len(providers))
	for name := range providers {
		names = append(names, name)
	}
	sort.Strings(names)

	var errs []error
	for _, name := range names {
		resolved, err := resolveCustomProviderForValidation(name, providers[name], providers)
		if err != nil {
			errs = append(errs, fmt.Errorf("resolving provider %q: %w", name, err))
			continue
		}
		if err := validateResolvedProviderOptions(name, resolved); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

func resolveCustomProviderForValidation(name string, spec ProviderSpec, providers map[string]ProviderSpec) (ResolvedProvider, error) {
	if spec.Base != nil {
		if strings.TrimSpace(*spec.Base) == "" {
			return *specToResolved(name, &spec), nil
		}
		return ResolveProviderChain(name, spec, providers)
	}

	merged, layers, ok := legacyProviderLayers(name, spec)
	if !ok {
		return *specToResolved(name, &spec), nil
	}
	resolved := specToResolved(name, &merged)
	resolved.BuiltinAncestor = layers.family
	resolved.Provenance = layers.provenance
	return *resolved, resolved.CheckPermissions(nil)
}

func validateResolvedProviderOptions(name string, resolved ResolvedProvider) error {
	if err := ValidateOptionsSchema(resolved.OptionsSchema); err != nil {
		return fmt.Errorf("provider %q options_schema: %w", name, err)
	}
	if err := ValidateOptionDefaults(resolved.OptionsSchema, resolved.EffectiveDefaults); err != nil {
		return fmt.Errorf("provider %q option_defaults: %w", name, err)
	}
	return nil
}

// ResolvedProviderCached returns a deep-copied ResolvedProvider from
// the eager cache. If no cache entry exists for name, ok is false.
// Callers receive an independent copy — mutating returned slices/maps
// does not affect the cache or subsequent lookups.
//
// This is the runtime-facing read path. Pre-compose / quick-parse
// paths that operate on raw ProviderSpec before cache build must NOT
// call this; they should use RawProviderSpec reads.
func ResolvedProviderCached(cfg *City, name string) (ResolvedProvider, bool) {
	if cfg == nil || cfg.ResolvedProviders == nil {
		return ResolvedProvider{}, false
	}
	resolved, ok := cfg.ResolvedProviders[name]
	if !ok {
		return ResolvedProvider{}, false
	}
	return deepCopyResolvedProvider(resolved), true
}

// deepCopyResolvedProvider clones all slice and map fields so the
// caller's copy is independent of the cache entry.
func deepCopyResolvedProvider(r ResolvedProvider) ResolvedProvider {
	dup := r
	dup.SkillVendors = cloneStrings(r.SkillVendors)
	if r.Args != nil {
		dup.Args = append([]string(nil), r.Args...)
	}
	if r.ProcessNames != nil {
		dup.ProcessNames = append([]string(nil), r.ProcessNames...)
	}
	if r.NotReadyMarkers != nil {
		dup.NotReadyMarkers = append([]string(nil), r.NotReadyMarkers...)
	}
	if r.PrintArgs != nil {
		dup.PrintArgs = append([]string(nil), r.PrintArgs...)
	}
	if r.Chain != nil {
		dup.Chain = append([]HopIdentity(nil), r.Chain...)
	}
	if r.ACPOmittedArgs != nil {
		dup.ACPOmittedArgs = append([]string(nil), r.ACPOmittedArgs...)
	}
	dup.Provenance = r.Provenance.clone()
	dup.ProgramStatus = r.ProgramStatus.clone()
	if r.Env != nil {
		dup.Env = make(map[string]string, len(r.Env))
		for k, v := range r.Env {
			dup.Env[k] = v
		}
	}
	if r.PermissionModes != nil {
		dup.PermissionModes = make(map[string]string, len(r.PermissionModes))
		for k, v := range r.PermissionModes {
			dup.PermissionModes[k] = v
		}
	}
	if r.EffectiveDefaults != nil {
		dup.EffectiveDefaults = make(map[string]string, len(r.EffectiveDefaults))
		for k, v := range r.EffectiveDefaults {
			dup.EffectiveDefaults[k] = v
		}
	}
	if r.OptionFlags != nil {
		dup.OptionFlags = make(map[string][]string, len(r.OptionFlags))
		for k, v := range r.OptionFlags {
			dup.OptionFlags[k] = cloneStrings(v)
		}
	}
	dup.DefaultsNotApplied = nil
	for _, def := range r.DefaultsNotApplied {
		def.Instead = cloneStrings(def.Instead)
		dup.DefaultsNotApplied = append(dup.DefaultsNotApplied, def)
	}
	if r.OptionsSchema != nil {
		dup.OptionsSchema = make([]ProviderOption, len(r.OptionsSchema))
		for i, opt := range r.OptionsSchema {
			nopt := opt
			if opt.Choices != nil {
				nopt.Choices = make([]OptionChoice, len(opt.Choices))
				for j, c := range opt.Choices {
					nc := c
					if c.FlagArgs != nil {
						nc.FlagArgs = append([]string(nil), c.FlagArgs...)
					}
					if c.FlagAliases != nil {
						nc.FlagAliases = cloneStringSlices(c.FlagAliases)
					}
					nopt.Choices[j] = nc
				}
			}
			dup.OptionsSchema[i] = nopt
		}
	}
	return dup
}

// ErrProviderCacheNotBuilt is returned by strict cache-only lookups when
// the cache has not been materialized.
var ErrProviderCacheNotBuilt = errors.New("provider cache not built")
