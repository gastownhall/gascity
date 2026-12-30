package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/configedit"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/runtime"
)

// A rig added to a city whose work store is a hosted project (Beads Cloud, a
// `bd connect`ed folder) got no store: gc printed "Rig added.", the rig's
// census failed with "no beads database found", and slinging to it failed.
// These tests pin the refusal that replaces that trap: such a rig must be
// connected to a hosted project of its own, and gc writes nothing otherwise.

const (
	hostedCityTargetJSON = `{"url":"https://beads.example.test/beads/api/v0/projects/prj_city","expect_project_id":"prj_city","api":"v0"}`
	hostedRigTargetJSON  = `{"url":"https://beads.example.test/beads/api/v0/projects/prj_rig","expect_project_id":"prj_rig","api":"v0"}`
)

// writeHostedCityForRigAdd lays out a connected city the way `bd connect` and
// gc init leave one: http metadata, and an http_target.json in bd's own shape
// (url plus expect_project_id).
func writeHostedCityForRigAdd(t *testing.T) string {
	t.Helper()
	city, _ := writeConnectedLibraryHTTPCity(t, "")
	writeHostedGuardFile(t, filepath.Join(city, ".beads", "http_target.json"), hostedCityTargetJSON)
	return city
}

// writeConnectedRigDir lays out a rig directory `bd connect` connected to the
// project target names.
func writeConnectedRigDir(t *testing.T, target string) string {
	t.Helper()
	rig := filepath.Join(t.TempDir(), "hello-world")
	writeHostedGuardFile(t, filepath.Join(rig, ".beads", "metadata.json"), libraryHTTPCityMetadata)
	writeHostedGuardFile(t, filepath.Join(rig, ".beads", "http_target.json"), target)
	writeHostedGuardFile(t, filepath.Join(rig, ".beads", "config.yaml"), "issue-prefix: \"hw\"\n")
	return rig
}

func writeHostedGuardFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// snapshotHostedGuardTree records every directory and regular file under root,
// with each file's content.
func snapshotHostedGuardTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			files[path+string(filepath.Separator)] = ""
			return nil
		}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[path] = string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func requireHostedGuardTreeUnchanged(t *testing.T, label string, before, after map[string]string) {
	t.Helper()
	for path, content := range after {
		old, ok := before[path]
		switch {
		case !ok:
			t.Errorf("%s: %s was created by a refused rig add", label, path)
		case old != content:
			t.Errorf("%s: %s changed in a refused rig add", label, path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			t.Errorf("%s: %s was removed by a refused rig add", label, path)
		}
	}
}

func TestDoRigAddHostedCityRefusesRigWithNoProjectOfItsOwn(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	rig := filepath.Join(t.TempDir(), "hello-world")
	if err := os.MkdirAll(rig, 0o755); err != nil {
		t.Fatal(err)
	}
	cityBefore, rigBefore := snapshotHostedGuardTree(t, city), snapshotHostedGuardTree(t, rig)

	var stdout, stderr bytes.Buffer
	code := doRigAdd(fsys.OSFS{}, city, rig, nil, "", "", "", false, false, &stdout, &stderr, withAllowEphemeralPath(true))
	if code == 0 {
		t.Fatalf("gc rig add on a hosted city with no connected rig store succeeded; stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	msg := stderr.String()
	for _, want := range []string{
		"this city's work store is the hosted project prj_city",
		"a rig needs a hosted project of its own",
		rig + " is not connected to one",
		"`bd connect <project-url> --expect-project-id <project-id>` in " + rig,
		"`gc rig add " + rig + " --adopt`",
		"Nothing was written",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal is missing %q:\n%s", want, msg)
		}
	}
	if strings.Contains(stdout.String(), "Rig added") {
		t.Errorf("a refused add printed success:\n%s", stdout.String())
	}
	requireHostedGuardTreeUnchanged(t, "city", cityBefore, snapshotHostedGuardTree(t, city))
	requireHostedGuardTreeUnchanged(t, "rig", rigBefore, snapshotHostedGuardTree(t, rig))
}

// A rig cannot share the city's own project, even with --adopt: both scopes
// would read every bead in it.
func TestDoRigAddHostedCityRefusesAdoptOfTheCitysOwnProject(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	// The same project, spelled with an upper-case host and a trailing slash.
	rig := writeConnectedRigDir(t, `{"url":"https://BEADS.example.test:443/beads/api/v0/projects/prj_city/","expect_project_id":"prj_city"}`)
	cityBefore, rigBefore := snapshotHostedGuardTree(t, city), snapshotHostedGuardTree(t, rig)

	var stdout, stderr bytes.Buffer
	code := doRigAdd(fsys.OSFS{}, city, rig, nil, "", "", "", false, true, &stdout, &stderr, withAllowEphemeralPath(true))
	if code == 0 {
		t.Fatalf("gc rig add --adopt of a rig on the city's own project succeeded; stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	msg := stderr.String()
	for _, want := range []string{"is connected to the city's own project", "a rig cannot share it", "`bd disconnect` in " + rig, "Nothing was written"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal is missing %q:\n%s", want, msg)
		}
	}
	requireHostedGuardTreeUnchanged(t, "city", cityBefore, snapshotHostedGuardTree(t, city))
	requireHostedGuardTreeUnchanged(t, "rig", rigBefore, snapshotHostedGuardTree(t, rig))
}

func TestRigAddHostedCityRefusalAllowsARigOnItsOwnProject(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	rig := writeConnectedRigDir(t, hostedRigTargetJSON)
	if err := rigAddHostedCityRefusal(city, rig); err != nil {
		t.Fatalf("rigAddHostedCityRefusal(rig on its own project) = %v, want nil", err)
	}
}

// bd connect records the project's prefix in .beads/config.yaml; the city's
// own project can mint under a prefix that is not its HQ prefix, and a rig
// adopted under it would take the route for the city's beads.
func TestRigAddHostedCityRefusalRefusesARigMintingTheCitysPrefix(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	writeHostedGuardFile(t, filepath.Join(city, ".beads", "config.yaml"), "issue-prefix: \"bdp\"\n")
	rig := writeConnectedRigDir(t, hostedRigTargetJSON)
	writeHostedGuardFile(t, filepath.Join(rig, ".beads", "config.yaml"), "issue-prefix: \"BDP\"\n")
	err := rigAddHostedCityRefusal(city, rig)
	if err == nil || !strings.Contains(err.Error(), `prefix "BDP", the prefix the city's own project mints`) || !strings.Contains(err.Error(), "needs a project with a distinct issue prefix") {
		t.Fatalf("rigAddHostedCityRefusal(rig minting the city project's prefix) = %v, want the prefix refusal", err)
	}
	writeHostedGuardFile(t, filepath.Join(rig, ".beads", "config.yaml"), "issue-prefix: \"hw\"\n")
	if err := rigAddHostedCityRefusal(city, rig); err != nil {
		t.Fatalf("rigAddHostedCityRefusal(rig with a prefix of its own) = %v, want nil", err)
	}
	// A store-less rig's refusal names the prefix its project must avoid.
	err = rigAddHostedCityRefusal(city, filepath.Join(t.TempDir(), "bare"))
	if err == nil || !strings.Contains(err.Error(), `whose issue prefix is not "bdp", the city project's`) {
		t.Fatalf("rigAddHostedCityRefusal(store-less rig) = %v, want the refusal naming the city project's prefix", err)
	}
}

func TestRigAddHostedCityRefusalRefusesAConnectedRigWithNoTarget(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	rig := writeConnectedRigDir(t, hostedRigTargetJSON)
	if err := os.Remove(filepath.Join(rig, ".beads", "http_target.json")); err != nil {
		t.Fatal(err)
	}
	err := rigAddHostedCityRefusal(city, rig)
	if err == nil || !strings.Contains(err.Error(), "no readable .beads/http_target.json") {
		t.Fatalf("rigAddHostedCityRefusal(connected rig, no target) = %v, want the missing-target refusal", err)
	}
}

// The guard must never refuse a city whose work store is not a hosted
// project: local managed, external, proxied, embedded and doltlite stores, a
// file or exec city with no .beads of its own, a hosted-Beads city whose store
// is a storage binding (its rigs inherit the binding), and a split city with
// local work. A `bd connect`ed rig under such a city is left to rig add's own
// guards too, and so is a rig at a hosted city's own directory.
func TestRigAddHostedCityRefusalNeverRefusesOtherCities(t *testing.T) {
	registerLibraryBackendForTest(t, "http")
	for name, metadata := range map[string]string{
		"no .beads (file or exec city)":           "",
		"managed or external dolt":                `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"gc"}`,
		"proxied dolt":                            `{"database":"dolt","backend":"dolt","dolt_mode":"proxied-server","dolt_database":"gc"}`,
		"embedded dolt":                           `{"database":"dolt","backend":"dolt","dolt_mode":"embedded"}`,
		"doltlite":                                `{"backend":"doltlite","dolt_mode":"proxied-server"}`,
		"hosted-Beads storage binding (postgres)": `{"backend":"postgres","storage_endpoint":"opaque-remote","storage_database":"work","dolt_mode":"server"}`,
		"http with a storage binding":             `{"backend":"http","storage_endpoint":"opaque-remote","storage_database":"work"}`,
	} {
		city := t.TempDir()
		if metadata != "" {
			writeHostedGuardFile(t, filepath.Join(city, ".beads", "metadata.json"), metadata)
		}
		plainRig := filepath.Join(t.TempDir(), "rig")
		connectedRig := writeConnectedRigDir(t, hostedRigTargetJSON)
		if err := rigAddHostedCityRefusal(city, plainRig); err != nil {
			t.Errorf("%s city, plain rig: rigAddHostedCityRefusal = %v, want nil", name, err)
		}
		if err := rigAddHostedCityRefusal(city, connectedRig); err != nil {
			t.Errorf("%s city, bd connect'ed rig: rigAddHostedCityRefusal = %v, want nil", name, err)
		}
		if err := rigCreateHostedCityRefusal(city); err != nil {
			t.Errorf("%s city: rigCreateHostedCityRefusal = %v, want nil", name, err)
		}
	}
	hosted := writeHostedCityForRigAdd(t)
	if err := rigAddHostedCityRefusal(hosted, hosted); err != nil {
		t.Errorf("rig at the hosted city's own directory: rigAddHostedCityRefusal = %v, want nil", err)
	}
}

// The http backend counts as a library extension only once registered, as
// gc's startup does before any command runs (registerHTTPBackend). The hosted
// fixtures register it (writeConnectedLibraryHTTPCity); without that the guard
// would be a silent no-op, so this pins that the fixture's city is seen.
func TestRigAddHostedCityRefusalSeesTheRegisteredHTTPBackend(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	if err := rigAddHostedCityRefusal(city, filepath.Join(t.TempDir(), "rig")); err == nil {
		t.Fatal("rigAddHostedCityRefusal on a hosted city with http registered = nil, want a refusal")
	}
}

func TestRigAddHostedCityRefusalRefusesWhenTheCitysTargetCannotBeRead(t *testing.T) {
	for name, target := range map[string]string{"missing": "", "malformed": "{", "no url": `{"expect_project_id":"prj_city"}`} {
		city := writeHostedCityForRigAdd(t)
		path := filepath.Join(city, ".beads", "http_target.json")
		if target == "" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		} else {
			writeHostedGuardFile(t, path, target)
		}
		rig := writeConnectedRigDir(t, hostedRigTargetJSON)
		err := rigAddHostedCityRefusal(city, rig)
		if err == nil || !strings.Contains(err.Error(), "the city's .beads/http_target.json cannot be read") {
			t.Errorf("%s city target: rigAddHostedCityRefusal = %v, want the unreadable-target refusal", name, err)
		}
	}
}

// The API cannot adopt, so on a hosted city every API rig create is refused as
// a validation error (400, not 500) whose remedy names the operator's path.
func TestRigCreateHostedCityRefusalIsAValidationError(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	err := rigCreateHostedCityRefusal(city)
	if !errors.Is(err, configedit.ErrValidation) {
		t.Fatalf("rigCreateHostedCityRefusal = %v, want configedit.ErrValidation", err)
	}
	for _, want := range []string{"the hosted project prj_city", "a rig created through the API cannot be given", "on the city's machine", "`gc rig add <dir> --adopt`"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("API refusal is missing %q:\n%v", want, err)
		}
	}
}

// The synchronous API create runs rig.Provision with the API's refusal.
func TestCreateRigHostedCityRefusesAsAValidationError(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	cs := newControllerState(context.Background(), &config.City{Workspace: config.Workspace{Name: "http-city"}},
		runtime.NewFake(), events.NewFake(), "http-city", city)
	// Snapshot after the controller state, which lays down its own scripts.
	cityBefore := snapshotHostedGuardTree(t, city)
	err := cs.CreateRig(config.Rig{Name: "app", Path: "rigs/app"})
	if !errors.Is(err, configedit.ErrValidation) || !strings.Contains(err.Error(), "a rig created through the API cannot be given") {
		t.Fatalf("CreateRig on a hosted city = %v, want the API hosted-city validation refusal", err)
	}
	requireHostedGuardTreeUnchanged(t, "city", cityBefore, snapshotHostedGuardTree(t, city))
}

// The async git_url create clones before it provisions; on a hosted city it
// must refuse before the manifest and the clone, so nothing is fetched,
// created or left to tear down.
func TestProvisionRigFromGitHostedCityRefusesBeforeTheClone(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	cs := newControllerState(context.Background(), &config.City{Workspace: config.Workspace{Name: "http-city"}},
		runtime.NewFake(), events.NewFake(), "http-city", city)
	// Snapshot after the controller state, which lays down its own scripts.
	cityBefore := snapshotHostedGuardTree(t, city)

	cloned := 0
	origClone := rigCloneGit
	rigCloneGit = func(context.Context, string, string, git.CloneOptions) error { cloned++; return nil }
	t.Cleanup(func() { rigCloneGit = origClone })
	manifested := 0
	onManifest := func(api.RigProvisionManifest) error { manifested++; return nil }

	_, err := cs.ProvisionRigFromGit(context.Background(), config.Rig{Name: "app"}, "https://github.com/example/repo.git", nil, onManifest)
	if !errors.Is(err, configedit.ErrValidation) || !strings.Contains(err.Error(), "a rig created through the API cannot be given") {
		t.Fatalf("ProvisionRigFromGit on a hosted city = %v, want the API hosted-city validation refusal", err)
	}
	if cloned != 0 || manifested != 0 {
		t.Fatalf("ProvisionRigFromGit on a hosted city cloned %d and manifested %d time(s), want neither", cloned, manifested)
	}
	requireHostedGuardTreeUnchanged(t, "city", cityBefore, snapshotHostedGuardTree(t, city))
}

func TestScopeHTTPTargetSameProject(t *testing.T) {
	city := scopeHTTPTarget{URL: "https://beads.example.test/beads/api/v0/projects/prj_city", ProjectID: "prj_city"}
	for _, tc := range []struct {
		name  string
		other scopeHTTPTarget
		want  bool
	}{
		{"same", city, true},
		{"same project id, other url", scopeHTTPTarget{URL: "https://alias.example.test/p", ProjectID: "prj_city"}, true},
		{"same url spelled differently, no project id", scopeHTTPTarget{URL: "HTTPS://Beads.Example.Test:443/beads/api/v0/projects/prj_city/"}, true},
		{"other project", scopeHTTPTarget{URL: "https://beads.example.test/beads/api/v0/projects/prj_rig", ProjectID: "prj_rig"}, false},
		{"other port", scopeHTTPTarget{URL: "https://beads.example.test:8443/beads/api/v0/projects/prj_city", ProjectID: "prj_other"}, false},
		{"same url, both pin other ids", scopeHTTPTarget{URL: city.URL, ProjectID: "prj_other"}, false},
		{"other url, one pins no id", scopeHTTPTarget{URL: "https://beads.example.test/beads/api/v0/projects/prj_rig"}, false},
	} {
		if got := tc.other.sameProject(city); got != tc.want {
			t.Errorf("%s: sameProject = %v, want %v", tc.name, got, tc.want)
		}
	}
}
