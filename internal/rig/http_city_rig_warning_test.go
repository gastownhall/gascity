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

const httpCityWarningStep = "http-city-rig-not-connected"

func findHTTPCityWarning(steps []ProvisionStep) (ProvisionStep, bool) {
	for _, s := range steps {
		if s.Name == httpCityWarningStep {
			return s, true
		}
	}
	return ProvisionStep{}, false
}

func TestProvisionWarnsUnconnectedRigUnderHTTPCity(t *testing.T) {
	cityPath := t.TempDir()
	// userinfo in a recorded URL must never be echoed.
	writeHTTPScope(t, cityPath, "https://tok:secret@beads.example.test/v0/projects/city1?token=qsecret#fragsecret")
	deps, steps := httpCityWarningDeps(t, cityPath)
	rigPath := t.TempDir()

	_, res, err := Provision(deps, ProvisionRequest{Name: "app", Path: rigPath})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	step, ok := findHTTPCityWarning(*steps)
	if !ok || !step.Warn {
		t.Fatalf("steps = %+v, want a http-city-rig-not-connected warning", *steps)
	}
	for _, want := range []string{
		"its own Beads Cloud project",
		"gc rig remove app\n",
		"cd " + rigPath + " && bd connect --force <rig-project-url>\n",
		"gc rig add " + rigPath + "\n",
		"https://beads.example.test/v0/projects/city1",
		"local Dolt store",
	} {
		if !strings.Contains(step.Detail, want) {
			t.Errorf("warning missing %q:\n%s", want, step.Detail)
		}
	}
	for _, leak := range []string{"secret", "?", "#"} {
		if strings.Contains(step.Detail, leak) {
			t.Fatalf("warning leaked URL userinfo, query or fragment (%q):\n%s", leak, step.Detail)
		}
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
	warnIdx, initIdx := -1, -1
	for i, s := range *steps {
		switch s.Name {
		case httpCityWarningStep:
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
	if _, ok := findHTTPCityWarning(*steps); ok {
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
	if _, ok := findHTTPCityWarning(*steps); ok {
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
	step, ok := findHTTPCityWarning(*steps)
	if !ok || !strings.Contains(step.Detail, "bd connect --force <rig-project-url>") {
		t.Fatalf("steps = %+v, want the warning even without a readable city URL", *steps)
	}
}

func TestHTTPScopeTargetURLKeepsOnlyHTTPSchemeHostPath(t *testing.T) {
	deps, _ := httpCityWarningDeps(t, t.TempDir())
	for raw, want := range map[string]string{
		"https://u:p@beads.example.test/v0/p1?k=v#f": "https://beads.example.test/v0/p1",
		"http://127.0.0.1:8080":                      "http://127.0.0.1:8080",
		"file:///etc/passwd":                         "",
		"javascript://host/x":                        "",
		"ftp://beads.example.test/p":                 "",
		"not a url":                                  "",
	} {
		dir := t.TempDir()
		writeHTTPScope(t, dir, raw)
		if got := httpScopeTargetURL(deps.FS, dir); got != want {
			t.Errorf("httpScopeTargetURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

// A re-add of a rig that is already registered never warns: the operator has
// already been told, and a re-add creates no new store.
func TestProvisionNoHTTPCityWarningOnReAdd(t *testing.T) {
	cityPath := t.TempDir()
	writeHTTPScope(t, cityPath, "https://beads.example.test/v0/projects/city1")
	deps, steps := httpCityWarningDeps(t, cityPath)
	rigPath := t.TempDir()
	deps.Cfg = &config.City{Rigs: []config.Rig{{Name: "app", Path: rigPath, Prefix: "ap"}}}

	if _, _, err := Provision(deps, ProvisionRequest{Name: "app", Path: rigPath}); err != nil {
		t.Fatalf("Provision re-add: %v", err)
	}
	if _, ok := findHTTPCityWarning(*steps); ok {
		t.Fatalf("a re-add must not warn: %+v", *steps)
	}
	if _, ok := findStepNamed(*steps, "banner", "Re-initializing rig 'app'"); !ok {
		t.Fatalf("steps = %+v, want the re-add path", *steps)
	}
}

func findStepNamed(steps []ProvisionStep, name, detail string) (ProvisionStep, bool) {
	for _, s := range steps {
		if s.Name == name && strings.Contains(s.Detail, detail) {
			return s, true
		}
	}
	return ProvisionStep{}, false
}
