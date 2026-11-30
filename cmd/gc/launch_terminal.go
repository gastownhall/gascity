package main

import (
	"strings"

	"github.com/gastownhall/gascity/internal/config"
)

// validateLaunchTerminal refuses launching resolved over transport on the
// session runtime selected by runtimeName when the launch needs an
// interactive terminal and the runtime declares it starts sessions with none
// (runtime.HostCapabilities.NoTerminal). Such a session would sit idle
// forever with no error (gastownhall/gascity#6073). The returned error
// matches config.ErrLaunchNeedsTerminal; callers prefix the agent.
func validateLaunchTerminal(cfg *config.City, cityName, cityPath, runtimeName string, resolved *config.ResolvedProvider, transport string) error {
	if !resolved.LaunchNeedsTerminal(transport) {
		return nil
	}
	if !launchRuntimeNoTerminal(cfg, cityName, cityPath, runtimeName) {
		return nil
	}
	return config.LaunchNeedsTerminalError(resolved, runtimeName)
}

// launchRuntimeNoTerminal reports whether the session runtime selected by
// runtimeName, resolved against cfg's runtimes (the builtins plus its
// pack-declared runtimes; a nil cfg has only the builtins), declares that its
// sessions start with no terminal. A city whose pack runtimes fail to
// register claims nothing: its config load already fails on that
// (validatePackRuntimeRegistrations).
func launchRuntimeNoTerminal(cfg *config.City, cityName, cityPath, runtimeName string) bool {
	reg, err := runtimeRegistryForCity(cfg)
	if err != nil {
		return false
	}
	return reg.HostCapabilities(strings.TrimSpace(runtimeName), cityName, cityPath).NoTerminal
}
