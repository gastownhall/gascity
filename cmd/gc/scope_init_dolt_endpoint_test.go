package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// scopeInitEndpointFixture is one city layout for the explicit-endpoint
// marker tests: city.toml, the city's .beads/config.yaml and the rig's
// .beads/config.yaml (empty strings write no file).
type scopeInitEndpointFixture struct {
	cityToml   string
	cityConfig string
	rigConfig  string
}

const scopeInitEndpointCityTomlHead = `[workspace]
name = "demo"
`

const scopeInitEndpointRigToml = scopeInitEndpointCityTomlHead + `
[[rigs]]
name = "app"
path = "rigs/app"
prefix = "ap"
`

const scopeInitEndpointManagedCityConfig = `issue_prefix: city
gc.endpoint_origin: managed_city
gc.endpoint_status: verified
dolt.auto-start: false
`

const scopeInitEndpointCanonicalCityConfig = `issue_prefix: city
gc.endpoint_origin: city_canonical
gc.endpoint_status: verified
dolt.host: canonical-db.example.test
dolt.port: 4407
dolt.auto-start: false
`

const scopeInitEndpointInheritedRigConfig = `issue_prefix: ap
gc.endpoint_origin: inherited_city
gc.endpoint_status: verified
dolt.host: canonical-db.example.test
dolt.port: 4407
dolt.auto-start: false
`

const scopeInitEndpointInheritedManagedRigConfig = `issue_prefix: ap
gc.endpoint_origin: inherited_city
gc.endpoint_status: verified
dolt.auto-start: false
`

const scopeInitEndpointExplicitRigConfig = `issue_prefix: ap
gc.endpoint_origin: explicit
gc.endpoint_status: verified
dolt.host: explicit-rig-db.example.test
dolt.port: 4406
dolt.auto-start: false
`

// writeScopeInitEndpointFixture lays out fixture under a new city directory
// and returns the city and rig ("rigs/app") paths.
func writeScopeInitEndpointFixture(t *testing.T, fixture scopeInitEndpointFixture) (string, string) {
	t.Helper()
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "rigs", "app")
	for _, dir := range []string{filepath.Join(cityDir, ".beads"), filepath.Join(rigDir, ".beads")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if content == "" {
			return
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(cityDir, "city.toml"), fixture.cityToml)
	write(filepath.Join(cityDir, ".beads", "config.yaml"), fixture.cityConfig)
	write(filepath.Join(rigDir, ".beads", "config.yaml"), fixture.rigConfig)
	return cityDir, rigDir
}

// scopeInitEndpointShapes are the scope shapes whose provider-init env must
// (or must not) carry the explicit-endpoint marker.
var scopeInitEndpointShapes = []struct {
	name         string
	fixture      scopeInitEndpointFixture
	cityScope    bool
	wantExplicit bool
	wantPort     string
}{
	{
		name: "legacy rig with host and port",
		fixture: scopeInitEndpointFixture{
			cityToml:   scopeInitEndpointRigToml + "dolt_host = \"legacy-rig-db.example.test\"\ndolt_port = \"4408\"\n",
			cityConfig: scopeInitEndpointManagedCityConfig,
		},
		wantExplicit: true,
		wantPort:     "4408",
	},
	{
		name: "explicit rig config",
		fixture: scopeInitEndpointFixture{
			cityToml:   scopeInitEndpointRigToml,
			cityConfig: scopeInitEndpointManagedCityConfig,
			rigConfig:  scopeInitEndpointExplicitRigConfig,
		},
		wantExplicit: true,
		wantPort:     "4406",
	},
	{
		name: "city_canonical city scope",
		fixture: scopeInitEndpointFixture{
			cityToml:   scopeInitEndpointCityTomlHead,
			cityConfig: scopeInitEndpointCanonicalCityConfig,
		},
		cityScope:    true,
		wantExplicit: true,
		wantPort:     "4407",
	},
	{
		name: "inherited rig under city_canonical city",
		fixture: scopeInitEndpointFixture{
			cityToml:   scopeInitEndpointRigToml,
			cityConfig: scopeInitEndpointCanonicalCityConfig,
			rigConfig:  scopeInitEndpointInheritedRigConfig,
		},
		wantExplicit: true,
		wantPort:     "4407",
	},
	{
		name: "managed city scope",
		fixture: scopeInitEndpointFixture{
			cityToml:   scopeInitEndpointCityTomlHead,
			cityConfig: scopeInitEndpointManagedCityConfig,
		},
		cityScope: true,
	},
	{
		name: "inherited rig of managed city",
		fixture: scopeInitEndpointFixture{
			cityToml:   scopeInitEndpointRigToml,
			cityConfig: scopeInitEndpointManagedCityConfig,
			rigConfig:  scopeInitEndpointInheritedManagedRigConfig,
		},
	},
	{
		name: "host-only legacy rig",
		fixture: scopeInitEndpointFixture{
			cityToml:   scopeInitEndpointRigToml + "dolt_host = \"legacy-rig-db.example.test\"\n",
			cityConfig: scopeInitEndpointManagedCityConfig,
		},
	},
}

