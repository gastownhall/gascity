package contract

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
)

func TestScopeSelectsHTTPBackend(t *testing.T) {
	for _, tc := range []struct {
		name     string
		metadata string // "" writes no metadata.json
		want     bool
	}{
		{name: "bd connect", metadata: `{"database":"beads.db","backend":"http"}`, want: true},
		{name: "case and space", metadata: `{"backend":" HTTP "}`, want: true},
		{name: "dolt", metadata: `{"backend":"dolt","dolt_mode":"server"}`, want: false},
		{name: "doltlite", metadata: `{"backend":"doltlite"}`, want: false},
		{name: "no backend", metadata: `{"database":"dolt"}`, want: false},
		{name: "malformed", metadata: `{"backend":`, want: false},
		{name: "absent", metadata: "", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.metadata != "" {
				if err := os.MkdirAll(filepath.Join(root, ".beads"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, ".beads", "metadata.json"), []byte(tc.metadata), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := ScopeSelectsHTTPBackend(fsys.OSFS{}, root); got != tc.want {
				t.Fatalf("ScopeSelectsHTTPBackend() = %v, want %v", got, tc.want)
			}
		})
	}
	if ScopeSelectsHTTPBackend(fsys.OSFS{}, "") {
		t.Fatal("empty scope root must not select http")
	}
}

func TestLoadMetadataStateAdmitsHTTPBackend(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "metadata.json")
	if err := os.WriteFile(path, []byte(`{"database":"beads.db","backend":"http"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	state, ok, err := LoadMetadataState(fsys.OSFS{}, path)
	if err != nil || !ok {
		t.Fatalf("LoadMetadataState() = (%v, %v), want ok", ok, err)
	}
	if !IsHTTPBackend(state.Backend) || IsDoltBackend(state.Backend) {
		t.Fatalf("backend %q: want http and not dolt", state.Backend)
	}
}
