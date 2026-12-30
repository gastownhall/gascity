package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// bdVersionLineRow is one `bd version` line and its verdict.
type bdVersionLineRow struct {
	line        string
	wantVersion string
	wantParsed  bool
	wantBelow   bool
	wantAbove   bool
	wantSeries  string
}

func runBDVersionLineRows(t *testing.T, minVersion, maxExclusive string, rows []bdVersionLineRow) {
	t.Helper()
	for _, tt := range rows {
		t.Run(fmt.Sprintf("%s..%s/%q", minVersion, maxExclusive, tt.line), func(t *testing.T) {
			got := classifyVersionLineInRange(tt.line, minVersion, maxExclusive)
			want := bdVersionVerdict{
				Raw:          tt.line,
				Version:      tt.wantVersion,
				Parsed:       tt.wantParsed,
				BelowMin:     tt.wantBelow,
				AtOrAboveMax: tt.wantAbove,
				Series:       tt.wantSeries,
			}
			if got != want {
				t.Fatalf("classifyVersionLineInRange(%q, %s, %s) = %+v, want %+v", tt.line, minVersion, maxExclusive, got, want)
			}
			if got.Supported() != (!tt.wantBelow && !tt.wantAbove) {
				t.Fatalf("Supported() = %t, want %t", got.Supported(), !tt.wantBelow && !tt.wantAbove)
			}
		})
	}
}

const bdEnterpriseVersionLine = "bd version 1.3.4 (Enterprise 2026.11.7.1, product com.gascity.bd-enterprise)"

// The version-line table of PHASE3 §8 against the range main supports after
// the link (>= 1.4.0, < 1.6.0). A prerelease counts as its release.
func TestBDVersionPolicyClassifiesVersionLinesAgainstTheLinkedRange(t *testing.T) {
	runBDVersionLineRows(t, "1.4.0", "1.6.0", []bdVersionLineRow{
		{line: "bd version 1.3.4", wantVersion: "1.3.4", wantParsed: true, wantBelow: true, wantSeries: "1.3"},
		{line: "bd version 1.4.0-rc.4 (Build: release/1.4.0@7c0e969e2)", wantVersion: "1.4.0-rc.4", wantParsed: true, wantSeries: "1.4"},
		{line: "bd version 1.4.0", wantVersion: "1.4.0", wantParsed: true, wantSeries: "1.4"},
		{line: "bd version 1.4.9", wantVersion: "1.4.9", wantParsed: true, wantSeries: "1.4"},
		{line: "bd version 1.5.0-rc.1", wantVersion: "1.5.0-rc.1", wantParsed: true, wantSeries: "1.5"},
		{line: "bd version 1.5.0", wantVersion: "1.5.0", wantParsed: true, wantSeries: "1.5"},
		{line: "bd version 1.5.9", wantVersion: "1.5.9", wantParsed: true, wantSeries: "1.5"},
		{line: "bd version 1.6.0-rc.1", wantVersion: "1.6.0-rc.1", wantParsed: true, wantAbove: true, wantSeries: "1.6"},
		{line: "bd version 1.6.0", wantVersion: "1.6.0", wantParsed: true, wantAbove: true, wantSeries: "1.6"},
		{line: "bd version dev"},
		{line: ""},
		// Every bd-enterprise build at 74/31 reports its OSS base, 1.3.4.
		{line: bdEnterpriseVersionLine, wantVersion: "1.3.4", wantParsed: true, wantBelow: true, wantSeries: "1.3"},
		// A four-part calendar version is not semver: unparsed, allowed.
		{line: "bd version 2026.11.7.1"},
		// `bd --version` style: a bare program name and a v-prefixed version.
		{line: "bd v1.4.2", wantVersion: "1.4.2", wantParsed: true, wantSeries: "1.4"},
		{line: "bd version 2.0.0", wantVersion: "2.0.0", wantParsed: true, wantAbove: true, wantSeries: "2.0"},
	})
}

