package rig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// gastownhall/gascity#10101 item 10 (owner decision Q8: one Beads Cloud
// project per rig): `gc rig add` under a city that `bd connect` attached to a
// project warns when the rig folder is not connected itself. A rig does not
// inherit the city's project, so without the warning the rig silently gets a
// local Dolt store.

func writeHTTPScope(t *testing.T, dir, url string) {
	t.Helper()
	beads := filepath.Join(dir, ".beads")
	if err := os.MkdirAll(beads, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beads, "metadata.json"), []byte(`{"backend":"http"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if url != "" {
		if err := os.WriteFile(filepath.Join(beads, "http_target.json"), []byte(`{"url":"`+url+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func httpCityWarningDeps(t *testing.T, cityPath string) (Deps, *[]ProvisionStep) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(originalCityTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	deps := stubDeps(cityPath)
	deps.NormalizeScopes = func(string, *config.City) error { return nil }
	var steps []ProvisionStep
	deps.OnStep = func(s ProvisionStep) { steps = append(steps, s) }
	return deps, &steps
}

func findStep(steps []ProvisionStep, name string) (ProvisionStep, bool) {
	for _, s := range steps {
		if s.Name == name {
			return s, true
		}
	}
	return ProvisionStep{}, false
}

func TestProvisionWarnsUnconnectedRigUnderHTTPCity(t *testing.T) {
	cityPath := t.TempDir()
	// userinfo in a recorded URL must never be echoed.
	writeHTTPScope(t, cityPath, "https://tok:secret@beads.example.test/v0/projects/city1")
	deps, steps := httpCityWarningDeps(t, cityPath)
	rigPath := t.TempDir()

	_, res, err := Provision(deps, ProvisionRequest{Name: "app", Path: rigPath})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	step, ok := findStep(*steps, "http-city-rig-not-connected")
	if !ok || !step.Warn {
		t.Fatalf("steps = %+v, want a http-city-rig-not-connected warning", *steps)
	}
	for _, want := range []string{
		"its own Beads Cloud project",
		"cd " + rigPath + " && bd connect <rig-project-url>",
		"gc rig add " + rigPath,
		"https://beads.example.test/v0/projects/city1",
		"local Dolt store",
	} {
		if !strings.Contains(step.Detail, want) {
			t.Errorf("warning missing %q:\n%s", want, step.Detail)
		}
	}
	if strings.Contains(step.Detail, "secret") {
		t.Fatalf("warning leaked URL userinfo:\n%s", step.Detail)
	}
	found := false
	for _, w := range res.Warnings {
		if w == step.Detail {
			found = true
		}
	}
	if !found {
		t.Fatalf("result warnings %v missing the step", res.Warnings)
	}
	// The warning precedes the store init, so the operator sees it before
	// the local store appears.
	var warnIdx, initIdx = -1, -1
	for i, s := range *steps {
		switch s.Name {
		case "http-city-rig-not-connected":
			warnIdx = i
		case "beads-init":
			initIdx = i
		}
	}
	if initIdx >= 0 && warnIdx > initIdx {
		t.Fatalf("warning at step %d comes after beads-init at %d", warnIdx, initIdx)
	}
}

func TestProvisionNoHTTPCityWarningForDoltCity(t *testing.T) {
	cityPath := t.TempDir()
	deps, steps := httpCityWarningDeps(t, cityPath)

	_, res, err := Provision(deps, ProvisionRequest{Name: "app", Path: t.TempDir()})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if _, ok := findStep(*steps, "http-city-rig-not-connected"); ok {
		t.Fatalf("a Dolt city must not warn: %+v", *steps)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings = %v, want none for a Dolt city", res.Warnings)
	}
}

func TestProvisionNoHTTPCityWarningForConnectedRig(t *testing.T) {
	cityPath := t.TempDir()
	writeHTTPScope(t, cityPath, "https://beads.example.test/v0/projects/city1")
	deps, steps := httpCityWarningDeps(t, cityPath)
	rigPath := t.TempDir()
	writeHTTPScope(t, rigPath, "https://beads.example.test/v0/projects/rig1")
	if err := os.WriteFile(filepath.Join(rigPath, ".beads", "config.yaml"), []byte("issue_prefix: rig\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, _ = Provision(deps, ProvisionRequest{Name: "app", Path: rigPath, Prefix: "rig", Adopt: true})
	if _, ok := findStep(*steps, "http-city-rig-not-connected"); ok {
		t.Fatalf("a connected rig must not warn: %+v", *steps)
	}
}

func TestProvisionHTTPCityWarningWithoutTargetURL(t *testing.T) {
	cityPath := t.TempDir()
	writeHTTPScope(t, cityPath, "")
	deps, steps := httpCityWarningDeps(t, cityPath)

	if _, _, err := Provision(deps, ProvisionRequest{Name: "app", Path: t.TempDir()}); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	step, ok := findStep(*steps, "http-city-rig-not-connected")
	if !ok || !strings.Contains(step.Detail, "bd connect <rig-project-url>") {
		t.Fatalf("steps = %+v, want the warning even without a readable city URL", *steps)
	}
}
