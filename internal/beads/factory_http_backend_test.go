package beads

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/contract"
)

// An http workspace (`bd connect`) has no library open when the build did not
// register the library's http client (OSS): the factory must route it to the
// bd CLI store before any preflight probe or native open, and report it as the
// expected front door (#10095).
func TestOpenStoreAtForCityHTTPBackendRoutesToBdCLI(t *testing.T) {
	if contract.IsLibraryExtensionBackend("http") {
		t.Skip("this build registers the library's http client; the in-process open serves http")
	}
	t.Setenv(nativeForceFallbackEnv, "")
	scope := t.TempDir()
	if err := os.MkdirAll(filepath.Join(scope, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scope, ".beads", "metadata.json"),
		[]byte(`{"database":"beads.db","backend":"http"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fallback := NewMemStore()
	result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot: scope,
		Provider:  "bd",
		PreflightChecker: contract.PreflightChecker{
			Provider: "bd",
			BDContext: func(string) (contract.PreflightBDContext, error) {
				t.Fatal("preflight probed bd context for an http scope")
				return contract.PreflightBDContext{}, nil
			},
		},
		OpenBdStore: func() (Store, error) { return fallback, nil },
		OpenNativeStore: func() (Store, error) {
			t.Fatal("OpenNativeStore called for an http scope")
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity() error = %v", err)
	}
	if result.Store != fallback {
		t.Fatalf("Store = %T, want the bd CLI store", result.Store)
	}
	d := result.Diagnostic
	if d.Store != BeadsStoreNameBdStore || d.NativeStoreEligible || d.PreflightGate != BeadsGateHTTPBackend || !d.ExpectedFallback {
		t.Fatalf("diagnostic = %+v, want BdStore, not native-eligible, gate %q, expected fallback", d, BeadsGateHTTPBackend)
	}
}
