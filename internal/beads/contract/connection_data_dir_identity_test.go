package contract

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
)

// gc's runtime writer records the symlink-resolved <city>/.beads/dolt as the
// published data_dir, while callers hand the contract whatever spelling of the
// city root they hold. These tests pin that the managed runtime identity check
// compares locations, not spellings, and still fails closed for a runtime that
// belongs to some other directory.

// resolvedDataDirFixture is a city root spelled differently from the
// symlink-resolved data_dir gc's runtime writer publishes for it.
type resolvedDataDirFixture struct {
	name string
	// setup returns the city root callers pass and the resolved data_dir the
	// runtime state records.
	setup func(t *testing.T) (cityRoot, resolvedDataDir string)
}

func evalSymlinksForTest(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", path, err)
	}
	return resolved
}

func symlinkForTest(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlink %s -> %s: %v", link, target, err)
	}
}

func resolvedDataDirFixtures() []resolvedDataDirFixture {
	return []resolvedDataDirFixture{
		{
			name: "symlinked city root",
			setup: func(t *testing.T) (string, string) {
				realRoot := evalSymlinksForTest(t, t.TempDir())
				link := filepath.Join(t.TempDir(), "city")
				symlinkForTest(t, realRoot, link)
				return link, filepath.Join(realRoot, ".beads", "dolt")
			},
		},
		{
			name: "normalized city root with symlinked data dir",
			setup: func(t *testing.T) (string, string) {
				city := evalSymlinksForTest(t, t.TempDir())
				if err := os.MkdirAll(filepath.Join(city, ".beads"), 0o700); err != nil {
					t.Fatal(err)
				}
				dataTarget := filepath.Join(evalSymlinksForTest(t, t.TempDir()), "dolt-data")
				if err := os.MkdirAll(dataTarget, 0o700); err != nil {
					t.Fatal(err)
				}
				symlinkForTest(t, dataTarget, filepath.Join(city, ".beads", "dolt"))
				return city, dataTarget
			},
		},
		{
			name: "normalized city root with symlinked beads dir",
			setup: func(t *testing.T) (string, string) {
				city := evalSymlinksForTest(t, t.TempDir())
				beadsTarget := filepath.Join(evalSymlinksForTest(t, t.TempDir()), "beads-store")
				if err := os.MkdirAll(beadsTarget, 0o700); err != nil {
					t.Fatal(err)
				}
				symlinkForTest(t, beadsTarget, filepath.Join(city, ".beads"))
				return city, filepath.Join(beadsTarget, "dolt")
			},
		},
	}
}

// dataDirSpellings are equivalent spellings of one resolved data_dir that the
// identity check must all accept.
func dataDirSpellings(resolvedDataDir string) map[string]string {
	return map[string]string{
		"resolved":           resolvedDataDir,
		"trailing slash":     resolvedDataDir + string(filepath.Separator),
		"dot-dot segment":    filepath.Join(filepath.Dir(resolvedDataDir), "elsewhere") + string(filepath.Separator) + ".." + string(filepath.Separator) + filepath.Base(resolvedDataDir),
		"surrounding spaces": "  " + resolvedDataDir + "\n",
	}
}

func writeManagedCityScope(t *testing.T, city string) {
	t.Helper()
	fs := fsys.OSFS{}
	writeCanonicalConfig(t, fs, city, ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: EndpointOriginManagedCity,
		EndpointStatus: EndpointStatusVerified,
	})
	writeCanonicalMetadata(t, fs, city, "hq")
}

func writeInheritedCityRig(t *testing.T) string {
	t.Helper()
	fs := fsys.OSFS{}
	rig := filepath.Join(t.TempDir(), "frontend")
	writeCanonicalConfig(t, fs, rig, ConfigState{
		IssuePrefix:    "fe",
		EndpointOrigin: EndpointOriginInheritedCity,
		EndpointStatus: EndpointStatusVerified,
	})
	writeCanonicalMetadata(t, fs, rig, "fe")
	return rig
}

func TestResolveDoltConnectionTargetManagedCityAcceptsResolvedDataDir(t *testing.T) {
	t.Setenv(ManagedCityHostEnv, "")
	for _, fixture := range resolvedDataDirFixtures() {
		t.Run(fixture.name, func(t *testing.T) {
			city, resolvedDataDir := fixture.setup(t)
			for spelling, dataDir := range dataDirSpellings(resolvedDataDir) {
				t.Run(spelling, func(t *testing.T) {
					fs := fsys.OSFS{}
					writeManagedCityScope(t, city)
					port := writeReachableRuntimeStateWithDataDir(t, fs, city, dataDir)

					target, err := ResolveDoltConnectionTarget(fs, city, city)
					if err != nil {
						t.Fatalf("ResolveDoltConnectionTarget(%s) with data_dir %q: %v", city, dataDir, err)
					}
					if target.External || target.Host != "127.0.0.1" || target.Port != port {
						t.Fatalf("target = %+v, want managed 127.0.0.1:%s", target, port)
					}
				})
			}
		})
	}
}

