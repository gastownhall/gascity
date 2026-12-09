package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/doctor"
)

func TestClassifyBDVersionLine(t *testing.T) {
	for _, tt := range []struct {
		line         string
		wantVersion  string
		wantParsed   bool
		wantBelowMin bool
		wantAboveMax bool
		wantSeries   string
	}{
		{line: "bd version 1.2.2 (3ac028bf: release/1.2.2)", wantVersion: "1.2.2", wantParsed: true, wantBelowMin: true, wantSeries: "1.2"},
		{line: "bd version 1.3.0-rc.2", wantVersion: "1.3.0-rc.2", wantParsed: true, wantSeries: "1.3"},
		{line: "bd version 1.3.4", wantVersion: "1.3.4", wantParsed: true, wantSeries: "1.3"},
		{line: "bd version 1.4.0-rc.4 (Build: release/1.4.0@7c0e969e2)", wantVersion: "1.4.0-rc.4", wantParsed: true, wantSeries: "1.4"},
		{line: "bd version 1.4.0", wantVersion: "1.4.0", wantParsed: true, wantSeries: "1.4"},
		{line: "bd version 1.4.9", wantVersion: "1.4.9", wantParsed: true, wantSeries: "1.4"},
		{line: "bd version 1.5.0-rc.1", wantVersion: "1.5.0-rc.1", wantParsed: true, wantAboveMax: true, wantSeries: "1.5"},
		{line: "bd version 1.5.0", wantVersion: "1.5.0", wantParsed: true, wantAboveMax: true, wantSeries: "1.5"},
		{line: "bd version 2.0.0", wantVersion: "2.0.0", wantParsed: true, wantAboveMax: true, wantSeries: "2.0"},
		{line: "bd version dev", wantParsed: false},
		{line: "", wantParsed: false},
		// `bd --version` style: a bare program name and a v-prefixed version.
		{line: "bd v1.4.2", wantVersion: "1.4.2", wantParsed: true, wantSeries: "1.4"},
	} {
		t.Run(tt.line, func(t *testing.T) {
			got := classifyBDVersionLine(tt.line)
			if got.Raw != tt.line {
				t.Errorf("Raw = %q, want %q", got.Raw, tt.line)
			}
			if got.Version != tt.wantVersion || got.Parsed != tt.wantParsed ||
				got.BelowMin != tt.wantBelowMin || got.AtOrAboveMax != tt.wantAboveMax ||
				got.Series != tt.wantSeries {
				t.Fatalf("classifyBDVersionLine(%q) = %+v, want version=%q parsed=%t below=%t above=%t series=%q",
					tt.line, got, tt.wantVersion, tt.wantParsed, tt.wantBelowMin, tt.wantAboveMax, tt.wantSeries)
			}
			wantSupported := !tt.wantBelowMin && !tt.wantAboveMax
			if got.Supported() != wantSupported {
				t.Fatalf("Supported() = %t, want %t", got.Supported(), wantSupported)
			}
		})
	}
}

func TestBDUnsupportedMessageNamesFoundVersionAndRange(t *testing.T) {
	msg := bdUnsupportedMessage(classifyBDVersionLine("bd version 1.5.0"))
	for _, want := range []string{"v1.5.0", ">= 1.3.0", "< 1.5.0"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("bdUnsupportedMessage = %q, want it to contain %q", msg, want)
		}
	}
	if !isBDOutOfRangeMessage(msg) {
		t.Fatalf("bdUnsupportedMessage = %q lacks the out-of-range marker", msg)
	}

	// A city's pin is named in the fix, and the refusal the supervisor builds
	// from both keeps the marker it classifies by.
	const pin = "/opt/bd-1.5/bd"
	if got := bdOutOfRangeFixHint(pin); !strings.Contains(got, pin) {
		t.Fatalf("bdOutOfRangeFixHint(pin) = %q, want it to name the pin %s", got, pin)
	}
	if refusal := msg + "; " + bdOutOfRangeFixHint(pin); !isBDOutOfRangeMessage(refusal) {
		t.Fatalf("pinned refusal %q lacks the out-of-range marker", refusal)
	}
	if got := bdOutOfRangeFixHint("bd"); got != bdOutOfRangeInstallHint {
		t.Fatalf("bdOutOfRangeFixHint(bd) = %q, want %q", got, bdOutOfRangeInstallHint)
	}
}

// stubBdRangeDeps makes every dependency present and answers `<bin> version`
// with the given bd and dolt lines. A name that is already an absolute path (a
// workspace bd pin) is found as itself, as exec.LookPath finds it.
func stubBdRangeDeps(t *testing.T, bdLine, doltLine string) {
	t.Helper()
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("BD_BIN", "")
	t.Setenv(bdVersionGuardEnv, "")
	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		if filepath.IsAbs(name) {
			return name, nil
		}
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })
	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		switch binary {
		case "bd":
			return bdLine, nil
		case "dolt":
			return doltLine, nil
		default:
			return binary + " version", nil
		}
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })
}

