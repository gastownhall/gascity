package main

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
)

// A rig that already carries a persisted dolt_mode keeps it — that is what the
// embedded and legacy shapes need — but keeping the mode is not a reason to
// drop the endpoint it inherits.
//
// Under a city bound to a Dolt server somebody else runs, an inherited rig
// config with no dolt.host and no dolt.port is invalid by the canonical config
// contract's own rule. `gc rig add` wrote exactly that, and from then on the
// whole city refused to start: "canonical inherited rig config requires both
// dolt.host and dolt.port", with `gc doctor` reporting the rig's store, its
// server and the city's topology as failures.
func writeRigMetadataWithMode(t *testing.T, rigPath, mode string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(rigPath, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := contract.EnsureCanonicalMetadata(fsys.OSFS{}, filepath.Join(rigPath, ".beads", "metadata.json"),
		contract.MetadataState{Database: "dolt", Backend: "dolt", DoltMode: mode, DoltDatabase: "fe"}); err != nil {
		t.Fatalf("EnsureCanonicalMetadata: %v", err)
	}
}

func TestDesiredRigDoltConfigStateInheritsTheExternalEndpointItKeepsAModeFor(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "rigs", "frontend")
	writeRigMetadataWithMode(t, rigPath, "server")

	cityState := desiredCityDoltConfigState(cityPath, config.DoltConfig{Host: "db.example.com", Port: 4406}, "gc")
	if cityState.EndpointOrigin != contract.EndpointOriginCityCanonical {
		t.Fatalf("fixture city origin = %q, want city_canonical", cityState.EndpointOrigin)
	}

	rigState := desiredRigDoltConfigState(cityPath, config.Rig{Name: "frontend", Path: rigPath, Prefix: "fe"}, cityState)

	if rigState.EndpointOrigin != contract.EndpointOriginInheritedCity {
		t.Errorf("rig origin = %q, want inherited_city", rigState.EndpointOrigin)
	}
	if rigState.DoltMode != "server" {
		t.Errorf("rig dolt_mode = %q, want the persisted server mode", rigState.DoltMode)
	}
	if rigState.DoltHost != "db.example.com" || rigState.DoltPort != "4406" {
		t.Fatalf("rig endpoint = %s:%s, want the city's db.example.com:4406 — an inherited rig under a "+
			"canonical city needs both, and gc start refuses the city without them",
			rigState.DoltHost, rigState.DoltPort)
	}
}

// The same rig under a managed city inherits no endpoint, because there is none
// to inherit: the city's own runtime state is the record of where its server is.
func TestDesiredRigDoltConfigStateKeepsAModeWithoutInventingAnEndpoint(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "rigs", "frontend")
	writeRigMetadataWithMode(t, rigPath, "embedded")

	cityState := desiredCityDoltConfigState(cityPath, config.DoltConfig{}, "gc")
	rigState := desiredRigDoltConfigState(cityPath, config.Rig{Name: "frontend", Path: rigPath, Prefix: "fe"}, cityState)

	if rigState.DoltMode != "embedded" {
		t.Errorf("rig dolt_mode = %q, want the persisted embedded mode preserved", rigState.DoltMode)
	}
	if rigState.DoltHost != "" || rigState.DoltPort != "" {
		t.Errorf("rig endpoint = %s:%s, want none under a managed city", rigState.DoltHost, rigState.DoltPort)
	}
	if rigState.EndpointOrigin != contract.EndpointOriginInheritedCity {
		t.Errorf("rig origin = %q, want inherited_city", rigState.EndpointOrigin)
	}
}

// gc's runtime writer publishes the symlink-resolved <city>/.beads/dolt, so
// the native-store preflight's no-recovery lookup for an inherited_city rig
// must accept that runtime when the city root reaches it through a symlink.
func TestCanonicalScopeDoltTargetInheritedRigResolvedDataDir(t *testing.T) {
	t.Setenv(contract.ManagedCityHostEnv, "")
	evalSymlinks := func(t *testing.T, path string) string {
		t.Helper()
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatalf("EvalSymlinks(%s): %v", path, err)
		}
		return resolved
	}
	symlink := func(t *testing.T, target, link string) {
		t.Helper()
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("cannot create symlink %s -> %s: %v", link, target, err)
		}
	}
	fixtures := map[string]func(t *testing.T) (cityRoot, resolvedDataDir string){
		"symlinked city root": func(t *testing.T) (string, string) {
			realRoot := evalSymlinks(t, t.TempDir())
			link := filepath.Join(t.TempDir(), "city")
			symlink(t, realRoot, link)
			return link, filepath.Join(realRoot, ".beads", "dolt")
		},
		"normalized city root with symlinked data dir": func(t *testing.T) (string, string) {
			city := evalSymlinks(t, t.TempDir())
			mustMkdirAll(t, filepath.Join(city, ".beads"))
			dataTarget := filepath.Join(evalSymlinks(t, t.TempDir()), "dolt-data")
			mustMkdirAll(t, dataTarget)
			symlink(t, dataTarget, filepath.Join(city, ".beads", "dolt"))
			return city, dataTarget
		},
	}
	for name, setup := range fixtures {
		t.Run(name, func(t *testing.T) {
			cityPath, resolvedDataDir := setup(t)
			writeCanonicalScopeConfig(t, cityPath, contract.ConfigState{
				IssuePrefix:    "gc",
				EndpointOrigin: contract.EndpointOriginManagedCity,
				EndpointStatus: contract.EndpointStatusVerified,
			})
			rigPath := filepath.Join(t.TempDir(), "frontend")
			writeCanonicalScopeConfig(t, rigPath, contract.ConfigState{
				IssuePrefix:    "fe",
				EndpointOrigin: contract.EndpointOriginInheritedCity,
				EndpointStatus: contract.EndpointStatusVerified,
			})
			writeRigMetadataWithMode(t, rigPath, "server")

			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			t.Cleanup(func() { _ = ln.Close() })
			port := ln.Addr().(*net.TCPAddr).Port
			if err := writeDoltState(cityPath, doltRuntimeState{
				Running:   true,
				PID:       os.Getpid(),
				Port:      port,
				DataDir:   resolvedDataDir,
				StartedAt: time.Now().UTC().Format(time.RFC3339),
			}); err != nil {
				t.Fatalf("writeDoltState: %v", err)
			}

			target, ok, err := canonicalScopeDoltTarget(cityPath, rigPath)
			if err != nil {
				t.Fatalf("canonicalScopeDoltTarget(%s, %s) error = %v", cityPath, rigPath, err)
			}
			if !ok {
				t.Fatalf("canonicalScopeDoltTarget(%s, %s) ok = false, want true", cityPath, rigPath)
			}
			if target.External || target.Host != "127.0.0.1" || target.Port != strconv.Itoa(port) || target.Database != "fe" {
				t.Fatalf("target = %+v, want managed 127.0.0.1:%d database fe", target, port)
			}
		})
	}
}
