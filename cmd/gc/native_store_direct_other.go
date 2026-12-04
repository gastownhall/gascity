//go:build !windows

package main

import (
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
)

// providerOwnedDirectProbeTarget returns the Dolt server bd runs for scope
// when the scope is provider-owned, ready, and bound to bd's direct transport
// on this machine: the scope resolves (contract.ResolveDoltConnectionTarget)
// to the local server-mode Dolt bd recorded in the scope's own
// .beads/dolt-server.pid and .port, and the recorded process owns the
// listener on that port. ok is false for every other scope, including one
// that resolves anywhere but bd's own server, which keeps the canonical target
// as the only one probed.
//
// bd writes such a scope's config, so it never resolves as canonical, and the
// identity and schema checks would otherwise have no endpoint to read the
// database's project_id and migration cursors from. Neither check is relaxed:
// the project_id is still read from this server and compared with the scope's
// metadata, and the cursors with the linked library's. Nothing is written, and
// the scope stays bd's.
func providerOwnedDirectProbeTarget(cityPath, scope string) (contract.DoltConnectionTarget, bool) {
	entry, owned, err := providerOwnedScopeState(cityPath, scope)
	if err != nil || !owned || entry.State != providerScopeReady {
		return contract.DoltConnectionTarget{}, false
	}
	pid, port, ok := readProviderOwnedDirectServerRecord(scope)
	if !ok || !pidAlive(pid) {
		return contract.DoltConnectionTarget{}, false
	}
	target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, cityPath, scope)
	if err != nil || target.DoltMode != "server" || target.External || target.Socket != "" || target.Port != port {
		return contract.DoltConnectionTarget{}, false
	}
	if !contract.DoltHostIsLocal(target.Host) || findPortHolderPID(port, pid) != pid {
		return contract.DoltConnectionTarget{}, false
	}
	return target, true
}