func TestCheckHardDependenciesRefusesBdBelowSupportedFloor(t *testing.T) {
	// 1.2.2 was accepted for an existing store by v1.5.1 (floor 1.0.4); the
	// bridge raises the floor to 1.3.0 for every scope.
	stubBdRangeDeps(t, "bd version 1.2.2", "dolt version "+doltMinVersion)
	missing := checkHardDependencies(t.TempDir())
	if len(missing) != 1 {
		t.Fatalf("missing = %#v, want only the bd range refusal", missing)
	}
	want := "bd (found v1.2.2; this gc supports bd >= 1.3.0 and < 1.5.0)"
	if missing[0].name != want {
		t.Fatalf("missing[0].name = %q, want %q", missing[0].name, want)
	}
	if missing[0].installHint != bdOutOfRangeInstallHint {
		t.Fatalf("installHint = %q, want %q", missing[0].installHint, bdOutOfRangeInstallHint)
	}
}

func TestCheckHardDependenciesRefusesBdAtOrAboveCeiling(t *testing.T) {
	for _, version := range []string{"1.5.0-rc.1", "1.5.0", "2.0.0"} {
		t.Run(version, func(t *testing.T) {
			stubBdRangeDeps(t, "bd version "+version+" (x)", "dolt version 2.8.0")
			missing := checkHardDependencies(t.TempDir())
			if len(missing) != 1 {
				t.Fatalf("missing = %#v, want only the bd range refusal", missing)
			}
			want := "bd (found v" + version + "; this gc supports bd >= 1.3.0 and < 1.5.0)"
			if missing[0].name != want {
				t.Fatalf("missing[0].name = %q, want %q", missing[0].name, want)
			}
			if !strings.Contains(missing[0].installHint, "install a bd 1.3.x or 1.4.x release") {
				t.Fatalf("installHint = %q, want the supported-series hint", missing[0].installHint)
			}
		})
	}
}

func TestCheckHardDependenciesAcceptsSupportedBdSeries(t *testing.T) {
	for _, version := range []string{"1.3.0-rc.2", "1.3.0", "1.3.4", "1.4.0-rc.4", "1.4.0", "1.4.9"} {
		t.Run(version, func(t *testing.T) {
			stubBdRangeDeps(t, "bd version "+version, "dolt version 2.8.0")
			if missing := checkHardDependencies(t.TempDir()); len(missing) != 0 {
				t.Fatalf("bd %s: missing = %#v, want none", version, missing)
			}
		})
	}
}

func TestCheckHardDependenciesAllowsUnparseableBdVersion(t *testing.T) {
	stubBdRangeDeps(t, "bd version dev", "dolt version "+doltMinVersion)
	if missing := checkHardDependencies(t.TempDir()); len(missing) != 0 {
		t.Fatalf("missing = %#v, want none for an unrecognized bd version", missing)
	}
}

func TestCheckHardDependenciesRequiresDolt26OnlyForBd14(t *testing.T) {
	if compareVersions(doltMinVersion, bd14DoltMinVersion) >= 0 {
		t.Fatalf("doltMinVersion %s already meets %s; the conditional floor is untestable", doltMinVersion, bd14DoltMinVersion)
	}
	t.Run("bd 1.4 refuses dolt below 2.6.0", func(t *testing.T) {
		stubBdRangeDeps(t, "bd version 1.4.0-rc.4", "dolt version "+doltMinVersion)
		missing := checkHardDependencies(t.TempDir())
		if len(missing) != 1 {
			t.Fatalf("missing = %#v, want only the dolt floor", missing)
		}
		want := "dolt (found v" + doltMinVersion + ", need v" + bd14DoltMinVersion + "+)"
		if missing[0].name != want {
			t.Fatalf("missing[0].name = %q, want %q", missing[0].name, want)
		}
	})
	t.Run("bd 1.4 accepts dolt 2.6.0", func(t *testing.T) {
		stubBdRangeDeps(t, "bd version 1.4.0", "dolt version 2.6.0")
		if missing := checkHardDependencies(t.TempDir()); len(missing) != 0 {
			t.Fatalf("missing = %#v, want none", missing)
		}
	})
	t.Run("bd 1.3 keeps the managed dolt floor", func(t *testing.T) {
		stubBdRangeDeps(t, "bd version 1.3.4", "dolt version "+doltMinVersion)
		if missing := checkHardDependencies(t.TempDir()); len(missing) != 0 {
			t.Fatalf("missing = %#v, want none", missing)
		}
	})
}

func TestCheckHardDependenciesGuardWarnDowngradesBdRangeRefusal(t *testing.T) {
	stubBdRangeDeps(t, "bd version 1.5.0", "dolt version 2.8.0")
	t.Setenv(bdVersionGuardEnv, "warn")
	var warnings []string
	old := bdVersionGuardWarn
	bdVersionGuardWarn = func(msg string) { warnings = append(warnings, msg) }
	t.Cleanup(func() { bdVersionGuardWarn = old })

	if missing := checkHardDependencies(t.TempDir()); len(missing) != 0 {
		t.Fatalf("missing = %#v, want none under %s=warn", missing, bdVersionGuardEnv)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "v1.5.0") || !strings.Contains(warnings[0], bdVersionGuardEnv+"=warn") {
		t.Fatalf("warnings = %q, want one naming v1.5.0 and %s=warn", warnings, bdVersionGuardEnv)
	}
}