func TestResolveDoltConnectionTargetInheritedManagedRigAcceptsResolvedDataDir(t *testing.T) {
	t.Setenv(ManagedCityHostEnv, "")
	for _, fixture := range resolvedDataDirFixtures() {
		t.Run(fixture.name, func(t *testing.T) {
			fs := fsys.OSFS{}
			city, resolvedDataDir := fixture.setup(t)
			writeManagedCityScope(t, city)
			rig := writeInheritedCityRig(t)
			port := writeReachableRuntimeStateWithDataDir(t, fs, city, resolvedDataDir)

			target, err := ResolveDoltConnectionTarget(fs, city, rig)
			if err != nil {
				t.Fatalf("ResolveDoltConnectionTarget(%s, %s): %v", city, rig, err)
			}
			if target.External || target.Host != "127.0.0.1" || target.Port != port || target.Database != "fe" {
				t.Fatalf("target = %+v, want 127.0.0.1:%s database fe", target, port)
			}
		})
	}
}

func TestResolveDoltConnectionTargetRejectsManagedRuntimeStateWithEmptyDataDir(t *testing.T) {
	t.Setenv(ManagedCityHostEnv, "")
	for _, dataDir := range []string{"", "   "} {
		t.Run(fmt.Sprintf("data_dir %q", dataDir), func(t *testing.T) {
			fs := fsys.OSFS{}
			city := t.TempDir()
			writeManagedCityScope(t, city)
			writeReachableRuntimeStateWithDataDir(t, fs, city, dataDir)

			target, err := ResolveDoltConnectionTarget(fs, city, city)
			assertManagedRuntimeUnavailable(t, target, err)
		})
	}
}

func TestResolveDoltConnectionTargetInheritedManagedRigRejectsWrongDataDirWithoutBindingFallback(t *testing.T) {
	t.Setenv(ManagedCityHostEnv, "")
	cases := map[string]func(t *testing.T) (cityRoot, dataDir string){
		"empty data_dir": func(t *testing.T) (string, string) {
			return t.TempDir(), ""
		},
		"foreign data_dir under symlinked city root": func(t *testing.T) (string, string) {
			realRoot := evalSymlinksForTest(t, t.TempDir())
			link := filepath.Join(t.TempDir(), "city")
			symlinkForTest(t, realRoot, link)
			return link, filepath.Join(evalSymlinksForTest(t, t.TempDir()), ".beads", "dolt")
		},
		"symlink to a foreign data dir": func(t *testing.T) (string, string) {
			city := evalSymlinksForTest(t, t.TempDir())
			foreign := filepath.Join(evalSymlinksForTest(t, t.TempDir()), "foreign-dolt")
			if err := os.MkdirAll(foreign, 0o700); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(t.TempDir(), "dolt-link")
			symlinkForTest(t, foreign, link)
			return city, link
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			fs := fsys.OSFS{}
			city, dataDir := setup(t)
			writeManagedCityScope(t, city)
			writeReachableRuntimeStateWithDataDir(t, fs, city, dataDir)

			rig := filepath.Join(t.TempDir(), "frontend")
			writeCanonicalConfig(t, fs, rig, ConfigState{
				IssuePrefix:    "fe",
				EndpointOrigin: EndpointOriginInheritedCity,
				EndpointStatus: EndpointStatusVerified,
			})
			bindingPort := listenReachablePort(t, "127.0.0.1")
			writeRawMetadata(t, fs, rig, `{"database":"dolt","backend":"dolt","dolt_mode":"server",`+
				`"dolt_server_host":"127.0.0.1","dolt_server_port":`+bindingPort+`,"dolt_database":"fe"}`)

			cityTarget, cityErr := ResolveDoltConnectionTarget(fs, city, city)
			assertManagedRuntimeUnavailable(t, cityTarget, cityErr)

			rigTarget, rigErr := ResolveDoltConnectionTarget(fs, city, rig)
			if rigTarget.Port == bindingPort {
				t.Fatalf("rig target = %+v resolved bd's persisted binding on %s, want fail closed", rigTarget, bindingPort)
			}
			assertManagedRuntimeUnavailable(t, rigTarget, rigErr)
		})
	}
}

func assertManagedRuntimeUnavailable(t *testing.T, target DoltConnectionTarget, err error) {
	t.Helper()
	if err == nil || !errors.Is(err, ErrManagedRuntimeUnavailable) {
		t.Fatalf("ResolveDoltConnectionTarget() error = %v, want %v", err, ErrManagedRuntimeUnavailable)
	}
	if !strings.Contains(err.Error(), "dolt runtime state unavailable") {
		t.Fatalf("ResolveDoltConnectionTarget() error = %q, want dolt runtime state unavailable", err)
	}
	if target != (DoltConnectionTarget{}) {
		t.Fatalf("target = %+v, want empty target", target)
	}
}
