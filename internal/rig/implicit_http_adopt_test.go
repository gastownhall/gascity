package rig

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/git"
)

// gastownhall/gascity#10101 item 2: a folder `bd connect` attached to a Beads
// Cloud project (.beads/metadata.json "backend": "http") has nothing to
// initialize, so `gc rig add` adopts it without --adopt. A Dolt folder still
// needs the explicit flag.

// writeConnectedStore lays down exactly what `bd connect` (bd 1.4.0) writes
// into a folder: metadata.json selecting http and the http_target.json
// sidecar, and no config.yaml.
func writeConnectedStore(t *testing.T, dir string) {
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
	deps.AdoptReadsStorePrefix = func(p string) bool { return PathIsBdConnected(deps.FS, p) }
	var postCtx ProvisionContext
	deps.PostProvision = func(pc ProvisionContext) error {
		postCtx = pc
		return nil
	}
	rigPath := t.TempDir()
	writeConnectedStore(t, rigPath)

	// No --adopt, no config.yaml, no --prefix: the #10101 verification shape.
	r, res, err := Provision(deps, ProvisionRequest{Name: "app", Path: rigPath, AdoptBdConnected: true})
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
	if !res.Adopted || !postCtx.Adopted {
		t.Fatalf("result.Adopted = %v, PostProvision Adopted = %v; Provision must report the implicit adopt", res.Adopted, postCtx.Adopted)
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

func hasStep(steps []ProvisionStep, name string) bool {
	for _, s := range steps {
		if s.Name == name {
			return true
		}
	}
	return false
}

// Only the local CLI opts in. An API add (AdoptBdConnected unset) keeps the
// v1.5.3 refusal for a connected folder.
func TestProvisionAPIAddNeverImplicitlyAdopts(t *testing.T) {
	deps, steps, _ := implicitAdoptDeps(t)
	rigPath := t.TempDir()
	writeConnectedStore(t, rigPath)

	_, res, err := Provision(deps, ProvisionRequest{Name: "app", Path: rigPath})
	if err == nil || !strings.Contains(err.Error(), "already contains a beads store; use --adopt to register it") {
		t.Fatalf("err = %v, want the --adopt refusal for an API add", err)
	}
	if hasStep(*steps, "implicit-adopt") || res.Adopted {
		t.Fatalf("an API add implicitly adopted: %+v", *steps)
	}
}

// A folder Provision itself just cloned is never implicitly adopted, even with
// the opt-in: a repo can commit a sidecar naming any server.
func TestProvisionNeverImplicitlyAdoptsAClonedFolder(t *testing.T) {
	deps, steps, _ := implicitAdoptDeps(t)
	deps.CloneGitURL = func(_ context.Context, _, dst string, _ git.CloneOptions) error {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		writeConnectedStore(t, dst)
		return nil
	}
	rigPath := filepath.Join(t.TempDir(), "cloned")

	_, _, err := Provision(deps, ProvisionRequest{Name: "app", Path: rigPath, GitURL: "https://git.example.test/r.git", AdoptBdConnected: true})
	if err == nil || !strings.Contains(err.Error(), "already contains a beads store") {
		t.Fatalf("err = %v, want the store refusal for a cloned connected folder", err)
	}
	if hasStep(*steps, "implicit-adopt") {
		t.Fatalf("a cloned folder was implicitly adopted: %+v", *steps)
	}
}

// http metadata without bd connect's per-machine sidecar is not adopted.
func TestProvisionHTTPMetadataWithoutSidecarIsNotAdopted(t *testing.T) {
	deps, steps, _ := implicitAdoptDeps(t)
	rigPath := t.TempDir()
	writeConnectedStore(t, rigPath)
	if err := os.Remove(filepath.Join(rigPath, ".beads", "http_target.json")); err != nil {
		t.Fatal(err)
	}

	_, _, err := Provision(deps, ProvisionRequest{Name: "app", Path: rigPath, AdoptBdConnected: true})
	if err == nil || !strings.Contains(err.Error(), "already contains a beads store") {
		t.Fatalf("err = %v, want the store refusal without http_target.json", err)
	}
	if hasStep(*steps, "implicit-adopt") {
		t.Fatalf("metadata alone was implicitly adopted: %+v", *steps)
	}
}

// A re-add of a registered rig is never turned into an adopt.
func TestProvisionReAddIsNotImplicitlyAdopted(t *testing.T) {
	deps, steps, _ := implicitAdoptDeps(t)
	rigPath := t.TempDir()
	writeConnectedStore(t, rigPath)
	deps.Cfg = &config.City{Rigs: []config.Rig{{Name: "app", Path: rigPath, Prefix: "ap"}}}
	// Let an adopt get as far as the banner, so a wrongly adopted re-add would
	// show its implicit-adopt step instead of failing early.
	deps.ReadStorePrefix = func(string) (string, error) { return "ap", nil }
	deps.AdoptReadsStorePrefix = func(p string) bool { return PathIsBdConnected(deps.FS, p) }

	_, res, err := Provision(deps, ProvisionRequest{Name: "app", Path: rigPath, AdoptBdConnected: true})
	if err != nil {
		t.Fatalf("re-add: %v", err)
	}
	if hasStep(*steps, "implicit-adopt") || res.Adopted {
		t.Fatalf("a re-add was implicitly adopted: %+v", *steps)
	}
}

func TestPathIsBdConnected(t *testing.T) {
	deps, _, _ := implicitAdoptDeps(t)
	connected := t.TempDir()
	writeConnectedStore(t, connected)
	metaOnly := t.TempDir()
	writeConnectedStore(t, metaOnly)
	if err := os.Remove(filepath.Join(metaOnly, ".beads", "http_target.json")); err != nil {
		t.Fatal(err)
	}
	dolt := t.TempDir()
	writePartialStore(t, dolt)

	if !PathIsBdConnected(deps.FS, connected) {
		t.Fatal("a bd-connected folder must count as connected")
	}
	if PathIsBdConnected(deps.FS, metaOnly) {
		t.Fatal("http metadata without http_target.json must not count as connected")
	}
	if PathIsBdConnected(deps.FS, dolt) {
		t.Fatal("a Dolt folder must not count as connected")
	}
	if PathIsBdConnected(deps.FS, t.TempDir()) {
		t.Fatal("a folder without .beads must not count as connected")
	}
}
