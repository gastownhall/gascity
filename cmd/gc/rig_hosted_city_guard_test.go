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
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citypresence"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/configedit"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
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
	writeHostedGuardFile(t, filepath.Join(city, ".beads", "config.yaml"), "issue-prefix: \"bdp\"\n")
	return city
}

// stubHostedRigProbe stands in for the read of a connected rig's store with
// the city's credentials: err is what the read answers.
func stubHostedRigProbe(t *testing.T, err error) *int {
	t.Helper()
	calls := 0
	prev := probeHostedRigStore
	probeHostedRigStore = func(string, *config.City, string) error { calls++; return err }
	t.Cleanup(func() { probeHostedRigStore = prev })
	return &calls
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
		"`bd connect <project-url> --expect-project-id <project-id>` in " + shellquote.Quote(rig),
		"`gc rig add " + shellquote.Quote(rig) + " --adopt`",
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
	for _, want := range []string{"is connected to the city's own project", "a rig cannot share it", "`bd disconnect` in " + shellquote.Quote(rig), "Nothing was written"} {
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
	probes := stubHostedRigProbe(t, nil)
	defer func() {
		if *probes != 1 {
			t.Errorf("rig store probes = %d, want 1", *probes)
		}
	}()
	if err := rigAddHostedCityRefusal(city, nil, rig, true); err != nil {
		t.Fatalf("rigAddHostedCityRefusal(rig on its own project) = %v, want nil", err)
	}
}

// bd connect records the project's prefix in .beads/config.yaml; the city's
// own project can mint under a prefix that is not its HQ prefix, and a rig
// adopted under it would take the route for the city's beads.
func TestRigAddHostedCityRefusalRefusesARigMintingTheCitysPrefix(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	stubHostedRigProbe(t, nil)
	writeHostedGuardFile(t, filepath.Join(city, ".beads", "config.yaml"), "issue-prefix: \"bdp\"\n")
	rig := writeConnectedRigDir(t, hostedRigTargetJSON)
	writeHostedGuardFile(t, filepath.Join(rig, ".beads", "config.yaml"), "issue-prefix: \"BDP\"\n")
	err := rigAddHostedCityRefusal(city, nil, rig, true)
	if err == nil || !strings.Contains(err.Error(), `prefix "BDP", the prefix the city's own project mints`) || !strings.Contains(err.Error(), "needs a project with a distinct issue prefix") {
		t.Fatalf("rigAddHostedCityRefusal(rig minting the city project's prefix) = %v, want the prefix refusal", err)
	}
	writeHostedGuardFile(t, filepath.Join(rig, ".beads", "config.yaml"), "issue-prefix: \"bdp-\"\n")
	if err := rigAddHostedCityRefusal(city, nil, rig, true); err == nil || !strings.Contains(err.Error(), "the prefix the city's own project mints") {
		t.Fatalf("rigAddHostedCityRefusal(rig minting %q) = %v, want the prefix refusal (bd ignores one trailing '-')", "bdp-", err)
	}
	writeHostedGuardFile(t, filepath.Join(rig, ".beads", "config.yaml"), "issue-prefix: \"hw\"\n")
	if err := rigAddHostedCityRefusal(city, nil, rig, true); err != nil {
		t.Fatalf("rigAddHostedCityRefusal(rig with a prefix of its own) = %v, want nil", err)
	}
	// A store-less rig's refusal names the prefix its project must avoid.
	err = rigAddHostedCityRefusal(city, nil, filepath.Join(t.TempDir(), "bare"), false)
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
	err := rigAddHostedCityRefusal(city, nil, rig, true)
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
		if err := rigAddHostedCityRefusal(city, nil, plainRig, true); err != nil {
			t.Errorf("%s city, plain rig: rigAddHostedCityRefusal = %v, want nil", name, err)
		}
		if err := rigAddHostedCityRefusal(city, nil, connectedRig, true); err != nil {
			t.Errorf("%s city, bd connect'ed rig: rigAddHostedCityRefusal = %v, want nil", name, err)
		}
		if err := rigCreateHostedCityRefusal(city); err != nil {
			t.Errorf("%s city: rigCreateHostedCityRefusal = %v, want nil", name, err)
		}
	}
	hosted := writeHostedCityForRigAdd(t)
	if err := rigAddHostedCityRefusal(hosted, nil, hosted, true); err != nil {
		t.Errorf("rig at the hosted city's own directory: rigAddHostedCityRefusal = %v, want nil", err)
	}
}