// The same lines against a two-series range (>= 1.3.0, < 1.5.0, the v1.5.2
// bridge's), so the classifier is pinned apart from the constants.
func TestBDVersionPolicyClassifiesVersionLinesAgainstATwoSeriesRange(t *testing.T) {
	runBDVersionLineRows(t, "1.3.0", "1.5.0", []bdVersionLineRow{
		{line: "bd version 1.2.2 (3ac028bf: release/1.2.2)", wantVersion: "1.2.2", wantParsed: true, wantBelow: true, wantSeries: "1.2"},
		{line: "bd version 1.3.0-rc.2", wantVersion: "1.3.0-rc.2", wantParsed: true, wantSeries: "1.3"},
		{line: "bd version 1.3.4", wantVersion: "1.3.4", wantParsed: true, wantSeries: "1.3"},
		{line: "bd version 1.4.0-rc.4 (Build: release/1.4.0@7c0e969e2)", wantVersion: "1.4.0-rc.4", wantParsed: true, wantSeries: "1.4"},
		{line: "bd version 1.4.0", wantVersion: "1.4.0", wantParsed: true, wantSeries: "1.4"},
		{line: "bd version 1.4.9", wantVersion: "1.4.9", wantParsed: true, wantSeries: "1.4"},
		{line: "bd version 1.5.0-rc.1", wantVersion: "1.5.0-rc.1", wantParsed: true, wantAbove: true, wantSeries: "1.5"},
		{line: "bd version 1.5.0", wantVersion: "1.5.0", wantParsed: true, wantAbove: true, wantSeries: "1.5"},
		{line: "bd version dev"},
		{line: ""},
		{line: bdEnterpriseVersionLine, wantVersion: "1.3.4", wantParsed: true, wantSeries: "1.3"},
	})
}

func TestBDVersionPolicyRangeWithoutACeiling(t *testing.T) {
	runBDVersionLineRows(t, "1.3.0", "", []bdVersionLineRow{
		{line: "bd version 9.0.0", wantVersion: "9.0.0", wantParsed: true, wantSeries: "9.0"},
		{line: "bd version 1.2.9", wantVersion: "1.2.9", wantParsed: true, wantBelow: true, wantSeries: "1.2"},
	})
}

func TestBDVersionPolicyConstants(t *testing.T) {
	if bdSupportedMin != bdMinVersion {
		t.Fatalf("bdSupportedMin = %q, want bdMinVersion %q", bdSupportedMin, bdMinVersion)
	}
	if bdMinVersion != "1.4.0" {
		t.Fatalf("bdMinVersion = %q, want 1.4.0 (PHASE3 OD-P3-2)", bdMinVersion)
	}
	if bdSupportedMaxExclusive != "1.6.0" {
		t.Fatalf("bdSupportedMaxExclusive = %q, want 1.6.0", bdSupportedMaxExclusive)
	}
	if bdVersionGuardEnv != "GC_BD_VERSION_GUARD" {
		t.Fatalf("bdVersionGuardEnv = %q, want the v1.5.2 name GC_BD_VERSION_GUARD", bdVersionGuardEnv)
	}
	if bdVersionFailureRetryAfter != 10*time.Minute {
		t.Fatalf("bdVersionFailureRetryAfter = %s, want 10m", bdVersionFailureRetryAfter)
	}
	for _, line := range []string{"bd version 1.2.0", "bd version 1.3.4", "bd version 1.4.0", "bd version 1.5.0", "bd version 1.6.0", "bd version dev"} {
		if got, want := classifyBDVersionLine(line), classifyVersionLineInRange(line, bdSupportedMin, bdSupportedMaxExclusive); got != want {
			t.Fatalf("classifyBDVersionLine(%q) = %+v, want the supported-range verdict %+v", line, got, want)
		}
	}
	if got, want := bdSupportedRangeText(), "this gc supports bd >= "+bdSupportedMin+" and < "+bdSupportedMaxExclusive; got != want {
		t.Fatalf("bdSupportedRangeText() = %q, want %q", got, want)
	}
	if got := supportedRangeText("dolt", "2.6.0", "3.0.0"); got != "this gc supports dolt >= 2.6.0 and < 3.0.0" {
		t.Fatalf("supportedRangeText(dolt) = %q", got)
	}
}

