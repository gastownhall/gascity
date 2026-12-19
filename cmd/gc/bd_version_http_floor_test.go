package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/doctor"
)

// An http scope (`bd connect`: .beads/metadata.json backend "http") needs bd
// 1.4.0 or newer; bd 1.3.x has no http backend. gc init, gc start, the
// supervisor and gc doctor refuse an older bd there with one line, while a
// Dolt or local city keeps the 1.3.0 floor and its exact old path (#10101
// gc11, the http-gated backport of #9973).

const wantBDHTTPFloorRefusal = "bd v1.3.4 is not supported: this gc supports bd >= 1.4.0 on an http (bd connect) scope; " +
	"install a bd 1.4.x release (brew install beads pins the current release)"

// httpFloorCity returns a city whose own scope is an http scope when http is
// true, and a plain local city otherwise.
func httpFloorCity(t *testing.T, http bool) string {
	t.Helper()
	city := t.TempDir()
	if http {
		writeHTTPScopeMetadata(t, city)
	}
	return city
}

// httpFloorRigCity returns a city whose city scope is local and whose one rig
// is an http scope.
func httpFloorRigCity(t *testing.T) string {
	t.Helper()
	city := t.TempDir()
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"c\"\n\n[beads]\nprovider = \"bd\"\n\n[[rigs]]\nname = \"r\"\npath = \"rigs/r\"\nprefix = \"r\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeHTTPScopeMetadata(t, filepath.Join(city, "rigs", "r"))
	return city
}

func stubBDHTTPFloorDeps(t *testing.T, bdLine string) {
	t.Helper()
	stubBdRangeDeps(t, bdLine, "dolt version "+bd14DoltMinVersion)
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	oldStat := bdVersionStat
	bdVersionStat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	t.Cleanup(func() { bdVersionStat = oldStat })
}

func captureBDVersionGuardWarn(t *testing.T) *[]string {
	t.Helper()
	var got []string
	old := bdVersionGuardWarn
	bdVersionGuardWarn = func(msg string) { got = append(got, msg) }
	t.Cleanup(func() { bdVersionGuardWarn = old })
	return &got
}

func TestCheckHardDependenciesBDHTTPFloor(t *testing.T) {
	for _, tt := range []struct {
		name     string
		city     func(t *testing.T) string
		bd       string
		wantName string // "" = no missing dep
	}{
		{name: "http city bd 1.3.4 refused", city: func(t *testing.T) string { return httpFloorCity(t, true) }, bd: "bd version 1.3.4 (Homebrew)", wantName: wantBDHTTPFloorRefusal},
		{name: "http rig bd 1.3.4 refused", city: httpFloorRigCity, bd: "bd version 1.3.4 (Homebrew)", wantName: wantBDHTTPFloorRefusal},
		{name: "http city bd 1.4.0 accepted", city: func(t *testing.T) string { return httpFloorCity(t, true) }, bd: "bd version 1.4.0 (Homebrew)"},
		{name: "local city bd 1.3.4 unchanged", city: func(t *testing.T) string { return httpFloorCity(t, false) }, bd: "bd version 1.3.4 (Homebrew)"},
		{name: "http city bd 1.5.0 keeps the range refusal", city: func(t *testing.T) string { return httpFloorCity(t, true) }, bd: "bd version 1.5.0", wantName: "bd (found v1.5.0; this gc supports bd >= 1.3.0 and < 1.5.0)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stubBDHTTPFloorDeps(t, tt.bd)
			warned := captureBDVersionGuardWarn(t)
			missing := checkHardDependencies(tt.city(t))
			if tt.wantName == "" {
				if len(missing) != 0 {
					t.Fatalf("missing = %#v, want none", missing)
				}
			} else {
				if len(missing) != 1 || missing[0].name != tt.wantName {
					t.Fatalf("missing = %#v, want one dep named %q", missing, tt.wantName)
				}
				if missing[0].name == wantBDHTTPFloorRefusal && missing[0].installHint != "" {
					t.Fatalf("installHint = %q; the http floor refusal is one line", missing[0].installHint)
				}
			}
			if len(*warned) != 0 {
				t.Fatalf("warnings = %q, want none", *warned)
			}
		})
	}
}

