package main

import (
	"github.com/gastownhall/gascity/internal/config"
)

// launchRuntimeNoTerminal reports whether the session runtime named
// runtimeName declares, at its registry registration, that it starts
// sessions with no controlling terminal and no input channel
// (runtime.HostCapabilities.NoTerminal). The lookup resolves the name the
// same way provider construction resolves it — cfg's pack-declared runtimes
// plus the builtins (runtimeRegistryForCity), with a nil cfg seeing only
// the builtins — so a name a runtime does not register falls through to the
// tmux fallback and claims nothing. A registry error claims nothing too:
// such a city's config load already fails on it
// (validatePackRuntimeRegistrations).
func launchRuntimeNoTerminal(cfg *config.City, cityName, cityPath, runtimeName string) bool {
	reg, err := runtimeRegistryForCity(cfg)
	if err != nil {
		return false
	}
	return reg.HostCapabilities(runtimeName, cityName, cityPath).NoTerminal
}

// refuseLaunchOnTerminallessRuntime returns the refusal error for creating
// a session of the given transport on runtimeName when the provider's
// default launch needs an interactive terminal and the runtime provides
// none. It returns nil whenever the pairing is allowed — an ACP transport,
// a provider whose launch does not need a terminal, or a runtime that does
// not declare itself terminal-less. Callers prefix the error with the
// agent's identity and run it before any bead mutation or process start.
func refuseLaunchOnTerminallessRuntime(city *config.City, cityName, cityPath, runtimeName string, resolved *config.ResolvedProvider, transport string) error {
	if !resolved.LaunchNeedsTerminal(transport) {
		return nil
	}
	if !launchRuntimeNoTerminal(city, cityName, cityPath, runtimeName) {
		return nil
	}
	return config.LaunchNeedsTerminalError(resolved, runtimeName)
}
