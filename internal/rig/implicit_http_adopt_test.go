package rig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// gastownhall/gascity#10101 item 2: a folder `bd connect` attached to a Beads
// Cloud project (.beads/metadata.json "backend": "http") has nothing to
// initialize, so `gc rig add` adopts it without --adopt. A Dolt folder still
// needs the explicit flag.

// writeConnectedStore lays down what `bd connect` (bd 1.4.0) writes into a
// folder: metadata.json selecting http and the http_target.json sidecar. The
// optional prefix writes a config.yaml issue prefix, which bd connect itself
// never does.
func writeConnectedStore(t *testing.T, dir, prefix string) {
	t.Helper()
	beads := filepath.Join(dir, ".beads")
	if err := os.MkdirAll(beads, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beads, "metadata.json"), []byte(`{"backend":"http"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beads, "http_target.json"), []byte(`{"url":"https://beads.example.test/v0/projects/p1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if prefix != "" {
		if err := os.WriteFile(filepath.Join(beads, "config.yaml"), []byte("issue_prefix: "+prefix+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func implicitAdoptDeps(t *testing.T) (Deps, *[]ProvisionStep, *int) {
	t.Helper()
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(originalCityTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	deps := stubDeps(cityPath)
	deps.NormalizeScopes = func(string, *config.City) error { return nil }
	inits := 0
	deps.InitStore = func(string, string, string) (bool, error) {
		inits++
		return false, nil
	}
	deps.InitAndHook = func(string, string, string) error {
		inits++
		return nil
	}
	var steps []ProvisionStep
	deps.OnStep = func(s ProvisionStep) { steps = append(steps, s) }
	return deps, &steps, &inits
}

func TestProvisionAdoptsHTTPConnectedFolderWithoutAdoptFlag(t *testing.T) {
	deps, steps, inits := implicitAdoptDeps(t)
	deps.ReadStorePrefix = func(string) (string, error) { return "cloud", nil }
	deps.AdoptReadsStorePrefix = func(p string) bool { return RigPathSelectsHTTPBackend(deps.FS, p) }
	rigPath := t.TempDir()
	writeConnectedStore(t, rigPath, "")

	// No --adopt, no config.yaml, no --prefix: the #10101 verification shape.
	r, res, err := Provision(deps, ProvisionRequest{Name: "app", Path: rigPath})
	if err != nil {
		t.Fatalf("gc rig add of a bd-connected folder without --adopt: %v", err)
	}
	if r.Name != "app" || r.EffectivePrefix() != "cloud" {
		t.Fatalf("rig = %+v, want app with the project's prefix cloud", r)
	}
	if *inits != 0 {
		t.Fatalf("an http store has nothing to initialize, but init ran %d time(s)", *inits)
	}
	var adopted, announced bool
	for _, s := range *steps {
		if s.Name == "beads-init" && strings.Contains(s.Detail, "Adopted existing beads database") {
			adopted = true
		}
		if s.Name == "implicit-adopt" && strings.Contains(s.Detail, "bd connect") && !s.Warn {
			announced = true
		}
	}
	if !adopted || !announced {
		t.Fatalf("steps = %+v, want the implicit-adopt note and the adopted line", *steps)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings = %v, want none", res.Warnings)
	}
	if _, err := os.Stat(filepath.Join(rigPath, ".beads", "http_target.json")); err != nil {
		t.Fatalf("the connected store must be left in place: %v", err)
	}
}

func TestProvisionStillRefusesDoltStoreWithoutAdoptFlag(t *testing.T) {
	deps, _, inits := implicitAdoptDeps(t)
	rigPath := t.TempDir()
	writePartialStore(t, rigPath) // metadata.json with backend dolt

	_, _, err := Provision(deps, ProvisionRequest{Name: "app", Path: rigPath})
	if err == nil || !strings.Contains(err.Error(), "already contains a beads store; use --adopt to register it") {
		t.Fatalf("err = %v, want the unchanged --adopt refusal for a Dolt store", err)
	}
	if *inits != 0 {
		t.Fatalf("init ran %d time(s) over an existing Dolt store", *inits)
	}
}

func TestRigPathSelectsHTTPBackend(t *testing.T) {
	deps, _, _ := implicitAdoptDeps(t)
	connected := t.TempDir()
	writeConnectedStore(t, connected, "")
	dolt := t.TempDir()
	writePartialStore(t, dolt)

	if !RigPathSelectsHTTPBackend(deps.FS, connected) {
		t.Fatal("a bd-connected folder must select http")
	}
	if RigPathSelectsHTTPBackend(deps.FS, dolt) {
		t.Fatal("a Dolt folder must not select http")
	}
	if RigPathSelectsHTTPBackend(deps.FS, t.TempDir()) {
		t.Fatal("a folder without .beads must not select http")
	}
}