func TestCheckHardDependenciesGuardIgnoresOtherValues(t *testing.T) {
	stubBdRangeDeps(t, "bd version 1.5.0", "dolt version 2.8.0")
	t.Setenv(bdVersionGuardEnv, "off")
	if missing := checkHardDependencies(t.TempDir()); len(missing) != 1 {
		t.Fatalf("missing = %#v, want the bd refusal: only %s=warn relaxes the guard", missing, bdVersionGuardEnv)
	}
}

func TestCheckHardDependenciesReadsBdVersionOnce(t *testing.T) {
	stubBdRangeDeps(t, "bd version 1.4.0", "dolt version 2.8.0")
	inner := initRunVersion
	calls := 0
	initRunVersion = func(binary string, flags ...string) (string, error) {
		if binary == "bd" {
			calls++
		}
		return inner(binary, flags...)
	}
	checkHardDependencies(t.TempDir())
	if calls != 1 {
		t.Fatalf("bd version ran %d times, want 1", calls)
	}
}

// Under bd's json setting (BD_JSON, or `json: true` in the user's or a
// scope's bd config), `bd version` prints JSON unless --json is on its
// command line, and JSON classifies as no version, which the range check
// passes. checkHardDependencies reads bd's version with --json=false, and
// dolt's with a plain `dolt version`.
func TestCheckHardDependenciesReadsBdVersionAsText(t *testing.T) {
	stubBdRangeDeps(t, "bd version 1.5.0", "dolt version 2.8.0")
	inner := initRunVersion
	flags := map[string][]string{}
	initRunVersion = func(binary string, f ...string) (string, error) {
		flags[binary] = append(flags[binary], f...)
		if binary == "bd" && strings.Join(f, " ") != bdVersionTextFlag {
			return "{", nil // the first line of bd's JSON
		}
		return inner(binary, f...)
	}
	missing := checkHardDependencies(t.TempDir())
	if len(missing) != 1 || !strings.HasPrefix(missing[0].name, "bd (found v1.5.0;") {
		t.Fatalf("missing = %#v, want the bd 1.5.0 range refusal", missing)
	}
	if got := strings.Join(flags["bd"], " "); got != bdVersionTextFlag {
		t.Fatalf("bd version flags = %q, want %q", got, bdVersionTextFlag)
	}
	if got := flags["dolt"]; len(got) != 0 {
		t.Fatalf("dolt version flags = %q, want a plain dolt version", got)
	}
}

// A city that pins its bd has checkHardDependencies read the pin, and that
// read pins bd's text output just as the read of the bd on PATH does.
func TestCheckHardDependenciesReadsThePinnedBdVersionAsText(t *testing.T) {
	p := stubBDPair(t, "bd version 1.3.4", "bd version 1.4.0")
	p.doltLine = "dolt version " + bd14DoltMinVersion
	cityPath := p.pinnedCity(t)
	inner := initRunVersion
	flags := map[string][]string{}
	initRunVersion = func(binary string, f ...string) (string, error) {
		flags[binary] = append(flags[binary], strings.Join(f, " "))
		return inner(binary, f...)
	}
	t.Cleanup(func() { initRunVersion = inner })
	if missing := checkHardDependencies(cityPath); len(missing) != 0 {
		t.Fatalf("missing = %#v, want none for a pinned bd 1.4.0 and Dolt %s", missing, bd14DoltMinVersion)
	}
	if got := strings.Join(flags[p.pinBD], ","); got != bdVersionTextFlag {
		t.Fatalf("pinned bd version flags = %q, want one read with %q", got, bdVersionTextFlag)
	}
	if got := strings.Join(flags["dolt"], ","); got != "" {
		t.Fatalf("dolt version flags = %q, want a plain dolt version", got)
	}
}

