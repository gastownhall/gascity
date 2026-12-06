package main

import (
	"fmt"
	"io"

	"github.com/gastownhall/gascity/internal/supervisor"
)

// supervisorRefreshPolicy carries what the supervisor service-install path
// needs to know about the other registered cities an out-of-date service
// unit rewrite (and its warm refresh) would cycle. The registration entry
// points (gc start — which gc restart also registers through — gc init,
// gc register) gather it and thread it down to the platform installers;
// the zero value authorizes nothing extra and blocks nothing.
type supervisorRefreshPolicy struct {
	// Command is the entry-point command name (e.g. "gc start"), used in
	// notices.
	Command string
	// OtherCities lists the registered cities other than the one being
	// registered. Their sessions ride the same machine-wide supervisor a
	// warm refresh would cycle.
	OtherCities []supervisor.CityEntry
	// TenantsErr is set when the city registry could not be read. The
	// refresh gate fails closed, matching the drift check: an unreadable
	// registry must not silently authorize cycling unknown cities.
	TenantsErr error
	// AllowRestart reports that the operator explicitly authorized cycling
	// the shared supervisor (--allow-supervisor-restart on gc start /
	// gc restart). Only the gc start entry point can set it.
	AllowRestart bool
}

// blocksSharedRefresh reports whether the policy must block an update of
// the installed supervisor service file while its supervisor is active:
// another registered city rides that supervisor (or the registry cannot be
// read to prove otherwise) and the operator did not authorize cycling it.
// The deliberate `gc supervisor install` command carries the zero policy
// and is never blocked.
func (p supervisorRefreshPolicy) blocksSharedRefresh() bool {
	if p.AllowRestart {
		return false
	}
	return len(p.OtherCities) > 0 || p.TenantsErr != nil
}

// printSharedRefreshNotice prints the single out-of-date notice for a
// blocked refresh: the installed unitKind at unitPath stays as-is because
// a refresh would cycle the supervisor serving other registered cities,
// and the operator remedy is a deliberate 'gc supervisor install' (or, on
// gc start / gc restart, --allow-supervisor-restart). The caller reports
// success so city registration continues through the graceful reload.
func (p supervisorRefreshPolicy) printSharedRefreshNotice(w io.Writer, unitKind, unitPath string) {
	command := p.Command
	if command == "" {
		command = "gc"
	}
	if p.TenantsErr != nil {
		fmt.Fprintf(w, "%s: supervisor %s is out of date (%s); leaving it installed because the city registry cannot be read (%v) and a refresh would restart the supervisor serving it. Run 'gc supervisor install' deliberately to update it%s.\n", //nolint:errcheck // best-effort stderr
			command, unitKind, unitPath, p.TenantsErr, sharedRefreshFlagRemedy(p))
		return
	}
	names := make([]string, 0, len(p.OtherCities))
	for _, e := range p.OtherCities {
		names = append(names, e.EffectiveName())
	}
	noun := "city"
	if len(names) != 1 {
		noun = "cities"
	}
	fmt.Fprintf(w, "%s: supervisor %s is out of date (%s); leaving it installed because refreshing it would cycle the supervisor serving %d other registered %s (%s). Registering through a graceful reload instead. Run 'gc supervisor install' deliberately to update it%s.\n", //nolint:errcheck // best-effort stderr
		command, unitKind, unitPath, len(names), noun, quotedNameList(names), sharedRefreshFlagRemedy(p))
}

// sharedRefreshFlagRemedy is the flag half of the blocked-refresh remedy,
// empty for entry points that do not carry --allow-supervisor-restart.
func sharedRefreshFlagRemedy(p supervisorRefreshPolicy) string {
	if p.Command != "gc start" {
		return ""
	}
	return ", or rerun with --allow-supervisor-restart"
}

// supervisorRefreshPolicyFor gathers the shared-refresh policy for
// commandName registering cityPath: the other registered cities (the city
// being registered is excluded), a fail-closed marker when the registry
// cannot be read, and the operator authorization, which only the gc start
// entry point (gc restart registers through it) can carry.
func supervisorRefreshPolicyFor(cityPath, commandName string) supervisorRefreshPolicy {
	policy := supervisorRefreshPolicy{
		Command:      commandName,
		AllowRestart: commandName == "gc start" && allowSupervisorRestartMode,
	}
	others, err := otherRegisteredCities(cityPath)
	policy.OtherCities = others
	if err != nil {
		policy.TenantsErr = err
	}
	return policy
}
