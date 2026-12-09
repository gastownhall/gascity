package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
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
}

// stubBdRangeDeps makes every dependency present and answers `<bin> version`
// with the given bd and dolt lines.
func stubBdRangeDeps(t *testing.T, bdLine, doltLine string) {
	t.Helper()
	t.Setenv("GC_BEADS", "bd")
	t.Setenv(bdVersionGuardEnv, "")
	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	t.Cleanup(func() { initLookPath = oldLookPath })
	oldRunVersion := initRunVersion
	initRunVersion = func(binary string) (string, error) {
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
	initRunVersion = func(binary string) (string, error) {
		if binary == "bd" {
			calls++
		}
		return inner(binary)
	}
	checkHardDependencies(t.TempDir())
	if calls != 1 {
		t.Fatalf("bd version ran %d times, want 1", calls)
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
	initRunVersion = func(string) (string, error) {
		calls++
		return line, nil
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	v, err := cachedBDVersion()
	if err != nil || v.Version != "1.3.4" {
		t.Fatalf("first read = (%+v, %v), want 1.3.4", v, err)
	}
	if _, err := cachedBDVersion(); err != nil || calls != 1 {
		t.Fatalf("second read with an unchanged binary ran bd %d times (err %v), want 1", calls, err)
	}

	// brew upgrade: same path, new mtime.
	line = "bd version 1.4.0"
	info.modTime = info.modTime.Add(time.Hour)
	v, err = cachedBDVersion()
	if err != nil || v.Version != "1.4.0" || calls != 2 {
		t.Fatalf("read after mtime change = (%+v, %v) calls=%d, want 1.4.0 after a re-read", v, err, calls)
	}

	// Same mtime, different size.
	line = "bd version 1.4.1"
	info.size = 200
	if v, _ = cachedBDVersion(); v.Version != "1.4.1" || calls != 3 {
		t.Fatalf("read after size change = %+v calls=%d, want 1.4.1 after a re-read", v, calls)
	}
}

func TestCachedBDVersionDoesNotCacheErrors(t *testing.T) {
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)

	oldLookPath := initLookPath
	initLookPath = func(string) (string, error) { return "/opt/bin/bd", nil }
	t.Cleanup(func() { initLookPath = oldLookPath })
	oldStat := bdVersionStat
	bdVersionStat = func(string) (os.FileInfo, error) { return fakeBDFileInfo{size: 1}, nil }
	t.Cleanup(func() { bdVersionStat = oldStat })

	fail := true
	oldRunVersion := initRunVersion
	initRunVersion = func(string) (string, error) {
		if fail {
			return "", errors.New("timed out")
		}
		return "bd version 1.3.4", nil
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	if _, err := cachedBDVersion(); err == nil {
		t.Fatal("cachedBDVersion error = nil, want the bd version failure")
	}
	fail = false
	if v, err := cachedBDVersion(); err != nil || v.Version != "1.3.4" {
		t.Fatalf("read after a failure = (%+v, %v), want a fresh 1.3.4", v, err)
	}
}

func TestCachedBDVersionReportsMissingBd(t *testing.T) {
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	oldLookPath := initLookPath
	initLookPath = func(string) (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { initLookPath = oldLookPath })
	if _, err := cachedBDVersion(); err == nil {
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
			initRunVersion = func(string) (string, error) { return tt.line, nil }
			t.Cleanup(func() { initRunVersion = oldRunVersion })

			res := newBDVersionRangeDoctorCheck().Run(&doctor.CheckContext{})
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
	t.Setenv(bdVersionGuardEnv, "")
	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	t.Cleanup(func() { initLookPath = oldLookPath })
	oldRunVersion := initRunVersion
	initRunVersion = func(binary string) (string, error) {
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
