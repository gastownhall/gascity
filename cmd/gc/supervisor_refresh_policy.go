package main

import (
	"fmt"
	"io"
)

// supervisorRefreshPolicy says whether a city verb that installs or starts
// the shared supervisor may restart it to pick up a regenerated service
// file. The zero value allows the restart, as on a single-city host.
type supervisorRefreshPolicy struct {
	// Command is the verb asking, for operator-facing messages.
	Command string
	// OtherCities labels the other registered cities the shared
	// supervisor serves.
	OtherCities []string
	// TenantsErr is the registry read error when the other cities are
	// unknown.
	TenantsErr error
	// FlagAvailable reports whether the verb carries
	// --allow-supervisor-restart, so the notice offers it only there.
	FlagAvailable bool
	// AllowRestart is set by --allow-supervisor-restart.
	AllowRestart bool
}

// newSupervisorRefreshPolicy builds the policy for command registering
// cityPath: the other registered cities, whether command carries
// --allow-supervisor-restart (flagAvailable), and whether it was passed.
// The flag only counts when the command carries it.
func newSupervisorRefreshPolicy(cityPath, command string, flagAvailable, allowRestart bool) supervisorRefreshPolicy {
	cities, _, err := driftRestartTenants(cityPath)
	return supervisorRefreshPolicy{
		Command:       command,
		OtherCities:   cities,
		TenantsErr:    err,
		FlagAvailable: flagAvailable,
		AllowRestart:  flagAvailable && allowRestart,
	}
}

// blocksRestart reports whether restarting the shared supervisor would
// cycle other cities (or might, when the registry is unreadable) without
// the operator's consent.
func (p supervisorRefreshPolicy) blocksRestart() bool {
	return (len(p.OtherCities) > 0 || p.TenantsErr != nil) && !p.AllowRestart
}

// printSupervisorRefreshDeferred tells the operator that the installed
// service file (kind: "unit" or "plist") at path is out of date and was
// left alone because refreshing it would restart the shared supervisor.
func printSupervisorRefreshDeferred(w io.Writer, p supervisorRefreshPolicy, kind, path string) {
	command := p.Command
	if command == "" {
		command = "gc"
	}
	if p.TenantsErr != nil {
		fmt.Fprintf(w, "%s: the supervisor service %s %s is out of date; not refreshing it, because that restarts the shared supervisor and the cities it serves are unknown (%v).\n", command, kind, path, p.TenantsErr) //nolint:errcheck // best-effort stderr
	} else {
		fmt.Fprintf(w, "%s: the supervisor service %s %s is out of date; not refreshing it, because that restarts the shared supervisor, which also serves %s:\n", command, kind, path, pluralCities(len(p.OtherCities))) //nolint:errcheck // best-effort stderr
		for _, city := range p.OtherCities {
			fmt.Fprintf(w, "  - %s\n", city) //nolint:errcheck // best-effort stderr
		}
	}
	if p.FlagAvailable {
		fmt.Fprintln(w, "Run 'gc supervisor install' when those cities can be cycled, or rerun with --allow-supervisor-restart.") //nolint:errcheck // best-effort stderr
		return
	}
	fmt.Fprintln(w, "Run 'gc supervisor install' when those cities can be cycled.") //nolint:errcheck // best-effort stderr
}
