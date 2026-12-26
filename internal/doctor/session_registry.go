package doctor

import (
	"errors"
	"fmt"
)

// SessionRegistry reads, when called, each open session row's runtime session
// name, mapped to the qualified name of the configured agent that row runs. A
// row whose agent or named session is no longer configured is left out, so
// that row's runtime stays an orphan. Every name the registry returns counts as
// accounted for, whatever agent it maps to ("" included). The runtime names a
// pool instance or a bead-named session after its session row, not after
// agent.SessionNameFor, so the session checks read the registry to know which
// running sessions the city accounts for. A nil SessionRegistry is never a
// legacy-names-only fallback: it is an error, because against the legacy names
// alone every pool and bead-named session looks orphaned, and a registry read
// that fails must fail closed the same way.
type SessionRegistry func() (map[string]string, error)

// errSessionRegistryNotConfigured is what a nil SessionRegistry reads as: the
// checks were wired without the session store they need to tell which sessions
// the city accounts for.
var errSessionRegistryNotConfigured = errors.New("no session registry configured: the session store is required to tell which running sessions the city accounts for")

// readSessionRegistry reads the registry once. A nil func is an error, never a
// registry of no rows, and a failed read is an error too: a check that cannot
// read the registry says so instead of calling every bead-named session
// orphaned.
func readSessionRegistry(fn SessionRegistry) (map[string]string, error) {
	if fn == nil {
		return nil, errSessionRegistryNotConfigured
	}
	registered, err := fn()
	if err != nil {
		return nil, fmt.Errorf("reading the session registry: %w", err)
	}
	return registered, nil
}