// TestInitBeadsForDirStampsExplicitDoltEndpointMarker pins that the
// gc-beads-bd init env carries GC_DOLT_MANAGED_LOCAL=0, next to the endpoint's
// own GC_DOLT_PORT, exactly for scopes whose projected endpoint is not the
// managed server, and never inherits the marker from gc's own environment.
func TestInitBeadsForDirStampsExplicitDoltEndpointMarker(t *testing.T) {
	for _, tc := range scopeInitEndpointShapes {
		t.Run(tc.name, func(t *testing.T) {
			cityDir, rigDir := writeScopeInitEndpointFixture(t, tc.fixture)
			scopeDir, prefix := rigDir, "ap"
			if tc.cityScope {
				scopeDir, prefix = cityDir, "city"
			}

			script := filepath.Join(t.TempDir(), "gc-beads-bd")
			if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GC_BEADS", "exec:"+script)
			t.Setenv("GC_BEADS_SCOPE_ROOT", cityDir)
			t.Setenv("GC_DOLT_MANAGED_LOCAL", "0")

			// The executor captures the init env and stops the init there, so
			// no post-init step depends on a live Dolt server.
			errStop := errors.New("init env captured")
			var initEnv []string
			execute := func(_ string, env []string, args ...string) error {
				if len(args) > 0 && args[0] == "init" {
					initEnv = append([]string(nil), env...)
				}
				return errStop
			}
			if err := initBeadsForDirWithExecutor(cityDir, scopeDir, prefix, prefix, execute); !errors.Is(err, errStop) {
				t.Fatalf("initBeadsForDirWithExecutor = %v, want the executor's stop error", err)
			}
			if initEnv == nil {
				t.Fatal("init op never ran")
			}
			envMap := runtimeEnvEntriesToMap(initEnv)
			marker, hasMarker := envMap["GC_DOLT_MANAGED_LOCAL"]
			if !tc.wantExplicit {
				if hasMarker {
					t.Fatalf("GC_DOLT_MANAGED_LOCAL=%q in init env, want unset for a managed-endpoint scope", marker)
				}
				return
			}
			if !hasMarker || marker != "0" {
				t.Fatalf("GC_DOLT_MANAGED_LOCAL = %q (set %v) in init env, want 0 for an explicit-endpoint scope", marker, hasMarker)
			}
			port := envMap["GC_DOLT_PORT"]
			if port != tc.wantPort {
				t.Fatalf("GC_DOLT_PORT = %q, want the scope's own endpoint port %q", port, tc.wantPort)
			}
		})
	}
}

