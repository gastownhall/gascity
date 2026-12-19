package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

func runHTTPTokenCommandCheck(t *testing.T) *doctor.CheckResult {
	t.Helper()
	c := &httpTokenCommandCheck{}
	if c.Name() != "http-token-command" {
		t.Fatalf("Name() = %q", c.Name())
	}
	return c.Run(&doctor.CheckContext{})
}

func TestHTTPTokenCommandCheckOKForDocumentedRecipe(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setCloudTokenCommandEnv(t)
	res := runHTTPTokenCommandCheck(t)
	if res.Status != doctor.StatusOK {
		t.Fatalf("status = %v (%s; %v), want OK", res.Status, res.Message, res.Details)
	}
}

func TestHTTPTokenCommandCheckOKWithoutCommand(t *testing.T) {
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", "")
	if res := runHTTPTokenCommandCheck(t); res.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK", res.Status)
	}
}

func TestHTTPTokenCommandCheckWarnsOnUnsetVariable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", testCloudTokenCommand)
	t.Setenv("BEADS_CLOUD_SCOPES", "")
	res := runHTTPTokenCommandCheck(t)
	if res.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning", res.Status)
	}
	if !strings.Contains(strings.Join(res.Details, "\n"), "$BEADS_CLOUD_SCOPES") {
		t.Fatalf("details %v do not name $BEADS_CLOUD_SCOPES", res.Details)
	}
}

func TestHTTPTokenCommandCheckWarnsOnUnforwardableVariable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", `127.0.0.1=curl -H "Authorization: Bearer $BEADS_CLOUD_API_KEY" https://sts.invalid`)
	t.Setenv("BEADS_CLOUD_API_KEY", "sk-test")
	res := runHTTPTokenCommandCheck(t)
	if res.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning", res.Status)
	}
	joined := strings.Join(res.Details, "\n")
	if !strings.Contains(joined, "$BEADS_CLOUD_API_KEY") {
		t.Fatalf("details %v do not name $BEADS_CLOUD_API_KEY", res.Details)
	}
	if strings.Contains(joined+res.Message+res.FixHint, "sk-test") {
		t.Fatal("check output leaks the variable's value")
	}
}

func TestHTTPTokenCommandCheckWarnsOnHomeWhenGCHasNone(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", `127.0.0.1=cat ~/.config/beads/tok`)
	res := runHTTPTokenCommandCheck(t)
	if res.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning", res.Status)
	}
	if !strings.Contains(strings.Join(res.Details, "\n"), "HOME") {
		t.Fatalf("details %v do not mention HOME", res.Details)
	}
}

// Every referenced variable outside the allow-list gets its own warning, even
// when gc has a value for it.
func TestHTTPTokenCommandCheckWarnsOnEveryNonAllowListedVariable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", `127.0.0.1=curl -x "$HTTPS_PROXY" -u "id:$BEADS_CLOUD_KEY" --data-urlencode "scope=$BEADS_CLOUD_SCOPES" https://x; node $NODE_OPTIONS t.js`)
	t.Setenv("HTTPS_PROXY", "http://proxy:3128")
	t.Setenv("BEADS_CLOUD_KEY", "sk-live")
	t.Setenv("NODE_OPTIONS", "--max-old-space-size=64")
	t.Setenv("BEADS_CLOUD_SCOPES", testCloudScopes)
	res := runHTTPTokenCommandCheck(t)
	if res.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning", res.Status)
	}
	joined := strings.Join(res.Details, "\n")
	for _, name := range []string{"$HTTPS_PROXY", "$BEADS_CLOUD_KEY", "$NODE_OPTIONS"} {
		if !strings.Contains(joined, name) {
			t.Errorf("details %v do not name %s", res.Details, name)
		}
	}
	if strings.Contains(joined, "$BEADS_CLOUD_SCOPES") {
		t.Errorf("details %v warn about the forwarded $BEADS_CLOUD_SCOPES", res.Details)
	}
	if len(res.Details) != 3 {
		t.Errorf("details = %v, want exactly 3", res.Details)
	}
}

// The check is registered for a city with an http rig (absolute and relative
// rig paths) and only then.
func TestBuildDoctorChecksRegistersHTTPTokenCommandForHTTPScopesOnly(t *testing.T) {
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_DOLT", "skip")
	old := doctorBeadStorePreflight
	doctorBeadStorePreflight = func(string, func(string) (beads.Store, error)) error { return nil }
	t.Cleanup(func() { doctorBeadStorePreflight = old })
	opts := buildDoctorChecksOpts{SkipCityDoltCheck: true, SkipManagedDoltCheck: true, SkipRigDoltChecks: true}
	has := func(cfg *config.City) bool {
		return doctorCheckIndex(doctorCheckNames(buildDoctorChecks(cityDir, cfg, nil, opts)), "http-token-command") >= 0
	}
	if has(&config.City{Workspace: config.Workspace{Name: "demo"}}) {
		t.Fatal("registered for a city with no http scope")
	}
	rig := filepath.Join(cityDir, "rig1")
	writeHTTPScopeMetadata(t, rig)
	if !has(&config.City{Workspace: config.Workspace{Name: "demo"}, Rigs: []config.Rig{{Name: "rig1", Path: rig}}}) {
		t.Fatal("not registered for an http rig (absolute path)")
	}
	if !has(&config.City{Workspace: config.Workspace{Name: "demo"}, Rigs: []config.Rig{{Name: "rig1", Path: "rig1"}}}) {
		t.Fatal("not registered for an http rig (relative path)")
	}
}
