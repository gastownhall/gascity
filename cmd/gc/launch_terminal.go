package main

import (
	"fmt"
	"os"

	"github.com/gastownhall/gascity/internal/config"
)

// sessionLaunchRuntime is the session runtime a city launches agents on —
// the selection name its session provider is built from, GC_SESSION over
// the [session] provider — resolved against the city's runtimes for launch
// validation.
type sessionLaunchRuntime struct {
	// city resolves pack-declared runtimes; nil has only the builtins.
	city     *config.City
	cityName string
	cityPath string
	// name is the selection name untrimmed, as the runtime registry
	// resolves it when it builds the provider (registry.New).
	name string
	// fromEnv reports that GC_SESSION chose name over the [session]
	// provider.
	fromEnv bool
}

// cityLaunchRuntime is the session runtime cfg's agents launch on.
func cityLaunchRuntime(cfg *config.City, cityName, cityPath string) sessionLaunchRuntime {
	configured := ""
	if cfg != nil {
		configured = cfg.Session.Provider
	}
	return newSessionLaunchRuntime(cfg, cityName, cityPath, configured)
}

// newSessionLaunchRuntime is the session runtime a city whose [session]
// provider is configured launches agents on: GC_SESSION in the process
// environment overrides configured, as it does for every session provider
// gc builds (sessionProviderContextForCity, effectiveProviderName).
func newSessionLaunchRuntime(cfg *config.City, cityName, cityPath, configured string) sessionLaunchRuntime {
	name, fromEnv := sessionRuntimeSelection(configured, os.LookupEnv)
	return sessionLaunchRuntime{city: cfg, cityName: cityName, cityPath: cityPath, name: name, fromEnv: fromEnv}
}

// validateLaunchTerminal refuses launching resolved over transport on rt
// when the launch needs an interactive terminal and rt declares it starts
// sessions with none (runtime.HostCapabilities.NoTerminal). Such a session
// would sit idle forever with no error (gastownhall/gascity#6073). The
// returned error matches config.ErrLaunchNeedsTerminal; callers prefix the
// agent.
func (rt sessionLaunchRuntime) validateLaunchTerminal(resolved *config.ResolvedProvider, transport string) error {
	if !resolved.LaunchNeedsTerminal(transport) {
		return nil
	}
	if !rt.noTerminal() {
		return nil
	}
	return &launchNeedsTerminalError{provider: resolved.Name, runtime: rt.name, fromEnv: rt.fromEnv}
}

// noTerminal reports whether rt declares that its sessions start with no
// terminal. It resolves the untrimmed name, as the registry does when it
// builds the provider, so it describes the runtime that would actually
// run. A city whose pack runtimes fail to register claims nothing: its
// config load already fails on that (validatePackRuntimeRegistrations).
func (rt sessionLaunchRuntime) noTerminal() bool {
	reg, err := runtimeRegistryForCity(rt.city)
	if err != nil {
		return false
	}
	return reg.HostCapabilities(rt.name, rt.cityName, rt.cityPath).NoTerminal
}

// launchNeedsTerminalError refuses launching provider, whose launch is an
// interactive terminal UI, on runtime, a session runtime that starts
// sessions with no terminal. It matches config.ErrLaunchNeedsTerminal.
type launchNeedsTerminalError struct {
	provider string
	runtime  string
	// fromEnv reports that GC_SESSION selected runtime over the [session]
	// provider, so the remedy names it.
	fromEnv bool
}

// Error names the provider, the runtime and the ways off it: a runtime with
// terminals (through the setting that selected this one), ACP, or a
// headless declaration on the provider.
func (e *launchNeedsTerminalError) Error() string {
	return fmt.Sprintf("provider %q launches an interactive terminal UI, but session runtime %q starts sessions with no terminal or input; "+
		"run this agent on a runtime with terminals (%s), use a provider that supports ACP with session = \"acp\", "+
		"or, if this provider's command is headless, set requires_terminal = false on it",
		e.provider, e.runtime, e.runtimeRemedy())
}

// runtimeRemedy names the setting that selected e.runtime and how to leave
// it for a runtime with terminals.
func (e *launchNeedsTerminalError) runtimeRemedy() string {
	if e.fromEnv {
		return fmt.Sprintf("GC_SESSION=%q selects it over [session] provider: unset GC_SESSION, or set GC_SESSION=tmux", e.runtime)
	}
	return fmt.Sprintf("for the default tmux runtime, remove [session] provider = %q", e.runtime)
}

// Is matches config.ErrLaunchNeedsTerminal.
func (e *launchNeedsTerminalError) Is(target error) bool {
	return target == config.ErrLaunchNeedsTerminal
}
