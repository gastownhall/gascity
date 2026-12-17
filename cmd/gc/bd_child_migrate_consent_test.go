package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	bdpack "github.com/gastownhall/gascity/examples/bd"
	"github.com/gastownhall/gascity/internal/doctor"
)

// bdMigrateConsentVars are bd's migrate-consent variables: with either set to
// a true value in a bd child's environment, bd (and, from beads 1.4, the
// library under it) migrates an existing database's schema one-way on open.
var bdMigrateConsentVars = []string{"BD_ALLOW_MIGRATE", "BD_ALLOW_REMOTE_MIGRATE"}

// TestGCBdChildEnvsNeverCarryMigrateConsent is the census over gc's bd child
// environment builders (PHASE3 P3-03b, OD-P3-1 (c)): an operator who exported
// BD_ALLOW_MIGRATE=1 or BD_ALLOW_REMOTE_MIGRATE=1 before `gc start` must not
// have gc's own store, lifecycle and probe bd calls migrate every store. Each
// builder runs with both variables set in the test process environment, for a
// city with and without beads.allow_schema_behind_migrate; none may hand
// either to its child. The opt-in's own projection, the direct native open's
// env, is the one exception, and the test pins it too so the scrub cannot
// silently swallow it.
func TestGCBdChildEnvsNeverCarryMigrateConsent(t *testing.T) {
	for _, tc := range []struct {
		name      string
		extraTOML string
		optIn     bool
	}{
		{name: "no opt-in", extraTOML: "[beads]\nprovider = \"bd\"\n"},
		{name: "opt-in", extraTOML: "[beads]\nprovider = \"bd\"\nallow_schema_behind_migrate = true\n", optIn: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range bdMigrateConsentVars {
				t.Setenv(key, "1")
			}
			cityDir, rigDir := writeAllowSchemaBehindMigrateCity(t, tc.extraTOML)

			builders := []struct {
				name  string
				build func(t *testing.T) []string
			}{
				{name: "mergeRuntimeEnv over the process env", build: func(*testing.T) []string {
					return mergeRuntimeEnv(os.Environ(), map[string]string{"BEADS_DIR": filepath.Join(cityDir, ".beads")})
				}},
				{name: "mergeRuntimeEnv with consent in the overrides", build: func(*testing.T) []string {
					return mergeRuntimeEnv(os.Environ(), map[string]string{"BD_ALLOW_MIGRATE": "1", "BD_ALLOW_REMOTE_MIGRATE": "1"})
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
					for _, key := range bdMigrateConsentVars {
						if strings.HasPrefix(entry, key+"=") {
							t.Errorf("%s carries %s: gc's own bd calls never consent to a migration on an operator's behalf (PHASE3 P3-03b)", b.name, entry)
						}
					}
				}
			}

			// The exception: the opt-in's projection into the direct native
			// open is the one place gc names BD_ALLOW_REMOTE_MIGRATE.
			open, err := nativeDoltOpenEnvForScope(cityDir, nil, cityDir)
			if err != nil {
				t.Fatalf("nativeDoltOpenEnvForScope: %v", err)
			}
			if got, set := open["BD_ALLOW_REMOTE_MIGRATE"]; tc.optIn != (set && got == "1") {
				t.Errorf("native open env BD_ALLOW_REMOTE_MIGRATE = %q (set=%v), want set exactly when the city opted in (%v)", got, set, tc.optIn)
			}
		})
	}
}

// TestGCBeadsBdScriptUnsetsMigrateConsent pins the bd pack's provider script
// entry: whatever environment reaches gc-beads-bd.sh (gc's provider env, an
// operator running it by hand, an older gc), its own bd calls run without
// bd's migrate consent. Its one `bd migrate schema` needs neither variable:
// the verb is its own consent, given only for a database this init is
// bootstrapping.
func TestGCBeadsBdScriptUnsetsMigrateConsent(t *testing.T) {
	data, err := bdpack.PackFS.ReadFile("assets/scripts/gc-beads-bd.sh")
	if err != nil {
		t.Fatalf("read gc-beads-bd.sh: %v", err)
	}
	script := string(data)
	unset := regexp.MustCompile(`(?m)^unset BD_ALLOW_MIGRATE BD_ALLOW_REMOTE_MIGRATE$`).FindStringIndex(script)
	if unset == nil {
		t.Fatal("gc-beads-bd.sh does not unset BD_ALLOW_MIGRATE and BD_ALLOW_REMOTE_MIGRATE at top level")
	}
	firstFunction := regexp.MustCompile(`(?m)^[a-z_]+\(\) \{$`).FindStringIndex(script)
	if firstFunction != nil && firstFunction[0] < unset[0] {
		t.Fatal("gc-beads-bd.sh unsets the migrate consent after its first function definition; unset it before any code that can run bd")
	}
}