// bd v0.19.0 to v0.21.2 declared --json on a few subcommands only, so cobra
// refuses gc's `bd version --json=false` as an unknown flag. gc reads such a
// bd again without the flag: gc start's floor check and the supervisor's
// range gate still refuse it, as they did before gc passed the flag. A text
// read that fails any other way is not read again (its error stands), and gc
// start's dependency check runs it once.
func TestBdVersionReadRetriesABdWithoutRootJSONFlag(t *testing.T) {
	production := initRunVersion
	for _, tt := range []struct {
		name, stderr string
		wantMissing  string // gc start's bd refusal; "" = none
		wantRuns     []string
	}{
		{
			name:        "unknown flag",
			stderr:      "Error: unknown flag: --json",
			wantMissing: "bd (found v0.20.0; this gc supports bd >= 1.3.0 and < 1.5.0)",
			wantRuns:    []string{"version --json=false", "version"},
		},
		{
			name:     "any other failure",
			stderr:   "Error: failed to open database: lock held",
			wantRuns: []string{"version --json=false"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bd := filepath.Join(t.TempDir(), "bd")
			writeExecutable(t, bd, `#!/bin/sh
printf '%s\n' "$*" >> "$0.argv"
for arg in "$@"; do
  if [ "$arg" = --json=false ]; then
    echo '`+tt.stderr+`' >&2
    exit 1
  fi
done
echo 'bd version 0.20.0 (dev)'
`)
			runs := func() []string {
				t.Helper()
				data, err := os.ReadFile(bd + ".argv")
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(bd + ".argv"); err != nil {
					t.Fatal(err)
				}
				return strings.Split(strings.TrimSpace(string(data)), "\n")
			}
			stubBdRangeDeps(t, "", "dolt version "+doltMinVersion)
			stubbed := initRunVersion
			initRunVersion = func(binary string, flags ...string) (string, error) {
				if binary == "bd" {
					return production(bd, flags...)
				}
				return stubbed(binary, flags...)
			}

			// gc start's dependency check reads bd once (it reuses the line).
			missing := checkHardDependencies(t.TempDir())
			if tt.wantMissing == "" {
				if len(missing) != 0 {
					t.Fatalf("missing = %#v, want none (an unread bd version skips the floor)", missing)
				}
				if got := runs(); strings.Join(got, "|") != "version --json=false" {
					t.Fatalf("bd runs = %q, want one text read", got)
				}
			} else {
				if len(missing) != 1 || missing[0].name != tt.wantMissing {
					t.Fatalf("missing = %#v, want %q", missing, tt.wantMissing)
				}
				if got := runs(); strings.Join(got, "|") != strings.Join(tt.wantRuns, "|") {
					t.Fatalf("bd runs = %q, want %q", got, tt.wantRuns)
				}
			}

			// The supervisor's range gate, through the version cache.
			resetBDVersionCache()
			t.Cleanup(resetBDVersionCache)
			oldStat := bdVersionStat
			bdVersionStat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
			t.Cleanup(func() { bdVersionStat = oldStat })
			err := supervisorCheckBDRange(t.TempDir(), "c", io.Discard)
			if (err != nil) != (tt.wantMissing != "") {
				t.Fatalf("supervisor range gate = %v, want a refusal: %v", err, tt.wantMissing != "")
			}
			if err != nil && !strings.Contains(err.Error(), "bd v0.20.0 is not supported") {
				t.Fatalf("supervisor range gate = %v, want the bd v0.20.0 refusal", err)
			}
			if got := runs(); strings.Join(got, "|") != strings.Join(tt.wantRuns, "|") {
				t.Fatalf("supervisor bd runs = %q, want %q", got, tt.wantRuns)
			}
		})
	}
}

type fakeBDFileInfo struct {
	size    int64
	modTime time.Time
}

func (f fakeBDFileInfo) Name() string       { return "bd" }
func (f fakeBDFileInfo) Size() int64        { return f.size }
func (f fakeBDFileInfo) Mode() fs.FileMode  { return 0o755 }
func (f fakeBDFileInfo) ModTime() time.Time { return f.modTime }
func (f fakeBDFileInfo) IsDir() bool        { return false }
func (f fakeBDFileInfo) Sys() any           { return nil }

func TestCachedBDVersionInvalidatesOnBinaryChange(t *testing.T) {
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)

	oldLookPath := initLookPath
	initLookPath = func(string) (string, error) { return "/opt/bin/bd", nil }
	t.Cleanup(func() { initLookPath = oldLookPath })

	info := fakeBDFileInfo{size: 100, modTime: time.Unix(1_700_000_000, 0)}
	oldStat := bdVersionStat
	bdVersionStat = func(string) (os.FileInfo, error) { return info, nil }
	t.Cleanup(func() { bdVersionStat = oldStat })

	line := "bd version 1.3.4"
	calls := 0
	oldRunVersion := initRunVersion
	initRunVersion = func(string, ...string) (string, error) {
		calls++
		return line, nil
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	v, err := cachedBDVersion("bd")
	if err != nil || v.Version != "1.3.4" {
		t.Fatalf("first read = (%+v, %v), want 1.3.4", v, err)
	}
	if _, err := cachedBDVersion("bd"); err != nil || calls != 1 {
		t.Fatalf("second read with an unchanged binary ran bd %d times (err %v), want 1", calls, err)
	}

	// brew upgrade: same path, new mtime.
	line = "bd version 1.4.0"
	info.modTime = info.modTime.Add(time.Hour)
	v, err = cachedBDVersion("bd")
	if err != nil || v.Version != "1.4.0" || calls != 2 {
		t.Fatalf("read after mtime change = (%+v, %v) calls=%d, want 1.4.0 after a re-read", v, err, calls)
	}

	// Same mtime, different size.
	line = "bd version 1.4.1"
	info.size = 200
	if v, _ = cachedBDVersion("bd"); v.Version != "1.4.1" || calls != 3 {
		t.Fatalf("read after size change = %+v calls=%d, want 1.4.1 after a re-read", v, calls)
	}
}

// stubBDVersionLines answers `bd version` for the bd on PATH (ambient) and
// for each executable in byPath, with an empty version cache and a stable
// fingerprint per binary.
func stubBDVersionLines(t *testing.T, ambient string, byPath map[string]string) {
	t.Helper()
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		if filepath.IsAbs(name) {
			return name, nil
		}
		return "/usr/bin/bd", nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })
	oldStat := bdVersionStat
	bdVersionStat = func(string) (os.FileInfo, error) {
		return fakeBDFileInfo{size: 1, modTime: time.Unix(1_700_000_000, 0)}, nil
	}
	t.Cleanup(func() { bdVersionStat = oldStat })
	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		if binary == "bd" {
			return ambient, nil
		}
		if line, ok := byPath[binary]; ok {
			return line, nil
		}
		return "", fmt.Errorf("unexpected version read of %q", binary)
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })
}