func TestBDVersionPolicySupportedSeriesText(t *testing.T) {
	for _, tt := range []struct{ minVersion, maxExclusive, want string }{
		{"1.4.0", "1.5.0", "1.4.x"},
		{"1.3.0", "1.5.0", "1.3.x or 1.4.x"},
		{"1.4.0", "1.6.0", "1.4.x or 1.5.x"},
		{"1.2.0", "1.5.0", "1.2.x, 1.3.x or 1.4.x"},
		{"1.4.2", "1.5.0", "1.4.x"},
		{"1.4.0", "2.0.0", ">= 1.4.0 and < 2.0.0"},
		{"1.5.0", "1.5.0", ">= 1.5.0 and < 1.5.0"},
		{"dev", "1.5.0", ">= dev and < 1.5.0"},
	} {
		if got := supportedSeriesText(tt.minVersion, tt.maxExclusive); got != tt.want {
			t.Errorf("supportedSeriesText(%s, %s) = %q, want %q", tt.minVersion, tt.maxExclusive, got, tt.want)
		}
	}
}

// Every refusal and hint is built from the range constants (PHASE3 §3.1):
// below the floor the hint warns about the one-way migration; at or above
// the ceiling it names the newer series; a pinned bd is told to re-pin.
func TestBDVersionPolicyRefusalMessagesAndHints(t *testing.T) {
	series := supportedSeriesText(bdSupportedMin, bdSupportedMaxExclusive)
	ceiling := strings.TrimSuffix(bdSupportedMaxExclusive, ".0")
	if series != "1.4.x or 1.5.x" || ceiling != "1.6" {
		t.Fatalf("live range names series %q and ceiling %q, want \"1.4.x or 1.5.x\" and \"1.6\"", series, ceiling)
	}
	below := bdVersionVerdict{Version: "1.2.9", Parsed: true, BelowMin: true, Series: "1.2"}
	above := classifyBDVersionLine("bd version " + bdSupportedMaxExclusive + "-rc.1")
	if !above.AtOrAboveMax {
		t.Fatalf("%+v: want at or above the ceiling", above)
	}

	msg := bdUnsupportedMessage(below)
	if want := "bd (found v1.2.9; this gc supports bd >= " + bdSupportedMin + " and < " + bdSupportedMaxExclusive + ")"; msg != want {
		t.Fatalf("bdUnsupportedMessage = %q, want %q", msg, want)
	}
	if !isBDOutOfRangeMessage(msg) || !isBDOutOfRangeMessage((&bdOutOfRangeError{Verdict: above, Binary: "/opt/bd/bd"}).Error()) {
		t.Fatalf("refusals lack the out-of-range marker: %q", msg)
	}
	if isBDOutOfRangeMessage("could not read the bd version (x); skipping the bd version range check (" + bdSupportedRangeText() + ")") {
		t.Fatal("an unreadable-bd warning classifies as an out-of-range refusal")
	}

	for _, tt := range []struct {
		name    string
		v       bdVersionVerdict
		binary  string
		want    string
		without string
	}{
		{
			name:   "below the floor, bd on PATH",
			v:      below,
			binary: "bd",
			want:   "install a bd " + series + " release; back up each store with the bd you have now first; after the upgrade gc start and gc doctor list each store that needs `bd migrate schema` (one-way)",
		},
		{
			name:   "at or above the ceiling, bd on PATH",
			v:      above,
			binary: "bd",
			want:   "install a bd " + series + " release, or a Gas City release that supports bd " + ceiling,
		},
		{
			name:   "below the floor, pinned bd",
			v:      below,
			binary: "/opt/bd/bd",
			want:   "this city runs its pinned bd /opt/bd/bd (" + bdPinSources + "): pin a bd " + series + " release instead; back up each store with the bd you have now first; after the upgrade gc start and gc doctor list each store that needs `bd migrate schema` (one-way)",
		},
		{
			name:   "at or above the ceiling, pinned bd",
			v:      above,
			binary: "/opt/bd/bd",
			want:   "this city runs its pinned bd /opt/bd/bd (" + bdPinSources + "): pin a bd " + series + " release instead, or a Gas City release that supports bd " + ceiling,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := bdOutOfRangeFixHint(tt.v, tt.binary); got != tt.want {
				t.Fatalf("bdOutOfRangeFixHint = %q, want %q", got, tt.want)
			}
			err := &bdOutOfRangeError{Verdict: tt.v, Binary: tt.binary}
			if want := bdUnsupportedMessage(tt.v) + "; " + tt.want; err.Error() != want {
				t.Fatalf("refusal = %q, want %q", err.Error(), want)
			}
		})
	}
	if got := bdPinnedAt("bd"); got != "" {
		t.Fatalf("bdPinnedAt(bd) = %q, want empty", got)
	}
	if got := bdPinnedAt("/opt/bd/bd"); got != " at /opt/bd/bd" {
		t.Fatalf("bdPinnedAt(pin) = %q", got)
	}
}

