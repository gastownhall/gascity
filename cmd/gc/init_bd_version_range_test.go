package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PHASE3 P3-05b: gc init and gc start judge the city's bd against the one
// supported range (bd_version_range.go), >= 1.4.0 and < 1.6.0, through
// checkHardDependencies, and only for a city that uses bd.

const (
	bdRangeBelowHint = "back up each store with the bd you have now first; after the upgrade gc start and gc doctor list each store that needs `bd migrate schema` (one-way)"
	bdRangeAboveHint = "or a Gas City release that supports bd 1.6"
)

// stubBdRangeDependencies makes every hard dependency present and in range
// except bd, whose `bd version` line on PATH is bdLine. An absolute binary
// (a city's pin) resolves to itself and runs for real. It returns the bd
// warnings gc prints.
func stubBdRangeDependencies(t *testing.T, bdLine string) *[]string {
	t.Helper()
	t.Setenv("GC_BEADS", "bd")
	t.Setenv(bdVersionGuardEnv, "")
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)

	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		if filepath.IsAbs(name) {
			return oldLookPath(name)
		}
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })

	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, flags ...string) (string, error) {
		switch {
		case filepath.IsAbs(binary):
			return runVersionProbe(binary, flags...)
		case binary == "bd":
			return bdLine, nil
		case binary == "dolt":
			return "dolt version " + doltMinVersion, nil
		default:
			return binary + " version", nil
		}
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	var warnings []string
	oldWarn := bdVersionGuardWarn
	bdVersionGuardWarn = func(msg string) { warnings = append(warnings, msg) }
	t.Cleanup(func() { bdVersionGuardWarn = oldWarn })
	return &warnings
}

// bdRangeFindings returns checkHardDependencies' bd rows.
func bdRangeFindings(t *testing.T, cityPath string) []missingDep {
	t.Helper()
	var bd []missingDep
	for _, dep := range assertPlatformFindings(t, checkHardDependencies(cityPath), managedDoltLifecycleDep) {
		if strings.HasPrefix(dep.name, "bd") {
			bd = append(bd, dep)
			continue
		}
		t.Fatalf("unexpected missing dependency %#v", dep)
	}
	return bd
}

// The version-line table of PHASE3 §8, through gc init's and gc start's
// dependency check: a prerelease counts as its release, an unparsed version
// is allowed with one warning, and a refusal states the found version, the
// range and the remedy for its side of the range.
func TestCheckHardDependenciesJudgesBdAgainstTheSupportedRange(t *testing.T) {
	for _, tt := range []struct {
		line        string
		wantName    string // "" = bd accepted
		wantHint    string
		wantWarning string
	}{
		{line: "bd version 1.3.4", wantName: "bd (found v1.3.4; this gc supports bd >= 1.4.0 and < 1.6.0)", wantHint: "install a bd 1.4.x or 1.5.x release; " + bdRangeBelowHint},
		{line: "bd version 1.4.0-rc.4 (Build: release/1.4.0@7c0e969e2)"},
		{line: "bd version 1.4.0"},
		{line: "bd version 1.4.9"},
		{line: "bd version 1.5.0-rc.1"},
		{line: "bd version 1.5.0"},
		{line: "bd version 1.5.9"},
		{line: "bd version 1.6.0-rc.1", wantName: "bd (found v1.6.0-rc.1; this gc supports bd >= 1.4.0 and < 1.6.0)", wantHint: "install a bd 1.4.x or 1.5.x release, " + bdRangeAboveHint},
		{line: "bd version 1.6.0", wantName: "bd (found v1.6.0; this gc supports bd >= 1.4.0 and < 1.6.0)", wantHint: "install a bd 1.4.x or 1.5.x release, " + bdRangeAboveHint},
		{line: "bd version dev", wantWarning: `bd version "bd version dev" is not a release version; skipping the bd version range check (this gc supports bd >= 1.4.0 and < 1.6.0)`},
		{line: "bd version 2026.11.7.1", wantWarning: "is not a release version"},
		{line: "", wantWarning: `bd version "" is not a release version`},
	} {
		t.Run(tt.line, func(t *testing.T) {
			warnings := stubBdRangeDependencies(t, tt.line)
			city := t.TempDir()
			for range 2 {
				found := bdRangeFindings(t, city)
				if tt.wantName == "" {
					if len(found) != 0 {
						t.Fatalf("bd findings = %#v, want %q accepted", found, tt.line)
					}
					continue
				}
				if len(found) != 1 || found[0].name != tt.wantName || found[0].installHint != tt.wantHint {
					t.Fatalf("bd findings = %#v, want [{%q %q}]", found, tt.wantName, tt.wantHint)
				}
			}
			if tt.wantWarning == "" {
				if len(*warnings) != 0 {
					t.Fatalf("warnings = %q, want none", *warnings)
				}
				return
			}
			if len(*warnings) != 1 || !strings.Contains((*warnings)[0], tt.wantWarning) {
				t.Fatalf("warnings = %q, want one containing %q", *warnings, tt.wantWarning)
			}
		})
	}
}