// writeBDPinnedCity writes a city whose city.toml pins workspace.env BD_BIN to
// a fresh executable, and returns the city and the pinned path.
func writeBDPinnedCity(t *testing.T) (string, string) {
	t.Helper()
	cityPath := t.TempDir()
	pinned := filepath.Join(t.TempDir(), "bd")
	if err := os.WriteFile(pinned, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	toml := fmt.Sprintf("[workspace]\nname = \"pinned\"\n\n[workspace.env]\nBD_BIN = %q\n", pinned)
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	return cityPath, pinned
}

func TestCachedBDVersionReportsMissingBd(t *testing.T) {
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	oldLookPath := initLookPath
	initLookPath = func(string) (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { initLookPath = oldLookPath })
	if _, err := cachedBDVersion("bd"); err == nil {
		t.Fatal("cachedBDVersion error = nil, want bd not found")
	}
}

func TestBDVersionRangeDoctorReport(t *testing.T) {
	for _, tt := range []struct {
		name       string
		line       string
		guard      string
		wantStatus doctor.CheckStatus
		wantMsg    string
	}{
		{name: "bd 1.3 ok", line: "bd version 1.3.4", wantStatus: doctor.StatusOK, wantMsg: "bd 1.3.4 (supported)"},
		{name: "bd 1.4 ok", line: "bd version 1.4.0-rc.4 (Build: x)", wantStatus: doctor.StatusOK, wantMsg: "bd 1.4.0-rc.4 (supported; uses the bd CLI for all stores)"},
		{name: "bd 1.5 error", line: "bd version 1.5.0", wantStatus: doctor.StatusError, wantMsg: "v1.5.0"},
		{name: "bd 1.2 error", line: "bd version 1.2.2", wantStatus: doctor.StatusError, wantMsg: "v1.2.2"},
		{name: "bd 1.5 guard warn", line: "bd version 1.5.0", guard: "warn", wantStatus: doctor.StatusWarning, wantMsg: bdVersionGuardEnv + "=warn"},
		{name: "unparseable warn", line: "bd version dev", wantStatus: doctor.StatusWarning, wantMsg: "not recognized"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resetBDVersionCache()
			t.Cleanup(resetBDVersionCache)
			t.Setenv(bdVersionGuardEnv, tt.guard)
			oldLookPath := initLookPath
			initLookPath = func(string) (string, error) { return "/opt/bin/bd", nil }
			t.Cleanup(func() { initLookPath = oldLookPath })
			oldStat := bdVersionStat
			bdVersionStat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
			t.Cleanup(func() { bdVersionStat = oldStat })
			oldRunVersion := initRunVersion
			initRunVersion = func(string, ...string) (string, error) { return tt.line, nil }
			t.Cleanup(func() { initRunVersion = oldRunVersion })

			res := newBDVersionRangeDoctorCheck(t.TempDir()).Run(&doctor.CheckContext{})
			if res.Name != "bd-version-range" {
				t.Fatalf("Name = %q, want bd-version-range", res.Name)
			}
			if res.Status != tt.wantStatus || !strings.Contains(res.Message, tt.wantMsg) {
				t.Fatalf("result = %+v, want status %v with message containing %q", res, tt.wantStatus, tt.wantMsg)
			}
		})
	}
}

// stubOutOfRangeBdForCommands answers bd 1.5.0 and fails the test if the Dolt
// identity probe runs, which would mean the range refusal was skipped.
func stubOutOfRangeBdForCommands(t *testing.T) {
	t.Helper()
	t.Setenv("BD_BIN", "")
	t.Setenv(bdVersionGuardEnv, "")
	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	t.Cleanup(func() { initLookPath = oldLookPath })
	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		switch binary {
		case "bd":
			return "bd version 1.5.0 (x)", nil
		case "dolt":
			return "dolt version 2.8.0", nil
		default:
			return binary + " version", nil
		}
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })
	oldDoltConfigGet := initRunDoltConfigGet
	initRunDoltConfigGet = func(context.Context, string) (string, error) {
		t.Fatal("Dolt identity probed: the bd range refusal did not stop the command")
		return "", nil
	}
	t.Cleanup(func() { initRunDoltConfigGet = oldDoltConfigGet })
}

const wantBd150RefusalLine = "  - bd (found v1.5.0; this gc supports bd >= 1.3.0 and < 1.5.0)\n    Install: " + bdOutOfRangeInstallHint

func TestDoStartRefusesOutOfRangeBd(t *testing.T) {
	clearInheritedBeadsEnv(t)
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_DOLT", "")
	stubOutOfRangeBdForCommands(t)
	cityPath := writeBootstrappedManagedBdCity(t)

	var stdout, stderr bytes.Buffer
	if code := doStart([]string{cityPath}, true, &stdout, &stderr); code != 1 {
		t.Fatalf("doStart code = %d, want 1; stderr=%q", code, stderr.String())
	}
	text := stderr.String()
	for _, want := range []string{"gc start: missing required dependencies:", wantBd150RefusalLine} {
		if !strings.Contains(text, want) {
			t.Fatalf("stderr missing %q:\n%s", want, text)
		}
	}
}

