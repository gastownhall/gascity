package contract

import (
	"errors"
	"fmt"
	"slices"
	"sync"

	beadsbackend "github.com/steveyegge/beads/backend"
)

// The sole backend-name composition root.
//
// Backend names are compiled in, never discovered. This file names the set once,
// builds ONE registry from it, freezes it, and every backend refusal in gc reads
// its enumeration from that registry — so the refusal an operator sees is a
// statement about the binary in front of them rather than a list some other
// build's author typed into a format string.
//
// There is no init() and no blank-import registration: which backends a build
// knows is a property of the assembly being built, not of the import graph, and
// a registration side effect fired by an import has no ordering relation to
// config load or boot. Construction is deferred to first use, so importing this
// package still does nothing.
//
// An assembly that serves a backend this list omits adds it here — one line, in
// one file — and every refusal message, in all four paths, enumerates the new
// set with no other edit. A backend gc does not implement but the linked beads
// library serves is not added here: the assembly registers it with the library,
// and RecognizeBackend admits it from there when selfSufficientLibraryBackends
// names it (IsLibraryExtensionBackend).

// compiledBackendNames returns the backend names this build recognizes, in the
// order refusals enumerate them.
//
// UnsetBackend leads because it is not a choice: metadata written before the
// key existed, and a scope that inherits its city's backend, both name nothing,
// and that has always been legal at the parse layer. It is registered rather
// than special-cased so "does this build recognize this backend?" has exactly
// one answer, in one place.
//
// The list is short on purpose. A backend belongs here only when gc itself
// implements it — reads its metadata shape, projects its environment, and
// manages its runtime. A workspace served by the linked beads library through
// an opaque storage binding needs none of that and is not listed: gc withholds
// the whole projected namespace for it and never learns the name. The same
// holds for a backend the linked library registered as an extension (see
// IsLibraryExtensionBackend): it is recognized, never listed.
//
// HTTPBackend ("http", written by `bd connect`) is the one exception. gc serves
// it through the external bd CLI, as the 1.5.3 hotfix line does, so gc
// implements exactly three things for it: it routes every store open to the bd
// subprocess store, projects no Dolt endpoint (bd reads its own
// .beads/http_target.json), and manages no runtime (there is no local server).
// OSS gc does not register the linked library's http client, so that lane is
// the default. A distribution that registers it with the library
// (IsLibraryExtensionBackend) moves http scopes onto the in-process open
// instead.
func compiledBackendNames() []BackendName {
	return []BackendName{
		UnsetBackend,
		"dolt",
		"doltlite",
		HTTPBackend,
	}
}

// compiledBackendRegistry builds and freezes this build's backend-name registry
// exactly once. It is the only place a registry is constructed outside tests.
var compiledBackendRegistry = sync.OnceValues(newCompiledBackendRegistry)

func newCompiledBackendRegistry() (*BackendRegistry, error) {
	registry := NewBackendRegistry()
	for _, name := range compiledBackendNames() {
		if err := registry.Register(name); err != nil {
			return nil, fmt.Errorf("registering compiled beads backend: %w", err)
		}
	}
	if err := registry.Freeze(); err != nil {
		return nil, fmt.Errorf("freezing the beads backend registry: %w", err)
	}
	return registry, nil
}

// selfSufficientLibraryBackends names the backends whose library open is
// self-sufficient: the workspace's metadata and its own sidecar files carry
// everything the linked beads library needs, so gc may open it with no Dolt
// preflight, no bd front-door fallback, and no runtime of its own. A backend
// the library registers but that still depends on gc's preflight verdict or
// fallback (postgres, whose workspaces carry storage fields and fall back to
// BdStore) is deliberately absent — registration alone never makes a name an
// extension.
func selfSufficientLibraryBackends() []BackendName {
	return []BackendName{"http"}
}

// RecognizeBackend reports whether this build registers the given backend name.
// A registered name — including the empty name, which is metadata that names no
// backend — returns nil, as does a backend the linked beads library registered
// as an extension (IsLibraryExtensionBackend). Anything else returns an
// *UnknownBackendError naming the backend and enumerating what gc registers.
func RecognizeBackend(backend string) error {
	registry, err := compiledBackendRegistry()
	if err != nil {
		return err
	}
	err = registry.Lookup(BackendName(backend))
	if errors.Is(err, ErrUnknownBackend) && IsLibraryExtensionBackend(backend) {
		return nil
	}
	return err
}

// IsLibraryExtensionBackend reports whether backend names a storage backend the
// linked beads library has registered as an extension and gc does not itself
// implement. The name must also be one whose library open is self-sufficient
// (selfSufficientLibraryBackends); a library registration alone is not enough.
//
// Registration is read from the library's registry directly rather than
// mirrored into gc's: a build that wires nothing — OSS — sees no extension
// names at all, and a name a build's distribution wiring registers with the
// library (process-start wiring that precedes every metadata read) needs no
// gc-side copy. Self-sufficiency is not read from the library: the
// selfSufficientLibraryBackends allowlist is a deliberate gc-side vetting
// gate, so a backend a library newly registers keeps the preflight verdict and
// the bd front door until gc vets its open and lists it there. gc treats an
// extension workspace as opaque: the library opens it, bd reads its own
// metadata and credentials, and gc projects no backend environment and manages
// no runtime for it. A name in the compiled bundle is never an extension, even
// if a library also registers it, except HTTPBackend (see compiledBackendNames).
func IsLibraryExtensionBackend(backend string) bool {
	if backend == "" {
		return false
	}
	registry, err := compiledBackendRegistry()
	if err != nil {
		// The registry is built once from a static list, so this does not fail
		// at runtime. Were it to, false keeps the scope off every extension
		// path and on the preflight one, and the metadata loader, which builds
		// the same registry, reports the error on the scope's next read.
		return false
	}
	if !slices.Contains(selfSufficientLibraryBackends(), BackendName(backend)) {
		return false
	}
	// A compiled name is never an extension, except http: gc serves it through
	// the bd CLI unless the library registered its client, and then the
	// library's in-process open wins.
	if registry.Lookup(BackendName(backend)) == nil && !IsHTTPBackend(backend) {
		return false
	}
	return beadsbackend.Registered(backend)
}

// RegisteredBackends returns the operator-selectable backend names this build
// registers, in registration order. Callers that compose their own refusal
// wording use it so their enumeration cannot drift from the loader's.
func RegisteredBackends() ([]string, error) {
	registry, err := compiledBackendRegistry()
	if err != nil {
		return nil, err
	}
	return registry.Names(), nil
}
