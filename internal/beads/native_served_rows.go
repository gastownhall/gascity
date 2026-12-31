package beads

import (
	"path/filepath"

	beadsbackend "github.com/steveyegge/beads/backend"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
)

// scopeServedByLibraryBackend reports whether the storage an open of
// scopeRoot gets is a registered backend's rather than one of the linked beads
// library's own Dolt engines (NativeDoltStore.servedRows).
//
// It asks the question the library's own open answers. OpenBestAvailable
// hands a workspace whose metadata names a registered backend to that backend
// before any Dolt path, whatever else the metadata carries, and the name
// "dolt" is reserved and never registered. So a Dolt scope, and one whose
// metadata names no backend, reports false. It runs after the open, which has
// already migrated a legacy config.json into metadata.json. A metadata file
// that exists and cannot be read reports true: whether such a store's rows
// carry their edges cannot be decided, and reading them as incomplete only
// costs live reads.
//
// It reads the scope rather than relying on the factory's library-extension
// mark, because that mark is set by one open path only. A class binding's
// engine opens its workspace through the library directly
// (OpenNativeDoltStoreAtWithoutAmbientEnv), and the library serves an http
// workspace there too.
func scopeServedByLibraryBackend(scopeRoot string) bool {
	backend, named, err := contract.ReadMetadataBackend(fsys.OSFS{}, filepath.Join(scopeRoot, ".beads", "metadata.json"))
	if err != nil {
		return true
	}
	return named && beadsbackend.Registered(backend)
}