// bdVersionStub answers bd lookups, identities and `bd version` runs.
type bdVersionStub struct {
	mu      sync.Mutex
	lines   map[string]string // binary -> version line
	errs    map[string]error  // binary -> version error
	missing map[string]bool   // binary -> not found
	ids     map[string]bdBinaryID
	idErr   map[string]error
	runs    map[string][]string // binary -> each run's flags
}

func (s *bdVersionStub) set(binary, line string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines[binary] = line
	s.errs[binary] = err
}

func (s *bdVersionStub) replace(binary string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := bdStubPath(binary)
	id := s.ids[path]
	id.Path = path
	id.MTime++
	s.ids[path] = id
}

func (s *bdVersionStub) runsOf(binary string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.runs[binary]...)
}

func bdStubPath(binary string) string {
	if filepath.IsAbs(binary) {
		return binary
	}
	return "/usr/bin/" + binary
}

// stubBDVersionPolicy installs a bdVersionStub with an empty cache and no
// GC_BD_VERSION_GUARD.
func stubBDVersionPolicy(t *testing.T) *bdVersionStub {
	t.Helper()
	t.Setenv(bdVersionGuardEnv, "")
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	s := &bdVersionStub{
		lines:   map[string]string{},
		errs:    map[string]error{},
		missing: map[string]bool{},
		ids:     map[string]bdBinaryID{},
		idErr:   map[string]error{},
		runs:    map[string][]string{},
	}
	oldLookPath, oldID, oldRun := initLookPath, bdVersionFingerprint, bdVersionRun
	t.Cleanup(func() { initLookPath, bdVersionFingerprint, bdVersionRun = oldLookPath, oldID, oldRun })
	initLookPath = func(name string) (string, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.missing[name] {
			return "", os.ErrNotExist
		}
		return bdStubPath(name), nil
	}
	bdVersionFingerprint = func(path string) (bdBinaryID, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := s.idErr[path]; err != nil {
			return bdBinaryID{}, err
		}
		id, ok := s.ids[path]
		if !ok {
			id = bdBinaryID{Path: path, Size: 1, MTime: 1}
		}
		return id, nil
	}
	bdVersionRun = func(binary string, flags ...string) (string, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.runs[binary] = append(s.runs[binary], strings.Join(flags, " "))
		return s.lines[binary], s.errs[binary]
	}
	return s
}

// captureBDVersionWarnings swaps the default warning sink and records what
// gc would print as "gc: warning: ...".
func captureBDVersionWarnings(t *testing.T) *[]string {
	t.Helper()
	var mu sync.Mutex
	var got []string
	old := bdVersionGuardWarn
	bdVersionGuardWarn = func(msg string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, msg)
	}
	t.Cleanup(func() { bdVersionGuardWarn = old })
	return &got
}

