package main

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	bdpack "github.com/gastownhall/gascity/examples/bd"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/processenv"
)

// TestGCBdChildEnvsNeverCarryABDRemoteSelector is the census over gc's bd
// child environment builders for bd's ambient remote selector (beads 1.5,
// BD_REMOTE): an operator who exported BD_REMOTE for their own shell before
// `gc start` must not have gc's store, lifecycle, probe and order bd calls
// sent to that remote instead of the scope's own store. Agent sessions start
// with it pinned empty.
func TestGCBdChildEnvsNeverCarryABDRemoteSelector(t *testing.T) {
	t.Setenv("BD_REMOTE", "work")
	cityDir, rigDir := writeAllowSchemaBehindMigrateCity(t, "[beads]\nprovider = \"bd\"\n")

	builders := []struct {
		name  string
		build func(t *testing.T) []string
	}{
		{name: "mergeRuntimeEnv over the process env", build: func(*testing.T) []string {
			return mergeRuntimeEnv(os.Environ(), map[string]string{"BEADS_DIR": filepath.Join(cityDir, ".beads")})
		}},
		{name: "mergeRuntimeEnv with a selector in the overrides", build: func(*testing.T) []string {
			return mergeRuntimeEnv(os.Environ(), map[string]string{"BD_REMOTE": "work"})
		}},
		{name: "order exec env over the process env", build: func(*testing.T) []string {
			return mergeOrderExecEnv(os.Environ(), []string{"BEADS_DIR=" + filepath.Join(cityDir, ".beads")})
		}},
		{name: "city runtime process env", build: func(t *testing.T) []string {
			env, err := cityRuntimeProcessEnvWithError(cityDir)
			if err != nil {
				t.Fatalf("cityRuntimeProcessEnvWithError: %v", err)
			}
			return env
		}},
		{name: "provider lifecycle env (gc-beads-bd.sh)", build: func(t *testing.T) []string {
			return mustProviderLifecycleProcessEnv(t, cityDir, "exec:"+gcBeadsBdScriptPath(cityDir))
		}},
		{name: "doctor bd store env", build: func(t *testing.T) []string {
			env, err := doctor.CustomTypesStoreEnv(cityDir, rigDir)
			if err != nil {
				t.Fatalf("CustomTypesStoreEnv: %v", err)
			}
			return env
		}},
		{name: "city bd command runner", build: func(t *testing.T) []string {
			out, err := bdCommandRunnerForCity(cityDir)(cityDir, "sh", "-c", "env")
			if err != nil {
				t.Fatalf("bd command runner: %v\n%s", err, out)
			}
			return strings.Split(string(out), "\n")
		}},
	}
	for _, b := range builders {
		env := b.build(t)
		if len(env) == 0 {
			t.Fatalf("%s: built an empty env; the census cannot see what it would carry", b.name)
		}
		for _, entry := range env {
			if strings.HasPrefix(entry, "BD_REMOTE=") {
				t.Errorf("%s carries %s: gc resolves the scope's store itself, so its bd never follows an ambient remote selector", b.name, entry)
			}
		}
	}

	// Sessions inherit the controller's environment, so the selector is
	// pinned empty (tmux turns that into `env -u BD_REMOTE`) rather than
	// merely not re-exported.
	session := passthroughEnv()
	if got, ok := session["BD_REMOTE"]; !ok || got != "" {
		t.Errorf("session env BD_REMOTE = %q (present=%v), want it pinned empty", got, ok)
	}
}

// The selector list gc scrubs from its own bd children and the list it pins
// empty for sessions are one list.
func TestBDRemoteSelectorKeysAgreeAcrossPackages(t *testing.T) {
	if !reflect.DeepEqual(beads.BDRemoteSelectorEnvKeys, processenv.BeadsRemoteSelectorEnvKeys) {
		t.Fatalf("beads.BDRemoteSelectorEnvKeys = %v, processenv.BeadsRemoteSelectorEnvKeys = %v; keep them equal", beads.BDRemoteSelectorEnvKeys, processenv.BeadsRemoteSelectorEnvKeys)
	}
}

// TestGCBeadsBdScriptUnsetsBDRemote pins the bd pack's provider script entry:
// whatever environment reaches gc-beads-bd.sh, its bd calls never follow an
// ambient remote selector.
func TestGCBeadsBdScriptUnsetsBDRemote(t *testing.T) {
	data, err := bdpack.PackFS.ReadFile("assets/scripts/gc-beads-bd.sh")
	if err != nil {
		t.Fatalf("read gc-beads-bd.sh: %v", err)
	}
	script := string(data)
	unset := regexp.MustCompile(`(?m)^unset BD_REMOTE$`).FindStringIndex(script)
	if unset == nil {
		t.Fatal("gc-beads-bd.sh does not unset BD_REMOTE at top level")
	}
	firstFunction := regexp.MustCompile(`(?m)^[a-z_]+\(\) \{$`).FindStringIndex(script)
	if firstFunction != nil && firstFunction[0] < unset[0] {
		t.Fatal("gc-beads-bd.sh unsets BD_REMOTE after its first function definition; unset it before any code that can run bd")
	}
}
