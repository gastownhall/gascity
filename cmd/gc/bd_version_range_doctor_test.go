package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"golang.org/x/mod/semver"
)

// bdReleaseInSupportedRange states the supported range independently of the
// classifier: a release (prerelease stripped) in [bdSupportedMin,
// bdSupportedMaxExclusive).
func bdReleaseInSupportedRange(release string) bool {
	v := "v" + release
	return semver.Compare(v, "v"+bdSupportedMin) >= 0 && semver.Compare(v, "v"+bdSupportedMaxExclusive) < 0
}

// The version-line table of PHASE3 §8 through the doctor check, against the
// range this gc supports today (bdSupportedMin .. bdSupportedMaxExclusive):
// outside it is an ERROR whose message and fix come from the bd version
// policy, inside it is OK, and a version that cannot be read or parsed is a
// WARNING, never an ERROR.
func TestBDVersionRangeDoctorCheckClassifiesVersionLines(t *testing.T) {
	for _, tt := range []struct {
		line       string
		readErr    error
		version    string // parsed version; "" = unparsed or unread
		release    string // release core, for the range
		wantStatus doctor.CheckStatus
	}{
		{line: "bd version 1.2.2", version: "1.2.2", release: "1.2.2"},
		{line: "bd version 1.3.4", version: "1.3.4", release: "1.3.4"},
		{line: "bd version 1.4.0-rc.4 (Build: release/1.4.0@7c0e969e2)", version: "1.4.0-rc.4", release: "1.4.0"},
		{line: "bd version 1.4.0", version: "1.4.0", release: "1.4.0"},
		{line: "bd version 1.4.9", version: "1.4.9", release: "1.4.9"},
		{line: "bd version 1.5.0-rc.1", version: "1.5.0-rc.1", release: "1.5.0"},
		{line: "bd version 1.5.0", version: "1.5.0", release: "1.5.0"},
		{line: "bd version 1.5.9", version: "1.5.9", release: "1.5.9"},
		{line: "bd version 1.6.0-rc.1", version: "1.6.0-rc.1", release: "1.6.0"},
		{line: "bd version 1.6.0", version: "1.6.0", release: "1.6.0"},
		{line: "bd version dev", wantStatus: doctor.StatusWarning},
		{line: "", wantStatus: doctor.StatusWarning},
		{readErr: errors.New("exit status 2"), wantStatus: doctor.StatusWarning},
	} {
		name := fmt.Sprintf("%q", tt.line)
		if tt.readErr != nil {
			name = "read error"
		}
		t.Run(name, func(t *testing.T) {
			s := stubBDVersionPolicy(t)
			s.set("bd", tt.line, tt.readErr)
			res := newBDVersionRangeDoctorCheck(t.TempDir()).Run(&doctor.CheckContext{})
			if res.Name != "bd-version-range" {
				t.Fatalf("Name = %q, want bd-version-range", res.Name)
			}
			wantMsg, wantFix := "", ""
			switch {
			case tt.readErr != nil:
				wantMsg = "could not read bd version: " + tt.readErr.Error()
			case tt.version == "":
				wantMsg = fmt.Sprintf("bd version not recognized (%q); supported range not checked", tt.line)
			case bdReleaseInSupportedRange(tt.release):
				tt.wantStatus = doctor.StatusOK
				wantMsg = "bd " + tt.version + " (supported)"
			default:
				tt.wantStatus = doctor.StatusError
				v := classifyBDVersionLine(tt.line)
				wantMsg = bdUnsupportedMessage(v)
				wantFix = bdOutOfRangeFixHint(v, "bd")
				if !strings.Contains(wantMsg, "found v"+tt.version+bdOutOfRangeMarker+bdSupportedMin) {
					t.Fatalf("refusal %q does not name v%s and the supported range", wantMsg, tt.version)
				}
			}
			if res.Status != tt.wantStatus || res.Message != wantMsg || res.FixHint != wantFix {
				t.Fatalf("result = %+v, want status %v, message %q, fix %q", res, tt.wantStatus, wantMsg, wantFix)
			}
		})
	}
}