// TestScopeInitDoltEndpointIsExplicit pins the predicate behind the marker:
// it follows the scope shapes the init projection follows, matches a rig by
// relative or symlinked path, and returns config errors with the scope
// instead of guessing "not explicit".
func TestScopeInitDoltEndpointIsExplicit(t *testing.T) {
	for _, tc := range scopeInitEndpointShapes {
		t.Run(tc.name, func(t *testing.T) {
			cityDir, rigDir := writeScopeInitEndpointFixture(t, tc.fixture)
			scopeDir := rigDir
			if tc.cityScope {
				scopeDir = cityDir
			}
			got, err := scopeInitDoltEndpointIsExplicit(cityDir, scopeDir)
			if err != nil {
				t.Fatalf("scopeInitDoltEndpointIsExplicit: %v", err)
			}
			if got != tc.wantExplicit {
				t.Fatalf("scopeInitDoltEndpointIsExplicit = %v, want %v", got, tc.wantExplicit)
			}
		})
	}

	t.Run("port-only legacy rig", func(t *testing.T) {
		cityDir, rigDir := writeScopeInitEndpointFixture(t, scopeInitEndpointFixture{
			cityToml:   scopeInitEndpointRigToml + "dolt_port = \"4408\"\n",
			cityConfig: scopeInitEndpointManagedCityConfig,
		})
		got, err := scopeInitDoltEndpointIsExplicit(cityDir, rigDir)
		if err != nil || !got {
			t.Fatalf("scopeInitDoltEndpointIsExplicit = %v, %v; want true, nil", got, err)
		}
	})

	t.Run("symlinked rig path", func(t *testing.T) {
		cityDir, rigDir := writeScopeInitEndpointFixture(t, scopeInitEndpointFixture{
			cityToml:   scopeInitEndpointRigToml + "dolt_host = \"legacy-rig-db.example.test\"\ndolt_port = \"4408\"\n",
			cityConfig: scopeInitEndpointManagedCityConfig,
		})
		link := filepath.Join(t.TempDir(), "app-link")
		if err := os.Symlink(rigDir, link); err != nil {
			t.Fatal(err)
		}
		got, err := scopeInitDoltEndpointIsExplicit(cityDir, link)
		if err != nil || !got {
			t.Fatalf("scopeInitDoltEndpointIsExplicit(symlink) = %v, %v; want true, nil", got, err)
		}
	})

	t.Run("absolute rig path in city.toml", func(t *testing.T) {
		cityDir, rigDir := writeScopeInitEndpointFixture(t, scopeInitEndpointFixture{
			cityConfig: scopeInitEndpointManagedCityConfig,
		})
		toml := scopeInitEndpointCityTomlHead + "\n[[rigs]]\nname = \"app\"\npath = \"" + rigDir + "\"\nprefix = \"ap\"\ndolt_port = \"4408\"\n"
		if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(toml), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := scopeInitDoltEndpointIsExplicit(cityDir, rigDir)
		if err != nil || !got {
			t.Fatalf("scopeInitDoltEndpointIsExplicit = %v, %v; want true, nil", got, err)
		}
	})

	t.Run("unreadable rig config is an error", func(t *testing.T) {
		cityDir, rigDir := writeScopeInitEndpointFixture(t, scopeInitEndpointFixture{
			cityToml:   scopeInitEndpointRigToml,
			cityConfig: scopeInitEndpointManagedCityConfig,
		})
		// A directory where config.yaml should be cannot be read as a file.
		if err := os.MkdirAll(filepath.Join(rigDir, ".beads", "config.yaml"), 0o700); err != nil {
			t.Fatal(err)
		}
		_, err := scopeInitDoltEndpointIsExplicit(cityDir, rigDir)
		if err == nil || !strings.Contains(err.Error(), rigDir) {
			t.Fatalf("scopeInitDoltEndpointIsExplicit err = %v, want an error naming %s", err, rigDir)
		}
	})

	t.Run("broken city.toml is an error", func(t *testing.T) {
		cityDir, rigDir := writeScopeInitEndpointFixture(t, scopeInitEndpointFixture{
			cityToml:   "[workspace\n",
			cityConfig: scopeInitEndpointManagedCityConfig,
		})
		_, err := scopeInitDoltEndpointIsExplicit(cityDir, rigDir)
		if err == nil || !strings.Contains(err.Error(), rigDir) {
			t.Fatalf("scopeInitDoltEndpointIsExplicit err = %v, want an error naming %s", err, rigDir)
		}
	})
}