func TestFinalizeInitRefusesOutOfRangeBd(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "bd")
	stubOutOfRangeBdForCommands(t)
	cityPath := writeBootstrappedManagedBdCity(t)

	var stdout, stderr bytes.Buffer
	if code := finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{commandName: "gc init", noStart: true}); code != 1 {
		t.Fatalf("finalizeInit = %d, want 1; stderr=%q", code, stderr.String())
	}
	text := stderr.String()
	for _, want := range []string{"gc init: missing required dependencies:", wantBd150RefusalLine} {
		if !strings.Contains(text, want) {
			t.Fatalf("stderr missing %q:\n%s", want, text)
		}
	}
}

// bdPair is a bd on PATH plus a second bd a city can pin in workspace.env.
// Both are real executables that never run: `<binary> version` answers come
// from the lines below, keyed by the executable gc asks for, so a test sees
// which bd gc classified.
type bdPair struct {
	pathBD, pinBD     string
	pathLine, pinLine string
	doltLine          string

	mu    sync.Mutex
	reads map[string]int
}

// stubBDPair puts a bd answering pathLine on PATH and a bd answering pinLine
// where a city can pin it. Every other dependency resolves under /usr/bin;
// dolt answers doltLine (2.8.0 unless the test changes it).
func stubBDPair(t *testing.T, pathLine, pinLine string) *bdPair {
	t.Helper()
	p := &bdPair{
		pathBD:   filepath.Join(t.TempDir(), "bd"),
		pinBD:    filepath.Join(t.TempDir(), "bd"),
		pathLine: pathLine,
		pinLine:  pinLine,
		doltLine: "dolt version 2.8.0",
		reads:    map[string]int{},
	}
	writeExecutable(t, p.pathBD, "#!/bin/sh\nexit 1\n")
	writeExecutable(t, p.pinBD, "#!/bin/sh\nexit 1\n")
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("BD_BIN", "")
	t.Setenv(bdVersionGuardEnv, "")
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	// Both bds are real files, so their fingerprints are real: TestMain's
	// failing stat would read every version uncached.
	oldStat := bdVersionStat
	bdVersionStat = os.Stat
	t.Cleanup(func() { bdVersionStat = oldStat })
	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		switch {
		case name == "bd":
			return p.pathBD, nil
		case filepath.IsAbs(name):
			return name, nil
		}
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })
	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.reads[binary]++
		switch binary {
		case "bd":
			return p.pathLine, nil
		case p.pinBD:
			return p.pinLine, nil
		case "dolt":
			return p.doltLine, nil
		}
		return binary + " version", nil
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })
	return p
}

// readsOf reports how many times gc ran `<binary> version`.
func (p *bdPair) readsOf(binary string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reads[binary]
}