// GC_BD_VERSION_GUARD relaxes the range only at exactly "warn"; any other
// value keeps the refusal and is called out once.
func TestCheckHardDependenciesBdVersionGuardExactWarn(t *testing.T) {
	for _, tt := range []struct {
		guard       string
		wantRefused bool
		wantWarning string
	}{
		{guard: "warn", wantWarning: "bd v1.3.4 is not supported (this gc supports bd >= 1.4.0 and < 1.6.0); continuing because GC_BD_VERSION_GUARD=warn"},
		{guard: "WARN", wantRefused: true, wantWarning: `GC_BD_VERSION_GUARD="WARN" is not recognized and is ignored`},
		{guard: " warn", wantRefused: true, wantWarning: `GC_BD_VERSION_GUARD=" warn" is not recognized and is ignored`},
		{guard: "off", wantRefused: true, wantWarning: `GC_BD_VERSION_GUARD="off" is not recognized and is ignored`},
	} {
		t.Run(tt.guard, func(t *testing.T) {
			warnings := stubBdRangeDependencies(t, "bd version 1.3.4")
			t.Setenv(bdVersionGuardEnv, tt.guard)
			city := t.TempDir()
			for range 2 {
				found := bdRangeFindings(t, city)
				if refused := len(found) == 1 && isBDOutOfRangeMessage(found[0].name); refused != tt.wantRefused || (!tt.wantRefused && len(found) != 0) {
					t.Fatalf("guard %q: bd findings = %#v, want refused=%t", tt.guard, found, tt.wantRefused)
				}
			}
			if len(*warnings) != 1 || !strings.Contains((*warnings)[0], tt.wantWarning) {
				t.Fatalf("warnings = %q, want one containing %q", *warnings, tt.wantWarning)
			}
		})
	}
}

// writeFakeBd writes an executable bd that prints line for `bd version` and
// counts its runs in the returned file.
func writeFakeBd(t *testing.T, line string) (bin, runs string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, "bd")
	runs = filepath.Join(dir, "runs")
	script := "#!/bin/sh\necho run >> '" + runs + "'\necho '" + line + "'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, runs
}

func countFakeBdRuns(t *testing.T, runs string) int {
	t.Helper()
	data, err := os.ReadFile(runs)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "run\n")
}