// Only the exact value "warn" relaxes the guard, and any other value is
// called out once per process and value (PHASE3 §8 warn exact-value rows).
func TestBDVersionPolicyGuardAcceptsOnlyExactWarn(t *testing.T) {
	for _, value := range []string{"WARN", "Warn", " warn", "warn ", "warn\n", "off", "1", "true"} {
		t.Run(fmt.Sprintf("%q", value), func(t *testing.T) {
			s := stubBDVersionPolicy(t)
			s.set("bd", "bd version "+bdSupportedMaxExclusive, nil)
			t.Setenv(bdVersionGuardEnv, value)
			warnings := captureBDVersionWarnings(t)
			for range 2 {
				var refusal *bdOutOfRangeError
				if err := judgeBDVersion("bd", bdVersionGuardWarn); !errors.As(err, &refusal) {
					t.Fatalf("judgeBDVersion = %v, want the out-of-range refusal: only %s=warn relaxes the guard", err, bdVersionGuardEnv)
				}
			}
			want := fmt.Sprintf("%s=%q is not recognized and is ignored; only %s=warn relaxes the bd version guard", bdVersionGuardEnv, value, bdVersionGuardEnv)
			if len(*warnings) != 1 || (*warnings)[0] != want {
				t.Fatalf("warnings = %q, want exactly [%q]", *warnings, want)
			}
		})
	}
	t.Run("unset", func(t *testing.T) {
		stubBDVersionPolicy(t)
		var warned []string
		if bdVersionGuardWarnOnly(func(m string) { warned = append(warned, m) }) || len(warned) != 0 {
			t.Fatalf("unset guard: warn-only or warned %q", warned)
		}
	})
	t.Run("exact warn", func(t *testing.T) {
		s := stubBDVersionPolicy(t)
		s.set("bd", "bd version "+bdSupportedMaxExclusive, nil)
		t.Setenv(bdVersionGuardEnv, "warn")
		warnings := captureBDVersionWarnings(t)
		for range 2 {
			if err := judgeBDVersion("bd", bdVersionGuardWarn); err != nil {
				t.Fatalf("judgeBDVersion = %v, want nil under %s=warn", err, bdVersionGuardEnv)
			}
		}
		want := "bd v" + bdSupportedMaxExclusive + " is not supported (" + bdSupportedRangeText() + "); continuing because " + bdVersionGuardEnv + "=warn"
		if len(*warnings) != 1 || (*warnings)[0] != want {
			t.Fatalf("warnings = %q, want exactly [%q]", *warnings, want)
		}
	})
}

func TestBDVersionPolicyJudge(t *testing.T) {
	inRange := "bd version " + bdSupportedMin
	tooOld := "bd version 1.2.2"
	for _, tt := range []struct {
		name        string
		binary      string
		line        string
		readErr     error
		missing     bool
		guard       string
		wantRefused bool
		wantBelow   bool
		wantWarning string // substring; "" = no warning
	}{
		{name: "in range", binary: "bd", line: inRange},
		{name: "in range prerelease", binary: "bd", line: inRange + "-rc.1"},
		{name: "top series prerelease", binary: "bd", line: "bd version 1.5.0-rc.1"},
		{name: "top series", binary: "bd", line: "bd version 1.5.4"},
		{name: "below the floor", binary: "bd", line: tooOld, wantRefused: true, wantBelow: true},
		{name: "at the ceiling", binary: "bd", line: "bd version " + bdSupportedMaxExclusive, wantRefused: true},
		{name: "ceiling prerelease", binary: "bd", line: "bd version " + bdSupportedMaxExclusive + "-rc.1", wantRefused: true},
		{name: "pinned and out of range", binary: "/opt/bd/bd", line: tooOld, wantRefused: true, wantBelow: true},
		{name: "below the floor under warn", binary: "/opt/bd/bd", line: tooOld, guard: "warn", wantWarning: "bd v1.2.2 at /opt/bd/bd is not supported"},
		{name: "dev build", binary: "bd", line: "bd version dev", wantWarning: `bd version "bd version dev" is not a release version; skipping the bd version range check`},
		{name: "calendar version", binary: "bd", line: "bd version 2026.11.7.1", wantWarning: "is not a release version"},
		{name: "empty line", binary: "bd", line: "", wantWarning: "is not a release version"},
		{name: "unreadable", binary: "bd", readErr: errors.New("exit status 2"), wantWarning: "could not read the bd version (exit status 2); skipping the bd version range check (" + bdSupportedRangeText() + ")"},
		{name: "not found", binary: "bd", missing: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := stubBDVersionPolicy(t)
			s.set(tt.binary, tt.line, tt.readErr)
			s.missing[tt.binary] = tt.missing
			t.Setenv(bdVersionGuardEnv, tt.guard)
			var warnings []string
			warn := func(m string) { warnings = append(warnings, m) }
			for range 3 {
				err := judgeBDVersion(tt.binary, warn)
				var refusal *bdOutOfRangeError
				if got := errors.As(err, &refusal); got != tt.wantRefused {
					t.Fatalf("judgeBDVersion = %v, want refused=%t", err, tt.wantRefused)
				}
				if refusal != nil {
					if refusal.Binary != tt.binary || refusal.Verdict.BelowMin != tt.wantBelow {
						t.Fatalf("refusal = %+v, want binary %s below=%t", refusal, tt.binary, tt.wantBelow)
					}
					if tt.wantBelow && !strings.Contains(err.Error(), "found v1.2.2; this gc supports bd >= "+bdSupportedMin) {
						t.Fatalf("refusal = %q", err)
					}
				}
			}
			if tt.wantWarning == "" {
				if len(warnings) != 0 {
					t.Fatalf("warnings = %q, want none", warnings)
				}
			} else if len(warnings) != 1 || !strings.Contains(warnings[0], tt.wantWarning) {
				t.Fatalf("warnings = %q, want one containing %q", warnings, tt.wantWarning)
			}
			if !tt.missing {
				if runs := s.runsOf(tt.binary); len(runs) != 1 || runs[0] != bdVersionTextFlag {
					t.Fatalf("bd version runs = %q, want one %s read", runs, bdVersionTextFlag)
				}
			}
		})
	}
}