// Only GC_BD_VERSION_GUARD=warn, exactly, downgrades an out-of-range bd to a
// WARNING; a near-miss spelling leaves the ERROR, and an in-range bd stays OK.
func TestBDVersionRangeDoctorCheckGuardOverride(t *testing.T) {
	outOfRange := "bd version " + bdSupportedMaxExclusive
	for _, tt := range []struct {
		guard      string
		line       string
		wantStatus doctor.CheckStatus
	}{
		{guard: "warn", line: outOfRange, wantStatus: doctor.StatusWarning},
		{guard: "warn", line: "bd version " + bdSupportedMin, wantStatus: doctor.StatusOK},
		{guard: "", line: outOfRange, wantStatus: doctor.StatusError},
		{guard: "WARN", line: outOfRange, wantStatus: doctor.StatusError},
		{guard: " warn", line: outOfRange, wantStatus: doctor.StatusError},
		{guard: "warn ", line: outOfRange, wantStatus: doctor.StatusError},
		{guard: "off", line: outOfRange, wantStatus: doctor.StatusError},
	} {
		t.Run(fmt.Sprintf("%q/%s", tt.guard, tt.line), func(t *testing.T) {
			s := stubBDVersionPolicy(t)
			s.set("bd", tt.line, nil)
			t.Setenv(bdVersionGuardEnv, tt.guard)
			captureBDVersionWarnings(t)
			res := newBDVersionRangeDoctorCheck(t.TempDir()).Run(&doctor.CheckContext{})
			if res.Status != tt.wantStatus {
				t.Fatalf("result = %+v, want status %v", res, tt.wantStatus)
			}
			v := classifyBDVersionLine(tt.line)
			switch tt.wantStatus {
			case doctor.StatusWarning:
				want := bdUnsupportedMessage(v) + " (allowed by " + bdVersionGuardEnv + "=warn)"
				if res.Message != want || res.FixHint != bdOutOfRangeFixHint(v, "bd") {
					t.Fatalf("result = %+v, want message %q with the range fix", res, want)
				}
			case doctor.StatusError:
				if res.Message != bdUnsupportedMessage(v) || strings.Contains(res.Message, "allowed by") {
					t.Fatalf("result = %+v, want the refusal without the override", res)
				}
			}
		})
	}
}

// The check judges the bd the city's stores run (cityBDBinary), not the
// first bd on PATH, and its fix names the pin.
func TestBDVersionRangeDoctorCheckJudgesTheCitysPinnedBD(t *testing.T) {
	t.Setenv("BD_BIN", "")
	pinDir := t.TempDir()
	pin := filepath.Join(pinDir, "bd")
	writeExecutable(t, pin, "#!/bin/sh\nexit 0\n")
	city := t.TempDir()
	body := fmt.Sprintf("[workspace]\nname = \"pinned\"\n[workspace.env]\nBD_BIN = %q\n", pin)
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	inRange := "bd version " + bdSupportedMin
	outOfRange := "bd version " + bdSupportedMaxExclusive

	t.Run("unsupported pin, supported bd on PATH", func(t *testing.T) {
		s := stubBDVersionPolicy(t)
		s.set("bd", inRange, nil)
		s.set(pin, outOfRange, nil)
		res := newBDVersionRangeDoctorCheck(city).Run(&doctor.CheckContext{CityPath: city})
		v := classifyBDVersionLine(outOfRange)
		if res.Status != doctor.StatusError || res.FixHint != bdOutOfRangeFixHint(v, pin) || !strings.Contains(res.FixHint, pin) {
			t.Fatalf("result = %+v, want an error for the pinned bd whose fix names %s", res, pin)
		}
		if n := len(s.runsOf("bd")); n != 0 {
			t.Fatalf("bd on PATH was read %d times; the city does not run it", n)
		}
	})
	t.Run("supported pin, unsupported bd on PATH", func(t *testing.T) {
		s := stubBDVersionPolicy(t)
		s.set("bd", outOfRange, nil)
		s.set(pin, inRange, nil)
		res := newBDVersionRangeDoctorCheck(city).Run(&doctor.CheckContext{CityPath: city})
		if res.Status != doctor.StatusOK || res.Message != "bd "+bdSupportedMin+" (supported)" {
			t.Fatalf("result = %+v, want OK for the pinned bd", res)
		}
		if n := len(s.runsOf("bd")); n != 0 {
			t.Fatalf("bd on PATH was read %d times; the city does not run it", n)
		}
	})
}

// gc doctor registers bd-version-range beside the other bd checks, right
// after beads-role, for a city whose stores run bd, and not for a
// file-backed city, which never runs bd.
func TestBuildDoctorChecksRegistersBDVersionRange(t *testing.T) {
	t.Setenv("GC_DOLT", "skip")
	build := func(t *testing.T, toml string) []string {
		t.Helper()
		cityDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(toml), 0o644); err != nil {
			t.Fatalf("write city.toml: %v", err)
		}
		cfg, err := config.Parse([]byte(toml))
		if err != nil {
			t.Fatalf("parse city.toml: %v", err)
		}
		return doctorCheckNames(buildDoctorChecks(cityDir, cfg, nil, buildDoctorChecksOpts{
			SkipCityDoltCheck:    true,
			SkipManagedDoltCheck: true,
		}))
	}

	t.Run("bd city", func(t *testing.T) {
		t.Setenv("GC_BEADS", "")
		names := build(t, "[workspace]\nname = \"demo\"\n")
		role := doctorCheckIndex(names, "beads-role")
		if role < 0 {
			t.Fatalf("beads-role missing: %v", names)
		}
		if got := doctorCheckIndex(names, "bd-version-range"); got != role+1 {
			t.Fatalf("bd-version-range index = %d, want right after beads-role at %d; names=%v", got, role, names)
		}
	})
	t.Run("file city", func(t *testing.T) {
		t.Setenv("GC_BEADS", "file")
		names := build(t, "[workspace]\nname = \"demo\"\n\n[beads]\nprovider = \"file\"\n")
		if got := doctorCheckIndex(names, "bd-version-range"); got >= 0 {
			t.Fatalf("bd-version-range registered for a file-backed city: %v", names)
		}
	})
}