// writePinnedBdCity writes a bd city whose workspace.env pins bd at bin.
func writePinnedBdCity(t *testing.T, bin string) string {
	t.Helper()
	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`[workspace]
name = "bright-lights"

[workspace.env]
BD_BIN = "`+bin+`"

[beads]
provider = "bd"

[providers.claude]
base = "builtin:claude"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	return cityPath
}

// The city's pinned bd is judged, not bd on PATH (in range here), and it
// is read once however often the dependency check runs.
func TestCheckHardDependenciesJudgesThePinnedBdOnce(t *testing.T) {
	for _, tt := range []struct {
		version  string
		wantHint string // "" = accepted
	}{
		{version: "1.3.4", wantHint: bdRangeBelowHint},
		{version: "1.6.0", wantHint: bdRangeAboveHint},
		{version: "1.4.0"},
		{version: "1.5.0"},
	} {
		t.Run(tt.version, func(t *testing.T) {
			stubBdRangeDependencies(t, "bd version 1.4.0")
			bin, runs := writeFakeBd(t, "bd version "+tt.version)
			city := writePinnedBdCity(t, bin)
			for range 3 {
				found := bdRangeFindings(t, city)
				if tt.wantHint == "" {
					if len(found) != 0 {
						t.Fatalf("bd findings = %#v, want the pinned bd %s accepted", found, tt.version)
					}
					continue
				}
				wantName := "bd (found v" + tt.version + "; this gc supports bd >= 1.4.0 and < 1.6.0)"
				if len(found) != 1 || found[0].name != wantName {
					t.Fatalf("bd findings = %#v, want %q", found, wantName)
				}
				for _, want := range []string{"this city runs its pinned bd " + bin, "pin a bd 1.4.x or 1.5.x release instead", tt.wantHint} {
					if !strings.Contains(found[0].installHint, want) {
						t.Fatalf("hint = %q, want it to contain %q", found[0].installHint, want)
					}
				}
			}
			if n := countFakeBdRuns(t, runs); n != 1 {
				t.Fatalf("the pinned bd ran %d times across three checks, want one read", n)
			}
		})
	}
}

// gc init refuses an out-of-range pinned bd before any readiness work and
// prints the range line with its remedy.
func TestFinalizeInitRefusesAnOutOfRangePinnedBd(t *testing.T) {
	for _, tt := range []struct{ version, hint string }{
		{version: "1.3.4", hint: bdRangeBelowHint},
		{version: "1.6.0", hint: bdRangeAboveHint},
	} {
		t.Run(tt.version, func(t *testing.T) {
			configureIsolatedRuntimeEnv(t)
			stubBdRangeDependencies(t, "bd version 1.4.0")
			bin, _ := writeFakeBd(t, "bd version "+tt.version)
			cityPath := writePinnedBdCity(t, bin)

			var stdout, stderr bytes.Buffer
			if code := finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{commandName: "gc init", noStart: true}); code != 1 {
				t.Fatalf("finalizeInit = %d, want the bd range refusal; stderr=%s", code, stderr.String())
			}
			for _, want := range []string{
				"gc init: missing required dependencies:",
				"bd (found v" + tt.version + "; this gc supports bd >= 1.4.0 and < 1.6.0)",
				tt.hint,
			} {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("stderr missing %q:\n%s", want, stderr.String())
				}
			}
		})
	}
}

// gc start refuses an out-of-range pinned bd at the same check, before the
// Dolt identity probe or any lifecycle work.
func TestDoStartRefusesAnOutOfRangePinnedBd(t *testing.T) {
	for _, tt := range []struct{ version, hint string }{
		{version: "1.3.4", hint: bdRangeBelowHint},
		{version: "1.6.0", hint: bdRangeAboveHint},
	} {
		t.Run(tt.version, func(t *testing.T) {
			clearInheritedBeadsEnv(t)
			configureIsolatedRuntimeEnv(t)
			t.Setenv("GC_DOLT", "")
			stubBdRangeDependencies(t, "bd version 1.4.0")
			oldDoltConfigGet := initRunDoltConfigGet
			initRunDoltConfigGet = func(context.Context, string) (string, error) {
				t.Fatal("Dolt identity probed after an out-of-range bd")
				return "", nil
			}
			t.Cleanup(func() { initRunDoltConfigGet = oldDoltConfigGet })
			bin, _ := writeFakeBd(t, "bd version "+tt.version)
			cityPath := writePinnedBdCity(t, bin)

			var stdout, stderr bytes.Buffer
			if code := doStart([]string{cityPath}, true, &stdout, &stderr); code != 1 {
				t.Fatalf("doStart = %d, want the bd range refusal; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
			}
			for _, want := range []string{
				"gc start: missing required dependencies:",
				"bd (found v" + tt.version + "; this gc supports bd >= 1.4.0 and < 1.6.0)",
				tt.hint,
			} {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("stderr missing %q:\n%s", want, stderr.String())
				}
			}
		})
	}
}

// The homebrew-core formula's `test do` (PHASE3 §9 item 10): a file-provider
// city initialized with --skip-provider-readiness on a host with no bd
// reaches "Initialized city" without looking bd up or running it.
func TestCmdInitFileProviderNeverReadsBd(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)
	stubInitRemoteImports(t)
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_DOLT", "")
	t.Setenv("BD_BIN", "")
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)

	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		if filepath.Base(name) == "bd" {
			t.Errorf("gc init looked up bd for a file-provider city")
			return "", os.ErrNotExist
		}
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })
	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		if filepath.Base(binary) == "bd" {
			t.Errorf("gc init ran bd version for a file-provider city")
		}
		return binary + " version", nil
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })
	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	dir := t.TempDir()
	template := filepath.Join(dir, "city-template.toml")
	if err := os.WriteFile(template, []byte("[workspace]\nname = \"brew-test\"\n\n[beads]\nprovider = \"file\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cityPath := filepath.Join(dir, "brew-city")

	var stdout, stderr bytes.Buffer
	code := run([]string{"init", "--skip-provider-readiness", "--file", template, cityPath}, &stdout, &stderr)
	out := stdout.String() + stderr.String()
	if !strings.Contains(out, `Initialized city "brew-city"`) {
		t.Fatalf("gc init = %d, output lacks Initialized city:\n%s", code, out)
	}
	for _, rel := range []string{"city.toml", "pack.toml", filepath.Join(".gc", "beads.json")} {
		if _, err := os.Stat(filepath.Join(cityPath, rel)); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(cityPath, "city.toml")); err != nil || !strings.Contains(string(data), `provider = "file"`) {
		t.Fatalf("city.toml = %q, %v; want the file provider", data, err)
	}
}