// pinIn makes the city at cityPath pin p.pinBD through workspace.env BD_BIN.
func (p *bdPair) pinIn(t *testing.T, cityPath string) {
	t.Helper()
	path := filepath.Join(cityPath, "city.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, fmt.Sprintf("\n[workspace.env]\nBD_BIN = %q\n", p.pinBD)...)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// pinnedCity returns a new city that pins p.pinBD.
func (p *bdPair) pinnedCity(t *testing.T) string {
	t.Helper()
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"pinned\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.pinIn(t, cityPath)
	return cityPath
}

func TestCityBDBinaryResolvesTheCitysPin(t *testing.T) {
	p := stubBDPair(t, "bd version 1.3.4", "bd version 1.4.0")
	if got := cityBDBinary(t.TempDir()); got != "bd" {
		t.Fatalf("cityBDBinary(no city.toml) = %q, want bd from PATH", got)
	}
	if got := cityBDBinary(p.pinnedCity(t)); got != p.pinBD {
		t.Fatalf("cityBDBinary(workspace.env BD_BIN) = %q, want the pin %q", got, p.pinBD)
	}

	pathPinned := t.TempDir()
	cityTOML := fmt.Sprintf("[workspace]\nname = \"pinned\"\n[workspace.env]\nPATH = %q\n", filepath.Dir(p.pinBD))
	if err := os.WriteFile(filepath.Join(pathPinned, "city.toml"), []byte(cityTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := cityBDBinary(pathPinned); got != p.pinBD {
		t.Fatalf("cityBDBinary(workspace.env PATH) = %q, want the pin %q", got, p.pinBD)
	}

	// The store commands refuse a pin that does not resolve, naming it; the
	// range check meanwhile judges bd on PATH.
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "city.toml"), []byte("[workspace]\nname = \"pinned\"\n[workspace.env]\nBD_BIN = \"relative/bd\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := cityBDBinary(broken); got != "bd" {
		t.Fatalf("cityBDBinary(unresolvable pin) = %q, want bd from PATH", got)
	}
}

// A city that pins bd in workspace.env runs that bd, so `gc init` and
// `gc start` judge the pin, and the Dolt floor it selects, not the bd on PATH.
func TestCheckHardDependenciesJudgesThePinnedBD(t *testing.T) {
	t.Run("supported pin, unsupported bd on PATH", func(t *testing.T) {
		p := stubBDPair(t, "bd version 1.5.0", "bd version 1.4.0")
		if missing := checkHardDependencies(p.pinnedCity(t)); len(missing) != 0 {
			t.Fatalf("missing = %#v, want none: the city runs its pinned bd 1.4.0", missing)
		}
		if n := p.readsOf("bd"); n != 0 {
			t.Fatalf("the bd on PATH was read %d times; the city does not run it", n)
		}
	})
	t.Run("unsupported pin, supported bd on PATH", func(t *testing.T) {
		p := stubBDPair(t, "bd version 1.3.4", "bd version 1.5.0")
		missing := checkHardDependencies(p.pinnedCity(t))
		want := "bd (found v1.5.0; this gc supports bd >= 1.3.0 and < 1.5.0)"
		if len(missing) != 1 || missing[0].name != want {
			t.Fatalf("missing = %#v, want only %q", missing, want)
		}
		if !strings.Contains(missing[0].installHint, p.pinBD) {
			t.Fatalf("installHint = %q, want it to name the pin %s: another bd on PATH would not help", missing[0].installHint, p.pinBD)
		}
	})
	t.Run("a pinned bd 1.4 sets the Dolt floor", func(t *testing.T) {
		p := stubBDPair(t, "bd version 1.3.4", "bd version 1.4.0")
		p.doltLine = "dolt version " + doltMinVersion
		missing := checkHardDependencies(p.pinnedCity(t))
		want := "dolt (found v" + doltMinVersion + ", need v" + bd14DoltMinVersion + "+)"
		if len(missing) != 1 || missing[0].name != want {
			t.Fatalf("missing = %#v, want only %q", missing, want)
		}
	})
}

func TestBDVersionRangeDoctorCheckJudgesThePinnedBD(t *testing.T) {
	t.Run("unsupported pin, supported bd on PATH", func(t *testing.T) {
		p := stubBDPair(t, "bd version 1.3.4", "bd version 1.5.0")
		res := newBDVersionRangeDoctorCheck(p.pinnedCity(t)).Run(&doctor.CheckContext{})
		if res.Status != doctor.StatusError || !strings.Contains(res.Message, "v1.5.0") || !strings.Contains(res.FixHint, p.pinBD) {
			t.Fatalf("result = %+v, want an error for the pinned bd 1.5.0 whose fix names %s", res, p.pinBD)
		}
	})
	t.Run("supported pin, unsupported bd on PATH", func(t *testing.T) {
		p := stubBDPair(t, "bd version 1.5.0", "bd version 1.4.0")
		res := newBDVersionRangeDoctorCheck(p.pinnedCity(t)).Run(&doctor.CheckContext{})
		if res.Status != doctor.StatusOK || !strings.Contains(res.Message, "bd 1.4.0") {
			t.Fatalf("result = %+v, want OK for the pinned bd 1.4.0", res)
		}
	})
}

// Cities that pin different bds keep one verdict each: alternating between
// two unchanged binaries never re-runs `bd version`.
func TestCachedBDVersionKeepsAVerdictPerBinary(t *testing.T) {
	p := stubBDPair(t, "bd version 1.3.4", "bd version 1.4.0")
	for range 2 {
		if v, err := cachedBDVersion("bd"); err != nil || v.Version != "1.3.4" {
			t.Fatalf("bd on PATH = (%+v, %v), want 1.3.4", v, err)
		}
		if v, err := cachedBDVersion(p.pinBD); err != nil || v.Version != "1.4.0" {
			t.Fatalf("pinned bd = (%+v, %v), want 1.4.0", v, err)
		}
	}
	if path, pin := p.readsOf("bd"), p.readsOf(p.pinBD); path != 1 || pin != 1 {
		t.Fatalf("bd version reads: PATH %d, pin %d; want one per unchanged binary", path, pin)
	}
}

// A city that pins bd in [workspace.env] runs that bd for every store command,
// so the supervisor judges the pin as gc init and gc start do, not the first
// bd on its own PATH: a supported pin is accepted under an unsupported PATH
// bd, and an unsupported pin is refused under a supported one, with a fix
// that names the pin (the operator's own `bd version` reports PATH's bd). The
// GC_BD_VERSION_GUARD=warn warnings of gc start and the supervisor have no
// fix to name the pin in, so they name it themselves.
func TestBDRangeChecksJudgeTheCityPinnedBd(t *testing.T) {
	t.Run("supported pin, unsupported bd on PATH", func(t *testing.T) {
		p := stubBDPair(t, "bd version 1.5.0", "bd version 1.3.4")
		var stderr bytes.Buffer
		if err := supervisorCheckBDRange(p.pinnedCity(t), "c", &stderr); err != nil || stderr.Len() != 0 {
			t.Fatalf("a city pinning bd 1.3.4 = (%v, %q), want accepted silently whatever bd is on PATH", err, stderr.String())
		}
		if n := p.readsOf("bd"); n != 0 {
			t.Fatalf("the bd on PATH was read %d times; the city does not run it", n)
		}
	})
	t.Run("unsupported pin, supported bd on PATH", func(t *testing.T) {
		p := stubBDPair(t, "bd version 1.3.4", "bd version 1.5.0")
		cityPath := p.pinnedCity(t)
		err := supervisorCheckBDRange(cityPath, "c", &bytes.Buffer{})
		if err == nil {
			t.Fatal("a city pinning bd 1.5.0 was accepted for the supported bd on PATH")
		}
		for _, want := range []string{"bd v1.5.0 is not supported: this gc supports bd >= 1.3.0 and < 1.5.0", bdOutOfRangeFixHint(p.pinBD), p.pinBD} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("supervisor refusal %q lacks %q", err, want)
			}
		}
		if got := classifyInitFailureMessage("init: " + err.Error()); got != initFailureStructural {
			t.Fatalf("the pinned refusal classifies as %v, want structural", got)
		}

		t.Setenv(bdVersionGuardEnv, "warn")
		var stderr bytes.Buffer
		if err := supervisorCheckBDRange(cityPath, "c", &stderr); err != nil {
			t.Fatalf("supervisorCheckBDRange under %s=warn: %v", bdVersionGuardEnv, err)
		}
		want := "gc supervisor: city 'c': warning: bd v1.5.0 at " + p.pinBD + " is not supported: this gc supports bd >= 1.3.0 and < 1.5.0; continuing because GC_BD_VERSION_GUARD=warn"
		if got := strings.TrimSpace(stderr.String()); got != want {
			t.Fatalf("supervisor warning = %q, want %q", got, want)
		}
		var warnings []string
		oldWarn := bdVersionGuardWarn
		bdVersionGuardWarn = func(msg string) { warnings = append(warnings, msg) }
		t.Cleanup(func() { bdVersionGuardWarn = oldWarn })
		if missing := checkHardDependencies(cityPath); len(missing) != 0 {
			t.Fatalf("missing = %#v, want none under %s=warn", missing, bdVersionGuardEnv)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "bd v1.5.0 at "+p.pinBD+" is outside the supported range") {
			t.Fatalf("warnings = %q, want one naming the pin %s", warnings, p.pinBD)
		}
	})
	for _, tt := range []struct {
		name     string
		pathLine string
		pinLine  string
		doltLine string
	}{
		{
			name:     "pinned bd 1.4 under a PATH bd 1.5",
			pathLine: "bd version 1.5.0",
			pinLine:  "bd version 1.4.0",
			doltLine: "dolt version " + bd14DoltMinVersion,
		},
		{
			name:     "pinned bd 1.3.4 under a PATH bd 1.4 keeps the bd 1.3 Dolt floor",
			pathLine: "bd version 1.4.0",
			pinLine:  "bd version 1.3.4",
			doltLine: "dolt version " + doltMinVersion,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := stubBDPair(t, tt.pathLine, tt.pinLine)
			p.doltLine = tt.doltLine
			cityPath := p.pinnedCity(t)
			if missing := checkHardDependencies(cityPath); len(missing) != 0 {
				t.Fatalf("checkHardDependencies missing = %#v, want none for the pinned bd", missing)
			}
			if err := supervisorCheckBDRange(cityPath, "c", &bytes.Buffer{}); err != nil {
				t.Fatalf("supervisorCheckBDRange = %v, want the pinned bd accepted", err)
			}
			res := newBDVersionRangeDoctorCheck(cityPath).Run(&doctor.CheckContext{})
			pinVersion := strings.TrimPrefix(tt.pinLine, "bd version ")
			if res.Status == doctor.StatusError || !strings.Contains(res.Message, pinVersion) {
				t.Fatalf("doctor result = %+v, want no error, reporting the pinned bd %s", res, pinVersion)
			}
		})
	}
}

