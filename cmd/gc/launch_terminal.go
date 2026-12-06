package main

import (
	"strings"

	"github.com/gastownhall/gascity/internal/config"
)

// sessionLaunchRuntime is the session runtime a city launches agents on —
// its [session] provider selection name — resolved against the city's
// runtimes for launch validation.
type sessionLaunchRuntime struct {
	// city resolves pack-declared runtimes; nil has only the builtins.
	city     *config.City
	cityName string
	cityPath string
	name     string
}

// cityLaunchRuntime is cfg's base session runtime ([session] provider).
func cityLaunchRuntime(cfg *config.City, cityName, cityPath string) sessionLaunchRuntime {
	rt := sessionLaunchRuntime{city: cfg, cityName: cityName, cityPath: cityPath}
	if cfg != nil {
		rt.name = cfg.Session.Provider
	}
	return rt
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
	return config.LaunchNeedsTerminalError(resolved, rt.name)
}

// noTerminal reports whether rt declares that its sessions start with no
// terminal. A city whose pack runtimes fail to register claims nothing: its
// config load already fails on that (validatePackRuntimeRegistrations).
func (rt sessionLaunchRuntime) noTerminal() bool {
	reg, err := runtimeRegistryForCity(rt.city)
	if err != nil {
		return false
	}
	return reg.HostCapabilities(strings.TrimSpace(rt.name), rt.cityName, rt.cityPath).NoTerminal
}