// A notice is given once per binary identity: a replaced bd is warned about
// afresh.
func TestBDVersionPolicyWarnsAgainForAReplacedBinary(t *testing.T) {
	s := stubBDVersionPolicy(t)
	s.set("bd", "bd version dev", nil)
	var warnings []string
	warn := func(m string) { warnings = append(warnings, m) }
	for range 2 {
		if err := judgeBDVersion("bd", warn); err != nil {
			t.Fatal(err)
		}
	}
	s.replace("bd")
	if err := judgeBDVersion("bd", warn); err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %q, want one per binary identity", warnings)
	}
	if runs := s.runsOf("bd"); len(runs) != 2 {
		t.Fatalf("bd version runs = %d, want one per binary identity", len(runs))
	}
}

func TestBDVersionPolicyCacheInvalidatesOnBinaryChange(t *testing.T) {
	s := stubBDVersionPolicy(t)
	s.set("bd", "bd version 1.3.4", nil)
	for range 2 {
		if v, err := cachedBDVersion("bd"); err != nil || v.Version != "1.3.4" {
			t.Fatalf("read = (%+v, %v), want 1.3.4", v, err)
		}
	}
	if n := len(s.runsOf("bd")); n != 1 {
		t.Fatalf("bd version ran %d times for an unchanged binary, want 1", n)
	}
	// brew upgrade: same path, new identity.
	s.set("bd", "bd version 1.4.0", nil)
	s.replace("bd")
	if v, err := cachedBDVersion("bd"); err != nil || v.Version != "1.4.0" || len(s.runsOf("bd")) != 2 {
		t.Fatalf("after a binary change = (%+v, %v) runs=%d, want a fresh 1.4.0", v, err, len(s.runsOf("bd")))
	}
}

func TestBDVersionPolicyCacheKeepsAVerdictPerBinary(t *testing.T) {
	s := stubBDVersionPolicy(t)
	s.set("bd", "bd version 1.3.4", nil)
	s.set("/opt/bd/bd", "bd version 1.4.0", nil)
	for range 2 {
		if v, err := cachedBDVersion("bd"); err != nil || v.Version != "1.3.4" {
			t.Fatalf("bd on PATH = (%+v, %v), want 1.3.4", v, err)
		}
		if v, err := cachedBDVersion("/opt/bd/bd"); err != nil || v.Version != "1.4.0" {
			t.Fatalf("pinned bd = (%+v, %v), want 1.4.0", v, err)
		}
	}
	if path, pin := len(s.runsOf("bd")), len(s.runsOf("/opt/bd/bd")); path != 1 || pin != 1 {
		t.Fatalf("bd version reads: PATH %d, pin %d; want one per unchanged binary", path, pin)
	}
	// A new pin is a new question for the pin alone.
	s.set("/opt/bd/bd", "bd version 1.4.1", nil)
	s.replace("/opt/bd/bd")
	if v, err := cachedBDVersion("/opt/bd/bd"); err != nil || v.Version != "1.4.1" {
		t.Fatalf("replaced pin = (%+v, %v), want 1.4.1", v, err)
	}
	if v, err := cachedBDVersion("bd"); err != nil || v.Version != "1.3.4" {
		t.Fatalf("bd on PATH = (%+v, %v), want 1.3.4", v, err)
	}
	if path, pin := len(s.runsOf("bd")), len(s.runsOf("/opt/bd/bd")); path != 1 || pin != 2 {
		t.Fatalf("bd version reads after a new pin: PATH %d, pin %d; want 1 and 2", path, pin)
	}
}

