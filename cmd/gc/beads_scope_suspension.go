package main

import (
	"path/filepath"
	"slices"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// beadsScopeSuspension answers whether a beads scope is quiescent because it
// belongs to a suspended rig or to a suspended city. Suspension is the
// operator asking for a scope to be left cold: gc does not touch a suspended
// scope's bd-owned store, because any bd read restarts its proxy and Dolt.
type beadsScopeSuspension struct {
	city bool
	rigs map[string]bool
	// epoch is when the runtime suspension state was last written. Every
	// suspend and resume rewrites it, so it names the suspension episode a
	// scope's retirement belongs to.
	epoch time.Time
}

// suspendedBeadsScopes loads the runtime suspension state and answers for
// cfg's city and rigs. A nil cfg suspends nothing.
func suspendedBeadsScopes(cityPath string, cfg *config.City) beadsScopeSuspension {
	if cfg == nil {
		return beadsScopeSuspension{}
	}
	return suspendedBeadsScopesWithState(cityPath, cfg, loadSuspensionStateBestEffort(cityPath))
}

// suspendedBeadsScopesWithState is suspendedBeadsScopes for a state the caller
// already loaded.
func suspendedBeadsScopesWithState(cityPath string, cfg *config.City, st suspensionstate.State) beadsScopeSuspension {
	if cfg == nil {
		return beadsScopeSuspension{}
	}
	s := beadsScopeSuspension{city: effectiveCitySuspended(cfg, st), rigs: map[string]bool{}, epoch: st.UpdatedAt}
	names := buildEffectiveSuspendedRigNames(cfg, st)
	for _, r := range cfg.Rigs {
		if !names[r.Name] || r.Path == "" {
			continue
		}
		path := r.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(cityPath, path)
		}
		s.rigs[normalizePathForCompare(path)] = true
	}
	return s
}

// Suspended reports whether scopeRoot is the city or a rig of a suspended
// city, or a suspended rig.
func (s beadsScopeSuspension) Suspended(scopeRoot string) bool {
	if s.city {
		return true
	}
	return s.rigs[normalizePathForCompare(scopeRoot)]
}

// City reports whether the whole city is suspended.
func (s beadsScopeSuspension) City() bool { return s.city }

// anyRig reports whether any rig is suspended in its own right.
func (s beadsScopeSuspension) anyRig() bool { return len(s.rigs) > 0 }

// withoutCity is s with only the rigs suspended in their own right.
func (s beadsScopeSuspension) withoutCity() beadsScopeSuspension {
	return beadsScopeSuspension{rigs: s.rigs, epoch: s.epoch}
}

// suspendedRigPaths returns the normalized scope roots of the rigs suspended
// in their own right, sorted for deterministic comparison.
func (s beadsScopeSuspension) suspendedRigPaths() []string {
	paths := make([]string, 0, len(s.rigs))
	for path := range s.rigs {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return paths
}

// suspensionEpoch returns when the runtime suspension state was last written.
// Every suspend and resume rewrites it, so equality of the epoch is what tells
// two captures apart even when the effective state came back to the same one.
func (s beadsScopeSuspension) suspensionEpoch() time.Time {
	return s.epoch
}

// beadsScopeIdleRetired reports whether scopeRoot is a bd-owned proxied scope
// whose proxy is not running because it retired on its idle timeout. It reads
// the proxy record, the process table and the sidecar; nothing is dialed. A
// variable so tests can model a retired scope without a real one.
var beadsScopeIdleRetired = func(scopeRoot string) bool {
	return doctor.ProxiedStoreNotRunning(scopeRoot) && doctor.ProxiedStoreRetiresWhenIdle(scopeRoot)
}

// providerOwnedScopeReady reports whether scopeRoot is a provider-owned scope
// whose store is already initialized.
func providerOwnedScopeReady(cityPath, scopeRoot string) bool {
	entry, owned, err := providerOwnedScopeState(cityPath, scopeRoot)
	return err == nil && owned && entry.State == providerScopeReady
}
