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
	// OtherKillSwitches labels the other cities whose
	// [daemon].auto_restart_on_drift = false kill switch forbids a restart.
	OtherKillSwitches []string
	// OtherUnreadable labels, with the error, the other cities whose
	// city.toml cannot be read, so whether their kill switch forbids a
	// restart is unknown.
	OtherUnreadable []string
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
// cityPath: the other registered cities and their kill switches, whether
// command carries --allow-supervisor-restart (flagAvailable), and whether
// it was passed. The flag only counts when the command carries it.
func newSupervisorRefreshPolicy(cityPath, command string, flagAvailable, allowRestart bool) supervisorRefreshPolicy {
	tenants, err := driftRestartTenants(cityPath)
	return supervisorRefreshPolicy{
		Command:           command,
		OtherCities:       tenants.Cities,
		OtherKillSwitches: tenants.KillSwitches,
		OtherUnreadable:   tenants.Unreadable,
		TenantsErr:        err,
		FlagAvailable:     flagAvailable,
		AllowRestart:      flagAvailable && allowRestart,
	}
}

// refusal returns why restarting the shared supervisor to refresh its
// service is refused, in the drift restart's precedence: another city's
// kill switch, set or unreadable, and an unreadable registry refuse even
// with --allow-supervisor-restart; other cities without it. The target
// city's own kill switch governs drift restarts, not service refreshes.
func (p supervisorRefreshPolicy) refusal() driftRefusal {
	return driftRestartRefusal(driftFlags{
		OtherCities:        p.OtherCities,
		OtherKillSwitches:  p.OtherKillSwitches,
		OtherUnreadable:    p.OtherUnreadable,
		TenantsUnknown:     p.TenantsErr != nil,
		AllowSharedRestart: p.AllowRestart,
	})
}

// blocksRestart reports whether restarting the shared supervisor to
// refresh its service is refused (see refusal).
func (p supervisorRefreshPolicy) blocksRestart() bool {
	return p.refusal() != refusalNone
}

// printSupervisorRefreshDeferred tells the operator that the installed
// service file (kind: "unit" or "plist") at path is out of date and was
// left alone because refreshing it would restart the shared supervisor,
// and why that restart is refused. It offers --allow-supervisor-restart
// only where the verb carries it and the flag would allow the restart.
func printSupervisorRefreshDeferred(w io.Writer, p supervisorRefreshPolicy, kind, path string) {
	command := p.Command
	if command == "" {
		command = "gc"
	}
	stale := fmt.Sprintf("%s: the supervisor service %s %s is out of date; not refreshing it, because that restarts the shared supervisor", command, kind, path)
	refusal := p.refusal()
	switch refusal {
	case refusalKillSwitch:
		fmt.Fprintf(w, "%s, and [daemon].auto_restart_on_drift = false in the city.toml of other cities it serves forbids that:\n", stale) //nolint:errcheck // best-effort stderr
		printCityList(w, "- ", p.OtherKillSwitches)
	case refusalKillSwitchUnknown:
		fmt.Fprintf(w, "%s, and the city.toml of other cities it serves cannot be read, so whether their [daemon].auto_restart_on_drift kill switch forbids that is unknown:\n", stale) //nolint:errcheck // best-effort stderr
		printCityList(w, "- ", p.OtherUnreadable)
	case refusalTenantsUnknown:
		fmt.Fprintf(w, "%s and the cities it serves are unknown (%v).\n", stale, p.TenantsErr) //nolint:errcheck // best-effort stderr
	default:
		fmt.Fprintf(w, "%s, which also serves %s:\n", stale, pluralCities(len(p.OtherCities))) //nolint:errcheck // best-effort stderr
		printCityList(w, "- ", p.OtherCities)
	}
	if refusal == refusalSharedSupervisor && p.FlagAvailable {
		fmt.Fprintln(w, "Run 'gc supervisor install' when those cities can be cycled, or rerun with --allow-supervisor-restart.") //nolint:errcheck // best-effort stderr
		return
	}
	fmt.Fprintln(w, "Run 'gc supervisor install' when those cities can be cycled.") //nolint:errcheck // best-effort stderr
}