// A failed read is remembered for bdVersionFailureRetryAfter on an unchanged
// binary, and dropped at once when the binary changes.
func TestBDVersionPolicyCacheRemembersAFailedRead(t *testing.T) {
	s := stubBDVersionPolicy(t)
	now := time.Unix(1_800_000_000, 0)
	oldNow := bdVersionNow
	bdVersionNow = func() time.Time { return now }
	t.Cleanup(func() { bdVersionNow = oldNow })

	s.set("bd", "", errors.New("timed out"))
	for i := range 3 {
		if _, err := cachedBDVersion("bd"); err == nil {
			t.Fatalf("read %d: error = nil, want the remembered failure", i)
		}
	}
	if n := len(s.runsOf("bd")); n != 1 {
		t.Fatalf("bd version ran %d times for one binary, want 1", n)
	}

	s.set("bd", "bd version 1.4.0", nil)
	s.replace("bd")
	if v, err := cachedBDVersion("bd"); err != nil || v.Version != "1.4.0" || len(s.runsOf("bd")) != 2 {
		t.Fatalf("after a bd change = (%+v, %v), want a fresh 1.4.0", v, err)
	}

	s.set("bd", "", errors.New("timed out"))
	s.replace("bd")
	if _, err := cachedBDVersion("bd"); err == nil || len(s.runsOf("bd")) != 3 {
		t.Fatalf("want a third read that fails, err=%v", err)
	}
	s.set("bd", "bd version 1.4.0", nil)
	now = now.Add(bdVersionFailureRetryAfter - time.Second)
	if _, err := cachedBDVersion("bd"); err == nil || len(s.runsOf("bd")) != 3 {
		t.Fatalf("within the retry window: err=%v runs=%d, want the remembered failure", err, len(s.runsOf("bd")))
	}
	now = now.Add(2 * time.Second)
	if v, err := cachedBDVersion("bd"); err != nil || v.Version != "1.4.0" || len(s.runsOf("bd")) != 4 {
		t.Fatalf("after the retry window = (%+v, %v), want a fresh 1.4.0", v, err)
	}
}

// Concurrent callers asking about one binary share one read: while the
// first read is in flight the others wait on it, and none runs bd again.
func TestBDVersionPolicyCacheSharesOneConcurrentRead(t *testing.T) {
	stubBDVersionPolicy(t)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var runs atomic.Int32
	bdVersionRun = func(string, ...string) (string, error) {
		if runs.Add(1) == 1 {
			entered <- struct{}{}
		}
		<-release
		return "bd version 1.4.0", nil
	}
	const callers = 8
	var started, done sync.WaitGroup
	results := make(chan string, callers)
	for range callers {
		started.Add(1)
		done.Add(1)
		go func() {
			defer done.Done()
			started.Done()
			v, err := cachedBDVersion("bd")
			if err != nil {
				results <- err.Error()
				return
			}
			results <- v.Version
		}()
	}
	// One read is in flight and every caller has started; whichever of them
	// reaches the cache before the read ends waits on it, and any later one
	// finds its verdict.
	<-entered
	started.Wait()
	for range callers {
		runtime.Gosched()
	}
	close(release)
	done.Wait()
	close(results)
	for got := range results {
		if got != "1.4.0" {
			t.Fatalf("caller got %q, want 1.4.0", got)
		}
	}
	if n := runs.Load(); n != 1 {
		t.Fatalf("bd version ran %d times for %d concurrent callers, want 1", n, callers)
	}
}

// A bd that is found but cannot be identified is read uncached.
func TestBDVersionPolicyReadsAnUnidentifiedBinaryUncached(t *testing.T) {
	s := stubBDVersionPolicy(t)
	s.set("bd", "bd version 1.4.0", nil)
	s.idErr["/usr/bin/bd"] = os.ErrPermission
	for range 2 {
		if v, err := cachedBDVersion("bd"); err != nil || v.Version != "1.4.0" {
			t.Fatalf("read = (%+v, %v), want 1.4.0", v, err)
		}
	}
	if n := len(s.runsOf("bd")); n != 2 {
		t.Fatalf("bd version ran %d times, want 2 (no identity, no cache)", n)
	}
}