func TestCheckHardDependenciesBDHTTPFloorGuardWarn(t *testing.T) {
	stubBDHTTPFloorDeps(t, "bd version 1.3.4")
	t.Setenv(bdVersionGuardEnv, "warn")
	warned := captureBDVersionGuardWarn(t)
	if missing := checkHardDependencies(httpFloorCity(t, true)); len(missing) != 0 {
		t.Fatalf("missing = %#v, want none under %s", missing, bdVersionGuardOverrideText())
	}
	want := "bd v1.3.4 is not supported: this gc supports bd >= 1.4.0 on an http (bd connect) scope; continuing because GC_BD_VERSION_GUARD=warn"
	if len(*warned) != 1 || (*warned)[0] != want {
		t.Fatalf("warnings = %q, want [%q]", *warned, want)
	}
}

func TestSupervisorBDRangeCheckHTTPFloor(t *testing.T) {
	for _, tt := range []struct {
		name    string
		http    bool
		version string
		warn    bool
		wantErr string
		wantLog string
	}{
		{name: "http bd 1.3.4 refused", http: true, version: "bd version 1.3.4 (Homebrew)", wantErr: wantBDHTTPFloorRefusal},
		{name: "http bd 1.4.0 accepted", http: true, version: "bd version 1.4.0"},
		{name: "local bd 1.3.4 unchanged", version: "bd version 1.3.4 (Homebrew)"},
		{name: "http bd 1.3.4 warn override", http: true, version: "bd version 1.3.4", warn: true, wantLog: "gc supervisor: city 'c': warning: bd v1.3.4 is not supported: this gc supports bd >= 1.4.0 on an http (bd connect) scope; continuing because GC_BD_VERSION_GUARD=warn"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			version := tt.version
			stubSupervisorBDRange(t, &version)
			if tt.warn {
				t.Setenv(bdVersionGuardEnv, "warn")
			}
			var stderr bytes.Buffer
			err := supervisorCheckBDRange(httpFloorCity(t, tt.http), "c", &stderr)
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if gotErr != tt.wantErr {
				t.Fatalf("err = %q, want %q", gotErr, tt.wantErr)
			}
			if err != nil {
				if got := classifyInitFailureMessage("init: " + gotErr); got != initFailureStructural {
					t.Fatalf("the http floor refusal classifies as %v, want structural", got)
				}
			}
			if got := strings.TrimSpace(stderr.String()); got != tt.wantLog {
				t.Fatalf("stderr = %q, want %q", got, tt.wantLog)
			}
		})
	}
}

func TestBDVersionRangeDoctorCheckHTTPFloor(t *testing.T) {
	for _, tt := range []struct {
		name       string
		http       bool
		line       string
		wantStatus doctor.CheckStatus
		wantMsg    string
		wantFix    string
	}{
		{
			name:       "http bd 1.3.4 error",
			http:       true,
			line:       "bd version 1.3.4",
			wantStatus: doctor.StatusError,
			wantMsg:    "bd v1.3.4 is not supported: this gc supports bd >= 1.4.0 on an http (bd connect) scope",
			wantFix:    "install a bd 1.4.x release (brew install beads pins the current release)",
		},
		{name: "http bd 1.4.0 ok", http: true, line: "bd version 1.4.0", wantStatus: doctor.StatusOK, wantMsg: "bd 1.4.0 (supported; uses the bd CLI for all stores)"},
		{name: "local bd 1.3.4 ok", line: "bd version 1.3.4", wantStatus: doctor.StatusOK, wantMsg: "bd 1.3.4 (supported)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stubBDHTTPFloorDeps(t, tt.line)
			city := httpFloorCity(t, tt.http)
			res := newBDVersionRangeDoctorCheck(city).Run(&doctor.CheckContext{CityPath: city})
			if res.Status != tt.wantStatus || res.Message != tt.wantMsg || res.FixHint != tt.wantFix {
				t.Fatalf("result = %+v, want status %v message %q fix %q", res, tt.wantStatus, tt.wantMsg, tt.wantFix)
			}
		})
	}
}