// The http backend counts as a library extension only once registered, as
// gc's startup does before any command runs (registerHTTPBackend). The hosted
// fixtures register it (writeConnectedLibraryHTTPCity); without that the guard
// would be a silent no-op, so this pins that the fixture's city is seen.
func TestRigAddHostedCityRefusalSeesTheRegisteredHTTPBackend(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	if err := rigAddHostedCityRefusal(city, nil, filepath.Join(t.TempDir(), "rig"), false); err == nil {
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
		err := rigAddHostedCityRefusal(city, nil, rig, true)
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

// F1: a connected rig whose store cannot be read with the city's credentials
// (a key from another organization, missing scopes, an unreachable project)
// would fail every census read, so the adopt is refused and writes nothing.
func TestDoRigAddHostedCityRefusesARigStoreTheCityCannotRead(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	rig := writeConnectedRigDir(t, hostedRigTargetJSON)
	stubHostedRigProbe(t, errors.New("403 Forbidden: key not authorized for project prj_rig"))
	cityBefore, rigBefore := snapshotHostedGuardTree(t, city), snapshotHostedGuardTree(t, rig)

	var stdout, stderr bytes.Buffer
	code := doRigAdd(fsys.OSFS{}, city, rig, nil, "", "", "", false, true, &stdout, &stderr, withAllowEphemeralPath(true))
	if code == 0 {
		t.Fatalf("gc rig add --adopt of an unreadable rig store succeeded; stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	for _, want := range []string{"cannot be read with this city's credentials", "403 Forbidden", "one [host:port] section of your credentials file", "`bd auth status", "Nothing was written"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("refusal is missing %q:\n%s", want, stderr.String())
		}
	}
	requireHostedGuardTreeUnchanged(t, "city", cityBefore, snapshotHostedGuardTree(t, city))
	requireHostedGuardTreeUnchanged(t, "rig", rigBefore, snapshotHostedGuardTree(t, rig))
}

// F2: a prefix gc cannot see on either side refuses, rather than letting the
// adopt take the store's prefix uncompared.
func TestRigAddHostedCityRefusalRefusesAnUnknownPrefix(t *testing.T) {
	stubHostedRigProbe(t, nil)
	city := writeHostedCityForRigAdd(t)
	rig := writeConnectedRigDir(t, hostedRigTargetJSON)
	if err := os.Remove(filepath.Join(rig, ".beads", "config.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := rigAddHostedCityRefusal(city, nil, rig, true); err == nil || !strings.Contains(err.Error(), "records no issue prefix") || !strings.Contains(err.Error(), "beads:config.read") {
		t.Fatalf("rig with no recorded prefix: rigAddHostedCityRefusal = %v, want the unknown-prefix refusal", err)
	}
	city = writeHostedCityForRigAdd(t)
	if err := os.Remove(filepath.Join(city, ".beads", "config.yaml")); err != nil {
		t.Fatal(err)
	}
	rig = writeConnectedRigDir(t, hostedRigTargetJSON)
	if err := rigAddHostedCityRefusal(city, nil, rig, true); err == nil || !strings.Contains(err.Error(), "the city's .beads/config.yaml records no issue prefix") {
		t.Fatalf("city with no recorded prefix: rigAddHostedCityRefusal = %v, want the unknown city prefix refusal", err)
	}
}

// F7/F8: a sidecar bd cannot load is refused, and no refusal prints a url's
// userinfo.
func TestRigAddHostedCityRefusalRefusesSidecarsBdCannotLoad(t *testing.T) {
	stubHostedRigProbe(t, nil)
	city := writeHostedCityForRigAdd(t)
	for name, target := range map[string]string{
		"userinfo":       `{"url":"https://user:s3cret-token@beads.example.test/beads/api/v0/projects/prj_rig","expect_project_id":"prj_rig"}`,
		"not http":       `{"url":"ftp://beads.example.test/p","expect_project_id":"prj_rig"}`,
		"no host":        `{"url":"https:///p","expect_project_id":"prj_rig"}`,
		"v0 not offered": `{"url":"https://beads.example.test/beads/api/v0/projects/prj_rig","expect_project_id":"prj_rig","v0_not_offered":true}`,
	} {
		rig := writeConnectedRigDir(t, target)
		err := rigAddHostedCityRefusal(city, nil, rig, true)
		if err == nil || !strings.Contains(err.Error(), "is not one bd can load") {
			t.Errorf("%s: rigAddHostedCityRefusal = %v, want the unloadable-sidecar refusal", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: refusal prints the url's userinfo: %v", name, err)
		}
	}
	if got := (scopeHTTPTarget{URL: "https://user:s3cret@h.example/p"}).displayURL(); strings.Contains(got, "s3cret") || strings.Contains(got, "user") {
		t.Errorf("displayURL kept userinfo: %q", got)
	}
}

// F11: the remedies fit the case: a registered rig is removed first, and a
// connected rig added without --adopt is told to adopt it (not to remove .beads).
func TestRigAddHostedCityRefusalRemediesFitTheCase(t *testing.T) {
	stubHostedRigProbe(t, nil)
	city := writeHostedCityForRigAdd(t)
	bare := filepath.Join(t.TempDir(), "hello world")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{Rigs: []config.Rig{{Name: "hello-world", Path: bare}}}
	err := rigAddHostedCityRefusal(city, cfg, bare, false)
	if err == nil || !strings.Contains(err.Error(), "run `gc rig remove 'hello-world'`, then create a project") {
		t.Errorf("re-add of a registered store-less rig: refusal = %v, want it to name gc rig remove first", err)
	}
	if err == nil || !strings.Contains(err.Error(), "'"+bare+"'") {
		t.Errorf("refusal does not shell-quote the path %q: %v", bare, err)
	}
	connected := writeConnectedRigDir(t, hostedRigTargetJSON)
	err = rigAddHostedCityRefusal(city, nil, connected, false)
	if err == nil || !strings.Contains(err.Error(), "--adopt` to register it") || strings.Contains(err.Error(), "remove") {
		t.Errorf("connected rig without --adopt: refusal = %v, want the --adopt remedy", err)
	}
}

// A rig directory whose own store is local (dolt or embedded metadata) is
// refused even when it also carries a valid sidecar for another project: the
// city takes only rigs whose metadata selects a hosted project.
func TestRigAddHostedCityRefusalRefusesALocalStoreWithAStraySidecar(t *testing.T) {
	stubHostedRigProbe(t, nil)
	city := writeHostedCityForRigAdd(t)
	for name, metadata := range map[string]string{
		"dolt":     `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hw"}`,
		"embedded": `{"database":"dolt","backend":"dolt","dolt_mode":"embedded"}`,
	} {
		rig := writeConnectedRigDir(t, hostedRigTargetJSON)
		writeHostedGuardFile(t, filepath.Join(rig, ".beads", "metadata.json"), metadata)
		err := rigAddHostedCityRefusal(city, nil, rig, true)
		if err == nil || !strings.Contains(err.Error(), "is not connected to one") || !strings.Contains(err.Error(), "takes only rigs on hosted projects") {
			t.Errorf("%s store with a stray sidecar: rigAddHostedCityRefusal = %v, want the not-connected refusal", name, err)
		}
	}
}

// F1 through the real seam: the rig's store is opened with the presence
// check's opener, and a store that will not open refuses the adopt.
func TestRigAddHostedCityRefusalRefusesWhenTheRigStoreWillNotOpen(t *testing.T) {
	city := writeHostedCityForRigAdd(t)
	rig := writeConnectedRigDir(t, hostedRigTargetJSON)
	prev := openPresenceCheckStore
	opened := ""
	openPresenceCheckStore = func(string, *config.City) presenceCheckOpener {
		return func(root string) (citypresence.Lister, func(), error) {
			opened = root
			return nil, func() {}, errors.New("401 Unauthorized: token not valid for project prj_rig")
		}
	}
	t.Cleanup(func() { openPresenceCheckStore = prev })
	err := rigAddHostedCityRefusal(city, nil, rig, true)
	if err == nil || !strings.Contains(err.Error(), "opening its bead store: 401 Unauthorized") || !strings.Contains(err.Error(), "cannot be read with this city's credentials") {
		t.Fatalf("rig store that will not open: rigAddHostedCityRefusal = %v, want the unreadable-store refusal", err)
	}
	if !samePath(opened, rig) {
		t.Fatalf("opened %q, want the rig's own scope %q", opened, rig)
	}
	// And a store that opens but cannot be read.
	openPresenceCheckStore = func(string, *config.City) presenceCheckOpener {
		return func(string) (citypresence.Lister, func(), error) {
			return &toggleListFailStore{Store: beads.NewMemStore(), fail: true}, func() {}, nil
		}
	}
	if err := rigAddHostedCityRefusal(city, nil, rig, true); err == nil || !strings.Contains(err.Error(), "reading its bead store") {
		t.Fatalf("rig store that opens but cannot be read: rigAddHostedCityRefusal = %v, want the unreadable-store refusal", err)
	}
	// A store that opens and reads passes.
	openPresenceCheckStore = func(string, *config.City) presenceCheckOpener {
		return func(string) (citypresence.Lister, func(), error) { return beads.NewMemStore(), func() {}, nil }
	}
	if err := rigAddHostedCityRefusal(city, nil, rig, true); err != nil {
		t.Fatalf("readable rig store: rigAddHostedCityRefusal = %v, want nil", err)
	}
}

// F2 end to end: the rig's config.yaml records no prefix, and its store would
// report the city project's prefix. The adopt is refused at the guard, before
// the store's prefix is read or anything is written.
func TestDoRigAddHostedCityRefusesAnUnrecordedPrefixBeforeAdopting(t *testing.T) {
	stubHostedRigProbe(t, nil)
	city := writeHostedCityForRigAdd(t)
	rig := writeConnectedRigDir(t, hostedRigTargetJSON)
	if err := os.Remove(filepath.Join(rig, ".beads", "config.yaml")); err != nil {
		t.Fatal(err)
	}
	reads := 0
	prev := rigAdoptStorePrefix
	rigAdoptStorePrefix = func(string, string) (string, error) { reads++; return "bdp", nil }
	t.Cleanup(func() { rigAdoptStorePrefix = prev })
	cityBefore, rigBefore := snapshotHostedGuardTree(t, city), snapshotHostedGuardTree(t, rig)

	var stdout, stderr bytes.Buffer
	code := doRigAdd(fsys.OSFS{}, city, rig, nil, "", "", "", false, true, &stdout, &stderr, withAllowEphemeralPath(true))
	if code == 0 {
		t.Fatalf("gc rig add --adopt of a rig whose store mints the city's prefix succeeded; stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "records no issue prefix") {
		t.Errorf("refusal is not the unknown-prefix one:\n%s", stderr.String())
	}
	if reads != 0 {
		t.Errorf("the store's prefix was read %d time(s) before the refusal", reads)
	}
	requireHostedGuardTreeUnchanged(t, "city", cityBefore, snapshotHostedGuardTree(t, city))
	requireHostedGuardTreeUnchanged(t, "rig", rigBefore, snapshotHostedGuardTree(t, rig))
}

// The supported path, offline: a directory `bd connect`ed to a hosted project
// of its own, with a prefix of its own and readable with the city's
// credentials, is adopted, and the folder bd connect wrote is left as it was.
func TestDoRigAddHostedCityAdoptsARigOnItsOwnProject(t *testing.T) {
	stubHostedRigProbe(t, nil)
	city := writeHostedCityForRigAdd(t)
	rig := writeConnectedRigDir(t, hostedRigTargetJSON)
	before := map[string]string{}
	for _, name := range []string{"metadata.json", "http_target.json", "config.yaml"} {
		data, err := os.ReadFile(filepath.Join(rig, ".beads", name))
		if err != nil {
			t.Fatal(err)
		}
		before[name] = string(data)
	}

	var stdout, stderr bytes.Buffer
	code := doRigAdd(fsys.OSFS{}, city, rig, nil, "", "", "", false, true, &stdout, &stderr, withAllowEphemeralPath(true))
	if code != 0 {
		t.Fatalf("gc rig add --adopt of a rig on its own hosted project = %d; stdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Rig added.") || !strings.Contains(stdout.String(), "Adopted existing beads database") {
		t.Errorf("stdout does not report the adopt:\n%s", stdout.String())
	}
	cityToml, err := os.ReadFile(filepath.Join(city, "city.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cityToml), `name = "hello-world"`) || !strings.Contains(string(cityToml), `prefix = "hw"`) {
		t.Errorf("city.toml does not register the rig with its project's prefix:\n%s", cityToml)
	}
	for name, want := range before {
		got, err := os.ReadFile(filepath.Join(rig, ".beads", name))
		if err != nil || string(got) != want {
			t.Errorf(".beads/%s changed by the adopt: %q (err %v), want %q", name, got, err, want)
		}
	}
}

// A connected rig whose project mints a prefix the city's HQ prefix or another
// registered rig already holds is refused with the hosted remedy: a hosted
// project's prefix cannot be renamed, so the remedy never names bd
// rename-prefix. A re-add of the rig itself keeps its own prefix.
func TestRigAddHostedCityRefusalRefusesAPrefixAnotherRigOrHQHolds(t *testing.T) {
	stubHostedRigProbe(t, nil)
	city := writeHostedCityForRigAdd(t)
	first := writeConnectedRigDir(t, `{"url":"https://beads.example.test/beads/api/v0/projects/prj_first","expect_project_id":"prj_first"}`)
	cfg := &config.City{Workspace: config.Workspace{Name: "http-city"}, Rigs: []config.Rig{{Name: "first", Path: first, Prefix: "hw"}}}
	second := writeConnectedRigDir(t, hostedRigTargetJSON)
	err := rigAddHostedCityRefusal(city, cfg, second, true)
	if err == nil || !strings.Contains(err.Error(), `which rig "first" already holds`) || strings.Contains(err.Error(), "rename-prefix") {
		t.Fatalf("rig minting another rig's prefix: rigAddHostedCityRefusal = %v, want the hosted refusal naming the rig and no rename-prefix", err)
	}
	hq := strings.TrimSpace(config.EffectiveHQPrefix(cfg))
	writeHostedGuardFile(t, filepath.Join(second, ".beads", "config.yaml"), "issue-prefix: \""+hq+"\"\n")
	err = rigAddHostedCityRefusal(city, cfg, second, true)
	if err == nil || !strings.Contains(err.Error(), "the city (its HQ prefix)") || strings.Contains(err.Error(), "rename-prefix") {
		t.Fatalf("rig minting the HQ prefix %q: rigAddHostedCityRefusal = %v, want the hosted refusal naming the city and no rename-prefix", hq, err)
	}
	if err := rigAddHostedCityRefusal(city, cfg, first, true); err != nil {
		t.Fatalf("re-add of the registered rig itself: rigAddHostedCityRefusal = %v, want nil", err)
	}
}