func TestBDVersionPolicyCacheReportsMissingBd(t *testing.T) {
	s := stubBDVersionPolicy(t)
	s.missing["bd"] = true
	if _, err := cachedBDVersion("bd"); !errors.Is(err, errBDNotFound) {
		t.Fatalf("cachedBDVersion error = %v, want errBDNotFound", err)
	}
	if n := len(s.runsOf("bd")); n != 0 {
		t.Fatalf("bd version ran %d times for a missing bd", n)
	}
}

// `bd version` is read as text (--json=false), so a bd configured for JSON
// output still reports a version; a bd that refuses the flag is read again
// without it, and any other failure is returned as it is.
func TestBDVersionPolicyReadsTheVersionAsText(t *testing.T) {
	for _, tt := range []struct {
		name, stderr string
		wantLine     string
		wantErr      bool
		wantRuns     []string
	}{
		{name: "text flag accepted", wantLine: "bd version 1.4.0 (json=false)", wantRuns: []string{"version --json=false"}},
		{name: "unknown flag", stderr: "Error: unknown flag: --json", wantLine: "bd version 0.20.0 (dev)", wantRuns: []string{"version --json=false", "version"}},
		{name: "any other failure", stderr: "Error: failed to open database: lock held", wantErr: true, wantRuns: []string{"version --json=false"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bd := filepath.Join(t.TempDir(), "bd")
			refuse := "0"
			if tt.stderr != "" {
				refuse = "1"
			}
			writeExecutable(t, bd, `#!/bin/sh
printf '%s\n' "$*" >> "$0.argv"
for arg in "$@"; do
  if [ "$arg" = --json=false ]; then
    if [ `+refuse+` = 1 ]; then
      echo '`+tt.stderr+`' >&2
      exit 1
    fi
    echo 'bd version 1.4.0 (json=false)'
    exit 0
  fi
done
echo 'bd version 0.20.0 (dev)'
`)
			line, err := readBDVersionLine(bd)
			if (err != nil) != tt.wantErr || (!tt.wantErr && line != tt.wantLine) {
				t.Fatalf("readBDVersionLine = (%q, %v), want (%q, err=%t)", line, err, tt.wantLine, tt.wantErr)
			}
			data, rerr := os.ReadFile(bd + ".argv")
			if rerr != nil {
				t.Fatal(rerr)
			}
			if got := strings.Split(strings.TrimSpace(string(data)), "\n"); strings.Join(got, "|") != strings.Join(tt.wantRuns, "|") {
				t.Fatalf("bd runs = %q, want %q", got, tt.wantRuns)
			}
		})
	}
}

// The policy judges the bd the city's stores run: its workspace pin, else
// bd on PATH.
func TestBDVersionPolicyCityBDBinaryResolvesTheCitysPin(t *testing.T) {
	t.Setenv("BD_BIN", "")
	pinDir := t.TempDir()
	pin := filepath.Join(pinDir, "bd")
	writeExecutable(t, pin, "#!/bin/sh\nexit 0\n")
	writeCity := func(body string) string {
		t.Helper()
		city := t.TempDir()
		if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"pinned\"\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		return city
	}

	if got := cityBDBinary(t.TempDir()); got != "bd" {
		t.Fatalf("cityBDBinary(no city.toml) = %q, want bd from PATH", got)
	}
	if got := cityBDBinary(writeCity("")); got != "bd" {
		t.Fatalf("cityBDBinary(no pin) = %q, want bd from PATH", got)
	}
	if got := cityBDBinary(writeCity(fmt.Sprintf("[workspace.env]\nBD_BIN = %q\n", pin))); got != pin {
		t.Fatalf("cityBDBinary(workspace.env BD_BIN) = %q, want the pin %q", got, pin)
	}
	if got := cityBDBinary(writeCity(fmt.Sprintf("[workspace.env]\nPATH = %q\n", pinDir))); got != pin {
		t.Fatalf("cityBDBinary(workspace.env PATH) = %q, want the pin %q", got, pin)
	}
	// The store commands refuse a pin that does not resolve, naming it; the
	// range check meanwhile judges bd on PATH.
	if got := cityBDBinary(writeCity("[workspace.env]\nBD_BIN = \"relative/bd\"\n")); got != "bd" {
		t.Fatalf("cityBDBinary(unresolvable pin) = %q, want bd from PATH", got)
	}
}