// gc init installs a city's remote imports only after its dependency gate, and
// runs the store init after that. A city importing a remote pack that is not
// installed yet is still refused an out-of-range bd at the gate, before the
// install and the store init.
func TestFinalizeInitRefusesOutOfRangeBdBeforeInstallingImports(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "bd")
	stubOutOfRangeBdForCommands(t)
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	cityPath := writeBootstrappedManagedBdCity(t)
	tomlPath := filepath.Join(cityPath, "city.toml")
	cityTOML, err := os.ReadFile(tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tomlPath, append(cityTOML, uninstalledRemoteImportTOML...), 0o644); err != nil {
		t.Fatal(err)
	}
	oldInstall := ensureInitRemoteImportsInstalled
	ensureInitRemoteImportsInstalled = func(string) error {
		t.Error("gc init installed the city's imports: the bd range refusal did not stop it first")
		return errors.New("imports installed after an out-of-range bd")
	}
	t.Cleanup(func() { ensureInitRemoteImportsInstalled = oldInstall })

	var stdout, stderr bytes.Buffer
	if code := finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{commandName: "gc init", noStart: true, skipProviderReadiness: true}); code != 1 {
		t.Fatalf("finalizeInit = %d, want 1; stderr=%q", code, stderr.String())
	}
	text := stderr.String()
	for _, want := range []string{"gc init: missing required dependencies:", wantBd150RefusalLine} {
		if !strings.Contains(text, want) {
			t.Fatalf("stderr missing %q:\n%s", want, text)
		}
	}
}
