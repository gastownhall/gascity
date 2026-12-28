package rig

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// provisionWithSharedStoreCheck wires a fresh add whose store init succeeds
// and leaves a store behind, and whose shared-store check answers as given.
func provisionWithSharedStoreCheck(t *testing.T, warning string, refusal error) (Deps, ProvisionRequest, *[]string) {
	t.Helper()
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(originalCityTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	deps := stubDeps(cityPath)
	deps.NormalizeScopes = func(string, *config.City) error { return nil }
	deps.InitStore = func(_, dir, _ string) (bool, error) {
		writePartialStore(t, dir)
		return false, nil
	}
	var checked []string
	deps.CheckSharedStore = func(rigName, rigPath string) ([]string, error) {
		checked = append(checked, rigName+"@"+rigPath)
		if warning == "" {
			return nil, refusal
		}
		return []string{warning}, refusal
	}
	return deps, ProvisionRequest{Name: "alpha", Path: t.TempDir()}, &checked
}

// A rig whose store another live city uses is refused after the store init
// and before city.toml changes, and the init is rolled back like a failed one.
func TestProvisionRefusesAStoreAnotherLiveCityUses(t *testing.T) {
	refusal := errors.New(`another live city uses a bead store of city "north"`)
	deps, req, checked := provisionWithSharedStoreCheck(t, "", refusal)

	_, _, err := Provision(deps, req)
	if !errors.Is(err, refusal) {
		t.Fatalf("Provision = %v, want the shared-store refusal", err)
	}
	if len(*checked) != 1 || (*checked)[0] != "alpha@"+req.Path {
		t.Fatalf("checks = %q, want one for rig alpha at %s", *checked, req.Path)
	}
	data, err := os.ReadFile(filepath.Join(deps.CityPath, "city.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != originalCityTOML {
		t.Fatalf("a refused add changed city.toml:\n%s", data)
	}
	if _, err := os.Stat(filepath.Join(req.Path, ".beads")); !os.IsNotExist(err) {
		t.Fatalf("a refused fresh add left the store its init created (stat err = %v)", err)
	}
}

// A store that was already there (an adopted or re-added one) stays as the
// add found it when the check refuses.
func TestProvisionKeepsAPreExistingStoreWhenTheSharedStoreCheckRefuses(t *testing.T) {
	refusal := errors.New("refused")
	deps, req, _ := provisionWithSharedStoreCheck(t, "", refusal)
	req.Adopt = true
	// --adopt only runs store init under the bd store contract.
	deps.StoreContract = func(string) bool { return true }
	writePartialStore(t, req.Path)
	if err := os.WriteFile(filepath.Join(req.Path, ".beads", "config.yaml"), []byte("issue_prefix: alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(req.Path, ".beads", "metadata.json")
	before, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := Provision(deps, req); !errors.Is(err, refusal) {
		t.Fatalf("Provision = %v, want the shared-store refusal", err)
	}
	after, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("the pre-existing store was removed by the rollback: %v", err)
	}
	if string(after) != string(before) {
		t.Fatalf("the pre-existing store changed: %q -> %q", before, after)
	}
}

// A warning (a rig shared under another name, a check that could not run)
// is a warning step, and the add goes on.
func TestProvisionWarnsOnASharedStoreAndGoesOn(t *testing.T) {
	deps, req, _ := provisionWithSharedStoreCheck(t, `rig alpha: city "south" uses this store as rig beta`, nil)

	_, result, err := Provision(deps, req)
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	found := false
	for _, w := range result.Warnings {
		if strings.Contains(w, `city "south"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %q, want the shared-store warning", result.Warnings)
	}
	data, err := os.ReadFile(filepath.Join(deps.CityPath, "city.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "alpha") {
		t.Fatalf("the add did not go on past a warning:\n%s", data)
	}
}

// A store whose init was deferred to the controller does not exist yet: the
// controller's own presence pass covers it once it does.
func TestProvisionSkipsTheSharedStoreCheckForADeferredStore(t *testing.T) {
	deps, req, checked := provisionWithSharedStoreCheck(t, "", errors.New("must not be asked"))
	deps.InitStore = func(string, string, string) (bool, error) { return true, nil }

	if _, _, err := Provision(deps, req); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if len(*checked) != 0 {
		t.Fatalf("the check ran for a deferred store: %q", *checked)
	}
}
