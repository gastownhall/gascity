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
	builders := bdChildEnvBuilders(t)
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

// TestGCBdChildEnvsPinBdPersonalRemotesOff is the census for bd's
// personal-remote opt-out (beads 1.5, BD_NO_PERSONAL_REMOTES): every bd child
// gc starts carries it set to 1 exactly once, overriding an inherited value
// that would turn it off, so gc's bd never sends the user's saved login for a
// store's URL instead of the credential ladder gc projects, the one gc's
// in-process store reads. Agent sessions start with it pinned on.
func TestGCBdChildEnvsPinBdPersonalRemotesOff(t *testing.T) {
	t.Setenv("BD_NO_PERSONAL_REMOTES", "0")
	t.Setenv("BD_REMOTE", "work")
	for _, b := range bdChildEnvBuilders(t) {
		env := b.build(t)
		if len(env) == 0 {
			t.Fatalf("%s: built an empty env; the census cannot see what it would carry", b.name)
		}
		var values []string
		for _, entry := range env {
			if key, value, ok := strings.Cut(entry, "="); ok && key == "BD_NO_PERSONAL_REMOTES" {
				values = append(values, value)
			}
		}
		if len(values) != 1 || values[0] != "1" {
			t.Errorf("%s carries BD_NO_PERSONAL_REMOTES = %q, want exactly one entry set to 1", b.name, values)
		}
	}

	session := passthroughEnv()
	if got := session["BD_NO_PERSONAL_REMOTES"]; got != "1" {
		t.Errorf("session env BD_NO_PERSONAL_REMOTES = %q, want it pinned to 1", got)
	}
}

// TestGCBeadsBdScriptPinsBdPersonalRemotesOff pins the bd pack's provider
// script: it exports the opt-out at top level, before any code that can run bd.
func TestGCBeadsBdScriptPinsBdPersonalRemotesOff(t *testing.T) {
	data, err := bdpack.PackFS.ReadFile("assets/scripts/gc-beads-bd.sh")
	if err != nil {
		t.Fatalf("read gc-beads-bd.sh: %v", err)
	}
	script := string(data)
	export := regexp.MustCompile(`(?m)^export BD_NO_PERSONAL_REMOTES=1$`).FindStringIndex(script)
	if export == nil {
		t.Fatal("gc-beads-bd.sh does not export BD_NO_PERSONAL_REMOTES=1 at top level")
	}
	firstFunction := regexp.MustCompile(`(?m)^[a-z_]+\(\) \{$`).FindStringIndex(script)
	if firstFunction != nil && firstFunction[0] < export[0] {
		t.Fatal("gc-beads-bd.sh exports BD_NO_PERSONAL_REMOTES after its first function definition; export it before any code that can run bd")
	}
	// Nothing else in the script may touch the variable: a later unset or
	// reassignment would undo the pin for the bd calls after it.
	for i, line := range strings.Split(script, "\n") {
		code := strings.TrimSpace(line)
		if strings.HasPrefix(code, "#") || !strings.Contains(code, "BD_NO_PERSONAL_REMOTES") {
			continue
		}
		if code != "export BD_NO_PERSONAL_REMOTES=1" {
			t.Errorf("gc-beads-bd.sh line %d touches BD_NO_PERSONAL_REMOTES outside the top-level export: %q", i+1, code)
		}
	}
}

// bdChildEnvBuilder builds one of gc's bd child environments.
type bdChildEnvBuilder struct {
	name  string
	build func(t *testing.T) []string
}

// bdChildEnvBuilders returns every bd child environment builder the census
// covers, over a bd-provider city, including a real child run through the city
// bd command runner.
func bdChildEnvBuilders(t *testing.T) []bdChildEnvBuilder {
	t.Helper()
	cityDir, rigDir := writeAllowSchemaBehindMigrateCity(t, "[beads]\nprovider = \"bd\"\n")
	return []bdChildEnvBuilder{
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
		{name: "provider init env without a city", build: func(*testing.T) []string {
			return providerInitBaseEnvWithoutCity()
		}},
		{name: "city bd command runner", build: func(t *testing.T) []string {
			out, err := bdCommandRunnerForCity(cityDir)(cityDir, "sh", "-c", "env")
			if err != nil {
				t.Fatalf("bd command runner: %v\n%s", err, out)
			}
			return strings.Split(string(out), "\n")
		}},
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
