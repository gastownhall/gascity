package beads

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	beadslib "github.com/steveyegge/beads"
)

// writeServedScopeMetadata writes a scope's .beads/metadata.json.
func writeServedScopeMetadata(t *testing.T, scope, metadata string) {
	t.Helper()
	beadsDir := filepath.Join(scope, ".beads")
	if err := os.MkdirAll(beadsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beadsDir, "metadata.json"), []byte(metadata), 0o644); err != nil {
		t.Fatal(err)
	}
}

// scopeServedByLibraryBackend asks what the library's own open asks: whether
// the scope's metadata names a backend the library has registered.
func TestScopeServedByLibraryBackendMirrorsTheLibraryDispatch(t *testing.T) {
	registerLibraryBackendForTest(t, "http")
	cases := []struct {
		name     string
		metadata string // "" writes no metadata file
		dir      bool   // metadata.json is a directory: present but unreadable
		want     bool
	}{
		{name: "registered backend", metadata: `{"backend":"http"}`, want: true},
		{name: "registered backend with storage fields", metadata: `{"backend":"http","storage_endpoint":"x","storage_database":"y"}`, want: true},
		{name: "unregistered backend", metadata: `{"backend":"nosuchbackend"}`, want: false},
		{name: "dolt", metadata: `{"backend":"dolt","dolt_mode":"server"}`, want: false},
		{name: "no backend named", metadata: `{"database":"dolt"}`, want: false},
		{name: "no metadata file", want: false},
		{name: "unreadable metadata", dir: true, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scope := t.TempDir()
			switch {
			case tc.dir:
				if err := os.MkdirAll(filepath.Join(scope, ".beads", "metadata.json"), 0o755); err != nil {
					t.Fatal(err)
				}
			case tc.metadata != "":
				writeServedScopeMetadata(t, scope, tc.metadata)
			}
			if got := scopeServedByLibraryBackend(scope); got != tc.want {
				t.Fatalf("scopeServedByLibraryBackend = %v, want %v", got, tc.want)
			}
		})
	}
}

// openWithPrefixStorage makes the library's open answer with a storage handle
// that answers the issue-prefix read, for whichever backend the scope names.
func openWithPrefixStorage(t *testing.T) {
	t.Helper()
	oldOpen := nativeDoltOpenBestAvailable
	t.Cleanup(func() { nativeDoltOpenBestAvailable = oldOpen })
	nativeDoltOpenBestAvailable = func(context.Context, string) (beadslib.Storage, error) {
		return &nativeDoltStorageSpy{
			getConfig: func(context.Context, string) (string, error) { return "gc", nil },
		}, nil
	}
}

// Every scope-rooted open of a scope a registered backend serves yields a store
// whose rows do not vouch for their edges, whether or not the factory marked it:
// a class binding's engine opens its workspace directly, and the library serves
// an http workspace there too. A Dolt scope's store keeps vouching.
func TestNativeDoltStoreOpensOfAServedScopeDoNotVouchForRowEdges(t *testing.T) {
	t.Setenv(nativeForceFallbackEnv, "")
	opens := map[string]func(scope string) (*NativeDoltStore, error){
		"direct": func(scope string) (*NativeDoltStore, error) {
			return OpenNativeDoltStoreAt(context.Background(), scope, nil)
		},
		"workspace binding": func(scope string) (*NativeDoltStore, error) {
			return OpenNativeDoltStoreAtWithoutAmbientEnv(context.Background(), scope)
		},
		"factory": func(scope string) (*NativeDoltStore, error) {
			result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
				ScopeRoot:        scope,
				Provider:         "bd",
				PreflightChecker: preflightMustNotRun(t),
				OpenBdStore: func() (Store, error) {
					t.Fatal("OpenBdStore called for a scope the library serves")
					return nil, nil
				},
			})
			if err != nil {
				return nil, err
			}
			native, ok := result.Store.(*NativeDoltStore)
			if !ok {
				t.Fatalf("factory opened %T, want *NativeDoltStore", result.Store)
			}
			return native, nil
		},
	}
	for name, open := range opens {
		t.Run(name+"/served scope", func(t *testing.T) {
			scope := libraryBackendScopeFixture(t)
			openWithPrefixStorage(t)
			store, err := open(scope)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			t.Cleanup(func() { _ = store.CloseStore() })
			if !store.servedRows {
				t.Error("servedRows = false for a scope a registered backend serves")
			}
			if store.listIncludesCompleteDependencies() {
				t.Error("listIncludesCompleteDependencies() = true for a served scope's store")
			}
		})
	}
	for _, name := range []string{"direct", "workspace binding"} {
		open := opens[name]
		t.Run(name+"/dolt scope", func(t *testing.T) {
			scope := t.TempDir()
			writeServedScopeMetadata(t, scope, `{"database":"dolt","backend":"dolt","dolt_mode":"server"}`)
			openWithPrefixStorage(t)
			store, err := open(scope)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			t.Cleanup(func() { _ = store.CloseStore() })
			if !store.listIncludesCompleteDependencies() {
				t.Error("listIncludesCompleteDependencies() = false for a Dolt scope's store")
			}
		})
	}
}

// The factory's library-extension mark is a second, independent witness: a
// store it marks does not vouch even when nothing else says it is served.
func TestNativeDoltStoreLibraryExtensionMarkWithdrawsRowCompleteness(t *testing.T) {
	store := newNativeDoltStoreForTest(newNativeDoltMemStorage())
	if !store.listIncludesCompleteDependencies() {
		t.Fatal("precondition: an unmarked store over the library's engines vouches for its rows")
	}
	store.markLibraryExtensionStore()
	if store.listIncludesCompleteDependencies() {
		t.Fatal("listIncludesCompleteDependencies() = true after markLibraryExtensionStore")
	}
	served := NewServedNativeDoltStoreOverStorageForTest(newNativeDoltMemStorage())
	if served.listIncludesCompleteDependencies() {
		t.Fatal("NewServedNativeDoltStoreOverStorageForTest vouches for its rows")
	}
}
